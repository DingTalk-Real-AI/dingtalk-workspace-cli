// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package app

import (
	"errors"
	"fmt"
	"io"
	"maps"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd/contract"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/transport"
	"github.com/spf13/cobra"
)

const (
	contextFaqListTool          = "context_faq_list"
	contextFaqGetTool           = "context_faq_get"
	contextFaqCreateTool        = "context_faq_create"
	contextFaqUpdateTool        = "context_faq_update"
	contextFaqEnableTool        = "context_faq_enable"
	contextFaqDisableTool       = "context_faq_disable"
	contextFaqImportPreviewTool = "context_faq_import_preview"
	contextFaqImportCommitTool  = "context_faq_import_commit"
	contextFaqImportStatusTool  = "context_faq_import_status"

	contextFaqMaxBytes      = 8 << 20
	contextFaqMaxBatchCount = 100

	contextFaqGuidance = "管理 Dataset 知识空间的标准问答（FAQ），先用 ec ls 取得目标空间 UUID，再使用 ec faq ls/get 查询，ec faq create/update 新增或修改，ec faq enable/disable 启停条目，ec faq import-preview → import-commit → import-status 批量导入 UTF-8 CSV。"
)

func mountContextFaq(root *cobra.Command, runtime *contextRuntime) {
	faq := contextGroup("faq", "Dataset 知识空间标准问答管理")
	faq.Long = "管理 Dataset 知识空间内的标准问答（FAQ），覆盖列表查询、详情回读、单条新增/修改、批量启停与 UTF-8 CSV 批量导入。所有命令仅支持标准小写 Dataset 空间 UUID，身份由网关注入。"
	faq.AddCommand(
		newContextFaqListCommand(runtime),
		newContextFaqGetCommand(runtime),
		newContextFaqCreateCommand(runtime),
		newContextFaqUpdateCommand(runtime),
		newContextFaqBatchToggleCommand(runtime, true),
		newContextFaqBatchToggleCommand(runtime, false),
		newContextFaqImportPreviewCommand(runtime),
		newContextFaqImportActionCommand(runtime, false),
		newContextFaqImportActionCommand(runtime, true),
	)
	root.AddCommand(faq)
}

func contextFaqPayload(result transport.ToolCallResult) (map[string]any, error) {
	payload, err := contextBusinessPayload(result)
	if err != nil {
		return nil, err
	}
	receipt := payload
	if _, wrapped := payload["result"]; wrapped {
		receipt, err = contextUnwrapBusinessPayload(payload)
		if err != nil {
			return nil, err
		}
	}
	receipt = maps.Clone(receipt)
	delete(receipt, "success")
	if trace := contextBusinessTraceID(receipt, payload); trace != "" {
		receipt["traceId"] = trace
	}
	return receipt, nil
}

func contextValidateFaqDatasetScope(cmd *cobra.Command, args []string) error {
	if err := contextValidateScope(cmd, args); err != nil {
		return err
	}
	id, _ := cmd.Flags().GetString("context-set")
	if !contextIsDatasetID(strings.TrimSpace(id)) {
		return apperrors.NewValidation("标准问答管理仅支持标准小写 Dataset 空间 UUID（不支持旧 cs_* 空间）",
			apperrors.WithReason("context_faq_dataset_required"))
	}
	return nil
}

func contextReadFaqUTF8File(path, flagName, label string) (string, error) {
	f, err := openContextInput(path)
	if err != nil {
		return "", apperrors.NewValidation(fmt.Sprintf("--%s 无法打开%s文件", flagName, label),
			apperrors.WithReason("context_faq_file_invalid"), apperrors.WithCause(err))
	}
	defer f.Close()
	stat, err := f.Stat()
	if err != nil || !stat.Mode().IsRegular() {
		return "", apperrors.NewValidation(fmt.Sprintf("--%s 须指向常规本地文件", flagName),
			apperrors.WithReason("context_faq_file_invalid"))
	}
	raw, err := io.ReadAll(io.LimitReader(f, contextFaqMaxBytes+1))
	if err != nil {
		return "", apperrors.NewValidation(fmt.Sprintf("--%s 读取%s文件失败", flagName, label),
			apperrors.WithReason("context_faq_file_invalid"), apperrors.WithCause(err))
	}
	if len(raw) > contextFaqMaxBytes {
		return "", apperrors.NewValidation(fmt.Sprintf("--%s 文件不能超过 8 MiB", flagName),
			apperrors.WithReason("context_faq_content_too_large"))
	}
	if !utf8.Valid(raw) {
		return "", apperrors.NewValidation(fmt.Sprintf("--%s 文件须为有效 UTF-8 文本", flagName),
			apperrors.WithReason("context_faq_invalid_utf8"))
	}
	text := string(raw)
	if strings.TrimSpace(text) == "" {
		return "", apperrors.NewValidation(fmt.Sprintf("--%s 文件内容不能为空", flagName),
			apperrors.WithReason("context_faq_content_empty"))
	}
	return text, nil
}

func contextFaqCanonicalIDs(raw []string) ([]string, error) {
	if len(raw) == 0 || len(raw) > contextFaqMaxBatchCount {
		return nil, apperrors.NewValidation("--faq-ids 须提供 1～100 个非空且互异的标准问答 ID",
			apperrors.WithReason("context_faq_ids_invalid"))
	}
	seen := make(map[string]bool, len(raw))
	ids := make([]string, 0, len(raw))
	for _, item := range raw {
		id := strings.TrimSpace(item)
		if id == "" || seen[id] {
			return nil, apperrors.NewValidation("--faq-ids 不能包含空值或重复 ID，须为 1～100 个非空且互异的字符串",
				apperrors.WithReason("context_faq_ids_invalid"))
		}
		seen[id] = true
		ids = append(ids, id)
	}
	return ids, nil
}

func contextRedactImportDryRunArgs(args map[string]any) map[string]any {
	preview := make(map[string]any, len(args)+2)
	for k, v := range args {
		switch k {
		case "previewToken":
			if s, ok := v.(string); ok && s != "" {
				preview[k] = "[REDACTED]"
				preview["previewTokenBytes"] = len(s)
				continue
			}
		case "csvText":
			if s, ok := v.(string); ok {
				preview["csvRedacted"] = true
				preview["csvBytes"] = len(s)
				preview["csvLines"] = len(strings.Split(strings.TrimRight(s, "\r\n"), "\n"))
				continue
			}
		case "xlsxBase64":
			if s, ok := v.(string); ok {
				preview["xlsxRedacted"] = true
				preview["xlsxBase64Bytes"] = len(s)
				continue
			}
		}
		preview[k] = v
	}
	return preview
}

func (r *contextRuntime) invokeContextFaq(c *corecmd.Ctx, tool string, args map[string]any) (map[string]any, bool, error) {
	if c.DryRun() || r.dryRun() {
		return map[string]any{"tool": tool, "arguments": contextRedactImportDryRunArgs(args), "executed": false}, true, nil
	}
	ctx := c.Command().Context()
	id := stringMapValue(args, "contextSetId")
	session, err := r.session(ctx, contextSourceMCPID, []string{id})
	if err != nil {
		return nil, false, err
	}
	receipt, err := session.call(ctx, tool, args)
	if err != nil {
		var typed *apperrors.Error
		if errors.As(err, &typed) && typed.Reason == "published_mcp_tool_not_found" {
			return nil, false, apperrors.NewDiscovery("当前已发布的 MCP 版本尚未开放标准问答管理工具 "+tool+"，请求尚未发送",
				apperrors.WithReason("context_faq_contract_unavailable"),
				apperrors.WithExecutionStarted(false),
				apperrors.WithHint("请确认 MCP "+contextSourceMCPID+" 已完成标准问答工具上架后再执行，或先通过 dws mcp published tools "+contextSourceMCPID+" 核对当前已发布工具列表。"),
				apperrors.WithActions("dws mcp published tools "+contextSourceMCPID+" --format json"))
		}
		return nil, false, err
	}
	return receipt, false, nil
}

func newContextFaqListCommand(runtime *contextRuntime) *cobra.Command {
	const path = "ec faq ls"
	title := "分页查询知识空间的标准问答列表"
	example := "dws ec faq ls --context-set <空间UUID> --page 1 --page-size 20 --format json"
	return newContextLeaf(corecmd.Spec{
		Use:     "ls",
		Short:   title,
		Long:    "分页查询指定 Dataset 知识空间的标准问答列表，支持按问题关键词筛选。需具备空间 SPACE_VIEW 权限。可用返回条目中的 faqId 配合 ec faq get 回读详情，或用于 ec faq update/enable/disable。",
		Example: "  " + example + "\n  dws ec faq ls --context-set <空间UUID> --keyword '报销' --format json",
		Flags: []corecmd.FlagSpec{
			contextScopeFlag(),
			{Name: "keyword", Bind: "keyword", OmitEmpty: true, Trim: true, Usage: "按问题关键词筛选"},
			{Name: "page", Bind: "page", Kind: corecmd.KindInt, Usage: "页码，默认 1，正整数"},
			{Name: "page-size", Bind: "pageSize", Kind: corecmd.KindInt, Usage: "每页条数，默认 20，范围 1～100"},
		},
		Safety:        contextReadSafety(),
		OutputRollout: output.RolloutUnifiedActive,
		Contract: corecmd.ContractDecl{
			Identity:    contract.ToolIdentitySpec{ProductID: "ec", Name: "faq_list", CanonicalPath: "ec.faq_list", CLIPath: path, PrimaryCLIPath: path},
			Description: title,
			Interface:   contextCompositeInterface("通过 10780 调用 " + contextFaqListTool + "，按 Dataset 空间 UUID 限定请求范围，身份由网关注入"),
			DryRun:      &contract.DryRunSpec{PreviewKind: contract.DryRunPreviewRequest},
			Parameters: []contract.ParamDecl{
				contextScopeParam(),
				{Name: "keyword", Property: "keyword", Description: "按问题关键词筛选"},
				{Name: "page", Property: "page", InterfaceType: "integer", Description: "页码，默认 1，正整数"},
				{Name: "page-size", Property: "pageSize", InterfaceType: "integer", Description: "每页条数，默认 20，范围 1～100"},
			},
			Selection: contract.SelectionSpec{
				AgentSummary: title,
				UseWhen:      []string{"查看知识空间内已有标准问答列表、按关键词搜索问答或取得 faqId"},
				AvoidWhen:    []string{"查询单条问答完整答案正文使用 ec faq get；自由检索文档正文使用 ec search"},
				Examples:     []string{example},
			},
			Result: contextResultSpec([]contract.ResultOutcome{contract.ResultOutcomeSuccess, contract.ResultOutcomeFailure}, map[string]any{
				"total":    contextLearningField("integer", "符合条件的标准问答总数"),
				"page":     contextLearningField("integer", "当前页码"),
				"pageSize": contextLearningField("integer", "每页条数"),
				"items":    map[string]any{"type": "array", "items": map[string]any{"type": "object"}, "description": "标准问答条目列表"},
				"summary":  contextLearningField("object", "空间标准问答学习摘要"),
				"traceId":  contextLearningField("string", "服务端跟踪标识"),
			}),
		},
		Validate: func(cmd *cobra.Command, args []string) error {
			if err := contextValidateFaqDatasetScope(cmd, args); err != nil {
				return err
			}
			if cmd.Flags().Changed("page") {
				page, _ := cmd.Flags().GetInt("page")
				if page < 1 {
					return apperrors.NewValidation("--page 须为正整数")
				}
			}
			if cmd.Flags().Changed("page-size") {
				size, _ := cmd.Flags().GetInt("page-size")
				if size < 1 || size > 100 {
					return apperrors.NewValidation("--page-size 须为 1～100 的整数")
				}
			}
			return nil
		},
		ResultInvoke: func(c *corecmd.Ctx, args map[string]any) (output.CommandResult, error) {
			reqPage := 1
			if c.Command().Flags().Changed("page") {
				reqPage, _ = c.Command().Flags().GetInt("page")
			} else {
				delete(args, "page")
			}
			reqPageSize := 20
			if c.Command().Flags().Changed("page-size") {
				reqPageSize, _ = c.Command().Flags().GetInt("page-size")
			} else {
				delete(args, "pageSize")
			}
			receipt, dry, err := runtime.invokeContextFaq(c, contextFaqListTool, args)
			if err != nil {
				return nil, err
			}
			if dry {
				return output.Success(receipt, output.WithDryRun()), nil
			}
			meta, err := contextFaqPageMeta(receipt, reqPage, reqPageSize)
			if err != nil {
				return nil, err
			}
			return output.Success(receipt, output.WithMeta(meta)), nil
		},
	})
}

func contextFaqPageMeta(receipt map[string]any, reqPage, reqPageSize int) (*output.Meta, error) {
	if reqPage < 1 || reqPageSize < 1 {
		return nil, contextFaqPaginationError(receipt, reqPage, reqPageSize, "标准问答列表请求分页参数无效")
	}
	var items []any
	if rawItems, exists := receipt["items"]; exists && rawItems != nil {
		parsed, ok := rawItems.([]any)
		if !ok {
			return nil, contextFaqPaginationError(receipt, reqPage, reqPageSize, "标准问答列表回执的 items 字段类型无效")
		}
		items = parsed
	}
	rawTotal, hasTotal := receipt["total"]
	if !hasTotal || rawTotal == nil {
		return nil, contextFaqPaginationError(receipt, reqPage, reqPageSize, "标准问答列表回执缺少有效的整数 total 字段")
	}
	total, okTotal := contextWikiAnyInt(rawTotal)
	if !okTotal || total < 0 {
		return nil, contextFaqPaginationError(receipt, reqPage, reqPageSize, "标准问答列表回执的 total 字段值非法")
	}
	page := reqPage
	if rawPage, exists := receipt["page"]; exists && rawPage != nil {
		gotPage, okPage := contextWikiAnyInt(rawPage)
		if !okPage || gotPage < 1 {
			return nil, contextFaqPaginationError(receipt, reqPage, reqPageSize, "标准问答列表回执的 page 字段值非法")
		}
		if gotPage != reqPage {
			return nil, contextFaqPaginationError(receipt, reqPage, reqPageSize, "标准问答列表回执的 page 与请求页码不一致")
		}
		page = gotPage
	}
	pageSize := reqPageSize
	if rawSize, exists := receipt["pageSize"]; exists && rawSize != nil {
		gotSize, okSize := contextWikiAnyInt(rawSize)
		if !okSize || gotSize < 1 {
			return nil, contextFaqPaginationError(receipt, reqPage, reqPageSize, "标准问答列表回执的 pageSize 字段值非法")
		}
		pageSize = gotSize
	}
	exhausted, nextToken := true, ""
	if total > 0 && int64(page) <= (int64(total)-1)/int64(pageSize) {
		nextPage := page + 1
		if nextPage <= reqPage || nextPage <= page {
			return nil, contextFaqPaginationError(receipt, reqPage, reqPageSize, "标准问答列表续页页码未严格前进")
		}
		exhausted = false
		nextToken = strconv.Itoa(nextPage)
	}
	return &output.Meta{
		Count: output.NewCount(len(items)),
		Pagination: &output.Pagination{
			EndpointExhausted: exhausted,
			NextToken:         nextToken,
			Items:             len(items),
			Pages:             1,
		},
	}, nil
}

func contextFaqPaginationError(receipt map[string]any, reqPage, reqPageSize int, message string) error {
	details := map[string]any{
		"mcp_tool":        contextFaqListTool,
		"requestPage":     reqPage,
		"requestPageSize": reqPageSize,
	}
	for _, key := range []string{"total", "page", "pageSize"} {
		if raw, exists := receipt[key]; exists {
			details[key] = raw
		}
	}
	if requestID := contextBusinessRequestID(receipt); requestID != "" {
		details["requestId"] = requestID
	}
	return apperrors.NewAPI(message,
		apperrors.WithReason("pagination_inconsistent"),
		apperrors.WithHint("保留原始响应并停止翻页；不要把当前页当作完整结果。"),
		apperrors.WithDetails(details),
		apperrors.WithTraceID(contextBusinessTraceID(receipt)))
}

func newContextFaqGetCommand(runtime *contextRuntime) *cobra.Command {
	const path = "ec faq get"
	title := "查询单条标准问答详情"
	example := "dws ec faq get --context-set <空间UUID> --faq-id <问答ID> --format json"
	return newContextLeaf(corecmd.Spec{
		Use:     "get",
		Short:   title,
		Long:    "按 faqId 回读指定 Dataset 知识空间内单条标准问答的完整问题、Markdown 答案与启停状态（ACTIVE / DISABLED）。",
		Example: "  " + example,
		Flags: []corecmd.FlagSpec{
			contextScopeFlag(),
			contextRequiredFlag("faq-id", "faqId", "标准问答条目 ID（来自 ec faq ls 或 ec faq create）"),
		},
		Safety:        contextReadSafety(),
		OutputRollout: output.RolloutUnifiedActive,
		Contract: corecmd.ContractDecl{
			Identity:    contract.ToolIdentitySpec{ProductID: "ec", Name: "faq_get", CanonicalPath: "ec.faq_get", CLIPath: path, PrimaryCLIPath: path},
			Description: title,
			Interface:   contextCompositeInterface("通过 10780 调用 " + contextFaqGetTool + "，按空间 UUID 与 faqId 查询详情"),
			DryRun:      &contract.DryRunSpec{PreviewKind: contract.DryRunPreviewRequest},
			Parameters: []contract.ParamDecl{
				contextScopeParam(),
				{Name: "faq-id", Property: "faqId", Required: contextBoolPtr(true), Description: "标准问答条目 ID"},
			},
			Selection: contract.SelectionSpec{
				AgentSummary: title,
				UseWhen:      []string{"按 faqId 核对标准问答完整问题、Markdown 答案或启停状态"},
				AvoidWhen:    []string{"浏览全部标准问答使用 ec faq ls"},
				Examples:     []string{example},
			},
			Result: contextResultSpec([]contract.ResultOutcome{contract.ResultOutcomeSuccess, contract.ResultOutcomeFailure}, map[string]any{
				"faqId":          contextLearningField("string", "标准问答 ID"),
				"question":       contextLearningField("string", "问题正文"),
				"answerMarkdown": contextLearningField("string", "Markdown 答案正文"),
				"status":         contextLearningField("string", "启停状态 ACTIVE 或 DISABLED"),
				"traceId":        contextLearningField("string", "服务端跟踪标识"),
			}),
		},
		Validate: contextValidateFaqDatasetScope,
		ResultInvoke: func(c *corecmd.Ctx, args map[string]any) (output.CommandResult, error) {
			receipt, dry, err := runtime.invokeContextFaq(c, contextFaqGetTool, args)
			if err != nil {
				return nil, err
			}
			if dry {
				return output.Success(receipt, output.WithDryRun()), nil
			}
			return output.Success(receipt), nil
		},
	})
}

func newContextFaqCreateCommand(runtime *contextRuntime) *cobra.Command {
	const path = "ec faq create"
	title := "在知识空间中新增单条标准问答"
	example := "dws ec faq create --context-set <空间UUID> --question '报销流程是什么？' --answer '提交差旅报销单并经主管审批。' --format json"
	return newContextLeaf(corecmd.Spec{
		Use:     "create",
		Short:   title,
		Long:    "在指定 Dataset 知识空间中新增一条标准问答（问题与 Markdown 答案），需要空间 KNOWLEDGE_ADD 权限。支持用 --answer 直接传正文或用 --answer-file 读取本地 UTF-8 Markdown 文件。返回新 faqId 后可用 ec faq get 回读核验。批量新增多条请使用 ec faq import-preview。",
		Example: "  " + example + "\n  dws ec faq create --context-set <空间UUID> --question '报销流程是什么？' --answer-file ./answer.md --format json",
		Flags: []corecmd.FlagSpec{
			contextScopeFlag(),
			contextRequiredFlag("question", "question", "标准问答问题正文"),
			{Name: "answer", Bind: "answerMarkdown", OmitEmpty: true, Usage: "标准问答 Markdown 答案正文（与 --answer-file 互斥）"},
			{Name: "answer-file", Bind: "answerFile", OmitEmpty: true, Trim: true, Usage: "本地 UTF-8 Markdown 答案文件路径，最大 8 MiB（与 --answer 互斥）"},
		},
		Constraints: []corecmd.Constraint{
			{Kind: corecmd.MutuallyExclusive, Flags: []string{"answer", "answer-file"}},
			{Kind: corecmd.AtLeastOne, Flags: []string{"answer", "answer-file"}},
		},
		Safety:        contract.SafetySpec{Effect: "write", Risk: "medium", Confirmation: "user_required", Idempotency: "non_idempotent"},
		OutputRollout: output.RolloutUnifiedActive,
		Contract: corecmd.ContractDecl{
			Identity:    contract.ToolIdentitySpec{ProductID: "ec", Name: "faq_create", CanonicalPath: "ec.faq_create", CLIPath: path, PrimaryCLIPath: path},
			Description: title,
			Interface:   contextCompositeInterface("通过 10780 调用 " + contextFaqCreateTool + "，在 Dataset 空间新增单条标准问答"),
			DryRun:      &contract.DryRunSpec{PreviewKind: contract.DryRunPreviewRequest},
			Parameters: []contract.ParamDecl{
				contextScopeParam(),
				{Name: "question", Property: "question", Required: contextBoolPtr(true), Description: "标准问答问题正文"},
				{Name: "answer", Property: "answerMarkdown", Description: "标准问答 Markdown 答案正文（与 --answer-file 互斥）"},
				{Name: "answer-file", Property: "answerFile", Description: "本地 UTF-8 Markdown 答案文件路径（与 --answer 互斥）"},
			},
			Selection: contract.SelectionSpec{
				AgentSummary: title,
				UseWhen:      []string{"向指定 Dataset 知识空间添加单条标准问答"},
				AvoidWhen:    []string{"修改已有问答使用 ec faq update；批量导入 CSV 使用 ec faq import-preview"},
				Examples:     []string{example},
			},
			Result: contextResultSpec([]contract.ResultOutcome{contract.ResultOutcomeSuccess, contract.ResultOutcomeFailure}, map[string]any{
				"faqId":           contextLearningField("string", "新建的标准问答 ID"),
				"contextSetId":    contextLearningField("string", "目标知识空间 UUID"),
				"readbackCommand": contextLearningField("string", "回读新建问答详情的命令"),
				"traceId":         contextLearningField("string", "服务端跟踪标识"),
			}),
		},
		Validate: contextValidateFaqAnswerArgs,
		ResultInvoke: func(c *corecmd.Ctx, args map[string]any) (output.CommandResult, error) {
			return invokeContextFaqWrite(c, runtime, contextFaqCreateTool, args)
		},
	})
}

func newContextFaqUpdateCommand(runtime *contextRuntime) *cobra.Command {
	const path = "ec faq update"
	title := "修改知识空间中已有标准问答"
	example := "dws ec faq update --context-set <空间UUID> --faq-id <问答ID> --question '更新后的问题' --answer '更新后的答案' --format json"
	return newContextLeaf(corecmd.Spec{
		Use:     "update",
		Short:   title,
		Long:    "修改指定 Dataset 知识空间中已有标准问答的问题和完整 Markdown 答案（全量覆盖），需要空间 KNOWLEDGE_MANAGE 权限。修改前建议先用 ec faq get 核对原内容，修改后用 readbackCommand 回读确认。",
		Example: "  " + example + "\n  dws ec faq update --context-set <空间UUID> --faq-id <问答ID> --question '更新后的问题' --answer-file ./answer.md --format json",
		Flags: []corecmd.FlagSpec{
			contextScopeFlag(),
			contextRequiredFlag("faq-id", "faqId", "待修改的标准问答 ID"),
			contextRequiredFlag("question", "question", "修改后的完整问题正文"),
			{Name: "answer", Bind: "answerMarkdown", OmitEmpty: true, Usage: "修改后的完整 Markdown 答案正文（与 --answer-file 互斥）"},
			{Name: "answer-file", Bind: "answerFile", OmitEmpty: true, Trim: true, Usage: "本地 UTF-8 Markdown 答案文件路径，最大 8 MiB（与 --answer 互斥）"},
		},
		Constraints: []corecmd.Constraint{
			{Kind: corecmd.MutuallyExclusive, Flags: []string{"answer", "answer-file"}},
			{Kind: corecmd.AtLeastOne, Flags: []string{"answer", "answer-file"}},
		},
		Safety:        contract.SafetySpec{Effect: "write", Risk: "medium", Confirmation: "user_required", Idempotency: "idempotent"},
		OutputRollout: output.RolloutUnifiedActive,
		Contract: corecmd.ContractDecl{
			Identity:    contract.ToolIdentitySpec{ProductID: "ec", Name: "faq_update", CanonicalPath: "ec.faq_update", CLIPath: path, PrimaryCLIPath: path},
			Description: title,
			Interface:   contextCompositeInterface("通过 10780 调用 " + contextFaqUpdateTool + "，更新 Dataset 空间已有标准问答"),
			DryRun:      &contract.DryRunSpec{PreviewKind: contract.DryRunPreviewRequest},
			Parameters: []contract.ParamDecl{
				contextScopeParam(),
				{Name: "faq-id", Property: "faqId", Required: contextBoolPtr(true), Description: "待修改的标准问答 ID"},
				{Name: "question", Property: "question", Required: contextBoolPtr(true), Description: "修改后的完整问题正文"},
				{Name: "answer", Property: "answerMarkdown", Description: "修改后的完整 Markdown 答案正文（与 --answer-file 互斥）"},
				{Name: "answer-file", Property: "answerFile", Description: "本地 UTF-8 Markdown 答案文件路径（与 --answer 互斥）"},
			},
			Selection: contract.SelectionSpec{
				AgentSummary: title,
				UseWhen:      []string{"修改已有标准问答的问题或答案正文"},
				AvoidWhen:    []string{"仅启停标准问答使用 ec faq enable/disable；新增使用 ec faq create"},
				Examples:     []string{example},
			},
			Result: contextResultSpec([]contract.ResultOutcome{contract.ResultOutcomeSuccess, contract.ResultOutcomeFailure}, map[string]any{
				"faqId":           contextLearningField("string", "修改后的标准问答 ID"),
				"readbackCommand": contextLearningField("string", "回读修改后详情的命令"),
				"traceId":         contextLearningField("string", "服务端跟踪标识"),
			}),
		},
		Validate: contextValidateFaqAnswerArgs,
		ResultInvoke: func(c *corecmd.Ctx, args map[string]any) (output.CommandResult, error) {
			return invokeContextFaqWrite(c, runtime, contextFaqUpdateTool, args)
		},
	})
}

func contextValidateFaqAnswerArgs(cmd *cobra.Command, args []string) error {
	if err := contextValidateFaqDatasetScope(cmd, args); err != nil {
		return err
	}
	if cmd.Flags().Changed("answer") {
		answer, _ := cmd.Flags().GetString("answer")
		if strings.TrimSpace(answer) == "" {
			return apperrors.NewValidation("--answer 不能为空白文本", apperrors.WithReason("context_faq_content_empty"))
		}
		if len(answer) > contextFaqMaxBytes {
			return apperrors.NewValidation("--answer 内容不能超过 8 MiB", apperrors.WithReason("context_faq_content_too_large"))
		}
	}
	if cmd.Flags().Changed("answer-file") {
		path, _ := cmd.Flags().GetString("answer-file")
		if _, err := contextReadFaqUTF8File(strings.TrimSpace(path), "answer-file", "答案"); err != nil {
			return err
		}
	}
	return nil
}

func invokeContextFaqWrite(c *corecmd.Ctx, runtime *contextRuntime, tool string, args map[string]any) (output.CommandResult, error) {
	if path := stringMapValue(args, "answerFile"); path != "" {
		text, err := contextReadFaqUTF8File(path, "answer-file", "答案")
		if err != nil {
			return nil, err
		}
		args["answerMarkdown"] = text
		delete(args, "answerFile")
	}
	receipt, dry, err := runtime.invokeContextFaq(c, tool, args)
	if err != nil {
		return nil, err
	}
	if dry {
		return output.Success(receipt, output.WithDryRun()), nil
	}
	spaceID := stringMapValue(args, "contextSetId")
	faqID := firstNonEmpty(stringMapValue(receipt, "faqId"), stringMapValue(args, "faqId"))
	if contextRecoverySafeID(spaceID) && contextRecoverySafeID(faqID) {
		receipt["readbackCommand"] = "dws ec faq get --context-set " + spaceID + " --faq-id " + faqID + " --format json"
	}
	return output.Success(receipt), nil
}

func newContextFaqBatchToggleCommand(runtime *contextRuntime, enable bool) *cobra.Command {
	use, name, tool := "disable", "faq_disable", contextFaqDisableTool
	title := "批量停用知识空间的标准问答"
	actionVerb := "停用"
	targetStatus := "DISABLED"
	if enable {
		use, name, tool = "enable", "faq_enable", contextFaqEnableTool
		title = "批量启用知识空间的标准问答"
		actionVerb = "启用"
		targetStatus = "ACTIVE"
	}
	path := "ec faq " + use
	example := "dws " + path + " --context-set <空间UUID> --faq-ids <问答ID1>,<问答ID2> --format json"
	return newContextLeaf(corecmd.Spec{
		Use:     use,
		Short:   title,
		Long:    fmt.Sprintf("批量%s指定 Dataset 知识空间内的标准问答条目（每次 1～100 个互异 faqId），需要空间 KNOWLEDGE_MANAGE 权限。接口逐项返回成功与失败明细，存在部分失败时 CLI 返回 partial 结果，请勿把外层成功等同于全部成功。操作后可用 ec faq get 核对 status=%s。", actionVerb, targetStatus),
		Example: "  " + example,
		Flags: []corecmd.FlagSpec{
			contextScopeFlag(),
			{Name: "faq-ids", Bind: "faqIds", Kind: corecmd.KindStringSlice, Required: true, MarkRequired: true, Usage: fmt.Sprintf("待%s的标准问答 ID 列表（可重复或逗号分隔，1～100 个非空互异字符串）", actionVerb)},
		},
		Safety:        contract.SafetySpec{Effect: "write", Risk: "medium", Confirmation: "user_required", Idempotency: "idempotent"},
		OutputRollout: output.RolloutUnifiedActive,
		Contract: corecmd.ContractDecl{
			Identity:    contract.ToolIdentitySpec{ProductID: "ec", Name: name, CanonicalPath: "ec." + name, CLIPath: path, PrimaryCLIPath: path},
			Description: title,
			Interface:   contextCompositeInterface("通过 10780 调用 " + tool + "，按条目级批量" + actionVerb + "标准问答"),
			DryRun:      &contract.DryRunSpec{PreviewKind: contract.DryRunPreviewRequest},
			Parameters: []contract.ParamDecl{
				contextScopeParam(),
				{Name: "faq-ids", Property: "faqIds", InterfaceType: "array", Required: contextBoolPtr(true), Description: fmt.Sprintf("待%s的标准问答 ID 列表，1～100 个非空互异字符串", actionVerb)},
			},
			Selection: contract.SelectionSpec{
				AgentSummary: title,
				UseWhen:      []string{fmt.Sprintf("%s指定 Dataset 知识空间内一条或多条标准问答", actionVerb)},
				AvoidWhen:    []string{"修改问答内容使用 ec faq update"},
				Examples:     []string{example},
			},
			Result: contextResultSpec([]contract.ResultOutcome{contract.ResultOutcomeSuccess, contract.ResultOutcomePartialFailure, contract.ResultOutcomeFailure}, map[string]any{
				"results": map[string]any{"type": "array", "items": map[string]any{"type": "object"}, "description": "全部成功时的逐项执行结果（faqId、success、errorCode）"},
				"total":   contextLearningField("integer", "部分失败（partial_failure）时的请求条目总数"),
				"succeeded": map[string]any{
					"type":        "array",
					"description": "部分失败（partial_failure）时已确认成功的条目列表",
					"items": map[string]any{
						"type":                 "object",
						"additionalProperties": true,
						"properties": map[string]any{
							"faqId":   contextLearningField("string", "已确认成功的标准问答 ID"),
							"success": contextLearningField("boolean", "该条目执行成功标志（true）"),
						},
					},
				},
				"failed": map[string]any{
					"type":        "array",
					"description": "部分失败（partial_failure）时明确失败的条目列表（含 id、error）",
					"items": map[string]any{
						"type":                 "object",
						"additionalProperties": true,
						"properties": map[string]any{
							"id":    contextLearningField("string", "明确失败的标准问答 ID"),
							"error": contextLearningField("object", "结构化失败信息"),
						},
					},
				},
				"unknown": map[string]any{
					"type":        "array",
					"description": "部分失败（partial_failure）时回执缺失未确认的请求 faqId 列表（含 id、reason）",
					"items": map[string]any{
						"type":                 "object",
						"additionalProperties": true,
						"properties": map[string]any{
							"id":     contextLearningField("string", "回执缺失未确认的标准问答 ID"),
							"reason": contextLearningField("string", "未确认原因与回读建议"),
						},
					},
				},
				"readbackCommand": contextLearningField("string", "回读条目状态的命令"),
				"traceId":         contextLearningField("string", "服务端跟踪标识"),
			}),
		},
		Validate: func(cmd *cobra.Command, args []string) error {
			if err := contextValidateFaqDatasetScope(cmd, args); err != nil {
				return err
			}
			ids, _ := cmd.Flags().GetStringSlice("faq-ids")
			_, err := contextFaqCanonicalIDs(ids)
			return err
		},
		ResultInvoke: func(c *corecmd.Ctx, args map[string]any) (output.CommandResult, error) {
			rawIDs, _ := args["faqIds"].([]string)
			ids, err := contextFaqCanonicalIDs(rawIDs)
			if err != nil {
				return nil, err
			}
			args["faqIds"] = ids
			receipt, dry, err := runtime.invokeContextFaq(c, tool, args)
			if err != nil {
				return nil, err
			}
			if dry {
				return output.Success(receipt, output.WithDryRun()), nil
			}
			return contextFaqBatchToggleResult(stringMapValue(args, "contextSetId"), actionVerb, ids, receipt)
		},
	})
}

func contextFaqBatchToggleResult(spaceID, actionVerb string, requestedIDs []string, receipt map[string]any) (output.CommandResult, error) {
	rawResults, ok := receipt["results"].([]any)
	if !ok || len(rawResults) == 0 {
		return nil, apperrors.NewAPI("标准问答批量"+actionVerb+"回执缺少逐项结果 results",
			apperrors.WithReason("context_output_contract_missing"),
			apperrors.WithDetails(receipt),
			apperrors.WithTraceID(contextBusinessTraceID(receipt)))
	}
	requested := make(map[string]bool, len(requestedIDs))
	for _, id := range requestedIDs {
		requested[id] = true
	}
	byID := make(map[string]map[string]any, len(rawResults))
	for _, entry := range rawResults {
		item, ok := entry.(map[string]any)
		if !ok {
			return nil, apperrors.NewAPI("标准问答批量"+actionVerb+"回执包含格式无效的结果项",
				apperrors.WithReason("context_output_contract_missing"),
				apperrors.WithDetails(receipt),
				apperrors.WithTraceID(contextBusinessTraceID(receipt)))
		}
		faqID := strings.TrimSpace(stringMapValue(item, "faqId"))
		if faqID == "" || !requested[faqID] {
			return nil, apperrors.NewAPI("标准问答批量"+actionVerb+"回执包含空或未请求的 faqId",
				apperrors.WithReason("context_output_contract_missing"),
				apperrors.WithDetails(receipt),
				apperrors.WithTraceID(contextBusinessTraceID(receipt)))
		}
		if _, dup := byID[faqID]; dup {
			return nil, apperrors.NewAPI("标准问答批量"+actionVerb+"回执包含重复的 faqId",
				apperrors.WithReason("context_output_contract_missing"),
				apperrors.WithDetails(receipt),
				apperrors.WithTraceID(contextBusinessTraceID(receipt)))
		}
		byID[faqID] = item
	}
	var succeeded []any
	var failed []output.PartialFailedEntry
	var unknown []output.PartialUnknownEntry
	var missingIDs []string
	for _, id := range requestedIDs {
		item, found := byID[id]
		if !found {
			missingIDs = append(missingIDs, id)
			unknown = append(unknown, output.PartialUnknownEntry{
				ID:     id,
				Reason: "服务端回执未返回该 faqId 的处理结果，请先用 ec faq ls 回读确认",
			})
			continue
		}
		if okFlag, _ := item["success"].(bool); okFlag {
			succeeded = append(succeeded, item)
		} else {
			code := firstNonEmpty(stringMapValue(item, "errorCode"), "FAQ_ACTION_FAILED")
			itemErr := apperrors.NewAPI(firstNonEmpty(stringMapValue(item, "errorMsg"), code),
				apperrors.WithReason("context_faq_item_failed"),
				apperrors.WithServerDiag(apperrors.ServerDiagnostics{
					ServerErrorCode: code,
					TraceID:         contextBusinessTraceID(receipt),
				}))
			failed = append(failed, output.PartialFailedEntry{
				ID:    id,
				Error: errorInfoFromExecutionError(itemErr),
			})
		}
	}
	if len(failed) == 0 && len(unknown) == 0 {
		if len(succeeded) == 1 {
			if single, ok := succeeded[0].(map[string]any); ok {
				faqID := stringMapValue(single, "faqId")
				if contextRecoverySafeID(spaceID) && contextRecoverySafeID(faqID) {
					receipt["readbackCommand"] = "dws ec faq get --context-set " + spaceID + " --faq-id " + faqID + " --format json"
				}
			}
		}
		return output.Success(receipt), nil
	}
	if len(succeeded) == 0 {
		if len(unknown) > 0 {
			details := map[string]any{
				"receipt":           receipt,
				"unconfirmedFaqIds": missingIDs,
				"failedCount":       len(failed),
			}
			return nil, apperrors.NewAPI("标准问答批量"+actionVerb+"未确认任何成功项，部分请求 ID 缺失回执",
				apperrors.WithReason("context_faq_batch_unconfirmed"),
				apperrors.WithDetails(details),
				apperrors.WithTraceID(contextBusinessTraceID(receipt)),
				apperrors.WithHint("服务端回执遗漏了部分请求的 faqId 且无已确认成功项，请先用 ec faq ls 回读确认实际状态后再决定是否重试。"))
		}
		return nil, apperrors.NewAPI("标准问答批量"+actionVerb+"全部失败",
			apperrors.WithReason("context_faq_batch_failed"),
			apperrors.WithDetails(receipt),
			apperrors.WithTraceID(contextBusinessTraceID(receipt)),
			apperrors.WithHint("请核对 results 中每条 faqId 的 errorCode，确认条目存在且具备 KNOWLEDGE_MANAGE 权限。"))
	}
	partial, err := output.NewPartialData(len(requestedIDs), succeeded, failed, unknown)
	if err != nil {
		return nil, err
	}
	return output.Partial(partial), nil
}

func newContextFaqImportPreviewCommand(runtime *contextRuntime) *cobra.Command {
	const path = "ec faq import-preview"
	title := "预览批量导入标准问答（UTF-8 CSV）"
	example := "dws ec faq import-preview --context-set <空间UUID> --file ./faqs.csv --format json"
	return newContextLeaf(corecmd.Spec{
		Use:     "import-preview",
		Short:   title,
		Long:    "预检待批量导入的 UTF-8 CSV 标准问答文件（首行表头须为“问题,答案”，数据行从第 2 行开始，最多 500 行、8 MiB），需要空间 KNOWLEDGE_ADD 权限。只读预检不写入数据，返回 validCount、errorCount、逐行诊断 rows[] 与 30 分钟内有效的 previewToken。确认有效行数大于 0 后，经用户确认再执行 ec faq import-commit。",
		Example: "  " + example + "\n  dws ec faq import-preview --context-set <空间UUID> --csv '问题,答案\n示例问题,示例答案' --format json",
		Flags: []corecmd.FlagSpec{
			contextScopeFlag(),
			{Name: "file", Bind: "csvFile", OmitEmpty: true, Trim: true, Usage: "本地 UTF-8 CSV 文件路径，首行为“问题,答案”，最大 8 MiB（与 --csv 互斥）"},
			{Name: "csv", Bind: "csvText", OmitEmpty: true, Usage: "内联 UTF-8 CSV 文本，首行为“问题,答案”，最大 8 MiB（与 --file 互斥）"},
		},
		Constraints: []corecmd.Constraint{
			{Kind: corecmd.MutuallyExclusive, Flags: []string{"file", "csv"}},
			{Kind: corecmd.AtLeastOne, Flags: []string{"file", "csv"}},
		},
		Safety:        contextReadSafety(),
		OutputRollout: output.RolloutUnifiedActive,
		Contract: corecmd.ContractDecl{
			Identity:    contract.ToolIdentitySpec{ProductID: "ec", Name: "faq_import_preview", CanonicalPath: "ec.faq_import_preview", CLIPath: path, PrimaryCLIPath: path},
			Description: title,
			Interface:   contextCompositeInterface("通过 10780 调用 " + contextFaqImportPreviewTool + "，只读预检 CSV 并签发 previewToken"),
			DryRun:      &contract.DryRunSpec{PreviewKind: contract.DryRunPreviewRequest},
			Parameters: []contract.ParamDecl{
				contextScopeParam(),
				{Name: "file", Property: "csvFile", Description: "本地 UTF-8 CSV 文件路径（与 --csv 互斥）"},
				{Name: "csv", Property: "csvText", Description: "内联 UTF-8 CSV 文本（与 --file 互斥）"},
			},
			Selection: contract.SelectionSpec{
				AgentSummary: title,
				UseWhen:      []string{"批量导入标准问答前，校验 UTF-8 CSV 有效行与错误行并取得 previewToken"},
				AvoidWhen:    []string{"单条新增问答使用 ec faq create；已有 previewToken 提交导入使用 ec faq import-commit"},
				Examples:     []string{example},
			},
			Result: contextResultSpecWithSensitivePaths([]contract.ResultOutcome{contract.ResultOutcomeSuccess, contract.ResultOutcomeFailure}, map[string]any{
				"previewToken": contextLearningField("string", "同员工同空间 30 分钟有效的预览令牌（请勿在工单/日志粘贴明文）"),
				"validCount":   contextLearningField("integer", "通过校验的有效行数"),
				"errorCount":   contextLearningField("integer", "存在错误或重复被排除的行数"),
				"rows":         map[string]any{"type": "array", "items": map[string]any{"type": "object"}, "description": "逐行预检结果（rowNo、question、error）"},
				"nextCommand":  contextLearningField("string", "确认后提交导入的命令模板"),
				"traceId":      contextLearningField("string", "服务端跟踪标识"),
			}, "previewToken"),
		},
		Validate: func(cmd *cobra.Command, args []string) error {
			if err := contextValidateFaqDatasetScope(cmd, args); err != nil {
				return err
			}
			if cmd.Flags().Changed("csv") {
				csvText, _ := cmd.Flags().GetString("csv")
				if strings.TrimSpace(csvText) == "" {
					return apperrors.NewValidation("--csv 不能为空白文本", apperrors.WithReason("context_faq_content_empty"))
				}
				if len(csvText) > contextFaqMaxBytes {
					return apperrors.NewValidation("--csv 文本不能超过 8 MiB", apperrors.WithReason("context_faq_content_too_large"))
				}
			}
			if cmd.Flags().Changed("file") {
				path, _ := cmd.Flags().GetString("file")
				if _, err := contextReadFaqUTF8File(strings.TrimSpace(path), "file", "CSV"); err != nil {
					return err
				}
			}
			return nil
		},
		ResultInvoke: func(c *corecmd.Ctx, args map[string]any) (output.CommandResult, error) {
			if path := stringMapValue(args, "csvFile"); path != "" {
				csvText, err := contextReadFaqUTF8File(path, "file", "CSV")
				if err != nil {
					return nil, err
				}
				args["csvText"] = csvText
				delete(args, "csvFile")
			}
			receipt, dry, err := runtime.invokeContextFaq(c, contextFaqImportPreviewTool, args)
			if err != nil {
				return nil, err
			}
			if dry {
				return output.Success(receipt, output.WithDryRun()), nil
			}
			spaceID := stringMapValue(args, "contextSetId")
			if validCount, _ := contextGeneration(receipt["validCount"]); validCount > 0 && contextRecoverySafeID(spaceID) {
				receipt["nextCommand"] = "dws ec faq import-commit --context-set " + spaceID + " --preview-token <previewToken> --format json"
			}
			return output.Success(receipt), nil
		},
	})
}

func newContextFaqImportActionCommand(runtime *contextRuntime, statusOnly bool) *cobra.Command {
	use, name, tool := "import-commit", "faq_import_commit", contextFaqImportCommitTool
	title := "提交批量导入标准问答"
	long := "使用同员工同空间下 ec faq import-preview 返回的 previewToken 提交批量导入（仅写入有效行），需要空间 KNOWLEDGE_ADD 权限。若回执 status=PROCESSING，acceptedCount 仅表示受理数，请用同一 previewToken 执行 ec faq import-status 轮询至 COMPLETED 后再核对 createdCount 与列表。"
	safety := contract.SafetySpec{Effect: "write", Risk: "medium", Confirmation: "user_required", Idempotency: "idempotent"}
	avoid := "尚未预检 CSV 时先用 ec faq import-preview；已提交需查进度时用 ec faq import-status"
	if statusOnly {
		use, name, tool = "import-status", "faq_import_status", contextFaqImportStatusTool
		title = "查询标准问答批量导入状态与终态明细"
		long = "按同一空间 UUID 与 previewToken 查询批量导入进度与终态。PROCESSING 表示处理中；COMPLETED 返回 createdCount、createdRows、duplicateRows 与 failedRows，完成后用 ec faq ls 回读确认；UNKNOWN 时请先回读列表避免重复导入。"
		safety = contextReadSafety()
		avoid = "尚未提交导入时先用 ec faq import-commit"
	}
	path := "ec faq " + use
	example := "dws " + path + " --context-set <空间UUID> --preview-token <previewToken> --format json"
	return newContextLeaf(corecmd.Spec{
		Use:     use,
		Short:   title,
		Long:    long,
		Example: "  " + example,
		Flags: []corecmd.FlagSpec{
			contextScopeFlag(),
			contextRequiredFlag("preview-token", "previewToken", "同员工同空间下 import-preview 返回的预览令牌（30 分钟有效）"),
		},
		Safety:        safety,
		OutputRollout: output.RolloutUnifiedActive,
		Contract: corecmd.ContractDecl{
			Identity:    contract.ToolIdentitySpec{ProductID: "ec", Name: name, CanonicalPath: "ec." + name, CLIPath: path, PrimaryCLIPath: path},
			Description: title,
			Interface:   contextCompositeInterface("通过 10780 调用 " + tool + "，按同一空间与 previewToken 处理批量导入"),
			DryRun:      &contract.DryRunSpec{PreviewKind: contract.DryRunPreviewRequest},
			Parameters: []contract.ParamDecl{
				contextScopeParam(),
				{Name: "preview-token", Property: "previewToken", Required: contextBoolPtr(true), Description: "同员工同空间下 import-preview 返回的预览令牌"},
			},
			Selection: contract.SelectionSpec{
				AgentSummary: title,
				UseWhen:      []string{title},
				AvoidWhen:    []string{avoid},
				Examples:     []string{example},
			},
			Result: contextResultSpec([]contract.ResultOutcome{contract.ResultOutcomeSuccess, contract.ResultOutcomePending, contract.ResultOutcomeFailure}, map[string]any{
				"status":          contextLearningField("string", "导入状态 PROCESSING、COMPLETED、FAILED 或 UNKNOWN"),
				"acceptedCount":   contextLearningField("integer", "PROCESSING 态受理行数（非已写入数）"),
				"createdCount":    contextLearningField("integer", "COMPLETED 态实际新增行数"),
				"createdRows":     map[string]any{"type": "array", "items": map[string]any{"type": "integer"}, "description": "成功新增的 CSV 行号"},
				"duplicateRows":   map[string]any{"type": "array", "items": map[string]any{"type": "integer"}, "description": "重复跳过的 CSV 行号"},
				"failedRows":      map[string]any{"type": "array", "items": map[string]any{"type": "object"}, "description": "失败行明细"},
				"unconfirmedRows": map[string]any{"type": "array", "items": map[string]any{"type": "integer"}, "description": "UNKNOWN 态未确认行号"},
				"readbackCommand": contextLearningField("string", "完成后回读标准问答列表的命令"),
				"traceId":         contextLearningField("string", "服务端跟踪标识"),
			}),
		},
		Validate: contextValidateFaqDatasetScope,
		ResultInvoke: func(c *corecmd.Ctx, args map[string]any) (output.CommandResult, error) {
			receipt, dry, err := runtime.invokeContextFaq(c, tool, args)
			if err != nil {
				return nil, err
			}
			if dry {
				return output.Success(receipt, output.WithDryRun()), nil
			}
			return contextFaqImportReceiptResult(stringMapValue(args, "contextSetId"), receipt)
		},
	})
}

func contextFaqImportReceiptResult(spaceID string, receipt map[string]any) (output.CommandResult, error) {
	status := stringMapValue(receipt, "status")
	safeSpace := contextRecoverySafeID(spaceID)
	statusCmd := "dws ec faq import-status --help"
	listCmd := "dws ec faq ls --help"
	if safeSpace {
		statusCmd = "dws ec faq import-status --context-set " + spaceID + " --preview-token <previewToken> --format json"
		listCmd = "dws ec faq ls --context-set " + spaceID + " --format json"
	}
	switch status {
	case "COMPLETED":
		if safeSpace {
			receipt["readbackCommand"] = listCmd
		}
		return output.Success(receipt), nil
	case "PROCESSING":
		return output.Pending(receipt, &output.OperationInfo{
			ID:          "faq-import",
			State:       "PROCESSING",
			NextCommand: statusCmd,
		}), nil
	case "FAILED":
		code := stringMapValue(receipt, "errorCode")
		return nil, apperrors.NewAPI("标准问答批量导入失败",
			apperrors.WithReason("context_faq_import_failed"),
			apperrors.WithDetails(receipt),
			apperrors.WithServerDiag(apperrors.ServerDiagnostics{
				TraceID:         contextBusinessTraceID(receipt),
				ServerErrorCode: code,
			}),
			apperrors.WithHint("请核对 failedRows 与 errorCode，修正 CSV 后重新执行 ec faq import-preview。"),
			apperrors.WithActions(listCmd))
	case "UNKNOWN":
		return nil, apperrors.NewAPI("标准问答批量导入终态未确认",
			apperrors.WithReason("context_faq_import_unknown"),
			apperrors.WithDetails(receipt),
			apperrors.WithServerDiag(apperrors.ServerDiagnostics{
				TraceID:         contextBusinessTraceID(receipt),
				ServerErrorCode: firstNonEmpty(stringMapValue(receipt, "errorCode"), "IMPORT_RESULT_UNKNOWN"),
			}),
			apperrors.WithHint("请先核对 unconfirmedRows 并回读空间问答列表，切勿直接重复提交导入。"),
			apperrors.WithActions(statusCmd, listCmd))
	default:
		return nil, apperrors.NewAPI("标准问答批量导入回执缺少有效状态",
			apperrors.WithReason("context_output_contract_missing"),
			apperrors.WithDetails(receipt),
			apperrors.WithTraceID(contextBusinessTraceID(receipt)))
	}
}
