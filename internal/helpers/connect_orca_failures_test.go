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
		{orcaOK("agent send", `{"status":"accepted","receipt":{"requestId":"r"}}`), orcaCodeResultUnknown, true},
		{orcaOK("agent send", `{"status":"refused","code":"denied"}`), orcaCodeSendRefused, false},
		{orcaOK("agent send", `{"status":"refused","code":"runtime_timeout"}`), orcaCodeResultUnknown, true},
		{orcaFailure("agent send", "denied"), orcaCodeSendRefused, false},
	} {
		t.Run(tc.code, func(t *testing.T) {
			f := scriptedOrca(t, tc.step)
			_, _, err := f.send(t.Context(), "s", "text")
			requireOrcaError(t, err, tc.code, tc.submitted)
		})
	}
}

func TestCrossPlatformCoverageOrcaUnknownWithoutReplayID(t *testing.T) {
	for _, code := range []string{"runtime_timeout", "runtime_unavailable", "operation_unknown"} {
		for _, data := range []string{"", `,"data":{"orchestrationRequestId":123}`, `,"data":{"orchestrationRequestId":"  "}`, `,"data":{"orchestrationRequestId":"--invalid"}`} {
			t.Run(code, func(t *testing.T) {
				f := scriptedOrca(t, orcaStep{"agent send", `{"ok":false,"error":{"code":"` + code + `"` + data + `}}`})
				_, _, err := f.send(t.Context(), "s", "q")
				requireOrcaError(t, err, orcaCodeResultUnknown, true)
				if failure := employeeSharedTurnFailure(err); failure == nil || failure.Execution != "unknown" {
					t.Fatalf("unsafe retry hint: %+v", failure)
				}
			})
		}
	}
}

func TestCrossPlatformCoverageOrcaReplayDoesNotRecreateChat(t *testing.T) {
	f := scriptedOrca(t,
		orcaOK("agent read", `{"orcaSessionId":"s","entries":[]}`),
		orcaStep{"agent send", `{"ok":false,"error":{"code":"operation_unknown","data":{"orchestrationRequestId":"retry-1"}}}`},
		orcaOK("agent send --id orca_session_id:s --text q --retry-request retry-1", `{"status":"refused","code":"agent_unknown"}`))
	f.sessions.set("dm", "s")
	_, err := f.forward(t.Context(), "dm", "q")
	requireOrcaError(t, err, orcaCodeResultUnknown, true)
	if f.sessions.id("dm") != "s" {
		t.Fatal("replaced chat on unconfirmed send")
	}
}

func TestCrossPlatformCoverageOrcaCancelledBeforeSend(t *testing.T) {
	expired, cancel := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
	defer cancel()
	for _, ctx := range []context.Context{canceledCtx(), expired} {
		t.Run(ctx.Err().Error(), func(t *testing.T) {
			f := scriptedOrca(t)
			f.sessions.set("dm", "cached")
			if _, err := f.forward(ctx, "dm", "q"); !errors.Is(err, ctx.Err()) {
				t.Fatalf("cached chat: %v", err)
			}
			if _, _, err := f.send(ctx, "s", "q"); !errors.Is(err, ctx.Err()) {
				t.Fatalf("send: %v", err)
			}
		})
	}
	for _, cached := range []bool{false, true} {
		// Cancel immediately after launch persists the new binding. Neither a
		// first launch nor recovery of a missing chat may start agent send.
		t.Run(map[bool]string{false: "first", true: "rebuilt"}[cached], func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			steps := []orcaStep{orcaOK("agent launch", `{"outcome":{"kind":"structured","sessionId":"fresh"}}`)}
			if cached {
				steps = append([]orcaStep{orcaFailure("agent read orca_session_id:old", "agent_unknown")}, steps...)
			}
			f := scriptedOrca(t, steps...)
			f.sessions = newOpencodeSessions(filepath.Join(t.TempDir(), "sessions.json"))
			if cached {
				f.sessions.set("dm", "old")
			}
			testseam.Swap(t, &connectSessionRename, func(from, to string) error {
				err := os.Rename(from, to)
				if f.sessions.id("dm") == "fresh" {
					cancel()
				}
				return err
			})
			if _, err := f.forward(ctx, "dm", "q"); !errors.Is(err, context.Canceled) {
				t.Fatal(err)
			}
		})
	}
}

func TestCrossPlatformCoverageOrcaChatReplyOwnership(t *testing.T) {
	const previous = `{"kind":"message","role":"user","text":"q"},{"kind":"message","role":"assistant","text":"old"}`
	const own = `{"kind":"message","role":"user","text":"q"},{"kind":"message","role":"assistant","text":"mine"}`
	const desktop = `{"kind":"message","role":"user","text":"desktop"}`
	const private = `{"kind":"message","role":"assistant","text":"private"}`
	read := func(entries string) orcaStep {
		return orcaOK("agent read orca_session_id:s", `{"orcaSessionId":"s","entries":[`+entries+`]}`)
	}
	send := orcaOK("agent send --id orca_session_id:s", `{"status":"accepted","receipt":{"requestId":"r","orcaSessionId":"s"}}`)
	wait := orcaOK("agent wait r", `{"requestId":"r","orcaSessionId":"s","turn":"own","status":"done","outcome":"success"}`)
	for _, tc := range []struct {
		name, added, want string
	}{
		{"next question", own + "," + desktop, "mine"},
		{"next reply", own + "," + desktop + "," + private, "mine"},
		{"missing prompt", desktop + "," + private, ""},
		{"ambiguous prompt", own + "," + own, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := scriptedOrca(t, read(previous), send, wait, read(previous+","+tc.added))
			f.sessions.set("dm", "s")
			reply, err := f.forward(t.Context(), "dm", "q")
			if tc.want == "" {
				requireOrcaError(t, err, orcaCodeReplyUnreadable, true)
			} else if err != nil {
				t.Fatal(err)
			}
			if reply != tc.want {
				t.Fatalf("reply = %q, want %q", reply, tc.want)
			}
		})
	}
	t.Run("wrong snapshot", func(t *testing.T) {
		f := scriptedOrca(t, orcaOK("agent read", `{"orcaSessionId":"other","entries":[]}`))
		f.sessions.set("dm", "s")
		_, err := f.forward(t.Context(), "dm", "q")
		requireOrcaError(t, err, orcaCodeUnavailable, false)
	})
}

func TestCrossPlatformCoverageOrcaWorkingHistory(t *testing.T) {
	read := func(state, text string) orcaStep {
		return orcaOK("agent read orca_session_id:s", `{"orcaSessionId":"s","state":"`+state+`","entries":[{"kind":"message","role":"user","text":"q"},{"kind":"message","role":"assistant","text":"`+text+`"}]}`)
	}
	working := read("working", "partial")
	t.Run("settled", func(t *testing.T) {
		f := scriptedOrca(t, working, read("idle", "final"))
		reply, err := f.read(t.Context(), "s", "q", nil)
		if err != nil || reply != "final" {
			t.Fatalf("reply = %q, err = %v", reply, err)
		}
	})
	t.Run("still working", func(t *testing.T) {
		f := scriptedOrca(t, working, working, working)
		f.localRunner = true
		reply, err := f.read(t.Context(), "s", "q", nil)
		requireOrcaError(t, err, orcaCodeReplyUnreadable, true)
		if reply != "" {
			t.Fatalf("returned unfinished text: %q", reply)
		}
	})
}

func TestCrossPlatformCoverageOrcaChatRecovery(t *testing.T) {
	launch := orcaOK("agent launch", `{"outcome":{"kind":"structured","sessionId":"fresh"}}`)
	before := orcaOK("agent read orca_session_id:old", `{"orcaSessionId":"old","entries":[]}`)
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
		{"second refusal", true, false, []orcaStep{before, gone, launch, gone}, orcaCodeChatUnavailable},
		{"restart failed", true, false, []orcaStep{before, gone, orcaFailure("agent launch", "failed")}, orcaCodeLaunchFailed},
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
	done := orcaOK("agent wait r", `{"requestId":"r","turn":"own","status":"done","outcome":"success"}`)
	f := scriptedOrca(t, launch, moved, orcaOK("agent read orca_session_id:fresh", `{"orcaSessionId":"fresh","entries":[]}`),
		orcaOK("agent send", `{"status":"accepted","receipt":{"requestId":"r","orcaSessionId":"fresh"}}`), done, orcaFailure("agent read orca_session_id:fresh", "denied"))
	if !strings.Contains(f.label(), "agent=codex, chat-session-memory") {
		t.Fatal(f.label())
	}
	reply, err := f.forwardStream(t.Context(), "dm", "q", nil)
	requireOrcaError(t, err, orcaCodeResultUnknown, true)
	if reply != "" || f.sessions.id("dm") != "fresh" {
		t.Fatal(reply, err)
	}
	_, err = f.forwardWithAttachments(t.Context(), "dm", "follow up", nil)
	requireOrcaError(t, err, orcaCodeReplyUnreadable, true)
}

func TestCrossPlatformCoverageOrcaWaitOutcomes(t *testing.T) {
	for _, tc := range []struct {
		step orcaStep
		code string
	}{
		{orcaOK("agent wait", "[]"), orcaCodeResultUnknown},
		{orcaFailure("agent wait", "denied"), orcaCodeResultUnknown},
		{orcaOK("agent wait", `{"requestId":"r","status":"refused"}`), orcaCodeTurnRefused},
		{orcaOK("agent wait", `{"requestId":"r","status":"fenced"}`), orcaCodeTurnFenced},
		{orcaOK("agent wait", `{"requestId":"r","status":"future"}`), orcaCodeResultUnknown},
		{orcaOK("agent wait", `{"requestId":"other","status":"done","turn":"own","outcome":"success"}`), orcaCodeResultUnknown},
		{orcaOK("agent wait", `{"requestId":"r","orcaSessionId":"other","status":"done","turn":"own","outcome":"success"}`), orcaCodeResultUnknown},
		{orcaOK("agent wait", `{"requestId":"r","status":"done","turn":"shared","outcome":"success"}`), orcaCodeResultUnknown},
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
