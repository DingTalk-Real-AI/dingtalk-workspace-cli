// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0

package minutes

import (
	"strconv"
	"strings"
	"testing"
	"time"

	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/shortcut"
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
	for _, leaf := range []string{"+search", "+list-all"} {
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
			if leaf == "+search" && len(args) > 2 && strings.HasPrefix(args[2], "--start") && !strings.Contains(err.Error(), "--days") {
				t.Fatalf("missing --days conflict: %v", err)
			}
		}
	}
}
