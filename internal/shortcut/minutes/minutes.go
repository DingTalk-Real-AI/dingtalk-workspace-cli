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

// Package minutes contains declarative shortcuts for DingTalk AI 听记 (minutes).
// Tool names and params mirror internal/helpers/minutes.go verbatim.
package minutes

import (
	"context"
	"fmt"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd/contract"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/helpers"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/i18n"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/shortcut"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/shortcut/minutesdata"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/pkg/paging"
)

// listeningNoteCmdTool is the gateway-registered name of the 听记指令 tool.
// It is registered under a Chinese title; the legacy English name returns
// "PARAM_ERROR - 未找到指定工具". Copied verbatim from the helper.
const listeningNoteCmdTool = "执行听记指令-发起AI听记录音"

// ── list ────────────────────────────────────────────────────────────────────

var (
	minutesListStart = shortcut.Flag{Name: "start", Type: shortcut.FlagString, Desc: i18n.T("创建时间下限（别名 --start-time），支持 13 位毫秒时间戳、YYYY-MM-DD、本地日期时间或 RFC3339，与 --days 互斥")}
	minutesListEnd   = shortcut.Flag{Name: "end", Type: shortcut.FlagString, Desc: i18n.T("创建时间上限（别名 --end-time），格式同 --start，纯日期包含本地当天，与 --days 互斥")}
)

var ListMine = shortcut.Shortcut{
	OutputRollout: output.RolloutUnifiedActive,
	Service:       "minutes",
	Command:       "+list-mine",
	Product:       "minutes",
	Description:   "查询我创建的听记列表",
	Intent:        "当你想找回自己发起或录制的某次听记（会议纪要），却只记得大概的标题关键字时使用；可按关键字筛选并分页，返回自己创建的听记列表及其 taskUuid，便于后续查看摘要、转写或待办。",
	Risk:          shortcut.RiskRead,
	Safety: contract.SafetySpec{
		Effect: "read", Risk: "low",
		Confirmation: "not_required", Idempotency: "idempotent",
	},
	Contract: corecmd.ContractDecl{
		Identity: contract.ToolIdentitySpec{
			ProductID:      "minutes",
			Name:           "shortcut_list_mine",
			CanonicalPath:  "minutes.shortcut_list_mine",
			CLIPath:        "minutes +list-mine",
			PrimaryCLIPath: "minutes +list-mine",
		},
		Description: "查询我创建的听记列表",
		Interface: &contract.InterfaceSpec{
			Mode:         "composite",
			Availability: "available",
			Reason:       "Reviewed built-in shortcut adapter: the executable CLI owns validation, optional multi-step orchestration, output projection, and confirmation; the complete command contract is not represented by one pinned MCP interface_ref.",
		},
		Selection: contract.SelectionSpec{
			AgentSummary: "查询我创建的听记列表",
			UseWhen:      []string{"当你想找回自己发起或录制的某次听记（会议纪要），却只记得大概的标题关键字时使用；可按关键字筛选并分页，返回自己创建的听记列表及其 taskUuid，便于后续查看摘要、转写或待办。"},
			AvoidWhen:    []string{"需要该 Shortcut 未公开的底层参数、原始响应或不同执行语义时，改用对应原子命令"},
			Examples:     []string{"dws minutes +list-mine --query \"周会\" --limit 10"},
		},
		Result:     minutesListResult(),
		Pagination: minutesCursorPagination(),
	},
	Flags: []shortcut.Flag{
		{Name: "query", Type: shortcut.FlagString, Desc: "关键字筛选"},
		{Name: "limit", Type: shortcut.FlagInt, Default: "10", Desc: "每页数据条数，必须大于 0"},
		shortcut.LookbackDaysFlag(), minutesListStart, minutesListEnd,
		{Name: "cursor", Type: shortcut.FlagString, Desc: "分页 token (首页留空)"},
		{Name: "page-all", Type: shortcut.FlagBool, Desc: "自动读取该范围全部分页。" + minutesPageLimitRule},
		{Name: "page-limit", Type: shortcut.FlagInt, Default: "100", Desc: "自动翻页上限，必须大于 0。" + minutesPageLimitRule},
	},
	Constraints: minutesTimedListConstraints(false),
	Tips:        []string{`dws minutes +list-mine --query "周会" --limit 10`},
	Validate:    validateMinutesList,
	Execute: func(rt *shortcut.RuntimeContext) error {
		return callList(rt, "mine", "created")
	},
}

var ListShared = shortcut.Shortcut{
	OutputRollout: output.RolloutUnifiedActive,
	Service:       "minutes",
	Command:       "+list-shared",
	Product:       "minutes",
	Description:   "查询他人共享给我的听记列表",
	Intent:        "当你要找同事分享给你的会议听记、想快速定位别人共享过来的纪要时使用；可按关键字筛选并分页，返回他人共享给你的听记列表及 taskUuid。",
	Risk:          shortcut.RiskRead,
	Safety: contract.SafetySpec{
		Effect: "read", Risk: "low",
		Confirmation: "not_required", Idempotency: "idempotent",
	},
	Contract: corecmd.ContractDecl{
		Identity: contract.ToolIdentitySpec{
			ProductID:      "minutes",
			Name:           "shortcut_list_shared",
			CanonicalPath:  "minutes.shortcut_list_shared",
			CLIPath:        "minutes +list-shared",
			PrimaryCLIPath: "minutes +list-shared",
		},
		Description: "查询他人共享给我的听记列表",
		Interface: &contract.InterfaceSpec{
			Mode:         "composite",
			Availability: "available",
			Reason:       "Reviewed built-in shortcut adapter: the executable CLI owns validation, optional multi-step orchestration, output projection, and confirmation; the complete command contract is not represented by one pinned MCP interface_ref.",
		},
		Selection: contract.SelectionSpec{
			AgentSummary: "查询他人共享给我的听记列表",
			UseWhen:      []string{"当你要找同事分享给你的会议听记、想快速定位别人共享过来的纪要时使用；可按关键字筛选并分页，返回他人共享给你的听记列表及 taskUuid。"},
			AvoidWhen:    []string{"需要该 Shortcut 未公开的底层参数、原始响应或不同执行语义时，改用对应原子命令"},
			Examples:     []string{"dws minutes +list-shared --limit 20"},
		},
		Result:     minutesListResult(),
		Pagination: minutesCursorPagination(),
	},
	Flags: []shortcut.Flag{
		{Name: "query", Type: shortcut.FlagString, Desc: "关键字筛选"},
		{Name: "limit", Type: shortcut.FlagInt, Default: "10", Desc: "每页数据条数，必须大于 0"},
		{Name: "cursor", Type: shortcut.FlagString, Desc: "分页 token (首页留空)"},
		{Name: "page-all", Type: shortcut.FlagBool, Desc: "自动读取该范围全部分页。" + minutesPageLimitRule},
		{Name: "page-limit", Type: shortcut.FlagInt, Default: "100", Desc: "自动翻页上限，必须大于 0。" + minutesPageLimitRule},
	},
	Constraints: minutesListConstraints(false),
	Tips:        []string{`dws minutes +list-shared --limit 20`},
	Validate:    validateMinutesList,
	Execute: func(rt *shortcut.RuntimeContext) error {
		return callList(rt, "shared", "shared")
	},
}

var ListAll = shortcut.Shortcut{
	OutputRollout: output.RolloutUnifiedActive,
	Service:       "minutes",
	Command:       "+list-all",
	Product:       "minutes",
	Description:   "预览或完整查询我有权限访问的听记列表",
	Intent:        "当你不确定某条听记是自己创建还是别人共享时使用；默认只返回可续拉预览且不声称 accessible 完整，显式 --page-all 才分别追完「我创建的」和「共享给我的」、按 taskUuid 去重，并在两个范围都耗尽后交付 complete=true。",
	Risk:          shortcut.RiskRead,
	Safety: contract.SafetySpec{
		Effect: "read", Risk: "low",
		Confirmation: "not_required", Idempotency: "idempotent",
	},
	Contract: corecmd.ContractDecl{
		Identity: contract.ToolIdentitySpec{
			ProductID:      "minutes",
			Name:           "shortcut_list_all",
			CanonicalPath:  "minutes.shortcut_list_all",
			CLIPath:        "minutes +list-all",
			PrimaryCLIPath: "minutes +list-all",
		},
		Description: "预览或完整查询我有权限访问的听记列表",
		Interface: &contract.InterfaceSpec{
			Mode:         "composite",
			Availability: "available",
			Reason:       "Reviewed built-in shortcut adapter: the executable CLI owns validation, optional multi-step orchestration, output projection, and confirmation; the complete command contract is not represented by one pinned MCP interface_ref.",
		},
		Selection: contract.SelectionSpec{
			AgentSummary: "预览或完整查询我有权限访问的听记列表",
			UseWhen:      []string{"当你不确定某条听记是自己创建还是别人共享时使用；默认只返回可续拉预览且不声称 accessible 完整，显式 --page-all 才分别追完 mine/shared 并证明完整。"},
			AvoidWhen:    []string{"需要该 Shortcut 未公开的底层参数、原始响应或不同执行语义时，改用对应原子命令"},
			Examples:     []string{"dws minutes +list-all --query \"周会\" --page-all"},
		},
		Result:     minutesListResult(),
		Pagination: minutesCursorPagination(),
	},
	Flags: []shortcut.Flag{
		{Name: "query", Type: shortcut.FlagString, Desc: "关键字筛选"},
		{Name: "limit", Type: shortcut.FlagInt, Default: "10", Desc: "每页数据条数，必须大于 0"},
		shortcut.LookbackDaysFlag(), minutesListStart, minutesListEnd,
		{Name: "cursor", Type: shortcut.FlagString, Desc: "单端点预览的分页 token；不能与 --page-all 同用"},
		{Name: "page-all", Type: shortcut.FlagBool, Desc: "分别追完 mine/shared 并合并 accessible 全集。" + minutesPageLimitRule},
		{Name: "page-limit", Type: shortcut.FlagInt, Default: "100", Desc: "每个范围的自动翻页上限，必须大于 0。" + minutesPageLimitRule},
	},
	Constraints: minutesTimedListConstraints(true),
	Tips:        []string{`dws minutes +list-all --query "周会" --page-all`},
	Validate:    validateMinutesList,
	Execute: func(rt *shortcut.RuntimeContext) error {
		return callList(rt, "all", "noLimit")
	},
}

const minutesPageLimitRule = "--page-limit 仅与 --page-all 一起使用"

func minutesTimedListConstraints(accessible bool) []shortcut.Constraint {
	return append(minutesListConstraints(accessible),
		shortcut.Constraint{Kind: shortcut.ConstraintMutuallyExclusive, Flags: []string{"days", "start"}, PresenceOnly: true},
		shortcut.Constraint{Kind: shortcut.ConstraintMutuallyExclusive, Flags: []string{"days", "end"}, PresenceOnly: true},
		shortcut.Constraint{Kind: shortcut.ConstraintCustom, Flags: []string{"start", "end"}, Description: "开始时间不能晚于结束时间"},
	)
}

func minutesListConstraints(accessible bool) []shortcut.Constraint {
	constraints := []shortcut.Constraint{
		{Kind: shortcut.ConstraintCustom, Flags: []string{"limit", "page-limit"}, Description: "--limit 和 --page-limit 必须大于 0"},
		{Kind: shortcut.ConstraintCustom, Flags: []string{"page-all", "page-limit"}, Description: minutesPageLimitRule},
	}
	if accessible {
		constraints = append(constraints, shortcut.Constraint{Kind: shortcut.ConstraintMutuallyExclusive, Flags: []string{"cursor", "page-all"}})
	}
	return constraints
}

func validateMinutesList(rt *shortcut.RuntimeContext) error {
	if rt.Changed("page-limit") && !rt.Bool("page-all") {
		return fmt.Errorf(minutesPageLimitRule)
	}
	if rt.Int("limit") <= 0 || rt.Int("page-limit") <= 0 {
		return fmt.Errorf("--limit 和 --page-limit 必须大于 0")
	}
	if days := rt.Int("days"); rt.Changed("days") && (days < 1 || days > shortcut.MaxLookbackDays) {
		return apperrors.NewValidation(fmt.Sprintf("--days 必须在 1-%d 之间", shortcut.MaxLookbackDays))
	}
	return nil
}

// Resolve once per command so every page and both accessible scopes agree.
func minutesLookbackParams(rt *shortcut.RuntimeContext) map[string]any {
	params := map[string]any{}
	if rt.Changed("days") {
		start, end := shortcut.LookbackWindow(time.Now(), rt.Int("days"))
		params["createTimeStart"] = float64(start.UnixMilli())
		params["createTimeEnd"] = float64(end.UnixMilli())
	}
	return params
}

func minutesListBound(flag, value string) (int64, error) {
	if len(value) == 13 {
		if ms, err := strconv.ParseUint(value, 10, 64); err == nil {
			return int64(ms), nil
		}
	}
	// Keep the calendar date in UTC until we resolve the local boundary.
	// Parsing straight into time.Local can normalize a missing midnight to yesterday.
	if day, err := time.Parse(time.DateOnly, value); err == nil {
		if flag == "end" {
			return minutesListDayStart(day.AddDate(0, 0, 1), time.Local).UnixMilli() - 1, nil
		}
		return minutesListDayStart(day, time.Local).UnixMilli(), nil
	}
	instant, _, err := shortcut.ParseLocalSearchTime(flag, value)
	if err != nil {
		return 0, apperrors.NewValidation(i18n.Tf("--%s 必须是 13 位毫秒时间戳、YYYY-MM-DD、本地日期时间或 RFC3339 时间", flag))
	}
	return instant.UnixMilli(), nil
}

// Visit offset intervals in order so a repeated midnight resolves to the first one.
func minutesListDayStart(day time.Time, loc *time.Location) time.Time {
	cursor := day.AddDate(0, 0, -1).In(loc)
	for {
		_, offset := cursor.Zone()
		midnight := day.Add(-time.Duration(offset) * time.Second).In(loc)
		if midnight.Before(cursor) {
			return cursor // A forward jump skipped midnight.
		}
		_, next := cursor.ZoneBounds()
		if next.IsZero() || !next.After(cursor) || midnight.Before(next) {
			return midnight
		}
		cursor = next
	}
}

type minutesListCollection struct {
	Rows              []map[string]any
	Pages             int
	Complete          bool
	EndpointExhausted bool
	NextToken         string
	StopReason        paging.StopReason
	Warnings          []string
}

// callList wraps one list_by_keyword_and_time_range scope. mine/shared may
// prove completeness by exhausting their own endpoint. The legacy noLimit/all
// endpoint is only a preview unless callAccessibleList separately exhausts and
// merges mine+shared.
func callList(rt *shortcut.RuntimeContext, scope, belonging string) error {
	base := minutesLookbackParams(rt)
	if rt.Changed("start") {
		start, err := minutesListBound("start", rt.Str("start"))
		if err != nil {
			return err
		}
		base["createTimeStart"] = float64(start)
	}
	if rt.Changed("end") {
		end, err := minutesListBound("end", rt.Str("end"))
		if err != nil {
			return err
		}
		if start, ok := base["createTimeStart"].(float64); ok && start > float64(end) {
			return apperrors.NewValidation(i18n.T("--end 不能早于 --start"))
		}
		base["createTimeEnd"] = float64(end)
	}
	if scope == "all" && rt.Bool("page-all") {
		return callAccessibleList(rt, base)
	}
	base["belongingConditionId"] = belonging
	base["maxResults"] = rt.Int("limit")
	if rt.Changed("query") {
		base["keyword"] = rt.Str("query")
	}
	result, err := collectMinutesListScope(rt, base, rt.Str("cursor"), rt.Bool("page-all"), rt.Int("page-limit"))
	if err != nil && result.Pages == 0 {
		return err
	}
	if scope == "all" {
		result.Complete = false
	}
	payload := minutesListPayload(scope, result)
	if scope == "all" {
		next := "dws minutes +list-all --page-all"
		if rt.Changed("days") {
			next += fmt.Sprintf(" --days %d", rt.Int("days"))
		}
		for _, flag := range []string{"start", "end"} {
			if rt.Changed(flag) {
				next += fmt.Sprintf(" --%s %q", flag, rt.Str(flag))
			}
		}
		if rt.Changed("query") {
			next += " --query " + minutesListQueryArg(runtime.GOOS, rt.Str("query"))
		}
		if rt.Changed("limit") {
			next += fmt.Sprintf(" --limit %d", rt.Int("limit"))
		}
		payload["nextAction"] = next
	}
	return outputMinutesListResult(rt, payload, result, err)
}

func minutesListQueryArg(goos, query string) string {
	quoted := helpers.ShellQuoteArg(query)
	// cmd.exe ignores POSIX single quotes and PowerShell can expand a leading @name.
	if goos == "windows" && (quoted != query || strings.HasPrefix(query, "@")) {
		return "REPLACE_QUERY"
	}
	return quoted
}

func callAccessibleList(rt *shortcut.RuntimeContext, extra map[string]any) error {
	result, ledger, err := collectAccessibleMinutes(rt, extra)
	if err != nil && result.Pages == 0 {
		return err
	}
	payload := minutesListPayload("all", result)
	payload["scopeLedger"] = ledger
	if err != nil && result.NextToken != "" {
		payload["nextAction"] = "retry the incomplete scope with its reported nextToken"
	}
	return outputMinutesListResult(rt, payload, result, err)
}

func collectAccessibleMinutes(rt *shortcut.RuntimeContext, extra map[string]any) (minutesListCollection, []map[string]any, error) {
	rows := make([]map[string]any, 0)
	seenIDs := map[string]bool{}
	ledger := make([]map[string]any, 0, 2)
	pages := 0
	for _, item := range []struct{ scope, belonging string }{{"mine", "created"}, {"shared", "shared"}} {
		base := cloneMinutesListParams(extra)
		base["belongingConditionId"] = item.belonging
		base["maxResults"] = rt.Int("limit")
		if query := rt.Str("query"); query != "" {
			base["keyword"] = query
		}
		part, err := collectMinutesListScope(rt, base, "", true, rt.Int("page-limit"))
		pages += part.Pages
		for _, row := range part.Rows {
			id, _ := row["taskUuid"].(string)
			if seenIDs[id] {
				continue
			}
			seenIDs[id] = true
			rows = append(rows, row)
		}
		ledgerEntry := map[string]any{"scope": item.scope, "pages": part.Pages, "count": len(part.Rows), "complete": part.Complete}
		if part.NextToken != "" {
			ledgerEntry["nextToken"] = part.NextToken
		}
		ledger = append(ledger, ledgerEntry)
		if err != nil {
			return minutesListCollection{Rows: rows, Pages: pages, Complete: false, EndpointExhausted: false, NextToken: part.NextToken, StopReason: part.StopReason, Warnings: part.Warnings}, ledger, err
		}
	}
	return minutesListCollection{Rows: rows, Pages: pages, Complete: true, EndpointExhausted: true, StopReason: paging.StopComplete}, ledger, nil
}

func collectMinutesListScope(rt *shortcut.RuntimeContext, base map[string]any, cursor string, pageAll bool, pageLimit int) (minutesListCollection, error) {
	result := minutesListCollection{Rows: make([]map[string]any, 0)}
	seenIDs := map[string]bool{}
	outcome := paging.FetchAll(rt.Command().Context(), func(ctx context.Context, token string) (paging.Page, error) {
		params := cloneMinutesListParams(base)
		if token != "" {
			params["nextToken"] = token
		}
		data, err := rt.CallMCPReadDataContext(ctx, "minutes", "list_by_keyword_and_time_range", params)
		if err != nil {
			return paging.Page{}, err
		}
		page, err := minutesdata.ParseListPage(data)
		if err != nil {
			return paging.Page{}, err
		}
		if !page.HasMoreKnown {
			return paging.Page{}, fmt.Errorf("minutes list response omits pagination completeness")
		}
		projected, err := minutesdata.ProjectList(page)
		if err != nil {
			return paging.Page{}, err
		}
		before := len(result.Rows)
		for _, row := range projected {
			id, _ := row["taskUuid"].(string)
			if !seenIDs[id] {
				seenIDs[id] = true
				result.Rows = append(result.Rows, row)
			}
		}
		next := ""
		if page.HasMore {
			next = page.NextToken
		}
		return paging.Page{Collected: len(result.Rows) - before, RawCount: len(projected), Exhausted: !page.HasMore, NextCursor: next}, nil
	}, paging.Options{InitialCursor: cursor, SinglePage: !pageAll, PageLimit: pageLimit})
	result.Pages, result.NextToken = outcome.Pages, outcome.LastCursor
	result.Complete, result.EndpointExhausted = outcome.Complete, outcome.Complete
	result.StopReason, result.Warnings = outcome.StopReason, outcome.Warnings
	if !outcome.Complete && outcome.LastCursor == "" && outcome.Err == nil {
		return result, apperrors.NewAPI("听记列表未读取完整，缺少安全的续页位置",
			apperrors.WithOperation("minutes/list_by_keyword_and_time_range"),
			apperrors.WithFailureStage("pagination"), apperrors.WithReason(string(outcome.StopReason)),
			apperrors.WithExecutionStarted(true))
	}
	return result, outcome.Err
}

func minutesListPayload(scope string, result minutesListCollection) map[string]any {
	payload := map[string]any{
		"scope": scope, "count": len(result.Rows), "minutes": result.Rows,
		"pages": result.Pages, "complete": result.Complete, "endpointExhausted": result.EndpointExhausted,
	}
	reason := result.StopReason
	if !result.Complete && reason == paging.StopComplete {
		reason = paging.StopSinglePage
	}
	helpers.AddPagingOutcome(payload, paging.Result{Complete: result.Complete, StopReason: reason, Warnings: result.Warnings})
	if result.NextToken != "" {
		payload["nextToken"] = result.NextToken
	}
	return payload
}

func cloneMinutesListParams(source map[string]any) map[string]any {
	cloned := make(map[string]any, len(source)+2)
	for key, value := range source {
		cloned[key] = value
	}
	return cloned
}

// callListProject reshapes the raw list_by_keyword_and_time_range response into a
// clean listening-note list (taskUuid/title/creator/startTime/endTime/url/status)
// — the clean output projection applied to every list command.
// The list container and field names are probed defensively across candidate
// keys so the projection tolerates response-shape drift; unknown keys are never
// invented.
func callListProject(data map[string]any) ([]map[string]any, error) {
	page, err := minutesdata.ParseListPage(data)
	if err != nil {
		return nil, err
	}
	return minutesdata.ProjectList(page)
}

// ── get ─────────────────────────────────────────────────────────────────────

// ── update ──────────────────────────────────────────────────────────────────

// ── record ──────────────────────────────────────────────────────────────────

var RecordStart = shortcut.Shortcut{
	Service:     "minutes",
	Command:     "+record-start",
	Product:     "minutes",
	Description: "发起听记（开始录音）",
	Intent:      "当你要开始一场实时会议/通话的 AI 听记、立刻启动录音时使用；可选传入 AI 助理会话 ID。只有回执明确返回 taskUuid 时才标记为已绑定并允许后续控制；若只确认受理则返回 controlReady=false 并停止，绝不通过最新一条听记猜测录音目标。",
	Risk:        shortcut.RiskWrite,
	Safety: contract.SafetySpec{
		Effect: "write", Risk: "medium",
		Confirmation: "user_required", Idempotency: "unknown",
	},
	Contract: corecmd.ContractDecl{
		Identity: contract.ToolIdentitySpec{
			ProductID:      "minutes",
			Name:           "shortcut_record_start",
			CanonicalPath:  "minutes.shortcut_record_start",
			CLIPath:        "minutes +record-start",
			PrimaryCLIPath: "minutes +record-start",
		},
		Description: "发起听记（开始录音）",
		Interface: &contract.InterfaceSpec{
			Mode:         "composite",
			Availability: "available",
			Reason:       "Reviewed built-in shortcut adapter: the executable CLI owns validation, optional multi-step orchestration, output projection, and confirmation; the complete command contract is not represented by one pinned MCP interface_ref.",
		},
		Selection: contract.SelectionSpec{
			AgentSummary: "发起听记（开始录音）",
			UseWhen:      []string{"当你要开始一场实时会议/通话的 AI 听记、立刻启动录音时使用；只有回执明确返回 taskUuid 才能继续控制，未返回时必须报告未绑定并停止。"},
			AvoidWhen:    []string{"需要该 Shortcut 未公开的底层参数、原始响应或不同执行语义时，改用对应原子命令"},
			Examples:     []string{"dws minutes +record-start --session-id <sessionId>"},
		},
		Result: minutesRecordResult(),
	},
	Flags: []shortcut.Flag{
		{Name: "session-id", Type: shortcut.FlagString, Desc: "AI 助理会话 ID (可选)"},
	},
	Tips: []string{`dws minutes +record-start --session-id <sessionId>`},
	Execute: func(rt *shortcut.RuntimeContext) error {
		params := map[string]any{"cmd": "create"}
		if rt.Changed("session-id") {
			params["sessionId"] = rt.Str("session-id")
		}
		return executeRecordCommand(rt, "create", "", params)
	},
}

var RecordPause = shortcut.Shortcut{
	Service:     "minutes",
	Command:     "+record-pause",
	Product:     "minutes",
	Description: "暂停听记录音",
	Intent:      "录音进行中想临时中断（如中场休息、切换话题）又不想结束整条听记时使用；传入正在录音的听记 taskUuid，会真实暂停该次录音，之后可用 +record-resume 继续。",
	Risk:        shortcut.RiskWrite,
	Safety: contract.SafetySpec{
		Effect: "write", Risk: "medium", Confirmation: "user_required", Idempotency: "unknown",
	},
	Contract: withMinutesRecordResult(minutesContract(
		"+record-pause",
		"暂停听记录音",
		"实时听记仍在录制，但要临时中断且保留后续恢复能力时使用；必须传当前录制任务的 taskUuid。",
		[]string{"会议已经结束时使用 +record-stop；只是查看听记状态或内容时使用只读命令"},
		[]string{"dws minutes +record-pause --id <taskUuid>"},
	)),
	Flags: []shortcut.Flag{
		{Name: "id", Type: shortcut.FlagString, Desc: "听记 taskUuid", Required: true},
		{Name: "session-id", Type: shortcut.FlagString, Desc: "AI 助理会话 ID (可选)"},
	},
	Tips: []string{`dws minutes +record-pause --id <taskUuid>`},
	Execute: func(rt *shortcut.RuntimeContext) error {
		params := map[string]any{"cmd": "pause", "uuid": rt.Str("id")}
		if rt.Changed("session-id") {
			params["sessionId"] = rt.Str("session-id")
		}
		return executeRecordCommand(rt, "pause", rt.Str("id"), params)
	},
}

var RecordResume = shortcut.Shortcut{
	Service:     "minutes",
	Command:     "+record-resume",
	Product:     "minutes",
	Description: "恢复听记录音",
	Intent:      "之前用 +record-pause 暂停过的听记，现在想接着录时使用；传入该听记 taskUuid，会真实恢复录音，继续追加到同一条听记中。",
	Risk:        shortcut.RiskWrite,
	Safety: contract.SafetySpec{
		Effect: "write", Risk: "medium", Confirmation: "user_required", Idempotency: "unknown",
	},
	Contract: withMinutesRecordResult(minutesContract(
		"+record-resume",
		"恢复听记录音",
		"实时听记此前已暂停、现在要继续向同一 taskUuid 追加录音时使用。",
		[]string{"已经结束的听记不能恢复；要新建录制时使用 +record-start"},
		[]string{"dws minutes +record-resume --id <taskUuid>"},
	)),
	Flags: []shortcut.Flag{
		{Name: "id", Type: shortcut.FlagString, Desc: "听记 taskUuid", Required: true},
		{Name: "session-id", Type: shortcut.FlagString, Desc: "AI 助理会话 ID (可选)"},
	},
	Tips: []string{`dws minutes +record-resume --id <taskUuid>`},
	Execute: func(rt *shortcut.RuntimeContext) error {
		params := map[string]any{"cmd": "resume", "uuid": rt.Str("id")}
		if rt.Changed("session-id") {
			params["sessionId"] = rt.Str("session-id")
		}
		return executeRecordCommand(rt, "resume", rt.Str("id"), params)
	},
}

var RecordStop = shortcut.Shortcut{
	Service:     "minutes",
	Command:     "+record-stop",
	Product:     "minutes",
	Description: "结束听记录音",
	Intent:      "会议开完、想彻底停止录音并让系统开始生成转写与 AI 纪要时使用；传入正在录音的听记 taskUuid，会真实结束该次录音，结束后无法再恢复到这条听记继续录。",
	Risk:        shortcut.RiskWrite,
	Safety: contract.SafetySpec{
		Effect: "write", Risk: "medium", Confirmation: "user_required", Idempotency: "unknown",
	},
	Contract: withMinutesRecordResult(minutesContract(
		"+record-stop",
		"结束听记录音",
		"会议结束且要永久停止指定 taskUuid 的实时录制，让服务进入转写和纪要处理阶段时使用。",
		[]string{"仍计划继续录音时使用 +record-pause；结束后不能通过 +record-resume 继续同一条录制"},
		[]string{"dws minutes +record-stop --id <taskUuid>"},
	)),
	Flags: []shortcut.Flag{
		{Name: "id", Type: shortcut.FlagString, Desc: "听记 taskUuid", Required: true},
		{Name: "session-id", Type: shortcut.FlagString, Desc: "AI 助理会话 ID (可选)"},
	},
	Tips: []string{`dws minutes +record-stop --id <taskUuid>`},
	Execute: func(rt *shortcut.RuntimeContext) error {
		params := map[string]any{"cmd": "end", "uuid": rt.Str("id")}
		if rt.Changed("session-id") {
			params["sessionId"] = rt.Str("session-id")
		}
		return executeRecordCommand(rt, "end", rt.Str("id"), params)
	},
}

func executeRecordCommand(rt *shortcut.RuntimeContext, expectedCmd, taskUUID string, params map[string]any) error {
	data, err := rt.CallMCPWriteDataStrict("minutes", listeningNoteCmdTool, params)
	if err != nil {
		return err
	}
	result, err := minutesdata.RecordResult(expectedCmd, taskUUID, data)
	if err != nil {
		return err
	}
	boundTaskUUID := taskUUID
	if expectedCmd == "create" {
		boundTaskUUID = minutesdata.TaskUUID(result)
	}
	payload := map[string]any{
		"accepted":     true,
		"command":      expectedCmd,
		"bound":        boundTaskUUID != "",
		"controlReady": boundTaskUUID != "",
		"result":       result,
	}
	if boundTaskUUID != "" {
		payload["taskUuid"] = boundTaskUUID
	} else {
		payload["reason"] = "gateway_did_not_return_task_uuid"
	}
	return rt.Output(payload)
}

// ── mind-graph ──────────────────────────────────────────────────────────────

// ── speaker ─────────────────────────────────────────────────────────────────

// ── hot-word ────────────────────────────────────────────────────────────────

// ── replace-text ────────────────────────────────────────────────────────────

// ── upload ──────────────────────────────────────────────────────────────────

// ── permission ──────────────────────────────────────────────────────────────

// ── tag ─────────────────────────────────────────────────────────────────────

func init() {
	shortcut.Register(finalizeMinutesShortcuts(
		ListMine,
		ListShared,
		ListAll,
		RecordStart,
		RecordPause,
		RecordResume,
		RecordStop,
	)...)
}
