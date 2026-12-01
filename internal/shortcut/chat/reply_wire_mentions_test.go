// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package chat

import (
	"encoding/json"
	"strings"
	"testing"
)

// The live gateway does not recognize HTML-escaped markers in this nested JSON.
// Decoding that string before asserting would hide HTML-escaped wire markers.
func TestCrossPlatformCoverageReplyMentionPreservesWirePlaceholders(t *testing.T) {
	for _, tc := range []struct {
		name, marker string
		flags        []string
	}{
		{"member", "<@" + fixtureCurrentDOpenID2 + ">", []string{"--at-open-dingtalk-ids", fixtureCurrentDOpenID2}},
		{"all", "<@all>", []string{"--at-all"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := &larkAlignmentCaller{responses: map[string]string{
				"im/list_messages_by_ids": `{"result":[{"openMessageId":"msg","openConversationId":"cid","senderOpenDingTalkId":"` + fixtureCurrentDOpenID + `"}]}`,
			}}
			const body = "Literal <tag> & \"quoted\" text"
			args := []string{"+messages-reply", "--message-id", "msg", "--content", body, "--yes"}
			args = append(args, tc.flags...)
			if _, err := runChatParity(t, f, args...); err != nil {
				t.Fatal(err)
			}
			if len(f.calls) != 2 || f.calls[1].product != "chat" || f.calls[1].tool != "send_personal_message" {
				t.Fatalf("expected a source lookup followed by a personal reply, got %#v", f.calls)
			}
			wire, _ := f.calls[1].args["content"].(string)
			if !strings.Contains(wire, tc.marker) {
				t.Fatalf("mention marker must survive in nested JSON wire string; content=%s", wire)
			}
			var content map[string]string
			if err := json.Unmarshal([]byte(wire), &content); err != nil {
				t.Fatal(err)
			}
			if content["replyMsgType"] != "text" || content["referenceOpenMessageId"] != "msg" ||
				content["srcMsgSendOpenDingTalkId"] != fixtureCurrentDOpenID || content["content"] != tc.marker+" "+body {
				t.Fatal(content)
			}
		})
	}
}
