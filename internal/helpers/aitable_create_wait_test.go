// Copyright 2026 Alibaba Group
// SPDX-License-Identifier: Apache-2.0

package helpers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/testseam"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/pkg/edition"
	"github.com/spf13/cobra"
)

func aitableWaitCommand(t *testing.T, flags ...string) *cobra.Command {
	t.Helper()
	cmd := &cobra.Command{}
	cmd.SetContext(context.Background())
	declareAitableCreateWaitFlags(cmd)
	if err := cmd.ParseFlags(flags); err != nil {
		t.Fatal(err)
	}
	return cmd
}

type aitableNilCreateCaller struct{ aitableTestCaller }

func (c *aitableNilCreateCaller) CallTool(_ context.Context, server, tool string, args map[string]any) (*edition.ToolResult, error) {
	c.calls = append(c.calls, aitableTestCall{server: server, tool: tool, args: args})
	return nil, nil
}

func TestCrossPlatformCoverageAitableCreateWaitUnknownOutcome(t *testing.T) {
	args := map[string]any{"baseId": "b", "tableId": "t"}
	for _, original := range []error{
		context.DeadlineExceeded, errors.New("connection reset"),
		apperrors.NewAPI("timeout", apperrors.WithRetryable(true), apperrors.WithHint("retry")),
		apperrors.NewInternal("decode failed"),
		apperrors.NewValidation("post-dispatch failure", apperrors.WithExecutionStarted(true)),
	} {
		t.Run(original.Error(), func(t *testing.T) {
			caller := &aitableTestCaller{errors: []error{original}}
			installAitableDeps(t, caller)
			err := callAitableCreateWithWait(aitableWaitCommand(t, "--wait"), "create_fields", args, nil)
			assertAitableCreateUnknown(t, err)
			var structured *apperrors.Error
			errors.As(err, &structured)
			if len(caller.calls) != 1 || structured.Details["baseId"] != "b" || structured.Details["tableId"] != "t" || !errors.Is(err, original) {
				t.Fatalf("lost scope/cause or replayed: %#v / %v", caller.calls, err)
			}
		})
	}
	t.Run("nil response", func(t *testing.T) {
		installAitableDeps(t, &aitableTestCaller{})
		caller := &aitableNilCreateCaller{}
		testseam.Swap(t, &deps.Caller, edition.ToolCaller(caller))
		err := callAitableCreateWithWait(aitableWaitCommand(t, "--wait"), "create_fields", args, nil)
		assertAitableCreateUnknown(t, err)
		if len(caller.calls) != 1 {
			t.Fatalf("calls: %#v", caller.calls)
		}
	})
	for _, original := range []error{
		apperrors.NewAPI("not sent", apperrors.WithExecutionStarted(false)),
		apperrors.NewAuth("not logged in"), apperrors.NewValidation("invalid"),
		apperrors.NewDiscovery("not discovered"),
		&PATError{RawJSON: `{"error":"denied"}`},
		&CLIError{Code: CodeAuthTokenExpired}, &CLIError{Code: CodeInvalidParam},
	} {
		t.Run("pre-dispatch/"+original.Error(), func(t *testing.T) {
			if got := aitableCreateCallError("create_fields", args, original); got != original {
				t.Fatalf("pre-dispatch error reclassified: %v", got)
			}
		})
	}
	t.Run("cancelled before dispatch", func(t *testing.T) {
		caller := &aitableTestCaller{}
		installAitableDeps(t, caller)
		cmd := aitableWaitCommand(t, "--wait")
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		cmd.SetContext(ctx)
		err := callAitableCreateWithWait(cmd, "create_table", args, nil)
		var structured *apperrors.Error
		if !errors.As(err, &structured) || structured.ExecutionStarted == nil || *structured.ExecutionStarted || len(caller.calls) != 0 || !errors.Is(err, context.Canceled) {
			t.Fatalf("cancelled creation dispatched: %v / %#v", err, caller.calls)
		}
	})
}

func assertAitableCreateUnknown(t *testing.T, err error) {
	t.Helper()
	var structured *apperrors.Error
	if !errors.As(err, &structured) || structured.Reason != "create_outcome_unknown" || structured.Retryable || !structured.RetryableSet || structured.ExecutionStarted == nil || !*structured.ExecutionStarted || !strings.Contains(structured.Hint, "只读") || strings.Contains(structured.Hint, "Retry later") {
		t.Fatalf("unsafe unknown-write recovery: %#v / %v", structured, err)
	}
}

func TestCrossPlatformCoverageAitableCreateFieldsRejectsBeforeWrite(t *testing.T) {
	args := map[string]any{"baseId": "b", "tableId": "t"}
	for _, code := range []string{"INVALID_BASE_ID", "INVALID_TABLE_ID", "INVALID_PARAMS", "TOO_MANY_FIELDS"} {
		for _, flags := range [][]string{nil, {"--wait"}} {
			t.Run(fmt.Sprint(code, flags), func(t *testing.T) {
				caller := &aitableTestCaller{responses: []string{
					fmt.Sprintf(`{"status":"error","traceId":"create-trace","error":{"type":"INPUT_ERROR","code":%q,"message":"Rejected","retryable":false,"details":{"uid":"private"}}}`, code),
				}}
				installAitableDeps(t, caller)
				err := callAitableCreateWithWait(aitableWaitCommand(t, flags...), "create_fields", args, nil)
				var rejected *apperrors.Error
				if !errors.As(err, &rejected) || rejected.Reason != "create_fields_rejected" || rejected.ServerDiag.ServerErrorCode != code ||
					rejected.ServerDiag.TraceID != "create-trace" || rejected.Details != nil || rejected.Cause != nil ||
					rejected.ExecutionStarted == nil || *rejected.ExecutionStarted || !rejected.RetryableSet || rejected.Retryable {
					t.Fatalf("lost pre-write refusal: %#v", err)
				}
				if len(caller.calls) != 1 || caller.calls[0].tool != "create_fields" {
					t.Fatalf("rejected creation must not poll or replay: %#v", caller.calls)
				}
			})
		}
	}
	rejection := &CLIError{Code: CodeMCPToolError, ServerCode: "INVALID_BASE_ID"}
	assertAitableCreateUnknown(t, aitableCreateCallError("create_table", args, rejection))
	assertAitableCreateUnknown(t, aitableCreateCallError("create_fields", args, errors.New("INVALID_BASE_ID")))
	assertAitableCreateUnknown(t, aitableCreateCallError("create_fields", args, &CLIError{Code: CodeMCPToolError, ServerCode: "CREATE_FIELDS_ERROR"}))
	assertAitableCreateUnknown(t, aitableCreateCallError("create_fields", args,
		apperrors.NewAPI("already dispatched", apperrors.WithExecutionStarted(true), apperrors.WithCause(rejection))))
}

func TestCrossPlatformCoverageAitableCreateWaitMinimumTimeoutAndEmptyConfig(t *testing.T) {
	// Exercise the real timer: a no-op wait stub masks the one-second regression.
	caller := &aitableTestCaller{responses: []string{
		`{"results":[{"success":true,"fieldId":"f"}]}`,
		`{"fields":[{"fieldId":"f","fieldName":"N","type":"text","config":null}]}`,
		`{"fields":[{"fieldId":"f","fieldName":"N","type":"text"}]}`,
	}}
	out := installAitableDeps(t, caller)
	root := newAitableCommand()
	installExampleGlobalFlags(root)
	root.SetArgs([]string{"field", "create", "--base-id=b", "--table-id=t", "--name=N", "--type=text", "--config={}", "--wait", "--wait-timeout=1"})
	if err := corecmd.ExecuteForTest(root); err != nil || len(caller.calls) != 3 || !strings.Contains(out.String(), `"observed"`) {
		t.Fatalf("minimum wait/empty config: %v / %s / %#v", err, out, caller.calls)
	}
}

func TestCrossPlatformCoverageAitableCreateFieldsBatchReceipts(t *testing.T) {
	fields := []any{map[string]any{"fieldName": "Rejected", "type": "text"}, map[string]any{"fieldName": "Kept", "type": "text"}}
	args := map[string]any{"baseId": "b", "tableId": "t"}
	for _, tc := range []struct {
		name, receipt, reason, expectedID string
		wait, reads                       bool
	}{
		{"all rejected", `{"status":"success","data":{"batchStatus":"failed","results":[{"success":false,"errorCode":"601"},{"success":false,"errorCode":"601"}]}}`, "create_fields_failed", "", true, false},
		{"mixed without wait", `{"results":[{"success":false,"errorCode":"INVALID_TYPE"},{"success":true,"fieldId":"f"}]}`, "create_fields_partial", "f", false, false},
		{"mixed with wait", `{"results":[{"success":false,"errorCode":"INVALID_TYPE"},{"success":true,"fieldId":"f"}]}`, "create_fields_partial", "f", true, true},
		{"unknown", `{"results":[{"success":false,"verificationStatus":"unknown","fieldId":"candidate"},{"success":false,"errorCode":"CREATE_FIELD_NOT_ATTEMPTED_AFTER_UNKNOWN"}]}`, "create_fields_unknown", "", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			caller := &aitableTestCaller{responses: []string{tc.receipt}}
			installAitableDeps(t, caller)
			testseam.Swap(t, &aitableCreateReadbackWait, func(context.Context, time.Duration) error { return nil })
			flags := []string{}
			if tc.wait {
				flags = append(flags, "--wait")
			}
			if tc.reads {
				readBack := `{"fields":[{"fieldId":"f","fieldName":"Kept","type":"text"}]}`
				caller.responses = append(caller.responses, readBack, readBack)
			}
			err := callAitableCreateWithWait(aitableWaitCommand(t, flags...), "create_fields", args, fields)
			var structured *apperrors.Error
			if !errors.As(err, &structured) || structured.Reason != tc.reason || structured.Details["receipt"] == nil || structured.Retryable {
				t.Fatalf("receipt lost or misclassified: %v", err)
			}
			if tc.expectedID != "" && !reflect.DeepEqual(structured.Details["fieldIds"], []string{tc.expectedID}) {
				t.Fatalf("known field ID lost: %#v", structured.Details)
			}
			if len(caller.calls) != len(caller.responses) || caller.calls[0].tool != "create_fields" {
				t.Fatalf("unexpected calls: %#v", caller.calls)
			}
			for _, call := range caller.calls[1:] {
				if call.tool != "get_fields" || !reflect.DeepEqual(call.args["fieldIds"], []string{"f"}) {
					t.Fatalf("read attempted for an unacknowledged ID: %#v", call)
				}
			}
		})
	}
}

func TestCrossPlatformCoverageAitableMixedBatchRetainsReadFailure(t *testing.T) {
	caller := &aitableTestCaller{responses: []string{
		`{"results":[{"success":false,"errorCode":"INVALID_TYPE"},{"success":true,"fieldId":"f"}]}`,
		`{"status":"error","error":{"code":"BASE_NOT_FOUND","message":"Base unavailable","retryable":false}}`,
	}}
	installAitableDeps(t, caller)
	err := callAitableCreateWithWait(aitableWaitCommand(t, "--wait"), "create_fields", map[string]any{"baseId": "b", "tableId": "t"},
		[]any{map[string]any{"fieldName": "A"}, map[string]any{"fieldName": "B"}})
	var failure *apperrors.Error
	if !errors.As(err, &failure) || failure.Reason != "create_fields_partial" || failure.Retryable || len(caller.calls) != 2 ||
		caller.calls[1].tool != "get_fields" || !reflect.DeepEqual(caller.calls[1].args["fieldIds"], []string{"f"}) {
		t.Fatalf("mixed batch lost or replayed: %v %#v", err, caller.calls)
	}
	diag, _ := failure.Details["readbackDiagnostics"].(map[string]any)
	if diag["server_error_code"] != "BASE_NOT_FOUND" || failure.Details["readbackError"] == nil ||
		failure.Details["readiness"] != "unconfirmed" || failure.Details["receipt"] == nil {
		t.Fatalf("missing read failure context: %#v", failure.Details)
	}
}

func TestCrossPlatformCoverageAitableCreateWaitNormalizedExpectations(t *testing.T) {
	for _, optional := range []map[string]any{
		{"config": map[string]any{}, "description": ""}, {"config": nil, "description": nil},
	} {
		field := map[string]any{"fieldName": "N", "type": "text"}
		for key, value := range optional {
			field[key] = value
		}
		actual := []any{map[string]any{"fieldId": "f", "fieldName": "N", "type": "text"}}
		if err := matchAitableCreatedFields(actual, []string{"f"}, []any{field}); err != nil {
			t.Fatal(err)
		}
		for key, value := range optional {
			if got, exists := field[key]; !exists || !reflect.DeepEqual(got, value) {
				t.Fatalf("request mutated: %#v", field)
			}
		}
	}
	// Nonempty/invalid configs and meaningful zero/false values stay strict.
	for _, property := range []map[string]any{
		{"config": "invalid"}, {"description": "required"},
		{"config": map[string]any{"min": float64(0), "multiple": false}},
		{"config": map[string]any{"options": []any{map[string]any{"name": "A"}}}},
		{"aiConfig": map[string]any{"autoRecompute": false}},
	} {
		if !reflect.DeepEqual(aitableCreatedFieldExpectation(property), property) {
			t.Fatalf("meaningful expectation erased: %#v", property)
		}
		property["fieldName"] = "N"
		if err := matchAitableCreatedFields([]any{map[string]any{"fieldId": "f", "fieldName": "N"}}, nil, []any{property}); err == nil {
			t.Fatalf("missing properties accepted: %#v", property)
		}
	}
}

func TestCrossPlatformCoverageAitableCreateWaitCLI(t *testing.T) {
	testseam.Swap(t, &aitableCreateReadbackWait, func(context.Context, time.Duration) error { return nil })
	for _, kind := range []string{"table", "field", "form questions"} {
		t.Run(kind, func(t *testing.T) {
			receipt := `{"status":"success","data":{"tableId":"t"}}`
			notVisible := `{"data":{"fields":[]}}`
			args := append(strings.Fields(kind), "create", "--base-id=b", `--fields=[{"fieldName":"N","type":"text"}]`, "--wait")
			if kind != "table" {
				receipt = `{"status":"success","data":{"results":[{"success":true,"fieldId":"f","verificationStatus":"pending"}]}}`
				notVisible = `{"success":true,"status":"error","error":{"type":"INPUT_ERROR","code":"FIELD_NOT_FOUND","message":"Fields not found in table t: f","retryable":false}}`
				args = append(args, "--table-id=t")
			} else {
				args = append(args, "--name=T")
			}
			visible := `{"data":{"fields":[{"fieldId":"f","fieldName":"N","type":"text"}]}}`
			caller := &aitableTestCaller{responses: []string{receipt, visible, notVisible, visible, visible}}
			out := installAitableDeps(t, caller)
			root := newAitableCommand()
			installExampleGlobalFlags(root)
			root.SetArgs(args)
			if err := corecmd.ExecuteForTest(root); err != nil {
				t.Fatal(err)
			}
			if len(caller.calls) != 5 {
				t.Fatalf("calls: %#v", caller.calls)
			}
			for i, call := range caller.calls {
				if i > 0 && call.tool != "get_fields" {
					t.Fatalf("replayed write: %#v", call)
				}
				if i > 0 && kind != "table" && !reflect.DeepEqual(call.args["fieldIds"], []string{"f"}) {
					t.Fatalf("did not read the acknowledged field: %#v", call)
				}
				if _, ok := call.args["wait"]; ok {
					t.Fatal("local flag leaked to MCP")
				}
			}
			if !strings.Contains(out.String(), `"observed"`) {
				t.Fatalf("missing readiness: %s", out)
			}
			if kind != "table" && !strings.Contains(out.String(), `"pending"`) {
				t.Fatalf("upstream receipt overwritten: %s", out)
			}
		})
	}
}

func TestCrossPlatformCoverageAitableFormQuestionsCreateDefault(t *testing.T) {
	testseam.Swap(t, &deps, nil)
	caller := &aitableTestCaller{responses: []string{`{"status":"success","data":{"results":[{"success":true,"fieldId":"f","verificationStatus":"verified"}]}}`}}
	err := runAitableCoverageCommand(t, caller, "form", "questions", "create", "--base-id=b", "--table-id=t", "--name=N", "--type=text", "--yes")
	if err != nil || len(caller.calls) != 1 || caller.calls[0].tool != "create_fields" {
		t.Fatalf("expected one question creation with default flags, calls=%#v err=%v", caller.calls, err)
	}
}

func TestCrossPlatformCoverageAitableCreateWaitFieldVisibilityTimeout(t *testing.T) {
	const notVisible = `{"status":"error","error":{"code":"FIELD_NOT_FOUND","message":"Field not visible yet","retryable":false}}`
	caller := &aitableTestCaller{responses: []string{
		`{"status":"success","data":{"results":[{"fieldId":"f","success":true}]}}`, notVisible, notVisible,
	}}
	installAitableDeps(t, caller)
	waits := 0
	testseam.Swap(t, &aitableCreateReadbackWait, func(ctx context.Context, delay time.Duration) error {
		if _, ok := ctx.Deadline(); !ok || delay <= 0 {
			t.Fatal("readback must have a wait interval and a deadline")
		}
		waits++
		if waits == 2 {
			return context.DeadlineExceeded
		}
		return nil
	})

	err := callAitableCreateWithWait(aitableWaitCommand(t, "--wait", "--wait-timeout=1"), "create_fields",
		map[string]any{"baseId": "b", "tableId": "t"}, []any{map[string]any{"fieldName": "N"}})
	var failure *apperrors.Error
	if !errors.As(err, &failure) || failure.Reason != "create_readback_unconfirmed" || failure.Retryable ||
		failure.Details["receipt"] == nil || !reflect.DeepEqual(failure.Details["fieldIds"], []string{"f"}) {
		t.Fatalf("timeout must preserve the creation receipt without permitting replay: %v", err)
	}
	if waits != 2 || len(caller.calls) != 3 || caller.calls[0].tool != "create_fields" ||
		caller.calls[1].tool != "get_fields" || caller.calls[2].tool != "get_fields" {
		t.Fatalf("expected one write and bounded readback: waits=%d calls=%#v", waits, caller.calls)
	}
}

func TestCrossPlatformCoverageAitableCreateWaitFailures(t *testing.T) {
	fields := []any{map[string]any{"fieldName": "N", "type": "text"}}
	for _, flags := range [][]string{{"--wait-timeout=0"}, {"--wait-timeout=121", "--wait"}, {"--wait-timeout=1"}} {
		caller := &aitableTestCaller{}
		installAitableDeps(t, caller)
		if err := callAitableCreateWithWait(aitableWaitCommand(t, flags...), "create_table", nil, fields); err == nil || len(caller.calls) != 0 {
			t.Fatalf("validation: %v / %#v", err, caller.calls)
		}
	}
	for _, tc := range []struct {
		tool, receipt string
		args          map[string]any
	}{
		{"create_table", `{}`, map[string]any{"baseId": "b"}},
		{"create_fields", `{"results":[]}`, map[string]any{"baseId": "b", "tableId": "t"}},
		{"create_fields", `{"results":[{"success":true}]}`, map[string]any{"baseId": "b", "tableId": "t"}},
	} {
		caller := &aitableTestCaller{responses: []string{tc.receipt}}
		installAitableDeps(t, caller)
		err := callAitableCreateWithWait(aitableWaitCommand(t, "--wait"), tc.tool, tc.args, fields)
		var structured *apperrors.Error
		if !errors.As(err, &structured) || structured.Details["receipt"] == nil || structured.Reason != "create_readback_unconfirmed" || len(caller.calls) != 1 {
			t.Fatalf("receipt failure: %v / %#v", err, caller.calls)
		}
		if structured.Retryable || !structured.RetryableSet || structured.ExecutionStarted == nil || !*structured.ExecutionStarted {
			t.Fatalf("unconfirmed creation must not advertise replay: %#v", structured)
		}
	}
	testseam.Swap(t, &aitableCreateReadbackWait, func(context.Context, time.Duration) error { return context.DeadlineExceeded })
	caller := &aitableTestCaller{responses: []string{`{"tableId":"t"}`, `{"fields":[]}`}}
	installAitableDeps(t, caller)
	err := callAitableCreateWithWait(aitableWaitCommand(t, "--wait"), "create_table", map[string]any{"baseId": "b"}, fields)
	var structured *apperrors.Error
	if !errors.As(err, &structured) || structured.Details["tableId"] != "t" || len(caller.calls) != 2 {
		t.Fatalf("timeout lost receipt: %v", err)
	}
	caller = &aitableTestCaller{errors: []error{errors.New("connection lost")}}
	installAitableDeps(t, caller)
	if err := callAitableCreateWithWait(aitableWaitCommand(t, "--wait"), "create_table", nil, fields); err == nil || len(caller.calls) != 1 {
		t.Fatalf("write error: %v", err)
	}
	for _, dry := range []bool{false, true} {
		caller := &aitableTestCaller{dryRun: dry}
		installAitableDeps(t, caller)
		flags := []string{}
		if dry {
			flags = append(flags, "--wait")
		}
		if err := callAitableCreateWithWait(aitableWaitCommand(t, flags...), "create_table", map[string]any{"baseId": "b"}, nil); err != nil {
			t.Fatal(err)
		}
		if (!dry && len(caller.calls) != 1) || (dry && len(caller.calls) != 0) {
			t.Fatalf("dry/nonwait calls: %#v", caller.calls)
		}
	}
}

func TestCrossPlatformCoverageAitableCreateWaitReadRejected(t *testing.T) {
	for _, tc := range []struct{ response, code string }{
		{`{"success":false,"code":"PAT_MEDIUM_RISK_NO_PERMISSION"}`, "PAT_MEDIUM_RISK_NO_PERMISSION"},
		{`{"status":"error","error":{"code":"BASE_NOT_FOUND","message":"Base unavailable","retryable":false}}`, "BASE_NOT_FOUND"},
	} {
		t.Run(tc.code, func(t *testing.T) {
			caller := &aitableTestCaller{responses: []string{
				`{"status":"success","data":{"results":[{"fieldId":"f","success":true}]}}`, tc.response,
			}}
			installAitableDeps(t, caller)
			testseam.Swap(t, &aitableCreateReadbackWait, func(context.Context, time.Duration) error {
				t.Fatal("read rejection should end polling immediately")
				return nil
			})
			err := callAitableCreateWithWait(aitableWaitCommand(t, "--wait"), "create_fields",
				map[string]any{"baseId": "b", "tableId": "t"}, []any{map[string]any{"fieldName": "N"}})
			var failure *apperrors.Error
			if !errors.As(err, &failure) || failure.Reason != "create_readback_unconfirmed" ||
				failure.Retryable || failure.Details["receipt"] == nil || !reflect.DeepEqual(failure.Details["fieldIds"], []string{"f"}) ||
				len(caller.calls) != 2 || caller.calls[1].tool != "get_fields" {
				t.Fatalf("lost write receipt or performed extra calls: %v / %#v", err, caller.calls)
			}
			diag, _ := failure.Details["readbackDiagnostics"].(map[string]any)
			if diag["server_error_code"] != tc.code {
				t.Fatalf("lost readback diagnostics: %#v", diag)
			}
		})
	}

	t.Run("malformed receipt retains IDs without linking them to requests", func(t *testing.T) {
		receipt := map[string]any{"results": []any{map[string]any{"success": true, "fieldId": "kept"}}}
		ids, indexes, err := aitableCreatedFieldIDs(receipt, 2)
		if err == nil || !reflect.DeepEqual(ids, []string{"kept"}) || len(indexes) != 0 {
			t.Fatalf("wrong acknowledgement evidence: %v, %v, %v", ids, indexes, err)
		}
	})

	t.Run("partial receipt retains later acknowledgements", func(t *testing.T) {
		var receipt map[string]any
		if err := json.Unmarshal([]byte(`{"results":[{"success":false},{"success":true,"fieldId":"kept"}]}`), &receipt); err != nil {
			t.Fatal(err)
		}
		ids, indexes, err := aitableCreatedFieldIDs(receipt, 2)
		if err == nil || !reflect.DeepEqual(ids, []string{"kept"}) || !reflect.DeepEqual(indexes, []int{1}) {
			t.Fatalf("partial receipt lost its acknowledged IDs: %v, %v", ids, err)
		}
	})
}

func TestCrossPlatformCoverageAitableCreateWaitReadbackPrimitives(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := aitableCreateReadbackWait(ctx, time.Hour); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if err := aitableCreateReadbackWait(context.Background(), 0); err != nil {
		t.Fatal(err)
	}
	if err := waitAitableCreatedFields(ctx, "b", "t", nil, nil); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	for _, data := range []map[string]any{
		{}, {"results": []any{}}, {"results": []any{nil}},
		{"results": []any{map[string]any{"success": false, "fieldId": "f"}}},
		{"results": []any{map[string]any{"success": true, "fieldId": "f"}, map[string]any{"success": true, "fieldId": "f"}}},
	} {
		count := 1
		if results, ok := data["results"].([]any); ok {
			count = len(results)
		}
		if _, _, err := aitableCreatedFieldIDs(data, count); err == nil {
			t.Fatalf("invalid receipt accepted: %#v", data)
		}
	}
	ids := make([]string, 11)
	first, second := []any{}, []any{}
	for i := range ids {
		ids[i] = fmt.Sprintf("f%d", i)
		field := map[string]any{"fieldId": ids[i]}
		if i < 10 {
			first = append(first, field)
		} else {
			second = append(second, field)
		}
	}
	encode := func(fields []any) string {
		raw, _ := json.Marshal(map[string]any{"fields": fields})
		return string(raw)
	}
	caller := &aitableTestCaller{responses: []string{encode(first), encode(second)}}
	installAitableDeps(t, caller)
	got, err := readAitableCreatedFields(context.Background(), "b", "t", ids)
	if err != nil || len(got) != 11 || len(caller.calls[0].args["fieldIds"].([]string)) != 10 || len(caller.calls[1].args["fieldIds"].([]string)) != 1 {
		t.Fatalf("readback batching: %#v / %v", caller.calls, err)
	}
	for _, caller := range []*aitableTestCaller{{responses: []string{`{}`}}, {errors: []error{errors.New("read failed")}}} {
		installAitableDeps(t, caller)
		if _, err := readAitableCreatedFields(context.Background(), "b", "t", nil); err == nil {
			t.Fatal("invalid readback accepted")
		}
	}
	want := []any{map[string]any{"fieldName": "N", "type": "text"}}
	if err := matchAitableCreatedFields(nil, nil, want); err == nil {
		t.Fatal("empty readback accepted")
	}
	if err := matchAitableCreatedFields([]any{map[string]any{"fieldId": "f", "fieldName": "N", "type": "number"}}, nil, want); err == nil {
		t.Fatal("wrong type accepted")
	}
	if err := matchAitableCreatedFields([]any{map[string]any{"fieldId": "f", "fieldName": "N", "type": "text"}}, nil, want); err != nil {
		t.Fatal(err)
	}
	for _, actual := range [][]any{{nil}, {map[string]any{"fieldId": "f"}, map[string]any{"fieldId": "f"}}} {
		if err := matchAitableCreatedFields(actual, nil, nil); err == nil {
			t.Fatalf("invalid field directory accepted: %#v", actual)
		}
	}
	for _, tc := range []struct {
		got, want any
		matches   bool
	}{
		{nil, map[string]any{}, false}, {map[string]any{}, map[string]any{"x": 1}, false},
		{map[string]any{"x": 1, "y": 2}, map[string]any{"x": 1}, true},
		{nil, []any{}, false}, {[]any{1}, []any{}, false}, {[]any{1}, []any{2}, false},
		{[]any{map[string]any{"x": 1, "id": "a"}}, []any{map[string]any{"x": 1}}, true},
	} {
		if got := aitableDeclaredSubset(tc.got, tc.want); got != tc.matches {
			t.Fatalf("subset %#v / %#v = %v", tc.got, tc.want, got)
		}
	}
	if err := renderAitableReceipt("test", make(chan int)); err == nil {
		t.Fatal("invalid JSON should fail")
	}
}
