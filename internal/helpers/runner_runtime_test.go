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
	"path/filepath"
	"runtime"
	"slices"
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
	eventResp     runnerEventData
	eventErr      error
	eventFn       func(runnerEventRequest) (runnerEventData, error)
	completeErr   error
	completeFn    func(runnerCompleteRequest) (runnerCompleteData, error)
	unregisterErr error
	events        []runnerEventRequest
	completions   []runnerCompleteRequest
	unregisters   []runnerUnregisterRequest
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
func (f *fakeRunnerBridge) Start(_ context.Context, _ runnerStartRequest) (runnerStartData, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.startResp, f.startErr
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

func TestCrossPlatformCoverageRunnerWorkerLifecycleAndProgress(t *testing.T) {
	t.Setenv("DWS_CONFIG_DIR", t.TempDir())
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
	bridge.registerErr = errors.New("reg err")
	if err := runRunnerWorker(context.Background(), runnerBinding{BindingID: "b"}); err == nil {
		t.Fatal("expected register error")
	}
	bridge.registerErr = nil
	testseam.Swap(t, &internalPersonalEventConsumer, nil)
	if err := runRunnerWorker(context.Background(), runnerBinding{BindingID: "b"}); err == nil {
		t.Fatal("expected nil consumer error")
	}
	// Ready timeout.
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
	// Consumer exits cleanly/with error before ready and after ready.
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
	w := runnerWorker{binding: runnerBinding{BindingID: "binding"}, client: bridge, fwd: &fakeRunnerProgressForwarder{fn: func(ctx context.Context, _, _ string, _ func(agentProgress)) (string, error) {
		return backendReply(ctx, "API Error: test")
	}}}
	w.executeTask(context.Background(), runnerClaimedTask{TaskID: "task", AssignmentID: "assignment"})
	if len(bridge.completions) != 1 || bridge.completions[0].Status != "failed" || bridge.completions[0].ErrorCode != "AGENT_BACKEND_ERROR" || bridge.completions[0].OutputText != "" {
		t.Fatalf("unexpected completion: %+v", bridge.completions)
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
	if comp3.Status != "failed" || comp3.ErrorCode != "RESUME_FAILED" {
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
	if bytes.Contains(mismatchWrites.Bytes(), []byte(`"method":"turn/start"`)) || !bytes.Contains(mismatchWrites.Bytes(), []byte(`"method":"thread/resume"`)) || comp7.Status != "failed" || comp7.ErrorCode != "RESUME_FAILED" {
		t.Fatalf("strict mismatch completion = %+v, want RESUME_FAILED", comp7)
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
					f = &qoderStreamForwarder{name: channel, sessions: newConvSessions(path)}
				}
				return &runnerWorker{fwd: f}
			}
			w := newWorker()
			s := runnerSessions(w.fwd, "chat")
			if channel == "qoder" || channel == "qoderwork" {
				if _, err := w.prepareRunnerResumeSession(s, "id", true); !errors.Is(err, errRunnerResumeStrictFailed) || s.currentID() != "" {
					t.Fatal("unexpected strict resume support")
				}
				return
			}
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
			saveConvSessionMap(path, s.ids)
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
