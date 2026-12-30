// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package app

import (
	"encoding/json"
	"fmt"
	"math"
	"strings"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd/contract"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
	"github.com/spf13/cobra"
)

const (
	contextLearningAvailabilityTool = "context_learning_availability"
	contextLearningAvailabilityPath = "ec item availability"
	contextLearningAvailabilityMax  = 100
)

func newContextItemAvailabilityCommand(runtime *contextRuntime) *cobra.Command {
	const usage = "只读查询单条、跨批次多条或指定上传批次资料在 RAG(emb)、Wiki(wiki) 和知识图谱(graph) 三条学习链路的分路进度与可查状态。--item-ids 与 --task-id 至少提供一项，同时提供时取交集；省略 --algorithm-id 返回全部三条链路，并附带全选集 summary 汇总。返回 UNKNOWN 或 NOT_READY 时按 reason 与 retryAction=RECHECK 稍后复查，不代表需重新上传，也不得将学习状态等同于可查。"
	examples := []string{
		"dws ec item availability --context-set <空间ID> --item-ids <文件ID1> --item-ids <文件ID2> --format json",
		"dws ec item availability --context-set <空间ID> --task-id <批次ID> --algorithm-id graph --limit 20 --format json",
	}
	flags := []corecmd.FlagSpec{
		contextRequiredFlag("context-set", "contextSetId", "Dataset 知识空间 ID（UUID）"),
		{Name: "item-ids", Bind: "fileIds", Kind: corecmd.KindStringSlice, Usage: "单个或多个文件/文档 fileId（1~100 个去重 UUID，保留顺序）；与 --task-id 至少提供一项，同时提供时取交集"},
		{Name: "task-id", Bind: "taskId", Trim: true, OmitEmpty: true, Usage: "文件导入批次 taskId（如 ec task list 返回的 ecb_ 批次 ID）；与 --item-ids 至少提供一项，同时提供时取交集"},
		{Name: "algorithm-id", Bind: "algorithmId", Trim: true, OmitEmpty: true, Enum: []string{"emb", "wiki", "graph"}, Usage: "可选分路筛选：emb、wiki 或 graph；省略时返回全部三条链路"},
		{Name: "limit", Bind: "limit", Kind: corecmd.KindInt, Default: "100", Usage: "每页返回条目数，1 至 100"},
		{Name: "cursor", Bind: "cursor", OmitEmpty: true, Usage: "上一页返回的 nextCursor 分页游标；翻页时保持其他查询参数不变"},
	}
	params := []contract.ParamDecl{
		contextScopeParam(),
		{Name: "item-ids", Property: "fileIds", InterfaceType: "array", Description: "待查询的 1~100 个去重文件/文档 fileId（保留顺序）；与 task-id 至少提供一项"},
		{Name: "task-id", Property: "taskId", InterfaceType: "string", Description: "待查询的文件导入批次 taskId；与 item-ids 至少提供一项，同时提供时取交集"},
		{Name: "algorithm-id", Property: "algorithmId", InterfaceType: "string", Description: "可选分路过滤：emb、wiki、graph；省略返回全部三条链路"},
		{Name: "limit", Property: "limit", InterfaceType: "integer", Description: "每页返回条目数，1 至 100"},
		{Name: "cursor", Property: "cursor", InterfaceType: "string", Description: "上一页原样返回的 nextCursor 游标；不可跨空间、文件集、批次或分路复用"},
	}
	decl := corecmd.ContractDecl{
		Identity: contract.ToolIdentitySpec{
			ProductID:      "ec",
			Name:           "item_availability",
			CanonicalPath:  "ec.item_availability",
			CLIPath:        contextLearningAvailabilityPath,
			PrimaryCLIPath: contextLearningAvailabilityPath,
		},
		Description: usage,
		Interface:   contextCompositeInterface("按当前身份调用固定 MCP 10780 " + contextLearningAvailabilityTool + "，空间 ID 同时限定请求 Header 范围"),
		Parameters:  params,
		Pagination:  &contract.PaginationSpec{Kind: "cursor", CursorParameter: "cursor"},
		Selection: contract.SelectionSpec{
			AgentSummary: usage,
			UseWhen: []string{
				"查询单条或跨批次多条知识在 RAG(emb)、Wiki(wiki) 和图谱(graph) 的分路学习进度与可查状态",
				"按上传批次 taskId 批量查看该批文件的分路可用状态与 summary 汇总",
			},
			AvoidWhen: []string{
				"查看整个空间级聚合进度应使用 ec item status --scope space",
				"按 operationId 查询上传接入阶段应使用 ec task status",
			},
			Examples: examples,
		},
		Result: contextResultSpec(
			[]contract.ResultOutcome{contract.ResultOutcomeSuccess, contract.ResultOutcomeFailure},
			map[string]any{
				"taskId":     contextLearningField("string", "按批次查询时回传的批次 taskId"),
				"total":      contextLearningField("integer", "本次查询命中的总条目数"),
				"nextCursor": contextLearningField("string", "下一页的不透明游标；与 meta.pagination.next_token 一致"),
				"summary":    map[string]any{"type": "object", "description": "全选集按链路（emb/wiki/graph）统计的 availability 计数汇总", "additionalProperties": true},
				"items":      map[string]any{"type": "array", "description": "本页逐条目状态，含 fileId、documentName、uploadPhase、sourceVersion、status、progress 及 methods.{emb,wiki,graph}", "items": map[string]any{"type": "object", "additionalProperties": true}},
			},
		),
	}
	return newContextLeaf(corecmd.Spec{
		Use:           "availability",
		Short:         "查询单条或批量知识的分路学习进度与可用状态",
		Long:          usage,
		Example:       "  " + strings.Join(examples, "\n  "),
		Flags:         flags,
		Safety:        contextReadSafety(),
		OutputRollout: output.RolloutUnifiedActive,
		Contract:      decl,
		Validate:      validateContextLearningAvailability,
		ResultInvoke: func(c *corecmd.Ctx, args map[string]any) (output.CommandResult, error) {
			req, err := buildContextLearningAvailabilityRequest(c.Command(), args)
			if err != nil {
				return nil, err
			}
			space := stringMapValue(req, "contextSetId")
			if runtime.dryRun() {
				return output.Success(map[string]any{"tool": contextLearningAvailabilityTool, "params": req, "executed": false}, output.WithDryRun()), nil
			}
			ctx := c.Command().Context()
			session, err := runtime.session(ctx, contextSourceMCPID, []string{space})
			if err != nil {
				return nil, err
			}
			payload, err := session.call(ctx, contextLearningAvailabilityTool, req)
			if err != nil {
				return nil, err
			}
			return contextLearningAvailabilityResult(req, payload)
		},
	})
}

func validateContextLearningAvailability(cmd *cobra.Command, _ []string) error {
	space, _ := cmd.Flags().GetString("context-set")
	space = strings.TrimSpace(space)
	if !contextIsDatasetID(space) {
		return apperrors.NewValidation("--context-set 必须是 Dataset 知识空间 ID（UUID）")
	}
	limit, _ := cmd.Flags().GetInt("limit")
	if limit < 1 || limit > contextLearningAvailabilityMax {
		return apperrors.NewValidation("--limit 必须为 1 至 100")
	}
	if cmd.Flags().Changed("cursor") {
		cursor, _ := cmd.Flags().GetString("cursor")
		if strings.TrimSpace(cursor) == "" {
			return apperrors.NewValidation("--cursor 不能为空")
		}
	}
	taskID, _ := cmd.Flags().GetString("task-id")
	taskID = strings.TrimSpace(taskID)
	if cmd.Flags().Changed("task-id") && (taskID == "" || !contextRecoverySafeID(taskID)) {
		return apperrors.NewValidation("--task-id 格式无效")
	}
	idsChanged := cmd.Flags().Changed("item-ids")
	rawIDs, _ := cmd.Flags().GetStringSlice("item-ids")
	if !idsChanged && taskID == "" {
		return apperrors.NewValidation("--item-ids 与 --task-id 至少提供一项")
	}
	if idsChanged {
		if _, err := normalizeContextAvailabilityFileIDs(rawIDs); err != nil {
			return err
		}
	}
	return nil
}

func normalizeContextAvailabilityFileIDs(raw []string) ([]string, error) {
	if len(raw) == 0 {
		return nil, apperrors.NewValidation("--item-ids 至少提供一个文件 ID")
	}
	if len(raw) > contextLearningAvailabilityMax {
		return nil, apperrors.NewValidation(fmt.Sprintf("--item-ids 单次最多查询 %d 项", contextLearningAvailabilityMax))
	}
	normalized := make([]string, 0, len(raw))
	seen := make(map[string]bool, len(raw))
	for _, value := range raw {
		id := strings.TrimSpace(value)
		if !contextIsDatasetID(id) {
			return nil, apperrors.NewValidation("--item-ids 必须为有效的文件/文档 UUID")
		}
		key := strings.ToLower(id)
		if seen[key] {
			return nil, apperrors.NewValidation("--item-ids 包含重复项")
		}
		seen[key] = true
		normalized = append(normalized, id)
	}
	return normalized, nil
}

func buildContextLearningAvailabilityRequest(cmd *cobra.Command, args map[string]any) (map[string]any, error) {
	space := strings.TrimSpace(stringMapValue(args, "contextSetId"))
	req := map[string]any{
		"contextSetId": space,
		"limit":        args["limit"],
	}
	if cmd.Flags().Changed("item-ids") {
		rawIDs, _ := cmd.Flags().GetStringSlice("item-ids")
		ids, err := normalizeContextAvailabilityFileIDs(rawIDs)
		if err != nil {
			return nil, err
		}
		req["fileIds"] = ids
	}
	if taskID := strings.TrimSpace(stringMapValue(args, "taskId")); taskID != "" {
		req["taskId"] = taskID
	}
	if alg := strings.TrimSpace(stringMapValue(args, "algorithmId")); alg != "" {
		req["algorithmId"] = alg
	}
	if cursor, _ := args["cursor"].(string); cursor != "" {
		req["cursor"] = cursor
	}
	return req, nil
}

func contextLearningAvailabilityResult(req, payload map[string]any) (output.CommandResult, error) {
	items, ok := payload["items"].([]any)
	if !ok {
		return nil, apperrors.NewAPI("分路学习状态回执缺少 items 数组", apperrors.WithReason("context_output_contract_missing"))
	}
	if _, ok := payload["summary"].(map[string]any); !ok {
		return nil, apperrors.NewAPI("分路学习状态回执缺少 summary 汇总", apperrors.WithReason("context_output_contract_missing"))
	}
	total, ok := contextAvailabilityCount(payload["total"])
	if !ok || total < len(items) {
		return nil, apperrors.NewAPI("分路学习状态回执中的 total 无效", apperrors.WithReason("context_output_contract_missing"))
	}
	wantTaskID := stringMapValue(req, "taskId")
	if gotTaskID := stringMapValue(payload, "taskId"); wantTaskID != "" && gotTaskID != "" && gotTaskID != wantTaskID {
		return nil, apperrors.NewAPI("分路学习状态回执中的 taskId 与请求批次不一致", apperrors.WithReason("context_invalid_response"))
	}
	wantAlg := stringMapValue(req, "algorithmId")
	for _, rawItem := range items {
		item, ok := rawItem.(map[string]any)
		if !ok {
			return nil, apperrors.NewAPI("分路学习状态回执中的条目格式无效", apperrors.WithReason("context_invalid_response"))
		}
		methods, ok := item["methods"].(map[string]any)
		if !ok || len(methods) == 0 {
			return nil, apperrors.NewAPI("分路学习状态回执条目缺少 methods 明细", apperrors.WithReason("context_output_contract_missing"))
		}
		if wantAlg != "" {
			if _, exists := methods[wantAlg]; !exists {
				return nil, apperrors.NewAPI("分路学习状态回执缺少所请求链路的明细", apperrors.WithReason("context_output_contract_missing"))
			}
		}
		for _, rawCell := range methods {
			cell, ok := rawCell.(map[string]any)
			if !ok || strings.TrimSpace(stringMapValue(cell, "availability")) == "" {
				return nil, apperrors.NewAPI("分路学习状态回执链路明细缺少 availability", apperrors.WithReason("context_output_contract_missing"))
			}
		}
	}
	next := ""
	if raw := payload["nextCursor"]; raw != nil {
		value, ok := raw.(string)
		if !ok || (value != "" && strings.TrimSpace(value) == "") {
			return nil, apperrors.NewAPI("分页游标无效", apperrors.WithReason("context_invalid_cursor"))
		}
		next = value
	}
	if next != "" && next == req["cursor"] {
		return nil, apperrors.NewAPI("分页游标未前进", apperrors.WithReason("context_invalid_cursor"))
	}
	// 游标是不透明令牌，保留服务端返回的全部字节。
	page := &output.Pagination{EndpointExhausted: next == "", NextToken: next, Pages: 1, Items: len(items)}
	return output.Success(payload, output.WithMeta(&output.Meta{Pagination: page})), nil
}

func contextAvailabilityCount(raw any) (int, bool) {
	switch v := raw.(type) {
	case int:
		return v, v >= 0
	case int64:
		return int(v), v >= 0
	case json.Number:
		n, err := v.Int64()
		if err != nil || n < 0 {
			return 0, false
		}
		return int(n), true
	case float64:
		if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 || v != math.Trunc(v) {
			return 0, false
		}
		return int(v), true
	default:
		return 0, false
	}
}
