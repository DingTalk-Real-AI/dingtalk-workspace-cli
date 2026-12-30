// Copyright 2026 Alibaba Group
// SPDX-License-Identifier: Apache-2.0

package aitable

import (
	"encoding/json"
	"fmt"
	"io"
	"math/big"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/aitableprotocol"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd/contract"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/helpers"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/shortcut"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/shortcut/aitabletarget"
)

// RecordUpsertByKey creates or updates exactly one record selected by a unique
// field value. It never writes when the key is ambiguous and always verifies
// the final record through a read-back query.
var RecordUpsertByKey = shortcut.Shortcut{
	Service:     "aitable",
	Command:     "+record-upsert-by-key",
	Product:     serverMain,
	Description: "按唯一字段值有则更新、无则创建记录，并读回验证",
	Intent:      "已知一个应当唯一的 fieldId/value、希望幂等同步一条记录时使用；先完整查询键值，0 条创建、1 条更新、2 条以上停止，写后再次查询并核对传入的 cells。" + recordReadbackHelp + recordAttachmentRecoveryHelp,
	Risk:        shortcut.RiskWrite,
	Safety: contract.SafetySpec{
		Effect: "write", Risk: "medium",
		Confirmation: "user_required", Idempotency: "idempotent",
	},
	Contract: corecmd.ContractDecl{
		Identity: contract.ToolIdentitySpec{
			ProductID:      "aitable",
			Name:           "shortcut_record_upsert_by_key",
			CanonicalPath:  "aitable.shortcut_record_upsert_by_key",
			CLIPath:        "aitable +record-upsert-by-key",
			PrimaryCLIPath: "aitable +record-upsert-by-key",
		},
		Description: "按唯一字段值有则更新、无则创建记录，并读回验证。",
		Interface: &contract.InterfaceSpec{
			Mode:         contract.InterfaceModeComposite,
			Availability: contract.InterfaceAvailable,
			Reason:       "The command composes query_records with create_records/update_records and a final read-back; no single RPC owns its uniqueness and verification contract.",
		},
		Selection: contract.SelectionSpec{
			AgentSummary: "按唯一字段值有则更新、无则创建记录，并读回验证",
			UseWhen:      []string{"已知一个应当唯一的 fieldId/value、希望幂等同步一条记录时使用；先完整查询键值，0 条创建、1 条更新、2 条以上停止，写后再次查询并核对传入的 cells。" + recordReadbackHelp},
			AvoidWhen:    []string{"已经知道 recordId 时用 +record-update；一次处理多条不同键值时使用批量导入或分批调用"},
			Examples: []string{
				"dws aitable +record-upsert-by-key --base-id B --table-id T --key-field-id fldKey --key-value TASK-001 --cells '{\"fldStatus\":\"进行中\"}'",
			},
			ExampleDispositions: []contract.ExampleDisposition{{
				Index:      recordUpsertExampleIndex(),
				Mode:       contract.ExampleDispositionModeContractOnly,
				ReasonCode: contract.ExampleDispositionReasonStatefulPreflight,
				Reason:     "dry-run must query the live table to prove whether the unique key matches zero or one record; the isolated Agent example runner has no remote AITable fixture",
				Reviewed:   true,
			}},
		},
		DryRun: contract.CoveredPreview(contract.DryRunPreviewPlan, contract.DryRunCommandReviewed, true).WithLegacyShape(),
	},
	Flags: []shortcut.Flag{
		{Name: "base-id", Type: shortcut.FlagString, Desc: "Base ID", Required: true},
		{Name: "table-id", Type: shortcut.FlagString, Desc: "Table ID", Required: true},
		{Name: "key-field-id", Type: shortcut.FlagString, Desc: "具有唯一语义的字段 ID", Required: true},
		{Name: "key-value", Type: shortcut.FlagString, Desc: "字符串键值；与 --key-value-json 二选一"},
		{Name: "key-value-json", Type: shortcut.FlagString, Desc: "JSON 类型键值；与 --key-value 二选一"},
		{Name: "cells", Type: shortcut.FlagString, Desc: "要写入的 cells JSON 对象。" + aitableprotocol.RecordUpdateCellsHelp, Required: true},
	},
	Constraints: []shortcut.Constraint{
		{Kind: shortcut.ConstraintExactlyOne, Flags: []string{"key-value", "key-value-json"}, Description: "必须且只能提供一种键值表示"},
	},
	Tips: []string{
		`dws aitable +record-upsert-by-key --base-id B --table-id T --key-field-id fldKey --key-value TASK-001 --cells '{"fldStatus":"进行中"}'`,
	},
	Execute: executeRecordUpsertByKey,
}

func recordUpsertExampleIndex() *int {
	index := 0
	return &index
}

func executeRecordUpsertByKey(rt *shortcut.RuntimeContext) error {
	keyValue, err := recordKeyValue(rt)
	if err != nil {
		return err
	}
	cells, err := parseJSONObject("cells", rt.Str("cells"))
	if err != nil {
		return err
	}
	keyFieldID := rt.Str("key-field-id")
	if existing, present := cells[keyFieldID]; present && !reflect.DeepEqual(existing, keyValue) {
		return apperrors.NewValidation("--cells 中的键字段值与 --key-value/--key-value-json 冲突",
			apperrors.WithReason("key_value_conflict"),
			apperrors.WithExecutionStarted(false),
		)
	}
	baseID, tableID := rt.Str("base-id"), rt.Str("table-id")
	preflight, err := queryUniqueRecordByKey(rt, baseID, tableID, keyFieldID, keyValue)
	if err != nil {
		return err
	}
	action, tool := "create", "create_records"
	writeRecord := map[string]any{}
	noUpdate := false
	if preflight != nil {
		action, tool = "update", "update_records"
		writeRecord["recordId"] = recordID(preflight)
		cells = recordUpdateCells(cells)
		// The implicit lookup key must not turn a null-only patch into a write.
		noUpdate = len(cells) == 0
	}
	cells[keyFieldID] = keyValue
	writeRecord["cells"] = cells
	params := map[string]any{
		"baseId": baseID, "tableId": tableID,
		"records": []any{writeRecord},
	}
	result := newCompositeResult("record_upsert_by_key")
	result.Resolved = map[string]any{
		"baseId": baseID, "tableId": tableID, "keyFieldId": keyFieldID,
		"keyValue": keyValue, "matchedCount": boolCount(preflight != nil), "action": action,
	}
	result.RequestedCount = 1
	result.Plan = []compositeStep{{Index: 1, Name: action + " record", Tool: tool, Status: "planned", Count: 1, Arguments: params}}
	if noUpdate {
		result.Plan[0].Status = "skipped"
		result.Plan[0].Arguments = nil
	}
	if rt.DryRun() {
		result.Status = "planned"
		result.Executed = false
		return rt.Output(result)
	}
	if noUpdate {
		result.Executed = false
		result.CompletedCount = 1
		result.CompletedSteps = append(result.CompletedSteps, result.Plan[0])
		result.Result = map[string]any{"action": "unchanged", "recordId": recordID(preflight), "record": preflight}
		return rt.Output(result)
	}

	writeData, writeErr := rt.CallMCPWriteDataStrict(serverMain, tool, params)
	writeStep := compositeStep{Index: 1, Name: action + " record", Tool: tool, Status: "completed", Count: 1, Result: writeData}
	if writeErr != nil {
		writeStep.Status = "unknown"
		writeStep.Error = writeErr.Error()
	}
	// Match batch updates: a definite input rejection must not be recovered
	// from an old row that happens to already contain the requested values.
	if isRecordWriteInputRejection(writeErr) {
		writeStep.Status = "failed"
		result.CompletedSteps = append(result.CompletedSteps, writeStep)
		result.Status = "failed"
		result.FailedCount = 1
		return compositeError(result, writeErr, false)
	}
	result.CompletedSteps = append(result.CompletedSteps, writeStep)

	resolver := newRecordFieldTypeResolver(rt, baseID, tableID)
	verified, verifyErr := verifyRecordBatchEventually(rt, tool, baseID, tableID, nil, nil,
		func(rt *shortcut.RuntimeContext, baseID, tableID string, _ []map[string]any, _ map[string]any) (map[string]any, error) {
			record, err := queryUniqueRecordByKey(rt, baseID, tableID, keyFieldID, keyValue)
			if err != nil {
				return nil, err
			}
			if record == nil {
				return nil, pendingRecordReadback(fmt.Errorf("read-back found no record for the unique key"))
			}
			return record, resolver.verify(record, cells)
		})
	if verifyErr == nil && writeErr != nil && len(resolver.projected) > 0 {
		verifyErr = writeErr
	}
	if verifyErr != nil {
		batch := []map[string]any{writeRecord}
		if fields := recordAttachmentRecoveryFields(rt, baseID, tableID, batch); len(fields) > 0 {
			// A resolved attachment often omits the upload token. That is an
			// unconfirmed identity, never evidence that the write should replay.
			result.Status = "unknown"
			result.Verification = map[string]any{"status": "pending", "attachmentVerification": "unconfirmed", "code": "ATTACHMENT_WRITE_UNCONFIRMED", "fieldIds": fields}
			addRecordReadbackDiagnostics(result.Verification, verifyErr)
			result.Checkpoint = map[string]any{"baseId": baseID, "tableId": tableID, "keyFieldId": keyFieldID, "keyValue": keyValue}
			filters, _ := json.Marshal(map[string]any{"operator": "and", "operands": []any{map[string]any{"operator": "eq", "operands": []any{keyFieldID, keyValue}}}})
			result.NextCommand = aitableRecoveryCommand("dws", "aitable", "+record-query", "--base-id", baseID, "--table-id", tableID, "--filters", string(filters))
			if preflight != nil {
				result.Checkpoint["recordId"] = recordID(preflight)
				result.NextCommand = aitableRecoveryCommand("dws", "aitable", "+record-query", "--base-id", baseID, "--table-id", tableID, "--record-ids", recordID(preflight))
			} else if verified != nil {
				result.Checkpoint["recordId"] = recordID(verified)
			}
			result.Plan[0].Arguments = nil
			result.Warnings = append(result.Warnings, "附件写入尚未确认；仅按原记录 ID 或唯一键只读核对，禁止重放写入。")
			return compositeError(result, unconfirmedRecordAttachmentError(batch, writeData, fields, verifyErr), false)
		}
		result.Status = "unknown"
		result.FailedCount = 1
		// An update targets a known record ID and is safe to retry. A create whose
		// effect could not be read back must be resolved by the unique-key query
		// first; an immediate blind retry could duplicate the row under eventual
		// consistency. A schema lookup failure needs only read-side recovery.
		retryable := action == "update" && retryableRecordReadback(verifyErr) && len(resolver.projected) == 0
		result.Retryable = retryable
		verificationStatus := "failed"
		if isPendingRecordReadback(verifyErr) {
			verificationStatus = "pending"
		}
		result.Verification = map[string]any{"status": verificationStatus, "error": verifyErr.Error()}
		addRecordReadbackDiagnostics(result.Verification, verifyErr)
		if writeErr != nil {
			result.Warnings = append(result.Warnings, "write call also returned an error: "+writeErr.Error())
		}
		result.Checkpoint = map[string]any{
			"nextStep":   "query the unique key again and verify its cells before retrying",
			"keyFieldId": keyFieldID,
			"keyValue":   keyValue,
		}
		if verified != nil {
			result.Checkpoint["recordId"] = recordID(verified)
		}
		return compositeError(result, verifyErr, retryable)
	}

	verifiedID := recordID(verified)
	result.CompletedCount = 1
	result.KnownEffects = append(result.KnownEffects, map[string]any{"action": action, "recordId": verifiedID, "keyFieldId": keyFieldID, "keyValue": keyValue})
	result.Verification = map[string]any{
		"status": "verified", "recordId": verifiedID,
		"checkedFields": sortedMapKeys(cells),
	}
	reportProjected(&result, resolver.projected)
	if len(recordAttachmentFields([]map[string]any{writeRecord})) > 0 {
		result.Verification["attachmentVerification"] = "verified"
	}
	result.Result = map[string]any{"action": action, "recordId": verifiedID, "record": verified}
	if writeErr != nil {
		result.Warnings = append(result.Warnings, "write response was an error, but the requested final state was proven by read-back")
		result.CompletedSteps[0].Status = "recovered"
	}
	return rt.Output(result)
}

func recordKeyValue(rt *shortcut.RuntimeContext) (any, error) {
	if rt.Changed("key-value") {
		// The command framework rejects an explicitly empty string before Execute.
		return rt.Str("key-value"), nil
	}
	decoder := json.NewDecoder(strings.NewReader(rt.Str("key-value-json")))
	decoder.UseNumber()
	var value any
	if err := decoder.Decode(&value); err != nil {
		return nil, apperrors.NewValidation("--key-value-json 不是合法 JSON: " + err.Error())
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		return nil, apperrors.NewValidation("--key-value-json 必须只包含一个 JSON 标量")
	}
	if value == nil || reflect.ValueOf(value).Kind() == reflect.Map || reflect.ValueOf(value).Kind() == reflect.Slice {
		return nil, apperrors.NewValidation("--key-value-json 只接受 string/number/bool 标量")
	}
	return value, nil
}

func queryUniqueRecordByKey(rt *shortcut.RuntimeContext, baseID, tableID, fieldID string, value any) (map[string]any, error) {
	filters := map[string]any{
		"operator": "and",
		"operands": []any{map[string]any{
			"operator": "eq", "operands": []any{fieldID, value},
		}},
	}
	data, err := rt.CallMCPData(serverMain, "query_records", map[string]any{
		"baseId": baseID, "tableId": tableID, "filters": filters, "limit": 2,
	})
	if err != nil {
		return nil, err
	}
	if guard := helpers.RecordQueryGuardCursor(data); guard != "" {
		return nil, helpers.NonResumableCursorResponseError(guard, false)
	}
	records, found := findRecords(data)
	if !found {
		return nil, apperrors.NewAPI("query_records response is missing the records collection",
			apperrors.WithOperation("aitable/query_records"),
			apperrors.WithReason("target_invalid_response"),
			apperrors.WithFailureStage("response_validation"),
			apperrors.WithExecutionStarted(false),
		)
	}
	if responseHasMore(data) {
		return nil, apperrors.NewAPI("unique-key query is incomplete and cannot prove uniqueness",
			apperrors.WithOperation("aitable/query_records"),
			apperrors.WithReason("target_incomplete"),
			apperrors.WithFailureStage("target_resolution"),
			apperrors.WithExecutionStarted(false),
			apperrors.WithDetails(map[string]any{"records": records}),
		)
	}
	switch len(records) {
	case 0:
		return nil, nil
	case 1:
		if recordID(records[0]) == "" {
			return nil, apperrors.NewAPI("query_records returned a record without recordId",
				apperrors.WithOperation("aitable/query_records"),
				apperrors.WithReason("target_invalid_response"),
				apperrors.WithExecutionStarted(false),
			)
		}
		return records[0], nil
	default:
		return nil, apperrors.NewValidation("唯一键匹配到多条记录，已在写入前停止",
			apperrors.WithReason("target_ambiguous"),
			apperrors.WithExecutionStarted(false),
			apperrors.WithDetails(map[string]any{"records": records}),
		)
	}
}

func findRecords(data map[string]any) ([]map[string]any, bool) {
	if data == nil {
		return nil, false
	}
	if raw, exists := data["records"]; exists {
		list, ok := raw.([]any)
		if !ok {
			return nil, false
		}
		out := make([]map[string]any, 0, len(list))
		for _, item := range list {
			record, ok := item.(map[string]any)
			if !ok {
				return nil, false
			}
			out = append(out, record)
		}
		return out, true
	}
	for _, key := range []string{"data", "result"} {
		if nested, ok := data[key].(map[string]any); ok {
			if records, found := findRecords(nested); found {
				return records, true
			}
		}
	}
	return nil, false
}

func responseHasMore(data map[string]any) bool {
	if data == nil {
		return false
	}
	if value, ok := data["hasMore"].(bool); ok && value {
		return true
	}
	for _, key := range []string{"nextCursor", "cursor"} {
		if value, ok := data[key].(string); ok && strings.TrimSpace(value) != "" {
			trimmed := strings.TrimSpace(value)
			if strings.HasPrefix(trimmed, "error-v1:") {
				continue
			}
			return true
		}
	}
	for _, key := range []string{"data", "result", "pagination", "page"} {
		if nested, ok := data[key].(map[string]any); ok && responseHasMore(nested) {
			return true
		}
	}
	return false
}

func recordID(record map[string]any) string {
	for _, key := range []string{"recordId", "record_id", "id"} {
		if value, ok := record[key].(string); ok && strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
	}
	return ""
}

func verifyRecordCells(record map[string]any, expected map[string]any, fieldTypes map[string]string) error {
	return compareRecordCells(record, expected, fieldTypes, nil, recordCellComparison{equal: recordCellValueEqual})
}

type recordCellComparison struct {
	equal   func(got, want any, fieldType string) bool
	project func(got, want any, fieldType string) bool
	missing func(want any, fieldType string) bool
}

func compareRecordCells(record, expected map[string]any, fieldTypes map[string]string, projected *[]string, comparison recordCellComparison) error {
	var fields []string
	actual, ok := record["cells"].(map[string]any)
	if !ok {
		return fmt.Errorf("read-back record %q is missing cells", recordID(record))
	}
	for fieldID, want := range expected {
		got, exists := actual[fieldID]
		fieldType := fieldTypes[fieldID]
		if !exists {
			if (isMultiSelectFieldType(fieldType) || strings.EqualFold(fieldType, "attachment")) && isEmptyJSONList(want) {
				continue
			}
			if strings.EqualFold(fieldType, "text") && isEmptyRecordText(want) {
				continue
			}
			if comparison.missing != nil && comparison.missing(want, fieldType) {
				continue
			}
			return &recordReadbackMismatchError{fieldID: fieldID}
		}
		if !comparison.equal(got, want, fieldType) {
			if projected != nil && comparison.project(got, want, fieldType) {
				fields = append(fields, fieldID)
				continue
			}
			return &recordReadbackMismatchError{fieldID: fieldID}
		}
	}
	if len(fields) > 0 {
		*projected = uniqueStrings(append(*projected, fields...))
	}
	return nil
}

// recordCellValueEqual accepts scalar projections only for proven field types.
// Comparison is intentionally asymmetric: a scalar write may read
// back as {id,name}; an ID object may gain a current name. An object write
// must never be verified by a scalar response that dropped the requested ID
// or other identity fields. Notable may
// omit or return null for an empty multi-select, so that projection is accepted
// only after get_fields proves the field type.
func recordCellValueEqual(got, want any, fieldType string) bool {
	if strings.EqualFold(fieldType, "attachment") {
		return recordAttachmentValueEqual(got, want)
	}
	if reflect.DeepEqual(got, want) {
		return true
	}
	if got == nil && strings.EqualFold(fieldType, "text") && isEmptyRecordText(want) {
		return true
	}
	if isMultiSelectFieldType(fieldType) && got == nil && isEmptyJSONList(want) {
		return true
	}
	switch strings.ToLower(fieldType) {
	case "number", "currency", "progress", "rating":
		actual, actualOK := recordNumericValue(got)
		expected, expectedOK := recordNumericValue(want)
		return actualOK && expectedOK && actual.Cmp(expected) == 0
	case "date":
		return recordDateValueEqual(got, want)
	case "url":
		return recordURLValueEqual(got, want)
	}
	if strings.EqualFold(fieldType, "singleSelect") {
		return selectionObjectMatchesValue(got, want)
	}
	if !isMultiSelectFieldType(fieldType) {
		return false
	}
	gotList, gotOK := got.([]any)
	wantList, wantOK := want.([]any)
	if !gotOK || !wantOK || len(gotList) != len(wantList) || !selectionLikeList(gotList) || !selectionLikeList(wantList) {
		return false
	}
	used := make([]bool, len(gotList))
	for _, wantItem := range wantList {
		matched := false
		for index, gotItem := range gotList {
			if used[index] || (!reflect.DeepEqual(gotItem, wantItem) && !selectionObjectMatchesValue(gotItem, wantItem)) {
				continue
			}
			used[index] = true
			matched = true
			break
		}
		if !matched {
			return false
		}
	}
	return true
}

// recordNumericValue compares JSON decimal representations without float64
// rounding. Objects, booleans, NaN and non-JSON numeric strings are not numbers.
func recordNumericValue(value any) (*big.Rat, bool) {
	raw, err := json.Marshal(value)
	if text, ok := value.(string); ok {
		raw = []byte(text)
	}
	if err != nil {
		return nil, false
	}
	decoder := json.NewDecoder(strings.NewReader(string(raw)))
	decoder.UseNumber()
	var decoded any
	if !json.Valid(raw) || decoder.Decode(&decoded) != nil {
		return nil, false
	}
	number, ok := decoded.(json.Number)
	if !ok {
		return nil, false
	}
	text := string(number)
	// Verification must not allocate huge integers for an untrusted exponent.
	// Outside this conservative range, leave the value unverified.
	if len(text) > 128 {
		return nil, false
	}
	if i := strings.IndexAny(text, "eE"); i >= 0 {
		exponent, err := strconv.Atoi(text[i+1:])
		if err != nil || exponent < -1000 || exponent > 1000 {
			return nil, false
		}
	}
	return new(big.Rat).SetString(text)
}

func recordCellsMayNeedFields(record map[string]any, expected map[string]any) bool {
	actual, ok := record["cells"].(map[string]any)
	if !ok {
		return false
	}
	if len(recordAttachmentFields([]map[string]any{{"cells": expected}})) > 0 {
		return true
	}
	for fieldID, want := range expected {
		got, exists := actual[fieldID]
		if !exists {
			return true
		}
		if isEmptyJSONList(want) && (!exists || got == nil) {
			return true
		}
		if got == nil && isEmptyRecordText(want) {
			return true
		}
		_, object := want.(map[string]any)
		_, list := want.([]any)
		if exists && !reflect.DeepEqual(got, want) && (object || list || selectionProjectionShapes(got, want) || scalarProjectionShapes(got, want)) {
			return true
		}
	}
	return false
}

func isMultiSelectFieldType(fieldType string) bool {
	return strings.EqualFold(fieldType, "multipleSelect") || strings.EqualFold(fieldType, "multiSelect")
}

func isEmptyJSONList(value any) bool {
	items, ok := value.([]any)
	return ok && len(items) == 0
}

func isEmptyRecordText(value any) bool {
	text, ok := value.(string)
	return ok && text == ""
}

// Limit schema reads to scalar pairs that could be number/date projections.
func scalarProjectionShapes(got, want any) bool {
	actual, ok := got.(string)
	if !ok {
		return false
	}
	if _, ok := recordNumericValue(got); ok {
		_, numeric := recordNumericValue(want)
		return numeric
	}
	_, err := time.Parse(time.RFC3339Nano, actual)
	_, validDate := recordDateWriteTime(want)
	return err == nil && validDate
}

func selectionProjectionShapes(got, want any) bool {
	if object, gotObject := got.(map[string]any); gotObject {
		if expected, wantObject := want.(map[string]any); wantObject {
			_, gotID := object["id"].(string)
			_, wantID := expected["id"].(string)
			return gotID && wantID
		}
		_, wantScalar := want.(string)
		return wantScalar
	}
	if _, wantObject := want.(map[string]any); wantObject {
		_, gotScalar := got.(string)
		return gotScalar
	}
	gotList, gotOK := got.([]any)
	wantList, wantOK := want.([]any)
	return gotOK && wantOK && selectionLikeList(gotList) && selectionLikeList(wantList)
}

type recordFieldTypeResolver struct {
	rt               *shortcut.RuntimeContext
	baseID, tableID  string
	projected        []string
	loaded           bool
	fieldTypes       map[string]string
	fieldTypeLoadErr error
	fields           []map[string]any
}

func newRecordFieldTypeResolver(rt *shortcut.RuntimeContext, baseID, tableID string) *recordFieldTypeResolver {
	return &recordFieldTypeResolver{rt: rt, baseID: baseID, tableID: tableID}
}

func resolvedRecordFieldTypeResolver(fields []map[string]any) *recordFieldTypeResolver {
	return &recordFieldTypeResolver{loaded: true, fields: fields, fieldTypes: recordFieldTypesFromFields(fields)}
}

func (r *recordFieldTypeResolver) verify(record map[string]any, expected map[string]any) error {
	return r.compare(record, expected, &r.projected)
}

func (r *recordFieldTypeResolver) compare(record, expected map[string]any, projected *[]string) error {
	return r.compareWith(record, expected, projected, recordCellComparison{
		equal: recordCellValueEqual, project: projectedRecordValue,
	})
}

func (r *recordFieldTypeResolver) compareWith(record, expected map[string]any, projected *[]string, comparison recordCellComparison) error {
	exactErr := compareRecordCells(record, expected, nil, nil, comparison)
	attachment := len(recordAttachmentFields([]map[string]any{{"cells": expected}})) > 0
	if (exactErr == nil && !attachment) || !recordCellsMayNeedFields(record, expected) {
		return exactErr
	}
	fieldTypes, err := r.resolve()
	if err != nil {
		return &recordMetadataError{fmt.Errorf("cannot load fields for record verification: %w", err)}
	}
	canonical, err := recordVerificationCells(expected, record["cells"].(map[string]any), r.fields)
	if err != nil {
		return &recordMetadataError{err}
	}
	for _, fieldID := range recordAttachmentFields([]map[string]any{{"cells": canonical}}) {
		if !strings.EqualFold(fieldTypes[fieldID], "attachment") {
			return &recordMetadataError{fmt.Errorf("cannot establish attachment type for field %s", fieldID)}
		}
	}
	return compareRecordCells(record, canonical, fieldTypes, projected, comparison)
}

// Only verification expectations are rewritten. Writes retain the server's
// field addressing semantics; unreadable/ambiguous metadata cannot prove success.
func recordVerificationCells(expected, actual map[string]any, fields []map[string]any) (map[string]any, error) {
	byID := map[string]int{}
	byName := map[string][]string{}
	namesComplete := true
	for _, field := range fields {
		id := stringValue(field, "fieldId", "id")
		name := stringValue(field, "fieldName", "name")
		byID[id]++
		byName[name] = append(byName[name], id)
		if name == "" {
			namesComplete = false
		}
	}
	canonical := make(map[string]any, len(expected))
	for selector, want := range expected {
		id := selector
		_, present := actual[selector]
		if byID[id] == 0 && !present {
			matches := byName[selector]
			// Match names exactly, as the server does. Do not infer selector
			// kind from an ID prefix or broaden name matching in the verifier.
			if !namesComplete || len(matches) != 1 {
				return nil, fmt.Errorf("cannot uniquely resolve field %q for record verification", selector)
			}
			id = matches[0]
		}
		if id == "" || byID[id] > 1 {
			return nil, fmt.Errorf("invalid field ID for record verification of %q", selector)
		}
		if previous, exists := canonical[id]; exists && !reflect.DeepEqual(previous, want) {
			return nil, fmt.Errorf("conflicting expectations for field %q; record verification is incomplete", id)
		}
		canonical[id] = want
	}
	return canonical, nil
}

func (r *recordFieldTypeResolver) resolve() (map[string]string, error) {
	if !r.loaded {
		r.loaded = true
		r.fields, r.fieldTypeLoadErr = loadRecordFields(r.rt, r.baseID, r.tableID)
		r.fieldTypes = recordFieldTypesFromFields(r.fields)
	}
	return r.fieldTypes, r.fieldTypeLoadErr
}

func loadRecordFields(rt *shortcut.RuntimeContext, baseID, tableID string) ([]map[string]any, error) {
	data, err := rt.CallMCPData(serverMain, "get_fields", map[string]any{"baseId": baseID, "tableId": tableID})
	if err != nil {
		return nil, err
	}
	fields, found, err := aitabletarget.FindObjectList(data, "fields", "fieldList")
	if err != nil {
		return nil, err
	}
	if !found || len(fields) == 0 {
		return nil, fmt.Errorf("get_fields response is missing a non-empty fields collection")
	}
	next, more, known := aitabletarget.Pagination(data)
	if more || (next != "" && !known) {
		return nil, fmt.Errorf("get_fields response is incomplete; field metadata is unavailable")
	}
	return fields, nil
}

func recordFieldTypesFromFields(fields []map[string]any) map[string]string {
	fieldTypes := make(map[string]string, len(fields))
	for _, field := range fields {
		fieldID := strings.TrimSpace(stringValue(field, "fieldId", "id"))
		fieldType := strings.TrimSpace(stringValue(field, "type", "fieldType"))
		if fieldID != "" && fieldType != "" {
			fieldTypes[fieldID] = fieldType
		}
	}
	return fieldTypes
}

// selectionObjectMatchesValue accepts the server's current option name only
// when the requested stable ID survives. Unrecognized requested keys and scalar
// responses cannot prove an object write.
func selectionObjectMatchesValue(got, want any) bool {
	if expected, ok := want.(map[string]any); ok {
		actual, ok := got.(map[string]any)
		if !ok {
			return false
		}
		id, ok := expected["id"].(string)
		if !ok || strings.TrimSpace(id) == "" || actual["id"] != id {
			return false
		}
		for key := range expected {
			if key != "id" && key != "name" {
				return false
			}
		}
		return true
	}
	return selectionObjectMatchesScalar(got, want)
}

// recordURLValueEqual recognizes only the documented string-to-{text,link}
// conversion, after get_fields has established that this is a URL field.
func recordURLValueEqual(got, want any) bool {
	expected, ok := want.(string)
	if !ok {
		return false
	}
	actual, ok := got.(map[string]any)
	return ok && actual["text"] == expected && actual["link"] == expected
}

func selectionObjectMatchesScalar(objectValue, scalarValue any) bool {
	object, ok := objectValue.(map[string]any)
	if !ok {
		return false
	}
	scalar, ok := scalarValue.(string)
	if !ok {
		return false
	}
	for _, key := range []string{"id", "name", "optionId", "optionName"} {
		if value, exists := object[key].(string); exists && value == scalar {
			return true
		}
	}
	return false
}

func selectionLikeList(values []any) bool {
	for _, value := range values {
		switch typed := value.(type) {
		case string:
		case map[string]any:
			if _, hasID := typed["id"]; !hasID {
				if _, hasName := typed["name"]; !hasName {
					if _, hasOptionID := typed["optionId"]; !hasOptionID {
						if _, hasOptionName := typed["optionName"]; !hasOptionName {
							return false
						}
					}
				}
			}
		default:
			return false
		}
	}
	return true
}

func sortedMapKeys(values map[string]any) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func boolCount(value bool) int {
	if value {
		return 1
	}
	return 0
}
