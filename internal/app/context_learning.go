// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package app

import (
	"strings"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd/contract"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
	"github.com/google/uuid"
	"github.com/spf13/cobra"
)

const (
	contextItemProgressTool = "context_item_progress"
	contextItemSourceFilter = "传接入回执或来源列表中的 sourceScopeId。Dataset 用于知识库、目录、会话等聚合来源的下级条目；查独立文件或单篇文档时省略"
)

type contextLearningRead struct {
	name, path, tool, title, description, example string
	flags                                         []corecmd.FlagSpec
	properties                                    map[string]any
	page                                          string
}

func contextLearningScopeFlags(sourceUsage string) []corecmd.FlagSpec {
	return []corecmd.FlagSpec{
		{Name: "source-id", Usage: sourceUsage, Trim: true, OmitEmpty: true, Bind: "sourceScopeId"},
		{Name: "expected-learning-generation", Usage: "按学习代次筛选时传服务端返回的真实代次", Kind: corecmd.KindInt, Bind: "expectedLearningGeneration"},
		{Name: "algorithm-id", Usage: "明确查询的算法 ID（可选）", Trim: true, OmitEmpty: true, Bind: "algorithmId"},
	}
}

func contextIsDatasetID(id string) bool {
	return len(id) == 36 && uuid.Validate(id) == nil
}

func contextLearningPageFlags() []corecmd.FlagSpec {
	return []corecmd.FlagSpec{
		{Name: "cursor", Usage: "上一页原样返回的游标；不可跨空间、来源、筛选或代次复用", OmitEmpty: true, Bind: "cursor"},
		{Name: "page-size", Usage: "本页大小，1 至 100", Kind: corecmd.KindInt, Default: "20", Bind: "pageSize"},
	}
}

func contextLearningField(kind, description string) map[string]any {
	return map[string]any{"type": kind, "description": description}
}

func newContextRuntimeGetCommand(runtime *contextRuntime) *cobra.Command {
	flags := []corecmd.FlagSpec{
		{Name: "view", Usage: "metadata 读取元数据（默认），runtime 分页读取运行态", Default: "metadata", Enum: []string{"metadata", "runtime"}, Bind: "localView"},
	}
	flags = append(flags, contextLearningPageFlags()...)
	return newContextLearningRead(runtime, contextLearningRead{
		name: "set_get", path: "ec stat", tool: "context_set_runtime_get", title: "查看空间元数据或运行状态", page: "runtime",
		description: "默认读取空间元数据。空间说明从 data.description 读取，兼容服务端返回的 ext.remark。保留服务端返回的 wikiLearningInstructions，便于核对 Wiki 学习规则。generation 以服务端回执为准，Dataset 空间可省略该字段。--view runtime 读取原生运行态，存在游标时按页读取；查看来源用 ec source ls，查看条目进度用 ec item status --scope space。",
		example:     "dws ec stat --context-set <空间ID> --view runtime", flags: flags,
		properties: map[string]any{
			"contextSetId":      contextLearningField("string", "所查知识空间 ID"),
			"name":              contextLearningField("string", "知识空间名称"),
			"description":       contextLearningField("string", "metadata 视图的空间说明。服务端仅返回 ext.remark 时取该值；未提供说明时可省略"),
			"generation":        contextLearningField("integer", "metadata 视图的服务端配置代次"),
			"spaceType":         contextLearningField("string", "服务端返回的实际空间类型"),
			"learningMethods":   map[string]any{"type": "array", "description": "当前配置的学习方式", "items": map[string]any{"type": "string"}},
			"allowedActions":    map[string]any{"type": "array", "description": "当前身份可在此空间执行的操作", "items": map[string]any{"type": "string"}},
			"isOwner":           contextLearningField("boolean", "当前身份是否为空间所有者"),
			"capabilities":      map[string]any{"type": "object", "description": "空间能力状态，包括图谱可用性", "additionalProperties": true},
			contextWikiRulesKey: map[string]any{"type": []string{"object", "null"}, "description": "有配置权限时可读的 Wiki 学习规则。服务端可省略或返回 null"},
			"refreshPolicies":   map[string]any{"type": "array", "description": "metadata 视图的分类刷新策略", "items": map[string]any{"type": "object", "additionalProperties": true}},
			"runtimeScope":      contextLearningField("string", "SPACE 或 SOURCE_PAGE；不能把来源窗口当成全部空间"),
			"algorithms":        map[string]any{"type": "array", "description": "当前窗口的原始算法运行态", "items": map[string]any{"type": "object", "additionalProperties": true}},
		},
	})
}

func newContextItemProgressCommand(runtime *contextRuntime) *cobra.Command {
	flags := append(contextLearningScopeFlags("接入回执或来源列表返回的 sourceScopeId，可用于查询单文件或聚合来源的学习进度"), corecmd.FlagSpec{Name: "scope", Usage: "source 要求 --source-id；space 汇总整个空间，不能传来源和学习代次", Default: "source", Enum: []string{"source", "space"}, Bind: "localScope"})
	return newContextLearningRead(runtime, contextLearningRead{
		name: "item_progress", path: "ec item status", tool: contextItemProgressTool, title: "查看来源学习进度或空间汇总", flags: flags,
		description: "读取指定来源的学习条目进度，默认 source 范围必须传 --source-id。使用 --scope space 获取空间汇总及逐来源进度。已启用图谱的空间可使用 --scope space --algorithm-id graph 回读空间级图谱学习状态（仅反映空间级构建，不代表单文件可查）。确认图谱可查询时，再检查 ec ls 返回的 capabilities.graph。未知计数保留 null，不把受理或部分统计当作完成。",
		example:     "dws ec item status --context-set <空间ID> --scope space",
		properties: map[string]any{
			"contextSetId":      contextLearningField("string", "知识空间 ID"),
			"sourceScopeId":     contextLearningField("string", "单来源查询时的真实来源 ID"),
			"learningMethods":   map[string]any{"type": "array", "description": "空间汇总涉及的学习方式", "items": map[string]any{"type": "string"}},
			"methodProgress":    map[string]any{"type": "object", "description": "按学习方式（如 graph）返回的进度明细", "additionalProperties": true},
			"processingStatus":  contextLearningField("string", "服务端真实处理状态"),
			"expectedItemCount": map[string]any{"type": []string{"integer", "null"}, "description": "预期条目数；未知时保留 null"},
			"receivedItemCount": map[string]any{"type": []string{"integer", "null"}, "description": "已接收条目数；未知时保留 null"},
			"pendingItemCount":  map[string]any{"type": []string{"integer", "null"}, "description": "待处理条目数；未知时保留 null"},
			"sources":           map[string]any{"type": "array", "description": "空间汇总中的逐来源进度；未知计数原样保留", "items": map[string]any{"type": "object", "additionalProperties": true}},
		},
	})
}

func newContextItemListCommand(runtime *contextRuntime) *cobra.Command {
	flags := append(contextLearningScopeFlags(contextItemSourceFilter), contextLearningPageFlags()...)
	flags = append(flags,
		corecmd.FlagSpec{Name: "item-pipeline", Usage: "处理状态；ALL 不包含忽略项", Enum: []string{"ACTIVE", "COMPLETED", "FAILED", "UNSUPPORTED", "IGNORED", "ALL"}, OmitEmpty: true, Bind: "itemPipeline"},
		corecmd.FlagSpec{Name: "name", Usage: "按条目名称包含匹配筛选", Trim: true, OmitEmpty: true, Bind: "name"},
	)
	return newContextLearningRead(runtime, contextLearningRead{
		name: "item_list", path: "ec item ls", tool: "context_item_list", title: "列出空间或来源学习条目", page: "items", flags: flags,
		description: "分页列出空间条目，可按处理状态和名称筛选。Dataset 独立文件或单篇文档可通过 --name 从空间列表定位。查看知识库、目录或会话的下级条目时才按聚合来源加 --source-id。续页使用 meta.pagination.next_token，代次变化后从第一页重读。",
		example:     "dws ec item ls --context-set <空间ID> --name <文件名>",
		properties: map[string]any{
			"items":              map[string]any{"type": "array", "description": "本页学习条目及原始状态", "items": map[string]any{"type": "object", "additionalProperties": true}},
			"learningGeneration": contextLearningField("integer", "本页对应的真实学习代次"),
		},
	})
}

func newContextItemGetCommand(runtime *contextRuntime) *cobra.Command {
	flags := append(contextLearningScopeFlags(contextItemSourceFilter), corecmd.FlagSpec{Name: "item-id", Usage: "同一空间的 ec item ls 返回的 itemId；无须填来源 ID", Required: true, MarkRequired: true, Trim: true, Bind: "itemId"})
	return newContextLearningRead(runtime, contextLearningRead{
		name: "item_get", path: "ec item stat", tool: "context_item_get", title: "查看学习条目详情", flags: flags,
		description: "使用同一空间的 ec item ls 返回的 itemId 读取详情。Dataset 独立文件或单篇文档只传 --context-set 和 --item-id；读取聚合来源的下级条目时可再加 --source-id。查整个来源的学习进度用 ec item status --source-id。回执保留失败详情和可执行动作。",
		example:     "dws ec item stat --context-set <空间ID> --item-id <条目ID>",
		properties: map[string]any{
			"itemId":           contextLearningField("string", "真实条目 ID"),
			"processingStatus": contextLearningField("string", "服务端真实处理状态"),
			"failures":         map[string]any{"type": "array", "description": "原始失败明细", "items": map[string]any{"type": "object", "additionalProperties": true}},
			"availableActions": map[string]any{"type": "array", "description": "服务端允许的操作；本命令只读取", "items": map[string]any{"type": "string"}},
		},
	})
}

func newContextItemStatusBatchCommand(runtime *contextRuntime) *cobra.Command {
	const path = "ec item status-batch"
	const usage = "按本批上传回执中的文件 ID 查询 Dataset 学习条目。只读指定 ID 并保留输入顺序，逐项返回真实学习状态。查询成功表示读到了状态，不代表学习已完成。"
	const tool = "context_item_get"
	const example = "dws ec item status-batch --context-set <空间ID> --item-ids <文件ID1> --item-ids <文件ID2>"
	return newContextLeaf(corecmd.Spec{
		Use: "status-batch", Short: "只读查询本批文件的学习状态", Long: usage, Example: "  " + example,
		Flags: []corecmd.FlagSpec{
			contextRequiredFlag("context-set", "contextSetId", "Dataset 知识空间 ID"),
			{Name: "item-ids", Bind: "itemIds", Kind: corecmd.KindStringSlice, Required: true, MarkRequired: true, Usage: "上传回执中的文件 ID，可重复指定"},
		},
		Safety: contextReadSafety(), OutputRollout: output.RolloutUnifiedActive,
		Contract: corecmd.ContractDecl{
			Identity:    contract.ToolIdentitySpec{ProductID: "ec", Name: "item_status_batch", CanonicalPath: "ec.item_status_batch", CLIPath: path, PrimaryCLIPath: path},
			Description: usage, Interface: contextCompositeInterface("在同一知识空间范围内逐项调用 10780 context_item_get"),
			Parameters: []contract.ParamDecl{
				contextScopeParam(),
				{Name: "item-ids", Property: "itemIds", InterfaceType: "array", Required: contextBoolPtr(true), Description: "本批上传回执中的文件 ID"},
			},
			Selection: contract.SelectionSpec{
				AgentSummary: usage,
				UseWhen:      []string{"按上传回执跟进同一批文件的学习状态"},
				AvoidWhen:    []string{"按 operationId 核对接入应使用 ec task status-batch"},
				Examples:     []string{example},
			},
			Result: contextResultSpec([]contract.ResultOutcome{contract.ResultOutcomeSuccess, contract.ResultOutcomePartialFailure, contract.ResultOutcomeFailure},
				map[string]any{"items": map[string]any{"type": "array", "items": map[string]any{"type": "object"}, "description": "文件 ID、学习状态和逐项详情"}}),
		},
		ResultInvoke: func(c *corecmd.Ctx, args map[string]any) (output.CommandResult, error) {
			space, _ := args["contextSetId"].(string)
			ids, _ := args["itemIds"].([]string)
			if !contextIsDatasetID(space) {
				return nil, apperrors.NewValidation("--context-set 必须是该批文件所属的 Dataset 空间 ID")
			}
			if err := validateContextFileBatch(ids, "item-ids", strings.ToLower); err != nil {
				return nil, err
			}
			for _, id := range ids {
				if !contextIsDatasetID(id) {
					return nil, apperrors.NewValidation("--item-ids 必须使用上传回执中的文件 ID")
				}
			}
			if runtime.dryRun() {
				return output.Success(map[string]any{"executed": false, "contextSetId": space, "itemIds": ids}, output.WithDryRun()), nil
			}
			ctx := c.Command().Context()
			session, err := runtime.session(ctx, contextSourceMCPID, []string{space})
			if err != nil {
				return nil, err
			}
			rows := make([]contextFileBatchResult, len(ids))
			runContextFileBatch(len(ids), contextFileStatusWorkers, func(i int) {
				payload, err := session.call(ctx, tool, map[string]any{"contextSetId": space, "itemId": ids[i]})
				if err == nil && (!strings.EqualFold(stringMapValue(payload, "itemId"), ids[i]) || stringMapValue(payload, "processingStatus") == "") {
					err = apperrors.NewAPI("学习条目回执缺少匹配的文件 ID 或状态", apperrors.WithReason("context_item_status_unconfirmed"))
				}
				rows[i] = contextFileBatchResult{value: payload, err: err}
			})
			return contextItemStatusBatchOutput(ids, rows)
		},
	})
}

func contextItemStatusBatchOutput(ids []string, rows []contextFileBatchResult) (output.CommandResult, error) {
	items := make([]any, 0, len(rows))
	failed := make([]output.PartialFailedEntry, 0)
	for i, row := range rows {
		if row.err != nil {
			failed = append(failed, output.PartialFailedEntry{ID: ids[i], Error: errorInfoFromExecutionError(row.err)})
			continue
		}
		items = append(items, contextLearningFailureHints(row.value))
	}
	if len(failed) == 0 {
		return output.Success(map[string]any{"items": items}), nil
	}
	if len(items) == 0 {
		return nil, apperrors.NewAPI("未读到本批任一文件的学习状态",
			apperrors.WithReason("context_item_status_unconfirmed"), apperrors.WithDetails(map[string]any{"failed": failed}), apperrors.WithCause(rows[0].err))
	}
	partial, err := output.NewPartialData(len(rows), items, failed, nil)
	if err != nil {
		return nil, err
	}
	return output.Partial(partial), nil
}

func newContextLearningRead(runtime *contextRuntime, def contextLearningRead) *cobra.Command {
	flags := append([]corecmd.FlagSpec{{Name: "context-set", Usage: "目标知识空间真实 ID（必填）", Required: true, MarkRequired: true, Trim: true, Bind: "contextSetId"}}, def.flags...)
	parameters := make([]contract.ParamDecl, 0, len(flags))
	for _, flag := range flags {
		param := contract.ParamDecl{Name: flag.Name, Description: flag.Usage}
		if !strings.HasPrefix(flag.Bind, "local") {
			param.Property = flag.Bind
			param.InterfaceType = "string"
			if flag.Kind == corecmd.KindInt {
				param.InterfaceType = "integer"
			}
		}
		parameters = append(parameters, param)
	}
	examples := []string{def.example}
	switch def.name {
	case "set_get":
		examples = []string{"dws ec stat --context-set <空间ID> --view metadata", "dws ec stat --context-set <空间ID> --view runtime --page-size 20"}
	case "item_progress":
		examples = []string{"dws ec item status --context-set <空间ID> --source-id <来源ID>", "dws ec item status --context-set <个人空间ID> --scope space"}
	case "item_list", "item_get":
		examples = append(examples, def.example+" --source-id <聚合来源ID>")
	}
	decl := corecmd.ContractDecl{
		Identity:    contract.ToolIdentitySpec{ProductID: "ec", Name: def.name, CanonicalPath: "ec." + def.name, CLIPath: def.path, PrimaryCLIPath: def.path},
		Description: def.description, Interface: contextCompositeInterface("按当前身份调用固定 MCP 10780（stat 默认 metadata 调用 context_set_metadata_get，runtime 调用 context_set_runtime_get）；其他命令调用 " + def.tool + "，空间 ID 同时限定请求 Header 范围"),
		Parameters: parameters,
		Selection:  contract.SelectionSpec{AgentSummary: def.description, UseWhen: []string{"需要使用 " + def.path + " 读取已授权知识空间的运行情况或学习条目时"}, AvoidWhen: []string{"需要创建、更新或重试来源与条目时，应使用对应写操作"}, Examples: examples},
		Result:     contextResultSpec([]contract.ResultOutcome{contract.ResultOutcomeSuccess, contract.ResultOutcomeFailure}, def.properties),
	}
	if def.page != "" {
		decl.Pagination = &contract.PaginationSpec{Kind: "cursor", CursorParameter: "cursor"}
	}
	spec := corecmd.Spec{
		Use: def.path[strings.LastIndex(def.path, " ")+1:], Short: def.title, Long: def.description, Example: "  " + strings.Join(examples, "\n  "),
		Flags: flags, Safety: contextReadSafety(), OutputRollout: output.RolloutUnifiedActive, Contract: decl,
		Validate: func(cmd *cobra.Command, _ []string) error { return validateContextLearning(cmd, def) },
		ResultInvoke: func(c *corecmd.Ctx, args map[string]any) (output.CommandResult, error) {
			if def.name == "set_get" {
				view, _ := c.Command().Flags().GetString("view")
				if view == "metadata" {
					id := args["contextSetId"].(string)
					request := map[string]any{"contextSetId": id}
					if runtime.dryRun() {
						return output.Success(map[string]any{"tool": contextSetMetadataTool, "params": request, "executed": false}, output.WithDryRun()), nil
					}
					session, err := runtime.session(c.Command().Context(), contextSourceMCPID, []string{id})
					if err != nil {
						return nil, err
					}
					payload, err := session.call(c.Command().Context(), contextSetMetadataTool, request)
					if err != nil {
						return nil, err
					}
					check := contextCheckConfigReceipt
					if contextIsDatasetID(id) && payload["generation"] == nil {
						check = contextManagementIdentity
					}
					if err := check(payload, id); err != nil {
						return nil, err
					}
					if _, hasDescription := payload["description"].(string); !hasDescription {
						ext, _ := payload["ext"].(map[string]any)
						if remark, ok := ext["remark"].(string); ok {
							payload["description"] = remark
						}
					}
					return output.Success(payload), nil
				}
			}
			delete(args, "localScope")
			delete(args, "localView")
			// KindInt normally omits zero. A real generation zero must survive.
			if c.Command().Flags().Changed("expected-learning-generation") {
				value, _ := c.Command().Flags().GetInt("expected-learning-generation")
				args["expectedLearningGeneration"] = value
			}
			spaceID := stringMapValue(args, "contextSetId")
			filterSpaceGraph := false
			if def.name == "item_progress" {
				scope, _ := c.Command().Flags().GetString("scope")
				filterSpaceGraph = scope == "space" && contextIsDatasetID(spaceID) && stringMapValue(args, "algorithmId") == "graph"
				if filterSpaceGraph {
					delete(args, "algorithmId")
				}
			}
			if runtime.dryRun() {
				return output.Success(map[string]any{"tool": def.tool, "params": args, "executed": false}, output.WithDryRun()), nil
			}
			session, err := runtime.session(c.Command().Context(), contextSourceMCPID, []string{spaceID})
			if err != nil {
				return nil, err
			}
			payload, err := session.call(c.Command().Context(), def.tool, args)
			if err != nil {
				return nil, err
			}
			if filterSpaceGraph {
				payload, err = contextFilterDatasetSpaceGraphProgress(spaceID, payload)
				if err != nil {
					return nil, err
				}
			}
			if strings.HasPrefix(def.name, "item_") {
				payload = contextLearningFailureHints(payload)
			}
			if def.page == "" {
				return output.Success(payload), nil
			}
			return contextLearningPage(payload, args, def.page)
		},
	}
	return newContextLeaf(spec)
}

func validateContextLearning(cmd *cobra.Command, def contextLearningRead) error {
	id, _ := cmd.Flags().GetString("context-set")
	if err := contextSourceSetID(id); err != nil {
		return err
	}
	if def.name == "set_get" {
		view, _ := cmd.Flags().GetString("view")
		if view == "metadata" && (cmd.Flags().Changed("cursor") || cmd.Flags().Changed("page-size")) {
			return apperrors.NewValidation("--cursor 和 --page-size 仅支持 --view runtime")
		}
	}
	if def.page != "" {
		size, _ := cmd.Flags().GetInt("page-size")
		if size < 1 || size > 100 {
			return apperrors.NewValidation("--page-size 必须为 1 至 100")
		}
	}
	if cmd.Flags().Lookup("expected-learning-generation") != nil {
		generation, _ := cmd.Flags().GetInt("expected-learning-generation")
		if generation < 0 {
			return apperrors.NewValidation("--expected-learning-generation 不能为负数")
		}
	}
	if def.name == "item_progress" {
		scope, _ := cmd.Flags().GetString("scope")
		source, _ := cmd.Flags().GetString("source-id")
		if scope == "source" && strings.TrimSpace(source) == "" {
			return apperrors.NewValidation("单来源进度要求 --source-id；空间汇总使用 --scope space")
		}
		if scope == "space" && (cmd.Flags().Changed("source-id") || cmd.Flags().Changed("expected-learning-generation")) {
			return apperrors.NewValidation("--scope space 不能同时传 --source-id 或 --expected-learning-generation")
		}
	}
	return nil
}

func contextLearningPage(payload, args map[string]any, mode string) (output.CommandResult, error) {
	nextKey, hasMore := "nextCursor", false
	if mode == "runtime" {
		nextKey = "runtimeNextCursor"
		id := stringMapValue(args, "contextSetId")
		if contextIsDatasetID(id) && payload["runtimeScope"] == nil && payload["runtimeHasMore"] == nil && payload[nextKey] == nil {
			if err := contextManagementIdentity(payload, id); err != nil {
				return nil, err
			}
			if stringMapValue(args, "cursor") != "" {
				return nil, apperrors.NewAPI("Dataset 运行态回执未提供分页信息，无法使用游标续读", apperrors.WithReason("context_invalid_cursor"))
			}
			return output.Success(payload), nil
		}
		value, ok := payload["runtimeHasMore"].(bool)
		if !ok {
			// HSF omits runtime pagination for a whole-space snapshot.
			if payload["runtimeHasMore"] != nil || payload["runtimeScope"] != "SPACE" ||
				(payload[nextKey] != nil && payload[nextKey] != "") {
				return nil, apperrors.NewAPI("运行态缺少 runtimeHasMore", apperrors.WithReason("context_output_contract_missing"))
			}
		}
		hasMore = value
	} else if _, ok := payload["items"].([]any); !ok {
		return nil, apperrors.NewAPI("条目分页缺少 items 数组", apperrors.WithReason("context_output_contract_missing"))
	}
	next := ""
	if raw := payload[nextKey]; raw != nil {
		value, ok := raw.(string)
		if !ok || value != "" && strings.TrimSpace(value) == "" {
			return nil, apperrors.NewAPI("分页游标无效", apperrors.WithReason("context_invalid_cursor"))
		}
		next = value
	}
	if mode == "items" {
		hasMore = next != ""
	}
	if next != "" && next == args["cursor"] {
		return nil, apperrors.NewAPI("分页游标未前进", apperrors.WithReason("context_invalid_cursor"))
	}
	page, err := output.NewPagination(!hasMore, next)
	if err != nil {
		return nil, apperrors.NewAPI("分页状态与游标不一致", apperrors.WithReason("context_invalid_cursor"))
	}
	page.Pages = 1
	delete(payload, nextKey)
	if mode == "runtime" {
		delete(payload, "runtimeHasMore")
	}
	return output.Success(payload, output.WithMeta(&output.Meta{Pagination: page})), nil
}

func contextFilterDatasetSpaceGraphProgress(spaceID string, payload map[string]any) (map[string]any, error) {
	resolvedID := spaceID
	if gotID := stringMapValue(payload, "contextSetId"); gotID != "" {
		if !strings.EqualFold(gotID, spaceID) {
			return nil, apperrors.NewAPI("空间进度回执中的 contextSetId 与请求空间不一致", apperrors.WithReason("context_invalid_response"))
		}
		resolvedID = gotID
	}
	methods, hasMethods, validMethods := contextStringSliceField(payload, "learningMethods")
	if hasMethods && !validMethods {
		return nil, apperrors.NewAPI("空间进度回执中的 learningMethods 格式无效", apperrors.WithReason("context_invalid_response"))
	}
	var methodProgress map[string]any
	if rawProgress, exists := payload["methodProgress"]; exists && rawProgress != nil {
		var ok bool
		methodProgress, ok = rawProgress.(map[string]any)
		if !ok {
			return nil, apperrors.NewAPI("空间进度回执中的 methodProgress 格式无效", apperrors.WithReason("context_invalid_response"))
		}
	}
	rawGraph, hasGraph := methodProgress["graph"]
	if hasMethods && !contextSliceContains(methods, "graph") {
		if hasGraph {
			return nil, apperrors.NewAPI("空间进度回执中 learningMethods 与 methodProgress.graph 矛盾", apperrors.WithReason("context_invalid_response"))
		}
		return nil, apperrors.NewAPI(
			"当前知识空间未启用 graph 学习方式",
			apperrors.WithReason("context_learning_method_not_enabled"),
			apperrors.WithDetails(map[string]any{
				"contextSetId":    resolvedID,
				"algorithmId":     "graph",
				"learningMethods": methods,
			}),
		)
	}
	if !hasGraph {
		return nil, apperrors.NewAPI("空间进度回执缺少 graph 学习进度数据", apperrors.WithReason("context_output_contract_missing"))
	}
	graphEntry, ok := rawGraph.(map[string]any)
	if !ok || len(graphEntry) == 0 {
		return nil, apperrors.NewAPI("空间进度回执中的 graph 学习进度为空或格式无效", apperrors.WithReason("context_output_contract_missing"))
	}
	if entryID := stringMapValue(graphEntry, "contextSetId"); entryID != "" && !strings.EqualFold(entryID, spaceID) {
		return nil, apperrors.NewAPI("graph 学习进度中的 contextSetId 与请求空间不一致", apperrors.WithReason("context_invalid_response"))
	}
	if entryAlg := stringMapValue(graphEntry, "algorithmId"); entryAlg != "" && entryAlg != "graph" {
		return nil, apperrors.NewAPI("graph 学习进度中的 algorithmId 与筛选条件不一致", apperrors.WithReason("context_invalid_response"))
	}
	status := stringMapValue(graphEntry, "processingStatus")
	if status == "" {
		return nil, apperrors.NewAPI("graph 学习进度缺少 processingStatus", apperrors.WithReason("context_output_contract_missing"))
	}
	graphCopy := make(map[string]any, len(graphEntry)+2)
	for key, value := range graphEntry {
		graphCopy[key] = value
	}
	if stringMapValue(graphCopy, "contextSetId") == "" {
		graphCopy["contextSetId"] = resolvedID
	}
	if stringMapValue(graphCopy, "algorithmId") == "" {
		graphCopy["algorithmId"] = "graph"
	}
	projected := map[string]any{
		"contextSetId":     resolvedID,
		"algorithmId":      graphCopy["algorithmId"],
		"learningMethods":  []any{"graph"},
		"methodProgress":   map[string]any{"graph": graphCopy},
		"processingStatus": status,
	}
	for _, key := range []string{
		"overallLearningPercent",
		"catalogReasonCode",
		"expectedItemCount",
		"receivedItemCount",
		"pendingItemCount",
		"failures",
	} {
		if value, exists := graphEntry[key]; exists {
			projected[key] = value
		}
	}
	return projected, nil
}

func contextStringSliceField(payload map[string]any, key string) ([]string, bool, bool) {
	raw, exists := payload[key]
	if !exists || raw == nil {
		return nil, false, true
	}
	rows, ok := raw.([]any)
	if !ok {
		return nil, true, false
	}
	values := make([]string, 0, len(rows))
	for _, row := range rows {
		text, ok := row.(string)
		if !ok || strings.TrimSpace(text) == "" {
			return nil, true, false
		}
		values = append(values, text)
	}
	return values, true, true
}

func contextSliceContains(values []string, target string) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}
