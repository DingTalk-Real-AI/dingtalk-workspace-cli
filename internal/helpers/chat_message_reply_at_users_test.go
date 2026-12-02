// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package helpers

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

// replyGuardResponses answers the topic quote-reply preflight that runs
// before every non-dry-run reply: the quoted message lookup and the
// conversation info lookup for an ordinary (non-topic) group.
func replyGuardResponses(rest ...string) []string {
	return append([]string{
		`{"result":[{"openMessageId":"mid","openConversationId":"cid"}]}`,
		`{"success":true,"result":{"conversationInfo":{"openConversationId":"cid","convThreadEnabled":false}}}`,
	}, rest...)
}

func lastReplySendCall(t *testing.T, calls []wukongWeeklySyncCall) wukongWeeklySyncCall {
	t.Helper()
	if len(calls) == 0 {
		t.Fatalf("no calls recorded")
	}
	call := calls[len(calls)-1]
	if call.server != "chat" || call.tool != "send_personal_message" {
		t.Fatalf("target = %s/%s, want chat/send_personal_message", call.server, call.tool)
	}
	return call
}

func TestChatMessageReplyAtUsersFlagAndPayload(t *testing.T) {
	root := newChatCommand()
	command, remaining, err := root.Find([]string{"message", "reply"})
	if err != nil || len(remaining) != 0 {
		t.Fatalf("find message reply: remaining=%v err=%v", remaining, err)
	}
	flag := command.Flags().Lookup("at-users")
	if flag == nil || flag.Value.Type() != "string" {
		t.Fatalf("at-users flag = %#v, want string", flag)
	}

	tests := []struct {
		name          string
		atUsers       string
		text          string
		responses     []string
		wantOpenIDs   []string
		wantText      string
		wantCallCount int
	}{
		{
			name:          "open dingtalk ids",
			atUsers:       "DBAAAAAAAAAAiE, DCAAAAAAAAAAiE",
			text:          "@DBAAAAAAAAAAiE <@DCAAAAAAAAAAiE> 收到",
			wantOpenIDs:   []string{"DBAAAAAAAAAAiE", "DCAAAAAAAAAAiE"},
			wantText:      "<@DBAAAAAAAAAAiE> <@DCAAAAAAAAAAiE> 收到",
			wantCallCount: 3,
		},
		{
			name:    "user ids resolve to open dingtalk ids",
			atUsers: "u1, u2",
			text:    "<@u1> @u2 收到",
			responses: []string{
				`{"result":[{"userId":"u1","openDingTalkId":"DBAAAAAAAAAAiE"},{"userId":"u2","openDingTalkId":"DCAAAAAAAAAAiE"}]}`,
				`{}`,
			},
			wantOpenIDs:   []string{"DBAAAAAAAAAAiE", "DCAAAAAAAAAAiE"},
			wantText:      "<@DBAAAAAAAAAAiE> <@DCAAAAAAAAAAiE> 收到",
			wantCallCount: 4,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			caller := &wukongWeeklySyncCaller{responses: replyGuardResponses(tt.responses...)}
			_, _, err := executeWukongWeeklySyncCommand(
				t,
				"chat",
				caller,
				newChatCommand,
				"message", "reply",
				"--conversation-id", "cid",
				"--ref-msg-id", "mid",
				"--ref-sender", "DAAAAAAAAAAAiE",
				"--text", tt.text,
				"--at-users", tt.atUsers,
			)
			if err != nil {
				t.Fatalf("reply returned error: %v", err)
			}
			if len(caller.calls) != tt.wantCallCount {
				t.Fatalf("calls = %#v, want %d", caller.calls, tt.wantCallCount)
			}
			call := lastReplySendCall(t, caller.calls)
			if got := call.args["atOpenDingTalkIds"]; !reflect.DeepEqual(got, tt.wantOpenIDs) {
				t.Fatalf("atOpenDingTalkIds = %#v, want %#v", got, tt.wantOpenIDs)
			}
			if _, exists := call.args["atUserIds"]; exists {
				t.Fatalf("unsupported atUserIds unexpectedly forwarded: %#v", call.args)
			}
			var content map[string]any
			if err := json.Unmarshal([]byte(call.args["content"].(string)), &content); err != nil {
				t.Fatalf("reply content is invalid JSON: %v", err)
			}
			if got, _ := content["content"].(string); got != tt.wantText {
				t.Fatalf("reply text = %q, want %q", got, tt.wantText)
			}
			wantIDs := make([]any, len(tt.wantOpenIDs))
			for i, id := range tt.wantOpenIDs {
				wantIDs[i] = id
			}
			// main delivers the merged mentions as a JSON array; --at-users must
			// fold its resolved ids into that array, not rebuild a CSV string.
			if got := content["atOpenDingTalkIds"]; !reflect.DeepEqual(got, wantIDs) {
				t.Fatalf("content atOpenDingTalkIds = %#v, want %#v", got, wantIDs)
			}
		})
	}
}

func TestChatMessageReplyWithoutAtUsersOmitsMentionPayload(t *testing.T) {
	caller := &wukongWeeklySyncCaller{responses: replyGuardResponses()}
	_, _, err := executeWukongWeeklySyncCommand(
		t,
		"chat",
		caller,
		newChatCommand,
		"message", "reply",
		"--conversation-id", "cid",
		"--ref-msg-id", "mid",
		"--ref-sender", "DAAAAAAAAAAAiE",
		"--text", "收到",
	)
	if err != nil {
		t.Fatalf("reply returned error: %v", err)
	}
	if len(caller.calls) != 3 {
		t.Fatalf("calls = %#v, want guard lookups plus one send call", caller.calls)
	}
	call := lastReplySendCall(t, caller.calls)
	if _, exists := call.args["atOpenDingTalkIds"]; exists {
		t.Fatalf("atOpenDingTalkIds unexpectedly present: %#v", call.args)
	}
}

func TestChatMessageReplyAtUsersResolutionFailureIsReported(t *testing.T) {
	// The directory lookup succeeds but returns no mapping for the userId, so
	// resolution fails and the reply must not be sent with an unresolved @.
	caller := &wukongWeeklySyncCaller{responses: replyGuardResponses(`{"result":[]}`)}
	_, _, err := executeWukongWeeklySyncCommand(
		t,
		"chat",
		caller,
		newChatCommand,
		"message", "reply",
		"--conversation-id", "cid",
		"--ref-msg-id", "mid",
		"--ref-sender", "DAAAAAAAAAAAiE",
		"--text", "@u1 收到",
		"--at-users", "u1",
	)
	if err == nil {
		t.Fatalf("expected an error when --at-users cannot be resolved")
	}
	if !strings.Contains(err.Error(), "cannot resolve --at-users") {
		t.Fatalf("error = %v, want it to mention cannot resolve --at-users", err)
	}
	for _, call := range caller.calls {
		if call.tool == "send_personal_message" {
			t.Fatalf("reply was sent despite unresolved --at-users: %#v", call.args)
		}
	}
}

func TestChatMessageReplyAtUsersMergesWithAtOpenDingTalkIDs(t *testing.T) {
	// An id passed through both flags is sent once, and ids given only via
	// --at-open-dingtalk-ids stay ahead of the ones --at-users adds.
	caller := &wukongWeeklySyncCaller{responses: replyGuardResponses()}
	_, _, err := executeWukongWeeklySyncCommand(
		t,
		"chat",
		caller,
		newChatCommand,
		"message", "reply",
		"--conversation-id", "cid",
		"--ref-msg-id", "mid",
		"--ref-sender", "DAAAAAAAAAAAiE",
		"--text", "@DBAAAAAAAAAAiE @DCAAAAAAAAAAiE 收到",
		"--at-open-dingtalk-ids", "DBAAAAAAAAAAiE",
		"--at-users", "DBAAAAAAAAAAiE,DCAAAAAAAAAAiE",
	)
	if err != nil {
		t.Fatalf("reply returned error: %v", err)
	}
	if len(caller.calls) != 3 {
		t.Fatalf("calls = %#v, want guard lookups plus one send call", caller.calls)
	}
	want := []string{"DBAAAAAAAAAAiE", "DCAAAAAAAAAAiE"}
	if got := lastReplySendCall(t, caller.calls).args["atOpenDingTalkIds"]; !reflect.DeepEqual(got, want) {
		t.Fatalf("atOpenDingTalkIds = %#v, want %#v", got, want)
	}
}
