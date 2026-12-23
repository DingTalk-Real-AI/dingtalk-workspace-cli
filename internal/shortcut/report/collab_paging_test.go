// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0

package report

import (
	"errors"
	"testing"
	"time"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/helpers"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/shortcut"
)

func TestCrossPlatformCoverageCollabReport(t *testing.T) {
	const empty = `{"success":true,"result":[],"hasMore":false}`
	const more = `{"success":true,"result":[{"reportId":"r"}],"hasMore":true,"nextCursor":2}`
	for _, d := range []shortcut.Shortcut{InboxList, OutboxList} {
		tool := "get_received_report_list"
		if d.Command == OutboxList.Command {
			tool = "get_send_report_list"
		}
		args := []string{"--start", "2026-01-01T00:00:00Z", "--end", "2026-03-02T00:00:00Z"}
		for _, tc := range []struct {
			responses []string
			args      []string
			partial   bool
		}{{[]string{empty, empty, empty}, args, false}, {[]string{empty}, append(args, "--page-all", "--page-limit", "1"), false}, {[]string{more, empty, empty, empty}, append(args, "--page-all"), false}, {[]string{more}, append(args, "--page-all"), true}, {[]string{empty}, args, true}} {
			c := &reportCoverageCaller{responses: map[string][]string{tool: tc.responses}}
			_, err := runReportCoverage(t, d, c, tc.args...)
			if tc.partial {
				var f *helpers.PagedReadFailure
				if !errors.As(err, &f) || f.PartialResult["complete"] != false {
					t.Fatal(err)
				}
				continue
			}
			if err != nil || len(c.history) != len(tc.responses) {
				t.Fatal(c.history, err)
			}
			for _, call := range c.history {
				if call.args["endTime"].(int64)-call.args["startTime"].(int64) > int64(20*24*time.Hour/time.Millisecond) {
					t.Fatal(call)
				}
			}
		}
		if _, err := runReportCoverage(t, d, &reportCoverageCaller{}, "--start", args[1], "--end", "2026-07-01T00:00:00Z"); err == nil {
			t.Fatal("181 days")
		}
	}
	d := InboxList
	d.OutputRollout = output.RolloutLegacyOnly
	c := &reportCoverageCaller{responses: map[string][]string{"get_received_report_list": {more}}}
	if _, err := runReportCoverage(t, d, c); err != nil {
		t.Fatal(err)
	}
	a := c.history[0].args
	if a["endTime"].(int64)-a["startTime"].(int64) != int64(7*24*time.Hour/time.Millisecond) {
		t.Fatal(a)
	}
}
