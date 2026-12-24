// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");
package chat

import (
	"errors"
	"strings"
	"testing"

	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
)

// Issue #1689: the source-conversation preflight must tell a missing
// downstream conversation identity apart from a real mismatch, without
// leaking conversation IDs, message content, or credentials.
func TestCrossPlatformCoverageReplySourceConversationReasons(t *testing.T) {
	const secretCID = "cidSecretConversationValue"
	const otherCID = "cidOtherConversationValue"
	const body = "private-body-text"
	for _, tc := range []struct {
		name, item, wantReason string
		flags                  []string
	}{
		{
			name:       "missing without explicit group",
			item:       `{"openMessageId":"msg","senderOpenDingTalkId":"` + fixtureCurrentDOpenID + `","content":"` + body + `"}`,
			wantReason: "source_conversation_missing",
		},
		{
			name:       "missing with explicit group",
			item:       `{"openMessageId":"msg","senderOpenDingTalkId":"` + fixtureCurrentDOpenID + `","content":"` + body + `"}`,
			flags:      []string{"--group", otherCID},
			wantReason: "source_conversation_missing",
		},
		{
			name:       "mismatch with explicit group",
			item:       `{"openMessageId":"msg","openConversationId":"` + secretCID + `","senderOpenDingTalkId":"` + fixtureCurrentDOpenID + `","content":"` + body + `"}`,
			flags:      []string{"--group", otherCID},
			wantReason: "source_conversation_mismatch",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := &larkAlignmentCaller{responses: map[string]string{"im/list_messages_by_ids": `{"result":[` + tc.item + `]}`}}
			args := append([]string{"+messages-reply", "--message-id", "msg", "--text", "reply", "--dry-run"}, tc.flags...)
			out, err := runChatParity(t, f, args...)
			if err == nil {
				t.Fatalf("expected validation failure, output=%s", out)
			}
			for _, call := range f.calls {
				if call.tool != "list_messages_by_ids" {
					t.Fatalf("preflight must not write: %#v", f.calls)
				}
			}
			var typed *apperrors.Error
			if !errors.As(err, &typed) {
				t.Fatalf("want *apperrors.Error, got %T: %v", err, err)
			}
			if typed.Category != apperrors.CategoryValidation {
				t.Fatalf("category=%q, want validation", typed.Category)
			}
			if typed.Reason != tc.wantReason {
				t.Fatalf("reason=%q, want %q", typed.Reason, tc.wantReason)
			}
			if strings.TrimSpace(typed.Hint) == "" {
				t.Fatal("hint must give an actionable next step")
			}
			text := typed.Message + "\n" + typed.Hint + "\n" + err.Error()
			for _, leaked := range []string{secretCID, otherCID, body} {
				if strings.Contains(text, leaked) {
					t.Fatalf("error leaks %q: %s", leaked, text)
				}
			}
		})
	}
}
