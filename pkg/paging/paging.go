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

// Package paging collects bounded pages and records the evidence for stopping.
package paging

import (
	"context"
	"errors"
	"time"
)

// Page contains the projected records and the service's pagination evidence.
// An empty NextCursor alone does not establish exhaustion.
type Page struct {
	Records    []any
	NextCursor string
	Exhausted  bool
	StopReason StopReason
	TotalCount *int
	Warnings   []string

	// RawCount includes rows removed by filtering or deduplication.
	RawCount int
	// Collected counts items stored by an adapter with its own aggregation,
	// such as messages grouped under their conversations. Leave Records nil
	// when using Collected. The adapter trims its output when asked.
	Collected int
	// Fingerprint optionally identifies a stable page before projection.
	Fingerprint string
}

// Fetcher reads one page. The empty cursor denotes the first request.
type Fetcher func(context.Context, string) (Page, error)

type Options struct {
	// PageLimit defaults to DefaultPageLimit. UnlimitedPageLimit disables it.
	PageLimit int
	// MaxItems bounds projected items. Zero leaves the item count unbounded.
	MaxItems int
	// SinglePage stops after the first successful request.
	SinglePage bool
	// InterPageDelay is an explicit pause between requests. Zero skips it.
	InterPageDelay time.Duration
	InitialCursor  string
}

const (
	UnlimitedPageLimit    = -1
	DefaultPageLimit      = 50
	DefaultInterPageDelay = 200 * time.Millisecond
	maxConsecutiveEmpty   = 3
	maxDeadlineReserve    = 100 * time.Millisecond
)

type StopReason string

const (
	StopComplete          StopReason = "complete"
	StopSinglePage        StopReason = "single_page"
	StopMaxItems          StopReason = "max_items"
	StopPageLimit         StopReason = "page_limit"
	StopDeadline          StopReason = "deadline"
	StopCanceled          StopReason = "canceled"
	StopFetchError        StopReason = "fetch_error"
	StopMissingPagination StopReason = "missing_pagination"
	StopMissingCursor     StopReason = "missing_cursor"
	StopInvalidPagination StopReason = "invalid_pagination"
	StopCursorCycle       StopReason = "cursor_cycle"
	StopDuplicatePage     StopReason = "duplicate_page"
	StopEmptyPages        StopReason = "empty_pages"
	StopBadItems          StopReason = "bad_items"
)

// Result records the accepted pages. Attempts includes a failed request.
// LastCursor is set only when the query can safely resume from that cursor.
type Result struct {
	Records             []any
	RawCount            int
	Items               int
	HasMore             bool
	LastCursor          string
	Pages               int
	Attempts            int
	Complete            bool
	Partial             bool
	TruncatedWithinPage bool
	StopReason          StopReason
	TotalCount          *int
	Warnings            []string
	Err                 error
}

// EmptyUnproven reports a read that saw no source rows and lacks valid
// evidence of exhaustion.
func (r Result) EmptyUnproven() bool {
	return r.RawCount == 0 && r.responseDefect()
}

func (r Result) responseDefect() bool {
	switch r.StopReason {
	case StopMissingPagination, StopInvalidPagination, StopMissingCursor, StopCursorCycle, StopDuplicatePage, StopEmptyPages, StopBadItems:
		return true
	default:
		return false
	}
}

func (r Result) stop(reason StopReason, cursor string, err error) Result {
	r.StopReason, r.LastCursor, r.Err = reason, cursor, err
	r.Complete = reason == StopComplete
	r.HasMore = cursor != ""
	r.Partial = reason == StopFetchError || reason == StopCanceled || reason == StopCursorCycle
	if !r.Complete && reason != StopSinglePage {
		r.Warnings = append(r.Warnings, "分页未完成（"+string(reason)+"）")
	}
	return r
}

// FailurePage identifies the rejected response or the next attempted page.
// Evidence checks can fail after the current page has already been counted.
func (r Result) FailurePage() int {
	if r.Pages > 0 && r.Attempts == r.Pages && r.responseDefect() {
		return r.Pages
	}
	return r.Pages + 1
}

func (r Result) contextStop(ctx context.Context, cursor string, err error) Result {
	if errors.Is(ctx.Err(), context.Canceled) || errors.Is(err, context.Canceled) {
		if !errors.Is(err, context.Canceled) {
			err = errors.Join(err, context.Canceled)
		}
		return r.stop(StopCanceled, cursor, err)
	}
	return r.stop(StopDeadline, cursor, err)
}

// FetchAll follows the service's continuation while preserving accepted pages
// when the read encounters a bound, a timeout, or an error.
func FetchAll(ctx context.Context, fetcher Fetcher, opts Options) Result {
	if ctx == nil {
		ctx = context.Background()
	}
	pageLimit := opts.PageLimit
	switch {
	case pageLimit == UnlimitedPageLimit:
		pageLimit = 0
	case pageLimit <= 0:
		pageLimit = DefaultPageLimit
	}

	requestCtx := ctx
	if deadline, ok := ctx.Deadline(); ok {
		// Keep part of the caller's budget available for projecting and writing
		// the result. A short overall timeout gets a proportionally smaller reserve.
		reserve := min(maxDeadlineReserve, max(0, time.Until(deadline)/10))
		var cancel context.CancelFunc
		requestCtx, cancel = context.WithDeadline(ctx, deadline.Add(-reserve))
		defer cancel()
	}

	result := Result{Records: []any{}}
	cursor := opts.InitialCursor
	seenCursors := map[string]bool{cursor: cursor != ""}
	seenPages := map[string]bool{}
	emptyPages := 0
	for {
		if requestCtx.Err() != nil || (result.Pages > 0 && !waitForNextPage(requestCtx, opts.InterPageDelay)) {
			return result.contextStop(ctx, cursor, requestCtx.Err())
		}

		page, err := fetcher(requestCtx, cursor)
		result.Attempts++
		if err != nil {
			// An RPC can return a classified failure as the budget expires.
			// A wrapped client timeout alone does not exhaust the whole read.
			ctxErr := requestCtx.Err()
			if ctxErr == context.Canceled || errors.Is(err, context.Canceled) ||
				(errors.Is(err, context.DeadlineExceeded) && (ctxErr != nil || err == context.DeadlineExceeded)) {
				return result.contextStop(requestCtx, cursor, err)
			}
			if page.StopReason != "" {
				return result.stop(page.StopReason, "", err)
			}
			return result.stop(StopFetchError, cursor, err)
		}
		result.Pages++
		if page.TotalCount != nil && result.TotalCount == nil {
			total := *page.TotalCount
			result.TotalCount = &total
		}
		result.Warnings = append(result.Warnings, page.Warnings...)
		visible := max(page.Collected, len(page.Records))
		raw := max(page.RawCount, visible)
		result.RawCount += raw
		if raw == 0 {
			emptyPages++
		} else {
			emptyPages = 0
		}
		if page.Fingerprint != "" {
			if seenPages[page.Fingerprint] {
				return result.stop(StopDuplicatePage, "", nil)
			}
			seenPages[page.Fingerprint] = true
		}
		if remaining := opts.MaxItems - result.Items; opts.MaxItems > 0 && visible > remaining {
			result.Records = append(result.Records, page.Records[:min(remaining, len(page.Records))]...)
			result.Items += remaining
			result.TruncatedWithinPage = true
			return result.stop(StopMaxItems, "", nil)
		}
		result.Records = append(result.Records, page.Records...)
		result.Items += visible

		next := page.NextCursor
		switch {
		case page.Exhausted && next != "":
			return result.stop(StopInvalidPagination, "", nil)
		case page.StopReason != "":
			return result.stop(page.StopReason, "", nil)
		case page.Exhausted:
			return result.stop(StopComplete, "", nil)
		case next == "":
			return result.stop(StopMissingPagination, "", nil)
		case seenCursors[next]:
			return result.stop(StopCursorCycle, "", ErrCursorCycle)
		case emptyPages >= maxConsecutiveEmpty:
			return result.stop(StopEmptyPages, "", nil)
		case opts.MaxItems > 0 && result.Items == opts.MaxItems:
			return result.stop(StopMaxItems, next, nil)
		case opts.SinglePage:
			return result.stop(StopSinglePage, next, nil)
		case pageLimit > 0 && result.Pages >= pageLimit:
			return result.stop(StopPageLimit, next, ErrPageLimitReached)
		}
		seenCursors[next] = true
		cursor = next
	}
}

func waitForNextPage(ctx context.Context, delay time.Duration) bool {
	if delay <= 0 {
		return ctx.Err() == nil
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
	case <-timer.C:
	}
	return ctx.Err() == nil
}

var ErrPageLimitReached = errors.New("paging: page-limit reached, more data available via LastCursor")
var ErrCursorCycle = errors.New("paging: next cursor stalled or formed a cycle")
