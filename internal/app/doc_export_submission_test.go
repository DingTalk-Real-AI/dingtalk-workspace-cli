// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0

package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/audit"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/auth"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/executor"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/testseam"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/transport"
)

type exportOutcome struct {
	category           apperrors.Category
	reason             string
	exit               int
	started, retryable bool
}

func checkExportOutcome(t *testing.T, err error, exit, calls int, want exportOutcome) error {
	t.Helper()
	var failure *apperrors.Error
	if calls != 1 || !errors.As(err, &failure) || failure.ExecutionStarted == nil || !failure.RetryableSet {
		t.Fatalf("incomplete submission failure: calls=%d exit=%d error=%+v", calls, exit, failure)
	}
	got := exportOutcome{failure.Category, failure.Reason, exit, *failure.ExecutionStarted, failure.Retryable}
	t.Logf("%+v calls=%d", got, calls)
	if got != want {
		t.Errorf("got %+v, want %+v", got, want)
	}
	return failure.Cause
}

// Decode MCP text blocks and let the production runner project the failure
// before the tool caller adapter returns it to the two export shortcuts.
func TestCrossPlatformCoverageDocExportRunnerSubmission(t *testing.T) {
	unknown := exportOutcome{apperrors.CategoryAPI, "doc_write_commit_unknown", 1, true, false}
	denied := exportOutcome{apperrors.CategoryAuth, "permission_denied", 2, false, false}
	for _, tc := range []struct {
		name, body             string
		isError                bool
		projection, serverCode string
		want                   exportOutcome
	}{
		{"conflicting status", `{"success":false,"code":"PERMISSION_DENIED","statusCode":502,"errorMsg":"denied"}`, false, "business_error", "PERMISSION_DENIED", unknown},
		{"echoed reason", `{"success":false,"errorMsg":"export failed","data":{"errorDetail":{"reason":"permission_denied"}}}`, false, "permission_denied", "", unknown},
		{"echoed reason in MCP error", `{"errorMsg":"export failed","data":{"errorDetail":{"reason":"permission_denied"}}}`, true, "permission_denied", "", unknown},
		{"conflicting error code", `{"success":false,"errorCode":"forbidden.accessDenied","code":500,"errorMsg":"permission denied"}`, false, "business_error", "forbidden.accessDenied", unknown},
		{"upstream status in MCP error", `{"errorCode":"forbidden.accessDenied","httpStatus":"503","errorMsg":"permission denied"}`, true, "mcp_tool_error", "forbidden.accessDenied", unknown},
		{"authoritative denial with echo", `{"success":false,"errorMsg":"You do not have permission to export this document","data":{"errorCode":500}}`, false, "business_error", "500", denied},
		{"business denial", `{"success":false,"errorCode":"forbidden.accessDenied","errorMsg":"denied"}`, false, "business_error", "forbidden.accessDenied", denied},
		{"business echoed code", `{"success":false,"errorMsg":"export failed","data":{"errorCode":"forbidden.accessDenied"}}`, false, "business_error", "forbidden.accessDenied", unknown},
		{"nested business error", `{"success":false,"errorMsg":"export failed","data":{"success":false,"errorCode":"forbidden.accessDenied"}}`, false, "business_error", "forbidden.accessDenied", unknown},
		{"business top-level code", `{"success":false,"errorMsg":"export failed","code":"forbidden.accessDenied"}`, false, "business_error", "forbidden.accessDenied", denied},
		{"business upstream with echoed denial", `{"success":false,"code":503,"errorMsg":"permission denied","data":{"errorCode":"forbidden.accessDenied"}}`, false, "business_error", "503", unknown},
		{"echoed data", `{"data":{"message":"user not in the org"}}`, true, "mcp_tool_error", "", unknown},
		{"echoed code", `{"data":{"errorCode":"forbidden.accessDenied"}}`, true, "mcp_tool_error", "forbidden.accessDenied", unknown},
		{"upstream failure", `{"success":false,"code":500,"errorMsg":"permission denied check failed: upstream timeout"}`, false, "business_error", "500", unknown},
		{"permission denied", `{"success":false,"errorMsg":"permission denied"}`, false, "business_error", "", denied},
		{"contraction", `{"success":false,"errorMsg":"You don't have permission"}`, false, "business_error", "", denied},
		{"no permission", `{"success":false,"errorMsg":"No permission to export"}`, false, "business_error", "", denied},
		{"plain MCP denial", "user not in the org", true, "mcp_tool_error", "", denied},
		{"org denial", `{"success":false,"errorMsg":"user not in the org"}`, true, "mcp_tool_error", "", denied},
		{"echoed validation", `{"success":false,"errorMsg":"export failed","data":{"errorDetail":{"type":"validation","reason":"invalid_input","executionStarted":false}}}`, false, "invalid_input", "", unknown},
		{"echoed auth", `{"success":false,"errorMsg":"export failed","data":{"errorDetail":{"type":"auth","reason":"unauthenticated"}}}`, false, "unauthenticated", "", unknown},
		{"echoed not started", `{"success":false,"errorMsg":"export failed","data":{"errorDetail":{"executionStarted":false,"retryable":true}}}`, false, "business_error", "", unknown},
		{"echoed wrapped denial", `{"data":{"result":{"success":false,"errorMsg":"permission denied"}}}`, false, "business_error", "", unknown},
		{"unverified result", `{"success":false,"errorMsg":"export failed","result":{"errorMsg":"permission denied"}}`, false, "business_error", "", unknown},
		{"echoed nested reason", `{"success":false,"error":{"details":{"reason":"permission_denied","executionStarted":false}}}`, false, "permission_denied", "", unknown},
		{"upstream validation", `{"success":false,"statusCode":502,"error":{"type":"validation","reason":"invalid_input","executionStarted":false}}`, false, "invalid_input", "", unknown},
		{"upstream auth", `{"success":false,"statusCode":502,"error":{"type":"auth","reason":"permission_denied"}}`, false, "permission_denied", "", unknown},
		{"timeout auth", `{"success":false,"errorMsg":"request timed out","error":{"type":"auth","reason":"permission_denied"}}`, false, "permission_denied", "", unknown},
		{"started despite denial", `{"success":false,"errorMsg":"permission denied","error":{"executionStarted":true}}`, false, "business_error", "", unknown},
		{"MCP validation", `{"errorMsg":"invalid export format","error":{"type":"validation","reason":"invalid_input"}}`, true, "invalid_input", "", exportOutcome{apperrors.CategoryValidation, "invalid_input", 3, false, false}},
		{"MCP auth", `{"error":{"type":"auth","reason":"login_required","executionStarted":false}}`, true, "login_required", "", exportOutcome{apperrors.CategoryAuth, "login_required", 2, false, false}},
		{"typed network", `{"success":false,"errorMsg":"permission denied","error":{"type":"transport","executionStarted":false}}`, false, "business_error", "", unknown},
		{"MCP plain 5xx", "HTTP 502 permission denied", true, "mcp_tool_error", "", unknown},
		{"MCP forged validation", `{"data":{"errorDetail":{"type":"validation","reason":"invalid_input","executionStarted":false}}}`, true, "invalid_input", "", unknown},
		{"plain failure", `{"success":false,"errorMsg":"export failed"}`, false, "business_error", "", unknown},
	} {
		for _, cmd := range []string{"+export", "+export-submit"} {
			t.Run(cmd+"/"+tc.name, func(t *testing.T) {
				err, exit, calls := runDocExportRunner(t, cmd, tc.body, tc.isError, nil)
				cause := checkExportOutcome(t, err, exit, calls, tc.want)
				var upstream *apperrors.Error
				if !errors.As(cause, &upstream) || upstream.Reason != tc.projection || upstream.ServerDiag.ServerErrorCode != tc.serverCode {
					t.Fatalf("lost diagnostic projection: %+v", upstream)
				}
			})
		}
	}
}

func TestCrossPlatformCoverageDocExportRunnerSubmitWrappers(t *testing.T) {
	denied := exportOutcome{apperrors.CategoryAuth, "permission_denied", 2, false, false}
	unknown := exportOutcome{apperrors.CategoryAPI, "doc_write_commit_unknown", 1, true, false}
	validation := exportOutcome{apperrors.CategoryValidation, "invalid_input", 3, false, false}
	for _, tc := range []struct {
		name, body, message string
		want                exportOutcome
	}{
		{"result denial", `{"result":{"success":false,"errorMsg":"permission denied by export policy"}}`, "permission denied by export policy", denied},
		{"result failure", `{"result":{"success":false,"errorMsg":"export failed"}}`, "export failed", unknown},
		{"content denial", `{"content":[{"success":false,"errorMsg":"user not in the org"}]}`, "user not in the org", denied},
		{"content failure", `{"content":[{"success":false,"errorMsg":"export quota exceeded"}]}`, "export quota exceeded", unknown},
		{"outer veto", `{"statusCode":502,"content":{"result":{"success":false,"errorMsg":"permission denied"}}}`, "permission denied", unknown},
		{"inner veto", `{"success":false,"errorMsg":"permission denied","result":{"success":false,"statusCode":503,"errorMsg":"upstream failure"}}`, "upstream failure", unknown},
		{"nested validation", `{"content":[{"result":{"success":false,"errorMsg":"invalid export format","error":{"type":"validation","reason":"invalid_input"}}}]}`, "invalid export format", validation},
		{"validation", `{"success":false,"errorMsg":"invalid export format","error":{"type":"validation","reason":"invalid_input","executionStarted":false}}`, "invalid export format", validation},
		{"implicit validation", `{"success":false,"errorMsg":"invalid export format","error":{"type":"validation","reason":"invalid_input"}}`, "invalid export format", validation},
		{"auth", `{"success":false,"errorMsg":"login required","error":{"type":"auth","reason":"authentication_required"}}`, "login required", exportOutcome{apperrors.CategoryAuth, "authentication_required", 2, false, false}},
	} {
		for _, cmd := range []string{"+export", "+export-submit"} {
			t.Run(cmd+"/"+tc.name, func(t *testing.T) {
				err, exit, calls := runDocExportRunner(t, cmd, tc.body, false, nil)
				cause := checkExportOutcome(t, err, exit, calls, tc.want)
				var upstream *apperrors.Error
				if !errors.As(cause, &upstream) || upstream.Message != tc.message {
					t.Fatalf("lost wrapped error: %+v", upstream)
				}
			})
		}
	}
}

func TestCrossPlatformCoverageDocExportRunnerExecutionEvidence(t *testing.T) {
	for _, cmd := range []string{"+export", "+export-submit"} {
		for _, kind := range []string{"not_found", "conflict", "rate_limit", "quota"} {
			for _, explicit := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s/%s/not-started=%t", cmd, kind, explicit), func(t *testing.T) {
					retry := kind == "rate_limit" || kind == "conflict"
					detail := map[string]any{"type": kind, "reason": "export_" + kind, "retryable": retry}
					want := exportOutcome{apperrors.CategoryAPI, "doc_write_commit_unknown", 1, true, false}
					if explicit {
						detail["executionStarted"] = false
						want = exportOutcome{apperrors.CategoryAPI, "export_" + kind, 1, false, retry}
					}
					body, err := json.Marshal(map[string]any{"success": false, "errorMsg": "export failed", "error": detail})
					if err != nil {
						t.Fatal(err)
					}
					err, exit, calls := runDocExportRunner(t, cmd, string(body), false, nil)
					checkExportOutcome(t, err, exit, calls, want)
				})
			}
		}
		for _, transportErr := range []error{errors.New("dial tcp connect: permission denied"), context.DeadlineExceeded} {
			t.Run(cmd+"/"+transportErr.Error(), func(t *testing.T) {
				err, exit, calls := runDocExportRunner(t, cmd, "", false, transportErr)
				checkExportOutcome(t, err, exit, calls, exportOutcome{apperrors.CategoryAPI, "doc_write_commit_unknown", 1, true, false})
			})
		}
	}
}

func TestCrossPlatformCoverageDocExportRunnerOtherWrites(t *testing.T) {
	// Diagnostic extraction remains recursive for other operations.
	body := map[string]any{"data": map[string]any{"errorDetail": map[string]any{"type": "validation", "reason": "invalid_input", "executionStarted": false}}}
	diag := transport.ExtractServerDiagnosticsFromMap(body)
	if diag.ErrorType != "validation" || diag.Reason != "invalid_input" || diag.ExecutionStarted == nil || *diag.ExecutionStarted {
		t.Fatalf("lost generic diagnostics: %+v", diag)
	}
	err := newServerFailureAPIError("invalid input", "business_error", "", "doc", "update_document", diag, body)
	typed, ok := err.(*apperrors.Error)
	if !ok || typed.Category != apperrors.CategoryValidation || typed.Reason != "invalid_input" || typed.ExecutionStarted == nil || *typed.ExecutionStarted {
		t.Fatalf("other write projection changed: %+v", err)
	}
}

func TestCrossPlatformCoverageDocExportRunnerMissingCredentials(t *testing.T) {
	for _, cmd := range []string{"+export", "+export-submit"} {
		t.Run(cmd, func(t *testing.T) {
			testseam.Swap(t, &runnerResolveAuthSnapshot, func(*runtimeRunner, context.Context) (AccessTokenSnapshot, error) {
				return AccessTokenSnapshot{}, auth.ErrTokenDataNotFound
			})
			testseam.Swap(t, &runnerCallTool, func(*transport.Client, context.Context, string, string, map[string]any) (transport.ToolCallResult, error) {
				t.Fatal("sent export request without credentials")
				return transport.ToolCallResult{}, nil
			})
			err, exit := executeDocExportRunner(t, cmd)
			var failure *apperrors.Error
			if !errors.As(err, &failure) || failure.Category != apperrors.CategoryAuth || failure.Reason != "not_authenticated" ||
				exit != 2 || failure.ExecutionStarted == nil || *failure.ExecutionStarted || !failure.RetryableSet || failure.Retryable || !errors.Is(err, auth.ErrTokenDataNotFound) {
				t.Fatalf("exit=%d failure=%+v", exit, failure)
			}
		})
	}
}

func runDocExportRunner(t *testing.T, command, body string, isError bool, transportErr error) (error, int, int) {
	t.Helper()
	testseam.Swap(t, &runnerResolveAuthSnapshot, func(*runtimeRunner, context.Context) (AccessTokenSnapshot, error) {
		return AccessTokenSnapshot{AccessToken: "fixture-only"}, nil
	})
	calls := 0
	testseam.Swap(t, &runnerCallTool, func(_ *transport.Client, _ context.Context, _, tool string, _ map[string]any) (transport.ToolCallResult, error) {
		calls++
		if tool != "submit_export_job" {
			t.Fatalf("unexpected call: %s", tool)
		}
		if transportErr != nil {
			return transport.ToolCallResult{}, transportErr
		}
		wire := fmt.Sprintf(`{"isError":%t,"content":[{"type":"text","text":%q}]}`, isError, body)
		var result transport.ToolCallResult
		if err := json.Unmarshal([]byte(wire), &result); err != nil {
			t.Fatal(err)
		}
		return result, nil
	})
	err, exit := executeDocExportRunner(t, command)
	return err, exit, calls
}

func executeDocExportRunner(t *testing.T, command string) (error, int) {
	t.Helper()
	t.Setenv("DWS_CONFIG_DIR", t.TempDir())
	t.Chdir(t.TempDir())
	args := []string{"doc", command, "--node", "other-org-doc", "--export-format", "markdown"}
	if command == "+export" {
		args = append(args, "--output", "./out.md")
	}
	_, err, exit := executeOutboundCallTestCommand(t, func(flags *GlobalFlags) executor.Runner {
		runner := &runtimeRunner{transport: transport.NewClient(nil), globalFlags: flags, auditSink: audit.NopSink{}}
		return patRetryRunnerFunc(func(ctx context.Context, inv executor.Invocation) (executor.Result, error) {
			return runner.executeInvocation(ctx, "https://fixture.invalid", inv)
		})
	}, args...)
	return err, exit
}
