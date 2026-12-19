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
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/testseam"
)

// fakeOrcaScript mimics the JSON envelopes of the Orca CLI commands the orca
// channel uses (agent installed/launch/send/wait/read, status). ORCA_FAKE_MODE
// selects failure scenarios; every invocation is appended to $ORCA_FAKE_DIR/log.
const fakeOrcaScript = `#!/bin/sh
d="$ORCA_FAKE_DIR"; mode=" $ORCA_FAKE_MODE "
printf '%s\n' "$*" >> "$d/log"
id=""; retry=""; prev=""
for a in "$@"; do
  case "$prev" in --id) id="$a";; --retry-request) retry="$a";; esac
  prev="$a"
done
if [ "$1" = "status" ]; then
  case "$mode" in *" status_down "*) echo '{"ok":false,"error":{"code":"runtime_unavailable","message":"Orca is not running"}}'; exit 1;; esac
  echo '{"ok":true,"result":{"running":true}}'; exit 0
fi
case "$1 $2" in
"agent installed") echo '{"ok":true,"result":{"agents":[{"id":"codex","default":false},{"id":"claude","default":true}]}}';;
"agent launch")
  case "$mode" in *" launch_terminal "*) echo '{"ok":true,"result":{"outcome":{"kind":"terminal","handle":"t1"},"worktreeId":"w","receipt":{}}}'; exit 0;; esac
  n=$(cat "$d/n" 2>/dev/null || echo 0); n=$((n+1)); echo $n > "$d/n"
  echo "{\"ok\":true,\"result\":{\"outcome\":{\"kind\":\"structured\",\"sessionId\":\"sess-$n\",\"handle\":\"h\"},\"worktreeId\":\"w\",\"receipt\":{}}}";;
"agent send")
  sid="${id#orca_session_id:}"
  case "$mode" in
  *" runner "*) printf '{"kind":"message","role":"user","text":"%s"},{"kind":"message","role":"assistant","text":"progress"},{"kind":"tool","name":"Read"},{"kind":"message","role":"assistant","text":"mine"},{"kind":"message","role":"user","text":"other"},{"kind":"message","role":"assistant","text":"private"},' "$6" >> "$d/turns-$sid";;
  *" unknown_no_id "*) echo '{"ok":false,"error":{"code":"runtime_timeout"}}'; exit 1;;
  esac
  case "$sid" in stale*) echo '{"ok":false,"error":{"code":"agent_unknown","message":"no such chat"}}'; exit 1;; esac
  if [ -z "$retry" ]; then
    case "$mode" in *" send_unknown"*) echo '{"ok":false,"error":{"code":"runtime_timeout","message":"lost","data":{"orchestrationRequestId":"rr-1"}}}'; exit 1;; esac
  else
    case "$mode" in *" send_unknown_always "*) echo '{"ok":false,"error":{"code":"runtime_timeout","message":"lost","data":{"orchestrationRequestId":"rr-1"}}}'; exit 1;; esac
  fi
  case "$mode" in
  *" runner "*) ;;
  *" no_matching_prompt "*) printf '{"kind":"message","role":"user","text":"another"},{"kind":"message","role":"assistant","text":"private"},' >> "$d/turns-$sid";;
  *) printf '{"kind":"message","role":"user","text":"%s"},{"kind":"tool","name":"Read"},{"kind":"message","role":"assistant","text":"reply from %s"},' "$6" "$sid" >> "$d/turns-$sid";;
  esac
  echo "{\"ok\":true,\"result\":{\"status\":\"accepted\",\"receipt\":{\"v\":1,\"kind\":\"chat\",\"orcaSessionId\":\"$sid\",\"requestId\":\"req-$sid\",\"delivery\":\"admitted_submitted\"}}}";;
"agent wait")
  case "$mode" in
  *" fenced "*) printf '{"ok":true,"result":{"requestId":"%s","status":"fenced"}}' "$3"; exit 0;;
  *" reconnect "*)
    case $(grep -c '^agent wait ' "$d/log") in
      1) echo '{"ok":false,"error":{"code":"runtime_unavailable"}}'; exit 1;;
      2|3) printf '{"ok":true,"result":{"requestId":"%s","status":"timed_out","blockedOn":"permission"}}' "$3"; exit 2;;
      4) printf '{"ok":true,"result":{"requestId":"%s","status":"timed_out","stage":"turn_running"}}' "$3"; exit 2;;
    esac;;
  *" wrong_session "*) printf '{"ok":true,"result":{"requestId":"%s","orcaSessionId":"other","status":"done","turn":"own","outcome":"success"}}' "$3"; exit 0;;
  *" shared "*) printf '{"ok":true,"result":{"requestId":"%s","status":"done","turn":"shared","outcome":"success"}}' "$3"; exit 0;;
  *" wait_timeout "*) sleep 0.2; echo "{\"ok\":true,\"result\":{\"requestId\":\"$3\",\"status\":\"timed_out\",\"stage\":\"turn_running\",\"blockedOn\":\"permission\"}}"; exit 2;;
  *" wait_failure "*) echo "{\"ok\":true,\"result\":{\"requestId\":\"$3\",\"status\":\"done\",\"turn\":\"own\",\"outcome\":\"failure\"}}"; exit 0;;
  esac
  echo "{\"ok\":true,\"result\":{\"requestId\":\"$3\",\"status\":\"done\",\"turn\":\"own\",\"outcome\":\"success\"}}";;
"agent read")
  case "$mode" in
  *" read_reconnect "*) if [ ! -f "$d/read-down" ]; then
    touch "$d/read-down"
    echo '{"ok":false,"error":{"code":"agent_unknown"}}'; exit 1
  fi;;
  *" blank_tail "*) if [ ! -f "$d/first-read" ]; then
    touch "$d/first-read"
    echo '{"ok":true,"result":{"orcaSessionId":"sess-1","entries":[{"kind":"message","role":"user","text":"有多少 bots？"},{"kind":"message","role":"assistant","text":"正在查询"},{"kind":"tool","name":"Read"},{"kind":"message","role":"assistant","text":" "}]}}'; exit 0
  fi;;
  *" delayed_history "*) if [ ! -f "$d/first-read" ]; then
    touch "$d/first-read"
    echo '{"ok":true,"result":{"orcaSessionId":"sess-1","entries":[]}}'; exit 0
  fi;;
  *" missing_history "*) echo '{"ok":false,"error":{"code":"agent_unknown"}}'; exit 1;;
  *" failed_history "*) echo '{"ok":false,"error":{"code":"runtime_timeout"}}'; exit 1;;
  esac
  sid="${3#orca_session_id:}"
  if [ -f "$d/turns-$sid" ]; then
    printf '{"ok":true,"result":{"orcaSessionId":"%s","entries":[%s]}}' "$sid" "$(sed 's/,$//' "$d/turns-$sid")"
    exit 0
  fi
  printf '{"ok":true,"result":{"orcaSessionId":"%s","entries":[]}}' "$sid";;
*) echo '{"ok":false,"error":{"code":"unknown_command","message":"unsupported"}}'; exit 1;;
esac
`

type fakeOrca struct {
	t   *testing.T
	dir string
	bin string
}

func newFakeOrca(t *testing.T, mode string) *fakeOrca {
	t.Helper()
	dir := filepath.Clean(t.TempDir())
	bin := testExecutablePath(dir, orcaCLINames(runtime.GOOS)[0])
	// Windows LookPath needs an .exe name. Invoke the fixture through sh
	// explicitly so the same script receives every argument on each OS.
	shell, err := exec.LookPath("sh")
	if err != nil {
		t.Fatal(err)
	}
	testseam.Swap(t, &orcaExecCommand, func(ctx context.Context, name string, args ...string) *exec.Cmd {
		if !strings.EqualFold(name, bin) {
			return exec.CommandContext(ctx, name, args...)
		}
		return exec.CommandContext(ctx, shell, append([]string{filepath.ToSlash(name)}, args...)...)
	})
	if err := os.WriteFile(bin, []byte(fakeOrcaScript), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ORCA_FAKE_DIR", filepath.ToSlash(dir))
	t.Setenv("ORCA_FAKE_MODE", mode)
	t.Setenv("DWS_CONFIG_DIR", t.TempDir())
	return &fakeOrca{t: t, dir: dir, bin: bin}
}

func (o *fakeOrca) log() string {
	raw, _ := os.ReadFile(filepath.Join(o.dir, "log"))
	return string(raw)
}

func (o *fakeOrca) count(prefix string) int {
	n := 0
	for _, line := range strings.Split(o.log(), "\n") {
		if strings.HasPrefix(line, prefix) {
			n++
		}
	}
	return n
}

func (o *fakeOrca) forwarder(opts connectAgentOptions, timeout time.Duration) *orcaForwarder {
	o.t.Helper()
	if opts.WorkDir == "" {
		opts.WorkDir = o.dir
	}
	fwd, err := newOrcaForwarder(o.bin, nil, timeout, opts, "employee-test-orca")
	if err != nil {
		o.t.Fatal(err)
	}
	return fwd.(*orcaForwarder)
}

func requireOrcaError(t *testing.T, err error, code string, submitted bool) *orcaTurnError {
	t.Helper()
	var oe *orcaTurnError
	if !errors.As(err, &oe) {
		t.Fatalf("err = %v, want orcaTurnError %s", err, code)
	}
	if oe.Code != code || oe.Submitted != submitted {
		t.Fatalf("err = %+v, want code %s submitted %v", oe, code, submitted)
	}
	return oe
}

func TestCrossPlatformCoverageOrcaForwarderSendWaitReadAndSessions(t *testing.T) {
	o := newFakeOrca(t, "")
	f := o.forwarder(connectAgentOptions{Memory: true}, 0)
	reply, err := f.forward(context.Background(), "conv-1", "hello")
	if err != nil || reply != "reply from sess-1" {
		t.Fatalf("reply=%q err=%v", reply, err)
	}
	log := o.log()
	for _, want := range []string{
		"agent installed --worktree path:" + o.dir + " --json",
		"agent launch --agent claude --worktree path:" + o.dir + " --surface chat --json",
		"agent send --id orca_session_id:sess-1 --text hello --json",
		"agent wait req-sess-1 --timeout 600 --json",
		"agent read orca_session_id:sess-1 --limit 100 --json",
	} {
		if !strings.Contains(log, want) {
			t.Fatalf("log missing %q:\n%s", want, log)
		}
	}
	// Same conversation reuses the chat; another conversation gets its own.
	if _, err := f.forward(context.Background(), "conv-1", "again"); err != nil {
		t.Fatal(err)
	}
	if got := o.count("agent launch"); got != 1 {
		t.Fatalf("launches = %d, want 1", got)
	}
	if reply, _ := f.forward(context.Background(), "conv-2", "hi"); reply != "reply from sess-2" {
		t.Fatalf("conv-2 reply = %q", reply)
	}
	// The mapping is persisted: a new forwarder for the same scope resumes it.
	f2 := o.forwarder(connectAgentOptions{Memory: true}, 0)
	if reply, _ := f2.forward(context.Background(), "conv-1", "after restart"); reply != "reply from sess-1" {
		t.Fatalf("restart reply = %q", reply)
	}
	if got := o.count("agent launch"); got != 2 {
		t.Fatalf("launches after restart = %d, want 2", got)
	}
	// /new and /clear forget the chat; the next message launches a new one.
	if ack, err := forwardEmployeeTurn(context.Background(), f2, "conv-1", "/new"); err != nil || ack == "" {
		t.Fatalf("/new ack=%q err=%v", ack, err)
	}
	if reply, _ := f2.forward(context.Background(), "conv-1", "fresh"); reply != "reply from sess-3" {
		t.Fatalf("after /new reply = %q", reply)
	}
}

func TestCrossPlatformCoverageOrcaForwarderStatelessLaunchesPerMessage(t *testing.T) {
	o := newFakeOrca(t, "")
	f := o.forwarder(connectAgentOptions{Memory: false, OrcaAgent: "codex", Model: "m1"}, 0)
	for i := 0; i < 2; i++ {
		if _, err := f.forward(context.Background(), "conv-1", "q"); err != nil {
			t.Fatal(err)
		}
	}
	if got := o.count("agent launch --agent codex --worktree path:" + o.dir + " --surface chat --model m1"); got != 2 {
		t.Fatalf("launches = %d, log:\n%s", got, o.log())
	}
	if o.count("agent installed") != 0 {
		t.Fatal("explicit agent must not query installed agents")
	}
}

func TestCrossPlatformCoverageOrcaChatConcurrentClear(t *testing.T) {
	o := newFakeOrca(t, "")
	f := o.forwarder(connectAgentOptions{Memory: true}, 0)
	f.sessions.set("cleared", "old")

	// Start /clear while another conversation is publishing its snapshot.
	// Both renames must hold the same lock through the final disk write.
	done := make(chan error, 1)
	testseam.Swap(t, &connectSessionRename, func(from, to string) error {
		if f.launchMu.TryLock() {
			f.launchMu.Unlock()
			t.Error("session snapshot published outside the write lock")
		}
		if f.sessions.id("cleared") != "" {
			clearing := make(chan struct{})
			go func() {
				close(clearing)
				_, err := forwardEmployeeTurn(t.Context(), f, "cleared", "/clear")
				done <- err
			}()
			<-clearing
		}
		return os.Rename(from, to)
	})
	if _, _, err := f.sessionFor(t.Context(), "new"); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("concurrent clear did not complete")
	}
	restored := newOpencodeSessions(f.sessions.path)
	if restored.id("cleared") != "" || restored.id("new") != "sess-1" {
		t.Fatal("restart lost the new mapping or resurrected a cleared chat")
	}
}

func TestCrossPlatformCoverageOrcaForwarderRecreatesMissingSession(t *testing.T) {
	o := newFakeOrca(t, "")
	f := o.forwarder(connectAgentOptions{Memory: true}, 0)
	f.sessions.set("conv-1", "stale-1")
	reply, err := f.forward(context.Background(), "conv-1", "hello")
	if err != nil || reply != "reply from sess-1" {
		t.Fatalf("reply=%q err=%v", reply, err)
	}
	if got := f.sessions.id("conv-1"); got != "sess-1" {
		t.Fatalf("session = %q", got)
	}
}

func TestCrossPlatformCoverageOrcaForwarderSendUnknownReplaysOnlyWithRetryRequest(t *testing.T) {
	o := newFakeOrca(t, "send_unknown")
	f := o.forwarder(connectAgentOptions{Memory: true}, 0)
	reply, err := f.forward(context.Background(), "conv-1", "hello")
	if err != nil || reply != "reply from sess-1" {
		t.Fatalf("reply=%q err=%v", reply, err)
	}
	if !strings.Contains(o.log(), "--retry-request rr-1") {
		t.Fatalf("no replay in log:\n%s", o.log())
	}

	o = newFakeOrca(t, "send_unknown_always")
	f = o.forwarder(connectAgentOptions{Memory: true}, 0)
	_, err = f.forward(context.Background(), "conv-1", "hello")
	requireOrcaError(t, err, orcaCodeResultUnknown, true)
	if got := o.count("agent send"); got != 2 {
		t.Fatalf("sends = %d, want original + one replay", got)
	}
	if o.count("agent wait") != 0 {
		t.Fatal("must not wait on an unconfirmed send")
	}
	if failure := employeeSharedTurnFailure(err); failure == nil || failure.Execution != "unknown" {
		t.Fatalf("failure = %+v, want unknown", failure)
	}
}

func TestCrossPlatformCoverageOrcaForwarderWaitTimeoutIsUnknown(t *testing.T) {
	o := newFakeOrca(t, "wait_timeout")
	f := o.forwarder(connectAgentOptions{Memory: true}, 3*time.Second)
	_, err := f.forward(context.Background(), "conv-1", "hello")
	oe := requireOrcaError(t, err, orcaCodeResultUnknown, true)
	if !strings.Contains(oe.Detail, "permission") {
		t.Fatalf("detail = %q", oe.Detail)
	}
	if o.count("agent send") != 1 {
		t.Fatal("timeout must not resend")
	}
}

func TestCrossPlatformCoverageOrcaForwarderTurnFailureAndTerminalLaunch(t *testing.T) {
	o := newFakeOrca(t, "wait_failure")
	_, err := o.forwarder(connectAgentOptions{}, 0).forward(context.Background(), "c", "q")
	requireOrcaError(t, err, orcaCodeTurnFailed, true)

	o = newFakeOrca(t, "launch_terminal")
	_, err = o.forwarder(connectAgentOptions{}, 0).forward(context.Background(), "c", "q")
	requireOrcaError(t, err, orcaCodeChatUnavailable, false)
	if o.count("agent send") != 0 {
		t.Fatal("terminal launch must not send")
	}
	if failure := employeeSharedTurnFailure(err); failure == nil || failure.Execution != "failure" {
		t.Fatalf("failure = %+v", failure)
	}
}

func TestCrossPlatformCoverageOrcaForwarderPreflight(t *testing.T) {
	o := newFakeOrca(t, "")
	f := o.forwarder(connectAgentOptions{}, 0)
	if err := prepareEmployeeForwarder(context.Background(), f); err != nil {
		t.Fatal(err)
	}
	if o.count("agent launch") != 0 {
		t.Fatal("preflight must not launch")
	}
	o = newFakeOrca(t, "status_down")
	err := prepareEmployeeForwarder(context.Background(), o.forwarder(connectAgentOptions{PrivateDiagnostics: true}, 0))
	oe := requireOrcaError(t, err, orcaCodeUnavailable, false)
	if strings.Contains(oe.Detail, "Orca is not running") {
		t.Fatalf("private diagnostics leaked raw Orca text: %q", oe.Detail)
	}
}

func TestCrossPlatformCoverageOrcaForwarderValidation(t *testing.T) {
	if _, err := newOrcaForwarder("orca", nil, 0, connectAgentOptions{}, ""); err == nil {
		t.Fatal("missing workdir accepted")
	}
	if _, err := newOrcaForwarder("orca", nil, 0, connectAgentOptions{WorkDir: t.TempDir(), OrcaAgent: "--evil"}, ""); err == nil {
		t.Fatal("flag-like agent accepted")
	}
}

func TestCrossPlatformCoverageOrcaChannelRegistration(t *testing.T) {
	if _, ok := agentSpecs["orca"]; !ok {
		t.Fatal("orca missing from agentSpecs")
	}
	found := false
	for _, ch := range digitalEmployeeChannels() {
		found = found || ch == "orca"
	}
	if !found {
		t.Fatal("orca missing from digital employee channels")
	}
	if a, err := digitalEmployeeAdapterFor("orca"); err != nil {
		t.Fatal(err)
	} else if _, ok := a.(digitalEmployeeLocalAdapter); !ok {
		t.Fatalf("adapter = %T", a)
	}
	clearChannelEnv(t)
	o := newFakeOrca(t, "")
	t.Setenv("PATH", o.dir)
	fwd, err := newLocalAgentForwarder("orca", "employee-test-orca", connectAgentOptions{WorkDir: o.dir, Memory: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := fwd.(*orcaForwarder); !ok {
		t.Fatalf("forwarder = %T", fwd)
	}
	if status := connectCliStatus("orca"); status["installed"] != true {
		t.Fatalf("status = %v", status)
	}
	if plan := buildConnectPlan("orca", "", ""); plan["method"] != "stream-bridge-orca-cli" {
		t.Fatalf("plan = %v", plan)
	}
	cmd := newDeapConnectCommand()
	_ = cmd.Flags().Set("channel", "orca")
	if err := validateDigitalEmployeeAdapter(cmd); err == nil {
		t.Fatal("orca without --agent-workdir accepted")
	}
	_ = cmd.Flags().Set("agent-cmd", "echo")
	_ = cmd.Flags().Set("agent-workdir", t.TempDir())
	if err := validateDigitalEmployeeAdapter(cmd); err == nil {
		t.Fatal("orca accepted --agent-cmd")
	}
}

func TestCrossPlatformCoverageOrcaSuccessfulExitWithInheritedPipe(t *testing.T) {
	testseam.Swap(t, &orcaExecCommand, func(ctx context.Context, _ string, _ ...string) *exec.Cmd {
		return exec.CommandContext(ctx, "sh", "-c", `printf '%s' "$ORCA_TEST_RESPONSE"; sleep 3 &`)
	})
	t.Setenv("ORCA_TEST_RESPONSE", `{"ok":true,"result":{}}`)
	res := (&orcaForwarder{bin: "orca"}).call(t.Context(), []string{"status"})
	if res.runErr != nil || res.exitCode != 0 || !res.parsed || !res.env.OK {
		t.Fatalf("successful exit with inherited stdout: %+v", res)
	}
}

func TestCrossPlatformCoverageOrcaSubprocessEnvStripsCallerIdentity(t *testing.T) {
	base := []string{
		"PATH=/usr/bin",
		"ORCA_USER_DATA_PATH=/tmp/orca-data",
		"ORCA_AGENT_SESSION_ID=parent-session",
		"orca_structured_session=1",
		"ORCA_AGENT_SESSION_SPAWN_TOKEN=secret-token",
		"ORCA_TERMINAL_HANDLE=term_parent",
		"ORCA_RUN_ID=run-1",
		"ORCA_DISPATCH_ID=dispatch-1",
		"ORCA_DISPATCH_CAPABILITY=cap-1",
		"MALFORMED_ENTRY_WITHOUT_EQ",
	}
	got := orcaSubprocessEnv(base, []string{"CUSTOM_EXTRA=1"})
	seen := make(map[string]string, len(got))
	for _, entry := range got {
		if k, v, ok := strings.Cut(entry, "="); ok {
			seen[strings.ToUpper(k)] = v
		} else {
			seen[entry] = ""
		}
	}
	for key := range orcaCallerIdentityEnvKeys {
		if _, found := seen[key]; found {
			t.Fatalf("caller identity env %s leaked into subprocess env: %v", key, got)
		}
	}
	if seen["ORCA_USER_DATA_PATH"] != "/tmp/orca-data" || seen["PATH"] != "/usr/bin" || seen["CUSTOM_EXTRA"] != "1" {
		t.Fatalf("non-caller env missing: %v", got)
	}
	if _, ok := seen["MALFORMED_ENTRY_WITHOUT_EQ"]; !ok {
		t.Fatalf("unexpectedly dropped non-KV entry: %v", got)
	}

	// Verify callWithInput strips parent Orca session vars before invoking `orca`.
	t.Setenv("ORCA_AGENT_SESSION_ID", "parent-chat-1")
	t.Setenv("ORCA_STRUCTURED_SESSION", "1")
	t.Setenv("ORCA_AGENT_SESSION_SPAWN_TOKEN", "spawn-tok-1")
	t.Setenv("ORCA_TERMINAL_HANDLE", "term_parent_1")
	t.Setenv("ORCA_USER_DATA_PATH", "/tmp/orca-keep")
	var captured *exec.Cmd
	testseam.Swap(t, &orcaExecCommand, func(ctx context.Context, name string, args ...string) *exec.Cmd {
		captured = exec.CommandContext(ctx, "sh", "-c", `printf '{"ok":true,"result":{}}'`)
		return captured
	})
	f := &orcaForwarder{
		bin:     "orca",
		env:     []string{"EXTRA_TEST_VAR=ok"},
		workDir: t.TempDir(),
	}
	res := f.call(context.Background(), []string{"status"})
	if !res.parsed || !res.env.OK || captured == nil {
		t.Fatalf("call failed: res=%+v captured=%v", res, captured)
	}
	if captured.WaitDelay <= 0 {
		t.Fatalf("callWithInput must set cmd.WaitDelay, got %v", captured.WaitDelay)
	}
	for _, entry := range captured.Env {
		if k, _, ok := strings.Cut(entry, "="); ok {
			if _, strip := orcaCallerIdentityEnvKeys[strings.ToUpper(k)]; strip {
				t.Fatalf("callWithInput leaked %s into child process env", k)
			}
		}
	}
	hasKeep, hasExtra := false, false
	for _, entry := range captured.Env {
		if strings.EqualFold(entry, "ORCA_USER_DATA_PATH=/tmp/orca-keep") {
			hasKeep = true
		}
		if entry == "EXTRA_TEST_VAR=ok" {
			hasExtra = true
		}
	}
	if !hasKeep || !hasExtra {
		t.Fatalf("callWithInput dropped expected env vars: keep=%v extra=%v", hasKeep, hasExtra)
	}
}
