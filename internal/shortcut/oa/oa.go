// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0

// Package oa registers strict declarative shortcuts for DingTalk OA approval.
package oa

import (
	"context"
	"fmt"
	"maps"
	"strconv"
	"strings"
	"time"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd/contract"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/helpers"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/shortcut"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/shortcut/internal/collabpaging"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/pkg/cmdutil"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/pkg/paging"
)

const (
	oaApprovalListDateLayout = "2006-01-02"
	oaListTimeFormat         = "支持 yyyy-MM-dd、yyyy/MM/dd、yyyyMMdd、日期时间和 RFC3339，10 位正整数按 Unix 秒解析，13 位正整数按 Unix 毫秒解析"
)

var oaPendingZone = time.FixedZone("Asia/Shanghai", 8*3600)

type oaApprovalListOptions struct {
	includeCreateBefore  bool
	includeCreateAliases bool
	includeLegacyRange   bool
	includeUnreadOnly    bool
	includeStatus        bool
}

var oaApprovalListStringProperties = []struct {
	flag     string
	property string
}{
	{flag: "query", property: "query"},
	{flag: "process-code", property: "processCode"},
	{flag: "originator-user-id", property: "originatorUserId"},
	{flag: "create-time-from", property: "createTimeFrom"},
	{flag: "create-time-to", property: "createTimeTo"},
	{flag: "finish-time-from", property: "finishTimeFrom"},
	{flag: "finish-time-to", property: "finishTimeTo"},
}

func oaApprovalListParamDecls(options oaApprovalListOptions) []contract.ParamDecl {
	params := []contract.ParamDecl{
		{Name: "page"},
		{Name: "limit"},
	}
	for _, binding := range oaApprovalListStringProperties {
		params = append(params, contract.ParamDecl{Name: binding.flag, Property: binding.property})
	}
	if options.includeStatus {
		params = append(params, contract.ParamDecl{Name: "process-instance-status", Property: "processInstanceStatus"})
	}
	if options.includeCreateBefore {
		params = append(params, contract.ParamDecl{Name: "create-before", Property: "createBefore"})
	}
	if options.includeLegacyRange {
		params = append(params,
			contract.ParamDecl{Name: "start"},
			contract.ParamDecl{Name: "end"},
		)
	}
	if options.includeUnreadOnly {
		params = append(params, contract.ParamDecl{Name: "unread-only", Property: "unreadOnly"})
	}
	return params
}

func oaApprovalListFlags(options oaApprovalListOptions) []shortcut.Flag {
	pageDefault, limitDefault := "1", "20"
	timeFormat := oaListTimeFormat + "，请求按上海日期筛选"
	if options.includeLegacyRange {
		pageDefault, limitDefault = "", ""
		timeFormat = "格式 yyyy-MM-dd"
	}
	flags := []shortcut.Flag{
		{Name: "page", Type: shortcut.FlagString, Default: pageDefault, Desc: "分页页码；必须大于 0"},
		{Name: "limit", Type: shortcut.FlagString, Default: limitDefault, Desc: "每页大小；必须在 1-100"},
		{Name: "query", Type: shortcut.FlagString, Desc: "关键字搜索"},
		{Name: "process-code", Type: shortcut.FlagString, Desc: "审批模板 code"},
		{Name: "originator-user-id", Type: shortcut.FlagString, Desc: "审批单发起人 userId"},
		{Name: "create-time-from", Type: shortcut.FlagString, Desc: "发起时间起始，" + timeFormat},
		{Name: "create-time-to", Type: shortcut.FlagString, Desc: "发起时间截止，" + timeFormat + "（含当日）"},
		{Name: "finish-time-from", Type: shortcut.FlagString, Desc: "审批完成时间起始，" + timeFormat},
		{Name: "finish-time-to", Type: shortcut.FlagString, Desc: "审批完成时间截止，" + timeFormat + "（含当日）"},
	}
	if options.includeCreateAliases {
		for i := range flags {
			switch flags[i].Name {
			case "create-time-from":
				flags[i].Aliases = []string{"start"}
				flags[i].Desc += "；兼容 --start，仅筛选创建日期，不是办理日期"
			case "create-time-to":
				flags[i].Aliases = []string{"end"}
				flags[i].Desc += "；兼容 --end，仅筛选创建日期，不是办理日期"
			}
		}
	}
	if options.includeStatus {
		flags = append(flags, shortcut.Flag{Name: "process-instance-status", Type: shortcut.FlagString, Desc: "审批状态，如 NEW/RUNNING/COMPLETED/TERMINATED"})
	}
	if options.includeCreateBefore {
		flags = append(flags, shortcut.Flag{Name: "create-before", Type: shortcut.FlagString, Desc: "创建时间"})
	}
	if options.includeLegacyRange {
		flags = append(flags,
			shortcut.Flag{Name: "start", Type: shortcut.FlagInt, FlexibleTime: true, Desc: "创建时间起始，支持 YYYY-MM-DD、日期时间、RFC3339 或 epoch 毫秒，如 2026-11-27；只传起始时查至上海今天"},
			shortcut.Flag{Name: "end", Type: shortcut.FlagInt, FlexibleTime: true, DateOnlyEndZone: oaPendingZone, Desc: "创建时间截止，支持 YYYY-MM-DD（含上海当日）、日期时间、RFC3339 或 epoch 毫秒；需同时传 --start"},
		)
	}
	if options.includeUnreadOnly {
		flags = append(flags, shortcut.Flag{Name: "unread-only", Type: shortcut.FlagBool, Desc: "仅查询未读抄送审批"})
	}
	return flags
}

func parseOAApprovalListPage(rt *shortcut.RuntimeContext, name string, fallback int) (int, error) {
	raw := strings.TrimSpace(rt.Str(name))
	if raw == "" {
		return fallback, nil
	}
	value, err := strconv.Atoi(raw)
	if err != nil {
		return 0, apperrors.NewValidation(fmt.Sprintf("--%s 必须是整数", name))
	}
	return value, nil
}

func oaApprovalListStringValue(rt *shortcut.RuntimeContext, name string, options oaApprovalListOptions) string {
	if options.includeCreateAliases {
		switch name {
		case "create-time-from":
			return rt.StrFirst(name, "start")
		case "create-time-to":
			return rt.StrFirst(name, "end")
		}
	}
	// Resolve each endpoint before both date validation and request assembly.
	// Explicit creation dates take precedence over the corresponding instant.
	value := rt.Str(name)
	if options.includeLegacyRange && value == "" && rt.Changed("start") {
		switch name {
		case "create-time-from":
			return time.UnixMilli(int64(rt.Int("start"))).In(oaPendingZone).Format(oaApprovalListDateLayout)
		case "create-time-to":
			if !rt.Changed("end") {
				return time.Now().In(oaPendingZone).Format(oaApprovalListDateLayout)
			}
			return time.UnixMilli(int64(rt.Int("end"))).In(oaPendingZone).Format(oaApprovalListDateLayout)
		}
	}
	return value
}

func oaApprovalListBound(flag, value string, options oaApprovalListOptions) (time.Time, error) {
	// A date is already an OA calendar day. Only a date-only upper bound
	// includes the entire day when compared with an explicit instant.
	layouts := []string{oaApprovalListDateLayout, "2006/01/02", "20060102"}
	if options.includeLegacyRange {
		layouts = layouts[:1] // +list-pending keeps its strict yyyy-MM-dd fields.
	} else {
		value = strings.Trim(value, "\"'")
	}
	for _, layout := range layouts {
		day, err := time.ParseInLocation(layout, value, oaPendingZone)
		if err != nil {
			continue
		}
		if strings.HasSuffix(flag, "-to") {
			day = day.AddDate(0, 0, 1).Add(-time.Nanosecond)
		}
		return day, nil
	}
	if options.includeLegacyRange {
		return time.Time{}, apperrors.NewValidation("--" + flag + " 必须是 yyyy-MM-dd 格式，例如 2026-08-01；此日期字段不接受 epoch 时间戳")
	}
	return cmdutil.ParseFlexibleTime(flag, value)
}

func validateOAApprovalList(rt *shortcut.RuntimeContext, options oaApprovalListOptions) error {
	page, err := parseOAApprovalListPage(rt, "page", 1)
	if err != nil {
		return err
	}
	limit, err := parseOAApprovalListPage(rt, "limit", 20)
	if err != nil {
		return err
	}
	if err := validateOAPage(page, limit); err != nil {
		return err
	}
	if options.includeLegacyRange && (rt.Changed("start") || rt.Changed("end")) {
		if rt.Int("start") <= 0 || (rt.Changed("end") && rt.Int("end") < rt.Int("start")) {
			return apperrors.NewValidation("--start 必须为正值且不能晚于 --end；支持日期、日期时间、RFC3339 或正整数 epoch 毫秒范围")
		}
	}
	bounds := make(map[string]time.Time, 4)
	for _, flag := range []string{"create-time-from", "create-time-to", "finish-time-from", "finish-time-to"} {
		value := oaApprovalListStringValue(rt, flag, options)
		if value == "" {
			continue
		}
		bound, err := oaApprovalListBound(flag, value, options)
		if err != nil {
			return err
		}
		bounds[flag] = bound
	}
	for _, pair := range [][2]string{{"create-time-from", "create-time-to"}, {"finish-time-from", "finish-time-to"}} {
		from, hasFrom := bounds[pair[0]]
		to, hasTo := bounds[pair[1]]
		if hasFrom && hasTo && from.After(to) {
			return apperrors.NewValidation("--" + pair[0] + " 不能晚于 --" + pair[1])
		}
	}
	return nil
}

func oaApprovalListParams(rt *shortcut.RuntimeContext, options oaApprovalListOptions) map[string]any {
	page, _ := parseOAApprovalListPage(rt, "page", 1)
	limit, _ := parseOAApprovalListPage(rt, "limit", 20)
	params := map[string]any{"pageNumber": page, "pageSize": limit}
	for _, binding := range oaApprovalListStringProperties {
		if value := oaApprovalListStringValue(rt, binding.flag, options); value != "" {
			switch binding.flag {
			case "create-time-from", "create-time-to", "finish-time-from", "finish-time-to":
				// Validate checked the instants before projection to OA's date-only fields.
				bound, _ := oaApprovalListBound(binding.flag, value, options)
				value = bound.In(oaPendingZone).Format(oaApprovalListDateLayout)
			}
			params[binding.property] = value
		}
	}
	if options.includeStatus {
		if value := strings.TrimSpace(rt.Str("process-instance-status")); value != "" {
			params["processInstanceStatus"] = value
		}
	}
	if options.includeCreateBefore {
		if value := strings.TrimSpace(rt.Str("create-before")); value != "" {
			params["createBefore"] = value
		}
	}
	if options.includeLegacyRange {
		applyOAPendingDefaultWindow(params)
	}
	if options.includeUnreadOnly && rt.Changed("unread-only") {
		params["unreadOnly"] = rt.Bool("unread-only")
	}
	return params
}

func applyOAPendingDefaultWindow(params map[string]any) {
	for _, key := range []string{"createTimeFrom", "createTimeTo", "createBefore", "finishTimeFrom", "finishTimeTo"} {
		if params[key] != nil {
			return
		}
	}
	now := time.Now().In(oaPendingZone)
	params["createTimeFrom"] = now.AddDate(0, 0, -90).Format(oaApprovalListDateLayout)
	params["createTimeTo"] = now.Format(oaApprovalListDateLayout)
}

func oaInstancePage(rt *shortcut.RuntimeContext, tool string, params map[string]any, page int) error {
	return oaNumberedPages(rt, tool, "instances", params, page)
}

func oaNumberedPages(rt *shortcut.RuntimeContext, tool, collection string, params map[string]any, page int) error {
	operation := "oa/" + tool
	rows := collabpaging.Rows{}
	seen := map[string]bool{}
	// In single-page mode a missing marker permits one lookahead. Its rows
	// belong to the next request, even if the probe itself is the last page.
	singlePage := !rt.Bool("page-all")
	var nextPage string
	result := paging.FetchAll(rt.Command().Context(), func(ctx context.Context, cursor string) (paging.Page, error) {
		number, _ := strconv.Atoi(cursor)
		request := maps.Clone(params)
		request["pageNumber"] = number
		if collection == "initiated" {
			request["pageNumber"] = float64(number)
		}
		data, err := rt.CallMCPReadDataContext(ctx, "oa", tool, request)
		if err != nil {
			return paging.Page{}, err
		}
		items, err := oaProjectInstances(data, operation, "result.values")
		if err != nil {
			return paging.Page{}, err
		}
		body := data["result"].(map[string]any)
		_, marked := body["hasMore"]
		if !marked && len(items) > 0 {
			if next := body["nextCursor"]; next != nil && next != "" {
				return paging.Page{}, oaResponseError(operation, "conflicting_pagination", "缺少 hasMore 且包含冲突游标")
			}
			body["hasMore"] = true
		}
		evidence, err := oaHasMorePage(body, operation, number)
		if err != nil {
			return paging.Page{}, err
		}
		part := paging.Page{RawCount: len(items), NextCursor: evidence.Next, Exhausted: !evidence.HasMore}
		if !marked && len(items) > 0 {
			part.Warnings = []string{"审批列表缺少 hasMore，按页码补读确认"}
		}
		if marked && evidence.HasMore && singlePage {
			part.StopReason = paging.StopSinglePage
			nextPage = evidence.Next
		}
		for _, item := range items {
			id := fmt.Sprint(item["processInstanceId"])
			if !seen[id] {
				if singlePage && number != page {
					nextPage = cursor
					return paging.Page{RawCount: len(items), StopReason: paging.StopSinglePage}, nil
				}
				rows = append(rows, item)
				seen[id] = true
				part.Collected++
			}
		}
		if len(items) > 0 && part.Collected == 0 {
			return paging.Page{}, oaResponseError(operation, "duplicate_page", "审批列表重复返回已读取页")
		}
		return part, nil
	}, paging.Options{InitialCursor: strconv.Itoa(page), PageLimit: rt.Int("page-limit")})
	if nextPage != "" {
		result.LastCursor, result.HasMore = nextPage, true
	}
	data := map[string]any{collection: rows, "count": len(rows)}
	result.Err = helpers.PagingError(result, operation)
	if result.StopReason == paging.StopEmptyPages && result.Err == nil {
		result.Err = oaResponseError(operation, string(result.StopReason), "审批列表连续返回空页，无法确认分页结束")
	}
	if result.Err != nil {
		return collabpaging.Failure(rt, result, data)
	}
	helpers.AddPagingOutcome(data, result)
	if result.HasMore && !output.UsesUnifiedResult(rt.Command()) {
		data["nextPage"] = result.LastCursor
	}
	result.Items = len(rows)
	meta := helpers.PagingMeta(result)
	return rt.OutputWithMeta(data, meta)
}

var ListPending = shortcut.Shortcut{
	Service: "oa", Command: "+list-pending", Product: "oa",
	Description:   "查询当前登录用户待处理的审批任务列表",
	Intent:        "按页码、日期、模板和发起人等条件查询待处理审批；只有显式成功、严格实例数组与可续页证据齐全时才返回结果。",
	Risk:          shortcut.RiskRead,
	Safety:        oaReadSafety(),
	OutputRollout: output.RolloutUnifiedActive,
	Contract: oaContract(
		"+list-pending",
		"查询当前登录用户待处理的审批任务列表",
		"需要按日期、模板或发起人读取待我审批的实例，并取得稳定 processInstanceId 时使用；没有安全非空待办 fixture 前不会进入公开发现。",
		true,
		oaCollectionResult("instances", "严格验证的待处理审批实例页"),
		oaPagePagination("page"),
		oaApprovalListParamDecls(oaApprovalListOptions{includeCreateBefore: true, includeLegacyRange: true}),
		"dws oa +list-pending",
		"dws oa +list-pending --start 1785513600000 --end 1788191999000 --page 1 --limit 20",
	),
	Flags:       oaApprovalListFlags(oaApprovalListOptions{includeCreateBefore: true, includeLegacyRange: true}),
	Constraints: []shortcut.Constraint{{Kind: shortcut.ConstraintCustom, Flags: []string{"start", "end", "page", "limit", "create-time-from", "create-time-to", "finish-time-from", "finish-time-to"}, Description: "无时间筛选时查询上海日期 90 天前至今天的待审批；--start/--end 转为上海创建日期，单传 --start 截止到今天，--create-time-from/to 逐端优先；创建和完成日期为 yyyy-MM-dd，起始不晚于截止；--page 必须大于 0；--limit 必须在 1-100"}},
	Tips:        []string{`dws oa +list-pending`, `dws oa +list-pending --start 2026-11-27`, `dws oa +list-pending --start 1785513600000 --end 1788191999000 --page 1 --limit 20`},
	Validate: func(rt *shortcut.RuntimeContext) error {
		return validateOAApprovalList(rt, oaApprovalListOptions{includeCreateBefore: true, includeLegacyRange: true})
	},
	Execute: func(rt *shortcut.RuntimeContext) error {
		page, _ := parseOAApprovalListPage(rt, "page", 1)
		return oaInstancePage(rt, "get_todo_tasks", oaApprovalListParams(rt, oaApprovalListOptions{includeCreateBefore: true, includeLegacyRange: true}), page)
	},
}

var ListForms = shortcut.Shortcut{
	Service: "oa", Command: "+list-forms", Product: "oa",
	Description:   "获取当前用户可见的审批表单列表",
	Intent:        "按服务端游标读取当前用户可发起的审批表单；缺少 hasMore/nextCursor 或游标不前进时失败，不把重复首页宣称为完整列表。",
	Risk:          shortcut.RiskRead,
	Safety:        oaReadSafety(),
	OutputRollout: output.RolloutUnifiedActive,
	Contract: oaContract(
		"+list-forms", "获取当前用户可见的审批表单列表",
		"需要枚举可发起审批定义并取得稳定 processCode 时使用；当前下游不返回可验证 continuation，故不进入 Agent 公开发现。",
		true,
		oaCollectionResult("forms", "严格验证的可见审批表单页"), oaPagePagination("cursor"),
		[]contract.ParamDecl{{Name: "cursor", Property: "cursor"}, {Name: "limit", Property: "limit"}},
		"dws oa +list-forms --cursor 0 --limit 100",
	),
	Flags: []shortcut.Flag{
		{Name: "cursor", Type: shortcut.FlagInt, Default: "0", Desc: "分页游标，首次传 0"},
		{Name: "limit", Type: shortcut.FlagInt, Default: "100", Desc: "每页大小，最大 100"},
	},
	Constraints: []shortcut.Constraint{{Kind: shortcut.ConstraintCustom, Flags: []string{"cursor", "limit"}, Description: "--cursor 不能小于 0；--limit 必须在 1-100"}},
	Tips:        []string{`dws oa +list-forms --cursor 0 --limit 100`},
	Validate: func(rt *shortcut.RuntimeContext) error {
		if rt.Int("cursor") < 0 {
			return apperrors.NewValidation("--cursor 不能小于 0")
		}
		if rt.Int("limit") <= 0 || rt.Int("limit") > 100 {
			return apperrors.NewValidation("--limit 必须在 1 到 100 之间")
		}
		return nil
	},
	Execute: func(rt *shortcut.RuntimeContext) error {
		const operation = "oa/list_user_visible_process"
		return collabpaging.List(rt, "forms", "nextPage", collabpaging.Options(rt, strconv.Itoa(rt.Int("cursor"))), func(ctx context.Context, token string) (collabpaging.Rows, string, error) {
			cursor, _ := strconv.Atoi(token)
			data, err := rt.CallMCPReadDataContext(ctx, "oa", "list_user_visible_process", map[string]any{"cursor": cursor, "pageSize": rt.Int("limit")})
			if err != nil {
				return nil, "", err
			}
			forms, err := oaProjectForms(data, operation, "result.processCodeList")
			if err != nil {
				return nil, "", err
			}
			page, err := oaCursorPage(data["result"].(map[string]any), operation, cursor)
			return forms, page.Next, err
		})
	},
}

var SearchForms = shortcut.Shortcut{
	Service: "oa", Command: "+search-forms", Product: "oa",
	Description:   "按关键字模糊搜索当前用户可见的审批表单",
	Intent:        "已知审批定义关键字，需要取得一个或多个稳定 processCode 时使用；要无条件遍历全部定义不要使用本命令。",
	Risk:          shortcut.RiskRead,
	Safety:        oaReadSafety(),
	OutputRollout: output.RolloutUnifiedActive,
	Contract: oaContract(
		"+search-forms", "按关键字模糊搜索当前用户可见的审批表单",
		"已知审批定义关键字，需要取得一个或多个稳定 processCode 时使用；要无条件遍历全部定义不要使用本命令。",
		true,
		oaCollectionResult("forms", "严格验证的审批表单搜索结果"), nil,
		[]contract.ParamDecl{{Name: "query", Property: "query"}},
		"dws oa +search-forms --query 报销",
	),
	Flags:       []shortcut.Flag{{Name: "query", Type: shortcut.FlagString, Desc: "关键字（匹配 processCode 或表单名称）；去除空白后不能为空", Required: true}},
	Constraints: []shortcut.Constraint{{Kind: shortcut.ConstraintCustom, Flags: []string{"query"}, Description: "--query 去除空白后不能为空"}},
	Tips:        []string{`dws oa +search-forms --query 报销`},
	Validate: func(rt *shortcut.RuntimeContext) error {
		if strings.TrimSpace(rt.Str("query")) == "" {
			return apperrors.NewValidation("--query 不能为空")
		}
		return nil
	},
	Execute: func(rt *shortcut.RuntimeContext) error {
		const operation = "oa/search_form"
		data, err := rt.CallMCPData("oa", "search_form", map[string]any{"query": strings.TrimSpace(rt.Str("query"))})
		if err != nil {
			return err
		}
		forms, err := oaProjectForms(data, operation, "result")
		if err != nil {
			return err
		}
		return outputOACompleteCollection(rt, "forms", forms)
	},
}

func oaNumberedInstanceShortcut(command, tool, description, intent string, options oaApprovalListOptions) shortcut.Shortcut {
	declaration := shortcut.Shortcut{
		Service: "oa", Command: command, Product: "oa",
		Description: description, Intent: intent, Risk: shortcut.RiskRead,
		Safety: oaReadSafety(), OutputRollout: output.RolloutUnifiedActive,
		Contract: oaContract(command, description, intent, true,
			oaCollectionResult("instances", description), oaPagePagination("page"),
			oaApprovalListParamDecls(options),
			"dws oa "+command+" --page 1 --limit 20"),
		Flags: oaApprovalListFlags(options),
		Constraints: []shortcut.Constraint{
			{Kind: shortcut.ConstraintCustom, Flags: []string{"page"}, Description: "--page 必须大于 0"},
			{Kind: shortcut.ConstraintCustom, Flags: []string{"limit"}, Description: "--limit 必须在 1-100"},
			{Kind: shortcut.ConstraintCustom, Flags: []string{"create-time-from", "create-time-to", "finish-time-from", "finish-time-to"}, Description: oaListTimeFormat + "。无时区的日期时间按 DWS_TIMEZONE（默认上海）解释。纯日期截止按上海当日日末比较，显式截止时刻按实际时刻比较，同类起始不能晚于截止。请求按上海日期筛选，create-time 指创建时间，finish-time 指审批完成时间。允许单端，省略时 CLI 不补默认窗口。"},
		},
		Tips: []string{"dws oa " + command + " --page 1 --limit 20"},
	}
	declaration.Validate = func(rt *shortcut.RuntimeContext) error {
		return validateOAApprovalList(rt, options)
	}
	declaration.Execute = func(rt *shortcut.RuntimeContext) error {
		page, _ := parseOAApprovalListPage(rt, "page", 1)
		return oaInstancePage(rt, tool, oaApprovalListParams(rt, options), page)
	}
	return declaration
}

var ListExecuted = oaNumberedInstanceShortcut(
	"+list-executed", "get_done_tasks", "获取当前用户已经处理过的审批单列表",
	"需要回顾当前用户已同意或拒绝过的审批实例时使用；与待办、已发起和抄送列表分开。",
	oaApprovalListOptions{includeStatus: true, includeCreateAliases: true},
)

var ListSubmitted = oaNumberedInstanceShortcut(
	"+list-submitted", "get_submitted_instances", "获取当前用户已发起的审批单列表",
	"需要查看当前用户发起的审批实例和当前状态时使用；返回稳定 processInstanceId 与可续页证据。",
	oaApprovalListOptions{includeStatus: true},
)

var ListCc = oaNumberedInstanceShortcut(
	"+list-cc", "get_noticed_instances", "获取抄送当前用户的审批单列表",
	"查看抄送给当前用户的审批实例。默认仅返回当前页，缺 hasMore 时最多补读一页确认，补读非空时从该页续查。",
	oaApprovalListOptions{includeUnreadOnly: true},
)

func init() {
	collabpaging.Enable(&ListPending, &ListForms, &ListExecuted, &ListSubmitted, &ListCc)
	shortcut.Register(ListPending, ListForms, SearchForms, ListExecuted, ListSubmitted, ListCc)
}
