// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package app

import (
	"crypto/rand"
	"errors"
	"maps"
	"strings"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd/contract"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/helpers"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/transport"
	"github.com/spf13/cobra"
)

const (
	contextWikiRebuildTool       = "rebuild_context_set_wiki"
	contextWikiRebuildStatusTool = "get_context_wiki_rebuild_status"
	contextWikiRebuildPath       = "ec wiki rebuild"
	contextWikiRebuildStatusPath = "ec wiki rebuild-status"
)

func newContextWikiRebuildCommand(runtime *contextRuntime, status bool) *cobra.Command {
	use, name, path, tool := "rebuild", "wiki_rebuild", contextWikiRebuildPath, contextWikiRebuildTool
	title := "按已保存的 Wiki 学习规则重建已有空间"
	long := "适用于启用 Wiki 的个人、团队或企业 Dataset 空间。先用 ec space edit --wiki-learning-instructions 保存规则，并用 ec stat 核对。用户选择仅对后续构建生效时，保存后结束。该命令使用空间已保存的规则，三项冻结规则的 JSON 总长由服务端校验，最多 8192 字节。先用 --dry-run 取得并保存 requestId，再通过 --request-id 提交并按提示由用户确认。若已有 taskId，直接查状态。若提交结果未知且无 taskId，经用户确认后用原 requestId 和空间 ID 获取原提交结果。新一轮重建使用新 requestId。"
	arg := corecmd.FlagSpec{Name: "request-id", Bind: "requestId", Trim: true, OmitEmpty: true,
		Usage: "同一重建操作的稳定键，最多 240 字节。省略时生成。提交结果未知时复用原键"}
	examples := []string{"dws ec wiki rebuild --context-set <空间UUID> --dry-run --format json",
		"dws ec wiki rebuild --context-set <空间UUID> --request-id <requestId> --format json"}
	avoid := "仅保存后续构建规则时使用 ec space edit。已有重建任务 ID 时使用 ec wiki rebuild-status 查询"
	safety := contract.SafetySpec{Effect: "write", Risk: "medium", Confirmation: "user_required", Idempotency: "idempotent"}
	if status {
		use, name, path, tool = "rebuild-status", "wiki_rebuild_status", contextWikiRebuildStatusPath, contextWikiRebuildStatusTool
		title = "查询 Wiki 重建任务的进度与切换结果"
		long = "传入同一空间 UUID 和 ec wiki rebuild 回执中的 taskId。仅 status=SUCCEEDED 且 outcome=REPLACED 表示新版已切换。成功后用 ec tree 回读新版目录，再用 ec read --context-set <空间UUID> --page-id <页面ID> 回读页面。FAILED、CANCELLED、INCOMPLETE 或 UNCONFIRMED 时保留回执中的 errorCode。"
		arg = contextRequiredFlag("task-id", "taskId", "重建回执中的任务 ID（必填）")
		examples = []string{"dws ec wiki rebuild-status --context-set <空间UUID> --task-id <taskId> --format json"}
		avoid = "查看来源或条目学习进度使用 ec item status"
		safety = contextReadSafety()
	}
	return newContextLeaf(corecmd.Spec{
		Use: use, Short: title, Long: long, Example: strings.Join(examples, "\n"),
		Flags: []corecmd.FlagSpec{contextScopeFlag(), arg}, Safety: safety, OutputRollout: output.RolloutUnifiedActive,
		Contract: corecmd.ContractDecl{
			Identity:    contract.ToolIdentitySpec{ProductID: "ec", Name: name, CanonicalPath: "ec." + name, CLIPath: path, PrimaryCLIPath: path},
			Description: title,
			Interface:   contextCompositeInterface("调用 10780 " + tool + "，按空间 UUID 限定请求范围，身份由网关注入"),
			DryRun:      &contract.DryRunSpec{PreviewKind: contract.DryRunPreviewRequest},
			Parameters:  []contract.ParamDecl{contextScopeParam(), {Name: arg.Name, Property: arg.Bind, Description: arg.Usage, Required: contextBoolPtr(arg.Required)}},
			Selection: contract.SelectionSpec{AgentSummary: title, UseWhen: []string{title}, Examples: examples,
				AvoidWhen: []string{avoid}},
			Result: contextResultSpec([]contract.ResultOutcome{contract.ResultOutcomeSuccess, contract.ResultOutcomePending, contract.ResultOutcomeFailure}, map[string]any{
				"contextSetId":    contextLearningField("string", "知识空间 UUID"),
				"taskId":          contextLearningField("string", "重建任务 ID"),
				"requestId":       contextLearningField("string", "原提交请求键"),
				"status":          contextLearningField("string", "任务状态"),
				"outcome":         contextLearningField("string", "新版切换结果"),
				"errorCode":       contextLearningField("string", "任务错误码"),
				"revision":        contextLearningField("integer", "服务端版本号"),
				"totalSteps":      contextLearningField("integer", "总步骤数"),
				"completedSteps":  contextLearningField("integer", "已完成步骤数"),
				"traceId":         contextLearningField("string", "服务端提供的跟踪标识"),
				"readbackCommand": contextLearningField("string", "查看新版 Wiki 目录的命令"),
				"tool":            contextLearningField("string", "预览的 MCP 工具"),
				"arguments":       map[string]any{"type": "object", "description": "dry-run 请求参数", "additionalProperties": true},
				"executed":        contextLearningField("boolean", "是否调用远端"),
			}),
		},
		Validate: func(cmd *cobra.Command, args []string) error {
			if err := contextValidateScope(cmd, args); err != nil {
				return err
			}
			if cmd.Flags().Changed("request-id") {
				key, _ := cmd.Flags().GetString("request-id")
				key = strings.TrimSpace(key)
				if key == "" || len(key) > 240 {
					return apperrors.NewValidation("--request-id 必须为 1～240 UTF-8 字节；省略时由 CLI 生成")
				}
			}
			return nil
		},
		ResultInvoke: func(c *corecmd.Ctx, args map[string]any) (output.CommandResult, error) {
			return invokeContextWikiRebuild(c, runtime, tool, args)
		},
	})
}

func contextWikiRebuildPayload(result transport.ToolCallResult) (map[string]any, error) {
	payload, err := contextBusinessPayload(result)
	if err != nil {
		return nil, err
	}
	receipt := payload
	if _, wrapped := payload["result"]; wrapped {
		receipt, err = contextUnwrapBusinessPayload(payload)
		if err != nil {
			return nil, err
		}
	}
	receipt = maps.Clone(receipt)
	delete(receipt, "success")
	if trace := contextBusinessTraceID(receipt, payload); trace != "" {
		receipt["traceId"] = trace
	}
	return receipt, nil
}

func invokeContextWikiRebuild(c *corecmd.Ctx, runtime *contextRuntime, tool string, args map[string]any) (output.CommandResult, error) {
	submit := tool == contextWikiRebuildTool
	if submit && args["requestId"] == nil {
		args["requestId"] = "dws-wiki-" + rand.Text()
	}
	if runtime.dryRun() {
		return output.Success(map[string]any{"tool": tool, "arguments": args, "executed": false}, output.WithDryRun()), nil
	}
	ctx := c.Command().Context()
	id := stringMapValue(args, "contextSetId")
	session, err := runtime.session(ctx, contextSourceMCPID, []string{id})
	if err != nil {
		return nil, err
	}
	receipt, err := session.call(ctx, tool, args)
	if err != nil {
		var typed *apperrors.Error
		if errors.As(err, &typed) && typed.Reason == "published_mcp_tool_not_found" {
			return nil, apperrors.NewDiscovery("当前 MCP 版本未开放 Wiki 重建工具，请求尚未发送",
				apperrors.WithReason("context_wiki_rebuild_contract_unavailable"), apperrors.WithExecutionStarted(false),
				apperrors.WithActions("dws mcp published tools "+contextSourceMCPID+" --format json"))
		}
		if submit {
			return nil, contextWikiRebuildSubmissionError(err, args)
		}
		return nil, err
	}
	result, err := contextWikiRebuildResult(id, args, receipt)
	if submit {
		err = contextWikiRebuildSubmissionError(err, args)
	}
	return result, err
}

func contextWikiRebuildResult(id string, args, receipt map[string]any) (output.CommandResult, error) {
	task := stringMapValue(receipt, "taskId")
	status := stringMapValue(receipt, "status")
	outcome := stringMapValue(receipt, "outcome")
	if stringMapValue(receipt, "contextSetId") != id || task == "" ||
		(args["taskId"] != nil && task != args["taskId"]) ||
		(args["requestId"] != nil && receipt["requestId"] != args["requestId"]) {
		return nil, apperrors.NewAPI("Wiki 重建回执缺少匹配的空间或任务标识",
			apperrors.WithReason("context_wiki_rebuild_receipt_mismatch"), apperrors.WithTraceID(contextBusinessTraceID(receipt)))
	}
	// Recovery commands may be copied into cmd.exe or PowerShell. Keep non-portable IDs as data only.
	safeSpace := contextRecoverySafeID(id)
	if status == "SUCCEEDED" && outcome == "REPLACED" {
		delete(receipt, "readbackCommand")
		if safeSpace {
			receipt["readbackCommand"] = "dws ec tree --context-set " + id + " --format json"
		}
		return output.Success(receipt), nil
	}
	var query string
	if safeSpace && helpers.ShellQuoteArg(task) == task {
		query = "dws " + contextWikiRebuildStatusPath + " --context-set " + id + " --task-id " + task + " --format json"
	}
	switch status {
	case "WAITING_INPUT", "QUEUED", "PENDING", "PREPARING", "RUNNING", "CANCELLING":
		if outcome == "PENDING" {
			return output.Pending(receipt, &output.OperationInfo{ID: task, State: status, NextCommand: firstNonEmpty(query, "dws "+contextWikiRebuildStatusPath+" --help")}), nil
		}
	}
	reason, message := "context_wiki_rebuild_unconfirmed", "Wiki 重建的新版切换结果尚未确认"
	if status == "FAILED" || status == "CANCELLED" || outcome == "INCOMPLETE" {
		reason, message = "context_wiki_rebuild_failed", "本轮 Wiki 重建未完成切换"
	}
	code := stringMapValue(receipt, "errorCode")
	options := []apperrors.Option{
		apperrors.WithReason(reason), apperrors.WithRetryable(false), apperrors.WithDetails(receipt),
		apperrors.WithServerDiag(apperrors.ServerDiagnostics{TraceID: contextBusinessTraceID(receipt), ServerErrorCode: code}),
	}
	var actions []string
	if code == "InvalidReuildSources" {
		options = append(options, apperrors.WithHint("检查目标空间可用于重建的来源。资料就绪后，经用户确认以新的 requestId 发起新一轮重建。"))
		if safeSpace {
			actions = append(actions, "dws ec source ls --context-set "+id+" --format json")
		}
	}
	if query != "" {
		actions = append(actions, query)
	}
	options = append(options, apperrors.WithActions(actions...))
	return nil, apperrors.NewAPI(message, options...)
}

func contextWikiRebuildSubmissionError(err error, args map[string]any) error {
	var typed *apperrors.Error
	if !errors.As(err, &typed) {
		return err
	}
	switch typed.Reason {
	case "published_mcp_execution_unknown", "context_invalid_response", "context_empty_response",
		"context_output_contract_missing", "context_wiki_rebuild_receipt_mismatch", "context_tool_error":
		copy := *typed
		copy.Cause = err
		copy.Details = maps.Clone(typed.Details)
		if copy.Details == nil {
			copy.Details = map[string]any{}
		}
		id, key := stringMapValue(args, "contextSetId"), stringMapValue(args, "requestId")
		copy.Details["contextSetId"], copy.Details["requestId"] = id, key
		copy.Actions = nil
		if contextRecoverySafeID(id) && helpers.ShellQuoteArg(key) == key {
			copy.Actions = []string{"dws " + contextWikiRebuildPath + " --context-set " + id + " --request-id " + key + " --format json"}
		}
		copy.Hint = "如已有 taskId，先查询原任务状态。未取得 taskId 时，请用户确认后用原空间 ID 和 requestId 幂等获取原提交结果。"
		return &copy
	}
	if typed.Reason == "context_business_error" && typed.ServerDiag.ServerErrorCode == "INVALID_ARGUMENT" {
		copy := *typed
		copy.Cause = err
		copy.Hint = "检查当前空间 ID 和 requestId，并用 ec stat 核对已保存规则。用于重建的三项冻结规则 JSON 总长上限为 8192 字节。"
		copy.Actions = nil
		if id := stringMapValue(args, "contextSetId"); contextRecoverySafeID(id) {
			copy.Actions = []string{contextSpaceStatCommand(id)}
		}
		return &copy
	}
	return err
}
