// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0

package chat

import (
	"fmt"
	"testing"
)

func TestCrossPlatformCoverageChatCursorCommit(t *testing.T) {
	const a = "1785919699136"
	const b = "1785919698123"
	for _, endpoint := range []struct {
		tool, collection, id string
		args                 []string
	}{
		{directMessageTool, "messages", "openMessageId", []string{"+messages-list-direct", "--user", "u1", "--time", "2026-08-05 16:49:00"}},
		{chatListAllTool, "groups", "openConversationId", []string{"+chat-list-all"}},
		{"im/list_message_favorites", "items", "openMessageId", []string{"+flag-list", "--no-enrich"}},
	} {
		for _, tc := range []struct {
			name    string
			cursors []string
			want    string
		}{
			{"missing", []string{a, ""}, a},
			{"malformed", []string{a, `{"bad":true}`}, a},
			{"invalid string", []string{a, `"<nil>"`}, a},
			{"cycle", []string{a, b, a}, ""},
			{"stalled", []string{a, a}, ""},
		} {
			t.Run(endpoint.tool+"/"+tc.name, func(t *testing.T) {
				var pages []string
				for i, cursor := range tc.cursors {
					field := ""
					if cursor != "" {
						field = `,"nextCursor":` + cursor
					}
					pages = append(pages, fmt.Sprintf(`{"result":{"%s":[{"%s":"item-%d"}],"hasMore":true%s}}`, endpoint.collection, endpoint.id, i, field))
				}
				fake := &larkAlignmentCaller{sequenceResponses: map[string][]string{endpoint.tool: pages}}
				args := append([]string{"chat"}, endpoint.args...)
				payload, calls, err := runPaginationKnownCase(t, fake, endpoint.tool, append(args, "--page-all")...)
				if err == nil || calls != len(pages) || payload["complete"] != false || payload["hasMore"] != true || payload["partial"] != true || payload["stopReason"] != "pagination_error" {
					t.Fatalf("calls=%d err=%v payload=%#v", calls, err, payload)
				}
				got := payload["nextCursor"]
				if endpoint.tool == directMessageTool {
					next, _ := payload["nextPage"].(map[string]any)
					got = next["nextCursor"]
					if tc.want != "" && (next["direction"] != "newer" || next["time"] != fake.calls[1].args["time"]) {
						t.Fatalf("retry boundary=%#v calls=%#v", next, fake.calls)
					}
				}
				if value := continuationCursorKey(got); value != tc.want && !(tc.want == "" && value == "0") {
					t.Fatalf("next=%v want=%s payload=%#v", got, tc.want, payload)
				}
			})
		}
	}
}

func TestCrossPlatformCoverageDirectMessagesProjectedCount(t *testing.T) {
	for _, tc := range []struct {
		name, response string
		count          int
		failed         bool
	}{
		{"empty projection", `{"result":{"messages":[{}],"hasMore":false}}`, 0, false},
		{"mixed", `{"result":{"messages":[{},{"openMessageId":"valid"}],"hasMore":false}}`, 1, false},
		{"empty failure", `{"result":{"messages":[{}],"hasMore":true}}`, 0, true},
		{"mixed failure", `{"result":{"messages":[{},{"openMessageId":"valid"}],"hasMore":true}}`, 1, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fake := &larkAlignmentCaller{responses: map[string]string{directMessageTool: tc.response}}
			payload, _, err := runPaginationKnownCase(t, fake, directMessageTool, "chat", "+messages-list-direct", "--user", "u1", "--time", "2026-08-05 16:49:00", "--page-all")
			rows, ok := payload["messages"].([]any)
			if !ok || (err != nil) != tc.failed || len(rows) != tc.count || payload["count"] != float64(len(rows)) || payload["partial"] != (tc.failed && tc.count > 0) || payload["complete"] != !tc.failed {
				t.Fatalf("err=%v payload=%#v", err, payload)
			}
		})
	}
}
