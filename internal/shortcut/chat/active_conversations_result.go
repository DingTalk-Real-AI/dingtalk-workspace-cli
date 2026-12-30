// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0

package chat

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"

	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/helpers"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/transport"
)

func activeConversationsResultSchema() json.RawMessage {
	properties := map[string]any{
		"start":            map[string]any{"type": "string", "format": "date-time", "description": "整秒精度的有效查询开始时间（包含）；省略 --start 时从有效 end 往前推 --days 天（默认 24 小时）；续页时显式复用该值"},
		"end":              map[string]any{"type": "string", "format": "date-time", "description": "整秒精度的固定查询结束时间（不包含）；默认将本次执行开始时间向下取整到当前秒；续页时保持不变"},
		"rangeSemantics":   map[string]any{"type": "string", "enum": []string{"[start,end)"}, "description": "查询时间范围为左闭右开区间"},
		"count":            map[string]any{"type": "integer", "minimum": 0, "description": "按 openConversationId 去重后的会话数量"},
		"complete":         map[string]any{"type": "boolean", "description": "是否从首页开始并已观察到服务端分页耗尽；--cursor 续页和部分失败批次始终为 false；不保证服务端索引无延迟或一致性快照"},
		"stopReason":       map[string]any{"type": "string", "description": "停止原因，例如 complete、single_page、max_items（已达会话条数）、page_limit（按量最多 10 页，全量默认最多 50 页）、deadline、empty_pages 或 fetch_error"},
		"warnings":         map[string]any{"type": "array", "description": "分页未完成时的提示", "items": map[string]any{"type": "string"}},
		"nextCursor":       map[string]any{"type": "string", "description": "安全续页游标，无可用游标时为空"},
		"hasMore":          map[string]any{"type": "boolean", "description": "是否有后续页或未展示的会话；页内截断时为 true，但无安全续页游标"},
		"pagesFetched":     map[string]any{"type": "integer", "minimum": 1, "description": "本次成功读取且完整校验的消息分页数量，不包含失败页面或此前执行的页面"},
		"pageSize":         map[string]any{"type": "integer", "minimum": 1, "maximum": activeConversationsMaxPageSize, "description": "底层每页请求的消息数。默认单页和单独传 --limit N 时均为 100。按量查询在默认 20 秒内最多读 10 页，返回至多 N 个会话。仅 --page-all 模式用 --limit 设置每页消息数"},
		"unknownTypeCount": map[string]any{"type": "integer", "minimum": 0, "description": "下层未返回 singleChat 因而类型未知的会话数量"},
		"conversations": map[string]any{
			"type": "array", "description": "按时间窗内最新消息时间倒序排列的去重会话",
			"items": map[string]any{
				"type": "object", "description": "一个在时间窗内有消息的会话",
				"properties": map[string]any{
					"conversationId":    map[string]any{"type": "string", "minLength": 1, "description": "稳定 openConversationId"},
					"name":              map[string]any{"type": "string", "description": "下层返回的会话显示名称；未知时为空字符串"},
					"nameKnown":         map[string]any{"type": "boolean", "description": "下层是否返回了非空会话名称"},
					"type":              map[string]any{"type": "string", "enum": []string{"direct", "group", "unknown"}, "description": "规范化会话类型；缺失 singleChat 时为 unknown"},
					"latestMessageTime": map[string]any{"type": "string", "format": "date-time", "description": "本批次已读取消息中，该会话在查询时间窗内的最大创建时间；保留消息时间的原始精度"},
				},
				"required": []string{"conversationId", "name", "nameKnown", "type", "latestMessageTime"}, "additionalProperties": false,
			},
		},
	}
	required := []string{"start", "end", "rangeSemantics", "count", "complete", "pagesFetched", "pageSize", "unknownTypeCount", "conversations"}
	required = append(required, "stopReason", "warnings", "hasMore", "nextCursor")
	schema, _ := json.Marshal(map[string]any{
		"type": "object", "description": "时间窗口内已验证的去重会话。后续页失败时，error.details.partialResult 保留这些字段及 failure 诊断。",
		"properties": properties, "required": required, "additionalProperties": false,
	})
	return schema
}

// activeConversationPageErrorInfo preserves the original error classification
// and diagnostics. A safe-to-repeat read does not make every cause retryable.
func activeConversationPageErrorInfo(err error, failedPage int, failedCursor string) *output.ErrorInfo {
	info := &output.ErrorInfo{Type: "internal", Message: err.Error(), Operation: activeConversationsOperation}
	switch apperrors.ExitCode(err) {
	case apperrors.ExitCodeAPI:
		info.Type = "api"
	case apperrors.ExitCodeAuth:
		info.Type = "auth"
	case apperrors.ExitCodeValidation:
		info.Type = "validation"
	case apperrors.ExitCodePermission:
		info.Type = "permission"
	case apperrors.ExitCodeDiscovery:
		info.Type = "discovery"
	}
	if errors.Is(err, context.DeadlineExceeded) {
		info.Subtype = "deadline_exceeded"
	} else if errors.Is(err, context.Canceled) {
		info.Subtype = "canceled"
	}
	var cliErr *helpers.CLIError
	if errors.As(err, &cliErr) && cliErr != nil {
		info.UpstreamCode = cliErr.Code
		info.Hint = cliErr.Suggestion
		if cliErr.Operation != "" {
			info.Operation = cliErr.Operation
		}
	}
	details := make(map[string]any)
	var callErr *transport.CallError
	if errors.As(err, &callErr) && callErr != nil {
		info.HTTPStatus = callErr.HTTPStatus
		info.RPCCode = callErr.RPCCode
		info.Stage = string(callErr.Stage)
		info.RequestID = callErr.RequestID
		info.TraceID = callErr.TraceID
		if info.RequestID == "" {
			info.RequestID = callErr.TraceID
		}
		if callErr.RetryAfter != "" {
			details["retryAfter"] = callErr.RetryAfter
			if seconds, parseErr := strconv.ParseInt(strings.TrimSpace(callErr.RetryAfter), 10, 64); parseErr == nil && seconds >= 0 {
				info.RetryAfterSeconds = &seconds
			}
		}
	}
	var typed *apperrors.Error
	if errors.As(err, &typed) && typed != nil {
		if typed.Reason != "" {
			info.Subtype = typed.Reason
		}
		if typed.Hint != "" {
			info.Hint = typed.Hint
		}
		info.Actions = apperrors.RecoveryActions(err)
		info.Retryable = typed.RetryableSet && typed.Retryable
		if typed.RetryAfterSeconds != nil {
			seconds := *typed.RetryAfterSeconds
			info.RetryAfterSeconds = &seconds
		}
		if typed.RPCCode != 0 {
			info.RPCCode = typed.RPCCode
		}
		if typed.ServerDiag.TraceID != "" {
			info.TraceID = typed.ServerDiag.TraceID
		}
		if typed.Operation != "" {
			info.Operation = typed.Operation
		}
		info.ServerKey = typed.ServerKey
		info.Origin = typed.Origin
		if typed.FailureStage != "" {
			info.Stage = typed.FailureStage
		}
		if typed.ExecutionStarted != nil {
			started := *typed.ExecutionStarted
			info.ExecutionStarted = &started
		}
		if typed.NextRetryAt != nil {
			info.NextRetryAt = typed.NextRetryAt.UTC().Format(time.RFC3339)
		}
		info.AvailableFlags = append([]string(nil), typed.AvailableFlags...)
		info.SnapshotPath = typed.Snapshot
		for key, value := range typed.Details {
			details[key] = value
		}
		if len(typed.RPCData) > 0 {
			var rpcData any
			if json.Unmarshal(typed.RPCData, &rpcData) == nil {
				info.RPCData = rpcData
			}
		}
		info.TechnicalDetail = typed.ServerDiag.TechnicalDetail
		info.FriendlyHint, info.ActionURL = apperrors.ServerGuidance(typed.ServerDiag)
		if typed.Cause != nil {
			info.Cause = typed.Cause.Error()
		}
		if typed.ServerDiag.ServerErrorCode != "" {
			info.UpstreamCode = typed.ServerDiag.ServerErrorCode
		}
	}
	var patErr *apperrors.PATError
	if errors.As(err, &patErr) && patErr != nil {
		info.Type = "permission"
		var permission map[string]any
		if json.Unmarshal([]byte(patErr.RawJSON), &permission) == nil && permission != nil {
			details["permission"] = permission
			for _, key := range []string{"code", "errorCode", "error_code"} {
				if code, ok := permission[key].(string); ok && code != "" {
					info.UpstreamCode = code
					break
				}
			}
		}
	}
	details["failedPage"] = failedPage
	details["failedCursor"] = failedCursor
	info.Details = details
	const resumeHint = "已保留此前完整校验页面的聚合结果。先处理本次失败原因，再保持同一 profile、--start、--end 和原有 --limit、--page-all 用法，使用 partialResult.nextCursor（正常截断为 meta.pagination.next_token）继续查询，并按 conversationId 合并各批次。"
	if info.Hint = strings.TrimSpace(info.Hint); info.Hint == "" {
		info.Hint = resumeHint
	} else {
		info.Hint += "；" + resumeHint
	}
	return info
}
