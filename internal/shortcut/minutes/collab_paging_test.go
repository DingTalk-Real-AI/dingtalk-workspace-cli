// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0

package minutes

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/helpers"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/shortcut"
)

func TestCrossPlatformCoverageCollabMinutesPageLimitContract(t *testing.T) {
	for _, cmd := range []shortcut.Shortcut{Search, ListMine, ListShared, ListAll} {
		if !slices.ContainsFunc(cmd.Constraints, func(c shortcut.Constraint) bool {
			return c.Kind == shortcut.ConstraintCustom && slices.Equal(c.Flags, []string{"page-all", "page-limit"}) && c.Description == "--page-limit 仅与 --page-all 一起使用"
		}) {
			t.Fatalf("%s lacks page-limit constraint", cmd.Command)
		}
		for _, name := range []string{"page-all", "page-limit"} {
			if !slices.ContainsFunc(cmd.Flags, func(f shortcut.Flag) bool {
				return f.Name == name && strings.Contains(f.Desc, minutesPageLimitRule)
			}) {
				t.Fatalf("%s --%s missing help", cmd.Command, name)
			}
		}
		_, _, err := runMinutesAlignmentCLI(t, &minutesE2ECaller{}, "minutes", cmd.Command, "--page-limit", "2")
		if apperrors.ExitCode(err) != 3 {
			t.Fatalf("%s: %v", cmd.Command, err)
		}
	}
}

func TestCrossPlatformCoverageCollabMinutesSearchScopeBudgets(t *testing.T) {
	const tool = "minutes/list_by_keyword_and_time_range"
	c := &minutesE2ECaller{responses: map[string][]string{tool: {
		`{"success":true,"result":{"itemList":[{"taskUuid":"m1"}],"hasNext":true,"nextToken":"mine2"}}`,
		`{"success":true,"result":{"itemList":[{"taskUuid":"m2"}],"hasNext":false}}`,
		`{"success":true,"result":{"itemList":[{"taskUuid":"s1"}],"hasNext":true,"nextToken":"shared2"}}`,
		`{"success":true,"result":{"itemList":[{"taskUuid":"s2"}],"hasNext":false}}`,
	}}}
	data, _, err := runMinutesAlignmentCLI(t, c, "minutes", "+search", "--scope", "all", "--page-all", "--page-limit", "2")
	calls := c.arguments[tool]
	if err != nil || len(calls) != 4 || data["complete"] != true || data["count"] != float64(4) || data["pages"] != float64(4) {
		t.Fatalf("calls=%v result=%v err=%v", calls, data, err)
	}
	ledger, _ := data["scopeLedger"].([]any)
	if len(ledger) != 2 {
		t.Fatalf("missing scope ledger: %v", data)
	}
	for i, want := range []struct{ scope, belonging, token string }{{"mine", "created", "mine2"}, {"shared", "shared", "shared2"}} {
		first, second := calls[2*i], calls[2*i+1]
		entry, _ := ledger[i].(map[string]any)
		if first["belongingConditionId"] != want.belonging || second["belongingConditionId"] != want.belonging ||
			first["nextToken"] != nil || second["nextToken"] != want.token || entry["scope"] != want.scope ||
			entry["pages"] != float64(2) || entry["complete"] != true {
			t.Fatalf("wrong budget or cursor for %s: calls=%v ledger=%v", want.scope, calls, ledger)
		}
	}
}

func TestCrossPlatformCoverageCollabMinutes(t *testing.T) {
	const tool = "minutes/list_by_keyword_and_time_range"
	c := &minutesE2ECaller{responses: map[string][]string{tool: {`{"success":true,"result":{"itemList":[{"taskUuid":"a"}],"hasNext":false}}`}}}
	data, _, err := runMinutesAlignmentCLI(t, c, "minutes", "+search")
	if err != nil || data["count"] != float64(1) || data["stopReason"] != "single_page" || data["complete"] != false {
		t.Fatal(data, err)
	}
}

func TestCrossPlatformCoverageCollabMinutesEmptyPages(t *testing.T) {
	const tool = "minutes/list_by_keyword_and_time_range"
	for _, tc := range []struct {
		command string
		count   int
	}{{"+list-mine", 0}, {"+list-mine", 1}, {"+list-all", 1}, {"+search", 1}} {
		t.Run(fmt.Sprintf("%s/prior=%d", tc.command, tc.count), func(t *testing.T) {
			var pages []string
			if tc.count == 1 {
				pages = append(pages, `{"success":true,"result":{"itemList":[{"taskUuid":"m"}],"hasNext":true,"nextToken":"c0"}}`)
			}
			for i := 1; i < 4; i++ {
				pages = append(pages, fmt.Sprintf(`{"success":true,"result":{"itemList":[],"hasNext":true,"nextToken":"c%d"}}`, i))
			}
			c := &minutesE2ECaller{responses: map[string][]string{tool: pages}}
			_, _, err := runMinutesAlignmentCLI(t, c, "minutes", tc.command, "--page-all")
			var api *apperrors.Error
			var failure *helpers.PagedReadFailure
			if c.counts[tool] != len(pages) || apperrors.ExitCode(err) != 1 || !errors.As(err, &api) || api.Reason != "empty_pages" || !errors.As(err, &failure) {
				t.Fatalf("calls=%d err=%v", c.counts[tool], err)
			}
			p := failure.PartialResult
			rows, _ := p["minutes"].([]map[string]any)
			if p["complete"] != false || p["stopReason"] != "empty_pages" || p["nextToken"] != nil || p["nextAction"] != nil ||
				len(rows) != tc.count || (tc.count == 1 && rows[0]["taskUuid"] != "m") {
				t.Fatalf("unexpected partial result: %v", p)
			}
		})
	}
}
