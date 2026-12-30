// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package app

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"strconv"
	"strings"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/transport"
	"github.com/spf13/cobra"
)

var contextDQForbiddenIdentityKey = []string{"appId", "orgId", "ownerId", "corpId", "userId", "unionId"}

func contextDQPayload(result transport.ToolCallResult) (map[string]any, error) {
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
	contextDQNormalizeWholeNumber(receipt, "httpStatus")
	contextDQNormalizeNumbers(contextDQDataMap(receipt))
	if okVal, ok := receipt["success"].(bool); ok && okVal {
		delete(receipt, "success")
	}
	traceID := contextBusinessTraceID(receipt, payload, result.StructuredContent, result.Content)
	requestID := contextBusinessRequestID(receipt, payload, result.StructuredContent, result.Content)
	if (traceID == "" || requestID == "") && len(result.RawResult) > 0 {
		var meta struct {
			Meta          map[string]any `json:"_meta"`
			TraceID       string         `json:"traceId"`
			TraceIDSnake  string         `json:"trace_id"`
			RequestID     string         `json:"requestId"`
			RequestIDSnak string         `json:"request_id"`
		}
		if json.Unmarshal(result.RawResult, &meta) == nil {
			traceID = firstNonEmpty(traceID, meta.TraceID, meta.TraceIDSnake, contextBusinessTraceID(meta.Meta))
			requestID = firstNonEmpty(requestID, meta.RequestID, meta.RequestIDSnak, contextBusinessRequestID(meta.Meta))
		}
	}
	if traceID != "" {
		receipt["traceId"] = traceID
	}
	if requestID != "" {
		receipt["requestId"] = requestID
	}
	return receipt, nil
}

func contextDQValidateNoIdentityArgs(args map[string]any) error {
	for _, key := range contextDQForbiddenIdentityKey {
		if _, exists := args[key]; exists {
			return apperrors.NewValidation(fmt.Sprintf("11137 个人工作上下文由登录态自动注入身份，禁止传入顶层身份字段 %q", key),
				apperrors.WithReason("context_dq_identity_field_forbidden"))
		}
	}
	return nil
}

func (r *contextRuntime) invokeContextDQ(c *corecmd.Ctx, tool string, args map[string]any) (map[string]any, bool, error) {
	if err := contextDQValidateNoIdentityArgs(args); err != nil {
		return nil, false, err
	}
	if c.DryRun() || r.dryRun() {
		return map[string]any{
			"mcpId":     contextDQMCPID,
			"tool":      tool,
			"arguments": args,
			"executed":  false,
		}, true, nil
	}
	ctx := c.Command().Context()
	session, err := r.session(ctx, contextDQMCPID, nil)
	if err != nil {
		return nil, false, contextDQWrapError(c.Command(), tool, err)
	}
	receipt, err := session.call(ctx, tool, args)
	if err != nil {
		return nil, false, contextDQWrapError(c.Command(), tool, err)
	}
	return receipt, false, nil
}

func contextDQWrapError(cmd *cobra.Command, tool string, err error) error {
	if err == nil {
		return nil
	}
	var typed *apperrors.Error
	if !errors.As(err, &typed) {
		return err
	}
	if typed.Reason == "published_mcp_tool_not_found" {
		return apperrors.NewDiscovery("当前已发布的 MCP "+contextDQMCPID+" 版本尚未开放个人工作上下文工具 "+tool+"，请求尚未发送",
			apperrors.WithReason("context_dq_contract_unavailable"),
			apperrors.WithExecutionStarted(false),
			apperrors.WithHint("请先通过 dws mcp published tools "+contextDQMCPID+" --format json 核对当前线上工具清单，勿盲目重试。"),
			apperrors.WithActions("dws mcp published tools "+contextDQMCPID+" --format json"))
	}
	code := strings.ToUpper(strings.TrimSpace(typed.ServerDiag.ServerErrorCode))
	if typed.Category == apperrors.CategoryAuth || code == "UNAUTHORIZED" || code == "FORBIDDEN" || code == "PERMISSION_DENIED" {
		copy := *typed
		copy.Cause = err
		if code == "UNAUTHORIZED" {
			copy.Category = apperrors.CategoryAuth
		}
		copy.Hint, copy.Actions = contextDQRecoveryHintAndActions(cmd, tool, "UNAUTHORIZED")
		return &copy
	}
	switch code {
	case "ITEM_MERGED", "OVERRIDE_VERSION_CONFLICT", "EDIT_VERSION_CONFLICT", "NOT_FOUND", "ALL_FAILED":
		copy := *typed
		copy.Cause = err
		copy.Hint, copy.Actions = contextDQRecoveryHintAndActions(cmd, tool, code)
		return &copy
	case "INVALID_ARGUMENT", "INVALID_PARAMETER":
		copy := *typed
		copy.Cause = err
		copy.Hint = "服务端拒绝了当前参数（" + code + "）。请对照错误信息与本命令 --help 核对参数范围与组合约束，修正后再执行，不要原样盲目重试。"
		if cmd != nil {
			copy.Actions = []string{"dws " + cmd.CommandPath()[len(cmd.Root().Name())+1:] + " --help"}
		}
		return &copy
	}
	return err
}

// Extract real 11137 message, code, traceId/requestId, and recovery fields when
// the shared runner intercepted success=false before contextDQPayload ran.
func contextDQEnrichRunnerError(tool string, raw json.RawMessage, err error) error {
	if err == nil || len(raw) == 0 {
		return err
	}
	var typed *apperrors.Error
	if !errors.As(err, &typed) {
		return err
	}
	var envelope struct {
		Meta              map[string]any `json:"_meta"`
		TraceID           string         `json:"traceId"`
		TraceIDSnake      string         `json:"trace_id"`
		RequestID         string         `json:"requestId"`
		RequestIDSnake    string         `json:"request_id"`
		StructuredContent map[string]any `json:"structuredContent"`
		Content           []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
	}
	if json.Unmarshal(raw, &envelope) != nil {
		return err
	}
	payload := envelope.StructuredContent
	if len(payload) == 0 {
		for _, block := range envelope.Content {
			if block.Type == "text" && strings.TrimSpace(block.Text) != "" {
				dec := json.NewDecoder(strings.NewReader(block.Text))
				dec.UseNumber()
				if dec.Decode(&payload) == nil && len(payload) > 0 {
					break
				}
			}
		}
	}
	if len(payload) == 0 {
		return err
	}
	if inner, ok := payload["result"].(map[string]any); ok && len(inner) > 0 {
		payload = inner
	}
	dataMap, _ := payload["data"].(map[string]any)
	copy := *typed
	copy.Cause = err
	if msg := firstNonEmpty(stringMapValue(payload, "message"), stringMapValue(payload, "errorMsg"), stringMapValue(dataMap, "message")); msg != "" {
		copy.Message = msg
	}
	if code := strings.ToUpper(strings.TrimSpace(firstNonEmpty(stringMapValue(payload, "code"), stringMapValue(payload, "errorCode")))); code != "" && copy.ServerDiag.ServerErrorCode == "" {
		copy.ServerDiag.ServerErrorCode = code
	}
	if trace := firstNonEmpty(copy.ServerDiag.TraceID, contextBusinessTraceID(payload, dataMap, envelope.Meta), envelope.TraceID, envelope.TraceIDSnake); trace != "" {
		copy.ServerDiag.TraceID = trace
	}
	copy.Details = maps.Clone(typed.Details)
	if copy.Details == nil {
		copy.Details = map[string]any{}
	}
	copy.Details["mcp_tool"] = tool
	copy.Details["mcp_id"] = contextDQMCPID
	if reqID := firstNonEmpty(contextBusinessRequestID(payload, dataMap, envelope.Meta), envelope.RequestID, envelope.RequestIDSnake); reqID != "" {
		copy.Details["requestId"] = reqID
	}
	for _, field := range []string{"mergedInto", "redirectedFrom", "currentOverrideVersion", "currentEditVersion", "results"} {
		if val, ok := dataMap[field]; ok {
			copy.Details[field] = val
		} else if val, ok := payload[field]; ok {
			copy.Details[field] = val
		}
	}
	return &copy
}

func contextDQRecoveryHintAndActions(cmd *cobra.Command, tool, code string) (string, []string) {
	switch code {
	case "UNAUTHORIZED", "FORBIDDEN", "PERMISSION_DENIED":
		return "当前登录身份或权限无法访问个人工作上下文（11137）。请先运行 dws auth status --format json 核对登录状态、当前组织与单一 --profile，确认权限后再执行，禁止盲目重试。",
			[]string{"dws auth status --format json"}
	case "ITEM_MERGED":
		if strings.Contains(tool, "work_ledger") {
			return "目标工作事项已被合并，原 itemId 已失效。请使用错误详情中的 mergedInto 或重新执行 dws ec dq work ls --format json 获取最新有效 itemId 后再操作，禁止盲目重试旧 ID。",
				[]string{"dws ec dq work ls --format json"}
		}
		return "目标知识条目已被合并，原 key 已失效。请使用错误详情中的 mergedInto 或重新执行 dws ec dq knowledge ls --format json 获取最新有效 items[].key 后再操作，禁止盲目重试旧 key。",
			[]string{"dws ec dq knowledge ls --format json"}
	case "OVERRIDE_VERSION_CONFLICT":
		return "可打扰时段配置存在版本冲突。请先执行 dws ec dq rhythm get --format json 重新读取当前配置与最新 overrideVersion，确认后再重新提交，禁止盲目覆盖。",
			[]string{"dws ec dq rhythm get --format json"}
	case "EDIT_VERSION_CONFLICT":
		action := "dws ec dq work ls --format json"
		if cmd != nil {
			if itemID, _ := cmd.Flags().GetString("item-id"); contextRecoverySafeID(itemID) {
				action = "dws ec dq work get --item-id " + itemID + " --format json"
			}
		}
		return "工作事项存在编辑版本冲突。请先重新读取最新事项详情与 editVersion，核对当前内容后再重新提交，禁止盲目覆盖。",
			[]string{action}
	case "ALL_FAILED":
		return "批量更新全部条目失败，请按 error.details.results 逐项核对失败原因后再决定是否调整，不要原样盲目重放。",
			[]string{"dws ec dq work ls --format json"}
	case "NOT_FOUND":
		if tool == contextDQPartnerGetTool {
			return "未找到该工作伙伴，请先运行 dws ec dq partner ls --format json 重新列举并核对有效的 data.data.partners[].ccPersonId（切勿混用 person resolve 返回的 userId/writeToken 或编造 ID）。",
				[]string{"dws ec dq partner ls --format json"}
		}
		if strings.Contains(tool, "work_ledger") {
			return "目标工作事项不存在或已删除。请先运行 dws ec dq work ls --format json 核对有效 itemId。",
				[]string{"dws ec dq work ls --format json"}
		}
		return "目标条目不存在或已删除。请先运行 dws ec dq knowledge ls --format json 核对有效 items[].key。",
			[]string{"dws ec dq knowledge ls --format json"}
	default:
		return "", nil
	}
}

func contextDQCheckReceiptError(cmd *cobra.Command, tool string, receipt map[string]any) error {
	code := strings.ToUpper(strings.TrimSpace(firstNonEmpty(
		stringMapValue(receipt, "code"),
		stringMapValue(receipt, "errorCode"),
	)))
	httpStatus := 0
	if code == "" {
		if status, ok := contextDQWholeInt(receipt["httpStatus"]); ok && status >= 400 {
			httpStatus = status
			switch status {
			case 400:
				code = "INVALID_ARGUMENT"
			case 401:
				code = "UNAUTHORIZED"
			case 403:
				code = "FORBIDDEN"
			case 404:
				code = "NOT_FOUND"
			default:
				code = fmt.Sprintf("HTTP_%d", status)
			}
		}
	}
	switch code {
	case "", "OK", "SUCCESS", "EMPTY", "NEEDS_REVIEW", "PARTIAL":
		return nil
	}
	dataMap, _ := receipt["data"].(map[string]any)
	traceID := contextBusinessTraceID(receipt, dataMap)
	requestID := contextBusinessRequestID(receipt, dataMap)
	defaultMsg := "个人工作上下文调用失败: " + code
	if tool == contextDQPartnerGetTool && code == "NOT_FOUND" {
		defaultMsg = "未找到指定工作伙伴（HTTP 404）"
	} else if httpStatus >= 400 {
		defaultMsg = fmt.Sprintf("个人工作上下文调用失败（HTTP %d: %s）", httpStatus, code)
	}
	message := firstNonEmpty(
		stringMapValue(receipt, "message"),
		stringMapValue(receipt, "errorMsg"),
		stringMapValue(dataMap, "message"),
		defaultMsg,
	)
	details := map[string]any{"mcp_tool": tool, "mcp_id": contextDQMCPID}
	if httpStatus >= 400 {
		details["httpStatus"] = httpStatus
	}
	if requestID != "" {
		details["requestId"] = requestID
	}
	if dataMap != nil {
		for _, field := range []string{"mergedInto", "redirectedFrom", "currentOverrideVersion", "currentEditVersion", "results"} {
			if val, ok := dataMap[field]; ok {
				details[field] = val
			}
		}
	}
	for _, field := range []string{"mergedInto", "currentOverrideVersion", "currentEditVersion", "results"} {
		if _, exists := details[field]; !exists {
			if val, ok := receipt[field]; ok {
				details[field] = val
			}
		}
	}
	hint, actions := contextDQRecoveryHintAndActions(cmd, tool, code)
	opts := []apperrors.Option{
		apperrors.WithReason("context_business_error"),
		apperrors.WithServerDiag(apperrors.ServerDiagnostics{TraceID: traceID, ServerErrorCode: code}),
		apperrors.WithDetails(details),
	}
	if hint != "" {
		opts = append(opts, apperrors.WithHint(hint))
	}
	if len(actions) > 0 {
		opts = append(opts, apperrors.WithActions(actions...))
	}
	if code == "UNAUTHORIZED" {
		return apperrors.NewAuth(message, opts...)
	}
	return apperrors.NewAPI(message, opts...)
}

func contextDQDataMap(receipt map[string]any) map[string]any {
	if data, ok := receipt["data"].(map[string]any); ok {
		return data
	}
	return receipt
}

func contextDQNormalizeWholeNumber(fields map[string]any, key string) {
	if fields == nil {
		return
	}
	number, ok := fields[key].(json.Number)
	if !ok {
		return
	}
	whole, fraction, decimal := strings.Cut(number.String(), ".")
	if decimal && fraction != "" && strings.Trim(fraction, "0") == "" {
		fields[key] = json.Number(whole)
	}
}

func contextDQWholeInt(raw any) (int, bool) {
	switch v := raw.(type) {
	case int:
		return v, true
	case int64:
		if int64(int(v)) != v {
			return 0, false
		}
		return int(v), true
	case float64:
		if v != float64(int(v)) {
			return 0, false
		}
		return int(v), true
	case json.Number:
		s := v.String()
		if whole, frac, dec := strings.Cut(s, "."); dec {
			if frac == "" || strings.Trim(frac, "0") != "" {
				return 0, false
			}
			s = whole
		}
		parsed, err := strconv.Atoi(s)
		if err != nil {
			return 0, false
		}
		return parsed, true
	default:
		return 0, false
	}
}

// DQ 可能把整数编码为 3.0。只处理会回传给整数参数的字段，不经浮点转换或舍入。
func contextDQNormalizeNumbers(data map[string]any) {
	contextDQNormalizeWholeNumber(data, "nextOffset")
	contextDQNormalizeWholeNumber(data, "itemsNextOffset")
	contextDQNormalizeWholeNumber(data, "overrideVersion")
	contextDQNormalizeWholeNumber(data, "editVersion")
	for _, key := range []string{"items", "results"} {
		rows, _ := data[key].([]any)
		for _, row := range rows {
			item, _ := row.(map[string]any)
			contextDQNormalizeWholeNumber(item, "editVersion")
		}
	}
}

func contextDQListMeta(receipt map[string]any, offsetMode bool) *output.Meta {
	data := contextDQDataMap(receipt)
	items, _ := data["items"].([]any)
	count := len(items)
	hasMore, _ := data["hasMore"].(bool)
	nextToken := ""
	if offsetMode {
		if truncated, _ := data["truncated"].(bool); truncated {
			hasMore = true
		}
		if hasMore {
			if offset, ok := contextGeneration(data["nextOffset"]); ok {
				nextToken = strconv.Itoa(offset)
			}
		}
	} else {
		nextToken = strings.TrimSpace(stringMapValue(data, "nextCursor"))
		if nextToken != "" {
			hasMore = true
		}
	}
	return &output.Meta{
		Count: output.NewCount(count),
		Pagination: &output.Pagination{
			EndpointExhausted: !hasMore,
			NextToken:         nextToken,
			Items:             count,
			Pages:             1,
		},
	}
}

func contextDQHasTextChange(cmd *cobra.Command, names ...string) bool {
	for _, name := range names {
		if cmd.Flags().Changed(name) && strings.TrimSpace(flagString(cmd, name)) != "" {
			return true
		}
	}
	return false
}
