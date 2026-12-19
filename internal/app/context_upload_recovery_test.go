// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package app

import (
	"context"
	"fmt"
	"reflect"
	"strings"
	"testing"

	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
)

func TestCrossPlatformCoverageContextGuidanceUploadFailureStages(t *testing.T) {
	for _, tc := range []struct {
		tool, stage string
		writeSent   bool
		operation   bool
	}{
		{"context_file_capabilities", "file_capabilities", false, false},
		{"context_file_upload_init", "file_upload_init", true, false},
		{"context_file_upload_complete", "file_upload_complete", true, true},
	} {
		t.Run(tc.stage, func(t *testing.T) {
			runtime, calls := contextGuidanceHTTPFixture(t, func(tool string, _ map[string]any) map[string]any {
				if tool == tc.tool {
					return map[string]any{"success": false, "errorCode": "NOT_FOUND_OR_FORBIDDEN", "errorMsg": "unavailable"}
				}
				switch tool {
				case "context_file_capabilities":
					capabilities := contextTestCapabilities()
					capabilities["formatLimits"].([]any)[0].(map[string]any)["extensions"] = []any{"json"}
					return capabilities
				case "context_file_upload_init":
					return map[string]any{"uploadId": "upload-a", "operationId": "op-a", "credential": "never-publish-this"}
				default:
					t.Fatalf("unexpected call %s", tool)
					return nil
				}
			})
			runtime.transfer = func(context.Context, contextUploadInput, map[string]any) error { return nil }
			file := contextManifest(t, "synthetic bytes")
			first, exit := contextGuidanceRunRoot(t, runtime, "put", "--context-set", "set-a", "--file", file, "--yes")
			info := first["error"].(map[string]any)
			details, _ := info["details"].(map[string]any)
			if exit != 1 || info["upstream_code"] != "NOT_FOUND_OR_FORBIDDEN" || info["stage"] != tc.stage || details["write_request_sent"] != tc.writeSent || info["retryable"] == true {
				t.Fatalf("missing stage or unsafe retry authority: %v", first)
			}
			if !tc.writeSent && (info["execution_started"] != false || !strings.Contains(fmt.Sprint(info["hint"]), "尚未发出写请求")) {
				t.Fatalf("pre-write failure blocked as unknown upload: %v", first)
			}
			if tc.writeSent && (info["execution_started"] != nil || !strings.Contains(fmt.Sprint(info["hint"]), "不得重新执行 put")) {
				t.Fatalf("write receipt incorrectly considered safe to replay: %v", first)
			}
			if tc.stage == "file_upload_init" && !strings.Contains(fmt.Sprint(info["hint"]), "尚未取得上传凭证") {
				t.Fatalf("initialization and file transfer were conflated: %v", first)
			}
			if tc.operation && (details["operationId"] != "op-a" || details["uploadId"] != "upload-a" || !strings.Contains(fmt.Sprint(info["actions"]), "--operation-id op-a")) {
				t.Fatalf("lost known task identity: %v", first)
			}
			if strings.Contains(fmt.Sprint(first), "never-publish-this") || (*calls)[len(*calls)-1] != tc.tool {
				t.Fatalf("credentials leaked or execution continued: %v %v", first, *calls)
			}
		})
	}
}

func TestCrossPlatformCoverageContextGuidanceClosedOperationStopsPolling(t *testing.T) {
	for _, code := range []string{"FILE_UPLOAD_CLOSED", "FILE_UPLOAD_EXPIRED", "FILE_CLOSED"} {
		t.Run(code, func(t *testing.T) {
			runtime, calls := contextGuidanceHTTPFixture(t, func(string, map[string]any) map[string]any {
				return map[string]any{"operationId": "op-a", "phase": "FAILED", "errorCode": code}
			})
			got, exit := contextGuidanceRunRoot(t, runtime, "task", "status", "--operation-id", "op-a")
			info := got["error"].(map[string]any)
			if exit != 1 || info["upstream_code"] != code || info["retryable"] == true || info["actions"] != nil || !strings.Contains(fmt.Sprint(info["hint"]), "停止本轮自动恢复") || len(*calls) != 1 {
				t.Fatalf("closed task suggests polling or replay: %v %v", got, *calls)
			}
		})
	}
}

func TestCrossPlatformCoverageContextGuidancePreservesRetryDecision(t *testing.T) {
	for _, retryable := range []bool{false, true} {
		cmd := newContextSetGetCommand(&contextRuntime{})
		original := apperrors.NewAPI("unavailable", apperrors.WithReason("context_business_error"), apperrors.WithRetryable(retryable), apperrors.WithRetryAfterSeconds(9), apperrors.WithServerDiag(apperrors.ServerDiagnostics{ServerErrorCode: "NOT_FOUND_OR_FORBIDDEN"}))
		got := contextRecoverError(original, cmd, "ec stat", "read").(*apperrors.Error)
		if got.Retryable != retryable || !got.RetryableSet || !reflect.DeepEqual(got.RetryAfterSeconds, original.(*apperrors.Error).RetryAfterSeconds) {
			t.Fatalf("retry decision changed: %+v", got)
		}
	}
}

func TestCrossPlatformCoverageContextGuidanceHTTPPreservesServerRetryDecision(t *testing.T) {
	for _, retryable := range []bool{false, true} {
		t.Run(fmt.Sprint(retryable), func(t *testing.T) {
			runtime, calls := contextGuidanceHTTPFixture(t, func(string, map[string]any) map[string]any {
				return map[string]any{"success": false, "errorCode": "NOT_FOUND_OR_FORBIDDEN", "errorMsg": "unavailable", "retryable": retryable}
			})
			got, exit := contextGuidanceRunRoot(t, runtime, "stat", "--context-set", "set-a")
			info := got["error"].(map[string]any)
			if exit != 1 || (info["retryable"] == true) != retryable || len(*calls) != 1 {
				t.Fatalf("server retry decision lost or automatically replayed: %v %v", got, *calls)
			}
		})
	}
}

func TestCrossPlatformCoverageContextGuidanceUploadRetryDoesNotEscapeSubrequest(t *testing.T) {
	for _, writeSent := range []bool{false, true} {
		original := apperrors.NewAPI("unavailable", apperrors.WithReason("context_business_error"), apperrors.WithRetryable(true))
		got := contextUploadRecoveryError(original, "file_upload_init", writeSent, "set-a", "", "").(*apperrors.Error)
		if got.Retryable == writeSent || !got.RetryableSet || original.(*apperrors.Error).Retryable != true {
			t.Fatalf("subrequest retry escaped composite boundary or original mutated: %+v", got)
		}
	}
}

func TestCrossPlatformCoverageContextGuidanceTaskUnavailableAfterUpload(t *testing.T) {
	for _, terminal := range []bool{false, true} {
		t.Run(fmt.Sprint(terminal), func(t *testing.T) {
			runtime, calls := contextGuidanceHTTPFixture(t, func(tool string, args map[string]any) map[string]any {
				if tool != "context_file_operation_get" || args["operationId"] != "op-a" {
					t.Fatalf("wrong task readback: %s %v", tool, args)
				}
				if terminal {
					return map[string]any{"operationId": "op-a", "phase": "FAILED", "errorCode": "NOT_FOUND_OR_FORBIDDEN"}
				}
				return map[string]any{"success": false, "errorCode": "NOT_FOUND_OR_FORBIDDEN", "errorMsg": "unavailable"}
			})
			got, exit := contextGuidanceRunRoot(t, runtime, "task", "status", "--operation-id", "op-a")
			info := got["error"].(map[string]any)
			if exit != 1 || len(*calls) != 1 || info["upstream_code"] != "NOT_FOUND_OR_FORBIDDEN" {
				t.Fatalf("wrong task result: %v %v", got, *calls)
			}
			if terminal {
				if info["subtype"] != "context_file_operation_failed" || info["retryable"] == true {
					t.Fatalf("terminal task was promoted to a retryable query: %v", got)
				}
			} else if info["retryable"] != true || !strings.Contains(fmt.Sprint(info["hint"]), "集中复查原任务") ||
				!strings.Contains(fmt.Sprint(info["actions"]), "--operation-id op-a") {
				t.Fatalf("lost safe recovery for the original task: %v", got)
			}
		})
	}
}
