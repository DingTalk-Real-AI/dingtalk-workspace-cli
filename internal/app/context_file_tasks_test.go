// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License").

package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/transport"
)

func TestCrossPlatformCoverageContextFileTaskDiscovery(t *testing.T) {
	id := "ecb_opaque"
	summary := map[string]any{"taskId": id, "taskType": "FILE_IMPORT", "submittedAt": "1797249654146", "source": "a.md", "status": "PROCESSING"}
	calls := 0
	run := contextStubSession(t, func(tool string, args map[string]any) (transport.ToolCallResult, error) {
		calls++
		var request, reply map[string]any
		switch calls {
		case 1:
			request = map[string]any{"contextSetId": learningDatasetID, "limit": 10}
			reply = map[string]any{"items": []any{summary}, "nextCursor": "opaque.2"}
		case 2:
			request = map[string]any{"contextSetId": learningDatasetID, "limit": 1, "cursor": "opaque.2", "status": "FAILED", "from": int64(0), "to": int64(1797249671315)}
			reply = map[string]any{"items": []any{}, "nextCursor": "opaque.3"}
		case 3, 4:
			if tool != "context_task_get" {
				t.Fatalf("wrong detail route %s", tool)
			}
			request = map[string]any{"taskId": id, "limit": 2, "cursor": "item.1"}
			reply = map[string]any{"summary": summary, "items": []any{map[string]any{"fileName": "a.md", "uploadPhase": "SUCCEEDED", "learningStatus": "PROCESSING"}}}
			if calls == 3 {
				reply["nextCursor"] = "item.2"
			} else {
				request["cursor"] = "item.2"
				reply["items"] = []any{}
			}
		default:
			t.Fatalf("unexpected request %s", tool)
		}
		if calls < 3 && tool != "context_task_list" || !reflect.DeepEqual(request, args) {
			t.Fatalf("unexpected request %s %#v, want %#v", tool, args, request)
		}
		return contextTestResult(t, map[string]any{"success": true, "result": reply}), nil
	})
	checkPage := func(got map[string]any, count int, next string) {
		t.Helper()
		meta, _ := got["meta"].(map[string]any)
		want := map[string]any{"pages": float64(1), "endpoint_exhausted": next == ""}
		if count > 0 {
			want["items"] = float64(count)
		}
		if next != "" {
			want["next_token"] = next
		}
		if !reflect.DeepEqual(meta["pagination"], want) {
			t.Errorf("pagination = %v, want %v", meta["pagination"], want)
		}
	}
	got, code := contextGuidanceRunRoot(t, run, "task", "list", "--context-set", learningDatasetID)
	if code != 0 || got["data"].(map[string]any)["nextCursor"] != "opaque.2" {
		t.Fatal(got)
	}
	checkPage(got, 1, "opaque.2")
	item := got["data"].(map[string]any)["items"].([]any)[0].(map[string]any)
	got, code = contextGuidanceRunRoot(t, run, "task", "list", "--context-set", learningDatasetID, "--status", "FAILED", "--cursor", "opaque.2", "--limit", "1", "--from", "0", "--to", "1797249671315")
	if code != 0 || got["data"].(map[string]any)["nextCursor"] != "opaque.3" {
		t.Fatal(got)
	}
	checkPage(got, 0, "opaque.3")
	detail := []string{"task", "status", "--operation-id", item["taskId"].(string), "--limit", "2", "--cursor"}
	got, code = contextGuidanceRunRoot(t, run, append(detail, "item.1")...)
	data, _ := got["data"].(map[string]any)
	result, _ := data["result"].(map[string]any)
	if code != 0 || data["learningReady"] != false || result["nextCursor"] != "item.2" {
		t.Fatal(got)
	}
	checkPage(got, 1, "item.2")
	got, code = contextGuidanceRunRoot(t, run, append(detail, "item.2")...)
	if code != 0 || calls != 4 {
		t.Fatal(got)
	}
	checkPage(got, 0, "")
}

func TestCrossPlatformCoverageContextFileTaskValidation(t *testing.T) {
	run := contextStubSession(t, func(tool string, args map[string]any) (transport.ToolCallResult, error) {
		t.Fatalf("invalid request reached %s", tool)
		return transport.ToolCallResult{}, nil
	})
	for _, row := range [][]string{{"--status", "NOT_A_STATE"}, {"--limit", "0"}, {"--limit", "101"}, {"--from", "-3"}, {"--to", "bad"}, {"--from", "10", "--to", "10"}} {
		args := append([]string{"task", "list", "--context-set", learningDatasetID}, row...)
		if got, c := contextGuidanceRunRoot(t, run, args...); c == 0 {
			t.Fatal(got)
		}
	}
	if got, c := contextGuidanceRunRoot(t, run, "task", "status", "--operation-id", "op", "--limit", "1"); c == 0 {
		t.Fatal(got)
	}
	if got, c := contextGuidanceRunRoot(t, run, "task", "list", "--context-set", "set-a"); c == 0 {
		t.Fatal(got)
	}
	for _, reply := range []map[string]any{
		{"items": "invalid"},
		{"success": false, "errorCode": "NOT_FOUND_OR_FORBIDDEN", "errorMsg": "File batch unavailable"},
		{"items": []any{map[string]any{"taskId": "other"}}},
		{"summary": map[string]any{"taskId": "other"}, "items": []any{false}},
	} {
		runtime := contextStubSession(t, func(string, map[string]any) (transport.ToolCallResult, error) {
			return contextTestResult(t, reply), nil
		})
		for _, args := range [][]string{{"task", "list", "--context-set", learningDatasetID}, {"task", "status", "--operation-id", "ecb_" + learningDatasetID + "_a"}} {
			if got, c := contextGuidanceRunRoot(t, runtime, args...); c == 0 {
				t.Fatal(got)
			}
		}
	}
}

func TestCrossPlatformCoverageContextFileTaskUpload(t *testing.T) {
	id := "ecb_" + learningDatasetID + "_fixture"
	dir := t.TempDir()
	a, b := filepath.Join(dir, "a.txt"), filepath.Join(dir, "b.txt")
	for _, f := range []string{a, b} {
		if err := os.WriteFile(f, []byte("abc"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	calls := 0
	run := contextStubSession(t, func(tool string, args map[string]any) (transport.ToolCallResult, error) {
		switch tool {
		case "context_file_capabilities":
			return contextTestResult(t, contextTestCapabilities()), nil
		case "context_file_batch_register":
			calls++
			list := args["files"].([]any)
			if args["contextSetId"] != learningDatasetID || args["submissionKey"] == "" || len(list) != 2 {
				t.Fatal(args)
			}
			for i, file := range []string{"a.txt", "b.txt"} {
				entry := list[i].(map[string]any)
				if entry["originalName"] != file || entry["byteSize"] != int64(3) || entry["sha256"] != "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad" {
					t.Fatal(entry)
				}
			}
			return contextTestResult(t, map[string]any{"taskId": id, "items": []any{map[string]any{"index": 1, "idempotencyKey": "opaque-B"}, map[string]any{"index": 0, "idempotencyKey": "opaque-A"}}}), nil
		case "context_file_upload_init":
			name := args["originalName"].(string)
			if args["idempotencyKey"] != map[string]string{"a.txt": "opaque-A", "b.txt": "opaque-B"}[name] {
				t.Errorf("incorrect registration key for %s", name)
			}
			return contextTestResult(t, map[string]any{"uploadId": name[:1], "operationId": name[:1]}), nil
		case "context_file_upload_complete":
			return contextTestResult(t, map[string]any{"operationId": args["uploadId"], "phase": "SUCCEEDED"}), nil
		}
		return transport.ToolCallResult{}, fmt.Errorf("unexpected %s", tool)
	})
	run.transfer = func(context.Context, contextUploadInput, map[string]any) error { return nil }
	result, err := run.uploadContextFileBatch(t.Context(), learningDatasetID, []string{a, b}, 2, io.Discard)
	if err != nil || calls != 1 {
		t.Fatalf("upload: %v, registrations %d", err, calls)
	}
	data := result.Data().(map[string]any)
	raw, _ := json.Marshal(data)
	if data["taskId"] != id || strings.Contains(string(raw), "opaque-") || data["items"].([]any)[0].(map[string]any)["operationId"] != "a" {
		t.Fatal(data)
	}
}

func TestCrossPlatformCoverageContextFileTaskInvalidReceipt(t *testing.T) {
	row := func(i int, k string) any { return map[string]any{"index": i, "idempotencyKey": k} }
	for _, items := range [][]any{{row(0, "a")}, {row(0, "a"), row(0, "b")}, {row(0, "a"), row(2, "b")}, {row(0, "a"), row(1, "a")}, {row(0, "a"), row(1, " ")}, {row(0, "a"), nil}} {
		_, _, err := contextTaskUploadKeys(map[string]any{"taskId": "ecb_" + learningDatasetID + "_test", "items": items}, 2)
		if err == nil {
			t.Fatalf("accepted malformed mapping %v", items)
		}
	}
}

func TestCrossPlatformCoverageContextFileTaskStopsOnUncertainInit(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "one.txt")
	if err := os.WriteFile(path, []byte("one"), 0600); err != nil {
		t.Fatal(err)
	}
	const id = "ecb_opaque"
	calls := 0
	run := contextStubSession(t, func(tool string, args map[string]any) (transport.ToolCallResult, error) {
		switch tool {
		case "context_file_capabilities":
			return contextTestResult(t, contextTestCapabilities()), nil
		case "context_file_batch_register":
			if len(args["files"].([]any)) != 1 {
				t.Fatal("included missing file")
			}
			return contextTestResult(t, map[string]any{"taskId": id, "items": []any{map[string]any{"index": 0, "idempotencyKey": "server-key"}}}), nil
		case "context_file_upload_init":
			calls++
			if args["idempotencyKey"] != "server-key" || args["originalName"] != "one.txt" {
				t.Fatal("incorrect mapping")
			}
			return transport.ToolCallResult{}, fmt.Errorf("connection interrupted")
		}
		t.Fatalf("unexpected call %s", tool)
		return transport.ToolCallResult{}, nil
	})
	_, err := run.uploadContextFileBatch(t.Context(), learningDatasetID, []string{filepath.Join(dir, "missing.md"), path}, 2, io.Discard)
	var typed *apperrors.Error
	if calls != 1 || !errors.As(err, &typed) || typed.Details["taskId"] != id {
		t.Fatalf("calls=%d err=%v", calls, err)
	}
	if got := reconcileContextFileBatchUpload(t.Context(), contextSession{}, contextBatchUploadRecovery{initKey: "server-key", complete: map[string]any{}}, map[string]any{"phase": "PENDING"}); got != nil {
		t.Fatal(got)
	}
}

func TestCrossPlatformCoverageContextFileTaskPreflight(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "a.txt")
	if err := os.WriteFile(path, nil, 0600); err != nil {
		t.Fatal(err)
	}
	caps := contextTestCapabilities()
	if _, _, err := contextManifestFile(path, caps); err == nil {
		t.Fatal("accepted empty input")
	}
	if err := os.WriteFile(path, []byte("123"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := contextManifestFile(path, nil); err == nil {
		t.Fatal("accepted without file policy")
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := contextHashManifestFile(strings.NewReader("12"), info); err == nil {
		t.Fatal("accepted truncated input")
	}
	run := &contextRuntime{sessionFn: func(context.Context, string, []string) (contextSession, error) {
		return contextSession{}, errors.New("discovery unavailable")
	}}
	if _, code := contextGuidanceRunRoot(t, run, "task", "list", "--context-set", learningDatasetID); code == 0 {
		t.Fatal("ignored discovery failure")
	}
	args := []string{"put-batch", "--context-set", learningDatasetID, "--yes"}
	for i := 0; i <= 1000; i++ {
		args = append(args, "--files", fmt.Sprintf("file%d.txt", i))
	}
	if got, code := contextGuidanceRunRoot(t, run, args...); code == 0 || !strings.Contains(fmt.Sprint(got), "1000 份文件") {
		t.Fatal("missing batch size check")
	}
	batch := &contextBatchUploadSession{capabilities: caps}
	states, rows := make([]contextBatchUploadRecovery, 1), make([]contextFileBatchResult, 1)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := run.registerContextBatch(ctx, batch, learningDatasetID, []string{path}, states, rows); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if id, err := run.registerContextBatch(t.Context(), batch, learningDatasetID, []string{path + ".missing"}, states, rows); err != nil || id != "" || rows[0].err == nil {
		t.Fatal("expected local error only")
	}
}

func TestCrossPlatformCoverageContextFileTaskRegistrationFailure(t *testing.T) {
	path := filepath.Join(t.TempDir(), "one.txt")
	if err := os.WriteFile(path, []byte("item"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, failure := range []string{"key", "register", "mapping"} {
		t.Run(failure, func(t *testing.T) {
			calls := 0
			run := contextStubSession(t, func(tool string, args map[string]any) (transport.ToolCallResult, error) {
				switch tool {
				case "context_file_capabilities":
					return contextTestResult(t, contextTestCapabilities()), nil
				case "context_file_batch_register":
					calls++
					if failure == "register" {
						return transport.ToolCallResult{}, errors.New("registration not confirmed")
					}
					return contextTestResult(t, map[string]any{"taskId": "ecb_test", "items": []any{}}), nil
				default:
					t.Fatalf("unexpected call %s", tool)
				}
				return transport.ToolCallResult{}, nil
			})
			want := 1
			if failure == "key" {
				run.keyFn = func() (string, error) { return "", errors.New("key unavailable") }
				want = 0
			}
			if _, err := run.uploadContextFileBatch(t.Context(), learningDatasetID, []string{path}, 1, io.Discard); err == nil || calls != want {
				t.Fatalf("err=%v calls=%d", err, calls)
			}
		})
	}
}
