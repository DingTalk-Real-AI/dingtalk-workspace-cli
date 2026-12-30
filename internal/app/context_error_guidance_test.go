// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package app

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/transport"
)

func TestCrossPlatformCoverageContextGuidanceAmbiguousAvailability(t *testing.T) {
	runtime := &contextRuntime{sessionFn: func(context.Context, string, []string) (contextSession, error) {
		return contextSession{invoke: func(context.Context, string, map[string]any) (transport.ToolCallResult, error) {
			return contextTestResult(t, map[string]any{"success": false, "errorCode": "NOT_FOUND_OR_FORBIDDEN", "errorMsg": "unavailable"}), nil
		}}, nil
	}}
	cmd := newContextSetGetCommand(runtime)
	cmd.SetArgs([]string{"--context-set", "set-a"})
	err := corecmd.ExecuteForTest(cmd)
	var typed *apperrors.Error
	if !errors.As(err, &typed) || typed.ServerDiag.ServerErrorCode != "NOT_FOUND_OR_FORBIDDEN" {
		t.Fatalf("classification lost: %v", err)
	}
	if !strings.Contains(typed.Hint, "3 秒") || !strings.Contains(typed.Hint, "5 次") || !typed.RetryableSet || !typed.Retryable || typed.RetryAfterSeconds == nil || *typed.RetryAfterSeconds != 3 {
		t.Fatalf("missing bounded, uncertain availability guidance: %+v", typed)
	}
	if len(typed.Actions) == 0 || typed.Actions[0] != "dws ec stat --context-set set-a --view metadata --format json" {
		t.Fatalf("missing scoped read recovery: %v", typed.Actions)
	}
}

func TestCrossPlatformCoverageContextGuidancePartialReceipt(t *testing.T) {
	_, rejected, err := contextSourceReceipts(map[string]any{"results": []any{map[string]any{"clientItemId": "doc-1", "status": "REJECTED", "errorCode": "SOURCE_TYPE_UNSUPPORTED"}}}, 1, "ACCEPTED")
	if err != nil || len(rejected) != 1 {
		t.Fatalf("receipt: %v %v", rejected, err)
	}
	if rejected[0].Error.Hint == "" || rejected[0].Error.UpstreamCode != "SOURCE_TYPE_UNSUPPORTED" {
		t.Fatalf("missing item recovery: %+v", rejected[0].Error)
	}
}

func TestCrossPlatformCoverageContextGuidanceFileFailure(t *testing.T) {
	_, err := contextFileOperationResult(map[string]any{"operationId": "op-a", "phase": "FAILED", "errorCode": "FILE_UPLOAD_EXPIRED"})
	var typed *apperrors.Error
	if !errors.As(err, &typed) || typed.ServerDiag.ServerErrorCode != "FILE_UPLOAD_EXPIRED" || len(typed.Actions) != 1 || typed.Actions[0] != "dws ec task status --operation-id op-a --format json" {
		t.Fatalf("lost file failure diagnosis/recovery: %+v", err)
	}
}

func TestCrossPlatformCoverageContextGuidanceAdmissionMissingPolicy(t *testing.T) {
	capabilities := map[string]any{"uploadAvailable": true, "learningAvailable": true}
	err := contextFileAdmission(capabilities, contextUploadInput{Name: "fixture.txt", Size: 1})
	var typed *apperrors.Error
	if !errors.As(err, &typed) || typed.Category != apperrors.CategoryAPI || typed.Reason != "context_file_policy_missing" || !strings.Contains(typed.Hint, "上限") {
		t.Fatalf("missing policy misreported as excessive user input: %+v", err)
	}
}

func TestCrossPlatformCoverageContextGuidancePreservesProtectedErrors(t *testing.T) {
	for _, original := range []error{
		context.Canceled, context.DeadlineExceeded,
		&apperrors.PATError{RawJSON: `{"success":false,"code":"PAT_NO_PERMISSION"}`},
		apperrors.NewAuth("login", apperrors.WithHint("original hint")),
		apperrors.NewValidation("confirm", apperrors.WithReason("confirmation_required")),
	} {
		t.Run(fmt.Sprintf("%T/%s", original, original), func(t *testing.T) {
			r := &contextRuntime{sessionFn: func(context.Context, string, []string) (contextSession, error) { return contextSession{}, original }}
			cmd := newContextSetGetCommand(r)
			cmd.SetArgs([]string{"--context-set", "set-a"})
			if got := corecmd.ExecuteForTest(cmd); got != original {
				t.Fatalf("protected error changed: %v != %v", got, original)
			}
		})
	}
}

func TestCrossPlatformCoverageContextGuidanceLearningFailureDetails(t *testing.T) {
	wantActions := []any{"RETRY"}
	payload := map[string]any{"contextSetId": "set-a", "sourceScopeId": "source-a", "itemId": "item-a", "failures": []any{map[string]any{"stage": "PARSE", "reasonCode": "DOCUMENT_PARSE_FAILED", "errorCode": "INTERNAL_ERROR", "retryable": false}}, "availableActions": wantActions}
	got, err := runContextRefreshTest(t, []string{"item", "stat", "--context-set", "set-a", "--source-id", "source-a", "--item-id", "item-a"}, func(string, map[string]any) (transport.ToolCallResult, error) {
		return contextTestResult(t, payload), nil
	})
	if err != nil {
		t.Fatal(err)
	}
	data := got["data"].(map[string]any)
	failure := data["failures"].([]any)[0].(map[string]any)
	if !strings.Contains(fmt.Sprint(failure["hint"]), "解析") || failure["retryable"] != false || !reflect.DeepEqual(data["availableActions"], wantActions) {
		t.Fatalf("failure guidance lost or retry authority changed: %v", data)
	}
}

func TestCrossPlatformCoverageContextGuidanceAdmissionPolicyCategories(t *testing.T) {
	for _, tc := range []struct {
		name             string
		upload, learning bool
		global           any
		size             int64
		reason           string
		category         apperrors.Category
	}{
		{"org upload disabled", false, true, 10, 2, "context_file_unavailable", apperrors.CategoryAPI},
		{"org learning disabled", true, false, 10, 2, "context_file_unavailable", apperrors.CategoryAPI},
		{"global limit exceeded", true, true, 1, 2, "context_file_size_limit", apperrors.CategoryValidation},
		{"global limit absent", true, true, nil, 2, "context_file_policy_missing", apperrors.CategoryAPI},
		{"global limit invalid", true, true, 0, 2, "context_file_policy_missing", apperrors.CategoryAPI},
	} {
		t.Run(tc.name, func(t *testing.T) {
			capabilities := map[string]any{"uploadAvailable": tc.upload, "learningAvailable": tc.learning, "maxFileBytes": tc.global}
			err := contextFileAdmission(capabilities, contextUploadInput{Name: "fixture.txt", Size: tc.size})
			var typed *apperrors.Error
			if !errors.As(err, &typed) || typed.Category != tc.category || typed.Reason != tc.reason {
				t.Fatalf("wrong policy diagnosis: %+v", err)
			}
		})
	}
}

func TestCrossPlatformCoverageContextDurationLimitedAudioUsesGlobalByteLimit(t *testing.T) {
	format := map[string]any{
		"format": "AUDIO", "extensions": []any{"mp3"}, "uploadAvailable": true, "maxDurationSeconds": 3600,
	}
	capabilities := map[string]any{"uploadAvailable": true, "learningAvailable": true, "maxFileBytes": 10, "formatLimits": []any{format}}
	if err := contextFileAdmission(capabilities, contextUploadInput{Name: "fixture.mp3", Size: 10}); err != nil {
		t.Fatalf("advertised duration-limited audio rejected: %v", err)
	}
	if err := contextFileAdmission(capabilities, contextUploadInput{Name: "fixture.mp3", Size: 11}); err == nil {
		t.Fatal("audio bypassed the global byte limit")
	}
	delete(format, "maxDurationSeconds")
	if err := contextFileAdmission(capabilities, contextUploadInput{Name: "fixture.mp3", Size: 10}); err != nil {
		t.Fatalf("per-format duration metadata must not block upload admission: %v", err)
	}
}

func TestCrossPlatformCoverageContextAdmissionDelegatesFileTypeToServer(t *testing.T) {
	// Neither missing/empty formatLimits, missing directTextFileNames, nor per-format limits
	// may block any file type locally; the server owns all file-type and format-limit validation.
	for _, caps := range []map[string]any{
		{"uploadAvailable": true, "learningAvailable": true, "maxFileBytes": int64(1024)},
		{"uploadAvailable": true, "learningAvailable": true, "maxFileBytes": int64(1024), "formatLimits": []any{}},
		{
			"uploadAvailable":   true,
			"learningAvailable": true,
			"maxFileBytes":      int64(1024),
			"formatLimits": []any{
				map[string]any{"format": "PLAIN_TEXT", "extensions": []any{"txt"}, "uploadAvailable": false, "maxBytes": int64(1)},
			},
		},
	} {
		for _, name := range []string{
			".env", ".ENV", "Makefile", "makefile", "README", "prod.env",
			"script.bash", "script.zsh", "script.BASH", "voice.ogg", "voice.wma",
			"voice.flac", "voice.m4a", "notes.unknownext", "fake.png", "local.txt",
		} {
			if err := contextFileAdmission(caps, contextUploadInput{Name: name, Size: 100}); err != nil {
				t.Fatalf("file %q was blocked locally despite server-owned type validation: %v", name, err)
			}
		}
	}
}

func TestCrossPlatformCoverageContextGuidanceLocalValidationPointsToHelp(t *testing.T) {
	cmd := newContextItemProgressCommand(&contextRuntime{})
	cmd.SetArgs([]string{"--context-set", "set-a"})
	err := corecmd.ExecuteForTest(cmd)
	var typed *apperrors.Error
	if !errors.As(err, &typed) || typed.Category != apperrors.CategoryValidation || strings.Contains(typed.Hint, "结果尚未完整确认") || !reflect.DeepEqual(typed.Actions, []string{"dws ec item status --help"}) {
		t.Fatalf("validation incorrectly suggests business recovery: %+v", err)
	}
}

func TestCrossPlatformCoverageContextGuidanceRejectsFlagLikeOperationID(t *testing.T) {
	_, err := contextFileOperationResult(map[string]any{"operationId": "--help", "phase": "FAILED", "errorCode": "FILE_CLOSED"})
	var typed *apperrors.Error
	if !errors.As(err, &typed) || typed.Reason != "context_file_response_invalid" || len(typed.Actions) != 0 {
		t.Fatalf("unsafe task action: %+v", err)
	}
}

func TestCrossPlatformCoverageContextGuidanceUploadDiagnosticRecovery(t *testing.T) {
	file := contextManifest(t, "synthetic bytes")
	for _, tc := range []struct{ diagnostic, want string }{
		{"upload credentials unavailable", "凭据"},
		{"upload credentials expired or missing expiry", "有效期"},
		{"native upload metadata missing", "元信息"},
		{"native upload endpoint invalid", "受信"},
		{"native upload object invalid", "对象标识"},
		{"upload endpoint invalid", "协议"},
		{"upload endpoint domain not allowed", "域名"},
		{"upload form missing", "表单"},
		{"upload protocol unavailable", "不支持"},
		{"upload request invalid", "构造"},
		{"upload header invalid", "上传头"},
		{"native credentials unavailable", "凭据字段"},
		{"upload transport result unknown", "实际结果未知"},
		{"upload response missing", "确认响应"},
		{"upload HTTP status 503", "原任务"},
	} {
		t.Run(tc.diagnostic, func(t *testing.T) {
			r := &contextRuntime{transfer: func(context.Context, contextUploadInput, map[string]any) error {
				return contextUploadFailure(tc.diagnostic)
			}, sessionFn: func(context.Context, string, []string) (contextSession, error) {
				return contextSession{invoke: func(_ context.Context, tool string, _ map[string]any) (transport.ToolCallResult, error) {
					if tool == "context_file_capabilities" {
						capabilities := contextTestCapabilities()
						capabilities["formatLimits"].([]any)[0].(map[string]any)["extensions"] = []any{"json"}
						return contextTestResult(t, capabilities), nil
					}
					if tool != "context_file_upload_init" {
						t.Fatalf("unconfirmed transfer continued to %s", tool)
					}
					return contextTestResult(t, map[string]any{"uploadId": "upload-a", "operationId": "op-a"}), nil
				}}, nil
			}}
			_, err := r.uploadContextFile(context.Background(), map[string]any{"contextSetId": "set-a", "file": file})
			var typed *apperrors.Error
			if !errors.As(err, &typed) || typed.Reason != "context_file_transfer_unconfirmed" || !strings.Contains(typed.Hint, tc.want) || typed.Retryable || !reflect.DeepEqual(typed.Actions, []string{"dws ec task status --operation-id op-a --format json"}) {
				t.Fatalf("unsafe diagnostic recovery: %+v", err)
			}
		})
	}
}

func TestCrossPlatformCoverageContextGuidanceWikiFailedStagesHaveHints(t *testing.T) {
	payload := map[string]any{"contextSetId": "set-a", "sources": []any{map[string]any{
		"sourceScopeId": "source-a", "wiki": map[string]any{"errorCode": "LEARNING_ITEM_FAILED"}, "buildProgress": map[string]any{
			"status": "failed", "errorCode": "LEARNING_ITEM_FAILED", "suggestedAction": "RETRY",
			"stages": []any{map[string]any{"stage": "wiki_authoring", "status": "failed", "errorCode": "LEARNING_ITEM_FAILED"}, map[string]any{"stage": "next", "status": "pending"}},
		},
	}}}
	got, err := runContextRefreshTest(t, []string{"wiki", "stat", "--context-set", "set-a", "--view", "status"}, func(string, map[string]any) (transport.ToolCallResult, error) {
		return contextTestResult(t, payload), nil
	})
	if err != nil {
		t.Fatal(err)
	}
	progress := got["data"].(map[string]any)["result"].(map[string]any)["sources"].([]any)[0].(map[string]any)["buildProgress"].(map[string]any)
	stage := progress["stages"].([]any)[0].(map[string]any)
	wiki := got["data"].(map[string]any)["result"].(map[string]any)["sources"].([]any)[0].(map[string]any)["wiki"].(map[string]any)
	if wiki["hint"] == nil || progress["stages"].([]any)[1].(map[string]any)["hint"] != nil {
		t.Fatalf("Wiki failure or healthy stage hint incorrect: %v", got)
	}
	if progress["hint"] == nil || stage["hint"] == nil || progress["suggestedAction"] != "RETRY" || stage["errorCode"] != "LEARNING_ITEM_FAILED" || stage["status"] != "failed" {
		t.Fatalf("missing stage recovery or changed native failure: %v", progress)
	}
}
