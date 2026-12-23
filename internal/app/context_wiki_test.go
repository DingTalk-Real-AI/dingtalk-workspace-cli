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
		{"ec tree", "ec.wiki_tree", []string{"context-set", "wiki-id", "version-token"}, false},
		{"ec read", "ec.wiki_page_get", []string{"context-set", "page-id", "view", "max-content-length", "version-token", "task-id"}, false},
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
				if !strings.Contains(description, "ec tree") || !strings.Contains(description, "--page-id") {
					t.Fatalf("Schema should explain how to obtain and pass a page ID: %s", description)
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
		{[]string{"tree", "--context-set", "set-a", "--wiki-id", "wiki-a", "--version-token", "v1"}, "context_wiki_tree", map[string]any{"contextSetId": "set-a", "wikiId": "wiki-a", "versionToken": "v1"}, map[string]any{"contextSetId": "set-a", "versionToken": "v1", "tree": map[string]any{"total": 1, "pages": []any{map[string]any{"pageId": "page-a", "title": "目录"}}}}},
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
			if tc.tool == contextWikiTreeTool {
				page := body["tree"].(map[string]any)["pages"].([]any)[0].(map[string]any)
				const command = "dws ec read --context-set=set-a --page-id=page-a --version-token=v1"
				if page["previewCommand"] != command {
					t.Fatalf("unexpected preview command: %v", page)
				}
				delete(page, "previewCommand")
			}
			want, _ := json.Marshal(tc.payload)
			actual, _ := json.Marshal(body)
			if !bytes.Equal(want, actual) {
				t.Fatalf("business fields changed: %s != %s", actual, want)
			}
		})
	}
}

func TestCrossPlatformCoverageContextWikiWindowContinuesWithoutMutatingResponse(t *testing.T) {
	for _, kind := range []string{"wiki ls", "wiki stat", "tree"} {
		t.Run(kind, func(t *testing.T) {
			items := []any{map[string]any{"id": "a"}, map[string]any{"id": "b"}, map[string]any{"id": "c"}}
			payload := map[string]any{"contextSetId": "set-a", "versionToken": "v1"}
			field := "items"
			if kind == "wiki stat" {
				field = "sources"
			}
			payload[field] = items
			if kind == "tree" {
				delete(payload, "items")
				for _, item := range items {
					page := item.(map[string]any)
					page["pageId"] = page["id"]
				}
				payload["tree"] = map[string]any{"total": 3, "pages": items}
			}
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
			if kind == "tree" {
				body = body["tree"].(map[string]any)
				field = "pages"
				page := body[field].([]any)[0].(map[string]any)
				command := "dws ec read --context-set=set-a --page-id=c"
				if page["previewCommand"] != command || items[2].(map[string]any)["previewCommand"] != nil {
					t.Fatalf("second page command or upstream payload changed: %v %v", page, items[2])
				}
			}
			if len(body[field].([]any)) != 1 || body[field].([]any)[0].(map[string]any)["id"] != "c" {
				t.Fatalf("last page %v", body)
			}
			if second["meta"].(map[string]any)["pagination"].(map[string]any)["endpoint_exhausted"] != true || len(items) != 3 {
				t.Fatalf("incomplete final page %v", second)
			}
		})
	}
}

func TestCrossPlatformCoverageContextWikiPreviewCommandIsReadOnlyAndPortable(t *testing.T) {
	items := []any{
		map[string]any{"pageId": "--literal", "title": "页面", "type": "index"},
		map[string]any{"pageId": "page&echo", "previewCommand": "untrusted"},
		map[string]any{"pageId": strings.Repeat("x", 8193)},
		map[string]any{"pageId": ""},
		"unsupported row",
	}
	out := contextWikiPreviewPages(items, "set-a", "")
	page := out[0].(map[string]any)
	command, _ := page["previewCommand"].(string)
	if command != "dws ec read --context-set=set-a --page-id=--literal" || page["title"] != "页面" || page["type"] != "index" {
		t.Fatalf("incorrect preview or page metadata: %v", page)
	}
	for _, raw := range out[1:4] {
		if _, exists := raw.(map[string]any)["previewCommand"]; exists {
			t.Fatalf("emitted an unsafe preview command: %v", raw)
		}
	}
	if out[4] != items[4] || items[0].(map[string]any)["previewCommand"] != nil {
		t.Fatal("preview projection changed the original entries")
	}
	pinned := contextWikiPreviewPages(items[:1], "set-a", "v%PATH%")
	if _, exists := pinned[0].(map[string]any)["previewCommand"]; exists {
		t.Fatal("emitted a command with a version token subject to shell expansion")
	}
	runtime := wikiRuntime(t, func(tool string, args map[string]any) (transport.ToolCallResult, error) {
		if tool != contextWikiPageTool || args["pageId"] != "--literal" {
			t.Fatalf("preview read dispatched to %s with %v", tool, args)
		}
		return contextTestResult(t, map[string]any{"contextSetId": "set-a", "page": map[string]any{"pageId": "--literal"}}), nil
	})
	if got, err := runWiki(t, runtime, strings.Fields(command)[2:]...); err != nil || got["outcome"] != "success" {
		t.Fatalf("preview command did not run through ec read: %v %v", got, err)
	}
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
	cases := [][]string{
		{"wiki", "ls"}, {"wiki", "ls", "--context-set", "a,b"}, {"wiki", "ls", "--context-set", "set-a", "--page-size", "0"}, {"tree", "--context-set", "set-a", "--page-size", "101"},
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
	for _, argv := range [][]string{{"wiki", "ls"}, {"wiki", "stat"}, {"tree"}, {"read", "--page-id", "page-a"}, {"read", "--page-id", "page-a", "--task-id", "task-a"}, {"write", "--page-id", "page-a", "--content", "new"}} {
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
	runtime := &contextRuntime{flags: &GlobalFlags{DryRun: true}}
	if got, err := runWiki(t, runtime, "wiki", "ls", "--context-set", "set-a"); err != nil || got["dry_run"] != true {
		t.Fatalf("runtime dry run %v %v", got, err)
	}
}

func TestCrossPlatformCoverageContextWikiReadErrorsAreNotSuccess(t *testing.T) {
	for _, tc := range []struct {
		argv    []string
		payload map[string]any
	}{
		{[]string{"wiki", "ls"}, map[string]any{"contextSetId": "wrong", "items": []any{}}},
		{[]string{"wiki", "ls"}, map[string]any{"contextSetId": "set-a", "items": "not-array"}},
		{[]string{"tree"}, map[string]any{"contextSetId": "set-a"}},
		{[]string{"read", "--page-id", "page-a"}, map[string]any{"contextSetId": "set-a", "page": map[string]any{"pageId": "wrong"}}},
		{[]string{"wiki", "ls"}, map[string]any{"success": false, "errorCode": "FORBIDDEN", "errorMsg": "no access"}},
	} {
		t.Run(fmt.Sprint(tc.argv, tc.payload), func(t *testing.T) {
			runtime := wikiRuntime(t, func(string, map[string]any) (transport.ToolCallResult, error) {
				return contextTestResult(t, tc.payload), nil
			})
			if got, err := runWiki(t, runtime, append(tc.argv, "--context-set", "set-a")...); err == nil {
				t.Fatalf("malformed response succeeded: %v", got)
			}
		})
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
