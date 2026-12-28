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
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/event/personal"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/event/transport"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/testseam"
)

type fakeRunnerBridge struct {
	mu            sync.Mutex
	registerResp  runnerRegisterData
	registerErr   error
	hbResp        runnerHeartbeatData
	hbErr         error
	listResp      runnerListData
	listErr       error
	claimQueue    []runnerClaimData
	claimErr      error
	startResp     runnerStartData
	startErr      error
	startFn       func(runnerStartRequest) (runnerStartData, error)
	starts        []runnerStartRequest
	eventResp     runnerEventData
	eventErr      error
	eventFn       func(runnerEventRequest) (runnerEventData, error)
	completeErr   error
	completeFn    func(runnerCompleteRequest) (runnerCompleteData, error)
	unregisterErr error
	notifyErr     error
	notifyFn      func(runnerNotifyRequest) (runnerNotifyData, error)
	events        []runnerEventRequest
	completions   []runnerCompleteRequest
	unregisters   []runnerUnregisterRequest
	notifies      []runnerNotifyRequest
	completeCh    chan runnerCompleteRequest
}

func (f *fakeRunnerBridge) Register(_ context.Context, _ runnerRegisterRequest) (runnerRegisterData, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.registerResp, f.registerErr
}
func (f *fakeRunnerBridge) Heartbeat(_ context.Context, _ runnerHeartbeatRequest) (runnerHeartbeatData, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.hbResp, f.hbErr
}
func (f *fakeRunnerBridge) List(_ context.Context, _ runnerListRequest) (runnerListData, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.listResp, f.listErr
}
func (f *fakeRunnerBridge) Claim(_ context.Context, _ runnerClaimRequest) (runnerClaimData, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.claimErr != nil {
		return runnerClaimData{}, f.claimErr
	}
	if len(f.claimQueue) == 0 {
		return runnerClaimData{}, nil
	}
	next := f.claimQueue[0]
	f.claimQueue = f.claimQueue[1:]
	return next, nil
}
func (f *fakeRunnerBridge) Start(_ context.Context, req runnerStartRequest) (runnerStartData, error) {
	f.mu.Lock()
	f.starts = append(f.starts, req)
	fn, resp, err := f.startFn, f.startResp, f.startErr
	f.mu.Unlock()
	if fn != nil {
		return fn(req)
	}
	return resp, err
}
func (f *fakeRunnerBridge) ReportEvent(_ context.Context, req runnerEventRequest) (runnerEventData, error) {
	f.mu.Lock()
	f.events = append(f.events, req)
	fn, resp, err := f.eventFn, f.eventResp, f.eventErr
	f.mu.Unlock()
	if fn != nil {
		return fn(req)
	}
	return resp, err
}
func (f *fakeRunnerBridge) Complete(_ context.Context, req runnerCompleteRequest) (runnerCompleteData, error) {
	f.mu.Lock()
	f.completions = append(f.completions, req)
	fn, err, ch := f.completeFn, f.completeErr, f.completeCh
	f.mu.Unlock()
	if fn != nil {
		return fn(req)
	}
	if ch != nil && err == nil {
		ch <- req
	}
	return runnerCompleteData{TaskID: req.TaskID, AssignmentID: req.AssignmentID, State: req.Status}, err
}
func (f *fakeRunnerBridge) Unregister(_ context.Context, req runnerUnregisterRequest) (runnerUnregisterData, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.unregisters = append(f.unregisters, req)
	if f.unregisterErr != nil {
		return runnerUnregisterData{}, f.unregisterErr
	}
	return runnerUnregisterData{BindingID: req.BindingID, State: "unregistered"}, nil
}
func (f *fakeRunnerBridge) NotifyOwner(_ context.Context, req runnerNotifyRequest) (runnerNotifyData, error) {
	f.mu.Lock()
	f.notifies = append(f.notifies, req)
	fn, err := f.notifyFn, f.notifyErr
	f.mu.Unlock()
	if fn != nil {
		return fn(req)
	}
	return runnerNotifyData{EventID: req.EventID, DeliveryState: "bridged", BridgeReady: req.ChatID != ""}, err
}

type fakeRunnerProgressForwarder struct {
	fn     func(ctx context.Context, convID, text string, emit func(agentProgress)) (string, error)
	closed bool
}

func (*fakeRunnerProgressForwarder) label() string { return "fake" }
func (f *fakeRunnerProgressForwarder) close() error {
	f.closed = true
	return nil
}
func (f *fakeRunnerProgressForwarder) forward(ctx context.Context, convID, text string) (string, error) {
	return f.fn(ctx, convID, text, func(agentProgress) {})
}
func (f *fakeRunnerProgressForwarder) forwardProgress(ctx context.Context, convID, text string, emit func(agentProgress), _ ...connectMediaAttachment) (string, error) {
	return f.fn(ctx, convID, text, emit)
}

type fakeRunnerStreamOnlyForwarder struct {
	streamable bool
	reply      string
}

func (*fakeRunnerStreamOnlyForwarder) label() string { return "stream-only" }
func (f *fakeRunnerStreamOnlyForwarder) canStream() bool {
	return f.streamable
}
func (f *fakeRunnerStreamOnlyForwarder) forward(_ context.Context, _, _ string) (string, error) {
	return f.reply, nil
}
func (f *fakeRunnerStreamOnlyForwarder) forwardStream(_ context.Context, _, _ string, onDelta func(string)) (string, error) {
	onDelta(f.reply)
	return f.reply, nil
}

func TestCrossPlatformCoverageRunnerLocalModels(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("DWS_CONFIG_DIR", home)
	t.Setenv("DWS_CONNECT_NO_INSTALL", "1")
	t.Setenv("DWS_AGENT_CMD", "")
	t.Setenv("DWS_AGENT_MODEL", "")
	t.Setenv("ANTHROPIC_BASE_URL", "")
	t.Setenv("ANTHROPIC_MODEL", "")
	t.Setenv("CLAUDE_CONFIG_DIR", home)
	t.Setenv("GEMINI_API_KEY", "fixture")
	t.Setenv("GEMINI_MODEL", "")
	t.Setenv("PATH", home)
	for _, name := range []string{"claude", "codex", "opencode", "qodercli", "pi", "codebuddy"} {
		if err := os.WriteFile(testExecutablePath(home, name), nil, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	makeForwarder := func(channel, model string) forwarder {
		t.Helper()
		f, err := runnerNewForwarder(t.Context(), runnerBinding{Channel: channel, Options: connectAgentOptions{Model: model}})
		if err != nil {
			t.Fatal(err)
		}
		return f
	}
	for _, ch := range []string{"claudecode", "codebuddy", "workbuddy"} {
		f := makeForwarder(ch, "").(*execForwarder)
		for _, args := range [][]string{f.argv, f.streamArgv} {
			if slices.Contains(args, "--model") {
				t.Fatalf("%s pins a default model", ch)
			}
		}
	}
	if makeForwarder("codex", "").(*codexAppServerForwarder).threadParams("")["model"] != nil ||
		makeForwarder("opencode", "").(*opencodeForwarder).model != "" ||
		makeForwarder("pi", "").(*piForwarder).opts.Model != "" ||
		makeForwarder("qoder", "").(*qoderStreamForwarder).model != "" ||
		makeForwarder("qoderwork", "").(*qoderStreamForwarder).model != "" {
		t.Fatal("runner overrode the native agent model")
	}
	writeSettings := func(dir, data string) {
		t.Helper()
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	t.Run("missing home", func(t *testing.T) {
		t.Setenv("HOME", "")
		t.Setenv("USERPROFILE", "")
		if model, err := runnerSettingsModel("gemini"); err != nil || model != "" {
			t.Fatal(model, err)
		}
	})
	t.Run("default settings directory", func(t *testing.T) {
		t.Setenv("CLAUDE_CONFIG_DIR", "")
		if model, err := runnerSettingsModel("claudecode"); err != nil || model != "" {
			t.Fatal(model, err)
		}
	})
	writeSettings(home, `{"model":42}`)
	if _, err := runnerNewForwarder(t.Context(), runnerBinding{Channel: "claudecode"}); err == nil || !strings.Contains(err.Error(), "模型配置无效") {
		t.Fatal("invalid model must fail initialization", err)
	}
	writeSettings(home, `{"model":"local-model"}`)
	claude := makeForwarder("claudecode", "").(*execForwarder)
	if envValue(claude.env, "ANTHROPIC_MODEL") != "local-model" || !slices.Contains(claude.argv, "--strict-mcp-config") || !slices.Contains(claude.streamArgv, "project") {
		t.Fatal("expected local Claude model with original settings restrictions")
	}
	t.Setenv("ANTHROPIC_MODEL", "native-env")
	if envValue(makeForwarder("claudecode", "").(*execForwarder).env, "ANTHROPIC_MODEL") != "" {
		t.Fatal("overrode inherited model")
	}
	t.Setenv("DWS_AGENT_MODEL", "env-choice")
	cmd := newRunnerConnectCommand()
	for _, want := range []string{"env-choice", "flag-choice"} {
		if want == "flag-choice" {
			if err := cmd.Flags().Set("agent-model", want); err != nil {
				t.Fatal(err)
			}
		}
		opts, err := parseRunnerAgentOptions(cmd, "claudecode")
		if err != nil {
			t.Fatal(err)
		}
		f := makeForwarder("claudecode", opts.Model).(*execForwarder)
		for _, args := range [][]string{f.argv, f.streamArgv} {
			if i := slices.Index(args, "--model"); i < 0 || i+1 >= len(args) || args[i+1] != want {
				t.Fatal("explicit model lost")
			}
		}
	}
	t.Setenv("DWS_AGENT_MODEL", "")
	gemini := filepath.Join(home, ".gemini")
	for _, data := range []string{`{}`, `{"model":{"name":"auto"}}`, `{"model":`} {
		writeSettings(gemini, data)
		if _, err := runnerNewForwarder(t.Context(), runnerBinding{Channel: "gemini"}); err == nil || !strings.Contains(err.Error(), "--agent-model") {
			t.Fatalf("expected Gemini model guidance, got %v", err)
		}
	}
	writeSettings(gemini, `{"model":{"name":"local-gemini"}}`)
	if makeForwarder("gemini", "").(*geminiAPIForwarder).model != "local-gemini" {
		t.Fatal("Gemini ignored local settings")
	}
	t.Setenv("GEMINI_MODEL", "env-gemini")
	if makeForwarder("gemini", "").(*geminiAPIForwarder).model != "env-gemini" ||
		makeForwarder("gemini", "explicit").(*geminiAPIForwarder).model != "explicit" {
		t.Fatal("Gemini model precedence")
	}
}

func TestCrossPlatformCoverageRunnerOrcaTurns(t *testing.T) {
	clearChannelEnv(t)
	o := newFakeOrca(t, "runner delayed_history")
	t.Setenv("PATH", o.dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	b := runnerBinding{Channel: "orca", BindingID: "node", Profile: "org:user",
		Options: connectAgentOptions{WorkDir: o.dir, OrcaAgent: "codex", Memory: true}}
	worker := func() *runnerWorker {
		f, err := runnerNewForwarder(t.Context(), b)
		if err != nil {
			t.Fatal(err)
		}
		return &runnerWorker{binding: b, fwd: f}
	}
	// The fixture includes a subsequent desktop turn that must not leak.
	task := runnerClaimedTask{Instruction: "hello"}
	reply, id, err := worker().forwardTurn(t.Context(), "first", "", task, nil)
	if err != nil || reply != "mine" || id != "sess-1" || !strings.Contains(o.log(), "--environment local") {
		t.Fatalf("first turn = %q %q %v", reply, id, err)
	}
	if o.count("agent read") != 2 || o.count("agent send") != 1 {
		t.Fatal("delayed transcript must retry only the read")
	}
	task.ResumeStrict = true
	reply, resumed, err := worker().forwardTurn(t.Context(), "next", id, task, nil)
	if err != nil || reply != "mine" || resumed != id || o.count("agent launch") != 1 {
		t.Fatalf("resume = %q %q %v", reply, resumed, err)
	}
	if strings.Count(o.log(), "--text hello --json --environment local") != 2 {
		t.Fatal("Orca must receive only the task text")
	}
	b.Options.OrcaAgent = "claude"
	if _, _, err := worker().forwardTurn(t.Context(), "next", id, task, nil); !errors.Is(err, errRunnerResumeStrictFailed) || o.count("agent send") != 2 {
		t.Fatalf("changed agent resumed a different chat: %v", err)
	}
	b.Options.OrcaAgent = "missing"
	if _, err := runnerNewForwarder(t.Context(), b); err == nil {
		t.Fatal("unknown agent accepted")
	}
}

func TestCrossPlatformCoverageRunnerOrcaDefaultAndFreshAfterRestart(t *testing.T) {
	clearChannelEnv(t)
	o := newFakeOrca(t, "runner")
	t.Setenv("PATH", o.dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	b := runnerBinding{Channel: "orca", BindingID: "node", Profile: "org:user", Options: connectAgentOptions{WorkDir: o.dir, Memory: true}}
	worker := func() *runnerWorker {
		f, err := runnerNewForwarder(t.Context(), b)
		if err != nil {
			t.Fatal(err)
		}
		return &runnerWorker{binding: b, fwd: f}
	}
	task := runnerClaimedTask{Instruction: "hello"}
	for _, tc := range []struct{ key, hint, want string }{
		{"dm", "", "sess-1"}, {"dm", "", "sess-1"},
		{"new-key", "", "sess-2"}, {"dm", "sess-2", "sess-2"},
		{"dm", "", "sess-2"}, {"dm", "sess-1", "sess-1"},
	} {
		reply, id, err := worker().forwardTurn(t.Context(), tc.key, tc.hint, task, nil)
		if err != nil || reply != "mine" || id != tc.want {
			t.Fatalf("%+v: %q %q %v", tc, reply, id, err)
		}
	}
	f := worker().fwd.(*orcaForwarder)
	f.legacyRunnerChats.set("legacy", "unverified")
	if _, _, err := worker().forwardTurn(t.Context(), "legacy", "", task, nil); !errors.Is(err, errRunnerResumeStrictFailed) {
		t.Fatal("legacy chat lost its agent boundary")
	}
	b.Options.OrcaAgent = "claude"
	if _, id, err := worker().forwardTurn(t.Context(), "dm", "", task, nil); err != nil || id != "sess-1" {
		t.Fatal("same resolved agent lost default chat")
	}
	b.Profile = "other:user"
	if _, _, err := worker().forwardTurn(t.Context(), "dm", "sess-1", task, nil); !errors.Is(err, errRunnerResumeStrictFailed) {
		t.Fatal("cross-profile implicit resume accepted")
	}
	if o.count("agent launch") != 2 || o.count("agent send") != 7 {
		t.Fatal(o.log())
	}
}

func TestCrossPlatformCoverageRunnerOrcaGoneAtSend(t *testing.T) {
	o := newFakeOrca(t, "")
	f := o.forwarder(connectAgentOptions{Memory: true}, 0)
	f.localRunner = true
	f.sessions.set("dm", "stale")
	if _, err := f.forward(t.Context(), "dm", "hello"); !errors.Is(err, errRunnerResumeStrictFailed) || o.count("agent launch") != 0 || o.count("agent send") != 1 || f.sessions.id("dm") != "stale" {
		t.Fatalf("silently replaced chat on refusal: %v", err)
	}
}

func TestCrossPlatformCoverageRunnerOrcaReconnectAndProgress(t *testing.T) {
	o := newFakeOrca(t, "runner reconnect read_reconnect")
	worker := func() *runnerWorker {
		f := o.forwarder(connectAgentOptions{Memory: true}, 0)
		f.localRunner = true
		return &runnerWorker{fwd: f}
	}
	w := worker()
	w.fwd.(*orcaForwarder).sessions.set("dm", "sess-1")
	var phases []string
	task := runnerClaimedTask{Instruction: "hello"}
	reply, id, err := w.forwardTurn(t.Context(), "dm", "", task, func(p agentProgress) {
		phases = append(phases, p.Status)
	})
	if err != nil || id != "sess-1" || reply != "mine" || !slices.Equal(phases, []string{"waiting_permission", "running"}) {
		t.Fatalf("recovery = %q %q %v %v", reply, id, phases, err)
	}
	if o.count("agent wait req-sess-1 --timeout 15") != 5 || o.count("agent send") != 1 || o.count("agent launch") != 0 {
		t.Fatal(o.log())
	}
	t.Setenv("ORCA_FAKE_MODE", "missing_history")
	for _, hint := range []string{"", id, "foreign"} {
		_, _, err = worker().forwardTurn(t.Context(), "dm", hint, task, nil)
		if !errors.Is(err, errRunnerResumeStrictFailed) || o.count("agent send") != 1 || o.count("agent launch") != 0 {
			t.Fatalf("unexpected fallback for %q: %v", hint, err)
		}
	}
	t.Setenv("ORCA_FAKE_MODE", "runner")
	if _, got, err := worker().forwardTurn(t.Context(), "dm", "", task, nil); err != nil || got != id || o.count("agent launch") != 0 {
		t.Fatalf("lost mapping: %q %v", got, err)
	}
	t.Setenv("ORCA_FAKE_MODE", "fenced")
	_, _, err = worker().forwardTurn(t.Context(), "dm", "", task, nil)
	requireOrcaError(t, err, orcaCodeTurnFenced, true)
	for _, hint := range []string{"", id} {
		_, _, err = worker().forwardTurn(t.Context(), "dm", hint, task, nil)
		if !errors.Is(err, errRunnerResumeStrictFailed) || o.count("agent send") != 3 || o.count("agent launch") != 0 {
			t.Fatalf("reused replaced chat: %v", err)
		}
	}
}

func TestCrossPlatformCoverageRunnerOrcaHistory(t *testing.T) {
	user := orcaEntry{Kind: "message", Role: "user", Text: "1+2"}
	old := orcaEntry{Kind: "message", Role: "assistant", Text: "old"}
	reply := orcaEntry{Kind: "message", Role: "assistant", Text: "3"}
	before := []orcaEntry{user, old}
	for _, tc := range []struct {
		name        string
		limited     bool
		after, want []orcaEntry
	}{
		{"identical prompt", false, []orcaEntry{user, old, user, reply}, []orcaEntry{reply}},
		{"window shifted", true, []orcaEntry{old, user, reply}, []orcaEntry{reply}},
		{"unchanged", false, before, nil},
		{"history replaced", false, []orcaEntry{user, reply}, nil},
		{"window lost", true, []orcaEntry{user, reply}, nil},
		{"ambiguous", false, []orcaEntry{user, old, user, reply, user, old}, nil},
	} {
		h := orcaHistory{Entries: tc.after, Limited: tc.limited}
		if got := h.newTurn(before, user.Text); !slices.Equal(got, tc.want) {
			t.Errorf("%s: %#v", tc.name, got)
		}
	}
}

func TestCrossPlatformCoverageRunnerOrcaPreSendRead(t *testing.T) {
	for _, mode := range []string{"failed_history", "missing_history"} {
		o := newFakeOrca(t, mode)
		f := o.forwarder(connectAgentOptions{Memory: true}, 0)
		f.localRunner = true
		f.sessions.set("chat", "sess-1")
		ctx := context.WithValue(t.Context(), runnerTurnKey{}, runnerTurn{strictID: "sess-1"})
		_, err := f.forward(ctx, "chat", "same")
		if mode == "missing_history" {
			if !errors.Is(err, errRunnerResumeStrictFailed) {
				t.Fatal(err)
			}
		} else {
			requireOrcaError(t, err, orcaCodeUnavailable, false)
		}
		if o.count("agent send") != 0 || o.count("agent launch") != 0 {
			t.Fatal("sent before confirming history")
		}
	}
}

func TestCrossPlatformCoverageRunnerOrcaRejectsUnconfirmedTurns(t *testing.T) {
	for _, mode := range []string{"shared", "wrong_session", "unknown_no_id", "no_matching_prompt"} {
		o := newFakeOrca(t, mode)
		f := o.forwarder(connectAgentOptions{Memory: true}, 0)
		f.localRunner = true
		code := orcaCodeResultUnknown
		if mode == "no_matching_prompt" {
			code = orcaCodeReplyUnreadable
		}
		_, err := f.forward(t.Context(), "chat", "hello")
		requireOrcaError(t, err, code, true)
		if _, _, err := f.send(canceledCtx(), "sess-1", "cancel"); !errors.Is(err, context.Canceled) || o.count("agent send") != 1 {
			t.Fatal("duplicated or cancelled send")
		}
	}
}

func TestCrossPlatformCoverageRunnerWorkerLifecycleAndProgress(t *testing.T) {
	t.Setenv("DWS_CONFIG_DIR", t.TempDir())
	t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())
	// Exercise default runnerNewForwarder: canceled ctx, invalid channel, custom, and codex.
	canceled, cancelNow := context.WithCancel(context.Background())
	cancelNow()
	if _, err := runnerNewForwarder(canceled, runnerBinding{Channel: "codex"}); err == nil {
		t.Fatal("expected canceled error")
	}
	if _, err := runnerNewForwarder(context.Background(), runnerBinding{Channel: "invalid-ch"}); err == nil {
		t.Fatal("expected invalid channel error")
	}
	if fwd, err := runnerNewForwarder(context.Background(), runnerBinding{Channel: "custom", Options: connectAgentOptions{Command: "echo"}}); err != nil || fwd == nil {
		t.Fatalf("custom forwarder = (%v, %v)", fwd, err)
	}
	binDir := t.TempDir()
	if err := os.WriteFile(testExecutablePath(binDir, "codex"), nil, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir)
	if fwd, err := runnerNewForwarder(context.Background(), runnerBinding{Channel: "codex", Options: connectAgentOptions{CodexInitialPermissionMode: "ask"}}); err != nil || fwd == nil {
		t.Fatalf("codex forwarder = (%v, %v)", fwd, err)
	}

	t.Setenv("DWS_AGENT_CMD", "")
	for _, name := range []string{"claude", "opencode"} {
		if err := os.WriteFile(testExecutablePath(binDir, name), nil, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	claude, err := runnerNewForwarder(t.Context(), runnerBinding{Channel: "claudecode"})
	if err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{claude.(*execForwarder).argv, claude.(*execForwarder).streamArgv} {
		i := slices.Index(args, "--append-system-prompt")
		if i < 0 || i+1 >= len(args) || args[i+1] != runnerCodexDeveloperInstructions {
			t.Fatalf("runner prompt missing from Claude arguments: %v", args)
		}
	}
	openCode, err := runnerNewForwarder(t.Context(), runnerBinding{Channel: "opencode"})
	if err != nil || !openCode.(*opencodeForwarder).server.restrictRunner {
		t.Fatalf("runner permission mode: %v", err)
	}

	// Main lifecycle: register -> ready -> reconnect -> wakeup -> progress/tool/delta -> complete -> shutdown.
	bridge := &fakeRunnerBridge{
		registerResp: runnerRegisterData{BindingID: "lr-1", State: "online", HeartbeatIntervalSeconds: 1},
		claimQueue: []runnerClaimData{{
			HasTask: true,
			Task: &runnerClaimedTask{
				TaskID:       "task-1",
				AssignmentID: "asg-1",
				SessionKey:   "sess-1",
				Instruction:  "list files",
				InputJSON:    `{"dir":"."}`,
				DeadlineMs:   time.Now().Add(time.Minute).UnixMilli(),
			},
		}},
		completeCh: make(chan runnerCompleteRequest, 2),
	}
	testseam.Swap(t, &runnerNewBridgeClient, func() runnerBridgeClient { return bridge })
	testseam.Swap(t, &runnerProgressMinInterval, time.Millisecond)
	testseam.Swap(t, &runnerEventPollInterval, time.Hour)

	now := time.Now()
	var nowMu sync.Mutex
	testseam.Swap(t, &runnerNow, func() time.Time {
		nowMu.Lock()
		defer nowMu.Unlock()
		return now
	})
	advanceNow := func(d time.Duration) {
		nowMu.Lock()
		now = now.Add(d)
		nowMu.Unlock()
	}

	fwd := &fakeRunnerProgressForwarder{fn: func(_ context.Context, convID, prompt string, emit func(agentProgress)) (string, error) {
		if convID != "sess-1" || prompt == "" {
			t.Errorf("unexpected convID=%q prompt=%q", convID, prompt)
		}
		emit(agentProgress{Kind: "tool", Text: "ls", Status: "running"})
		emit(agentProgress{Kind: "tool", Text: "ls", Status: "", Done: true})
		emit(agentProgress{Kind: "progress", Text: "step1"})
		emit(agentProgress{Kind: "progress", Text: "step1-throttled"})
		advanceNow(10 * time.Millisecond)
		emit(agentProgress{Kind: "answer", Text: "hello"})
		emit(agentProgress{Kind: "answer", Text: "hello-throttled"})
		advanceNow(10 * time.Millisecond)
		emit(agentProgress{Kind: "answer", Text: "hello"}) // empty delta
		emit(agentProgress{Kind: "answer", Text: "hello world", Done: true})
		return "hello world", nil
	}}
	testseam.Swap(t, &runnerNewForwarder, func(context.Context, runnerBinding) (forwarder, error) { return fwd, nil })

	eventCh := make(chan json.RawMessage, 4)
	testseam.Swap(t, &internalPersonalEventConsumer, func(ctx context.Context, eventKey string, cb InternalPersonalEventCallbacks) error {
		if eventKey != personal.EventXiaodingTaskAvailable {
			t.Errorf("unexpected eventKey %q", eventKey)
		}
		cb.OnReady()
		cb.OnTransport(transport.StatusSource{Observed: false, State: "disconnected"})
		cb.OnTransport(transport.StatusSource{Observed: true, State: "degraded", Source: "inferred", ReconnectCount: 37})
		for {
			select {
			case <-ctx.Done():
				return nil
			case raw := <-eventCh:
				cb.OnEvent(raw)
			}
		}
	})

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- runRunnerWorker(ctx, runnerBinding{
			BindingID: "lr-1", Name: "Mac", Channel: "codex", MaxConcurrency: 0, // tests <=0 clamp
			Options: connectAgentOptions{WorkDir: "/tmp/my-repo"},
		})
	}()

	// Invalid JSON, missing fields, expired event, then valid event.
	eventCh <- json.RawMessage(`{bad`)
	eventCh <- json.RawMessage(`{"taskId":"only"}`)
	expiredRaw, _ := json.Marshal(personal.XiaodingTaskAvailableOutput{
		TaskID: "old", AssignmentID: "old", ExpiresAt: time.Now().Add(-time.Hour).UTC().Format(time.RFC3339),
	})
	eventCh <- expiredRaw
	wakeRaw, _ := json.Marshal(personal.XiaodingTaskAvailableOutput{
		TaskID: "task-1", AssignmentID: "asg-1",
	})
	eventCh <- wakeRaw

	select {
	case comp := <-bridge.completeCh:
		if comp.Status != "completed" || comp.OutputText != "hello world" || comp.Meta.WorkspaceName != "my-repo" {
			t.Fatalf("unexpected completion: %+v", comp)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for completion")
	}

	cancel()
	if err := <-done; err != nil {
		t.Fatalf("worker error: %v", err)
	}
	if !fwd.closed {
		t.Fatal("expected forwarder close")
	}
}

func TestCrossPlatformCoverageRunnerPersonalTransportReady(t *testing.T) {
	for _, tc := range []struct {
		state, source  string
		observed, want bool
	}{
		{"connected", "", true, true},
		{"idle", "inferred", true, true},
		{"degraded", "inferred", true, true},
		{"degraded", "hook", true, false},
		{"degraded", "", true, false},
		{"degraded", "inferred", false, false},
		{"connected", "inferred", false, false},
		{"reconnecting", "inferred", true, false},
		{"disconnected", "inferred", true, false},
		{"stopped", "inferred", true, false},
	} {
		status := transport.StatusSource{Observed: tc.observed, State: tc.state, Source: tc.source}
		if got := runnerPersonalTransportReady(status); got != tc.want {
			t.Errorf("ready(%+v) = %v, want %v", status, got, tc.want)
		}
	}
}

func TestCrossPlatformCoverageRunnerBindingNotFound(t *testing.T) {
	t.Setenv("DWS_CONFIG_DIR", t.TempDir())
	for _, tool := range []string{runnerToolHeartbeat, runnerToolClaim, runnerToolComplete} {
		t.Run(tool, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				missing := &runnerRPCError{Tool: tool, Code: runnerErrRunnerNotFound}
				bridge := &fakeRunnerBridge{}
				fwd := &fakeRunnerProgressForwarder{}
				binding := runnerBinding{BindingID: "gone"}
				pending := runnerCompleteRequest{BindingID: binding.BindingID, TaskID: "t", AssignmentID: "a", Status: "completed"}
				path := (&runnerWorker{binding: binding}).completionPath(pending)
				switch tool {
				case runnerToolHeartbeat:
					bridge.hbErr = missing
					bridge.unregisterErr = errors.New("cleanup failed") // Preserve the original heartbeat failure.
				case runnerToolClaim:
					bridge.registerResp.HasPendingTasks = true
					bridge.claimErr = missing
				case runnerToolComplete:
					bridge.completeErr = missing
					if err := writeEmployeeJSON(path, pending); err != nil {
						t.Fatal(err)
					}
				}
				testseam.Swap(t, &runnerNewBridgeClient, func() runnerBridgeClient { return bridge })
				testseam.Swap(t, &runnerNewForwarder, func(context.Context, runnerBinding) (forwarder, error) { return fwd, nil })
				testseam.Swap(t, &internalPersonalEventConsumer, func(ctx context.Context, _ string, cb InternalPersonalEventCallbacks) error {
					cb.OnReady()
					cb.OnTransport(transport.StatusSource{Observed: true, State: "connected"})
					<-ctx.Done()
					return nil
				})
				ctx, cancel := context.WithTimeout(t.Context(), 2*runnerDefaultHeartbeatEvery)
				defer cancel()
				if err := runRunnerWorker(ctx, binding); !errors.Is(err, missing) {
					t.Fatalf("worker returned %v, want %v", err, missing)
				}
				if !fwd.closed || len(bridge.unregisters) != 1 || bridge.unregisters[0].BindingID != binding.BindingID {
					t.Fatalf("cleanup: closed=%v unregisters=%v", fwd.closed, bridge.unregisters)
				}
				if tool == runnerToolComplete {
					if _, err := os.Stat(path + ".rejected"); err != nil || len(bridge.completions) != 1 {
						t.Fatalf("rejected completion: stat=%v calls=%d", err, len(bridge.completions))
					}
				}
			})
		})
	}
}

func TestCrossPlatformCoverageRunnerBindingLimitNotice(t *testing.T) {
	dir := t.TempDir()
	testseam.Swap(t, &runnerConfigDir, func() string { return dir })
	testseam.Swap(t, &runnerNewForwarder, func(context.Context, runnerBinding) (forwarder, error) {
		return &fakeRunnerStreamOnlyForwarder{}, nil
	})
	// Missing personal event consumer must fail before cloud registration so the
	// node is never advertised as online/ready while unable to receive tasks.
	testseam.Swap(t, &internalPersonalEventConsumer, nil)
	noStreamBridge := &fakeRunnerBridge{registerResp: runnerRegisterData{BindingLimitReached: true}}
	testseam.Swap(t, &runnerNewBridgeClient, func() runnerBridgeClient { return noStreamBridge })
	noStreamStderr := captureDocFragmentStderr(t, func() {
		_ = runRunnerWorker(t.Context(), runnerBinding{BindingID: "last", Name: "test"})
	})
	if strings.Contains(noStreamStderr, "已连接") {
		t.Fatal("missing event stream cannot establish a ready connection")
	}
	if len(noStreamBridge.unregisters) != 0 {
		t.Fatalf("missing event stream should fail before registration, got %d unregisters", len(noStreamBridge.unregisters))
	}
	if !strings.Contains(noStreamStderr, "stage=stream") || !strings.Contains(noStreamStderr, "code=CONSUMER_UNAVAILABLE") {
		t.Fatalf("missing event stream diagnostic: %q", noStreamStderr)
	}

	for _, full := range []bool{false, true} {
		ctx, cancel := context.WithCancel(t.Context())
		testseam.Swap(t, &internalPersonalEventConsumer, func(c context.Context, _ string, cb InternalPersonalEventCallbacks) error {
			cb.OnReady()
			cb.OnTransport(transport.StatusSource{Observed: true, State: "connected"})
			<-c.Done()
			return nil
		})
		bridge := &fakeRunnerBridge{registerResp: runnerRegisterData{BindingLimitReached: full}}
		testseam.Swap(t, &runnerNewBridgeClient, func() runnerBridgeClient { return bridge })
		stderr := captureDocFragmentStderr(t, func() {
			go func() {
				time.Sleep(15 * time.Millisecond)
				cancel()
			}()
			_ = runRunnerWorker(ctx, runnerBinding{BindingID: "last", Name: "test"})
		})
		if !strings.Contains(stderr, "已连接") {
			t.Fatalf("ready stream and registration must emit ready hint, got %q", stderr)
		}
		if len(bridge.unregisters) != 1 {
			t.Fatal("worker did not finish registration")
		}
		for _, needle := range []string{"跨企业", "10 个", "离线", "--profile", "list --include-offline", "unbind --binding-id"} {
			if strings.Contains(stderr, needle) != full {
				t.Errorf("limit reached=%v, expected notice fragment %q only at limit, got %q", full, needle, stderr)
			}
		}
	}
}

func TestCrossPlatformCoverageRunnerWorkerErrorAndEdgeBranches(t *testing.T) {
	t.Setenv("DWS_CONFIG_DIR", t.TempDir())
	// Prompt builder branches.
	if got := buildRunnerPrompt(runnerClaimedTask{InputJSON: `{"a":1}`}); got != `{"a":1}` {
		t.Fatalf("input-only prompt = %q", got)
	}

	// Forward turn fallbacks: streamingForwarder and plain forwarder.
	var streamed string
	if reply, err := runRunnerForwardTurn(context.Background(), &fakeRunnerStreamOnlyForwarder{streamable: true, reply: "s"}, "c", "p", func(p agentProgress) { streamed = p.Text }); err != nil || reply != "s" || streamed != "s" {
		t.Fatalf("stream fallback = (%q, %q, %v)", reply, streamed, err)
	}
	if reply, err := runRunnerForwardTurn(context.Background(), &fakeRunnerStreamOnlyForwarder{streamable: false, reply: "plain"}, "c", "p", func(agentProgress) {}); err != nil || reply != "plain" {
		t.Fatalf("plain fallback = (%q, %v)", reply, err)
	}

	// Startup error paths: forwarder error, register error, nil consumer, ready timeout, consumer exit, ctx cancel before ready.
	bridge := &fakeRunnerBridge{}
	testseam.Swap(t, &runnerNewBridgeClient, func() runnerBridgeClient { return bridge })
	testseam.Swap(t, &runnerNewForwarder, func(context.Context, runnerBinding) (forwarder, error) { return nil, errors.New("fwd err") })
	if err := runRunnerWorker(context.Background(), runnerBinding{BindingID: "b"}); err == nil {
		t.Fatal("expected forwarder error")
	}
	testseam.Swap(t, &runnerNewForwarder, func(context.Context, runnerBinding) (forwarder, error) {
		return &fakeRunnerStreamOnlyForwarder{reply: "ok"}, nil
	})
	testseam.Swap(t, &internalPersonalEventConsumer, nil)
	if err := runRunnerWorker(context.Background(), runnerBinding{BindingID: "b"}); err == nil {
		t.Fatal("expected nil consumer error")
	}
	// Ready timeout must fail before cloud registration.
	testseam.Swap(t, &runnerReadyWaitTimeout, 15*time.Millisecond)
	testseam.Swap(t, &internalPersonalEventConsumer, func(ctx context.Context, _ string, _ InternalPersonalEventCallbacks) error {
		<-ctx.Done()
		return nil
	})
	if err := runRunnerWorker(context.Background(), runnerBinding{BindingID: "b"}); err == nil {
		t.Fatal("expected ready timeout")
	}
	// Context canceled before ready.
	testseam.Swap(t, &runnerReadyWaitTimeout, time.Second)
	preCtx, preCancel := context.WithCancel(context.Background())
	go func() { time.Sleep(10 * time.Millisecond); preCancel() }()
	if err := runRunnerWorker(preCtx, runnerBinding{BindingID: "b"}); err != nil {
		t.Fatalf("expected nil on cancel before ready, got %v", err)
	}
	// Consumer exits cleanly/with error before ready (must not register).
	testseam.Swap(t, &internalPersonalEventConsumer, func(context.Context, string, InternalPersonalEventCallbacks) error {
		return errors.New("stream died")
	})
	if err := runRunnerWorker(context.Background(), runnerBinding{BindingID: "b"}); err == nil {
		t.Fatal("expected consumer error before ready")
	}
	testseam.Swap(t, &internalPersonalEventConsumer, func(context.Context, string, InternalPersonalEventCallbacks) error {
		return nil
	})
	if err := runRunnerWorker(context.Background(), runnerBinding{BindingID: "b"}); err == nil {
		t.Fatal("expected unexpected consumer exit before ready")
	}
	if len(bridge.unregisters) != 0 {
		t.Fatalf("pre-ready stream failures must not register/unregister, got %d unregisters", len(bridge.unregisters))
	}
	// Register error after stream becomes ready.
	bridge.registerErr = errors.New("reg err")
	testseam.Swap(t, &internalPersonalEventConsumer, func(ctx context.Context, _ string, cb InternalPersonalEventCallbacks) error {
		cb.OnReady()
		cb.OnTransport(transport.StatusSource{Observed: true, State: "connected"})
		<-ctx.Done()
		return nil
	})
	if err := runRunnerWorker(context.Background(), runnerBinding{BindingID: "b"}); err == nil {
		t.Fatal("expected register error")
	}
	bridge.registerErr = nil
	testseam.Swap(t, &internalPersonalEventConsumer, func(_ context.Context, _ string, cb InternalPersonalEventCallbacks) error {
		cb.OnReady()
		cb.OnTransport(transport.StatusSource{Observed: true, State: "connected"})
		time.Sleep(15 * time.Millisecond)
		return nil
	})
	if err := runRunnerWorker(context.Background(), runnerBinding{BindingID: "b"}); err == nil {
		t.Fatal("expected consumer exit in main loop")
	}
	if err := runnerConsumerExitError(canceledCtx(), errors.New("ignored")); err != nil {
		t.Fatalf("expected nil for canceled ctx, got %v", err)
	}

	// Heartbeat, Claim, Start, ReportEvent, Complete error and retry branches.
	w := &runnerWorker{
		binding: runnerBinding{BindingID: "lr-err", Channel: "codex"},
		client:  bridge,
		fwd: &fakeRunnerProgressForwarder{fn: func(_ context.Context, _, _ string, emit func(agentProgress)) (string, error) {
			emit(agentProgress{Kind: "tool", Text: "t", Status: "running"})
			return "ok", nil
		}},
		sem:     make(chan struct{}, 1),
		wakeups: make(chan runnerWakeup, 4),
		fatal:   make(chan error, 4),
	}
	// Heartbeat transient error, terminal error, and HasPendingTasks.
	bridge.hbErr = errors.New("transient")
	if err := w.sendHeartbeat(context.Background(), 1, nil, nil); err != nil {
		t.Fatalf("transient hb err = %v", err)
	}
	bridge.hbErr = &runnerRPCError{Tool: runnerToolHeartbeat, Code: runnerErrUnauthorized}
	if err := w.sendHeartbeat(context.Background(), 1, nil, nil); err == nil {
		t.Fatal("expected terminal hb error")
	}
	bridge.hbErr = nil
	bridge.hbResp = runnerHeartbeatData{HasPendingTasks: true}
	if err := w.sendHeartbeat(context.Background(), 1, nil, nil); err != nil {
		t.Fatal(err)
	}
	// Claim transient, terminal, and DrainAll loop paths.
	bridge.claimErr = errors.New("transient claim")
	if err := w.handleWakeup(context.Background(), runnerWakeup{}); err != nil {
		t.Fatal(err)
	}
	bridge.claimErr = &runnerRPCError{Tool: runnerToolClaim, Code: runnerErrOrgForbidden}
	if err := w.handleWakeup(context.Background(), runnerWakeup{}); err == nil {
		t.Fatal("expected terminal claim error")
	}
	bridge.claimErr = nil
	bridge.claimQueue = []runnerClaimData{
		{HasTask: true, Task: &runnerClaimedTask{TaskID: "td", AssignmentID: "ad"}},
		{HasTask: true, Task: &runnerClaimedTask{TaskID: "td2", AssignmentID: "ad2"}},
	}
	w.sem = make(chan struct{}, 2)
	if err := w.handleWakeup(context.Background(), runnerWakeup{AssignmentID: "ad", ExpectedTaskID: "td", DrainAll: false}); err != nil {
		t.Fatal(err)
	}
	if err := w.handleWakeup(context.Background(), runnerWakeup{DrainAll: true}); err != nil {
		t.Fatal(err)
	}
	w.wg.Wait()
	w.sem = make(chan struct{}, 1)
	// Main loop fatal and handleWakeup terminal error paths.
	bridge.claimErr = &runnerRPCError{Tool: runnerToolClaim, Code: runnerErrOrgForbidden}
	bridge.registerResp = runnerRegisterData{HasPendingTasks: true}
	testseam.Swap(t, &internalPersonalEventConsumer, func(ctx context.Context, _ string, cb InternalPersonalEventCallbacks) error {
		cb.OnReady()
		cb.OnTransport(transport.StatusSource{Observed: true, State: "connected"})
		<-ctx.Done()
		return nil
	})
	if err := runRunnerWorker(context.Background(), runnerBinding{BindingID: "lr-err", Channel: "codex"}); err == nil {
		t.Fatal("expected fatal claim error from main loop")
	}
	bridge.claimErr = nil
	bridge.registerResp = runnerRegisterData{}

	// executeTask: Start transient & terminal errors, pre-cancelled start.
	bridge.startErr = errors.New("transient start")
	w.executeTask(context.Background(), runnerClaimedTask{TaskID: "t1", AssignmentID: "a1"})
	bridge.startErr = &runnerRPCError{Tool: runnerToolStart, Code: runnerErrRunnerRevoked}
	w.executeTask(context.Background(), runnerClaimedTask{TaskID: "t1", AssignmentID: "a1"})
	<-w.fatal
	bridge.startErr = nil
	bridge.startResp = runnerStartData{CancelRequested: true}
	w.executeTask(context.Background(), runnerClaimedTask{TaskID: "t1", AssignmentID: "a1"})
	bridge.startResp = runnerStartData{}

	// executeTask: ReportEvent transient error, TASK_CONFLICT probe (success & fail), and terminal error.
	bridge.eventErr = errors.New("transient event")
	w.executeTask(context.Background(), runnerClaimedTask{TaskID: "t2", AssignmentID: "a2"})
	bridge.eventErr = nil
	bridge.eventFn = func(req runnerEventRequest) (runnerEventData, error) {
		if req.Kind != "" {
			return runnerEventData{}, &runnerRPCError{Tool: runnerToolEvent, Code: runnerErrTaskConflict}
		}
		return runnerEventData{}, errors.New("probe err")
	}
	w.executeTask(context.Background(), runnerClaimedTask{TaskID: "t2", AssignmentID: "a2"})
	bridge.eventFn = func(req runnerEventRequest) (runnerEventData, error) {
		return runnerEventData{}, &runnerRPCError{Tool: runnerToolEvent, Code: runnerErrUnauthorized}
	}
	w.executeTask(context.Background(), runnerClaimedTask{TaskID: "t2", AssignmentID: "a2"})
	<-w.fatal
	bridge.eventFn = nil

	// Main loop w.fatal exit path via Start terminal error.
	bridge.registerResp = runnerRegisterData{HasPendingTasks: true}
	bridge.claimQueue = []runnerClaimData{{HasTask: true, Task: &runnerClaimedTask{TaskID: "tf", AssignmentID: "af"}}}
	bridge.startErr = &runnerRPCError{Tool: runnerToolStart, Code: runnerErrRunnerRevoked}
	if err := runRunnerWorker(context.Background(), runnerBinding{BindingID: "lr-fatal", Channel: "codex"}); err == nil {
		t.Fatal("expected fatal exit from worker task")
	}
	bridge.startErr = nil
	bridge.registerResp = runnerRegisterData{}

	// completeTask: transient retry exhausted, non-retryable TASK_CONFLICT, terminal error.
	testseam.Swap(t, &runnerCompleteRetryBackoff, time.Millisecond)
	testseam.Swap(t, &runnerCompleteMaxAttempts, 2)
	bridge.completeErr = errors.New("transient complete")
	w.completeTask(runnerClaimedTask{TaskID: "tc", AssignmentID: "ac"}, "completed", "ok", "", "", runnerCompleteMeta{})
	bridge.completeErr = &runnerRPCError{Tool: runnerToolComplete, Code: runnerErrTaskConflict}
	w.completeTask(runnerClaimedTask{TaskID: "tc", AssignmentID: "ac"}, "completed", "ok", "", "", runnerCompleteMeta{})
	bridge.completeErr = &runnerRPCError{Tool: runnerToolComplete, Code: runnerErrRunnerRevoked}
	w.completeTask(runnerClaimedTask{TaskID: "tc", AssignmentID: "ac"}, "completed", "ok", "", "", runnerCompleteMeta{})
	<-w.fatal
	bridge.completeErr = nil
}

func TestCrossPlatformCoverageRunnerRecoverySendsOnlyStoredCompletion(t *testing.T) {
	t.Setenv("DWS_CONFIG_DIR", t.TempDir())
	testseam.Swap(t, &runnerCompleteMaxAttempts, 1)
	binding := runnerBinding{BindingID: "binding", Profile: "profile"}
	task := runnerClaimedTask{TaskID: "task", AssignmentID: "assignment"}
	bridge := &fakeRunnerBridge{completeErr: errors.New("offline")}
	w := &runnerWorker{binding: binding, client: bridge}
	w.completeTask(task, "completed", "exact file contents", "", "", runnerCompleteMeta{ExternalSessionID: "sid"})
	saved := bridge.completions[0]
	path := w.completionPath(saved)
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm()&0077 != 0 {
		t.Fatalf("pending receipt permissions: %v", info.Mode())
	}
	restarted := &runnerWorker{binding: binding, client: bridge}
	bridge.completeFn = func(runnerCompleteRequest) (runnerCompleteData, error) {
		return runnerCompleteData{TaskID: "wrong-task"}, nil
	}
	restarted.startCompletionReplay(context.Background())
	restarted.wg.Wait()
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("lost unacknowledged result: %v", err)
	}
	bridge.completeFn = nil
	bridge.completeErr = nil
	restarted.startCompletionReplay(context.Background())
	restarted.wg.Wait()
	if len(bridge.completions) != 3 || bridge.completions[2] != saved {
		t.Fatalf("unexpected submissions: %+v", bridge.completions)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("acknowledged result retained: %v", err)
	}
}

func TestCrossPlatformCoverageRunnerOpenCodeAskPermissions(t *testing.T) {
	if envValue(runnerOpenCodeEnv(nil), opencodePermissionEnv) == "" {
		t.Fatal("empty inherited config lacks runner permissions")
	}
	t.Setenv(opencodeConfigContentEnv, `{"model":"example/model","permission":{"bash":"allow","some_tool":"allow"}}`)
	env := (&opencodeServer{restrictRunner: true}).commandEnv("test")
	var config struct {
		Model      string
		Permission map[string]string
	}
	if err := json.Unmarshal([]byte(envValue(env, opencodeConfigContentEnv)), &config); err != nil {
		t.Fatal(err)
	}
	if config.Model != "example/model" || config.Permission["*"] != "deny" || config.Permission["read"] != "allow" || config.Permission["external_directory"] != "deny" || config.Permission["some_tool"] != "" || config.Permission["bash"] != "" {
		t.Fatalf("unexpected runner config: %+v", config)
	}
	raw, _ := json.Marshal(config.Permission)
	if envValue(env, opencodePermissionEnv) != string(raw) {
		t.Fatal("permission env and config disagree")
	}
}

func TestCrossPlatformCoverageRunnerBackendErrorFailsTask(t *testing.T) {
	t.Setenv("DWS_CONFIG_DIR", t.TempDir())
	bridge := &fakeRunnerBridge{}
	w := runnerWorker{binding: runnerBinding{Channel: "claudecode", BindingID: "private-binding"}, client: bridge, fwd: &fakeRunnerProgressForwarder{fn: func(ctx context.Context, _, _ string, _ func(agentProgress)) (string, error) {
		return backendReply(ctx, "API Error: 422 private-provider-response")
	}}}
	task := runnerClaimedTask{TaskID: "private-task", AssignmentID: "private-assignment", Instruction: "private-prompt"}
	logs := captureDocFragmentStderr(t, func() { w.executeTask(t.Context(), task) })
	for _, want := range []string{"stage=execute", "channel=claudecode", "code=AGENT_BACKEND_ERROR", "model_source=local", "http=422", runnerScopeHash(task.TaskID)[:12]} {
		if !strings.Contains(logs, want) || strings.Contains(logs, "private-") {
			t.Fatalf("unsafe or incomplete diagnostic: %q", logs)
		}
	}
	if len(bridge.completions) != 1 || bridge.completions[0].Status != "failed" || bridge.completions[0].ErrorCode != "AGENT_BACKEND_ERROR" || bridge.completions[0].OutputText != "" {
		t.Fatalf("unexpected completion: %+v", bridge.completions)
	}
}

func TestCrossPlatformCoverageRunnerOrcaServerCancellation(t *testing.T) {
	t.Setenv("DWS_CONFIG_DIR", t.TempDir())
	task := runnerClaimedTask{TaskID: "task", AssignmentID: "assignment", Instruction: "q"}
	binding := runnerBinding{Channel: "orca", BindingID: "node"}
	t.Run("before send", func(t *testing.T) {
		bridge := &fakeRunnerBridge{startResp: runnerStartData{CancelRequested: true}}
		w := runnerWorker{binding: binding, client: bridge, fwd: scriptedOrca(t)}
		w.executeTask(t.Context(), task)
		if len(bridge.completions) != 1 || bridge.completions[0].Status != "cancelled" || bridge.completions[0].ErrorCode != "CANCELLED" {
			t.Fatal(bridge.completions)
		}
	})
	for _, tc := range []struct {
		name, reply, status, code string
		err                       error
	}{
		{"cancelled context", "", "cancelled", "CANCELLED", context.Canceled},
		{"not submitted", "", "cancelled", "CANCELLED", &orcaTurnError{Code: orcaCodeSendRefused}},
		{"confirmed result", "done", "completed", "", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bridge := &fakeRunnerBridge{eventResp: runnerEventData{CancelRequested: true}}
			f := &fakeRunnerProgressForwarder{fn: func(ctx context.Context, _, _ string, emit func(agentProgress)) (string, error) {
				emit(agentProgress{Kind: "orca_phase", Status: "running"})
				if !errors.Is(ctx.Err(), context.Canceled) {
					t.Fatal("server did not cancel task context")
				}
				return tc.reply, tc.err
			}}
			w := runnerWorker{binding: binding, client: bridge, fwd: f}
			w.executeTask(t.Context(), task)
			if len(bridge.completions) != 1 || bridge.completions[0].Status != tc.status || bridge.completions[0].ErrorCode != tc.code || bridge.completions[0].OutputText != tc.reply {
				t.Fatal(bridge.completions)
			}
		})
	}
	t.Run("after receipt", func(t *testing.T) {
		f := scriptedOrca(t,
			orcaOK("agent launch", `{"outcome":{"kind":"structured","sessionId":"s"}}`),
			orcaOK("agent send --id orca_session_id:s --text q", `{"status":"accepted","receipt":{"requestId":"r","orcaSessionId":"s"}}`),
			orcaOK("agent wait r", `{"requestId":"r","status":"timed_out","stage":"turn_running"}`),
			orcaStep{"agent wait r", ""}) // next poll observes the cancelled context
		f.localRunner = true
		bridge := &fakeRunnerBridge{eventFn: func(e runnerEventRequest) (runnerEventData, error) {
			return runnerEventData{CancelRequested: e.Kind == runnerEventKindPhase && e.Phase == "running"}, nil
		}}
		w := runnerWorker{binding: binding, client: bridge, fwd: f}
		w.executeTask(t.Context(), task)
		if len(bridge.completions) != 1 {
			t.Fatal(bridge.completions)
		}
		got := bridge.completions[0]
		if got.Status != "failed" || got.ErrorCode != "ORCA_RESULT_UNKNOWN" || got.OutputText != "" ||
			!strings.Contains(got.ErrorMsg, "取消") || !strings.Contains(got.ErrorMsg, "已提交") ||
			!strings.Contains(got.ErrorMsg, "原会话") || !strings.Contains(got.ErrorMsg, "避免重复执行") {
			t.Fatalf("lost submitted state: %+v", got)
		}
	})
}

func TestCrossPlatformCoverageRunnerOrcaResumePersistence(t *testing.T) {
	o := newFakeOrca(t, "")
	f := o.forwarder(connectAgentOptions{Memory: true}, 0)
	f.localRunner = true
	f.sessions.set("current", "old")
	f.sessions.set("source", "resume")
	f.sessions.set("cleared", "stale")
	w := runnerWorker{fwd: f}
	path := f.sessions.path
	cleared := make(chan struct{})
	var once sync.Once
	testseam.Swap(t, &connectSessionRename, func(from, to string) error {
		if to == path {
			if f.launchMu.TryLock() {
				f.launchMu.Unlock()
				t.Error("session map published outside the Orca write lock")
			}
			once.Do(func() {
				// Race another conversation's /clear with the resume snapshot.
				started := make(chan struct{})
				go func() {
					close(started)
					f.resetSession("cleared")
					close(cleared)
				}()
				<-started
			})
		}
		return os.Rename(from, to)
	})
	restore, err := w.prepareRunnerResumeSession(runnerSessions(f, "current"), "resume", true)
	if err != nil || restore == nil {
		t.Fatalf("prepare resume: %v", err)
	}
	select {
	case <-cleared:
	case <-time.After(5 * time.Second):
		t.Fatal("concurrent clear did not finish")
	}
	if saved := newOpencodeSessions(path); saved.id("current") != "resume" || saved.id("cleared") != "" {
		t.Fatal("resume lost a concurrent update")
	}
	id, _, err := f.sessionFor(t.Context(), "another")
	if err != nil || id == "" {
		t.Fatalf("create chat: %v", err)
	}
	restore()
	saved := newOpencodeSessions(path)
	if saved.id("current") != "old" || saved.id("source") != "resume" || saved.id("cleared") != "" || saved.id("another") != id {
		t.Fatal("rollback overwrote an unrelated chat or resurrected a cleared one")
	}
}

func TestCrossPlatformCoverageRunnerOrcaFailureEvents(t *testing.T) {
	t.Setenv("DWS_CONFIG_DIR", t.TempDir())
	for _, tc := range []struct {
		err        error
		code, hint string
	}{
		{&orcaTurnError{Code: orcaCodeTurnFenced, Submitted: true}, "ORCA_TURN_FENCED", "被替换"},
		{&orcaTurnError{Code: orcaCodeSendRefused}, "ORCA_SEND_REFUSED", "本轮未执行"},
		{&orcaTurnError{Code: orcaCodePermissionPending, Submitted: true}, "ORCA_PERMISSION_PENDING", "等待授权"},
		{errRunnerResumeStrictFailed, "RESUME_FAILED", "新开会话"},
	} {
		t.Run(tc.code, func(t *testing.T) {
			bridge := &fakeRunnerBridge{}
			f := &fakeRunnerProgressForwarder{fn: func(_ context.Context, _, _ string, emit func(agentProgress)) (string, error) {
				emit(agentProgress{Kind: "orca_phase", Status: "queued", Text: "waiting"})
				return "", tc.err
			}}
			w := runnerWorker{binding: runnerBinding{Channel: "orca", BindingID: "node"}, client: bridge, fwd: f}
			w.executeTask(t.Context(), runnerClaimedTask{TaskID: "task", AssignmentID: "assignment", Instruction: "question"})
			if !slices.ContainsFunc(bridge.events, func(e runnerEventRequest) bool {
				return e.Kind == runnerEventKindPhase && e.Phase == "queued" && e.Text == "waiting"
			}) {
				t.Fatal(bridge.events)
			}
			if len(bridge.completions) != 1 || bridge.completions[0].ErrorCode != tc.code || !strings.Contains(bridge.completions[0].ErrorMsg, tc.hint) {
				t.Fatal(bridge.completions)
			}
		})
	}
}

func TestCrossPlatformCoverageRunnerExitDiagnostics(t *testing.T) {
	if err := runnerBackendFailure("API Error: 503 private"); err.Error() != errRunnerBackend.Error() {
		t.Fatal("backend details exposed")
	}
	w := runnerWorker{binding: runnerBinding{Channel: "orca", Options: connectAgentOptions{Model: "private-model"}}}
	err := exec.CommandContext(t.Context(), "sh", "-c", "exit 7").Run()
	logs := captureDocFragmentStderr(t, func() { w.logError("execute", "task", "EXECUTION_FAILED", err) })
	if !strings.Contains(logs, "model_source=override exit=7") || strings.Contains(logs, "private-model") {
		t.Fatal(logs)
	}
}

func TestCrossPlatformCoverageRunnerRPCDiagnostics(t *testing.T) {
	bridge := &fakeRunnerBridge{
		hbErr:       errors.New("private-transport-error"),
		claimErr:    &runnerRPCError{Code: "private-code", Message: "private-message"},
		startErr:    &runnerRPCError{Code: runnerErrTaskConflict, Message: "private-task"},
		completeErr: context.DeadlineExceeded,
	}
	w := runnerWorker{client: bridge, sem: make(chan struct{}, 1), binding: runnerBinding{Channel: "opencode"}}
	logs := captureDocFragmentStderr(t, func() {
		if w.sendHeartbeat(t.Context(), 1, nil, nil) != nil || w.handleWakeup(t.Context(), runnerWakeup{}) != nil {
			t.Fatal("transient RPC failures should remain non-terminal")
		}
		w.executeTask(t.Context(), runnerClaimedTask{TaskID: "private-id"})
		w.deliverCompletion(t.Context(), "", runnerCompleteRequest{TaskID: "private-id"}, 1)
		bridge.hbErr = context.Canceled
		_ = w.sendHeartbeat(t.Context(), 1, nil, nil)
	})
	for _, want := range []string{"stage=heartbeat", "stage=claim", "stage=start", "code=TASK_CONFLICT", "stage=complete", "timeout=true"} {
		if strings.Count(logs, "level=error") != 4 || !strings.Contains(logs, want) || strings.Contains(logs, "private-") {
			t.Fatalf("unexpected runner diagnostics: %q", logs)
		}
	}
}

func canceledCtx() context.Context {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	return ctx
}

func TestCrossPlatformCoverageRunnerWorkerCancelAndRevoked(t *testing.T) {
	t.Setenv("DWS_CONFIG_DIR", t.TempDir())
	bridge := &fakeRunnerBridge{
		registerResp: runnerRegisterData{BindingID: "lr-2", State: "online", HasPendingTasks: true},
		hbResp:       runnerHeartbeatData{BindingID: "lr-2", Revoked: true},
		claimQueue: []runnerClaimData{{
			HasTask: true,
			Task:    &runnerClaimedTask{TaskID: "task-cancel", AssignmentID: "asg-cancel", Instruction: "slow"},
		}},
		eventResp:  runnerEventData{CancelRequested: true},
		completeCh: make(chan runnerCompleteRequest, 2),
	}
	testseam.Swap(t, &runnerNewBridgeClient, func() runnerBridgeClient { return bridge })
	testseam.Swap(t, &runnerEventPollInterval, 10*time.Millisecond)
	testseam.Swap(t, &runnerDefaultHeartbeatEvery, 20*time.Millisecond)
	testseam.Swap(t, &runnerNewForwarder, func(context.Context, runnerBinding) (forwarder, error) {
		return &fakeRunnerProgressForwarder{fn: func(ctx context.Context, _, _ string, _ func(agentProgress)) (string, error) {
			<-ctx.Done()
			return "", ctx.Err()
		}}, nil
	})
	testseam.Swap(t, &internalPersonalEventConsumer, func(ctx context.Context, _ string, cb InternalPersonalEventCallbacks) error {
		cb.OnReady()
		cb.OnTransport(transport.StatusSource{Observed: true, State: "connected"})
		<-ctx.Done()
		return nil
	})

	err := runRunnerWorker(context.Background(), runnerBinding{BindingID: "lr-2", Name: "Mac", Channel: "codex", MaxConcurrency: 1})
	if err == nil || runnerErrorCode(err) != runnerErrRunnerRevoked {
		t.Fatalf("expected RUNNER_REVOKED exit, got %v", err)
	}
	select {
	case comp := <-bridge.completeCh:
		if comp.Status != "cancelled" || comp.ErrorCode != "CANCELLED" {
			t.Fatalf("expected cancelled completion, got %+v", comp)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("missing cancelled completion")
	}

	w := &runnerWorker{
		binding: runnerBinding{BindingID: "lr-2", Channel: "claudecode"},
		client:  bridge,
		fwd: &fakeRunnerProgressForwarder{fn: func(context.Context, string, string, func(agentProgress)) (string, error) {
			return "API Error: 503 service unavailable", nil
		}},
	}
	w.executeTask(context.Background(), runnerClaimedTask{TaskID: "t-err", AssignmentID: "a-err", Instruction: "hi"})
	comp := <-bridge.completeCh
	if comp.Status != "failed" || comp.ErrorCode != "AGENT_BACKEND_ERROR" {
		t.Fatalf("expected AGENT_BACKEND_ERROR, got %+v", comp)
	}

	w.fwd = &fakeRunnerProgressForwarder{fn: func(context.Context, string, string, func(agentProgress)) (string, error) {
		return "", errors.Join(context.DeadlineExceeded)
	}}
	w.executeTask(context.Background(), runnerClaimedTask{TaskID: "t-to", AssignmentID: "a-to", Instruction: "hi"})
	comp = <-bridge.completeCh
	if comp.Status != "failed" || comp.ErrorCode != "TASK_TIMEOUT" {
		t.Fatalf("expected TASK_TIMEOUT, got %+v", comp)
	}
}

func TestCrossPlatformCoverageRunnerSessionRoundTripAndStrictResume(t *testing.T) {
	t.Setenv("DWS_CONFIG_DIR", t.TempDir())
	const threadID = "01a2653c-d1c0-7073-a80a-1e6e238b3067"
	settings := codexPermissionFixture(t)
	readResp, err := json.Marshal(map[string]any{"thread": map[string]string{"id": threadID, "cwd": settings.Cwd}})
	if err != nil {
		t.Fatal(err)
	}
	resumeResp, err := json.Marshal(map[string]any{
		"thread": map[string]string{"id": threadID}, "cwd": settings.Cwd, "runtimeWorkspaceRoots": []string{settings.Cwd},
		"approvalPolicy": "on-request", "approvalsReviewer": "user",
		"sandbox": map[string]any{"type": "workspaceWrite", "writableRoots": []string{}, "networkAccess": false, "excludeTmpdirEnvVar": true, "excludeSlashTmp": true},
	})
	if err != nil {
		t.Fatal(err)
	}

	bridge := &fakeRunnerBridge{completeCh: make(chan runnerCompleteRequest, 8)}
	codexFwd := &codexAppServerForwarder{
		bin:                   "codex",
		workDir:               settings.Cwd,
		developerInstructions: runnerCodexDeveloperInstructions,
		initialPermissionMode: "ask",
		sessions:              newCodexThreadSessions(""),
	}
	w := &runnerWorker{
		binding: runnerBinding{BindingID: "lr-codex", Channel: "codex", Options: connectAgentOptions{WorkDir: settings.Cwd}},
		client:  bridge,
		fwd:     codexFwd,
	}

	// Turn 1: fresh Codex thread -> returns real threadID in completeTask.meta.externalSessionId.
	var writes1 bufferWriteCloser
	c1 := unitCodexClient(&writes1,
		codexRPCMessage{ID: codexIntPtr(1), Result: json.RawMessage(`{}`)},
		codexRPCMessage{ID: codexIntPtr(2), Result: json.RawMessage(`{"thread":{"id":"` + threadID + `"}}`)},
		codexRPCMessage{Method: "turn/completed", Params: json.RawMessage(`{"threadId":"` + threadID + `","turn":{"status":"completed","items":[{"type":"agentMessage","text":"file-1-content"}]}}`)},
	)
	testseam.Swap(t, &codexNewAppServerClient, func(context.Context, string, []string, string) (*codexAppServerClient, error) { return c1, nil })
	w.executeTask(context.Background(), runnerClaimedTask{TaskID: "t1", AssignmentID: "a1", SessionKey: "conv-1", Instruction: "read file 1"})
	comp1 := <-bridge.completeCh
	if comp1.Status != "completed" || comp1.OutputText != "file-1-content" || comp1.Meta.ExternalSessionID != threadID {
		t.Fatalf("turn 1 completion = %+v, want externalSessionId=%s", comp1, threadID)
	}

	// Turn 2: Runtime sends resumeSessionId + resumeStrict=true (even with a different SessionKey) -> resumes the exact same Codex thread.
	var writes2 bufferWriteCloser
	c2 := unitCodexClient(&writes2,
		codexRPCMessage{ID: codexIntPtr(1), Result: json.RawMessage(`{}`)},
		codexRPCMessage{ID: codexIntPtr(2), Result: readResp},
		codexRPCMessage{ID: codexIntPtr(3), Result: resumeResp},
		codexRPCMessage{Method: "turn/completed", Params: json.RawMessage(`{"threadId":"` + threadID + `","turn":{"status":"completed","items":[{"type":"agentMessage","text":"file-2-content"}]}}`)},
	)
	testseam.Swap(t, &codexNewAppServerClient, func(context.Context, string, []string, string) (*codexAppServerClient, error) { return c2, nil })
	w.executeTask(context.Background(), runnerClaimedTask{
		TaskID: "t2", AssignmentID: "a2", SessionKey: "conv-2",
		Instruction: "read file 2", ResumeSessionID: threadID, ResumeStrict: true,
	})
	comp2 := <-bridge.completeCh
	if comp2.Status != "completed" || comp2.OutputText != "file-2-content" || comp2.Meta.ExternalSessionID != threadID {
		t.Fatalf("turn 2 completion = %+v, want externalSessionId=%s", comp2, threadID)
	}
	if !bytes.Contains(writes2.Bytes(), []byte(`"method":"thread/resume"`)) || bytes.Contains(writes2.Bytes(), []byte(`"method":"thread/start"`)) {
		t.Fatalf("turn 2 did not strictly resume: %s", writes2.String())
	}

	// Turn 3: strict resume failure returns RESUME_FAILED and restores previous session mapping.
	c3 := unitCodexClient(&bufferWriteCloser{},
		codexRPCMessage{ID: codexIntPtr(1), Result: json.RawMessage(`{}`)},
		codexRPCMessage{ID: codexIntPtr(2), Error: &codexRPCError{Message: "thread not found"}},
	)
	testseam.Swap(t, &codexNewAppServerClient, func(context.Context, string, []string, string) (*codexAppServerClient, error) { return c3, nil })
	w.executeTask(context.Background(), runnerClaimedTask{
		TaskID: "t3", AssignmentID: "a3", SessionKey: "conv-1",
		Instruction: "resume missing", ResumeSessionID: "missing-thread-id", ResumeStrict: true,
	})
	comp3 := <-bridge.completeCh
	if comp3.Status != "failed" || comp3.ErrorCode != "RESUME_FAILED" || !strings.Contains(comp3.ErrorMsg, "[LOCAL_PROOF_MISSING]") {
		t.Fatalf("turn 3 completion = %+v, want RESUME_FAILED", comp3)
	}
	if got := runnerSessions(codexFwd, "conv-1").currentID(); got != threadID {
		t.Fatalf("expected restored threadID %q, got %q", threadID, got)
	}

	// Invalid resumeSessionId fails fast with INVALID_ARGUMENT.
	w.executeTask(context.Background(), runnerClaimedTask{
		TaskID: "t4", AssignmentID: "a4", ResumeSessionID: "--bad-flag", ResumeStrict: true,
	})
	comp4 := <-bridge.completeCh
	if comp4.Status != "failed" || comp4.ErrorCode != runnerErrInvalidArgument {
		t.Fatalf("invalid resumeSessionId completion = %+v", comp4)
	}

	// Strict resume mismatch after turn (e.g. forwarder silently reset session) reports RESUME_FAILED.
	w.fwd = &fakeRunnerStreamOnlyForwarder{reply: "ok"}
	w.executeTask(context.Background(), runnerClaimedTask{
		TaskID: "t5", AssignmentID: "a5", ResumeSessionID: threadID, ResumeStrict: true,
	})
	comp5 := <-bridge.completeCh
	if comp5.Status != "failed" || comp5.ErrorCode != "RESUME_FAILED" {
		t.Fatalf("unsupported strict resume completion = %+v", comp5)
	}

	// Non-strict resume on stateless forwarder succeeds without error; mismatched session after strict execForwarder fails.
	w.executeTask(context.Background(), runnerClaimedTask{
		TaskID: "t6", AssignmentID: "a6", ResumeSessionID: threadID, ResumeStrict: false,
	})
	comp6 := <-bridge.completeCh
	if comp6.Status != "completed" {
		t.Fatalf("non-strict stateless completion = %+v", comp6)
	}

	// Reject an unexpected resume response before submitting the prompt.
	w.fwd = &codexAppServerForwarder{
		bin: "codex", workDir: settings.Cwd, sessions: newCodexThreadSessions(""), developerInstructions: runnerCodexDeveloperInstructions, initialPermissionMode: "ask",
	}
	w.fwd.(*codexAppServerForwarder).sessions.setThreadID("old", threadID)
	var mismatchWrites bufferWriteCloser
	cMismatch := unitCodexClient(&mismatchWrites,
		codexRPCMessage{ID: codexIntPtr(1), Result: json.RawMessage(`{}`)},
		codexRPCMessage{ID: codexIntPtr(2), Result: readResp},
		codexRPCMessage{ID: codexIntPtr(3), Result: bytes.ReplaceAll(resumeResp, []byte(threadID), []byte("different-thread"))},
		codexRPCMessage{Method: "turn/completed", Params: json.RawMessage(`{"threadId":"different-thread","turn":{"status":"completed","items":[{"type":"agentMessage","text":"new"}]}}`)},
	)
	testseam.Swap(t, &codexNewAppServerClient, func(context.Context, string, []string, string) (*codexAppServerClient, error) { return cMismatch, nil })
	w.executeTask(context.Background(), runnerClaimedTask{
		TaskID: "t7", AssignmentID: "a7", SessionKey: "conv-m",
		Instruction: "strict", ResumeSessionID: threadID, ResumeStrict: true,
	})
	comp7 := <-bridge.completeCh
	if bytes.Contains(mismatchWrites.Bytes(), []byte(`"method":"turn/start"`)) || !bytes.Contains(mismatchWrites.Bytes(), []byte(`"method":"thread/resume"`)) || comp7.Status != "failed" || comp7.ErrorCode != "RESUME_FAILED" || !strings.Contains(comp7.ErrorMsg, "[THREAD_MISMATCH]") {
		t.Fatalf("strict mismatch completion = %+v, want RESUME_FAILED", comp7)
	}

	// A previous writer releases the same thread after the 750ms probe.
	// Retry only the handshake, never the turn.
	var wire bufferWriteCloser
	busy := &codexRPCError{Code: -32600, Message: "thread private already has an active writer"}
	c := unitCodexClient(&wire,
		codexRPCMessage{ID: codexIntPtr(1), Result: json.RawMessage(`{}`)},
		codexRPCMessage{ID: codexIntPtr(2), Result: readResp},
		codexRPCMessage{ID: codexIntPtr(3), Error: busy},
		codexRPCMessage{ID: codexIntPtr(4), Result: readResp},
		codexRPCMessage{ID: codexIntPtr(5), Error: busy},
		codexRPCMessage{ID: codexIntPtr(6), Result: readResp},
		codexRPCMessage{ID: codexIntPtr(7), Error: busy},
		codexRPCMessage{ID: codexIntPtr(8), Result: readResp},
		codexRPCMessage{ID: codexIntPtr(9), Result: resumeResp},
		codexRPCMessage{Method: "turn/completed", Params: json.RawMessage(`{"threadId":"` + threadID + `","turn":{"status":"completed","items":[{"type":"agentMessage","text":"ok"}]}}`)})
	testseam.Swap(t, &codexNewAppServerClient, func(context.Context, string, []string, string) (*codexAppServerClient, error) { return c, nil })
	task := runnerClaimedTask{TaskID: "t8", AssignmentID: "a8", SessionKey: "conv-8", Instruction: "continue", ResumeSessionID: threadID, ResumeStrict: true}
	w.executeTask(t.Context(), task)
	if comp := <-bridge.completeCh; comp.Status != "completed" || comp.Meta.ExternalSessionID != threadID ||
		strings.Count(wire.String(), "thread/read") != 4 || strings.Count(wire.String(), "thread/resume") != 4 ||
		strings.Count(wire.String(), "turn/start") != 1 || strings.Contains(wire.String(), "thread/start") {
		t.Fatalf("resume after release: %+v, %s", comp, wire.String())
	}

	// The session map changes after sending. Never replay an ambiguous turn.
	var changed bufferWriteCloser
	c = unitCodexClient(&changed,
		codexRPCMessage{ID: codexIntPtr(1), Result: json.RawMessage(`{}`)},
		codexRPCMessage{ID: codexIntPtr(2), Result: readResp},
		codexRPCMessage{ID: codexIntPtr(3), Result: resumeResp},
		codexRPCMessage{Method: "item/started", Params: json.RawMessage(`{"threadId":"` + threadID + `","item":{"id":"1","type":"agentMessage","phase":"commentary","text":"running"}}`)},
		codexRPCMessage{Method: "turn/completed", Params: json.RawMessage(`{"threadId":"` + threadID + `","turn":{"status":"completed","items":[{"type":"agentMessage","text":"ok"}]}}`)})
	_, _, err = w.forwardTurn(t.Context(), task.SessionKey, threadID, task, func(agentProgress) {
		w.fwd.(*codexAppServerForwarder).sessions.setThreadID(codexManagedConversationKey(task.SessionKey), "changed")
	})
	if err != resumeAfterTurn || strings.Count(changed.String(), "turn/start") != 1 {
		t.Fatalf("changed mapping: %v %s", err, changed.String())
	}
}

func TestCrossPlatformCoverageRunnerIssuedSessionsSurviveResetAndRebinding(t *testing.T) {
	for _, channel := range []string{"codex", "opencode", "exec", "pi", "qoder", "qoderwork"} {
		t.Run(channel, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "sessions")
			newWorker := func() *runnerWorker {
				var f forwarder
				switch channel {
				case "codex":
					f = &codexAppServerForwarder{sessions: newCodexThreadSessions(path)}
				case "opencode":
					f = &opencodeForwarder{sessions: newOpencodeSessions(path)}
				case "exec":
					f = &execForwarder{sessions: newConvSessions(path)}
				case "pi":
					f = &piForwarder{sessions: newConvSessions(path)}
				default:
					f = newQoderStreamForwarder(channel, "qodercli", nil, time.Second, connectAgentOptions{}, newConvSessions(path))
				}
				return &runnerWorker{fwd: f}
			}
			w := newWorker()
			s := runnerSessions(w.fwd, "chat")
			if err := os.WriteFile(s.issuedPath(), []byte("null"), 0o600); err != nil {
				t.Fatal(err)
			}

			s.ids[s.key] = "old"
			if _, err := w.prepareRunnerResumeSession(s, "", false); err != nil {
				t.Fatal(err)
			}
			if restore, err := w.prepareRunnerResumeSession(s, "old", true); restore != nil || err != nil {
				t.Fatalf("active strict session: restore=%t err=%v", restore != nil, err)
			}

			delete(s.ids, s.key) // an ordinary failed turn reset its native mapping
			s.ids[s.key] = "new"
			s.mu.Lock()
			w.rememberSession(s, "new")
			s.mu.Unlock()
			saveConvSessionMap(s.path, s.ids)
			w = newWorker()
			s = runnerSessions(w.fwd, "chat")
			restore, err := w.prepareRunnerResumeSession(s, "old", true)
			if err != nil || s.currentID() != "old" {
				t.Fatalf("old session after restart: %v", err)
			}
			restore()
			if s.currentID() != "new" {
				t.Fatal("failed resume lost previous session")
			}
			restore, err = w.prepareRunnerResumeSession(s, "old", true)
			if err != nil || restore == nil {
				t.Fatal("repeat resume", err)
			}

			if _, err = w.prepareRunnerResumeSession(s, "new", true); err != nil {
				t.Fatal(err)
			}
			restore()
			if s.currentID() != "new" {
				t.Fatal("rollback overwrote newer binding")
			}
			if _, err = w.prepareRunnerResumeSession(s, "foreign", true); !errors.Is(err, errRunnerResumeStrictFailed) {
				t.Fatal("unexpected foreign session")
			}
		})
	}
}

func TestCrossPlatformCoverageRunnerCodexResumeRecovery(t *testing.T) {
	dir := t.TempDir()
	f := &codexAppServerForwarder{workDir: dir, sessions: newCodexThreadSessions(""), developerInstructions: runnerCodexDeveloperInstructions}
	f.sessions.setThreadID("chat", "stale")
	var wire bufferWriteCloser
	c := unitCodexClient(&wire,
		codexRPCMessage{ID: codexIntPtr(1), Result: json.RawMessage(`{}`)},
		codexRPCMessage{ID: codexIntPtr(2), Error: &codexRPCError{Message: "thread not found"}},
		codexRPCMessage{ID: codexIntPtr(3), Result: json.RawMessage(`{"thread":{"id":"fresh"}}`)},
		codexRPCMessage{Method: "turn/completed", Params: json.RawMessage(`{"threadId":"fresh","turn":{"status":"completed","items":[{"type":"agentMessage","text":"ok"}]}}`)})
	testseam.Swap(t, &codexNewAppServerClient, func(context.Context, string, []string, string) (*codexAppServerClient, error) { return c, nil })
	if got, err := f.forward(context.WithValue(t.Context(), runnerTurnKey{}, runnerTurn{}), "chat", "task"); err != nil || got != "ok" || f.sessions.threadID("chat") != "fresh" {
		t.Fatalf("rebuild: %q %v", got, err)
	}

	c = unitCodexClient(&wire, codexRPCMessage{ID: codexIntPtr(1), Result: json.RawMessage(`{}`)})
	strict := context.WithValue(t.Context(), runnerTurnKey{}, runnerTurn{strictID: "other"})
	if _, err := f.forward(strict, "chat", "task"); !errors.Is(err, errRunnerResumeStrictFailed) {
		t.Fatalf("strict mapping mismatch: %v", err)
	}
	if _, err := f.runnerResumeParams(t.Context(), unitCodexClient(&codexNthFailWriter{failAt: 1}), "stale"); err == nil {
		t.Fatal("failed thread/read write accepted")
	}
	for _, tc := range []struct {
		workDir, savedID, savedDir string
		want                       error
	}{
		{dir, "other", dir, errRunnerResumeStrictFailed},
		{dir, "stale", t.TempDir(), errRunnerResumeStrictFailed},
		{filepath.Join(dir, "removed"), "stale", dir, os.ErrNotExist},
	} {
		f.workDir = tc.workDir
		raw, err := json.Marshal(map[string]any{"thread": map[string]string{"id": tc.savedID, "cwd": tc.savedDir}})
		if err != nil {
			t.Fatal(err)
		}
		client := unitCodexClient(&wire, codexRPCMessage{ID: codexIntPtr(1), Result: raw})
		if _, err := f.runnerResumeParams(t.Context(), client, "stale"); !errors.Is(err, tc.want) {
			t.Fatalf("saved thread %s in %s: %v", tc.savedID, tc.savedDir, err)
		} else if tc.savedID == "stale" && classifyCodexResume(err, true) != resumeWorkspace {
			t.Fatal("workspace failure lost its sanitized reason")
		}
	}
	f.workDir = dir

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := f.resumeRunnerThread(ctx, unitCodexClient(&wire), "stale", runnerTurn{strictID: "stale"}); err != context.Canceled {
		t.Fatalf("thread/read cancellation: %v", err)
	}
	read, _ := json.Marshal(map[string]any{"thread": map[string]string{"id": "stale", "cwd": dir}})
	ctx, end := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer end()
	wire.Reset()
	if _, err := f.resumeRunnerThread(ctx, unitCodexClient(&wire, codexRPCMessage{ID: codexIntPtr(1), Result: read}), "stale", runnerTurn{strictID: "stale"}); err != context.DeadlineExceeded || !bytes.Contains(wire.Bytes(), []byte("thread/resume")) {
		t.Fatalf("thread/resume deadline: %v", err)
	}
}

func TestCrossPlatformCoverageRunnerNonzeroStdoutClassification(t *testing.T) {
	dir := t.TempDir()
	bin := writeShellExecutable(t, dir, "agent", `printf '%s\n' "$DWS_TEST_REPLY"; exit "$DWS_TEST_EXIT"`)
	f := &execForwarder{argv: []string{bin}, sessions: newConvSessions(""), workDir: dir}
	w := runnerWorker{fwd: f}
	run := func(id, text, exit string) (string, error) {
		f.env = []string{"DWS_TEST_REPLY=" + text, "DWS_TEST_EXIT=" + exit}
		_, actual, err := w.forwardTurn(t.Context(), "chat", id, runnerClaimedTask{ResumeStrict: id != ""}, nil)
		return actual, err
	}
	id, err := run("", "ok", "0")
	if err != nil || id == "" {
		t.Fatalf("first turn: %q %v", id, err)
	}
	if _, err = run("", "API Error: ordinary failure", "0"); !errors.Is(err, errRunnerBackend) || f.sessions.m["chat"] != "" {
		t.Fatal("expected a native session reset", err)
	}
	for _, tc := range []struct {
		message string
		want    error
	}{
		{"API Error: provider rejected", errRunnerBackend}, {"session not found", errRunnerResumeStrictFailed},
	} {
		if _, err = run(id, tc.message, "2"); !errors.Is(err, tc.want) {
			t.Fatalf("%s: %v", tc.message, err)
		}
		if reply, err := f.forward(t.Context(), "chat", "task"); err != nil || reply == "" {
			t.Fatalf("existing connector: %q %v", reply, err)
		}
	}
	if got, err := run(id, "ok", "0"); err != nil || got != id {
		t.Fatalf("strict after reset: %q %v", got, err)
	}
}

type stalledRunnerBridge struct {
	*fakeRunnerBridge
	entered chan runnerCompleteRequest
}

func (b *stalledRunnerBridge) Complete(ctx context.Context, req runnerCompleteRequest) (runnerCompleteData, error) {
	b.entered <- req
	<-ctx.Done()
	return runnerCompleteData{}, ctx.Err()
}

func TestCrossPlatformCoverageRunnerShutdownPersistsReceipt(t *testing.T) {
	t.Setenv("DWS_CONFIG_DIR", t.TempDir())
	task := runnerClaimedTask{TaskID: "task", AssignmentID: "assignment"}
	bridge := &stalledRunnerBridge{&fakeRunnerBridge{registerResp: runnerRegisterData{HasPendingTasks: true}, claimQueue: []runnerClaimData{{HasTask: true, Task: &task}}}, make(chan runnerCompleteRequest, 2)}
	testseam.Swap(t, &runnerNewBridgeClient, func() runnerBridgeClient { return bridge })
	testseam.Swap(t, &runnerNewForwarder, func(context.Context, runnerBinding) (forwarder, error) {
		return &fakeRunnerStreamOnlyForwarder{reply: "saved"}, nil
	})
	testseam.Swap(t, &runnerShutdownGrace, 25*time.Millisecond)
	testseam.Swap(t, &internalPersonalEventConsumer, func(ctx context.Context, _ string, cb InternalPersonalEventCallbacks) error {
		cb.OnReady()
		cb.OnTransport(transport.StatusSource{Observed: true, State: "connected"})
		<-ctx.Done()
		return nil
	})
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	b := runnerBinding{BindingID: "shutdown"}
	done := make(chan error, 1)
	go func() { done <- runRunnerWorker(ctx, b) }()
	var req runnerCompleteRequest
	select {
	case req = <-bridge.entered:
	case <-time.After(3 * time.Second):
		t.Fatal("completion not attempted")
	}
	stop()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("unregister stalled")
	}
	w := runnerWorker{binding: b}
	if _, err := os.Stat(w.completionPath(req)); err != nil || len(bridge.unregisters) != 1 {
		t.Fatalf("pending file=%v unregisters=%d", err, len(bridge.unregisters))
	}
}

func TestCrossPlatformCoverageRunnerCompletionWaitsForSamePathReplay(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		t.Setenv("DWS_CONFIG_DIR", t.TempDir())
		testseam.Swap(t, &runnerCompleteMaxAttempts, 1)
		bridge := &fakeRunnerBridge{}
		w := runnerWorker{binding: runnerBinding{BindingID: "b"}, client: bridge}
		task := runnerClaimedTask{TaskID: "t", AssignmentID: "a"}
		req := runnerCompleteRequest{BindingID: "b", TaskID: "t", AssignmentID: "a", Status: "completed", OutputText: "first"}
		path := w.completionPath(req)
		if err := writeEmployeeJSON(path, req); err != nil {
			t.Fatal(err)
		}
		entered, release := make(chan struct{}), make(chan struct{})
		bridge.completeFn = func(r runnerCompleteRequest) (runnerCompleteData, error) {
			if r.OutputText == "first" {
				close(entered)
				<-release
			}
			return runnerCompleteData{}, errors.New("offline")
		}
		w.startCompletionReplay(t.Context())
		<-entered
		w.startCompletionReplay(t.Context()) // A scan is still in progress.
		done := make(chan struct{})
		go func() { defer close(done); w.completeTask(task, "completed", "second", "", "", runnerCompleteMeta{}) }()
		synctest.Wait() // the writer is waiting behind the in-flight replay
		close(release)
		<-done
		w.wg.Wait()
		raw, err := os.ReadFile(path)
		if err != nil || json.Unmarshal(raw, &req) != nil || req.OutputText != "second" || len(bridge.completions) != 2 {
			t.Fatalf("same-path result: %v, calls=%d", err, len(bridge.completions))
		}
	})
}

func TestCrossPlatformCoverageRunnerCodexResumeFailures(t *testing.T) {
	dir := t.TempDir()
	f := &codexAppServerForwarder{workDir: dir, developerInstructions: runnerCodexDeveloperInstructions}
	read, _ := json.Marshal(map[string]any{"thread": map[string]string{"id": "private", "cwd": dir}})
	busy := &codexRPCError{Code: -32600, Message: "thread private already has an active writer"}
	loading := &codexRPCError{Code: -32600, Message: "thread not loaded: private"}
	for _, tc := range []struct {
		name               string
		readErr, resumeErr *codexRPCError
		want               *runnerCodexResumeError
		attempts           int
	}{
		{"busy", nil, busy, resumeBusy, 4},
		{"loading", loading, nil, resumeNotLoaded, 3},
		{"missing", &codexRPCError{Message: "thread not found: private"}, nil, resumeMissing, 1},
		{"read", &codexRPCError{Message: "private"}, nil, resumeUnreadable, 1},
		{"resume", nil, &codexRPCError{Message: "private"}, resumeRejected, 1},
		{"permissions", nil, nil, resumePermissions, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var wire bufferWriteCloser
				var frames []codexRPCMessage
				for range tc.attempts {
					frames = append(frames, codexRPCMessage{ID: codexIntPtr(len(frames) + 1), Result: read, Error: tc.readErr})
					if tc.readErr == nil {
						frames = append(frames, codexRPCMessage{ID: codexIntPtr(len(frames) + 1), Result: read, Error: tc.resumeErr})
					}
				}
				ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
				defer cancel()
				id, err := f.resumeRunnerThread(ctx, unitCodexClient(&wire, frames...), "private", runnerTurn{strictID: "private"})
				if id != "" || err != tc.want || !errors.Is(err, errRunnerResumeStrictFailed) ||
					strings.Count(wire.String(), "thread/read") != tc.attempts || strings.Contains(err.Error(), "private") {
					t.Fatalf("got %q %v, wire %s", id, err, wire.String())
				}
			})
		})
	}
	for _, tc := range []struct {
		name, strictID string
		want           error
	}{
		{"automatic keeps shorter window", "", resumeBusy},
		{"deadline during last wait", "private", context.DeadlineExceeded},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var wire bufferWriteCloser
				var frames []codexRPCMessage
				for i := range 3 {
					frames = append(frames, codexRPCMessage{ID: codexIntPtr(2*i + 1), Result: read}, codexRPCMessage{ID: codexIntPtr(2*i + 2), Error: busy})
				}
				ctx, cancel := context.WithTimeout(t.Context(), time.Second)
				defer cancel()
				_, err := f.resumeRunnerThread(ctx, unitCodexClient(&wire, frames...), "private", runnerTurn{strictID: tc.strictID})
				if err != tc.want || strings.Count(wire.String(), "thread/read") != 3 {
					t.Fatalf("got %v, wire %s", err, wire.String())
				}
			})
		})
	}
	for _, raw := range []string{`{}`, `{"thread":{"id":"private","cwd":"relative"}}`} {
		client := unitCodexClient(&bufferWriteCloser{}, codexRPCMessage{ID: codexIntPtr(1), Result: json.RawMessage(raw)})
		if _, err := f.runnerResumeParams(t.Context(), client, "private"); !errors.Is(err, errRunnerResumeStrictFailed) {
			t.Fatal(err)
		}
	}
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		time.AfterFunc(time.Millisecond, cancel)
		c := unitCodexClient(&bufferWriteCloser{}, codexRPCMessage{ID: codexIntPtr(1), Error: loading})
		if _, err := f.resumeRunnerThread(ctx, c, "private", runnerTurn{}); err != context.Canceled {
			t.Fatalf("cancel during backoff: %v", err)
		}
	})
	stderr := captureDocFragmentStderr(t, func() {
		w := runnerWorker{binding: runnerBinding{Channel: "codex"}}
		w.logError("execute", "private", "RESUME_FAILED", classifyCodexResume(busy, false))
	})
	if !strings.Contains(stderr, "reason=ACTIVE_WRITER") || strings.Contains(stderr, "private") {
		t.Fatal(stderr)
	}
}

func TestCrossPlatformCoverageRunnerSessionFailureBoundaries(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	f := &execForwarder{argv: []string{"unused-agent"}, sessions: newConvSessions(""), workDir: dir}
	w := runnerWorker{fwd: f}
	if _, _, err := w.forwardTurn(canceledCtx(), "chat", "", runnerClaimedTask{}, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled turn: %v", err)
	}
	strict := context.WithValue(ctx, runnerTurnKey{}, runnerTurn{strictID: "saved"})
	if _, err := f.forward(context.WithValue(canceledCtx(), runnerTurnKey{}, runnerTurn{}), "chat", "task"); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled command: %v", err)
	}
	pi := newPiForwarder("", nil, 0, connectAgentOptions{}, "").(*piForwarder)
	pi.sessions, pi.sessionDir = newConvSessions(""), dir
	if _, err := pi.forwardStream(strict, "chat", "task", nil); !errors.Is(err, errRunnerResumeStrictFailed) {
		t.Fatalf("missing Pi session file: %v", err)
	}

	// A normal retry must surface a backend failure from the second invocation.
	f.argv = []string{writeShellExecutable(t, dir, "retry", `if test -f tried; then echo 'API Error: offline'; else touch tried; echo 'session not found'; fi; exit 1`)}
	if _, err := f.forward(context.WithValue(ctx, runnerTurnKey{}, runnerTurn{}), "chat", "task"); !errors.Is(err, errRunnerBackend) {
		t.Fatalf("retry after missing session: %v", err)
	}

	f.streamArgv = []string{writeShellExecutable(t, dir, "stream", `echo "$STREAM_EVENT"`)}
	f.parser = "cc"
	f.env = []string{`STREAM_EVENT={"type":"result","result":"API Error: offline"}`}
	if _, err := f.forwardStream(strict, "chat", "task", func(string) {}); !errors.Is(err, errRunnerBackend) {
		t.Fatalf("streaming backend failure: %v", err)
	}
	f.env = []string{`STREAM_EVENT={"type":"stream_event","event":{"type":"content_block_delta","delta":{"type":"text_delta","text":"reply"}}}`}
	f.sessions.m["chat"] = "saved"
	w.issued = map[string]string{"saved": "1"}
	if _, _, err := w.forwardTurn(ctx, "chat", "saved", runnerClaimedTask{ResumeStrict: true}, func(agentProgress) { f.sessions.reset("chat") }); !errors.Is(err, errRunnerResumeStrictFailed) {
		t.Fatalf("successful reply from a changed session: %v", err)
	}
	f.sessions.m["chat"] = "--invalid"
	if reply, id, err := w.forwardTurn(ctx, "chat", "", runnerClaimedTask{}, func(agentProgress) {}); err != nil || reply == "" || id != "" || w.issued["--invalid"] != "" {
		t.Fatalf("invalid native ID: reply=%q id=%q err=%v", reply, id, err)
	}
}

func TestCrossPlatformCoverageRunnerReceiptStorageFailures(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("DWS_CONFIG_DIR", dir)
	bridge := &fakeRunnerBridge{}
	w := runnerWorker{binding: runnerBinding{BindingID: "b"}, client: bridge}
	task := runnerClaimedTask{TaskID: "t", AssignmentID: "a"}
	req := runnerCompleteRequest{BindingID: "b", TaskID: "t", AssignmentID: "a", Status: "completed"}
	path := w.completionPath(req)
	if err := os.MkdirAll(filepath.Dir(w.completionDir()), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(w.completionDir(), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	w.startCompletionReplay(t.Context())
	w.wg.Wait()
	w.completeTask(task, "completed", "delivered despite storage failure", "", "", runnerCompleteMeta{})
	if len(bridge.completions) != 1 || bridge.completions[0].OutputText != "delivered despite storage failure" {
		t.Fatal("failed to deliver live result")
	}
	if err := os.Remove(w.completionDir()); err != nil {
		t.Fatal(err)
	}
	if err := writeEmployeeJSON(path, req); err != nil {
		t.Fatal(err)
	}

	w.startCompletionReplay(canceledCtx())
	w.wg.Wait()
	w.replayCompletion(canceledCtx(), path)
	w.replayCompletion(t.Context(), path+".missing")
	bad := path + ".bad.json"
	if err := writeEmployeeJSON(bad, req); err != nil {
		t.Fatal(err)
	}
	w.replayCompletion(t.Context(), bad)
	if len(bridge.completions) != 1 {
		t.Fatal("cancelled, missing or misnamed receipt delivered")
	}

	// A conflicting destination prevents quarantine. Retain the rejected receipt.
	if err := os.Mkdir(path+".rejected", 0o700); err != nil {
		t.Fatal(err)
	}
	bridge.completeErr = &runnerRPCError{Code: runnerErrTaskConflict}
	w.replayCompletion(t.Context(), path)
	if _, err := os.Stat(path); err != nil || len(bridge.completions) != 2 {
		t.Fatalf("rejected receipt lost: %v", err)
	}
}

func TestCrossPlatformCoverageRunnerReceiptFilesystemErrors(t *testing.T) {
	t.Run("replay reports unreadable directory", func(t *testing.T) {
		// A NUL is an invalid path on every platform, even when running as root.
		testseam.Swap(t, &runnerConfigDir, func() string { return "invalid\x00path" })
		bridge := &fakeRunnerBridge{}
		w := runnerWorker{client: bridge}
		stderr := captureDocFragmentStderr(t, func() {
			w.startCompletionReplay(t.Context())
			w.wg.Wait()
		})
		if stderr != "[runner] unable to read pending completions\n" || len(bridge.completions) != 0 {
			t.Fatalf("replay: stderr=%q, completions=%d", stderr, len(bridge.completions))
		}
	})

	t.Run("cleanup failure does not resend acknowledged receipt", func(t *testing.T) {
		// Removing a non-empty directory fails on both Unix and Windows.
		path := t.TempDir()
		if err := os.WriteFile(filepath.Join(path, "child"), nil, 0o600); err != nil {
			t.Fatal(err)
		}
		bridge := &fakeRunnerBridge{}
		w := runnerWorker{client: bridge}
		req := runnerCompleteRequest{TaskID: "t", AssignmentID: "a", Status: "completed"}
		stderr := captureDocFragmentStderr(t, func() {
			w.deliverCompletion(t.Context(), path, req, 2)
		})
		if stderr != "[runner] unable to remove acknowledged completion\n" || len(bridge.completions) != 1 {
			t.Fatalf("delivery: stderr=%q, completions=%d", stderr, len(bridge.completions))
		}
	})
}

func TestCrossPlatformCoverageRunnerCancelsRetry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		bridge := &fakeRunnerBridge{completeErr: errors.New("offline")}
		w := runnerWorker{client: bridge}
		done := make(chan struct{})
		go func() { defer close(done); w.deliverCompletion(ctx, "", runnerCompleteRequest{}, 3) }()
		synctest.Wait()
		cancel()
		<-done
		if len(bridge.completions) != 1 {
			t.Fatalf("shutdown sent %d attempts", len(bridge.completions))
		}
	})
}

func TestCrossPlatformCoverageRunnerOrcaNaturalFollowUpAfterBlankReply(t *testing.T) {
	o := newFakeOrca(t, "runner blank_tail")
	for _, prompt := range []string{"有多少 bots？", "分别叫什么？"} {
		f := o.forwarder(connectAgentOptions{Memory: true}, 0)
		f.localRunner = true
		reply, err := f.forward(t.Context(), "dm", prompt)
		if err != nil || reply != "mine" || !strings.Contains(o.log(), "--text "+prompt+" --json") {
			t.Fatalf("reply %q err %v, calls %s", reply, err, o.log())
		}
	}
	if o.count("agent send") != 2 || o.count("agent launch") != 1 || o.count("agent read") != 4 {
		t.Fatal(o.log())
	}
}

func TestCrossPlatformCoverageRunnerReadyHint(t *testing.T) {
	hint := runnerReadyHint("办公电脑")
	if !strings.Contains(hint, "办公电脑") || !strings.Contains(hint, "小钉单聊") || strings.ContainsAny(hint, "\n") {
		t.Fatal(hint)
	}
	for _, extra := range []string{"引用", "1+2", "解绑", "节点", "binding", "换电脑"} {
		if strings.Contains(hint, extra) {
			t.Fatal(hint)
		}
	}
	for _, invalid := range []string{"", "name\nother", "name\x1b"} {
		if runnerReadyHint(invalid) != "" {
			t.Fatal("unsafe hint")
		}
	}
}

func TestCrossPlatformCoverageRunnerOrcaShortenedToolOnFirstTurn(t *testing.T) {
	var h orcaHistory
	if err := json.Unmarshal([]byte(`{"limited":true,"entries":[
		{"kind":"message","role":"user","text":"清单里有什么？"},
		{"kind":"message","role":"assistant","text":"我查看一下。"},
		{"kind":"tool","name":"shell","shortened":true},
		{"kind":"message","role":"assistant","text":"小满、清风、明月"}
	]}`), &h); err != nil {
		t.Fatal(err)
	}
	prompt := h.Entries[0].Text
	if got := h.newTurn(nil, prompt); !slices.Equal(got, h.Entries[1:]) {
		t.Error("lost the complete answer after a shortened tool result")
	}
	if h.newTurn(nil, "别的任务") != nil || h.newTurn([]orcaEntry{}, prompt) != nil || h.newTurn(h.Entries[1:2], prompt) != nil {
		t.Error("accepted an unconfirmed turn")
	}
	for _, mutate := range []func(*orcaHistory){
		func(h *orcaHistory) { h.Entries[2].Shortened = false },
		func(h *orcaHistory) { h.Entries[0].Shortened = true },
		func(h *orcaHistory) { h.Entries[3].Shortened = true },
		func(h *orcaHistory) { h.Entries = append(h.Entries, h.Entries[0]) },
		func(h *orcaHistory) {
			h.Entries = append(h.Entries, make([]orcaEntry, orcaReadLimit-len(h.Entries))...)
		},
	} {
		other := orcaHistory{Limited: true, Entries: slices.Clone(h.Entries)}
		mutate(&other)
		if other.newTurn(nil, prompt) != nil {
			t.Error("accepted incomplete or ambiguous history")
		}
	}
}

func TestCrossPlatformCoverageRunnerOrcaDashPrefixedPromptMatch(t *testing.T) {
	prompt := "- 检查待办\n- 汇总进度"
	sent := orcaSentPrompt(prompt)
	if sent != "\n"+prompt {
		t.Fatalf("unexpected sent prompt: %q", sent)
	}
	for _, stored := range []string{prompt, sent} {
		h := orcaHistory{Entries: []orcaEntry{
			{Kind: "message", Role: "user", Text: stored},
			{Kind: "message", Role: "assistant", Text: "已核对"},
		}}
		if got := h.newTurn(nil, prompt); !slices.Equal(got, h.Entries[1:]) {
			t.Fatalf("newTurn missed dash-prefixed prompt stored as %q", stored)
		}
		limited := orcaHistory{Limited: true, Entries: []orcaEntry{
			{Kind: "message", Role: "user", Text: stored},
			{Kind: "tool", Name: "shell", Shortened: true},
			{Kind: "message", Role: "assistant", Text: "已核对"},
		}}
		if got := limited.newTurn(nil, prompt); !slices.Equal(got, limited.Entries[1:]) {
			t.Fatalf("freshToolTurn missed dash-prefixed prompt stored as %q", stored)
		}
	}
}

func TestCrossPlatformCoverageRunnerStartTaskWithRetry(t *testing.T) {
	testseam.Swap(t, &runnerStartRetryBackoff, time.Millisecond)

	t.Run("retries transient transport errors and succeeds", func(t *testing.T) {
		attempts := 0
		bridge := &fakeRunnerBridge{
			startFn: func(req runnerStartRequest) (runnerStartData, error) {
				attempts++
				if attempts < 3 {
					return runnerStartData{}, errors.New("dial tcp: i/o timeout")
				}
				return runnerStartData{TaskID: "t1", State: "running"}, nil
			},
		}
		w := &runnerWorker{client: bridge}
		req := runnerStartRequest{BindingID: "b1", TaskID: "t1", AssignmentID: "a1"}
		resp, err := w.startTaskWithRetry(t.Context(), &req)
		if err != nil || resp.State != "running" || attempts != 3 {
			t.Fatalf("resp=%+v err=%v attempts=%d", resp, err, attempts)
		}
	})

	t.Run("exhausts transient retries and returns last error", func(t *testing.T) {
		bridge := &fakeRunnerBridge{startErr: errors.New("connection reset by peer")}
		w := &runnerWorker{client: bridge}
		req := runnerStartRequest{BindingID: "b1", TaskID: "t2", AssignmentID: "a2"}
		if _, err := w.startTaskWithRetry(t.Context(), &req); err == nil || len(bridge.starts) != runnerStartMaxAttempts {
			t.Fatalf("err=%v starts=%d", err, len(bridge.starts))
		}
	})

	t.Run("does not retry business or terminal rpc errors", func(t *testing.T) {
		for _, code := range []string{runnerErrTaskConflict, runnerErrRunnerRevoked, runnerErrInvalidArgument} {
			bridge := &fakeRunnerBridge{startErr: &runnerRPCError{Code: code}}
			w := &runnerWorker{client: bridge}
			req := runnerStartRequest{BindingID: "b1", TaskID: "t3", AssignmentID: "a3"}
			if _, err := w.startTaskWithRetry(t.Context(), &req); err == nil || len(bridge.starts) != 1 {
				t.Fatalf("code=%s err=%v starts=%d", code, err, len(bridge.starts))
			}
		}
		if isRunnerStartRetryableErr(nil) || isRunnerStartRetryableErr(context.Canceled) {
			t.Fatal("nil and context.Canceled must not be retryable")
		}
	})

	t.Run("strips unsupported operations field before retry", func(t *testing.T) {
		bridge := &fakeRunnerBridge{
			startFn: func(req runnerStartRequest) (runnerStartData, error) {
				if len(req.Operations) > 0 {
					return runnerStartData{}, errors.New("unknown field \"operations\"")
				}
				return runnerStartData{TaskID: "t4", State: "running"}, nil
			},
		}
		w := &runnerWorker{client: bridge}
		req := runnerStartRequest{BindingID: "b1", TaskID: "t4", AssignmentID: "a4", Operations: []string{runnerOpELTaskV1}}
		resp, err := w.startTaskWithRetry(t.Context(), &req)
		if err != nil || resp.State != "running" || len(req.Operations) != 0 || len(bridge.starts) != 2 {
			t.Fatalf("resp=%+v err=%v ops=%v starts=%d", resp, err, req.Operations, len(bridge.starts))
		}
	})

	t.Run("cancels promptly during retry backoff", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			testseam.Swap(t, &runnerStartRetryBackoff, time.Second)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			bridge := &fakeRunnerBridge{startErr: errors.New("temporary network flap")}
			w := &runnerWorker{client: bridge}
			req := runnerStartRequest{BindingID: "b1", TaskID: "t5", AssignmentID: "a5"}
			done := make(chan error, 1)
			go func() {
				_, err := w.startTaskWithRetry(ctx, &req)
				done <- err
			}()
			synctest.Wait()
			cancel()
			err := <-done
			if !errors.Is(err, context.Canceled) || len(bridge.starts) != 1 {
				t.Fatalf("err=%v starts=%d", err, len(bridge.starts))
			}
		})
	})
}

func TestCrossPlatformCoverageRunnerWorkerPassesDeviceStreamSourceID(t *testing.T) {
	bridge := &fakeRunnerBridge{}
	testseam.Swap(t, &runnerNewBridgeClient, func() runnerBridgeClient { return bridge })
	testseam.Swap(t, &runnerNewForwarder, func(context.Context, runnerBinding) (forwarder, error) {
		return &fakeRunnerProgressForwarder{}, nil
	})

	runOnce := func(binding runnerBinding) string {
		t.Helper()
		var gotSourceID string
		ctx, cancel := context.WithCancel(t.Context())
		testseam.Swap(t, &internalPersonalEventConsumer, func(c context.Context, eventKey string, cb InternalPersonalEventCallbacks) error {
			if eventKey != personal.EventXiaodingTaskAvailable {
				t.Errorf("unexpected eventKey %q", eventKey)
			}
			gotSourceID = cb.SourceID
			cancel()
			<-c.Done()
			return nil
		})
		if err := runRunnerWorker(ctx, binding); err != nil {
			t.Fatalf("runRunnerWorker(%s) error = %v", binding.BindingID, err)
		}
		return gotSourceID
	}

	srcA1 := runOnce(runnerBinding{BindingID: "lr-a1", DeviceID: "dev-machine-a", Name: "MacA-Codex", Channel: "codex"})
	srcA2 := runOnce(runnerBinding{BindingID: "lr-a2", DeviceID: "dev-machine-a", Name: "MacA-Orca", Channel: "orca"})
	srcB := runOnce(runnerBinding{BindingID: "lr-b1", DeviceID: "dev-machine-b", Name: "MacB-Codex", Channel: "codex"})
	srcEmpty := runOnce(runnerBinding{BindingID: "lr-legacy", DeviceID: "", Name: "Legacy", Channel: "codex"})

	if srcA1 == "" || srcA1 != runnerPersonalStreamSourceID("dev-machine-a") {
		t.Fatalf("srcA1 = %q, want %q", srcA1, runnerPersonalStreamSourceID("dev-machine-a"))
	}
	if srcA1 != srcA2 {
		t.Fatalf("same-device runners must share sourceId: %q vs %q", srcA1, srcA2)
	}
	if srcB == "" || srcB == srcA1 {
		t.Fatalf("distinct devices must use distinct sourceIds: A=%q B=%q", srcA1, srcB)
	}
	if srcEmpty != "" {
		t.Fatalf("empty DeviceID should pass empty SourceID override, got %q", srcEmpty)
	}
}

func TestCrossPlatformCoverageRunnerCodexAutoReviewAndInheritedSandboxResume(t *testing.T) {
	dir := t.TempDir()
	const threadID = "01a2653c-d1c0-7073-a80a-1e6e238b3099"
	readResp, _ := json.Marshal(map[string]any{"thread": map[string]string{"id": threadID, "cwd": dir}})
	resumeResp, _ := json.Marshal(map[string]any{
		"thread":                map[string]string{"id": threadID},
		"cwd":                   dir,
		"runtimeWorkspaceRoots": []string{dir},
		"approvalPolicy":        "on-request",
		"approvalsReviewer":     "auto_review",
		"sandbox": map[string]any{
			"type":                "workspaceWrite",
			"writableRoots":       []string{"/tmp"},
			"networkAccess":       true,
			"excludeTmpdirEnvVar": false,
			"excludeSlashTmp":     false,
		},
	})
	f := &codexAppServerForwarder{
		bin:                   "codex",
		workDir:               dir,
		developerInstructions: runnerCodexDeveloperInstructions,
		initialPermissionMode: "auto-review",
		sessions:              newCodexThreadSessions(""),
	}
	startParams := f.threadParams("")
	if startParams["approvalPolicy"] != "on-request" || startParams["approvalsReviewer"] != "auto_review" || startParams["sandbox"] != "workspace-write" {
		t.Fatalf("unexpected startParams: %#v", startParams)
	}
	if _, hasConfig := startParams["config"]; hasConfig {
		t.Fatalf("startParams should inherit local sandbox_workspace_write config, got %#v", startParams["config"])
	}

	var wire bufferWriteCloser
	c := unitCodexClient(&wire,
		codexRPCMessage{ID: codexIntPtr(1), Result: readResp},
		codexRPCMessage{ID: codexIntPtr(2), Result: resumeResp},
	)
	resumed, err := f.resumeRunnerThread(t.Context(), c, threadID, runnerTurn{strictID: threadID})
	if err != nil || resumed != threadID {
		t.Fatalf("resumeRunnerThread() = (%q, %v), want (%q, nil)", resumed, err, threadID)
	}
	var resumeReq struct {
		Method string         `json:"method"`
		Params map[string]any `json:"params"`
	}
	for _, line := range strings.Split(strings.TrimSpace(wire.String()), "\n") {
		var req struct {
			Method string         `json:"method"`
			Params map[string]any `json:"params"`
		}
		if json.Unmarshal([]byte(line), &req) == nil && req.Method == "thread/resume" {
			resumeReq = req
		}
	}
	if resumeReq.Method != "thread/resume" {
		t.Fatalf("missing thread/resume request in %s", wire.String())
	}
	if resumeReq.Params["approvalsReviewer"] != "auto_review" || resumeReq.Params["approvalPolicy"] != "on-request" || resumeReq.Params["sandbox"] != "workspace-write" {
		t.Fatalf("unexpected resume params: %#v", resumeReq.Params)
	}
	if _, hasConfig := resumeReq.Params["config"]; hasConfig {
		t.Fatalf("resume must not hardcode sandbox_workspace_write override, got %#v", resumeReq.Params["config"])
	}

	// Escalation or reviewer drift on resume must still fail with PERMISSION_MISMATCH.
	driftedResp, _ := json.Marshal(map[string]any{
		"thread":                map[string]string{"id": threadID},
		"cwd":                   dir,
		"runtimeWorkspaceRoots": []string{dir},
		"approvalPolicy":        "on-request",
		"approvalsReviewer":     "user",
		"sandbox":               map[string]any{"type": "workspaceWrite", "networkAccess": true},
	})
	cDrift := unitCodexClient(&bufferWriteCloser{},
		codexRPCMessage{ID: codexIntPtr(1), Result: readResp},
		codexRPCMessage{ID: codexIntPtr(2), Result: driftedResp},
	)
	if _, err := f.resumeRunnerThread(t.Context(), cDrift, threadID, runnerTurn{strictID: threadID}); !errors.Is(err, resumePermissions) {
		t.Fatalf("expected resumePermissions on reviewer drift, got %v", err)
	}

	// Explicit bypass mode also inherits local sandbox_workspace_write symmetrically on resume.
	fBypass := &codexAppServerForwarder{
		bin:                   "codex",
		workDir:               dir,
		developerInstructions: runnerCodexDeveloperInstructions,
		initialPermissionMode: "bypass",
		sessions:              newCodexThreadSessions(""),
	}
	bypassResp, _ := json.Marshal(map[string]any{
		"thread":                map[string]string{"id": threadID},
		"cwd":                   dir,
		"runtimeWorkspaceRoots": []string{dir},
		"approvalPolicy":        "never",
		"approvalsReviewer":     "user",
		"sandbox": map[string]any{
			"type":                "workspaceWrite",
			"writableRoots":       []string{"/tmp"},
			"networkAccess":       true,
			"excludeTmpdirEnvVar": false,
			"excludeSlashTmp":     false,
		},
	})
	var bypassWire bufferWriteCloser
	cBypass := unitCodexClient(&bypassWire,
		codexRPCMessage{ID: codexIntPtr(1), Result: readResp},
		codexRPCMessage{ID: codexIntPtr(2), Result: bypassResp},
	)
	if got, err := fBypass.resumeRunnerThread(t.Context(), cBypass, threadID, runnerTurn{strictID: threadID}); err != nil || got != threadID {
		t.Fatalf("bypass resumeRunnerThread() = (%q, %v), want (%q, nil)", got, err, threadID)
	}
	if strings.Contains(bypassWire.String(), "sandbox_workspace_write") {
		t.Fatalf("bypass resume must not hardcode sandbox_workspace_write override: %s", bypassWire.String())
	}

	// Default ask and legacy bindings must keep strict resume sandbox restrictions and
	// reject permissive local config (e.g., networkAccess=true or extra writableRoots).
	for _, mode := range []string{"ask", ""} {
		fStrict := &codexAppServerForwarder{
			bin:                   "codex",
			workDir:               dir,
			developerInstructions: runnerCodexDeveloperInstructions,
			initialPermissionMode: mode,
			sessions:              newCodexThreadSessions(""),
		}
		wantReviewer := "user"
		if mode == "" {
			wantReviewer = "auto_review"
		}
		permissiveResp, _ := json.Marshal(map[string]any{
			"thread":                map[string]string{"id": threadID},
			"cwd":                   dir,
			"runtimeWorkspaceRoots": []string{dir},
			"approvalPolicy":        "on-request",
			"approvalsReviewer":     wantReviewer,
			"sandbox": map[string]any{
				"type":                "workspaceWrite",
				"writableRoots":       []string{"/tmp"},
				"networkAccess":       true,
				"excludeTmpdirEnvVar": false,
				"excludeSlashTmp":     false,
			},
		})
		var strictWire bufferWriteCloser
		cStrict := unitCodexClient(&strictWire,
			codexRPCMessage{ID: codexIntPtr(1), Result: readResp},
			codexRPCMessage{ID: codexIntPtr(2), Result: permissiveResp},
		)
		if _, err := fStrict.resumeRunnerThread(t.Context(), cStrict, threadID, runnerTurn{strictID: threadID}); !errors.Is(err, resumePermissions) {
			t.Fatalf("mode %q must reject permissive resume sandbox, got %v", mode, err)
		}
		if !strings.Contains(strictWire.String(), `"network_access":false`) {
			t.Fatalf("mode %q must send strict sandbox_workspace_write on resume: %s", mode, strictWire.String())
		}
	}
}
