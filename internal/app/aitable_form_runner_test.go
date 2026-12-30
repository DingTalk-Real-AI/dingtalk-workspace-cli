// Copyright 2026 Alibaba Group
// SPDX-License-Identifier: Apache-2.0

package app

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"testing"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/audit"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/helpers"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/testseam"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/transport"
	"github.com/spf13/cobra"
)

func aitableRunnerResult(t *testing.T, body string, isError bool) transport.ToolCallResult {
	t.Helper()
	wire := fmt.Sprintf(`{"content":[{"type":"text","text":%q}],"isError":%t}`, body, isError)
	var result transport.ToolCallResult
	if err := json.Unmarshal([]byte(wire), &result); err != nil {
		t.Fatal(err)
	}
	return result
}

func executeAitableRunner(t *testing.T, args []string, buf *bytes.Buffer) (*cobra.Command, error) {
	t.Helper()
	t.Setenv("DWS_CONFIG_DIR", t.TempDir())
	t.Cleanup(CloseFileLogger)
	testseam.Swap(t, &os.Args, append([]string{"dws"}, args...))
	root := NewRootCommand()
	flags := &GlobalFlags{Token: "fixture-only", Format: "json"}
	runner := fieldCapabilityRunner{&runtimeRunner{transport: transport.NewClient(nil), globalFlags: flags, auditSink: audit.NopSink{}}}
	helpers.InitDepsForTest(t, newToolCallerAdapter(runner, flags))
	root.SetOut(buf)
	root.SetErr(buf)
	root.SetArgs(args)
	return root.ExecuteC()
}

func TestCrossPlatformCoverageAitableCreateFieldRunnerRejection(t *testing.T) {
	for _, mode := range []string{"text", "isError", "success=false"} {
		t.Run(mode, func(t *testing.T) {
			calls := 0
			testseam.Swap(t, &runnerCallTool, func(_ *transport.Client, _ context.Context, _, tool string, args map[string]any) (transport.ToolCallResult, error) {
				calls++
				if calls != 1 || tool != "create_fields" || args["baseId"] != "B" || args["tableId"] != "T" {
					t.Fatalf("unexpected call %d: %s %#v", calls, tool, args)
				}
				const refusal = `"traceId":"create-trace","error":{"type":"INPUT_ERROR","code":"INVALID_TABLE_ID","message":"private-message","details":{"uid":"private-user"}}}`
				prefix := `{"status":"error",`
				if mode == "success=false" {
					prefix += `"success":false,`
				}
				return aitableRunnerResult(t, prefix+refusal, mode == "isError"), nil
			})
			args := []string{"aitable", "field", "create", "--base-id=B", "--table-id=T", "--name=Notes", "--type=text", "--wait", "--yes", "--format=json"}
			var buf bytes.Buffer
			cmd, err := executeAitableRunner(t, args, &buf)
			if calls != 1 || err == nil || apperrors.ExitCode(err) != 1 || output.ActiveContract(cmd) != output.ContractLegacy {
				t.Fatalf("expected a single rejected creation: calls=%d err=%v output=%s", calls, err, &buf)
			}
			// field create uses the legacy JSON error path in root.Execute.
			if err := printExecutionError(cmd, &buf, &buf, err); err != nil {
				t.Fatal(err)
			}
			var reply map[string]any
			if err := json.Unmarshal(buf.Bytes(), &reply); err != nil {
				t.Fatalf("invalid JSON: %v %s", err, &buf)
			}
			failure, _ := reply["error"].(map[string]any)
			if failure["reason"] != "create_fields_rejected" || failure["server_error_code"] != "INVALID_TABLE_ID" ||
				failure["trace_id"] != "create-trace" || failure["execution_started"] != false || failure["retryable"] != false {
				t.Fatalf("lost rejection diagnostics: %s", &buf)
			}
			if failure["details"] != nil || bytes.Contains(buf.Bytes(), []byte("private-")) {
				t.Fatalf("leaked upstream details: %s", &buf)
			}
		})
	}
}

// Exercise the real runner, caller adapter, shortcut and output projection.
// Only the transport returns fixtures. Count every call, including any replay.
func TestCrossPlatformCoverageAitableFormRunnerReceipts(t *testing.T) {
	const directory = `{"status":"success","data":{"views":[{"viewId":"V"}]}}`
	const model = `{"status":"success","data":{"baseId":"B","tableId":"T","viewId":"V","docVersion":7,"ruleStatus":"available","capabilities":{"fillOnly":true,"keyedWrite":false},"fields":[{"fieldId":"notes","type":"richText"}]}}`
	const accepted = `{"status":"success","data":{"baseId":"B","tableId":"T","viewId":"V","rowId":"R","acceptedVersion":8}}`
	const preflight = `"details":{"stage":"form_preflight","operationExecuted":false}`
	type step struct{ tool, receipt, refusal string }
	for _, mode := range []string{"isError", "success=false"} {
		for _, tc := range []struct {
			name     string
			steps    []step
			wantCode string
		}{
			{"fill-only", []step{
				{"list_form_views", "", `"code":"BASE_ACCESS_DENIED"`},
				{"list_form_fields", model, ""},
				{"submit_form", accepted, ""},
				{"query_records", "", `"code":"403"`},
			}, ""},
			{"delegator", []step{{"list_form_views", "", `"code":"DELEGATOR_ACCESS_DENIED"`}}, "DELEGATOR_ACCESS_DENIED"},
			{"preflight", []step{{"list_form_views", directory, ""}, {"submit_form", "", `"code":"402",` + preflight}}, "402"},
			{"dependency", []step{{"list_form_views", directory, ""}, {"submit_form", "", `"code":"2006",` + preflight}}, "2006"},
			{"contradiction", []step{{"list_form_views", directory, ""}, {"submit_form", "", `"code":"402","executionStarted":true,` + preflight}}, "unknown"},
		} {
			t.Run(mode+"/"+tc.name, func(t *testing.T) {
				var calls []string
				testseam.Swap(t, &runnerCallTool, func(_ *transport.Client, _ context.Context, _, tool string, args map[string]any) (transport.ToolCallResult, error) {
					i := len(calls)
					calls = append(calls, tool)
					if i >= len(tc.steps) || tc.steps[i].tool != tool || args["baseId"] != "B" || args["tableId"] != "T" {
						t.Fatalf("unexpected call sequence or target: %v %#v", calls, args)
					}
					switch tool {
					case "list_form_fields":
						if args["viewId"] != "V" || args["purpose"] != "fill" || args["value"] != nil {
							t.Fatalf("unexpected fill probe: %#v", args)
						}
					case "submit_form":
						if args["viewId"] != "V" || args["value"] != `{"notes":"answer"}` {
							t.Fatalf("wrong submission: %#v", args)
						}
					case "query_records":
						if ids, _ := args["recordIds"].([]string); !slices.Equal(ids, []string{"R"}) {
							t.Fatalf("wrong readback: %#v", args)
						}
					}
					s := tc.steps[i]
					body := s.receipt
					if s.refusal != "" {
						prefix := `{"status":"error",`
						if mode == "success=false" {
							prefix += `"success":false,`
						}
						body = prefix + `"error":{"message":"refused",` + s.refusal + `}}`
					}
					return aitableRunnerResult(t, body, mode == "isError" && s.refusal != ""), nil
				})
				args := []string{"aitable", "+form-submit", "--base-id=B", "--table-id=T", "--view-id=V", `--value={"notes":"answer"}`, "--yes", "--format=json"}
				var buf bytes.Buffer
				cmd, err := executeAitableRunner(t, args, &buf)
				if len(calls) != len(tc.steps) || (err == nil) != (tc.wantCode == "") {
					t.Fatalf("unexpected outcome: calls=%v err=%v output=%s", calls, err, &buf)
				}
				if err != nil {
					status, emitErr := output.EmitResult(cmd, output.FailureWithExitCode(errorInfoFromExecutionError(err), apperrors.ExitCode(err)))
					if emitErr != nil || status != 1 {
						t.Fatalf("error emission: %d %v", status, emitErr)
					}
				}
				var reply map[string]any
				if err := json.Unmarshal(buf.Bytes(), &reply); err != nil {
					t.Fatalf("invalid JSON: %v %s", err, &buf)
				}
				failure, _ := reply["error"].(map[string]any)
				details, _ := failure["details"].(map[string]any)
				switch tc.wantCode {
				case "":
					result, _ := reply["result"].(map[string]any)
					verification, _ := reply["verification"].(map[string]any)
					if reply["status"] != "success" || result["recordId"] != "R" || verification["status"] != "unverified" || verification["reason"] != "read_permission_denied" || reply["retryable"] != false {
						t.Fatalf("lost fill-only receipt: %s", &buf)
					}
				case "unknown":
					result, _ := details["result"].(map[string]any)
					if failure["subtype"] != "aitable_composite_unknown" || result["status"] != "unknown" || result["retryable"] != false {
						t.Fatalf("contradiction permitted replay: %s", &buf)
					}
				default:
					if reply["outcome"] != "failure" || failure["upstream_code"] != tc.wantCode || failure["retryable"] == true {
						t.Fatalf("lost refusal: %s", &buf)
					}
					if tc.wantCode != "DELEGATOR_ACCESS_DENIED" && (failure["execution_started"] != false || details["stage"] != "form_preflight" || details["operation_executed"] != false) {
						t.Fatalf("lost preflight evidence: %s", &buf)
					}
				}
			})
		}
	}
}
