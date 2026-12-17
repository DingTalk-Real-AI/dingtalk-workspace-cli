// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0.

package helpers

import (
	"reflect"
	"strings"
	"testing"
	"time"

	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
)

func TestCrossPlatformCoverageOPT11AttendanceDays(t *testing.T) {
	local := time.FixedZone("business zone", 8*60*60)
	for _, tc := range []struct {
		input string
		want  string
	}{
		{"2026-04-02", "2026-04-02 00:00:00"},
		{"2026-04-02 23:59:59", "2026-04-02 00:00:00"},
		{"2026-04-01T16:00:00Z", "2026-04-02 00:00:00"},
		{"2026-04-01T15:59:59Z", "2026-04-01 00:00:00"},
		{"2026-02-30", ""},
	} {
		day, err := ParseAttendanceApprovalDay(tc.input, local)
		if tc.want == "" {
			if err == nil {
				t.Errorf("%q unexpectedly accepted", tc.input)
			}
		} else if err != nil || day.Format("2006-01-02 15:04:05") != tc.want {
			t.Errorf("%q produced %v, %v, want %q", tc.input, day, err, tc.want)
		}
	}

	caller, err := runAttendanceSearchCommand(t, "checkin", "records",
		"--operator-corp-id", "corp", "--operator-staff-id", "op",
		"--staff-ids", "u2,u1", "--start", "2026-04-01", "--end", "2026-04-02")
	if err != nil || len(caller.calls) != 1 {
		t.Fatalf("err=%v calls=%d", err, len(caller.calls))
	}
	want := map[string]any{"operatorCorpId": "corp", "operatorStaffId": "op",
		"staffIds": []string{"u2", "u1"}, "startTime": "2026-04-01 00:00:00",
		"endTime": "2026-04-02 23:59:59"}
	if got := caller.calls[0].args["QueryMcpUserRecordRequest"]; !reflect.DeepEqual(got, want) {
		t.Fatalf("request = %#v, want %#v", got, want)
	}
}

func TestCrossPlatformCoverageOPT11CheckinEndpointBounds(t *testing.T) {
	for _, tc := range []struct {
		input string
		end   bool
		want  string
	}{
		{"2026-04-01", false, "2026-04-01 00:00:00"},
		{"2026-04-01", true, "2026-04-01 23:59:59"},
		{"2026-04-02 00:00:00.123", true, "2026-04-02 00:00:00.123"},
		{"2026-02-30", true, ""},
	} {
		_, got, err := ParseAttendanceCheckinBound(tc.input, tc.end)
		if got != tc.want || (err != nil) != (tc.want == "") {
			t.Errorf("bound %q: got %q, %v, want %q", tc.input, got, err, tc.want)
		}
	}

	for _, tc := range []struct {
		name, start, end, wantStart, wantEnd, rejection string
	}{
		{"seven dates", "2026-04-01", "2026-04-07", "2026-04-01 00:00:00", "2026-04-07 23:59:59", ""},
		{"eight dates", "2026-04-01", "2026-04-08", "", "", "不能超过 7 天"},
		{"RFC3339 rejected", "2026-04-01T16:00:00Z", "2026-04-03", "", "", "--start"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			caller, err := runAttendanceSearchCommand(t, "checkin", "records",
				"--operator-corp-id", "corp", "--operator-staff-id", "op",
				"--staff-ids", "u1", "--start", tc.start, "--end", tc.end)
			if tc.rejection != "" {
				if err == nil || apperrors.ExitCode(err) != 3 || !strings.Contains(err.Error(), tc.rejection) || len(caller.calls) != 0 {
					t.Fatalf("err=%v calls=%d, want %q before business reads", err, len(caller.calls), tc.rejection)
				}
				return
			}
			if err != nil || len(caller.calls) != 1 {
				t.Fatalf("err=%v calls=%d, want one business read", err, len(caller.calls))
			}
			want := map[string]any{"operatorCorpId": "corp", "operatorStaffId": "op", "staffIds": []string{"u1"},
				"startTime": tc.wantStart, "endTime": tc.wantEnd}
			if got := caller.calls[0].args["QueryMcpUserRecordRequest"]; !reflect.DeepEqual(got, want) {
				t.Fatalf("request = %#v, want %#v", got, want)
			}
		})
	}
}

func TestCrossPlatformCoverageOPT11ApprovalListUsesDays(t *testing.T) {
	local := time.Local
	time.Local = time.FixedZone("business zone", 8*60*60)
	t.Cleanup(func() { time.Local = local })
	for _, tc := range []struct{ name, start, end string }{
		{"wall clock", "2026-04-01 23:59:59", "2026-04-02 00:00:01"},
		{"RFC3339", "2026-04-01T15:59:59Z", "2026-04-01T16:00:00Z"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			caller, err := runAttendanceSearchCommand(t, "approve", "list",
				"--users", "u1", "--types", "leave", "--start", tc.start, "--end", tc.end)
			if err != nil || len(caller.calls) != 1 {
				t.Fatalf("err=%v calls=%d, want one business read", err, len(caller.calls))
			}
			want := map[string]any{"userIds": []string{"u1"}, "bizTypes": []int{3},
				"fromDate": "2026-04-01 00:00:00", "toDate": "2026-04-02 00:00:00"}
			if got := caller.calls[0].args["QueryUserApproveRequest"]; !reflect.DeepEqual(got, want) {
				t.Fatalf("request = %#v, want %#v", got, want)
			}
		})
	}
}

func TestCrossPlatformCoverageOPT11NativeInvalidDates(t *testing.T) {
	for _, command := range []struct {
		name string
		args []string
	}{
		{"approval", []string{"approve", "list", "--users", "u1", "--types", "leave"}},
		{"checkin", []string{"checkin", "records", "--operator-corp-id", "corp", "--operator-staff-id", "op", "--staff-ids", "u1"}},
	} {
		for _, invalid := range []string{"start", "end"} {
			t.Run(command.name+"/"+invalid, func(t *testing.T) {
				start, end := "2026-04-01", "2026-04-02"
				if invalid == "start" {
					start = "2026-02-30"
				} else {
					end = "2026-02-30"
				}
				args := append(append([]string{}, command.args...), "--start", start, "--end", end)
				caller, err := runAttendanceSearchCommand(t, args...)
				if apperrors.ExitCode(err) != 3 || !strings.Contains(err.Error(), "--"+invalid) || len(caller.calls) != 0 {
					t.Fatalf("err=%v calls=%d, want validation of --%s before business reads", err, len(caller.calls), invalid)
				}
			})
		}
	}
}
