// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0

package helpers

import (
	"errors"
	"reflect"
	"testing"
	"time"

	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
)

func TestCrossPlatformCoverageCalendarEventSuggestRequiresReadableUsers(t *testing.T) {
	const start = "2030-01-01T09:00:00+08:00"
	const end = "2030-01-01T10:00:00+08:00"
	for _, tc := range []struct {
		name, busy, reason string
	}{
		{
			name: "missing user", reason: "busy_status_unread",
			busy: `{"success":true,"result":[{"userId":"u1","scheduleItems":[]},{"userId":null,"scheduleItems":[{"status":null,"start":null,"end":null}]}]}`,
		},
		{
			name: "denied user", reason: "busy_status_unread",
			busy: `{"success":true,"result":[{"userId":"u1","scheduleItems":[]},{"userId":"u2","error":"denied","scheduleItems":[]}]}`,
		},
		{name: "bad JSON", busy: "not-json", reason: "malformed_tool_response"},
		{
			name: "read every user",
			busy: `{"success":true,"result":[{"userId":"u1","scheduleItems":[{"status":null,"start":null,"end":null}]},{"userId":"u2","scheduleItems":[]}]}`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			caller := &scriptedToolCaller{format: "json", steps: []scriptedToolStep{
				{text: tc.busy}, {text: `{"success":true,"result":{"recommendEventTimes":[]}}`},
			}}
			installScriptedCaller(t, caller)
			err := executeFilterCoverage(t, newCalendarCommand(), "event", "suggest", "--users", "u1,u2", "--start", start, "--end", end)
			if tc.reason != "" {
				var typed *apperrors.Error
				if !errors.As(err, &typed) || typed.Reason != tc.reason || !reflect.DeepEqual(caller.toolLog, []string{"query_busy_status"}) {
					t.Fatalf("err = %v, calls = %v, want %s and one preflight", err, caller.toolLog, tc.reason)
				}
				return
			}
			if err != nil || !reflect.DeepEqual(caller.toolLog, []string{"query_busy_status", "list_suggested_event_times"}) {
				t.Fatalf("err = %v, calls = %v", err, caller.toolLog)
			}
			if !reflect.DeepEqual(caller.argsLog[0]["userIds"], []string{"u1", "u2"}) ||
				!reflect.DeepEqual(caller.argsLog[1]["attendeeUserIds"], []string{"u1", "u2"}) ||
				caller.argsLog[1]["start"] != start || caller.argsLog[1]["end"] != end {
				t.Fatalf("preflight did not verify the suggestion request: %#v", caller.argsLog)
			}
		})
	}
	down := errors.New("busy-status transport down")
	caller := &scriptedToolCaller{steps: []scriptedToolStep{{err: down}}}
	installScriptedCaller(t, caller)
	err := executeFilterCoverage(t, newCalendarCommand(), "event", "suggest", "--users", "u1")
	if err == nil || caller.calls != 1 {
		t.Fatalf("transport error = %v, calls = %v", err, caller.toolLog)
	}
	caller.calls = 0
	if err := executeFilterCoverage(t, newCalendarCommand(), "event", "suggest", "--users", "u1", "--timezone", "invalid/zone"); err == nil || caller.calls != 0 {
		t.Fatalf("invalid timezone error = %v, calls = %d", err, caller.calls)
	}
}

func TestCrossPlatformCoverageCalendarSuggestionEffectiveWindow(t *testing.T) {
	now := time.Date(2030, 1, 1, 0, 12, 0, 0, time.UTC)
	start, end, err := calendarSuggestionRange(map[string]any{"timeZone": "Asia/Tokyo", "start": "2030-01-01 09:15"}, now)
	if err != nil || start.Format(time.RFC3339) != "2030-01-01T09:15:00+09:00" ||
		end.Format(time.RFC3339) != "2030-01-02T18:00:00+09:00" {
		t.Fatalf("window = %v–%v, err = %v", start, end, err)
	}
	for _, args := range []map[string]any{
		{"start": "bad"}, {"end": "bad"}, {"start": "2030-02-01", "end": "2030-01-01"},
	} {
		if _, _, err := calendarSuggestionRange(args, now); err == nil {
			t.Fatalf("invalid window accepted: %#v", args)
		}
	}
}
