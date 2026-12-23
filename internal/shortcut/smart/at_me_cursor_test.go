// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0

package smart

import (
	"fmt"
	"testing"
)

func TestCrossPlatformCoverageAtMeCursorCommit(t *testing.T) {
	for _, tc := range []struct {
		name    string
		cursors []string
		want    string
	}{
		{"missing", []string{`"A"`, ""}, "A"},
		{"malformed", []string{`"A"`, `{"bad":true}`}, "A"},
		{"cycle", []string{`"A"`, `"B"`, `"A"`}, ""},
		{"stalled", []string{`"A"`, `"A"`}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var pages []string
			for i, cursor := range tc.cursors {
				field := ""
				if cursor != "" {
					field = `,"nextCursor":` + cursor
				}
				pages = append(pages, fmt.Sprintf(`{"result":{"conversationMessagesList":[{"openConversationId":"cid","messages":[{"openMessageId":"m%d"}]}],"hasMore":true%s}}`, i, field))
			}
			caller := &chatMessagesPagingCaller{responses: pages}
			payload, calls, err := runPaginationKnownCase(t, caller, "chat", "+at-me", "--page-all", "--page-delay", "0")
			if err == nil || calls != len(pages) || payload["hasMore"] != true || payload["complete"] != false || payload["stopReason"] != "pagination_error" || jsonCursorString(payload["nextCursor"]) != tc.want {
				t.Fatalf("calls=%d err=%v payload=%#v", calls, err, payload)
			}
		})
	}
}
