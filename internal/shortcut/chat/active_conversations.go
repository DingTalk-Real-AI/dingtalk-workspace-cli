// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0

package chat

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd/contract"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/helpers"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/shortcut"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/shortcut/chatmsg"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/pkg/cmdutil"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/pkg/paging"
)

const (
	activeConversationsOperation     = "chat/search_messages_by_time_range"
	activeConversationsMaxPageSize   = 100
	activeConversationsTargetPages   = 10
	activeConversationsDefaultPages  = 50
	activeConversationsMaxPages      = 500
	activeConversationsDefaultDelay  = 200
	activeConversationsMaxDelay      = 60000
	activeConversationsTotalTimeout  = 300
	activeConversationsMaxTimeout    = 3600
	activeConversationsRangeSemantic = "[start,end)"
	activeConversationsLimitRule     = "--limit 必须为正整数，使用 --page-all 时必须在 1-100 之间"
	activeConversationsIntent        = "当你只需要知道最近 24 小时或指定时间范围内哪些单聊或群聊出现了新消息，而不需要读取消息正文时使用。省略 --start 时从有效 --end 往前推 24 小时，省略 --end 时固定为当前时间取整秒。可用 --days 指定回看天数。默认只读一页。单独传 --limit N 时每页读取 100 条消息，默认 20 秒内最多读 10 页，取最多 N 个会话。--page-all 按全量模式翻页。按 openConversationId 去重，并返回会话名称、类型和时间窗内最新消息时间。"
)

var activeConversationsLocation = time.FixedZone("Asia/Shanghai", 8*60*60)

// Inspect the original fraction: time.Parse silently truncates digits beyond
// nanoseconds, which must not make a nonzero subsecond boundary look integral.
var activeConversationsNonzeroFraction = regexp.MustCompile(`[.,]0*[1-9]`)

// ActiveConversations returns the distinct direct and group conversations
// that contain at least one message in a requested time range. The lower API
// returns grouped message details, so this Shortcut owns cursor exhaustion,
// conversation deduplication, latest-time calculation, and completeness.
var ActiveConversations = shortcut.Shortcut{
	OutputRollout: output.RolloutUnifiedActive,
	Service:       "chat",
	Command:       "+recent-conversations",
	Product:       "chat",
	Description:   "列出指定时间以来有新消息的单聊和群聊",
	Intent:        activeConversationsIntent,
	Risk:          shortcut.RiskRead,
	Safety: contract.SafetySpec{
		Effect: "read", Risk: "low",
		Confirmation: "not_required", Idempotency: "idempotent",
	},
	Contract: corecmd.ContractDecl{
		Identity: contract.ToolIdentitySpec{
			ProductID: "chat",
			// Keep the stable Schema identity while changing the preferred CLI spelling.
			Name:           "shortcut_active_conversations",
			CanonicalPath:  "chat.shortcut_active_conversations",
			CLIPath:        "chat +recent-conversations",
			PrimaryCLIPath: "chat +recent-conversations",
			Aliases:        []string{"chat +active-conversations"},
		},
		Description: "列出指定时间以来有新消息的单聊和群聊",
		Interface: &contract.InterfaceSpec{
			Mode:         contract.InterfaceModeComposite,
			Availability: contract.InterfaceAvailable,
			Reason:       "Reviewed Chat Shortcut composite: the CLI owns time normalization, cursor exhaustion, conversation deduplication, latest-message aggregation, stable projection, and completeness metadata over chat/search_messages_by_time_range.",
		},
		Selection: contract.SelectionSpec{
			AgentSummary: "列出指定时间以来有新消息的单聊和群聊",
			UseWhen:      []string{activeConversationsIntent},
			AvoidWhen:    []string{"需要读取消息正文或按发送者、关键词、@对象筛选时使用 +search-msg；需要不区分是否有新消息的全部会话时使用 +conversation-list；监听未来消息时使用 event +listen-im"},
			Examples: []string{
				"dws chat +recent-conversations --days 3 --limit 5 --timeout 3",
				"dws chat +recent-conversations --start \"2026-09-07T00:00:00+08:00\" --end \"2026-09-08T00:00:00+08:00\"",
			},
		},
		Parameters: []contract.ParamDecl{
			{Name: "start", Property: "startTime"},
			{Name: "end", Property: "endTime"},
			{Name: "limit", Property: "limit"},
			{Name: "cursor", Property: "cursor"},
		},
		Result: &contract.ResultSpec{
			Outcomes:   []contract.ResultOutcome{contract.ResultOutcomeSuccess, contract.ResultOutcomeFailure},
			DataSchema: activeConversationsResultSchema(),
			SensitivePaths: []string{
				"conversations.conversationId", "conversations.name",
			},
		},
		Pagination: &contract.PaginationSpec{
			Kind:                  contract.PaginationKindCursor,
			CursorParameter:       "cursor",
			MetaPath:              contract.PaginationMetaPath,
			EndpointExhaustedPath: contract.PaginationExhaustedPath,
			NextTokenPath:         contract.PaginationNextTokenPath,
		},
	},
	Flags: []shortcut.Flag{
		{Name: "days", Type: shortcut.FlagInt, Desc: "从有效 --end 往前回看天数（1-3650），不能与 --start 同用；省略时默认最近 24 小时"},
		{Name: "timeout", Type: shortcut.FlagInt, Default: "20", Desc: "查询总预算（正整数秒，默认 20），与 --total-timeout 取较小值，超时保留已验证页。本地参数遮蔽全局 --timeout，单次 HTTP 请求超时仍默认 30 秒"},
		{Name: "page-all", Type: shortcut.FlagBool, Desc: "全量翻页，默认最多 50 页。--page-limit 仅与 --page-all 一起使用。此时 --limit 只控制每页消息数。检查 complete、stopReason、warnings 判断完整性"},
		{Name: "start", Type: shortcut.FlagString, Desc: "开始时间（包含，别名 --start-time、--since），选填；省略时从有效 --end 往前推 24 小时，两个时间参数都省略时查询最近 24 小时；支持 RFC3339、YYYY-MM-DD、空格或 T 分隔的日期时间（秒可省略）；无时区按 DWS_TIMEZONE 解析，默认 Asia/Shanghai；查询时间边界仅支持整秒，拒绝非零小数秒；显式传入 --start 时不能为空白；--end 必须晚于 --start；使用非首页 --cursor 时必须显式复用原查询的 --start 和 --end"},
		{Name: "end", Type: shortcut.FlagString, Desc: "结束时间（不包含），格式同 --start；仅传 YYYY-MM-DD 时包含当天，以当地次日零点为结束边界；查询时间边界仅支持整秒，拒绝非零小数秒；不传时固定为本次查询当前时间向下取整秒，不包含当前未结束秒；有效整秒区间的 --end 必须晚于 --start；使用非首页 --cursor 时必须显式复用原查询的 --start 和 --end"},
		{Name: "limit", Type: shortcut.FlagInt, Default: strconv.Itoa(activeConversationsMaxPageSize), Desc: "默认只读一页。单独传 --limit N 时最多返回 N 个去重会话，每页读取 100 条消息，默认 20 秒内最多读 10 页。与 --page-all 同用时指定每页消息数。" + activeConversationsLimitRule},
		{Name: "cursor", Type: shortcut.FlagString, Default: "0", Desc: "续页游标。使用非首页 --cursor 时必须显式复用原查询的 --start 和 --end，保持同一 profile 和原有 --limit、--page-all 用法。续页批次不包含此前结果，complete 始终为 false"},
		{Name: "page-limit", Type: shortcut.FlagInt, Default: strconv.Itoa(activeConversationsDefaultPages), Desc: "全量模式的页数上限。--page-limit 仅与 --page-all 一起使用。--page-limit 必须在 1-500 之间。达到上限仍有下一页时返回 complete=false 和 next_token"},
		{Name: "page-delay", Type: shortcut.FlagInt, Default: strconv.Itoa(activeConversationsDefaultDelay), Desc: "自动分页间隔毫秒数；--page-delay 必须在 0-60000 之间；默认 200，0 表示不等待；等待可取消"},
		{Name: "total-timeout", Type: shortcut.FlagInt, Default: strconv.Itoa(activeConversationsTotalTimeout), Desc: "本次执行的总查询预算（秒，含所有页、重试和分页等待）；--total-timeout 必须在 1-3600 之间；默认 300；与 --timeout 取较小值；超时保留已验证页面"},
	},
	Constraints: []shortcut.Constraint{
		{Kind: shortcut.ConstraintMutuallyExclusive, Flags: []string{"days", "start"}},
		{Kind: shortcut.ConstraintCustom, Flags: []string{"page-all", "page-limit"}, Description: "--page-limit 仅与 --page-all 一起使用"},
		{Kind: shortcut.ConstraintCustom, Flags: []string{"start"}, Description: "显式传入 --start 时不能为空白"},
		{Kind: shortcut.ConstraintCustom, Flags: []string{"start", "end"}, Description: "--end 必须晚于 --start"},
		{Kind: shortcut.ConstraintCustom, Flags: []string{"start", "end"}, Description: "查询时间边界仅支持整秒，拒绝非零小数秒"},
		{Kind: shortcut.ConstraintCustom, Flags: []string{"limit"}, Description: activeConversationsLimitRule},
		{Kind: shortcut.ConstraintCustom, Flags: []string{"page-limit"}, Description: "--page-limit 必须在 1-500 之间"},
		{Kind: shortcut.ConstraintCustom, Flags: []string{"page-delay"}, Description: "--page-delay 必须在 0-60000 之间"},
		{Kind: shortcut.ConstraintCustom, Flags: []string{"cursor", "start", "end"}, Description: "使用非首页 --cursor 时必须显式复用原查询的 --start 和 --end"},
		{Kind: shortcut.ConstraintCustom, Flags: []string{"total-timeout"}, Description: "--total-timeout 必须在 1-3600 之间"},
	},
	Tips: []string{
		`dws chat +recent-conversations`,
		`dws chat +recent-conversations --start "2026-09-07 00:00:00" --end "2026-09-08 00:00:00"`,
		"dws chat +recent-conversations --days 3 --page-all --page-limit 5",
		"后续页失败时从 error.details.partialResult 取已验证会话及 nextCursor，保留原退出码。正常截断用 meta.pagination.next_token；续查复用 profile、start/end/limit。",
		"会话 name 始终返回；下层未提供名称时 name 为空字符串、nameKnown=false。",
		"--cursor 续查不自动合并此前结果，也不能跨次校验查询绑定或检测游标循环；本命令不保存磁盘进度，进程强制终止后需重新查询。",
	},
	Validate: validateActiveConversations,
	Execute:  executeActiveConversations,
}

type activeConversationRange struct {
	start time.Time
	end   time.Time
}

type activeConversationRangeContextKey struct{}

type activeConversationState struct {
	conversationID   string
	name             string
	conversationType string
	latest           time.Time
}

func validateActiveConversations(rt *shortcut.RuntimeContext) error {
	queryRange, err := activeConversationTimeRange(rt)
	if err != nil {
		return err
	}
	if limit := rt.Int("limit"); limit < 1 || (rt.Bool("page-all") && limit > activeConversationsMaxPageSize) {
		return apperrors.NewValidation(activeConversationsLimitRule)
	}
	if pageLimit := rt.Int("page-limit"); pageLimit < 1 || pageLimit > activeConversationsMaxPages {
		return apperrors.NewValidation("--page-limit 必须在 1-500 之间")
	}
	if !rt.Bool("page-all") && rt.Changed("page-limit") {
		return apperrors.NewValidation("--page-limit 仅与 --page-all 一起使用")
	}
	if delay := rt.Int("page-delay"); delay < 0 || delay > activeConversationsMaxDelay {
		return apperrors.NewValidation("--page-delay 必须在 0-60000 之间")
	}
	if timeout := rt.Int("total-timeout"); timeout < 1 || timeout > activeConversationsMaxTimeout {
		return apperrors.NewValidation("--total-timeout 必须在 1-3600 之间")
	}
	if rt.Int("timeout") <= 0 {
		return apperrors.NewValidation("--timeout 必须为正整数秒")
	}
	if cursor := strings.TrimSpace(rt.Str("cursor")); cursor != "" && cursor != "0" && (!rt.Changed("end") || strings.TrimSpace(rt.Str("end")) == "") {
		return apperrors.NewValidation("使用非首页 --cursor 时必须显式传入上次结果中的同一 --end")
	}
	if cursor := strings.TrimSpace(rt.Str("cursor")); cursor != "" && cursor != "0" && !rt.Changed("start") {
		return apperrors.NewValidation("使用非首页 --cursor 时必须显式传入上次结果中的同一 --start")
	}
	// Keep both validated boundaries unchanged through execution and all pages.
	// Each validation replaces it, including when a Cobra command is reused.
	ctx := rt.Command().Context()
	if ctx == nil {
		ctx = context.Background()
	}
	rt.Command().SetContext(context.WithValue(ctx, activeConversationRangeContextKey{}, queryRange))
	return nil
}

func activeConversationTimeout(rt *shortcut.RuntimeContext) time.Duration {
	return time.Duration(min(rt.Int("timeout"), rt.Int("total-timeout"))) * time.Second
}

func executeActiveConversations(rt *shortcut.RuntimeContext) error {
	queryRange, err := activeConversationExecutionRange(rt)
	if err != nil {
		return err
	}
	if rt.Int("page-limit") < 1 {
		return activeConversationResponseError("invalid_pagination", "无效的分页上限")
	}
	initial := strings.TrimSpace(rt.Str("cursor"))
	if initial == "" {
		initial = "0"
	}
	pageSize := activeConversationsMaxPageSize
	opts := paging.Options{
		InitialCursor:  initial,
		PageLimit:      rt.Int("page-limit"),
		InterPageDelay: time.Duration(rt.Int("page-delay")) * time.Millisecond,
	}
	switch {
	case rt.Bool("page-all"):
		pageSize = rt.Int("limit")
	case rt.Changed("limit"):
		// Count distinct conversations across full-size message pages.
		opts.MaxItems = rt.Int("limit")
		opts.PageLimit = activeConversationsTargetPages
	default:
		opts.SinglePage = true
	}
	parent := rt.Command().Context()
	if parent == nil {
		parent = context.Background()
	}
	ctx, cancel := context.WithTimeout(parent, activeConversationTimeout(rt))
	defer cancel()
	states := make(map[string]*activeConversationState)
	seen := map[string]bool{"0": true, initial: true}
	var lastPageCursor, lastNextCursor string
	result := paging.FetchAll(ctx, func(ctx context.Context, cursor string) (paging.Page, error) {
		data, err := rt.CallMCPReadDataContext(ctx, "chat", "search_messages_by_time_range", map[string]any{
			"startTime": queryRange.start.In(activeConversationsLocation).Format(time.DateTime),
			"endTime":   queryRange.end.In(activeConversationsLocation).Format(time.DateTime),
			"limit":     pageSize, "cursor": cursor,
		})
		if err != nil {
			return paging.Page{}, err
		}
		if err := ctx.Err(); err != nil {
			return paging.Page{}, err
		}
		groups, more, next, err := parseActiveConversationPage(data)
		if err != nil {
			return paging.Page{}, err
		}
		if more && seen[next] {
			return paging.Page{}, activeConversationResponseError("invalid_pagination", "下层返回的 nextCursor 未前进或重复")
		}
		before := len(states)
		if err := mergeActiveConversationPage(states, groups, queryRange); err != nil {
			return paging.Page{}, err
		}
		page := paging.Page{RawCount: len(groups), Collected: len(states) - before, Exhausted: !more}
		if more {
			seen[next] = true
			page.NextCursor = next
		}
		lastPageCursor, lastNextCursor = cursor, page.NextCursor
		return page, nil
	}, opts)
	failure := helpers.PagingError(result, activeConversationsOperation)
	if result.Pages == 0 {
		return failure
	}
	failedCursor := result.LastCursor
	if result.StopReason == paging.StopEmptyPages {
		// FetchAll drops the cursor here, but the empty page was fully consumed
		// and its continuation was checked for progress. Keep both boundaries.
		failedCursor = lastPageCursor
		result.LastCursor, result.HasMore = lastNextCursor, true
	}
	if result.TruncatedWithinPage {
		result.Warnings = append(result.Warnings, "本页仍有未展示的会话，无法安全续页。如需全量，请从首页使用 --page-all 重新查询。")
	}
	rows, unknownTypes := projectActiveConversations(states, result.Items)
	payload := map[string]any{
		"start":          queryRange.start.In(activeConversationsLocation).Format(time.RFC3339),
		"end":            queryRange.end.In(activeConversationsLocation).Format(time.RFC3339),
		"rangeSemantics": activeConversationsRangeSemantic,
		"count":          len(rows), "pagesFetched": result.Pages, "pageSize": pageSize,
		"unknownTypeCount": unknownTypes, "conversations": rows,
		"hasMore": result.HasMore || result.TruncatedWithinPage, "nextCursor": result.LastCursor,
	}
	helpers.AddPagingOutcome(payload, result)
	// A resumed batch can exhaust the endpoint without covering earlier pages.
	payload["complete"] = initial == "0" && result.Complete
	if failure != nil {
		info := activeConversationPageErrorInfo(failure, result.FailurePage(), failedCursor)
		if err := info.Validate(); err != nil {
			return err
		}
		payload["failure"] = info
		return shortcut.PagedReadFailure(rt, failure, payload)
	}
	return rt.OutputWithMeta(payload, helpers.PagingMeta(result))
}

// Stage only the current page's affected conversations. Nothing from a failed
// page may change the verified aggregate, including updates to existing IDs.
func mergeActiveConversationPage(states map[string]*activeConversationState, groups []map[string]any, queryRange activeConversationRange) error {
	staged := make(map[string]*activeConversationState, len(groups))
	for index, group := range groups {
		id := activeConversationString(group, "openConversationId")
		if _, stagedAlready := staged[id]; !stagedAlready {
			if current, exists := states[id]; exists {
				copyState := *current
				staged[id] = &copyState
			}
		}
		if err := mergeActiveConversationGroup(staged, group, index, queryRange); err != nil {
			return err
		}
	}
	for id, state := range staged {
		states[id] = state
	}
	return nil
}

func activeConversationTimeRange(rt *shortcut.RuntimeContext) (activeConversationRange, error) {
	// Only omission enables the rolling default; explicit blank input is still
	// invalid, including when Execute is called without Validate.
	if rt.Changed("start") && strings.TrimSpace(rt.Str("start")) == "" {
		return activeConversationRange{}, apperrors.NewValidation("--start 不能为空白")
	}
	window, err := resolveActiveConversationTimeRange(rt.Str("start"), rt.Str("end"), time.Now())
	if err == nil && rt.Changed("days") {
		days := rt.Int("days")
		if rt.Changed("start") || days < 1 || days > shortcut.MaxLookbackDays {
			return activeConversationRange{}, apperrors.NewValidation("--days 必须在 1-3650 之间，不能与 --start 同用")
		}
		window.start, _ = shortcut.LookbackWindow(window.end.In(activeConversationsLocation), days)
	}
	return window, err
}

func activeConversationExecutionRange(rt *shortcut.RuntimeContext) (activeConversationRange, error) {
	if ctx := rt.Command().Context(); ctx != nil {
		if queryRange, ok := ctx.Value(activeConversationRangeContextKey{}).(activeConversationRange); ok {
			return queryRange, nil
		}
	}
	// Standalone Execute callers still receive the same strict validation.
	return activeConversationTimeRange(rt)
}

func resolveActiveConversationTimeRange(startRaw, endRaw string, now time.Time) (activeConversationRange, error) {
	startRaw = strings.TrimSpace(startRaw)
	var start time.Time
	var err error
	if startRaw != "" {
		start, err = parseActiveConversationBoundary(startRaw, "--start")
		if err != nil {
			return activeConversationRange{}, err
		}
	}
	end := now.Truncate(time.Second)
	if endRaw = strings.TrimSpace(endRaw); endRaw != "" {
		end, err = parseActiveConversationBoundary(endRaw, "--end")
		if err != nil {
			return activeConversationRange{}, err
		}
	}
	if startRaw == "" {
		start = end.Add(-24 * time.Hour)
	}
	if !end.After(start) {
		return activeConversationRange{}, apperrors.NewValidation("--end 必须晚于 --start")
	}
	return activeConversationRange{start: start, end: end}, nil
}

func parseActiveConversationBoundary(value, flag string) (time.Time, error) {
	parsed, err := cmdutil.ParseFlexibleTime(strings.TrimPrefix(flag, "--"), value)
	if err != nil {
		return time.Time{}, apperrors.NewValidation(flag + " 必须是 RFC3339、YYYY-MM-DD、空格或 T 分隔的日期时间（秒可省略）或 Unix 秒/毫秒时间戳；无时区时请检查 DWS_TIMEZONE")
	}
	if parsed.Nanosecond() != 0 || activeConversationsNonzeroFraction.MatchString(value) {
		return time.Time{}, apperrors.NewValidation(flag + " 仅支持整秒，不能包含非零小数秒")
	}
	// A missing local midnight can normalize to the previous date. Keep the
	// original calendar fields in UTC until the exclusive end is computed.
	raw := strings.Trim(strings.TrimSpace(value), "\"'")
	for _, layout := range []string{time.DateOnly, "2006/01/02", "20060102"} {
		if day, err := time.Parse(layout, raw); err == nil {
			if flag == "--end" {
				day = day.AddDate(0, 0, 1)
			}
			return activeConversationDayStart(day, parsed.Location()), nil
		}
	}
	return parsed, nil
}

// activeConversationDayStart takes a calendar date encoded at midnight UTC.
// Start before any possible IANA midnight and visit offset intervals in time
// order so a repeated midnight resolves to its first occurrence.
func activeConversationDayStart(day time.Time, loc *time.Location) time.Time {
	cursor := day.Add(-24 * time.Hour).In(loc)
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

// Unzoned message timestamps use the service zone, independent of DWS_TIMEZONE.
func parseActiveConversationTime(value string) (time.Time, error) {
	value = strings.TrimSpace(value)
	if parsed, err := time.Parse(time.RFC3339, value); err == nil {
		return parsed, nil
	}
	for _, layout := range []string{"2006-01-02 15:04:05", "2006-01-02"} {
		if parsed, err := time.ParseInLocation(layout, value, activeConversationsLocation); err == nil {
			return parsed, nil
		}
	}
	return time.Time{}, fmt.Errorf("unsupported time %q", value)
}

func parseActiveConversationPage(data map[string]any) ([]map[string]any, bool, string, error) {
	result, ok := data["result"].(map[string]any)
	if !ok {
		return nil, false, "", activeConversationResponseError("missing_result", "响应缺少 result 对象")
	}
	hasMore, ok := result["hasMore"].(bool)
	if !ok {
		return nil, false, "", activeConversationResponseError("missing_pagination", "响应缺少布尔型 result.hasMore，无法证明结果完整")
	}
	rawGroups := result["conversationMessagesList"]
	if rawGroups == nil && !hasMore {
		return []map[string]any{}, false, "", nil
	}
	groups, ok := rawGroups.([]any)
	if !ok {
		return nil, false, "", activeConversationResponseError("malformed_collection", "响应 result.conversationMessagesList 必须是数组")
	}
	items := make([]map[string]any, 0, len(groups))
	for index, value := range groups {
		group, ok := value.(map[string]any)
		if !ok {
			return nil, false, "", activeConversationResponseError("malformed_item", fmt.Sprintf("响应 result.conversationMessagesList[%d] 必须是对象", index))
		}
		items = append(items, group)
	}
	nextCursor := ""
	if value, exists := result["nextCursor"]; exists && value != nil {
		switch typed := value.(type) {
		case string:
			nextCursor = strings.TrimSpace(typed)
		case json.Number:
			if _, err := typed.Int64(); err != nil {
				return nil, false, "", activeConversationResponseError("invalid_pagination", "响应 result.nextCursor 必须是字符串或整数")
			}
			nextCursor = typed.String()
		case float64:
			if math.IsNaN(typed) || math.IsInf(typed, 0) || math.Trunc(typed) != typed || math.Abs(typed) >= 1<<53 {
				return nil, false, "", activeConversationResponseError("invalid_pagination", "响应 result.nextCursor 必须是字符串或精确整数")
			}
			nextCursor = strconv.FormatFloat(typed, 'f', 0, 64)
		default:
			return nil, false, "", activeConversationResponseError("invalid_pagination", "响应 result.nextCursor 必须是字符串或整数")
		}
		if nextCursor == "<nil>" || strings.EqualFold(nextCursor, "null") {
			nextCursor = ""
		}
	}
	if hasMore && nextCursor == "" {
		return nil, false, "", activeConversationResponseError("missing_next_cursor", "响应 result.hasMore=true，但缺少 result.nextCursor")
	}
	return items, hasMore, nextCursor, nil
}

func mergeActiveConversationGroup(states map[string]*activeConversationState, group map[string]any, index int, queryRange activeConversationRange) error {
	conversationID := activeConversationString(group, "openConversationId")
	if conversationID == "" {
		return activeConversationResponseError("missing_conversation_id", fmt.Sprintf("响应会话项 %d 缺少 openConversationId", index))
	}
	conversationType, err := activeConversationType(group)
	if err != nil {
		return activeConversationResponseError("malformed_conversation_type", fmt.Sprintf("会话 %s 的 singleChat 必须是布尔值", conversationID))
	}
	messages, err := activeConversationMessages(group)
	if err != nil {
		return activeConversationResponseError("malformed_messages", fmt.Sprintf("会话 %s 的 messages 必须是非空对象数组", conversationID))
	}
	latest := time.Time{}
	matched := false
	for messageIndex, message := range messages {
		messageTime, ok := parseActiveConversationTimestamp(chatmsg.CreateTime(message))
		if !ok {
			return activeConversationResponseError("invalid_message_time", fmt.Sprintf("会话 %s 的 messages[%d] 缺少可解析的消息时间", conversationID, messageIndex))
		}
		if messageTime.Before(queryRange.start) || !messageTime.Before(queryRange.end) {
			continue
		}
		if !matched || messageTime.After(latest) {
			latest = messageTime
		}
		matched = true
	}
	// An out-of-window group must neither create a conversation nor update an
	// existing conversation's timestamp or metadata. Its page still advances.
	if !matched {
		return nil
	}
	name := activeConversationString(group, "title", "conversationTitle", "conversationName", "name")
	state, exists := states[conversationID]
	if !exists {
		states[conversationID] = &activeConversationState{
			conversationID:   conversationID,
			name:             name,
			conversationType: conversationType,
			latest:           latest,
		}
		return nil
	}
	if state.conversationType == "unknown" && conversationType != "unknown" {
		state.conversationType = conversationType
	} else if conversationType != "unknown" && state.conversationType != conversationType {
		return activeConversationResponseError("conflicting_conversation_type", fmt.Sprintf("会话 %s 跨页返回了冲突的单聊/群聊类型", conversationID))
	}
	if latest.After(state.latest) {
		state.latest = latest
		if name != "" {
			state.name = name
		}
	} else if state.name == "" && name != "" {
		state.name = name
	}
	return nil
}

func activeConversationMessages(group map[string]any) ([]map[string]any, error) {
	raw, present := group["messages"]
	if !present {
		return nil, fmt.Errorf("missing messages")
	}
	values, ok := raw.([]any)
	if !ok || len(values) == 0 {
		return nil, fmt.Errorf("messages must be a non-empty array")
	}
	messages := make([]map[string]any, 0, len(values))
	for _, value := range values {
		message, ok := value.(map[string]any)
		if !ok || len(message) == 0 {
			return nil, fmt.Errorf("message must be a non-empty object")
		}
		messages = append(messages, message)
	}
	return messages, nil
}

func activeConversationType(group map[string]any) (string, error) {
	value, present := group["singleChat"]
	if !present || value == nil {
		return "unknown", nil
	}
	singleChat, ok := value.(bool)
	if !ok {
		return "", fmt.Errorf("singleChat must be boolean")
	}
	if singleChat {
		return "direct", nil
	}
	return "group", nil
}

func activeConversationString(value map[string]any, keys ...string) string {
	for _, key := range keys {
		text, ok := value[key].(string)
		if ok && strings.TrimSpace(text) != "" {
			return strings.TrimSpace(text)
		}
	}
	return ""
}

func parseActiveConversationTimestamp(value any) (time.Time, bool) {
	switch typed := value.(type) {
	case string:
		trimmed := strings.TrimSpace(typed)
		if parsed, err := parseActiveConversationTime(trimmed); err == nil {
			return parsed, true
		}
		numeric, err := strconv.ParseInt(trimmed, 10, 64)
		if err != nil {
			return time.Time{}, false
		}
		return activeConversationUnixTime(numeric)
	case json.Number:
		numeric, err := typed.Int64()
		if err != nil {
			return time.Time{}, false
		}
		return activeConversationUnixTime(numeric)
	case int:
		return activeConversationUnixTime(int64(typed))
	case int32:
		return activeConversationUnixTime(int64(typed))
	case int64:
		return activeConversationUnixTime(typed)
	case float32:
		return activeConversationFloatTime(float64(typed))
	case float64:
		return activeConversationFloatTime(typed)
	default:
		return time.Time{}, false
	}
}

func activeConversationFloatTime(value float64) (time.Time, bool) {
	if math.IsNaN(value) || math.IsInf(value, 0) || value <= 0 || math.Trunc(value) != value || value > math.MaxInt64 {
		return time.Time{}, false
	}
	return activeConversationUnixTime(int64(value))
}

func activeConversationUnixTime(value int64) (time.Time, bool) {
	if value <= 0 {
		return time.Time{}, false
	}
	if value < 1_000_000_000_000 {
		return time.Unix(value, 0), true
	}
	return time.UnixMilli(value), true
}

func projectActiveConversations(states map[string]*activeConversationState, count int) ([]map[string]any, int) {
	values := make([]*activeConversationState, 0, len(states))
	for _, state := range states {
		values = append(values, state)
	}
	sort.Slice(values, func(i, j int) bool {
		if values[i].latest.Equal(values[j].latest) {
			return values[i].conversationID < values[j].conversationID
		}
		return values[i].latest.After(values[j].latest)
	})
	// Rank the entire last page before trimming and counting unknown types.
	values = values[:count]
	rows := make([]map[string]any, 0, len(values))
	unknownTypes := 0
	for _, state := range values {
		row := map[string]any{
			"conversationId":    state.conversationID,
			"name":              state.name,
			"nameKnown":         state.name != "",
			"type":              state.conversationType,
			"latestMessageTime": state.latest.In(activeConversationsLocation).Format(time.RFC3339Nano),
		}
		if state.conversationType == "unknown" {
			unknownTypes++
		}
		rows = append(rows, row)
	}
	return rows, unknownTypes
}

func activeConversationResponseError(reason, message string) error {
	return apperrors.NewAPI(message,
		apperrors.WithOperation(activeConversationsOperation),
		apperrors.WithReason(reason),
		apperrors.WithOrigin("mcp"),
		apperrors.WithFailureStage("response_validation"),
		apperrors.WithExecutionStarted(true),
		apperrors.WithRetryable(false),
	)
}

func init() {
	shortcut.Register(ActiveConversations, legacyActiveConversations())
}

// A distinct hidden leaf supplies the approved command_move after-state.
// Share all executable flags, constraints, safety and query hooks. The hidden
// compatibility leaf does not publish a second Agent contract/identity.
func legacyActiveConversations() shortcut.Shortcut {
	legacy := ActiveConversations
	legacy.Command = "+active-conversations"
	legacy.Hidden = true
	legacy.Contract = corecmd.ContractDecl{}
	return legacy
}
