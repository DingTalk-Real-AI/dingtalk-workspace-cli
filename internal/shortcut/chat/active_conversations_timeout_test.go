// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0

package chat

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/shortcut"
)

func TestCrossPlatformCoverageActiveConversationsTotalTimeoutValidation(t *testing.T) {
	for _, timeout := range []string{"0", "-1", "3601"} {
		caller := &larkAlignmentCaller{}
		_, err := executeActiveConversationsForTest(t, caller, map[string]string{"total-timeout": timeout})
		if err == nil || apperrors.ExitCode(err) != apperrors.ExitCodeValidation || !strings.Contains(err.Error(), "--total-timeout") || len(caller.calls) != 0 {
			t.Fatalf("timeout=%s: error=%v calls=%v", timeout, err, caller.calls)
		}
	}
}

func TestCrossPlatformCoverageActiveConversationsTotalTimeoutPreservesBatchWithoutFiles(t *testing.T) {
	t.Chdir(t.TempDir())
	caller := &larkAlignmentCaller{responses: map[string]string{activeConversationsOperation: `{"result":{"conversationMessagesList":[{"openConversationId":"group-1","singleChat":false,"messages":[{"createTime":"2026-09-07T10:00:00+08:00"}]}],"hasMore":true,"nextCursor":"next"}}`}}
	started := time.Now()
	result, err := executeActiveConversationsForTest(t, caller, map[string]string{
		"start": "2026-09-07", "end": "2026-09-08", "page-delay": "60000", "total-timeout": "1",
	})
	if err != nil || time.Since(started) > 5*time.Second || len(caller.calls) != 1 || result["outcome"] != "success" {
		t.Fatalf("timeout did not preserve partial output: error=%v calls=%v result=%#v", err, caller.calls, result)
	}
	batch := result["data"].(map[string]any)
	if batch["stopReason"] != "deadline" || len(batch["warnings"].([]any)) == 0 || batch["complete"] != false || batch["count"] != float64(1) || batch["pagesFetched"] != float64(1) || result["meta"].(map[string]any)["pagination"].(map[string]any)["next_token"] != "next" {
		t.Fatalf("lost progress or retry cursor: %#v", result)
	}
	for _, field := range []string{"checkpointFile", "totalPagesFetched"} {
		if _, present := batch[field]; present {
			t.Fatalf("removed persistence field returned: %s", field)
		}
	}
	entries, err := os.ReadDir(".")
	if err != nil || len(entries) != 0 {
		t.Fatalf("query unexpectedly wrote progress files: %v, %v", entries, err)
	}
}

func TestCrossPlatformCoverageActiveConversationsRejectsLateResponse(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	caller := &activeConversationsObservedCaller{
		larkAlignmentCaller: &larkAlignmentCaller{responses: map[string]string{activeConversationsOperation: `{"result":{"conversationMessagesList":[],"hasMore":false}}`}},
		afterRead:           cancel,
	}
	if _, err := executeActiveConversationsContextForTest(t, ctx, caller, map[string]string{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("late response bypassed cancellation: %v", err)
	}
	cmd := corecmd.New(shortcut.FromShortcut(ActiveConversations))
	if err := cmd.Flags().Set("start", "invalid"); err != nil {
		t.Fatal(err)
	}
	// Standalone Execute must still validate its range with an absent context.
	if err := executeActiveConversations(shortcut.RuntimeContextForTest(cmd, ActiveConversations)); err == nil {
		t.Fatal("standalone Execute accepted an invalid query")
	}
}

func TestCrossPlatformCoverageActiveConversationsPagingBudget(t *testing.T) {
	const first = `{"result":{"conversationMessagesList":[{"openConversationId":"cid","messages":[{"createTime":"2026-09-07T10:00:00+08:00"}]}],"hasMore":true,"nextCursor":"p2"}}`
	for _, flags := range []map[string]string{
		{"page-all": "false", "page-limit": "1"}, {"page-all": "false", "limit": "10", "page-limit": "2"},
		{"page-all": "true", "limit": "101"}, {"page-all": "false", "limit": "0"},
		{"timeout": "0"}, {"timeout": "-1"}, {"days": "0"}, {"days": "3651"}, {"days": "2", "start": "2026-09-07"},
	} {
		caller := &larkAlignmentCaller{}
		if _, err := executeActiveConversationsForTest(t, caller, flags); apperrors.ExitCode(err) != apperrors.ExitCodeValidation || len(caller.calls) > 0 {
			t.Fatalf("invalid flags reached caller: %v %v", flags, err)
		}
	}
	flags := map[string]string{"days": "2", "end": "2026-09-08T00:00:00+08:00", "timeout": "3", "page-all": "false"}
	caller := &larkAlignmentCaller{responses: map[string]string{activeConversationsOperation: first}}
	out, err := executeActiveConversationsForTest(t, caller, flags)
	if err != nil || len(caller.calls) != 1 || caller.calls[0].args["startTime"] != "2026-09-06 00:00:00" || out["data"].(map[string]any)["stopReason"] != "single_page" {
		t.Fatalf("single page: %v %v %v", err, out, caller.calls)
	}
	ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	_, err = executeActiveConversationsContextForTest(t, ctx, caller, flags)
	var api *apperrors.Error
	if !errors.As(err, &api) || !api.Retryable || apperrors.ExitCode(err) != 1 || len(caller.calls) != 1 {
		t.Fatalf("first deadline: %v %#v", err, api)
	}
	flags["page-all"] = "true"
	flags["limit"] = "1"
	for code, cause := range map[int]error{1: apperrors.NewAPI("api"), 2: apperrors.NewAuth("expired"), 4: &apperrors.PATError{RawJSON: `{"code":"denied"}`}} {
		caller := &larkAlignmentCaller{responses: map[string]string{activeConversationsOperation: first}, failProductToolAt: map[string]int{activeConversationsOperation: 2}, failProductAtCause: map[string]error{activeConversationsOperation: cause}}
		partial, err := executeActiveConversationsForTest(t, caller, flags)
		if apperrors.ExitCode(err) != code || partial["count"] != float64(1) || partial["nextCursor"] != "p2" || partial["complete"] != false {
			t.Fatalf("page 2 code=%d err=%v partial=%v", code, err, partial)
		}
	}
	partial, err := executeActiveConversationsForTest(t, &larkAlignmentCaller{responses: map[string]string{activeConversationsOperation: first}}, flags)
	if apperrors.ExitCode(err) != 1 || partial["pagesFetched"] != float64(1) {
		t.Fatalf("repeated page accepted: %v %v", err, partial)
	}
}

func TestCrossPlatformCoverageRecentConversationsLimit(t *testing.T) {
	// Distinct IDs may share a title, and an ID may appear on multiple pages.
	var groups []map[string]any
	for i := 0; i < 10; i++ {
		groups = append(groups, activeConversationWindowGroupForTest(strconv.Itoa(i), "同名", false, "2026-09-07 12:00:00"))
	}
	first := activeConversationWindowPageForTest(t, "p2", groups[:5]...)
	older := activeConversationWindowGroupForTest("older", "", nil, "2026-09-07 10:00:00")
	for _, tc := range []struct {
		name, second, stop, cursor string
		count                      int
	}{
		{"exact with more", activeConversationWindowPageForTest(t, "p3", groups[4:]...), "max_items", "p3", 10},
		{"exact at end", activeConversationWindowPageForTest(t, "", groups[4:]...), "complete", "", 10},
		{"short at end", activeConversationWindowPageForTest(t, "", groups[4:7]...), "complete", "", 7},
		{"trim within page", activeConversationWindowPageForTest(t, "p3", append([]map[string]any{older}, groups[4:]...)...), "max_items", "", 10},
	} {
		t.Run(tc.name, func(t *testing.T) {
			caller := &larkAlignmentCaller{sequenceResponses: map[string][]string{activeConversationsOperation: {first, tc.second}}}
			out, err := executeActiveConversationsForTest(t, caller, map[string]string{"end": "2026-09-08T00:00:00+08:00", "limit": "10", "page-all": "false"})
			if err != nil || len(caller.calls) != 2 || caller.calls[1].args["cursor"] != "p2" {
				t.Fatalf("err=%v calls=%v", err, caller.calls)
			}
			data, meta := out["data"].(map[string]any), out["meta"].(map[string]any)
			rows := data["conversations"].([]any)
			if len(rows) != tc.count || data["count"] != float64(tc.count) || meta["count"] != data["count"] ||
				data["unknownTypeCount"] != float64(0) || data["pagesFetched"] != float64(2) ||
				data["stopReason"] != tc.stop || data["complete"] != (tc.stop == "complete") ||
				data["hasMore"] != (tc.stop != "complete") || data["nextCursor"] != tc.cursor {
				t.Fatalf("inconsistent limit or paging outcome: %v", out)
			}
			for i, row := range rows {
				if row.(map[string]any)["conversationId"] != strconv.Itoa(i) {
					t.Fatalf("wrong top conversations: %v", rows)
				}
			}
			pagination, _ := meta["pagination"].(map[string]any)
			if next, _ := pagination["next_token"].(string); next != tc.cursor {
				t.Fatalf("unsafe continuation: %v", meta)
			}
		})
	}
}

func TestCrossPlatformCoverageRecentConversationsBatchSize(t *testing.T) {
	var groups []map[string]any
	for i := 0; i < 101; i++ {
		groups = append(groups, activeConversationWindowGroupForTest(strconv.Itoa(i), "同名", false, "2026-09-07 12:00:00"))
	}
	for _, tc := range []struct {
		limit, calls int
		cursor       string
	}{
		{10, 1, ""},    // Trim inside the first page.
		{100, 1, "p2"}, // Exactly at a page boundary.
		{101, 2, "p3"},
	} {
		t.Run(strconv.Itoa(tc.limit), func(t *testing.T) {
			caller := &larkAlignmentCaller{sequenceResponses: map[string][]string{activeConversationsOperation: {
				activeConversationWindowPageForTest(t, "p2", groups[:100]...),
				activeConversationWindowPageForTest(t, "p3", groups[100:]...),
			}}}
			out, err := executeActiveConversationsForTest(t, caller, map[string]string{
				"end": "2026-09-08T00:00:00+08:00", "limit": strconv.Itoa(tc.limit), "page-all": "false",
			})
			if err != nil || len(caller.calls) != tc.calls {
				t.Fatalf("err=%v calls=%d", err, len(caller.calls))
			}
			for _, call := range caller.calls {
				if call.args["limit"] != 100 {
					t.Fatalf("wire limit=%v", call.args["limit"])
				}
			}
			data := out["data"].(map[string]any)
			if data["pageSize"] != float64(100) || data["count"] != float64(tc.limit) || len(data["conversations"].([]any)) != tc.limit ||
				data["complete"] != false || data["stopReason"] != "max_items" || data["hasMore"] != true || data["nextCursor"] != tc.cursor {
				t.Fatalf("incorrect bounded result: %v", data)
			}
			if tc.cursor == "" && !strings.Contains(fmt.Sprint(data["warnings"]), "--page-all") {
				t.Fatal("missing restart hint after truncation")
			}
		})
	}
}

func TestCrossPlatformCoverageRecentConversationsEmptyPages(t *testing.T) {
	first := activeConversationWindowGroupForTest("one", "群", false, "2026-09-07 10:00:00")
	last := activeConversationWindowGroupForTest("two", "群", false, "2026-09-07 09:00:00")
	empty := []map[string]any{}
	pages := []string{
		activeConversationWindowPageForTest(t, "p2", first),
		activeConversationWindowPageForTest(t, "p3", empty...),
		activeConversationWindowPageForTest(t, "p4", empty...),
		activeConversationWindowPageForTest(t, "p5", empty...),
		activeConversationWindowPageForTest(t, "", last),
	}
	for _, all := range []string{"false", "true"} {
		t.Run("page-all="+all, func(t *testing.T) {
			caller := &larkAlignmentCaller{sequenceResponses: map[string][]string{activeConversationsOperation: pages}}
			flags := map[string]string{"start": "2026-09-07", "end": "2026-09-08", "limit": "10", "page-all": all}
			out, err := executeActiveConversationsForTest(t, caller, flags)
			if err != nil || len(caller.calls) != 4 || caller.calls[3].args["cursor"] != "p4" {
				t.Fatalf("err=%v calls=%v", err, caller.calls)
			}
			data := out["data"].(map[string]any)
			pagination, _ := out["meta"].(map[string]any)["pagination"].(map[string]any)
			if data["count"] != float64(1) || data["pagesFetched"] != float64(4) || data["complete"] != false ||
				data["stopReason"] != "empty_pages" || data["hasMore"] != true || data["nextCursor"] != "p5" ||
				pagination["next_token"] != "p5" || pagination["endpoint_exhausted"] != false {
				t.Fatalf("lost continuation after empty pages: %v", out)
			}
			flags["cursor"] = data["nextCursor"].(string)
			resumed, err := executeActiveConversationsForTest(t, caller, flags)
			if err != nil || len(caller.calls) != 5 || caller.calls[4].args["cursor"] != "p5" {
				t.Fatalf("resume: err=%v calls=%v result=%v", err, caller.calls, resumed)
			}
			rows := resumed["data"].(map[string]any)["conversations"].([]any)
			if len(rows) != 1 || rows[0].(map[string]any)["conversationId"] != "two" {
				t.Fatalf("wrong resumed conversations: %v", rows)
			}
		})
	}

	// No source rows still means failure. The failed page and the next page differ.
	caller := &larkAlignmentCaller{sequenceResponses: map[string][]string{activeConversationsOperation: pages[1:]}}
	partial, err := executeActiveConversationsForTest(t, caller, map[string]string{"end": "2026-09-08", "limit": "10", "page-all": "false"})
	if apperrors.ExitCode(err) != apperrors.ExitCodeAPI || len(caller.calls) != 3 || partial["stopReason"] != "empty_pages" ||
		partial["hasMore"] != true || partial["nextCursor"] != "p5" {
		t.Fatalf("unproven empty result: err=%v partial=%v", err, partial)
	}
	details := partial["failure"].(map[string]any)["details"].(map[string]any)
	if details["failedPage"] != float64(3) || details["failedCursor"] != "p4" {
		t.Fatalf("wrong failure location: %v", details)
	}
}

func TestCrossPlatformCoverageRecentConversationsLimitBudget(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		times := make([]any, 100)
		for i := range times {
			times[i] = "2026-09-07 10:00:00"
		}
		group := activeConversationWindowGroupForTest("one", "群", false, times...)
		var pages []string
		for i := 1; i <= 50; i++ {
			pages = append(pages, activeConversationWindowPageForTest(t, strconv.Itoa(i), group))
		}
		for _, tc := range []struct {
			all, delay, stop string
			pages            int
		}{
			{"false", "60000", "deadline", 1},
			{"false", "0", "page_limit", 10},
			{"true", "0", "page_limit", 50},
		} {
			caller := &larkAlignmentCaller{sequenceResponses: map[string][]string{activeConversationsOperation: pages}}
			start := time.Now()
			flags := map[string]string{"end": "2026-09-08T00:00:00+08:00", "page-all": tc.all, "page-delay": tc.delay}
			if tc.all == "false" {
				flags["limit"] = "10"
			}
			out, err := executeActiveConversationsForTest(t, caller, flags)
			if err != nil || len(caller.calls) != tc.pages || out["outcome"] != "success" {
				t.Fatalf("%s: err=%v calls=%d out=%v", tc.stop, err, len(caller.calls), out)
			}
			if elapsed := time.Since(start); tc.stop == "deadline" && (elapsed < 19*time.Second || elapsed > 20*time.Second) {
				t.Fatalf("default budget incorrectly applied: %v", elapsed)
			}
			data := out["data"].(map[string]any)
			token := out["meta"].(map[string]any)["pagination"].(map[string]any)["next_token"]
			if data["stopReason"] != tc.stop || data["complete"] != false || data["hasMore"] != true || token != data["nextCursor"] ||
				data["pageSize"] != float64(100) || data["pagesFetched"] != float64(tc.pages) ||
				data["nextCursor"] != strconv.Itoa(tc.pages) || data["count"] != float64(1) || len(data["warnings"].([]any)) == 0 {
				t.Fatalf("lost validated page or resume information: %v", out)
			}
		}
	})
}
