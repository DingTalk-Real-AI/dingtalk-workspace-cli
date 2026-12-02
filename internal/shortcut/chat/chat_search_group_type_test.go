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

package chat

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/helpers"
)

func TestCrossPlatformCoverageChatSearchGroupTypeNormalization(t *testing.T) {
	for _, tc := range []struct{ input, want string }{
		{input: "internal", want: "INTERNAL"},
		{input: "  External  ", want: "EXTERNAL"},
		{input: "NORMAL", want: "NORMAL"},
	} {
		fake := &larkAlignmentCaller{responses: map[string]string{
			"im/search_groups": `{"result":{"groups":[{"openConversationId":"cid-1","title":"项目群"}],"hasMore":false}}`,
		}}
		helpers.InitDeps(fake)
		root := newPlatformCoverageRoot()
		root.SetOut(&bytes.Buffer{})
		root.SetArgs([]string{"chat", "+chat-search", "--query", "项目", "--group-type", tc.input})
		if err := corecmd.ExecuteForTest(root); err != nil {
			t.Fatalf("input %q: %v", tc.input, err)
		}
		if len(fake.calls) != 1 || fake.calls[0].args["groupType"] != tc.want {
			t.Fatalf("input %q: calls = %#v", tc.input, fake.calls)
		}
	}
}

func TestCrossPlatformCoverageChatSearchWithoutGroupTypeKeepsLegacyRequest(t *testing.T) {
	fake := &larkAlignmentCaller{responses: map[string]string{
		"im/search_groups": `{"result":{"groups":[],"hasMore":false}}`,
	}}
	helpers.InitDeps(fake)
	root := newPlatformCoverageRoot()
	root.SetOut(&bytes.Buffer{})
	root.SetArgs([]string{"chat", "+chat-search", "--query", "项目"})
	if err := corecmd.ExecuteForTest(root); err != nil {
		t.Fatal(err)
	}
	if len(fake.calls) != 1 {
		t.Fatalf("calls = %#v", fake.calls)
	}
	if _, present := fake.calls[0].args["groupType"]; present {
		t.Fatalf("absent --group-type must not send groupType: %#v", fake.calls[0].args)
	}
}

func TestCrossPlatformCoverageChatSearchGroupTypeValidationErrors(t *testing.T) {
	for _, tc := range []struct{ name, value string }{
		{name: "explicit empty", value: ""},
		{name: "whitespace only", value: "   "},
		{name: "invalid value", value: "Public"},
	} {
		fake := &larkAlignmentCaller{}
		helpers.InitDeps(fake)
		root := newPlatformCoverageRoot()
		root.SetOut(&bytes.Buffer{})
		root.SetArgs([]string{"chat", "+chat-search", "--query", "项目", "--group-type", tc.value})
		err := corecmd.ExecuteForTest(root)
		if err == nil {
			t.Fatalf("%s: expected validation error", tc.name)
		}
		if !strings.Contains(err.Error(), "--group-type") {
			t.Fatalf("%s: unexpected error: %v", tc.name, err)
		}
		if len(fake.calls) != 0 {
			t.Fatalf("%s: validation must run before any call: %#v", tc.name, fake.calls)
		}
	}
}

func TestCrossPlatformCoverageChatSearchGroupTypeCarriedAcrossPages(t *testing.T) {
	fake := &larkAlignmentCaller{sequenceResponses: map[string][]string{
		"im/search_groups": {
			`{"result":{"groups":[{"openConversationId":"cid-1","title":"项目一群"}],"hasMore":true,"nextCursor":"cursor-2"}}`,
			`{"result":{"groups":[{"openConversationId":"cid-1","title":"重复项目群"},{"openConversationId":"cid-2","title":"项目二群"}],"hasMore":false}}`,
		},
	}}
	helpers.InitDeps(fake)
	root := newPlatformCoverageRoot()
	var output bytes.Buffer
	root.SetOut(&output)
	root.SetArgs([]string{"chat", "+chat-search", "--query", "项目", "--page-size", "1", "--page-all", "--page-limit", "5", "--group-type", "normal"})
	if err := corecmd.ExecuteForTest(root); err != nil {
		t.Fatal(err)
	}
	if len(fake.calls) != 2 {
		t.Fatalf("calls = %#v", fake.calls)
	}
	for i, call := range fake.calls {
		if call.args["groupType"] != "NORMAL" {
			t.Fatalf("page %d lost groupType: %#v", i, call.args)
		}
	}
	var payload map[string]any
	if err := json.Unmarshal(output.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	filter, _ := payload["filter"].(map[string]any)
	if filter == nil || filter["groupType"] != "NORMAL" {
		t.Fatalf("filter echo missing groupType: %#v", payload["filter"])
	}
}

func TestCrossPlatformCoverageChatSearchGroupTypeCombinesWithExcludeMuted(t *testing.T) {
	fake := &larkAlignmentCaller{responses: map[string]string{
		"im/search_groups": `{"result":{"groups":[{"openConversationId":"cid-1","title":"项目群"}],"hasMore":false}}`,
	}}
	helpers.InitDeps(fake)
	root := newPlatformCoverageRoot()
	var output bytes.Buffer
	root.SetOut(&output)
	root.SetArgs([]string{"chat", "+chat-search", "--query", "项目", "--exclude-muted", "--group-type", "EXTERNAL"})
	if err := corecmd.ExecuteForTest(root); err != nil {
		t.Fatal(err)
	}
	if len(fake.calls) != 1 || fake.calls[0].args["groupType"] != "EXTERNAL" || fake.calls[0].args["excludeMuted"] != true {
		t.Fatalf("calls = %#v", fake.calls)
	}
	var payload map[string]any
	if err := json.Unmarshal(output.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	filter, _ := payload["filter"].(map[string]any)
	if filter == nil || filter["excludeMuted"] != true || filter["groupType"] != "EXTERNAL" {
		t.Fatalf("filter = %#v", payload["filter"])
	}
}

func TestCrossPlatformCoverageChatSearchGroupTypeDryRunPreview(t *testing.T) {
	fake := &larkAlignmentCaller{dryRun: true}
	helpers.InitDeps(fake)
	var output bytes.Buffer
	helpers.GetFormatter().SetWriters(&output, &bytes.Buffer{})
	root := newPlatformCoverageRoot()
	root.SetOut(&bytes.Buffer{})
	root.SetArgs([]string{"chat", "+chat-search", "--query", "项目", "--group-type", "external", "--dry-run"})
	if err := corecmd.ExecuteForTest(root); err != nil {
		t.Fatal(err)
	}
	if len(fake.calls) != 0 {
		t.Fatalf("dry-run reached lower calls: %#v", fake.calls)
	}
	var payload map[string]any
	if err := json.Unmarshal(output.Bytes(), &payload); err != nil {
		t.Fatalf("dry-run preview not JSON: %q err=%v", output.String(), err)
	}
	if payload["dry_run"] != true || payload["tool"] != "search_groups" {
		t.Fatalf("payload = %#v", payload)
	}
	args, _ := payload["arguments"].(map[string]any)
	if args == nil || args["groupType"] != "EXTERNAL" {
		t.Fatalf("arguments = %#v", payload["arguments"])
	}
}

func TestCrossPlatformCoverageChatSearchGroupTypePreservesEmptyPageHasMore(t *testing.T) {
	fake := &larkAlignmentCaller{responses: map[string]string{
		"im/search_groups": `{"result":{"groups":[],"hasMore":true,"nextCursor":"cursor-2"}}`,
	}}
	helpers.InitDeps(fake)
	root := newPlatformCoverageRoot()
	var output bytes.Buffer
	root.SetOut(&output)
	root.SetArgs([]string{"chat", "+chat-search", "--query", "项目", "--group-type", "INTERNAL"})
	if err := corecmd.ExecuteForTest(root); err != nil {
		t.Fatal(err)
	}
	if len(fake.calls) != 1 || fake.calls[0].args["groupType"] != "INTERNAL" {
		t.Fatalf("calls = %#v", fake.calls)
	}
	var payload map[string]any
	if err := json.Unmarshal(output.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	if payload["hasMore"] != true || payload["nextCursor"] != "cursor-2" || payload["stopReason"] != "single_page" {
		t.Fatalf("empty page with hasMore must not be treated as exhausted: %#v", payload)
	}
}
