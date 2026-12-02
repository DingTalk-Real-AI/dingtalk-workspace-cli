// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0

package report

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd/contract"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/shortcut"
)

// ScheduledList 列出当前用户未发送的定时日志。get_scheduled_reports 实测返回
// 字符串 "true" 的 success（与 cancel_scheduled_report 的布尔 success 不同），
// 专用校验同时接受两种形态；scheduledSendTime 实测为毫秒时间戳字符串，投影为
// 整数毫秒。
var ScheduledList = shortcut.Shortcut{
	Service: "report", Command: "+scheduled-list", Product: "report",
	Description:   "列出我未发送的定时日志",
	Intent:        "需要查看当前用户待发送的定时日志（计划发送时间、稳定 reportId）或为取消取得目标 ID 时使用；后端必须提供可验证的终止或严格前进 cursor。",
	Risk:          shortcut.RiskRead,
	Safety:        reportReadSafety(),
	OutputRollout: output.RolloutUnifiedActive,
	Contract: reportContract(
		"+scheduled-list", "列出我未发送的定时日志",
		"需要查看当前用户待发送的定时日志（计划发送时间、稳定 reportId）或为取消取得目标 ID 时使用；后端必须提供可验证的终止或严格前进 cursor。",
		scheduledListResult(), reportPagination(),
		[]contract.ParamDecl{
			{Name: "cursor", Property: "cursor"}, {Name: "size", Property: "size"},
		},
		"dws report +scheduled-list --cursor 0 --size 20",
	),
	Flags: []shortcut.Flag{
		{Name: "cursor", Type: shortcut.FlagInt, Default: "0", Desc: "分页游标；--cursor 不能小于 0，续页 cursor 必须严格前进"},
		{Name: "size", Type: shortcut.FlagInt, Default: "20", Desc: "每页条数；--size 必须在 1 到 20 之间"},
	},
	Constraints: []shortcut.Constraint{
		{Kind: shortcut.ConstraintCustom, Flags: []string{"cursor"}, Description: "--cursor 不能小于 0，续页 cursor 必须严格前进"},
		{Kind: shortcut.ConstraintCustom, Flags: []string{"size"}, Description: "--size 必须在 1 到 20 之间"},
	},
	Tips: []string{"dws report +scheduled-list --cursor 0 --size 20"},
	Validate: func(rt *shortcut.RuntimeContext) error {
		return reportValidatePage(rt.Int("cursor"), rt.Int("size"))
	},
	Execute: func(rt *shortcut.RuntimeContext) error {
		const operation = "report/get_scheduled_reports"
		data, err := rt.CallMCPData("report", "get_scheduled_reports", map[string]any{
			"cursor": rt.Int("cursor"), "size": rt.Int("size"),
		})
		if err != nil {
			return err
		}
		reports, page, err := projectScheduledList(data, operation)
		if err != nil {
			return err
		}
		if err := reportValidateContinuation(page, rt.Int("cursor"), operation); err != nil {
			return err
		}
		return outputReportPage(rt, "reports", reports, page)
	},
}

// ScheduledCancel 取消一条未发送的定时日志。cancelResult=CANCELLED 表示本次
// 已取消；ALREADY_SENT 表示该日志已不在待发送状态（已发出或已被取消过），
// 是合法终态而非错误。定时日志内容不能修改，只能取消后重新提交。
var ScheduledCancel = shortcut.Shortcut{
	Service: "report", Command: "+scheduled-cancel", Product: "report",
	Description: "取消一条未发送的定时日志",
	Intent:      "已从 +scheduled-list 取得稳定 reportId 且用户确认取消时使用；CANCELLED 表示本次已取消，ALREADY_SENT 表示该日志已不在待发送状态（已发出或已取消过），本次无变更。",
	Risk:        shortcut.RiskWrite,
	Safety: contract.SafetySpec{
		Effect: "write", Risk: "medium",
		Confirmation: "user_required", Idempotency: "unknown",
	},
	OutputRollout: output.RolloutUnifiedActive,
	Contract: scheduledWriteContract(
		"+scheduled-cancel", "取消一条未发送的定时日志",
		"已从 +scheduled-list 取得稳定 reportId 且用户确认取消时使用；CANCELLED 表示本次已取消，ALREADY_SENT 表示该日志已不在待发送状态（已发出或已取消过），本次无变更。",
		scheduledCancelResult(),
		[]contract.ParamDecl{scheduledRequiredParam("report-id", "reportId")},
		"dws report +scheduled-cancel --report-id <reportId>",
	),
	Flags: []shortcut.Flag{
		{Name: "report-id", Type: shortcut.FlagString, Desc: "要取消的定时日志 reportId，不能为空；从 dws report +scheduled-list 获取稳定 reportId", Required: true},
	},
	Constraints: []shortcut.Constraint{
		{Kind: shortcut.ConstraintCustom, Flags: []string{"report-id"}, Description: "--report-id 不能为空；应来自 +scheduled-list 的稳定 reportId"},
	},
	Tips: []string{"dws report +scheduled-cancel --report-id <reportId>"},
	Validate: func(rt *shortcut.RuntimeContext) error {
		if strings.TrimSpace(rt.Str("report-id")) == "" {
			return apperrors.NewValidation("--report-id 不能为空", apperrors.WithReason("missing_report_id"))
		}
		return nil
	},
	Execute: func(rt *shortcut.RuntimeContext) error {
		const operation = "report/cancel_scheduled_report"
		reportID := strings.TrimSpace(rt.Str("report-id"))
		if rt.DryRun() {
			return rt.Output(map[string]any{
				"dry_run": true, "executed": false,
				"operation": operation, "reportId": reportID,
			})
		}
		written, err := rt.CallMCPWriteDataStrict("report", "cancel_scheduled_report", map[string]any{"reportId": reportID})
		if err != nil {
			return err
		}
		echoedID, cancelResult, err := projectScheduledCancel(written, operation, reportID)
		if err != nil {
			return err
		}
		return rt.Output(map[string]any{
			"success":      true,
			"reportId":     echoedID,
			"cancelResult": cancelResult,
		})
	},
}

func init() {
	shortcut.Register(ScheduledList, ScheduledCancel)
}

// scheduledWriteContract 复用 reportContract 的身份与接口声明，并为写命令替换
// 写入语义的 AvoidWhen：目标必须来自 +scheduled-list 且经用户确认。
func scheduledWriteContract(command, description, intent string, result *contract.ResultSpec, params []contract.ParamDecl, examples ...string) corecmd.ContractDecl {
	decl := reportContract(command, description, intent, result, nil, params, examples...)
	decl.Selection.AvoidWhen = []string{
		"reportId 未经过 +scheduled-list 核实或用户尚未确认取消时不要执行；要查看待发送定时日志时使用 report +scheduled-list；定时日志内容不能修改，只能取消后重新提交",
	}
	return decl
}

func scheduledRequiredParam(name, property string) contract.ParamDecl {
	required := true
	return contract.ParamDecl{Name: name, Property: property, Required: &required}
}

// scheduledListResult 与 helpers 层 report scheduled list 声明同一输出 schema：
// 每条定时日志必须携带稳定 reportId 与 scheduledSendTime（毫秒时间戳整数）。
func scheduledListResult() *contract.ResultSpec {
	return &contract.ResultSpec{
		Outcomes:       []contract.ResultOutcome{contract.ResultOutcomeSuccess, contract.ResultOutcomeFailure},
		DataSchema:     json.RawMessage(`{"type":"object","description":"当前用户未发送的定时日志页","properties":{"count":{"type":"integer","description":"当前页定时日志数量"},"reports":{"type":"array","description":"未发送的定时日志","items":{"type":"object","description":"一条未发送定时日志摘要","properties":{"reportId":{"type":"string","description":"稳定日志 ID，取消时传给 +scheduled-cancel"},"title":{"type":"string","description":"日志标题"},"templateId":{"type":"string","description":"日志模板 ID"},"templateName":{"type":"string","description":"日志模板名称"},"scheduledSendTime":{"type":"integer","description":"计划发送时间毫秒值"}},"required":["reportId","scheduledSendTime"],"additionalProperties":false}},"complete":{"type":"boolean","description":"服务端分页证据是否证明当前查询已结束"}},"required":["count","reports","complete"],"additionalProperties":false}`),
		SensitivePaths: []string{"reports.title", "reports.templateName"},
	}
}

func scheduledCancelResult() *contract.ResultSpec {
	return &contract.ResultSpec{
		Outcomes:   []contract.ResultOutcome{contract.ResultOutcomeSuccess, contract.ResultOutcomeFailure},
		DataSchema: json.RawMessage(`{"type":"object","description":"取消未发送定时日志的结果","properties":{"success":{"type":"boolean","description":"本次取消调用是否成功；ALREADY_SENT 也是成功终态，具体结果看 cancelResult"},"reportId":{"type":"string","description":"被取消的定时日志 ID"},"cancelResult":{"type":"string","description":"CANCELLED=本次已取消；ALREADY_SENT=该日志已不在待发送状态（已发出或已取消过），本次无变更","enum":["CANCELLED","ALREADY_SENT"]}},"required":["success","reportId","cancelResult"],"additionalProperties":false}`),
	}
}

// scheduledRequireSuccess 兼容 get_scheduled_reports 的字符串 "true" success 与
// cancel_scheduled_report 的布尔 success，两种形态都要求为真。
func scheduledRequireSuccess(data map[string]any, operation string) error {
	if len(data) == 0 {
		return reportResponseError(operation, "empty_tool_response", "服务返回空响应，无法证明定时日志调用成功或结果确实为空")
	}
	raw, present := data["success"]
	if !present {
		return reportResponseError(operation, "missing_success", "定时日志响应缺少 success 业务状态")
	}
	switch typed := raw.(type) {
	case bool:
		if typed {
			return nil
		}
	case string:
		if strings.EqualFold(strings.TrimSpace(typed), "true") {
			return nil
		}
	default:
		return reportResponseError(operation, "invalid_success_type", fmt.Sprintf("定时日志 success 应为布尔值或 \"true\" 字符串，实际为 %T", raw))
	}
	message := "定时日志服务明确返回失败"
	for _, key := range []string{"errorMsg", "errorMessage", "message"} {
		if value, ok := data[key].(string); ok && strings.TrimSpace(value) != "" {
			message = strings.TrimSpace(value)
			break
		}
	}
	return reportResponseError(operation, "remote_failure", message)
}

func projectScheduledList(data map[string]any, operation string) ([]map[string]any, reportPageEvidence, error) {
	if err := scheduledRequireSuccess(data, operation); err != nil {
		return nil, reportPageEvidence{}, err
	}
	result, present := data["result"]
	if !present {
		return nil, reportPageEvidence{}, reportResponseError(operation, "missing_collection", "定时日志成功响应缺少 result.report_list 数组")
	}
	container, ok := result.(map[string]any)
	if !ok || container == nil {
		return nil, reportPageEvidence{}, reportResponseError(operation, "malformed_collection", fmt.Sprintf("定时日志 result 应为带 report_list 的对象，实际为 %T", result))
	}
	rawList, present := container["report_list"]
	if !present {
		return nil, reportPageEvidence{}, reportResponseError(operation, "missing_collection", "定时日志成功响应缺少 result.report_list 数组")
	}
	items, err := reportObjectCollection(rawList, operation, "result.report_list")
	if err != nil {
		return nil, reportPageEvidence{}, err
	}
	entries := make([]map[string]any, 0, len(items))
	seen := make(map[string]struct{}, len(items))
	for index, item := range items {
		id, identityErr := reportRequiredString(item, operation, index, "report_id", "reportId", "report_Id")
		if identityErr != nil {
			return nil, reportPageEvidence{}, identityErr
		}
		if _, duplicate := seen[id]; duplicate {
			return nil, reportPageEvidence{}, reportResponseError(operation, "duplicate_item_identity", "当前定时日志页包含重复 reportId")
		}
		seen[id] = struct{}{}
		sendTime, err := scheduledSendTimeMillis(item, operation, index)
		if err != nil {
			return nil, reportPageEvidence{}, err
		}
		projected := map[string]any{"reportId": id, "scheduledSendTime": sendTime}
		for target, aliases := range map[string][]string{
			"title":        {"report_name", "reportName"},
			"templateId":   {"report_template_id", "reportTemplateId"},
			"templateName": {"report_template_name", "reportTemplateName"},
		} {
			value, valueErr := reportOptionalString(item, operation, index, aliases...)
			if valueErr != nil {
				return nil, reportPageEvidence{}, valueErr
			}
			if value != "" {
				projected[target] = value
			}
		}
		entries = append(entries, projected)
	}
	page, err := scheduledPage(data, container, operation, len(entries))
	if err != nil {
		return nil, reportPageEvidence{}, err
	}
	return entries, page, nil
}

func projectScheduledCancel(data map[string]any, operation, requestedID string) (string, string, error) {
	if err := scheduledRequireSuccess(data, operation); err != nil {
		return "", "", err
	}
	cancelResult, ok := data["cancelResult"].(string)
	if !ok || (cancelResult != "CANCELLED" && cancelResult != "ALREADY_SENT") {
		return "", "", reportResponseError(operation, "malformed_cancel_result", fmt.Sprintf("cancelResult 应为 CANCELLED 或 ALREADY_SENT，实际为 %#v", data["cancelResult"]))
	}
	echoed, ok := data["reportId"].(string)
	if !ok || strings.TrimSpace(echoed) == "" {
		return "", "", reportResponseError(operation, "missing_cancel_identity", "取消响应缺少 reportId 回显")
	}
	if strings.TrimSpace(echoed) != requestedID {
		return "", "", reportResponseError(operation, "identity_mismatch", "取消响应 reportId 与请求目标不一致")
	}
	return strings.TrimSpace(echoed), cancelResult, nil
}

// scheduledSendTimeMillis 解析计划发送时间。服务端实测返回毫秒时间戳字符串
// （如 "1792576800000"），投影为整数毫秒；缺失或非法都视为畸形数据。
func scheduledSendTimeMillis(item map[string]any, operation string, index int) (int64, error) {
	raw, present := item["scheduledSendTime"]
	if !present || raw == nil {
		return 0, reportResponseError(operation, "missing_scheduled_send_time", fmt.Sprintf("定时日志第 %d 项缺少 scheduledSendTime 计划发送时间", index))
	}
	text, ok := raw.(string)
	if !ok {
		return 0, reportResponseError(operation, "malformed_scheduled_send_time", fmt.Sprintf("定时日志第 %d 项的 scheduledSendTime 应为毫秒时间戳字符串，实际为 %T", index, raw))
	}
	millis, err := strconv.ParseInt(strings.TrimSpace(text), 10, 64)
	if err != nil || millis <= 0 {
		return 0, reportResponseError(operation, "malformed_scheduled_send_time", fmt.Sprintf("定时日志第 %d 项的 scheduledSendTime 应为正整数毫秒时间戳，实际为 %q", index, text))
	}
	return millis, nil
}

func scheduledPage(data, result map[string]any, operation string, count int) (reportPageEvidence, error) {
	raw, present := data["hasMore"]
	if nested, exists := result["hasMore"]; exists {
		if present && !sameReportScalar(raw, nested) {
			return reportPageEvidence{}, reportResponseError(operation, "conflicting_pagination", "定时日志顶层与 result.hasMore 冲突")
		}
		raw, present = nested, true
	}
	if !present {
		return reportPageEvidence{}, reportResponseError(operation, "missing_pagination", "定时日志列表缺少 hasMore，不能把当前页宣称为完整结果")
	}
	hasMore, ok := raw.(bool)
	if !ok {
		return reportPageEvidence{}, reportResponseError(operation, "malformed_pagination", "定时日志 hasMore 应为布尔值")
	}
	page := reportPageEvidence{HasMore: hasMore}
	next, nextPresent, err := scheduledNextCursor(data, result, operation)
	if err != nil {
		return reportPageEvidence{}, err
	}
	if !hasMore {
		// 终止页回显的 cursor 只是页收据，不是续页凭据；hasMore=false 为准，
		// 统一投影不发布 next_token。解析仍拒绝错误类型与冲突字段。
		return page, nil
	}
	if count == 0 {
		return reportPageEvidence{}, reportResponseError(operation, "empty_page_with_continuation", "定时日志空页仍声明 hasMore=true")
	}
	if !nextPresent || next <= 0 {
		return reportPageEvidence{}, reportResponseError(operation, "missing_next_cursor", "hasMore=true 时必须返回正整数 continuation cursor")
	}
	page.Next = strconv.FormatInt(next, 10)
	return page, nil
}

func scheduledNextCursor(data, result map[string]any, operation string) (int64, bool, error) {
	var selected int64
	found := false
	for _, object := range []map[string]any{data, result} {
		for _, key := range []string{"nextCursor", "cursor"} {
			raw, present := object[key]
			if !present || raw == nil {
				continue
			}
			value, ok := scheduledCursorInteger(raw)
			if !ok {
				return 0, false, reportResponseError(operation, "malformed_pagination", fmt.Sprintf("定时日志 %s 应为整数", key))
			}
			if found && selected != value {
				return 0, false, reportResponseError(operation, "conflicting_pagination", "定时日志 continuation cursor 字段冲突")
			}
			selected, found = value, true
		}
	}
	return selected, found, nil
}

// scheduledCursorInteger 接受 JSON 数字与整数字符串两种 cursor 编码；服务端
// 对不同集合的回显形态不一致，已观测到字符串毫秒时间戳与数字游标。
func scheduledCursorInteger(raw any) (int64, bool) {
	if value, ok := reportInteger(raw); ok {
		return value, true
	}
	if text, ok := raw.(string); ok {
		parsed, err := strconv.ParseInt(strings.TrimSpace(text), 10, 64)
		return parsed, err == nil
	}
	return 0, false
}
