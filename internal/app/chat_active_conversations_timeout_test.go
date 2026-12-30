// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0

package app

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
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
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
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
	if calls != 2 || code != 0 || len(deadlines) != 2 || firstRequestBudget > time.Second || !deadlines[0].Equal(deadlines[1]) {
		t.Fatalf("budget reset or partial lost: calls=%d firstRequestBudget=%s code=%d deadlines=%v result=%#v", calls, firstRequestBudget, code, deadlines, result)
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
				if !strings.Contains(flag.Usage, "查询总预算") || !strings.Contains(flag.Usage, "全局 --timeout") || !strings.Contains(flag.Usage, "单次 HTTP 请求超时仍默认 30 秒") {
					t.Fatalf("ambiguous timeout help: %s", flag.Usage)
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
		name      string
		extra     []string
		budget    time.Duration
		pageSize  string
		wantCalls int
		stop      string
	}{
		{"default", nil, 20 * time.Second, "100", 1, "single_page"},
		{"first page sufficient", []string{"--limit", "10"}, 20 * time.Second, "100", 1, "max_items"},
		{"explicit default limit", []string{"--limit", "100"}, 20 * time.Second, "100", 2, "complete"},
		{"full scan custom size", []string{"--page-all", "--limit", "10"}, 20 * time.Second, "10", 2, "complete"},
		{"shorter total budget", []string{"--limit", "1", "--timeout", "30", "--total-timeout", "3", "--days", "3"}, 3 * time.Second, "100", 2, "complete"},
		{"integer", []string{"--limit", "1", "--timeout", "3"}, 3 * time.Second, "100", 2, "complete"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("DWS_CONFIG_DIR", t.TempDir())
			t.Cleanup(CloseFileLogger)
			testseam.Swap(t, &runtimeContextResolve, func() runtimecontext.Result { return runtimecontext.Result{} })
			testseam.Swap(t, &runnerResolveAuthSnapshot, func(*runtimeRunner, context.Context) (AccessTokenSnapshot, error) {
				return AccessTokenSnapshot{AccessToken: "synthetic-fixture-token"}, nil
			})
			calls := 0
			var firstDeadline time.Time
			testseam.Swap(t, &runnerCallTool, func(_ *transport.Client, ctx context.Context, _, tool string, args map[string]any) (transport.ToolCallResult, error) {
				calls++
				deadline, ok := ctx.Deadline()
				if !ok || time.Until(deadline) > tc.budget || tool != "search_messages_by_time_range" || calls > tc.wantCalls || fmt.Sprint(args["limit"]) != tc.pageSize {
					t.Fatalf("unexpected request deadline=%v tool=%s args=%v calls=%d", deadline, tool, args, calls)
				}
				if calls == 2 {
					if args["cursor"] != "A" || !deadline.Equal(firstDeadline) {
						t.Fatalf("continuation changed cursor or budget: args=%v deadline=%v first=%v", args, deadline, firstDeadline)
					}
					return transport.ToolCallResult{Content: map[string]any{"result": map[string]any{"hasMore": false}}}, nil
				}
				firstDeadline = deadline
				groups := []any{}
				if tc.stop == "max_items" {
					stamp := time.Now().Add(-time.Hour).Format(time.RFC3339)
					for i := range 100 {
						groups = append(groups, map[string]any{"openConversationId": fmt.Sprint(i), "messages": []any{map[string]any{"createTime": stamp}}})
					}
				}
				return transport.ToolCallResult{Content: map[string]any{"result": map[string]any{"conversationMessagesList": groups, "hasMore": true, "nextCursor": "A"}}}, nil
			})
			testseam.Swap(t, &rootNewCommandRunnerWithFlags, func(flags *GlobalFlags) executor.Runner {
				return &chatGroupJoinWireErrorRunner{runner: &runtimeRunner{transport: transport.NewClient(nil), globalFlags: flags, auditSink: audit.NopSink{}}}
			})
			args := append([]string{"chat", "+recent-conversations"}, tc.extra...)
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
			var result map[string]any
			if calls != tc.wantCalls || err != nil || !emitted || code != 0 || json.Unmarshal(buf.Bytes(), &result) != nil ||
				result["data"].(map[string]any)["stopReason"] != tc.stop {
				t.Fatalf("calls=%d code=%d emitted=%t err=%v output=%s", calls, code, emitted, err, buf.String())
			}
			data := result["data"].(map[string]any)
			if tc.stop == "max_items" && (data["count"] != float64(10) || len(data["conversations"].([]any)) != 10 ||
				data["pageSize"] != float64(100) || data["complete"] != false || data["nextCursor"] != "" || data["hasMore"] != true) {
				t.Fatalf("incorrect first-page truncation: %v", data)
			}
		})
	}
}
