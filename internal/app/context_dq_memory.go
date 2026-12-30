// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package app

import (
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd/contract"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
	"github.com/spf13/cobra"
)

const (
	contextDQMemoryListTool = "list_memories"
	contextDQMemoryGetTool  = "get_memory"
)

var (
	contextDQMemoryKinds    = []string{"practice", "preference", "fact"}
	contextDQMemoryStatuses = []string{"active", "expired", "forgotten", "superseded", "all"}
	contextDQMemoryModes    = []string{"full", "brief"}
)

func newContextDQMemoryListCommand(runtime *contextRuntime) *cobra.Command {
	const path = "ec dq memory ls"
	title := "按条件分页查询个人业务记忆条目"
	example := "dws ec dq memory ls --kind preference --status active --limit 20 --format json"
	return newContextLeaf(corecmd.Spec{
		Use:   "ls",
		Short: title,
		Long: "按类别、状态、关联人或关键词分页查询本人的云端个人业务记忆（工作做法 practice、偏好约定 preference、长期事实 fact）。\n" +
			"注意：本命令查询个人业务记忆（MCP 11137），与初始化 Agent 本地记忆文件的 dws ec memory link 不同。\n" +
			"常规起草或快速了解背景优先用 dws ec dq memory get；检索特定记忆或查看失效/历史记忆用本命令。hasMore=true 时传 --cursor <data.nextCursor> 翻页。",
		Example: "  " + example + "\n  dws ec dq memory ls --query '周报' --status all --format json",
		Flags: []corecmd.FlagSpec{
			{Name: "kind", Bind: "kind", OmitEmpty: true, Trim: true, Enum: contextDQMemoryKinds, Usage: "记忆类别（practice|preference|fact，省略查全部）"},
			{Name: "status", Bind: "status", OmitEmpty: true, Trim: true, Enum: contextDQMemoryStatuses, Usage: "记忆状态（active|expired|forgotten|superseded|all，默认 active）"},
			{Name: "subject-person-id", Bind: "subjectPersonId", OmitEmpty: true, Trim: true, Usage: "按关联人 ccPersonId 筛选（勿传姓名，按姓名搜请用 --query）"},
			{Name: "query", Bind: "q", OmitEmpty: true, Trim: true, Usage: "关键词（在记忆正文与关联对象名称中模糊搜索）"},
			{Name: "limit", Bind: "limit", Kind: corecmd.KindInt, Usage: "每页条数，1～100（默认 50）"},
			{Name: "cursor", Bind: "cursor", OmitEmpty: true, Trim: true, Usage: "翻页游标（原样传入上一页的 data.nextCursor）"},
		},
		Safety:        contextReadSafety(),
		OutputRollout: output.RolloutUnifiedActive,
		Contract: corecmd.ContractDecl{
			Identity:    contract.ToolIdentitySpec{ProductID: "ec", Name: "dq_memory_list", CanonicalPath: "ec.dq_memory_list", CLIPath: path, PrimaryCLIPath: path},
			Description: title,
			Interface:   contextCompositeInterface("通过 11137 调用 " + contextDQMemoryListTool + "，分页检索个人业务记忆"),
			DryRun:      &contract.DryRunSpec{PreviewKind: contract.DryRunPreviewRequest},
			Parameters: []contract.ParamDecl{
				{Name: "kind", Property: "kind", Description: "记忆类别（practice|preference|fact）"},
				{Name: "status", Property: "status", Description: "记忆状态（active|expired|forgotten|superseded|all）"},
				{Name: "subject-person-id", Property: "subjectPersonId", Description: "关联人员 ccPersonId"},
				{Name: "query", Property: "q", Description: "关键词搜索"},
				{Name: "limit", Property: "limit", InterfaceType: "integer", Description: "每页条数，1～100"},
				{Name: "cursor", Property: "cursor", Description: "翻页游标"},
			},
			Selection: contract.SelectionSpec{
				AgentSummary: title,
				UseWhen:      []string{"按关键词、类别、人员或状态检索本人的个人业务记忆，或查看已过期/被替换的历史记忆"},
				AvoidWhen:    []string{"快速读取当前生效记忆摘要用 dws ec dq memory get；初始化或检查 Agent 本地 EC 记忆文件用 dws ec memory link"},
				Examples:     []string{example},
			},
			Pagination: &contract.PaginationSpec{Kind: contract.PaginationKindCursor, CursorParameter: "cursor", MetaPath: contract.PaginationMetaPath, EndpointExhaustedPath: contract.PaginationExhaustedPath, NextTokenPath: contract.PaginationNextTokenPath},
			Result:     contextResultSpec([]contract.ResultOutcome{contract.ResultOutcomeSuccess, contract.ResultOutcomeFailure}, contextDQCommonResultFields(nil)),
		},
		Validate: func(cmd *cobra.Command, _ []string) error {
			if cmd.Flags().Changed("limit") {
				limit, _ := cmd.Flags().GetInt("limit")
				if limit < 1 || limit > 100 {
					return apperrors.NewValidation("--limit 须为 1～100 的整数")
				}
			}
			return nil
		},
		ResultInvoke: func(c *corecmd.Ctx, args map[string]any) (output.CommandResult, error) {
			cmd := c.Command()
			if !cmd.Flags().Changed("limit") {
				delete(args, "limit")
			}
			receipt, dry, err := runtime.invokeContextDQ(c, contextDQMemoryListTool, args)
			if err != nil {
				return nil, err
			}
			if dry {
				return output.Success(receipt, output.WithDryRun()), nil
			}
			if err := contextDQCheckReceiptError(cmd, contextDQMemoryListTool, receipt); err != nil {
				return nil, err
			}
			return output.Success(receipt, output.WithMeta(contextDQListMeta(receipt, false))), nil
		},
	})
}

func newContextDQMemoryGetCommand(runtime *contextRuntime) *cobra.Command {
	const path = "ec dq memory get"
	title := "按模式读取本人当前生效的个人业务记忆"
	example := "dws ec dq memory get --mode brief --format json"
	return newContextLeaf(corecmd.Spec{
		Use:     "get",
		Short:   title,
		Long:    "读取本人当前生效的云端个人业务记忆（工作做法、偏好约定与长期事实），返回 Markdown。快速了解用 --mode brief，完整读取用 full。\n注意：本命令读取个人业务记忆（MCP 11137），区别于初始化 Agent 本地记忆文件的 dws ec memory link；按条件检索或查看失效记忆请用 dws ec dq memory ls。",
		Example: "  " + example + "\n  dws ec dq memory get --mode full --kind practice --format json",
		Flags: []corecmd.FlagSpec{
			{Name: "mode", Bind: "mode", OmitEmpty: true, Trim: true, Enum: contextDQMemoryModes, Usage: "输出范围（full 完整 | brief 约 2000 字内摘要，默认 full）"},
			{Name: "kind", Bind: "kind", OmitEmpty: true, Trim: true, Enum: contextDQMemoryKinds, Usage: "记忆类别（practice|preference|fact，省略返回全部类别）"},
		},
		Safety:        contextReadSafety(),
		OutputRollout: output.RolloutUnifiedActive,
		Contract: corecmd.ContractDecl{
			Identity:    contract.ToolIdentitySpec{ProductID: "ec", Name: "dq_memory_get", CanonicalPath: "ec.dq_memory_get", CLIPath: path, PrimaryCLIPath: path},
			Description: title,
			Interface:   contextCompositeInterface("通过 11137 调用 " + contextDQMemoryGetTool + "，读取本人当前生效的个人业务记忆"),
			DryRun:      &contract.DryRunSpec{PreviewKind: contract.DryRunPreviewRequest},
			Parameters: []contract.ParamDecl{
				{Name: "mode", Property: "mode", Description: "输出模式（full|brief）"},
				{Name: "kind", Property: "kind", Description: "记忆类别（practice|preference|fact）"},
			},
			Selection: contract.SelectionSpec{
				AgentSummary: title,
				UseWhen:      []string{"替本人起草、决策或回答个性化问题前，读取本人当前生效的工作做法、偏好约定与长期事实记忆"},
				AvoidWhen:    []string{"按关键词或状态筛选记忆条目用 dws ec dq memory ls；初始化 Agent 本地 EC 记忆指引文件用 dws ec memory link"},
				Examples:     []string{example},
			},
			Result: contextResultSpec([]contract.ResultOutcome{contract.ResultOutcomeSuccess, contract.ResultOutcomeFailure}, contextDQCommonResultFields(nil)),
		},
		ResultInvoke: func(c *corecmd.Ctx, args map[string]any) (output.CommandResult, error) {
			receipt, dry, err := runtime.invokeContextDQ(c, contextDQMemoryGetTool, args)
			if err != nil {
				return nil, err
			}
			if dry {
				return output.Success(receipt, output.WithDryRun()), nil
			}
			if err := contextDQCheckReceiptError(c.Command(), contextDQMemoryGetTool, receipt); err != nil {
				return nil, err
			}
			return output.Success(receipt), nil
		},
	})
}
