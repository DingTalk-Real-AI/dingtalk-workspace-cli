// Copyright 2026 Alibaba Group
// SPDX-License-Identifier: Apache-2.0

package chat

import (
	"errors"
	"strings"
	"time"

	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/shortcut"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/shortcut/chatmsg"
)

// executeConversationClearMessages treats DingTalk's "user is not in
// conversation" response as an idempotent success only after a complete read
// confirms that the resolved conversation has no messages. Every other failure,
// including an unproven empty result, keeps the original clear error.
func executeConversationClearMessages(rt *shortcut.RuntimeContext) error {
	conversationID := rt.Str("conversation-id")
	err := rt.CallMCP("clear_conversation_messages", map[string]any{
		"openConversationId": conversationID,
		"cid":                conversationID,
	})
	if err == nil || !isClearNotInConversationError(err) {
		return err
	}
	if !conversationConfirmedEmpty(rt, conversationID) {
		return err
	}
	return rt.OutputForTool("clear_conversation_messages", map[string]any{
		"success":        true,
		"alreadyEmpty":   true,
		"conversationId": conversationID,
	})
}

func isClearNotInConversationError(err error) bool {
	var typed *apperrors.Error
	if !errors.As(err, &typed) || typed == nil {
		return false
	}
	if typed.Category != apperrors.CategoryAPI || typed.ServerKey != "im" {
		return false
	}
	if typed.Reason != "business_error" && typed.Reason != "mcp_tool_error" {
		return false
	}
	return typed.ServerDiag.ServerErrorCode == "1001" &&
		strings.EqualFold(strings.TrimSpace(typed.Message), "user is not in conversation")
}

func conversationConfirmedEmpty(rt *shortcut.RuntimeContext, conversationID string) bool {
	now := time.Now().In(time.FixedZone("CST", 8*60*60)).Format("2006-01-02 15:04:05")
	data, err := rt.CallMCPReadData("chat", "list_conversation_message_v2", map[string]any{
		"openconversation_id": conversationID,
		"time":                now,
		"forward":             false,
		"limit":               1,
		"mark_as_read":        false,
	})
	if err != nil {
		return false
	}
	messages, err := StrictChatCollection(data, "messages", "items", "list")
	if err != nil || len(messages) != 0 {
		return false
	}
	page := chatmsg.Pagination(data)
	if page == nil {
		return false
	}
	hasMore, ok := page["hasMore"].(bool)
	return ok && !hasMore
}
