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
			if tc.outcome == "success" {
				if !reflect.DeepEqual(contextOriginalEvidence(t, got["data"]), tc.reply) {
					t.Fatalf("business payload = %#v; want %#v", got["data"], tc.reply)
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
			if path == "ec search" {
				params := leaf["parameters"].(map[string]any)
				if params["contract-version"] != nil || params["output-contract"] != nil {
					t.Fatalf("ec search schema must not expose protocol selection flags: %v", params)
				}
			}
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
	wantFull := map[string]any{"status": "complete", "evidence": reply["evidence"], "sourceResults": []any{map[string]any{"engine": "RAG", "status": "complete"}}}
	if err := json.Unmarshal([]byte(run("--detail", "full")), &envelope); err != nil || !reflect.DeepEqual(contextOriginalEvidence(t, envelope["data"]), wantFull) {
		t.Fatalf("full JSON payload = %#v, err = %v; want %#v", envelope["data"], err, wantFull)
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
	if got := partial("--format", "json"); strings.Contains(got, "wiki stat") || !strings.Contains(got, "覆盖不完整且未命中") {
		t.Fatalf("partial search mistaken for a complete Wiki miss: %s", got)
	}
	reply["evidence"] = hits
	for _, flag := range []string{"table", "json"} {
		text := partial("--format", flag)
		wantList := []string{"紫竹复核岗", "3 个工作日", "咨询指引", "raw1.rule", "ct1:guide", "NOT_FOUND", "sourceResults"}
		if flag == "json" {
			wantList = append(wantList, "partial_failure")
		}
		for _, want := range wantList {
			if !strings.Contains(text, want) {
				t.Fatalf("%s lost %q: %s", flag, want, text)
			}
		}
	}
	help := run("--help")
	_, tail, found := strings.Cut(help, "--jq '")
	filter, _, closed := strings.Cut(tail, "'")
	if !found || !closed || !strings.Contains(help, "partial_failure") || strings.Contains(help, "contract-version") {
		t.Fatalf("unexpected search help jq/contract guidance: %s", help)
	}
	text := partial("--format", "table", "--jq", filter)
	for _, want := range []string{"partial_failure", "partial", "工单复核规则.md", "紫竹复核岗", "3 个工作日", "raw1.rule", "咨询指引", "ct1:guide", "RAG", "NOT_FOUND"} {
		if !strings.Contains(text, want) {
			t.Fatalf("filtered output lost %q: %s", want, text)
		}
	}
}

func TestCrossPlatformCoverageContextReadSearchTreeHelpSchemaAndShortCursorContract(t *testing.T) {
	root := newECTrialTestRoot()

	// 1) ec read summary, help modes, data_schema descriptions, and cur1_ short cursor contract.
	readLeaf := executeSchemaQueryWithRoot(t, root, "--cli-path", "ec read", "--compact")
	readHelp := executeHelpOutputWithRoot(t, newECTrialTestRoot(), "ec", "read", "--help")
	if strings.Contains(readHelp, "读取 Wiki 页面或编辑任务结果") {
		t.Fatalf("ec read help still contains stale short summary:\n%s", readHelp)
	}
	readCmd, _, err := root.Find([]string{"ec", "read"})
	if err != nil {
		t.Fatalf("find ec read: %v", err)
	}
	for _, want := range []string{"readRef", "原文", "Wiki", "续读", "页面 ID"} {
		if !strings.Contains(readCmd.Short, want) {
			t.Fatalf("ec read Short missing %q: %q", want, readCmd.Short)
		}
	}
	for _, flagName := range []string{"context-set", "page-id", "version-token", "view", "max-content-length", "task-id"} {
		flag := readCmd.Flags().Lookup(flagName)
		if flag == nil || !strings.Contains(flag.Usage, "互斥") || !strings.Contains(flag.Usage, "--read-ref") {
			t.Fatalf("ec read --%s usage should explicitly declare mutual exclusion with --read-ref: %v", flagName, flag)
		}
	}
	for _, want := range []string{"cur1_", "5 分钟", "REF_EXPIRED", "rc1.", "wc1.", "仅限 ec read 续读"} {
		if !strings.Contains(readHelp, want) {
			t.Fatalf("ec read help missing %q:\n%s", want, readHelp)
		}
	}
	readResult := readLeaf["result"].(map[string]any)
	readProps := readResult["data_schema"].(map[string]any)["properties"].(map[string]any)
	for _, field := range []string{"title", "kind", "content", "location", "appliedMaxBytes", "version", "pageType", "path", "resourceId", "fileType"} {
		prop, _ := readProps[field].(map[string]any)
		desc := stringMapValue(prop, "description")
		if desc == "" || desc == "回读业务结果" {
			t.Fatalf("ec read data_schema.%s has empty or placeholder description: %q", field, desc)
		}
	}
	nextReadDesc := stringMapValue(readProps["nextReadRef"].(map[string]any), "description")
	if !strings.Contains(nextReadDesc, "cur1_") || !strings.Contains(nextReadDesc, "5 分钟") {
		t.Fatalf("ec read nextReadRef schema missing cur1_ TTL contract: %q", nextReadDesc)
	}

	// 2) ec search / graph-search / graph-expand deduplicated When to use, flags, examples, and cur1_.
	for _, tc := range []struct {
		args        []string
		longUnique  string
		useWhenText string
	}{
		{[]string{"ec", "search", "--help"}, "完全成功（success，退出码 0）", "根据自然语言问题在知识空间中检索原文与 Wiki 证据时"},
		{[]string{"ec", "graph-search", "--help"}, "先用 ec item status --scope space --algorithm-id graph", "在已发布知识图谱中按自然语言检索实体与关系时"},
		{[]string{"ec", "graph-expand", "--help"}, "用 jq 提取时可加 -r 取得纯字符串", "已有图谱实体 entityRef，需要分页展开其一跳关联关系时"},
	} {
		help := executeHelpOutputWithRoot(t, newECTrialTestRoot(), tc.args...)
		if !strings.Contains(help, tc.useWhenText) {
			t.Fatalf("%v missing concise When to use %q:\n%s", tc.args, tc.useWhenText, help)
		}
		if strings.Count(help, tc.longUnique) != 1 {
			t.Fatalf("%v duplicated guidance %q (%d times):\n%s", tc.args, tc.longUnique, strings.Count(help, tc.longUnique), help)
		}
	}
	searchHelp := executeHelpOutputWithRoot(t, newECTrialTestRoot(), "ec", "search", "--help")
	for _, want := range []string{
		"自然语言检索问题（必填）",
		"改写或拆分后的检索词",
		"省略时默认按空间可用能力同时查询",
		"dws ec search --query '发布窗口和放行条件是什么？'",
		"dws ec search --context-set <空间ID> --source wiki --query '发布窗口和放行条件是什么？'",
	} {
		if !strings.Contains(searchHelp, want) {
			t.Fatalf("ec search help missing %q:\n%s", want, searchHelp)
		}
	}
	if strings.Contains(searchHelp, "dws ec search --query '发布窗口和放行条件是什么？' --source raw") {
		t.Fatalf("ec search help still biases default example to --source raw:\n%s", searchHelp)
	}

	// 3) ec tree & ec graph-expand cur1_ short cursor contract in help and schema.
	for _, path := range []string{"ec tree", "ec graph-expand"} {
		help := executeHelpOutputWithRoot(t, newECTrialTestRoot(), append(strings.Fields(path), "--help")...)
		for _, want := range []string{"cur1_", "5 分钟", "REF_EXPIRED"} {
			if !strings.Contains(help, want) {
				t.Fatalf("%s help missing %q:\n%s", path, want, help)
			}
		}
		leaf := executeSchemaQueryWithRoot(t, newECTrialTestRoot(), "--cli-path", path, "--compact")
		props := leaf["result"].(map[string]any)["data_schema"].(map[string]any)["properties"].(map[string]any)
		nextDesc := stringMapValue(props["nextCursor"].(map[string]any), "description")
		if !strings.Contains(nextDesc, "cur1_") || !strings.Contains(nextDesc, "5 分钟") {
			t.Fatalf("%s nextCursor schema missing cur1_ TTL contract: %q", path, nextDesc)
		}
	}

	// 4) Built-in retrieval SPEC syncs cur1_ short cursor, 5 min TTL, REF_EXPIRED, and rc1./wc1. compat.
	specOut, exit := contextGuidanceRunRoot(t, &contextRuntime{}, "spec", "read", "--id", "knowledge-retrieval")
	if exit != 0 {
		t.Fatalf("spec read exit=%d %v", exit, specOut)
	}
	specContent := stringMapValue(specOut["data"].(map[string]any), "specMarkdown")
	for _, want := range []string{"cur1_", "5 分钟", "REF_EXPIRED", "不可跨工具混用", "rc1.", "wc1."} {
		if !strings.Contains(specContent, want) {
			t.Fatalf("knowledge-retrieval SPEC missing %q", want)
		}
	}
}
