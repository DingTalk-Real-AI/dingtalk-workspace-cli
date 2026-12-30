// Copyright 2026 Alibaba Group
// SPDX-License-Identifier: Apache-2.0

package helpers

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/i18n"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/pkg/edition"
	"github.com/spf13/cobra"
)

const formTestKey = "form-key-00000001"
const formTestModel = `{"status":"success","data":{"baseId":"b","tableId":"t","viewId":"v","docVersion":7,"ruleStatus":"unknown","fields":[],"capabilities":{"keyedWrite":true}}}`
const formTestAccepted = `{"status":"success","data":{"baseId":"b","tableId":"t","viewId":"v","clientToken":"` + formTestKey + `","state":"accepted","rowId":"row","validationVersion":7,"acceptedVersion":8}}`

func keyedFormTestCommand(t *testing.T, caller edition.ToolCaller, mode string, flags ...string) (map[string]any, error) {
	t.Helper()
	InitDepsForTest(t, caller)
	root := newAitableCommand()
	installExampleGlobalFlags(root)
	root.PersistentFlags().String("token", "", "test credential")
	root.PersistentFlags().String("profile", "", "test profile")
	root.SilenceUsage, root.SilenceErrors = true, true
	var stdout bytes.Buffer
	root.SetOut(&stdout)
	root.SetArgs(append([]string{"form", mode, "--base-id=b", "--table-id=t", "--view-id=v", "--yes"}, flags...))
	ctx, _ := output.WithResultStore(context.Background())
	cmd, err := corecmd.ExecuteContextCForTest(root, ctx)
	if err != nil {
		return nil, err
	}
	if _, emitted, err := output.EmitStoredResult(cmd); err != nil || !emitted {
		t.Fatalf("emitted=%v err=%v", emitted, err)
	}
	var envelope map[string]any
	if err := json.Unmarshal(stdout.Bytes(), &envelope); err != nil {
		t.Fatalf("invalid result: %v %s", err, stdout.String())
	}
	return envelope, nil
}

func TestCrossPlatformCoverageAitableFormKeyedSubmitAndReconcile(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("DWS_CONFIG_DIR", dir)
	for _, scenario := range []struct {
		name, reply, state string
		remoteError        error
	}{
		{name: "accepted", reply: formTestAccepted, state: "accepted"},
		{name: "lost response", state: "unknown", remoteError: errors.New("transport lost")},
		{name: "unconfirmed system failure", reply: `{"status":"error","error":{"code":"SERVER_ERROR","message":"error","retryable":false}}`, state: "unknown"},
		{name: "legacy response", reply: `{"status":"success","data":{"rowId":"row"}}`, state: "unknown"},
		{name: "different form", reply: strings.Replace(formTestAccepted, `"viewId":"v"`, `"viewId":"other"`, 1), state: "unknown"},
		{name: "bad version", reply: strings.Replace(formTestAccepted, `"acceptedVersion":8`, `"acceptedVersion":-1`, 1), state: "unknown"},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			caller := &aitableTestCaller{responses: []string{formTestModel, scenario.reply}, errors: []error{nil, scenario.remoteError}}
			envelope, err := keyedFormTestCommand(t, caller, "submit", "--token=fake-credential",
				"--client-token="+formTestKey, `--value={"f":"private-answer"}`)
			if err != nil || len(caller.calls) != 2 || caller.calls[0].tool != "list_form_fields" ||
				caller.calls[0].args["purpose"] != "fill" || caller.calls[1].tool != "submit_form" ||
				caller.calls[1].args["clientToken"] != formTestKey ||
				caller.calls[1].args["value"] != formKeyedValuePrefix+`{"f":"private-answer"}` || envelope["outcome"] != "pending" {
				t.Fatalf("result=%v calls=%v err=%v", envelope, caller.calls, err)
			}
			data := envelope["data"].(map[string]any)
			if data["state"] != scenario.state {
				t.Fatalf("wrong state: %#v", data)
			}
			journal := data["writeIntent"].(string)
			raw, err := os.ReadFile(journal)
			if err != nil || bytes.Contains(raw, []byte("private-answer")) || bytes.Contains(raw, []byte("fake-credential")) ||
				!bytes.Contains(raw, []byte(formTestKey)) || !bytes.Contains(raw, []byte("payloadDigest")) {
				t.Fatalf("invalid journal: %v", err)
			}
			if scenario.state != "unknown" {
				return
			}
			reader := &aitableTestCaller{responses: []string{formTestAccepted}}
			read, err := keyedFormTestCommand(t, reader, "submission-result", "--token=fake-credential",
				"--client-token="+formTestKey, "--write-intent="+journal)
			if err != nil || read["data"].(map[string]any)["state"] != "accepted" || len(reader.calls) != 1 ||
				reader.calls[0].tool != "get_record_write_result" || reader.calls[0].args["purpose"] != "form_submission" ||
				reader.calls[0].args["value"] != nil {
				t.Fatalf("read=%v calls=%v err=%v", read, reader.calls, err)
			}
			other := &aitableTestCaller{}
			if _, err := keyedFormTestCommand(t, other, "submission-result", "--token=changed-credential",
				"--client-token="+formTestKey, "--write-intent="+journal); err == nil || len(other.calls) != 0 {
				t.Fatalf("mismatched credential reached remote lookup: %v %#v", err, other.calls)
			}
		})
	}
}

func TestCrossPlatformCoverageAitableFormKeyedSubmissionStopsBeforeSend(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("DWS_CONFIG_DIR", dir)
	for _, scenario := range []struct {
		name, key, model, config string
		wantCalls                int
	}{
		{"invalid key", "short", formTestModel, dir, 0},
		{"old provider", formTestKey, `{"data":{"fields":[]}}`, dir, 1},
		{"disabled", formTestKey, strings.Replace(formTestModel, "true", "false", 1), dir, 1},
		{"cannot create journal", formTestKey, formTestModel, filepath.Join(dir, "not-directory"), 1},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			if scenario.config != dir {
				if err := os.WriteFile(scenario.config, nil, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			t.Setenv("DWS_CONFIG_DIR", scenario.config)
			caller := &aitableTestCaller{responses: []string{scenario.model}}
			_, err := keyedFormTestCommand(t, caller, "submit", "--token=fake-credential",
				"--client-token="+scenario.key, `--value={"f":"text"}`)
			if err == nil || len(caller.calls) != scenario.wantCalls {
				t.Fatalf("err=%v calls=%v", err, caller.calls)
			}
		})
	}
	caller := &aitableTestCaller{dryRun: true}
	envelope, err := keyedFormTestCommand(t, caller, "submit", "--dry-run", "--client-token="+formTestKey, `--value={"f":1}`)
	if err != nil || envelope["data"].(map[string]any)["executed"] != false || len(caller.calls) != 0 {
		t.Fatalf("preview dispatched a request: %v %#v", err, caller.calls)
	}
}

func TestCrossPlatformCoverageAitableFormOriginalKeyValidation(t *testing.T) {
	t.Setenv("DWS_CONFIG_DIR", t.TempDir())
	cmd := &cobra.Command{Use: "test"}
	cmd.Flags().String("profile", "", "")
	cmd.Flags().String("token", "", "")
	if _, err := formSubmissionIdentity(cmd); err == nil {
		t.Fatal("accepted missing profile")
	}
	dir := os.Getenv("DWS_CONFIG_DIR")
	raw := `{"version":3,"currentProfile":"corp:user","profiles":[{"name":"form-test","corpId":"corp","userId":"user","status":"active"}]}`
	if err := os.WriteFile(filepath.Join(dir, "profiles.json"), []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Flags().Set("profile", "form-test"); err != nil {
		t.Fatal(err)
	}
	if _, err := formSubmissionIdentity(cmd); err != nil {
		t.Fatal(err)
	}
	scope := FormSubmissionScope{BaseID: "b", TableID: "t", ViewID: "v", ClientToken: formTestKey}
	if query := formSubmissionQueryCommand(cmd, scope, "intent"); !strings.Contains(query, "--profile form-test") {
		t.Fatalf("original profile missing: %s", query)
	}
	if err := cmd.Flags().Set("token", "fake-credential"); err != nil {
		t.Fatal(err)
	}
	if query := formSubmissionQueryCommand(cmd, scope, "intent"); strings.Contains(query, "fake-credential") || strings.Contains(query, "--profile") {
		t.Fatalf("unsafe credential recovery: %s", query)
	}
	for _, filename := range []string{"missing", "bad-json"} {
		path := filepath.Join(dir, filename)
		if filename == "bad-json" {
			if err := os.WriteFile(path, []byte("{"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		if err := validateFormSubmissionIntent(cmd, scope, path); apperrors.ExitCode(err) != apperrors.ExitCodeValidation {
			t.Fatalf("accepted invalid journal: %v", err)
		}
	}
}

func TestCrossPlatformCoverageAitableKeyedFormAuthorizationRefusal(t *testing.T) {
	t.Setenv("DWS_CONFIG_DIR", t.TempDir())
	for _, tc := range []struct{ reply, kind string }{
		{`{"code":"DWS_SERVICE_UNAUTHORIZED"}`, "auth"},
		{`{"error":"Missing service_id or access_key"}`, "auth"},
		{`{"code":"PAT_NO_PERMISSION","success":false}`, "permission"},
	} {
		caller := &aitableTestCaller{responses: []string{formTestModel, tc.reply}}
		envelope, err := keyedFormTestCommand(t, caller, "submit", "--token=fake", "--client-token="+formTestKey, `--value={"f":1}`)
		if err != nil || envelope["outcome"] != "failure" || len(caller.calls) != 2 {
			t.Fatalf("authorization rejection reported as pending: %v %#v", err, envelope)
		}
		failure := envelope["error"].(map[string]any)
		journal := failure["details"].(map[string]any)["writeIntent"].(string)
		if _, err := os.Stat(journal); err != nil || failure["type"] != tc.kind || failure["retryable"] == true {
			t.Fatalf("missing authorization failure or intent: %v %#v", err, failure)
		}
	}
}

func TestCrossPlatformCoverageAitableFormKeyedExplicitRefusal(t *testing.T) {
	t.Setenv("DWS_CONFIG_DIR", t.TempDir())
	for _, scenario := range []struct {
		name, code, reply string
		remoteError       error
	}{
		{name: "legacy conflict", code: formSubmissionKeyConflict, reply: `{"status":"error","error":{"code":"FORM_SUBMISSION_KEY_CONFLICT","message":"declined","retryable":false}}`},
		{name: "runtime conflict", code: formSubmissionKeyConflict, remoteError: apperrors.NewAPI("declined",
			apperrors.WithReason("business_error"),
			apperrors.WithServerDiag(apperrors.ServerDiagnostics{ServerErrorCode: formSubmissionKeyConflict}))},
		{name: "invalid answers", code: "600", reply: `{"status":"error","error":{"code":"600","message":"declined","retryable":false}}`},
		{name: "keyed transport rejected", code: "FORM_KEYED_TOKEN_MISSING", reply: `{"status":"error","error":{"code":"FORM_KEYED_TOKEN_MISSING","message":"not sent","retryable":false}}`},
		{name: "authorization refused", code: "403", remoteError: apperrors.NewAPI("declined",
			apperrors.WithReason("business_error"),
			apperrors.WithServerDiag(apperrors.ServerDiagnostics{ServerErrorCode: "403"}))},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			caller := &aitableTestCaller{responses: []string{formTestModel, scenario.reply}, errors: []error{nil, scenario.remoteError}}
			envelope, err := keyedFormTestCommand(t, caller, "submit", "--token=fake", "--client-token="+formTestKey, `--value={"f":1}`)
			var refusal *apperrors.Error
			if envelope != nil || !errors.As(err, &refusal) || refusal.Reason != scenario.code ||
				refusal.ServerDiag.ServerErrorCode != scenario.code || !refusal.RetryableSet || refusal.Retryable ||
				apperrors.ExitCode(err) != apperrors.ExitCodeAPI || len(caller.calls) != 2 {
				t.Fatalf("expected an explicit refusal: %v %#v %#v", err, envelope, caller.calls)
			}
		})
	}
}

func TestCrossPlatformCoverageAitableFormSubmitKeepsReceiptAtData(t *testing.T) {
	caller := &aitableTestCaller{responses: []string{
		`{"status":"success","data":{"baseId":"b","tableId":"t","viewId":"v","rowId":"row","version":8}}`,
	}}
	const value = `{"f":{"markdown":"**answer**"}}`
	envelope, err := keyedFormTestCommand(t, caller, "submit", "--value="+value)
	data, _ := envelope["data"].(map[string]any)
	if err != nil || envelope["outcome"] != "success" || envelope["status"] != "success" ||
		envelope["success"] != true || data["rowId"] != "row" || data["version"] != float64(8) {
		t.Fatalf("ordinary submit receipt: %v %#v", err, envelope)
	}
	if len(caller.calls) != 1 || caller.calls[0].tool != "submit_form" ||
		caller.calls[0].args["value"] != value || caller.calls[0].args["clientToken"] != nil {
		t.Fatalf("ordinary submit calls: %#v", caller.calls)
	}
}

func TestCrossPlatformCoverageAitableFormRejectsMalformedReceipts(t *testing.T) {
	for _, tc := range []struct{ name, reply, zh, en string }{
		{"not an object", `["unexpected"]`, "返回值不是 JSON 对象", "did not return a JSON object"},
		{"no acknowledgement", `{"status":"unexpected"}`, "缺少提交回执", "did not return a submission receipt"},
	} {
		for _, locale := range []struct{ lang, message string }{{"zh", tc.zh}, {"en", tc.en}} {
			t.Run(tc.name+"/"+locale.lang, func(t *testing.T) {
				t.Cleanup(i18n.PushLang(locale.lang))
				caller := &aitableTestCaller{responses: []string{tc.reply}}
				envelope, err := keyedFormTestCommand(t, caller, "submit", `--value={"f":"answer"}`)
				var failure *apperrors.Error
				if envelope != nil || !errors.As(err, &failure) || apperrors.ExitCode(err) != apperrors.ExitCodeInternal ||
					!strings.Contains(err.Error(), locale.message) || len(caller.calls) != 1 || caller.calls[0].tool != "submit_form" {
					t.Fatalf("expected one submit with a malformed receipt to fail: %v %#v %#v", err, envelope, caller.calls)
				}
			})
		}
	}
}

func TestCrossPlatformCoverageAitableFormShareQuotaInvalidBeforeWrite(t *testing.T) {
	for _, tc := range []map[string]any{
		{"submitTimesUserLimit": 8},
		{"submitTimesUserLimitCount": -1},
		{"submitTimesUserLimitCount": 0, "submitTimesUserLimit": 4},
		{"submitTimesUserLimitCount": 2, "authTypeCode": 6},
	} {
		if err := RunAitableFormShareUpdate(&cobra.Command{}, tc, func(map[string]any) error {
			t.Fatal("invalid limit reached remote")
			return nil
		}); apperrors.ExitCode(err) != apperrors.ExitCodeValidation {
			t.Fatalf("input %#v: %v", tc, err)
		}
	}
	request := shareRequest()
	request["submitTimesUserLimitCount"] = 0
	data := validShareState()
	data["submitTimesUserLimitCount"], data["submitTimesUserLimit"] = 0, 4
	if result := AitableFormShareUpdateResult(map[string]any{"data": data}, request); result.Outcome() != output.OutcomePartialFailure {
		t.Fatalf("cleared count with a positive frequency was accepted: %#v", result)
	}
}

func TestCrossPlatformCoverageAitableFormFillingDryRunAndReadError(t *testing.T) {
	base := []string{"form", "field", "list", "--base-id=b", "--table-id=t", "--view-id=v", "--purpose=fill"}
	caller := &aitableTestCaller{dryRun: true}
	if err := runAitableCoverageCommand(t, caller, append(base, "--dry-run")...); err != nil || len(caller.calls) != 0 {
		t.Fatalf("dry run: %v, %#v", err, caller.calls)
	}
	caller = &aitableTestCaller{errors: []error{errors.New("read failed")}}
	if err := runAitableCoverageCommand(t, caller, base...); err == nil || len(caller.calls) != 1 {
		t.Fatalf("read failure: %v, %#v", err, caller.calls)
	}
}

func TestCrossPlatformCoverageAitableFormSubmissionQueryEdges(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("DWS_CONFIG_DIR", dir)
	caller := &aitableTestCaller{dryRun: true}
	envelope, err := keyedFormTestCommand(t, caller, "submission-result", "--dry-run", "--client-token="+formTestKey)
	if err != nil || envelope["data"].(map[string]any)["executed"] != false || len(caller.calls) != 0 {
		t.Fatalf("preview dispatched a query: %v %#v", err, caller.calls)
	}
	caller = &aitableTestCaller{errors: []error{errors.New("read failed")}}
	if _, err := keyedFormTestCommand(t, caller, "submission-result", "--client-token="+formTestKey); err == nil || len(caller.calls) != 1 {
		t.Fatalf("query error: %v %#v", err, caller.calls)
	}
	caller = &aitableTestCaller{}
	if _, err := keyedFormTestCommand(t, caller, "submission-result", "--view-id= ", "--client-token="+formTestKey); apperrors.ExitCode(err) != apperrors.ExitCodeValidation || len(caller.calls) != 0 {
		t.Fatalf("missing form scope queried remote: %v %#v", err, caller.calls)
	}
	caller = &aitableTestCaller{responses: []string{formTestModel}}
	if _, err := keyedFormTestCommand(t, caller, "submit", "--client-token="+formTestKey, `--value={"f":1}`); apperrors.ExitCode(err) != apperrors.ExitCodeValidation || len(caller.calls) != 1 {
		t.Fatalf("unauthenticated journal dispatched a write: %v %#v", err, caller.calls)
	}

	cmd := &cobra.Command{Use: "test"}
	cmd.Flags().String("token", "fixture", "")
	scope := FormSubmissionScope{BaseID: "b", TableID: "t", ViewID: "v", ClientToken: formTestKey}
	path, err := persistFormSubmissionIntent(cmd, scope, "{}")
	if err != nil {
		t.Fatal(err)
	}
	caller = &aitableTestCaller{}
	if _, err := keyedFormTestCommand(t, caller, "submission-result", "--client-token="+formTestKey, "--write-intent="+path); apperrors.ExitCode(err) != apperrors.ExitCodeValidation || len(caller.calls) != 0 {
		t.Fatalf("journal without profile was queried: %v %#v", err, caller.calls)
	}
	if got := formatFormSubmissionQueryCommand([]string{"dws", "--write-intent", "path & more"}, "windows"); got != "dws --write-intent REPLACE_VALUE" {
		t.Fatalf("Windows command included an unsafe value: %s", got)
	}
}

func TestCrossPlatformCoverageAitableFormLegacySubmitDoesNotSendKey(t *testing.T) {
	t.Setenv("DWS_CONFIG_DIR", t.TempDir())
	caller := &aitableTestCaller{responses: []string{`{"status":"success","data":{"rowId":"row"}}`}}
	err := runAitableCoverageCommand(t, caller, "form", "submit", "--base-id=b", "--table-id=t", "--view-id=v",
		`--value={"f":1}`, "--yes")
	if err != nil || len(caller.calls) != 1 || caller.calls[0].tool != "submit_form" || caller.calls[0].args["clientToken"] != nil {
		t.Fatalf("legacy form did not go directly to submit_form: %v %#v", err, caller.calls)
	}
}
