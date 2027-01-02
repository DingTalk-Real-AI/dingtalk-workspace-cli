// Copyright 2026 Alibaba Group
// SPDX-License-Identifier: Apache-2.0

package chat

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/helpers"
)

func notInConversationError() error {
	return apperrors.NewAPI(
		"user is not in conversation",
		apperrors.WithServerKey("im"),
		apperrors.WithReason("business_error"),
		apperrors.WithServerDiag(apperrors.ServerDiagnostics{ServerErrorCode: "1001"}),
	)
}

func runConversationClear(t *testing.T, fake *larkAlignmentCaller) (string, error) {
	t.Helper()
	helpers.InitDepsForTest(t, fake)
	root := newPlatformCoverageRoot()
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&bytes.Buffer{})
	root.SetArgs([]string{
		"chat", "+conversation-clear-messages",
		"--conversation-id", "cid-target",
		"--yes", "--format", "json",
	})
	err := corecmd.ExecuteForTest(root)
	return out.String(), err
}

func TestCrossPlatformCoverageClearConversationKeepsNormalSuccess(t *testing.T) {
	fake := &larkAlignmentCaller{}
	if _, err := runConversationClear(t, fake); err != nil {
		t.Fatalf("clear failed: %v", err)
	}
	if len(fake.calls) != 1 || fake.calls[0].product != "im" || fake.calls[0].tool != "clear_conversation_messages" {
		t.Fatalf("clear calls = %#v, want one im/clear_conversation_messages", fake.calls)
	}
}

func TestCrossPlatformCoverageClearConversationAlreadyEmptyIsIdempotent(t *testing.T) {
	fake := &larkAlignmentCaller{
		failProductTool:  "im/clear_conversation_messages",
		failProductCause: notInConversationError(),
		responses: map[string]string{
			"chat/list_conversation_message_v2": `{"result":{"messages":[],"hasMore":false}}`,
		},
	}
	out, err := runConversationClear(t, fake)
	if err != nil {
		t.Fatalf("already-empty clear failed: %v", err)
	}
	if len(fake.calls) != 2 {
		t.Fatalf("calls = %#v, want clear followed by one message read", fake.calls)
	}
	if fake.calls[1].product != "chat" || fake.calls[1].tool != "list_conversation_message_v2" {
		t.Fatalf("verification call = %#v, want chat/list_conversation_message_v2", fake.calls[1])
	}
	if fake.calls[1].args["openconversation_id"] != "cid-target" || fake.calls[1].args["limit"] != 1 {
		t.Fatalf("verification args = %#v, want the resolved conversation with limit 1", fake.calls[1].args)
	}
	if !strings.Contains(out, `"success": true`) || !strings.Contains(out, `"alreadyEmpty": true`) {
		t.Fatalf("idempotent clear output = %s, want success and alreadyEmpty", out)
	}
}

func TestCrossPlatformCoverageClearConversationRefusesUnprovenEmpty(t *testing.T) {
	for name, response := range map[string]string{
		"messages remain":      `{"result":{"messages":[{"messageId":"m1"}],"hasMore":false}}`,
		"more pages":           `{"result":{"messages":[],"hasMore":true}}`,
		"pagination unknown":   `{"result":{"messages":[]}}`,
		"malformed collection": `{"result":{"messages":"not-a-list","hasMore":false}}`,
	} {
		t.Run(name, func(t *testing.T) {
			fake := &larkAlignmentCaller{
				failProductTool:  "im/clear_conversation_messages",
				failProductCause: notInConversationError(),
				responses: map[string]string{
					"chat/list_conversation_message_v2": response,
				},
			}
			out, err := runConversationClear(t, fake)
			var typed *apperrors.Error
			if !errors.As(err, &typed) || typed.ServerDiag.ServerErrorCode != "1001" {
				t.Fatalf("clear error = %v, want the original 1001 error", err)
			}
			if len(fake.calls) != 2 {
				t.Fatalf("calls = %#v, want clear followed by one message read", fake.calls)
			}
			if strings.Contains(out, `"alreadyEmpty": true`) {
				t.Fatalf("unproven empty result was reported as success: %s", out)
			}
		})
	}
}

func TestCrossPlatformCoverageClearConversationDoesNotMaskOtherErrors(t *testing.T) {
	for name, cause := range map[string]error{
		"other server code": apperrors.NewAPI(
			"user is not in conversation",
			apperrors.WithServerKey("im"),
			apperrors.WithReason("business_error"),
			apperrors.WithServerDiag(apperrors.ServerDiagnostics{ServerErrorCode: "500"}),
		),
		"other message": apperrors.NewAPI(
			"permission denied",
			apperrors.WithServerKey("im"),
			apperrors.WithReason("business_error"),
			apperrors.WithServerDiag(apperrors.ServerDiagnostics{ServerErrorCode: "1001"}),
		),
		"other server": apperrors.NewAPI(
			"user is not in conversation",
			apperrors.WithServerKey("chat"),
			apperrors.WithReason("business_error"),
			apperrors.WithServerDiag(apperrors.ServerDiagnostics{ServerErrorCode: "1001"}),
		),
		"validation error": apperrors.NewValidation("user is not in conversation"),
		"untyped error":    errors.New("user is not in conversation"),
	} {
		t.Run(name, func(t *testing.T) {
			fake := &larkAlignmentCaller{
				failProductTool:  "im/clear_conversation_messages",
				failProductCause: cause,
			}
			if _, err := runConversationClear(t, fake); err == nil {
				t.Fatal("non-idempotent error was masked")
			}
			if len(fake.calls) != 1 || fake.calls[0].tool != "clear_conversation_messages" {
				t.Fatalf("calls = %#v, want only the clear call", fake.calls)
			}
		})
	}
}
