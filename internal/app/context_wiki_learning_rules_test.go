// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package app

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/transport"
)

func TestCrossPlatformCoverageContextWikiLearningRulesCommands(t *testing.T) {
	file := filepath.Join(t.TempDir(), "article.txt")
	if err := os.WriteFile(file, []byte("# Test"), 0600); err != nil {
		t.Fatal(err)
	}

	const ruleJSON = `{"wikiInstructions":" 规则\n🧭 ","wikiDirectoryInstructions":"保留目录"}`
	rules := map[string]any{"wikiInstructions": " 规则\n🧭 ", "wikiDirectoryInstructions": "保留目录"}
	for _, tc := range []struct {
		name, tool string
		argv       []string
		wantRules  map[string]any
	}{
		{"create", contextCompleteCreateTool, []string{"mkdir", "--name", "规则空间", "--space-type", "PERSONAL", "--wiki-learning-instructions", ruleJSON}, rules},
		{"put-create", contextCompleteCreateTool, []string{"put", "--name", "规则空间", "--file", file, "--wiki-learning-instructions", ruleJSON}, rules},
		{"edit", contextSetProfileUpdateTool, []string{"space", "edit", "--context-set", "cs-test", "--wiki-learning-instructions", ruleJSON}, rules},
		{"clear", contextSetProfileUpdateTool, []string{"space", "edit", "--context-set", "cs-test", "--wiki-learning-instructions", "{}"}, map[string]any{}},
		{"omit", contextSetProfileUpdateTool, []string{"space", "edit", "--context-set", "cs-test", "--description", ""}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var writes int
			// Stop at the write to inspect its exact payload; uploading bytes is covered separately.
			stop := apperrors.NewAPI("fixture write")
			r := &contextRuntime{sessionFn: func(context.Context, string, []string) (contextSession, error) {
				return contextSession{invoke: func(_ context.Context, tool string, args map[string]any) (transport.ToolCallResult, error) {
					if tool == "context_file_capabilities" {
						return contextTestResult(t, contextTestCapabilities()), nil
					}
					writes++
					if tool != tc.tool || (tc.wantRules == nil && args[contextWikiRulesKey] != nil) ||
						(tc.wantRules != nil && !reflect.DeepEqual(args[contextWikiRulesKey], tc.wantRules)) {
						t.Fatalf("unexpected %s arguments: %v", tool, args)
					}
					if tc.name == "create" && args["tenantId"] != "pc" {
						t.Fatalf("wrong personal tenant: %v", args)
					}
					return transport.ToolCallResult{}, stop
				}}, nil
			}}
			root := newContextCommandWithRuntime(r)
			root.SetIn(strings.NewReader("yes\n"))
			root.SetArgs(tc.argv)
			if err := corecmd.ExecuteForTest(root); !errors.Is(err, stop) || writes != 1 {
				t.Fatalf("expected one write and its error, got %d, %v", writes, err)
			}
		})
	}

	t.Run("stat", func(t *testing.T) {
		fixture := contextManagementFixture{respond: func(tool string, args map[string]any) (transport.ToolCallResult, error) {
			return contextTestResult(t, map[string]any{"success": true, "result": map[string]any{
				"contextSetId": "cs-test", "generation": 1, contextWikiRulesKey: rules,
			}}), nil
		}}
		result, err := fixture.run(t, false, "stat", "--context-set", "cs-test")
		if err != nil {
			t.Fatal(err)
		}
		if data, _ := result["data"].(map[string]any); !reflect.DeepEqual(data[contextWikiRulesKey], rules) {
			t.Fatalf("metadata lost rules: %v", result)
		}
	})
}

func TestCrossPlatformCoverageContextWikiLearningRulesValidation(t *testing.T) {
	for _, raw := range []string{"null", "[]", "{}", `{"extra":"x"}`, `{"wikiInstructions":null}`,
		`{"wikiInstructions":1}`, `{"wikiPageInstructions":"x\u0000y"}`, `{"wikiInstructions":"a","wikiInstructions":"b"}`} {
		_, err := contextParseWikiRules(raw)
		if (err == nil) != (raw == "{}") {
			t.Errorf("validation of %q: %v", raw, err)
		}
	}
	for _, tool := range []string{contextCompleteCreateTool, contextSetProfileUpdateTool} {
		t.Run(tool, func(t *testing.T) {
			props := map[string]any{}
			schema := map[string]any{"type": "object", "properties": props}
			validate := contextPublishedInputValidator(tool)
			args := map[string]any{}
			if err := validate(args, schema); err != nil {
				t.Fatalf("an ordinary request must remain available: %v", err)
			}
			args[contextWikiRulesKey] = map[string]any{"wikiInstructions": "规则"}
			var typed *apperrors.Error
			err := validate(args, schema)
			if !errors.As(err, &typed) || typed.Reason != "context_wiki_learning_instructions_contract_unavailable" ||
				typed.ExecutionStarted == nil || *typed.ExecutionStarted {
				t.Fatalf("legacy schema gate: %v", err)
			}
			props[contextWikiRulesKey] = map[string]any{"type": "object", "properties": map[string]any{
				"wikiInstructions": map[string]any{"type": "string"},
			}}
			if err := validate(args, schema); err != nil {
				t.Fatalf("advertised object rejected: %v", err)
			}
		})
	}
}

func TestCrossPlatformCoverageContextServiceFailureReportEvidence(t *testing.T) {
	root := newContextCommandWithRuntime(&contextRuntime{})
	if !strings.Contains(root.Long, contextServiceFailureReportGuidance) {
		t.Fatal("EC help is missing its report instructions")
	}
	f := contextManagementFixture{respond: func(string, map[string]any) (transport.ToolCallResult, error) {
		return contextTestResult(t, map[string]any{
			"success": false, "errorCode": "DEPENDENCY_UNAVAILABLE", "errorMsg": "Wiki backend unavailable",
			"traceId": "fixture-hsf-trace", "requestId": "fixture-request", "errorStage": "ROUTE_PLANNING",
		}), nil
	}}
	_, err := f.run(t, false, "stat", "--context-set", "cs-test")
	if err == nil {
		t.Fatal("expected a service failure")
	}
	response, encodeErr := json.Marshal(output.NewFailureEnvelope(errorInfoFromExecutionError(err)))
	if encodeErr != nil {
		t.Fatal(encodeErr)
	}
	var result struct {
		Error struct {
			TraceID string         `json:"trace_id"`
			Code    string         `json:"upstream_code"`
			Stage   string         `json:"stage"`
			Details map[string]any `json:"details"`
			Hint    string         `json:"hint"`
		} `json:"error"`
	}
	if json.Unmarshal(response, &result) != nil || result.Error.TraceID != "fixture-hsf-trace" ||
		result.Error.Code != "DEPENDENCY_UNAVAILABLE" || result.Error.Stage != "ROUTE_PLANNING" ||
		result.Error.Details["mcp_tool"] != contextSetMetadataTool || !strings.Contains(result.Error.Hint, "执行报告") {
		t.Fatalf("missing report evidence: %s (%v)", response, err)
	}
	if got := contextBusinessTraceID(map[string]any{"requestId": "only-a-request"}); got != "" {
		t.Fatalf("request ID was mislabeled as trace ID: %q", got)
	}
}
