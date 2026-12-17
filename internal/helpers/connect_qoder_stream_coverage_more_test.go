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
	case "error-frame-only":
		fmt.Println(`{"type":"error","error":"private-auth-error"}`)
	case "result-error-empty":
		fmt.Println(`{"type":"result","subtype":"error_during_execution","is_error":true}`)
	case "nonzero-stderr":
		fmt.Fprintln(os.Stderr, "private-stderr-detail")
		os.Exit(1)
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
	case "stale-then-ok":
		if slices.Contains(os.Args, "--resume") {
			fmt.Fprintln(os.Stderr, "session not found: stale")
			os.Exit(1)
		}
		fmt.Printf(`{"type":"result","subtype":"success","result":"recovered %s"}`+"\n", prompt)
	case "stale-then-backend":
		if slices.Contains(os.Args, "--resume") {
			fmt.Fprintln(os.Stderr, "session not found: stale")
			os.Exit(1)
		}
		fmt.Println(`{"type":"result","subtype":"error_during_execution","is_error":true,"result":"API Error: 429 retry-limited"}`)
		os.Exit(1)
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
		for _, mode := range []string{"error-frame-only", "result-error-empty", "nonzero-stderr", "nonzero-silent"} {
			t.Run(mode, func(t *testing.T) {
				swapQoderHelperProcess(t, mode)
				pub := &qoderStreamForwarder{name: "qoder", bin: os.Args[0], timeout: 5 * time.Second}
				if _, err := pub.forwardStream(context.Background(), "c", "hi", nil); err == nil {
					t.Fatalf("%s should fail", mode)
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

		cancelled, cancel := context.WithCancel(context.Background())
		cancel()
		if _, err := f.forwardStream(cancelled, "c", "hi", nil); !errors.Is(err, context.Canceled) {
			t.Fatalf("cancelled err = %v, want Canceled", err)
		}

		testseam.Swap(t, &qoderExecCommandContext, func(ctx context.Context, _ string, _ ...string) *exec.Cmd {
			cmd := exec.CommandContext(ctx, os.Args[0])
			cmd.Stdout = io.Discard
			return cmd
		})
		f.timeout = 5 * time.Second
		if _, err := f.forwardStream(context.Background(), "c", "hi", nil); err == nil {
			t.Fatal("StdoutPipe error should fail")
		}

		testseam.Swap(t, &qoderExecCommandContext, func(ctx context.Context, _ string, _ ...string) *exec.Cmd {
			return exec.CommandContext(ctx, filepath.Join(t.TempDir(), "missing"))
		})
		if _, err := f.forwardStream(context.Background(), "c", "hi", nil); err == nil {
			t.Fatal("missing binary should fail")
		}
	})

	t.Run("stale-session-retry", func(t *testing.T) {
		swapQoderHelperProcess(t, "stale-then-ok")
		sessions := newConvSessions("")
		oldID := sessions.id("conv")
		f := &qoderStreamForwarder{name: "qoder", bin: os.Args[0], timeout: 5 * time.Second, sessions: sessions}
		got, err := f.forwardStream(context.Background(), "conv", "hello", nil)
		if err != nil || got != "recovered hello" || sessions.id("conv") == oldID {
			t.Fatalf("stale recovery failed: got=%q err=%v", got, err)
		}

		swapQoderHelperProcess(t, "stale-then-backend")
		f.sessions = newConvSessions("")
		_ = f.sessions.id("conv")
		runnerCtx := context.WithValue(context.Background(), runnerTurnKey{}, runnerTurn{})
		_, err = f.forwardStream(runnerCtx, "conv", "hello", nil)
		if !errors.Is(err, errRunnerBackend) {
			t.Fatalf("stale retry backend error = %v, want errRunnerBackend", err)
		}
	})

	t.Run("attachment-private-diagnostics", func(t *testing.T) {
		f := &qoderStreamForwarder{name: "qoder", bin: filepath.Join(t.TempDir(), "missing"), timeout: 5 * time.Second, privateDiagnostics: true}
		_, err := f.forwardWithAttachments(context.Background(), "c", "hi", []connectMediaAttachment{{LocalPath: "/tmp/a.png"}})
		if err == nil || !strings.Contains(err.Error(), "agent_process_exit") {
			t.Fatalf("attachment private err = %v", err)
		}
	})

	t.Run("runner-still-does-not-expose-qoder-sessions", func(t *testing.T) {
		f := &qoderStreamForwarder{name: "qoder", sessions: newConvSessions("")}
		if runnerSessions(f, "conv").ids != nil {
			t.Fatal("qoder must keep Runner stateless/non-strict session contract until native externalSessionId support is added")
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
	}{
		{`not json`, "", "", "", false, false},
		{`{"type":"system","subtype":"init"}`, "", "", "", false, false},
		{`{"type":"assistant","message":{"content":[{"type":"tool_use","text":"skip"}]}}`, "", "", "", false, false},
		{`{"type":"assistant","message":{"content":[{"type":"text","text":"hello"}]}}`, "hello\n\n", "", "", false, false},
		{`{"type":"result","subtype":"success","message":{"content":[{"type":"text","text":"from-msg"}]}}`, "", "from-msg", "", true, false},
		{`{"type":"result","subtype":"success","result":"from-result"}`, "", "from-result", "", true, false},
		{`{"type":"result","subtype":"error_during_execution","error":"err1"}`, "", "", "err1", true, true},
		{`{"type":"result","subtype":"success","is_error":true,"error_message":"err2"}`, "", "", "err2", true, true},
		{`{"type":"result","subtype":"error_max_turns","errors":[" ", "e1", "e2"]}`, "", "", "e1\ne2", true, true},
		{`{"type":"error","error":"boom"}`, "", "", "boom", false, true},
	} {
		d, f, e, isRes, isErr := parseQoderStreamLine(tc.line)
		if d != tc.wantDelta || f != tc.wantFinal || e != tc.wantErr || isRes != tc.wantResult || isErr != tc.wantIsErr {
			t.Fatalf("line=%s got=(%q,%q,%q,%t,%t) want=(%q,%q,%q,%t,%t)", tc.line, d, f, e, isRes, isErr, tc.wantDelta, tc.wantFinal, tc.wantErr, tc.wantResult, tc.wantIsErr)
		}
	}
}
