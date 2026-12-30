// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/transport"
)

func TestCrossPlatformCoverageContextFileVersionAndReplaceSuccess(t *testing.T) {
	const (
		setID  = "61a44510-4147-49eb-a4ba-dc8f69d9ca9b"
		fileA  = "0ea71ddf-fbe8-47a9-b516-0c2e456f6473"
		oldVer = "9a9d9d125765c6c5c4d46d06ba0fbf7db6b84c4479ccc9b877450ca0957f6bd7"
		newVer = "4d7ea0924130c5c6a73dcb661f6b7a714092b2d8c5bb682674231a1b2dae0283"
		opID   = "rpR-007708ab7b2e33096bffdbcb47a80d2c"
		taskID = "fbfbe157-4bf7-4897-9404-e7e925b56b6e"
	)

	dir := t.TempDir()
	localPath := filepath.Join(dir, "policy.md")
	body := []byte("报销审批时限：5 个工作日。\n")
	if err := os.WriteFile(localPath, body, 0o600); err != nil {
		t.Fatal(err)
	}
	wantSumBytes := sha256.Sum256(body)
	wantSum := hex.EncodeToString(wantSumBytes[:])

	var calls []string
	var transferredBytes []byte
	var gotTicket map[string]any
	runtime := &contextRuntime{
		flags: &GlobalFlags{Yes: true},
		keyFn: func() (string, error) { return "generated-key-01", nil },
		sessionFn: func(_ context.Context, mcpID string, scope []string) (contextSession, error) {
			if mcpID != contextSourceMCPID || len(scope) != 1 || scope[0] != setID {
				t.Fatalf("unexpected session scope: %s %v", mcpID, scope)
			}
			return contextSession{
				invoke: func(_ context.Context, tool string, args map[string]any) (transport.ToolCallResult, error) {
					calls = append(calls, tool)
					switch tool {
					case contextFileVersionGetTool:
						if args["fileId"] != fileA {
							t.Fatalf("unexpected version args: %v", args)
						}
						return contextTestResult(t, map[string]any{
							"success": true,
							"result": map[string]any{
								"contextSetId":   setID,
								"fileId":         fileA,
								"currentVersion": oldVer,
							},
						}), nil
					case contextFileReplaceInitTool:
						if args["expectedVersion"] != oldVer || args["sha256"] != wantSum || args["originalName"] != "policy.md" || args["declaredContentType"] != "text/markdown" {
							t.Fatalf("unexpected init args: %v", args)
						}
						return contextTestResult(t, map[string]any{
							"success": true,
							"result": map[string]any{
								"contextSetId":   setID,
								"fileId":         fileA,
								"operationId":    opID,
								"uploadId":       "ticket-1",
								"phase":          "RESERVED",
								"currentVersion": oldVer,
								"uploadUrl":      "https://oss.aliyuncs.com/secret-signed-url",
								"uploadHeaders":  map[string]any{"Authorization": "OSS secret", "x-oss-date": "Tue, 22 Dec 2026 00:00:00 GMT"},
								"expiresAt":      time.Now().Add(10 * time.Minute).UnixMilli(),
							},
						}), nil
					case contextFileReplaceCompleteTool:
						if args["operationId"] != opID || args["uploadId"] != "ticket-1" {
							t.Fatalf("unexpected complete args: %v", args)
						}
						return contextTestResult(t, map[string]any{
							"success": true,
							"result": map[string]any{
								"contextSetId":    setID,
								"fileId":          fileA,
								"operationId":     opID,
								"phase":           "COMMITTED",
								"previousVersion": oldVer,
								"newVersion":      newVer,
								"currentVersion":  newVer,
								"learningTaskId":  taskID,
								"dispatchState":   "SENT",
								"uploadUrl":       "https://should-be-stripped.aliyuncs.com",
							},
						}), nil
					case contextFileReplaceGetTool:
						if args["operationId"] != opID || args["fileId"] != fileA {
							t.Fatalf("unexpected status args: %v", args)
						}
						return contextTestResult(t, map[string]any{
							"success": true,
							"result": map[string]any{
								"contextSetId":    setID,
								"fileId":          fileA,
								"operationId":     opID,
								"phase":           "COMMITTED",
								"previousVersion": oldVer,
								"newVersion":      newVer,
								"currentVersion":  newVer,
								"learningTaskId":  taskID,
								"dispatchState":   "SENT",
							},
						}), nil
					default:
						t.Fatalf("unexpected tool: %s", tool)
						return transport.ToolCallResult{}, nil
					}
				},
			}, nil
		},
		transfer: func(_ context.Context, input contextUploadInput, meta map[string]any) error {
			gotTicket = meta
			data, readErr := io.ReadAll(input.Reader)
			if readErr != nil {
				return readErr
			}
			transferredBytes = data
			return nil
		},
	}

	// 1. ec file version
	verGot, exit := contextGuidanceRunRoot(t, runtime, "file", "version", "--context-set", setID, "--file-id", fileA)
	if exit != 0 || verGot["outcome"] != "success" {
		t.Fatalf("version failed: exit=%d %v", exit, verGot)
	}
	verData := verGot["data"].(map[string]any)
	if verData["currentVersion"] != oldVer || verData["fileId"] != fileA {
		t.Fatalf("unexpected version data: %v", verData)
	}

	// 2. ec file replace --file
	repGot, exit := contextGuidanceRunRoot(t, runtime, "file", "replace",
		"--context-set", setID, "--file-id", fileA, "--expected-version", oldVer, "--file", localPath, "--yes")
	if exit != 0 || repGot["outcome"] != "success" {
		t.Fatalf("replace failed: exit=%d %v", exit, repGot)
	}
	if string(transferredBytes) != string(body) {
		t.Fatalf("uploaded bytes mismatch: %q", string(transferredBytes))
	}
	if gotTicket["credentialsAvailable"] != true || gotTicket["uploadType"] != "OSS_PRESIGNED_PUT" {
		t.Fatalf("ticket normalization failed: %v", gotTicket)
	}
	repData := repGot["data"].(map[string]any)
	if repData["previousVersion"] != oldVer || repData["newVersion"] != newVer || repData["learningTaskId"] != taskID || repData["dispatchState"] != "SENT" || repData["idempotentReplay"] != false || repData["learningReady"] != false {
		t.Fatalf("unexpected replace data: %v", repData)
	}
	if repData["idempotencyKey"] != "dws-context-file-replace-generated-key-01" {
		t.Fatalf("unexpected generated idempotencyKey: %v", repData["idempotencyKey"])
	}
	sanitized := repData["result"].(map[string]any)
	if _, leaked := sanitized["uploadUrl"]; leaked {
		t.Fatalf("uploadUrl leaked into output: %v", sanitized)
	}
	nextCmds := repData["nextCommands"].([]any)
	if len(nextCmds) < 2 || !strings.Contains(nextCmds[0].(string), "dws ec item availability --context-set "+setID+" --item-ids "+fileA) {
		t.Fatalf("missing item availability next command: %v", nextCmds)
	}

	// 3. ec file replace-status
	statGot, exit := contextGuidanceRunRoot(t, runtime, "file", "replace-status",
		"--context-set", setID, "--file-id", fileA, "--operation-id", opID)
	if exit != 0 || statGot["outcome"] != "success" {
		t.Fatalf("replace-status failed: exit=%d %v", exit, statGot)
	}
	statData := statGot["data"].(map[string]any)
	if statData["operationId"] != opID || statData["phase"] != "COMMITTED" || statData["newVersion"] != newVer {
		t.Fatalf("unexpected replace-status data: %v", statData)
	}
	if strings.Join(calls, ",") != "context_file_version_get,context_file_replace_init,context_file_replace_complete,context_file_replace_get" {
		t.Fatalf("unexpected call sequence: %v", calls)
	}
}

func TestCrossPlatformCoverageContextFileReplaceContentAndIdempotentReplay(t *testing.T) {
	const (
		setID   = "61a44510-4147-49eb-a4ba-dc8f69d9ca9b"
		fileID  = "0ea71ddf-fbe8-47a9-b516-0c2e456f6473"
		oldVer  = "v1-old"
		newVer  = "v2-new"
		opID    = "rpR-replay-op-1"
		idemKey = "replace-policy-idem-001"
	)

	content := "报销审批时限：5 个工作日。"
	sumBytes := sha256.Sum256([]byte(content))
	wantSum := hex.EncodeToString(sumBytes[:])

	transferCalled := false
	completeCalled := false
	runtime := &contextRuntime{
		flags: &GlobalFlags{Yes: true},
		sessionFn: func(_ context.Context, _ string, _ []string) (contextSession, error) {
			return contextSession{
				invoke: func(_ context.Context, tool string, args map[string]any) (transport.ToolCallResult, error) {
					switch tool {
					case contextFileReplaceInitTool:
						if args["originalName"] != "replaced.md" || args["idempotencyKey"] != idemKey || args["sha256"] != wantSum {
							t.Fatalf("unexpected content init args: %v", args)
						}
						return contextTestResult(t, map[string]any{
							"success": true,
							"result": map[string]any{
								"contextSetId":    setID,
								"fileId":          fileID,
								"operationId":     opID,
								"phase":           "COMMITTED",
								"previousVersion": oldVer,
								"newVersion":      newVer,
								"currentVersion":  newVer,
								"learningTaskId":  "msg-replayed-1",
								"dispatchState":   "SENT",
							},
						}), nil
					case contextFileReplaceCompleteTool:
						completeCalled = true
						return transport.ToolCallResult{}, errors.New("should not call complete on committed replay")
					default:
						return transport.ToolCallResult{}, errors.New("unexpected tool")
					}
				},
			}, nil
		},
		transfer: func(_ context.Context, _ contextUploadInput, _ map[string]any) error {
			transferCalled = true
			return errors.New("should not upload on committed replay")
		},
	}

	got, exit := contextGuidanceRunRoot(t, runtime, "file", "replace",
		"--context-set", setID, "--file-id", fileID, "--expected-version", oldVer,
		"--content", content, "--idempotency-key", idemKey, "--yes")
	if exit != 0 || got["outcome"] != "success" {
		t.Fatalf("idempotent replay failed: exit=%d %v", exit, got)
	}
	if transferCalled || completeCalled {
		t.Fatalf("replay should skip upload and complete: transfer=%v complete=%v", transferCalled, completeCalled)
	}
	data := got["data"].(map[string]any)
	if data["idempotentReplay"] != true || data["learningTaskId"] != "msg-replayed-1" || data["idempotencyKey"] != idemKey {
		t.Fatalf("unexpected replay payload: %v", data)
	}

	// Verify --content dry-run with custom --filename
	dryRT := &contextRuntime{
		flags: &GlobalFlags{DryRun: true},
		keyFn: func() (string, error) { return "dry-key", nil },
		sessionFn: func(_ context.Context, _ string, _ []string) (contextSession, error) {
			t.Fatal("dry-run should not open session")
			return contextSession{}, nil
		},
	}
	dryGot, dryExit := contextGuidanceRunRoot(t, dryRT, "file", "replace",
		"--context-set", setID, "--file-id", fileID, "--expected-version", oldVer,
		"--content", content, "--filename", "custom.txt", "--dry-run")
	if dryExit != 0 || dryGot["dry_run"] != true {
		t.Fatalf("dry-run failed: exit=%d %v", dryExit, dryGot)
	}
	dryData := dryGot["data"].(map[string]any)
	if dryData["originalName"] != "custom.txt" || dryData["sha256"] != wantSum || dryData["declaredContentType"] != "text/plain" {
		t.Fatalf("unexpected dry-run data: %v", dryData)
	}
}

func TestCrossPlatformCoverageContextFileReplaceFailurePathsAndRecovery(t *testing.T) {
	const (
		setID  = "61a44510-4147-49eb-a4ba-dc8f69d9ca9b"
		fileID = "0ea71ddf-fbe8-47a9-b516-0c2e456f6473"
		opID   = "rpR-fail-op-1"
	)

	t.Run("unknown init preserves the generated key", func(t *testing.T) {
		var keys []string
		rt := contextStubSession(t, func(tool string, args map[string]any) (transport.ToolCallResult, error) {
			if tool != contextFileReplaceInitTool {
				t.Fatal(tool)
			}
			keys = append(keys, args["idempotencyKey"].(string))
			return transport.ToolCallResult{}, apperrors.NewAPI("response unavailable", apperrors.WithReason("published_mcp_execution_unknown"), apperrors.WithDetails(map[string]any{"operationId": opID}))
		})
		rt.keyFn = func() (string, error) { return "original", nil }
		got, exit := contextGuidanceRunRoot(t, rt, "file", "replace", "--context-set", setID, "--file-id", fileID, "--expected-version", "v1", "--content", "x", "--yes")
		if exit == 0 || len(keys) != 2 || keys[0] != keys[1] || keys[0] != "dws-context-file-replace-original" {
			t.Fatalf("%v %v", keys, got)
		}
		e := got["error"].(map[string]any)
		details := e["details"].(map[string]any)
		if details["idempotencyKey"] != keys[0] || details["contextSetId"] != setID || details["fileId"] != fileID || details["operationId"] != opID || !strings.Contains(e["actions"].([]any)[0].(string), opID) {
			t.Fatal(e)
		}
	})

	t.Run("init rejects a different space before upload", func(t *testing.T) {
		var initialized bool
		rt := contextStubSession(t, func(tool string, args map[string]any) (transport.ToolCallResult, error) {
			if initialized || tool != contextFileReplaceInitTool {
				t.Fatalf("expected only one replace init, got unexpected call to %s", tool)
			}
			initialized = true
			if args["contextSetId"] != setID || args["fileId"] != fileID {
				t.Fatalf("unexpected replace target: %v", args)
			}
			return contextTestResult(t, map[string]any{"success": true, "result": map[string]any{
				"contextSetId": "c6f36055-68a1-4758-9b6e-6cc84d70e085",
				"fileId":       fileID,
				"operationId":  opID,
				"phase":        "RESERVED",
				"uploadId":     "ticket-1",
				"uploadUrl":    "https://oss.aliyuncs.com/signed",
			}}), nil
		})
		rt.transfer = func(context.Context, contextUploadInput, map[string]any) error {
			t.Error("must not upload with a ticket for another space")
			return nil
		}
		got, exit := contextGuidanceRunRoot(t, rt, "file", "replace",
			"--context-set", setID, "--file-id", fileID, "--expected-version", "v1", "--content", "x", "--yes")
		if !initialized || exit != 1 || got["error"].(map[string]any)["subtype"] != "context_file_response_invalid" {
			t.Fatalf("initialized=%t exit=%d %v", initialized, exit, got)
		}
	})

	for _, field := range []string{"contextSetId", "operationId", "newVersion"} {
		for _, command := range []string{"replace-status", "replace"} {
			t.Run(command+" rejects invalid "+field, func(t *testing.T) {
				rt := contextStubSession(t, func(tool string, args map[string]any) (transport.ToolCallResult, error) {
					result := map[string]any{"contextSetId": setID, "fileId": fileID, "operationId": opID, "phase": "COMMITTED", "newVersion": "v2"}
					if tool == contextFileReplaceInitTool {
						result["phase"] = "RESERVED"
						result["uploadUrl"] = "https://oss.aliyuncs.com/signed"
						result["uploadId"] = "ticket-1"
					} else if field == "newVersion" {
						delete(result, field)
					} else {
						result[field] = "other"
					}
					return contextTestResult(t, map[string]any{"success": true, "result": result}), nil
				})
				rt.transfer = func(context.Context, contextUploadInput, map[string]any) error { return nil }
				args := []string{"file", command, "--context-set", setID, "--file-id", fileID}
				if command == "replace" {
					args = append(args, "--expected-version", "v1", "--content", "x", "--yes")
				} else {
					args = append(args, "--operation-id", opID)
				}
				got, exit := contextGuidanceRunRoot(t, rt, args...)
				if exit != 1 || got["error"].(map[string]any)["subtype"] != "context_file_response_invalid" {
					t.Fatalf("exit=%d %v", exit, got)
				}
			})
		}
	}

	t.Run("external source rejected with source refresh guidance", func(t *testing.T) {
		rt := &contextRuntime{
			sessionFn: func(_ context.Context, _ string, _ []string) (contextSession, error) {
				return contextSession{
					invoke: func(_ context.Context, _ string, _ map[string]any) (transport.ToolCallResult, error) {
						return contextTestResult(t, map[string]any{
							"success":   false,
							"errorCode": "SOURCE_MANAGED_EXTERNALLY",
							"errorMsg":  "Dataset replacement rejected",
						}), nil
					},
				}, nil
			},
		}
		got, exit := contextGuidanceRunRoot(t, rt, "file", "version", "--context-set", setID, "--file-id", fileID)
		if exit == 0 {
			t.Fatalf("expected failure, got: %v", got)
		}
		errObj := got["error"].(map[string]any)
		if errObj["upstream_code"] != "SOURCE_MANAGED_EXTERNALLY" || !strings.Contains(errObj["hint"].(string), "source refresh") {
			t.Fatalf("unexpected external source error: %v", errObj)
		}
	})

	t.Run("stale expected version rejected with VERSION_CONFLICT", func(t *testing.T) {
		rt := &contextRuntime{
			flags: &GlobalFlags{Yes: true},
			keyFn: func() (string, error) { return "k1", nil },
			sessionFn: func(_ context.Context, _ string, _ []string) (contextSession, error) {
				return contextSession{
					invoke: func(_ context.Context, _ string, _ map[string]any) (transport.ToolCallResult, error) {
						return contextTestResult(t, map[string]any{
							"success":   false,
							"errorCode": "VERSION_CONFLICT",
							"errorMsg":  "Dataset replacement rejected",
						}), nil
					},
				}, nil
			},
		}
		got, exit := contextGuidanceRunRoot(t, rt, "file", "replace",
			"--context-set", setID, "--file-id", fileID, "--expected-version", "stale-v0", "--content", "v2", "--yes")
		if exit == 0 {
			t.Fatalf("expected conflict error, got: %v", got)
		}
		errObj := got["error"].(map[string]any)
		if errObj["upstream_code"] != "VERSION_CONFLICT" {
			t.Fatalf("unexpected error: %v", errObj)
		}
	})

	t.Run("upload transfer failure preserves original version and guides replace-status", func(t *testing.T) {
		rt := &contextRuntime{
			flags: &GlobalFlags{Yes: true},
			keyFn: func() (string, error) { return "k2", nil },
			sessionFn: func(_ context.Context, _ string, _ []string) (contextSession, error) {
				return contextSession{
					invoke: func(_ context.Context, tool string, _ map[string]any) (transport.ToolCallResult, error) {
						if tool != contextFileReplaceInitTool {
							t.Fatalf("complete must not be called when upload fails: %s", tool)
						}
						return contextTestResult(t, map[string]any{
							"success": true,
							"result": map[string]any{
								"contextSetId": setID,
								"fileId":       fileID,
								"operationId":  opID,
								"uploadId":     "ticket-fail",
								"phase":        "RESERVED",
								"uploadUrl":    "https://oss.aliyuncs.com/signed",
								"expiresAt":    time.Now().Add(5 * time.Minute).UnixMilli(),
							},
						}), nil
					},
				}, nil
			},
			transfer: func(_ context.Context, _ contextUploadInput, _ map[string]any) error {
				return contextUploadFailure("upload HTTP status 403")
			},
		}
		got, exit := contextGuidanceRunRoot(t, rt, "file", "replace",
			"--context-set", setID, "--file-id", fileID, "--expected-version", "v1", "--content", "v2", "--yes")
		if exit == 0 {
			t.Fatalf("expected transfer failure, got: %v", got)
		}
		errObj := got["error"].(map[string]any)
		if errObj["subtype"] != "context_file_transfer_unconfirmed" || !strings.Contains(errObj["message"].(string), "原有效版本未被覆盖") {
			t.Fatalf("unexpected transfer error: %v", errObj)
		}
		actions := errObj["actions"].([]any)
		if len(actions) == 0 || !strings.Contains(actions[0].(string), "dws ec file replace-status --context-set "+setID+" --file-id "+fileID+" --operation-id "+opID) {
			t.Fatalf("missing replace-status recovery action: %v", actions)
		}
	})

	t.Run("complete in-flight mutex CHAT-B100-01-01-013 guides replace-status", func(t *testing.T) {
		rt := &contextRuntime{
			flags: &GlobalFlags{Yes: true},
			keyFn: func() (string, error) { return "k3", nil },
			sessionFn: func(_ context.Context, _ string, _ []string) (contextSession, error) {
				return contextSession{
					invoke: func(_ context.Context, tool string, _ map[string]any) (transport.ToolCallResult, error) {
						if tool == contextFileReplaceInitTool {
							return contextTestResult(t, map[string]any{
								"success": true,
								"result": map[string]any{
									"contextSetId": setID,
									"fileId":       fileID,
									"operationId":  opID,
									"uploadId":     "ticket-2",
									"phase":        "RESERVED",
									"uploadUrl":    "https://oss.aliyuncs.com/signed",
									"expiresAt":    time.Now().Add(5 * time.Minute).UnixMilli(),
								},
							}), nil
						}
						return contextTestResult(t, map[string]any{
							"success":   false,
							"errorCode": "CHAT-B100-01-01-013",
							"errorMsg":  "Dataset replacement rejected",
						}), nil
					},
				}, nil
			},
			transfer: func(_ context.Context, _ contextUploadInput, _ map[string]any) error { return nil },
		}
		got, exit := contextGuidanceRunRoot(t, rt, "file", "replace",
			"--context-set", setID, "--file-id", fileID, "--expected-version", "v1", "--content", "v2", "--yes")
		if exit == 0 {
			t.Fatalf("expected error, got: %v", got)
		}
		errObj := got["error"].(map[string]any)
		if errObj["upstream_code"] != "CHAT-B100-01-01-013" || !strings.Contains(errObj["hint"].(string), "replace-status") {
			t.Fatalf("unexpected mutex error: %v", errObj)
		}
	})

	t.Run("local file modified during upload aborts before complete", func(t *testing.T) {
		dir := t.TempDir()
		p := filepath.Join(dir, "mutating.md")
		if err := os.WriteFile(p, []byte("initial"), 0o600); err != nil {
			t.Fatal(err)
		}
		rt := &contextRuntime{
			flags: &GlobalFlags{Yes: true},
			keyFn: func() (string, error) { return "k4", nil },
			sessionFn: func(_ context.Context, _ string, _ []string) (contextSession, error) {
				return contextSession{
					invoke: func(_ context.Context, tool string, _ map[string]any) (transport.ToolCallResult, error) {
						if tool != contextFileReplaceInitTool {
							t.Fatalf("must not complete when local file changed")
						}
						return contextTestResult(t, map[string]any{
							"success": true,
							"result": map[string]any{
								"contextSetId": setID,
								"fileId":       fileID,
								"operationId":  opID,
								"uploadId":     "ticket-mut",
								"phase":        "RESERVED",
								"uploadUrl":    "https://oss.aliyuncs.com/signed",
								"expiresAt":    time.Now().Add(5 * time.Minute).UnixMilli(),
							},
						}), nil
					},
				}, nil
			},
			transfer: func(_ context.Context, _ contextUploadInput, _ map[string]any) error {
				return os.WriteFile(p, []byte("mutated-longer-content"), 0o600)
			},
		}
		got, exit := contextGuidanceRunRoot(t, rt, "file", "replace",
			"--context-set", setID, "--file-id", fileID, "--expected-version", "v1", "--file", p, "--yes")
		if exit == 0 {
			t.Fatalf("expected file changed error, got: %v", got)
		}
		errObj := got["error"].(map[string]any)
		if errObj["subtype"] != "context_file_changed" {
			t.Fatalf("unexpected reason: %v", errObj)
		}
	})

	t.Run("unpublished MCP tool returns contract unavailable without execution", func(t *testing.T) {
		rt := &contextRuntime{
			sessionFn: func(_ context.Context, _ string, _ []string) (contextSession, error) {
				return contextSession{
					invoke: func(_ context.Context, _ string, _ map[string]any) (transport.ToolCallResult, error) {
						return transport.ToolCallResult{}, apperrors.NewDiscovery("missing", apperrors.WithReason("published_mcp_tool_not_found"))
					},
				}, nil
			},
		}
		got, exit := contextGuidanceRunRoot(t, rt, "file", "version", "--context-set", setID, "--file-id", fileID)
		if exit == 0 {
			t.Fatalf("expected discovery error, got: %v", got)
		}
		errObj := got["error"].(map[string]any)
		if errObj["subtype"] != "context_file_replace_contract_unavailable" {
			t.Fatalf("unexpected unavailable reason: %v", errObj)
		}
	})

	t.Run("replace-status RESERVED returns pending", func(t *testing.T) {
		rt := &contextRuntime{
			sessionFn: func(_ context.Context, _ string, _ []string) (contextSession, error) {
				return contextSession{
					invoke: func(_ context.Context, _ string, _ map[string]any) (transport.ToolCallResult, error) {
						return contextTestResult(t, map[string]any{
							"success": true,
							"result": map[string]any{
								"contextSetId": setID,
								"fileId":       fileID,
								"operationId":  opID,
								"phase":        "RESERVED",
							},
						}), nil
					},
				}, nil
			},
		}
		got, exit := contextGuidanceRunRoot(t, rt, "file", "replace-status",
			"--context-set", setID, "--file-id", fileID, "--operation-id", opID)
		if exit != 0 || got["outcome"] != "pending" {
			t.Fatalf("expected pending outcome: exit=%d %v", exit, got)
		}
	})

	t.Run("validation rejects zip archive, empty content, bad scope, bad filename, bad idempotency key, bad op id", func(t *testing.T) {
		rt := &contextRuntime{flags: &GlobalFlags{Yes: true}}
		for _, argv := range [][]string{
			{"file", "version", "--context-set", "not-a-uuid", "--file-id", fileID},
			{"file", "version", "--context-set", setID, "--file-id", "bad file id"},
			{"file", "replace-status", "--context-set", setID, "--file-id", fileID, "--operation-id", "bad op"},
			{"file", "replace", "--context-set", setID, "--file-id", fileID, "--expected-version", "bad ver", "--content", "x", "--yes"},
			{"file", "replace", "--context-set", setID, "--file-id", fileID, "--expected-version", "v1", "--content", "x", "--filename", "bundle.zip", "--yes"},
			{"file", "replace", "--context-set", setID, "--file-id", fileID, "--expected-version", "v1", "--content", "x", "--filename", "../evil.md", "--yes"},
			{"file", "replace", "--context-set", setID, "--file-id", fileID, "--expected-version", "v1", "--content", "x", "--idempotency-key", "bad key", "--yes"},
			{"file", "replace", "--context-set", setID, "--file-id", fileID, "--expected-version", "v1", "--content", "", "--yes"},
			{"file", "replace", "--context-set", setID, "--file-id", fileID, "--expected-version", "v1", "--file", "/nonexistent/path.md", "--yes"},
		} {
			got, exit := contextGuidanceRunRoot(t, rt, argv...)
			if exit == 0 {
				t.Fatalf("expected validation failure for %v, got %v", argv, got)
			}
		}
	})

	t.Run("missing upload credentials and malformed responses rejected cleanly", func(t *testing.T) {
		rtMissingCreds := &contextRuntime{
			flags: &GlobalFlags{Yes: true},
			keyFn: func() (string, error) { return "k5", nil },
			sessionFn: func(_ context.Context, _ string, _ []string) (contextSession, error) {
				return contextSession{
					invoke: func(_ context.Context, _ string, _ map[string]any) (transport.ToolCallResult, error) {
						return contextTestResult(t, map[string]any{
							"success": true,
							"result": map[string]any{
								"contextSetId": setID,
								"fileId":       fileID,
								"operationId":  opID,
								"phase":        "RESERVED",
							},
						}), nil
					},
				}, nil
			},
		}
		got, exit := contextGuidanceRunRoot(t, rtMissingCreds, "file", "replace",
			"--context-set", setID, "--file-id", fileID, "--expected-version", "v1", "--content", "x", "--yes")
		if exit == 0 || got["error"].(map[string]any)["subtype"] != "context_file_credentials_unavailable" {
			t.Fatalf("expected missing credentials error: exit=%d %v", exit, got)
		}

		rtBadPhase := &contextRuntime{
			sessionFn: func(_ context.Context, _ string, _ []string) (contextSession, error) {
				return contextSession{
					invoke: func(_ context.Context, _ string, _ map[string]any) (transport.ToolCallResult, error) {
						return contextTestResult(t, map[string]any{
							"success": true,
							"result": map[string]any{
								"contextSetId": setID,
								"fileId":       fileID,
								"operationId":  opID,
								"phase":        "UNKNOWN_PHASE",
							},
						}), nil
					},
				}, nil
			},
		}
		got, exit = contextGuidanceRunRoot(t, rtBadPhase, "file", "replace-status",
			"--context-set", setID, "--file-id", fileID, "--operation-id", opID)
		if exit == 0 || got["error"].(map[string]any)["subtype"] != "context_file_response_invalid" {
			t.Fatalf("expected invalid response error: exit=%d %v", exit, got)
		}
	})

	t.Run("runner business error generic fallback replaced by EC guidance and FORBIDDEN suggests acl get", func(t *testing.T) {
		rtExt := &contextRuntime{
			sessionFn: func(_ context.Context, _ string, _ []string) (contextSession, error) {
				return contextSession{
					invoke: func(_ context.Context, _ string, _ map[string]any) (transport.ToolCallResult, error) {
						return transport.ToolCallResult{}, contextRunnerError(apperrors.NewAPI(
							"Dataset replacement rejected",
							apperrors.WithReason("business_error"),
							apperrors.WithHint(contextGenericBusinessHint),
							apperrors.WithActions(contextGenericBusinessAction),
							apperrors.WithServerDiag(apperrors.ServerDiagnostics{ServerErrorCode: "SOURCE_MANAGED_EXTERNALLY", TraceID: "tr-live-1"}),
						))
					},
				}, nil
			},
		}
		got, exit := contextGuidanceRunRoot(t, rtExt, "file", "version", "--context-set", setID, "--file-id", fileID)
		errObj := got["error"].(map[string]any)
		hint, _ := errObj["hint"].(string)
		actions, _ := errObj["actions"].([]any)
		if exit != 1 || errObj["upstream_code"] != "SOURCE_MANAGED_EXTERNALLY" || !strings.Contains(hint, "外部同步来源") || !strings.Contains(hint, "source refresh") || len(actions) == 0 || !strings.Contains(actions[0].(string), "dws ec source ls") {
			t.Fatalf("expected EC external-source guidance after runner fallback strip: exit=%d %v", exit, got)
		}

		rtForbidden := &contextRuntime{
			flags: &GlobalFlags{Yes: true},
			keyFn: func() (string, error) { return "k-forb", nil },
			sessionFn: func(_ context.Context, _ string, _ []string) (contextSession, error) {
				return contextSession{
					invoke: func(_ context.Context, _ string, _ map[string]any) (transport.ToolCallResult, error) {
						return transport.ToolCallResult{}, contextRunnerError(apperrors.NewAPI(
							"forbidden",
							apperrors.WithReason("business_error"),
							apperrors.WithHint(contextGenericBusinessHint),
							apperrors.WithActions(contextGenericBusinessAction),
							apperrors.WithServerDiag(apperrors.ServerDiagnostics{ServerErrorCode: "FORBIDDEN", TraceID: "tr-live-2"}),
						))
					},
				}, nil
			},
		}
		got, exit = contextGuidanceRunRoot(t, rtForbidden, "file", "replace",
			"--context-set", setID, "--file-id", fileID, "--expected-version", "v1", "--content", "x", "--yes")
		errObj = got["error"].(map[string]any)
		actions, _ = errObj["actions"].([]any)
		if exit != 1 || errObj["upstream_code"] != "FORBIDDEN" || len(actions) == 0 || !strings.Contains(actions[0].(string), "dws ec acl get") {
			t.Fatalf("expected acl get action on FORBIDDEN replace: exit=%d %v", exit, got)
		}
	})
}
