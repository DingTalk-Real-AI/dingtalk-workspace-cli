// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/transport"
)

type contextRefreshCall struct {
	tool string
	args map[string]any
}

func runContextRefreshTest(t *testing.T, argv []string, invoke func(string, map[string]any) (transport.ToolCallResult, error), configure ...func(*contextRuntime)) (map[string]any, error) {
	t.Helper()
	runtime := &contextRuntime{sessionFn: func(_ context.Context, mcpID string, scope []string) (contextSession, error) {
		if mcpID != "10780" || !reflect.DeepEqual(scope, []string{"set-a"}) {
			t.Fatalf("wrong MCP or scope: %q %v", mcpID, scope)
		}
		return contextSession{invoke: func(_ context.Context, tool string, args map[string]any) (transport.ToolCallResult, error) {
			return invoke(tool, args)
		}}, nil
	}}
	for _, configureRuntime := range configure {
		configureRuntime(runtime)
	}
	command := newContextCommandWithRuntime(runtime)
	command.SetArgs(argv)
	command.SetIn(strings.NewReader("yes\n"))
	var buf bytes.Buffer
	command.SetOut(&buf)
	command.SetErr(&buf)
	leaf, err := corecmd.ExecuteCForTest(command)
	if err != nil {
		return nil, err
	}
	if _, _, err := output.EmitStoredResult(leaf); err != nil {
		t.Fatal(err)
	}
	var envelope map[string]any
	if err := json.Unmarshal(buf.Bytes(), &envelope); err != nil {
		t.Fatalf("invalid output: %v: %s", err, buf.String())
	}
	return envelope, nil
}

func TestCrossPlatformCoverageContextRefreshMetadata(t *testing.T) {
	want := map[string]any{"contextSetId": "set-a", "generation": float64(4), "refreshPolicies": []any{map[string]any{"platform": "DINGTALK", "sourceType": "KNOWLEDGE_BASE", "eventPushEnabled": false}}}
	got, err := runContextRefreshTest(t, []string{"stat", "--context-set", "set-a", "--view", "metadata"}, func(tool string, args map[string]any) (transport.ToolCallResult, error) {
		if tool != "context_set_metadata_get" || !reflect.DeepEqual(args, map[string]any{"contextSetId": "set-a"}) {
			t.Fatalf("metadata request: %s %v", tool, args)
		}
		return contextTestResult(t, want), nil
	})
	if err != nil || !reflect.DeepEqual(got["data"], want) {
		t.Fatalf("metadata: %v %v", got, err)
	}
}

func TestCrossPlatformCoverageContextDatasetRefreshPolicy(t *testing.T) {
	const id = "98a997be-739f-4e99-85df-bcb8cc687de3"
	scope := []string{"--context-set", id}
	status := append([]string{"task", "refresh-policy", "status"}, scope...)
	update := append([]string{"task", "refresh-policy", "update"}, scope...)
	category := []string{"--platform", "DINGTALK", "--source-type", "KNOWLEDGE_BASE"}

	execute := func(t *testing.T, argv []string, tool string, args, reply map[string]any, dryRun bool) (map[string]any, error) {
		t.Helper()
		calls := 0
		got, err := runContextRefreshTest(t, argv, nil, func(runtime *contextRuntime) {
			runtime.flags = &GlobalFlags{DryRun: dryRun}
			runtime.sessionFn = func(_ context.Context, mcpID string, scope []string) (contextSession, error) {
				if mcpID != "10780" || !reflect.DeepEqual(scope, []string{id}) {
					t.Fatalf("unexpected MCP session: %s %v", mcpID, scope)
				}
				return contextSession{invoke: func(_ context.Context, called string, params map[string]any) (transport.ToolCallResult, error) {
					calls++
					if called != tool || !reflect.DeepEqual(args, params) {
						t.Fatalf("unexpected MCP request: %s %v", called, params)
					}
					return contextTestResult(t, reply), nil
				}}, nil
			}
		})
		wantCalls := 1
		if dryRun || tool == "" {
			wantCalls = 0
		}
		if calls != wantCalls {
			t.Fatalf("MCP calls = %d, want %d, error = %v", calls, wantCalls, err)
		}
		return got, err
	}

	for _, state := range []struct {
		enabled bool
		flag    string
		status  string
		minutes int
		period  string
	}{
		{true, "--enabled=true", "ACTIVE", 60, "60"},
		{false, "--enabled=false", "PAUSED", 43200, "43200"},
	} {
		t.Run(state.status, func(t *testing.T) {
			argv := append(append(append([]string{}, update...), category...), state.flag, "--interval-minutes", state.period)
			wantArgs := map[string]any{"contextSetId": id, "platform": "DINGTALK", "sourceType": "KNOWLEDGE_BASE", "enabled": state.enabled, "intervalMinutes": state.minutes}
			got, err := execute(t, argv, "set_context_set_refresh_policy", wantArgs, map[string]any{"success": true, "contextSetId": id}, false)
			if err != nil || !reflect.DeepEqual(got["data"], map[string]any{"contextSetId": id}) {
				t.Fatalf("save = %v, %v", got, err)
			}
			policies := []any{map[string]any{"platform": "DINGTALK", "sourceType": "KNOWLEDGE_BASE", "enabled": state.enabled, "intervalMinutes": float64(state.minutes), "status": state.status}}
			got, err = execute(t, status, "get_context_set_refresh_policy", map[string]any{"contextSetId": id}, map[string]any{"success": true, "refreshPolicies": policies}, false)
			if err != nil || !reflect.DeepEqual(got["data"], map[string]any{"contextSetId": id, "refreshPolicies": policies}) {
				t.Fatalf("readback = %v, %v", got, err)
			}
			got, err = execute(t, argv, "set_context_set_refresh_policy", nil, nil, true)
			if err != nil || got["data"].(map[string]any)["tool"] != "set_context_set_refresh_policy" {
				t.Fatalf("offline preview = %v, %v", got, err)
			}
		})
	}

	for _, flags := range []string{
		"--enabled=true --interval-minutes 60",
		"--platform DINGTALK --source-type IM --enabled=true --interval-minutes 60",
		"--platform FEISHU --source-type IM --enabled=true --interval-minutes 60",
		"--platform FEISHU --source-type MAIL --enabled=true --interval-minutes 60",
		"--platform DINGTALK --source-type DOCUMENT --enabled=true --interval-minutes 60",
		"--platform DINGTALK --source-type KNOWLEDGE_BASE --event-push-enabled=false",
		"--platform DINGTALK --source-type KNOWLEDGE_BASE --interval-minutes 60",
		"--platform DINGTALK --source-type KNOWLEDGE_BASE --enabled=false",
		"--platform DINGTALK --source-type KNOWLEDGE_BASE --enabled=true --interval-minutes 59",
		"--platform DINGTALK --source-type KNOWLEDGE_BASE --enabled=false --interval-minutes 43201",
	} {
		t.Run(flags, func(t *testing.T) {
			_, err := execute(t, append(append([]string{}, update...), strings.Fields(flags)...), "", nil, nil, false)
			if err == nil {
				t.Fatal("invalid flags accepted")
			}
		})
	}

	if _, err := execute(t, []string{"task", "refresh-policy", "status", "--context-set", "set-a"}, "", nil, nil, false); err == nil {
		t.Fatal("query accepted a non-Dataset space ID")
	}
	got, err := execute(t, status, "get_context_set_refresh_policy", nil, nil, true)
	if err != nil || got["data"].(map[string]any)["tool"] != "get_context_set_refresh_policy" {
		t.Fatalf("offline query preview = %v, %v", got, err)
	}
	argv := append(append(append([]string{}, update...), category...), "--enabled=false", "--interval-minutes", "60")
	writeArgs := map[string]any{"contextSetId": id, "platform": "DINGTALK", "sourceType": "KNOWLEDGE_BASE", "enabled": false, "intervalMinutes": 60}
	_, err = execute(t, argv, "set_context_set_refresh_policy", writeArgs, map[string]any{"success": true}, false)
	var receiptError *apperrors.Error
	readback := "dws ec task refresh-policy status --context-set " + id + " --format json"
	if !errors.As(err, &receiptError) || receiptError.Reason != "context_output_contract_missing" || !reflect.DeepEqual(receiptError.Actions, []string{readback}) {
		t.Fatalf("missing write receipt did not direct scoped readback: %v", err)
	}

	for _, tc := range []struct {
		name, reason, code string
		reply              map[string]any
	}{
		{"permission", "context_business_error", "NOT_FOUND_OR_FORBIDDEN", map[string]any{"success": false, "errorCode": "NOT_FOUND_OR_FORBIDDEN", "errorMsg": "测试空间无权限"}},
		{"no success", "context_output_contract_missing", "", map[string]any{"refreshPolicies": []any{}}},
		{"no policies", "context_output_contract_missing", "", map[string]any{"success": true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := execute(t, status, "get_context_set_refresh_policy", map[string]any{"contextSetId": id}, tc.reply, false)
			var typed *apperrors.Error
			if !errors.As(err, &typed) || typed.Reason != tc.reason || typed.ServerDiag.ServerErrorCode != tc.code {
				t.Fatalf("query response error = %v", err)
			}
		})
	}
}

func TestCrossPlatformCoverageContextDatasetRefreshWriteTimeout(t *testing.T) {
	const id = "98a997be-739f-4e99-85df-bcb8cc687de3"
	unknown := apperrors.NewAPI("published MCP tool execution result is unknown",
		apperrors.WithReason("published_mcp_execution_unknown"),
		apperrors.WithRetryable(false),
		apperrors.WithCause(context.DeadlineExceeded))
	for _, tc := range []struct {
		name    string
		args    []string
		callErr error
		actions []string
	}{
		{"unknown write", []string{"update", "--platform", "DINGTALK", "--source-type", "KNOWLEDGE_BASE", "--enabled=true", "--interval-minutes", "60"}, unknown,
			[]string{"dws ec task refresh-policy status --context-set " + id + " --format json"}},
		{"plain write deadline", []string{"update", "--platform", "DINGTALK", "--source-type", "KNOWLEDGE_BASE", "--enabled=true", "--interval-minutes", "60"}, context.DeadlineExceeded, nil},
		{"read deadline", []string{"status"}, unknown, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			argv := append([]string{"task", "refresh-policy", "--context-set", id}, tc.args...)
			calls := 0
			_, err := runContextRefreshTest(t, argv, nil, func(runtime *contextRuntime) {
				runtime.sessionFn = func(_ context.Context, _ string, scope []string) (contextSession, error) {
					if !reflect.DeepEqual(scope, []string{id}) {
						t.Fatalf("unexpected MCP scope: %v", scope)
					}
					return contextSession{invoke: func(_ context.Context, _ string, _ map[string]any) (transport.ToolCallResult, error) {
						calls++
						return transport.ToolCallResult{}, tc.callErr
					}}, nil
				}
			})
			if calls != 1 || !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("calls=%d, want one deadline error, got %v", calls, err)
			}
			if tc.callErr == context.DeadlineExceeded {
				if err != context.DeadlineExceeded {
					t.Fatalf("plain deadline gained a wrapper: %v", err)
				}
				return
			}
			var typed *apperrors.Error
			if !errors.As(err, &typed) || typed.Reason != "published_mcp_execution_unknown" ||
				!typed.RetryableSet || typed.Retryable || !reflect.DeepEqual(typed.Actions, tc.actions) {
				t.Fatalf("incorrect deadline recovery: %#v (%v)", typed, err)
			}
		})
	}
}

func TestCrossPlatformCoverageContextDatasetRefreshResultSchema(t *testing.T) {
	for path, field := range map[string]string{
		"ec task refresh-policy status": "refreshPolicies",
		"ec task refresh-policy update": "contextSetId",
	} {
		t.Run(path, func(t *testing.T) {
			full := executeSchemaQueryWithRoot(t, newECTrialTestRoot(), "--cli-path", path)
			compact := executeSchemaQueryWithRoot(t, newECTrialTestRoot(), "--cli-path", path, "--compact")
			if full["result"] == nil || !schemaContractJSONEqual(full["result"], compact["result"]) {
				t.Fatalf("missing or divergent result schema for %s", path)
			}
			if path == contextDatasetRefreshUpdatePath {
				for _, leaf := range []map[string]any{full, compact} {
					preview, ok := leaf["dry_run"].(map[string]any)
					if !ok || preview["preview_kind"] != "request" ||
						(preview["remote_reads"] != nil && preview["remote_reads"] != false) {
						t.Fatalf("missing offline request preview contract: %#v", leaf["dry_run"])
					}
				}
			}
			result, err := json.Marshal(compact["result"])
			if err != nil || !strings.Contains(string(result), `"`+field+`"`) {
				t.Fatalf("missing %s in result schema: %s (%v)", field, result, err)
			}
		})
	}
}

func TestCrossPlatformCoverageContextRefreshPolicyCategories(t *testing.T) {
	for _, category := range []string{"DINGTALK:IM", "DINGTALK:KNOWLEDGE_BASE", "DINGTALK:FLASH_NOTE", "DINGTALK:CALENDAR", "DINGTALK:MAIL", "DINGTALK:TODO", "DINGTALK:APPROVAL", "FEISHU:IM", "FEISHU:DOCUMENT", "FEISHU:KNOWLEDGE_BASE", "FEISHU:FLASH_NOTE", "FEISHU:CALENDAR"} {
		t.Run(category, func(t *testing.T) {
			pair := strings.Split(category, ":")
			var calls []contextRefreshCall
			got, err := runContextRefreshTest(t, []string{"task", "watch", "update", "--context-set", "set-a", "--platform", pair[0], "--source-type", pair[1], "--enabled=false", "--interval-minutes", "60"}, func(tool string, args map[string]any) (transport.ToolCallResult, error) {
				calls = append(calls, contextRefreshCall{tool, args})
				return contextTestResult(t, map[string]any{"contextSetId": "set-a", "generation": 4}), nil
			})
			if err != nil || got["outcome"] != "success" || len(calls) != 2 || calls[0].tool != "context_set_metadata_get" || calls[1].tool != "context_set_refresh_policy" {
				t.Fatalf("policy: %v %v calls=%v", got, err, calls)
			}
			args := calls[1].args
			if args["enabled"] != false || args["intervalMinutes"] != 60 || args["platform"] != pair[0] || args["sourceType"] != pair[1] || args["expectedGeneration"] != 4 || args["contextSetId"] != "set-a" || args["idempotencyKey"] == "" || args["idempotencyKey"] == nil {
				t.Fatalf("policy arguments: %v", args)
			}
			if _, present := args["eventPushEnabled"]; present {
				t.Fatal("absent event toggle must be omitted")
			}
		})
	}
}

func TestCrossPlatformCoverageContextRefreshEventToggle(t *testing.T) {
	for _, value := range []string{"true", "false"} {
		t.Run(value, func(t *testing.T) {
			got, err := runContextRefreshTest(t, []string{"task", "watch", "update", "--context-set", "set-a", "--platform", "DINGTALK", "--source-type", "KNOWLEDGE_BASE", "--event-push-enabled=" + value}, func(tool string, args map[string]any) (transport.ToolCallResult, error) {
				if tool == "context_set_refresh_policy" {
					if args["eventPushEnabled"] != (value == "true") {
						t.Fatalf("event toggle: %v", args)
					}
					if _, present := args["enabled"]; present {
						t.Fatal("event-only update must not alter the schedule")
					}
				}
				return contextTestResult(t, map[string]any{"contextSetId": "set-a", "generation": 4}), nil
			})
			if err != nil || got["outcome"] != "success" {
				t.Fatalf("event update: %v %v", got, err)
			}
		})
	}
}

func TestCrossPlatformCoverageContextRefreshRejectsInvalidFlagsBeforeNetwork(t *testing.T) {
	for _, tc := range []struct{ name, path, flags string }{
		{"missing-scope", "stat", "--view metadata"},
		{"invalid-scope", "stat", "--context-set a,b --view metadata"},
		{"invalid-policy-scope", "task watch update", "--context-set a,b --enabled=true --interval-minutes 60"},
		{"invalid-list-scope", "source log", "--context-set a,b --view pending"},
		{"invalid-refresh-scope", "source refresh", "--context-set a,b --source-id src-a"},
		{"invalid-source-id", "source refresh", "--context-set set-a --source-id " + strings.Repeat("x", 513)},
		{"invalid-metadata-view", "stat", "--context-set set-a --view BOGUS"},
		{"empty-update", "task watch update", "--context-set set-a"},
		{"unpaired-enabled", "task watch update", "--context-set set-a --enabled=false"},
		{"unpaired-interval", "task watch update", "--context-set set-a --interval-minutes 60"},
		{"too-short", "task watch update", "--context-set set-a --enabled=true --interval-minutes 59"},
		{"too-long", "task watch update", "--context-set set-a --enabled=true --interval-minutes 43201"},
		{"unpaired-category", "task watch update", "--context-set set-a --platform FEISHU --enabled=true --interval-minutes 60"},
		{"unsupported-category", "task watch update", "--context-set set-a --platform FEISHU --source-type MAIL --enabled=true --interval-minutes 60"},
		{"event-without-category", "task watch update", "--context-set set-a --event-push-enabled=false"},
		{"event-feishu", "task watch update", "--context-set set-a --platform FEISHU --source-type KNOWLEDGE_BASE --event-push-enabled=true"},
		{"event-im", "task watch update", "--context-set set-a --platform DINGTALK --source-type IM --event-push-enabled=false"},
		{"invalid-view", "source log", "--context-set set-a --view all"},
		{"missing-view", "source log", "--context-set set-a"},
		{"small-page", "source log", "--context-set set-a --view pending --page-size 0"},
		{"large-page", "source log", "--context-set set-a --view pending --page-size 101"},
		{"missing-source", "source refresh", "--context-set set-a"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := runContextRefreshTest(t, strings.Fields(tc.path+" "+tc.flags), func(string, map[string]any) (transport.ToolCallResult, error) {
				t.Fatal("invalid request reached MCP")
				return transport.ToolCallResult{}, nil
			})
			var classified *apperrors.Error
			if !errors.As(err, &classified) || classified.ExitCode() != 3 || strings.Contains(err.Error(), "unknown") {
				t.Fatalf("want flag validation, got %v", err)
			}
		})
	}
}

func TestCrossPlatformCoverageContextRefreshChangeViewsContinueEmptyPage(t *testing.T) {
	for _, view := range []string{"pending", "history"} {
		t.Run(view, func(t *testing.T) {
			calls := 0
			got, err := runContextRefreshTest(t, []string{"source", "log", "--context-set", "set-a", "--view", view}, func(tool string, args map[string]any) (transport.ToolCallResult, error) {
				calls++
				if tool != "context_source_change_list" || args["contextSetId"] != "set-a" || args["view"] != strings.ToUpper(view) || args["pageSize"] != 20 {
					t.Fatalf("change request: %s %v", tool, args)
				}
				if calls == 1 {
					return contextTestResult(t, map[string]any{"items": []any{}, "hasMore": true, "nextCursor": "opaque"}), nil
				}
				if calls != 2 || args["cursor"] != "opaque" {
					t.Fatalf("cursor not forwarded: %v", args)
				}
				return contextTestResult(t, map[string]any{"items": []any{map[string]any{"sourceScopeId": "src-a", "canRefresh": false, "disabledReason": "SOURCE_UNAVAILABLE"}}, "hasMore": false}), nil
			})
			if err != nil || calls != 2 || got["outcome"] != "success" {
				t.Fatalf("change list: %v %v", got, err)
			}
			data := got["data"].(map[string]any)
			pages := data["pages"].([]any)
			if data["complete"] != true || len(pages) != 2 || pages[1].(map[string]any)["items"].([]any)[0].(map[string]any)["disabledReason"] != "SOURCE_UNAVAILABLE" {
				t.Fatalf("lost readiness fields: %v", data)
			}
		})
	}
}

func TestCrossPlatformCoverageContextRefreshSourceAcceptedIsPending(t *testing.T) {
	got, err := runContextRefreshTest(t, []string{"source", "refresh", "--context-set", "set-a", "--source-id", "src-a"}, func(tool string, args map[string]any) (transport.ToolCallResult, error) {
		if tool != "context_source_change_refresh" || !reflect.DeepEqual(args, map[string]any{"contextSetId": "set-a", "sourceScopeId": "src-a"}) {
			t.Fatalf("source-level refresh: %s %v", tool, args)
		}
		return contextTestResult(t, map[string]any{"accepted": true, "submittedEventCount": nil}), nil
	})
	if err != nil || got["outcome"] != "pending" {
		t.Fatalf("acceptance is not completion: %v %v", got, err)
	}
}

func TestCrossPlatformCoverageContextRefreshPropagatesBusinessFailures(t *testing.T) {
	for _, path := range []string{"stat --view metadata", "task watch update --enabled=true --interval-minutes 60", "source log --view pending", "source refresh --source-id src-a"} {
		t.Run(path, func(t *testing.T) {
			_, err := runContextRefreshTest(t, append(strings.Fields(path), "--context-set", "set-a"), func(string, map[string]any) (transport.ToolCallResult, error) {
				return contextTestResult(t, map[string]any{"success": false, "errorCode": "SOURCE_UNAVAILABLE", "errorMsg": "subscription unavailable"}), nil
			})
			if err == nil || !strings.Contains(err.Error(), "subscription unavailable") {
				t.Fatalf("business failure was hidden: %v", err)
			}
		})
	}
}

func TestCrossPlatformCoverageContextRefreshSchemaDiscoverability(t *testing.T) {
	root := newECTrialTestRoot()
	for _, name := range []string{"set_get", "source_change_list", "source_change_refresh"} {
		t.Run(name, func(t *testing.T) {
			tool := schemaContractPayloadForBoundCanonicals(t, root, "ec."+name).Tools["ec."+name]
			if tool["availability"] != "available" || tool["result"] == nil {
				t.Fatalf("missing discoverable contract: %v", tool)
			}
			if strings.Contains(name, "refresh") && tool["confirmation"] != "user_required" {
				t.Fatalf("write confirmation missing: %v", tool)
			}
		})
	}
}

func TestCrossPlatformCoverageContextUnifiedCommandRegistration(t *testing.T) {
	root := newContextCommandWithRuntime(&contextRuntime{})
	statCount := 0
	for _, command := range root.Commands() {
		if command.Name() == "stat" {
			statCount++
		}
	}
	if statCount != 1 {
		t.Fatalf("stat must have one executable declaration, got %d", statCount)
	}
	for _, path := range []string{"stat", "space edit", "refresh", "task watch update", "archive", "rm", "acl get", "acl ls", "mcp set", "source log", "source refresh"} {
		t.Run(path, func(t *testing.T) {
			parts := strings.Fields(path)
			leaf, remaining, err := root.Find(parts)
			if err != nil || len(remaining) != 0 || leaf.Name() != parts[len(parts)-1] {
				t.Fatalf("unified command %q missing: leaf=%v remaining=%v error=%v", path, leaf, remaining, err)
			}
		})
	}
}

func TestCrossPlatformCoverageContextRefreshDefaultAndCombinedPolicy(t *testing.T) {
	for _, flags := range []string{"--enabled=true --interval-minutes 43200", "--platform DINGTALK --source-type KNOWLEDGE_BASE --enabled=false --interval-minutes 60 --event-push-enabled=false"} {
		t.Run(flags, func(t *testing.T) {
			got, err := runContextRefreshTest(t, append([]string{"task", "watch", "update", "--context-set", "set-a"}, strings.Fields(flags)...), func(tool string, args map[string]any) (transport.ToolCallResult, error) {
				if tool == "context_set_refresh_policy" && (args["intervalMinutes"] == nil || args["enabled"] == nil) {
					t.Fatalf("schedule omitted: %v", args)
				}
				return contextTestResult(t, map[string]any{"contextSetId": "set-a", "generation": 5}), nil
			})
			if err != nil || got["outcome"] != "success" {
				t.Fatalf("policy update: %v %v", got, err)
			}
		})
	}
}

func TestCrossPlatformCoverageContextRefreshPolicyRetryKeepsGenerationAndKey(t *testing.T) {
	var writes []map[string]any
	reads := 0
	got, err := runContextRefreshTest(t, []string{"task", "watch", "update", "--context-set", "set-a", "--enabled=true", "--interval-minutes", "60"}, func(tool string, args map[string]any) (transport.ToolCallResult, error) {
		if tool == "context_set_metadata_get" {
			reads++
			return contextTestResult(t, map[string]any{"contextSetId": "set-a", "generation": 4}), nil
		}
		copyArgs := make(map[string]any, len(args))
		for key, value := range args {
			copyArgs[key] = value
		}
		writes = append(writes, copyArgs)
		if len(writes) == 1 {
			return transport.ToolCallResult{}, apperrors.NewAPI("unknown execution", apperrors.WithReason("published_mcp_execution_unknown"))
		}
		return contextTestResult(t, map[string]any{"contextSetId": "set-a", "generation": 5}), nil
	})
	if err != nil || got["outcome"] != "success" || reads != 1 || len(writes) != 2 || !reflect.DeepEqual(writes[0], writes[1]) {
		t.Fatalf("retry changed request: result=%v err=%v reads=%d writes=%v", got, err, reads, writes)
	}
}

func TestCrossPlatformCoverageContextRefreshRejectsInvalidConfigReceipts(t *testing.T) {
	for _, payload := range []map[string]any{{"contextSetId": "another", "generation": 4}, {"contextSetId": "set-a"}, {"contextSetId": "set-a", "generation": -1}, {"contextSetId": "set-a", "generation": 1.5}} {
		t.Run(stringMapValue(payload, "contextSetId")+"-"+string(mustContextRefreshJSON(t, payload)), func(t *testing.T) {
			_, err := runContextRefreshTest(t, []string{"stat", "--context-set", "set-a"}, func(string, map[string]any) (transport.ToolCallResult, error) {
				return contextTestResult(t, payload), nil
			})
			if err == nil || !strings.Contains(err.Error(), "generation") {
				t.Fatalf("invalid config accepted: %v", err)
			}
		})
	}
}

func mustContextRefreshJSON(t *testing.T, value any) []byte {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestCrossPlatformCoverageContextRefreshRejectsPolicyReceiptAndFailure(t *testing.T) {
	for _, payload := range []map[string]any{{"contextSetId": "set-a"}, {"success": false, "errorCode": "VERSION_CONFLICT", "errorMsg": "stale generation"}} {
		t.Run(string(mustContextRefreshJSON(t, payload)), func(t *testing.T) {
			calls := 0
			_, err := runContextRefreshTest(t, []string{"task", "watch", "update", "--context-set", "set-a", "--enabled=true", "--interval-minutes", "60"}, func(tool string, args map[string]any) (transport.ToolCallResult, error) {
				calls++
				if tool == "context_set_metadata_get" {
					return contextTestResult(t, map[string]any{"contextSetId": "set-a", "generation": 4}), nil
				}
				return contextTestResult(t, payload), nil
			})
			if err == nil || calls != 2 {
				t.Fatalf("policy failure hidden or retried: calls=%d err=%v", calls, err)
			}
		})
	}
}

func TestCrossPlatformCoverageContextRefreshRejectsUnacceptedRefresh(t *testing.T) {
	for _, payload := range []map[string]any{{"accepted": false}, {"accepted": "true"}, {"status": "OK"}} {
		t.Run(string(mustContextRefreshJSON(t, payload)), func(t *testing.T) {
			_, err := runContextRefreshTest(t, []string{"source", "refresh", "--context-set", "set-a", "--source-id", "src-a"}, func(string, map[string]any) (transport.ToolCallResult, error) {
				return contextTestResult(t, payload), nil
			})
			if err == nil {
				t.Fatal("unaccepted refresh reported as pending")
			}
		})
	}
}

func TestCrossPlatformCoverageContextRefreshSourceDoesNotRetryUnknownExecution(t *testing.T) {
	calls := 0
	want := apperrors.NewAPI("unknown execution", apperrors.WithReason("published_mcp_execution_unknown"))
	_, err := runContextRefreshTest(t, []string{"source", "refresh", "--context-set", "set-a", "--source-id", "src-a"}, func(string, map[string]any) (transport.ToolCallResult, error) {
		calls++
		return transport.ToolCallResult{}, want
	})
	if !errors.Is(err, want) || calls != 1 {
		t.Fatalf("non-idempotent retry: calls=%d err=%v", calls, err)
	}
}

func TestCrossPlatformCoverageContextRefreshPaginationFailureIsPartial(t *testing.T) {
	for _, kind := range []string{"network", "missing-hasMore", "missing-items", "repeated-cursor", "empty-cursor", "page-limit"} {
		t.Run(kind, func(t *testing.T) {
			calls := 0
			got, err := runContextRefreshTest(t, []string{"source", "log", "--context-set", "set-a", "--view", "pending"}, func(string, map[string]any) (transport.ToolCallResult, error) {
				calls++
				if calls == 1 {
					return contextTestResult(t, map[string]any{"items": []any{}, "hasMore": true, "nextCursor": "next"}), nil
				}
				switch kind {
				case "network":
					return transport.ToolCallResult{}, errors.New("network interrupted")
				case "missing-hasMore":
					return contextTestResult(t, map[string]any{"items": []any{}}), nil
				case "missing-items":
					return contextTestResult(t, map[string]any{"hasMore": false}), nil
				case "repeated-cursor":
					return contextTestResult(t, map[string]any{"items": []any{}, "hasMore": true, "nextCursor": "next"}), nil
				case "empty-cursor":
					return contextTestResult(t, map[string]any{"items": []any{}, "hasMore": true}), nil
				default:
					return contextTestResult(t, map[string]any{"items": []any{}, "hasMore": true, "nextCursor": strings.Repeat("n", calls)}), nil
				}
			})
			if err != nil || got["outcome"] != "partial_failure" {
				t.Fatalf("incomplete pages claimed success: %v %v", got, err)
			}
			data := got["data"].(map[string]any)
			if len(data["unknown"].([]any)) != 1 || len(data["succeeded"].([]any)) != 1 {
				t.Fatalf("partial data lost: %v", data)
			}
		})
	}
}

func TestCrossPlatformCoverageContextRefreshRejectsMalformedFirstPage(t *testing.T) {
	_, err := runContextRefreshTest(t, []string{"source", "log", "--context-set", "set-a", "--view", "pending"}, func(string, map[string]any) (transport.ToolCallResult, error) {
		return contextTestResult(t, map[string]any{"hasMore": false}), nil
	})
	if err == nil {
		t.Fatal("malformed page became empty success")
	}
}

func TestCrossPlatformCoverageContextRefreshCustomCursorAndSize(t *testing.T) {
	got, err := runContextRefreshTest(t, []string{"source", "log", "--context-set", "set-a", "--view", "history", "--page-size", "100", "--cursor", "opaque"}, func(_ string, args map[string]any) (transport.ToolCallResult, error) {
		if args["cursor"] != "opaque" || args["pageSize"] != 100 {
			t.Fatalf("cursor/size: %v", args)
		}
		return contextTestResult(t, map[string]any{"items": []any{}, "hasMore": false}), nil
	})
	if err != nil || got["outcome"] != "success" {
		t.Fatalf("custom cursor: %v %v", got, err)
	}
}

func TestCrossPlatformCoverageContextRefreshDryRunNeverConnects(t *testing.T) {
	for _, path := range []string{"stat", "task watch update --enabled=true --interval-minutes 60", "source log --view pending", "source refresh --source-id src-a"} {
		t.Run(path, func(t *testing.T) {
			got, err := runContextRefreshTest(t, append(strings.Fields(path), "--context-set", "set-a"), nil, func(r *contextRuntime) {
				r.flags = &GlobalFlags{DryRun: true}
				r.sessionFn = func(context.Context, string, []string) (contextSession, error) {
					t.Fatal("dry run connected")
					return contextSession{}, nil
				}
			})
			if err != nil || got["data"].(map[string]any)["executed"] != false {
				t.Fatalf("dry run: %v %v", got, err)
			}
		})
	}
}

func TestCrossPlatformCoverageContextRefreshSessionErrorsPropagate(t *testing.T) {
	for _, path := range []string{"stat", "task watch update --enabled=true --interval-minutes 60", "source log --view pending", "source refresh --source-id src-a"} {
		t.Run(path, func(t *testing.T) {
			want := errors.New("session unavailable")
			_, err := runContextRefreshTest(t, append(strings.Fields(path), "--context-set", "set-a"), nil, func(r *contextRuntime) {
				r.sessionFn = func(context.Context, string, []string) (contextSession, error) { return contextSession{}, want }
			})
			if !errors.Is(err, want) {
				t.Fatalf("session error: %v", err)
			}
		})
	}
}

func TestCrossPlatformCoverageContextRefreshWriteRequiresConfirmation(t *testing.T) {
	for _, path := range []string{"task watch update --enabled=true --interval-minutes 60", "source refresh --source-id src-a"} {
		t.Run(path, func(t *testing.T) {
			command := newContextCommandWithRuntime(&contextRuntime{sessionFn: func(context.Context, string, []string) (contextSession, error) {
				t.Fatal("unconfirmed write reached MCP")
				return contextSession{}, nil
			}})
			command.SetIn(strings.NewReader("no\n"))
			command.SetOut(&bytes.Buffer{})
			command.SetErr(&bytes.Buffer{})
			command.SetArgs(append(strings.Fields(path), "--context-set", "set-a"))
			if err := corecmd.ExecuteForTest(command); err == nil {
				t.Fatal("unconfirmed write accepted")
			}
		})
	}
}

func TestCrossPlatformCoverageContextDatasetSourceOperations(t *testing.T) {
	const datasetID = "98a997be-739f-4e99-85df-bcb8cc687de3"
	const progress = "dws ec item status --context-set " + datasetID
	for _, tc := range []struct {
		command []string
		next    string
	}{
		{[]string{"source", "status", "--wait"}, progress + " --scope space"},
		{[]string{"source", "status", "--source-id", "src-a"}, progress + " --source-id src-a"},
		{[]string{"source", "log", "--view", "pending"}, progress + " --scope space"},
		{[]string{"source", "refresh", "--source-id", "src-a"}, progress + " --source-id src-a"},
	} {
		t.Run(strings.Join(tc.command, " "), func(t *testing.T) {
			args := append(append([]string{}, tc.command...), "--context-set", datasetID)
			_, err := runContextRefreshTest(t, args, func(string, map[string]any) (transport.ToolCallResult, error) {
				t.Fatal("Dataset request reached the MCP tool")
				return transport.ToolCallResult{}, nil
			})
			var converted *apperrors.Error
			if !errors.As(err, &converted) || converted.Reason != "context_dataset_operation_unavailable" || !reflect.DeepEqual(converted.Actions, []string{tc.next}) {
				t.Fatalf("wrong Dataset error and progress guidance: %#v", converted)
			}
		})
	}
	if got := contextStatusNextCommand(datasetID, []string{"src-a", "src-b"}); got != progress+" --scope space" {
		t.Fatalf("multiple Dataset sources should lead to the space progress view: %q", got)
	}
}
