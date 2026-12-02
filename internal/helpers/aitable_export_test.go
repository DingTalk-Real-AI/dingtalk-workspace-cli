// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package helpers

import (
	"bytes"
	"context"
	"errors"
	"io"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/testseam"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/pkg/edition"
	"github.com/spf13/cobra"
)

type aitableExportCall struct {
	productID string
	toolName  string
	args      map[string]any
	deadline  time.Time
	hasDeadln bool
}

type aitableExportCaller struct {
	calls     []aitableExportCall
	steps     []aitableExportStep
	dryRun    bool
	alignedTo []time.Time
}

type aitableExportStep struct {
	text string
	err  error
}

type aitableExportDeadlineCaller struct {
	root     *aitableExportCaller
	deadline time.Time
	hasDL    bool
}

func (c *aitableExportCaller) WithCallDeadline(ctx context.Context) edition.ToolCaller {
	dl, ok := ctx.Deadline()
	c.alignedTo = append(c.alignedTo, dl)
	return &aitableExportDeadlineCaller{root: c, deadline: dl, hasDL: ok}
}

func (c *aitableExportDeadlineCaller) CallTool(ctx context.Context, productID, toolName string, args map[string]any) (*edition.ToolResult, error) {
	return c.root.callWithMeta(ctx, productID, toolName, args, c.deadline, c.hasDL)
}

func (c *aitableExportDeadlineCaller) Format() string { return c.root.Format() }
func (c *aitableExportDeadlineCaller) DryRun() bool   { return c.root.DryRun() }
func (c *aitableExportDeadlineCaller) Fields() string { return "" }
func (c *aitableExportDeadlineCaller) JQ() string     { return "" }

func (c *aitableExportCaller) CallTool(ctx context.Context, productID, toolName string, args map[string]any) (*edition.ToolResult, error) {
	dl, ok := ctx.Deadline()
	return c.callWithMeta(ctx, productID, toolName, args, dl, ok)
}

func (c *aitableExportCaller) callWithMeta(_ context.Context, productID, toolName string, args map[string]any, dl time.Time, hasDL bool) (*edition.ToolResult, error) {
	copied := make(map[string]any, len(args))
	for k, v := range args {
		copied[k] = v
	}
	idx := len(c.calls)
	c.calls = append(c.calls, aitableExportCall{
		productID: productID, toolName: toolName, args: copied,
		deadline: dl, hasDeadln: hasDL,
	})
	if idx < len(c.steps) {
		step := c.steps[idx]
		if step.err != nil {
			return nil, step.err
		}
		return &edition.ToolResult{Content: []edition.ContentBlock{{Type: "text", Text: step.text}}}, nil
	}
	return &edition.ToolResult{Content: []edition.ContentBlock{{Type: "text", Text: `{}`}}}, nil
}

func (*aitableExportCaller) Format() string { return "json" }
func (c *aitableExportCaller) DryRun() bool { return c.dryRun }
func (*aitableExportCaller) Fields() string { return "" }
func (*aitableExportCaller) JQ() string     { return "" }

func runAitableExportCommand(t *testing.T, args ...string) (*aitableExportCaller, error) {
	t.Helper()
	return runAitableExportCommandWithCaller(t, &aitableExportCaller{}, io.Discard, args...)
}

func runAitableExportCommandWithCaller(t *testing.T, caller *aitableExportCaller, out io.Writer, args ...string) (*aitableExportCaller, error) {
	t.Helper()
	previousDeps := deps
	t.Cleanup(func() { deps = previousDeps })

	InitDeps(caller)
	deps.Out.w = out

	cmd := newAitableCommand()
	cmd.PersistentFlags().String("format", "json", "output format")
	cmd.PersistentFlags().Int("timeout", 30, "timeout seconds")
	cmd.SilenceErrors = true
	cmd.SilenceUsage = true
	cmd.SetArgs(append([]string{"export", "data"}, args...))
	return caller, corecmd.ExecuteForTest(cmd)
}

func TestCrossPlatformCoverageAitableExportUsesDedicatedBusinessFormatWithJSONOutput(t *testing.T) {
	caller, err := runAitableExportCommand(t,
		"--base-id", "base-smoke",
		"--scope", "table",
		"--table-id", "table-smoke",
		"--export-format", "excel",
		"--format", "json",
	)
	if err != nil {
		t.Fatalf("aitable export data returned error: %v", err)
	}
	if len(caller.calls) != 1 {
		t.Fatalf("tool call count = %d, want 1", len(caller.calls))
	}
	call := caller.calls[0]
	if call.toolName != "export_data" {
		t.Fatalf("tool call = %s/%s, want export_data", call.productID, call.toolName)
	}
	want := map[string]any{
		"baseId":    "base-smoke",
		"scope":     "table",
		"format":    "excel",
		"tableId":   "table-smoke",
		"timeoutMs": AitableExportGatewaySafeTimeoutMS,
	}
	if !reflect.DeepEqual(call.args, want) {
		t.Fatalf("tool args = %#v, want %#v", call.args, want)
	}
	if len(caller.alignedTo) != 1 || !call.hasDeadln {
		t.Fatalf("expected deadline alignment on call, aligned=%v hasDeadln=%v", caller.alignedTo, call.hasDeadln)
	}
}

func TestCrossPlatformCoverageAitableExportNormalizesBusinessFormat(t *testing.T) {
	caller, err := runAitableExportCommand(t,
		"--base-id", "base-smoke",
		"--scope", "all",
		"--export-format", " EXCEL ",
	)
	if err != nil {
		t.Fatalf("aitable export data returned error: %v", err)
	}
	if len(caller.calls) != 1 {
		t.Fatalf("tool call count = %d, want 1", len(caller.calls))
	}
	if got := caller.calls[0].args["format"]; got != "excel" {
		t.Fatalf("tool format = %#v, want excel", got)
	}
}

func TestCrossPlatformCoverageAitableExportTaskPollingDoesNotRequireCreationFlags(t *testing.T) {
	caller, err := runAitableExportCommand(t,
		"--base-id", "base-smoke",
		"--task-id", "task-smoke",
		"--format", "json",
	)
	if err != nil {
		t.Fatalf("aitable export polling returned error: %v", err)
	}
	if len(caller.calls) != 1 {
		t.Fatalf("tool call count = %d, want 1", len(caller.calls))
	}
	want := map[string]any{
		"baseId":    "base-smoke",
		"taskId":    "task-smoke",
		"timeoutMs": AitableExportGatewaySafeTimeoutMS,
	}
	if !reflect.DeepEqual(caller.calls[0].args, want) {
		t.Fatalf("tool args = %#v, want %#v", caller.calls[0].args, want)
	}
}

func TestCrossPlatformCoverageAitableExportAcceptsLegacyBusinessFormat(t *testing.T) {
	caller, err := runAitableExportCommand(t,
		"--base-id", "base-smoke",
		"--scope", "all",
		"--format", "excel",
	)
	if err != nil {
		t.Fatalf("legacy aitable export returned error: %v", err)
	}
	if len(caller.calls) != 1 || caller.calls[0].args["format"] != "excel" {
		t.Fatalf("legacy tool calls = %#v, want one call with format=excel", caller.calls)
	}
}

func TestCrossPlatformCoverageAitableExportAutoPollsPendingWithTaskIDOnly(t *testing.T) {
	pendingResp := `{"status":"success","data":{"taskId":"task-123","status":"pending"}}`
	doneResp := `{"status":"success","data":{"taskId":"task-123","status":"success","fileName":"out.xlsx","downloadUrl":"https://example.com/out.xlsx"}}`
	caller := &aitableExportCaller{
		steps: []aitableExportStep{{text: pendingResp}, {text: doneResp}},
	}
	var out bytes.Buffer
	_, err := runAitableExportCommandWithCaller(t, caller, &out,
		"--base-id", "base-smoke",
		"--scope", "table",
		"--table-id", "table-smoke",
		"--export-format", "excel",
	)
	if err != nil {
		t.Fatalf("auto-poll failed: %v", err)
	}
	if len(caller.calls) != 2 {
		t.Fatalf("call count = %d, want 2", len(caller.calls))
	}
	wantPoll := map[string]any{
		"baseId":    "base-smoke",
		"taskId":    "task-123",
		"timeoutMs": AitableExportGatewaySafeTimeoutMS,
	}
	if !reflect.DeepEqual(caller.calls[1].args, wantPoll) {
		t.Fatalf("poll args = %#v, want %#v (must strip create flags)", caller.calls[1].args, wantPoll)
	}
	if !strings.Contains(out.String(), "https://example.com/out.xlsx") {
		t.Fatalf("output missing downloadUrl: %s", out.String())
	}
}

func TestCrossPlatformCoverageAitableExportStopsCleanlyWhenBudgetRunsOut(t *testing.T) {
	baseNow := time.Unix(1700000000, 0)
	now := baseNow
	testseam.Swap(t, &aitableExportNow, func() time.Time { return now })

	pendingResp := `{"status":"success","data":{"taskId":"task-budget","status":"pending"}}`
	caller := &aitableExportCaller{
		steps: []aitableExportStep{
			{text: pendingResp},
			{text: pendingResp},
		},
	}
	origResolve := deps
	_ = origResolve
	var out bytes.Buffer
	// Advance clock right after the first call so remaining drops to 1s (< 2s floor).
	previousDeps := deps
	t.Cleanup(func() { deps = previousDeps })
	InitDeps(&aitableExportClockCaller{inner: caller, onCall: func(n int) {
		if n == 1 {
			now = baseNow.Add(29 * time.Second)
		}
	}})
	deps.Out.w = &out

	cmd := newAitableCommand()
	cmd.PersistentFlags().String("format", "json", "output format")
	cmd.PersistentFlags().Int("timeout", 30, "timeout seconds")
	cmd.SetArgs([]string{"export", "data", "--base-id", "base-smoke", "--scope", "all", "--export-format", "excel"})
	if err := corecmd.ExecuteForTest(cmd); err != nil {
		t.Fatalf("expected clean pending return when budget runs out, got %v", err)
	}
	if len(caller.calls) != 1 {
		t.Fatalf("expected stop after 1 call when remaining < 2s, got %d", len(caller.calls))
	}
	if !strings.Contains(out.String(), "task-budget") {
		t.Fatalf("pending output missing taskId: %s", out.String())
	}
}

type aitableExportClockCaller struct {
	inner  *aitableExportCaller
	onCall func(callNum int)
}

func (c *aitableExportClockCaller) WithCallDeadline(ctx context.Context) edition.ToolCaller {
	aligned := c.inner.WithCallDeadline(ctx)
	return &aitableExportClockDeadlineCaller{inner: aligned, root: c}
}

func (c *aitableExportClockCaller) CallTool(ctx context.Context, productID, toolName string, args map[string]any) (*edition.ToolResult, error) {
	res, err := c.inner.CallTool(ctx, productID, toolName, args)
	c.onCall(len(c.inner.calls))
	return res, err
}

func (c *aitableExportClockCaller) Format() string { return c.inner.Format() }
func (c *aitableExportClockCaller) DryRun() bool   { return c.inner.DryRun() }
func (c *aitableExportClockCaller) Fields() string { return "" }
func (c *aitableExportClockCaller) JQ() string     { return "" }

type aitableExportClockDeadlineCaller struct {
	inner edition.ToolCaller
	root  *aitableExportClockCaller
}

func (c *aitableExportClockDeadlineCaller) CallTool(ctx context.Context, productID, toolName string, args map[string]any) (*edition.ToolResult, error) {
	res, err := c.inner.CallTool(ctx, productID, toolName, args)
	c.root.onCall(len(c.root.inner.calls))
	return res, err
}

func (c *aitableExportClockDeadlineCaller) Format() string { return c.inner.Format() }
func (c *aitableExportClockDeadlineCaller) DryRun() bool   { return c.inner.DryRun() }
func (c *aitableExportClockDeadlineCaller) Fields() string { return "" }
func (c *aitableExportClockDeadlineCaller) JQ() string     { return "" }

func TestCrossPlatformCoverageAitableExportPreservesPendingOnPollTimeoutAndFailsOnCreateError(t *testing.T) {
	pendingResp := `{"status":"success","data":{"taskId":"task-keep","status":"pending"}}`

	t.Run("poll deadline timeout with budget remaining fails", func(t *testing.T) {
		caller := &aitableExportCaller{
			steps: []aitableExportStep{
				{text: pendingResp},
				{err: context.DeadlineExceeded},
			},
		}
		var out bytes.Buffer
		_, err := runAitableExportCommandWithCaller(t, caller, &out,
			"--base-id", "base-smoke", "--scope", "all", "--export-format", "excel",
		)
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("expected poll timeout with cause preserved, got %v", err)
		}
		if out.Len() != 0 {
			t.Fatalf("unexpected pending output on poll failure: %s", out.String())
		}
	})

	t.Run("poll business error fails immediately", func(t *testing.T) {
		caller := &aitableExportCaller{
			steps: []aitableExportStep{
				{text: pendingResp},
				{err: errors.New("boom")},
			},
		}
		_, err := runAitableExportCommandWithCaller(t, caller, io.Discard,
			"--base-id", "base-smoke", "--scope", "all", "--export-format", "excel",
		)
		if err == nil || !strings.Contains(err.Error(), "boom") {
			t.Fatalf("expected poll error, got %v", err)
		}
	})

	t.Run("create error fails without retry", func(t *testing.T) {
		caller := &aitableExportCaller{
			steps: []aitableExportStep{{err: context.DeadlineExceeded}},
		}
		_, err := runAitableExportCommandWithCaller(t, caller, io.Discard,
			"--base-id", "base-smoke", "--scope", "all", "--export-format", "excel",
		)
		if err == nil {
			t.Fatal("expected create error")
		}
		if len(caller.calls) != 1 {
			t.Fatalf("create must not retry, calls=%d", len(caller.calls))
		}
	})

	t.Run("explicit timeout-ms stays single-shot and aligns deadline", func(t *testing.T) {
		caller := &aitableExportCaller{steps: []aitableExportStep{{text: pendingResp}}}
		var out bytes.Buffer
		_, err := runAitableExportCommandWithCaller(t, caller, &out,
			"--base-id", "base-smoke", "--scope", "all", "--export-format", "excel", "--timeout-ms", "25000",
		)
		if err != nil {
			t.Fatalf("explicit timeout-ms failed: %v", err)
		}
		if len(caller.calls) != 1 || caller.calls[0].args["timeoutMs"] != 25000 {
			t.Fatalf("calls = %#v", caller.calls)
		}

		errCaller := &aitableExportCaller{steps: []aitableExportStep{{err: errors.New("explicit err")}}}
		_, err = runAitableExportCommandWithCaller(t, errCaller, io.Discard,
			"--base-id", "base-smoke", "--scope", "all", "--export-format", "excel", "--timeout-ms", "250",
		)
		if err == nil || !strings.Contains(err.Error(), "explicit err") {
			t.Fatalf("expected explicit error, got %v", err)
		}
	})

	t.Run("dry-run previews timeoutMs without calling tool", func(t *testing.T) {
		caller := &aitableExportCaller{dryRun: true}
		var out bytes.Buffer
		_, err := runAitableExportCommandWithCaller(t, caller, &out,
			"--base-id", "base-smoke", "--scope", "all", "--export-format", "excel",
		)
		if err != nil {
			t.Fatalf("dry-run failed: %v", err)
		}
		if len(caller.calls) != 0 || !strings.Contains(out.String(), `"timeoutMs": 5000`) {
			t.Fatalf("dry-run calls=%d out=%s", len(caller.calls), out.String())
		}
	})
}

func TestCrossPlatformCoverageAitableExportPollErrorBudget(t *testing.T) {
	pendingResp := `{"status":"success","data":{"taskId":"task-keep","status":"pending"}}`
	businessResp := `{"success":false,"errorCode":"EXPORT_FAILED","message":"export failed"}`
	permissionErr := &CLIError{Code: CodeAuthPermission, Message: "export denied", Suggestion: "request access"}
	networkErr := &CLIError{Code: CodeNetworkTimeout, Message: "hop timed out", Suggestion: "retry later"}
	transportErr := errors.New("connection reset")
	for _, tc := range []struct {
		name        string
		firstAt     time.Duration
		secondAt    time.Duration
		step        aitableExportStep
		wantPending bool
		cancel      bool
	}{
		{"deadline with budget remaining", 0, 15 * time.Second, aitableExportStep{err: context.DeadlineExceeded}, false, false},
		{"network timeout with budget remaining", 0, 15 * time.Second, aitableExportStep{err: networkErr}, false, false},
		{"business failure at deadline", 50 * time.Second, 60 * time.Second, aitableExportStep{text: businessResp}, false, false},
		{"permission failure at deadline", 50 * time.Second, 60 * time.Second, aitableExportStep{err: permissionErr}, false, false},
		{"transport failure at deadline", 50 * time.Second, 60 * time.Second, aitableExportStep{err: transportErr}, false, false},
		{"business failure after deadline", 50 * time.Second, 61 * time.Second, aitableExportStep{text: businessResp}, false, false},
		{"classified failure wrapping deadline", 50 * time.Second, 60 * time.Second, aitableExportStep{err: &CLIError{Code: CodeMCPToolError, Message: "export failed", Cause: context.DeadlineExceeded}}, false, false},
		{"hop timeout processed after deadline", 0, 61 * time.Second, aitableExportStep{err: networkErr}, false, false},
		{"operation deadline preserves pending", 50 * time.Second, 60 * time.Second, aitableExportStep{err: context.DeadlineExceeded}, true, false},
		{"operation network timeout preserves pending", 50 * time.Second, 61 * time.Second, aitableExportStep{err: networkErr}, true, false},
		{"shortened hop timeout before deadline", 50 * time.Second, 59 * time.Second, aitableExportStep{err: networkErr}, false, false},
		{"parent cancellation is not budget expiry", 50 * time.Second, 60 * time.Second, aitableExportStep{err: context.DeadlineExceeded}, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			now := time.Unix(1700000000, 0)
			start := now
			testseam.Swap(t, &aitableExportNow, func() time.Time { return now })
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			caller := &aitableExportCaller{steps: []aitableExportStep{{text: pendingResp}, tc.step}}
			previousDeps := deps
			t.Cleanup(func() { deps = previousDeps })
			InitDeps(&aitableExportClockCaller{inner: caller, onCall: func(n int) {
				if n == 1 {
					now = start.Add(tc.firstAt)
				} else {
					now = start.Add(tc.secondAt)
					if tc.cancel {
						cancel()
					}
				}
			}})
			var out bytes.Buffer
			deps.Out.w = &out
			cmd := newAitableCommand()
			cmd.PersistentFlags().String("format", "json", "output format")
			cmd.PersistentFlags().Int("timeout", 30, "timeout seconds")
			cmd.SetContext(ctx)
			cmd.SetArgs([]string{"export", "data", "--base-id", "base-smoke", "--scope", "all", "--export-format", "excel", "--timeout", "60"})
			err := corecmd.ExecuteForTest(cmd)
			if len(caller.calls) != 2 {
				t.Fatalf("tool calls = %d, want 2 (no retry on failure)", len(caller.calls))
			}
			if tc.wantPending {
				if err != nil || !strings.Contains(out.String(), "task-keep") {
					t.Fatalf("expected preserved pending, err=%v output=%s", err, out.String())
				}
				return
			}
			var cliErr *CLIError
			if !errors.As(err, &cliErr) || out.Len() != 0 {
				t.Fatalf("expected classified failure without pending output, err=%v output=%s", err, out.String())
			}
			if tc.step.err != nil {
				if !errors.Is(err, tc.step.err) {
					t.Fatalf("failure lost original error: %v", err)
				}
				if tc.step.err == context.DeadlineExceeded && cliErr.Code != CodeNetworkTimeout {
					t.Fatalf("timeout classification = %s", cliErr.Code)
				}
			} else if cliErr.Code != CodeMCPToolError || cliErr.Message != businessResp || cliErr.ServerCode != "EXPORT_FAILED" {
				t.Fatalf("business diagnostics lost: %#v", cliErr)
			}
		})
	}
}

func TestCrossPlatformCoverageAitableExportHelperEdges(t *testing.T) {
	// nil ctx, nil cmd, tight budget and resolveCompatibleToolServer error branch
	if got := aitableExportOperationBudget(nil); got != aitableExportDefaultOperationBudget {
		t.Fatalf("budget(nil) = %v", got)
	}
	cmdNoTimeout := &cobra.Command{Use: "export"}
	if got := aitableExportOperationBudget(cmdNoTimeout); got != aitableExportDefaultOperationBudget {
		t.Fatalf("budget(no flag) = %v", got)
	}
	if got := aitableExportPollTimeoutMS(3 * time.Second); got != aitableExportMinMCPTimeoutMS {
		t.Fatalf("pollTimeout(3s) = %d, want 200", got)
	}
	if got := aitableExportPollTimeoutMS(10 * time.Second); got != AitableExportGatewaySafeTimeoutMS {
		t.Fatalf("pollTimeout(10s) = %d, want 5000", got)
	}
	if isAitableExportBudgetExpired(&CLIError{Code: CodeNetworkTimeout}, time.Now().Add(time.Minute)) {
		t.Fatal("hop timeout must not count as budget expired while time remains")
	}
	if isAitableExportBudgetExpired(errors.New("any"), time.Now().Add(-time.Second)) {
		t.Fatal("past deadline must not mask non-timeout errors")
	}
	if !isAitableExportBudgetExpired(context.DeadlineExceeded, time.Now().Add(-time.Second)) {
		t.Fatal("deadline timeout at operation expiry must count as budget expired")
	}

	// extractAitableExportPendingTaskID branches
	for _, tc := range []struct {
		text   string
		wantID string
		wantOK bool
	}{
		{"not-json", "", false},
		{`{"status":"success"}`, "", false},
		{`{"status":"pending","taskId":"t-flat"}`, "t-flat", true},
		{`{"status":"success","data":{"status":"pending","taskId":"t1","downloadUrl":"https://x"}}`, "", false},
		{`{"status":"success","data":{"status":"pending","taskId":"  "}}`, "", false},
	} {
		id, ok := extractAitableExportPendingTaskID(tc.text)
		if id != tc.wantID || ok != tc.wantOK {
			t.Fatalf("extract(%s) = (%q, %v), want (%q, %v)", tc.text, id, ok, tc.wantID, tc.wantOK)
		}
	}

	// nil ctx propagates transport error cleanly
	previousDeps := deps
	t.Cleanup(func() { deps = previousDeps })
	InitDeps(&aitableExportCaller{steps: []aitableExportStep{{err: errors.New("transport failed")}}})
	err := RunAitableExportData(nil, nil, map[string]any{"baseId": "b"}, false)
	if err == nil || !strings.Contains(err.Error(), "transport failed") {
		t.Fatalf("expected transport error, got %v", err)
	}

	// remaining <= 4s branch when loop continues with tight remaining time
	baseNow := time.Unix(1700000000, 0)
	now := baseNow
	testseam.Swap(t, &aitableExportNow, func() time.Time { return now })

	caller := &aitableExportCaller{
		steps: []aitableExportStep{
			{text: `{"status":"success","data":{"taskId":"t1","status":"pending"}}`},
			{text: `{"status":"success","data":{"taskId":"t1","status":"success","downloadUrl":"https://ok"}}`},
		},
	}
	InitDeps(&aitableExportClockCaller{inner: caller, onCall: func(n int) {
		if n == 1 {
			now = baseNow.Add(42 * time.Second) // remaining = 3s >= 2s, clamps hopBudget + uses 200ms poll timeout
		}
	}})
	var out bytes.Buffer
	deps.Out.w = &out
	if err := RunAitableExportData(nil, nil, map[string]any{"baseId": "b", "scope": "all", "format": "excel"}, false); err != nil {
		t.Fatalf("tight remaining poll failed: %v", err)
	}
	if len(caller.calls) != 2 || caller.calls[1].args["timeoutMs"] != aitableExportMinMCPTimeoutMS {
		t.Fatalf("calls = %#v", caller.calls)
	}

	// negative remaining on first hop triggers hopBudget <= 0 clamp
	now = baseNow
	InitDeps(&aitableExportCaller{steps: []aitableExportStep{{text: `{}`}}})
	deps.Out.w = io.Discard
	cmdZero := &cobra.Command{Use: "export"}
	cmdZero.Flags().Int("timeout", 1, "")
	now = baseNow
	testseam.Swap(t, &aitableExportNow, func() time.Time {
		now = now.Add(2 * time.Second)
		return now
	})
	if err := RunAitableExportData(cmdZero, context.Background(), map[string]any{"baseId": "b"}, false); err != nil {
		t.Fatalf("clamped hop budget failed: %v", err)
	}
}

func TestCrossPlatformCoverageAitableExportValidatesBranchSpecificInputs(t *testing.T) {
	tests := []struct {
		name    string
		args    []string
		wantErr string
	}{
		{
			name:    "table scope requires table id",
			args:    []string{"--base-id", "base-smoke", "--scope", "table", "--export-format", "excel"},
			wantErr: "--table-id",
		},
		{
			name:    "view scope requires table and view ids",
			args:    []string{"--base-id", "base-smoke", "--scope", "view", "--table-id", "table-smoke", "--export-format", "excel"},
			wantErr: "--view-id",
		},
		{
			name:    "task polling rejects creation flags",
			args:    []string{"--base-id", "base-smoke", "--task-id", "task-smoke", "--scope", "all", "--format", "json"},
			wantErr: "mutually exclusive",
		},
		{
			name:    "all scope rejects table id",
			args:    []string{"--base-id", "base-smoke", "--scope", "all", "--table-id", "table-smoke", "--export-format", "excel"},
			wantErr: "--scope=all does not accept",
		},
		{
			name:    "all scope rejects view id",
			args:    []string{"--base-id", "base-smoke", "--scope", "all", "--view-id", "view-smoke", "--export-format", "excel"},
			wantErr: "--scope=all does not accept",
		},
		{
			name:    "table scope rejects view id",
			args:    []string{"--base-id", "base-smoke", "--scope", "table", "--table-id", "table-smoke", "--view-id", "view-smoke", "--export-format", "excel"},
			wantErr: "--scope=table does not accept --view-id",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			caller, err := runAitableExportCommand(t, tt.args...)
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("error = %v, want containing %q", err, tt.wantErr)
			}
			if len(caller.calls) != 0 {
				t.Fatalf("tool call count = %d, want 0", len(caller.calls))
			}
		})
	}
}
