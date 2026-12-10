// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"sync"
	"testing"

	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/publishedmcp"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/transport"
)

// Real loopback TLS/HTTP and real published MCP validation, with synthetic
// business state. This is a local integration acceptance test, not online HSF
// acceptance. It never loads a user's token, contacts, or knowledge content.
func TestCrossPlatformCoverageContextManagementHTTPAcceptance(t *testing.T) {
	t.Setenv("DWS_TRUSTED_DOMAINS", "127.0.0.1")
	definitions, err := os.ReadFile("testdata/context_management_tools.json")
	if err != nil {
		t.Fatal(err)
	}
	var snapshot struct{ Tools []map[string]any }
	if err := json.Unmarshal(definitions, &snapshot); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	generation, accessVersion := int64(9007199254740993), int64(9007199254740995)
	name, description := "fixture", "original"
	color, icon := "original-colour", "original-icon"
	archived, mcpEnabled, orgEnabled, deleted, granted := false, true, false, false, false
	role, visibility := "SPACE_MEMBER", "SOURCE_ACL"
	discovered, calls := 0, 0
	seen := map[string]bool{}
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if r.Header.Get("Authorization") != "Bearer acceptance-token" || r.Header.Get(contextScopeHeader) != "set-a" {
			t.Error("wire authorization/scope lost")
			http.Error(w, "scope", http.StatusUnauthorized)
			return
		}
		var req struct {
			ID     any    `json:"id"`
			Method string `json:"method"`
			Params struct {
				Name      string         `json:"name"`
				Arguments map[string]any `json:"arguments"`
			} `json:"params"`
		}
		decoder := json.NewDecoder(r.Body)
		decoder.UseNumber()
		if err := decoder.Decode(&req); err != nil {
			t.Error(err)
			http.Error(w, "JSON", 400)
			return
		}
		result := map[string]any{}
		switch req.Method {
		case "tools/list":
			discovered++
			result["tools"] = snapshot.Tools
		case "tools/call":
			calls++
			tool, args := req.Params.Name, req.Params.Arguments
			seen[tool] = true
			business := map[string]any{}
			code := ""
			if args["contextSetId"] != "set-a" {
				code = "INVALID_ARGUMENT"
			}
			if deleted {
				code = "CONTEXT_SET_NOT_FOUND"
			}
			if args["expectedGeneration"] != nil && fmt.Sprint(args["expectedGeneration"]) != fmt.Sprint(generation) {
				code = "VERSION_CONFLICT"
			}
			if args["expectedAccessVersion"] != nil && fmt.Sprint(args["expectedAccessVersion"]) != fmt.Sprint(accessVersion) {
				code = "VERSION_CONFLICT"
			}
			if code == "" {
				business = map[string]any{"contextSetId": "set-a", "generation": generation, "status": "READY"}
				switch tool {
				case "context_set_metadata_get":
					business["name"] = name
					ext := map[string]any{"coverColor": color, "coverIcon": icon}
					if description != "" {
						ext["remark"] = description
					}
					business["ext"] = ext
					business["archived"] = archived
					business["mcpQueryEnabled"] = mcpEnabled
				case "context_set_profile_update":
					if v, ok := args["name"].(string); ok {
						name = v
					}
					if v, ok := args["description"].(string); ok {
						description = v
					}
					if v, ok := args["color"].(string); ok {
						color = v
					}
					if v, ok := args["icon"].(string); ok {
						icon = v
					}
					business["name"] = name
					business["description"] = description
				case "context_set_refresh_incremental", "context_set_refresh_full":
					generation++
					business["generation"] = generation
				case "context_set_archive_update":
					archived = args["archived"].(bool)
					generation++
					business["archived"] = archived
				case "context_set_mcp_update":
					mcpEnabled = args["mcpQueryEnabled"].(bool)
					generation++
					business["mcpQueryEnabled"] = mcpEnabled
				case contextACLGetTool:
					business["contractVersion"] = 1
					business["accessVersion"] = accessVersion
					business["organizationWideEnabled"] = orgEnabled
				case contextACLOrgTool:
					orgEnabled = args["enabled"].(bool)
					accessVersion++
					business["accessVersion"] = accessVersion
					business["organizationWideEnabled"] = orgEnabled

				case contextACLGrantTool:
					member := args["bindings"].([]any)[0].(map[string]any)
					if !reflect.DeepEqual(member["principal"], map[string]any{"type": "DEPARTMENT", "id": "2001"}) ||
						member["spaceRole"] != "SPACE_MEMBER" || member["contentVisibility"] != "SOURCE_ACL" {
						t.Errorf("grant wire data: %v", member)
					}
					granted = true
					accessVersion++
					business["grantIds"] = []string{"grant-fixture"}
					business["accessVersion"] = accessVersion
				case contextACLUpdateTool:
					entry := args["bindings"].([]any)[0].(map[string]any)
					if entry["grantId"] != "grant-fixture" {
						t.Errorf("update selected wrong authorization: %v", entry)
					}
					role = entry["spaceRole"].(string)
					visibility = entry["contentVisibility"].(string)
					accessVersion++
					business["grantIds"] = []string{"grant-fixture"}
				case contextACLListTool:
					members := []any{map[string]any{"grantId": "grant-owner", "owner": true}}
					next := ""
					if granted {
						if args["cursor"] == "member-page-2" {
							members = []any{map[string]any{"grantId": "grant-fixture", "spaceRole": role, "contentVisibility": visibility}}
						} else {
							next = "member-page-2"
						}
					}
					delete(business, "contextSetId")
					business["contractVersion"] = 1
					business["accessVersion"] = accessVersion
					business["items"] = members
					business["nextCursor"] = next
				case contextACLRevokeTool:
					if !reflect.DeepEqual(args["grantIds"], []any{"grant-fixture"}) {
						t.Errorf("revoke wire array: %v", args["grantIds"])
					}
					granted = false
					accessVersion++
					business["accessVersion"] = accessVersion
				case "context_set_delete":
					deleted = true
					business["deleted"] = true
				default:
					t.Errorf("unexpected wire tool %s", tool)
				}
				switch tool {
				case contextACLOrgTool, contextACLGrantTool, contextACLUpdateTool, contextACLRevokeTool:
					business["contractVersion"] = 1
					business["outcome"] = "COMMITTED"
					business["accessVersion"] = accessVersion
					business["committedAccessVersion"] = accessVersion
					business["organizationWideEnabled"] = orgEnabled
					if business["grantIds"] == nil {
						business["grantIds"] = []string{}
					}
				}
			}
			envelope := map[string]any{"success": true, "result": business}
			if code != "" {
				envelope = map[string]any{"success": false, "errorCode": code, "errorMsg": code}
			}
			encoded, _ := json.Marshal(envelope)
			result["content"] = []any{map[string]any{"type": "text", "text": string(encoded)}}
		default:
			t.Errorf("unexpected MCP method %s", req.Method)
			http.Error(w, "method", 400)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result}); err != nil {
			t.Error(err)
		}
	}))
	defer server.Close()
	configure := func(r *contextRuntime) {
		r.sessionFn = func(_ context.Context, id string, scope []string) (contextSession, error) {
			if id != "10780" || !reflect.DeepEqual(scope, []string{"set-a"}) {
				t.Fatalf("service scope: %s %v", id, scope)
			}
			client := publishedmcp.New(transport.NewClient(server.Client()), "acceptance-token", map[string]string{contextScopeHeader: "set-a"})
			return contextPublishedSession(client, server.URL), nil
		}
	}
	run := func(argv ...string) map[string]any {
		t.Helper()
		got, err := runContextRefreshTest(t, append(argv, "--context-set", "set-a"), nil, configure)
		if err != nil {
			t.Fatalf("%v: %v", argv, err)
		}
		return got
	}
	metadata := func() map[string]any { return run("stat", "--view", "metadata")["data"].(map[string]any) }
	access := func() map[string]any {
		return run("acl", "get")["data"].(map[string]any)["result"].(map[string]any)
	}
	if metadata()["name"] != "fixture" {
		t.Fatal("metadata did not match fixture")
	}
	edited := run("space", "edit", "--name", "updated", "--description", "acceptance", "--color", "blue", "--icon", "test")
	saved := edited["data"].(map[string]any)["result"].(map[string]any)["description"]
	data := metadata()
	ext := data["ext"].(map[string]any)
	if saved != "acceptance" || data["description"] != saved || ext["remark"] != saved ||
		data["name"] != "updated" || ext["coverColor"] != "blue" || ext["coverIcon"] != "test" {
		t.Fatalf("profile readback: %v", data)
	}
	run("space", "edit", "--description", "")
	data = metadata()
	if _, hasDescription := data["description"]; hasDescription {
		t.Fatalf("description was synthesized after the service omitted it: %v", data)
	}
	ext = data["ext"].(map[string]any)
	if data["name"] != "updated" || ext["remark"] != nil || ext["coverColor"] != "blue" || ext["coverIcon"] != "test" {
		t.Fatalf("patch clearing: %v", data)
	}
	for _, mode := range []string{"incremental", "full"} {
		if got := run("refresh", "--mode", mode); got["outcome"] != "pending" {
			t.Fatalf("refresh completion fabricated: %v", got)
		}
	}
	for _, value := range []bool{true, false} {
		if run("archive", "--archived="+fmt.Sprint(value))["outcome"] != "pending" {
			t.Fatal("archive must be pending")
		}
		if metadata()["archived"] != value {
			t.Fatal("archive readback mismatch")
		}
	}
	for _, value := range []bool{false, true} {
		run("mcp", "set", "--target", "space", "--enabled="+fmt.Sprint(value))
		if metadata()["mcpQueryEnabled"] != value {
			t.Fatal("MCP toggle readback mismatch")
		}
	}
	if access()["organizationWideEnabled"] != false {
		t.Fatal("unexpected initial access")
	}
	for _, value := range []bool{true, false} {
		run("acl", "set", "--enabled="+fmt.Sprint(value))
		if access()["organizationWideEnabled"] != value {
			t.Fatal("org access readback mismatch")
		}
	}
	run("acl", "grant", "--bindings", `[{"principal":{"type":"DEPARTMENT","id":"2001"},"spaceRole":"SPACE_MEMBER","contentVisibility":"SOURCE_ACL"}]`)
	first := run("acl", "ls", "--page-size", "1")
	page := first["meta"].(map[string]any)["pagination"].(map[string]any)
	if page["endpoint_exhausted"] != false || page["next_token"] != "member-page-2" {
		t.Fatalf("first page: %v", first)
	}
	second := run("acl", "ls", "--page-size", "1", "--cursor", "member-page-2")
	member := second["data"].(map[string]any)["result"].(map[string]any)["items"].([]any)[0].(map[string]any)
	if member["grantId"] != "grant-fixture" {
		t.Fatal("grant was not readable")
	}
	binding := func() map[string]any {
		response := run("acl", "ls", "--cursor", "member-page-2")
		return response["data"].(map[string]any)["result"].(map[string]any)["items"].([]any)[0].(map[string]any)
	}
	run("acl", "update", "--grant-id", "grant-fixture", "--space-role", "KNOWLEDGE_CONTRIBUTOR")
	if got := binding(); got["spaceRole"] != "KNOWLEDGE_CONTRIBUTOR" || got["contentVisibility"] != "SOURCE_ACL" {
		t.Fatalf("role-only patch overwrote Q&A scope: %v", got)
	}
	run("acl", "update", "--grant-id", "grant-fixture", "--content-visibility", "SPACE_ALL")
	if got := binding(); got["spaceRole"] != "KNOWLEDGE_CONTRIBUTOR" || got["contentVisibility"] != "SPACE_ALL" {
		t.Fatalf("Q&A-only patch overwrote role: %v", got)
	}
	run("acl", "revoke", "--grant-id", "grant-fixture")
	remaining := run("acl", "ls")["data"].(map[string]any)["result"].(map[string]any)["items"].([]any)
	if len(remaining) != 1 || remaining[0].(map[string]any)["grantId"] != "grant-owner" {
		t.Fatal("revoke changed owner or retained target")
	}
	if run("rm")["outcome"] != "success" {
		t.Fatal("delete not confirmed")
	}
	_, err = runContextRefreshTest(t, []string{"stat", "--view", "metadata", "--context-set", "set-a"}, nil, configure)
	var typed *apperrors.Error
	if !errors.As(err, &typed) || typed.ServerDiag.ServerErrorCode != "CONTEXT_SET_NOT_FOUND" {
		t.Fatalf("deleted fixture still readable: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if discovered != calls || len(seen) != 13 {
		t.Fatalf("fresh discovery or action coverage: discoveries=%d calls=%d tools=%v", discovered, calls, seen)
	}
	t.Logf("13 management tools; %d real TLS tools/call exchanges, each freshly schema-validated; state readbacks passed", calls)
}
