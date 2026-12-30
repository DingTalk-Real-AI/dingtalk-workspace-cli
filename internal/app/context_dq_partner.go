// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package app

import (
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd/contract"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
	"github.com/spf13/cobra"
)

const (
	contextDQPartnerListTool       = "list_work_partners"
	contextDQPartnerGetTool        = "get_work_partner_detail"
	contextDQPartnerDefaultItemsSz = 20
)

var (
	contextDQPartnerTiers      = []string{"close", "regular", "occasional", "rare"}
	contextDQPartnerListSorts  = []string{"occurred", "priority", "deadline", "updated"}
	contextDQPartnerDetailSort = []string{"occurred", "priority", "deadline", "updated", "closed"}
)

func newContextDQPartnerListCommand(runtime *contextRuntime) *cobra.Command {
	const path = "ec dq partner ls"
	title := "按协作紧密度列出我的重点工作伙伴"
	example := "dws ec dq partner ls --limit 5 --format json"
	return newContextLeaf(corecmd.Spec{
		Use:   "ls",
		Short: title,
		Long: "按协作紧密度返回本人的 Top 工作伙伴及双方近期关联台账事项。所有参数均可省略。\n" +
			"- 仅限本人，不支持按人名搜索；按姓名、花名或拼音找同事请用 dws ec dq person resolve --query <称呼>。\n" +
			"- 按条件查询台账事项请用 dws ec dq work ls。\n" +
			"- data.data.partners 为空说明当前暂无伙伴数据，如实提示，切勿编造。\n" +
			"- 下一步：原样取返回结果中的 data.data.partners[].ccPersonId，传给 dws ec dq partner get --person-id <ccPersonId> 查看互动明细、协作资料与完整关联事项。",
		Example: "  " + example + "\n  dws ec dq partner ls --tier close,regular --include-completed --items-sort updated --format json",
		Flags: []corecmd.FlagSpec{
			{Name: "limit", Bind: "limit", Kind: corecmd.KindInt, Usage: "返回伙伴人数，1～20（默认 5）"},
			{Name: "tier", Bind: "tier", Kind: corecmd.KindStringSlice, Enum: contextDQPartnerTiers, Usage: "紧密度层级筛选，可重复或逗号分隔（close|regular|occasional|rare）"},
			{Name: "include-completed", Bind: "includeCompleted", Kind: corecmd.KindBool, Usage: "是否包含已完成关联事项（默认 false）"},
			{Name: "items-sort", Bind: "itemsSort", OmitEmpty: true, Trim: true, Enum: contextDQPartnerListSorts, Usage: "关联事项排序（occurred|priority|deadline|updated，默认 occurred）"},
		},
		Safety:        contextReadSafety(),
		OutputRollout: output.RolloutUnifiedActive,
		Contract: corecmd.ContractDecl{
			Identity:    contract.ToolIdentitySpec{ProductID: "ec", Name: "dq_partner_list", CanonicalPath: "ec.dq_partner_list", CLIPath: path, PrimaryCLIPath: path},
			Description: title,
			Interface:   contextCompositeInterface("通过 11137 调用 " + contextDQPartnerListTool + "，查询本人重点工作伙伴与近期关联事项"),
			DryRun:      &contract.DryRunSpec{PreviewKind: contract.DryRunPreviewRequest},
			Parameters: []contract.ParamDecl{
				{Name: "limit", Property: "limit", InterfaceType: "integer", Description: "伙伴人数，1～20（默认 5）"},
				{Name: "tier", Property: "tier", Description: "紧密度筛选（逗号分隔：close|regular|occasional|rare）"},
				{Name: "include-completed", Property: "includeCompleted", InterfaceType: "boolean", Description: "是否含已完成事项（默认 false）"},
				{Name: "items-sort", Property: "itemsSort", Description: "关联事项排序（occurred|priority|deadline|updated）"},
			},
			Selection: contract.SelectionSpec{
				AgentSummary: title,
				UseWhen:      []string{"查看我最常合作的同事、按紧密度列出重点工作伙伴及近期共同事项，或获取用于 partner get 的 ccPersonId"},
				AvoidWhen:    []string{"按姓名/花名/拼音搜索特定同事用 dws ec dq person resolve；查某位伙伴的详细协作资料与分页事项用 dws ec dq partner get；按条件查待办台账用 dws ec dq work ls"},
				Examples:     []string{example},
			},
			Result: contextResultSpec([]contract.ResultOutcome{contract.ResultOutcomeSuccess, contract.ResultOutcomeFailure}, contextDQCommonResultFields(map[string]any{
				"data": map[string]any{
					"type":        "object",
					"description": "工具返回的业务数据主体（CLI JSON 完整路径为 data.data.partners[].ccPersonId）",
					"properties": map[string]any{
						"partners": map[string]any{
							"type":        "array",
							"description": "重点工作伙伴列表；原样取 data.data.partners[].ccPersonId 传给 ec dq partner get --person-id",
							"items": map[string]any{
								"type":                 "object",
								"additionalProperties": true,
								"properties": map[string]any{
									"ccPersonId": contextLearningField("string", "工作伙伴 ccPersonId（原样传给 dws ec dq partner get --person-id）"),
								},
							},
						},
					},
					"additionalProperties": true,
				},
			})),
		},
		Validate: func(cmd *cobra.Command, _ []string) error {
			if cmd.Flags().Changed("limit") {
				limit, _ := cmd.Flags().GetInt("limit")
				if limit < 1 || limit > 20 {
					return apperrors.NewValidation("--limit 须为 1～20 的整数")
				}
			}
			return nil
		},
		ResultInvoke: func(c *corecmd.Ctx, args map[string]any) (output.CommandResult, error) {
			cmd := c.Command()
			if !cmd.Flags().Changed("limit") {
				delete(args, "limit")
			}
			contextDQJoinSliceArg(args, "tier")
			receipt, dry, err := runtime.invokeContextDQ(c, contextDQPartnerListTool, args)
			if err != nil {
				return nil, err
			}
			if dry {
				return output.Success(receipt, output.WithDryRun()), nil
			}
			if err := contextDQCheckReceiptError(cmd, contextDQPartnerListTool, receipt); err != nil {
				return nil, err
			}
			data := contextDQDataMap(receipt)
			partners, _ := data["partners"].([]any)
			opts := []output.ResultOption{
				output.WithMeta(&output.Meta{Count: output.NewCount(len(partners))}),
			}
			if output.ResolveFormat(cmd, output.FormatJSON) == output.FormatTable {
				opts = append(opts, output.WithTablePresentation(renderContextDQPartnerListTable))
			}
			return output.Success(receipt, opts...), nil
		},
	})
}

func newContextDQPartnerGetCommand(runtime *contextRuntime) *cobra.Command {
	const path = "ec dq partner get"
	title := "查看单个工作伙伴的互动明细、协作资料与关联事项"
	example := "dws ec dq partner get --person-id 'cc_person_example_001' --include-items --format json"
	return newContextLeaf(corecmd.Spec{
		Use:   "get",
		Short: title,
		Long: "按 --person-id（映射 ccPersonId）查询本人单名工作伙伴的互动明细、协作资料及双方关联台账事项（不含建议动作）。\n" +
			"- --person-id 必须原样取自 dws ec dq partner ls 返回的 data.data.partners[].ccPersonId，切勿编造，也不可混用 dws ec dq person resolve 返回的 userId、writeToken 或其他 ID。\n" +
			"- 默认返回关联事项（includeItems=true）；仅看互动明细与协作资料时显式传 --include-items=false。\n" +
			"- 关联事项支持 --items-limit（1～100，默认 20）、--items-offset（>=0，默认 0）与 --items-sort（occurred|priority|deadline|updated|closed）。有下一页时保持参数不变，将 meta.pagination.next_token 原样传入 --items-offset 续查。\n" +
			"- 若返回找不到伙伴（NOT_FOUND / 404），请先运行 dws ec dq partner ls --format json 重新列举并核对有效的 ccPersonId。",
		Example: "  " + example + "\n  dws ec dq partner get --person-id '<ccPersonId>' --include-items=false --format json\n  dws ec dq partner get --person-id '<ccPersonId>' --items-limit 10 --items-offset 0 --items-sort updated --format json",
		Flags: []corecmd.FlagSpec{
			contextRequiredFlag("person-id", "ccPersonId", "工作伙伴 ccPersonId，必填（必须原样取自 dws ec dq partner ls 的 data.data.partners[].ccPersonId，勿混用 userId/writeToken）"),
			{Name: "include-items", Bind: "includeItems", Kind: corecmd.KindBool, Default: "true", Usage: "是否返回关联台账事项（默认 true；仅查互动与协作资料传 --include-items=false）"},
			{Name: "items-limit", Bind: "itemsLimit", Kind: corecmd.KindInt, Usage: "关联事项条数，1～100（默认 20）"},
			{Name: "items-offset", Bind: "itemsOffset", Kind: corecmd.KindInt, Usage: "关联事项分页偏移量，>= 0（默认 0，续页传上一页的 meta.pagination.next_token）"},
			{Name: "items-sort", Bind: "itemsSort", OmitEmpty: true, Trim: true, Enum: contextDQPartnerDetailSort, Usage: "关联事项排序（occurred|priority|deadline|updated|closed，默认 occurred）"},
		},
		Safety:        contextReadSafety(),
		OutputRollout: output.RolloutUnifiedActive,
		Contract: corecmd.ContractDecl{
			Identity:    contract.ToolIdentitySpec{ProductID: "ec", Name: "dq_partner_get", CanonicalPath: "ec.dq_partner_get", CLIPath: path, PrimaryCLIPath: path},
			Description: title,
			Interface:   contextCompositeInterface("通过 11137 调用 " + contextDQPartnerGetTool + "，查看单名工作伙伴互动明细、协作资料与关联事项"),
			DryRun:      &contract.DryRunSpec{PreviewKind: contract.DryRunPreviewRequest},
			Parameters: []contract.ParamDecl{
				{Name: "person-id", Property: "ccPersonId", Required: contextBoolPtr(true), Description: "工作伙伴 ccPersonId（取自 partner ls 的 data.data.partners[].ccPersonId）"},
				{Name: "include-items", Property: "includeItems", InterfaceType: "boolean", Description: "是否返回关联台账事项（默认 true）"},
				{Name: "items-limit", Property: "itemsLimit", InterfaceType: "integer", Description: "关联事项条数，1～100（默认 20）"},
				{Name: "items-offset", Property: "itemsOffset", InterfaceType: "integer", Description: "关联事项分页偏移量（默认 0）"},
				{Name: "items-sort", Property: "itemsSort", Description: "关联事项排序（occurred|priority|deadline|updated|closed）"},
			},
			Selection: contract.SelectionSpec{
				AgentSummary: title,
				UseWhen:      []string{"已有来自 dws ec dq partner ls 的 ccPersonId，需要查看与该伙伴的互动明细、协作资料或双方关联工作事项"},
				AvoidWhen:    []string{"未知 ccPersonId 时先用 dws ec dq partner ls 列举伙伴；按姓名或花名搜索同事用 dws ec dq person resolve"},
				Examples:     []string{example},
			},
			Result: contextResultSpec([]contract.ResultOutcome{contract.ResultOutcomeSuccess, contract.ResultOutcomeFailure}, contextDQCommonResultFields(map[string]any{
				"data": map[string]any{
					"type":        "object",
					"description": "工具返回的工作伙伴详情主体（CLI JSON 完整路径位于 data.data）",
					"properties": map[string]any{
						"workPartner":     contextLearningField("object", "工作伙伴摘要与互动维度指标（含 ccPersonId、displayName、tier、dimensions）"),
						"collaborator":    contextLearningField("object", "协作人资料与关系摘要（含 ccPersonId、realName、relationshipSummary）"),
						"items":           map[string]any{"type": "array", "description": "双方关联台账事项列表", "items": map[string]any{"type": "object", "additionalProperties": true}},
						"knowledge":       map[string]any{"type": "array", "description": "双方关联协作资料列表", "items": map[string]any{"type": "object", "additionalProperties": true}},
						"itemsHasMore":    contextLearningField("boolean", "关联事项是否存在下一页"),
						"itemsNextOffset": contextLearningField("integer", "关联事项下一页偏移量"),
					},
					"additionalProperties": true,
				},
			})),
		},
		Validate: func(cmd *cobra.Command, _ []string) error {
			if cmd.Flags().Changed("items-limit") {
				limit, _ := cmd.Flags().GetInt("items-limit")
				if limit < 1 || limit > 100 {
					return apperrors.NewValidation("--items-limit 须为 1～100 的整数")
				}
			}
			if cmd.Flags().Changed("items-offset") {
				offset, _ := cmd.Flags().GetInt("items-offset")
				if offset < 0 {
					return apperrors.NewValidation("--items-offset 须为非负整数")
				}
			}
			return nil
		},
		ResultInvoke: func(c *corecmd.Ctx, args map[string]any) (output.CommandResult, error) {
			cmd := c.Command()
			effectiveLimit := contextDQPartnerDefaultItemsSz
			if cmd.Flags().Changed("items-limit") {
				limit, _ := cmd.Flags().GetInt("items-limit")
				effectiveLimit = limit
			} else {
				delete(args, "itemsLimit")
			}
			effectiveOffset := 0
			if cmd.Flags().Changed("items-offset") {
				offset, _ := cmd.Flags().GetInt("items-offset")
				args["itemsOffset"] = offset
				effectiveOffset = offset
			} else {
				delete(args, "itemsOffset")
			}
			includeItemsExplicitFalse := false
			if cmd.Flags().Changed("include-items") {
				inc, _ := cmd.Flags().GetBool("include-items")
				includeItemsExplicitFalse = !inc
			}
			receipt, dry, err := runtime.invokeContextDQ(c, contextDQPartnerGetTool, args)
			if err != nil {
				return nil, err
			}
			if dry {
				return output.Success(receipt, output.WithDryRun()), nil
			}
			if err := contextDQCheckReceiptError(cmd, contextDQPartnerGetTool, receipt); err != nil {
				return nil, err
			}
			opts := make([]output.ResultOption, 0, 2)
			meta, err := contextDQPartnerDetailMeta(receipt, includeItemsExplicitFalse, effectiveLimit, effectiveOffset)
			if err != nil {
				return nil, err
			}
			if meta != nil {
				opts = append(opts, output.WithMeta(meta))
			}
			if output.ResolveFormat(cmd, output.FormatJSON) == output.FormatTable {
				opts = append(opts, output.WithTablePresentation(renderContextDQPartnerDetailTable))
			}
			return output.Success(receipt, opts...), nil
		},
	})
}

func contextDQPartnerDetailMeta(receipt map[string]any, includeItemsExplicitFalse bool, effectiveLimit, effectiveOffset int) (*output.Meta, error) {
	data := contextDQDataMap(receipt)
	rawItems, itemsPresent := data["items"]
	if !itemsPresent || rawItems == nil {
		if alt, ok := data["workItems"]; ok && alt != nil {
			rawItems, itemsPresent = alt, true
		}
	}
	items, hasItems := rawItems.([]any)
	if includeItemsExplicitFalse {
		if !hasItems {
			return nil, nil
		}
		count := len(items)
		return &output.Meta{
			Count: output.NewCount(count),
			Pagination: &output.Pagination{
				EndpointExhausted: true,
				Items:             count,
				Pages:             1,
			},
		}, nil
	}
	hasMore := false
	hasExplicitMore := false
	var rawMoreKey string
	var rawMoreVal any
	for _, key := range []string{"itemsHasMore", "hasMore"} {
		if raw, exists := data[key]; exists && raw != nil {
			b, ok := raw.(bool)
			if !ok {
				return nil, contextDQPartnerPaginationError(receipt, data, effectiveOffset, key, raw, nil, "工作伙伴关联事项回执的 "+key+" 字段类型无效")
			}
			hasMore = b
			hasExplicitMore = true
			rawMoreKey = key
			rawMoreVal = b
			break
		}
	}
	if !hasItems {
		if hasExplicitMore && hasMore {
			return nil, contextDQPartnerPaginationError(receipt, data, effectiveOffset, rawMoreKey, rawMoreVal, data["itemsNextOffset"], "工作伙伴关联事项声明存在下一页，但缺少有效的 items 列表")
		}
		if itemsPresent && rawItems != nil {
			return nil, contextDQPartnerPaginationError(receipt, data, effectiveOffset, rawMoreKey, rawMoreVal, data["itemsNextOffset"], "工作伙伴关联事项回执的 items 字段类型无效")
		}
		return nil, nil
	}
	count := len(items)
	nextToken := ""
	if hasExplicitMore {
		if hasMore {
			var (
				foundOffset bool
				rawOffset   any
				nextOffset  int
				validOffset bool
			)
			for _, key := range []string{"itemsNextOffset", "nextOffset"} {
				if raw, exists := data[key]; exists && raw != nil {
					foundOffset = true
					rawOffset = raw
					if parsed, ok := contextGeneration(raw); ok && parsed >= 0 {
						nextOffset = parsed
						validOffset = true
					}
					break
				}
			}
			if !foundOffset {
				return nil, contextDQPartnerPaginationError(receipt, data, effectiveOffset, rawMoreKey, rawMoreVal, nil, "工作伙伴关联事项声明存在下一页，但缺少有效的 itemsNextOffset")
			}
			if !validOffset {
				return nil, contextDQPartnerPaginationError(receipt, data, effectiveOffset, rawMoreKey, rawMoreVal, rawOffset, "工作伙伴关联事项的 itemsNextOffset 不是有效非负整数")
			}
			if nextOffset <= effectiveOffset {
				return nil, contextDQPartnerPaginationError(receipt, data, effectiveOffset, rawMoreKey, rawMoreVal, rawOffset, "工作伙伴关联事项的 itemsNextOffset 未严格前进，无法继续翻页")
			}
			nextToken = strconv.Itoa(nextOffset)
		}
	} else if effectiveLimit > 0 && count >= effectiveLimit {
		hasMore = true
		nextToken = strconv.Itoa(effectiveOffset + count)
	}
	return &output.Meta{
		Count: output.NewCount(count),
		Pagination: &output.Pagination{
			EndpointExhausted: !hasMore,
			NextToken:         nextToken,
			Items:             count,
			Pages:             1,
		},
	}, nil
}

func contextDQPartnerPaginationError(receipt, data map[string]any, effectiveOffset int, moreKey string, rawMore, rawOffset any, message string) error {
	traceID := firstNonEmpty(contextBusinessTraceID(receipt), contextBusinessTraceID(data))
	requestID := firstNonEmpty(contextBusinessRequestID(receipt), contextBusinessRequestID(data))
	details := map[string]any{
		"mcp_tool":        contextDQPartnerGetTool,
		"effectiveOffset": effectiveOffset,
	}
	if moreKey != "" {
		details[moreKey] = rawMore
	}
	if rawOffset != nil {
		details["itemsNextOffset"] = rawOffset
	}
	if requestID != "" {
		details["requestId"] = requestID
	}
	if code := firstNonEmpty(stringMapValue(receipt, "code"), stringMapValue(data, "code")); code != "" {
		details["upstreamCode"] = code
	}
	return apperrors.NewAPI(message,
		apperrors.WithReason("pagination_inconsistent"),
		apperrors.WithHint("保留原始响应并停止翻页；不要把当前页当作完整结果。"),
		apperrors.WithDetails(details),
		apperrors.WithTraceID(traceID),
	)
}

func renderContextDQPartnerListTable(w io.Writer, raw any) error {
	receipt, ok := raw.(map[string]any)
	if !ok {
		return output.Write(w, output.FormatTable, raw)
	}
	data := contextDQDataMap(receipt)
	partners, _ := data["partners"].([]any)
	var body strings.Builder
	fmt.Fprintf(&body, "重点工作伙伴 · 共 %d 位\n", len(partners))
	if msg := firstNonEmpty(stringMapValue(receipt, "message"), stringMapValue(data, "message")); msg != "" {
		fmt.Fprintf(&body, "说明: %s\n", output.SanitizeForTerminal(msg))
	}
	if len(partners) == 0 {
		body.WriteString("当前暂无工作伙伴数据。按姓名/花名查找同事请用: dws ec dq person resolve --query \"<称呼>\" --format json\n")
		_, err := io.WriteString(w, body.String())
		return err
	}
	for i, item := range partners {
		partner, _ := item.(map[string]any)
		ccID := stringMapValue(partner, "ccPersonId")
		name := firstNonEmpty(stringMapValue(partner, "displayName"), stringMapValue(partner, "name"), stringMapValue(partner, "nick"), ccID)
		dept := stringMapValue(partner, "dept")
		tier := stringMapValue(partner, "tier")
		lastAt := stringMapValue(partner, "lastInteractionAt")
		var header []string
		header = append(header, output.SanitizeForTerminal(name))
		if dept != "" {
			header = append(header, output.SanitizeForTerminal(dept))
		}
		if tier != "" {
			header = append(header, "层级:"+output.SanitizeForTerminal(tier))
		}
		if ccID != "" {
			header = append(header, "ccPersonId="+output.SanitizeForTerminal(ccID))
		}
		fmt.Fprintf(&body, "[%d] %s\n", i+1, strings.Join(header, " · "))

		recent, _ := partner["items"].([]any)
		if len(recent) == 0 {
			recent, _ = partner["recentItems"].([]any)
		}
		var subParts []string
		if lastAt != "" {
			subParts = append(subParts, "最近互动: "+output.SanitizeForTerminal(lastAt))
		}
		if total, ok := contextDQWholeInt(partner["itemsTotal"]); ok {
			subParts = append(subParts, fmt.Sprintf("关联事项: %d/%d", len(recent), total))
		} else if len(recent) > 0 {
			subParts = append(subParts, fmt.Sprintf("关联事项: %d", len(recent)))
		}
		if len(subParts) > 0 {
			fmt.Fprintf(&body, "    %s\n", strings.Join(subParts, " · "))
		}
		for _, r := range recent {
			it, _ := r.(map[string]any)
			title := firstNonEmpty(stringMapValue(it, "title"), stringMapValue(it, "summary"), stringMapValue(it, "itemId"))
			status := stringMapValue(it, "status")
			priority := stringMapValue(it, "priority")
			if title != "" {
				tag := strings.Trim(strings.Join([]string{priority, status}, "/"), "/")
				if tag != "" {
					fmt.Fprintf(&body, "    - [%s] %s\n", output.SanitizeForTerminal(tag), output.SanitizeForTerminal(title))
				} else {
					fmt.Fprintf(&body, "    - %s\n", output.SanitizeForTerminal(title))
				}
			}
		}
	}
	body.WriteString("下一步: 原样传 data.data.partners[].ccPersonId 查看详情 → dws ec dq partner get --person-id <ccPersonId> --include-items --format json\n")
	_, err := io.WriteString(w, body.String())
	return err
}

func renderContextDQPartnerDetailTable(w io.Writer, raw any) error {
	receipt, ok := raw.(map[string]any)
	if !ok {
		return output.Write(w, output.FormatTable, raw)
	}
	data := contextDQDataMap(receipt)
	wp, _ := data["workPartner"].(map[string]any)
	collab, _ := data["collaborator"].(map[string]any)
	partner, _ := data["partner"].(map[string]any)

	ccID := firstNonEmpty(stringMapValue(wp, "ccPersonId"), stringMapValue(collab, "ccPersonId"), stringMapValue(partner, "ccPersonId"), stringMapValue(data, "ccPersonId"))
	name := firstNonEmpty(stringMapValue(wp, "displayName"), stringMapValue(collab, "displayName"), stringMapValue(partner, "displayName"), stringMapValue(partner, "name"), stringMapValue(data, "name"), ccID)
	realName := stringMapValue(collab, "realName")
	dept := firstNonEmpty(stringMapValue(wp, "dept"), stringMapValue(collab, "dept"), stringMapValue(partner, "dept"))
	tier := firstNonEmpty(stringMapValue(wp, "tier"), stringMapValue(partner, "tier"), stringMapValue(data, "tier"))
	lastAt := firstNonEmpty(stringMapValue(wp, "lastInteractionAt"), stringMapValue(partner, "lastInteractionAt"))

	var body strings.Builder
	var header []string
	if name != "" {
		header = append(header, output.SanitizeForTerminal(name))
	}
	if realName != "" && realName != name {
		header = append(header, "实名:"+output.SanitizeForTerminal(realName))
	}
	if dept != "" {
		header = append(header, output.SanitizeForTerminal(dept))
	}
	if tier != "" {
		header = append(header, "层级:"+output.SanitizeForTerminal(tier))
	}
	if ccID != "" {
		header = append(header, "ccPersonId="+output.SanitizeForTerminal(ccID))
	}
	fmt.Fprintf(&body, "工作伙伴详情 · %s\n", strings.Join(header, " · "))
	if lastAt != "" {
		fmt.Fprintf(&body, "最近互动: %s\n", output.SanitizeForTerminal(lastAt))
	}
	if relSummary := stringMapValue(collab, "relationshipSummary"); relSummary != "" {
		fmt.Fprintf(&body, "协作资料: %s\n", output.SanitizeForTerminal(relSummary))
	}
	if dims, ok := wp["dimensions"].(map[string]any); ok && len(dims) > 0 {
		var dimParts []string
		for _, pair := range [][2]string{
			{"dmActiveDays", "单聊活跃天"},
			{"groupDirectInteractions", "群内直接互动"},
			{"sharedActiveGroups", "共同活跃群"},
			{"sharedMeetings", "共同会议"},
			{"sharedWorkItems", "共同事项"},
			{"dependsOnMeItems", "待我处理"},
			{"dependsOnThemItems", "待对方处理"},
		} {
			if n, ok := contextDQWholeInt(dims[pair[0]]); ok {
				dimParts = append(dimParts, fmt.Sprintf("%s=%d", pair[1], n))
			}
		}
		if len(dimParts) > 0 {
			fmt.Fprintf(&body, "互动指标: %s\n", strings.Join(dimParts, " · "))
		}
	}
	if items, ok := data["items"].([]any); ok {
		fmt.Fprintf(&body, "关联事项: %d 条\n", len(items))
		for i, rawItem := range items {
			it, _ := rawItem.(map[string]any)
			title := firstNonEmpty(stringMapValue(it, "title"), stringMapValue(it, "summary"), stringMapValue(it, "itemId"))
			status := stringMapValue(it, "status")
			priority := stringMapValue(it, "priority")
			itemID := stringMapValue(it, "itemId")
			tag := strings.Trim(strings.Join([]string{priority, status}, "/"), "/")
			if tag != "" {
				fmt.Fprintf(&body, "  [%d] [%s] %s (%s)\n", i+1, output.SanitizeForTerminal(tag), output.SanitizeForTerminal(title), output.SanitizeForTerminal(itemID))
			} else {
				fmt.Fprintf(&body, "  [%d] %s (%s)\n", i+1, output.SanitizeForTerminal(title), output.SanitizeForTerminal(itemID))
			}
		}
	}
	if docs, ok := data["knowledge"].([]any); ok && len(docs) > 0 {
		fmt.Fprintf(&body, "协作资料条目: %d 条\n", len(docs))
	}
	_, err := io.WriteString(w, body.String())
	return err
}
