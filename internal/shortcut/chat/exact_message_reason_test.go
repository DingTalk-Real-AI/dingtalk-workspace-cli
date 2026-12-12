package chat

import (
	"errors"
	"testing"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/helpers"
)

func TestExactChatMessageConversationReasons(t *testing.T) {
	cases := map[string]struct{ body, reason string }{
		"missing":  {`{"result":[{"openMessageId":"m1","content":"x"}]}`, "source_conversation_missing"},
		"mismatch": {`{"result":[{"openMessageId":"m1","openConversationId":"other","content":"x"}]}`, "source_conversation_mismatch"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			fake := &larkAlignmentCaller{responses: map[string]string{"im/list_messages_by_ids": tc.body}}
			helpers.InitDeps(fake)
			root := newPlatformCoverageRoot()
			root.SetArgs([]string{"chat", "+messages-reply", "--conversation-id", "cid", "--message-id", "m1", "--text", "hi", "--yes"})
			err := corecmd.ExecuteForTest(root)
			var typed *apperrors.Error
			if !errors.As(err, &typed) || typed.Reason != tc.reason {
				t.Fatalf("err = %v, want reason %q", err, tc.reason)
			}
		})
	}
}
