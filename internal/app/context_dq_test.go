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
			name:     "rhythm set same day",
			argv:     []string{"dq", "rhythm", "set", "--start", "10:00", "--end", "19:30", "--note", "白天可打扰", "--expected-override-version", "4"},
			wantTool: contextDQRhythmSetTool,
			wantArgs: map[string]any{"start": "10:00", "end": "19:30", "note": "白天可打扰", "expectedOverrideVersion": 4},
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
		{
			name:     "person resolve omits optional limit and loose",
			argv:     []string{"dq", "person", "resolve", "--query", "怀玉"},
			wantTool: contextDQPersonResolveTool,
			wantArgs: map[string]any{"query": "怀玉"},
		},
		{
			name:     "person resolve explicit loose=false and limit",
			argv:     []string{"dq", "person", "resolve", "--query", "怀玉", "--limit", "3", "--loose=false"},
			wantTool: contextDQPersonResolveTool,
			wantArgs: map[string]any{"query": "怀玉", "limit": 3, "loose": false},
		},
		{
			name:     "person resolve explicit loose=true",
			argv:     []string{"dq", "person", "resolve", "--query", "坏玉", "--limit", "10", "--loose"},
			wantTool: contextDQPersonResolveTool,
			wantArgs: map[string]any{"query": "坏玉", "limit": 10, "loose": true},
		},
		{
			name:     "partner ls omits all optional flags",
			argv:     []string{"dq", "partner", "ls"},
			wantTool: contextDQPartnerListTool,
			wantArgs: map[string]any{},
		},
		{
			name:     "partner ls with explicit false include-completed and filters",
			argv:     []string{"dq", "partner", "ls", "--limit", "5", "--tier", "close,regular", "--include-completed=false", "--items-sort", "updated"},
			wantTool: contextDQPartnerListTool,
			wantArgs: map[string]any{"limit": 5, "tier": "close,regular", "includeCompleted": false, "itemsSort": "updated"},
		},
		{
			name:     "partner ls with include-completed=true",
			argv:     []string{"dq", "partner", "ls", "--include-completed"},
			wantTool: contextDQPartnerListTool,
			wantArgs: map[string]any{"includeCompleted": true},
		},
		{
			name:     "partner get omits optional flags",
			argv:     []string{"dq", "partner", "get", "--person-id", "cc_p_001"},
			wantTool: contextDQPartnerGetTool,
			wantArgs: map[string]any{"ccPersonId": "cc_p_001"},
		},
		{
			name:     "partner get explicit include-items=false and items-offset=0",
			argv:     []string{"dq", "partner", "get", "--person-id", "cc_p_001", "--include-items=false", "--items-limit", "10", "--items-offset", "0", "--items-sort", "closed"},
			wantTool: contextDQPartnerGetTool,
			wantArgs: map[string]any{"ccPersonId": "cc_p_001", "includeItems": false, "itemsLimit": 10, "itemsOffset": 0, "itemsSort": "closed"},
		},
		{
			name:     "partner get explicit include-items=true and positive offset",
			argv:     []string{"dq", "partner", "get", "--person-id", "cc_p_001", "--include-items", "--items-limit", "2", "--items-offset", "4", "--items-sort", "priority"},
			wantTool: contextDQPartnerGetTool,
			wantArgs: map[string]any{"ccPersonId": "cc_p_001", "includeItems": true, "itemsLimit": 2, "itemsOffset": 4, "itemsSort": "priority"},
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
		{"rhythm set same start and end", []string{"dq", "rhythm", "set", "--start", "09:00", "--end", "09:00", "--yes"}, "须早于同日的 --end"},
		{"rhythm set reverse start after end", []string{"dq", "rhythm", "set", "--start", "22:00", "--end", "06:00", "--yes"}, "须早于同日的 --end"},
		{"rhythm set reverse dry-run rejected", []string{"dq", "rhythm", "set", "--start", "22:00", "--end", "06:00", "--dry-run"}, "须早于同日的 --end"},
		{"rhythm set note>200 runes", []string{"dq", "rhythm", "set", "--start", "09:00", "--end", "21:00", "--note", tooLongNote, "--yes"}, "200"},
		{"rhythm set negative version", []string{"dq", "rhythm", "set", "--reset", "--expected-override-version", "-1", "--yes"}, "非负整数"},
		{"memory ls limit>100", []string{"dq", "memory", "ls", "--limit", "101"}, "1～100"},
		{"person resolve query>40 runes", []string{"dq", "person", "resolve", "--query", strings.Repeat("人", 41)}, "1～40"},
		{"person resolve limit<1", []string{"dq", "person", "resolve", "--query", "怀玉", "--limit", "0"}, "1～10"},
		{"person resolve limit>10", []string{"dq", "person", "resolve", "--query", "怀玉", "--limit", "11"}, "1～10"},
		{"partner ls limit<1", []string{"dq", "partner", "ls", "--limit", "0"}, "1～20"},
		{"partner ls limit>20", []string{"dq", "partner", "ls", "--limit", "21"}, "1～20"},
		{"partner ls invalid tier", []string{"dq", "partner", "ls", "--tier", "invalid"}, "close"},
		{"partner ls invalid items-sort closed", []string{"dq", "partner", "ls", "--items-sort", "closed"}, "occurred"},
		{"partner get items-limit<1", []string{"dq", "partner", "get", "--person-id", "cc1", "--items-limit", "0"}, "1～100"},
		{"partner get items-limit>100", []string{"dq", "partner", "get", "--person-id", "cc1", "--items-limit", "101"}, "1～100"},
		{"partner get items-offset<0", []string{"dq", "partner", "get", "--person-id", "cc1", "--items-offset", "-1"}, "非负整数"},
		{"partner get invalid items-sort", []string{"dq", "partner", "get", "--person-id", "cc1", "--items-sort", "bogus"}, "closed"},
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

func TestCrossPlatformCoverageContextDQReusableNumbers(t *testing.T) {
	// Decode into json.Number so the test distinguishes 0 from 0.0 in the CLI output.
	for _, tc := range []struct {
		path  string
		data  string
		field string
		want  string
	}{
		{"work ls", `{"items":[{"editVersion":3.0}]}`, "editVersion", "3"},
		{"work get --item-id wl-1", `{"editVersion":0.0}`, "editVersion", "0"},
		{"rhythm get", `{"overrideVersion":2.00}`, "overrideVersion", "2"},
		{"knowledge ls", `{"items":[],"hasMore":true,"nextOffset":10.0}`, "nextOffset", "10"},
	} {
		t.Run(tc.path, func(t *testing.T) {
			runtime := contextDQStubRuntime(t, func(string, map[string]any) (transport.ToolCallResult, error) {
				return contextTestResult(t, map[string]any{"code": "OK", "data": json.RawMessage(tc.data)}), nil
			})
			text, exit := contextGuidanceRunRootText(t, t.Context(), runtime, io.Discard, strings.Fields("dq "+tc.path+" --format json")...)
			if exit != 0 {
				t.Fatalf("exit=%d body=%s", exit, text)
			}
			var envelope map[string]any
			decoder := json.NewDecoder(strings.NewReader(text))
			decoder.UseNumber()
			if err := decoder.Decode(&envelope); err != nil {
				t.Fatal(err)
			}
			data := contextDQDataMap(envelope["data"].(map[string]any))
			if tc.path == "work ls" {
				data = data["items"].([]any)[0].(map[string]any)
			}
			if got := data[tc.field]; got != json.Number(tc.want) {
				t.Fatalf("%s = %#v, want integer %s", tc.field, got, tc.want)
			}
		})
	}
}

func TestCrossPlatformCoverageContextDQBatchVersionPrecision(t *testing.T) {
	row := map[string]any{"editVersion": json.Number("9007199254740993.0"), "score": json.Number("1.0")}
	data := map[string]any{"results": []any{row}, "overrideVersion": "2.0"}
	contextDQNormalizeNumbers(data)
	if row["editVersion"] != json.Number("9007199254740993") || row["score"] != json.Number("1.0") || data["overrideVersion"] != "2.0" {
		t.Fatalf("unexpected numeric conversion: %v", data)
	}
}

func TestCrossPlatformCoverageContextDQKnowledgeOffset(t *testing.T) {
	runtime := contextDQStubRuntime(t, func(_ string, args map[string]any) (transport.ToolCallResult, error) {
		if offset, ok := args["offset"]; ok {
			if offset != 1 {
				t.Fatalf("unexpected offset: %v", offset)
			}
			return contextTestResult(t, map[string]any{"code": "OK", "data": map[string]any{
				"items": []any{map[string]any{"key": "doc:2"}}, "hasMore": false, "nextOffset": json.Number("2.0"),
			}}), nil
		}
		return contextTestResult(t, map[string]any{"code": "OK", "data": map[string]any{
			"items": []any{map[string]any{"key": "doc:1"}}, "hasMore": true, "nextOffset": json.Number("1.0"),
		}}), nil
	})
	page := func(args ...string) map[string]any {
		t.Helper()
		got, exit := contextGuidanceRunRoot(t, runtime, append([]string{"dq", "knowledge", "ls", "--limit", "1"}, args...)...)
		if exit != 0 {
			t.Fatalf("knowledge ls exit=%d body=%v", exit, got)
		}
		return got["meta"].(map[string]any)["pagination"].(map[string]any)
	}
	first := page()
	if first["endpoint_exhausted"] != false || first["next_token"] != "1" {
		t.Fatalf("unexpected first page: %v", first)
	}
	last := page("--offset", first["next_token"].(string))
	if last["endpoint_exhausted"] != true || last["next_token"] != nil {
		t.Fatalf("unexpected last page: %v", last)
	}

	for _, tc := range []struct {
		offset any
		want   string
	}{
		{json.Number("3.00"), "3"},
		{json.Number("3.0000000000000001"), ""},
		{json.Number("-1.0"), ""},
		{nil, ""},
	} {
		data := map[string]any{"truncated": true, "nextOffset": tc.offset}
		contextDQNormalizeNumbers(data)
		meta := contextDQListMeta(data, true)
		if meta.Pagination.EndpointExhausted || meta.Pagination.NextToken != tc.want {
			t.Errorf("truncated page with nextOffset=%v: %+v", tc.offset, meta.Pagination)
		}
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
	for _, token := range []string{"knowledge", "work", "rhythm", "profile", "tone", "memory", "person", "partner", "dws ec memory link", "10780"} {
		if !strings.Contains(dqHelp, token) {
			t.Fatalf("dws ec dq -h missing %q", token)
		}
	}
	for _, tc := range []struct {
		args   []string
		tokens []string
	}{
		{[]string{"ec", "dq", "person", "--help"}, []string{"resolve", "partner ls"}},
		{[]string{"ec", "dq", "person", "resolve", "--help"}, []string{"--query", "--limit", "--loose", "userId", "ccPersonId"}},
		{[]string{"ec", "dq", "partner", "--help"}, []string{"ls", "get", "ccPersonId", "person resolve"}},
		{[]string{"ec", "dq", "partner", "ls", "--help"}, []string{"--limit", "--tier", "--include-completed", "--items-sort", "ccPersonId", "person resolve"}},
		{[]string{"ec", "dq", "partner", "get", "--help"}, []string{"--person-id", "--include-items", "--items-limit", "--items-offset", "--items-sort", "ccPersonId", "partner ls"}},
	} {
		help := executeHelpOutputWithRoot(t, newECTrialTestRoot(), tc.args...)
		for _, tok := range tc.tokens {
			if !strings.Contains(help, tok) {
				t.Fatalf("%v missing %q in help:\n%s", tc.args, tok, help)
			}
		}
	}
	for _, args := range [][]string{{"ec", "dq", "rhythm", "--help"}, {"ec", "dq", "rhythm", "set", "--help"}} {
		help := executeHelpOutputWithRoot(t, newECTrialTestRoot(), args...)
		if !strings.Contains(help, "同日") || !strings.Contains(help, "早于") || strings.Contains(help, "支持跨午夜") {
			t.Fatalf("%v must describe the same-day active hours constraint: %s", args, help)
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

func TestCrossPlatformCoverageContextDQAll18ToolsRegistered(t *testing.T) {
	wantTools := []string{
		contextDQKnowledgeListTool, contextDQKnowledgeGetTool, contextDQKnowledgeAddTool, contextDQKnowledgeUpdateTool,
		contextDQWorkListTool, contextDQWorkGetTool, contextDQWorkAddTool, contextDQWorkUpdateTool, contextDQWorkBatchUpdateTool,
		contextDQRhythmGetTool, contextDQRhythmSetTool, contextDQProfileGetTool, contextDQToneGetTool,
		contextDQMemoryListTool, contextDQMemoryGetTool,
		contextDQPersonResolveTool, contextDQPartnerListTool, contextDQPartnerGetTool,
	}
	if len(wantTools) != 18 {
		t.Fatalf("expected 18 DQ tools, got %d", len(wantTools))
	}
	for _, tool := range wantTools {
		if !isContextDQTool(tool) {
			t.Errorf("isContextDQTool(%q) = false, want true", tool)
		}
	}
	if isContextDQTool("submit_ask_answer") {
		t.Error("draft tool submit_ask_answer must not be registered")
	}
}

func TestCrossPlatformCoverageContextDQPersonAndPartnerBehaviorAndRendering(t *testing.T) {
	t.Run("person resolve unique, ambiguous, empty, and table rendering", func(t *testing.T) {
		for _, tc := range []struct {
			name        string
			payload     map[string]any
			wantCount   float64
			wantStrings []string
		}{
			{
				name: "unique hit",
				payload: map[string]any{
					"code": "OK",
					"data": map[string]any{
						"status":         "unique",
						"needConfirm":    false,
						"bestWriteToken": "user:547857",
						"candidates": []any{
							map[string]any{
								"displayName": "怀玉", "realName": "笛怀玉", "dept": "技术平台",
								"writeToken": "user:547857",
								"ids":        map[string]any{"userId": "547857", "dingtalkUid": "uid-547857"},
								"match":      map[string]any{"type": "given"},
								"reason":     "名匹配",
							},
						},
					},
				},
				wantCount:   1,
				wantStrings: []string{"unique", "user:547857", "userId=547857", "dingtalkUid=uid-547857", "名匹配"},
			},
			{
				name: "ambiguous hit",
				payload: map[string]any{
					"code": "OK",
					"data": map[string]any{
						"status":            "ambiguous",
						"needConfirm":       true,
						"hasMoreCandidates": true,
						"suggestedQuestion": "请问您指的是哪位同事？",
						"candidates": []any{
							map[string]any{"displayName": "张一", "writeToken": "user:101", "ids": map[string]any{"userId": "101"}},
							map[string]any{"displayName": "张二", "writeToken": "user:102", "ids": map[string]any{"userId": "102"}},
						},
					},
				},
				wantCount:   2,
				wantStrings: []string{"ambiguous", "需用户确认", "仍有更多候选", "请问您指的是哪位同事", "禁止猜测"},
			},
			{
				name: "empty none hit",
				payload: map[string]any{
					"code": "OK",
					"data": map[string]any{
						"status":            "none",
						"needConfirm":       true,
						"suggestedQuestion": "未找到该同事",
						"candidates":        []any{},
					},
				},
				wantCount:   0,
				wantStrings: []string{"none", "--loose", "禁止猜测"},
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				rt := contextDQStubRuntime(t, func(string, map[string]any) (transport.ToolCallResult, error) {
					return contextTestResult(t, tc.payload), nil
				})
				got, exit := contextGuidanceRunRoot(t, rt, "dq", "person", "resolve", "--query", "怀玉")
				if exit != 0 || got["outcome"] != "success" {
					t.Fatalf("json exit=%d body=%v", exit, got)
				}
				if got["meta"].(map[string]any)["count"] != tc.wantCount {
					t.Fatalf("count=%v want %v", got["meta"], tc.wantCount)
				}
				tableText, exit := contextGuidanceRunRootText(t, t.Context(), rt, io.Discard, "dq", "person", "resolve", "--query", "怀玉", "--format", "table")
				if exit != 0 {
					t.Fatalf("table exit=%d text=%s", exit, tableText)
				}
				for _, want := range tc.wantStrings {
					if !strings.Contains(tableText, want) {
						t.Errorf("table output missing %q:\n%s", want, tableText)
					}
				}
			})
		}
	})

	t.Run("partner ls empty and non-empty table rendering", func(t *testing.T) {
		emptyRT := contextDQStubRuntime(t, func(string, map[string]any) (transport.ToolCallResult, error) {
			return contextTestResult(t, map[string]any{
				"code":    "OK",
				"message": "当前暂无工作伙伴",
				"data":    map[string]any{"partners": []any{}, "returnedPartners": 0, "returnedItems": 0},
			}), nil
		})
		tableEmpty, exit := contextGuidanceRunRootText(t, t.Context(), emptyRT, io.Discard, "dq", "partner", "ls", "--format", "table")
		if exit != 0 || !strings.Contains(tableEmpty, "当前暂无工作伙伴") || !strings.Contains(tableEmpty, "dws ec dq person resolve") {
			t.Fatalf("empty partner ls table failed: exit=%d text=%s", exit, tableEmpty)
		}

		nonEmptyRT := contextDQStubRuntime(t, func(string, map[string]any) (transport.ToolCallResult, error) {
			return contextTestResult(t, map[string]any{
				"code":    "OK",
				"message": "返回 1 位重点工作伙伴",
				"data": map[string]any{
					"partners": []any{
						map[string]any{
							"ccPersonId": "cc_p_987654", "displayName": "合作同事A", "dept": "工程部", "tier": "close",
							"lastInteractionAt": "2026-12-24T10:00:00Z", "itemsTotal": json.Number("3.0"),
							"items": []any{map[string]any{"itemId": "wl-1", "title": "联调接口", "status": "open", "priority": "P1"}},
						},
					},
				},
			}), nil
		})
		tableNonEmpty, exit := contextGuidanceRunRootText(t, t.Context(), nonEmptyRT, io.Discard, "dq", "partner", "ls", "--limit", "5", "--format", "table")
		for _, want := range []string{"ccPersonId=cc_p_987654", "close", "联调接口", "dws ec dq partner get"} {
			if exit != 0 || !strings.Contains(tableNonEmpty, want) {
				t.Fatalf("non-empty partner ls missing %q (exit=%d):\n%s", want, exit, tableNonEmpty)
			}
		}
	})

	t.Run("partner get pagination, include-items=false, table rendering, and 404 recovery", func(t *testing.T) {
		rt := contextDQStubRuntime(t, func(_ string, args map[string]any) (transport.ToolCallResult, error) {
			if args["ccPersonId"] == "missing_cc" {
				return contextTestResult(t, map[string]any{"httpStatus": json.Number("404.0"), "data": map[string]any{}}), nil
			}
			if args["ccPersonId"] == "err_401" {
				return contextTestResult(t, map[string]any{"httpStatus": json.Number("401.0"), "data": map[string]any{}}), nil
			}
			if inc, ok := args["includeItems"].(bool); ok && !inc {
				return contextTestResult(t, map[string]any{
					"httpStatus": json.Number("200.0"),
					"data": map[string]any{
						"workPartner":  map[string]any{"ccPersonId": "cc_p_001", "displayName": "合作同事A", "tier": "close", "dimensions": map[string]any{"dmActiveDays": json.Number("3.0"), "sharedWorkItems": json.Number("5.0")}},
						"collaborator": map[string]any{"ccPersonId": "cc_p_001", "realName": "张某", "relationshipSummary": "同组核心协作人"},
						"items":        []any{},
					},
				}), nil
			}
			offset, _ := contextDQWholeInt(args["itemsOffset"])
			var pageItems []any
			switch offset {
			case 0:
				pageItems = []any{
					map[string]any{"itemId": "item-1", "title": "事项一", "status": "open", "priority": "P0"},
					map[string]any{"itemId": "item-2", "title": "事项二", "status": "in_progress", "priority": "P1"},
				}
			case 2:
				pageItems = []any{
					map[string]any{"itemId": "item-3", "title": "事项三", "status": "done", "priority": "P2"},
				}
			}
			return contextTestResult(t, map[string]any{
				"httpStatus": json.Number("200.0"),
				"data": map[string]any{
					"workPartner":  map[string]any{"ccPersonId": "cc_p_001", "displayName": "合作同事A", "dept": "工程部", "tier": "close", "lastInteractionAt": "2026-12-24T12:00:00Z", "dimensions": map[string]any{"dmActiveDays": json.Number("3.0"), "sharedWorkItems": json.Number("3.0")}},
					"collaborator": map[string]any{"ccPersonId": "cc_p_001", "realName": "张某", "relationshipSummary": "同组核心协作人"},
					"items":        pageItems,
				},
			}), nil
		})

		// Page 1 (full page of 2 -> hasMore=true, next_token="2")
		p1, exit := contextGuidanceRunRoot(t, rt, "dq", "partner", "get", "--person-id", "cc_p_001", "--include-items", "--items-limit", "2", "--items-offset", "0")
		if exit != 0 || p1["outcome"] != "success" {
			t.Fatalf("p1 failed: exit=%d body=%v", exit, p1)
		}
		pg1 := p1["meta"].(map[string]any)["pagination"].(map[string]any)
		if pg1["endpoint_exhausted"] != false || pg1["next_token"] != "2" {
			t.Fatalf("unexpected p1 pagination: %v", pg1)
		}

		// Page 2 (short page of 1 < 2 -> endpoint_exhausted=true, no next_token)
		p2, exit := contextGuidanceRunRoot(t, rt, "dq", "partner", "get", "--person-id", "cc_p_001", "--include-items", "--items-limit", "2", "--items-offset", pg1["next_token"].(string))
		if exit != 0 || p2["outcome"] != "success" {
			t.Fatalf("p2 failed: exit=%d body=%v", exit, p2)
		}
		pg2 := p2["meta"].(map[string]any)["pagination"].(map[string]any)
		if pg2["endpoint_exhausted"] != true || pg2["next_token"] != nil {
			t.Fatalf("unexpected p2 pagination: %v", pg2)
		}

		// include-items=false -> endpoint_exhausted=true, count=0
		noItems, exit := contextGuidanceRunRoot(t, rt, "dq", "partner", "get", "--person-id", "cc_p_001", "--include-items=false")
		if exit != 0 || noItems["meta"].(map[string]any)["count"] != float64(0) || noItems["meta"].(map[string]any)["pagination"].(map[string]any)["endpoint_exhausted"] != true {
			t.Fatalf("include-items=false unexpected: exit=%d body=%v", exit, noItems)
		}

		// Table output renders interactions, collaborator summary, and items untruncated
		tableText, exit := contextGuidanceRunRootText(t, t.Context(), rt, io.Discard, "dq", "partner", "get", "--person-id", "cc_p_001", "--include-items", "--items-limit", "2", "--items-offset", "0", "--format", "table")
		for _, want := range []string{"ccPersonId=cc_p_001", "同组核心协作人", "单聊活跃天=3", "事项一", "item-1", "事项二", "item-2"} {
			if exit != 0 || !strings.Contains(tableText, want) {
				t.Fatalf("partner get table missing %q (exit=%d):\n%s", want, exit, tableText)
			}
		}

		// HTTP 404 -> structured NOT_FOUND error guiding to partner ls
		err404, exit := contextGuidanceRunRoot(t, rt, "dq", "partner", "get", "--person-id", "missing_cc")
		if exit == 0 || err404["outcome"] != "failure" {
			t.Fatalf("expected 404 failure: exit=%d body=%v", exit, err404)
		}
		e404 := err404["error"].(map[string]any)
		if e404["upstream_code"] != "NOT_FOUND" || !strings.Contains(fmt.Sprint(e404["actions"]), "dws ec dq partner ls --format json") {
			t.Fatalf("unexpected 404 recovery: %v", e404)
		}

		// HTTP 401 -> auth error guiding to auth status
		err401, exit := contextGuidanceRunRoot(t, rt, "dq", "partner", "get", "--person-id", "err_401")
		if exit != 2 || err401["error"].(map[string]any)["type"] != "auth" {
			t.Fatalf("expected auth exit 2 for httpStatus 401: exit=%d body=%v", exit, err401)
		}
	})

	t.Run("partner ls JSON envelope chains data.data.partners[].ccPersonId directly to partner get", func(t *testing.T) {
		var seenGetPersonID string
		rt := contextDQStubRuntime(t, func(tool string, args map[string]any) (transport.ToolCallResult, error) {
			switch tool {
			case contextDQPartnerListTool:
				return contextTestResult(t, map[string]any{
					"code":    "OK",
					"message": "返回 1 位重点工作伙伴",
					"data": map[string]any{
						"partners": []any{
							map[string]any{"ccPersonId": "cc_chain_12345", "displayName": "核心搭档", "tier": "close"},
						},
						"returnedPartners": 1,
						"truncated":        false,
					},
				}), nil
			case contextDQPartnerGetTool:
				seenGetPersonID = stringMapValue(args, "ccPersonId")
				return contextTestResult(t, map[string]any{
					"code": "OK",
					"data": map[string]any{
						"workPartner": map[string]any{"ccPersonId": seenGetPersonID, "displayName": "核心搭档", "tier": "close"},
						"items":       []any{},
					},
				}), nil
			default:
				t.Fatalf("unexpected tool %s", tool)
				return transport.ToolCallResult{}, nil
			}
		})

		lsOut, exit := contextGuidanceRunRoot(t, rt, "dq", "partner", "ls", "--limit", "5")
		if exit != 0 || lsOut["outcome"] != "success" {
			t.Fatalf("partner ls failed: exit=%d body=%v", exit, lsOut)
		}
		outerData := lsOut["data"].(map[string]any)
		innerData := outerData["data"].(map[string]any)
		partners := innerData["partners"].([]any)
		ccPersonID := partners[0].(map[string]any)["ccPersonId"].(string)
		if ccPersonID != "cc_chain_12345" {
			t.Fatalf("unexpected ccPersonId at data.data.partners[0].ccPersonId: %q", ccPersonID)
		}

		getOut, exit := contextGuidanceRunRoot(t, rt, "dq", "partner", "get", "--person-id", ccPersonID, "--include-items=false")
		if exit != 0 || getOut["outcome"] != "success" || seenGetPersonID != "cc_chain_12345" {
			t.Fatalf("partner get chain failed: exit=%d seen=%q body=%v", exit, seenGetPersonID, getOut)
		}

		// Verify Schema exposes nested data.partners[].ccPersonId for ls and detail fields (not partners) for get.
		for _, compact := range []bool{true, false} {
			lsArgs := []string{"--cli-path", "ec dq partner ls"}
			getArgs := []string{"--cli-path", "ec dq partner get"}
			if compact {
				lsArgs = append(lsArgs, "--compact")
				getArgs = append(getArgs, "--compact")
			}
			lsLeaf := executeSchemaQueryWithRoot(t, newECTrialTestRoot(), lsArgs...)
			lsInner := lsLeaf["result"].(map[string]any)["data_schema"].(map[string]any)["properties"].(map[string]any)["data"].(map[string]any)["properties"].(map[string]any)
			if lsInner["partners"] == nil {
				t.Fatalf("compact=%t partner ls schema missing data.properties.partners: %#v", compact, lsInner)
			}
			getLeaf := executeSchemaQueryWithRoot(t, newECTrialTestRoot(), getArgs...)
			getInner := getLeaf["result"].(map[string]any)["data_schema"].(map[string]any)["properties"].(map[string]any)["data"].(map[string]any)["properties"].(map[string]any)
			if getInner["partners"] != nil {
				t.Fatalf("compact=%t partner get schema must not declare partners list: %#v", compact, getInner)
			}
			getData := getOut["data"].(map[string]any)["data"].(map[string]any)
			for _, field := range []string{"workPartner", "items"} {
				if getInner[field] == nil || getData[field] == nil {
					t.Fatalf("compact=%t partner get schema/payload mismatch for %q: schema=%#v data=%#v", compact, field, getInner, getData)
				}
			}
		}
		root := newECTrialTestRoot()
		for _, path := range []string{"ec dq partner ls", "ec dq partner get"} {
			cmd := exactCommandForTest(root, path)
			if cmd == nil || !strings.Contains(cmd.Long, "data.data.partners[].ccPersonId") {
				t.Fatalf("%s help missing data.data.partners[].ccPersonId", path)
			}
		}
	})

	t.Run("partner get rejects inconsistent pagination offsets with upstream diagnostics", func(t *testing.T) {
		for _, tc := range []struct {
			name    string
			argv    []string
			payload map[string]any
		}{
			{
				name: "itemsHasMore true missing itemsNextOffset",
				argv: []string{"dq", "partner", "get", "--person-id", "cc_p_001", "--include-items", "--items-offset", "0"},
				payload: map[string]any{
					"code":    "OK",
					"traceId": "tr-dq-missing-offset",
					"data": map[string]any{
						"workPartner":  map[string]any{"ccPersonId": "cc_p_001"},
						"items":        []any{map[string]any{"itemId": "item-1"}},
						"itemsHasMore": true,
					},
				},
			},
			{
				name: "itemsHasMore true invalid itemsNextOffset",
				argv: []string{"dq", "partner", "get", "--person-id", "cc_p_001", "--include-items", "--items-offset", "0"},
				payload: map[string]any{
					"code":    "OK",
					"traceId": "tr-dq-invalid-offset",
					"data": map[string]any{
						"workPartner":     map[string]any{"ccPersonId": "cc_p_001"},
						"items":           []any{map[string]any{"itemId": "item-1"}},
						"itemsHasMore":    true,
						"itemsNextOffset": "not-an-int",
					},
				},
			},
			{
				name: "itemsHasMore true non-advancing equal offset",
				argv: []string{"dq", "partner", "get", "--person-id", "cc_p_001", "--include-items", "--items-offset", "10"},
				payload: map[string]any{
					"code":    "OK",
					"traceId": "tr-dq-stalled-offset",
					"data": map[string]any{
						"workPartner":     map[string]any{"ccPersonId": "cc_p_001"},
						"items":           []any{map[string]any{"itemId": "item-1"}},
						"itemsHasMore":    true,
						"itemsNextOffset": json.Number("10.0"),
					},
				},
			},
			{
				name: "itemsHasMore true backwards offset",
				argv: []string{"dq", "partner", "get", "--person-id", "cc_p_001", "--include-items", "--items-offset", "10"},
				payload: map[string]any{
					"code":    "OK",
					"traceId": "tr-dq-backward-offset",
					"data": map[string]any{
						"workPartner":     map[string]any{"ccPersonId": "cc_p_001"},
						"items":           []any{map[string]any{"itemId": "item-1"}},
						"itemsHasMore":    true,
						"itemsNextOffset": 5,
					},
				},
			},
			{
				name: "itemsHasMore wrong type",
				argv: []string{"dq", "partner", "get", "--person-id", "cc_p_001", "--include-items"},
				payload: map[string]any{
					"code":    "OK",
					"traceId": "tr-dq-bad-hasmore",
					"data": map[string]any{
						"workPartner":  map[string]any{"ccPersonId": "cc_p_001"},
						"items":        []any{map[string]any{"itemId": "item-1"}},
						"itemsHasMore": "true",
					},
				},
			},
			{
				name: "itemsHasMore true with missing items collection",
				argv: []string{"dq", "partner", "get", "--person-id", "cc_p_001", "--include-items", "--items-offset", "0"},
				payload: map[string]any{
					"code":    "OK",
					"traceId": "tr-dq-missing-items",
					"data": map[string]any{
						"workPartner":     map[string]any{"ccPersonId": "cc_p_001"},
						"itemsHasMore":    true,
						"itemsNextOffset": 10,
					},
				},
			},
			{
				name: "itemsHasMore true with non-array items",
				argv: []string{"dq", "partner", "get", "--person-id", "cc_p_001", "--include-items", "--items-offset", "0"},
				payload: map[string]any{
					"code":    "OK",
					"traceId": "tr-dq-bad-items-type",
					"data": map[string]any{
						"workPartner":     map[string]any{"ccPersonId": "cc_p_001"},
						"items":           "not-a-slice",
						"itemsHasMore":    true,
						"itemsNextOffset": 10,
					},
				},
			},
			{
				name: "hasMore true with non-array workItems alias",
				argv: []string{"dq", "partner", "get", "--person-id", "cc_p_001", "--items-offset", "0"},
				payload: map[string]any{
					"code":    "OK",
					"traceId": "tr-dq-bad-workitems-type",
					"data": map[string]any{
						"workPartner": map[string]any{"ccPersonId": "cc_p_001"},
						"workItems":   map[string]any{"itemId": "w1"},
						"hasMore":     true,
						"nextOffset":  10,
					},
				},
			},
			{
				name: "non-null malformed items even without hasMore",
				argv: []string{"dq", "partner", "get", "--person-id", "cc_p_001"},
				payload: map[string]any{
					"code":    "OK",
					"traceId": "tr-dq-malformed-items",
					"data": map[string]any{
						"workPartner": map[string]any{"ccPersonId": "cc_p_001"},
						"items":       map[string]any{"bad": true},
					},
				},
			},
			{
				name: "empty items with itemsHasMore true and non-advancing offset",
				argv: []string{"dq", "partner", "get", "--person-id", "cc_p_001", "--items-offset", "0"},
				payload: map[string]any{
					"code":    "OK",
					"traceId": "tr-dq-empty-stalled",
					"data": map[string]any{
						"workPartner":     map[string]any{"ccPersonId": "cc_p_001"},
						"items":           []any{},
						"itemsHasMore":    true,
						"itemsNextOffset": 0,
					},
				},
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				rt := contextDQStubRuntime(t, func(string, map[string]any) (transport.ToolCallResult, error) {
					return contextTestResult(t, tc.payload), nil
				})
				got, exit := contextGuidanceRunRoot(t, rt, tc.argv...)
				if exit != 1 || got["outcome"] != "failure" {
					t.Fatalf("expected failure exit 1, got exit=%d body=%#v", exit, got)
				}
				errObj := got["error"].(map[string]any)
				details := errObj["details"].(map[string]any)
				if errObj["subtype"] != "pagination_inconsistent" || errObj["trace_id"] != tc.payload["traceId"] || details["mcp_tool"] != contextDQPartnerGetTool {
					t.Fatalf("missing pagination_inconsistent or upstream diag: %#v", errObj)
				}
			})
		}

		// Positive cases: advancing itemsNextOffset, workItems alias with null items, disabled items, omitted pagination, empty items.
		for _, tc := range []struct {
			name       string
			argv       []string
			payload    map[string]any
			wantHasPag bool
			wantExh    bool
			wantNext   any
			wantCount  float64
		}{
			{
				name: "valid advancing itemsNextOffset",
				argv: []string{"dq", "partner", "get", "--person-id", "cc_p_001", "--include-items", "--items-offset", "10"},
				payload: map[string]any{
					"code": "OK",
					"data": map[string]any{
						"workPartner":     map[string]any{"ccPersonId": "cc_p_001"},
						"items":           []any{map[string]any{"itemId": "item-1"}},
						"itemsHasMore":    true,
						"itemsNextOffset": json.Number("20.0"),
					},
				},
				wantHasPag: true, wantExh: false, wantNext: "20", wantCount: 1,
			},
			{
				name: "workItems alias with null items and advancing nextOffset",
				argv: []string{"dq", "partner", "get", "--person-id", "cc_p_001", "--items-offset", "5"},
				payload: map[string]any{
					"code": "OK",
					"data": map[string]any{
						"workPartner": map[string]any{"ccPersonId": "cc_p_001"},
						"items":       nil,
						"workItems":   []any{map[string]any{"itemId": "w-1"}},
						"hasMore":     true,
						"nextOffset":  15,
					},
				},
				wantHasPag: true, wantExh: false, wantNext: "15", wantCount: 1,
			},
			{
				name: "include-items false with omitted items succeeds without pagination",
				argv: []string{"dq", "partner", "get", "--person-id", "cc_p_001", "--include-items=false"},
				payload: map[string]any{
					"code": "OK",
					"data": map[string]any{
						"workPartner":  map[string]any{"ccPersonId": "cc_p_001"},
						"itemsHasMore": true,
					},
				},
				wantHasPag: false,
			},
			{
				name: "omitted items and no pagination declaration succeeds",
				argv: []string{"dq", "partner", "get", "--person-id", "cc_p_001"},
				payload: map[string]any{
					"code": "OK",
					"data": map[string]any{
						"workPartner": map[string]any{"ccPersonId": "cc_p_001"},
					},
				},
				wantHasPag: false,
			},
			{
				name: "empty items slice without pagination declaration is exhausted",
				argv: []string{"dq", "partner", "get", "--person-id", "cc_p_001"},
				payload: map[string]any{
					"code": "OK",
					"data": map[string]any{
						"workPartner": map[string]any{"ccPersonId": "cc_p_001"},
						"items":       []any{},
					},
				},
				wantHasPag: true, wantExh: true, wantNext: nil, wantCount: 0,
			},
			{
				name: "empty items slice with explicit itemsHasMore true and advancing offset",
				argv: []string{"dq", "partner", "get", "--person-id", "cc_p_001", "--items-offset", "0"},
				payload: map[string]any{
					"code": "OK",
					"data": map[string]any{
						"workPartner":     map[string]any{"ccPersonId": "cc_p_001"},
						"items":           []any{},
						"itemsHasMore":    true,
						"itemsNextOffset": 10,
					},
				},
				wantHasPag: true, wantExh: false, wantNext: "10", wantCount: 0,
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				rt := contextDQStubRuntime(t, func(string, map[string]any) (transport.ToolCallResult, error) {
					return contextTestResult(t, tc.payload), nil
				})
				gotOK, exitOK := contextGuidanceRunRoot(t, rt, tc.argv...)
				if exitOK != 0 || gotOK["outcome"] != "success" {
					t.Fatalf("expected success: exit=%d body=%#v", exitOK, gotOK)
				}
				meta, _ := gotOK["meta"].(map[string]any)
				if !tc.wantHasPag {
					if meta != nil && meta["pagination"] != nil {
						t.Fatalf("expected no pagination meta, got %#v", meta)
					}
					return
				}
				pg := meta["pagination"].(map[string]any)
				if pg["endpoint_exhausted"] != tc.wantExh || pg["next_token"] != tc.wantNext || meta["count"] != tc.wantCount {
					t.Fatalf("unexpected pagination meta: meta=%#v", meta)
				}
				if tc.wantCount > 0 && pg["items"] != tc.wantCount {
					t.Fatalf("expected pagination.items=%v, got %#v", tc.wantCount, pg)
				}
			})
		}
	})
}
