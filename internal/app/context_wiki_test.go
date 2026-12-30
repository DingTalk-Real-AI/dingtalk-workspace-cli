// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/transport"
)

func TestCrossPlatformCoverageContextWikiCommandsAreRunnableAndDeclared(t *testing.T) {
	cases := []struct {
		path, canonical string
		flags           []string
		write           bool
	}{
		{"ec wiki ls", "ec.wiki_list", []string{"context-set", "cursor", "page-size"}, false},
		{"ec wiki stat", "ec.wiki_get", []string{"context-set", "wiki-id", "view", "version-token"}, false},
		{"ec tree", "ec.wiki_tree", []string{"context-set", "path", "limit", "page-size", "cursor", "all"}, false},
		{"ec read", "ec.wiki_page_get", []string{"context-set", "page-id", "read-ref", "max-bytes", "view", "max-content-length", "version-token", "task-id"}, false},
		{"ec write", "ec.wiki_page_edit", []string{"context-set", "page-id", "content", "note", "idempotency-key", "version-token"}, true},
	}
	root := newECTrialTestRoot()
	for _, tc := range cases {
		t.Run(tc.path, func(t *testing.T) {
			command, rest, err := root.Find(strings.Fields(tc.path))
			if err != nil || len(rest) != 0 || command.CommandPath() != "dws "+tc.path {
				t.Fatalf("Wiki command missing: %s; command=%v rest=%v error=%v", tc.path, command, rest, err)
			}
			for _, flag := range tc.flags {
				if command.Flags().Lookup(flag) == nil {
					t.Errorf("missing --%s", flag)
				}
			}
			if tc.path == "ec read" && command.Flags().Lookup("wiki-id") != nil {
				t.Fatal("ec read still exposes the removed --wiki-id flag")
			}
			tool := schemaContractPayloadForBoundCanonicals(t, root, tc.canonical).Tools[tc.canonical]
			if tc.path == "ec read" {
				description, _ := tool["description"].(string)
				if !strings.Contains(description, "readRef") || !strings.Contains(description, "--page-id") || !strings.Contains(description, "32768") || !strings.Contains(description, "65536") {
					t.Fatalf("Schema should explain readRef, maxBytes 32768/65536, and page-id: %s", description)
				}
			}
			if tc.path == "ec tree" {
				for _, name := range []string{"wiki-id", "version-token"} {
					if f := command.Flags().Lookup(name); f == nil || f.Hidden || !strings.Contains(f.Usage, "已废弃") {
						t.Fatalf("expected visible deprecated --%s flag: %v", name, f)
					}
				}
			}
			if tool["availability"] != "available" || tool["result"] == nil {
				t.Fatalf("incomplete Schema: %v", tool)
			}
			wantEffect, wantConfirmation := "read", "not_required"
			if tc.write {
				wantEffect, wantConfirmation = "write", "user_required"
			}
			if tool["effect"] != wantEffect || tool["confirmation"] != wantConfirmation {
				t.Fatalf("incorrect safety: %v", tool)
			}
		})
	}
}

func wikiRuntime(t *testing.T, reply func(string, map[string]any) (transport.ToolCallResult, error)) *contextRuntime {
	t.Helper()
	return &contextRuntime{sessionFn: func(_ context.Context, mcp string, scope []string) (contextSession, error) {
		if mcp != "10780" || !reflect.DeepEqual(scope, []string{"set-a"}) {
			t.Fatalf("wrong MCP identity/scope: %q %v", mcp, scope)
		}
		return contextSession{invoke: func(_ context.Context, tool string, args map[string]any) (transport.ToolCallResult, error) {
			if args["contextSetId"] != "set-a" {
				t.Fatalf("missing business scope: %v", args)
			}
			for key := range args {
				if strings.HasPrefix(key, "local") {
					t.Fatalf("local argument sent: %s", key)
				}
			}
			return reply(tool, args)
		}}, nil
	}}
}

func runWiki(t *testing.T, runtime *contextRuntime, argv ...string) (map[string]any, error) {
	t.Helper()
	command := contextGroup("ec", "")
	mountContextWiki(command, runtime)
	command.PersistentFlags().Bool("yes", false, "")
	command.PersistentFlags().Bool("dry-run", false, "")
	var out bytes.Buffer
	command.SetOut(&out)
	command.SetErr(&bytes.Buffer{})
	command.SetIn(strings.NewReader(""))
	command.SetArgs(argv)
	leaf, err := corecmd.ExecuteCForTest(command)
	if err != nil {
		return nil, err
	}
	if _, _, err = output.EmitStoredResult(leaf); err != nil {
		return nil, err
	}
	var result map[string]any
	if err = json.Unmarshal(out.Bytes(), &result); err != nil {
		t.Fatalf("invalid unified output %q: %v", out.String(), err)
	}
	return result, nil
}

func wikiBusiness(result map[string]any) map[string]any {
	return result["data"].(map[string]any)["result"].(map[string]any)
}

func wikiDetail() map[string]any {
	return map[string]any{"contextSetId": "set-a", "pageId": "page-a", "type": "article", "bodyMd": "old"}
}
func wikiReceipt() map[string]any {
	return map[string]any{"contextSetId": "set-a", "pageId": "page-a", "materialized": true, "superseded": false, "revisionNo": 2}
}

func TestCrossPlatformCoverageContextWikiEditableViewPreservesBody(t *testing.T) {
	const body = "  # Editable Markdown\n\n    keep indentation\n"
	runtime := wikiRuntime(t, func(tool string, args map[string]any) (transport.ToolCallResult, error) {
		if tool != contextWikiEditDetailTool || !reflect.DeepEqual(args, map[string]any{"contextSetId": "set-a", "pageId": "page-a", "versionToken": "v1"}) {
			t.Fatalf("editable view dispatch: %s %v", tool, args)
		}
		return contextTestResult(t, map[string]any{"contextSetId": "set-a", "pageId": "page-a", "type": "article", "bodyMd": body}), nil
	})
	got, err := runWiki(t, runtime, "read", "--context-set", "set-a", "--page-id", "page-a", "--view", "edit", "--version-token", "v1")
	if err != nil || wikiBusiness(got)["bodyMd"] != body {
		t.Fatalf("editable Markdown round trip: %v %v", got, err)
	}
}

func TestCrossPlatformCoverageContextWikiEditableViewValidation(t *testing.T) {
	for _, extra := range [][]string{{"--task-id", "task-a"}, {"--max-content-length", "10"}} {
		runtime := wikiRuntime(t, func(string, map[string]any) (transport.ToolCallResult, error) {
			t.Fatal("invalid mixed view dispatched")
			return transport.ToolCallResult{}, nil
		})
		_, err := runWiki(t, runtime, append([]string{"read", "--context-set", "set-a", "--page-id", "page-a", "--view", "edit"}, extra...)...)
		if err == nil {
			t.Fatal("accepted incompatible editable view flags")
		}
	}
	for _, detail := range []map[string]any{
		{"contextSetId": "set-a", "pageId": "other", "type": "article", "bodyMd": "body"},
		{"contextSetId": "set-a", "pageId": "page-a", "type": "article"},
		{"contextSetId": "set-a", "pageId": "page-a", "bodyMd": "body"},
	} {
		runtime := wikiRuntime(t, func(string, map[string]any) (transport.ToolCallResult, error) {
			return contextTestResult(t, detail), nil
		})
		if _, err := runWiki(t, runtime, "read", "--context-set", "set-a", "--page-id", "page-a", "--view", "edit"); err == nil {
			t.Fatal("accepted invalid editable page response")
		}
	}
}

func TestCrossPlatformCoverageContextWikiReadPreservesFieldsAndScope(t *testing.T) {
	cases := []struct {
		argv              []string
		tool              string
		wantArgs, payload map[string]any
	}{
		{[]string{"wiki", "ls", "--context-set", "set-a"}, "context_wiki_list", map[string]any{"contextSetId": "set-a"}, map[string]any{"contextSetId": "set-a", "items": []any{map[string]any{"wikiId": "wiki-a", "servingStatus": "BUILDING"}}}},
		{[]string{"wiki", "stat", "--context-set", "set-a", "--view", "status", "--wiki-id", "wiki-a", "--version-token", "v1"}, "context_wiki_status", map[string]any{"contextSetId": "set-a", "wikiId": "wiki-a", "versionToken": "v1"}, map[string]any{"contextSetId": "set-a", "sources": []any{}, "wiki": map[string]any{"wikiId": "wiki-a"}, "buildProgress": map[string]any{"status": "RUNNING"}, "versionToken": "v1"}},
		{[]string{"read", "--context-set", "set-a", "--page-id", "page-a", "--max-content-length", "10", "--version-token", "v1"}, "context_wiki_page_get", map[string]any{"contextSetId": "set-a", "pageId": "page-a", "maxContentLength": 10, "versionToken": "v1"}, map[string]any{"contextSetId": "set-a", "versionToken": "v1", "truncated": true, "contentLength": 100, "page": map[string]any{"pageId": "page-a", "content": "partial"}}},
	}
	for _, tc := range cases {
		t.Run(tc.tool, func(t *testing.T) {
			calls := 0
			runtime := wikiRuntime(t, func(tool string, args map[string]any) (transport.ToolCallResult, error) {
				calls++
				if tool != tc.tool || !reflect.DeepEqual(args, tc.wantArgs) {
					t.Fatalf("request %s %v; want %s %v", tool, args, tc.tool, tc.wantArgs)
				}
				return contextTestResult(t, tc.payload), nil
			})
			got, err := runWiki(t, runtime, tc.argv...)
			if err != nil || got["outcome"] != "success" || calls != 1 {
				t.Fatalf("result %v, error %v, calls %d", got, err, calls)
			}
			body := wikiBusiness(got)
			want, _ := json.Marshal(tc.payload)
			actual, _ := json.Marshal(body)
			if !bytes.Equal(want, actual) {
				t.Fatalf("business fields changed: %s != %s", actual, want)
			}
		})
	}
}

func TestCrossPlatformCoverageContextWikiWindowContinuesWithoutMutatingResponse(t *testing.T) {
	for _, kind := range []string{"wiki ls", "wiki stat"} {
		t.Run(kind, func(t *testing.T) {
			items := []any{map[string]any{"id": "a"}, map[string]any{"id": "b"}, map[string]any{"id": "c"}}
			payload := map[string]any{"contextSetId": "set-a", "versionToken": "v1"}
			field := "items"
			if kind == "wiki stat" {
				field = "sources"
			}
			payload[field] = items
			runtime := wikiRuntime(t, func(_ string, _ map[string]any) (transport.ToolCallResult, error) {
				return contextTestResult(t, payload), nil
			})
			first, err := runWiki(t, runtime, append(strings.Fields(kind), "--context-set", "set-a", "--page-size", "2")...)
			if err != nil {
				t.Fatal(err)
			}
			meta := first["meta"].(map[string]any)["pagination"].(map[string]any)
			if meta["endpoint_exhausted"] != false || meta["items"] != float64(2) {
				t.Fatalf("first page meta %v", meta)
			}
			second, err := runWiki(t, runtime, append(strings.Fields(kind), "--context-set", "set-a", "--page-size", "2", "--cursor", meta["next_token"].(string))...)
			if err != nil {
				t.Fatal(err)
			}
			body := wikiBusiness(second)
			if len(body[field].([]any)) != 1 || body[field].([]any)[0].(map[string]any)["id"] != "c" {
				t.Fatalf("last page %v", body)
			}
			if second["meta"].(map[string]any)["pagination"].(map[string]any)["endpoint_exhausted"] != true || len(items) != 3 {
				t.Fatalf("incomplete final page %v", second)
			}
		})
	}
}

func TestCrossPlatformCoverageContextWikiTreeListWikiContractAndModes(t *testing.T) {
	const space = "98a997be-739f-4e99-85df-bcb8cc687de3"
	const pageRef = "wiki://98a997be-739f-4e99-85df-bcb8cc687de3/p/pid_0123456789ab"

	t.Run("omit path full and compact and readRef roundtrip", func(t *testing.T) {
		for _, mode := range []string{"full", "compact"} {
			t.Run(mode, func(t *testing.T) {
				items := []any{map[string]any{"kind": "wiki_page", "path": "wiki/intro", "title": "Intro", "description": "desc", "readRef": pageRef}}
				if mode == "compact" {
					items = []any{map[string]any{"kind": "folder", "path": "wiki/A", "title": "A"}}
				}
				runtime := contextStubSession(t, func(tool string, args map[string]any) (transport.ToolCallResult, error) {
					if tool == contextWikiListTreeTool {
						want := map[string]any{"contextSetId": space, "limit": 50}
						if !reflect.DeepEqual(args, want) {
							t.Fatalf("unexpected list_wiki args: %#v, want %#v", args, want)
						}
						if _, hasPath := args["path"]; hasPath {
							t.Fatalf("omitted --path should not send path field: %#v", args)
						}
						return contextTestResult(t, map[string]any{
							"status": "complete", "contextSetId": space, "mode": mode, "currentPath": "wiki",
							"items": items, "hasMore": false, "nextCursor": nil, "appliedLimit": 50, "errors": []any{},
						}), nil
					}
					if tool == contextReadTool {
						if args["readRef"] != pageRef || args["maxBytes"] != 32768 {
							t.Fatalf("unexpected read args: %#v", args)
						}
						return contextTestResult(t, map[string]any{"status": "complete", "content": "# Intro"}), nil
					}
					t.Fatalf("unexpected tool %s", tool)
					return transport.ToolCallResult{}, nil
				})
				got, exit := contextGuidanceRunRoot(t, runtime, "tree", "--context-set", space)
				if exit != 0 || got["outcome"] != "success" {
					t.Fatalf("tree %s failed: %v (exit %d)", mode, got, exit)
				}
				data := got["data"].(map[string]any)
				if data["mode"] != mode {
					t.Fatalf("mode = %v, want %s", data["mode"], mode)
				}
				if mode == "compact" && !strings.Contains(stringMapValue(data, "hint"), "--path") {
					t.Fatalf("compact mode should guide --path drilldown: %v", data)
				}
				if mode == "full" {
					gotRef := data["items"].([]any)[0].(map[string]any)["readRef"].(string)
					readGot, readExit := contextGuidanceRunRoot(t, runtime, "read", "--read-ref", gotRef)
					if readExit != 0 || readGot["data"].(map[string]any)["content"] != "# Intro" {
						t.Fatalf("read roundtrip failed: %v (exit %d)", readGot, readExit)
					}
				}
			})
		}
	})

	t.Run("explicit root empty path and wiki path and drilldown with cursor", func(t *testing.T) {
		for _, tc := range []struct {
			name     string
			pathArg  string
			wantPath string
		}{
			{"empty root", "", ""},
			{"wiki root", "wiki", "wiki"},
			{"drilldown", "wiki/EC-CLI 与 Harness", "wiki/EC-CLI 与 Harness"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				runtime := contextStubSession(t, func(tool string, args map[string]any) (transport.ToolCallResult, error) {
					want := map[string]any{"contextSetId": space, "path": tc.wantPath, "limit": 20, "cursor": "cur-1"}
					if tool != contextWikiListTreeTool || !reflect.DeepEqual(args, want) {
						t.Fatalf("called %s %#v; want %#v", tool, args, want)
					}
					return contextTestResult(t, map[string]any{
						"status": "complete", "contextSetId": space, "mode": "directory", "currentPath": "wiki",
						"items":   []any{map[string]any{"kind": "folder", "path": "wiki/Sub", "title": "Sub"}},
						"hasMore": true, "nextCursor": "cur-2", "appliedLimit": 20, "errors": []any{},
					}), nil
				})
				got, exit := contextGuidanceRunRoot(t, runtime, "tree", "--context-set", space, "--path", tc.pathArg, "--limit", "20", "--cursor", "cur-1")
				if exit != 0 || got["outcome"] != "success" {
					t.Fatalf("tree %s failed: %v (exit %d)", tc.name, got, exit)
				}
				pag := got["meta"].(map[string]any)["pagination"].(map[string]any)
				if pag["next_token"] != "cur-2" || pag["endpoint_exhausted"] != false {
					t.Fatalf("unexpected pagination meta: %v", pag)
				}
			})
		}
	})

	t.Run("deprecated page-size alias warns on stderr and maps to limit", func(t *testing.T) {
		runtime := contextStubSession(t, func(tool string, args map[string]any) (transport.ToolCallResult, error) {
			if tool != contextWikiListTreeTool || args["limit"] != 12 {
				t.Fatalf("unexpected args: %s %#v", tool, args)
			}
			return contextTestResult(t, map[string]any{
				"status": "complete", "contextSetId": space, "mode": "full", "currentPath": "wiki",
				"items": []any{}, "hasMore": false, "nextCursor": nil, "appliedLimit": 12, "errors": []any{},
			}), nil
		})
		var stderr bytes.Buffer
		out, exit := contextGuidanceRunRootText(t, t.Context(), runtime, &stderr, "tree", "--context-set", space, "--page-size", "12")
		if exit != 0 || !strings.Contains(stderr.String(), "--page-size 已弃用") {
			t.Fatalf("exit=%d stderr=%q out=%s", exit, stderr.String(), out)
		}
	})

	t.Run("WIKI_NOT_BUILT returns business success with hint", func(t *testing.T) {
		runtime := contextStubSession(t, func(string, map[string]any) (transport.ToolCallResult, error) {
			return contextTestResult(t, map[string]any{
				"status": "unavailable", "reason": "WIKI_NOT_BUILT", "contextSetId": space,
				"currentPath": "wiki", "items": []any{}, "hasMore": false, "appliedLimit": 50, "errors": []any{},
			}), nil
		})
		got, exit := contextGuidanceRunRoot(t, runtime, "tree", "--context-set", space)
		if exit != 0 || got["outcome"] != "success" {
			t.Fatalf("WIKI_NOT_BUILT should succeed: %v (exit %d)", got, exit)
		}
		data := got["data"].(map[string]any)
		if data["status"] != "unavailable" || data["reason"] != "WIKI_NOT_BUILT" || !strings.Contains(stringMapValue(data, "hint"), "WIKI_NOT_BUILT") {
			t.Fatalf("unexpected WIKI_NOT_BUILT payload: %v", data)
		}
	})

	t.Run("partial with hasMore exposes nextCursor in data and meta", func(t *testing.T) {
		runtime := contextStubSession(t, func(string, map[string]any) (transport.ToolCallResult, error) {
			return contextTestResult(t, map[string]any{
				"status": "partial", "contextSetId": space, "mode": "directory", "currentPath": "wiki",
				"items":   []any{map[string]any{"kind": "wiki_page", "path": "wiki/a", "title": "A", "readRef": pageRef}},
				"hasMore": true, "nextCursor": "cur-partial", "appliedLimit": 50, "errors": []any{},
			}), nil
		})
		got, exit := contextGuidanceRunRoot(t, runtime, "tree", "--context-set", space)
		if exit != 0 || got["ok"] != false || got["outcome"] != "partial_failure" {
			t.Fatalf("expected partial_failure: %v (exit %d)", got, exit)
		}
		pag := got["meta"].(map[string]any)["pagination"].(map[string]any)
		if pag["next_token"] != "cur-partial" || pag["endpoint_exhausted"] != false {
			t.Fatalf("partial lost nextCursor in meta: %v", pag)
		}
	})

	t.Run("real failure preserves code field traceId and requestId", func(t *testing.T) {
		for _, tc := range []struct {
			name  string
			reply transport.ToolCallResult
		}{
			{
				"outer success false envelope",
				transport.ToolCallResult{
					Blocks: []transport.ContentBlock{{Type: "text", Text: `{"success":false,"errorCode":"INVALID_ARGUMENT","errorMsg":"Wiki listing failed","traceId":"trace-outer-1","requestId":"req-outer-1","result":{"status":"error","items":[],"hasMore":false,"appliedLimit":50,"errors":[{"code":"INVALID_ARGUMENT","field":"path","message":"Wiki listing failed"}]}}`}},
				},
			},
			{
				"inner status error envelope",
				contextTestResult(t, map[string]any{
					"status": "error", "traceId": "trace-inner-2", "requestId": "req-inner-2", "items": []any{}, "hasMore": false,
					"errors": []any{map[string]any{"code": "CAPABILITY_DISABLED", "field": "contextSetId", "message": "personal space disabled"}},
				}),
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				runtime := contextStubSession(t, func(string, map[string]any) (transport.ToolCallResult, error) {
					return tc.reply, nil
				})
				got, exit := contextGuidanceRunRoot(t, runtime, "tree", "--context-set", space)
				if exit == 0 || got["outcome"] != "failure" {
					t.Fatalf("expected failure: %v (exit %d)", got, exit)
				}
				errObj := got["error"].(map[string]any)
				details := errObj["details"].(map[string]any)
				if errObj["upstream_code"] == "" || errObj["trace_id"] == "" || details["field"] == "" || details["requestId"] == "" {
					t.Fatalf("missing observability fields: %v", errObj)
				}
			})
		}
	})

	for _, lastStatus := range []string{"complete", "error", "unavailable"} {
		t.Run("retain page diagnostics before "+lastStatus, func(t *testing.T) {
			rt := contextStubSession(t, func(_ string, args map[string]any) (transport.ToolCallResult, error) {
				if args["cursor"] == "second" {
					payload := map[string]any{"status": lastStatus, "items": []any{}, "hasMore": false}
					if lastStatus != "complete" {
						payload["errors"] = []any{map[string]any{"code": "SEARCH_TIMEOUT", "field": "path"}}
						payload["traceId"] = "trace-wiki"
					}
					return contextTestResult(t, payload), nil
				}
				return contextTestResult(t, map[string]any{"status": "partial", "items": []any{map[string]any{"path": "wiki/A"}}, "errors": []any{map[string]any{"code": "FIRST_PAGE_ERROR"}}, "hasMore": true, "nextCursor": "second"}), nil
			})
			got, exit := contextGuidanceRunRoot(t, rt, "tree", "--context-set", space, "--all")
			if exit != 0 || got["outcome"] != "partial_failure" {
				t.Fatalf("exit=%d %v", exit, got)
			}
			data := got["data"].(map[string]any)
			summary := data["succeeded"].([]any)[0].(map[string]any)
			if summary["complete"] != false || !strings.Contains(fmt.Sprint(summary["errors"]), "FIRST_PAGE_ERROR") {
				t.Fatal(got)
			}
			if lastStatus != "complete" {
				detail := data["failed"].([]any)[0].(map[string]any)["error"].(map[string]any)
				if summary["nextCursor"] != "second" || detail["trace_id"] != "trace-wiki" || detail["upstream_code"] != "SEARCH_TIMEOUT" {
					t.Fatal(got)
				}
			}
		})
	}

	t.Run("all mode aggregates pages and handles partial safely", func(t *testing.T) {
		calls := 0
		runtime := contextStubSession(t, func(_ string, args map[string]any) (transport.ToolCallResult, error) {
			calls++
			if calls == 1 {
				return contextTestResult(t, map[string]any{
					"status": "complete", "contextSetId": space, "mode": "directory", "currentPath": "wiki",
					"items":   []any{map[string]any{"kind": "folder", "path": "wiki/A", "title": "A"}},
					"hasMore": true, "nextCursor": "cur-p2", "appliedLimit": 50, "errors": []any{},
				}), nil
			}
			if args["cursor"] != "cur-p2" {
				t.Fatalf("expected cur-p2 on page 2, got %#v", args)
			}
			return contextTestResult(t, map[string]any{
				"status": "complete", "contextSetId": space, "mode": "directory", "currentPath": "wiki",
				"items":   []any{map[string]any{"kind": "wiki_page", "path": "wiki/B", "title": "B", "readRef": pageRef}},
				"hasMore": false, "nextCursor": nil, "appliedLimit": 50, "errors": []any{},
			}), nil
		})
		got, exit := contextGuidanceRunRoot(t, runtime, "tree", "--context-set", space, "--all")
		if exit != 0 || got["outcome"] != "success" || calls != 2 {
			t.Fatalf("tree --all failed: %v (exit %d, calls %d)", got, exit, calls)
		}
		data := got["data"].(map[string]any)
		if data["complete"] != true || data["pages"] != float64(2) || len(data["items"].([]any)) != 2 {
			t.Fatalf("unexpected --all merged result: %v", data)
		}

		// Partial failure on page 2 keeps page 1 items and cursor.
		calls = 0
		partialRuntime := contextStubSession(t, func(string, map[string]any) (transport.ToolCallResult, error) {
			calls++
			if calls == 1 {
				return contextTestResult(t, map[string]any{
					"status": "complete", "contextSetId": space, "mode": "directory", "currentPath": "wiki",
					"items":   []any{map[string]any{"kind": "folder", "path": "wiki/A", "title": "A"}},
					"hasMore": true, "nextCursor": "cur-p2", "appliedLimit": 50, "errors": []any{},
				}), nil
			}
			return transport.ToolCallResult{}, errors.New("page 2 timeout")
		})
		pGot, pExit := contextGuidanceRunRoot(t, partialRuntime, "tree", "--context-set", space, "--all")
		if pExit != 0 || pGot["ok"] != false || pGot["outcome"] != "partial_failure" {
			t.Fatalf("expected partial_failure on page 2 error: %v (exit %d)", pGot, pExit)
		}
	})

	t.Run("double colon namespace folder drilldown pagination and read roundtrip", func(t *testing.T) {
		const (
			parentDir = "wiki/A::B"
			nestedDir = "wiki/A::B/Sub::C::D"
			pageRef1  = "wiki://" + space + "/p/pid_111111111111"
			pageRef2  = "wiki://" + space + "/p/pid_222222222222"
		)
		if !contextValidWikiTreePath("wiki/A::B/") || !contextValidWikiTreePath("wiki/服务::模块/中文::说明") || !contextValidWikiTreePath("wiki/A :: B") {
			t.Fatalf("valid double-colon wiki paths rejected")
		}
		if contextValidWikiTreePath("wiki/A::B\xff") {
			t.Fatalf("invalid utf-8 double-colon path accepted")
		}
		calls := 0
		runtime := contextStubSession(t, func(tool string, args map[string]any) (transport.ToolCallResult, error) {
			if tool == contextWikiListTreeTool {
				calls++
				switch calls {
				case 1:
					if _, hasPath := args["path"]; hasPath {
						t.Fatalf("root listing should omit path: %#v", args)
					}
					return contextTestResult(t, map[string]any{
						"status": "complete", "contextSetId": space, "mode": "compact", "currentPath": "wiki",
						"items":   []any{map[string]any{"kind": "folder", "path": parentDir, "title": "A::B"}},
						"hasMore": false, "nextCursor": nil, "appliedLimit": 50, "errors": []any{},
					}), nil
				case 2:
					if args["path"] != parentDir || args["cursor"] != nil {
						t.Fatalf("drilldown page 1 args = %#v, want path=%q without cursor", args, parentDir)
					}
					return contextTestResult(t, map[string]any{
						"status": "complete", "contextSetId": space, "mode": "directory", "currentPath": parentDir,
						"items": []any{
							map[string]any{"kind": "folder", "path": nestedDir, "title": "Sub::C::D"},
							map[string]any{"kind": "wiki_page", "path": parentDir + "/page-1", "title": "Page 1", "readRef": pageRef1},
						},
						"hasMore": true, "nextCursor": "cur1_ns_page2", "appliedLimit": 50, "errors": []any{},
					}), nil
				case 3:
					if args["path"] != parentDir || args["cursor"] != "cur1_ns_page2" {
						t.Fatalf("drilldown page 2 args = %#v, want path=%q cursor=cur1_ns_page2", args, parentDir)
					}
					return contextTestResult(t, map[string]any{
						"status": "complete", "contextSetId": space, "mode": "directory", "currentPath": parentDir,
						"items":   []any{map[string]any{"kind": "wiki_page", "path": parentDir + "/page-2", "title": "Page 2", "readRef": pageRef2}},
						"hasMore": false, "nextCursor": nil, "appliedLimit": 50, "errors": []any{},
					}), nil
				case 4:
					if args["path"] != nestedDir {
						t.Fatalf("nested drilldown args = %#v, want path=%q", args, nestedDir)
					}
					return contextTestResult(t, map[string]any{
						"status": "complete", "contextSetId": space, "mode": "directory", "currentPath": nestedDir,
						"items":   []any{map[string]any{"kind": "wiki_page", "path": nestedDir + "/leaf", "title": "Leaf", "readRef": pageRef2}},
						"hasMore": false, "nextCursor": nil, "appliedLimit": 50, "errors": []any{},
					}), nil
				default:
					t.Fatalf("unexpected list_wiki call #%d: %#v", calls, args)
				}
			}
			if tool == contextReadTool {
				if args["readRef"] != pageRef2 {
					t.Fatalf("unexpected readRef %#v, want %q", args["readRef"], pageRef2)
				}
				return contextTestResult(t, map[string]any{"status": "complete", "content": "# Leaf Body"}), nil
			}
			t.Fatalf("unexpected tool %s", tool)
			return transport.ToolCallResult{}, nil
		})
		rootGot, rootExit := contextGuidanceRunRoot(t, runtime, "tree", "--context-set", space, "--all")
		if rootExit != 0 || rootGot["outcome"] != "success" {
			t.Fatalf("root tree failed: %v (exit %d)", rootGot, rootExit)
		}
		dirPath := rootGot["data"].(map[string]any)["items"].([]any)[0].(map[string]any)["path"].(string)
		if dirPath != parentDir {
			t.Fatalf("root folder path = %q, want %q", dirPath, parentDir)
		}
		subGot, subExit := contextGuidanceRunRoot(t, runtime, "tree", "--context-set", space, "--all", "--path", dirPath)
		if subExit != 0 || subGot["outcome"] != "success" {
			t.Fatalf("double-colon tree --all failed: %v (exit %d)", subGot, subExit)
		}
		subData := subGot["data"].(map[string]any)
		subItems := subData["items"].([]any)
		if subData["pages"] != float64(2) || len(subItems) != 3 {
			t.Fatalf("expected 2 pages / 3 items, got %v", subData)
		}
		nestedPath := subItems[0].(map[string]any)["path"].(string)
		nestedGot, nestedExit := contextGuidanceRunRoot(t, runtime, "tree", "--context-set", space, "--path", nestedPath)
		if nestedExit != 0 || nestedGot["outcome"] != "success" {
			t.Fatalf("nested double-colon tree failed: %v (exit %d)", nestedGot, nestedExit)
		}
		leafRef := nestedGot["data"].(map[string]any)["items"].([]any)[0].(map[string]any)["readRef"].(string)
		readGot, readExit := contextGuidanceRunRoot(t, runtime, "read", "--read-ref", leafRef)
		if readExit != 0 || readGot["data"].(map[string]any)["content"] != "# Leaf Body" {
			t.Fatalf("read after double-colon drilldown failed: %v (exit %d)", readGot, readExit)
		}
	})
}

func TestCrossPlatformCoverageContextWikiRejectsChangedCursor(t *testing.T) {
	payload := map[string]any{"contextSetId": "set-a", "items": []any{map[string]any{"wikiId": "a"}, map[string]any{"wikiId": "b"}}}
	runtime := wikiRuntime(t, func(_ string, _ map[string]any) (transport.ToolCallResult, error) {
		return contextTestResult(t, payload), nil
	})
	first, err := runWiki(t, runtime, "wiki", "ls", "--context-set", "set-a", "--page-size", "1")
	if err != nil {
		t.Fatal(err)
	}
	cursor := first["meta"].(map[string]any)["pagination"].(map[string]any)["next_token"].(string)
	payload["items"] = []any{map[string]any{"wikiId": "changed"}}
	_, err = runWiki(t, runtime, "wiki", "ls", "--context-set", "set-a", "--cursor", cursor)
	var typed *apperrors.Error
	if !errors.As(err, &typed) || typed.Reason != "context_wiki_cursor_changed" {
		t.Fatalf("changed snapshot accepted: %v", err)
	}
}

func TestCrossPlatformCoverageContextWikiValidationStopsDispatch(t *testing.T) {
	const validUUID = "98a997be-739f-4e99-85df-bcb8cc687de3"
	cases := [][]string{
		{"wiki", "ls"}, {"wiki", "ls", "--context-set", "a,b"}, {"wiki", "ls", "--context-set", "set-a", "--page-size", "0"},
		{"tree", "--context-set", "set-a"},
		{"tree", "--context-set", validUUID, "--wiki-id", "dswiki_123"},
		{"tree", "--context-set", validUUID, "--version-token", "v1"},
		{"tree", "--context-set", validUUID, "--limit", "0"},
		{"tree", "--context-set", validUUID, "--limit", "101"},
		{"tree", "--context-set", validUUID, "--page-size", "101"},
		{"tree", "--context-set", validUUID, "--limit", "10", "--page-size", "20"},
		{"tree", "--context-set", validUUID, "--path", "/abs"},
		{"tree", "--context-set", validUUID, "--path", "/wiki/A::B"},
		{"tree", "--context-set", validUUID, "--path", "wiki/../secret"},
		{"tree", "--context-set", validUUID, "--path", "wiki/../A::B"},
		{"tree", "--context-set", validUUID, "--path", "wiki/A::B/.."},
		{"tree", "--context-set", validUUID, "--path", "wiki/./A::B"},
		{"tree", "--context-set", validUUID, "--path", "wiki//A::B"},
		{"tree", "--context-set", validUUID, "--path", "wiki%2fa"},
		{"tree", "--context-set", validUUID, "--path", "wiki/A::B%2fC"},
		{"tree", "--context-set", validUUID, "--path", "wiki/A::B%2FC"},
		{"tree", "--context-set", validUUID, "--path", "wiki/A::B%5cC"},
		{"tree", "--context-set", validUUID, "--path", "wiki/A::B%2e%2e"},
		{"tree", "--context-set", validUUID, "--path", "wiki/A::B%00"},
		{"tree", "--context-set", validUUID, "--path", "wiki/A::B\\sub"},
		{"tree", "--context-set", validUUID, "--path", "wiki/A::B\nsub"},
		{"tree", "--context-set", validUUID, "--path", "wiki/A::B\x00sub"},
		{"tree", "--context-set", validUUID, "--path", "wiki/A::B\x7fsub"},
		{"tree", "--context-set", validUUID, "--path", "A::B"},
		{"tree", "--context-set", validUUID, "--path", "http::evil"},
		{"tree", "--context-set", validUUID, "--path", "https://example.com/a"},
		{"tree", "--context-set", validUUID, "--path", "wiki://" + validUUID + "/p/pid_0123456789ab"},
		{"tree", "--context-set", validUUID, "--path", "javascript:alert(1)"},
		{"tree", "--context-set", validUUID, "--path", "wiki/https://example.com"},
		{"tree", "--context-set", validUUID, "--path", "wiki/javascript:alert(1)"},
		{"tree", "--context-set", validUUID, "--path", "wiki/a:b"},
		{"tree", "--context-set", validUUID, "--path", "wiki/a::b:c"},
		{"tree", "--context-set", validUUID, "--path", "wiki/::"},
		{"tree", "--context-set", validUUID, "--path", "wiki/::B"},
		{"tree", "--context-set", validUUID, "--path", "wiki/A::"},
		{"tree", "--context-set", validUUID, "--path", "wiki/A:::B"},
		{"tree", "--context-set", validUUID, "--path", "wiki/A::::B"},
		{"tree", "--context-set", validUUID, "--path", "wiki/ :: "},
		{"tree", "--context-set", validUUID, "--path", "wiki/" + strings.Repeat("a", 1018) + "::b"},
		{"tree", "--context-set", validUUID, "--cursor", " "},
		{"tree", "--context-set", validUUID, "--all", "--cursor", "cur-1"},
		{"wiki", "ls", "--context-set", "set-a", "--cursor", "invalid"}, {"wiki", "stat", "--context-set", "set-a", "--view", "unknown"},
		{"read", "--context-set", "set-a"}, {"read", "--context-set", "set-a", "--page-id", "page-a", "--max-content-length", "0"},
		{"read", "--context-set", "set-a", "--page-id", "page-a", "--task-id", "task-a", "--max-content-length", "1"},
		{"read", "--context-set", "set-a", "--page-id", "page\na"}, {"read", "--context-set", "set-a", "--page-id", strings.Repeat("p", 8193)},
		{"write", "--context-set", "set-a", "--page-id", "page-a", "--yes"},
	}
	for _, argv := range cases {
		t.Run(strings.Join(argv, " "), func(t *testing.T) {
			runtime := &contextRuntime{sessionFn: func(context.Context, string, []string) (contextSession, error) {
				t.Fatal("invalid arguments dispatched")
				return contextSession{}, nil
			}}
			_, err := runWiki(t, runtime, argv...)
			var typed *apperrors.Error
			if err == nil || !errors.As(err, &typed) || typed.ExitCode() != 3 {
				t.Fatalf("expected validation failure: %v", err)
			}
		})
	}
}

func TestCrossPlatformCoverageContextWikiDryRunNeverCallsService(t *testing.T) {
	for _, argv := range [][]string{{"wiki", "ls"}, {"wiki", "stat"}, {"read", "--page-id", "page-a"}, {"read", "--page-id", "page-a", "--task-id", "task-a"}, {"write", "--page-id", "page-a", "--content", "new"}} {
		t.Run(strings.Join(argv, " "), func(t *testing.T) {
			runtime := &contextRuntime{sessionFn: func(context.Context, string, []string) (contextSession, error) {
				t.Fatal("dry run dispatched")
				return contextSession{}, nil
			}}
			got, err := runWiki(t, runtime, append(argv, "--context-set", "set-a", "--dry-run")...)
			if err != nil || got["dry_run"] != true || wikiBusiness(got)["executed"] != false {
				t.Fatalf("preview %v error %v", got, err)
			}
		})
	}
	const validUUID = "98a997be-739f-4e99-85df-bcb8cc687de3"
	treeDry, err := runWiki(t, &contextRuntime{}, "tree", "--context-set", validUUID, "--path", "", "--all", "--dry-run")
	if err != nil || treeDry["dry_run"] != true || treeDry["data"].(map[string]any)["tool"] != contextWikiListTreeTool || treeDry["data"].(map[string]any)["all"] != true {
		t.Fatalf("tree dry run %v %v", treeDry, err)
	}
	runtime := &contextRuntime{flags: &GlobalFlags{DryRun: true}}
	if got, err := runWiki(t, runtime, "wiki", "ls", "--context-set", "set-a"); err != nil || got["dry_run"] != true {
		t.Fatalf("runtime dry run %v %v", got, err)
	}
}

func TestCrossPlatformCoverageContextWikiReadErrorsAreNotSuccess(t *testing.T) {
	const validUUID = "98a997be-739f-4e99-85df-bcb8cc687de3"
	for _, tc := range []struct {
		argv    []string
		payload map[string]any
	}{
		{[]string{"wiki", "ls", "--context-set", "set-a"}, map[string]any{"contextSetId": "wrong", "items": []any{}}},
		{[]string{"wiki", "ls", "--context-set", "set-a"}, map[string]any{"contextSetId": "set-a", "items": "not-array"}},
		{[]string{"read", "--context-set", "set-a", "--page-id", "page-a"}, map[string]any{"contextSetId": "set-a", "page": map[string]any{"pageId": "wrong"}}},
		{[]string{"wiki", "ls", "--context-set", "set-a"}, map[string]any{"success": false, "errorCode": "FORBIDDEN", "errorMsg": "no access"}},
	} {
		t.Run(fmt.Sprint(tc.argv, tc.payload), func(t *testing.T) {
			runtime := wikiRuntime(t, func(string, map[string]any) (transport.ToolCallResult, error) {
				return contextTestResult(t, tc.payload), nil
			})
			if got, err := runWiki(t, runtime, tc.argv...); err == nil {
				t.Fatalf("malformed response succeeded: %v", got)
			}
		})
	}
	for _, payload := range []map[string]any{
		{"status": "complete", "contextSetId": "wrong-uuid", "items": []any{}},
		{"status": "complete", "contextSetId": validUUID},
		{"status": "complete", "contextSetId": validUUID, "items": []any{}, "nextCursor": 123},
		{"status": "unavailable", "reason": "OTHER", "contextSetId": validUUID, "items": []any{}},
		{"status": "partial", "contextSetId": validUUID, "items": []any{}, "hasMore": false},
		{"status": "unknown", "contextSetId": validUUID, "items": []any{}},
	} {
		runtime := contextStubSession(t, func(string, map[string]any) (transport.ToolCallResult, error) {
			return contextTestResult(t, payload), nil
		})
		if got, err := runWiki(t, runtime, "tree", "--context-set", validUUID); err == nil {
			t.Fatalf("malformed list_wiki succeeded: %v", got)
		}
	}
	serviceError := errors.New("service unavailable")
	runtime := &contextRuntime{sessionFn: func(context.Context, string, []string) (contextSession, error) { return contextSession{}, serviceError }}
	if _, err := runWiki(t, runtime, "wiki", "ls", "--context-set", "set-a"); !errors.Is(err, serviceError) {
		t.Fatalf("session error lost: %v", err)
	}
	runtime = wikiRuntime(t, func(string, map[string]any) (transport.ToolCallResult, error) {
		return transport.ToolCallResult{}, serviceError
	})
	if _, err := runWiki(t, runtime, "wiki", "ls", "--context-set", "set-a"); !errors.Is(err, serviceError) {
		t.Fatalf("tool error lost: %v", err)
	}
}

func TestCrossPlatformCoverageContextWikiEditReadsDetailAndPreservesMarkdown(t *testing.T) {
	var calls []string
	const content = " \n# 正文\n  保留缩进\n"
	runtime := wikiRuntime(t, func(tool string, args map[string]any) (transport.ToolCallResult, error) {
		calls = append(calls, tool)
		if tool == "context_wiki_page_edit_detail" {
			if !reflect.DeepEqual(args, map[string]any{"contextSetId": "set-a", "pageId": "page-a", "versionToken": "v1"}) {
				t.Fatalf("detail args %v", args)
			}
			return contextTestResult(t, wikiDetail()), nil
		}
		if tool != "context_wiki_page_edit" || args["bodyMd"] != content || args["note"] != "修改说明" || args["idempotencyKey"] != "key-a" || args["versionToken"] != "v1" {
			t.Fatalf("edit args %s %v", tool, args)
		}
		return contextTestResult(t, wikiReceipt()), nil
	})
	got, err := runWiki(t, runtime, "write", "--context-set", "set-a", "--page-id", "page-a", "--content", content, "--note", "修改说明", "--version-token", "v1", "--idempotency-key", "key-a", "--yes")
	if err != nil || got["outcome"] != "success" || wikiBusiness(got)["revisionNo"] != float64(2) || !reflect.DeepEqual(calls, []string{"context_wiki_page_edit_detail", "context_wiki_page_edit"}) {
		t.Fatalf("edit %v %v calls %v", got, err, calls)
	}
}

func TestCrossPlatformCoverageContextWikiEditRequiresConfirmation(t *testing.T) {
	runtime := &contextRuntime{sessionFn: func(context.Context, string, []string) (contextSession, error) {
		t.Fatal("unconfirmed edit dispatched")
		return contextSession{}, nil
	}}
	_, err := runWiki(t, runtime, "write", "--context-set", "set-a", "--page-id", "page-a", "--content", "new")
	var typed *apperrors.Error
	if !errors.As(err, &typed) || typed.Reason != "confirmation_required" {
		t.Fatalf("edit gate %v", err)
	}
}

func TestCrossPlatformCoverageContextWikiEditRetryKeepsGeneratedKey(t *testing.T) {
	var writes []map[string]any
	runtime := wikiRuntime(t, func(tool string, args map[string]any) (transport.ToolCallResult, error) {
		if tool == "context_wiki_page_edit_detail" {
			return contextTestResult(t, wikiDetail()), nil
		}
		writes = append(writes, args)
		if len(writes) == 1 {
			return transport.ToolCallResult{}, apperrors.NewAPI("unknown response", apperrors.WithReason("published_mcp_execution_unknown"))
		}
		return contextTestResult(t, wikiReceipt()), nil
	})
	got, err := runWiki(t, runtime, "write", "--context-set", "set-a", "--page-id", "page-a", "--content", "new", "--yes")
	if err != nil || len(writes) != 2 || !reflect.DeepEqual(writes[0], writes[1]) {
		t.Fatalf("retry %v %v %v", got, err, writes)
	}
	key := writes[0]["idempotencyKey"].(string)
	if !strings.HasPrefix(key, "dws-context-wiki-edit-") || got["data"].(map[string]any)["idempotencyKey"] != key {
		t.Fatalf("missing stable recovery key %v", got)
	}
}

func TestCrossPlatformCoverageContextWikiEditUnknownResponseCarriesRecoveryKey(t *testing.T) {
	writes := 0
	runtime := wikiRuntime(t, func(tool string, args map[string]any) (transport.ToolCallResult, error) {
		if tool == "context_wiki_page_edit_detail" {
			return contextTestResult(t, wikiDetail()), nil
		}
		writes++
		return transport.ToolCallResult{}, apperrors.NewAPI("unknown", apperrors.WithReason("published_mcp_execution_unknown"))
	})
	_, err := runWiki(t, runtime, "write", "--context-set", "set-a", "--page-id", "page-a", "--content", "new", "--idempotency-key", "stable-key", "--yes")
	var typed *apperrors.Error
	if writes != 2 || !errors.As(err, &typed) || typed.Reason != "published_mcp_execution_unknown" || !strings.Contains(err.Error(), "stable-key") {
		t.Fatalf("unknown edit %v, writes %d", err, writes)
	}
}

func TestCrossPlatformCoverageContextWikiEditKeepsAcceptancePending(t *testing.T) {
	for _, extra := range []map[string]any{{"taskId": "task-a", "status": "RUNNING"}, {"taskId": "task-a"}, {"reviewId": "review-a", "gate": "review"}} {
		t.Run(fmt.Sprint(extra), func(t *testing.T) {
			receipt := wikiReceipt()
			receipt["materialized"] = false
			for key, value := range extra {
				receipt[key] = value
			}
			runtime := wikiRuntime(t, func(tool string, _ map[string]any) (transport.ToolCallResult, error) {
				if tool == "context_wiki_page_edit_detail" {
					return contextTestResult(t, wikiDetail()), nil
				}
				return contextTestResult(t, receipt), nil
			})
			got, err := runWiki(t, runtime, "write", "--context-set", "set-a", "--page-id", "page-a", "--content", "new", "--yes")
			if err != nil || got["outcome"] != "pending" || wikiBusiness(got)["materialized"] != false {
				t.Fatalf("acceptance reported as applied: %v %v", got, err)
			}
			operation := got["meta"].(map[string]any)["operation"].(map[string]any)
			want := "dws ec read --context-set 'set-a' --page-id 'page-a'"
			if extra["taskId"] != nil {
				want = "dws ec wiki task status --context-set 'set-a' --page-id 'page-a' --task-id 'task-a'"
			}
			if operation["next_command"] != want {
				t.Fatalf("invalid recovery command %v", operation)
			}
		})
	}
}

func TestCrossPlatformCoverageContextWikiEditRejectsInvalidDetailsAndReceipts(t *testing.T) {
	cases := []struct {
		name            string
		detail, receipt map[string]any
	}{
		{"homepage", map[string]any{"contextSetId": "set-a", "pageId": "page-a", "type": " Homepage ", "bodyMd": "old"}, nil},
		{"index", map[string]any{"contextSetId": "set-a", "pageId": "page-a", "type": "index", "bodyMd": "old"}, nil},
		{"missing body", map[string]any{"contextSetId": "set-a", "pageId": "page-a", "type": "article"}, nil},
		{"missing type", map[string]any{"contextSetId": "set-a", "pageId": "page-a", "bodyMd": "old"}, nil},
		{"wrong detail", map[string]any{"contextSetId": "wrong", "pageId": "page-a", "type": "article", "bodyMd": "old"}, nil},
		{"wrong receipt", wikiDetail(), map[string]any{"contextSetId": "wrong", "pageId": "page-a", "materialized": true}},
		{"superseded", wikiDetail(), map[string]any{"contextSetId": "set-a", "pageId": "page-a", "materialized": true, "superseded": true}},
		{"unconfirmed", wikiDetail(), map[string]any{"contextSetId": "set-a", "pageId": "page-a", "materialized": false}},
		{"failed task", wikiDetail(), map[string]any{"contextSetId": "set-a", "pageId": "page-a", "materialized": false, "taskId": "task-a", "status": "FAILED"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			writes := 0
			runtime := wikiRuntime(t, func(tool string, _ map[string]any) (transport.ToolCallResult, error) {
				if tool == "context_wiki_page_edit_detail" {
					return contextTestResult(t, tc.detail), nil
				}
				writes++
				return contextTestResult(t, tc.receipt), nil
			})
			if got, err := runWiki(t, runtime, "write", "--context-set", "set-a", "--page-id", "page-a", "--content", "new", "--yes"); err == nil {
				t.Fatalf("invalid edit succeeded: %v", got)
			}
			if tc.receipt == nil && writes != 0 {
				t.Fatalf("forbidden edit was submitted %d times", writes)
			}
		})
	}
}

func TestCrossPlatformCoverageContextWikiEditPropagatesServiceFailure(t *testing.T) {
	failure := errors.New("unavailable")
	runtime := &contextRuntime{sessionFn: func(context.Context, string, []string) (contextSession, error) { return contextSession{}, failure }}
	if _, err := runWiki(t, runtime, "write", "--context-set", "set-a", "--page-id", "page-a", "--content", "new", "--yes"); !errors.Is(err, failure) {
		t.Fatalf("session error lost: %v", err)
	}
	runtime = wikiRuntime(t, func(string, map[string]any) (transport.ToolCallResult, error) {
		return transport.ToolCallResult{}, failure
	})
	if _, err := runWiki(t, runtime, "write", "--context-set", "set-a", "--page-id", "page-a", "--content", "new", "--yes"); !errors.Is(err, failure) {
		t.Fatalf("detail error lost: %v", err)
	}
}

func TestCrossPlatformCoverageContextWikiOperationDoesNotResubmitEdit(t *testing.T) {
	cases := []struct{ state, outcome, want string }{
		{"SUCCEEDED", "APPLIED", "success"}, {"SUCCEEDED", "NO_CHANGE", "success"}, {"RUNNING", "", "pending"}, {"SUCCEEDED", "", "pending"}, {"PENDING_CONFIRMATION", "", "pending"},
		{"FAILED", "", "error"}, {"CANCELLED", "", "error"}, {"SUCCEEDED", "SUPERSEDED", "error"}, {"", "", "error"},
	}
	for _, tc := range cases {
		t.Run(tc.state+tc.outcome, func(t *testing.T) {
			runtime := wikiRuntime(t, func(tool string, args map[string]any) (transport.ToolCallResult, error) {
				if tool != "context_wiki_page_operation_get" || !reflect.DeepEqual(args, map[string]any{"contextSetId": "set-a", "pageId": "page-a", "taskId": "task-a", "versionToken": "v1"}) {
					t.Fatalf("operation called %s %v", tool, args)
				}
				return contextTestResult(t, map[string]any{"taskId": "task-a", "status": tc.state, "outcome": tc.outcome, "errorCode": "EDIT_FAILED"}), nil
			})
			got, err := runWiki(t, runtime, "read", "--context-set", "set-a", "--page-id", "page-a", "--task-id", "task-a", "--version-token", "v1")
			if tc.want == "error" {
				if err == nil {
					t.Fatalf("operation succeeded: %v", got)
				}
				return
			}
			if err != nil || got["outcome"] != tc.want || wikiBusiness(got)["status"] != tc.state {
				t.Fatalf("operation %v %v", got, err)
			}
		})
	}
}

// Component test: exercise the framework's real file/stdin resolution without
// contacting a service or changing the user's files.
func TestCrossPlatformCoverageContextWikiEditContentFileAndStdin(t *testing.T) {
	const body = "# Markdown\n  preserve spaces\n"
	file := filepath.Join(t.TempDir(), "page.md")
	if err := os.WriteFile(file, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	for _, input := range []string{"@" + file, "-"} {
		t.Run(input, func(t *testing.T) {
			command := contextGroup("ec", "")
			mountContextWiki(command, &contextRuntime{})
			command.PersistentFlags().Bool("dry-run", true, "")
			command.SetArgs([]string{"write", "--context-set", "set-a", "--page-id", "page-a", "--content", input, "--dry-run"})
			command.SetIn(strings.NewReader(body))
			var out bytes.Buffer
			command.SetOut(&out)
			leaf, err := corecmd.ExecuteCForTest(command)
			if err != nil {
				t.Fatal(err)
			}
			if _, _, err := output.EmitStoredResult(leaf); err != nil {
				t.Fatal(err)
			}
			var envelope map[string]any
			if err = json.Unmarshal(out.Bytes(), &envelope); err != nil {
				t.Fatal(err)
			}
			if wikiBusiness(envelope)["arguments"].(map[string]any)["bodyMd"] != body {
				t.Fatalf("Markdown changed: %s", out.String())
			}
		})
	}
}

func TestCrossPlatformCoverageContextWikiCursorBoundsAndInvalidBusinessData(t *testing.T) {
	for _, cursor := range []string{"missing", strings.Repeat("a", 64) + ":0", strings.Repeat("g", 64) + ":1", strings.Repeat("a", 64) + ":overflow", strings.Repeat("a", 64) + ":-1"} {
		if _, _, err := contextWikiCursor(cursor); err == nil {
			t.Errorf("invalid cursor accepted: %s", cursor)
		}
	}
	if _, err := contextWikiWindow("tool", map[string]any{}, map[string]any{"items": []any{}, "bad": make(chan int)}, map[string]any{}, "items"); err == nil {
		t.Fatal("non-JSON response accepted")
	}
	if _, err := contextWikiWindow("tool", map[string]any{}, map[string]any{"items": []any{}}, map[string]any{"localCursor": "bad"}, "items"); err == nil {
		t.Fatal("malformed cursor accepted")
	}
	if _, err := contextWikiOperationResult("set-a", map[string]any{"taskId": "expected"}, map[string]any{"taskId": "wrong", "status": "RUNNING"}); err == nil {
		t.Fatal("wrong task response accepted")
	}
	if got := contextWikiNextCommand("set'a", "page-a", "task-a"); !strings.Contains(got, "'set'\\''a'") {
		t.Fatalf("unsafe recovery command %s", got)
	}
}
