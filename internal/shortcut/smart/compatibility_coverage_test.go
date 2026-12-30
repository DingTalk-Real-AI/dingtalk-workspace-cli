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

package smart

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"unicode"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/helpers"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/shortcut"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/pkg/agentproduct"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/pkg/edition"
	"github.com/spf13/cobra"
)

type platformCoverageCall struct {
	product string
	tool    string
	args    map[string]any
}

type platformCoverageCaller struct {
	calls                []platformCoverageCall
	dry                  bool
	contactSearchResult  string
	aisearchResult       string
	chatMessagesResult   string
	searchMessagesResult string
	failTool             string
}

func (f *platformCoverageCaller) CallTool(_ context.Context, product, tool string, args map[string]any) (*edition.ToolResult, error) {
	f.calls = append(f.calls, platformCoverageCall{product: product, tool: tool, args: args})
	if product+"/"+tool == f.failTool {
		return nil, errors.New("fixture failure")
	}
	text := `{"result":[]}`
	switch product + "/" + tool {
	case "contact/search_contact_by_key_word":
		text = f.contactSearchResult
		if text == "" {
			text = `{"result":[{"userId":"u1","name":"张三","openDingTalkId":"open1"}]}`
		}
	case "aisearch/enterprise_person_search":
		text = f.aisearchResult
		if text == "" {
			text = `{"result":[{"userId":"u1","openDingTalkId":"open1","meta":{"name":"张三","nick":"张三"}}]}`
		}
	case "contact/get_current_user_profile":
		text = `{"result":{"userId":"u1"}}`
	case "todo/create_personal_todo":
		text = `{"success":true,"result":{"taskId":"todo-created"}}`
	case "todo/get_todo_detail":
		text = `{"success":true,"result":{"todoDetailModel":{"taskId":"todo-created","subject":"交周报","isDone":false}}}`
	case "im/search_groups":
		text = `{"result":[{"openConversationId":"cid-1","title":"项目冲刺"}]}`
	case "chat/list_conversation_message_v2", "chat/list_individual_chat_message":
		text = `{"result":{"messages":[],"hasMore":false}}`
		if f.chatMessagesResult != "" {
			text = f.chatMessagesResult
		}
	case "im/search_messages":
		text = f.searchMessagesResult
		if text == "" {
			text = `{"result":{"messages":[],"hasMore":false}}`
		}
	}
	return &edition.ToolResult{Content: []edition.ContentBlock{{Type: "text", Text: text}}}, nil
}

func (f *platformCoverageCaller) CallReadTool(ctx context.Context, product, tool string, args map[string]any) (*edition.ToolResult, error) {
	return f.CallTool(ctx, product, tool, args)
}

func TestCrossPlatformCoverageExternalContactAmbiguity(t *testing.T) {
	fake := &platformCoverageCaller{
		contactSearchResult: `{"result":[
			{"userId":"u1","name":"张三","openDingTalkId":"open1"},
			{"openDingtalkId":"open-external","nick":"外部张三"}
		]}`,
	}
	helpers.InitDeps(fake)
	root := newPlatformCoverageRoot()
	root.SetArgs([]string{"chat", "+dm", "--to", "张三", "--text", "你好", "--yes"})
	err := corecmd.ExecuteForTest(root)
	if err == nil {
		t.Fatal("ambiguous internal and external contacts unexpectedly resolved")
	}
	for _, want := range []string{"张三(u1)", "外部张三(open-external)"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("ambiguity error %q does not contain %q", err, want)
		}
	}
}

func (f *platformCoverageCaller) Format() string { return "json" }
func (f *platformCoverageCaller) DryRun() bool   { return f.dry }
func (f *platformCoverageCaller) Fields() string { return "" }
func (f *platformCoverageCaller) JQ() string     { return "" }

func newPlatformCoverageRoot() *cobra.Command {
	root := &cobra.Command{
		Use:           "dws",
		SilenceUsage:  true,
		SilenceErrors: true,
		PersistentPreRunE: func(cmd *cobra.Command, _ []string) error {
			ctx, _ := output.WithResultStore(cmd.Context())
			cmd.SetContext(ctx)
			return nil
		},
		PersistentPostRunE: func(cmd *cobra.Command, _ []string) error {
			if cmd.Name() != "+chat-messages" && cmd.Name() != "+search-msg" {
				return nil
			}
			if _, _, err := output.EmitStoredResult(cmd); err != nil {
				return err
			}
			unwrapPlatformCoverageResult(cmd.OutOrStdout())
			return nil
		},
	}
	ctx, _ := output.WithResultStore(context.Background())
	root.SetContext(ctx)
	root.SetOut(io.Discard)
	root.SetErr(io.Discard)
	root.PersistentFlags().Bool("yes", false, "")
	root.PersistentFlags().Bool("dry-run", false, "")
	root.PersistentFlags().String("format", "json", "")
	root.AddCommand(shortcut.Commands()...)
	return root
}

func unwrapPlatformCoverageResult(writer io.Writer) {
	buffer, ok := writer.(*bytes.Buffer)
	if !ok || buffer.Len() == 0 {
		return
	}
	var envelope map[string]json.RawMessage
	if err := json.Unmarshal(buffer.Bytes(), &envelope); err != nil {
		return
	}
	data, ok := envelope["data"]
	if !ok || len(data) == 0 || string(data) == "null" {
		return
	}
	buffer.Reset()
	buffer.Write(data)
	buffer.WriteByte('\n')
}

func TestCrossPlatformCoverageIMObservedCompatibilityAliasesReachCanonicalInvocation(t *testing.T) {
	tests := []struct {
		name      string
		args      []string
		wantTool  string
		wantKey   string
		wantValue any
	}{
		{
			name:      "chat messages open conversation id",
			args:      []string{"chat", "+chat-messages", "--open-conversation-id", "cid-placeholder", "--page-size", "5"},
			wantTool:  "list_conversation_message_v2",
			wantKey:   "limit",
			wantValue: 5,
		},
		{
			name:      "search text query",
			args:      []string{"chat", "+search-msg", "--text-query", "评测", "--no-enrich"},
			wantTool:  "search_messages",
			wantKey:   "keyword",
			wantValue: "评测",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fake := &platformCoverageCaller{}
			helpers.InitDeps(fake)
			root := newPlatformCoverageRoot()
			root.SetArgs(tt.args)
			if err := corecmd.ExecuteForTest(root); err != nil {
				t.Fatal(err)
			}
			if len(fake.calls) != 1 || fake.calls[0].tool != tt.wantTool || !reflect.DeepEqual(fake.calls[0].args[tt.wantKey], tt.wantValue) {
				t.Fatalf("calls = %#v", fake.calls)
			}
		})
	}
}

func TestCrossPlatformCoverageIMObservedCompatibilityAliasesConflictWithCanonicalFlags(t *testing.T) {
	for _, args := range [][]string{
		{"chat", "+chat-messages", "--limit", "5", "--page-size", "5", "--conversation-id", "cid"},
		{"chat", "+search-msg", "--query", "评测", "--text", "评测", "--no-enrich"},
		{"chat", "+search-msg", "--query", "评测", "--start", "2026-01-01T00:00:00+08:00", "--start-time", "2026-01-01T00:00:00+08:00", "--end", "2026-01-02T00:00:00+08:00", "--no-enrich"},
		{"chat", "+search-msg", "--query", "评测", "--order", "asc", "--sort", "asc", "--no-enrich"},
	} {
		fake := &platformCoverageCaller{}
		helpers.InitDeps(fake)
		root := newPlatformCoverageRoot()
		root.SetArgs(args)
		if err := corecmd.ExecuteForTest(root); err == nil {
			t.Fatalf("conflicting aliases unexpectedly succeeded: %#v", args)
		}
		if len(fake.calls) != 0 {
			t.Fatalf("conflicting aliases reached transport: %#v", fake.calls)
		}
	}
}

func TestCrossPlatformCoverageChatShortcutsRejectInvalidLocalOptions(t *testing.T) {
	for _, tc := range []struct {
		name string
		argv []string
	}{
		{name: "at me non-positive days", argv: []string{"chat", "+at-me", "--days", "0"}},
		{name: "at me excessive days", argv: []string{"chat", "+at-me", "--days", "3651"}},
		{name: "at me non-positive limit", argv: []string{"chat", "+at-me", "--limit", "0"}},
		{name: "chat messages invalid time", argv: []string{"chat", "+chat-messages", "--group", "cid-1", "--time", "not-a-time"}},
		{name: "chat messages non-positive limit", argv: []string{"chat", "+chat-messages", "--group", "cid-1", "--limit", "0"}},
		{name: "thread replies invalid time", argv: []string{"chat", "+thread-replies", "--group", "cid-1", "--thread-id", "thread-1", "--time", "not-a-time"}},
		{name: "thread replies non-positive limit", argv: []string{"chat", "+thread-replies", "--group", "cid-1", "--thread-id", "thread-1", "--limit", "0"}},
		{name: "unread chats non-positive count", argv: []string{"chat", "+unread-chats", "--count", "0"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fake := &platformCoverageCaller{}
			helpers.InitDeps(fake)
			root := newPlatformCoverageRoot()
			root.SetArgs(tc.argv)
			if err := corecmd.ExecuteForTest(root); err == nil {
				t.Fatalf("invalid options unexpectedly succeeded: %v", tc.argv)
			}
			if len(fake.calls) != 0 {
				t.Fatalf("invalid options reached transport: %#v", fake.calls)
			}
		})
	}
}

func TestCrossPlatformCoverageAIMessageTag(t *testing.T) {
	t.Setenv(agentproduct.EnvName, "qwenwork")

	tests := []struct {
		name string
		argv []string
	}{
		{name: "dm", argv: []string{"chat", "+dm", "--to", "张三", "--text", "你好", "--yes"}},
		{name: "send to group", argv: []string{"chat", "+send-to-group", "--group", "项目冲刺", "--text", "你好", "--yes"}},
		{name: "broadcast", argv: []string{"chat", "+broadcast", "--to", "张三", "--text", "你好", "--yes"}},
		{name: "share doc", argv: []string{"doc", "+share-doc", "--to", "张三", "--url", "https://example.com/doc", "--yes"}},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			fake := &platformCoverageCaller{}
			helpers.InitDeps(fake)
			root := newPlatformCoverageRoot()
			root.SetArgs(tc.argv)
			if err := corecmd.ExecuteForTest(root); err != nil {
				t.Fatal(err)
			}
			if len(fake.calls) == 0 {
				t.Fatal("shortcut made no MCP calls")
			}
			send := fake.calls[len(fake.calls)-1]
			if send.product != "chat" || send.tool != "send_personal_message" {
				t.Fatalf("last call = %s/%s, want chat/send_personal_message", send.product, send.tool)
			}
			if got := send.args["clawType"]; got != "qwenwork" {
				t.Fatalf("clawType = %#v, want qwenwork", got)
			}
		})
	}

	t.Run("opt out", func(t *testing.T) {
		fake := &platformCoverageCaller{}
		helpers.InitDeps(fake)
		root := newPlatformCoverageRoot()
		root.SetArgs([]string{"chat", "+dm", "--to", "张三", "--text", "你好", "--ai-tag=false", "--yes"})
		if err := corecmd.ExecuteForTest(root); err != nil {
			t.Fatal(err)
		}
		send := fake.calls[len(fake.calls)-1]
		if _, ok := send.args["clawType"]; ok {
			t.Fatalf("clawType unexpectedly present with --ai-tag=false: %#v", send.args)
		}
	})
}

func TestCrossPlatformCoverageSmartChatContentFile(t *testing.T) {
	outside := filepath.Join(t.TempDir(), "outside.md")
	t.Chdir(t.TempDir())
	const body = "@./other.md\n\n**第二行**\n"
	for _, name := range []string{"msg.md", "notice", "张三 你好", "文件 名.md", outside} {
		if err := os.WriteFile(name, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	invalid := []string{
		"@./missing", "@./missing.md", "@dir/msg.txt", "@report.md", "@../outside.md", "@/tmp/msg.md",
		"@./missing file.md", "@/tmp/file with space.md", "@../outside file.md", "@~/missing file.md",
		`@.\missing file.md`, `@..\escape file.md`, `@~\missing file.md`,
		`@C:\工作 目录\msg.md`, `@c:/工作 目录/msg.md`, `@\root file.md`, `@\\server\share name\msg.md`,
		"@./msg.md ", "@ ./msg.md", "@.\\msg.md\t", " \n\t",
	}
	if strings.IndexFunc(outside, unicode.IsSpace) < 0 {
		invalid = append(invalid, "@"+outside)
	}
	for _, link := range []string{"link.md", "./outside link.md"} {
		if err := os.Symlink(outside, link); err == nil {
			invalid = append(invalid, "@"+link)
		} else {
			t.Logf("symlink unavailable: %v", err)
		}
	}
	for _, target := range [][]string{{"+dm", "--to", "张三"}, {"+send-to-group", "--group", "项目冲刺"}} {
		t.Run(target[0], func(t *testing.T) {
			run := func(flag, value string, dry bool) (*platformCoverageCaller, string, error) {
				t.Helper()
				fake := &platformCoverageCaller{dry: dry}
				helpers.InitDepsForTest(t, fake)
				root := newPlatformCoverageRoot()
				var out bytes.Buffer
				root.SetOut(&out)
				helpers.GetFormatter().SetWriters(&out, io.Discard)
				args := append([]string{"chat"}, target...)
				args = append(args, flag, value, "--yes")
				if dry {
					args = append(args, "--dry-run")
				}
				root.SetArgs(args)
				err := corecmd.ExecuteForTest(root)
				return fake, out.String(), err
			}
			for _, tc := range []struct{ flag, value, want string }{
				{"--content", "@./msg.md", body},
				{"--content", "@./文件 名.md", body},
				{"--content", `@.\文件 名.md`, body},
				{"--content", `@张三 请看 C:\工作 目录`, `@张三 请看 C:\工作 目录`},
				{"--content", "@文件 名.md", "@文件 名.md"},
				{"--content", "@./a\nb", "@./a\nb"},
				{"--content", "@./a\rb", "@./a\rb"},
				{"--content", "@./https://example.com/doc", "@./https://example.com/doc"},
				{"--content", "@msg.md", body},
				{"--text", "@msg.md", body},
				{"--content", "@./notice", body},
				{"--content", "@notice", "@notice"},
				{"--content", "@张三 你好", "@张三 你好"},
				{"--content", "@张三 请看 https://example.com/doc", "@张三 请看 https://example.com/doc"},
				{"--content", "@张三 12/23 复盘", "@张三 12/23 复盘"},
				{"--content", "@https://example.com/msg.md", "@https://example.com/msg.md"},
				{"--content", "@msg.md ", "@msg.md "},
				{"--content", " @msg.md", " @msg.md"},
				{"--text", "@msg.md\t", "@msg.md\t"},
				{"--content", "@./msg.md\n", "@./msg.md\n"},
				{"--content", "  普通正文  ", "  普通正文  "},
				{"--content", "\n  第一行\n第二行  \n", "\n  第一行\n第二行  \n"},
				{"--text", "  https://example.com/doc  ", "  https://example.com/doc  "},
			} {
				dry, out, err := run(tc.flag, tc.value, true)
				if err != nil || len(dry.calls) != 1 || dry.calls[0].tool == "send_personal_message" {
					t.Fatalf("preview %q: err=%v calls=%v", tc.value, err, dry.calls)
				}
				var preview struct {
					Arguments map[string]any `json:"arguments"`
				}
				if err := json.Unmarshal([]byte(out), &preview); err != nil {
					t.Fatalf("preview: %v (%s)", err, out)
				}
				sent, _, err := run(tc.flag, tc.value, false)
				if err != nil || len(sent.calls) != 2 || sent.calls[1].tool != "send_personal_message" {
					t.Fatalf("send %q: err=%v calls=%v", tc.value, err, sent.calls)
				}
				args := sent.calls[1].args
				if smartPrimaryPayloadValue(t, args, "content") != tc.want || preview.Arguments["content"] != args["content"] {
					t.Fatalf("%q: preview=%v sent=%v", tc.value, preview.Arguments, args)
				}
			}
			for _, value := range invalid {
				fake, _, err := run("--content", value, false)
				if apperrors.ExitCode(err) != 3 || len(fake.calls) != 0 {
					t.Errorf("%q: want validation before lookup, got err=%v calls=%v", value, err, fake.calls)
				}
			}
		})
	}
}

func TestCrossPlatformCoverageBroadcastDryRunPublishesExecutablePlan(t *testing.T) {
	fake := &platformCoverageCaller{dry: true}
	helpers.InitDeps(fake)
	root := newPlatformCoverageRoot()
	var output bytes.Buffer
	root.SetOut(&output)
	root.SetArgs([]string{
		"chat", "+broadcast",
		"--to", "张三",
		"--text", "你好",
		"--dry-run",
		"--yes",
	})
	if err := corecmd.ExecuteForTest(root); err != nil {
		t.Fatalf("execute: %v; calls = %#v", err, fake.calls)
	}
	if len(fake.calls) != 1 ||
		fake.calls[0].product != "aisearch" ||
		fake.calls[0].tool != "enterprise_person_search" {
		t.Fatalf("dry-run calls = %#v, want one read-only enterprise-person lookup", fake.calls)
	}

	var payload map[string]any
	if err := json.Unmarshal(output.Bytes(), &payload); err != nil {
		t.Fatalf("decode dry-run output: %v\n%s", err, output.String())
	}
	if payload["dry_run"] != true ||
		payload["executed"] != false ||
		payload["preview_kind"] != "plan" ||
		payload["tool"] != "send_personal_message" {
		t.Fatalf("dry-run payload = %#v", payload)
	}
	actions, _ := payload["actions"].([]any)
	if len(actions) != 1 {
		t.Fatalf("dry-run actions = %#v", payload["actions"])
	}
	action, _ := actions[0].(map[string]any)
	arguments, _ := action["arguments"].(map[string]any)
	for _, key := range []string{"receiverOpenDingTalkId", "msgType", "content", "clawType"} {
		if _, ok := arguments[key]; !ok {
			t.Errorf("dry-run action arguments missing %q: %#v", key, arguments)
		}
	}
}

func TestCrossPlatformCoverageBroadcastUsesEnterpriseAliasAndUserIDFallback(t *testing.T) {
	fake := &platformCoverageCaller{
		dry: true,
		aisearchResult: `{"result":[{
			"userId":"user-alias",
			"meta":{"name":"测试用户甲","nick":"测试花名甲"}
		}]}`,
	}
	helpers.InitDeps(fake)
	root := newPlatformCoverageRoot()
	var output bytes.Buffer
	root.SetOut(&output)
	root.SetArgs([]string{
		"chat", "+broadcast",
		"--to", "大柚",
		"--text", "你好",
		"--dry-run",
		"--yes",
	})
	if err := corecmd.ExecuteForTest(root); err != nil {
		t.Fatalf("execute: %v; calls = %#v", err, fake.calls)
	}
	var payload map[string]any
	if err := json.Unmarshal(output.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	actions, _ := payload["actions"].([]any)
	action, _ := actions[0].(map[string]any)
	arguments, _ := action["arguments"].(map[string]any)
	if arguments["receiverUserId"] != "user-alias" {
		t.Fatalf("arguments = %#v", arguments)
	}
	if _, ok := arguments["receiverOpenDingTalkId"]; ok {
		t.Fatalf("unexpected open id fallback = %#v", arguments)
	}
}

func TestCrossPlatformCoverageBroadcastRecipientFallbackAndSendFailure(t *testing.T) {
	t.Run("missing display name falls back to query", func(t *testing.T) {
		fake := &platformCoverageCaller{
			dry:            true,
			aisearchResult: `{"result":[{"userId":"user-no-name"}]}`,
		}
		helpers.InitDeps(fake)
		root := newPlatformCoverageRoot()
		var output bytes.Buffer
		root.SetOut(&output)
		root.SetArgs([]string{
			"chat", "+broadcast", "--to", "无名用户", "--text", "你好", "--dry-run", "--yes",
		})
		if err := corecmd.ExecuteForTest(root); err != nil {
			t.Fatal(err)
		}
		var payload map[string]any
		if err := json.Unmarshal(output.Bytes(), &payload); err != nil {
			t.Fatal(err)
		}
		actions, _ := payload["actions"].([]any)
		action, _ := actions[0].(map[string]any)
		if action["recipient"] != "无名用户" {
			t.Fatalf("action = %#v", action)
		}
	})

	t.Run("send failure remains non-zero", func(t *testing.T) {
		fake := &platformCoverageCaller{failTool: "chat/send_personal_message"}
		helpers.InitDeps(fake)
		root := newPlatformCoverageRoot()
		root.SetArgs([]string{
			"chat", "+broadcast", "--to", "张三", "--text", "你好", "--yes",
		})
		if err := corecmd.ExecuteForTest(root); err == nil {
			t.Fatal("send failure unexpectedly succeeded")
		}
		if len(fake.calls) != 2 || fake.calls[1].tool != "send_personal_message" {
			t.Fatalf("calls = %#v", fake.calls)
		}
	})
}

func TestCrossPlatformCoverageCompatibilityAliases(t *testing.T) {
	tests := []struct {
		name        string
		argv        []string
		wantProduct string
		wantTool    string
		wantArgs    map[string]any
		wantAbsent  []string
	}{
		{
			name:        "chat messages id and size",
			argv:        []string{"chat", "+chat-messages", "--id", "cid-1", "--size", "9", "--yes"},
			wantProduct: "chat",
			wantTool:    "list_conversation_message_v2",
			wantArgs:    map[string]any{"openconversation_id": "cid-1", "limit": 9},
			wantAbsent:  []string{"openCid", "cid"},
		},
		{
			name:        "search message id and keyword",
			argv:        []string{"chat", "+search-msg", "--id", "cid-1", "--keyword", "树莓派", "--no-enrich", "--yes"},
			wantProduct: "im",
			wantTool:    "search_messages",
			wantArgs:    map[string]any{"keyword": "树莓派"},
			wantAbsent:  []string{"openConversationIds"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			fake := &platformCoverageCaller{}
			helpers.InitDeps(fake)
			root := newPlatformCoverageRoot()
			root.SetArgs(tc.argv)
			if err := corecmd.ExecuteForTest(root); err != nil {
				t.Fatal(err)
			}
			call := fake.calls[len(fake.calls)-1]
			if call.product != tc.wantProduct || call.tool != tc.wantTool {
				t.Fatalf("call = %s/%s, want %s/%s", call.product, call.tool, tc.wantProduct, tc.wantTool)
			}
			for key, want := range tc.wantArgs {
				if got := call.args[key]; !reflect.DeepEqual(got, want) {
					t.Errorf("%s = %#v, want %#v", key, got, want)
				}
			}
			for _, key := range tc.wantAbsent {
				if _, ok := call.args[key]; ok {
					t.Errorf("unexpected legacy argument %q in %#v", key, call.args)
				}
			}
		})
	}
}
