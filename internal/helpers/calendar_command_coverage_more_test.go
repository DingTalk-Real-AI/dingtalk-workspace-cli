package helpers

import (
	"errors"
	"testing"
	"time"

	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/spf13/cobra"
)

func TestCrossPlatformCoverageCalendarEventListDateRange(t *testing.T) {
	for _, tc := range []struct {
		zone, start, end, wantStart, wantEnd string
	}{
		{"Asia/Shanghai", "2026-12-20", "2026-12-21", "2026-12-19T16:00:00Z", "2026-12-21T16:00:00Z"},
		{"UTC", "2026-12-20", "20261220", "2026-12-20T00:00:00Z", "2026-12-21T00:00:00Z"},
		{"UTC", "2026-12-20", "2026-12-20 23:59:59", "2026-12-20T00:00:00Z", "2026-12-20T23:59:59Z"},
		{"America/Santiago", "2026-09-06", "2026/09/06", "2026-09-06T04:00:00Z", "2026-09-07T03:00:00Z"},
		{"Asia/Amman", "2021-10-29", "2021-10-29", "2021-10-28T21:00:00Z", "2021-10-29T22:00:00Z"},
	} {
		t.Run(tc.zone+"/"+tc.end, func(t *testing.T) {
			t.Setenv("DWS_TIMEZONE", tc.zone)
			caller := &scriptedToolCaller{}
			installScriptedCaller(t, caller)
			err := executeFilterCoverage(t, newCalendarCommand(), "event", "list", "--start", tc.start, "--end", tc.end)
			if err != nil || caller.calls != 1 || caller.tool != "list_calendar_events" {
				t.Fatalf("event list: err=%v calls=%v", err, caller.toolLog)
			}
			for key, want := range map[string]string{"startTime": tc.wantStart, "endTime": tc.wantEnd} {
				ms, ok := caller.args[key].(int64)
				if !ok || time.UnixMilli(ms).UTC().Format(time.RFC3339Nano) != want {
					t.Fatalf("%s = %v, want %s", key, caller.args[key], want)
				}
			}
		})
	}
	caller := &scriptedToolCaller{}
	installScriptedCaller(t, caller)
	err := executeFilterCoverage(t, newCalendarCommand(), "event", "list", "--start", "2026-12-21", "--end", "2026-12-20")
	if apperrors.ExitCode(err) != 3 || caller.calls != 0 {
		t.Fatalf("reversed date range: err=%v calls=%v", err, caller.toolLog)
	}
}

func TestCrossPlatformCoverageCalendarCreateDateRange(t *testing.T) {
	caller := &scriptedToolCaller{}
	installScriptedCaller(t, caller)
	err := executeFilterCoverage(t, newCalendarCommand(), "event", "create", "--title", "all day",
		"--is-all-day", "--start", "2026-12-20", "--end", "2026-12-21")
	if err != nil || caller.calls != 1 || caller.tool != "create_calendar_event" ||
		caller.args["startDateTime"] != "2026-12-20" || caller.args["endDateTime"] != "2026-12-21" {
		t.Fatalf("all-day create: err=%v calls=%v args=%v", err, caller.toolLog, caller.args)
	}
}

func TestCrossPlatformCoverageCalendarOptionalFlagsRemainingCoverage(t *testing.T) {
	installScriptedCaller(t, &scriptedToolCaller{dry: true})
	start := "2030-01-01T09:00:00+08:00"
	end := "2030-01-01T10:00:00+08:00"
	if err := executeFilterCoverage(t, newCalendarCommand(),
		"event", "create", "--title", "meeting", "--start", start, "--end", end,
		"--rich-text-desc", "rich", "--location", "room", "--free-busy", "busy",
		"--calendar-id", "calendar", "--remind-minutes", "5,10",
	); err != nil {
		t.Fatalf("event create options: %v", err)
	}
	if err := executeFilterCoverage(t, newCalendarCommand(), "event", "respond", "--id", "event", "--status", "accepted", "--calendar-id", "calendar"); err != nil {
		t.Fatalf("event response calendar: %v", err)
	}
	if err := executeFilterCoverage(t, newCalendarCommand(), "attendee", "list", "--event", "event", "--calendar-id", "calendar"); err != nil {
		t.Fatalf("attendee list calendar: %v", err)
	}
	if err := executeFilterCoverage(t, newCalendarCommand(), "attendee", "add", "--event", "event"); err == nil {
		t.Fatal("attendee add without users returned nil")
	}
	if err := executeFilterCoverage(t, newCalendarCommand(), "attendee", "add", "--event", "event", "--attendees", "u1", "--calendar-id", "calendar"); err != nil {
		t.Fatalf("attendee add calendar: %v", err)
	}
	if err := executeFilterCoverage(t, newCalendarCommand(), "attendee", "delete", "--event", "event"); err == nil {
		t.Fatal("attendee delete without users returned nil")
	}
	if err := executeFilterCoverage(t, newCalendarCommand(), "attendee", "delete", "--event", "event", "--attendees", "u1", "--calendar-id", "calendar"); err != nil {
		t.Fatalf("attendee delete calendar: %v", err)
	}
	if err := executeFilterCoverage(t, newCalendarCommand(), "busy", "search", "--users", "u1", "--start", end, "--end", start); err == nil {
		t.Fatal("reversed busy range returned nil")
	}
	if err := executeFilterCoverage(t, newCalendarCommand(), "attachment", "add", "--event", "event", "--files", "file:report.pdf", "--calendar-id", "calendar"); err != nil {
		t.Fatalf("attachment calendar: %v", err)
	}
}

func TestCrossPlatformCoverageCalendarUnknownFlagAndSuggestionRemainingCoverage(t *testing.T) {
	root := &cobra.Command{Use: "calendar"}
	group := newGroupCommand(&cobra.Command{Use: "room"})
	group.SuggestionsMinimumDistance = 3
	group.AddCommand(&cobra.Command{Use: "search", SuggestFor: []string{"serach"}, Run: func(*cobra.Command, []string) {}})
	root.AddCommand(group)
	err := group.RunE(group, []string{"serach"})
	var structured *apperrors.Error
	if !errors.As(err, &structured) || structured.Reason != "unknown_subcommand" {
		t.Fatalf("typed suggestion fallback: %#v", err)
	}
}
