// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package app

import (
	"context"
	"errors"
	"maps"
	"strings"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/helpers"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
	"github.com/spf13/cobra"
)

// Keep recovery in Context's own dispatch hooks. Framework validation, output,
// confirmation and execution/retry machinery remain owned by corecmd.
func newContextLeaf(spec corecmd.Spec) *cobra.Command {
	path := spec.Contract.Identity.CLIPath
	if spec.Hidden {
		// Direct SC calls keep their recovery path without publishing an Agent tool.
		spec.Contract = corecmd.ContractDecl{}
	}
	effect := spec.Safety.Effect
	if invoke := spec.ResultInvoke; invoke != nil {
		spec.ResultInvoke = func(c *corecmd.Ctx, args map[string]any) (output.CommandResult, error) {
			result, err := invoke(c, args)
			return result, contextRecoverError(err, c.Command(), path, effect)
		}
	}
	if orchestrate := spec.Orchestrate; orchestrate != nil {
		spec.Orchestrate = func(c *corecmd.Ctx) error {
			return contextRecoverError(orchestrate(c), c.Command(), path, effect)
		}
	}
	if validate := spec.Validate; validate != nil {
		spec.Validate = func(cmd *cobra.Command, args []string) error {
			return contextRecoverError(validate(cmd, args), cmd, path, effect)
		}
	}
	return corecmd.New(spec)
}

func contextErrorHint(reason, code string) string {
	if hint := contextUpstreamHints[code]; hint != "" {
		return hint
	}
	if hint := contextLocalHints[reason]; hint != "" {
		return hint
	}
	return "当前结果尚未完整确认。请保留原错误码、阶段和已返回的任务标识，核对原资源或任务；写入先核实结果，不重复导入或换键重试。持续失败请交服务维护者排查。"
}

func contextRecoverError(err error, cmd *cobra.Command, path, effect string) error {
	if err == nil || errors.Is(err, context.Canceled) {
		return err
	}
	var typed *apperrors.Error
	if !errors.As(err, &typed) || typed.Category == apperrors.CategoryAuth || apperrors.IsConfirmationRequired(err) {
		return err
	}
	if path == "ec put-batch" && typed.Reason == contextFileBatchUnconfirmed && contextFileLocalReadError(typed.Cause) {
		return err
	}
	if errors.Is(err, context.DeadlineExceeded) &&
		((path != contextDatasetRefreshUpdatePath && path != contextSpaceUpgradePath && path != contextWikiRebuildPath) || typed.Reason != "published_mcp_execution_unknown") {
		return err
	}
	if !strings.HasPrefix(typed.Reason, "context_") && typed.Reason != "published_mcp_execution_unknown" && !(typed.Category == apperrors.CategoryValidation && typed.Reason == "") {
		return err
	}
	copy := *typed
	copy.Message, copy.Cause = err.Error(), err
	code := copy.ServerDiag.ServerErrorCode
	if path == "ec search" || path == "ec grep" || path == "ec find" || path == "ec graph-search" || path == "ec graph-expand" || (path == "ec read" && (cmd.Flags().Changed("read-ref") || copy.Category == apperrors.CategoryValidation)) {
		if copy.Category == apperrors.CategoryValidation {
			copy.Details = maps.Clone(typed.Details)
			if copy.Details == nil {
				copy.Details = map[string]any{}
			}
			copy.Details["recoveryCategory"] = "invalid_input"
			copy.Details["recoveryAction"] = "fix_input"
		} else if decision, ok := contextClassifyRetrievalCode(code); ok {
			copy.Hint = decision.Hint
			copy.Details = maps.Clone(typed.Details)
			if copy.Details == nil {
				copy.Details = map[string]any{}
			}
			copy.Details["recoveryCategory"] = decision.Category
			copy.Details["recoveryAction"] = decision.Action
			if decision.Action == "stop" || decision.Action == "relocate" || decision.Action == "switch_source" || decision.Action == "fix_input" {
				copy.Retryable, copy.RetryableSet = false, true
			}
			copy.Actions = contextRetrievalRecoveryActions(cmd, path, code, decision)
			return &copy
		}
	}
	unavailableRead := code == "NOT_FOUND_OR_FORBIDDEN" && effect == "read" && copy.Reason != "context_file_operation_failed"
	if unavailableRead && !copy.RetryableSet {
		// A bounded read retry is allowed without assuming why availability
		// failed. Explicit server retry decisions and backoff remain authoritative.
		copy.Retryable, copy.RetryableSet = true, true
		if copy.RetryAfterSeconds == nil && copy.NextRetryAt == nil {
			delay := int64(3)
			copy.RetryAfterSeconds = &delay
		}
	}
	if copy.Hint == "" {
		copy.Hint = contextErrorHint(copy.Reason, code)
		if copy.Category == apperrors.CategoryValidation {
			if copy.Reason == "" {
				copy.Hint = "当前参数不符合本命令约束。"
			}
			copy.Hint += " 请按本命令 --help 修正具体参数，不改变原业务意图。"
		} else if unavailableRead && path == "ec task status" {
			copy.Hint = "本次只读查询未能确认原任务状态。如果已取得上传受理回执，保留原文件及 operationId，继续处理其他文件，稍后按回执的 retryable 和退避节奏集中复查原任务。持续失败时报告原任务 ID、错误码和时间，勿重新执行 put。"
		} else if unavailableRead {
			copy.Hint = "先执行一次 actions 中原范围的只读诊断。只有回执明确 retryable=true 时才允许有界重查，遵从 retry_after_seconds/next_retry_at（未给节奏时等待 3 秒），同一轮最多 5 次；否则不重复失败命令。缺字段或持续失败就停止并报告。此规则不允许补传、重新创建或重放任何写命令。 " + copy.Hint
		}
		if copy.Category != apperrors.CategoryValidation && (code != "" || copy.ServerDiag.TraceID != "" ||
			copy.Reason == "context_tool_error" || copy.Reason == "context_business_error" || copy.Reason == "published_mcp_execution_unknown") {
			copy.Hint += " Agent 应按 dws ec -h 的服务错误说明生成执行报告，附上实际链路和回执中的 Trace ID（如有）。"
		}
	}
	if copy.Category != apperrors.CategoryValidation && (effect == "write" || effect == "destructive") && path != contextWikiRebuildPath {
		copy.Hint = contextWriteRecoveryHint(cmd, path, &copy) + " " + copy.Hint
	}
	if contextFileRecoveryStopped(code) {
		copy.Retryable, copy.RetryableSet = false, true
		// A closed/expired session is a stop condition, not a polling action.
		copy.Actions = nil
		return &copy
	}
	if len(copy.Actions) == 0 {
		if copy.Category == apperrors.CategoryValidation {
			copy.Actions = []string{"dws " + path + " --help"}
		} else {
			copy.Actions = contextRecoveryActions(cmd, path, copy.Reason, copy.ServerDiag.ServerErrorCode)
		}
	}
	return &copy
}

func contextWriteRecoveryHint(cmd *cobra.Command, path string, failure *apperrors.Error) string {
	if path == "ec acl grant" {
		switch failure.ServerDiag.ServerErrorCode {
		case "INVALID_PARAMETER":
			return "核对 bindings 的主体类型、ID、角色和问答范围。USER 的 principal.id 使用被授权人的钉钉原生 UID，勿用工号或未经核实的 userId。确认有误并修正前不要重试或换号试探。"
		case "CREATOR_BINDING_PROTECTED":
			return "创建者授权受保护。停止重试，回读授权列表核对创建者和其他成员，勿修改创建者授权。"
		}
	}
	if failure.Reason == "context_source_uid_contract_unavailable" {
		return "本次来源写入请求尚未发出。保留原来源清单中的 sourceUid。"
	}
	if path == "ec put" {
		if failure.ExecutionStarted != nil && !*failure.ExecutionStarted {
			return "本次上传尚未发出写请求。把该文件记为未提交，保留批次中已受理文件的回执。批后按原空间做一次准入核对，恢复后只补交确认未发出写请求的文件。"
		}
		if failure.FailureStage == "file_upload_init" {
			return "已发出初始化请求，CLI 尚未取得上传凭证、传输文件字节或提交学习。保留此文件的初始化错误，先核对原请求，结果未确认前不得重新执行 put。"
		}
		return "停止自动重放本次上传。尚未确认原写入结果，不得重新执行 put 或创建新上传；只执行 actions 中的只读核对。当前命令不提供原请求键复用或续传入口，重新调用会生成新键，不能当作原请求恢复；无法确认时报告阻塞交维护者。"
	}
	hint := "停止自动重放原写命令，先核对原结果；只执行 actions 中的只读核对。只读成功不证明原写入完成，原结果未确认前不得重新提交。"
	if cmd.Flags().Lookup("idempotency-key") != nil || cmd.Flags().Lookup("request-id") != nil {
		return hint + " 原请求恢复必须同时保留原幂等键和全部业务参数，不得换键。"
	}
	return hint + " 当前命令未开放原请求键复用入口，不要猜测恢复参数；无法核实就报告阻塞。"
}

func contextSpaceStatCommand(id string) string {
	return "dws ec stat --context-set " + helpers.ShellQuoteArg(id) + " --view metadata --format json"
}

// Keep the original write identity even when its response cannot be verified.
func contextSpaceWriteError(err error, key, id string) error {
	var typed *apperrors.Error
	if key == "" || !errors.As(err, &typed) || typed.Category != apperrors.CategoryAPI ||
		(typed.ExecutionStarted != nil && !*typed.ExecutionStarted) {
		return err
	}
	copy := *typed
	copy.Cause = err
	copy.Details = maps.Clone(typed.Details)
	if copy.Details == nil {
		copy.Details = map[string]any{}
	}
	copy.Details["idempotencyKey"] = key
	if validContextSetID(id) {
		copy.Details["contextSetId"] = id
	}
	switch copy.Reason {
	case "published_mcp_execution_unknown", "context_tool_error", "context_empty_response", "context_invalid_response",
		"context_output_contract_missing", "context_create_space_type_unconfirmed", "context_set_create_failed":
		if len(copy.Actions) == 0 && validContextSetID(id) && contextRecoverySafeID(id) {
			copy.Actions = []string{contextSpaceStatCommand(id)}
		}
	}
	return &copy
}

// Publish only known resource identities, never the upload credential payload.
// Once a write was dispatched its result may be unknown; execution_started=false
// is only valid before every prepare/init/complete request.
func contextUploadRecoveryError(err error, stage string, writeSent bool, setID, uploadID, operationID string) error {
	if err == nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	var typed *apperrors.Error
	if !errors.As(err, &typed) || typed.Category == apperrors.CategoryAuth || typed.Category == apperrors.CategoryValidation || apperrors.IsConfirmationRequired(err) {
		return err
	}
	copy := *typed
	copy.Cause = err
	copy.FailureStage = stage
	copy.ExecutionStarted = nil
	if stage == "file_create_space" && typed.ExecutionStarted != nil && !*typed.ExecutionStarted {
		writeSent = false
	}
	if writeSent {
		// A retryable subrequest cannot authorize a new composite invocation:
		// file upload cannot reuse this invocation's request keys.
		copy.Retryable, copy.RetryableSet = false, true
	} else {
		started := false
		copy.ExecutionStarted = &started
	}
	copy.Details = make(map[string]any, len(typed.Details)+4)
	for key, value := range typed.Details {
		copy.Details[key] = value
	}
	copy.Details["write_request_sent"] = writeSent
	for key, value := range map[string]string{"contextSetId": setID, "uploadId": uploadID, "operationId": operationID} {
		if contextRecoverySafeID(value) {
			copy.Details[key] = value
		}
	}
	if contextRecoverySafeID(operationID) {
		copy.Actions = []string{"dws ec task status --operation-id " + operationID + " --format json"}
	}
	return &copy
}

func contextFileRecoveryStopped(code string) bool {
	switch code {
	case "FILE_UPLOAD_CLOSED", "FILE_UPLOAD_EXPIRED", "FILE_CLOSED":
		return true
	default:
		return false
	}
}

func contextRetrievalRecoveryActions(cmd *cobra.Command, path, code string, decision contextRecoveryDecision) []string {
	var id string
	if flag := cmd.Flags().Lookup("context-set"); flag != nil {
		if flag.Value.Type() == "stringSlice" {
			if values, _ := cmd.Flags().GetStringSlice("context-set"); len(values) == 1 && contextRecoverySafeID(values[0]) {
				id = values[0]
			}
		} else if value, _ := cmd.Flags().GetString("context-set"); contextRecoverySafeID(value) {
			id = value
		}
	}
	switch decision.Action {
	case "fix_input", "narrow_scope":
		if path == "ec grep" || path == "ec find" {
			return []string{"dws ec search --help", "dws ec read --help"}
		}
		return []string{"dws " + path + " --help"}
	case "switch_source":
		if id != "" {
			return []string{contextSpaceStatCommand(id), "dws ec search --help"}
		}
		return []string{"dws ec ls --format json", "dws ec search --help"}
	case "wait_for_condition":
		if id != "" {
			switch code {
			case "GRAPH_NOT_READY":
				return []string{"dws ec item status --context-set " + id + " --scope space --algorithm-id graph --format json"}
			case "WIKI_NOT_READY", "WIKI_GENERATING":
				return []string{"dws ec wiki stat --context-set " + id + " --format json"}
			case "INDEX_NOT_READY", "CONTEXT_SET_NOT_READY":
				return []string{"dws ec item status --context-set " + id + " --scope space --format json"}
			}
		}
		return []string{"dws " + path + " --help"}
	default:
		return []string{"dws ec search --help", "dws ec read --help"}
	}
}

func contextRecoveryActions(cmd *cobra.Command, path, reason, code string) []string {
	get := func(name string) string {
		if flag := cmd.Flags().Lookup(name); flag != nil && flag.Value.Type() == "stringSlice" {
			values, _ := cmd.Flags().GetStringSlice(name)
			if len(values) == 1 {
				return values[0]
			}
			return ""
		}
		value, _ := cmd.Flags().GetString(name)
		return value
	}
	if path == contextFileReplaceStatusPath {
		setID, fileID, opID := get("context-set"), get("file-id"), get("operation-id")
		if contextRecoverySafeID(setID) && contextRecoverySafeID(fileID) && contextRecoverySafeID(opID) {
			return []string{contextFileReplaceStatusCommandString(setID, fileID, opID)}
		}
		return []string{"dws " + path + " --help"}
	}
	if path == "ec term global-status" {
		return []string{"dws ec term ls --page 1 --page-size 1 --format json"}
	}
	if path == "ec term space enable" || path == "ec term space disable" {
		if setID := get("context-set"); contextRecoverySafeID(setID) {
			return []string{"dws ec term space ls --context-set " + setID + " --format json"}
		}
		return []string{"dws " + path + " --help"}
	}
	if path == "ec term update" || path == "ec term enable" || path == "ec term disable" || path == "ec term rm" {
		if termID := get("term-id"); contextRecoverySafeID(termID) {
			return []string{"dws ec term get --term-id " + termID + " --format json"}
		}
		return []string{"dws " + path + " --help"}
	}
	if id := get("operation-id"); contextRecoverySafeID(id) {
		return []string{"dws ec task status --operation-id " + id + " --format json"}
	}
	id := get("context-set")
	if !contextRecoverySafeID(id) {
		// No guessed identifiers, shell substitutions, or broader set discovery.
		return []string{"dws " + path + " --help"}
	}
	base := " --context-set " + id
	if path == contextDatasetRefreshUpdatePath {
		return []string{"dws ec task refresh-policy status" + base + " --format json"}
	}
	if path == contextSpaceUpgradePath {
		return []string{contextSpaceStatCommand(id), contextStatusNextCommand(id, nil) + " --format json"}
	}
	typedScope := base
	if spaceType := get("space-type"); contextTenantForSpaceType(spaceType) != "" {
		typedScope += " --space-type " + spaceType
	}
	sources, _ := cmd.Flags().GetStringSlice("source-id")
	if single := get("source-id"); single != "" {
		sources = []string{single}
	}
	if path == contextFileVersionPath || path == contextFileReplacePath || path == contextFileReplaceStatusPath {
		if code == "SOURCE_MANAGED_EXTERNALLY" {
			return []string{"dws ec source ls" + base + " --format json"}
		}
		if code == "FORBIDDEN" || code == "PERMISSION_DENIED" {
			return []string{"dws ec acl get" + typedScope + " --format json"}
		}
		if fileID := get("file-id"); contextRecoverySafeID(fileID) {
			if code == "LEARNING_IN_PROGRESS" {
				return []string{"dws ec item availability" + base + " --item-ids " + fileID + " --format json"}
			}
			return []string{"dws ec file version" + base + " --file-id " + fileID + " --format json"}
		}
		if path == contextFileReplaceStatusPath {
			return []string{"dws ec source ls" + base + " --format json"}
		}
		return []string{"dws " + path + " --help"}
	}
	if path == "ec put" || strings.HasPrefix(path, "ec file ") {
		return []string{"dws ec file capabilities" + base + " --format json"}
	}
	if reason == "context_output_contract_missing" || reason == "context_invalid_response" {
		// Each fallback is a separate view, not a substitute for complete pages.
		// Never send the agent back to the same broken view in a retry loop.
		if path == "ec item status" {
			return []string{"dws ec stat" + base + " --view metadata --format json"}
		}
		if len(sources) > 0 {
			actions := make([]string, 0, len(sources))
			for _, source := range sources {
				if !contextRecoverySafeID(source) {
					return []string{"dws " + path + " --help"}
				}
				actions = append(actions, "dws ec item status"+base+" --source-id "+source+" --format json")
			}
			return actions
		}
		return []string{"dws ec item status" + base + " --scope space --format json"}
	}
	if path == "ec acl grant" && (code == "INVALID_PARAMETER" || code == "CREATOR_BINDING_PROTECTED") {
		return []string{"dws ec acl ls" + typedScope + " --format json"}
	}
	if code == "CONTEXT_SET_ACCESS_VERSION_CHANGED" || code == "FORBIDDEN" {
		return []string{"dws ec acl get" + typedScope + " --format json"}
	}
	if path == contextWikiBuildChangesPath || path == contextWikiPageRevisionsPath || path == contextWikiPageRevisionPath || path == contextWikiPageDiffPath {
		if code == "PERMISSION_DENIED" {
			return []string{"dws ec acl get" + typedScope + " --format json"}
		}
		if path == contextWikiBuildChangesPath {
			if task := get("task-id"); contextRecoverySafeID(task) {
				return []string{"dws " + contextWikiRebuildStatusPath + base + " --task-id " + task + " --format json"}
			}
			return []string{"dws ec wiki stat" + base + " --format json"}
		}
		if code == "WIKI_CONTENT_PURGED" && (path == contextWikiPageRevisionPath || path == contextWikiPageDiffPath) {
			if page := get("page-id"); contextRecoverySafeID(page) {
				return []string{"dws " + contextWikiPageRevisionsPath + base + " --page-id " + page + " --format json"}
			}
		}
		if page := get("page-id"); contextRecoverySafeID(page) {
			return []string{"dws " + contextWikiPageRevisionsPath + base + " --page-id " + page + " --format json"}
		}
		return []string{"dws ec tree" + base + " --format json"}
	}
	if path == "ec read" || path == "ec write" || path == "ec tree" || strings.HasPrefix(path, "ec wiki ") {
		if page := get("page-id"); contextRecoverySafeID(page) {
			action := "dws ec read" + base + " --page-id " + page
			if task := get("task-id"); contextRecoverySafeID(task) {
				action = "dws ec wiki task status" + base + " --page-id " + page + " --task-id " + task
			}
			return []string{action + " --format json"}
		}
		switch path {
		case "ec wiki ls":
			return []string{"dws ec tree" + base + " --format json"}
		case "ec tree":
			return []string{"dws ec stat" + base + " --view metadata --format json"}
		default:
			return []string{"dws ec wiki ls" + base + " --format json"}
		}
	}
	if len(sources) > 0 {
		if contextIsDatasetID(id) {
			return []string{contextStatusNextCommand(id, sources) + " --format json"}
		}
		action := "dws ec source status" + base
		for _, source := range sources {
			if !contextRecoverySafeID(source) {
				return []string{"dws " + path + " --help"}
			}
			action += " --source-id " + source
		}
		return []string{action + " --format json"}
	}
	return []string{"dws ec stat" + base + " --view metadata --format json"}
}

// Annotate only known learning and Wiki progress DTOs. Native stage, codes,
// retryable, suggestedAction and availableActions remain authoritative.
func contextLearningFailureHints(payload map[string]any) map[string]any {
	copy := make(map[string]any, len(payload))
	for key, value := range payload {
		copy[key] = value
	}
	code := stringMapValue(payload, "reasonCode")
	if contextUpstreamHints[code] == "" {
		code = stringMapValue(payload, "errorCode")
	}
	if code != "" || strings.EqualFold(stringMapValue(payload, "status"), "failed") {
		if _, exists := copy["hint"]; !exists {
			copy["hint"] = contextErrorHint("", code)
		}
	}
	for _, key := range []string{"buildProgress", "wiki"} {
		if progress, ok := payload[key].(map[string]any); ok {
			copy[key] = contextLearningFailureHints(progress)
		}
	}
	for _, key := range []string{"failures", "items", "sources", "stages"} {
		rows, ok := payload[key].([]any)
		if !ok {
			continue
		}
		out := append([]any{}, rows...)
		for i, raw := range rows {
			row, ok := raw.(map[string]any)
			if !ok {
				continue
			}
			entry := contextLearningFailureHints(row)
			if key == "failures" {
				if _, exists := entry["hint"]; !exists {
					entry["hint"] = contextErrorHint("", "")
				}
			}
			out[i] = entry
		}
		copy[key] = out
	}
	return copy
}

func contextRecoverySafeID(id string) bool {
	return contextSafeCommandID.MatchString(id) && !strings.HasPrefix(id, "-")
}
