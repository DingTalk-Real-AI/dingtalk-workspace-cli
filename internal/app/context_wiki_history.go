// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package app

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"strconv"
	"strings"
	"unicode"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd/contract"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/helpers"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
	"github.com/spf13/cobra"
)

const (
	contextWikiBuildChangesTool  = "get_context_wiki_build_changes"
	contextWikiPageRevisionsTool = "get_context_wiki_page_revisions"
	contextWikiPageRevisionTool  = "get_context_wiki_page_revision"
	contextWikiPageDiffTool      = "get_context_wiki_page_diff"

	contextWikiBuildChangesPath  = "ec wiki build-changes"
	contextWikiPageRevisionsPath = "ec wiki revisions"
	contextWikiPageRevisionPath  = "ec wiki revision"
	contextWikiPageDiffPath      = "ec wiki diff"

	contextWikiBuildChangesMaxLimit  = 512
	contextWikiPageRevisionsMaxLimit = 64
	contextWikiBuildChangesVersion   = "ec.wiki.build-changes.v1"
)

var (
	contextWikiCanonicalPageIDPattern = regexp.MustCompile(`^pid_[0-9a-fA-F]{12}$`)
	contextWikiSpaceUUIDPattern       = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)
)

func newContextWikiBuildChangesCommand(runtime *contextRuntime) *cobra.Command {
	title := "查询单次 Wiki 编译或重建任务的发布变更清单"
	long := "按知识空间 ID 和编译/重建任务 ID 查询单次编译变更清单（ec.wiki.build-changes.v1，需空间配置权限 SPACE_CONFIGURE）。" +
		"taskId 来自 ec wiki rebuild 或重建状态回执；本阶段不支持按空间分页列举历史编译任务。" +
		"严格区分 changeStatus：仅 ZERO_CHANGE 表示确认零改动；UNAVAILABLE、LEGACY_UNTRACKED 或空明细数组均不代表零改动。" +
		"发布失败回滚时若 publishedVersion 为空且保留旧版，输出会保留 publishedVersion=null 并标注“已保留旧版，版本号未知”，不代填当前版本。" +
		"若返回 pagination.hasMore=true，按 summary.nextCommand 或递增 --offset 续页。可用 --limit（1–512，省略走引擎默认 512）和 --offset（>=0）控制单页窗口。"
	examples := []string{
		"dws ec wiki build-changes --context-set <空间UUID> --task-id <taskId> --format json",
		"dws ec wiki build-changes --context-set <空间UUID> --task-id <taskId> --limit 100 --offset 0 --format json",
	}
	flags := []corecmd.FlagSpec{
		contextScopeFlag(),
		contextRequiredFlag("task-id", "taskId", "编译或重建任务 ID（必填）"),
		{Name: "limit", Kind: corecmd.KindInt, Default: "0", Bind: "localLimit", Usage: "单页明细条数上限（1–512；省略由引擎默认 512）"},
		{Name: "offset", Kind: corecmd.KindInt, Default: "0", Bind: "localOffset", Usage: "明细数组分页偏移量（>=0；翻页时按 offset += limit 递增）"},
	}
	return newContextLeaf(corecmd.Spec{
		Use: "build-changes", Short: title, Long: long, Example: strings.Join(examples, "\n"),
		Flags: flags, Safety: contextReadSafety(), OutputRollout: output.RolloutUnifiedActive,
		Contract: corecmd.ContractDecl{
			Identity:    contract.ToolIdentitySpec{ProductID: "ec", Name: "wiki_build_changes", CanonicalPath: "ec.wiki_build_changes", CLIPath: contextWikiBuildChangesPath, PrimaryCLIPath: contextWikiBuildChangesPath},
			Description: title,
			Interface:   contextCompositeInterface("调用 10780 " + contextWikiBuildChangesTool + "，按空间 UUID 和 taskId 查询单次编译发布变更清单，身份由网关注入"),
			DryRun:      &contract.DryRunSpec{PreviewKind: contract.DryRunPreviewRequest},
			Parameters: []contract.ParamDecl{
				contextScopeParam(),
				{Name: "task-id", Property: "taskId", InterfaceType: "string", Required: contextBoolPtr(true), Description: flags[1].Usage},
				{Name: "limit", Property: "limit", InterfaceType: "integer", Description: flags[2].Usage},
				{Name: "offset", Property: "offset", InterfaceType: "integer", Description: flags[3].Usage},
			},
			Selection: contract.SelectionSpec{
				AgentSummary: title,
				UseWhen:      []string{"核对单次 Wiki 编译或重建的新增/修改/删除页面、失败页、并发人工编辑冲突及发布版本结果时"},
				AvoidWhen:    []string{"查询单页历史版本列表使用 ec wiki revisions；比较单页两版差异使用 ec wiki diff；查看重建运行状态使用 ec wiki rebuild-status"},
				Examples:     examples,
			},
			Result: contextResultSpec([]contract.ResultOutcome{contract.ResultOutcomeSuccess, contract.ResultOutcomeFailure}, map[string]any{
				"contextSetId":          contextLearningField("string", "知识空间 ID"),
				"version":               contextLearningField("string", "变更清单协议版本（ec.wiki.build-changes.v1）"),
				"taskId":                contextLearningField("string", "编译或重建任务 ID"),
				"buildType":             contextLearningField("string", "构建类型（INCREMENTAL 或 REBUILD）"),
				"state":                 contextLearningField("string", "任务状态"),
				"publishOutcome":        contextLearningField("string", "发布结果（PUBLISHED、PARTIAL_PUBLISHED、ZERO_CHANGE_NO_PUBLISH、RETAINED_PREVIOUS、UNAVAILABLE）"),
				"changeStatus":          contextLearningField("string", "变更判定（仅 ZERO_CHANGE 表示零改动；CHANGED、UNAVAILABLE、LEGACY_UNTRACKED 分别表示有变更、清单不可用、上线前旧任务）"),
				"publishedVersion":      map[string]any{"type": []string{"string", "integer", "null"}, "description": "本次发布版本号；失败保留旧版或未发布时可能为 null"},
				"unavailableReason":     map[string]any{"type": []string{"string", "null"}, "description": "changeStatus=UNAVAILABLE 时的原因说明"},
				"inputs":                map[string]any{"type": "array", "description": "本轮参与编译的输入来源", "items": map[string]any{"type": "object", "additionalProperties": true}},
				"added":                 map[string]any{"type": "array", "description": "本轮新增页面明细", "items": map[string]any{"type": "object", "additionalProperties": true}},
				"modified":              map[string]any{"type": "array", "description": "本轮修改页面明细", "items": map[string]any{"type": "object", "additionalProperties": true}},
				"deleted":               map[string]any{"type": "array", "description": "本轮删除页面明细", "items": map[string]any{"type": "object", "additionalProperties": true}},
				"failedPages":           map[string]any{"type": "array", "description": "本轮编译或发布失败的页面", "items": map[string]any{"type": "object", "additionalProperties": true}},
				"retainedOnFailure":     map[string]any{"type": []string{"object", "null"}, "description": "发布失败时的旧版保留信息"},
				"concurrentManualEdits": map[string]any{"type": "array", "description": "编译期间发生的并发人工编辑记录", "items": map[string]any{"type": "object", "additionalProperties": true}},
				"counts":                map[string]any{"type": "object", "description": "各类变更计数汇总", "additionalProperties": true},
				"truncated":             contextLearningField("boolean", "结果是否发生截断"),
				"pagination": map[string]any{
					"type":                 []string{"object", "null"},
					"description":          "分页信息（offset、limit、hasMore；changeStatus=CHANGED 时必须返回且 hasMore 为布尔值，hasMore=true 时须含有效整数 offset/limit 且严格推进；UNAVAILABLE/LEGACY_UNTRACKED 无变更清单时可省略或为 null）",
					"additionalProperties": true,
					"properties": map[string]any{
						"offset":  contextLearningField("integer", "当前页起始偏移量（>=0）"),
						"limit":   contextLearningField("integer", "当前页明细条数上限（>0）"),
						"hasMore": contextLearningField("boolean", "是否存在下一页变更明细"),
					},
				},
				"summary":   map[string]any{"type": "object", "description": "CLI 语义摘要（zeroChangeConfirmed、publishedVersionStatus、publishedVersionNote、nextCommand 等，不改写上游原始字段）", "additionalProperties": true},
				"traceId":   contextLearningField("string", "服务端跟踪标识"),
				"tool":      contextLearningField("string", "dry-run 预览的 MCP 工具"),
				"arguments": map[string]any{"type": "object", "description": "dry-run 请求参数", "additionalProperties": true},
				"executed":  contextLearningField("boolean", "是否调用远端"),
			}),
		},
		Validate: func(cmd *cobra.Command, args []string) error {
			if err := contextValidateScope(cmd, args); err != nil {
				return err
			}
			taskID, _ := cmd.Flags().GetString("task-id")
			if err := contextValidateWikiHistoryToken("task-id", strings.TrimSpace(taskID), 256); err != nil {
				return err
			}
			if cmd.Flags().Changed("limit") {
				limit, _ := cmd.Flags().GetInt("limit")
				if limit < 1 || limit > contextWikiBuildChangesMaxLimit {
					return apperrors.NewValidation(fmt.Sprintf("--limit 必须在 1–%d 之间", contextWikiBuildChangesMaxLimit))
				}
			}
			if cmd.Flags().Changed("offset") {
				offset, _ := cmd.Flags().GetInt("offset")
				if offset < 0 {
					return apperrors.NewValidation("--offset 不能为负数")
				}
			}
			return nil
		},
		ResultInvoke: func(c *corecmd.Ctx, args map[string]any) (output.CommandResult, error) {
			remote := map[string]any{
				"contextSetId": args["contextSetId"],
				"taskId":       args["taskId"],
			}
			if c.Command().Flags().Changed("limit") {
				limit, _ := c.Command().Flags().GetInt("limit")
				remote["limit"] = limit
			}
			if c.Command().Flags().Changed("offset") {
				offset, _ := c.Command().Flags().GetInt("offset")
				remote["offset"] = offset
			}
			if c.DryRun() || runtime.dryRun() {
				return contextWikiHistoryPreview(contextWikiBuildChangesTool, remote), nil
			}
			return invokeContextWikiBuildChanges(c, runtime, remote)
		},
	})
}

func newContextWikiPageRevisionsCommand(runtime *contextRuntime) *cobra.Command {
	title := "查询单个 Wiki 页面的历史修订列表"
	long := "按知识空间 ID 和页面 ID（来自 ec tree 或页面详情的 pid_<12hex>）查询历史修订列表（需空间管理员权限 KNOWLEDGE_MANAGE 与全部来源授权，普通成员或知识贡献者不可查询）。" +
		"返回 complete、nextCursor 和 revisions[]；每条修订保留 revision、sourceType、actor、editedAt、publishedAt、note、taskId、parentRevision、deleted、contentPurged、readable、rollbackable、sourcesComplete 和 sources。" +
		"未翻完时将 nextCursor 原样传给 --after 续页；权限不足或能力未开启时直接返回上游错误码，绝不降级为空历史。"
	examples := []string{
		"dws ec wiki revisions --context-set <空间UUID> --page-id pid_xxxxxxxxxxxx --format json",
		"dws ec wiki revisions --context-set <空间UUID> --page-id pid_xxxxxxxxxxxx --limit 20 --include-deleted --format json",
	}
	flags := []corecmd.FlagSpec{
		contextScopeFlag(),
		contextRequiredFlag("page-id", "pageId", "目标 Wiki 页面 ID，如 pid_<12hex>（必填）"),
		{Name: "after", OmitEmpty: true, Bind: "after", Usage: "分页游标，原样传入上一页返回的 nextCursor"},
		{Name: "limit", Kind: corecmd.KindInt, Default: "0", Bind: "localLimit", Usage: "每页修订条数（1–64）"},
		{Name: "include-deleted", Kind: corecmd.KindBool, Default: "false", Bind: "localIncludeDeleted", Usage: "是否包含已删除修订（默认 false）"},
	}
	return newContextLeaf(corecmd.Spec{
		Use: "revisions", Short: title, Long: long, Example: strings.Join(examples, "\n"),
		Flags: flags, Safety: contextReadSafety(), OutputRollout: output.RolloutUnifiedActive,
		Contract: corecmd.ContractDecl{
			Identity:    contract.ToolIdentitySpec{ProductID: "ec", Name: "wiki_page_revisions", CanonicalPath: "ec.wiki_page_revisions", CLIPath: contextWikiPageRevisionsPath, PrimaryCLIPath: contextWikiPageRevisionsPath},
			Description: title,
			Interface:   contextCompositeInterface("调用 10780 " + contextWikiPageRevisionsTool + "，查询单个 Wiki 页面修订历史，空间管理员权限（KNOWLEDGE_MANAGE）与来源权限由服务端校验"),
			DryRun:      &contract.DryRunSpec{PreviewKind: contract.DryRunPreviewRequest},
			Pagination:  &contract.PaginationSpec{Kind: contract.PaginationKindCursor, CursorParameter: "after", MetaPath: contract.PaginationMetaPath, EndpointExhaustedPath: contract.PaginationExhaustedPath, NextTokenPath: contract.PaginationNextTokenPath},
			Parameters: []contract.ParamDecl{
				contextScopeParam(),
				{Name: "page-id", Property: "pageId", InterfaceType: "string", Required: contextBoolPtr(true), Description: flags[1].Usage},
				{Name: "after", Property: "after", InterfaceType: "string", Description: flags[2].Usage},
				{Name: "limit", Property: "limit", InterfaceType: "integer", Description: flags[3].Usage},
				{Name: "include-deleted", Property: "includeDeleted", InterfaceType: "boolean", Description: flags[4].Usage},
			},
			Selection: contract.SelectionSpec{
				AgentSummary: title,
				UseWhen:      []string{"查看单篇 Wiki 页面的历史修订记录、修改来源类型、修改人与可读版本清单时"},
				AvoidWhen:    []string{"读取指定历史版本完整正文使用 ec wiki revision；比较两个历史版本差异使用 ec wiki diff；查看整轮编译变更使用 ec wiki build-changes"},
				Examples:     examples,
			},
			Result: contextResultSpec([]contract.ResultOutcome{contract.ResultOutcomeSuccess, contract.ResultOutcomeFailure}, map[string]any{
				"contextSetId": contextLearningField("string", "知识空间 ID"),
				"pageId":       contextLearningField("string", "Wiki 页面 ID"),
				"complete":     contextLearningField("boolean", "历史列表是否已返回完毕"),
				"nextCursor":   map[string]any{"type": []string{"string", "null"}, "description": "下一页游标，原样传给 --after"},
				"revisions":    map[string]any{"type": "array", "description": "历史修订列表", "items": map[string]any{"type": "object", "additionalProperties": true}},
				"traceId":      contextLearningField("string", "服务端跟踪标识"),
				"tool":         contextLearningField("string", "dry-run 预览的 MCP 工具"),
				"arguments":    map[string]any{"type": "object", "description": "dry-run 请求参数", "additionalProperties": true},
				"executed":     contextLearningField("boolean", "是否调用远端"),
			}),
		},
		Validate: func(cmd *cobra.Command, args []string) error {
			if err := contextValidateScope(cmd, args); err != nil {
				return err
			}
			pageID, _ := cmd.Flags().GetString("page-id")
			if err := contextValidateWikiHistoryToken("page-id", strings.TrimSpace(pageID), 256); err != nil {
				return err
			}
			if cmd.Flags().Changed("after") {
				after, _ := cmd.Flags().GetString("after")
				if err := contextValidateWikiHistoryOptional("after", after, 1024); err != nil {
					return err
				}
			}
			if cmd.Flags().Changed("limit") {
				limit, _ := cmd.Flags().GetInt("limit")
				if limit < 1 || limit > contextWikiPageRevisionsMaxLimit {
					return apperrors.NewValidation(fmt.Sprintf("--limit 必须在 1–%d 之间", contextWikiPageRevisionsMaxLimit))
				}
			}
			return nil
		},
		ResultInvoke: func(c *corecmd.Ctx, args map[string]any) (output.CommandResult, error) {
			remote := map[string]any{
				"contextSetId": args["contextSetId"],
				"pageId":       args["pageId"],
			}
			if after, _ := args["after"].(string); after != "" {
				remote["after"] = after
			}
			if c.Command().Flags().Changed("limit") {
				limit, _ := c.Command().Flags().GetInt("limit")
				remote["limit"] = limit
			}
			if c.Command().Flags().Changed("include-deleted") {
				inc, _ := c.Command().Flags().GetBool("include-deleted")
				remote["includeDeleted"] = inc
			}
			if c.DryRun() || runtime.dryRun() {
				return contextWikiHistoryPreview(contextWikiPageRevisionsTool, remote), nil
			}
			return invokeContextWikiPageRevisions(c, runtime, remote)
		},
	})
}

func newContextWikiPageRevisionCommand(runtime *contextRuntime) *cobra.Command {
	title := "读取单个 Wiki 页面的指定历史修订正文与来源引用"
	long := "按知识空间 ID、页面 ID 和正整数修订版本号（来自 ec wiki revisions）读取历史正文（bodyMd）、修订元信息及来源引用（sources）（需空间管理员权限 KNOWLEDGE_MANAGE 与全部来源授权，普通成员或知识贡献者不可查询）。" +
		"若目标版本正文已被保留策略清理，服务端返回 WIKI_CONTENT_PURGED；CLI 严格保留该错误，绝不降级返回当前最新版正文。权限不足时直接返回 PERMISSION_DENIED。"
	examples := []string{
		"dws ec wiki revision --context-set <空间UUID> --page-id pid_xxxxxxxxxxxx --version 1 --format json",
	}
	flags := []corecmd.FlagSpec{
		contextScopeFlag(),
		contextRequiredFlag("page-id", "pageId", "目标 Wiki 页面 ID，如 pid_<12hex>（必填）"),
		contextRequiredFlag("version", "version", "目标历史修订版本号，正整数字符串，来自 ec wiki revisions（必填）"),
	}
	return newContextLeaf(corecmd.Spec{
		Use: "revision", Short: title, Long: long, Example: strings.Join(examples, "\n"),
		Flags: flags, Safety: contextReadSafety(), OutputRollout: output.RolloutUnifiedActive,
		Contract: corecmd.ContractDecl{
			Identity:    contract.ToolIdentitySpec{ProductID: "ec", Name: "wiki_page_revision", CanonicalPath: "ec.wiki_page_revision", CLIPath: contextWikiPageRevisionPath, PrimaryCLIPath: contextWikiPageRevisionPath},
			Description: title,
			Interface:   contextCompositeInterface("调用 10780 " + contextWikiPageRevisionTool + "，读取单个 Wiki 页面指定历史版本正文，空间管理员权限（KNOWLEDGE_MANAGE）与来源权限由服务端校验"),
			DryRun:      &contract.DryRunSpec{PreviewKind: contract.DryRunPreviewRequest},
			Parameters: []contract.ParamDecl{
				contextScopeParam(),
				{Name: "page-id", Property: "pageId", InterfaceType: "string", Required: contextBoolPtr(true), Description: flags[1].Usage},
				{Name: "version", Property: "version", InterfaceType: "string", Required: contextBoolPtr(true), Description: flags[2].Usage},
			},
			Selection: contract.SelectionSpec{
				AgentSummary: title,
				UseWhen:      []string{"读取 Wiki 页面某个历史版本的完整 Markdown 正文、来源引用和修订元信息时"},
				AvoidWhen:    []string{"读取当前最新版页面使用 ec read；对比两版差异使用 ec wiki diff；先查可用版本号使用 ec wiki revisions"},
				Examples:     examples,
			},
			Result: contextResultSpec([]contract.ResultOutcome{contract.ResultOutcomeSuccess, contract.ResultOutcomeFailure}, map[string]any{
				"contextSetId":    contextLearningField("string", "知识空间 ID"),
				"pageId":          contextLearningField("string", "Wiki 页面 ID"),
				"slug":            contextLearningField("string", "页面路径标识"),
				"revision":        map[string]any{"type": []string{"string", "integer"}, "description": "返回的修订版本号"},
				"bodyMd":          contextLearningField("string", "该历史版本的 Markdown 正文"),
				"sourceType":      contextLearningField("string", "修订来源类型（COMPILE、MANUAL_EDIT、ROLLBACK、DELETE）"),
				"actor":           map[string]any{"type": []string{"string", "object", "null"}, "description": "操作人信息"},
				"editedAt":        map[string]any{"type": []string{"string", "null"}, "description": "编辑时间"},
				"publishedAt":     map[string]any{"type": []string{"string", "null"}, "description": "发布时间"},
				"note":            map[string]any{"type": []string{"string", "null"}, "description": "修订说明"},
				"taskId":          map[string]any{"type": []string{"string", "null"}, "description": "关联编译或编辑任务 ID"},
				"parentRevision":  map[string]any{"type": []string{"string", "integer", "null"}, "description": "上一修订版本号"},
				"sourcesComplete": contextLearningField("boolean", "来源列表是否完整"),
				"sources":         map[string]any{"type": "array", "description": "该版本引用的来源列表", "items": map[string]any{"type": "object", "additionalProperties": true}},
				"traceId":         contextLearningField("string", "服务端跟踪标识"),
				"tool":            contextLearningField("string", "dry-run 预览的 MCP 工具"),
				"arguments":       map[string]any{"type": "object", "description": "dry-run 请求参数", "additionalProperties": true},
				"executed":        contextLearningField("boolean", "是否调用远端"),
			}),
		},
		Validate: func(cmd *cobra.Command, args []string) error {
			if err := contextValidateScope(cmd, args); err != nil {
				return err
			}
			pageID, _ := cmd.Flags().GetString("page-id")
			if err := contextValidateWikiHistoryToken("page-id", strings.TrimSpace(pageID), 256); err != nil {
				return err
			}
			version, _ := cmd.Flags().GetString("version")
			if !contextWikiHistoryPositiveInt(strings.TrimSpace(version)) {
				return apperrors.NewValidation("--version 必须为正整数修订号（例如 1）")
			}
			return nil
		},
		ResultInvoke: func(c *corecmd.Ctx, args map[string]any) (output.CommandResult, error) {
			remote := map[string]any{
				"contextSetId": args["contextSetId"],
				"pageId":       args["pageId"],
				"version":      args["version"],
			}
			if c.DryRun() || runtime.dryRun() {
				return contextWikiHistoryPreview(contextWikiPageRevisionTool, remote), nil
			}
			return invokeContextWikiPageRevision(c, runtime, remote)
		},
	})
}

func newContextWikiPageDiffCommand(runtime *contextRuntime) *cobra.Command {
	title := "对比单个 Wiki 页面两个历史版本之间的正文差异与来源"
	long := "按知识空间 ID、页面 ID 和两个正整数修订号（--from、--to）对比页面差异，返回 diff、truncated 及两版并集 sources（需空间管理员权限 KNOWLEDGE_MANAGE 与两版全部来源授权，普通成员或知识贡献者不可查询）。" +
		"任一版本正文已被清理（WIKI_CONTENT_PURGED）或当前身份缺少空间管理员权限或无权访问任一版本来源（PERMISSION_DENIED）时，严格返回上游错误，绝不降级为空差异。"
	examples := []string{
		"dws ec wiki diff --context-set <空间UUID> --page-id pid_xxxxxxxxxxxx --from 1 --to 2 --format json",
	}
	flags := []corecmd.FlagSpec{
		contextScopeFlag(),
		contextRequiredFlag("page-id", "pageId", "目标 Wiki 页面 ID，如 pid_<12hex>（必填）"),
		contextRequiredFlag("from", "from", "起始修订版本号，正整数字符串（必填）"),
		contextRequiredFlag("to", "to", "目标修订版本号，正整数字符串（必填）"),
	}
	return newContextLeaf(corecmd.Spec{
		Use: "diff", Short: title, Long: long, Example: strings.Join(examples, "\n"),
		Flags: flags, Safety: contextReadSafety(), OutputRollout: output.RolloutUnifiedActive,
		Contract: corecmd.ContractDecl{
			Identity:    contract.ToolIdentitySpec{ProductID: "ec", Name: "wiki_page_diff", CanonicalPath: "ec.wiki_page_diff", CLIPath: contextWikiPageDiffPath, PrimaryCLIPath: contextWikiPageDiffPath},
			Description: title,
			Interface:   contextCompositeInterface("调用 10780 " + contextWikiPageDiffTool + "，比较单个 Wiki 页面两个修订版本差异，空间管理员权限（KNOWLEDGE_MANAGE）与两版来源权限由服务端校验"),
			DryRun:      &contract.DryRunSpec{PreviewKind: contract.DryRunPreviewRequest},
			Parameters: []contract.ParamDecl{
				contextScopeParam(),
				{Name: "page-id", Property: "pageId", InterfaceType: "string", Required: contextBoolPtr(true), Description: flags[1].Usage},
				{Name: "from", Property: "from", InterfaceType: "string", Required: contextBoolPtr(true), Description: flags[2].Usage},
				{Name: "to", Property: "to", InterfaceType: "string", Required: contextBoolPtr(true), Description: flags[3].Usage},
			},
			Selection: contract.SelectionSpec{
				AgentSummary: title,
				UseWhen:      []string{"定位 Wiki 页面在两次修订之间具体改动了哪些段落以及对应来源依据时"},
				AvoidWhen:    []string{"先查可用版本号使用 ec wiki revisions；读取单版完整正文使用 ec wiki revision；查看整轮编译改动页面列表使用 ec wiki build-changes"},
				Examples:     examples,
			},
			Result: contextResultSpec([]contract.ResultOutcome{contract.ResultOutcomeSuccess, contract.ResultOutcomeFailure}, map[string]any{
				"contextSetId":    contextLearningField("string", "知识空间 ID"),
				"pageId":          contextLearningField("string", "Wiki 页面 ID"),
				"slug":            contextLearningField("string", "页面路径标识"),
				"from":            map[string]any{"type": []string{"string", "integer"}, "description": "起始修订版本号"},
				"to":              map[string]any{"type": []string{"string", "integer"}, "description": "目标修订版本号"},
				"diff":            contextLearningField("string", "两版本之间的正文差异内容"),
				"truncated":       contextLearningField("boolean", "差异内容是否被截断"),
				"sourcesComplete": contextLearningField("boolean", "两版并集来源列表是否完整"),
				"sources":         map[string]any{"type": "array", "description": "两版本去重并集的来源列表", "items": map[string]any{"type": "object", "additionalProperties": true}},
				"traceId":         contextLearningField("string", "服务端跟踪标识"),
				"tool":            contextLearningField("string", "dry-run 预览的 MCP 工具"),
				"arguments":       map[string]any{"type": "object", "description": "dry-run 请求参数", "additionalProperties": true},
				"executed":        contextLearningField("boolean", "是否调用远端"),
			}),
		},
		Validate: func(cmd *cobra.Command, args []string) error {
			if err := contextValidateScope(cmd, args); err != nil {
				return err
			}
			pageID, _ := cmd.Flags().GetString("page-id")
			if err := contextValidateWikiHistoryToken("page-id", strings.TrimSpace(pageID), 256); err != nil {
				return err
			}
			from, _ := cmd.Flags().GetString("from")
			if !contextWikiHistoryPositiveInt(strings.TrimSpace(from)) {
				return apperrors.NewValidation("--from 必须为正整数修订号（例如 1）")
			}
			to, _ := cmd.Flags().GetString("to")
			if !contextWikiHistoryPositiveInt(strings.TrimSpace(to)) {
				return apperrors.NewValidation("--to 必须为正整数修订号（例如 2）")
			}
			return nil
		},
		ResultInvoke: func(c *corecmd.Ctx, args map[string]any) (output.CommandResult, error) {
			remote := map[string]any{
				"contextSetId": args["contextSetId"],
				"pageId":       args["pageId"],
				"from":         args["from"],
				"to":           args["to"],
			}
			if c.DryRun() || runtime.dryRun() {
				return contextWikiHistoryPreview(contextWikiPageDiffTool, remote), nil
			}
			return invokeContextWikiPageDiff(c, runtime, remote)
		},
	})
}

func contextValidateWikiHistoryToken(flagName, value string, maxLen int) error {
	if value == "" || len(value) > maxLen || strings.IndexFunc(value, unicode.IsControl) >= 0 {
		return apperrors.NewValidation(fmt.Sprintf("--%s 必须为 1–%d 字节且不包含控制字符", flagName, maxLen))
	}
	return nil
}

func contextValidateWikiHistoryOptional(flagName, value string, maxLen int) error {
	if len(value) > maxLen || strings.IndexFunc(value, unicode.IsControl) >= 0 {
		return apperrors.NewValidation(fmt.Sprintf("--%s 包含无效控制字符或超过 %d 字节上限", flagName, maxLen))
	}
	return nil
}

func contextWikiHistoryPositiveInt(value string) bool {
	if value == "" || len(value) > 18 {
		return false
	}
	for _, r := range value {
		if r < '0' || r > '9' {
			return false
		}
	}
	n, err := strconv.Atoi(value)
	return err == nil && n > 0
}

func contextWikiHistoryPreview(tool string, args map[string]any) output.CommandResult {
	return output.Success(map[string]any{
		"contextSetId": args["contextSetId"],
		"tool":         tool,
		"arguments":    args,
		"executed":     false,
	}, output.WithDryRun())
}

func contextWikiHistoryInvoke(c *corecmd.Ctx, runtime *contextRuntime, tool string, remote map[string]any) (map[string]any, error) {
	id := stringMapValue(remote, "contextSetId")
	session, err := runtime.session(c.Command().Context(), contextSourceMCPID, []string{id})
	if err != nil {
		return nil, err
	}
	receipt, err := session.call(c.Command().Context(), tool, remote)
	if err != nil {
		var typed *apperrors.Error
		if errors.As(err, &typed) {
			if typed.Reason == "published_mcp_tool_not_found" {
				return nil, apperrors.NewDiscovery(
					fmt.Sprintf("当前已发布的 MCP %s 尚未开放 %s 工具，请求尚未发送", contextSourceMCPID, tool),
					apperrors.WithReason("context_wiki_history_contract_unavailable"),
					apperrors.WithExecutionStarted(false),
					apperrors.WithActions("dws mcp published tools "+contextSourceMCPID+" --format json"),
				)
			}
			if typed.ServerDiag.ServerErrorCode == "NOT_FOUND" {
				copyErr := *typed
				copyErr.Cause = err
				copyErr.Actions = []string{"dws ec ls --format json"}
				return nil, &copyErr
			}
		}
		return nil, err
	}
	return receipt, nil
}

func invokeContextWikiBuildChanges(c *corecmd.Ctx, runtime *contextRuntime, remote map[string]any) (output.CommandResult, error) {
	receipt, err := contextWikiHistoryInvoke(c, runtime, contextWikiBuildChangesTool, remote)
	if err != nil {
		return nil, err
	}
	id := stringMapValue(remote, "contextSetId")
	wantTask := stringMapValue(remote, "taskId")
	gotTask := stringMapValue(receipt, "taskId")
	version := stringMapValue(receipt, "version")
	changeStatus := stringMapValue(receipt, "changeStatus")
	if !contextWikiSpaceIDMatches(id, receipt) || gotTask != wantTask || changeStatus == "" || (version != "" && version != contextWikiBuildChangesVersion) {
		return nil, apperrors.NewAPI("Wiki 编译变更清单回执缺少有效字段、空间或任务标识不匹配",
			apperrors.WithReason("context_wiki_build_changes_receipt_mismatch"),
			apperrors.WithTraceID(contextBusinessTraceID(receipt)))
	}
	out := maps.Clone(receipt)
	if stringMapValue(out, "contextSetId") == "" {
		out["contextSetId"] = id
	}
	reqOffset := 0
	if parsed, ok := contextWikiAnyInt(remote["offset"]); ok && parsed >= 0 {
		reqOffset = parsed
	}
	hasPagMeta, hasMore, nextToken, nextCmd, err := contextWikiBuildChangesPagination(id, wantTask, reqOffset, out)
	if err != nil {
		return nil, err
	}
	summary := contextWikiBuildChangesSummary(out, nextCmd)
	out["summary"] = summary
	if !hasPagMeta {
		return output.Success(out), nil
	}
	return output.Success(out, output.WithMeta(&output.Meta{
		Pagination: &output.Pagination{
			EndpointExhausted: !hasMore,
			NextToken:         nextToken,
			Pages:             1,
		},
	})), nil
}

func contextWikiBuildChangesPagination(id, task string, reqOffset int, receipt map[string]any) (hasPagMeta bool, hasMore bool, nextToken string, nextCmd string, err error) {
	changeStatus := stringMapValue(receipt, "changeStatus")
	rawPag, hasPag := receipt["pagination"]
	switch changeStatus {
	case "UNAVAILABLE", "LEGACY_UNTRACKED":
		if !hasPag || rawPag == nil {
			return false, false, "", "", nil
		}
		pag, ok := rawPag.(map[string]any)
		if !ok {
			return false, false, "", "", contextWikiBuildChangesPaginationError(receipt, reqOffset, "Wiki 编译变更清单回执的 pagination 字段类型无效")
		}
		rawMore, existsMore := pag["hasMore"]
		if !existsMore || rawMore == nil {
			return false, false, "", "", contextWikiBuildChangesPaginationError(receipt, reqOffset, "Wiki 编译变更清单回执缺少有效的布尔字段 pagination.hasMore")
		}
		more, okMore := rawMore.(bool)
		if !okMore {
			return false, false, "", "", contextWikiBuildChangesPaginationError(receipt, reqOffset, "Wiki 编译变更清单回执的 pagination.hasMore 字段类型无效")
		}
		if more {
			return false, false, "", "", contextWikiBuildChangesPaginationError(receipt, reqOffset, "changeStatus="+changeStatus+" 无变更清单，不能声明 pagination.hasMore=true")
		}
		if err := contextWikiValidateOptionalBuildChangesWindow(receipt, pag, reqOffset, false); err != nil {
			return false, false, "", "", err
		}
		return false, false, "", "", nil
	case "ZERO_CHANGE":
		if !hasPag || rawPag == nil {
			return true, false, "", "", nil
		}
		pag, ok := rawPag.(map[string]any)
		if !ok {
			return false, false, "", "", contextWikiBuildChangesPaginationError(receipt, reqOffset, "Wiki 编译变更清单回执的 pagination 字段类型无效")
		}
		rawMore, existsMore := pag["hasMore"]
		if !existsMore || rawMore == nil {
			return false, false, "", "", contextWikiBuildChangesPaginationError(receipt, reqOffset, "Wiki 编译变更清单回执缺少有效的布尔字段 pagination.hasMore")
		}
		more, okMore := rawMore.(bool)
		if !okMore {
			return false, false, "", "", contextWikiBuildChangesPaginationError(receipt, reqOffset, "Wiki 编译变更清单回执的 pagination.hasMore 字段类型无效")
		}
		if more {
			return false, false, "", "", contextWikiBuildChangesPaginationError(receipt, reqOffset, "changeStatus=ZERO_CHANGE 已确认零改动，不能声明 pagination.hasMore=true")
		}
		if err := contextWikiValidateOptionalBuildChangesWindow(receipt, pag, reqOffset, false); err != nil {
			return false, false, "", "", err
		}
		return true, false, "", "", nil
	default:
		if !hasPag || rawPag == nil {
			return false, false, "", "", contextWikiBuildChangesPaginationError(receipt, reqOffset, "Wiki 编译变更清单（changeStatus="+changeStatus+"）缺少有效的 pagination 分页对象")
		}
		pag, ok := rawPag.(map[string]any)
		if !ok {
			return false, false, "", "", contextWikiBuildChangesPaginationError(receipt, reqOffset, "Wiki 编译变更清单回执的 pagination 字段类型无效")
		}
		rawMore, existsMore := pag["hasMore"]
		if !existsMore || rawMore == nil {
			return false, false, "", "", contextWikiBuildChangesPaginationError(receipt, reqOffset, "Wiki 编译变更清单回执缺少有效的布尔字段 pagination.hasMore")
		}
		more, okMore := rawMore.(bool)
		if !okMore {
			return false, false, "", "", contextWikiBuildChangesPaginationError(receipt, reqOffset, "Wiki 编译变更清单回执的 pagination.hasMore 字段类型无效")
		}
		if !more {
			if err := contextWikiValidateOptionalBuildChangesWindow(receipt, pag, reqOffset, true); err != nil {
				return false, false, "", "", err
			}
			return true, false, "", "", nil
		}
		offset, okOff := contextWikiAnyInt(pag["offset"])
		limit, okLim := contextWikiAnyInt(pag["limit"])
		if !okOff || !okLim || offset < 0 || limit <= 0 {
			return false, false, "", "", contextWikiBuildChangesPaginationError(receipt, reqOffset, "Wiki 编译变更清单回执声明 hasMore=true 但缺少有效的整数分页 offset/limit")
		}
		if offset != reqOffset {
			return false, false, "", "", contextWikiBuildChangesPaginationError(receipt, reqOffset, "Wiki 编译变更清单回执的 pagination.offset 与请求偏移不一致")
		}
		nextOffset64 := int64(offset) + int64(limit)
		if nextOffset64 <= int64(reqOffset) || nextOffset64 <= int64(offset) || int64(int(nextOffset64)) != nextOffset64 {
			return false, false, "", "", contextWikiBuildChangesPaginationError(receipt, reqOffset, "Wiki 编译变更清单回执的分页偏移未严格前进，无法继续翻页")
		}
		nextOffset := int(nextOffset64)
		nextToken = strconv.Itoa(nextOffset)
		if contextRecoverySafeID(id) && helpers.ShellQuoteArg(task) == task {
			nextCmd = fmt.Sprintf(
				"dws %s --context-set %s --task-id %s --limit %d --offset %d --format json",
				contextWikiBuildChangesPath, id, task, limit, nextOffset,
			)
		}
		return true, true, nextToken, nextCmd, nil
	}
}

func contextWikiValidateOptionalBuildChangesWindow(receipt, pag map[string]any, reqOffset int, checkOffsetMatch bool) error {
	if rawOff, exists := pag["offset"]; exists && rawOff != nil {
		off, ok := contextWikiAnyInt(rawOff)
		if !ok || off < 0 {
			return contextWikiBuildChangesPaginationError(receipt, reqOffset, "Wiki 编译变更清单回执的 pagination.offset 字段值非法")
		}
		if checkOffsetMatch && off != reqOffset {
			return contextWikiBuildChangesPaginationError(receipt, reqOffset, "Wiki 编译变更清单回执的 pagination.offset 与请求偏移不一致")
		}
	}
	if rawLim, exists := pag["limit"]; exists && rawLim != nil {
		lim, ok := contextWikiAnyInt(rawLim)
		if !ok || lim <= 0 {
			return contextWikiBuildChangesPaginationError(receipt, reqOffset, "Wiki 编译变更清单回执的 pagination.limit 字段值非法")
		}
	}
	return nil
}

func contextWikiBuildChangesPaginationError(receipt map[string]any, reqOffset int, message string) error {
	details := map[string]any{
		"mcp_tool":      contextWikiBuildChangesTool,
		"changeStatus":  stringMapValue(receipt, "changeStatus"),
		"requestOffset": reqOffset,
	}
	if raw, exists := receipt["pagination"]; exists {
		details["pagination"] = raw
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

func contextWikiBuildChangesSummary(receipt map[string]any, nextCmd string) map[string]any {
	changeStatus := stringMapValue(receipt, "changeStatus")
	publishOutcome := stringMapValue(receipt, "publishOutcome")
	zeroChangeConfirmed := changeStatus == "ZERO_CHANGE"

	hasPublishedVersion := false
	if raw, ok := receipt["publishedVersion"]; ok && raw != nil {
		hasPublishedVersion = strings.TrimSpace(fmt.Sprint(raw)) != ""
	}
	retainedPreserved := false
	if retained, ok := receipt["retainedOnFailure"].(map[string]any); ok {
		retainedPreserved, _ = retained["scopePublishedVersionPreserved"].(bool)
	}

	versionStatus := "unknown"
	versionNote := ""
	switch {
	case hasPublishedVersion:
		versionStatus = "known"
	case publishOutcome == "RETAINED_PREVIOUS" || retainedPreserved:
		versionStatus = "retained_previous_unknown"
		versionNote = "本轮发布未生效，已保留旧版，版本号未知（未代填当前版本）"
	case zeroChangeConfirmed:
		versionStatus = "zero_change_no_publish"
		versionNote = "本轮确认零改动，未产生新发布版本"
	case changeStatus == "UNAVAILABLE":
		versionNote = "变更清单暂不可用，不表示零改动"
	case changeStatus == "LEGACY_UNTRACKED":
		versionNote = "该任务早于变更追踪上线，无变更清单，不表示零改动"
	}

	concurrentEdits, _ := receipt["concurrentManualEdits"].([]any)
	failedPages, _ := receipt["failedPages"].([]any)
	summary := map[string]any{
		"zeroChangeConfirmed":      zeroChangeConfirmed,
		"publishedVersionStatus":   versionStatus,
		"hasConcurrentManualEdits": len(concurrentEdits) > 0,
		"hasFailedPages":           len(failedPages) > 0,
	}
	if versionNote != "" {
		summary["publishedVersionNote"] = versionNote
	}
	if nextCmd != "" {
		summary["nextCommand"] = nextCmd
	}
	return summary
}

func contextWikiJSONNumberInt64(raw json.Number) (int64, bool) {
	// MCP/HSF 可能把整数分页偏移或版本号编码为 0.0 / 1.0。仅剥离全零小数部分，避免浮点精度损失。
	text := strings.TrimSpace(raw.String())
	if whole, fraction, decimal := strings.Cut(text, "."); decimal {
		if fraction == "" || strings.Trim(fraction, "0") != "" {
			return 0, false
		}
		text = whole
	}
	n, err := strconv.ParseInt(text, 10, 64)
	return n, err == nil
}

func contextWikiAnyInt(raw any) (int, bool) {
	switch v := raw.(type) {
	case int:
		return v, true
	case int64:
		return int(v), true
	case float64:
		return int(v), float64(int(v)) == v
	case json.Number:
		n, ok := contextWikiJSONNumberInt64(v)
		return int(n), ok
	default:
		return 0, false
	}
}

func invokeContextWikiPageRevisions(c *corecmd.Ctx, runtime *contextRuntime, remote map[string]any) (output.CommandResult, error) {
	receipt, err := contextWikiHistoryInvoke(c, runtime, contextWikiPageRevisionsTool, remote)
	if err != nil {
		return nil, err
	}
	wantSpace := stringMapValue(remote, "contextSetId")
	wantPage := stringMapValue(remote, "pageId")
	revisions, ok := receipt["revisions"].([]any)
	if !ok || !contextWikiSpaceIDMatches(wantSpace, receipt) || !contextWikiPageIDFieldMatches(wantSpace, wantPage, receipt) {
		return nil, apperrors.NewAPI("Wiki 页面历史列表回执缺少 revisions 集合或空间/页面标识不匹配",
			apperrors.WithReason("context_wiki_history_invalid_response"),
			apperrors.WithTraceID(contextBusinessTraceID(receipt)))
	}
	var nextCursor string
	if rawCursor, exists := receipt["nextCursor"]; exists && rawCursor != nil {
		s, ok := rawCursor.(string)
		if !ok || (s != "" && strings.TrimSpace(s) == "") {
			return nil, contextWikiRevisionsPaginationError(receipt, "Wiki 页面历史列表回执的 nextCursor 格式无效")
		}
		nextCursor = s
	}
	hasComplete := false
	complete := false
	if rawComplete, exists := receipt["complete"]; exists {
		b, ok := rawComplete.(bool)
		if !ok {
			return nil, contextWikiRevisionsPaginationError(receipt, "Wiki 页面历史列表回执的 complete 字段类型无效")
		}
		complete = b
		hasComplete = true
	}
	switch {
	case !hasComplete && nextCursor == "":
		return nil, contextWikiRevisionsPaginationError(receipt, "Wiki 页面历史列表回执同时缺少 complete 与 nextCursor，无法确认分页终点")
	case hasComplete && !complete && nextCursor == "":
		return nil, contextWikiRevisionsPaginationError(receipt, "Wiki 页面历史列表回执声明 complete=false 但缺少 nextCursor")
	case hasComplete && complete && nextCursor != "":
		return nil, contextWikiRevisionsPaginationError(receipt, "Wiki 页面历史列表回执同时声明 complete=true 且返回了 nextCursor")
	}
	if reqAfter, _ := remote["after"].(string); nextCursor != "" && reqAfter != "" && nextCursor == reqAfter {
		return nil, contextWikiRevisionsPaginationError(receipt, "Wiki 页面历史列表回执的 nextCursor 未前进")
	}
	out := maps.Clone(receipt)
	if stringMapValue(out, "contextSetId") == "" {
		out["contextSetId"] = wantSpace
	}
	if stringMapValue(out, "pageId") == "" {
		out["pageId"] = wantPage
	}
	exhausted := nextCursor == ""
	return output.Success(out, output.WithMeta(&output.Meta{
		Count: output.NewCount(len(revisions)),
		Pagination: &output.Pagination{
			EndpointExhausted: exhausted,
			NextToken:         nextCursor,
			Pages:             1,
			Items:             len(revisions),
		},
	})), nil
}

func contextWikiRevisionsPaginationError(receipt map[string]any, message string) error {
	details := map[string]any{"mcp_tool": contextWikiPageRevisionsTool}
	if raw, exists := receipt["complete"]; exists {
		details["complete"] = raw
	}
	if raw, exists := receipt["nextCursor"]; exists {
		details["nextCursor"] = raw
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

func invokeContextWikiPageRevision(c *corecmd.Ctx, runtime *contextRuntime, remote map[string]any) (output.CommandResult, error) {
	receipt, err := contextWikiHistoryInvoke(c, runtime, contextWikiPageRevisionTool, remote)
	if err != nil {
		return nil, err
	}
	wantSpace := stringMapValue(remote, "contextSetId")
	wantPage := stringMapValue(remote, "pageId")
	_, hasBody := receipt["bodyMd"].(string)
	wantRev, okWant := contextWikiRevisionInt64(remote["version"])
	gotRev, okGot := contextWikiRevisionInt64(receipt["revision"])
	if !hasBody || !okWant || !okGot || gotRev != wantRev ||
		!contextWikiSpaceIDMatches(wantSpace, receipt) ||
		!contextWikiPageIDFieldMatches(wantSpace, wantPage, receipt) {
		return nil, apperrors.NewAPI("Wiki 历史修订详情回执缺少有效正文或空间/页面/修订标识不匹配",
			apperrors.WithReason("context_wiki_history_invalid_response"),
			apperrors.WithTraceID(contextBusinessTraceID(receipt)))
	}
	out := maps.Clone(receipt)
	if stringMapValue(out, "contextSetId") == "" {
		out["contextSetId"] = wantSpace
	}
	if stringMapValue(out, "pageId") == "" {
		out["pageId"] = wantPage
	}
	return output.Success(out), nil
}

func invokeContextWikiPageDiff(c *corecmd.Ctx, runtime *contextRuntime, remote map[string]any) (output.CommandResult, error) {
	receipt, err := contextWikiHistoryInvoke(c, runtime, contextWikiPageDiffTool, remote)
	if err != nil {
		return nil, err
	}
	wantSpace := stringMapValue(remote, "contextSetId")
	wantPage := stringMapValue(remote, "pageId")
	_, hasDiff := receipt["diff"].(string)
	wantFrom, okWantFrom := contextWikiRevisionInt64(remote["from"])
	wantTo, okWantTo := contextWikiRevisionInt64(remote["to"])
	if !hasDiff ||
		!okWantFrom || !okWantTo ||
		!contextWikiOptionalRevisionMatches(receipt["from"], wantFrom) ||
		!contextWikiOptionalRevisionMatches(receipt["to"], wantTo) ||
		!contextWikiSpaceIDMatches(wantSpace, receipt) ||
		!contextWikiPageIDFieldMatches(wantSpace, wantPage, receipt) {
		return nil, apperrors.NewAPI("Wiki 页面版本差异回执缺少有效差异内容或空间/页面/版本标识不匹配",
			apperrors.WithReason("context_wiki_history_invalid_response"),
			apperrors.WithTraceID(contextBusinessTraceID(receipt)))
	}
	out := maps.Clone(receipt)
	if stringMapValue(out, "contextSetId") == "" {
		out["contextSetId"] = wantSpace
	}
	if stringMapValue(out, "pageId") == "" {
		out["pageId"] = wantPage
	}
	return output.Success(out), nil
}

func contextWikiSpaceIDMatches(want string, receipt map[string]any) bool {
	raw, exists := receipt["contextSetId"]
	if !exists || raw == nil {
		return true
	}
	got, ok := raw.(string)
	if !ok {
		return false
	}
	got = strings.TrimSpace(got)
	return got == "" || got == want
}

func contextWikiPageIDFieldMatches(wantSpace, wantPage string, receipt map[string]any) bool {
	raw, exists := receipt["pageId"]
	if !exists || raw == nil {
		return true
	}
	got, ok := raw.(string)
	if !ok {
		return false
	}
	return contextWikiPageIDMatches(wantSpace, wantPage, strings.TrimSpace(got))
}

func contextWikiRevisionInt64(raw any) (int64, bool) {
	if raw == nil {
		return 0, false
	}
	switch v := raw.(type) {
	case string:
		trimmed := strings.TrimSpace(v)
		if trimmed == "" {
			return 0, false
		}
		if n, err := strconv.ParseInt(trimmed, 10, 64); err == nil {
			return n, n > 0
		}
		n, ok := contextWikiJSONNumberInt64(json.Number(trimmed))
		return n, ok && n > 0
	case json.Number:
		n, ok := contextWikiJSONNumberInt64(v)
		return n, ok && n > 0
	case int:
		return int64(v), v > 0
	case int64:
		return v, v > 0
	case float64:
		if v <= 0 || float64(int64(v)) != v {
			return 0, false
		}
		return int64(v), true
	default:
		return 0, false
	}
}

func contextWikiOptionalRevisionMatches(raw any, want int64) bool {
	if raw == nil {
		return true
	}
	if s, ok := raw.(string); ok && strings.TrimSpace(s) == "" {
		return true
	}
	got, ok := contextWikiRevisionInt64(raw)
	return ok && got == want
}

func contextWikiRevisionString(raw any) string {
	n, ok := contextWikiRevisionInt64(raw)
	if !ok {
		return ""
	}
	return strconv.FormatInt(n, 10)
}

func contextWikiPageIDMatches(wantSpace, want, got string) bool {
	if got == "" || got == want {
		return true
	}
	// Only normalize an explicit dsc_<uuid>_pid_<12hex> navigation selector for the requested space UUID.
	if !contextWikiSpaceUUIDPattern.MatchString(wantSpace) || !contextWikiCanonicalPageIDPattern.MatchString(got) {
		return false
	}
	return want == "dsc_"+wantSpace+"_"+got
}
