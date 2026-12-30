package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	authpkg "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/auth"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/requestmeta"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/runtimecontext"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/testseam"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/transport"
)

func TestCrossPlatformCoverageContextFixedGateway(t *testing.T) {
	t.Setenv(envDWSAgentVersion, "1.2.3")
	t.Setenv(envDWSAgentExt, `{"ua":"ec-test"}`)
	testseam.Swap(t, &runtimeContextResolve, func() runtimecontext.Result { return runtimecontext.ReadyResultForTest("ec-fixture") })
	ctx := context.WithValue(t.Context(), delegatorContextKey{}, delegatorSnapshot{userID: "test-user", corpID: "test-corp"})
	for _, tc := range []struct{ name, base, want string }{
		{"production", "", "https://mcp-gw.dingtalk.com/server/10780"},
		{"pre-release", "https://pre-mcp.dingtalk.com", "https://pre-mcp-gw.dingtalk.com/server/10780"},
		{"international", "https://mcp.dingtalk.io", "https://mcp-gw.dingtalk.io/server/10780"},
		{"international pre-release", "https://pre-mcp.dingtalk.io", "https://pre-mcp-gw.dingtalk.io/server/10780"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			t.Setenv("DWS_CONFIG_DIR", dir)
			stubContextRunnerPrefetch(t, 1)
			if tc.base != "" {
				if err := os.WriteFile(filepath.Join(dir, "mcp_url"), []byte(tc.base), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			var methods []string
			client := transport.NewClient(&http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
				if r.URL.String() != tc.want || r.Header.Get("Authorization") != "Bearer synthetic-token" || r.Header.Get(contextScopeHeader) != "set-a,set-b" {
					t.Fatalf("unexpected gateway, identity or scope on %s", r.URL.Path)
				}
				var req struct {
					ID     json.RawMessage
					Method string
					Params struct{ Name string }
				}
				if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
					t.Fatal(err)
				}
				for _, name := range []string{runtimecontext.HeaderName, transport.HeaderAgentVersion, transport.HeaderAgentExt, "x-dingtalk-source", "x-dingtalk-scenario-code"} {
					if r.Header.Get(name) == "" {
						t.Errorf("%s missing %s", req.Method, name)
					}
				}
				methods = append(methods, req.Method)
				result := `{"tools":[{"name":"context_set_metadata_get","inputSchema":{"type":"object","properties":{"contextSetId":{"type":"string"}}}}]}`
				if req.Method == "tools/call" {
					if r.Header.Get(requestmeta.DelegatorUserIDHeader) != "test-user" || r.Header.Get(requestmeta.DelegatorCorpIDHeader) != "test-corp" || r.Header.Get(transport.HeaderExecutionId) == "" {
						t.Error("missing Runner invocation headers")
					}
					if req.Params.Name != contextSetMetadataTool {
						t.Fatalf("unexpected MCP tool %q", req.Params.Name)
					}
					result = `{"structuredContent":{"success":true,"result":{"contextSetId":"set-a"}}}`
				}
				body := fmt.Sprintf(`{"jsonrpc":"2.0","id":%s,"result":%s}`, req.ID, result)
				return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(body))}, nil
			})})
			runtime := &contextRuntime{runner: &runtimeRunner{transport: client}, flags: &GlobalFlags{Token: "synthetic-token"}}
			session, err := runtime.session(t.Context(), contextSourceMCPID, []string{"set-a", "set-b"})
			if err != nil || len(methods) != 0 {
				t.Fatalf("opening session made requests %v or failed: %v", methods, err)
			}
			got, err := session.call(ctx, contextSetMetadataTool, map[string]any{"contextSetId": "set-a"})
			if err != nil || got["contextSetId"] != "set-a" || strings.Join(methods, ",") != "tools/list,tools/call" {
				t.Fatalf("fixed endpoint call: %v, %v, %v", methods, got, err)
			}
		})
	}
}

func TestCrossPlatformCoverageContextMCPBusinessResultsRejectInvalidShapes(t *testing.T) {
	failure := map[string]any{"success": false, "errorCode": "SOURCE_FORBIDDEN", "traceId": "trace-fixture"}
	for _, tc := range []struct {
		name, reason string
		result       transport.ToolCallResult
	}{
		{"structured business failure", "context_business_error", transport.ToolCallResult{IsError: true, StructuredContent: failure}},
		{"object business failure", "context_business_error", transport.ToolCallResult{IsError: true, Content: failure}},
		{"auth failure", "not_configured", transport.ToolCallResult{IsError: true, Content: map[string]any{"message": "Missing service_id or access_key"}}},
		{"transport failure", "context_tool_error", transport.ToolCallResult{IsError: true, Content: map[string]any{"message": "declined"}}},
		{"non-object JSON", "context_invalid_response", transport.ToolCallResult{Blocks: []transport.ContentBlock{{Type: "text", Text: "[1]"}}}},
		{"malformed text", "context_invalid_response", transport.ToolCallResult{Blocks: []transport.ContentBlock{{Type: "image"}, {Type: "text", Text: "not-json"}}}},
		{"invalid structured object", "context_invalid_response", transport.ToolCallResult{StructuredContent: map[string]any{"bad": make(chan int)}}},
		{"invalid structured error", "context_invalid_response", transport.ToolCallResult{IsError: true, StructuredContent: map[string]any{"bad": make(chan int)}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			payload, err := contextBusinessPayload(tc.result)
			typed := requireContextReason(t, err, tc.reason)
			if payload != nil || (tc.reason == "context_business_error" && (typed.ServerDiag.TraceID != "trace-fixture" || typed.ServerDiag.ServerErrorCode != "SOURCE_FORBIDDEN")) {
				t.Fatalf("invalid business payload or diagnostics: %v %v", payload, typed)
			}
		})
	}
	if _, err := (contextSession{}).call(t.Context(), contextSetListTool, nil); err == nil {
		t.Fatal("zero-value session returned a business result")
	}
	if _, err := contextCompleteAddPayload(transport.ToolCallResult{}); err == nil {
		t.Fatal("empty resource add receipt accepted")
	}
	got, err := contextCompleteAddPayload(contextTestResult(t, map[string]any{"success": true, "result": map[string]any{"traceId": "receipt-trace"}}))
	if err != nil || got["traceId"] != "receipt-trace" {
		t.Fatalf("receipt trace missing: %v %v", got, err)
	}
}

func TestCrossPlatformCoverageContextManifestRejectsUnsupportedSourceFields(t *testing.T) {
	for _, tc := range []struct{ raw, want string }{
		{`{"sourceType":"DOCUMENT","platform":"DINGTALK","sourceIds":["doc"],"SOURCEUID":4}`, "sourceUid"},
		{`{"sourceType":"TODO","platform":"BUSINESS_SYSTEM","sourceIds":["123"]}`, "BUSINESS_SYSTEM"},
		{`{"sourceType":"FEISHU_ARCHIVE","platform":"FEISHU","resourceDomain":"UNKNOWN","sourceIds":["doc"]}`, "resourceDomain"},
		{`{"sourceType":"FILE","platform":"DINGTALK","sourceIds":["doc"]}`, "ec put"},
		{`{"sourceType":"DOCUMENT","platform":"UNKNOWN","sourceIds":["doc"]}`, "组合"},
		{`{"sourceType":"DOCUMENT_DIRECTORY","platform":"DINGTALK","sourceIds":["doc"],"workspaceKey":""}`, "workspaceKey"},
		{`{"sourceType":"MAIL","platform":"DINGTALK","mailboxId":"box","sourceIds":[]}`, "MAIL 选择项"},
		{`{"sourceType":"MAIL","platform":"DINGTALK","mailboxId":"box","sourceIds":["m"],"startDateTime":"2026-01-01T00:00:00Z"}`, "folderIds"},
		{`{"sourceType":"FEISHU_ARCHIVE","platform":"FEISHU","resourceDomain":"CALENDAR","sourceIds":["e"]}`, "calendarId"},
		{`{"sourceType":"FEISHU_ARCHIVE","platform":"FEISHU","resourceDomain":"CALENDAR","calendarId":"cal","startDateTime":"bad","endDateTime":"bad"}`, "RFC3339"},
		{`{"sourceType":"FEISHU_ARCHIVE","platform":"FEISHU","resourceDomain":"WIKI","sourceIds":[]}`, "sourceIds"},
	} {
		t.Run(tc.want, func(t *testing.T) {
			got, err := contextReadSources(contextManifest(t, "["+tc.raw+"]"))
			if err == nil || !strings.Contains(err.Error(), tc.want) || len(got) != 0 {
				t.Fatalf("invalid source produced %v, %v", got, err)
			}
		})
	}
}

func TestCrossPlatformCoverageContextACLRejectsUnverifiedBindings(t *testing.T) {
	for _, payload := range []map[string]any{
		nil,
		{"contractVersion": 1, "accessVersion": 8, "committedAccessVersion": 9, "outcome": "COMMITTED", "organizationWideEnabled": true, "grantIds": []any{}},
	} {
		requireContextReason(t, contextACLValidateReceipt(payload), "context_output_contract_missing")
	}
	for _, tc := range []struct {
		name, reason string
		observe      func(int) (map[string]any, error)
		wantCalls    int
	}{
		{"unavailable", "fixture_unavailable", func(int) (map[string]any, error) {
			return nil, apperrors.NewAPI("fixture unavailable", apperrors.WithReason("fixture_unavailable"))
		}, 1},
		{"malformed version", "context_output_contract_missing", func(int) (map[string]any, error) { return map[string]any{"contractVersion": 2}, nil }, 1},
		{"malformed binding", "context_output_contract_missing", func(int) (map[string]any, error) { return aclRegressionPage([]any{false}, ""), nil }, 1},
		{"missing binding", "context_management_input_invalid", func(int) (map[string]any, error) { return aclRegressionPage([]any{}, ""), nil }, 1},
		{"cyclic cursor", "context_output_contract_missing", func(i int) (map[string]any, error) { return aclRegressionPage([]any{}, fmt.Sprint(i%2)), nil }, 3},
		{"page cap", "context_output_contract_missing", func(i int) (map[string]any, error) { return aclRegressionPage([]any{}, fmt.Sprint(i)), nil }, 100},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			s := contextSession{invoke: func(_ context.Context, tool string, args map[string]any) (transport.ToolCallResult, error) {
				calls++
				if tool != contextACLListTool || args["contextSetId"] != "set-a" {
					t.Fatalf("invalid binding lookup: %s %v", tool, args)
				}
				page, err := tc.observe(calls)
				if err != nil {
					return transport.ToolCallResult{}, err
				}
				return contextTestResult(t, page), nil
			}}
			_, _, err := contextACLFindBinding(t.Context(), s, "set-a", "grant-a", nil)
			requireContextReason(t, err, tc.reason)
			if calls != tc.wantCalls {
				t.Fatalf("got %d binding queries, want %d", calls, tc.wantCalls)
			}
		})
	}
	s := contextSession{invoke: func(context.Context, string, map[string]any) (transport.ToolCallResult, error) {
		return contextTestResult(t, aclRegressionPage([]any{map[string]any{"grantId": "grant-a", "spaceRole": "UNKNOWN"}}, "")), nil
	}}
	args := map[string]any{"contextSetId": "set-a", "grantId": "grant-a", "contentVisibility": "ALL"}
	requireContextReason(t, contextACLPrepareUpdate(t.Context(), s, args), "context_output_contract_missing")
	if args["bindings"] != nil {
		t.Fatalf("malformed binding produced an update: %v", args)
	}
}

func aclRegressionPage(items []any, next string) map[string]any {
	return map[string]any{"contractVersion": 1, "accessVersion": 8, "items": items, "nextCursor": next, "hasMore": next != ""}
}

func TestCrossPlatformCoverageContextMemoryAndRecommendationsLeaveInvalidFilesUntouched(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "context"), 0700); err != nil {
		t.Fatal(err)
	}
	other := t.TempDir()
	if err := os.WriteFile(filepath.Join(other, "file"), []byte("owned"), 0600); err != nil {
		t.Fatal(err)
	}
	_, err := initializeContextMemory(filepath.Join(other, "file"), false, false)
	requireContextReason(t, err, "context_init_io_failed")
	// A path containing NUL fails lookup on every platform.
	_, err = ensureContextMemoryFile(other, "memory\x00.md", "sample", false, false)
	requireContextReason(t, err, "context_init_io_failed")
	_, err = initializeContextMemory(filepath.Join(other, "file"), true, false)
	requireContextReason(t, err, "context_init_io_failed")
	_, err = ensureContextMemoryFile(filepath.Join(other, "file"), "memory.md", "sample", false, false)
	requireContextReason(t, err, "context_init_io_failed")
	if err := os.Remove(filepath.Join(dir, "context")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "context"), []byte("owned"), 0600); err != nil {
		t.Fatal(err)
	}
	_, err = initializeContextMemory(dir, false, false)
	requireContextReason(t, err, "context_init_invalid_directory")
	got, err := os.ReadFile(filepath.Join(dir, "context"))
	if err != nil || string(got) != "owned" {
		t.Fatalf("existing path changed: %q %v", got, err)
	}
	_, err = ensureContextMemoryFile(t.TempDir(), "memory.md", strings.Repeat("x", (1<<20)+1), true, false)
	requireContextReason(t, err, "context_init_io_failed")
	for _, tc := range []struct{ name, row string }{
		{"empty title", `{"name":"","description":"description","materials":[{"sourceType":"DOC","sourceId":"doc"}]}`},
		{"bad source", `{"name":"name","description":"description","materials":[{"sourceType":"UNKNOWN","sourceId":"doc"}]}`},
		{"bad name type", `{"name":"name","description":"description","materials":[{"sourceType":"DOC","sourceId":"doc","sourceName":23}]}`},
		{"bad URL type", `{"name":"name","description":"description","materials":[{"sourceType":"DOC","sourceId":"doc","sourceUrl":{}}]}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := contextReadRecommendations(contextManifest(t, "["+tc.row+"]")); err == nil {
				t.Fatal("invalid recommendation accepted")
			}
		})
	}
}

func TestCrossPlatformCoverageContextUpgradePublishedSchemaAndWrongSpaceReceipt(t *testing.T) {
	const id = "9c5b6243-2bd3-4588-b98f-125858b2aeed"
	check := contextPublishedInputValidator(contextSpaceUpgradeTool)
	args := map[string]any{"contextSetId": "set-a", "learningMethods": []any{"emb"}}
	requireContextReason(t, check(args, map[string]any{}), "context_learning_upgrade_contract_unavailable")
	var schema map[string]any
	if err := json.Unmarshal([]byte(`{"type":"object","properties":{"contextSetId":{"type":"string"},"learningMethods":{"type":"array","items":{"type":"string"}}}}`), &schema); err != nil {
		t.Fatal(err)
	}
	if err := check(args, schema); err != nil {
		t.Fatal(err)
	}
	runtime := contextStubSession(t, func(string, map[string]any) (transport.ToolCallResult, error) {
		return contextTestResult(t, map[string]any{"contextSetId": "other", "learningMethods": []any{"emb", "wiki"}}), nil
	})
	got, exit := contextGuidanceRunRoot(t, runtime, "space", "upgrade", "--context-set", id, "--learning-method", "emb", "--learning-method", "wiki", "--yes")
	if exit == 0 || got["outcome"] != "failure" {
		t.Fatalf("accepted wrong space upgrade receipt: %v", got)
	}
}

func TestCrossPlatformCoverageContextMetadataAndPageArgumentBoundaries(t *testing.T) {
	for _, args := range [][]string{
		{"mkdir", "--name", "fixture", "--space-type", "wrong", "--yes"},
		{"mkdir", "--name", "fixture", "--wiki-learning-instructions=", "--yes"},
		{"add-resource", "--context-set", "set-a", "--source", contextTestDocumentLink, "--space-type", "wrong", "--yes"},
		{"read", "--read-ref", "opaque", "--max-bytes", "0"},
		{"read", "--read-ref", "opaque", "--context-set", "set-a"},
		{"task", "refresh-policy", "update", "--context-set", "a,b", "--platform", "DINGTALK", "--source-type", "TODO", "--interval-minutes", "60", "--enabled=true", "--yes"},
		{"material", "recall", "--question", strings.Repeat("a", 2001), "--questioner", "123456", "--source-type", "DOC"},
	} {
		runtime := contextStubSession(t, func(string, map[string]any) (transport.ToolCallResult, error) {
			t.Fatal("invalid command called MCP")
			return transport.ToolCallResult{}, nil
		})
		if got, exit := contextGuidanceRunRoot(t, runtime, args...); exit == 0 || got["outcome"] != "failure" {
			t.Fatalf("accepted invalid %s: %v", args[0], got)
		}
	}
	_, err := contextLearningPage(map[string]any{"contextSetId": "other"}, map[string]any{"contextSetId": "9c5b6243-2bd3-4588-b98f-125858b2aeed"}, "runtime")
	requireContextReason(t, err, "context_output_contract_missing")
	missing := errors.New("no published session")
	runtime := &contextRuntime{sessionFn: func(context.Context, string, []string) (contextSession, error) { return contextSession{}, missing }}
	for _, args := range [][]string{
		{"space", "upgrade", "--context-set", "9c5b6243-2bd3-4588-b98f-125858b2aeed", "--learning-method", "emb", "--learning-method", "wiki", "--yes"},
		{"task", "refresh-policy", "status", "--context-set", "9c5b6243-2bd3-4588-b98f-125858b2aeed"},
		{"material", "recall", "--question", "synthetic question", "--questioner", "123456", "--source-type", "DOC"},
	} {
		if got, exit := contextGuidanceRunRoot(t, runtime, args...); exit == 0 || got["outcome"] != "failure" {
			t.Fatalf("accepted unavailable session for %v: %v", args, got)
		}
	}
}

func TestCrossPlatformCoverageContextManagementRejectsWrongIdentityAndVersion(t *testing.T) {
	for _, tc := range []struct {
		name, tool string
		argv       []string
		reply      map[string]any
		fail       bool
	}{
		{"wrong ACL identity", contextACLGetTool, []string{"acl", "get"}, map[string]any{"contextSetId": "other"}, false},
		{"malformed ACL version", contextACLGetTool, []string{"acl", "get"}, map[string]any{"contextSetId": "set-a", "contractVersion": 2}, false},
		{"malformed ACL preflight version", contextACLGetTool, []string{"acl", "set", "--enabled=false", "--yes"}, map[string]any{"contextSetId": "set-a", "contractVersion": 2}, false},
		{"malformed commit", contextACLOrgTool, []string{"acl", "set", "--enabled=false", "--expected-access-version", "1", "--yes"}, map[string]any{"contextSetId": "set-a", "contractVersion": 1, "accessVersion": 2}, false},
		{"unavailable ACL", contextACLGetTool, []string{"acl", "get"}, nil, true},
		{"wrong refresh target", contextSetMetadataTool, []string{"task", "watch", "update", "--enabled=true", "--interval-minutes", "60", "--yes"}, map[string]any{"contextSetId": "other"}, false},
		{"wrong refresh generation", contextSetMetadataTool, []string{"task", "watch", "update", "--enabled=true", "--interval-minutes", "60", "--yes"}, map[string]any{"contextSetId": "set-a", "generation": "invalid"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			runtime := contextStubSession(t, func(tool string, args map[string]any) (transport.ToolCallResult, error) {
				calls++
				if tool != tc.tool || args["contextSetId"] != "set-a" {
					t.Fatalf("wrong management request: %s %v", tool, args)
				}
				if tc.fail {
					return transport.ToolCallResult{}, errors.New("tool unavailable")
				}
				return contextTestResult(t, tc.reply), nil
			})
			got, exit := contextGuidanceRunRoot(t, runtime, append(tc.argv, "--context-set", "set-a")...)
			if exit == 0 || got["outcome"] != "failure" || calls != 1 {
				t.Fatalf("invalid management response advanced: %v, calls=%d", got, calls)
			}
		})
	}
	missing := &contextRuntime{sessionFn: func(context.Context, string, []string) (contextSession, error) {
		return contextSession{}, errors.New("no ACL session")
	}}
	for _, argv := range [][]string{
		{"acl", "get", "--context-set", "set-a"},
		{"acl", "get", "--context-set", "a,b"},
		{"acl", "update", "--context-set", "set-a", "--grant-id", "bad/id", "--space-role", "SPACE_MEMBER", "--yes"},
		{"source", "rm", "--context-set", "set-a", "--source-id", strings.Repeat("a", 513), "--yes"},
		{"space", "edit", "--context-set", "set-a", "--wiki-learning-instructions", "", "--yes"},
	} {
		if got, exit := contextGuidanceRunRoot(t, missing, argv...); exit == 0 || got["outcome"] != "failure" {
			t.Fatalf("accepted invalid operation: %v", got)
		}
	}
}

func TestCrossPlatformCoverageContextMaterialRecallAndSaveRejectMissingReceipts(t *testing.T) {
	call := 0
	runtime := contextStubSession(t, func(tool string, args map[string]any) (transport.ToolCallResult, error) {
		call++
		if tool != contextRecallMaterialsTool || args["questioner"] != "123456" {
			t.Fatalf("recall left the requested scope: %s %v", tool, args)
		}
		if call == 2 {
			keywords, _ := args["keywordList"].([]string)
			if len(keywords) != 1 || keywords[0] != "training" {
				t.Fatalf("unexpected normalized keywords: %v", args)
			}
			return contextTestResult(t, map[string]any{"status": "SUCCESS", "questioner": "123456", "sources": []any{}, "items": []any{}}), nil
		}
		if args["keywordList"] != nil {
			t.Fatalf("blank keywords reached MCP: %v", args)
		}
		return contextTestResult(t, map[string]any{"sources": []any{}, "items": []any{}}), nil
	})
	got, exit := contextGuidanceRunRoot(t, runtime, "material", "recall", "--question", "test question", "--questioner", "123456", "--source-type", "DOC", "--keyword", " ")
	if exit == 0 || got["outcome"] != "failure" || call != 1 {
		t.Fatalf("missing recall status was accepted: %v, calls=%d", got, call)
	}
	got, exit = contextGuidanceRunRoot(t, runtime, "material", "recall", "--question", "test question", "--questioner", "123456", "--source-type", "DOC", "--keyword", " training , ")
	data, _ := got["data"].(map[string]any)
	if exit != 0 || got["outcome"] != "success" || call != 2 || data["questioner"] != "123456" {
		t.Fatalf("normalized recall did not preserve its receipt: %v, calls=%d", got, call)
	}
	runtime = &contextRuntime{sessionFn: func(context.Context, string, []string) (contextSession, error) {
		return contextSession{}, errors.New("recommendation service unavailable")
	}}
	base := []string{"recommendation", "save", "--request-id", "fixture", "--recommendation-scope", "PERSONAL", "--yes", "--recommendations-file"}
	tiny := contextManifest(t, "[]")
	if got, exit := contextGuidanceRunRoot(t, runtime, append(base, tiny)...); exit == 0 || got["outcome"] != "failure" {
		t.Fatalf("missing save session was accepted: %v", got)
	}
	// HTML escaping expands the outbound JSON past the limit despite a smaller valid input file.
	rows := make([]string, 10)
	for i := range rows {
		rows[i] = fmt.Sprintf(`{"name":"Row %d","description":"%s","materials":[{"sourceType":"DOC","sourceId":"doc","sourceName":"%s"}]}`, i, strings.Repeat("<", 2000), strings.Repeat("<", 1000))
	}
	oversize := contextManifest(t, "["+strings.Join(rows, ",")+"]")
	if got, exit := contextGuidanceRunRoot(t, runtime, append(base, oversize)...); exit == 0 || !strings.Contains(fmt.Sprint(got), "128 KiB") {
		t.Fatalf("outbound size limit ignored: %v", got)
	}
}

func TestCrossPlatformCoverageContextSessionFailsBeforeTransport(t *testing.T) {
	t.Setenv("DWS_CONFIG_DIR", t.TempDir())
	client := transport.NewClient(&http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		t.Error("transport ran before authentication and endpoint validation")
		return nil, errors.New("unexpected transport")
	})})
	t.Run("credential failure", func(t *testing.T) {
		denied := errors.New("fixture credential store unavailable")
		installTokenManagerFakes(t, func() (*authpkg.TokenData, error) { return nil, denied })
		testseam.Swap(t, &runtimeTokenManager, NewTokenManager())
		runtime := &contextRuntime{runner: &runtimeRunner{transport: client}}
		session, err := runtime.session(t.Context(), contextSourceMCPID, nil)
		if session.invoke != nil || !errors.Is(err, denied) {
			t.Fatalf("credential error lost: %v", err)
		}
	})
	t.Run("untrusted configured gateway", func(t *testing.T) {
		dir := t.TempDir()
		t.Setenv("DWS_CONFIG_DIR", dir)
		runtime := &contextRuntime{runner: &runtimeRunner{transport: client}, flags: &GlobalFlags{Token: "synthetic-token"}}
		for _, base := range []string{"https://example.invalid", "http://mcp.dingtalk.com"} {
			if err := os.WriteFile(filepath.Join(dir, "mcp_url"), []byte(base), 0o600); err != nil {
				t.Fatal(err)
			}
			_, err := runtime.session(t.Context(), contextSourceMCPID, nil)
			requireContextReason(t, err, "context_source_endpoint_invalid")
		}
	})
	t.Run("denied by transport policy", func(t *testing.T) {
		blocked := client.WithAuth("", nil)
		blocked.TrustedDomains = []string{"example.invalid"}
		runtime := &contextRuntime{runner: &runtimeRunner{transport: blocked}, flags: &GlobalFlags{Token: "synthetic-token"}}
		session, err := runtime.session(t.Context(), contextSourceMCPID, nil)
		if err != nil {
			t.Fatal(err)
		}
		_, err = session.invoke(t.Context(), contextSetMetadataTool, nil)
		requireContextReason(t, err, "untrusted_mcp_endpoint")
	})
}

func TestCrossPlatformCoverageContextResultSchemaRejectsUnserializableDeclaration(t *testing.T) {
	defer func() {
		if _, ok := recover().(*json.UnsupportedValueError); !ok {
			t.Error("non-JSON schema should fail at declaration time")
		}
	}()
	contextResultSpec(nil, map[string]any{"score": map[string]any{"type": "number", "default": math.Inf(1)}})
}

func TestCrossPlatformCoverageContextUpgradeRejectsInvalidScope(t *testing.T) {
	runtime := contextStubSession(t, func(string, map[string]any) (transport.ToolCallResult, error) {
		t.Fatal("invalid scope reached MCP")
		return transport.ToolCallResult{}, nil
	})
	got, exit := contextGuidanceRunRoot(t, runtime, "space", "upgrade", "--context-set", "a,b", "--learning-method", "emb", "--yes")
	if exit == 0 || !strings.Contains(fmt.Sprint(got["error"]), "context_invalid_scope") {
		t.Fatalf("invalid space selector not rejected: %v", got)
	}
}
