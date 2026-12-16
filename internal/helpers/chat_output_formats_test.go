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

package helpers

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
)

func runChatOutputFormat(t *testing.T, caller *chatMessagePageAllCaller, format, boundary string, args ...string) (string, error) {
	t.Helper()
	oldDeps := deps
	t.Cleanup(func() { deps = oldDeps })
	InitDeps(caller)
	var stdout bytes.Buffer
	deps.Out.SetWriters(&stdout, io.Discard)
	root := newChatCommand()
	root.PersistentFlags().StringP("format", "f", "json", "output format")
	root.SilenceErrors, root.SilenceUsage = true, true
	root.SetOut(&stdout)
	root.SetErr(io.Discard)
	prefix := []string{"message", "list", "--conversation-id", "cidAAAAAAAAAA1", "--time", boundary, "--direction", "older", "-f", format}
	root.SetArgs(slices.Concat(prefix, args))
	err := corecmd.ExecuteContextForTest(root, t.Context())
	return stdout.String(), err
}

func decodeChatPageStream(t *testing.T, stdout string) ([]map[string]any, map[string]any) {
	t.Helper()
	dec := json.NewDecoder(strings.NewReader(stdout))
	var messages []map[string]any
	for {
		var line map[string]any
		if err := dec.Decode(&line); err != nil {
			t.Fatalf("missing or invalid page trailer: %s (%v)", stdout, err)
		}
		switch line["type"] {
		case "message":
			message, ok := line["message"].(map[string]any)
			if !ok {
				t.Fatalf("invalid message line: %v", line)
			}
			messages = append(messages, message)
		case "page":
			if err := dec.Decode(new(any)); err != io.EOF {
				t.Fatalf("unexpected content after trailer: %v", err)
			}
			return messages, line
		default:
			t.Fatalf("unexpected line: %v", line)
		}
	}
}

func TestCrossPlatformCoverageChatOutputFormatsMatchSinglePage(t *testing.T) {
	const response = `{"result":{"messages":[
		{"openMessageId":"m1","sender":"测试者","content":"第一行\n\n第二行 <b>","quotedMessage":{"openMessageId":"q1","text":"引用行\n引用末行"}},
		{"openMessageId":"m2","content":"聊天记录","forwardMessages":[{"openMessageId":"f1","text":"转发内容","forwardMessages":[{"openMessageId":"f2","text":"二级转发"}]}]},
		{"openMessageId":"m3","content":"话题正文","openConvThreadId":"t1","thread":{"replies":[{"openMessageId":"r1","text":"回复内容"}]}},
		{"openMessageId":"m4","content":"普通内容"}
	],"hasMore":true,"nextCursor":1787000000123}}`
	const boundary = "2026-08-18T00:00:00Z"
	outputs := map[string]string{}
	for _, format := range []string{"json", "markdown", "ndjson", "ndjson-page"} {
		caller := &chatMessagePageAllCaller{steps: []scriptedToolStep{{text: response}}}
		stdout, err := runChatOutputFormat(t, caller, format, boundary)
		if err != nil || len(caller.calls) != 1 {
			t.Fatalf("%s: err=%v calls=%d", format, err, len(caller.calls))
		}
		outputs[format] = stdout
	}

	var legacy struct {
		Messages []map[string]any `json:"messages"`
		NextPage map[string]any   `json:"nextPage"`
	}
	if err := json.Unmarshal([]byte(outputs["json"]), &legacy); err != nil {
		t.Fatal(err)
	}
	rows, page := decodeChatPageStream(t, outputs["ndjson-page"])
	if len(rows) != 4 || !reflect.DeepEqual(rows, legacy.Messages) || !reflect.DeepEqual(page["nextPage"], legacy.NextPage) ||
		page["hasMore"] != true || page["complete"] != false || page["nextCursor"] != float64(1787000000123) {
		t.Fatalf("stream differs from JSON: rows=%v page=%v", rows, page)
	}
	legacyLines := strings.Split(strings.TrimSuffix(outputs["ndjson"], "\n"), "\n")
	if len(legacyLines) != 4 {
		t.Fatalf("legacy NDJSON should keep 4 bare lines: %s", outputs["ndjson"])
	}
	for i, line := range legacyLines {
		var message map[string]any
		if err := json.Unmarshal([]byte(line), &message); err != nil || !reflect.DeepEqual(message, rows[i]) {
			t.Fatalf("legacy line %d differs from stream: %s (%v)", i, line, err)
		}
	}
	for _, want := range []string{"ID m1", "ID m2", "ID m3", "ID m4", "    第一行\n    \n    第二行 <b>", "> **引用** · ID q1", "引用末行",
		"> **合并转发** · ID f1", "> > **合并转发** · ID f2", "二级转发", "话题 t1", "> **话题回复** · ID r1", "回复内容", "1787000000123"} {
		if !strings.Contains(outputs["markdown"], want) {
			t.Fatalf("Markdown missing %q:\n%s", want, outputs["markdown"])
		}
	}
}

func TestCrossPlatformCoverageChatPageStreamResumesAfterPartialFailure(t *testing.T) {
	const first = `{"result":{"messages":[{"openMessageId":"m1"}],"hasMore":true,"nextCursor":1787000000123}}`
	const second = `{"result":{"messages":[{"openMessageId":"m2"}],"hasMore":true,"nextCursor":1787000000001}}`
	const final = `{"result":{"messages":[{"openMessageId":"m3"}],"hasMore":false}}`
	sweep := []string{"--page-all", "--page-delay", "0"}

	caller := &chatMessagePageAllCaller{steps: []scriptedToolStep{{text: first}, {text: second}, {err: errors.New("gateway timeout")}}}
	stdout, err := runChatOutputFormat(t, caller, "ndjson-page", "2026-08-18T00:00:00Z", sweep...)
	if err == nil || len(caller.calls) != 3 {
		t.Fatalf("expected third request to fail: err=%v calls=%d", err, len(caller.calls))
	}
	rows, page := decodeChatPageStream(t, stdout)
	if len(rows) != 2 || rows[0]["messageId"] != "m1" || rows[1]["messageId"] != "m2" ||
		page["hasMore"] != true || page["complete"] != false || page["partial"] != true || !strings.Contains(stdout, "NETWORK_TIMEOUT") {
		t.Fatalf("unexpected partial result: %s", stdout)
	}
	next, _ := page["nextPage"].(map[string]any)
	boundary, _ := next["time"].(string)
	if boundary == "" || caller.calls[2].args["time"] != boundary {
		t.Fatalf("cursor must match the failed request: %v", page)
	}

	resumed := &chatMessagePageAllCaller{steps: []scriptedToolStep{{text: final}}}
	stdout, err = runChatOutputFormat(t, resumed, "ndjson-page", boundary, sweep...)
	if err != nil {
		t.Fatal(err)
	}
	rows, page = decodeChatPageStream(t, stdout)
	if len(rows) != 1 || rows[0]["messageId"] != "m3" || page["hasMore"] != false || page["complete"] != true ||
		resumed.calls[0].args["time"] != boundary {
		t.Fatalf("unexpected resumed result: %s", stdout)
	}
}
