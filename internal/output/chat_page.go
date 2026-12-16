// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and

package output

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"strconv"
	"strings"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/shortcut/chatmsg"
)

var encodeChatPage = (*json.Encoder).Encode

var marshalIndentPage = json.MarshalIndent

// writeChatPage renders an already fetched result. The trailer is always last
// so consumers can distinguish a complete transfer from an interrupted pipe.
func writeChatPage(w io.Writer, format Format, payload any, env *Envelope, fields string) error {
	if payload == nil && env != nil && env.Error != nil {
		payload = env.Error.Details["partialResult"]
	}
	normalized, err := roundTripJSON(payload)
	if err != nil {
		return err
	}
	data, _ := normalized.(map[string]any)
	messages := chatPageMessages(data)
	if messages == nil && (env == nil || env.Error == nil) {
		if env != nil {
			projected := *env
			projected.Data = chatPageFields(payload, fields)
			return WriteJSON(w, &projected)
		}
		return WriteJSON(w, chatPageFields(payload, fields))
	}
	page := chatPageStatus(data, env)
	if strings.TrimSpace(fields) != "" {
		if selected, ok := chatPageFields(messages, fields).([]any); ok {
			messages = chatmsg.SearchItems(map[string]any{"messages": selected})
		}
	}
	var buf bytes.Buffer
	if format == FormatNDJSONPage {
		enc := json.NewEncoder(&buf)
		enc.SetEscapeHTML(false)
		for _, message := range messages {
			if err := encodeChatPage(enc, map[string]any{"type": "message", "message": message}); err != nil {
				return err
			}
		}
		if err := encodeChatPage(enc, page); err != nil {
			return err
		}
	} else {
		fmt.Fprintln(&buf, "# 聊天记录")
		for _, message := range messages {
			writeMarkdownMessage(&buf, "", "消息", message)
		}
		if len(messages) == 0 {
			fmt.Fprintln(&buf, "\n本次未返回消息。")
		}
		status, err := marshalIndentPage(page, "", "  ")
		if err != nil {
			return err
		}
		fmt.Fprintln(&buf, "\n## 分页状态")
		writeMarkdownBody(&buf, "", string(status))
	}
	return writeAll(w, buf.Bytes())
}

func chatPageFields(payload any, fields string) any {
	if strings.TrimSpace(fields) == "" {
		return payload
	}
	return SelectFields(payload, strings.Split(fields, ","))
}

func chatPageMessages(data map[string]any) []map[string]any {
	result, _ := data["result"].(map[string]any)
	for _, scope := range []map[string]any{data, result} {
		for _, key := range []string{"messages", "replies"} {
			if items, ok := scope[key].([]any); ok {
				return chatmsg.SearchItems(map[string]any{"messages": items})
			}
		}
		if groups, ok := scope["conversationMessagesList"].([]any); ok {
			return chatmsg.SearchItems(map[string]any{"conversationMessagesList": groups})
		}
	}
	// Some atomic chat responses use an unlabelled result array. Require a
	// message identity so unrelated result lists keep their JSON fallback.
	items := chatmsg.SearchItems(data)
	if len(items) > 0 && (items[0]["messageId"] != nil || items[0]["openMessageId"] != nil) {
		return items
	}
	return nil
}

func chatPageStatus(data map[string]any, env *Envelope) map[string]any {
	paging, _ := data["paging"].(map[string]any)
	page := map[string]any{
		"type": "page", "complete": false, "hasMore": nil, "failures": []any{},
	}
	for _, key := range []string{"complete", "partial", "pagesFetched", "stopReason", "failures", "nextActions", "continuations", "enrichment", "decryptFailures"} {
		if value, ok := data[key]; ok {
			page[key] = value
		}
	}
	pagination := chatmsg.Pagination(data)
	hasMore, sourceKnown := pagination["hasMore"].(bool)
	known := sourceKnown
	frameworkPagination := env != nil && env.Meta != nil && env.Meta.Pagination != nil
	if !known && frameworkPagination {
		hasMore, known = !env.Meta.Pagination.EndpointExhausted, true
	}
	if data["paginationKnown"] == false || paging["hasMoreReliable"] == false {
		known = false
	}
	if known {
		page["hasMore"] = hasMore
	}
	page["paginationKnown"] = known
	if _, declared := data["complete"]; !declared {
		page["complete"] = known && sourceKnown && !hasMore
	}
	if paging["partial"] == true {
		page["partial"] = true
		if failures, _ := page["failures"].([]any); len(failures) == 0 {
			page["failures"] = []any{map[string]any{
				"stage": "pagination", "page": paging["failedPage"], "error": paging["error"],
			}}
		}
	}
	if env != nil {
		page["outcome"] = env.Outcome
		if env.Error != nil {
			terminal := *env.Error
			if _, exists := terminal.Details["partialResult"]; exists {
				terminal.Details = maps.Clone(terminal.Details)
				delete(terminal.Details, "partialResult")
			}
			page["error"] = &terminal
		}
	}
	if failures, _ := page["failures"].([]any); !known || len(failures) > 0 || page["partial"] == true || (env != nil && env.Outcome != OutcomeSuccess) {
		page["complete"] = false
	}
	if next, ok := data["nextPage"].(map[string]any); hasMore && ok {
		// Message-list resumes through its exact, prevalidated time boundary.
		page["nextPage"] = next
		if token, ok := data["nextPageToken"].(string); ok && token != "" {
			page["nextPageToken"] = token
		}
		if cursor := next["nextCursor"]; cursor != nil {
			page["nextCursor"] = cursor
		}
	} else if hasMore && paging["resumeCursorReliable"] != false && paging["truncatedWithinPage"] != true && data["truncatedByResultLimit"] != true {
		if cursor := chatPageCursor(data, pagination, known, paging["resumeCursorReliable"] == true); cursor != nil {
			page["nextCursor"] = cursor
		} else if frameworkPagination && env.Meta.Pagination.NextToken != "" {
			page["nextCursor"] = env.Meta.Pagination.NextToken
		}
	}
	return page
}

func chatPageCursor(data, pagination map[string]any, known, resumeReliable bool) any {
	if !known && !resumeReliable {
		return nil
	}
	actions, _ := data["nextActions"].([]any)
	for _, raw := range actions {
		action, _ := raw.(map[string]any)
		arguments, _ := action["arguments"].(map[string]any)
		if cursor := arguments["cursor"]; cursor != nil {
			return cursor
		}
	}
	// A canonical top-level cursor (e.g. message search) is safe to relay.
	// In projected message lists a nested raw cursor may have failed validation.
	if cursor := chatmsg.Pagination(map[string]any{"nextCursor": data["nextCursor"]})["nextCursor"]; cursor != nil {
		return cursor
	}
	if data["contractVersion"] != chatmsg.MessageListContractVersion {
		return pagination["nextCursor"]
	}
	return nil
}

var markdownEscapes = strings.NewReplacer(
	"&", "&amp;", "<", "&lt;", ">", "&gt;", "\\", "\\\\",
	"*", "\\*", "_", "\\_", "`", "\\`", "[", "\\[", "]", "\\]",
	"\n", " ", "\r", " ",
)

// markdownFieldValue renders identity scalars without Go's e-notation:
// normalizeSafeJSONNumbers yields float64 for integer timestamps, and
// fmt.Sprint would print 1.787e+12 instead of the millisecond value.
func markdownFieldValue(value any) string {
	switch typed := value.(type) {
	case float64:
		return strconv.FormatFloat(typed, 'f', -1, 64)
	default:
		return fmt.Sprint(value)
	}
}

func writeMarkdownMessage(w *bytes.Buffer, prefix, label string, message map[string]any) {
	fmt.Fprintf(w, "\n%s**%s**", prefix, label)
	for _, item := range []struct {
		label string
		value any
	}{
		{"ID", chatmsg.MessageID(message)},
		{"发送人", chatmsg.Sender(message)},
		{"时间", chatmsg.CreateTime(message)},
		{"会话", chatmsg.ConversationID(message)},
		{"话题", chatmsg.ThreadID(message)},
	} {
		if item.value != nil && item.value != "" {
			fmt.Fprintf(w, " · %s %s", item.label, markdownEscapes.Replace(SanitizeForTerminal(markdownFieldValue(item.value))))
		}
	}
	fmt.Fprintln(w)
	if body, ok := chatmsg.Text(message).(string); ok {
		writeMarkdownBody(w, prefix, body)
	}
	for _, key := range []string{"replyMessage", "replyToMessage", "quoted", "quotedMessage"} {
		if quote, ok := message[key].(map[string]any); ok {
			writeMarkdownMessage(w, prefix+"> ", "引用", quote)
			break
		}
	}
	for _, key := range []string{"forwardMessages", "forwardedMessages", "forwarded"} {
		if rows, ok := message[key].([]any); ok && len(rows) > 0 {
			writeMarkdownChildren(w, prefix, "合并转发", rows)
			break
		}
	}
	replies, _ := message["replies"].([]any)
	if thread, ok := message["thread"].(map[string]any); ok {
		replies, _ = thread["replies"].([]any)
	}
	writeMarkdownChildren(w, prefix, "话题回复", replies)
}

func writeMarkdownChildren(w *bytes.Buffer, prefix, label string, rows []any) {
	for _, row := range rows {
		if child, ok := row.(map[string]any); ok {
			writeMarkdownMessage(w, prefix+"> ", label, child)
		}
	}
}

// An indented code block preserves message whitespace and treats message
// markup, fences and HTML as literal text, including inside quoted messages.
func writeMarkdownBody(w *bytes.Buffer, prefix, body string) {
	fmt.Fprintln(w, strings.TrimRight(prefix, " "))
	for line := range strings.SplitSeq(SanitizeForTerminal(body), "\n") {
		fmt.Fprintf(w, "%s    %s\n", prefix, line)
	}
}
