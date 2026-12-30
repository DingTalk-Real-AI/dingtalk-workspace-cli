// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package app

import (
	"fmt"
	"slices"
	"strings"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd/contract"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
	"github.com/spf13/cobra"
)

const (
	contextDQKnowledgeListTool   = "list_personal_knowledge"
	contextDQKnowledgeGetTool    = "get_personal_knowledge_item"
	contextDQKnowledgeAddTool    = "create_personal_knowledge_item"
	contextDQKnowledgeUpdateTool = "update_personal_knowledge_item"
)

var (
	contextDQKnowledgeTypes      = []string{"doc", "minutes", "file", "link"}
	contextDQKnowledgeReadStates = []string{"unread", "seen", "opened_before", "unknown", "opened", "replied", "attended", "responded", "self"}
	contextDQKnowledgeActions    = []string{"update", "delete", "restore"}
)

func newContextDQKnowledgeListCommand(runtime *contextRuntime) *cobra.Command {
	const path = "ec dq knowledge ls"
	title := "分页查询「我的知识」资料清单与计数"
	example := "dws ec dq knowledge ls --read-state unread,seen,opened_before,unknown --include-counts --limit 10 --format json"
	return newContextLeaf(corecmd.Spec{
		Use:   "ls",
		Short: title,
		Long: "按最近接触时间倒序分页查询本人「我的知识」清单（文档、AI听记、钉盘/IM文件、外链的元信息与阅读态，不含正文）。\n" +
			"默认传 includeActions=false 以防触发 24 KiB 裁剪；仅需要推荐动作时加 --include-actions。\n" +
			"查“我还没看过哪些资料 / 未读资料”时，严禁传 --read-state read，也不应只传 unread（群内已看过消息会标 seen），请传 --read-state unread,seen,opened_before,unknown 或省略后按状态分组。\n" +
			"下一步：将返回的 data.items[].key 原样传给 dws ec dq knowledge get 或 update；有下一页时保持筛选条件不变，传 --offset <meta.pagination.next_token> 续查。",
		Example: "  " + example + "\n  dws ec dq knowledge ls --type doc,minutes,file --limit 20 --format json",
		Flags: []corecmd.FlagSpec{
			{Name: "type", Bind: "types", Kind: corecmd.KindStringSlice, Enum: contextDQKnowledgeTypes, Usage: "按知识类型筛选（doc|minutes|file|link），可重复或逗号分隔；查资料建议传 doc,minutes,file"},
			{Name: "read-state", Bind: "readStates", Kind: corecmd.KindStringSlice, Usage: "按阅读状态筛选（9 态：unread,seen,opened_before,unknown,opened,replied,attended,responded,self；严禁传 read）"},
			{Name: "limit", Bind: "limit", Kind: corecmd.KindInt, Usage: "每页条数，1～100（默认 20）"},
			{Name: "offset", Bind: "offset", Kind: corecmd.KindInt, Usage: "分页偏移，0～10000（默认 0，续页传上一页的 meta.pagination.next_token）"},
			{Name: "include-counts", Bind: "includeCounts", Kind: corecmd.KindBool, Usage: "是否返回各类型计数 data.countsByType（默认 false）"},
			{Name: "include-actions", Bind: "includeActions", Kind: corecmd.KindBool, Default: "false", Usage: "是否附带推荐动作（默认 false 以防 24 KiB 裁剪；仅查建议动作时开启）"},
		},
		Safety:        contextReadSafety(),
		OutputRollout: output.RolloutUnifiedActive,
		Contract: corecmd.ContractDecl{
			Identity:    contract.ToolIdentitySpec{ProductID: "ec", Name: "dq_knowledge_list", CanonicalPath: "ec.dq_knowledge_list", CLIPath: path, PrimaryCLIPath: path},
			Description: title,
			Interface:   contextCompositeInterface("通过 11137 调用 " + contextDQKnowledgeListTool + "，身份由登录态自动注入"),
			DryRun:      &contract.DryRunSpec{PreviewKind: contract.DryRunPreviewRequest},
			Parameters: []contract.ParamDecl{
				{Name: "type", Property: "types", Description: "知识类型筛选（doc,minutes,file,link）"},
				{Name: "read-state", Property: "readStates", Description: "阅读状态 9 态筛选，严禁传 read"},
				{Name: "limit", Property: "limit", InterfaceType: "integer", Description: "每页条数，1～100"},
				{Name: "offset", Property: "offset", InterfaceType: "integer", Description: "分页偏移，0～10000"},
				{Name: "include-counts", Property: "includeCounts", InterfaceType: "boolean", Description: "是否返回各类型计数"},
				{Name: "include-actions", Property: "includeActions", InterfaceType: "boolean", Description: "是否附带推荐动作（默认 false）"},
			},
			Selection: contract.SelectionSpec{
				AgentSummary: title,
				UseWhen:      []string{"查看我还没看过哪些资料、未读资料清单、最近收藏的文档/听记/文件列表或各类型计数"},
				AvoidWhen:    []string{"按内容关键词检索或问答正文使用 dws ec search；查看单条详情用 dws ec dq knowledge get；查看企业/团队知识空间列表用 dws ec ls"},
				Examples:     []string{example},
			},
			Result: contextResultSpec([]contract.ResultOutcome{contract.ResultOutcomeSuccess, contract.ResultOutcomeFailure}, contextDQCommonResultFields(nil)),
		},
		Validate: func(cmd *cobra.Command, _ []string) error {
			if cmd.Flags().Changed("read-state") {
				states, _ := cmd.Flags().GetStringSlice("read-state")
				for _, s := range states {
					if err := contextDQValidateReadState(s); err != nil {
						return err
					}
				}
			}
			if cmd.Flags().Changed("limit") {
				limit, _ := cmd.Flags().GetInt("limit")
				if limit < 1 || limit > 100 {
					return apperrors.NewValidation("--limit 须为 1～100 的整数")
				}
			}
			if cmd.Flags().Changed("offset") {
				offset, _ := cmd.Flags().GetInt("offset")
				if offset < 0 || offset > 10000 {
					return apperrors.NewValidation("--offset 须为 0～10000 的整数")
				}
			}
			return nil
		},
		ResultInvoke: func(c *corecmd.Ctx, args map[string]any) (output.CommandResult, error) {
			cmd := c.Command()
			if !cmd.Flags().Changed("limit") {
				delete(args, "limit")
			}
			if cmd.Flags().Changed("offset") {
				offset, _ := cmd.Flags().GetInt("offset")
				args["offset"] = offset
			} else {
				delete(args, "offset")
			}
			contextDQJoinSliceArg(args, "types")
			contextDQJoinSliceArg(args, "readStates")
			// Default to false to avoid 24 KiB truncation on list queries.
			includeActions, _ := cmd.Flags().GetBool("include-actions")
			args["includeActions"] = includeActions
			receipt, dry, err := runtime.invokeContextDQ(c, contextDQKnowledgeListTool, args)
			if err != nil {
				return nil, err
			}
			if dry {
				return output.Success(receipt, output.WithDryRun()), nil
			}
			if err := contextDQCheckReceiptError(cmd, contextDQKnowledgeListTool, receipt); err != nil {
				return nil, err
			}
			return output.Success(receipt, output.WithMeta(contextDQListMeta(receipt, true))), nil
		},
	})
}

func newContextDQKnowledgeGetCommand(runtime *contextRuntime) *cobra.Command {
	const path = "ec dq knowledge get"
	title := "查看「我的知识」单条资料详情与建议动作"
	example := "dws ec dq knowledge get --key 'doc:example-item' --format json"
	return newContextLeaf(corecmd.Spec{
		Use:     "get",
		Short:   title,
		Long:    "按精确主键 --key 点查「我的知识」单条资料元信息（来源、分享人、时间、阅读态、链接、属性）与建议动作，不含文档正文。\n--key 必须原样取自 dws ec dq knowledge ls 返回的 data.items[].key，切勿自行拼接。仅核对元信息或链接时可传 --include-actions=false。",
		Example: "  " + example + "\n  dws ec dq knowledge get --key '<items[].key>' --include-actions=false --format json",
		Flags: []corecmd.FlagSpec{
			contextRequiredFlag("key", "key", "目标知识的精确主键（原样取自 dws ec dq knowledge ls 的 items[].key）"),
			{Name: "include-actions", Bind: "includeActions", Kind: corecmd.KindBool, Default: "true", Usage: "是否返回关联建议动作（默认 true；仅核对元信息时可传 --include-actions=false）"},
		},
		Safety:        contextReadSafety(),
		OutputRollout: output.RolloutUnifiedActive,
		Contract: corecmd.ContractDecl{
			Identity:    contract.ToolIdentitySpec{ProductID: "ec", Name: "dq_knowledge_get", CanonicalPath: "ec.dq_knowledge_get", CLIPath: path, PrimaryCLIPath: path},
			Description: title,
			Interface:   contextCompositeInterface("通过 11137 调用 " + contextDQKnowledgeGetTool + "，按 items[].key 查询单条详情"),
			DryRun:      &contract.DryRunSpec{PreviewKind: contract.DryRunPreviewRequest},
			Parameters: []contract.ParamDecl{
				{Name: "key", Property: "key", Required: contextBoolPtr(true), Description: "目标知识的精确主键（取自 items[].key）"},
				{Name: "include-actions", Property: "includeActions", InterfaceType: "boolean", Description: "是否返回关联建议动作（默认 true）"},
			},
			Selection: contract.SelectionSpec{
				AgentSummary: title,
				UseWhen:      []string{"已知我的知识条目的 items[].key，需要查看单条详情、分享人、链接或建议动作"},
				AvoidWhen:    []string{"浏览全部或未读资料列表用 dws ec dq knowledge ls；读取文档正文内容用 dws ec read"},
				Examples:     []string{example},
			},
			Result: contextResultSpec([]contract.ResultOutcome{contract.ResultOutcomeSuccess, contract.ResultOutcomeFailure}, contextDQCommonResultFields(nil)),
		},
		ResultInvoke: func(c *corecmd.Ctx, args map[string]any) (output.CommandResult, error) {
			receipt, dry, err := runtime.invokeContextDQ(c, contextDQKnowledgeGetTool, args)
			if err != nil {
				return nil, err
			}
			if dry {
				return output.Success(receipt, output.WithDryRun()), nil
			}
			if err := contextDQCheckReceiptError(c.Command(), contextDQKnowledgeGetTool, receipt); err != nil {
				return nil, err
			}
			return output.Success(receipt), nil
		},
	})
}

func newContextDQKnowledgeAddCommand(runtime *contextRuntime) *cobra.Command {
	const path = "ec dq knowledge add"
	title := "新增或收藏一条「我的知识」条目"
	example := "dws ec dq knowledge add --type doc --title '架构评审纪要' --link 'https://alidocs.dingtalk.com/i/nodes/example' --note '重点跟进' --format json"
	return newContextLeaf(corecmd.Spec{
		Use:   "add",
		Short: title,
		Long: "向个人「我的知识」新增或收藏一条资料元信息与备注（不含正文），支持 doc、minutes、file、link。\n" +
			"--title 与 --link 至少填一项；链接参数名固定为 --link（不是 --url），同一 link 会自动去重合并并补充备注。\n" +
			"严禁用 10780 的 add-resource / source rm 代替个人知识写入。写入前建议先 --dry-run 预检，成功后可用返回的 key 调 dws ec dq knowledge get 回读。",
		Example: "  " + example,
		Flags: []corecmd.FlagSpec{
			{Name: "type", Bind: "type", Required: true, Trim: true, Enum: contextDQKnowledgeTypes, Usage: "知识类型，必填（doc|minutes|file|link）"},
			{Name: "title", Bind: "title", OmitEmpty: true, Trim: true, Usage: "标题（≤1024 字节，与 --link 至少填一项）"},
			{Name: "link", Bind: "link", OmitEmpty: true, Trim: true, Usage: "链接（http:// 或 https:// 开头，≤4096 字节，与 --title 至少填一项；有链接优先提供以便去重）"},
			{Name: "note", Bind: "note", OmitEmpty: true, Trim: true, Usage: "备注或跟进说明（≤2048 字节）"},
			{Name: "read-state", Bind: "readState", OmitEmpty: true, Trim: true, Usage: "初始阅读状态（9 态，严禁传 read；标已读用 opened，省略默认 unread）"},
		},
		Constraints: []corecmd.Constraint{
			{Kind: corecmd.AtLeastOne, Flags: []string{"title", "link"}},
		},
		Safety:        contextDQWriteSafety("medium", "non_idempotent"),
		OutputRollout: output.RolloutUnifiedActive,
		Contract: corecmd.ContractDecl{
			Identity:    contract.ToolIdentitySpec{ProductID: "ec", Name: "dq_knowledge_add", CanonicalPath: "ec.dq_knowledge_add", CLIPath: path, PrimaryCLIPath: path},
			Description: title,
			Interface:   contextCompositeInterface("通过 11137 调用 " + contextDQKnowledgeAddTool + "，新增个人知识元信息条目"),
			DryRun:      &contract.DryRunSpec{PreviewKind: contract.DryRunPreviewRequest},
			Parameters: []contract.ParamDecl{
				{Name: "type", Property: "type", Required: contextBoolPtr(true), Description: "知识类型（doc|minutes|file|link）"},
				{Name: "title", Property: "title", Description: "标题（≤1024 字节，与 --link 至少填一项）"},
				{Name: "link", Property: "link", Description: "http/https 链接（≤4096 字节，字段名为 link）"},
				{Name: "note", Property: "note", Description: "备注说明（≤2048 字节）"},
				{Name: "read-state", Property: "readState", Description: "阅读状态（9 态，严禁传 read）"},
			},
			Selection: contract.SelectionSpec{
				AgentSummary: title,
				UseWhen:      []string{"把文档、听记、文件或网页链接收藏到我的知识并加备注"},
				AvoidWhen:    []string{"修改、标已读或删除已有我的知识用 dws ec dq knowledge update；向企业/团队知识空间导入学习源用 dws ec add-resource 或 put"},
				Examples:     []string{example},
			},
			Result: contextResultSpec([]contract.ResultOutcome{contract.ResultOutcomeSuccess, contract.ResultOutcomeFailure}, contextDQCommonResultFields(nil)),
		},
		Validate: func(cmd *cobra.Command, _ []string) error {
			if title, _ := cmd.Flags().GetString("title"); len(strings.TrimSpace(title)) > 1024 {
				return apperrors.NewValidation("--title 长度不能超过 1024 字节")
			}
			if link, _ := cmd.Flags().GetString("link"); strings.TrimSpace(link) != "" {
				if err := contextDQValidateLink(strings.TrimSpace(link), false); err != nil {
					return err
				}
			}
			if note, _ := cmd.Flags().GetString("note"); len(strings.TrimSpace(note)) > 2048 {
				return apperrors.NewValidation("--note 长度不能超过 2048 字节")
			}
			if rs, _ := cmd.Flags().GetString("read-state"); strings.TrimSpace(rs) != "" {
				if err := contextDQValidateReadState(rs); err != nil {
					return err
				}
			}
			return nil
		},
		ResultInvoke: func(c *corecmd.Ctx, args map[string]any) (output.CommandResult, error) {
			receipt, dry, err := runtime.invokeContextDQ(c, contextDQKnowledgeAddTool, args)
			if err != nil {
				return nil, err
			}
			if dry {
				return output.Success(receipt, output.WithDryRun()), nil
			}
			if err := contextDQCheckReceiptError(c.Command(), contextDQKnowledgeAddTool, receipt); err != nil {
				return nil, err
			}
			return output.Success(receipt), nil
		},
	})
}

func newContextDQKnowledgeUpdateCommand(runtime *contextRuntime) *cobra.Command {
	const path = "ec dq knowledge update"
	title := "修改、标已读、删除或恢复「我的知识」条目"
	example := "dws ec dq knowledge update --key 'doc:example-item' --read-state opened --note '已阅归档' --format json"
	deleteExample := "dws ec dq knowledge update --key 'doc:example-item' --action delete --format json"
	return newContextLeaf(corecmd.Spec{
		Use:   "update",
		Short: title,
		Long: "修改、标记阅读态、删除或恢复「我的知识」中的单条资料（--key 须原样取自 dws ec dq knowledge ls 的 items[].key）。\n" +
			"- 标已读用 --read-state opened，标未读用 unread（严禁传 read）；清空链接或备注传 --link clear / --note clear（链接字段名为 link，不改名 url）。\n" +
			"- 删除传 --action delete，恢复传 --action restore；删除与恢复必须单独提交，不可同时传其他修改字段。删除会自动设软删屏障并经 MetaQ 同步移除 10780 对应条目。\n" +
			"- 遇到 ITEM_MERGED 时按错误详情中的 mergedInto 或重查 knowledge ls 获取有效 key，禁止盲重试旧 key。",
		Example: "  " + example + "\n  " + deleteExample,
		Flags: []corecmd.FlagSpec{
			contextRequiredFlag("key", "key", "知识主键（原样取自 dws ec dq knowledge ls 的 items[].key）"),
			{Name: "action", Bind: "action", OmitEmpty: true, Trim: true, Enum: contextDQKnowledgeActions, Usage: "操作类型：update（默认，修改字段）| delete（软删并同步移除 10780）| restore（恢复已删条目）；delete/restore 须单独提交"},
			{Name: "type", Bind: "type", OmitEmpty: true, Trim: true, Enum: contextDQKnowledgeTypes, Usage: "新的知识类型（doc|minutes|file|link）"},
			{Name: "title", Bind: "title", OmitEmpty: true, Trim: true, Usage: "新标题（≤1024 字节）"},
			{Name: "link", Bind: "link", OmitEmpty: true, Trim: true, Usage: "新链接（http/https ≤4096 字节）或传 clear 清空"},
			{Name: "note", Bind: "note", OmitEmpty: true, Trim: true, Usage: "新备注（≤2048 字节）或传 clear 清空"},
			{Name: "read-state", Bind: "readState", OmitEmpty: true, Trim: true, Usage: "新阅读状态（9 态，标已读用 opened，严禁传 read）"},
		},
		Safety:        contextDQWriteSafety("medium", "idempotent"),
		OutputRollout: output.RolloutUnifiedActive,
		Contract: corecmd.ContractDecl{
			Identity:    contract.ToolIdentitySpec{ProductID: "ec", Name: "dq_knowledge_update", CanonicalPath: "ec.dq_knowledge_update", CLIPath: path, PrimaryCLIPath: path},
			Description: title,
			Interface:   contextCompositeInterface("通过 11137 调用 " + contextDQKnowledgeUpdateTool + "，修改/删除/恢复我的知识条目"),
			DryRun:      &contract.DryRunSpec{PreviewKind: contract.DryRunPreviewRequest},
			Parameters: []contract.ParamDecl{
				{Name: "key", Property: "key", Required: contextBoolPtr(true), Description: "知识主键（取自 items[].key）"},
				{Name: "action", Property: "action", Description: "操作类型（update|delete|restore）"},
				{Name: "type", Property: "type", Description: "知识类型（doc|minutes|file|link）"},
				{Name: "title", Property: "title", Description: "新标题（≤1024 字节）"},
				{Name: "link", Property: "link", Description: "新链接或 clear 清空（字段名为 link）"},
				{Name: "note", Property: "note", Description: "新备注或 clear 清空"},
				{Name: "read-state", Property: "readState", Description: "新阅读状态（9 态，标已读用 opened，严禁传 read）"},
			},
			Selection: contract.SelectionSpec{
				AgentSummary: title,
				UseWhen:      []string{"将我的知识条目标记已读（opened）或未读、修改标题/链接/备注、清空字段、删除或恢复单条资料"},
				AvoidWhen:    []string{"新增条目用 dws ec dq knowledge add；严禁用 dws ec source rm 删除个人知识条目"},
				Examples:     []string{example, deleteExample},
			},
			Result: contextResultSpec([]contract.ResultOutcome{contract.ResultOutcomeSuccess, contract.ResultOutcomeFailure}, contextDQCommonResultFields(nil)),
		},
		Validate: func(cmd *cobra.Command, _ []string) error {
			action := strings.TrimSpace(flagString(cmd, "action"))
			hasMutation := contextDQHasTextChange(cmd, "type", "title", "link", "note", "read-state")
			if action == "delete" || action == "restore" {
				if hasMutation {
					return apperrors.NewValidation("--action " + action + " 必须单独提交，不可同时传 --type/--title/--link/--note/--read-state")
				}
				return nil
			}
			if !hasMutation {
				return apperrors.NewValidation("修改条目时至少需指定 --type、--title、--link、--note、--read-state 之一，或使用 --action delete|restore")
			}
			if title := strings.TrimSpace(flagString(cmd, "title")); len(title) > 1024 {
				return apperrors.NewValidation("--title 长度不能超过 1024 字节")
			}
			if link := strings.TrimSpace(flagString(cmd, "link")); link != "" {
				if err := contextDQValidateLink(link, true); err != nil {
					return err
				}
			}
			if note := strings.TrimSpace(flagString(cmd, "note")); note != "" && note != "clear" && len(note) > 2048 {
				return apperrors.NewValidation("--note 长度不能超过 2048 字节")
			}
			if rs := strings.TrimSpace(flagString(cmd, "read-state")); rs != "" {
				if err := contextDQValidateReadState(rs); err != nil {
					return err
				}
			}
			return nil
		},
		ResultInvoke: func(c *corecmd.Ctx, args map[string]any) (output.CommandResult, error) {
			receipt, dry, err := runtime.invokeContextDQ(c, contextDQKnowledgeUpdateTool, args)
			if err != nil {
				return nil, err
			}
			if dry {
				return output.Success(receipt, output.WithDryRun()), nil
			}
			if err := contextDQCheckReceiptError(c.Command(), contextDQKnowledgeUpdateTool, receipt); err != nil {
				return nil, err
			}
			return output.Success(receipt), nil
		},
	})
}

func contextDQValidateReadState(state string) error {
	trimmed := strings.TrimSpace(state)
	if strings.EqualFold(trimmed, "read") {
		return apperrors.NewValidation(`--read-state 严禁传 "read"；标已读或查已打开请用 "opened"，查未读/未确认打开请用 "unread,seen,opened_before,unknown" 或省略 --read-state`)
	}
	if !slices.Contains(contextDQKnowledgeReadStates, trimmed) {
		return apperrors.NewValidation(fmt.Sprintf("--read-state %q 无效；须使用 9 态枚举之一：%s（严禁传 \"read\"）", trimmed, strings.Join(contextDQKnowledgeReadStates, ", ")))
	}
	return nil
}

func contextDQValidateLink(link string, allowClear bool) error {
	if allowClear && link == "clear" {
		return nil
	}
	if len(link) > 4096 {
		return apperrors.NewValidation("--link 长度不能超过 4096 字节")
	}
	if !strings.HasPrefix(link, "http://") && !strings.HasPrefix(link, "https://") {
		return apperrors.NewValidation("--link 须以 http:// 或 https:// 开头（清空请传 clear）")
	}
	return nil
}
