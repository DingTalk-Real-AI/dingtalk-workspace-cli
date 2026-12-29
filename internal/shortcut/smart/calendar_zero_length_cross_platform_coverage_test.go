// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0

package smart

import (
	"encoding/json"
	"reflect"
	"testing"
	"time"
)

func zeroLengthEventsResponse(t *testing.T, events ...map[string]any) string {
	t.Helper()
	body, err := json.Marshal(map[string]any{
		"success": true,
		"result":  map[string]any{"events": events, "hasMore": false},
	})
	if err != nil {
		t.Fatal(err)
	}
	return string(body)
}

func zeroLengthEvent(id, title string, start, end time.Time) map[string]any {
	return map[string]any{
		"id":      id,
		"summary": title,
		"start":   map[string]any{"dateTime": start.Format(time.RFC3339)},
		"end":     map[string]any{"dateTime": end.Format(time.RFC3339)},
	}
}

func TestCrossPlatformCoverageCalendarZeroLengthReminders(t *testing.T) {
	day, _ := calendarDayRange(0)
	at := func(hour, minute int) time.Time {
		return day.Add(time.Duration(hour)*time.Hour + time.Duration(minute)*time.Minute)
	}
	reminder := zeroLengthEvent("birthday", "生日提醒", at(10, 0), at(10, 0))
	reversed := zeroLengthEvent("reversed", "倒序日程", at(10, 15), at(10, 0))

	checkConflicts := func(t *testing.T, event map[string]any) {
		t.Helper()
		response := zeroLengthEventsResponse(t,
			zeroLengthEvent("a", "A", at(9, 30), at(10, 30)),
			event,
			zeroLengthEvent("b", "B", at(10, 15), at(11, 0)),
		)
		caller := &calendarSmartTestCaller{steps: map[string][]calendarSmartTestStep{"calendar/list_calendar_events": {{text: response}}}}
		data, _, err := runCalendarSmartCLI(t, caller, "calendar", "+conflicts")
		if err != nil {
			t.Fatal(err)
		}
		if data["eventCount"] != float64(3) || data["conflictCount"] != float64(1) {
			t.Fatalf("eventCount/conflictCount = %v/%v, want 3/1: %#v", data["eventCount"], data["conflictCount"], data)
		}
		conflicts, _ := data["conflicts"].([]any)
		if len(conflicts) != 1 {
			t.Fatalf("conflicts = %#v", data["conflicts"])
		}
		got := conflicts[0].(map[string]any)
		if got["a"] != "A（09:30-10:30）" || got["b"] != "B（10:15-11:00）" ||
			got["overlapStart"] != "10:15" || got["overlapEnd"] != "10:30" {
			t.Fatalf("conflict = %#v", got)
		}
	}
	t.Run("conflicts", func(t *testing.T) { checkConflicts(t, reminder) })
	t.Run("conflicts-reversed", func(t *testing.T) { checkConflicts(t, reversed) })

	checkFreeSlots := func(t *testing.T, event map[string]any) {
		t.Helper()
		response := zeroLengthEventsResponse(t,
			event,
			zeroLengthEvent("meeting", "Meeting", at(12, 0), at(13, 0)),
		)
		caller := &calendarSmartTestCaller{steps: map[string][]calendarSmartTestStep{"calendar/list_calendar_events": {{text: response}}}}
		data, _, err := runCalendarSmartCLI(t, caller, "calendar", "+free-slots")
		if err != nil {
			t.Fatal(err)
		}
		want := []any{
			map[string]any{"start": "09:00", "end": "12:00", "durationMin": float64(180)},
			map[string]any{"start": "13:00", "end": "18:00", "durationMin": float64(300)},
		}
		if !reflect.DeepEqual(data["freeSlots"], want) || data["slotCount"] != float64(2) {
			t.Fatalf("freeSlots = %#v, want %#v", data["freeSlots"], want)
		}
	}
	t.Run("free-slots", func(t *testing.T) { checkFreeSlots(t, reminder) })
	t.Run("free-slots-reversed", func(t *testing.T) { checkFreeSlots(t, reversed) })
}
