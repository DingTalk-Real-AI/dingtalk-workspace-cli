// Copyright 2026 Alibaba Group
// SPDX-License-Identifier: Apache-2.0

package helpers

import (
	"errors"
	"testing"

	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/pkg/edition"
)

func TestCrossPlatformCoverageAitableRunnerRefusals(t *testing.T) {
	for _, reason := range []string{"mcp_tool_error", "business_error"} {
		err := &apperrors.Error{
			Category: apperrors.CategoryAPI, Operation: "tools/call", ServerKey: "aitable",
			Reason: reason, ServerDiag: apperrors.ServerDiagnostics{ServerErrorCode: "402"},
			Details: map[string]any{"stage": "form_preflight", "operationExecuted": false, "uid": "private"},
		}
		got, definite := ClassifyAitableFormSubmitError(err)
		rejected := got.(*apperrors.Error)
		if !definite || rejected.ExecutionStarted == nil || *rejected.ExecutionStarted || !rejected.RetryableSet || rejected.Retryable ||
			rejected.ServerDiag.ServerErrorCode != "402" || len(rejected.Details) != 2 || rejected.Details["operation_executed"] != false ||
			rejected.Details["stage"] != "form_preflight" || err.ExecutionStarted != nil || len(err.Details) != 3 {
			t.Fatalf("runner refusal was lost or mutated: %#v / %#v", rejected, err)
		}
		for _, change := range []func(*apperrors.Error){
			func(e *apperrors.Error) { e.ExecutionStarted = new(true) },
			func(e *apperrors.Error) { e.ServerDiag.Unknown = new(true) },
			func(e *apperrors.Error) { e.ServerDiag.Outcome = "unknown" },
			func(e *apperrors.Error) { e.ServerDiag.ExecutionStarted = new(true) },
			func(e *apperrors.Error) {
				e.Details = map[string]any{"stage": "form_preflight", "operationExecuted": "false"}
			},
			func(e *apperrors.Error) { e.Details = map[string]any{"stage": "submit", "operationExecuted": false} },
		} {
			ambiguous := *err
			change(&ambiguous)
			if orig, certain := ClassifyAitableFormSubmitError(&ambiguous); certain || orig != &ambiguous {
				t.Fatalf("ambiguous result became a refusal: %#v", orig)
			}
		}
		err.ServerDiag.ServerErrorCode = "INVALID_BASE_ID"
		err.ServerDiag.TraceID = "fixture-trace"
		err.ServerDiag.TechnicalDetail = "private"
		creation := aitableCreateCallError("create_fields", nil, err).(*apperrors.Error)
		if creation.Reason != "create_fields_rejected" || creation.ExecutionStarted == nil || *creation.ExecutionStarted || creation.Retryable ||
			creation.ServerDiag.TraceID != "fixture-trace" || creation.ServerDiag.TechnicalDetail != "" || creation.Details != nil || creation.Cause != nil {
			t.Fatalf("lost create refusal: %#v", creation)
		}
		err.ExecutionStarted = new(false)
		err.ServerDiag.Unknown = new(true)
		assertAitableCreateUnknown(t, aitableCreateCallError("create_fields", nil, err))
	}
}

func TestCrossPlatformCoverageAitableDirectToolCode(t *testing.T) {
	denied := &apperrors.Error{Category: apperrors.CategoryAPI, Operation: "tools/call", ServerKey: "aitable-helper",
		Reason: "mcp_tool_error", ServerDiag: apperrors.ServerDiagnostics{ServerErrorCode: "BASE_ACCESS_DENIED"}}
	if AitableToolErrorCode(denied) != "BASE_ACCESS_DENIED" {
		t.Fatal("lost directory denial")
	}
	for _, change := range []func(*apperrors.Error){
		func(e *apperrors.Error) { e.Category = apperrors.CategoryAuth },
		func(e *apperrors.Error) { e.ServerKey = "other" },
		func(e *apperrors.Error) { e.Operation = "tools/list" },
		func(e *apperrors.Error) { e.Reason = "upstream_execution_timeout" },
		func(e *apperrors.Error) { e.Cause = denied },
	} {
		other := *denied
		change(&other)
		if AitableToolErrorCode(&other) != "" {
			t.Fatalf("accepted unrelated denial: %#v", other)
		}
	}
}

func TestCrossPlatformCoverageFormSubmitProjectsPrewriteDetails(t *testing.T) {
	const text = `{"status":"error","error":{"code":"402","details":{"stage":"form_preflight","operationExecuted":false,"uid":"private"}}}`
	caller := &aitableTestCaller{responses: []string{text}}
	out, err := keyedFormTestCommand(t, caller, "submit", `--value={"f":"answer"}`)
	var refusal *CLIError
	if out != nil || len(caller.calls) != 1 || !errors.As(err, &refusal) || refusal.ServerCode != "402" ||
		len(refusal.Details) != 2 || refusal.Details["operation_executed"] != false || refusal.Details["stage"] != "form_preflight" {
		t.Fatalf("ordinary submit lost its preflight evidence: %#v, %v, %#v", out, err, caller.calls)
	}
	response := &edition.ToolResult{Content: []edition.ContentBlock{{Type: "text", Text: text}}}
	for _, target := range []struct{ server, tool string }{
		{"aitable", "submit_form"}, {"aitable", "create_records"}, {"other", "submit_form"},
	} {
		_, err := parseMCPToolTextResult(target.server, target.tool, response, nil)
		rejected, ok := err.(*CLIError)
		if !ok || rejected.ServerCode != "402" || rejected.Message != text || rejected.Details != nil {
			t.Fatalf("shared parser changed for %s/%s: %v", target.server, target.tool, err)
		}
		if target.server == "aitable" && target.tool == "submit_form" {
			got, definite := ClassifyAitableFormSubmitError(err)
			projected := got.(*CLIError)
			if !definite || rejected.Details != nil || len(projected.Details) != 2 || projected.Details["stage"] != "form_preflight" ||
				projected.Details["operation_executed"] != false {
				t.Fatalf("unexpected form details: %#v", projected.Details)
			}
		}
	}
	for _, err := range []error{
		errors.New("connection closed"), &CLIError{Code: CodeAuthTokenExpired, Message: text},
		&CLIError{Code: CodeMCPToolError, ServerCode: "402", Message: "not JSON"},
		&CLIError{Code: CodeMCPToolError, ServerCode: "2006", Message: text},
	} {
		if got, definite := ClassifyAitableFormSubmitError(err); got != err || definite {
			t.Fatalf("non-matching refusal reclassified: %v", err)
		}
	}
}

func TestCrossPlatformCoverageFormHideErrorPreservesCause(t *testing.T) {
	source := &CLIError{Code: CodeMCPToolError, ServerCode: "600", Message: "cannot hide"}
	got := AitableFormHideError(source)
	var diagnostic interface{ LegacyServerErrorCode() string }
	if !errors.Is(got, source) || !errors.As(got, &diagnostic) || diagnostic.LegacyServerErrorCode() != "600" {
		t.Fatalf("legacy hide refusal lost its cause or upstream code: %v", got)
	}
	for _, other := range []error{nil, &CLIError{Code: CodeAuthTokenExpired, ServerCode: "600"}, &CLIError{Code: CodeMCPToolError, ServerCode: "500"}} {
		if AitableFormHideError(other) != other {
			t.Fatalf("non-hide rejection changed: %v", other)
		}
	}
}
