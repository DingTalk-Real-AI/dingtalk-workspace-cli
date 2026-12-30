// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package app

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"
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
	source := corecmd.FlagSpec{Name: "source", Kind: corecmd.KindStringSlice, Bind: "sources", Enum: []string{"raw", "wiki"}, Usage: "限定证据来源 raw（原文）或 wiki，可重复；省略时默认按空间可用能力同时查询"}
	query := corecmd.FlagSpec{Name: "query", Bind: "query", Usage: "自然语言检索问题（必填）", Required: true, MarkRequired: true, Trim: true}
	cursor := corecmd.FlagSpec{Name: "cursor", Bind: "cursor", Usage: "原样传入上一页 nextCursor（短游标 cur1_，有效期 5 分钟，仅限原工具且保持查询条件一致；过期返回 REF_EXPIRED 时需重新从第一页查询）", OmitEmpty: true}
	topK := corecmd.FlagSpec{Name: "top-k", Bind: "topK", Kind: corecmd.KindInt, Default: "10", Usage: "最多返回条数（1–50）"}
	detail := corecmd.FlagSpec{Name: "detail", Bind: "localDetail", Default: contextDetailSimple, Enum: []string{contextDetailSimple, contextDetailFull}, Usage: "输出细节：simple（默认精简，聚合错误与覆盖状态）或 full（完整原始字段与逐条证据评估）"}
	graphTopK := corecmd.FlagSpec{Name: "top-k", Bind: "topK", Kind: corecmd.KindInt, Default: "10", Usage: "最多返回实体或关系条数（1–20）"}
	graphLimit := corecmd.FlagSpec{Name: "limit", Bind: "limit", Kind: corecmd.KindInt, Default: "20", Usage: "本页一跳关系条数（1–50）"}
	entity := corecmd.FlagSpec{Name: "entity-ref", Bind: "entityRef", Required: true, MarkRequired: true, Usage: "图谱查询返回的 entityRef。可直接传引用值或单个 JSON 字符串"}

	mountContextLegacyRetrieval(root, runtime, scope, source, cursor)
	root.AddCommand(
		newContextRetrievalCommand(runtime, "search", "ask", contextAskTool,
			"根据自然语言检索原文和 Wiki 的证据",
			"根据自然语言问题在知识空间中检索原文与 Wiki 证据时",
			"省略空间时由服务端发现可查询范围。--source 仅接受 raw（原文）或 wiki，省略时默认按空间可用能力同时查询，请勿传入编译枚举 emb/graph；查图谱使用 ec graph-search。"+
				"默认 --detail simple 输出单行 JSON，保留每条命中和服务端返回的摘要，按同类原因聚合 errors/sourceResults，统一给出顶层 evidenceReview。需要完整字段或逐条 evidenceReview 时传 --detail full。"+
				"保留完整 snippet 和对应 readRef，勿按字符截断。需要减少输出时只筛选字段。分开查看 evidenceReview.evidenceState（证据可用性）与 coverageState（覆盖完整性）：单层空间未开启（CAPABILITY_DISABLED）、未就绪（INDEX_NOT_READY/WIKI_NOT_READY）、无结果和缺权限（PERMISSION_DENIED）分别判断。"+
				"将 readRef（wiki://、raw://）原样交给 dws ec read --read-ref（可配 --match / --context-lines 本地字面定位，长文档建议 --max-bytes 65536）。按目录浏览 Wiki 页面时，先用 ec tree 取得 readRef。\n\n"+
				"完全成功（success，退出码 0）读取 data.evidence；部分覆盖且有可用结果时返回 partial_failure（退出码 7），候选位于 data.succeeded[0].result.evidence。"+
				"已有可用证据时优先使用并按 readRef 回读原文，不要把有命中的 partial_failure 解释为检索失败，不要因部分覆盖反复重试，回复用户时不额外转述 partial 内部状态；仅整次零命中时才提示 RECALL_UNAVAILABLE。空数组只表示本次未命中。"+
				"检索失败（error）时查看错误码和修正提示。"+
				"可在原命令末尾追加以下参数查看已有证据、覆盖状态与聚合错误：\n  --jq '.outcome, ((.data.succeeded[0].result // .data) | .status, (.evidence[] | {title,kind,snippet,readRef}), {sourceResults,errors})'\n\n"+contextFindSpecGuidance,
			[]string{
				"dws ec search --query '发布窗口和放行条件是什么？'",
				"dws ec search --context-set <空间ID> --source wiki --query '发布窗口和放行条件是什么？'",
			},
			[]corecmd.FlagSpec{query, scope, source, topK, detail,
				{Name: "original-query", Bind: "originalQuery", OmitEmpty: true, Usage: "可选；当 --query 为改写或拆分后的检索词时，传入用户原始提问文本，否则省略"},
			}, "evidence", false),
		newContextRetrievalCommand(runtime, "graph-search", "graph_search", "graph_search",
			"从已发布知识图谱检索实体和关系",
			"在已发布知识图谱中按自然语言检索实体与关系时",
			"省略空间时由服务端发现范围。将有权限的 entityRef 交给 ec graph-expand。未开启（CAPABILITY_DISABLED）、图谱未就绪（GRAPH_NOT_READY）、无结果（complete 且 items 为空）与缺权限（PERMISSION_DENIED）分别判断；遇到 GRAPH_NOT_READY 时先用 ec item status --scope space --algorithm-id graph 核对空间级图谱状态。",
			[]string{"dws ec graph-search --context-set <空间ID> --query '蓝杉站点属于哪个项目？'"},
			[]corecmd.FlagSpec{scope, query, graphTopK}, "items", false),
		newContextRetrievalCommand(runtime, "graph-expand", "graph_expand", "graph_expand",
			"按实体引用分页展开一跳关系",
			"已有图谱实体 entityRef，需要分页展开其一跳关联关系时",
			"从 graph-search 或 graph-expand 回执取 entityRef。用 jq 提取时可加 -r 取得纯字符串。分页须原样传入上一页 nextCursor（短游标 cur1_，有效期 5 分钟，仅限 graph-expand 续页，不可跨工具混用）并保持 entityRef 和 direction 一致；过期返回 REF_EXPIRED 时需重新从第一页查询。展开邻居时使用邻居的 entityRef，并从第一页开始。证据中的 readRef 可交给 ec read。",
			[]string{"dws ec graph-expand --entity-ref '<实体引用>' --direction both"},
			[]corecmd.FlagSpec{entity, cursor, graphLimit,
				{Name: "direction", Bind: "direction", Default: "both", Enum: []string{"in", "out", "both"}, Usage: "关联方向 in、out 或 both"},
			}, "edges", true),
	)
}

func newContextRetrievalCommand(runtime *contextRuntime, name, identity, tool, title, useWhen, guidance string, examples []string, flags []corecmd.FlagSpec, collection string, paged bool) *cobra.Command {
	switch tool {
	case contextAskTool:
		guidance += "\n命中摘要和 Wiki 整理不能直接引用为原句。结合 evidenceReview 分开判断证据可用性与覆盖完整性，按需回读原文。"
	case "graph_search", "graph_expand":
		guidance += "\n图谱推断不能直接引用。缺边或需核实关系时，" + contextRawLookup
	}
	parameters := make([]contract.ParamDecl, 0, len(flags))
	for _, flag := range flags {
		param := contract.ParamDecl{Name: flag.Name, Description: flag.Usage}
		if !strings.HasPrefix(flag.Bind, "local") {
			param.Property = flag.Bind
		}
		parameters = append(parameters, param)
	}
	decl := corecmd.ContractDecl{
		Identity: contract.ToolIdentitySpec{
			ProductID: "ec", Name: identity, CanonicalPath: "ec." + identity,
			CLIPath: "ec " + name, PrimaryCLIPath: "ec " + name,
		},
		Description: title, Parameters: parameters, Result: contextRetrievalResultSpec(tool, collection),
		Interface: contextCompositeInterface("通过 10780 调用 " + tool + "。MCP 网关注入身份，HSF 校验权限"),
		Selection: contract.SelectionSpec{
			AgentSummary: title, UseWhen: []string{useWhen},
			AvoidWhen: []string{"创建空间、导入资料或触发学习时使用相应的写入命令"}, Examples: examples,
		},
	}
	if paged {
		decl.Pagination = &contract.PaginationSpec{Kind: contract.PaginationKindCursor, CursorParameter: "cursor", MetaPath: contract.PaginationMetaPath, EndpointExhaustedPath: contract.PaginationExhaustedPath, NextTokenPath: contract.PaginationNextTokenPath}
	}
	return newContextLeaf(corecmd.Spec{
		Use: name, Short: title, Long: title + "。\n\n" + guidance + "\n\n" + contextCitationGuidance, Example: strings.Join(examples, "\n"),
		Flags: flags, Contract: decl, Safety: contextReadSafety(), OutputRollout: output.RolloutUnifiedActive,
		ResultInvoke: func(c *corecmd.Ctx, args map[string]any) (output.CommandResult, error) {
			request, err := contextRetrievalRequest(tool, args)
			if err != nil {
				return nil, err
			}
			opts := contextRetrievalOptions{
				Detail: stringMapValue(args, "localDetail"),
			}
			result, err := runtime.retrieveWithOptions(c, tool, request, collection, paged, opts)
			if err == nil && tool == contextAskTool && opts.detailMode() == contextDetailSimple {
				cmd := c.Command()
				if output.ResolveFormat(cmd, output.FormatJSON) == output.FormatJSON && output.ResolveJQ(cmd) == "" && output.ResolveFields(cmd) == "" {
					cmd.SetOut(contextSearchJSONWriter{cmd: cmd, dst: cmd.OutOrStdout()})
				}
			}
			if tool == "find" || tool == "grep" {
				var missing *apperrors.Error
				if errors.As(err, &missing) && missing.Reason == "published_mcp_tool_not_found" {
					copy := *missing
					copy.Hint = guidance
					return nil, &copy
				}
			}
			return result, err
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
	fields["nextCursor"] = map[string]any{"type": []string{"string", "null"}, "description": "服务端续页游标（短游标 cur1_，有效期 5 分钟，仅限原工具原样传入；过期返回 REF_EXPIRED 需从第一页重查）"}
	switch tool {
	case contextAskTool:
		delete(fields, "entity")
		delete(fields, "nextCursor")
		fields["status"] = contextLearningField("string", "业务覆盖状态 complete、partial 或 error")
		fields["sourceResults"].(map[string]any)["description"] = "各检索来源的覆盖状态与诊断信息"
		fields["total"] = contextLearningField("integer", "部分覆盖（partial_failure，退出码 7）时的覆盖单元数")
		fields["succeeded"] = map[string]any{"type": "array", "description": "部分覆盖（partial_failure）时返回，可用候选位于 data.succeeded[0].result.evidence", "items": map[string]any{"type": "object", "additionalProperties": true}}
		fields["failed"] = map[string]any{"type": "array", "description": "部分覆盖（partial_failure）时明确失败的覆盖单元", "items": map[string]any{"type": "object", "additionalProperties": true}}
		fields["unknown"] = map[string]any{"type": "array", "description": "部分覆盖（partial_failure）时无法确认完整性的覆盖单元", "items": map[string]any{"type": "object", "additionalProperties": true}}
		fields["evidenceReview"] = contextEvidenceSchema("检索证据的可用性、覆盖状态与下一步建议")
		fields["evidence"] = map[string]any{
			"type": "array", "description": "检索命中摘要，引用前须核对原文；默认精简，--detail full 保留原始明细与逐条 evidenceReview",
			"items": map[string]any{"type": "object", "additionalProperties": true, "properties": map[string]any{"evidenceReview": contextEvidenceSchema("单条命中的证据状态（--detail full 时返回）")}},
		}
		return contextResultSpec([]contract.ResultOutcome{contract.ResultOutcomeSuccess, contract.ResultOutcomePartialFailure, contract.ResultOutcomeFailure}, fields)
	case "find", "grep":
		fields["scanComplete"] = contextLearningField("boolean", "服务端是否已扫描请求范围")
		fields["appliedLimit"] = contextLearningField("integer", "服务端实际使用的每页条数上限")
		if tool == "grep" {
			fields["scannedTargets"] = contextLearningField("integer", "本次已扫描的目标数")
			fields["readBytes"] = contextLearningField("integer", "本次扫描读取的字节数")
		}
	case "graph_search":
		fields["evidenceReview"] = contextEvidenceSchema("图谱候选的证据状态")
		fields["appliedTopK"] = contextLearningField("integer", "服务端实际使用的实体或关系条数上限")
	case "graph_expand":
		fields["evidenceReview"] = contextEvidenceSchema("图谱展开的证据状态")
		fields["appliedDirection"] = contextLearningField("string", "服务端实际使用的关系方向")
		fields["appliedLimit"] = contextLearningField("integer", "服务端实际使用的一跳关系条数上限")
	}
	return contextResultSpec([]contract.ResultOutcome{contract.ResultOutcomeSuccess, contract.ResultOutcomePartialFailure, contract.ResultOutcomeFailure}, fields)
}

func contextRetrievalRequest(tool string, args map[string]any) (map[string]any, error) {
	request := maps.Clone(args)
	for key := range request {
		if strings.HasPrefix(key, "local") {
			delete(request, key)
		}
	}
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
	if len(scope) > 50 {
		return nil, apperrors.NewValidation("--context-set 最多支持 50 个不同空间")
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
	maxResults, maxEdges := 50, 50
	if tool == "find" || tool == "grep" {
		maxEdges = 100
	}
	if tool == "graph_search" {
		maxResults = 20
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

	if tool == "find" || tool == "grep" {
		if err := contextValidateLegacyRetrieval(tool, request, scope); err != nil {
			return nil, err
		}
	}
	if tool == "graph_expand" {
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

func (r *contextRuntime) retrieve(c *corecmd.Ctx, tool string, request map[string]any, collection string, paged bool) (output.CommandResult, error) {
	return r.retrieveWithOptions(c, tool, request, collection, paged, contextRetrievalOptions{})
}

func (r *contextRuntime) retrieveWithOptions(c *corecmd.Ctx, tool string, request map[string]any, collection string, paged bool, localOpts contextRetrievalOptions) (output.CommandResult, error) {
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
	detail := localOpts.detailMode()
	if payload["status"] == "complete" || payload["status"] == "partial" {
		if collection != "" {
			if _, ok := payload[collection].([]any); !ok {
				return contextRetrievalOutput(tool, payload, collection, paged)
			}
		}
		if tool == contextReadTool {
			if _, exists := payload["content"].(string); !exists {
				return contextRetrievalOutput(tool, payload, collection, paged)
			}
		}
		partial := payload["status"] == "partial"
		render := renderContextEvidenceTable
		switch tool {
		case contextAskTool:
			render = renderContextSearchTable
			hits, _ := payload["evidence"].([]any)
			payload["evidenceReview"] = contextSearchTopReview(request, payload, partial)
			if detail == contextDetailFull {
				for _, v := range hits {
					if hit, ok := v.(map[string]any); ok && hit != nil {
						hit["evidenceReview"] = contextEvidenceReview(tool, hit, "", partial)
					}
				}
			}
			payload = contextProjectSearchPayload(payload, detail)
		case contextReadTool:
			review := contextEvidenceReview(tool, payload, stringMapValue(request, "readRef"), partial)
			if review["versionBasis"] == "latest_published" || review["versionBasis"] == "continuation" {
				// Unified references do not expose internal digests.
				delete(payload, "version")
				delete(payload, "revision")
			}
			if localOpts.HasMatch {
				summary, matches := contextApplyReadMatch(payload, review, localOpts.Match, localOpts.ContextLines)
				payload["match"] = summary
				payload["matches"] = matches
			}
			payload["evidenceReview"] = review
			payload = contextProjectReadPayload(payload, detail, localOpts.HasMatch)
		case "graph_search", "graph_expand":
			review := contextEvidenceReview(tool, payload, stringMapValue(request, "readRef"), partial)
			payload["evidenceReview"] = review
		default:
			return contextRetrievalOutput(tool, payload, collection, paged)
		}
		if output.ResolveFormat(c.Command(), output.FormatJSON) == output.FormatTable {
			return contextRetrievalOutputWithMatch(tool, payload, collection, paged, localOpts.HasMatch, output.WithTablePresentation(render))
		}
		return contextRetrievalOutputWithMatch(tool, payload, collection, paged, localOpts.HasMatch)
	}
	return contextRetrievalOutput(tool, payload, collection, paged)
}

func contextSearchIncludedWiki(request, payload map[string]any) bool {
	if sources, _ := request["sources"].([]string); len(sources) > 0 {
		return slices.Contains(sources, "wiki")
	}
	// Without an explicit source, the service chooses the available routes.
	routes, _ := payload["sourceResults"].([]any)
	for _, entry := range routes {
		route, _ := entry.(map[string]any)
		if route["source"] == "wiki" && route["status"] == "complete" {
			return true
		}
	}
	return false
}

func renderContextSearchTable(w io.Writer, data any) error {
	payload := data.(map[string]any)
	evidence := payload["evidence"].([]any)
	var body strings.Builder
	code := contextPrimaryFailureCode(payload)
	if len(evidence) > 0 && code == "RECALL_UNAVAILABLE" {
		code = contextPrimaryFailureCodeExcluding(payload, "RECALL_UNAVAILABLE")
	}
	if code != "" {
		fmt.Fprintf(&body, "来源提示 %s\n", output.SanitizeForTerminal(code))
	}
	if payload["evidenceReview"] != nil {
		body.WriteString(contextEvidenceLine(payload))
		if len(evidence) > 0 {
			body.WriteByte('\n')
		}
	}
	kindLabels := map[string]string{"raw": "原文命中", "wiki": "Wiki 整理"}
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
		if hit["evidenceReview"] != nil {
			body.WriteString("   " + contextEvidenceLine(hit))
		} else if label := kindLabels[kind]; label != "" {
			fmt.Fprintf(&body, "   类型 %s\n", label)
		}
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
	return contextRetrievalOutputWithMatch(tool, payload, collection, paged, false, opts...)
}

func contextRetrievalOutputWithMatch(tool string, payload map[string]any, collection string, paged bool, hasMatch bool, opts ...output.ResultOption) (output.CommandResult, error) {
	status := stringMapValue(payload, "status")
	items, hasItems := payload[collection].([]any)
	if status != "error" && ((status != "complete" && status != "partial") || (collection != "" && !hasItems)) {
		return nil, apperrors.NewAPI("知识检索回执缺少有效状态或结果集合", apperrors.WithReason("context_output_contract_missing"), apperrors.WithDetails(map[string]any{"mcp_tool": tool}))
	}
	if status == "error" {
		return nil, contextRetrievalFailure(tool, payload)
	}
	if tool == contextReadTool && !hasMatch {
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
	usable := len(items) > 0 || stringMapValue(payload, "content") != "" || (tool == contextReadTool && hasMatch && payload["match"] != nil) || payload["entity"] != nil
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
	errEntry := contextFirstErrorEntry(payload)
	code := stringMapValue(errEntry, "code")
	field := stringMapValue(errEntry, "field")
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
	if code == "" {
		code = stringMapValue(payload, "reason")
	}
	details := map[string]any{"mcp_tool": tool}
	if decision, ok := contextClassifyRetrievalCode(code); ok {
		details["recoveryCategory"] = decision.Category
		details["recoveryAction"] = decision.Action
	}
	if field != "" && !(code == "NOT_FOUND_OR_FORBIDDEN" && (tool == contextReadTool || tool == contextAskTool || tool == "graph_search" || tool == "graph_expand")) {
		details["field"] = field
	}
	if requestID := contextBusinessRequestID(payload, errEntry); requestID != "" {
		details["requestId"] = requestID
	}
	for _, key := range []string{"status", "reason", "errors", "sourceResults"} {
		if code == "NOT_FOUND_OR_FORBIDDEN" && key != "status" && (tool == contextReadTool || tool == contextAskTool || tool == "graph_search" || tool == "graph_expand") {
			// The combined code is intentional. Free-form diagnostics may reveal existence.
			continue
		}
		if value, exists := payload[key]; exists {
			details[key] = value
		}
	}
	return apperrors.NewAPI(contextRetrievalFailureMessage(code), apperrors.WithReason("context_retrieval_incomplete"), apperrors.WithDetails(details),
		apperrors.WithServerDiag(apperrors.ServerDiagnostics{ServerErrorCode: code, TraceID: contextBusinessTraceID(payload, errEntry)}))
}

func contextRetrievalFailureMessage(code string) string {
	switch code {
	case "CAPABILITY_DISABLED", "WIKI_NOT_BUILT", "CONTEXT_WIKI_NOT_ENABLED":
		return "目标知识空间未开启所请求的检索能力，或当前身份未开启 MCP 查询"
	case "GRAPH_NOT_READY":
		return "目标知识空间图谱尚未就绪"
	case "INDEX_NOT_READY", "CONTEXT_SET_NOT_READY":
		return "目标知识空间检索索引尚未就绪"
	case "WIKI_NOT_READY", "WIKI_GENERATING":
		return "目标知识空间 Wiki 尚未就绪"
	case "PERMISSION_DENIED", "FORBIDDEN", "PRODUCT_PERMISSION_DENIED", "ENTERPRISE_NOT_ENABLED", "ORGANIZATION_CAPABILITY_DENIED":
		return "当前身份缺少目标知识空间或检索来源的访问权限"
	case "NOT_FOUND_OR_FORBIDDEN":
		return "目标资源不可用或当前身份无访问权限"
	case "REF_EXPIRED", "REFERENCE_EXPIRED":
		return "回读引用已失效，需在原授权范围内重新定位"
	case "VERSION_MISMATCH", "PUBLISHED_VERSION_CHANGED", "VERSION_CHANGED":
		return "目标内容版本已变化，需从头重新读取"
	case "CONTENT_BUDGET_EXCEEDED", "CONTEXT_SET_LIMIT_EXCEEDED", "CONTENT_LIMIT_EXCEEDED":
		return "请求或返回超出覆盖预算上限"
	case "SCAN_INCOMPLETE":
		return "本次正文扫描未完成，不能据此判断原文不存在"
	case "SEARCH_TIMEOUT", "QUERY_DEADLINE_EXCEEDED", "QUERY_OVERLOADED":
		return "检索超时或服务暂不可用"
	case "RECALL_UNAVAILABLE", "DEPENDENCY_UNAVAILABLE", "UPSTREAM_UNAVAILABLE", "SPACE_UNAVAILABLE", "SPACE_DISCOVERY_FAILED":
		return "检索依赖暂不可用"
	case "INVALID_ARGUMENT", "INVALID_PARAMETER":
		return "检索请求参数不合法"
	default:
		return "知识检索未获得可用结果"
	}
}
