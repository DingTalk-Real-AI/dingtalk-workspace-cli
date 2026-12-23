// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0

package chat

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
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
		{"page-all": "false", "page-limit": "1"}, {"timeout": "0"}, {"timeout": "-1"}, {"days": "0"}, {"days": "3651"}, {"days": "2", "start": "2026-09-07"},
	} {
		caller := &larkAlignmentCaller{}
		if _, err := executeActiveConversationsForTest(t, caller, flags); apperrors.ExitCode(err) != apperrors.ExitCodeValidation || len(caller.calls) > 0 {
			t.Fatalf("invalid flags reached caller: %v %v", flags, err)
		}
	}
	flags := map[string]string{"days": "2", "limit": "1", "end": "2026-09-08", "timeout": "3", "page-all": "false"}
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
