// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/transport"
	"github.com/spf13/cobra"
)

func TestCrossPlatformCoverageContextCreateRecoversOriginalWrite(t *testing.T) {
	const id = "cs-created"
	var keys []string
	runtime := &contextRuntime{
		keyFn: func() (string, error) { return "original-key", nil },
		sessionFn: func(context.Context, string, []string) (contextSession, error) {
			return contextSession{invoke: func(_ context.Context, tool string, args map[string]any) (transport.ToolCallResult, error) {
				if tool != contextCompleteCreateTool {
					t.Fatalf("unexpected tool: %s", tool)
				}
				keys = append(keys, stringMapValue(args, "idempotencyKey"))
				receipt := map[string]any{"contextSetId": id}
				if len(keys) > 1 {
					receipt["status"] = "WAITING_UPLOAD"
				}
				return contextTestResult(t, receipt), nil
			}}, nil
		},
	}
	var stdout bytes.Buffer
	create := func(extra ...string) (*cobra.Command, error) {
		cmd := newContextSetCreateCommand(runtime)
		cmd.SetIn(strings.NewReader("yes\n"))
		cmd.SetOut(&stdout)
		cmd.SetErr(&stdout)
		cmd.SetArgs(append([]string{"--name", "fixture"}, extra...))
		return cmd, corecmd.ExecuteForTest(cmd)
	}
	_, err := create()
	if err == nil {
		t.Fatal("incomplete create receipt was accepted")
	}
	info := errorInfoFromExecutionError(err)
	wantAction := "dws ec stat --context-set " + id + " --view metadata --format json"
	if info.Subtype != "context_output_contract_missing" || len(keys) != 1 ||
		info.Details["contextSetId"] != id || info.Details["idempotencyKey"] != keys[0] ||
		!slices.Equal(info.Actions, []string{wantAction}) {
		t.Fatalf("create receipt recovery: %+v, calls: %v", info, keys)
	}

	stdout.Reset()
	cmd, err := create("--idempotency-key", info.Details["idempotencyKey"].(string))
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := output.EmitStoredResult(cmd); err != nil {
		t.Fatal(err)
	}
	var replay struct {
		Outcome string         `json:"outcome"`
		Data    map[string]any `json:"data"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &replay); err != nil || replay.Outcome != "pending" ||
		replay.Data["contextSetId"] != id || replay.Data["idempotencyKey"] != keys[0] ||
		!slices.Equal(keys, []string{"dws-context-create-original-key", "dws-context-create-original-key"}) {
		t.Fatalf("replay didn't preserve original request: %s, keys: %v, error: %v", stdout.String(), keys, err)
	}
}

func TestCrossPlatformCoverageContextCreateUnknownExecutionPreservesKey(t *testing.T) {
	var keys []string
	runtime := &contextRuntime{sessionFn: func(context.Context, string, []string) (contextSession, error) {
		return contextSession{invoke: func(_ context.Context, _ string, args map[string]any) (transport.ToolCallResult, error) {
			keys = append(keys, stringMapValue(args, "idempotencyKey"))
			return transport.ToolCallResult{}, apperrors.NewAPI("response lost",
				apperrors.WithReason("published_mcp_execution_unknown"), apperrors.WithRetryable(false))
		}}, nil
	}}
	cmd := newContextSetCreateCommand(runtime)
	cmd.SetIn(strings.NewReader("yes\n"))
	cmd.SetArgs([]string{"--name", "fixture"})
	err := corecmd.ExecuteForTest(cmd)
	var typed *apperrors.Error
	if !errors.As(err, &typed) || typed.Reason != "published_mcp_execution_unknown" ||
		len(keys) != 2 || keys[0] == "" || keys[0] != keys[1] ||
		typed.Details["idempotencyKey"] != keys[0] || typed.Details["contextSetId"] != nil || typed.Retryable {
		t.Fatalf("unknown write receipt: %+v, keys: %v", typed, keys)
	}
}

func TestCrossPlatformCoverageContextCreateExplicitReplayKey(t *testing.T) {
	for _, withAdoc := range []bool{false, true} {
		t.Run(map[bool]string{false: "empty-space", true: "adoc"}[withAdoc], func(t *testing.T) {
			var keys []string
			r := &contextRuntime{caller: contextDocumentTestCaller{}, keyFn: func() (string, error) { t.Fatal("explicit replay key must not be replaced"); return "", nil }}
			r.sessionFn = func(_ context.Context, _ string, scope []string) (contextSession, error) {
				if len(scope) != 0 {
					t.Fatalf("create scope: %v", scope)
				}
				return contextSession{invoke: func(_ context.Context, tool string, args map[string]any) (transport.ToolCallResult, error) {
					if tool != contextCompleteCreateTool {
						t.Fatalf("tool: %s", tool)
					}
					if methods, _ := args["learningMethods"].([]any); !slices.Equal(methods, []any{"emb"}) {
						t.Fatalf("learningMethods: %v", args)
					}
					keys = append(keys, args["idempotencyKey"].(string))
					return contextTestResult(t, map[string]any{"contextSetId": "cs_replay_fixture", "status": "WAITING_UPLOAD", "generation": 0}), nil
				}}, nil
			}
			for range 2 {
				cmd := newContextSetCreateCommand(r)
				argv := []string{"--name", "replay fixture", "--idempotency-key", "DINGEC-94-create-1"}
				if withAdoc {
					argv = append(argv, "--source", "https://alidocs.dingtalk.com/i/nodes/DocFixtureAAAA000000000000000001")
				}
				cmd.SetArgs(argv)
				cmd.SetIn(strings.NewReader("yes\n"))
				if err := corecmd.ExecuteForTest(cmd); err != nil {
					t.Fatal(err)
				}
			}
			if len(keys) != 2 || keys[0] != "DINGEC-94-create-1" || keys[1] != keys[0] {
				t.Fatalf("unstable replay: %v", keys)
			}
		})
	}
}

func TestCrossPlatformCoverageContextCreateInvalidReplayKeyBeforeDiscovery(t *testing.T) {
	for _, key := range []string{"", "bad key", strings.Repeat("x", 129)} {
		r := &contextRuntime{flags: &GlobalFlags{DryRun: true}, sessionFn: func(context.Context, string, []string) (contextSession, error) {
			t.Fatal("invalid key reached service")
			return contextSession{}, nil
		}}
		cmd := newContextSetCreateCommand(r)
		cmd.SetArgs([]string{"--name", "fixture", "--idempotency-key", key})
		cmd.SetIn(strings.NewReader("yes\n"))
		if err := corecmd.ExecuteForTest(cmd); err == nil {
			t.Fatalf("invalid key accepted: %q", key)
		}
	}
}

func TestCrossPlatformCoverageContextCreateDryRunKeepsReplayKey(t *testing.T) {
	r := &contextRuntime{flags: &GlobalFlags{DryRun: true}, keyFn: func() (string, error) { t.Fatal("preview must not generate a replacement key"); return "", nil }}
	got, _, err := r.completeCreate(context.Background(), map[string]any{"name": "fixture", "idempotencyKey": "preview-key"})
	if err != nil {
		t.Fatal(err)
	}
	if got["request"].(map[string]any)["idempotencyKey"] != "preview-key" {
		t.Fatalf("preview lost replay key: %v", got)
	}
}

func TestCrossPlatformCoverageContextCreateLearningMethodSelection(t *testing.T) {
	for _, tc := range []struct {
		name    string
		flags   []string
		methods []any
		invalid bool
	}{
		{name: "default RAG", methods: []any{"emb"}},
		{name: "only Wiki", flags: []string{"--learning-method", "wiki"}, invalid: true},
		{name: "only RAG", flags: []string{"--learning-method", "emb"}, methods: []any{"emb"}},
		{name: "both", flags: []string{"--learning-method", "emb", "--learning-method", "wiki"}, methods: []any{"wiki", "emb"}},
		{name: "both in reverse order", flags: []string{"--learning-method", "wiki,emb"}, methods: []any{"wiki", "emb"}},
		{name: "unknown", flags: []string{"--learning-method", "rag"}, invalid: true},
		{name: "duplicate", flags: []string{"--learning-method", "wiki,wiki"}, invalid: true},
		{name: "duplicate RAG", flags: []string{"--learning-method", "emb,emb"}, invalid: true},
		{name: "empty", flags: []string{"--learning-method", ""}, invalid: true},
		{name: "conflicts with legacy", flags: []string{"--learning-method", "emb", "--algorithm", "wiki-v2"}, invalid: true},
		{name: "legacy only Wiki", flags: []string{"--algorithm", "wiki"}, invalid: true},
		{name: "legacy only Wiki v2", flags: []string{"--algorithm", "wiki-v2"}, invalid: true},
		{name: "legacy only graph", flags: []string{"--algorithm", "graph"}, invalid: true},
		{name: "legacy duplicate Wiki variants", flags: []string{"--algorithm", "emb,wiki,wiki-v2"}, invalid: true},
		{name: "legacy empty", flags: []string{"--algorithm", ""}, invalid: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var received []any
			r := &contextRuntime{sessionFn: func(context.Context, string, []string) (contextSession, error) {
				if tc.invalid {
					t.Fatal("invalid learning methods reached discovery")
				}
				return contextSession{invoke: func(_ context.Context, tool string, args map[string]any) (transport.ToolCallResult, error) {
					if tool != contextCompleteCreateTool {
						t.Fatal(tool)
					}
					received, _ = args["learningMethods"].([]any)
					return contextTestResult(t, map[string]any{"contextSetId": "cs_replay_fixture", "status": "CREATING"}), nil
				}}, nil
			}}
			cmd := newContextSetCreateCommand(r)
			cmd.SetArgs(append([]string{"--name", "learning fixture"}, tc.flags...))
			cmd.SetIn(strings.NewReader("yes\n"))
			err := corecmd.ExecuteForTest(cmd)
			if tc.invalid {
				if err == nil || apperrors.ExitCode(err) != 3 {
					t.Fatalf("expected input validation error, got %v", err)
				}
				return
			}
			if err != nil || !slices.Equal(received, tc.methods) {
				t.Fatalf("learningMethods = %v, error = %v", received, err)
			}
		})
	}
}
