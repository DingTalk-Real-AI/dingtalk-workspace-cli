// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.

package chat

import (
	"encoding/json"
	"io"
	"slices"
	"strings"
	"testing"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/helpers"
)

func TestCrossPlatformCoverageMessagesSendGroupRoles(t *testing.T) {
	const roleFlag = "--at-open-group-role-ids"
	const member = fixtureCurrentDOpenID
	mixedBody := "<@roleB> <@roleA> <@" + member + "> <@all> 请确认"
	for _, tc := range []struct {
		name, contentFlag, body string
		args                    []string
		roles                   []string
		wantErr                 string
	}{
		{name: "text with group role requires markdown", contentFlag: "--text", body: "<@roleA> 请确认",
			args: []string{roleFlag, "roleA"}, wantErr: "请用 --markdown"},
		{name: "markdown", contentFlag: "--markdown", body: "<@roleA> 请确认", args: []string{roleFlag, "roleA"}, roles: []string{"roleA"}},
		{name: "markdown with member, everyone, and repeated roles", contentFlag: "--markdown", body: mixedBody,
			args: []string{roleFlag, "roleB, roleA ,roleB", "--at-open-dingtalk-ids", member, "--at-all"}, roles: []string{"roleB", "roleA"}},
		{name: "opaque role with a member-like ID", contentFlag: "--markdown", body: "<@" + member + "> 请确认",
			args: []string{roleFlag, member}, roles: []string{member}},
		{name: "legacy text", contentFlag: "--text", body: "普通消息"},
		{name: "legacy markdown", contentFlag: "--markdown", body: "## 周报"},
		{name: "explicit empty", contentFlag: "--markdown", body: "hi", args: []string{roleFlag, ""}, wantErr: "不接受空值"},
		{name: "blank element", contentFlag: "--markdown", body: "<@roleA>", args: []string{roleFlag, "roleA, "}, wantErr: "不接受空值"},
		{name: "bare role mention", contentFlag: "--markdown", body: "@roleA", args: []string{roleFlag, "roleA"}, wantErr: "缺少群身份占位符"},
		{name: "undeclared role", contentFlag: "--markdown", body: "<@roleA> <@roleB>", args: []string{roleFlag, "roleA"}, wantErr: "未声明"},
		{name: "everyone without flag", contentFlag: "--markdown", body: "<@roleA> <@all>", args: []string{roleFlag, "roleA"}, wantErr: "必须同时指定 --at-all"},
		{name: "everyone is reserved", contentFlag: "--markdown", body: "<@all>", args: []string{roleFlag, "all"}, wantErr: "保留值 all"},
		{name: "direct message", contentFlag: "--markdown", body: "<@roleA>",
			args: []string{"--open-dingtalk-id", member, roleFlag, "roleA"}, wantErr: "仅支持 user 群聊"},
		{name: "image", contentFlag: "--media-id", body: "media", args: []string{roleFlag, "roleA"}, wantErr: "仅支持 user 群聊"},
		{name: "bot", contentFlag: "--text", body: "<@roleA>", args: []string{"--as", "bot", "--robot-code", "robot", roleFlag, "roleA"}, wantErr: "仅支持 user 群聊"},
		{name: "webhook", contentFlag: "--text", body: "<@roleA>", args: []string{"--as", "webhook", "--webhook-token", "fixture", roleFlag, "roleA"}, wantErr: "仅支持 user 群聊"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fake := &larkAlignmentCaller{}
			helpers.InitDeps(fake)
			root := newPlatformCoverageRoot()
			root.SetOut(io.Discard)
			args := []string{"chat", "+messages-send", "--yes", tc.contentFlag, tc.body}
			if !slices.Contains(tc.args, "--open-dingtalk-id") && !slices.Contains(tc.args, "--webhook-token") {
				args = append(args, "--chat-id", "cid")
			}
			root.SetArgs(append(args, tc.args...))
			err := corecmd.ExecuteForTest(root)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) || len(fake.calls) != 0 {
					t.Fatalf("expected %q before any call, got error=%v calls=%v", tc.wantErr, err, fake.calls)
				}
				return
			}
			if err != nil || len(fake.calls) != 1 || fake.calls[0].tool != "send_personal_message" {
				t.Fatalf("expected one send_personal_message call, got error=%v calls=%v", err, fake.calls)
			}
			params := fake.calls[0].args
			value, present := params["atOpenGroupRoleIds"]
			ids, _ := value.([]string)
			if present != (len(tc.roles) > 0) || !slices.Equal(ids, tc.roles) {
				t.Fatalf("atOpenGroupRoleIds = %#v (present=%t), want %v", value, present, tc.roles)
			}
			var content map[string]string
			bodyKey := strings.TrimPrefix(tc.contentFlag, "--")
			if params["msgType"] != bodyKey {
				t.Fatalf("msgType = %v, want %q", params["msgType"], bodyKey)
			}
			if bodyKey == "text" {
				bodyKey = "content"
			} else {
				bodyKey = "text"
			}
			if err := json.Unmarshal([]byte(params["content"].(string)), &content); err != nil || content[bodyKey] != tc.body {
				t.Fatalf("sent content = %v (error=%v), want body %q", content, err, tc.body)
			}
			if tc.body == mixedBody {
				users, _ := params["atOpenDingTalkIds"].([]string)
				if !slices.Equal(users, []string{member}) || params["atAll"] != true {
					t.Fatalf("member and everyone mentions not preserved: %v", params)
				}
			}
		})
	}
}
