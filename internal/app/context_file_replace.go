// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package app

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"maps"
	"mime"
	"path/filepath"
	"strings"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd/contract"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
	"github.com/spf13/cobra"
)

const (
	contextFileVersionGetTool      = "context_file_version_get"
	contextFileReplaceInitTool     = "context_file_replace_init"
	contextFileReplaceCompleteTool = "context_file_replace_complete"
	contextFileReplaceGetTool      = "context_file_replace_get"

	contextFileVersionPath       = "ec file version"
	contextFileReplacePath       = "ec file replace"
	contextFileReplaceStatusPath = "ec file replace-status"

	contextFileReplaceDefaultName = "replaced.md"
	contextFileReplaceGuidance    = "替换已有托管原文时，先用 dws ec file version --context-set <空间ID> --file-id <文件ID> --format json 查当前版本 currentVersion（同名文件靠唯一 fileId 隔离，不先删后传）。再用 dws ec file replace --context-set <空间ID> --file-id <文件ID> --expected-version <当前版本> --file <本地文件>（或 --content <正文>）提交替换；重复提交保持同一 --idempotency-key 不重复入库。替换提交后按回执中的 fileId 用 dws ec item availability 查原文/Wiki/图谱各自版本与生效状态；提交超时或遇处理中先用 dws ec file replace-status 查单。钉钉等外部来源不走托管替换，请回源修改后用 dws ec source refresh 刷新。"
)

func contextFileReplaceContract(name, path, description string, params []contract.ParamDecl, outcomes []contract.ResultOutcome, props map[string]any, examples, useWhen, avoidWhen []string) corecmd.ContractDecl {
	return corecmd.ContractDecl{
		Identity: contract.ToolIdentitySpec{
			ProductID:      "ec",
			Name:           "file_" + name,
			CanonicalPath:  "ec.file_" + name,
			CLIPath:        path,
			PrimaryCLIPath: path,
		},
		Description: description,
		Interface:   contextCompositeInterface("调用固定 MCP " + contextSourceMCPID + " 的 ContextFileApiService 托管原文替换工具；身份由可信网关注入"),
		Parameters:  params,
		Selection: contract.SelectionSpec{
			AgentSummary: description,
			UseWhen:      useWhen,
			AvoidWhen:    avoidWhen,
			Examples:     examples,
		},
		Result: contextResultSpec(outcomes, props),
	}
}

func newContextFileVersionCommand(r *contextRuntime) *cobra.Command {
	const desc = "只读查询指定 EC 托管原文的当前有效版本 currentVersion，用于在替换前确认目标文件与乐观锁版本，避免同名文件误替换；钉钉等外部同步来源将返回 SOURCE_MANAGED_EXTERNALLY。"
	examples := []string{
		"dws ec file version --context-set <空间ID> --file-id <文件ID> --format json",
	}
	flags := []corecmd.FlagSpec{
		contextRequiredFlag("context-set", "contextSetId", "目标 Dataset 知识空间 ID（UUID）"),
		contextRequiredFlag("file-id", "fileId", "托管原文唯一标识 fileId（documents.id，从 ec item ls 获取）"),
	}
	params := []contract.ParamDecl{
		contextScopeParam(),
		{Name: "file-id", Property: "fileId", InterfaceType: "string", Required: contextBoolPtr(true), Description: "托管原文唯一标识 fileId"},
	}
	decl := contextFileReplaceContract(
		"version",
		contextFileVersionPath,
		desc,
		params,
		[]contract.ResultOutcome{contract.ResultOutcomeSuccess, contract.ResultOutcomeFailure},
		map[string]any{
			"contextSetId":   map[string]any{"type": "string", "description": "目标知识空间 ID"},
			"fileId":         map[string]any{"type": "string", "description": "托管原文唯一标识 fileId"},
			"currentVersion": map[string]any{"type": "string", "description": "托管原文当前有效版本（替换时传入 --expected-version）"},
			"result":         map[string]any{"type": "object", "description": "服务端完整版本回执", "additionalProperties": true},
			"nextCommands":   map[string]any{"type": "array", "description": "后续可执行的替换与分路查版命令建议", "items": map[string]any{"type": "string"}},
		},
		examples,
		[]string{desc, "替换同名托管文件前先确认目标 fileId 与当前版本"},
		[]string{"查询 Wiki 页面版本请使用 ec read；外部来源刷新请使用 ec source log 与 ec source refresh"},
	)
	return newContextLeaf(corecmd.Spec{
		Use:           "version",
		Short:         "查询托管原文的当前有效版本",
		Long:          desc + "\n\n" + contextFileReplaceGuidance,
		Example:       "  " + strings.Join(examples, "\n  "),
		Flags:         flags,
		Safety:        contextReadSafety(),
		OutputRollout: output.RolloutUnifiedActive,
		Contract:      decl,
		Validate:      contextValidateFileVersionFlags,
		ResultInvoke: func(c *corecmd.Ctx, args map[string]any) (output.CommandResult, error) {
			return r.getManagedFileVersion(c.Command().Context(), args)
		},
	})
}

func newContextFileReplaceCommand(r *contextRuntime) *cobra.Command {
	const desc = "按唯一 fileId 与乐观锁 --expected-version 原地替换 EC 托管原文（支持 --file 本地文件或 --content 正文），直传并原子切换有效版本，返回新旧版本关联、learningTaskId 与分路查版入口。失败不覆盖原有效版本，禁止先删后传；重复提交保持同一 --idempotency-key 不重复入库。"
	examples := []string{
		"dws ec file replace --context-set <空间ID> --file-id <文件ID> --expected-version <当前版本> --file <本地文件路径> --dry-run",
		"dws ec file replace --context-set <空间ID> --file-id <文件ID> --expected-version <当前版本> --content '报销审批时限：5 个工作日。' --filename policy.md --dry-run",
	}
	flags := []corecmd.FlagSpec{
		contextRequiredFlag("context-set", "contextSetId", "目标 Dataset 知识空间 ID（UUID）"),
		contextRequiredFlag("file-id", "fileId", "待替换托管原文的唯一标识 fileId（替换后 ID 不变）"),
		contextRequiredFlag("expected-version", "expectedVersion", "预期当前版本（从 ec file version 获取）；版本过期将拒绝写入且保留旧稿"),
		{Name: "file", Bind: "file", Trim: true, OmitEmpty: true, Usage: "替换用的本地新文件路径（非空普通文件，不支持 .zip 归档）；与 --content 二选一"},
		{Name: "content", Bind: "content", OmitEmpty: true, Usage: "直接传入的新版文本正文（非空）；与 --file 二选一，可配 --filename 指定文件名"},
		{Name: "filename", Bind: "filename", Trim: true, OmitEmpty: true, Usage: "可选覆盖提交文件名（如 policy.md）；使用 --content 且省略时默认 replaced.md"},
		{Name: "idempotency-key", Bind: "idempotencyKey", Trim: true, OmitEmpty: true, Usage: "可选幂等键（1～128 字符）；重试同一次替换时原样复用以避免重复入库，省略时自动生成"},
	}
	params := []contract.ParamDecl{
		contextScopeParam(),
		{Name: "file-id", Property: "fileId", InterfaceType: "string", Required: contextBoolPtr(true), Description: "待替换托管原文唯一标识 fileId"},
		{Name: "expected-version", Property: "expectedVersion", InterfaceType: "string", Required: contextBoolPtr(true), Description: "预期当前版本（乐观锁），从 ec file version 获取"},
		{Name: "file", Property: "file", InterfaceType: "string", Description: "本地新文件路径；与 --content 二选一"},
		{Name: "content", Property: "content", InterfaceType: "string", Description: "新版文本正文；与 --file 二选一"},
		{Name: "filename", Property: "filename", InterfaceType: "string", Description: "可选文件名（不含路径分隔符，不支持 .zip）"},
		{Name: "idempotency-key", Property: "idempotencyKey", InterfaceType: "string", Description: "可选幂等键；重试同一请求时保留原键避免重复入库"},
	}
	decl := contextFileReplaceContract(
		"replace",
		contextFileReplacePath,
		desc,
		params,
		[]contract.ResultOutcome{contract.ResultOutcomeSuccess, contract.ResultOutcomePending, contract.ResultOutcomeFailure},
		map[string]any{
			"contextSetId":     map[string]any{"type": "string", "description": "目标知识空间 ID"},
			"fileId":           map[string]any{"type": "string", "description": "托管原文唯一标识 fileId（替换后不变）"},
			"operationId":      map[string]any{"type": "string", "description": "本次替换操作号（rpR- 前缀），用于查单恢复"},
			"phase":            map[string]any{"type": "string", "description": "替换阶段：COMMITTED 或 RESERVED"},
			"previousVersion":  map[string]any{"type": "string", "description": "替换前的旧版本号"},
			"newVersion":       map[string]any{"type": "string", "description": "本次提交生成的新版本号（权威值）"},
			"currentVersion":   map[string]any{"type": "string", "description": "服务端返回的当前版本（并发确认时以 newVersion 为准，下次替换前重新执行 ec file version）"},
			"learningTaskId":   map[string]any{"type": "string", "description": "本次替换触发的学习任务消息 ID"},
			"dispatchState":    map[string]any{"type": "string", "description": "学习任务投递状态：PENDING、SENT 或 SUPERSEDED"},
			"idempotencyKey":   map[string]any{"type": "string", "description": "本次替换使用的幂等键"},
			"idempotentReplay": map[string]any{"type": "boolean", "description": "是否为已提交请求的幂等重放回执"},
			"learningReady":    map[string]any{"type": "boolean", "description": "提交仅表示原文切换并触发异步学习，固定 false；生效版本请查 ec item availability"},
			"result":           map[string]any{"type": "object", "description": "脱敏后的服务端完整替换回执（不含上传凭据）", "additionalProperties": true},
			"nextCommands":     map[string]any{"type": "array", "description": "后续可执行的查版、查单与版本核对命令", "items": map[string]any{"type": "string"}},
		},
		examples,
		[]string{desc, contextFileReplaceGuidance},
		[]string{
			"新增文件请使用 ec put 或 ec put-batch",
			"修改 Wiki 页面请使用 ec write",
			"钉钉文档等外部来源请在源系统修改后使用 ec source refresh",
		},
	)
	return newContextLeaf(corecmd.Spec{
		Use:           "replace",
		Short:         "按文件 ID 和预期版本安全替换托管原文",
		Long:          desc + "\n\n" + contextUploadTimeoutGuidance + "\n\n" + contextFileReplaceGuidance,
		Example:       "  " + strings.Join(examples, "\n  "),
		Flags:         flags,
		Constraints:   []corecmd.Constraint{{Kind: corecmd.ExactlyOne, Flags: []string{"file", "content"}}},
		Safety:        contract.SafetySpec{Effect: "write", Risk: "medium", Confirmation: "user_required", Idempotency: "idempotent"},
		OutputRollout: output.RolloutUnifiedActive,
		Contract:      decl,
		Validate:      contextValidateFileReplaceFlags,
		ResultInvoke: func(c *corecmd.Ctx, args map[string]any) (output.CommandResult, error) {
			return r.replaceManagedFile(c.Command().Context(), args)
		},
	})
}

func newContextFileReplaceStatusCommand(r *contextRuntime) *cobra.Command {
	const desc = "只读查询本人发起的托管原文替换回执（phase、previousVersion、newVersion、currentVersion、learningTaskId、dispatchState）。提交超时或遇处理中（CHAT-B100-01-01-013）时优先查单确认结果，不盲目发起另一份替换。"
	examples := []string{
		"dws ec file replace-status --context-set <空间ID> --file-id <文件ID> --operation-id <替换操作ID> --format json",
	}
	flags := []corecmd.FlagSpec{
		contextRequiredFlag("context-set", "contextSetId", "目标 Dataset 知识空间 ID（UUID）"),
		contextRequiredFlag("file-id", "fileId", "托管原文唯一标识 fileId"),
		contextRequiredFlag("operation-id", "operationId", "替换操作号 operationId（rpR- 前缀）"),
	}
	params := []contract.ParamDecl{
		contextScopeParam(),
		{Name: "file-id", Property: "fileId", InterfaceType: "string", Required: contextBoolPtr(true), Description: "托管原文唯一标识 fileId"},
		{Name: "operation-id", Property: "operationId", InterfaceType: "string", Required: contextBoolPtr(true), Description: "替换操作号 operationId"},
	}
	decl := contextFileReplaceContract(
		"replace_status",
		contextFileReplaceStatusPath,
		desc,
		params,
		[]contract.ResultOutcome{contract.ResultOutcomeSuccess, contract.ResultOutcomePending, contract.ResultOutcomeFailure},
		map[string]any{
			"contextSetId":    map[string]any{"type": "string", "description": "目标知识空间 ID"},
			"fileId":          map[string]any{"type": "string", "description": "托管原文唯一标识 fileId"},
			"operationId":     map[string]any{"type": "string", "description": "替换操作号 operationId"},
			"phase":           map[string]any{"type": "string", "description": "替换阶段：COMMITTED 或 RESERVED"},
			"previousVersion": map[string]any{"type": "string", "description": "替换前版本"},
			"newVersion":      map[string]any{"type": "string", "description": "替换后版本"},
			"currentVersion":  map[string]any{"type": "string", "description": "当前版本"},
			"learningTaskId":  map[string]any{"type": "string", "description": "触发的学习任务消息 ID"},
			"dispatchState":   map[string]any{"type": "string", "description": "学习任务投递状态：PENDING、SENT 或 SUPERSEDED"},
			"learningReady":   map[string]any{"type": "boolean", "description": "回执仅反映替换提交与投递状态，固定 false；查生效版本请用 ec item availability"},
			"result":          map[string]any{"type": "object", "description": "脱敏后的服务端替换回执", "additionalProperties": true},
			"nextCommands":    map[string]any{"type": "array", "description": "后续可执行的查版与核对命令", "items": map[string]any{"type": "string"}},
		},
		examples,
		[]string{desc, "核对替换任务是否已提交及对应的学习任务投递状态"},
		[]string{"查询普通上传批次请使用 ec task status；查询原文/Wiki/图谱各自生效版本请使用 ec item availability"},
	)
	return newContextLeaf(corecmd.Spec{
		Use:           "replace-status",
		Short:         "查询托管原文替换操作回执",
		Long:          desc + "\n\n" + contextFileReplaceGuidance,
		Example:       "  " + strings.Join(examples, "\n  "),
		Flags:         flags,
		Safety:        contextReadSafety(),
		OutputRollout: output.RolloutUnifiedActive,
		Contract:      decl,
		Validate:      contextValidateFileReplaceStatusFlags,
		ResultInvoke: func(c *corecmd.Ctx, args map[string]any) (output.CommandResult, error) {
			return r.getFileReplacementStatus(c.Command().Context(), args)
		},
	})
}

func contextValidateFileVersionFlags(cmd *cobra.Command, _ []string) error {
	setID, _ := cmd.Flags().GetString("context-set")
	if err := contextValidateDatasetUUID(setID); err != nil {
		return err
	}
	fileID, _ := cmd.Flags().GetString("file-id")
	return contextValidateManagedFileID(fileID)
}

func contextValidateFileReplaceStatusFlags(cmd *cobra.Command, _ []string) error {
	if err := contextValidateFileVersionFlags(cmd, nil); err != nil {
		return err
	}
	opID, _ := cmd.Flags().GetString("operation-id")
	opID = strings.TrimSpace(opID)
	if !contextRecoverySafeID(opID) {
		return apperrors.NewValidation("--operation-id 格式无效，须为替换回执返回的合法操作号")
	}
	return nil
}

func contextValidateFileReplaceFlags(cmd *cobra.Command, _ []string) error {
	if err := contextValidateFileVersionFlags(cmd, nil); err != nil {
		return err
	}
	expectedVer, _ := cmd.Flags().GetString("expected-version")
	expectedVer = strings.TrimSpace(expectedVer)
	if expectedVer == "" || len(expectedVer) > 256 || strings.ContainsAny(expectedVer, "\r\n\t ") {
		return apperrors.NewValidation("--expected-version 须为非空版本号（请先执行 dws ec file version 获取 currentVersion）")
	}
	if cmd.Flags().Changed("filename") {
		name, _ := cmd.Flags().GetString("filename")
		if err := contextValidateReplacementFilename(name); err != nil {
			return err
		}
	}
	if cmd.Flags().Changed("idempotency-key") {
		key, _ := cmd.Flags().GetString("idempotency-key")
		key = strings.TrimSpace(key)
		if key == "" || len(key) > 128 || !contextRecoverySafeID(key) {
			return apperrors.NewValidation("--idempotency-key 须为 1～128 位安全字符（字母、数字、._-）", apperrors.WithReason("context_invalid_idempotency_key"))
		}
	}
	if cmd.Flags().Changed("content") {
		content, _ := cmd.Flags().GetString("content")
		if len(content) == 0 {
			return apperrors.NewValidation("--content 不能为空")
		}
	}
	return nil
}

func contextValidateDatasetUUID(id string) error {
	id = strings.TrimSpace(id)
	if !validContextSetID(id) || !contextSafeCommandID.MatchString(id) {
		return apperrors.NewValidation("--context-set 须为合法的 Dataset 知识空间 UUID", apperrors.WithReason("context_invalid_scope"))
	}
	return nil
}

func contextValidateManagedFileID(id string) error {
	id = strings.TrimSpace(id)
	if id == "" || len(id) > 128 || !contextRecoverySafeID(id) {
		return apperrors.NewValidation("--file-id 须为非空合法托管文件 ID（可从 dws ec item ls 获取）")
	}
	return nil
}

func contextValidateReplacementFilename(name string) error {
	name = strings.TrimSpace(name)
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, `/\`) || strings.ContainsAny(name, "\x00\r\n") {
		return apperrors.NewValidation("--filename 须为合法文件名且不能包含路径分隔符")
	}
	if strings.EqualFold(filepath.Ext(name), ".zip") {
		return apperrors.NewValidation("托管原文替换不支持 .zip 压缩包或归档文件，请提供单个正文文件", apperrors.WithReason("context_file_format_unavailable"))
	}
	return nil
}

func contextReplacementMIME(name string) string {
	ext := strings.ToLower(filepath.Ext(name))
	if ext == ".md" || ext == ".markdown" {
		return "text/markdown"
	}
	contentType := mime.TypeByExtension(ext)
	if contentType == "" {
		return "application/octet-stream"
	}
	contentType, _, _ = mime.ParseMediaType(contentType)
	if contentType == "" {
		return "application/octet-stream"
	}
	return contentType
}

type contextReplacementSource struct {
	input   contextUploadInput
	sha256  string
	cleanup func()
	verify  func() error
}

func loadContextReplacementSource(args map[string]any) (*contextReplacementSource, error) {
	filePath := strings.TrimSpace(stringMapValue(args, "file"))
	overrideName := strings.TrimSpace(stringMapValue(args, "filename"))
	if filePath != "" {
		f, err := openContextInput(filePath)
		if err != nil {
			return nil, apperrors.NewValidation("无法读取本地文件", apperrors.WithCause(err))
		}
		info, err := f.Stat()
		if err != nil || !info.Mode().IsRegular() || info.Size() < 1 {
			_ = f.Close()
			return nil, apperrors.NewValidation("仅支持非空普通文件")
		}
		name := info.Name()
		if overrideName != "" {
			name = overrideName
		}
		if err := contextValidateReplacementFilename(name); err != nil {
			_ = f.Close()
			return nil, err
		}
		hasher := sha256.New()
		written, err := io.Copy(hasher, io.NewSectionReader(f, 0, info.Size()))
		if err != nil || written != info.Size() {
			_ = f.Close()
			return nil, apperrors.NewValidation("读取本地文件计算 SHA-256 失败", apperrors.WithCause(err))
		}
		sum := hex.EncodeToString(hasher.Sum(nil))
		return &contextReplacementSource{
			input: contextUploadInput{
				Reader:      io.NewSectionReader(f, 0, info.Size()),
				Name:        name,
				Size:        info.Size(),
				ContentType: contextReplacementMIME(name),
			},
			sha256:  sum,
			cleanup: func() { _ = f.Close() },
			verify: func() error {
				current, statErr := f.Stat()
				if statErr != nil || current.Size() != info.Size() || !current.ModTime().Equal(info.ModTime()) {
					return apperrors.NewAPI("上传期间本地文件发生变化，未提交替换；原有效版本未被覆盖", apperrors.WithReason("context_file_changed"))
				}
				return nil
			},
		}, nil
	}

	rawContent, _ := args["content"].(string)
	if len(rawContent) == 0 {
		return nil, apperrors.NewValidation("--content 不能为空")
	}
	name := contextFileReplaceDefaultName
	if overrideName != "" {
		name = overrideName
	}
	if err := contextValidateReplacementFilename(name); err != nil {
		return nil, err
	}
	buf := []byte(rawContent)
	sumBytes := sha256.Sum256(buf)
	return &contextReplacementSource{
		input: contextUploadInput{
			Reader:      bytes.NewReader(buf),
			Name:        name,
			Size:        int64(len(buf)),
			ContentType: contextReplacementMIME(name),
		},
		sha256:  hex.EncodeToString(sumBytes[:]),
		cleanup: func() {},
		verify:  func() error { return nil },
	}, nil
}

func contextWrapFileReplaceToolUnavailable(err error, toolName string) error {
	if err == nil {
		return nil
	}
	var typed *apperrors.Error
	if errors.As(err, &typed) && typed.Reason == "published_mcp_tool_not_found" {
		return apperrors.NewDiscovery("当前已发布的 MCP "+contextSourceMCPID+" 版本尚未开放托管原文替换工具 "+toolName+"，请求尚未发送",
			apperrors.WithReason("context_file_replace_contract_unavailable"),
			apperrors.WithExecutionStarted(false),
			apperrors.WithHint("请确认 MCP "+contextSourceMCPID+" 已完成 "+toolName+" 工具审核与上架后再执行，或先通过 dws mcp published tools "+contextSourceMCPID+" --format json 核对已发布工具列表。"),
			apperrors.WithActions("dws mcp published tools "+contextSourceMCPID+" --format json"))
	}
	return err
}

func (r *contextRuntime) getManagedFileVersion(ctx context.Context, args map[string]any) (output.CommandResult, error) {
	setID := strings.TrimSpace(stringMapValue(args, "contextSetId"))
	fileID := strings.TrimSpace(stringMapValue(args, "fileId"))
	if r.dryRun() {
		return output.Success(map[string]any{
			"executed":     false,
			"tool":         contextFileVersionGetTool,
			"contextSetId": setID,
			"fileId":       fileID,
		}, output.WithDryRun()), nil
	}
	session, err := r.session(ctx, contextSourceMCPID, []string{setID})
	if err != nil {
		return nil, err
	}
	result, err := session.call(ctx, contextFileVersionGetTool, map[string]any{
		"contextSetId": setID,
		"fileId":       fileID,
	})
	if err != nil {
		return nil, contextWrapFileReplaceToolUnavailable(err, contextFileVersionGetTool)
	}
	currentVer := strings.TrimSpace(stringMapValue(result, "currentVersion"))
	if stringMapValue(result, "fileId") != fileID || currentVer == "" {
		return nil, contextFileResponseError()
	}
	return output.Success(map[string]any{
		"contextSetId":   setID,
		"fileId":         fileID,
		"currentVersion": currentVer,
		"result":         contextSanitizeReplacementResult(result),
		"nextCommands": []string{
			fmt.Sprintf("dws ec file replace --context-set %s --file-id %s --expected-version %s --file <本地文件路径> --dry-run", setID, fileID, currentVer),
			fmt.Sprintf("dws ec item availability --context-set %s --item-ids %s --format json", setID, fileID),
		},
	}), nil
}

func (r *contextRuntime) replaceManagedFile(ctx context.Context, args map[string]any) (output.CommandResult, error) {
	setID := strings.TrimSpace(stringMapValue(args, "contextSetId"))
	fileID := strings.TrimSpace(stringMapValue(args, "fileId"))
	expectedVer := strings.TrimSpace(stringMapValue(args, "expectedVersion"))

	source, err := loadContextReplacementSource(args)
	if err != nil {
		return nil, err
	}
	defer source.cleanup()

	idemKey := strings.TrimSpace(stringMapValue(args, "idempotencyKey"))
	if idemKey == "" {
		generated, keyErr := r.requestKey()
		if keyErr != nil {
			return nil, keyErr
		}
		idemKey = "dws-context-file-replace-" + generated
	}

	if r.dryRun() {
		return output.Success(map[string]any{
			"executed":            false,
			"tools":               []string{contextFileReplaceInitTool, contextFileReplaceCompleteTool},
			"contextSetId":        setID,
			"fileId":              fileID,
			"expectedVersion":     expectedVer,
			"originalName":        source.input.Name,
			"byteSize":            source.input.Size,
			"declaredContentType": source.input.ContentType,
			"sha256":              source.sha256,
			"idempotencyKey":      idemKey,
		}, output.WithDryRun()), nil
	}

	session, err := r.session(ctx, contextSourceMCPID, []string{setID})
	if err != nil {
		return nil, err
	}
	initArgs := map[string]any{
		"contextSetId":        setID,
		"fileId":              fileID,
		"expectedVersion":     expectedVer,
		"idempotencyKey":      idemKey,
		"originalName":        source.input.Name,
		"byteSize":            source.input.Size,
		"declaredContentType": source.input.ContentType,
		"sha256":              source.sha256,
	}
	initRes, err := session.callIdempotent(ctx, contextFileReplaceInitTool, initArgs)
	if err != nil {
		var typed *apperrors.Error
		if errors.As(err, &typed) && typed.Reason == "published_mcp_execution_unknown" {
			copyErr := *typed
			copyErr.Details = maps.Clone(typed.Details)
			if copyErr.Details == nil {
				copyErr.Details = map[string]any{}
			}
			copyErr.Details["idempotencyKey"] = idemKey
			copyErr.Details["contextSetId"] = setID
			copyErr.Details["fileId"] = fileID
			copyErr.Hint = "保留 details.idempotencyKey。恢复原请求时使用 --idempotency-key 和相同的文件、版本及参数。"
			return nil, contextAttachReplacementRecovery(&copyErr, setID, fileID, stringMapValue(typed.Details, "operationId"))
		}
		return nil, contextWrapFileReplaceToolUnavailable(err, contextFileReplaceInitTool)
	}
	if stringMapValue(initRes, "contextSetId") != setID || stringMapValue(initRes, "fileId") != fileID {
		return nil, contextFileResponseError()
	}
	opID := strings.TrimSpace(stringMapValue(initRes, "operationId"))
	phase := strings.ToUpper(strings.TrimSpace(stringMapValue(initRes, "phase")))
	if !contextRecoverySafeID(opID) || phase == "" {
		return nil, contextFileResponseError()
	}

	// Idempotent replay of an already-committed replacement returns the committed
	// receipt directly without issuing a new upload ticket or duplicate ingestion.
	if phase == "COMMITTED" {
		return contextFileReplacementResult(setID, fileID, opID, idemKey, true, initRes)
	}

	uploadID := strings.TrimSpace(stringMapValue(initRes, "uploadId"))
	uploadURL := strings.TrimSpace(stringMapValue(initRes, "uploadUrl"))
	if uploadID == "" || uploadURL == "" {
		return nil, apperrors.NewAPI("替换初始化回执缺少可用的上传票据，未执行上传；原有效版本未被覆盖",
			apperrors.WithReason("context_file_credentials_unavailable"),
			apperrors.WithActions(contextFileReplaceStatusCommandString(setID, fileID, opID)))
	}

	ticket := map[string]any{
		"credentialsAvailable": true,
		"uploadType":           "OSS_PRESIGNED_PUT",
		"uploadUrl":            uploadURL,
		"uploadHeaders":        initRes["uploadHeaders"],
		"expiresAt":            initRes["expiresAt"],
	}
	transfer := r.transfer
	if transfer == nil {
		transfer = contextSendUpload
	}
	if err = transfer(ctx, source.input, ticket); err != nil {
		message := "替换文件传输未确认完成，未提交切换，原有效版本未被覆盖。保留 operationId=" + opID
		hint := contextErrorHint("context_file_transfer_unconfirmed", "")
		var failure contextUploadFailure
		if errors.As(err, &failure) {
			message += "；" + failure.Error()
			if detail := contextUploadFailureHints[failure.Error()]; detail != "" {
				hint += " " + detail
			}
		}
		return nil, apperrors.NewAPI(message,
			apperrors.WithReason("context_file_transfer_unconfirmed"),
			apperrors.WithHint(hint),
			apperrors.WithActions(contextFileReplaceStatusCommandString(setID, fileID, opID)))
	}
	if err = source.verify(); err != nil {
		return nil, err
	}

	completeRes, err := session.callIdempotent(ctx, contextFileReplaceCompleteTool, map[string]any{
		"contextSetId": setID,
		"fileId":       fileID,
		"operationId":  opID,
		"uploadId":     uploadID,
	})
	if err != nil {
		err = contextWrapFileReplaceToolUnavailable(err, contextFileReplaceCompleteTool)
		return nil, contextAttachReplacementRecovery(err, setID, fileID, opID)
	}
	return contextFileReplacementResult(setID, fileID, opID, idemKey, false, completeRes)
}

func (r *contextRuntime) getFileReplacementStatus(ctx context.Context, args map[string]any) (output.CommandResult, error) {
	setID := strings.TrimSpace(stringMapValue(args, "contextSetId"))
	fileID := strings.TrimSpace(stringMapValue(args, "fileId"))
	opID := strings.TrimSpace(stringMapValue(args, "operationId"))
	if r.dryRun() {
		return output.Success(map[string]any{
			"executed":     false,
			"tool":         contextFileReplaceGetTool,
			"contextSetId": setID,
			"fileId":       fileID,
			"operationId":  opID,
		}, output.WithDryRun()), nil
	}
	session, err := r.session(ctx, contextSourceMCPID, []string{setID})
	if err != nil {
		return nil, err
	}
	result, err := session.call(ctx, contextFileReplaceGetTool, map[string]any{
		"contextSetId": setID,
		"fileId":       fileID,
		"operationId":  opID,
	})
	if err != nil {
		return nil, contextWrapFileReplaceToolUnavailable(err, contextFileReplaceGetTool)
	}
	return contextFileReplacementResult(setID, fileID, opID, "", false, result)
}

func contextFileReplacementResult(setID, fileID, expectedOpID, idemKey string, replay bool, raw map[string]any) (output.CommandResult, error) {
	gotFileID := strings.TrimSpace(stringMapValue(raw, "fileId"))
	opID := strings.TrimSpace(stringMapValue(raw, "operationId"))
	phase := strings.ToUpper(strings.TrimSpace(stringMapValue(raw, "phase")))
	if stringMapValue(raw, "contextSetId") != setID || gotFileID != fileID || opID != expectedOpID || phase == "" ||
		(phase == "COMMITTED" && stringMapValue(raw, "newVersion") == "") {
		return nil, contextAttachReplacementRecovery(contextFileResponseError(), setID, fileID, expectedOpID)
	}
	sanitized := contextSanitizeReplacementResult(raw)
	statusCmd := contextFileReplaceStatusCommandString(setID, fileID, opID)
	availCmd := fmt.Sprintf("dws ec item availability --context-set %s --item-ids %s --format json", setID, fileID)
	versionCmd := fmt.Sprintf("dws ec file version --context-set %s --file-id %s --format json", setID, fileID)

	data := map[string]any{
		"contextSetId":    setID,
		"fileId":          fileID,
		"operationId":     opID,
		"phase":           phase,
		"previousVersion": stringMapValue(raw, "previousVersion"),
		"newVersion":      stringMapValue(raw, "newVersion"),
		"currentVersion":  stringMapValue(raw, "currentVersion"),
		"learningTaskId":  stringMapValue(raw, "learningTaskId"),
		"dispatchState":   stringMapValue(raw, "dispatchState"),
		"learningReady":   false,
		"result":          sanitized,
		"nextCommands":    []string{availCmd, statusCmd, versionCmd},
	}
	if idemKey != "" {
		data["idempotencyKey"] = idemKey
		data["idempotentReplay"] = replay
	}
	switch phase {
	case "COMMITTED":
		return output.Success(data), nil
	case "RESERVED", "PENDING", "RUNNING":
		return output.Pending(data, &output.OperationInfo{
			ID:          opID,
			State:       phase,
			NextCommand: statusCmd,
		}), nil
	default:
		return nil, contextFileResponseError()
	}
}

func contextSanitizeReplacementResult(raw map[string]any) map[string]any {
	sanitized := make(map[string]any, len(raw))
	for key, value := range raw {
		switch key {
		case "uploadUrl", "uploadHeaders", "expiresAt":
			continue
		default:
			sanitized[key] = value
		}
	}
	return sanitized
}

func contextFileReplaceStatusCommandString(setID, fileID, opID string) string {
	return fmt.Sprintf("dws ec file replace-status --context-set %s --file-id %s --operation-id %s --format json", setID, fileID, opID)
}

func contextAttachReplacementRecovery(err error, setID, fileID, opID string) error {
	var typed *apperrors.Error
	if !errors.As(err, &typed) || !contextRecoverySafeID(opID) {
		return err
	}
	copyErr := *typed
	if len(copyErr.Actions) == 0 {
		copyErr.Actions = []string{contextFileReplaceStatusCommandString(setID, fileID, opID)}
	}
	return &copyErr
}
