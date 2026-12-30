// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package app

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"strings"
	"unicode"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd/contract"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
	"github.com/spf13/cobra"
)

const (
	contextSetListTool = "list_spaces"
	contextAskTool     = "search"
	contextPageSize    = 20
	contextMaxPages    = 100
)

type contextSetEntry struct {
	ContextSetID string          `json:"contextSetId"`
	Name         string          `json:"name,omitempty"`
	Description  string          `json:"description,omitempty"`
	SpaceType    string          `json:"spaceType,omitempty"`
	Capabilities map[string]bool `json:"capabilities,omitempty"`
}

type contextSetListing struct {
	IDs   []string          `json:"contextSetIds"`
	Sets  []contextSetEntry `json:"contextSets"`
	Pages int               `json:"-"`
	Next  string            `json:"-"`
}

const contextSpaceSelectionExamples = `     dws ec ls --format json
     按名称查 data.contextSets。partial_failure 表示结果不全，remaining-pages 时已取到的空间在 data.succeeded[0].contextSets。
     找不到目标时，从第一页重查，单页最多 100 条：
     dws ec ls --page-size 100 --format json
     单页看 data，部分返回（coverage）看 data.succeeded[0].result 中的 contextSets 和 errors。
     仅在本页返回非空 nextCursor 时将其原样填入 CURSOR，保持页大小及空间类型续查：
     dws ec ls --page-size 100 --cursor "$CURSOR" --format json
     无游标时停止翻页。部分结果不能判定查全。可按类型筛选（TEAM、ENTERPRISE 或 PERSONAL），支持自动翻页或配合 --page-size/--cursor 手动翻页：
     dws ec ls --space-type TEAM --format json
     dws ec ls --space-type PERSONAL --page-size 20 --format json
     核对名称和 contextSetId，将目标 ID 填入 SPACE_ID。同名无法区分时停止。
     dws ec stat --context-set "$SPACE_ID" --view metadata --format json
     核对空间 ID、类型及 allowedActions，确认有 SPACE_VIEW 和 KNOWLEDGE_ADD 后再导入。`

func newContextSetListCommand(runtime *contextRuntime) *cobra.Command {
	const guidance = "统一通过 list_spaces 发现当前用户可查询的知识空间及其原文、Wiki、图谱能力。省略 --space-type 返回全部类型；传 --space-type TEAM、ENTERPRISE 或 PERSONAL 按类型筛选（传业务参数，不注入 tenantId=pc）。默认自动翻页；传 --page-size 或 --cursor 时读取单页，续页须保持相同的 --page-size 与 --space-type。"
	return newContextLeaf(corecmd.Spec{
		Use: "ls", Short: "发现当前用户可通过 MCP 使用的知识空间",
		Long:          guidance,
		Example:       contextSpaceSelectionExamples,
		OutputRollout: output.RolloutUnifiedActive,
		Flags: []corecmd.FlagSpec{
			contextSpaceTypeFlag("可选，按 TEAM、ENTERPRISE 或 PERSONAL 筛选可查询知识空间；省略返回全部类型"),
			{Name: "page-size", Kind: corecmd.KindInt, Default: "20", Bind: "pageSize", Usage: "手动分页读取一页可检索空间（1–100，默认 20）；可与 --space-type 组合"},
			{Name: "cursor", OmitEmpty: true, Bind: "cursor", Usage: "原样传入上一页的 nextCursor；续页须保持与首页相同的 --page-size 和 --space-type"},
		},
		Validate: func(cmd *cobra.Command, _ []string) error {
			if err := contextValidateSpaceType(cmd); err != nil {
				return err
			}
			size, _ := cmd.Flags().GetInt("page-size")
			if size < 1 || size > 100 {
				return apperrors.NewValidation("分页大小需在 1–100 之间", apperrors.WithReason("context_page_size_invalid"))
			}
			return nil
		},
		Safety: contextReadSafety(),
		Contract: corecmd.ContractDecl{
			Identity:    contract.ToolIdentitySpec{ProductID: "ec", Name: "set_list", CanonicalPath: "ec.set_list", CLIPath: "ec ls", PrimaryCLIPath: "ec ls"},
			Description: guidance,
			Interface:   contextCompositeInterface("统一通过 10780 的 list_spaces 发现并按可选 spaceType 筛选可检索空间，保留业务分页与能力字段"),
			Parameters: []contract.ParamDecl{
				{Name: "space-type", Property: "spaceType", InterfaceType: "string", Description: "可选，PERSONAL、TEAM 或 ENTERPRISE；省略返回全部类型"},
				{Name: "page-size", Property: "pageSize"},
				{Name: "cursor", Property: "cursor"},
			},
			Pagination: &contract.PaginationSpec{Kind: contract.PaginationKindCursor, CursorParameter: "cursor", MetaPath: contract.PaginationMetaPath, EndpointExhaustedPath: contract.PaginationExhaustedPath, NextTokenPath: contract.PaginationNextTokenPath},
			Selection: contract.SelectionSpec{
				AgentSummary: "获取可用于企业知识检索和来源管理的知识空间 ID，支持按空间类型筛选",
				UseWhen:      []string{"查可检索空间及原文、Wiki、图谱能力，或按 TEAM、ENTERPRISE、PERSONAL 筛选可检索空间时"},
				AvoidWhen:    []string{"不能把发现结果当成全部共享空间，不能把名称当作授权凭据"},
				Examples:     []string{"dws ec ls --format json", "dws ec ls --space-type PERSONAL --page-size 20 --format json"},
			},
			Result: contextResultSpec([]contract.ResultOutcome{contract.ResultOutcomeSuccess, contract.ResultOutcomePartialFailure, contract.ResultOutcomeFailure}, map[string]any{
				"contextSetIds": map[string]any{"type": "array", "description": "全部分页去重后的知识空间 ID", "items": map[string]any{"type": "string"}},
				"contextSets": map[string]any{"type": "array", "description": "与 ID 对应的名称、类型与能力", "items": map[string]any{"type": "object", "properties": map[string]any{
					"contextSetId": map[string]any{"type": "string", "description": "真实知识空间 ID"},
					"name":         map[string]any{"type": "string", "description": "空间展示名称"},
					"spaceType":    map[string]any{"type": "string", "description": "服务端返回的空间类型（PERSONAL、TEAM 或 ENTERPRISE）"},
					"description":  map[string]any{"type": "string", "description": "空间说明"},
					"capabilities": map[string]any{"type": "object", "description": "原文、Wiki、图谱当前可查询能力", "additionalProperties": map[string]any{"type": "boolean"}},
				}}},
				"complete":        map[string]any{"type": "boolean", "description": "所有分页均完成且结果覆盖完整"},
				"total":           map[string]any{"type": "integer", "description": "部分失败时的覆盖单元数"},
				"succeeded":       map[string]any{"type": "array", "description": "部分失败时已取到的知识空间 ID 与页数", "items": map[string]any{"type": "object", "additionalProperties": true}},
				"failed":          map[string]any{"type": "array", "description": "部分失败时明确失败的单元", "items": map[string]any{"type": "object", "additionalProperties": true}},
				"unknown":         map[string]any{"type": "array", "description": "部分失败时未覆盖的分页", "items": map[string]any{"type": "object", "additionalProperties": true}},
				"status":          contextLearningField("string", "分页业务状态"),
				"nextCursor":      map[string]any{"type": []string{"string", "null"}, "description": "服务端续页游标"},
				"appliedPageSize": contextLearningField("integer", "服务端确认的每页条数"),
				"errors":          map[string]any{"type": "array", "description": "服务端返回的业务错误", "items": map[string]any{"type": "object", "additionalProperties": true}},
				"request":         contextLearningField("object", "预览中的工具入参"),
			}),
		},
		ResultInvoke: func(c *corecmd.Ctx, args map[string]any) (output.CommandResult, error) {
			spaceType := stringMapValue(args, "spaceType")
			if c.Command().Flags().Changed("page-size") || c.Command().Flags().Changed("cursor") {
				req := map[string]any{"pageSize": args["pageSize"]}
				if cursor := stringMapValue(args, "cursor"); cursor != "" {
					req["cursor"] = cursor
				}
				if spaceType != "" {
					req["spaceType"] = spaceType
				}
				return runtime.retrieve(c, contextSetListTool, req, "contextSets", true)
			}
			if c.DryRun() || runtime.dryRun() {
				req := map[string]any{"pageSize": contextPageSize}
				if spaceType != "" {
					req["spaceType"] = spaceType
				}
				return output.Success(map[string]any{"tool": contextSetListTool, "executed": false, "request": req}, output.WithDryRun()), nil
			}
			listing, err := runtime.discoverSetsWithType(c.Command().Context(), spaceType)
			if err != nil {
				if listing.Pages > 0 {
					return contextSetListPartial(listing, err)
				}
				return nil, err
			}
			return contextSuccess(map[string]any{"contextSetIds": listing.IDs, "contextSets": listing.Sets, "complete": true}, len(listing.IDs), listing.Pages), nil
		},
	})
}

func contextSetListPartial(listing contextSetListing, cause error) (output.CommandResult, error) {
	partial, err := output.NewPartialData(2,
		[]any{map[string]any{"id": "completed-pages", "contextSetIds": listing.IDs, "contextSets": listing.Sets, "pages": listing.Pages, "complete": false}},
		nil,
		[]output.PartialUnknownEntry{{ID: "remaining-pages", Reason: cause.Error()}},
	)
	if err != nil {
		return nil, err
	}
	return output.Partial(partial), nil
}

func (r *contextRuntime) dryRun() bool { return r.flags != nil && r.flags.DryRun }

func (r *contextRuntime) discoverSets(ctx context.Context) (contextSetListing, error) {
	return r.discoverSetsWithType(ctx, "")
}

// querySession keeps discovery cursors on the endpoint selected for the first page.
func (r *contextRuntime) discoverSetsWithType(ctx context.Context, spaceType string) (contextSetListing, error) {
	session, err := r.session(ctx, contextSourceMCPID, nil)
	if err != nil {
		return contextSetListing{}, err
	}
	listing := contextSetListing{IDs: []string{}, Sets: []contextSetEntry{}}
	seenIDs := map[string]bool{}
	seenCursors := map[string]bool{}
	cursor := ""
	for page := 1; page <= contextMaxPages; page++ {
		args := map[string]any{"pageSize": contextPageSize}
		if spaceType != "" {
			args["spaceType"] = spaceType
		}
		if cursor != "" {
			args["cursor"] = cursor
		}
		payload, err := session.call(ctx, contextSetListTool, args)
		if err != nil {
			if isContextProductGrayDenied(err) {
				return contextSetListing{}, err
			}
			return dedupeContextSetNames(listing), fmt.Errorf("知识空间发现第 %d 页失败: %w", page, err)
		}
		rawIDs, hasIDs := payload["contextSetIds"].([]any)
		_, hasSets := payload["contextSets"].([]any)
		if !hasIDs && !hasSets {
			return dedupeContextSetNames(listing), apperrors.NewAPI("知识空间发现结果缺少 contextSets", apperrors.WithReason("context_output_contract_missing"))
		}
		pageIDs := make([]string, 0, len(rawIDs))
		for _, raw := range rawIDs {
			id, ok := raw.(string)
			if !ok || !validContextSetID(id) {
				return dedupeContextSetNames(listing), apperrors.NewAPI("知识空间发现结果包含无效 ID", apperrors.WithReason("context_invalid_scope"))
			}
			pageIDs = append(pageIDs, id)
		}
		pageSets := make([]contextSetEntry, 0)
		if rawSets, exists := payload["contextSets"]; exists {
			sets, ok := rawSets.([]any)
			if !ok {
				return dedupeContextSetNames(listing), apperrors.NewAPI("知识空间发现结果的 contextSets 类型不正确", apperrors.WithReason("context_invalid_response"))
			}
			for _, raw := range sets {
				item, ok := raw.(map[string]any)
				if !ok {
					return dedupeContextSetNames(listing), apperrors.NewAPI("知识空间发现结果的 contextSets 条目不正确", apperrors.WithReason("context_invalid_response"))
				}
				id, _ := item["contextSetId"].(string)
				name, _ := item["name"].(string)
				actualType := stringMapValue(item, "spaceType")
				if id != "" && !validContextSetID(id) {
					return dedupeContextSetNames(listing), apperrors.NewAPI("知识空间发现结果的 contextSets ID 无效", apperrors.WithReason("context_invalid_scope"))
				}
				if !hasIDs && !validContextSetID(id) {
					return dedupeContextSetNames(listing), apperrors.NewAPI("知识空间发现结果缺少有效的空间 ID", apperrors.WithReason("context_invalid_scope"))
				}
				if spaceType != "" && actualType != "" && actualType != spaceType {
					return dedupeContextSetNames(listing), apperrors.NewAPI("知识空间发现返回了不匹配的空间类型", apperrors.WithReason("context_invalid_response"))
				}
				capabilities := map[string]bool{}
				if values, ok := item["capabilities"].(map[string]any); ok {
					for _, kind := range []string{"raw", "wiki", "graph"} {
						if available, ok := values[kind].(bool); ok {
							capabilities[kind] = available
						}
					}
				}
				pageSets = append(pageSets, contextSetEntry{ContextSetID: id, Name: name, Description: stringMapValue(item, "description"), SpaceType: actualType, Capabilities: capabilities})
				if !hasIDs {
					pageIDs = append(pageIDs, id)
				}
			}
		}
		for _, id := range pageIDs {
			if !seenIDs[id] {
				seenIDs[id] = true
				listing.IDs = append(listing.IDs, id)
			}
		}
		for _, item := range pageSets {
			if item.ContextSetID != "" && seenIDs[item.ContextSetID] {
				listing.Sets = append(listing.Sets, item)
			}
		}
		listing.Pages = page
		if status := stringMapValue(payload, "status"); status != "" && status != "complete" {
			if len(listing.IDs) == 0 && status == "error" {
				listing.Pages = 0
			}
			return dedupeContextSetNames(listing), contextRetrievalFailure(contextSetListTool, payload)
		}
		next, exists := payload["nextCursor"]
		if !exists || next == nil || next == "" {
			return dedupeContextSetNames(listing), nil
		}
		nextCursor, ok := next.(string)
		if !ok || strings.TrimSpace(nextCursor) == "" || seenCursors[nextCursor] {
			return dedupeContextSetNames(listing), apperrors.NewAPI("知识空间分页游标无效或重复", apperrors.WithReason("context_invalid_cursor"))
		}
		cursor = nextCursor
		seenCursors[cursor] = true
	}
	return dedupeContextSetNames(listing), apperrors.NewAPI("知识空间发现超过安全分页上限", apperrors.WithReason("context_page_limit"))
}

func dedupeContextSetNames(listing contextSetListing) contextSetListing {
	seen := map[string]bool{}
	sets := make([]contextSetEntry, 0, len(listing.Sets))
	for _, item := range listing.Sets {
		if !seen[item.ContextSetID] {
			seen[item.ContextSetID] = true
			sets = append(sets, item)
		}
	}
	listing.Sets = sets
	return listing
}

func validContextSetID(id string) bool {
	if id == "" || len(id) > 8192 || strings.TrimSpace(id) != id || strings.ContainsRune(id, ',') || strings.IndexFunc(id, unicode.IsControl) >= 0 {
		return false
	}
	return true
}

func contextBoolPtr(value bool) *bool { return &value }

func contextRequestID() string {
	var id [16]byte
	rand.Read(id[:])
	return hex.EncodeToString(id[:])
}
