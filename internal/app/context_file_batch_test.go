// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License").

package app

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/transport"
)

func TestCrossPlatformCoverageContextFileBatchRecoveryGuidance(t *testing.T) {
	const operation = "fixture-operation"
	const fileID = "fixture-file"
	const correction = "修正路径后只重试此文件"
	const lookup = "ec task status --operation-id " + operation
	dir := t.TempDir()
	valid := filepath.Join(dir, "valid.txt")
	missing := filepath.Join(dir, "99-不存在.md")
	if err := os.WriteFile(valid, []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name     string
		files    []string
		lost     bool
		outcome  string
		exitCode int
		calls    []string
	}{
		{"missing", []string{missing}, false, "failure", 1, nil},
		{"mixed", []string{valid, missing}, false, "partial_failure", apperrors.ExitCodePartial, []string{"init", "transfer", "complete"}},
		{"unknown", []string{valid}, true, "failure", 1, []string{"init", "transfer", "complete", "status"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls []string
			runtime := contextStubSession(t, func(tool string, args map[string]any) (transport.ToolCallResult, error) {
				switch tool {
				case "context_file_capabilities":
					return contextTestResult(t, contextTestCapabilities()), nil
				case "context_file_upload_init":
					calls = append(calls, "init")
					if args["originalName"] != "valid.txt" {
						t.Errorf("unexpected file init: %v", args)
					}
					return contextTestResult(t, map[string]any{"uploadId": "fixture-upload", "operationId": operation}), nil
				case "context_file_upload_complete":
					calls = append(calls, "complete")
					if tc.lost {
						return transport.ToolCallResult{}, apperrors.NewAPI("response lost", apperrors.WithReason("published_mcp_execution_unknown"))
					}
					return contextTestResult(t, map[string]any{"operationId": operation, "fileId": fileID, "phase": "SUCCEEDED"}), nil
				case "context_file_operation_get":
					calls = append(calls, "status")
					if args["operationId"] != operation {
						t.Errorf("queried an unrelated task: %v", args)
					}
					return transport.ToolCallResult{}, fmt.Errorf("status unavailable")
				default:
					return transport.ToolCallResult{}, fmt.Errorf("unexpected tool: %s", tool)
				}
			})
			runtime.transfer = func(_ context.Context, input contextUploadInput, _ map[string]any) error {
				calls = append(calls, "transfer")
				if input.Name != "valid.txt" {
					t.Errorf("unexpected transfer: %s", input.Name)
				}
				return nil
			}
			argv := []string{"put-batch", "--context-set", "set-a", "--yes", "--concurrency", "1"}
			for _, path := range tc.files {
				argv = append(argv, "--files", path)
			}
			var stderr bytes.Buffer
			ctx, store := output.WithResultStore(t.Context())
			got, exit := contextGuidanceRunRootWithIO(t, ctx, runtime, &stderr, argv...)
			if code, emitted := output.StoredExitCode(store); emitted {
				exit = code
			}
			if exit != tc.exitCode || got["outcome"] != tc.outcome || !reflect.DeepEqual(calls, tc.calls) {
				t.Fatalf("exit=%d calls=%v result=%v", exit, calls, got)
			}
			var details map[string]any
			if tc.outcome == "partial_failure" {
				details = got["data"].(map[string]any)
				accepted := details["succeeded"].([]any)
				want := map[string]any{"file": valid, "fileId": fileID, "operationId": operation, "phase": "SUCCEEDED"}
				if len(accepted) != 1 || !reflect.DeepEqual(accepted[0], want) {
					t.Fatalf("accepted file receipt changed: %v", accepted)
				}
			} else {
				failure := got["error"].(map[string]any)
				if failure["type"] != "api" || failure["subtype"] != "context_file_batch_unconfirmed" {
					t.Fatalf("batch error classification changed: %v", failure)
				}
				details = failure["details"].(map[string]any)
				if !tc.lost {
					message := stringMapValue(failure, "message")
					if !strings.Contains(message, fmt.Sprintf("%q", missing)) || !strings.Contains(message, "无法读取本地文件") ||
						!strings.Contains(message, correction) || strings.Contains(stringMapValue(failure, "hint"), "只读") || failure["actions"] != nil {
						t.Errorf("whole-batch error did not explain the local fix: %v", failure)
					}
				}
			}
			failed := details["failed"].([]any)
			unknown := details["unknown"].([]any)
			if tc.lost {
				if len(failed) != 0 || len(unknown) != 1 {
					t.Fatalf("lost completion was not kept unknown: %v", details)
				}
				item := unknown[0].(map[string]any)
				if item["id"] != operation || !strings.Contains(stringMapValue(item, "reason"), lookup) ||
					!strings.Contains(stderr.String(), "核对原接入任务") || !strings.Contains(stderr.String(), lookup) ||
					strings.Contains(stderr.String(), correction) {
					t.Fatalf("lost completion did not point to the original task: %v\n%s", item, &stderr)
				}
				return
			}
			if len(failed) != 1 || len(unknown) != 0 {
				t.Fatalf("local file failure was not kept separate: %v", details)
			}
			item := failed[0].(map[string]any)
			info := item["error"].(map[string]any)
			if item["id"] != missing || info["type"] != "validation" || info["message"] != "无法读取本地文件" ||
				!strings.Contains(stringMapValue(info, "hint"), correction) {
				t.Errorf("local failure receipt changed: %v", item)
			}
			_, afterName, found := strings.Cut(stderr.String(), filepath.Base(missing))
			firstRelated, _, _ := strings.Cut(afterName, "\n")
			if !found || !strings.Contains(stderr.String(), fmt.Sprintf("%q", missing)) ||
				!strings.Contains(firstRelated, "无法读取本地文件") || !strings.Contains(firstRelated, correction) ||
				strings.Contains(firstRelated, "未确认") {
				t.Errorf("first progress line for the local file did not explain the fix:\n%s", &stderr)
			}
		})
	}
}

func TestCrossPlatformCoverageContextFileBatchSharesSessionAndReconcilesOnlyOriginalUpload(t *testing.T) {
	const space = "cs_01M4YPWVQ5W42KHMCS9DT1H3CA"
	dir := t.TempDir()
	files := []string{filepath.Join(dir, "recover.txt"), filepath.Join(dir, "normal.txt"), filepath.Join(dir, "expired.txt"), filepath.Join(dir, "transfer.txt")}
	for _, file := range files {
		if err := os.WriteFile(file, []byte("sample"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	var lock sync.Mutex
	var sessions, admission int
	inits := map[string]int{}
	lookups := map[string]int{}
	complete := map[string][]any{}
	var active, peak atomic.Int32
	firstTransfers := make(chan struct{}, 2)
	bothStarted := make(chan struct{})
	go func() {
		<-firstTransfers
		<-firstTransfers
		close(bothStarted)
	}()
	runtime := &contextRuntime{
		transfer: func(ctx context.Context, input contextUploadInput, ticket map[string]any) error {
			now := active.Add(1)
			defer active.Add(-1)
			for last := peak.Load(); now > last && !peak.CompareAndSwap(last, now); last = peak.Load() {
			}
			if input.Name == "recover.txt" || input.Name == "normal.txt" {
				firstTransfers <- struct{}{}
				select {
				case <-bothStarted:
				case <-ctx.Done():
					return ctx.Err()
				}
			}
			if ticket["uploadId"] == "expired" {
				return contextUploadFailure("upload credentials expired or missing expiry")
			}
			if input.Name == "transfer.txt" {
				return contextUploadFailure("upload transport result unknown")
			}
			return nil
		},
		sessionFn: func(_ context.Context, service string, scope []string) (contextSession, error) {
			sessions++
			if service != contextSourceMCPID || !reflect.DeepEqual(scope, []string{space}) {
				t.Fatalf("wrong target %s %v", service, scope)
			}
			return contextSession{invoke: func(_ context.Context, tool string, args map[string]any) (transport.ToolCallResult, error) {
				lock.Lock()
				defer lock.Unlock()
				switch tool {
				case "context_file_capabilities":
					admission++
					return contextTestResult(t, contextTestCapabilities()), nil
				case "context_file_upload_init":
					name := stringMapValue(args, "originalName")
					inits[name]++
					id := strings.TrimSuffix(name, ".txt")
					ticket := map[string]any{"uploadId": id, "operationId": id}
					if id == "expired" {
						if inits[name] == 1 {
							ticket["expiresAt"] = time.Now().Add(-time.Minute).UnixMilli()
						} else {
							ticket = map[string]any{"uploadId": "renewed", "operationId": "renewed"}
						}
					}
					return contextTestResult(t, ticket), nil
				case "context_file_upload_complete":
					id := stringMapValue(args, "uploadId")
					complete[id] = append(complete[id], args["idempotencyKey"])
					if id == "recover" && len(complete[id]) == 1 {
						return contextTestResult(t, map[string]any{
							"success": false, "code": contextFileBatchGatewayUnknownCode, "message": "未知系统异常",
						}), nil
					}
					return contextTestResult(t, map[string]any{"operationId": id, "fileId": "file-" + id, "phase": "SUCCEEDED"}), nil
				case "context_file_operation_get":
					id := stringMapValue(args, "operationId")
					lookups[id]++
					if id == "expired" {
						return contextTestResult(t, map[string]any{"operationId": id, "phase": "FAILED", "errorCode": "FILE_UPLOAD_EXPIRED"}), nil
					}
					return contextTestResult(t, map[string]any{"operationId": id, "phase": "PENDING"}), nil
				}
				return transport.ToolCallResult{}, fmt.Errorf("unexpected tool %s", tool)
			}}, nil
		},
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	var progress bytes.Buffer
	result, err := runtime.uploadContextFileBatch(ctx, space, files, 2, &progress)
	if err != nil || result.Outcome() != output.OutcomePartialFailure {
		t.Fatalf("expected partial result, got %v, %v", result, err)
	}
	for _, marker := range []string{"原任务已过期，重新申请上传凭据", "operationId=renewed", "operationId=transfer"} {
		if !strings.Contains(progress.String(), marker) {
			t.Fatalf("progress did not include %q: %s", marker, progress.String())
		}
	}
	partial := result.Data().(*output.PartialData)
	if partial.Total != 4 || len(partial.Succeeded) != 3 || len(partial.Unknown) != 1 || partial.Unknown[0].ID != "transfer" {
		t.Fatalf("unexpected receipts %+v", partial)
	}
	if sessions != 1 || admission != 1 || peak.Load() != 2 ||
		!reflect.DeepEqual(inits, map[string]int{"recover.txt": 1, "normal.txt": 1, "expired.txt": 2, "transfer.txt": 1}) {
		t.Fatalf("sessions=%d admission=%d peak=%d inits=%v", sessions, admission, peak.Load(), inits)
	}
	if len(complete["recover"]) != 2 || complete["recover"][0] != complete["recover"][1] ||
		len(complete["normal"]) != 1 || len(complete["expired"]) != 0 || len(complete["renewed"]) != 1 ||
		len(complete["transfer"]) != 0 || !reflect.DeepEqual(lookups, map[string]int{"recover": 1, "expired": 1}) {
		t.Fatalf("complete=%v lookups=%v", complete, lookups)
	}
}

func TestCrossPlatformCoverageContextFileBatchCommandValidatesBeforeNetwork(t *testing.T) {
	runtime := &contextRuntime{sessionFn: func(context.Context, string, []string) (contextSession, error) {
		t.Fatal("invalid inputs reached the network")
		return contextSession{}, nil
	}}
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"--files", "same.md", "--files", "./same.md"}, "重复"},
		{[]string{"--files", "a.md", "--directory", "."}, "只能指定其一"},
		{[]string{"--files", "a.md", "--concurrency", "0"}, "必须在 1 至 5"},
		{[]string{"--files", "a.md", "--concurrency", "6"}, "必须在 1 至 5"},
	} {
		command := newContextFileUploadBatchCommand(runtime)
		command.SetIn(strings.NewReader("yes\n"))
		command.SetArgs(append([]string{"--context-set", "cs_01M4YPWVQ5W42KHMCS9DT1H3CA"}, tc.args...))
		if err := corecmd.ExecuteForTest(command); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("args %v produced %v", tc.args, err)
		}
	}
}

func TestCrossPlatformCoverageContextFileBatchRecoveryLeavesAcceptedAndUnknownOperationsAlone(t *testing.T) {
	for _, phase := range []string{"SUCCEEDED", "RUNNING", "FAILED"} {
		t.Run(phase, func(t *testing.T) {
			session := contextSession{invoke: func(_ context.Context, tool string, args map[string]any) (transport.ToolCallResult, error) {
				t.Fatalf("unexpected replay %s %v", tool, args)
				return transport.ToolCallResult{}, nil
			}}
			value := reconcileContextFileBatchUpload(context.Background(), session, contextBatchUploadRecovery{
				operationID: "operation",
				complete:    map[string]any{"uploadId": "existing", "idempotencyKey": "original"},
			}, map[string]any{"operationId": "operation", "phase": phase})
			if stringMapValue(value, "phase") != phase {
				t.Fatalf("unexpected reconciliation for %s: %v", phase, value)
			}
		})
	}
}

func TestCrossPlatformCoverageContextFileStatusBatchBindsRepeatedIDs(t *testing.T) {
	called := make(chan string, 6)
	runtime := &contextRuntime{sessionFn: func(context.Context, string, []string) (contextSession, error) {
		return contextSession{invoke: func(_ context.Context, tool string, args map[string]any) (transport.ToolCallResult, error) {
			if tool != "context_file_operation_get" {
				return transport.ToolCallResult{}, fmt.Errorf("unexpected tool %s", tool)
			}
			id := stringMapValue(args, "operationId")
			called <- id
			return contextTestResult(t, map[string]any{"operationId": id, "phase": "SUCCEEDED"}), nil
		}}, nil
	}}
	command := newContextFileOperationBatchCommand(runtime)
	command.SetArgs([]string{"--operation-ids", "task-1,task-2,task-3", "--operation-ids", "task-4,task-5,task-6"})
	if err := corecmd.ExecuteForTest(command); err != nil || len(called) != 6 {
		t.Fatalf("expected six lookups, got %d: %v", len(called), err)
	}
}

func TestCrossPlatformCoverageContextFileBatchDirectorySelectsVisibleRegularFiles(t *testing.T) {
	folder := t.TempDir()
	for _, file := range []string{"a.md", "b.md", ".hidden.md"} {
		if err := os.WriteFile(filepath.Join(folder, file), []byte("sample"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(folder, "nested"), 0700); err != nil {
		t.Fatal(err)
	}
	found, err := contextUploadDirectoryFiles(folder)
	want := []string{filepath.Join(folder, "a.md"), filepath.Join(folder, "b.md")}
	if err != nil || !reflect.DeepEqual(found, want) {
		t.Fatalf("files %v error %v", found, err)
	}
}
