// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0

package chat

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/helpers"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/shortcut"
)

func TestCrossPlatformCoverageActiveConversationsRejectsFractionalBoundariesBeforeRead(t *testing.T) {
	for _, tc := range []struct{ name, start, end, want string }{
		{"fractional start", "2026-09-07T10:00:00.900+08:00", "2026-09-07T12:00:00+08:00", "--start 仅支持整秒"},
		{"fractional end", "2026-09-07T10:00:00+08:00", "2026-09-07T12:00:00.900+08:00", "--end 仅支持整秒"},
		{"same second", "2026-09-07T10:00:00.100+08:00", "2026-09-07T10:00:00.900+08:00", "--start 仅支持整秒"},
		{"local fractional start", "2026-09-07 10:00:00.900", "2026-09-07 12:00:00", "--start 仅支持整秒"},
		{"comma fractional end", "2026-09-07 10:00:00", "2026-09-07 12:00:00,900", "--end 仅支持整秒"},
		{"below nanosecond start", "2026-09-07T10:00:00.0000000001+08:00", "2026-09-07T12:00:00+08:00", "--start 仅支持整秒"},
		{"below nanosecond end", "2026-09-07T10:00:00+08:00", "2026-09-07T12:00:00.0000000001+08:00", "--end 仅支持整秒"},
		{"non-integral milliseconds", "1795737600001", "2026-12-04", "--start 仅支持整秒"},
		{"same day reversed", "2026-11-27 10:01", "2026-11-27T10:00:59", "晚于"},
		{"reversed offsets", "2026-11-27T09:00:01+07:00", "2026-11-27T10:00:00+08:00", "晚于"},
		{"equal instants", "2026-11-27T02:00:00Z", "2026-11-27T10:00:00+08:00", "晚于"},
		{"invalid end", "2026-09-07", "not-a-time", "--end 必须是 RFC3339"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			caller := &larkAlignmentCaller{}
			_, err := executeActiveConversationsForTest(t, caller, map[string]string{"start": tc.start, "end": tc.end})
			if err == nil || apperrors.ExitCode(err) != apperrors.ExitCodeValidation || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want validation containing %q", err, tc.want)
			}
			if len(caller.calls) != 0 {
				t.Fatalf("invalid boundary reached MCP: %#v", caller.calls)
			}
		})
	}
}

func TestCrossPlatformCoverageRecentConversationsFlexibleTime(t *testing.T) {
	t.Setenv("DWS_TIMEZONE", "America/New_York")
	for _, tc := range []struct{ start, end, wantStart, wantEnd string }{
		{"2026-11-27 00:00", "2026-12-04T23:59:59", "2026-11-27T00:00:00-05:00", "2026-12-04T23:59:59-05:00"},
		{"2026-11-27T10:00:00+08:00", "2026-11-27", "2026-11-27T10:00:00+08:00", "2026-11-28T00:00:00-05:00"},
		{"2026-03-08", "2026-03-08", "2026-03-08T00:00:00-05:00", "2026-03-09T00:00:00-04:00"},
		{"2026-03-08 10:00", "2026/03/08", "2026-03-08T10:00:00-04:00", "2026-03-09T00:00:00-04:00"},
		{"2026-11-01 10:00", "20261101", "2026-11-01T10:00:00-05:00", "2026-11-02T00:00:00-05:00"},
		{"2026-11-26", "2026/11/27 00:00:00", "2026-11-26T00:00:00-05:00", "2026-11-27T00:00:00-05:00"},
		{"1700000000000", "1700000001", "2023-11-14T22:13:20Z", "2023-11-14T22:13:21Z"},
	} {
		window, err := resolveActiveConversationTimeRange(tc.start, tc.end, time.Time{})
		if err != nil || window.start.Format(time.RFC3339) != tc.wantStart || window.end.Format(time.RFC3339) != tc.wantEnd {
			t.Fatalf("range %q to %q = %+v, err=%v", tc.start, tc.end, window, err)
		}
	}
}

func TestCrossPlatformCoverageRecentConversationsCalendarBoundaries(t *testing.T) {
	for _, tc := range []struct{ name, zone, start, end, wantStart, wantEnd string }{
		{"end on spring jump", "America/Santiago", "2026-09-05", "2026-09-06", "2026-09-05T00:00:00-04:00", "2026-09-07T00:00:00-03:00"},
		{"missing start midnight", "America/Santiago", "2026-09-06", "20260906", "2026-09-06T01:00:00-03:00", "2026-09-07T00:00:00-03:00"},
		{"missing exclusive midnight", "America/Santiago", "2026-09-05", "2026/09/05", "2026-09-05T00:00:00-04:00", "2026-09-06T01:00:00-03:00"},
		{"Santiago rollback", "America/Santiago", "2026-04-04", "2026-04-04", "2026-04-04T00:00:00-03:00", "2026-04-05T00:00:00-04:00"},
		{"first repeated midnight", "Asia/Amman", "2021/10/29", "2021-10-29", "2021-10-29T00:00:00+03:00", "2021-10-30T00:00:00+02:00"},
		{"exclude both midnights", "Asia/Amman", "2021-10-28", "20211028", "2021-10-28T00:00:00+03:00", "2021-10-29T00:00:00+03:00"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("DWS_TIMEZONE", tc.zone)
			window, err := resolveActiveConversationTimeRange(tc.start, tc.end, time.Time{})
			if err != nil || window.start.Format(time.RFC3339) != tc.wantStart || window.end.Format(time.RFC3339) != tc.wantEnd {
				t.Fatalf("got [%s, %s), err=%v, want [%s, %s)", window.start, window.end, err, tc.wantStart, tc.wantEnd)
			}
		})
	}
}

func TestCrossPlatformCoverageRecentConversationsDateEndIncludesLastSecond(t *testing.T) {
	t.Setenv("DWS_TIMEZONE", "UTC")
	// The service sends unzoned timestamps in UTC+8, independent of the input zone.
	group := activeConversationWindowGroupForTest("cid", "群", false, "2026-11-28 07:59:59.999", "2026-11-28 08:00:00")
	for _, end := range []string{"2026-11-27", "2026/11/27", "20261127"} {
		t.Run(end, func(t *testing.T) {
			caller := &larkAlignmentCaller{responses: map[string]string{
				activeConversationsOperation: activeConversationWindowPageForTest(t, "", group),
			}}
			out, err := executeActiveConversationsForTest(t, caller, map[string]string{"start": "2026-11-27 23:59", "end": end})
			if err != nil || len(caller.calls) != 1 || caller.calls[0].args["startTime"] != "2026-11-28 07:59:00" || caller.calls[0].args["endTime"] != "2026-11-28 08:00:00" {
				t.Fatalf("calls=%v err=%v", caller.calls, err)
			}
			rows := out["data"].(map[string]any)["conversations"].([]any)
			if len(rows) != 1 || rows[0].(map[string]any)["latestMessageTime"] != "2026-11-28T07:59:59.999+08:00" {
				t.Fatalf("expected only the last millisecond of the day, got %v", rows)
			}
		})
	}
}

func TestCrossPlatformCoverageActiveConversationsDefaultEndUsesEffectiveWholeSeconds(t *testing.T) {
	now := time.Date(2026, 9, 7, 12, 0, 0, 900_000_000, activeConversationsLocation)
	query, err := resolveActiveConversationTimeRange("2026-09-07 11:59:59", "", now)
	if err != nil || !query.end.Equal(now.Truncate(time.Second)) || query.end.Nanosecond() != 0 {
		t.Fatalf("default end = %#v, err = %v", query, err)
	}
	for _, start := range []string{"2026-09-07 12:00:00", "2026-09-07 12:00:01"} {
		if _, err := resolveActiveConversationTimeRange(start, "", now); err == nil || !strings.Contains(err.Error(), "晚于") {
			t.Fatalf("effective empty/reversed range accepted for %q: %v", start, err)
		}
	}
	for _, end := range []string{"2026-09-07T12:00:00.000+08:00", "2026-09-07T04:00:00.0000000000Z", "2026-09-07 12:00:00,000"} {
		query, err := resolveActiveConversationTimeRange("2026-09-07T11:59:59.000+08:00", end, now)
		if err != nil || query.start.Nanosecond() != 0 || !query.end.Equal(now.Truncate(time.Second)) {
			t.Fatalf("integral boundary %q = %#v, err=%v", end, query, err)
		}
	}
}

func TestCrossPlatformCoverageActiveConversationsBoundaryRoundTripPreservesMessagePrecision(t *testing.T) {
	caller := &larkAlignmentCaller{responses: map[string]string{
		activeConversationsOperation: `{"result":{"conversationMessagesList":[{"openConversationId":"cid-fractional-message","singleChat":true,"messages":[{"createTime":"2026-09-07T10:00:00.123+08:00"}]}],"hasMore":false}}`,
	}}
	envelope, err := executeActiveConversationsForTest(t, caller, map[string]string{
		"start": "2026-09-07T02:00:00.000Z", "end": "2026-09-07T04:00:00.000Z",
	})
	if err != nil {
		t.Fatal(err)
	}
	data := envelope["data"].(map[string]any)
	if caller.calls[0].args["startTime"] != "2026-09-07 10:00:00" || caller.calls[0].args["endTime"] != "2026-09-07 12:00:00" ||
		data["start"] != "2026-09-07T10:00:00+08:00" || data["end"] != "2026-09-07T12:00:00+08:00" {
		t.Fatalf("effective range mismatch: calls=%#v data=%#v", caller.calls, data)
	}
	row := data["conversations"].([]any)[0].(map[string]any)
	if row["latestMessageTime"] != "2026-09-07T10:00:00.123+08:00" {
		t.Fatalf("message precision lost: %#v", row)
	}
}

func TestCrossPlatformCoverageActiveConversationsKeepsValidatedDefaultEnd(t *testing.T) {
	caller := &larkAlignmentCaller{responses: map[string]string{
		activeConversationsOperation: `{"result":{"conversationMessagesList":[],"hasMore":false}}`,
	}}
	helpers.InitDepsForTest(t, caller)
	cmd := corecmd.New(shortcut.FromShortcut(ActiveConversations))
	ctx, _ := output.WithResultStore(context.Background())
	cmd.SetContext(ctx)
	if err := cmd.Flags().Set("start", time.Now().Add(-time.Hour).Format(time.RFC3339)); err != nil {
		t.Fatal(err)
	}
	rt := shortcut.RuntimeContextForTest(cmd, ActiveConversations)
	if err := ActiveConversations.Validate(rt); err != nil {
		t.Fatal(err)
	}
	validated, err := activeConversationExecutionRange(rt)
	if err != nil || validated.end.Nanosecond() != 0 {
		t.Fatalf("validated range=%#v err=%v", validated, err)
	}
	// Cross the next second to catch an Execute hook recomputing time.Now().
	time.Sleep(time.Until(validated.end.Add(time.Second)))
	if err := ActiveConversations.Execute(rt); err != nil {
		t.Fatal(err)
	}
	if len(caller.calls) != 1 || caller.calls[0].args["endTime"] != validated.end.In(activeConversationsLocation).Format("2006-01-02 15:04:05") {
		t.Fatalf("Execute changed the validated end: %#v", caller.calls)
	}
	// A later validation on a reused command replaces, rather than reuses, it.
	newEnd := validated.end.Add(time.Hour)
	if err := cmd.Flags().Set("end", newEnd.Format(time.RFC3339)); err != nil {
		t.Fatal(err)
	}
	if err := ActiveConversations.Validate(rt); err != nil {
		t.Fatal(err)
	}
	updated, err := activeConversationExecutionRange(rt)
	if err != nil || !updated.end.Equal(newEnd) {
		t.Fatalf("stale range=%#v err=%v", updated, err)
	}
}

func TestCrossPlatformCoverageActiveConversationsExecuteWithoutParent(t *testing.T) {
	caller := &larkAlignmentCaller{responses: map[string]string{
		"chat/search_messages_by_time_range": `{"result":{"conversationMessagesList":[],"hasMore":true}}`,
	}}
	helpers.InitDepsForTest(t, caller)
	cmd := corecmd.New(shortcut.FromShortcut(ActiveConversations))
	// Standalone Execute bypasses Cobra and Validate, so no context is installed.
	err := ActiveConversations.Execute(shortcut.RuntimeContextForTest(cmd, ActiveConversations))
	if len(caller.calls) != 1 || apperrors.ExitCode(err) != 1 || !strings.Contains(err.Error(), "nextCursor") {
		t.Fatalf("expected a missing cursor error after one read: calls=%d err=%v", len(caller.calls), err)
	}
}

func TestCrossPlatformCoverageActiveConversationsStandaloneExecuteValidatesTime(t *testing.T) {
	cmd := corecmd.New(shortcut.FromShortcut(ActiveConversations))
	rt := shortcut.RuntimeContextForTest(cmd, ActiveConversations)
	// Explicit blank input without a prepared context still fails closed.
	if err := cmd.Flags().Set("start", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := activeConversationExecutionRange(rt); err == nil {
		t.Fatal("blank start accepted")
	}
	if err := cmd.Flags().Set("start", "2026-09-07"); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Flags().Set("end", "2026-09-08"); err != nil {
		t.Fatal(err)
	}
	if err := ActiveConversations.Validate(rt); err != nil || cmd.Context() == nil {
		t.Fatalf("validation did not initialize a command context: %v", err)
	}
	cmd.SetContext(context.Background())
	if err := cmd.Flags().Set("start", "2026-09-07T10:00:00.100+08:00"); err != nil {
		t.Fatal(err)
	}
	if err := ActiveConversations.Execute(rt); err == nil || !strings.Contains(err.Error(), "整秒") {
		t.Fatalf("standalone Execute accepted a fractional boundary: %v", err)
	}
}
