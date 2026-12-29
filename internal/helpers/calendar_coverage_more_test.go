package helpers

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"slices"
	"testing"
	"time"

	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/spf13/cobra"
)

func newRecurrenceTestCommand() *cobra.Command {
	cmd := &cobra.Command{Use: "event"}
	cmd.Flags().String("recurrence-type", "", "")
	cmd.Flags().Int("recurrence-interval", 0, "")
	cmd.Flags().String("recurrence-days-of-week", "", "")
	cmd.Flags().Int("recurrence-day-of-month", 0, "")
	cmd.Flags().String("recurrence-index", "", "")
	cmd.Flags().String("recurrence-first-day-of-week", "", "")
	cmd.Flags().String("recurrence-range-type", "", "")
	cmd.Flags().String("recurrence-end-date", "", "")
	cmd.Flags().Int("recurrence-count", 0, "")
	return cmd
}

func TestCrossPlatformCoverageCalendarMeetingRoomHintCoverage(t *testing.T) {
	for _, message := range []string{"plain", "所选组织不支持预定钉钉会议室", `{"errorCode": "400056"}`, `{"errorCode":"400056"}`} {
		_ = isMeetingRoomDisabledError(message)
	}
	ordinary := errors.New("ordinary")
	if withMeetingRoomDisabledHint(nil) != nil || withMeetingRoomDisabledHint(ordinary) != ordinary {
		t.Fatal("ordinary error wrapping changed")
	}
	cli := &CLIError{Message: "plain", Suggestion: "old"}
	_ = withMeetingRoomDisabledHint(cli)
	cli = &CLIError{Message: `{"errorCode":"400056"}`, Suggestion: "old"}
	_ = withMeetingRoomDisabledHint(cli)
}

func installCalendarCaller(t *testing.T, caller *helpersCoreCaller) {
	t.Helper()
	installHelpersCoreDeps(t, caller)
	deps.Out.w = io.Discard
	deps.Out.errW = io.Discard
	oldArgs := os.Args
	os.Args = []string{"dws", "calendar"}
	t.Cleanup(func() { os.Args = oldArgs })
}

func TestCrossPlatformCoverageCalendarSearchResponseCoverage(t *testing.T) {
	caller := &helpersCoreCaller{format: "json", result: textToolResult(`{"result":{"rooms":[]}}`)}
	installCalendarCaller(t, caller)
	cmd := &cobra.Command{Use: "search"}
	cmd.SetContext(context.Background())
	args := map[string]any{"startTime": time.Now().UnixMilli(), "endTime": time.Now().Add(time.Hour).UnixMilli()}

	for _, raw := range []string{"", `{`, `{"result":{"rooms":[]}}`, `{"rooms":[]}`} {
		caller.err = nil
		caller.result = textToolResult(raw)
		for _, format := range []string{"json", "raw", "table", "unknown"} {
			caller.format = format
			_ = callSearchRoomsByName(cmd, args)
			_ = callMeetingRoomSearchResult(cmd, args, false, false, false)
		}
	}
	caller.err = errors.New(`{"errorCode":"400056"}`)
	_ = callSearchRoomsByName(cmd, args)
	_ = callMeetingRoomSearchResult(cmd, args, true, true, true)
}

func TestCrossPlatformCoverageCalendarRangeAttachmentCoverage(t *testing.T) {
	now := time.Now().UnixMilli()
	for _, tc := range []struct{ start, end, corrected bool }{
		{false, false, false}, {false, true, false}, {true, false, false}, {true, true, false}, {true, true, true},
	} {
		hint := map[string]any{}
		attachRoomSearchRange(hint, map[string]any{"startTime": now, "endTime": now + 1000}, tc.start, tc.end, tc.corrected)
	}
	attachRoomSearchRange(map[string]any{}, map[string]any{}, false, false, false)
	attachRoomSearchRange(map[string]any{}, map[string]any{"startTime": now}, false, false, false)

	newRangeCommand := func() *cobra.Command {
		cmd := &cobra.Command{Use: "events"}
		for _, name := range []string{"start", "time-min", "min-time", "start-time", "startTime", "start_time", "start-date", "startDate", "end", "time-max", "max-time", "end-time", "endTime", "end_time", "end-date", "endDate"} {
			cmd.Flags().String(name, "", "")
		}
		return cmd
	}
	for _, tc := range []struct{ start, end bool }{{}, {start: true}, {end: true}, {start: true, end: true}} {
		cmd := newRangeCommand()
		if tc.start {
			_ = cmd.Flags().Set("start", "value")
		}
		if tc.end {
			_ = cmd.Flags().Set("endDate", "value")
		}
		for _, parsed := range []map[string]any{{}, {"result": map[string]any{}}} {
			attachCalendarSearchRange(parsed, cmd, map[string]any{"startTime": now, "endTime": now + 1000})
		}
	}
	attachCalendarSearchRange(map[string]any{}, nil, map[string]any{})
	attachCalendarSearchRange(map[string]any{}, nil, map[string]any{"startTime": now})
}

func TestCrossPlatformCoverageCalendarEventProjection(t *testing.T) {
	const rows = `[{"id":"b","start":{"dateTime":"2026-01-02T04:00:00Z"}},{},null,{"id":""},{"id":"a","start":{"dateTime":"2026-01-02T03:00:00Z"}}]`
	const placeholder = `[{"attendees":null,"categories":null,"meetingRooms":null,"reminders":null}]`
	for _, tc := range []struct {
		name, tool, rows, pagination string
		wantIDs                      []string
		wantInvalid                  []int
	}{
		{"sorted with original row numbers", "list_calendar_events", rows, `"hasMore":false`, []string{"a", "b"}, []int{2, 3, 4}},
		{"instance output unchanged", "list_event_instances", rows, `"hasMore":false`, []string{"a", "b"}, nil},
		{"terminal placeholder", "list_calendar_events", placeholder, `"hasMore":false`, nil, nil},
		{"nonterminal placeholder", "list_calendar_events", placeholder, `"hasMore":true,"nextCursor":"p2"`, nil, []int{1}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := `{"success":true,"result":{"events":` + tc.rows + "," + tc.pagination + "}}"
			installCalendarCaller(t, &helpersCoreCaller{format: "json", result: textToolResult(raw)})
			var buf bytes.Buffer
			deps.Out.w = &buf
			cmd := &cobra.Command{Use: "list"}
			cmd.SetContext(context.Background())
			if err := callSortedCalendarEvents(cmd, tc.tool, nil); err != nil {
				t.Fatal(err)
			}
			var out struct {
				Result struct {
					Events           []struct{ ID string }
					InvalidEventRows []int
				}
			}
			if err := json.Unmarshal(buf.Bytes(), &out); err != nil {
				t.Fatal(err)
			}
			var ids []string
			for _, event := range out.Result.Events {
				ids = append(ids, event.ID)
			}
			if out.Result.Events == nil || !slices.Equal(ids, tc.wantIDs) || !slices.Equal(out.Result.InvalidEventRows, tc.wantInvalid) {
				t.Fatalf("unexpected projection: %s", buf.String())
			}
		})
	}
}

func TestCrossPlatformCoverageCalendarBusyAndEventResponseCoverage(t *testing.T) {
	caller := &helpersCoreCaller{format: "json"}
	installCalendarCaller(t, caller)
	cmd := &cobra.Command{Use: "events"}
	cmd.Flags().String("start", "", "")
	cmd.Flags().String("end", "", "")
	cmd.SetContext(context.Background())
	args := map[string]any{"startTime": time.Now().UnixMilli(), "endTime": time.Now().Add(time.Hour).UnixMilli()}
	responses := []string{
		"", `{`, `{}`,
		`{"result":["bad",{"scheduleItems":"bad"},{"scheduleItems":["bad",{}, {"status":null},{"status":""},{"status":"busy"}]}]}`,
		`{"result":{"events":["bad",{}, {"id":null},{"id":""},{"id":"later","start":{"dateTime":"2026-01-02T04:00:00Z"}},{"id":"earlier","start":{"dateTime":"2026-01-02T03:00:00Z"}}],"nextCursor":"next"}}`,
	}
	for _, raw := range responses {
		caller.result = textToolResult(raw)
		caller.err = nil
		for _, format := range []string{"json", "raw", "table", "unknown"} {
			caller.format = format
			_ = callFilteredBusyStatus(cmd, args)
			_ = callSortedCalendarEvents(cmd, "list_events", args)
		}
	}
	caller.err = errors.New("failed")
	_ = callFilteredBusyStatus(cmd, args)
	_ = callSortedCalendarEvents(cmd, "list_events", args)
	caller.err = nil
	caller.dry = true
	_ = callSortedCalendarEvents(cmd, "list_events", args)

	for _, event := range []any{
		"bad", map[string]any{}, map[string]any{"start": "bad"},
		map[string]any{"start": map[string]any{"dateTime": "bad"}},
		map[string]any{"created": float64(2)}, map[string]any{"updated": float64(3)},
	} {
		_ = calendarEventSortKey(event)
	}
}

func TestCrossPlatformCoverageBuildRecurrenceCoverage(t *testing.T) {
	_ = buildReminders("5,bad,0,10")
	if recurrence, err := buildRecurrence(newRecurrenceTestCommand()); err != nil || recurrence != nil {
		t.Fatalf("empty recurrence = %#v, %v", recurrence, err)
	}
	cases := []map[string]string{
		{"recurrence-type": "daily"},
		{"recurrence-type": "invalid", "recurrence-interval": "1", "recurrence-range-type": "noEnd"},
		{"recurrence-type": "daily", "recurrence-interval": "1", "recurrence-range-type": "invalid"},
		{"recurrence-type": "daily", "recurrence-interval": "1", "recurrence-range-type": "noEnd", "recurrence-first-day-of-week": "monday"},
		{"recurrence-type": "weekly", "recurrence-interval": "1", "recurrence-range-type": "noEnd"},
		{"recurrence-type": "weekly", "recurrence-interval": "1", "recurrence-range-type": "noEnd", "recurrence-days-of-week": "monday"},
		{"recurrence-type": "absoluteMonthly", "recurrence-interval": "1", "recurrence-range-type": "noEnd"},
		{"recurrence-type": "absoluteYearly", "recurrence-interval": "1", "recurrence-range-type": "noEnd", "recurrence-day-of-month": "15"},
		{"recurrence-type": "relativeMonthly", "recurrence-interval": "1", "recurrence-range-type": "noEnd", "recurrence-days-of-week": "monday"},
		{"recurrence-type": "relativeMonthly", "recurrence-interval": "1", "recurrence-range-type": "noEnd", "recurrence-days-of-week": "monday", "recurrence-index": "first"},
		{"recurrence-type": "daily", "recurrence-interval": "1", "recurrence-range-type": "endDate"},
		{"recurrence-type": "daily", "recurrence-interval": "1", "recurrence-range-type": "endDate", "recurrence-end-date": "bad"},
		{"recurrence-type": "daily", "recurrence-interval": "1", "recurrence-range-type": "endDate", "recurrence-end-date": "2026-12-31T23:59:59+08:00"},
		{"recurrence-type": "daily", "recurrence-interval": "1", "recurrence-range-type": "numbered"},
		{"recurrence-type": "daily", "recurrence-interval": "1", "recurrence-range-type": "numbered", "recurrence-count": "10"},
	}
	for _, values := range cases {
		cmd := newRecurrenceTestCommand()
		for name, value := range values {
			_ = cmd.Flags().Set(name, value)
		}
		_, _ = buildRecurrence(cmd)
	}
}

func TestCrossPlatformCoverageCalendarUnknownFallbackCoverage(t *testing.T) {
	root := &cobra.Command{Use: "calendar"}
	group := newGroupCommand(&cobra.Command{Use: "room"})
	known := &cobra.Command{Use: "search", Aliases: []string{"find"}}
	hidden := &cobra.Command{Use: "secret", Hidden: true}
	group.AddCommand(known, hidden)
	root.AddCommand(group)
	var structured *apperrors.Error
	if err := group.RunE(group, []string{"searhc"}); !errors.As(err, &structured) || structured.Reason != "unknown_subcommand" {
		t.Fatalf("typed group recovery = %#v", err)
	}
	if err := group.RunE(group, nil); err != nil {
		t.Fatalf("group help = %v", err)
	}

	hint := calendarInfoHintSubCmd("query", "use search")
	group.AddCommand(hint)
	if err := hint.RunE(hint, nil); err == nil {
		t.Fatal("calendar compatibility hint succeeded")
	}
}
