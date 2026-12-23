// Copyright 2026 Alibaba Group
// SPDX-License-Identifier: Apache-2.0

package aitable

import (
	"fmt"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/helpers"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/localio"
	"path/filepath"
	"strings"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/shortcut"
)

// Ordinary record-query scans support 100-row service responses. Exact-ID reads
// and shared composite/write verification helpers retain the historical 20-row
// boundary: exact-ID responses may omit continuation for IDs beyond one page.
// Larger pages are opt-in at the read-only command entry, not a shared default.
const (
	recordQueryServicePageSize          = 20
	recordQueryScanPageSize             = 100
	recordQueryMaxConsecutiveEmptyPages = 3
)

type recordQueryWindow struct {
	Interrupted   bool
	Records       []map[string]any
	HasMore       bool
	NextCursor    string
	Pages         int
	TotalCount    any
	HasTotalCount bool
}

func queryRecordWindow(rt *shortcut.RuntimeContext, params map[string]any, limit int) (recordQueryWindow, error) {
	return queryRecordWindowWithPolicy(rt, params, limit, recordQueryReadPolicy{pageSize: recordQueryServicePageSize})
}

// queryRecordWindowWithPolicy preserves the existing cursor and completeness
// checks while allowing the ordinary read-only query to select a larger page.
func queryRecordWindowWithPolicy(rt *shortcut.RuntimeContext, params map[string]any, limit int, policy recordQueryReadPolicy) (recordQueryWindow, error) {
	if limit <= 0 {
		return recordQueryWindow{}, fmt.Errorf("record query limit must be positive, got %d", limit)
	}
	request := cloneAnyMap(params)
	cursor, _ := request["cursor"].(string)
	cursor = strings.TrimSpace(cursor)
	seen := map[string]bool{}
	if cursor != "" {
		seen[cursor] = true
	}
	window := recordQueryWindow{Records: make([]map[string]any, 0, limit)}
	consecutiveEmptyPages := 0
	seenRecords := map[string]bool{}

	for len(window.Records) < limit && (policy.budget == nil || policy.budget.remaining > 0) {
		if policy.budget != nil {
			if err := rt.Command().Context().Err(); err != nil {
				if window.Pages > 0 {
					window.Interrupted = true
					return window, nil
				}
				return recordQueryWindow{}, apperrors.NewAPI("记录查询在读取前停止",
					apperrors.WithReason("record_query_interrupted"), apperrors.WithCause(err))
			}
		}
		pageSize := minInt(policy.pageSize, limit-len(window.Records))
		request["limit"] = pageSize
		if cursor == "" {
			delete(request, "cursor")
		} else {
			request["cursor"] = cursor
		}
		data, err := policy.callPage(rt, request)
		if err != nil {
			return recordQueryWindow{}, helpers.RecordQueryRecoveryError(err)
		}
		if guard := responseGuardCursor(data); guard != "" {
			return recordQueryWindow{}, helpers.NonResumableCursorResponseError(guard, true)
		}
		if !window.HasTotalCount {
			window.TotalCount, window.HasTotalCount = responseTotalCount(data)
		}
		records, found := findRecords(data)
		if err := policy.validateEmptyPage(data, records, found, recordQueryReadState{query: params, fetched: len(window.Records), total: window.TotalCount, hasTotal: window.HasTotalCount, pageSize: pageSize}); err != nil {
			return recordQueryWindow{}, err
		}
		if !found {
			if explicitEmptyRecordQuery(data) {
				window.Pages++
				window.HasMore = false
				window.NextCursor = ""
				return window, nil
			}
			return recordQueryWindow{}, fmt.Errorf("query_records page %d is missing the records collection", window.Pages+1)
		}
		for _, record := range records {
			id := recordID(record)
			if id == "" {
				return recordQueryWindow{}, fmt.Errorf("query_records result is missing recordId")
			}
			if seenRecords[id] {
				return recordQueryWindow{}, fmt.Errorf("query_records returned duplicate recordId across pages; completeness cannot be established")
			}
			seenRecords[id] = true
		}
		window.Records = append(window.Records, records...)
		window.Pages++

		if !responseHasMore(data) {
			window.HasMore = false
			window.NextCursor = ""
			return window, nil
		}
		if len(records) == 0 {
			consecutiveEmptyPages++
			if consecutiveEmptyPages >= recordQueryMaxConsecutiveEmptyPages {
				return recordQueryWindow{}, fmt.Errorf(
					"query_records made no progress for %d consecutive pages",
					consecutiveEmptyPages,
				)
			}
		} else {
			consecutiveEmptyPages = 0
		}
		next := responseCursor(data)
		if next == "" {
			return recordQueryWindow{}, fmt.Errorf("query_records page %d reports more data but no next cursor", window.Pages)
		}
		if seen[next] {
			return recordQueryWindow{}, fmt.Errorf("query_records cursor cycle detected at %q", next)
		}
		seen[next] = true
		cursor = next
		window.HasMore = true
		window.NextCursor = next
	}

	return window, nil
}

// explicitEmptyRecordQuery recognizes the service's reviewed zero-match wire
// shape. It is deliberately stricter than "records is absent": only a complete
// success envelope with an empty data object is accepted as an empty set.
func explicitEmptyRecordQuery(data map[string]any) bool {
	if data == nil || data["success"] != true || data["status"] != "success" {
		return false
	}
	payload, ok := data["data"].(map[string]any)
	if !ok || len(payload) != 0 {
		return false
	}
	if rawError, exists := data["error"]; exists && rawError != nil {
		errorObject, ok := rawError.(map[string]any)
		if !ok || len(errorObject) != 0 {
			return false
		}
	}
	return true
}

func executeRecordQuery(rt *shortcut.RuntimeContext, params map[string]any) error {
	var pageBudget *recordQueryPageBudget
	if rt.Changed("page-limit") {
		pageBudget = &recordQueryPageBudget{remaining: rt.Int("page-limit")}
	}
	if rt.Bool("all") && rt.Changed("cursor") {
		return fmt.Errorf("--all 必须从第一页开始，不能与 --cursor 同用")
	}
	if rt.Changed("export-output") {
		if !rt.Bool("all") {
			return fmt.Errorf("--export-output requires --all; incomplete pages are not exported")
		}
		cwd, err := aitableRequestWorkingDirectory(rt)
		if err != nil {
			return err
		}
		artifact, _, err := localio.ResolveOutputPathContext(rt.Command().Context(), cwd, rt.Str("export-output"), "", "records.ndjson")
		if err != nil {
			return err
		}
		// The root publishes its output sink after this shortcut returns. Do
		// not let that publication replace the NDJSON with its own manifest.
		if rt.Changed("output") && rt.Str("output") != "" {
			destination := rt.Str("output")
			if !filepath.IsAbs(destination) {
				destination = filepath.Join(cwd, destination)
			}
			parent, err := filepath.EvalSymlinks(filepath.Dir(destination))
			if err != nil {
				return err
			}
			if strings.EqualFold(filepath.Join(parent, filepath.Base(destination)), artifact) {
				return fmt.Errorf("--output and --export-output must target different files")
			}
		}
	}
	if rt.Changed("max-records") && !rt.Bool("all") {
		return fmt.Errorf("--max-records requires --all")
	}
	if rt.Bool("all") && (rt.Int("max-records") < 1 || rt.Int("max-records") > maxCompositeRecordRun) {
		return fmt.Errorf("--max-records must be in [1,%d]", maxCompositeRecordRun)
	}
	limit := 100
	if rt.Changed("limit") {
		limit = rt.Int("limit")
	}
	if limit < 1 || limit > recordBatchSize {
		return fmt.Errorf("--limit must be in [1,%d], got %d", recordBatchSize, limit)
	}
	requestedIDs, exactIDQuery, err := recordQueryRequestedIDs(params)
	if err != nil {
		return err
	}
	if exactIDQuery {
		if len(requestedIDs) > recordBatchSize {
			return fmt.Errorf("--record-ids accepts at most %d unique IDs, got %d", recordBatchSize, len(requestedIDs))
		}
		params = cloneAnyMap(params)
		params["recordIds"] = requestedIDs
		limit = minInt(limit, len(requestedIDs))
	}
	if rt.DryRun() {
		return rt.Output(map[string]any{
			"dry_run":   true,
			"executed":  false,
			"tool":      "query_records",
			"arguments": params,
		})
	}
	if rt.Changed("view-id") {
		params, err = helpers.AITableQueryWithView(rt.Command().Context(), params, rt.Str("view-id"), false)
		if err != nil {
			return err
		}
	}
	if rt.Bool("all") {
		maxRecords := rt.Int("max-records")
		var records []map[string]any
		if exactIDQuery {
			records, err = queryRecordsByIDParams(rt, params, requestedIDs)
		} else {
			params["limit"] = limit
			records, err = queryAllRecordsForScan(rt, params, maxRecords)
		}
		if err != nil {
			return err
		}
		if exactIDQuery {
			// queryRecordsByIDParams validates each disjoint ID chunk. Only
			// completeness remains to check after joining those chunks.
			if len(records) != len(requestedIDs) {
				return fmt.Errorf("exact-ID full read is incomplete; one or more requested records were not returned")
			}
			if len(records) > maxRecords {
				return fmt.Errorf("exact-ID result exceeds --max-records")
			}
		}
		return outputRecordQuery(rt, records, map[string]any{"success": true, "status": "success", "data": map[string]any{"records": records, "hasMore": false, "size": len(records)}})
	}
	var window recordQueryWindow
	if exactIDQuery {
		selected := requestedIDs[:limit]
		window.Records, err = queryRecordsByIDParams(rt, params, selected)
		window.Pages = (len(selected) + recordQueryServicePageSize - 1) / recordQueryServicePageSize
	} else {
		window, err = queryRecordWindowForScan(rt, params, limit, pageBudget)
	}
	if err != nil {
		return err
	}
	if exactIDQuery {
		complete, err := validateExactRecordQuery(window.Records, requestedIDs)
		if err != nil {
			return err
		}
		if complete {
			// The service may advertise unrelated continuation after every
			// requested ID is already present. Exact-ID completion is stronger
			// evidence than that residual pager state.
			window.HasMore = false
			window.NextCursor = ""
		}
	}
	records := make([]any, 0, len(window.Records))
	for _, record := range window.Records {
		records = append(records, record)
	}
	data := map[string]any{
		"records": records,
		"hasMore": window.HasMore,
		"page":    window.Pages,
		"size":    len(window.Records),
	}
	if pageBudget != nil {
		stopReason := "endpoint_exhausted"
		if window.HasMore {
			stopReason = "record_limit"
			if window.Interrupted {
				stopReason = "interrupted"
			} else if pageBudget.remaining == 0 {
				stopReason = "page_limit"
			}
		}
		data["stopReason"] = stopReason
		data["pageRequests"] = pageBudget.attempts
	}

	if exactIDQuery {
		found := map[string]bool{}
		for _, r := range window.Records {
			found[recordID(r)] = true
		}
		missing := []string{}
		for _, id := range requestedIDs[:limit] {
			if !found[id] {
				missing = append(missing, id)
			}
		}
		data["missingRecordIds"] = missing
		data["unqueriedRecordIds"] = append([]string{}, requestedIDs[limit:]...)
		data["requestedCount"] = len(requestedIDs)
		data["complete"] = len(missing) == 0 && limit == len(requestedIDs)
	}
	if window.NextCursor != "" {
		data["nextCursor"] = window.NextCursor
	}
	if window.HasTotalCount {
		data["totalCount"] = window.TotalCount
	}
	return rt.Output(map[string]any{
		"success": true,
		"status":  "success",
		"data":    data,
	})
}

func responseTotalCount(data map[string]any) (any, bool) {
	for {
		if totalCount, exists := data["totalCount"]; exists {
			return totalCount, true
		}
		nested, ok := data["data"].(map[string]any)
		if !ok {
			return nil, false
		}
		data = nested
	}
}

func recordQueryRequestedIDs(params map[string]any) ([]string, bool, error) {
	raw, exists := params["recordIds"]
	if !exists {
		return nil, false, nil
	}
	values, ok := raw.([]string)
	if !ok {
		return nil, false, fmt.Errorf("recordIds must be a string list, got %T", raw)
	}
	ids, err := parseRecordIDs(values)
	if err != nil {
		return nil, false, err
	}
	return ids, true, nil
}

func validateExactRecordQuery(records []map[string]any, requestedIDs []string) (bool, error) {
	wanted := make(map[string]bool, len(requestedIDs))
	for _, id := range requestedIDs {
		wanted[id] = true
	}
	seen := make(map[string]bool, len(records))
	for index, record := range records {
		id := recordID(record)
		if id == "" {
			return false, fmt.Errorf("query_records exact-ID result %d is missing recordId", index)
		}
		if !wanted[id] {
			return false, fmt.Errorf("query_records exact-ID result contains unexpected recordId %q", id)
		}
		if seen[id] {
			return false, fmt.Errorf("query_records exact-ID result contains duplicate recordId %q", id)
		}
		seen[id] = true
	}
	return len(seen) == len(wanted), nil
}

func queryAllRecords(rt *shortcut.RuntimeContext, params map[string]any, maxRecords int) ([]map[string]any, error) {
	return queryAllRecordsWithPolicy(rt, params, maxRecords, recordQueryReadPolicy{pageSize: recordQueryServicePageSize})
}

// queryAllRecordsWithPolicy keeps shared composite reads on their existing
// page policy; only the ordinary record-query command opts into larger pages.
func queryAllRecordsWithPolicy(rt *shortcut.RuntimeContext, params map[string]any, maxRecords int, policy recordQueryReadPolicy) ([]map[string]any, error) {
	all := make([]map[string]any, 0)
	cursor, _ := params["cursor"].(string)
	seen := map[string]bool{}
	if cursor != "" {
		seen[cursor] = true
	}
	emptyPages := 0
	seenRecordIDs := map[string]bool{}
	state := recordQueryReadState{query: params}
	for page := 0; ; page++ {
		request := cloneAnyMap(params)
		request["limit"] = policy.pageSize
		if requested, ok := params["limit"].(int); ok && requested > 0 && requested < policy.pageSize {
			request["limit"] = requested
		}
		if cursor != "" {
			request["cursor"] = cursor
		}
		data, err := policy.callPage(rt, request)
		if err != nil {
			return nil, helpers.RecordQueryRecoveryError(err)
		}
		if guard := responseGuardCursor(data); guard != "" {
			return nil, helpers.NonResumableCursorResponseError(guard, true)
		}
		records, found := findRecords(data)
		if !state.hasTotal {
			state.total, state.hasTotal = responseTotalCount(data)
		}
		state.fetched = len(all)
		state.pageSize = request["limit"].(int)
		if err := policy.validateEmptyPage(data, records, found, state); err != nil {
			return nil, err
		}
		if !found {
			if explicitEmptyRecordQuery(data) {
				return all, nil
			}
			return nil, fmt.Errorf("query_records page %d is missing the records collection", page+1)
		}
		for _, record := range records {
			id := recordID(record)
			if id == "" {
				return nil, fmt.Errorf("query_records page %d is missing recordId", page+1)
			}
			if seenRecordIDs[id] {
				return nil, fmt.Errorf("query_records page %d repeats a recordId from an earlier page; completeness cannot be established", page+1)
			}
			seenRecordIDs[id] = true
		}
		all = append(all, records...)
		if maxRecords > 0 && len(all) > maxRecords {
			return nil, fmt.Errorf("query matched more than the allowed %d records", maxRecords)
		}
		if !responseHasMore(data) {
			return all, nil
		}
		if len(records) == 0 {
			emptyPages++
			if emptyPages >= recordQueryMaxConsecutiveEmptyPages {
				return nil, fmt.Errorf("query_records made no progress across empty pages")
			}
		} else {
			emptyPages = 0
		}
		next := responseCursor(data)
		if next == "" {
			return nil, fmt.Errorf("query_records page %d reports more data but no next cursor", page+1)
		}
		if seen[next] || next == cursor {
			return nil, fmt.Errorf("query_records cursor cycle detected at %q", next)
		}
		seen[next] = true
		cursor = next
		if page >= 9999 {
			return nil, fmt.Errorf("query_records exceeded the 10000-page safety bound")
		}
	}
}

func responseCursor(data map[string]any) string {
	if data == nil {
		return ""
	}
	for _, key := range []string{"nextCursor", "next_cursor", "cursor"} {
		if value, ok := data[key].(string); ok && strings.TrimSpace(value) != "" {
			trimmed := strings.TrimSpace(value)
			if strings.HasPrefix(trimmed, "error-v1:") {
				return ""
			}
			return trimmed
		}
	}
	for _, key := range []string{"data", "result", "pagination", "page"} {
		if nested, ok := data[key].(map[string]any); ok {
			if cursor := responseCursor(nested); cursor != "" {
				return cursor
			}
		}
	}
	return ""
}

// responseGuardCursor reports the first non-resumable protection cursor
// (error-v1:) embedded in an otherwise successful query_records response. The
// service returns success but stamps this guard into nextCursor/cursor to signal
// that the pagination result cannot be resumed. responseHasMore/responseCursor
// deliberately ignore the guard, so callers must consult this separately and
// fail closed: without it, a page carrying only a guard cursor looks like a
// clean terminal page and would silently drop accumulated records or let a
// unique-key preflight write against an unverified result set.
func responseGuardCursor(data map[string]any) string {
	if data == nil {
		return ""
	}
	for _, key := range []string{"nextCursor", "next_cursor", "cursor"} {
		if value, ok := data[key].(string); ok {
			if trimmed := strings.TrimSpace(value); strings.HasPrefix(trimmed, "error-v1:") {
				return trimmed
			}
		}
	}
	for _, key := range []string{"data", "result", "pagination", "page"} {
		if nested, ok := data[key].(map[string]any); ok {
			if guard := responseGuardCursor(nested); guard != "" {
				return guard
			}
		}
	}
	return ""
}

func cloneAnyMap(input map[string]any) map[string]any {
	out := make(map[string]any, len(input))
	for key, value := range input {
		out[key] = value
	}
	return out
}
