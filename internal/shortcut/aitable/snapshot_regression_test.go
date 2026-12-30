// Copyright 2026 Alibaba Group
// SPDX-License-Identifier: Apache-2.0

package aitable

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/testseam"
)

func TestCrossPlatformCoverageViewGetPreservesConfiguration(t *testing.T) {
	config := map[string]any{
		"viewId": "v", "viewName": "任务", "viewType": "Grid",
		"filter":  map[string]any{"operator": "and", "operands": []any{map[string]any{"operator": "gt", "operands": []any{"f", float64(3)}}}},
		"sort":    []any{map[string]any{"fieldId": "f", "desc": true}},
		"group":   []any{map[string]any{"fieldId": "f"}},
		"columns": []any{map[string]any{"fieldId": "f", "width": float64(120)}},
		"custom":  map[string]any{"futureOption": false},
	}
	views, err := viewGetProject(map[string]any{"views": []any{config}})
	if err != nil || len(views) != 1 || !reflect.DeepEqual(views[0], config) {
		t.Fatalf("configuration lost: %v %v", views, err)
	}
	views[0]["viewName"] = "changed"
	if config["viewName"] != "任务" {
		t.Fatal("projection mutates source row")
	}
}

func TestCrossPlatformCoverageBootstrapWaitsForCreatedTableWithoutRewriting(t *testing.T) {
	for _, command := range []string{"+base-bootstrap", "+table-bootstrap"} {
		for _, scenario := range []string{"visible later", "always empty", "permission error", "wrong id", "malformed", "not found then visible", "always not found", "wrapped permission error", "fields permission error", "fields not found then visible"} {
			t.Run(command+"/"+scenario, func(t *testing.T) {
				testseam.Swap(t, &bootstrapReadbackWait, func(context.Context, time.Duration) error { return nil })
				steps := []upsertByKeyStep{}
				args := []string{"--base-id", "b", "--name", "任务", "--fields", `[]`, "--yes"}
				if command == "+base-bootstrap" {
					steps = append(steps, upsertByKeyStep{text: `{"baseId":"b"}`}, upsertByKeyStep{text: `{"baseId":"b"}`})
					args = []string{"--name", "测试", "--tables", marshalBootstrapTables(t, nil), "--yes"}
				}
				steps = append(steps, upsertByKeyStep{text: `{"tableId":"t"}`})
				reads := 1
				switch scenario {
				case "visible later":
					reads = 2
					steps = append(steps, upsertByKeyStep{text: `{"tables":[]}`}, upsertByKeyStep{text: `{"tables":[{"tableId":"t"}]}`}, upsertByKeyStep{text: `{"fields":[{"fieldId":"f","fieldName":"名称","name":"名称","type":"text"}]}`})
				case "always empty":
					reads = len(createdTableReadbackDelays) + 1
					for i := 0; i < reads; i++ {
						steps = append(steps, upsertByKeyStep{text: `{"tables":[]}`})
					}
				case "permission error":
					steps = append(steps, upsertByKeyStep{err: errors.New("permission denied")})
				case "wrong id":
					steps = append(steps, upsertByKeyStep{text: `{"tables":[{"tableId":"other","description":"t"}]}`})
				case "malformed":
					steps = append(steps, upsertByKeyStep{text: `{"summary":"t"}`})
				case "not found then visible":
					reads = 2
					steps = append(steps, upsertByKeyStep{text: notVisibleBody("GET_TABLES_ERROR", "Failed to get fields for table t: fail to find the resource Sheet identified by t")}, upsertByKeyStep{text: `{"tables":[{"tableId":"t"}]}`}, upsertByKeyStep{text: `{"fields":[{"fieldId":"f","fieldName":"名称","name":"名称","type":"text"}]}`})
				case "always not found":
					reads = len(createdTableReadbackDelays) + 1
					for i := 0; i < reads; i++ {
						steps = append(steps, upsertByKeyStep{text: notVisibleBody("GET_TABLES_ERROR", "Failed to get fields for table t: fail to find the resource Sheet identified by t")})
					}
				case "wrapped permission error":
					steps = append(steps, upsertByKeyStep{text: notVisibleBody("GET_TABLES_ERROR", "Failed to get fields for table t: no permission to read")})
				case "fields permission error":
					steps = append(steps, upsertByKeyStep{text: `{"tables":[{"tableId":"t"}]}`}, upsertByKeyStep{text: notVisibleBody("InvalidRequest.Forbidden", "no permission")})
				case "fields not found then visible":
					steps = append(steps, upsertByKeyStep{text: `{"tables":[{"tableId":"t"}]}`}, upsertByKeyStep{text: notVisibleBody("InvalidRequest.ResourceNotFound", "Failed to read field schema")}, upsertByKeyStep{text: `{"fields":[{"fieldId":"f","fieldName":"名称","name":"名称","type":"text"}]}`})
				}
				caller := &upsertByKeyCaller{steps: steps}
				_, err := runAITableCompositeCLI(t, caller, command, args...)
				succeeds := scenario == "visible later" || scenario == "not found then visible" || scenario == "fields not found then visible"
				if (err == nil) != succeeds {
					t.Fatalf("err=%v calls=%v", err, caller.calls)
				}
				creates, actualReads := 0, 0
				for _, call := range caller.calls {
					if call.tool == "create_table" {
						creates++
					}
					if call.tool == "get_tables" {
						actualReads++
						if !reflect.DeepEqual(call.args["tableIds"], []string{"t"}) {
							t.Fatalf("wrong target: %v", call.args)
						}
					}
				}
				if creates != 1 || actualReads != reads {
					t.Fatalf("creates=%d reads=%d want 1/%d", creates, actualReads, reads)
				}
			})
		}
	}
}

func TestCrossPlatformCoverageBootstrapReadbackWaitHonorsCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := bootstrapReadbackWait(ctx, time.Hour); !errors.Is(err, context.Canceled) {
		t.Fatalf("err=%v", err)
	}
}

func TestCrossPlatformCoverageTableBootstrapRechecksInconclusiveReadOnce(t *testing.T) {
	opaqueFailure := apperrors.NewAPI("business error: success=false", apperrors.WithReason("business_error"))
	rejectedFailure := apperrors.NewAPI("business error: success=false", apperrors.WithReason("business_error"),
		apperrors.WithServerDiag(apperrors.ServerDiagnostics{ServerErrorCode: "403"}), apperrors.WithRetryable(false))
	table := upsertByKeyStep{text: `{"tables":[{"tableId":"t"}]}`}
	fields := upsertByKeyStep{text: `{"fields":[]}`}
	for _, tc := range []struct {
		name     string
		reads    []upsertByKeyStep
		wantErr  error
		readTool string
	}{
		{name: "table business error", reads: []upsertByKeyStep{{err: opaqueFailure}, table, fields}, readTool: "get_tables"},
		{name: "fields deadline", reads: []upsertByKeyStep{table, {err: context.DeadlineExceeded}, fields}, readTool: "get_fields"},
		{name: "failure persists", reads: []upsertByKeyStep{{err: opaqueFailure}, {err: opaqueFailure}}, wantErr: opaqueFailure, readTool: "get_tables"},
		{name: "definite rejection", reads: []upsertByKeyStep{{err: rejectedFailure}}, wantErr: rejectedFailure},
	} {
		t.Run(tc.name, func(t *testing.T) {
			testseam.Swap(t, &bootstrapReadbackWait, func(context.Context, time.Duration) error { return nil })
			caller := &upsertByKeyCaller{steps: append([]upsertByKeyStep{{text: `{"tableId":"t"}`}}, tc.reads...)}
			out, err := runAITableCompositeCLI(t, caller, "+table-bootstrap",
				"--base-id", "b", "--name", "任务", "--fields", "[]", "--yes")
			if !errors.Is(err, tc.wantErr) || tc.wantErr == nil && !strings.Contains(out, `"status": "verified"`) {
				t.Fatalf("output = %s, error = %v, want %v", out, err, tc.wantErr)
			}
			if len(caller.calls) != len(tc.reads)+1 || caller.calls[0].tool != "create_table" {
				t.Fatalf("unexpected calls: %#v", caller.calls)
			}
			rechecks := 0
			for _, call := range caller.calls[1:] {
				if call.tool != "get_tables" && call.tool != "get_fields" {
					t.Fatalf("readback dispatched a write: %#v", call)
				}
				if call.tool == tc.readTool {
					rechecks++
				}
			}
			if tc.readTool != "" && rechecks != 2 {
				t.Fatalf("%s called %d times, want two: %#v", tc.readTool, rechecks, caller.calls)
			}
		})
	}
}

func TestCrossPlatformCoverageTableBootstrapDistinguishesCreateRejection(t *testing.T) {
	for _, tc := range []struct {
		name, payload, reason, code string
		callError                   error
	}{
		{"definite rejection", `{"status":"error","error":{"type":"USER_ERROR","code":"InvalidArgument","message":"Write response unavailable","retryable":false}}`, "invalid_argument", "InvalidArgument", nil},
		{"generic failure", `{"status":"error","error":{"code":"CREATE_TABLE_ERROR","message":"InvalidArgument"}}`, "aitable_composite_unknown", "", nil},
		{"missing ID", `{"status":"success","data":{}}`, "aitable_composite_unknown", "", nil},
		{"lost response", "", "aitable_composite_unknown", "", context.DeadlineExceeded},
	} {
		t.Run(tc.name, func(t *testing.T) {
			caller := &upsertByKeyCaller{steps: []upsertByKeyStep{{text: tc.payload, err: tc.callError}}}
			out, err := runAITableCompositeCLI(t, caller, "+table-bootstrap",
				"--base-id", "b", "--name", "任务", "--fields", "[]", "--yes")
			var typed *apperrors.Error
			if out != "" || !errors.As(err, &typed) || typed.Reason != tc.reason ||
				typed.ServerDiag.ServerErrorCode != tc.code || typed.Retryable {
				t.Fatalf("unexpected result: output=%q error=%#v", out, err)
			}
			_, hasRecovery := typed.Details["result"]
			if hasRecovery != (tc.code == "") || len(caller.calls) != 1 || caller.calls[0].tool != "create_table" {
				t.Fatalf("unexpected recovery or tool calls: details=%#v calls=%#v", typed.Details, caller.calls)
			}
		})
	}
}

func TestCrossPlatformCoverageBootstrapCancellationStopsReadbackWithoutRecreating(t *testing.T) {
	for _, command := range []string{"+base-bootstrap", "+table-bootstrap"} {
		for _, stage := range []string{"after create", "during wait"} {
			t.Run(command+"/"+stage, func(t *testing.T) {
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				waits := 0
				testseam.Swap(t, &bootstrapReadbackWait, func(ctx context.Context, _ time.Duration) error {
					waits++
					cancel()
					return ctx.Err()
				})
				caller := &upsertByKeyCaller{callFn: func(_ int, _, tool string, _ map[string]any) (string, error) {
					switch tool {
					case "create_base", "get_base":
						return `{"baseId":"b"}`, nil
					case "create_table":
						if stage == "after create" {
							cancel()
						}
						return `{"tableId":"t"}`, nil
					case "get_tables":
						return `{"tables":[]}`, nil
					default:
						t.Fatalf("unexpected tool after cancellation: %s", tool)
						return "", errors.New("unexpected tool")
					}
				}}
				args := []string{"--base-id", "b", "--name", "任务", "--fields", `[]`, "--yes"}
				if command == "+base-bootstrap" {
					args = []string{"--name", "测试", "--tables", marshalBootstrapTables(t, nil), "--yes"}
				}
				_, err := runAITableCompositeCLIContext(t, ctx, caller, command, args...)
				if !errors.Is(err, context.Canceled) {
					t.Fatalf("cancellation error = %v", err)
				}
				var typed *apperrors.Error
				if !errors.As(err, &typed) {
					t.Fatalf("missing structured cancellation recovery: %v", err)
				}
				result, ok := typed.Details["result"].(compositeResult)
				if !ok || result.Status != "partial_success" || result.Retryable || result.NextCommand == "" {
					t.Fatalf("created table recovery was lost: %#v", typed.Details)
				}
				creates, reads := 0, 0
				for _, call := range caller.calls {
					if call.tool == "create_table" {
						creates++
					}
					if call.tool == "get_tables" {
						reads++
					}
				}
				wantReads := 0
				if stage == "during wait" {
					wantReads = 1
				}
				if creates != 1 || reads != wantReads || waits != wantReads {
					t.Fatalf("creates=%d reads=%d waits=%d, want 1/%d/%d", creates, reads, waits, wantReads, wantReads)
				}
			})
		}
	}
}

func TestCrossPlatformCoverageDatasourceUpdateRejectsIncompleteReadback(t *testing.T) {
	caller := &datasourceCoverageCaller{}
	err := runDatasourceShortcutCLI(t, caller, "+datasource-update", "--base-id", "b", "--table-id", "t", "--auto")
	if err == nil || !strings.Contains(err.Error(), "source-config") || len(caller.argLog) != 1 || caller.toolLog[0] != "get_datasource_config" {
		t.Fatalf("err=%v calls=%v", err, caller.argLog)
	}
}

// notVisibleBody is the MCP error envelope get_tables/get_fields return.
func notVisibleBody(code, message string) string {
	return `{"data":{},"error":{"code":"` + code + `","message":"` + message + `","retryable":true,"type":"SYSTEM_ERROR"},"meta":{},"status":"error","success":true,"summary":"Failed to read table t"}`
}

func TestCrossPlatformCoverageBootstrapReadbackKeepsServerErrorWhenWaitStops(t *testing.T) {
	notFound := errors.New("not found")
	testseam.Swap(t, &bootstrapReadbackWait, func(context.Context, time.Duration) error { return context.DeadlineExceeded })
	err := retryCreatedTableRead(context.Background(), "t", func(error) bool { return true }, func() (bool, error) { return false, notFound })
	if !errors.Is(err, notFound) {
		t.Fatalf("err = %v, want the last not-found error", err)
	}
}
