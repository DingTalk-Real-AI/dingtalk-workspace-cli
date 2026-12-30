package output

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

func TestCrossPlatformCoverageValidateRolloutTransition(t *testing.T) {
	cases := []struct {
		from, to RolloutState
		rollback bool
		wantErr  bool
	}{
		{RolloutLegacyOnly, RolloutDualValidate, false, false},
		{RolloutDualValidate, RolloutUnifiedActive, false, false},
		{RolloutUnifiedActive, RolloutUnifiedStable, false, false},
		{RolloutUnifiedStable, RolloutUnifiedOnly, false, false},
		{RolloutLegacyOnly, RolloutUnifiedActive, false, true},
		{RolloutUnifiedStable, RolloutUnifiedActive, false, true},
		{RolloutUnifiedStable, RolloutUnifiedActive, true, false},
	}
	for _, tc := range cases {
		if err := ValidateRolloutTransition(tc.from, tc.to, tc.rollback); (err != nil) != tc.wantErr {
			t.Fatalf("ValidateRolloutTransition(%s,%s,rollback=%v) err=%v, wantErr=%v", tc.from, tc.to, tc.rollback, err, tc.wantErr)
		}
	}
}

func TestCrossPlatformCoverageAdaptMCPUsesSameEnvelope(t *testing.T) {
	result := Success(map[string]any{"id": "a"}, WithLegacyMCPSuccessFields())
	mcp, err := AdaptMCP(result)
	if err != nil {
		t.Fatal(err)
	}
	if mcp.IsError {
		t.Fatal("success must not set MCP isError")
	}
	if _, exists := mcp.StructuredContent["contract_version"]; exists {
		t.Fatalf("structured content must not expose contract_version: %#v", mcp.StructuredContent)
	}
	for _, field := range []string{"status", "success"} {
		if _, exists := mcp.StructuredContent[field]; exists {
			t.Fatalf("structured content must not expose CLI compatibility field %q: %#v", field, mcp.StructuredContent)
		}
	}
	if got := mcp.StructuredContent["outcome"]; got != string(OutcomeSuccess) {
		t.Fatalf("outcome=%v", got)
	}
}

func TestCrossPlatformCoverageLegacyFormReceiptPresentations(t *testing.T) {
	t.Run("unrelated command keeps its data nested even with form-like fields", func(t *testing.T) {
		cmd := &cobra.Command{Use: "get"}
		var stdout bytes.Buffer
		cmd.SetOut(&stdout)
		// Only an explicit presentation option may change the CLI envelope.
		result := Success(map[string]any{"status": "active", "success": false, "result": "unchanged"})
		code, err := EmitResult(cmd, result)
		var receipt map[string]any
		if err != nil || code != 0 || json.Unmarshal(stdout.Bytes(), &receipt) != nil || receipt["outcome"] != "success" {
			t.Fatalf("unexpected result: %s (exit %d, err %v)", stdout.String(), code, err)
		}
		data, _ := receipt["data"].(map[string]any)
		for key, want := range map[string]any{"status": "active", "success": false, "result": "unchanged"} {
			if _, promoted := receipt[key]; promoted || data[key] != want {
				t.Fatalf("legacy projection changed %s: %s", key, stdout.String())
			}
		}
	})

	t.Run("ordinary form submit keeps the legacy envelope fields", func(t *testing.T) {
		cmd := &cobra.Command{Use: "submit"}
		var stdout bytes.Buffer
		cmd.SetOut(&stdout)
		result := Success(map[string]any{"rowId": "row"}, WithLegacyMCPSuccessFields())

		code, err := EmitResult(cmd, result)
		var receipt struct {
			Status  string `json:"status"`
			Success bool   `json:"success"`
			Outcome string `json:"outcome"`
			Data    struct {
				RowID string `json:"rowId"`
			} `json:"data"`
		}
		if err != nil || code != 0 || json.Unmarshal(stdout.Bytes(), &receipt) != nil ||
			receipt.Status != "success" || !receipt.Success || receipt.Outcome != "success" || receipt.Data.RowID != "row" {
			t.Fatalf("ordinary form receipt changed: %s (exit %d, err %v)", stdout.String(), code, err)
		}
	})

	t.Run("shortcut keeps the verified record at its original path", func(t *testing.T) {
		cmd := &cobra.Command{Use: "+form-submit"}
		var stdout bytes.Buffer
		cmd.SetOut(&stdout)
		result := Success(map[string]any{
			"status":       "success",
			"result":       map[string]any{"recordId": "row"},
			"verification": map[string]any{"status": "verified"},
		}, WithLegacyPayloadPresentation())

		code, err := EmitResult(cmd, result)
		var receipt struct {
			Status string `json:"status"`
			Result struct {
				RecordID string `json:"recordId"`
			} `json:"result"`
			Verification struct {
				Status string `json:"status"`
			} `json:"verification"`
		}
		if err != nil || code != 0 || json.Unmarshal(stdout.Bytes(), &receipt) != nil ||
			receipt.Status != "success" || receipt.Result.RecordID != "row" || receipt.Verification.Status != "verified" {
			t.Fatalf("shortcut form receipt changed: %s (exit %d, err %v)", stdout.String(), code, err)
		}
	})
}

func TestCrossPlatformCoverageCommandResultDetachesMutableFrameworkPayload(t *testing.T) {
	payload := map[string]any{"nested": map[string]any{"value": "before"}}
	result := Success(payload)
	payload["nested"].(map[string]any)["value"] = "after"
	env, err := EnvelopeFromResult(result)
	if err != nil {
		t.Fatal(err)
	}
	got := env.Data.(map[string]any)["nested"].(map[string]any)["value"]
	if got != "before" {
		t.Fatalf("detached payload value=%v, want before", got)
	}
}

func TestCrossPlatformCoverageFailureExitCodeIsFrameworkDerived(t *testing.T) {
	result := Failure(&ErrorInfo{Type: "validation", ExitCode: 99, Message: "bad input"})
	if result.ExitCode() != 3 {
		t.Fatalf("normal failure exit code=%d, want framework validation rc=3", result.ExitCode())
	}
	env, err := EnvelopeFromResult(result)
	if err != nil {
		t.Fatal(err)
	}
	if env.Error == nil || env.Error.ExitCode != 3 {
		t.Fatalf("wire error=%+v, want exit_code=3", env.Error)
	}
}

func TestCrossPlatformCoverageRootCompatibilityAdapterCanPreserveSignalExitCode(t *testing.T) {
	result := FailureWithExitCode(&ErrorInfo{Type: "internal", Message: "cancelled"}, 130)
	if err := ValidateResult(result); err != nil {
		t.Fatalf("ValidateResult: %v", err)
	}
	if result.ExitCode() != 130 {
		t.Fatalf("compatibility exit code=%d, want 130", result.ExitCode())
	}
	env, _ := EnvelopeFromResult(result)
	if env.Error.ExitCode != 130 {
		t.Fatalf("wire exit_code=%d, want 130", env.Error.ExitCode)
	}
}

func TestCrossPlatformCoverageValidateResultRejectsMalformedPendingPartialAndPagination(t *testing.T) {
	cases := []struct {
		name   string
		result CommandResult
	}{
		{"pending nil operation", Pending(map[string]any{"id": "x"}, nil)},
		{"pending empty operation", Pending(nil, &OperationInfo{})},
		{"partial nil", Partial(nil)},
		{"pagination exhausted with token", Success([]any{}, WithMeta(&Meta{Pagination: &Pagination{EndpointExhausted: true, NextToken: "next"}}))},
		{"pagination open without token", Success([]any{}, WithMeta(&Meta{Pagination: &Pagination{EndpointExhausted: false}}))},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := ValidateResult(tc.result); err == nil {
				t.Fatalf("ValidateResult(%s) succeeded", tc.name)
			}
		})
	}
}

func TestCrossPlatformCoveragePartialRequiresTypedPerItemError(t *testing.T) {
	for _, entry := range []PartialFailedEntry{
		{ID: "b"},
		{ID: "b", Error: &ErrorInfo{}},
	} {
		if _, err := NewPartialData(2, []any{map[string]any{"id": "a"}}, []PartialFailedEntry{entry}, nil); err == nil {
			t.Fatalf("NewPartialData accepted malformed failed entry: %+v", entry)
		}
	}
}

func TestCrossPlatformCoverageEmitResultUnknownFormatDegradesToJSONWithWarning(t *testing.T) {
	cmd := &cobra.Command{Use: "sample"}
	stdout, stderr := new(bytes.Buffer), new(bytes.Buffer)
	cmd.SetOut(stdout)
	cmd.SetErr(stderr)
	cmd.Flags().String("format", "bogus", "")
	SetCommandRollout(cmd, RolloutUnifiedActive)
	code, err := EmitResult(cmd, Success(map[string]any{"id": "a"}))
	if err != nil || code != 0 {
		t.Fatalf("EmitResult code=%d err=%v, want successful JSON fallback", code, err)
	}
	if !strings.Contains(stdout.String(), `"outcome": "success"`) {
		t.Fatalf("fallback output is not a success envelope: %q", stdout.String())
	}
	if !strings.Contains(stderr.String(), "[WARN]") || !strings.Contains(stderr.String(), "bogus") {
		t.Fatalf("fallback warning missing: %q", stderr.String())
	}
}

func TestCrossPlatformCoverageTablePresentationKeepsOneResultAcrossHumanAndJSONFormats(t *testing.T) {
	render := func(out io.Writer, data any) error {
		_, err := fmt.Fprintf(out, "custom:%v\n", data.(map[string]any)["id"])
		return err
	}
	result := Success(map[string]any{"id": "a"}, WithTablePresentation(render))

	defaultCmd := &cobra.Command{Use: "sample"}
	defaultOut := new(bytes.Buffer)
	defaultCmd.SetOut(defaultOut)
	if _, err := EmitResult(defaultCmd, result); err != nil || defaultOut.String() != "custom:a\n" {
		t.Fatalf("default table output = %q, err = %v", defaultOut.String(), err)
	}

	jsonCmd := &cobra.Command{Use: "sample"}
	jsonOut := new(bytes.Buffer)
	jsonCmd.SetOut(jsonOut)
	jsonCmd.Flags().String("format", "json", "")
	if err := jsonCmd.Flags().Set("format", "json"); err != nil {
		t.Fatal(err)
	}
	if _, err := EmitResult(jsonCmd, result); err != nil {
		t.Fatalf("explicit json: %v", err)
	}
	var envelope Envelope
	if err := json.Unmarshal(jsonOut.Bytes(), &envelope); err != nil || envelope.Outcome != OutcomeSuccess {
		t.Fatalf("explicit json output = %q, err = %v", jsonOut.String(), err)
	}
}

func TestCrossPlatformCoveragePendingTablePresentation(t *testing.T) {
	for _, format := range []string{"table", "json"} {
		cmd := &cobra.Command{Use: "sample"}
		stdout := new(bytes.Buffer)
		cmd.SetOut(stdout)
		cmd.Flags().String("format", "", "")
		if err := cmd.Flags().Set("format", format); err != nil {
			t.Fatal(err)
		}
		renders := 0
		result := Pending(map[string]any{"status": "pending"}, &OperationInfo{ID: "a", State: "pending", NextCommand: "sample --id a"}, WithTablePresentation(func(out io.Writer, _ any) error {
			renders++
			_, err := io.WriteString(out, "still pending; sample --id a\n")
			return err
		}))
		code, err := EmitResult(cmd, result)
		if err != nil || code != 0 {
			t.Fatalf("format=%s code=%d err=%v", format, code, err)
		}
		if format == "table" {
			if renders != 1 || stdout.String() != "still pending; sample --id a\n" {
				t.Fatal(renders, stdout.String())
			}
		} else {
			var envelope Envelope
			if err := json.Unmarshal(stdout.Bytes(), &envelope); err != nil || renders != 0 || envelope.Outcome != OutcomePending || envelope.Meta == nil || envelope.Meta.Operation.NextCommand != "sample --id a" {
				t.Fatal(err, renders, stdout.String())
			}
		}
	}
	cmd := &cobra.Command{Use: "sample"}
	stdout := new(bytes.Buffer)
	cmd.SetOut(stdout)
	result := Pending(nil, &OperationInfo{ID: "a", State: "pending", NextCommand: "sample --id a"}, WithTablePresentation(func(out io.Writer, _ any) error {
		_, _ = io.WriteString(out, "partial")
		return errors.New("render failed")
	}))
	if _, err := EmitResult(cmd, result); err == nil || stdout.Len() != 0 {
		t.Fatalf("pending renderer error=%v leaked=%q", err, stdout.String())
	}
}

func TestCrossPlatformCoverageOptionalTablePresentationBoundaries(t *testing.T) {
	if commandPresentationFlagChanged(nil, "format") {
		t.Fatal("nil command reported a changed presentation flag")
	}
	result := Success(map[string]any{"id": "a"}, WithTablePresentation(nil))
	envelope, err := EnvelopeFromResult(result)
	if err != nil || envelope.Data.(map[string]any)["id"] != "a" {
		t.Fatalf("nil table renderer result=%#v err=%v", envelope, err)
	}
}

func TestCrossPlatformCoverageTablePresentationRendererIsBufferFirst(t *testing.T) {
	cmd := &cobra.Command{Use: "sample"}
	stdout := new(bytes.Buffer)
	cmd.SetOut(stdout)
	result := Success(map[string]any{"id": "a"}, WithTablePresentation(func(out io.Writer, _ any) error {
		_, _ = io.WriteString(out, "partial")
		return errors.New("render failed")
	}))
	if _, err := EmitResult(cmd, result); err == nil || stdout.Len() != 0 {
		t.Fatalf("renderer error = %v, leaked output = %q", err, stdout.String())
	}
}

func TestCrossPlatformCoveragePendingWithMetaDoesNotMutateCallerMetadata(t *testing.T) {
	callerOperation := &OperationInfo{ID: "original", State: "waiting", NextCommand: "dws original"}
	meta := &Meta{Operation: callerOperation}
	want := &OperationInfo{ID: "new", State: "processing", NextCommand: "dws status"}
	result := Pending(nil, want, WithMeta(meta))

	if meta.Operation != callerOperation || meta.Operation.ID != "original" {
		t.Fatalf("Pending mutated caller metadata: %+v", meta.Operation)
	}
	env, err := EnvelopeFromResult(result)
	if err != nil {
		t.Fatal(err)
	}
	if env.Meta.Operation.ID != "new" {
		t.Fatalf("result operation=%+v, want new operation", env.Meta.Operation)
	}
}

type writeThenError struct {
	accepted int
	writes   int
	full     bool
}

func (w *writeThenError) Write(p []byte) (int, error) {
	w.writes++
	n := len(p)
	if !w.full {
		n /= 2
	}
	w.accepted += n
	return n, io.ErrClosedPipe
}

func TestCrossPlatformCoverageEmitStoredResultRecordsAttemptAndByteRiskOnWriteError(t *testing.T) {
	for _, full := range []bool{false, true} {
		t.Run(fmt.Sprintf("full=%t", full), func(t *testing.T) {
			ctx, store := WithResultStore(context.Background())
			cmd := &cobra.Command{Use: "sample"}
			SetCommandRollout(cmd, RolloutUnifiedActive)
			writer := &writeThenError{full: full}
			cmd.SetOut(writer)
			cmd.SetErr(io.Discard)
			cmd.SetContext(ctx)
			if err := StoreResult(ctx, Success(map[string]any{"id": "a"})); err != nil {
				t.Fatal(err)
			}
			if _, _, err := EmitStoredResult(cmd); err == nil {
				t.Fatal("write error was not returned")
			}
			code, attempted, emitted, bytesRisk := StoredEmissionState(store)
			if code != exitCodeInternal || !attempted || emitted || !bytesRisk {
				t.Fatalf("state=(%d,%t,%t,%t), want (%d,true,false,true)", code, attempted, emitted, bytesRisk, exitCodeInternal)
			}
			if _, _, err := EmitStoredResult(cmd); err != nil {
				t.Fatalf("second call should report existing state without writing: %v", err)
			}
			if writer.writes != 1 {
				t.Fatalf("writer called %d times, want one emission attempt", writer.writes)
			}
		})
	}
}

func TestCrossPlatformCoverageEmitStoredResultFallsBackToTypedFailureBeforeAnyBytesAreWritten(t *testing.T) {
	ctx, store := WithResultStore(context.Background())
	cmd := &cobra.Command{Use: "sample"}
	SetCommandRollout(cmd, RolloutUnifiedActive)
	var stdout bytes.Buffer
	cmd.SetOut(&stdout)
	cmd.SetErr(io.Discard)
	cmd.SetContext(ctx)
	if err := StoreResult(ctx, Success(map[string]any{"unsupported": make(chan int)})); err != nil {
		t.Fatal(err)
	}

	code, emitted, err := EmitStoredResult(cmd)
	if err != nil || code != exitCodeInternal || !emitted {
		t.Fatalf("EmitStoredResult=(%d,%t,%v), want (%d,true,nil)", code, emitted, err, exitCodeInternal)
	}
	var env Envelope
	if err := json.Unmarshal(stdout.Bytes(), &env); err != nil {
		t.Fatalf("fallback stdout is not one JSON envelope: %v\n%s", err, stdout.String())
	}
	if env.Outcome != OutcomeFailure || env.Error == nil || env.Error.Type != "internal" ||
		env.Error.Subtype != "result_encoding_failed" {
		t.Fatalf("fallback envelope=%+v", env)
	}
	if code, attempted, emitted, bytesRisk := StoredEmissionState(store); code != exitCodeInternal || !attempted || !emitted || !bytesRisk {
		t.Fatalf("state=(%d,%t,%t,%t)", code, attempted, emitted, bytesRisk)
	}
}

func TestCrossPlatformCoverageWithResultStoreIsIdempotent(t *testing.T) {
	ctx, first := WithResultStore(context.Background())
	ctxAgain, second := WithResultStore(ctx)
	if ctxAgain != ctx || second != first {
		t.Fatal("WithResultStore replaced an existing store")
	}
}

func TestCrossPlatformCoverageStoreResultWithoutExecutionBoundaryHasActionableDiagnostic(t *testing.T) {
	err := StoreResult(context.Background(), Success(map[string]any{"id": "a"}))
	if err == nil || !strings.Contains(err.Error(), "output.WithResultStore") ||
		!strings.Contains(err.Error(), "root execution boundary") {
		t.Fatalf("StoreResult diagnostic = %v, want execution-boundary repair hint", err)
	}
}
