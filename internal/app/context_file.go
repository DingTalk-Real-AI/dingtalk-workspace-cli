// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"os"
	"path/filepath"
	"strings"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd/contract"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
	"github.com/spf13/cobra"
)

const contextUploadBatchGuidance = "上传多个本地文件时，使用 dws ec put-batch --context-set <空间ID> --files <路径>，可重复传 --files，也可用 --directory 选择目录。CLI 内部每组最多 5 个，展示进度及逐项接入回执。忘记回执用 ec task list --context-set <空间ID> 找回 Dataset 近期批次。用 ec task status-batch 集中查询接入，学习和发布进度用 ec item status。仅返回 SPACE_CREATED_UPLOAD_PENDING 表示空间已创建，文件待上传。"

const contextFileTaskStatusGuidance = "用 --operation-id 传 ec task list 返回的 ecb_ 批次 taskId 查询逐文件 uploadPhase 与 learningStatus，按 nextCursor 用 --cursor 继续。批次上传成功不等于学习完成。也可按上传回执中的 operationId 查询接入阶段。PENDING 或 RUNNING 时保留原任务，按回执节奏稍后集中查询。接入 SUCCEEDED 后如需核对学习或发布，使用 dws ec item status。"

type contextUploadInput struct {
	Reader      io.Reader
	Name        string
	Size        int64
	ContentType string
}

func contextFileContract(name, path, description string, params []contract.ParamDecl) corecmd.ContractDecl {
	example := "dws " + path
	if name == "upload" {
		example += " --context-set <空间ID> --file <本地文件路径>"
	}
	if name == "operation" {
		example += " --operation-id <任务ID>"
	}
	examples := []string{example}
	useWhen := []string{description}
	switch name {
	case "upload":
		examples = append(examples, "dws ec put --name '本地资料' --file <本地文件路径>")
		useWhen = append(useWhen, contextUploadBatchGuidance)
	case "operation":
		useWhen = append(useWhen, contextFileTaskStatusGuidance)
	}
	return corecmd.ContractDecl{
		Identity:    contract.ToolIdentitySpec{ProductID: "ec", Name: "file_" + name, CanonicalPath: "ec.file_" + name, CLIPath: path, PrimaryCLIPath: path},
		Description: description, Interface: contextCompositeInterface("调用 10780 的已发布 ContextFileApiService 工具；身份由可信网关注入"), Parameters: params,
		Selection: contract.SelectionSpec{AgentSummary: description, UseWhen: useWhen, AvoidWhen: []string{"文档或在线来源使用 ec source；本命令仅处理本地文件"}, Examples: examples},
		Result: contextResultSpec([]contract.ResultOutcome{contract.ResultOutcomeSuccess, contract.ResultOutcomePending, contract.ResultOutcomeFailure}, map[string]any{
			"result":        map[string]any{"type": "object", "description": "服务端能力或操作结果，不包含上传凭据", "additionalProperties": true},
			"learningReady": map[string]any{"type": "boolean", "description": "批次仅在整批学习成功时为 true，单文件学习及发布进度见 ec item status"},
		}),
	}
}

func contextOptionalSetFlag() corecmd.FlagSpec {
	return corecmd.FlagSpec{Name: "context-set", Usage: "目标知识空间 ID；省略时按当前身份查询或新建", Trim: true, Bind: "contextSetId"}
}
func contextSetParam() contract.ParamDecl {
	return contract.ParamDecl{Name: "context-set", Property: "contextSetId", InterfaceType: "string"}
}

func newContextFileCapabilitiesCommand(r *contextRuntime) *cobra.Command {
	return newContextLeaf(corecmd.Spec{Use: "capabilities", Short: "查询当前组织真实文件接入能力",
		Long:          "可用格式组读取 JSON 的 data.result.formatLimits[].format，extensions 为该组支持的扩展名；directTextFileNames 为服务端授权的 DIRECT_TEXT 精确完整文件名，folderExclusions 为目录扫描排除规则。maxBytes 为 null 时需结合全局 maxFileBytes、该组 maxDurationSeconds 及可用性判断。",
		OutputRollout: output.RolloutUnifiedActive,
		Flags:         []corecmd.FlagSpec{contextOptionalSetFlag()}, Safety: contextReadSafety(),
		Contract: contextFileContract("capabilities", "ec file capabilities", "查询文件格式、数量、大小、上传和学习可用性及原因", []contract.ParamDecl{contextSetParam()}),
		ResultInvoke: func(c *corecmd.Ctx, args map[string]any) (output.CommandResult, error) {
			id, _ := args["contextSetId"].(string)
			if id != "" {
				if err := contextSourceSetID(id); err != nil {
					return nil, err
				}
			}
			if r.dryRun() {
				return output.Success(map[string]any{"tool": "context_file_capabilities", "executed": false}, output.WithDryRun()), nil
			}
			session, err := r.session(c.Command().Context(), contextSourceMCPID, contextFileScope(id))
			if err != nil {
				return nil, err
			}
			request := map[string]any{}
			if id != "" {
				request["contextSetId"] = id
			}
			result, err := session.call(c.Command().Context(), "context_file_capabilities", request)
			if err != nil {
				return nil, err
			}
			if _, ok := result["uploadAvailable"].(bool); !ok {
				return nil, contextFileResponseError()
			}
			return output.Success(map[string]any{"result": result}), nil
		},
	})
}

func contextFileScope(id string) []string {
	if id == "" {
		return nil
	}
	return []string{id}
}
func contextFileResponseError() error {
	return apperrors.NewAPI("文件接口缺少可确认的业务回执", apperrors.WithReason("context_file_response_invalid"))
}

func newContextFileUploadCommand(r *contextRuntime) *cobra.Command {
	decl := contextFileContract("upload", "ec put", "上传本地文件并挂载到已有或新建空间", []contract.ParamDecl{contextSetParam(), {Name: "name", Description: "新建默认团队空间，仅构建 RAG（emb）"}, {Name: "file", Description: "读取本地文件；字节通过短期上传凭据传输", Required: contextBoolPtr(true)}, contextWikiRulesParam()})
	return newContextLeaf(corecmd.Spec{Use: "put", Short: "上传一个本地文件并接入知识空间", Long: "CLI 按服务端策略申请上传；使用 --name 建库前会拦截能力中明确禁用或明确超格式上限的文件，未声明或未知类型交由服务端最终裁决。通过 --context-set 指定已有空间，或用 --name 新建默认团队空间，仅构建 RAG（emb）。仅 --name 路径可设置后续 Wiki 学习使用的规则。需要单选 Wiki、图谱、组合学习方式或其他空间类型时先用 ec mkdir 显式选择，再按空间 ID 上传。文件字节直传，接入与学习分别处理。\n\n" + contextUploadTimeoutGuidance + "\n\n" + contextUploadBatchGuidance, OutputRollout: output.RolloutUnifiedActive,
		Flags: []corecmd.FlagSpec{contextOptionalSetFlag(), {Name: "name", Usage: "新空间名称；与 --context-set 互斥", Bind: "name"}, {Name: "file", Usage: "本地文件路径", Required: true, MarkRequired: true, Bind: "file"}, contextWikiRulesFlagSpec()},
		Constraints: []corecmd.Constraint{
			{Kind: corecmd.ExactlyOne, Flags: []string{"context-set", "name"}},
			{Kind: corecmd.MutuallyExclusive, Flags: []string{"context-set", contextWikiRulesFlag}},
		},
		Validate: func(cmd *cobra.Command, _ []string) error { return contextValidateWikiRulesFlag(cmd) },
		Safety:   contract.SafetySpec{Effect: "write", Risk: "medium", Confirmation: "user_required", Idempotency: "unknown"},
		Example:  "  " + strings.Join(decl.Selection.Examples, "\n  "),
		Contract: decl,
		ResultInvoke: func(c *corecmd.Ctx, args map[string]any) (output.CommandResult, error) {
			return r.uploadContextFile(c.Command().Context(), args)
		},
	})
}

func (r *contextRuntime) uploadContextFile(ctx context.Context, args map[string]any) (output.CommandResult, error) {
	return r.uploadContextFileWithSession(ctx, args, nil, nil)
}

func (r *contextRuntime) uploadContextFileWithSession(ctx context.Context, args map[string]any, batch *contextBatchUploadSession, recovery *contextBatchUploadRecovery) (out output.CommandResult, err error) {
	id, _ := args["contextSetId"].(string)
	stage, writeSent := "file_validation", false
	uploadID, operationID := "", ""
	defer func() {
		err = contextUploadRecoveryError(err, stage, writeSent, id, uploadID, operationID)
	}()
	if id != "" {
		if err := contextSourceSetID(id); err != nil {
			return nil, err
		}
	}
	path, _ := args["file"].(string)
	f, err := openContextInput(path)
	if err != nil {
		return nil, apperrors.NewValidation("无法读取本地文件", apperrors.WithCause(err))
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() < 1 {
		return nil, apperrors.NewValidation("仅支持非空普通文件")
	}
	if recovery != nil {
		previous := recovery.fileInfo
		if previous != nil && (!os.SameFile(previous, info) || previous.Size() != info.Size() || !previous.ModTime().Equal(info.ModTime())) {
			return nil, apperrors.NewValidation("文件已变化，无法恢复同一上传")
		}
		recovery.fileInfo = info
	}
	ext := strings.ToLower(filepath.Ext(info.Name()))
	contentType := mime.TypeByExtension(ext)
	// Markdown is not in Go's built-in MIME table and may be absent or
	// aliased in the host table. The Context upload contract requires this
	// canonical type for both Markdown extensions on every platform.
	if ext == ".md" || ext == ".markdown" {
		contentType = "text/markdown"
	}
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	contentType, _, _ = mime.ParseMediaType(contentType)
	input := contextUploadInput{Reader: io.NewSectionReader(f, 0, info.Size()), Name: info.Name(), Size: info.Size(), ContentType: contentType}
	if r.dryRun() {
		preview := map[string]any{"executed": false, "contextSetId": id, "name": args["name"], "originalName": input.Name, "byteSize": input.Size}
		if id == "" {
			preview["learningMethods"] = contextDefaultLearningMethods()
			if rules, ok := args[contextWikiRulesKey]; ok {
				preview[contextWikiRulesKey] = rules
			}
		}
		return output.Success(preview, output.WithDryRun()), nil
	}
	var session contextSession
	var capabilities map[string]any
	if batch == nil {
		stage = "file_session"
		session, err = r.session(ctx, contextSourceMCPID, contextFileScope(id))
		if err != nil {
			return nil, err
		}
		capArgs := map[string]any{}
		if id != "" {
			capArgs["contextSetId"] = id
		}
		stage = "file_capabilities"
		capabilities, err = session.call(ctx, "context_file_capabilities", capArgs)
		if err != nil {
			return nil, err
		}
	} else {
		session = batch.session
		capabilities = batch.capabilities
		stage = "file_capabilities"
	}
	if err = contextFileAdmission(capabilities, input); err != nil {
		return nil, err
	}
	if id == "" {
		if err = contextFilePreCreateFormatAdmission(capabilities, input); err != nil {
			return nil, err
		}
	}
	key, err := r.requestKey()
	if err != nil {
		return nil, err
	}
	if id == "" {
		stage, writeSent = "file_create_space", true
		createArgs := map[string]any{
			"name": args["name"], "learningMethods": contextDefaultLearningMethods(),
			"idempotencyKey": "dws-context-file-create-" + key,
		}
		if rules, ok := args[contextWikiRulesKey]; ok {
			createArgs[contextWikiRulesKey] = rules
		}
		created, err := session.callIdempotent(ctx, contextCompleteCreateTool, createArgs)
		if err != nil {
			return nil, err
		}
		id = stringMapValue(created, "contextSetId")
		if !validContextSetID(id) || !contextSafeCommandID.MatchString(id) ||
			contextFailedStatus(strings.ToUpper(stringMapValue(created, "status"))) {
			return nil, contextFileResponseError()
		}
		stage = "file_prepare"
		session, err = r.session(ctx, contextSourceMCPID, []string{id})
		if err != nil {
			return nil, err
		}
		prepared, err := session.callIdempotent(ctx, contextFilePrepareTool, map[string]any{
			"contextSetId": id, "idempotencyKey": "dws-context-file-prepare-" + key,
			"files": []any{map[string]any{
				"clientFileId": "file-1", "originalName": input.Name, "byteSize": input.Size, "declaredContentType": input.ContentType,
			}},
		})
		if err != nil {
			return nil, err
		}
		if stringMapValue(prepared, "contextSetId") != id ||
			contextFailedStatus(strings.ToUpper(stringMapValue(prepared, "contextStatus"))) {
			return nil, contextFileResponseError()
		}
		if prepared["uploadReady"] != true {
			return output.Pending(
				map[string]any{"result": map[string]any{"contextSetId": id, "phase": "SPACE_CREATED_UPLOAD_PENDING"}},
				&output.OperationInfo{ID: id, State: "SPACE_CREATED_UPLOAD_PENDING", NextCommand: fmt.Sprintf("dws ec put --context-set %s --file <本地文件路径>", id)},
			), nil
		}
	}
	stage, writeSent = "file_upload_init", true
	recovery.report("申请上传凭据")
	initArgs := map[string]any{"contextSetId": id, "originalName": input.Name, "byteSize": input.Size, "declaredContentType": input.ContentType, "idempotencyKey": "dws-context-file-init-" + key}
	var init map[string]any
	if recovery != nil && recovery.initKey != "" {
		initArgs["idempotencyKey"] = recovery.initKey
		// A registered upload may back off on a definite rejection, never replay an unknown submission.
		init, err = callContextFileBatchWithRetry(ctx, session, "context_file_upload_init", initArgs, false)
	} else if batch == nil {
		init, err = session.callIdempotent(ctx, "context_file_upload_init", initArgs)
	} else {
		init, err = callContextFileBatch(ctx, session, "context_file_upload_init", initArgs)
	}
	if err != nil {
		return nil, err
	}
	uploadID, operationID = stringMapValue(init, "uploadId"), stringMapValue(init, "operationId")
	if !contextRecoverySafeID(uploadID) || !contextRecoverySafeID(stringMapValue(init, "operationId")) {
		return nil, contextFileResponseError()
	}
	if batch != nil && init["credentialsAvailable"] == false {
		return nil, apperrors.NewAPI("原任务已返回，但服务端没有返回可用的上传凭据",
			apperrors.WithReason("context_file_credentials_unavailable"))
	}
	if recovery != nil {
		expires, _ := contextGeneration(init["expiresAt"])
		recovery.operationID = operationID
		recovery.expiresAt = int64(expires)
	}
	transfer := r.transfer
	if batch != nil {
		transfer = batch.transfer
	}
	if transfer == nil {
		transfer = contextSendUpload
	}
	stage = "file_transfer"
	recovery.report("直传文件")
	if err = transfer(ctx, input, init); err != nil {
		message := "文件传输未确认完成；未提交学习。保留 uploadId=" + uploadID + "，请查询 operationId=" + stringMapValue(init, "operationId")
		hint := contextErrorHint("context_file_transfer_unconfirmed", "")
		var failure contextUploadFailure
		if errors.As(err, &failure) {
			message += "；" + failure.Error()
			if detail := contextUploadFailureHints[failure.Error()]; detail != "" {
				hint += " " + detail
			}
		}
		return nil, apperrors.NewAPI(message, apperrors.WithReason("context_file_transfer_unconfirmed"),
			apperrors.WithHint(hint),
			apperrors.WithActions("dws ec task status --operation-id "+stringMapValue(init, "operationId")+" --format json"))
	}
	current, err := f.Stat()
	if err != nil || current.Size() != info.Size() || !current.ModTime().Equal(info.ModTime()) {
		return nil, apperrors.NewAPI("上传期间文件发生变化，未提交学习", apperrors.WithReason("context_file_changed"))
	}
	stage = "file_upload_complete"
	recovery.report("确认接入并提交学习")
	complete := map[string]any{"uploadId": uploadID, "idempotencyKey": "dws-context-file-complete-" + key}
	var result map[string]any
	if recovery == nil {
		result, err = session.callIdempotent(ctx, "context_file_upload_complete", complete)
	} else {
		recovery.complete = complete
		result, err = callContextFileBatch(ctx, session, "context_file_upload_complete", complete)
		if err == nil && stringMapValue(result, "operationId") != operationID {
			return nil, contextFileResponseError()
		}
	}
	if err != nil {
		return nil, err
	}
	return contextFileOperationResult(result)
}

func contextFileAdmission(capabilities map[string]any, input contextUploadInput) error {
	if capabilities["uploadAvailable"] != true || capabilities["learningAvailable"] != true {
		return apperrors.NewAPI("当前组织的文件上传或学习不可用；请查询 file capabilities 中的 unavailableReasons", apperrors.WithReason("context_file_unavailable"))
	}
	limit, ok := contextGeneration(capabilities["maxFileBytes"])
	if !ok || limit <= 0 {
		return contextFilePolicyMissing()
	}
	if int64(limit) < input.Size {
		return apperrors.NewValidation("文件超过服务端大小上限", apperrors.WithReason("context_file_size_limit"))
	}
	return nil
}

// Before creating a new space via `ec put --name`, block files that capabilities
// explicitly disallow or exceed an explicit per-format byte limit so we never
// leave behind an empty space. Unknown or undeclared types are left to server
// arbitration.
func contextFilePreCreateFormatAdmission(capabilities map[string]any, input contextUploadInput) error {
	limits, ok := capabilities["formatLimits"].([]any)
	if !ok || len(limits) == 0 {
		return nil
	}
	ext := strings.TrimPrefix(filepath.Ext(input.Name), ".")
	matchedDirectText := false
	if rawNames, ok := capabilities["directTextFileNames"].([]any); ok {
		for _, item := range rawNames {
			name, ok := item.(string)
			if ok && strings.EqualFold(strings.TrimSpace(name), input.Name) {
				matchedDirectText = true
				break
			}
		}
	}
	var matched []map[string]any
	for _, item := range limits {
		row, ok := item.(map[string]any)
		if !ok {
			continue
		}
		if matchedDirectText && strings.EqualFold(stringMapValue(row, "format"), "DIRECT_TEXT") {
			matched = append(matched, row)
			continue
		}
		if ext == "" {
			continue
		}
		extensions, _ := row["extensions"].([]any)
		for _, value := range extensions {
			extension, ok := value.(string)
			if ok && strings.EqualFold(strings.TrimPrefix(strings.TrimSpace(extension), "."), ext) {
				matched = append(matched, row)
				break
			}
		}
	}
	if len(matched) == 0 {
		return nil
	}
	hasAllowedRow := false
	hasExplicitDisabled := false
	exceededSize := false
	sizeFitsAnyRow := false
	for _, row := range matched {
		if avail, hasAvail := row["uploadAvailable"].(bool); hasAvail && !avail {
			hasExplicitDisabled = true
			continue
		}
		hasAllowedRow = true
		if row["maxBytes"] != nil {
			if maxBytes, valid := contextGeneration(row["maxBytes"]); valid && maxBytes > 0 {
				if int64(maxBytes) < input.Size {
					exceededSize = true
					continue
				}
			}
		}
		sizeFitsAnyRow = true
	}
	if !hasAllowedRow && hasExplicitDisabled {
		return apperrors.NewValidation("服务端未开放该文件格式上传", apperrors.WithReason("context_file_format_unavailable"))
	}
	if exceededSize && !sizeFitsAnyRow {
		return apperrors.NewValidation("文件超过服务端当前格式的大小上限", apperrors.WithReason("context_file_size_limit"))
	}
	return nil
}

func contextFilePolicyMissing() error {
	return apperrors.NewAPI("文件能力未提供有效大小上限，无法确认准入", apperrors.WithReason("context_file_policy_missing"),
		apperrors.WithHint("服务未返回有效大小上限，请核对 file capabilities 策略与版本；缺值不代表文件超限，也不能按无限制继续上传。"))
}

func newContextFileOperationCommand(r *contextRuntime) *cobra.Command {
	flags := append([]corecmd.FlagSpec{contextRequiredFlag("operation-id", "operationId", "文件 operationId 或 ec task list 返回的批次 taskId")}, contextTaskPageFlags("100")...)
	decl := contextFileContract("operation", "ec task status", "查询文件接入阶段或批次逐项学习状态", contextTaskParams(flags))
	decl.Pagination = &contract.PaginationSpec{Kind: "cursor", CursorParameter: "cursor"}
	return newContextLeaf(corecmd.Spec{Use: "status", Short: "查询文件接入任务或批次学习详情", Long: contextFileTaskStatusGuidance, OutputRollout: output.RolloutUnifiedActive,
		Flags: flags, Safety: contextReadSafety(), Contract: decl,
		Validate: func(c *cobra.Command, _ []string) error {
			id, _ := c.Flags().GetString("operation-id")
			if !strings.HasPrefix(id, "ecb_") && (c.Flags().Changed("cursor") || c.Flags().Changed("limit")) {
				return apperrors.NewValidation("--cursor 和 --limit 仅用于批次 taskId")
			}
			return contextValidateTaskPage(c)
		},
		ResultInvoke: func(c *corecmd.Ctx, args map[string]any) (output.CommandResult, error) {
			if r.dryRun() {
				return output.Success(map[string]any{"executed": false}, output.WithDryRun()), nil
			}
			session, err := r.session(c.Command().Context(), contextSourceMCPID, nil)
			if err != nil {
				return nil, err
			}
			operationID, _ := args["operationId"].(string)
			if strings.HasPrefix(operationID, "ecb_") {
				return contextTaskDetail(c.Command().Context(), session, operationID, args)
			}
			result, err := session.call(c.Command().Context(), "context_file_operation_get", map[string]any{"operationId": operationID})
			if err != nil {
				return nil, err
			}
			if stringMapValue(result, "operationId") != operationID {
				return nil, contextFileResponseError()
			}
			return contextFileOperationResult(result)
		},
	})
}

func contextFileOperationResult(result map[string]any) (output.CommandResult, error) {
	id := stringMapValue(result, "operationId")
	phase := stringMapValue(result, "phase")
	if !contextRecoverySafeID(id) || phase == "" {
		return nil, contextFileResponseError()
	}
	if phase == "FAILED" {
		code := stringMapValue(result, "errorCode")
		return nil, apperrors.NewAPI("文件接入任务失败："+code, apperrors.WithReason("context_file_operation_failed"),
			apperrors.WithHint(contextErrorHint("context_file_operation_failed", code)),
			apperrors.WithActions("dws ec task status --operation-id "+id+" --format json"),
			apperrors.WithServerDiag(apperrors.ServerDiagnostics{ServerErrorCode: code}))
	}
	data := map[string]any{"result": result, "learningReady": false}
	switch phase {
	case "SUCCEEDED":
		// The file operation is terminal; source learning has its own status.
		return output.Success(data), nil
	case "PENDING", "RUNNING", "CLEANUP_PENDING":
		return output.Pending(data, &output.OperationInfo{ID: id, State: phase, NextCommand: "dws ec task status --operation-id " + id}), nil
	default:
		return nil, contextFileResponseError()
	}
}
