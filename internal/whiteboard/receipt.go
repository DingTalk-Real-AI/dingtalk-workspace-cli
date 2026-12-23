// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0

package whiteboard

import (
	"encoding/json"
	"maps"
	"math"
	"reflect"
	"strings"

	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
)

// WriteReceipt is the candidate Solution 2.0 business receipt, independent of
// the legacy resultJson. It records evidence; it never authorizes another write.
type WriteReceipt struct {
	Data, Envelope, Request map[string]any
	Tool, Status            string
	Previous, Committed     int64
	knownCommit, valid      bool
}

// ServicePayload accepts the metadata's ServiceResult.result and the existing
// flat MCP object. The outer business status always wins over inner fields.
func ServicePayload(data map[string]any) map[string]any {
	if content, ok := data["content"].(map[string]any); ok {
		data = content
	}
	if result, ok := data["result"].(map[string]any); ok {
		out := maps.Clone(result)
		for _, key := range []string{"success", "errorCode", "errorMsg", "errorMessage"} {
			if value, present := data[key]; present {
				out[key] = value
			}
		}
		return out
	}
	return data
}

// NormalizeWriteReceipt returns nil for legacy responses without the new field
// (including the optional Java DTO's null), or the verified legacy gateway
// placeholder. An unsupported OP receipt must never fall through to legacy.
// Field relationships follow Solution 91e5cb7 WhiteboardReceiptProjector.
func NormalizeWriteReceipt(data map[string]any, tool string, request map[string]any) (*WriteReceipt, error) {
	if _, legacy := LegacyGatewayResponse(data, tool, request); legacy {
		return nil, nil
	}
	original, headerConflict := data, false
	layers := []map[string]any{data}
	if content, ok := data["content"].(map[string]any); ok {
		for _, key := range []string{"success", "errorCode", "errorMsg", "errorMessage"} {
			if value, present := data[key]; present && !reflect.DeepEqual(value, content[key]) {
				headerConflict = true
			}
		}
		data = content
		layers = append(layers, content)
	}
	body := ServicePayload(data)
	raw, present := body["writeReceipt"]
	receiptConflict := false
	// Every supported wrapper can carry commit evidence. A nested APPLIED
	// cannot erase an outer UNKNOWN, nor may an outer ACK fall through to
	// legacy when the inner body omits its receipt. Optional nulls carry no ACK.
	for _, layer := range layers {
		if other, exists := layer["writeReceipt"]; exists && other != nil {
			if !present || raw == nil {
				present, raw, receiptConflict = true, other, true
			} else if !reflect.DeepEqual(other, raw) {
				receiptConflict = true
			}
		}
	}
	if !present || raw == nil {
		return nil, nil
	}
	fields, object := raw.(map[string]any)
	r := &WriteReceipt{Data: maps.Clone(fields), Envelope: data, Request: maps.Clone(request), Tool: tool}
	if headerConflict {
		r.Envelope = original
	}
	fail := func() (*WriteReceipt, error) { return r, r.Failure("whiteboard_receipt_invalid", nil) }
	if !object || len(fields) == 0 {
		return fail()
	}
	r.Status, _ = fields["status"].(string)
	if receiptConflict {
		return fail()
	}
	if fields["receiptVersion"] != "2.0" || fields["retryable"] != false || !receiptText(fields["nodeId"]) || fields["nodeId"] != request["nodeId"] || fields["mode"] != request["mode"] {
		return fail()
	}
	if tool == EmbeddedUpdateTool {
		if fields["docType"] != "DOC" || fields["partId"] != request["partId"] {
			return fail()
		}
	} else if tool != StandaloneUpdateTool || (fields["docType"] != "DRAW" && fields["docType"] != "WBD") || fields["partId"] != nil || fields["requestId"] != request["requestId"] {
		return fail()
	}
	for _, key := range []string{"nodeId", "partId", "pageId", "mode", "requestId"} {
		if value, exists := body[key]; exists && value != nil && !reflect.DeepEqual(value, fields[key]) {
			return fail()
		}
	}
	if page, provided := request["pageId"]; provided && fields["pageId"] != page {
		return fail()
	}
	unsubmitted := fields["commitState"] == "not_submitted" && fields["submitted"] == false && fields["executionStarted"] == false && fields["committedRevision"] == nil
	if r.Status == "REJECTED" {
		r.valid = unsubmitted && fields["verifiedRevision"] == nil
		return r, r.Failure("whiteboard_rejected", nil)
	}
	previous, ok := receiptRevision(fields["previousRevision"])
	if !ok || previous > math.MaxInt32 {
		return fail()
	}
	r.Previous = previous
	if expected, provided := request["expectedRevision"]; provided {
		value, valid := receiptRevision(expected)
		if !valid || value != previous {
			return fail()
		}
	}
	if r.Status == "NO_CHANGE" {
		verified, valid := receiptRevision(fields["verifiedRevision"])
		r.valid = unsubmitted && fields["mode"] == "overwrite" && valid && verified == previous
		// The provider has explicitly not admitted old/new NO_CHANGE compatibility.
		return r, r.Failure("whiteboard_receipt_unsupported", nil)
	}
	if !receiptText(fields["guid"]) || fields["executionStarted"] != true {
		return fail()
	}
	if r.Status == "UNKNOWN" {
		r.valid = fields["commitState"] == "unknown" && fields["submitted"] == nil && fields["committedRevision"] == nil && fields["verifiedRevision"] == nil
		return r, r.Failure("whiteboard_commit_unknown", nil)
	}
	committed, ok := receiptRevision(fields["committedRevision"])
	r.knownCommit = (r.Status == "APPLIED" || r.Status == "COMMITTED_UNVERIFIED") && fields["commitState"] == "committed" && fields["submitted"] == true && ok && committed > previous
	if !r.knownCommit {
		return fail()
	}
	r.Committed = committed
	for _, key := range []string{"previousRevision", "committedRevision"} {
		if value, exists := body[key]; exists && value != nil {
			actual, valid := receiptRevision(value)
			wanted, _ := receiptRevision(fields[key])
			if !valid || actual != wanted {
				return fail()
			}
		}
	}
	if r.Status == "COMMITTED_UNVERIFIED" {
		r.valid = fields["verifiedRevision"] == nil
		return r, r.Failure("whiteboard_committed_unverified", nil)
	}
	// Java ServiceResult serialization may include the DTO class name. It is
	// transport metadata, not commit proof; all receipt relationships still apply.
	if name, present := fields["class"]; present && name != "com.dingtalk.doc.solution.api.result.mcp.whiteboard.WhiteboardWriteReceipt" {
		return fail()
	}
	allowed := map[string]bool{}
	for _, key := range strings.Fields("receiptVersion status commitState submitted executionStarted retryable nodeId partId pageId docType mode requestId guid previousRevision committedRevision verifiedRevision createdNodeIds idMap deletedNodeCount idempotentReplay message reason generationEvidence verificationEvidence class") {
		allowed[key] = true
	}
	for key := range fields {
		if !allowed[key] {
			return fail()
		}
	}
	verified, ok := receiptRevision(fields["verifiedRevision"])
	proof, _ := fields["verificationEvidence"].(map[string]any)
	proofVersion, proofOK := receiptRevision(proof["revision"])
	generation, _ := fields["generationEvidence"].(map[string]any)
	operations, operationsOK := receiptRevision(generation["operationCount"])
	if !ok || verified != committed || committed > math.MaxInt32 || !proofOK || proofVersion != committed || proof["targetMatches"] != true || proof["createdNodesMatch"] != true || proof["otherTargetsUnchanged"] != true || !operationsOK || operations == 0 || !receiptText(fields["pageId"]) {
		return fail()
	}
	var nodes []struct {
		ID string `json:"id"`
	}
	encoded, _ := request["nodes"].(string)
	created, createdOK := fields["createdNodeIds"].([]any)
	idMap, mapOK := fields["idMap"].(map[string]any)
	deleted, deletedOK := receiptRevision(fields["deletedNodeCount"])
	if json.Unmarshal([]byte(encoded), &nodes) != nil || !createdOK || !mapOK || !deletedOK || len(created) != len(nodes) || len(idMap) != len(nodes) {
		return fail()
	}
	seen := map[string]bool{}
	for index, node := range nodes {
		id, valid := created[index].(string)
		if node.ID == "" || !valid || !receiptText(id) || seen[id] || idMap[node.ID] != id {
			return fail()
		}
		seen[id] = true
	}
	if fields["mode"] == "overwrite" {
		input, inputOK := receiptRevision(proof["inputNodeCount"])
		target, targetOK := receiptRevision(proof["targetNodeCount"])
		if !inputOK || !targetOK || input != int64(len(nodes)) || target != input {
			return fail()
		}
	} else if len(nodes) == 0 || deleted != 0 {
		return fail()
	}
	if data["success"] != true || headerConflict {
		return fail()
	}
	if code, ok := body["errorCode"].(string); ok && code != "" && code != "0" {
		return fail()
	}
	if message, ok := body["errorMsg"].(string); ok && message != "" {
		return fail()
	}
	r.valid = true
	return r, nil
}

// Failure retains the original ACK, never a conflicting verification version or
// success counters. It does not manufacture a recovery tool or retry command.
func (r *WriteReceipt) Failure(reason string, cause error) error {
	summary := make(map[string]any)
	for _, key := range []string{"receiptVersion", "nodeId", "partId", "pageId", "docType", "mode", "requestId", "guid", "reason"} {
		if value, present := r.Data[key].(string); present {
			summary[key] = value
		}
	}
	// Keep reported Long evidence even when a future protocol or identity
	// conflict prevents proving ACK ownership. Only knownCommit below may
	// promote it to a confirmed commit in the outer failure details.
	for _, key := range []string{"previousRevision", "committedRevision"} {
		if _, valid := receiptRevision(r.Data[key]); valid {
			summary[key] = r.Data[key]
		}
	}
	if r.knownCommit {
		summary["status"], summary["commitState"] = "COMMITTED_UNVERIFIED", "committed"
		summary["submitted"], summary["executionStarted"], summary["retryable"] = true, true, false
		summary["committedRevision"] = r.Data["committedRevision"]
	} else if r.valid {
		for _, key := range []string{"status", "commitState", "submitted", "executionStarted", "retryable", "verifiedRevision"} {
			if value, present := r.Data[key]; present {
				summary[key] = value
			}
		}
	}
	details := make(map[string]any)
	for _, key := range []string{"nodeId", "partId", "pageId", "mode", "requestId", "expectedRevision"} {
		if value, present := r.Request[key]; present {
			details[key] = value
		}
	}
	details["verified"], details["writeReceipt"] = false, summary
	if r.knownCommit {
		details["commitState"], details["committedRevision"] = "committed", r.Data["committedRevision"]
	}
	message, _ := r.Envelope["errorMsg"].(string)
	if message == "" {
		message, _ = r.Envelope["errorMessage"].(string)
	}
	if message == "" {
		message = "白板业务回执未证明已完成；保留原提交证据并只读对账"
		if cause != nil {
			message += ": " + cause.Error()
		}
	}
	code, _ := r.Envelope["errorCode"].(string)
	opts := []apperrors.Option{apperrors.WithOperation(ServerID + "/" + r.Tool), apperrors.WithOrigin("mcp"), apperrors.WithFailureStage("response_validation"), apperrors.WithRetryable(false), apperrors.WithReason(reason), apperrors.WithDetails(details), apperrors.WithCause(cause), apperrors.WithServerDiag(apperrors.ServerDiagnostics{ServerErrorCode: code}), apperrors.WithHint("保留原 requestId/GUID 和提交版本，只读对账；不要重发写入、重复上传或改用 latest 证明成功")}
	started := true
	if r.valid {
		if value, ok := r.Data["executionStarted"].(bool); ok {
			started = value
		}
	}
	opts = append(opts, apperrors.WithExecutionStarted(started))
	return apperrors.NewAPI(message, opts...)
}

func receiptText(value any) bool {
	text, ok := value.(string)
	return ok && strings.TrimSpace(text) != ""
}

func receiptRevision(raw any) (int64, bool) {
	var value int64
	switch n := raw.(type) {
	case json.Number:
		parsed, err := n.Int64()
		if err != nil {
			return 0, false
		}
		value = parsed
	case int:
		value = int64(n)
	case int64:
		value = n
	case float64:
		if math.IsNaN(n) || n < 0 || n > 9007199254740991 || n != math.Trunc(n) {
			return 0, false
		}
		value = int64(n)
	default:
		return 0, false
	}
	return value, value >= 0
}
