// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0

package chat

import (
	"context"
	"strconv"
	"time"

	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/helpers"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/shortcut"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/shortcut/chatmsg"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/pkg/paging"
)

// CursorList keeps endpoint-specific projection and wire cursor types at the
// call site. FetchAll owns pacing, stopping and protection against cycles.
type CursorList[T any] struct {
	Product, Tool, Label string
	Initial              string
	Size                 int
	Params               func(int, T) map[string]any
	Rows                 func(map[string]any) []map[string]any
	ID                   func(map[string]any) string
	Cursor               func(any) (string, T)
	// Older favorites responses may omit hasMore but supply a numeric cursor.
	CursorOnly bool
}

// ReadCursorList collects distinct rows and preserves the last safe request
// boundary for retry when a later page omits pagination data or a cursor.
func ReadCursorList[T any](rt *shortcut.RuntimeContext, list CursorList[T]) ([]map[string]any, map[string]any, error) {
	seen := map[string]bool{}
	rows := make([]map[string]any, 0)
	opts := paging.Options{InitialCursor: list.Initial, SinglePage: !rt.Bool("page-all"), PageLimit: rt.Int("page-limit"), MaxItems: rt.Int("max-items"), InterPageDelay: time.Duration(rt.Int("page-delay")) * time.Millisecond}
	known := true
	short := false
	// A response proposes a cursor. Only the next fetch or LastCursor confirms
	// the engine accepted it. Keep the input separately for a malformed page.
	var candidate, input T
	var inputKey string
	result := paging.FetchAll(rt.Command().Context(), func(ctx context.Context, cursor string) (paging.Page, error) {
		inputKey, input = cursor, candidate
		size := shortcut.AutoPageRequestSize(rt, list.Size, len(rows))
		data, err := rt.CallMCPReadDataContext(ctx, list.Product, list.Tool, list.Params(size, input))
		if err != nil {
			return paging.Page{}, err
		}
		items := list.Rows(data)
		before := len(rows)
		for _, item := range items {
			id := list.ID(item)
			if id != "" && seen[id] {
				continue
			}
			seen[id] = true
			rows = append(rows, item)
		}
		info := chatmsg.Pagination(data)
		more, ok := info["hasMore"].(bool)
		page := paging.Page{RawCount: len(items), Collected: len(rows) - before, Exhausted: ok && !more}
		if more || (!ok && list.CursorOnly) {
			value := info["nextCursor"]
			// Opaque strings and positive integer wire cursors are supported.
			// Never stringify objects, arrays or booleans into a request token.
			_, opaque := value.(string)
			if number, _ := flagListNextCursor(value); opaque || number > 0 {
				page.NextCursor, candidate = list.Cursor(value)
			}
			if page.NextCursor == "" {
				page.StopReason = paging.StopMissingCursor
			}
		}
		if !ok && page.NextCursor == "" {
			known = false
			short = list.CursorOnly && len(items) < size
			page.StopReason = paging.StopMissingPagination
		}
		return page, nil
	}, opts)
	if result.TruncatedWithinPage {
		rows = rows[:result.Items]
	}
	if result.Pages > 1 && (result.StopReason == paging.StopMissingCursor || result.StopReason == paging.StopMissingPagination) {
		result.LastCursor, candidate = inputKey, input
		result.HasMore = inputKey != ""
	}
	operation := list.Product + "/" + list.Tool
	payload, err := listOutcome(result, operation, list.Label, known, short)
	if payload != nil {
		switch {
		case result.LastCursor != "":
			payload["nextCursor"] = candidate
		case result.StopReason == paging.StopCursorCycle:
			// Keep the legacy field but never advertise the repeated token.
			payload["nextCursor"] = ""
		}
	}
	return rows, payload, err
}

// Preserve existing Chat stop names and failure records for scripts. A
// canceled wait is a failure, while a deadline after a page is resumable.
func listOutcome(result paging.Result, operation, label string, known, short bool) (map[string]any, error) {
	failure := helpers.PagingError(result, operation)
	if result.Pages == 0 && result.StopReason != paging.StopCanceled {
		return nil, failure
	}
	reason, stage := string(result.StopReason), "pagination"
	switch result.StopReason {
	case paging.StopComplete:
		reason = "source_complete"
	case paging.StopFetchError:
		reason, stage = "read_failure", "read"
	case paging.StopCanceled:
		reason, stage = "delay_interrupted", "delay"
	case paging.StopMaxItems:
		reason = "result_limit"
	}
	problem := ""
	switch {
	case result.TruncatedWithinPage:
		problem = label + "下层返回条数超过请求的剩余额度，无法生成不跳项的安全续页游标"
	case !known:
		problem = label + "下层未返回可靠的 hasMore，无法证明结果完整"
	case result.StopReason == paging.StopInvalidPagination || result.StopReason == paging.StopMissingCursor || result.StopReason == paging.StopCursorCycle || result.StopReason == paging.StopEmptyPages:
		problem = label + "未返回有效的分页进展，请检查 nextCursor 和消息列表"
	}
	if problem != "" {
		reason = "pagination_error"
		if short {
			reason = "pagination_unknown"
		}
		failure = apperrors.NewAPI(problem, apperrors.WithOperation(operation), apperrors.WithFailureStage("pagination"))
	}
	failures := make([]map[string]any, 0)
	if failure != nil {
		failures = append(failures, map[string]any{"page": result.FailurePage(), "stage": stage, "cursor": result.LastCursor, "error": failure.Error()})
	}
	payload := map[string]any{
		"count": result.Items, "pagesFetched": result.Pages, "paginationKnown": known,
		"hasMore":                result.HasMore || result.TruncatedWithinPage || result.StopReason == paging.StopCursorCycle || result.StopReason == paging.StopMissingCursor,
		"truncatedByPageLimit":   result.StopReason == paging.StopPageLimit,
		"truncatedByResultLimit": result.StopReason == paging.StopMaxItems,
		"failedCount":            len(failures), "failures": failures, "partial": failure != nil && result.Items > 0,
	}
	helpers.AddPagingOutcome(payload, result)
	payload["stopReason"] = reason
	chatmsg.ApplyTruncation(payload)
	return payload, failure
}

// OutputList writes a legacy payload once, or passes it to the unified error
// renderer. Never store a success result before returning a page error.
func OutputList(rt *shortcut.RuntimeContext, payload map[string]any, err error) error {
	if payload == nil {
		return err
	}
	if err != nil {
		return rt.OutputIncomplete(payload, shortcut.PagedReadFailure(rt, err, payload))
	}
	return rt.Output(payload)
}

const stopSinglePageFullUntrusted paging.StopReason = "single_page_full_untrusted"

// A legacy endpoint may report hasMore=false for a full initial window.
// Only auto reads may retry that window at the maximum size. The wider
// request consumes a page and shares the same deadline and delay.
type chatWindow struct {
	tool, initial string
	size, maxSize int
	scan          bool
	params        func(string, int) map[string]any
}

func readChatWindow(rt *shortcut.RuntimeContext, q chatWindow) ([]map[string]any, map[string]any, error) {
	seen := map[string]bool{}
	rows := make([]map[string]any, 0)
	size := q.size
	known := true
	evidence := ""
	// Reserve "0" for the wider first window. The service never publishes
	// 0 as a valid next cursor, and it must not be offered as a continuation.
	initial := q.initial
	if initial == "0" {
		initial = ""
	}
	result := paging.FetchAll(rt.Command().Context(), func(ctx context.Context, cursor string) (paging.Page, error) {
		first := cursor == initial
		if cursor == "0" {
			size = q.maxSize
		}
		if first {
			cursor = q.initial
		}
		data, err := rt.CallMCPReadDataContext(ctx, "im", q.tool, q.params(cursor, size))
		if err != nil {
			return paging.Page{}, err
		}
		var items []map[string]any
		var info map[string]any
		var next string
		if q.tool == "search_groups" {
			if _, err := StrictChatCollection(data, "groups", "chats", "items", "list"); err != nil {
				return paging.Page{}, err
			}
			items = chatSearchItems(data)
			for _, row := range items {
				if shortcutString(row, "openConversationId") == "" {
					return paging.Page{}, apperrors.NewAPI("群搜索结果缺少稳定会话ID")
				}
			}
			info = chatmsg.Pagination(data)
			next = chatSearchCursorString(info["nextCursor"])
		} else {
			items = chatListProject(data)
			info, err = chatListPagination(data)
			if n, _ := chatListNextCursor(info["nextCursor"]); n > 0 {
				next = strconv.Itoa(n)
			}
		}
		page := paging.Page{RawCount: len(items)}
		for _, row := range items {
			id := firstNonEmptyMapString(row, "openConversationId")
			if id != "" && seen[id] {
				continue
			}
			seen[id] = true
			rows = append(rows, row)
			page.Collected++
		}
		more, ok := info["hasMore"].(bool)
		switch {
		case err != nil:
			page.StopReason = paging.StopInvalidPagination
		case more || (!ok && next != ""):
			page.NextCursor = next
			if next == "" {
				page.StopReason = paging.StopMissingCursor
			}
		case !ok:
			known = false
			if len(items) < size {
				evidence = "legacy_short_page"
				page.Exhausted = true
			} else {
				page.StopReason = paging.StopInvalidPagination
			}
		case len(items) >= size && next == "" && (first || cursor == "0"):
			known = false
			switch {
			case !q.scan:
				page.StopReason = stopSinglePageFullUntrusted
			case size < q.maxSize && rt.Int("page-limit") == 1:
				page.StopReason = paging.StopPageLimit
			case size < q.maxSize && cursor == "0":
				page.NextCursor = "0"
			default:
				page.StopReason = paging.StopInvalidPagination
			}
		default:
			page.Exhausted = true
			evidence = "backend_has_more_false_short_page"
			if !known {
				evidence = "max_window_short_page"
			}
		}
		return page, nil
	}, paging.Options{InitialCursor: initial, SinglePage: !q.scan, PageLimit: rt.Int("page-limit"), InterPageDelay: time.Duration(rt.Int("page-delay")) * time.Millisecond})
	if result.LastCursor == "0" {
		result.LastCursor = ""
		result.HasMore = false
	}
	payload, err := listOutcome(result, "im/"+q.tool, "会话列表", true, false)
	if payload == nil {
		return nil, nil, err
	}
	payload["paginationKnown"] = known
	payload["requestedPageSize"], payload["effectivePageSize"] = q.size, size
	payload["nextCursor"] = result.LastCursor
	payload["sortScope"] = "returned_items"
	if evidence != "" {
		payload["completionEvidence"] = evidence
		if !known {
			payload["stopReason"] = evidence
		}
	}
	return rows, payload, err
}
