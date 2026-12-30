// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package app

import (
	"context"
	"encoding/json"
	stderrors "errors"
	"io"
	"os"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/cli"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/executor"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/helpers"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/pipeline"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/pkg/cmdutil"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/pkg/edition"
)

type paramAliasToolCall struct {
	server string
	tool   string
	args   map[string]any
}

type paramAliasCaptureCaller struct {
	calls []paramAliasToolCall
}

func (c *paramAliasCaptureCaller) CallTool(_ context.Context, server, tool string, args map[string]any) (*edition.ToolResult, error) {
	copyArgs := make(map[string]any, len(args))
	for key, value := range args {
		copyArgs[key] = value
	}
	c.calls = append(c.calls, paramAliasToolCall{server: server, tool: tool, args: copyArgs})
	text := c.paramAliasResponseForTool(tool)
	return &edition.ToolResult{Content: []edition.ContentBlock{{Type: "text", Text: text}}}, nil
}

// paramAliasResponseForTool supplies deterministic, business-shape-valid
// responses for the complete-command equivalence matrix. Most commands only
// print the transport result and need an empty object; smart shortcuts that
// inspect a read response receive the smallest shape that lets their full RunE
// complete without falling back to a validation error.
func (c *paramAliasCaptureCaller) paramAliasResponseForTool(tool string) string {
	switch tool {
	case "query_user_approve":
		return `{"success":true,"result":[]}`
	case "update_base":
		return `{"status":"success","data":{"baseId":"base-1","baseName":"Fixture Base"}}`
	case "list_calendar_events":
		return `{"success":true,"result":{"events":[],"hasMore":false,"nextCursor":""}}`
	case "get_calendar_detail":
		return c.paramAliasCalendarDetailResponse()
	case "get_calendar_participants":
		return `{"success":true,"result":{"participants":[{"userId":"fixture-user","displayName":"Fixture User"},{"userId":"user-2","displayName":"User Two"}]}}`
	case "search_calendar":
		return `{"success":true,"result":{"calendars":[]}}`
	case "search_rooms":
		return `{"success":true,"result":{"rooms":[]}}`
	case "query_available_meeting_room":
		return `{"success":true,"result":{"rooms":[],"hasMore":false}}`
	case "list_meeting_room_groups":
		return `{"success":true,"result":{"groups":[]}}`
	case "query_busy_status":
		userIDs, _ := c.lastParamAliasCall().args["userIds"].([]string)
		result := make([]map[string]any, 0, len(userIDs))
		for _, userID := range userIDs {
			result = append(result, map[string]any{"userId": userID, "scheduleItems": []any{}})
		}
		encoded, _ := json.Marshal(map[string]any{"success": true, "result": result})
		return string(encoded)
	case "list_suggested_event_times":
		return `{"success":true,"result":{"recommendEventTimes":[]}}`
	case "list_by_keyword_and_time_range":
		return `{"success":true,"result":{"itemList":[{"taskUuid":"u1","startTime":1}],"hasNext":false}}`
	case "get_minutes_basic_info":
		return `{"success":true,"result":{"taskUuid":"u1","title":"Fixture Minutes"}}`
	case "get_minutes_transcription":
		return `{"success":true,"result":{"paragraphList":[],"hasNext":false}}`
	case "create_personal_todo":
		return `{"success":true,"result":{"taskId":"task-1"}}`
	case "get_todo_detail":
		return `{"success":true,"result":{"todoDetailModel":{"taskId":"task-1","subject":"Fixture Todo","isDone":false}}}`
	case "get_user_todos_in_current_org":
		return `{"success":true,"result":{"todoCards":[],"hasMore":false}}`
	case "add_todo_reminder":
		return `{"success":true}`
	case "copy_document":
		return `{"success":true,"nodeId":"copy-1"}`
	case "move_document", "add_member", "update_member", "remove_member":
		return `{"success":true}`
	case "get_document_info":
		if len(c.calls) > 1 {
			switch c.calls[len(c.calls)-2].tool {
			case "copy_document":
				return `{"success":true,"nodeId":"copy-1","workspaceId":"workspace-1","folderId":"folder-1"}`
			case "move_document":
				return `{"success":true,"nodeId":"node-1","workspaceId":"drive-1","folderId":"folder-1"}`
			}
		}
		return `{"success":true,"nodeId":"node-1","workspaceId":"source-1","folderId":"source-folder"}`
	case "list_wikiSpaces":
		return `{"success":true,"wikiSpaces":[{"workspaceId":"drive-1","name":"我的文档"}],"hasMore":false}`
	case "create_calendar_event":
		return `{"success":true,"result":{"eventId":"event-1"}}`
	case "update_calendar_event", "delete_calendar_event", "add_calendar_participant", "remove_calendar_participant":
		return `{"success":true}`
	case "respond":
		status := "accepted"
		if call := c.lastParamAliasCall(); call != nil {
			if value, ok := call.args["responseStatus"].(string); ok && value != "" {
				status = value
			}
		}
		encoded, _ := json.Marshal(map[string]any{"success": true, "result": map[string]any{"responseStatus": status}})
		return string(encoded)
	case "get_current_user_profile":
		return `{"success":true,"result":{"userId":"user-1","name":"Fixture Current User"}}`
	case "query_records":
		return `{"success":true,"status":"success","error":{},"data":{}}`
	case "search_mail_users":
		return `{"users":[{"name":"Fixture User","email":"fixture@example.com","id":"fixture-user"}]}`
	case "search_dept_by_keyword":
		return `{"deptList":[{"deptId":1,"name":"Fixture Dept"}]}`
	case "search_groups":
		return `{"result":{"items":[{"openConversationId":"fixture-conversation","title":"Fixture Group"}]}}`
	case "list_conversation_message_v2", "list_individual_chat_message":
		return `{"result":{"messages":[],"hasMore":false}}`
	case "search_messages":
		return `{"result":{"messages":[],"hasMore":false}}`
	case "search_messages_by_time_range":
		return `{"result":{"conversationMessagesList":[],"hasMore":false}}`
	case "list_message_favorites":
		return `{"result":{"items":[],"hasMore":false}}`
	case "get_group_members", "list_group_bots":
		return `{"result":{"list":[],"hasMore":false}}`
	case "list_conversations_by_category":
		return `{"result":{"conversations":[{"openConversationId":"fixture-conversation"}],"hasMore":false}}`
	case "list_messages_by_ids":
		return `{"result":{"messages":[{"openMessageId":"message-1","openConversationId":"fixture-conversation","senderOpenDingTalkId":"` + appFixtureCurrentDOpenID + `","content":"fixture message","resources":[{"resourceId":"resource-1","resourceIdType":"mediaId","resourceType":"image"}]}]}}`
	case "get_conversation_info":
		return `{"result":{"openConversationId":"fixture-conversation","convThreadEnabled":false}}`
	case "list_user_mailboxes":
		return `{"success":true,"emailAccounts":["test@example.invalid"]}`
	case "search_emails":
		return `{"success":true,"messages":[],"hasMore":false,"nextCursor":""}`
	case "get_user_info_by_user_ids":
		return `{"success":true,"result":[{"orgEmployeeModel":{"orgUserId":"fixture-user"}}]}`
	case "search_contact_by_key_word":
		return `{"success":true,"result":[{"name":"Fixture User","userId":"fixture-user","openDingTalkId":"D-fixture-user"}]}`
	case "list_doc_versions":
		return `{"result":{"items":[{"version":3}]}}`
	case "revert_doc_version":
		return `{"revertedToVersion":3}`
	case "search_doc_templates":
		return `{"result":[{"templateId":"fixture-template-id"}]}`
	case "list_workflows":
		return `{"workflows":[]}`
	case "create_document":
		return `{"nodeId":"fixture-node"}`
	case "list_files":
		return `{"success":true,"result":{"files":[],"hasMore":false}}`
	case "list_recycle_items":
		return `{"success":true,"result":{"recycleItems":[{"recycleItemId":"recycle-1","originalName":"Fixture Node"}],"hasMore":false}}`
	case "get_star_list":
		return `{"success":true,"result":{"starList":[],"hasMore":false}}`
	case "list_file_versions":
		return `{"success":true,"result":{"versions":[{"version":3,"name":"Fixture Version"}],"hasMore":false}}`
	case "get_file_info":
		name := "Fixture Node"
		for index := len(c.calls) - 2; index >= 0; index-- {
			call := c.calls[index]
			switch call.tool {
			case "create_folder":
				if value, ok := call.args["name"].(string); ok {
					name = value
				}
				index = -1
			case "rename_document":
				if value, ok := call.args["newName"].(string); ok {
					name = value
				}
				index = -1
			}
		}
		encoded, _ := json.Marshal(map[string]any{"success": true, "result": map[string]any{"fileId": "node-1", "name": name}})
		return string(encoded)
	case "get_cover":
		return `{"success":true,"result":{"nodeId":"node-1"}}`
	case "get_node_stats":
		return `{"success":true,"result":{"nodeId":"node-1","views":1}}`
	case "get_file_publish_status":
		return `{"success":true,"result":{"fileId":"node-1","published":false}}`
	case "create_folder", "create_shortcut":
		return `{"success":true,"fileId":"node-1"}`
	case "delete_document", "mark_star", "unmark_star", "restore_recycle_item", "rename_document", "revert_file_version":
		return `{"success":true,"fileId":"node-1"}`
	case "set_file_publish":
		return `{"success":true}`
	case "download_file", "download_file_version":
		return `{"success":true,"result":{"downloadUrl":"http://invalid.test/fixture.bin","fileName":"fixture.bin"}}`
	case "get_document_content":
		for index := len(c.calls) - 2; index >= 0; index-- {
			call := c.calls[index]
			for _, key := range []string{"jsonml", "markdown"} {
				if content, ok := call.args[key].(string); ok {
					encoded, _ := json.Marshal(map[string]any{"revision": 1, key: content})
					return string(encoded)
				}
			}
		}
		return `{"revision":1}`
	default:
		return `{}`
	}
}

func (c *paramAliasCaptureCaller) lastParamAliasCall() *paramAliasToolCall {
	if len(c.calls) == 0 {
		return nil
	}
	return &c.calls[len(c.calls)-1]
}

func (c *paramAliasCaptureCaller) paramAliasCalendarDetailResponse() string {
	event := map[string]any{
		"eventId":       "event-1",
		"summary":       "Fixture Meeting",
		"description":   "fixture description",
		"startDateTime": "2026-03-10T09:00:00+08:00",
		"endDateTime":   "2026-03-10T10:00:00+08:00",
	}
	for _, call := range c.calls {
		switch call.tool {
		case "create_calendar_event", "update_calendar_event":
			for _, key := range []string{"eventId", "summary", "description", "startDateTime", "endDateTime", "timeZone", "location", "freeBusy"} {
				if value, ok := call.args[key]; ok {
					event[key] = value
				}
			}
		case "respond":
			if value, ok := call.args["responseStatus"]; ok {
				event["responseStatus"] = value
			}
		case "delete_calendar_event":
			event["status"] = "cancelled"
		}
	}
	encoded, _ := json.Marshal(map[string]any{"success": true, "result": event})
	return string(encoded)
}

func (*paramAliasCaptureCaller) Format() string { return "json" }
func (*paramAliasCaptureCaller) DryRun() bool   { return false }
func (*paramAliasCaptureCaller) Fields() string { return "" }
func (*paramAliasCaptureCaller) JQ() string     { return "" }

// paramAliasCaptureRunner covers helpers (currently dev app) that dispatch
// through executor.Runner instead of edition.ToolCaller. Keeping both capture
// boundaries in one call list lets the matrix compare the final request shape
// without knowing which transport adapter a command uses.
type paramAliasCaptureRunner struct {
	caller *paramAliasCaptureCaller
}

func (r *paramAliasCaptureRunner) Run(_ context.Context, invocation executor.Invocation) (executor.Result, error) {
	copyArgs := make(map[string]any, len(invocation.Params))
	for key, value := range invocation.Params {
		copyArgs[key] = value
	}
	r.caller.calls = append(r.caller.calls, paramAliasToolCall{
		server: invocation.CanonicalProduct,
		tool:   invocation.Tool,
		args:   copyArgs,
	})
	invocation.Implemented = true
	return executor.Result{Invocation: invocation, Response: map[string]any{}}, nil
}

type paramAliasDryRunRejectRunner struct {
	attempts []executor.Invocation
}

func (r *paramAliasDryRunRejectRunner) Run(_ context.Context, invocation executor.Invocation) (executor.Result, error) {
	r.attempts = append(r.attempts, invocation)
	return executor.Result{}, stderrors.New("dry-run reached the injected command runner")
}

type paramAliasDryRunPreview struct {
	DryRun    bool           `json:"dry_run"`
	Executed  bool           `json:"executed"`
	Tool      string         `json:"tool"`
	Arguments map[string]any `json:"arguments"`
}

// executeParamAliasDryRunE2E uses the existing root --dry-run barrier as a
// parameter-normalization probe. These commands do not publish command-owned
// dry-run capabilities in Schema; the test deliberately makes no such claim.
// A reject runner proves the preview stops before endpoint resolution,
// authentication, or transport execution.
func executeParamAliasDryRunE2E(t *testing.T, args ...string) (*pipeline.Context, paramAliasDryRunPreview, []executor.Invocation, error) {
	t.Helper()

	originalArgs := os.Args
	os.Args = append([]string{"dws"}, args...)
	defer func() { os.Args = originalArgs }()

	captureFile, err := os.CreateTemp(t.TempDir(), "param-alias-dry-run-*.json")
	if err != nil {
		t.Fatalf("create dry-run output capture: %v", err)
	}
	defer captureFile.Close()
	originalStdout := os.Stdout
	originalCaller := helpers.GetCaller()
	os.Stdout = captureFile
	defer func() {
		os.Stdout = originalStdout
		helpers.InitDeps(originalCaller)
	}()
	rejectRunner := &paramAliasDryRunRejectRunner{}
	originalRunnerFactory := rootNewCommandRunnerWithFlags
	rootNewCommandRunnerWithFlags = func(*GlobalFlags) executor.Runner {
		return rejectRunner
	}
	root := NewRootCommand()
	rootNewCommandRunnerWithFlags = originalRunnerFactory
	// Unified-result leaves emit through Cobra's output writer, while legacy
	// dry-run leaves still write through the process stdout formatter. Point
	// both surfaces at the same capture file so this protocol-agnostic alias
	// probe keeps observing the one preview produced by either rollout state.
	root.SetOut(captureFile)
	root.SetErr(io.Discard)
	root.SetArgs(args)

	ctx, executeErr := pipeline.RunPreParseArgs(root, newPipelineEngine(), args)
	if executeErr == nil {
		executeErr = root.Execute()
	}

	if err := captureFile.Sync(); err != nil {
		t.Fatalf("sync dry-run output capture: %v", err)
	}
	if _, err := captureFile.Seek(0, io.SeekStart); err != nil {
		t.Fatalf("rewind dry-run output capture: %v", err)
	}
	output, err := io.ReadAll(captureFile)
	if err != nil {
		t.Fatalf("read dry-run output capture: %v", err)
	}
	var preview paramAliasDryRunPreview
	if executeErr == nil {
		previewJSON := output
		var envelope struct {
			OK   *bool           `json:"ok"`
			Data json.RawMessage `json:"data"`
		}
		if err := json.Unmarshal(output, &envelope); err == nil && envelope.OK != nil && len(envelope.Data) > 0 {
			previewJSON = envelope.Data
		}
		if err := json.Unmarshal(previewJSON, &preview); err != nil {
			t.Fatalf("decode dry-run preview: %v\noutput=%s", err, output)
		}
	}
	return ctx, preview, append([]executor.Invocation(nil), rejectRunner.attempts...), executeErr
}

func TestCrossPlatformCoverageFlagListDryRunStopsBeforeReadDispatch(t *testing.T) {
	_, preview, attempts, err := executeParamAliasDryRunE2E(t,
		"chat", "+flag-list", "--page-size", "20", "--cursor", "0", "--dry-run",
	)
	if err != nil {
		t.Fatalf("flag-list dry-run error = %v", err)
	}
	if len(attempts) != 0 {
		t.Fatalf("flag-list dry-run crossed dispatch boundary: %#v", attempts)
	}
	if !preview.DryRun || preview.Executed || preview.Tool != "list_message_favorites" {
		t.Fatalf("flag-list dry-run preview = %#v", preview)
	}
	if preview.Arguments["cursor"] != float64(0) || preview.Arguments["size"] != "20" {
		t.Fatalf("flag-list dry-run arguments = %#v", preview.Arguments)
	}
}

func executeParamAliasE2E(t *testing.T, caller *paramAliasCaptureCaller, args ...string) (*pipeline.Context, error) {
	t.Helper()
	originalArgs := os.Args
	os.Args = append([]string{"dws"}, args...)
	defer func() { os.Args = originalArgs }()

	originalRunnerFactory := rootNewCommandRunnerWithFlags
	rootNewCommandRunnerWithFlags = func(*GlobalFlags) executor.Runner {
		return &paramAliasCaptureRunner{caller: caller}
	}
	root := NewRootCommand()
	rootNewCommandRunnerWithFlags = originalRunnerFactory
	root.SetOut(io.Discard)
	root.SetErr(io.Discard)
	root.SetArgs(args)
	originalCaller := helpers.GetCaller()
	helpers.InitDeps(caller)
	defer helpers.InitDeps(originalCaller)

	ctx, err := pipeline.RunPreParseArgs(root, newPipelineEngine(), args)
	if err != nil {
		return ctx, err
	}
	return ctx, root.Execute()
}

func TestCrossPlatformCoverageBooleanStickyCannotBypassDestructiveConfirmation(t *testing.T) {
	tests := []struct {
		name           string
		confirmation   []string
		wantError      string
		wantCalls      int
		wantOriginal   string
		wantCorrection string
	}{
		{name: "bare yes confirms", confirmation: []string{"--yes"}, wantCalls: 1},
		{name: "glued false stays unconfirmed", confirmation: []string{"--yesfalse"}, wantError: "请添加 --yes 确认执行", wantOriginal: "--yesfalse", wantCorrection: "--yes=false"},
		{name: "glued true confirms", confirmation: []string{"--yestrue"}, wantCalls: 1, wantOriginal: "--yestrue", wantCorrection: "--yes=true"},
		{name: "detached false stays unconfirmed", confirmation: []string{"--yes", "false"}, wantError: "请添加 --yes 确认执行", wantOriginal: "--yes false", wantCorrection: "--yes=false"},
		{name: "detached no stays unconfirmed", confirmation: []string{"--yes", "no"}, wantError: "请添加 --yes 确认执行", wantOriginal: "--yes no", wantCorrection: "--yes=false"},
		{name: "detached zero stays unconfirmed", confirmation: []string{"--yes", "0"}, wantError: "请添加 --yes 确认执行", wantOriginal: "--yes 0", wantCorrection: "--yes=false"},
		{name: "detached true confirms", confirmation: []string{"--yes", "true"}, wantCalls: 1, wantOriginal: "--yes true", wantCorrection: "--yes=true"},
		{name: "detached yes confirms", confirmation: []string{"--yes", "yes"}, wantCalls: 1, wantOriginal: "--yes yes", wantCorrection: "--yes=true"},
		{name: "detached one confirms", confirmation: []string{"--yes", "1"}, wantCalls: 1, wantOriginal: "--yes 1", wantCorrection: "--yes=true"},
		{name: "explicit false remains unconfirmed", confirmation: []string{"--yes=false"}, wantError: "请添加 --yes 确认执行"},
		{name: "explicit true confirms", confirmation: []string{"--yes=true"}, wantCalls: 1},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			caller := &paramAliasCaptureCaller{}
			args := []string{
				"mail", "thread", "trash",
				"--email", "user@example.com",
				"--id", "conversation-1",
			}
			args = append(args, test.confirmation...)
			ctx, err := executeParamAliasE2E(t, caller, args...)
			if test.wantError == "" {
				if err != nil {
					t.Fatalf("confirmed command error = %v", err)
				}
			} else if err == nil || !strings.Contains(err.Error(), test.wantError) {
				t.Fatalf("command error = %v, want substring %q", err, test.wantError)
			}
			if test.wantCorrection == "" {
				if ctx != nil && len(ctx.Corrections) != 0 {
					t.Fatalf("confirmation spelling received corrections: %#v", ctx.Corrections)
				}
			} else if ctx == nil || len(ctx.Corrections) != 1 || ctx.Corrections[0].Original != test.wantOriginal || ctx.Corrections[0].Corrected != test.wantCorrection {
				t.Fatalf("confirmation corrections = %#v, want %q -> %q", ctx, test.wantOriginal, test.wantCorrection)
			}
			if len(caller.calls) != test.wantCalls {
				t.Fatalf("destructive calls = %#v, want %d", caller.calls, test.wantCalls)
			}
		})
	}
}

func TestCrossPlatformCoverageChatRecentConversationsStartTimeAlias(t *testing.T) {
	t.Setenv("DWS_CONFIG_DIR", t.TempDir())
	t.Setenv("DWS_TIMEZONE", "Asia/Shanghai")
	t.Cleanup(CloseFileLogger)
	for _, end := range []string{"2026-11-27", "2026/11/27", "20261127"} {
		t.Run(end, func(t *testing.T) {
			request := func(flag string) paramAliasToolCall {
				t.Helper()
				caller := &paramAliasCaptureCaller{}
				_, err := executeParamAliasE2E(t, caller, "chat", "+recent-conversations", flag, "2026-11-26", "--end", end)
				if err != nil || len(caller.calls) != 1 {
					t.Fatalf("%s: calls=%v err=%v", flag, caller.calls, err)
				}
				return caller.calls[0]
			}
			canonical, alias, since := request("--start"), request("--start-time"), request("--since")
			if canonical.server != "chat" || canonical.tool != "search_messages_by_time_range" ||
				canonical.args["startTime"] != "2026-11-26 00:00:00" || canonical.args["endTime"] != "2026-11-28 00:00:00" ||
				!reflect.DeepEqual(canonical, alias) || !reflect.DeepEqual(canonical, since) {
				t.Fatalf("--start=%+v --start-time=%+v --since=%+v", canonical, alias, since)
			}
		})
	}
	for _, tc := range []struct {
		name string
		args []string
	}{
		{"empty", []string{"--start-time", ""}},
		{"with days", []string{"--start-time", "2026-11-27", "--days", "2"}},
		{"empty since", []string{"--since", ""}},
		{"since with days", []string{"--since", "2026-11-27", "--days", "2"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			caller := &paramAliasCaptureCaller{}
			args := append([]string{"chat", "+recent-conversations"}, tc.args...)
			_, err := executeParamAliasE2E(t, caller, args...)
			var appErr *apperrors.Error
			if !stderrors.As(err, &appErr) || appErr.Category != apperrors.CategoryValidation || apperrors.ExitCode(err) != 3 || len(caller.calls) != 0 {
				t.Fatalf("want validation exit 3 without MCP calls, got err=%v calls=%v", err, caller.calls)
			}
		})
	}
}

func TestCrossPlatformCoverageChatRecentConversationsLegacyStartTime(t *testing.T) {
	t.Setenv("DWS_CONFIG_DIR", t.TempDir())
	t.Setenv("DWS_TIMEZONE", "Asia/Shanghai")
	t.Cleanup(CloseFileLogger)
	request := func(t *testing.T, path, flag string) paramAliasToolCall {
		t.Helper()
		caller := &paramAliasCaptureCaller{}
		// Pin the end so the result is independent of the host clock.
		args := append(strings.Fields(path), flag, "2026-11-27", "--end", "2026-11-27")
		_, err := executeParamAliasE2E(t, caller, args...)
		if err != nil || len(caller.calls) != 1 {
			t.Fatalf("%s %s: calls=%v err=%v", path, flag, caller.calls, err)
		}
		return caller.calls[0]
	}
	want := request(t, "chat +recent-conversations", "--start")
	if want.server != "chat" || want.tool != "search_messages_by_time_range" ||
		want.args["startTime"] != "2026-11-27 00:00:00" || want.args["endTime"] != "2026-11-28 00:00:00" {
		t.Fatalf("unexpected recent conversation request: %+v", want)
	}
	for _, path := range []string{"chat +recent-conversations", "chat +active-conversations", "im +active-conversations"} {
		t.Run(path, func(t *testing.T) {
			for _, flag := range []string{"--start-time", "--since"} {
				if got := request(t, path, flag); !reflect.DeepEqual(got, want) {
					t.Fatalf("%s: got %+v, want %+v", flag, got, want)
				}
			}
		})
	}
}

func TestCrossPlatformCoverageParamAliasReadCommandFinalPayload(t *testing.T) {
	caller := &paramAliasCaptureCaller{}
	start := "2026-03-10T14:00:00+08:00"
	end := "2026-03-10T18:00:00+08:00"
	ctx, err := executeParamAliasE2E(t, caller,
		"calendar", "event", "list",
		"--date", start,
		"--end-time", end,
		"--calendar", "primary",
		"--max-results", "7",
		"--next-cursor", "cursor-1",
	)
	if err != nil {
		t.Fatalf("calendar alias E2E error = %v", err)
	}
	if len(ctx.Corrections) != 1 || ctx.Corrections[0].Original != "--date" || ctx.Corrections[0].Corrected != "--start" {
		t.Fatalf("calendar corrections = %#v, want only --date to be normalized centrally", ctx.Corrections)
	}
	if len(caller.calls) != 1 || caller.calls[0].tool != "list_calendar_events" {
		t.Fatalf("calendar calls = %#v", caller.calls)
	}
	startMS, _ := cmdutil.ParseISOTimeToMillis("start", start)
	endMS, _ := cmdutil.ParseISOTimeToMillis("end", end)
	want := map[string]any{
		"startTime":  startMS,
		"endTime":    endMS,
		"calendarId": "primary",
		"limit":      7,
		"cursor":     "cursor-1",
	}
	if !reflect.DeepEqual(caller.calls[0].args, want) {
		t.Fatalf("calendar payload = %#v, want %#v", caller.calls[0].args, want)
	}
}

func TestCrossPlatformCoverageParamAliasWriteCommandFinalPayload(t *testing.T) {
	caller := &paramAliasCaptureCaller{}
	ctx, err := executeParamAliasE2E(t, caller,
		"chat", "message", "send",
		"--to-user", appFixtureCurrentDOpenID,
		"--text", "hello alias",
		"--idempotency-key", "alias-e2e",
	)
	if err != nil {
		t.Fatalf("chat write alias E2E error = %v", err)
	}
	if len(ctx.Corrections) != 1 || ctx.Corrections[0].Original != "--to-user" || ctx.Corrections[0].Corrected != "--user" {
		t.Fatalf("chat corrections = %#v", ctx.Corrections)
	}
	if len(caller.calls) != 1 || caller.calls[0].tool != "send_personal_message" {
		t.Fatalf("chat calls = %#v", caller.calls)
	}
	payload := caller.calls[0].args
	if payload["receiverOpenDingTalkId"] != appFixtureCurrentDOpenID || payload["uuid"] != "alias-e2e" || payload["msgType"] != "markdown" {
		t.Fatalf("chat payload identity fields = %#v", payload)
	}
	content, _ := payload["content"].(string)
	if !strings.Contains(content, "hello alias") {
		t.Fatalf("chat payload content = %q", content)
	}
	for _, forbidden := range []string{"user", "to-user", "userId"} {
		if _, exists := payload[forbidden]; exists {
			t.Fatalf("chat payload leaked pre-normalization field %q: %#v", forbidden, payload)
		}
	}
}

func TestCrossPlatformCoverageChatMessageSendLegacyUUIDAliasFinalPayload(t *testing.T) {
	caller := &paramAliasCaptureCaller{}
	_, err := executeParamAliasE2E(t, caller,
		"chat", "message", "send",
		"--group", "fixture-conversation",
		"--text", "hello legacy uuid",
		"--uuid", "legacy-alias-e2e",
	)
	if err != nil {
		t.Fatalf("chat message send legacy uuid error = %v", err)
	}
	if len(caller.calls) != 1 || caller.calls[0].tool != "send_personal_message" {
		t.Fatalf("chat calls = %#v", caller.calls)
	}
	payload := caller.calls[0].args
	if payload["uuid"] != "legacy-alias-e2e" || payload["openConversationId"] != "fixture-conversation" {
		t.Fatalf("chat legacy uuid payload = %#v", payload)
	}
	if _, exists := payload["idempotency-key"]; exists {
		t.Fatalf("chat payload leaked CLI-only idempotency-key: %#v", payload)
	}
}

func TestCrossPlatformCoverageChatReactionConversationAliasesReachCanonicalPayload(t *testing.T) {
	tests := []struct {
		name     string
		command  []string
		tool     string
		required []string
	}{
		{
			name:     "add emoji",
			command:  []string{"chat", "message", "add-emoji"},
			tool:     "add_emoji_reaction",
			required: []string{"--msg-id", "message-1", "--emoji", "like"},
		},
		{
			name:     "remove emoji",
			command:  []string{"chat", "message", "remove-emoji"},
			tool:     "remove_emoji_reaction",
			required: []string{"--msg-id", "message-1", "--emoji", "like"},
		},
		{
			name:    "add text emotion",
			command: []string{"chat", "message", "add-text-emotion"},
			tool:    "add_text_emotion",
			required: []string{
				"--msg-id", "message-1", "--emotion-id", "emotion-1",
				"--emotion-name", "like", "--text", "nice", "--background-id", "background-1",
			},
		},
		{
			name:    "remove text emotion",
			command: []string{"chat", "message", "remove-text-emotion"},
			tool:    "remove_text_emotion",
			required: []string{
				"--msg-id", "message-1", "--emotion-id", "emotion-1",
				"--emotion-name", "like", "--text", "nice", "--background-id", "background-1",
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			canonicalArgs := append([]string(nil), test.command...)
			canonicalArgs = append(canonicalArgs, "--conversation-id", "conversation-1")
			canonicalArgs = append(canonicalArgs, test.required...)
			canonicalCaller := &paramAliasCaptureCaller{}
			if _, err := executeParamAliasE2E(t, canonicalCaller, canonicalArgs...); err != nil {
				t.Fatalf("canonical execution failed: %v", err)
			}
			if len(canonicalCaller.calls) != 1 || canonicalCaller.calls[0].tool != test.tool {
				t.Fatalf("canonical calls = %#v, want one %s call", canonicalCaller.calls, test.tool)
			}
			if canonicalCaller.calls[0].args["openConversationId"] != "conversation-1" {
				t.Fatalf("canonical payload = %#v", canonicalCaller.calls[0].args)
			}

			// Numeric --group-id is a different identifier domain and is covered
			// by TestAllReviewedParamAliasGuardsReachRuntimeContract.
			for _, alias := range []string{"chat-id", "open-conversation-id"} {
				t.Run(alias, func(t *testing.T) {
					aliasArgs := append([]string(nil), test.command...)
					aliasArgs = append(aliasArgs, "--"+alias, "conversation-1")
					aliasArgs = append(aliasArgs, test.required...)
					aliasCaller := &paramAliasCaptureCaller{}
					ctx, err := executeParamAliasE2E(t, aliasCaller, aliasArgs...)
					if err != nil {
						t.Fatalf("alias execution failed: %v", err)
					}
					if alias == "open-conversation-id" {
						if ctx == nil || len(ctx.Corrections) != 0 {
							t.Fatalf("alias corrections = %#v", ctx)
						}
					} else if ctx == nil || len(ctx.Corrections) != 1 || ctx.Corrections[0].Original != "--"+alias || ctx.Corrections[0].Corrected != "--conversation-id" {
						t.Fatalf("alias corrections = %#v", ctx)
					}
					if !reflect.DeepEqual(aliasCaller.calls, canonicalCaller.calls) {
						t.Fatalf("final calls differ\ncanonical=%#v\nalias=%#v", canonicalCaller.calls, aliasCaller.calls)
					}
				})
			}
		})
	}
}

func TestCrossPlatformCoverageAllGeneratedChatParamAliasesReachRuntimeCobraContract(t *testing.T) {
	root := NewRootCommand()
	engine := newPipelineEngine()
	entries, err := cli.ReduceParamAliases(root)
	if err != nil {
		t.Fatalf("ReduceParamAliases() error = %v", err)
	}

	chatEntries := 0
	aliasCases := 0
	guardCases := map[pipeline.FlagProtection]int{}
	for _, entry := range entries {
		if !strings.HasPrefix(entry.CLIPath, "chat ") {
			continue
		}
		chatEntries++
		leaf := resolveParamLeaf(root, entry.CLIPath)
		if leaf == nil {
			t.Fatalf("generated chat parameter path %q is not runnable", entry.CLIPath)
		}

		aliases := make([]string, 0, len(entry.Aliases))
		for emitted := range entry.Aliases {
			aliases = append(aliases, emitted)
		}
		sort.Strings(aliases)
		for _, emitted := range aliases {
			emitted := emitted
			canonical := entry.Aliases[emitted]
			aliasCases++
			t.Run(entry.CLIPath+"/alias/"+emitted, func(t *testing.T) {
				value := paramFixtureValue(leaf, emitted, canonical)
				rawArgs := append(strings.Fields(entry.CLIPath), "--"+emitted, value)
				ctx, runErr := pipeline.RunPreParseArgs(root, engine, rawArgs)
				if runErr != nil {
					t.Fatalf("RunPreParseArgs(%v) error = %v", rawArgs, runErr)
				}
				if ctx == nil {
					t.Fatal("RunPreParseArgs returned nil context")
				}
				flagArgs := ctx.Args[len(strings.Fields(entry.CLIPath)):]
				if len(flagArgs) < 2 || flagArgs[0] != "--"+canonical || flagArgs[1] != value {
					t.Fatalf("runtime alias %q => %q produced args %v", emitted, canonical, ctx.Args)
				}
				if parseErr := leaf.ParseFlags(flagArgs); parseErr != nil {
					t.Fatalf("canonical Cobra ParseFlags(%v) error = %v", flagArgs, parseErr)
				}
			})
		}

		for _, guard := range []struct {
			protection pipeline.FlagProtection
			emitted    []string
		}{
			{protection: pipeline.FlagProtectionBlocked, emitted: entry.Blocked},
			{protection: pipeline.FlagProtectionAmbiguous, emitted: entry.Ambiguous},
		} {
			for _, emitted := range guard.emitted {
				emitted := emitted
				protection := guard.protection
				guardCases[protection]++
				t.Run(entry.CLIPath+"/"+string(protection)+"/"+emitted, func(t *testing.T) {
					value := paramFixtureValue(leaf, emitted, "did-you-mean:"+string(protection))
					rawArgs := append(strings.Fields(entry.CLIPath), "--"+emitted, value)
					ctx, runErr := pipeline.RunPreParseArgs(root, engine, rawArgs)
					if runErr != nil {
						t.Fatalf("RunPreParseArgs(%v) error = %v", rawArgs, runErr)
					}
					morphed := cmdutil.Morph(emitted)
					if ctx == nil || ctx.ProtectedFlags[morphed] != protection {
						t.Fatalf("runtime guard %q protection = %#v, want %s", emitted, ctx, protection)
					}
					assertLeftUnchanged(t, ctx, emitted, value)
					flagArgs := ctx.Args[len(strings.Fields(entry.CLIPath)):]
					if parseErr := leaf.ParseFlags(flagArgs); parseErr == nil || !strings.Contains(parseErr.Error(), "unknown flag") {
						t.Fatalf("guarded Cobra ParseFlags(%v) error = %v, want unknown flag", flagArgs, parseErr)
					}
				})
			}
		}
	}

	if chatEntries == 0 || aliasCases == 0 || guardCases[pipeline.FlagProtectionBlocked] == 0 || guardCases[pipeline.FlagProtectionAmbiguous] == 0 {
		t.Fatalf("chat parameter coverage is vacuous: entries=%d aliases=%d blocked=%d ambiguous=%d", chatEntries, aliasCases, guardCases[pipeline.FlagProtectionBlocked], guardCases[pipeline.FlagProtectionAmbiguous])
	}
	t.Logf("verified generated chat parameter routes: entries=%d aliases=%d blocked=%d ambiguous=%d", chatEntries, aliasCases, guardCases[pipeline.FlagProtectionBlocked], guardCases[pipeline.FlagProtectionAmbiguous])
}

func TestCrossPlatformCoverageIMUserIDHallucinationRoutes(t *testing.T) {
	tests := []struct {
		command string
		want    string
	}{
		// These paths are reduced by the reviewed user_id concept.
		{command: "chat +chat-role-query-user", want: "user"},
		{command: "chat +chat-role-set-user", want: "user"},
		{command: "chat +messages-list-direct", want: "user"},
		{command: "chat chmod", want: "user"},
		{command: "chat message list", want: "user"},
		{command: "chat message send", want: "user"},

		// These commands already own a hidden --userId compatibility flag.
		// The format/spelling handler rewrites --user-id to that real flag, and
		// the command's existing flagOrFallback wiring preserves its semantics.
		{command: "chat conversation-info", want: "userId"},
		{command: "chat group transfer-owner", want: "userId"},
		{command: "chat group-role query-user", want: "userId"},
		{command: "chat group-role remove-user", want: "userId"},
		{command: "chat group-role set-user", want: "userId"},
		{command: "chat group set-admin", want: "userId"},
		{command: "chat group-mute-member", want: "userId"},
		{command: "chat message read-status", want: "userId"},
		{command: "chat message search-advanced", want: "userId"},
	}

	for _, test := range tests {
		t.Run(test.command, func(t *testing.T) {
			root := NewRootCommand()
			leaf := resolveParamLeaf(root, test.command)
			if leaf == nil {
				t.Fatalf("IM command %q is not runnable", test.command)
			}
			rawArgs := append(strings.Fields(test.command), "--user-id", "fixture-user")
			ctx, err := pipeline.RunPreParseArgs(root, newPipelineEngine(), rawArgs)
			if err != nil {
				t.Fatalf("RunPreParseArgs(%v) error = %v", rawArgs, err)
			}
			if ctx == nil {
				t.Fatal("RunPreParseArgs returned nil context")
			}
			flagArgs := ctx.Args[len(strings.Fields(test.command)):]
			if len(flagArgs) != 2 || flagArgs[0] != "--"+test.want || flagArgs[1] != "fixture-user" {
				t.Fatalf("--user-id route = %v, want --%s fixture-user", flagArgs, test.want)
			}
			if err := leaf.ParseFlags(flagArgs); err != nil {
				t.Fatalf("Cobra ParseFlags(%v) error = %v", flagArgs, err)
			}
		})
	}
}

func TestCrossPlatformCoverageHiddenIMListDirectRemainsOutsideCentralAliasTable(t *testing.T) {
	const command = "chat message list-direct"
	if _, ok := cli.LookupParamAlias(command); ok {
		t.Fatalf("hidden command %q unexpectedly entered the public generated alias table", command)
	}

	root := NewRootCommand()
	leaf := resolveParamLeaf(root, command)
	if leaf == nil || !leaf.Hidden {
		t.Fatalf("%q must remain a live hidden compatibility command", command)
	}
	rawArgs := append(strings.Fields(command), "--user-id", "fixture-user")
	ctx, err := pipeline.RunPreParseArgs(root, newPipelineEngine(), rawArgs)
	if err != nil {
		t.Fatalf("RunPreParseArgs(%v) error = %v", rawArgs, err)
	}
	if ctx == nil {
		t.Fatal("RunPreParseArgs returned nil context")
	}
	flagArgs := ctx.Args[len(strings.Fields(command)):]
	if err := leaf.ParseFlags(flagArgs); err == nil || !strings.Contains(err.Error(), "unknown flag") {
		t.Fatalf("hidden command ParseFlags(%v) error = %v, want unknown flag", flagArgs, err)
	}
}

func TestCrossPlatformCoverageSelectedParamAliasesProduceCanonicalEquivalentDryRunPreviews(t *testing.T) {
	tests := []struct {
		name            string
		tool            string
		canonicalArgs   []string
		aliasArgs       []string
		wantCorrections int
		wantArgKeys     []string
	}{
		{
			name: "calendar read with multiple aliases",
			tool: "list_calendar_events",
			canonicalArgs: []string{
				"--dry-run", "calendar", "event", "list",
				"--start", "2026-03-10T14:00:00+08:00",
				"--end", "2026-03-10T18:00:00+08:00",
				"--calendar-id", "primary", "--limit", "7", "--cursor", "cursor-1",
			},
			aliasArgs: []string{
				"--dry-run", "calendar", "event", "list",
				"--date", "2026-03-10T14:00:00+08:00",
				"--end-time", "2026-03-10T18:00:00+08:00",
				"--calendar", "primary", "--max-results", "7", "--next-cursor", "cursor-1",
			},
			wantCorrections: 1,
			wantArgKeys:     []string{"calendarId", "cursor", "endTime", "limit", "startTime"},
		},
		{
			name: "chat write scoped recipient alias",
			tool: "send_personal_message",
			canonicalArgs: []string{
				"--dry-run", "chat", "message", "send",
				"--user", appFixtureCurrentDOpenID, "--text", "hello dry-run", "--uuid", "alias-dry-run",
			},
			aliasArgs: []string{
				"--dry-run", "chat", "message", "send",
				"--to-user", appFixtureCurrentDOpenID, "--text", "hello dry-run", "--uuid", "alias-dry-run",
			},
			wantCorrections: 1,
			wantArgKeys:     []string{"clawType", "content", "msgType", "receiverOpenDingTalkId", "uuid"},
		},
		{
			name: "mail write folder id concept alias",
			tool: "update_mail_folder",
			canonicalArgs: []string{
				"--dry-run", "mail", "folder", "update",
				"--email", "fixture@example.com", "--id", "folder-1", "--name", "Fixture Folder",
			},
			aliasArgs: []string{
				"--dry-run", "mail", "folder", "update",
				"--email", "fixture@example.com", "--folder-id", "folder-1", "--name", "Fixture Folder",
			},
			wantCorrections: 1,
			wantArgKeys:     []string{"email", "id", "name"},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, canonical, canonicalAttempts, canonicalErr := executeParamAliasDryRunE2E(t, test.canonicalArgs...)
			if canonicalErr != nil {
				t.Fatalf("canonical dry-run failed: %v", canonicalErr)
			}
			ctx, alias, aliasAttempts, aliasErr := executeParamAliasDryRunE2E(t, test.aliasArgs...)
			if aliasErr != nil {
				t.Fatalf("alias dry-run failed: %v\ncontext=%#v", aliasErr, ctx)
			}

			if ctx == nil || len(ctx.Corrections) != test.wantCorrections {
				t.Fatalf("alias dry-run corrections = %#v, want %d", ctx, test.wantCorrections)
			}
			if len(canonicalAttempts) != 0 || len(aliasAttempts) != 0 {
				t.Fatalf("dry-run reached command runner\ncanonical=%#v\nalias=%#v", canonicalAttempts, aliasAttempts)
			}
			for label, preview := range map[string]paramAliasDryRunPreview{"canonical": canonical, "alias": alias} {
				if !preview.DryRun || preview.Executed {
					t.Fatalf("%s preview execution state = %#v", label, preview)
				}
				if preview.Tool != test.tool {
					t.Fatalf("%s preview tool = %q, want %q", label, preview.Tool, test.tool)
				}
				keys := make([]string, 0, len(preview.Arguments))
				for key := range preview.Arguments {
					keys = append(keys, key)
				}
				sort.Strings(keys)
				if !reflect.DeepEqual(keys, test.wantArgKeys) {
					t.Fatalf("%s preview argument keys = %v, want %v", label, keys, test.wantArgKeys)
				}
			}
			if !reflect.DeepEqual(alias, canonical) {
				t.Fatalf("dry-run previews differ\ncanonical=%#v\nalias=%#v", canonical, alias)
			}
		})
	}
}

func TestCrossPlatformCoverageDriveListFolderAliases(t *testing.T) {
	for _, alias := range []string{"--folder", "--node", "--parent"} {
		t.Run(alias, func(t *testing.T) {
			caller := &paramAliasCaptureCaller{}
			_, err := executeParamAliasE2E(t, caller, "drive", "+list", alias, "dir-1")
			if err != nil {
				t.Fatal(err)
			}
			if len(caller.calls) != 1 || caller.calls[0].tool != "list_files" || caller.calls[0].args["parentId"] != "dir-1" {
				t.Fatalf("expected one list_files call for dir-1, got %#v", caller.calls)
			}
			caller = &paramAliasCaptureCaller{}
			_, err = executeParamAliasE2E(t, caller, "drive", "+list", alias, " ROOT ", "--space-id", "42")
			if err != nil || len(caller.calls) != 1 || caller.calls[0].args["spaceId"] != "42" {
				t.Fatalf("root query: %v, calls=%v", err, caller.calls)
			}
			if _, sent := caller.calls[0].args["parentId"]; sent {
				t.Fatalf("sent root as parentId: %v", caller.calls)
			}
		})
	}

	for _, flags := range [][]string{
		{"--node", "dir-1", "--folder", "dir-2"},
		{"--folder", "dir-1", "--parent", "dir-2"},
		{"--node=dir-1", "--parent=dir-1"},
	} {
		caller := &paramAliasCaptureCaller{}
		_, err := executeParamAliasE2E(t, caller, append([]string{"drive", "+list"}, flags...)...)
		var conflict *pipeline.FlagConflictError
		if !stderrors.As(err, &conflict) || conflict.Canonical != "folder" || len(caller.calls) != 0 {
			t.Fatalf("%v: want folder conflict before dispatch, got err=%v calls=%#v", flags, err, caller.calls)
		}
	}
}
func TestCrossPlatformCoverageAttendanceListApproveUserAlias(t *testing.T) {
	setTestHome(t, t.TempDir())
	assertParamAliasFinalPayloadEquivalent(t, "attendance +list-approve",
		[]string{"attendance", "+list-approve", "--users", "443102", "--start", "2026-12-01", "--end", "2026-12-10"},
		[]string{"attendance", "+list-approve", "--user", "443102", "--start", "2026-12-01", "--end", "2026-12-10"})

	for _, flags := range [][]string{
		{"--user", "u1", "--users", "u2"},
		{"--users=u1", "--user=u2"},
	} {
		caller := &paramAliasCaptureCaller{}
		_, err := executeParamAliasE2E(t, caller, append([]string{"attendance", "+list-approve"}, flags...)...)
		var conflict *pipeline.FlagConflictError
		if !stderrors.As(err, &conflict) || conflict.Canonical != "users" || len(caller.calls) != 0 {
			t.Fatalf("%v: want --users conflict before dispatch, got err=%v calls=%v", flags, err, caller.calls)
		}
	}
}

func TestCrossPlatformCoverageMinutesListTimeAliases(t *testing.T) {
	setTestHome(t, t.TempDir())
	for _, leaf := range []string{"+list-all", "+list-mine"} {
		assertParamAliasFinalPayloadEquivalent(t, "minutes "+leaf,
			[]string{"minutes", leaf, "--start", "1795708800123", "--end", "2026-12-20"},
			[]string{"minutes", leaf, "--start-time", "1795708800123", "--end-time=2026-12-20"})
		for _, flag := range []string{"start", "end"} {
			caller := &paramAliasCaptureCaller{}
			_, err := executeParamAliasE2E(t, caller, "minutes", leaf, "--days", "2", "--"+flag+"-time", "2026-12-01")
			if apperrors.ExitCode(err) != 3 || len(caller.calls) != 0 {
				t.Fatalf("%s --days with --%s-time: err=%v calls=%v", leaf, flag, err, caller.calls)
			}
		}
	}
}

func TestCrossPlatformCoverageParamAliasCanonicalConflictFailsBeforeRunE(t *testing.T) {
	caller := &paramAliasCaptureCaller{}
	for _, args := range [][]string{
		{"calendar", "event", "list", "--date", "2026-03-10", "--start", "2026-03-11"},
		{"calendar", "event", "list", "--start", "2026-03-11", "--date", "2026-03-10"},
	} {
		root := NewRootCommand()
		root.SetArgs(args)
		originalCaller := helpers.GetCaller()
		helpers.InitDeps(caller)
		ctx, err := pipeline.RunPreParseArgs(root, newPipelineEngine(), args)
		helpers.InitDeps(originalCaller)
		var conflict *pipeline.FlagConflictError
		if !stderrors.As(err, &conflict) {
			t.Fatalf("RunPreParseArgs(%v) error = %v, want FlagConflictError (ctx=%#v)", args, err, ctx)
		}
		if conflict.Canonical != "start" || !reflect.DeepEqual(conflict.Spellings, []string{"date", "start"}) {
			t.Fatalf("conflict = %#v", conflict)
		}
	}
	if len(caller.calls) != 0 {
		t.Fatalf("conflicting argv reached RunE/tool dispatch: %#v", caller.calls)
	}
}

func TestCrossPlatformCoverageAllReviewedParamAliasGuardsReachRuntimeContract(t *testing.T) {
	concepts, err := cli.LoadParamConcepts()
	if err != nil {
		t.Fatalf("LoadParamConcepts() error = %v", err)
	}

	paths := make(map[string]bool)
	for _, concept := range concepts.Concepts {
		for _, path := range concept.Commands {
			paths[path] = true
		}
	}
	sourceGuards := make(map[string]pipeline.FlagProtection)
	for _, override := range concepts.Overrides {
		paths[override.CommandPath] = true
		for _, emitted := range override.Block {
			sourceGuards[override.CommandPath+"\x00"+cmdutil.Morph(emitted)] = pipeline.FlagProtectionBlocked
		}
		for _, emitted := range override.Ambiguous {
			sourceGuards[override.CommandPath+"\x00"+cmdutil.Morph(emitted)] = pipeline.FlagProtectionAmbiguous
		}
	}
	orderedPaths := make([]string, 0, len(paths))
	for path := range paths {
		orderedPaths = append(orderedPaths, path)
	}
	sort.Strings(orderedPaths)

	root := NewRootCommand()
	engine := newPipelineEngine()
	guardCounts := map[pipeline.FlagProtection]int{}
	testedGuards := make(map[string]pipeline.FlagProtection)
	for _, path := range orderedPaths {
		entry, ok := cli.LookupParamAlias(path)
		if !ok {
			continue
		}
		leaf := resolveParamLeaf(root, path)
		if leaf == nil {
			t.Fatalf("generated guard path %q is not runnable", path)
		}

		for _, protectionCase := range []struct {
			protection pipeline.FlagProtection
			emitted    []string
		}{
			{protection: pipeline.FlagProtectionBlocked, emitted: entry.Blocked},
			{protection: pipeline.FlagProtectionAmbiguous, emitted: entry.Ambiguous},
		} {
			for _, emitted := range protectionCase.emitted {
				protectionCase := protectionCase
				emitted := emitted
				key := path + "\x00" + cmdutil.Morph(emitted)
				if previous, duplicate := testedGuards[key]; duplicate {
					t.Fatalf("generated guard %q/%q is classified twice: %s and %s", path, emitted, previous, protectionCase.protection)
				}
				testedGuards[key] = protectionCase.protection
				guardCounts[protectionCase.protection]++

				t.Run(path+"/"+emitted, func(t *testing.T) {
					value := "FIXTURE_VALUE"
					pathArgs := strings.Fields(path)
					args := append(append([]string(nil), pathArgs...), "--"+emitted, value)
					ctx, runErr := pipeline.RunPreParseArgs(root, engine, args)
					if runErr != nil {
						t.Fatalf("RunPreParseArgs(%v) error = %v", args, runErr)
					}

					morphed := cmdutil.Morph(emitted)
					if ctx == nil || ctx.ProtectedFlags[morphed] != protectionCase.protection {
						t.Fatalf("guard protection = %#v, want %s for %q", ctx, protectionCase.protection, morphed)
					}
					assertLeftUnchanged(t, ctx, emitted, value)
					flagArgs := ctx.Args[len(pathArgs):]
					if parseErr := leaf.ParseFlags(flagArgs); parseErr == nil || !strings.Contains(parseErr.Error(), "unknown flag") {
						t.Fatalf("guarded Cobra ParseFlags(%v) error = %v, want unknown flag", flagArgs, parseErr)
					}
				})
			}
		}
	}

	for key, want := range sourceGuards {
		if got, ok := testedGuards[key]; !ok || got != want {
			t.Fatalf("reviewed source guard %q delivered as %s (present=%t), want %s", key, got, ok, want)
		}
	}
	if guardCounts[pipeline.FlagProtectionBlocked] == 0 || guardCounts[pipeline.FlagProtectionAmbiguous] == 0 {
		t.Fatalf("reviewed guard coverage is vacuous: blocked %d ambiguous %d", guardCounts[pipeline.FlagProtectionBlocked], guardCounts[pipeline.FlagProtectionAmbiguous])
	}
}

func TestCrossPlatformCoverageTodoUpdateRejectsDone(t *testing.T) {
	for _, flags := range [][]string{
		{"--done", "false"},
		{"--done", "2026-12-25", "--dry-run"},
		{"--done", "2026-12-25T10:00:00+08:00", "--dry-run"},
		{"--done=2026-12-25T10:00:00+08:00", "--dry-run"},
	} {
		t.Run(strings.Join(flags, " "), func(t *testing.T) {
			caller := &paramAliasCaptureCaller{}
			args := append([]string{"todo", "+update", "--task-id", "task-1"}, flags...)
			ctx, err := executeParamAliasE2E(t, caller, args...)
			var appErr *apperrors.Error
			if !stderrors.As(err, &appErr) || appErr.Category != apperrors.CategoryValidation ||
				appErr.Reason != "blocked_flag" || apperrors.ExitCode(err) != 3 {
				t.Fatalf("expected validation/blocked_flag exit 3, got %v", err)
			}
			if ctx == nil || !reflect.DeepEqual(ctx.Args, args) || len(caller.calls) != 0 {
				t.Fatalf("expected unchanged arguments and no dispatch, got context %+v, calls %v", ctx, caller.calls)
			}
			if !strings.Contains(appErr.Hint, "dws todo +complete --task-id") ||
				!strings.Contains(appErr.Hint, "dws todo +reopen --task-id") || strings.Contains(appErr.Hint, "--due") {
				t.Fatalf("unexpected completion guidance %q", appErr.Hint)
			}
		})
	}
}

func TestCrossPlatformCoverageDriveDownloadOutputDir(t *testing.T) {
	t.Chdir(t.TempDir())
	for _, flags := range [][]string{{"--output-dir", "downloads"}, {"--output-dir=downloads/"}} {
		caller := &paramAliasCaptureCaller{}
		args := append([]string{"drive", "+download", "--node", "n1"}, flags...)
		ctx, err := executeParamAliasE2E(t, caller, args...)
		// The fixture returns an invalid HTTP URL so no network request can follow.
		if err == nil || ctx == nil || !reflect.DeepEqual(ctx.Args, args) || len(caller.calls) != 1 ||
			caller.calls[0].tool != "download_file" || !reflect.DeepEqual(caller.calls[0].args, map[string]any{"fileId": "n1"}) {
			t.Fatalf("%v: expected unchanged directory flag and a single lookup, calls=%v err=%v", flags, caller.calls, err)
		}
		caller = &paramAliasCaptureCaller{}
		_, err = executeParamAliasE2E(t, caller, append(args, "--out", "file.bin")...)
		if apperrors.ExitCode(err) != 3 || len(caller.calls) != 0 {
			t.Fatalf("%v: expected conflicting output alias to fail before lookup, got %v", flags, err)
		}
	}
}

func TestCrossPlatformCoverageRepresentativeParamAliasGuardsReachFinalErrorsWithoutDispatch(t *testing.T) {
	for _, test := range []struct {
		path       string
		emitted    string
		protection pipeline.FlagProtection
		reason     string
	}{
		{path: "chat message list-by-sender", emitted: "time", protection: pipeline.FlagProtectionBlocked, reason: "blocked_flag"},
		{path: "drive list", emitted: "space", protection: pipeline.FlagProtectionAmbiguous, reason: "ambiguous_flag"},
	} {
		test := test
		t.Run(test.path+"/"+test.emitted, func(t *testing.T) {
			value := "FIXTURE_VALUE"
			args := append(strings.Fields(test.path), "--"+test.emitted, value)
			caller := &paramAliasCaptureCaller{}
			ctx, executeErr := executeParamAliasE2E(t, caller, args...)

			morphed := cmdutil.Morph(test.emitted)
			if ctx == nil || ctx.ProtectedFlags[morphed] != test.protection {
				t.Fatalf("guard protection = %#v, want %s for %q", ctx, test.protection, morphed)
			}
			assertLeftUnchanged(t, ctx, test.emitted, value)

			var appErr *apperrors.Error
			if !stderrors.As(executeErr, &appErr) {
				t.Fatalf("final error = %T %v, want *errors.Error", executeErr, executeErr)
			}
			if appErr.Category != apperrors.CategoryValidation || appErr.Reason != test.reason || apperrors.ExitCode(executeErr) != 3 {
				t.Fatalf("final error contract = category %q reason %q exit %d, want validation/%s/3", appErr.Category, appErr.Reason, apperrors.ExitCode(executeErr), test.reason)
			}
			if !strings.Contains(appErr.Message, "unknown flag: --"+test.emitted) || !strings.Contains(appErr.Message, "See 'dws "+test.path+" --help' for usage.") {
				t.Fatalf("final error message = %q", appErr.Message)
			}
			if !strings.Contains(appErr.Hint, "--"+test.emitted) || !strings.Contains(appErr.Hint, "--help") {
				t.Fatalf("final error hint = %q", appErr.Hint)
			}
			wantAction := "Run 'dws " + test.path + " --help' for valid flags"
			if !reflect.DeepEqual(appErr.Actions, []string{wantAction}) || len(appErr.AvailableFlags) == 0 || appErr.Cause == nil {
				t.Fatalf("final recovery fields = actions %v flags %v cause %v", appErr.Actions, appErr.AvailableFlags, appErr.Cause)
			}
			if len(caller.calls) != 0 {
				t.Fatalf("guarded flag reached RunE/tool dispatch: %#v", caller.calls)
			}
		})
	}
}

func TestCrossPlatformCoverageFlagConflictErrorFormattingIsDeterministic(t *testing.T) {
	err := (&pipeline.FlagConflictError{Command: "dws demo", Canonical: "start", Spellings: []string{"start", "date"}}).Error()
	want := `conflicting parameter spellings for --start on "dws demo": --date, --start; pass exactly one spelling`
	if err != want {
		t.Fatalf("FlagConflictError = %q, want %q", err, want)
	}
}
