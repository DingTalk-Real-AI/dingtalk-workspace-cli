// Copyright 2026 Alibaba Group
// SPDX-License-Identifier: Apache-2.0

package aitable

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/helpers"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/shortcut"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/pkg/edition"
	"github.com/spf13/cobra"
)

type upsertByKeyStep struct {
	text string
	err  error
}

type upsertByKeyCaller struct {
	steps        []upsertByKeyStep
	calls        []aitableURLCall
	dryRun       bool
	callFn       func(index int, product, tool string, args map[string]any) (string, error)
	capabilityFn func(context.Context, string, string) (bool, error)
}

func (c *upsertByKeyCaller) CallTool(_ context.Context, product, tool string, args map[string]any) (*edition.ToolResult, error) {
	return c.call(product, tool, args)
}

func (c *upsertByKeyCaller) CallReadTool(_ context.Context, product, tool string, args map[string]any) (*edition.ToolResult, error) {
	return c.call(product, tool, args)
}

func (c *upsertByKeyCaller) call(product, tool string, args map[string]any) (*edition.ToolResult, error) {
	cloned := make(map[string]any, len(args))
	for key, value := range args {
		cloned[key] = value
	}
	c.calls = append(c.calls, aitableURLCall{product: product, tool: tool, args: cloned})
	index := len(c.calls) - 1
	if c.callFn != nil {
		text, err := c.callFn(index, product, tool, args)
		if err != nil {
			return nil, err
		}
		return urlResult(text), nil
	}
	if index >= len(c.steps) {
		return nil, errors.New("unexpected upsert-by-key call")
	}
	step := c.steps[index]
	if step.err != nil {
		return nil, step.err
	}
	return urlResult(step.text), nil
}

func (*upsertByKeyCaller) Format() string { return "json" }
func (c *upsertByKeyCaller) DryRun() bool { return c.dryRun }
func (*upsertByKeyCaller) Fields() string { return "" }
func (*upsertByKeyCaller) JQ() string     { return "" }

func runUpsertByKeyCLI(t *testing.T, caller *upsertByKeyCaller, extra ...string) (string, error) {
	t.Helper()
	helpers.InitDepsForTest(t, caller)
	root := &cobra.Command{Use: "dws", SilenceErrors: true, SilenceUsage: true}
	root.PersistentFlags().Bool("yes", false, "")
	root.PersistentFlags().Bool("dry-run", false, "")
	root.PersistentFlags().String("format", "json", "")
	root.AddCommand(shortcut.Commands()...)
	stdout := &bytes.Buffer{}
	root.SetOut(stdout)
	root.SetErr(&bytes.Buffer{})
	args := []string{
		"aitable", "+record-upsert-by-key",
		"--base-id", "base", "--table-id", "table",
		"--key-field-id", "fldKey", "--key-value", "TASK-1",
		"--cells", `{"fldStatus":"进行中"}`,
		"--yes",
	}
	args = append(args, extra...)
	root.SetArgs(args)
	err := corecmd.ExecuteForTest(root)
	return stdout.String(), err
}

func TestCrossPlatformCoverageRecordUpsertByKeyCreateE2E(t *testing.T) {
	caller := &upsertByKeyCaller{steps: []upsertByKeyStep{
		{text: `{"data":{"records":[]}}`},
		{text: `{"data":{"records":[{"recordId":"r1"}]}}`},
		{text: `{"data":{"records":[{"recordId":"r1","cells":{"fldKey":"TASK-1","fldStatus":"进行中"}}]}}`},
	}}
	out, err := runUpsertByKeyCLI(t, caller)
	if err != nil {
		t.Fatalf("create upsert error = %v", err)
	}
	for _, want := range []string{`"status": "success"`, `"action": "create"`, `"recordId": "r1"`, `"status": "verified"`} {
		if !bytes.Contains([]byte(out), []byte(want)) {
			t.Fatalf("create output missing %s:\n%s", want, out)
		}
	}
	if len(caller.calls) != 3 || caller.calls[1].tool != "create_records" || caller.calls[2].tool != "query_records" {
		t.Fatalf("create call flow = %#v", caller.calls)
	}
}

func TestCrossPlatformCoverageRecordUpsertByKeyUpdateE2E(t *testing.T) {
	caller := &upsertByKeyCaller{steps: []upsertByKeyStep{
		{text: `{"records":[{"recordId":"r1","cells":{"fldKey":"TASK-1","fldStatus":"旧"}}]}`},
		{text: `{"updatedRecords":[{"recordId":"r1"}]}`},
		{text: `{"records":[{"recordId":"r1","cells":{"fldKey":"TASK-1","fldStatus":"进行中"}}]}`},
	}}
	out, err := runUpsertByKeyCLI(t, caller)
	if err != nil || !bytes.Contains([]byte(out), []byte(`"action": "update"`)) {
		t.Fatalf("update upsert = output:%q err:%v", out, err)
	}
	if caller.calls[1].tool != "update_records" {
		t.Fatalf("update tool = %s", caller.calls[1].tool)
	}
}

func TestCrossPlatformCoverageRecordUpsertByKeySkipsNullOnlyUpdateE2E(t *testing.T) {
	caller := &upsertByKeyCaller{steps: []upsertByKeyStep{
		{text: `{"records":[{"recordId":"r1","cells":{"fldKey":"TASK-1","fldText":"旧"}}]}`},
	}}
	out, err := runUpsertByKeyCLI(t, caller, "--cells", `{"fldText":null}`)
	if err != nil || len(caller.calls) != 1 || !strings.Contains(out, `"action": "unchanged"`) {
		t.Fatalf("null-only upsert = output:%q err:%v calls:%#v", out, err, caller.calls)
	}
}

func TestCrossPlatformCoverageRecordUpsertByKeyLoadsTypesOnlyForSelectProjectionE2E(t *testing.T) {
	caller := &upsertByKeyCaller{steps: []upsertByKeyStep{
		{text: `{"records":[]}`},
		{text: `{"createdRecords":[{"recordId":"r1"}]}`},
		{text: `{"records":[{"recordId":"r1","cells":{"fldKey":"TASK-1","fldStatus":{"id":"opt-1","name":"进行中"}}}]}`},
		{text: `{"fields":[{"fieldId":"fldKey","type":"text"},{"fieldId":"fldStatus","type":"singleSelect"}]}`},
	}}
	out, err := runUpsertByKeyCLI(t, caller)
	if err != nil || !bytes.Contains([]byte(out), []byte(`"status": "verified"`)) {
		t.Fatalf("select projection upsert = output:%q err:%v", out, err)
	}
	if len(caller.calls) != 4 || caller.calls[3].tool != "get_fields" {
		t.Fatalf("select projection call flow = %#v", caller.calls)
	}
}

func TestCrossPlatformCoverageRecordUpsertByKeyVerifiesOmittedEmptyMultiSelectE2E(t *testing.T) {
	caller := &upsertByKeyCaller{steps: []upsertByKeyStep{
		{text: `{"records":[]}`},
		{text: `{"createdRecords":[{"recordId":"r1"}]}`},
		{text: `{"records":[{"recordId":"r1","cells":{"fldKey":"TASK-1"}}]}`},
		{text: `{"fields":[{"fieldId":"fldKey","type":"text"},{"fieldId":"fldTags","type":"multipleSelect"}]}`},
	}}
	out, err := runUpsertByKeyCLI(t, caller, "--cells", `{"fldTags":[]}`)
	if err != nil || !bytes.Contains([]byte(out), []byte(`"status": "verified"`)) {
		t.Fatalf("empty multi-select upsert = output:%q err:%v", out, err)
	}
	if len(caller.calls) != 4 || caller.calls[3].tool != "get_fields" {
		t.Fatalf("empty multi-select call flow = %#v", caller.calls)
	}
}

func TestCrossPlatformCoverageRecordUpsertByKeyAmbiguousStopsBeforeWriteE2E(t *testing.T) {
	caller := &upsertByKeyCaller{steps: []upsertByKeyStep{{text: `{"records":[
		{"recordId":"r1","cells":{"fldKey":"TASK-1"}},
		{"recordId":"r2","cells":{"fldKey":"TASK-1"}}
	]}`}}}
	out, err := runUpsertByKeyCLI(t, caller)
	if err == nil || out != "" || len(caller.calls) != 1 {
		t.Fatalf("ambiguous upsert = output:%q err:%v calls:%#v", out, err, caller.calls)
	}
	var typed *apperrors.Error
	if !errors.As(err, &typed) || typed.Reason != "target_ambiguous" || typed.ExecutionStarted == nil || *typed.ExecutionStarted {
		t.Fatalf("ambiguous error = %#v", err)
	}
}

func TestCrossPlatformCoverageRecordUpsertByKeyStopsOnNonResumableCursorE2E(t *testing.T) {
	caller := &upsertByKeyCaller{steps: []upsertByKeyStep{
		{text: `{"data":{"records":[]},"nextCursor":"error-v1:NON_RESUMABLE_ERROR_CURSOR"}`},
	}}
	out, err := runUpsertByKeyCLI(t, caller)
	if err == nil || out != "" || len(caller.calls) != 1 {
		t.Fatalf("guard-cursor upsert = output:%q err:%v calls:%#v", out, err, caller.calls)
	}
	var typed *apperrors.Error
	if !errors.As(err, &typed) || typed.Reason != "pagination_non_resumable_error" || typed.Retryable {
		t.Fatalf("guard-cursor error = %#v", err)
	}
	if typed.ExecutionStarted == nil || *typed.ExecutionStarted {
		t.Fatalf("guard-cursor preflight must report no write started: %#v", typed.ExecutionStarted)
	}
}

func TestCrossPlatformCoverageQueryAllRecordsDiscardsPartialOnNonResumableCursorE2E(t *testing.T) {
	caller := &upsertByKeyCaller{steps: []upsertByKeyStep{
		{text: `{"data":{"records":[{"recordId":"r1"}]},"nextCursor":"error-v1:NON_RESUMABLE_ERROR_CURSOR"}`},
	}}
	helpers.InitDepsForTest(t, caller)
	rt := shortcut.RuntimeContextForTest(&cobra.Command{Use: "query"}, RecordQuery)
	rows, err := queryAllRecords(rt, map[string]any{"baseId": "b", "tableId": "t"}, 100)
	if err == nil || len(rows) != 0 {
		t.Fatalf("queryAllRecords guard = rows:%#v err:%v", rows, err)
	}
	var typed *apperrors.Error
	if !errors.As(err, &typed) || typed.Reason != "pagination_non_resumable_error" || typed.Retryable {
		t.Fatalf("queryAllRecords guard error = %#v", err)
	}
}

func TestCrossPlatformCoverageQueryRecordWindowStopsOnNonResumableCursorE2E(t *testing.T) {
	caller := &upsertByKeyCaller{steps: []upsertByKeyStep{
		{text: `{"data":{"records":[{"recordId":"r1"}]},"cursor":"error-v1:NON_RESUMABLE_ERROR_CURSOR"}`},
	}}
	helpers.InitDepsForTest(t, caller)
	rt := shortcut.RuntimeContextForTest(&cobra.Command{Use: "query"}, RecordQuery)
	window, err := queryRecordWindow(rt, map[string]any{"baseId": "b", "tableId": "t"}, 100)
	if err == nil || len(window.Records) != 0 || window.Pages != 0 {
		t.Fatalf("queryRecordWindow guard = window:%#v err:%v", window, err)
	}
	var typed *apperrors.Error
	if !errors.As(err, &typed) || typed.Reason != "pagination_non_resumable_error" || typed.Retryable {
		t.Fatalf("queryRecordWindow guard error = %#v", err)
	}
}

// emptyEnvelopeGuardCursor 是本次收口的关键波形：无 records 集合、成功空信封，却在顶层夹带保护游标。
// 收口前 explicitEmptyRecordQuery 会把它当成干净终页而绕过守卫；收口后三条读取路径必须一律失败。
const emptyEnvelopeGuardCursor = `{"success":true,"status":"success","data":{},"nextCursor":"error-v1:NON_RESUMABLE_ERROR_CURSOR"}`

func TestCrossPlatformCoverageQueryAllRecordsGuardBeatsEmptyEnvelopeE2E(t *testing.T) {
	caller := &upsertByKeyCaller{steps: []upsertByKeyStep{{text: emptyEnvelopeGuardCursor}}}
	helpers.InitDepsForTest(t, caller)
	rt := shortcut.RuntimeContextForTest(&cobra.Command{Use: "query"}, RecordQuery)
	rows, err := queryAllRecords(rt, map[string]any{"baseId": "b", "tableId": "t"}, 100)
	if err == nil || len(rows) != 0 {
		t.Fatalf("queryAllRecords empty-envelope guard = rows:%#v err:%v", rows, err)
	}
	var typed *apperrors.Error
	if !errors.As(err, &typed) || typed.Reason != "pagination_non_resumable_error" || typed.Retryable {
		t.Fatalf("queryAllRecords empty-envelope guard error = %#v", err)
	}
}

func TestCrossPlatformCoverageQueryRecordWindowGuardBeatsEmptyEnvelopeE2E(t *testing.T) {
	caller := &upsertByKeyCaller{steps: []upsertByKeyStep{{text: emptyEnvelopeGuardCursor}}}
	helpers.InitDepsForTest(t, caller)
	rt := shortcut.RuntimeContextForTest(&cobra.Command{Use: "query"}, RecordQuery)
	window, err := queryRecordWindow(rt, map[string]any{"baseId": "b", "tableId": "t"}, 100)
	if err == nil || len(window.Records) != 0 || window.Pages != 0 {
		t.Fatalf("queryRecordWindow empty-envelope guard = window:%#v err:%v", window, err)
	}
	var typed *apperrors.Error
	if !errors.As(err, &typed) || typed.Reason != "pagination_non_resumable_error" || typed.Retryable {
		t.Fatalf("queryRecordWindow empty-envelope guard error = %#v", err)
	}
}

func TestCrossPlatformCoverageRecordUpsertByKeyGuardBeatsEmptyEnvelopeE2E(t *testing.T) {
	caller := &upsertByKeyCaller{steps: []upsertByKeyStep{{text: emptyEnvelopeGuardCursor}}}
	out, err := runUpsertByKeyCLI(t, caller)
	if err == nil || out != "" || len(caller.calls) != 1 {
		t.Fatalf("empty-envelope guard upsert = output:%q err:%v calls:%#v", out, err, caller.calls)
	}
	var typed *apperrors.Error
	if !errors.As(err, &typed) || typed.Reason != "pagination_non_resumable_error" || typed.Retryable {
		t.Fatalf("empty-envelope guard error = %#v", err)
	}
	if typed.ExecutionStarted == nil || *typed.ExecutionStarted {
		t.Fatalf("empty-envelope guard preflight must report no write started: %#v", typed.ExecutionStarted)
	}
}

func TestCrossPlatformCoverageRecordUpsertByKeyDryRunReadsAndPlansE2E(t *testing.T) {
	caller := &upsertByKeyCaller{dryRun: true, steps: []upsertByKeyStep{{text: `{"records":[]}`}}}
	out, err := runUpsertByKeyCLI(t, caller, "--dry-run")
	if err != nil {
		t.Fatalf("dry-run upsert error = %v", err)
	}
	if len(caller.calls) != 1 || caller.calls[0].tool != "query_records" {
		t.Fatalf("dry-run calls = %#v", caller.calls)
	}
	for _, want := range []string{`"status": "planned"`, `"executed": false`, `"tool": "create_records"`} {
		if !bytes.Contains([]byte(out), []byte(want)) {
			t.Fatalf("dry-run output missing %s: %s", want, out)
		}
	}
}

func TestCrossPlatformCoverageRecordUpsertByKeyWriteReplyNeedsReadBackE2E(t *testing.T) {
	t.Run("empty write recovered by proven state", func(t *testing.T) {
		caller := &upsertByKeyCaller{steps: []upsertByKeyStep{
			{text: `{"records":[]}`},
			{text: ""},
			{text: `{"records":[{"recordId":"r1","cells":{"fldKey":"TASK-1","fldStatus":"进行中"}}]}`},
		}}
		out, err := runUpsertByKeyCLI(t, caller)
		if err != nil || !bytes.Contains([]byte(out), []byte(`"status": "recovered"`)) || !bytes.Contains([]byte(out), []byte("proven by read-back")) {
			t.Fatalf("recovered write = output:%q err:%v", out, err)
		}
	})

	t.Run("empty write and absent state is unknown", func(t *testing.T) {
		caller := &upsertByKeyCaller{steps: []upsertByKeyStep{
			{text: `{"records":[]}`},
			{text: ""},
			{text: `{"records":[]}`},
		}}
		out, err := runUpsertByKeyCLI(t, caller)
		if err == nil || out != "" {
			t.Fatalf("unknown write = output:%q err:%v", out, err)
		}
		var typed *apperrors.Error
		if !errors.As(err, &typed) || typed.Reason != "aitable_composite_unknown" || typed.Retryable {
			t.Fatalf("unknown write error = %#v", err)
		}
		if typed.Details == nil || !strings.Contains(fmt.Sprint(typed.Details), "query the unique key again") {
			t.Fatalf("unknown create is missing safe recovery checkpoint: %#v", typed.Details)
		}
	})

	t.Run("unknown update remains retryable because record id is known", func(t *testing.T) {
		caller := &upsertByKeyCaller{steps: []upsertByKeyStep{
			{text: `{"records":[{"recordId":"r1","cells":{"fldKey":"TASK-1","fldStatus":"旧"}}]}`},
			{text: ""},
			{text: `{"records":[{"recordId":"r1","cells":{"fldKey":"TASK-1","fldStatus":"旧"}}]}`},
		}}
		out, err := runUpsertByKeyCLI(t, caller)
		if err == nil || out != "" {
			t.Fatalf("unknown update = output:%q err:%v", out, err)
		}
		var typed *apperrors.Error
		if !errors.As(err, &typed) || typed.Reason != "aitable_composite_unknown" || !typed.Retryable {
			t.Fatalf("unknown update error = %#v", err)
		}
	})
}

func TestCrossPlatformCoverageRecordUpsertByKeyVerificationMismatchFailsE2E(t *testing.T) {
	caller := &upsertByKeyCaller{steps: []upsertByKeyStep{
		{text: `{"records":[]}`},
		{text: `{"createdRecords":[{"recordId":"r1"}]}`},
		{text: `{"records":[{"recordId":"r1","cells":{"fldKey":"TASK-1","fldStatus":"错误值"}}]}`},
	}}
	out, err := runUpsertByKeyCLI(t, caller)
	if err == nil || out != "" {
		t.Fatalf("verification mismatch = output:%q err:%v", out, err)
	}
}

func runRecordBatchCLI(t *testing.T, caller *upsertByKeyCaller, command string, records []map[string]any, extra ...string) (string, error) {
	t.Helper()
	if command == "+record-upsert" {
		setupRecordWriteTestProfile(t)
	}
	helpers.InitDepsForTest(t, caller)
	root := &cobra.Command{Use: "dws", SilenceErrors: true, SilenceUsage: true}
	root.PersistentFlags().Bool("yes", false, "")
	root.PersistentFlags().Bool("dry-run", false, "")
	root.PersistentFlags().String("format", "json", "")
	root.AddCommand(shortcut.Commands()...)
	stdout := &bytes.Buffer{}
	root.SetOut(stdout)
	root.SetErr(&bytes.Buffer{})
	raw, err := json.Marshal(records)
	if err != nil {
		t.Fatal(err)
	}
	args := []string{"aitable", command, "--base-id", "base", "--table-id", "table", "--records", string(raw), "--yes"}
	args = append(args, extra...)
	root.SetArgs(args)
	err = corecmd.ExecuteForTest(root)
	return stdout.String(), err
}

func updateFixtureRecords(start, count int, status string) []map[string]any {
	records := make([]map[string]any, 0, count)
	for index := start; index < start+count; index++ {
		records = append(records, map[string]any{
			"recordId": fmt.Sprintf("r%03d", index),
			"cells":    map[string]any{"fldStatus": status},
		})
	}
	return records
}

func recordListJSON(t *testing.T, records []map[string]any) string {
	t.Helper()
	items := make([]any, 0, len(records))
	for _, record := range records {
		items = append(items, record)
	}
	raw, err := json.Marshal(map[string]any{"data": map[string]any{"records": items}})
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func pagedRecordQueryResponse(t *testing.T, records []map[string]any, args map[string]any) string {
	t.Helper()
	limit, ok := args["limit"].(int)
	if !ok || limit < 1 || limit > recordQueryServicePageSize {
		t.Fatalf("query_records limit = %#v, want 1..%d", args["limit"], recordQueryServicePageSize)
	}
	offset := 0
	if cursor, _ := args["cursor"].(string); cursor != "" {
		if _, err := fmt.Sscanf(cursor, "offset-%d", &offset); err != nil {
			t.Fatalf("invalid test cursor %q: %v", cursor, err)
		}
	}
	end := minInt(offset+limit, len(records))
	pageRecords := records[offset:end]
	data := map[string]any{"records": pageRecords, "hasMore": end < len(records), "totalCount": len(records)}
	if end < len(records) {
		data["nextCursor"] = fmt.Sprintf("offset-%d", end)
	}
	raw, err := json.Marshal(map[string]any{
		"success": true,
		"hasMore": end < len(records),
		"page":    offset/recordQueryServicePageSize + 1,
		"size":    limit,
		"data":    data,
	})
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func runRecordQueryShortcutCLI(t *testing.T, caller edition.ToolCaller, limit int, extra ...string) (map[string]any, error) {
	t.Helper()
	return runRecordQueryShortcutCLIContext(t, context.Background(), caller, limit, extra...)
}

func runRecordQueryShortcutCLIContext(t *testing.T, ctx context.Context, caller edition.ToolCaller, limit int, extra ...string) (map[string]any, error) {
	t.Helper()
	helpers.InitDepsForTest(t, caller)
	root := &cobra.Command{Use: "dws", SilenceErrors: true, SilenceUsage: true}
	root.SetContext(ctx)
	root.PersistentFlags().Bool("yes", false, "")
	root.PersistentFlags().Bool("dry-run", false, "")
	root.PersistentFlags().String("format", "json", "")
	root.AddCommand(shortcut.Commands()...)
	stdout := &bytes.Buffer{}
	root.SetOut(stdout)
	root.SetErr(&bytes.Buffer{})
	args := []string{"aitable", "+record-query", "--base-id", "base", "--table-id", "table", "--limit", fmt.Sprint(limit)}
	root.SetArgs(append(args, extra...))
	err := corecmd.ExecuteForTest(root)
	if stdout.Len() == 0 {
		return nil, err
	}
	var payload map[string]any
	if decodeErr := json.Unmarshal(stdout.Bytes(), &payload); decodeErr != nil {
		t.Fatalf("decode record query output %q: %v", stdout.String(), decodeErr)
	}
	return payload, err
}

func TestCrossPlatformCoverageRecordQueryProjectsRequestedFieldsE2E(t *testing.T) {
	caller := &upsertByKeyCaller{}
	caller.callFn = func(_ int, product, tool string, args map[string]any) (string, error) {
		if product != serverMain || tool != "query_records" {
			t.Fatalf("record projection call = %s/%s", product, tool)
		}
		recordIDs, _ := args["recordIds"].([]string)
		fieldIDs, _ := args["fieldIds"].([]string)
		if !slices.Equal(recordIDs, []string{"r1", "r2"}) || !slices.Equal(fieldIDs, []string{"fldName", "fldStatus"}) {
			t.Fatalf("record projection args = %#v", args)
		}
		return pagedRecordQueryResponse(t, []map[string]any{
			{"recordId": "r1", "cells": map[string]any{"fldName": "青云制造", "fldStatus": "跟进中"}},
			{"recordId": "r2", "cells": map[string]any{"fldName": "远海物流", "fldStatus": "已成交"}},
		}, args), nil
	}
	payload, err := runRecordQueryShortcutCLI(t, caller, 2,
		"--record-ids", "r1,r2", "--field-ids", "fldName,fldStatus")
	if err != nil || payload["success"] != true || len(caller.calls) != 1 {
		t.Fatalf("record projection = payload:%#v err:%v calls:%#v", payload, err, caller.calls)
	}
	raw, err := json.Marshal(payload)
	if err != nil || bytes.Contains(raw, []byte("fldAmount")) {
		t.Fatalf("record projection leaked an unrequested field: %s (err=%v)", raw, err)
	}
}

func TestCrossPlatformCoverageRecordQueryServicePageBoundariesE2E(t *testing.T) {
	for _, size := range []int{20, 21, 22, 100} {
		t.Run(fmt.Sprintf("size_%d", size), func(t *testing.T) {
			records := updateFixtureRecords(0, size, "可见")
			caller := &upsertByKeyCaller{}
			caller.callFn = func(_ int, _, tool string, args map[string]any) (string, error) {
				if tool != "query_records" {
					return "", fmt.Errorf("unexpected tool %s", tool)
				}
				return scanRecordQueryResponse(t, records, args, 100), nil
			}
			payload, err := runRecordQueryShortcutCLI(t, caller, size)
			if err != nil {
				t.Fatalf("record query size %d: %v", size, err)
			}
			data, ok := payload["data"].(map[string]any)
			if !ok || payload["success"] != true || data["hasMore"] != false || data["totalCount"] != float64(size) || len(data["records"].([]any)) != size {
				t.Fatalf("record query size %d payload = %#v", size, payload)
			}
			wantCalls := 1
			if len(caller.calls) != wantCalls || data["page"] != float64(wantCalls) || data["size"] != float64(size) {
				t.Fatalf("record query size %d calls=%d payload=%#v, want calls=%d", size, len(caller.calls), payload, wantCalls)
			}
		})
	}
}

func TestCrossPlatformCoverageRecordQueryDryRunStopsBeforeTransportE2E(t *testing.T) {
	caller := &upsertByKeyCaller{}
	payload, err := runRecordQueryShortcutCLI(t, caller, 5, "--query", "needle", "--dry-run")
	if err != nil {
		t.Fatalf("record query dry-run error = %v", err)
	}
	if len(caller.calls) != 0 {
		t.Fatalf("record query dry-run crossed transport: %#v", caller.calls)
	}
	arguments, _ := payload["arguments"].(map[string]any)
	if payload["dry_run"] != true || payload["executed"] != false || payload["tool"] != "query_records" ||
		arguments["baseId"] != "base" || arguments["tableId"] != "table" || arguments["keyword"] != "needle" || arguments["limit"] != float64(5) {
		t.Fatalf("record query dry-run payload = %#v", payload)
	}
}

func TestCrossPlatformCoverageRecordQueryDryRunRejectsInvalidLocalPlanE2E(t *testing.T) {
	for _, testCase := range []struct {
		name  string
		limit int
		extra []string
		want  string
	}{
		{name: "zero limit", limit: 0, extra: []string{"--dry-run"}, want: "--limit must be in [1,100]"},
		{name: "excessive limit", limit: recordBatchSize + 1, extra: []string{"--dry-run"}, want: "--limit must be in [1,100]"},
		{name: "empty record IDs", limit: 100, extra: []string{"--record-ids", " ", "--dry-run"}, want: "至少包含一个非空 recordId"},
		{
			name:  "excessive record IDs",
			limit: 100,
			extra: []string{"--record-ids", strings.Join(recordIDFixtures(recordBatchSize+1), ","), "--dry-run"},
			want:  "at most 100 unique IDs",
		},
		{
			name:  "view date Scheme is not a record query filter",
			limit: 100,
			extra: []string{"--filters", `{"operator":"and","operands":[{"operator":"date_eq","operands":["fldDate",{"type":"relative","period":"month","offset":0}]}]}`, "--dry-run"},
			want:  "relative/exact objects belong to view update filter",
		},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			caller := &upsertByKeyCaller{}
			payload, err := runRecordQueryShortcutCLI(t, caller, testCase.limit, testCase.extra...)
			if err == nil || !strings.Contains(err.Error(), testCase.want) {
				t.Fatalf("record query dry-run error = %v, want %q (payload=%#v)", err, testCase.want, payload)
			}
			if len(caller.calls) != 0 {
				t.Fatalf("invalid record query dry-run crossed transport: %#v", caller.calls)
			}
		})
	}
}

func TestCrossPlatformCoverageRecordQueryExactIDsIgnoreResidualContinuationE2E(t *testing.T) {
	caller := &upsertByKeyCaller{callFn: func(call int, _, tool string, args map[string]any) (string, error) {
		if tool != "query_records" {
			return "", fmt.Errorf("unexpected tool %s", tool)
		}
		if call != 0 {
			return "", errors.New("exact-ID query followed residual continuation")
		}
		if args["limit"] != 2 {
			t.Fatalf("exact-ID service limit = %#v, want 2", args["limit"])
		}
		ids, ok := args["recordIds"].([]string)
		if !ok || !slices.Equal(ids, []string{"r1", "r2"}) {
			t.Fatalf("exact-ID request IDs = %#v", args["recordIds"])
		}
		return `{"success":true,"data":{"records":[{"recordId":"r1"},{"recordId":"r2"}],"hasMore":true,"nextCursor":"residual"}}`, nil
	}}
	payload, err := runRecordQueryShortcutCLI(t, caller, 100, "--record-ids", "r2,r1,r2")
	data, _ := payload["data"].(map[string]any)
	if err != nil || len(caller.calls) != 1 || data["hasMore"] != false || data["size"] != float64(2) {
		t.Fatalf("exact-ID payload=%#v calls=%d err=%v", payload, len(caller.calls), err)
	}
	if _, exists := data["nextCursor"]; exists {
		t.Fatalf("exact-ID payload retained residual cursor: %#v", payload)
	}
}

func TestCrossPlatformCoverageRecordQueryFailureAndContinuationBranches(t *testing.T) {
	t.Run("non-positive window limit", func(t *testing.T) {
		caller := &upsertByKeyCaller{}
		helpers.InitDepsForTest(t, caller)
		rt := shortcut.RuntimeContextForTest(&cobra.Command{Use: "query"}, RecordQuery)
		if _, err := queryRecordWindow(rt, nil, 0); err == nil {
			t.Fatal("non-positive record query window limit accepted")
		}
	})

	t.Run("initial cursor cycle", func(t *testing.T) {
		caller := &upsertByKeyCaller{callFn: func(_ int, _, tool string, _ map[string]any) (string, error) {
			if tool != "query_records" {
				return "", fmt.Errorf("unexpected tool %s", tool)
			}
			return `{"success":true,"data":{"records":[{"recordId":"r1"}],"hasMore":true,"nextCursor":"seed"}}`, nil
		}}
		helpers.InitDepsForTest(t, caller)
		rt := shortcut.RuntimeContextForTest(&cobra.Command{Use: "query"}, RecordQuery)
		if _, err := queryRecordWindow(rt, map[string]any{"cursor": " seed "}, 2); err == nil || !strings.Contains(err.Error(), "cursor cycle") {
			t.Fatalf("initial cursor cycle error = %v", err)
		}
	})

	t.Run("strict explicit empty shape", func(t *testing.T) {
		for _, data := range []map[string]any{
			{"success": true, "status": "success", "data": map[string]any{"unexpected": true}},
			{"success": true, "status": "success", "data": map[string]any{}, "error": "bad"},
		} {
			if explicitEmptyRecordQuery(data) {
				t.Fatalf("invalid empty-query envelope accepted: %#v", data)
			}
		}
	})

	t.Run("explicit empty page", func(t *testing.T) {
		caller := &upsertByKeyCaller{callFn: func(_ int, _, _ string, _ map[string]any) (string, error) {
			return `{"success":true,"status":"success","error":{},"data":{}}`, nil
		}}
		helpers.InitDepsForTest(t, caller)
		rt := shortcut.RuntimeContextForTest(&cobra.Command{Use: "query"}, RecordQuery)
		window, err := queryRecordWindow(rt, map[string]any{}, 1)
		if err != nil || len(window.Records) != 0 || window.Pages != 1 || window.HasMore || window.NextCursor != "" {
			t.Fatalf("explicit empty window=%#v err=%v", window, err)
		}
	})

	t.Run("missing records collection", func(t *testing.T) {
		caller := &upsertByKeyCaller{callFn: func(_ int, _, _ string, _ map[string]any) (string, error) {
			return `{}`, nil
		}}
		helpers.InitDepsForTest(t, caller)
		rt := shortcut.RuntimeContextForTest(&cobra.Command{Use: "query"}, RecordQuery)
		if _, err := queryRecordWindow(rt, map[string]any{}, 1); err == nil || !strings.Contains(err.Error(), "missing the records collection") {
			t.Fatalf("missing records error = %v", err)
		}
	})

	t.Run("changing cursors cannot hide sustained empty pages", func(t *testing.T) {
		caller := &upsertByKeyCaller{callFn: func(call int, _, tool string, _ map[string]any) (string, error) {
			if tool != "query_records" {
				return "", fmt.Errorf("unexpected tool %s", tool)
			}
			return fmt.Sprintf(
				`{"success":true,"data":{"records":[],"hasMore":true,"nextCursor":"empty-%d"}}`,
				call,
			), nil
		}}
		helpers.InitDepsForTest(t, caller)
		rt := shortcut.RuntimeContextForTest(&cobra.Command{Use: "query"}, RecordQuery)
		if _, err := queryRecordWindow(rt, map[string]any{}, 1); err == nil || !strings.Contains(err.Error(), "no progress") {
			t.Fatalf("sustained empty pages error = %v", err)
		}
		if len(caller.calls) != recordQueryMaxConsecutiveEmptyPages {
			t.Fatalf("query calls = %d, want %d", len(caller.calls), recordQueryMaxConsecutiveEmptyPages)
		}
	})

	t.Run("invalid shortcut limit", func(t *testing.T) {
		caller := &upsertByKeyCaller{}
		helpers.InitDepsForTest(t, caller)
		cmd := &cobra.Command{Use: "query"}
		cmd.Flags().Int("limit", 0, "")
		if err := cmd.Flags().Set("limit", "0"); err != nil {
			t.Fatal(err)
		}
		rt := shortcut.RuntimeContextForTest(cmd, RecordQuery)
		if err := executeRecordQuery(rt, map[string]any{}); err == nil {
			t.Fatal("invalid shortcut limit accepted")
		}
	})

	t.Run("invalid exact-ID request", func(t *testing.T) {
		for _, testCase := range []struct {
			name   string
			params map[string]any
			want   string
		}{
			{name: "wrong type", params: map[string]any{"recordIds": 1}, want: "string list"},
			{name: "empty", params: map[string]any{"recordIds": []string{" "}}, want: "至少包含一个非空 recordId"},
			{name: "over service limit", params: map[string]any{"recordIds": recordIDFixtures(recordBatchSize + 1)}, want: "at most 100 unique IDs"},
		} {
			t.Run(testCase.name, func(t *testing.T) {
				caller := &upsertByKeyCaller{}
				helpers.InitDepsForTest(t, caller)
				rt := shortcut.RuntimeContextForTest(&cobra.Command{Use: "query"}, RecordQuery)
				err := executeRecordQuery(rt, testCase.params)
				if err == nil || !strings.Contains(err.Error(), testCase.want) {
					t.Fatalf("exact-ID request error = %v, want %q", err, testCase.want)
				}
				if len(caller.calls) != 0 {
					t.Fatalf("invalid exact-ID request made %d service calls", len(caller.calls))
				}
			})
		}
	})

	t.Run("invalid exact-ID response", func(t *testing.T) {
		caller := &upsertByKeyCaller{callFn: func(_ int, _, tool string, _ map[string]any) (string, error) {
			if tool != "query_records" {
				return "", fmt.Errorf("unexpected tool %s", tool)
			}
			return `{"success":true,"data":{"records":[{"recordId":"other"}]}}`, nil
		}}
		if _, err := runRecordQueryShortcutCLI(t, caller, 100, "--record-ids", "r1"); err == nil || !strings.Contains(err.Error(), "unexpected recordId") {
			t.Fatalf("unexpected exact-ID response error = %v", err)
		}

		if _, err := validateExactRecordQuery([]map[string]any{{}}, []string{"r1"}); err == nil || !strings.Contains(err.Error(), "missing recordId") {
			t.Fatalf("missing exact-ID response error = %v", err)
		}
		duplicate := []map[string]any{{"recordId": "r1"}, {"recordId": "r1"}}
		if _, err := validateExactRecordQuery(duplicate, []string{"r1", "r2"}); err == nil || !strings.Contains(err.Error(), "duplicate recordId") {
			t.Fatalf("duplicate exact-ID response error = %v", err)
		}
	})

	t.Run("shortcut query failure", func(t *testing.T) {
		caller := &upsertByKeyCaller{callFn: func(_ int, _, _ string, _ map[string]any) (string, error) {
			return "", errors.New("query unavailable")
		}}
		helpers.InitDepsForTest(t, caller)
		rt := shortcut.RuntimeContextForTest(&cobra.Command{Use: "query"}, RecordQuery)
		if err := executeRecordQuery(rt, map[string]any{}); err == nil || !strings.Contains(err.Error(), "query unavailable") {
			t.Fatalf("shortcut query failure = %v", err)
		}
	})

	t.Run("bounded continuation is published", func(t *testing.T) {
		records := updateFixtureRecords(0, 21, "visible")
		caller := &upsertByKeyCaller{callFn: func(_ int, _, tool string, args map[string]any) (string, error) {
			if tool != "query_records" {
				return "", fmt.Errorf("unexpected tool %s", tool)
			}
			return pagedRecordQueryResponse(t, records, args), nil
		}}
		payload, err := runRecordQueryShortcutCLI(t, caller, 20)
		data, _ := payload["data"].(map[string]any)
		if err != nil || data["hasMore"] != true || data["nextCursor"] != "offset-20" {
			t.Fatalf("bounded continuation payload=%#v err=%v", payload, err)
		}
	})

	t.Run("delete readback follows active continuation to absence", func(t *testing.T) {
		written := false
		verificationPage := 0
		caller := &upsertByKeyCaller{callFn: func(_ int, _, tool string, args map[string]any) (string, error) {
			if tool != "query_records" {
				written = true
				return `{"deletedCount":1}`, nil
			}
			if !written {
				return `{"success":true,"data":{"records":[{"recordId":"r1"}],"hasMore":false}}`, nil
			}
			verificationPage++
			if verificationPage == 1 {
				if _, exists := args["cursor"]; exists {
					t.Fatalf("first deletion readback unexpectedly has cursor: %#v", args)
				}
				return `{"success":true,"data":{"records":[],"hasMore":true,"nextCursor":"c1"}}`, nil
			}
			if args["cursor"] != "c1" {
				t.Fatalf("continued deletion readback cursor = %#v", args["cursor"])
			}
			return `{"success":true,"data":{"records":[],"hasMore":false}}`, nil
		}}
		out, err := runRecordDeleteCLI(t, caller, []string{"r1"})
		if err != nil || out == "" || len(caller.calls) != 4 {
			t.Fatalf("delete continued absence output=%q error=%v calls=%#v", out, err, caller.calls)
		}
	})

	t.Run("delete readback follows active continuation to remaining record", func(t *testing.T) {
		written := false
		verificationPage := 0
		caller := &upsertByKeyCaller{callFn: func(_ int, _, tool string, _ map[string]any) (string, error) {
			if tool != "query_records" {
				written = true
				return `{"deletedCount":1}`, nil
			}
			if !written {
				return `{"success":true,"data":{"records":[{"recordId":"r1"}],"hasMore":false}}`, nil
			}
			verificationPage++
			if verificationPage == 1 {
				return `{"success":true,"data":{"records":[],"hasMore":true,"nextCursor":"c1"}}`, nil
			}
			return `{"success":true,"data":{"records":[{"recordId":"r1"}],"hasMore":false}}`, nil
		}}
		out, err := runRecordDeleteCLI(t, caller, []string{"r1"})
		if err == nil || out != "" || len(caller.calls) != 4 {
			t.Fatalf("delete continued remaining output=%q error=%v calls=%#v", out, err, caller.calls)
		}
		var typed *apperrors.Error
		if !errors.As(err, &typed) || typed.Reason != "aitable_composite_unknown" {
			t.Fatalf("delete continued remaining error = %#v", err)
		}
	})

	t.Run("delete readback fails closed on empty continuation stall", func(t *testing.T) {
		written := false
		verificationPage := 0
		caller := &upsertByKeyCaller{callFn: func(_ int, _, tool string, _ map[string]any) (string, error) {
			if tool != "query_records" {
				written = true
				return `{"deletedCount":1}`, nil
			}
			if !written {
				return `{"success":true,"data":{"records":[{"recordId":"r1"}],"hasMore":false}}`, nil
			}
			verificationPage++
			return fmt.Sprintf(`{"success":true,"data":{"records":[],"hasMore":true,"nextCursor":"c%d"}}`, verificationPage), nil
		}}
		out, err := runRecordDeleteCLI(t, caller, []string{"r1"})
		if err == nil || out != "" || len(caller.calls) != recordQueryMaxConsecutiveEmptyPages+2 {
			t.Fatalf("delete stalled continuation output=%q error=%v calls=%#v", out, err, caller.calls)
		}
		var typed *apperrors.Error
		if !errors.As(err, &typed) || typed.Reason != "aitable_composite_unknown" {
			t.Fatalf("delete stalled continuation error = %#v", err)
		}
	})
}

func TestCrossPlatformCoverageRecordWriteReadbackUsesStableServicePagesE2E(t *testing.T) {
	for _, operation := range []string{"update", "upsert", "delete"} {
		for _, size := range []int{21, 22, 100} {
			t.Run(fmt.Sprintf("%s_%d", operation, size), func(t *testing.T) {
				records := updateFixtureRecords(0, size, "完成")
				caller := &upsertByKeyCaller{}
				queryCalls := 0
				writeSeen := false
				caller.callFn = func(_ int, _, tool string, args map[string]any) (string, error) {
					if tool != "query_records" {
						writeSeen = true
						return `{"success":true}`, nil
					}
					queryCalls++
					if operation == "delete" {
						ids := args["recordIds"].([]string)
						requested := make([]map[string]any, 0, len(ids))
						if !writeSeen {
							for _, id := range ids {
								requested = append(requested, map[string]any{"recordId": id})
							}
						}
						response := pagedRecordQueryResponse(t, requested, args)
						var payload map[string]any
						if err := json.Unmarshal([]byte(response), &payload); err != nil {
							t.Fatal(err)
						}
						raw, _ := json.Marshal(payload)
						return string(raw), nil
					}
					wanted := map[string]bool{}
					for _, id := range args["recordIds"].([]string) {
						wanted[id] = true
					}
					selected := []map[string]any{}
					for _, r := range records {
						if wanted[recordID(r)] {
							selected = append(selected, r)
						}
					}
					response := pagedRecordQueryResponse(t, selected, args)
					var payload map[string]any
					if err := json.Unmarshal([]byte(response), &payload); err != nil {
						t.Fatal(err)
					}
					page := payload["data"].(map[string]any)
					if len(page["records"].([]any))+recordQueryServicePageSize*(queryCalls-1) >= size {
						// The live service can retain a continuation after it has
						// returned every requested record ID. Exact-ID verification
						// must use ID coverage, not this advisory bit.
						page["hasMore"] = true
						page["nextCursor"] = "ignored-after-complete-id-set"
						payload["hasMore"] = true
					}
					raw, _ := json.Marshal(payload)
					return string(raw), nil
				}

				var out string
				var err error
				if operation == "delete" {
					out, err = runRecordDeleteCLI(t, caller, recordIDs(records))
				} else {
					out, err = runRecordBatchCLI(t, caller, "+record-"+operation, records)
				}
				if err != nil || out == "" {
					t.Fatalf("%s size %d false negative: output=%q err=%v", operation, size, out, err)
				}
				wantQueries := (size + recordQueryServicePageSize - 1) / recordQueryServicePageSize
				if operation == "delete" {
					wantQueries *= 2
				}
				if queryCalls != wantQueries {
					t.Fatalf("%s size %d query calls=%d, want %d", operation, size, queryCalls, wantQueries)
				}
			})
		}
	}
}

func TestCrossPlatformCoverageRecordUpdateAutoChunksAndVerifiesE2E(t *testing.T) {
	records := updateFixtureRecords(0, 101, "完成")
	caller := &upsertByKeyCaller{steps: []upsertByKeyStep{
		{text: `{"updatedCount":100}`},
		{text: recordListJSON(t, records[0:20])},
		{text: recordListJSON(t, records[20:40])},
		{text: recordListJSON(t, records[40:60])},
		{text: recordListJSON(t, records[60:80])},
		{text: recordListJSON(t, records[80:100])},
		{text: `{"updatedCount":1}`},
		{text: recordListJSON(t, records[100:])},
	}}
	out, err := runRecordBatchCLI(t, caller, "+record-update", records)
	if err != nil {
		t.Fatalf("record update batches error = %v", err)
	}
	for _, want := range []string{`"processedCount": 101`, `"batchCount": 2`, `"verifiedCount": 101`} {
		if !bytes.Contains([]byte(out), []byte(want)) {
			t.Fatalf("batch output missing %s: %s", want, out)
		}
	}
	if len(caller.calls) != 8 || caller.calls[0].tool != "update_records" || caller.calls[1].tool != "query_records" || caller.calls[6].tool != "update_records" {
		t.Fatalf("batch call sequence = %#v", caller.calls)
	}
	firstBatch := caller.calls[0].args["records"].([]any)
	secondBatch := caller.calls[6].args["records"].([]any)
	if len(firstBatch) != 100 || len(secondBatch) != 1 {
		t.Fatalf("batch sizes = %d/%d", len(firstBatch), len(secondBatch))
	}
}

func TestCrossPlatformCoverageRecordShortcutsVerifyExplicitClearsE2E(t *testing.T) {
	const patch = `{"fldIgnored":null,"fldText":"","fldTags":[]}`
	const fields = `{"fields":[{"fieldId":"fldText","type":"text"},{"fieldId":"fldTags","type":"multiSelect"}]}`
	for _, command := range []string{"+record-update", "+record-upsert", "+record-bulk-patch"} {
		t.Run(command, func(t *testing.T) {
			readback := `{"records":[{"recordId":"r1","cells":{"fldIgnored":"保留"}}]}`
			if command == "+record-upsert" {
				readback = `{"records":[{"recordId":"r1","cells":{"fldIgnored":"保留","fldText":null}}]}`
			}
			caller := &upsertByKeyCaller{steps: []upsertByKeyStep{
				{text: `{"updatedRecords":[{"recordId":"r1"}]}`},
				{text: readback},
				{text: fields},
			}}
			var out string
			var err error
			writeIndex := 0
			if command == "+record-bulk-patch" {
				caller.steps = append([]upsertByKeyStep{{text: readback}}, caller.steps...)
				writeIndex++
				out, err = runAITableCompositeCLI(t, caller, command, "--base-id", "base", "--table-id", "table",
					"--record-ids", "r1", "--patch", patch, "--yes")
			} else {
				records := []map[string]any{
					{"recordId": "rSkip", "cells": map[string]any{"fldIgnored": nil}},
					{"recordId": "r1", "cells": map[string]any{"fldIgnored": nil, "fldText": "", "fldTags": []any{}}},
				}
				out, err = runRecordBatchCLI(t, caller, command, records)
			}
			if err != nil || !strings.Contains(out, `"verifiedCount": 1`) || len(caller.calls) != writeIndex+3 {
				t.Fatalf("clear = output:%q err:%v calls:%#v", out, err, caller.calls)
			}
			written := caller.calls[writeIndex].args["records"].([]any)
			if len(written) != 1 || recordID(written[0].(map[string]any)) != "r1" {
				t.Fatalf("written records = %#v", written)
			}
			cells := written[0].(map[string]any)["cells"].(map[string]any)
			if len(cells) != 2 || cells["fldText"] != "" || !isEmptyJSONList(cells["fldTags"]) {
				t.Fatalf("written cells = %#v", cells)
			}
		})
	}
}

func TestCrossPlatformCoverageRecordUpdateSkipsNullOnlyBatchE2E(t *testing.T) {
	caller := &upsertByKeyCaller{}
	records := []map[string]any{{"recordId": "r1", "cells": map[string]any{"fldText": nil}}}
	out, err := runRecordBatchCLI(t, caller, "+record-update", records)
	if err != nil || len(caller.calls) != 0 || !strings.Contains(out, `"executed": false`) ||
		!strings.Contains(out, `"verifiedCount": 0`) {
		t.Fatalf("null-only update = output:%q err:%v calls:%#v", out, err, caller.calls)
	}
}

func TestCrossPlatformCoverageRecordTextClearRequiresEmptyText(t *testing.T) {
	expected := map[string]any{"fldText": ""}
	for _, test := range []struct {
		name      string
		fieldType string
		cells     map[string]any
	}{
		{name: "old text", fieldType: "text", cells: map[string]any{"fldText": "旧"}},
		{name: "missing non-text", fieldType: "number", cells: map[string]any{}},
	} {
		t.Run(test.name, func(t *testing.T) {
			record := map[string]any{"cells": test.cells}
			if err := verifyRecordCells(record, expected, map[string]string{"fldText": test.fieldType}); err == nil {
				t.Fatal("unexpected successful verification")
			}
		})
	}
}

func TestCrossPlatformCoverageRecordTextClearWithExplicitNullReadback(t *testing.T) {
	caller := &upsertByKeyCaller{steps: []upsertByKeyStep{
		{text: `{"recordIds":["r1"]}`},
		{text: `{"records":[{"recordId":"r1","cells":{"fldText":null}}]}`},
		{text: `{"fields":[{"fieldId":"fldText","type":"text"}]}`},
	}}
	out, err := runRecordBatchCLI(t, caller, "+record-update", []map[string]any{
		{"recordId": "r1", "cells": map[string]any{"fldText": ""}},
	})
	if err != nil || !strings.Contains(out, `"status": "verified"`) || len(caller.calls) != 3 {
		t.Fatalf("text clear verification: output=%s err=%v calls=%v", out, err, caller.calls)
	}
}

func TestCrossPlatformCoverageRecordUpdatePartialStopsWithCheckpointE2E(t *testing.T) {
	records := updateFixtureRecords(0, 101, "完成")
	caller := &upsertByKeyCaller{steps: []upsertByKeyStep{
		{text: `{"updatedCount":100}`},
		{text: recordListJSON(t, records[0:20])},
		{text: recordListJSON(t, records[20:40])},
		{text: recordListJSON(t, records[40:60])},
		{text: recordListJSON(t, records[60:80])},
		{text: recordListJSON(t, records[80:100])},
		{err: errors.New("connection reset after send")},
		{text: `{"records":[]}`},
	}}
	out, err := runRecordBatchCLI(t, caller, "+record-update", records)
	if err == nil || out != "" {
		t.Fatalf("partial record update = output:%q err:%v", out, err)
	}
	var typed *apperrors.Error
	if !errors.As(err, &typed) || typed.Reason != "aitable_composite_partial_success" {
		t.Fatalf("partial error = %#v", err)
	}
	result := typed.Details["result"].(compositeResult)
	if result.CompletedCount != 100 || result.Checkpoint["nextOffset"] != 100 {
		t.Fatalf("partial result = %#v", result)
	}
}

func TestCrossPlatformCoverageRecordUpdateEmptyWriteReplyRecoveredOnlyByReadBackE2E(t *testing.T) {
	records := updateFixtureRecords(0, 1, "完成")
	caller := &upsertByKeyCaller{steps: []upsertByKeyStep{
		{text: ""},
		{text: recordListJSON(t, records)},
	}}
	out, err := runRecordBatchCLI(t, caller, "+record-update", records)
	if err != nil || !bytes.Contains([]byte(out), []byte(`"status": "recovered"`)) {
		t.Fatalf("empty write reply recovery = output:%q err:%v", out, err)
	}
}

func TestCrossPlatformCoverageRecordUpsertRequiresCreatedIDsAndReadBackE2E(t *testing.T) {
	records := []map[string]any{
		{"recordId": "existing", "cells": map[string]any{"fldStatus": "完成"}},
		{"cells": map[string]any{"fldKey": "new"}},
	}
	caller := &upsertByKeyCaller{steps: []upsertByKeyStep{
		{text: `{"data":{"createdRecords":[{"recordId":"created"}]}}`},
		{text: recordListJSON(t, []map[string]any{records[0]})},
		{text: recordListJSON(t, []map[string]any{{"recordId": "created", "cells": map[string]any{"fldKey": "new"}}})},
	}}
	out, err := runRecordBatchCLI(t, caller, "+record-upsert", records)
	if err != nil || !bytes.Contains([]byte(out), []byte(`"verifiedCount": 2`)) {
		t.Fatalf("mixed upsert = output:%q err:%v", out, err)
	}

	caller = &upsertByKeyCaller{steps: []upsertByKeyStep{{text: `{"success":true}`}}}
	out, err = runRecordBatchCLI(t, caller, "+record-upsert", []map[string]any{{"cells": map[string]any{"fldKey": "new"}}})
	if err == nil || out != "" {
		t.Fatalf("upsert without created IDs = output:%q err:%v", out, err)
	}
	var typed *apperrors.Error
	if !errors.As(err, &typed) || typed.Retryable {
		t.Fatalf("upsert create with unknown effect must not be blindly retryable: %#v", err)
	}
}

func TestCrossPlatformCoverageRecordUpsertWaitsForEventuallyConsistentReadBackE2E(t *testing.T) {
	disableRecordReadbackWait(t)
	records := []map[string]any{{"cells": map[string]any{"fldKey": "new"}}}
	caller := &upsertByKeyCaller{steps: []upsertByKeyStep{
		{text: `{"data":{"createdRecords":[{"recordId":"created"}]}}`},
		{text: `{"data":{"records":[]}}`},
		{text: recordListJSON(t, []map[string]any{{"recordId": "created", "cells": map[string]any{"fldKey": "new"}}})},
	}}

	out, err := runRecordBatchCLI(t, caller, "+record-upsert", records)
	if err != nil || !bytes.Contains([]byte(out), []byte(`"verifiedCount": 1`)) {
		t.Fatalf("eventually consistent upsert = output:%q err:%v", out, err)
	}
	if len(caller.calls) != 3 || caller.calls[0].tool != "record_upsert" || caller.calls[1].tool != "query_records" || caller.calls[2].tool != "query_records" {
		t.Fatalf("eventually consistent call sequence = %#v", caller.calls)
	}
}

func TestCrossPlatformCoverageRecordUpsertPendingReadBackNeverReplaysWriteE2E(t *testing.T) {
	disableRecordReadbackWait(t)
	caller := &upsertByKeyCaller{}
	caller.callFn = func(_ int, _, tool string, _ map[string]any) (string, error) {
		if tool == "record_upsert" {
			return `{"data":{"createdRecords":[{"recordId":"created"}]}}`, nil
		}
		return `{"data":{"records":[]}}`, nil
	}

	out, err := runRecordBatchCLI(t, caller, "+record-upsert", []map[string]any{{"cells": map[string]any{"fldKey": "new"}}})
	if err == nil || out != "" {
		t.Fatalf("pending read-back = output:%q err:%v", out, err)
	}
	writeCalls, readCalls := 0, 0
	for _, call := range caller.calls {
		switch call.tool {
		case "record_upsert":
			writeCalls++
		case "query_records":
			readCalls++
		}
	}
	if writeCalls != 1 || readCalls != 1+len(recordUpsertReadbackDelays) {
		t.Fatalf("pending read-back calls = writes:%d reads:%d all:%#v", writeCalls, readCalls, caller.calls)
	}
	var typed *apperrors.Error
	if !errors.As(err, &typed) || typed.Retryable || typed.Reason != "aitable_composite_unknown" {
		t.Fatalf("pending read-back error = %#v", err)
	}
	result := typed.Details["result"].(compositeResult)
	if result.Verification["status"] != "pending" || result.NextCommand == "" || len(result.KnownEffects) != 1 {
		t.Fatalf("pending read-back result = %#v", result)
	}
}

func TestCrossPlatformCoverageRecordUpsertPermanentReadErrorDoesNotBecomePendingE2E(t *testing.T) {
	disableRecordReadbackWait(t)
	caller := &upsertByKeyCaller{steps: []upsertByKeyStep{
		{text: `{"data":{"createdRecords":[{"recordId":"created"}]}}`},
		{err: apperrors.NewAuth("token expired", apperrors.WithReason("token_expired"))},
	}}

	out, err := runRecordBatchCLI(t, caller, "+record-upsert", []map[string]any{{"cells": map[string]any{"fldKey": "new"}}})
	if err == nil || out != "" {
		t.Fatalf("permanent read error = output:%q err:%v", out, err)
	}
	if len(caller.calls) != 2 {
		t.Fatalf("permanent read error was retried as eventual consistency: %#v", caller.calls)
	}
	var typed *apperrors.Error
	if !errors.As(err, &typed) {
		t.Fatalf("permanent read error lost structured envelope: %#v", err)
	}
	result := typed.Details["result"].(compositeResult)
	if result.Verification["status"] != "failed" {
		t.Fatalf("permanent read error verification = %#v, want failed", result.Verification)
	}
}

func TestCrossPlatformCoverageRecordBatchDryRunPlansWithoutWritesE2E(t *testing.T) {
	records := updateFixtureRecords(0, 101, "完成")
	caller := &upsertByKeyCaller{dryRun: true}
	out, err := runRecordBatchCLI(t, caller, "+record-update", records, "--dry-run")
	if err != nil || len(caller.calls) != 0 {
		t.Fatalf("batch dry-run = output:%q err:%v calls:%#v", out, err, caller.calls)
	}
	if !bytes.Contains([]byte(out), []byte(`"status": "planned"`)) || !bytes.Contains([]byte(out), []byte(`"count": 100`)) || !bytes.Contains([]byte(out), []byte(`"count": 1`)) {
		t.Fatalf("batch dry-run output = %s", out)
	}
}

func runRecordDeleteCLI(t *testing.T, caller *upsertByKeyCaller, ids []string, extra ...string) (string, error) {
	t.Helper()
	helpers.InitDepsForTest(t, caller)
	root := &cobra.Command{Use: "dws", SilenceErrors: true, SilenceUsage: true}
	root.PersistentFlags().Bool("yes", false, "")
	root.PersistentFlags().Bool("dry-run", false, "")
	root.PersistentFlags().String("format", "json", "")
	root.AddCommand(shortcut.Commands()...)
	stdout := &bytes.Buffer{}
	root.SetOut(stdout)
	root.SetErr(&bytes.Buffer{})
	args := []string{"aitable", "+record-delete", "--base-id", "base", "--table-id", "table", "--record-ids", strings.Join(ids, ","), "--yes"}
	args = append(args, extra...)
	root.SetArgs(args)
	err := corecmd.ExecuteForTest(root)
	return stdout.String(), err
}

func recordIDFixtures(count int) []string {
	ids := make([]string, 0, count)
	for index := 0; index < count; index++ {
		ids = append(ids, fmt.Sprintf("r%03d", index))
	}
	return ids
}

func TestCrossPlatformCoverageRecordDeleteAutoChunksAndProvesAbsenceE2E(t *testing.T) {
	ids := recordIDFixtures(101)
	writes := 0
	caller := &upsertByKeyCaller{callFn: func(_ int, _, tool string, args map[string]any) (string, error) {
		if tool == "delete_records" {
			writes++
			return fmt.Sprintf(`{"deletedCount":%d}`, len(args["recordIds"].([]string))), nil
		}
		requested := args["recordIds"].([]string)
		records := make([]map[string]any, 0, len(requested))
		if writes == 0 {
			for _, id := range requested {
				records = append(records, map[string]any{"recordId": id})
			}
		}
		return recordListJSON(t, records), nil
	}}
	out, err := runRecordDeleteCLI(t, caller, ids)
	if err != nil {
		t.Fatalf("record delete batches error = %v", err)
	}
	for _, want := range []string{`"deletedCount": 101`, `"batchCount": 2`, `"verifiedCount": 101`, `"status": "verified_absent"`} {
		if !strings.Contains(out, want) {
			t.Fatalf("delete output missing %s: %s", want, out)
		}
	}
	if len(caller.calls) != 14 || caller.calls[0].tool != "query_records" || caller.calls[6].tool != "delete_records" || caller.calls[12].tool != "delete_records" {
		t.Fatalf("delete call sequence = %#v", caller.calls)
	}
	for _, index := range []int{6, 12} {
		if confirm, ok := caller.calls[index].args["confirm"].(bool); !ok || !confirm {
			t.Fatalf("delete batch %d confirm = %#v", index, caller.calls[index].args["confirm"])
		}
	}
}

func TestCrossPlatformCoverageRecordDeleteDoesNotCountMissingIDsE2E(t *testing.T) {
	t.Run("all requested IDs were already absent", func(t *testing.T) {
		caller := &upsertByKeyCaller{steps: []upsertByKeyStep{{text: `{"success":true,"data":{"records":[],"hasMore":false}}`}}}
		out, err := runRecordDeleteCLI(t, caller, []string{"missing-1", "missing-2"})
		if err != nil || len(caller.calls) != 1 || caller.calls[0].tool != "query_records" ||
			!strings.Contains(out, `"deletedCount": 0`) || !strings.Contains(out, `"missingCount": 2`) {
			t.Fatalf("already absent delete = output:%q err:%v calls:%#v", out, err, caller.calls)
		}
	})

	t.Run("only records proven present are counted", func(t *testing.T) {
		caller := &upsertByKeyCaller{steps: []upsertByKeyStep{
			{text: `{"success":true,"data":{"records":[{"recordId":"r1"}],"hasMore":false}}`},
			{text: `{"deletedCount":1}`},
			{text: `{"success":true,"data":{"records":[],"hasMore":false}}`},
		}}
		out, err := runRecordDeleteCLI(t, caller, []string{"missing", "r1"})
		if err != nil || !strings.Contains(out, `"deletedCount": 1`) || !strings.Contains(out, `"missingCount": 1`) {
			t.Fatalf("mixed delete = output:%q err:%v", out, err)
		}
		deleted := caller.calls[1].args["recordIds"].([]string)
		if !slices.Equal(deleted, []string{"r1"}) {
			t.Fatalf("delete target IDs = %#v", deleted)
		}
	})
}

func TestCrossPlatformCoverageRecordDeleteEmptyReplyRecoveredOnlyByAbsenceE2E(t *testing.T) {
	t.Run("legal empty collection proves deletion", func(t *testing.T) {
		caller := &upsertByKeyCaller{steps: []upsertByKeyStep{
			{text: `{"records":[{"recordId":"r1"}]}`}, {text: ""}, {text: `{"records":[]}`},
		}}
		out, err := runRecordDeleteCLI(t, caller, []string{"r1"})
		if err != nil || !strings.Contains(out, `"status": "recovered"`) {
			t.Fatalf("delete recovered = output:%q err:%v", out, err)
		}
	})

	t.Run("explicit service success with empty data proves deletion", func(t *testing.T) {
		caller := &upsertByKeyCaller{steps: []upsertByKeyStep{
			{text: `{"records":[{"recordId":"r1"}]}`},
			{text: `{"deletedCount":1}`},
			{text: `{"success":true,"status":"success","error":{},"data":{}}`},
		}}
		out, err := runRecordDeleteCLI(t, caller, []string{"r1"})
		if err != nil || !strings.Contains(out, `"status": "verified_absent"`) {
			t.Fatalf("delete explicit empty success = output:%q err:%v", out, err)
		}
	})

	t.Run("missing records contract is unknown", func(t *testing.T) {
		caller := &upsertByKeyCaller{steps: []upsertByKeyStep{
			{text: `{"records":[{"recordId":"r1"}]}`}, {text: `{"deletedCount":1}`}, {text: `{"data":{}}`},
		}}
		out, err := runRecordDeleteCLI(t, caller, []string{"r1"})
		if err == nil || out != "" {
			t.Fatalf("delete missing records = output:%q err:%v", out, err)
		}
		var typed *apperrors.Error
		if !errors.As(err, &typed) || typed.Reason != "aitable_composite_unknown" {
			t.Fatalf("delete missing records error = %#v", err)
		}
	})

	t.Run("remaining record is not success", func(t *testing.T) {
		caller := &upsertByKeyCaller{steps: []upsertByKeyStep{
			{text: `{"records":[{"recordId":"r1"}]}`},
			{text: `{"deletedCount":0}`},
			{text: `{"records":[{"recordId":"r1","cells":{"fld":"still here"}}]}`},
		}}
		out, err := runRecordDeleteCLI(t, caller, []string{"r1"})
		if err == nil || out != "" {
			t.Fatalf("delete remaining record = output:%q err:%v", out, err)
		}
	})
}

func TestCrossPlatformCoverageRecordDeletePartialCheckpointE2E(t *testing.T) {
	ids := recordIDFixtures(101)
	writes := 0
	caller := &upsertByKeyCaller{callFn: func(_ int, _, tool string, args map[string]any) (string, error) {
		if tool == "delete_records" {
			writes++
			return `{"deletedCount":0}`, nil
		}
		requested := args["recordIds"].([]string)
		records := make([]map[string]any, 0, len(requested))
		if writes == 0 {
			for _, id := range requested {
				records = append(records, map[string]any{"recordId": id})
			}
		} else if writes == 2 {
			records = append(records, map[string]any{"recordId": "r100", "cells": map[string]any{}})
		}
		return recordListJSON(t, records), nil
	}}
	out, err := runRecordDeleteCLI(t, caller, ids)
	if err == nil || out != "" {
		t.Fatalf("partial delete = output:%q err:%v", out, err)
	}
	var typed *apperrors.Error
	if !errors.As(err, &typed) || typed.Reason != "aitable_composite_partial_success" {
		t.Fatalf("partial delete error = %#v", err)
	}
	result := typed.Details["result"].(compositeResult)
	if result.Checkpoint["nextOffset"] != 100 || result.CompletedCount != 100 {
		t.Fatalf("partial delete result = %#v", result)
	}
}
