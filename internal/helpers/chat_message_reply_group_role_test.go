package helpers

import (
	"context"
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"
)

func TestCrossPlatformCoverageChatNativeReplyGroupRolesSingleChat(t *testing.T) {
	previousDeps, previousArgs := deps, os.Args
	os.Args = []string{"dws", "chat"}
	t.Cleanup(func() { deps, os.Args = previousDeps, previousArgs })

	base := []string{"--conversation-id=cid", "--ref-msg-id=mid", "--ref-sender=" + helperCurrentDOpenID}

	t.Run("dry run skips the single chat conversation read", func(t *testing.T) {
		caller := &scriptedToolCaller{dry: true}
		installScriptedCaller(t, caller)
		if err := rejectGroupRoleReplyTarget(context.Background(), "cid"); err != nil {
			t.Fatalf("dry run must pass without reading: %v", err)
		}
		if caller.calls != 0 {
			t.Fatalf("dry run must not read conversation info, got %d calls", caller.calls)
		}
	})

	t.Run("conversation info read failure blocks the write before any send", func(t *testing.T) {
		caller := &scriptedToolCaller{steps: []scriptedToolStep{
			{err: errors.New("conversation lookup failed")},
		}}
		err := runChatCoverageCommand(t, caller, append([]string{"message", "reply"},
			append(base, "--content=<@roleA> 请确认", "--at-open-group-role-ids=roleA")...)...)
		sendCount := 0
		for _, tool := range caller.toolLog {
			if tool == "send_personal_message" {
				sendCount++
			}
		}
		if err == nil || !strings.Contains(err.Error(), "已阻断") || sendCount != 0 {
			t.Fatalf("conversation info read failure must block the group-role reply before any send, got error=%v sends=%d", err, sendCount)
		}
	})

	t.Run("unparseable conversation info blocks the write before any send", func(t *testing.T) {
		caller := &scriptedToolCaller{steps: []scriptedToolStep{
			{text: `not-json`},
		}}
		err := runChatCoverageCommand(t, caller, append([]string{"message", "reply"},
			append(base, "--content=<@roleA> 请确认", "--at-open-group-role-ids=roleA")...)...)
		sendCount := 0
		for _, tool := range caller.toolLog {
			if tool == "send_personal_message" {
				sendCount++
			}
		}
		if err == nil || !strings.Contains(err.Error(), "已阻断") || sendCount != 0 {
			t.Fatalf("unparseable conversation info must block the group-role reply before any send, got error=%v sends=%d", err, sendCount)
		}
	})

	t.Run("conversation info without result blocks the write before any send", func(t *testing.T) {
		caller := &scriptedToolCaller{steps: []scriptedToolStep{
			{text: `{"success":true}`},
		}}
		err := runChatCoverageCommand(t, caller, append([]string{"message", "reply"},
			append(base, "--content=<@roleA> 请确认", "--at-open-group-role-ids=roleA")...)...)
		sendCount := 0
		for _, tool := range caller.toolLog {
			if tool == "send_personal_message" {
				sendCount++
			}
		}
		if err == nil || !strings.Contains(err.Error(), "已阻断") || sendCount != 0 {
			t.Fatalf("conversation info without result must block the group-role reply before any send, got error=%v sends=%d", err, sendCount)
		}
	})

	t.Run("empty conversation result objects block the write before any send", func(t *testing.T) {
		for _, payload := range []string{
			`{"success":true,"result":{}}`,
			`{"success":true,"result":{"conversationInfo":{}}}`,
		} {
			caller := &scriptedToolCaller{steps: []scriptedToolStep{
				{text: payload},
			}}
			err := runChatCoverageCommand(t, caller, append([]string{"message", "reply"},
				append(base, "--content=<@roleA> 请确认", "--at-open-group-role-ids=roleA")...)...)
			sendCount := 0
			for _, tool := range caller.toolLog {
				if tool == "send_personal_message" {
					sendCount++
				}
			}
			if err == nil || !strings.Contains(err.Error(), "返回内容缺失") || sendCount != 0 {
				t.Fatalf("empty conversation result object must block the group-role reply before any send, payload=%s error=%v sends=%d", payload, err, sendCount)
			}
		}
	})

	t.Run("single chat with group roles rejected before any send", func(t *testing.T) {
		caller := &scriptedToolCaller{steps: []scriptedToolStep{
			{text: `{"success":true,"result":{"conversationInfo":{"openConversationId":"cid","singleChat":true}}}`},
		}}
		err := runChatCoverageCommand(t, caller, append([]string{"message", "reply"},
			append(base, "--content=<@roleA> 请确认", "--at-open-group-role-ids=roleA")...)...)
		sendCount := 0
		for _, tool := range caller.toolLog {
			if tool == "send_personal_message" {
				sendCount++
			}
		}
		if err == nil || !strings.Contains(err.Error(), "不支持单聊") || sendCount != 0 {
			t.Fatalf("expected single-chat rejection before any send, got error=%v sends=%d", err, sendCount)
		}
	})

	t.Run("single chat without the flag keeps old behavior", func(t *testing.T) {
		caller := &scriptedToolCaller{steps: []scriptedToolStep{
			{text: `{"result":[{"openMessageId":"mid","openConversationId":"cid"}]}`},
			{text: `{"success":true,"result":{"conversationInfo":{"openConversationId":"cid","singleChat":true}}}`},
			{text: `{}`},
		}}
		err := runChatCoverageCommand(t, caller, append([]string{"message", "reply"},
			append(base, "--content=收到")...)...)
		sendCount := 0
		for _, tool := range caller.toolLog {
			if tool == "send_personal_message" {
				sendCount++
			}
		}
		if err != nil || sendCount != 1 {
			t.Fatalf("ordinary single-chat reply must stay unchanged: error=%v sends=%d", err, sendCount)
		}
		if _, present := caller.args["atOpenGroupRoleIds"]; present {
			t.Fatalf("ordinary single-chat reply must not carry atOpenGroupRoleIds: %v", caller.args)
		}
	})
}

func TestCrossPlatformCoverageChatNativeReplyGroupRoles(t *testing.T) {
	previousDeps, previousArgs := deps, os.Args
	os.Args = []string{"dws", "chat"}
	t.Cleanup(func() { deps, os.Args = previousDeps, previousArgs })

	// Group-role check fetches conversation info first (group → pass), then the
	// topic guard reads the quoted message and its conversation. When the flag is
	// omitted the pre-guard check does not run, so the guard's reads shift forward
	// and the script drops back to the original three-step layout.
	groupRoleSteps := []scriptedToolStep{
		{text: `{"success":true,"result":{"conversationInfo":{"openConversationId":"cid","convThreadEnabled":false}}}`},
		{text: `{"result":[{"openMessageId":"mid","openConversationId":"cid"}]}`},
		{text: `{"success":true,"result":{"conversationInfo":{"openConversationId":"cid","convThreadEnabled":false}}}`},
		{text: `{}`},
	}
	omittedFlagSteps := groupRoleSteps[1:]

	for _, tc := range []struct {
		name    string
		args    []string
		roles   []string
		wantErr string
	}{
		{name: "group role array", args: []string{
			"--conversation-id=cid", "--ref-msg-id=mid", "--ref-sender=" + helperCurrentDOpenID,
			"--content=<@roleA> <@roleB> 请确认", "--at-open-group-role-ids=roleA, roleB ,roleA"},
			roles: []string{"roleA", "roleB"}},
		{name: "with member and everyone", args: []string{
			"--conversation-id=cid", "--ref-msg-id=mid", "--ref-sender=" + helperCurrentDOpenID,
			"--content=<@roleA> <@" + helperCurrentDOpenID + "> <@all> 请确认",
			"--at-open-dingtalk-ids=" + helperCurrentDOpenID, "--at-all", "--at-open-group-role-ids=roleA"},
			roles: []string{"roleA"}},
		{name: "auto-added member placeholder passes", args: []string{
			"--conversation-id=cid", "--ref-msg-id=mid", "--ref-sender=" + helperCurrentDOpenID,
			"--content=<@roleA> 请确认", "--at-open-dingtalk-ids=" + helperCurrentDOpenID,
			"--at-open-group-role-ids=roleA"},
			roles: []string{"roleA"}},
		{name: "omitted flag", args: []string{
			"--conversation-id=cid", "--ref-msg-id=mid", "--ref-sender=" + helperCurrentDOpenID,
			"--content=收到"}},
		{name: "mismatched placeholder", args: []string{
			"--conversation-id=cid", "--ref-msg-id=mid", "--ref-sender=" + helperCurrentDOpenID,
			"--content=hi", "--at-open-group-role-ids=roleA"}, wantErr: "缺少群身份占位符"},
		{name: "undeclared role", args: []string{
			"--conversation-id=cid", "--ref-msg-id=mid", "--ref-sender=" + helperCurrentDOpenID,
			"--content=<@roleA> <@roleB>", "--at-open-group-role-ids=roleA"}, wantErr: "未声明"},
		{name: "explicit empty", args: []string{
			"--conversation-id=cid", "--ref-msg-id=mid", "--ref-sender=" + helperCurrentDOpenID,
			"--content=hi", "--at-open-group-role-ids="}, wantErr: "不接受空值"},
		{name: "everyone is reserved", args: []string{
			"--conversation-id=cid", "--ref-msg-id=mid", "--ref-sender=" + helperCurrentDOpenID,
			"--content=<@all>", "--at-all", "--at-open-group-role-ids=all"}, wantErr: "保留值 all"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			steps := groupRoleSteps
			if !strings.Contains(strings.Join(tc.args, " "), "--at-open-group-role-ids") {
				steps = omittedFlagSteps
			}
			caller := &scriptedToolCaller{steps: steps}
			err := runChatCoverageCommand(t, caller, append([]string{"message", "reply"}, tc.args...)...)
			sendCount := 0
			for _, tool := range caller.toolLog {
				if tool == "send_personal_message" {
					sendCount++
				}
			}
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) || sendCount != 0 {
					t.Fatalf("expected %q before any send, got error=%v sends=%d", tc.wantErr, err, sendCount)
				}
				return
			}
			if err != nil || sendCount != 1 || caller.server != "chat" {
				t.Fatalf("expected one send_personal_message call, got error=%v sends=%d server=%s", err, sendCount, caller.server)
			}
			got, present := caller.args["atOpenGroupRoleIds"]
			if present != (tc.roles != nil) || (present && !reflect.DeepEqual(got, tc.roles)) {
				t.Fatalf("atOpenGroupRoleIds = %#v (present=%t), want %v", got, present, tc.roles)
			}
			if tc.roles != nil {
				content, _ := caller.args["content"].(string)
				if !strings.Contains(content, "<@"+tc.roles[0]+">") {
					t.Fatalf("sent content lost role placeholder: %q", content)
				}
			}
		})
	}
}
