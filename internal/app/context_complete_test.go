// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/mcpschema"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/transport"
)

func TestCrossPlatformCoverageContextCreateSpaceTypeRouting(t *testing.T) {
	for _, tc := range []struct {
		spaceType, tenant, returnedType string
	}{
		{"", "", ""},
		{"TEAM", "ec", "TEAM"},
		{"ENTERPRISE", "ek", "ENTERPRISE"},
		{"PERSONAL", "pc", "PERSONAL"},
		{"PERSONAL", "pc", "TEAM"},
		{"ENTERPRISE", "ek", ""},
	} {
		t.Run(tc.spaceType+"_"+tc.returnedType, func(t *testing.T) {
			calls := 0
			datasetReceipt := tc.spaceType != "" && tc.returnedType == tc.spaceType
			runtime := &contextRuntime{sessionFn: func(_ context.Context, mcpID string, scope []string) (contextSession, error) {
				if mcpID != contextSourceMCPID || len(scope) != 0 {
					t.Fatalf("create selected an unexpected session: %s %v", mcpID, scope)
				}
				return contextSession{invoke: func(_ context.Context, tool string, args map[string]any) (transport.ToolCallResult, error) {
					calls++
					if tool != contextCompleteCreateTool || args["idempotencyKey"] != "create-fixture" {
						t.Fatalf("unexpected create call: %s %v", tool, args)
					}
					tenant, exists := args["tenantId"]
					if exists != (tc.tenant != "") || (exists && tenant != tc.tenant) ||
						args["spaceType"] != nil || args["contextType"] != nil || args["organizationWideEnabled"] != nil {
						t.Fatalf("unexpected create routing arguments: %v", args)
					}
					payload := map[string]any{"contextSetId": "cs_fixture", "status": "WAITING_UPLOAD"}
					if tc.returnedType != "" {
						payload["spaceType"] = tc.returnedType
					}
					if datasetReceipt {
						payload["contextSetId"] = learningDatasetID
						delete(payload, "status")
					}
					return contextTestResult(t, payload), nil
				}}, nil
			}}
			cmd := newContextSetCreateCommand(runtime)
			cmd.SetIn(strings.NewReader("yes\n"))
			var stdout bytes.Buffer
			cmd.SetOut(&stdout)
			args := []string{"--name", "fixture", "--idempotency-key", "create-fixture"}
			if tc.spaceType != "" {
				args = append(args, "--space-type", tc.spaceType)
			}
			cmd.SetArgs(args)
			err := corecmd.ExecuteForTest(cmd)
			if calls != 1 {
				t.Fatalf("create made %d writes, want 1", calls)
			}
			if tc.returnedType != tc.spaceType {
				var typed *apperrors.Error
				if !errors.As(err, &typed) || typed.Reason != "context_create_space_type_unconfirmed" ||
					typed.Details["contextSetId"] != "cs_fixture" || typed.Details["idempotencyKey"] != "create-fixture" ||
					!reflect.DeepEqual(typed.Actions, []string{"dws ec stat --context-set cs_fixture --view metadata --format json"}) {
					t.Fatalf("expected an unconfirmed type with the original space ID and key: %v", err)
				}
			} else if err != nil {
				t.Fatal(err)
			}
			if datasetReceipt {
				if _, _, err := output.EmitStoredResult(cmd); err != nil {
					t.Fatal(err)
				}
				var result struct {
					Outcome string         `json:"outcome"`
					Data    map[string]any `json:"data"`
				}
				if err := json.Unmarshal(stdout.Bytes(), &result); err != nil ||
					result.Outcome != "success" || result.Data["contextSetId"] != learningDatasetID ||
					result.Data["idempotencyKey"] != "create-fixture" || result.Data["status"] != nil {
					t.Fatalf("unexpected Dataset create receipt: %s (%v)", stdout.String(), err)
				}
			}
		})
	}
}

func contextManifest(t *testing.T, value string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "sources.json")
	if err := os.WriteFile(path, []byte(value), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestCrossPlatformCoverageContextCreateVerifiesMissingDatasetType(t *testing.T) {
	for _, tc := range []struct {
		name string
		id   string
	}{
		{"matching space", learningDatasetID},
		{"unrelated space", "other"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			writes, reads := 0, 0
			runtime := &contextRuntime{sessionFn: func(_ context.Context, mcpID string, scope []string) (contextSession, error) {
				if mcpID != contextSourceMCPID {
					t.Fatalf("unexpected MCP: %s", mcpID)
				}
				return contextSession{invoke: func(_ context.Context, tool string, args map[string]any) (transport.ToolCallResult, error) {
					switch tool {
					case contextCompleteCreateTool:
						writes++
						return contextTestResult(t, map[string]any{"contextSetId": learningDatasetID, "name": "fixture"}), nil
					case contextSetMetadataTool:
						reads++
						if len(scope) != 1 || scope[0] != learningDatasetID || args["contextSetId"] != learningDatasetID {
							t.Fatalf("metadata scope=%v, args=%v", scope, args)
						}
						return contextTestResult(t, map[string]any{"contextSetId": tc.id, "name": "fixture", "spaceType": "TEAM"}), nil
					default:
						t.Fatalf("unexpected tool: %s", tool)
						return transport.ToolCallResult{}, nil
					}
				}}, nil
			}}
			cmd := newContextSetCreateCommand(runtime)
			cmd.SetIn(strings.NewReader("yes\n"))
			cmd.SetOut(io.Discard)
			cmd.SetArgs([]string{"--name", "fixture", "--space-type", "TEAM"})
			err := corecmd.ExecuteForTest(cmd)
			if (err == nil) != (tc.id == learningDatasetID) || writes != 1 || reads != 1 {
				t.Fatalf("writes=%d, reads=%d, err=%v", writes, reads, err)
			}
		})
	}
}

func TestCrossPlatformCoverageContextCreateKeepsIDWhenMetadataIsNotVisible(t *testing.T) {
	for _, tc := range []struct {
		name      string
		readError error
		metadata  map[string]any
		wantReads int
	}{
		{"session unavailable", errors.New("read session unavailable"), nil, 0},
		{"metadata unavailable", nil, map[string]any{"success": false, "errorCode": "NOT_FOUND_OR_FORBIDDEN"}, 1},
		{"type absent", nil, map[string]any{"contextSetId": learningDatasetID, "name": "fixture"}, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			writes, reads := 0, 0
			r := &contextRuntime{sessionFn: func(_ context.Context, _ string, scope []string) (contextSession, error) {
				if len(scope) != 0 && tc.readError != nil {
					return contextSession{}, tc.readError
				}
				return contextSession{invoke: func(_ context.Context, tool string, _ map[string]any) (transport.ToolCallResult, error) {
					switch tool {
					case contextCompleteCreateTool:
						writes++
						return contextTestResult(t, map[string]any{"contextSetId": learningDatasetID, "name": "fixture"}), nil
					case contextSetMetadataTool:
						reads++
						return contextTestResult(t, tc.metadata), nil
					default:
						t.Fatalf("unexpected tool: %s", tool)
						return transport.ToolCallResult{}, nil
					}
				}}, nil
			}}
			cmd := newContextSetCreateCommand(r)
			cmd.SetIn(strings.NewReader("yes\n"))
			var stdout bytes.Buffer
			cmd.SetOut(&stdout)
			cmd.SetArgs([]string{"--name", "fixture", "--space-type", "TEAM", "--idempotency-key", "fixture-metadata-pending"})
			if err := corecmd.ExecuteForTest(cmd); err != nil || writes != 1 || reads != tc.wantReads {
				t.Fatalf("accepted create lost its receipt: writes=%d reads=%d err=%v", writes, reads, err)
			}
			if _, _, err := output.EmitStoredResult(cmd); err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(stdout.String(), learningDatasetID) || !strings.Contains(stdout.String(), "TYPE_VERIFICATION_PENDING") ||
				!strings.Contains(stdout.String(), "fixture-metadata-pending") || !strings.Contains(stdout.String(), "dws ec stat --context-set ") {
				t.Fatalf("pending result needs the space ID and read-only recovery: %s", stdout.String())
			}
		})
	}
}

func TestCrossPlatformCoverageContextDatasetAddUsesOptionalGeneration(t *testing.T) {
	writes := 0
	r := &contextRuntime{sessionFn: func(_ context.Context, service string, scope []string) (contextSession, error) {
		if service != contextSourceMCPID || len(scope) != 1 || scope[0] != learningDatasetID {
			t.Fatalf("unexpected scope: %s %v", service, scope)
		}
		return contextSession{invoke: func(_ context.Context, tool string, args map[string]any) (transport.ToolCallResult, error) {
			if tool != contextCompleteAddTool || args["expectedGeneration"] != nil || args["contextSetId"] != learningDatasetID {
				t.Fatalf("unexpected request: %s %v", tool, args)
			}
			writes++
			return contextTestResult(t, map[string]any{"results": []any{map[string]any{
				"requestIndex": 0, "status": "ADDED", "sourceScopeId": "source-a",
			}}}), nil
		}}, nil
	}}
	cmd := newContextSourceAddCommand(r)
	cmd.SetIn(strings.NewReader("yes\n"))
	cmd.SetOut(io.Discard)
	manifest := contextManifest(t, `[{"sourceType":"DOCUMENT","platform":"DINGTALK","externalSourceId":"doc-a"}]`)
	cmd.SetArgs([]string{"--context-set", learningDatasetID, "--sources-file", manifest})
	if err := corecmd.ExecuteForTest(cmd); err != nil || writes != 1 {
		t.Fatalf("writes=%d, err=%v", writes, err)
	}
}

func TestCrossPlatformCoverageContextConnectorAddsWithReferenceReceipt(t *testing.T) {
	const source = `{"sourceType":"EC_CONNECTOR","platform":"OPEN_PLATFORM","selection":{"connectorId":"yuque","instanceId":"default","businessGroupId":"documents","expectedCapabilityVersion":"9007199254740993","resourceLocator":"opaque-signed-ref","pickerRefs":"[]","menuKey":"TEAM","name":"语雀测试文档 A"}}`
	manifest := contextManifest(t, "["+source+"]")
	var want map[string]any
	if err := json.Unmarshal([]byte(source), &want); err != nil {
		t.Fatal(err)
	}
	wantJSON, err := json.Marshal(want)
	if err != nil {
		t.Fatal(err)
	}
	const target = "cs_01M4YPWVQ5W42KHMCS9DT1H3CA"
	var calls int
	r := &contextRuntime{sessionFn: func(_ context.Context, service string, scope []string) (contextSession, error) {
		if service != contextSourceMCPID || len(scope) != 1 || scope[0] != target {
			t.Fatalf("unexpected scope: %s %v", service, scope)
		}
		return contextSession{invoke: func(_ context.Context, tool string, args map[string]any) (transport.ToolCallResult, error) {
			calls++
			if tool != contextConnectorAddTool || len(args) != 2 || args["contextSetId"] != target {
				t.Fatalf("unexpected connector write: %s %v", tool, args)
			}
			items := args["sources"].([]any)
			got, err := json.Marshal(items[0])
			if err != nil || !bytes.Equal(got, wantJSON) {
				t.Fatalf("connector reference changed: %s, %v", got, err)
			}
			return contextTestResult(t, map[string]any{"results": []any{map[string]any{
				"requestIndex": 0, "status": "ALREADY_ATTACHED", "sourceScopeId": "current-source",
			}}}), nil
		}}, nil
	}}
	result, exit := contextGuidanceRunRoot(t, r, "add-resource", "--context-set", target, "--sources-file", manifest, "--yes")
	if exit != 0 || calls != 1 || result["outcome"] != "pending" {
		t.Fatalf("calls=%d exit=%d result=%v", calls, exit, result)
	}
}

func TestCrossPlatformCoverageContextConnectorDiscoveryAndCall(t *testing.T) {
	var tools []string
	r := &contextRuntime{sessionFn: func(_ context.Context, service string, scope []string) (contextSession, error) {
		if service != contextSourceMCPID || len(scope) != 0 {
			t.Fatalf("unexpected connector scope: %s %v", service, scope)
		}
		return contextSession{invoke: func(_ context.Context, tool string, args map[string]any) (transport.ToolCallResult, error) {
			tools = append(tools, tool)
			switch tool {
			case contextConnectorListTool:
				if !reflect.DeepEqual(args, map[string]any{"connectorId": "yuque"}) {
					t.Fatal(args)
				}
				return contextTestResult(t, map[string]any{"connectors": []any{}}), nil
			case contextConnectorCallTool:
				input := args["arguments"].(map[string]any)
				if args["capabilityVersion"] != int64(9007199254740993) || input["pageSize"] != json.Number("2") || input["selectedPath"] == nil {
					t.Fatal(args)
				}
				return contextTestResult(t, map[string]any{"content": []any{}, "structuredContent": map[string]any{"hasMore": false}}), nil
			default:
				t.Fatalf("unexpected connector tool %q", tool)
				return transport.ToolCallResult{}, nil
			}
		}}, nil
	}}
	discovery, exit := contextGuidanceRunRoot(t, r, "connector", "ls", "--connector-id", "yuque")
	if exit != 0 || discovery["outcome"] != "success" {
		t.Fatal(exit, discovery)
	}
	args := []string{"connector", "call", "--connector-id", "yuque", "--instance-id", "default", "--group-id", "documents",
		"--tool-name", "list_resources", "--capability-version", "9007199254740993", "--arguments"}
	const input = `{"pageSize":2,"selectedPath":[]}`
	result, exit := contextGuidanceRunRoot(t, r, append(args, input+" \t\n")...)
	if exit != 0 || result["outcome"] != "success" {
		t.Fatal(exit, result)
	}
	for _, invalid := range []string{"[]", input + "garbage", input + "{}"} {
		result, exit = contextGuidanceRunRoot(t, r, append(args, invalid)...)
		if exit != 3 || result["outcome"] != "failure" {
			t.Fatalf("--arguments %q: exit=%d result=%v", invalid, exit, result)
		}
	}
	badVersion := append([]string(nil), args...)
	badVersion[len(badVersion)-2] = "0"
	result, exit = contextGuidanceRunRoot(t, r, append(badVersion, "{}")...)
	if exit != 3 || !strings.Contains(result["error"].(map[string]any)["message"].(string), "--capability-version") {
		t.Fatal(exit, result)
	}
	if !reflect.DeepEqual(tools, []string{contextConnectorListTool, contextConnectorCallTool}) {
		t.Fatal(tools)
	}
}

func TestCrossPlatformCoverageContextConnectorReportsTransportFailures(t *testing.T) {
	for _, tc := range []struct {
		name    string
		session func(context.Context, string, []string) (contextSession, error)
	}{
		{"session unavailable", func(context.Context, string, []string) (contextSession, error) {
			return contextSession{}, apperrors.NewAPI("connector session unavailable")
		}},
		{"tool unavailable", func(context.Context, string, []string) (contextSession, error) {
			return contextSession{invoke: func(context.Context, string, map[string]any) (transport.ToolCallResult, error) {
				return transport.ToolCallResult{}, apperrors.NewAPI("connector tool unavailable")
			}}, nil
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, exit := contextGuidanceRunRoot(t, &contextRuntime{sessionFn: tc.session}, "connector", "ls")
			if exit == 0 || got["error"].(map[string]any)["message"] != "connector "+tc.name {
				t.Fatal(exit, got)
			}
		})
	}
}

func TestCrossPlatformCoverageContextConnectorManifestPreflight(t *testing.T) {
	runtime := &contextRuntime{sessionFn: func(context.Context, string, []string) (contextSession, error) {
		t.Fatal("invalid connector manifests must not reach MCP")
		return contextSession{}, nil
	}}
	manifest := contextManifest(t, contextConnectorSourceExample)
	if _, _, err := runtime.completeCreate(t.Context(), map[string]any{"sourcesFile": manifest}); err == nil ||
		!strings.Contains(err.Error(), "需先创建目标空间") {
		t.Fatalf("expected existing space guidance, got %v", err)
	}
	content := strings.TrimSuffix(contextConnectorSourceExample, "]") +
		`,{"sourceType":"DOCUMENT","platform":"DINGTALK","sourceIds":["doc-fixture"]}]`
	mixed := contextManifest(t, content)
	got, exit := contextGuidanceRunRoot(t, runtime, "add-resource", "--context-set", "set-a", "--sources-file", mixed, "--yes")
	if exit != 3 || !strings.Contains(got["error"].(map[string]any)["message"].(string), "单独的清单") {
		t.Fatal(exit, got)
	}
}

func TestCrossPlatformCoverageContextConnectorIncompleteReceipts(t *testing.T) {
	for _, tc := range []struct {
		name, state string
		results     []any
	}{
		{"unrecognized status", "SOURCE_VERIFICATION_PENDING", []any{map[string]any{"requestIndex": 0, "status": "NEW_STATUS"}}},
		{"missing item", "SOURCE_VERIFICATION_PENDING", []any{}},
		{"accepted without source scope", "ACCEPTED", []any{map[string]any{"requestIndex": 0, "status": "ADDED"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			runtime := &contextRuntime{sessionFn: func(context.Context, string, []string) (contextSession, error) {
				return contextSession{invoke: func(_ context.Context, tool string, _ map[string]any) (transport.ToolCallResult, error) {
					if tool != contextConnectorAddTool {
						t.Fatalf("unexpected tool %s", tool)
					}
					return contextTestResult(t, map[string]any{"results": tc.results}), nil
				}}, nil
			}}
			manifest := contextManifest(t, contextConnectorSourceExample)
			got, exit := contextGuidanceRunRoot(t, runtime, "add-resource", "--context-set", "set-a", "--sources-file", manifest, "--yes")
			if exit != 0 || got["outcome"] != "pending" {
				t.Fatal(exit, got)
			}
			op := got["meta"].(map[string]any)["operation"].(map[string]any)
			if op["state"] != tc.state || op["next_command"] != "dws ec source status --context-set set-a --wait" {
				t.Fatalf("expected space-wide verification, got %v", op)
			}
		})
	}
}

func TestCrossPlatformCoverageContextCompleteAddReportsItemFailures(t *testing.T) {
	for _, tc := range []struct {
		name, outcome, trace string
		rowTrace, replyTrace string
		gatewayTrace         string
		added, invalid       bool
	}{
		{name: "HTTP payload wrapper", outcome: "failure", trace: "trace-response", replyTrace: "trace-response"},
		{name: "partial uses item trace", outcome: "partial_failure", trace: "trace-item", rowTrace: "trace-item", replyTrace: "trace-response", added: true},
		{name: "MCP metadata", outcome: "failure", trace: "trace-gateway", gatewayTrace: "trace-gateway"},
		{name: "without trace", outcome: "failure"},
		{name: "missing success scope", outcome: "failure", invalid: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const code, message = "NO_PERMISSION", "当前用户无权访问该群聊"
			denied := map[string]any{"requestIndex": 0, "status": "FAILED", "accepted": false, "errorCode": code, "errorMessage": message}
			if tc.rowTrace != "" {
				denied["trace_id"] = tc.rowTrace
			}
			rows := []any{denied}
			sources := `[{"sourceType":"IM","platform":"DINGTALK","sourceIds":["cidFixture=="]}]`
			if tc.added {
				rows = []any{map[string]any{"requestIndex": 1, "status": "ADDED", "sourceScopeId": "imported-doc"}, denied}
				sources = `[{"sourceType":"IM","platform":"DINGTALK","sourceIds":["cidFixture=="]},{"sourceType":"DOCUMENT","platform":"DINGTALK","sourceIds":["doc-fixture"]}]`
			}
			if tc.invalid {
				rows[0] = map[string]any{"requestIndex": 0, "status": "ADDED"}
			}
			calls := 0
			runtime := &contextRuntime{sessionFn: func(context.Context, string, []string) (contextSession, error) {
				return contextSession{invoke: func(_ context.Context, tool string, args map[string]any) (transport.ToolCallResult, error) {
					calls++
					if tool != contextCompleteAddTool || args["contextSetId"] != learningDatasetID || args["tenantId"] != "pc" {
						t.Fatalf("unexpected request %s: %v", tool, args)
					}
					reply := contextTestResult(t, map[string]any{
						"success": true, "traceId": tc.replyTrace, "requestId": "request-is-not-a-trace",
						"result": map[string]any{"contextSetId": learningDatasetID, "results": rows},
					})
					if tc.gatewayTrace != "" {
						reply.RawResult = json.RawMessage(`{"_meta":{"trace_id":"trace-gateway"}}`)
					}
					return reply, nil
				}}, nil
			}}
			envelope, _ := contextGuidanceRunRoot(t, runtime, "add-resource", "--context-set", learningDatasetID,
				"--space-type", "PERSONAL", "--sources-file", contextManifest(t, sources))
			if calls != 1 || envelope["outcome"] != tc.outcome || envelope["ok"] != false {
				t.Fatalf("calls=%d output=%#v", calls, envelope)
			}
			errorInfo, _ := envelope["error"].(map[string]any)
			if tc.invalid {
				if errorInfo["subtype"] != "context_output_contract_missing" {
					t.Fatalf("malformed receipt reported as business rejection: %#v", envelope)
				}
				return
			}
			var failures []any
			if tc.added {
				data := envelope["data"].(map[string]any)
				failures = data["failed"].([]any)
				accepted := data["succeeded"].([]any)
				if len(accepted) != 1 || accepted[0].(map[string]any)["id"] != "source-2" {
					t.Fatalf("accepted source was lost: %#v", data)
				}
			} else {
				if errorInfo["upstream_code"] != code || errorInfo["message"] != message || stringMapValue(errorInfo, "trace_id") != tc.trace {
					t.Fatalf("top-level diagnostics were lost: %#v", errorInfo)
				}
				failures = errorInfo["details"].(map[string]any)["failed"].([]any)
			}
			if len(failures) != 1 {
				t.Fatalf("failed entries: %#v", failures)
			}
			item := failures[0].(map[string]any)
			info := item["error"].(map[string]any)
			if item["id"] != "source-1" || info["upstream_code"] != code || info["message"] != message || stringMapValue(info, "trace_id") != tc.trace {
				t.Fatalf("item diagnostics were lost: %#v", item)
			}
		})
	}
}

func TestCrossPlatformCoverageContextCompleteValidationBeforeCreationIsExplicitlyLocal(t *testing.T) {
	path := contextManifest(t, `[{"sourceType":"TODO","platform":"DINGTALK","memberIds":["123"]}]`)
	r := &contextRuntime{sessionFn: func(context.Context, string, []string) (contextSession, error) {
		t.Fatal("local preflight must not call MCP")
		return contextSession{}, nil
	}}
	c := newContextSourceValidateCommand(r)
	c.SetArgs([]string{"--sources-file", path, "--local-only"})
	if err := corecmd.ExecuteForTest(c); err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	c.SetOut(&b)
	if _, _, err := output.EmitStoredResult(c); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(b.String(), `"validationLevel": "LOCAL_ONLY"`) || !strings.Contains(b.String(), `"availabilityChecked": false`) {
		t.Fatal(b.String())
	}
}

func TestCrossPlatformCoverageContextCompleteExistingSpaceValidatesSupportedManifestReferences(t *testing.T) {
	path := contextManifest(t, `[{"sourceType":"TODO","platform":"DINGTALK","memberIds":["123"]}]`)
	r := &contextRuntime{sessionFn: func(_ context.Context, _ string, scope []string) (contextSession, error) {
		if len(scope) != 1 || scope[0] != "cs_example" {
			t.Fatal(scope)
		}
		return contextSession{invoke: func(_ context.Context, tool string, args map[string]any) (transport.ToolCallResult, error) {
			if tool != contextSourceValidateTool {
				t.Fatal(tool)
			}
			ref := args["sources"].([]any)[0].(map[string]any)
			if ref["source"].(map[string]any)["sourceType"] != "TODO" || ref["clientItemId"] != "doc-1" {
				t.Fatal(ref)
			}
			return contextTestResult(t, map[string]any{"results": []any{map[string]any{"clientItemId": "doc-1", "status": "ALLOWED"}}}), nil
		}}, nil
	}}
	c := newContextSourceValidateCommand(r)
	c.SetArgs([]string{"--context-set", "cs_example", "--sources-file", path})
	if err := corecmd.ExecuteForTest(c); err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	c.SetOut(&b)
	_, _, err := output.EmitStoredResult(c)
	if err != nil || !strings.Contains(b.String(), `"availabilityChecked": true`) {
		t.Fatal(err, b.String())
	}
}

func TestCrossPlatformCoverageContextCompleteNativeSourceAddUsesAtomicContract(t *testing.T) {
	path := contextManifest(t, `[{"sourceType":"APPROVAL","platform":"DINGTALK","approvalInstances":[{"processInstanceId":"instance"}]}]`)
	var called []string
	r := &contextRuntime{sessionFn: func(_ context.Context, _ string, scope []string) (contextSession, error) {
		if len(scope) != 1 {
			t.Fatal(scope)
		}
		return contextSession{invoke: func(_ context.Context, tool string, args map[string]any) (transport.ToolCallResult, error) {
			called = append(called, tool)
			if tool == "context_set_metadata_get" {
				return contextTestResult(t, map[string]any{"generation": 7, "sources": []any{}, "hasMore": false}), nil
			}
			if tool != "context_set_sources_add" || args["expectedGeneration"] != 7 {
				t.Fatalf("wrong add %s %v", tool, args)
			}
			ref := args["sources"].([]any)[0].(map[string]any)
			if ref["approvalInstances"] == nil || ref["source"] != nil {
				t.Fatal(ref)
			}
			return contextTestResult(t, map[string]any{"results": []any{map[string]any{"requestIndex": 0, "status": "ADDED", "sourceScopeId": "source123"}}}), nil
		}}, nil
	}}
	c := newContextSourceAddCommand(r)
	c.SetIn(strings.NewReader("yes\n"))
	c.SetArgs([]string{"--context-set", "cs_01M4YPWVQ5W42KHMCS9DT1H3CA", "--sources-file", path})
	if err := corecmd.ExecuteForTest(c); err != nil {
		t.Fatal(err)
	}
	if len(called) != 2 {
		t.Fatal(called)
	}
}

func contextTestCapabilities() map[string]any {
	return map[string]any{"uploadAvailable": true, "learningAvailable": true, "maxFileBytes": 1024, "formatLimits": []any{map[string]any{"extensions": []any{"txt"}, "uploadAvailable": true, "maxBytes": 128}}}
}

func TestCrossPlatformCoverageContextCompleteUploadSubmitsOnlyAfterBytes(t *testing.T) {
	file := contextManifest(t, "test bytes")
	target := filepath.Join(filepath.Dir(file), "file.txt")
	if err := os.Rename(file, target); err != nil {
		t.Fatal(err)
	}
	var calls []string
	transferred := false
	r := &contextRuntime{transfer: func(_ context.Context, in contextUploadInput, meta map[string]any) error {
		b, _ := io.ReadAll(in.Reader)
		if string(b) != "test bytes" || in.ContentType != "text/plain" {
			t.Fatal(in, string(b))
		}
		transferred = true
		return nil
	}, sessionFn: func(context.Context, string, []string) (contextSession, error) {
		return contextSession{invoke: func(_ context.Context, tool string, args map[string]any) (transport.ToolCallResult, error) {
			calls = append(calls, tool)
			switch tool {
			case "context_file_capabilities":
				return contextTestResult(t, contextTestCapabilities()), nil
			case "context_file_upload_init":
				// This is the published tool contract, distinct from the HSF DTO.
				if err := mcpschema.ValidateInputSchema(args, map[string]any{"type": "object", "properties": map[string]any{"contextSetId": map[string]any{"type": "string"}}, "required": []any{"contextSetId"}}); err != nil {
					t.Fatal(err)
				}
				if args["byteSize"] != int64(10) {
					t.Fatal(args)
				}
				return contextTestResult(t, map[string]any{"uploadId": "u_123", "operationId": "op_init", "credentialsAvailable": true}), nil
			case "context_file_upload_complete":
				if !transferred || args["uploadId"] != "u_123" {
					t.Fatal(args)
				}
				return contextTestResult(t, map[string]any{"operationId": "op_complete", "phase": "PENDING"}), nil
			}
			t.Fatal(tool)
			return transport.ToolCallResult{}, nil
		}}, nil
	}}
	c := newContextFileUploadCommand(r)
	c.SetIn(strings.NewReader("yes\n"))
	c.SetArgs([]string{"--context-set", "cs_01M4YPWVQ5W42KHMCS9DT1H3CA", "--file", target})
	if err := corecmd.ExecuteForTest(c); err != nil {
		t.Fatal(err)
	}
	if len(calls) != 3 {
		t.Fatal(calls)
	}
}

func TestCrossPlatformCoverageContextCompleteUploadNeverCompletesUnknownTransfer(t *testing.T) {
	file := contextManifest(t, "bytes")
	target := filepath.Join(filepath.Dir(file), "file.txt")
	_ = os.Rename(file, target)
	r := &contextRuntime{transfer: func(context.Context, contextUploadInput, map[string]any) error {
		return errors.New("https://signed.example/?secret=token")
	}, sessionFn: func(context.Context, string, []string) (contextSession, error) {
		return contextSession{invoke: func(_ context.Context, tool string, _ map[string]any) (transport.ToolCallResult, error) {
			switch tool {
			case "context_file_capabilities":
				return contextTestResult(t, contextTestCapabilities()), nil
			case "context_file_upload_init":
				return contextTestResult(t, map[string]any{"uploadId": "u_123", "operationId": "op_init"}), nil
			default:
				t.Fatal("unexpected write", tool)
				return transport.ToolCallResult{}, nil
			}
		}}, nil
	}}
	c := newContextFileUploadCommand(r)
	c.SetIn(strings.NewReader("yes\n"))
	c.SetArgs([]string{"--context-set", "cs_01M4YPWVQ5W42KHMCS9DT1H3CA", "--file", target})
	err := corecmd.ExecuteForTest(c)
	if err == nil || strings.Contains(err.Error(), "secret") || !strings.Contains(err.Error(), "op_init") {
		t.Fatal(err)
	}
}

func TestCrossPlatformCoverageContextCompleteUploadCreatesWithDefaultRAGBeforePrepare(t *testing.T) {
	file := contextManifest(t, "bytes")
	target := filepath.Join(filepath.Dir(file), "file.txt")
	_ = os.Rename(file, target)
	r := &contextRuntime{sessionFn: func(context.Context, string, []string) (contextSession, error) {
		return contextSession{invoke: func(_ context.Context, tool string, args map[string]any) (transport.ToolCallResult, error) {
			switch tool {
			case "context_file_capabilities":
				return contextTestResult(t, contextTestCapabilities()), nil
			case contextCompleteCreateTool:
				if !reflect.DeepEqual(args["learningMethods"], []any{"emb"}) || args["name"] != "Local" {
					t.Fatal(args)
				}
				return contextTestResult(t, map[string]any{"contextSetId": "cs_01M4YPWVQ5W42KHMCS9DT1H3CA"}), nil
			case "context_file_prepare":
				if args["files"] == nil || args["contextSetId"] != "cs_01M4YPWVQ5W42KHMCS9DT1H3CA" || args["name"] != nil || args["learningMethods"] != nil {
					t.Fatal(args)
				}
				return contextTestResult(t, map[string]any{"contextSetId": "cs_01M4YPWVQ5W42KHMCS9DT1H3CA", "uploadReady": false}), nil
			default:
				t.Fatal("unexpected tool", tool)
				return transport.ToolCallResult{}, nil
			}
		}}, nil
	}}
	c := newContextFileUploadCommand(r)
	c.SetIn(strings.NewReader("yes\n"))
	c.SetArgs([]string{"--name", "Local", "--file", target})
	if err := corecmd.ExecuteForTest(c); err != nil {
		t.Fatal(err)
	}
}

func TestCrossPlatformCoverageContextCompleteTransferRejectsExpiredCredentials(t *testing.T) {
	err := contextTransferUpload(context.Background(), contextUploadInput{Reader: strings.NewReader("x"), Size: 1}, map[string]any{"credentialsAvailable": true, "expiresAt": 1, "uploadType": "OSS_PRESIGNED_PUT", "uploadUrl": "https://signed.example/"}, func(*http.Request) (*http.Response, error) { t.Fatal("expired credential sent bytes"); return nil, nil })
	if err == nil {
		t.Fatal("accepted expired credentials")
	}
}

func TestCrossPlatformCoverageContextCompleteCreatePreservesSourceFields(t *testing.T) {
	path := contextManifest(t, `[{"sourceType":"MAIL","platform":"DINGTALK","externalSourceId":"mailbox","selection":{"messageIds":"[\"message\"]"}}]`)
	var received map[string]any
	r := &contextRuntime{sessionFn: func(_ context.Context, mcpID string, scope []string) (contextSession, error) {
		if mcpID != contextSourceMCPID || len(scope) != 0 {
			t.Fatal("creation scope", mcpID, scope)
		}
		return contextSession{invoke: func(_ context.Context, tool string, args map[string]any) (transport.ToolCallResult, error) {
			if tool != "context_set_create" {
				t.Fatalf("expected complete create, got %s", tool)
			}
			received = args
			return contextTestResult(t, map[string]any{"contextSetId": "cs_01M4YPWVQ5W42KHMCS9DT1H3CA", "status": "CREATING"}), nil
		}}, nil
	}}
	c := newContextSetCreateCommand(r)
	c.SetIn(strings.NewReader("yes\n"))
	c.SetArgs([]string{"--name", "Mail", "--sources-file", path, "--algorithm", "emb", "--algorithm", "wiki-v2"})
	if err := corecmd.ExecuteForTest(c); err != nil {
		t.Fatal(err)
	}
	source := received["sources"].([]any)[0].(map[string]any)
	if source["selection"].(map[string]any)["messageIds"] != `["message"]` {
		t.Fatal(source)
	}
	if received["learningMethods"] != nil || !reflect.DeepEqual(received["algorithms"], []any{
		map[string]any{"algorithmId": "emb"}, map[string]any{"algorithmId": "wiki-v2"},
	}) {
		t.Fatal(received)
	}
}

func TestCrossPlatformCoverageContextCompleteCreateEmptySpace(t *testing.T) {
	var received map[string]any
	r := &contextRuntime{sessionFn: func(context.Context, string, []string) (contextSession, error) {
		return contextSession{invoke: func(_ context.Context, tool string, args map[string]any) (transport.ToolCallResult, error) {
			received = args
			if tool != "context_set_create" {
				t.Fatal(tool)
			}
			return contextTestResult(t, map[string]any{"contextSetId": "cs_01M4YPWVQ5W42KHMCS9DT1H3CA", "status": "CREATING"}), nil
		}}, nil
	}}
	c := newContextSetCreateCommand(r)
	c.SetIn(strings.NewReader("yes\n"))
	c.SetArgs([]string{"--name", "Files"})
	if err := corecmd.ExecuteForTest(c); err != nil {
		t.Fatal(err)
	}
	if a, ok := received["sources"].([]any); !ok || len(a) != 0 {
		t.Fatal(received)
	}
}

func TestCrossPlatformCoverageContextCompleteFileCommandsHaveContracts(t *testing.T) {
	root := newECTrialTestRoot()
	for path, leaf := range map[string]string{"ec file capabilities": "capabilities", "ec put": "upload"} {
		t.Run(leaf, func(t *testing.T) {
			c, rest, err := root.Find(strings.Fields(path))
			if err != nil || len(rest) != 0 || c.CommandPath() != "dws "+path {
				t.Fatalf("missing %s: %v %v", path, rest, err)
			}
			canon := "ec.file_" + leaf
			wire := schemaContractPayloadForBoundCanonicals(t, root, canon).Tools[canon]
			if _, ok := wire["result"].(map[string]any); !ok {
				b, _ := json.Marshal(wire)
				t.Fatalf("missing result contract %s", b)
			}
		})
	}
}
