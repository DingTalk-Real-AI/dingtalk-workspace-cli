// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package app

import (
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd/contract"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/helpers"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
	"github.com/spf13/cobra"
)

const contextReadTool = "read"

func mountContextRetrieval(root *cobra.Command, runtime *contextRuntime) {
	scope := corecmd.FlagSpec{Name: "context-set", Kind: corecmd.KindStringSlice, Bind: "contextSetIds", Usage: "限定知识空间 ID，可重复"}
	source := corecmd.FlagSpec{Name: "source", Kind: corecmd.KindStringSlice, Bind: "sources", Enum: []string{"raw", "wiki"}, Usage: "证据来源 raw（原文）或 wiki，可重复"}
	query := corecmd.FlagSpec{Name: "query", Bind: "query", Usage: "自然语言问题", Required: true, MarkRequired: true, Trim: true}
	title := corecmd.FlagSpec{Name: "query", Bind: "query", Usage: "标题、文件名或 Wiki 路径关键词，省略时浏览目录", OmitEmpty: true}
	prefix := corecmd.FlagSpec{Name: "path-prefix", Bind: "pathPrefix", Usage: "Wiki 相对目录前缀，最多 1024 UTF-8 字节", OmitEmpty: true}
	cursor := corecmd.FlagSpec{Name: "cursor", Bind: "cursor", Usage: "原样传入上一页 nextCursor，保留其他查询条件", OmitEmpty: true}
	topK := corecmd.FlagSpec{Name: "top-k", Bind: "topK", Kind: corecmd.KindInt, Default: "10", Usage: "最多返回条数（1–50）"}
	limit := corecmd.FlagSpec{Name: "limit", Bind: "limit", Kind: corecmd.KindInt, Default: "20", Usage: "本页条数（1–100）"}
	graphTopK, graphLimit := topK, limit
	graphTopK.Usage = "最多返回实体或关系条数（1–20）"
	graphLimit.Usage = "本页一跳关系条数（1–50）"
	entity := corecmd.FlagSpec{Name: "entity-ref", Bind: "entityRef", Required: true, MarkRequired: true, Usage: "图谱查询返回的 entityRef。可直接传引用值或单个 JSON 字符串"}

	root.AddCommand(
		newContextRetrievalCommand(runtime, "search", "ask", contextAskTool,
			"根据自然语言检索原文和 Wiki 的证据",
			"省略空间时由服务端发现可查询范围。完整返回时用 --format table 逐条查看证据，--format pretty 或 JSON 查看详情。将每条 readRef 原样交给 dws ec read --read-ref。只有文档 ID 或展示链接时，先用 ec find 取得回读引用。\n\npartial_failure（退出码 7）表示检索范围不完整。table 仍显示嵌套结果，可在原命令末尾追加以下参数逐条查看已有证据，核对 sourceResults 和 errors 后再判断覆盖范围：\n  --jq '.outcome, ((.data.succeeded[0].result // .data) | (.evidence[] | {title,kind,snippet,readRef}), {sourceResults,errors})'\n\n"+contextFindSpecGuidance,
			"dws ec search --query '发布窗口和放行条件是什么？' --source raw",
			[]corecmd.FlagSpec{query, scope, source, topK,
				{Name: "original-query", Bind: "originalQuery", OmitEmpty: true, Usage: "原始问题文本"},
			}, "evidence", false),
		newContextRetrievalCommand(runtime, "find", "find", "find",
			"按标题、文件名或路径定位知识对象",
			"需要传 --context-set。省略 --query 时浏览目录或文件清单。返回对象元数据和可用的 readRef。自然语言问答使用 ec search。",
			"dws ec find --context-set <空间ID> --query '验收说明'",
			[]corecmd.FlagSpec{scope, source, title, prefix, limit, cursor}, "items", true),
		newContextRetrievalCommand(runtime, "grep", "grep", "grep",
			"按字面字符串匹配原文和 Wiki 正文",
			"传 --context-set 或 --read-ref。已有回读引用时原样传入，可重复，最多 64 条。--path-prefix 与 --read-ref 互斥。含 ASCII 大写字母的模式区分大小写。用返回的 readRef 展开命中位置。",
			"dws ec grep --context-set <空间ID> --pattern EC_TIMEOUT",
			[]corecmd.FlagSpec{scope, source, prefix, limit, cursor,
				{Name: "pattern", Bind: "pattern", Required: true, MarkRequired: true, Usage: "字面匹配文本，保留原始空格"},
				{Name: "read-ref", Bind: "readRefs", Kind: corecmd.KindStringSlice, Usage: "先前工具返回的真实回读引用，可重复"},
			}, "matches", true),
		newContextRetrievalCommand(runtime, "graph-search", "graph_search", "graph_search",
			"从已发布知识图谱检索实体和关系",
			"省略空间时由服务端发现范围。将有权限的 entityRef 交给 ec graph-expand。遇到 GRAPH_NOT_READY 时先核对空间的图谱状态。",
			"dws ec graph-search --context-set <空间ID> --query '蓝杉站点属于哪个项目？'",
			[]corecmd.FlagSpec{scope, query, graphTopK}, "items", false),
		newContextRetrievalCommand(runtime, "graph-expand", "graph_expand", "graph_expand",
			"按实体引用分页展开一跳关系",
			"从 graph-search 或 graph-expand 回执取 entityRef。用 jq 提取时可加 -r 取得纯字符串。分页须保持 entityRef 和 direction 一致。展开邻居时使用邻居的 entityRef，并从第一页开始。证据中的 readRef 可交给 ec read。",
			"dws ec graph-expand --entity-ref '<实体引用>' --direction both",
			[]corecmd.FlagSpec{entity, cursor, graphLimit,
				{Name: "direction", Bind: "direction", Default: "both", Enum: []string{"in", "out", "both"}, Usage: "关联方向 in、out 或 both"},
			}, "edges", true),
	)
}

func newContextRetrievalCommand(runtime *contextRuntime, name, identity, tool, title, guidance, example string, flags []corecmd.FlagSpec, collection string, paged bool) *cobra.Command {
	parameters := make([]contract.ParamDecl, 0, len(flags))
	for _, flag := range flags {
		parameters = append(parameters, contract.ParamDecl{Name: flag.Name, Property: flag.Bind, Description: flag.Usage})
	}
	decl := corecmd.ContractDecl{
		Identity: contract.ToolIdentitySpec{
			ProductID: "ec", Name: identity, CanonicalPath: "ec." + identity,
			CLIPath: "ec " + name, PrimaryCLIPath: "ec " + name,
		},
		Description: title, Parameters: parameters, Result: contextRetrievalResultSpec(tool, collection),
		Interface: contextCompositeInterface("通过 10780 调用 " + tool + "。MCP 网关注入身份，HSF 校验权限"),
		Selection: contract.SelectionSpec{
			AgentSummary: title, UseWhen: []string{guidance},
			AvoidWhen: []string{"创建空间、导入资料或触发学习时使用相应的写入命令"}, Examples: []string{example},
		},
	}
	if paged {
		decl.Pagination = &contract.PaginationSpec{Kind: contract.PaginationKindCursor, CursorParameter: "cursor", MetaPath: contract.PaginationMetaPath, EndpointExhaustedPath: contract.PaginationExhaustedPath, NextTokenPath: contract.PaginationNextTokenPath}
	}
	return newContextLeaf(corecmd.Spec{
		Use: name, Short: title, Long: title + "。\n\n" + guidance, Example: example,
		Flags: flags, Contract: decl, Safety: contextReadSafety(), OutputRollout: output.RolloutUnifiedActive,
		ResultInvoke: func(c *corecmd.Ctx, args map[string]any) (output.CommandResult, error) {
			request, err := contextRetrievalRequest(tool, args)
			if err != nil {
				return nil, err
			}
			return runtime.retrieve(c, tool, request, collection, paged)
		},
	})
}

func contextRetrievalResultFields(collection string) map[string]any {
	objects := func(description string) map[string]any {
		return map[string]any{"type": "array", "description": description, "items": map[string]any{"type": "object", "additionalProperties": true}}
	}
	fields := map[string]any{
		"status":        contextLearningField("string", "业务覆盖状态 complete、partial 或 error"),
		"sourceResults": objects("各检索来源的覆盖状态"),
		"errors":        objects("服务端返回的业务错误"),
		"total":         contextLearningField("integer", "部分失败时的覆盖单元数"),
		"succeeded":     objects("已确认的结果"),
		"failed":        objects("明确失败的覆盖单元"),
		"unknown":       objects("无法确认的覆盖单元"),
		"tool":          contextLearningField("string", "预览对应的工具"),
		"executed":      contextLearningField("boolean", "请求是否已执行"),
		"request":       contextLearningField("object", "预览中的工具入参"),
	}
	if collection != "" {
		fields[collection] = objects("服务端确认返回的结果")
	}
	return fields
}

func contextRetrievalResultSpec(tool, collection string) *contract.ResultSpec {
	fields := contextRetrievalResultFields(collection)
	fields["entity"] = contextLearningField("object", "图谱展开的中心实体")
	fields["nextCursor"] = map[string]any{"type": []string{"string", "null"}, "description": "服务端续页游标，原样传入"}
	switch tool {
	case "find", "grep":
		fields["scanComplete"] = contextLearningField("boolean", "服务端是否已扫描请求范围")
		fields["appliedLimit"] = contextLearningField("integer", "服务端实际使用的每页条数上限")
		if tool == "grep" {
			fields["scannedTargets"] = contextLearningField("integer", "本次已扫描的目标数")
			fields["readBytes"] = contextLearningField("integer", "本次扫描读取的字节数")
		}
	case "graph_search":
		fields["appliedTopK"] = contextLearningField("integer", "服务端实际使用的实体或关系条数上限")
	case "graph_expand":
		fields["appliedDirection"] = contextLearningField("string", "服务端实际使用的关系方向")
		fields["appliedLimit"] = contextLearningField("integer", "服务端实际使用的一跳关系条数上限")
	}
	return contextResultSpec([]contract.ResultOutcome{contract.ResultOutcomeSuccess, contract.ResultOutcomePartialFailure, contract.ResultOutcomeFailure}, fields)
}

func contextRetrievalRequest(tool string, args map[string]any) (map[string]any, error) {
	request := maps.Clone(args)
	ids, _ := args["contextSetIds"].([]string)
	scope := make([]string, 0, len(ids))
	for _, id := range ids {
		if err := contextSourceSetID(id); err != nil {
			return nil, err
		}
		if !slices.Contains(scope, id) {
			scope = append(scope, id)
		}
	}
	maxSpaces := 10
	if tool == contextAskTool || tool == "graph_search" {
		maxSpaces = 50
	}
	if len(scope) > maxSpaces {
		return nil, apperrors.NewValidation(fmt.Sprintf("--context-set 最多支持 %d 个不同空间", maxSpaces))
	}
	if len(scope) == 0 {
		delete(request, "contextSetIds")
	} else {
		request["contextSetIds"] = scope
	}

	for _, field := range []string{"query", "originalQuery", "pattern"} {
		if text, present := args[field].(string); present && (strings.TrimSpace(text) == "" || !utf8.ValidString(text) || len(text) > 4096) {
			return nil, apperrors.NewValidation(field + " 必须为非空文本且最多 4096 UTF-8 字节")
		}
	}
	maxResults, maxEdges := 50, 100
	if tool == "graph_search" {
		maxResults = 20
	}
	if tool == "graph_expand" {
		maxEdges = 50
	}
	for _, bound := range []struct {
		name string
		max  int
	}{{"limit", maxEdges}, {"topK", maxResults}} {
		if value, exists := args[bound.name].(int); exists && (value < 1 || value > bound.max) {
			return nil, apperrors.NewValidation(fmt.Sprintf("%s 必须在 1–%d 之间", bound.name, bound.max))
		}
	}
	if selected, ok := args["sources"].([]string); ok && len(selected) > 0 {
		sources := make([]string, 0, len(selected))
		for _, source := range selected {
			if !slices.Contains(sources, source) {
				sources = append(sources, source)
			}
		}
		request["sources"] = sources
	} else {
		delete(request, "sources")
	}
	if prefix := stringMapValue(args, "pathPrefix"); prefix != "" && !contextValidRetrievalPrefix(prefix) {
		return nil, apperrors.NewValidation("--path-prefix 必须为最多 1024 UTF-8 字节的 Wiki 相对目录，路径中不能含空段、.、..、反斜线或冒号")
	}

	switch tool {
	case "find":
		if len(scope) == 0 {
			return nil, apperrors.NewValidation("ec find 需要 --context-set。自然语言检索使用 ec search")
		}
	case "grep":
		refs, _ := args["readRefs"].([]string)
		if len(refs) == 0 {
			delete(request, "readRefs")
			if len(scope) == 0 {
				return nil, apperrors.NewValidation("ec grep 需要 --context-set 或 --read-ref")
			}
		} else {
			if stringMapValue(args, "pathPrefix") != "" {
				return nil, apperrors.NewValidation("--read-ref 与 --path-prefix 互斥")
			}
			if len(refs) > 64 {
				return nil, apperrors.NewValidation("--read-ref 最多支持 64 条引用")
			}
			total := 0
			for _, ref := range refs {
				total += len(ref)
				if strings.TrimSpace(ref) == "" || !utf8.ValidString(ref) || len(utf16.Encode([]rune(ref))) > 24032 || total > 65536 {
					return nil, apperrors.NewValidation("回读引用每条最多 24032 字符，合计不超过 64 KiB")
				}
			}
		}
	case "graph_expand":
		ref := stringMapValue(args, "entityRef")
		if strings.HasPrefix(strings.TrimSpace(ref), "\"") {
			if !utf8.ValidString(ref) || json.Unmarshal([]byte(ref), &ref) != nil {
				return nil, apperrors.NewValidation("--entity-ref 的 JSON 字符串无效，请用 jq -r 提取图谱回执中的 entityRef")
			}
		}
		if strings.TrimSpace(ref) == "" || !utf8.ValidString(ref) || len(ref) > 65536 {
			return nil, apperrors.NewValidation("--entity-ref 需为非空且不超过 65536 UTF-8 字节的实体引用")
		}
		request["entityRef"] = ref
	}
	return request, nil
}

func contextValidRetrievalPrefix(prefix string) bool {
	if len(prefix) > 1024 || !utf8.ValidString(prefix) || strings.TrimSpace(prefix) == "" || strings.ContainsAny(prefix, "\\:") || strings.IndexFunc(prefix, unicode.IsControl) >= 0 {
		return false
	}
	for _, segment := range strings.Split(strings.TrimRight(prefix, "/"), "/") {
		if segment == "" || segment == "." || segment == ".." {
			return false
		}
	}
	return true
}

func (r *contextRuntime) retrieve(c *corecmd.Ctx, tool string, request map[string]any, collection string, paged bool) (output.CommandResult, error) {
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
		return nil, err
	}
	if tool == contextAskTool && output.ResolveFormat(c.Command(), output.FormatJSON) == output.FormatTable {
		return contextRetrievalOutput(tool, payload, collection, paged, output.WithTablePresentation(renderContextSearchTable))
	}
	return contextRetrievalOutput(tool, payload, collection, paged)
}

func renderContextSearchTable(w io.Writer, data any) error {
	payload := data.(map[string]any)
	evidence := payload["evidence"].([]any)
	var body strings.Builder
	if len(evidence) == 0 {
		body.WriteString("未找到匹配的证据。\n")
	}
	for i, item := range evidence {
		hit, _ := item.(map[string]any)
		title := strings.Join(strings.Fields(output.SanitizeForTerminal(stringMapValue(hit, "title"))), " ")
		kind := strings.Join(strings.Fields(output.SanitizeForTerminal(stringMapValue(hit, "kind"))), " ")
		snippet := strings.Join(strings.Fields(output.SanitizeForTerminal(stringMapValue(hit, "snippet"))), " ")
		if i > 0 {
			body.WriteByte('\n')
		}
		fmt.Fprintf(&body, "%d. %s\n", i+1, firstNonEmpty(title, "标题未返回"))
		fmt.Fprintf(&body, "   来源 %s\n", firstNonEmpty(kind, "未返回"))
		fmt.Fprintf(&body, "   证据 %s\n", firstNonEmpty(snippet, "原句未返回"))
		ref, _ := hit["readRef"].(string)
		switch {
		case strings.TrimSpace(ref) == "":
			body.WriteString("   回读引用未返回\n")
		case helpers.ShellQuoteArg(ref) != ref:
			body.WriteString("   回读 请将 JSON 中的 readRef 原样传给 dws ec read --read-ref\n")
		default:
			fmt.Fprintf(&body, "   回读 dws ec read --read-ref=%s\n", ref)
		}
	}
	_, err := io.WriteString(w, body.String())
	return err
}

func contextRetrievalOutput(tool string, payload map[string]any, collection string, paged bool, opts ...output.ResultOption) (output.CommandResult, error) {
	status := stringMapValue(payload, "status")
	if status == "error" {
		return nil, contextRetrievalFailure(tool, payload)
	}
	items, hasItems := payload[collection].([]any)
	if (status != "complete" && status != "partial") || (collection != "" && !hasItems) {
		return nil, apperrors.NewAPI("知识检索回执缺少有效状态或结果集合", apperrors.WithReason("context_output_contract_missing"), apperrors.WithDetails(map[string]any{"mcp_tool": tool}))
	}
	if tool == contextReadTool {
		if _, exists := payload["content"].(string); !exists {
			return nil, apperrors.NewAPI("正文回读未返回 content", apperrors.WithReason("context_output_contract_missing"))
		}
	}
	if paged {
		next := stringMapValue(payload, "nextCursor")
		if raw := payload["nextCursor"]; raw != nil {
			if _, ok := raw.(string); !ok {
				return nil, apperrors.NewAPI("知识检索返回无效分页游标", apperrors.WithReason("context_invalid_cursor"))
			}
		}
		if next != "" || status == "complete" {
			opts = append(opts, output.WithMeta(&output.Meta{Pagination: &output.Pagination{EndpointExhausted: next == "", NextToken: next, Items: len(items), Pages: 1}}))
		}
	}
	if status == "complete" {
		return output.Success(payload, opts...), nil
	}
	usable := len(items) > 0 || stringMapValue(payload, "content") != "" || payload["entity"] != nil
	if routes, ok := payload["sourceResults"].([]any); ok {
		for _, entry := range routes {
			route, _ := entry.(map[string]any)
			usable = usable || stringMapValue(route, "status") == "complete"
		}
	}
	if !usable {
		return nil, contextRetrievalFailure(tool, payload)
	}
	// The response has one usable result and one fixed, distinct unknown entry.
	partial, _ := output.NewPartialData(2, []any{map[string]any{"id": "result", "result": payload}}, nil,
		[]output.PartialUnknownEntry{{ID: "coverage", Reason: "检索覆盖不完整，按 sourceResults 和 errors 核对可用范围"}})
	return output.Partial(partial, opts...), nil
}

func contextRetrievalFailure(tool string, payload map[string]any) error {
	code := ""
	if entries, ok := payload["errors"].([]any); ok && len(entries) > 0 {
		first, _ := entries[0].(map[string]any)
		code = stringMapValue(first, "code")
	}
	if code == "" {
		if routes, ok := payload["sourceResults"].([]any); ok {
			for _, entry := range routes {
				route, _ := entry.(map[string]any)
				if code = stringMapValue(route, "reason"); code != "" {
					break
				}
			}
		}
	}
	details := map[string]any{"mcp_tool": tool}
	for _, key := range []string{"status", "errors", "sourceResults"} {
		if value, exists := payload[key]; exists {
			details[key] = value
		}
	}
	return apperrors.NewAPI("知识检索未获得可用结果", apperrors.WithReason("context_retrieval_incomplete"), apperrors.WithDetails(details),
		apperrors.WithServerDiag(apperrors.ServerDiagnostics{ServerErrorCode: code, TraceID: contextBusinessTraceID(payload)}))
}
