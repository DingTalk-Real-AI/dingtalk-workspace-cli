// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package app

import (
	"encoding/json"
	"errors"
	"strings"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd/contract"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/jsonutil"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
	"github.com/spf13/cobra"
)

const (
	contextCustomerGraphSearchTool = "customer_graph_search"
	contextCustomerGraphGetTool    = "customer_graph_get"
	contextCustomerGraphGuidance   = "查当前登录身份获授权的客户、联系人及业务关系，使用 ec customer-graph-search，再用结果中的 ID 执行 ec customer-graph-get。"
)

func mountContextCustomerGraph(root *cobra.Command, runtime *contextRuntime) {
	cursor := corecmd.FlagSpec{Name: "cursor", OmitEmpty: true, Usage: "原样传入上一页 next_cursor，保留其他查询条件"}
	filters := corecmd.FlagSpec{Name: "filters", OmitEmpty: true, Trim: true, Usage: "筛选条件 JSON 对象，例如 {\"match_status\":\"confirmed\"}"}
	topK := corecmd.FlagSpec{Name: "top-k", Bind: "top_k", Kind: corecmd.KindInt, Usage: "每页 1–50 条。首页默认 10，续页省略时沿用首页大小"}
	limit := corecmd.FlagSpec{Name: "limit", Kind: corecmd.KindInt, Usage: "关系页每页 1–50 条。首页默认 20，续页省略时沿用首页大小"}

	root.AddCommand(
		newContextCustomerGraphCommand(runtime, "customer-graph-search", contextCustomerGraphSearchTool, "检索获授权的客户图谱",
			"传 --query、--type 或 --filters 查询当前组织下有权访问的客户、联系人及业务事项。查客户列表时传 --type customer，可加客户名或 filters.tags。用 source_result.total_count 回答客户总数。has_more 为 true 且有 next_cursor 时原样续页，保持查询条件。用 items[].id 回查详情，证据 ID 同样可原样回查。",
			"dws ec customer-graph-search --query '某客户有哪些正在跟进的商机？' --type opportunity",
			[]corecmd.FlagSpec{
				{Name: "query", Usage: "客户名称或业务问题，可省略以按类型或条件检索", OmitEmpty: true, Trim: true},
				{Name: "type", Bind: "types", Kind: corecmd.KindStringSlice, Usage: "结果类型，可重复或用逗号分隔", Enum: []string{"customer", "contact", "project", "opportunity", "requirement", "risk", "interaction", "action", "complaint", "group"}},
				topK, cursor, filters,
			},
			[]corecmd.Constraint{{Kind: corecmd.AtLeastOne, Flags: []string{"query", "type", "filters"}}}, topK.Name),
		newContextCustomerGraphCommand(runtime, "customer-graph-get", contextCustomerGraphGetTool, "回查客户图谱详情、证据或关系",
			"使用搜索或详情回执返回的完整 cg1 或 cg2 ID。客户概览省略 --relation。查询联系人等分类使用 --relation。查询指定分类时可用 --limit、--cursor 或 --filters，筛选支持 match_status、source_types、states 和 time_range。续页保持原 ID、分类和筛选。遇到快照变化时重新检索取得 ID。",
			"dws ec customer-graph-get --id '<检索回执中的 ID>' --relation contacts",
			[]corecmd.FlagSpec{
				contextRequiredFlag("id", "id", "客户图谱回执中的完整对象或证据 ID"),
				{Name: "relation", OmitEmpty: true, Usage: "客户关系分类，省略时读概览", Enum: []string{"overview", "risks", "contacts", "projects", "requirements", "opportunities", "actions"}},
				limit, cursor, filters,
			}, nil, limit.Name),
	)
}

func newContextCustomerGraphCommand(runtime *contextRuntime, name, tool, title, guidance, example string, flags []corecmd.FlagSpec, constraints []corecmd.Constraint, pageSizeFlag string) *cobra.Command {
	path := "ec " + name
	parameters := make([]contract.ParamDecl, 0, len(flags))
	for _, flag := range flags {
		property := flag.Bind
		if property == "" {
			property = flag.Name
		}
		parameters = append(parameters, contract.ParamDecl{Name: flag.Name, Property: property, Description: flag.Usage})
	}
	fields := map[string]any{
		"status":        contextLearningField("string", "客户图谱快照状态 completed 或 partial"),
		"items":         map[string]any{"type": "array", "items": map[string]any{"type": "object"}, "description": "命中或关系条目，使用回执 ID 回查"},
		"item":          contextLearningField("object", "详情或证据对象"),
		"source_result": contextLearningField("object", "来源覆盖和计数，客户总数见 total_count"),
		"snapshot":      contextLearningField("object", "图谱快照信息"),
		"evidence":      map[string]any{"type": "array", "items": map[string]any{"type": "object"}, "description": "授权的证据"},
		"has_more":      contextLearningField("boolean", "服务端是否声明还有后续结果"),
		"next_cursor":   map[string]any{"type": []string{"string", "null"}, "description": "服务端续页游标，原样传入 --cursor"},
		"tool":          contextLearningField("string", "请求预览对应的工具"),
		"request":       contextLearningField("object", "工具请求预览"),
		"executed":      contextLearningField("boolean", "请求是否已执行"),
	}

	return newContextLeaf(corecmd.Spec{
		Use: name, Short: title, Long: guidance + "\n\n" + contextCitationGuidance, Example: example,
		Flags: flags, Constraints: constraints, Safety: contextReadSafety(), OutputRollout: output.RolloutUnifiedActive,
		Contract: corecmd.ContractDecl{
			Identity:    contract.ToolIdentitySpec{ProductID: "ec", Name: tool, CanonicalPath: "ec." + tool, CLIPath: path, PrimaryCLIPath: path},
			Description: title,
			Parameters:  parameters,
			Interface:   contextCompositeInterface("通过 Context MCP 10780 调用 " + tool + "，网关注入可信身份"),
			Selection: contract.SelectionSpec{
				AgentSummary: title,
				UseWhen:      []string{guidance},
				AvoidWhen:    []string{"查询知识空间的实体和关系时，使用 ec graph-search 或 ec graph-expand"},
				Examples:     []string{example},
			},
			Pagination: &contract.PaginationSpec{Kind: contract.PaginationKindCursor, CursorParameter: "cursor", MetaPath: contract.PaginationMetaPath, EndpointExhaustedPath: contract.PaginationExhaustedPath, NextTokenPath: contract.PaginationNextTokenPath},
			Result:     contextResultSpec([]contract.ResultOutcome{contract.ResultOutcomeSuccess, contract.ResultOutcomePartialFailure, contract.ResultOutcomeFailure}, fields),
		},
		ResultInvoke: func(c *corecmd.Ctx, args map[string]any) (output.CommandResult, error) {
			if c.Command().Flags().Changed(pageSizeFlag) {
				size, _ := c.Command().Flags().GetInt(pageSizeFlag)
				if size < 1 || size > 50 {
					return nil, apperrors.NewValidation("--" + pageSizeFlag + " 须为 1～50 的整数")
				}
			}
			if raw, ok := args["filters"].(string); ok {
				var filters map[string]any
				decoder := json.NewDecoder(strings.NewReader(raw))
				decoder.UseNumber()
				if jsonutil.RejectDuplicateObjectKeys([]byte(raw)) != nil || decoder.Decode(&filters) != nil || len(filters) == 0 {
					return nil, apperrors.NewValidation("--filters 须为非空、无重复字段的 JSON 对象")
				}
				args["filters"] = filters
			}
			return runtime.customerGraph(c, tool, args)
		},
	})
}

func (r *contextRuntime) customerGraph(c *corecmd.Ctx, tool string, args map[string]any) (output.CommandResult, error) {
	request := map[string]any{"payload": args}
	if c.DryRun() || r.dryRun() {
		return output.Success(map[string]any{"tool": tool, "request": request, "executed": false}, output.WithDryRun()), nil
	}
	ctx := c.Command().Context()
	session, err := r.session(ctx, contextSourceMCPID, nil)
	if err != nil {
		return nil, err
	}
	payload, err := session.call(ctx, tool, request)
	if err != nil {
		return nil, contextCustomerGraphError(err)
	}
	return contextCustomerGraphOutput(tool, payload, contextCustomerGraphPaged(tool, args))
}

// Only customer lists (optionally narrowed by query or tags) and relation pages require pagination.
func contextCustomerGraphPaged(tool string, args map[string]any) bool {
	if tool == contextCustomerGraphGetTool {
		relation := stringMapValue(args, "relation")
		return relation != "" && relation != "overview"
	}
	types, _ := args["types"].([]string)
	filters, _ := args["filters"].(map[string]any)
	for key := range filters {
		if key != "tags" {
			return false
		}
	}
	return len(types) == 1 && types[0] == "customer"
}

func contextCustomerGraphError(err error) error {
	var typed *apperrors.Error
	if !errors.As(err, &typed) || typed.Hint != "" {
		return err
	}
	hint := ""
	switch typed.ServerDiag.ServerErrorCode {
	case "VIEW_NOT_FOUND", "NOT_FOUND_OR_FORBIDDEN", "PERMISSION_DENIED":
		hint = "核对当前组织、登录身份的客户图谱角色，以及该身份是否可读已发布图谱。若仍失败，保留错误码和 Trace ID 供服务维护者核对。"
	case "PROJECTION_MISMATCH", "RESOURCE_NOT_FOUND":
		hint = "使用原授权范围执行 dws ec customer-graph-search，取得当前快照的 ID 后回查。"
	case "INVALID_CURSOR", "CURSOR_INVALID":
		hint = "保持原查询条件，去掉旧游标从首页开始，使用新回执的 next_cursor 续页。"
	default:
		return err
	}
	withHint := *typed
	withHint.Hint = hint
	withHint.Cause = err
	return &withHint
}

func contextCustomerGraphOutput(tool string, payload map[string]any, requirePage bool) (output.CommandResult, error) {
	status := stringMapValue(payload, "status")
	items, hasItems := payload["items"].([]any)
	item, hasItem := payload["item"].(map[string]any)
	if (status != "completed" && status != "partial") || (!hasItems && (requirePage || tool == contextCustomerGraphSearchTool || !hasItem || len(item) == 0)) {
		return nil, contextMCPToolError(apperrors.NewAPI("客户图谱回执缺少有效状态或结果",
			apperrors.WithReason("context_output_contract_missing"),
			apperrors.WithHint("保留当前命令和 Trace ID，请服务维护者核对客户图谱业务回执。"),
			apperrors.WithTraceID(contextBusinessTraceID(payload))), tool)
	}
	var options []output.ResultOption
	next, isString := payload["next_cursor"].(string)
	more, isBool := payload["has_more"].(bool)
	_, hasFlag := payload["has_more"]
	validCursor := payload["next_cursor"] == nil || (isString && next == strings.TrimSpace(next))
	validPage := isBool && validCursor && more == (next != "")
	incomplete := (requirePage || hasFlag || payload["next_cursor"] != nil) && !validPage
	if validPage {
		options = append(options, output.WithMeta(&output.Meta{Pagination: &output.Pagination{
			EndpointExhausted: !more, NextToken: next, Items: len(items), Pages: 1,
		}}))
	}
	if status == "completed" && !incomplete {
		return output.Success(payload, options...), nil
	}
	reason := "客户图谱快照覆盖不完整，请核对 snapshot 与 source_result"
	if incomplete {
		reason = "has_more 或 next_cursor 缺失、类型错误或相互矛盾。已保留本页结果，请勿据此判断已取全，保留查询条件和 Trace ID 供排查"
	}
	partial, _ := output.NewPartialData(2, []any{map[string]any{"id": "result", "result": payload}}, nil,
		[]output.PartialUnknownEntry{{ID: "coverage", Reason: reason}})
	return output.Partial(partial, options...), nil
}
