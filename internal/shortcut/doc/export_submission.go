// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0

package doc

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/helpers"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/shortcut"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/transport"
)

func submitExportJob(rt *shortcut.RuntimeContext, operation string) (map[string]any, error) {
	node := rt.Str("node")
	result, err := rt.CallMCPWriteData(productDoc, "submit_export_job", map[string]any{
		"nodeId": node, "exportFormat": rt.Str("export-format"),
	})
	if err != nil {
		return nil, docFailureError(operation, "submit_export_job", node, err, classifyExportSubmission(err))
	}
	return result, nil
}

type exportSubmissionFailure struct {
	error
	transition docFailureTransition
}

func (e *exportSubmissionFailure) Unwrap() error { return e.error }

// WithExportSubmissionResponse captures only the decision while the runner
// still has the response. Its recursive diagnostics remain on the cause.
func WithExportSubmissionResponse(err error, body map[string]any, isError bool) error {
	return &exportSubmissionFailure{error: err, transition: exportResponseTransition(body, isError)}
}

func classifyExportSubmission(cause error) docFailureTransition {
	var submission *exportSubmissionFailure
	var cli *helpers.CLIError
	var api *apperrors.Error
	switch {
	case errors.As(cause, &submission):
		return submission.transition
	case errors.As(cause, &cli):
		// WrapError can label a local permission error as auth. Such errors
		// retain their cause and do not prove a server rejection.
		if cli.Cause == nil && (cli.Code == helpers.CodeMCPToolError || cli.Code == helpers.CodeAuthPermission) {
			return exportTextFailure(cli.Message, cli.ServerCode, "")
		}
	case errors.As(cause, &api):
		// The runner rejects missing credentials before invoking the tool.
		// An MCP response, including an echoed auth error, was handled above.
		if api.Category == apperrors.CategoryAuth && api.Reason == "not_authenticated" && api.ServerDiag.IsEmpty() && api.ServerKey == "" {
			return docFailureTransition{
				category: apperrors.CategoryAuth, state: docFailureFailed,
				reason: api.Reason, message: api.Message, actions: api.Actions,
			}
		}
		// Plain MCP text and direct HTTP failures have no response wrapper.
		// A diagnostic can veto a denial, but its recursively discovered
		// server code or reason cannot establish non-execution.
		if api.ServerDiag.ErrorCategory == "TIMEOUT" || api.ServerDiag.Reason != "" || exportUncertainCode(api.ServerDiag.ServerErrorCode) {
			return unknownDocWriteFailure()
		}
		switch api.Reason {
		case "business_error", "mcp_tool_error", "http_401", "http_403", "permission_denied":
			return exportTextFailure(api.Message, "", api.Reason)
		}
	}
	return unknownDocWriteFailure()
}

func exportTextFailure(message, code, reason string) docFailureTransition {
	message = strings.TrimSpace(message)
	var body map[string]any
	if strings.HasPrefix(message, "{") || strings.HasPrefix(message, "[") {
		if json.Unmarshal([]byte(message), &body) != nil {
			return unknownDocWriteFailure()
		}
	} else {
		body = map[string]any{"message": message, "server_error_code": code, "reason": reason}
	}
	return exportResponseTransition(body, true)
}

type exportEnvelope struct {
	body, detail map[string]any
}

// Follow the runner's business wrappers, requiring a real success=false
// response below the MCP root. data, details and diagnostic hints are echoes.
// Multiple failing envelopes cannot establish a single submission outcome.
func exportFailureEnvelope(body map[string]any, isError bool, depth int) (*exportEnvelope, bool) {
	if depth > 8 {
		return nil, false
	}
	var failure *exportEnvelope
	for _, key := range []string{"content", "result"} {
		children, ok := body[key].([]any)
		if !ok {
			children = []any{body[key]}
		}
		for _, child := range children {
			nested, ok := child.(map[string]any)
			if !ok {
				continue
			}
			candidate, safe := exportFailureEnvelope(nested, false, depth+1)
			if !safe || (failure != nil && candidate != nil) {
				return nil, false
			}
			if candidate != nil {
				failure = candidate
			}
		}
	}
	// A raw MCP error can omit success. Wrapped business errors cannot.
	if failure == nil && body["success"] != false && (!isError || body["success"] != nil) {
		return nil, true
	}
	// An outer 5xx vetoes an inner denial just as an inner 5xx vetoes an
	// outer denial. Explicit execution also rules out a pre-execution error.
	if exportUncertain(body) {
		return nil, false
	}
	current := &exportEnvelope{body: body}
	for _, key := range []string{"error", "errorDetail", "error_detail"} {
		if detail, ok := body[key].(map[string]any); ok {
			if exportUncertain(detail) || current.detail != nil {
				return nil, false
			}
			current.detail = detail
		}
	}
	return cmp.Or(failure, current), true
}

var exportStatusKeys = []string{
	"code", "errorCode", "server_error_code", "serverErrorCode", "reason",
	"status", "statusCode", "status_code", "httpStatus", "httpStatusCode", "http_status", "http_status_code",
}

func exportUncertainCode(value string) bool {
	code := strings.TrimPrefix(strings.ToUpper(strings.TrimSpace(value)), "HTTP_")
	status, _ := strconv.Atoi(code)
	return (status >= 500 && status < 600) || strings.Contains(code, "TIMEOUT") ||
		code == "NETWORK_ERROR" || code == "TRANSPORT_ERROR" || code == "NETWORK" || code == "TRANSPORT"
}

func exportUncertain(fields map[string]any) bool {
	for _, key := range []string{"executionStarted", "execution_started", "executed", "unknown"} {
		if fields[key] == true {
			return true
		}
	}
	for _, key := range exportStatusKeys {
		if value, ok := fields[key]; ok && exportUncertainCode(fmt.Sprint(value)) {
			return true
		}
	}
	for _, key := range []string{"errorCategory", "error_category", "type", "errorType", "error_type"} {
		if value, ok := fields[key].(string); ok && exportUncertainCode(value) {
			return true
		}
	}
	message := strings.ToLower(exportMessage(fields))
	if _, status, found := strings.Cut(message, "http "); found && len(status) >= 3 && exportUncertainCode(status[:3]) {
		return true
	}
	for _, signal := range []string{"dial ", "connect:", "connection ", "network ", "transport ", "timeout", "timed out", "deadline exceeded", "超时"} {
		if strings.Contains(message, signal) {
			return true
		}
	}
	return false
}

func exportMessage(fields map[string]any) string {
	message := firstString(fields, "errorMsg", "errorMessage", "message", "error", "msg")
	return strings.Join(strings.Fields(output.SanitizeForTerminal(message)), " ")
}

func exportResponseTransition(body map[string]any, isError bool) docFailureTransition {
	envelope, safe := exportFailureEnvelope(body, isError, 0)
	if !safe || envelope == nil {
		return unknownDocWriteFailure()
	}
	failure, detail := envelope.body, envelope.detail
	kind := strings.ToLower(cmp.Or(firstString(detail, "type", "errorType", "error_type"), firstString(failure, "errorType", "error_type", "type")))
	reason := cmp.Or(firstString(detail, "reason", "subtype"), firstString(failure, "reason", "subtype"))
	if transport.IsFrameworkReservedReason(reason) {
		return unknownDocWriteFailure()
	}
	message := cmp.Or(exportMessage(failure), exportMessage(detail))
	rejection := docFailureTransition{state: docFailureFailed, reason: reason, message: message}
	switch {
	case kind == "validation":
		rejection.category = apperrors.CategoryValidation
		rejection.reason = cmp.Or(reason, "invalid_input")
		rejection.message = cmp.Or(message, "文档导出参数校验失败")
	case kind == "permission" || kind == "forbidden" || exportPermissionDenied(failure) || exportPermissionDenied(detail):
		rejection.category = apperrors.CategoryAuth
		rejection.reason = "permission_denied"
		rejection.message = "当前账号没有导出该文档的权限"
		if strings.Contains(strings.ToLower(message), "user not in the org") {
			rejection.message = "当前用户不属于文档所在组织，无法导出文档"
		}
		if message != "" {
			rejection.message += fmt.Sprintf("（%.200s）", message)
		}
		rejection.actions = []string{"检查当前账号所属组织及文档导出权限"}
	case kind == "auth" || kind == "authorization" || reason == "http_401":
		rejection.category = apperrors.CategoryAuth
		rejection.reason = cmp.Or(reason, "authentication_required")
		rejection.message = cmp.Or(message, "文档导出认证失败")
	default:
		// Retryability and the type name alone never establish non-execution.
		if !exportNotStarted(detail) && !exportNotStarted(failure) {
			return unknownDocWriteFailure()
		}
		rejection.reason = cmp.Or(reason, kind, "doc_write_not_started")
		rejection.message = cmp.Or(message, "文档导出已确认尚未开始")
		if exportRetryable(detail, failure) {
			rejection.state = docFailureRetryable
			rejection.retryable = true
		}
	}
	return rejection
}

func exportRetryable(detail, body map[string]any) bool {
	for _, fields := range []map[string]any{detail, body} {
		for _, key := range []string{"retryable", "server_retryable", "serverRetryable"} {
			if value, ok := fields[key].(bool); ok {
				return value
			}
		}
	}
	return false
}

func exportNotStarted(fields map[string]any) bool {
	return fields["executionStarted"] == false || fields["execution_started"] == false || fields["executed"] == false
}

func exportPermissionDenied(fields map[string]any) bool {
	for _, key := range exportStatusKeys {
		switch strings.ToUpper(strings.TrimSpace(fmt.Sprint(fields[key]))) {
		case "403", "HTTP_403", "PERMISSION_DENIED", "ACCESS_DENIED":
			return true
		}
	}
	message := exportMessage(fields)
	projected := map[string]any{
		"errorCode": fields["errorCode"], "code": fields["code"],
		"server_error_code": firstString(fields, "server_error_code", "serverErrorCode"),
		"message":           message,
	}
	var classified *helpers.CLIError
	lower := strings.ToLower(message)
	return errors.As(helpers.ClassifyToolResultContent(projected), &classified) && classified.Code == helpers.CodeAuthPermission ||
		lower == "forbidden" || strings.Contains(lower, "user not in the org") || strings.Contains(lower, "access denied") ||
		strings.Contains(lower, "do not have permission") || strings.Contains(lower, "don't have permission")
}
