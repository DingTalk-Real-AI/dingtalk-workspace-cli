// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package app

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"reflect"
	"strings"
	"testing"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/transport"
	"github.com/spf13/cobra"
)

func TestCrossPlatformCoverageContextReadLiteralMatchAndIntegrity(t *testing.T) {
	const space = "9c5b6243-2bd3-4588-b98f-125858b2aeed"
	const rawRef = "raw://" + space + "/release-checklist"

	// Cross-domain unseen sample with CRLF, inline spaces/tabs, regex metacharacters, and multi-hit lines.
	doc := "  Header [v2.1]*\r\n" +
		"\tStep 1:  confirm gate (a+b)$ ready  \r\n" +
		"Step 2: deploy canary\n" +
		"\tStep 3:  confirm gate (a+b)$ twice confirm gate (a+b)$\n" +
		"Tail line without newline"

	var lastTool string
	var lastArgs map[string]any
	reply := map[string]any{}
	runtime := &contextRuntime{sessionFn: func(_ context.Context, _ string, _ []string) (contextSession, error) {
		return contextSession{invoke: func(_ context.Context, tool string, args map[string]any) (transport.ToolCallResult, error) {
			lastTool = tool
			lastArgs = args
			return contextTestResult(t, reply), nil
		}}, nil
	}}

	t.Run("full doc literal match preserves newlines, spaces, regex chars, and shrinks payload", func(t *testing.T) {
		reply = map[string]any{
			"status":          "complete",
			"kind":            "raw",
			"title":           "Release Checklist.md",
			"contextSetId":    space,
			"path":            "ops/release-checklist.md",
			"content":         doc,
			"hasMore":         false,
			"nextReadRef":     nil,
			"appliedMaxBytes": 32768,
			"version":         "internal-sha-must-strip",
			"revision":        "internal-rev-must-strip",
			"fileType":        "md",
			"sources":         []any{map[string]any{"sourceId": "src-1", "title": "Release Checklist.md"}},
			"location":        map[string]any{"unit": "utf8_byte", "start": 0, "end": len(doc), "totalBytes": len(doc)},
		}
		got, exit := contextGuidanceRunRoot(t, runtime, "read", "--read-ref", rawRef, "--match", "confirm gate (a+b)$", "--context-lines", "1")
		if exit != 0 || got["outcome"] != "success" {
			t.Fatalf("unexpected outcome: %v (exit %d)", got, exit)
		}
		// Local match/context-lines/detail must never leak to upstream MCP args.
		wantReq := map[string]any{"readRef": rawRef, "maxBytes": 32768}
		if lastTool != contextReadTool || !reflect.DeepEqual(lastArgs, wantReq) {
			t.Fatalf("upstream args leaked local flags: %s %#v", lastTool, lastArgs)
		}
		data := got["data"].(map[string]any)
		if data["content"] != nil || data["sources"] != nil || data["version"] != nil || data["revision"] != nil || data["appliedMaxBytes"] != nil {
			t.Fatalf("simple match mode leaked full content or metadata: %#v", data)
		}
		review := data["evidenceReview"].(map[string]any)
		if review["evidenceState"] != "direct_text" || review["coverageState"] != "complete" || review["directText"] != true || review["versionBasis"] != "latest_published" {
			t.Fatalf("review = %#v", review)
		}
		matchInfo := data["match"].(map[string]any)
		if matchInfo["matchCount"] != float64(2) || matchInfo["totalOccurrences"] != float64(3) || matchInfo["searchedScope"] != "full" || matchInfo["scopeComplete"] != true || matchInfo["lineNumberBasis"] != "document" {
			t.Fatalf("matchInfo = %#v", matchInfo)
		}
		matches := data["matches"].([]any)
		first := matches[0].(map[string]any)
		if first["line"] != float64(2) || first["lineIntegrity"] != "complete_line" || first["completeLine"] != true || first["occurrences"] != float64(1) {
			t.Fatalf("first match = %#v", first)
		}
		if first["text"] != "\tStep 1:  confirm gate (a+b)$ ready  " {
			t.Fatalf("inline whitespace altered: %q", first["text"])
		}
		wantExcerpt := "  Header [v2.1]*\r\n\tStep 1:  confirm gate (a+b)$ ready  \r\nStep 2: deploy canary"
		if first["excerpt"] != wantExcerpt {
			t.Fatalf("excerpt did not preserve CRLF/spaces: %q != %q", first["excerpt"], wantExcerpt)
		}
		second := matches[1].(map[string]any)
		if second["line"] != float64(4) || second["occurrences"] != float64(2) {
			t.Fatalf("second match = %#v", second)
		}

		// --detail full preserves full content & original metadata while still stripping internal version/revision.
		fullGot, exit := contextGuidanceRunRoot(t, runtime, "read", "--read-ref", rawRef, "--match", "confirm gate (a+b)$", "--context-lines", "1", "--detail", "full")
		if exit != 0 {
			t.Fatalf("full exit = %d", exit)
		}
		fullData := fullGot["data"].(map[string]any)
		if fullData["content"] != doc || fullData["sources"] == nil || fullData["appliedMaxBytes"] == nil || fullData["version"] != nil || fullData["revision"] != nil {
			t.Fatalf("full match mode contract broken: %#v", fullData)
		}
		simpleBytes, _ := json.Marshal(got)
		fullBytes, _ := json.Marshal(fullGot)
		if len(simpleBytes) >= len(fullBytes) {
			t.Fatalf("expected simple (%d) < full (%d)", len(simpleBytes), len(fullBytes))
		}

		// Table rendering for --match shows integrity, line numbers, and matched text.
		tableText, exit := contextGuidanceRunRootText(t, t.Context(), runtime, io.Discard, "read", "--read-ref", rawRef, "--match", "confirm gate (a+b)$", "--context-lines", "1", "--format", "table")
		if exit != 0 {
			t.Fatalf("table exit %d: %s", exit, tableText)
		}
		for _, want := range []string{"字面定位", "命中 2 处", "全文", "L2 (整行)", "L4 (整行)", "confirm gate (a+b)$"} {
			if !strings.Contains(tableText, want) {
				t.Fatalf("match table missing %q:\n%s", want, tableText)
			}
		}
	})

	t.Run("cross-chunk fragments and miss only within read range", func(t *testing.T) {
		chunk := "frag-start token\ncomplete middle token\nfrag-end token"
		reply = map[string]any{
			"status":      "complete",
			"kind":        "raw",
			"title":       "Quarterly Ledger.txt",
			"content":     chunk,
			"hasMore":     true,
			"nextReadRef": "rc1.chunk2",
			"location":    map[string]any{"unit": "utf8_byte", "start": 100, "end": 100 + len(chunk), "totalBytes": 500},
		}
		got, exit := contextGuidanceRunRoot(t, runtime, "read", "--read-ref", "rc1.chunk1", "--match", "token")
		if exit != 0 {
			t.Fatalf("exit %d: %v", exit, got)
		}
		data := got["data"].(map[string]any)
		if data["nextReadRef"] != "rc1.chunk2" || data["hasMore"] != true {
			t.Fatalf("lost continuation ref: %#v", data)
		}
		matches := data["matches"].([]any)
		if matches[0].(map[string]any)["lineIntegrity"] != "leading_fragment" ||
			matches[1].(map[string]any)["lineIntegrity"] != "complete_line" ||
			matches[2].(map[string]any)["lineIntegrity"] != "trailing_fragment" {
			t.Fatalf("wrong fragment classification: %#v", matches)
		}
		review := data["evidenceReview"].(map[string]any)
		if review["evidenceState"] != "direct_text" || review["coverageState"] != "truncated" || !strings.Contains(review["nextStep"].(string), "跨段残片") {
			t.Fatalf("review = %#v", review)
		}

		// Single-line cross-chunk fragment (neither start nor end complete).
		reply["content"] = "middle-only-token"
		gotSingle, _ := contextGuidanceRunRoot(t, runtime, "read", "--read-ref", "rc1.chunk1", "--match", "token")
		singleMatch := gotSingle["data"].(map[string]any)["matches"].([]any)[0].(map[string]any)
		if singleMatch["lineIntegrity"] != "cross_chunk_fragment" || singleMatch["completeLine"] != false {
			t.Fatalf("expected cross_chunk_fragment: %#v", singleMatch)
		}

		// Miss in truncated chunk explicitly scopes miss to read_range_only and points to nextReadRef.
		gotMiss, exit := contextGuidanceRunRoot(t, runtime, "read", "--read-ref", "rc1.chunk1", "--match", "not-in-chunk")
		if exit != 0 {
			t.Fatalf("miss exit %d: %v", exit, gotMiss)
		}
		missData := gotMiss["data"].(map[string]any)
		missReview := missData["evidenceReview"].(map[string]any)
		missInfo := missData["match"].(map[string]any)
		if missReview["evidenceState"] != "no_match" || missReview["coverageState"] != "truncated" || missReview["reason"] != "no_match_in_read_range" ||
			missInfo["searchedScope"] != "read_range_only" || missInfo["scopeComplete"] != false || !strings.Contains(missReview["nextStep"].(string), "nextReadRef") {
			t.Fatalf("truncated miss contract wrong: review=%#v match=%#v", missReview, missInfo)
		}

		// Miss in full doc marks scopeComplete=true and reason=no_match.
		fullReply := "alpha\nbeta\n"
		reply = map[string]any{
			"status":   "complete",
			"kind":     "raw",
			"content":  fullReply,
			"hasMore":  false,
			"location": map[string]any{"unit": "utf8_byte", "start": 0, "end": len(fullReply), "totalBytes": len(fullReply)},
		}
		gotFullMiss, _ := contextGuidanceRunRoot(t, runtime, "read", "--read-ref", rawRef, "--match", "gamma")
		fullMissReview := gotFullMiss["data"].(map[string]any)["evidenceReview"].(map[string]any)
		if fullMissReview["evidenceState"] != "no_match" || fullMissReview["coverageState"] != "complete" || fullMissReview["reason"] != "no_match" {
			t.Fatalf("full miss review = %#v", fullMissReview)
		}
	})

	t.Run("multiline pattern and match cap", func(t *testing.T) {
		var sb strings.Builder
		for i := 1; i <= 60; i++ {
			fmt.Fprintf(&sb, "row-%02d item\n", i)
		}
		big := sb.String()
		reply = map[string]any{
			"status":   "complete",
			"kind":     "raw",
			"content":  big,
			"hasMore":  false,
			"location": map[string]any{"unit": "utf8_byte", "start": 0, "end": len(big), "totalBytes": len(big)},
		}
		got, _ := contextGuidanceRunRoot(t, runtime, "read", "--read-ref", rawRef, "--match", "item")
		matchInfo := got["data"].(map[string]any)["match"].(map[string]any)
		if matchInfo["matchCount"] != float64(contextReadMatchMaxResults) || matchInfo["totalMatchLines"] != float64(60) || matchInfo["matchesTruncated"] != true {
			t.Fatalf("match cap broken: %#v", matchInfo)
		}
		multiGot, _ := contextGuidanceRunRoot(t, runtime, "read", "--read-ref", rawRef, "--match", "row-02 item\nrow-03 item")
		multiMatch := multiGot["data"].(map[string]any)["matches"].([]any)[0].(map[string]any)
		if multiMatch["line"] != float64(2) || multiMatch["endLine"] != float64(3) {
			t.Fatalf("multiline match = %#v", multiMatch)
		}
	})

	t.Run("validation errors and dry-run isolation", func(t *testing.T) {
		for _, args := range [][]string{
			{"read", "--read-ref", rawRef, "--match", ""},
			{"read", "--read-ref", rawRef, "--match", strings.Repeat("a", contextReadMatchMaxBytes+1)},
			{"read", "--read-ref", rawRef, "--context-lines", "2"},
			{"read", "--read-ref", rawRef, "--match", "x", "--context-lines", "-1"},
			{"read", "--read-ref", rawRef, "--match", "x", "--context-lines", "21"},
			{"read", "--context-set", space, "--page-id", "p1", "--match", "x"},
			{"read", "--context-set", space, "--page-id", "p1", "--detail", "full"},
			{"read", "--read-ref", rawRef, "--detail", "invalid"},
			{"search", "--query", "q", "--detail", "invalid"},
		} {
			got, exit := contextGuidanceRunRoot(t, runtime, args...)
			if exit != 3 || got["outcome"] != "failure" {
				t.Fatalf("expected validation error (exit 3) for %v, got exit=%d %v", args, exit, got)
			}
		}
		dryGot, exit := contextGuidanceRunRoot(t, runtime, "read", "--read-ref", rawRef, "--match", "foo", "--context-lines", "2", "--detail", "full", "--dry-run")
		if exit != 0 {
			t.Fatalf("dry-run exit %d: %v", exit, dryGot)
		}
		req := dryGot["data"].(map[string]any)["request"].(map[string]any)
		if !reflect.DeepEqual(req, map[string]any{"readRef": rawRef, "maxBytes": float64(32768)}) {
			t.Fatalf("dry-run leaked local flags: %#v", req)
		}
	})
}

func TestCrossPlatformCoverageContextSearchLosslessJSON(t *testing.T) {
	const ref = "wiki://11111111-1111-1111-1111-111111111111/p/pid_a"
	snippet := strings.Repeat("保留  空格、换行\n和 \"引用\" 🧭\t", 300) + "末尾证据"
	reply := map[string]any{
		"status": "complete",
		"evidence": []any{
			map[string]any{"kind": "wiki", "title": "一", "snippet": snippet, "readRef": ref},
			map[string]any{"kind": "wiki", "title": "二", "snippet": snippet, "readRef": ref + "2"},
		},
	}
	runtime := &contextRuntime{sessionFn: func(_ context.Context, _ string, _ []string) (contextSession, error) {
		return contextSession{invoke: func(context.Context, string, map[string]any) (transport.ToolCallResult, error) {
			return contextTestResult(t, reply), nil
		}}, nil
	}}
	run := func(flags ...string) string {
		t.Helper()
		text, exit := contextGuidanceRunRootText(t, t.Context(), runtime, io.Discard,
			append([]string{"search", "--query", "末尾证据"}, flags...)...)
		if exit != 0 {
			t.Fatalf("exit %d", exit)
		}
		return text
	}
	got := run()
	if strings.Count(got, "\n") != 1 || !strings.HasSuffix(got, "\n") {
		t.Fatal("expected one line with trailing newline")
	}
	var env map[string]any
	if err := json.Unmarshal([]byte(got), &env); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(env["data"].(map[string]any)["evidence"], reply["evidence"]) {
		t.Fatal("compact output changed the ordered hits, references or snippet text")
	}
	if text := run("--detail", "full"); !strings.Contains(text, "\n  \"data\"") {
		t.Fatal("full mode lost the original JSON formatting")
	}
	if text := run("--jq", ".data.evidence[].title"); text != "\"一\"\n\"二\"\n" {
		t.Fatalf("unexpected jq stream: %q", text)
	}
}

func TestCrossPlatformCoverageContextSearchStatus(t *testing.T) {
	for _, tc := range []struct {
		name      string
		status    string
		hits      []any
		sources   []any
		errs      []any
		wantExit  int
		wantOut   string
		wantError bool
	}{
		{
			name:     "partial with raw hit and wiki RECALL_UNAVAILABLE",
			status:   "partial",
			hits:     []any{map[string]any{"kind": "raw", "snippet": "partial is part of the original text", "readRef": "raw1.rule"}},
			sources:  []any{map[string]any{"source": "raw", "status": "complete"}, map[string]any{"source": "wiki", "status": "error", "reason": "RECALL_UNAVAILABLE"}},
			errs:     []any{map[string]any{"code": "RECALL_UNAVAILABLE", "source": "wiki", "message": "wiki recall unavailable"}},
			wantExit: 7,
			wantOut:  "partial_failure",
		},
		{
			name:     "partial with wiki hit and raw RECALL_UNAVAILABLE",
			status:   "partial",
			hits:     []any{map[string]any{"kind": "wiki", "snippet": "wiki hit original text", "readRef": "wiki://space-a/p/pid_1"}},
			sources:  []any{map[string]any{"source": "wiki", "status": "complete"}, map[string]any{"source": "raw", "status": "error", "reason": "RECALL_UNAVAILABLE"}},
			errs:     []any{map[string]any{"code": "RECALL_UNAVAILABLE", "source": "raw", "message": "raw recall unavailable"}},
			wantExit: 7,
			wantOut:  "partial_failure",
		},
		{
			name:      "partial zero hits with RECALL_UNAVAILABLE",
			status:    "partial",
			hits:      []any{},
			sources:   []any{map[string]any{"source": "wiki", "status": "partial", "reason": "RECALL_UNAVAILABLE"}},
			wantExit:  1,
			wantOut:   "failure",
			wantError: true,
		},
		{
			name:      "error zero hits with RECALL_UNAVAILABLE",
			status:    "error",
			hits:      []any{},
			sources:   []any{map[string]any{"source": "wiki", "status": "error", "reason": "RECALL_UNAVAILABLE"}},
			wantExit:  1,
			wantOut:   "failure",
			wantError: true,
		},
		{
			name:     "complete all sources success",
			status:   "complete",
			hits:     []any{map[string]any{"kind": "raw", "snippet": "all sources ok", "readRef": "raw://space-a/doc-ok"}},
			sources:  []any{map[string]any{"source": "raw", "status": "complete"}, map[string]any{"source": "wiki", "status": "complete"}},
			wantExit: 0,
			wantOut:  "success",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reply := map[string]any{"status": tc.status, "evidence": tc.hits, "sourceResults": tc.sources}
			if len(tc.errs) > 0 {
				reply["errors"] = tc.errs
			}
			runtime := &contextRuntime{sessionFn: func(context.Context, string, []string) (contextSession, error) {
				return contextSession{invoke: func(context.Context, string, map[string]any) (transport.ToolCallResult, error) {
					return contextTestResult(t, reply), nil
				}}, nil
			}}
			for _, detail := range []string{"", "simple", "full"} {
				args := []string{"search", "--query", "query"}
				if detail != "" {
					args = append(args, "--detail", detail)
				}
				ctx, store := output.WithResultStore(t.Context())
				got, errExit := contextGuidanceRunRootWithIO(t, ctx, runtime, io.Discard, args...)
				raw, _ := json.Marshal(got)
				actualExit := errExit
				if code, emitted := output.StoredExitCode(store); emitted {
					actualExit = code
				}
				if actualExit != tc.wantExit || got["outcome"] != tc.wantOut {
					t.Fatalf("detail=%q exit=%d want=%d outcome=%v want=%s response=%s", detail, actualExit, tc.wantExit, got["outcome"], tc.wantOut, raw)
				}
				switch tc.wantOut {
				case "partial_failure":
					succeeded := got["data"].(map[string]any)["succeeded"].([]any)
					res := succeeded[0].(map[string]any)["result"].(map[string]any)
					hit := res["evidence"].([]any)[0].(map[string]any)
					review := res["evidenceReview"].(map[string]any)
					wantHit := tc.hits[0].(map[string]any)
					if res["status"] != "partial" || hit["snippet"] != wantHit["snippet"] || hit["readRef"] != wantHit["readRef"] ||
						review["coverageState"] != "partial" || review["partial"] != true {
						t.Fatalf("detail=%q unexpected partial payload: %#v", detail, res)
					}
					// Suppress RECALL_UNAVAILABLE blind-retry guidance in evidenceReview when usable hits exist.
					if review["recoveryCategory"] != nil || review["recoveryAction"] != nil {
						t.Fatalf("detail=%q evidenceReview should suppress RECALL_UNAVAILABLE retry hints when hits exist: %#v", detail, review)
					}
					// Preserve truthful per-source failure status/reason and errors in BOTH simple and full machine JSON.
					srcList := res["sourceResults"].([]any)
					if len(srcList) != 2 {
						t.Fatalf("detail=%q expected 2 sourceResults, got %#v", detail, srcList)
					}
					failedSrc := srcList[1].(map[string]any)
					wantFailedSrc := tc.sources[1].(map[string]any)
					if failedSrc["source"] != wantFailedSrc["source"] || failedSrc["status"] != "error" || failedSrc["reason"] != "RECALL_UNAVAILABLE" {
						t.Fatalf("detail=%q lost per-source failure diagnostics: got %#v want %#v", detail, failedSrc, wantFailedSrc)
					}
					errList := res["errors"].([]any)
					if len(errList) != 1 || errList[0].(map[string]any)["code"] != "RECALL_UNAVAILABLE" || errList[0].(map[string]any)["source"] != wantFailedSrc["source"] {
						t.Fatalf("detail=%q lost errors diagnostics: %#v", detail, errList)
					}
				case "failure":
					errObj := got["error"].(map[string]any)
					details := errObj["details"].(map[string]any)
					if errObj["upstream_code"] != "RECALL_UNAVAILABLE" || details["recoveryCategory"] != "not_ready_or_unavailable" || details["recoveryAction"] != "wait_for_condition" {
						t.Fatalf("detail=%q zero-hit RECALL_UNAVAILABLE diagnostics lost: %#v", detail, errObj)
					}
				case "success":
					data := got["data"].(map[string]any)
					ev := data["evidence"].([]any)
					if len(ev) != 1 || ev[0].(map[string]any)["snippet"] != "all sources ok" || ev[0].(map[string]any)["readRef"] != "raw://space-a/doc-ok" {
						t.Fatalf("detail=%q unexpected complete payload: %#v", detail, data)
					}
				}
			}
		})
	}
}

func TestCrossPlatformCoverageContextSearchRecallWarning(t *testing.T) {
	const code = "RECALL_UNAVAILABLE"
	hits := []any{map[string]any{"kind": "raw", "title": "制度原文", "readRef": "raw1.rule", "snippet": "完整证据"}}
	reply := map[string]any{
		"status": "partial", "evidence": hits, "reason": code,
		"errors": []any{map[string]any{"code": code, "source": "wiki", "message": "召回暂不可用"}},
		"sourceResults": []any{
			map[string]any{"source": "raw", "status": "complete"},
			map[string]any{"source": "wiki", "status": "error", "reason": code},
		},
	}
	runtime := &contextRuntime{sessionFn: func(context.Context, string, []string) (contextSession, error) {
		return contextSession{invoke: func(context.Context, string, map[string]any) (transport.ToolCallResult, error) {
			return contextTestResult(t, reply), nil
		}}, nil
	}}

	// 1) Machine JSON in default simple and full keeps truthful sourceResults/errors,
	// while evidenceReview suppresses RECALL_UNAVAILABLE blind-retry hints when hits exist.
	for _, detail := range []string{"simple", "full"} {
		ctx, store := output.WithResultStore(t.Context())
		got, errExit := contextGuidanceRunRootWithIO(t, ctx, runtime, io.Discard, "search", "--query", "证据", "--detail", detail)
		if exitCode, ok := output.StoredExitCode(store); !ok || exitCode != 7 || errExit != 0 || got["outcome"] != "partial_failure" {
			t.Fatalf("detail=%s expected partial_failure exit 7: code=%d ok=%v errExit=%d body=%#v", detail, exitCode, ok, errExit, got)
		}
		res := got["data"].(map[string]any)["succeeded"].([]any)[0].(map[string]any)["result"].(map[string]any)
		review := res["evidenceReview"].(map[string]any)
		if review["recoveryCategory"] != nil || review["recoveryAction"] != nil {
			t.Fatalf("detail=%s evidenceReview should suppress RECALL_UNAVAILABLE recovery hint: %#v", detail, review)
		}
		src := res["sourceResults"].([]any)[1].(map[string]any)
		if src["source"] != "wiki" || src["status"] != "error" || src["reason"] != code {
			t.Fatalf("detail=%s must keep wiki failure status and reason: %#v", detail, src)
		}
		if res["reason"] != code || res["evidence"].([]any)[0].(map[string]any)["snippet"] != "完整证据" {
			t.Fatalf("detail=%s altered top reason or snippet: %#v", detail, res)
		}
	}

	// 2) Human table view suppresses RECALL_UNAVAILABLE alert when hits exist,
	// while still surfacing any other non-RECALL_UNAVAILABLE failure code (e.g., PERMISSION_DENIED).
	reply["status"] = "complete"
	tableText, exit := contextGuidanceRunRootText(t, t.Context(), runtime, io.Discard, "search", "--query", "证据", "--format", "table")
	if exit != 0 || strings.Contains(tableText, code) || !strings.Contains(tableText, "完整证据") || !strings.Contains(tableText, "raw1.rule") {
		t.Fatalf("human table with hits should suppress RECALL_UNAVAILABLE alert: exit=%d text=%s", exit, tableText)
	}
	reply["status"] = "partial"
	reply["errors"] = append(reply["errors"].([]any), map[string]any{"code": "PERMISSION_DENIED", "traceId": "tr-auth"})
	ctxPerm, storePerm := output.WithResultStore(t.Context())
	permGot, permErrExit := contextGuidanceRunRootWithIO(t, ctxPerm, runtime, io.Discard, "search", "--query", "证据")
	if exitCode, ok := output.StoredExitCode(storePerm); !ok || exitCode != 7 || permErrExit != 0 {
		t.Fatalf("mixed PERMISSION_DENIED partial failed: code=%d ok=%v err=%d", exitCode, ok, permErrExit)
	}
	permRes := permGot["data"].(map[string]any)["succeeded"].([]any)[0].(map[string]any)["result"].(map[string]any)
	permReview := permRes["evidenceReview"].(map[string]any)
	if permReview["recoveryCategory"] != "permission_restricted" || permReview["recoveryAction"] != "stop" {
		t.Fatalf("secondary PERMISSION_DENIED should still drive evidenceReview: %#v", permReview)
	}
	var tableBuf bytes.Buffer
	if err := renderContextSearchTable(&tableBuf, permRes); err != nil || !strings.Contains(tableBuf.String(), "来源提示 PERMISSION_DENIED") || strings.Contains(tableBuf.String(), "来源提示 RECALL_UNAVAILABLE") {
		t.Fatalf("human table should show PERMISSION_DENIED instead of RECALL_UNAVAILABLE: err=%v out=%s", err, tableBuf.String())
	}

	// 3) Zero hits with one complete source + one RECALL_UNAVAILABLE keeps partial_failure (exit 7)
	// and surfaces RECALL_UNAVAILABLE recovery guidance in evidenceReview (not suppressed at 0 hits).
	reply["errors"] = []any{map[string]any{"code": code, "source": "wiki", "message": "召回暂不可用"}}
	reply["evidence"] = []any{}
	for _, detail := range []string{"simple", "full"} {
		ctxZ, storeZ := output.WithResultStore(t.Context())
		zeroGot, zeroErrExit := contextGuidanceRunRootWithIO(t, ctxZ, runtime, io.Discard, "search", "--query", "证据", "--detail", detail)
		if exitCode, ok := output.StoredExitCode(storeZ); !ok || exitCode != 7 || zeroErrExit != 0 || zeroGot["outcome"] != "partial_failure" {
			t.Fatalf("detail=%s zero-hit mixed partial expected exit 7: code=%d ok=%v err=%d body=%#v", detail, exitCode, ok, zeroErrExit, zeroGot)
		}
		zReview := zeroGot["data"].(map[string]any)["succeeded"].([]any)[0].(map[string]any)["result"].(map[string]any)["evidenceReview"].(map[string]any)
		if zReview["recoveryCategory"] != "not_ready_or_unavailable" || zReview["recoveryAction"] != "wait_for_condition" {
			t.Fatalf("detail=%s zero-hit partial must not suppress RECALL_UNAVAILABLE recovery hint: %#v", detail, zReview)
		}
	}

	// 4) Zero hits with no complete source fails with exit 1 and RECALL_UNAVAILABLE in both simple and full.
	reply["sourceResults"] = []any{map[string]any{"source": "wiki", "status": "error", "reason": code}}
	for _, detail := range []string{"simple", "full"} {
		zeroGot, zeroExit := contextGuidanceRunRoot(t, runtime, "search", "--query", "证据", "--detail", detail)
		if zeroExit != 1 || zeroGot["outcome"] != "failure" || zeroGot["error"].(map[string]any)["upstream_code"] != code {
			t.Fatalf("detail=%s zero-hit RECALL_UNAVAILABLE should fail: exit=%d body=%#v", detail, zeroExit, zeroGot)
		}
	}
}

func TestCrossPlatformCoverageContextSearchJSONWriter(t *testing.T) {
	var cmd cobra.Command
	var dst bytes.Buffer
	w := contextSearchJSONWriter{cmd: &cmd, dst: &dst}
	cmd.SetOut(w)
	input := []byte("{\n  \"id\": 9007199254740993\n}\n")
	n, err := w.Write(input)
	if err != nil || n != len(input) || dst.String() != "{\"id\":9007199254740993}\n" || cmd.OutOrStdout() != &dst {
		t.Fatalf("compact write n=%d err=%v output=%q", n, err, dst.String())
	}
	dst.Reset()
	if n, err := w.Write([]byte("{")); err == nil || n != 0 || dst.Len() != 0 {
		t.Fatal("invalid JSON must not be partially written")
	}
	w.dst = contextSearchShortWriter{}
	if _, err := w.Write(input); err != io.ErrShortWrite {
		t.Fatalf("sink error: %v", err)
	}
}

type contextSearchShortWriter struct{}

func (contextSearchShortWriter) Write(p []byte) (int, error) {
	return len(p) - 1, nil
}

func TestCrossPlatformCoverageContextSearchCompactAggregationAndTwoCallFlow(t *testing.T) {
	const sp1 = "11111111-1111-1111-1111-111111111111"
	const sp2 = "22222222-2222-2222-2222-222222222222"
	const sp3 = "33333333-3333-3333-3333-333333333333"
	const sp4 = "44444444-4444-4444-4444-444444444444"
	const sp5 = "55555555-5555-5555-5555-555555555555"
	const sp6 = "66666666-6666-6666-6666-666666666666"
	const rawRef = "raw://" + sp1 + "/sla-policy"
	const fullDoc = "Intro line\n  SLA Target: 99.95% monthly uptime  \nEscalation: oncall\n"

	sourceResults := []any{
		map[string]any{"contextSetId": sp1, "source": "raw", "status": "complete"},
	}
	errorsList := []any{}
	for _, id := range []string{sp1, sp2, sp3, sp4, sp5, sp6} {
		sourceResults = append(sourceResults, map[string]any{
			"contextSetId": id, "source": "wiki", "status": "error", "reason": "CAPABILITY_DISABLED",
		})
		errorsList = append(errorsList, map[string]any{
			"code": "CAPABILITY_DISABLED", "contextSetId": id, "source": "wiki",
			"message": "wiki capability is disabled on space " + id, "traceId": "tr-same",
		})
	}
	searchReply := map[string]any{
		"status": "partial",
		"evidence": []any{
			map[string]any{
				"evidenceId":       strings.Repeat("a", 64) + ":1",
				"kind":             "raw",
				"contextSetId":     sp1,
				"path":             "docs/sla.md",
				"title":            "SLA Policy",
				"documentId":       "doc-sla-1",
				"snippet":          "SLA Target: 99.95% monthly uptime",
				"score":            0.94123456,
				"readRef":          rawRef,
				"contentTruncated": false,
				"sources":          []any{map[string]any{"documentId": "doc-sla-1", "sourceId": "s1", "sourceType": "PRIVATE_FILE", "title": "SLA Policy"}},
			},
		},
		"sourceResults": sourceResults,
		"errors":        errorsList,
		"ragResult":     map[string]any{"prompts": strings.Repeat("verbose-prompt ", 40)},
		"tokenUsage":    map[string]any{"input": 1200, "output": 300},
		"traceId":       "tr-top-1",
	}
	readReply := map[string]any{
		"status":   "complete",
		"kind":     "raw",
		"title":    "SLA Policy",
		"content":  fullDoc,
		"hasMore":  false,
		"location": map[string]any{"unit": "utf8_byte", "start": 0, "end": len(fullDoc), "totalBytes": len(fullDoc)},
	}

	calls := 0
	runtime := &contextRuntime{sessionFn: func(_ context.Context, _ string, _ []string) (contextSession, error) {
		return contextSession{invoke: func(_ context.Context, tool string, _ map[string]any) (transport.ToolCallResult, error) {
			calls++
			if tool == contextAskTool {
				return contextTestResult(t, searchReply), nil
			}
			return contextTestResult(t, readReply), nil
		}}, nil
	}}

	// 1) Partial coverage with usable evidence preserves main contract (exit 7, partial_failure, data.succeeded[0].result) while compacting errors/sourceResults onto one JSON line.
	ctx, store := output.WithResultStore(t.Context())
	simpleText, errCode := contextGuidanceRunRootText(t, ctx, runtime, io.Discard, "search", "--query", "What is the monthly uptime SLA?")
	if code, emitted := output.StoredExitCode(store); errCode != 0 || !emitted || code != 7 {
		t.Fatalf("partial exit = %d emitted=%t err=%d", code, emitted, errCode)
	}
	var simpleEnv map[string]any
	if err := json.Unmarshal([]byte(simpleText), &simpleEnv); err != nil {
		t.Fatal(err)
	}
	if strings.Count(simpleText, "\n") != 1 || !strings.HasSuffix(simpleText, "\n") {
		t.Fatal("partial search must emit a single JSON line")
	}
	if simpleEnv["outcome"] != "partial_failure" || simpleEnv["ok"] != false {
		t.Fatalf("outcome = %v", simpleEnv["outcome"])
	}
	res := simpleEnv["data"].(map[string]any)["succeeded"].([]any)[0].(map[string]any)["result"].(map[string]any)
	if res["ragResult"] != nil || res["tokenUsage"] != nil || res["traceId"] != "tr-top-1" {
		t.Fatalf("simple search metadata filtering failed: %#v", res)
	}
	review := res["evidenceReview"].(map[string]any)
	if review["evidenceState"] != "candidates" || review["coverageState"] != "partial" || review["partial"] != true || res["status"] != "partial" || review["recoveryCategory"] != "coverage_limited" || review["recoveryAction"] != "switch_source" {
		t.Fatalf("separated review = %#v", review)
	}
	aggErrors := res["errors"].([]any)
	if len(aggErrors) != 1 || aggErrors[0].(map[string]any)["count"] != float64(6) || aggErrors[0].(map[string]any)["omittedCount"] != float64(1) || aggErrors[0].(map[string]any)["traceId"] != "tr-same" {
		t.Fatalf("errors not aggregated properly: %#v", aggErrors)
	}
	aggSources := res["sourceResults"].([]any)
	if len(aggSources) != 2 || aggSources[1].(map[string]any)["count"] != float64(6) {
		t.Fatalf("sourceResults not aggregated properly: %#v", aggSources)
	}

	// 2) Full mode restores complete unaggregated fields and is strictly larger than simple mode.
	ctxFull, storeFull := output.WithResultStore(t.Context())
	fullText, _ := contextGuidanceRunRootText(t, ctxFull, runtime, io.Discard, "search", "--query", "What is the monthly uptime SLA?", "--detail", "full")
	if code, _ := output.StoredExitCode(storeFull); code != 7 {
		t.Fatalf("full partial exit = %d", code)
	}
	if len(simpleText) >= len(fullText) {
		t.Fatalf("expected simple (%d bytes) < full (%d bytes)", len(simpleText), len(fullText))
	}
	var fullEnv map[string]any
	_ = json.Unmarshal([]byte(fullText), &fullEnv)
	fullRes := fullEnv["data"].(map[string]any)["succeeded"].([]any)[0].(map[string]any)["result"].(map[string]any)
	if fullRes["status"] != "partial" || fullRes["ragResult"] == nil || len(fullRes["errors"].([]any)) != 6 || len(fullRes["sourceResults"].([]any)) != 7 {
		t.Fatalf("full mode did not restore original payload: %#v", fullRes)
	}

	// 3) Single search + single read --match verifies direct evidence in 2 calls total.
	calls = 0
	sOut, _ := contextGuidanceRunRoot(t, runtime, "search", "--query", "monthly uptime SLA")
	ref := sOut["data"].(map[string]any)["succeeded"].([]any)[0].(map[string]any)["result"].(map[string]any)["evidence"].([]any)[0].(map[string]any)["readRef"].(string)
	rOut, exit := contextGuidanceRunRoot(t, runtime, "read", "--read-ref", ref, "--match", "99.95%")
	if exit != 0 || calls != 2 {
		t.Fatalf("expected 2 calls (search + read --match), got calls=%d exit=%d", calls, exit)
	}
	rMatch := rOut["data"].(map[string]any)["matches"].([]any)[0].(map[string]any)
	if !strings.Contains(rMatch["text"].(string), "99.95% monthly uptime") || rMatch["completeLine"] != true {
		t.Fatalf("unexpected match: %#v", rMatch)
	}
}

func TestCrossPlatformCoverageContextRetrievalRecoveryCategories(t *testing.T) {
	const space = "9c5b6243-2bd3-4588-b98f-125858b2aeed"
	for _, tc := range []struct {
		code       string
		args       []string
		wantCat    string
		wantAction string
		retryable  bool
	}{
		{"INDEX_NOT_READY", []string{"search", "--context-set", space, "--query", "q"}, "not_ready_or_unavailable", "wait_for_condition", false},
		{"WIKI_NOT_READY", []string{"search", "--context-set", space, "--query", "q"}, "not_ready_or_unavailable", "wait_for_condition", false},
		{"GRAPH_NOT_READY", []string{"graph-search", "--context-set", space, "--query", "q"}, "not_ready_or_unavailable", "wait_for_condition", false},
		{"RECALL_UNAVAILABLE", []string{"search", "--context-set", space, "--query", "q"}, "not_ready_or_unavailable", "wait_for_condition", false},
		{"SEARCH_TIMEOUT", []string{"search", "--context-set", space, "--query", "q"}, "not_ready_or_unavailable", "narrow_scope", false},
		{"CAPABILITY_DISABLED", []string{"search", "--context-set", space, "--query", "q"}, "coverage_limited", "switch_source", false},
		{"SCAN_INCOMPLETE", []string{"grep", "--context-set", space, "--pattern", "term"}, "coverage_limited", "narrow_scope", false},
		{"CANDIDATE_LIMIT", []string{"search", "--context-set", space, "--query", "q"}, "coverage_limited", "narrow_scope", false},
		{"CONTENT_BUDGET_EXCEEDED", []string{"read", "--read-ref", "raw://" + space + "/doc"}, "coverage_limited", "narrow_scope", false},
		{"REF_EXPIRED", []string{"read", "--read-ref", "raw://" + space + "/doc"}, "reference_or_version_changed", "relocate", false},
		{"VERSION_MISMATCH", []string{"read", "--read-ref", "rc1.old"}, "reference_or_version_changed", "relocate", false},
		{"PERMISSION_DENIED", []string{"read", "--read-ref", "raw://" + space + "/doc"}, "permission_restricted", "stop", false},
		{"NOT_FOUND_OR_FORBIDDEN", []string{"read", "--read-ref", "raw://" + space + "/doc"}, "permission_restricted", "stop", false},
		{"INVALID_ARGUMENT", []string{"read", "--read-ref", "raw://" + space + "/doc"}, "invalid_input", "fix_input", false},
	} {
		t.Run(tc.code, func(t *testing.T) {
			runtime := &contextRuntime{sessionFn: func(_ context.Context, _ string, _ []string) (contextSession, error) {
				return contextSession{invoke: func(_ context.Context, _ string, _ map[string]any) (transport.ToolCallResult, error) {
					return contextTestResult(t, map[string]any{
						"status": "error",
						"errors": []any{map[string]any{"code": tc.code, "message": "secret-internal-msg", "traceId": "tr-err-1"}},
					}), nil
				}}, nil
			}}
			got, exit := contextGuidanceRunRoot(t, runtime, tc.args...)
			if exit == 0 || got["outcome"] != "failure" {
				t.Fatalf("%s expected failure: %v", tc.code, got)
			}
			errObj := got["error"].(map[string]any)
			details := errObj["details"].(map[string]any)
			if details["recoveryCategory"] != tc.wantCat || details["recoveryAction"] != tc.wantAction {
				t.Fatalf("%s recovery = (%v, %v), want (%s, %s)", tc.code, details["recoveryCategory"], details["recoveryAction"], tc.wantCat, tc.wantAction)
			}
			if tc.code == "SCAN_INCOMPLETE" {
				hint := fmt.Sprint(errObj["hint"])
				if !strings.Contains(hint, "dws ec search") || !strings.Contains(hint, "dws ec read --read-ref") || !strings.Contains(hint, "nextReadRef") || strings.Contains(fmt.Sprint(errObj["actions"]), "ec grep") {
					t.Fatalf("scan should guide scoped lookup and continuation: %v", errObj)
				}
			}
			if errObj["trace_id"] != "tr-err-1" {
				t.Fatalf("%s lost trace_id: %#v", tc.code, errObj)
			}
			if tc.code == "NOT_FOUND_OR_FORBIDDEN" && strings.Contains(fmt.Sprint(got), "secret-internal-msg") {
				t.Fatalf("NOT_FOUND_OR_FORBIDDEN leaked message: %v", got)
			}
		})
	}

	t.Run("business error envelope and local validation carry recovery fields", func(t *testing.T) {
		runtime := &contextRuntime{sessionFn: func(_ context.Context, _ string, _ []string) (contextSession, error) {
			return contextSession{invoke: func(_ context.Context, _ string, _ map[string]any) (transport.ToolCallResult, error) {
				return contextTestResult(t, map[string]any{"success": false, "errorCode": "NOT_FOUND", "errorMsg": "not found"}), nil
			}}, nil
		}}
		got, exit := contextGuidanceRunRoot(t, runtime, "search", "--context-set", space, "--query", "q")
		details := got["error"].(map[string]any)["details"].(map[string]any)
		if exit == 0 || details["recoveryCategory"] != "reference_or_version_changed" || details["recoveryAction"] != "relocate" {
			t.Fatalf("business error missing recovery fields: %#v", got)
		}
		valGot, valExit := contextGuidanceRunRoot(t, runtime, "read", "--read-ref", "raw://"+space+"/doc", "--context-lines", "2")
		valDetails := valGot["error"].(map[string]any)["details"].(map[string]any)
		if valExit != 3 || valDetails["recoveryCategory"] != "invalid_input" || valDetails["recoveryAction"] != "fix_input" {
			t.Fatalf("validation error missing recovery fields: %#v", valGot)
		}
	})
}

func TestCrossPlatformCoverageContextRetrievalSpecDecisionFramework(t *testing.T) {
	got, err := executeContextScenario(t, "read", "--id", contextFindSpecID)
	if err != nil {
		t.Fatal(err)
	}
	body := got["data"].(map[string]any)["specMarkdown"].(string)
	for _, want := range []string{
		"按问题选用文字、图片和链接",
		"优先展示与结论直接相关的原文引用、图片和链接",
		"通用判断框架",
		"定位与事实核对",
		"综合与对照",
		"穷举、计数、唯一性或否定判断",
		"语义 Top-K",
		"--detail simple",
		"--detail full",
		"--match",
		"--context-lines",
		"complete_line",
		"not_ready_or_unavailable",
		"coverage_limited",
		"reference_or_version_changed",
		"permission_restricted",
		"invalid_input",
		"禁止无差别并发重试",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("retrieval SPEC missing %q", want)
		}
	}

	// Verify Schema exposes detail cleanly and does NOT expose any contract-version protocol selector.
	searchLeaf := executeSchemaQueryWithRoot(t, newECTrialTestRoot(), "--cli-path", "ec search", "--compact")
	searchParams := searchLeaf["parameters"].(map[string]any)
	if searchParams["detail"] == nil {
		t.Fatalf("ec search schema missing detail parameter: %v", searchParams)
	}
	if searchParams["contract-version"] != nil || searchParams["output-contract"] != nil {
		t.Fatalf("ec search schema must not expose protocol selection flags: %v", searchParams)
	}
	readLeaf := executeSchemaQueryWithRoot(t, newECTrialTestRoot(), "--cli-path", "ec read", "--compact")
	readParams := readLeaf["parameters"].(map[string]any)
	for _, p := range []string{"detail", "match", "context-lines"} {
		if readParams[p] == nil {
			t.Fatalf("ec read schema missing %q parameter: %v", p, readParams)
		}
	}
	readProps := readLeaf["result"].(map[string]any)["data_schema"].(map[string]any)["properties"].(map[string]any)
	for _, field := range []string{"match", "matches", "evidenceReview"} {
		if readProps[field] == nil {
			t.Fatalf("ec read result schema missing %q", field)
		}
	}
}

func TestCrossPlatformCoverageContextSearchDefaultPartialContractAndReason(t *testing.T) {
	const space = "9c5b6243-2bd3-4588-b98f-125858b2aeed"
	const ref = "raw://" + space + "/policy"
	runtime := &contextRuntime{sessionFn: func(_ context.Context, _ string, _ []string) (contextSession, error) {
		return contextSession{invoke: func(_ context.Context, _ string, _ map[string]any) (transport.ToolCallResult, error) {
			return contextTestResult(t, map[string]any{
				"status": "partial",
				"evidence": []any{
					map[string]any{"kind": "raw", "title": "Policy", "snippet": "保留完整原句不截断", "readRef": ref},
				},
				"sourceResults": []any{
					map[string]any{"source": "raw", "status": "complete"},
					map[string]any{"source": "wiki", "status": "error", "reason": "WIKI_NOT_READY"},
				},
				"errors": []any{
					map[string]any{"code": "WIKI_NOT_READY", "source": "wiki"},
				},
			}), nil
		}}, nil
	}}

	// Passing removed --contract-version must fail cleanly with validation exit 3.
	if badGot, badExit := contextGuidanceRunRoot(t, runtime, "search", "--query", "政策", "--contract-version", "v1"); badExit != 3 || badGot["outcome"] != "failure" {
		t.Fatalf("removed --contract-version must be rejected with exit 3, got exit=%d body=%v", badExit, badGot)
	}

	// Default ec search (no new flags) in both simple and full detail modes locks the main contract:
	// exit 7, partial_failure, data.succeeded[0].result.evidence, evidenceReview.coverageState/partial,
	// untruncated snippet, and single-line JSON in default simple mode.
	for _, detail := range []string{"", "simple", "full"} {
		name := detail
		if name == "" {
			name = "default"
		}
		t.Run("partial/"+name, func(t *testing.T) {
			args := []string{"search", "--query", "政策"}
			if detail != "" {
				args = append(args, "--detail", detail)
			}
			ctx, store := output.WithResultStore(t.Context())
			rawText, errExit := contextGuidanceRunRootText(t, ctx, runtime, io.Discard, args...)
			if code, ok := output.StoredExitCode(store); !ok || code != 7 || errExit != 0 {
				t.Fatalf("(%s) expected stored exit 7: stored=%d ok=%v errExit=%d body=%s", name, code, ok, errExit, rawText)
			}
			if detail != "full" && strings.Count(rawText, "\n") != 1 {
				t.Fatalf("(%s) expected single-line compact JSON, got %q", name, rawText)
			}
			var got map[string]any
			if err := json.Unmarshal([]byte(rawText), &got); err != nil {
				t.Fatalf("(%s) invalid JSON: %v", name, err)
			}
			if got["outcome"] != "partial_failure" {
				t.Fatalf("(%s) outcome = %v, want partial_failure", name, got["outcome"])
			}
			data := got["data"].(map[string]any)
			succeeded := data["succeeded"].([]any)
			unknown := data["unknown"].([]any)
			if len(succeeded) != 1 || len(unknown) != 1 || unknown[0].(map[string]any)["id"] != "coverage" {
				t.Fatalf("(%s) unexpected partial structure: %#v", name, data)
			}
			res := succeeded[0].(map[string]any)["result"].(map[string]any)
			ev := res["evidence"].([]any)
			review := res["evidenceReview"].(map[string]any)
			if res["status"] != "partial" || len(ev) != 1 ||
				ev[0].(map[string]any)["snippet"] != "保留完整原句不截断" ||
				ev[0].(map[string]any)["readRef"] != ref ||
				review["coverageState"] != "partial" || review["partial"] != true {
				t.Fatalf("(%s) lost main contract fields: %#v", name, res)
			}
			if !strings.Contains(fmt.Sprint(review["nextStep"]), "优先用 readRef 回读") {
				t.Fatalf("(%s) nextStep should prioritize usable evidence without retry: %#v", name, review["nextStep"])
			}
			if detail == "full" {
				hitReview := ev[0].(map[string]any)["evidenceReview"].(map[string]any)
				if hitReview["coverageState"] != "partial" || hitReview["partial"] != true {
					t.Fatalf("full per-hit review missing coverageState/partial: %#v", hitReview)
				}
			}
		})
	}

	// Top-level-only reason on empty partial failure must preserve upstream_code and recovery hint in BOTH simple and full modes.
	t.Run("top-level-only reason preserved in simple and full failure", func(t *testing.T) {
		reasonOnlyRT := &contextRuntime{sessionFn: func(_ context.Context, _ string, _ []string) (contextSession, error) {
			return contextSession{invoke: func(_ context.Context, _ string, _ map[string]any) (transport.ToolCallResult, error) {
				return contextTestResult(t, map[string]any{
					"status":   "partial",
					"evidence": []any{},
					"reason":   "RECALL_UNAVAILABLE",
				}), nil
			}}, nil
		}}
		for _, detail := range []string{"simple", "full"} {
			got, exit := contextGuidanceRunRoot(t, reasonOnlyRT, "search", "--query", "政策", "--detail", detail)
			if exit == 0 || got["outcome"] != "failure" {
				t.Fatalf("detail=%s expected failure, got exit=%d body=%v", detail, exit, got)
			}
			errObj := got["error"].(map[string]any)
			details := errObj["details"].(map[string]any)
			if errObj["upstream_code"] != "RECALL_UNAVAILABLE" || details["recoveryCategory"] != "not_ready_or_unavailable" {
				t.Fatalf("detail=%s lost top-level reason classification: %#v", detail, errObj)
			}
		}
	})
}
