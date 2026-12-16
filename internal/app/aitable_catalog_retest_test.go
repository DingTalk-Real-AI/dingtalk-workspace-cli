// Copyright 2026 Alibaba Group
// SPDX-License-Identifier: Apache-2.0

package app

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/audit"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/helpers"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/testseam"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/transport"
)

func TestCrossPlatformCoverageAitableCatalogReadErrors(t *testing.T) {
	const baseMessage = "Specified base does not exist, has been deleted, or is inaccessible"
	const fieldMessage = "Some requested fields did not match the current caller's readable field schema"
	const permissionMessage = "The current caller has no permission to read the document"
	for _, tc := range []struct {
		path, tool, code, errorType, message string
		hasSelectors                         bool
	}{
		{"base get", "get_base", "BASE_NOT_FOUND", "INPUT_ERROR", baseMessage, false},
		{"table list", "get_tables", "BASE_NOT_FOUND", "INPUT_ERROR", baseMessage, false},
		{"field get", "get_fields", "FIELD_NOT_FOUND", "INPUT_ERROR", fieldMessage, true},
		{"field list", "get_fields", "FIELD_NOT_FOUND", "INPUT_ERROR", fieldMessage, true},
		{"+field-get", "get_fields", "FIELD_NOT_FOUND", "INPUT_ERROR", fieldMessage, true},
		{"field get", "get_fields", "FIELD_NOT_FOUND", "INPUT_ERROR", "Fields not found in table test-table", false},
		{"field get", "get_fields", "403", "AUTH_ERROR", permissionMessage, false},
	} {
		for _, delivery := range []string{"helper", "runner", "runner_is_error"} {
			t.Run(tc.path+"/"+tc.code+"/"+delivery, func(t *testing.T) {
				t.Setenv("DWS_CONFIG_DIR", t.TempDir())
				t.Cleanup(CloseFileLogger)
				args := append(strings.Fields("aitable "+tc.path), "--base-id=test-base", "--format=json")
				if tc.tool == "get_fields" {
					args = append(args, "--table-id=test-table", "--field-ids=fldfixture")
				}
				details := map[string]any{"diagnostic": "private-detail"}
				if tc.hasSelectors {
					details["unresolvedFieldSelectors"] = []any{"fldfixture", nil}
				}
				body, marshalErr := json.Marshal(map[string]any{
					"success": true, "status": "error", "data": map[string]any{},
					"error": map[string]any{
						"code": tc.code, "type": tc.errorType, "message": tc.message,
						"traceId": "trace-test", "retryable": false, "details": details,
					},
				})
				if marshalErr != nil {
					t.Fatal(marshalErr)
				}
				testseam.Swap(t, &os.Args, append([]string{"dws"}, args...))
				root := NewRootCommand()
				caller := &fieldCapabilityReadCaller{response: string(body)}
				calls := 0
				if delivery != "helper" {
					testseam.Swap(t, &runnerCallTool, func(_ *transport.Client, _ context.Context, _, tool string, args map[string]any) (transport.ToolCallResult, error) {
						calls++
						if tool != tc.tool || args["baseId"] != "test-base" {
							t.Fatalf("unexpected request: %s %v", tool, args)
						}
						var result transport.ToolCallResult
						wire, err := json.Marshal(map[string]any{
							"isError": delivery == "runner_is_error",
							"content": []map[string]string{{"type": "text", "text": string(body)}},
						})
						if err != nil {
							t.Fatal(err)
						}
						if err := json.Unmarshal(wire, &result); err != nil {
							t.Fatal(err)
						}
						return result, nil
					})
					flags := &GlobalFlags{Token: "fixture-only", Format: "json"}
					runner := fieldCapabilityRunner{&runtimeRunner{transport: transport.NewClient(nil), globalFlags: flags, auditSink: audit.NopSink{}}}
					helpers.InitDepsForTest(t, newToolCallerAdapter(runner, flags))
				} else {
					helpers.InitDepsForTest(t, caller)
				}
				root.SetArgs(args)
				_, err := root.ExecuteC()
				if err == nil || apperrors.ExitCode(err) != 1 || calls+caller.calls != 1 {
					t.Fatalf("expected one failed read: %v, calls = %d", err, calls+caller.calls)
				}
				var out bytes.Buffer
				if err := printExecutionError(root, &out, &out, err); err != nil {
					t.Fatal(err)
				}
				var result struct{ Error map[string]any }
				if err := json.Unmarshal(out.Bytes(), &result); err != nil {
					t.Fatalf("invalid error payload: %v", err)
				}
				if result.Error["category"] != "api" || result.Error["server_error_code"] != tc.code ||
					result.Error["trace_id"] != "trace-test" || result.Error["message"] != tc.message ||
					strings.Contains(out.String(), "private-detail") {
					t.Fatalf("incorrect public error: %s", &out)
				}
				projected, _ := result.Error["details"].(map[string]any)
				if tc.tool == "get_fields" && projected["mcpErrorType"] != tc.errorType {
					t.Fatalf("missing field error type: %s", &out)
				}
				selectors, _ := projected["unresolvedFieldSelectors"].([]any)
				if tc.hasSelectors && (len(selectors) != 1 || selectors[0] != "fldfixture") ||
					!tc.hasSelectors && len(selectors) > 0 {
					t.Fatalf("incorrect field selector scope: %s", &out)
				}
				if tc.code == "FIELD_NOT_FOUND" && !strings.Contains(out.String(), "高级字段读取权限") {
					t.Fatalf("missing field visibility hint: %s", &out)
				}
			})
		}
	}
}

func TestCrossPlatformCoverageAitableDeleteImpactScope(t *testing.T) {
	for _, tc := range []struct{ scope, text string }{
		{"record", "目标记录"},
		{"table", "记录和视图"},
		{"base", "所有数据表和记录"},
	} {
		for _, path := range []string{"aitable " + tc.scope + " delete", "aitable +" + tc.scope + "-delete"} {
			t.Run(path, func(t *testing.T) {
				help := NewRootCommand()
				var helpOut bytes.Buffer
				help.SetOut(&helpOut)
				help.SetArgs(append(strings.Fields(path), "--help"))
				if err := help.Execute(); err != nil {
					t.Fatal(err)
				}
				if !strings.Contains(helpOut.String(), tc.text) {
					t.Fatalf("incorrect scope in Help: %s", &helpOut)
				}

				root := NewRootCommand()
				var out bytes.Buffer
				root.SetOut(&out)
				root.SetArgs([]string{"schema", "--cli-path", path, "--compact", "--format=json"})
				if err := root.Execute(); err != nil {
					t.Fatal(err)
				}
				var payload map[string]any
				if err := json.Unmarshal(out.Bytes(), &payload); err != nil {
					t.Fatal(err)
				}
				description, _ := payload["description"].(string)
				summary, _ := payload["agent_summary"].(string)
				if !strings.Contains(description+" "+summary, tc.text) || payload["effect"] != "destructive" ||
					payload["confirmation"] != "user_required" {
					t.Fatalf("incorrect scope or confirmation in Schema: %s", &out)
				}
			})
		}
	}
}
