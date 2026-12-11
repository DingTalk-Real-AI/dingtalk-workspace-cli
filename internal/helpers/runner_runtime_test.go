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
	"sync"
	"testing"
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
	_ = os.WriteFile(filepath.Join(binDir, "codex"), []byte("#!/bin/sh\n"), 0o755)
	t.Setenv("PATH", binDir)
	if fwd, err := runnerNewForwarder(context.Background(), runnerBinding{Channel: "codex", Options: connectAgentOptions{CodexInitialPermissionMode: "ask"}}); err != nil || fwd == nil {
		t.Fatalf("codex forwarder = (%v, %v)", fwd, err)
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
		cb.OnTransport(transport.StatusSource{Observed: true, State: "connected", ReconnectCount: 1})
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

func TestCrossPlatformCoverageRunnerWorkerErrorAndEdgeBranches(t *testing.T) {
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

func canceledCtx() context.Context {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	return ctx
}

func TestCrossPlatformCoverageRunnerWorkerCancelAndRevoked(t *testing.T) {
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
	const threadID = "01a2653c-d1c0-7073-a80a-1e6e238b3067"
	settings := codexPermissionFixture(t)
	readResp := codexPermissionReadFixture(t, threadID, settings)
	resumeResp := codexPermissionResumeFixture(t, threadID, settings)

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
	if got := runnerForwarderSessionID(codexFwd, "conv-1"); got != threadID {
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

	// Exercise all forwarder session adapter helpers (codex/exec/pi/opencode nil & populated).
	if got := runnerForwarderSessionID(&codexAppServerForwarder{}, "c"); got != "" {
		t.Fatalf("nil codex sessions = %q", got)
	}
	if _, err := prepareRunnerResumeSession(&codexAppServerForwarder{}, "c", "s1", true); !errors.Is(err, errRunnerResumeStrictFailed) {
		t.Fatalf("nil codex strict = %v", err)
	}
	if restore, err := prepareRunnerResumeSession(&codexAppServerForwarder{}, "c", "s1", false); err != nil || restore != nil {
		t.Fatalf("nil codex non-strict = (restore!=nil:%v, %v)", restore != nil, err)
	}

	execFwd := &execForwarder{sessions: newConvSessions("")}
	restoreExec, err := prepareRunnerResumeSession(execFwd, "c1", "sid-1", true)
	if err != nil || runnerForwarderSessionID(execFwd, "c1") != "sid-1" {
		t.Fatalf("exec bind = (%q, %v)", runnerForwarderSessionID(execFwd, "c1"), err)
	}
	restoreExec2, err := prepareRunnerResumeSession(execFwd, "c1", "sid-2", true)
	if err != nil || runnerForwarderSessionID(execFwd, "c1") != "sid-2" {
		t.Fatalf("exec rebind = (%q, %v)", runnerForwarderSessionID(execFwd, "c1"), err)
	}
	restoreExec2()
	if runnerForwarderSessionID(execFwd, "c1") != "sid-1" {
		t.Fatalf("exec restore prev failed: %q", runnerForwarderSessionID(execFwd, "c1"))
	}
	restoreExec()
	if runnerForwarderSessionID(execFwd, "c1") != "" {
		t.Fatalf("exec restore delete failed: %q", runnerForwarderSessionID(execFwd, "c1"))
	}
	if _, err := prepareRunnerResumeSession(&execForwarder{}, "c1", "sid-1", true); !errors.Is(err, errRunnerResumeStrictFailed) {
		t.Fatalf("nil exec strict = %v", err)
	}
	if restore, err := prepareRunnerResumeSession(&execForwarder{}, "c1", "sid-1", false); err != nil || restore != nil {
		t.Fatalf("nil exec non-strict = (restore!=nil:%v, %v)", restore != nil, err)
	}
	if got := runnerForwarderSessionID(&execForwarder{}, "c1"); got != "" {
		t.Fatalf("nil exec peek = %q", got)
	}

	piFwd := &piForwarder{sessions: newConvSessions("")}
	restorePi, err := prepareRunnerResumeSession(piFwd, "p1", "pi-sid", true)
	if err != nil || runnerForwarderSessionID(piFwd, "p1") != "pi-sid" {
		t.Fatalf("pi bind = (%q, %v)", runnerForwarderSessionID(piFwd, "p1"), err)
	}
	restorePi()

	ocFwd := &opencodeForwarder{sessions: newOpencodeSessions("")}
	restoreOC, err := prepareRunnerResumeSession(ocFwd, "o1", "oc-sid", true)
	if err != nil || runnerForwarderSessionID(ocFwd, "o1") != "oc-sid" {
		t.Fatalf("opencode bind = (%q, %v)", runnerForwarderSessionID(ocFwd, "o1"), err)
	}
	restoreOC()
	if runnerForwarderSessionID(&opencodeForwarder{}, "o1") != "" {
		t.Fatal("nil opencode peek non-empty")
	}
	if _, err := prepareRunnerResumeSession(&opencodeForwarder{}, "o1", "oc-sid", true); !errors.Is(err, errRunnerResumeStrictFailed) {
		t.Fatalf("nil opencode strict = %v", err)
	}
	if restore, err := prepareRunnerResumeSession(&opencodeForwarder{}, "o1", "oc-sid", false); err != nil || restore != nil {
		t.Fatalf("nil opencode non-strict = (restore!=nil:%v, %v)", restore != nil, err)
	}

	// Simulate strict mismatch after execution (e.g. a forwarder silently created a different thread).
	w.fwd = &codexAppServerForwarder{
		bin: "codex", workDir: settings.Cwd, sessions: newCodexThreadSessions(""),
	}
	cMismatch := unitCodexClient(&bufferWriteCloser{},
		codexRPCMessage{ID: codexIntPtr(1), Result: json.RawMessage(`{}`)},
		codexRPCMessage{ID: codexIntPtr(2), Error: &codexRPCError{Message: "missing"}},
		codexRPCMessage{ID: codexIntPtr(3), Result: json.RawMessage(`{"thread":{"id":"different-thread"}}`)},
		codexRPCMessage{Method: "turn/completed", Params: json.RawMessage(`{"threadId":"different-thread","turn":{"status":"completed","items":[{"type":"agentMessage","text":"new"}]}}`)},
	)
	testseam.Swap(t, &codexNewAppServerClient, func(context.Context, string, []string, string) (*codexAppServerClient, error) { return cMismatch, nil })
	w.executeTask(context.Background(), runnerClaimedTask{
		TaskID: "t7", AssignmentID: "a7", SessionKey: "conv-m",
		Instruction: "strict", ResumeSessionID: "wanted-thread", ResumeStrict: true,
	})
	comp7 := <-bridge.completeCh
	if comp7.Status != "failed" || comp7.ErrorCode != "RESUME_FAILED" {
		t.Fatalf("strict mismatch completion = %+v, want RESUME_FAILED", comp7)
	}
}
