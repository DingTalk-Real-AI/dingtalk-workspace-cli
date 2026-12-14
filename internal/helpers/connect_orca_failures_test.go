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
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/testseam"
)

// Each step consumes exactly one command. In particular, an unintended
// second send must fail the test even if it would return the same error.
type orcaStep struct {
	command string
	output  string
}

func orcaOK(command, result string) orcaStep {
	return orcaStep{command, `{"ok":true,"result":` + result + `}`}
}

func orcaFailure(command, code string) orcaStep {
	return orcaStep{command, `{"ok":false,"error":{"code":"` + code + `"}}`}
}

func scriptedOrca(t *testing.T, steps ...orcaStep) *orcaForwarder {
	t.Helper()
	t.Cleanup(func() {
		if len(steps) > 0 {
			t.Errorf("expected another %s", steps[0].command)
		}
	})
	f := &orcaForwarder{bin: "orca", agent: "codex", sessions: newOpencodeSessions("")}
	testseam.Swap(t, &orcaExecCommand, func(ctx context.Context, _ string, args ...string) *exec.Cmd {
		if len(steps) == 0 || !strings.HasPrefix(strings.Join(args, " ")+" ", steps[0].command+" ") {
			t.Fatalf("unexpected Orca command: %v", args)
		}
		step := steps[0]
		steps = steps[1:]
		status := "0"
		if strings.HasPrefix(step.output, `{"ok":false`) {
			status = "1"
		}
		// Git for Windows sh -c reparses quoted JSON arguments. Keep the
		// response out of argv, and leave stdin for the Bot prompt.
		f.env = []string{"ORCA_TEST_RESPONSE=" + step.output, "ORCA_TEST_EXIT=" + status}
		return exec.CommandContext(ctx, "sh", "-c", `printf '%s' "$ORCA_TEST_RESPONSE"; exit "$ORCA_TEST_EXIT"`)
	})
	return f
}

func TestCrossPlatformCoverageOrcaDiagnostics(t *testing.T) {
	if !slices.Equal(orcaCLINames("linux"), []string{"orca-ide", "orca"}) || !slices.Equal(orcaCLINames("windows"), []string{"orca"}) {
		t.Fatal("unexpected CLI search order")
	}
	if got := (&orcaTurnError{Code: orcaCodeUnavailable}).Error(); got != orcaCodeUnavailable {
		t.Fatal(got)
	}
	if orcaRetryRequestID(&orcaCLIError{Data: []byte("[]")}) != "" {
		t.Fatal("malformed retry identifier accepted")
	}
	f := &orcaForwarder{bin: filepath.Join(t.TempDir(), "missing")}
	_, _, err := f.send(t.Context(), "s", "hello")
	requireOrcaError(t, err, orcaCodeUnavailable, false)
	if path := orcaSessionStorePath(""); path != "" {
		t.Fatalf("unscoped session must stay in memory, got %q", path)
	}
	if got := f.sessionKey("dm"); got != "dm" || !strings.Contains(f.label(), "orca-default, stateless") {
		t.Fatal(got, f.label())
	}
	if got := f.unavailableOr(orcaCallResult{runErr: errors.New("offline")}, orcaCodeSendRefused); got != orcaCodeUnavailable {
		t.Fatal(got)
	}
	for _, tc := range []struct {
		result          orcaCallResult
		public, private string
	}{
		{orcaCallResult{}, "failure", "failure"},
		{orcaCallResult{stderr: " secret \n"}, "failure：secret", "failure"},
		{orcaCallResult{runErr: errors.New("secret")}, "failure：secret", "failure"},
		{orcaCallResult{env: orcaEnvelope{Error: &orcaCLIError{Code: "denied", Message: "secret"}}}, "failure：denied: secret", "failure（denied）"},
	} {
		f.privateDiagnostics = false
		if got := f.detail("failure", tc.result); got != tc.public {
			t.Errorf("detail = %q", got)
		}
		f.privateDiagnostics = true
		if got := f.detail("failure", tc.result); got != tc.private {
			t.Errorf("private detail = %q", got)
		}
	}
}

func TestCrossPlatformCoverageOrcaStartupFailures(t *testing.T) {
	for _, step := range []orcaStep{
		orcaFailure("agent installed", "incompatible_runtime"), orcaOK("agent installed", "[]"),
		orcaOK("agent installed", `{"agents":[]}`), orcaFailure("agent launch", "failed"), orcaOK("agent launch", "[]"),
	} {
		t.Run(step.command, func(t *testing.T) {
			f := scriptedOrca(t, step)
			if step.command == "agent installed" {
				f.agent = ""
			}
			_, err := f.launch(t.Context())
			want := orcaCodeLaunchFailed
			if strings.Contains(step.output, "incompatible_runtime") {
				want = orcaCodeUnavailable
			}
			requireOrcaError(t, err, want, false)
		})
	}
	f := scriptedOrca(t, orcaOK("status", "{}"))
	if err := f.preflight(t.Context()); err != nil {
		t.Fatal(err)
	}
}

func TestCrossPlatformCoverageOrcaSendReceipts(t *testing.T) {
	for _, tc := range []struct {
		step      orcaStep
		code      string
		submitted bool
	}{
		{orcaStep{"agent send", "not JSON"}, orcaCodeResultUnknown, true},
		{orcaOK("agent send", "[]"), orcaCodeResultUnknown, true},
		{orcaOK("agent send", `{"status":"accepted","receipt":{}}`), orcaCodeResultUnknown, true},
		{orcaOK("agent send", `{"status":"refused","code":"denied"}`), orcaCodeSendRefused, false},
		{orcaFailure("agent send", "denied"), orcaCodeSendRefused, false},
	} {
		t.Run(tc.code, func(t *testing.T) {
			f := scriptedOrca(t, tc.step)
			_, _, err := f.send(t.Context(), "s", "text")
			requireOrcaError(t, err, tc.code, tc.submitted)
		})
	}
}

func TestCrossPlatformCoverageOrcaChatRecovery(t *testing.T) {
	launch := orcaOK("agent launch", `{"outcome":{"kind":"structured","sessionId":"fresh"}}`)
	gone := orcaOK("agent send", `{"status":"refused","code":"agent_unknown"}`)
	moved := orcaOK("agent send", `{"status":"accepted","receipt":{"requestId":"r","orcaSessionId":"new"}}`)
	for _, tc := range []struct {
		name           string
		cached, runner bool
		steps          []orcaStep
		code           string
	}{
		{"fresh missing", false, false, []orcaStep{launch, gone}, orcaCodeChatUnavailable},
		{"runner missing", false, true, []orcaStep{launch, gone}, orcaCodeChatUnavailable},
		{"runner moved", false, true, []orcaStep{launch, moved}, orcaCodeResultUnknown},
		{"second refusal", true, false, []orcaStep{gone, launch, gone}, orcaCodeChatUnavailable},
		{"restart failed", true, false, []orcaStep{gone, orcaFailure("agent launch", "failed")}, orcaCodeLaunchFailed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := scriptedOrca(t, tc.steps...)
			f.localRunner = tc.runner
			if tc.cached {
				f.sessions.set("dm", "old")
			}
			_, err := f.forward(t.Context(), "dm", "q")
			requireOrcaError(t, err, tc.code, tc.code == orcaCodeResultUnknown)
			if !tc.runner && f.sessions.id("dm") != "" {
				t.Fatal("retained stale session")
			}
		})
	}
	done := orcaOK("agent wait r", `{"status":"done","outcome":"success"}`)
	f := scriptedOrca(t, launch, moved, done, orcaOK("agent read orca_session_id:new", `{"entries":[]}`),
		orcaOK("agent send", `{"status":"accepted","receipt":{"requestId":"r"}}`), done, orcaFailure("agent read orca_session_id:new", "denied"))
	if !strings.Contains(f.label(), "agent=codex, chat-session-memory") {
		t.Fatal(f.label())
	}
	if reply, err := f.forwardStream(t.Context(), "dm", "q", nil); err != nil || reply != orcaNoTextReply || f.sessions.id("dm") != "new" {
		t.Fatal(reply, err)
	}
	_, err := f.forwardWithAttachments(t.Context(), "dm", "follow up", nil)
	requireOrcaError(t, err, orcaCodeReplyUnreadable, true)
}

func TestCrossPlatformCoverageOrcaWaitOutcomes(t *testing.T) {
	for _, tc := range []struct {
		step orcaStep
		code string
	}{
		{orcaOK("agent wait", "[]"), orcaCodeResultUnknown},
		{orcaFailure("agent wait", "denied"), orcaCodeResultUnknown},
		{orcaOK("agent wait", `{"status":"refused"}`), orcaCodeTurnRefused},
		{orcaOK("agent wait", `{"status":"fenced"}`), orcaCodeTurnFenced},
		{orcaOK("agent wait", `{"status":"future"}`), orcaCodeResultUnknown},
	} {
		t.Run(tc.code, func(t *testing.T) {
			f := scriptedOrca(t, tc.step)
			f.sessions.set("dm", "s")
			requireOrcaError(t, f.wait(t.Context(), "dm", "r", "s"), tc.code, true)
			if (f.sessions.id("dm") == "") != (tc.code == orcaCodeTurnFenced) {
				t.Fatal("wrong session reset")
			}
		})
	}
	f := scriptedOrca(t,
		orcaOK("agent wait", `{"status":"timed_out","requestId":"r","stage":"queued"}`),
		orcaOK("agent wait", `{"status":"timed_out","requestId":"r","blockedOn":"input"}`),
		orcaOK("agent wait", `{"status":"timed_out","requestId":"r","blockedOn":"permission"}`),
		orcaStep{"agent wait", ""})
	f.localRunner = true
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var phases []string
	ctx = context.WithValue(ctx, runnerTurnKey{}, runnerTurn{progress: func(p agentProgress) {
		phases = append(phases, p.Status)
		if p.Status == "waiting_permission" {
			cancel()
		}
	}})
	requireOrcaError(t, f.wait(ctx, "dm", "r", "s"), orcaCodePermissionPending, true)
	if !slices.Equal(phases, []string{"queued", "waiting_input", "waiting_permission"}) {
		t.Fatal(phases)
	}
}

func TestCrossPlatformCoverageOrcaInterruptedReads(t *testing.T) {
	f := &orcaForwarder{bin: filepath.Join(t.TempDir(), "absent"), localRunner: true}
	synctest.Test(t, func(t *testing.T) {
		// The second retry backoff exceeds the remaining deadline.
		ctx, cancel := context.WithTimeout(t.Context(), 2500*time.Millisecond)
		defer cancel()
		requireOrcaError(t, f.wait(ctx, "dm", "r", "s"), orcaCodeResultUnknown, true)
		if !errors.Is(ctx.Err(), context.DeadlineExceeded) {
			t.Fatal("wait returned before retry deadline")
		}
	})
	_, err := f.runnerHistory(canceledCtx(), "s", true)
	requireOrcaError(t, err, orcaCodeReplyUnreadable, true)
	_, err = f.runnerReplyEntries(canceledCtx(), "s", "q", nil, orcaHistory{})
	requireOrcaError(t, err, orcaCodeReplyUnreadable, true)

	// An initially empty transcript can still fail on both refresh attempts.
	f = scriptedOrca(t, orcaOK("agent read", `{"orcaSessionId":"s","entries":[]}`),
		orcaFailure("agent read", "offline"), orcaFailure("agent read", "offline"))
	f.localRunner = true
	_, err = f.read(t.Context(), "s", "q", nil)
	requireOrcaError(t, err, orcaCodeReplyUnreadable, true)
}
