package app

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/testseam"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/transport"
)

func TestCrossPlatformCoverageContextFileBatchDefaultTransfer(t *testing.T) {
	const host = "sh-dualstack.trans.dingtalk.com"
	const contents = "test upload bytes"
	for _, redirect := range []bool{false, true} {
		t.Run(fmt.Sprintf("redirect=%t", redirect), func(t *testing.T) {
			var requests atomic.Int32
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests.Add(1)
				body, err := io.ReadAll(r.Body)
				if err != nil || string(body) != contents || r.Method != http.MethodPut || r.Host != host || r.URL.Path != "/object" {
					t.Errorf("unexpected transfer: %s %s %s %q %v", r.Method, r.Host, r.URL.Path, body, err)
				}
				if redirect {
					w.Header().Set("Location", "https://"+host+"/redirected")
					w.WriteHeader(http.StatusFound)
					return
				}
				w.WriteHeader(http.StatusOK)
			}))
			t.Cleanup(server.Close)
			dialer := &tls.Dialer{Config: server.Client().Transport.(*http.Transport).TLSClientConfig}
			localTransport := &http.Transport{DialTLSContext: func(ctx context.Context, network, address string) (net.Conn, error) {
				if address != host+":443" {
					return nil, fmt.Errorf("unexpected destination %s", address)
				}
				return dialer.DialContext(ctx, network, server.Listener.Addr().String())
			}}
			testseam.Swap(t, &http.DefaultTransport, http.RoundTripper(localTransport))
			var completes atomic.Int32
			runtime := contextStubSession(t, func(tool string, args map[string]any) (transport.ToolCallResult, error) {
				switch tool {
				case "context_file_capabilities":
					return contextTestResult(t, contextTestCapabilities()), nil
				case "context_file_upload_init":
					if args["originalName"] != "sample.txt" {
						t.Errorf("directory submitted a wrong file: %v", args)
					}
					meta := contextUploadMeta()
					meta["uploadUrl"] = "https://" + host + "/object"
					meta["uploadId"], meta["operationId"] = "ticket", "operation"
					return contextTestResult(t, meta), nil
				case "context_file_upload_complete":
					completes.Add(1)
					return contextTestResult(t, map[string]any{"operationId": "operation", "phase": "PENDING"}), nil
				default:
					return transport.ToolCallResult{}, fmt.Errorf("unexpected tool: %s", tool)
				}
			})
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "sample.txt"), []byte(contents), 0600); err != nil {
				t.Fatal(err)
			}
			got, _ := contextGuidanceRunRoot(t, runtime, "put-batch", "--context-set", "set-a", "--directory", dir, "--yes")
			if requests.Load() != 1 {
				t.Fatalf("expected a single transfer, got %d: %v", requests.Load(), got)
			}
			if redirect {
				if completes.Load() != 0 || got["outcome"] != "failure" {
					t.Fatalf("redirect finalized an unconfirmed upload: %v", got)
				}
			} else if completes.Load() != 1 || got["outcome"] != "pending" {
				t.Fatalf("submission did not preserve pending state: %v", got)
			}
		})
	}
}

func TestCrossPlatformCoverageContextFileBatchValidatesSelectionAndSession(t *testing.T) {
	for _, args := range [][]string{
		{"put-batch", "--context-set", "a,b", "--files", "file", "--yes"},
		{"put-batch", "--context-set", "set-a", "--directory", filepath.Join(t.TempDir(), "missing"), "--yes"},
		{"put-batch", "--context-set", "set-a", "--directory", t.TempDir(), "--yes"},
		{"task", "status-batch", "--operation-ids", "a,a"},
		{"task", "status-batch", "--operation-ids", "bad ID"},
	} {
		runtime := contextStubSession(t, func(string, map[string]any) (transport.ToolCallResult, error) {
			t.Fatal("invalid batch contacted MCP")
			return transport.ToolCallResult{}, nil
		})
		if got, exit := contextGuidanceRunRoot(t, runtime, args...); exit == 0 || got["outcome"] != "failure" {
			t.Fatalf("invalid selection accepted: %v", got)
		}
	}
	if err := validateContextFileBatch(nil, "files", filepath.Clean); err == nil {
		t.Fatal("empty batch accepted")
	}
	missing := errors.New("fixture transport unavailable")
	broken := &contextRuntime{sessionFn: func(context.Context, string, []string) (contextSession, error) { return contextSession{}, missing }}
	if _, err := broken.uploadContextFileBatch(t.Context(), "set-a", []string{"file"}, 1, io.Discard); !errors.Is(err, missing) {
		t.Fatal(err)
	}
	if got, exit := contextGuidanceRunRoot(t, broken, "task", "status-batch", "--operation-ids", "valid"); exit == 0 || got["outcome"] != "failure" {
		t.Fatalf("failed status session reported success: %v", got)
	}
	broken = contextStubSession(t, func(string, map[string]any) (transport.ToolCallResult, error) {
		return transport.ToolCallResult{}, missing
	})
	if _, err := broken.uploadContextFileBatch(t.Context(), "set-a", []string{"file"}, 1, io.Discard); !errors.Is(err, missing) {
		t.Fatal(err)
	}
}

func TestCrossPlatformCoverageContextFileOperationRechecksOnlyOriginalTask(t *testing.T) {
	for _, tc := range []struct {
		name      string
		phase     string
		lookupErr bool
	}{
		{"failed original task", "FAILED", false},
		{"unavailable original task", "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			file := filepath.Join(t.TempDir(), "sample.txt")
			if err := os.WriteFile(file, []byte("sample"), 0600); err != nil {
				t.Fatal(err)
			}
			var lookups, begins atomic.Int32
			runtime := contextStubSession(t, func(tool string, args map[string]any) (transport.ToolCallResult, error) {
				switch tool {
				case "context_file_capabilities":
					return contextTestResult(t, contextTestCapabilities()), nil
				case "context_file_upload_init":
					begins.Add(1)
					return contextTestResult(t, map[string]any{"uploadId": "ticket", "operationId": "original"}), nil
				case "context_file_upload_complete":
					return transport.ToolCallResult{}, apperrors.NewAPI("response unavailable", apperrors.WithReason("published_mcp_execution_unknown"))
				case "context_file_operation_get":
					lookups.Add(1)
					if args["operationId"] != "original" {
						t.Errorf("queried a different task: %v", args)
					}
					if tc.lookupErr {
						return transport.ToolCallResult{}, errors.New("status unavailable")
					}
					return contextTestResult(t, map[string]any{"phase": tc.phase, "operationId": "original", "errorCode": "SCAN_REJECTED"}), nil
				default:
					return transport.ToolCallResult{}, fmt.Errorf("unexpected tool: %s", tool)
				}
			})
			runtime.transfer = func(context.Context, contextUploadInput, map[string]any) error { return nil }
			var progress strings.Builder
			_, err := runtime.uploadContextFileBatch(t.Context(), "set-a", []string{file}, 1, &progress)
			typed := requireContextReason(t, err, "context_file_batch_unconfirmed")
			if lookups.Load() != 1 || begins.Load() != 1 {
				t.Fatalf("recovery read %d or started %d sessions", lookups.Load(), begins.Load())
			}
			if tc.lookupErr {
				if len(typed.Details["unknown"].([]output.PartialUnknownEntry)) != 1 || !strings.Contains(progress.String(), "待核对") {
					t.Fatalf("read failure lost unknown task: %v %s", typed.Details, &progress)
				}
			} else if len(typed.Details["failed"].([]output.PartialFailedEntry)) != 1 {
				t.Fatalf("terminal failure not recorded: %v", typed.Details)
			}
		})
	}
	for _, tc := range []struct{ operation, phase string }{{"different", "SUCCEEDED"}, {"original", "UNKNOWN"}} {
		session := contextSession{invoke: func(context.Context, string, map[string]any) (transport.ToolCallResult, error) {
			return contextTestResult(t, map[string]any{"operationId": tc.operation, "phase": tc.phase}), nil
		}}
		if _, err := contextFileBatchOperation(t.Context(), session, "original"); err == nil {
			t.Fatalf("accepted invalid read: %+v", tc)
		}
		observed := map[string]any{"operationId": "original", "phase": "PENDING"}
		recovery := contextBatchUploadRecovery{operationID: "original", complete: map[string]any{"operationId": "original"}}
		if got := reconcileContextFileBatchUpload(t.Context(), session, recovery, observed); got != nil {
			t.Fatalf("accepted invalid write receipt: %v", got)
		}
	}
	if got := reconcileContextFileBatchUpload(t.Context(), contextSession{}, contextBatchUploadRecovery{}, map[string]any{"phase": "PENDING"}); got != nil {
		t.Fatalf("untransferred object was confirmed: %v", got)
	}
}

func TestCrossPlatformCoverageContextPutPreservesRulesAndRejectsFailedCreate(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "sample.txt")
	if err := os.WriteFile(file, []byte("sample"), 0600); err != nil {
		t.Fatal(err)
	}
	args := []string{"put", "--name", "New space", "--file", file, "--wiki-learning-instructions", `{"wikiInstructions":"Keep decisions"}`, "--yes"}
	preview := contextStubSession(t, func(string, map[string]any) (transport.ToolCallResult, error) {
		t.Fatal("dry run contacted MCP")
		return transport.ToolCallResult{}, nil
	})
	preview.flags = &GlobalFlags{DryRun: true}
	got, exit := contextGuidanceRunRoot(t, preview, args...)
	data, _ := got["data"].(map[string]any)
	rules, _ := data[contextWikiRulesKey].(map[string]any)
	if exit != 0 || data["executed"] != false || rules["wikiInstructions"] != "Keep decisions" {
		t.Fatalf("dry run lost the requested rules: %v", got)
	}

	var calls []string
	failed := contextStubSession(t, func(tool string, params map[string]any) (transport.ToolCallResult, error) {
		calls = append(calls, tool)
		switch tool {
		case "context_file_capabilities":
			return contextTestResult(t, contextTestCapabilities()), nil
		case contextCompleteCreateTool:
			return contextTestResult(t, map[string]any{"contextSetId": "set-a", "status": "FAILED"}), nil
		default:
			t.Fatalf("upload continued after a rejected space creation: %s %v", tool, params)
			return transport.ToolCallResult{}, nil
		}
	})
	got, exit = contextGuidanceRunRoot(t, failed, args...)
	if exit == 0 || len(calls) != 2 || !strings.Contains(fmt.Sprint(got["error"]), "context_file_response_invalid") {
		t.Fatalf("rejected space creation lost its failure: %v, calls=%v", got, calls)
	}
}

func TestCrossPlatformCoverageContextFileRetryRejectsChangedInput(t *testing.T) {
	dir := t.TempDir()
	before := filepath.Join(dir, "before.txt")
	after := filepath.Join(dir, "after.txt")
	for _, file := range []string{before, after} {
		if err := os.WriteFile(file, []byte("sample"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	original, err := os.Stat(before)
	if err != nil {
		t.Fatal(err)
	}
	runtime := contextStubSession(t, func(string, map[string]any) (transport.ToolCallResult, error) {
		t.Fatal("changed input entered MCP session")
		return transport.ToolCallResult{}, nil
	})
	recovery := &contextBatchUploadRecovery{fileInfo: original}
	_, err = runtime.uploadContextFileWithSession(t.Context(), map[string]any{"contextSetId": "set-a", "file": after}, nil, recovery)
	if err == nil || !strings.Contains(err.Error(), "文件已变化") || recovery.fileInfo != original {
		t.Fatalf("changed input modified the recovery receipt: %v, %+v", err, recovery)
	}
}

func TestCrossPlatformCoverageContextFileBatchUnconfirmedWriteReceipts(t *testing.T) {
	for _, tc := range []struct {
		name        string
		initUnknown bool
		completeErr error
		replyID     string
		wantLookups int
		wantOutcome string
	}{
		{"lost init reply", true, nil, "", 0, "unknown"},
		{"expired credential", false, apperrors.NewAPI("expired", apperrors.WithServerDiag(apperrors.ServerDiagnostics{ServerErrorCode: "FILE_UPLOAD_EXPIRED"})), "", 1, "failed"},
		{"different operation", false, nil, "unrelated", 1, "failed"},
		{"local completion error", false, errors.New("fixture failed"), "", 0, "failed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			file := filepath.Join(t.TempDir(), "sample.txt")
			if err := os.WriteFile(file, []byte("sample"), 0600); err != nil {
				t.Fatal(err)
			}
			var lookups atomic.Int32
			runtime := contextStubSession(t, func(tool string, params map[string]any) (transport.ToolCallResult, error) {
				switch tool {
				case "context_file_capabilities":
					return contextTestResult(t, contextTestCapabilities()), nil
				case "context_file_upload_init":
					if tc.initUnknown {
						return transport.ToolCallResult{}, apperrors.NewAPI("init response unavailable", apperrors.WithReason("published_mcp_execution_unknown"))
					}
					return contextTestResult(t, map[string]any{"uploadId": "ticket", "operationId": "original"}), nil
				case "context_file_upload_complete":
					if tc.initUnknown {
						t.Error("an unconfirmed init was completed")
					}
					if tc.completeErr != nil {
						return transport.ToolCallResult{}, tc.completeErr
					}
					return contextTestResult(t, map[string]any{"operationId": tc.replyID, "phase": "SUCCEEDED"}), nil
				case "context_file_operation_get":
					lookups.Add(1)
					if params["operationId"] != "original" {
						t.Errorf("queried an unrelated task: %v", params)
					}
					return contextTestResult(t, map[string]any{"operationId": "original", "phase": "FAILED"}), nil
				default:
					return transport.ToolCallResult{}, fmt.Errorf("unexpected tool: %s", tool)
				}
			})
			runtime.transfer = func(context.Context, contextUploadInput, map[string]any) error { return nil }
			result, err := runtime.uploadContextFileBatch(t.Context(), "set-a", []string{file}, 1, io.Discard)
			typed := requireContextReason(t, err, "context_file_batch_unconfirmed")
			failed, _ := typed.Details["failed"].([]output.PartialFailedEntry)
			unknown, _ := typed.Details["unknown"].([]output.PartialUnknownEntry)
			if result != nil || int(lookups.Load()) != tc.wantLookups {
				t.Fatalf("unexpected result or task lookups: %v, %d", result, lookups.Load())
			}
			if tc.wantOutcome == "unknown" {
				if len(failed) != 0 || len(unknown) != 1 || unknown[0].ID != file {
					t.Fatalf("lost init receipt did not preserve the file in unknown: %v", typed.Details)
				}
			} else if len(failed) != 1 || len(unknown) != 0 {
				t.Fatalf("a rejected receipt was not recorded as failed: %v", typed.Details)
			}
		})
	}
}

type contextBatchProgressWriter func(string)

func (w contextBatchProgressWriter) Write(p []byte) (int, error) {
	w(string(p))
	return len(p), nil
}

func TestCrossPlatformCoverageContextFileBatchCancelsRetryWaitingForSlot(t *testing.T) {
	dir := t.TempDir()
	files := []string{filepath.Join(dir, "expired.txt"), filepath.Join(dir, "active.txt")}
	for _, path := range files {
		if err := os.WriteFile(path, []byte("sample"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	deadline, stop := context.WithTimeout(t.Context(), 5*time.Second)
	defer stop()
	ctx, cancel := context.WithCancel(deadline)
	defer cancel()
	active := make(chan struct{})
	retryDone := make(chan struct{})
	var expiringInits, completed atomic.Int32
	runtime := contextStubSession(t, func(tool string, args map[string]any) (transport.ToolCallResult, error) {
		switch tool {
		case "context_file_capabilities":
			return contextTestResult(t, contextTestCapabilities()), nil
		case "context_file_upload_init":
			name := stringMapValue(args, "originalName")
			operation := strings.TrimSuffix(name, ".txt")
			ticket := map[string]any{"uploadId": operation, "operationId": operation}
			if name == "expired.txt" {
				expiringInits.Add(1)
				ticket["expiresAt"] = time.Now().Add(-time.Minute).UnixMilli()
			}
			return contextTestResult(t, ticket), nil
		case "context_file_operation_get":
			if args["operationId"] != "expired" {
				t.Errorf("unexpected recovery: %v", args)
			}
			select {
			case <-active:
				cancel() // The second file holds the only slot.
			case <-deadline.Done():
				return transport.ToolCallResult{}, deadline.Err()
			}
			return contextTestResult(t, map[string]any{"operationId": "expired", "phase": "FAILED", "errorCode": "FILE_UPLOAD_EXPIRED"}), nil
		case "context_file_upload_complete":
			completed.Add(1)
			return transport.ToolCallResult{}, errors.New("completion forbidden after cancellation")
		}
		return transport.ToolCallResult{}, fmt.Errorf("unexpected MCP tool %s", tool)
	})
	runtime.transfer = func(_ context.Context, input contextUploadInput, _ map[string]any) error {
		if input.Name == "expired.txt" {
			return contextUploadFailure("upload credentials expired or missing expiry")
		}
		close(active)
		select {
		case <-retryDone:
			return context.Canceled
		case <-deadline.Done():
			return deadline.Err()
		}
	}
	progress := contextBatchProgressWriter(func(message string) {
		if strings.Contains(message, "expired.txt") && strings.Contains(message, "接入未确认，查看本项回执") {
			close(retryDone) // Keep the slot occupied until the canceled retry exits.
		}
	})
	got, err := runtime.uploadContextFileBatch(ctx, "set-a", files, 1, progress)
	failure := requireContextReason(t, err, "context_file_batch_unconfirmed")
	failed, _ := failure.Details["failed"].([]output.PartialFailedEntry)
	select {
	case <-retryDone:
	default:
		t.Fatal("the queued retry did not report cancellation")
	}
	if got != nil || expiringInits.Load() != 1 || completed.Load() != 0 || deadline.Err() != nil || len(failed) == 0 || failed[0].ID != files[0] {
		t.Fatalf("cancellation allowed a second upload or lost its failure: result=%v, error=%v, inits=%d, writes=%d, failed=%v", got, err, expiringInits.Load(), completed.Load(), failed)
	}
}

func TestCrossPlatformCoverageContextBatchRejectsRepeatedUnconfirmedOperation(t *testing.T) {
	unknown := apperrors.NewAPI("上传接入未确认", apperrors.WithReason("published_mcp_execution_unknown"),
		apperrors.WithDetails(map[string]any{"operationId": "duplicate-operation"}))
	rows := []contextFileBatchResult{
		{value: map[string]any{"operationId": "finished", "phase": "SUCCEEDED"}},
		{err: unknown},
		{err: unknown},
	}
	got, err := contextFileBatchOutput([]string{"finished.md", "first.md", "second.md"}, rows, true)
	if got != nil || err == nil || !strings.Contains(err.Error(), "duplicate-operation") {
		t.Fatalf("inconsistent batch receipts escaped validation: %v, %v", got, err)
	}
}
