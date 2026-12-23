// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0

package calendarcompat

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
)

func TestCrossPlatformCoverageBusyStatusUsesExactReadableUserIDs(t *testing.T) {
	for _, tc := range []struct {
		name, json, reason string
	}{
		{"remote failure", `{"success":false}`, "remote_failure"},
		{"wrong result", `{"success":true,"result":{}}`, "malformed_result"},
		{"wrong row", `{"success":true,"result":[{}]}`, "malformed_result_item"},
		{"missing intervals", `{"success":true,"result":[{"userId":"u"}]}`, "missing_schedule_items"},
		{"wrong intervals", `{"success":true,"result":[{"userId":"u","scheduleItems":null}]}`, "malformed_schedule_items"},
		{"wrong interval", `{"success":true,"result":[{"userId":"u","scheduleItems":[{}]}]}`, "malformed_schedule_item"},
		{"partial interval", `{"success":true,"result":[{"userId":"u","scheduleItems":[{"status":null,"start":null,"end":" " }]}]}`, "malformed_schedule_time"},
		{"id case differs", `{"success":true,"result":[{"userId":"U","scheduleItems":[]}]}`, "busy_status_unread"},
		{"id has extra bytes", `{"success":true,"result":[{"userId":"u ","scheduleItems":[]}]}`, "busy_status_unread"},
		{"id missing", `{"success":true,"result":[{"userId":null,"scheduleItems":[{"status":null,"start":null,"end":null}]}]}`, "busy_status_unread"},
		{"denied", `{"success":true,"result":[{"userId":"u","error":{"code":"forbidden"}}]}`, "busy_status_unread"},
		{"conflicting read receipts", `{"success":true,"result":[{"userId":"u","scheduleItems":[]},{"userId":"u","error":"forbidden","scheduleItems":[]}]}`, "busy_status_unread"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var data map[string]any
			if err := json.Unmarshal([]byte(tc.json), &data); err != nil {
				t.Fatal(err)
			}
			slots, err := BusyResponseSlots(data, []string{"u"})
			var typed *apperrors.Error
			if slots != nil || !errors.As(err, &typed) || typed.Reason != tc.reason {
				t.Fatalf("slots=%#v error=%#v, want %s", slots, err, tc.reason)
			}
			if tc.reason == "busy_status_unread" && !strings.Contains(typed.Message, "用户的忙闲：u") {
				t.Fatal(typed.Message)
			}
		})
	}
}

func TestCrossPlatformCoverageBusyStatusSkipsOnlyEmptySlot(t *testing.T) {
	var data map[string]any
	if err := json.Unmarshal([]byte(`{"success":true,"result":[
		{"userId":"u1","error":"","scheduleItems":[{"status":null,"start":{"dateTime":null,"date":null,"timeZone":null},"end":{"dateTime":null}}]},
		{"userId":"u2","scheduleItems":[{"status":"BUSY","start":{"dateTime":null,"date":"2026-12-10"},"end":{"dateTime":"2026-12-11T00:00:00+08:00"}}]},
		{"roomId":"r1","scheduleItems":[{"start":"raw-start","end":"raw-end"}]}
	]}`), &data); err != nil {
		t.Fatal(err)
	}
	slots, err := BusyResponseSlots(data, []string{"u1", "u2"})
	want := []map[string]any{
		{"start": "2026-12-10", "end": "2026-12-11T00:00:00+08:00"},
		{"start": "raw-start", "end": "raw-end"},
	}
	if err != nil || !reflect.DeepEqual(slots, want) {
		t.Fatalf("slots = %#v, err = %v", slots, err)
	}
}
