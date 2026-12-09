// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package app

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/publishedmcp"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/transport"
)

// This component test runs the real CLI, published-tool discovery, input-schema
// validation, JSON-RPC serialization, and output parsing. Only HTTP is replaced;
// no business data or external service is accessed.
func TestCrossPlatformCoverageContextRefreshPublishedMCPIntegration(t *testing.T) {
	for _, tc := range []struct{ path, tool, outcome string }{
		{"stat --view metadata", "context_set_metadata_get", "success"},
		{"task watch update --enabled=false --interval-minutes 60", "context_set_refresh_policy", "success"},
		{"task watch update --platform DINGTALK --source-type KNOWLEDGE_BASE --event-push-enabled=false", "context_set_refresh_policy", "success"},
		{"source log --view pending", "context_source_change_list", "success"},
		{"source log --view history", "context_source_change_list", "success"},
		{"source refresh --source-id src-a", "context_source_change_refresh", "pending"},
		{"source status --source-id src-a --wait --after-learning-generation 0", "context_sources_status", "success"},
	} {
		t.Run(tc.path, func(t *testing.T) {
			var invoked []string
			base := transport.NewClient(&http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
				if req.Header.Get(contextScopeHeader) != "set-a" || req.Header.Get("Authorization") != "Bearer mock-token" {
					t.Fatal("MCP request lost scoped authorization")
				}
				var request struct {
					ID     any            `json:"id"`
					Method string         `json:"method"`
					Params map[string]any `json:"params"`
				}
				if err := json.NewDecoder(req.Body).Decode(&request); err != nil {
					t.Fatal(err)
				}
				var result map[string]any
				switch request.Method {
				case "tools/list":
					result = map[string]any{"tools": contextRefreshPublishedFixtures()}
				case "tools/call":
					tool := request.Params["name"].(string)
					invoked = append(invoked, tool)
					args := request.Params["arguments"].(map[string]any)
					if args["contextSetId"] != "set-a" {
						t.Fatalf("wire arguments: %v", args)
					}
					payload := map[string]any{"contextSetId": "set-a", "generation": 4}
					switch tool {
					case "context_set_metadata_get":
						payload["refreshPolicies"] = []any{}
					case "context_set_refresh_policy":
						if args["expectedGeneration"] != float64(4) || !strings.HasPrefix(args["idempotencyKey"].(string), "dws-context-policy-") {
							t.Fatalf("policy wire arguments: %v", args)
						}
						payload["generation"] = 5
					case "context_source_change_list":
						if args["pageSize"] != float64(20) || args["view"] != strings.ToUpper(strings.Fields(tc.path)[3]) {
							t.Fatalf("list wire arguments: %v", args)
						}
						payload = map[string]any{"items": []any{}, "hasMore": false}
					case "context_source_change_refresh":
						if args["sourceScopeId"] != "src-a" {
							t.Fatalf("source wire arguments: %v", args)
						}
						payload = map[string]any{"accepted": true, "submittedEventCount": 0}
					case "context_sources_status":
						if !reflect.DeepEqual(args["sourceScopeIds"], []any{"src-a"}) {
							t.Fatalf("status source filter: %v", args)
						}
						source := contextReadySourceForTest()
						source["sourceScopeId"], source["learningGeneration"], source["algorithmStatus"] = "src-a", 1, "SUCCEEDED"
						payload = map[string]any{"status": "READY", "hasMore": false, "sources": []any{source}}
					default:
						t.Fatalf("unexpected tool: %s", tool)
					}
					result = map[string]any{"content": []any{map[string]any{"type": "text", "text": string(mustContextRefreshJSON(t, map[string]any{"success": true, "result": payload}))}}}
				default:
					t.Fatalf("unexpected method: %s", request.Method)
				}
				wire := mustContextRefreshJSON(t, map[string]any{"jsonrpc": "2.0", "id": request.ID, "result": result})
				return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(bytes.NewReader(wire)), Request: req}, nil
			})})
			got, err := runContextRefreshTest(t, append(strings.Fields(tc.path), "--context-set", "set-a"), nil, func(r *contextRuntime) {
				r.sessionFn = func(_ context.Context, mcpID string, scope []string) (contextSession, error) {
					if mcpID != "10780" || !reflect.DeepEqual(scope, []string{"set-a"}) {
						t.Fatalf("session: %s %v", mcpID, scope)
					}
					client := publishedmcp.New(base, "mock-token", map[string]string{contextScopeHeader: "set-a"})
					return contextSession{invoke: func(ctx context.Context, tool string, args map[string]any) (transport.ToolCallResult, error) {
						response, err := client.InvokeValidated(ctx, "https://mcp-gw.dingtalk.com/server/mock", tool, args)
						return response.Result, err
					}}, nil
				}
			})
			if err != nil || got["outcome"] != tc.outcome {
				t.Fatalf("published MCP component result: %v %v", got, err)
			}
			want := []string{tc.tool}
			if tc.tool == "context_set_refresh_policy" {
				want = []string{"context_set_metadata_get", tc.tool}
			}
			if !reflect.DeepEqual(invoked, want) {
				t.Fatalf("wire tool calls: %v; want %v", invoked, want)
			}
		})
	}
}

// Narrow published input contracts used by refresh and its completion check.
// Identity fields are intentionally absent: the gateway supplies identity.
func contextRefreshPublishedFixtures() []any {
	properties := map[string]any{}
	for _, key := range []string{"contextSetId", "platform", "sourceType", "view", "cursor", "sourceScopeId", "idempotencyKey"} {
		properties[key] = map[string]any{"type": "string"}
	}
	for _, key := range []string{"expectedGeneration", "intervalMinutes", "pageSize"} {
		properties[key] = map[string]any{"type": "integer"}
	}
	for _, key := range []string{"enabled", "eventPushEnabled"} {
		properties[key] = map[string]any{"type": "boolean"}
	}
	properties["sourceScopeIds"] = map[string]any{"type": "array", "items": map[string]any{"type": "string"}}
	var tools []any
	for _, entry := range []struct {
		name           string
		keys, required []string
	}{
		{"context_set_metadata_get", []string{"contextSetId"}, []string{"contextSetId"}},
		{"context_set_refresh_policy", []string{"contextSetId", "platform", "sourceType", "enabled", "intervalMinutes", "eventPushEnabled", "expectedGeneration", "idempotencyKey"}, []string{"contextSetId", "expectedGeneration", "idempotencyKey"}},
		{"context_source_change_list", []string{"contextSetId", "view", "cursor", "pageSize"}, []string{"contextSetId", "view"}},
		{"context_source_change_refresh", []string{"contextSetId", "sourceScopeId"}, []string{"contextSetId", "sourceScopeId"}},
		{"context_sources_status", []string{"contextSetId", "sourceScopeIds", "pageSize", "cursor"}, []string{"contextSetId"}},
	} {
		props := map[string]any{}
		for _, key := range entry.keys {
			props[key] = properties[key]
		}
		tools = append(tools, map[string]any{"name": entry.name, "inputSchema": map[string]any{"type": "object", "properties": props, "required": entry.required, "additionalProperties": false}})
	}
	return tools
}
