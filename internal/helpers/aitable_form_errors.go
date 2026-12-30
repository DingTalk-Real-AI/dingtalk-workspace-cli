// Copyright 2026 Alibaba Group
// SPDX-License-Identifier: Apache-2.0

package helpers

import (
	"encoding/json"

	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/transport"
)

type formHideRejection struct{ *CLIError }

func (e formHideRejection) LegacyServerErrorCode() string { return e.ServerCode }
func (e formHideRejection) Unwrap() error                 { return e.CLIError }

// AitableFormHideError exposes a definite refusal on the two legacy hide
// commands without changing their exit code, category or message.
func AitableFormHideError(err error) error {
	if rejected, ok := err.(*CLIError); ok && rejected.Code == CodeMCPToolError && rejected.ServerCode == "600" {
		return formHideRejection{rejected}
	}
	return err
}

// AitableToolErrorCode accepts only a direct MCP refusal. A nested cause
// (for example after a timeout) is not evidence about the current operation.
func AitableToolErrorCode(err error) string {
	switch e := err.(type) {
	case *CLIError:
		if e.Code == CodeMCPToolError && e.Cause == nil {
			return e.ServerCode
		}
	case *apperrors.Error:
		if e.Category == apperrors.CategoryAPI && e.Operation == "tools/call" && e.Cause == nil &&
			(e.ServerKey == "aitable" || e.ServerKey == "aitable-helper") &&
			(e.Reason == "mcp_tool_error" || e.Reason == "business_error") {
			return e.ServerDiag.ServerErrorCode
		}
	}
	return ""
}

// A refusal code must not override explicit evidence of dispatch or uncertainty.
func aitableWriteMayHaveStarted(err error) bool {
	var d apperrors.ServerDiagnostics
	var details map[string]any
	switch e := err.(type) {
	case *apperrors.Error:
		if e.ExecutionStarted != nil && *e.ExecutionStarted {
			return true
		}
		d, details = e.ServerDiag, e.Details
	case *CLIError:
		d = transport.ExtractServerDiagnostics([]byte(e.Message))
		details = d.Details
	}
	if (d.ExecutionStarted != nil && *d.ExecutionStarted) ||
		(d.Unknown != nil && *d.Unknown) || (d.Outcome != "" && d.Outcome != "failure") {
		return true
	}
	for _, key := range []string{"operationExecuted", "operation_executed", "executionStarted", "execution_started", "unknown"} {
		if value, ok := details[key]; ok && value != false {
			return true
		}
	}
	return false
}

// ClassifyAitableFormSubmitError projects the same reviewed fields from both
// runner errors and legacy text receipts. The boolean proves a pre-write refusal.
func ClassifyAitableFormSubmitError(err error) (error, bool) {
	code := AitableToolErrorCode(err)
	if code == "" || aitableWriteMayHaveStarted(err) {
		return err, false
	}
	switch e := err.(type) {
	case *CLIError:
		if e.Details == nil {
			var body map[string]any
			if json.Unmarshal([]byte(e.Message), &body) == nil && isBusinessError(body) && businessErrorCode(body) == code {
				projected := *e
				projected.Details = businessErrorDetails(body)
				e = &projected
			}
		}
		return e, definiteFormRefusal(code, e.Details)
	case *apperrors.Error:
		details := businessErrorDetailsFromMap(e.Details)
		if definiteFormRefusal(code, details) {
			projected := *e
			projected.Details = details
			projected.ExecutionStarted = new(false)
			projected.Retryable, projected.RetryableSet = false, true
			return &projected, true
		}
	}
	return err, false
}

func definiteFormRefusal(code string, details map[string]any) bool {
	switch code {
	// These checks finish before submit. SUBMIT_FORM_ERROR can also follow dispatch.
	case "INVALID_SUBMIT_FORM_VALUE", "SHARE_FORM_NOT_ENABLED", "SUBMIT_FORM_SCHEMA_UNAVAILABLE", "600", "1003", "1006", "1007":
		return details["operation_executed"] != true
	case "402", "2006":
		return details["stage"] == "form_preflight" && details["operation_executed"] == false
	default:
		return false
	}
}
