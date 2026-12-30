// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package app

import (
	"context"
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/transport"
)

// Compare every original field after checking the additive review separately.
func contextOriginalEvidence(t *testing.T, value any) map[string]any {
	t.Helper()
	data := value.(map[string]any)
	if review, ok := data["evidenceReview"].(map[string]any); ok {
		if review["partial"] != (data["status"] == "partial") {
			t.Fatal(review)
		}
		if review["evidenceState"] == nil || review["coverageState"] == nil {
			t.Fatalf("missing separated evidence/coverage state: %v", review)
		}
	}
	delete(data, "evidenceReview")
	hits, _ := data["evidence"].([]any)
	for _, v := range hits {
		hit := v.(map[string]any)
		if review, ok := hit["evidenceReview"].(map[string]any); ok {
			if review["directText"] != false || review["partial"] != (data["status"] == "partial") || review["coverageState"] == nil {
				t.Fatal(review)
			}
			delete(hit, "evidenceReview")
		}
	}
	return data
}

func TestCrossPlatformCoverageContextEvidenceFlow(t *testing.T) {
	const space = "9c5b6243-2bd3-4588-b98f-125858b2aeed"
	const question = "海棠试点的冲突工单由谁复核，几个工作日内反馈？"
	const clause = "紫竹复核岗，受理后 3 个工作日内反馈。"
	const ref = "raw://" + space + "/rule"
	const wiki = "wiki://" + space + "/summary"
	source, readRef := "wiki", wiki
	reply := map[string]any{}
	calls := 0
	runtime := &contextRuntime{sessionFn: func(_ context.Context, _ string, _ []string) (contextSession, error) {
		return contextSession{invoke: func(_ context.Context, tool string, args map[string]any) (transport.ToolCallResult, error) {
			calls++
			if tool == "search" && (args["query"] != question || args["contextSetIds"].([]string)[0] != space || args["sources"].([]string)[0] != source) {
				t.Fatal(args)
			}
			if tool == "read" && args["readRef"] != readRef {
				t.Fatalf("changed reference: %v", args)
			}
			return contextTestResult(t, reply), nil
		}}, nil
	}}
	run := func(want string, args ...string) map[string]any {
		t.Helper()
		text, exit := contextGuidanceRunRootText(t, t.Context(), runtime, io.Discard, append(args, "--format", "table")...)
		if exit != 0 || !strings.Contains(text, want) {
			t.Fatalf("%v: %d %s", args, exit, text)
		}
		got, exit := contextGuidanceRunRoot(t, runtime, args...)
		if exit != 0 {
			t.Fatal(got)
		}
		t.Logf("%s table: %s\nJSON: %v", args[0], text, got["data"])
		return got["data"].(map[string]any)
	}
	check := func(data map[string]any, kind, coverage string, direct bool) {
		t.Helper()
		review, _ := data["evidenceReview"].(map[string]any)
		if review["type"] != kind || review["coverage"] != coverage || review["directText"] != direct || review["nextStep"] == "" || review["versionBasis"] == nil {
			t.Fatalf("review = %v", review)
		}
	}
	reply = map[string]any{"status": "complete", "items": []any{map[string]any{"entityRef": "entity", "readRef": ref}}}
	check(run("图谱推断", "graph-search", "--context-set", space, "--query", question), "graph", "candidates", false)
	reply = map[string]any{"status": "complete", "edges": []any{}}
	check(run("--source raw", "graph-expand", "--entity-ref", "entity"), "graph", "empty", false)
	reply["nextCursor"] = "more"
	check(run("续页", "graph-expand", "--entity-ref", "entity"), "graph", "more", false)
	reply = map[string]any{"status": "complete", "evidence": []any{map[string]any{"kind": "wiki", "snippet": clause, "readRef": wiki}}}
	summary := run("Wiki 整理", "search", "--context-set", space, "--source", source, "--query", question)
	check(summary, "wiki", "snippet", false)
	summaryFull := run("Wiki 整理", "search", "--context-set", space, "--source", source, "--query", question, "--detail", "full")
	check(summaryFull["evidence"].([]any)[0].(map[string]any), "wiki", "snippet", false)
	reply = map[string]any{"status": "complete", "kind": "wiki", "content": clause, "contentTruncated": true}
	check(run("已截断", "read", "--read-ref", wiki), "wiki", "truncated", false)
	source, readRef = "raw", ref
	reply = map[string]any{"status": "complete", "evidence": []any{}}
	check(run("无法确认", "search", "--context-set", space, "--source", source, "--query", question), "unknown", "empty", false)
	reply = map[string]any{"status": "complete", "evidence": []any{map[string]any{"kind": "raw", "snippet": clause, "readRef": ref}}}
	searchRaw := run("原文命中", "search", "--context-set", space, "--source", "raw", "--query", question)
	check(searchRaw, "raw", "snippet", false)
	hit := searchRaw["evidence"].([]any)[0].(map[string]any)
	searchRawFull := run("原文命中", "search", "--context-set", space, "--source", "raw", "--query", question, "--detail", "full")
	check(searchRawFull["evidence"].([]any)[0].(map[string]any), "raw", "snippet", false)
	loc := map[string]any{"unit": "utf8_byte", "start": 0, "end": len(clause), "totalBytes": len(clause)}
	reply = map[string]any{"status": "complete", "kind": "raw", "content": clause, "hasMore": false, "location": loc}
	read := []string{"read", "--read-ref", hit["readRef"].(string)}
	reply["version"] = "private-digest"
	reply["revision"] = "private-digest"
	body := run("当前已发布", read...)
	check(body, "raw", "full", true)
	if body["content"] != clause || body["version"] != nil || body["revision"] != nil {
		t.Fatal(body)
	}
	reply["compressed"] = true
	check(run("无直接原句", read...), "raw", "fragment", false)
	delete(reply, "compressed")
	loc["totalBytes"] = len(clause) + 3
	check(run("缺失部分无法确认", read...), "raw", "truncated", true)
	reply["hasMore"] = true
	reply["nextReadRef"] = "rc1.next"
	check(run("续读", read...), "raw", "truncated", true)
	readRef = "rc1.next"
	reply = map[string]any{"status": "complete", "kind": "raw", "hasMore": false, "content": "完", "location": map[string]any{"unit": "utf8_byte", "start": len(clause), "end": len(clause) + 3, "totalBytes": len(clause) + 3}}
	check(run("校验续读版本", "read", "--read-ref", readRef), "raw", "fragment", true)
	const shortCursor = "cur1_AbCdEfGhIjKlMnOpQrStUv"
	readRef = shortCursor
	reply = map[string]any{
		"status":   "complete",
		"kind":     "raw",
		"hasMore":  false,
		"content":  "完",
		"version":  "private-digest",
		"revision": "private-digest",
		"location": map[string]any{"unit": "utf8_byte", "start": len(clause), "end": len(clause) + 3, "totalBytes": len(clause) + 3},
	}
	curBody := run("校验续读版本", "read", "--read-ref", shortCursor)
	check(curBody, "raw", "fragment", true)
	curReview := curBody["evidenceReview"].(map[string]any)
	if curReview["versionBasis"] != "continuation" || curBody["version"] != nil || curBody["revision"] != nil {
		t.Fatalf("cur1_ short cursor should set versionBasis=continuation and strip internal digests: %#v", curBody)
	}
	for _, tc := range []struct {
		ref      string
		item     map[string]any
		wantBase string
	}{
		{shortCursor, map[string]any{"kind": "raw", "content": clause}, "continuation"},
		{shortCursor, map[string]any{"kind": "wiki", "content": clause}, "continuation"},
		{"rc1.next", map[string]any{"kind": "raw", "content": clause}, "continuation"},
		{"wc1.next", map[string]any{"kind": "wiki", "content": clause}, "continuation"},
		{"raw1.rule", map[string]any{"kind": "raw", "version": "v1", "content": clause}, "provided"},
		{"cur2_unexpected", map[string]any{"kind": "raw", "content": clause}, "unknown"},
	} {
		got := contextEvidenceReview(contextReadTool, tc.item, tc.ref, false)
		if got["versionBasis"] != tc.wantBase {
			t.Fatalf("ref %q versionBasis = %v, want %q (%#v)", tc.ref, got["versionBasis"], tc.wantBase, got)
		}
	}
	readRef = ref
	legacy := contextEvidenceReview(contextReadTool, map[string]any{"kind": "raw", "version": "v1", "content": clause}, "raw1.rule", false)
	if legacy["versionBasis"] != "provided" || legacy["coverage"] != "fragment" {
		t.Fatal(legacy)
	}
	for code, hint := range map[string]string{"REF_EXPIRED": "原授权范围", "VERSION_MISMATCH": "重新读取", "NOT_FOUND_OR_FORBIDDEN": "来源不可用或无权，无法确认", "PERMISSION_DENIED": "权限不足"} {
		reply = map[string]any{"status": "error", "errors": []any{map[string]any{"code": code, "message": "sensitive-detail"}}}
		before := calls
		result, exit := contextGuidanceRunRoot(t, runtime, read...)
		info := result["error"].(map[string]any)
		if code == "NOT_FOUND_OR_FORBIDDEN" && strings.Contains(fmt.Sprint(result), "sensitive-detail") {
			t.Fatal("ambiguous error exposed source details")
		}
		if exit == 0 || calls != before+1 || info["upstream_code"] != code || !strings.Contains(stringMapValue(info, "hint"), hint) {
			t.Fatalf("%s: %v", code, result)
		}
	}
}
