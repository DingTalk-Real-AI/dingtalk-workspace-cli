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
// limitations under the License.

package output

import (
	"bytes"
	"encoding/json"
	"io"
	"strings"
	"testing"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/testseam"
)

// TestCrossPlatformCoverageChatPageMarkdownRendersRichMessages renders one
// message carrying every supported structure — identity fields, multiline
// body, quoted reply, nested merged forward and thread replies — through the
// success-envelope markdown path.
func TestCrossPlatformCoverageChatPageMarkdownRendersRichMessages(t *testing.T) {
	payload := map[string]any{
		"messages": []any{
			map[string]any{
				"openMessageId": "m1", "sender": "发送者<&>", "createTime": json.Number("1787000000000"),
				"openConversationId": "cid0", "openConvThreadId": "t0",
				"text":            "正文一\n\n正文二 <b>",
				"replyMessage":    map[string]any{"openMessageId": "q1", "sender": "引用者", "text": "引用正文\n引用尾"},
				"forwardMessages": []any{map[string]any{"openMessageId": "f1", "text": "转发一", "forwardMessages": []any{map[string]any{"openMessageId": "f2", "text": "二级转发"}}}},
				"thread":          map[string]any{"replies": []any{map[string]any{"openMessageId": "r1", "text": "回复正文"}}},
			},
		},
		"hasMore":    true,
		"nextCursor": json.Number("1787000000999"),
	}
	var stdout bytes.Buffer
	if err := WriteEnvelopeTo(&stdout, Success(payload).envelope(), FormatMarkdown, "", ""); err != nil {
		t.Fatal(err)
	}
	got := stdout.String()
	for _, want := range []string{
		"# 聊天记录",
		"**消息** · ID m1 · 发送人 发送者&lt;&amp;&gt; · 时间 1787000000000 · 会话 cid0 · 话题 t0",
		"    正文一", "    正文二 <b>",
		"> **引用** · ID q1 · 发送人 引用者", ">     引用正文", ">     引用尾",
		"> **合并转发** · ID f1", "> > **合并转发** · ID f2", "> >     二级转发",
		"话题 t0", "> **话题回复** · ID r1", ">     回复正文",
		"## 分页状态", "1787000000999", `"hasMore": true`,
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("markdown missing %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "发送者<&>") {
		t.Fatalf("markdown header must escape markup:\n%s", got)
	}
}

func TestCrossPlatformCoverageChatPageMarkdownEmptyPage(t *testing.T) {
	var stdout bytes.Buffer
	if err := Write(&stdout, FormatMarkdown, map[string]any{"messages": []any{}}); err != nil {
		t.Fatal(err)
	}
	got := stdout.String()
	if !strings.Contains(got, "# 聊天记录") || !strings.Contains(got, "本次未返回消息。") || !strings.Contains(got, "## 分页状态") {
		t.Fatalf("empty markdown page unexpected:\n%s", got)
	}
}

func TestCrossPlatformCoverageChatPageJSONFallbacks(t *testing.T) {
	var stdout bytes.Buffer
	env := Success(map[string]any{"custom": "v", "rows": []any{map[string]any{"x": json.Number("1")}}}).envelope()
	if err := WriteEnvelopeTo(&stdout, env, FormatNDJSONPage, "", ""); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(stdout.String(), `"custom": "v"`) || strings.Contains(stdout.String(), `"type": "page"`) {
		t.Fatalf("success envelope without messages must fall back to JSON:\n%s", stdout.String())
	}

	stdout.Reset()
	if err := Write(&stdout, FormatNDJSONPage, map[string]any{"custom": "v2"}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(stdout.String(), `"custom": "v2"`) {
		t.Fatalf("nil envelope must fall back to JSON:\n%s", stdout.String())
	}

	stdout.Reset()
	if err := WriteFiltered(&stdout, FormatNDJSONPage, map[string]any{"custom": "v3", "extra": true}, "custom", ""); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(stdout.String(), `"custom": "v3"`) || strings.Contains(stdout.String(), "extra") {
		t.Fatalf("fields projection failed:\n%s", stdout.String())
	}

	stdout.Reset()
	if err := Write(&stdout, FormatNDJSONPage, map[string]any{"result": []any{map[string]any{"messageId": "m9", "text": "未标记结果数组"}}}); err != nil {
		t.Fatal(err)
	}
	got := stdout.String()
	if !strings.Contains(got, `"messageId":"m9"`) || !strings.Contains(got, `"type":"message"`) {
		t.Fatalf("unlabelled result array must stream as messages:\n%s", got)
	}
}

func TestCrossPlatformCoverageChatPageStatusBranches(t *testing.T) {
	cases := []struct {
		name   string
		env    *Envelope
		want   []string
		absent []string
	}{
		{
			name: "nextPage boundary and token",
			env: Success(map[string]any{
				"messages": []any{map[string]any{"messageId": "m1"}}, "hasMore": true,
				"nextPage": map[string]any{"time": "2026-08-18T00:00:00Z", "nextCursor": "cursor-9"}, "nextPageToken": "tok-1",
			}).envelope(),
			want: []string{`"time":"2026-08-18T00:00:00Z"`, `"nextPageToken":"tok-1"`, `"nextCursor":"cursor-9"`},
		},
		{
			name: "unreliable pagination hides cursor",
			env: Success(map[string]any{
				"messages": []any{map[string]any{"messageId": "m1"}}, "hasMore": true, "paginationKnown": false,
			}).envelope(),
			want:   []string{`"hasMore":null`, `"paginationKnown":false`, `"complete":false`},
			absent: []string{"nextCursor"},
		},
		{
			name: "framework pagination relays next token",
			env: Success(map[string]any{
				"messages": []any{map[string]any{"messageId": "m1"}},
			}, WithMeta(&Meta{Pagination: &Pagination{EndpointExhausted: false, NextToken: "tok-2"}})).envelope(),
			want: []string{`"hasMore":true`, `"paginationKnown":true`, `"nextCursor":"tok-2"`, `"complete":false`},
		},
		{
			name: "non-canonical contract relays nested cursor",
			env: Success(map[string]any{
				"result":          map[string]any{"messages": []any{map[string]any{"messageId": "m1"}}, "hasMore": true, "nextCursor": json.Number("1234567890")},
				"contractVersion": "im.message-list.v0",
			}).envelope(),
			want: []string{`"nextCursor":1234567890`},
		},
		{
			name: "canonical contract without safe cursor stays silent",
			env: Success(map[string]any{
				"messages": []any{map[string]any{"messageId": "m1"}}, "hasMore": true, "contractVersion": "im.message-list.v1",
			}).envelope(),
			want:   []string{`"hasMore":true`, `"paginationKnown":true`},
			absent: []string{"nextCursor"},
		},
		{
			name: "canonical top-level cursor is relayed",
			env: Success(map[string]any{
				"messages": []any{map[string]any{"messageId": "m1"}}, "hasMore": true, "nextCursor": json.Number("1787000000999"),
			}).envelope(),
			want: []string{`"nextCursor":1787000000999`},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var stdout bytes.Buffer
			if err := WriteEnvelopeTo(&stdout, tc.env, FormatNDJSONPage, "", ""); err != nil {
				t.Fatal(err)
			}
			got := stdout.String()
			for _, want := range tc.want {
				if !strings.Contains(got, want) {
					t.Fatalf("missing %q in %s", want, got)
				}
			}
			for _, absent := range tc.absent {
				if strings.Contains(got, absent) {
					t.Fatalf("unexpected %q in %s", absent, got)
				}
			}
		})
	}
}

func TestCrossPlatformCoverageChatPageEncodeFailures(t *testing.T) {
	t.Run("message and trailer encode failure", func(t *testing.T) {
		testseam.Swap(t, &encodeChatPage, func(*json.Encoder, any) error { return errOutputInjected })
		if err := Write(io.Discard, FormatNDJSONPage, map[string]any{"messages": []any{map[string]any{"messageId": "m1"}}}); err == nil {
			t.Fatal("message encode failure must surface")
		}
		if err := Write(io.Discard, FormatNDJSONPage, map[string]any{"messages": []any{}}); err == nil {
			t.Fatal("trailer encode failure must surface")
		}
	})

	t.Run("normalization failure", func(t *testing.T) {
		testseam.Swap(t, &marshalJSON, func(any) ([]byte, error) { return nil, errOutputInjected })
		if err := Write(io.Discard, FormatMarkdown, map[string]any{"messages": []any{}}); err == nil {
			t.Fatal("normalization failure must surface")
		}
	})

	t.Run("status marshal failure", func(t *testing.T) {
		testseam.Swap(t, &marshalIndentPage, func(any, string, string) ([]byte, error) { return nil, errOutputInjected })
		if err := Write(io.Discard, FormatMarkdown, map[string]any{"messages": []any{}}); err == nil {
			t.Fatal("status marshal failure must surface")
		}
	})
}

func TestCrossPlatformCoverageChatPageNormalizeFormat(t *testing.T) {
	if got := normalizeFormat("Markdown", FormatJSON); got != FormatMarkdown {
		t.Fatalf("markdown normalization: %q", got)
	}
	if got := normalizeFormat(" ndjson-page ", FormatJSON); got != FormatNDJSONPage {
		t.Fatalf("ndjson-page normalization: %q", got)
	}
}
