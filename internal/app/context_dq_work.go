// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package app

import (
	"fmt"
	"strings"
	"time"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd/contract"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
	"github.com/spf13/cobra"
)

const (
	contextDQWorkListTool   = "list_work_ledger"
	contextDQWorkGetTool    = "get_work_ledger_detail"
	contextDQWorkAddTool    = "create_work_ledger"
	contextDQWorkUpdateTool = "update_work_ledger"
)

var (
	contextDQWorkCategories     = []string{"pending", "attention", "completed", "ignored", "all"}
	contextDQWorkKinds          = []string{"commitment", "meeting", "approval"}
	contextDQWorkStatuses       = []string{"open", "in_progress", "blocked", "snoozed", "pending_acceptance", "done", "cancelled"}
	contextDQWorkCreateStatuses = []string{"open", "in_progress", "blocked", "pending_acceptance", "done"}
	contextDQWorkPriorities     = []string{"P0", "P1", "P2"}
	contextDQWorkDueFilters     = []string{"overdue", "today", "week", "none"}
	contextDQWorkOrigins        = []string{"cc", "manual"}
	contextDQWorkSorts          = []string{"priority", "deadline", "occurred", "updated", "closed"}
	contextDQWorkUpdateActions  = []string{"done", "in_progress", "blocked", "open", "snooze", "cancel", "undo_status", "ignore", "unignore", "clear_marks", "delete", "restore"}
	contextDQWorkResetFields    = []string{"title", "summary", "priority", "deadline", "owners", "collaborators", "assignedByManager", "status"}
)

func newContextDQWorkListCommand(runtime *contextRuntime) *cobra.Command {
	const path = "ec dq work ls"
	title := "分页查询个人工作事项台账"
	example := "dws ec dq work ls --category pending --sort priority --limit 20 --format json"
	return newContextLeaf(corecmd.Spec{
		Use:   "ls",
		Short: title,
		Long: "按条件分页查询本人的工作台账事项（我负责的待办 pending、跟进 attention、已完成 completed、已忽略 ignored、全部 all），返回精简列表与分类计数。查总数用 --category all 返回的 total，各分类不一定覆盖全部事项，不能将 counts 相加作为总数。\n" +
			"--limit 硬上限为 50（1～50，默认 20）。不筛选上级交办时请勿传 --assigned-by-manager。\n" +
			"下一步：取返回条目的 itemId 调用 dws ec dq work get --item-id <itemId> 查看原文证据与 editVersion；有下一页时保持筛选条件，传 --cursor <meta.pagination.next_token> 续查。单页条数不足 --limit 也可能有下一页。",
		Example: "  " + example + "\n  dws ec dq work ls --due overdue --assigned-by-manager --format json",
		Flags: []corecmd.FlagSpec{
			{Name: "category", Bind: "category", OmitEmpty: true, Trim: true, Enum: contextDQWorkCategories, Usage: "分类视角（pending|attention|completed|ignored|all）"},
			{Name: "kind", Bind: "kind", OmitEmpty: true, Trim: true, Enum: contextDQWorkKinds, Usage: "事项类型（commitment|meeting|approval）"},
			{Name: "status", Bind: "status", Kind: corecmd.KindStringSlice, Enum: contextDQWorkStatuses, Usage: "状态筛选，可重复或逗号分隔（open|in_progress|blocked|snoozed|pending_acceptance|done|cancelled）"},
			{Name: "priority", Bind: "priority", Kind: corecmd.KindStringSlice, Enum: contextDQWorkPriorities, Usage: "优先级筛选，可重复或逗号分隔（P0|P1|P2）"},
			{Name: "due", Bind: "due", OmitEmpty: true, Trim: true, Enum: contextDQWorkDueFilters, Usage: "按截止时间筛选（overdue|today|week|none）"},
			{Name: "owner", Bind: "owner", Kind: corecmd.KindStringSlice, Usage: "按负责人筛选（me 或 ccPersonId），可重复或逗号分隔"},
			{Name: "person", Bind: "person", OmitEmpty: true, Trim: true, Usage: "按任意相关人筛选（ccPersonId，命中负责人/对方/协作人）"},
			{Name: "assigned-by-manager", Bind: "assignedByManager", Kind: corecmd.KindBool, Usage: "仅看上级交办传 true，仅看非上级交办传 false；不筛选时省略"},
			{Name: "cid", Bind: "cid", OmitEmpty: true, Trim: true, Usage: "按钉钉会话 ID 筛选来自该群聊或单聊的事项"},
			{Name: "origin", Bind: "origin", OmitEmpty: true, Trim: true, Enum: contextDQWorkOrigins, Usage: "按事项来源筛选（cc 自动提取 | manual 人工新建）"},
			{Name: "query", Bind: "q", OmitEmpty: true, Trim: true, Usage: "关键词（在标题和摘要中模糊搜索）"},
			{Name: "from-deadline-at", Bind: "fromDeadlineAt", OmitEmpty: true, Trim: true, Usage: "截止时间起（YYYY-MM-DD 或 RFC 3339）"},
			{Name: "until-deadline-at", Bind: "untilDeadlineAt", OmitEmpty: true, Trim: true, Usage: "截止时间止（YYYY-MM-DD 或 RFC 3339）"},
			{Name: "from-occurred-at", Bind: "fromOccurredAt", OmitEmpty: true, Trim: true, Usage: "发生时间起（YYYY-MM-DD 或 RFC 3339）"},
			{Name: "until-occurred-at", Bind: "untilOccurredAt", OmitEmpty: true, Trim: true, Usage: "发生时间止（YYYY-MM-DD 或 RFC 3339）"},
			{Name: "sort", Bind: "sort", OmitEmpty: true, Trim: true, Enum: contextDQWorkSorts, Usage: "排序方式（priority|deadline|occurred|updated|closed，默认 priority）"},
			{Name: "limit", Bind: "limit", Kind: corecmd.KindInt, Usage: "每页条数，1～50（默认 20）"},
			{Name: "cursor", Bind: "cursor", OmitEmpty: true, Trim: true, Usage: "翻页游标（原样传入上一页的 data.nextCursor）"},
			{Name: "include-counts", Bind: "includeCounts", Kind: corecmd.KindBool, Default: "true", Usage: "是否附带四个分类的数量统计（默认 true）"},
		},
		Safety:        contextReadSafety(),
		OutputRollout: output.RolloutUnifiedActive,
		Contract: corecmd.ContractDecl{
			Identity:    contract.ToolIdentitySpec{ProductID: "ec", Name: "dq_work_list", CanonicalPath: "ec.dq_work_list", CLIPath: path, PrimaryCLIPath: path},
			Description: title,
			Interface:   contextCompositeInterface("通过 11137 调用 " + contextDQWorkListTool + "，分页查询个人工作事项台账"),
			DryRun:      &contract.DryRunSpec{PreviewKind: contract.DryRunPreviewRequest},
			Parameters: []contract.ParamDecl{
				{Name: "category", Property: "category", Description: "分类视角（pending|attention|completed|ignored|all）"},
				{Name: "kind", Property: "kind", Description: "事项类型（commitment|meeting|approval）"},
				{Name: "status", Property: "status", Description: "状态筛选（逗号分隔）"},
				{Name: "priority", Property: "priority", Description: "优先级筛选（P0|P1|P2）"},
				{Name: "due", Property: "due", Description: "到期筛选（overdue|today|week|none）"},
				{Name: "owner", Property: "owner", Description: "负责人过滤（me 或 ccPersonId）"},
				{Name: "person", Property: "person", Description: "任意相关人过滤（ccPersonId）"},
				{Name: "assigned-by-manager", Property: "assignedByManager", InterfaceType: "boolean", Description: "是否上级交办筛选（省略表示不筛选）"},
				{Name: "cid", Property: "cid", Description: "来源会话 ID"},
				{Name: "origin", Property: "origin", Description: "事项来源（cc|manual）"},
				{Name: "query", Property: "q", Description: "标题和摘要关键词搜索"},
				{Name: "from-deadline-at", Property: "fromDeadlineAt", Description: "截止时间起"},
				{Name: "until-deadline-at", Property: "untilDeadlineAt", Description: "截止时间止"},
				{Name: "from-occurred-at", Property: "fromOccurredAt", Description: "发生时间起"},
				{Name: "until-occurred-at", Property: "untilOccurredAt", Description: "发生时间止"},
				{Name: "sort", Property: "sort", Description: "排序方式（priority|deadline|occurred|updated|closed）"},
				{Name: "limit", Property: "limit", InterfaceType: "integer", Description: "每页条数，1～50"},
				{Name: "cursor", Property: "cursor", Description: "翻页游标"},
				{Name: "include-counts", Property: "includeCounts", InterfaceType: "boolean", Description: "是否附带分类统计（默认 true）"},
			},
			Selection: contract.SelectionSpec{
				AgentSummary: title,
				UseWhen:      []string{"列出我负责的待办事项、我跟进的事、逾期/今天到期/上级交办事项，或按关键词搜索工作台账"},
				AvoidWhen:    []string{"查看单条事项原文依据与 editVersion 用 dws ec dq work get；操作普通钉钉待办产品用 dws todo"},
				Examples:     []string{example},
			},
			Pagination: &contract.PaginationSpec{Kind: contract.PaginationKindCursor, CursorParameter: "cursor", MetaPath: contract.PaginationMetaPath, EndpointExhaustedPath: contract.PaginationExhaustedPath, NextTokenPath: contract.PaginationNextTokenPath},
			Result:     contextResultSpec([]contract.ResultOutcome{contract.ResultOutcomeSuccess, contract.ResultOutcomeFailure}, contextDQCommonResultFields(nil)),
		},
		Validate: func(cmd *cobra.Command, _ []string) error {
			if cmd.Flags().Changed("limit") {
				limit, _ := cmd.Flags().GetInt("limit")
				if limit < 1 || limit > 50 {
					return apperrors.NewValidation("--limit 须为 1～50 的整数（工作台账硬上限 50）")
				}
			}
			for _, name := range []string{"from-deadline-at", "until-deadline-at", "from-occurred-at", "until-occurred-at"} {
				if val := strings.TrimSpace(flagString(cmd, name)); val != "" {
					if err := contextDQValidateDateOrRFC3339(name, val, false); err != nil {
						return err
					}
				}
			}
			return nil
		},
		ResultInvoke: func(c *corecmd.Ctx, args map[string]any) (output.CommandResult, error) {
			cmd := c.Command()
			if !cmd.Flags().Changed("limit") {
				delete(args, "limit")
			}
			contextDQJoinSliceArg(args, "status")
			contextDQJoinSliceArg(args, "priority")
			contextDQJoinSliceArg(args, "owner")
			receipt, dry, err := runtime.invokeContextDQ(c, contextDQWorkListTool, args)
			if err != nil {
				return nil, err
			}
			if dry {
				return output.Success(receipt, output.WithDryRun()), nil
			}
			if err := contextDQCheckReceiptError(cmd, contextDQWorkListTool, receipt); err != nil {
				return nil, err
			}
			return output.Success(receipt, output.WithMeta(contextDQListMeta(receipt, false))), nil
		},
	})
}

func newContextDQWorkGetCommand(runtime *contextRuntime) *cobra.Command {
	const path = "ec dq work get"
	title := "查看工作台账事项详情、原文证据与 editVersion"
	example := "dws ec dq work get --item-id 'wl_example_001' --format json"
	return newContextLeaf(corecmd.Spec{
		Use:     "get",
		Short:   title,
		Long:    "按 --item-id 读取本人单条工作台账事项的完整详情（负责人、协同人、来源链接、原话证据 evidence 与乐观锁版本 editVersion）。\n若事项已合并，服务端自动跳转并在 data.redirectedFrom 返回原 ID。修改事项前先用本命令读取 editVersion，再传给 dws ec dq work update --expected-edit-version。",
		Example: "  " + example + "\n  dws ec dq work get --item-id '<itemId>' --include-evidence=false --format json",
		Flags: []corecmd.FlagSpec{
			contextRequiredFlag("item-id", "itemId", "事项 ID（取自 dws ec dq work ls 返回结果）"),
			{Name: "include-evidence", Bind: "includeEvidence", Kind: corecmd.KindBool, Default: "true", Usage: "是否返回原话证据（默认 true；仅看状态和人员时传 --include-evidence=false）"},
		},
		Safety:        contextReadSafety(),
		OutputRollout: output.RolloutUnifiedActive,
		Contract: corecmd.ContractDecl{
			Identity:    contract.ToolIdentitySpec{ProductID: "ec", Name: "dq_work_get", CanonicalPath: "ec.dq_work_get", CLIPath: path, PrimaryCLIPath: path},
			Description: title,
			Interface:   contextCompositeInterface("通过 11137 调用 " + contextDQWorkGetTool + "，读取单条工作事项详情与原文依据"),
			DryRun:      &contract.DryRunSpec{PreviewKind: contract.DryRunPreviewRequest},
			Parameters: []contract.ParamDecl{
				{Name: "item-id", Property: "itemId", Required: contextBoolPtr(true), Description: "工作事项 ID"},
				{Name: "include-evidence", Property: "includeEvidence", InterfaceType: "boolean", Description: "是否返回原话证据（默认 true）"},
			},
			Selection: contract.SelectionSpec{
				AgentSummary: title,
				UseWhen:      []string{"查看某条待办事项的原文依据、来源链接、参与人或在修改前获取 editVersion"},
				AvoidWhen:    []string{"浏览待办清单用 dws ec dq work ls，切勿对列表逐条循环调用 get"},
				Examples:     []string{example},
			},
			Result: contextResultSpec([]contract.ResultOutcome{contract.ResultOutcomeSuccess, contract.ResultOutcomeFailure}, contextDQCommonResultFields(nil)),
		},
		ResultInvoke: func(c *corecmd.Ctx, args map[string]any) (output.CommandResult, error) {
			receipt, dry, err := runtime.invokeContextDQ(c, contextDQWorkGetTool, args)
			if err != nil {
				return nil, err
			}
			if dry {
				return output.Success(receipt, output.WithDryRun()), nil
			}
			if err := contextDQCheckReceiptError(c.Command(), contextDQWorkGetTool, receipt); err != nil {
				return nil, err
			}
			return output.Success(receipt), nil
		},
	})
}

func newContextDQWorkAddCommand(runtime *contextRuntime) *cobra.Command {
	const path = "ec dq work add"
	title := "新建单条个人工作事项"
	example := "dws ec dq work add --title '完成接口评审' --priority P1 --deadline '2026-12-23' --format json"
	return newContextLeaf(corecmd.Spec{
		Use:     "add",
		Short:   title,
		Long:    "手动新建一条属于本人的工作台账事项（origin=manual，不会被自动提取快照覆盖）。至少传 --title；省略 --owners 默认归属本人（me），默认 kind=commitment、status=open、priority=P2。\n创建成功后可用返回的 itemId 调用 dws ec dq work get 回读确认。",
		Example: "  " + example,
		Flags: []corecmd.FlagSpec{
			contextRequiredFlag("title", "title", "事项标题，必填"),
			{Name: "summary", Bind: "summary", OmitEmpty: true, Trim: true, Usage: "补充说明或背景"},
			{Name: "kind", Bind: "kind", OmitEmpty: true, Trim: true, Enum: contextDQWorkKinds, Usage: "事项类型（commitment|meeting|approval，默认 commitment）"},
			{Name: "status", Bind: "status", OmitEmpty: true, Trim: true, Enum: contextDQWorkCreateStatuses, Usage: "初始状态（open|in_progress|blocked|pending_acceptance|done，默认 open）"},
			{Name: "priority", Bind: "priority", OmitEmpty: true, Trim: true, Enum: contextDQWorkPriorities, Usage: "优先级（P0|P1|P2，默认 P2）"},
			{Name: "deadline", Bind: "deadline", OmitEmpty: true, Trim: true, Usage: "截止时间（YYYY-MM-DD 或 RFC 3339）"},
			{Name: "owners", Bind: "owners", Kind: corecmd.KindStringSlice, Usage: "负责人（me、ccPersonId 或 name:姓名），可重复或逗号分隔；省略默认 me"},
			{Name: "collaborators", Bind: "collaborators", Kind: corecmd.KindStringSlice, Usage: "协作人，格式同 --owners"},
			{Name: "counterparties", Bind: "counterparties", Kind: corecmd.KindStringSlice, Usage: "对方（提出或等待此事的人），格式同 --owners"},
			{Name: "assigned-by-manager", Bind: "assignedByManager", Kind: corecmd.KindBool, Usage: "是否上级交办（默认 false）"},
		},
		Safety:        contextDQWriteSafety("medium", "non_idempotent"),
		OutputRollout: output.RolloutUnifiedActive,
		Contract: corecmd.ContractDecl{
			Identity:    contract.ToolIdentitySpec{ProductID: "ec", Name: "dq_work_add", CanonicalPath: "ec.dq_work_add", CLIPath: path, PrimaryCLIPath: path},
			Description: title,
			Interface:   contextCompositeInterface("通过 11137 调用 " + contextDQWorkAddTool + "，手动新建个人工作台账事项"),
			DryRun:      &contract.DryRunSpec{PreviewKind: contract.DryRunPreviewRequest},
			Parameters: []contract.ParamDecl{
				{Name: "title", Property: "title", Required: contextBoolPtr(true), Description: "事项标题"},
				{Name: "summary", Property: "summary", Description: "事项摘要"},
				{Name: "kind", Property: "kind", Description: "事项类型（commitment|meeting|approval）"},
				{Name: "status", Property: "status", Description: "初始状态"},
				{Name: "priority", Property: "priority", Description: "优先级（P0|P1|P2）"},
				{Name: "deadline", Property: "deadline", Description: "截止时间（YYYY-MM-DD 或 RFC 3339）"},
				{Name: "owners", Property: "owners", Description: "负责人列表"},
				{Name: "collaborators", Property: "collaborators", Description: "协作人列表"},
				{Name: "counterparties", Property: "counterparties", Description: "对方列表"},
				{Name: "assigned-by-manager", Property: "assignedByManager", InterfaceType: "boolean", Description: "是否上级交办"},
			},
			Selection: contract.SelectionSpec{
				AgentSummary: title,
				UseWhen:      []string{"用户明确要求在个人工作台账新建一条工作事项或待办"},
				AvoidWhen:    []string{"修改已有事项用 dws ec dq work update；创建普通钉钉待办任务用 dws todo"},
				Examples:     []string{example},
			},
			Result: contextResultSpec([]contract.ResultOutcome{contract.ResultOutcomeSuccess, contract.ResultOutcomeFailure}, contextDQCommonResultFields(nil)),
		},
		Validate: func(cmd *cobra.Command, _ []string) error {
			if deadline := strings.TrimSpace(flagString(cmd, "deadline")); deadline != "" {
				if err := contextDQValidateDateOrRFC3339("deadline", deadline, false); err != nil {
					return err
				}
			}
			return nil
		},
		ResultInvoke: func(c *corecmd.Ctx, args map[string]any) (output.CommandResult, error) {
			contextDQJoinSliceArg(args, "owners")
			contextDQJoinSliceArg(args, "collaborators")
			contextDQJoinSliceArg(args, "counterparties")
			receipt, dry, err := runtime.invokeContextDQ(c, contextDQWorkAddTool, args)
			if err != nil {
				return nil, err
			}
			if dry {
				return output.Success(receipt, output.WithDryRun()), nil
			}
			if err := contextDQCheckReceiptError(c.Command(), contextDQWorkAddTool, receipt); err != nil {
				return nil, err
			}
			return output.Success(receipt), nil
		},
	})
}

func newContextDQWorkUpdateCommand(runtime *contextRuntime) *cobra.Command {
	const path = "ec dq work update"
	title := "修改单条工作事项状态、属性或参与人"
	example := "dws ec dq work update --item-id 'wl_example_001' --action done --expected-edit-version 1 --format json"
	mutateExample := "dws ec dq work update --item-id 'wl_example_001' --priority P0 --add-collaborators 'name:张三' --expected-edit-version 1 --format json"
	return newContextLeaf(corecmd.Spec{
		Use:   "update",
		Short: title,
		Long: "修改本人已有的一条工作台账事项（改状态、延后、忽略/删除/恢复，或改标题/摘要/优先级/截止时间/负责人/协同人）。\n" +
			"- 建议先用 dws ec dq work get 读取 editVersion 并通过 --expected-edit-version 防并发覆盖。\n" +
			"- 改人优先用增量参数（--add-owners/--remove-owners、--add-collaborators/--remove-collaborators），与全量替换（--owners/--collaborators）和清空（--clear-owners/--clear-collaborators）互斥。\n" +
			"- 仅当 --action 省略或为 open/in_progress/blocked 时可同时修改属性；其余动作（done/snooze/cancel/undo_status/ignore/unignore/clear_marks/delete/restore）须单独提交。--action snooze 须同时传 --snooze-until。\n" +
			"- 遇到 ITEM_MERGED 用 mergedInto，遇到 EDIT_VERSION_CONFLICT 先重读 work get，禁止盲重试。",
		Example: "  " + example + "\n  " + mutateExample,
		Flags: []corecmd.FlagSpec{
			contextRequiredFlag("item-id", "itemId", "事项 ID（取自 work ls 或 work get）"),
			{Name: "action", Bind: "action", OmitEmpty: true, Trim: true, Enum: contextDQWorkUpdateActions, Usage: "动作（done|in_progress|blocked|open|snooze|cancel|undo_status|ignore|unignore|clear_marks|delete|restore）；仅 open/in_progress/blocked 可与属性同传"},
			{Name: "snooze-until", Bind: "snoozeUntil", OmitEmpty: true, Trim: true, Usage: "延后截止时间（仅 --action snooze 时必填，YYYY-MM-DD 或 RFC 3339）"},
			{Name: "title", Bind: "title", OmitEmpty: true, Trim: true, Usage: "新标题"},
			{Name: "summary", Bind: "summary", OmitEmpty: true, Trim: true, Usage: "新摘要"},
			{Name: "priority", Bind: "priority", OmitEmpty: true, Trim: true, Enum: contextDQWorkPriorities, Usage: "新优先级（P0|P1|P2）"},
			{Name: "deadline", Bind: "deadline", OmitEmpty: true, Trim: true, Usage: "新截止时间（YYYY-MM-DD、RFC 3339、clear 清空或 reset 恢复源值）"},
			{Name: "owners", Bind: "owners", Kind: corecmd.KindStringSlice, Usage: "全量替换负责人（与 --add-owners/--remove-owners/--clear-owners 互斥）"},
			{Name: "add-owners", Bind: "addOwners", Kind: corecmd.KindStringSlice, Usage: "增量新增负责人（推荐）"},
			{Name: "remove-owners", Bind: "removeOwners", Kind: corecmd.KindStringSlice, Usage: "增量移除负责人"},
			{Name: "clear-owners", Bind: "clearOwners", Kind: corecmd.KindBool, Usage: "传 true 清空全部负责人"},
			{Name: "collaborators", Bind: "collaborators", Kind: corecmd.KindStringSlice, Usage: "全量替换协同人（支持 clear/reset；与 --add/--remove/--clear-collaborators 互斥）"},
			{Name: "add-collaborators", Bind: "addCollaborators", Kind: corecmd.KindStringSlice, Usage: "增量新增协同人（推荐，保留未改动成员角色）"},
			{Name: "remove-collaborators", Bind: "removeCollaborators", Kind: corecmd.KindStringSlice, Usage: "增量移除协同人"},
			{Name: "clear-collaborators", Bind: "clearCollaborators", Kind: corecmd.KindBool, Usage: "传 true 清空全部协同人"},
			{Name: "assigned-by-manager", Bind: "assignedByManager", Kind: corecmd.KindBool, Usage: "是否上级交办"},
			{Name: "reset-fields", Bind: "resetFields", Kind: corecmd.KindStringSlice, Enum: contextDQWorkResetFields, Usage: "解锁恢复系统原值的字段（title|summary|priority|deadline|owners|collaborators|assignedByManager|status）"},
			{Name: "expected-edit-version", Bind: "expectedEditVersion", Kind: corecmd.KindInt, Usage: "可选乐观锁版本（取自 work get 的 editVersion，防并发覆盖）"},
		},
		Safety:        contextDQWriteSafety("medium", "non_idempotent"),
		OutputRollout: output.RolloutUnifiedActive,
		Contract: corecmd.ContractDecl{
			Identity:    contract.ToolIdentitySpec{ProductID: "ec", Name: "dq_work_update", CanonicalPath: "ec.dq_work_update", CLIPath: path, PrimaryCLIPath: path},
			Description: title,
			Interface:   contextCompositeInterface("通过 11137 调用 " + contextDQWorkUpdateTool + "，修改单条工作事项"),
			DryRun:      &contract.DryRunSpec{PreviewKind: contract.DryRunPreviewRequest},
			Parameters: []contract.ParamDecl{
				{Name: "item-id", Property: "itemId", Required: contextBoolPtr(true), Description: "事项 ID"},
				{Name: "action", Property: "action", Description: "状态或编辑动作"},
				{Name: "snooze-until", Property: "snoozeUntil", Description: "延后截止时间（仅 snooze 时必填）"},
				{Name: "title", Property: "title", Description: "新标题"},
				{Name: "summary", Property: "summary", Description: "新摘要"},
				{Name: "priority", Property: "priority", Description: "新优先级（P0|P1|P2）"},
				{Name: "deadline", Property: "deadline", Description: "新截止时间或 clear/reset"},
				{Name: "owners", Property: "owners", Description: "全量替换负责人"},
				{Name: "add-owners", Property: "addOwners", Description: "增量新增负责人"},
				{Name: "remove-owners", Property: "removeOwners", Description: "增量移除负责人"},
				{Name: "clear-owners", Property: "clearOwners", InterfaceType: "boolean", Description: "清空负责人"},
				{Name: "collaborators", Property: "collaborators", Description: "全量替换协同人"},
				{Name: "add-collaborators", Property: "addCollaborators", Description: "增量新增协同人"},
				{Name: "remove-collaborators", Property: "removeCollaborators", Description: "增量移除协同人"},
				{Name: "clear-collaborators", Property: "clearCollaborators", InterfaceType: "boolean", Description: "清空协同人"},
				{Name: "assigned-by-manager", Property: "assignedByManager", InterfaceType: "boolean", Description: "是否上级交办"},
				{Name: "reset-fields", Property: "resetFields", Description: "解锁恢复源值的字段列表"},
				{Name: "expected-edit-version", Property: "expectedEditVersion", InterfaceType: "integer", Description: "乐观锁版本号"},
			},
			Selection: contract.SelectionSpec{
				AgentSummary: title,
				UseWhen:      []string{"修改单条工作台账事项的状态、延后时间、标题、优先级、截止时间、负责人或协同人，或忽略/删除/恢复事项"},
				AvoidWhen:    []string{"一次把多条事项改为同一状态用 dws ec dq work batch-update；新建事项用 dws ec dq work add"},
				Examples:     []string{example, mutateExample},
			},
			Result: contextResultSpec([]contract.ResultOutcome{contract.ResultOutcomeSuccess, contract.ResultOutcomeFailure}, contextDQCommonResultFields(nil)),
		},
		Validate: contextDQValidateWorkUpdate,
		ResultInvoke: func(c *corecmd.Ctx, args map[string]any) (output.CommandResult, error) {
			cmd := c.Command()
			if cmd.Flags().Changed("expected-edit-version") {
				ver, _ := cmd.Flags().GetInt("expected-edit-version")
				args["expectedEditVersion"] = ver
			} else {
				delete(args, "expectedEditVersion")
			}
			if v, ok := args["clearOwners"].(bool); ok && !v {
				delete(args, "clearOwners")
			}
			if v, ok := args["clearCollaborators"].(bool); ok && !v {
				delete(args, "clearCollaborators")
			}
			for _, key := range []string{"owners", "addOwners", "removeOwners", "collaborators", "addCollaborators", "removeCollaborators", "resetFields"} {
				contextDQJoinSliceArg(args, key)
			}
			receipt, dry, err := runtime.invokeContextDQ(c, contextDQWorkUpdateTool, args)
			if err != nil {
				return nil, err
			}
			if dry {
				return output.Success(receipt, output.WithDryRun()), nil
			}
			if err := contextDQCheckReceiptError(cmd, contextDQWorkUpdateTool, receipt); err != nil {
				return nil, err
			}
			return output.Success(receipt), nil
		},
	})
}

func contextDQValidateWorkUpdate(cmd *cobra.Command, _ []string) error {
	action := strings.TrimSpace(flagString(cmd, "action"))
	snoozeUntil := strings.TrimSpace(flagString(cmd, "snooze-until"))
	clearOwners, _ := cmd.Flags().GetBool("clear-owners")
	clearCollaborators, _ := cmd.Flags().GetBool("clear-collaborators")

	if action == "snooze" {
		if snoozeUntil == "" {
			return apperrors.NewValidation("--action snooze 必须同时指定 --snooze-until")
		}
		if err := contextDQValidateDateOrRFC3339("snooze-until", snoozeUntil, false); err != nil {
			return err
		}
	} else if snoozeUntil != "" {
		return apperrors.NewValidation("--snooze-until 仅可与 --action snooze 一起使用")
	}

	if deadline := strings.TrimSpace(flagString(cmd, "deadline")); deadline != "" {
		if err := contextDQValidateDateOrRFC3339("deadline", deadline, true); err != nil {
			return err
		}
	}

	if cmd.Flags().Changed("expected-edit-version") {
		ver, _ := cmd.Flags().GetInt("expected-edit-version")
		if ver < 0 {
			return apperrors.NewValidation("--expected-edit-version 须为非负整数")
		}
	}

	hasOwners := cmd.Flags().Changed("owners")
	hasAddOwners := cmd.Flags().Changed("add-owners")
	hasRemoveOwners := cmd.Flags().Changed("remove-owners")
	if (hasOwners && (hasAddOwners || hasRemoveOwners || clearOwners)) || (clearOwners && (hasAddOwners || hasRemoveOwners)) {
		return apperrors.NewValidation("--owners、--clear-owners 与 --add-owners/--remove-owners 互斥")
	}

	hasCollab := cmd.Flags().Changed("collaborators")
	hasAddCollab := cmd.Flags().Changed("add-collaborators")
	hasRemoveCollab := cmd.Flags().Changed("remove-collaborators")
	if (hasCollab && (hasAddCollab || hasRemoveCollab || clearCollaborators)) || (clearCollaborators && (hasAddCollab || hasRemoveCollab)) {
		return apperrors.NewValidation("--collaborators、--clear-collaborators 与 --add-collaborators/--remove-collaborators 互斥")
	}

	hasPropChange := contextDQHasTextChange(cmd, "title", "summary", "priority", "deadline") ||
		hasOwners || hasAddOwners || hasRemoveOwners || clearOwners ||
		hasCollab || hasAddCollab || hasRemoveCollab || clearCollaborators ||
		cmd.Flags().Changed("assigned-by-manager") || cmd.Flags().Changed("reset-fields")

	if action == "" && !hasPropChange {
		return apperrors.NewValidation("至少需要指定 --action 或一个待修改字段")
	}
	if action != "" && action != "open" && action != "in_progress" && action != "blocked" && hasPropChange {
		return apperrors.NewValidation("--action " + action + " 必须单独提交，不可与其他属性/人员修改参数同时传入")
	}
	return nil
}

func contextDQValidateDateOrRFC3339(flagName, value string, allowClearReset bool) error {
	if allowClearReset && (value == "clear" || value == "reset") {
		return nil
	}
	if len(value) == len(time.DateOnly) {
		if _, err := time.Parse(time.DateOnly, value); err == nil {
			return nil
		}
	}
	if _, err := time.Parse(time.RFC3339Nano, value); err == nil {
		return nil
	}
	extra := ""
	if allowClearReset {
		extra = "，或 clear / reset"
	}
	return apperrors.NewValidation(fmt.Sprintf("--%s 须为 YYYY-MM-DD 或 RFC 3339 时间格式%s", flagName, extra))
}
