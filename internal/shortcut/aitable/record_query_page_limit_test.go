// Copyright 2026 Alibaba Group
// SPDX-License-Identifier: Apache-2.0

package aitable

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"

	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
)

func TestCrossPlatformCoverageRecordQueryPageLimitCLI(t *testing.T) {
	for _, tc := range []struct {
		name        string
		flags       []string
		start       int
		pages       int
		emptyLast   bool
		cancelAfter int
		next        string
		reason      string
	}{
		{name: "two_pages", flags: []string{"--page-limit", "2"}, pages: 2, next: "c2", reason: "page_limit"},
		{name: "interrupted_after_first_page", flags: []string{"--page-limit", "5"}, pages: 1, cancelAfter: 1, next: "c1", reason: "interrupted"},
		{name: "interrupted_after_second_page", flags: []string{"--page-limit", "5"}, pages: 2, cancelAfter: 2, next: "c2", reason: "interrupted"},
		{name: "resume", flags: []string{"--page-limit", "3", "--cursor", "c2"}, start: 2, pages: 3, reason: "endpoint_exhausted"},
		{name: "enough_budget", flags: []string{"--page-limit", "5"}, pages: 5, reason: "endpoint_exhausted"},
		{name: "empty_terminal", flags: []string{"--page-limit", "5"}, pages: 5, emptyLast: true, reason: "endpoint_exhausted"},
		{name: "legacy", pages: 5},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			caller := &upsertByKeyCaller{callFn: func(index int, _, tool string, args map[string]any) (string, error) {
				before := tc.start + index
				wantCursor := ""
				if before > 0 {
					wantCursor = fmt.Sprintf("c%d", before)
				}
				if got, _ := args["cursor"].(string); tool != "query_records" || got != wantCursor {
					t.Fatalf("request %d: %s %#v, expected cursor %q", index, tool, args, wantCursor)
				}
				if index+1 == tc.cancelAfter {
					cancel()
				}
				if before == 4 {
					if tc.emptyLast {
						return `{"data":{"records":[],"hasMore":false}}`, nil
					}
					return `{"data":{"records":[{"recordId":"r5"}],"hasMore":false}}`, nil
				}
				return fmt.Sprintf(`{"data":{"records":[{"recordId":"r%d"}],"nextCursor":"c%d"}}`, before+1, before+1), nil
			}}
			payload, err := runRecordQueryShortcutCLIContext(t, ctx, caller, 100, tc.flags...)
			if err != nil || len(caller.calls) != tc.pages || responseCursor(payload) != tc.next || responseHasMore(payload) != (tc.next != "") {
				t.Fatalf("argv=%v payload=%#v calls=%d exit=%d err=%v", tc.flags, payload, len(caller.calls), apperrors.ExitCode(err), err)
			}
			rows, _ := findRecords(payload)
			var got, want []string
			for _, row := range rows {
				got = append(got, recordID(row))
			}
			for i := tc.start + 1; i <= tc.start+tc.pages; i++ {
				if i != 5 || !tc.emptyLast {
					want = append(want, fmt.Sprintf("r%d", i))
				}
			}
			data := payload["data"].(map[string]any)
			if !slices.Equal(got, want) || (tc.reason != "" && (data["stopReason"] != tc.reason || data["pageRequests"] != float64(tc.pages))) {
				t.Fatalf("got %v, want %v, data=%#v", got, want, data)
			}
			if tc.reason == "" && (data["stopReason"] != nil || data["pageRequests"] != nil) {
				t.Fatalf("legacy response changed: %#v", data)
			}
		})
	}
}

func TestCrossPlatformCoverageRecordQueryPageLimitCanceledBeforeRead(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	caller := &upsertByKeyCaller{}
	payload, err := runRecordQueryShortcutCLIContext(t, ctx, caller, 100, "--page-limit", "2")
	var typed *apperrors.Error
	if payload != nil || len(caller.calls) != 0 || !errors.As(err, &typed) || typed.Reason != "record_query_interrupted" {
		t.Fatalf("payload=%#v calls=%d exit=%d err=%v", payload, len(caller.calls), apperrors.ExitCode(err), err)
	}
}

func TestCrossPlatformCoverageRecordQueryPageLimitRejectsInvalidCLI(t *testing.T) {
	for _, args := range [][]string{
		{"--page-limit", "0"}, {"--page-limit", "-1"}, {"--page-limit", "bad"},
		{"--page-limit", "2", "--all"}, {"--page-limit", "2", "--record-ids", "r1"},
	} {
		t.Run(fmt.Sprint(args), func(t *testing.T) {
			caller := &upsertByKeyCaller{}
			payload, err := runRecordQueryShortcutCLI(t, caller, 100, args...)
			if apperrors.ExitCode(err) != apperrors.ExitCodeValidation || len(caller.calls) != 0 {
				t.Fatalf("argv=%v payload=%#v calls=%d err=%v", args, payload, len(caller.calls), err)
			}
		})
	}
}

func TestCrossPlatformCoverageRecordQueryPageBudgetRecoveryCLI(t *testing.T) {
	for _, tc := range []struct {
		name       string
		budget     string
		lastPage   string
		firstError error
		wantCalls  int
		wantReason string
		fail       bool
	}{
		{name: "fallback_uses_last_request", budget: "2", lastPage: recordQueryLegacyEmptyFixture, wantCalls: 2, wantReason: "page_limit"},
		{name: "timeout_fallback_uses_last_request", budget: "2", firstError: queryTransportTimeout("request_timeout"), wantCalls: 2, wantReason: "page_limit"},
		{name: "no_budget_for_fallback", budget: "1", lastPage: recordQueryLegacyEmptyFixture, wantCalls: 1, fail: true},
		{name: "guard_cursor", budget: "2", lastPage: `{"data":{"records":[{"recordId":"old"}],"nextCursor":"error-v1:INVALID_CURSOR"}}`, wantCalls: 1, fail: true},
		{name: "record_limit", budget: "2", lastPage: `{"data":{"records":[{"recordId":"r1"}],"nextCursor":"next"}}`, wantCalls: 1, wantReason: "record_limit"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			caller := &upsertByKeyCaller{steps: []upsertByKeyStep{
				{text: tc.lastPage, err: tc.firstError},
				{text: `{"data":{"records":[{"recordId":"r1"}],"nextCursor":"after-fallback"}}`},
			}}
			limit := 100
			if tc.wantReason == "record_limit" {
				limit = 1
			}
			payload, err := runRecordQueryShortcutCLI(t, caller, limit, "--page-limit", tc.budget, "--cursor", "start")
			if len(caller.calls) != tc.wantCalls || (err != nil) != tc.fail {
				t.Fatalf("payload=%#v calls=%d err=%v", payload, len(caller.calls), err)
			}
			if tc.fail {
				if payload != nil && responseCursor(payload) != "" {
					t.Fatalf("failed page published continuation: %#v", payload)
				}
				return
			}
			data := payload["data"].(map[string]any)
			if data["stopReason"] != tc.wantReason || data["pageRequests"] != float64(tc.wantCalls) {
				t.Fatal(data)
			}
			if tc.wantCalls == 2 {
				if caller.calls[1].args["cursor"] != "start" || caller.calls[1].args["limit"] != 20 || responseCursor(payload) != "after-fallback" {
					t.Fatalf("fallback did not resume from original cursor: calls=%#v payload=%#v", caller.calls, payload)
				}
			}
		})
	}
}

func TestCrossPlatformCoverageValidateRecordQueryPageLimit(t *testing.T) {
	for _, limit := range []int{0, -1} {
		if err := validateRecordQueryPageLimit(limit); err == nil || apperrors.ExitCode(err) != apperrors.ExitCodeValidation {
			t.Fatalf("limit %d: %v", limit, err)
		}
	}
}
