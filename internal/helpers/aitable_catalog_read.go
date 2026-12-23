// Copyright 2026 Alibaba Group
// SPDX-License-Identifier: Apache-2.0

package helpers

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/transport"
)

// RenderAitableFieldDetails uses the catalog error projection for +field-get.
func RenderAitableFieldDetails(ctx context.Context, args map[string]any) error {
	return renderAitableCatalogRead(ctx, "get_fields", args)
}

// renderAitableCatalogRead keeps the original success output and decodes the
// first response before the legacy formatter flattens its business error.
func renderAitableCatalogRead(ctx context.Context, tool string, args map[string]any) error {
	if Caller(ctx).DryRun() {
		return callMCPToolInternalOptsContext(ctx, "aitable", tool, args, false)
	}
	text, err := CallMCPToolTextOnServerContext(ctx, "aitable", tool, args)
	if err := aitableCatalogReadError(tool, text, err); err != nil {
		return err
	}
	return renderLegacyMCPText(ctx, tool, text, false)
}

func aitableCatalogReadError(tool, text string, original error) error {
	var legacy *CLIError
	if original != nil {
		var typed *apperrors.Error
		switch {
		case errors.As(original, &legacy) && legacy.Code == CodeMCPToolError:
			text = legacy.Message
		case errors.As(original, &typed) && typed.Category == apperrors.CategoryAPI &&
			(typed.Reason == "mcp_tool_error" || typed.Reason == "business_error"):
			text = typed.Message
		default:
			// Keep gateway auth, permission, cancellation and timeout classifications.
			return original
		}
	}
	var body map[string]any
	if json.Unmarshal([]byte(text), &body) != nil {
		return original
	}
	if projected := aitableCatalogResponseError(tool, body); projected != nil {
		return projected
	}
	if legacy != nil && legacy.Code == CodeMCPToolError {
		publicError := *legacy
		publicError.Message = businessErrorDisplayMessage(body, text)
		return &publicError
	}
	return original
}

// A gateway success flag describes transport and may coexist with status=error.
// Only copy the provider's public diagnostics, never its raw details or data.
func aitableCatalogResponseError(tool string, body map[string]any) error {
	if body["status"] != "error" {
		return nil
	}
	upstream, _ := body["error"].(map[string]any)
	code, _ := upstream["code"].(string)
	code = strings.TrimSpace(code)
	if code == "" {
		return nil
	}
	message, _ := upstream["message"].(string)
	message = strings.TrimSpace(message)
	if message == "" {
		message = "AI table directory read failed"
	}
	errorType, _ := upstream["type"].(string)
	diag := apperrors.ServerDiagnostics{
		ServerErrorCode: code,
		TraceID:         transport.ExtractServerDiagnosticsFromMap(body).TraceID,
		ErrorType:       strings.TrimSpace(errorType),
	}
	if retryable, ok := upstream["retryable"].(bool); ok {
		diag.ServerRetryable = &retryable
	}
	opts := []apperrors.Option{apperrors.WithOrigin("mcp"),
		apperrors.WithOperation("tools/call"), apperrors.WithServerKey("aitable"),
		apperrors.WithReason(code), apperrors.WithServerDiag(diag)}
	if tool == "get_fields" {
		details := map[string]any{}
		if diag.ErrorType != "" {
			details["mcpErrorType"] = diag.ErrorType
		}
		if code == "FIELD_NOT_FOUND" {
			// Older providers also use this code for selectors omitted by visibility filtering.
			opts = append(opts, apperrors.WithHint("核对字段 ID 和当前身份的高级字段读取权限。刚创建的字段可能尚未可见。"))
			upstreamDetails, _ := upstream["details"].(map[string]any)
			values, _ := upstreamDetails["unresolvedFieldSelectors"].([]any)
			var selectors []string
			for _, value := range values {
				if selector, ok := value.(string); ok && selector != "" {
					selectors = append(selectors, selector)
				}
			}
			if len(selectors) > 0 {
				details["unresolvedFieldSelectors"] = selectors
			}
		}
		if len(details) > 0 {
			opts = append(opts, apperrors.WithDetails(details))
		}
	}
	return apperrors.NewAPI(message, opts...)
}
