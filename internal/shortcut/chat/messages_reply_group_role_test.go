// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");
package chat

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/helpers"
)

func TestCrossPlatformCoverageMessagesReplyGroupRolesSingleChat(t *testing.T) {
	const member = fixtureCurrentDOpenID
	source := `{"result":[{"openMessageId":"msg","openConversationId":"cid","senderOpenDingTalkId":"` + member + `"}]}`
	singleInfo := `{"success":true,"result":{"conversationInfo":{"openConversationId":"cid","singleChat":true}}}`

	t.Run("derived single chat with group roles rejected before any write", func(t *testing.T) {
		f := &larkAlignmentCaller{responses: map[string]string{
			"im/list_messages_by_ids":    source,
			"chat/get_conversation_info": singleInfo,
		}}
		out, err := runChatParity(t, f, "+messages-reply", "--message-id", "msg", "--dry-run",
			"--text", "<@roleA> 请确认", "--at-open-group-role-ids", "roleA")
		writeCount := 0
		for _, call := range f.calls {
			if strings.Contains(call.tool, "send") || strings.Contains(call.tool, "convert") {
				writeCount++
			}
		}
		if err == nil || !strings.Contains(err.Error(), "不支持单聊") || writeCount != 0 {
			t.Fatalf("expected single-chat rejection before any write, got error=%v output=%s writes=%d", err, out, writeCount)
		}
	})

	t.Run("conversation info read failure blocks the reply before any write", func(t *testing.T) {
		f := &larkAlignmentCaller{
			responses:         map[string]string{"im/list_messages_by_ids": source},
			failProductToolAt: map[string]int{"chat/get_conversation_info": 1},
		}
		out, err := runChatParity(t, f, "+messages-reply", "--message-id", "msg", "--yes",
			"--text", "<@roleA> 请确认", "--at-open-group-role-ids", "roleA")
		writeCount := 0
		for _, call := range f.calls {
			if strings.Contains(call.tool, "send") || strings.Contains(call.tool, "convert") {
				writeCount++
			}
		}
		if err == nil || !strings.Contains(err.Error(), "已阻断") || writeCount != 0 {
			t.Fatalf("conversation info read failure must block the group-role reply before any write: error=%v output=%s writes=%d", err, out, writeCount)
		}
	})

	t.Run("empty conversation payloads block the reply before any write", func(t *testing.T) {
		for name, info := range map[string]string{
			"empty text response":    "",
			"empty object":           `{}`,
			"missing result field":   `{"success":true}`,
			"empty result object":    `{"success":true,"result":{}}`,
			"empty conversationInfo": `{"success":true,"result":{"conversationInfo":{}}}`,
		} {
			t.Run(name, func(t *testing.T) {
				f := &larkAlignmentCaller{
					responses: map[string]string{"im/list_messages_by_ids": source, "chat/get_conversation_info": info},
				}
				out, err := runChatParity(t, f, "+messages-reply", "--message-id", "msg", "--yes",
					"--text", "<@roleA> 请确认", "--at-open-group-role-ids", "roleA")
				writeCount := 0
				for _, call := range f.calls {
					if strings.Contains(call.tool, "send") || strings.Contains(call.tool, "convert") {
						writeCount++
					}
				}
				if err == nil || !strings.Contains(err.Error(), "返回内容缺失") || writeCount != 0 {
					t.Fatalf("missing conversation payload must block the group-role reply before any write: error=%v output=%s writes=%d", err, out, writeCount)
				}
			})
		}
	})

	t.Run("derived single chat without the flag keeps old behavior", func(t *testing.T) {
		f := &larkAlignmentCaller{responses: map[string]string{"im/list_messages_by_ids": source}}
		out, err := runChatParity(t, f, "+messages-reply", "--message-id", "msg", "--dry-run",
			"--text", "收到")
		if err != nil {
			t.Fatalf("ordinary single-chat reply must stay unchanged: %v\n%s", err, out)
		}
		if strings.Contains(out, "atOpenGroupRoleIds") {
			t.Fatalf("single-chat dry-run leaked group role params: %s", out)
		}
	})
}

func TestCrossPlatformCoverageMessagesReplyGroupRoles(t *testing.T) {
	const member = fixtureCurrentDOpenID
	source := `{"result":[{"openMessageId":"msg","openConversationId":"cid","senderOpenDingTalkId":"` + member + `"}]}`

	for _, tc := range []struct {
		name    string
		args    []string
		roles   []string
		wantErr string
	}{
		{name: "group role array", args: []string{
			"--text", "<@roleA> 请确认", "--at-open-group-role-ids", "roleA"},
			roles: []string{"roleA"}},
		{name: "mixed member everyone and repeated roles", args: []string{
			"--text", "<@roleB> <@roleA> <@" + member + "> <@all> 请确认",
			"--at-open-dingtalk-ids", member, "--at-all", "--at-open-group-role-ids", "roleB, roleA ,roleB"},
			roles: []string{"roleB", "roleA"}},
		{name: "mismatched placeholder", args: []string{
			"--text", "hi", "--at-open-group-role-ids", "roleA"}, wantErr: "缺少群身份占位符"},
		{name: "undeclared role", args: []string{
			"--text", "<@roleA> <@roleB>", "--at-open-group-role-ids", "roleA"}, wantErr: "未声明"},
		{name: "explicit empty", args: []string{
			"--text", "<@roleA>", "--at-open-group-role-ids", ""}, wantErr: "不接受空值"},
		{name: "blank element", args: []string{
			"--text", "<@roleA>", "--at-open-group-role-ids", "roleA, "}, wantErr: "不接受空值"},
		{name: "everyone is reserved", args: []string{
			"--text", "<@all>", "--at-all", "--at-open-group-role-ids", "all"}, wantErr: "保留值 all"},
		{name: "everyone without flag", args: []string{
			"--text", "<@roleA> <@all>", "--at-open-group-role-ids", "roleA"}, wantErr: "必须同时指定 --at-all"},
		{name: "bot rejected", args: []string{
			"--as", "bot", "--robot-code", "r", "--text", "<@roleA>", "--at-open-group-role-ids", "roleA"},
			wantErr: "仅支持个人普通群引用回复"},
		{name: "thread rejected", args: []string{
			"--reply-in-thread", "--text", "<@roleA>", "--at-open-group-role-ids", "roleA"},
			wantErr: "仅支持个人普通群引用回复"},
		{name: "single chat rejected", args: []string{
			"--open-dingtalk-id", member, "--text", "<@roleA>", "--at-open-group-role-ids", "roleA"},
			wantErr: "不支持单聊"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := &larkAlignmentCaller{responses: map[string]string{"im/list_messages_by_ids": source}}
			args := append([]string{"+messages-reply", "--message-id", "msg", "--dry-run"}, tc.args...)
			out, err := runChatParity(t, f, args...)
			writeCount := 0
			for _, call := range f.calls {
				if strings.Contains(call.tool, "send") || strings.Contains(call.tool, "convert") {
					writeCount++
				}
			}
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) || writeCount != 0 {
					t.Fatalf("expected %q before any write, got error=%v output=%s writes=%d", tc.wantErr, err, out, writeCount)
				}
				return
			}
			if err != nil || writeCount != 0 {
				t.Fatalf("dry-run must not write: error=%v writes=%d", err, writeCount)
			}
			var result map[string]any
			if err := json.Unmarshal([]byte(out), &result); err != nil {
				t.Fatal(err)
			}
			arguments := result["arguments"].(map[string]any)
			rolesRaw, _ := arguments["atOpenGroupRoleIds"].([]any)
			var got []string
			for _, role := range rolesRaw {
				got = append(got, role.(string))
			}
			if len(got) != len(tc.roles) {
				t.Fatalf("atOpenGroupRoleIds = %v, want %v", got, tc.roles)
			}
			for i, role := range tc.roles {
				if got[i] != role {
					t.Fatalf("atOpenGroupRoleIds = %v, want %v", got, tc.roles)
				}
			}
			contentEnvelope, _ := arguments["content"].(string)
			var quoteContent map[string]any
			if err := json.Unmarshal([]byte(contentEnvelope), &quoteContent); err != nil {
				t.Fatalf("reply content is not a quote envelope: %v", err)
			}
			body, _ := quoteContent["content"].(string)
			for _, role := range tc.roles {
				if !strings.Contains(body, "<@"+role+">") {
					t.Fatalf("sent content lost role placeholder %s: %q", role, body)
				}
			}
			if strings.Contains(out, helpers.GroupRoleMentionFlag) {
				t.Fatalf("internal flag name leaked into payload: %s", out)
			}
		})
	}
}
