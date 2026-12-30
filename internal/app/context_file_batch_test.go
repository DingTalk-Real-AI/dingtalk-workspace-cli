// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License").

package app

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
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

// Win32 may collapse ".." before following the link. If that selects a
// different directory, the CLI must reject the ambiguous path before opening
// a session. Still exercise the folder rules on the intended parent.
func batchTestParentPath(t *testing.T, noNetwork *contextRuntime, set, link, parent string) string {
	t.Helper()
	raw := link + string(filepath.Separator) + ".."
	if runtime.GOOS != "windows" {
		return raw
	}
	actual, err := os.Stat(raw)
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.Stat(parent)
	if err != nil {
		t.Fatal(err)
	}
	if os.SameFile(actual, want) {
		return raw
	}
	got, exit := contextGuidanceRunRoot(t, noNetwork, "put-batch", "--context-set", set, "--directory", raw, "--yes")
	detail, _ := got["error"].(map[string]any)
	if exit != 3 || got["outcome"] != "failure" || detail["message"] != "无法确认指定上传目录目标" {
		t.Fatalf("ambiguous symlink/.. must fail before network access: exit=%d body=%#v", exit, got)
	}
	return parent
}

func TestCrossPlatformCoverageContextFileBatchDirectoryRespectsFolderExclusionsAndDelegatesTypes(t *testing.T) {
	folder := t.TempDir()
	for _, name := range []string{".env", ".hidden.md", "Thumbs.db", "desktop.ini", "Makefile", "README", "notes.unknownext", "a.md"} {
		if err := os.WriteFile(filepath.Join(folder, name), []byte("content"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	var initNames []string
	var transferred []string
	var completed []string
	seq := 0
	// Omit directTextFileNames and pass empty formatLimits to prove CLI does not gate on format metadata.
	caps := map[string]any{
		"uploadAvailable":   true,
		"learningAvailable": true,
		"maxFileBytes":      int64(1024),
		"formatLimits":      []any{},
		"folderExclusions": map[string]any{
			"fileNames":      []any{".ds_store", "thumbs.db", "desktop.ini", ".env", 123},
			"directoryNames": []any{"$recycle.bin"},
		},
	}
	runtime := &contextRuntime{
		transfer: func(_ context.Context, input contextUploadInput, _ map[string]any) error {
			transferred = append(transferred, input.Name)
			return nil
		},
		sessionFn: func(context.Context, string, []string) (contextSession, error) {
			return contextSession{invoke: func(_ context.Context, tool string, args map[string]any) (transport.ToolCallResult, error) {
				switch tool {
				case "context_file_capabilities":
					return contextTestResult(t, caps), nil
				case "context_file_upload_init":
					seq++
					name := stringMapValue(args, "originalName")
					initNames = append(initNames, name)
					if name == "README" || name == "notes.unknownext" {
						return contextTestResult(t, map[string]any{
							"success":   false,
							"errorCode": "FILE_UNSUPPORTED_FORMAT",
							"errorMsg":  "Server rejected " + name,
						}), nil
					}
					id := fmt.Sprintf("%d", seq)
					return contextTestResult(t, map[string]any{"uploadId": "u-" + id, "operationId": "op-" + id, "credentialsAvailable": true}), nil
				case "context_file_upload_complete":
					id := strings.TrimPrefix(stringMapValue(args, "uploadId"), "u-")
					completed = append(completed, id)
					return contextTestResult(t, map[string]any{"operationId": "op-" + id, "phase": "SUCCEEDED"}), nil
				default:
					return transport.ToolCallResult{}, fmt.Errorf("unexpected tool %s", tool)
				}
			}}, nil
		},
	}
	cmd := newContextFileUploadBatchCommand(runtime)
	cmd.SetIn(strings.NewReader("yes\n"))
	cmd.SetArgs([]string{"--context-set", "set-dir", "--directory", folder, "--concurrency", "1"})
	// Directory scan skips hidden files (.env, .hidden.md) and folderExclusions (Thumbs.db, desktop.ini),
	// sends all remaining visible files to the server (including Makefile, README, notes.unknownext, a.md),
	// stops transfer/complete for server-rejected files, and completes allowed files.
	_ = corecmd.ExecuteForTest(cmd)
	wantInit := []string{"Makefile", "README", "a.md", "notes.unknownext"}
	if !reflect.DeepEqual(initNames, wantInit) {
		t.Fatalf("directory upload init sent %v, want %v", initNames, wantInit)
	}
	wantTransferred := []string{"Makefile", "a.md"}
	if !reflect.DeepEqual(transferred, wantTransferred) || len(completed) != 2 {
		t.Fatalf("expected only server-allowed files transferred/completed, got transferred=%v completed=%v", transferred, completed)
	}

	// Explicit --files .env, Makefile, and unknown extension reach server directly (bypassing folderExclusions).
	initNames, transferred, completed = nil, nil, nil
	explicit := newContextFileUploadBatchCommand(runtime)
	explicit.SetIn(strings.NewReader("yes\n"))
	explicit.SetArgs([]string{
		"--context-set", "set-dir",
		"--files", filepath.Join(folder, ".env"),
		"--files", filepath.Join(folder, "Makefile"),
		"--concurrency", "1",
	})
	if err := corecmd.ExecuteForTest(explicit); err != nil {
		t.Fatalf("explicit .env and Makefile batch failed: %v", err)
	}
	if !reflect.DeepEqual(initNames, []string{".env", "Makefile"}) || !reflect.DeepEqual(transferred, []string{".env", "Makefile"}) {
		t.Fatalf("explicit batch init=%v transferred=%v", initNames, transferred)
	}

	// Directory containing only excluded non-hidden files fails before upload_init.
	onlyExcluded := t.TempDir()
	if err := os.WriteFile(filepath.Join(onlyExcluded, "Thumbs.db"), []byte("junk"), 0600); err != nil {
		t.Fatal(err)
	}
	initNames = nil
	excludedCmd := newContextFileUploadBatchCommand(runtime)
	excludedCmd.SetIn(strings.NewReader("yes\n"))
	excludedCmd.SetArgs([]string{"--context-set", "set-dir", "--directory", onlyExcluded, "--concurrency", "1"})
	if err := corecmd.ExecuteForTest(excludedCmd); err == nil || len(initNames) != 0 {
		t.Fatalf("expected excluded-only directory to reject without uploads, err=%v init=%v", err, initNames)
	}

	// Excluded directory name skips all files in that directory.
	excludedDir := filepath.Join(t.TempDir(), "$RECYCLE.BIN")
	if err := os.Mkdir(excludedDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(excludedDir, "a.md"), []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	dirCmd := newContextFileUploadBatchCommand(runtime)
	dirCmd.SetIn(strings.NewReader("yes\n"))
	dirCmd.SetArgs([]string{"--context-set", "set-dir", "--directory", excludedDir, "--concurrency", "1"})
	if err := corecmd.ExecuteForTest(dirCmd); err == nil || len(initNames) != 0 {
		t.Fatalf("expected excluded directory name to reject without uploads, err=%v init=%v", err, initNames)
	}

	// Relative path (".", "./sub/..") and symlink pointing to an excluded directory must reject
	// BEFORE Dataset batch registration or file upload_init.
	const datasetSpace = "61a44510-4147-49eb-a4ba-dc8f69d9ca9b"
	subInsideExcluded := filepath.Join(excludedDir, "sub")
	if err := os.Mkdir(subInsideExcluded, 0700); err != nil {
		t.Fatal(err)
	}
	symlinkDir := filepath.Join(t.TempDir(), "visible-link")
	if err := os.Symlink(excludedDir, symlinkDir); err != nil {
		t.Fatal(err)
	}
	var batchCalls []string
	var batchTransfers int
	datasetRuntime := &contextRuntime{
		transfer: func(context.Context, contextUploadInput, map[string]any) error {
			batchTransfers++
			return nil
		},
		sessionFn: func(context.Context, string, []string) (contextSession, error) {
			return contextSession{invoke: func(_ context.Context, tool string, _ map[string]any) (transport.ToolCallResult, error) {
				batchCalls = append(batchCalls, tool)
				if tool == "context_file_capabilities" {
					return contextTestResult(t, caps), nil
				}
				t.Fatalf("excluded directory must not call %s", tool)
				return transport.ToolCallResult{}, nil
			}}, nil
		},
	}
	for _, tc := range []struct {
		name string
		wd   string
		dir  string
	}{
		{"relative dot inside excluded dir", excludedDir, "."},
		{"relative parent traversal into excluded dir", excludedDir, "./sub/.."},
		{"symlink to excluded dir", "", symlinkDir},
	} {
		t.Run(tc.name, func(t *testing.T) {
			batchCalls, batchTransfers = nil, 0
			if tc.wd != "" {
				t.Chdir(tc.wd)
			}
			got, exit := contextGuidanceRunRoot(t, datasetRuntime, "put-batch", "--context-set", datasetSpace, "--directory", tc.dir, "--yes")
			if exit != 3 || got["outcome"] != "failure" {
				t.Fatalf("expected validation rejection exit 3, got exit=%d body=%#v", exit, got)
			}
			if !reflect.DeepEqual(batchCalls, []string{"context_file_capabilities"}) || batchTransfers != 0 {
				t.Fatalf("excluded relative/symlink dir triggered unexpected writes: calls=%v transfers=%d", batchCalls, batchTransfers)
			}
		})
	}

	// Directory dry-run must not reject >1000 files before folderExclusions are fetched.
	t.Run("directory dry-run defers 1000-file dataset limit until folderExclusions", func(t *testing.T) {
		manyDir := t.TempDir()
		for i := range 1001 {
			name := fmt.Sprintf("f-%04d.md", i)
			if err := os.WriteFile(filepath.Join(manyDir, name), []byte("x"), 0600); err != nil {
				t.Fatal(err)
			}
		}
		dryRT := &contextRuntime{
			flags: &GlobalFlags{DryRun: true},
			sessionFn: func(context.Context, string, []string) (contextSession, error) {
				t.Fatal("dry-run must not open session")
				return contextSession{}, nil
			},
		}
		got, exit := contextGuidanceRunRoot(t, dryRT, "put-batch", "--context-set", datasetSpace, "--directory", manyDir, "--dry-run")
		if exit != 0 || got["outcome"] != "success" {
			t.Fatalf("directory dry-run should defer 1000-file check: exit=%d body=%#v", exit, got)
		}
		data := got["data"].(map[string]any)
		pending := fmt.Sprintf("%v", data["pendingCapabilityChecks"])
		if !strings.Contains(pending, "folderExclusions") || !strings.Contains(pending, "datasetBatchLimit1000") {
			t.Fatalf("missing pendingCapabilityChecks in dry-run preview: %#v", data)
		}
	})

	t.Run("invalid intermediate dir and symlink parent traversal never retarget", func(t *testing.T) {
		root := t.TempDir()
		realDir := filepath.Join(root, "real")
		if err := os.MkdirAll(realDir, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(realDir, "real.md"), []byte("real"), 0600); err != nil {
			t.Fatal(err)
		}

		// 1) Invalid intermediate segment: missing/../real MUST fail before any network/register/upload.
		// Construct raw path without filepath.Join so Go doesn't lexically clean it before passing to CLI.
		sep := string(filepath.Separator)
		invalidPath := root + sep + "missing-segment" + sep + ".." + sep + "real"
		noNetRT := &contextRuntime{
			sessionFn: func(context.Context, string, []string) (contextSession, error) {
				t.Fatal("invalid intermediate path must not open session")
				return contextSession{}, nil
			},
			transfer: func(context.Context, contextUploadInput, map[string]any) error {
				t.Fatal("invalid intermediate path must not transfer")
				return nil
			},
		}
		got, exit := contextGuidanceRunRoot(t, noNetRT, "put-batch", "--context-set", datasetSpace, "--directory", invalidPath, "--yes")
		if exit != 3 || got["outcome"] != "failure" {
			t.Fatalf("invalid intermediate dir must fail with exit 3, got exit=%d body=%#v", exit, got)
		}

		// 2) Never silently retarget symlink/.. to the link's lexical parent.
		// Place a decoy file in linkHolder, and point linkHolder/sym -> outer/$RECYCLE.BIN/leaf.
		// The intended parent is outer/$RECYCLE.BIN (excluded!), not linkHolder.
		linkHolder := filepath.Join(root, "holder")
		excludedParent := filepath.Join(root, "outer", "$RECYCLE.BIN")
		leafDir := filepath.Join(excludedParent, "leaf")
		for _, d := range []string{linkHolder, leafDir} {
			if err := os.MkdirAll(d, 0700); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.WriteFile(filepath.Join(linkHolder, "decoy.md"), []byte("decoy"), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(excludedParent, "trash.md"), []byte("trash"), 0600); err != nil {
			t.Fatal(err)
		}
		symExcluded := filepath.Join(linkHolder, "sym-to-leaf")
		if err := os.Symlink(leafDir, symExcluded); err != nil {
			t.Skipf("symlink unavailable: %v", err)
		}
		var calls []string
		transfers := 0
		excludedRT := &contextRuntime{
			transfer: func(context.Context, contextUploadInput, map[string]any) error {
				transfers++
				return nil
			},
			sessionFn: func(context.Context, string, []string) (contextSession, error) {
				return contextSession{invoke: func(_ context.Context, tool string, _ map[string]any) (transport.ToolCallResult, error) {
					calls = append(calls, tool)
					if tool == "context_file_capabilities" {
						return contextTestResult(t, map[string]any{
							"uploadAvailable":   true,
							"learningAvailable": true,
							"maxFileBytes":      int64(1024),
							"folderExclusions":  map[string]any{"directoryNames": []any{"$recycle.bin"}},
						}), nil
					}
					t.Fatalf("excluded symlink/.. target triggered unexpected tool %s", tool)
					return transport.ToolCallResult{}, nil
				}}, nil
			},
		}
		excludedPath := batchTestParentPath(t, noNetRT, datasetSpace, symExcluded, excludedParent)
		gotExcl, exitExcl := contextGuidanceRunRoot(t, excludedRT, "put-batch", "--context-set", datasetSpace, "--directory", excludedPath, "--yes")
		if exitExcl != 3 || gotExcl["outcome"] != "failure" || !reflect.DeepEqual(calls, []string{"context_file_capabilities"}) || transfers != 0 {
			t.Fatalf("symlink/.. to excluded target must reject with zero register/upload: exit=%d calls=%v transfers=%d body=%#v", exitExcl, calls, transfers, gotExcl)
		}

		// 3) Symlink + ".." pointing to valid target parent uploads ONLY target parent's file, never linkHolder's decoy.md.
		validParent := filepath.Join(root, "valid-outer", "target-parent")
		validLeaf := filepath.Join(validParent, "leaf")
		if err := os.MkdirAll(validLeaf, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(validParent, "target.md"), []byte("target"), 0600); err != nil {
			t.Fatal(err)
		}
		symValid := filepath.Join(linkHolder, "sym-valid")
		if err := os.Symlink(validLeaf, symValid); err != nil {
			t.Fatal(err)
		}
		var uploadedNames []string
		validRT := &contextRuntime{
			transfer: func(_ context.Context, input contextUploadInput, _ map[string]any) error {
				uploadedNames = append(uploadedNames, input.Name)
				return nil
			},
			sessionFn: func(context.Context, string, []string) (contextSession, error) {
				return contextSession{invoke: func(_ context.Context, tool string, args map[string]any) (transport.ToolCallResult, error) {
					switch tool {
					case "context_file_capabilities":
						return contextTestResult(t, map[string]any{"uploadAvailable": true, "learningAvailable": true, "maxFileBytes": int64(1024)}), nil
					case "context_file_upload_init":
						return contextTestResult(t, map[string]any{"uploadId": "u-1", "operationId": "op-1", "credentialsAvailable": true}), nil
					case "context_file_upload_complete":
						return contextTestResult(t, map[string]any{"operationId": "op-1", "phase": "SUCCEEDED"}), nil
					default:
						return transport.ToolCallResult{}, fmt.Errorf("unexpected tool %s", tool)
					}
				}}, nil
			},
		}
		validPath := batchTestParentPath(t, noNetRT, "set-non-dataset", symValid, validParent)
		gotValid, exitValid := contextGuidanceRunRoot(t, validRT, "put-batch", "--context-set", "set-non-dataset", "--directory", validPath, "--yes")
		if exitValid != 0 || gotValid["outcome"] != "success" || !reflect.DeepEqual(uploadedNames, []string{"target.md"}) {
			t.Fatalf("symlink/.. uploaded wrong target: exit=%d uploaded=%v body=%#v", exitValid, uploadedNames, gotValid)
		}

		// 4) Excluded alias symlink with trailing "/." or separator variants preserves requested alias exclusion
		// with zero registration/upload, while non-excluded alias with trailing "/." uploads the same real target.
		realDocs := filepath.Join(root, "real-docs")
		if err := os.MkdirAll(realDocs, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(realDocs, "allowed.md"), []byte("ok"), 0600); err != nil {
			t.Fatal(err)
		}
		excludedAlias := filepath.Join(root, "node_modules")
		if err := os.Symlink(realDocs, excludedAlias); err != nil {
			t.Fatal(err)
		}
		for _, variant := range []string{
			excludedAlias,
			excludedAlias + sep,
			excludedAlias + sep + ".",
			excludedAlias + sep + "." + sep,
			excludedAlias + sep + "." + sep + "." + sep,
		} {
			var aliasCalls []string
			aliasTransfers := 0
			aliasRT := &contextRuntime{
				transfer: func(context.Context, contextUploadInput, map[string]any) error {
					aliasTransfers++
					return nil
				},
				sessionFn: func(context.Context, string, []string) (contextSession, error) {
					return contextSession{invoke: func(_ context.Context, tool string, _ map[string]any) (transport.ToolCallResult, error) {
						aliasCalls = append(aliasCalls, tool)
						if tool == "context_file_capabilities" {
							return contextTestResult(t, map[string]any{
								"uploadAvailable":   true,
								"learningAvailable": true,
								"maxFileBytes":      int64(1024),
								"folderExclusions":  map[string]any{"directoryNames": []any{"node_modules"}},
							}), nil
						}
						t.Fatalf("excluded alias %q triggered unexpected tool %s", variant, tool)
						return transport.ToolCallResult{}, nil
					}}, nil
				},
			}
			gotAlias, exitAlias := contextGuidanceRunRoot(t, aliasRT, "put-batch", "--context-set", datasetSpace, "--directory", variant, "--yes")
			if exitAlias != 3 || gotAlias["outcome"] != "failure" || !reflect.DeepEqual(aliasCalls, []string{"context_file_capabilities"}) || aliasTransfers != 0 {
				t.Fatalf("excluded alias %q must reject with zero register/upload: exit=%d calls=%v transfers=%d body=%#v", variant, exitAlias, aliasCalls, aliasTransfers, gotAlias)
			}
		}

		allowedAlias := filepath.Join(root, "docs-alias")
		if err := os.Symlink(realDocs, allowedAlias); err != nil {
			t.Fatal(err)
		}
		uploadedNames = nil
		gotAllowedAlias, exitAllowedAlias := contextGuidanceRunRoot(t, validRT, "put-batch", "--context-set", "set-non-dataset", "--directory", allowedAlias+sep+"."+sep, "--yes")
		if exitAllowedAlias != 0 || gotAllowedAlias["outcome"] != "success" || !reflect.DeepEqual(uploadedNames, []string{"allowed.md"}) {
			t.Fatalf("allowed alias with trailing /. failed: exit=%d uploaded=%v body=%#v", exitAllowedAlias, uploadedNames, gotAllowedAlias)
		}
	})

	t.Run("filtered dataset 1000 allowed vs 1001 rejected with zero register and transfer", func(t *testing.T) {
		dir := t.TempDir()
		for i := range 1000 {
			if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("doc-%04d.md", i)), []byte("x"), 0600); err != nil {
				t.Fatal(err)
			}
		}
		for _, extra := range []string{"thumbs.db", "desktop.ini"} {
			if err := os.WriteFile(filepath.Join(dir, extra), []byte("x"), 0600); err != nil {
				t.Fatal(err)
			}
		}

		// Case A: exclude 1 of 1002 -> 1001 remain -> rejected with ZERO batch registration and ZERO transfer.
		var calls1001 []string
		transfers1001 := 0
		rt1001 := &contextRuntime{
			transfer: func(context.Context, contextUploadInput, map[string]any) error {
				transfers1001++
				return nil
			},
			sessionFn: func(context.Context, string, []string) (contextSession, error) {
				return contextSession{invoke: func(_ context.Context, tool string, _ map[string]any) (transport.ToolCallResult, error) {
					calls1001 = append(calls1001, tool)
					if tool == "context_file_capabilities" {
						return contextTestResult(t, map[string]any{
							"uploadAvailable":   true,
							"learningAvailable": true,
							"maxFileBytes":      int64(1024),
							"folderExclusions":  map[string]any{"fileNames": []any{"thumbs.db"}},
						}), nil
					}
					t.Fatalf("1001 filtered files must not invoke %s", tool)
					return transport.ToolCallResult{}, nil
				}}, nil
			},
		}
		got1001, exit1001 := contextGuidanceRunRoot(t, rt1001, "put-batch", "--context-set", datasetSpace, "--directory", dir, "--yes")
		if exit1001 != 3 || got1001["outcome"] != "failure" || !reflect.DeepEqual(calls1001, []string{"context_file_capabilities"}) || transfers1001 != 0 {
			t.Fatalf("1001 boundary failed: exit=%d calls=%v transfers=%d body=%#v", exit1001, calls1001, transfers1001, got1001)
		}

		// Case B: exclude both thumbs.db and desktop.ini -> exactly 1000 remain -> passes 1000-file limit and reaches batch registration with 1000 entries.
		registeredCount := 0
		rt1000 := &contextRuntime{
			transfer: func(context.Context, contextUploadInput, map[string]any) error { return nil },
			sessionFn: func(context.Context, string, []string) (contextSession, error) {
				return contextSession{invoke: func(_ context.Context, tool string, args map[string]any) (transport.ToolCallResult, error) {
					switch tool {
					case "context_file_capabilities":
						return contextTestResult(t, map[string]any{
							"uploadAvailable":   true,
							"learningAvailable": true,
							"maxFileBytes":      int64(1024),
							"folderExclusions":  map[string]any{"fileNames": []any{"thumbs.db", "desktop.ini"}},
						}), nil
					case "context_file_batch_register":
						items, _ := args["files"].([]any)
						registeredCount = len(items)
						// Stop cleanly after verifying the exact 1000-file registration payload.
						return contextTestResult(t, map[string]any{"success": false, "errorCode": "STOP_AFTER_REGISTER_VERIFY", "errorMsg": "verified 1000"}), nil
					default:
						t.Fatalf("unexpected tool %s", tool)
						return transport.ToolCallResult{}, nil
					}
				}}, nil
			},
		}
		got1000, exit1000 := contextGuidanceRunRoot(t, rt1000, "put-batch", "--context-set", datasetSpace, "--directory", dir, "--yes")
		if exit1000 != 1 || registeredCount != 1000 || got1000["error"].(map[string]any)["upstream_code"] != "STOP_AFTER_REGISTER_VERIFY" {
			t.Fatalf("1000 boundary should reach registration with 1000 files: exit=%d registered=%d body=%#v", exit1000, registeredCount, got1000)
		}
	})
}

func TestCrossPlatformCoverageContextFileUploadServerAllowAndRejectWithoutLocalTypeGate(t *testing.T) {
	dir := t.TempDir()
	files := []string{".env", ".ENV", "Makefile", "makefile", "README", "prod.env", "sample.unknownext", "mismatch.png"}
	for _, name := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("PLAIN_TEXT_CONTENT=1\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	// Legacy capability payload missing formatLimits and directTextFileNames.
	legacyCaps := map[string]any{
		"uploadAvailable":   true,
		"learningAvailable": true,
		"maxFileBytes":      int64(1024),
	}
	for _, name := range files {
		for _, allow := range []bool{true, false} {
			mode := "reject"
			if allow {
				mode = "allow"
			}
			t.Run(name+"/"+mode, func(t *testing.T) {
				initCalls, transferCalls, completeCalls := 0, 0, 0
				var sentName, sentContentType string
				var sentSize int64
				runtime := &contextRuntime{
					transfer: func(context.Context, contextUploadInput, map[string]any) error {
						transferCalls++
						return nil
					},
					sessionFn: func(context.Context, string, []string) (contextSession, error) {
						return contextSession{invoke: func(_ context.Context, tool string, args map[string]any) (transport.ToolCallResult, error) {
							switch tool {
							case "context_file_capabilities":
								return contextTestResult(t, legacyCaps), nil
							case "context_file_upload_init":
								initCalls++
								sentName = stringMapValue(args, "originalName")
								sentContentType = stringMapValue(args, "declaredContentType")
								sentSize, _ = args["byteSize"].(int64)
								if !allow {
									return contextTestResult(t, map[string]any{
										"success":   false,
										"errorCode": "FILE_UNSUPPORTED_FORMAT",
										"errorMsg":  "format rejected by server",
									}), nil
								}
								return contextTestResult(t, map[string]any{"uploadId": "u1", "operationId": "op1", "credentialsAvailable": true}), nil
							case "context_file_upload_complete":
								completeCalls++
								return contextTestResult(t, map[string]any{"operationId": "op1", "phase": "SUCCEEDED"}), nil
							default:
								return transport.ToolCallResult{}, fmt.Errorf("unexpected tool %s", tool)
							}
						}}, nil
					},
				}
				cmd := newContextFileUploadCommand(runtime)
				cmd.SetIn(strings.NewReader("yes\n"))
				cmd.SetArgs([]string{"--context-set", "set-server-gate", "--file", filepath.Join(dir, name)})
				err := corecmd.ExecuteForTest(cmd)
				if initCalls != 1 || sentName != name || sentSize != int64(len("PLAIN_TEXT_CONTENT=1\n")) || sentContentType == "" {
					t.Fatalf("expected upload_init with protocol metadata for %s, got init=%d name=%q size=%d ct=%q err=%v", name, initCalls, sentName, sentSize, sentContentType, err)
				}
				if allow {
					if err != nil || transferCalls != 1 || completeCalls != 1 {
						t.Fatalf("expected server-allowed %s to complete, err=%v transfer=%d complete=%d", name, err, transferCalls, completeCalls)
					}
					return
				}
				var typed *apperrors.Error
				if !errors.As(err, &typed) || typed.ServerDiag.ServerErrorCode != "FILE_UNSUPPORTED_FORMAT" || transferCalls != 0 || completeCalls != 0 {
					t.Fatalf("expected server rejection to stop transfer/complete and preserve error, err=%+v transfer=%d complete=%d", err, transferCalls, completeCalls)
				}
			})
		}
	}
}
