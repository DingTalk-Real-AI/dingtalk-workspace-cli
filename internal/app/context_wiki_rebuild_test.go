// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package app

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/transport"
)

func TestCrossPlatformCoverageContextWikiRebuild(t *testing.T) {
	const id = "98a997be-739f-4e99-85df-bcb8cc687de3"
	const task, key = "rebuild-task", "stable-request"
	const trace = "synthetic-trace"
	denied := apperrors.NewAPI("无权访问", apperrors.WithReason("context_permission_denied"))
	start := []string{"wiki", "rebuild", "--context-set", id, "--request-id", key}
	query := []string{"wiki", "rebuild-status", "--context-set", id, "--task-id", task}
	queryCommand := "dws ec wiki rebuild-status --context-set " + id + " --task-id " + task + " --format json"
	retryCommand := "dws ec wiki rebuild --context-set " + id + " --request-id " + key + " --format json"

	for _, tc := range []struct {
		name, status, outcome, cliOutcome, reason, code string
		submit, flat, mismatched, empty                 bool
		callErr                                         error
	}{
		{name: "submission accepted", submit: true, status: "QUEUED", outcome: "PENDING", cliOutcome: "pending"},
		{name: "running", flat: true, status: "RUNNING", outcome: "PENDING", cliOutcome: "pending"},
		{name: "replaced", status: "SUCCEEDED", outcome: "REPLACED", cliOutcome: "success"},
		{name: "not replaced", status: "SUCCEEDED", outcome: "PENDING", reason: "context_wiki_rebuild_unconfirmed"},
		{name: "incomplete", status: "SUCCEEDED", outcome: "INCOMPLETE", reason: "context_wiki_rebuild_failed", code: "BUILD_INCOMPLETE"},
		{name: "unconfirmed", status: "SUCCEEDED", outcome: "UNCONFIRMED", reason: "context_wiki_rebuild_unconfirmed", code: "OUTCOME_UNKNOWN"},
		{name: "failed", flat: true, status: "FAILED", outcome: "INCOMPLETE", reason: "context_wiki_rebuild_failed", code: "BUILD_FAILED"},
		{name: "unavailable sources", status: "FAILED", outcome: "INCOMPLETE", reason: "context_wiki_rebuild_failed", code: "InvalidReuildSources"},
		{name: "cancelled", status: "CANCELLED", outcome: "PENDING", reason: "context_wiki_rebuild_failed"},
		{name: "wrong task", mismatched: true, status: "SUCCEEDED", outcome: "REPLACED", reason: "context_wiki_rebuild_receipt_mismatch"},
		{name: "wrong request", submit: true, mismatched: true, status: "SUCCEEDED", outcome: "REPLACED", reason: "context_wiki_rebuild_receipt_mismatch"},
		{name: "missing tool", submit: true, reason: "context_wiki_rebuild_contract_unavailable", callErr: apperrors.NewValidation("missing", apperrors.WithReason("published_mcp_tool_not_found"))},
		{name: "transport result unknown", submit: true, reason: "published_mcp_execution_unknown", callErr: apperrors.NewAPI("lost", apperrors.WithReason("published_mcp_execution_unknown"), apperrors.WithCause(context.DeadlineExceeded))},
		{name: "rules too large", submit: true, reason: "context_business_error", code: "INVALID_ARGUMENT"},
		{name: "submission denied", submit: true, reason: "context_permission_denied", callErr: denied},
		{name: "readback denied", reason: "context_permission_denied", callErr: denied},
		{name: "empty wrapped readback", empty: true, reason: "context_empty_response"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			argv, wantTool := query, contextWikiRebuildStatusTool
			wantArgs := map[string]any{"contextSetId": id, "taskId": task}
			if tc.submit {
				argv, wantTool = start, contextWikiRebuildTool
				wantArgs = map[string]any{"contextSetId": id, "requestId": key}
			}
			calls := 0
			got, err := runContextRefreshTest(t, argv, nil, func(runtime *contextRuntime) {
				runtime.sessionFn = func(_ context.Context, mcpID string, scope []string) (contextSession, error) {
					if mcpID != contextSourceMCPID || !reflect.DeepEqual(scope, []string{id}) {
						t.Fatalf("unexpected scope: %s %v", mcpID, scope)
					}
					return contextSession{invoke: func(_ context.Context, tool string, args map[string]any) (transport.ToolCallResult, error) {
						calls++
						if tool != wantTool || !reflect.DeepEqual(args, wantArgs) {
							t.Fatalf("unexpected request: %s %v", tool, args)
						}
						if tc.callErr != nil {
							return transport.ToolCallResult{}, tc.callErr
						}
						if tc.empty {
							return contextTestResult(t, map[string]any{"success": true, "result": map[string]any{}}), nil
						}
						if tc.reason == "context_business_error" {
							return contextTestResult(t, map[string]any{"success": false, "errorCode": tc.code, "traceId": trace}), nil
						}
						receipt := map[string]any{"contextSetId": id, "taskId": task, "requestId": key, "status": tc.status,
							"outcome": tc.outcome, "errorCode": tc.code, "revision": 11, "totalSteps": 8, "completedSteps": 4}
						if tc.mismatched {
							receipt["taskId"], receipt["requestId"] = "other-task", "other-request"
						}
						if tc.flat {
							receipt["success"], receipt["traceId"] = true, trace
							return contextTestResult(t, receipt), nil
						}
						return contextTestResult(t, map[string]any{"success": true, "result": receipt, "traceId": trace}), nil
					}}, nil
				}
			})
			if calls != 1 {
				t.Fatalf("got %d invocations, want one", calls)
			}
			if tc.reason != "" {
				var failure *apperrors.Error
				if !errors.As(err, &failure) || failure.Reason != tc.reason || failure.ServerDiag.ServerErrorCode != tc.code {
					t.Fatalf("expected %q/%q, got %#v", tc.reason, tc.code, err)
				}
				if tc.callErr == denied && (!errors.Is(err, denied) ||
					!reflect.DeepEqual(failure.Actions, []string{"dws ec wiki ls --context-set " + id + " --format json"})) {
					t.Fatalf("permission failure changed: %#v", failure)
				}
				if tc.reason == "context_wiki_rebuild_unconfirmed" || tc.reason == "context_wiki_rebuild_failed" {
					actions := []string{queryCommand}
					if tc.code == "InvalidReuildSources" {
						actions = []string{"dws ec source ls --context-set " + id + " --format json", queryCommand}
					}
					if !reflect.DeepEqual(failure.Actions, actions) || failure.Details["status"] != tc.status || failure.Details["taskId"] != task || failure.ServerDiag.TraceID != trace || failure.ExitCode() != 1 {
						t.Fatalf("lost failure receipt: %#v", failure)
					}
				}
				if tc.reason == "published_mcp_execution_unknown" || tc.submit && tc.mismatched {
					if failure.Details["requestId"] != key || !reflect.DeepEqual(failure.Actions, []string{retryCommand}) ||
						!strings.Contains(failure.Hint, "请用户确认") {
						t.Fatalf("lost recovery key: %#v", failure)
					}
				}
				return
			}
			if err != nil || got["outcome"] != tc.cliOutcome {
				t.Fatalf("unexpected outcome: %v %v", got, err)
			}
			data := got["data"].(map[string]any)
			if data["completedSteps"] != float64(4) || data["totalSteps"] != float64(8) || data["revision"] != float64(11) ||
				data["taskId"] != task || data["requestId"] != key || data["traceId"] != trace || data["success"] != nil {
				t.Fatalf("invalid business receipt: %v", data)
			}
			if tc.cliOutcome == "pending" {
				op := got["meta"].(map[string]any)["operation"].(map[string]any)
				if op["next_command"] != queryCommand || op["id"] != task || op["state"] != tc.status {
					t.Fatalf("invalid operation: %v", op)
				}
			} else if data["readbackCommand"] != "dws ec tree --context-set "+id+" --format json" {
				t.Fatalf("missing readback command: %v", data)
			}
		})
	}
}

func TestCrossPlatformCoverageContextWikiRebuildPreview(t *testing.T) {
	configure := func(runtime *contextRuntime) {
		runtime.flags = &GlobalFlags{DryRun: true}
		runtime.sessionFn = func(context.Context, string, []string) (contextSession, error) {
			t.Fatal("preview or validation must not invoke MCP")
			return contextSession{}, nil
		}
	}
	start := []string{"wiki", "rebuild", "--context-set", "set-a"}
	got, err := runContextRefreshTest(t, start, nil, configure)
	if err != nil {
		t.Fatal(err)
	}
	preview := got["data"].(map[string]any)
	key := stringMapValue(preview["arguments"].(map[string]any), "requestId")
	if key == "" || preview["executed"] != false {
		t.Fatalf("preview does not retain key: %v", preview)
	}
	got, err = runContextRefreshTest(t, append(start, "--request-id", key), nil, configure)
	if err != nil || !reflect.DeepEqual(got["data"], preview) {
		t.Fatalf("preview replaced existing key: %v %v", got, err)
	}
	for _, invalid := range []string{" ", strings.Repeat("中", 81)} {
		_, err := runContextRefreshTest(t, append(start, "--request-id", invalid), nil, configure)
		var validation *apperrors.Error
		if !errors.As(err, &validation) || validation.ExitCode() != 3 {
			t.Fatalf("expected request-id validation, got %v", err)
		}
	}
	_, err = runContextRefreshTest(t, []string{"wiki", "rebuild", "--context-set", "set-a,set-b"}, nil, configure)
	var validation *apperrors.Error
	if !errors.As(err, &validation) || validation.Reason != "context_invalid_scope" {
		t.Fatalf("expected invalid scope, got %v", err)
	}
}

func TestCrossPlatformCoverageContextWikiRebuildRequiresSession(t *testing.T) {
	unavailable := errors.New("Wiki MCP session unavailable")
	_, err := runContextRefreshTest(t, []string{"wiki", "rebuild", "--context-set", "set-a"}, nil, func(runtime *contextRuntime) {
		runtime.sessionFn = func(context.Context, string, []string) (contextSession, error) {
			return contextSession{}, unavailable
		}
	})
	if !errors.Is(err, unavailable) {
		t.Fatalf("expected the session error, got %v", err)
	}
}

func TestCrossPlatformCoverageContextWikiRebuildHTTPFlow(t *testing.T) {
	const key, task = "request-a", "task-a"
	status, outcome, code := "SUCCEEDED", "REPLACED", ""
	runtime, calls := contextGuidanceHTTPFixture(t, func(tool string, args map[string]any) map[string]any {
		result := map[string]any{"contextSetId": "set-a"}
		switch tool {
		case contextSetProfileUpdateTool:
			if !reflect.DeepEqual(args["wikiLearningInstructions"], map[string]any{"wikiInstructions": "按项目组织"}) {
				t.Errorf("incorrect saved rules: %v", args)
			}
		case contextWikiRebuildTool:
			if !reflect.DeepEqual(args, map[string]any{"contextSetId": "set-a", "requestId": key}) {
				t.Errorf("incorrect submission: %v", args)
			}
			result["taskId"], result["requestId"], result["status"], result["outcome"] = task, key, "QUEUED", "PENDING"
		case contextWikiRebuildStatusTool:
			if !reflect.DeepEqual(args, map[string]any{"contextSetId": "set-a", "taskId": task}) {
				t.Errorf("incorrect query: %v", args)
			}
			result["taskId"], result["requestId"], result["status"], result["outcome"], result["errorCode"] = task, key, status, outcome, code
		default:
			t.Errorf("unexpected tool: %s", tool)
		}
		return map[string]any{"success": true, "result": result, "traceId": "synthetic-trace"}
	})
	save, exit := contextGuidanceRunRoot(t, runtime, "space", "edit", "--context-set", "set-a", "--wiki-learning-instructions", `{"wikiInstructions":"按项目组织"}`, "--yes")
	if exit != 0 || save["outcome"] != "success" || !reflect.DeepEqual(*calls, []string{contextSetProfileUpdateTool}) {
		t.Fatalf("save-only flow: %v %d %v", save, exit, *calls)
	}
	for range 2 {
		submit, exit := contextGuidanceRunRoot(t, runtime, "wiki", "rebuild", "--context-set", "set-a", "--request-id", key, "--yes")
		if exit != 0 || submit["outcome"] != "pending" || submit["data"].(map[string]any)["taskId"] != task {
			t.Fatalf("idempotent submission: %v %d", submit, exit)
		}
	}
	query := []string{"wiki", "rebuild-status", "--context-set", "set-a", "--task-id", task}
	got, exit := contextGuidanceRunRoot(t, runtime, query...)
	if exit != 0 || got["outcome"] != "success" {
		t.Fatalf("confirmed replacement: %v %d", got, exit)
	}
	status, outcome, code = "FAILED", "INCOMPLETE", "BUILD_FAILED"
	got, exit = contextGuidanceRunRoot(t, runtime, query...)
	failure, _ := got["error"].(map[string]any)
	details, _ := failure["details"].(map[string]any)
	if exit != 1 || got["outcome"] != "failure" || failure["upstream_code"] != code ||
		failure["trace_id"] != "synthetic-trace" || details["taskId"] != task || details["status"] != status {
		t.Fatalf("terminal failure receipt: %v %d", got, exit)
	}
}

func TestCrossPlatformCoverageContextWikiRebuildPortableCommands(t *testing.T) {
	unknown := apperrors.NewAPI("unknown", apperrors.WithReason("published_mcp_execution_unknown"))
	for _, value := range []string{"key&extra", "%TEMP%", "$env:TEMP", "a'b", "a\nb"} {
		args := map[string]any{"contextSetId": learningDatasetID, "requestId": value}
		failure := contextWikiRebuildSubmissionError(unknown, args).(*apperrors.Error)
		if failure.Details["requestId"] != value || len(failure.Actions) != 0 {
			t.Fatalf("unsafe recovery command or lost original key: %#v", failure)
		}
		receipt := map[string]any{"contextSetId": learningDatasetID, "requestId": value, "taskId": value, "status": "QUEUED", "outcome": "PENDING"}
		result, err := contextWikiRebuildResult(learningDatasetID, args, receipt)
		if err != nil {
			t.Fatal(err)
		}
		env, err := output.EnvelopeFromResult(result)
		if err != nil || env.Meta.Operation.ID != value || env.Meta.Operation.NextCommand != "dws ec wiki rebuild-status --help" {
			t.Fatalf("unsafe pending command or lost task: %v %v", env, err)
		}
		receipt["status"] = "FAILED"
		_, err = contextWikiRebuildResult(learningDatasetID, args, receipt)
		if err == nil || len(err.(*apperrors.Error).Actions) != 0 {
			t.Fatalf("unsafe status action: %#v", err)
		}
	}
	id := "space&extra"
	receipt := map[string]any{"contextSetId": id, "taskId": "task", "status": "SUCCEEDED", "outcome": "REPLACED", "readbackCommand": "other"}
	if _, err := contextWikiRebuildResult(id, nil, receipt); err != nil || receipt["readbackCommand"] != nil {
		t.Fatalf("unsafe readback: %v %v", receipt, err)
	}
	receipt["status"], receipt["errorCode"] = "FAILED", "InvalidReuildSources"
	_, err := contextWikiRebuildResult(id, nil, receipt)
	if err == nil || len(err.(*apperrors.Error).Actions) != 0 {
		t.Fatalf("unsafe source action: %#v", err)
	}
	invalid := apperrors.NewAPI("invalid", apperrors.WithReason("context_business_error"), apperrors.WithServerDiag(apperrors.ServerDiagnostics{ServerErrorCode: "INVALID_ARGUMENT"}))
	if got := contextWikiRebuildSubmissionError(invalid, receipt).(*apperrors.Error); len(got.Actions) != 0 {
		t.Fatalf("unsafe stat action: %#v", got)
	}
}
