// Copyright 2026 Alibaba Group
// SPDX-License-Identifier: Apache-2.0

package paging

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"testing/synctest"
	"time"

	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
)

// stubFetcher 用一个预设的 page 序列模拟翻页响应。
type stubFetcher struct {
	pages     []Page
	pageErr   map[int]error // 第几次调用要返回 err（从 0 开始）
	calls     int
	lastInput string
}

func (s *stubFetcher) Fetch(ctx context.Context, cursor string) (Page, error) {
	s.lastInput = cursor
	idx := s.calls
	s.calls++
	if err, ok := s.pageErr[idx]; ok {
		return Page{}, err
	}
	if idx >= len(s.pages) {
		// 模拟服务端没数据：空 page + 空 cursor
		return Page{}, nil
	}
	return s.pages[idx], nil
}

func TestCrossPlatformCoverageFetchAllSinglePage(t *testing.T) {
	s := &stubFetcher{
		pages: []Page{
			{Records: []any{"a", "b", "c"}, Exhausted: true},
		},
	}
	got := FetchAll(context.Background(), s.Fetch, Options{InterPageDelay: 1 * time.Millisecond})
	if got.HasMore || !got.Complete || got.StopReason != StopComplete || got.Pages != 1 || got.Attempts != 1 || len(got.Records) != 3 {
		t.Fatalf("single page: got=%+v", got)
	}
}

func TestCrossPlatformCoverageFetchAllMultiPage(t *testing.T) {
	s := &stubFetcher{
		pages: []Page{
			{Records: []any{1, 2}, NextCursor: "c1"},
			{Records: []any{3, 4}, NextCursor: "c2"},
			{Records: []any{5}, Exhausted: true},
		},
	}
	got := FetchAll(context.Background(), s.Fetch, Options{InterPageDelay: 1 * time.Millisecond})
	if got.HasMore || !got.Complete || got.Pages != 3 || got.Attempts != 3 || len(got.Records) != 5 {
		t.Fatalf("multi page: got=%+v", got)
	}
}

func TestCrossPlatformCoverageFetchAllCompletesOnSuccessfulEmptyTrailingPage(t *testing.T) {
	s := &stubFetcher{
		pages: []Page{
			{Records: []any{1, 2}, NextCursor: "after-full-page"},
			{Records: []any{}, Exhausted: true},
		},
	}
	got := FetchAll(context.Background(), s.Fetch, Options{InterPageDelay: time.Millisecond})
	if got.HasMore || !got.Complete || got.Partial || got.StopReason != StopComplete {
		t.Fatalf("successful empty trailing page completion: got=%+v", got)
	}
	if got.Pages != 2 || got.Attempts != 2 || len(got.Records) != 2 || s.calls != 2 {
		t.Fatalf("successful empty trailing page progress: got=%+v calls=%d", got, s.calls)
	}
}

func TestCrossPlatformCoverageFetchAllContinuesPastSuccessfulEmptyPageWithCursor(t *testing.T) {
	s := &stubFetcher{
		pages: []Page{
			{Records: []any{1}, NextCursor: "c1"},
			{Records: []any{}, NextCursor: "c2"},
			{Records: []any{2}, Exhausted: true},
		},
	}
	got := FetchAll(context.Background(), s.Fetch, Options{InterPageDelay: time.Millisecond})
	if got.HasMore || !got.Complete || got.Partial || got.StopReason != StopComplete {
		t.Fatalf("successful empty middle page completion: got=%+v", got)
	}
	if got.Pages != 3 || got.Attempts != 3 || len(got.Records) != 2 || s.calls != 3 {
		t.Fatalf("successful empty middle page progress: got=%+v calls=%d", got, s.calls)
	}
}

func TestCrossPlatformCoverageFetchAllPageLimit(t *testing.T) {
	s := &stubFetcher{
		pages: []Page{
			{Records: []any{1}, NextCursor: "c1"},
			{Records: []any{2}, NextCursor: "c2"},
			{Records: []any{3}, NextCursor: "c3"},
			{Records: []any{4}, NextCursor: "c4"},
		},
	}
	got := FetchAll(context.Background(), s.Fetch, Options{
		PageLimit:      2,
		InterPageDelay: 1 * time.Millisecond,
	})
	if !got.HasMore || got.Pages != 2 || got.LastCursor != "c2" {
		t.Fatalf("page limit: got=%+v", got)
	}
	if !errors.Is(got.Err, ErrPageLimitReached) {
		t.Fatalf("expected ErrPageLimitReached, got %v", got.Err)
	}
	if len(got.Records) != 2 {
		t.Fatalf("page limit records: got=%v", got.Records)
	}
	if got.Complete || got.Partial || got.StopReason != StopPageLimit {
		t.Fatalf("page limit completeness: got=%+v", got)
	}
}

func TestCrossPlatformCoverageFetchAllMidErrorPartial(t *testing.T) {
	upstreamErr := errors.New("502 bad gateway")
	s := &stubFetcher{
		pages: []Page{
			{Records: []any{1}, NextCursor: "c1"},
		},
		pageErr: map[int]error{1: upstreamErr}, // 第二次调用挂
	}
	got := FetchAll(context.Background(), s.Fetch, Options{InterPageDelay: 1 * time.Millisecond})
	if !got.Partial || !errors.Is(got.Err, upstreamErr) {
		t.Fatalf("partial: got=%+v", got)
	}
	if len(got.Records) != 1 || got.LastCursor != "c1" {
		t.Fatalf("partial preserves data + cursor: got=%+v", got)
	}
	if !got.HasMore {
		t.Fatalf("partial should signal HasMore=true so caller can retry")
	}
	if got.Pages != 1 || got.Attempts != 2 || got.StopReason != StopFetchError {
		t.Fatalf("partial counters: got=%+v", got)
	}
}

func TestCrossPlatformCoverageFetchAllInitialCursorResume(t *testing.T) {
	s := &stubFetcher{
		pages: []Page{
			{Records: []any{"resumed"}, Exhausted: true},
		},
	}
	got := FetchAll(context.Background(), s.Fetch, Options{InitialCursor: "saved-from-last-time"})
	if s.lastInput != "saved-from-last-time" {
		t.Fatalf("InitialCursor not propagated: got %q", s.lastInput)
	}
	if len(got.Records) != 1 || got.HasMore {
		t.Fatalf("resume: got=%+v", got)
	}
}

func TestCrossPlatformCoverageFetchAllContextCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel() // 立即取消
	s := &stubFetcher{pages: []Page{{Records: []any{1}, NextCursor: "c1"}}}
	got := FetchAll(ctx, s.Fetch, Options{InterPageDelay: 1 * time.Millisecond})
	if !errors.Is(got.Err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", got.Err)
	}
	if !got.Partial {
		t.Fatalf("partial on cancel: got=%+v", got)
	}
}

func TestCrossPlatformCoverageFetchAllUnlimitedPageLimit(t *testing.T) {
	// 无限分页必须由哨兵值显式选择；用超过默认安全阀的页数证明它生效。
	pages := make([]Page, DefaultPageLimit+1)
	for i := range pages {
		next := ""
		if i < len(pages)-1 {
			next = "c" + string(rune('0'+i))
		}
		pages[i] = Page{Records: []any{i}, NextCursor: next, Exhausted: next == ""}
	}
	s := &stubFetcher{pages: pages}
	got := FetchAll(context.Background(), s.Fetch, Options{
		PageLimit:      UnlimitedPageLimit,
		InterPageDelay: 1 * time.Millisecond,
	})
	if got.HasMore || !got.Complete || got.Pages != len(pages) || len(got.Records) != len(pages) {
		t.Fatalf("unlimited: got=%+v", got)
	}
}

func TestCrossPlatformCoverageFetchAllZeroValueUsesDefaultPageLimit(t *testing.T) {
	pages := make([]Page, DefaultPageLimit+1)
	for i := range pages {
		pages[i] = Page{Records: []any{i}, NextCursor: fmt.Sprintf("cursor-%d", i+1)}
	}
	s := &stubFetcher{pages: pages}
	got := FetchAll(context.Background(), s.Fetch, Options{InterPageDelay: time.Nanosecond})
	if got.Pages != DefaultPageLimit || got.Attempts != DefaultPageLimit || len(got.Records) != DefaultPageLimit {
		t.Fatalf("zero-value page limit = %+v", got)
	}
	if !got.HasMore || got.Complete || got.Partial || got.StopReason != StopPageLimit || !errors.Is(got.Err, ErrPageLimitReached) {
		t.Fatalf("zero-value safety result = %+v", got)
	}
	if s.calls != DefaultPageLimit {
		t.Fatalf("zero-value fetch calls = %d, want %d", s.calls, DefaultPageLimit)
	}
}

func TestCrossPlatformCoverageFetchAllUnsupportedNegativeUsesDefaultPageLimit(t *testing.T) {
	calls := 0
	got := FetchAll(context.Background(), func(context.Context, string) (Page, error) {
		calls++
		return Page{Records: []any{calls}, NextCursor: fmt.Sprintf("cursor-%d", calls)}, nil
	}, Options{PageLimit: -2, InterPageDelay: time.Nanosecond})
	if calls != DefaultPageLimit || got.StopReason != StopPageLimit {
		t.Fatalf("unsupported negative page limit = %+v calls:%d", got, calls)
	}
}

func TestCrossPlatformCoverageFetchAllPreservesServerTotalCount(t *testing.T) {
	total := 123
	s := &stubFetcher{pages: []Page{{Records: []any{1, 2}, TotalCount: &total}}}
	got := FetchAll(context.Background(), s.Fetch, Options{InterPageDelay: time.Millisecond})
	if got.TotalCount == nil || *got.TotalCount != total {
		t.Fatalf("server total count lost: got=%+v", got)
	}
}

func TestCrossPlatformCoverageFetchAllStopsOnCursorCycle(t *testing.T) {
	s := &stubFetcher{pages: []Page{
		{Records: []any{1}, NextCursor: "c1"},
		{Records: []any{2}, NextCursor: "c1"},
	}}
	got := FetchAll(context.Background(), s.Fetch, Options{InterPageDelay: time.Millisecond})
	if !got.Partial || got.Complete || got.StopReason != StopCursorCycle || !errors.Is(got.Err, ErrCursorCycle) {
		t.Fatalf("cursor cycle: got=%+v", got)
	}
	if got.Pages != 2 || got.Attempts != 2 || got.LastCursor != "" || got.HasMore || len(got.Records) != 2 {
		t.Fatalf("cursor cycle progress: got=%+v", got)
	}
}

func TestCrossPlatformCoverageFetchAllCancellationDuringDelay(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	calls := 0
	got := FetchAll(ctx, func(context.Context, string) (Page, error) {
		calls++
		time.AfterFunc(10*time.Millisecond, cancel)
		return Page{Records: []any{"first"}, NextCursor: "next"}, nil
	}, Options{InterPageDelay: time.Second})
	if calls != 1 || got.StopReason != StopCanceled || !errors.Is(got.Err, context.Canceled) || got.LastCursor != "next" {
		t.Fatalf("delay cancellation = %+v calls:%d", got, calls)
	}
}

func TestCrossPlatformCoverageFetchAllStopsOnPriorCursorCycle(t *testing.T) {
	s := &stubFetcher{pages: []Page{
		{Records: []any{1}, NextCursor: "c1"},
		{Records: []any{2}, NextCursor: "c2"},
		{Records: []any{3}, NextCursor: "c1"},
	}}
	got := FetchAll(context.Background(), s.Fetch, Options{InterPageDelay: time.Millisecond})
	if got.StopReason != StopCursorCycle || got.Pages != 3 || got.LastCursor != "" || !errors.Is(got.Err, ErrCursorCycle) {
		t.Fatalf("prior cursor cycle = %+v", got)
	}
}

func TestCrossPlatformCoverageFetchAllEvidenceAndBounds(t *testing.T) {
	tests := []struct {
		name    string
		options Options
		pages   []Page
		reason  StopReason
		cursor  string
		items   int
		empty   bool
		trimmed bool
	}{
		{"first page only", Options{SinglePage: true}, []Page{{Records: []any{1}, NextCursor: "next"}}, StopSinglePage, "next", 1, false, false},
		{"empty bounded page with continuation", Options{SinglePage: true}, []Page{{NextCursor: "next"}}, StopSinglePage, "next", 0, false, false},
		{"exact fit", Options{MaxItems: 1}, []Page{{Records: []any{1}, NextCursor: "next"}}, StopMaxItems, "next", 1, false, false},
		{"trim suffix", Options{MaxItems: 1}, []Page{{Records: []any{1, 2}, NextCursor: "skip"}}, StopMaxItems, "", 1, false, true},
		{"trim grouped", Options{MaxItems: 1}, []Page{{Collected: 2, Exhausted: true}}, StopMaxItems, "", 1, false, true},
		{"contradictory evidence", Options{}, []Page{{Exhausted: true, NextCursor: "next"}}, StopInvalidPagination, "", 0, true, false},
		{"no evidence", Options{}, []Page{{}}, StopMissingPagination, "", 0, true, false},
		{"missing handle", Options{}, []Page{{StopReason: StopMissingCursor}}, StopMissingCursor, "", 0, true, false},
		{"bad items", Options{}, []Page{{RawCount: 2, StopReason: StopBadItems, Warnings: []string{"unreadable items"}}}, StopBadItems, "", 0, false, false},
		{"duplicate page", Options{}, []Page{{Records: []any{1}, NextCursor: "c1", Fingerprint: "same"}, {Records: []any{1}, NextCursor: "c2", Fingerprint: "same"}}, StopDuplicatePage, "", 1, false, false},
		{"changing cursor without rows", Options{}, []Page{{NextCursor: "a"}, {NextCursor: "b"}, {NextCursor: "c"}}, StopEmptyPages, "", 0, true, false},
		{"rows filtered locally", Options{}, []Page{{NextCursor: "a", RawCount: 1}, {NextCursor: "b", RawCount: 1}, {NextCursor: "c", RawCount: 1}, {Exhausted: true}}, StopComplete, "", 0, false, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			stub := &stubFetcher{pages: tc.pages}
			result := FetchAll(context.Background(), stub.Fetch, tc.options)
			if stub.calls != len(tc.pages) || result.StopReason != tc.reason || result.LastCursor != tc.cursor ||
				result.Items != tc.items || result.EmptyUnproven() != tc.empty || result.TruncatedWithinPage != tc.trimmed {
				t.Fatalf("calls=%d result=%+v", stub.calls, result)
			}
			if tc.reason != StopComplete && tc.reason != StopSinglePage && len(result.Warnings) == 0 {
				t.Fatal("missing warning")
			}
		})
	}
}

func TestCrossPlatformCoverageFetchAllReservesTimeForOutput(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 350*time.Millisecond)
	defer cancel()
	parentDeadline, _ := ctx.Deadline()
	result := FetchAll(ctx, func(requestCtx context.Context, cursor string) (Page, error) {
		if cursor == "" {
			return Page{Records: []any{"first-page"}, NextCursor: "resume"}, nil
		}
		deadline, _ := requestCtx.Deadline()
		if !deadline.Before(parentDeadline) {
			t.Fatalf("request deadline %v must precede output deadline %v", deadline, parentDeadline)
		}
		<-requestCtx.Done()
		return Page{}, requestCtx.Err()
	}, Options{})
	if result.StopReason != StopDeadline || result.Pages != 1 || result.Attempts != 2 ||
		result.LastCursor != "resume" || result.Complete || !errors.Is(result.Err, context.DeadlineExceeded) {
		t.Fatalf("soft landing = %+v", result)
	}

	ctx, cancel = context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	result = FetchAll(ctx, func(context.Context, string) (Page, error) {
		t.Fatal("an expired budget attempted a page")
		return Page{}, nil
	}, Options{})
	if result.StopReason != StopDeadline || result.Pages != 0 || result.Attempts != 0 {
		t.Fatalf("expired before first page: %+v", result)
	}
}

func TestCrossPlatformCoverageZeroInterPageDelay(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 180*time.Millisecond)
	defer cancel()
	stub := &stubFetcher{pages: []Page{
		{Records: []any{"first"}, NextCursor: "next"},
		{Records: []any{"last"}, Exhausted: true},
	}}
	if result := FetchAll(ctx, stub.Fetch, Options{}); !result.Complete || stub.calls != 2 {
		t.Fatalf("zero pacing did not allow the next page: %+v", result)
	}
}

func TestCrossPlatformCoverageFetchAllPreservesAdapterFailure(t *testing.T) {
	cause := errors.New("invalid page payload")
	stub := &stubFetcher{pages: []Page{{Records: []any{1}, NextCursor: "b"}}}
	var ctx context.Context
	result := FetchAll(ctx, func(ctx context.Context, cursor string) (Page, error) {
		if cursor == "b" {
			return Page{StopReason: StopBadItems}, cause
		}
		return stub.Fetch(ctx, cursor)
	}, Options{})
	if !errors.Is(result.Err, cause) || result.StopReason != StopBadItems ||
		result.Pages != 1 || result.Attempts != 2 || result.LastCursor != "" {
		t.Fatalf("read with rejected page = %+v", result)
	}
}

func TestCrossPlatformCoverageFetchAllCancellationKeepsInFlightCause(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	cause := errors.New("transport interrupted")
	result := FetchAll(ctx, func(context.Context, string) (Page, error) {
		cancel()
		return Page{}, cause
	}, Options{})
	if result.StopReason != StopCanceled || result.Pages != 0 || !errors.Is(result.Err, context.Canceled) || !errors.Is(result.Err, cause) {
		t.Fatalf("read cancellation lost diagnostics: %+v", result)
	}
}

func TestCrossPlatformCoverageFetchAllDeadlineDuringFailure(t *testing.T) {
	for _, tc := range []struct {
		name   string
		cause  error
		exit   int
		reason StopReason
	}{
		{"401", apperrors.NewAuth("HTTP 401"), 2, StopFetchError},
		{"PAT", &apperrors.PATError{RawJSON: `{"code":"PAT_NO_PERMISSION"}`}, 4, StopFetchError},
		{"429", apperrors.NewAPI("HTTP 429", apperrors.WithRetryAfterSeconds(17)), 1, StopFetchError},
		{"adapter", apperrors.NewAPI("bad rows"), 1, StopBadItems},
		{"budget", fmt.Errorf("read: %w", context.DeadlineExceeded), 0, StopDeadline},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithTimeout(context.Background(), time.Second)
				defer cancel()
				r := FetchAll(ctx, func(ctx context.Context, cursor string) (Page, error) {
					if cursor == "" {
						return Page{Records: []any{1}, NextCursor: "c2"}, nil
					}
					<-ctx.Done()
					if tc.reason == StopBadItems {
						return Page{StopReason: StopBadItems}, tc.cause
					}
					return Page{}, tc.cause
				}, Options{})
				if r.Err != tc.cause || r.StopReason != tc.reason || r.Pages != 1 || r.Items != 1 ||
					r.FailurePage() != 2 || (tc.exit != 0 && apperrors.ExitCode(r.Err) != tc.exit) {
					t.Fatalf("lost page or original cause: %+v", r)
				}
				var typed *apperrors.Error
				if tc.name == "429" && (!errors.As(r.Err, &typed) || typed.RetryAfterSeconds == nil || *typed.RetryAfterSeconds != 17) {
					t.Fatalf("lost rate limit: %#v", r.Err)
				}
			})
		})
	}
	clientTimeout := fmt.Errorf("client: %w", context.DeadlineExceeded)
	r := FetchAll(context.Background(), func(context.Context, string) (Page, error) {
		return Page{}, clientTimeout
	}, Options{})
	if r.StopReason != StopFetchError || r.Err != clientTimeout {
		t.Fatalf("single RPC timeout exhausted the read budget: %+v", r)
	}
}

func TestCrossPlatformCoveragePagingFailurePage(t *testing.T) {
	for _, reason := range []StopReason{StopMissingCursor, StopMissingPagination, StopEmptyPages, StopCursorCycle} {
		r := Result{Attempts: 1, Pages: 1, StopReason: reason}
		if r.FailurePage() != 1 {
			t.Fatalf("response defect on page one: %+v", r)
		}
	}
	for _, reason := range []StopReason{StopPageLimit, StopCanceled, StopDeadline} {
		r := Result{Attempts: 1, Pages: 1, StopReason: reason}
		if r.FailurePage() != 2 {
			t.Fatalf("stopped between pages: %+v", r)
		}
	}
}
