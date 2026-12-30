// Copyright 2026 Alibaba Group
// SPDX-License-Identifier: Apache-2.0
package aitable

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/helpers"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/testseam"
)

func TestCrossPlatformCoverageParityFormFailureBoundaries(t *testing.T) {
	form := upsertByKeyStep{text: `{"forms":[{"viewId":"v","name":"N"}]}`}
	fields := upsertByKeyStep{text: `{"fields":[{"fieldId":"f","fieldName":"F","type":"text"}]}`}
	ack := upsertByKeyStep{text: `{"success":true}`}
	fail := upsertByKeyStep{err: fmt.Errorf("offline")}
	for _, tc := range []struct {
		name, cmd string
		args      []string
		steps     []upsertByKeyStep
	}{
		{"bad-value", "+form-submit", []string{"--view-id", "v", "--value", "{"}, nil},
		{"empty-value", "+form-submit", []string{"--view-id", "v", "--value", "{}"}, nil},
		{"empty-name", "+form-create", []string{"--name", " "}, nil},
		{"directory-unavailable", "+form-get", []string{"--view-id", "v"}, []upsertByKeyStep{fail}},
		{"directory-missing", "+form-get", []string{"--view-id", "v"}, []upsertByKeyStep{{text: `{}`}}},
		{"get-does-not-retry-absent-view", "+form-get", []string{"--view-id", "v"}, []upsertByKeyStep{form, {text: `{"formViews":[]}`}}},
		{"directory-duplicate", "+form-get", []string{"--view-id", "v"}, []upsertByKeyStep{{text: `{"forms":[{"viewId":"v"},{"viewId":"v"}]}`}}},
		{"field-unavailable", "+form-questions-remove", []string{"--view-id", "v", "--field-id", "f"}, []upsertByKeyStep{form, fail}},
		{"field-missing", "+form-questions-remove", []string{"--view-id", "v", "--field-id", "f"}, []upsertByKeyStep{form, {text: `{}`}}},
		{"field-absent", "+form-questions-remove", []string{"--view-id", "v", "--field-id", "f"}, []upsertByKeyStep{form, {text: `{"fields":[]}`}}},
		{"create-failed", "+form-create", []string{"--name", "N"}, []upsertByKeyStep{fail}},
		{"create-no-id", "+form-create", []string{"--name", "N"}, []upsertByKeyStep{ack}},
		{"created-name-wrong", "+form-create", []string{"--name", "Wrong"}, []upsertByKeyStep{{text: `{"viewId":"v"}`}, form}},
		{"post-write-directory-unavailable", "+form-create", []string{"--name", "N"}, []upsertByKeyStep{{text: `{"viewId":"v"}`}, fail}},
		{"visible-unavailable", "+form-get", []string{"--view-id", "v"}, []upsertByKeyStep{form, form, fail}},
		{"visible-missing", "+form-get", []string{"--view-id", "v"}, []upsertByKeyStep{form, form, {text: `{}`}}},
		{"submit-no-id", "+form-submit", []string{"--view-id", "v", "--value", `{"f":"value"}`}, []upsertByKeyStep{form, ack}},
		{"submit-read-failed", "+form-submit", []string{"--view-id", "v", "--value", `{"f":"value"}`}, []upsertByKeyStep{form, {text: `{"rowId":"r"}`}, fail}},
		{"submit-row-absent", "+form-submit", []string{"--view-id", "v", "--value", `{"f":"value"}`}, []upsertByKeyStep{form, {text: `{"rowId":"r"}`}, {text: `{"records":[],"hasMore":false}`}}},
		{"submit-wrong-value", "+form-submit", []string{"--view-id", "v", "--value", `{"f":"value"}`}, []upsertByKeyStep{form, {text: `{"rowId":"r"}`}, {text: `{"records":[{"recordId":"r","cells":{"f":"other"}}],"hasMore":false}`}}},
		{"hidden-question-no-id", "+form-questions-remove", []string{"--view-id", "v", "--field-id", "f"}, []upsertByKeyStep{form, fields, ack, form, {text: `{"fields":[{}]}`}}},
		{"question-still-visible", "+form-questions-remove", []string{"--view-id", "v", "--field-id", "f"}, []upsertByKeyStep{form, fields, ack, form, fields}},
		{"field-was-deleted", "+form-questions-remove", []string{"--view-id", "v", "--field-id", "f"}, []upsertByKeyStep{form, fields, ack, form, {text: `{"fields":[]}`}, {text: `{"fields":[]}`}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := &upsertByKeyCaller{steps: tc.steps}
			out, err := runAITableCompositeCLI(t, c, tc.cmd, append([]string{"--base-id", "b", "--table-id", "t", "--yes"}, tc.args...)...)
			if err == nil || out != "" {
				t.Fatal("false success", out, err)
			}
			if len(c.calls) != len(tc.steps) {
				t.Fatal("wrong dispatch boundary", len(c.calls), len(tc.steps), err)
			}
		})
	}
	c := &upsertByKeyCaller{}
	out, err := runAITableCompositeCLI(t, c, "+form-create", "--base-id", "b", "--table-id", "t", "--name", "N", "--dry-run")
	if err != nil || len(c.calls) != 0 || !strings.Contains(out, `"executed": false`) {
		t.Fatal(out, err)
	}
}

func TestCrossPlatformCoverageParityFormCreateReadback(t *testing.T) {
	created := upsertByKeyStep{text: `{"viewId":"v","url":"form-url"}`}
	empty := upsertByKeyStep{text: `{"formViews":[]}`}
	other := upsertByKeyStep{text: `{"formViews":[{"viewId":"other","name":"N"}]}`}
	found := upsertByKeyStep{text: `{"formViews":[{"viewId":"v","name":"N"}]}`}
	for _, tc := range []struct {
		name      string
		directory []upsertByKeyStep
		waitErr   error
		verified  bool
	}{
		{name: "already visible", directory: []upsertByKeyStep{found}, verified: true},
		{name: "visible on first retry", directory: []upsertByKeyStep{empty, found}, verified: true},
		{name: "same name is not the new view", directory: []upsertByKeyStep{other, empty, found}, verified: true},
		{name: "still absent", directory: []upsertByKeyStep{empty, other, other}},
		{name: "duplicate ID", directory: []upsertByKeyStep{empty, {text: `{"formViews":[{"viewId":"v"},{"viewId":"v"}]}`}}},
		{name: "malformed directory", directory: []upsertByKeyStep{{text: `{"formViews":null}`}}},
		{name: "read failed", directory: []upsertByKeyStep{empty, {err: errors.New("offline")}}},
		{name: "canceled", directory: []upsertByKeyStep{empty}, waitErr: context.Canceled},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var delays []time.Duration
			testseam.Swap(t, &recordReadbackWait, func(_ context.Context, delay time.Duration) error {
				delays = append(delays, delay)
				return tc.waitErr
			})
			steps := append([]upsertByKeyStep{created}, tc.directory...)
			if tc.verified {
				steps = append(steps, upsertByKeyStep{text: `{"fields":[]}`})
			}
			caller := &upsertByKeyCaller{steps: steps}
			out, err := runAITableCompositeCLI(t, caller, "+form-create", "--base-id=b", "--table-id=t", "--name=N", "--yes")
			waits := len(tc.directory) - 1
			if tc.waitErr != nil {
				waits++
			}
			if !slices.Equal(delays, recordUpsertReadbackDelays[:waits]) || len(caller.calls) != len(steps) || caller.calls[0].tool != "create_form_view" {
				t.Fatalf("unexpected waits %v or calls %#v", delays, caller.calls)
			}
			for _, call := range caller.calls[1 : 1+len(tc.directory)] {
				if call.tool != "list_form_views" || !reflect.DeepEqual(call.args, map[string]any{"baseId": "b", "tableId": "t"}) {
					t.Fatalf("expected only directory reads on the original table: %#v", call)
				}
			}
			if tc.verified {
				last := caller.calls[len(caller.calls)-1]
				if err != nil || last.tool != "list_form_fields" || last.args["viewId"] != "v" || navigationFinalResult(t, out)["url"] != "form-url" {
					t.Fatalf("lost created view or receipt: %s %v", out, err)
				}
				return
			}
			var classified *apperrors.Error
			if tc.waitErr != nil && !errors.Is(err, tc.waitErr) {
				t.Fatalf("lost readback cancellation: %v", err)
			}
			if out != "" || !errors.As(err, &classified) || classified.Reason != "aitable_composite_unknown" {
				t.Fatalf("expected an unconfirmed creation: %s %v", out, err)
			}
			receipt := classified.Details["result"].(compositeResult)
			if receipt.Resolved["viewId"] != "v" || receipt.Retryable {
				t.Fatalf("expected known view without replay: %#v", receipt)
			}
		})
	}
}

func TestCrossPlatformCoverageParityFormSubmitLegacyReceipt(t *testing.T) {
	flags := []string{"--base-id=b", "--table-id=t", "--view-id=v", `--value={"f":"value"}`}
	for _, preview := range []bool{false, true} {
		t.Run(fmt.Sprintf("preview=%t", preview), func(t *testing.T) {
			args := append([]string{}, flags...)
			caller := &upsertByKeyCaller{}
			if preview {
				args = append(args, "--dry-run")
			} else {
				args = append(args, "--yes")
				caller.steps = []upsertByKeyStep{
					{text: `{"forms":[{"viewId":"v","name":"N"}]}`},
					{text: `{"rowId":"r","acceptedVersion":8}`},
					{text: `{"records":[{"recordId":"r","cells":{"f":"value"}}],"hasMore":false}`},
				}
			}
			out, err := runAITableCompositeCLI(t, caller, "+form-submit", args...)
			var receipt compositeResult
			if err != nil || json.Unmarshal([]byte(out), &receipt) != nil || receipt.ContractVersion != aitableCompositeContractVersion {
				t.Fatalf("expected legacy form receipt: %s, %v", out, err)
			}
			if preview {
				if receipt.Status != "planned" || receipt.Executed || receipt.Result != nil || len(caller.calls) != 0 {
					t.Fatalf("expected preview without a write: %#v, %#v", receipt, caller.calls)
				}
			} else if receipt.Status != "success" || !receipt.Executed || receipt.Result["recordId"] != "r" ||
				receipt.Verification["status"] != "verified" || len(caller.calls) != 3 ||
				caller.calls[1].tool != "submit_form" || caller.calls[2].tool != "query_records" {
				t.Fatalf("expected verified ordinary receipt: %#v, %#v", receipt, caller.calls)
			}
		})
	}
}

func runOrdinaryFormSubmit(t *testing.T, caller *upsertByKeyCaller, value string) (string, error) {
	t.Helper()
	return runAITableCompositeCLI(t, caller, "+form-submit", "--base-id=b", "--table-id=t", "--view-id=v", "--value="+value, "--yes")
}

func TestCrossPlatformCoverageParityFormFillOnlySubmission(t *testing.T) {
	const denied = `{"status":"error","error":{"code":"BASE_ACCESS_DENIED","type":"AUTH_ERROR","message":"No permission to access this Base"}}`
	const model = `{"status":"success","data":{"baseId":"b","tableId":"t","viewId":"v","fields":[],"docVersion":7,"ruleStatus":"available","capabilities":{"keyedWrite":false,"fillOnly":true}}}`
	const accepted = `{"status":"success","data":{"baseId":"b","tableId":"t","viewId":"v","rowId":"r","acceptedVersion":8}}`
	const forbidden = `{"status":"error","error":{"code":"403","type":"AUTH_ERROR","message":"access denied"}}`
	const record = `{"records":[{"recordId":"r","cells":{"f":"answer"}}],"hasMore":false}`
	for _, tc := range []struct {
		name, want string
		replies    []string
	}{
		{"gray off", "BASE_ACCESS_DENIED", []string{denied, denied}},
		{"no audience", "403", []string{denied, forbidden}},
		{"delegator", "DELEGATOR_ACCESS_DENIED", []string{strings.Replace(denied, "BASE_ACCESS_DENIED", "DELEGATOR_ACCESS_DENIED", 1)}},
		{"permission failure", "BASE_PERMISSION_CHECK_FAILED", []string{strings.Replace(denied, "BASE_ACCESS_DENIED", "BASE_PERMISSION_CHECK_FAILED", 1)}},
		{"generic forbidden", "403", []string{forbidden}},
		{"old model", "BASE_ACCESS_DENIED", []string{denied, strings.Replace(model, `,"fillOnly":true`, "", 1)}},
		{"other form", "invalid", []string{denied, strings.Replace(model, `"v"`, `"other"`, 1)}},
		{"accepted", "unverified", []string{denied, model, accepted, forbidden}},
		{"base denied", "unverified", []string{denied, model, accepted, denied}},
		{"readable", "verified", []string{denied, model, accepted, record}},
		{"mismatch", "unknown", []string{denied, model, accepted, strings.Replace(record, "answer", "other", 1)}},
		{"missing acceptance", "unknown", []string{denied, model, strings.Replace(accepted, `,"acceptedVersion":8`, "", 1), forbidden}},
		{"wrong scope", "unknown", []string{denied, model, strings.Replace(accepted, `"v"`, `"other"`, 1), forbidden}},
		{"query failure", "unknown", []string{denied, model, accepted, strings.Replace(forbidden, "403", "112", 1)}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			caller := &upsertByKeyCaller{}
			for _, reply := range tc.replies {
				caller.steps = append(caller.steps, upsertByKeyStep{text: reply})
			}
			out, err := runOrdinaryFormSubmit(t, caller, `{"f":"answer"}`)
			if len(caller.calls) != len(tc.replies) {
				t.Fatalf("calls=%#v err=%v", caller.calls, err)
			}
			for i, call := range caller.calls {
				if call.tool != []string{"list_form_views", "list_form_fields", "submit_form", "query_records"}[i] {
					t.Fatalf("unexpected steps %#v", caller.calls)
				}
			}
			if len(caller.calls) > 1 && !reflect.DeepEqual(caller.calls[1].args, map[string]any{"baseId": "b", "tableId": "t", "viewId": "v", "purpose": "fill"}) {
				t.Fatalf("wrong preflight: %#v", caller.calls[1])
			}
			switch tc.want {
			case "verified", "unverified":
				var receipt compositeResult
				if err != nil || json.Unmarshal([]byte(out), &receipt) != nil || receipt.Status != "success" || receipt.Result["recordId"] != "r" ||
					receipt.Verification["status"] != tc.want || receipt.Retryable || receipt.CompletedCount != 1 ||
					(tc.want == "unverified" && (receipt.Result["record"] != nil || len(receipt.Warnings) == 0)) {
					t.Fatalf("unexpected receipt: %s %v", out, err)
				}
			case "unknown", "invalid":
				var failure *apperrors.Error
				want := map[string]string{"unknown": "aitable_composite_unknown", "invalid": "form_fill_model_unavailable"}[tc.want]
				if out != "" || !errors.As(err, &failure) || failure.Reason != want {
					t.Fatalf("unexpected failure %s %v", out, err)
				}
			default:
				var rejection *helpers.CLIError
				if out != "" || !errors.As(err, &rejection) || rejection.ServerCode != tc.want {
					t.Fatalf("expected rejection %s, got %s %v", tc.want, out, err)
				}
			}
		})
	}
}

type formReadbackCase struct {
	receipt  string // Optional extra fields on the accepted row receipt.
	reads    []upsertByKeyStep
	fields   string
	waitErr  error
	verified bool
}

func formRowReads(cells string, delayed bool) []upsertByKeyStep {
	var reads []upsertByKeyStep
	if delayed {
		reads = append(reads, upsertByKeyStep{text: `{"records":[]}`})
	}
	return append(reads, upsertByKeyStep{text: `{"records":[{"recordId":"r","cells":` + cells + `}]}`})
}

// Every accepted submission has one write, bounded exact-ID reads and the same legacy receipt.
func checkFormReadback(t *testing.T, value string, want formReadbackCase) {
	t.Helper()
	caller := &upsertByKeyCaller{steps: []upsertByKeyStep{
		{text: `{"formViews":[{"viewId":"v","viewName":"Form"}]}`},
		{text: `{"status":"success","data":{"baseId":"b","tableId":"t","viewId":"v","rowId":"r"` + want.receipt + `}}`},
	}}
	caller.steps = append(caller.steps, want.reads...)
	if want.fields != "" {
		caller.steps = append(caller.steps, upsertByKeyStep{text: want.fields})
	}
	var delays []time.Duration
	testseam.Swap(t, &recordReadbackWait, func(_ context.Context, delay time.Duration) error {
		delays = append(delays, delay)
		return want.waitErr
	})
	out, err := runOrdinaryFormSubmit(t, caller, value)
	waits := len(want.reads) - 1
	if want.waitErr != nil {
		waits++ // Cancellation consumes the wait but prevents the next read.
	}
	calls := caller.calls
	if len(calls) != len(caller.steps) || calls[0].tool != "list_form_views" || calls[1].tool != "submit_form" ||
		calls[1].args["value"] != value || !slices.Equal(delays, recordUpsertReadbackDelays[:waits]) ||
		(want.fields != "" && calls[len(calls)-1].tool != "get_fields") {
		t.Fatalf("expected one unchanged submit and bounded reads: %#v, delays %v", calls, delays)
	}
	for _, call := range calls[2 : 2+len(want.reads)] {
		if call.tool != "query_records" || !reflect.DeepEqual(call.args["recordIds"], []string{"r"}) {
			t.Fatalf("readback must query only the accepted row: %#v", call)
		}
	}
	if want.verified {
		var receipt compositeResult
		if err != nil || json.Unmarshal([]byte(out), &receipt) != nil || receipt.ContractVersion != aitableCompositeContractVersion ||
			receipt.Status != "success" || receipt.Result["recordId"] != "r" || receipt.Verification["status"] != "verified" {
			t.Fatalf("expected verified legacy receipt: %s %v", out, err)
		}
		return
	}
	var failure *apperrors.Error
	if out != "" || !errors.As(err, &failure) || failure.Reason != "aitable_composite_unknown" {
		t.Fatalf("expected an unconfirmed submission: %s %v", out, err)
	}
	receipt, ok := failure.Details["result"].(compositeResult)
	if !ok || receipt.Status != "unknown" || receipt.Resolved["recordId"] != "r" || receipt.Retryable {
		t.Fatalf("expected known row without replay: %#v", failure.Details)
	}
}

func TestCrossPlatformCoverageParityFormSubmitOmittedAnswers(t *testing.T) {
	const value = `{"empty":{"markdown":""},"hidden":{"markdown":"ignored"},"title":"written"}`
	for _, tc := range []struct {
		name     string
		receipt  string
		cells    string
		verified bool
	}{
		{"confirmed hidden and empty", `,"omittedFieldIds":["hidden","empty"]`, `{"title":"written","empty":null}`, true},
		{"no omission proof", "", `{"title":"written"}`, false},
		{"unrequested field", `,"omittedFieldIds":["other"]`, `{"title":"written"}`, false},
		{"omitted answer unexpectedly present", `,"omittedFieldIds":["hidden","empty"]`, `{"title":"written","hidden":{"markdown":"ignored"}}`, false},
		{"other answer changed", `,"omittedFieldIds":["hidden","empty"]`, `{"title":"changed"}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := formReadbackCase{receipt: tc.receipt, reads: formRowReads(tc.cells, false), verified: tc.verified}
			if tc.receipt == "" {
				c.fields = `{"fields":[{"fieldId":"title","type":"text"},{"fieldId":"hidden","type":"richText"},{"fieldId":"empty","type":"richText"}]}`
			}
			checkFormReadback(t, value, c)
		})
	}
}

func TestCrossPlatformCoverageParityFormSubmitNullRichTextReadback(t *testing.T) {
	const richText = `{"fields":[{"fieldId":"notes","fieldName":"Notes","type":"richText"},{"fieldId":"title","fieldName":"Title","type":"text"}]}`
	for _, tc := range []struct {
		name, selector, cells, fields string
		verified, delayed             bool
	}{
		{"missing rich text by ID after empty first read", "notes", `{"title":"written"}`, richText, true, true},
		{"missing rich text by name", "Notes", `{"title":"written"}`, richText, true, false},
		{"explicit null readback", "notes", `{"title":"written","notes":null}`, "", true, false},
		{"nonempty rich text readback", "notes", `{"title":"written","notes":{"markdown":"Other"}}`, "", false, false},
		{"missing non-rich text field", "notes", `{"title":"written"}`, `{"fields":[{"fieldId":"notes","fieldName":"Notes","type":"number"}]}`, false, false},
		{"unknown field", "unknown", `{"title":"written"}`, richText, false, false},
		{"different ordinary answer", "notes", `{"title":"changed"}`, richText, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			value := mustJSON(t, map[string]any{tc.selector: nil, "title": "written"})
			checkFormReadback(t, value, formReadbackCase{
				reads: formRowReads(tc.cells, tc.delayed), fields: tc.fields, verified: tc.verified,
			})
		})
	}
}

func TestCrossPlatformCoverageParityFormOmissionProofShape(t *testing.T) {
	for _, tc := range []struct {
		name      string
		omitted   any
		view      string
		cells     any
		wantError string
	}{
		{name: "empty omission list", omitted: []any{}, view: "v", cells: map[string]any{"f": "answer"}},
		{name: "not an array", omitted: "f", view: "v", wantError: "invalid omittedFieldIds"},
		{name: "wrong view", omitted: []any{"f"}, view: "other", wantError: "does not match"},
		{name: "missing cells", omitted: []any{"f"}, view: "v", wantError: "missing cells"},
		{name: "blank field ID", omitted: []any{""}, view: "v", cells: map[string]any{}, wantError: "invalid omittedFieldIds"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			receipt := map[string]any{"baseId": "b", "tableId": "t", "viewId": tc.view, "rowId": "r", "omittedFieldIds": tc.omitted}
			scope := map[string]any{"baseId": "b", "tableId": "t", "viewId": "v"}
			record := map[string]any{"recordId": "r", "cells": tc.cells}
			submitted := map[string]any{"f": "answer"}
			err := verifyFormOmittedAnswers(receipt, scope, record, submitted)
			if tc.wantError == "" {
				if err != nil || submitted["f"] != "answer" {
					t.Fatalf("empty omission proof changed an answer: %v %#v", err, submitted)
				}
			} else if err == nil || !strings.Contains(err.Error(), tc.wantError) {
				t.Fatalf("expected %q, got %v", tc.wantError, err)
			}
		})
	}
}

func TestCrossPlatformCoverageParityFormSubmitUnknownErrorsStayUnconfirmed(t *testing.T) {
	for _, tc := range []struct {
		name   string
		submit upsertByKeyStep
	}{
		{name: "transport", submit: upsertByKeyStep{err: errors.New("connection closed")}},
		{name: "unknown server code", submit: upsertByKeyStep{text: `{"status":"error","error":{"code":"112","message":"internal error"}}`}},
		{name: "submit exception", submit: upsertByKeyStep{text: `{"status":"error","error":{"code":"SUBMIT_FORM_ERROR","message":"Submission failed"}}`}},
		{name: "dependency", submit: upsertByKeyStep{text: `{"status":"error","error":{"code":"402","message":"dependency unavailable"}}`}},
		{name: "period without proof", submit: upsertByKeyStep{text: `{"status":"error","error":{"code":"2006","message":"dependency unavailable"}}`}},
		{name: "wrong stage", submit: upsertByKeyStep{text: `{"status":"error","error":{"code":"402","message":"dependency unavailable","details":{"stage":"commit","operationExecuted":false}}}`}},
		{name: "string is not proof", submit: upsertByKeyStep{text: `{"status":"error","error":{"code":"402","message":"dependency unavailable","details":{"stage":"form_preflight","operationExecuted":"false"}}}`}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			caller := &upsertByKeyCaller{steps: []upsertByKeyStep{
				{text: `{"forms":[{"viewId":"v","name":"Form"}]}`},
				tc.submit,
			}}
			out, err := runOrdinaryFormSubmit(t, caller, `{"f":"answer"}`)
			var classified *apperrors.Error
			if out != "" || !errors.As(err, &classified) || classified.Reason != "aitable_composite_unknown" ||
				len(caller.calls) != 2 || caller.calls[1].tool != "submit_form" {
				t.Fatalf("ambiguous failure cannot be replayed or treated as a definite rejection: %s %v %#v", out, err, caller.calls)
			}
		})
	}
}

func TestCrossPlatformCoverageParityFormHideKeepsLegacyRefusal(t *testing.T) {
	caller := &upsertByKeyCaller{steps: []upsertByKeyStep{
		{text: `{"status":"error","error":{"code":"600","message":"Cannot hide this field"}}`},
	}}
	out, err := runAITableCompositeCLI(t, caller, "+form-field-hide", "--base-id=b", "--table-id=t",
		"--view-id=v", "--field-id=f", "--hidden=true", "--yes")
	var diagnostic interface{ LegacyServerErrorCode() string }
	if out != "" || !errors.As(err, &diagnostic) || diagnostic.LegacyServerErrorCode() != "600" ||
		len(caller.calls) != 1 || caller.calls[0].tool != "update_form_field_hidden" {
		t.Fatalf("unexpected hide refusal: %q, %v, %#v", out, err, caller.calls)
	}
}

func TestCrossPlatformCoverageParityFormSubmitKeepsDefiniteRejection(t *testing.T) {
	for _, code := range []string{"600", "1003", "1006", "1007", "402", "2006",
		"INVALID_SUBMIT_FORM_VALUE", "SHARE_FORM_NOT_ENABLED", "SUBMIT_FORM_SCHEMA_UNAVAILABLE"} {
		t.Run(code, func(t *testing.T) {
			details := ""
			if code == "402" || code == "2006" {
				details = `,"details":{"stage":"form_preflight","operationExecuted":false}`
			}
			caller := &upsertByKeyCaller{steps: []upsertByKeyStep{
				{text: `{"forms":[{"viewId":"v","name":"Form"}]}`},
				{text: `{"status":"error","success":true,"error":{"code":"` + code + `","retryable":false,"message":"Form rejected before write"` + details + `}}`},
			}}
			out, err := runOrdinaryFormSubmit(t, caller, `{"f":"value"}`)
			rejected, ok := err.(*helpers.CLIError)
			if out != "" || !ok || rejected.Code != helpers.CodeMCPToolError || rejected.ServerCode != code {
				t.Fatalf("expected the upstream rejection: %s %v", out, err)
			}
			if len(caller.calls) != 2 || caller.calls[1].tool != "submit_form" {
				t.Fatalf("rejected submit must not read or replay: %#v", caller.calls)
			}
		})
	}
}

func TestCrossPlatformCoverageParityFormSubmitReadsAcceptedPlainRowAgain(t *testing.T) {
	checkFormReadback(t, `{"title":"period answer"}`, formReadbackCase{
		receipt: `,"acceptedVersion":8`, verified: true,
		reads: []upsertByKeyStep{
			{text: `{"status":"success","data":{"records":[]}}`},
			{text: `{"status":"success","data":{"records":[{"recordId":"r","cells":{"title":"period answer"}}]}}`},
		},
	})
}

func TestCrossPlatformCoverageParityFormSubmitReadbackAfterOmission(t *testing.T) {
	value := mustJSON(t, map[string]any{"title": "written", "empty": map[string]string{"markdown": " \t\u00a0"}})
	missing := upsertByKeyStep{text: `{"records":[],"hasMore":false}`}
	matching := upsertByKeyStep{text: `{"records":[{"recordId":"r","cells":{"title":"written"}}]}`}
	mismatch := upsertByKeyStep{text: `{"records":[{"recordId":"r","cells":{"title":"written","empty":{"markdown":"different"}}}]}`}
	for _, tc := range []struct {
		name     string
		reads    []upsertByKeyStep
		waitErr  error
		verified bool
	}{
		{name: "row becomes visible", reads: []upsertByKeyStep{missing, matching}, verified: true},
		{name: "row stays missing", reads: []upsertByKeyStep{missing, missing, missing}},
		{name: "visible answer differs", reads: []upsertByKeyStep{missing, mismatch}},
		{name: "read error", reads: []upsertByKeyStep{{err: errors.New("query failed")}}},
		{name: "wait canceled", reads: []upsertByKeyStep{missing}, waitErr: context.Canceled},
	} {
		t.Run(tc.name, func(t *testing.T) {
			checkFormReadback(t, value, formReadbackCase{
				receipt: `,"omittedFieldIds":["empty"]`, reads: tc.reads, waitErr: tc.waitErr, verified: tc.verified,
			})
		})
	}
}

func TestCrossPlatformCoverageParityFormSubmitMarkdownListReadback(t *testing.T) {
	// Use the observed preprod Markdown and receipt shapes with synthetic IDs.
	const submitted = "**预发 Markdown 1211**\n\n- 按行 ID 回读"
	const canonical = "**预发 Markdown 1211**\n\n* 按行 ID 回读\n"
	const submittedList = "- 第一项\n- 第二项"
	const canonicalList = "* 第一项\n* 第二项\n"
	for _, tc := range []struct {
		name, submitted, readback string
		delayed, legacy, verified bool
	}{
		{name: "preprod canonical list marker", submitted: submitted, readback: canonical, verified: true},
		{name: "different list text", submitted: submitted, readback: "**预发 Markdown 1211**\n\n* 其他内容\n"},
		{name: "two-item list not yet visible", submitted: submittedList, readback: canonicalList, delayed: true, verified: true},
		{name: "legacy receipt without accepted version", submitted: submittedList, readback: canonicalList, delayed: true, legacy: true, verified: true},
		{name: "delayed list content differs", submitted: submittedList, readback: "* 第一项\n* 其他内容\n", delayed: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			answer := func(text string) string {
				return mustJSON(t, map[string]any{"notes": map[string]string{"markdown": text}})
			}
			c := formReadbackCase{reads: formRowReads(answer(tc.readback), tc.delayed), verified: tc.verified}
			if !tc.legacy {
				c.receipt = `,"acceptedVersion":5,"validationVersion":4`
			}
			if !tc.verified {
				c.fields = `{"fields":[{"fieldId":"notes","fieldName":"内容","type":"richText"}]}`
			}
			checkFormReadback(t, answer(tc.submitted), c)
		})
	}
}

func TestCrossPlatformCoverageParityFormMarkdownReadbackComparison(t *testing.T) {
	markdown := func(value string) map[string]any { return map[string]any{"markdown": value} }
	for _, tc := range []struct {
		name      string
		got, want any
		fieldType string
		match     bool
	}{
		{name: "single terminal LF", got: markdown("**answer**\n"), want: markdown("**answer**"), match: true},
		{name: "confirmed rich text", got: markdown("**answer**\n"), want: markdown("**answer**"), fieldType: "richText", match: true},
		{name: "already exact", got: markdown("**answer**\n"), want: markdown("**answer**\n"), match: true},
		{name: "list markers without an added LF", got: markdown("* a\n* b"), want: markdown("- a\n- b"), match: true},
		{name: "plus list markers", got: markdown("* a\n* b\n"), want: markdown("+ a\n+ b"), match: true},
		{name: "equivalent bold markers", got: markdown("**answer**\n"), want: markdown("__answer__"), match: true},
		{name: "equivalent emphasis markers", got: markdown("*answer*\n"), want: markdown("_answer_"), match: true},
		{name: "equivalent heading markers", got: markdown("# Heading\n"), want: markdown("Heading\n======="), match: true},
		{name: "changed heading level", got: markdown("## Heading\n"), want: markdown("Heading\n=======")},
		{name: "changed literal emphasis marker", got: markdown("`*`\n"), want: markdown("`_`")},
		{name: "ordered closing parenthesis marker", got: markdown("1. a\n2. b\n"), want: markdown("1) a\n2) b"), match: true},
		{name: "ordered marker inside code", got: markdown("    1. a\n"), want: markdown("    1) a")},
		{name: "changed ordered list start", got: markdown("1. a\n2. b\n"), want: markdown("3. a\n4. b")},
		{name: "nested list markers", got: markdown("* a\n  * b\n"), want: markdown("- a\n  - b"), match: true},
		{name: "list in a quote", got: markdown("> * a\n"), want: markdown("> - a"), match: true},
		{name: "list structure merged", got: markdown("* a\n* b\n"), want: markdown("- a\n* b")},
		{name: "thematic break", got: markdown("* * *\n"), want: markdown("- - -")},
		{name: "marked list in indented code", got: markdown("    * a\n"), want: markdown("    - a")},
		{name: "marked list in fenced code", got: markdown("```\n* a\n```\n"), want: markdown("```\n- a\n```")},
		{name: "marked list in raw HTML", got: markdown("<pre>\n* a\n</pre>\n"), want: markdown("<pre>\n- a\n</pre>")},
		{name: "marked list in a link destination", got: markdown("* [a](https://example.invalid/*b)\n"), want: markdown("- [a](https://example.invalid/-b)")},
		{name: "another LF", got: markdown("**answer**\n\n"), want: markdown("**answer**\n")},
		{name: "changed sentence", got: markdown("**other**\n"), want: markdown("**answer**")},
		{name: "changed line break", got: markdown("a\nb\n"), want: markdown("ab")},
		{name: "changed spacing", got: markdown("**answer** \n"), want: markdown("**answer**")},
		{name: "plain text", got: "answer\n", want: "answer"},
		{name: "blank markdown", got: markdown(" \n"), want: markdown(" ")},
		{name: "explicit other type", got: markdown("**answer**\n"), want: markdown("**answer**"), fieldType: "text"},
		{name: "extra property", got: map[string]any{"markdown": "**answer**\n", "kind": "other"}, want: markdown("**answer**")},
		{name: "non-string markdown", got: markdown("1\n"), want: map[string]any{"markdown": 1}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if formCellValueEqual(tc.got, tc.want, tc.fieldType) != tc.match {
				t.Fatalf("unexpected Markdown match for %#v and %#v", tc.got, tc.want)
			}
		})
	}
	if recordCellValueEqual(markdown("**answer**\n"), markdown("**answer**"), "richText") {
		t.Fatal("form newline compatibility leaked into ordinary record verification")
	}
	if recordCellValueEqual(markdown("* a\n"), markdown("- a"), "richText") {
		t.Fatal("form list compatibility leaked into ordinary record verification")
	}
}

func TestCrossPlatformCoverageParityFormOriginalKeyAndFillingPurpose(t *testing.T) {
	setupRecordWriteTestProfile(t)
	const key = "form-key-00000001"
	const model = `{"status":"success","data":{"baseId":"b","tableId":"t","viewId":"v","docVersion":7,"ruleStatus":"unknown","fields":[],"capabilities":{"keyedWrite":true}}}`
	common := []string{"--base-id", "b", "--table-id", "t", "--view-id", "v"}
	caller := &upsertByKeyCaller{steps: []upsertByKeyStep{{text: model}, {err: fmt.Errorf("reply lost")}}}
	args := append(append([]string{}, common...), "--client-token", key, "--value", `{"f":1}`, "--yes")
	out, err := runAITableCompositeCLI(t, caller, "+form-submit", args...)
	if err != nil || len(caller.calls) != 2 || caller.calls[0].tool != "list_form_fields" ||
		caller.calls[0].args["purpose"] != "fill" || caller.calls[1].tool != "submit_form" ||
		!strings.Contains(out, `"outcome": "pending"`) || !strings.Contains(out, "form submission-result") {
		t.Fatalf("wrong keyed submission steps: %v %#v %s", err, caller.calls, out)
	}

	fields := &upsertByKeyCaller{steps: []upsertByKeyStep{{text: model}}}
	out, err = runAITableCompositeCLI(t, fields, "+form-field-list", append(common, "--purpose", "fill")...)
	if err != nil || len(fields.calls) != 1 || fields.calls[0].args["purpose"] != "fill" || !strings.Contains(out, "keyedWrite") {
		t.Fatalf("wrong filling model: %v %#v %s", err, fields.calls, out)
	}
	legacy := &upsertByKeyCaller{steps: []upsertByKeyStep{{text: `{"fields":[{"fieldId":"f"}]}`}}}
	if _, err := runAITableCompositeCLI(t, legacy, "+form-field-list", common...); err != nil || len(legacy.calls) != 1 ||
		legacy.calls[0].tool != "list_form_fields" || legacy.calls[0].args["purpose"] != nil {
		t.Fatalf("management field list used a filling-model request: %v %#v", err, legacy.calls)
	}
	invalid := &upsertByKeyCaller{}
	if _, err := runAITableCompositeCLI(t, invalid, "+form-field-list", append(common, "--purpose", "other")...); err == nil || len(invalid.calls) != 0 {
		t.Fatalf("unknown purpose dispatched: %v %#v", err, invalid.calls)
	}
}

func TestCrossPlatformCoverageFormQuestionCreatePreservesBatchFailures(t *testing.T) {
	initial := upsertByKeyStep{text: `{"fields":[]}`}
	flags := []string{"--base-id", "b", "--table-id", "t", "--fields", `[{"fieldName":"A","type":"text"},{"fieldName":"B","type":"text"}]`, "--yes"}
	for _, tc := range []struct {
		state, body string
	}{
		{"failed", `{"status":"success","data":{"batchStatus":"failed","results":[{"fieldName":"A","success":false,"errorCode":"601"},{"fieldName":"B","success":false,"errorCode":"601"}]}}`},
		{"partial_success", `{"status":"success","data":{"batchStatus":"partial","results":[{"fieldName":"A","fieldId":"fa","success":true},{"fieldName":"B","success":false}]}}`},
	} {
		t.Run(tc.state, func(t *testing.T) {
			caller := &upsertByKeyCaller{steps: []upsertByKeyStep{initial, {text: tc.body}}}
			_, err := runAITableCompositeCLI(t, caller, "+field-create", flags...)
			var classified *apperrors.Error
			if !errors.As(err, &classified) || len(caller.calls) != 2 ||
				classified.Details["result"].(compositeResult).Status != tc.state {
				t.Fatalf("lost failed batch state: %v %#v", err, caller.calls)
			}
		})
	}
}
