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
	"strconv"
	"strings"
	"testing"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/publishedmcp"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/transport"
)

// Exercise the CLI, discovery, schema validation and JSON-RPC wire together.
// These synthetic HTTP fixtures complement, and do not replace, live acceptance.
func TestCrossPlatformCoverageContextSourceTodoMailPublishedMCPIntegration(t *testing.T) {
	for _, scenario := range []struct{ name, manifest string }{
		{"TODO", `[{"sourceType":"TODO","platform":"DINGTALK","memberIds":["123456"]}]`},
		{"MAIL", `[{"sourceType":"MAIL","platform":"DINGTALK","externalSourceId":"test@example.invalid","selection":{"messageIds":"[\"fixture-message\"]"}}]`},
		{"TODO_MAIL", `[{"sourceType":"TODO","platform":"DINGTALK","memberIds":["123456"]},{"sourceType":"MAIL","platform":"DINGTALK","externalSourceId":"test@example.invalid","selection":{"messageIds":"[\"fixture-message\"]"}}]`},
	} {
		var expected []any
		if err := json.Unmarshal([]byte(scenario.manifest), &expected); err != nil {
			t.Fatal(err)
		}
		for _, receipt := range []string{"ADDED", "ALREADY_ATTACHED"} {
			t.Run(scenario.name+"/"+receipt, func(t *testing.T) {
				var calls []string
				client := transport.NewClient(&http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
					if req.Header.Get(contextScopeHeader) != "set-a" || req.Header.Get("Authorization") != "Bearer fixture-token" {
						t.Fatal("published call lost its scoped authorization")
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
						result = map[string]any{"tools": contextSourceAddInputFixtures()}
					case "tools/call":
						name := request.Params["name"].(string)
						calls = append(calls, name)
						args := request.Params["arguments"].(map[string]any)
						if args["contextSetId"] != "set-a" {
							t.Fatal("space body differs from authorization scope")
						}
						payload := map[string]any{"generation": 7}
						switch name {
						case "context_set_metadata_get":
						case "context_set_sources_add":
							if args["expectedGeneration"] != float64(7) || !strings.HasPrefix(args["idempotencyKey"].(string), "dws-context-add-") {
								t.Fatal("missing generation fence or idempotency key")
							}
							refs := args["sources"].([]any)
							if !reflect.DeepEqual(refs, expected) {
								t.Fatalf("source fields changed on wire: %v", refs)
							}
							rows := make([]any, len(expected))
							for index := range expected {
								rows[index] = map[string]any{"requestIndex": index, "sourceScopeId": "fixture-source-" + strconv.Itoa(index), "status": receipt}
							}
							payload["results"] = rows
						default:
							t.Fatalf("unexpected tool: %s", name)
						}
						text, _ := json.Marshal(map[string]any{"success": true, "result": payload})
						result = map[string]any{"content": []any{map[string]any{"type": "text", "text": string(text)}}}
					default:
						t.Fatalf("unexpected RPC method: %s", request.Method)
					}
					wire, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": request.ID, "result": result})
					return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(bytes.NewReader(wire)), Request: req}, nil
				})})
				env, err := runContextRefreshTest(t, []string{"add-resource", "--context-set", "set-a", "--sources-file", contextManifest(t, scenario.manifest)}, nil, func(r *contextRuntime) {
					r.sessionFn = func(_ context.Context, mcpID string, scope []string) (contextSession, error) {
						if mcpID != "10780" || !reflect.DeepEqual(scope, []string{"set-a"}) {
							t.Fatal("incorrect MCP discovery scope")
						}
						published := publishedmcp.New(client, "fixture-token", map[string]string{contextScopeHeader: "set-a"})
						return contextSession{invoke: func(ctx context.Context, tool string, args map[string]any) (transport.ToolCallResult, error) {
							response, err := published.InvokeValidated(ctx, "https://mcp-gw.dingtalk.com/server/mock", tool, args)
							return response.Result, err
						}}, nil
					}
				})
				if err != nil || env["outcome"] != "pending" {
					t.Fatalf("acceptance must remain pending learning: %v %v", env, err)
				}
				if !reflect.DeepEqual(calls, []string{"context_set_metadata_get", "context_set_sources_add"}) {
					t.Fatalf("incorrect tool sequence: %v", calls)
				}
				rows := env["data"].(map[string]any)["results"].([]any)
				if len(rows) != len(expected) {
					t.Fatalf("incomplete batch receipts: %v", rows)
				}
				for index, raw := range rows {
					row := raw.(map[string]any)
					if row["sourceScopeId"] != "fixture-source-"+strconv.Itoa(index) || row["status"] != receipt || row["requestIndex"] != float64(index) {
						t.Fatalf("lost or reordered source receipt: %v", row)
					}
				}
				next := "dws ec source status --context-set set-a"
				for index := range expected {
					next += " --source-id fixture-source-" + strconv.Itoa(index)
				}
				next += " --wait"
				if actual := env["meta"].(map[string]any)["operation"].(map[string]any)["next_command"]; actual != next {
					t.Fatalf("continuation must target the accepted sources: %v", actual)
				}
			})
		}
	}
}

// Narrow input contracts from the published tools; no generated catalog pin.
func contextSourceAddInputFixtures() []any {
	text := map[string]any{"type": "string"}
	source := map[string]any{"type": "object", "additionalProperties": false, "required": []string{"sourceType", "platform"}, "properties": map[string]any{
		"sourceType": text, "platform": text, "externalSourceId": text,
		"memberIds": map[string]any{"type": "array", "items": text},
		"selection": map[string]any{"type": "object", "additionalProperties": text},
	}}
	return []any{
		map[string]any{"name": "context_set_metadata_get", "inputSchema": map[string]any{"type": "object", "additionalProperties": false, "required": []string{"contextSetId"}, "properties": map[string]any{"contextSetId": text}}},
		map[string]any{"name": "context_set_sources_add", "inputSchema": map[string]any{"type": "object", "additionalProperties": false, "required": []string{"contextSetId", "sources", "expectedGeneration", "idempotencyKey"}, "properties": map[string]any{
			"contextSetId": text, "idempotencyKey": text, "expectedGeneration": map[string]any{"type": "integer"}, "sources": map[string]any{"type": "array", "items": source},
		}}},
	}
}
