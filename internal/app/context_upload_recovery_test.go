// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package app

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/transport"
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

func TestCrossPlatformCoverageContextGuidanceCreateSpaceThenFormatRejectRecovery(t *testing.T) {
	const createdSpaceID = "11111111-2222-3333-4444-555555555555"
	for _, rejectTool := range []string{contextFilePrepareTool, "context_file_upload_init"} {
		t.Run(rejectTool, func(t *testing.T) {
			var calls []string
			transferCalls := 0
			runtime := &contextRuntime{
				transfer: func(context.Context, contextUploadInput, map[string]any) error {
					transferCalls++
					return nil
				},
				sessionFn: func(_ context.Context, _ string, _ []string) (contextSession, error) {
					return contextSession{invoke: func(_ context.Context, tool string, _ map[string]any) (transport.ToolCallResult, error) {
						calls = append(calls, tool)
						switch tool {
						case "context_file_capabilities":
							return contextTestResult(t, contextTestCapabilities()), nil
						case contextCompleteCreateTool:
							return contextTestResult(t, map[string]any{"contextSetId": createdSpaceID, "status": "ACTIVE"}), nil
						case contextFilePrepareTool:
							if rejectTool == contextFilePrepareTool {
								return contextTestResult(t, map[string]any{"success": false, "errorCode": "FILE_UNSUPPORTED_FORMAT", "errorMsg": "unsupported format"}), nil
							}
							return contextTestResult(t, map[string]any{"contextSetId": createdSpaceID, "contextStatus": "ACTIVE", "uploadReady": true}), nil
						case "context_file_upload_init":
							return contextTestResult(t, map[string]any{"success": false, "errorCode": "FILE_UNSUPPORTED_FORMAT", "errorMsg": "unsupported format"}), nil
						default:
							t.Fatalf("unexpected tool after rejection: %s", tool)
							return transport.ToolCallResult{}, nil
						}
					}}, nil
				},
			}
			file := contextManifest(t, "synthetic bytes")
			got, exit := contextGuidanceRunRoot(t, runtime, "put", "--name", "新建测试空间", "--file", file, "--yes")
			info := got["error"].(map[string]any)
			details := info["details"].(map[string]any)
			wantStage := "file_prepare"
			if rejectTool == "context_file_upload_init" {
				wantStage = "file_upload_init"
			}
			if exit != 1 || info["upstream_code"] != "FILE_UNSUPPORTED_FORMAT" || info["stage"] != wantStage ||
				details["write_request_sent"] != true || details["contextSetId"] != createdSpaceID || info["retryable"] == true {
				t.Fatalf("unexpected recovery receipt after create+reject: exit=%d body=%v", exit, got)
			}
			if transferCalls != 0 || calls[len(calls)-1] != rejectTool {
				t.Fatalf("extra writes sent after rejection: transfer=%d calls=%v", transferCalls, calls)
			}
		})
	}
}

func TestCrossPlatformCoverageContextPutNameRejectsExplicitCapabilityDenialBeforeCreateSpace(t *testing.T) {
	dir := t.TempDir()
	disallowedFile := filepath.Join(dir, "blocked.pdf")
	if err := os.WriteFile(disallowedFile, []byte("0123456789"), 0600); err != nil {
		t.Fatal(err)
	}
	oversizeTxt := filepath.Join(dir, "big.txt")
	if err := os.WriteFile(oversizeTxt, []byte("0123456789abcdef"), 0600); err != nil {
		t.Fatal(err)
	}
	directTextFile := filepath.Join(dir, "Makefile")
	if err := os.WriteFile(directTextFile, []byte("all:\n\techo hi\n"), 0600); err != nil {
		t.Fatal(err)
	}

	caps := map[string]any{
		"uploadAvailable":     true,
		"learningAvailable":   true,
		"maxFileBytes":        int64(1024),
		"directTextFileNames": []any{"Makefile"},
		"formatLimits": []any{
			map[string]any{"format": "PDF", "extensions": []any{"pdf"}, "uploadAvailable": false, "maxBytes": int64(1024)},
			map[string]any{"format": "PLAIN_TEXT", "extensions": []any{"txt"}, "uploadAvailable": true, "maxBytes": int64(8)},
			map[string]any{"format": "DIRECT_TEXT", "extensions": []any{}, "uploadAvailable": false, "maxBytes": int64(1024)},
		},
	}

	for _, tc := range []struct {
		name       string
		file       string
		wantReason string
	}{
		{"explicit disabled format", disallowedFile, "context_file_format_unavailable"},
		{"explicit format maxBytes exceeded", oversizeTxt, "context_file_size_limit"},
		{"explicit disabled directTextFileNames", directTextFile, "context_file_format_unavailable"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls []string
			transferCalls := 0
			runtime := &contextRuntime{
				transfer: func(context.Context, contextUploadInput, map[string]any) error {
					transferCalls++
					return nil
				},
				sessionFn: func(_ context.Context, _ string, _ []string) (contextSession, error) {
					return contextSession{invoke: func(_ context.Context, tool string, _ map[string]any) (transport.ToolCallResult, error) {
						calls = append(calls, tool)
						if tool == "context_file_capabilities" {
							return contextTestResult(t, caps), nil
						}
						t.Fatalf("explicitly rejected file must not call %s", tool)
						return transport.ToolCallResult{}, nil
					}}, nil
				},
			}
			got, exit := contextGuidanceRunRoot(t, runtime, "put", "--name", "不应创建的空间", "--file", tc.file, "--yes")
			info := got["error"].(map[string]any)
			if exit != 3 || info["type"] != "validation" || info["subtype"] != tc.wantReason || info["retryable"] == true {
				t.Fatalf("unexpected pre-create rejection: exit=%d body=%#v", exit, got)
			}
			if !reflect.DeepEqual(calls, []string{"context_file_capabilities"}) || transferCalls != 0 {
				t.Fatalf("pre-create denial leaked writes: calls=%v transfers=%d", calls, transferCalls)
			}
		})
	}
}
