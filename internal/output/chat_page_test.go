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
	"strings"
	"testing"
)

func TestCrossPlatformCoverageChatPageGroupedAndUnifiedFailure(t *testing.T) {
	payload := map[string]any{
		"result": map[string]any{"conversationMessagesList": []any{
			map[string]any{"openConversationId": "group", "messages": []any{
				map[string]any{"openMessageId": "m1", "text": "line A\nline B"},
			}},
		}},
		"hasMore": true, "complete": false,
		"nextActions": []any{map[string]any{"arguments": map[string]any{"cursor": "cursor-2"}}},
	}
	errInfo := &ErrorInfo{Type: "api", Message: "page 2 failed", Details: map[string]any{"partialResult": payload, "attempts": 2}}
	var stdout bytes.Buffer
	err := WriteEnvelopeTo(&stdout, Failure(errInfo).envelope(), FormatNDJSONPage, "", "")
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSuffix(stdout.String(), "\n"), "\n")
	if len(lines) != 2 {
		t.Fatalf("want a message and trailer, got %q", stdout.String())
	}
	if !strings.Contains(lines[0], `"openConversationId":"group"`) || !strings.Contains(lines[0], `"openMessageId":"m1"`) {
		t.Fatalf("group or message identity missing: %s", lines[0])
	}
	if !strings.Contains(lines[1], `"outcome":"failure"`) || !strings.Contains(lines[1], `"nextCursor":"cursor-2"`) ||
		!strings.Contains(lines[1], "page 2 failed") || strings.Contains(lines[1], "partialResult") {
		t.Fatalf("unexpected failure trailer: %s", lines[1])
	}
}

func TestCrossPlatformCoverageChatPageSafeContinuationAndFilters(t *testing.T) {
	const response = `{"result":{"messages":[{"openMessageId":"large","text":"hidden"}],"hasMore":true,"nextCursor":"unsafe"},"paging":{"partial":true,"failedPage":2,"error":"bad cursor","hasMoreReliable":false,"resumeCursorReliable":false}}`
	var payload map[string]any
	if err := json.Unmarshal([]byte(response), &payload); err != nil {
		t.Fatal(err)
	}
	var stdout bytes.Buffer
	if err := WriteFiltered(&stdout, FormatNDJSONPage, payload, "openMessageId", ""); err != nil {
		t.Fatal(err)
	}
	got := stdout.String()
	for _, want := range []string{`"openMessageId":"large"`, `"hasMore":null`, `"complete":false`, `"partial":true`, "bad cursor"} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %s in %q", want, got)
		}
	}
	if strings.Contains(got, "hidden") || strings.Contains(got, "unsafe") {
		t.Fatalf("filtered text or unsafe cursor exposed: %s", got)
	}

	stdout.Reset()
	if err := Write(&stdout, FormatNDJSONPage, map[string]any{"messages": []any{}, "hasMore": false}); err != nil {
		t.Fatal(err)
	}
	if lines := strings.Count(stdout.String(), "\n"); lines != 1 || !strings.Contains(stdout.String(), `"complete":true`) {
		t.Fatalf("empty response must keep its trailer: %s", stdout.String())
	}
}
