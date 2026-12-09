// Copyright 2026 Alibaba Group
// SPDX-License-Identifier: Apache-2.0

package helpers

import (
	"encoding/json"
	"errors"
	"reflect"
	"testing"

	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
)

// The historical missing-link receipt must keep its correction path and
// no-write evidence even when the outer transport reports success.
func TestCrossPlatformCoverageAitableComponentValidationReceipt(t *testing.T) {
	const raw = `{"success":true,"status":"error","error":{"code":"INVALID_PARAMS","message":"Missing link","retryable":true,"details":{"mutationSubmitted":false,"contractVersion":"1.0.0","ruleId":"CHART_CONFIG_SCHEMA_REQUIRED","path":"config.filter[0].link","jsonPointer":"/filter/0/link","schemaDigest":"sha256:test","uid":"private","config":{"secret":"private"}}}}`
	var typed *apperrors.Error
	if err := ClassifyMCPResponseText(raw); !errors.As(err, &typed) {
		t.Fatalf("component error lost: %v", err)
	}
	want := map[string]any{"mutationSubmitted": false, "contractVersion": "1.0.0", "ruleId": "CHART_CONFIG_SCHEMA_REQUIRED", "path": "config.filter[0].link", "jsonPointer": "/filter/0/link", "schemaDigest": "sha256:test"}
	if !reflect.DeepEqual(typed.Details, want) || typed.ExecutionStarted == nil || *typed.ExecutionStarted || typed.Retryable || typed.ServerDiag.ServerErrorCode != "INVALID_PARAMS" {
		t.Fatalf("unsafe/incomplete receipt: %#v", typed)
	}
	var body map[string]any
	_ = json.Unmarshal([]byte(raw), &body)
	if err := ClassifyToolResultContent(body); !errors.As(err, &typed) || !reflect.DeepEqual(typed.Details, want) {
		t.Fatalf("runner hook lost diagnostics: %#v error=%v", typed, err)
	}
	for _, tool := range []string{"create_chart", "update_chart", "create_app_widget", "update_app_widget"} {
		for _, dataPath := range []bool{false, true} {
			caller := &aitableAppCaller{response: raw}
			InitDepsForTest(t, caller)
			var err error
			if dataPath {
				_, err = CallMCPToolDataOnServer(t.Context(), "aitable", tool, nil)
			} else {
				err = CallMCPToolOnServer("aitable", tool, nil)
			}
			var actual *apperrors.Error
			if !errors.As(err, &actual) || !reflect.DeepEqual(actual.Details, want) || len(caller.calls) != 1 || caller.calls[0].toolName != tool {
				t.Fatalf("chart write lost diagnostics or replayed: %#v calls=%d error=%v", actual, len(caller.calls), err)
			}
		}
	}
}

func TestCrossPlatformCoverageAitableComponentUnavailableAndLegacyBoundaries(t *testing.T) {
	base := func() map[string]any {
		return map[string]any{"status": "error", "error": map[string]any{"code": "INVALID_PARAMS", "details": map[string]any{"mutationSubmitted": false, "contractVersion": "dashboard-v1", "ruleId": "COMPONENT_FIELD_NOT_IN_SHEET"}}}
	}
	for _, change := range []func(map[string]any, map[string]any, map[string]any){
		func(b, e, d map[string]any) { b["status"] = "success" },
		func(b, e, d map[string]any) { delete(b, "error") },
		func(b, e, d map[string]any) { delete(d, "mutationSubmitted") },
		func(b, e, d map[string]any) { d["mutationSubmitted"] = "false" },
		func(b, e, d map[string]any) { d["mutationSubmitted"] = true; d["deliveryStatus"] = "unknown" },
		func(b, e, d map[string]any) { d["contractVersion"] = 1 },
		func(b, e, d map[string]any) { delete(d, "contractVersion") },
		func(b, e, d map[string]any) { d["ruleId"] = "UNRELATED_REQUIRED" },
		func(b, e, d map[string]any) { e["code"] = "UNRELATED_ERROR" },
		func(b, e, d map[string]any) {
			e["code"] = "COMPONENT_VALIDATION_UNAVAILABLE"
			d["validationCompleted"] = true
		},
	} {
		body := base()
		upstream := body["error"].(map[string]any)
		change(body, upstream, upstream["details"].(map[string]any))
		if err := classifyAitableComponentError(body); err != nil {
			t.Fatalf("legacy/ambiguous/unrelated error changed: %v", err)
		}
	}
	for _, retryable := range []bool{false, true} {
		body := base()
		upstream := body["error"].(map[string]any)
		upstream["code"], upstream["retryable"] = "COMPONENT_VALIDATION_UNAVAILABLE", retryable
		details := upstream["details"].(map[string]any)
		delete(details, "ruleId")
		details["validationCompleted"], details["path"] = false, 123
		raw, _ := json.Marshal(body)
		var typed *apperrors.Error
		if err := ClassifyMCPResponseText(string(raw)); !errors.As(err, &typed) || typed.Retryable != retryable || typed.Details["validationCompleted"] != false || len(typed.Details) != 3 {
			t.Fatalf("metadata failure became invalid or lost evidence: %#v error=%v", typed, err)
		}
	}
}
