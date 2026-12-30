package app

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/transport"
)

func contextStubSession(t *testing.T, invoke func(string, map[string]any) (transport.ToolCallResult, error)) *contextRuntime {
	t.Helper()
	return &contextRuntime{sessionFn: func(_ context.Context, service string, _ []string) (contextSession, error) {
		if service != contextSourceMCPID {
			t.Fatalf("unexpected MCP service: %s", service)
		}
		return contextSession{invoke: func(_ context.Context, tool string, args map[string]any) (transport.ToolCallResult, error) {
			return invoke(tool, args)
		}}, nil
	}}
}

func requireContextReason(t *testing.T, err error, want string) *apperrors.Error {
	t.Helper()
	var typed *apperrors.Error
	if !errors.As(err, &typed) || typed.Reason != want {
		t.Fatalf("got error %v, want reason %s", err, want)
	}
	return typed
}

func TestCrossPlatformCoverageContextDiscoveryPreservesPageEvidence(t *testing.T) {
	first := map[string]any{"contextSetId": "set-a", "name": "First", "description": "Seen on the first page",
		"capabilities": map[string]any{"raw": true, "wiki": false, "graph": "unknown"}}
	for _, nextFails := range []bool{false, true} {
		t.Run(fmt.Sprint(nextFails), func(t *testing.T) {
			calls := 0
			runtime := contextStubSession(t, func(tool string, args map[string]any) (transport.ToolCallResult, error) {
				calls++
				if tool != contextSetListTool || args["pageSize"] != contextPageSize {
					t.Fatalf("unexpected request %s %v", tool, args)
				}
				if calls == 1 && args["cursor"] == nil {
					return contextTestResult(t, map[string]any{"contextSets": []any{first}, "nextCursor": "opaque"}), nil
				}
				if calls != 2 || args["cursor"] != "opaque" {
					t.Fatalf("unexpected continuation %v", args)
				}
				if nextFails {
					return transport.ToolCallResult{}, errors.New("second page unavailable")
				}
				return contextTestResult(t, map[string]any{"contextSetIds": []any{"set-a", "set-b"}, "contextSets": []any{
					map[string]any{"contextSetId": "set-a", "name": "Duplicate"}, map[string]any{"contextSetId": "set-b", "name": "Second"},
				}}), nil
			})
			got, exit := contextGuidanceRunRoot(t, runtime, "ls")
			data, ok := got["data"].(map[string]any)
			if !ok {
				t.Fatalf("missing discovery data: %v (exit %d)", got, exit)
			}
			if calls != 2 {
				t.Fatalf("discovery made %d calls", calls)
			}
			if nextFails {
				if got["outcome"] != "partial_failure" || len(data["unknown"].([]any)) != 1 {
					t.Fatalf("lost uncertainty: %v (exit %d)", got, exit)
				}
				data = data["succeeded"].([]any)[0].(map[string]any)
			} else if exit != 0 || !reflect.DeepEqual(data["contextSetIds"], []any{"set-a", "set-b"}) {
				t.Fatalf("wrong discovered spaces: %v (exit %d)", got, exit)
			}
			rows := data["contextSets"].([]any)
			want := map[string]any{"contextSetId": "set-a", "name": "First", "description": "Seen on the first page", "capabilities": map[string]any{"raw": true, "wiki": false}}
			if !reflect.DeepEqual(rows[0], want) || (!nextFails && len(rows) != 2) {
				t.Fatalf("lost or duplicated discovery metadata: %v", rows)
			}
		})
	}
}

func TestCrossPlatformCoverageContextDiscoveryRejectsBadPageContracts(t *testing.T) {
	for _, tc := range []struct {
		name   string
		page   map[string]any
		reason string
	}{
		{"missing collection", map[string]any{"status": "complete"}, "context_output_contract_missing"},
		{"invalid ID", map[string]any{"contextSetIds": []any{3}}, "context_invalid_scope"},
		{"invalid collection", map[string]any{"contextSetIds": []any{}, "contextSets": "bad"}, "context_invalid_response"},
		{"invalid row", map[string]any{"contextSets": []any{true}}, "context_invalid_response"},
		{"invalid row ID", map[string]any{"contextSets": []any{map[string]any{"contextSetId": "a,b"}}}, "context_invalid_scope"},
		{"missing row ID", map[string]any{"contextSets": []any{map[string]any{"name": "Missing ID"}}}, "context_invalid_scope"},
		{"invalid cursor", map[string]any{"contextSetIds": []any{"set-a"}, "nextCursor": true}, "context_invalid_cursor"},
		{"business failure", map[string]any{"contextSetIds": []any{}, "status": "error", "errors": []any{map[string]any{"code": "SPACE_DISCOVERY_FAILED"}}}, "context_retrieval_incomplete"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			runtime := contextStubSession(t, func(string, map[string]any) (transport.ToolCallResult, error) {
				return contextTestResult(t, tc.page), nil
			})
			listing, err := runtime.discoverSets(t.Context())
			typed := requireContextReason(t, err, tc.reason)
			if tc.name == "business failure" && (listing.Pages != 0 || typed.ServerDiag.ServerErrorCode != "SPACE_DISCOVERY_FAILED") {
				t.Fatalf("failure was presented as covered: %+v, %+v", listing, typed.ServerDiag)
			}
		})
	}
	for _, typed := range []bool{false, true} {
		t.Run(fmt.Sprintf("page cap typed=%t", typed), func(t *testing.T) {
			calls := 0
			runtime := contextStubSession(t, func(tool string, args map[string]any) (transport.ToolCallResult, error) {
				calls++
				if tool != contextSetListTool {
					t.Fatalf("wrong discovery tool: %s %v", tool, args)
				}
				if typed {
					if args["spaceType"] != "TEAM" || args["tenantId"] != nil {
						t.Fatalf("wrong typed list_spaces args: %v", args)
					}
				} else if args["spaceType"] != nil {
					t.Fatalf("unexpected spaceType on untyped listing: %v", args)
				}
				return contextTestResult(t, map[string]any{"contextSetIds": []any{}, "nextCursor": fmt.Sprintf("page-%d", calls+1)}), nil
			})
			var listing contextSetListing
			var err error
			if typed {
				listing, err = runtime.discoverSetsWithType(t.Context(), "TEAM")
			} else {
				listing, err = runtime.discoverSets(t.Context())
			}
			requireContextReason(t, err, "context_page_limit")
			if calls != contextMaxPages || listing.Pages != calls {
				t.Fatalf("page bounds mismatch: %d calls and %d assembled pages", calls, listing.Pages)
			}
		})
	}
}

func TestCrossPlatformCoverageContextTypedDiscoveryErrorsAndManualPagination(t *testing.T) {
	for _, tc := range []struct {
		name, reason string
		page         map[string]any
		err          error
	}{
		{"wrong space type", "context_invalid_response", map[string]any{"contextSets": []any{map[string]any{"contextSetId": "set-a", "spaceType": "PERSONAL"}}}, nil},
		{"tool error", "context_test_service", nil, apperrors.NewAPI("fixture unavailable", apperrors.WithReason("context_test_service"))},
	} {
		t.Run(tc.name, func(t *testing.T) {
			runtime := contextStubSession(t, func(string, map[string]any) (transport.ToolCallResult, error) {
				if tc.err != nil {
					return transport.ToolCallResult{}, tc.err
				}
				return contextTestResult(t, tc.page), nil
			})
			listing, err := runtime.discoverSetsWithType(t.Context(), "TEAM")
			requireContextReason(t, err, tc.reason)
			if listing.Pages != 0 {
				t.Fatalf("malformed result advanced page: %+v", listing)
			}
		})
	}
	missing := errors.New("session unavailable")
	broken := &contextRuntime{sessionFn: func(context.Context, string, []string) (contextSession, error) { return contextSession{}, missing }}
	if _, err := broken.discoverSetsWithType(t.Context(), "PERSONAL"); !errors.Is(err, missing) {
		t.Fatal(err)
	}
	if _, err := broken.discoverSets(t.Context()); !errors.Is(err, missing) {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"ls", "--space-type", "INVALID"}, {"ls", "--page-size", "101"}} {
		if got, exit := contextGuidanceRunRoot(t, broken, args...); exit == 0 || got["outcome"] != "failure" {
			t.Fatalf("invalid arguments accepted: %v", got)
		}
	}
	preview, exit := contextGuidanceRunRoot(t, &contextRuntime{flags: &GlobalFlags{DryRun: true}}, "ls", "--space-type", "PERSONAL", "--dry-run")
	previewData, _ := preview["data"].(map[string]any)
	previewReq, _ := previewData["request"].(map[string]any)
	if exit != 0 || previewData["tool"] != contextSetListTool || previewData["executed"] != false || previewReq["spaceType"] != "PERSONAL" || previewReq["tenantId"] != nil {
		t.Fatalf("unexpected type preview %v", preview)
	}
	manual := contextStubSession(t, func(tool string, args map[string]any) (transport.ToolCallResult, error) {
		if want := map[string]any{"pageSize": 7, "cursor": "current", "spaceType": "ENTERPRISE"}; tool != contextSetListTool || !reflect.DeepEqual(args, want) {
			t.Fatalf("unexpected manual paging request: %s %v", tool, args)
		}
		return contextTestResult(t, map[string]any{"contextSets": []any{}, "status": "complete", "nextCursor": "next"}), nil
	})
	got, exit := contextGuidanceRunRoot(t, manual, "ls", "--space-type", "ENTERPRISE", "--page-size", "7", "--cursor", "current")
	if exit != 0 || got["meta"].(map[string]any)["pagination"].(map[string]any)["next_token"] != "next" {
		t.Fatalf("manual page lost its cursor: %v", got)
	}
	validator := contextPublishedInputValidator(contextSetListTool)
	legacySchema := map[string]any{"type": "object", "properties": map[string]any{"pageSize": map[string]any{"type": "number"}, "cursor": map[string]any{"type": "string"}}}
	if err := validator(map[string]any{"spaceType": "PERSONAL", "pageSize": 20}, legacySchema); err == nil {
		t.Fatal("legacy list_spaces schema accepted spaceType")
	}
	updatedSchema := map[string]any{"type": "object", "properties": map[string]any{"pageSize": map[string]any{"type": "number"}, "cursor": map[string]any{"type": "string"}, "spaceType": map[string]any{"type": "string"}}}
	if err := validator(map[string]any{"spaceType": "PERSONAL", "pageSize": 20}, updatedSchema); err != nil {
		t.Fatalf("updated list_spaces schema rejected spaceType: %v", err)
	}
	enumSchema := map[string]any{"type": "object", "properties": map[string]any{"spaceType": map[string]any{"type": "string", "enum": []any{"PERSONAL", "TEAM", "ENTERPRISE"}}}}
	if err := validator(map[string]any{"spaceType": "TEAM"}, enumSchema); err != nil {
		t.Fatalf("enum list_spaces schema rejected TEAM: %v", err)
	}
}

func TestCrossPlatformCoverageContextRetrievalValidationBoundaries(t *testing.T) {
	spaces := make([]string, 51)
	for i := range spaces {
		spaces[i] = fmt.Sprintf("space-%d", i)
	}
	repeatedRefs := make([]string, 65)
	for i := range repeatedRefs {
		repeatedRefs[i] = fmt.Sprintf("ref-%d", i)
	}
	for _, tc := range []struct {
		tool string
		args map[string]any
		want string
	}{
		{"find", map[string]any{"contextSetIds": []string{"x,y"}}, "空间"},
		{"find", map[string]any{"contextSetIds": spaces[:11]}, "10"},
		{"find", map[string]any{"query": " "}, "query"},
		{"find", map[string]any{"limit": 101}, "limit"},
		{"find", map[string]any{"pathPrefix": `wiki\invalid`}, "path-prefix"},
		{"find", map[string]any{"pathPrefix": "wiki/../notes"}, "path-prefix"},
		{"find", map[string]any{"pathPrefix": "/wiki/A::B"}, "path-prefix"},
		{"find", map[string]any{"pathPrefix": "A::B"}, "path-prefix"},
		{"find", map[string]any{"pathPrefix": "wiki/a:b"}, "path-prefix"},
		{"find", map[string]any{"pathPrefix": "wiki/::"}, "path-prefix"},
		{"find", map[string]any{"pathPrefix": "wiki/A:::B"}, "path-prefix"},
		{"find", map[string]any{"pathPrefix": "wiki/https://evil"}, "path-prefix"},
		{"find", nil, "ec find"},
		{"grep", nil, "ec grep"},
		{"grep", map[string]any{"pathPrefix": "wiki/notes", "readRefs": []string{"ref"}}, "互斥"},
		{"grep", map[string]any{"readRefs": repeatedRefs}, "64"},
		{"grep", map[string]any{"readRefs": []string{strings.Repeat("x", 24033)}}, "24032"},
		{contextAskTool, map[string]any{"contextSetIds": []string{"x,y"}}, "空间"},
		{contextAskTool, map[string]any{"contextSetIds": spaces}, "50"},
		{contextAskTool, map[string]any{"query": " "}, "query"},
		{contextAskTool, map[string]any{"topK": 51}, "topK"},
		{"graph_search", map[string]any{"topK": 21}, "topK"},
		{"graph_expand", map[string]any{"limit": 51}, "limit"},
		{"graph_expand", map[string]any{"entityRef": `"unterminated`}, "JSON"},
		{"graph_expand", map[string]any{"entityRef": " "}, "65536"},
	} {
		if request, err := contextRetrievalRequest(tc.tool, tc.args); err == nil || !strings.Contains(err.Error(), tc.want) || request != nil {
			t.Fatalf("%s wanted %q, got %v", tc.tool, tc.want, err)
		}
	}
	if req, err := contextRetrievalRequest("find", map[string]any{"contextSetIds": []string{"space-0"}, "pathPrefix": "wiki/A::B/Sub::C"}); err != nil || req["pathPrefix"] != "wiki/A::B/Sub::C" {
		t.Fatalf("find double-colon pathPrefix failed: req=%v err=%v", req, err)
	}
	for _, tc := range []struct {
		tool, collection, reason string
		page                     map[string]any
	}{
		{contextAskTool, "evidence", "context_output_contract_missing", map[string]any{"status": "complete"}},
		{contextReadTool, "", "context_output_contract_missing", map[string]any{"status": "complete"}},
		{"graph_expand", "edges", "context_invalid_cursor", map[string]any{"status": "complete", "edges": []any{}, "nextCursor": 1}},
		{contextAskTool, "evidence", "context_retrieval_incomplete", map[string]any{"status": "partial", "evidence": []any{}, "errors": []any{map[string]any{"code": "SCAN_FAILED", "field": "query", "requestId": "req-1"}}}},
	} {
		got, err := contextRetrievalOutput(tc.tool, tc.page, tc.collection, true)
		typed := requireContextReason(t, err, tc.reason)
		if got != nil {
			t.Fatalf("malformed or unusable %s result: %v, %v", tc.tool, got, typed)
		}
		if tc.reason == "context_retrieval_incomplete" && (typed.ServerDiag.ServerErrorCode != "SCAN_FAILED" || typed.Details["field"] != "query" || typed.Details["requestId"] != "req-1") {
			t.Fatalf("lost failure diagnostics: %+v", typed)
		}
	}
	sessionErr := errors.New("retrieval transport unavailable")
	runtime := &contextRuntime{sessionFn: func(context.Context, string, []string) (contextSession, error) { return contextSession{}, sessionErr }}
	got, exit := contextGuidanceRunRoot(t, runtime, "search", "--query", "question")
	if exit == 0 || !reflect.DeepEqual(got["outcome"], "failure") {
		t.Fatalf("unexpected result: %v", got)
	}
}

func TestCrossPlatformCoverageContextPaddedSpaceTypeDoesNotSelectATenant(t *testing.T) {
	runtime := contextStubSession(t, func(string, map[string]any) (transport.ToolCallResult, error) {
		t.Fatal("invalid space type entered an MCP session")
		return transport.ToolCallResult{}, nil
	})
	for _, argv := range [][]string{
		{"ls"},
		{"mkdir", "--name", "Sample space", "--yes"},
		{"add-resource", "--context-set", "set-a", "--source", contextTestDocumentLink, "--yes"},
	} {
		got, exit := contextGuidanceRunRoot(t, runtime, append(argv, "--space-type", " TEAM ")...)
		if exit == 0 || !strings.Contains(fmt.Sprint(got["error"]), "--space-type 需为 TEAM、ENTERPRISE 或 PERSONAL") {
			t.Fatalf("padded type unexpectedly selected a tenant: %v", got)
		}
	}
}

func TestCrossPlatformCoverageContextListRejectsPartialWithoutFailureReason(t *testing.T) {
	calls := 0
	runtime := contextStubSession(t, func(tool string, args map[string]any) (transport.ToolCallResult, error) {
		calls++
		if tool != contextSetListTool || args["spaceType"] != "TEAM" || args["tenantId"] != nil {
			t.Fatalf("unexpected typed discovery tool %s, args %v", tool, args)
		}
		if calls == 1 {
			return contextTestResult(t, map[string]any{"contextSets": []any{map[string]any{"contextSetId": "set-a", "spaceType": "TEAM"}}, "status": "complete", "nextCursor": "p2"}), nil
		}
		return transport.ToolCallResult{}, errors.New("")
	})
	got, exit := contextGuidanceRunRoot(t, runtime, "ls", "--space-type", "TEAM")
	if calls != 2 || got["outcome"] != "partial_failure" || got["ok"] != false || exit != 0 {
		t.Fatalf("expected partial failure on second page error: %v (exit %d) after %d calls", got, exit, calls)
	}
}
