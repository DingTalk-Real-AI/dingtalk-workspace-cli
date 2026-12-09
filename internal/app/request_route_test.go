package app

import (
	"context"
	"testing"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/execctx"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/testseam"
)

func TestServerRouteOptimizationPreservesResults(t *testing.T) {
	rt := NewServerRuntime()
	defer rt.Close(context.Background())
	if _, err := NewServerBackend(rt, 4096); err != nil {
		t.Fatal(err)
	}
	scope := &execctx.Context{Auth: execctx.AuthContext{AccessToken: "route-fixture"}, Trace: execctx.TraceContext{RequestID: "route-fixture"}}
	for _, args := range [][]string{
		{"todo", "task", "get", "--task-id", "fixture", "--dry-run", "-f", "json"},
		{"todo", "task", "get", "--task-id", "fixture", "-f", "json"},
		{"todo", "task", "create", "-f", "json"},
		{"todo", "task", "get", "--unknown-flag"},
	} {
		t.Run(args[2], func(t *testing.T) {
			optimized := ExecuteRequest(context.Background(), ExecRequest{Runtime: rt, Argv: args, ExecCtx: scope, Caller: isolatedRequestCaller{tenant: "route-fixture"}})
			testseam.Swap(t, &rt.requestProducts, map[string]bool{})
			complete := ExecuteRequest(context.Background(), ExecRequest{Runtime: rt, Argv: args, ExecCtx: scope, Caller: isolatedRequestCaller{tenant: "route-fixture"}})
			if optimized.ExitCode != complete.ExitCode || optimized.Stdout != complete.Stdout || optimized.Stderr != complete.Stderr || optimized.CommandPath != complete.CommandPath {
				t.Fatalf("routed %+v\ncomplete %+v", optimized, complete)
			}
		})
	}
	for _, args := range [][]string{{"--format", "json", "todo", "task", "get"}, {"todo", "--help"}, {"todo", "+create"}, {"schema", "todo"}, {"todo", "help"}, {"todo", "task"}, {"wiki", "doc", "read"}, {"todo", "unknown-group"}} {
		if rt.requestRoute(args) != "" {
			t.Fatalf("full-tree fallback required: %v", args)
		}
	}
}
