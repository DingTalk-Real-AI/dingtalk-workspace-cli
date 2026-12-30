// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0.

package cmdutil

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/spf13/cobra"
)

func TestCrossPlatformCoverageFlexibleTimeZones(t *testing.T) {
	for _, tc := range []struct{ zone, input, want string }{
		{"Asia/Shanghai", "2026-12-09T20:00:00Z", "2026-12-09T20:00:00Z"},
		{"America/New_York", "2026-12-09T23:01:02.123456-07:00", "2026-12-09T23:01:02.123456-07:00"},
		{"America/New_York", "2026-11-20", "2026-11-20T00:00:00-05:00"},
		{"", "2026-11-20 13:42", "2026-11-20T13:42:00+08:00"},
		{"", "20261120", "2026-11-20T00:00:00+08:00"},
		{"invalid/zone", "1774332000", "2026-03-24T06:00:00Z"},
		{"invalid/zone", "1774332000000", "2026-03-24T06:00:00Z"},
	} {
		t.Setenv("DWS_TIMEZONE", tc.zone)
		got, err := ParseFlexibleTime("start", tc.input)
		if err != nil || got.Format(time.RFC3339Nano) != tc.want {
			t.Fatalf("%q in %s = %v, %v; want %s", tc.input, tc.zone, got, err, tc.want)
		}
	}
	for _, tc := range []struct{ zone, value string }{{"", ""}, {"", "invalid"}, {"bad/zone", "2026-11-20"}} {
		t.Setenv("DWS_TIMEZONE", tc.zone)
		_, err := ParseISOTimeToMillis("end", tc.value)
		var classified timeInputError
		if !errors.As(err, &classified) || classified.ExitCode() != 3 || classified.ErrorCategory() != "validation" {
			t.Fatalf("unclassified %v", err)
		}
	}
}

func TestCrossPlatformCoverageCalendarListBoundary(t *testing.T) {
	for _, tc := range []struct{ zone, flag, value, want string }{
		{"America/Santiago", "start", "2026-09-06", "2026-09-06T01:00:00-03:00"},
		{"America/Santiago", "end", "2026/09/05", "2026-09-06T01:00:00-03:00"},
		{"America/Santiago", "end", "20260906", "2026-09-07T00:00:00-03:00"},
		{"Asia/Amman", "start", "2021-10-29", "2021-10-29T00:00:00+03:00"},
		{"Asia/Amman", "end", "2021-10-28", "2021-10-29T00:00:00+03:00"},
		{"", "end", " '2026-12-31' ", "2027-01-01T00:00:00+08:00"},
		{"", "end", "2026-12-20 00:00", "2026-12-20T00:00:00+08:00"},
		{"invalid/zone", "end", "1774332000", "2026-03-24T06:00:00Z"},
		{"invalid/zone", "end", "1774332000123", "2026-03-24T06:00:00.123Z"},
	} {
		t.Setenv("DWS_TIMEZONE", tc.zone)
		want, err := time.Parse(time.RFC3339, tc.want)
		if err != nil {
			t.Fatal(err)
		}
		got, err := ParseCalendarListBoundary(tc.flag, tc.value)
		if err != nil || got != want.UnixMilli() {
			t.Errorf("--%s %q in %s = %v, %v, want %s", tc.flag, tc.value, tc.zone, got, err, tc.want)
		}
	}
	t.Setenv("DWS_TIMEZONE", "UTC")
	if _, err := ParseCalendarListBoundary("end", "2026-02-29"); err == nil {
		t.Fatal("accepted an invalid date")
	}
	if ms, err := ParseISOTimeToMillis("end", "2026-12-21"); err != nil || ms != time.Date(2026, 12, 21, 0, 0, 0, 0, time.UTC).UnixMilli() {
		t.Fatalf("shared parser moved a date-only end: %d, %v", ms, err)
	}
}

func TestCrossPlatformCoverageCalendarListDayWindow(t *testing.T) {
	for _, tc := range []struct {
		zone, now, start, end string
		days                  int
	}{
		{"", "2026-12-31T16:00:00Z", "2027-01-01T00:00:00+08:00", "2027-01-02T00:00:00+08:00", 0},
		{"America/Santiago", "2026-09-06T12:00:00Z", "2026-09-06T01:00:00-03:00", "2026-09-07T00:00:00-03:00", 0},
		{"America/Santiago", "2026-09-02T12:00:00Z", "2026-09-02T00:00:00-04:00", "2026-09-06T01:00:00-03:00", 3},
		{"Asia/Amman", "2021-10-28T22:30:00Z", "2021-10-29T00:00:00+03:00", "2021-10-30T00:00:00+02:00", 0},
		{"Asia/Amman", "2021-10-21T12:00:00Z", "2021-10-21T00:00:00+03:00", "2021-10-29T00:00:00+03:00", 7},
	} {
		t.Run(tc.zone+"/"+tc.now, func(t *testing.T) {
			t.Setenv("DWS_TIMEZONE", tc.zone)
			now, err := time.Parse(time.RFC3339, tc.now)
			if err != nil {
				t.Fatal(err)
			}
			start, end, err := CalendarListDayWindow(now, tc.days)
			if err != nil {
				t.Fatal(err)
			}
			for want, got := range map[string]int64{tc.start: start, tc.end: end} {
				bound, err := time.Parse(time.RFC3339, want)
				if err != nil || got != bound.UnixMilli() {
					t.Fatalf("boundary = %v, want %s (%v)", time.UnixMilli(got).UTC(), want, err)
				}
			}
		})
	}
	t.Setenv("DWS_TIMEZONE", "bad/zone")
	if _, _, err := CalendarListDayWindow(time.Now(), 0); err == nil {
		t.Fatal("accepted invalid timezone")
	}
	t.Setenv("DWS_TIMEZONE", "UTC")
	if _, _, err := CalendarListDayWindow(time.Unix(253402300800, 0), 0); err == nil {
		t.Fatal("accepted a date outside the four-digit year range")
	}
}

func TestCrossPlatformCoverageGlobalFlagSuggestionDistance(t *testing.T) {
	root := &cobra.Command{Use: "dws"}
	root.PersistentFlags().String("client-id", "", "")
	leaf := &cobra.Command{Use: "list"}
	root.AddCommand(leaf)
	leaf.InheritedFlags()
	for _, tc := range []struct {
		name    string
		suggest bool
	}{{"clint-id", true}, {"parent-id", false}, {"dient-id", false}} {
		fix := SuggestFlagFix(leaf, fmt.Errorf("unknown flag: --%s", tc.name))
		if strings.Contains(fix.Suggestion, "Did you mean --client-id") != tc.suggest || fix.AutoFixFlag != "" {
			t.Fatalf("%s: %+v", tc.name, fix)
		}
	}
}
