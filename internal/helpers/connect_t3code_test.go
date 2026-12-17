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
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/testseam"
)

// fakeT3Script simulates `t3 thread` subcommands (`list`, `show`, `start`,
// `send`) for end-to-end subprocess tests. Only explicitly inspected env keys are
// written to $T3CODE_FAKE_DIR/last-env-check so host secrets are never dumped.
const fakeT3Script = `#!/bin/sh
d="$T3CODE_FAKE_DIR"
mode=" $T3CODE_FAKE_MODE "
printf '%s\n' "$*" >> "$d/log"

case "$mode" in
*" wrapper_127 "*)
  echo "T3 Code has moved or been removed. Open the app once to update this command." >&2
  exit 127
  ;;
*" unknown_cmd "*)
  printf '\nERROR\n  Unknown command "thread". Use "t3 --help"\n' >&2
  exit 1
  ;;
esac

if [ "$1" != "thread" ]; then
  echo "Error: unknown command '$1'" >&2
  exit 1
fi
sub="$2"
shift 2

case "$sub" in
list)
  case "$mode" in
  *" list_server_down "*)
    echo "No running T3 Code server uses /tmp/t3. Start T3 Code, then retry." >&2; exit 1 ;;
  *" list_no_project "*)
    echo "No T3 Code project matches '/missing'. Pass a project id or a path inside a project." >&2; exit 1 ;;
  *" list_incompatible "*)
    echo "This T3 Code server has no t3_thread_list tool. Update T3 Code, then retry." >&2; exit 1 ;;
  *" list_bad_json "*)
    echo "not-json"; exit 0 ;;
  *" list_conflict_projects "*)
    echo '[{"threadId":"thr-1","projectId":"prj-1"},{"threadId":"thr-2","projectId":"prj-2"}]'; exit 0 ;;
  *" list_sleep "*)
    sleep 0.3; echo '[]'; exit 0 ;;
  *" list_empty "*)
    echo '[]'; exit 0 ;;
  esac
  echo '[{"threadId":"thr-existing","projectId":"prj-1"}]'
  exit 0
  ;;

show)
  tid="$1"
  case "$mode" in
  *" show_not_found "*)
    echo "The thread was not found." >&2; exit 1 ;;
  *" show_no_longer_on "*)
    echo "That thread is no longer on remote host." >&2; exit 1 ;;
  *" show_server_down "*)
    echo "No running T3 Code server uses /tmp/t3." >&2; exit 1 ;;
  *" show_bad_json "*)
    echo "{broken"; exit 0 ;;
  *" show_archived "*)
    printf '{"thread":{"threadId":"%s","projectId":"prj-1","archived":true,"readOnly":false}}\n' "$tid"; exit 0 ;;
  *" show_readonly "*)
    printf '{"thread":{"threadId":"%s","projectId":"prj-1","archived":false,"readOnly":true}}\n' "$tid"; exit 0 ;;
  *" show_wrong_project "*)
    printf '{"thread":{"threadId":"%s","projectId":"prj-other","archived":false,"readOnly":false}}\n' "$tid"; exit 0 ;;
  *" show_missing_project "*)
    printf '{"thread":{"threadId":"%s","projectId":"","archived":false,"readOnly":false}}\n' "$tid"; exit 0 ;;
  *" show_wrong_id "*)
    printf '{"thread":{"threadId":"thr-different","projectId":"prj-1","archived":false,"readOnly":false}}\n'; exit 0 ;;
  esac
  printf '{"thread":{"threadId":"%s","projectId":"prj-1","archived":false,"readOnly":false}}\n' "$tid"
  exit 0
  ;;

start)
  msg=$(cat)
  printf '%s' "$msg" > "$d/last-stdin"
  printf 'DWS_DUMP_RAW=%s\nT3CODE_HOME=%s\nT3CODE_THREAD_ID=%s\nDWS_CLIENT_SECRET=%s\nDWS_ACCESS_TOKEN=%s\n' \
    "${DWS_DUMP_RAW-__UNSET__}" "${T3CODE_HOME-__UNSET__}" "${T3CODE_THREAD_ID-__UNSET__}" \
    "${DWS_CLIENT_SECRET-__UNSET__}" "${DWS_ACCESS_TOKEN-__UNSET__}" > "$d/last-env-check"
  case "$mode" in
  *" start_sleep "*)
    sleep 0.3; exit 0 ;;
  *" start_needs_input "*)
    if [ ! -f "$d/started-once" ]; then
      touch "$d/started-once"
      echo '{"threadId":"thr-wait-1","projectId":"prj-poison","status":"waiting","reply":null}'
      exit 2
    fi ;;
  *" start_ended_failed_with_pid "*)
    echo '{"threadId":"thr-fail","projectId":"prj-poison","status":"failed","reply":null}'
    exit 1 ;;
  esac
  n=$(cat "$d/n" 2>/dev/null || echo 0)
  n=$((n + 1))
  echo "$n" > "$d/n"
  printf '{"threadId":"thr-%s","projectId":"prj-1","status":"completed","reply":"started thr-%s: %s"}\n' "$n" "$n" "$(printf '%s' "$msg" | tr '\n' ' ')"
  exit 0
  ;;

send)
  tid=""
  for a in "$@"; do
    case "$a" in
    --wait|--json|-) ;;
    *) if [ -z "$tid" ]; then tid="$a"; fi ;;
    esac
  done
  msg=$(cat)
  printf '%s' "$msg" > "$d/last-stdin"
  case "$mode" in
  *" send_serial_check "*)
    lockdir="$d/active-$tid"
    if ! mkdir "$lockdir" 2>/dev/null; then
      echo "CONCURRENT_OVERLAP:$tid" >> "$d/overlap"
    fi
    printf 'enter:%s:%s\n' "$tid" "$msg" >> "$d/trace"
    sleep 0.08
    printf 'exit:%s:%s\n' "$tid" "$msg" >> "$d/trace"
    rmdir "$lockdir" 2>/dev/null || true
    ;;
  *" send_sleep "*)
    sleep 0.3; exit 0 ;;
  *" send_needs_input "*)
    printf '{"threadId":"%s","status":"waiting","reply":null}\n' "$tid"; exit 2 ;;
  *" send_multi_waiting "*)
    echo "Thread $tid is waiting on 3 questions. Answer them in T3 Code." >&2; exit 1 ;;
  esac
  printf '{"threadId":"%s","status":"completed","reply":"sent %s: %s"}\n' "$tid" "$tid" "$(printf '%s' "$msg" | tr '\n' ' ')"
  exit 0
  ;;
esac

echo "Error: unknown subcommand '$sub'" >&2
exit 1
`

type fakeT3 struct {
	t       *testing.T
	dir     string
	bin     string
	workDir string
}

func newFakeT3(t *testing.T, mode string) *fakeT3 {
	t.Helper()
	dir := filepath.Clean(t.TempDir())
	workDir := filepath.Clean(t.TempDir())
	bin := testExecutablePath(dir, "t3")
	shell, err := exec.LookPath("sh")
	if err != nil {
		t.Fatal(err)
	}
	testseam.Swap(t, &t3codeWaitDelay, 50*time.Millisecond)
	testseam.Swap(t, &t3codeExecCommand, func(ctx context.Context, name string, args ...string) *exec.Cmd {
		if !strings.EqualFold(name, bin) {
			return exec.CommandContext(ctx, name, args...)
		}
		return exec.CommandContext(ctx, shell, append([]string{filepath.ToSlash(name)}, args...)...)
	})
	if err := os.WriteFile(bin, []byte(fakeT3Script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("T3CODE_FAKE_DIR", filepath.ToSlash(dir))
	t.Setenv("T3CODE_FAKE_MODE", mode)
	t.Setenv("T3CODE_HOME", filepath.Join(dir, "t3home"))
	t.Setenv("HOME", filepath.Join(dir, "home"))
	t.Setenv("USERPROFILE", filepath.Join(dir, "home"))
	t.Setenv("DWS_CONFIG_DIR", filepath.Join(dir, "dws-config"))
	return &fakeT3{t: t, dir: dir, bin: bin, workDir: workDir}
}

func (ft *fakeT3) setMode(mode string) { ft.t.Setenv("T3CODE_FAKE_MODE", mode) }

func (ft *fakeT3) log() string {
	raw, _ := os.ReadFile(filepath.Join(ft.dir, "log"))
	return string(raw)
}

func (ft *fakeT3) lastStdin() string {
	raw, _ := os.ReadFile(filepath.Join(ft.dir, "last-stdin"))
	return string(raw)
}

func (ft *fakeT3) lastEnvCheck() map[string]string {
	raw, _ := os.ReadFile(filepath.Join(ft.dir, "last-env-check"))
	out := make(map[string]string)
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		if k, v, ok := strings.Cut(line, "="); ok {
			out[k] = v
		}
	}
	return out
}

func (ft *fakeT3) countCalls(prefix string) int {
	n := 0
	for _, line := range strings.Split(ft.log(), "\n") {
		if strings.HasPrefix(line, prefix) {
			n++
		}
	}
	return n
}

func runT3CodeCLI(args ...string) (string, error) {
	root := newDevAppTestRoot(&captureRunner{})
	if args[0] == "dingtalk-tag" {
		root.AddCommand(deapHandler{}.Command(&captureRunner{}))
	}
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&out)
	root.SetArgs(args)
	err := corecmd.ExecuteForTest(root)
	return out.String(), err
}

func TestCrossPlatformCoverageT3CodeRegistrationAndThreeEntries(t *testing.T) {
	clearChannelEnv(t)
	ft := newFakeT3(t, "")
	t.Setenv("DWS_AGENT_WORKDIR", "")
	t.Setenv("DWS_AGENT_MODEL", "")
	t.Setenv("DWS_AGENT_CMD", "")

	// Registry & capabilities
	if _, ok := agentSpecs["t3code"]; !ok {
		t.Fatal("t3code missing from agentSpecs")
	}
	if _, ok := connectChannels["t3code"]; !ok {
		t.Fatal("t3code missing from connectChannels")
	}
	if !slices.Contains(digitalEmployeeChannels(), "t3code") || !slices.Contains(runnerSupportedChannels(), "t3code") {
		t.Fatal("t3code missing from digital employee or runner channel lists")
	}
	if caps := runnerChannelCapabilities("t3code"); !slices.Equal(caps, []string{runnerCapCancel}) {
		t.Fatalf("runnerChannelCapabilities(t3code) = %v, want [cancel]", caps)
	}
	// Never implicitly selected by auto-detection.
	t.Setenv("PATH", ft.dir)
	if ch, _ := resolveConnectChannel("auto"); ch == "t3code" {
		t.Fatal("resolveConnectChannel(auto) must not auto-select t3code")
	}
	runnerCmd := newRunnerConnectCommand()
	_ = runnerCmd.Flags().Set("channel", "auto")
	if ch, err := resolveRunnerChannel(runnerCmd); err == nil && ch == "t3code" {
		t.Fatal("resolveRunnerChannel(auto) must not fall back to t3code")
	}

	// resolveExecAgent rejects DWS_AGENT_CMD directly for t3code.
	t.Setenv("DWS_AGENT_CMD", "echo")
	if _, _, err := resolveExecAgent("t3code"); err == nil || apperrors.ExitCode(err) != apperrors.ExitCodeValidation {
		t.Fatalf("resolveExecAgent(t3code) with DWS_AGENT_CMD must fail validation: %v", err)
	}
	t.Setenv("DWS_AGENT_CMD", "")

	// Binary fallback order: PATH -> $T3CODE_HOME/bin/t3 -> ~/.t3/bin/t3 -> missing without DWS_AGENT_CMD hint.
	t.Setenv("PATH", t.TempDir())
	t3HomeBinDir := filepath.Join(os.Getenv("T3CODE_HOME"), "bin")
	homeBinDir := filepath.Join(os.Getenv("HOME"), ".t3", "bin")
	if err := os.MkdirAll(homeBinDir, 0o755); err != nil {
		t.Fatal(err)
	}
	homeBin := testExecutablePath(homeBinDir, "t3")
	if err := os.WriteFile(homeBin, []byte(fakeT3Script), 0o755); err != nil {
		t.Fatal(err)
	}
	if got, ok := locateT3CodeBinary(agentSpecs["t3code"]); !ok || filepath.Clean(got) != filepath.Clean(homeBin) {
		t.Fatalf("HOME fallback: got %q ok=%v, want %q", got, ok, homeBin)
	}
	if err := os.MkdirAll(t3HomeBinDir, 0o755); err != nil {
		t.Fatal(err)
	}
	t3HomeBin := testExecutablePath(t3HomeBinDir, "t3")
	if err := os.WriteFile(t3HomeBin, []byte(fakeT3Script), 0o755); err != nil {
		t.Fatal(err)
	}
	if got, ok := locateT3CodeBinary(agentSpecs["t3code"]); !ok || filepath.Clean(got) != filepath.Clean(t3HomeBin) {
		t.Fatalf("T3CODE_HOME fallback: got %q ok=%v, want %q", got, ok, t3HomeBin)
	}
	_ = os.Remove(homeBin)
	_ = os.Remove(t3HomeBin)
	if _, _, err := resolveExecAgent("t3code"); err == nil || strings.Contains(err.Error(), "DWS_AGENT_CMD") {
		t.Fatalf("missing t3code error must not mention DWS_AGENT_CMD: %v", err)
	}

	// Restore PATH to fake t3 dir for CLI dry-run & validation checks across all 3 entries.
	t.Setenv("PATH", ft.dir+string(os.PathListSeparator)+os.Getenv("PATH"))

	// Entry 1: dev connect --dry-run (0 subprocesses)
	out, err := runT3CodeCLI("dev", "connect", "--channel", "t3code", "--agent-workdir", ft.workDir, "--robot-client-id", "cid", "--robot-client-secret", "sec", "--dry-run")
	if err != nil {
		t.Fatalf("dev connect dry-run failed: %v\n%s", err, out)
	}
	for _, want := range []string{`"stream-bridge-t3code-cli"`, `"per-conversation-t3code-thread"`, `"installed": true`} {
		if !strings.Contains(out, want) {
			t.Fatalf("dev connect dry-run missing %s:\n%s", want, out)
		}
	}
	if strings.Contains(out, `"yolo"`) || ft.log() != "" {
		t.Fatalf("dry-run leaked yolo or ran subprocess: log=%q", ft.log())
	}
	if payload := connectAgentOptionsPayload("t3code", connectAgentOptions{WorkDir: ft.workDir, Memory: false}); payload["memory"] != "disabled" {
		t.Fatalf("payload memory = %v, want disabled", payload["memory"])
	}

	// Reject overrides & missing workdir across dev connect and dingtalk-tag connect.
	for _, product := range []string{"dev", "dingtalk-tag"} {
		baseArgs := []string{product, "connect", "--channel", "t3code", "--dry-run"}
		if product == "dev" {
			baseArgs = append(baseArgs, "--robot-client-id", "cid", "--robot-client-secret", "sec")
		} else {
			baseArgs = append(baseArgs, "--agent-uuid", "agent-1")
		}
		if _, err := runT3CodeCLI(baseArgs...); err == nil || apperrors.ExitCode(err) != apperrors.ExitCodeValidation {
			t.Fatalf("%s missing workdir must fail validation: %v", product, err)
		}
		withWorkdir := append(append([]string(nil), baseArgs...), "--agent-workdir", ft.workDir)
		for _, bad := range [][]string{
			{"--agent-cmd", "echo"},
			{"--agent-permission-mode", "ask"},
			{"--agent-approval-mode", "yolo"},
			{"--yolo"},
			{"--agent-model", "invalid-model-no-slash"},
		} {
			if _, err := runT3CodeCLI(append(append([]string(nil), withWorkdir...), bad...)...); err == nil || apperrors.ExitCode(err) != apperrors.ExitCodeValidation {
				t.Fatalf("%s with %v must fail validation: %v", product, bad, err)
			}
		}
	}

	// Entry 2: dingtalk-tag connect --dry-run
	out, err = runT3CodeCLI("dingtalk-tag", "connect", "--agent-uuid", "agent-1", "--channel", "t3code", "--agent-workdir", ft.workDir, "--dry-run", "--format", "json")
	if err != nil || !strings.Contains(out, `"t3code"`) {
		t.Fatalf("dingtalk-tag connect dry-run failed: %v\n%s", err, out)
	}

	// Entry 3: dev runner connect option validation (including whitespace-only env not triggering false reject)
	t.Setenv("DWS_AGENT_PERMISSION_MODE", "   ")
	rcmd := newRunnerConnectCommand()
	_ = rcmd.Flags().Set("channel", "t3code")
	_ = rcmd.Flags().Set("agent-workdir", ft.workDir)
	ropts, err := parseRunnerAgentOptions(rcmd, "t3code")
	if err != nil || ropts.CodexInitialPermissionMode != "t3code" {
		t.Fatalf("parseRunnerAgentOptions(t3code) = %+v err=%v", ropts, err)
	}
	t.Setenv("DWS_AGENT_PERMISSION_MODE", "")
	for _, flag := range []struct{ name, val string }{
		{"yolo", "true"},
		{"agent-permission-mode", "ask"},
		{"agent-approval-mode", "yolo"},
		{"agent-cmd", "echo"},
		{"agent-model", "no-provider"},
	} {
		badCmd := newRunnerConnectCommand()
		_ = badCmd.Flags().Set("channel", "t3code")
		_ = badCmd.Flags().Set("agent-workdir", ft.workDir)
		_ = badCmd.Flags().Set(flag.name, flag.val)
		if _, err := parseRunnerAgentOptions(badCmd, "t3code"); err == nil {
			t.Fatalf("runner t3code accepted %s=%s", flag.name, flag.val)
		}
	}
}

func TestCrossPlatformCoverageT3CodeEnvIsolationAndOptions(t *testing.T) {
	clearChannelEnv(t)
	ft := newFakeT3(t, "")

	base := []string{
		"PATH=/usr/bin",
		"T3CODE_HOME=/custom/t3",
		"T3CODE_THREAD_ID=parent-thr-99",
		"t3code_thread_id=lower-thr",
		"DWS_CLIENT_ID=secret-cid",
		"DWS_CLIENT_SECRET=secret-sec",
		"dws_refresh_token=secret-ref",
		"DWS_DUMP_RAW=1",
		"KEEP_ME=ok",
	}
	gotEnv := t3codeSubprocessEnv(base)
	envMap := make(map[string]string, len(gotEnv))
	for _, item := range gotEnv {
		if k, v, ok := strings.Cut(item, "="); ok {
			envMap[strings.ToUpper(k)] = v
		}
	}
	for _, stripped := range []string{"DWS_CLIENT_ID", "DWS_CLIENT_SECRET", "DWS_REFRESH_TOKEN", "T3CODE_THREAD_ID"} {
		if _, exists := envMap[stripped]; exists {
			t.Fatalf("t3codeSubprocessEnv did not strip key %s", stripped)
		}
	}
	if envMap["DWS_DUMP_RAW"] != "0" || envMap["T3CODE_HOME"] != "/custom/t3" || envMap["KEEP_ME"] != "ok" {
		t.Fatal("t3codeSubprocessEnv failed to preserve required keys")
	}

	if p, m, err := parseT3CodeModel("codex/gpt-5.3-codex"); err != nil || p != "codex" || m != "gpt-5.3-codex" {
		t.Fatalf("parseT3CodeModel valid failed: %q %q %v", p, m, err)
	}
	for _, bad := range []string{"gpt-5", "/gpt-5", "codex/", "-codex/gpt-5", "codex/-gpt", "codex/gpt 5", "codex/gpt\n5"} {
		if _, _, err := parseT3CodeModel(bad); err == nil {
			t.Fatalf("parseT3CodeModel(%q) should fail", bad)
		}
	}
	if _, err := newT3CodeForwarder(ft.bin, 0, connectAgentOptions{WorkDir: ""}, "s"); err == nil {
		t.Fatal("empty workdir must fail")
	}
	if _, err := newT3CodeForwarder(ft.bin, 0, connectAgentOptions{WorkDir: filepath.Join(ft.dir, "missing")}, "s"); err == nil {
		t.Fatal("non-existent workdir must fail")
	}

	p1 := t3codeSessionStorePath("bot-a", "/t3/one", "/repo/a")
	p2 := t3codeSessionStorePath("bot-b", "/t3/one", "/repo/a")
	p3 := t3codeSessionStorePath("bot-a", "/t3/two", "/repo/a")
	p4 := t3codeSessionStorePath("bot-a", "/t3/one", "/repo/b")
	if len(map[string]struct{}{p1: {}, p2: {}, p3: {}, p4: {}}) != 4 || t3codeSessionStorePath("", "/t3/one", "/repo/a") != "" {
		t.Fatal("session store scoping mismatch")
	}

	fwd, err := newT3CodeForwarder(ft.bin, 0, connectAgentOptions{WorkDir: ft.workDir, Model: "codex/gpt-5", Memory: true}, "scope-1")
	if err != nil {
		t.Fatal(err)
	}
	f := fwd.(*t3codeForwarder)
	if f.canStream() || !strings.Contains(f.label(), "codex/gpt-5") || !strings.Contains(f.label(), "thread-memory") {
		t.Fatalf("unexpected forwarder metadata: canStream=%v label=%s", f.canStream(), f.label())
	}
}

func TestCrossPlatformCoverageT3CodePreflightAndErrors(t *testing.T) {
	clearChannelEnv(t)
	ft := newFakeT3(t, "")
	fwd, err := newT3CodeForwarder(ft.bin, 0, connectAgentOptions{WorkDir: ft.workDir, Memory: true}, "emp-1")
	if err != nil {
		t.Fatal(err)
	}
	f := fwd.(*t3codeForwarder)

	if err := prepareEmployeeForwarder(context.Background(), f); err != nil {
		t.Fatalf("preflight failed: %v", err)
	}
	if f.cachedProjectID() != "prj-1" || strings.Contains(ft.log(), "project add") {
		t.Fatalf("projectID=%q log=%s", f.cachedProjectID(), ft.log())
	}

	cases := []struct {
		mode       string
		wantCode   string
		wantBroken bool
	}{
		{"list_server_down", t3codeCodeUnavailable, false},
		{"list_no_project", t3codeCodeProjectNotFound, false},
		{"list_incompatible", t3codeCodeIncompatible, false},
		{"unknown_cmd", t3codeCodeIncompatible, false},
		{"list_bad_json", t3codeCodeIncompatible, false},
		{"list_conflict_projects", t3codeCodeIncompatible, false},
		{"wrapper_127", t3codeCodeUnavailable, true},
	}
	for _, tc := range cases {
		t.Run(tc.mode, func(t *testing.T) {
			ft.setMode(tc.mode)
			err := f.preflight(context.Background())
			var t3Err *t3codeTurnError
			if !errors.As(err, &t3Err) || t3Err.Code != tc.wantCode || t3Err.Submitted || t3Err.BrokenBin != tc.wantBroken {
				t.Fatalf("got %+v (%v), want code=%s submitted=false broken=%v", t3Err, err, tc.wantCode, tc.wantBroken)
			}
			if tc.wantBroken && strings.Contains(t3Err.Error(), "DWS_AGENT_CMD") {
				t.Fatalf("wrapper_127 must not mention DWS_AGENT_CMD: %s", t3Err.Error())
			}
		})
	}

	testseam.Swap(t, &t3codePreflightTimeout, 60*time.Millisecond)
	ft.setMode("list_sleep")
	var t3Err *t3codeTurnError
	if err := f.preflight(context.Background()); !errors.As(err, &t3Err) || t3Err.Code != t3codeCodeUnavailable || t3Err.Submitted {
		t.Fatalf("preflight timeout got %v", err)
	}
}

func TestCrossPlatformCoverageT3CodeTurnLifecycleAndResume(t *testing.T) {
	clearChannelEnv(t)
	ft := newFakeT3(t, "")
	t.Setenv("DWS_CLIENT_SECRET", "injected-secret")
	t.Setenv("DWS_ACCESS_TOKEN", "injected-token")
	t.Setenv("T3CODE_THREAD_ID", "injected-parent-thread")

	fwd, err := newT3CodeForwarder(ft.bin, 0, connectAgentOptions{
		WorkDir: ft.workDir,
		Model:   "codex/gpt-5.3-codex",
		Memory:  true,
	}, "bot-life")
	if err != nil {
		t.Fatal(err)
	}
	f := fwd.(*t3codeForwarder)

	// Turn 1: stdin `-` preserves leading `-` & newlines; model flags passed; env sanitized without dumping host env.
	prompt1 := "--flag-like-first-line\nsecond line"
	reply, err := f.forwardWithAttachments(context.Background(), "conv-1", prompt1, []connectMediaAttachment{{LocalPath: "/tmp/a.txt"}})
	if err != nil || !strings.Contains(reply, "started thr-1") || ft.lastStdin() != prompt1 {
		t.Fatalf("turn 1 failed: reply=%q err=%v", reply, err)
	}
	if !strings.Contains(ft.log(), "--provider codex --model gpt-5.3-codex") {
		t.Fatalf("model flags missing from log:\n%s", ft.log())
	}
	envCheck := ft.lastEnvCheck()
	for _, mustUnset := range []string{"DWS_CLIENT_SECRET", "DWS_ACCESS_TOKEN", "T3CODE_THREAD_ID"} {
		if envCheck[mustUnset] != "__UNSET__" {
			t.Fatalf("subprocess env leaked key %s", mustUnset)
		}
	}
	if envCheck["DWS_DUMP_RAW"] != "0" || envCheck["T3CODE_HOME"] == "__UNSET__" {
		t.Fatal("subprocess env missing DWS_DUMP_RAW=0 or T3CODE_HOME")
	}

	// Turn 2: resumes thr-1 via thread show + thread send.
	reply, err = f.forwardStream(context.Background(), "conv-1", "follow up", nil)
	if err != nil || !strings.Contains(reply, "sent thr-1: follow up") {
		t.Fatalf("turn 2 failed: reply=%q err=%v", reply, err)
	}

	// Non-strict resume: server down / bad JSON / vague "is no longer on" MUST keep mapping and NOT start a new thread.
	for _, preserveMode := range []struct {
		mode     string
		wantCode string
	}{
		{"show_server_down", t3codeCodeUnavailable},
		{"show_bad_json", t3codeCodeIncompatible},
		{"show_no_longer_on", t3codeCodeUnavailable},
	} {
		t.Run("preserve_"+preserveMode.mode, func(t *testing.T) {
			startsBefore := ft.countCalls("thread start")
			ft.setMode(preserveMode.mode)
			_, err := f.forward(context.Background(), "conv-1", "keep mapping")
			var te *t3codeTurnError
			if !errors.As(err, &te) || te.Code != preserveMode.wantCode || te.Submitted {
				t.Fatalf("got %+v (%v), want code=%s submitted=false", te, err, preserveMode.wantCode)
			}
			if f.sessionID("conv-1") != "thr-1" || ft.countCalls("thread start") != startsBefore {
				t.Fatalf("%s must preserve mapping thr-1 without starting new thread", preserveMode.mode)
			}
		})
	}

	// Non-strict resume: explicit missing thread clears mapping and falls back to thread start.
	ft.setMode("show_not_found")
	reply, err = f.forward(context.Background(), "conv-1", "after delete")
	if err != nil || !strings.Contains(reply, "started thr-2") {
		t.Fatalf("non-strict missing fallback failed: reply=%q err=%v", reply, err)
	}

	// Non-strict & strict resume: archived / readOnly / wrong_project / missing_project / wrong_id refuse without start/send.
	for _, badShow := range []string{"show_archived", "show_readonly", "show_wrong_project", "show_missing_project", "show_wrong_id"} {
		t.Run("nonstrict_"+badShow, func(t *testing.T) {
			startsBefore, sendsBefore := ft.countCalls("thread start"), ft.countCalls("thread send")
			ft.setMode(badShow)
			_, err := f.forward(context.Background(), "conv-1", "should refuse")
			var te *t3codeTurnError
			if !errors.As(err, &te) || te.Submitted {
				t.Fatalf("expected non-submitted t3codeTurnError, got %v", err)
			}
			if ft.countCalls("thread start") != startsBefore || ft.countCalls("thread send") != sendsBefore {
				t.Fatalf("%s must not call thread start or send", badShow)
			}
		})
		t.Run("strict_"+badShow, func(t *testing.T) {
			startsBefore := ft.countCalls("thread start")
			ft.setMode(badShow)
			strictCtx := context.WithValue(context.Background(), runnerTurnKey{}, runnerTurn{strictID: "thr-2"})
			if _, err := f.forward(strictCtx, "conv-1", "strict msg"); !errors.Is(err, errRunnerResumeStrictFailed) {
				t.Fatalf("strict %s got %v, want errRunnerResumeStrictFailed", badShow, err)
			}
			if ft.countCalls("thread start") != startsBefore {
				t.Fatalf("strict %s must never call thread start", badShow)
			}
		})
	}

	// Empty project list check: fresh forwarder with unknown projectID rejects active foreign thread.
	fwdEmpty, err := newT3CodeForwarder(ft.bin, 0, connectAgentOptions{WorkDir: ft.workDir, Memory: true}, "bot-empty")
	if err != nil {
		t.Fatal(err)
	}
	ft.setMode("list_empty")
	strictCtx := context.WithValue(context.Background(), runnerTurnKey{}, runnerTurn{strictID: "thr-foreign"})
	if _, err := fwdEmpty.forward(strictCtx, "conv-x", "hi"); !errors.Is(err, errRunnerResumeStrictFailed) {
		t.Fatalf("empty project list must reject foreign thread, got %v", err)
	}

	// /new resets local mapping so next turn starts a new thread.
	ft.setMode("")
	f.resetSession("conv-1")
	reply, err = f.forward(context.Background(), "conv-1", "brand new")
	if err != nil || !strings.Contains(reply, "started thr-3") {
		t.Fatalf("after /new expected thr-3, got reply=%q err=%v", reply, err)
	}
}

// Fast pure-function table test covering every exit-code / JSON / stderr / race edge case.
func TestCrossPlatformCoverageT3CodeParseTurnResultMatrix(t *testing.T) {
	memFwd := &t3codeForwarder{sessions: newConvSessions("")}
	statelessFwd := &t3codeForwarder{}

	// 1. Completed structured receipt wins even if ctx was cancelled right as cmd.Run returned.
	for _, ctxErr := range []error{context.Canceled, context.DeadlineExceeded} {
		reply, tid, pid, err := memFwd.parseTurnResult(t3codeCallResult{
			stdout:   `{"threadId":"thr-done","projectId":"prj-9","status":"completed","reply":"final answer"}`,
			exitCode: 0,
			ctxErr:   ctxErr,
		}, "")
		if err != nil || reply != "final answer" || tid != "thr-done" || pid != "prj-9" {
			t.Fatalf("completed+ctxErr(%v) got reply=%q tid=%q pid=%q err=%v", ctxErr, reply, tid, pid, err)
		}
	}

	// 2. Structured terminal failure wins over cancellation AND over stderr keywords ("has moved or been removed" / "unknown command").
	_, tid, _, err := memFwd.parseTurnResult(t3codeCallResult{
		stdout:   `{"threadId":"thr-fail","status":"failed","reply":null}`,
		stderr:   "T3 Code has moved or been removed; unknown command 'thread'",
		exitCode: 1,
		ctxErr:   context.Canceled,
	}, "")
	var t3Err *t3codeTurnError
	if !errors.As(err, &t3Err) || t3Err.Code != t3codeCodeTurnFailed || !t3Err.Submitted || tid != "thr-fail" {
		t.Fatalf("structured failure priority broken: %+v (%v)", t3Err, err)
	}

	// 3. Comprehensive error matrix.
	cases := []struct {
		name          string
		fwd           *t3codeForwarder
		res           t3codeCallResult
		expectedTID   string
		wantCode      string
		wantSubmitted bool
		wantMemSaved  bool
		wantBroken    bool
	}{
		{"ctx_cancel_no_receipt", memFwd, t3codeCallResult{ctxErr: context.Canceled}, "thr-1", t3codeCodeWaitCancelled, true, false, false},
		{"wrapper_127", memFwd, t3codeCallResult{exitCode: 127, stderr: "moved"}, "", t3codeCodeUnavailable, false, false, true},
		{"exec_not_found", memFwd, t3codeCallResult{exitCode: -1, runErr: &exec.Error{Name: "t3", Err: exec.ErrNotFound}}, "", t3codeCodeUnavailable, false, false, false},
		{"exit0_run_id_null", memFwd, t3codeCallResult{stdout: `{"threadId":"thr-null","projectId":"prj-1","runId":null}`, exitCode: 0}, "", t3codeCodeResultUnknown, true, false, false},
		{"exit0_bad_json", memFwd, t3codeCallResult{stdout: "not-json", exitCode: 0}, "", t3codeCodeResultUnknown, true, false, false},
		{"exit0_empty_reply", memFwd, t3codeCallResult{stdout: `{"threadId":"thr-1","status":"completed","reply":"  "}`, exitCode: 0}, "", t3codeCodeReplyUnavailable, true, false, false},
		{"exit0_missing_tid", memFwd, t3codeCallResult{stdout: `{"threadId":"","status":"completed","reply":"hi"}`, exitCode: 0}, "", t3codeCodeResultUnknown, true, false, false},
		{"exit0_wrong_tid", memFwd, t3codeCallResult{stdout: `{"threadId":"thr-other","status":"completed","reply":"hi"}`, exitCode: 0}, "thr-1", t3codeCodeResultUnknown, true, false, false},
		{"exit2_memory_ok", memFwd, t3codeCallResult{stdout: `{"threadId":"thr-w","status":"waiting"}`, exitCode: 2}, "", t3codeCodeNeedsInput, true, true, false},
		{"exit2_stateless_ok", statelessFwd, t3codeCallResult{stdout: `{"threadId":"thr-w","status":"waiting"}`, exitCode: 2}, "", t3codeCodeNeedsInput, true, false, false},
		{"exit2_bad_json", memFwd, t3codeCallResult{stdout: "bad", exitCode: 2}, "", t3codeCodeResultUnknown, true, false, false},
		{"exit2_wrong_status", memFwd, t3codeCallResult{stdout: `{"threadId":"thr-w","status":"running"}`, exitCode: 2}, "", t3codeCodeResultUnknown, true, false, false},
		{"exit2_missing_tid", memFwd, t3codeCallResult{stdout: `{"threadId":"","status":"waiting"}`, exitCode: 2}, "", t3codeCodeResultUnknown, true, false, false},
		{"exit2_wrong_tid", memFwd, t3codeCallResult{stdout: `{"threadId":"thr-other","status":"waiting"}`, exitCode: 2}, "thr-1", t3codeCodeResultUnknown, true, false, false},
		{"exit1_ended_stderr", memFwd, t3codeCallResult{stderr: "Thread thr-1 stopped with status interrupted: SECRET", exitCode: 1}, "", t3codeCodeTurnFailed, true, false, false},
		{"exit1_moved_stderr_not_127", memFwd, t3codeCallResult{stderr: "T3 Code has moved or been removed.", exitCode: 1}, "", t3codeCodeResultUnknown, true, false, false},
		{"exit1_agent_noise_stderr", memFwd, t3codeCallResult{stderr: "agent tool failed: is waiting on upstream or unknown command foo", exitCode: 1}, "", t3codeCodeResultUnknown, true, false, false},
		{"exit1_unreachable_submitted", memFwd, t3codeCallResult{stderr: "Could not reach the T3 Code server at http://127.0.0.1:3773.", exitCode: 1}, "", t3codeCodeResultUnknown, true, false, false},
		{"exit1_incompatible_submitted", memFwd, t3codeCallResult{stderr: "This T3 Code server has no t3_thread_wait tool.", exitCode: 1}, "", t3codeCodeIncompatible, true, false, false},
		{"exit1_pre_no_project", memFwd, t3codeCallResult{stderr: "No T3 Code project matches '/missing'.", exitCode: 1}, "", t3codeCodeProjectNotFound, false, false, false},
		{"exit1_pre_no_default_model", memFwd, t3codeCallResult{stderr: "Pass modelSelection: the project has no default model. orchestrator_capabilities lists providers and models.", exitCode: 1}, "", t3codeCodeModelRequired, false, false, false},
		{"exit1_pre_multi_waiting", memFwd, t3codeCallResult{stderr: "Thread thr-1 is waiting on 2 questions. Answer them in T3 Code.", exitCode: 1}, "", t3codeCodeNeedsInput, false, false, false},
		{"exit1_pre_unknown_cmd", memFwd, t3codeCallResult{stderr: "\nERROR\n  Unknown command \"thread\".", exitCode: 1}, "", t3codeCodeIncompatible, false, false, false},
		{"exit1_nonempty_stdout_blocks_pre", memFwd, t3codeCallResult{stdout: "partial", stderr: "Unknown command \"thread\".", exitCode: 1}, "", t3codeCodeIncompatible, true, false, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, _, pid, err := tc.fwd.parseTurnResult(tc.res, tc.expectedTID)
			var te *t3codeTurnError
			if !errors.As(err, &te) {
				t.Fatalf("expected *t3codeTurnError, got %v", err)
			}
			if te.Code != tc.wantCode || te.Submitted != tc.wantSubmitted || te.MemorySaved != tc.wantMemSaved || te.BrokenBin != tc.wantBroken {
				t.Fatalf("got code=%s sub=%v mem=%v broken=%v, want %s %v %v %v",
					te.Code, te.Submitted, te.MemorySaved, te.BrokenBin,
					tc.wantCode, tc.wantSubmitted, tc.wantMemSaved, tc.wantBroken)
			}
			if pid != "" {
				t.Fatalf("error receipt must not return projectId for caching, got %q", pid)
			}
			if strings.Contains(te.Error(), "SECRET") || strings.Contains(te.Error(), "127.0.0.1") {
				t.Fatalf("error message leaked raw stderr: %s", te.Error())
			}
		})
	}
	// Verify stateless vs memory-saved needs_input wording and real T3 missing-thread template.
	memMsg := (&t3codeTurnError{Code: t3codeCodeNeedsInput, Submitted: true, MemorySaved: true}).Error()
	noMemMsg := (&t3codeTurnError{Code: t3codeCodeNeedsInput, Submitted: true, MemorySaved: false}).Error()
	if !strings.Contains(memMsg, "直接回复继续") || strings.Contains(noMemMsg, "直接回复继续") {
		t.Fatalf("needs_input wording mismatch: mem=%q noMem=%q", memMsg, noMemMsg)
	}
	modelMsg := (&t3codeTurnError{Code: t3codeCodeModelRequired}).Error()
	if !strings.Contains(modelMsg, "--agent-model") {
		t.Fatalf("model_required wording missing hint: %q", modelMsg)
	}
	if !isT3CodeThreadNotFoundStderr("Thread 00000000-0000-0000-0000-000000000000 is no longer available. Thread ids belong to one environment.", "00000000-0000-0000-0000-000000000000") {
		t.Fatal("expected real T3 thread missing stderr to match")
	}
	if !isT3CodeThreadNotFoundStderr("Thread mcp:thr-1 was not found.", "mcp:thr-1") {
		t.Fatal("expected real T3 thread was-not-found stderr to match")
	}
	if isT3CodeThreadNotFoundStderr("Thread service is no longer available.", "mcp:thr-1") {
		t.Fatal("generic thread service unavailable stderr must not match target thread missing")
	}
	if isT3CodeThreadNotFoundStderr("Selected commit is no longer available.", "mcp:thr-1") {
		t.Fatal("unrelated commit availability stderr must not match thread missing")
	}
}

func TestCrossPlatformCoverageT3CodeSubprocessExit2AndTimeout(t *testing.T) {
	clearChannelEnv(t)
	ft := newFakeT3(t, "")
	fwd, err := newT3CodeForwarder(ft.bin, 0, connectAgentOptions{WorkDir: ft.workDir, Memory: true}, "bot-exit")
	if err != nil {
		t.Fatal(err)
	}
	f := fwd.(*t3codeForwarder)

	// Failed turn receipt with projectId must NOT poison cached projectId.
	ft.setMode("start_ended_failed_with_pid")
	if _, err := f.forward(context.Background(), "conv-poison", "boom"); err == nil {
		t.Fatal("expected failure")
	}
	if f.cachedProjectID() != "" {
		t.Fatalf("failed receipt poisoned projectID cache: %q", f.cachedProjectID())
	}

	// Exit code 2 (memory enabled): persists threadId so reply continues, and does not poison projectId.
	ft.setMode("start_needs_input")
	_, err = f.forward(context.Background(), "conv-ask", "question")
	var t3Err *t3codeTurnError
	if !errors.As(err, &t3Err) || t3Err.Code != t3codeCodeNeedsInput || !t3Err.Submitted || !t3Err.MemorySaved || f.sessionID("conv-ask") != "thr-wait-1" || f.cachedProjectID() != "" {
		t.Fatalf("exit 2 memory unexpected: err=%v tid=%q pid=%q", err, f.sessionID("conv-ask"), f.cachedProjectID())
	}
	ft.setMode("")
	reply, err := f.forward(context.Background(), "conv-ask", "my answer")
	if err != nil || !strings.Contains(reply, "sent thr-wait-1: my answer") {
		t.Fatalf("continuation after exit 2 failed: reply=%q err=%v", reply, err)
	}

	// Exit code 2 (stateless): MemorySaved=false, guidance never promises direct reply continuation.
	statelessFwd, err := newT3CodeForwarder(ft.bin, 0, connectAgentOptions{WorkDir: ft.workDir, Memory: false}, "bot-stateless")
	if err != nil {
		t.Fatal(err)
	}
	_ = os.Remove(filepath.Join(ft.dir, "started-once"))
	ft.setMode("start_needs_input")
	_, err = statelessFwd.forward(context.Background(), "conv-s", "question")
	if !errors.As(err, &t3Err) || t3Err.Code != t3codeCodeNeedsInput || t3Err.MemorySaved || strings.Contains(t3Err.Error(), "直接回复继续") {
		t.Fatalf("stateless exit 2 unexpected: %+v (%v)", t3Err, err)
	}

	// Timeout during start --wait marks Submitted: true (wait_cancelled).
	ft.setMode("start_sleep")
	timeoutCtx, cancel := context.WithTimeout(context.Background(), 60*time.Millisecond)
	defer cancel()
	_, err = f.forward(timeoutCtx, "conv-timeout", "slow")
	if !errors.As(err, &t3Err) || t3Err.Code != t3codeCodeWaitCancelled || !t3Err.Submitted {
		t.Fatalf("timeout got %v, want wait_cancelled Submitted=true", err)
	}
}

func TestCrossPlatformCoverageT3CodeNativeThreadSerialLock(t *testing.T) {
	clearChannelEnv(t)
	ft := newFakeT3(t, "send_serial_check")
	fwd, err := newT3CodeForwarder(ft.bin, 0, connectAgentOptions{WorkDir: ft.workDir, Memory: true}, "runner-serial")
	if err != nil {
		t.Fatal(err)
	}
	f := fwd.(*t3codeForwarder)
	if err := f.preflight(context.Background()); err != nil {
		t.Fatal(err)
	}

	var wg sync.WaitGroup
	errs := make([]error, 2)
	replies := make([]string, 2)
	for i, key := range []string{"runner-key-A", "runner-key-B"} {
		wg.Add(1)
		go func(idx int, convKey string) {
			defer wg.Done()
			ctx := context.WithValue(context.Background(), runnerTurnKey{}, runnerTurn{strictID: "thr-existing"})
			replies[idx], errs[idx] = f.forward(ctx, convKey, "msg-"+convKey)
		}(i, key)
	}
	wg.Wait()
	for i, e := range errs {
		if e != nil || !strings.Contains(replies[i], "sent thr-existing:") {
			t.Fatalf("concurrent resume %d failed: reply=%q err=%v", i, replies[i], e)
		}
	}
	if overlap, _ := os.ReadFile(filepath.Join(ft.dir, "overlap")); len(overlap) > 0 {
		t.Fatalf("native threadId calls overlapped concurrently:\n%s", string(overlap))
	}
	traceRaw, _ := os.ReadFile(filepath.Join(ft.dir, "trace"))
	lines := strings.Split(strings.TrimSpace(string(traceRaw)), "\n")
	if len(lines) != 4 || !strings.HasPrefix(lines[0], "enter:") || !strings.HasPrefix(lines[1], "exit:") || !strings.HasPrefix(lines[2], "enter:") || !strings.HasPrefix(lines[3], "exit:") {
		t.Fatalf("expected strict enter/exit serialization, got trace:\n%s", string(traceRaw))
	}
}

func TestCrossPlatformCoverageT3CodeRobotEmployeeAndRunnerIntegration(t *testing.T) {
	clearChannelEnv(t)
	ft := newFakeT3(t, "")
	t.Setenv("PATH", ft.dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("DWS_AGENT_CMD", "")

	// 1. Robot real connect preflight (fail-fast + success) & submitted-error session protection.
	streamStarted := false
	capturedProjectID := ""
	testseam.Swap(t, &devAppRunStreamConnector, func(_ context.Context, _, _, _ string, fwd forwarder, _ *aiCardClient, _ *connectExtras) error {
		capturedProjectID = fwd.(*t3codeForwarder).cachedProjectID()
		streamStarted = true
		return nil
	})
	ft.setMode("list_no_project")
	_, err := runT3CodeCLI("dev", "connect", "--channel", "t3code", "--agent-workdir", ft.workDir, "--robot-client-id", "cid", "--robot-client-secret", "sec")
	var t3Err *t3codeTurnError
	if !errors.As(err, &t3Err) || t3Err.Code != t3codeCodeProjectNotFound || streamStarted {
		t.Fatalf("expected preflight fail-fast without starting stream: err=%v started=%v", err, streamStarted)
	}
	ft.setMode("")
	if _, err := runT3CodeCLI("dev", "connect", "--channel", "t3code", "--agent-workdir", ft.workDir, "--robot-client-id", "cid", "--robot-client-secret", "sec"); err != nil || !streamStarted || capturedProjectID != "prj-1" {
		t.Fatalf("real connect failed: err=%v started=%v pid=%q", err, streamStarted, capturedProjectID)
	}

	fwd, err := newT3CodeForwarder(ft.bin, 0, connectAgentOptions{WorkDir: ft.workDir, Memory: true}, "bot-protect")
	if err != nil {
		t.Fatal(err)
	}
	f := fwd.(*t3codeForwarder)
	f.setSessionID("conv-bot", "thr-keep")
	botMsg := connectTurnFailureReply(f, "t3code", "conv-bot", &t3codeTurnError{Code: t3codeCodeWaitCancelled, Submitted: true, ThreadID: "thr-keep"})
	if f.sessionID("conv-bot") != "thr-keep" || strings.Contains(botMsg, "请重试") || strings.Contains(botMsg, "重置") {
		t.Fatalf("robot bridge must preserve session and not invite retry: id=%q msg=%s", f.sessionID("conv-bot"), botMsg)
	}
	deadlineMsg := connectTurnFailureReply(f, "t3code", "conv-bot", context.DeadlineExceeded)
	if f.sessionID("conv-bot") != "" || !strings.Contains(deadlineMsg, "已自动重置会话") {
		t.Fatalf("plain deadline should reset: id=%q msg=%s", f.sessionID("conv-bot"), deadlineMsg)
	}

	// 2. Digital employee failure classification reuses t3codeTurnError.Error().
	for _, tc := range []struct {
		err      *t3codeTurnError
		wantExec string
	}{
		{&t3codeTurnError{Code: t3codeCodeUnavailable}, "failure"},
		{&t3codeTurnError{Code: t3codeCodeProjectNotFound}, "failure"},
		{&t3codeTurnError{Code: t3codeCodeIncompatible}, "failure"},
		{&t3codeTurnError{Code: t3codeCodeIncompatible, Submitted: true}, "unknown"},
		{&t3codeTurnError{Code: t3codeCodeNeedsInput}, "failure"},
		{&t3codeTurnError{Code: t3codeCodeNeedsInput, Submitted: true, MemorySaved: true}, "unknown"},
		{&t3codeTurnError{Code: t3codeCodeTurnFailed, Submitted: true}, "failure"},
		{&t3codeTurnError{Code: t3codeCodeReplyUnavailable, Submitted: true}, "unknown"},
		{&t3codeTurnError{Code: t3codeCodeWaitCancelled, Submitted: true}, "unknown"},
		{&t3codeTurnError{Code: t3codeCodeResultUnknown, Submitted: true}, "unknown"},
	} {
		fail := employeeSharedTurnFailure(tc.err)
		if fail == nil || fail.Execution != tc.wantExec || fail.Code != tc.err.Code || fail.Reply != tc.err.Error() {
			t.Fatalf("employeeSharedTurnFailure(%+v) = %+v, want exec=%s", tc.err, fail, tc.wantExec)
		}
	}

	// 3. Local Runner end-to-end: turn lifecycle, non-strict missing recovery (P1-1),
	//    explicit ResumeSessionID strictness, submitted switch preservation, timeout & cancel.
	binding := runnerBinding{
		BindingID: "bind-t3-1",
		Profile:   "corp1:user1",
		Channel:   "t3code",
		Options:   connectAgentOptions{WorkDir: ft.workDir, Memory: true, PrivateDiagnostics: true},
	}
	runnerFwd, err := runnerNewForwarder(context.Background(), binding)
	if err != nil {
		t.Fatalf("runnerNewForwarder(t3code) failed: %v", err)
	}
	var cancelTaskID string
	fakeClient := &fakeRunnerBridge{
		eventFn: func(req runnerEventRequest) (runnerEventData, error) {
			if cancelTaskID != "" && req.TaskID == cancelTaskID {
				return runnerEventData{CancelRequested: true}, nil
			}
			return runnerEventData{}, nil
		},
	}
	worker := &runnerWorker{binding: binding, client: fakeClient, fwd: runnerFwd, deliveryCtx: context.Background()}

	// Issue thr-1 on sess-1 and thr-2 on sess-2.
	worker.executeTask(context.Background(), runnerClaimedTask{TaskID: "t1", AssignmentID: "a1", SessionKey: "sess-1", Instruction: "first"})
	worker.executeTask(context.Background(), runnerClaimedTask{TaskID: "t2", AssignmentID: "a2", SessionKey: "sess-2", Instruction: "second"})
	// Strict resume of thr-1 succeeds.
	worker.executeTask(context.Background(), runnerClaimedTask{TaskID: "t3", AssignmentID: "a3", SessionKey: "sess-1", Instruction: "resume", ResumeSessionID: "thr-1", ResumeStrict: true})
	// Non-strict continuation with NO explicit ResumeSessionID when old thread thr-1 was deleted -> clears stale mapping and starts thr-3!
	ft.setMode("show_not_found")
	worker.executeTask(context.Background(), runnerClaimedTask{TaskID: "t4", AssignmentID: "a4", SessionKey: "sess-1", Instruction: "recover"})
	// Explicit ResumeSessionID (even ResumeStrict=false) for missing thread still fails RESUME_FAILED without starting a new thread.
	worker.executeTask(context.Background(), runnerClaimedTask{TaskID: "t5", AssignmentID: "a5", SessionKey: "sess-1", Instruction: "explicit missing", ResumeSessionID: "thr-2", ResumeStrict: false})
	// Switch sess-1 (now thr-3) -> thr-2 and hit exit 2 (Submitted: true) -> keeps thr-2!
	ft.setMode("send_needs_input")
	worker.executeTask(context.Background(), runnerClaimedTask{TaskID: "t6", AssignmentID: "a6", SessionKey: "sess-1", Instruction: "switch wait", ResumeSessionID: "thr-2", ResumeStrict: true})
	if got := runnerSessions(runnerFwd, "sess-1").currentID(); got != "thr-2" {
		t.Fatalf("after submitted exit-2 switch, sess-1 = %q, want thr-2", got)
	}
	// Switch sess-1 (thr-2) -> thr-3 and hit timeout (Submitted: true) -> keeps thr-3!
	ft.setMode("send_sleep")
	worker.executeTask(context.Background(), runnerClaimedTask{TaskID: "t7", AssignmentID: "a7", SessionKey: "sess-1", Instruction: "switch timeout", ResumeSessionID: "thr-3", ResumeStrict: true, DeadlineMs: time.Now().Add(80 * time.Millisecond).UnixMilli()})
	if got := runnerSessions(runnerFwd, "sess-1").currentID(); got != "thr-3" {
		t.Fatalf("after submitted timeout switch, sess-1 = %q, want thr-3", got)
	}
	// Unsubmitted rejection (Submitted: false) switching thr-3 -> thr-2 restores thr-3.
	ft.setMode("send_multi_waiting")
	worker.executeTask(context.Background(), runnerClaimedTask{TaskID: "t8", AssignmentID: "a8", SessionKey: "sess-1", Instruction: "switch rejected", ResumeSessionID: "thr-2", ResumeStrict: true})
	if got := runnerSessions(runnerFwd, "sess-1").currentID(); got != "thr-3" {
		t.Fatalf("after unsubmitted rejection, sess-1 = %q, want restored thr-3", got)
	}
	// Server-initiated cancel during wait -> cancelled T3CODE_WAIT_CANCELLED.
	ft.setMode("start_sleep")
	cancelTaskID = "t9"
	testseam.Swap(t, &runnerEventPollInterval, 30*time.Millisecond)
	worker.executeTask(context.Background(), runnerClaimedTask{TaskID: "t9", AssignmentID: "a9", SessionKey: "sess-cancel", Instruction: "cancel me"})
	cancelTaskID = ""

	fakeClient.mu.Lock()
	completions := append([]runnerCompleteRequest(nil), fakeClient.completions...)
	fakeClient.mu.Unlock()
	if len(completions) != 9 {
		t.Fatalf("expected 9 completions, got %d", len(completions))
	}
	if completions[0].Status != "completed" || completions[0].Meta.ExternalSessionID != "thr-1" {
		t.Fatalf("t1 unexpected: %+v", completions[0])
	}
	if completions[2].Status != "completed" || !strings.Contains(completions[2].OutputText, "sent thr-1") {
		t.Fatalf("t3 unexpected: %+v", completions[2])
	}
	if completions[3].Status != "completed" || completions[3].Meta.ExternalSessionID != "thr-3" {
		t.Fatalf("t4 non-strict recovery unexpected: %+v", completions[3])
	}
	if completions[4].Status != "failed" || completions[4].ErrorCode != "RESUME_FAILED" || !strings.Contains(completions[4].ErrorMsg, "T3 Code") {
		t.Fatalf("t5 explicit missing resume unexpected: %+v", completions[4])
	}
	if completions[5].Status != "failed" || completions[5].ErrorCode != "T3CODE_NEEDS_INPUT" {
		t.Fatalf("t6 unexpected: %+v", completions[5])
	}
	if completions[6].Status != "failed" || completions[6].ErrorCode != "T3CODE_RESULT_UNKNOWN" {
		t.Fatalf("t7 unexpected: %+v", completions[6])
	}
	if completions[7].Status != "failed" || completions[7].ErrorCode != "T3CODE_NEEDS_INPUT" {
		t.Fatalf("t8 unexpected: %+v", completions[7])
	}
	if completions[8].Status != "cancelled" || completions[8].ErrorCode != "T3CODE_WAIT_CANCELLED" {
		t.Fatalf("t9 unexpected: %+v", completions[8])
	}
}
