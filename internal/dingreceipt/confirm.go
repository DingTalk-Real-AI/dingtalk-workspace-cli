// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0

package dingreceipt

import (
	"fmt"
	"strings"

	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
)

// ValidateConfirm checks the business status before using the requested ID
// for a successful ServiceResult<Void> response.
func ValidateConfirm(data map[string]any, operation, expectedID string) error {
	if len(data) == 0 {
		return responseError(operation, "empty_tool_response", "服务返回空响应，无法证明 DING 确认结果")
	}
	success, present := data["success"]
	if !present {
		return responseError(operation, "missing_success", "DING 确认响应缺少 success 业务状态")
	}
	succeeded, ok := success.(bool)
	if !ok {
		return responseError(operation, "invalid_success_type", fmt.Sprintf("DING 确认响应 success 应为布尔值，实际为 %T", success))
	}
	if !succeeded {
		message := "DING 确认失败"
		for _, key := range []string{"errorMsg", "errorMessage", "message"} {
			if value, ok := data[key].(string); ok && strings.TrimSpace(value) != "" {
				message = strings.TrimSpace(value)
				break
			}
		}
		code, _ := data["errorCode"].(string)
		code = strings.TrimSpace(code)
		if code != "" {
			message = fmt.Sprintf("%s（errorCode: %s）", message, code)
		}
		return responseError(operation, "remote_failure", message, apperrors.WithServerDiag(apperrors.ServerDiagnostics{ServerErrorCode: code}))
	}
	if result, present := data["result"].(map[string]any); present && result != nil {
		if confirmed, exists := result["confirmed"]; exists && confirmed != true {
			return responseError(operation, "invalid_confirmation", "DING 确认回执与成功状态矛盾")
		}
		if idValue, present := result["openDingId"]; present && idValue != nil {
			id, ok := idValue.(string)
			if !ok || strings.TrimSpace(id) == "" || strings.TrimSpace(id) != expectedID {
				return responseError(operation, "identity_mismatch", "DING 确认回执 openDingId 与请求不一致")
			}
		}
	}
	return nil
}

func responseError(operation, reason, message string, extra ...apperrors.Option) error {
	opts := []apperrors.Option{
		apperrors.WithOperation(operation),
		apperrors.WithOrigin("mcp"),
		apperrors.WithFailureStage("response_validation"),
		apperrors.WithRetryable(false),
		apperrors.WithReason(reason),
	}
	return apperrors.NewAPI(message, append(opts, extra...)...)
}
