// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package app

import (
	"context"
	"io"
	"reflect"
	"strings"
	"testing"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/transport"
)

func TestCrossPlatformCoverageContextTenantReachesScopeReadsAndWrites(t *testing.T) {
	const id = "cs-tenant-test"
	const nodeID = "dxXB52LJqnbKeGoNI2Dx5wxp8qjMp697"
	type tenantCase struct {
		name   string
		args   []string
		tools  []string
		tenant string
		fail   bool
	}
	cases := []tenantCase{
		{"archive personal", []string{"archive", "--archived=true", "--space-type", "PERSONAL"}, []string{"context_set_metadata_get", "context_set_archive_update"}, "pc", false},
		{"archive enterprise", []string{"archive", "--archived=true", "--space-type", "ENTERPRISE"}, []string{"context_set_metadata_get", "context_set_archive_update"}, "ek", false},
		{"refresh team", []string{"refresh", "--mode", "full", "--space-type", "TEAM"}, []string{"context_set_metadata_get", "context_set_refresh_full"}, "ec", false},
		{"refresh legacy", []string{"refresh", "--mode", "incremental"}, []string{"context_set_metadata_get", "context_set_refresh_incremental"}, "", false},
		{"refresh source", []string{"source", "refresh", "--source-id", "source-a", "--space-type", "PERSONAL"}, []string{contextSourceChangeRefreshTool}, "pc", false},
		{"remove invalid source", []string{"source", "rm", "--source-id", "source-a", "--space-type", "PERSONAL"}, []string{"context_set_metadata_get", contextSourceRemoveTool}, "pc", false},
		{"remove space", []string{"rm", "--space-type", "PERSONAL"}, []string{"context_set_delete"}, "pc", false},
		{"read access", []string{"acl", "get", "--space-type", "PERSONAL"}, []string{contextACLGetTool}, "pc", false},
		{"write access", []string{"acl", "set", "--enabled=true", "--space-type", "TEAM"}, []string{contextACLGetTool, contextACLOrgTool}, "ec", false},
		{"read wiki", []string{"read", "--page-id", "page-a"}, []string{contextWikiPageTool}, "", false},
		{"unsupported wiki view", []string{"read", "--page-id", "page-a", "--view", "edit", "--space-type", "PERSONAL"}, nil, "pc", true},
		{"scoped search", []string{"search", "--query", "检索问题"}, []string{contextAskTool}, "", false},
		{"add document", []string{"add-resource", "--source", "https://alidocs.dingtalk.com/i/nodes/" + nodeID, "--space-type", "PERSONAL"}, []string{"context_set_metadata_get", contextCompleteAddTool}, "pc", false},
	}
	for _, command := range []struct {
		args []string
		tool string
	}{
		{[]string{"wiki", "ls"}, contextWikiListTool},
		{[]string{"tree"}, contextWikiTreeTool},
		{[]string{"item", "status", "--scope", "space"}, contextItemProgressTool},
	} {
		cases = append(cases, tenantCase{name: command.tool, args: command.args, tools: []string{command.tool}})
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var calls []string
			runtime := &contextRuntime{caller: contextDocumentTestCaller{nodeID: nodeID}}
			runtime.sessionFn = func(_ context.Context, mcpID string, scope []string) (contextSession, error) {
				return contextSession{invoke: func(_ context.Context, tool string, args map[string]any) (transport.ToolCallResult, error) {
					calls = append(calls, tool)
					if tool == contextSetListTool {
						if mcpID != contextSourceMCPID || len(scope) != 0 {
							t.Fatalf("discovery service=%s scope=%v", mcpID, scope)
						}
						return contextTestResult(t, map[string]any{"contextSetIds": []any{}}), nil
					}
					if (tool != contextAskTool && args["contextSetId"] != id) || args["spaceType"] != nil {
						t.Fatalf("bad scope or leaked CLI argument: %s %v", tool, args)
					}
					if tenant, present := args["tenantId"]; present != (tc.tenant != "") || present && tenant != tc.tenant {
						t.Fatalf("%s: expected tenant %q, args=%v", tool, tc.tenant, args)
					}
					if tool == contextAskTool {
						if mcpID != contextSourceMCPID || len(scope) != 0 || !reflect.DeepEqual(args["contextSetIds"], []string{id}) {
							t.Fatalf("query service=%s scope=%v args=%v", mcpID, scope, args)
						}
					} else if mcpID != contextSourceMCPID || !reflect.DeepEqual(scope, []string{id}) {
						t.Fatalf("management service=%s scope=%v", mcpID, scope)
					}
					if tool == contextSourceRemoveTool && (args["sourceScopeId"] != "source-a" || args["idempotencyKey"] == nil || args["expectedGeneration"] != int64(7)) {
						t.Fatalf("remove source request=%v", args)
					}
					if tool == contextCompleteAddTool {
						source := args["sources"].([]any)[0].(map[string]any)
						if source["externalSourceId"] != nodeID || source["source"] != nil || args["expectedGeneration"] != 7 {
							t.Fatalf("typed source attachment request=%v", args)
						}
					}
					return contextTestResult(t, map[string]any{
						"contextSetId": id, "spaceType": "PERSONAL", "generation": 7, "deleted": true, "accepted": true,
						"accessVersion": 1, "contractVersion": 1, "organizationWideEnabled": true, "outcome": "COMMITTED", "committedAccessVersion": 1,
						"status": "complete", "grantIds": []any{}, "page": map[string]any{"pageId": "page-a"}, "evidence": []any{},
						"items": []any{}, "tree": map[string]any{"pages": []any{}},
						"results": []any{map[string]any{"requestIndex": 0, "status": "ADDED", "sourceScopeId": "source-a"}},
					}), nil
				}}, nil
			}
			cmd := newContextCommandWithRuntime(runtime)
			cmd.PersistentFlags().Bool("yes", false, "")
			cmd.SetIn(strings.NewReader("yes\n"))
			cmd.SetOut(io.Discard)
			cmd.SetErr(io.Discard)
			cmd.SetArgs(append(tc.args, "--context-set", id))
			err := corecmd.ExecuteForTest(cmd)
			if (err != nil) != tc.fail || !reflect.DeepEqual(calls, tc.tools) {
				t.Fatalf("calls=%v, want=%v, err=%v", calls, tc.tools, err)
			}
		})
	}
}
