// Copyright 2026 Alibaba Group
// SPDX-License-Identifier: Apache-2.0

package aitable

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"

	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/helpers"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/localio"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/shortcut"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/shortcut/responsecheck"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/pkg/paging"
)

// Ordinary record-query scans support 100-row service responses. Exact-ID reads
// and shared composite/write verification helpers retain the historical 20-row
// boundary: exact-ID responses may omit continuation for IDs beyond one page.
// Larger pages are opt-in at the read-only command entry, not a shared default.
const (
	recordQueryServicePageSize = 20
	recordQueryScanPageSize    = 100
	recordQueryMaxPages        = 10000
)

// Match the provider's McpTrace identifier format before exposing it in a CLI error.
var recordQueryTraceID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)

type recordQueryWindow struct {
	paging.Result
	Records       []map[string]any
	NextCursor    string
	TotalCount    any
	HasTotalCount bool
	pageTraceID   string
}

func queryRecordWindow(rt *shortcut.RuntimeContext, params map[string]any, limit int) (recordQueryWindow, error) {
	return queryRecordWindowWithPolicy(rt, params, limit, recordQueryReadPolicy{pageSize: recordQueryServicePageSize})
}

func queryRecordWindowWithPolicy(rt *shortcut.RuntimeContext, params map[string]any, limit int, policy recordQueryReadPolicy) (recordQueryWindow, error) {
	if limit <= 0 {
		return recordQueryWindow{}, fmt.Errorf("record query limit must be positive, got %d", limit)
	}
	opts := paging.Options{PageLimit: paging.UnlimitedPageLimit, MaxItems: limit}
	if policy.budget != nil {
		opts.PageLimit = policy.budget.remaining
	}
	window := readRecordQuery(rt, params, policy, opts, true)
	return window, recordQueryReadError(window.Result, policy)
}

// readRecordQuery adapts the response and per-request size. FetchAll owns
// page limits, progression, and timeout handling.
func readRecordQuery(rt *shortcut.RuntimeContext, params map[string]any, policy recordQueryReadPolicy, opts paging.Options, window bool) recordQueryWindow {
	request := cloneAnyMap(params)
	cursor, _ := request["cursor"].(string)
	opts.InitialCursor = strings.TrimSpace(cursor)
	baseSize := policy.pageSize
	if requested, ok := params["limit"].(int); !window && ok && requested > 0 {
		baseSize = min(baseSize, requested)
	}
	seenRecords := map[string]bool{}
	var pageTraceID string
	state := recordQueryReadState{query: params}
	ctx := rt.Command().Context()
	if policy.ctx != nil {
		ctx = policy.ctx
	}
	read := paging.FetchAll(ctx, func(ctx context.Context, cursor string) (paging.Page, error) {
		state.pageSize = baseSize
		if window {
			state.pageSize = min(baseSize, opts.MaxItems-state.fetched)
		}
		request["limit"] = state.pageSize
		if cursor == "" {
			delete(request, "cursor")
		} else {
			request["cursor"] = cursor
		}
		data, err := policy.callPage(ctx, request)
		if err != nil {
			return paging.Page{}, helpers.RecordQueryRecoveryError(err)
		}
		if guard := helpers.RecordQueryGuardCursor(data); guard != "" {
			return paging.Page{StopReason: paging.StopInvalidPagination}, helpers.NonResumableCursorResponseError(guard, true)
		}
		records, found := findRecords(data)
		page := responsecheck.StringCursorPage(data)
		if policy.scan {
			if len(records) == 0 && page.StopReason == paging.StopInvalidPagination {
				return page, recordQueryInconsistentEmpty("empty response has invalid pagination metadata")
			}
			if err := state.observeTotals(data, len(records) == 0); err != nil {
				return paging.Page{StopReason: paging.StopInvalidPagination}, err
			}
		} else if !state.hasTotal {
			state.total, state.hasTotal = responseTotalCount(data)
		}
		if err := policy.validateEmptyPage(data, records, found, state); err != nil {
			return paging.Page{StopReason: paging.StopInvalidPagination}, err
		}
		legacyEmpty := explicitEmptyRecordQuery(data)
		if !found && !legacyEmpty {
			return paging.Page{StopReason: paging.StopBadItems}, fmt.Errorf("query_records response is missing the records collection")
		}
		if window && !policy.scan && len(records) > opts.MaxItems-state.fetched {
			return paging.Page{StopReason: paging.StopBadItems}, fmt.Errorf("query_records returned more rows than requested")
		}
		if policy.scan && state.total == nil && page.StopReason == paging.StopMissingPagination &&
			helpers.RecordQueryShortPage(data, state.pageSize) {
			page.Exhausted, page.StopReason = true, ""
		}
		if legacyEmpty || (page.StopReason == paging.StopMissingPagination && !policy.scan && found) {
			// Exact-ID and composite reads accept the legacy records-array shape.
			page.Exhausted, page.StopReason = true, ""
		}
		if state.total != nil && ((opts.InitialCursor == "" && page.StopReason == paging.StopMissingPagination) ||
			(policy.scan && page.Exhausted)) {
			// An exact total confirms exhaustion only when every prior page
			// was part of this read. A caller-supplied cursor does not prove that.
			total, err := recordQueryEmptyCount(state.total)
			fetched := int64(state.fetched + len(records))
			if err == nil && (total == fetched || (opts.InitialCursor != "" && total > fetched)) {
				page.Exhausted, page.StopReason = true, ""
			} else if page.Exhausted {
				return paging.Page{StopReason: paging.StopInvalidPagination}, recordQueryInconsistentTotal("terminal page contradicts totalCount")
			}
		}
		for _, record := range records {
			id := recordID(record)
			if id == "" {
				return paging.Page{StopReason: paging.StopBadItems}, fmt.Errorf("query_records result is missing recordId")
			}
			if seenRecords[id] {
				return paging.Page{StopReason: paging.StopDuplicatePage}, fmt.Errorf("query_records repeated recordId; completeness cannot be established")
			}
			seenRecords[id] = true
			page.Records = append(page.Records, record)
		}
		state.fetched += len(records)
		if page.StopReason == paging.StopMissingPagination {
			// Only the rejected page identifies the failing request. Never search record cells.
			meta, _ := data["meta"].(map[string]any)
			pageTraceID, _ = meta["traceId"].(string)
		}
		return page, nil
	}, opts)
	records := make([]map[string]any, 0, len(read.Records))
	for _, record := range read.Records {
		records = append(records, record.(map[string]any))
	}
	return recordQueryWindow{
		Result: read, Records: records, NextCursor: read.LastCursor,
		TotalCount: state.total, HasTotalCount: state.hasTotal,
		pageTraceID: pageTraceID,
	}
}

func recordQueryReadError(read paging.Result, policy recordQueryReadPolicy) error {
	if policy.ctx != nil && (read.StopReason == paging.StopCanceled || read.StopReason == paging.StopDeadline) {
		return recordQueryFallbackStopped(read.Err)
	}
	// A partial scan can be shown to a reader, but it cannot prove absence
	// for a preflight, a write verification or a composite operation.
	if !policy.scan && read.StopReason == paging.StopDeadline {
		return apperrors.NewAPI("记录核验超时，无法确认查询结果",
			apperrors.WithOperation("aitable.query_records"), apperrors.WithFailureStage("pagination"),
			apperrors.WithReason("timeout"), apperrors.WithRetryable(true), apperrors.WithCause(read.Err))
	}
	if read.StopReason == paging.StopCanceled && policy.budget != nil {
		if read.Pages > 0 {
			return nil
		}
		return apperrors.NewAPI("记录查询在读取前停止",
			apperrors.WithReason("record_query_interrupted"), apperrors.WithCause(read.Err))
	}
	if read.StopReason == paging.StopCursorCycle {
		return fmt.Errorf("query_records cursor cycle: %w", read.Err)
	}
	if err := helpers.PagingError(read, "aitable.query_records"); err != nil {
		return err
	}
	if read.StopReason == paging.StopMissingCursor || read.StopReason == paging.StopInvalidPagination || read.StopReason == paging.StopEmptyPages {
		return fmt.Errorf("query_records stopped without a valid continuation: %s", read.StopReason)
	}
	return nil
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
		cwd, err := aitableWorkingDirectory()
		if err != nil {
			return err
		}
		artifact, _, err := localio.ResolveOutputPath(cwd, rt.Str("export-output"), "", "records.ndjson")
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
		var result recordQueryWindow
		if exactIDQuery {
			result.Records, err = queryRecordsByIDParams(rt, params, requestedIDs)
		} else {
			params["limit"] = limit
			result, err = queryAllRecordsForScan(rt, params, maxRecords)
		}
		if err != nil {
			return recordQueryPartialFailure(rt, result, err)
		}
		if exactIDQuery {
			// The disjoint ID reads have already validated each chunk.
			if len(result.Records) != len(requestedIDs) {
				return fmt.Errorf("exact-ID full read is incomplete; one or more requested records were not returned")
			}
			if len(result.Records) > maxRecords {
				return fmt.Errorf("exact-ID result exceeds --max-records")
			}
			result.Complete, result.StopReason = true, paging.StopComplete
		}
		if rt.Changed("export-output") && !result.Complete {
			return fmt.Errorf("record query stopped at %s; incomplete pages are not exported", result.StopReason)
		}
		return outputRecordQuery(rt, result.Records, recordQueryPayload(result, true))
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
		return recordQueryPartialFailure(rt, window, err)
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
	// The unbounded legacy window has no ledger when the ordinary read
	// completes or satisfies its row limit. New incomplete states stay visible.
	includeOutcome := pageBudget != nil || window.TruncatedWithinPage ||
		(!window.Complete && window.StopReason != paging.StopMaxItems && !exactIDQuery)
	payload := recordQueryPayload(window, includeOutcome)
	data := payload["data"].(map[string]any)
	if pageBudget != nil {
		// Retain the published OPT-01 labels for its original stop states.
		switch window.StopReason {
		case paging.StopComplete:
			data["stopReason"] = "endpoint_exhausted"
		case paging.StopMaxItems:
			data["stopReason"] = "record_limit"
			if pageBudget.remaining == 0 && window.HasMore {
				data["stopReason"] = "page_limit"
			}
		case paging.StopCanceled, paging.StopDeadline:
			data["stopReason"] = "interrupted"
		}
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
		complete := len(missing) == 0 && limit == len(requestedIDs)
		data["complete"] = complete
		if complete {
			data["stopReason"] = string(paging.StopComplete)
		} else {
			data["stopReason"] = string(paging.StopSinglePage)
		}
	}
	return rt.Output(payload)
}

func recordQueryPayload(window recordQueryWindow, includeOutcome bool) map[string]any {
	data := map[string]any{
		"records": window.Records,
		"hasMore": window.HasMore || window.TruncatedWithinPage,
		"page":    window.Pages,
		"size":    len(window.Records),
	}
	if includeOutcome {
		helpers.AddPagingOutcome(data, window.Result)
	}
	if window.TruncatedWithinPage {
		data["truncatedWithinPage"] = true
	} else if window.NextCursor != "" {
		data["nextCursor"] = window.NextCursor
	}
	if window.HasTotalCount {
		data["totalCount"] = window.TotalCount
	}
	return map[string]any{"success": true, "status": "success", "data": data}
}

func recordQueryPartialFailure(rt *shortcut.RuntimeContext, window recordQueryWindow, cause error) error {
	if window.StopReason == paging.StopMissingPagination && recordQueryTraceID.MatchString(window.pageTraceID) {
		// Preserve the existing API error for empty reads and the internal exit code for nonempty reads.
		if typed, ok := cause.(*apperrors.Error); ok {
			withTrace := *typed
			withTrace.ServerDiag.TraceID = window.pageTraceID
			return &withTrace
		}
		return apperrors.NewInternal(cause.Error(), apperrors.WithCause(cause),
			apperrors.WithOperation("aitable.query_records"), apperrors.WithFailureStage("pagination"),
			apperrors.WithReason(string(window.StopReason)), apperrors.WithTraceID(window.pageTraceID))
	}
	if window.Pages == 0 || window.StopReason != paging.StopFetchError {
		return cause
	}
	var typed *apperrors.Error
	if errors.As(cause, &typed) && typed.Details["discard_previous_results"] == true {
		return cause
	}
	return shortcut.PagedReadFailure(rt, cause, recordQueryPayload(window, true))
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
	window, err := queryAllRecordsWithPolicy(rt, params, maxRecords, recordQueryReadPolicy{pageSize: recordQueryServicePageSize})
	if err != nil {
		return nil, err
	}
	return window.Records, nil
}

func queryAllRecordsWithPolicy(rt *shortcut.RuntimeContext, params map[string]any, maxRecords int, policy recordQueryReadPolicy) (recordQueryWindow, error) {
	// Collect one row beyond the cap to distinguish an exact fit from overflow.
	opts := paging.Options{PageLimit: recordQueryMaxPages}
	if maxRecords > 0 {
		opts.MaxItems = maxRecords + 1
	}
	read := readRecordQuery(rt, params, policy, opts, false)
	if len(read.Records) > maxRecords && maxRecords > 0 {
		return recordQueryWindow{}, fmt.Errorf("query matched more than the allowed %d records", maxRecords)
	}
	if err := recordQueryReadError(read.Result, policy); err != nil {
		return read, err
	}
	if read.Complete || (policy.scan && read.StopReason == paging.StopDeadline) {
		return read, nil
	}
	return read, fmt.Errorf("query_records could not establish a complete result: %s", read.StopReason)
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

func cloneAnyMap(input map[string]any) map[string]any {
	out := make(map[string]any, len(input))
	for key, value := range input {
		out[key] = value
	}
	return out
}
