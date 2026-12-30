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
	"reflect"
	"strings"
	"testing"

	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/transport"
)

func TestCrossPlatformCoverageContextChunksPaginationAndReadback(t *testing.T) {
	const (
		spaceID = "29aa2907-03de-4e40-a24b-f0d82b6b78b5"
		docID   = "ac74ee2a-4b6f-4f99-a2e2-404da934d2b1"
		docVer  = "v1:1796441374306_733c53f0:4f65a93ebc0c0fbd"
	)

	makePage := func(page int) map[string]any {
		chunks := make([]any, 0, 10)
		for i := 0; i < 10; i++ {
			idx := (page-1)*10 + i
			chunks = append(chunks, map[string]any{
				"chunkId":          fmt.Sprintf("%d", idx),
				"order":            idx + 1,
				"indexStatus":      "indexed",
				"summary":          fmt.Sprintf("制度条款第 %d 块摘要", idx+1),
				"charLength":       120,
				"contentTruncated": false,
				"location": map[string]any{
					"unit":             "utf8_byte",
					"locatorAvailable": true,
					"startByte":        idx * 100,
					"endByte":          idx*100 + 80,
					"totalBytes":       3000,
					"readRef":          fmt.Sprintf("rc1.chunk_%d_signed", idx),
				},
				"recallStats": map[string]any{
					"available":   false,
					"status":      "unavailable",
					"reason":      "STATS_UNAVAILABLE",
					"recallCount": nil,
					"version":     docVer,
				},
			})
		}
		return map[string]any{
			"status":              "complete",
			"contextSetId":        spaceID,
			"documentId":          docID,
			"documentTitle":       "qa-30-chunks.md",
			"fileType":            "md",
			"documentVersion":     docVer,
			"documentIndexStatus": "indexed",
			"documentReadRef":     "raw://" + spaceID + "/" + docID,
			"pagination": map[string]any{
				"page":       page,
				"pageSize":   10,
				"total":      30,
				"totalPages": 3,
				"hasMore":    page < 3,
			},
			"recallStatsMeta": map[string]any{
				"requested":  true,
				"available":  false,
				"status":     "unavailable",
				"reason":     "STATS_UNAVAILABLE",
				"scope":      "document_version",
				"windowDays": 7,
				"version":    docVer,
			},
			"chunks": chunks,
			"errors": []any{},
		}
	}

	seen := map[string]bool{}
	var targetReadRef string
	for page := 1; page <= 3; page++ {
		argv := []string{"chunks", "--context-set", spaceID, "--document-id", docID, "--page", fmt.Sprintf("%d", page), "--page-size", "10", "--include-recall-stats", "--stats-window-days", "7"}
		wantArgs := map[string]any{
			"contextSetId":       spaceID,
			"documentId":         docID,
			"page":               page,
			"pageSize":           10,
			"includeRecallStats": true,
			"statsWindowDays":    7,
		}
		if page > 1 {
			argv = append(argv, "--version", docVer)
			wantArgs["version"] = docVer
		}
		got, err := runContextRefreshTest(t, argv, nil, func(runtime *contextRuntime) {
			runtime.sessionFn = func(_ context.Context, mcpID string, _ []string) (contextSession, error) {
				if mcpID != contextSourceMCPID {
					t.Fatalf("unexpected mcpID: %s", mcpID)
				}
				return contextSession{invoke: func(_ context.Context, tool string, args map[string]any) (transport.ToolCallResult, error) {
					if tool != contextListChunksTool || !reflect.DeepEqual(args, wantArgs) {
						t.Fatalf("page %d unexpected call: got (%s, %#v), want (%s, %#v)", page, tool, args, contextListChunksTool, wantArgs)
					}
					return contextTestResult(t, map[string]any{"success": true, "result": makePage(page)}), nil
				}}, nil
			}
		})
		if err != nil || got["outcome"] != "success" {
			t.Fatalf("page %d failed: %v %#v", page, err, got)
		}
		data := got["data"].(map[string]any)
		chunks := data["chunks"].([]any)
		if len(chunks) != 10 {
			t.Fatalf("page %d expected 10 chunks, got %d", page, len(chunks))
		}
		for _, item := range chunks {
			chunk := item.(map[string]any)
			id := chunk["chunkId"].(string)
			if seen[id] {
				t.Fatalf("duplicate chunkId across pages: %s", id)
			}
			seen[id] = true
			if id == "14" {
				targetReadRef = chunk["location"].(map[string]any)["readRef"].(string)
			}
		}
		meta := got["meta"].(map[string]any)
		pagMeta := meta["pagination"].(map[string]any)
		if pagMeta["endpoint_exhausted"] != (page == 3) {
			t.Fatalf("page %d unexpected endpoint_exhausted: %#v", page, pagMeta)
		}
		diag := data["diagnosticSummary"].(map[string]any)
		if diag["recallStatsState"] != "unavailable" || diag["indexState"] != "indexed" {
			t.Fatalf("unexpected diagnosticSummary: %#v", diag)
		}
		if !strings.Contains(diag["accuracyDisclaimer"].(string), "不能据此推断答案准确率") {
			t.Fatalf("missing accuracy disclaimer: %#v", diag)
		}
	}
	if len(seen) != 30 {
		t.Fatalf("expected 30 unique chunks across 3 pages, got %d", len(seen))
	}
	if targetReadRef != "rc1.chunk_14_signed" {
		t.Fatalf("expected target chunk readRef, got %q", targetReadRef)
	}
}

func TestCrossPlatformCoverageContextChunksDiagnosticStatesAndTable(t *testing.T) {
	const (
		spaceID = "29aa2907-03de-4e40-a24b-f0d82b6b78b5"
		docID   = "doc-recall-states"
		docVer  = "v2:20261221:abc123"
	)

	t.Run("distinguishes zero, recalled, unknown stats and unindexed", func(t *testing.T) {
		payload := map[string]any{
			"status":              "complete",
			"contextSetId":        spaceID,
			"documentId":          docID,
			"documentTitle":       "policy-v2.md",
			"documentVersion":     docVer,
			"documentIndexStatus": "indexed",
			"documentReadRef":     "raw://" + spaceID + "/" + docID,
			"pagination": map[string]any{
				"page": 1, "pageSize": 10, "total": 4, "totalPages": 1, "hasMore": false,
			},
			"recallStatsMeta": map[string]any{
				"requested": true, "available": true, "status": "partial", "scope": "document_version", "windowDays": 30, "version": docVer,
			},
			"chunks": []any{
				map[string]any{
					"chunkId": "0", "order": 1, "indexStatus": "indexed", "summary": "有召回条款",
					"location":    map[string]any{"locatorAvailable": true, "startByte": 10, "endByte": 80, "totalBytes": 500, "readRef": "rc1.ok0"},
					"recallStats": map[string]any{"available": true, "recallCount": 5},
				},
				map[string]any{
					"chunkId": "1", "order": 2, "indexStatus": "indexed", "summary": "确认零召回条款",
					"location":    map[string]any{"locatorAvailable": true, "readRef": "rc1.ok1 with space"},
					"recallStats": map[string]any{"available": true, "recallCount": 0},
				},
				map[string]any{
					"chunkId": "2", "order": 3, "indexStatus": "indexed", "summary": "统计缺失条款",
					"location":    map[string]any{"locatorAvailable": false, "reason": "CAPABILITY_DISABLED"},
					"recallStats": map[string]any{"available": false, "reason": "STATS_UNAVAILABLE", "recallCount": nil},
				},
				map[string]any{
					"chunkId": "3", "order": 4, "indexStatus": "unindexed", "summary": "未索引块",
					"location":    map[string]any{"locatorAvailable": false},
					"recallStats": map[string]any{"available": true, "recallCount": -1},
				},
			},
		}

		runtime := &contextRuntime{
			sessionFn: func(_ context.Context, _ string, _ []string) (contextSession, error) {
				return contextSession{invoke: func(_ context.Context, _ string, _ map[string]any) (transport.ToolCallResult, error) {
					return contextTestResult(t, map[string]any{"success": true, "result": payload}), nil
				}}, nil
			},
		}
		rendered, exit := contextGuidanceRunRootText(t, t.Context(), runtime, io.Discard,
			"chunks", "--context-set", spaceID, "--document-id", docID, "--include-recall-stats", "--format", "table")
		if exit != 0 {
			t.Fatalf("table execute failed: exit=%d output=%s", exit, rendered)
		}
		for _, want := range []string{
			"policy-v2.md",
			docVer,
			"30天",
			"不能据此推断答案准确率",
			"召回=5次",
			"召回=0次（确认未召回）",
			"召回=未知（STATS_UNAVAILABLE）",
			"召回=未知（数值缺失）",
			"精确字节 [10,80)/500",
			"精确偏移可用",
			"仅文档级（CAPABILITY_DISABLED）",
			"dws ec read --read-ref=rc1.ok0",
			"请将 JSON 中的 readRef 原样传给 dws ec read --read-ref",
		} {
			if !strings.Contains(rendered, want) {
				t.Fatalf("table output missing %q:\n%s", want, rendered)
			}
		}
	})

	t.Run("unindexed empty document and stats not requested", func(t *testing.T) {
		got, err := runContextRefreshTest(t, []string{"chunks", "--context-set", spaceID, "--document-id", docID}, nil, func(runtime *contextRuntime) {
			runtime.sessionFn = func(_ context.Context, _ string, _ []string) (contextSession, error) {
				return contextSession{invoke: func(_ context.Context, _ string, _ map[string]any) (transport.ToolCallResult, error) {
					return contextTestResult(t, map[string]any{
						"success": true,
						"result": map[string]any{
							"status":              "complete",
							"contextSetId":        spaceID,
							"documentId":          docID,
							"documentIndexStatus": "unindexed",
							"documentReadRef":     "raw://" + spaceID + "/" + docID,
							"pagination":          map[string]any{"page": 1, "pageSize": 20, "total": 0, "totalPages": 0, "hasMore": false},
							"chunks":              []any{},
						},
					}), nil
				}}, nil
			}
		})
		if err != nil || got["outcome"] != "success" {
			t.Fatalf("unexpected unindexed result: %v %#v", err, got)
		}
		diag := got["data"].(map[string]any)["diagnosticSummary"].(map[string]any)
		if diag["indexState"] != "unindexed" || diag["recallStatsState"] != "not_requested" {
			t.Fatalf("unexpected diagnosticSummary: %#v", diag)
		}
		steps := fmt.Sprintf("%v", diag["nextSteps"])
		if !strings.Contains(steps, "ec item ls") || !strings.Contains(steps, "--include-recall-stats") || !strings.Contains(steps, "dws ec read --read-ref") {
			t.Fatalf("missing expected guidance steps: %s", steps)
		}
	})

	t.Run("partial response returns partial outcome exit code 7 and renders inner table", func(t *testing.T) {
		payload := map[string]any{
			"status":              "partial",
			"contextSetId":        spaceID,
			"documentId":          docID,
			"documentVersion":     docVer,
			"documentIndexStatus": "indexed",
			"pagination":          map[string]any{"page": 1, "pageSize": 10, "total": 1, "totalPages": 1, "hasMore": false},
			"recallStatsMeta":     map[string]any{"requested": true, "available": false, "status": "unavailable", "reason": "STATS_UNAVAILABLE"},
			"chunks":              []any{map[string]any{"chunkId": "0", "indexStatus": "indexed", "summary": "部分结果块"}},
			"errors":              []any{map[string]any{"code": "STATS_UNAVAILABLE", "message": "stats temporarily unavailable"}},
		}
		runtime := &contextRuntime{
			sessionFn: func(_ context.Context, _ string, _ []string) (contextSession, error) {
				return contextSession{invoke: func(_ context.Context, _ string, _ map[string]any) (transport.ToolCallResult, error) {
					return contextTestResult(t, map[string]any{"success": true, "result": payload}), nil
				}}, nil
			},
		}
		ctx, store := output.WithResultStore(t.Context())
		got, exit := contextGuidanceRunRootWithIO(t, ctx, runtime, io.Discard, "chunks", "--context-set", spaceID, "--document-id", docID, "--include-recall-stats")
		if code, ok := output.StoredExitCode(store); !ok || code != 7 || exit != 0 || got["outcome"] != "partial_failure" {
			t.Fatalf("expected partial_failure with stored exit 7, got stored=%d ok=%v exit=%d payload=%#v", code, ok, exit, got)
		}
		partialData := got["data"].(map[string]any)
		succList := partialData["succeeded"].([]any)
		unkList := partialData["unknown"].([]any)
		resObj := succList[0].(map[string]any)["result"].(map[string]any)
		if partialData["total"] != float64(2) || succList[0].(map[string]any)["id"] != "result" ||
			len(resObj["chunks"].([]any)) != 1 || resObj["diagnosticSummary"] == nil ||
			unkList[0].(map[string]any)["id"] != "coverage" {
			t.Fatalf("partial chunks runtime payload drifted from schema: %#v", partialData)
		}
		var out bytes.Buffer
		if err := renderContextChunksTable(&out, got["data"]); err != nil {
			t.Fatalf("renderContextChunksTable partial failed: %v", err)
		}
		if !strings.Contains(out.String(), "部分结果块") || !strings.Contains(out.String(), "未知/不可用") {
			t.Fatalf("unexpected partial table output:\n%s", out.String())
		}
	})
}

func TestCrossPlatformCoverageContextChunksErrorsAndValidation(t *testing.T) {
	const (
		spaceID = "29aa2907-03de-4e40-a24b-f0d82b6b78b5"
		docID   = "ac74ee2a-4b6f-4f99-a2e2-404da934d2b1"
	)

	t.Run("validation rejects malformed arguments", func(t *testing.T) {
		badCases := [][]string{
			{"chunks", "--context-set", "bad\x00id", "--document-id", docID},
			{"chunks", "--context-set", spaceID, "--document-id", "doc:1"},
			{"chunks", "--context-set", spaceID, "--document-id", ".."},
			{"chunks", "--context-set", spaceID, "--document-id", "."},
			{"chunks", "--context-set", spaceID, "--document-id", strings.Repeat("a", 129)},
			{"chunks", "--context-set", spaceID, "--document-id", docID, "--version", "v1\x00bad"},
			{"chunks", "--context-set", spaceID, "--document-id", docID, "--version", ""},
			{"chunks", "--context-set", spaceID, "--document-id", docID, "--page", "0"},
			{"chunks", "--context-set", spaceID, "--document-id", docID, "--page-size", "0"},
			{"chunks", "--context-set", spaceID, "--document-id", docID, "--page-size", "51"},
			{"chunks", "--context-set", spaceID, "--document-id", docID, "--stats-window-days", "0"},
			{"chunks", "--context-set", spaceID, "--document-id", docID, "--stats-window-days", "366"},
		}
		for _, argv := range badCases {
			_, err := runContextRefreshTest(t, argv, nil, func(runtime *contextRuntime) {
				runtime.sessionFn = func(_ context.Context, _ string, _ []string) (contextSession, error) {
					t.Fatalf("validation should stop before session for %v", argv)
					return contextSession{}, nil
				}
			})
			if err == nil {
				t.Fatalf("expected validation error for %v", argv)
			}
		}
	})

	t.Run("upstream error codes and existence hiding", func(t *testing.T) {
		codes := []struct {
			code       string
			wantSubstr string
		}{
			{"VERSION_MISMATCH", "文档版本已变更"},
			{"CAPABILITY_UNSUPPORTED", "分块引擎暂不支持"},
			{"CAPABILITY_DISABLED", "未开启分块查询能力"},
			{"CHUNKING_DISABLED", "未开启原文切块能力"},
			{"NOT_FOUND_OR_FORBIDDEN", "不存在或当前身份无权访问"},
			{"INVALID_ARGUMENT", "查询参数无效"},
			{"UPSTREAM_UNAVAILABLE", "未返回可用结果"},
		}
		for _, tc := range codes {
			t.Run(tc.code, func(t *testing.T) {
				_, err := runContextRefreshTest(t, []string{"chunks", "--context-set", spaceID, "--document-id", docID}, nil, func(runtime *contextRuntime) {
					runtime.sessionFn = func(_ context.Context, _ string, _ []string) (contextSession, error) {
						return contextSession{invoke: func(_ context.Context, _ string, _ map[string]any) (transport.ToolCallResult, error) {
							return contextTestResult(t, map[string]any{
								"success": true,
								"result": map[string]any{
									"status": "error",
									"errors": []any{map[string]any{"code": tc.code, "field": "documentId", "message": "raw upstream"}},
								},
							}), nil
						}}, nil
					}
				})
				var typed *apperrors.Error
				if !errors.As(err, &typed) || typed.ServerDiag.ServerErrorCode != tc.code || !strings.Contains(typed.Message, tc.wantSubstr) {
					t.Fatalf("unexpected error for %s: %+v", tc.code, err)
				}
				if tc.code == "NOT_FOUND_OR_FORBIDDEN" {
					if _, leaked := typed.Details["errors"]; leaked {
						t.Fatalf("NOT_FOUND_OR_FORBIDDEN must not leak detailed errors: %#v", typed.Details)
					}
					if _, leaked := typed.Details["field"]; leaked {
						t.Fatalf("NOT_FOUND_OR_FORBIDDEN must not leak field: %#v", typed.Details)
					}
				}
			})
		}
	})

	t.Run("unpublished MCP tool returns discovery guidance without starting execution", func(t *testing.T) {
		_, err := runContextRefreshTest(t, []string{"chunks", "--context-set", spaceID, "--document-id", docID}, nil, func(runtime *contextRuntime) {
			runtime.sessionFn = func(_ context.Context, _ string, _ []string) (contextSession, error) {
				return contextSession{invoke: func(_ context.Context, _ string, _ map[string]any) (transport.ToolCallResult, error) {
					return transport.ToolCallResult{}, apperrors.NewDiscovery("tool not found", apperrors.WithReason("published_mcp_tool_not_found"))
				}}, nil
			}
		})
		var typed *apperrors.Error
		if !errors.As(err, &typed) || typed.Reason != "context_chunks_contract_unavailable" || typed.ExecutionStarted == nil || *typed.ExecutionStarted {
			t.Fatalf("unexpected unpublished tool error: %+v", err)
		}
	})

	t.Run("missing chunks or pagination returns contract missing error", func(t *testing.T) {
		_, err := runContextRefreshTest(t, []string{"chunks", "--context-set", spaceID, "--document-id", docID}, nil, func(runtime *contextRuntime) {
			runtime.sessionFn = func(_ context.Context, _ string, _ []string) (contextSession, error) {
				return contextSession{invoke: func(_ context.Context, _ string, _ map[string]any) (transport.ToolCallResult, error) {
					return contextTestResult(t, map[string]any{"success": true, "result": map[string]any{"status": "complete"}}), nil
				}}, nil
			}
		})
		var typed *apperrors.Error
		if !errors.As(err, &typed) || typed.Reason != "context_output_contract_missing" {
			t.Fatalf("unexpected contract missing error: %+v", err)
		}
	})

	t.Run("helper edge cases", func(t *testing.T) {
		if v, ok := contextChunkInt(int64(7)); !ok || v != 7 {
			t.Fatalf("int64 failed: %d %t", v, ok)
		}
		if v, ok := contextChunkInt(float64(3)); !ok || v != 3 {
			t.Fatalf("float64 failed: %d %t", v, ok)
		}
		if _, ok := contextChunkInt(float64(3.5)); ok {
			t.Fatalf("non-integer float64 should fail")
		}
		if v, ok := contextChunkInt(json.Number("42")); !ok || v != 42 {
			t.Fatalf("json.Number failed: %d %t", v, ok)
		}
		if _, ok := contextChunkInt("invalid"); ok {
			t.Fatalf("string should fail")
		}
		if state := classifyContextRecallStatsState(map[string]any{"includeRecallStats": true}, nil); state != "unavailable" {
			t.Fatalf("expected unavailable when requested and nil meta, got %s", state)
		}
		if state := classifyContextRecallStatsState(map[string]any{"includeRecallStats": true}, map[string]any{"available": true, "status": "available"}); state != "available" {
			t.Fatalf("expected available, got %s", state)
		}
		var out bytes.Buffer
		if err := renderContextChunksTable(&out, map[string]any{
			"documentId":          docID,
			"documentIndexStatus": "indexed",
			"pagination":          map[string]any{"page": 1, "totalPages": 0, "total": 0, "hasMore": false},
			"chunks":              []any{},
		}); err != nil || !strings.Contains(out.String(), "当前页无分块") {
			t.Fatalf("empty chunks table failed: %v\n%s", err, out.String())
		}
	})
}

func TestCrossPlatformCoverageContextChunksPhase2TenantAndPureWiki(t *testing.T) {
	const (
		spaceID = "29aa2907-03de-4e40-a24b-f0d82b6b78b5"
		docID   = "ac74ee2a-4b6f-4f99-a2e2-404da934d2b1"
		docVer  = "v2:pc-wiki:1234"
	)

	t.Run("space-type maps to tenantId in dry-run, live call, and next-page guidance", func(t *testing.T) {
		for _, tc := range []struct {
			spaceType  string
			wantTenant string
		}{
			{"PERSONAL", "pc"},
			{"TEAM", "ec"},
			{"ENTERPRISE", "ek"},
		} {
			t.Run(tc.spaceType, func(t *testing.T) {
				dryGot, err := runContextRefreshTest(t, []string{
					"chunks", "--context-set", spaceID, "--document-id", docID, "--space-type", tc.spaceType,
				}, nil, func(runtime *contextRuntime) {
					runtime.flags = &GlobalFlags{DryRun: true}
				})
				if err != nil || dryGot["outcome"] != "success" {
					t.Fatalf("dry-run failed: %v %#v", err, dryGot)
				}
				reqPreview := dryGot["data"].(map[string]any)["request"].(map[string]any)
				if reqPreview["tenantId"] != tc.wantTenant {
					t.Fatalf("dry-run tenantId = %#v, want %q", reqPreview["tenantId"], tc.wantTenant)
				}

				got, err := runContextRefreshTest(t, []string{
					"chunks", "--context-set", spaceID, "--document-id", docID, "--space-type", tc.spaceType, "--page", "1", "--page-size", "2",
				}, nil, func(runtime *contextRuntime) {
					runtime.sessionFn = func(_ context.Context, _ string, _ []string) (contextSession, error) {
						return contextSession{invoke: func(_ context.Context, tool string, args map[string]any) (transport.ToolCallResult, error) {
							if tool != contextListChunksTool || args["tenantId"] != tc.wantTenant {
								t.Fatalf("live invoke got (%s, %#v), want tenantId=%q", tool, args, tc.wantTenant)
							}
							return contextTestResult(t, map[string]any{
								"success": true,
								"result": map[string]any{
									"status":              "complete",
									"contextSetId":        spaceID,
									"documentId":          docID,
									"documentVersion":     docVer,
									"documentIndexStatus": "indexed",
									"chunkSource":         "arag_emb",
									"chunkingEnabled":     true,
									"pagination":          map[string]any{"page": 1, "pageSize": 2, "total": 4, "totalPages": 2, "hasMore": true},
									"chunks": []any{
										map[string]any{"chunkId": "0", "order": 1, "indexStatus": "indexed", "summary": "个人空间分块"},
									},
								},
							}), nil
						}}, nil
					}
				})
				if err != nil || got["outcome"] != "success" {
					t.Fatalf("live call failed: %v %#v", err, got)
				}
				diag := got["data"].(map[string]any)["diagnosticSummary"].(map[string]any)
				if diag["chunkSource"] != "arag_emb" || diag["chunkingEnabled"] != true {
					t.Fatalf("missing Phase 2 diagnostic fields: %#v", diag)
				}
				steps := fmt.Sprintf("%v", diag["nextSteps"])
				if !strings.Contains(steps, "--space-type "+tc.spaceType) {
					t.Fatalf("next-page command did not preserve --space-type %s: %s", tc.spaceType, steps)
				}
			})
		}

		if _, err := runContextRefreshTest(t, []string{
			"chunks", "--context-set", spaceID, "--document-id", docID, "--space-type", "INVALID",
		}, nil); err == nil {
			t.Fatal("expected invalid --space-type to fail validation")
		}
	})

	t.Run("pure wiki ec_chunking disabled explains CHUNKING_DISABLED in json and table", func(t *testing.T) {
		payload := map[string]any{
			"status":              "complete",
			"contextSetId":        spaceID,
			"documentId":          docID,
			"documentTitle":       "pure-wiki-doc.md",
			"documentVersion":     docVer,
			"documentIndexStatus": "chunking_disabled",
			"documentReadRef":     "raw://" + spaceID + "/" + docID,
			"chunkSource":         "ec_chunking",
			"chunkingEnabled":     false,
			"statusReason":        "CHUNKING_DISABLED",
			"statusMessage":       "当前纯 Wiki 空间未开启原文切块，请检查学习配置或使用原文回读",
			"pagination":          map[string]any{"page": 1, "pageSize": 20, "total": 0, "totalPages": 0, "hasMore": false},
			"chunks":              []any{},
		}
		got, err := runContextRefreshTest(t, []string{"chunks", "--context-set", spaceID, "--document-id", docID}, nil, func(runtime *contextRuntime) {
			runtime.sessionFn = func(_ context.Context, _ string, _ []string) (contextSession, error) {
				return contextSession{invoke: func(_ context.Context, _ string, args map[string]any) (transport.ToolCallResult, error) {
					if _, hasTenant := args["tenantId"]; hasTenant {
						t.Fatalf("omitted --space-type must not send tenantId: %#v", args)
					}
					return contextTestResult(t, map[string]any{"success": true, "result": payload}), nil
				}}, nil
			}
		})
		if err != nil || got["outcome"] != "success" {
			t.Fatalf("pure wiki disabled call failed: %v %#v", err, got)
		}
		diag := got["data"].(map[string]any)["diagnosticSummary"].(map[string]any)
		if diag["chunkSource"] != "ec_chunking" || diag["chunkingEnabled"] != false || diag["statusReason"] != "CHUNKING_DISABLED" {
			t.Fatalf("unexpected pure wiki diagnosticSummary: %#v", diag)
		}
		steps := fmt.Sprintf("%v", diag["nextSteps"])
		if !strings.Contains(steps, "CHUNKING_DISABLED") || strings.Contains(steps, "ec item ls") {
			t.Fatalf("unexpected CHUNKING_DISABLED nextSteps: %s", steps)
		}

		runtime := &contextRuntime{
			sessionFn: func(_ context.Context, _ string, _ []string) (contextSession, error) {
				return contextSession{invoke: func(_ context.Context, _ string, _ map[string]any) (transport.ToolCallResult, error) {
					return contextTestResult(t, map[string]any{"success": true, "result": payload}), nil
				}}, nil
			},
		}
		rendered, exit := contextGuidanceRunRootText(t, t.Context(), runtime, io.Discard,
			"chunks", "--context-set", spaceID, "--document-id", docID, "--format", "table")
		if exit != 0 {
			t.Fatalf("table render failed: exit=%d out=%s", exit, rendered)
		}
		for _, want := range []string{
			"来源引擎: ec_chunking",
			"原文切块: 已关闭 (CHUNKING_DISABLED)",
			"状态说明: 当前纯 Wiki 空间未开启原文切块",
		} {
			if !strings.Contains(rendered, want) {
				t.Fatalf("table output missing %q:\n%s", want, rendered)
			}
		}
	})

	t.Run("pure wiki ec_chunking enabled renders source engine and enabled status", func(t *testing.T) {
		payload := map[string]any{
			"status":              "complete",
			"contextSetId":        spaceID,
			"documentId":          docID,
			"documentTitle":       "pure-wiki-enabled.md",
			"documentVersion":     docVer,
			"documentIndexStatus": "indexed",
			"chunkSource":         "ec_chunking",
			"chunkingEnabled":     true,
			"pagination":          map[string]any{"page": 1, "pageSize": 20, "total": 1, "totalPages": 1, "hasMore": false},
			"chunks": []any{
				map[string]any{"chunkId": "ec-0", "order": 1, "indexStatus": "indexed", "summary": "纯 Wiki 切块内容"},
			},
		}
		runtime := &contextRuntime{
			sessionFn: func(_ context.Context, _ string, _ []string) (contextSession, error) {
				return contextSession{invoke: func(_ context.Context, _ string, _ map[string]any) (transport.ToolCallResult, error) {
					return contextTestResult(t, map[string]any{"success": true, "result": payload}), nil
				}}, nil
			},
		}
		rendered, exit := contextGuidanceRunRootText(t, t.Context(), runtime, io.Discard,
			"chunks", "--context-set", spaceID, "--document-id", docID, "--format", "table")
		if exit != 0 {
			t.Fatalf("table render failed: exit=%d out=%s", exit, rendered)
		}
		for _, want := range []string{"来源引擎: ec_chunking", "原文切块: 开启", "纯 Wiki 切块内容"} {
			if !strings.Contains(rendered, want) {
				t.Fatalf("table output missing %q:\n%s", want, rendered)
			}
		}
	})

	t.Run("pure wiki non-indexed with null chunkingEnabled keeps switch unknown", func(t *testing.T) {
		payload := map[string]any{
			"status":              "complete",
			"contextSetId":        spaceID,
			"documentId":          docID,
			"documentTitle":       "pure-wiki-learning.md",
			"documentVersion":     docVer,
			"documentIndexStatus": "indexing",
			"documentReadRef":     "raw://" + spaceID + "/" + docID,
			"chunkSource":         "ec_chunking",
			"chunkingEnabled":     nil,
			"pagination":          map[string]any{"page": 1, "pageSize": 20, "total": 0, "totalPages": 0, "hasMore": false},
			"chunks":              []any{},
		}
		got, err := runContextRefreshTest(t, []string{"chunks", "--context-set", spaceID, "--document-id", docID}, nil, func(runtime *contextRuntime) {
			runtime.sessionFn = func(_ context.Context, _ string, _ []string) (contextSession, error) {
				return contextSession{invoke: func(_ context.Context, _ string, _ map[string]any) (transport.ToolCallResult, error) {
					return contextTestResult(t, map[string]any{"success": true, "result": payload}), nil
				}}, nil
			}
		})
		if err != nil || got["outcome"] != "success" {
			t.Fatalf("pure wiki learning call failed: %v %#v", err, got)
		}
		diag := got["data"].(map[string]any)["diagnosticSummary"].(map[string]any)
		if diag["chunkSource"] != "ec_chunking" {
			t.Fatalf("expected chunkSource=ec_chunking, got: %#v", diag)
		}
		if _, exists := diag["chunkingEnabled"]; exists {
			t.Fatalf("null chunkingEnabled must not be coerced to bool: %#v", diag)
		}
		steps := fmt.Sprintf("%v", diag["nextSteps"])
		if strings.Contains(steps, "CHUNKING_DISABLED") || !strings.Contains(steps, "ec item ls") {
			t.Fatalf("expected indexing guidance without CHUNKING_DISABLED, got: %s", steps)
		}

		runtime := &contextRuntime{
			sessionFn: func(_ context.Context, _ string, _ []string) (contextSession, error) {
				return contextSession{invoke: func(_ context.Context, _ string, _ map[string]any) (transport.ToolCallResult, error) {
					return contextTestResult(t, map[string]any{"success": true, "result": payload}), nil
				}}, nil
			},
		}
		rendered, exit := contextGuidanceRunRootText(t, t.Context(), runtime, io.Discard,
			"chunks", "--context-set", spaceID, "--document-id", docID, "--format", "table")
		if exit != 0 {
			t.Fatalf("table render failed: exit=%d out=%s", exit, rendered)
		}
		if !strings.Contains(rendered, "来源引擎: ec_chunking") || strings.Contains(rendered, "原文切块:") {
			t.Fatalf("unexpected table output for null chunkingEnabled:\n%s", rendered)
		}
	})

	t.Run("published schema validator gates tenantId between v1 and v2", func(t *testing.T) {
		validate := contextPublishedInputValidator(contextListChunksTool)
		v1Schema := map[string]any{
			"type": "object",
			"properties": map[string]any{
				"contextSetId": map[string]any{"type": "string"},
				"documentId":   map[string]any{"type": "string"},
			},
			"required": []any{"contextSetId", "documentId"},
		}
		v2Schema := map[string]any{
			"type": "object",
			"properties": map[string]any{
				"contextSetId": map[string]any{"type": "string"},
				"documentId":   map[string]any{"type": "string"},
				"tenantId":     map[string]any{"type": "string", "enum": []any{"ec", "ek", "pc"}},
			},
			"required": []any{"contextSetId", "documentId"},
		}
		err := validate(map[string]any{"contextSetId": spaceID, "documentId": docID, "tenantId": "pc"}, v1Schema)
		var typed *apperrors.Error
		if !errors.As(err, &typed) || typed.Reason != "context_space_type_contract_unavailable" {
			t.Fatalf("expected v1 schema without tenantId to block --space-type PERSONAL, got: %+v", err)
		}
		if err := validate(map[string]any{"contextSetId": spaceID, "documentId": docID, "tenantId": "pc"}, v2Schema); err != nil {
			t.Fatalf("expected v2 schema with tenantId to pass, got: %v", err)
		}
	})

	t.Run("schema declares nullable chunkingEnabled and nextSteps quotes validated request IDs with stats window", func(t *testing.T) {
		for _, compact := range []bool{true, false} {
			args := []string{"--cli-path", "ec chunks"}
			if compact {
				args = append(args, "--compact")
			}
			leaf := executeSchemaQueryWithRoot(t, newECTrialTestRoot(), args...)
			props := leaf["result"].(map[string]any)["data_schema"].(map[string]any)["properties"].(map[string]any)
			ceProp := props["chunkingEnabled"].(map[string]any)
			types, _ := ceProp["type"].([]any)
			if len(types) != 2 || types[0] != "boolean" || types[1] != "null" {
				t.Fatalf("compact=%t chunkingEnabled schema type=%#v, want [boolean null]", compact, ceProp["type"])
			}
			for _, pField := range []string{"total", "succeeded", "failed", "unknown"} {
				if props[pField] == nil {
					t.Fatalf("compact=%t ec chunks schema missing partial_failure field %q", compact, pField)
				}
			}
			succItems := props["succeeded"].(map[string]any)["items"].(map[string]any)["properties"].(map[string]any)
			resProps := succItems["result"].(map[string]any)["properties"].(map[string]any)
			if succItems["id"] == nil || resProps["chunks"] == nil || resProps["pagination"] == nil || resProps["diagnosticSummary"] == nil {
				t.Fatalf("compact=%t ec chunks succeeded[].result nested schema incomplete: %#v", compact, succItems)
			}
			unkItems := props["unknown"].(map[string]any)["items"].(map[string]any)["properties"].(map[string]any)
			if unkItems["id"] == nil || unkItems["reason"] == nil {
				t.Fatalf("compact=%t ec chunks unknown[] nested schema incomplete: %#v", compact, unkItems)
			}
		}

		// Mismatched or injected upstream IDs must fail closed before building shell commands.
		for _, bad := range []map[string]any{
			{"contextSetId": spaceID + " && rm -rf /", "documentId": docID},
			{"contextSetId": spaceID, "documentId": docID + "; id"},
		} {
			rt := &contextRuntime{
				sessionFn: func(_ context.Context, _ string, _ []string) (contextSession, error) {
					return contextSession{invoke: func(_ context.Context, _ string, _ map[string]any) (transport.ToolCallResult, error) {
						return contextTestResult(t, map[string]any{
							"status":              "complete",
							"contextSetId":        bad["contextSetId"],
							"documentId":          bad["documentId"],
							"documentIndexStatus": "indexed",
							"pagination":          map[string]any{"page": 1, "pageSize": 20, "total": 40, "totalPages": 2, "hasMore": true},
							"chunks":              []any{},
						}), nil
					}}, nil
				},
			}
			got, exit := contextGuidanceRunRoot(t, rt, "chunks", "--context-set", spaceID, "--document-id", docID)
			if exit == 0 || got["outcome"] != "failure" || got["error"].(map[string]any)["subtype"] != "context_output_contract_missing" {
				t.Fatalf("expected mismatch failure for %v, got exit=%d body=%#v", bad, exit, got)
			}
		}

		// Valid response preserves --stats-window-days and quotes dynamic arguments safely.
		rt := &contextRuntime{
			sessionFn: func(_ context.Context, _ string, _ []string) (contextSession, error) {
				return contextSession{invoke: func(_ context.Context, _ string, _ map[string]any) (transport.ToolCallResult, error) {
					return contextTestResult(t, map[string]any{
						"status":              "complete",
						"contextSetId":        spaceID,
						"documentId":          docID,
						"documentVersion":     "v 1$(evil)",
						"documentIndexStatus": "indexing",
						"chunkingEnabled":     nil,
						"pagination":          map[string]any{"page": 1, "pageSize": 10, "total": 25, "totalPages": 3, "hasMore": true},
						"chunks":              []any{},
					}), nil
				}}, nil
			},
		}
		got, exit := contextGuidanceRunRoot(t, rt, "chunks", "--context-set", spaceID, "--document-id", docID,
			"--page-size", "10", "--include-recall-stats", "--stats-window-days", "14")
		if exit != 0 || got["outcome"] != "success" {
			t.Fatalf("unexpected failure: exit=%d body=%#v", exit, got)
		}
		data := got["data"].(map[string]any)
		if _, exists := data["chunkingEnabled"]; !exists || data["chunkingEnabled"] != nil {
			t.Fatalf("expected explicit null chunkingEnabled in JSON output: %#v", data)
		}
		steps := fmt.Sprintf("%v", data["diagnosticSummary"].(map[string]any)["nextSteps"])
		for _, want := range []string{
			"--stats-window-days 14",
			"--version 'v 1$(evil)'",
			"--context-set " + spaceID,
			"--document-id " + docID,
		} {
			if !strings.Contains(steps, want) {
				t.Fatalf("nextSteps missing %q: %s", want, steps)
			}
		}
	})

	t.Run("pagination rejects missing or mismatched page and invalid hasMore on page 2", func(t *testing.T) {
		for _, tc := range []struct {
			name       string
			pagination map[string]any
		}{
			{"page 2 missing page field", map[string]any{"hasMore": true}},
			{"page 2 mismatched page 1", map[string]any{"page": 1, "pageSize": 10, "hasMore": true}},
			{"page 2 invalid non-int page", map[string]any{"page": "two", "hasMore": true}},
			{"page 2 missing hasMore", map[string]any{"page": 2, "pageSize": 10}},
			{"page 2 non-bool hasMore", map[string]any{"page": 2, "pageSize": 10, "hasMore": "true"}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				rt := &contextRuntime{
					sessionFn: func(_ context.Context, _ string, _ []string) (contextSession, error) {
						return contextSession{invoke: func(_ context.Context, _ string, _ map[string]any) (transport.ToolCallResult, error) {
							return contextTestResult(t, map[string]any{
								"status":              "complete",
								"contextSetId":        spaceID,
								"documentId":          docID,
								"documentIndexStatus": "indexed",
								"traceId":             "tr-chunks-pag",
								"pagination":          tc.pagination,
								"chunks":              []any{},
							}), nil
						}}, nil
					},
				}
				got, exit := contextGuidanceRunRoot(t, rt, "chunks", "--context-set", spaceID, "--document-id", docID, "--page", "2", "--page-size", "10")
				if exit != 1 || got["outcome"] != "failure" {
					t.Fatalf("expected failure exit 1, got exit=%d body=%#v", exit, got)
				}
				errObj := got["error"].(map[string]any)
				details := errObj["details"].(map[string]any)
				if errObj["subtype"] != "pagination_inconsistent" || errObj["trace_id"] != "tr-chunks-pag" || details["requestPage"] != float64(2) {
					t.Fatalf("missing pagination_inconsistent or diagnostics: %#v", errObj)
				}
			})
		}

		// Valid page 2 response with explicit --version preserves version and advances to --page 3.
		okRT := &contextRuntime{
			sessionFn: func(_ context.Context, _ string, _ []string) (contextSession, error) {
				return contextSession{invoke: func(_ context.Context, _ string, _ map[string]any) (transport.ToolCallResult, error) {
					return contextTestResult(t, map[string]any{
						"status":              "complete",
						"contextSetId":        spaceID,
						"documentId":          docID,
						"documentVersion":     "v2",
						"documentIndexStatus": "indexed",
						"pagination":          map[string]any{"page": 2, "hasMore": true},
						"chunks":              []any{},
					}), nil
				}}, nil
			},
		}
		gotOK, exitOK := contextGuidanceRunRoot(t, okRT, "chunks", "--context-set", spaceID, "--document-id", docID, "--page", "2", "--page-size", "15", "--version", "v2")
		if exitOK != 0 || gotOK["outcome"] != "success" {
			t.Fatalf("valid page 2 failed: exit=%d body=%#v", exitOK, gotOK)
		}
		pg := gotOK["meta"].(map[string]any)["pagination"].(map[string]any)
		steps := fmt.Sprintf("%v", gotOK["data"].(map[string]any)["diagnosticSummary"].(map[string]any)["nextSteps"])
		if pg["endpoint_exhausted"] != false || pg["next_token"] != "3" || !strings.Contains(steps, "--page 3 --page-size 15 --version v2") {
			t.Fatalf("unexpected page 2 pagination/nextSteps: pg=%#v steps=%s", pg, steps)
		}
	})

	t.Run("version consistency across pages rejects missing/blank/mismatch on complete and partial, and verifies full pagination", func(t *testing.T) {
		// 1) Explicit --version with missing, null, blank, wrong, or non-string documentVersion fails closed on both complete and partial without leaking chunks.
		for _, status := range []string{"complete", "partial"} {
			for _, tc := range []struct {
				name       string
				setDocVer  bool
				docVer     any
				wantSubstr string
			}{
				{"missing documentVersion", false, nil, "必须包含非空且匹配的 documentVersion"},
				{"null documentVersion", true, nil, "必须包含非空且匹配的 documentVersion"},
				{"empty documentVersion", true, "", "必须包含非空且匹配的 documentVersion"},
				{"whitespace documentVersion", true, "   \t ", "必须包含非空且匹配的 documentVersion"},
				{"different version string", true, "v2", "与请求 --version 不一致"},
				{"non-string version", true, 123, "字段类型无效"},
			} {
				t.Run(status+"/"+tc.name, func(t *testing.T) {
					rt := &contextRuntime{
						sessionFn: func(_ context.Context, _ string, _ []string) (contextSession, error) {
							return contextSession{invoke: func(_ context.Context, _ string, _ map[string]any) (transport.ToolCallResult, error) {
								resp := map[string]any{
									"status":              status,
									"contextSetId":        spaceID,
									"documentId":          docID,
									"documentIndexStatus": "indexed",
									"traceId":             "tr-ver-mismatch",
									"requestId":           "req-ver-mismatch",
									"pagination":          map[string]any{"page": 2, "hasMore": true},
									"chunks":              []any{map[string]any{"chunkId": "c-bad", "text": "SWITCHED_VERSION_SECRET_CHUNK"}},
								}
								if tc.setDocVer {
									resp["documentVersion"] = tc.docVer
								}
								return contextTestResult(t, resp), nil
							}}, nil
						},
					}
					text, exit := contextGuidanceRunRootText(t, t.Context(), rt, io.Discard, "chunks", "--context-set", spaceID, "--document-id", docID, "--page", "2", "--version", "v1")
					if exit != 1 || !strings.Contains(text, "context_output_contract_missing") || !strings.Contains(text, "tr-ver-mismatch") || !strings.Contains(text, tc.wantSubstr) {
						t.Fatalf("expected version contract rejection, got exit=%d text=%s", exit, text)
					}
					if strings.Contains(text, "SWITCHED_VERSION_SECRET_CHUNK") {
						t.Fatalf("version mismatch leaked chunk body: %s", text)
					}
				})
			}
		}

		// 1b) Explicit --version with matching documentVersion succeeds on partial (exit 7 partial_failure).
		partialOKRT := &contextRuntime{
			sessionFn: func(_ context.Context, _ string, _ []string) (contextSession, error) {
				return contextSession{invoke: func(_ context.Context, _ string, args map[string]any) (transport.ToolCallResult, error) {
					if stringMapValue(args, "version") != "v1" {
						t.Fatalf("expected version v1 in partial request: %#v", args)
					}
					return contextTestResult(t, map[string]any{
						"status":              "partial",
						"contextSetId":        spaceID,
						"documentId":          docID,
						"documentVersion":     "v1",
						"documentIndexStatus": "indexed",
						"pagination":          map[string]any{"page": 2, "pageSize": 10, "hasMore": true},
						"chunks":              []any{map[string]any{"chunkId": "c-p2", "text": "verified-partial"}},
					}), nil
				}}, nil
			},
		}
		ctxPartial, storePartial := output.WithResultStore(t.Context())
		gotPartial, errExitPartial := contextGuidanceRunRootWithIO(t, ctxPartial, partialOKRT, io.Discard, "chunks", "--context-set", spaceID, "--document-id", docID, "--page", "2", "--page-size", "10", "--version", "v1")
		if code, ok := output.StoredExitCode(storePartial); !ok || code != 7 || errExitPartial != 0 || gotPartial["outcome"] != "partial_failure" {
			t.Fatalf("matching version partial failed: stored=%d ok=%v errExit=%d body=%#v", code, ok, errExitPartial, gotPartial)
		}

		// 2) Full 3-page flow: page 1 returns v9 -> page 2 and page 3 send --version v9 and return matching documentVersion v9.
		pageCall := 0
		flowRT := &contextRuntime{
			sessionFn: func(_ context.Context, _ string, _ []string) (contextSession, error) {
				return contextSession{invoke: func(_ context.Context, _ string, args map[string]any) (transport.ToolCallResult, error) {
					pageCall++
					switch pageCall {
					case 1:
						return contextTestResult(t, map[string]any{
							"status":              "complete",
							"contextSetId":        spaceID,
							"documentId":          docID,
							"documentVersion":     "v9",
							"documentIndexStatus": "indexed",
							"pagination":          map[string]any{"page": 1, "pageSize": 10, "hasMore": true},
							"chunks":              []any{map[string]any{"chunkId": "c1", "text": "p1"}},
						}), nil
					case 2:
						if stringMapValue(args, "version") != "v9" {
							t.Fatalf("page 2 missing version v9: %#v", args)
						}
						return contextTestResult(t, map[string]any{
							"status":              "complete",
							"contextSetId":        spaceID,
							"documentId":          docID,
							"documentVersion":     "v9",
							"documentIndexStatus": "indexed",
							"pagination":          map[string]any{"page": 2, "pageSize": 10, "hasMore": true},
							"chunks":              []any{map[string]any{"chunkId": "c2", "text": "p2"}},
						}), nil
					default:
						if stringMapValue(args, "version") != "v9" {
							t.Fatalf("page 3 missing version v9: %#v", args)
						}
						return contextTestResult(t, map[string]any{
							"status":              "complete",
							"contextSetId":        spaceID,
							"documentId":          docID,
							"documentVersion":     "v9",
							"documentIndexStatus": "indexed",
							"pagination":          map[string]any{"page": 3, "pageSize": 10, "hasMore": false},
							"chunks":              []any{map[string]any{"chunkId": "c3", "text": "p3"}},
						}), nil
					}
				}}, nil
			},
		}
		p1, exit1 := contextGuidanceRunRoot(t, flowRT, "chunks", "--context-set", spaceID, "--document-id", docID, "--page", "1", "--page-size", "10")
		if exit1 != 0 || !strings.Contains(fmt.Sprint(p1["data"].(map[string]any)["diagnosticSummary"].(map[string]any)["nextSteps"]), "--page 2 --page-size 10 --version v9") {
			t.Fatalf("page 1 nextSteps missing --version v9: exit=%d body=%#v", exit1, p1)
		}
		p2, exit2 := contextGuidanceRunRoot(t, flowRT, "chunks", "--context-set", spaceID, "--document-id", docID, "--page", "2", "--page-size", "10", "--version", "v9")
		if exit2 != 0 || !strings.Contains(fmt.Sprint(p2["data"].(map[string]any)["diagnosticSummary"].(map[string]any)["nextSteps"]), "--page 3 --page-size 10 --version v9") {
			t.Fatalf("page 2 verified documentVersion failed to advance with --version v9: exit=%d body=%#v", exit2, p2)
		}
		p3, exit3 := contextGuidanceRunRoot(t, flowRT, "chunks", "--context-set", spaceID, "--document-id", docID, "--page", "3", "--page-size", "10", "--version", "v9")
		if exit3 != 0 || p3["meta"].(map[string]any)["pagination"].(map[string]any)["endpoint_exhausted"] != true {
			t.Fatalf("page 3 final page failed: exit=%d body=%#v", exit3, p3)
		}

		// 3) First page with no request --version and no response documentVersion + hasMore=true warns and omits misleading nextCmd.
		noVerRT := &contextRuntime{
			sessionFn: func(_ context.Context, _ string, _ []string) (contextSession, error) {
				return contextSession{invoke: func(_ context.Context, _ string, _ map[string]any) (transport.ToolCallResult, error) {
					return contextTestResult(t, map[string]any{
						"status":              "complete",
						"contextSetId":        spaceID,
						"documentId":          docID,
						"documentIndexStatus": "indexed",
						"pagination":          map[string]any{"page": 1, "pageSize": 10, "hasMore": true},
						"chunks":              []any{},
					}), nil
				}}, nil
			},
		}
		gotNoVer, exitNoVer := contextGuidanceRunRoot(t, noVerRT, "chunks", "--context-set", spaceID, "--document-id", docID, "--page-size", "10")
		if exitNoVer != 0 || gotNoVer["outcome"] != "success" {
			t.Fatalf("first page without version failed: exit=%d body=%#v", exitNoVer, gotNoVer)
		}
		noVerSteps := fmt.Sprint(gotNoVer["data"].(map[string]any)["diagnosticSummary"].(map[string]any)["nextSteps"])
		if !strings.Contains(noVerSteps, "回执未返回 documentVersion，无法保证跨页版本一致") || strings.Contains(noVerSteps, "翻下一页保持版本一致") || strings.Contains(noVerSteps, "--page 2") {
			t.Fatalf("missing-version first page emitted misleading nextSteps: %s", noVerSteps)
		}
	})
}
