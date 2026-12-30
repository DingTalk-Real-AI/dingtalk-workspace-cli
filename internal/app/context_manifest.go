// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package app

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"strings"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd/contract"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/jsonutil"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/transport"
)

const contextCompleteCreateTool = "context_set_create"
const contextCompleteAddTool = "context_set_sources_add"
const contextConnectorAddTool = "context_connector_sources_add"

func contextSourceFileFlag() corecmd.FlagSpec {
	return corecmd.FlagSpec{Name: "sources-file", Usage: "来源 JSON 数组文件；字段按来源类型填写，见命令帮助；与 --source 互斥", Bind: "sourcesFile"}
}

func contextSourceFileParam() contract.ParamDecl {
	return contract.ParamDecl{Name: "sources-file", Description: contextSourceInputDescription}
}

func contextSourcesExclusive() []corecmd.Constraint {
	return []corecmd.Constraint{{Kind: corecmd.MutuallyExclusive, Flags: []string{"source", "sources-file"}}}
}

func contextHasConnectorSources(sources []any) bool {
	for _, item := range sources {
		if item.(map[string]any)["sourceType"] == "EC_CONNECTOR" {
			return true
		}
	}
	return false
}

// Only references are accepted. Identity always comes from the trusted gateway.
type contextSourceReference struct {
	SourceType           string `json:"sourceType"`
	Platform             string `json:"platform"`
	SourceUID            *int64 `json:"sourceUid,omitempty"`
	ExternalSourceID     string `json:"externalSourceId,omitempty"`
	SourceScopeID        string `json:"sourceScopeId,omitempty"`
	SelectionFingerprint string `json:"selectionFingerprint,omitempty"`
	AccessMode           string `json:"accessMode,omitempty"`
	PublicLink           *struct {
		URL string `json:"url"`
	} `json:"publicLink,omitempty"`
	Selection      map[string]string `json:"selection,omitempty"`
	MemberIDs      []string          `json:"memberIds,omitempty"`
	CalendarEvents []struct {
		CalendarID string `json:"calendarId"`
		EventID    string `json:"eventId"`
	} `json:"calendarEvents,omitempty"`
	ApprovalInstances []struct {
		ID string `json:"processInstanceId"`
	} `json:"approvalInstances,omitempty"`
	FeishuArchive *struct {
		ResourceDomain string `json:"resourceDomain"`
		Resources      []struct {
			ID           string `json:"id"`
			DocumentType string `json:"documentType,omitempty"`
			CalendarID   string `json:"calendarId,omitempty"`
			ChatType     string `json:"chatType,omitempty"`
		} `json:"resources,omitempty"`
		CalendarRanges []struct {
			CalendarID    string `json:"calendarId"`
			StartDateTime string `json:"startDateTime"`
			EndDateTime   string `json:"endDateTime"`
		} `json:"calendarRanges,omitempty"`
		StartDateTime string `json:"startDateTime,omitempty"`
	} `json:"feishuArchive,omitempty"`
}

func contextManifestInvalid() error {
	return apperrors.NewValidation("来源清单必须为 1～100 个有效来源引用的 JSON 数组；不接受未知字段、身份、凭据或正文", apperrors.WithReason("context_source_manifest_invalid"))
}

func contextReadSources(path string) ([]any, error) {
	f, err := openContextInput(path)
	if err != nil {
		return nil, contextManifestInvalid()
	}
	defer f.Close()
	stat, err := f.Stat()
	if err != nil || !stat.Mode().IsRegular() {
		return nil, contextManifestInvalid()
	}
	const limit = 4 << 20
	raw, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil || len(raw) > limit {
		return nil, contextManifestInvalid()
	}
	if jsonutil.RejectDuplicateObjectKeys(raw) != nil {
		return nil, contextManifestInvalid()
	}
	var entries []json.RawMessage
	decoder := json.NewDecoder(bytes.NewReader(raw))
	if decoder.Decode(&entries) != nil || decoder.Decode(new(any)) != io.EOF || len(entries) == 0 || len(entries) > 100 {
		return nil, contextManifestInvalid()
	}
	seen := map[string]bool{}
	business, other := false, false
	var result []any
	for index, entry := range entries {
		refs, err := contextNormalizeSourceInput(entry)
		if err != nil {
			return nil, apperrors.NewValidation(fmt.Sprintf("来源清单第 %d 项：%s", index+1, err.Error()), apperrors.WithReason("context_source_manifest_invalid"))
		}
		for _, value := range refs {
			ref := value.(map[string]any)
			if ref["platform"] == "BUSINESS_SYSTEM" {
				business = true
			} else {
				other = true
			}
			encoded, _ := json.Marshal(ref)
			// Match the original duplicate semantics while preserving the exact
			// wire object (including optional empty values) for submission.
			var identity contextSourceReference
			_ = json.Unmarshal(encoded, &identity)
			fingerprint, _ := json.Marshal(identity)
			if seen[string(fingerprint)] || len(result) == 100 {
				return nil, contextManifestInvalid()
			}
			seen[string(fingerprint)] = true
			result = append(result, ref)
		}
	}
	if business && other {
		return nil, contextManifestInvalid()
	}
	return result, nil
}

func contextValidReference(r contextSourceReference) bool {
	for key := range r.Selection {
		lower := strings.NewReplacer("_", "", "-", "", " ", "").Replace(strings.ToLower(key))
		for _, secret := range []string{"token", "secret", "password", "credential", "cookie", "authorization", "accesskey", "userid", "orgid", "uid", "corpid"} {
			if strings.Contains(lower, secret) {
				return false
			}
		}
	}
	if r.Platform == "BUSINESS_SYSTEM" {
		return (r.SourceType == "DOCUMENT" || r.SourceType == "KNOWLEDGE_BASE") && r.ExternalSourceID != ""
	}
	if r.SourceType == "FEISHU_ARCHIVE" {
		if r.Platform != "FEISHU" || r.FeishuArchive == nil {
			return false
		}
		f := r.FeishuArchive
		for _, resource := range f.Resources {
			if resource.ID == "" || f.ResourceDomain == "CALENDAR" && resource.CalendarID == "" {
				return false
			}
		}
		for _, calendar := range f.CalendarRanges {
			if calendar.CalendarID == "" || calendar.StartDateTime == "" || calendar.EndDateTime == "" {
				return false
			}
		}
		if f.ResourceDomain == "CALENDAR" {
			return len(f.Resources) > 0 || len(f.CalendarRanges) > 0
		}
		switch f.ResourceDomain {
		case "DOCUMENT", "WIKI", "CHAT", "MINUTES":
			return len(f.Resources) > 0
		default:
			return false
		}
	}
	if r.Platform != "DINGTALK" {
		return false
	}
	if r.AccessMode != "" {
		return r.AccessMode == "PUBLIC_PUBLISHED" && (r.SourceType == "DOCUMENT" || r.SourceType == "KNOWLEDGE_BASE") && r.PublicLink != nil && strings.HasPrefix(r.PublicLink.URL, "https://")
	}
	switch r.SourceType {
	case "DOCUMENT", "KNOWLEDGE_BASE", "DOCUMENT_DIRECTORY", "IM":
		return r.ExternalSourceID != ""
	case "FLASH_NOTE", "TODO":
		return len(r.MemberIDs) == 1 && r.MemberIDs[0] != ""
	case "MAIL":
		return r.ExternalSourceID != "" && len(r.Selection) > 0
	case "CALENDAR":
		return len(r.CalendarEvents) == 1 && r.CalendarEvents[0].CalendarID != "" && r.CalendarEvents[0].EventID != ""
	case "APPROVAL":
		return len(r.ApprovalInstances) == 1 && r.ApprovalInstances[0].ID != ""
	default:
		return false
	}
}

func (r *contextRuntime) completeCreate(ctx context.Context, args map[string]any) (map[string]any, string, error) {
	sources := []any{}
	if path, _ := args["sourcesFile"].(string); path != "" {
		var err error
		sources, err = contextReadSources(path)
		if err != nil {
			return nil, "", err
		}
		if contextHasConnectorSources(sources) {
			return nil, "", apperrors.NewValidation("连接器来源需先创建目标空间，再用 ec add-resource --sources-file 添加")
		}
	}
	request := map[string]any{"name": args["name"], "sources": sources}
	if rules, ok := args[contextWikiRulesKey]; ok {
		request[contextWikiRulesKey] = rules
	}
	if tenant := contextTenantForSpaceType(stringMapValue(args, "spaceType")); tenant != "" {
		request["tenantId"] = tenant
	}
	if key, _ := args["idempotencyKey"].(string); key != "" {
		request["idempotencyKey"] = key
	}
	if links, _ := args["sourceLinks"].([]string); len(links) > 0 {
		if r.dryRun() {
			for _, link := range links {
				id, err := contextDocumentID(link)
				if err != nil {
					return nil, "", err
				}
				sources = append(sources, map[string]any{"sourceType": "DOCUMENT", "platform": "DINGTALK", "externalSourceId": id, "selectionFingerprint": "SELF"})
			}
		} else {
			verified, err := r.documentSources(ctx, links)
			if err != nil {
				return nil, "", err
			}
			for _, item := range verified {
				sources = append(sources, item.(map[string]any)["source"])
			}
		}
		request["sources"] = sources
	}
	if algorithms, _ := args["algorithms"].([]string); len(algorithms) > 0 {
		items := []any{}
		seen := map[string]bool{}
		for _, id := range algorithms {
			if strings.TrimSpace(id) == "" || seen[id] {
				return nil, "", apperrors.NewValidation("--algorithm 必须为非空且不重复的实际算法 ID")
			}
			seen[id] = true
			items = append(items, map[string]any{"algorithmId": id})
		}
		request["algorithms"] = items
	} else {
		methods := contextDefaultLearningMethods()
		if selected, _ := args["learningMethods"].([]string); len(selected) > 0 {
			var err error
			methods, err = contextCanonicalCreateLearningMethods(selected)
			if err != nil {
				return nil, "", err
			}
		}
		request["learningMethods"] = methods
	}
	if r.dryRun() {
		return map[string]any{"tool": contextCompleteCreateTool, "executed": false, "request": request}, "", nil
	}
	key, err := r.createRequestKey(args)
	if err != nil {
		return nil, "", err
	}
	request["idempotencyKey"] = key
	session, err := r.session(ctx, contextSourceMCPID, nil)
	if err != nil {
		return nil, "", err
	}
	result, err := session.callIdempotent(ctx, contextCompleteCreateTool, request)
	return result, key, err
}

func (r *contextRuntime) createRequestKey(args map[string]any) (string, error) {
	if key, _ := args["idempotencyKey"].(string); key != "" {
		return key, nil
	}
	key, err := r.requestKey()
	if err != nil {
		return "", err
	}
	return "dws-context-create-" + key, nil
}

func (r *contextRuntime) addCompleteSources(ctx context.Context, args map[string]any) (output.CommandResult, error) {
	path, _ := args["sourcesFile"].(string)
	sources, err := contextReadSources(path)
	if err != nil {
		return nil, err
	}
	id, _ := args["contextSetId"].(string)
	if err = contextSourceSetID(id); err != nil {
		return nil, err
	}
	return r.addContextSourceReferences(ctx, id, sources)
}

func (r *contextRuntime) addContextSourceReferences(ctx context.Context, id string, sources []any) (output.CommandResult, error) {
	connector := contextHasConnectorSources(sources)
	request := map[string]any{"contextSetId": id, "sources": sources}
	tool := contextCompleteAddTool
	if connector {
		tool = contextConnectorAddTool
		for _, item := range sources {
			if item.(map[string]any)["sourceType"] != "EC_CONNECTOR" {
				return nil, apperrors.NewValidation("请将连接器来源放在单独的清单中，再用 ec add-resource 提交")
			}
		}
	}
	if r.dryRun() {
		preview := maps.Clone(request)
		preview["tool"] = tool
		preview["executed"] = false
		return output.Success(contextTenantArgs(ctx, tool, preview), output.WithDryRun()), nil
	}
	session, err := r.session(ctx, contextSourceMCPID, []string{id})
	if err != nil {
		return nil, err
	}
	if !connector {
		key, err := r.requestKey()
		if err != nil {
			return nil, err
		}
		request["idempotencyKey"] = "dws-context-add-" + key
	}
	if !connector && !contextIsDatasetID(id) {
		metadata, err := session.call(ctx, contextSetMetadataTool, map[string]any{"contextSetId": id})
		if err != nil {
			return nil, err
		}
		generation, valid := contextGeneration(metadata["generation"])
		if !valid {
			return nil, apperrors.NewAPI("空间元数据缺少有效 generation", apperrors.WithReason("context_output_contract_missing"))
		}
		request["expectedGeneration"] = generation
	}
	var result map[string]any
	if connector {
		result, err = session.call(ctx, tool, request)
	} else {
		result, err = session.callIdempotent(ctx, contextCompleteAddTool, request)
	}
	if err != nil {
		return nil, err
	}
	items, ok := result["results"].([]any)
	if !ok || len(items) > len(sources) || (!connector && len(items) != len(sources)) {
		return nil, apperrors.NewAPI("完整来源挂载回执不完整", apperrors.WithReason("context_output_contract_missing"))
	}
	seen := map[int]bool{}
	sourceIDs := make([]string, 0, len(items))
	accepted := make([]any, 0, len(items))
	var failed []output.PartialFailedEntry
	var unknown []output.PartialUnknownEntry
	for _, item := range items {
		row, ok := item.(map[string]any)
		if !ok {
			return nil, contextManifestReceiptError()
		}
		n, ok := contextGeneration(row["requestIndex"])
		if !ok || n >= len(sources) || seen[n] {
			return nil, contextManifestReceiptError()
		}
		seen[n] = true
		status := stringMapValue(row, "status")
		itemID := fmt.Sprintf("source-%d", n+1)
		switch status {
		case "FAILED", "REJECTED", "UNSUPPORTED":
			failed = append(failed, output.PartialFailedEntry{ID: itemID, Error: contextCompleteAddItemError(row, result, id, n, status, tool)})
		case "UNKNOWN":
			unknown = append(unknown, output.PartialUnknownEntry{
				ID:     itemID,
				Reason: "服务端返回 UNKNOWN，先用 " + contextStatusNextCommand(id, nil) + " 核对空间来源，避免重复提交。",
			})
		case "ADDED", "ALREADY_ATTACHED":
			scopeID := stringMapValue(row, "sourceScopeId")
			if scopeID == "" && !connector {
				return nil, contextManifestReceiptError()
			}
			if scopeID != "" {
				sourceIDs = append(sourceIDs, scopeID)
			}
			accepted = append(accepted, map[string]any{"id": itemID, "receipt": row})
		default:
			if !connector {
				return nil, contextManifestReceiptError()
			}
			unknown = append(unknown, output.PartialUnknownEntry{ID: itemID, Reason: "无法确认来源状态，请先查询空间来源。"})
		}
	}
	for n := range sources {
		if !seen[n] {
			unknown = append(unknown, output.PartialUnknownEntry{
				ID: fmt.Sprintf("source-%d", n+1), Reason: "回执缺少该来源，请先查询空间来源。",
			})
		}
	}
	data := map[string]any{"contextSetId": id, "results": items, "result": result}
	if len(unknown) > 0 && len(accepted) == 0 {
		return output.Pending(data, &output.OperationInfo{
			ID: id, State: "SOURCE_VERIFICATION_PENDING", NextCommand: contextStatusNextCommand(id, nil),
		}), nil
	}
	if len(failed) > 0 || len(unknown) > 0 {
		if len(accepted) == 0 {
			first := failed[0].Error
			code, _ := first.UpstreamCode.(string)
			details := maps.Clone(first.Details)
			details["failed"] = failed
			return nil, apperrors.NewAPI(first.Message,
				apperrors.WithReason(first.Subtype), apperrors.WithDetails(details),
				apperrors.WithServerDiag(apperrors.ServerDiagnostics{TraceID: first.TraceID, ServerErrorCode: code}))
		}
		// Validated request indices identify a complete partition; the
		// constructed failure and unknown entries satisfy the output contract.
		partial, _ := output.NewPartialData(len(sources), accepted, failed, unknown)
		return output.Partial(partial), nil
	}
	if len(sourceIDs) < len(accepted) {
		sourceIDs = nil
	}
	return output.Pending(data, &output.OperationInfo{ID: id, State: "ACCEPTED", NextCommand: contextStatusNextCommand(id, sourceIDs)}), nil
}

func contextCompleteAddPayload(result transport.ToolCallResult) (map[string]any, error) {
	payload, err := contextBusinessPayload(result)
	if err != nil {
		return nil, err
	}
	receipt, err := contextUnwrapBusinessPayload(payload)
	if err != nil || contextBusinessTraceID(receipt) != "" {
		return receipt, err
	}
	traceID := contextBusinessTraceID(payload, result.StructuredContent, result.Content)
	if traceID == "" {
		var metadata struct {
			Meta         map[string]any `json:"_meta"`
			TraceID      string         `json:"traceId"`
			TraceIDSnake string         `json:"trace_id"`
		}
		_ = json.Unmarshal(result.RawResult, &metadata)
		traceID = firstNonEmpty(metadata.TraceID, metadata.TraceIDSnake, contextBusinessTraceID(metadata.Meta))
	}
	if traceID != "" {
		// Keep request-level diagnostics when the business object was wrapped.
		receipt = maps.Clone(receipt)
		receipt["traceId"] = traceID
	}
	return receipt, nil
}

func contextCompleteAddItemError(row, receipt map[string]any, spaceID string, index int, status, tool string) *output.ErrorInfo {
	const reason = "context_source_not_accepted"
	code := stringMapValue(row, "errorCode")
	message, _ := row["errorMessage"].(string)
	if strings.TrimSpace(message) == "" {
		message = contextErrorMessage(row)
	}
	return &output.ErrorInfo{
		Type: "api", Subtype: reason, UpstreamCode: code, Message: message,
		TraceID: contextBusinessTraceID(row, receipt), Hint: contextErrorHint(reason, code),
		Details: map[string]any{"request_index": index, "status": status, "context_set_id": spaceID, "mcp_tool": tool},
	}
}

func contextManifestReceiptError() error {
	return apperrors.NewAPI("完整来源挂载回执缺少有效逐项状态或索引", apperrors.WithReason("context_output_contract_missing"))
}

func (r *contextRuntime) requestKey() (string, error) {
	if r.keyFn != nil {
		return r.keyFn()
	}
	return contextRequestID(), nil
}

func (r *contextRuntime) validateManifestSources(ctx context.Context, id string, sources []any) (output.CommandResult, error) {
	items := make([]any, 0, len(sources))
	for i, raw := range sources {
		source := raw.(map[string]any)
		for _, key := range []string{"selection", "approvalInstances", "accessMode", "publicLink", "sourceUid"} {
			if _, exists := source[key]; exists {
				return nil, contextManifestPreflightUnavailable()
			}
		}
		if source["platform"] == "BUSINESS_SYSTEM" {
			return nil, contextManifestPreflightUnavailable()
		}
		items = append(items, map[string]any{"clientItemId": fmt.Sprintf("doc-%d", i+1), "source": source})
	}
	if r.dryRun() {
		return output.Success(map[string]any{"tool": contextSourceValidateTool, "executed": false, "availabilityChecked": false}, output.WithDryRun()), nil
	}
	session, err := r.session(ctx, contextSourceMCPID, []string{id})
	if err != nil {
		return nil, err
	}
	result, err := session.call(ctx, contextSourceValidateTool, map[string]any{"contextSetId": id, "sources": items})
	if err != nil {
		return nil, err
	}
	return contextValidationResult(id, result, len(sources))
}

func contextManifestPreflightUnavailable() error {
	return apperrors.NewValidation("远端来源排查尚未开放该来源的完整字段或业务身份。可用 --sources-file --local-only 检查结构，挂载时由 ec add-resource 校验准入", apperrors.WithReason("context_source_preflight_unavailable"))
}
