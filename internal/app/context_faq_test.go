// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package app

import (
	"context"
	"errors"
	"io"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/transport"
)

func TestCrossPlatformCoverageContextFaqLifecycle(t *testing.T) {
	const spaceID = "98a997be-739f-4e99-85df-bcb8cc687de3"
	const faqID = "6154f8a6-64ec-47b0-bd5d-559910030d6d"
	const token = "preview-token-fixture"
	const trace = "***4972910e04be"

	dir := t.TempDir()
	t.Chdir(dir)
	answerPath := filepath.Join(dir, "answer.md")
	csvPath := filepath.Join(dir, "faqs.csv")
	if err := os.WriteFile(answerPath, []byte("**Markdown 答案**"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(csvPath, []byte("问题,答案\n批量A,答案A\n批量B,答案B\n"), 0600); err != nil {
		t.Fatal(err)
	}

	t.Run("list pagination", func(t *testing.T) {
		got, err := runContextRefreshTest(t, []string{"faq", "ls", "--context-set", spaceID, "--page", "1", "--page-size", "2", "--keyword", "报销"}, nil, func(runtime *contextRuntime) {
			runtime.sessionFn = func(_ context.Context, mcpID string, scope []string) (contextSession, error) {
				if mcpID != contextSourceMCPID || !reflect.DeepEqual(scope, []string{spaceID}) {
					t.Fatalf("unexpected scope: %s %v", mcpID, scope)
				}
				return contextSession{invoke: func(_ context.Context, tool string, args map[string]any) (transport.ToolCallResult, error) {
					want := map[string]any{"contextSetId": spaceID, "page": 1, "pageSize": 2, "keyword": "报销"}
					if tool != contextFaqListTool || !reflect.DeepEqual(args, want) {
						t.Fatalf("unexpected call: %s %#v", tool, args)
					}
					return contextTestResult(t, map[string]any{
						"success": true, "traceId": trace,
						"result": map[string]any{
							"total": 3, "page": 1, "pageSize": 2,
							"items": []any{map[string]any{"faqId": faqID, "question": "报销流程", "status": "ACTIVE"}},
						},
					}), nil
				}}, nil
			}
		})
		if err != nil || got["outcome"] != "success" {
			t.Fatalf("unexpected list result: %v %#v", err, got)
		}
		data, _ := got["data"].(map[string]any)
		if data["traceId"] != trace {
			t.Fatalf("missing traceId: %#v", data)
		}
		meta, _ := got["meta"].(map[string]any)
		pag, _ := meta["pagination"].(map[string]any)
		if pag["endpoint_exhausted"] != false || pag["next_token"] != "2" {
			t.Fatalf("expected non-exhausted pagination with next_token=2, got %#v", meta)
		}
	})

	t.Run("get detail", func(t *testing.T) {
		got, err := runContextRefreshTest(t, []string{"faq", "get", "--context-set", spaceID, "--faq-id", faqID}, nil, func(runtime *contextRuntime) {
			runtime.sessionFn = func(_ context.Context, _ string, _ []string) (contextSession, error) {
				return contextSession{invoke: func(_ context.Context, tool string, args map[string]any) (transport.ToolCallResult, error) {
					if tool != contextFaqGetTool || args["faqId"] != faqID {
						t.Fatalf("unexpected get call: %s %#v", tool, args)
					}
					return contextTestResult(t, map[string]any{
						"success": true, "traceId": trace,
						"result": map[string]any{"faqId": faqID, "question": "Q1", "answerMarkdown": "A1", "status": "ACTIVE"},
					}), nil
				}}, nil
			}
		})
		if err != nil || got["outcome"] != "success" {
			t.Fatalf("unexpected get result: %v %#v", err, got)
		}
	})

	t.Run("create from answer file", func(t *testing.T) {
		got, err := runContextRefreshTest(t, []string{"faq", "create", "--context-set", spaceID, "--question", "Q1", "--answer-file", "answer.md"}, nil, func(runtime *contextRuntime) {
			runtime.sessionFn = func(_ context.Context, _ string, _ []string) (contextSession, error) {
				return contextSession{invoke: func(_ context.Context, tool string, args map[string]any) (transport.ToolCallResult, error) {
					if tool != contextFaqCreateTool || args["answerMarkdown"] != "**Markdown 答案**" || args["answerFile"] != nil {
						t.Fatalf("unexpected create call: %s %#v", tool, args)
					}
					return contextTestResult(t, map[string]any{
						"success": true, "traceId": trace,
						"result": map[string]any{"faqId": faqID, "contextSetId": spaceID},
					}), nil
				}}, nil
			}
		})
		if err != nil || got["outcome"] != "success" {
			t.Fatalf("unexpected create result: %v %#v", err, got)
		}
		data, _ := got["data"].(map[string]any)
		wantCmd := "dws ec faq get --context-set " + spaceID + " --faq-id " + faqID + " --format json"
		if data["readbackCommand"] != wantCmd {
			t.Fatalf("unexpected readbackCommand: %#v", data)
		}
	})

	t.Run("update inline answer", func(t *testing.T) {
		got, err := runContextRefreshTest(t, []string{"faq", "update", "--context-set", spaceID, "--faq-id", faqID, "--question", "Q2", "--answer", "A2"}, nil, func(runtime *contextRuntime) {
			runtime.sessionFn = func(_ context.Context, _ string, _ []string) (contextSession, error) {
				return contextSession{invoke: func(_ context.Context, tool string, args map[string]any) (transport.ToolCallResult, error) {
					if tool != contextFaqUpdateTool || args["faqId"] != faqID || args["question"] != "Q2" || args["answerMarkdown"] != "A2" {
						t.Fatalf("unexpected update call: %s %#v", tool, args)
					}
					return contextTestResult(t, map[string]any{
						"success": true, "traceId": trace,
						"result": map[string]any{"faqId": faqID},
					}), nil
				}}, nil
			}
		})
		if err != nil || got["outcome"] != "success" {
			t.Fatalf("unexpected update result: %v %#v", err, got)
		}
	})

	t.Run("enable all succeeded", func(t *testing.T) {
		got, err := runContextRefreshTest(t, []string{"faq", "enable", "--context-set", spaceID, "--faq-ids", faqID}, nil, func(runtime *contextRuntime) {
			runtime.sessionFn = func(_ context.Context, _ string, _ []string) (contextSession, error) {
				return contextSession{invoke: func(_ context.Context, tool string, args map[string]any) (transport.ToolCallResult, error) {
					if tool != contextFaqEnableTool || !reflect.DeepEqual(args["faqIds"], []string{faqID}) {
						t.Fatalf("unexpected enable call: %s %#v", tool, args)
					}
					return contextTestResult(t, map[string]any{
						"success": true, "traceId": trace,
						"result": map[string]any{"results": []any{map[string]any{"faqId": faqID, "success": true, "errorCode": ""}}},
					}), nil
				}}, nil
			}
		})
		if err != nil || got["outcome"] != "success" {
			t.Fatalf("unexpected enable result: %v %#v", err, got)
		}
		data, _ := got["data"].(map[string]any)
		if !strings.Contains(stringMapValue(data, "readbackCommand"), faqID) {
			t.Fatalf("missing single-item readbackCommand: %#v", data)
		}
	})

	t.Run("disable partial failure returns partial outcome and exit code 7", func(t *testing.T) {
		runtime := &contextRuntime{
			sessionFn: func(_ context.Context, _ string, _ []string) (contextSession, error) {
				return contextSession{invoke: func(_ context.Context, tool string, _ map[string]any) (transport.ToolCallResult, error) {
					if tool != contextFaqDisableTool {
						t.Fatalf("unexpected tool: %s", tool)
					}
					return contextTestResult(t, map[string]any{
						"success": true, "traceId": trace,
						"result": map[string]any{"results": []any{
							map[string]any{"faqId": faqID, "success": true, "errorCode": ""},
							map[string]any{"faqId": "faq-missing", "success": false, "errorCode": "FAQ_NOT_FOUND"},
						}},
					}), nil
				}}, nil
			},
		}
		ctx, store := output.WithResultStore(t.Context())
		got, exit := contextGuidanceRunRootWithIO(t, ctx, runtime, io.Discard, "faq", "disable", "--context-set", spaceID, "--faq-ids", faqID+",faq-missing")
		if code, ok := output.StoredExitCode(store); !ok || code != 7 || exit != 0 || got["outcome"] != "partial_failure" {
			t.Fatalf("expected partial_failure with stored exit 7, got stored=%d ok=%v exit=%d payload=%#v", code, ok, exit, got)
		}
	})

	t.Run("disable all failed", func(t *testing.T) {
		_, err := runContextRefreshTest(t, []string{"faq", "disable", "--context-set", spaceID, "--faq-ids", faqID}, nil, func(runtime *contextRuntime) {
			runtime.sessionFn = func(_ context.Context, _ string, _ []string) (contextSession, error) {
				return contextSession{invoke: func(_ context.Context, _ string, _ map[string]any) (transport.ToolCallResult, error) {
					return contextTestResult(t, map[string]any{
						"success": true, "traceId": trace,
						"result": map[string]any{"results": []any{map[string]any{"faqId": faqID, "success": false, "errorCode": "FORBIDDEN"}}},
					}), nil
				}}, nil
			}
		})
		var failure *apperrors.Error
		if !errors.As(err, &failure) || failure.Reason != "context_faq_batch_failed" {
			t.Fatalf("expected context_faq_batch_failed, got %#v", err)
		}
	})

	t.Run("import preview from file", func(t *testing.T) {
		got, err := runContextRefreshTest(t, []string{"faq", "import-preview", "--context-set", spaceID, "--file", "faqs.csv"}, nil, func(runtime *contextRuntime) {
			runtime.sessionFn = func(_ context.Context, _ string, _ []string) (contextSession, error) {
				return contextSession{invoke: func(_ context.Context, tool string, args map[string]any) (transport.ToolCallResult, error) {
					if tool != contextFaqImportPreviewTool || !strings.Contains(stringMapValue(args, "csvText"), "批量A") || args["csvFile"] != nil {
						t.Fatalf("unexpected import-preview call: %s %#v", tool, args)
					}
					return contextTestResult(t, map[string]any{
						"success": true, "traceId": trace,
						"result": map[string]any{"previewToken": token, "validCount": 2, "errorCount": 0, "rows": []any{}},
					}), nil
				}}, nil
			}
		})
		if err != nil || got["outcome"] != "success" {
			t.Fatalf("unexpected import-preview result: %v %#v", err, got)
		}
		data, _ := got["data"].(map[string]any)
		nextCmd := stringMapValue(data, "nextCommand")
		if !strings.Contains(nextCmd, "ec faq import-commit") || strings.Contains(nextCmd, token) {
			t.Fatalf("nextCommand must guide commit without leaking raw token: %q", nextCmd)
		}
	})

	t.Run("import commit and status states", func(t *testing.T) {
		for _, tc := range []struct {
			name, subcmd, status, wantOutcome, wantReason string
		}{
			{name: "commit processing", subcmd: "import-commit", status: "PROCESSING", wantOutcome: "pending"},
			{name: "status completed", subcmd: "import-status", status: "COMPLETED", wantOutcome: "success"},
			{name: "status failed", subcmd: "import-status", status: "FAILED", wantReason: "context_faq_import_failed"},
			{name: "status unknown", subcmd: "import-status", status: "UNKNOWN", wantReason: "context_faq_import_unknown"},
			{name: "status invalid", subcmd: "import-status", status: "WEIRD", wantReason: "context_output_contract_missing"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				got, err := runContextRefreshTest(t, []string{"faq", tc.subcmd, "--context-set", spaceID, "--preview-token", token}, nil, func(runtime *contextRuntime) {
					runtime.sessionFn = func(_ context.Context, _ string, _ []string) (contextSession, error) {
						return contextSession{invoke: func(_ context.Context, _ string, _ map[string]any) (transport.ToolCallResult, error) {
							return contextTestResult(t, map[string]any{
								"success": true, "traceId": trace,
								"result": map[string]any{"status": tc.status, "acceptedCount": 2, "createdCount": 2, "errorCode": "IMPORT_ERR"},
							}), nil
						}}, nil
					}
				})
				if tc.wantReason != "" {
					var failure *apperrors.Error
					if !errors.As(err, &failure) || failure.Reason != tc.wantReason {
						t.Fatalf("expected %q, got %#v", tc.wantReason, err)
					}
					return
				}
				if err != nil || got["outcome"] != tc.wantOutcome {
					t.Fatalf("expected outcome %q, got err=%v payload=%#v", tc.wantOutcome, err, got)
				}
			})
		}
	})
}

func TestCrossPlatformCoverageContextFaqValidationAndErrors(t *testing.T) {
	const spaceID = "98a997be-739f-4e99-85df-bcb8cc687de3"
	dir := t.TempDir()
	t.Chdir(dir)
	if err := os.WriteFile(filepath.Join(dir, "bad.csv"), []byte{0xff, 0xfe, 0xfd}, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "empty.csv"), []byte("   \n"), 0600); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name   string
		argv   []string
		reason string
	}{
		{name: "legacy space rejected", argv: []string{"faq", "ls", "--context-set", "cs_legacy"}, reason: "context_faq_dataset_required"},
		{name: "invalid page", argv: []string{"faq", "ls", "--context-set", spaceID, "--page", "0"}},
		{name: "invalid page-size", argv: []string{"faq", "ls", "--context-set", spaceID, "--page-size", "101"}},
		{name: "blank answer", argv: []string{"faq", "create", "--context-set", spaceID, "--question", "Q", "--answer", "   "}},
		{name: "missing answer file", argv: []string{"faq", "create", "--context-set", spaceID, "--question", "Q", "--answer-file", "missing.md"}, reason: "context_faq_file_invalid"},
		{name: "duplicate faq ids", argv: []string{"faq", "enable", "--context-set", spaceID, "--faq-ids", "a,a"}, reason: "context_faq_ids_invalid"},
		{name: "blank faq id", argv: []string{"faq", "disable", "--context-set", spaceID, "--faq-ids", "a, "}, reason: "context_faq_ids_invalid"},
		{name: "invalid utf8 csv", argv: []string{"faq", "import-preview", "--context-set", spaceID, "--file", "bad.csv"}, reason: "context_faq_invalid_utf8"},
		{name: "empty csv file", argv: []string{"faq", "import-preview", "--context-set", spaceID, "--file", "empty.csv"}, reason: "context_faq_content_empty"},
		{name: "blank inline csv", argv: []string{"faq", "import-preview", "--context-set", spaceID, "--csv", "  "}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := runContextRefreshTest(t, tc.argv, nil, func(runtime *contextRuntime) {
				runtime.sessionFn = func(_ context.Context, _ string, _ []string) (contextSession, error) {
					t.Fatal("validation failure must not open MCP session")
					return contextSession{}, nil
				}
			})
			var failure *apperrors.Error
			if !errors.As(err, &failure) || failure.Category != apperrors.CategoryValidation {
				t.Fatalf("expected validation error, got %#v", err)
			}
			if tc.reason != "" && failure.Reason != tc.reason {
				t.Fatalf("expected reason %q, got %q", tc.reason, failure.Reason)
			}
		})
	}

	t.Run("unpublished mcp tool yields contract unavailable", func(t *testing.T) {
		_, err := runContextRefreshTest(t, []string{"faq", "ls", "--context-set", spaceID}, nil, func(runtime *contextRuntime) {
			runtime.sessionFn = func(_ context.Context, _ string, _ []string) (contextSession, error) {
				return contextSession{invoke: func(_ context.Context, _ string, _ map[string]any) (transport.ToolCallResult, error) {
					return transport.ToolCallResult{}, apperrors.NewDiscovery("not found", apperrors.WithReason("published_mcp_tool_not_found"))
				}}, nil
			}
		})
		var failure *apperrors.Error
		if !errors.As(err, &failure) || failure.Reason != "context_faq_contract_unavailable" {
			t.Fatalf("expected context_faq_contract_unavailable, got %#v", err)
		}
	})

	t.Run("upstream error hints preserved", func(t *testing.T) {
		for _, code := range []string{"PREVIEW_EXPIRED", "IMPORT_RESULT_UNKNOWN", "NOT_FOUND"} {
			if hint := contextErrorHint("context_business_error", code); hint == "" || strings.Contains(hint, "当前结果尚未完整确认") {
				t.Fatalf("missing dedicated hint for %s: %q", code, hint)
			}
		}
	})
}

func TestCrossPlatformCoverageContextFaqDryRunRedactionSchemaAndReconcile(t *testing.T) {
	const spaceID = "98a997be-739f-4e99-85df-bcb8cc687de3"
	const secretToken = "pvtok_secret_faq_99887766"
	const secretCSV = "问题,答案\n保密问题XYZ,保密答案ABC\n"

	t.Run("import dry-run redacts csv content and previewToken", func(t *testing.T) {
		dir := t.TempDir()
		t.Chdir(dir)
		if err := os.WriteFile(filepath.Join(dir, "secret.csv"), []byte(secretCSV), 0600); err != nil {
			t.Fatal(err)
		}
		rt := &contextRuntime{
			flags: &GlobalFlags{DryRun: true},
			sessionFn: func(context.Context, string, []string) (contextSession, error) {
				t.Fatal("dry-run must not open MCP session")
				return contextSession{}, nil
			},
		}
		for _, argv := range [][]string{
			{"faq", "import-preview", "--context-set", spaceID, "--file", "secret.csv", "--dry-run"},
			{"faq", "import-preview", "--context-set", spaceID, "--csv", secretCSV, "--dry-run"},
			{"faq", "import-commit", "--context-set", spaceID, "--preview-token", secretToken, "--dry-run"},
			{"faq", "import-status", "--context-set", spaceID, "--preview-token", secretToken, "--dry-run"},
		} {
			text, exit := contextGuidanceRunRootText(t, t.Context(), rt, io.Discard, argv...)
			if exit != 0 {
				t.Fatalf("dry-run failed for %v: exit=%d text=%s", argv, exit, text)
			}
			for _, leaked := range []string{secretToken, "保密问题XYZ", "保密答案ABC"} {
				if strings.Contains(text, leaked) {
					t.Fatalf("dry-run %v leaked %q:\n%s", argv, leaked, text)
				}
			}
		}
	})

	t.Run("import-preview schema declares previewToken sensitive path in compact and full", func(t *testing.T) {
		for _, compact := range []bool{true, false} {
			args := []string{"--cli-path", "ec faq import-preview"}
			if compact {
				args = append(args, "--compact")
			}
			leaf := executeSchemaQueryWithRoot(t, newECTrialTestRoot(), args...)
			result := leaf["result"].(map[string]any)
			paths, _ := result["sensitive_paths"].([]any)
			if len(paths) != 1 || paths[0] != "previewToken" {
				t.Fatalf("compact=%t sensitive_paths=%#v, want [previewToken]", compact, paths)
			}
			for _, sub := range []string{"ec faq enable", "ec faq disable"} {
				tArgs := []string{"--cli-path", sub}
				if compact {
					tArgs = append(tArgs, "--compact")
				}
				tLeaf := executeSchemaQueryWithRoot(t, newECTrialTestRoot(), tArgs...)
				tProps := tLeaf["result"].(map[string]any)["data_schema"].(map[string]any)["properties"].(map[string]any)
				for _, pField := range []string{"total", "succeeded", "failed", "unknown"} {
					if tProps[pField] == nil {
						t.Fatalf("compact=%t %s schema missing partial_failure field %q", compact, sub, pField)
					}
				}
				succItems := tProps["succeeded"].(map[string]any)["items"].(map[string]any)["properties"].(map[string]any)
				if succItems["faqId"] == nil || succItems["success"] == nil {
					t.Fatalf("compact=%t %s succeeded[] nested schema missing faqId/success: %#v", compact, sub, succItems)
				}
				failItems := tProps["failed"].(map[string]any)["items"].(map[string]any)["properties"].(map[string]any)
				if failItems["id"] == nil || failItems["error"] == nil {
					t.Fatalf("compact=%t %s failed[] nested schema missing id/error: %#v", compact, sub, failItems)
				}
				unkItems := tProps["unknown"].(map[string]any)["items"].(map[string]any)["properties"].(map[string]any)
				if unkItems["id"] == nil || unkItems["reason"] == nil {
					t.Fatalf("compact=%t %s unknown[] nested schema missing id/reason: %#v", compact, sub, unkItems)
				}
			}
		}
	})

	t.Run("batch toggle reconciles missing, duplicate, and unexpected faqIds", func(t *testing.T) {
		makeRuntime := func(results []any) *contextRuntime {
			return &contextRuntime{
				sessionFn: func(_ context.Context, _ string, _ []string) (contextSession, error) {
					return contextSession{invoke: func(_ context.Context, _ string, _ map[string]any) (transport.ToolCallResult, error) {
						return contextTestResult(t, map[string]any{
							"success": true, "traceId": "tr-reconcile",
							"result": map[string]any{"results": results},
						}), nil
					}}, nil
				},
			}
		}

		// Requested A, B; server only returns A=success -> partial_failure (exit 7) with B in unknown.
		ctx, store := output.WithResultStore(t.Context())
		got, errExit := contextGuidanceRunRootWithIO(t, ctx, makeRuntime([]any{
			map[string]any{"faqId": "faq-a", "success": true},
		}), io.Discard, "faq", "enable", "--context-set", spaceID, "--faq-ids", "faq-a,faq-b")
		if code, ok := output.StoredExitCode(store); !ok || code != 7 || errExit != 0 || got["outcome"] != "partial_failure" {
			t.Fatalf("missing ID must yield partial_failure exit 7: stored=%d ok=%v errExit=%d body=%#v", code, ok, errExit, got)
		}
		data := got["data"].(map[string]any)
		succeeded := data["succeeded"].([]any)
		unknown := data["unknown"].([]any)
		if data["total"] != float64(2) || len(succeeded) != 1 ||
			succeeded[0].(map[string]any)["faqId"] != "faq-a" || succeeded[0].(map[string]any)["success"] != true ||
			len(unknown) != 1 || unknown[0].(map[string]any)["id"] != "faq-b" {
			t.Fatalf("partial faq payload drifted from schema: %#v", data)
		}

		// Requested A, B; server returns A=failed and omits B -> failure (context_faq_batch_unconfirmed), never success.
		gotUnconf, exitUnconf := contextGuidanceRunRoot(t, makeRuntime([]any{
			map[string]any{"faqId": "faq-a", "success": false, "errorCode": "NOT_FOUND"},
		}), "faq", "disable", "--context-set", spaceID, "--faq-ids", "faq-a,faq-b")
		if exitUnconf == 0 || gotUnconf["outcome"] != "failure" || gotUnconf["error"].(map[string]any)["subtype"] != "context_faq_batch_unconfirmed" {
			t.Fatalf("zero-succeeded missing ID must fail with unconfirmed: exit=%d body=%#v", exitUnconf, gotUnconf)
		}

		// Duplicate faqId in receipt -> failure.
		gotDup, exitDup := contextGuidanceRunRoot(t, makeRuntime([]any{
			map[string]any{"faqId": "faq-a", "success": true},
			map[string]any{"faqId": "faq-a", "success": true},
		}), "faq", "enable", "--context-set", spaceID, "--faq-ids", "faq-a,faq-b")
		if exitDup == 0 || gotDup["outcome"] != "failure" {
			t.Fatalf("duplicate faqId must fail: exit=%d body=%#v", exitDup, gotDup)
		}

		// Unexpected faqId in receipt -> failure.
		gotExtra, exitExtra := contextGuidanceRunRoot(t, makeRuntime([]any{
			map[string]any{"faqId": "faq-a", "success": true},
			map[string]any{"faqId": "faq-unexpected", "success": true},
		}), "faq", "enable", "--context-set", spaceID, "--faq-ids", "faq-a")
		if exitExtra == 0 || gotExtra["outcome"] != "failure" {
			t.Fatalf("unexpected faqId must fail: exit=%d body=%#v", exitExtra, gotExtra)
		}
	})

	t.Run("faq ls pagination uses requested page when omitted and rejects mismatched or invalid page fields", func(t *testing.T) {
		stubList := func(result map[string]any) func(*contextRuntime) {
			return func(runtime *contextRuntime) {
				runtime.sessionFn = func(_ context.Context, _ string, _ []string) (contextSession, error) {
					return contextSession{invoke: func(_ context.Context, tool string, _ map[string]any) (transport.ToolCallResult, error) {
						if tool != contextFaqListTool {
							t.Fatalf("unexpected tool: %s", tool)
						}
						return contextTestResult(t, map[string]any{
							"success": true, "traceId": "tr-faq-pag", "result": result,
						}), nil
					}}, nil
				}
			}
		}

		// Positive: page 2 with omitted page/pageSize uses request page=2, pageSize=2, total=5 -> next_token=3.
		got, err := runContextRefreshTest(t, []string{"faq", "ls", "--context-set", spaceID, "--page", "2", "--page-size", "2"}, nil,
			stubList(map[string]any{"total": 5, "items": []any{map[string]any{"faqId": "f1"}}}))
		if err != nil || got["outcome"] != "success" {
			t.Fatalf("faq ls omitted page failed: err=%v body=%#v", err, got)
		}
		pag := got["meta"].(map[string]any)["pagination"].(map[string]any)
		if pag["endpoint_exhausted"] != false || pag["next_token"] != "3" {
			t.Fatalf("expected next_token=3, got %#v", pag)
		}

		// Positive: terminal page 2 with total=4, pageSize=2 -> exhausted=true.
		gotEnd, errEnd := runContextRefreshTest(t, []string{"faq", "ls", "--context-set", spaceID, "--page", "2", "--page-size", "2"}, nil,
			stubList(map[string]any{"total": 4, "page": 2, "pageSize": 2, "items": []any{}}))
		if errEnd != nil || gotEnd["meta"].(map[string]any)["pagination"].(map[string]any)["endpoint_exhausted"] != true {
			t.Fatalf("faq ls terminal page failed: err=%v body=%#v", errEnd, gotEnd)
		}

		// Negative cases: mismatched page, invalid types, missing total, invalid pageSize, non-array items.
		for _, tc := range []struct {
			name   string
			result map[string]any
		}{
			{"mismatched page 1 on page 2 request", map[string]any{"total": 5, "page": 1, "pageSize": 2, "items": []any{}}},
			{"invalid page 0", map[string]any{"total": 5, "page": 0, "pageSize": 2, "items": []any{}}},
			{"invalid string page", map[string]any{"total": 5, "page": "2", "pageSize": 2, "items": []any{}}},
			{"invalid pageSize 0", map[string]any{"total": 5, "page": 2, "pageSize": 0, "items": []any{}}},
			{"missing total", map[string]any{"page": 2, "pageSize": 2, "items": []any{}}},
			{"negative total", map[string]any{"total": -1, "page": 2, "pageSize": 2, "items": []any{}}},
			{"non-int total", map[string]any{"total": "5", "page": 2, "pageSize": 2, "items": []any{}}},
			{"non-array items", map[string]any{"total": 5, "page": 2, "pageSize": 2, "items": "bad"}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				_, err := runContextRefreshTest(t, []string{"faq", "ls", "--context-set", spaceID, "--page", "2", "--page-size", "2"}, nil, stubList(tc.result))
				var typed *apperrors.Error
				if !errors.As(err, &typed) || typed.Reason != "pagination_inconsistent" || typed.ServerDiag.TraceID != "tr-faq-pag" {
					t.Fatalf("%s expected pagination_inconsistent with traceId, got %#v", tc.name, err)
				}
			})
		}

		if _, err := contextFaqPageMeta(map[string]any{"total": 10}, 0, 2); err == nil {
			t.Fatal("expected invalid reqPage=0 error")
		}
		if _, err := contextFaqPageMeta(map[string]any{"total": math.MaxInt}, math.MaxInt, 1); err != nil {
			// page == total/pageSize -> exhausted, not error; test reqPage overflow via total>page*size isn't possible with page=MaxInt, test reqPageSize=0 instead.
			t.Fatalf("unexpected error for terminal MaxInt page: %v", err)
		}
	})
}
