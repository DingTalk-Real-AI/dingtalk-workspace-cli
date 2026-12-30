// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package helpers

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd/contractfinal"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/i18n"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/testseam"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/pkg/edition"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

type chatThreadCall struct {
	product string
	tool    string
	args    map[string]any
}

type chatThreadCaller struct {
	calls          []chatThreadCall
	responses      map[string]string
	responseQueues map[string][]string
	errors         map[string]error
	secondPageErr  error
	dryRun         bool
}

func (c *chatThreadCaller) CallTool(_ context.Context, product, tool string, args map[string]any) (*edition.ToolResult, error) {
	c.calls = append(c.calls, chatThreadCall{product: product, tool: tool, args: args})
	key := product + "/" + tool
	if len(c.calls) == 2 && c.secondPageErr != nil {
		return nil, c.secondPageErr
	}
	if err := c.errors[key]; err != nil {
		return nil, err
	}
	text := ""
	if queue := c.responseQueues[key]; len(queue) > 0 {
		text = queue[0]
		c.responseQueues[key] = queue[1:]
	} else {
		text = c.responses[key]
	}
	if text == "" {
		text = `{"success":true}`
	}
	return &edition.ToolResult{Content: []edition.ContentBlock{{Type: "text", Text: text}}}, nil
}

func (*chatThreadCaller) Format() string { return "json" }
func (c *chatThreadCaller) DryRun() bool { return c.dryRun }
func (*chatThreadCaller) Fields() string { return "" }
func (*chatThreadCaller) JQ() string     { return "" }

func executeAtomicThreadCommand(t *testing.T, caller *chatThreadCaller, args ...string) error {
	_, err := executeAtomicThreadCommandOutput(t, caller, args...)
	return err
}

func executeAtomicThreadCommandOutput(t *testing.T, caller *chatThreadCaller, args ...string) ([]byte, error) {
	t.Helper()
	testseam.Protect(t, &deps)
	InitDeps(caller)
	var stdout, stderr bytes.Buffer
	deps.Out.w = &stdout
	deps.Out.errW = &stderr
	root := newChatCommand()
	root.SilenceErrors = true
	root.SilenceUsage = true
	root.SetOut(&stdout)
	root.SetErr(&stderr)
	root.SetArgs(args)
	ctx, _ := output.WithResultStore(context.Background())
	executed, err := corecmd.ExecuteContextCForTest(root, ctx)
	if err != nil {
		return stdout.Bytes(), err
	}
	_, _, err = output.EmitStoredResult(executed)
	return stdout.Bytes(), err
}

func executeAtomicThreadDryRun(t *testing.T, caller *chatThreadCaller, args ...string) ([]byte, error) {
	t.Helper()
	testseam.Protect(t, &deps)
	InitDeps(caller)
	var stdout, stderr bytes.Buffer
	deps.Out.w = &stdout
	deps.Out.errW = &stderr
	root := newChatCommand()
	root.SilenceErrors = true
	root.SilenceUsage = true
	root.SetOut(&stdout)
	root.SetErr(&stderr)
	root.SetArgs(args)
	ctx, _ := output.WithResultStore(context.Background())
	executed, err := corecmd.ExecuteContextCForTest(root, ctx)
	if err != nil {
		return stdout.Bytes(), err
	}
	_, emitted, err := output.EmitStoredResult(executed)
	if err == nil && !emitted {
		err = errors.New("unified dry-run returned without a CommandResult")
	}
	return stdout.Bytes(), err
}

func TestCrossPlatformCoverageAtomicThreadDryRunStoresOneResult(t *testing.T) {
	filePath := filepath.Join(t.TempDir(), "fixture.txt")
	if err := os.WriteFile(filePath, []byte("fixture"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name string
		args []string
	}{
		{name: "create", args: []string{"thread", "create-group", "--name", "话题圈", "--users", "user-1"}},
		{name: "send", args: []string{"thread", "send", "--conversation-id", "topic-1", "--text", "新话题"}},
		{name: "list", args: []string{"thread", "list", "--conversation-id", "topic-1"}},
		{name: "reply", args: []string{"thread", "reply", "--conversation-id", "thread-1", "--text", "回复"}},
		{name: "reply file", args: []string{"thread", "reply", "--conversation-id", "thread-1", "--msg-type", "file", "--file", filePath}},
		{name: "list-replies", args: []string{"thread", "list-replies", "--conversation-id", "topic-1", "--topic-id", "thread-1"}},
		{name: "forward", args: []string{"thread", "forward", "--src-msg-id", "message-1", "--src-conversation-id", "topic-1", "--src-thread-id", "thread-1", "--dest-conversation-id", "conversation-2"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			caller := &chatThreadCaller{dryRun: true}
			stdout, err := executeAtomicThreadDryRun(t, caller, test.args...)
			if err != nil {
				t.Fatal(err)
			}
			var envelope map[string]any
			if err := json.Unmarshal(stdout, &envelope); err != nil {
				t.Fatalf("dry-run output is not one JSON result: %q: %v", stdout, err)
			}
			if envelope["dry_run"] != true || envelope["outcome"] != "success" {
				t.Fatalf("dry-run envelope = %#v", envelope)
			}
			if len(caller.calls) != 0 {
				t.Fatalf("dry-run calls = %#v", caller.calls)
			}
		})
	}
}

func TestCrossPlatformCoverageAtomicThreadPromoteRetired(t *testing.T) {
	caller := &chatThreadCaller{}
	_, err := executeAtomicThreadDryRun(t, caller,
		"thread", "promote", "--conversation-id", "group-1", "--message-id", "message-1")
	if err == nil {
		t.Fatal("retired promote must fail closed")
	}
	for _, want := range []string{"已下线优化中"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("retired promote error = %q, want containing %q", err.Error(), want)
		}
	}
	if !strings.HasSuffix(err.Error(), "下线优化中") {
		t.Errorf("retired promote error = %q, want suffix 下线优化中 (official cli_to_mcp testcase contract)", err.Error())
	}
	if len(caller.calls) != 0 {
		t.Fatalf("retired promote must not call any MCP tool, calls = %#v", caller.calls)
	}

	root := newChatCommand()
	command, remaining, findErr := root.Find([]string{"thread", "promote"})
	if findErr != nil || len(remaining) != 0 || command == nil {
		t.Fatalf("find chat thread promote: command=%v remaining=%v error=%v", command, remaining, findErr)
	}
	if command.Deprecated == "" {
		t.Fatal("retired chat thread promote must stay deprecated")
	}
	if !command.Hidden {
		t.Fatal("retired chat thread promote must stay hidden")
	}
	for _, flag := range []string{"conversation-id", "message-id"} {
		if command.Flags().Lookup(flag) == nil {
			t.Errorf("retired chat thread promote must keep --%s as argv compatibility", flag)
		}
	}
	var help bytes.Buffer
	command.SetOut(&help)
	if err := command.Help(); err != nil {
		t.Fatalf("retired chat thread promote help: %v", err)
	}
	for _, want := range []string{"已下线优化中", "chat thread send", "chat thread reply", "command_retired"} {
		if !strings.Contains(help.String(), want) {
			t.Errorf("retired promote help missing %q:\n%s", want, help.String())
		}
	}
}

func TestCrossPlatformCoverageAtomicThreadCreatePropagatesBackendError(t *testing.T) {
	want := errors.New("create unavailable")
	caller := &chatThreadCaller{
		responses: map[string]string{
			"contact/get_current_user_profile": `{"result":{"userId":"owner-1"}}`,
		},
		errors: map[string]error{"im/create_group_conversation": want},
	}
	err := executeAtomicThreadCommand(t, caller,
		"thread", "create-group", "--name", "话题圈", "--users", "user-1")
	if !errors.Is(err, want) {
		t.Fatalf("error = %v, want %v", err, want)
	}
}

func TestCrossPlatformCoverageAtomicThreadCreateNormalizesConversationID(t *testing.T) {
	caller := &chatThreadCaller{responses: map[string]string{
		"contact/get_current_user_profile": `{"result":{"userId":"owner-1"}}`,
		"im/create_group_conversation":     `{"result":{"openCid":"topic-1","cid":"internal-cid","name":"话题圈"}}`,
	}}
	stdout, err := executeAtomicThreadCommandOutput(t, caller,
		"thread", "create-group", "--name", "话题圈", "--users", "user-1")
	if err != nil {
		t.Fatal(err)
	}
	var envelope map[string]any
	if err := json.Unmarshal(stdout, &envelope); err != nil {
		t.Fatalf("decode output %q: %v", stdout, err)
	}
	data, ok := envelope["data"].(map[string]any)
	if !ok {
		t.Fatalf("data = %#v", envelope["data"])
	}
	result, ok := data["result"].(map[string]any)
	if !ok {
		t.Fatalf("result = %#v", data["result"])
	}
	if result["openConversationId"] != "topic-1" {
		t.Fatalf("openConversationId = %#v", result["openConversationId"])
	}
	if _, exists := result["openCid"]; exists {
		t.Fatalf("openCid leaked in result: %#v", result)
	}
	if _, exists := result["cid"]; exists {
		t.Fatalf("cid leaked in result: %#v", result)
	}
}

func TestCrossPlatformCoverageAtomicThreadCreatePreservesOpaqueResult(t *testing.T) {
	caller := &chatThreadCaller{responses: map[string]string{
		"contact/get_current_user_profile": `{"result":{"userId":"owner-1"}}`,
		"im/create_group_conversation":     `{"result":"accepted"}`,
	}}
	stdout, err := executeAtomicThreadCommandOutput(t, caller,
		"thread", "create-group", "--name", "话题圈", "--users", "user-1")
	if err != nil {
		t.Fatal(err)
	}
	var envelope map[string]any
	if err := json.Unmarshal(stdout, &envelope); err != nil {
		t.Fatalf("decode output %q: %v", stdout, err)
	}
	data, ok := envelope["data"].(map[string]any)
	if !ok || data["result"] != "accepted" {
		t.Fatalf("data = %#v", envelope["data"])
	}
}

func TestCrossPlatformCoverageAtomicThreadListsPublishPaginationInMeta(t *testing.T) {
	for _, test := range []struct {
		name      string
		response  map[string]string
		args      []string
		wantItems float64
	}{
		{
			name: "topics",
			response: map[string]string{
				"chat/list_conversation_message_v2": `{"result":{"messages":[{"openMessageId":"root-1","openConvThreadId":"thread-1"},{"openMessageId":"reply-1","openConvThreadId":"thread-1","threadRootMessage":false}],"hasMore":true,"nextCursor":1787000000123}}`,
			},
			args:      []string{"thread", "list", "--conversation-id", "topic-1"},
			wantItems: 1,
		},
		{
			name: "topics filtered empty page",
			response: map[string]string{
				"chat/list_conversation_message_v2": `{"result":{"messages":[{"openMessageId":"ordinary-1"}],"hasMore":true,"nextCursor":1787000000123}}`,
			},
			args:      []string{"thread", "list", "--conversation-id", "topic-1"},
			wantItems: 0,
		},
		{
			name: "replies",
			response: map[string]string{
				"chat/list_topic_replies": `{"result":{"messages":[{"openMessageId":"reply-1"}],"hasMore":true,"nextCursor":1787000000123}}`,
			},
			args:      []string{"thread", "list-replies", "--conversation-id", "topic-1", "--topic-id", "thread-1"},
			wantItems: 1,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			stdout, err := executeAtomicThreadDryRun(t, &chatThreadCaller{responses: test.response}, test.args...)
			if err != nil {
				t.Fatal(err)
			}
			var envelope map[string]any
			if err := json.Unmarshal(stdout, &envelope); err != nil {
				t.Fatal(err)
			}
			data, _ := envelope["data"].(map[string]any)
			for _, key := range []string{"hasMore", "nextCursor", "cursor", "nextPage", "complete"} {
				if _, exists := data[key]; exists {
					t.Fatalf("pagination field %q leaked into data: %#v", key, data)
				}
			}
			meta, _ := envelope["meta"].(map[string]any)
			pagination, _ := meta["pagination"].(map[string]any)
			gotItems, _ := pagination["items"].(float64)
			if pagination["endpoint_exhausted"] != false || pagination["next_token"] == "" || pagination["pages"] != float64(1) || gotItems != test.wantItems {
				t.Fatalf("pagination = %#v", pagination)
			}
		})
	}
}

func TestCrossPlatformCoverageAtomicThreadPaginationRejectsMissingCursor(t *testing.T) {
	caller := &chatThreadCaller{responses: map[string]string{
		"chat/list_conversation_message_v2": `{"result":{"messages":[{"openMessageId":"root-1","openConvThreadId":"thread-1"}],"hasMore":true}}`,
	}}
	err := executeAtomicThreadCommand(t, caller,
		"thread", "list", "--conversation-id", "topic-1")
	var typed *apperrors.Error
	if err == nil || !errors.As(err, &typed) || typed.Reason != "invalid_pagination" {
		t.Fatalf("error = %v", err)
	}
}

func TestCrossPlatformCoverageAtomicThreadRejectsNonJSONWithoutRawOutput(t *testing.T) {
	for _, test := range []struct {
		name      string
		responses map[string]string
		args      []string
	}{
		{
			name: "create",
			responses: map[string]string{
				"contact/get_current_user_profile": `{"result":{"userId":"owner-1"}}`,
				"im/create_group_conversation":     `<html>bad gateway</html>`,
			},
			args: []string{"thread", "create-group", "--name", "话题圈", "--users", "user-1"},
		},
		{
			name:      "list",
			responses: map[string]string{"chat/list_conversation_message_v2": `<html>bad gateway</html>`},
			args:      []string{"thread", "list", "--conversation-id", "topic-1"},
		},
		{
			name:      "list replies",
			responses: map[string]string{"chat/list_topic_replies": `<html>bad gateway</html>`},
			args:      []string{"thread", "list-replies", "--conversation-id", "topic-1", "--topic-id", "thread-1"},
		},
		{
			name:      "forward",
			responses: map[string]string{"im/forward_topic": `<html>bad gateway</html>`},
			args:      []string{"thread", "forward", "--src-msg-id", "message-1", "--src-conversation-id", "topic-1", "--src-thread-id", "thread-1", "--dest-conversation-id", "conversation-2"},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			stdout, err := executeAtomicThreadDryRun(t, &chatThreadCaller{responses: test.responses}, test.args...)
			var typed *apperrors.Error
			if err == nil || !errors.As(err, &typed) {
				t.Fatalf("error = %v, want structured response validation error", err)
			}
			if typed.FailureStage != "response_validation" || typed.Reason != "thread_response_invalid" {
				t.Fatalf("error = %#v", typed)
			}
			if len(stdout) != 0 {
				t.Fatalf("stdout = %q, want no raw response", stdout)
			}
		})
	}
}

func TestCrossPlatformCoverageChatThreadSurfaceAndLegacyCompatibility(t *testing.T) {
	root := newChatCommand()
	thread, remaining, err := root.Find([]string{"thread"})
	if err != nil || len(remaining) != 0 {
		t.Fatalf("find chat thread: command=%v remaining=%v error=%v", thread, remaining, err)
	}
	visible := map[string]bool{}
	for _, command := range thread.Commands() {
		if !command.Hidden && command.Deprecated == "" {
			visible[command.Name()] = true
		}
	}
	want := map[string]bool{
		"create-group": true, "send": true, "list": true, "reply": true, "list-replies": true, "forward": true,
		"recall-message": true, "add-emoji": true, "remove-emoji": true,
		"list-emotion-replies": true, "add-text-emotion": true, "remove-text-emotion": true, "update-text-emotion": true,
	}
	if !reflect.DeepEqual(visible, want) {
		t.Fatalf("visible thread commands = %#v, want %#v", visible, want)
	}
	for _, path := range [][]string{
		{"message", "send"},
		{"message", "list"},
		{"message", "reply"},
		{"message", "recall"},
		{"message", "add-emoji"},
		{"message", "remove-emoji"},
		{"message", "list-emotion-replies"},
		{"message", "add-text-emotion"},
		{"message", "remove-text-emotion"},
		{"message", "update-text-emotion"},
	} {
		command, remaining, findErr := root.Find(path)
		if findErr != nil || len(remaining) != 0 || command.Hidden || !command.Runnable() {
			t.Fatalf("generic message path %v must stay public and runnable: command=%v remaining=%v hidden=%v runnable=%v error=%v", path, command, remaining, command != nil && command.Hidden, command != nil && command.Runnable(), findErr)
		}
		if _, ok := contractfinal.RuntimeContractFinal(command); !ok {
			t.Fatalf("generic message path %v lost its Schema declaration", path)
		}
	}
	for _, path := range [][]string{{"message", "list-topic-replies"}, {"message", "forward-topic"}} {
		command, _, findErr := root.Find(path)
		if findErr != nil || !command.Hidden || !command.Runnable() {
			t.Fatalf("legacy path %v: command=%v hidden=%v runnable=%v error=%v", path, command, command != nil && command.Hidden, command != nil && command.Runnable(), findErr)
		}
	}
	create, _, err := root.Find([]string{"group", "create"})
	if err != nil || create.Flags().Lookup("thread") == nil || !create.Flags().Lookup("thread").Hidden {
		t.Fatalf("legacy --thread compatibility flag is not hidden: command=%v error=%v", create, err)
	}
	var help bytes.Buffer
	create.SetOut(&help)
	create.SetErr(&help)
	if err := create.Help(); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(help.String(), "--thread") {
		t.Fatalf("chat group create help exposes legacy --thread:\n%s", help.String())
	}
	final, ok := contractfinal.RuntimeContractFinal(create)
	if !ok {
		t.Fatal("chat group create has no ContractFinal")
	}
	for _, parameter := range final.Parameters {
		if parameter.Name == "thread" {
			t.Fatalf("chat group create ContractFinal exposes legacy thread parameter: %#v", final.Parameters)
		}
	}
	threadCreate, _, err := root.Find([]string{"thread", "create-group"})
	if err != nil || !corecmd.InterfaceBoolConstParams(threadCreate)["convThreadEnabled"] {
		t.Fatalf("thread create const params = %#v, error=%v", corecmd.InterfaceBoolConstParams(threadCreate), err)
	}
	for _, paths := range []struct {
		legacy []string
		thread []string
	}{
		{legacy: []string{"message", "list"}, thread: []string{"thread", "list"}},
		{legacy: []string{"message", "list-topic-replies"}, thread: []string{"thread", "list-replies"}},
	} {
		legacy, _, legacyErr := root.Find(paths.legacy)
		threadCommand, _, threadErr := root.Find(paths.thread)
		if legacyErr != nil || threadErr != nil {
			t.Fatalf("find time-compatible commands: legacy=%v thread=%v", legacyErr, threadErr)
		}
		for _, name := range []string{"time", "direction"} {
			if legacy.Flags().Lookup(name).Usage != threadCommand.Flags().Lookup(name).Usage {
				t.Fatalf("%v --%s help = %q, want legacy %q", paths.thread, name, threadCommand.Flags().Lookup(name).Usage, legacy.Flags().Lookup(name).Usage)
			}
		}
	}
	legacySend, _, legacySendErr := root.Find([]string{"message", "send"})
	if legacySendErr != nil {
		t.Fatalf("find legacy message send: %v", legacySendErr)
	}
	imageHint := "行内本地图文"
	if i18n.Lang() == "en" {
		imageHint = "inline local images"
	}
	usage := legacySend.Flags().Lookup("content").Usage
	for _, hint := range []string{imageHint, "@./path", "@file.md"} {
		if !strings.Contains(usage, hint) {
			t.Fatalf("message send --content help lacks %q: %q", hint, usage)
		}
	}
	for _, path := range [][]string{{"thread", "send"}, {"thread", "reply"}} {
		threadSend, _, threadSendErr := root.Find(path)
		if threadSendErr != nil {
			t.Fatalf("find %v: %v", path, threadSendErr)
		}
		if got := threadSend.Flags().Lookup("content").Usage; got != "消息内容（推荐方式，也可用位置参数传递。内容含换行/特殊字符时必须使用此 flag）" {
			t.Fatalf("%v --content help changed: %q", path, got)
		}
		for _, name := range []string{"file", "at-all", "at-open-dingtalk-ids"} {
			if legacySend.Flags().Lookup(name).Usage != threadSend.Flags().Lookup(name).Usage {
				t.Fatalf("%v --%s help = %q, want legacy %q", path, name, threadSend.Flags().Lookup(name).Usage, legacySend.Flags().Lookup(name).Usage)
			}
		}
		for _, alias := range []string{"text", "body", "message", "markdown", "file-path", "uuid"} {
			flag := threadSend.Flags().Lookup(alias)
			if flag == nil || !flag.Hidden {
				t.Fatalf("%v --%s compatibility alias = %#v, want hidden", path, alias, flag)
			}
		}
	}
}

func TestCrossPlatformCoverageChatThreadHelpExplainsRoutingAndIdentifiers(t *testing.T) {
	root := newChatCommand()
	for _, test := range []struct {
		path []string
		want []string
	}{
		{path: []string{"thread"}, want: []string{"普通群和话题圈", "create-group", "父群 openConversationId", "Thread 的 openConvThreadId", "list-replies"}},
		{path: []string{"thread", "create-group"}, want: []string{"开启 Thread 模式", "当前登录用户会自动加入", "已有普通群或话题圈"}},
		{path: []string{"thread", "send"}, want: []string{"普通群和话题圈", "父群 openConversationId", "openTaskId"}},
		{path: []string{"thread", "reply"}, want: []string{"普通群和话题圈", "Thread 的 openConvThreadId", "不是父群 ID"}},
		{path: []string{"thread", "list"}, want: []string{"Thread 主消息", "不返回某个 Thread 的逐条回复", "chat thread list-replies"}},
		{path: []string{"thread", "list-replies"}, want: []string{"逐条回复", "父群 openConversationId", "chat +thread-replies --page-all"}},
		{path: []string{"thread", "forward"}, want: []string{"不支持从话题圈向另一个话题圈", "可转发到普通群"}},
		{path: []string{"thread", "recall-message"}, want: []string{"主消息或回复", "Thread 归属", "openConvThreadId"}},
		{path: []string{"thread", "list-emotion-replies"}, want: []string{"emoji reaction", "文字表情（状态）", "chat thread list-replies"}},
		{path: []string{"thread", "add-text-emotion"}, want: []string{"chat message create-text-emotion", "emotion-id", "background-id"}},
		{path: []string{"thread", "remove-text-emotion"}, want: []string{"添加时的实际值", "Thread 归属"}},
		{path: []string{"thread", "update-text-emotion"}, want: []string{"old-emotion-id", "create-text-emotion 返回的新值"}},
	} {
		command, remaining, err := root.Find(test.path)
		if err != nil || len(remaining) != 0 {
			t.Fatalf("find chat %v: command=%v remaining=%v error=%v", test.path, command, remaining, err)
		}
		var help bytes.Buffer
		command.SetOut(&help)
		command.SetErr(&help)
		if err := command.Help(); err != nil {
			t.Fatalf("render chat %v help: %v", test.path, err)
		}
		for _, want := range test.want {
			if !strings.Contains(help.String(), want) {
				t.Errorf("chat %v help = %q, want substring %q", test.path, help.String(), want)
			}
		}
	}

	for _, test := range []struct {
		path []string
		flag string
		want string
	}{
		{path: []string{"thread", "reply"}, flag: "conversation-id", want: "Thread 子会话 openConvThreadId"},
		{path: []string{"thread", "add-text-emotion"}, flag: "emotion-id", want: "create-text-emotion 返回的 emotionId"},
		{path: []string{"thread", "remove-text-emotion"}, flag: "background-id", want: "已添加文字表情的 backgroundId"},
		{path: []string{"thread", "update-text-emotion"}, flag: "old-emotion-id", want: "当前文字表情的 emotionId"},
	} {
		command, _, err := root.Find(test.path)
		if err != nil {
			t.Fatalf("find chat %v: %v", test.path, err)
		}
		flag := command.Flags().Lookup(test.flag)
		if flag == nil || !strings.Contains(flag.Usage, test.want) {
			t.Errorf("chat %v --%s help = %q, want substring %q", test.path, test.flag, flagUsage(flag), test.want)
		}
	}
}

func flagUsage(flag *pflag.Flag) string {
	if flag == nil {
		return ""
	}
	return flag.Usage
}

func TestCrossPlatformCoverageChatThreadPublishesCanonicalParameters(t *testing.T) {
	root := newChatCommand()
	wantByLeaf := map[string][]string{
		"create-group":         {"name", "type", "users"},
		"send":                 {"ai-tag", "at-all", "at-open-dingtalk-ids", "content", "conversation-id", "file", "idempotency-key", "media-id", "msg-type", "title"},
		"promote":              {"conversation-id", "message-id"},
		"list":                 {"conversation-id", "direction", "limit", "page-all", "page-limit", "max-items", "page-delay", "time"},
		"reply":                {"ai-tag", "at-all", "at-open-dingtalk-ids", "content", "conversation-id", "file", "idempotency-key", "media-id", "msg-type", "title"},
		"list-replies":         {"conversation-id", "direction", "limit", "page-all", "page-limit", "max-items", "page-delay", "time", "topic-id"},
		"forward":              {"dest-conversation-id", "src-conversation-id", "src-msg-id", "src-thread-id"},
		"recall-message":       {"conversation-id", "message-id"},
		"add-emoji":            {"conversation-id", "emoji", "message-id"},
		"remove-emoji":         {"conversation-id", "emoji", "message-id"},
		"list-emotion-replies": {"msg-ids"},
		"add-text-emotion":     {"background-id", "conversation-id", "emotion-id", "emotion-name", "message-id", "text"},
		"remove-text-emotion":  {"background-id", "conversation-id", "emotion-id", "emotion-name", "message-id", "text"},
		"update-text-emotion":  {"background-id", "conversation-id", "emotion-id", "emotion-name", "message-id", "old-emotion-id", "text"},
	}
	for leaf, want := range wantByLeaf {
		command, remaining, err := root.Find([]string{"thread", leaf})
		if err != nil || len(remaining) != 0 {
			t.Fatalf("find chat thread %s: command=%v remaining=%v error=%v", leaf, command, remaining, err)
		}
		got := make([]string, 0, len(want))
		command.LocalNonPersistentFlags().VisitAll(func(flag *pflag.Flag) {
			if flag.Name != "help" && !flag.Hidden {
				got = append(got, flag.Name)
			}
		})
		sort.Strings(got)
		sort.Strings(want)
		if !reflect.DeepEqual(got, want) {
			t.Errorf("chat thread %s public flags = %v, want canonical flags %v", leaf, got, want)
		}
	}
}

func TestCrossPlatformCoverageChatThreadParametersMatchLegacyDefinitions(t *testing.T) {
	root := newChatCommand()
	for _, test := range []struct {
		name       string
		legacyPath []string
		threadLeaf string
	}{
		{name: "create-group", legacyPath: []string{"group", "create"}, threadLeaf: "create-group"},
		{name: "send", legacyPath: []string{"message", "send"}, threadLeaf: "send"},
		{name: "list", legacyPath: []string{"message", "list"}, threadLeaf: "list"},
		{name: "reply", legacyPath: []string{"message", "send"}, threadLeaf: "reply"},
		{name: "list-replies", legacyPath: []string{"message", "list-topic-replies"}, threadLeaf: "list-replies"},
		{name: "forward", legacyPath: []string{"message", "forward-topic"}, threadLeaf: "forward"},
		{name: "recall-message", legacyPath: []string{"message", "recall"}, threadLeaf: "recall-message"},
		{name: "add-emoji", legacyPath: []string{"message", "add-emoji"}, threadLeaf: "add-emoji"},
		{name: "remove-emoji", legacyPath: []string{"message", "remove-emoji"}, threadLeaf: "remove-emoji"},
		{name: "list-emotion-replies", legacyPath: []string{"message", "list-emotion-replies"}, threadLeaf: "list-emotion-replies"},
		{name: "add-text-emotion", legacyPath: []string{"message", "add-text-emotion"}, threadLeaf: "add-text-emotion"},
		{name: "remove-text-emotion", legacyPath: []string{"message", "remove-text-emotion"}, threadLeaf: "remove-text-emotion"},
		{name: "update-text-emotion", legacyPath: []string{"message", "update-text-emotion"}, threadLeaf: "update-text-emotion"},
	} {
		t.Run(test.name, func(t *testing.T) {
			legacy, remaining, err := root.Find(test.legacyPath)
			if err != nil || len(remaining) != 0 {
				t.Fatalf("find legacy %v: command=%v remaining=%v error=%v", test.legacyPath, legacy, remaining, err)
			}
			thread, remaining, err := root.Find([]string{"thread", test.threadLeaf})
			if err != nil || len(remaining) != 0 {
				t.Fatalf("find thread %s: command=%v remaining=%v error=%v", test.threadLeaf, thread, remaining, err)
			}
			thread.LocalNonPersistentFlags().VisitAll(func(flag *pflag.Flag) {
				if flag.Name == "help" || flag.Hidden {
					return
				}
				legacyFlag := legacy.Flags().Lookup(flag.Name)
				if legacyFlag == nil {
					t.Errorf("thread --%s has no same-named legacy parameter in %v", flag.Name, test.legacyPath)
					return
				}
				if legacyFlag.Value.Type() != flag.Value.Type() || legacyFlag.DefValue != flag.DefValue {
					t.Errorf("--%s metadata: legacy=(%s,%q) thread=(%s,%q)", flag.Name, legacyFlag.Value.Type(), legacyFlag.DefValue, flag.Value.Type(), flag.DefValue)
				}
			})
		})
	}
}

func TestCrossPlatformCoverageChatThreadTopicParametersMatchLegacyEntrypoints(t *testing.T) {
	root := newChatCommand()
	for _, test := range []struct {
		name       string
		legacyPath []string
		threadPath []string
		flags      []string
	}{
		{
			name:       "create group thread flag",
			legacyPath: []string{"group", "create"},
			threadPath: []string{"thread", "create-group"},
			flags:      []string{"name", "users", "type"},
		},
		{
			name:       "list topic replies",
			legacyPath: []string{"message", "list-topic-replies"},
			threadPath: []string{"thread", "list-replies"},
			flags:      []string{"conversation-id", "topic-id", "time", "limit", "direction", "forward"},
		},
		{
			name:       "forward topic",
			legacyPath: []string{"message", "forward-topic"},
			threadPath: []string{"thread", "forward"},
			flags:      []string{"src-msg-id", "src-conversation-id", "src-thread-id", "dest-conversation-id"},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			legacy, remaining, err := root.Find(test.legacyPath)
			if err != nil || len(remaining) != 0 {
				t.Fatalf("find legacy %v: command=%v remaining=%v error=%v", test.legacyPath, legacy, remaining, err)
			}
			thread, remaining, err := root.Find(test.threadPath)
			if err != nil || len(remaining) != 0 {
				t.Fatalf("find thread %v: command=%v remaining=%v error=%v", test.threadPath, thread, remaining, err)
			}
			for _, name := range test.flags {
				legacyFlag := legacy.Flags().Lookup(name)
				threadFlag := thread.Flags().Lookup(name)
				if legacyFlag == nil || threadFlag == nil {
					t.Fatalf("--%s presence: legacy=%v thread=%v", name, legacyFlag != nil, threadFlag != nil)
				}
				if legacyFlag.Value.Type() != threadFlag.Value.Type() || legacyFlag.DefValue != threadFlag.DefValue || legacyFlag.Hidden != threadFlag.Hidden {
					t.Errorf("--%s metadata: legacy=(%s,%q,hidden=%v) thread=(%s,%q,hidden=%v)", name, legacyFlag.Value.Type(), legacyFlag.DefValue, legacyFlag.Hidden, threadFlag.Value.Type(), threadFlag.DefValue, threadFlag.Hidden)
				}
				_, legacyRequired := legacyFlag.Annotations[cobra.BashCompOneRequiredFlag]
				_, threadRequired := threadFlag.Annotations[cobra.BashCompOneRequiredFlag]
				if legacyRequired != threadRequired {
					t.Errorf("--%s required marker: legacy=%v thread=%v", name, legacyRequired, threadRequired)
				}
			}
		})
	}
}

func TestCrossPlatformCoverageChatThreadNonConversationTargetKeepsHiddenMapping(t *testing.T) {
	command := newChatThreadSendCommand("reply", "thread-id", "Thread openConvThreadId", nil)
	target := command.Flags().Lookup("thread-id")
	mapping := command.Flags().Lookup("conversation-id")
	if target == nil || mapping == nil || !mapping.Hidden {
		t.Fatalf("target=%#v internal mapping=%#v", target, mapping)
	}
}

func TestCrossPlatformCoverageAtomicThreadReplyUsesDirectThreadTarget(t *testing.T) {
	caller := &chatThreadCaller{}
	err := executeAtomicThreadCommand(t, caller,
		"thread", "reply", "--conversation-id", "thread-1", "--text", "收到")
	if err != nil {
		t.Fatal(err)
	}
	if len(caller.calls) != 1 {
		t.Fatalf("calls = %#v, want one write", caller.calls)
	}
	call := caller.calls[0]
	if call.product != "" || call.tool != "send_personal_message" || call.args["openConversationId"] != "thread-1" {
		t.Fatalf("reply call = %#v", call)
	}
	if call.args["referenceOpenMessageId"] != nil || call.args["quotedMessage"] != nil {
		t.Fatalf("thread reply carried quote fields: %#v", call.args)
	}
}

func TestCrossPlatformCoverageAtomicThreadCompatibilityMappings(t *testing.T) {
	t.Run("create", func(t *testing.T) {
		responses := map[string]string{
			"contact/get_current_user_profile": `{"result":{"userId":"owner-1"}}`,
			"im/create_group_conversation":     `{"result":{"openCid":"topic-1"}}`,
		}
		legacy := &chatThreadCaller{responses: responses}
		if err := executeAtomicThreadCommand(t, legacy,
			"group", "create", "--name", "话题圈", "--users", "user-1", "--thread"); err != nil {
			t.Fatal(err)
		}
		thread := &chatThreadCaller{responses: responses}
		if err := executeAtomicThreadCommand(t, thread,
			"thread", "create-group", "--name", "话题圈", "--users", "user-1"); err != nil {
			t.Fatal(err)
		}
		if len(legacy.calls) != 2 || len(thread.calls) != 2 ||
			legacy.calls[1].product != thread.calls[1].product || legacy.calls[1].tool != thread.calls[1].tool ||
			!reflect.DeepEqual(legacy.calls[1].args, thread.calls[1].args) {
			t.Fatalf("legacy=%#v thread=%#v", legacy.calls, thread.calls)
		}
	})

	t.Run("send", func(t *testing.T) {
		legacy := &chatThreadCaller{}
		if err := executeAtomicThreadCommand(t, legacy,
			"message", "send", "--conversation-id", "topic-1", "--text", "新话题", "--idempotency-key", "send-1"); err != nil {
			t.Fatal(err)
		}
		thread := &chatThreadCaller{}
		if err := executeAtomicThreadCommand(t, thread,
			"thread", "send", "--conversation-id", "topic-1", "--text", "新话题", "--idempotency-key", "send-1"); err != nil {
			t.Fatal(err)
		}
		if len(legacy.calls) != 1 || len(thread.calls) != 1 ||
			legacy.calls[0].product != thread.calls[0].product || legacy.calls[0].tool != thread.calls[0].tool ||
			!reflect.DeepEqual(legacy.calls[0].args, thread.calls[0].args) {
			t.Fatalf("legacy=%#v thread=%#v", legacy.calls, thread.calls)
		}
	})

	for _, test := range []struct {
		name       string
		threadPath string
		targetFlag string
		target     string
	}{
		{name: "send mentions", threadPath: "send", targetFlag: "--conversation-id", target: "topic-1"},
		{name: "reply mentions", threadPath: "reply", targetFlag: "--conversation-id", target: "thread-1"},
	} {
		t.Run(test.name, func(t *testing.T) {
			legacy := &chatThreadCaller{}
			if err := executeAtomicThreadCommand(t, legacy,
				"message", "send", "--conversation-id", test.target, "--content", "通知 <@user-open-id> <@all>",
				"--at-open-dingtalk-ids", "user-open-id", "--at-all"); err != nil {
				t.Fatal(err)
			}
			thread := &chatThreadCaller{}
			if err := executeAtomicThreadCommand(t, thread,
				"thread", test.threadPath, test.targetFlag, test.target, "--content", "通知 <@user-open-id> <@all>",
				"--at-open-dingtalk-ids", "user-open-id", "--at-all"); err != nil {
				t.Fatal(err)
			}
			if len(legacy.calls) != 1 || len(thread.calls) != 1 ||
				legacy.calls[0].product != thread.calls[0].product || legacy.calls[0].tool != thread.calls[0].tool ||
				!reflect.DeepEqual(legacy.calls[0].args, thread.calls[0].args) {
				t.Fatalf("legacy=%#v thread=%#v", legacy.calls, thread.calls)
			}
		})
	}

	t.Run("list", func(t *testing.T) {
		responses := map[string]string{
			"chat/list_conversation_message_v2": `{"result":{"messages":[],"hasMore":false}}`,
		}
		legacy := &chatThreadCaller{responses: responses}
		if err := executeAtomicThreadCommand(t, legacy,
			"message", "list", "--conversation-id", "topic-1", "--time", "2026-08-18 10:00:00", "--direction", "older", "--limit", "20"); err != nil {
			t.Fatal(err)
		}
		thread := &chatThreadCaller{responses: responses}
		if err := executeAtomicThreadCommand(t, thread,
			"thread", "list", "--conversation-id", "topic-1", "--time", "2026-08-18 10:00:00", "--direction", "older", "--limit", "20"); err != nil {
			t.Fatal(err)
		}
		if len(legacy.calls) != 1 || len(thread.calls) != 1 ||
			legacy.calls[0].product != thread.calls[0].product || legacy.calls[0].tool != thread.calls[0].tool ||
			!reflect.DeepEqual(legacy.calls[0].args, thread.calls[0].args) {
			t.Fatalf("legacy=%#v thread=%#v", legacy.calls, thread.calls)
		}
	})

	t.Run("list default time", func(t *testing.T) {
		responses := map[string]string{
			"chat/list_conversation_message_v2": `{"result":{"messages":[],"hasMore":false}}`,
		}
		legacy := &chatThreadCaller{responses: responses}
		if err := executeAtomicThreadCommand(t, legacy,
			"message", "list", "--conversation-id", "topic-1"); err != nil {
			t.Fatal(err)
		}
		thread := &chatThreadCaller{responses: responses}
		if err := executeAtomicThreadCommand(t, thread,
			"thread", "list", "--conversation-id", "topic-1"); err != nil {
			t.Fatal(err)
		}
		if len(legacy.calls) != 1 || len(thread.calls) != 1 {
			t.Fatalf("legacy=%#v thread=%#v", legacy.calls, thread.calls)
		}
		legacyTime, legacyErr := parseISOTimeToMillis("time", legacy.calls[0].args["time"].(string))
		threadTime, threadErr := parseISOTimeToMillis("time", thread.calls[0].args["time"].(string))
		if legacyErr != nil || threadErr != nil || legacyTime-threadTime > 5000 || threadTime-legacyTime > 5000 {
			t.Fatalf("default times differ: legacy=%#v thread=%#v errors=(%v, %v)", legacy.calls[0].args["time"], thread.calls[0].args["time"], legacyErr, threadErr)
		}
		legacy.calls[0].args["time"] = "<default-time>"
		thread.calls[0].args["time"] = "<default-time>"
		if legacy.calls[0].product != thread.calls[0].product || legacy.calls[0].tool != thread.calls[0].tool ||
			!reflect.DeepEqual(legacy.calls[0].args, thread.calls[0].args) {
			t.Fatalf("legacy=%#v thread=%#v", legacy.calls, thread.calls)
		}
	})

	t.Run("reply", func(t *testing.T) {
		legacy := &chatThreadCaller{}
		if err := executeAtomicThreadCommand(t, legacy,
			"message", "send", "--conversation-id", "thread-1", "--text", "直接回复", "--idempotency-key", "reply-1"); err != nil {
			t.Fatal(err)
		}
		thread := &chatThreadCaller{}
		if err := executeAtomicThreadCommand(t, thread,
			"thread", "reply", "--conversation-id", "thread-1", "--text", "直接回复", "--idempotency-key", "reply-1"); err != nil {
			t.Fatal(err)
		}
		if len(legacy.calls) != 1 || len(thread.calls) != 1 ||
			legacy.calls[0].product != thread.calls[0].product || legacy.calls[0].tool != thread.calls[0].tool ||
			!reflect.DeepEqual(legacy.calls[0].args, thread.calls[0].args) {
			t.Fatalf("legacy=%#v thread=%#v", legacy.calls, thread.calls)
		}
	})

	t.Run("reply preuploaded file", func(t *testing.T) {
		legacy := &chatThreadCaller{}
		if err := executeAtomicThreadCommand(t, legacy,
			"message", "send", "--conversation-id", "thread-1", "--msg-type", "file",
			"--dentry-id", "101", "--space-id", "202", "--file-name", "fixture.txt",
			"--file-type", "txt", "--file-size", "12", "--file", "/fixture.txt"); err != nil {
			t.Fatal(err)
		}
		thread := &chatThreadCaller{}
		if err := executeAtomicThreadCommand(t, thread,
			"thread", "reply", "--conversation-id", "thread-1", "--msg-type", "file",
			"--dentry-id", "101", "--space-id", "202", "--file-name", "fixture.txt",
			"--file-type", "txt", "--file-size", "12", "--file", "/fixture.txt"); err != nil {
			t.Fatal(err)
		}
		if len(legacy.calls) != 1 || len(thread.calls) != 1 ||
			legacy.calls[0].product != thread.calls[0].product || legacy.calls[0].tool != thread.calls[0].tool ||
			!reflect.DeepEqual(legacy.calls[0].args, thread.calls[0].args) {
			t.Fatalf("legacy=%#v thread=%#v", legacy.calls, thread.calls)
		}
	})

	t.Run("list replies", func(t *testing.T) {
		caller := &chatThreadCaller{responses: map[string]string{
			"chat/list_topic_replies": `{"result":{"messages":[],"hasMore":false}}`,
		}}
		err := executeAtomicThreadCommand(t, caller,
			"thread", "list-replies", "--conversation-id", "topic-1", "--topic-id", "thread-1", "--time", "2026-08-18 10:00:00", "--direction", "newer", "--limit", "20")
		if err != nil {
			t.Fatal(err)
		}
		want := map[string]any{"openconversationId": "topic-1", "topicId": "thread-1", "startTime": "2026-08-18 10:00:00", "forward": true, "pageSize": 20}
		if len(caller.calls) != 1 || caller.calls[0].product != "chat" || caller.calls[0].tool != "list_topic_replies" || !reflect.DeepEqual(caller.calls[0].args, want) {
			t.Fatalf("calls = %#v, want %#v", caller.calls, want)
		}
		legacy := &chatThreadCaller{responses: map[string]string{
			"chat/list_topic_replies": `{"result":{"messages":[],"hasMore":false}}`,
		}}
		if err := executeAtomicThreadCommand(t, legacy,
			"message", "list-topic-replies", "--conversation-id", "topic-1", "--topic-id", "thread-1", "--time", "2026-08-18 10:00:00", "--direction", "newer", "--limit", "20"); err != nil {
			t.Fatal(err)
		}
		if len(legacy.calls) != 1 || !reflect.DeepEqual(legacy.calls[0].args, caller.calls[0].args) {
			t.Fatalf("legacy=%#v thread=%#v", legacy.calls, caller.calls)
		}
	})

	t.Run("forward", func(t *testing.T) {
		caller := &chatThreadCaller{}
		err := executeAtomicThreadCommand(t, caller,
			"thread", "forward", "--src-msg-id", "message-1", "--src-conversation-id", "topic-1", "--src-thread-id", "thread-1", "--dest-conversation-id", "conversation-2")
		if err != nil {
			t.Fatal(err)
		}
		want := map[string]any{
			"srcOpenMessageId": "message-1", "srcOpenConversationId": "topic-1",
			"srcOpenConvThreadId": "thread-1", "destOpenConversationId": "conversation-2",
		}
		if len(caller.calls) != 1 || caller.calls[0].product != "im" || caller.calls[0].tool != "forward_topic" || !reflect.DeepEqual(caller.calls[0].args, want) {
			t.Fatalf("calls = %#v, want %#v", caller.calls, want)
		}
		legacy := &chatThreadCaller{}
		if err := executeAtomicThreadCommand(t, legacy,
			"message", "forward-topic", "--src-msg-id", "message-1", "--src-conversation-id", "topic-1", "--src-thread-id", "thread-1", "--dest-conversation-id", "conversation-2"); err != nil {
			t.Fatal(err)
		}
		if len(legacy.calls) != 1 || !reflect.DeepEqual(legacy.calls[0].args, caller.calls[0].args) {
			t.Fatalf("legacy=%#v thread=%#v", legacy.calls, caller.calls)
		}
	})
}

func TestCrossPlatformCoverageAtomicThreadQuoteReplyIsRejectedBeforeWrite(t *testing.T) {
	caller := &chatThreadCaller{responses: map[string]string{
		"im/list_messages_by_ids":    `{"result":{"messages":[{"openMessageId":"root-1","openConversationId":"topic-1","openConvThreadId":"thread-1"}]}}`,
		"chat/get_conversation_info": `{"success":true,"result":{"conversationInfo":{"openConversationId":"topic-1","convThreadEnabled":true}}}`,
	}}
	err := executeAtomicThreadCommand(t, caller,
		"message", "reply", "--conversation-id", "topic-1", "--ref-msg-id", "root-1",
		"--ref-sender", "DAAAAAAAAAAAiE", "--text", "错误引用")
	var typed *apperrors.Error
	if err == nil || !errors.As(err, &typed) || typed.Reason != "topic_quote_reply_disabled" {
		t.Fatalf("error = %v", err)
	}
	if len(caller.calls) != 2 || caller.calls[1].tool != "get_conversation_info" {
		t.Fatalf("quote guard reached write: %#v", caller.calls)
	}
}

func TestCrossPlatformCoverageAtomicThreadBotQuoteReplyIsRejectedBeforeWrite(t *testing.T) {
	caller := &chatThreadCaller{responses: map[string]string{
		"im/list_messages_by_ids":    `{"result":{"messages":[{"openMessageId":"root-1","openConversationId":"topic-1","openConvThreadId":"thread-1"}]}}`,
		"chat/get_conversation_info": `{"success":true,"result":{"conversationInfo":{"openConversationId":"topic-1","convThreadEnabled":true}}}`,
	}}
	err := executeAtomicThreadCommand(t, caller,
		"message", "send-by-bot", "--robot-code", "robot-1", "--conversation-id", "topic-1",
		"--reply", "root-1", "--ref-sender", "DAAAAAAAAAAAiE", "--text", "错误引用")
	var typed *apperrors.Error
	if err == nil || !errors.As(err, &typed) || typed.Reason != "topic_quote_reply_disabled" {
		t.Fatalf("error = %v", err)
	}
	if len(caller.calls) != 2 || caller.calls[1].tool != "get_conversation_info" {
		t.Fatalf("bot quote guard reached write: %#v", caller.calls)
	}
}

func TestCrossPlatformCoverageAtomicThreadQuoteReplyAllowsOrdinaryGroupThreadMessage(t *testing.T) {
	caller := &chatThreadCaller{responses: map[string]string{
		"im/list_messages_by_ids":    `{"result":{"messages":[{"openMessageId":"reply-1","openConversationId":"group-1","openConvThreadId":"thread-1"}]}}`,
		"chat/get_conversation_info": `{"success":true,"result":{"conversationInfo":{"openConversationId":"group-1","convThreadEnabled":false}}}`,
	}}
	if err := executeAtomicThreadCommand(t, caller,
		"message", "reply", "--group", "group-1", "--ref-msg-id", "reply-1",
		"--ref-sender", "DAAAAAAAAAAAiE", "--text", "普通群 Thread 引用回复"); err != nil {
		t.Fatal(err)
	}
	if len(caller.calls) != 3 || caller.calls[0].tool != "list_messages_by_ids" ||
		caller.calls[1].tool != "get_conversation_info" || caller.calls[2].tool != "send_personal_message" {
		t.Fatalf("calls = %#v", caller.calls)
	}
}

func TestCrossPlatformCoverageAtomicThreadQuoteReplyDryRunSkipsRemotePreflight(t *testing.T) {
	for _, test := range []struct {
		name string
		args []string
	}{
		{
			name: "message reply",
			args: []string{
				"message", "reply", "--conversation-id", "conversation-1", "--ref-msg-id", "message-1",
				"--ref-sender", "DAAAAAAAAAAAiE", "--text", "dry-run reply",
			},
		},
		{
			name: "message send-by-bot reply",
			args: []string{
				"message", "send-by-bot", "--robot-code", "robot-1", "--conversation-id", "conversation-1",
				"--reply", "message-1", "--ref-sender", "DAAAAAAAAAAAiE", "--text", "dry-run reply",
			},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			testseam.Protect(t, &deps)
			caller := &chatThreadCaller{dryRun: true}
			if err := runChatCoverageCommand(t, caller, test.args...); err != nil {
				t.Fatal(err)
			}
			if len(caller.calls) != 0 {
				t.Fatalf("dry-run made remote calls: %#v", caller.calls)
			}
		})
	}
}

func TestCrossPlatformCoverageAtomicThreadQuoteGuardFailsClosedWhenConversationLookupFails(t *testing.T) {
	caller := &chatThreadCaller{
		responses: map[string]string{
			"im/list_messages_by_ids": `{"result":{"messages":[{"openMessageId":"root-1","openConversationId":"topic-1"}]}}`,
		},
		errors: map[string]error{"chat/get_conversation_info": errors.New("conversation lookup unavailable")},
	}
	err := executeAtomicThreadCommand(t, caller,
		"message", "reply", "--conversation-id", "topic-1", "--ref-msg-id", "root-1",
		"--ref-sender", "DAAAAAAAAAAAiE", "--text", "错误引用")
	var typed *apperrors.Error
	if err == nil || !errors.As(err, &typed) || typed.Reason != "topic_quote_guard_unavailable" {
		t.Fatalf("error = %v", err)
	}
	if len(caller.calls) != 2 || caller.calls[1].tool != "get_conversation_info" {
		t.Fatalf("quote guard reached write: %#v", caller.calls)
	}
}

func TestCrossPlatformCoverageAtomicThreadQuoteGuardFailsClosedWhenMessageLookupFails(t *testing.T) {
	caller := &chatThreadCaller{errors: map[string]error{
		"im/list_messages_by_ids": errors.New("message lookup unavailable"),
	}}
	err := executeAtomicThreadCommand(t, caller,
		"message", "reply", "--conversation-id", "topic-1", "--ref-msg-id", "root-1",
		"--ref-sender", "DAAAAAAAAAAAiE", "--text", "错误引用")
	var typed *apperrors.Error
	if err == nil || !errors.As(err, &typed) || typed.Reason != "topic_quote_guard_unavailable" {
		t.Fatalf("error = %v", err)
	}
	if len(caller.calls) != 1 || caller.calls[0].tool != "list_messages_by_ids" {
		t.Fatalf("quote guard reached write: %#v", caller.calls)
	}
}

func TestCrossPlatformCoverageAtomicThreadQuoteGuardRejectsInvalidMessageResults(t *testing.T) {
	for _, test := range []struct {
		name     string
		response string
	}{
		{name: "invalid response", response: `<html>bad gateway</html>`},
		{name: "requested message missing", response: `{"result":{"messages":[{"openMessageId":"other-message"}]}}`},
		{name: "conversation missing", response: `{"result":{"messages":[{"openMessageId":"root-1"}]}}`},
		{name: "different conversation", response: `{"result":{"messages":[{"openMessageId":"root-1","openConversationId":"other-group"}]}}`},
	} {
		t.Run(test.name, func(t *testing.T) {
			caller := &chatThreadCaller{responses: map[string]string{
				"im/list_messages_by_ids": test.response,
			}}
			err := executeAtomicThreadCommand(t, caller,
				"message", "reply", "--conversation-id", "topic-1", "--ref-msg-id", "root-1",
				"--ref-sender", "DAAAAAAAAAAAiE", "--text", "错误引用")
			var typed *apperrors.Error
			if err == nil || !errors.As(err, &typed) || typed.Reason != "topic_quote_guard_unavailable" {
				t.Fatalf("error = %v", err)
			}
			if len(caller.calls) != 1 || caller.calls[0].tool != "list_messages_by_ids" {
				t.Fatalf("quote guard reached conversation lookup or write: %#v", caller.calls)
			}
		})
	}
}

func TestCrossPlatformCoverageAtomicThreadQuoteGuardRejectsConversationFailuresAndTopics(t *testing.T) {
	for _, test := range []struct {
		name       string
		response   string
		wantReason string
	}{
		{name: "invalid response", response: `<html>bad gateway</html>`, wantReason: "topic_quote_guard_unavailable"},
		{name: "unsuccessful response", response: `{"success":false,"result":{"conversationInfo":{"openConversationId":"topic-1"}}}`, wantReason: "topic_quote_guard_unavailable"},
		{name: "invalid topic indicator", response: `{"success":true,"result":{"conversationInfo":{"openConversationId":"topic-1","convThreadEnabled":"unknown"}}}`, wantReason: "topic_quote_guard_unavailable"},
		{name: "false indicator without conversation", response: `{"success":true,"result":{"conversationInfo":{"convThreadEnabled":false}}}`, wantReason: "topic_quote_guard_unavailable"},
		{name: "false indicator from different conversation", response: `{"success":true,"result":{"conversationInfo":{"openConversationId":"other-group","convThreadEnabled":false}}}`, wantReason: "topic_quote_guard_unavailable"},
		{name: "matching fields split across objects", response: `{"success":true,"result":{"conversationInfo":{"openConversationId":"other-group","metadata":{"openConversationId":"topic-1","convThreadEnabled":false}}}}`, wantReason: "topic_quote_guard_unavailable"},
		{name: "different conversation", response: `{"success":true,"result":{"conversationInfo":{"openConversationId":"other-group"}}}`, wantReason: "topic_quote_guard_unavailable"},
		{name: "topic conversation", response: `{"success":true,"result":{"conversationInfo":{"openConversationId":"topic-1","convThreadEnabled":true}}}`, wantReason: "topic_quote_reply_disabled"},
	} {
		t.Run(test.name, func(t *testing.T) {
			caller := &chatThreadCaller{responses: map[string]string{
				"im/list_messages_by_ids":    `{"result":{"messages":[{"openMessageId":"root-1","openConversationId":"topic-1"}]}}`,
				"chat/get_conversation_info": test.response,
			}}
			err := executeAtomicThreadCommand(t, caller,
				"message", "reply", "--conversation-id", "topic-1", "--ref-msg-id", "root-1",
				"--ref-sender", "DAAAAAAAAAAAiE", "--text", "错误引用")
			var typed *apperrors.Error
			if err == nil || !errors.As(err, &typed) || typed.Reason != test.wantReason {
				t.Fatalf("error = %v, want reason %q", err, test.wantReason)
			}
			if len(caller.calls) != 2 || caller.calls[1].tool != "get_conversation_info" {
				t.Fatalf("quote guard calls = %#v", caller.calls)
			}
		})
	}
}

func TestCrossPlatformCoverageAtomicThreadQuoteGuardAllowsOrdinaryConversationFromSparseTopicFields(t *testing.T) {
	for _, test := range []struct {
		name     string
		args     []string
		wantTool string
	}{
		{
			name: "personal reply",
			args: []string{
				"message", "reply", "--conversation-id", "cid", "--ref-msg-id", "message-1",
				"--ref-sender", "DAAAAAAAAAAAiE", "--text", "普通引用",
			},
			wantTool: "send_personal_message",
		},
		{
			name: "bot reply",
			args: []string{
				"message", "send-by-bot", "--robot-code", "robot-1", "--conversation-id", "cid",
				"--reply", "message-1", "--ref-sender", "DAAAAAAAAAAAiE", "--text", "普通引用",
			},
			wantTool: "send_robot_group_message",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			caller := &chatThreadCaller{responses: map[string]string{
				"im/list_messages_by_ids":    `{"result":{"messages":[{"openMessageId":"message-1","openConversationId":"cid"}]}}`,
				"chat/get_conversation_info": `{"success":true,"result":{"conversationInfo":{"openConversationId":"cid","title":"ordinary group","singleChat":false,"extension":{"newCSpaceIdIM":"space"}}}}`,
				"im/search_groups":           `{"success":true,"result":{"groups":[{"openConversationId":"cid","title":"ordinary group","channel":false}],"hasMore":false}}`,
			}}
			if err := executeAtomicThreadCommand(t, caller, test.args...); err != nil {
				t.Fatal(err)
			}
			if len(caller.calls) != 4 || caller.calls[0].tool != "list_messages_by_ids" ||
				caller.calls[1].tool != "get_conversation_info" || caller.calls[2].tool != "search_groups" ||
				caller.calls[2].product != "im" || caller.calls[2].args["keyword"] != "ordinary group" ||
				caller.calls[3].tool != test.wantTool {
				t.Fatalf("calls = %#v", caller.calls)
			}
		})
	}
}

func TestCrossPlatformCoverageAtomicThreadQuoteGuardAllowsSingleChat(t *testing.T) {
	for _, flag := range []string{"group", "conversation-id"} {
		t.Run(flag, func(t *testing.T) {
			caller := &chatThreadCaller{responses: map[string]string{
				"im/list_messages_by_ids":    `{"result":{"messages":[{"openMessageId":"message-1","openConversationId":"cid"}]}}`,
				"chat/get_conversation_info": `{"success":true,"result":{"conversationInfo":{"openConversationId":"cid","singleChat":true}}}`,
			}}
			if err := executeAtomicThreadCommand(t, caller, "message", "reply", "--"+flag, "cid", "--ref-msg-id", "message-1", "--ref-sender", "DAAAAAAAAAAAiE", "--content", "普通引用"); err != nil {
				t.Fatal(err)
			}
			if len(caller.calls) != 3 || caller.calls[2].tool != "send_personal_message" {
				t.Fatalf("calls = %#v", caller.calls)
			}
			for _, call := range caller.calls[1:] {
				if call.args["openConversationId"] != "cid" {
					t.Fatalf("call = %#v", call)
				}
			}
		})
	}
}

func TestCrossPlatformCoverageAtomicThreadQuoteGuardRequiresPositiveChannelForSparseTopicFields(t *testing.T) {
	for _, test := range []struct {
		name           string
		searchResponse string
		searchError    error
		wantReason     string
	}{
		{
			name:           "topic channel",
			searchResponse: `{"success":true,"result":{"groups":[{"openConversationId":"cid","title":"topic group","channel":true}],"hasMore":false}}`,
			wantReason:     "topic_quote_reply_disabled",
		},
		{
			name:           "missing channel",
			searchResponse: `{"success":true,"result":{"groups":[{"openConversationId":"cid","title":"topic group"}],"hasMore":false}}`,
			wantReason:     "topic_quote_guard_unavailable",
		},
		{
			name:           "different conversation",
			searchResponse: `{"success":true,"result":{"groups":[{"openConversationId":"other","title":"topic group","channel":false}],"hasMore":false}}`,
			wantReason:     "topic_quote_guard_unavailable",
		},
		{
			name:           "invalid search response",
			searchResponse: `<html>bad gateway</html>`,
			wantReason:     "topic_quote_guard_unavailable",
		},
		{
			name:        "search call error",
			searchError: errors.New("search unavailable"),
			wantReason:  "topic_quote_guard_unavailable",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			caller := &chatThreadCaller{responses: map[string]string{
				"im/list_messages_by_ids":    `{"result":{"messages":[{"openMessageId":"message-1","openConversationId":"cid"}]}}`,
				"chat/get_conversation_info": `{"success":true,"result":{"conversationInfo":{"openConversationId":"cid","title":"topic group","singleChat":false}}}`,
				"im/search_groups":           test.searchResponse,
			}, errors: map[string]error{"im/search_groups": test.searchError}}
			err := executeAtomicThreadCommand(t, caller,
				"message", "reply", "--conversation-id", "cid", "--ref-msg-id", "message-1",
				"--ref-sender", "DAAAAAAAAAAAiE", "--text", "引用")
			var typed *apperrors.Error
			if err == nil || !errors.As(err, &typed) || typed.Reason != test.wantReason {
				t.Fatalf("error = %v, want reason %q", err, test.wantReason)
			}
			if len(caller.calls) != 3 || caller.calls[2].tool != "search_groups" {
				t.Fatalf("quote guard reached write: %#v", caller.calls)
			}
		})
	}
}

func TestCrossPlatformCoverageChatThreadMessageCommandsValidateAndReuseExistingPayloads(t *testing.T) {
	messageResponse := `{"result":{"messages":[{"openMessageId":"message-1","openConvThreadId":"thread-1"}]}}`
	for _, test := range []struct {
		name     string
		args     []string
		wantTool string
		wantArgs map[string]any
	}{
		{
			name:     "recall message",
			args:     []string{"thread", "recall-message", "--conversation-id", "conversation-1", "--message-id", "message-1"},
			wantTool: "recall_message",
			wantArgs: map[string]any{"openConversationId": "conversation-1", "openMessageId": "message-1"},
		},
		{
			name:     "add emoji",
			args:     []string{"thread", "add-emoji", "--conversation-id", "conversation-1", "--message-id", "message-1", "--emoji", "赞"},
			wantTool: "add_emoji_reaction",
			wantArgs: map[string]any{"openConversationId": "conversation-1", "openMsgId": "message-1", "emojiName": "赞"},
		},
		{
			name:     "remove emoji",
			args:     []string{"thread", "remove-emoji", "--conversation-id", "conversation-1", "--message-id", "message-1", "--emoji", "赞"},
			wantTool: "remove_emoji_reaction",
			wantArgs: map[string]any{"openConversationId": "conversation-1", "openMsgId": "message-1", "emojiName": "赞"},
		},
		{
			name:     "add text emotion",
			args:     []string{"thread", "add-text-emotion", "--conversation-id", "conversation-1", "--message-id", "message-1", "--emotion-id", "emotion-1", "--emotion-name", "处理中", "--text", "处理中", "--background-id", "bg-1"},
			wantTool: "add_text_emotion",
			wantArgs: map[string]any{"openConversationId": "conversation-1", "openMsgId": "message-1", "emotionId": "emotion-1", "emotionName": "处理中", "text": "处理中", "backgroundId": "bg-1"},
		},
		{
			name:     "remove text emotion",
			args:     []string{"thread", "remove-text-emotion", "--conversation-id", "conversation-1", "--message-id", "message-1", "--emotion-id", "emotion-1", "--emotion-name", "处理中", "--text", "处理中", "--background-id", "bg-1"},
			wantTool: "remove_text_emotion",
			wantArgs: map[string]any{"openConversationId": "conversation-1", "openMsgId": "message-1", "emotionId": "emotion-1", "emotionName": "处理中", "text": "处理中", "backgroundId": "bg-1"},
		},
		{
			name:     "update text emotion",
			args:     []string{"thread", "update-text-emotion", "--conversation-id", "conversation-1", "--message-id", "message-1", "--old-emotion-id", "emotion-old", "--emotion-id", "emotion-new", "--emotion-name", "已完成", "--text", "已完成", "--background-id", "bg-2"},
			wantTool: "update_text_emotion",
			wantArgs: map[string]any{"openConversationId": "conversation-1", "openMsgId": "message-1", "oldEmotionId": "emotion-old", "emotionId": "emotion-new", "emotionName": "已完成", "text": "已完成", "backgroundId": "bg-2"},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			caller := &chatThreadCaller{responses: map[string]string{"im/list_messages_by_ids": messageResponse}}
			if err := executeAtomicThreadCommand(t, caller, test.args...); err != nil {
				t.Fatal(err)
			}
			if len(caller.calls) != 2 || caller.calls[0].tool != "list_messages_by_ids" || caller.calls[1].tool != test.wantTool || !reflect.DeepEqual(caller.calls[1].args, test.wantArgs) {
				t.Fatalf("calls = %#v, want tool=%s args=%#v", caller.calls, test.wantTool, test.wantArgs)
			}
		})
	}
}

func TestCrossPlatformCoverageChatThreadReplyMessageKeepsParentConversationSemantics(t *testing.T) {
	caller := &chatThreadCaller{responses: map[string]string{
		"im/list_messages_by_ids":           `{"result":{"messages":[{"openMessageId":"reply-1","openConversationId":"parent-1"}]}}`,
		"chat/list_conversation_message_v2": `{"result":{"messages":[{"openMessageId":"root-1","openConvThreadId":"thread-1"}],"hasMore":false}}`,
		"chat/list_topic_replies":           `{"result":{"messages":[{"openMessageId":"reply-1","openConversationId":"parent-1"}],"hasMore":false}}`,
	}}
	if err := executeAtomicThreadCommand(t, caller,
		"thread", "recall-message", "--conversation-id", "parent-1", "--message-id", "reply-1"); err != nil {
		t.Fatal(err)
	}
	if len(caller.calls) != 4 || caller.calls[0].tool != "list_messages_by_ids" ||
		caller.calls[1].tool != "list_conversation_message_v2" || caller.calls[2].tool != "list_topic_replies" ||
		caller.calls[3].tool != "recall_message" {
		t.Fatalf("calls = %#v", caller.calls)
	}
	wantRecall := map[string]any{"openConversationId": "parent-1", "openMessageId": "reply-1"}
	if !reflect.DeepEqual(caller.calls[3].args, wantRecall) {
		t.Fatalf("recall args = %#v, want %#v", caller.calls[3].args, wantRecall)
	}
	wantLookup := map[string]any{
		"openconversationId": "parent-1",
		"topicId":            "thread-1",
		"forward":            false,
		"pageSize":           100,
	}
	if !reflect.DeepEqual(caller.calls[2].args, wantLookup) {
		t.Fatalf("reply lookup args = %#v, want %#v", caller.calls[2].args, wantLookup)
	}
}

func TestCrossPlatformCoverageAtomicThreadOwnershipPaginationFailures(t *testing.T) {
	messageLookup := `{"result":{"messages":[{"openMessageId":"reply-1","openConversationId":"parent-1"}]}}`
	page := func(messageID string, cursor int64) string {
		return fmt.Sprintf(`{"result":{"messages":[{"openMessageId":%q}],"hasMore":true,"nextCursor":%q}}`, messageID, fmt.Sprint(cursor))
	}
	pageLimitResponses := func(prefix string) []string {
		responses := make([]string, 100)
		for i := range responses {
			responses[i] = page(fmt.Sprintf("%s-%d", prefix, i), 1787000000000+int64(i))
		}
		return responses
	}
	run := func(t *testing.T, caller *chatThreadCaller, conversationID string) error {
		t.Helper()
		return executeAtomicThreadCommand(t, caller,
			"thread", "add-emoji", "--conversation-id", conversationID,
			"--message-id", "reply-1", "--emoji", "赞")
	}
	assertReason := func(t *testing.T, err error, want string) {
		t.Helper()
		var typed *apperrors.Error
		if err == nil || !errors.As(err, &typed) || typed.Reason != want {
			t.Fatalf("error = %v, want reason %q", err, want)
		}
	}
	countCalls := func(caller *chatThreadCaller, tool string) int {
		count := 0
		for _, call := range caller.calls {
			if call.tool == tool {
				count++
			}
		}
		return count
	}

	t.Run("direct reply lookup call error", func(t *testing.T) {
		want := errors.New("reply lookup unavailable")
		caller := &chatThreadCaller{
			responses: map[string]string{"im/list_messages_by_ids": messageLookup},
			errors:    map[string]error{"chat/list_topic_replies": want},
		}
		if err := run(t, caller, "thread-1"); !errors.Is(err, want) {
			t.Fatalf("error = %v, want %v", err, want)
		}
	})

	for _, test := range []struct {
		name     string
		response string
		reason   string
	}{
		{name: "direct reply invalid JSON", response: `<html>bad gateway</html>`, reason: "thread_response_invalid"},
		{name: "direct reply missing pagination state", response: `{"result":{"messages":[]}}`, reason: "thread_response_invalid"},
		{name: "direct reply exhausted", response: `{"result":{"messages":[],"hasMore":false}}`, reason: "message_not_in_thread"},
		{name: "direct reply stuck cursor", response: page("other-reply", 1787000000000), reason: "thread_response_invalid"},
	} {
		t.Run(test.name, func(t *testing.T) {
			caller := &chatThreadCaller{responses: map[string]string{
				"im/list_messages_by_ids": messageLookup,
				"chat/list_topic_replies": test.response,
			}}
			assertReason(t, run(t, caller, "thread-1"), test.reason)
		})
	}

	t.Run("direct reply page limit", func(t *testing.T) {
		caller := &chatThreadCaller{
			responses: map[string]string{"im/list_messages_by_ids": messageLookup},
			responseQueues: map[string][]string{
				"chat/list_topic_replies": pageLimitResponses("other-reply"),
			},
		}
		assertReason(t, run(t, caller, "thread-1"), "thread_response_invalid")
		if got := countCalls(caller, "list_topic_replies"); got != 100 {
			t.Fatalf("reply page calls = %d, want 100", got)
		}
	})

	t.Run("conversation lookup call error", func(t *testing.T) {
		want := errors.New("conversation lookup unavailable")
		caller := &chatThreadCaller{
			responses: map[string]string{"im/list_messages_by_ids": messageLookup},
			errors:    map[string]error{"chat/list_conversation_message_v2": want},
		}
		if err := run(t, caller, "parent-1"); !errors.Is(err, want) {
			t.Fatalf("error = %v, want %v", err, want)
		}
	})

	t.Run("conversation reply lookup call error", func(t *testing.T) {
		want := errors.New("nested reply lookup unavailable")
		caller := &chatThreadCaller{
			responses: map[string]string{
				"im/list_messages_by_ids":           messageLookup,
				"chat/list_conversation_message_v2": `{"result":{"messages":[{"openMessageId":"root-1","openConvThreadId":"thread-1"}],"hasMore":false}}`,
			},
			errors: map[string]error{"chat/list_topic_replies": want},
		}
		if err := run(t, caller, "parent-1"); !errors.Is(err, want) {
			t.Fatalf("error = %v, want %v", err, want)
		}
	})

	for _, test := range []struct {
		name     string
		response string
		reason   string
	}{
		{name: "conversation invalid JSON", response: `<html>bad gateway</html>`, reason: "thread_response_invalid"},
		{name: "conversation missing pagination state", response: `{"result":{"messages":[]}}`, reason: "thread_response_invalid"},
		{name: "conversation exhausted", response: `{"result":{"messages":[],"hasMore":false}}`, reason: "message_not_in_thread"},
		{name: "conversation stuck cursor", response: page("ordinary", 1787000000000), reason: "thread_response_invalid"},
	} {
		t.Run(test.name, func(t *testing.T) {
			caller := &chatThreadCaller{responses: map[string]string{
				"im/list_messages_by_ids":           messageLookup,
				"chat/list_conversation_message_v2": test.response,
			}}
			assertReason(t, run(t, caller, "parent-1"), test.reason)
		})
	}

	t.Run("conversation page limit", func(t *testing.T) {
		caller := &chatThreadCaller{
			responses: map[string]string{"im/list_messages_by_ids": messageLookup},
			responseQueues: map[string][]string{
				"chat/list_conversation_message_v2": pageLimitResponses("ordinary"),
			},
		}
		assertReason(t, run(t, caller, "parent-1"), "thread_response_invalid")
		if got := countCalls(caller, "list_conversation_message_v2"); got != 100 {
			t.Fatalf("conversation page calls = %d, want 100", got)
		}
	})

	t.Run("conversation thread limit", func(t *testing.T) {
		messages := make([]map[string]any, 101)
		for i := range messages {
			messages[i] = map[string]any{
				"openMessageId":    fmt.Sprintf("root-%d", i),
				"openConvThreadId": fmt.Sprintf("thread-%d", i),
			}
		}
		encoded, err := json.Marshal(map[string]any{"result": map[string]any{"messages": messages, "hasMore": false}})
		if err != nil {
			t.Fatal(err)
		}
		caller := &chatThreadCaller{responses: map[string]string{
			"im/list_messages_by_ids":           messageLookup,
			"chat/list_conversation_message_v2": string(encoded),
			"chat/list_topic_replies":           `{"result":{"messages":[],"hasMore":false}}`,
		}}
		assertReason(t, run(t, caller, "parent-1"), "thread_response_invalid")
		if got := countCalls(caller, "list_topic_replies"); got != 100 {
			t.Fatalf("thread reply checks = %d, want 100", got)
		}
	})
}

func TestCrossPlatformCoverageChatThreadEmotionCommandsRewriteParentConversation(t *testing.T) {
	messageResponse := `{"result":{"messages":[{"openMessageId":"message-1","openConversationId":"parent-1","openConvThreadId":"thread-1"}]}}`
	for _, test := range []struct {
		name     string
		args     []string
		wantTool string
	}{
		{name: "add emoji", args: []string{"thread", "add-emoji", "--conversation-id", "thread-1", "--message-id", "message-1", "--emoji", "赞"}, wantTool: "add_emoji_reaction"},
		{name: "remove emoji", args: []string{"thread", "remove-emoji", "--conversation-id", "thread-1", "--message-id", "message-1", "--emoji", "赞"}, wantTool: "remove_emoji_reaction"},
		{name: "add text emotion", args: []string{"thread", "add-text-emotion", "--conversation-id", "thread-1", "--message-id", "message-1", "--emotion-id", "emotion-1", "--emotion-name", "处理中", "--text", "处理中", "--background-id", "bg-1"}, wantTool: "add_text_emotion"},
		{name: "remove text emotion", args: []string{"thread", "remove-text-emotion", "--conversation-id", "thread-1", "--message-id", "message-1", "--emotion-id", "emotion-1", "--emotion-name", "处理中", "--text", "处理中", "--background-id", "bg-1"}, wantTool: "remove_text_emotion"},
		{name: "update text emotion", args: []string{"thread", "update-text-emotion", "--conversation-id", "thread-1", "--message-id", "message-1", "--old-emotion-id", "emotion-old", "--emotion-id", "emotion-new", "--emotion-name", "已完成", "--text", "已完成", "--background-id", "bg-2"}, wantTool: "update_text_emotion"},
	} {
		t.Run(test.name, func(t *testing.T) {
			caller := &chatThreadCaller{responses: map[string]string{"im/list_messages_by_ids": messageResponse}}
			if err := executeAtomicThreadCommand(t, caller, test.args...); err != nil {
				t.Fatal(err)
			}
			if len(caller.calls) != 2 || caller.calls[1].tool != test.wantTool || caller.calls[1].args["openConversationId"] != "parent-1" {
				t.Fatalf("calls = %#v", caller.calls)
			}
		})
	}
}

func TestCrossPlatformCoverageChatThreadBatchEmotionAndOwnershipFailures(t *testing.T) {
	caller := &chatThreadCaller{responses: map[string]string{
		"im/list_messages_by_ids": `{"result":{"messages":[{"openMessageId":"message-1","openConvThreadId":"thread-1"},{"openMessageId":"message-2","openConvThreadId":"thread-1"}]}}`,
	}}
	if err := executeAtomicThreadCommand(t, caller, "thread", "list-emotion-replies", "--msg-ids", "message-1,message-2"); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{"openMessageIds": []string{"message-1", "message-2"}}
	if len(caller.calls) != 2 || caller.calls[1].tool != "list_message_emotion_replies" || !reflect.DeepEqual(caller.calls[1].args, want) {
		t.Fatalf("calls = %#v, want %#v", caller.calls, want)
	}

	nonThread := &chatThreadCaller{responses: map[string]string{
		"im/list_messages_by_ids": `{"result":{"messages":[{"openMessageId":"message-1"}]}}`,
	}}
	err := executeAtomicThreadCommand(t, nonThread, "thread", "add-emoji", "--conversation-id", "conversation-1", "--message-id", "message-1", "--emoji", "赞")
	var typed *apperrors.Error
	if err == nil || !errors.As(err, &typed) || typed.Reason != "message_not_in_thread" || len(nonThread.calls) != 1 {
		t.Fatalf("error=%v calls=%#v", err, nonThread.calls)
	}
}

func TestCrossPlatformCoverageDetectTopicContainerState(t *testing.T) {
	conversationInfoEnvelope := func(conversationInfo any) map[string]any {
		return map[string]any{
			"success": true,
			"result": map[string]any{
				"conversationInfo": conversationInfo,
			},
		}
	}

	for _, test := range []struct {
		name  string
		value any
		want  topicContainerState
	}{
		{name: "bool true", value: conversationInfoEnvelope(map[string]any{"openConversationId": "group-1", "convThreadEnabled": true}), want: topicContainerTopic},
		{name: "bool false", value: conversationInfoEnvelope(map[string]any{"openConversationId": "group-1", "convThreadEnabled": false}), want: topicContainerNonTopic},
		{name: "string true", value: conversationInfoEnvelope(map[string]any{"openConversationId": "group-1", "convThreadEnabled": "true"}), want: topicContainerTopic},
		{name: "string false", value: conversationInfoEnvelope(map[string]any{"openConversationId": "group-1", "convThreadEnabled": "0"}), want: topicContainerNonTopic},
		{name: "invalid string", value: conversationInfoEnvelope(map[string]any{"openConversationId": "group-1", "convThreadEnabled": "unknown"}), want: topicContainerUnknown},
		{name: "invalid type", value: conversationInfoEnvelope(map[string]any{"openConversationId": "group-1", "convThreadEnabled": 1}), want: topicContainerUnknown},
		{name: "missing response object", value: nil, want: topicContainerUnknown},
		{name: "missing success", value: map[string]any{"result": map[string]any{}}, want: topicContainerUnknown},
		{name: "invalid success", value: map[string]any{"success": "true", "result": map[string]any{}}, want: topicContainerUnknown},
		{name: "unsuccessful response", value: map[string]any{"success": false, "result": map[string]any{}}, want: topicContainerUnknown},
		{name: "missing result object", value: map[string]any{"success": true}, want: topicContainerUnknown},
		{name: "invalid result object", value: map[string]any{"success": true, "result": []any{}}, want: topicContainerUnknown},
		{name: "missing conversation info", value: map[string]any{"success": true, "result": map[string]any{}}, want: topicContainerUnknown},
		{name: "invalid conversation info", value: conversationInfoEnvelope([]any{}), want: topicContainerUnknown},
		{name: "legacy flat result", value: map[string]any{"success": true, "result": map[string]any{"openConversationId": "group-1"}}, want: topicContainerUnknown},
		{name: "missing conversation id", value: conversationInfoEnvelope(map[string]any{}), want: topicContainerUnknown},
		{name: "false without conversation id", value: conversationInfoEnvelope(map[string]any{"convThreadEnabled": false}), want: topicContainerUnknown},
		{name: "different conversation id", value: conversationInfoEnvelope(map[string]any{"openConversationId": "other-group", "convThreadEnabled": false}), want: topicContainerUnknown},
		{name: "missing title", value: conversationInfoEnvelope(map[string]any{"openConversationId": "group-1"}), want: topicContainerUnknown},
		{name: "single chat", value: conversationInfoEnvelope(map[string]any{"openConversationId": "group-1", "singleChat": true}), want: topicContainerNonTopic},
		{name: "group without topic flag", value: conversationInfoEnvelope(map[string]any{"openConversationId": "group-1", "singleChat": false}), want: topicContainerUnknown},
		{name: "invalid single chat", value: conversationInfoEnvelope(map[string]any{"openConversationId": "group-1", "singleChat": "unknown"}), want: topicContainerUnknown},
		{name: "single chat with topic flag", value: conversationInfoEnvelope(map[string]any{"openConversationId": "group-1", "singleChat": true, "convThreadEnabled": true}), want: topicContainerTopic},
		{name: "single chat with invalid topic flag", value: conversationInfoEnvelope(map[string]any{"openConversationId": "group-1", "singleChat": true, "convThreadEnabled": nil}), want: topicContainerUnknown},
		{name: "ordinary sparse response", value: conversationInfoEnvelope(map[string]any{"openConversationId": "group-1", "title": "ordinary group", "singleChat": false}), want: topicContainerUnknown},
		{name: "split across objects", value: conversationInfoEnvelope(map[string]any{"openConversationId": "other-group", "metadata": map[string]any{"openConversationId": "group-1", "convThreadEnabled": false}}), want: topicContainerUnknown},
		{name: "topic group", value: conversationInfoEnvelope(map[string]any{"openConversationId": "group-1", "topicGroup": "1"}), want: topicContainerTopic},
		{name: "is topic group false", value: conversationInfoEnvelope(map[string]any{"openConversationId": "group-1", "isTopicGroup": false}), want: topicContainerNonTopic},
		{name: "conflicting indicators", value: conversationInfoEnvelope(map[string]any{"openConversationId": "group-1", "convThreadEnabled": true, "topicGroup": false}), want: topicContainerUnknown},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := detectTopicContainerState(test.value, "group-1"); got != test.want {
				t.Fatalf("state = %v, want %v", got, test.want)
			}
		})
	}
}

func TestCrossPlatformCoverageDetectTopicChannelState(t *testing.T) {
	searchEnvelope := func(groups ...any) map[string]any {
		return map[string]any{
			"success": true,
			"result":  map[string]any{"groups": groups},
		}
	}

	for _, test := range []struct {
		name  string
		value any
		want  topicContainerState
	}{
		{name: "ordinary channel", value: searchEnvelope(map[string]any{"openConversationId": "group-1", "title": "group", "channel": false}), want: topicContainerNonTopic},
		{name: "topic channel", value: searchEnvelope(map[string]any{"openConversationId": "group-1", "title": "group", "channel": true}), want: topicContainerTopic},
		{name: "missing response object", value: nil, want: topicContainerUnknown},
		{name: "unsuccessful response", value: map[string]any{"success": false}, want: topicContainerUnknown},
		{name: "missing result", value: map[string]any{"success": true}, want: topicContainerUnknown},
		{name: "missing groups", value: map[string]any{"success": true, "result": map[string]any{}}, want: topicContainerUnknown},
		{name: "invalid group item", value: searchEnvelope("invalid"), want: topicContainerUnknown},
		{name: "missing channel", value: searchEnvelope(map[string]any{"openConversationId": "group-1", "title": "group"}), want: topicContainerUnknown},
		{name: "invalid channel", value: searchEnvelope(map[string]any{"openConversationId": "group-1", "title": "group", "channel": "false"}), want: topicContainerUnknown},
		{name: "different conversation", value: searchEnvelope(map[string]any{"openConversationId": "group-2", "title": "group", "channel": false}), want: topicContainerUnknown},
		{name: "different title", value: searchEnvelope(map[string]any{"openConversationId": "group-1", "title": "renamed", "channel": false}), want: topicContainerUnknown},
		{name: "conflicting duplicates", value: searchEnvelope(
			map[string]any{"openConversationId": "group-1", "title": "group", "channel": false},
			map[string]any{"openConversationId": "group-1", "title": "group", "channel": true},
		), want: topicContainerUnknown},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := detectTopicChannelState(test.value, "group-1", "group"); got != test.want {
				t.Fatalf("state = %v, want %v", got, test.want)
			}
		})
	}
}

func TestCrossPlatformCoverageChatThreadPaging(t *testing.T) {
	const tool = "chat/list_topic_replies"
	const first = `{"result":{"messages":[{"openMessageId":"r1"}],"hasMore":true,"nextCursor":1787000000123}}`
	const last = `{"result":{"messages":[{"openMessageId":"r1"},{"openMessageId":"r2"}],"hasMore":false}}`
	flags := []string{"--conversation-id", "cid", "--topic-id", "topic", "--page-all", "--page-delay", "0"}
	args := append([]string{"thread", "list-replies"}, flags...)
	for _, path := range [][]string{args, append([]string{"message", "list-topic-replies"}, flags...)} {
		caller := &chatThreadCaller{responseQueues: map[string][]string{tool: {first, last}}}
		out, err := executeAtomicThreadCommandOutput(t, caller, path...)
		if err != nil || len(caller.calls) != 2 || caller.calls[1].args["startTime"] == nil || !bytes.Contains(out, []byte("r2")) || bytes.Count(out, []byte("r1")) != 1 || !bytes.Contains(out, []byte("warnings")) {
			t.Fatalf("thread merge: %v %s %#v", err, out, caller.calls)
		}
	}
	for code, cause := range map[int]error{1: apperrors.NewAPI("api"), 2: apperrors.NewAuth("expired"), 4: &apperrors.PATError{RawJSON: `{"code":"denied"}`}} {
		caller := &chatThreadCaller{responses: map[string]string{tool: first}, secondPageErr: cause}
		out, err := executeAtomicThreadCommandOutput(t, caller, args...)
		var partial *PagedReadFailure
		if len(out) != 0 || apperrors.ExitCode(err) != code || !errors.As(err, &partial) || partial.PartialResult["count"] != 1 || partial.PartialResult["nextPage"] == nil {
			t.Fatalf("page 2: code=%d err=%v partial=%#v stdout=%s", code, err, partial, out)
		}
	}
	for _, args := range [][]string{
		{"thread", "list", "--conversation-id", "cid", "--page-limit", "2"},
		{"message", "list-topic-replies", "--conversation-id", "cid", "--topic-id", "topic", "--page-limit", "2"},
		{"group", "list-all", "--page-all", "--page-limit", "0"},
	} {
		caller := &chatThreadCaller{}
		if err := executeAtomicThreadCommand(t, caller, args...); apperrors.ExitCode(err) != apperrors.ExitCodeValidation || len(caller.calls) != 0 {
			t.Fatalf("invalid flags: %q %v", args, err)
		}
	}
	caller := &chatThreadCaller{responseQueues: map[string][]string{"im/list_my_groups_pagination": {
		`{"result":{"groups":[{"openConversationId":"g1"}],"hasMore":true,"nextCursor":"n"}}`,
		`{"result":{"groups":[{"openConversationId":"g2"}],"hasMore":false}}`,
	}}}
	out, err := executeAtomicThreadCommandOutput(t, caller, "group", "list-all", "--page-all", "--page-delay", "0")
	if err != nil || len(caller.calls) != 2 || caller.calls[1].args["cursor"] != "n" || !bytes.Contains(out, []byte("g2")) {
		t.Fatalf("groups: %v %s %#v", err, out, caller.calls)
	}
}

func TestCrossPlatformCoverageChatPagingGroupShapes(t *testing.T) {
	for _, bad := range []string{"invalid", `{"result":{"groups":[]}}`, `{"result":{"hasMore":false}}`} {
		if _, _, _, _, err := parseChatGroupsPage(bad); apperrors.ExitCode(err) != 1 {
			t.Fatalf("bad response %q: %v", bad, err)
		}
	}
	caller := &chatThreadCaller{responseQueues: map[string][]string{"im/search_groups": {
		`{"result":[{"openConversationId":"first"}],"hasMore":true,"nextCursor":"b"}`,
		`{"result":{"chats":[{"openConversationId":"last"}],"hasMore":false}}`,
	}}}
	out, err := executeAtomicThreadCommandOutput(t, caller, "search", "--query", "项目", "--page-all", "--page-delay", "0")
	if err != nil || len(caller.calls) != 2 || caller.calls[1].args["cursor"] != "b" || !bytes.Contains(out, []byte("first")) || !bytes.Contains(out, []byte("last")) {
		t.Fatalf("search: %v %s %#v", err, out, caller.calls)
	}
}

func TestCrossPlatformCoverageTopicQuoteRetry(t *testing.T) {
	const list = "im/list_messages_by_ids"
	const info = "chat/get_conversation_info"
	const search = "im/search_groups"
	const limit = `{"errorCode":430104,"errorMsg":"操作频繁","traceId":"trace"}`
	const delayed = `{"error":{"code":"430104","message":"操作频繁","retry_after_seconds":3,"trace_id":"trace","retryable":true}}`
	const denied = `{"errorCode":"403","errorMsg":"无权限","retryable":false,"traceId":"trace"}`
	for _, tc := range []struct {
		name, step, body string
		recover, topic   bool
		reads, sends     int
		waits            []time.Duration
	}{
		{"recover", list, limit, true, false, 3, 1, []time.Duration{time.Second}},
		{"exhaust", list, limit, false, false, 3, 0, []time.Duration{time.Second, 2 * time.Second}},
		{"permission", list, denied, false, false, 1, 0, nil},
		{"conversation", info, delayed, false, false, 4, 0, []time.Duration{3 * time.Second, 3 * time.Second}},
		{"search", search, delayed, false, false, 5, 0, []time.Duration{3 * time.Second, 3 * time.Second}},
		{"still blocked", list, limit, true, true, 3, 0, []time.Duration{time.Second}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var waits []time.Duration
			testseam.Swap(t, &waitTopicQuoteRetry, func(_ context.Context, d time.Duration) error { waits = append(waits, d); return nil })
			caller := &chatThreadCaller{responses: map[string]string{
				list: `{"result":{"messages":[{"openMessageId":"m","openConversationId":"cid"}]}}`,
				info: fmt.Sprintf(`{"success":true,"result":{"conversationInfo":{"openConversationId":"cid","convThreadEnabled":%t}}}`, tc.topic),
			}}
			if tc.step == search {
				caller.responses[info] = `{"success":true,"result":{"conversationInfo":{"openConversationId":"cid","title":"topic group","singleChat":false}}}`
			}
			if tc.recover {
				caller.responseQueues = map[string][]string{tc.step: {tc.body}}
			} else {
				caller.responses[tc.step] = tc.body
			}
			err := executeAtomicThreadCommand(t, caller, "message", "reply", "--conversation-id", "cid", "--ref-msg-id", "m", "--ref-sender", "DAAAAAAAAAAAiE", "--text", "回复")
			sends := 0
			for _, call := range caller.calls {
				if call.tool == "send_personal_message" {
					sends++
				}
			}
			if sends != tc.sends || len(caller.calls) != tc.reads+tc.sends || !reflect.DeepEqual(waits, tc.waits) {
				t.Fatalf("calls=%v waits=%v err=%v", caller.calls, waits, err)
			}
			if tc.sends == 1 {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			if err == nil {
				t.Fatal("expected preflight failure")
			}
			var buf bytes.Buffer
			if e := apperrors.PrintJSON(&buf, err); e != nil {
				t.Fatal(e)
			}
			var result struct{ Error map[string]any }
			if e := json.Unmarshal(buf.Bytes(), &result); e != nil {
				t.Fatal(e)
			}
			payload := result.Error
			if tc.topic {
				if payload["reason"] != "topic_quote_reply_disabled" {
					t.Fatal(buf.String())
				}
				return
			}
			code, msg := "430104", "操作频繁"
			if tc.body == denied {
				code, msg = "403", "无权限"
			}
			message := fmt.Sprint(payload["message"])
			if payload["operation"] != tc.step || payload["code"] != float64(1) ||
				payload["server_error_code"] != code || payload["trace_id"] != "trace" || payload["retryable"] != (tc.body != denied) ||
				!strings.Contains(message, msg) || !strings.Contains(message, "尚未发送") || !strings.Contains(message, tc.step) ||
				(tc.body != denied && !strings.Contains(message, "重试")) || (tc.body == delayed && payload["retry_after_seconds"] != float64(3)) {
				t.Fatal(buf.String())
			}
		})
	}
}

func TestCrossPlatformCoverageTopicQuoteBoundaries(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if !errors.Is(waitTopicQuoteRetry(ctx, time.Hour), context.Canceled) || waitTopicQuoteRetry(context.Background(), 0) != nil {
		t.Fatal("timer")
	}
	for _, err := range []error{context.Canceled, context.DeadlineExceeded, &PATError{RawJSON: "pat"}} {
		if !errors.Is(topicQuoteReadFailure("lookup", err), err) {
			t.Fatal(err)
		}
	}
	no := false
	for _, err := range []error{apperrors.NewAuth("auth"), apperrors.NewAPI("timeout", apperrors.WithRetryable(true)), apperrors.NewAPI("limited", apperrors.WithServerDiag(apperrors.ServerDiagnostics{ServerErrorCode: "430104", ServerRetryable: &no}))} {
		got := topicQuoteReadFailure("lookup", err).(*apperrors.Error)
		if topicQuoteLimited(got) || got.Category != err.(*apperrors.Error).Category {
			t.Fatal(got)
		}
	}
	testseam.Protect(t, &deps)
	caller := &chatThreadCaller{errors: map[string]error{"im/list_messages_by_ids": apperrors.NewAPI("HTTP 429", apperrors.WithReason("http_429"), apperrors.WithRetryable(true), apperrors.WithRetryAfterSeconds(999))}}
	InitDeps(caller)
	testseam.Swap(t, &waitTopicQuoteRetry, func(_ context.Context, d time.Duration) error {
		if d != 10*time.Second {
			t.Fatal(d)
		}
		return context.Canceled
	})
	for _, c := range []context.Context{ctx, context.Background()} {
		if _, err := readTopicQuoteGuard(c, "im", "list_messages_by_ids", nil); !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	}
	if len(caller.calls) != 1 {
		t.Fatal(caller.calls)
	}
}
