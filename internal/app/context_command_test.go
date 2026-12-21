// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/transport"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/pkg/edition"
)

func contextTestResult(t *testing.T, value any) transport.ToolCallResult {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return transport.ToolCallResult{Blocks: []transport.ContentBlock{{Type: "text", Text: string(data)}}}
}

func TestCrossPlatformCoverageContextTypedSpaceListUsesTenantOnEachPage(t *testing.T) {
	for spaceType, tenant := range map[string]string{"TEAM": "ec", "ENTERPRISE": "ek", "PERSONAL": "pc"} {
		t.Run(spaceType, func(t *testing.T) {
			page := 0
			runtime := &contextRuntime{sessionFn: func(_ context.Context, mcpID string, scope []string) (contextSession, error) {
				if mcpID != contextSourceMCPID || len(scope) != 0 {
					t.Fatalf("unexpected MCP service or scope: %s %v", mcpID, scope)
				}
				return contextSession{invoke: func(_ context.Context, tool string, args map[string]any) (transport.ToolCallResult, error) {
					page++
					if tool != contextTypedSetListTool || args["tenantId"] != tenant || args["page"] != page || args["pageSize"] != contextPageSize {
						t.Fatalf("unexpected page request: %s %v", tool, args)
					}
					return contextTestResult(t, map[string]any{
						"items":   []any{map[string]any{"contextSetId": fmt.Sprintf("cs_fixture-%d", page), "spaceType": spaceType}},
						"hasMore": page == 1,
					}), nil
				}}, nil
			}}
			cmd := newContextSetListCommand(runtime)
			cmd.SetArgs([]string{"--space-type", spaceType})
			if err := corecmd.ExecuteForTest(cmd); err != nil || page != 2 {
				t.Fatalf("expected two successful pages, got %d: %v", page, err)
			}
		})
	}
}

type contextDocumentTestCaller struct{ nodeID string }

func (c contextDocumentTestCaller) CallTool(_ context.Context, productID, toolName string, args map[string]any) (*edition.ToolResult, error) {
	nodeID, _ := args["nodeId"].(string)
	if productID != docProductID || toolName != docGetDocumentInfoTool || nodeID == "" || (c.nodeID != "" && nodeID != c.nodeID) {
		return nil, fmt.Errorf("unexpected document lookup: %s %s %v", productID, toolName, args)
	}
	return &edition.ToolResult{Content: []edition.ContentBlock{{Type: "text", Text: fmt.Sprintf(`{"success":true,"nodeId":%q,"nodeType":"file","extension":"adoc","contentType":"ALIDOC"}`, nodeID)}}}, nil
}
func (contextDocumentTestCaller) Format() string { return "json" }
func (contextDocumentTestCaller) DryRun() bool   { return false }
func (contextDocumentTestCaller) Fields() string { return "" }
func (contextDocumentTestCaller) JQ() string     { return "" }

func TestCrossPlatformCoverageContextSetCreateUsesVerifiedDocument(t *testing.T) {
	root := newECTrialTestRoot()
	command, remainder, err := root.Find([]string{"ec", "mkdir"})
	if err != nil || len(remainder) != 0 || command.Name() != "mkdir" {
		t.Fatalf("mkdir command = %v, remaining = %v, error = %v", command, remainder, err)
	}
	if command.Flags().Lookup("name") == nil || command.Flags().Lookup("source") == nil || command.Flags().Lookup("description") != nil {
		t.Fatal("mkdir flags do not match name plus first document contract")
	}
	tool := schemaContractPayloadForBoundCanonicals(t, root, "ec.set_create").Tools["ec.set_create"]
	if tool["availability"] != "available" || tool["effect"] != "write" || tool["confirmation"] != "user_required" {
		t.Fatalf("mkdir final safety/interface = %v", tool)
	}
	const nodeID = "DocFixtureAAAA000000000000000001"
	runtime := &contextRuntime{caller: contextDocumentTestCaller{nodeID: nodeID}}
	var createArgs map[string]any
	runtime.sessionFn = func(_ context.Context, mcpID string, scope []string) (contextSession, error) {
		if mcpID != contextSourceMCPID || len(scope) != 0 {
			t.Fatalf("create session %q %v", mcpID, scope)
		}
		return contextSession{invoke: func(_ context.Context, tool string, args map[string]any) (transport.ToolCallResult, error) {
			if tool != contextCompleteCreateTool {
				t.Fatalf("create tool %q", tool)
			}
			createArgs = args
			return contextTestResult(t, map[string]any{"success": true, "result": map[string]any{"contextSetId": "cs_01M4YPWVQ5W42KHMCS9DT1H3CA", "status": "CREATING", "generation": 0}}), nil
		}}, nil
	}
	command = newContextSetCreateCommand(runtime)
	var createOutput bytes.Buffer
	command.SetOut(&createOutput)
	command.SetIn(strings.NewReader("yes\n"))
	command.SetArgs([]string{"--name", "测试知识空间", "--source", "https://alidocs.dingtalk.com/i/nodes/" + nodeID})
	if err := corecmd.ExecuteForTest(command); err != nil {
		t.Fatalf("mkdir = %v", err)
	}
	if createArgs["name"] != "测试知识空间" || !strings.HasPrefix(createArgs["idempotencyKey"].(string), "dws-context-create-") {
		t.Fatalf("create args = %v", createArgs)
	}
	sources, ok := createArgs["sources"].([]any)
	if !ok || len(sources) != 1 || sources[0].(map[string]any)["externalSourceId"] != nodeID ||
		sources[0].(map[string]any)["selectionFingerprint"] != "SELF" {
		t.Fatalf("create sources = %v", createArgs["sources"])
	}
	if _, _, err := output.EmitStoredResult(command); err != nil {
		t.Fatalf("emit create result = %v", err)
	}
	var envelope map[string]any
	if err := json.Unmarshal(createOutput.Bytes(), &envelope); err != nil || envelope["outcome"] != "pending" {
		t.Fatalf("creating space was treated as ready: %v, %s", err, createOutput.String())
	}
}

func TestCrossPlatformCoverageContextCreateNameAndSourceLimits(t *testing.T) {
	const link = "https://alidocs.dingtalk.com/i/nodes/DocFixtureAAAA000000000000000001"
	command := newContextSetCreateCommand(&contextRuntime{})
	command.SetIn(strings.NewReader("yes\n"))
	command.SetArgs([]string{"--name", strings.Repeat("中", 129), "--source", link})
	if err := corecmd.ExecuteForTest(command); err == nil {
		t.Fatal("create accepted a 129-character space name")
	}
	links := make([]string, 101)
	for i := range links {
		links[i] = link
	}
	if _, err := (&contextRuntime{}).documentSources(context.Background(), links); err == nil {
		t.Fatal("source reference batch larger than 100 was accepted")
	}
}

func TestCrossPlatformCoverageContextRejectsEmptyAndFailedBusinessResults(t *testing.T) {
	for _, value := range []any{
		map[string]any{},
		map[string]any{"success": false, "errorCode": "DENIED"},
		map[string]any{"success": true},
		map[string]any{"success": true, "result": map[string]any{}},
	} {
		if _, err := contextBusinessResult(contextTestResult(t, value)); err == nil {
			t.Fatalf("business response %v was accepted", value)
		}
	}
	if _, err := contextBusinessResult(transport.ToolCallResult{Blocks: []transport.ContentBlock{{Type: "text", Text: `{"contextSetIds":[],"contextSetIds":["other"]}`}}}); err == nil {
		t.Fatal("duplicate business field was accepted")
	}
}

func TestCrossPlatformCoverageContextPreservesServerBusinessErrorCode(t *testing.T) {
	responses := []struct {
		response transport.ToolCallResult
		code     string
		message  string
	}{
		{contextTestResult(t, map[string]any{"success": false, "errorCode": "VERSION_CONFLICT", "errorMsg": "配置版本冲突"}), "VERSION_CONFLICT", "配置版本冲突"},
		{transport.ToolCallResult{StructuredContent: map[string]any{"success": false, "errorCode": "VERSION_CONFLICT", "errorMsg": "配置版本冲突"}}, "VERSION_CONFLICT", "配置版本冲突"},
		{transport.ToolCallResult{IsError: true, Blocks: []transport.ContentBlock{{Type: "text", Text: `{"success":false,"errorCode":"VERSION_CONFLICT","errorMsg":"配置版本冲突"}`}}}, "VERSION_CONFLICT", "配置版本冲突"},
		{contextTestResult(t, map[string]any{"success": false, "errorCode": "IDEMPOTENCY_CONFLICT", "errorMsg": "同键不同请求"}), "IDEMPOTENCY_CONFLICT", "同键不同请求"},
	}
	for _, test := range responses {
		_, err := contextBusinessResult(test.response)
		var typed *apperrors.Error
		if !errors.As(err, &typed) || typed.Reason != "context_business_error" ||
			typed.ServerDiag.ServerErrorCode != test.code || !strings.Contains(err.Error(), test.message) {
			t.Fatalf("Context business error = %v, want preserved server code and message", err)
		}
	}
}

func TestCrossPlatformCoverageContextReportsProductGrayDenial(t *testing.T) {
	const message = "你不在企业上下文产品功能内测名单内，无法使用相关能力。"
	for _, tc := range []struct {
		name  string
		args  []string
		tools []string
	}{
		{name: "set list", tools: []string{contextSetListTool}},
		{name: "set list after first page", tools: []string{contextSetListTool, contextSetListTool}},
		{name: "automatic ask", args: []string{"--query", "question"}, tools: []string{contextAskTool}},
		{name: "scoped ask", args: []string{"--query", "question", "--context-set", "set-a"}, tools: []string{contextAskTool}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			runtime := &contextRuntime{sessionFn: func(_ context.Context, mcpID string, _ []string) (contextSession, error) {
				if mcpID != contextSourceMCPID {
					t.Fatalf("unexpected fallback to MCP %q", mcpID)
				}
				return contextSession{invoke: func(_ context.Context, tool string, _ map[string]any) (transport.ToolCallResult, error) {
					if calls >= len(tc.tools) || tc.tools[calls] != tool {
						t.Fatalf("unexpected tool %q after %d calls", tool, calls)
					}
					calls++
					if calls < len(tc.tools) {
						return contextTestResult(t, map[string]any{
							"contextSetIds": []string{"set-a"},
							"nextCursor":    "next-page",
						}), nil
					}
					return contextTestResult(t, map[string]any{
						"success":   false,
						"errorCode": "ENTERPRISE_NOT_ENABLED",
						"errorMsg":  "The selected enterprise has not enabled this product",
					}), nil
				}}, nil
			}}

			command := newContextSetListCommand(runtime)
			if len(tc.args) > 0 {
				command = newContextCommandWithRuntime(runtime)
				tc.args = append([]string{"search"}, tc.args...)
			}
			command.SetArgs(tc.args)
			err := corecmd.ExecuteForTest(command)
			if err == nil || calls != len(tc.tools) {
				t.Fatalf("execution error = %v, tool calls = %d, want %d", err, calls, len(tc.tools))
			}
			info := errorInfoFromExecutionError(err)
			if info.Message != message || info.UpstreamCode != "ENTERPRISE_NOT_ENABLED" ||
				info.ExitCode != apperrors.ExitCodeAPI || info.Retryable {
				t.Fatalf("unexpected CLI error: %+v", info)
			}
		})
	}
}

func TestCrossPlatformCoverageContextIdempotentWriteReusesKeyAfterUnknownResult(t *testing.T) {
	const key = "dws-context-add-retry-test"
	args := map[string]any{"contextSetId": "cs-test", "idempotencyKey": key, "expectedGeneration": 2}
	calls := 0
	session := contextSession{invoke: func(_ context.Context, tool string, got map[string]any) (transport.ToolCallResult, error) {
		if tool != contextSourceAddTool || got["idempotencyKey"] != key || got["expectedGeneration"] != 2 {
			t.Fatalf("retry changed request: %q %v", tool, got)
		}
		calls++
		if calls == 1 {
			return transport.ToolCallResult{}, apperrors.NewAPI("execution result unknown", apperrors.WithReason("published_mcp_execution_unknown"))
		}
		return contextTestResult(t, map[string]any{"success": true, "result": map[string]any{"status": "ACCEPTED"}}), nil
	}}
	result, err := session.callIdempotent(context.Background(), contextSourceAddTool, args)
	if err != nil || calls != 2 || result["status"] != "ACCEPTED" {
		t.Fatalf("idempotent retry = %v, %v; calls=%d", result, err, calls)
	}
}

func TestCrossPlatformCoverageContextClassifiesStructuredAndObjectContent(t *testing.T) {
	for _, response := range []transport.ToolCallResult{
		{StructuredContent: map[string]any{"error": "permission denied"}},
		{StructuredContent: map[string]any{"success": "false", "message": "permission denied"}},
		{Content: map[string]any{"error": "permission denied"}},
	} {
		if _, err := contextBusinessResult(response); err == nil {
			t.Fatalf("business error %v was accepted", response)
		}
	}
	got, err := contextBusinessResult(transport.ToolCallResult{Content: map[string]any{"contextSetIds": []any{"set-a"}}})
	if err != nil {
		t.Fatalf("object content was rejected: %v", err)
	}
	ids, ok := got["contextSetIds"].([]any)
	if !ok || len(ids) != 1 || ids[0] != "set-a" {
		t.Fatalf("object content = %v", got)
	}
}

func TestCrossPlatformCoverageContextSourceEndpointFollowsConfiguredEnvironment(t *testing.T) {
	for _, tc := range []struct{ name, base, input, want string }{
		{"production", "", "https://pre-mcp-gw.dingtalk.com/server/source?key=secret", "https://mcp-gw.dingtalk.com/server/source?key=secret"},
		{"pre-release", "https://pre-mcp.dingtalk.com", "https://mcp-gw.dingtalk.com/server/source?key=secret", "https://pre-mcp-gw.dingtalk.com/server/source?key=secret"},
		{"international", "https://mcp.dingtalk.io", "https://mcp-gw.dingtalk.com/server/source?key=secret", "https://mcp-gw.dingtalk.io/server/source?key=secret"},
		{"international pre-release", "https://pre-mcp.dingtalk.io", "https://mcp-gw.dingtalk.com/server/source?key=secret", "https://pre-mcp-gw.dingtalk.io/server/source?key=secret"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			configDir := t.TempDir()
			t.Setenv("DWS_CONFIG_DIR", configDir)
			if tc.base != "" {
				if err := os.WriteFile(filepath.Join(configDir, "mcp_url"), []byte(tc.base), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			got, err := contextSourceEndpointForActiveEnvironment(tc.input)
			if err != nil || got != tc.want {
				t.Fatalf("source endpoint %q = %q, %v; want %q", tc.input, got, err, tc.want)
			}
		})
	}
	configDir := t.TempDir()
	t.Setenv("DWS_CONFIG_DIR", configDir)
	for _, endpoint := range []string{"http://mcp-gw.dingtalk.com/server/source", "https://other.example/server/source", "https://user@pre-mcp-gw.dingtalk.com/server/source"} {
		if _, err := contextSourceEndpointForActiveEnvironment(endpoint); err == nil {
			t.Fatalf("untrusted source endpoint %q was accepted", endpoint)
		}
	}
	if err := os.WriteFile(filepath.Join(configDir, "mcp_url"), []byte("https://other.example"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := contextSourceEndpointForActiveEnvironment("https://mcp-gw.dingtalk.com/server/source"); err == nil {
		t.Fatal("untrusted configured MCP gateway was accepted")
	}
}

func TestCrossPlatformCoverageContextSourceMetaFollowsConfiguredEnvironment(t *testing.T) {
	for _, tc := range []struct {
		name, base, business, host, want string
	}{
		{"production", "", `{"result":{"mcpURL":"https://pre-mcp-gw.dingtalk.com/server/source?key=secret"}}`, "mcp-gw.dingtalk.com", "https://mcp-gw.dingtalk.com/server/source?key=secret"},
		{"pre-release", "https://pre-mcp.dingtalk.com", `{"result":{"mcpURL":"https://mcp-gw.dingtalk.com/server/source?key=secret"}}`, "pre-mcp-gw.dingtalk.com", "https://pre-mcp-gw.dingtalk.com/server/source?key=secret"},
		{"denied", "https://pre-mcp.dingtalk.com", `{"success":false,"errorCode":"DENIED"}`, "pre-mcp-gw.dingtalk.com", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			configDir := t.TempDir()
			t.Setenv("DWS_CONFIG_DIR", configDir)
			t.Setenv("DINGTALK_MCPDEV_MCP_URL", "")
			if tc.base != "" {
				if err := os.WriteFile(filepath.Join(configDir, "mcp_url"), []byte(tc.base), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			client := transport.NewClient(&http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
				if req.URL.Host != tc.host || !strings.HasPrefix(req.URL.Path, "/server/") {
					t.Fatalf("meta request URL = %s, want %s gateway", req.URL.String(), tc.host)
				}
				body, err := io.ReadAll(req.Body)
				if err != nil {
					t.Fatal(err)
				}
				if !strings.Contains(string(body), `"mcpId":"10780"`) || !strings.Contains(string(body), `"name":"get_mcp_server_url"`) {
					t.Fatalf("meta request omitted 10780 lookup: %s", body)
				}
				payload, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 3, "result": map[string]any{"content": []map[string]any{{"type": "text", "text": tc.business}}}})
				if err != nil {
					t.Fatal(err)
				}
				return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(string(payload))), Request: req}, nil
			})})
			got, err := contextSourceMCPEndpoint(t.Context(), client, "test-token", nil)
			if tc.want == "" {
				if err == nil {
					t.Fatal("business denial was accepted")
				}
				return
			}
			if err != nil || got != tc.want {
				t.Fatalf("source endpoint = %q, %v; want %q", got, err, tc.want)
			}
		})
	}
}

func TestCrossPlatformCoverageContextDiscoveryRetainsConfirmedPages(t *testing.T) {
	runtime := &contextRuntime{}
	queries := 0
	runtime.sessionFn = func(_ context.Context, mcpID string, scope []string) (contextSession, error) {
		if mcpID != contextSourceMCPID || len(scope) != 0 {
			t.Fatalf("unexpected session: %q %v", mcpID, scope)
		}
		return contextSession{invoke: func(_ context.Context, tool string, args map[string]any) (transport.ToolCallResult, error) {
			if tool != contextSetListTool || args["pageSize"] != contextPageSize {
				t.Fatalf("unexpected discovery call: %q %v", tool, args)
			}
			queries++
			if queries == 1 {
				if _, exists := args["cursor"]; exists {
					t.Fatal("first page has cursor")
				}
				return contextTestResult(t, map[string]any{"contextSetIds": []string{"set-a", "set-b"}, "nextCursor": "next"}), nil
			}
			if args["cursor"] != "next" {
				t.Fatalf("next cursor = %v", args["cursor"])
			}
			return transport.ToolCallResult{}, errors.New("page unavailable")
		}}, nil
	}
	listing, err := runtime.discoverSets(context.Background())
	if err == nil || listing.Pages != 1 || len(listing.IDs) != 2 || listing.IDs[0] != "set-a" {
		t.Fatalf("partial discovery = %+v, %v", listing, err)
	}
	result, err := contextSetListPartial(listing, err)
	if err != nil || result.Outcome() != output.OutcomePartialFailure {
		t.Fatalf("partial output = %v, %v", result, err)
	}
}

func TestCrossPlatformCoverageContextSourceStatusContinuesAfterEmptyFilteredPage(t *testing.T) {
	runtime := &contextRuntime{}
	pages := 0
	runtime.sessionFn = func(_ context.Context, mcpID string, scope []string) (contextSession, error) {
		switch {
		case mcpID == contextSourceMCPID && len(scope) == 0:
			return contextSession{invoke: func(_ context.Context, tool string, _ map[string]any) (transport.ToolCallResult, error) {
				if tool != contextSetListTool {
					t.Fatalf("unexpected tool %q", tool)
				}
				return contextTestResult(t, map[string]any{"contextSetIds": []string{"set-a"}}), nil
			}}, nil
		case mcpID == contextSourceMCPID:
			if len(scope) != 1 || scope[0] != "set-a" {
				t.Fatalf("source scope = %v", scope)
			}
			return contextSession{invoke: func(_ context.Context, tool string, args map[string]any) (transport.ToolCallResult, error) {
				if tool != contextSourceStatusTool || args["contextSetId"] != "set-a" || args["pageSize"] != contextPageSize {
					t.Fatalf("unexpected source call: %q %v", tool, args)
				}
				filter, _ := args["sourceScopeIds"].([]any)
				if len(filter) != 1 || filter[0] != "source-1" {
					t.Fatalf("filter = %v", args["sourceScopeIds"])
				}
				pages++
				if pages == 1 {
					return contextTestResult(t, map[string]any{"sources": []any{}, "hasMore": true, "nextCursor": "next", "generation": 2, "learningGeneration": 1}), nil
				}
				if args["cursor"] != "next" {
					t.Fatalf("next cursor = %v", args["cursor"])
				}
				return contextTestResult(t, map[string]any{"sources": []any{map[string]any{"sourceScopeId": "source-1"}}, "hasMore": false, "generation": 2, "learningGeneration": 1}), nil
			}}, nil
		}
		return contextSession{}, fmt.Errorf("unexpected MCP ID %q", mcpID)
	}
	result, complete, err := runtime.sourcePages(context.Background(), contextSourceStatusTool, "set-a", []string{"source-1"})
	if !complete {
		t.Fatal("expected complete pagination")
	}
	if err != nil || len(result) != 2 || pages != 2 {
		t.Fatalf("pages = %v, %v; calls = %d", result, err, pages)
	}
}

func TestCrossPlatformCoverageContextSourceValidateAndAddUseHeaderVersionAndReceipts(t *testing.T) {
	const id = "cs_01M4YPWVQ5W42KHMCS9DT1H3CA"
	const nodeID = "DocFixtureBBBB000000000000000002"
	runtime := &contextRuntime{caller: contextDocumentTestCaller{nodeID: nodeID}}
	var calls []string
	runtime.sessionFn = func(_ context.Context, mcpID string, scope []string) (contextSession, error) {
		if len(scope) == 0 {
			t.Fatal("newly created space must not depend on eventually consistent discovery")
		}
		if mcpID != contextSourceMCPID || len(scope) != 1 || scope[0] != id {
			t.Fatalf("source session = %s %v", mcpID, scope)
		}
		return contextSession{invoke: func(_ context.Context, tool string, args map[string]any) (transport.ToolCallResult, error) {
			calls = append(calls, tool)
			if args["contextSetId"] != id {
				t.Fatalf("missing contextSetId body: %v", args)
			}
			switch tool {
			case contextSourceValidateTool:
				return contextTestResult(t, map[string]any{"success": true, "result": map[string]any{"status": "COMPILING", "generation": 2, "results": []any{map[string]any{"clientItemId": "doc-1", "status": "ALLOWED"}}}}), nil
			case contextSourceGetTool:
				return contextTestResult(t, map[string]any{"success": true, "result": map[string]any{"generation": 2, "sources": []any{}, "hasMore": false}}), nil
			case contextSourceAddTool:
				if args["expectedGeneration"] != 2 || !strings.HasPrefix(args["idempotencyKey"].(string), "dws-context-add-") {
					t.Fatalf("add version/key = %v", args)
				}
				return contextTestResult(t, map[string]any{"success": true, "result": map[string]any{"status": "ACCEPTED", "generation": 3, "results": []any{map[string]any{"clientItemId": "doc-1", "status": "ADDED", "sourceScopeId": "src-1"}}}}), nil
			default:
				return transport.ToolCallResult{}, fmt.Errorf("unexpected source tool %s", tool)
			}
		}}, nil
	}
	link := "https://alidocs.dingtalk.com/i/nodes/" + nodeID
	validate := newContextSourceValidateCommand(runtime)
	validate.SetArgs([]string{"--context-set", id, "--source", link})
	if err := corecmd.ExecuteForTest(validate); err != nil {
		t.Fatalf("validate = %v", err)
	}
	add := newContextSourceAddCommand(runtime)
	var addOutput bytes.Buffer
	add.SetOut(&addOutput)
	add.SetIn(strings.NewReader("yes\n"))
	add.SetArgs([]string{"--context-set", id, "--source", link})
	if err := corecmd.ExecuteForTest(add); err != nil {
		t.Fatalf("add = %v", err)
	}
	if _, _, err := output.EmitStoredResult(add); err != nil {
		t.Fatalf("emit add result = %v", err)
	}
	var envelope map[string]any
	if err := json.Unmarshal(addOutput.Bytes(), &envelope); err != nil || envelope["outcome"] != "pending" {
		t.Fatalf("add acceptance was treated as ready: %v, %s", err, addOutput.String())
	}
	operation := envelope["meta"].(map[string]any)["operation"].(map[string]any)
	if operation["next_command"] != "dws ec source status --context-set "+id+" --source-id src-1 --wait" {
		t.Fatalf("add did not target accepted source: %v", operation)
	}
	want := []string{contextSourceValidateTool, contextSourceGetTool, contextSourceAddTool}
	if len(calls) != len(want) {
		t.Fatalf("source calls = %v", calls)
	}
	for i := range want {
		if calls[i] != want[i] {
			t.Fatalf("source calls = %v", calls)
		}
	}
}

func TestCrossPlatformCoverageContextValidateReportsMixedReceipts(t *testing.T) {
	const id = "cs_01M4YPWVQ5W42KHMCS9DT1H3CA"
	runtime := &contextRuntime{caller: contextDocumentTestCaller{}}
	runtime.sessionFn = func(_ context.Context, mcpID string, scope []string) (contextSession, error) {
		if mcpID != contextSourceMCPID || len(scope) != 1 || scope[0] != id {
			t.Fatalf("source session = %q %v", mcpID, scope)
		}
		return contextSession{invoke: func(_ context.Context, tool string, _ map[string]any) (transport.ToolCallResult, error) {
			if tool != contextSourceValidateTool {
				t.Fatalf("unexpected tool %q", tool)
			}
			return contextTestResult(t, map[string]any{"success": true, "result": map[string]any{"results": []any{
				map[string]any{"clientItemId": "doc-1", "status": "ALLOWED"},
				map[string]any{"clientItemId": "doc-2", "status": "REJECTED", "errorCode": "INVALID_ARGUMENT"},
			}}}), nil
		}}, nil
	}
	cmd := newContextSourceValidateCommand(runtime)
	var stdout bytes.Buffer
	cmd.SetOut(&stdout)
	cmd.SetArgs([]string{"--context-set", id,
		"--source", "https://alidocs.dingtalk.com/i/nodes/DocFixtureAAAA000000000000000001",
		"--source", "https://alidocs.dingtalk.com/i/nodes/DocFixtureBBBB000000000000000002"})
	if err := corecmd.ExecuteForTest(cmd); err != nil {
		t.Fatalf("validate = %v", err)
	}
	if _, _, err := output.EmitStoredResult(cmd); err != nil {
		t.Fatalf("emit result = %v", err)
	}
	var envelope map[string]any
	if err := json.Unmarshal(stdout.Bytes(), &envelope); err != nil || envelope["outcome"] != "partial_failure" {
		t.Fatalf("mixed validation = %v, %s", err, stdout.String())
	}
	failed := envelope["data"].(map[string]any)["failed"].([]any)
	if len(failed) != 1 || failed[0].(map[string]any)["error"].(map[string]any)["upstream_code"] != "INVALID_ARGUMENT" {
		t.Fatalf("rejected item error code was lost: %s", stdout.String())
	}
}

func contextReadySourceForTest() map[string]any {
	steps := make([]any, 0, 5)
	for _, stage := range []string{"SOURCE_DISCOVERY", "DOCUMENT_CONVERSION", "SOURCE_SET", "WIKI_COMPILE", "VERSION_PUBLISH"} {
		steps = append(steps, map[string]any{"stage": stage, "status": "SUCCEEDED"})
	}
	return map[string]any{
		"status": "READY", "learningStatus": "READY", "algorithmStatus": "READY",
		"completeness": "COMPLETE", "progressSteps": steps,
		"readyArtifactCount": 1, "totalArtifactCount": 1,
		"failedArtifactCount": 0, "waitingArtifactCount": 0,
	}
}

func TestCrossPlatformCoverageContextSourceStatusSeparatesAcceptanceAndReady(t *testing.T) {
	partial := []map[string]any{{"status": "PARTIAL", "sources": []any{
		contextReadySourceForTest(),
		map[string]any{"status": "COMPILING", "learningStatus": "READY", "algorithmStatus": "COMPILING"},
	}}}
	state, err := contextSourceBuildState(partial, nil)
	if err != nil || state != "PARTIAL" {
		t.Fatalf("accepted/compiling state = %s, %v", state, err)
	}
	ready := []map[string]any{{"status": "READY", "sources": []any{
		contextReadySourceForTest(), contextReadySourceForTest(),
	}}}
	state, err = contextSourceBuildState(ready, nil)
	if err != nil || state != "READY" {
		t.Fatalf("ready state = %s, %v", state, err)
	}
	pending := contextReadySourceForTest()
	pending["learningStatus"] = "ACCEPTED"
	ready[0]["sources"] = []any{pending}
	state, err = contextSourceBuildState(ready, nil)
	if err != nil || state != "PENDING" {
		t.Fatalf("root ready before source ready = %s, %v", state, err)
	}
	ready[0]["sources"] = []any{map[string]any{"status": "FAILED", "learningStatus": "FAILED", "algorithmStatus": "FAILED"}}
	state, err = contextSourceBuildState(ready, nil)
	if err != nil || state != "FAILED" {
		t.Fatalf("failed state = %s, %v", state, err)
	}
	building := contextReadySourceForTest()
	building["progressSteps"].([]any)[4].(map[string]any)["status"] = "RUNNING"
	filtered := []map[string]any{{"status": "COMPILING", "sources": []any{building}}}
	state, err = contextSourceBuildState(filtered, nil)
	if err != nil || state != "COMPILING" {
		t.Fatalf("source before publish = %s, %v", state, err)
	}
	building["progressSteps"].([]any)[4].(map[string]any)["status"] = "SUCCEEDED"
	state, err = contextSourceBuildState(filtered, nil)
	if err != nil || state != "COMPILING" {
		t.Fatalf("source ready while space compiling = %s, %v", state, err)
	}
	filtered[0]["status"] = "READY"
	state, err = contextSourceBuildState(filtered, nil)
	if err != nil || state != "READY" {
		t.Fatalf("space and source after publish = %s, %v", state, err)
	}
	delete(building, "failedArtifactCount")
	state, err = contextSourceBuildState(filtered, nil)
	if err != nil || state != "PENDING" {
		t.Fatalf("missing artifact count cannot prove ready = %s, %v", state, err)
	}
	building["failedArtifactCount"] = 0
	delete(building, "readyArtifactCount")
	state, err = contextSourceBuildState(filtered, nil)
	if err != nil || state != "PENDING" {
		t.Fatalf("missing ready count cannot prove ready = %s, %v", state, err)
	}
	filtered[0]["sources"] = []any{}
	state, err = contextSourceBuildState(filtered, nil)
	if err != nil || state != "PENDING" {
		t.Fatalf("missing source cannot prove ready = %s, %v", state, err)
	}
}

func TestCrossPlatformCoverageContextWaitTimeoutReturnsPending(t *testing.T) {
	const id = "cs_01M4YPWVQ5W42KHMCS9DT1H3CA"
	runtime := &contextRuntime{}
	runtime.sessionFn = func(_ context.Context, mcpID string, scope []string) (contextSession, error) {
		if mcpID != contextSourceMCPID || len(scope) != 1 || scope[0] != id {
			t.Fatalf("status session = %s %v", mcpID, scope)
		}
		return contextSession{invoke: func(_ context.Context, tool string, _ map[string]any) (transport.ToolCallResult, error) {
			if tool != contextSourceStatusTool {
				t.Fatalf("status tool = %s", tool)
			}
			return contextTestResult(t, map[string]any{"success": true, "result": map[string]any{"status": "COMPILING", "hasMore": false,
				"sources": []any{map[string]any{"sourceScopeId": "src-1", "status": "LEARNING", "learningStatus": "ACCEPTED"}}}}), nil
		}}, nil
	}
	result, err := runtime.waitSourceStatus(context.Background(), id, []string{"src-1"}, time.Millisecond)
	if err != nil || result.Outcome() != output.OutcomePending {
		t.Fatalf("wait timeout = %v, %v", result, err)
	}
	if err := output.ValidateResult(result); err != nil {
		t.Fatalf("invalid pending output: %v", err)
	}
	var encoded strings.Builder
	cmd := newContextSourceStatusCommand(runtime)
	cmd.SetOut(&encoded)
	if _, err := output.EmitResult(cmd, result); err != nil {
		t.Fatalf("emit pending result: %v", err)
	}
	command := newContextSourceStatusCommand(runtime)
	var stdout bytes.Buffer
	command.SetOut(&stdout)
	command.SetArgs([]string{"--context-set", id, "--source-id", "src-1", "--wait", "--wait-timeout", "1"})
	if err := corecmd.ExecuteForTest(command); err != nil {
		t.Fatalf("status --wait command = %v", err)
	}
	if _, _, err := output.EmitStoredResult(command); err != nil {
		t.Fatalf("emit stored wait result = %v", err)
	}
	var envelope map[string]any
	if err := json.Unmarshal(stdout.Bytes(), &envelope); err != nil {
		t.Fatalf("wait JSON = %v: %s", err, stdout.String())
	}
	if envelope["outcome"] != "pending" {
		t.Fatalf("wait outcome = %v", envelope["outcome"])
	}
	meta, _ := envelope["meta"].(map[string]any)
	operation, _ := meta["operation"].(map[string]any)
	if operation["timed_out"] != true {
		t.Fatalf("wait operation = %v", operation)
	}
}

func TestCrossPlatformCoverageContextGenerationAcceptsDecodedIntegerForms(t *testing.T) {
	for _, value := range []any{int(0), int64(0), float64(0), json.Number("0")} {
		generation, err := contextPagesGeneration([]map[string]any{{"generation": value}, {"generation": value}})
		if err != nil || generation != 0 {
			t.Fatalf("generation %T = %d, %v", value, generation, err)
		}
	}
	for _, value := range []any{"0", float64(0.5), json.Number("-1")} {
		if _, err := contextPagesGeneration([]map[string]any{{"generation": value}}); err == nil {
			t.Fatalf("invalid generation %T accepted", value)
		}
	}
}

func TestCrossPlatformCoverageContextAddRefreshesGenerationAfterVersionConflict(t *testing.T) {
	const id = "cs_01M4YPWVQ5W42KHMCS9DT1H3CA"
	runtime := &contextRuntime{}
	var calls []string
	var keys []string
	gets := 0
	adds := 0
	session := contextSession{invoke: func(_ context.Context, tool string, args map[string]any) (transport.ToolCallResult, error) {
		calls = append(calls, tool)
		switch tool {
		case contextSourceGetTool:
			gets++
			return contextTestResult(t, map[string]any{"success": true, "result": map[string]any{"generation": gets - 1, "sources": []any{}, "hasMore": false}}), nil
		case contextSourceAddTool:
			adds++
			keys = append(keys, args["idempotencyKey"].(string))
			if args["expectedGeneration"] != adds-1 {
				t.Fatalf("expectedGeneration = %v", args["expectedGeneration"])
			}
			if adds == 1 {
				return contextTestResult(t, map[string]any{"success": false, "errorCode": "VERSION_CONFLICT", "errorMsg": "stale"}), nil
			}
			return contextTestResult(t, map[string]any{"success": true, "result": map[string]any{"status": "ACCEPTED", "results": []any{map[string]any{"clientItemId": "doc-1", "status": "ADDED"}}}}), nil
		}
		return transport.ToolCallResult{}, fmt.Errorf("unexpected tool %s", tool)
	}}
	runtime.sessionFn = func(_ context.Context, mcpID string, scope []string) (contextSession, error) {
		if mcpID != contextSourceMCPID || len(scope) != 1 || scope[0] != id {
			t.Fatalf("source session = %s %v", mcpID, scope)
		}
		return session, nil
	}
	result, err := runtime.addDocumentSources(context.Background(), session, id, []any{map[string]any{"clientItemId": "doc-1"}})
	if err != nil || result["status"] != "ACCEPTED" || gets != 2 || adds != 2 || keys[0] == keys[1] {
		t.Fatalf("conflict retry = %v, %v, gets=%d adds=%d keys=%v", result, err, gets, adds, keys)
	}
	want := []string{contextSourceGetTool, contextSourceAddTool, contextSourceGetTool, contextSourceAddTool}
	if len(calls) != len(want) {
		t.Fatalf("calls = %v", calls)
	}
	for i := range want {
		if calls[i] != want[i] {
			t.Fatalf("calls = %v", calls)
		}
	}
}

func TestCrossPlatformCoverageContextDocumentRejectsUnverifiedURLs(t *testing.T) {
	if id, err := contextDocumentID("https://pre-alidocs.dingtalk.com/i/nodes/DocFixtureAAAA000000000000000001?utm_scene=person_space"); err != nil || id != "DocFixtureAAAA000000000000000001" {
		t.Fatalf("pre-release document URL = %q, %v", id, err)
	}
	for _, url := range []string{
		"http://alidocs.dingtalk.com/i/nodes/DocFixtureAAAA000000000000000001",
		"https://evil.example/i/nodes/DocFixtureAAAA000000000000000001",
		"https://alidocs.dingtalk.com/i/folders/DocFixtureAAAA000000000000000001",
		"https://alidocs.dingtalk.com/i/nodes/bad",
	} {
		if _, err := contextDocumentID(url); err == nil {
			t.Fatalf("unsupported source URL accepted: %s", url)
		}
	}
}

type contextRoundTripFunc func(*http.Request) (*http.Response, error)

func (f contextRoundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func TestCrossPlatformCoverageDiscoverIdentityMCPEndpointRetriesTransientRequestError(t *testing.T) {
	const metaEndpoint = "https://mcp-gw.dingtalk.com/server/meta"
	jsonOK := func(body string) *http.Response {
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       io.NopCloser(strings.NewReader(body)),
		}
	}

	t.Run("retries transient timeout and succeeds", func(t *testing.T) {
		attempts := 0
		base := transport.NewClient(&http.Client{Transport: contextRoundTripFunc(func(req *http.Request) (*http.Response, error) {
			attempts++
			if attempts == 1 {
				return nil, context.DeadlineExceeded
			}
			var rpcReq struct {
				ID any `json:"id"`
			}
			body, _ := io.ReadAll(req.Body)
			_ = json.Unmarshal(body, &rpcReq)
			idBytes, _ := json.Marshal(rpcReq.ID)
			return jsonOK(fmt.Sprintf(`{"jsonrpc":"2.0","id":%s,"result":{"content":[{"type":"text","text":"{\"mcpURL\":\"https://mcp-gw.dingtalk.com/server/runner-1\"}"}]}}`, idBytes)), nil
		})})
		res, err := callIdentityMCPEndpoint(context.Background(), base, metaEndpoint, xiaodingRunnerMCPID)
		if err != nil || attempts != 2 || len(res.Blocks) == 0 {
			t.Fatalf("callIdentityMCPEndpoint = (%+v, %v), attempts=%d", res, err, attempts)
		}
	})

	t.Run("does not retry non-request HTTP auth failure", func(t *testing.T) {
		attempts := 0
		base := transport.NewClient(&http.Client{Transport: contextRoundTripFunc(func(*http.Request) (*http.Response, error) {
			attempts++
			return &http.Response{
				StatusCode: http.StatusUnauthorized,
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body:       io.NopCloser(strings.NewReader(`{"error":"unauthorized"}`)),
			}, nil
		})})
		if _, err := callIdentityMCPEndpoint(context.Background(), base, metaEndpoint, xiaodingRunnerMCPID); err == nil || attempts != 1 {
			t.Fatalf("expected immediate auth failure without retry, err=%v attempts=%d", err, attempts)
		}
	})

	t.Run("does not add retries for a permanent request failure", func(t *testing.T) {
		attempts := 0
		base := transport.NewClient(&http.Client{Transport: contextRoundTripFunc(func(*http.Request) (*http.Response, error) {
			attempts++
			return nil, errors.New("invalid request")
		})}).WithMaxRetries(0)
		if _, err := callIdentityMCPEndpoint(t.Context(), base, metaEndpoint, xiaodingRunnerMCPID); err == nil || attempts != 1 {
			t.Fatalf("expected one attempt, err=%v attempts=%d", err, attempts)
		}
	})

	t.Run("stops retrying on context cancellation during backoff", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		attempts := 0
		base := transport.NewClient(&http.Client{Transport: contextRoundTripFunc(func(*http.Request) (*http.Response, error) {
			attempts++
			cancel()
			return nil, context.DeadlineExceeded
		})})
		if _, err := callIdentityMCPEndpoint(ctx, base, metaEndpoint, xiaodingRunnerMCPID); !errors.Is(err, context.Canceled) || attempts != 1 {
			t.Fatalf("expected cancel stop, err=%v attempts=%d", err, attempts)
		}
	})

	t.Run("exhausts retries on persistent request timeout", func(t *testing.T) {
		attempts := 0
		base := transport.NewClient(&http.Client{Transport: contextRoundTripFunc(func(*http.Request) (*http.Response, error) {
			attempts++
			return nil, context.DeadlineExceeded
		})})
		if _, err := callIdentityMCPEndpoint(context.Background(), base, metaEndpoint, xiaodingRunnerMCPID); err == nil || attempts != 3 {
			t.Fatalf("expected 3 total attempts, err=%v attempts=%d", err, attempts)
		}
	})
}

func TestCrossPlatformCoverageContextSpaceListDocumentsPagingModes(t *testing.T) {
	root := newECTrialTestRoot()
	tool := schemaContractPayloadForBoundCanonicals(t, root, "ec.set_list").Tools["ec.set_list"]
	assertSchemaContractConstraintGroup(t, tool, "mutually_exclusive", []string{"space-type", "page-size"})
	assertSchemaContractConstraintGroup(t, tool, "mutually_exclusive", []string{"space-type", "cursor"})

	for _, flag := range []string{"page-size", "cursor"} {
		t.Run(flag, func(t *testing.T) {
			runtime := &contextRuntime{sessionFn: func(context.Context, string, []string) (contextSession, error) {
				t.Fatal("invalid paging mode called MCP")
				return contextSession{}, nil
			}}
			cmd := newContextSetListCommand(runtime)
			cmd.SetArgs([]string{"--space-type", "TEAM", "--" + flag, "1"})
			err := corecmd.ExecuteForTest(cmd)
			var typed *apperrors.Error
			if !errors.As(err, &typed) || typed.Category != apperrors.CategoryValidation ||
				!strings.Contains(err.Error(), "--space-type") || !strings.Contains(err.Error(), "--"+flag) {
				t.Fatalf("paging conflict should identify both parameters: %v", err)
			}
		})
	}
}
