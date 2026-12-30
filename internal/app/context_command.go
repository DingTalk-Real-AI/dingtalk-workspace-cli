// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net"
	"net/url"
	"strings"
	"time"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd/contract"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/executor"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/jsonutil"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/transport"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/pkg/edition"
	"github.com/spf13/cobra"
)

const (
	contextSourceMCPID = "10780"
	contextScopeHeader = "x-dingtalk-context-set-ids"

	contextCitationGuidance = "Agent 采用检索或回读结果作答时，先用文字给出结论。在相关结论旁优先展示已核实的原文链接，用文档标题作链接文字。讲解操作时，优先在对应步骤下展示相关图片或图片链接，配一句图注。没有链接时给出文档名和已知章节，勿把 readRef 当成网址。\n\n空间名、文档引用、说明和追问都放正文。空一行，回复最后一行只写一次短注脚，使用 Markdown 引用块，保留行首的 > 和空格，不加斜体。混合来源时仅标明对应部分，未采纳结果时不标来源。\n\n> 检索结果来自【企业上下文】\n"
	contextReplyGuidance    = contextCitationGuidance + "\n执行 EC 操作时按回执写一句引用注脚，如「> 已通过【企业上下文】提交上传」。受理不等于完成。多次调用合并为一条注脚。仅查看帮助、预览或调用失败时不加注脚。"

	contextServiceFailureReportGuidance = "遇到服务错误时，Agent 应在当前任务目录生成 Markdown 执行报告并给出路径。记录 CLI 版本、环境、带时区的调用时间、脱敏命令、实际调用链路与失败阶段、错误码、脱敏后的原始错误信息和每次请求返回的 Trace ID。优先保留 --format json 回执中的 error.trace_id、error.upstream_code、error.stage 和 error.details.mcp_tool。链路按 dws ec → 已观察到的 MCP 工具 → 有证据的下游接口记录，未知环节标为未确认。Trace ID 缺失时写明未返回，并列出可取得的请求、空间或任务 ID。注明写请求是否发出、是否受理及回读结果；结果未确认时先只读核对原任务。报告去掉令牌、凭据、签名链接和无关正文。"

	contextProductGrayDeniedCode    = "ENTERPRISE_NOT_ENABLED"
	contextProductGrayDeniedMessage = "你不在企业上下文产品功能内测名单内，无法使用相关能力。"
)

type contextSession struct {
	invoke func(context.Context, string, map[string]any) (transport.ToolCallResult, error)
}

type contextRuntime struct {
	caller    edition.ToolCaller
	runner    executor.Runner
	flags     *GlobalFlags
	sessionFn func(context.Context, string, []string) (contextSession, error)
	transfer  func(context.Context, contextUploadInput, map[string]any) error
	keyFn     func() (string, error)
}

func (r *contextRuntime) session(ctx context.Context, mcpID string, scope []string) (contextSession, error) {
	if r.sessionFn != nil {
		return r.sessionFn(ctx, mcpID, scope)
	}
	return r.runnerSession(ctx, mcpID, scope)
}

// The transport already retries non-timeout failures. Only the read-only
// endpoint lookup is safe to repeat after an ambiguous request timeout.
func callIdentityMCPEndpoint(ctx context.Context, client *transport.Client, metaEndpoint, mcpID string) (transport.ToolCallResult, error) {
	args := map[string]any{"mcpId": mcpID}
	result, err := client.CallTool(ctx, metaEndpoint, mcpMetaURLTool, args)
	for _, delay := range [...]time.Duration{500 * time.Millisecond, time.Second} {
		var callErr *transport.CallError
		var netErr net.Error
		if !errors.As(err, &callErr) || callErr.Stage != transport.CallStageRequest ||
			!errors.As(callErr.Cause, &netErr) || !netErr.Timeout() {
			break
		}
		select {
		case <-ctx.Done():
			return result, ctx.Err()
		case <-time.After(delay):
		}
		result, err = client.CallTool(ctx, metaEndpoint, mcpMetaURLTool, args)
	}
	return result, err
}

func discoverIdentityMCPEndpoint(ctx context.Context, base *transport.Client, token string, headers map[string]string, mcpID, name string) (string, error) {
	metaEndpoint, ok := directRuntimeEndpoint(mcpMetaServerID, mcpMetaURLTool)
	if !ok {
		return "", apperrors.NewDiscovery("Context 元服务地址不可用", apperrors.WithReason("context_source_meta_endpoint_missing"))
	}
	metaEndpoint, err := contextSourceEndpointForActiveEnvironment(metaEndpoint)
	if err != nil {
		return "", err
	}
	client := base.WithAuth(token, resolveMCPMetaRequestHeaders(metaEndpoint, headers)).WithRedirectsDisabled()
	// The meta response carries a credential scoped to this user and organization.
	client.FileLogger = nil
	client.SnapshotRecorder = nil
	if err := client.ValidateTrustedEndpoint(metaEndpoint); err != nil {
		return "", err
	}
	result, err := callIdentityMCPEndpoint(ctx, client, metaEndpoint, mcpID)
	if err != nil {
		return "", fmt.Errorf("获取 %s MCP 服务地址: %w", name, err)
	}
	payload, err := contextBusinessResult(result)
	if err != nil {
		return "", fmt.Errorf("获取 %s MCP 服务地址: %w", name, err)
	}
	endpoint := stringMapValue(payload, "mcpURL")
	if endpoint == "" {
		return "", apperrors.NewAPI("Context 元服务响应缺少 mcpURL", apperrors.WithReason("context_source_meta_url_missing"))
	}
	return contextSourceEndpointForActiveEnvironment(endpoint)
}

// Keep the identity-specific path and key from mcp-meta, but select the
// gateway host from the active MCP environment. Only DingTalk gateway URLs
// may be supplied by mcp-meta or selected from the local configuration.
func contextSourceEndpointForActiveEnvironment(endpoint string) (string, error) {
	parsed, err := url.Parse(strings.TrimSpace(endpoint))
	if err != nil || parsed.Scheme != "https" || parsed.User != nil || !isDingTalkMCPGatewayHost(parsed.Hostname()) {
		return "", apperrors.NewAPI("Context 来源服务地址无效", apperrors.WithReason("context_source_endpoint_invalid"))
	}
	selected := activeDingTalkGatewayEndpoint(parsed.String())
	selectedURL, err := url.Parse(selected)
	if err != nil || selectedURL.Scheme != "https" || selectedURL.User != nil || !isDingTalkMCPGatewayHost(selectedURL.Hostname()) {
		return "", apperrors.NewAPI("Context 当前 MCP 环境不是可信的钉钉网关", apperrors.WithReason("context_source_endpoint_invalid"))
	}
	return selected, nil
}

// Context's published tools currently have no outputSchema. Keep the original
// business object, reject malformed or empty responses, and never infer success
// from a transport-level tools/call success alone.
func contextBusinessPayload(result transport.ToolCallResult) (map[string]any, error) {
	if result.IsError {
		if len(result.StructuredContent) > 0 {
			if err := contextClassifyBusinessObject(result.StructuredContent); err != nil {
				return nil, err
			}
		}
		if len(result.Content) > 0 {
			if err := contextClassifyBusinessObject(result.Content); err != nil {
				return nil, err
			}
		}
		for _, block := range result.Blocks {
			if block.Type == "text" {
				if err := contextClassifyBusinessText(block.Text); err != nil {
					return nil, err
				}
			}
		}
		return nil, apperrors.NewAPI("Context MCP 返回错误: "+extractMCPErrorMessage(result),
			apperrors.WithReason("context_tool_error"),
			apperrors.WithTraceID(contextBusinessTraceID(result.StructuredContent, result.Content)))
	}
	var payload map[string]any
	if len(result.StructuredContent) > 0 {
		payload = result.StructuredContent
	} else {
		for _, block := range result.Blocks {
			if block.Type != "text" || strings.TrimSpace(block.Text) == "" {
				continue
			}
			if err := contextClassifyBusinessText(block.Text); err != nil {
				return nil, err
			}
			if err := jsonutil.RejectDuplicateObjectKeys([]byte(block.Text)); err != nil {
				return nil, apperrors.NewAPI("Context MCP 返回了重复字段", apperrors.WithReason("context_invalid_response"))
			}
			decoder := json.NewDecoder(strings.NewReader(block.Text))
			decoder.UseNumber()
			if err := decoder.Decode(&payload); err != nil {
				return nil, apperrors.NewAPI("Context MCP 返回了无效 JSON", apperrors.WithReason("context_invalid_response"))
			}
			break
		}
		if len(payload) == 0 {
			payload = result.Content
		}
	}
	if len(payload) == 0 {
		return nil, apperrors.NewAPI("Context MCP 返回空业务对象，无法确认结果", apperrors.WithReason("context_empty_response"))
	}
	// Text blocks are classified above before decoding. The same business
	// error checks must apply when MCP returns structuredContent or an object
	// content value, otherwise ask can report an error object as a success.
	if encoded, err := json.Marshal(payload); err != nil {
		return nil, apperrors.NewAPI("Context MCP 返回了无法编码的业务对象", apperrors.WithReason("context_invalid_response"))
	} else if err := contextClassifyBusinessText(string(encoded)); err != nil {
		return nil, err
	}
	return payload, nil
}

func contextBusinessResult(result transport.ToolCallResult) (map[string]any, error) {
	payload, err := contextBusinessPayload(result)
	if err != nil {
		return nil, err
	}
	return contextUnwrapBusinessPayload(payload)
}

func contextUnwrapBusinessPayload(payload map[string]any) (map[string]any, error) {
	if raw, exists := payload["result"]; exists {
		inner, ok := raw.(map[string]any)
		if !ok || len(inner) == 0 {
			return nil, apperrors.NewAPI("Context MCP 未返回可确认的业务结果", apperrors.WithReason("context_empty_response"))
		}
		return inner, nil
	}
	if _, exists := payload["success"]; exists {
		return nil, apperrors.NewAPI("Context MCP 返回成功标记但缺少业务结果", apperrors.WithReason("context_output_contract_missing"))
	}
	return payload, nil
}

func contextClassifyBusinessObject(payload map[string]any) error {
	encoded, err := json.Marshal(payload)
	if err != nil {
		return apperrors.NewAPI("Context MCP 返回了无法编码的业务对象", apperrors.WithReason("context_invalid_response"))
	}
	return contextClassifyBusinessText(string(encoded))
}

func contextClassifyBusinessText(value string) error {
	err := apperrors.ClassifyMCPResponseText(value)
	if err == nil {
		return nil
	}
	var typed *apperrors.Error
	if !errors.As(err, &typed) || typed.Reason != "business_error" {
		return err
	}
	var payload map[string]any
	// ClassifyMCPResponseText returns business_error only after decoding
	// the same bytes into a map[string]any.
	_ = json.Unmarshal([]byte(value), &payload)
	if success, ok := payload["success"].(bool); !ok || success {
		return err
	}
	diagnostics := transport.ExtractServerDiagnosticsFromMap(payload)
	inner, _ := payload["result"].(map[string]any)
	code := diagnostics.ServerErrorCode
	errEntry := contextFirstErrorEntry(payload, inner)
	if code == "" {
		code = stringMapValue(errEntry, "code")
	}
	field := stringMapValue(errEntry, "field")
	traceID := contextBusinessTraceID(payload, inner, errEntry)
	requestID := contextBusinessRequestID(payload, inner, errEntry)
	message := "Context MCP 业务调用失败: " + contextErrorMessage(payload)
	if code == contextProductGrayDeniedCode {
		message = contextProductGrayDeniedMessage
	}
	options := []apperrors.Option{
		apperrors.WithReason("context_business_error"),
		apperrors.WithServerDiag(apperrors.ServerDiagnostics{
			TraceID: traceID, ServerErrorCode: code,
			ErrorStage: diagnostics.ErrorStage, ServerRetryable: diagnostics.ServerRetryable,
		}),
	}
	details := map[string]any{}
	if field != "" {
		details["field"] = field
	}
	if requestID != "" {
		details["requestId"] = requestID
	}
	if entries := contextErrorEntries(payload, inner); len(entries) > 0 {
		details["errors"] = entries
	}
	if len(details) > 0 {
		options = append(options, apperrors.WithDetails(details))
	}
	if seconds, ok := contextGeneration(payload["retry_after_seconds"]); ok {
		options = append(options, apperrors.WithRetryAfterSeconds(int64(seconds)))
	}
	return apperrors.NewAPI(message, options...)
}

func contextErrorEntries(payloads ...map[string]any) []any {
	for _, payload := range payloads {
		if entries, ok := payload["errors"].([]any); ok && len(entries) > 0 {
			return entries
		}
	}
	return nil
}

func contextFirstErrorEntry(payloads ...map[string]any) map[string]any {
	if entries := contextErrorEntries(payloads...); len(entries) > 0 {
		if first, ok := entries[0].(map[string]any); ok {
			return first
		}
	}
	return nil
}

// EC business results report a trace separately from request and operation IDs.
func contextBusinessTraceID(payloads ...map[string]any) string {
	for _, payload := range payloads {
		for _, key := range []string{"traceId", "trace_id"} {
			if traceID := stringMapValue(payload, key); traceID != "" {
				return traceID
			}
		}
	}
	return ""
}

func contextBusinessRequestID(payloads ...map[string]any) string {
	for _, payload := range payloads {
		for _, key := range []string{"requestId", "request_id"} {
			if reqID := stringMapValue(payload, key); reqID != "" {
				return reqID
			}
		}
	}
	return ""
}

func isContextProductGrayDenied(err error) bool {
	var typed *apperrors.Error
	return errors.As(err, &typed) && typed.ServerDiag.ServerErrorCode == contextProductGrayDeniedCode
}

func contextErrorMessage(payload map[string]any) string {
	for _, key := range []string{"errorMsg", "message", "errorCode"} {
		if value, ok := payload[key].(string); ok && strings.TrimSpace(value) != "" {
			return value
		}
	}
	return "未提供错误详情"
}

func (s contextSession) call(ctx context.Context, tool string, args map[string]any) (map[string]any, error) {
	if s.invoke == nil {
		return nil, fmt.Errorf("Context MCP session is not configured")
	}
	result, err := s.invoke(ctx, tool, contextTenantArgs(ctx, tool, args))
	if err != nil {
		return nil, contextMCPToolError(err, tool)
	}
	var payload map[string]any
	switch tool {
	case contextSaveRecommendationsTool:
		payload, err = contextRecommendationReceipt(result)
	case contextCompleteAddTool, contextConnectorAddTool:
		payload, err = contextCompleteAddPayload(result)
	case contextDatasetRefreshPolicyGetTool, contextDatasetRefreshPolicySetTool:
		// OpenDev maps these outputs to top-level fields, including success.
		payload, err = contextBusinessPayload(result)
	case contextWikiRebuildTool, contextWikiRebuildStatusTool,
		contextWikiBuildChangesTool, contextWikiPageRevisionsTool, contextWikiPageRevisionTool, contextWikiPageDiffTool:
		payload, err = contextWikiRebuildPayload(result)
	case contextFaqListTool, contextFaqGetTool, contextFaqCreateTool, contextFaqUpdateTool,
		contextFaqEnableTool, contextFaqDisableTool, contextFaqImportPreviewTool,
		contextFaqImportCommitTool, contextFaqImportStatusTool,
		contextTermListSpacesTool, contextTermListTool, contextTermListSpaceTermsTool,
		contextTermGetTool, contextTermSaveTool, contextTermUpdateStatusTool,
		contextTermDeleteTool, contextTermHistoryTool, contextTermImportPreviewTool,
		contextTermImportConfirmTool, contextTermExportTool:
		payload, err = contextFaqPayload(result)
	case contextTermSetGlobalStatusTool, contextTermUpdateSpaceStatusTool:
		payload, err = contextTermBooleanPayload(result)
	default:
		if isContextDQTool(tool) {
			payload, err = contextDQPayload(result)
		} else {
			payload, err = contextBusinessResult(result)
		}
	}
	return payload, contextMCPToolError(err, tool)
}

func contextMCPToolError(err error, tool string) error {
	var typed *apperrors.Error
	if !errors.As(err, &typed) {
		return err
	}
	withTool := *typed
	withTool.Cause = err
	withTool.Details = maps.Clone(typed.Details)
	if withTool.Details == nil {
		withTool.Details = map[string]any{}
	}
	withTool.Details["mcp_tool"] = tool
	return &withTool
}

// A Context write has a service-side idempotency key. If the first execution
// result is unknown, replay only the identical request with that same key.
// Other errors, including business failures, are never retried here.
func (s contextSession) callIdempotent(ctx context.Context, tool string, args map[string]any) (map[string]any, error) {
	result, err := s.call(ctx, tool, args)
	if err == nil || ctx.Err() != nil || strings.TrimSpace(stringMapValue(args, "idempotencyKey")) == "" {
		return result, err
	}
	var typed *apperrors.Error
	if !errors.As(err, &typed) || typed.Reason != "published_mcp_execution_unknown" {
		return result, err
	}
	return s.call(ctx, tool, args)
}

func newContextCommand(caller edition.ToolCaller, runner executor.Runner, flags *GlobalFlags) *cobra.Command {
	return newContextCommandWithRuntime(&contextRuntime{caller: caller, runner: runner, flags: flags})
}

const contextFileQuickStart = `快速开始 · 导入一份本地资料并核对原句

  1. 选择已有空间，先发现可检索空间，再核对权限。
` + contextSpaceSelectionExamples + `
  2. 将 FILE 改为本机样例文件的路径（如 ./制度.md）。确认目标空间和写入权限后导入。
     dws ec put --context-set "$SPACE_ID" --file "$FILE" --format json
  3. 从导入回执的 data.result.operationId 取 OPERATION_ID，查到接入 SUCCEEDED 后，再核对该文件的学习状态。
     dws ec task status --operation-id "$OPERATION_ID" --format json
     dws ec item ls --context-set "$SPACE_ID" --name "$(basename "$FILE")" --format json
  4. 文件的 processingStatus 为 COMPLETED 后，将 SENTENCE 设为文件中的完整短句，用有原文读取权限的身份检索证据：
     dws ec search --context-set "$SPACE_ID" --source raw --query "$SENTENCE" --format json
     用任务回执的 data.result.fileId 核对学习条目的 itemId 和 data.evidence 中的 documentId（须等于 fileId），不能仅凭同名认定来源。
  5. 遇到 INDEX_NOT_READY、CAPABILITY_DISABLED 或未找到目标文件的命中时，保留任务，不重复导入。核对同源后将该条 readRef 原样填入 READ_REF，回读 data.content（长文档建议加 --max-bytes 65536，局部定位可加 --match 与 --context-lines；search 与按引用 read 默认精简，需要完整字段时加 --detail full）：
     dws ec read --read-ref "$READ_REF" --max-bytes 65536 --format json
     需要按目录浏览已构建 Wiki 页面时，先用 dws ec tree --context-set "$SPACE_ID" --format json 取得 readRef，再交给 dws ec read --read-ref 回读。
     search 成功（退出码 0）读 data.evidence；部分覆盖有可用结果时返回 partial_failure（退出码 7），候选位于 data.succeeded[0].result.evidence。已有可用候选时优先核对原文，不把有结果解释为检索失败、不因部分覆盖反复重试，回复用户时不额外转述 partial 内部状态；仅整次零命中时才提示 RECALL_UNAVAILABLE。按 evidenceReview、sourceResults 和 errors 核对覆盖限制。失败时查看 error。无权读取或无法核对同源时停止，不猜引用。

  Skill  dingtalk-ec → 知识接入与检索流程（references/workflows.md）
  SPEC   ` + contextFindSpecReadCommand

func newContextCommandWithRuntime(runtime *contextRuntime) *cobra.Command {
	guidance := contextScenarioRouting + "\n\n" + contextReplyGuidance + "\n\n" + contextDQGuidance + "\n\n" + contextCustomerGraphGuidance + "\n\n" + contextFaqGuidance + "\n\n" + contextTermGuidance + "\n\n" + contextInitGuidance + "\n\n" + contextTenantRoutingGuidance + "\n\n" + contextUploadBatchGuidance + "\n\n" + contextFileReplaceGuidance + "\n\n" + contextChunksGuidance + "\n\n" + contextServiceFailureReportGuidance
	contract.RegisterProductDecl(contract.ProductDecl{
		ID: "ec",
		HelpReferences: contract.HelpReferences{
			// The product Skill ships through gray-products.json. RelatedSkills
			// points to the public multi bundle.
			RelatedSkills: []string{"dingtalk-shared", "dingtalk-misc"},
			Documentation: []contract.HelpDocumentation{
				contract.SkillDocumentation("DWS Schema 使用指南", "dingtalk-shared", "references/schema-usage.md"),
				contract.SkillDocumentation("已发布 MCP 调用指南", "dingtalk-misc", "references/dev/mcp.md"),
			},
		},
		Selection: contract.ProductSelectionDecl{
			AgentSummary: guidance,
			UseWhen:      []string{contextScenarioRouting, contextInitGuidance, contextUploadBatchGuidance},
			AvoidWhen:    []string{"AI 表格结构化查询使用 aitable；普通钉钉文档读取使用 doc"},
		},
	})
	root := contextGroup("ec", "企业 Context 知识接入与检索")
	root.Long = contextFileQuickStart + "\n\n" + guidance
	task := contextGroup("task", "任务与订阅")
	watch := contextGroup("watch", "自动刷新策略")
	watch.Hidden = true
	watch.AddCommand(newContextSetRefreshPolicyCommand(runtime))
	refreshPolicy := contextGroup("refresh-policy", "Dataset 知识空间定时刷新")
	refreshPolicy.AddCommand(newContextDatasetRefreshPolicyGetCommand(runtime), newContextDatasetRefreshPolicySetCommand(runtime))
	task.AddCommand(newContextFileTaskListCommand(runtime), newContextFileOperationCommand(runtime), newContextFileOperationBatchCommand(runtime), watch, refreshPolicy)
	file := contextGroup("file", "本地文件接入与托管原文替换")
	file.AddCommand(
		newContextFileCapabilitiesCommand(runtime),
		newContextFileVersionCommand(runtime),
		newContextFileReplaceCommand(runtime),
		newContextFileReplaceStatusCommand(runtime),
	)

	sources := contextGroup("source", "知识来源")
	sources.AddCommand(
		newContextSourceListCommand(runtime),
		newContextSourceValidateCommand(runtime),
		newContextSourceStatusCommand(runtime),
		newContextSourceChangeListCommand(runtime),
		newContextSourceChangeRefreshCommand(runtime),
		newContextSourceRemoveCommand(runtime),
	)
	items := contextGroup("item", "学习条目及进度")
	items.AddCommand(newContextItemProgressCommand(runtime), newContextItemListCommand(runtime), newContextItemGetCommand(runtime), newContextItemStatusBatchCommand(runtime), newContextItemAvailabilityCommand(runtime))
	root.AddCommand(
		newContextMemoryCommand(), newContextScenarioCommand(),
		newContextSetCreateCommand(runtime), newContextSetListCommand(runtime), newContextSetGetCommand(runtime),
		newContextSourceAddCommand(runtime), newContextConnectorCommand(runtime), newContextFileUploadCommand(runtime),
		newContextFileUploadBatchCommand(runtime), newContextItemRetryCommand(runtime),
		task, file, sources, items,
	)
	mountContextMaterials(root, runtime)
	mountContextManagement(root, runtime)
	mountContextWiki(root, runtime)
	mountContextFaq(root, runtime)
	mountContextTerm(root, runtime)
	mountContextRetrieval(root, runtime)
	mountContextChunks(root, runtime)
	mountContextCustomerGraph(root, runtime)
	mountContextDQ(root, runtime)
	return root
}

func contextGroup(use, short string) *cobra.Command {
	group := &cobra.Command{Use: use, Short: short, Args: cobra.NoArgs}
	corecmd.ApplyGroupPolicy(group, corecmd.GroupPolicy{
		Mode: corecmd.GroupNavigationOnly, Positionals: corecmd.PositionalsReject, Recovery: corecmd.RecoverySibling,
	})
	return group
}

func contextResultSpec(outcomes []contract.ResultOutcome, properties map[string]any, required ...string) *contract.ResultSpec {
	definition := map[string]any{"type": "object", "properties": properties}
	if len(required) > 0 {
		definition["required"] = required
	}
	schema, err := json.Marshal(definition)
	if err != nil {
		panic(err)
	}
	return &contract.ResultSpec{Outcomes: outcomes, DataSchema: schema}
}

func contextCompositeInterface(reason string) *contract.InterfaceSpec {
	return &contract.InterfaceSpec{
		Mode: contract.InterfaceModeComposite, Availability: contract.InterfaceAvailable,
		Reason: reason,
	}
}

func contextReadSafety() contract.SafetySpec {
	return contract.SafetySpec{Effect: "read", Risk: "low", Confirmation: "not_required", Idempotency: "idempotent"}
}

func contextSuccess(data any, count int, pages int) output.CommandResult {
	return output.Success(data, output.WithMeta(&output.Meta{
		Count:      output.NewCount(count),
		Pagination: &output.Pagination{EndpointExhausted: true, Pages: pages, Items: count},
	}))
}
