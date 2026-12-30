// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package app

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"

	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/transport"
	"github.com/spf13/cobra"
)

func contextDQStubRuntime(t *testing.T, invoke func(string, map[string]any) (transport.ToolCallResult, error)) *contextRuntime {
	t.Helper()
	return &contextRuntime{sessionFn: func(_ context.Context, mcpID string, scope []string) (contextSession, error) {
		if mcpID != contextDQMCPID {
			t.Fatalf("expected MCP service %s, got %s", contextDQMCPID, mcpID)
		}
		if len(scope) != 0 {
			t.Fatalf("11137 must not set context-set scope header, got %v", scope)
		}
		return contextSession{invoke: func(_ context.Context, tool string, args map[string]any) (transport.ToolCallResult, error) {
			for _, forbidden := range contextDQForbiddenIdentityKey {
				if _, exists := args[forbidden]; exists {
					t.Fatalf("tool %s received forbidden top-level identity field %q: %v", tool, forbidden, args)
				}
			}
			return invoke(tool, args)
		}}, nil
	}}
}

func TestCrossPlatformCoverageContextDQRunnerRoutesTo11137WithoutAffecting10780(t *testing.T) {
	t.Setenv("DWS_CONFIG_DIR", t.TempDir())
	stubContextRunnerPrefetch(t, 2)
	var seenPaths []string
	var seenTools []string
	client := transport.NewClient(&http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		seenPaths = append(seenPaths, r.URL.RequestURI())
		var req struct {
			ID     int
			Method string
			Params struct {
				Name      string
				Arguments map[string]any
			}
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			return nil, err
		}
		var result string
		switch r.URL.RequestURI() {
		case "/server/11137":
			if r.Header.Get(contextScopeHeader) != "" {
				t.Errorf("unexpected scope header on 11137 request: %q", r.Header.Get(contextScopeHeader))
			}
			if req.Method == "tools/list" {
				result = `{"tools":[{"name":"get_personal_rhythm","inputSchema":{"type":"object","properties":{"includeStats":{"type":"boolean"}}}}]}`
			} else {
				seenTools = append(seenTools, req.Params.Name)
				result = `{"_meta":{"traceId":"trace-11137","requestId":"req-11137"},"structuredContent":{"code":"OK","data":{"activeHours":{"start":"09:30","end":"21:00"},"overrideVersion":2}}}`
			}
		case "/server/10780":
			if req.Method == "tools/list" {
				result = `{"tools":[{"name":"list_spaces","inputSchema":{"type":"object","properties":{"pageSize":{"type":"number"}}}}]}`
			} else {
				seenTools = append(seenTools, req.Params.Name)
				result = `{"structuredContent":{"contextSets":[],"status":"complete"}}`
			}
		default:
			t.Fatalf("unexpected request URI: %s", r.URL.RequestURI())
		}
		body := fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"result":%s}`, req.ID, result)
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(body))}, nil
	})})

	runtime := &contextRuntime{runner: &runtimeRunner{transport: client}, flags: &GlobalFlags{Token: "test-token", Timeout: 10}}

	dqSess, err := runtime.session(t.Context(), contextDQMCPID, nil)
	if err != nil {
		t.Fatalf("11137 session failed: %v", err)
	}
	dqRes, err := dqSess.call(t.Context(), contextDQRhythmGetTool, map[string]any{"includeStats": false})
	if err != nil {
		t.Fatalf("11137 call failed: %v", err)
	}
	if dqRes["code"] != "OK" || dqRes["traceId"] != "trace-11137" || dqRes["requestId"] != "req-11137" {
		t.Fatalf("unexpected 11137 receipt: %v", dqRes)
	}

	ecSess, err := runtime.session(t.Context(), contextSourceMCPID, nil)
	if err != nil {
		t.Fatalf("10780 session failed: %v", err)
	}
	ecRes, err := ecSess.call(t.Context(), contextSetListTool, map[string]any{"pageSize": 20})
	if err != nil {
		t.Fatalf("10780 call failed: %v", err)
	}
	if ecRes["status"] != "complete" {
		t.Fatalf("unexpected 10780 receipt: %v", ecRes)
	}

	if !reflect.DeepEqual(seenTools, []string{contextDQRhythmGetTool, contextSetListTool}) {
		t.Fatalf("unexpected tool sequence: %v", seenTools)
	}
	if len(seenPaths) < 4 || seenPaths[0] != "/server/11137" || seenPaths[len(seenPaths)-1] != "/server/10780" {
		t.Fatalf("unexpected server routing paths: %v", seenPaths)
	}

	if _, err := runtime.session(t.Context(), "99999", nil); err == nil {
		t.Fatal("unknown MCP ID should be rejected")
	}
}

func contextDQRunnerResponse(t *testing.T, response string) *contextRuntime {
	t.Helper()
	t.Setenv("DWS_CONFIG_DIR", t.TempDir())
	stubContextRunnerPrefetch(t, 1)
	client := transport.NewClient(&http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		var req struct {
			ID     int
			Method string
			Params struct{ Name string }
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			return nil, err
		}
		result := `{"tools":[{"name":"set_active_hours","inputSchema":{"type":"object","properties":{"start":{"type":"string"},"end":{"type":"string"},"expectedOverrideVersion":{"type":"number"}}}}]}`
		if req.Method == "tools/call" {
			result = response
		}
		body := fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"result":%s}`, req.ID, result)
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(body))}, nil
	})})

	return &contextRuntime{runner: &runtimeRunner{transport: client}, flags: &GlobalFlags{Token: "test-token", Timeout: 10}}
}

func TestCrossPlatformCoverageContextDQRunnerUnauthorized(t *testing.T) {
	runtime := contextDQRunnerResponse(t, `{"_meta":{"traceId":"tr-auth"},"content":[{"type":"text","text":"{\"success\":false,\"code\":\"UNAUTHORIZED\",\"message\":\"login expired\"}"}]}`)
	got, exit := contextGuidanceRunRoot(t, runtime, "dq", "rhythm", "set", "--start", "09:30", "--end", "21:00", "--yes")
	e := got["error"].(map[string]any)
	if exit != 2 || e["type"] != "auth" || e["upstream_code"] != "UNAUTHORIZED" || e["trace_id"] != "tr-auth" || !strings.Contains(fmt.Sprint(e["actions"]), "auth status") {
		t.Fatalf("exit=%d, error=%v", exit, e)
	}
}

func TestCrossPlatformCoverageContextDQRunnerEnrichesSuccessFalseBusinessError(t *testing.T) {
	runtime := contextDQRunnerResponse(t, `{"_meta":{"traceId":"trace-ovc-raw","requestId":"req-ovc-raw"},"content":[{"type":"text","text":"{\"success\":false,\"code\":\"OVERRIDE_VERSION_CONFLICT\",\"message\":\"当前覆写版本已变更\",\"data\":{\"currentOverrideVersion\":7}}"}]}`)
	got, exit := contextGuidanceRunRoot(t, runtime, "dq", "rhythm", "set", "--start", "09:30", "--end", "21:00", "--expected-override-version", "1", "--yes")
	if exit == 0 || got["outcome"] != "failure" {
		t.Fatalf("expected failure, got exit=%d body=%v", exit, got)
	}
	errObj := got["error"].(map[string]any)
	details := errObj["details"].(map[string]any)
	if errObj["upstream_code"] != "OVERRIDE_VERSION_CONFLICT" || errObj["message"] != "当前覆写版本已变更" || errObj["trace_id"] != "trace-ovc-raw" {
		t.Fatalf("failed to preserve real 11137 error message/code/trace: %v", errObj)
	}
	if details["requestId"] != "req-ovc-raw" || details["currentOverrideVersion"] != float64(7) {
		t.Fatalf("failed to preserve requestId/currentOverrideVersion: %v", details)
	}
	if !strings.Contains(fmt.Sprint(errObj["actions"]), "dws ec dq rhythm get") {
		t.Fatalf("missing rhythm get recovery action: %v", errObj)
	}
}

func TestCrossPlatformCoverageContextDQAll15ToolsMappingAndDryRun(t *testing.T) {
	cases := []struct {
		name     string
		argv     []string
		wantTool string
		wantArgs map[string]any
		isWrite  bool
	}{
		{
			name:     "knowledge ls defaults includeActions=false",
			argv:     []string{"dq", "knowledge", "ls", "--type", "doc,minutes", "--read-state", "unread,seen,opened_before,unknown", "--limit", "10", "--offset", "20", "--include-counts"},
			wantTool: contextDQKnowledgeListTool,
			wantArgs: map[string]any{"types": "doc,minutes", "readStates": "unread,seen,opened_before,unknown", "limit": 10, "offset": 20, "includeCounts": true, "includeActions": false},
		},
		{
			name:     "knowledge ls with include-actions=true",
			argv:     []string{"dq", "knowledge", "ls", "--include-actions"},
			wantTool: contextDQKnowledgeListTool,
			wantArgs: map[string]any{"includeActions": true},
		},
		{
			name:     "knowledge get",
			argv:     []string{"dq", "knowledge", "get", "--key", "doc:k1", "--include-actions=false"},
			wantTool: contextDQKnowledgeGetTool,
			wantArgs: map[string]any{"key": "doc:k1", "includeActions": false},
		},
		{
			name:     "knowledge add keeps link parameter",
			argv:     []string{"dq", "knowledge", "add", "--type", "doc", "--title", "架构文档", "--link", "https://alidocs.dingtalk.com/i/nodes/n1", "--note", "重点", "--read-state", "opened"},
			wantTool: contextDQKnowledgeAddTool,
			wantArgs: map[string]any{"type": "doc", "title": "架构文档", "link": "https://alidocs.dingtalk.com/i/nodes/n1", "note": "重点", "readState": "opened"},
			isWrite:  true,
		},
		{
			name:     "knowledge update clear and readState",
			argv:     []string{"dq", "knowledge", "update", "--key", "doc:k1", "--link", "clear", "--note", "clear", "--read-state", "opened"},
			wantTool: contextDQKnowledgeUpdateTool,
			wantArgs: map[string]any{"key": "doc:k1", "link": "clear", "note": "clear", "readState": "opened"},
			isWrite:  true,
		},
		{
			name:     "knowledge delete standalone",
			argv:     []string{"dq", "knowledge", "update", "--key", "doc:k1", "--action", "delete"},
			wantTool: contextDQKnowledgeUpdateTool,
			wantArgs: map[string]any{"key": "doc:k1", "action": "delete"},
			isWrite:  true,
		},
		{
			name:     "work ls with filters and omitted assignedByManager",
			argv:     []string{"dq", "work", "ls", "--category", "pending", "--kind", "commitment", "--status", "open,blocked", "--priority", "P0,P1", "--due", "week", "--owner", "me,p2", "--person", "p3", "--cid", "cid-1", "--origin", "manual", "--query", "联调", "--from-deadline-at", "2026-12-20", "--until-deadline-at", "2026-12-30", "--from-occurred-at", "2026-12-01", "--until-occurred-at", "2026-12-21T18:00:00+08:00", "--sort", "deadline", "--limit", "50", "--cursor", "cur-1", "--include-counts=false"},
			wantTool: contextDQWorkListTool,
			wantArgs: map[string]any{
				"category": "pending", "kind": "commitment", "status": "open,blocked", "priority": "P0,P1",
				"due": "week", "owner": "me,p2", "person": "p3", "cid": "cid-1", "origin": "manual", "q": "联调",
				"fromDeadlineAt": "2026-12-20", "untilDeadlineAt": "2026-12-30", "fromOccurredAt": "2026-12-01", "untilOccurredAt": "2026-12-21T18:00:00+08:00",
				"sort": "deadline", "limit": 50, "cursor": "cur-1", "includeCounts": false,
			},
		},
		{
			name:     "work ls explicit assigned-by-manager=true",
			argv:     []string{"dq", "work", "ls", "--assigned-by-manager"},
			wantTool: contextDQWorkListTool,
			wantArgs: map[string]any{"assignedByManager": true},
		},
		{
			name:     "work get",
			argv:     []string{"dq", "work", "get", "--item-id", "wl-1", "--include-evidence=false"},
			wantTool: contextDQWorkGetTool,
			wantArgs: map[string]any{"itemId": "wl-1", "includeEvidence": false},
		},
		{
			name:     "work add",
			argv:     []string{"dq", "work", "add", "--title", "验收任务", "--summary", "背景", "--kind", "approval", "--status", "in_progress", "--priority", "P0", "--deadline", "2026-12-23T18:00:00+08:00", "--owners", "me,p2", "--collaborators", "name:张三", "--counterparties", "p4", "--assigned-by-manager"},
			wantTool: contextDQWorkAddTool,
			wantArgs: map[string]any{"title": "验收任务", "summary": "背景", "kind": "approval", "status": "in_progress", "priority": "P0", "deadline": "2026-12-23T18:00:00+08:00", "owners": "me,p2", "collaborators": "name:张三", "counterparties": "p4", "assignedByManager": true},
			isWrite:  true,
		},
		{
			name:     "work update incremental collaborators and optimistic lock",
			argv:     []string{"dq", "work", "update", "--item-id", "wl-1", "--action", "in_progress", "--priority", "P0", "--deadline", "clear", "--add-owners", "p2", "--remove-owners", "p3", "--add-collaborators", "name:李四", "--reset-fields", "summary,deadline", "--expected-edit-version", "3"},
			wantTool: contextDQWorkUpdateTool,
			wantArgs: map[string]any{"itemId": "wl-1", "action": "in_progress", "priority": "P0", "deadline": "clear", "addOwners": "p2", "removeOwners": "p3", "addCollaborators": "name:李四", "resetFields": "summary,deadline", "expectedEditVersion": 3},
			isWrite:  true,
		},
		{
			name:     "work batch-update snooze",
			argv:     []string{"dq", "work", "batch-update", "--item-ids", "wl-1,wl-2", "--action", "snooze", "--snooze-until", "2026-12-25"},
			wantTool: contextDQWorkBatchUpdateTool,
			wantArgs: map[string]any{"itemIds": "wl-1,wl-2", "action": "snooze", "snoozeUntil": "2026-12-25"},
			isWrite:  true,
		},
		{
			name:     "rhythm get defaults includeStats=false",
			argv:     []string{"dq", "rhythm", "get"},
			wantTool: contextDQRhythmGetTool,
			wantArgs: map[string]any{"includeStats": false},
		},
		{
			name:     "rhythm get with include-stats=true",
			argv:     []string{"dq", "rhythm", "get", "--include-stats"},
			wantTool: contextDQRhythmGetTool,
			wantArgs: map[string]any{"includeStats": true},
		},
		{
			name:     "rhythm set cross-midnight",
			argv:     []string{"dq", "rhythm", "set", "--start", "22:00", "--end", "06:00", "--note", "夜班可打扰", "--expected-override-version", "4"},
			wantTool: contextDQRhythmSetTool,
			wantArgs: map[string]any{"start": "22:00", "end": "06:00", "note": "夜班可打扰", "expectedOverrideVersion": 4},
			isWrite:  true,
		},
		{
			name:     "rhythm set reset",
			argv:     []string{"dq", "rhythm", "set", "--reset", "--expected-override-version", "0"},
			wantTool: contextDQRhythmSetTool,
			wantArgs: map[string]any{"reset": true, "expectedOverrideVersion": 0},
			isWrite:  true,
		},
		{
			name:     "profile get",
			argv:     []string{"dq", "profile", "get", "--mode", "work_style", "--include-stale=false"},
			wantTool: contextDQProfileGetTool,
			wantArgs: map[string]any{"mode": "work_style", "includeStale": false},
		},
		{
			name:     "tone get",
			argv:     []string{"dq", "tone", "get", "--mode", "reply", "--audience", "manager", "--include-general=false"},
			wantTool: contextDQToneGetTool,
			wantArgs: map[string]any{"mode": "reply", "audience": "manager", "includeGeneral": false},
		},
		{
			name:     "memory ls",
			argv:     []string{"dq", "memory", "ls", "--kind", "preference", "--status", "all", "--subject-person-id", "p1", "--query", "周报", "--limit", "30", "--cursor", "mc-1"},
			wantTool: contextDQMemoryListTool,
			wantArgs: map[string]any{"kind": "preference", "status": "all", "subjectPersonId": "p1", "q": "周报", "limit": 30, "cursor": "mc-1"},
		},
		{
			name:     "memory get",
			argv:     []string{"dq", "memory", "get", "--mode", "brief", "--kind", "practice"},
			wantTool: contextDQMemoryGetTool,
			wantArgs: map[string]any{"mode": "brief", "kind": "practice"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// 1. Verify dry-run preview without hitting session
			previewRuntime := &contextRuntime{
				flags: &GlobalFlags{DryRun: true},
				sessionFn: func(context.Context, string, []string) (contextSession, error) {
					t.Fatal("dry-run should not open session")
					return contextSession{}, nil
				},
			}
			preview, exit := contextGuidanceRunRoot(t, previewRuntime, append(append([]string{}, tc.argv...), "--dry-run")...)
			if exit != 0 || preview["outcome"] != "success" || preview["dry_run"] != true {
				t.Fatalf("dry-run failed: exit=%d body=%v", exit, preview)
			}
			previewData := preview["data"].(map[string]any)
			if previewData["mcpId"] != contextDQMCPID || previewData["tool"] != tc.wantTool || previewData["executed"] != false {
				t.Fatalf("unexpected dry-run payload: %v", previewData)
			}

			// 2. Verify write confirmation required when --yes omitted in non-interactive mode
			if tc.isWrite {
				confirmRuntime := contextDQStubRuntime(t, func(string, map[string]any) (transport.ToolCallResult, error) {
					t.Fatal("write command executed without --yes confirmation")
					return transport.ToolCallResult{}, nil
				})
				err := contextDQRunUnconfirmed(t, confirmRuntime, tc.argv...)
				if !apperrors.IsConfirmationRequired(err) {
					t.Fatalf("write command without --yes should require confirmation, got err=%v", err)
				}
			}

			// 3. Verify live invocation tool name & normalized arguments
			var gotTool string
			var gotArgs map[string]any
			liveRuntime := contextDQStubRuntime(t, func(tool string, args map[string]any) (transport.ToolCallResult, error) {
				gotTool = tool
				gotArgs = args
				return contextTestResult(t, map[string]any{"code": "OK", "data": map[string]any{"items": []any{}}}), nil
			})
			execArgv := append([]string{}, tc.argv...)
			if tc.isWrite {
				execArgv = append(execArgv, "--yes")
			}
			got, exit := contextGuidanceRunRoot(t, liveRuntime, execArgv...)
			if exit != 0 || got["outcome"] != "success" {
				t.Fatalf("live execution failed: exit=%d body=%v", exit, got)
			}
			if gotTool != tc.wantTool {
				t.Fatalf("tool mismatch: got %q want %q", gotTool, tc.wantTool)
			}
			// Compare via JSON normalization so numeric types match cleanly.
			gotJSON, _ := json.Marshal(gotArgs)
			wantJSON, _ := json.Marshal(tc.wantArgs)
			if string(gotJSON) != string(wantJSON) {
				t.Fatalf("args mismatch:\n got: %s\nwant: %s", gotJSON, wantJSON)
			}
		})
	}
}

func TestCrossPlatformCoverageContextDQValidationBoundaries(t *testing.T) {
	noSession := contextDQStubRuntime(t, func(string, map[string]any) (transport.ToolCallResult, error) {
		t.Fatal("invalid input reached MCP session")
		return transport.ToolCallResult{}, nil
	})
	tooLongNote := strings.Repeat("字", 201)
	tooLongTitle := strings.Repeat("a", 1025)
	tooLongLink := "https://example.com/" + strings.Repeat("a", 4090)
	tooLongKnowledgeNote := strings.Repeat("a", 2049)
	fiftyOneIDs := make([]string, 51)
	for i := range fiftyOneIDs {
		fiftyOneIDs[i] = fmt.Sprintf("wl-%d", i+1)
	}

	cases := []struct {
		name    string
		argv    []string
		wantSub string
	}{
		{"knowledge ls forbids readState=read", []string{"dq", "knowledge", "ls", "--read-state", "read"}, `严禁传 "read"`},
		{"knowledge ls invalid readState", []string{"dq", "knowledge", "ls", "--read-state", "bogus"}, "9 态枚举"},
		{"knowledge ls limit>100", []string{"dq", "knowledge", "ls", "--limit", "101"}, "1～100"},
		{"knowledge ls offset>10000", []string{"dq", "knowledge", "ls", "--offset", "10001"}, "0～10000"},
		{"knowledge add missing title and link", []string{"dq", "knowledge", "add", "--type", "doc", "--yes"}, "title"},
		{"knowledge add invalid link scheme", []string{"dq", "knowledge", "add", "--type", "doc", "--link", "ftp://example.com", "--yes"}, "http://"},
		{"knowledge add title>1024", []string{"dq", "knowledge", "add", "--type", "doc", "--title", tooLongTitle, "--yes"}, "1024"},
		{"knowledge add link>4096", []string{"dq", "knowledge", "add", "--type", "doc", "--link", tooLongLink, "--yes"}, "4096"},
		{"knowledge add note>2048", []string{"dq", "knowledge", "add", "--type", "doc", "--title", "t", "--note", tooLongKnowledgeNote, "--yes"}, "2048"},
		{"knowledge add forbids readState=read", []string{"dq", "knowledge", "add", "--type", "doc", "--title", "t", "--read-state", "read", "--yes"}, `严禁传 "read"`},
		{"knowledge update delete with field", []string{"dq", "knowledge", "update", "--key", "k1", "--action", "delete", "--note", "x", "--yes"}, "单独提交"},
		{"knowledge update restore with field", []string{"dq", "knowledge", "update", "--key", "k1", "--action", "restore", "--read-state", "opened", "--yes"}, "单独提交"},
		{"knowledge update empty mutation", []string{"dq", "knowledge", "update", "--key", "k1", "--yes"}, "至少需指定"},
		{"knowledge update bad readState", []string{"dq", "knowledge", "update", "--key", "k1", "--read-state", "read", "--yes"}, `严禁传 "read"`},
		{"work ls limit>50", []string{"dq", "work", "ls", "--limit", "51"}, "1～50"},
		{"work ls bad deadline date", []string{"dq", "work", "ls", "--from-deadline-at", "2026/12/21"}, "YYYY-MM-DD"},
		{"work add bad deadline", []string{"dq", "work", "add", "--title", "x", "--deadline", "tomorrow", "--yes"}, "YYYY-MM-DD"},
		{"work update snooze missing snoozeUntil", []string{"dq", "work", "update", "--item-id", "w1", "--action", "snooze", "--yes"}, "--snooze-until"},
		{"work update snoozeUntil without snooze", []string{"dq", "work", "update", "--item-id", "w1", "--action", "done", "--snooze-until", "2026-12-25", "--yes"}, "仅可与 --action snooze"},
		{"work update done with title", []string{"dq", "work", "update", "--item-id", "w1", "--action", "done", "--title", "x", "--yes"}, "单独提交"},
		{"work update empty change", []string{"dq", "work", "update", "--item-id", "w1", "--yes"}, "至少需要指定"},
		{"work update owners conflict", []string{"dq", "work", "update", "--item-id", "w1", "--owners", "me", "--add-owners", "p2", "--yes"}, "互斥"},
		{"work update collaborators conflict", []string{"dq", "work", "update", "--item-id", "w1", "--collaborators", "me", "--clear-collaborators", "--yes"}, "互斥"},
		{"work update negative version", []string{"dq", "work", "update", "--item-id", "w1", "--action", "done", "--expected-edit-version", "-1", "--yes"}, "非负整数"},
		{"work batch-update >50 ids", []string{"dq", "work", "batch-update", "--item-ids", strings.Join(fiftyOneIDs, ","), "--action", "done", "--yes"}, "1～50"},
		{"work batch-update duplicate ids", []string{"dq", "work", "batch-update", "--item-ids", "w1,w1", "--action", "done", "--yes"}, "重复"},
		{"work batch-update snooze missing snoozeUntil", []string{"dq", "work", "batch-update", "--item-ids", "w1,w2", "--action", "snooze", "--yes"}, "--snooze-until"},
		{"work batch-update snoozeUntil without snooze", []string{"dq", "work", "batch-update", "--item-ids", "w1,w2", "--action", "done", "--snooze-until", "2026-12-25", "--yes"}, "仅可与 --action snooze"},
		{"rhythm set missing start/end and reset", []string{"dq", "rhythm", "set", "--yes"}, "必须同时指定"},
		{"rhythm set reset with start", []string{"dq", "rhythm", "set", "--reset", "--start", "09:00", "--yes"}, "互斥"},
		{"rhythm set invalid HH:MM", []string{"dq", "rhythm", "set", "--start", "25:00", "--end", "21:00", "--yes"}, "00:00～23:59"},
		{"rhythm set same start and end", []string{"dq", "rhythm", "set", "--start", "09:00", "--end", "09:00", "--yes"}, "不能相同"},
		{"rhythm set note>200 runes", []string{"dq", "rhythm", "set", "--start", "09:00", "--end", "21:00", "--note", tooLongNote, "--yes"}, "200"},
		{"rhythm set negative version", []string{"dq", "rhythm", "set", "--reset", "--expected-override-version", "-1", "--yes"}, "非负整数"},
		{"memory ls limit>100", []string{"dq", "memory", "ls", "--limit", "101"}, "1～100"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, exit := contextGuidanceRunRoot(t, noSession, tc.argv...)
			if exit != 3 || got["outcome"] != "failure" {
				t.Fatalf("expected validation exit 3, got exit=%d body=%v", exit, got)
			}
			if !strings.Contains(fmt.Sprint(got["error"]), tc.wantSub) {
				t.Fatalf("error %v missing %q", got["error"], tc.wantSub)
			}
		})
	}

	if err := contextDQValidateNoIdentityArgs(map[string]any{"userId": "u1"}); err == nil {
		t.Fatal("expected forbidden identity field error")
	}
}

func TestCrossPlatformCoverageContextDQPaginationEmptyPartialAndErrorRecovery(t *testing.T) {
	t.Run("knowledge ls offset pagination", func(t *testing.T) {
		runtime := contextDQStubRuntime(t, func(string, map[string]any) (transport.ToolCallResult, error) {
			return contextTestResult(t, map[string]any{
				"code": "OK",
				"data": map[string]any{
					"items":      []any{map[string]any{"key": "doc:1", "title": "A"}},
					"hasMore":    true,
					"nextOffset": 10,
					"truncated":  true,
				},
			}), nil
		})
		got, exit := contextGuidanceRunRoot(t, runtime, "dq", "knowledge", "ls", "--limit", "10")
		if exit != 0 || got["outcome"] != "success" {
			t.Fatalf("unexpected result: exit=%d body=%v", exit, got)
		}
		page := got["meta"].(map[string]any)["pagination"].(map[string]any)
		if page["endpoint_exhausted"] != false || page["next_token"] != "10" {
			t.Fatalf("unexpected offset pagination meta: %v", page)
		}
	})

	t.Run("work ls cursor pagination and EMPTY", func(t *testing.T) {
		runtime := contextDQStubRuntime(t, func(_ string, args map[string]any) (transport.ToolCallResult, error) {
			if args["cursor"] == "c2" {
				return contextTestResult(t, map[string]any{"code": "EMPTY", "data": map[string]any{"items": []any{}, "hasMore": false}}), nil
			}
			return contextTestResult(t, map[string]any{
				"code": "OK",
				"data": map[string]any{"items": []any{map[string]any{"itemId": "w1"}}, "hasMore": true, "nextCursor": "c2"},
			}), nil
		})
		p1, exit1 := contextGuidanceRunRoot(t, runtime, "dq", "work", "ls")
		if exit1 != 0 || p1["meta"].(map[string]any)["pagination"].(map[string]any)["next_token"] != "c2" {
			t.Fatalf("unexpected page 1: exit=%d body=%v", exit1, p1)
		}
		p2, exit2 := contextGuidanceRunRoot(t, runtime, "dq", "work", "ls", "--cursor", "c2")
		if exit2 != 0 || p2["outcome"] != "success" || p2["meta"].(map[string]any)["pagination"].(map[string]any)["endpoint_exhausted"] != true {
			t.Fatalf("unexpected empty page 2: exit=%d body=%v", exit2, p2)
		}
	})

	t.Run("tone NEEDS_REVIEW and profile/memory EMPTY are successes", func(t *testing.T) {
		runtime := contextDQStubRuntime(t, func(tool string, _ map[string]any) (transport.ToolCallResult, error) {
			if tool == contextDQToneGetTool {
				return contextTestResult(t, map[string]any{"code": "NEEDS_REVIEW", "data": map[string]any{"content": ""}}), nil
			}
			return contextTestResult(t, map[string]any{"code": "EMPTY", "data": map[string]any{"content": ""}}), nil
		})
		for _, argv := range [][]string{{"dq", "tone", "get"}, {"dq", "profile", "get"}, {"dq", "memory", "get"}} {
			got, exit := contextGuidanceRunRoot(t, runtime, argv...)
			if exit != 0 || got["outcome"] != "success" {
				t.Fatalf("%v should succeed on EMPTY/NEEDS_REVIEW: exit=%d body=%v", argv, exit, got)
			}
		}
	})

	t.Run("work batch-update PARTIAL preserves item-by-item results", func(t *testing.T) {
		runtime := contextDQStubRuntime(t, func(string, map[string]any) (transport.ToolCallResult, error) {
			return contextTestResult(t, map[string]any{
				"code":    "PARTIAL",
				"traceId": "tr-part",
				"data": map[string]any{
					"results": []any{
						map[string]any{"itemId": "w1", "ok": true, "status": "UPDATED"},
						map[string]any{"itemId": "w2", "ok": false, "code": "NOT_FOUND", "message": "item missing"},
					},
				},
			}), nil
		})
		ctx, store := output.WithResultStore(t.Context())
		got, exit := contextGuidanceRunRootWithIO(t, ctx, runtime, io.Discard, "dq", "work", "batch-update", "--item-ids", "w1,w2", "--action", "done", "--yes")
		if code, ok := output.StoredExitCode(store); !ok || code != 7 || exit != 0 || got["outcome"] != "partial_failure" {
			t.Fatalf("expected partial_failure: exit=%d body=%v", exit, got)
		}
		data := got["data"].(map[string]any)
		if len(data["succeeded"].([]any)) != 1 || len(data["failed"].([]any)) != 1 {
			t.Fatalf("expected 1 succeeded and 1 failed entry: %v", data)
		}
	})

	t.Run("work batch-update ALL_FAILED preserves results and trace", func(t *testing.T) {
		runtime := contextDQStubRuntime(t, func(string, map[string]any) (transport.ToolCallResult, error) {
			return contextTestResult(t, map[string]any{
				"code":      "ALL_FAILED",
				"message":   "all items failed",
				"traceId":   "tr-all",
				"requestId": "req-all",
				"data": map[string]any{
					"results": []any{map[string]any{"itemId": "w1", "ok": false, "code": "NOT_FOUND"}},
				},
			}), nil
		})
		got, exit := contextGuidanceRunRoot(t, runtime, "dq", "work", "batch-update", "--item-ids", "w1", "--action", "done", "--yes")
		if exit == 0 || got["outcome"] != "failure" {
			t.Fatalf("expected failure: exit=%d body=%v", exit, got)
		}
		errObj := got["error"].(map[string]any)
		if errObj["upstream_code"] != "ALL_FAILED" || errObj["trace_id"] != "tr-all" {
			t.Fatalf("lost diagnostics: %v", errObj)
		}
		details := errObj["details"].(map[string]any)
		if details["requestId"] != "req-all" || len(details["results"].([]any)) != 1 {
			t.Fatalf("lost per-item results or requestId: %v", details)
		}
	})

	t.Run("ITEM_MERGED guides re-query with mergedInto", func(t *testing.T) {
		runtime := contextDQStubRuntime(t, func(string, map[string]any) (transport.ToolCallResult, error) {
			return contextTestResult(t, map[string]any{
				"code":      "ITEM_MERGED",
				"message":   "merged into newer key",
				"traceId":   "tr-merged",
				"requestId": "req-merged",
				"data":      map[string]any{"mergedInto": "doc:new-key"},
			}), nil
		})
		got, exit := contextGuidanceRunRoot(t, runtime, "dq", "knowledge", "update", "--key", "doc:old", "--read-state", "opened", "--yes")
		if exit == 0 || got["outcome"] != "failure" {
			t.Fatalf("expected failure: exit=%d body=%v", exit, got)
		}
		errObj := got["error"].(map[string]any)
		details := errObj["details"].(map[string]any)
		if errObj["upstream_code"] != "ITEM_MERGED" || errObj["trace_id"] != "tr-merged" || details["mergedInto"] != "doc:new-key" || details["requestId"] != "req-merged" {
			t.Fatalf("lost ITEM_MERGED diagnostics: %v", errObj)
		}
		if !strings.Contains(fmt.Sprint(errObj["hint"]), "mergedInto") || !strings.Contains(fmt.Sprint(errObj["actions"]), "dws ec dq knowledge ls") {
			t.Fatalf("missing ITEM_MERGED recovery guidance: %v", errObj)
		}
	})

	t.Run("OVERRIDE_VERSION_CONFLICT guides rhythm get", func(t *testing.T) {
		runtime := contextDQStubRuntime(t, func(string, map[string]any) (transport.ToolCallResult, error) {
			return contextTestResult(t, map[string]any{
				"code":    "OVERRIDE_VERSION_CONFLICT",
				"message": "version mismatch",
				"traceId": "tr-ovc",
				"data":    map[string]any{"currentOverrideVersion": 5},
			}), nil
		})
		got, exit := contextGuidanceRunRoot(t, runtime, "dq", "rhythm", "set", "--start", "09:30", "--end", "21:00", "--expected-override-version", "4", "--yes")
		if exit == 0 || got["outcome"] != "failure" {
			t.Fatalf("expected failure: exit=%d body=%v", exit, got)
		}
		errObj := got["error"].(map[string]any)
		if errObj["upstream_code"] != "OVERRIDE_VERSION_CONFLICT" || errObj["trace_id"] != "tr-ovc" || !strings.Contains(fmt.Sprint(errObj["actions"]), "dws ec dq rhythm get") {
			t.Fatalf("missing OVERRIDE_VERSION_CONFLICT recovery guidance: %v", errObj)
		}
	})

	t.Run("EDIT_VERSION_CONFLICT guides work get", func(t *testing.T) {
		runtime := contextDQStubRuntime(t, func(string, map[string]any) (transport.ToolCallResult, error) {
			return contextTestResult(t, map[string]any{
				"code":    "EDIT_VERSION_CONFLICT",
				"message": "edit version mismatch",
				"traceId": "tr-evc",
				"data":    map[string]any{"currentEditVersion": 9},
			}), nil
		})
		got, exit := contextGuidanceRunRoot(t, runtime, "dq", "work", "update", "--item-id", "wl-9", "--action", "done", "--expected-edit-version", "8", "--yes")
		if exit == 0 || got["outcome"] != "failure" {
			t.Fatalf("expected failure: exit=%d body=%v", exit, got)
		}
		errObj := got["error"].(map[string]any)
		if errObj["upstream_code"] != "EDIT_VERSION_CONFLICT" || !strings.Contains(fmt.Sprint(errObj["actions"]), "dws ec dq work get --item-id wl-9 --format json") {
			t.Fatalf("missing EDIT_VERSION_CONFLICT recovery guidance: %v", errObj)
		}
	})

	t.Run("401/403 and tool not found recovery", func(t *testing.T) {
		for _, tc := range []struct {
			name       string
			err        error
			wantAction string
		}{
			{
				name:       "auth 401",
				err:        apperrors.NewAuth("HTTP 401 unauthorized", apperrors.WithServerDiag(apperrors.ServerDiagnostics{ServerErrorCode: "UNAUTHORIZED", TraceID: "tr-401"})),
				wantAction: "dws auth status --format json",
			},
			{
				name:       "forbidden 403",
				err:        apperrors.NewAPI("HTTP 403 forbidden", apperrors.WithReason("context_business_error"), apperrors.WithServerDiag(apperrors.ServerDiagnostics{ServerErrorCode: "FORBIDDEN", TraceID: "tr-403"})),
				wantAction: "dws auth status --format json",
			},
			{
				name:       "tool not found",
				err:        apperrors.NewValidation("missing", apperrors.WithReason("published_mcp_tool_not_found")),
				wantAction: "dws mcp published tools 11137 --format json",
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				runtime := contextDQStubRuntime(t, func(string, map[string]any) (transport.ToolCallResult, error) {
					return transport.ToolCallResult{}, tc.err
				})
				got, exit := contextGuidanceRunRoot(t, runtime, "dq", "profile", "get")
				if exit == 0 || got["outcome"] != "failure" {
					t.Fatalf("expected failure: exit=%d body=%v", exit, got)
				}
				errObj := got["error"].(map[string]any)
				if !strings.Contains(fmt.Sprint(errObj["actions"]), tc.wantAction) {
					t.Fatalf("missing expected action %q in %v", tc.wantAction, errObj)
				}
			})
		}
	})
}

func TestCrossPlatformCoverageContextDQHelpAndDiscovery(t *testing.T) {
	ecHelp := executeHelpOutputWithRoot(t, newECTrialTestRoot(), "ec", "--help")
	if !strings.Contains(ecHelp, "dq") || !strings.Contains(ecHelp, "11137") {
		t.Fatalf("dws ec -h must expose dq and 11137 guidance: %s", ecHelp)
	}
	dqHelp := executeHelpOutputWithRoot(t, newECTrialTestRoot(), "ec", "dq", "--help")
	for _, token := range []string{"knowledge", "work", "rhythm", "profile", "tone", "memory", "dws ec memory link", "10780"} {
		if !strings.Contains(dqHelp, token) {
			t.Fatalf("dws ec dq -h missing %q", token)
		}
	}
	memHelp := executeHelpOutputWithRoot(t, newECTrialTestRoot(), "ec", "dq", "memory", "--help")
	if !strings.Contains(memHelp, "dws ec memory link") {
		t.Fatalf("dws ec dq memory -h must distinguish from dws ec memory link: %s", memHelp)
	}
}

func contextDQRunUnconfirmed(t *testing.T, runtime *contextRuntime, argv ...string) error {
	t.Helper()
	root := newRootWithGrayAccess(t.Context(), nil, false, false, false, enrolledECGrayAccess, func(root *cobra.Command) {
		old, _, err := root.Find([]string{"ec"})
		if err != nil {
			t.Fatal(err)
		}
		root.RemoveCommand(old)
		root.AddCommand(newContextCommandWithRuntime(runtime))
	})
	root.SetArgs(append(append([]string{"ec"}, argv...), "--format", "json"))
	root.SetIn(strings.NewReader(""))
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetErr(io.Discard)
	_, err := root.ExecuteC()
	return err
}

func TestCrossPlatformCoverageContextDQBatchUnconfirmed(t *testing.T) {
	success := map[string]any{"itemId": "w1", "ok": true}
	failed := map[string]any{"itemId": "w2", "ok": false, "code": "NOT_FOUND"}
	for _, tc := range []struct {
		name    string
		rows    []any
		partial bool
	}{
		{"no rows", nil, false}, {"all failed", []any{failed}, false}, {"no signal", []any{map[string]any{"itemId": "w1"}}, false},
		{"duplicate", []any{success, failed, failed}, false},
		{"missing", []any{success}, true},
		{"unknown", []any{success, map[string]any{"itemId": "w2", "status": "UNKNOWN"}}, true},
		{"no signal beside success", []any{success, map[string]any{"itemId": "w2"}}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rt := contextDQStubRuntime(t, func(string, map[string]any) (transport.ToolCallResult, error) {
				return contextTestResult(t, map[string]any{"code": "PARTIAL", "traceId": "trace-batch", "data": map[string]any{"results": tc.rows}}), nil
			})
			ctx, store := output.WithResultStore(t.Context())
			got, exit := contextGuidanceRunRootWithIO(t, ctx, rt, io.Discard, "dq", "work", "batch-update", "--item-ids", "w1,w2", "--action", "done", "--yes")
			if tc.partial {
				code, ok := output.StoredExitCode(store)
				if !ok || code != 7 || got["outcome"] != "partial_failure" {
					t.Fatalf("stored=%d, got=%v", code, got)
				}
				data := got["data"].(map[string]any)
				if len(data["succeeded"].([]any)) != 1 || len(data["unknown"].([]any)) != 1 || data["unknown"].([]any)[0].(map[string]any)["id"] != "w2" {
					t.Fatal(got)
				}
			} else if exit != 1 || got["outcome"] != "failure" || got["error"].(map[string]any)["trace_id"] != "trace-batch" {
				t.Fatalf("exit=%d got=%v", exit, got)
			}
		})
	}
}

func TestCrossPlatformCoverageContextDQEmptyUpdates(t *testing.T) {
	for _, args := range [][]string{
		{"dq", "knowledge", "update", "--key", "doc:k", "--title", "  "},
		{"dq", "knowledge", "update", "--key", "doc:k", "--note", "  "},
		{"dq", "work", "update", "--item-id", "w1", "--title", "  "},
		{"dq", "work", "update", "--item-id", "w1", "--summary", "  "},
	} {
		for _, mode := range []string{"--dry-run", "--yes"} {
			rt := contextDQStubRuntime(t, func(string, map[string]any) (transport.ToolCallResult, error) {
				t.Error("sent empty change")
				return transport.ToolCallResult{}, nil
			})
			got, exit := contextGuidanceRunRoot(t, rt, append(args, mode)...)
			if exit != 3 {
				t.Errorf("%v %s exit=%d %v", args, mode, exit, got)
			}
		}
	}
}
