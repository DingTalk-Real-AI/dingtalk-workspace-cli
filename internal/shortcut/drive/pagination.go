// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0

package drive

import (
	"context"
	"fmt"
	"strings"

	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/helpers"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/i18n"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/shortcut"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/shortcut/internal/collabpaging"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/pkg/paging"
)

const (
	listPageSize       = 50
	searchDocsPageSize = 30
	driveLimitItems    = 500
	driveLimitPages    = 20
)

type drivePageOptions struct {
	PageAll        bool
	PageSize       int
	MaxPageSize    int // Only +list and +search-docs opt in to total limits.
	MaxPages       int
	MaxItems       int // Zero means only MaxPages applies, as in +search-docs.
	Cursor         string
	Server         string
	Tool           string
	OutputKey      string
	PageSizeParam  string
	CursorParam    string
	CollectionKeys []string
	Project        func([]any) []map[string]any
}

type drivePageResult struct {
	Business          map[string]any
	EndpointExhausted bool
	NextToken         string
	Pages             int
	Items             int
}

type drivePaginationErrorCursors struct {
	Request string
	Retry   string
}

func drivePageSize(rt *shortcut.RuntimeContext, flag string, fallback int) int {
	if rt.Changed(flag) {
		return rt.Int(flag)
	}
	return fallback
}

func validateDriveLimit(rt *shortcut.RuntimeContext, pageSize int) error {
	upper := driveLimitItems
	if rt.Changed("page-all") {
		upper = pageSize
	}
	if rt.Changed("limit") && (rt.Int("limit") < 1 || rt.Int("limit") > upper) {
		return apperrors.NewValidation(i18n.Tf("--limit 必须是 1 到 %d 之间的整数", upper))
	}
	return nil
}

func validateDriveAutoPagination(rt *shortcut.RuntimeContext) error {
	if !rt.Bool("page-all") {
		if rt.Changed("max-pages") || rt.Changed("max-items") {
			return fmt.Errorf("--max-pages/--max-items 仅与 --page-all 一起使用")
		}
		return nil
	}
	if rt.Int("max-pages") <= 0 {
		return fmt.Errorf("--max-pages 必须大于 0")
	}
	if rt.Int("max-items") <= 0 {
		return fmt.Errorf("--max-items 必须大于 0")
	}
	return nil
}

func driveAutoPaginationConstraints() []shortcut.Constraint {
	return []shortcut.Constraint{{
		Kind:        shortcut.ConstraintCustom,
		Flags:       []string{"page-all", "max-pages", "max-items"},
		Description: "--max-pages/--max-items 仅与 --page-all 一起使用，且必须大于 0",
	}}
}

func collectDrivePages(rt *shortcut.RuntimeContext, base map[string]any, options drivePageOptions) (drivePageResult, error) {
	totalLimit := options.MaxPageSize > 0 && options.PageSize > options.MaxPageSize && !options.PageAll && rt.Changed("limit")
	if totalLimit {
		options.PageAll = true
		options.MaxPages = driveLimitPages
		options.MaxItems = options.PageSize
		options.PageSize = options.MaxPageSize
	}
	if options.MaxPages <= 0 {
		options.MaxPages = 20
	}
	items := make([]map[string]any, 0)
	seenItems := map[string]bool{}
	page := 0
	var lastRequest string
	outcome := paging.FetchAll(rt.Command().Context(), func(ctx context.Context, cursor string) (paging.Page, error) {
		page++
		lastRequest = cursor
		remaining := options.MaxItems - len(items)
		requestPageSize := options.PageSize
		if !totalLimit && options.MaxItems > 0 && requestPageSize > remaining {
			requestPageSize = remaining
		}
		params := cloneDriveMap(base)
		// SearchDocs leaves page size to the server when --limit is absent.
		if requestPageSize > 0 {
			params[options.PageSizeParam] = requestPageSize
		}
		if cursor != "" {
			params[options.CursorParam] = cursor
		}
		data, err := rt.CallMCPReadDataContext(ctx, options.Server, options.Tool, params)
		if err != nil {
			if apperrors.ExitCode(err) == 2 || apperrors.ExitCode(err) == 4 {
				return paging.Page{}, err
			}
			return paging.Page{}, drivePaginationError(options, "page_read_failed", err, page, items, drivePaginationErrorCursors{
				Request: cursor,
				Retry:   cursor,
			})
		}

		rawItems, pageState, err := requireDriveCollection(data, options.Server+"/"+options.Tool, options.CollectionKeys...)
		if err != nil {
			return paging.Page{}, drivePaginationError(options, "invalid_page", err, page, items, drivePaginationErrorCursors{Request: cursor})
		}
		projected := options.Project(rawItems)
		pageItems := make([]map[string]any, 0, len(projected))
		pageSeen := map[string]bool{}
		for _, item := range projected {
			key := drivePageItemKey(item)
			if key != "" && (seenItems[key] || pageSeen[key]) {
				continue
			}
			if key != "" {
				pageSeen[key] = true
			}
			pageItems = append(pageItems, item)
		}
		if !totalLimit && options.MaxItems > 0 && len(pageItems) > remaining {
			return paging.Page{}, drivePaginationError(options, "page_size_exceeded", nil, page, items, drivePaginationErrorCursors{Request: cursor})
		}
		pageHasMore, hasMoreKnown, next := drivePageState(pageState)
		nextCursor := strings.TrimSpace(next)
		if hasMoreKnown && !pageHasMore && nextCursor != "" {
			return paging.Page{}, drivePaginationError(options, "inconsistent_state", nil, page, items, drivePaginationErrorCursors{Request: cursor})
		}

		endpointExhausted := false
		var stop paging.StopReason
		switch {
		case hasMoreKnown && !pageHasMore:
			endpointExhausted = true
		case hasMoreKnown && pageHasMore && nextCursor == "":
			return paging.Page{}, drivePaginationError(options, "missing_next_cursor", nil, page, items, drivePaginationErrorCursors{Request: cursor})
		case nextCursor != "":
		case options.Tool == "search_documents" && len(projected) > 0 && len(projected) >= requestPageSize:
			stop = paging.StopMissingPagination
		case len(projected) == 0 || len(projected) < requestPageSize:
			endpointExhausted = true
		default:
			return paging.Page{}, drivePaginationError(options, "pagination_unproven", nil, page, items, drivePaginationErrorCursors{Request: cursor})
		}

		for _, item := range pageItems {
			if key := drivePageItemKey(item); key != "" {
				seenItems[key] = true
			}
			items = append(items, item)
		}

		return paging.Page{StopReason: stop, RawCount: len(rawItems), Collected: len(pageItems), NextCursor: nextCursor, Exhausted: endpointExhausted}, nil
	}, paging.Options{InitialCursor: strings.TrimSpace(options.Cursor), PageLimit: options.MaxPages, MaxItems: options.MaxItems, SinglePage: !options.PageAll})
	// FetchAll clears the cursor when only part of a page fits. Mirror its
	// accepted count in the typed rows, even on the server's final page.
	data := map[string]any{}
	if outcome.TruncatedWithinPage {
		items = items[:outcome.Items]
		data["hasMore"] = true
		outcome.Warnings = append(outcome.Warnings, i18n.T("已在页内截断，无法安全续查。请去掉 --limit，使用 --page-all 重新查询。"))
	}
	data[options.OutputKey] = items
	switch outcome.StopReason {
	case paging.StopCursorCycle:
		outcome.Err = drivePaginationError(options, "stalled_cursor", nil, page, items, drivePaginationErrorCursors{Request: lastRequest})
	case paging.StopEmptyPages:
		outcome.Err = drivePaginationError(options, "empty_pages", nil, page, items, drivePaginationErrorCursors{})
	}
	outcome.Err = helpers.PagingError(outcome, options.Server+"/"+options.Tool)
	if outcome.Err != nil {
		data["count"] = len(items)
		return drivePageResult{}, collabpaging.Failure(rt, outcome, data)
	}
	helpers.AddPagingOutcome(data, outcome)
	return drivePageResult{Business: data, EndpointExhausted: outcome.Complete, NextToken: outcome.LastCursor, Pages: outcome.Pages, Items: len(items)}, nil
}

func outputDrivePageResult(rt *shortcut.RuntimeContext, result drivePageResult) error {
	if !result.EndpointExhausted && result.NextToken == "" && result.Business["stopReason"] != nil {
		result.Business["count"] = result.Items
		return rt.OutputWithMeta(result.Business, &output.Meta{Count: output.NewCount(result.Items)})
	}
	pagination, err := output.NewPagination(result.EndpointExhausted, result.NextToken)
	if err != nil {
		return fmt.Errorf("drive pagination result is invalid: %w", err)
	}
	pagination.Pages = result.Pages
	pagination.Items = result.Items
	meta := &output.Meta{
		Count:      output.NewCount(result.Items),
		Pagination: pagination,
	}
	// Keep the existing data paths for consumers of the already-unified commands.
	// Both projections derive from the same validated pagination state.
	data := cloneDriveMap(result.Business)
	data["count"] = result.Items
	data["hasMore"] = !result.EndpointExhausted
	if result.NextToken != "" {
		data["nextCursor"] = result.NextToken
	}
	return output.StoreResult(rt.Command().Context(), output.Success(data, output.WithMeta(meta)))
}

func drivePaginationError(options drivePageOptions, reason string, cause error, page int, items []map[string]any, cursors drivePaginationErrorCursors) error {
	message := fmt.Sprintf("%s 分页未完成，已在第 %d 页停止", options.Tool, page)
	if cause != nil {
		message += ": " + cause.Error()
	}
	details := map[string]any{
		"status":          "partial_success",
		"complete":        false,
		"reason":          reason,
		"page":            page,
		"count":           len(items),
		options.OutputKey: items,
	}
	if cursors.Request != "" {
		details["requestCursor"] = cursors.Request
	}
	actions := []string{"缩小查询范围后重新执行"}
	if cursors.Retry != "" {
		details["retryCursor"] = cursors.Retry
		actions = append([]string{"使用 retryCursor 重试当前页"}, actions...)
	}
	return apperrors.NewAPI(
		message,
		apperrors.WithOperation(options.Server+"/"+options.Tool),
		apperrors.WithReason("drive_pagination_"+reason),
		apperrors.WithFailureStage("pagination"),
		apperrors.WithExecutionStarted(true),
		apperrors.WithRetryable(cause != nil),
		apperrors.WithActions(actions...),
		apperrors.WithDetails(details),
		apperrors.WithCause(cause),
	)
}

func cloneDriveMap(source map[string]any) map[string]any {
	out := make(map[string]any, len(source)+2)
	for key, value := range source {
		out[key] = value
	}
	return out
}

func drivePageItemKey(item map[string]any) string {
	for _, key := range []string{"nodeId", "dentryId", "id", "docUrl", "url"} {
		if value, ok := item[key].(string); ok && strings.TrimSpace(value) != "" {
			return key + ":" + strings.TrimSpace(value)
		}
	}
	return ""
}

func drivePageState(data map[string]any) (bool, bool, string) {
	hasMore, known := boolField(data, "hasMore", "has_more")
	next := firstString(data, "nextCursor", "nextToken", "nextPageToken", "next_page_token")
	return hasMore, known, next
}
