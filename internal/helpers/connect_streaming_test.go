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
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/testseam"
)

func TestParseStreamLineCC(t *testing.T) {
	d, f := parseStreamLine("cc", `{"type":"stream_event","event":{"type":"content_block_delta","delta":{"type":"text_delta","text":"你好"}}}`)
	if d != "你好" || f != "" {
		t.Fatalf("text_delta: d=%q f=%q", d, f)
	}
	// thinking deltas are internal reasoning — must NOT surface
	d, f = parseStreamLine("cc", `{"type":"stream_event","event":{"type":"content_block_delta","delta":{"type":"thinking_delta","thinking":"hmm"}}}`)
	if d != "" || f != "" {
		t.Fatalf("thinking_delta must be ignored: d=%q f=%q", d, f)
	}
	d, f = parseStreamLine("cc", `{"type":"result","result":"最终答案"}`)
	if d != "" || f != "最终答案" {
		t.Fatalf("result: d=%q f=%q", d, f)
	}
}

func TestParseStreamLineQoder(t *testing.T) {
	d, f := parseStreamLine("qoder", `{"type":"assistant","subtype":"message","message":{"content":[{"type":"text","text":"第一段"}]}}`)
	if d != "第一段\n\n" || f != "" {
		t.Fatalf("assistant: d=%q f=%q", d, f)
	}
	d, f = parseStreamLine("qoder", `{"type":"result","subtype":"success","message":{"content":[{"type":"text","text":"1、2、3"}]}}`)
	if d != "" || f != "1、2、3" {
		t.Fatalf("result: d=%q f=%q", d, f)
	}
	d, f = parseStreamLine("qoder", `{"type":"result","subtype":"success","result":"OK"}`)
	if d != "" || f != "OK" {
		t.Fatalf("result field: d=%q f=%q", d, f)
	}
	// garbage tolerated
	if d, f := parseStreamLine("qoder", `{not json`); d != "" || f != "" {
		t.Fatalf("garbage: d=%q f=%q", d, f)
	}
}

func TestStreamSpecsCoverage(t *testing.T) {
	for ch, want := range map[string]string{
		"claudecode": "cc", "codebuddy": "cc", "workbuddy": "cc",
		"qoder": "qoder", "qoderwork": "qoder",
		"codex": "", "gemini": "", "opencode": "",
	} {
		spec := agentSpecs[ch]
		if spec.streamParser != want {
			t.Errorf("%s streamParser = %q, want %q", ch, spec.streamParser, want)
		}
		if (want != "") != (len(spec.streamArgvTail) > 0) {
			t.Errorf("%s streamArgvTail presence mismatch", ch)
		}
	}
}

func TestStreamBackendErrorHelperProcess(t *testing.T) {
	mode := os.Getenv("DWS_STREAM_BACKEND_HELPER")
	if mode == "" {
		return
	}
	defer os.Exit(0)
	switch mode {
	case "backend-nonzero":
		fmt.Println(`{"type":"result","subtype":"error_during_execution","is_error":true,"result":"API Error: 429 private-provider-body"}`)
		os.Exit(1)
	case "backend-zero":
		fmt.Println(`{"type":"result","subtype":"error_during_execution","is_error":true,"error_message":"API Error: 503 private-upstream"}`)
	case "non-backend-error":
		fmt.Println(`{"type":"result","subtype":"error_during_execution","is_error":true,"result":"tool permission denied"}`)
	case "object-error-zero-exit":
		fmt.Println(`{"type":"stream_event","event":{"type":"content_block_delta","delta":{"type":"text_delta","text":"partial-text"}}}`)
		fmt.Println(`{"type":"result","subtype":"error_during_execution","is_error":true,"error":{"code":500,"message":"internal object failure"}}`)
	case "object-backend-error-zero-exit":
		fmt.Println(`{"type":"result","subtype":"error_during_execution","is_error":true,"error":{"code":429,"message":"API Error: 429 private-object-rate-limit"}}`)
	case "malformed-diagnostics-zero-exit":
		fmt.Println(`{"type":"stream_event","event":{"type":"content_block_delta","delta":{"type":"text_delta","text":"partial-text"}}}`)
		fmt.Println(`{"type":"result","subtype":"error_during_execution","is_error":true,"error":123,"errors":"not-an-array","result":456}`)
	case "stale-then-backend":
		if slices.Contains(os.Args, "--resume") {
			fmt.Fprintln(os.Stderr, "session not found: stale")
			os.Exit(1)
		}
		fmt.Println(`{"type":"result","subtype":"error_during_execution","is_error":true,"result":"API Error: 422 private-model-error"}`)
		os.Exit(1)
	}
}

func TestCrossPlatformCoverageStreamResultBackendErrorAndEnvelope(t *testing.T) {
	for _, tc := range []struct {
		raw  string
		want string
	}{
		{`{"error":"e1","error_message":"e2","errors":["e3"],"result":"r1"}`, "e1"},
		{`{"error":{"code":500,"message":"obj-e1"},"result":"r1"}`, "obj-e1"},
		{`{"error_message":"e2","errors":["e3"],"result":"r1"}`, "e2"},
		{`{"errors":[" ","e3",{"message":"e4"}],"result":"r1"}`, "e3\ne4"},
		{`{"errors":"not-an-array","result":"r1"}`, "r1"},
		{`{"error":123,"result":"r1","message":{"content":[{"type":"text","text":"m1"}]}}`, "r1"},
		{`{"message":{"content":[{"type":"thinking","text":"skip"},{"type":"text","text":"m1"}]}}`, "m1"},
		{`{}`, ""},
		{`not-json`, ""},
	} {
		if got := extractStreamJSONErrorText(tc.raw); got != tc.want {
			t.Fatalf("extractStreamJSONErrorText(%s) = %q, want %q", tc.raw, got, tc.want)
		}
	}

	swapHelper := func(t *testing.T, mode string) {
		t.Helper()
		t.Setenv("DWS_STREAM_BACKEND_HELPER", mode)
		testseam.Swap(t, &connectStreamCommandContext, func(ctx context.Context, _ string, args ...string) *exec.Cmd {
			cmdArgs := append([]string{"-test.run=^TestStreamBackendErrorHelperProcess$", "--"}, args...)
			return exec.CommandContext(ctx, os.Args[0], cmdArgs...)
		})
	}

	for _, mode := range []string{"backend-nonzero", "backend-zero", "object-backend-error-zero-exit"} {
		t.Run(mode, func(t *testing.T) {
			swapHelper(t, mode)
			sessions := newConvSessions("")
			oldID := sessions.id("conv")
			f := &execForwarder{name: "claudecode", argv: []string{"claude"}, streamArgv: []string{"claude"}, parser: "cc", sessions: sessions, workDir: t.TempDir(), timeout: 5 * time.Second}

			runnerCtx := context.WithValue(context.Background(), runnerTurnKey{}, runnerTurn{})
			_, err := f.forwardStream(runnerCtx, "conv", "hi", func(string) {})
			if !errors.Is(err, errRunnerBackend) {
				t.Fatalf("%s runner err = %v, want errRunnerBackend", mode, err)
			}
			if strings.Contains(err.Error(), "private-") {
				t.Fatalf("%s leaked private error: %v", mode, err)
			}
			if sessions.id("conv") == oldID {
				t.Fatalf("%s did not reset session", mode)
			}

			reply, err := f.forwardStream(context.Background(), "conv", "hi", func(string) {})
			if err != nil || !strings.Contains(reply, "AI 后端调用失败") {
				t.Fatalf("%s interactive reply=%q err=%v", mode, reply, err)
			}
		})
	}

	for _, mode := range []string{"non-backend-error", "object-error-zero-exit", "malformed-diagnostics-zero-exit"} {
		t.Run(mode, func(t *testing.T) {
			swapHelper(t, mode)
			f := &execForwarder{name: "claudecode", argv: []string{"claude"}, streamArgv: []string{"claude"}, parser: "cc", workDir: t.TempDir(), timeout: 5 * time.Second}
			if got, err := f.forwardStream(context.Background(), "conv", "hi", func(string) {}); err == nil || got != "" || errors.Is(err, errRunnerBackend) {
				t.Fatalf("%s must fail cleanly without surfacing partial output: got=%q err=%v", mode, got, err)
			}
		})
	}

	t.Run("stale-session-retry-backend-error-in-runner", func(t *testing.T) {
		swapHelper(t, "stale-then-backend")
		sessions := newConvSessions("")
		_ = sessions.id("conv")
		f := &execForwarder{name: "claudecode", argv: []string{"claude"}, streamArgv: []string{"claude"}, parser: "cc", sessions: sessions, workDir: t.TempDir(), timeout: 5 * time.Second}
		runnerCtx := context.WithValue(context.Background(), runnerTurnKey{}, runnerTurn{})
		_, err := f.forwardStream(runnerCtx, "conv", "hi", func(string) {})
		if !errors.Is(err, errRunnerBackend) {
			t.Fatalf("stale retry backend error = %v, want errRunnerBackend", err)
		}
	})
}
