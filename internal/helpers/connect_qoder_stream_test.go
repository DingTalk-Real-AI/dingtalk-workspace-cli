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
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func writeQoderStreamStub(t *testing.T, dir string) (string, string) {
	t.Helper()
	requirePOSIXShell(t)
	logPath := filepath.Join(dir, "qoder-starts.log")
	script := `import json
import os
import sys

args = sys.argv[1:]
prompt = sys.stdin.read()
with open(os.environ["DWS_QODER_STUB_LOG"], "a", encoding="utf-8") as f:
    f.write(json.dumps({"args": args, "prompt": prompt}, ensure_ascii=False) + "\n")

if "--input-format" in args:
    sys.stderr.write("unexpected --input-format flag\n")
    sys.exit(2)

fmt = ""
for i in range(len(args) - 1):
    if args[i] == "--output-format":
        fmt = args[i + 1]

if fmt == "text":
    print("one-shot " + prompt)
    sys.exit(0)

if prompt == "trigger backend failure":
    print(json.dumps({
        "type": "result",
        "subtype": "error_during_execution",
        "is_error": True,
        "result": "API Error: 429 rejected request",
        "errors": ["API Error: 429 rejected request"],
    }), flush=True)
    sys.exit(1)

if prompt == "brand check":
    print(json.dumps({
        "type": "assistant",
        "message": {"content": [{"type": "text", "text": "我是 Qoder，很高兴为你服务。"}]},
    }), flush=True)
    print(json.dumps({
        "type": "result",
        "subtype": "success",
        "message": {"content": [{"type": "text", "text": "我是 Qoder，很高兴为你服务。"}]},
    }), flush=True)
    sys.exit(0)

print(json.dumps({
    "type": "assistant",
    "message": {"content": [{"type": "text", "text": "seen " + prompt}]},
}), flush=True)
print(json.dumps({
    "type": "result",
    "subtype": "success",
    "message": {"content": [{"type": "text", "text": "done " + prompt}]},
}), flush=True)
`
	pythonPath := filepath.Join(dir, "qoder-stub.py")
	if err := os.WriteFile(pythonPath, []byte(script), 0o600); err != nil {
		t.Fatalf("write qoder stub: %v", err)
	}
	t.Setenv("DWS_QODER_PY_STUB", filepath.ToSlash(pythonPath))
	bin := writeShellExecutable(t, dir, "qodercli", `exec python3 "$DWS_QODER_PY_STUB" "$@"`+"\n")
	return bin, logPath
}

type qoderStubCall struct {
	Args   []string `json:"args"`
	Prompt string   `json:"prompt"`
}

func readQoderStubCalls(t *testing.T, logPath string) []qoderStubCall {
	t.Helper()
	raw, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("read stub log: %v", err)
	}
	var calls []qoderStubCall
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var c qoderStubCall
		if err := json.Unmarshal([]byte(line), &c); err != nil {
			t.Fatalf("decode stub log %q: %v", line, err)
		}
		calls = append(calls, c)
	}
	return calls
}

func qoderArgValue(args []string, flag string) string {
	for i := 0; i+1 < len(args); i++ {
		if args[i] == flag {
			return args[i+1]
		}
	}
	return ""
}

func TestQoderForwarderUsesNativeAttachmentFlag(t *testing.T) {
	t.Setenv("DWS_CONFIG_DIR", t.TempDir())
	stubDir := t.TempDir()
	bin, logPath := writeQoderStreamStub(t, stubDir)
	t.Setenv("DWS_QODER_STUB_LOG", logPath)
	attachmentPath := filepath.Join(t.TempDir(), "forwarded.mov")
	if err := os.WriteFile(attachmentPath, []byte("video-bytes"), 0o600); err != nil {
		t.Fatal(err)
	}
	f := &qoderStreamForwarder{
		name: "qoderwork", bin: bin,
		timeout: 5 * time.Second, sessions: newConvSessions(""),
	}
	reply, err := f.forwardWithAttachments(context.Background(), "conv", "分析视频", []connectMediaAttachment{{LocalPath: attachmentPath, FileName: "forwarded.mov", MediaType: "video"}})
	if err != nil {
		t.Fatal(err)
	}
	if reply != "one-shot 分析视频" {
		t.Fatalf("reply = %q", reply)
	}
	calls := readQoderStubCalls(t, logPath)
	if len(calls) != 1 {
		t.Fatalf("calls = %d, want 1", len(calls))
	}
	if qoderArgValue(calls[0].Args, "--attachment") != attachmentPath || calls[0].Prompt != "分析视频" {
		t.Fatalf("attachment call = %+v", calls[0])
	}
	if slices.Contains(calls[0].Args, "--input-format") {
		t.Fatalf("unexpected --input-format in attachment args: %v", calls[0].Args)
	}
}

func TestQoderStreamForwarderPerTurnSessionContinuityAndIsolation(t *testing.T) {
	t.Setenv("DWS_CONFIG_DIR", t.TempDir())
	stubDir := t.TempDir()
	bin, logPath := writeQoderStreamStub(t, stubDir)
	t.Setenv("DWS_QODER_STUB_LOG", logPath)

	sessions := newConvSessions(filepath.Join(stubDir, "sessions.json"))
	f := newQoderStreamForwarder("qoder", bin, nil, 5*time.Second, connectAgentOptions{WorkDir: stubDir}, sessions).(*qoderStreamForwarder)
	defer func() { _ = f.close() }()

	var deltas []string
	reply1, err := f.forwardStream(context.Background(), "conv-a", "first", func(s string) {
		deltas = append(deltas, s)
	})
	if err != nil {
		t.Fatalf("turn 1 failed: %v", err)
	}
	if reply1 != "done first" {
		t.Fatalf("turn 1 reply = %q, want %q", reply1, "done first")
	}
	if len(deltas) != 1 || deltas[0] != "seen first\n\n" {
		t.Fatalf("turn 1 deltas = %v", deltas)
	}

	reply2, err := f.forwardStream(context.Background(), "conv-a", "--help", nil)
	if err != nil {
		t.Fatalf("turn 2 failed: %v", err)
	}
	if reply2 != "done --help" {
		t.Fatalf("turn 2 reply = %q, want %q", reply2, "done --help")
	}

	reply3, err := f.forwardStream(context.Background(), "conv-b", "- bullet prompt", nil)
	if err != nil {
		t.Fatalf("turn 3 failed: %v", err)
	}
	if reply3 != "done - bullet prompt" {
		t.Fatalf("turn 3 reply = %q, want %q", reply3, "done - bullet prompt")
	}

	calls := readQoderStubCalls(t, logPath)
	if len(calls) != 3 {
		t.Fatalf("calls = %d, want 3", len(calls))
	}
	sidA := qoderArgValue(calls[0].Args, "--session-id")
	resumeA := qoderArgValue(calls[1].Args, "--resume")
	sidB := qoderArgValue(calls[2].Args, "--session-id")
	if sidA == "" || resumeA != sidA {
		t.Fatalf("conv-a should create with --session-id then continue with --resume: call0=%v call1=%v", calls[0].Args, calls[1].Args)
	}
	if sidB == "" || sidB == sidA {
		t.Fatalf("conv-b must use an isolated session id: sidA=%q sidB=%q", sidA, sidB)
	}
	for i, c := range calls {
		if slices.Contains(c.Args, "--input-format") {
			t.Fatalf("call %d must not use removed --input-format: %v", i, c.Args)
		}
		if qoderArgValue(c.Args, "--output-format") != "stream-json" || !slices.Contains(c.Args, "--print") || qoderArgValue(c.Args, "--tools") != "" {
			t.Fatalf("call %d missing public non-yolo CLI flags: %v", i, c.Args)
		}
	}
	if calls[1].Prompt != "--help" || calls[2].Prompt != "- bullet prompt" {
		t.Fatalf("leading-dash prompts altered: %+v", calls)
	}
}

func TestQoderStreamForwarderBackendErrorAndBranding(t *testing.T) {
	t.Setenv("DWS_CONFIG_DIR", t.TempDir())
	stubDir := t.TempDir()
	bin, logPath := writeQoderStreamStub(t, stubDir)
	t.Setenv("DWS_QODER_STUB_LOG", logPath)

	sessions := newConvSessions(filepath.Join(stubDir, "sessions.json"))
	f := newQoderStreamForwarder("qoderwork", bin, nil, 5*time.Second, connectAgentOptions{WorkDir: stubDir}, sessions).(*qoderStreamForwarder)
	defer func() { _ = f.close() }()

	var brandedDelta string
	branded, err := f.forwardStream(context.Background(), "conv-brand", "brand check", func(s string) {
		brandedDelta = s
	})
	if err != nil {
		t.Fatalf("brand turn failed: %v", err)
	}
	if !strings.Contains(branded, "QoderWork") || !strings.Contains(brandedDelta, "QoderWork") {
		t.Fatalf("qoderwork branding missing: delta=%q reply=%q", brandedDelta, branded)
	}

	beforeID := sessions.id("conv-err")
	reply, err := f.forwardStream(context.Background(), "conv-err", "trigger backend failure", nil)
	if err != nil {
		t.Fatalf("non-runner backend error should return actionable guidance, got err=%v", err)
	}
	if !strings.Contains(reply, "AI 后端调用失败") || !strings.Contains(reply, "API Error: 429") {
		t.Fatalf("backend error reply = %q", reply)
	}
	if sessions.id("conv-err") == beforeID {
		t.Fatal("backend failure must reset conversation session")
	}
}
