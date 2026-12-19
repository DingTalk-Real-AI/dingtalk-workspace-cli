// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package smart

import (
	"bytes"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/helpers"
)

func TestCrossPlatformCoverageChatMembersPageAll(t *testing.T) {
	for _, tc := range []struct {
		name       string
		group      string
		flags      []string
		finalPage  string
		failAt     int
		wantIDs    []string
		wantStop   string
		wantCursor string
	}{
		{"group A", "group-a", []string{"--page-all"}, "complete", 0, []string{"group-a-1", "group-a-2"}, "source_complete", ""},
		{"group B", "group-b", []string{"--page-all"}, "complete", 0, []string{"group-b-1", "group-b-2"}, "source_complete", ""},
		{"default group A", "group-a", nil, "complete", 0, []string{"group-a-1", "group-a-2"}, "source_complete", ""},
		{"later read failure", "group-a", []string{"--page-all"}, "", 2, []string{"group-a-1"}, "read_failure", "group-a-next"},
		{"repeated cursor", "group-b", []string{"--page-all"}, "repeat", 0, []string{"group-b-1", "group-b-2"}, "pagination_error", "group-b-next"},
		{"page limit", "group-a", []string{"--page-all", "--page-limit", "1"}, "", 0, []string{"group-a-1"}, "page_limit", "group-a-next"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			token := tc.group + "-next"
			pages := []string{fmt.Sprintf(`{"result":{"hasMore":true,"nextCursor":%q,"list":[{"memberEmpName":"同名成员","openDingtalkId":%q}]}}`, token, tc.group+"-1")}
			cursors := []string{"0"}
			if tc.wantStop != "page_limit" {
				cursors = append(cursors, token)
			}
			switch tc.finalPage {
			case "complete":
				pages = append(pages, fmt.Sprintf(`{"result":{"hasMore":false,"list":[{"openDingtalkId":%q},{"memberEmpName":"同名成员","openDingtalkId":%q}]}}`, tc.group+"-1", tc.group+"-2"))
			case "repeat":
				pages = append(pages, fmt.Sprintf(`{"result":{"hasMore":true,"nextCursor":%q,"list":[{"openDingtalkId":%q}]}}`, token, tc.group+"-2"))
			}

			const memberTool = "chat/get_group_members"
			const botTool = "bot/list_group_bots"
			caller := &smartCoverageCaller{
				responses: map[string][]string{
					memberTool: pages,
					botTool:    {fmt.Sprintf(`{"result":{"bots":[{"robotCode":%q}]}}`, tc.group+"-bot")},
				},
				failAt: map[string]int{memberTool: tc.failAt},
			}
			helpers.InitDepsForTest(t, caller)
			root := newPlatformCoverageRoot()
			var out bytes.Buffer
			root.SetOut(&out)
			root.SetArgs(append([]string{"chat", "+chat-members-list", "--conversation-id", tc.group}, tc.flags...))
			if err := corecmd.ExecuteForTest(root); err != nil {
				t.Fatal(err)
			}

			wantArgs := map[string][]map[string]any{
				memberTool: {},
				botTool:    {{"openConversationId": tc.group}},
			}
			for _, cursor := range cursors {
				wantArgs[memberTool] = append(wantArgs[memberTool], map[string]any{"openconversation_id": tc.group, "cursor": cursor})
			}
			if !reflect.DeepEqual(caller.arguments, wantArgs) {
				t.Fatalf("MCP arguments = %#v, want %#v", caller.arguments, wantArgs)
			}

			var payload struct {
				ConversationID             string
				Users                      []struct{ OpenDingtalkID string }
				Bots                       []struct{ RobotCode string }
				Buckets                    map[string]struct{ StopReason string }
				Complete, Partial, HasMore bool
				NextCursor                 string
				FailedCount                int
			}
			if err := json.Unmarshal(out.Bytes(), &payload); err != nil {
				t.Fatal(err)
			}
			ids := make([]string, 0, len(payload.Users))
			for _, member := range payload.Users {
				ids = append(ids, member.OpenDingtalkID)
			}
			wantFailures := 0
			if tc.wantStop == "read_failure" || tc.wantStop == "pagination_error" {
				wantFailures = 1
			}
			if payload.ConversationID != tc.group || !reflect.DeepEqual(ids, tc.wantIDs) ||
				len(payload.Bots) != 1 || payload.Bots[0].RobotCode != tc.group+"-bot" ||
				payload.Complete != (tc.wantStop == "source_complete") || payload.Partial != (wantFailures > 0) ||
				payload.FailedCount != wantFailures || payload.HasMore != (tc.wantCursor != "") ||
				payload.NextCursor != tc.wantCursor || payload.Buckets["users"].StopReason != tc.wantStop {
				t.Fatalf("unexpected member result: %s", out.String())
			}
		})
	}
}

func TestCrossPlatformCoverageChatMembersPageAllRejectsSinglePage(t *testing.T) {
	caller := &smartCoverageCaller{}
	helpers.InitDepsForTest(t, caller)
	root := newPlatformCoverageRoot()
	root.SetArgs([]string{"chat", "+chat-members-list", "--conversation-id", "group-a", "--page-all", "--single-page"})
	err := corecmd.ExecuteForTest(root)
	if err == nil || apperrors.ExitCode(err) != 3 ||
		!strings.Contains(err.Error(), "page-all") || !strings.Contains(err.Error(), "single-page") {
		t.Fatalf("expected flag conflict with exit 3, got %v", err)
	}
	if len(caller.arguments) != 0 {
		t.Fatalf("flag conflict made MCP calls: %#v", caller.arguments)
	}
}
