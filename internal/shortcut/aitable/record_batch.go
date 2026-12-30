// Copyright 2026 Alibaba Group
// SPDX-License-Identifier: Apache-2.0

package aitable

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"sort"
	"strings"
	"time"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/aitableprotocol"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/helpers"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/shortcut"
	"github.com/google/uuid"
)

const (
	recordBatchSize       = 100
	maxCompositeRecordRun = 10000
)

var recordUpsertReadbackDelays = []time.Duration{500 * time.Millisecond, 1500 * time.Millisecond}

var recordReadbackWait = func(ctx context.Context, delay time.Duration) error {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// recordReadbackPendingError marks a verification difference that can be
// explained by eventual consistency. It allows record creation and upsert to
// retry only reads while keeping permanent write-response contract failures fast.
type recordReadbackPendingError struct {
	cause error
}

func (e *recordReadbackPendingError) Error() string { return e.cause.Error() }
func (e *recordReadbackPendingError) Unwrap() error { return e.cause }

func pendingRecordReadback(cause error) error {
	if cause == nil {
		return nil
	}
	return &recordReadbackPendingError{cause: cause}
}

func isPendingRecordReadback(err error) bool {
	var pending *recordReadbackPendingError
	return errors.As(err, &pending)
}

func parseRecordObjects(raw string, requireRecordID bool) ([]map[string]any, error) {
	value, err := parseJSONAny("records", raw)
	if err != nil {
		return nil, err
	}
	list, ok := value.([]any)
	if !ok || len(list) == 0 {
		return nil, apperrors.NewValidation("--records 必须是非空 JSON 数组")
	}
	if len(list) > maxCompositeRecordRun {
		return nil, apperrors.NewValidation(fmt.Sprintf("--records 最多接受 %d 条，got %d", maxCompositeRecordRun, len(list)))
	}
	out := make([]map[string]any, 0, len(list))
	for index, item := range list {
		record, ok := item.(map[string]any)
		if !ok {
			return nil, apperrors.NewValidation(fmt.Sprintf("--records[%d] 必须是 JSON 对象", index))
		}
		cells, ok := record["cells"].(map[string]any)
		if !ok || len(cells) == 0 {
			return nil, apperrors.NewValidation(fmt.Sprintf("--records[%d].cells 必须是非空 JSON 对象", index))
		}
		if requireRecordID && recordID(record) == "" {
			return nil, apperrors.NewValidation(fmt.Sprintf("--records[%d] 缺少 recordId", index))
		}
		out = append(out, record)
	}
	if !requireRecordID {
		if err := aitableprotocol.ValidateCreateRows(list, true); err != nil {
			return nil, apperrors.NewValidation(err.Error())
		}
	}
	return out, nil
}

func executeRecordUpdateBatches(rt *shortcut.RuntimeContext) error {
	records, err := parseRecordObjects(rt.Str("records"), true)
	if err != nil {
		return err
	}
	return executeRecordBatches(rt, "record_update", "update_records", serverMain, records, verifyUpdateBatch)
}

func executeRecordUpsertBatches(rt *shortcut.RuntimeContext) error {
	records, err := parseRecordObjects(rt.Str("records"), false)
	if err != nil {
		return err
	}
	clientToken := strings.TrimSpace(rt.Str("client-token"))
	if err := aitableprotocol.ValidateClientToken(clientToken); err != nil {
		return apperrors.NewValidation("--client-token: " + err.Error())
	}
	if clientToken != "" && len(records) > recordBatchSize {
		return apperrors.NewValidation(
			fmt.Sprintf("--client-token 仅支持单批最多 %d 条记录；超过 %d 条请拆分后为每批使用不同的 UUID v4", recordBatchSize, recordBatchSize),
		)
	}
	return executeRecordBatches(rt, "record_upsert", "record_upsert", serverHelper, records, verifyUpsertBatch)
}

func executeRecordDeleteBatches(rt *shortcut.RuntimeContext) error {
	ids, err := parseRecordIDs(rt.StrSlice("record-ids"))
	if err != nil {
		return err
	}
	baseID, tableID := rt.Str("base-id"), rt.Str("table-id")
	result := newCompositeResult("record_delete")
	result.RequestedCount = len(ids)
	for offset := 0; offset < len(ids); offset += recordBatchSize {
		end := minInt(offset+recordBatchSize, len(ids))
		result.Plan = append(result.Plan, compositeStep{
			Index: len(result.Plan) + 1, Name: "delete record batch", Tool: "delete_records",
			Status: "planned", Offset: offset, Count: end - offset,
		})
	}
	if rt.DryRun() {
		result.Status = "planned"
		result.Executed = false
		return rt.Output(result)
	}

	existingIDs, err := queryExistingRecordIDs(rt, baseID, tableID, ids)
	if err != nil {
		return err
	}
	existingSet := make(map[string]bool, len(existingIDs))
	for _, id := range existingIDs {
		existingSet[id] = true
	}
	missingIDs := make([]string, 0, len(ids)-len(existingIDs))
	for _, id := range ids {
		if !existingSet[id] {
			missingIDs = append(missingIDs, id)
		}
	}
	result.Resolved = map[string]any{
		"existingRecordIds": existingIDs,
		"missingRecordIds":  missingIDs,
	}
	result.Plan = nil
	for offset := 0; offset < len(existingIDs); offset += recordBatchSize {
		end := minInt(offset+recordBatchSize, len(existingIDs))
		result.Plan = append(result.Plan, compositeStep{
			Index: len(result.Plan) + 1, Name: "delete existing record batch", Tool: "delete_records",
			Status: "planned", Offset: offset, Count: end - offset,
		})
	}
	if len(existingIDs) == 0 {
		result.Status = "unchanged"
		result.Executed = false
		result.Verification = map[string]any{"status": "verified_absent_before_write", "missingCount": len(missingIDs)}
		result.Result = map[string]any{"deletedCount": 0, "missingCount": len(missingIDs), "batchCount": 0}
		return rt.Output(result)
	}

	for offset := 0; offset < len(existingIDs); offset += recordBatchSize {
		end := minInt(offset+recordBatchSize, len(existingIDs))
		batch := existingIDs[offset:end]
		writeData, writeErr := rt.CallMCPWriteDataStrict(serverMain, "delete_records", map[string]any{
			"baseId": baseID, "tableId": tableID, "recordIds": batch, "confirm": true,
		})
		step := compositeStep{
			Index: len(result.CompletedSteps) + 1, Name: "delete record batch", Tool: "delete_records",
			Status: "completed", Offset: offset, Count: len(batch), Result: writeData,
		}
		if writeErr != nil {
			step.Status = "unknown"
			step.Error = writeErr.Error()
		}
		remaining, verifyErr := queryDeletedRecordsByIDs(rt, baseID, tableID, batch)
		if verifyErr == nil && len(remaining) > 0 {
			verifyErr = fmt.Errorf("read-back still contains deleted record IDs: %s", strings.Join(recordIDs(remaining), ","))
		}
		if verifyErr != nil {
			if step.Error == "" {
				step.Error = verifyErr.Error()
			}
			step.Status = "unknown"
			result.CompletedSteps = append(result.CompletedSteps, step)
			result.CompletedCount = offset
			result.FailedCount = len(existingIDs) - offset
			result.Status = "unknown"
			if offset > 0 {
				result.Status = "partial_success"
			}
			result.Verification = map[string]any{"status": "failed", "error": verifyErr.Error(), "batchOffset": offset}
			result.Checkpoint = map[string]any{"nextOffset": offset, "batchSize": recordBatchSize}
			if writeErr != nil {
				result.Warnings = append(result.Warnings, "write response error: "+writeErr.Error())
			}
			return compositeError(result, verifyErr, true)
		}
		if writeErr != nil {
			step.Status = "recovered"
			result.Warnings = append(result.Warnings, fmt.Sprintf("batch at offset %d had a write-response error but deletion was proven by read-back", offset))
		}
		step.Result = map[string]any{"status": "verified_absent", "recordIds": batch}
		result.CompletedSteps = append(result.CompletedSteps, step)
		result.CompletedCount = end
		result.KnownEffects = append(result.KnownEffects, map[string]any{"tool": "delete_records", "offset": offset, "recordIds": batch})
	}
	result.Verification = map[string]any{
		"status": "verified_absent", "verifiedCount": len(existingIDs),
		"missingBeforeWriteCount": len(missingIDs),
	}
	result.Result = map[string]any{
		"deletedCount": len(existingIDs), "missingCount": len(missingIDs),
		"batchCount": len(result.CompletedSteps),
	}
	return rt.Output(result)
}

type recordWriteFailure struct {
	groupRecovery        bool
	recoveryDecodeFailed bool
	Status               string `json:"status"`
	Error                struct {
		Type      string `json:"type"`
		Code      string `json:"code"`
		Retryable *bool  `json:"retryable"`
		Details   struct {
			WriteOutcome           string         `json:"writeOutcome"`
			MutationSubmitted      *bool          `json:"mutationSubmitted"`
			ClientToken            string         `json:"clientToken"`
			ReconcileTool          string         `json:"reconcileTool"`
			CreatedRecordIDs       []string       `json:"createdRecordIds"`
			UpdatedRecordIDs       []string       `json:"updatedRecordIds"`
			AttachmentVerification string         `json:"attachmentVerification"`
			AttachmentRecordIDs    []string       `json:"recordIds"`
			AttachmentFieldIDs     []string       `json:"fieldIds"`
			GroupOutcomes          map[string]any `json:"groupOutcomes"`
			Readback               string         `json:"readback"`
			MismatchedFieldID      string         `json:"mismatchedFieldId"`
		} `json:"details"`
	} `json:"error"`
}

// decodeRecordWriteFailure accepts structured recovery evidence without parsing
// prose, and applies the same bounded projection to typed and legacy receipts.
func decodeRecordWriteFailure(err error) recordWriteFailure {
	var cliErr *helpers.CLIError
	var appErr *apperrors.Error
	// Single and mixed receipts arrive as typed errors; decode fields, not prose.
	if errors.As(err, &appErr) && (appErr.Details["groupOutcomes"] != nil ||
		appErr.Reason == "ATTACHMENT_PREPARATION_UNAVAILABLE" || appErr.Reason == "CREATE_RECORDS_OUTCOME_UNKNOWN" ||
		appErr.Reason == "UPDATE_RECORDS_RESULT_UNKNOWN" || appErr.Reason == "DUPLICATE_CLIENT_TOKEN" ||
		(appErr.Reason == "ATTACHMENT_WRITE_UNCONFIRMED" && appErr.Details["attachmentVerification"] == "unconfirmed")) {
		var body recordWriteFailure
		body.Status, body.Error.Code = "error", appErr.Reason
		body.Error.Retryable = &appErr.Retryable
		raw, marshalErr := json.Marshal(appErr.Details)
		if marshalErr == nil && json.Unmarshal(raw, &body.Error.Details) == nil {
			return projectRecordWriteGroups(body)
		}
		// Keep the recovery obligation, never any partially decoded targets.
		body = recordWriteFailure{Status: "error", recoveryDecodeFailed: true}
		body.Error.Code = appErr.Reason
		return body
	}
	var raw string
	if errors.As(err, &cliErr) && cliErr.Code == helpers.CodeMCPToolError {
		raw = cliErr.Message
	} else if errors.As(err, &appErr) && (appErr.Reason == "business_error" || appErr.Reason == "mcp_tool_error") {
		raw = appErr.Message
	} else {
		return recordWriteFailure{}
	}
	var body recordWriteFailure
	if json.Unmarshal([]byte(raw), &body) != nil {
		return recordWriteFailure{}
	}
	return projectRecordWriteGroups(body)
}

// projectRecordWriteGroups excludes arbitrary nested payloads from the final
// composite result while preserving each group's independent recovery status.
func projectRecordWriteGroups(body recordWriteFailure) recordWriteFailure {
	body.Error.Details.GroupOutcomes, body.groupRecovery = helpers.ProjectAitableRecordGroupOutcomes(body.Error.Details.GroupOutcomes)
	return body
}

// needsReconciliation includes independently uncertain groups, regardless of
// which group's error was selected as the primary MCP error.
func (body recordWriteFailure) needsReconciliation() bool {
	if !body.groupRecovery && body.Error.Code != "DUPLICATE_CLIENT_TOKEN" && body.Error.Code != "REQUEST_ID_CONFLICT" &&
		(body.Error.Details.WriteOutcome == "NOT_ATTEMPTED" || body.Error.Details.WriteOutcome == "REJECTED") {
		return false
	}
	return body.Status == "error" && (body.recoveryDecodeFailed || body.groupRecovery || body.Error.Code == "DUPLICATE_CLIENT_TOKEN" ||
		body.Error.Code == "UPDATE_RECORDS_RESULT_UNKNOWN" ||
		body.Error.Code == "REQUEST_ID_CONFLICT" ||
		strings.HasSuffix(body.Error.Code, "_OUTCOME_UNKNOWN") ||
		helpers.AitableRecordWriteNeedsReconciliation(body.Error.Code, body.Error.Details.WriteOutcome, body.Error.Details.ClientToken, body.Error.Details.ReconcileTool) ||
		body.Error.Details.ReconcileTool == "get_record_write_result" ||
		(body.Error.Code == "ATTACHMENT_WRITE_UNCONFIRMED" && body.Error.Details.AttachmentVerification == "unconfirmed"))
}

// A duplicate token rejects this attempt, not the original mutation. Even a
// USER_ERROR can carry confirmed updates and an unknown creation group.
func isRecordWriteInputRejection(err error) bool {
	body := decodeRecordWriteFailure(err)
	return body.Status == "error" && !body.needsReconciliation() &&
		(body.Error.Type == "INPUT_ERROR" || body.Error.Type == "USER_ERROR") &&
		body.Error.Retryable != nil && !*body.Error.Retryable
}

func recordUpsertReconciliationError(rt *shortcut.RuntimeContext, result compositeResult, step compositeStep, batch []map[string]any, offset int, sentToken string, cause error, failure recordWriteFailure) error {
	details := failure.Error.Details
	if sentToken != "" && details.ClientToken != "" && details.ClientToken != sentToken {
		// A mismatched receipt cannot establish effects for this request. Keep
		// the original recovery key, but do not promote its IDs to known facts.
		details.CreatedRecordIDs, details.UpdatedRecordIDs = nil, nil
		details.AttachmentVerification = ""
		details.AttachmentRecordIDs, details.AttachmentFieldIDs = nil, nil
		details.GroupOutcomes = nil
		details.WriteOutcome, details.MutationSubmitted = "", nil
		details.Readback, details.MismatchedFieldID = "", ""
		result.Warnings = append(result.Warnings, "写入回执 token 与原请求不匹配；回执 ID 未采信，只能按原 token 对账。")
	}
	step.Status = "unknown"
	// Preserve acknowledgements separately from verification. In particular,
	// none of these IDs proves that the entire creation group completed.
	step.Result = map[string]any{"createdRecordIds": details.CreatedRecordIDs, "updatedRecordIds": details.UpdatedRecordIDs}
	result.CompletedSteps = append(result.CompletedSteps, step)
	result.Status = "unknown"
	result.CompletedCount = offset
	result.Verification = map[string]any{"status": "pending", "batchOffset": offset, "unverifiedCount": len(batch)}
	if details.WriteOutcome != "" {
		result.Verification["writeOutcome"] = details.WriteOutcome
	}
	if details.MutationSubmitted != nil {
		result.Verification["mutationSubmitted"] = *details.MutationSubmitted
	}
	if len(details.GroupOutcomes) > 0 {
		result.Verification["groupOutcomes"] = details.GroupOutcomes
	}
	if details.AttachmentVerification == "unconfirmed" {
		result.Verification["attachmentVerification"] = "unconfirmed"
		result.Verification["code"] = "ATTACHMENT_WRITE_UNCONFIRMED"
		result.Verification["recordIds"] = details.AttachmentRecordIDs
		result.Verification["fieldIds"] = details.AttachmentFieldIDs
	}
	copyRecordReadbackDiagnostics(result.Verification, details.Readback, details.MismatchedFieldID)
	for _, group := range []struct {
		name string
		ids  []string
	}{{"create", details.CreatedRecordIDs}, {"update", details.UpdatedRecordIDs}} {
		if len(group.ids) > 0 {
			result.KnownEffects = append(result.KnownEffects, map[string]any{"group": group.name, "recordIds": group.ids, "status": "acknowledged_not_verified"})
		}
	}
	baseID, tableID := rt.Str("base-id"), rt.Str("table-id")
	clientToken := sentToken
	if clientToken == "" {
		clientToken = details.ClientToken
	}
	result.Checkpoint["nextOffset"], result.Checkpoint["batchSize"] = offset, recordBatchSize
	result.Checkpoint["baseId"], result.Checkpoint["tableId"] = baseID, tableID
	// MCP uses clientToken for creation only. A caller-supplied token on an
	// update-only batch cannot establish a creation result to reconcile.
	if recordBatchHasCreates(batch) && clientToken != "" && aitableprotocol.ValidateClientToken(clientToken) == nil {
		result.Checkpoint["clientToken"] = clientToken
		files, _ := result.Checkpoint["writeIntentFiles"].([]string)
		var path string
		if len(files) > 0 {
			path = files[len(files)-1]
		}
		result.NextCommand = recordWriteRecoveryCommand(baseID, tableID, clientToken, path)
	}
	if ids := recordIDs(batch); len(ids) > 0 {
		result.Checkpoint["updateReadbackCommand"] = aitableRecoveryCommand("dws", "aitable", "+record-query", "--base-id", baseID, "--table-id", tableID, "--record-ids", strings.Join(ids, ","))
		if result.NextCommand == "" {
			result.NextCommand = result.Checkpoint["updateReadbackCommand"].(string)
		}
	}
	if details.AttachmentVerification == "unconfirmed" {
		if ids := uniqueStrings(details.AttachmentRecordIDs); len(ids) > 0 {
			// Creation reconciliation does not verify attachment cells. Keep a
			// separate read-back for acknowledged IDs, including created rows.
			command := aitableRecoveryCommand("dws", "aitable", "+record-query", "--base-id", baseID, "--table-id", tableID, "--record-ids", strings.Join(ids, ","))
			result.Checkpoint["attachmentReadbackCommand"] = command
			if result.NextCommand == "" {
				result.NextCommand = command
			}
		}
	}
	result.Warnings = append(result.Warnings, "写入结果或附件仍待核对；创建组使用原 token 对账，更新组按原记录 ID 独立读回。附件字段另按 checkpoint.attachmentReadbackCommand 核对已知 ID（若提供），创建对账不证明附件已确认。禁止重放整批写入（包括同一 token）；没有原 token 时不能完成创建对账。")
	return compositeError(result, cause, false)
}

func queryExistingRecordIDs(rt *shortcut.RuntimeContext, baseID, tableID string, ids []string) ([]string, error) {
	records, err := queryDeletedRecordsByIDs(rt, baseID, tableID, ids)
	if err != nil {
		return nil, err
	}
	wanted := make(map[string]bool, len(ids))
	for _, id := range ids {
		wanted[id] = true
	}
	present := make(map[string]bool, len(records))
	for index, record := range records {
		id := recordID(record)
		if id == "" {
			return nil, fmt.Errorf("delete preflight record %d is missing recordId", index)
		}
		if !wanted[id] {
			return nil, fmt.Errorf("delete preflight returned unexpected recordId %q", id)
		}
		if present[id] {
			return nil, fmt.Errorf("delete preflight returned duplicate recordId %q", id)
		}
		present[id] = true
	}
	existing := make([]string, 0, len(present))
	for _, id := range ids {
		if present[id] {
			existing = append(existing, id)
		}
	}
	return existing, nil
}

func parseRecordIDs(values []string) ([]string, error) {
	seen := map[string]bool{}
	ids := make([]string, 0, len(values))
	for _, value := range values {
		id := strings.TrimSpace(value)
		if id == "" {
			continue
		}
		if !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		return nil, apperrors.NewValidation("--record-ids 必须至少包含一个非空 recordId")
	}
	if len(ids) > maxCompositeRecordRun {
		return nil, apperrors.NewValidation(fmt.Sprintf("--record-ids 最多接受 %d 个唯一 ID，got %d", maxCompositeRecordRun, len(ids)))
	}
	// Stable ordering makes checkpoints and retries deterministic even when the
	// flag parser or a caller supplied IDs through more than one occurrence.
	sort.Strings(ids)
	return ids, nil
}

// recordBatchHasCreates reports whether an upsert batch has rows without a
// recordId, which the service creates rather than updates.
func recordBatchHasCreates(batch []map[string]any) bool {
	for _, record := range batch {
		if recordID(record) == "" {
			return true
		}
	}
	return false
}

// recordUpdateCells leaves explicit clear values intact and treats input null
// as omission. The caller uses the same cells for dispatch and read-back.
func recordUpdateCells(cells map[string]any) map[string]any {
	result := maps.Clone(cells)
	maps.DeleteFunc(result, func(_ string, value any) bool { return value == nil })
	return result
}

func effectiveRecordWriteBatch(tool string, records []map[string]any) []map[string]any {
	if tool != "update_records" && tool != "record_upsert" {
		return records
	}
	batch := make([]map[string]any, 0, len(records))
	for _, record := range records {
		if tool == "record_upsert" && recordID(record) == "" {
			batch = append(batch, record)
			continue
		}
		cells := recordUpdateCells(record["cells"].(map[string]any))
		if len(cells) == 0 {
			continue
		}
		effective := maps.Clone(record)
		effective["cells"] = cells
		batch = append(batch, effective)
	}
	return batch
}

type recordBatchVerifier func(*shortcut.RuntimeContext, string, string, []map[string]any, map[string]any) (map[string]any, error)

func executeRecordBatches(
	rt *shortcut.RuntimeContext,
	operation, tool, product string,
	records []map[string]any,
	verify recordBatchVerifier,
) error {
	baseID, tableID := rt.Str("base-id"), rt.Str("table-id")
	result := newCompositeResult(operation)
	result.Checkpoint = map[string]any{}
	result.RequestedCount = len(records)
	batches := make([][]map[string]any, 0, (len(records)+recordBatchSize-1)/recordBatchSize)
	for offset := 0; offset < len(records); offset += recordBatchSize {
		end := minInt(offset+recordBatchSize, len(records))
		// Keep checkpoint offsets in the original input, including skipped rows.
		batch := effectiveRecordWriteBatch(tool, records[offset:end])
		batches = append(batches, batch)
		status := "planned"
		if len(batch) == 0 {
			status = "skipped"
		}
		result.Plan = append(result.Plan, compositeStep{
			Index: len(result.Plan) + 1, Name: "write record batch", Tool: tool,
			Status: status, Offset: offset, Count: len(batch),
		})
	}
	if rt.DryRun() {
		result.Status = "planned"
		result.Executed = false
		return rt.Output(result)
	}

	// 创建分组的恢复身份在首笔写入前确认，仅在本次命令内复用。
	var writeIdentity string
	if tool == "record_upsert" && recordBatchHasCreates(records) {
		var err error
		writeIdentity, err = recordWriteIdentity(rt)
		if err != nil {
			if apperrors.DeclaresClassification(err) {
				return err
			}
			result.Executed = false
			result.Status = "failed"
			result.FailedCount = len(records)
			return compositeError(result, err, false)
		}
	}

	var projected []string
	verifiedCount := 0
	result.Executed = false
	for index, batch := range batches {
		offset := index * recordBatchSize
		end := minInt(offset+recordBatchSize, len(records))
		if len(batch) == 0 {
			result.CompletedSteps = append(result.CompletedSteps, result.Plan[index])
			result.CompletedCount = end
			continue
		}
		wireRecords := make([]any, 0, len(batch))
		for _, record := range batch {
			wireRecords = append(wireRecords, record)
		}
		params := map[string]any{"baseId": baseID, "tableId": tableID, "records": wireRecords}
		var clientToken string
		if tool == "record_upsert" {
			clientToken = strings.TrimSpace(rt.Str("client-token"))
			// The token only covers the creation group. Without one sent before
			// the write, a lost receipt leaves that group impossible to reconcile.
			if clientToken == "" && recordBatchHasCreates(batch) {
				clientToken = uuid.NewString()
			}
			if clientToken != "" {
				params["clientToken"] = clientToken
			}
		}
		if tool == "record_upsert" && recordBatchHasCreates(batch) {
			path, err := persistRecordWriteIntent(rt, batch, offset, clientToken, writeIdentity)
			if err != nil {
				result.CompletedCount = offset
				result.FailedCount = len(records) - offset
				result.Status = "failed"
				if verifiedCount > 0 {
					result.Status = "partial_success"
				}
				return compositeError(result, err, false)
			}
			files, _ := result.Checkpoint["writeIntentFiles"].([]string)
			result.Checkpoint["writeIntentFiles"] = append(files, path)
		}
		var writeData map[string]any
		var writeErr error
		result.Executed = true
		if tool == "create_records" {
			writeData, clientToken, writeErr = createRecordsReconciled(rt, baseID, tableID, wireRecords)
			if ids := createdRecordIDs(writeData); len(ids) > 0 {
				result.KnownEffects = append(result.KnownEffects, map[string]any{"tool": tool, "offset": offset, "clientToken": clientToken, "recordIds": ids})
			}
		} else {
			writeData, writeErr = rt.CallMCPWriteDataStrict(product, tool, params)
		}
		step := compositeStep{
			Index: len(result.CompletedSteps) + 1, Name: "write record batch", Tool: tool,
			Status: "completed", Offset: offset, Count: len(batch), Result: writeData,
		}
		if writeErr != nil {
			step.Status = "unknown"
			step.Error = writeErr.Error()
		}
		if failure := decodeRecordWriteFailure(writeErr); (tool == "record_upsert" || tool == "update_records") && failure.needsReconciliation() {
			return recordUpsertReconciliationError(rt, result, step, batch, offset, clientToken, writeErr, failure)
		}
		// A structured input rejection proves this batch was not accepted. Do
		// not replace it with an unrelated read-back mismatch or suggest retry.
		if isRecordWriteInputRejection(writeErr) {
			step.Status = "failed"
			result.CompletedSteps = append(result.CompletedSteps, step)
			result.CompletedCount = offset
			result.FailedCount = len(records) - offset
			result.Status = "failed"
			if verifiedCount > 0 {
				result.Status = "partial_success"
			}
			result.Checkpoint["nextOffset"], result.Checkpoint["batchSize"] = offset, recordBatchSize
			return compositeError(result, writeErr, false)
		}
		verification, verifyErr := verifyRecordBatchEventually(rt, tool, baseID, tableID, batch, writeData, verify)
		batchFields, _ := verification["unprovableFields"].([]string)
		if verifyErr == nil && writeErr != nil && len(batchFields) > 0 {
			verifyErr = writeErr
		}
		if verifyErr != nil {
			if fields := recordAttachmentRecoveryFields(rt, baseID, tableID, batch); len(fields) > 0 {
				cause := unconfirmedRecordAttachmentError(batch, writeData, fields, verifyErr)
				failure := decodeRecordWriteFailure(cause)
				return recordUpsertReconciliationError(rt, result, step, batch, offset, clientToken, cause, failure)
			}
			step.Status = "unknown"
			if step.Error == "" {
				step.Error = verifyErr.Error()
			}
			result.CompletedSteps = append(result.CompletedSteps, step)
			result.CompletedCount = offset
			result.FailedCount = len(records) - offset
			result.Status = "unknown"
			if verifiedCount > 0 {
				result.Status = "partial_success"
			}
			verificationStatus := "failed"
			if isPendingRecordReadback(verifyErr) {
				verificationStatus = "pending"
				ids := append(recordIDs(batch), createdRecordIDs(writeData)...)
				ids = uniqueStrings(ids)
				if len(ids) > 0 {
					result.NextCommand = aitableRecoveryCommand(
						"dws", "aitable", "+record-query",
						"--base-id", baseID,
						"--table-id", tableID,
						"--record-ids", strings.Join(ids, ","),
					)
				}
				if writeErr == nil {
					result.KnownEffects = append(result.KnownEffects, map[string]any{
						"tool": tool, "offset": offset, "count": len(batch),
						"status": "write_acknowledged_verification_pending",
					})
				}
			}
			result.Verification = map[string]any{"status": verificationStatus, "error": verifyErr.Error(), "batchOffset": offset}
			addRecordReadbackDiagnostics(result.Verification, verifyErr)
			result.Checkpoint["nextOffset"], result.Checkpoint["batchSize"] = offset, recordBatchSize
			if writeErr != nil {
				result.Warnings = append(result.Warnings, "write response error: "+writeErr.Error())
			}
			retryable := retryableRecordReadback(verifyErr) && len(batchFields) == 0
			if tool == "create_records" {
				retryable = false
				result.Checkpoint["clientToken"] = clientToken
				result.Checkpoint["createdRecordIds"] = createdRecordIDs(writeData)
				result.NextCommand = aitableRecoveryCommand("dws", "aitable", "+record-write-result", "--base-id", baseID, "--table-id", tableID, "--client-token", clientToken)
			}
			if tool == "record_upsert" && recordBatchHasCreates(batch) {
				retryable = false
				result.Checkpoint["clientToken"] = clientToken
				files := result.Checkpoint["writeIntentFiles"].([]string)
				result.NextCommand = recordWriteRecoveryCommand(baseID, tableID, clientToken, files[len(files)-1])
			}
			return compositeError(result, verifyErr, retryable)
		}
		if writeErr != nil {
			step.Status = "recovered"
			result.Warnings = append(result.Warnings, fmt.Sprintf("batch at offset %d had a write-response error but its final state was proven by read-back", offset))
		}
		projected = append(projected, batchFields...)
		step.Result = verification
		result.CompletedSteps = append(result.CompletedSteps, step)
		result.CompletedCount = end
		verifiedCount += len(batch)
		result.KnownEffects = append(result.KnownEffects, map[string]any{"tool": tool, "offset": offset, "count": len(batch)})
	}
	result.Verification = map[string]any{"status": "verified", "verifiedCount": verifiedCount}
	reportProjected(&result, projected)
	if !result.Executed {
		result.Verification["status"] = "skipped"
	}
	if len(recordAttachmentFields(records)) > 0 {
		result.Verification["attachmentVerification"] = "verified"
	}
	result.Result = map[string]any{"processedCount": len(records), "batchCount": len(result.CompletedSteps)}
	return rt.Output(result)
}

func verifyRecordBatchEventually(
	rt *shortcut.RuntimeContext,
	tool, baseID, tableID string,
	batch []map[string]any,
	writeData map[string]any,
	verify recordBatchVerifier,
) (map[string]any, error) {
	verification, err := verify(rt, baseID, tableID, batch, writeData)
	if (tool != "record_upsert" && tool != "create_records") || !isPendingRecordReadback(err) {
		return verification, err
	}
	ctx := context.Background()
	if rt != nil && rt.Command() != nil && rt.Command().Context() != nil {
		ctx = rt.Command().Context()
	}
	for _, delay := range recordUpsertReadbackDelays {
		if waitErr := recordReadbackWait(ctx, delay); waitErr != nil {
			return verification, pendingRecordReadback(waitErr)
		}
		verification, err = verify(rt, baseID, tableID, batch, writeData)
		if err == nil || !isPendingRecordReadback(err) {
			return verification, err
		}
	}
	return verification, err
}

func verifyUpdateBatch(rt *shortcut.RuntimeContext, baseID, tableID string, batch []map[string]any, _ map[string]any) (map[string]any, error) {
	return verifyUpdateBatchState(rt, baseID, tableID, batch, newRecordFieldTypeResolver(rt, baseID, tableID), false)
}

func verifyUpdateBatchState(rt *shortcut.RuntimeContext, baseID, tableID string, batch []map[string]any, resolver *recordFieldTypeResolver, pendingMissing bool) (map[string]any, error) {
	ids := recordIDs(batch)
	actual, err := queryRecordsByIDs(rt, baseID, tableID, ids)
	if err != nil {
		return nil, err
	}
	byID := make(map[string]map[string]any, len(actual))
	for _, record := range actual {
		byID[recordID(record)] = record
	}
	for _, expected := range batch {
		id := recordID(expected)
		got := byID[id]
		if got == nil {
			err := fmt.Errorf("read-back is missing updated record %s", id)
			if pendingMissing {
				return nil, pendingRecordReadback(err)
			}
			return nil, err
		}
		if err := resolver.verify(got, expected["cells"].(map[string]any)); err != nil {
			return nil, err
		}
	}
	verification := map[string]any{"status": "verified", "recordIds": ids}
	markProjected(verification, resolver.projected)
	return verification, nil
}

func verifyUpsertBatch(rt *shortcut.RuntimeContext, baseID, tableID string, batch []map[string]any, writeData map[string]any) (map[string]any, error) {
	resolver := newRecordFieldTypeResolver(rt, baseID, tableID)
	updates := make([]map[string]any, 0)
	creates := make([]map[string]any, 0)
	for _, record := range batch {
		if recordID(record) == "" {
			creates = append(creates, record)
		} else {
			updates = append(updates, record)
		}
	}
	verifiedIDs := make([]string, 0, len(batch))
	if len(updates) > 0 {
		verified, err := verifyUpdateBatchState(rt, baseID, tableID, updates, resolver, true)
		if err != nil {
			return nil, err
		}
		verifiedIDs = append(verifiedIDs, stringSlice(verified["recordIds"])...)
	}
	if len(creates) > 0 {
		createdIDs := createdRecordIDs(writeData)
		if len(createdIDs) != len(creates) {
			return nil, fmt.Errorf("record_upsert returned %d created record IDs for %d creates", len(createdIDs), len(creates))
		}
		actual, err := queryRecordsByIDs(rt, baseID, tableID, createdIDs)
		if err != nil {
			return nil, err
		}
		if err := matchCreatedCells(creates, actual, resolver); err != nil {
			return nil, err
		}
		verifiedIDs = append(verifiedIDs, createdIDs...)
	}
	verification := map[string]any{"status": "verified", "recordIds": verifiedIDs}
	markProjected(verification, resolver.projected)
	return verification, nil
}

func queryRecordsByIDs(rt *shortcut.RuntimeContext, baseID, tableID string, ids []string) ([]map[string]any, error) {
	return queryRecordsByIDParams(rt, map[string]any{"baseId": baseID, "tableId": tableID}, ids)
}

func queryRecordsByIDParams(rt *shortcut.RuntimeContext, params map[string]any, ids []string) ([]map[string]any, error) {
	// The service limits exact-ID responses to one 20-row page and may not
	// publish continuation for omitted IDs. Partition the IDs themselves;
	// retrying a cursor with the same 100 IDs cannot prove all rows.
	result := make([]map[string]any, 0, len(ids))
	chunkSize := recordQueryServicePageSize
	if limit, ok := params["limit"].(int); ok && limit > 0 && limit < chunkSize {
		chunkSize = limit
	}
	for offset := 0; offset < len(ids); offset += chunkSize {
		end := minInt(offset+chunkSize, len(ids))
		chunk := ids[offset:end]
		request := cloneAnyMap(params)
		request["recordIds"] = chunk
		delete(request, "cursor")
		window, err := queryRecordWindow(rt, request, len(chunk))
		if err != nil {
			return nil, err
		}
		if _, err = validateExactRecordQuery(window.Records, chunk); err != nil {
			return nil, err
		}
		result = append(result, window.Records...)
	}
	return result, nil
}

func queryDeletedRecordsByIDs(rt *shortcut.RuntimeContext, baseID, tableID string, ids []string) ([]map[string]any, error) {
	remaining := make([]map[string]any, 0)
	for offset := 0; offset < len(ids); offset += recordQueryServicePageSize {
		end := minInt(offset+recordQueryServicePageSize, len(ids))
		chunk := ids[offset:end]
		window, err := queryRecordWindow(rt, map[string]any{
			"baseId": baseID, "tableId": tableID, "recordIds": chunk,
		}, len(chunk))
		if err == nil {
			err = validateDeletionWindow(window, len(chunk))
		}
		if err != nil {
			return nil, err
		}
		remaining = append(remaining, window.Records...)
	}
	return remaining, nil
}

func validateDeletionWindow(window recordQueryWindow, requested int) error {
	if !window.Complete && len(window.Records) < requested {
		return fmt.Errorf("cannot verify deleted record IDs from an incomplete query: %s", window.StopReason)
	}
	return nil
}

func recordIDs(records []map[string]any) []string {
	out := make([]string, 0, len(records))
	seen := map[string]bool{}
	for _, record := range records {
		id := recordID(record)
		if id != "" && !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}

func uniqueStrings(values []string) []string {
	out := make([]string, 0, len(values))
	seen := make(map[string]bool, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" || seen[value] {
			continue
		}
		seen[value] = true
		out = append(out, value)
	}
	return out
}

func createdRecordIDs(data map[string]any) []string {
	seen := map[string]bool{}
	out := make([]string, 0)
	var walk func(any, bool)
	walk = func(value any, createdContext bool) {
		switch typed := value.(type) {
		case map[string]any:
			if createdContext {
				if id := recordID(typed); id != "" && !seen[id] {
					seen[id] = true
					out = append(out, id)
				}
			}
			for key, child := range typed {
				lower := strings.ToLower(key)
				nextContext := createdContext || strings.Contains(lower, "created") || lower == "newrecordids"
				walk(child, nextContext)
			}
		case []any:
			for _, child := range typed {
				if createdContext {
					if id, ok := child.(string); ok {
						id = strings.TrimSpace(id)
						if id != "" && !seen[id] {
							seen[id] = true
							out = append(out, id)
							continue
						}
					}
				}
				walk(child, createdContext)
			}
		}
	}
	walk(data, false)
	return out
}

func matchCreatedCells(expected, actual []map[string]any, resolver *recordFieldTypeResolver) error {
	if len(actual) != len(expected) {
		return pendingRecordReadback(fmt.Errorf("read-back returned %d created records, want %d", len(actual), len(expected)))
	}
	// Reads may be reordered. If an opaque projection can match two rows, a
	// later exact identity can displace the earlier match. Keep only the
	// projection evidence of the final one-to-one assignment.
	owner := make([]int, len(actual)) // input index + 1, or zero for a free row
	fields := make([][]string, len(actual))
	var pair func(int, []bool) bool
	var comparisonErr error
	pair = func(input int, seen []bool) bool {
		cells := expected[input]["cells"].(map[string]any)
		for _, occupied := range []bool{false, true} {
			for j, row := range actual {
				if seen[j] || (owner[j] != 0) != occupied {
					continue
				}
				var projected []string
				var err error
				if resolver == nil {
					err = verifyRecordCells(row, cells, nil)
				} else {
					err = resolver.compare(row, cells, &projected)
				}
				if err != nil {
					comparisonErr = err
					continue
				}
				seen[j] = true
				if !occupied || pair(owner[j]-1, seen) {
					owner[j] = input + 1
					fields[j] = projected
					return true
				}
			}
		}
		return false
	}
	for i := range expected {
		if !pair(i, make([]bool, len(actual))) {
			return comparisonErr
		}
	}
	if resolver != nil {
		for _, f := range fields {
			resolver.projected = uniqueStrings(append(resolver.projected, f...))
		}
	}
	return nil
}

func stringSlice(value any) []string {
	values, _ := value.([]string)
	return values
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
