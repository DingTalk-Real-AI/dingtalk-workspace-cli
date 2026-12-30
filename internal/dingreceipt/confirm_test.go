// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0

package dingreceipt

import (
	"errors"
	"strings"
	"testing"

	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
)

func TestCrossPlatformCoverageValidateConfirmRejectsInvalidResponses(t *testing.T) {
	for _, tc := range []struct {
		name       string
		data       map[string]any
		wantReason string
		wantMsg    string
	}{
		{"empty response", map[string]any{}, "empty_tool_response", "空响应"},
		{"missing success", map[string]any{"result": nil}, "missing_success", "缺少 success"},
		{"non-bool success", map[string]any{"success": 1}, "invalid_success_type", "布尔值"},
		{"errorMsg wins and code appended", map[string]any{"success": false, "errorMsg": " 拒绝 ", "errorCode": " FORBIDDEN "}, "remote_failure", "拒绝（errorCode: FORBIDDEN）"},
		{"errorMessage beats message", map[string]any{"success": false, "errorMessage": "回执缺失", "message": "兜底", "errorCode": "PARAM_ERROR"}, "remote_failure", "回执缺失"},
		{"blank message and non-string code keep default", map[string]any{"success": false, "errorMsg": "   ", "errorCode": 42}, "remote_failure", "DING 确认失败"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidateConfirm(tc.data, "im/confirm_ding", "DING-1")
			if err == nil {
				t.Fatalf("expected error for %s", tc.name)
			}
			var typed *apperrors.Error
			if !errors.As(err, &typed) || typed.Reason != tc.wantReason {
				t.Fatalf("reason=%v want=%s err=%v", typed, tc.wantReason, err)
			}
			if typed.Retryable {
				t.Fatalf("response errors must not be retryable: %v", err)
			}
			if !strings.Contains(err.Error(), tc.wantMsg) {
				t.Fatalf("message %q missing %q", err.Error(), tc.wantMsg)
			}
		})
	}
}

func TestCrossPlatformCoverageValidateConfirmChecksReceiptIdentity(t *testing.T) {
	withResult := func(result map[string]any) map[string]any {
		return map[string]any{"success": true, "result": result}
	}
	for _, tc := range []struct {
		name       string
		data       map[string]any
		wantReason string
		wantMsg    string
	}{
		{"confirmed false contradicts success", withResult(map[string]any{"confirmed": false}), "invalid_confirmation", "矛盾"},
		{"openDingId mismatch", withResult(map[string]any{"confirmed": true, "openDingId": "OTHER"}), "identity_mismatch", "不一致"},
		{"openDingId blank", withResult(map[string]any{"openDingId": "   "}), "identity_mismatch", "不一致"},
		{"openDingId non-string", withResult(map[string]any{"openDingId": 42}), "identity_mismatch", "不一致"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidateConfirm(tc.data, "im/confirm_ding", "DING-1")
			if err == nil {
				t.Fatalf("expected error for %s", tc.name)
			}
			var typed *apperrors.Error
			if !errors.As(err, &typed) || typed.Reason != tc.wantReason {
				t.Fatalf("reason=%v want=%s err=%v", typed, tc.wantReason, err)
			}
			if !strings.Contains(err.Error(), tc.wantMsg) {
				t.Fatalf("message %q missing %q", err.Error(), tc.wantMsg)
			}
		})
	}

	for _, tc := range []struct {
		name string
		data map[string]any
	}{
		{"null result", map[string]any{"success": true, "result": nil}},
		{"no result key", map[string]any{"success": true}},
		{"nil openDingId skipped", withResult(map[string]any{"confirmed": true, "openDingId": nil})},
		{"matching identity", withResult(map[string]any{"confirmed": true, "openDingId": "DING-1"})},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := ValidateConfirm(tc.data, "im/confirm_ding", "DING-1"); err != nil {
				t.Fatalf("expected success, got %v", err)
			}
		})
	}
}
