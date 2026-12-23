// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0

package calendar

import (
	"errors"
	"testing"

	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
)

func TestCrossPlatformCoverageFreebusyRejectsUnconfirmedUsers(t *testing.T) {
	for _, tc := range []struct {
		name, reply string
		wantError   bool
	}{
		{"both readable", `{"success":true,"result":[{"userId":"u1","scheduleItems":[{"status":null,"start":{"dateTime":null},"end":null}]},{"userId":"u2","scheduleItems":[]}]}`, false},
		{"unrecognized user", `{"success":true,"result":[{"userId":"u1","scheduleItems":[]},{"userId":null,"scheduleItems":[{"status":null,"start":null,"end":null}]}]}`, true},
		{"unreadable user", `{"success":true,"result":[{"userId":"u1","scheduleItems":[]},{"userId":"u2","error":"denied","scheduleItems":[]}]}`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			caller := &calendarCoverageCaller{responses: map[string][]string{"query_busy_status": {tc.reply}}}
			err := runCalendarCoverage(t, BusySearch, caller, "--users", "u1,u2", "--start", calendarCoverageStart, "--end", calendarCoverageEnd)
			if tc.wantError {
				var typed *apperrors.Error
				if !errors.As(err, &typed) || typed.Reason != "busy_status_unread" {
					t.Fatalf("error = %v, want busy_status_unread", err)
				}
			} else if err != nil {
				t.Fatalf("verified users should be reported free: %v", err)
			}
		})
	}
}
