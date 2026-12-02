// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/event/personal"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/helpers"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/transport"
)

var personalAITableCapabilityCheck = checkPersonalAITableCapability

func isPersonalAITableEvent(key string) bool {
	def, ok := personal.Lookup(key)
	return ok && def.Category == "aitable"
}

func validatePersonalAITablePreflightTarget(opts personalConsumeOptions) error {
	keys := append([]string{opts.EventKey}, opts.EventKeys...)
	hasAITable, hasKnownKey := false, false
	for _, key := range keys {
		hasAITable = hasAITable || isPersonalAITableEvent(key)
		hasKnownKey = hasKnownKey || strings.TrimSpace(key) != ""
	}
	if hasAITable && strings.TrimSpace(opts.PreflightBaseID) == "" {
		return fmt.Errorf("AI 表格事件需要 --preflight-base-id；创建订阅前必须由服务端确认目标 Base 的事件能力")
	}
	if hasKnownKey && !hasAITable && strings.TrimSpace(opts.PreflightBaseID) != "" {
		return fmt.Errorf("--preflight-base-id 仅用于 AI 表格事件")
	}
	return nil
}

// The target is only a capability preflight, never a subscription filter.
// Reused subscriptions pass the event key from the existing control lookup.
func preflightPersonalAITable(ctx context.Context, identity personal.Identity, opts personalConsumeOptions) error {
	keys := append([]string{opts.EventKey}, opts.EventKeys...)
	hasAITable := false
	for _, key := range keys {
		hasAITable = hasAITable || isPersonalAITableEvent(key)
	}
	baseID := strings.TrimSpace(opts.PreflightBaseID)
	if !hasAITable {
		if baseID != "" {
			return personalSubscriptionValidationError(fmt.Errorf("--preflight-base-id 仅用于 AI 表格事件"))
		}
		return nil
	}
	if baseID == "" {
		return personalSubscriptionValidationError(fmt.Errorf("AI 表格事件需要 --preflight-base-id"))
	}
	return personalAITableCapabilityCheck(ctx, identity, baseID)
}

// Use the exact token already resolved for this listener, so a profile switch or
// another caller's global token cannot change the identity used by the preflight.
func checkPersonalAITableCapability(ctx context.Context, identity personal.Identity, baseID string) error {
	caller, ok := helpers.GetCaller().(tokenOverrideToolCaller)
	if !ok {
		return apperrors.NewInternal("AI 表格事件能力预检不可用，未创建订阅", apperrors.WithReason("aitable_event_preflight_unavailable"))
	}
	result, err := caller.CallToolWithToken(ctx, identity.AccessToken, "aitable", "get_event_capability", map[string]any{"baseId": baseID})
	if err != nil {
		if errors.Is(err, context.Canceled) {
			return err
		}
		return helpers.WrapErrorWithOperation(err, "aitable/get_event_capability")
	}
	if result != nil {
		var response string
		for _, block := range result.Content {
			if block.Type != "text" || strings.TrimSpace(block.Text) == "" {
				continue
			}
			var envelope map[string]json.RawMessage
			if json.Unmarshal([]byte(block.Text), &envelope) != nil || len(envelope) == 0 {
				continue
			}
			// Ignore prose, but never choose one of multiple structured replies:
			// a success block must not hide another block's denial or conflict.
			if response != "" {
				return invalidAITableCapability()
			}
			response = block.Text
		}
		if response != "" {
			return parseAITableCapability(response, baseID)
		}
	}
	return invalidAITableCapability()
}

func parseAITableCapability(text, baseID string) error {
	var response struct {
		Status string `json:"status"`
		Data   struct {
			BaseID    string `json:"baseId"`
			Supported *bool  `json:"supported"`
		} `json:"data"`
		Error json.RawMessage `json:"error"`
	}
	if json.Unmarshal([]byte(text), &response) != nil {
		return invalidAITableCapability()
	}
	var serverError struct {
		Type      string `json:"type"`
		Code      string `json:"code"`
		Message   string `json:"message"`
		Retryable *bool  `json:"retryable"`
		TraceID   string `json:"traceId"`
	}
	if response.Status == "error" && json.Unmarshal(response.Error, &serverError) == nil && serverError.Code != "" && serverError.Message != "" {
		var content map[string]any
		_ = json.Unmarshal([]byte(text), &content)
		// RuntimeRunner normally classifies business errors before the caller
		// returns. Injected callers use this same classifier, not a second policy.
		return newServerFailureAPIError(serverError.Message, "business_error",
			"The API returned a business-level error. Check required parameters and values.",
			"aitable", "get_event_capability", transport.ExtractServerDiagnosticsFromMap(content), content)
	}
	if response.Status == "success" && response.Data.BaseID == baseID && response.Data.Supported != nil && *response.Data.Supported {
		// The gateway can emit error: {} on success. Accept only an absent,
		// null, or empty object, so even unknown error fields fail closed.
		var errorFields map[string]json.RawMessage
		if len(response.Error) == 0 || (json.Unmarshal(response.Error, &errorFields) == nil && len(errorFields) == 0) {
			return nil
		}
	}
	// Gateway/auth errors keep their existing classification; no raw unknown
	// body is printed as a successful capability or inferred architecture.
	if err := apperrors.ClassifyMCPResponseText(text); err != nil {
		return err
	}
	return invalidAITableCapability()
}

func invalidAITableCapability() error {
	return apperrors.NewAPI("服务端未明确通过目标 Base 的事件能力预检，未创建订阅", apperrors.WithReason("aitable_event_preflight_invalid_response"), apperrors.WithRetryable(false))
}
