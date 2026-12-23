// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0

package app

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/audit"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/executor"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/helpers"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/pipeline"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/runtimecontext"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/shortcut"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/shortcut/chat"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/testseam"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/transport"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/pkg/edition"
)

// Keep the real runner's per-request timeout boundary. Only credentials and
// the final network exchange are fixtures; no real account or network is used.
type activeConversationTimeoutCaller struct{ runner *runtimeRunner }

func (c *activeConversationTimeoutCaller) CallTool(ctx context.Context, product, tool string, params map[string]any) (*edition.ToolResult, error) {
	result, err := c.runner.executeInvocation(ctx, "https://pagination-test.invalid", executor.Invocation{CanonicalProduct: product, Tool: tool, Params: params})
	if err != nil {
		return nil, err
	}
	encoded, err := json.Marshal(result.Response["content"])
	if err != nil {
		return nil, err
	}
	return &edition.ToolResult{Content: []edition.ContentBlock{{Type: "text", Text: string(encoded)}}}, nil
}
func (c *activeConversationTimeoutCaller) CallReadTool(ctx context.Context, product, tool string, params map[string]any) (*edition.ToolResult, error) {
	return c.CallTool(ctx, product, tool, params)
}
func (*activeConversationTimeoutCaller) Format() string { return "json" }
func (*activeConversationTimeoutCaller) DryRun() bool   { return false }
func (*activeConversationTimeoutCaller) Fields() string { return "" }
func (*activeConversationTimeoutCaller) JQ() string     { return "" }

func TestCrossPlatformCoverageChatActiveConversationsTotalTimeoutBoundsRunner(t *testing.T) {
	t.Setenv("DWS_CONFIG_DIR", t.TempDir())
	testseam.Swap(t, &runtimeContextResolve, func() runtimecontext.Result { return runtimecontext.Result{} })
	testseam.Swap(t, &runnerResolveAuthSnapshot, func(*runtimeRunner, context.Context) (AccessTokenSnapshot, error) {
		return AccessTokenSnapshot{AccessToken: "synthetic-fixture-token"}, nil
	})
	calls := 0
	var deadlines []time.Time
	var firstRequestBudget time.Duration
	testseam.Swap(t, &runnerCallTool, func(_ *transport.Client, ctx context.Context, _, _ string, _ map[string]any) (transport.ToolCallResult, error) {
		deadline, ok := ctx.Deadline()
		if !ok {
			return transport.ToolCallResult{}, fmt.Errorf("request missing deadline")
		}
		deadlines = append(deadlines, deadline)
		if calls == 0 {
			firstRequestBudget = time.Until(deadline)
		}
		calls++
		if calls == 1 {
			return transport.ToolCallResult{Content: map[string]any{"result": map[string]any{"conversationMessagesList": []any{}, "hasMore": true, "nextCursor": "A"}}}, nil
		}
		<-ctx.Done()
		return transport.ToolCallResult{}, ctx.Err()
	})
	flags := &GlobalFlags{Timeout: 10}
	caller := &activeConversationTimeoutCaller{&runtimeRunner{transport: transport.NewClient(nil), globalFlags: flags, auditSink: audit.NopSink{}}}
	// Exclude one-time catalog/scanner initialization from this deadline
	// propagation test; the production budget still includes that work.
	if _, err := caller.CallTool(context.Background(), "chat", "search_messages_by_time_range", map[string]any{}); err != nil {
		t.Fatal(err)
	}
	calls, deadlines = 0, nil
	firstRequestBudget = 0
	helpers.InitDepsForTest(t, caller)
	cmd := corecmd.New(shortcut.FromShortcut(chat.ActiveConversations))
	ctx, _ := output.WithResultStore(context.Background())
	cmd.SetContext(ctx)
	var stdout bytes.Buffer
	cmd.SetOut(&stdout)
	cmd.SetArgs([]string{"--start=2026-09-07", "--end=2026-09-08", "--page-all", "--page-delay=100", "--total-timeout=1"})
	started := time.Now()
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	elapsed := time.Since(started)
	code, emitted, err := output.EmitStoredResult(cmd)
	if err != nil || !emitted {
		t.Fatalf("emit code=%d emitted=%v err=%v", code, emitted, err)
	}
	var result map[string]any
	if err := json.Unmarshal(stdout.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	// Assert the request budget itself: the global 10s timeout must be bounded
	// by the shared 1s deadline and that deadline must not reset on page two.
	// Whole-command elapsed time also includes scheduling and result handling,
	// which can exceed a fixed ceiling on instrumented Windows CI runners.
	if calls != 2 || code != 0 || elapsed < 800*time.Millisecond || firstRequestBudget > time.Second || !deadlines[0].Equal(deadlines[1]) {
		t.Fatalf("budget reset or partial lost: calls=%d elapsed=%s firstRequestBudget=%s code=%d deadlines=%v result=%#v", calls, elapsed, firstRequestBudget, code, deadlines, result)
	}
	batch := result["data"].(map[string]any)
	if batch["stopReason"] != "deadline" || len(batch["warnings"].([]any)) == 0 || batch["complete"] != false || batch["pagesFetched"] != float64(1) || result["meta"].(map[string]any)["pagination"].(map[string]any)["next_token"] != "A" {
		t.Fatalf("timeout lost valid progress: %#v", result)
	}
}

func TestCrossPlatformCoverageChatRecentConversationsTimeoutFlag(t *testing.T) {
	root := NewRootCommand()
	for _, domain := range []string{"chat", "im"} {
		for _, name := range []string{"+recent-conversations", "+active-conversations"} {
			t.Run(domain+"/"+name, func(t *testing.T) {
				leaf, rest, err := root.Find([]string{domain, name})
				if err != nil || len(rest) != 0 || !leaf.Runnable() {
					t.Fatalf("find command: rest=%v err=%v", rest, err)
				}
				flag := leaf.Flags().Lookup("timeout")
				if flag == nil || flag.Value.Type() != "int" || flag.DefValue != "20" {
					t.Fatalf("expected --timeout int with default 20, got %#v", flag)
				}
				if err := flag.Value.Set("3s"); err == nil {
					t.Fatal("--timeout accepted a duration suffix")
				}
			})
		}
	}
}

func TestCrossPlatformCoverageChatRecentConversationsRootBudget(t *testing.T) {
	for _, tc := range []struct {
		name   string
		extra  []string
		budget time.Duration
	}{
		{"default", nil, 20 * time.Second},
		{"shorter total budget", []string{"--timeout", "30", "--total-timeout", "3", "--days", "3"}, 3 * time.Second},
		{"integer", []string{"--timeout", "3"}, 3 * time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("DWS_CONFIG_DIR", t.TempDir())
			t.Cleanup(CloseFileLogger)
			testseam.Swap(t, &runtimeContextResolve, func() runtimecontext.Result { return runtimecontext.Result{} })
			testseam.Swap(t, &runnerResolveAuthSnapshot, func(*runtimeRunner, context.Context) (AccessTokenSnapshot, error) {
				return AccessTokenSnapshot{AccessToken: "synthetic-fixture-token"}, nil
			})
			calls := 0
			testseam.Swap(t, &runnerCallTool, func(_ *transport.Client, ctx context.Context, _, tool string, args map[string]any) (transport.ToolCallResult, error) {
				calls++
				deadline, ok := ctx.Deadline()
				if !ok || time.Until(deadline) > tc.budget || tool != "search_messages_by_time_range" || calls != 1 || fmt.Sprint(args["limit"]) != "1" {
					t.Fatalf("unexpected request deadline=%v tool=%s args=%v calls=%d", deadline, tool, args, calls)
				}
				return transport.ToolCallResult{Content: map[string]any{"result": map[string]any{"conversationMessagesList": []any{}, "hasMore": true, "nextCursor": "A"}}}, nil
			})
			testseam.Swap(t, &rootNewCommandRunnerWithFlags, func(flags *GlobalFlags) executor.Runner {
				return &chatGroupJoinWireErrorRunner{runner: &runtimeRunner{transport: transport.NewClient(nil), globalFlags: flags, auditSink: audit.NopSink{}}}
			})
			args := append([]string{"chat", "+recent-conversations", "--limit", "1"}, tc.extra...)
			testseam.Swap(t, &os.Args, append([]string{"dws"}, args...))
			helpers.InitDepsForTest(t, helpers.GetCaller())
			ctx, _ := output.WithResultStore(t.Context())
			root := NewRootCommand(ctx)
			var buf bytes.Buffer
			root.SetOut(&buf)
			root.SetErr(&buf)
			root.SetArgs(args)
			if _, err := pipeline.RunPreParseArgs(root, newPipelineEngine(), args); err != nil {
				t.Fatal(err)
			}
			leaf, err := root.ExecuteC()
			if err != nil {
				t.Fatalf("root: %v %s", err, buf.String())
			}
			code, emitted, err := output.EmitStoredResult(leaf)
			if calls != 1 || err != nil || !emitted || code != 0 || !bytes.Contains(buf.Bytes(), []byte("single_page")) {
				t.Fatalf("calls=%d code=%d emitted=%t err=%v output=%s", calls, code, emitted, err, buf.String())
			}
		})
	}
}
