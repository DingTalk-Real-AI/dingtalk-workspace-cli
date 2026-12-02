// Copyright 2026 Alibaba Group
// SPDX-License-Identifier: Apache-2.0

package helpers

import (
	"strings"

	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
)

// classifyAitableComponentError preserves explicit, versioned component
// validation evidence. Legacy errors and ambiguous delivery remain unchanged;
// neither prose nor a string "false" can establish that no write was submitted.
func classifyAitableComponentError(body map[string]any) error {
	upstream, _ := body["error"].(map[string]any)
	details, _ := upstream["details"].(map[string]any)
	code, _ := upstream["code"].(string)
	rule, _ := details["ruleId"].(string)
	version, _ := details["contractVersion"].(string)
	input := code == "INVALID_PARAMS" && (strings.HasPrefix(rule, "CHART_CONFIG_") || strings.HasPrefix(rule, "COMPONENT_"))
	unavailable := code == "COMPONENT_VALIDATION_UNAVAILABLE" && details["validationCompleted"] == false
	if body["status"] != "error" || details["mutationSubmitted"] != false || version == "" || (!input && !unavailable) {
		return nil
	}
	projected := map[string]any{"mutationSubmitted": false, "contractVersion": version}
	// Only contract diagnostics are public; never forward arbitrary nested
	// config, identities or metadata from error.details.
	for _, key := range []string{"ruleId", "path", "jsonPointer", "schemaDigest"} {
		if value, ok := details[key].(string); ok {
			projected[key] = value
		}
	}
	if unavailable {
		projected["validationCompleted"] = false
	}
	return apperrors.NewAPI(businessErrorDisplayMessage(body, "Component validation failed"),
		apperrors.WithOrigin("mcp"), apperrors.WithReason(code), apperrors.WithExecutionStarted(false),
		apperrors.WithRetryable(unavailable && upstream["retryable"] == true),
		apperrors.WithServerDiag(apperrors.ServerDiagnostics{ServerErrorCode: code}), apperrors.WithDetails(projected))
}
