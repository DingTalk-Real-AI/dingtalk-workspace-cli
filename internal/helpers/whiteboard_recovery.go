// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0

package helpers

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"strings"

	"github.com/spf13/cobra"

	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	whiteboardcore "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/whiteboard"
)

// The update request has already been issued. Missing or undecodable business
// data cannot prove either rejection or commitment. Preserve only the original
// recovery identity, without inventing a receipt or exposing the node payload.
func whiteboardUnconfirmedUpdateResponse(toolName string, args map[string]any, cause error) error {
	reason := "empty_tool_response"
	if cause != nil {
		reason = "malformed_tool_response"
	}
	details := make(map[string]any)
	for _, key := range []string{"nodeId", "partId", "pageId", "requestId", "expectedRevision", "mode"} {
		if value, present := args[key]; present {
			details[key] = value
		}
	}
	return apperrors.NewAPI("白板写入未返回有效业务结果；远端效果未知",
		apperrors.WithOperation(whiteboardServerID+"/"+toolName),
		apperrors.WithOrigin("mcp"),
		apperrors.WithFailureStage("response_validation"),
		apperrors.WithExecutionStarted(true),
		apperrors.WithRetryable(false),
		apperrors.WithReason(reason),
		apperrors.WithHint("保留原目标和 requestId，只读对账；不要重发写入或更换 requestId"),
		apperrors.WithDetails(details),
		apperrors.WithCause(cause),
	)
}

// WithWhiteboardRecovery adds domain guidance at a known whiteboard invocation
// boundary. Never call it from generic MCP parsing: these server codes are not
// globally unique. Auth, transport and already-guided failures pass unchanged.
func WithWhiteboardRecovery(err error) error {
	if typed, ok := err.(*apperrors.Error); ok && typed != nil && typed.Category == apperrors.CategoryAPI && typed.ServerKey == whiteboardServerID && typed.ServerDiag.FriendlyHint == "" {
		if hint := whiteboardRecoverySuggestion(typed.ServerDiag.ServerErrorCode); hint != "" {
			projected := *typed
			projected.Hint = hint
			projected.Cause = err
			return &projected
		}
	}
	failure, ok := err.(*CLIError)
	if !ok || failure == nil || failure.Code != CodeMCPToolError || failure.Suggestion != "" {
		return err
	}
	hint := whiteboardRecoverySuggestion(failure.ServerCode)
	if hint == "" {
		return err
	}
	// Do not mutate a caller-owned error. Preserve its metadata and retain the
	// original instance in the cause chain, including any underlying cancellation.
	projected := *failure
	projected.Suggestion = hint
	projected.Cause = err
	return &projected
}

func whiteboardRecoverySuggestion(code string) string {
	switch code {
	case "SCHEMA_INVALID", "OVERWRITE_UNSAFE":
		return whiteboardcore.ContentWriteText("根据服务端字段路径修正 OpenNodes；重新 render/+diff 并确认后提交，不要原样重试", "根据服务端字段路径修正 OpenNodes，检查更新范围，不要原样重试")
	case "REVISION_MISMATCH":
		return whiteboardcore.ContentWriteText("白板已有新版本：重新 query 获取 revision，重新生成差异并确认；不要只替换 expectedRevision 重提旧请求", "白板已有新版本：重新 query 获取 revision 并检查冲突；不要只替换 expectedRevision 重提旧请求")
	case "STATE_TIMEOUT", "COMMIT_FAILED", "CREATE_RESULT_UNKNOWN", "WHITEBOARD_COMMIT_UNKNOWN", "WHITEBOARD_COMMITTED_UNVERIFIED", "WHITEBOARD_RECOVERY_UNAVAILABLE", "WHITEBOARD_RECEIPT_UNSUPPORTED":
		return "白板写入结果需要核实：先查询最终内容和 revision，保留原 requestId；不要自动重发或更换 requestId"
	case "CHECKPOINT_INVALID", "CHECKPOINT_DECODE_FAILED", "CHECKPOINT_HYDRATION_FAILED":
		return "白板 Checkpoint 读取失败；保留 traceId 和服务端诊断联系维护者，不要改用 overwrite 或清空白板"
	default:
		return ""
	}
}

func WhiteboardUpdateFailure(cmd *cobra.Command, tool string, args map[string]any, err error) *apperrors.Error {
	if tool != whiteboardUpdateTool && tool != standaloneWhiteboardUpdateTool {
		return nil
	}
	var failure apperrors.Error
	switch original := err.(type) {
	case *apperrors.Error:
		if original == nil || original.Category != apperrors.CategoryAPI || original.ServerKey != whiteboardServerID {
			return nil
		}
		failure = *original
	case *CLIError:
		if original == nil || original.Code != CodeMCPToolError {
			return nil
		}
		failure = apperrors.Error{Category: apperrors.CategoryAPI, ServerKey: whiteboardServerID, Operation: "tools/call", Reason: "business_error"}
		failure.ServerDiag.ServerErrorCode = original.ServerCode
	default:
		return nil
	}
	switch failure.ServerDiag.ServerErrorCode {
	case "WHITEBOARD_RECOVERY_UNAVAILABLE":
		failure.Message = "白板写入回执暂不可核实，不能判定是否已提交"
	case "STATE_PROVIDER_UNAVAILABLE":
		failure.Message = "白板写入服务暂不可用，未取得成功回执"
	default:
		return nil
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return nil
	}
	if legacy, ok := err.(*CLIError); ok {
		var body struct {
			TraceID string `json:"traceId"`
		}
		if json.Unmarshal([]byte(legacy.Message), &body) == nil {
			failure.ServerDiag.TraceID = body.TraceID
		}
	}
	failure.Cause = err
	failure.Retryable, failure.RetryableSet = false, true
	failure.RetryAfterSeconds, failure.NextRetryAt = nil, nil
	failure.Actions = []string{"保留 Trace ID 和服务端错误码联系白板服务维护者"}
	failure.Hint = "保留原 requestId，按原 --node 只读核对内容和 revision；不要自动重发、覆盖或换号重试"
	if tool == whiteboardUpdateTool {
		failure.Hint = "仅按原 --node 和 --part-id 核对，当前内容不能证明本次提交结果；不要自动重发或改用覆盖"
		failure.Details = maps.Clone(failure.Details)
		if failure.Details == nil {
			failure.Details = make(map[string]any)
		}
		failure.Details["whiteboard_readback"] = embeddedReadback(cmd, args)
	}
	return &failure
}

func embeddedReadback(cmd *cobra.Command, args map[string]any) map[string]any {
	node, _ := args["nodeId"].(string)
	part, _ := args["partId"].(string)
	if strings.TrimSpace(node) == "" || strings.TrimSpace(part) == "" || cmd == nil || cmd.Context() == nil || cmd.Context().Err() != nil {
		return map[string]any{"status": "not_attempted"}
	}
	response, err := callWhiteboardToolResult(cmd, whiteboardQueryTool, map[string]any{"nodeId": node, "partId": part})
	source, _ := response["resultJson"].(map[string]any)
	pages, _ := source["pages"].([]any)
	if err != nil || response["success"] != true || len(pages) == 0 ||
		(response["nodeId"] != nil && response["nodeId"] != node) || (response["partId"] != nil && response["partId"] != part) {
		return map[string]any{"status": "unavailable"}
	}
	count := 0
	for _, raw := range pages {
		page, _ := raw.(map[string]any)
		nodes, ok := page["nodes"].([]any)
		if !ok {
			return map[string]any{"status": "unavailable"}
		}
		count += len(nodes)
	}
	return map[string]any{"status": "observed", "page_count": len(pages), "node_count": count}
}
