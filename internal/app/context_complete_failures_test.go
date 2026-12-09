// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package app

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/transport"
)

func TestCrossPlatformCoverageContextCompleteCreationBranches(t *testing.T) {
	for _, scenario := range []string{"bad manifest", "bad link preview", "link preview", "verified link", "lookup failure", "duplicate algorithms", "empty algorithm", "key failure", "session failure", "preview command", "failed receipt", "missing receipt"} {
		t.Run(scenario, func(t *testing.T) {
			r := &contextRuntime{caller: contextDocumentTestCaller{}, sessionFn: func(context.Context, string, []string) (contextSession, error) {
				return contextSession{invoke: func(context.Context, string, map[string]any) (transport.ToolCallResult, error) {
					return contextTestResult(t, map[string]any{"contextSetId": "cs_01M4YPWVQ5W42KHMCS9DT1H3CA", "status": "CREATING"}), nil
				}}, nil
			}}
			args := map[string]any{"name": "Test"}
			wantError := false
			switch scenario {
			case "bad manifest":
				args["sourcesFile"] = "/missing/sources.json"
				wantError = true
			case "bad link preview":
				args["sourceLinks"] = []string{"bad"}
				r.flags = &GlobalFlags{DryRun: true}
				wantError = true
			case "link preview":
				args["sourceLinks"] = []string{"https://alidocs.dingtalk.com/i/nodes/abcdefghijklmnop"}
				r.flags = &GlobalFlags{DryRun: true}
			case "verified link":
				args["sourceLinks"] = []string{"https://alidocs.dingtalk.com/i/nodes/abcdefghijklmnop"}
			case "lookup failure":
				args["sourceLinks"] = []string{"https://alidocs.dingtalk.com/i/nodes/abcdefghijklmnop"}
				r.caller = nil
				wantError = true
			case "duplicate algorithms":
				args["algorithms"] = []string{"a", "a"}
				wantError = true
			case "empty algorithm":
				args["algorithms"] = []string{""}
				wantError = true
			case "key failure":
				r.keyFn = func() (string, error) { return "", errors.New("random source unavailable") }
				wantError = true
			case "session failure":
				r.sessionFn = func(context.Context, string, []string) (contextSession, error) {
					return contextSession{}, errors.New("session unavailable")
				}
				wantError = true
			case "preview command":
				r.flags = &GlobalFlags{DryRun: true}
				c := newContextSetCreateCommand(r)
				c.SetArgs([]string{"--name", "Preview"})
				c.SetIn(strings.NewReader("yes\n"))
				if err := corecmd.ExecuteForTest(c); err != nil {
					t.Fatal(err)
				}
				return
			case "failed receipt":
				if _, err := contextCreatedResult(map[string]any{"contextSetId": "cs_01M4YPWVQ5W42KHMCS9DT1H3CA", "status": "FAILED"}, "fixture-key"); err == nil {
					t.Fatal("failed create accepted")
				}
				return
			case "missing receipt":
				if _, err := contextCreatedResult(map[string]any{}, "fixture-key"); err == nil {
					t.Fatal("missing create accepted")
				}
				return
			}
			result, _, err := r.completeCreate(context.Background(), args)
			if (err != nil) != wantError {
				t.Fatal(result, err)
			}
			if !wantError && result == nil {
				t.Fatal("no receipt")
			}
		})
	}
}

func TestCrossPlatformCoverageContextCompleteAddFailureBranches(t *testing.T) {
	for _, scenario := range []string{"manifest", "id", "preview", "session", "page", "generation", "key", "submit", "count", "row", "index", "duplicate", "status", "source id"} {
		t.Run(scenario, func(t *testing.T) {
			args := map[string]any{"contextSetId": "cs_01M4YPWVQ5W42KHMCS9DT1H3CA", "sourcesFile": contextManifest(t, `[{"sourceType":"IM","platform":"DINGTALK","externalSourceId":"cid"}]`)}
			r := &contextRuntime{}
			if scenario == "manifest" {
				args["sourcesFile"] = "missing"
			}
			if scenario == "id" {
				args["contextSetId"] = "bad,id"
			}
			if scenario == "preview" {
				r.flags = &GlobalFlags{DryRun: true}
			}
			if scenario == "key" {
				r.keyFn = func() (string, error) { return "", errors.New("key") }
			}
			r.sessionFn = func(context.Context, string, []string) (contextSession, error) {
				if scenario == "session" {
					return contextSession{}, errors.New("session")
				}
				return contextSession{invoke: func(_ context.Context, tool string, _ map[string]any) (transport.ToolCallResult, error) {
					if tool == "context_set_metadata_get" {
						if scenario == "page" {
							return transport.ToolCallResult{}, errors.New("page")
						}
						generation := any(1)
						if scenario == "generation" {
							generation = nil
						}
						return contextTestResult(t, map[string]any{"generation": generation, "sources": []any{}, "hasMore": false}), nil
					}
					if scenario == "submit" {
						return transport.ToolCallResult{}, errors.New("submit")
					}
					row := map[string]any{"requestIndex": 0, "sourceScopeId": "source", "status": "ADDED"}
					var rows = []any{row}
					switch scenario {
					case "count":
						rows = nil
					case "row":
						rows = []any{"bad"}
					case "index":
						row["requestIndex"] = -1
					case "status":
						row["status"] = "REJECTED"
					case "source id":
						delete(row, "sourceScopeId")
					case "duplicate":
						row["requestIndex"] = 0.5
					}
					return contextTestResult(t, map[string]any{"results": rows}), nil
				}}, nil
			}
			_, err := r.addCompleteSources(context.Background(), args)
			if scenario == "preview" {
				if err != nil {
					t.Fatal(err)
				}
			} else if err == nil {
				t.Fatal("invalid add accepted", scenario)
			}
		})
	}
}

func TestCrossPlatformCoverageContextCompleteAddUnconfirmedReceipt(t *testing.T) {
	const id = "bcde84d5-fd3a-49c7-9436-3dc022e2167e"
	for _, firstStatus := range []string{"ADDED", "FAILED"} {
		t.Run(firstStatus, func(t *testing.T) {
			r := &contextRuntime{sessionFn: func(context.Context, string, []string) (contextSession, error) {
				return contextSession{invoke: func(_ context.Context, tool string, _ map[string]any) (transport.ToolCallResult, error) {
					if tool != contextCompleteAddTool {
						t.Fatalf("unexpected tool: %s", tool)
					}
					return contextTestResult(t, map[string]any{"results": []any{
						map[string]any{"requestIndex": 0, "status": firstStatus, "sourceScopeId": "doc-1"},
						map[string]any{"requestIndex": 1, "status": "UNKNOWN"},
					}}), nil
				}}, nil
			}}
			result, err := r.addContextSourceReferences(context.Background(), id, []any{
				map[string]any{"externalSourceId": "doc-1"},
				map[string]any{"externalSourceId": "doc-2"},
			})
			if err != nil {
				t.Fatal(err)
			}
			if firstStatus == "ADDED" {
				partial, ok := result.Data().(*output.PartialData)
				if !ok || result.Outcome() != "partial_failure" || len(partial.Succeeded) != 1 ||
					len(partial.Unknown) != 1 || partial.Unknown[0].ID != "source-2" {
					t.Fatalf("partial receipt lost accepted or unknown sources: %#v", result.Data())
				}
				return
			}
			if result.Outcome() != "pending" || len(result.Data().(map[string]any)["results"].([]any)) != 2 {
				t.Fatalf("unconfirmed result must retain both receipts: %#v", result.Data())
			}
		})
	}
}

func TestCrossPlatformCoverageContextCompleteValidationBoundaries(t *testing.T) {
	path := contextManifest(t, `[{"sourceType":"IM","platform":"DINGTALK","externalSourceId":"cid"}]`)
	for _, args := range [][]string{{"--source", "https://alidocs.dingtalk.com/i/nodes/abcdefghijklmnop"}, {"--sources-file", path}, {"--sources-file", "missing", "--local-only"}, {"--context-set", "cs_01M4YPWVQ5W42KHMCS9DT1H3CA", "--source", "https://alidocs.dingtalk.com/i/nodes/abcdefghijklmnop", "--local-only"}} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			c := newContextSourceValidateCommand(&contextRuntime{})
			c.SetArgs(args)
			if err := corecmd.ExecuteForTest(c); err == nil {
				t.Fatal("invalid validation accepted")
			}
		})
	}
	var ref contextSourceReference
	ref.Platform = "DINGTALK"
	ref.SourceType = "UNSUPPORTED"
	if contextValidReference(ref) {
		t.Fatal("unsupported source accepted")
	}
}

func TestCrossPlatformCoverageContextCompleteManifestPreflightBoundaries(t *testing.T) {
	for _, scenario := range []string{"selection", "business", "source UID", "preview", "session", "call"} {
		t.Run(scenario, func(t *testing.T) {
			r := &contextRuntime{sessionFn: func(context.Context, string, []string) (contextSession, error) {
				if scenario == "source UID" {
					t.Fatal("legacy preflight must not be called with sourceUid")
				}
				if scenario == "session" {
					return contextSession{}, errors.New("session")
				}
				return contextSession{invoke: func(context.Context, string, map[string]any) (transport.ToolCallResult, error) {
					return transport.ToolCallResult{}, errors.New("call")
				}}, nil
			}}
			source := map[string]any{"sourceType": "IM", "platform": "DINGTALK", "externalSourceId": "cid"}
			if scenario == "selection" {
				source["selection"] = map[string]any{}
			}
			if scenario == "business" {
				source["platform"] = "BUSINESS_SYSTEM"
			}
			if scenario == "source UID" {
				source["sourceUid"] = json.Number("123")
			}
			if scenario == "preview" {
				r.flags = &GlobalFlags{DryRun: true}
			}
			result, err := r.validateManifestSources(context.Background(), "cs_example", []any{source})
			if scenario == "preview" {
				if err != nil || result == nil {
					t.Fatal(result, err)
				}
			} else if err == nil {
				t.Fatal("unsupported preflight accepted")
			}
		})
	}
}

func TestCrossPlatformCoverageContextCompleteValidationRejectsUnconfirmedReceipts(t *testing.T) {
	for _, scenario := range []string{"missing receipts", "all rejected", "partial unknown status"} {
		t.Run(scenario, func(t *testing.T) {
			results := []any{map[string]any{"clientItemId": "doc-1", "status": "REJECTED", "errorCode": "NO_PERMISSION"}}
			count := 1
			if scenario == "missing receipts" {
				results = nil
			}
			if scenario == "partial unknown status" {
				count = 2
				results = []any{map[string]any{"clientItemId": "doc-1", "status": "ALLOWED"}, map[string]any{"clientItemId": "doc-2"}}
			}
			result, err := contextValidationResult("cs_example", map[string]any{"results": results}, count)
			if scenario == "partial unknown status" {
				if err != nil || result.Outcome() != "partial_failure" || result.Data().(*output.PartialData).Validate() != nil {
					t.Fatalf("partial receipt partition is invalid: %v, %v", result, err)
				}
			} else if err == nil {
				t.Fatalf("unconfirmed receipts became success: %v", result)
			}
		})
	}
}

func TestCrossPlatformCoverageContextCompleteReadCommandErrorsAndDryRun(t *testing.T) {
	for _, name := range []string{"capabilities", "operation"} {
		for _, scenario := range []string{"preview", "scope", "session", "call", "response"} {
			t.Run(name+"/"+scenario, func(t *testing.T) {
				r := &contextRuntime{sessionFn: func(context.Context, string, []string) (contextSession, error) {
					if scenario == "session" {
						return contextSession{}, errors.New("session")
					}
					return contextSession{invoke: func(context.Context, string, map[string]any) (transport.ToolCallResult, error) {
						if scenario == "call" {
							return transport.ToolCallResult{}, errors.New("call")
						}
						return contextTestResult(t, map[string]any{"unexpected": true}), nil
					}}, nil
				}}
				if scenario == "preview" {
					r.flags = &GlobalFlags{DryRun: true}
				}
				c := newContextFileCapabilitiesCommand(r)
				args := []string{}
				if name == "operation" {
					c = newContextFileOperationCommand(r)
					args = []string{"--operation-id", "op_1"}
				}
				if scenario == "scope" && name == "capabilities" {
					args = []string{"--context-set", "bad,id"}
				}
				if scenario == "scope" && name == "operation" {
					return
				}
				c.SetArgs(args)
				err := corecmd.ExecuteForTest(c)
				if scenario == "preview" {
					if err != nil {
						t.Fatal(err)
					}
				} else if err == nil {
					t.Fatal("invalid read accepted")
				}
			})
		}
	}
}

func TestCrossPlatformCoverageContextCompleteUploadFailureBranches(t *testing.T) {
	for _, scenario := range []string{"id", "preview", "session", "capability", "unavailable", "key", "prepare call", "prepare id", "prepare failed", "ready", "ready scope", "init", "upload id", "default transport", "changed file", "complete"} {
		t.Run(scenario, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "sample.txt")
			if err := os.WriteFile(path, []byte("sample"), 0600); err != nil {
				t.Fatal(err)
			}
			args := map[string]any{"file": path, "contextSetId": "cs_01M4YPWVQ5W42KHMCS9DT1H3CA"}
			r := &contextRuntime{}
			sessions := 0
			if scenario == "id" {
				args["contextSetId"] = "bad,id"
			}
			if scenario == "preview" {
				r.flags = &GlobalFlags{DryRun: true}
			}
			if scenario == "key" {
				r.keyFn = func() (string, error) { return "", errors.New("key") }
			}
			if strings.HasPrefix(scenario, "prepare") || strings.HasPrefix(scenario, "ready") {
				delete(args, "contextSetId")
				args["name"] = "Files"
			}
			r.transfer = func(context.Context, contextUploadInput, map[string]any) error {
				if scenario == "changed file" {
					return os.WriteFile(path, []byte("changed content"), 0600)
				}
				return nil
			}
			if scenario == "default transport" {
				r.transfer = nil
			}
			r.sessionFn = func(context.Context, string, []string) (contextSession, error) {
				sessions++
				if scenario == "session" || scenario == "ready scope" && sessions == 2 {
					return contextSession{}, errors.New("session")
				}
				return contextSession{invoke: func(_ context.Context, tool string, _ map[string]any) (transport.ToolCallResult, error) {
					switch tool {
					case "context_file_capabilities":
						if scenario == "capability" {
							return transport.ToolCallResult{}, errors.New("capability")
						}
						cap := contextTestCapabilities()
						if scenario == "unavailable" {
							cap["uploadAvailable"] = false
						}
						return contextTestResult(t, cap), nil
					case contextCompleteCreateTool:
						return contextTestResult(t, map[string]any{"contextSetId": "cs_01M4YPWVQ5W42KHMCS9DT1H3CA"}), nil
					case "context_file_prepare":
						if scenario == "prepare call" {
							return transport.ToolCallResult{}, errors.New("prepare")
						}
						id := "cs_01M4YPWVQ5W42KHMCS9DT1H3CA"
						status := "READY"
						if scenario == "prepare id" {
							id = "bad,id"
						}
						if scenario == "prepare failed" {
							status = "FAILED"
						}
						return contextTestResult(t, map[string]any{"contextSetId": id, "contextStatus": status, "uploadReady": true}), nil
					case "context_file_upload_init":
						if scenario == "init" {
							return transport.ToolCallResult{}, errors.New("init")
						}
						id := "u_1"
						if scenario == "upload id" {
							id = ""
						}
						return contextTestResult(t, map[string]any{"uploadId": id, "operationId": "op_1"}), nil
					case "context_file_upload_complete":
						if scenario == "complete" {
							return transport.ToolCallResult{}, errors.New("complete")
						}
						return contextTestResult(t, map[string]any{"operationId": "op_1", "phase": "RUNNING"}), nil
					}
					t.Fatal(tool)
					return transport.ToolCallResult{}, nil
				}}, nil
			}
			result, err := r.uploadContextFile(context.Background(), args)
			if scenario == "preview" || scenario == "ready" {
				if err != nil || result == nil {
					t.Fatal(result, err)
				}
			} else if err == nil {
				t.Fatal("failure became success", scenario)
			}
		})
	}
}

func TestCrossPlatformCoverageContextSourceValidateDatasetRejectsBeforeMCP(t *testing.T) {
	const id = "98a997be-739f-4e99-85df-bcb8cc687de3"
	path := contextManifest(t, `[{"sourceType":"DOCUMENT","platform":"DINGTALK","sourceIds":["fixture-doc"]}]`)
	for _, input := range [][]string{
		{"--source", "https://alidocs.dingtalk.com/i/nodes/abcdefghijklmnop"},
		{"--sources-file", path},
	} {
		t.Run(input[0], func(t *testing.T) {
			for _, dryRun := range []bool{false, true} {
				runtime := &contextRuntime{
					flags: &GlobalFlags{DryRun: dryRun},
					sessionFn: func(context.Context, string, []string) (contextSession, error) {
						t.Fatal("Dataset remote validation must stop before MCP")
						return contextSession{}, nil
					},
				}
				cmd := newContextSourceValidateCommand(runtime)
				cmd.SetArgs(append([]string{"--context-set", id}, input...))
				err := corecmd.ExecuteForTest(cmd)
				var typed *apperrors.Error
				if !errors.As(err, &typed) || typed.Category != apperrors.CategoryValidation ||
					typed.Reason != "context_dataset_operation_unavailable" ||
					typed.ExecutionStarted == nil || *typed.ExecutionStarted ||
					!strings.Contains(typed.Hint, "--local-only") ||
					!reflect.DeepEqual(typed.Actions, []string{"dws ec source validate --help", "dws ec add-resource --help"}) {
					t.Fatalf("missing Dataset validation guidance (dryRun=%t): %#v, %v", dryRun, typed, err)
				}
			}
		})
	}
}
