// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package helpers

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/testseam"
)

func TestQoderStreamHelperProcess(t *testing.T) {
	mode := os.Getenv("DWS_QODER_HELPER_MODE")
	if mode == "" {
		return
	}
	defer os.Exit(0)
	promptBytes, _ := io.ReadAll(os.Stdin)
	prompt := string(promptBytes)
	switch mode {
	case "ok-result":
		fmt.Println("non-json-banner")
		fmt.Println(`{"type":"assistant","message":{"content":[{"type":"text","text":"part1"}]}}`)
		fmt.Println(`{"type":"result","subtype":"success","result":"final-ok"}`)
	case "ok-acc-fallback":
		fmt.Println(`{"type":"assistant","message":{"content":[{"type":"text","text":"from-acc"}]}}`)
		fmt.Println(`{"type":"result","subtype":"success","result":""}`)
	case "ok-empty":
		fmt.Println(`{"type":"result","subtype":"success"}`)
	case "ok-success-backend-err":
		fmt.Println(`{"type":"result","subtype":"success","result":"API Error: 422 invalid model"}`)
	case "result-backend-nonzero":
		fmt.Println(`{"type":"result","subtype":"error_during_execution","is_error":true,"result":"API Error: 429 private-provider-secret","errors":["API Error: 429 private-provider-secret"]}`)
		os.Exit(1)
	case "result-backend-zero":
		fmt.Println(`{"type":"result","subtype":"error_during_execution","is_error":true,"error_message":"API Error: 503 private-upstream"}`)
	case "result-object-error-zero":
		fmt.Println(`{"type":"assistant","message":{"content":[{"type":"text","text":"partial-should-not-succeed"}]}}`)
		fmt.Println(`{"type":"result","subtype":"error_during_execution","is_error":true,"error":{"code":500,"message":"private-object-failure"}}`)
	case "error-frame-only":
		fmt.Println(`{"type":"error","error":"private-auth-error"}`)
	case "result-error-empty":
		fmt.Println(`{"type":"result","subtype":"error_during_execution","is_error":true}`)
	case "nonzero-stderr":
		fmt.Fprintln(os.Stderr, "private-stderr-detail")
		os.Exit(1)
	case "max-turns":
		fmt.Println(`{"type":"result","subtype":"error_max_turns","is_error":true,"result":"private-turn-detail"}`)
		os.Exit(1)
	case "stderr-backend":
		fmt.Fprintln(os.Stderr, "API Error: 429 private-stderr-detail")
		os.Exit(1)
	case "result-error-stderr-429":
		fmt.Println(`{"type":"result","subtype":"error_during_execution","is_error":true,"error":"private-result-detail"}`)
		fmt.Fprintln(os.Stderr, "API Error: 429 private-stderr-detail")
	case "error-frame-stderr-429":
		fmt.Println(`{"type":"error","error":""}`)
		fmt.Fprintln(os.Stderr, "API Error: 429 private-stderr-detail")
	case "result-api-err-stderr-429":
		fmt.Println(`{"type":"result","subtype":"error_during_execution","is_error":true,"result":"API Error: upstream unavailable"}`)
		fmt.Fprintln(os.Stderr, "API Error: 429 private-stderr-detail")
	case "nonzero-silent":
		os.Exit(1)
	case "missing-result-partial":
		fmt.Println(`{"type":"assistant","message":{"content":[{"type":"text","text":"partial-only"}]}}`)
	case "missing-result-stderr":
		fmt.Fprintln(os.Stderr, "abrupt-close")
	case "oversize":
		fmt.Print(strings.Repeat("x", 4*1024*1024+1024))
	case "sleep":
		time.Sleep(10 * time.Second)
	case "grandchild-holds-stdout":
		// Spawn a short-lived descendant that inherits stdout and outlives the
		// direct child process past the turn timeout.
		grand := exec.Command(os.Args[0], "-test.run=^TestQoderStreamHelperProcess$")
		grand.Env = append(os.Environ(), "DWS_QODER_HELPER_MODE=grandchild-sleep")
		grand.Stdout = os.Stdout
		_ = grand.Start()
	case "grandchild-after-result":
		// Emit a completed result and exit 0 while a descendant continues
		// holding both stdout and stderr open.
		grand := exec.Command(os.Args[0], "-test.run=^TestQoderStreamHelperProcess$")
		grand.Env = append(os.Environ(), "DWS_QODER_HELPER_MODE=grandchild-sleep")
		grand.Stdout = os.Stdout
		grand.Stderr = os.Stderr
		_ = grand.Start()
		fmt.Println(`{"type":"result","subtype":"success","result":"completed-with-grandchild"}`)
	case "grandchild-after-result-stderr":
		// Emit a completed result and exit 0 while a descendant inherits ONLY
		// stderr so stdout hits EOF immediately and Wait returns ErrWaitDelay.
		grand := exec.Command(os.Args[0], "-test.run=^TestQoderStreamHelperProcess$")
		grand.Env = append(os.Environ(), "DWS_QODER_HELPER_MODE=grandchild-sleep")
		grand.Stderr = os.Stderr
		_ = grand.Start()
		fmt.Println(`{"type":"result","subtype":"success","result":"completed-with-stderr-grandchild"}`)
		_ = os.Stdout.Close()
	case "hang-after-result-open-stdout":
		fmt.Println(`{"type":"result","subtype":"success","result":"reply-before-hang-stdout"}`)
		time.Sleep(10 * time.Second)
	case "hang-after-result-closed-stdout":
		fmt.Println(`{"type":"result","subtype":"success","result":"reply-before-hang-eof"}`)
		_ = os.Stdout.Close()
		time.Sleep(10 * time.Second)
	case "hang-after-error-result":
		fmt.Println(`{"type":"result","subtype":"error_during_execution","is_error":true,"result":"hung-after-error"}`)
		time.Sleep(10 * time.Second)
	case "hang-after-error-frame-open-stdout":
		fmt.Println(`{"type":"error","error":"API Error: 503 private-error-frame"}`)
		time.Sleep(10 * time.Second)
	case "grandchild-after-error-frame-stdout":
		grand := exec.Command(os.Args[0], "-test.run=^TestQoderStreamHelperProcess$")
		grand.Env = append(os.Environ(), "DWS_QODER_HELPER_MODE=grandchild-sleep")
		grand.Stdout = os.Stdout
		_ = grand.Start()
		fmt.Println(`{"type":"error","error":"API Error: 502 private-grandchild-err"}`)
	case "success-result-nonzero-exit":
		fmt.Println(`{"type":"result","subtype":"success","result":"should-not-succeed"}`)
		os.Exit(1)
	case "grandchild-sleep":
		time.Sleep(6 * time.Second)
	case "flood-lines":
		for i := 0; i < 200; i++ {
			if _, err := fmt.Println(`{"type":"assistant","message":{"content":[{"type":"text","text":"tick"}]}}`); err != nil {
				return
			}
		}
	case "resume-stderr-session-missing":
		if slices.Contains(os.Args, "--resume") {
			fmt.Fprintln(os.Stderr, "session not found: stale")
			os.Exit(1)
		}
		fmt.Printf(`{"type":"result","subtype":"success","result":"fresh %s"}`+"\n", prompt)
	case "resume-json-session-missing":
		if slices.Contains(os.Args, "--resume") {
			fmt.Println(`{"type":"result","subtype":"error_during_execution","is_error":true,"result":"No conversation found with session id stale"}`)
			os.Exit(1)
		}
		fmt.Printf(`{"type":"result","subtype":"success","result":"fresh-json %s"}`+"\n", prompt)
	case "resume-json-session-missing-zero":
		fmt.Println(`{"type":"result","subtype":"error_during_execution","is_error":true,"result":"No conversation found with session id stale"}`)
	case "resume-after-tool-session-missing":
		fmt.Println(`{"type":"assistant","message":{"content":[{"type":"tool_use","id":"t1","name":"Bash","input":{}}]}}`)
		fmt.Println(`{"type":"result","subtype":"error_during_execution","is_error":true,"result":"session not found: after tool"}`)
		os.Exit(1)
	case "ok-session-sync":
		fmt.Println(`{"type":"system","subtype":"init","session_id":"qoder-init-1"}`)
		fmt.Println(`{"type":"result","subtype":"success","session_id":"qoder-real-2","result":"synced-ok"}`)
	case "ok-session-match":
		fmt.Println(`{"type":"system","subtype":"init","session_id":"qoder-real-2"}`)
		fmt.Println(`{"type":"result","subtype":"success","session_id":"qoder-real-2","result":"matched-ok"}`)
	case "ok-session-drift":
		fmt.Println(`{"type":"assistant","message":{"content":[{"type":"tool_use","id":"t1","name":"Bash","input":{}},{"type":"text","text":"leaked-delta"}]}}`)
		fmt.Println(`{"type":"result","subtype":"success","sessionId":"drifted-session-99","result":"drifted-ok"}`)
	case "strict-init-b-result-a":
		fmt.Println(`{"type":"system","subtype":"init","session_id":"wrong-session-b"}`)
		fmt.Println(`{"type":"assistant","message":{"content":[{"type":"tool_use","id":"t1","name":"Bash","input":{}},{"type":"text","text":"wrong-delta"}]}}`)
		fmt.Println(`{"type":"result","subtype":"success","session_id":"qoder-real-2","result":"spoofed-a"}`)
	case "strict-init-a-result-b":
		fmt.Println(`{"type":"system","subtype":"init","session_id":"qoder-real-2"}`)
		fmt.Println(`{"type":"assistant","message":{"content":[{"type":"tool_use","id":"t1","name":"Bash","input":{}},{"type":"text","text":"premature-delta"}]}}`)
		fmt.Println(`{"type":"result","subtype":"success","session_id":"wrong-session-b","result":"drifted-at-result"}`)
	case "strict-no-sid-acc":
		fmt.Println(`{"type":"assistant","message":{"content":[{"type":"tool_use","id":"t1","name":"Bash","input":{}},{"type":"text","text":"acc-only-strict"}]}}`)
		fmt.Println(`{"type":"result","subtype":"success","result":""}`)
	case "strict-invalid-sid":
		fmt.Println(`{"type":"assistant","message":{"content":[{"type":"tool_use","id":"t1","name":"Bash","input":{}},{"type":"text","text":"invalid-sid-delta"}]}}`)
		fmt.Println(`{"type":"result","subtype":"success","session_id":"bad/session id","result":"should-fail"}`)
	case "strict-non-auth-frame-then-sidless-result":
		fmt.Println(`{"type":"debug","session_id":"qoder-real-2"}`)
		fmt.Println(`{"type":"assistant","message":{"content":[{"type":"tool_use","id":"t1","name":"Bash","input":{}},{"type":"text","text":"debug-delta"}]}}`)
		fmt.Println(`{"type":"result","subtype":"success","result":"should-not-trust-debug"}`)
	case "strict-conflicting-aliases-same-frame":
		fmt.Println(`{"type":"assistant","message":{"content":[{"type":"tool_use","id":"t1","name":"Bash","input":{}},{"type":"text","text":"alias-delta"}]}}`)
		fmt.Println(`{"type":"result","subtype":"success","session_id":"qoder-real-2","sessionId":"other-session-b","result":"conflicting-aliases"}`)
	case "strict-duplicate-sid-key":
		fmt.Println(`{"type":"assistant","message":{"content":[{"type":"tool_use","id":"t1","name":"Bash","input":{}},{"type":"text","text":"dup-delta"}]}}`)
		fmt.Println(`{"type":"result","subtype":"success","session_id":"wrong-b","session_id":"qoder-real-2","result":"dup"}`)
	case "normal-init-a-result-conflict":
		fmt.Println(`{"type":"system","subtype":"init","session_id":"qoder-init-a"}`)
		fmt.Println(`{"type":"result","subtype":"success","session_id":"qoder-init-a","sessionId":"qoder-conflict-b","result":"conflict-ok"}`)
	case "normal-init-conflict-result-a":
		fmt.Println(`{"type":"system","subtype":"init","session_id":"qoder-init-a","sessionId":"qoder-init-b"}`)
		fmt.Println(`{"type":"result","subtype":"success","session_id":"qoder-init-a","result":"init-conflict-ok"}`)
	case "ok-session-invalid":
		fmt.Println(`{"type":"result","subtype":"success","session_id":"bad/session id","result":"invalid-sid-ok"}`)
	}
}

func swapQoderHelperProcess(t *testing.T, mode string) {
	t.Helper()
	t.Setenv("DWS_QODER_HELPER_MODE", mode)
	testseam.Swap(t, &qoderExecCommandContext, func(ctx context.Context, _ string, args ...string) *exec.Cmd {
		cmdArgs := append([]string{"-test.run=^TestQoderStreamHelperProcess$", "--"}, args...)
		return exec.CommandContext(ctx, os.Args[0], cmdArgs...)
	})
}

func TestCrossPlatformCoverageRunnerQoderFailureReceipt(t *testing.T) {
	for _, tc := range []struct{ mode, reason string }{
		{"start", "START_FAILED"},
		{"oversize", "STREAM_READ_FAILED"},
		{"result-object-error-zero", "RESULT_FAILED"},
		{"max-turns", "MAX_TURNS"},
		{"error-frame-only", "ERROR_FRAME"},
		{"nonzero-stderr", "PROCESS_EXIT"},
		{"missing-result-partial", "MISSING_RESULT"},
		{"stderr-backend", "RATE_LIMITED"},
		{"result-backend-nonzero", "RATE_LIMITED"},
		{"result-error-stderr-429", "RATE_LIMITED"},
		{"error-frame-stderr-429", "RATE_LIMITED"},
		{"result-api-err-stderr-429", "RATE_LIMITED"},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			dir := t.TempDir()
			t.Setenv("DWS_CONFIG_DIR", dir)
			f := &qoderStreamForwarder{name: "qoder", bin: filepath.Join(dir, "missing"), timeout: 10 * time.Second, privateDiagnostics: true}
			if tc.mode != "start" {
				swapQoderHelperProcess(t, tc.mode)
			}
			bridge := &fakeRunnerBridge{}
			w := runnerWorker{binding: runnerBinding{Channel: "qoder", BindingID: "private-binding"}, client: bridge, fwd: f}
			task := runnerClaimedTask{TaskID: "private-task", AssignmentID: "private-assignment", Instruction: "private-prompt"}
			logs := captureDocFragmentStderr(t, func() { w.executeTask(t.Context(), task) })
			if len(bridge.completions) != 1 {
				t.Fatalf("completions=%d", len(bridge.completions))
			}
			c := bridge.completions[0]
			if c.Status != "failed" || c.OutputText != "" || strings.Contains(logs+c.ErrorMsg, "private-") {
				t.Fatal("unsafe receipt or log")
			}
			if tc.reason == "RATE_LIMITED" {
				if c.ErrorCode != "AGENT_BACKEND_ERROR" || c.ErrorMsg != "Qoder [RATE_LIMITED]" || !strings.Contains(logs, "http=429") {
					t.Fatal("lost API status")
				}
				return
			}
			if c.ErrorCode != "EXECUTION_FAILED" || c.ErrorMsg != "Qoder ["+tc.reason+"]" || !strings.Contains(logs, "reason="+tc.reason) {
				t.Errorf("missing safe reason %s, code=%s", tc.reason, c.ErrorCode)
			}
		})
	}
}

type qoderFirstErrHookCtx struct {
	context.Context
	once    sync.Once
	checked chan struct{}
}

func (c *qoderFirstErrHookCtx) Err() error {
	err := c.Context.Err()
	c.once.Do(func() { close(c.checked) })
	return err
}

func TestCrossPlatformCoverageQoderArgsAndCwd(t *testing.T) {
	boom := errors.New("abs failed")
	testseam.Swap(t, &qoderAbsPath, func(string) (string, error) { return "", boom })
	if got := (&qoderStreamForwarder{workDir: "relative"}).cwd(); got != "relative" {
		t.Fatalf("cwd fallback = %q", got)
	}
	testseam.Swap(t, &qoderAbsPath, filepath.Abs)
	if got := (&qoderStreamForwarder{workDir: "."}).cwd(); !filepath.IsAbs(got) {
		t.Fatalf("cwd abs = %q", got)
	}
	if got := (&qoderStreamForwarder{}).cwd(); got == "" {
		t.Fatal("default cwd should not be empty")
	}

	sessions := newConvSessions("")
	nonYolo := (&qoderStreamForwarder{model: "m1", sessions: sessions}).turnArgs("c1")
	if !slices.Contains(nonYolo, "--session-id") || !slices.Contains(nonYolo, "--tools") || !slices.Contains(nonYolo, "--model") {
		t.Fatalf("non-yolo args = %v", nonYolo)
	}
	yolo := (&qoderStreamForwarder{yolo: true, sessions: sessions}).turnArgs("c1")
	if !slices.Contains(yolo, "--resume") || !slices.Contains(yolo, "bypass_permissions") || !slices.Contains(yolo, "--dangerously-skip-permissions") {
		t.Fatalf("yolo args = %v", yolo)
	}
	if slices.Contains(yolo, "--input-format") || slices.Contains(nonYolo, "--input-format") {
		t.Fatalf("removed --input-format must never appear: nonYolo=%v yolo=%v", nonYolo, yolo)
	}
}

func TestCrossPlatformCoverageQoderStreamOutcomes(t *testing.T) {
	t.Run("success-and-deltas", func(t *testing.T) {
		swapQoderHelperProcess(t, "ok-result")
		f := &qoderStreamForwarder{name: "qoder", bin: os.Args[0], timeout: 5 * time.Second}
		var deltas []string
		got, err := f.forwardStream(context.Background(), "c", "hi", func(s string) { deltas = append(deltas, s) })
		if err != nil || got != "final-ok" || len(deltas) != 1 || deltas[0] != "part1\n\n" {
			t.Fatalf("got=%q err=%v deltas=%v", got, err, deltas)
		}
	})

	t.Run("acc-fallback-and-empty-success", func(t *testing.T) {
		swapQoderHelperProcess(t, "ok-acc-fallback")
		f := &qoderStreamForwarder{name: "qoder", bin: os.Args[0], timeout: 5 * time.Second}
		if got, err := f.forwardStream(context.Background(), "c", "hi", nil); err != nil || got != "from-acc" {
			t.Fatalf("acc fallback: got=%q err=%v", got, err)
		}
		swapQoderHelperProcess(t, "ok-empty")
		if got, err := f.forwardStream(context.Background(), "c", "hi", nil); err != nil || got != "（本地 agent 无文本输出）" {
			t.Fatalf("empty success: got=%q err=%v", got, err)
		}
	})

	t.Run("backend-error-in-runner-and-interactive", func(t *testing.T) {
		for _, mode := range []string{"result-backend-nonzero", "result-backend-zero", "ok-success-backend-err"} {
			t.Run(mode, func(t *testing.T) {
				swapQoderHelperProcess(t, mode)
				sessions := newConvSessions("")
				f := &qoderStreamForwarder{name: "qoder", bin: os.Args[0], timeout: 5 * time.Second, sessions: sessions, privateDiagnostics: true}
				oldID := sessions.id("conv")
				runnerCtx := context.WithValue(context.Background(), runnerTurnKey{}, runnerTurn{})
				_, err := f.forwardStream(runnerCtx, "conv", "hi", nil)
				if !errors.Is(err, errRunnerBackend) {
					t.Fatalf("%s runner err = %v, want errRunnerBackend", mode, err)
				}
				if strings.Contains(err.Error(), "private-") {
					t.Fatalf("%s leaked private error: %v", mode, err)
				}
				if sessions.id("conv") == oldID {
					t.Fatalf("%s did not reset session", mode)
				}

				reply, err := f.forwardStream(context.Background(), "conv", "hi", nil)
				if err != nil || !strings.Contains(reply, "AI 后端调用失败") {
					t.Fatalf("%s interactive reply=%q err=%v", mode, reply, err)
				}
			})
		}
	})

	t.Run("error-frames-nonzero-and-private-redaction", func(t *testing.T) {
		for _, mode := range []string{"result-object-error-zero", "error-frame-only", "result-error-empty", "nonzero-stderr", "nonzero-silent"} {
			t.Run(mode, func(t *testing.T) {
				swapQoderHelperProcess(t, mode)
				pub := &qoderStreamForwarder{name: "qoder", bin: os.Args[0], timeout: 5 * time.Second}
				if got, err := pub.forwardStream(context.Background(), "c", "hi", nil); err == nil || got != "" {
					t.Fatalf("%s should fail, got=%q err=%v", mode, got, err)
				}
				priv := &qoderStreamForwarder{name: "qoder", bin: os.Args[0], timeout: 5 * time.Second, privateDiagnostics: true}
				_, err := priv.forwardStream(context.Background(), "c", "hi", nil)
				if err == nil || strings.Contains(err.Error(), "private-") || !strings.Contains(err.Error(), "agent_process_exit") {
					t.Fatalf("%s private err = %v", mode, err)
				}
			})
		}
	})

	t.Run("missing-terminal-result-rejected", func(t *testing.T) {
		for _, mode := range []string{"missing-result-partial", "missing-result-stderr"} {
			t.Run(mode, func(t *testing.T) {
				swapQoderHelperProcess(t, mode)
				f := &qoderStreamForwarder{name: "qoder", bin: os.Args[0], timeout: 5 * time.Second}
				got, err := f.forwardStream(context.Background(), "c", "hi", nil)
				if err == nil || got != "" {
					t.Fatalf("%s must fail instead of returning partial output: got=%q err=%v", mode, got, err)
				}
			})
		}
	})

	t.Run("grandchild-holding-stdout-unblocks-on-timeout", func(t *testing.T) {
		swapQoderHelperProcess(t, "grandchild-holds-stdout")
		f := &qoderStreamForwarder{name: "qoder", bin: os.Args[0], timeout: 120 * time.Millisecond}
		started := time.Now()
		_, err := f.forwardStream(context.Background(), "c1", "hi", nil)
		elapsed := time.Since(started)
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("grandchild timeout err = %v, want DeadlineExceeded", err)
		}
		if elapsed >= 2*time.Second {
			t.Fatalf("forwardStream waited for descendant holding stdout: elapsed=%v", elapsed)
		}
		// Ensure f.mu was released and subsequent turns proceed immediately.
		swapQoderHelperProcess(t, "ok-result")
		f.timeout = 5 * time.Second
		if got, err := f.forwardStream(context.Background(), "c2", "hi", nil); err != nil || got != "final-ok" {
			t.Fatalf("follow-up turn after descendant timeout failed: got=%q err=%v", got, err)
		}
	})

	t.Run("grandchild-holding-stdout-after-result-returns-reply", func(t *testing.T) {
		testseam.Swap(t, &qoderResultDrainGrace, 150*time.Millisecond)
		testseam.Swap(t, &qoderResultExitGrace, 3*time.Second)
		testseam.Swap(t, &qoderWaitDelay, 150*time.Millisecond)
		var startedCmd *exec.Cmd
		t.Setenv("DWS_QODER_HELPER_MODE", "grandchild-after-result")
		testseam.Swap(t, &qoderExecCommandContext, func(ctx context.Context, _ string, args ...string) *exec.Cmd {
			cmdArgs := append([]string{"-test.run=^TestQoderStreamHelperProcess$", "--"}, args...)
			startedCmd = exec.CommandContext(ctx, os.Args[0], cmdArgs...)
			return startedCmd
		})
		sessions := newConvSessions("")
		beforeID := sessions.id("c-done")
		f := &qoderStreamForwarder{name: "qoder", bin: os.Args[0], timeout: 8 * time.Second, sessions: sessions}
		started := time.Now()
		got, err := f.forwardStream(context.Background(), "c-done", "hi", nil)
		elapsed := time.Since(started)
		if err != nil || got != "completed-with-grandchild" {
			t.Fatalf("completed reply with descendant holding stdout failed: got=%q err=%v", got, err)
		}
		if elapsed >= 5*time.Second {
			t.Fatalf("forwardStream waited for descendant after result: elapsed=%v", elapsed)
		}
		if startedCmd == nil || startedCmd.ProcessState == nil || !startedCmd.ProcessState.Success() {
			t.Fatalf("direct child should have exited cleanly: cmd=%v", startedCmd)
		}
		if sessions.id("c-done") != beforeID {
			t.Fatal("completed reply with descendant must not reset session")
		}
	})

	t.Run("grandchild-holding-only-stderr-after-result-returns-reply", func(t *testing.T) {
		testseam.Swap(t, &qoderResultDrainGrace, 3*time.Second)
		testseam.Swap(t, &qoderResultExitGrace, 3*time.Second)
		testseam.Swap(t, &qoderWaitDelay, 150*time.Millisecond)
		var startedCmd *exec.Cmd
		t.Setenv("DWS_QODER_HELPER_MODE", "grandchild-after-result-stderr")
		testseam.Swap(t, &qoderExecCommandContext, func(ctx context.Context, _ string, args ...string) *exec.Cmd {
			cmdArgs := append([]string{"-test.run=^TestQoderStreamHelperProcess$", "--"}, args...)
			startedCmd = exec.CommandContext(ctx, os.Args[0], cmdArgs...)
			return startedCmd
		})
		sessions := newConvSessions("")
		beforeID := sessions.id("c-stderr")
		f := &qoderStreamForwarder{name: "qoder", bin: os.Args[0], timeout: 8 * time.Second, sessions: sessions}
		started := time.Now()
		got, err := f.forwardStream(context.Background(), "c-stderr", "hi", nil)
		elapsed := time.Since(started)
		if err != nil || got != "completed-with-stderr-grandchild" {
			t.Fatalf("completed reply with descendant holding only stderr failed: got=%q err=%v", got, err)
		}
		if elapsed >= 5*time.Second {
			t.Fatalf("forwardStream waited for stderr-only descendant after result: elapsed=%v", elapsed)
		}
		if startedCmd == nil || startedCmd.ProcessState == nil || !startedCmd.ProcessState.Success() {
			t.Fatalf("direct child should have exited cleanly: cmd=%v", startedCmd)
		}
		if sessions.id("c-stderr") != beforeID {
			t.Fatal("completed reply with stderr-only descendant must not reset session")
		}
	})

	t.Run("hung-main-process-after-result-is-bounded-and-reaped", func(t *testing.T) {
		for _, tc := range []struct {
			mode string
			want string
		}{
			{"hang-after-result-open-stdout", "reply-before-hang-stdout"},
			{"hang-after-result-closed-stdout", "reply-before-hang-eof"},
		} {
			t.Run(tc.mode, func(t *testing.T) {
				testseam.Swap(t, &qoderResultDrainGrace, 100*time.Millisecond)
				testseam.Swap(t, &qoderResultExitGrace, 150*time.Millisecond)
				testseam.Swap(t, &qoderWaitDelay, 150*time.Millisecond)
				var startedCmd *exec.Cmd
				t.Setenv("DWS_QODER_HELPER_MODE", tc.mode)
				testseam.Swap(t, &qoderExecCommandContext, func(ctx context.Context, _ string, args ...string) *exec.Cmd {
					cmdArgs := append([]string{"-test.run=^TestQoderStreamHelperProcess$", "--"}, args...)
					startedCmd = exec.CommandContext(ctx, os.Args[0], cmdArgs...)
					return startedCmd
				})
				sessions := newConvSessions("")
				beforeID := sessions.id("c-hang")
				f := &qoderStreamForwarder{name: "qoder", bin: os.Args[0], timeout: 5 * time.Second, sessions: sessions}
				started := time.Now()
				got, err := f.forwardStream(context.Background(), "c-hang", "hi", nil)
				elapsed := time.Since(started)
				if err != nil || got != tc.want {
					t.Fatalf("%s: got=%q err=%v, want %q", tc.mode, got, err, tc.want)
				}
				if elapsed >= 3*time.Second {
					t.Fatalf("%s burned turn timeout instead of bounding exit: elapsed=%v", tc.mode, elapsed)
				}
				if startedCmd == nil || startedCmd.ProcessState == nil {
					t.Fatalf("%s did not reap hung main process", tc.mode)
				}
				if sessions.id("c-hang") != beforeID {
					t.Fatalf("%s unexpectedly reset session", tc.mode)
				}
			})
		}

		t.Run("hang-after-error-result-reaped-and-failed", func(t *testing.T) {
			testseam.Swap(t, &qoderResultDrainGrace, 100*time.Millisecond)
			testseam.Swap(t, &qoderResultExitGrace, 150*time.Millisecond)
			testseam.Swap(t, &qoderWaitDelay, 150*time.Millisecond)
			var startedCmd *exec.Cmd
			t.Setenv("DWS_QODER_HELPER_MODE", "hang-after-error-result")
			testseam.Swap(t, &qoderExecCommandContext, func(ctx context.Context, _ string, args ...string) *exec.Cmd {
				cmdArgs := append([]string{"-test.run=^TestQoderStreamHelperProcess$", "--"}, args...)
				startedCmd = exec.CommandContext(ctx, os.Args[0], cmdArgs...)
				return startedCmd
			})
			sessions := newConvSessions("")
			beforeID := sessions.id("c-hang-err")
			f := &qoderStreamForwarder{name: "qoder", bin: os.Args[0], timeout: 5 * time.Second, sessions: sessions}
			started := time.Now()
			got, err := f.forwardStream(context.Background(), "c-hang-err", "hi", nil)
			elapsed := time.Since(started)
			if err == nil || got != "" || !strings.Contains(err.Error(), "hung-after-error") {
				t.Fatalf("hang-after-error-result: got=%q err=%v", got, err)
			}
			if elapsed >= 3*time.Second {
				t.Fatalf("hang-after-error-result waited too long: elapsed=%v", elapsed)
			}
			if startedCmd == nil || startedCmd.ProcessState == nil {
				t.Fatal("hang-after-error-result did not reap hung main process")
			}
			if sessions.id("c-hang-err") == beforeID {
				t.Fatal("hang-after-error-result must reset session")
			}
		})

		t.Run("timeout-while-waiting-for-hung-process-after-result", func(t *testing.T) {
			testseam.Swap(t, &qoderResultExitGrace, 5*time.Second)
			swapQoderHelperProcess(t, "hang-after-result-closed-stdout")
			f := &qoderStreamForwarder{name: "qoder", bin: os.Args[0], timeout: 250 * time.Millisecond}
			started := time.Now()
			_, err := f.forwardStream(context.Background(), "c-hang-timeout", "hi", nil)
			elapsed := time.Since(started)
			if !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("err = %v, want context.DeadlineExceeded", err)
			}
			if elapsed >= 3*time.Second {
				t.Fatalf("timeout while waiting for hung process took too long: elapsed=%v", elapsed)
			}
		})

		t.Run("success-result-followed-by-nonzero-exit-fails", func(t *testing.T) {
			swapQoderHelperProcess(t, "success-result-nonzero-exit")
			f := &qoderStreamForwarder{name: "qoder", bin: os.Args[0], timeout: 5 * time.Second}
			got, err := f.forwardStream(context.Background(), "c-nz", "hi", nil)
			if err == nil || got != "" {
				t.Fatalf("nonzero exit after success result must fail: got=%q err=%v", got, err)
			}
		})
	})

	t.Run("standalone-error-frame-bounds-drain-and-exit", func(t *testing.T) {
		t.Run("hung-process-keeping-stdout-open", func(t *testing.T) {
			testseam.Swap(t, &qoderResultDrainGrace, 100*time.Millisecond)
			testseam.Swap(t, &qoderResultExitGrace, 150*time.Millisecond)
			testseam.Swap(t, &qoderWaitDelay, 150*time.Millisecond)
			var startedCmd *exec.Cmd
			t.Setenv("DWS_QODER_HELPER_MODE", "hang-after-error-frame-open-stdout")
			testseam.Swap(t, &qoderExecCommandContext, func(ctx context.Context, _ string, args ...string) *exec.Cmd {
				cmdArgs := append([]string{"-test.run=^TestQoderStreamHelperProcess$", "--"}, args...)
				startedCmd = exec.CommandContext(ctx, os.Args[0], cmdArgs...)
				return startedCmd
			})
			sessions := newConvSessions("")
			beforeID := sessions.id("c-err-hang")
			f := &qoderStreamForwarder{name: "qoder", bin: os.Args[0], timeout: 5 * time.Second, sessions: sessions, privateDiagnostics: true}
			runnerCtx := context.WithValue(context.Background(), runnerTurnKey{}, runnerTurn{})
			started := time.Now()
			_, err := f.forwardStream(runnerCtx, "c-err-hang", "hi", nil)
			elapsed := time.Since(started)
			if !errors.Is(err, errRunnerBackend) {
				t.Fatalf("err = %v, want errRunnerBackend (must classify before turn timeout)", err)
			}
			if strings.Contains(err.Error(), "private-") {
				t.Fatalf("leaked private error: %v", err)
			}
			if elapsed >= 3*time.Second {
				t.Fatalf("error frame with hung process waited too long: elapsed=%v", elapsed)
			}
			if startedCmd == nil || startedCmd.ProcessState == nil {
				t.Fatal("error frame with hung process did not reap main process")
			}
			if sessions.id("c-err-hang") == beforeID {
				t.Fatal("error frame failure must reset session")
			}
		})

		t.Run("grandchild-holding-stdout-after-error-frame", func(t *testing.T) {
			testseam.Swap(t, &qoderResultDrainGrace, 150*time.Millisecond)
			testseam.Swap(t, &qoderResultExitGrace, 3*time.Second)
			testseam.Swap(t, &qoderWaitDelay, 150*time.Millisecond)
			var startedCmd *exec.Cmd
			t.Setenv("DWS_QODER_HELPER_MODE", "grandchild-after-error-frame-stdout")
			testseam.Swap(t, &qoderExecCommandContext, func(ctx context.Context, _ string, args ...string) *exec.Cmd {
				cmdArgs := append([]string{"-test.run=^TestQoderStreamHelperProcess$", "--"}, args...)
				startedCmd = exec.CommandContext(ctx, os.Args[0], cmdArgs...)
				return startedCmd
			})
			sessions := newConvSessions("")
			beforeID := sessions.id("c-err-grand")
			f := &qoderStreamForwarder{name: "qoder", bin: os.Args[0], timeout: 8 * time.Second, sessions: sessions, privateDiagnostics: true}
			runnerCtx := context.WithValue(context.Background(), runnerTurnKey{}, runnerTurn{})
			started := time.Now()
			_, err := f.forwardStream(runnerCtx, "c-err-grand", "hi", nil)
			elapsed := time.Since(started)
			if !errors.Is(err, errRunnerBackend) {
				t.Fatalf("err = %v, want errRunnerBackend (must classify despite stdout descendant)", err)
			}
			if strings.Contains(err.Error(), "private-") {
				t.Fatalf("leaked private error: %v", err)
			}
			if elapsed >= 5*time.Second {
				t.Fatalf("error frame with stdout descendant waited too long: elapsed=%v", elapsed)
			}
			if startedCmd == nil || startedCmd.ProcessState == nil || !startedCmd.ProcessState.Success() {
				t.Fatalf("direct child should have exited cleanly: cmd=%v", startedCmd)
			}
			if sessions.id("c-err-grand") == beforeID {
				t.Fatal("error frame failure must reset session")
			}
		})
	})

	t.Run("flood-cancel-exits-scanner-cleanly", func(t *testing.T) {
		swapQoderHelperProcess(t, "flood-lines")
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		f := &qoderStreamForwarder{name: "qoder", bin: os.Args[0], timeout: 5 * time.Second}
		_, err := f.forwardStream(ctx, "c", "hi", func(string) { cancel() })
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("flood cancel err = %v, want context.Canceled", err)
		}
	})

	t.Run("oversize-timeout-and-start-errors", func(t *testing.T) {
		swapQoderHelperProcess(t, "oversize")
		f := &qoderStreamForwarder{name: "qoder", bin: os.Args[0], timeout: 5 * time.Second}
		if _, err := f.forwardStream(context.Background(), "c", "hi", nil); err == nil || !strings.Contains(err.Error(), "token too long") {
			t.Fatalf("oversize err = %v", err)
		}

		swapQoderHelperProcess(t, "sleep")
		f.timeout = 80 * time.Millisecond
		if _, err := f.forwardStream(context.Background(), "c", "hi", nil); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("timeout err = %v, want DeadlineExceeded", err)
		}
		runnerCtx := context.WithValue(context.Background(), runnerTurnKey{}, runnerTurn{})
		if _, err := f.forwardStream(runnerCtx, "c", "hi", nil); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("runner timeout err = %v, want DeadlineExceeded", err)
		}

		cancelled, cancel := context.WithCancel(context.Background())
		cancel()
		if _, err := f.forwardStream(cancelled, "c", "hi", nil); !errors.Is(err, context.Canceled) {
			t.Fatalf("cancelled err = %v, want Canceled", err)
		}

		testseam.Swap(t, &qoderPipe, func() (*os.File, *os.File, error) {
			return nil, nil, errors.New("pipe unavailable")
		})
		f.timeout = 5 * time.Second
		if _, err := f.forwardStream(context.Background(), "c", "hi", nil); err == nil {
			t.Fatal("pipe error should fail")
		}
		testseam.Swap(t, &qoderPipe, os.Pipe)

		testseam.Swap(t, &qoderExecCommandContext, func(ctx context.Context, _ string, _ ...string) *exec.Cmd {
			return exec.CommandContext(ctx, filepath.Join(t.TempDir(), "missing"))
		})
		if _, err := f.forwardStream(context.Background(), "c", "hi", nil); err == nil {
			t.Fatal("missing binary should fail")
		}
	})

	t.Run("resume-session-missing-resets-without-auto-retry", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			mode string
		}{
			{"stderr-session-missing", "resume-stderr-session-missing"},
			{"json-execution-error-nonzero", "resume-json-session-missing"},
			{"json-execution-error-zero", "resume-json-session-missing-zero"},
			{"after-tool-execution-error", "resume-after-tool-session-missing"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				calls := 0
				var seenArgs [][]string
				t.Setenv("DWS_QODER_HELPER_MODE", tc.mode)
				testseam.Swap(t, &qoderExecCommandContext, func(ctx context.Context, _ string, args ...string) *exec.Cmd {
					calls++
					seenArgs = append(seenArgs, append([]string{}, args...))
					cmdArgs := append([]string{"-test.run=^TestQoderStreamHelperProcess$", "--"}, args...)
					return exec.CommandContext(ctx, os.Args[0], cmdArgs...)
				})
				sessions := newConvSessions("")
				oldID := sessions.id("conv")
				f := &qoderStreamForwarder{name: "qoder", bin: os.Args[0], timeout: 5 * time.Second, sessions: sessions}
				if got, err := f.forward(context.Background(), "conv", "hello"); err == nil || got != "" {
					t.Fatalf("%s should fail without auto-retry: got=%q err=%v", tc.name, got, err)
				}
				if calls != 1 {
					t.Fatalf("%s calls = %d, want 1 (must never auto-resubmit prompt)", tc.name, calls)
				}
				if !slices.Contains(seenArgs[0], "--resume") {
					t.Fatalf("%s expected --resume on failing turn, got args=%v", tc.name, seenArgs[0])
				}
				if sessions.id("conv") == oldID {
					t.Fatalf("%s did not reset stale session id", tc.name)
				}
			})
		}

		t.Run("next-turn-after-reset-starts-fresh-session", func(t *testing.T) {
			calls := 0
			var seenArgs [][]string
			t.Setenv("DWS_QODER_HELPER_MODE", "resume-json-session-missing")
			testseam.Swap(t, &qoderExecCommandContext, func(ctx context.Context, _ string, args ...string) *exec.Cmd {
				calls++
				seenArgs = append(seenArgs, append([]string{}, args...))
				cmdArgs := append([]string{"-test.run=^TestQoderStreamHelperProcess$", "--"}, args...)
				return exec.CommandContext(ctx, os.Args[0], cmdArgs...)
			})
			sessions := newConvSessions("")
			_ = sessions.id("conv")
			f := &qoderStreamForwarder{name: "qoder", bin: os.Args[0], timeout: 5 * time.Second, sessions: sessions}
			if _, err := f.forwardStream(context.Background(), "conv", "first", nil); err == nil {
				t.Fatal("stale resume turn must return error instead of auto-retrying")
			}
			if calls != 1 || !slices.Contains(seenArgs[0], "--resume") {
				t.Fatalf("first turn calls=%d args=%v", calls, seenArgs)
			}
			got, err := f.forwardStream(context.Background(), "conv", "second", nil)
			if err != nil || got != "fresh-json second" {
				t.Fatalf("follow-up turn after reset failed: got=%q err=%v", got, err)
			}
			if calls != 2 || !slices.Contains(seenArgs[1], "--session-id") || slices.Contains(seenArgs[1], "--resume") {
				t.Fatalf("follow-up turn should use fresh --session-id: calls=%d args=%v", calls, seenArgs)
			}
		})
	})

	t.Run("queued-turn-cancelled-while-waiting-for-lock-preserves-session", func(t *testing.T) {
		calls := 0
		var seenArgs [][]string
		t.Setenv("DWS_QODER_HELPER_MODE", "ok-result")
		testseam.Swap(t, &qoderExecCommandContext, func(ctx context.Context, _ string, args ...string) *exec.Cmd {
			calls++
			seenArgs = append(seenArgs, append([]string{}, args...))
			cmdArgs := append([]string{"-test.run=^TestQoderStreamHelperProcess$", "--"}, args...)
			return exec.CommandContext(ctx, os.Args[0], cmdArgs...)
		})
		sessions := newConvSessions("")
		f := &qoderStreamForwarder{name: "qoder", bin: os.Args[0], timeout: 5 * time.Second, sessions: sessions}
		if got, err := f.forwardStream(context.Background(), "conv-queued", "turn1", nil); err != nil || got != "final-ok" {
			t.Fatalf("turn 1 failed: got=%q err=%v", got, err)
		}
		establishedID := sessions.id("conv-queued")

		// Hold f.mu to simulate an in-flight turn; let the queued turn pass its
		// pre-lock ctx.Err() check, then cancel before releasing f.mu so the
		// post-lock ctx.Err() guard returns without invoking qodercli or clearing
		// the established session.
		f.timeout = 0
		f.mu.Lock()
		baseCtx, cancelQueued := context.WithCancel(context.Background())
		hookCtx := &qoderFirstErrHookCtx{Context: baseCtx, checked: make(chan struct{})}
		done := make(chan error, 1)
		go func() {
			_, err := f.forwardStream(hookCtx, "conv-queued", "cancelled-while-queued", nil)
			done <- err
		}()
		<-hookCtx.checked
		cancelQueued()
		f.mu.Unlock()

		if err := <-done; !errors.Is(err, context.Canceled) {
			t.Fatalf("queued cancelled err = %v, want context.Canceled", err)
		}
		if calls != 1 {
			t.Fatalf("queued cancelled turn must not invoke qodercli: calls=%d", calls)
		}
		if sessions.id("conv-queued") != establishedID {
			t.Fatalf("queued cancelled turn cleared established session: got=%q want=%q", sessions.id("conv-queued"), establishedID)
		}

		f.timeout = 5 * time.Second
		if got, err := f.forwardStream(context.Background(), "conv-queued", "turn2", nil); err != nil || got != "final-ok" {
			t.Fatalf("follow-up turn failed: got=%q err=%v", got, err)
		}
		if calls != 2 || !slices.Contains(seenArgs[1], "--resume") || !slices.Contains(seenArgs[1], establishedID) {
			t.Fatalf("follow-up turn did not resume preserved session: calls=%d args=%v", calls, seenArgs)
		}
	})

	t.Run("attachment-private-diagnostics", func(t *testing.T) {
		sessions := newConvSessions("")
		oldID := sessions.id("c-att-cancel")
		f := &qoderStreamForwarder{name: "qoder", bin: filepath.Join(t.TempDir(), "missing"), timeout: 5 * time.Second, sessions: sessions, privateDiagnostics: true}
		cancelled, cancel := context.WithCancel(context.Background())
		cancel()
		if _, err := f.forwardWithAttachments(cancelled, "c-att-cancel", "hi", []connectMediaAttachment{{LocalPath: "/tmp/a.png"}}); !errors.Is(err, context.Canceled) {
			t.Fatalf("cancelled attachment err = %v, want context.Canceled", err)
		}
		if sessions.id("c-att-cancel") != oldID {
			t.Fatal("cancelled attachment turn must preserve session")
		}
		_, err := f.forwardWithAttachments(context.Background(), "c", "hi", []connectMediaAttachment{{LocalPath: "/tmp/a.png"}})
		if err == nil || !strings.Contains(err.Error(), "agent_process_exit") {
			t.Fatalf("attachment private err = %v", err)
		}
	})

	t.Run("runner-exposes-qoder-sessions-and-syncs-observed-id", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "qoder-sessions.json")
		sessions := newConvSessions(path)
		sessions.set("conv-sync", "   ")
		if got := sessions.current("conv-sync"); got != "" {
			t.Fatalf("blank set should be no-op, got=%q", got)
		}

		f := newQoderStreamForwarder("qoder", os.Args[0], nil, 5*time.Second, connectAgentOptions{}, sessions).(*qoderStreamForwarder)
		s := runnerSessions(f, "conv-sync")
		if s.ids == nil || s.mu == nil || s.path != path+".confirmed" {
			t.Fatalf("qoder must expose confirmed convSessions through runnerSessions: %+v", s)
		}

		var seenArgs [][]string
		t.Setenv("DWS_QODER_HELPER_MODE", "ok-session-sync")
		testseam.Swap(t, &qoderExecCommandContext, func(ctx context.Context, _ string, args ...string) *exec.Cmd {
			seenArgs = append(seenArgs, append([]string(nil), args...))
			cmdArgs := append([]string{"-test.run=^TestQoderStreamHelperProcess$", "--"}, args...)
			return exec.CommandContext(ctx, os.Args[0], cmdArgs...)
		})

		w := &runnerWorker{fwd: f, binding: runnerBinding{Channel: "qoder"}}
		reply, extID, err := w.forwardTurn(context.Background(), "conv-sync", "", runnerClaimedTask{TaskID: "t1", Operation: runnerOpELTaskV1}, func(agentProgress) {})
		if err != nil || reply != "synced-ok" || extID != "qoder-real-2" {
			t.Fatalf("turn1: reply=%q extID=%q err=%v", reply, extID, err)
		}
		if sessions.current("conv-sync") != "qoder-real-2" || f.confirmed.current("conv-sync") != "qoder-real-2" {
			t.Fatalf("sessions/confirmed not synced to CLI session_id: sessions=%q confirmed=%q", sessions.current("conv-sync"), f.confirmed.current("conv-sync"))
		}
		// Repeating set with same ID is a no-op.
		sessions.set("conv-sync", "qoder-real-2")

		// Turn 2 resumes the synced CLI session ID.
		t.Setenv("DWS_QODER_HELPER_MODE", "ok-session-match")
		reply, extID, err = w.forwardTurn(context.Background(), "conv-sync", "qoder-real-2", runnerClaimedTask{TaskID: "t2", Operation: runnerOpELTaskV1, ResumeStrict: true}, func(agentProgress) {})
		if err != nil || reply != "matched-ok" || extID != "qoder-real-2" {
			t.Fatalf("turn2 strict resume: reply=%q extID=%q err=%v", reply, extID, err)
		}
		if len(seenArgs) != 2 || !slices.Contains(seenArgs[1], "--resume") || !slices.Contains(seenArgs[1], "qoder-real-2") {
			t.Fatalf("turn2 should pass --resume qoder-real-2, got=%v", seenArgs)
		}

		// Invalid session_id from CLI omits externalSessionId for this turn while preserving
		// the previously confirmed mapping for subsequent recovery.
		t.Setenv("DWS_QODER_HELPER_MODE", "ok-session-invalid")
		reply, extID, err = w.forwardTurn(context.Background(), "conv-sync", "qoder-real-2", runnerClaimedTask{TaskID: "t3", Operation: runnerOpELTaskV1}, func(agentProgress) {})
		if err != nil || reply != "invalid-sid-ok" || extID != "" {
			t.Fatalf("turn3 invalid sid: reply=%q extID=%q err=%v", reply, extID, err)
		}
		if sessions.current("conv-sync") != "qoder-real-2" || f.confirmed.current("conv-sync") != "qoder-real-2" {
			t.Fatalf("turn3 invalid sid mutated mapping: sessions=%q confirmed=%q", sessions.current("conv-sync"), f.confirmed.current("conv-sync"))
		}

		// Strict resume rejects CLI session drift (even when tool/assistant frames arrived
		// before the conflicting result frame) without emitting any progress/delta or overwriting session.
		var leakedEvents []agentProgress
		t.Setenv("DWS_QODER_HELPER_MODE", "ok-session-drift")
		_, _, err = w.forwardTurn(context.Background(), "conv-sync", "qoder-real-2", runnerClaimedTask{TaskID: "t4", Operation: runnerOpELTaskV1, ResumeStrict: true}, func(p agentProgress) {
			leakedEvents = append(leakedEvents, p)
		})
		if !errors.Is(err, errRunnerResumeStrictFailed) {
			t.Fatalf("strict drift err = %v, want errRunnerResumeStrictFailed", err)
		}
		if len(leakedEvents) != 0 {
			t.Fatalf("strict drift leaked progress events before mismatch: %+v", leakedEvents)
		}
		if sessions.current("conv-sync") != "qoder-real-2" {
			t.Fatalf("strict drift overwrote session: got=%q", sessions.current("conv-sync"))
		}

		// Strict resume fails immediately when init frame reports B even if a later
		// result frame claims A, emitting zero progress/delta and preserving session mapping.
		leakedEvents = nil
		t.Setenv("DWS_QODER_HELPER_MODE", "strict-init-b-result-a")
		_, _, err = w.forwardTurn(context.Background(), "conv-sync", "qoder-real-2", runnerClaimedTask{TaskID: "t4b", Operation: runnerOpELTaskV1, ResumeStrict: true}, func(p agentProgress) {
			leakedEvents = append(leakedEvents, p)
		})
		if !errors.Is(err, errRunnerResumeStrictFailed) {
			t.Fatalf("strict init-B result-A err = %v, want errRunnerResumeStrictFailed", err)
		}
		if len(leakedEvents) != 0 {
			t.Fatalf("strict init-B result-A leaked progress events: %+v", leakedEvents)
		}
		if sessions.current("conv-sync") != "qoder-real-2" {
			t.Fatalf("strict init-B result-A modified session: got=%q", sessions.current("conv-sync"))
		}

		// Strict resume holds callbacks until terminal verification: init reports A,
		// assistant emits tool+text, terminal result reports B -> zero callbacks, fails
		// with errRunnerResumeStrictFailed, and preserves stored session mapping.
		leakedEvents = nil
		t.Setenv("DWS_QODER_HELPER_MODE", "strict-init-a-result-b")
		reply, extID, err = w.forwardTurn(context.Background(), "conv-sync", "qoder-real-2", runnerClaimedTask{TaskID: "t4c", Operation: runnerOpELTaskV1, ResumeStrict: true}, func(p agentProgress) {
			leakedEvents = append(leakedEvents, p)
		})
		if !errors.Is(err, errRunnerResumeStrictFailed) || reply != "" || extID != "" {
			t.Fatalf("strict init-A result-B: reply=%q extID=%q err=%v", reply, extID, err)
		}
		if len(leakedEvents) != 0 {
			t.Fatalf("strict init-A result-B leaked progress events: %+v", leakedEvents)
		}
		if sessions.current("conv-sync") != "qoder-real-2" {
			t.Fatalf("strict init-A result-B modified session: got=%q", sessions.current("conv-sync"))
		}

		// Strict resume requires valid matching session proof from an authoritative frame
		// (system/init or result); missing, invalid, non-authoritative, conflicting
		// alias IDs, or duplicate conflicting JSON keys in the same frame must all fail
		// closed with zero reply/progress/chunk callbacks and preserved session mapping.
		for _, mode := range []string{
			"strict-no-sid-acc",
			"strict-invalid-sid",
			"strict-non-auth-frame-then-sidless-result",
			"strict-conflicting-aliases-same-frame",
			"strict-duplicate-sid-key",
		} {
			leakedEvents = nil
			t.Setenv("DWS_QODER_HELPER_MODE", mode)
			reply, extID, err = w.forwardTurn(context.Background(), "conv-sync", "qoder-real-2", runnerClaimedTask{TaskID: "t4-" + mode, Operation: runnerOpELTaskV1, ResumeStrict: true}, func(p agentProgress) {
				leakedEvents = append(leakedEvents, p)
			})
			if !errors.Is(err, errRunnerResumeStrictFailed) || reply != "" || extID != "" {
				t.Fatalf("%s: reply=%q extID=%q err=%v", mode, reply, extID, err)
			}
			if len(leakedEvents) != 0 {
				t.Fatalf("%s leaked progress/chunk events: %+v", mode, leakedEvents)
			}
			if sessions.current("conv-sync") != "qoder-real-2" || f.confirmed.current("conv-sync") != "qoder-real-2" {
				t.Fatalf("%s modified session: sessions=%q confirmed=%q", mode, sessions.current("conv-sync"), f.confirmed.current("conv-sync"))
			}
		}

		// Multi-turn Runner execution when CLI never emits session_id:
		// local continuity still reuses the locally minted UUID (turn 1: --session-id U1,
		// turn 2: --resume U1), while f.confirmed stays empty and externalSessionId is "".
		t.Setenv("DWS_QODER_HELPER_MODE", "ok-result")
		unconfirmedStart := len(seenArgs)
		reply, extID, err = w.forwardTurn(context.Background(), "conv-unconfirmed", "", runnerClaimedTask{TaskID: "t-unconfirmed-1", Operation: runnerOpELTaskV1}, func(agentProgress) {})
		if err != nil || reply != "final-ok" || extID != "" {
			t.Fatalf("unconfirmed turn1: reply=%q extID=%q err=%v", reply, extID, err)
		}
		if got := f.confirmed.current("conv-unconfirmed"); got != "" {
			t.Fatalf("unconfirmed turn1 must not populate confirmed sessions, got=%q", got)
		}
		u1 := sessions.current("conv-unconfirmed")
		if u1 == "" {
			t.Fatal("unconfirmed turn1 should mint a local session UUID for local continuity")
		}
		turn1Args := seenArgs[unconfirmedStart]
		if !slices.Contains(turn1Args, "--session-id") || !slices.Contains(turn1Args, u1) || slices.Contains(turn1Args, "--resume") {
			t.Fatalf("unconfirmed turn1 args = %v, want --session-id %q", turn1Args, u1)
		}

		reply, extID, err = w.forwardTurn(context.Background(), "conv-unconfirmed", "", runnerClaimedTask{TaskID: "t-unconfirmed-2", Operation: runnerOpELTaskV1}, func(agentProgress) {})
		if err != nil || reply != "final-ok" || extID != "" {
			t.Fatalf("unconfirmed turn2: reply=%q extID=%q err=%v", reply, extID, err)
		}
		if got := f.confirmed.current("conv-unconfirmed"); got != "" {
			t.Fatalf("unconfirmed turn2 must not populate confirmed sessions, got=%q", got)
		}
		if got := sessions.current("conv-unconfirmed"); got != u1 {
			t.Fatalf("unconfirmed turn2 local session drifted: got=%q want=%q", got, u1)
		}
		turn2Args := seenArgs[unconfirmedStart+1]
		if !slices.Contains(turn2Args, "--resume") || !slices.Contains(turn2Args, u1) || slices.Contains(turn2Args, "--session-id") {
			t.Fatalf("unconfirmed turn2 args = %v, want --resume %q", turn2Args, u1)
		}

		// Strict resume failure preserves session mapping instead of resetting it,
		// so runnerWorker rollback can restore a previous active mapping.
		t.Setenv("DWS_QODER_HELPER_MODE", "resume-stderr-session-missing")
		_, _, err = w.forwardTurn(context.Background(), "conv-sync", "qoder-real-2", runnerClaimedTask{TaskID: "t5", Operation: runnerOpELTaskV1, ResumeStrict: true}, func(agentProgress) {})
		if !errors.Is(err, errRunnerResumeStrictFailed) {
			t.Fatalf("strict missing err = %v, want errRunnerResumeStrictFailed", err)
		}
		if sessions.current("conv-sync") != "qoder-real-2" || f.confirmed.current("conv-sync") != "qoder-real-2" {
			t.Fatalf("strict failure cleared session: sessions=%q confirmed=%q", sessions.current("conv-sync"), f.confirmed.current("conv-sync"))
		}

		// Direct strict forwardStream call with mismatched/missing session fails closed before spawn.
		callsBefore := len(seenArgs)
		strictCtx := context.WithValue(context.Background(), runnerTurnKey{}, runnerTurn{strictID: "other-id"})
		if _, err := f.forwardStream(strictCtx, "conv-sync", "hi", nil); !errors.Is(err, errRunnerResumeStrictFailed) {
			t.Fatalf("strict mismatch err = %v, want errRunnerResumeStrictFailed", err)
		}
		if len(seenArgs) != callsBefore {
			t.Fatal("strict mismatch must not spawn qodercli")
		}

		// Resetting session clears both local and confirmed maps.
		f.resetSession("conv-sync")
		if sessions.current("conv-sync") != "" || f.confirmed.current("conv-sync") != "" {
			t.Fatalf("resetSession did not clear both maps: sessions=%q confirmed=%q", sessions.current("conv-sync"), f.confirmed.current("conv-sync"))
		}
	})

	t.Run("normal-turn-terminal-conflict-does-not-confirm-or-issue-init-id", func(t *testing.T) {
		sessions := newConvSessions(filepath.Join(t.TempDir(), "qoder-conflict.json"))
		f := newQoderStreamForwarder("qoder", os.Args[0], nil, 5*time.Second, connectAgentOptions{}, sessions).(*qoderStreamForwarder)
		w := &runnerWorker{fwd: f, binding: runnerBinding{Channel: "qoder"}}

		t.Setenv("DWS_QODER_HELPER_MODE", "normal-init-a-result-conflict")
		testseam.Swap(t, &qoderExecCommandContext, func(ctx context.Context, _ string, args ...string) *exec.Cmd {
			cmdArgs := append([]string{"-test.run=^TestQoderStreamHelperProcess$", "--"}, args...)
			return exec.CommandContext(ctx, os.Args[0], cmdArgs...)
		})

		// Fresh conversation: init reports A, result has conflicting session_id vs sessionId -> no confirmed mapping, empty extID.
		reply, extID, err := w.forwardTurn(context.Background(), "conv-fresh-conflict", "", runnerClaimedTask{TaskID: "t-c1", Operation: runnerOpELTaskV1}, func(agentProgress) {})
		if err != nil || reply != "conflict-ok" || extID != "" {
			t.Fatalf("fresh conflict turn: reply=%q extID=%q err=%v", reply, extID, err)
		}
		if got := f.confirmed.current("conv-fresh-conflict"); got != "" {
			t.Fatalf("fresh conflict must not populate confirmed session, got=%q", got)
		}

		// Pre-confirmed conversation: conflicting terminal frame preserves historical mapping
		// for subsequent recovery while omitting externalSessionId on this turn's reply.
		f.confirmed.set("conv-prev-confirmed", "qoder-old-a")
		sessions.set("conv-prev-confirmed", "qoder-old-a")
		reply, extID, err = w.forwardTurn(context.Background(), "conv-prev-confirmed", "", runnerClaimedTask{TaskID: "t-c2", Operation: runnerOpELTaskV1}, func(agentProgress) {})
		if err != nil || reply != "conflict-ok" || extID != "" {
			t.Fatalf("pre-confirmed conflict turn: reply=%q extID=%q err=%v", reply, extID, err)
		}
		if got := f.confirmed.current("conv-prev-confirmed"); got != "qoder-old-a" {
			t.Fatalf("pre-confirmed conflict must keep previous confirmed session without adopting init A, got=%q", got)
		}

		// Direct forwardStream call without runnerTurn context handles conflict cleanly.
		if directReply, err := f.forwardStream(context.Background(), "conv-direct-conflict", "hi", nil); err != nil || directReply != "conflict-ok" {
			t.Fatalf("direct conflict turn: reply=%q err=%v", directReply, err)
		}
		if got := f.confirmed.current("conv-direct-conflict"); got != "" {
			t.Fatalf("direct conflict must not populate confirmed session, got=%q", got)
		}

		// Non-strict switch from A to issued B with conflicting terminal frame must roll back
		// provisional target B to A, omit externalSessionId, and let the next turn resume A.
		f.confirmed.set("conv-switch-conflict", "qoder-sess-a")
		sessions.set("conv-switch-conflict", "qoder-sess-a")
		w.issued = map[string]string{"qoder-sess-a": "active", "qoder-sess-b": "active"}
		var switchArgs [][]string
		t.Setenv("DWS_QODER_HELPER_MODE", "normal-init-a-result-conflict")
		testseam.Swap(t, &qoderExecCommandContext, func(ctx context.Context, _ string, args ...string) *exec.Cmd {
			switchArgs = append(switchArgs, append([]string(nil), args...))
			cmdArgs := append([]string{"-test.run=^TestQoderStreamHelperProcess$", "--"}, args...)
			return exec.CommandContext(ctx, os.Args[0], cmdArgs...)
		})
		reply, extID, err = w.forwardTurn(context.Background(), "conv-switch-conflict", "qoder-sess-b", runnerClaimedTask{TaskID: "t-c4", Operation: runnerOpELTaskV1}, func(agentProgress) {})
		if err != nil || reply != "conflict-ok" || extID != "" {
			t.Fatalf("switch conflict turn: reply=%q extID=%q err=%v", reply, extID, err)
		}
		if got := f.confirmed.current("conv-switch-conflict"); got != "qoder-sess-a" {
			t.Fatalf("switch conflict must roll back confirmed to A, got=%q", got)
		}
		t.Setenv("DWS_QODER_HELPER_MODE", "ok-result")
		if _, _, err := w.forwardTurn(context.Background(), "conv-switch-conflict", "", runnerClaimedTask{TaskID: "t-c5", Operation: runnerOpELTaskV1}, func(agentProgress) {}); err != nil {
			t.Fatalf("followup after switch conflict: %v", err)
		}
		if len(switchArgs) != 2 || !slices.Contains(switchArgs[1], "--resume") || !slices.Contains(switchArgs[1], "qoder-sess-a") {
			t.Fatalf("followup after switch conflict args = %v, want --resume qoder-sess-a", switchArgs)
		}

		// Invalid/conflicting init frame also taints the turn even if result later carries a single valid ID.
		t.Setenv("DWS_QODER_HELPER_MODE", "normal-init-conflict-result-a")
		reply, extID, err = w.forwardTurn(context.Background(), "conv-init-conflict", "", runnerClaimedTask{TaskID: "t-c3", Operation: runnerOpELTaskV1}, func(agentProgress) {})
		if err != nil || reply != "init-conflict-ok" || extID != "" {
			t.Fatalf("init conflict turn: reply=%q extID=%q err=%v", reply, extID, err)
		}
		if got := f.confirmed.current("conv-init-conflict"); got != "" {
			t.Fatalf("init conflict must not populate confirmed session, got=%q", got)
		}
	})

	t.Run("attachment-resume-failure-resets-confirmed-so-next-text-starts-fresh", func(t *testing.T) {
		for _, withProgress := range []bool{false, true} {
			name := "non-stream"
			if withProgress {
				name = "stream"
			}
			t.Run(name, func(t *testing.T) {
				sessions := newConvSessions(filepath.Join(t.TempDir(), "qoder-att.json"))
				f := newQoderStreamForwarder("qoder", "/definitely-missing-qoder-bin-for-att-test", nil, 5*time.Second, connectAgentOptions{}, sessions).(*qoderStreamForwarder)
				f.confirmed.set("conv-att", "qoder-stale-a")
				sessions.set("conv-att", "qoder-stale-a")

				ctx := context.Background()
				if withProgress {
					ctx = context.WithValue(ctx, agentProgressKey{}, func(agentProgress) {})
				}
				_, err := f.forwardWithAttachments(ctx, "conv-att", "see file", []connectMediaAttachment{{LocalPath: "/tmp/nonexistent.txt"}})
				if err == nil {
					t.Fatal("expected attachment turn failure")
				}
				if sessions.current("conv-att") != "" || f.confirmed.current("conv-att") != "" {
					t.Fatalf("attachment failure left stale session: sessions=%q confirmed=%q", sessions.current("conv-att"), f.confirmed.current("conv-att"))
				}

				var seenArgs [][]string
				t.Setenv("DWS_QODER_HELPER_MODE", "ok-result")
				testseam.Swap(t, &qoderExecCommandContext, func(ctx context.Context, _ string, args ...string) *exec.Cmd {
					seenArgs = append(seenArgs, append([]string(nil), args...))
					cmdArgs := append([]string{"-test.run=^TestQoderStreamHelperProcess$", "--"}, args...)
					return exec.CommandContext(ctx, os.Args[0], cmdArgs...)
				})
				if _, err := f.forwardStream(context.Background(), "conv-att", "next text", nil); err != nil {
					t.Fatalf("next text turn failed: %v", err)
				}
				if len(seenArgs) != 1 || !slices.Contains(seenArgs[0], "--session-id") || slices.Contains(seenArgs[0], "--resume") {
					t.Fatalf("next text turn after attachment failure args = %v, want fresh --session-id", seenArgs)
				}
			})
		}
	})

	t.Run("upgrade-legacy-sessions-without-confirmed-file", func(t *testing.T) {
		legacyPath := filepath.Join(t.TempDir(), "qoder-sessions.json")
		seed := newConvSessions(legacyPath)
		seed.set("conv-legacy", "legacy-uuid")
		if _, err := os.Stat(legacyPath + ".confirmed"); !os.IsNotExist(err) {
			t.Fatalf("expected no .confirmed file before upgrade, stat err=%v", err)
		}

		legacySessions := newConvSessions(legacyPath)
		f := newQoderStreamForwarder("qoder", os.Args[0], nil, 5*time.Second, connectAgentOptions{}, legacySessions).(*qoderStreamForwarder)
		if got := f.confirmed.current("conv-legacy"); got != "" {
			t.Fatalf("fresh upgrade must not promote legacy session to confirmed, got=%q", got)
		}

		var seenArgs [][]string
		t.Setenv("DWS_QODER_HELPER_MODE", "ok-result")
		testseam.Swap(t, &qoderExecCommandContext, func(ctx context.Context, _ string, args ...string) *exec.Cmd {
			seenArgs = append(seenArgs, append([]string(nil), args...))
			cmdArgs := append([]string{"-test.run=^TestQoderStreamHelperProcess$", "--"}, args...)
			return exec.CommandContext(ctx, os.Args[0], cmdArgs...)
		})

		w := &runnerWorker{fwd: f, binding: runnerBinding{Channel: "qoder"}}
		reply, extID, err := w.forwardTurn(context.Background(), "conv-legacy", "", runnerClaimedTask{TaskID: "t-legacy", Operation: runnerOpELTaskV1}, func(agentProgress) {})
		if err != nil || reply != "final-ok" || extID != "" {
			t.Fatalf("legacy turn: reply=%q extID=%q err=%v", reply, extID, err)
		}
		if len(seenArgs) != 1 || !slices.Contains(seenArgs[0], "--resume") || !slices.Contains(seenArgs[0], "legacy-uuid") {
			t.Fatalf("legacy turn args = %v, want --resume legacy-uuid", seenArgs)
		}
		if got := f.confirmed.current("conv-legacy"); got != "" {
			t.Fatalf("legacy turn without CLI session_id must keep confirmed empty, got=%q", got)
		}
		if got := legacySessions.current("conv-legacy"); got != "legacy-uuid" {
			t.Fatalf("legacy local session unexpectedly changed: got=%q", got)
		}
	})

	t.Run("confirmed-sessions-nil-and-in-memory", func(t *testing.T) {
		if got := newQoderConfirmedSessions(nil); got != nil {
			t.Fatalf("newQoderConfirmedSessions(nil) = %v, want nil", got)
		}
		inMem := newQoderConfirmedSessions(newConvSessions(""))
		if inMem == nil || inMem.path != "" {
			t.Fatalf("in-memory confirmed sessions = %+v, want non-nil empty path", inMem)
		}
		nilConfirmed := &qoderStreamForwarder{}
		if got := nilConfirmed.confirmedSessionID("conv"); got != "" {
			t.Fatalf("confirmedSessionID with nil confirmed = %q, want empty", got)
		}
	})

	t.Run("parse-qoder-session-id", func(t *testing.T) {
		for _, tc := range []struct {
			line        string
			wantID      string
			wantPresent bool
			wantValid   bool
		}{
			{`not-json`, "", false, false},
			{`["session_id","qoder-real-2"]`, "", false, false},
			{`"qoder-real-2"`, "", false, false},
			{`{123:"v"}`, "", false, false},
			{`{"session_id":}`, "", false, false},
			{`{"session_id":"sess-123"`, "", false, false},
			{`{"type":"system","subtype":"init"}`, "", false, false},
			{`{"type":"system","session_id":null}`, "", false, false},
			{`{"type":"system","session_id":""}`, "", false, false},
			{`{"type":"system","session_id":123}`, "", true, false},
			{`{"type":"system","session_id":"sess-123"}`, "sess-123", true, true},
			{`{"type":"result","sessionId":"sess_456:abc"}`, "sess_456:abc", true, true},
			{`{"type":"result","session_id":"sess-123","sessionId":"sess-123"}`, "sess-123", true, true},
			{`{"type":"result","session_id":"sess-123","sessionId":"sess-999"}`, "", true, false},
			{`{"type":"result","subtype":"success","session_id":"wrong-b","session_id":"qoder-real-2","result":"dup"}`, "", true, false},
			{`{"type":"result","subtype":"success","session_id":"qoder-real-2","session_id":"qoder-real-2","result":"dup-same"}`, "qoder-real-2", true, true},
			{`{"type":"result","session_id":"qoder-real-2","session_id":123}`, "", true, false},
			{`{"type":"result","session_id":"bad/id with space"}`, "", true, false},
		} {
			gotID, gotPresent, gotValid := parseQoderSessionID(tc.line)
			if gotID != tc.wantID || gotPresent != tc.wantPresent || gotValid != tc.wantValid {
				t.Fatalf("parseQoderSessionID(%s) = (%q, %t, %t), want (%q, %t, %t)", tc.line, gotID, gotPresent, gotValid, tc.wantID, tc.wantPresent, tc.wantValid)
			}
		}
	})
}

func TestCrossPlatformCoverageParseQoderStreamLine(t *testing.T) {
	for _, tc := range []struct {
		line       string
		wantDelta  string
		wantFinal  string
		wantErr    string
		wantResult bool
		wantIsErr  bool
		wantAuth   bool
	}{
		{`not json`, "", "", "", false, false, false},
		{`{"type":"system","subtype":"init"}`, "", "", "", false, false, true},
		{`{"type":"system","subtype":"status"}`, "", "", "", false, false, false},
		{`{"type":"assistant","message":"not-an-object"}`, "", "", "", false, false, false},
		{`{"type":"assistant","message":{"content":[{"type":"tool_use","text":"skip"}]}}`, "", "", "", false, false, false},
		{`{"type":"assistant","message":{"content":[{"type":"text","text":"hello"}]}}`, "hello\n\n", "", "", false, false, false},
		{`{"type":"result","subtype":"success","message":{"content":[{"type":"text","text":"from-msg"}]}}`, "", "from-msg", "", true, false, true},
		{`{"type":"result","subtype":"success","result":"from-result"}`, "", "from-result", "", true, false, true},
		{`{"type":"result","subtype":"error_during_execution","error":"err1"}`, "", "", "err1", true, true, true},
		{`{"type":"result","subtype":"success","is_error":true,"error_message":"err2"}`, "", "", "err2", true, true, true},
		{`{"type":"result","subtype":"error_during_execution","is_error":true,"error":{"code":500,"message":"obj-err"}}`, "", "", "obj-err", true, true, true},
		{`{"type":"result","subtype":"error_during_execution","is_error":true,"errors":"not-an-array","result":123}`, "", "", "", true, true, true},
		{`{"type":"result","subtype":"error_max_turns","errors":[" ", "e1", {"message":"e2"}]}`, "", "", "e1\ne2", true, true, true},
		{`{"type":"error","error":"boom"}`, "", "", "boom", false, true, false},
	} {
		d, f, e, isRes, failure, isAuth := parseQoderStreamLine(tc.line)
		isErr := failure != ""
		if d != tc.wantDelta || f != tc.wantFinal || e != tc.wantErr || isRes != tc.wantResult || isErr != tc.wantIsErr || isAuth != tc.wantAuth {
			t.Fatalf("line=%s got=(%q,%q,%q,%t,%t,%t) want=(%q,%q,%q,%t,%t,%t)", tc.line, d, f, e, isRes, isErr, isAuth, tc.wantDelta, tc.wantFinal, tc.wantErr, tc.wantResult, tc.wantIsErr, tc.wantAuth)
		}
	}
	if extractStreamJSONResultText("{") != "" {
		t.Fatal("invalid JSON result text should be empty")
	}
}
