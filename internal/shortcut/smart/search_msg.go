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

package smart

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd/contract"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/helpers"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/shortcut"
	chatshortcut "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/shortcut/chat"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/shortcut/chatmsg"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/shortcut/targetresolver"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/pkg/paging"
)

// SearchMsg is the semantic message-search entry point. It exposes the native
// IM search dimensions, can exhaust cursor pagination, and enriches sparse
// search hits through list_messages_by_ids in chunks of 50. A later-page or
// enrichment failure never turns a partial result into a false success: the
// output carries an explicit failure ledger and complete=false.
const (
	searchMsgIntent = "当资源范围仅为 IM、答案需要可枚举的消息记录，并以发送者、会话、关键词、@对象、消息类型、机器人来源、reaction 或精确时间范围作为结构化谓词时使用。" +
		"自然名称由命令解析为唯一稳定身份；显式会话范围会校验并在客户端复核，防止下层忽略过滤条件。" +
		"要求完整集合时使用 --page-all；结果中的 complete、hasMore、nextCursor 和 failures 决定能否作完整或零命中结论" + chatmsg.ReactionIDSummary
	searchMsgPageLimitDescription = "--page-all 或显式会话范围本地扫描的最大页数（1-40）"
	searchMsgReactionConstraint   = "--has-reactions 必须与 --page-all 一起使用，且不能与 --no-enrich 组合"
)

var SearchMsg = shortcut.Shortcut{
	// Preserve the legacy success bytes during the mandatory first rollout
	// step. The Result and cursor metadata are still shadow-validated so a
	// later release can activate the unified envelope without another contract
	// redesign.
	OutputRollout: output.RolloutDualValidate,
	Service:       "chat",
	Command:       "+search-msg",
	Aliases:       []string{"+messages-search"},
	Product:       "im",
	Description:   "按稳定 ID、内容、时间等条件搜索消息，可校验会话范围、全量翻页并批量富化" + messageMarkdownSummary + messageEmotionSummary + chatmsg.MessageMetadataSummary,
	Intent:        searchMsgIntent,
	Risk:          shortcut.RiskRead,
	Safety: contract.SafetySpec{
		Effect: "read", Risk: "low",
		Confirmation: "not_required", Idempotency: "idempotent",
	},
	Contract: corecmd.ContractDecl{
		Identity: contract.ToolIdentitySpec{
			ProductID:      "chat",
			Name:           "shortcut_search_msg",
			CanonicalPath:  "chat.shortcut_search_msg",
			CLIPath:        "chat +search-msg",
			PrimaryCLIPath: "chat +search-msg",
			Aliases:        []string{"chat +messages-search"},
		},
		Description: "按稳定 ID、内容、时间等条件搜索消息，可校验会话范围、全量翻页并批量富化" + messageMarkdownSummary + messageEmotionSummary + chatmsg.MessageMetadataSummary,
		Interface: &contract.InterfaceSpec{
			Mode:         "composite",
			Availability: "available",
			Reason:       "Reviewed message-query adapter: it combines structured predicates, cursor pagination, batched detail enrichment, stable identity checks, completeness accounting, and optional safe resource downloads.",
		},
		Selection: contract.SelectionSpec{
			AgentSummary: "按稳定 ID、内容、时间等条件搜索消息，可校验会话范围、全量翻页并批量富化" + messageMarkdownSummary + messageEmotionSummary + chatmsg.MessageMetadataSummary,
			UseWhen:      []string{searchMsgIntent},
			AvoidWhen: []string{
				"跨文档、邮件和消息按主题发现内容时使用 aisearch enterprise；查询当前用户参与的发送、接收、创建或分享行为轨迹时使用 aisearch behavior",
				"只按时间浏览一个已知会话且没有结构化消息谓词时使用 chat +chat-messages；已有精确消息 ID 时使用 chat +messages-mget",
			},
			Examples: []string{
				"dws chat +search-msg --senders <openDingTalkId1>,<openDingTalkId2> --query \"项目更新\" --days 30 --page-all",
				"dws chat +search-msg --group <openConversationId> --has-reactions --page-all",
			},
		},
		Result: chatMessageLedgerResult("消息搜索命中、实际查询范围、完整性账本和安全续页动作"),
		Parameters: []contract.ParamDecl{
			shortcut.LocalSearchTimeParam("start"), shortcut.LocalSearchTimeParam("start-time"),
			shortcut.LocalSearchTimeParam("end"), shortcut.LocalSearchTimeParam("end-time"),
		},
		Pagination: &contract.PaginationSpec{
			Kind:                  contract.PaginationKindCursor,
			CursorParameter:       "cursor",
			MetaPath:              contract.PaginationMetaPath,
			EndpointExhaustedPath: contract.PaginationExhaustedPath,
			NextTokenPath:         contract.PaginationNextTokenPath,
		},
	},
	Flags: append([]shortcut.Flag{
		{Name: "query", Type: shortcut.FlagString, Desc: "搜索关键词"},
		{Name: "keyword", Type: shortcut.FlagString, Desc: "--query 的别名", Hidden: true},
		{Name: "text", Type: shortcut.FlagString, Desc: "--query 的兼容别名", Hidden: true},
		{Name: "text-query", Type: shortcut.FlagString, Desc: "--query 的兼容别名", Hidden: true},
		{Name: "group", Type: shortcut.FlagString, Desc: "单个群名或 openConversationId；自动唯一解析并校验"},
		{Name: "conversation-id", Type: shortcut.FlagString, Desc: "--group 的别名", Hidden: true},
		{Name: "id", Type: shortcut.FlagString, Desc: "--group 的别名", Hidden: true},
		{Name: "groups", Type: shortcut.FlagStringSlice, Desc: "多个群名或 openConversationId；可混合输入并逐项唯一解析"},
		{Name: "chat-id", Type: shortcut.FlagStringSlice, Desc: "--groups 的 lark-cli 对齐别名；只接受 openConversationId"},
		{Name: "chat-query", Type: shortcut.FlagStringSlice, Desc: "显式按群名唯一解析的兼容入口（可选，可重复或逗号分隔）"},
		{Name: "senders", Type: shortcut.FlagStringSlice, Desc: "多个发送者姓名、userId 或 openDingTalkId；姓名唯一解析，稳定 ID 精确路由，通讯录无法分类时按原值 userId 查询并保留身份未验证状态"},
		{Name: "sender", Type: shortcut.FlagStringSlice, Desc: "单个或多个发送者姓名、userId 或 openDingTalkId；--senders 的兼容别名，保留同样的三态解析与安全降级语义"},
		{Name: "sender-query", Type: shortcut.FlagStringSlice, Desc: "显式按姓名唯一解析的兼容入口（可选，可重复或逗号分隔）"},
		{Name: "at-me", Type: shortcut.FlagBool, Desc: "只搜索 @我 的消息"},
		{Name: "is-at-me", Type: shortcut.FlagBool, Desc: "--at-me 的 lark-cli 对齐别名"},
		{Name: "at-ids", Type: shortcut.FlagStringSlice, Aliases: []string{"at-chatter-ids"}, Desc: "@对象 userId/openDingTalkId 列表"},
		{Name: "message-type", Type: shortcut.FlagString, Desc: "已验证的消息类型筛选：file；其他枚举下游可能忽略，暂不开放"},
		{Name: "only-robot", Type: shortcut.FlagBool, Desc: "只搜索机器人消息"},
		{Name: "has-reactions", Type: shortcut.FlagBool, Desc: "只返回存在 reaction 的消息；由默认详情富化提供 reaction 证据；" + searchMsgReactionConstraint},
		{Name: "conversation-type", Type: shortcut.FlagString, Desc: "下层会话类型过滤值（以当前 IM Schema 为准）"},
		{Name: "chat-type", Type: shortcut.FlagString, Desc: "--conversation-type 的 lark-cli 对齐别名"},
		{Name: "all-time", Type: shortcut.FlagBool, Desc: "不向搜索接口附加默认时间范围；不承诺服务端覆盖全部历史"},
		{Name: "days", Type: shortcut.FlagInt, Desc: "默认时间窗的回溯天数", Default: "7"},
		{Name: "start", Type: shortcut.FlagString, Desc: "开始时间（YYYY-MM-DD、本地日期时间或 RFC3339，无偏移使用本地时区）；仅传日期时查询本地当天，精确时间可单独指定"},
		{Name: "start-time", Type: shortcut.FlagString, Desc: "--start 的 lark-cli 对齐别名，使用相同日期和时区规则"},
		{Name: "end", Type: shortcut.FlagString, Desc: "结束时间（YYYY-MM-DD、本地日期时间或 RFC3339，无偏移使用本地时区）；日期包含本地当天，可单独指定"},
		{Name: "end-time", Type: shortcut.FlagString, Desc: "--end 的 lark-cli 对齐别名，使用相同日期和时区规则"},
		{Name: "order", Type: shortcut.FlagString, Enum: []string{"asc", "desc"}, Desc: "按消息创建时间稳定排列输出 asc/desc（可选，默认 desc）"},
		{Name: "sort", Type: shortcut.FlagString, Enum: []string{"asc", "desc"}, Desc: "--order 的 lark-cli 对齐别名（可选）"},
		{Name: "limit", Type: shortcut.FlagInt, Desc: "每页返回数量（1-100）", Default: "100"},
		{Name: "page-size", Type: shortcut.FlagInt, Desc: "--limit 的 lark-cli 对齐别名（1-100）"},
		{Name: "cursor", Type: shortcut.FlagString, Desc: "分页游标，翻页传上次的 nextCursor", Default: "0"},
		{Name: "page-token", Type: shortcut.FlagString, Desc: "--cursor 的 lark-cli 对齐别名"},
		{Name: "page-all", Type: shortcut.FlagBool, Desc: "自动连续拉取所有游标页。--page-limit 设置 " + searchMsgPageLimitDescription + "。检查 complete、stopReason、warnings，后续页失败保留 partialResult；" + searchMsgReactionConstraint},
		{Name: "page-limit", Type: shortcut.FlagInt, Desc: searchMsgPageLimitDescription, Default: "20"},
		{Name: "no-enrich", Type: shortcut.FlagBool, Desc: "不再按消息 ID 批量查询完整详情；" + searchMsgReactionConstraint},
		{Name: "with-threads", Type: shortcut.FlagBool, Desc: "有界补查Thread回复，每Thread10条/总计500条；不可与no-enrich并用"},
		{Name: "no-reactions", Type: shortcut.FlagBool, Desc: "不输出命中消息的 reaction（默认输出）"},
	}, chatshortcut.MessageResourceDownloadFlags()...),
	Constraints: append([]shortcut.Constraint{
		{
			Kind:        shortcut.ConstraintAtLeastOne,
			Flags:       []string{"query", "keyword", "text", "text-query", "group", "conversation-id", "id", "groups", "chat-id", "chat-query", "senders", "sender", "sender-query", "at-me", "is-at-me", "at-ids", "message-type", "only-robot", "has-reactions", "conversation-type", "chat-type", "start", "start-time", "end", "end-time", "all-time"},
			Description: "至少指定一个内容、身份、会话或消息类型过滤条件",
		},
		{Kind: shortcut.ConstraintMutuallyExclusive, Flags: []string{"start", "start-time"}},
		{Kind: shortcut.ConstraintMutuallyExclusive, Flags: []string{"end", "end-time"}},
		{Kind: shortcut.ConstraintMutuallyExclusive, Flags: []string{"order", "sort"}},
		{Kind: shortcut.ConstraintMutuallyExclusive, Flags: []string{"groups", "chat-id"}},
		{Kind: shortcut.ConstraintMutuallyExclusive, Flags: []string{"senders", "sender"}},
		{Kind: shortcut.ConstraintMutuallyExclusive, Flags: []string{"at-me", "is-at-me"}},
		{Kind: shortcut.ConstraintMutuallyExclusive, Flags: []string{"conversation-type", "chat-type"}},
		{Kind: shortcut.ConstraintMutuallyExclusive, Flags: []string{"query", "keyword", "text", "text-query"}},
		{Kind: shortcut.ConstraintMutuallyExclusive, Flags: []string{"limit", "page-size"}},
		{Kind: shortcut.ConstraintMutuallyExclusive, Flags: []string{"cursor", "page-token"}},
		{Kind: shortcut.ConstraintMutuallyExclusive, Flags: []string{"with-threads", "no-enrich"}},
		{Kind: shortcut.ConstraintCustom, Flags: []string{"page-all", "page-limit"}, Description: searchMsgPageLimitDescription},
		{Kind: shortcut.ConstraintCustom, Flags: []string{"has-reactions", "page-all", "no-enrich"}, Description: searchMsgReactionConstraint},
	}, chatshortcut.MessageResourceDownloadConstraints()...),
	Tips: []string{
		`dws chat +search-msg --group "项目群" --sender "测试用户甲" --page-all`,
		`dws chat +search-msg --group <openConversationId> --query "changefree"`,
		`dws chat +search-msg --senders <openDingTalkId> --at-me --days 3 --page-all`,
		`dws chat +search-msg --group <openConversationId> --has-reactions --page-all`,
	},
	Validate: validateSearchMsgWithResources,
	Execute: func(rt *shortcut.RuntimeContext) error {
		params, resolvedFilters, err := searchMsgParams(rt)
		if err != nil {
			return err
		}
		requestedConversationIDs, _ := params["openConversationIds"].([]string)
		scopedSearch := len(requestedConversationIDs) > 0
		if scopedSearch {
			if err := validateSearchConversationScope(rt, requestedConversationIDs); err != nil {
				return err
			}
			if scopedConversationReactionStreamEligible(rt, params) {
				return executeScopedConversationReactionSearch(rt, params, resolvedFilters, requestedConversationIDs)
			}
			// The downstream search currently drops invalid CID filters and does
			// not return group-scoped hits reliably. Scan the same filtered global
			// stream and apply the already-validated CID set locally instead.
			delete(params, "openConversationIds")
		}

		messages := make([]map[string]any, 0)
		seen := map[string]bool{}
		failures := make([]map[string]any, 0)
		warnings := make([]map[string]any, 0)
		paginationKnown := true
		result := paging.FetchAll(rt.Command().Context(), func(ctx context.Context, cursor string) (paging.Page, error) {
			args := maps.Clone(params)
			args["cursor"] = cursor
			data, err := rt.CallMCPReadDataContext(ctx, "im", "search_messages", args)
			if err != nil {
				return paging.Page{}, err
			}
			rows, err := verifiedSearchItems(data)
			if err != nil {
				return paging.Page{}, err
			}
			page := paging.Page{RawCount: len(rows)}
			if scopedSearch {
				var unverified []string
				rows, unverified = chatmsg.FilterConversationScope(rows, requestedConversationIDs)
				if len(unverified) > 0 {
					return paging.Page{}, searchScopeUnverifiedError(requestedConversationIDs, unverified)
				}
			}
			for _, message := range rows {
				id := strings.TrimSpace(fmt.Sprint(searchMsgMessageID(message)))
				if id != "" && id != "<nil>" && seen[id] {
					continue
				}
				seen[id] = true
				messages = append(messages, message)
				page.Collected++
			}
			evidence := chatmsg.Pagination(data)
			more, known := evidence["hasMore"].(bool)
			paginationKnown = known
			if !known {
				page.StopReason = paging.StopMissingPagination
			} else if !more {
				page.Exhausted = true
			} else if next, valid := searchMsgContinuationCursor(evidence["nextCursor"]); valid {
				page.NextCursor = next
			} else {
				page.StopReason = paging.StopMissingCursor
			}
			return page, nil
		}, paging.Options{InitialCursor: rt.StrFirst("page-token", "cursor"), SinglePage: !rt.Bool("page-all") && !scopedSearch, PageLimit: rt.Int("page-limit")})
		terminalCause := helpers.PagingError(result, "im/search_messages")
		if result.Pages == 0 {
			return terminalCause
		}
		pagesFetched, complete, hasMore, nextCursor := result.Pages, result.Complete, result.HasMore, result.LastCursor
		truncatedByPageLimit := result.StopReason == paging.StopPageLimit
		stopReason := string(result.StopReason)
		switch result.StopReason {
		case paging.StopComplete:
			stopReason = "source_complete"
		case paging.StopFetchError, paging.StopCanceled:
			stopReason = "read_failure"
			failures = append(failures, map[string]any{"stage": "search-page", "cursor": nextCursor, "error": terminalCause.Error()})
		case paging.StopMissingPagination, paging.StopMissingCursor, paging.StopCursorCycle, paging.StopEmptyPages:
			stopReason = "pagination_error"
			terminalCause = apperrors.NewAPI("消息搜索未返回可靠的 hasMore 或可前进的 nextCursor")
			failures = append(failures, map[string]any{"stage": "search-pagination", "error": terminalCause.Error()})
		}
		for _, warning := range result.Warnings {
			warnings = append(warnings, map[string]any{"kind": stopReason, "message": warning})
		}
		enrichedCount := 0
		if result.StopReason != paging.StopDeadline && !rt.Bool("no-enrich") && len(messages) > 0 {
			var enrichFailures []map[string]any
			var enrichCause error
			messages, enrichedCount, enrichFailures, enrichCause = enrichSearchMessages(rt, messages)
			failures = append(failures, enrichFailures...)
			if terminalCause == nil {
				terminalCause = enrichCause
			}
			if len(enrichFailures) > 0 {
				complete = false
				if stopReason == "source_complete" || stopReason == "single_page" || stopReason == "page_limit" {
					stopReason = "enrichment_failure"
				}
			}
		}
		if scopedSearch {
			validatedMessages, unverifiableMessageIDs := chatmsg.FilterConversationScope(messages, requestedConversationIDs)
			if len(unverifiableMessageIDs) > 0 {
				return searchScopeUnverifiedError(requestedConversationIDs, unverifiableMessageIDs)
			}
			if len(validatedMessages) != len(messages) {
				return searchScopeViolationError(requestedConversationIDs, messages)
			}
			messages = validatedMessages
		}
		if len(resolvedFilters.Senders) > 0 {
			var unverifiableMessageIDs []string
			messages, unverifiableMessageIDs = filterSearchSenderScope(messages, resolvedFilters.Senders)
			if len(unverifiableMessageIDs) > 0 {
				return searchSenderScopeUnverifiedError(resolvedFilters.Senders, unverifiableMessageIDs)
			}
		}
		unverifiedSenderInputs := searchUnverifiedSenderInputs(resolvedFilters.Senders)
		if len(unverifiedSenderInputs) > 0 {
			warnings = append(warnings, map[string]any{
				"kind":    "sender_identity_unverified",
				"inputs":  unverifiedSenderInputs,
				"message": "通讯录未能确认这些混合发送者参数是姓名还是 userId；已按精确 userId 执行，但不能据此作完整否定结论",
			})
			complete = false
			if stopReason == "source_complete" {
				stopReason = "identity_unverified"
			}
		}
		reactionSourceCount := len(messages)
		if rt.Bool("has-reactions") {
			messages = filterSearchMessagesWithReactions(messages)
		}

		var filterErr error
		messages, filterErr = verifySearchResultFilters(rt, params, messages)
		if filterErr != nil {
			return filterErr
		}
		decryptLedger := chatmsg.DecryptChatMessageItems(rt.Command().Context(), rt, messages)
		var detailLedger map[string]any
		var threadViews map[string]map[string]any
		if result.StopReason != paging.StopDeadline && rt.Bool("with-threads") {
			detailLedger, threadViews, _ = chatshortcut.EnrichMessageDetails(rt, messages)
			if fs, ok := detailLedger["failures"].([]map[string]any); ok {
				failures = append(failures, fs...)
			}
			if detailLedger["complete"] != true {
				complete = false
			}
		} else if result.StopReason != paging.StopDeadline && !rt.Bool("no-reactions") {
			_, _, reactionFailures := chatshortcut.EnrichMessageReactions(rt, messages)
			failures = append(failures, reactionFailures...)
			if len(reactionFailures) > 0 {
				complete = false
			}
		}
		order := strings.ToLower(strings.TrimSpace(rt.StrFirst("order", "sort")))
		if order == "" {
			order = "desc"
		}
		sortMessagesByCreateTimeStable(messages, order)
		results := make([]map[string]any, 0, len(messages))
		for _, m := range messages {
			row := searchMsgProjectWithReactions(m, !rt.Bool("no-reactions"))
			if v := threadViews[chatmsg.StableMessageID(m)]; v != nil {
				row["thread"] = v
			}
			results = append(results, row)
		}
		payload := map[string]any{
			"contractVersion":        chatmsg.MessageListContractVersion,
			"count":                  len(results),
			"messages":               results,
			"pagesFetched":           pagesFetched,
			"enrichedCount":          enrichedCount,
			"complete":               complete,
			"hasMore":                hasMore,
			"nextCursor":             "",
			"paginationKnown":        paginationKnown,
			"stopReason":             stopReason,
			"truncatedByPageLimit":   truncatedByPageLimit,
			"truncatedByResultLimit": false,
			"failedCount":            len(failures),
			"failures":               failures,
			"warningCount":           len(warnings),
			"warnings":               warnings,
			"partial":                len(failures) > 0 && len(results) > 0,
			"queryRange":             searchMessageQueryRange(params, order),
			"timeCoverage":           searchMessageTimeCoverage(rt),
			"conclusionGuard":        searchMessageConclusionGuard(rt, complete, len(results)),
		}
		if detailLedger != nil {
			payload["enrichment"] = detailLedger
		}
		chatmsg.ApplyTruncation(payload)
		if len(resolvedFilters.Chats) > 0 || len(resolvedFilters.Senders) > 0 {
			payload["resolvedFilters"] = resolvedFilters
		}
		if len(resolvedFilters.Senders) > 0 {
			payload["senderScope"] = map[string]any{
				"targetsResolved":    len(unverifiedSenderInputs) == 0,
				"filterApplied":      true,
				"filterMode":         "server_and_client",
				"resultsWithinScope": true,
			}
			if len(unverifiedSenderInputs) > 0 {
				payload["senderScope"].(map[string]any)["status"] = "identity_unverified"
				payload["senderScope"].(map[string]any)["unverifiedInputs"] = unverifiedSenderInputs
			}
		}
		if scopedSearch {
			// A missing or cyclic cursor prevents continuation without proving exhaustion.
			payload["scope"] = searchScopePayload(requestedConversationIDs, result.Complete)
		}
		if rt.Bool("has-reactions") {
			payload["reactionFilter"] = map[string]any{
				"predicate":    "present",
				"sourceCount":  reactionSourceCount,
				"matchedCount": len(messages),
				"evidence":     "message_detail_enrichment",
			}
		}
		if hasMore && nextCursor != "" && nextCursor != "<nil>" {
			payload["nextCursor"] = nextCursor
		}
		attachChatMessageContinuation(payload, "chat +search-msg", false)
		attachSearchMsgEnrichmentRetries(payload, failures)
		failureCountBeforeDownloads := len(failures)
		if result.StopReason != paging.StopDeadline && rt.Bool("download-resources") {
			resourceLedger, resourceCause := chatshortcut.DownloadMessageResourcesWithCause(rt, messages, "")
			chatshortcut.AttachMessageResourceDownloads(
				payload,
				resourceLedger,
			)
			if terminalCause == nil {
				terminalCause = resourceCause
			}
		}
		failures, _ = payload["failures"].([]map[string]any)
		if len(failures) > failureCountBeforeDownloads && failureCountBeforeDownloads == 0 {
			stopReason = "resource_download_failure"
			payload["stopReason"] = stopReason
		}
		payload["failedCount"] = len(failures)
		payload["partial"] = len(failures) > 0 && len(results) > 0
		chatmsg.MergeDecryptLedger(payload, decryptLedger)
		if len(failures) > 0 {
			return searchMsgIncompleteError(rt, payload, failures, terminalCause)
		}
		pagination, paginationErr := newSearchResultPagination(result.Complete, nextCursor)
		if paginationErr != nil {
			return apperrors.NewInternal(
				"消息搜索生成了不可发布的分页元数据",
				apperrors.WithOperation("im/search_messages"),
				apperrors.WithReason("invalid_result_pagination"),
				apperrors.WithOrigin("shortcut"),
				apperrors.WithFailureStage("result_projection"),
				apperrors.WithExecutionStarted(pagesFetched > 0),
				apperrors.WithRetryable(false),
				apperrors.WithCause(paginationErr),
			)
		}
		pagination.Pages = pagesFetched
		pagination.Items = len(results)
		return rt.OutputWithMeta(payload, &output.Meta{
			Count: output.NewCount(len(results)), Pagination: pagination,
		})
	},
}

var newSearchResultPagination = output.NewPagination

// scopedConversationReactionStreamEligible selects the exact-conversation
// message stream only when every requested predicate can be evaluated from
// that stream without weakening the established search contract. More complex
// structured predicates stay on search_messages until the conversation list
// interface exposes equally strong typed facts for them.
func scopedConversationReactionStreamEligible(rt *shortcut.RuntimeContext, params map[string]any) bool {
	_, startSet := params["startTime"]
	_, endSet := params["endTime"]
	return rt.Bool("has-reactions") &&
		!rt.Bool("with-threads") && !rt.Bool("all-time") && startSet == endSet &&
		!rt.Changed("cursor") &&
		!rt.Changed("page-token") &&
		rt.StrFirst("query", "keyword", "text", "text-query", "message-type", "conversation-type", "chat-type") == "" &&
		len(rt.StrSlice("senders")) == 0 &&
		len(rt.StrSlice("sender")) == 0 &&
		len(rt.StrSlice("sender-query")) == 0 &&
		len(rt.StrSlice("at-ids")) == 0 &&
		!rt.Bool("at-me") &&
		!rt.Bool("is-at-me") &&
		!rt.Bool("only-robot")
}

// executeScopedConversationReactionSearch uses the narrowest source that owns
// every requested predicate. Each validated conversation is read through its
// native time-boundary stream, then details are enriched and reactions are
// filtered. The source endpoint itself enforces conversation scope, so
// unrelated account history does not consume the global search safety budget.
func executeScopedConversationReactionSearch(
	rt *shortcut.RuntimeContext,
	params map[string]any,
	resolvedFilters searchResolvedFilters,
	conversationIDs []string,
) error {
	startMillis, startOK := numericMillis(params["startTime"])
	endMillis, endOK := numericMillis(params["endTime"])
	if !startOK || !endOK {
		return apperrors.NewInternal("会话消息流缺少有效的搜索时间范围")
	}
	startTime := time.UnixMilli(startMillis)
	endTime := time.UnixMilli(endMillis)
	streamRange := chatMessageTimeRange{
		configured: true,
		start:      &startTime,
		end:        &endTime,
		order:      "desc",
	}
	pageSize := rt.IntFirst("limit", "page-size")
	allMessages := make([]map[string]any, 0)
	messageScopes := map[string]string{}
	seenMessages := map[string]bool{}
	failures := make([]map[string]any, 0)
	continuations := make([]map[string]any, 0)
	pagesFetched := 0
	sourceComplete := true
	hasMore := false
	paginationKnown := true
	var terminalCause error

	for _, conversationID := range conversationIDs {
		request := chatMessagesRequest{
			tool: "list_conversation_message_v2",
			params: map[string]any{
				"openconversation_id": conversationID,
				"mark_as_read":        false,
				"time":                formatDingTalkMessageBoundary(endTime),
				"forward":             false,
				"limit":               pageSize,
			},
			direction:              "older",
			fallbackConversationID: conversationID,
			timeRange:              streamRange,
			deferDecrypt:           true,
		}
		pagePayload, pageMessages, readErr := collectAllChatMessages(rt, request)
		pageCount, _ := pagePayload["pagesFetched"].(int)
		pagesFetched += pageCount
		if readErr != nil && pageCount == 0 {
			return readErr
		}
		if readErr != nil && terminalCause == nil {
			terminalCause = readErr
		}
		if pagePayload["complete"] != true {
			sourceComplete = false
		}
		if pagePayload["hasMore"] == true {
			hasMore = true
		}
		if known, ok := pagePayload["paginationKnown"].(bool); !ok || !known {
			paginationKnown = false
		}
		failures = appendScopedConversationFailures(failures, pagePayload, conversationID)
		if nextPage, ok := pagePayload["nextPage"].(map[string]any); ok && len(nextPage) > 0 {
			continuations = append(continuations, map[string]any{
				"conversationId": conversationID,
				"nextPage":       nextPage,
			})
		}
		for _, message := range pageMessages {
			messageConversationID := strings.TrimSpace(fmt.Sprint(chatmsg.ConversationID(message)))
			if messageConversationID == "" || messageConversationID == "<nil>" {
				message["openConversationId"] = conversationID
			}
			messageID := strings.TrimSpace(fmt.Sprint(searchMsgMessageID(message)))
			if messageID != "" && messageID != "<nil>" {
				if seenMessages[messageID] {
					continue
				}
				seenMessages[messageID] = true
				messageScopes[messageID] = conversationID
			}
			allMessages = append(allMessages, message)
		}
	}

	enrichedMessages, enrichedCount, enrichFailures, enrichCause := enrichSearchMessages(rt, allMessages)
	failures = append(failures, enrichFailures...)
	if terminalCause == nil {
		terminalCause = enrichCause
	}
	for _, message := range enrichedMessages {
		messageConversationID := strings.TrimSpace(fmt.Sprint(chatmsg.ConversationID(message)))
		if messageConversationID != "" && messageConversationID != "<nil>" {
			continue
		}
		messageID := strings.TrimSpace(fmt.Sprint(searchMsgMessageID(message)))
		if conversationID := messageScopes[messageID]; conversationID != "" {
			message["openConversationId"] = conversationID
		}
	}
	validatedMessages, _ := chatmsg.FilterConversationScope(enrichedMessages, conversationIDs)
	if len(validatedMessages) != len(enrichedMessages) {
		return searchScopeViolationError(conversationIDs, enrichedMessages)
	}
	reactionSourceCount := len(validatedMessages)
	validatedMessages = filterSearchMessagesWithReactions(validatedMessages)
	decryptLedger := chatmsg.DecryptChatMessageItems(rt.Command().Context(), rt, validatedMessages)
	order := strings.ToLower(strings.TrimSpace(rt.StrFirst("order", "sort")))
	if order == "" {
		order = "desc"
	}
	sortMessagesByCreateTimeStable(validatedMessages, order)
	results := make([]map[string]any, 0, len(validatedMessages))
	for _, message := range validatedMessages {
		results = append(results, searchMsgProjectWithReactions(message, !rt.Bool("no-reactions")))
	}
	finalComplete := sourceComplete && len(failures) == 0
	stopReason := "source_complete"
	if len(failures) > 0 {
		stopReason = "read_failure"
	} else if hasMore {
		stopReason = "page_limit"
	}
	scope := searchScopePayload(conversationIDs, sourceComplete)
	scope["filterMode"] = "source"
	payload := map[string]any{
		"contractVersion":        chatmsg.MessageListContractVersion,
		"searchStrategy":         "conversation_stream",
		"count":                  len(results),
		"messages":               results,
		"pagesFetched":           pagesFetched,
		"enrichedCount":          enrichedCount,
		"complete":               finalComplete,
		"hasMore":                hasMore,
		"nextCursor":             "",
		"paginationKnown":        paginationKnown,
		"stopReason":             stopReason,
		"truncated":              hasMore && len(failures) == 0,
		"truncatedByPageLimit":   hasMore && len(failures) == 0,
		"truncatedByResultLimit": false,
		"failedCount":            len(failures),
		"failures":               failures,
		"warningCount":           0,
		"warnings":               []map[string]any{},
		"partial":                len(failures) > 0 && len(results) > 0,
		"nextActions":            []map[string]any{},
		"queryRange":             searchMessageQueryRange(params, order),
		"timeCoverage":           searchMessageTimeCoverage(rt),
		"scope":                  scope,
		"reactionFilter": map[string]any{
			"predicate":    "present",
			"sourceCount":  reactionSourceCount,
			"matchedCount": len(results),
			"evidence":     "conversation_stream_and_message_detail_enrichment",
		},
		"conclusionGuard": searchMessageConclusionGuard(rt, finalComplete, len(results)),
	}
	if len(resolvedFilters.Chats) > 0 {
		payload["resolvedFilters"] = resolvedFilters
	}
	if len(continuations) > 0 {
		payload["continuations"] = continuations
	}
	if rt.Bool("download-resources") {
		resourceLedger, resourceCause := chatshortcut.DownloadMessageResourcesWithCause(rt, validatedMessages, "")
		chatshortcut.AttachMessageResourceDownloads(payload, resourceLedger)
		if terminalCause == nil {
			terminalCause = resourceCause
		}
		failures, _ = payload["failures"].([]map[string]any)
		payload["failedCount"] = len(failures)
		payload["partial"] = len(failures) > 0 && len(results) > 0
	}
	chatmsg.MergeDecryptLedger(payload, decryptLedger)
	if len(failures) > 0 {
		return searchMsgIncompleteError(rt, payload, failures, terminalCause)
	}
	return rt.Output(payload)
}

func appendScopedConversationFailures(
	failures []map[string]any,
	payload map[string]any,
	conversationID string,
) []map[string]any {
	failureCountBefore := len(failures)
	if pageFailures, ok := payload["failures"].([]map[string]any); ok {
		for _, failure := range pageFailures {
			copyFailure := make(map[string]any, len(failure)+1)
			for key, value := range failure {
				copyFailure[key] = value
			}
			copyFailure["conversationId"] = conversationID
			failures = append(failures, copyFailure)
		}
	}
	if payload["complete"] == true || len(failures) > failureCountBefore {
		return failures
	}
	if stopReason, _ := payload["stopReason"].(string); stopReason == "page_limit" || stopReason == "result_limit" {
		return failures
	}
	failure := map[string]any{
		"stage":          "conversation-stream",
		"conversationId": conversationID,
		"stopReason":     payload["stopReason"],
		"error":          "会话消息流未在安全预算内完成",
	}
	return append(failures, failure)
}

// searchMsgContinuationCursor validates the downstream continuation value
// without stringifying arbitrary JSON into an executable cursor.
func searchMsgContinuationCursor(value any) (string, bool) {
	switch typed := value.(type) {
	case string:
		value := strings.TrimSpace(typed)
		return value, value != "" && value != "0"
	case json.Number:
		parsed, err := strconv.ParseInt(typed.String(), 10, 64)
		if err != nil || parsed <= 0 {
			return "", false
		}
		return strconv.FormatInt(parsed, 10), true
	case int:
		if typed <= 0 {
			return "", false
		}
		return strconv.Itoa(typed), true
	case int64:
		if typed <= 0 {
			return "", false
		}
		return strconv.FormatInt(typed, 10), true
	case float64:
		if math.IsNaN(typed) || math.IsInf(typed, 0) || typed <= 0 || math.Trunc(typed) != typed || typed >= float64(math.MaxInt64) {
			return "", false
		}
		return strconv.FormatInt(int64(typed), 10), true
	default:
		return "", false
	}
}

func attachSearchMsgEnrichmentRetries(payload map[string]any, failures []map[string]any) {
	actions, _ := payload["nextActions"].([]map[string]any)
	for _, failure := range failures {
		if failure["stage"] != "message-enrichment" {
			continue
		}
		ids, _ := failure["messageIds"].([]string)
		if len(ids) == 0 {
			ids, _ = failure["missingMessageIds"].([]string)
		}
		if len(ids) == 0 {
			continue
		}
		actions = append(actions, map[string]any{
			"cliPath":   "chat +messages-mget",
			"arguments": map[string]any{"msg-ids": append([]string(nil), ids...)},
			"ready":     true,
			"when":      "只重试未完成的消息详情富化，不重复搜索已取得的命中",
		})
	}
	payload["nextActions"] = actions
}

func searchMsgIncompleteError(rt *shortcut.RuntimeContext, payload map[string]any, failures []map[string]any, cause error) error {
	hasReadFailure := false
	hasPaginationFailure := false
	hasEnrichmentFailure := false
	hasResourceFailure := false
	for _, failure := range failures {
		switch failure["stage"] {
		case "search-page":
			hasReadFailure = true
		case "search-pagination":
			hasPaginationFailure = true
		case "message-enrichment":
			hasEnrichmentFailure = true
		case "resource-download":
			hasResourceFailure = true
		}
	}
	failureStage := "read"
	operation := "im/search_messages"
	origin := "mcp_gateway"
	retryable := strings.TrimSpace(fmt.Sprint(payload["nextCursor"])) != ""
	switch {
	case hasPaginationFailure:
		failureStage = "pagination"
		origin = "shortcut"
		nextCursor, _ := payload["nextCursor"].(string)
		retryable = strings.TrimSpace(nextCursor) != ""
	case hasReadFailure:
		failureStage = "read"
	case hasEnrichmentFailure:
		failureStage = "enrichment"
		operation = "im/list_messages_by_ids"
		retryable = true
	case hasResourceFailure:
		failureStage = "resource_download"
		operation = "chat/message_resource_download"
		origin = "shortcut"
		retryable = true
	}
	pagesFetched, _ := payload["pagesFetched"].(int)
	count, _ := payload["count"].(int)
	incompleteErr := helpers.NewIncompleteResultError(
		fmt.Sprintf("消息搜索未完成：保留 %d 条命中和 %d 个失败项", count, len(failures)),
		cause,
		retryable,
		apperrors.WithOperation(operation),
		apperrors.WithReason("search_messages_incomplete"),
		apperrors.WithOrigin(origin),
		apperrors.WithFailureStage(failureStage),
		apperrors.WithExecutionStarted(pagesFetched > 0),
		apperrors.WithHint("请保留 details.partialResult 中已取得的消息，并按 failures 与 nextActions 只重试失败阶段"),
		apperrors.WithDetails(map[string]any{
			"count":         count,
			"pagesFetched":  pagesFetched,
			"failedCount":   len(failures),
			"stopReason":    payload["stopReason"],
			"partialResult": payload,
		}),
	)
	return rt.OutputIncomplete(payload, helpers.PagedFailureForCommand(rt.Command(), incompleteErr, payload))
}

func searchMessageTimeCoverage(rt *shortcut.RuntimeContext) map[string]any {
	source := "implicit_default"
	if rt.Bool("all-time") {
		return map[string]any{"source": "server_default", "allHistory": false}
	}
	if rt.Changed("start") || rt.Changed("start-time") || rt.Changed("end") || rt.Changed("end-time") {
		source = "explicit_range"
	} else if rt.Changed("days") {
		source = "explicit_days"
	}

	coverage := map[string]any{
		"source":     source,
		"allHistory": false,
	}
	if source != "explicit_range" {
		coverage["days"] = rt.Int("days")
	}
	return coverage
}

func searchMessageConclusionGuard(rt *shortcut.RuntimeContext, complete bool, resultCount int) map[string]any {
	coverage := searchMessageTimeCoverage(rt)
	guard := map[string]any{
		"absenceWithinQueryRangeAllowed": complete,
		"absenceAcrossAllHistoryAllowed": false,
		"allHistoryCountAllowed":         false,
		"requiredActionForAllHistory":    "widen_time_range_or_reuse_complete_message_ledger",
	}
	if coverage["source"] == "implicit_default" && resultCount == 0 {
		guard["requiredAction"] = "widen_time_range_or_reuse_complete_message_ledger"
		guard["hint"] = "当前只证明默认 7 天时间窗内没有命中，不能据此判断全部历史没有。若已有完整会话消息，请解析稳定身份后复用现有消息；否则扩大时间范围。"
	}
	return guard
}

func validateSearchMsgWithResources(rt *shortcut.RuntimeContext) error {
	if err := validateSearchMsg(rt); err != nil {
		return err
	}
	return chatshortcut.ValidateMessageResourceDownload(rt)
}

func searchMsgHasExplicitConversationScope(rt *shortcut.RuntimeContext) bool {
	return rt.StrFirst("group", "conversation-id", "id") != "" ||
		len(uniqueSearchStrings(rt.StrSlice("groups"))) > 0 ||
		len(uniqueSearchStrings(rt.StrSlice("chat-id"))) > 0 ||
		len(uniqueSearchStrings(rt.StrSlice("chat-query"))) > 0
}

func validateSearchMsg(rt *shortcut.RuntimeContext) error {
	if kind := rt.Str("message-type"); kind != "" && kind != "file" {
		return apperrors.NewValidation("--message-type 当前仅支持已验证的file；其他枚举尚无可靠筛选合同")
	}
	hasFilter := rt.Bool("all-time") || rt.Changed("start") || rt.Changed("start-time") || rt.Changed("end") || rt.Changed("end-time") || rt.StrFirst("query", "keyword", "text", "text-query", "message-type", "conversation-type", "chat-type") != "" ||
		searchMsgHasExplicitConversationScope(rt) ||
		len(rt.StrSlice("senders")) > 0 ||
		len(rt.StrSlice("sender")) > 0 ||
		len(rt.StrSlice("sender-query")) > 0 ||
		len(append(rt.StrSlice("at-ids"), rt.StrSlice("at-chatter-ids")...)) > 0 ||
		rt.Bool("at-me") ||
		rt.Bool("is-at-me") ||
		rt.Bool("only-robot") ||
		rt.Bool("has-reactions")
	if !hasFilter {
		return apperrors.NewValidation("至少指定一个过滤条件，例如 --query、--group、--senders、--at-me 或 --message-type")
	}
	if rt.Bool("all-time") && (rt.Changed("days") || rt.Changed("start") || rt.Changed("start-time") || rt.Changed("end") || rt.Changed("end-time")) {
		return apperrors.NewValidation("--all-time 与显式时间范围互斥")
	}
	if days := rt.Int("days"); days < 1 || days > shortcut.MaxLookbackDays {
		return apperrors.NewValidation("--days 必须在 1-3650 之间")
	}
	limit := rt.IntFirst("limit", "page-size")
	if limit < 1 || limit > 100 {
		return apperrors.NewValidation("--limit 必须在 1-100 之间")
	}
	if !rt.Bool("page-all") && !searchMsgHasExplicitConversationScope(rt) && rt.Changed("page-limit") {
		return apperrors.NewValidation("--page-limit 需要 --page-all 或显式会话范围")
	}
	if pageLimit := rt.Int("page-limit"); pageLimit < 1 || pageLimit > 40 {
		return apperrors.NewValidation("--page-limit 必须在 1-40 之间")
	}
	if rt.Bool("has-reactions") && !rt.Bool("page-all") {
		return apperrors.NewValidation("--has-reactions 必须与 --page-all 一起使用，避免把首屏 reaction 命中称为完整结果")
	}
	if rt.Bool("has-reactions") && rt.Bool("no-enrich") {
		return apperrors.NewValidation("--has-reactions 不能与 --no-enrich 组合；reaction 谓词需要消息详情作为证据")
	}
	if err := validateSearchMsgStrictConversationAliases(rt); err != nil {
		return err
	}
	return nil
}

func filterSearchMessagesWithReactions(messages []map[string]any) []map[string]any {
	filtered := make([]map[string]any, 0, len(messages))
	for _, message := range messages {
		if len(chatmsg.Reactions(message)) > 0 {
			filtered = append(filtered, message)
		}
	}
	return filtered
}

// The conventional --group/--groups flags are intentionally dual-form. Only
// the explicit ID aliases remain strict so scripts that select them retain a
// deterministic contract.
func validateSearchMsgStrictConversationAliases(rt *shortcut.RuntimeContext) error {
	values := append([]string{}, rt.StrSlice("chat-id")...)
	if value := rt.StrFirst("conversation-id", "id"); value != "" {
		values = append(values, value)
	}
	for _, value := range uniqueSearchStrings(values) {
		if strings.HasPrefix(strings.ToLower(value), "cid") {
			continue
		}
		return apperrors.NewValidation(
			fmt.Sprintf("显式会话 ID 参数收到非 openConversationId 值 %q；已停止消息搜索", value),
			apperrors.WithReason("target_type_mismatch"),
			apperrors.WithOrigin("client"),
			apperrors.WithFailureStage("request_validation"),
			apperrors.WithExecutionStarted(false),
			apperrors.WithRetryable(false),
			apperrors.WithHint(fmt.Sprintf("--chat-id/--conversation-id/--id 只接受 cid 开头的 openConversationId；群名请使用 --group %q 或 --groups %q。", value, value)),
			apperrors.WithDetails(map[string]any{
				"flags":         []string{"chat-id", "conversation-id", "id"},
				"expectedType":  "openConversationId",
				"providedValue": value,
			}),
		)
	}
	return nil
}

// searchResolvedFilters preserves the natural sender facts applied to the
// lower search. Message sender names are display labels and may differ from
// the directory name, so consumers must join the selected stable identity to
// each projected message's senderId instead of comparing those two names.
type searchResolvedFilters struct {
	Chats   []targetresolver.ChatResolution `json:"chats,omitempty"`
	Senders []targetresolver.UserResolution `json:"senders,omitempty"`
}

func searchMsgParams(rt *shortcut.RuntimeContext) (map[string]any, searchResolvedFilters, error) {
	params := map[string]any{"limit": rt.IntFirst("limit", "page-size")}
	startValue := rt.StrFirst("start", "start-time")
	endValue := rt.StrFirst("end", "end-time")
	if startValue != "" || endValue != "" {
		start, end, exclusiveEnd, err := shortcut.LocalSearchBounds(startValue, endValue)
		if err != nil {
			return nil, searchResolvedFilters{}, err
		}
		hasEnd := endValue != "" || exclusiveEnd
		if !start.IsZero() && !end.IsZero() && !end.After(start) {
			return nil, searchResolvedFilters{}, apperrors.NewValidation("--end 必须晚于 --start")
		}
		if startValue != "" {
			params["startTime"] = start.UnixMilli()
		}
		if hasEnd {
			endMillis := end.UnixMilli()
			if exclusiveEnd {
				endMillis--
			}
			params["endTime"] = endMillis
		}
	}

	resolvedFilters := searchResolvedFilters{}
	if value := rt.StrFirst("query", "keyword", "text", "text-query"); value != "" {
		params["keyword"] = value
	}
	conversationIDs := append([]string{}, rt.StrSlice("chat-id")...)
	if value := rt.StrFirst("conversation-id", "id"); value != "" {
		conversationIDs = append(conversationIDs, value)
	}
	groupTargets := append([]string{}, rt.StrSlice("groups")...)
	if value := rt.Str("group"); value != "" {
		groupTargets = append(groupTargets, value)
	}
	for _, target := range uniqueSearchStrings(groupTargets) {
		if strings.HasPrefix(strings.ToLower(target), "cid") {
			conversationIDs = append(conversationIDs, target)
			continue
		}
		resolved, err := targetresolver.ResolveChatTarget(rt, target, "")
		if err != nil {
			return nil, searchResolvedFilters{}, err
		}
		resolvedFilters.Chats = append(resolvedFilters.Chats, resolved)
		conversationIDs = append(conversationIDs, resolved.Selected.OpenConversationID)
	}
	if queries := rt.StrSlice("chat-query"); len(queries) > 0 {
		for _, query := range queries {
			resolved, err := targetresolver.ResolveChatTarget(rt, "", query)
			if err != nil {
				return nil, searchResolvedFilters{}, err
			}
			resolvedFilters.Chats = append(resolvedFilters.Chats, resolved)
			conversationIDs = append(conversationIDs, resolved.Selected.OpenConversationID)
		}
	}
	if values := uniqueSearchStrings(conversationIDs); len(values) > 0 {
		params["openConversationIds"] = values
	}
	senderTargets := append([]string{}, rt.StrSlice("senders")...)
	senderTargets = append(senderTargets, rt.StrSlice("sender")...)
	for _, target := range uniqueSearchStrings(senderTargets) {
		resolved, err := targetresolver.ResolveSenderTarget(rt, target, targetresolver.IdentityAny)
		if err != nil {
			return nil, searchResolvedFilters{}, err
		}
		resolvedFilters.Senders = append(resolvedFilters.Senders, resolved)
	}
	if queries := rt.StrSlice("sender-query"); len(queries) > 0 {
		resolvedUsers, err := targetresolver.ResolveUsers(rt, queries, targetresolver.IdentityAny)
		if err != nil {
			return nil, searchResolvedFilters{}, err
		}
		resolvedFilters.Senders = append(resolvedFilters.Senders, resolvedUsers...)
	}
	appendResolvedSearchActorIDs(params, resolvedFilters.Senders, "senderUserIds", "senderOpenDingTakIds")
	atUsers := resolveSearchStableActorTargets(rt, append(rt.StrSlice("at-ids"), rt.StrSlice("at-chatter-ids")...))
	appendResolvedSearchActorIDs(params, atUsers, "atUserIds", "atOpenDingTakIds")
	if rt.Bool("at-me") || rt.Bool("is-at-me") {
		params["atMe"] = true
	}
	if value := rt.Str("message-type"); value != "" {
		params["messageType"] = value
	}
	if rt.Changed("only-robot") {
		params["onlyRobotMessages"] = rt.Bool("only-robot")
	}
	if value := rt.StrFirst("conversation-type", "chat-type"); value != "" {
		kind, err := normalizeSearchConversationType(value)
		if err != nil {
			return nil, searchResolvedFilters{}, err
		}
		params["searchConvType"] = kind
	}

	if startValue == "" && endValue == "" && !rt.Bool("all-time") {
		start, end := shortcut.LookbackWindow(time.Now(), rt.Int("days"))
		params["startTime"] = start.UnixMilli()
		params["endTime"] = end.UnixMilli()
	}

	return params, resolvedFilters, nil
}

func resolveSearchStableActorTargets(
	rt *shortcut.RuntimeContext,
	values []string,
) []targetresolver.UserResolution {
	resolvedUsers := make([]targetresolver.UserResolution, 0, len(values))
	for _, value := range uniqueSearchStrings(values) {
		// IdentityAny accepts every non-empty value as exactly one stable ID
		// family, and uniqueSearchStrings has already removed empty values.
		resolved, _ := targetresolver.ResolveStableUserTarget(rt, value, targetresolver.IdentityAny)
		resolvedUsers = append(resolvedUsers, resolved)
	}
	return resolvedUsers
}

// appendResolvedSearchActorIDs prefers openDingTalkId whenever directory
// resolution supplies it because the current message-search backend reliably
// applies the open-ID field but may ignore senderUserIds.
func appendResolvedSearchActorIDs(
	params map[string]any,
	resolutions []targetresolver.UserResolution,
	userKey, openIDKey string,
) {
	var userIDs, openIDs []string
	for _, resolved := range resolutions {
		openID := strings.TrimSpace(resolved.Selected.OpenDingTalkID)
		userID := strings.TrimSpace(resolved.Selected.UserID)
		if openID != "" {
			openIDs = append(openIDs, openID)
		} else if userID != "" {
			userIDs = append(userIDs, userID)
		}
	}
	userIDs = uniqueSearchStrings(userIDs)
	openIDs = uniqueSearchStrings(openIDs)
	if len(userIDs) > 0 {
		params[userKey] = userIDs
	}
	if len(openIDs) > 0 {
		params[openIDKey] = openIDs
	}
}

func uniqueSearchStrings(values []string) []string {
	out := make([]string, 0, len(values))
	seen := map[string]bool{}
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" || seen[value] {
			continue
		}
		seen[value] = true
		out = append(out, value)
	}
	return out
}

func validateSearchConversationScope(rt *shortcut.RuntimeContext, conversationIDs []string) error {
	for _, conversationID := range conversationIDs {
		_, err := rt.CallMCPData("chat", "get_conversation_info", map[string]any{
			"openConversationId": conversationID,
		})
		if err == nil {
			continue
		}
		return helpers.NormalizeSearchConversationScopeError(conversationID, err)
	}
	return nil
}

func searchScopeUnverifiedError(conversationIDs, messageIDs []string) error {
	return apperrors.NewAPI(
		"搜索结果缺少 conversationId，无法证明会话过滤范围；已停止输出",
		apperrors.WithReason("search_conversation_scope_unverified"),
		apperrors.WithDetails(map[string]any{
			"requestedConversationIds": conversationIDs,
			"unverifiableMessageIds":   messageIDs,
		}),
		apperrors.WithRetryable(false),
		apperrors.WithHint("请保留 trace_id 并检查 IM 搜索服务是否返回 openConversationId"),
	)
}

func searchScopeViolationError(conversationIDs []string, messages []map[string]any) error {
	observed := make([]string, 0, len(messages))
	for _, message := range messages {
		conversationID := strings.TrimSpace(fmt.Sprint(chatmsg.ConversationID(message)))
		if conversationID == "" || conversationID == "<nil>" {
			continue
		}
		observed = append(observed, conversationID)
	}
	return apperrors.NewAPI(
		"消息富化结果超出请求的会话范围；已停止输出",
		apperrors.WithReason("search_conversation_scope_violation"),
		apperrors.WithDetails(map[string]any{
			"requestedConversationIds": conversationIDs,
			"observedConversationIds":  uniqueSearchStrings(observed),
		}),
		apperrors.WithRetryable(false),
	)
}

func searchScopePayload(conversationIDs []string, sourceComplete bool) map[string]any {
	return map[string]any{
		"requestedConversationIds": append([]string(nil), conversationIDs...),
		"targetsValidated":         true,
		"filterApplied":            true,
		"filterMode":               "client",
		"resultsWithinScope":       true,
		"sourceComplete":           sourceComplete,
	}
}

func filterSearchSenderScope(
	messages []map[string]any,
	resolutions []targetresolver.UserResolution,
) ([]map[string]any, []string) {
	allowed := map[string]bool{}
	for _, resolution := range resolutions {
		if value := strings.TrimSpace(resolution.Selected.UserID); value != "" {
			allowed[value] = true
		}
		if value := strings.TrimSpace(resolution.Selected.OpenDingTalkID); value != "" {
			allowed[value] = true
		}
	}

	filtered := make([]map[string]any, 0, len(messages))
	unverifiable := make([]string, 0)
	for _, message := range messages {
		senderID := strings.TrimSpace(fmt.Sprint(chatmsg.SenderID(message)))
		if senderID == "" || senderID == "<nil>" {
			messageID := strings.TrimSpace(fmt.Sprint(searchMsgMessageID(message)))
			if messageID == "" || messageID == "<nil>" {
				messageID = "<unknown>"
			}
			unverifiable = append(unverifiable, messageID)
			continue
		}
		if allowed[senderID] {
			filtered = append(filtered, message)
		}
	}
	return filtered, uniqueSearchStrings(unverifiable)
}

func searchUnverifiedSenderInputs(
	resolutions []targetresolver.UserResolution,
) []string {
	values := make([]string, 0)
	for _, resolution := range resolutions {
		if targetresolver.IsUnverifiedUserIDResolution(resolution) {
			values = append(values, resolution.Query)
		}
	}
	return uniqueSearchStrings(values)
}

func searchSenderScopeUnverifiedError(
	resolutions []targetresolver.UserResolution,
	messageIDs []string,
) error {
	queries := make([]string, 0, len(resolutions))
	for _, resolution := range resolutions {
		queries = append(queries, resolution.Query)
	}
	return apperrors.NewAPI(
		"搜索结果缺少 senderId，无法证明发送者过滤范围；已停止输出",
		apperrors.WithReason("search_sender_scope_unverified"),
		apperrors.WithDetails(map[string]any{
			"requestedSenders":       uniqueSearchStrings(queries),
			"unverifiableMessageIds": messageIDs,
		}),
		apperrors.WithRetryable(false),
		apperrors.WithHint("请保留 trace_id 并检查 IM 搜索服务是否返回稳定 senderId"),
	)
}

func enrichSearchMessages(rt *shortcut.RuntimeContext, messages []map[string]any) ([]map[string]any, int, []map[string]any, error) {
	detailsByID := map[string]map[string]any{}
	failures := make([]map[string]any, 0)
	var firstCause error
	ids := make([]string, 0, len(messages))
	for _, message := range messages {
		if id := strings.TrimSpace(fmt.Sprint(searchMsgMessageID(message))); id != "" && id != "<nil>" {
			ids = append(ids, id)
		}
	}
	ids = uniqueSearchStrings(ids)
	for start := 0; start < len(ids); start += 50 {
		end := start + 50
		if end > len(ids) {
			end = len(ids)
		}
		chunk := ids[start:end]
		data, err := rt.CallMCPData("im", "list_messages_by_ids", map[string]any{"openMsgIds": chunk})
		if err != nil {
			if firstCause == nil {
				firstCause = err
			}
			failures = append(failures, map[string]any{
				"stage":      "message-enrichment",
				"messageIds": chunk,
				"error":      err.Error(),
			})
			continue
		}
		foundInChunk := map[string]bool{}
		for _, detail := range searchMsgItems(data) {
			if id := strings.TrimSpace(fmt.Sprint(searchMsgMessageID(detail))); id != "" && id != "<nil>" {
				detailsByID[id] = detail
				foundInChunk[id] = true
			}
		}
		missing := make([]string, 0)
		for _, id := range chunk {
			if !foundInChunk[id] {
				missing = append(missing, id)
			}
		}
		if len(missing) > 0 {
			if firstCause == nil {
				firstCause = fmt.Errorf("mget 未返回全部请求消息")
			}
			failures = append(failures, map[string]any{
				"stage":             "message-enrichment",
				"missingMessageIds": missing,
				"error":             "mget 未返回全部请求消息",
			})
		}
	}

	enriched := 0
	out := make([]map[string]any, 0, len(messages))
	for _, message := range messages {
		id := strings.TrimSpace(fmt.Sprint(searchMsgMessageID(message)))
		detail := detailsByID[id]
		if detail == nil {
			out = append(out, message)
			continue
		}
		merged := make(map[string]any, len(message)+len(detail))
		for key, value := range message {
			merged[key] = value
		}
		for key, value := range detail {
			merged[key] = value
		}
		out = append(out, merged)
		enriched++
	}
	return out, enriched, failures, firstCause
}

// searchMsgItems locates the message list inside a search_messages_by_keyword
// response, probing common container keys at the top level and nested under
// "result". Returns nil when no list is found.
func searchMsgItems(data map[string]any) []map[string]any {
	return chatmsg.SearchItems(data)
}

// searchMsgProject adds search-only sender/time aliases to each message.
func searchMsgProject(m map[string]any) map[string]any {
	return searchMsgProjectWithReactions(m, true)
}

func searchMsgProjectWithReactions(m map[string]any, includeReactions bool) map[string]any {
	return chatmsg.ProjectMessageV1WithOverrides(m, includeReactions, func(source, row map[string]any) {
		row["sender"] = searchMsgSender(source)
		row["time"] = searchMsgTime(source)
	})
}

// searchMsgSender reads a message's sender display name/id, tolerating the
// common sender keys the gateway may use (including a nested sender object). The
// literal string "null" (carried by forwarded sub-messages) and the empty string
// are both treated as absent so they never surface as the speaker.
func searchMsgSender(m map[string]any) any {
	norm := func(v any) string {
		if s := searchMsgString(v); s != "" && s != "null" {
			return s
		}
		return ""
	}
	for _, key := range []string{"senderName", "sender_name", "senderNick", "fromName", "senderStaffName"} {
		if v := norm(m[key]); v != "" {
			return v
		}
	}
	for _, key := range []string{"sender", "from", "senderUser"} {
		if nested, ok := m[key].(map[string]any); ok {
			for _, nestedKey := range []string{"name", "nick", "userName", "staffName", "displayName"} {
				if v := norm(nested[nestedKey]); v != "" {
					return v
				}
			}
		}
		if v := norm(m[key]); v != "" {
			return v
		}
	}
	for _, key := range []string{"senderId", "sender_id", "senderUserId", "senderStaffId", "openDingTalkId"} {
		if v := norm(m[key]); v != "" {
			return v
		}
	}
	return nil
}

// searchMsgTime reads a message's send time, returning the raw value (usually
// epoch millis) under whichever candidate key is present.
func searchMsgTime(m map[string]any) any {
	for _, key := range []string{"createTime", "sendTime", "gmtCreate", "time", "msgTime", "createAt"} {
		if v, ok := m[key]; ok && v != nil {
			return v
		}
	}
	return nil
}

// searchMsgMessageID reads a message's identifier, tolerating the common id keys
// the gateway may use.
func searchMsgMessageID(m map[string]any) any {
	return chatmsg.MessageID(m)
}

func searchMsgString(v any) string {
	switch typed := v.(type) {
	case string:
		return strings.TrimSpace(typed)
	case float64:
		return strconv.FormatFloat(typed, 'f', -1, 64)
	case int:
		return strconv.Itoa(typed)
	case int64:
		return strconv.FormatInt(typed, 10)
	default:
		return ""
	}
}

func init() {
	shortcut.Register(SearchMsg)
}
