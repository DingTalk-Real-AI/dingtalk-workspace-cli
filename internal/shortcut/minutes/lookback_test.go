// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0

package minutes

import (
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/shortcut"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/testseam"
)

func TestCrossPlatformCoverageMinutesLookback(t *testing.T) {
	const tool = "minutes/list_by_keyword_and_time_range"
	const last = `{"success":true,"result":{"itemList":[{"taskUuid":"b","title":"周会"}],"hasNext":false}}`
	const first = `{"success":true,"result":{"itemList":[{"taskUuid":"a","title":"周会"}],"hasNext":true,"nextToken":"n2"}}`
	for _, leaf := range []string{"+search", "+list-all"} {
		t.Run(leaf, func(t *testing.T) {
			for _, days := range []int{1, 10, shortcut.MaxLookbackDays} {
				caller := &minutesE2ECaller{responses: map[string][]string{tool: {last}}}
				before := time.Now().UnixMilli()
				payload, _, err := runMinutesAlignmentCLI(t, caller, "minutes", leaf, "--days", strconv.Itoa(days))
				calls := caller.arguments[tool]
				if err != nil || len(calls) != 1 || calls[0]["belongingConditionId"] != "noLimit" || payload["complete"] != false {
					t.Fatalf("--days %d: calls=%v payload=%v err=%v", days, calls, payload, err)
				}
				end, ok := calls[0]["createTimeEnd"].(float64)
				if !ok || int64(end) < before || int64(end) > time.Now().UnixMilli() {
					t.Fatalf("expected current end in milliseconds, got %v", calls[0])
				}
				start := time.UnixMilli(int64(end)).AddDate(0, 0, -days)
				if calls[0]["createTimeStart"] != float64(start.UnixMilli()) {
					t.Fatalf("--days %d: want start %v, got %v", days, start, calls[0])
				}
				if leaf == "+list-all" && payload["nextAction"] != "dws minutes +list-all --page-all --days "+strconv.Itoa(days) {
					t.Fatalf("lost time window in next action: %v", payload)
				}
			}

			caller := &minutesE2ECaller{responses: map[string][]string{tool: {first, last, last}}}
			payload, _, err := runMinutesAlignmentCLI(t, caller, "minutes", leaf, "--days", "10", "--query", "周会", "--page-all")
			calls := caller.arguments[tool]
			if err != nil || len(calls) != 3 || calls[1]["nextToken"] != "n2" || payload["complete"] != true || payload["count"] != float64(2) {
				t.Fatalf("expected two distinct IDs across pages and scopes: calls=%v payload=%v err=%v", calls, payload, err)
			}
			for i, scope := range []string{"created", "created", "shared"} {
				call := calls[i]
				if call["belongingConditionId"] != scope || call["keyword"] != "周会" ||
					call["createTimeStart"] == nil || call["createTimeStart"] != calls[0]["createTimeStart"] ||
					call["createTimeEnd"] == nil || call["createTimeEnd"] != calls[0]["createTimeEnd"] {
					t.Fatalf("inconsistent query across pages: %v", calls)
				}
			}
		})
	}
}

func TestCrossPlatformCoverageMinutesLookbackValidation(t *testing.T) {
	for _, leaf := range []string{"+search", "+list-all", "+list-mine"} {
		for _, args := range [][]string{
			{"--days", "0"}, {"--days", "-1"}, {"--days", "3651"}, {"--days", "abc"},
			{"--days", "10", "--start", "2026-08-01"}, {"--days", "10", "--end", "2026-08-02"},
			{"--days", "10", "--start="}, {"--days", "10", "--page-limit", "2"},
		} {
			caller := &minutesE2ECaller{}
			_, _, err := runMinutesAlignmentCLI(t, caller, append([]string{"minutes", leaf}, args...)...)
			if apperrors.ExitCode(err) != apperrors.ExitCodeValidation || len(caller.counts) != 0 {
				t.Fatalf("%s %v: expected validation before dispatch, err=%v calls=%v", leaf, args, err, caller.counts)
			}
			if len(args) > 2 && strings.HasPrefix(args[2], "--start") && !strings.Contains(err.Error(), "--days") {
				t.Fatalf("missing --days conflict: %v", err)
			}
		}
	}
}

func TestCrossPlatformCoverageMinutesListTimePages(t *testing.T) {
	const tool = "minutes/list_by_keyword_and_time_range"
	const first = `{"success":true,"result":{"itemList":[{"taskUuid":"a"}],"hasNext":true,"nextToken":"n2"}}`
	const last = `{"success":true,"result":{"itemList":[{"taskUuid":"b"}],"hasNext":false}}`
	for _, tc := range []struct {
		leaf   string
		scopes []string
	}{
		{"+list-all", []string{"created", "created", "shared", "shared"}},
		{"+list-mine", []string{"created", "created"}},
	} {
		caller := &minutesE2ECaller{responses: map[string][]string{tool: {first, last, first, last}}}
		payload, _, err := runMinutesAlignmentCLI(t, caller, "minutes", tc.leaf, "--start", "1795708800123", "--end", "2026-12-20T00:00:00+08:00", "--page-all")
		calls := caller.arguments[tool]
		if err != nil || len(calls) != len(tc.scopes) || payload["complete"] != true {
			t.Fatalf("%s calls=%v payload=%v err=%v", tc.leaf, calls, payload, err)
		}
		for i, scope := range tc.scopes {
			call := calls[i]
			if call["belongingConditionId"] != scope || call["createTimeStart"] != float64(1795708800123) ||
				call["createTimeEnd"] != float64(time.Date(2026, 12, 19, 16, 0, 0, 0, time.UTC).UnixMilli()) ||
				(i%2 == 1) != (call["nextToken"] == "n2") {
				t.Fatalf("%s page %d lost range or cursor: %v", tc.leaf, i, call)
			}
		}
	}
}

func TestCrossPlatformCoverageMinutesListMidnightTransitions(t *testing.T) {
	const tool = "minutes/list_by_keyword_and_time_range"
	const last = `{"success":true,"result":{"itemList":[],"hasNext":false}}`
	for _, tc := range []struct {
		zone, date string
		start, end int64 // UTC milliseconds, inclusive
	}{
		// Santiago skips 00:00 on Sep 6. The first valid time is 01:00 (04:00 UTC).
		{"America/Santiago", "2026-09-05", 1788580800000, 1788667199999},
		{"America/Santiago", "2026-09-06", 1788667200000, 1788749999999},
		// Amman repeats 00:00 on Oct 29. Use the first occurrence (21:00 UTC).
		{"Asia/Amman", "2021-10-28", 1635368400000, 1635454799999},
		{"Asia/Amman", "2021-10-29", 1635454800000, 1635544799999},
	} {
		t.Run(tc.zone+"/"+tc.date, func(t *testing.T) {
			loc, err := time.LoadLocation(tc.zone)
			if err != nil {
				t.Fatal(err)
			}
			testseam.Swap(t, &time.Local, loc)
			for _, leaf := range []string{"+list-all", "+list-mine"} {
				caller := &minutesE2ECaller{responses: map[string][]string{tool: {last}}}
				_, _, err := runMinutesAlignmentCLI(t, caller, "minutes", leaf, "--start", tc.date, "--end", tc.date)
				calls := caller.arguments[tool]
				if err != nil || len(calls) != 1 || calls[0]["createTimeStart"] != float64(tc.start) || calls[0]["createTimeEnd"] != float64(tc.end) {
					t.Errorf("%s want [%d, %d], got %v, err=%v", leaf, tc.start, tc.end, calls, err)
				}
			}
		})
	}
}

func TestCrossPlatformCoverageMinutesListPreviewFilters(t *testing.T) {
	const tool = "minutes/list_by_keyword_and_time_range"
	const last = `{"success":true,"result":{"itemList":[],"hasNext":false}}`
	caller := &minutesE2ECaller{responses: map[string][]string{tool: {last}}}
	payload, _, err := runMinutesAlignmentCLI(t, caller, "minutes", "+list-all",
		"--start", "2026-12-01", "--end", "2026-12-20", "--query", "O'Neil $Q", "--limit", "7", "--cursor", "n1")
	want := `dws minutes +list-all --page-all --start "2026-12-01" --end "2026-12-20" --query 'O'\''Neil $Q' --limit 7`
	if runtime.GOOS == "windows" {
		want = `dws minutes +list-all --page-all --start "2026-12-01" --end "2026-12-20" --query REPLACE_QUERY --limit 7`
	}
	if err != nil || payload["nextAction"] != want {
		t.Fatalf("want %q, got %v, err=%v", want, payload["nextAction"], err)
	}
	if calls := caller.arguments[tool]; len(calls) != 1 || calls[0]["keyword"] != "O'Neil $Q" {
		t.Fatalf("preview must send the original keyword: %v", calls)
	}
}

func TestCrossPlatformCoverageMinutesListQueryArg(t *testing.T) {
	for _, goos := range []string{"windows", "linux", "darwin"} {
		if got := minutesListQueryArg(goos, "Q4-review_2"); got != "Q4-review_2" {
			t.Errorf("%s changed a simple query to %q", goos, got)
		}
	}
	for _, tc := range []struct{ query, posix string }{
		{"", "''"}, {"Q4 review", "'Q4 review'"}, {"周会", "'周会'"},
		{"a&b", "'a&b'"}, {"a|b", "'a|b'"}, {"a^b", "'a^b'"},
		{"a<b", "'a<b'"}, {"a>b", "'a>b'"}, {`a"b`, `'a"b'`}, {"a'b", `'a'\''b'`},
		{"$Q", "'$Q'"}, {"%PATH%", "'%PATH%'"}, {"!Q!", "'!Q!'"}, {"@args", "@args"},
	} {
		if got := minutesListQueryArg("windows", tc.query); got != "REPLACE_QUERY" {
			t.Errorf("Windows inlined %q as %q", tc.query, got)
		}
		if got := minutesListQueryArg("linux", tc.query); got != tc.posix {
			t.Errorf("POSIX query %q: got %q, want %q", tc.query, got, tc.posix)
		}
	}
}

func TestCrossPlatformCoverageMinutesListTimeBounds(t *testing.T) {
	const tool = "minutes/list_by_keyword_and_time_range"
	const last = `{"success":true,"result":{"itemList":[],"hasNext":false}}`
	loc, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	testseam.Swap(t, &time.Local, loc)
	for _, tc := range []struct {
		date  string
		hours int
	}{{"2026-03-08", 23}, {"2026-11-01", 25}} {
		start, err := time.ParseInLocation(time.DateOnly, tc.date, loc)
		if err != nil {
			t.Fatal(err)
		}
		caller := &minutesE2ECaller{responses: map[string][]string{tool: {last}}}
		payload, _, err := runMinutesAlignmentCLI(t, caller, "minutes", "+list-all", "--start", tc.date+" 00:00", "--end", tc.date)
		calls := caller.arguments[tool]
		wantEnd := start.Add(time.Duration(tc.hours)*time.Hour).UnixMilli() - 1
		if err != nil || len(calls) != 1 || calls[0]["createTimeStart"] != float64(start.UnixMilli()) || calls[0]["createTimeEnd"] != float64(wantEnd) ||
			payload["nextAction"] != `dws minutes +list-all --page-all --start "`+tc.date+` 00:00" --end "`+tc.date+`"` {
			t.Fatalf("%s calls=%v payload=%v err=%v", tc.date, calls, payload, err)
		}
	}
	for _, tc := range []struct {
		args       []string
		start, end any
	}{
		{nil, nil, nil},
		{[]string{"--start", "2026-12-01"}, float64(time.Date(2026, 12, 1, 0, 0, 0, 0, loc).UnixMilli()), nil},
		{[]string{"--end", "1795708800123"}, nil, float64(1795708800123)},
		{[]string{"--end", "1970-01-01T00:00:00Z"}, nil, float64(0)},
	} {
		caller := &minutesE2ECaller{responses: map[string][]string{tool: {last}}}
		_, _, err := runMinutesAlignmentCLI(t, caller, append([]string{"minutes", "+list-mine", "--cursor", "n1"}, tc.args...)...)
		calls := caller.arguments[tool]
		if err != nil || len(calls) != 1 || calls[0]["nextToken"] != "n1" || calls[0]["createTimeStart"] != tc.start || calls[0]["createTimeEnd"] != tc.end {
			t.Fatalf("%v calls=%v err=%v", tc.args, calls, err)
		}
	}
	for _, args := range [][]string{
		{"--start="}, {"--end", "2026-02-29"}, {"--start", "179570880000x"},
		{"--start", "2026-12-02", "--end", "2026-12-01"},
	} {
		caller := &minutesE2ECaller{}
		_, _, err := runMinutesAlignmentCLI(t, caller, append([]string{"minutes", "+list-all"}, args...)...)
		if apperrors.ExitCode(err) != 3 || len(caller.counts) != 0 {
			t.Fatalf("%v err=%v calls=%v", args, err, caller.counts)
		}
	}
}
