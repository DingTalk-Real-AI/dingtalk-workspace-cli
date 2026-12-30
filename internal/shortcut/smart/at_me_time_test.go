// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0

package smart

import (
	"errors"
	"testing"
	"time"

	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
)

func TestCrossPlatformCoverageAtMeTimeWindow(t *testing.T) {
	t.Setenv("DWS_TIMEZONE", "Asia/Shanghai")
	for _, tc := range []struct {
		start, end string
		from, to   string
	}{
		{"2026-12-20", "2026-12-21", "2026-12-20T00:00:00+08:00", "2026-12-21T23:59:59.999+08:00"},
		{"2026-12-21 10:00", "2026-12-21", "2026-12-21T10:00:00+08:00", "2026-12-21T23:59:59.999+08:00"},
		{"2026-12-21 10:00", "2026/12/21", "2026-12-21T10:00:00+08:00", "2026-12-21T23:59:59.999+08:00"},
		{"2026-12-21 10:00", "20261221", "2026-12-21T10:00:00+08:00", "2026-12-21T23:59:59.999+08:00"},
		{"20261220", "2026-12-21 00:00:00", "2026-12-20T00:00:00+08:00", "2026-12-21T00:00:00+08:00"},
		{"2026/12/20", "2026-12-21 14:30", "2026-12-20T00:00:00+08:00", "2026-12-21T14:30:00+08:00"},
		{"2026-12-21T00:00:00Z", "2026-12-21T00:00:00-05:00", "2026-12-21T00:00:00Z", "2026-12-21T05:00:00Z"},
		{"1700000000", "1700000000123", "2023-11-14T22:13:20Z", "2023-11-14T22:13:20.123Z"},
		{"1700000000000", "1700000001", "2023-11-14T22:13:20Z", "2023-11-14T22:13:21Z"},
	} {
		t.Run(tc.start+" to "+tc.end, func(t *testing.T) {
			from, err := time.Parse(time.RFC3339, tc.from)
			if err != nil {
				t.Fatal(err)
			}
			to, err := time.Parse(time.RFC3339, tc.to)
			if err != nil {
				t.Fatal(err)
			}
			checkAtMeWindow(t, from, to, "--start", tc.start, "--end", tc.end)
		})
	}
}

func TestCrossPlatformCoverageAtMeEndDaylightSaving(t *testing.T) {
	t.Setenv("DWS_TIMEZONE", "America/New_York")
	// March 8 has only 23 hours. Midnight and the end of the day have different offsets.
	start := time.Date(2026, 3, 8, 5, 0, 0, 0, time.UTC)
	end := time.Date(2026, 3, 9, 4, 0, 0, 0, time.UTC).Add(-time.Millisecond)
	checkAtMeWindow(t, start, end, "--start", "2026-03-08", "--end", "2026-03-08", "--page-all")
	weekStart := time.Date(2026, 3, 2, 5, 0, 0, 0, time.UTC).Add(-time.Millisecond)
	checkAtMeWindow(t, weekStart, end, "--end", "20260308")
}

func checkAtMeWindow(t *testing.T, start, end time.Time, flags ...string) {
	t.Helper()
	caller := &localSearchTimeCaller{}
	args := append([]string{"chat", "+at-me", "--no-reactions"}, flags...)
	_, code, err := runLocalSearchTimeCLI(t, caller, args...)
	if err != nil || code != 0 || len(caller.args) != 1 ||
		caller.args[0]["startTime"] != start.UnixMilli() || caller.args[0]["endTime"] != end.UnixMilli() {
		t.Fatalf("%v: want [%d,%d], got calls=%v exit=%d err=%v", flags, start.UnixMilli(), end.UnixMilli(), caller.args, code, err)
	}
}

func TestCrossPlatformCoverageAtMeInvalidWindowBeforeLookup(t *testing.T) {
	t.Setenv("DWS_TIMEZONE", "Asia/Shanghai")
	for _, flags := range [][]string{
		{"--start", "20260230"}, {"--end", "20260231"},
		{"--start", "123456789"}, {"--end", "12345678901"}, {"--end", "123456789012"},
		{"--start", "12345678901234"}, {"--end", "1"},
		{"--start", " "}, {"--end", ""}, {"--end", " \t "},
		{"--start", "2026-12-22", "--end", "2026-12-21"},
		{"--start", "2026-12-21 10:00", "--end", "2026-12-21 00:00:00"},
		{"--start", "2026-12-21", "--end", "2026-12-21T00:00:00+08:00"},
		{"--days", "2", "--start", "2026-12-20"}, {"--days", "7", "--end", "2026-12-21"},
	} {
		caller := &localSearchTimeCaller{}
		args := append([]string{"chat", "+at-me", "--group", "fixture group"}, flags...)
		_, code, err := runLocalSearchTimeCLI(t, caller, args...)
		var typed *apperrors.Error
		if code != 3 || !errors.As(err, &typed) || typed.Category != apperrors.CategoryValidation || len(caller.args) != 0 {
			t.Fatalf("%v: want validation before MCP, got exit=%d err=%v calls=%v", flags, code, err, caller.args)
		}
	}
}
