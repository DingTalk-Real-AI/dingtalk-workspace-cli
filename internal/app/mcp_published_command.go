// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package app

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/cli"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd/contract"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/execctx"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/executor"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/helpers"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/jsonutil"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/publishedmcp"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/transport"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/pkg/edition"
	"github.com/spf13/cobra"
)

type mcpPublishedTransport interface {
	Tools(context.Context, string) (transport.ToolsListResult, error)
	InvokeValidated(context.Context, string, string, map[string]any) (publishedmcp.ValidatedInvocationResult, error)
}

type mcpPublishedTransportFactory func(context.Context) (mcpPublishedTransport, error)

const maxMCPPublishedParamsBytes = 1 << 20

var validateMCPPublishedResult = output.ValidateResult

type mcpPublishedInvokeResult struct {
	MCPID                 string                   `json:"mcpId"`
	Tool                  string                   `json:"tool"`
	InputSchemaValidation string                   `json:"inputSchemaValidation"`
	InputSchemaDigest     string                   `json:"inputSchemaDigest"`
	Result                transport.ToolCallResult `json:"result"`
}

func mcpPublishedExactArgs(count int) cobra.PositionalArgs {
	return func(cmd *cobra.Command, args []string) error {
		if err := cobra.ExactArgs(count)(cmd, args); err != nil {
			return apperrors.NewValidation(
				err.Error(),
				apperrors.WithReason("invalid_positionals"),
				apperrors.WithHint("Usage: "+cmd.UseLine()),
			)
		}
		return nil
	}
}

func newMCPPublishedGroup(caller edition.ToolCaller, factory mcpPublishedTransportFactory) *cobra.Command {
	group := &cobra.Command{
		Use:               "published",
		Short:             "查看和调用已发布的 MCP 工具",
		Args:              cobra.NoArgs,
		DisableAutoGenTag: true,
	}
	corecmd.ApplyGroupPolicy(group, corecmd.GroupPolicy{
		Mode:        corecmd.GroupNavigationOnly,
		Positionals: corecmd.PositionalsReject,
		Recovery:    corecmd.RecoverySibling,
	})
	if factory == nil {
		factory = newAuthenticatedMCPPublishedTransportFactory(nil, nil)
	}
	group.AddCommand(
		newMCPPublishedToolsCommand(caller, factory),
		newMCPPublishedInvokeCommand(caller, factory),
	)
	return group
}

func newMCPPublishedToolsCommand(caller edition.ToolCaller, factory mcpPublishedTransportFactory) *cobra.Command {
	cmd := &cobra.Command{
		Use:               "tools <mcpId>",
		Short:             "列出当前身份可用的已发布 MCP 工具",
		Example:           "  dws mcp published tools 2480 --format json",
		Args:              mcpPublishedExactArgs(1),
		DisableAutoGenTag: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			mcpID := strings.TrimSpace(args[0])
			ctx, cancel, err := mcpPublishedOperationContext(cmd)
			if err != nil {
				return err
			}
			defer cancel()
			endpoint, err := resolvePublishedMCPEndpoint(ctx, mcpPublishedCallerWithDeadline(caller, ctx), mcpID)
			if err != nil {
				return err
			}
			client, err := factory(ctx)
			if err != nil {
				return err
			}
			tools, err := client.Tools(ctx, endpoint)
			if err != nil {
				return fmt.Errorf("列出已发布 MCP 工具: %w", err)
			}
			return output.WriteCommandPayload(cmd, map[string]any{
				"mcpId":     mcpID,
				"endpoint":  transport.RedactURL(endpoint),
				"toolCount": len(tools.Tools),
				"tools":     tools.Tools,
			}, output.FormatJSON)
		},
	}
	cli.AnnotateRuntimePositionals(cmd, contract.RuntimeSchemaPositional{
		Name: "mcp_id", Type: "string", Description: "钉钉 MCP 市场中的 mcpId", Required: true, Index: 0,
	})
	helpers.DeclareLeafMetadata(cmd, helpers.LeafSpec{
		Safety: contract.SafetySpec{
			Effect: "read", Risk: "medium",
			Confirmation: "not_required", Idempotency: "idempotent",
		},
		Contract: helpers.LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID: "mcp", Name: "published_tools", CanonicalPath: "mcp.published_tools",
				CLIPath: "mcp published tools", PrimaryCLIPath: "mcp published tools",
			},
			Description: "按 mcpId 列出当前用户和组织身份可用的已发布 MCP 工具",
			Interface: &contract.InterfaceSpec{
				Mode: contract.InterfaceModeComposite, Availability: contract.InterfaceAvailable,
				Reason: "Resolves a per-identity endpoint through mcp-meta, then calls the selected published server's tools/list method without creating dynamic Cobra commands.",
			},
			Selection: contract.SelectionSpec{
				AgentSummary: "按 mcpId 查看当前身份可调用的已发布 MCP 工具及输入 Schema",
				UseWhen:      []string{"已知 mcpId，需要查看该服务实际发布的工具和参数"},
				AvoidWhen:    []string{"创建或修改 MCP 服务与工具时使用 dev mcp"},
				Examples:     []string{"dws mcp published tools 2480 --format json"},
			},
		},
	})
	return cmd
}

func newMCPPublishedInvokeCommand(caller edition.ToolCaller, factory mcpPublishedTransportFactory) *cobra.Command {
	cmd := &cobra.Command{
		Use:               "invoke <mcpId> <tool>",
		Short:             "调用当前身份可用的已发布 MCP 工具",
		Long:              "调用指定 mcpId 下的已发布工具。由于远端工具的副作用无法由静态 CLI Contract 判断，真实调用一律需要显式确认。安全门禁能力标识：inputSchemaDigest (fresh_core_subset_snapshot)。",
		Example:           `  dws mcp published invoke 2480 search --params '{"query":"example"}' --dry-run --format json`,
		Args:              mcpPublishedExactArgs(2),
		DisableAutoGenTag: true,
		RunE:              runMCPPublishedInvoke(caller, factory),
	}
	cmd.Flags().String("params", "{}", "工具参数 JSON 对象")
	cli.AnnotateRuntimePositionals(cmd,
		contract.RuntimeSchemaPositional{
			Name: "mcp_id", Type: "string", Description: "钉钉 MCP 市场中的 mcpId", Required: true, Index: 0,
		},
		contract.RuntimeSchemaPositional{
			Name: "tool", Type: "string", Description: "tools 命令返回的已发布工具名", Required: true, Index: 1,
		},
	)
	helpers.DeclareLeafMetadata(cmd, helpers.LeafSpec{
		OutputRollout: output.RolloutDualValidate,
		Safety: contract.SafetySpec{
			Effect: "write", Risk: "high",
			Confirmation: "user_required", Idempotency: "unknown",
		},
		Validate: func(cmd *cobra.Command, args []string) error {
			_, _, _, err := parseMCPPublishedInvoke(cmd, args)
			return err
		},
		Contract: helpers.LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID: "mcp", Name: "published_invoke", CanonicalPath: "mcp.published_invoke",
				CLIPath: "mcp published invoke", PrimaryCLIPath: "mcp published invoke",
			},
			Description: "经确认后按 mcpId 和工具名调用当前身份可用的已发布 MCP 工具",
			DryRun:      &contract.DryRunSpec{PreviewKind: contract.DryRunPreviewInvocation, RemoteReads: false},
			Result: &contract.ResultSpec{
				Outcomes: []contract.ResultOutcome{contract.ResultOutcomeSuccess},
				DataSchema: json.RawMessage(`{
					"type":"object",
					"required":["mcpId","tool"],
					"properties":{
						"mcpId":{"type":"string","description":"MCP 市场服务 ID"},
						"tool":{"type":"string","description":"经全量实时发现后精确唯一匹配的工具名"},
						"kind":{"type":"string","description":"dry-run 预演的调用类型"},
						"dry_run":{"type":"boolean","description":"是否仅完成本地预演"},
						"executed":{"type":"boolean","description":"是否已发送远端工具调用"},
						"product":{"type":"string","description":"固定为 mcp 的产品标识"},
						"arguments":{"type":"object","description":"本地预演中解析后的工具参数"},
						"inputSchemaValidation":{"type":"string","description":"本次调用前刚获取的 inputSchema 核心约束子集快照校验证据；快照未与服务端当前 Schema 原子绑定"},
						"inputSchemaDigest":{"type":"string","description":"本次已校验 inputSchema 快照的确定性 JSON 编码 SHA-256 十六进制摘要；保留数字的词法表示"},
						"result":{"description":"已发布 MCP 工具返回的任意远端结果"}
					}
				}`),
			},
			Interface: &contract.InterfaceSpec{
				Mode: contract.InterfaceModeComposite, Availability: contract.InterfaceAvailable,
				Reason: "Resolves a per-identity endpoint through mcp-meta and invokes an arbitrary published server tool; the static wrapper therefore cannot bind one pinned interface_ref or infer the remote tool's effect.",
			},
			Selection: contract.SelectionSpec{
				AgentSummary: "经用户确认后调用指定 mcpId 下的已发布 MCP 工具",
				UseWhen:      []string{"已通过 mcp published tools 确认工具名和参数，并需要执行该工具"},
				AvoidWhen:    []string{"尚未核对工具 Schema 或无法确认远端副作用时不要真实执行"},
				Examples:     []string{`dws mcp published invoke 2480 search --params '{"query":"example"}' --dry-run --format json`},
			},
		},
	})
	return cmd
}

func runMCPPublishedInvoke(caller edition.ToolCaller, factory mcpPublishedTransportFactory) func(*cobra.Command, []string) error {
	return func(cmd *cobra.Command, args []string) error {
		mcpID, tool, params, err := parseMCPPublishedInvoke(cmd, args)
		if err != nil {
			return err
		}
		if corecmd.BoolFlag(cmd, "dry-run") {
			payload := map[string]any{
				"kind":      "helper_invocation",
				"dry_run":   true,
				"executed":  false,
				"product":   "mcp",
				"mcpId":     mcpID,
				"tool":      tool,
				"arguments": params,
			}
			if err := validateMCPPublishedResult(output.Success(payload, output.WithDryRun())); err != nil {
				return err
			}
			return output.WriteCommandPayload(cmd, payload, output.FormatJSON)
		}
		ctx, cancel, err := mcpPublishedOperationContext(cmd)
		if err != nil {
			return err
		}
		defer cancel()
		endpoint, err := resolvePublishedMCPEndpoint(ctx, mcpPublishedCallerWithDeadline(caller, ctx), mcpID)
		if err != nil {
			return err
		}
		client, err := factory(ctx)
		if err != nil {
			return err
		}
		invocation, err := client.InvokeValidated(ctx, endpoint, tool, params)
		if err != nil {
			return err
		}
		if invocation.Result.IsError {
			return apperrors.NewAPI(
				"已发布 MCP 工具返回错误: "+extractMCPErrorMessage(invocation.Result),
				apperrors.WithReason("published_mcp_tool_error"),
			)
		}
		payload := mcpPublishedInvokeResult{
			MCPID:                 mcpID,
			Tool:                  tool,
			InputSchemaValidation: invocation.InputSchemaValidation,
			InputSchemaDigest:     invocation.InputSchemaDigest,
			Result:                invocation.Result,
		}
		if err := validateMCPPublishedResult(output.Success(payload)); err != nil {
			return err
		}
		return output.WriteCommandPayload(cmd, payload, output.FormatJSON)
	}
}

func mcpPublishedOperationContext(cmd *cobra.Command) (context.Context, context.CancelFunc, error) {
	ctx := cmd.Context()
	flag := cmd.Flags().Lookup("timeout")
	if flag == nil {
		return ctx, func() {}, nil
	}
	timeoutSeconds, err := cmd.Flags().GetInt("timeout")
	if err != nil {
		return ctx, func() {}, err
	}
	if timeoutSeconds <= 0 || int64(timeoutSeconds) > math.MaxInt64/int64(time.Second) {
		return ctx, func() {}, apperrors.NewValidation(
			"--timeout 必须是正整数秒且不能超出支持范围",
			apperrors.WithReason("invalid_timeout"),
		)
	}
	operationCtx, cancel := context.WithTimeout(ctx, time.Duration(timeoutSeconds)*time.Second)
	return operationCtx, cancel, nil
}

func mcpPublishedCallerWithDeadline(caller edition.ToolCaller, ctx context.Context) edition.ToolCaller {
	deadline, hasDeadline := ctx.Deadline()
	if caller == nil || !hasDeadline {
		return caller
	}
	remaining := time.Until(deadline)
	if remaining <= 0 {
		return caller
	}
	switch typed := caller.(type) {
	case recordingToolCaller:
		typed.inner = mcpPublishedCallerWithDeadline(typed.inner, ctx)
		return typed
	case *toolCallerAdapter:
		runtime, ok := typed.runner.(*runtimeRunner)
		if !ok || runtime == nil || runtime.transport == nil {
			return caller
		}
		runtimeClone := *runtime
		runtimeClone.transport = runtime.transport.WithHTTPTimeout(remaining)
		return &toolCallerAdapter{runner: &runtimeClone, flags: typed.flags}
	default:
		return caller
	}
}

func parseMCPPublishedInvoke(cmd *cobra.Command, args []string) (string, string, map[string]any, error) {
	if len(args) != 2 {
		return "", "", nil, apperrors.NewValidation("需要提供 mcpId 和工具名")
	}
	mcpID := strings.TrimSpace(args[0])
	tool := strings.TrimSpace(args[1])
	if mcpID == "" {
		return "", "", nil, apperrors.NewValidation("mcpId 不能为空")
	}
	if tool == "" {
		return "", "", nil, apperrors.NewValidation("工具名不能为空")
	}
	raw, err := cmd.Flags().GetString("params")
	if err != nil {
		return "", "", nil, err
	}
	trimmed := strings.TrimSpace(raw)
	if len(trimmed) > maxMCPPublishedParamsBytes {
		return "", "", nil, apperrors.NewValidation(fmt.Sprintf("--params 不能超过 %d 字节", maxMCPPublishedParamsBytes))
	}
	if err := jsonutil.RejectDuplicateObjectKeys([]byte(trimmed)); err != nil {
		return "", "", nil, apperrors.NewValidation("--params 必须是 JSON 对象")
	}
	var params map[string]any
	decoder := json.NewDecoder(strings.NewReader(trimmed))
	decoder.UseNumber()
	if err := decoder.Decode(&params); err != nil || params == nil {
		return "", "", nil, apperrors.NewValidation("--params 必须是 JSON 对象")
	}
	return mcpID, tool, params, nil
}

func resolvePublishedMCPEndpoint(ctx context.Context, caller edition.ToolCaller, mcpID string) (string, error) {
	if caller == nil {
		return "", fmt.Errorf("MCP tool caller is not configured")
	}
	mcpID = strings.TrimSpace(mcpID)
	if mcpID == "" {
		return "", apperrors.NewValidation("mcpId 不能为空")
	}
	result, err := caller.CallTool(ctx, mcpMetaServerID, mcpMetaURLTool, map[string]any{"mcpId": mcpID})
	if err != nil {
		return "", fmt.Errorf("获取 MCP 服务地址: %w", err)
	}
	if result == nil {
		return "", fmt.Errorf("MCP 元服务返回空结果")
	}
	for _, block := range result.Content {
		if block.Type != "text" || strings.TrimSpace(block.Text) == "" {
			continue
		}
		if err := jsonutil.RejectDuplicateObjectKeys([]byte(block.Text)); err != nil {
			return "", fmt.Errorf("MCP 元服务返回了无效 JSON: %w", err)
		}
		if err := apperrors.ClassifyMCPResponseText(block.Text); err != nil {
			return "", err
		}
		var payload map[string]any
		if err := json.Unmarshal([]byte(block.Text), &payload); err != nil {
			return "", fmt.Errorf("MCP 元服务返回了无效 JSON: %w", err)
		}
		endpoint := stringMapValue(payload, "mcpURL")
		if nested, ok := payload["result"].(map[string]any); ok {
			endpoint = firstNonEmpty(stringMapValue(nested, "mcpURL"), endpoint)
		}
		if endpoint == "" {
			return "", fmt.Errorf("MCP 元服务响应缺少 mcpURL")
		}
		return endpoint, nil
	}
	return "", fmt.Errorf("MCP 元服务返回空结果")
}

type endpointScopedPublishedMCPTransport struct {
	base   *transport.Client
	token  string
	runner executor.Runner
}

func (t endpointScopedPublishedMCPTransport) clientForEndpoint(ctx context.Context, endpoint string) *publishedmcp.Client {
	headers := resolvePublishedMCPRequestHeaders(ctx, t.runner, endpoint)
	return publishedmcp.New(t.base, t.token, headers)
}

func (t endpointScopedPublishedMCPTransport) Tools(ctx context.Context, endpoint string) (transport.ToolsListResult, error) {
	return t.clientForEndpoint(ctx, endpoint).Tools(ctx, endpoint)
}

func (t endpointScopedPublishedMCPTransport) InvokeValidated(ctx context.Context, endpoint, tool string, arguments map[string]any) (publishedmcp.ValidatedInvocationResult, error) {
	return t.clientForEndpoint(ctx, endpoint).InvokeValidated(ctx, endpoint, tool, arguments)
}

func newAuthenticatedMCPPublishedTransportFactory(runner executor.Runner, flags *GlobalFlags) mcpPublishedTransportFactory {
	return func(ctx context.Context) (mcpPublishedTransport, error) {
		base, token, err := resolveMCPPublishedTransportBase(ctx, runner, flags)
		if err != nil {
			return nil, err
		}
		return endpointScopedPublishedMCPTransport{
			base:   base,
			token:  token,
			runner: runner,
		}, nil
	}
}

func resolveMCPPublishedTransportBase(
	ctx context.Context,
	runner executor.Runner,
	flags *GlobalFlags,
) (*transport.Client, string, error) {
	explicitToken := ""
	if flags != nil {
		explicitToken = flags.Token
	}
	token, err := resolveRuntimeAuthToken(ctx, explicitToken)
	if err != nil {
		return nil, "", err
	}
	var base *transport.Client
	if runtime, ok := runner.(*runtimeRunner); ok {
		base = runtime.transport
	}
	if base == nil {
		base = transport.NewClient(nil)
	}
	if flags != nil && flags.Timeout > 0 {
		base = base.WithHTTPTimeout(time.Duration(flags.Timeout) * time.Second)
	}
	return base, token, nil
}

func resolveMCPPublishedClientConfig(
	ctx context.Context,
	runner executor.Runner,
	flags *GlobalFlags,
) (*transport.Client, string, map[string]string, error) {
	base, token, err := resolveMCPPublishedTransportBase(ctx, runner, flags)
	if err != nil {
		return nil, "", nil, err
	}
	if execctx.IsServerMode(ctx) {
		return base, token, requestHeaders(ctx, executor.Invocation{}), nil
	}
	return base, token, resolveIdentityHeaders(), nil
}

func stringMapValue(values map[string]any, key string) string {
	value, _ := values[key].(string)
	return strings.TrimSpace(value)
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value = strings.TrimSpace(value); value != "" {
			return value
		}
	}
	return ""
}
