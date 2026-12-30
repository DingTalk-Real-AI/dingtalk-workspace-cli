package app

import (
	"context"
	"errors"
	"reflect"
	"testing"

	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/transport"
)

func TestCrossPlatformCoverageContextSpaceUpgrade(t *testing.T) {
	const id = "98a997be-739f-4e99-85df-bcb8cc687de3"
	command := []string{"space", "upgrade", "--context-set", id}
	graph := []string{"wiki", "emb", "graph"}
	for _, tc := range []struct {
		name, target, request, reason string
		methods                       []string
	}{
		{name: "RAG", target: id, request: "emb", methods: []string{"emb"}},
		{name: "Wiki only", target: id, request: "wiki", methods: []string{"wiki"}},
		{name: "graph only", target: id, request: "graph", methods: []string{"graph"}},
		{name: "Wiki", target: id, request: "rag,wiki", methods: []string{"wiki", "emb"}},
		{name: "wiki and graph", target: id, request: "graph,wiki", methods: []string{"wiki", "graph"}},
		{name: "emb and graph", target: id, request: "emb,graph", methods: []string{"emb", "graph"}},
		{name: "graph", target: id, request: "graph,rag,wiki", methods: graph},
		{name: "legacy ID", target: "cs-legacy", request: "emb", reason: "context_learning_upgrade_dataset_required"},
		{name: "duplicate alias", target: id, request: "emb,rag", reason: "context_learning_methods_invalid"},
		{name: "duplicate graph", target: id, request: "graph,graph", reason: "context_learning_methods_invalid"},
		{name: "empty entry", target: id, request: "emb,,wiki", reason: "context_learning_methods_invalid"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			argv := []string{"space", "upgrade", "--context-set", tc.target, "--learning-method", tc.request}
			got, err := runContextRefreshTest(t, argv, nil, func(runtime *contextRuntime) {
				runtime.flags = &GlobalFlags{DryRun: true}
				runtime.sessionFn = func(context.Context, string, []string) (contextSession, error) {
					t.Fatal("validation and dry-run must skip MCP discovery")
					return contextSession{}, nil
				}
			})
			if tc.reason != "" {
				var typed *apperrors.Error
				if !errors.As(err, &typed) || typed.Reason != tc.reason {
					t.Fatalf("expected reason %q, got %v", tc.reason, err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			preview := got["data"].(map[string]any)
			want := make([]any, 0, len(tc.methods))
			for _, method := range tc.methods {
				want = append(want, method)
			}
			if preview["tool"] != contextSpaceUpgradeTool || preview["executed"] != false ||
				!reflect.DeepEqual(preview["arguments"], map[string]any{"contextSetId": id, "learningMethods": want}) {
				t.Fatalf("invalid preview: %v", preview)
			}
		})
	}

	for _, tc := range []struct {
		name, reason string
		reply        map[string]any
		invokeErr    error
	}{
		{name: "existing task ID", reply: map[string]any{"contextSetId": id, "learningMethods": graph, "learningUpgradeTaskId": "prior-task"}},
		{name: "optional task ID", reply: map[string]any{"contextSetId": id, "learningMethods": graph}},
		{name: "unconfirmed strategy", reply: map[string]any{"contextSetId": id, "learningMethods": []string{"emb"}}, reason: "context_output_contract_missing"},
		{name: "unpublished tool", invokeErr: apperrors.NewValidation("tool missing", apperrors.WithReason("published_mcp_tool_not_found")), reason: "context_learning_upgrade_contract_unavailable"},
		{name: "unknown result", invokeErr: apperrors.NewAPI("response lost", apperrors.WithReason("published_mcp_execution_unknown")), reason: "published_mcp_execution_unknown"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			got, err := runContextRefreshTest(t, append(command, "--learning-method", "emb,wiki,graph"), nil, func(runtime *contextRuntime) {
				runtime.sessionFn = func(_ context.Context, mcpID string, scope []string) (contextSession, error) {
					if mcpID != "10780" || !reflect.DeepEqual(scope, []string{id}) {
						t.Fatalf("wrong MCP scope: %s %v", mcpID, scope)
					}
					return contextSession{invoke: func(_ context.Context, tool string, args map[string]any) (transport.ToolCallResult, error) {
						calls++
						if tool != contextSpaceUpgradeTool || !reflect.DeepEqual(args, map[string]any{"contextSetId": id, "learningMethods": graph}) {
							t.Fatalf("wrong request: %s %v", tool, args)
						}
						if tc.invokeErr != nil {
							return transport.ToolCallResult{}, tc.invokeErr
						}
						return contextTestResult(t, map[string]any{"success": true, "result": tc.reply}), nil
					}}, nil
				}
			})
			if calls != 1 {
				t.Fatalf("expected one invocation attempt, got %d", calls)
			}
			if tc.reason != "" {
				var typed *apperrors.Error
				if !errors.As(err, &typed) || typed.Reason != tc.reason {
					t.Fatalf("expected reason %q, got %v", tc.reason, err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			data := got["data"].(map[string]any)
			if got["outcome"] != "success" || data["learningUpgradeTaskId"] != tc.reply["learningUpgradeTaskId"] ||
				data["progressCommand"] != "dws ec item status --context-set "+id+" --scope space --format json" {
				t.Fatalf("unexpected write receipt: %v", got)
			}
		})
	}

	t.Run("graph-only server rejection preserves error and trace", func(t *testing.T) {
		if _, err := contextCanonicalUpgradeMethods(nil); err == nil {
			t.Fatal("expected empty methods validation error")
		}
		calls := 0
		got, exit := contextGuidanceRunRoot(t, &contextRuntime{sessionFn: func(_ context.Context, _ string, _ []string) (contextSession, error) {
			return contextSession{invoke: func(_ context.Context, tool string, args map[string]any) (transport.ToolCallResult, error) {
				calls++
				if tool != contextSpaceUpgradeTool || !reflect.DeepEqual(args, map[string]any{"contextSetId": id, "learningMethods": []string{"graph"}}) {
					t.Fatalf("unexpected upgrade request: %s %v", tool, args)
				}
				return contextTestResult(t, map[string]any{
					"success":   false,
					"errorCode": "INVALID_ARGUMENT",
					"errorMsg":  "Unsupported learningMethods policy",
					"traceId":   "trace-upgrade-graph-1",
				}), nil
			}}, nil
		}}, "space", "upgrade", "--context-set", id, "--learning-method", "graph", "--yes")
		if exit == 0 || calls != 1 {
			t.Fatalf("expected single rejected attempt without retry: calls=%d got=%v", calls, got)
		}
		errObj := got["error"].(map[string]any)
		if errObj["upstream_code"] != "INVALID_ARGUMENT" || errObj["trace_id"] != "trace-upgrade-graph-1" {
			t.Fatalf("upgrade rejection lost diagnostics: %v", errObj)
		}
	})
}
