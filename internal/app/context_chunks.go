// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd/contract"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/helpers"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
	"github.com/spf13/cobra"
)

const (
	contextListChunksTool = "list_document_chunks"

	contextChunksMaxPageSize     = 50
	contextChunksMaxDocumentID   = 128
	contextChunksMaxVersionBytes = 256
	contextChunksMaxWindowDays   = 365

	contextChunksAccuracyDisclaimer = "召回次数仅用于检索诊断，不能据此推断答案准确率。"

	contextChunksGuidance = "排查原文存在但语义检索未返回的问题时，使用 ec chunks 按空间、文档 ID 和可选版本分页查看实际分块、分块来源引擎、原文切块开关状态、索引状态、原文定位（readRef）与按需召回统计元数据；个人空间传 --space-type PERSONAL（tenantId=pc），纯 Wiki 空间未开启原文切块时（CHUNKING_DISABLED）不视作文档为空，统计不可用时仍可查看有权限的分块，不可据召回次数推断答案准确率。"
)

func mountContextChunks(root *cobra.Command, runtime *contextRuntime) {
	root.AddCommand(newContextDocumentChunksCommand(runtime))
}

func newContextDocumentChunksCommand(runtime *contextRuntime) *cobra.Command {
	const guidance = "按知识空间、文档 ID 与可选版本分页查看授权文档的实际分块、分块来源引擎（chunkSource）、原文切块状态（chunkingEnabled/statusReason）、索引状态、原文定位与按需召回统计元数据，用于排查目标条款是否被正确解析、是否跨块、索引是否完成及是否被召回。--context-set 来自 ec ls，--document-id 来自 ec search 或 ec item ls；查询个人知识空间时传 --space-type PERSONAL（对应 tenantId=pc），企业/团队空间可传 ENTERPRISE/TEAM 或省略沿用默认路由。纯 Wiki 空间若返回 chunkingEnabled=false 或 statusReason=CHUNKING_DISABLED，表示该空间未开启原文切块，空分块不代表文档为空或检索故障。首页省略 --version；续翻页（--page 2 等）将首页返回的 documentVersion 原样传入 --version 以防止文档换版混页，遇 VERSION_MISMATCH 时去掉旧 --version 从第 1 页重查。加 --include-recall-stats 可按需查询召回统计并说明范围、窗口与数据可用性；未提供统计或统计不可用时仍可正常查看有权限的分块。严格区分未索引、召回次数为零、有召回与统计未知，召回次数仅用于检索诊断，不能据此推断答案准确率。命中精确偏移时将分块的 location.readRef 原样交给 dws ec read --read-ref 回读原文，未命中偏移时退回 documentReadRef。"
	const examplePage1 = "dws ec chunks --context-set <空间ID> --document-id <文档ID> --page 1 --page-size 10 --include-recall-stats"
	const examplePage2 = "dws ec chunks --context-set <空间ID> --document-id <文档ID> --version <首页documentVersion> --page 2 --page-size 10 --format table"
	const examplePersonal = "dws ec chunks --context-set <个人空间ID> --document-id <文档ID> --space-type PERSONAL --page 1 --page-size 10"
	const example = examplePage1 + "\n" + examplePage2 + "\n" + examplePersonal

	return newContextTenantLeaf(corecmd.Spec{
		Use:           "chunks",
		Short:         "按文档和版本分页查看实际分块、索引状态与召回统计",
		Long:          guidance,
		Example:       example,
		OutputRollout: output.RolloutUnifiedActive,
		Flags: []corecmd.FlagSpec{
			contextRequiredFlag("context-set", "contextSetId", "必填，授权知识空间 UUID（从 ec ls 或检索回执获取）"),
			contextRequiredFlag("document-id", "documentId", "必填，目标文档 ID（1～128 位 [A-Za-z0-9_.-]，禁止 . 或 ..）"),
			{Name: "version", Bind: "version", OmitEmpty: true, Trim: true, Usage: "可选文档版本标识；续翻页时原样传入首页返回的 documentVersion 以校验版本一致"},
			{Name: "page", Bind: "page", Kind: corecmd.KindInt, Default: "1", Usage: "页码（从 1 开始，默认 1）"},
			{Name: "page-size", Bind: "pageSize", Kind: corecmd.KindInt, Default: "20", Usage: "每页分块条数（1～50，默认 20）"},
			{Name: "include-recall-stats", Bind: "includeRecallStats", Kind: corecmd.KindBool, Default: "false", Usage: "按需请求逐块召回统计元数据（默认 false，不影响分块浏览）"},
			{Name: "stats-window-days", Bind: "statsWindowDays", Kind: corecmd.KindInt, OmitEmpty: true, Usage: "可选召回统计窗口天数（1～365，如 7 或 30）"},
		},
		Validate: func(cmd *cobra.Command, _ []string) error {
			setID, _ := cmd.Flags().GetString("context-set")
			if err := contextSourceSetID(strings.TrimSpace(setID)); err != nil {
				return err
			}
			docID, _ := cmd.Flags().GetString("document-id")
			if !contextValidChunkDocumentID(strings.TrimSpace(docID)) {
				return apperrors.NewValidation("--document-id 须为 1～128 位字母、数字、下划线、点或连字符，且不能为 . 或 ..",
					apperrors.WithReason("context_chunks_input_invalid"))
			}
			if cmd.Flags().Changed("version") {
				ver, _ := cmd.Flags().GetString("version")
				if err := contextValidateChunkVersion(strings.TrimSpace(ver)); err != nil {
					return err
				}
			}
			page, _ := cmd.Flags().GetInt("page")
			if page < 1 {
				return apperrors.NewValidation("--page 须为大于等于 1 的整数", apperrors.WithReason("context_chunks_input_invalid"))
			}
			pageSize, _ := cmd.Flags().GetInt("page-size")
			if pageSize < 1 || pageSize > contextChunksMaxPageSize {
				return apperrors.NewValidation(fmt.Sprintf("--page-size 须在 1～%d 之间", contextChunksMaxPageSize),
					apperrors.WithReason("context_chunks_input_invalid"))
			}
			if cmd.Flags().Changed("stats-window-days") {
				days, _ := cmd.Flags().GetInt("stats-window-days")
				if days < 1 || days > contextChunksMaxWindowDays {
					return apperrors.NewValidation(fmt.Sprintf("--stats-window-days 须在 1～%d 之间", contextChunksMaxWindowDays),
						apperrors.WithReason("context_chunks_input_invalid"))
				}
			}
			return nil
		},
		Safety: contextReadSafety(),
		Contract: corecmd.ContractDecl{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "ec",
				Name:           "chunks",
				CanonicalPath:  "ec.chunks",
				CLIPath:        "ec chunks",
				PrimaryCLIPath: "ec chunks",
			},
			Description: guidance,
			Interface:   contextCompositeInterface("调用 10780 的 list_document_chunks 按文档与版本分页返回实际分块、原文定位、索引状态及按需召回统计"),
			Parameters: []contract.ParamDecl{
				{Name: "context-set", Property: "contextSetId", Required: contextBoolPtr(true), Description: "授权知识空间 UUID"},
				{Name: "document-id", Property: "documentId", Required: contextBoolPtr(true), Description: "目标文档 ID"},
				{Name: "version", Property: "version", Description: "可选文档版本标识，续页透传 documentVersion"},
				{Name: "page", Property: "page", InterfaceType: "integer", Description: "页码（>=1，默认 1）"},
				{Name: "page-size", Property: "pageSize", InterfaceType: "integer", Description: "每页条数（1～50，默认 20）"},
				{Name: "include-recall-stats", Property: "includeRecallStats", InterfaceType: "boolean", Description: "按需返回召回统计元数据"},
				{Name: "stats-window-days", Property: "statsWindowDays", InterfaceType: "integer", Description: "可选召回统计窗口天数（1～365）"},
			},
			Selection: contract.SelectionSpec{
				AgentSummary: "按文档与版本分页查看实际分块、索引状态、原文定位及按需召回统计",
				UseWhen:      []string{"原文存在目标条款但语义检索未命中，需要排查解析边界、跨块、索引进度、纯 Wiki 原文切块状态或召回情况"},
				AvoidWhen:    []string{"按自然语言检索证据使用 ec search；已知 readRef 直接回读原文使用 ec read"},
				Examples:     []string{examplePage1, examplePage2},
			},
			Result: contextChunksResultSpec(),
		},
		ResultInvoke: func(c *corecmd.Ctx, args map[string]any) (output.CommandResult, error) {
			req := buildContextChunksRequest(c.Command(), args)
			if c.DryRun() || runtime.dryRun() {
				return output.Success(map[string]any{
					"tool":     contextListChunksTool,
					"request":  contextTenantArgs(c.Command().Context(), contextListChunksTool, req),
					"executed": false,
				}, output.WithDryRun()), nil
			}
			return runtime.listDocumentChunks(c, req)
		},
	}, contextTenantHelp)
}

func contextSpaceTypeForTenant(tenant string) string {
	switch tenant {
	case "ec":
		return "TEAM"
	case "ek":
		return "ENTERPRISE"
	case "pc":
		return "PERSONAL"
	default:
		return ""
	}
}

func contextChunksResultSpec() *contract.ResultSpec {
	return contextResultSpec(
		[]contract.ResultOutcome{contract.ResultOutcomeSuccess, contract.ResultOutcomePartialFailure, contract.ResultOutcomeFailure},
		map[string]any{
			"status":              contextLearningField("string", "业务结果状态（complete、partial 或 error）"),
			"contextSetId":        contextLearningField("string", "知识空间 UUID"),
			"documentId":          contextLearningField("string", "文档 ID"),
			"documentTitle":       contextLearningField("string", "文档标题"),
			"fileType":            contextLearningField("string", "文件类型"),
			"documentVersion":     contextLearningField("string", "当前生效文档版本标识，换版即变化"),
			"documentIndexStatus": contextLearningField("string", "文档索引状态（indexed、indexing、unindexed、failed、chunking_disabled、disabled、unsupported）"),
			"documentReadRef":     contextLearningField("string", "文档级原文回读引用"),
			"chunkSource":         contextLearningField("string", "分块来源引擎（如 arag_emb 或 ec_chunking）"),
			"chunkingEnabled":     map[string]any{"type": []string{"boolean", "null"}, "description": "目标空间是否开启原文切块；纯 Wiki 空间关闭原文切块时为 false，文档尚未索引完成时可能为 null"},
			"statusReason":        contextLearningField("string", "分块状态细分原因码（如 CHUNKING_DISABLED）"),
			"statusMessage":       contextLearningField("string", "分块状态补充说明"),
			"pagination":          contextLearningField("object", "分页信息（page、pageSize、total、totalPages、hasMore）"),
			"recallStatsMeta":     contextLearningField("object", "召回统计口径元数据（requested、available、status、reason、scope、windowDays、version）"),
			"chunks":              map[string]any{"type": "array", "description": "当前页分块清单（含 chunkId、order、indexStatus、summary、location、recallStats）", "items": map[string]any{"type": "object", "additionalProperties": true}},
			"diagnosticSummary":   contextLearningField("object", "终端与 Agent 检索诊断摘要（严格区分未索引、零召回、有召回与统计未知，含核对建议与准确率免责声明）"),
			"sources":             map[string]any{"type": "array", "description": "文档来源元信息", "items": map[string]any{"type": "object", "additionalProperties": true}},
			"errors":              map[string]any{"type": "array", "description": "服务端错误项", "items": map[string]any{"type": "object", "additionalProperties": true}},
			"total":               contextLearningField("integer", "部分覆盖（partial_failure）时的覆盖单元总数"),
			"succeeded": map[string]any{
				"type":        "array",
				"description": "部分覆盖（partial_failure）时返回，已确认分块与诊断位于 data.succeeded[0].result（含 chunks、pagination、diagnosticSummary）",
				"items": map[string]any{
					"type":                 "object",
					"additionalProperties": true,
					"properties": map[string]any{
						"id": contextLearningField("string", "结果单元标识（固定为 result）"),
						"result": map[string]any{
							"type":                 "object",
							"description":          "已确认的分块查询业务回执",
							"additionalProperties": true,
							"properties": map[string]any{
								"status":            contextLearningField("string", "业务结果状态（partial）"),
								"chunks":            map[string]any{"type": "array", "description": "当前页分块清单", "items": map[string]any{"type": "object", "additionalProperties": true}},
								"pagination":        contextLearningField("object", "分页信息（page、pageSize、total、totalPages、hasMore）"),
								"diagnosticSummary": contextLearningField("object", "终端与 Agent 检索诊断摘要"),
							},
						},
					},
				},
			},
			"failed": map[string]any{
				"type":        "array",
				"description": "部分覆盖（partial_failure）时明确失败的覆盖单元",
				"items": map[string]any{
					"type":                 "object",
					"additionalProperties": true,
					"properties": map[string]any{
						"id":    contextLearningField("string", "明确失败的单元标识"),
						"error": contextLearningField("object", "结构化错误信息"),
					},
				},
			},
			"unknown": map[string]any{
				"type":        "array",
				"description": "部分覆盖（partial_failure）时无法确认完整性的覆盖单元",
				"items": map[string]any{
					"type":                 "object",
					"additionalProperties": true,
					"properties": map[string]any{
						"id":     contextLearningField("string", "未确认覆盖单元标识（如 coverage）"),
						"reason": contextLearningField("string", "无法确认原因说明"),
					},
				},
			},
			"tool":     contextLearningField("string", "dry-run 预览中的 MCP 工具名"),
			"executed": contextLearningField("boolean", "dry-run 时为 false"),
			"request":  contextLearningField("object", "dry-run 预览中的工具入参"),
		},
	)
}

func contextValidChunkDocumentID(id string) bool {
	if id == "" || len(id) > contextChunksMaxDocumentID || id == "." || id == ".." {
		return false
	}
	for i := 0; i < len(id); i++ {
		ch := id[i]
		isAlpha := (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z')
		isDigit := ch >= '0' && ch <= '9'
		if !isAlpha && !isDigit && ch != '_' && ch != '.' && ch != '-' {
			return false
		}
	}
	return true
}

func contextValidateChunkVersion(ver string) error {
	if ver == "" || !utf8.ValidString(ver) || len(ver) > contextChunksMaxVersionBytes {
		return apperrors.NewValidation(fmt.Sprintf("--version 须为 1～%d UTF-8 字节的非空版本标识", contextChunksMaxVersionBytes),
			apperrors.WithReason("context_chunks_input_invalid"))
	}
	for _, ch := range ver {
		if ch < 0x20 || ch == 0x7f {
			return apperrors.NewValidation("--version 不能包含控制字符", apperrors.WithReason("context_chunks_input_invalid"))
		}
	}
	return nil
}

func buildContextChunksRequest(cmd *cobra.Command, args map[string]any) map[string]any {
	req := map[string]any{
		"contextSetId":       stringMapValue(args, "contextSetId"),
		"documentId":         stringMapValue(args, "documentId"),
		"page":               args["page"],
		"pageSize":           args["pageSize"],
		"includeRecallStats": args["includeRecallStats"] == true,
	}
	if ver := stringMapValue(args, "version"); ver != "" {
		req["version"] = ver
	}
	if cmd != nil && cmd.Flags().Changed("stats-window-days") {
		req["statsWindowDays"] = args["statsWindowDays"]
	}
	return req
}

func (r *contextRuntime) listDocumentChunks(c *corecmd.Ctx, req map[string]any) (output.CommandResult, error) {
	ctx := c.Command().Context()
	session, err := r.session(ctx, contextSourceMCPID, nil)
	if err != nil {
		return nil, err
	}
	payload, err := session.call(ctx, contextListChunksTool, req)
	if err != nil {
		var typed *apperrors.Error
		if errors.As(err, &typed) && typed.Reason == "published_mcp_tool_not_found" {
			return nil, apperrors.NewDiscovery("当前已发布的 MCP 版本尚未开放文档分块查询工具 "+contextListChunksTool+"，请求尚未发送",
				apperrors.WithReason("context_chunks_contract_unavailable"),
				apperrors.WithExecutionStarted(false),
				apperrors.WithHint("请确认 MCP "+contextSourceMCPID+" 已完成 "+contextListChunksTool+" 工具审核与上架后再执行，或先通过 dws mcp published tools "+contextSourceMCPID+" --format json 核对已发布工具列表。"),
				apperrors.WithActions("dws mcp published tools "+contextSourceMCPID+" --format json"))
		}
		return nil, err
	}
	return contextChunksOutput(c, req, payload)
}

func contextChunksOutput(c *corecmd.Ctx, req, payload map[string]any) (output.CommandResult, error) {
	status := stringMapValue(payload, "status")
	if status == "error" {
		return nil, contextChunksFailure(payload)
	}
	chunks, hasChunks := payload["chunks"].([]any)
	pagination, hasPagination := payload["pagination"].(map[string]any)
	if (status != "complete" && status != "partial") || !hasChunks || !hasPagination {
		return nil, apperrors.NewAPI("文档分块查询回执缺少有效状态、分块列表或分页信息",
			apperrors.WithReason("context_output_contract_missing"),
			apperrors.WithDetails(map[string]any{"mcp_tool": contextListChunksTool}))
	}
	reqSetID := stringMapValue(req, "contextSetId")
	reqDocID := stringMapValue(req, "documentId")
	if gotSetID := stringMapValue(payload, "contextSetId"); gotSetID != "" && gotSetID != reqSetID {
		return nil, apperrors.NewAPI("文档分块查询回执中的空间 ID 与请求不一致",
			apperrors.WithReason("context_output_contract_missing"),
			apperrors.WithDetails(map[string]any{"mcp_tool": contextListChunksTool}))
	}
	if gotDocID := stringMapValue(payload, "documentId"); gotDocID != "" && gotDocID != reqDocID {
		return nil, apperrors.NewAPI("文档分块查询回执中的文档 ID 与请求不一致",
			apperrors.WithReason("context_output_contract_missing"),
			apperrors.WithDetails(map[string]any{"mcp_tool": contextListChunksTool}))
	}
	reqVer := stringMapValue(req, "version")
	rawVer, hasVer := payload["documentVersion"]
	var gotVer string
	if hasVer && rawVer != nil {
		s, ok := rawVer.(string)
		if !ok {
			return nil, contextChunksVersionError(payload, reqVer, rawVer, "文档分块查询回执的 documentVersion 字段类型无效")
		}
		gotVer = strings.TrimSpace(s)
	}
	if reqVer != "" {
		if gotVer == "" {
			return nil, contextChunksVersionError(payload, reqVer, rawVer, "请求指定 --version 时，文档分块查询回执必须包含非空且匹配的 documentVersion")
		}
		if gotVer != reqVer {
			return nil, contextChunksVersionError(payload, reqVer, gotVer, "文档分块查询回执的 documentVersion 与请求 --version 不一致")
		}
	}

	reqPage, okReqPage := contextChunkInt(req["page"])
	if !okReqPage || reqPage < 1 {
		reqPage = 1
	}
	hasMore, okHasMore := pagination["hasMore"].(bool)
	if !okHasMore {
		return nil, contextChunksPaginationError(payload, reqPage, pagination, "文档分块查询回执缺少有效的布尔字段 pagination.hasMore")
	}
	gotPage, okPage := contextChunkInt(pagination["page"])
	if !okPage || gotPage < 1 || gotPage != reqPage {
		return nil, contextChunksPaginationError(payload, reqPage, pagination, "文档分块查询回执的 pagination.page 缺失、无效或与请求页码不一致")
	}

	payload["diagnosticSummary"] = buildContextChunksDiagnostic(c.Command().Context(), req, payload, chunks, pagination)

	opts := make([]output.ResultOption, 0, 2)
	if hasMore || status == "complete" {
		exhausted, nextToken := true, ""
		if hasMore {
			exhausted = false
			nextToken = strconv.Itoa(reqPage + 1)
		}
		opts = append(opts, output.WithMeta(&output.Meta{
			Count: output.NewCount(len(chunks)),
			Pagination: &output.Pagination{
				EndpointExhausted: exhausted,
				NextToken:         nextToken,
				Items:             len(chunks),
				Pages:             1,
			},
		}))
	}
	if output.ResolveFormat(c.Command(), output.FormatJSON) == output.FormatTable {
		opts = append(opts, output.WithTablePresentation(renderContextChunksTable))
	}
	if status == "complete" {
		return output.Success(payload, opts...), nil
	}
	partial, err := output.NewPartialData(
		2,
		[]any{map[string]any{"id": "result", "result": payload}},
		nil,
		[]output.PartialUnknownEntry{{ID: "coverage", Reason: "分块查询覆盖不完整，请核对 errors、pagination 与 recallStatsMeta"}},
	)
	if err != nil {
		return nil, err
	}
	return output.Partial(partial, opts...), nil
}

func contextChunksVersionError(payload map[string]any, reqVer string, gotVer any, message string) error {
	details := map[string]any{
		"mcp_tool":       contextListChunksTool,
		"requestVersion": reqVer,
	}
	if gotVer != nil {
		details["documentVersion"] = gotVer
	}
	if requestID := contextBusinessRequestID(payload); requestID != "" {
		details["requestId"] = requestID
	}
	return apperrors.NewAPI(message,
		apperrors.WithReason("context_output_contract_missing"),
		apperrors.WithDetails(details),
		apperrors.WithTraceID(contextBusinessTraceID(payload)))
}

func contextChunksPaginationError(payload map[string]any, reqPage int, pagination map[string]any, message string) error {
	details := map[string]any{
		"mcp_tool":    contextListChunksTool,
		"requestPage": reqPage,
		"pagination":  pagination,
	}
	if requestID := contextBusinessRequestID(payload); requestID != "" {
		details["requestId"] = requestID
	}
	return apperrors.NewAPI(message,
		apperrors.WithReason("pagination_inconsistent"),
		apperrors.WithHint("保留原始响应并停止翻页；不要把当前页当作完整结果。"),
		apperrors.WithDetails(details),
		apperrors.WithTraceID(contextBusinessTraceID(payload)))
}

func contextChunksFailure(payload map[string]any) error {
	errEntry := contextFirstErrorEntry(payload)
	code := stringMapValue(errEntry, "code")
	if code == "" {
		code = stringMapValue(payload, "reason")
	}
	details := map[string]any{"mcp_tool": contextListChunksTool, "status": stringMapValue(payload, "status")}
	if code != "NOT_FOUND_OR_FORBIDDEN" {
		if field := stringMapValue(errEntry, "field"); field != "" {
			details["field"] = field
		}
		if errs, exists := payload["errors"]; exists {
			details["errors"] = errs
		}
	}
	if requestID := contextBusinessRequestID(payload, errEntry); requestID != "" {
		details["requestId"] = requestID
	}
	msg := contextChunksFailureMessage(code)
	return apperrors.NewAPI(msg,
		apperrors.WithReason("context_business_error"),
		apperrors.WithDetails(details),
		apperrors.WithServerDiag(apperrors.ServerDiagnostics{
			ServerErrorCode: code,
			TraceID:         contextBusinessTraceID(payload, errEntry),
		}))
}

func contextChunksFailureMessage(code string) string {
	switch code {
	case "VERSION_MISMATCH":
		return "文档版本已变更，不能使用旧版本号继续翻页"
	case "CAPABILITY_UNSUPPORTED", "ALGORITHM_CAPABILITY_UNSUPPORTED":
		return "当前知识空间的分块引擎暂不支持按文档分页查看分块"
	case "CAPABILITY_DISABLED":
		return "当前知识空间或身份未开启分块查询能力"
	case "CHUNKING_DISABLED":
		return "目标知识空间未开启原文切块能力"
	case "NOT_FOUND_OR_FORBIDDEN":
		return "目标文档不存在或当前身份无权访问"
	case "INVALID_ARGUMENT":
		return "文档分块查询参数无效"
	default:
		return "文档分块查询未返回可用结果"
	}
}

func buildContextChunksDiagnostic(ctx context.Context, req, payload map[string]any, chunks []any, pagination map[string]any) map[string]any {
	indexState := firstNonEmpty(stringMapValue(payload, "documentIndexStatus"), "unknown")
	chunkSource := strings.TrimSpace(stringMapValue(payload, "chunkSource"))
	chunkingEnabled, hasChunkingEnabled := payload["chunkingEnabled"].(bool)
	statusReason := strings.TrimSpace(stringMapValue(payload, "statusReason"))
	chunkingDisabled := (hasChunkingEnabled && !chunkingEnabled) || statusReason == "CHUNKING_DISABLED" || indexState == "chunking_disabled"
	statsMeta, _ := payload["recallStatsMeta"].(map[string]any)
	statsState := classifyContextRecallStatsState(req, statsMeta)

	indexedCount, unindexedCount, locatorCount := 0, 0, 0
	recalledCount, zeroRecallCount, recallUnknownCount := 0, 0, 0
	var firstReadRef string
	for _, raw := range chunks {
		chunk, _ := raw.(map[string]any)
		if chunk == nil {
			continue
		}
		if stringMapValue(chunk, "indexStatus") == "indexed" {
			indexedCount++
		} else {
			unindexedCount++
		}
		if loc, _ := chunk["location"].(map[string]any); loc != nil {
			if loc["locatorAvailable"] == true {
				locatorCount++
			}
			if firstReadRef == "" {
				if ref := strings.TrimSpace(stringMapValue(loc, "readRef")); ref != "" {
					firstReadRef = ref
				}
			}
		}
		switch classifyContextChunkRecall(chunk) {
		case "recalled":
			recalledCount++
		case "zero":
			zeroRecallCount++
		default:
			recallUnknownCount++
		}
	}

	reqSetID := stringMapValue(req, "contextSetId")
	reqDocID := stringMapValue(req, "documentId")
	nextSteps := make([]string, 0, 5)
	if chunkingDisabled {
		nextSteps = append(nextSteps, "目标空间当前未开启原文切块（CHUNKING_DISABLED），返回空分块不代表文档为空或检索故障；可核对空间学习配置或直接用 documentReadRef 通过 dws ec read --read-ref 回读原文。")
	} else if indexState != "indexed" {
		nextSteps = append(nextSteps, fmt.Sprintf("当前文档索引状态为 %s，分块可能尚未就绪或索引失败；请先用 dws ec item ls --context-set %s 核对学习状态。",
			indexState, helpers.ShellQuoteArg(reqSetID)))
	}
	if pagination["hasMore"] == true {
		page, okPage := contextChunkInt(req["page"])
		if !okPage || page < 1 {
			page = 1
		}
		pageSize, okSize := contextChunkInt(pagination["pageSize"])
		if !okSize || pageSize < 1 {
			pageSize, okSize = contextChunkInt(req["pageSize"])
		}
		if !okSize || pageSize < 1 {
			pageSize = 20
		}
		ver := strings.TrimSpace(stringMapValue(payload, "documentVersion"))
		if ver == "" {
			nextSteps = append(nextSteps, "回执未返回 documentVersion，无法保证跨页版本一致；继续翻页前请先核对文档版本或重查首屏。")
		} else {
			nextCmd := fmt.Sprintf("dws ec chunks --context-set %s --document-id %s --page %d --page-size %d",
				helpers.ShellQuoteArg(reqSetID), helpers.ShellQuoteArg(reqDocID), page+1, pageSize)
			if spaceType := contextSpaceTypeForTenant(contextCommandTenant(ctx)); spaceType != "" {
				nextCmd += " --space-type " + helpers.ShellQuoteArg(spaceType)
			}
			nextCmd += " --version " + helpers.ShellQuoteArg(ver)
			if req["includeRecallStats"] == true {
				nextCmd += " --include-recall-stats"
				if windowDays, ok := contextChunkInt(req["statsWindowDays"]); ok && windowDays > 0 {
					nextCmd += fmt.Sprintf(" --stats-window-days %d", windowDays)
				}
			}
			nextSteps = append(nextSteps, "翻下一页保持版本一致："+nextCmd)
		}
	}
	if firstReadRef != "" {
		nextSteps = append(nextSteps, "定位回原文请将目标分块的 location.readRef 原样传给 dws ec read --read-ref。")
	} else if docRef := strings.TrimSpace(stringMapValue(payload, "documentReadRef")); docRef != "" {
		nextSteps = append(nextSteps, "本页分块未返回精确偏移引用，可用文档级引用回读：dws ec read --read-ref "+helpers.ShellQuoteArg(docRef))
	}
	if statsState == "unavailable" {
		reason := firstNonEmpty(stringMapValue(statsMeta, "reason"), "STATS_UNAVAILABLE")
		nextSteps = append(nextSteps, fmt.Sprintf("召回统计当前不可用（%s），分块浏览不受影响；请勿将未知召回次数视作 0。", reason))
	} else if statsState == "not_requested" {
		nextSteps = append(nextSteps, "如需查看召回统计口径与数据可用性，请追加 --include-recall-stats。")
	}

	diag := map[string]any{
		"indexState":       indexState,
		"recallStatsState": statsState,
		"chunkCounts": map[string]any{
			"returned":         len(chunks),
			"indexed":          indexedCount,
			"unindexed":        unindexedCount,
			"locatorAvailable": locatorCount,
			"recalled":         recalledCount,
			"zeroRecall":       zeroRecallCount,
			"recallUnknown":    recallUnknownCount,
		},
		"accuracyDisclaimer": contextChunksAccuracyDisclaimer,
		"nextSteps":          nextSteps,
	}
	if chunkSource != "" {
		diag["chunkSource"] = chunkSource
	}
	if hasChunkingEnabled {
		diag["chunkingEnabled"] = chunkingEnabled
	}
	if statusReason != "" {
		diag["statusReason"] = statusReason
	}
	return diag
}

func classifyContextRecallStatsState(req, statsMeta map[string]any) string {
	if statsMeta == nil {
		if req["includeRecallStats"] == true {
			return "unavailable"
		}
		return "not_requested"
	}
	if statsMeta["requested"] == false && req["includeRecallStats"] != true {
		return "not_requested"
	}
	if statsMeta["available"] == true {
		if stringMapValue(statsMeta, "status") == "partial" {
			return "partial"
		}
		return "available"
	}
	return "unavailable"
}

func classifyContextChunkRecall(chunk map[string]any) string {
	stats, _ := chunk["recallStats"].(map[string]any)
	if stats == nil || stats["available"] != true {
		return "unknown"
	}
	count, ok := contextChunkInt(stats["recallCount"])
	if !ok || count < 0 {
		return "unknown"
	}
	if count == 0 {
		return "zero"
	}
	return "recalled"
}

func contextChunkInt(v any) (int, bool) {
	switch n := v.(type) {
	case int:
		return n, true
	case int64:
		return int(n), true
	case float64:
		return int(n), float64(int(n)) == n
	case json.Number:
		i, err := n.Int64()
		return int(i), err == nil
	default:
		return 0, false
	}
}

func renderContextChunksTable(w io.Writer, data any) error {
	payload, _ := data.(map[string]any)
	if payload == nil {
		return output.Write(w, output.FormatTable, data)
	}
	if succeeded, ok := payload["succeeded"].([]any); ok && len(succeeded) > 0 {
		if first, _ := succeeded[0].(map[string]any); first != nil {
			if inner, _ := first["result"].(map[string]any); inner != nil {
				payload = inner
			}
		}
	}

	var body strings.Builder
	title := firstNonEmpty(output.SanitizeForTerminal(stringMapValue(payload, "documentTitle")), stringMapValue(payload, "documentId"), "未命名文档")
	docID := output.SanitizeForTerminal(stringMapValue(payload, "documentId"))
	ver := firstNonEmpty(output.SanitizeForTerminal(stringMapValue(payload, "documentVersion")), "未返回")
	idxStatus := firstNonEmpty(output.SanitizeForTerminal(stringMapValue(payload, "documentIndexStatus")), "unknown")
	pag, _ := payload["pagination"].(map[string]any)
	page, _ := contextChunkInt(pag["page"])
	totalPages, _ := contextChunkInt(pag["totalPages"])
	total, _ := contextChunkInt(pag["total"])
	hasMore := pag["hasMore"] == true

	fmt.Fprintf(&body, "文档: %s (%s)\n", title, docID)
	fmt.Fprintf(&body, "版本: %s · 索引状态: %s · 分页: 第 %d/%d 页（共 %d 块，hasMore=%t）\n", ver, idxStatus, page, totalPages, total, hasMore)

	if metaLine := formatContextChunkSourceLine(payload); metaLine != "" {
		body.WriteString(metaLine + "\n")
	}
	if statusMsg := strings.TrimSpace(output.SanitizeForTerminal(stringMapValue(payload, "statusMessage"))); statusMsg != "" {
		fmt.Fprintf(&body, "状态说明: %s\n", statusMsg)
	}

	statsMeta, _ := payload["recallStatsMeta"].(map[string]any)
	body.WriteString("召回统计: " + formatContextRecallStatsMetaLine(statsMeta) + "（" + contextChunksAccuracyDisclaimer + "）\n")

	chunks, _ := payload["chunks"].([]any)
	if len(chunks) == 0 {
		body.WriteString("\n当前页无分块。\n")
	}
	for i, raw := range chunks {
		chunk, _ := raw.(map[string]any)
		if chunk == nil {
			continue
		}
		order, okOrder := contextChunkInt(chunk["order"])
		if !okOrder {
			order = i + 1
		}
		chunkID := firstNonEmpty(output.SanitizeForTerminal(stringMapValue(chunk, "chunkId")), "-")
		chunkIdx := firstNonEmpty(output.SanitizeForTerminal(stringMapValue(chunk, "indexStatus")), "unknown")
		recallText := formatContextChunkRecallLabel(chunk)
		locText, ref := formatContextChunkLocation(chunk, stringMapValue(payload, "documentReadRef"))
		summary := strings.Join(strings.Fields(output.SanitizeForTerminal(stringMapValue(chunk, "summary"))), " ")

		fmt.Fprintf(&body, "\n#%d [chunkId=%s] 索引=%s · 召回=%s · 定位=%s\n", order, chunkID, chunkIdx, recallText, locText)
		fmt.Fprintf(&body, "   摘要: %s\n", firstNonEmpty(summary, "摘要未返回"))
		switch {
		case ref == "":
			body.WriteString("   回读: 引用未返回\n")
		case helpers.ShellQuoteArg(ref) != ref:
			body.WriteString("   回读: 请将 JSON 中的 readRef 原样传给 dws ec read --read-ref\n")
		default:
			fmt.Fprintf(&body, "   回读: dws ec read --read-ref=%s\n", ref)
		}
	}

	if diag, _ := payload["diagnosticSummary"].(map[string]any); diag != nil {
		if steps, ok := diag["nextSteps"].([]string); ok && len(steps) > 0 {
			body.WriteString("\n核对建议:\n")
			for _, step := range steps {
				fmt.Fprintf(&body, "- %s\n", output.SanitizeForTerminal(step))
			}
		}
	}
	_, err := io.WriteString(w, body.String())
	return err
}

func formatContextChunkSourceLine(payload map[string]any) string {
	source := strings.TrimSpace(output.SanitizeForTerminal(stringMapValue(payload, "chunkSource")))
	enabled, hasEnabled := payload["chunkingEnabled"].(bool)
	reason := strings.TrimSpace(output.SanitizeForTerminal(stringMapValue(payload, "statusReason")))
	idxStatus := strings.TrimSpace(stringMapValue(payload, "documentIndexStatus"))
	if source == "" && !hasEnabled && reason == "" && idxStatus != "chunking_disabled" {
		return ""
	}
	parts := make([]string, 0, 2)
	if source != "" {
		parts = append(parts, "来源引擎: "+source)
	}
	if hasEnabled || reason != "" || idxStatus == "chunking_disabled" {
		state := "开启"
		if (hasEnabled && !enabled) || reason == "CHUNKING_DISABLED" || idxStatus == "chunking_disabled" {
			state = "已关闭"
		}
		if reason != "" {
			state += " (" + reason + ")"
		}
		parts = append(parts, "原文切块: "+state)
	}
	return strings.Join(parts, " · ")
}

func formatContextRecallStatsMetaLine(meta map[string]any) string {
	if meta == nil {
		return "未返回（分块浏览不受影响）"
	}
	scope := firstNonEmpty(output.SanitizeForTerminal(stringMapValue(meta, "scope")), "未注明")
	window := "未注明"
	if days, ok := contextChunkInt(meta["windowDays"]); ok && days > 0 {
		window = fmt.Sprintf("%d天", days)
	}
	if meta["available"] == true {
		return fmt.Sprintf("可用（status=%s，口径=%s，窗口=%s）", firstNonEmpty(stringMapValue(meta, "status"), "available"), scope, window)
	}
	reason := firstNonEmpty(output.SanitizeForTerminal(stringMapValue(meta, "reason")), "STATS_UNAVAILABLE")
	return fmt.Sprintf("未知/不可用（reason=%s，口径=%s，窗口=%s；切勿当成 0）", reason, scope, window)
}

func formatContextChunkRecallLabel(chunk map[string]any) string {
	stats, _ := chunk["recallStats"].(map[string]any)
	if stats == nil {
		return "未知（未返回）"
	}
	if stats["available"] != true {
		return fmt.Sprintf("未知（%s）", firstNonEmpty(output.SanitizeForTerminal(stringMapValue(stats, "reason")), "STATS_UNAVAILABLE"))
	}
	count, ok := contextChunkInt(stats["recallCount"])
	if !ok || count < 0 {
		return "未知（数值缺失）"
	}
	if count == 0 {
		return "0次（确认未召回）"
	}
	return fmt.Sprintf("%d次", count)
}

func formatContextChunkLocation(chunk map[string]any, fallbackDocRef string) (string, string) {
	loc, _ := chunk["location"].(map[string]any)
	if loc == nil {
		return "未返回", strings.TrimSpace(fallbackDocRef)
	}
	ref := firstNonEmpty(strings.TrimSpace(stringMapValue(loc, "readRef")), strings.TrimSpace(fallbackDocRef))
	if loc["locatorAvailable"] == true {
		start, okS := contextChunkInt(loc["startByte"])
		end, okE := contextChunkInt(loc["endByte"])
		total, okT := contextChunkInt(loc["totalBytes"])
		if okS && okE && okT {
			return fmt.Sprintf("精确字节 [%d,%d)/%d", start, end, total), ref
		}
		return "精确偏移可用", ref
	}
	if reason := output.SanitizeForTerminal(stringMapValue(loc, "reason")); reason != "" {
		return fmt.Sprintf("仅文档级（%s）", reason), ref
	}
	return "仅文档级", ref
}
