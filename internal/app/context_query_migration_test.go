// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package app

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"reflect"
	"strings"
	"testing"

	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/transport"
)

func TestCrossPlatformCoverageContextDiscoveryAndSearchHaveNoLegacyFallback(t *testing.T) {
	missing := apperrors.NewValidation("tool is not listed", apperrors.WithReason("published_mcp_tool_not_found"))
	for _, tool := range []string{contextSetListTool, contextAskTool} {
		t.Run(tool, func(t *testing.T) {
			calls := 0
			runtime := &contextRuntime{sessionFn: func(_ context.Context, service string, scope []string) (contextSession, error) {
				if service != contextSourceMCPID || len(scope) != 0 {
					t.Fatalf("unexpected service or scope: %s %v", service, scope)
				}
				return contextSession{invoke: func(_ context.Context, actual string, _ map[string]any) (transport.ToolCallResult, error) {
					calls++
					if actual != tool {
						t.Fatalf("unexpected tool: %s", actual)
					}
					return transport.ToolCallResult{}, missing
				}}, nil
			}}
			var err error
			if tool == contextSetListTool {
				_, err = runtime.discoverSets(t.Context())
			} else {
				got, exit := contextGuidanceRunRoot(t, runtime, "search", "--query", "question")
				if calls != 1 || exit == 0 || got["outcome"] != "failure" {
					t.Fatalf("missing search tool = %v (exit %d); calls = %d", got, exit, calls)
				}
				return
			}
			if !errors.Is(err, missing) || calls != 1 {
				t.Fatalf("unexpected error or call count: %v, %d", err, calls)
			}
		})
	}
}

func TestCrossPlatformCoverageContextRetrievalRoutesAndResults(t *testing.T) {
	const space = "9c5b6243-2bd3-4588-b98f-125858b2aeed"
	const cursor = "opaque.cursor=="
	const ref = "opaque.ref=="
	const query = "What was accepted?"
	encodedRef, err := json.Marshal(ref)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		tool    string
		args    []string
		request map[string]any
		reply   map[string]any
		outcome string
		check   func(*testing.T, map[string]any)
	}{
		{
			"search",
			[]string{"search", "--query", query, "--original-query", "Original wording", "--context-set", space, "--source", "wiki", "--source", "raw", "--top-k", "4", "--detail", "full"},
			map[string]any{"query": query, "originalQuery": "Original wording", "contextSetIds": []string{space}, "sources": []string{"wiki", "raw"}, "topK": 4},
			map[string]any{"status": "partial", "evidence": []any{map[string]any{"readRef": ref}}, "sourceResults": []any{
				map[string]any{"source": "wiki", "status": "complete"}, map[string]any{"source": "raw", "status": "error", "reason": "SOURCE_UNAVAILABLE"},
			}},
			"partial_failure", nil,
		},
		{
			"find",
			[]string{"find", "--context-set", space, "--source", "wiki", "--path-prefix", "wiki/reports", "--cursor", cursor},
			map[string]any{"contextSetIds": []string{space}, "sources": []string{"wiki"}, "pathPrefix": "wiki/reports", "cursor": cursor, "limit": 20},
			map[string]any{"status": "complete", "items": []any{map[string]any{"readRef": ref}}, "nextCursor": cursor,
				"scanComplete": false, "appliedLimit": float64(20)},
			"success", func(t *testing.T, got map[string]any) {
				meta, _ := got["meta"].(map[string]any)
				pagination, _ := meta["pagination"].(map[string]any)
				if pagination["next_token"] != cursor {
					t.Fatalf("missing opaque cursor in meta: %v", got)
				}
			},
		},
		{
			"grep",
			[]string{"grep", "--pattern", " Match ", "--read-ref", ref},
			map[string]any{"pattern": " Match ", "readRefs": []string{ref}, "limit": 20},
			map[string]any{"status": "complete", "matches": []any{map[string]any{"readRef": ref}}, "nextCursor": nil,
				"scanComplete": true, "appliedLimit": float64(20), "scannedTargets": float64(1), "readBytes": float64(5)},
			"success", nil,
		},
		{
			"read",
			[]string{"read", "--read-ref", "wiki://" + space + "/p/pid_0123456789ab"},
			map[string]any{"readRef": "wiki://" + space + "/p/pid_0123456789ab", "maxBytes": 32768},
			map[string]any{"status": "complete", "content": "Wiki section", "nextReadRef": "wc1.longcontinuationhandle"},
			"success", nil,
		},
		{
			"read",
			[]string{"read", "--read-ref", "rc1.longcontinuationhandle", "--max-bytes", "65536", "--detail", "full"},
			map[string]any{"readRef": "rc1.longcontinuationhandle", "maxBytes": 65536},
			map[string]any{"status": "complete", "content": "Match", "nextReadRef": nil},
			"success", nil,
		},
		{
			"graph_search",
			[]string{"graph-search", "--query", query, "--context-set", space},
			map[string]any{"query": query, "contextSetIds": []string{space}, "topK": 10},
			map[string]any{"status": "complete", "items": []any{map[string]any{"entityRef": ref}}, "appliedTopK": float64(10)},
			"success", nil,
		},
		{
			"graph_search",
			[]string{"graph-search", "--query", query, "--context-set", space},
			map[string]any{"query": query, "contextSetIds": []string{space}, "topK": 10},
			map[string]any{"status": "error", "items": []any{}, "sourceResults": []any{map[string]any{"reason": "GRAPH_NOT_READY"}}},
			"failure", func(t *testing.T, got map[string]any) {
				errorFields, _ := got["error"].(map[string]any)
				if errorFields["upstream_code"] != "GRAPH_NOT_READY" ||
					!strings.Contains(errorFields["message"].(string), "图谱尚未就绪") ||
					!strings.Contains(errorFields["hint"].(string), "algorithm-id graph") {
					t.Fatalf("lost upstream graph reason or guidance: %v", got)
				}
			},
		},
		{
			"search",
			[]string{"search", "--query", query, "--context-set", space, "--source", "wiki"},
			map[string]any{"query": query, "contextSetIds": []string{space}, "sources": []string{"wiki"}, "topK": 10},
			map[string]any{"status": "complete", "evidence": []any{}, "sourceResults": []any{map[string]any{"source": "wiki", "status": "complete"}}},
			"success", nil,
		},
		{
			"search",
			[]string{"search", "--query", query, "--context-set", space, "--source", "raw"},
			map[string]any{"query": query, "contextSetIds": []string{space}, "sources": []string{"raw"}, "topK": 10},
			map[string]any{"status": "error", "evidence": []any{}, "errors": []any{map[string]any{"code": "CAPABILITY_DISABLED"}}, "sourceResults": []any{map[string]any{"source": "raw", "status": "error", "reason": "CAPABILITY_DISABLED"}}},
			"failure", func(t *testing.T, got map[string]any) {
				errorFields, _ := got["error"].(map[string]any)
				if errorFields["upstream_code"] != "CAPABILITY_DISABLED" ||
					!strings.Contains(errorFields["message"].(string), "未开启") ||
					!strings.Contains(errorFields["hint"].(string), "capabilities") {
					t.Fatalf("missing disabled capability distinction: %v", got)
				}
			},
		},
		{
			"search",
			[]string{"search", "--query", query, "--context-set", space, "--source", "wiki"},
			map[string]any{"query": query, "contextSetIds": []string{space}, "sources": []string{"wiki"}, "topK": 10},
			map[string]any{"status": "error", "evidence": []any{}, "errors": []any{map[string]any{"code": "INDEX_NOT_READY"}}},
			"failure", func(t *testing.T, got map[string]any) {
				errorFields, _ := got["error"].(map[string]any)
				if errorFields["upstream_code"] != "INDEX_NOT_READY" || !strings.Contains(errorFields["message"].(string), "索引尚未就绪") {
					t.Fatalf("missing index not ready distinction: %v", got)
				}
			},
		},
		{
			"search",
			[]string{"search", "--query", query, "--context-set", space, "--source", "wiki"},
			map[string]any{"query": query, "contextSetIds": []string{space}, "sources": []string{"wiki"}, "topK": 10},
			map[string]any{"status": "error", "evidence": []any{}, "errors": []any{map[string]any{"code": "WIKI_NOT_READY"}}},
			"failure", func(t *testing.T, got map[string]any) {
				errorFields, _ := got["error"].(map[string]any)
				if errorFields["upstream_code"] != "WIKI_NOT_READY" || !strings.Contains(errorFields["message"].(string), "Wiki 尚未就绪") {
					t.Fatalf("missing wiki not ready distinction: %v", got)
				}
			},
		},
		{
			"search",
			[]string{"search", "--query", query, "--context-set", space, "--source", "raw"},
			map[string]any{"query": query, "contextSetIds": []string{space}, "sources": []string{"raw"}, "topK": 10},
			map[string]any{"status": "error", "evidence": []any{}, "errors": []any{map[string]any{"code": "PERMISSION_DENIED"}}},
			"failure", func(t *testing.T, got map[string]any) {
				errorFields, _ := got["error"].(map[string]any)
				if errorFields["upstream_code"] != "PERMISSION_DENIED" || !strings.Contains(errorFields["message"].(string), "访问权限") {
					t.Fatalf("missing permission denied distinction: %v", got)
				}
			},
		},
		{
			"search",
			[]string{"search", "--query", query, "--context-set", space, "--detail", "full"},
			map[string]any{"query": query, "contextSetIds": []string{space}, "topK": 10},
			map[string]any{"status": "partial", "evidence": []any{}, "sourceResults": []any{
				map[string]any{"source": "wiki", "status": "complete"},
				map[string]any{"source": "raw", "status": "error", "reason": "CAPABILITY_DISABLED"},
			}},
			"partial_failure", nil,
		},
		{
			"graph_expand",
			[]string{"graph-expand", "--entity-ref", ref, "--cursor", cursor, "--direction", "in"},
			map[string]any{"entityRef": ref, "cursor": cursor, "direction": "in", "limit": 20},
			map[string]any{"status": "complete", "edges": []any{}, "nextCursor": nil,
				"appliedDirection": "in", "appliedLimit": float64(20)},
			"success", nil,
		},
		{
			"graph_expand",
			[]string{"graph-expand", "--entity-ref", string(encodedRef), "--direction", "out", "--limit", "10"},
			map[string]any{"entityRef": ref, "direction": "out", "limit": 10},
			map[string]any{"status": "complete", "edges": []any{}, "nextCursor": nil},
			"success", nil,
		},
	} {
		t.Run(tc.tool, func(t *testing.T) {
			calls := 0
			runtime := &contextRuntime{sessionFn: func(_ context.Context, service string, scope []string) (contextSession, error) {
				if service != contextSourceMCPID || len(scope) != 0 {
					t.Fatalf("unexpected service or scope: %s %v", service, scope)
				}
				return contextSession{invoke: func(_ context.Context, tool string, args map[string]any) (transport.ToolCallResult, error) {
					calls++
					if tool != tc.tool || !reflect.DeepEqual(args, tc.request) {
						t.Fatalf("request = %s %#v; want %s %#v", tool, args, tc.tool, tc.request)
					}
					return contextTestResult(t, tc.reply), nil
				}}, nil
			}}
			got, exit := contextGuidanceRunRoot(t, runtime, tc.args...)
			if got["outcome"] != tc.outcome || (exit == 0) != (tc.outcome != "failure") || calls != 1 {
				t.Fatalf("outcome = %v (exit %d); calls = %d", got, exit, calls)
			}
			if tc.outcome == "success" && !reflect.DeepEqual(contextOriginalEvidence(t, got["data"]), tc.reply) {
				t.Fatalf("business payload = %#v; want %#v", got["data"], tc.reply)
			}
			if tc.outcome == "partial_failure" {
				data, _ := got["data"].(map[string]any)
				succeeded, _ := data["succeeded"].([]any)
				if len(succeeded) != 1 {
					t.Fatalf("partial coverage lacks confirmed result: %v", got)
				}
				entry, _ := succeeded[0].(map[string]any)
				if !reflect.DeepEqual(contextOriginalEvidence(t, entry["result"]), tc.reply) {
					t.Fatalf("partial business payload = %#v; want %#v", entry["result"], tc.reply)
				}
			}
			if tc.check != nil {
				tc.check(t, got)
			}
		})
	}
}

func TestCrossPlatformCoverageContextRetrievalResultSchema(t *testing.T) {
	for path, fields := range map[string]map[string]string{
		"ec find":         {"scanComplete": "boolean", "appliedLimit": "integer"},
		"ec grep":         {"scanComplete": "boolean", "appliedLimit": "integer", "scannedTargets": "integer", "readBytes": "integer"},
		"ec graph-search": {"appliedTopK": "integer", "evidenceReview": "object"},
		"ec graph-expand": {"appliedDirection": "string", "appliedLimit": "integer", "evidenceReview": "object"},
		"ec read":         {"hasMore": "boolean", "evidenceReview": "object"},
		"ec search":       {"evidence": "array", "evidenceReview": "object"},
	} {
		t.Run(path, func(t *testing.T) {
			leaf := executeSchemaQueryWithRoot(t, newECTrialTestRoot(), "--cli-path", path, "--compact")
			result := leaf["result"].(map[string]any)
			schema := result["data_schema"].(map[string]any)
			properties := schema["properties"].(map[string]any)
			for field, wantType := range fields {
				property, _ := properties[field].(map[string]any)
				if gotType := stringMapValue(property, "type"); gotType != wantType {
					t.Errorf("%s schema type = %q, want %q", field, gotType, wantType)
				}
			}
		})
	}
	root := newECTrialTestRoot()
	for name, next := range map[string]string{"find": "ec tree", "grep": "ec read"} {
		cmd, remaining, err := root.Find([]string{"ec", name})
		if err != nil || !cmd.Runnable() || cmd.Hidden || len(remaining) != 0 || !strings.Contains(cmd.Short, "已弃用") || !strings.Contains(cmd.Long, next) {
			t.Fatalf("expected compatibility command ec %s with migration guidance to %s", name, next)
		}
	}
}

func TestCrossPlatformCoverageContextLegacyRetrievalMissingTool(t *testing.T) {
	for _, tc := range []struct {
		argv []string
		next string
	}{
		{[]string{"find", "--context-set", "space"}, "ec tree"},
		{[]string{"grep", "--read-ref", "raw1.ref", "--pattern", "term"}, "ec read"},
	} {
		t.Run(tc.argv[0], func(t *testing.T) {
			calls := 0
			runtime := &contextRuntime{sessionFn: func(context.Context, string, []string) (contextSession, error) {
				return contextSession{invoke: func(_ context.Context, tool string, _ map[string]any) (transport.ToolCallResult, error) {
					calls++
					if tool != tc.argv[0] {
						t.Fatalf("unexpected fallback to %s", tool)
					}
					return transport.ToolCallResult{}, apperrors.NewValidation("tool is not listed", apperrors.WithReason("published_mcp_tool_not_found"))
				}}, nil
			}}
			got, exit := contextGuidanceRunRoot(t, runtime, tc.argv...)
			failure, _ := got["error"].(map[string]any)
			if exit == 0 || calls != 1 || !strings.Contains(stringMapValue(failure, "hint"), tc.next) {
				t.Fatalf("missing migration guidance: %v calls=%d", got, calls)
			}
		})
	}
}

func TestCrossPlatformCoverageContextSearchEvidencePresentation(t *testing.T) {
	reply := map[string]any{"status": "complete", "evidence": []any{
		map[string]any{"title": "工单复核规则.md", "kind": "raw", "snippet": "紫竹复核岗负责复核。\n受理后 3 个工作日内反馈。", "readRef": "raw1.rule",
			"sources": []any{map[string]any{"sourceId": "rule-01"}}},
		map[string]any{"title": "咨询指引", "kind": "wiki", "snippet": "普通咨询由服务台登记。", "readRef": "ct1:guide"},
		map[string]any{"title": "\x1b[31m引用待核查", "readRef": "unsafe&echo something"},
		map[string]any{},
	}, "sourceResults": []any{map[string]any{"engine": "RAG", "status": "complete"}}}
	runtime := &contextRuntime{sessionFn: func(_ context.Context, _ string, _ []string) (contextSession, error) {
		return contextSession{invoke: func(_ context.Context, tool string, _ map[string]any) (transport.ToolCallResult, error) {
			if tool != contextAskTool {
				t.Fatalf("unexpected tool %q", tool)
			}
			return contextTestResult(t, reply), nil
		}}, nil
	}}
	const question = "海棠试点的冲突工单由谁复核，几个工作日内反馈？"
	run := func(flags ...string) string {
		t.Helper()
		out, exit := contextGuidanceRunRootText(t, t.Context(), runtime, io.Discard,
			append([]string{"search", "--query", question}, flags...)...)
		if exit != 0 {
			t.Fatalf("exit %d: %s", exit, out)
		}
		return out
	}
	table := run("--format", "table")
	for _, want := range []string{
		"1. 工单复核规则.md\n   来源 raw\n   证据 紫竹复核岗负责复核。 受理后 3 个工作日内反馈。",
		"dws ec read --read-ref=raw1.rule\n\n2. 咨询指引\n   来源 wiki",
		"dws ec read --read-ref=ct1:guide",
		"Wiki 整理", "无直接原句，无法确认",
		"3. 引用待核查", "请将 JSON 中的 readRef 原样传给", "4. 标题未返回", "回读引用未返回",
	} {
		if !strings.Contains(table, want) {
			t.Fatalf("missing %q in table:\n%s", want, table)
		}
	}
	if strings.ContainsAny(table, "\x1b&") || strings.Contains(table, "sourceResults") {
		t.Fatalf("unexpected controls or detailed fields in table:\n%s", table)
	}
	var simpleEnv map[string]any
	if err := json.Unmarshal([]byte(run()), &simpleEnv); err != nil {
		t.Fatalf("default simple JSON err = %v", err)
	}
	simpleData := simpleEnv["data"].(map[string]any)
	simpleHits := simpleData["evidence"].([]any)
	if simpleHits[0].(map[string]any)["sources"] != nil || simpleHits[0].(map[string]any)["evidenceReview"] != nil {
		t.Fatalf("default simple mode should omit redundant per-hit metadata: %#v", simpleHits[0])
	}
	if simpleData["evidenceReview"] == nil {
		t.Fatalf("default simple mode missing top-level evidenceReview: %#v", simpleData)
	}
	var envelope map[string]any
	if err := json.Unmarshal([]byte(run("--detail", "full")), &envelope); err != nil || !reflect.DeepEqual(contextOriginalEvidence(t, envelope["data"]), reply) {
		t.Fatalf("full JSON payload = %#v, err = %v; want %#v", envelope["data"], err, reply)
	}
	if got := run("--detail", "full", "--format", "table", "--jq", ".data.evidence[0].sources[0].sourceId"); strings.TrimSpace(got) != "\"rule-01\"" {
		t.Fatalf("jq output = %q", got)
	}
	if got := run("--format", "pretty"); !strings.Contains(got, "sourceResults") || !strings.Contains(got, "RAG") {
		t.Fatalf("detailed output lost source metadata: %q", got)
	}
	hits := reply["evidence"].([]any)[:2]
	reply["evidence"] = []any{}
	if got := run("--format", "table"); !strings.Contains(got, "未找到匹配的证据，无法确认") {
		t.Fatalf("empty table = %q", got)
	}

	for _, format := range []string{"json", "table"} {
		got := run("--source", "wiki", "--format", format)
		for _, want := range []string{"不能证明知识不存在", "wiki stat", "ec tree", "--source raw"} {
			if !strings.Contains(got, want) {
				t.Fatalf("empty Wiki %s missing %q: %s", format, want, got)
			}
		}
	}
	if got := run("--source", "raw"); strings.Contains(got, "wiki stat") {
		t.Fatalf("raw search suggested checking Wiki: %s", got)
	}
	originalRoutes := reply["sourceResults"]
	reply["sourceResults"] = []any{map[string]any{"source": "wiki", "status": "complete"}}
	if got := run(); !strings.Contains(got, "wiki stat") || !strings.Contains(got, "no_match") {
		t.Fatalf("empty Wiki route: %s", got)
	}

	reply["sourceResults"] = originalRoutes
	reply["status"] = "partial"
	reply["errors"] = []any{map[string]any{"code": "NOT_FOUND"}}
	partial := func(flags ...string) string {
		t.Helper()
		ctx, store := output.WithResultStore(t.Context())
		var stderr strings.Builder
		text, errCode := contextGuidanceRunRootText(t, ctx, runtime, &stderr,
			append([]string{"search", "--query", question}, flags...)...)
		if code, emitted := output.StoredExitCode(store); errCode != 0 || !emitted || code != 7 || stderr.Len() != 0 {
			t.Fatalf("partial exit %d, emitted %t, command error %d, stderr %q", code, emitted, errCode, stderr.String())
		}
		return text
	}
	if got := partial("--format", "json"); strings.Contains(got, "wiki stat") || !strings.Contains(got, "覆盖不完整") {
		t.Fatalf("partial search mistaken for a complete Wiki miss: %s", got)
	}
	reply["evidence"] = hits
	for _, flag := range []string{"table", "json"} {
		text := partial("--format", flag)
		for _, want := range []string{"紫竹复核岗", "3 个工作日", "咨询指引", "raw1.rule", "ct1:guide", "NOT_FOUND", "检索覆盖不完整"} {
			if !strings.Contains(text, want) {
				t.Fatalf("%s lost %q: %s", flag, want, text)
			}
		}
	}
	help := run("--help")
	_, tail, found := strings.Cut(help, "--jq '")
	filter, _, closed := strings.Cut(tail, "'")
	if !found || !closed || !strings.Contains(help, "范围不完整") {
		t.Fatalf("missing partial recovery in search help: %s", help)
	}
	text := partial("--format", "table", "--jq", filter)
	for _, want := range []string{"partial_failure", "工单复核规则.md", "紫竹复核岗", "3 个工作日", "raw1.rule", "咨询指引", "ct1:guide", "RAG", "NOT_FOUND"} {
		if !strings.Contains(text, want) {
			t.Fatalf("filtered output lost %q: %s", want, text)
		}
	}
}
