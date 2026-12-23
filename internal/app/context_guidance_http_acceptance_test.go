// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package app

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/publishedmcp"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/transport"
	"github.com/spf13/cobra"
)

// Local end-to-end: prepared application root -> actual flags/dispatch -> TLS
// MCP discovery/call -> business classification -> production JSON emitter.
// All identities, resource IDs, contents and tokens below are synthetic.
func contextGuidanceHTTPFixture(t *testing.T, respond func(string, map[string]any) map[string]any) (*contextRuntime, *[]string) {
	t.Helper()
	t.Setenv("DWS_TRUSTED_DOMAINS", "127.0.0.1")
	calls := []string{}
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer synthetic-token" || (r.Header.Get(contextScopeHeader) != "set-a" && r.Header.Get(contextScopeHeader) != "") {
			t.Error("lost synthetic authorization or resource scope")
			http.Error(w, "fixture scope", http.StatusUnauthorized)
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
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
			return
		}
		result := map[string]any{}
		switch req.Method {
		case "tools/list":
			tools := []any{}
			for _, name := range []string{
				"context_set_metadata_get", contextSourceGetTool, contextSourceStatusTool, "context_item_progress", "context_set_profile_update",
				"context_file_capabilities", "context_file_upload_init", "context_file_upload_complete", "context_file_operation_get",
				contextWikiStatusTool, contextWikiListTool, contextWikiEditDetailTool, contextWikiEditTool, contextWikiOperationTool, contextWikiPageTool,
				contextWikiRebuildTool, contextWikiRebuildStatusTool,
			} {
				tools = append(tools, map[string]any{"name": name, "inputSchema": map[string]any{"type": "object"}})
			}
			result["tools"] = tools
		case "tools/call":
			if req.Params.Name != "context_file_upload_complete" && req.Params.Name != "context_file_operation_get" && req.Params.Arguments["contextSetId"] != "set-a" {
				t.Error("wrong wire resource")
			}
			calls = append(calls, req.Params.Name)
			body, _ := json.Marshal(respond(req.Params.Name, req.Params.Arguments))
			result["content"] = []any{map[string]any{"type": "text", "text": string(body)}}
		default:
			t.Errorf("unexpected method %q", req.Method)
		}
		w.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result}); err != nil {
			t.Error(err)
		}
	}))
	t.Cleanup(server.Close)
	runtime := &contextRuntime{sessionFn: func(_ context.Context, id string, scope []string) (contextSession, error) {
		if id != contextSourceMCPID || (len(scope) != 0 && !reflect.DeepEqual(scope, []string{"set-a"})) {
			t.Fatalf("wrong session: %s %v", id, scope)
		}
		client := publishedmcp.New(transport.NewClient(server.Client()), "synthetic-token", map[string]string{contextScopeHeader: "set-a"})
		return contextSession{invoke: func(ctx context.Context, tool string, args map[string]any) (transport.ToolCallResult, error) {
			got, err := client.InvokeValidated(ctx, server.URL, tool, args)
			return got.Result, err
		}}, nil
	}}
	return runtime, &calls
}

func TestCrossPlatformCoverageContextGuidanceHTTPFileUploadLifecycle(t *testing.T) {
	for _, transferStatus := range []int{http.StatusOK, http.StatusInternalServerError} {
		t.Run(fmt.Sprint(transferStatus), func(t *testing.T) {
			file := filepath.Join(t.TempDir(), "fixture.txt")
			if err := os.WriteFile(file, []byte("synthetic bytes"), 0600); err != nil {
				t.Fatal(err)
			}
			bytesReceived := 0
			upload := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				body, err := io.ReadAll(r.Body)
				if err != nil || string(body) != "synthetic bytes" || r.Method != http.MethodPut || r.Header.Get("Authorization") != "" {
					t.Errorf("wrong byte transfer: %v %s", err, body)
				}
				bytesReceived++
				w.WriteHeader(transferStatus)
			}))
			defer upload.Close()
			runtime, calls := contextGuidanceHTTPFixture(t, func(tool string, args map[string]any) map[string]any {
				switch tool {
				case "context_file_capabilities":
					return contextTestCapabilities()
				case "context_file_upload_init":
					if args["byteSize"] != float64(15) || args["declaredContentType"] != "text/plain" {
						t.Fatalf("upload arguments drift: %v", args)
					}
					meta := contextUploadMeta()
					meta["uploadId"] = "upload-a"
					meta["operationId"] = "op-init"
					meta["uploadUrl"] = "https://sh-dualstack.trans.dingtalk.com/fixture?signature=synthetic-secret"
					return meta
				case "context_file_upload_complete":
					if transferStatus != 200 || bytesReceived != 1 || args["uploadId"] != "upload-a" {
						t.Fatalf("completed unconfirmed transfer: %v", args)
					}
					return map[string]any{"operationId": "op-complete", "phase": "PENDING"}
				case "context_file_operation_get":
					return map[string]any{"operationId": args["operationId"], "phase": "SUCCEEDED"}
				default:
					t.Fatalf("unexpected upload tool: %s", tool)
					return nil
				}
			})
			runtime.transfer = func(ctx context.Context, input contextUploadInput, meta map[string]any) error {
				return contextTransferUpload(ctx, input, meta, func(req *http.Request) (*http.Response, error) {
					if req.URL.Hostname() != "sh-dualstack.trans.dingtalk.com" || req.URL.RawQuery != "signature=synthetic-secret" {
						t.Fatal("transfer changed the signed destination")
					}
					// Route the validated request to the local TLS fixture.
					local := req.Clone(req.Context())
					local.URL.Host = strings.TrimPrefix(upload.URL, "https://")
					return upload.Client().Do(local)
				})
			}
			got, exit := contextGuidanceRunRoot(t, runtime, "put", "--context-set", "set-a", "--file", file)
			next := "dws ec task status --operation-id op-complete --format json"
			if transferStatus == 200 {
				if exit != 0 || got["outcome"] != "pending" || len(*calls) != 3 {
					t.Fatalf("upload not pending: %v %v", got, *calls)
				}
			} else {
				info := got["error"].(map[string]any)
				if exit != 1 || info["subtype"] != "context_file_transfer_unconfirmed" || len(*calls) != 2 || strings.Contains(fmt.Sprint(got), "synthetic-secret") {
					t.Fatalf("unsafe failed transfer: %v %v", got, *calls)
				}
				next = info["actions"].([]any)[0].(string)
			}
			observed, exit := contextGuidanceRunRoot(t, runtime, strings.Fields(next)[2:]...)
			if exit != 0 || observed["data"].(map[string]any)["learningReady"] != false || bytesReceived != 1 {
				t.Fatalf("task success claimed learning or retransferred: %v", observed)
			}
		})
	}
}

func TestCrossPlatformCoverageContextGuidanceHTTPRejectsWrongFileTask(t *testing.T) {
	for _, phase := range []string{"PENDING", "SUCCEEDED", "FAILED"} {
		t.Run(phase, func(t *testing.T) {
			runtime, calls := contextGuidanceHTTPFixture(t, func(tool string, args map[string]any) map[string]any {
				if tool != "context_file_operation_get" || args["operationId"] != "op-requested" {
					t.Errorf("unexpected status lookup: %s %v", tool, args)
				}
				return map[string]any{"operationId": "op-other", "phase": phase}
			})
			got, exit := contextGuidanceRunRoot(t, runtime, "task", "status", "--operation-id", "op-requested")
			info, _ := got["error"].(map[string]any)
			if exit != 1 || info["subtype"] != "context_file_response_invalid" || strings.Contains(fmt.Sprint(got), "op-other") || len(*calls) != 1 {
				t.Fatalf("mismatched task escaped the receipt boundary: %v, calls=%v", got, *calls)
			}
		})
	}
}

func TestCrossPlatformCoverageContextGuidanceHTTPWikiStatusAndPublicationDiffer(t *testing.T) {
	runtime, calls := contextGuidanceHTTPFixture(t, func(tool string, _ map[string]any) map[string]any {
		if tool == contextWikiStatusTool {
			return map[string]any{"success": false, "errorCode": "NOT_FOUND_OR_FORBIDDEN", "errorMsg": "status unavailable"}
		}
		if tool != contextWikiListTool {
			t.Fatalf("unexpected wiki tool: %s", tool)
		}
		return map[string]any{"contextSetId": "set-a", "items": []any{map[string]any{"wikiId": "wiki-a", "status": "PUBLISHED"}}}
	})
	first, exit := contextGuidanceRunRoot(t, runtime, "wiki", "stat", "--context-set", "set-a", "--view", "status")
	if exit != 1 {
		t.Fatalf("status unexpectedly ready: %v", first)
	}
	next := first["error"].(map[string]any)["actions"].([]any)[0].(string)
	second, exit := contextGuidanceRunRoot(t, runtime, strings.Fields(next)[2:]...)
	if exit != 0 || second["outcome"] != "success" || len(*calls) != 2 {
		t.Fatalf("publication fallback: %v %v", second, *calls)
	}
}

func TestCrossPlatformCoverageContextWikiWriteTaskAndReadHTTP(t *testing.T) {
	const body = "# Synthetic article\n\nVerified through EC.\n"
	var pendingBody, publishedBody string
	runtime, calls := contextGuidanceHTTPFixture(t, func(tool string, args map[string]any) map[string]any {
		if args["pageId"] != "page-a" {
			t.Errorf("unexpected page on %s: %v", tool, args)
		}
		switch tool {
		case contextWikiEditDetailTool:
			return wikiDetail()
		case contextWikiEditTool:
			if args["bodyMd"] != body || args["idempotencyKey"] != "synthetic-edit" {
				t.Errorf("wrong edit payload: %v", args)
			}
			pendingBody, _ = args["bodyMd"].(string)
			return map[string]any{"contextSetId": "set-a", "pageId": "page-a", "taskId": "task-a", "status": "ACCEPTED"}
		case contextWikiOperationTool:
			want := map[string]any{"contextSetId": "set-a", "pageId": "page-a", "taskId": "task-a"}
			if !reflect.DeepEqual(args, want) {
				t.Errorf("task query changed the wire contract: %v", args)
			}
			publishedBody = pendingBody
			return map[string]any{"contextSetId": "set-a", "pageId": "page-a", "taskId": "task-a", "status": "SUCCEEDED", "outcome": "APPLIED"}
		case contextWikiPageTool:
			return map[string]any{"contextSetId": "set-a", "page": map[string]any{"pageId": "page-a", "content": publishedBody}}
		default:
			t.Errorf("unexpected tool: %s", tool)
			return nil
		}
	})
	edited, exit := contextGuidanceRunRoot(t, runtime, "write", "--context-set", "set-a", "--page-id", "page-a", "--content", body, "--idempotency-key", "synthetic-edit", "--yes")
	if exit != 0 || edited["outcome"] != "pending" {
		t.Fatalf("expected an accepted edit: %v", edited)
	}
	raw := edited["meta"].(map[string]any)["operation"].(map[string]any)["next_command"].(string)
	const next = "dws ec wiki task status --context-set 'set-a' --page-id 'page-a' --task-id 'task-a'"
	if raw != next {
		t.Fatalf("unexpected task command: %q", raw)
	}
	// The fixture IDs use only shell-safe characters and quotes in this command.
	task, exit := contextGuidanceRunRoot(t, runtime, strings.Fields(strings.ReplaceAll(raw, "'", ""))[2:]...)
	if exit != 0 || task["outcome"] != "success" || wikiBusiness(task)["outcome"] != "APPLIED" {
		t.Fatalf("task did not reach its applied outcome: %v", task)
	}
	page, exit := contextGuidanceRunRoot(t, runtime, "read", "--context-set", "set-a", "--page-id", "page-a")
	if exit != 0 || wikiBusiness(page)["page"].(map[string]any)["content"] != body {
		t.Fatalf("read did not return the edited content: %v", page)
	}
	wantCalls := []string{contextWikiEditDetailTool, contextWikiEditTool, contextWikiOperationTool, contextWikiPageTool}
	if !reflect.DeepEqual(*calls, wantCalls) {
		t.Fatalf("unexpected calls: %v", *calls)
	}
}

func contextGuidanceRunRoot(t *testing.T, runtime *contextRuntime, argv ...string) (map[string]any, int) {
	t.Helper()
	return contextGuidanceRunRootWithIO(t, t.Context(), runtime, io.Discard, argv...)
}

func contextGuidanceRunRootWithIO(t *testing.T, ctx context.Context, runtime *contextRuntime, stderr io.Writer, argv ...string) (map[string]any, int) {
	t.Helper()
	text, exit := contextGuidanceRunRootText(t, ctx, runtime, stderr, append(argv, "--format", "json")...)
	var envelope map[string]any
	if err := json.Unmarshal([]byte(text), &envelope); err != nil {
		t.Fatalf("JSON: %v: %s", err, text)
	}
	return envelope, exit
}

func contextGuidanceRunRootText(t *testing.T, ctx context.Context, runtime *contextRuntime, stderr io.Writer, argv ...string) (string, int) {
	t.Helper()
	root := newRootWithGrayAccess(ctx, nil, false, true, false, enrolledECGrayAccess, func(root *cobra.Command) {
		old, _, err := root.Find([]string{"ec"})
		if err != nil {
			t.Fatal(err)
		}
		root.RemoveCommand(old)
		root.AddCommand(newContextCommandWithRuntime(runtime))
	})
	root.SetArgs(append([]string{"ec"}, argv...))
	root.SetIn(strings.NewReader("yes\n"))
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetErr(stderr)
	leaf, err := root.ExecuteC()
	exit := 0
	if err != nil {
		exit = apperrors.ExitCode(err)
		if _, emitErr := output.EmitResult(leaf, output.FailureWithExitCode(errorInfoFromExecutionError(err), exit)); emitErr != nil {
			t.Fatal(emitErr)
		}
	}
	return out.String(), exit
}

func TestCrossPlatformCoverageContextGuidanceHTTPImportVisibilityRecovery(t *testing.T) {
	reads := 0
	runtime, calls := contextGuidanceHTTPFixture(t, func(tool string, args map[string]any) map[string]any {
		if tool != "context_set_metadata_get" {
			t.Fatalf("unexpected recovery tool %s", tool)
		}
		if args["tenantId"] != nil {
			t.Fatal("metadata recovery must remain scoped by space ID")
		}
		reads++
		if reads == 1 {
			return map[string]any{"success": false, "errorCode": "NOT_FOUND_OR_FORBIDDEN", "errorMsg": "unavailable"}
		}
		return map[string]any{"contextSetId": "set-a", "generation": 1}
	})
	first, exit := contextGuidanceRunRoot(t, runtime, "stat", "--context-set", "set-a")
	info := first["error"].(map[string]any)
	if exit != 1 || info["subtype"] != "context_business_error" || info["upstream_code"] != "NOT_FOUND_OR_FORBIDDEN" || !strings.Contains(fmt.Sprint(info["hint"]), "5 次") || info["retryable"] != true || info["retry_after_seconds"] != float64(3) {
		t.Fatalf("wrong failure envelope: %v", first)
	}
	action := info["actions"].([]any)[0].(string)
	// Execute the emitted read action, not a separately maintained template.
	second, exit := contextGuidanceRunRoot(t, runtime, strings.Fields(action)[2:]...)
	if exit != 0 || second["outcome"] != "success" || len(*calls) != 2 {
		t.Fatalf("recovery: %v %v", second, *calls)
	}
}

func TestCrossPlatformCoverageContextGuidanceHTTPBrokenPaginationFallback(t *testing.T) {
	for _, test := range []struct {
		name string
		tool string
		args []string
	}{
		{"status", contextSourceStatusTool, []string{"status"}},
		{"wait-with-null", contextSourceStatusTool, []string{"status", "--wait"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			runtime, calls := contextGuidanceHTTPFixture(t, func(tool string, _ map[string]any) map[string]any {
				switch tool {
				case test.tool:
					page := map[string]any{"sources": []any{}, "generation": 1, "status": "READY"}
					if test.name == "wait-with-null" {
						page["hasMore"] = nil
					}
					return page
				case "context_item_progress":
					return map[string]any{"contextSetId": "set-a", "processingStatus": "RUNNING", "expectedItemCount": nil}
				default:
					t.Fatalf("unexpected fallback tool %s", tool)
					return nil
				}
			})
			args := append([]string{"source"}, test.args...)
			args = append(args, "--context-set", "set-a")
			first, exit := contextGuidanceRunRoot(t, runtime, args...)
			data, _ := first["data"].(map[string]any)
			pages, _ := data["pages"].([]any)
			if exit != 0 || first["outcome"] != "success" || data["complete"] != false ||
				!strings.Contains(fmt.Sprint(data["warning"]), "无法确认") || len(pages) != 1 || data["status"] == "READY" {
				t.Fatalf("lost incomplete coverage: %v", first)
			}
			action := data["nextCommand"].(string)
			second, exit := contextGuidanceRunRoot(t, runtime, strings.Fields(action)[2:]...)
			if exit != 0 || second["data"].(map[string]any)["processingStatus"] != "RUNNING" || len(*calls) != 2 {
				t.Fatalf("fallback: %v %v", second, *calls)
			}
		})
	}
}

func TestCrossPlatformCoverageContextSourceContinuesWithCursorWithoutHasMore(t *testing.T) {
	runtime, calls := contextGuidanceHTTPFixture(t, func(tool string, args map[string]any) map[string]any {
		if tool != contextSourceStatusTool {
			t.Fatalf("unexpected tool %s", tool)
		}
		switch args["cursor"] {
		case nil:
			return map[string]any{
				"sources":    []any{map[string]any{"sourceScopeId": "source-a"}},
				"nextCursor": "next/1==",
			}
		case "next/1==":
			return map[string]any{"sources": []any{}, "hasMore": nil, "nextCursor": "next/2=="}
		case "next/2==":
			return map[string]any{"sources": []any{}}
		default:
			t.Fatalf("unexpected cursor: %v", args["cursor"])
			return nil
		}
	})
	got, exit := contextGuidanceRunRoot(t, runtime, "source", "status", "--context-set", "set-a")
	data, _ := got["data"].(map[string]any)
	pages, _ := data["pages"].([]any)
	if exit != 0 || got["outcome"] != "success" || data["complete"] != true ||
		data["warning"] != nil || len(pages) != 3 || len(*calls) != 3 {
		t.Fatalf("expected three pages ending at the empty page: %v", got)
	}
}

func TestCrossPlatformCoverageContextGuidanceHTTPWriteDoesNotReplay(t *testing.T) {
	runtime, calls := contextGuidanceHTTPFixture(t, func(tool string, args map[string]any) map[string]any {
		if tool != "context_set_profile_update" || args["description"] != "" {
			t.Fatalf("explicit clear drift: %s %v", tool, args)
		}
		return map[string]any{"success": false, "errorCode": "INVALID_ARGUMENT", "errorMsg": "clear rejected"}
	})
	got, exit := contextGuidanceRunRoot(t, runtime, "space", "edit", "--context-set", "set-a", "--description", "")
	info := got["error"].(map[string]any)
	if exit != 1 || !strings.Contains(fmt.Sprint(info["hint"]), "契约差异") || !strings.Contains(fmt.Sprint(info["hint"]), "先核对原结果") || len(*calls) != 1 {
		t.Fatalf("unsafe write recovery: %v %v", got, *calls)
	}
}
