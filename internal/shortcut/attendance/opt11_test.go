// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0.

package attendance

import (
	"context"
	"io"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/helpers"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/shortcut"
)

func TestCrossPlatformCoverageOPT11UserCardinality(t *testing.T) {
	for _, tc := range []struct {
		name string
		leaf shortcut.Shortcut
		args []string
		want any
	}{
		{"batch canonical", CheckResult, []string{"--users", "u2,u1"}, []string{"u2", "u1"}},
		{"batch alias", CheckResult, []string{"--user", "u2,u1"}, []string{"u2", "u1"}},
		{"batch conflict", CheckResult, []string{"--users", "u1", "--user", "u2"}, nil},
		{"summary canonical", GetSummary, []string{"--user", "u1"}, "u1"},
		{"summary alias", GetSummary, []string{"--users", "u2"}, "u2"},
		{"summary alias multiple", GetSummary, []string{"--users", "u1,u2"}, nil},
		{"summary canonical multiple", GetSummary, []string{"--user", "u1,u2"}, nil},
		{"summary conflict", GetSummary, []string{"--user", "u1", "--users", "u2"}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			args := append([]string{}, tc.args...)
			response := `{"success":true,"result":[]}`
			if tc.leaf.Command == GetSummary.Command {
				args = append(args, "--date", "2026-04-01", "--stats-type", "week")
				response = `{"success":true,"result":{"days":1}}`
			} else {
				args = append(args, "--start", "2026-04-01", "--end", "2026-04-02")
			}
			caller := &attendanceCoverageCaller{text: response}
			helpers.InitDepsForTest(t, caller)
			cmd := corecmd.New(shortcut.FromShortcut(tc.leaf))
			cmd.SetArgs(args)
			cmd.SetOut(io.Discard)
			cmd.SetErr(io.Discard)
			ctx, _ := output.WithResultStore(context.Background())
			cmd.SetContext(ctx)
			err := corecmd.ExecuteForTest(cmd)
			if tc.want == nil {
				if apperrors.ExitCode(err) != 3 || caller.calls != 0 {
					t.Fatalf("err=%v calls=%d, want validation before business reads", err, caller.calls)
				}
				return
			}
			if err != nil || caller.calls != 1 {
				t.Fatalf("err=%v calls=%d, want one business read", err, caller.calls)
			}
			got := caller.arguments[0]["userId"]
			if tc.leaf.Command == CheckResult.Command {
				got = caller.arguments[0]["QueryCheckResultRequest"].(map[string]any)["userIds"]
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("user argument = %#v, want %#v", got, tc.want)
			}
		})
	}
}

func TestCrossPlatformCoverageOPT11ShortcutDateRequests(t *testing.T) {
	local := time.Local
	time.Local = time.FixedZone("business zone", 8*60*60)
	t.Cleanup(func() { time.Local = local })
	for _, tc := range []struct {
		name       string
		leaf       shortcut.Shortcut
		start, end string
		want       map[string]any
		rejection  string
	}{
		{
			name: "seven dates", leaf: GetCheckinRecord, start: "2026-04-01", end: "2026-04-07",
			want: map[string]any{"operatorCorpId": "corp", "operatorStaffId": "op",
				"staffIds": []string{"u2", "u1"}, "startTime": "2026-04-01 00:00:00", "endTime": "2026-04-07 23:59:59"},
		},
		{name: "eight dates", leaf: GetCheckinRecord, start: "2026-04-01", end: "2026-04-08", rejection: "不能超过 7 天"},
		{name: "checkin RFC3339 rejected", leaf: GetCheckinRecord, start: "2026-04-01T16:00:00Z", end: "2026-04-03", rejection: "--start"},
		{
			name: "approval RFC3339 across midnight", leaf: ListApprove, start: "2026-04-01T15:59:59Z", end: "2026-04-01T16:00:00Z",
			want: map[string]any{"userIds": []string{"u1"}, "bizTypes": []int{3},
				"fromDate": "2026-04-01 00:00:00", "toDate": "2026-04-02 00:00:00"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			args := []string{"--start", tc.start, "--end", tc.end}
			response, request := `{"success":true,"result":[]}`, "QueryUserApproveRequest"
			if tc.leaf.Command == GetCheckinRecord.Command {
				args = append(args, "--operator-corp-id", "corp", "--operator-staff-id", "op", "--staff-ids", "u2,u1")
				response, request = `{"success":true,"result":{"list":[]}}`, "QueryMcpUserRecordRequest"
			} else {
				args = append(args, "--users", "u1", "--types", "leave")
			}
			caller := &attendanceCoverageCaller{text: response}
			helpers.InitDepsForTest(t, caller)
			cmd := corecmd.New(shortcut.FromShortcut(tc.leaf))
			cmd.SetArgs(args)
			cmd.SetOut(io.Discard)
			cmd.SetErr(io.Discard)
			ctx, _ := output.WithResultStore(context.Background())
			cmd.SetContext(ctx)
			err := corecmd.ExecuteForTest(cmd)
			if tc.rejection != "" {
				if err == nil || apperrors.ExitCode(err) != 3 || !strings.Contains(err.Error(), tc.rejection) || caller.calls != 0 {
					t.Fatalf("err=%v calls=%d, want %q before business reads", err, caller.calls, tc.rejection)
				}
				return
			}
			if err != nil || caller.calls != 1 {
				t.Fatalf("err=%v calls=%d, want one business read", err, caller.calls)
			}
			if got := caller.arguments[0][request]; !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("request = %#v, want %#v", got, tc.want)
			}
		})
	}
}

func TestCrossPlatformCoverageOPT11ShortcutRejectsInvalidCheckinBounds(t *testing.T) {
	for _, invalid := range []string{"start", "end"} {
		t.Run(invalid, func(t *testing.T) {
			flags := map[string]string{"operator-corp-id": "corp", "operator-staff-id": "op",
				"staff-ids": "u1", "start": "2026-04-01", "end": "2026-04-02"}
			flags[invalid] = "2026-02-30"
			if err := GetCheckinRecord.Validate(attendanceRuntimeForTest(t, GetCheckinRecord, flags)); err == nil || !strings.Contains(err.Error(), "--"+invalid) {
				t.Fatalf("validation error = %v, want error for --%s", err, invalid)
			}
			// The framework would stop at Validate. Exercise Execute's guard separately.
			caller, err := executeAttendanceResponse(t, GetCheckinRecord, flags, "")
			if err == nil || !strings.Contains(err.Error(), "--"+invalid) || caller.calls != 0 {
				t.Fatalf("err=%v calls=%d, want validation of --%s before business reads", err, caller.calls, invalid)
			}
		})
	}
}
