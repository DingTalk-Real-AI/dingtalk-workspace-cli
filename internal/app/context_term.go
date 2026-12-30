// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package app

import (
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd/contract"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/transport"
	"github.com/spf13/cobra"
)

const (
	contextTermListSpacesTool        = "context_term_list_spaces"
	contextTermListTool              = "context_term_list"
	contextTermSetGlobalStatusTool   = "context_term_set_global_status"
	contextTermListSpaceTermsTool    = "context_term_list_space_terms"
	contextTermUpdateSpaceStatusTool = "context_term_update_space_status"
	contextTermGetTool               = "context_term_get"
	contextTermSaveTool              = "context_term_save"
	contextTermUpdateStatusTool      = "context_term_update_status"
	contextTermDeleteTool            = "context_term_delete"
	contextTermHistoryTool           = "context_term_history"
	contextTermImportPreviewTool     = "context_term_import_preview"
	contextTermImportConfirmTool     = "context_term_import_confirm"
	contextTermExportTool            = "context_term_export"

	contextTermMaxCSVBytes     = 2_000_000
	contextTermMaxXLSXBytes    = 1024 * 1024
	contextTermMaxAliases      = 10
	contextTermMaxMultiSpaces  = 100
	contextTermMaxNameRunes    = 256
	contextTermMaxMeaningRunes = 4096

	contextTermGuidance = "管理企业术语（Glossary）。企业管理类命令需具备企业术语管理权限（enterpriseGlossary）：ec term spaces 查询可选绑定空间，ec term ls（支持 ALL/GLOBAL/SPACE/MULTI 多空间与 includeGlobal）/get/history 查询列表、详情与变更历史，ec term create/update/enable/disable/rm 管理单条术语，ec term global-status 切换企业术语总开关（高风险，须回读 globalEnabled），ec term export 导出模板或全量 CSV，ec term import-preview → import-confirm 批量导入 CSV/XLSX。单空间管理命令需具备企业知识菜单权限（enterpriseKnowledge）与对应空间权限：ec term space ls 查询单空间术语（返回 canSetSpaceStatus、spaceEnabled、effectiveEnabled 及可为 SHARED 的 scope），ec term space enable/disable 按乐观锁 --expected-version 启停该空间内单条术语。"
)

func mountContextTerm(root *cobra.Command, runtime *contextRuntime) {
	term := contextGroup("term", "企业术语管理")
	term.Long = "管理当前企业的术语词典与空间级术语开关，覆盖可选空间查询、企业术语列表（含多空间 MULTI 筛选）/详情/变更历史、单条新增/修改/启停/删除、企业总开关（global-status）、单空间术语列表与启停（space ls/enable/disable）、批量 CSV/XLSX 预检与确认导入以及模板/全量导出。身份由网关注入；全部写操作均支持幂等 --request-id（省略时自动生成），其中修改/整体启停/删除/单空间启停（update/enable/disable/rm/space enable/space disable）须传乐观锁 --expected-version，新增/企业总开关/批量确认导入（create/global-status/import-confirm）无 --expected-version 参数；服务端开关写操作禁自动重试。"

	space := contextGroup("space", "单空间企业术语查看与启停")
	space.Long = "在指定知识空间维度查看或启停企业术语（须具备 enterpriseKnowledge 与空间权限 SPACE_VIEW/SPACE_CONFIGURE）。空间内实际生效（effectiveEnabled）要求企业总开关打开（globalEnabled=true）、术语整体启用且当前空间启用（spaceEnabled=true）。"
	space.AddCommand(
		newContextTermSpaceListCommand(runtime),
		newContextTermSpaceToggleCommand(runtime, true),
		newContextTermSpaceToggleCommand(runtime, false),
	)

	term.AddCommand(
		newContextTermSpacesCommand(runtime),
		newContextTermListCommand(runtime),
		newContextTermGetCommand(runtime),
		newContextTermCreateCommand(runtime),
		newContextTermUpdateCommand(runtime),
		newContextTermToggleCommand(runtime, true),
		newContextTermToggleCommand(runtime, false),
		newContextTermGlobalStatusCommand(runtime),
		space,
		newContextTermDeleteCommand(runtime),
		newContextTermHistoryCommand(runtime),
		newContextTermImportPreviewCommand(runtime),
		newContextTermImportConfirmCommand(runtime),
		newContextTermExportCommand(runtime),
	)
	root.AddCommand(term)
}

func contextTermBooleanPayload(result transport.ToolCallResult) (map[string]any, error) {
	payload, err := contextBusinessPayload(result)
	if err != nil {
		return nil, err
	}
	raw, exists := payload["result"]
	if !exists {
		return nil, apperrors.NewAPI("Context MCP 返回成功标记但缺少布尔业务结果", apperrors.WithReason("context_output_contract_missing"))
	}
	updated, ok := raw.(bool)
	if !ok {
		return nil, apperrors.NewAPI("Context MCP 企业术语开关结果格式无效（期望布尔值）", apperrors.WithReason("context_invalid_response"))
	}
	receipt := map[string]any{"updated": updated}
	if trace := contextBusinessTraceID(payload); trace != "" {
		receipt["traceId"] = trace
	}
	return receipt, nil
}

func contextResultSpecWithSensitivePaths(outcomes []contract.ResultOutcome, properties map[string]any, sensitivePaths ...string) *contract.ResultSpec {
	spec := contextResultSpec(outcomes, properties)
	spec.SensitivePaths = append([]string(nil), sensitivePaths...)
	return spec
}

func (r *contextRuntime) invokeContextTerm(c *corecmd.Ctx, tool string, args map[string]any) (map[string]any, bool, error) {
	if c.DryRun() || r.dryRun() {
		return map[string]any{"tool": tool, "arguments": contextRedactImportDryRunArgs(args), "executed": false}, true, nil
	}
	ctx := c.Command().Context()
	session, err := r.session(ctx, contextSourceMCPID, nil)
	if err != nil {
		return nil, false, err
	}
	receipt, err := session.call(ctx, tool, args)
	if err != nil {
		var typed *apperrors.Error
		if errors.As(err, &typed) && typed.Reason == "published_mcp_tool_not_found" {
			return nil, false, apperrors.NewDiscovery("当前已发布的 MCP 版本尚未开放企业术语管理工具 "+tool+"，请求尚未发送",
				apperrors.WithReason("context_term_contract_unavailable"),
				apperrors.WithExecutionStarted(false),
				apperrors.WithHint("请确认 MCP "+contextSourceMCPID+" 已完成企业术语工具上架后再执行，或先通过 dws mcp published tools "+contextSourceMCPID+" 核对当前已发布工具列表。"),
				apperrors.WithActions("dws mcp published tools "+contextSourceMCPID+" --format json"))
		}
		return nil, false, err
	}
	return receipt, false, nil
}

func contextValidateTermRequestID(cmd *cobra.Command) error {
	if !cmd.Flags().Changed("request-id") {
		return nil
	}
	raw, _ := cmd.Flags().GetString("request-id")
	key := strings.TrimSpace(raw)
	if key == "" || utf8.RuneCountInString(key) > 128 {
		return apperrors.NewValidation("--request-id 须为 1～128 个非空字符", apperrors.WithReason("context_term_input_invalid"))
	}
	for _, ch := range key {
		if ch < 0x20 || ch == 0x7f {
			return apperrors.NewValidation("--request-id 不能包含控制字符", apperrors.WithReason("context_term_input_invalid"))
		}
	}
	return nil
}

func contextEnsureTermRequestID(runtime *contextRuntime, args map[string]any) error {
	if strings.TrimSpace(stringMapValue(args, "requestId")) != "" {
		return nil
	}
	key, err := runtime.requestKey()
	if err != nil {
		return apperrors.NewInternal("无法生成企业术语请求幂等标识", apperrors.WithReason("context_term_request_id_unavailable"), apperrors.WithCause(err))
	}
	args["requestId"] = key
	return nil
}

func contextValidateTermID(cmd *cobra.Command) error {
	id, _ := cmd.Flags().GetString("term-id")
	id = strings.TrimSpace(id)
	if id == "" || utf8.RuneCountInString(id) > 128 {
		return apperrors.NewValidation("--term-id 须为 1～128 个非空字符", apperrors.WithReason("context_term_input_invalid"))
	}
	return nil
}

func contextValidateTermSpaceID(cmd *cobra.Command) error {
	id, _ := cmd.Flags().GetString("context-set")
	id = strings.TrimSpace(id)
	if id == "" || utf8.RuneCountInString(id) > 128 {
		return apperrors.NewValidation("--context-set 须为 1～128 个非空字符", apperrors.WithReason("context_term_input_invalid"))
	}
	return nil
}

func contextValidateTermExpectedVersion(cmd *cobra.Command, sourceCmd string) error {
	version, _ := cmd.Flags().GetInt("expected-version")
	if version <= 0 {
		return apperrors.NewValidation(fmt.Sprintf("--expected-version 须为正整数（从 %s 回执的 version 字段获取）", sourceCmd),
			apperrors.WithReason("context_term_input_invalid"))
	}
	return nil
}

func contextValidateTermStatusValue(raw string) (string, error) {
	status := strings.ToUpper(strings.TrimSpace(raw))
	if status != "ENABLED" && status != "DISABLED" {
		return "", apperrors.NewValidation("--status 仅支持 ENABLED 或 DISABLED", apperrors.WithReason("context_term_input_invalid"))
	}
	return status, nil
}

func contextValidateTermPageFlags(cmd *cobra.Command) error {
	if cmd.Flags().Changed("page") {
		page, _ := cmd.Flags().GetInt("page")
		if page < 1 {
			return apperrors.NewValidation("--page 须为正整数", apperrors.WithReason("context_term_input_invalid"))
		}
	}
	if cmd.Flags().Changed("page-size") {
		size, _ := cmd.Flags().GetInt("page-size")
		if size < 1 || size > 100 {
			return apperrors.NewValidation("--page-size 须为 1～100 的整数", apperrors.WithReason("context_term_input_invalid"))
		}
	}
	return nil
}

func contextCanonicalTermStrings(raw []string, flagName string, maxItems, maxRunes int) ([]string, error) {
	if maxItems > 0 && len(raw) > maxItems {
		return nil, apperrors.NewValidation(fmt.Sprintf("--%s 最多提供 %d 项", flagName, maxItems), apperrors.WithReason("context_term_input_invalid"))
	}
	out := make([]string, 0, len(raw))
	for _, item := range raw {
		trimmed := strings.TrimSpace(item)
		if trimmed == "" {
			return nil, apperrors.NewValidation(fmt.Sprintf("--%s 不能包含空值", flagName), apperrors.WithReason("context_term_input_invalid"))
		}
		if maxRunes > 0 && utf8.RuneCountInString(trimmed) > maxRunes {
			return nil, apperrors.NewValidation(fmt.Sprintf("--%s 每项不能超过 %d 个字符", flagName, maxRunes), apperrors.WithReason("context_term_input_invalid"))
		}
		out = append(out, trimmed)
	}
	return out, nil
}

func contextReadTermImportFile(path string) (csvText, xlsxBase64 string, err error) {
	f, err := openContextInput(path)
	if err != nil {
		return "", "", apperrors.NewValidation("--file 无法打开导入文件",
			apperrors.WithReason("context_term_file_invalid"), apperrors.WithCause(err))
	}
	defer f.Close()
	stat, err := f.Stat()
	if err != nil || !stat.Mode().IsRegular() {
		return "", "", apperrors.NewValidation("--file 须指向常规本地文件",
			apperrors.WithReason("context_term_file_invalid"))
	}
	if strings.EqualFold(filepath.Ext(path), ".xlsx") {
		raw, readErr := io.ReadAll(io.LimitReader(f, contextTermMaxXLSXBytes+1))
		if readErr != nil {
			return "", "", apperrors.NewValidation("--file 读取 XLSX 文件失败",
				apperrors.WithReason("context_term_file_invalid"), apperrors.WithCause(readErr))
		}
		if len(raw) == 0 {
			return "", "", apperrors.NewValidation("--file XLSX 文件内容不能为空",
				apperrors.WithReason("context_term_content_empty"))
		}
		if len(raw) > contextTermMaxXLSXBytes {
			return "", "", apperrors.NewValidation("--file XLSX 文件不能超过 1 MiB",
				apperrors.WithReason("context_term_content_too_large"))
		}
		return "", base64.StdEncoding.EncodeToString(raw), nil
	}
	raw, readErr := io.ReadAll(io.LimitReader(f, contextTermMaxCSVBytes+1))
	if readErr != nil {
		return "", "", apperrors.NewValidation("--file 读取 CSV 文件失败",
			apperrors.WithReason("context_term_file_invalid"), apperrors.WithCause(readErr))
	}
	if len(raw) > contextTermMaxCSVBytes {
		return "", "", apperrors.NewValidation("--file CSV 文件不能超过 2 MB",
			apperrors.WithReason("context_term_content_too_large"))
	}
	if !utf8.Valid(raw) {
		return "", "", apperrors.NewValidation("--file CSV 文件须为有效 UTF-8 文本",
			apperrors.WithReason("context_term_invalid_utf8"))
	}
	text := string(raw)
	if strings.TrimSpace(text) == "" {
		return "", "", apperrors.NewValidation("--file CSV 文件内容不能为空",
			apperrors.WithReason("context_term_content_empty"))
	}
	return text, "", nil
}

func contextTermReadbackCommand(termID string) string {
	if contextRecoverySafeID(termID) {
		return "dws ec term get --term-id " + termID + " --format json"
	}
	return ""
}

func contextTermSpaceListReadbackCommand(spaceID string) string {
	if contextRecoverySafeID(spaceID) {
		return "dws ec term space ls --context-set " + spaceID + " --format json"
	}
	return ""
}

func contextTermPageMeta(receipt map[string]any, reqPage int, tool string) (*output.Meta, error) {
	if reqPage < 1 {
		return nil, contextTermPaginationError(receipt, tool, reqPage, "企业术语分页请求页码无效，无法计算续页令牌")
	}
	var items []any
	if rawItems, exists := receipt["items"]; exists && rawItems != nil {
		parsed, ok := rawItems.([]any)
		if !ok {
			return nil, contextTermPaginationError(receipt, tool, reqPage, "企业术语列表回执的 items 字段类型无效")
		}
		items = parsed
	}
	rawHasMore, hasHasMore := receipt["hasMore"]
	if !hasHasMore || rawHasMore == nil {
		return nil, contextTermPaginationError(receipt, tool, reqPage, "企业术语列表回执缺少有效的布尔字段 hasMore")
	}
	hasMore, okHasMore := rawHasMore.(bool)
	if !okHasMore {
		return nil, contextTermPaginationError(receipt, tool, reqPage, "企业术语列表回执的 hasMore 字段类型无效")
	}
	page := reqPage
	if rawPage, exists := receipt["page"]; exists && rawPage != nil {
		gotPage, okPage := contextWikiAnyInt(rawPage)
		if !okPage || gotPage < 1 {
			return nil, contextTermPaginationError(receipt, tool, reqPage, "企业术语列表回执的 page 字段值非法")
		}
		if gotPage != reqPage {
			return nil, contextTermPaginationError(receipt, tool, reqPage, "企业术语列表回执的 page 与请求页码不一致")
		}
		page = gotPage
	}
	exhausted, nextToken := true, ""
	if hasMore {
		nextPage := page + 1
		if nextPage <= reqPage || nextPage <= page {
			return nil, contextTermPaginationError(receipt, tool, reqPage, "企业术语列表续页页码未严格前进")
		}
		exhausted = false
		nextToken = strconv.Itoa(nextPage)
	}
	return &output.Meta{
		Count: output.NewCount(len(items)),
		Pagination: &output.Pagination{
			EndpointExhausted: exhausted,
			NextToken:         nextToken,
			Items:             len(items),
			Pages:             1,
		},
	}, nil
}

func contextTermPaginationError(receipt map[string]any, tool string, reqPage int, message string) error {
	details := map[string]any{
		"mcp_tool":    tool,
		"requestPage": reqPage,
	}
	if raw, exists := receipt["page"]; exists {
		details["page"] = raw
	}
	if raw, exists := receipt["hasMore"]; exists {
		details["hasMore"] = raw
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

func newContextTermSpacesCommand(runtime *contextRuntime) *cobra.Command {
	const path = "ec term spaces"
	title := "查询企业术语可绑定的知识空间列表"
	example := "dws ec term spaces --format json"
	return newContextLeaf(corecmd.Spec{
		Use:     "spaces",
		Short:   title,
		Long:    "分页查询当前企业可用于绑定企业术语的知识空间（同时覆盖 Dataset UUID 空间与旧 SC 空间）。若回执返回 nextCursor，可用 --cursor 续页。",
		Example: "  " + example + "\n  dws ec term spaces --cursor <游标> --format json",
		Flags: []corecmd.FlagSpec{
			{Name: "cursor", Bind: "cursor", OmitEmpty: true, Usage: "分页游标，首次查询省略"},
		},
		Safety:        contextReadSafety(),
		OutputRollout: output.RolloutUnifiedActive,
		Contract: corecmd.ContractDecl{
			Identity:    contract.ToolIdentitySpec{ProductID: "ec", Name: "term_spaces", CanonicalPath: "ec.term_spaces", CLIPath: path, PrimaryCLIPath: path},
			Description: title,
			Interface:   contextCompositeInterface("通过 10780 调用 " + contextTermListSpacesTool + "，身份由网关注入"),
			DryRun:      &contract.DryRunSpec{PreviewKind: contract.DryRunPreviewRequest},
			Pagination:  &contract.PaginationSpec{Kind: contract.PaginationKindCursor, CursorParameter: "cursor", MetaPath: contract.PaginationMetaPath, EndpointExhaustedPath: contract.PaginationExhaustedPath, NextTokenPath: contract.PaginationNextTokenPath},
			Parameters: []contract.ParamDecl{
				{Name: "cursor", Property: "cursor", Description: "分页游标，首次查询省略"},
			},
			Selection: contract.SelectionSpec{
				AgentSummary: title,
				UseWhen:      []string{"创建或筛选企业术语前查询本企业可绑定的知识空间 ID"},
				AvoidWhen:    []string{"查询术语条目列表使用 ec term ls；查询单空间内生效术语使用 ec term space ls"},
				Examples:     []string{example},
			},
			Result: contextResultSpec([]contract.ResultOutcome{contract.ResultOutcomeSuccess, contract.ResultOutcomeFailure}, map[string]any{
				"items":      map[string]any{"type": "array", "items": map[string]any{"type": "object"}, "description": "可选知识空间列表（contextSetId、name）"},
				"nextCursor": contextLearningField("string", "下一页游标，空表示已取完"),
				"traceId":    contextLearningField("string", "服务端跟踪标识"),
			}),
		},
		ResultInvoke: func(c *corecmd.Ctx, args map[string]any) (output.CommandResult, error) {
			receipt, dry, err := runtime.invokeContextTerm(c, contextTermListSpacesTool, args)
			if err != nil {
				return nil, err
			}
			if dry {
				return output.Success(receipt, output.WithDryRun()), nil
			}
			items, _ := receipt["items"].([]any)
			reqCursor, _ := args["cursor"].(string)
			nextCursor, err := contextTermOptionalCursor(receipt, contextTermListSpacesTool, reqCursor)
			if err != nil {
				return nil, err
			}
			return output.Success(receipt, output.WithMeta(&output.Meta{
				Count: output.NewCount(len(items)),
				Pagination: &output.Pagination{
					EndpointExhausted: nextCursor == "",
					NextToken:         nextCursor,
					Items:             len(items),
					Pages:             1,
				},
			})), nil
		},
	})
}

func newContextTermListCommand(runtime *contextRuntime) *cobra.Command {
	const path = "ec term ls"
	title := "分页查询企业术语列表（支持多空间筛选）"
	example := "dws ec term ls --page 1 --page-size 20 --format json"
	return newContextLeaf(corecmd.Spec{
		Use:     "ls",
		Short:   title,
		Long:    "分页查询当前企业的术语列表（需 enterpriseGlossary 权限），返回企业总开关状态 globalEnabled、canEdit、canExport 及术语条目（含 spaces[].creatorName，未解析到姓名时可为空）。支持范围：ALL（默认）、GLOBAL（全组织公用）、SPACE（单空间，须传 --context-set）、MULTI（多空间，须传 1～100 个 --context-sets，可选 --include-global 同时纳入全局术语，且省略 --context-set）。仅 --scope MULTI 时允许传 --include-global；其他模式传入（含 --include-global=false）将被拒绝。SHARED 仅作返回值，不可作查询入参。",
		Example: "  " + example + "\n  dws ec term ls --scope SPACE --context-set <空间ID> --keyword '报销' --format json\n  dws ec term ls --scope MULTI --context-sets <空间ID1>,<空间ID2> --include-global --format json",
		Flags: []corecmd.FlagSpec{
			{Name: "scope", Bind: "scope", OmitEmpty: true, Trim: true, Usage: "查询范围：ALL（默认）、GLOBAL（全组织公用）、SPACE（单空间）或 MULTI（多空间，1～100 个）"},
			{Name: "context-set", Bind: "contextSetId", OmitEmpty: true, Trim: true, Usage: "指定单个知识空间 ID（仅 --scope SPACE 时传入，--scope MULTI 时省略）"},
			{Name: "context-sets", Bind: "contextSetIds", Kind: corecmd.KindStringSlice, Usage: "指定多个知识空间 ID（仅 --scope MULTI 时传入，1～100 个，可重复或逗号分隔，匹配任一空间）"},
			{Name: "include-global", Bind: "includeGlobal", Kind: corecmd.KindBool, Usage: "仅 --scope MULTI 时可选：是否同时纳入全局术语（其他模式禁止传入，含 false）"},
			{Name: "keyword", Bind: "keyword", OmitEmpty: true, Trim: true, Usage: "按术语名称/全称/别名/释义关键词筛选，最多 256 字"},
			{Name: "page", Bind: "page", Kind: corecmd.KindInt, Usage: "页码，默认 1，正整数"},
			{Name: "page-size", Bind: "pageSize", Kind: corecmd.KindInt, Usage: "每页条数，默认 20，范围 1～100"},
		},
		Safety:        contextReadSafety(),
		OutputRollout: output.RolloutUnifiedActive,
		Contract: corecmd.ContractDecl{
			Identity:    contract.ToolIdentitySpec{ProductID: "ec", Name: "term_list", CanonicalPath: "ec.term_list", CLIPath: path, PrimaryCLIPath: path},
			Description: title,
			Interface:   contextCompositeInterface("通过 10780 调用 " + contextTermListTool + "，身份由网关注入"),
			DryRun:      &contract.DryRunSpec{PreviewKind: contract.DryRunPreviewRequest},
			Parameters: []contract.ParamDecl{
				{Name: "scope", Property: "scope", Description: "查询范围：ALL、GLOBAL、SPACE 或 MULTI（不接受 SHARED）"},
				{Name: "context-set", Property: "contextSetId", Description: "指定单个知识空间 ID（仅 --scope SPACE 时传入）"},
				{Name: "context-sets", Property: "contextSetIds", InterfaceType: "array", Description: "指定多个知识空间 ID 列表（仅 --scope MULTI 时传入，1～100 个）"},
				{Name: "include-global", Property: "includeGlobal", InterfaceType: "boolean", Description: "是否同时纳入全局术语（仅 --scope MULTI 时序列化，其他模式禁止传入）"},
				{Name: "keyword", Property: "keyword", Description: "关键词筛选，最多 256 字"},
				{Name: "page", Property: "page", InterfaceType: "integer", Description: "页码，默认 1，正整数"},
				{Name: "page-size", Property: "pageSize", InterfaceType: "integer", Description: "每页条数，默认 20，范围 1～100"},
			},
			Selection: contract.SelectionSpec{
				AgentSummary: title,
				UseWhen:      []string{"查看企业管理端术语列表、按单空间或多空间筛选、回读企业总开关 globalEnabled，或取得 termId 与 version"},
				AvoidWhen:    []string{"按单空间权限查看空间内生效状态与 spaceEnabled 使用 ec term space ls；查询单条详情使用 ec term get"},
				Examples:     []string{example},
			},
			Result: contextResultSpec([]contract.ResultOutcome{contract.ResultOutcomeSuccess, contract.ResultOutcomeFailure}, map[string]any{
				"total":             contextLearningField("integer", "符合条件的术语总数"),
				"page":              contextLearningField("integer", "当前页码"),
				"pageSize":          contextLearningField("integer", "每页条数"),
				"hasMore":           contextLearningField("boolean", "是否存在下一页"),
				"globalEnabled":     contextLearningField("boolean", "企业术语总开关当前是否开启"),
				"canSetSpaceStatus": contextLearningField("boolean", "空间配置权限标记（管理端列表通常为 false）"),
				"canEdit":           contextLearningField("boolean", "当前身份是否可编辑企业术语"),
				"canExport":         contextLearningField("boolean", "当前身份是否可导出企业术语"),
				"items":             map[string]any{"type": "array", "items": map[string]any{"type": "object"}, "description": "企业术语条目列表（含 spaces[].creatorName，可空）"},
				"traceId":           contextLearningField("string", "服务端跟踪标识"),
			}),
		},
		Validate: func(cmd *cobra.Command, _ []string) error {
			scope := "ALL"
			if cmd.Flags().Changed("scope") {
				raw, _ := cmd.Flags().GetString("scope")
				scope = strings.ToUpper(strings.TrimSpace(raw))
				if scope == "SHARED" {
					return apperrors.NewValidation("--scope 不接受 SHARED（SHARED 仅作返回值表示多空间关联，查询请使用 ALL、GLOBAL、SPACE 或 MULTI）",
						apperrors.WithReason("context_term_input_invalid"))
				}
				if scope != "ALL" && scope != "GLOBAL" && scope != "SPACE" && scope != "MULTI" {
					return apperrors.NewValidation("--scope 仅支持 ALL、GLOBAL、SPACE 或 MULTI", apperrors.WithReason("context_term_input_invalid"))
				}
			}
			spaceID, _ := cmd.Flags().GetString("context-set")
			hasSpace := strings.TrimSpace(spaceID) != ""
			hasMulti := cmd.Flags().Changed("context-sets")
			hasIncludeGlobal := cmd.Flags().Changed("include-global")

			if scope == "SPACE" {
				if !hasSpace {
					return apperrors.NewValidation("--scope SPACE 时必须同时提供 --context-set", apperrors.WithReason("context_term_input_invalid"))
				}
				if utf8.RuneCountInString(strings.TrimSpace(spaceID)) > 128 {
					return apperrors.NewValidation("--context-set 不能超过 128 个字符", apperrors.WithReason("context_term_input_invalid"))
				}
			} else if hasSpace {
				return apperrors.NewValidation("仅 --scope SPACE 时允许传入 --context-set（--scope MULTI 请仅使用 --context-sets）",
					apperrors.WithReason("context_term_input_invalid"))
			}

			if scope == "MULTI" {
				if !hasMulti {
					return apperrors.NewValidation("--scope MULTI 时必须通过 --context-sets 提供 1～100 个空间 ID",
						apperrors.WithReason("context_term_input_invalid"))
				}
				rawSets, _ := cmd.Flags().GetStringSlice("context-sets")
				if len(rawSets) == 0 {
					return apperrors.NewValidation("--context-sets 须提供 1～100 个非空空间 ID", apperrors.WithReason("context_term_input_invalid"))
				}
				if _, err := contextCanonicalTermStrings(rawSets, "context-sets", contextTermMaxMultiSpaces, 128); err != nil {
					return err
				}
			} else {
				if hasMulti {
					return apperrors.NewValidation("仅 --scope MULTI 时允许传入 --context-sets", apperrors.WithReason("context_term_input_invalid"))
				}
				if hasIncludeGlobal {
					return apperrors.NewValidation("仅 --scope MULTI 时允许传入 --include-global（其他模式不得序列化该字段，含 false）",
						apperrors.WithReason("context_term_input_invalid"))
				}
			}

			if cmd.Flags().Changed("keyword") {
				kw, _ := cmd.Flags().GetString("keyword")
				if utf8.RuneCountInString(strings.TrimSpace(kw)) > 256 {
					return apperrors.NewValidation("--keyword 不能超过 256 个字符", apperrors.WithReason("context_term_input_invalid"))
				}
			}
			return contextValidateTermPageFlags(cmd)
		},
		ResultInvoke: func(c *corecmd.Ctx, args map[string]any) (output.CommandResult, error) {
			scope := strings.ToUpper(stringMapValue(args, "scope"))
			if scope != "" {
				args["scope"] = scope
			}
			if scope == "MULTI" {
				rawSets, _ := args["contextSetIds"].([]string)
				sets, err := contextCanonicalTermStrings(rawSets, "context-sets", contextTermMaxMultiSpaces, 128)
				if err != nil {
					return nil, err
				}
				args["contextSetIds"] = sets
				delete(args, "contextSetId")
				if !c.Command().Flags().Changed("include-global") {
					delete(args, "includeGlobal")
				}
			} else {
				delete(args, "contextSetIds")
				delete(args, "includeGlobal")
			}
			reqPage := 1
			if c.Command().Flags().Changed("page") {
				reqPage, _ = c.Command().Flags().GetInt("page")
			} else {
				delete(args, "page")
			}
			if !c.Command().Flags().Changed("page-size") {
				delete(args, "pageSize")
			}
			receipt, dry, err := runtime.invokeContextTerm(c, contextTermListTool, args)
			if err != nil {
				return nil, err
			}
			if dry {
				return output.Success(receipt, output.WithDryRun()), nil
			}
			meta, err := contextTermPageMeta(receipt, reqPage, contextTermListTool)
			if err != nil {
				return nil, err
			}
			return output.Success(receipt, output.WithMeta(meta)), nil
		},
	})
}

func newContextTermGlobalStatusCommand(runtime *contextRuntime) *cobra.Command {
	const path = "ec term global-status"
	title := "切换企业术语总开关（启用或停用）"
	example := "dws ec term global-status --status ENABLED --format json"
	return newContextLeaf(corecmd.Spec{
		Use:     "global-status",
		Short:   title,
		Long:    "切换当前企业的术语总开关（--status ENABLED 或 DISABLED，需 enterpriseGlossary 权限）。高风险全局写操作：会影响全企业所有空间的术语生效状态（空间内实际生效要求总开关打开、术语整体启用且当前空间启用）。不接受空间或术语标识，服务端禁用自动重试；返回布尔操作结果 updated，开关实际状态以 readbackCommand（ec term ls）回读的 globalEnabled 为准。严禁在未授权或真实生产企业中误操作。",
		Example: "  " + example + "\n  dws ec term global-status --status DISABLED --request-id <幂等ID> --format json",
		Flags: []corecmd.FlagSpec{
			contextRequiredFlag("status", "status", "目标总开关状态：ENABLED（开启）或 DISABLED（关闭）"),
			{Name: "request-id", Bind: "requestId", OmitEmpty: true, Trim: true, Usage: "幂等请求标识（1～128 字符；省略时由 CLI 自动生成，重试请复用原值）"},
		},
		Safety:        contract.SafetySpec{Effect: "write", Risk: "high", Confirmation: "user_required", Idempotency: "idempotent"},
		OutputRollout: output.RolloutUnifiedActive,
		Contract: corecmd.ContractDecl{
			Identity:    contract.ToolIdentitySpec{ProductID: "ec", Name: "term_global_status", CanonicalPath: "ec.term_global_status", CLIPath: path, PrimaryCLIPath: path},
			Description: title,
			Interface:   contextCompositeInterface("通过 10780 调用 " + contextTermSetGlobalStatusTool + "（HSF updateGlobalStatus），不传空间或术语标识"),
			DryRun:      &contract.DryRunSpec{PreviewKind: contract.DryRunPreviewRequest},
			Parameters: []contract.ParamDecl{
				{Name: "status", Property: "status", Required: contextBoolPtr(true), Description: "目标状态：ENABLED 或 DISABLED"},
				{Name: "request-id", Property: "requestId", Description: "幂等请求标识（1～128 字符，省略时自动生成）"},
			},
			Selection: contract.SelectionSpec{
				AgentSummary: title,
				UseWhen:      []string{"在明确授权下开启或关闭整个企业的术语词典总开关"},
				AvoidWhen:    []string{"仅启停单条术语使用 ec term enable/disable；仅启停单个空间内单条术语使用 ec term space enable/disable"},
				Examples:     []string{example},
			},
			Result: contextResultSpec([]contract.ResultOutcome{contract.ResultOutcomeSuccess, contract.ResultOutcomeFailure}, map[string]any{
				"updated":         contextLearningField("boolean", "服务端布尔操作结果；实际开关状态以 readbackCommand 回读的 globalEnabled 为准"),
				"status":          contextLearningField("string", "本次请求的目标状态 ENABLED 或 DISABLED"),
				"requestId":       contextLearningField("string", "本次提交使用的幂等请求标识"),
				"readbackCommand": contextLearningField("string", "通过 ec term ls 回读 globalEnabled 的命令"),
				"traceId":         contextLearningField("string", "服务端跟踪标识"),
			}),
		},
		Validate: func(cmd *cobra.Command, _ []string) error {
			rawStatus, _ := cmd.Flags().GetString("status")
			if _, err := contextValidateTermStatusValue(rawStatus); err != nil {
				return err
			}
			return contextValidateTermRequestID(cmd)
		},
		ResultInvoke: func(c *corecmd.Ctx, args map[string]any) (output.CommandResult, error) {
			status, err := contextValidateTermStatusValue(stringMapValue(args, "status"))
			if err != nil {
				return nil, err
			}
			args["status"] = status
			if err := contextEnsureTermRequestID(runtime, args); err != nil {
				return nil, err
			}
			receipt, dry, err := runtime.invokeContextTerm(c, contextTermSetGlobalStatusTool, args)
			if err != nil {
				return nil, err
			}
			if dry {
				return output.Success(receipt, output.WithDryRun()), nil
			}
			receipt["status"] = status
			receipt["requestId"] = stringMapValue(args, "requestId")
			receipt["readbackCommand"] = "dws ec term ls --page 1 --page-size 1 --format json"
			return output.Success(receipt), nil
		},
	})
}

func newContextTermSpaceListCommand(runtime *contextRuntime) *cobra.Command {
	const path = "ec term space ls"
	title := "分页查询单个知识空间内的企业术语列表"
	example := "dws ec term space ls --context-set <空间ID> --page 1 --page-size 20 --format json"
	return newContextLeaf(corecmd.Spec{
		Use:     "ls",
		Short:   title,
		Long:    "分页查询指定知识空间（--context-set）下的企业术语列表（需 enterpriseKnowledge 菜单权限与空间查看权限 SPACE_VIEW）。支持按范围 ALL（默认）、GLOBAL 或 SPACE 与关键词筛选（不接受 SHARED 或 MULTI，也不序列化 includeGlobal）。返回 globalEnabled、canSetSpaceStatus（当前身份是否可在该空间启停术语）及每条术语的 version（用于空间启停乐观锁 --expected-version）、scope（可返回 SHARED 表示关联多空间）、spaceEnabled 与 effectiveEnabled。",
		Example: "  " + example + "\n  dws ec term space ls --context-set <空间ID> --scope SPACE --keyword '报销' --format json",
		Flags: []corecmd.FlagSpec{
			contextRequiredFlag("context-set", "contextSetId", "目标知识空间 ID（1～128 字符）"),
			{Name: "scope", Bind: "scope", OmitEmpty: true, Trim: true, Usage: "查询范围：ALL（默认）、GLOBAL 或 SPACE（不可传 SHARED 或 MULTI）"},
			{Name: "keyword", Bind: "keyword", OmitEmpty: true, Trim: true, Usage: "按术语名称/全称/别名/释义关键词筛选，最多 256 字"},
			{Name: "page", Bind: "page", Kind: corecmd.KindInt, Usage: "页码，默认 1，正整数"},
			{Name: "page-size", Bind: "pageSize", Kind: corecmd.KindInt, Usage: "每页条数，默认 20，范围 1～100"},
		},
		Safety:        contextReadSafety(),
		OutputRollout: output.RolloutUnifiedActive,
		Contract: corecmd.ContractDecl{
			Identity:    contract.ToolIdentitySpec{ProductID: "ec", Name: "term_space_list", CanonicalPath: "ec.term_space_list", CLIPath: path, PrimaryCLIPath: path},
			Description: title,
			Interface:   contextCompositeInterface("通过 10780 调用 " + contextTermListSpaceTermsTool + "（HSF listSpaceTerms），身份由网关注入"),
			DryRun:      &contract.DryRunSpec{PreviewKind: contract.DryRunPreviewRequest},
			Parameters: []contract.ParamDecl{
				{Name: "context-set", Property: "contextSetId", Required: contextBoolPtr(true), Description: "目标知识空间 ID"},
				{Name: "scope", Property: "scope", Description: "查询范围：ALL、GLOBAL 或 SPACE（不接受 SHARED 或 MULTI）"},
				{Name: "keyword", Property: "keyword", Description: "关键词筛选，最多 256 字"},
				{Name: "page", Property: "page", InterfaceType: "integer", Description: "页码，默认 1，正整数"},
				{Name: "page-size", Property: "pageSize", InterfaceType: "integer", Description: "每页条数，默认 20，范围 1～100"},
			},
			Selection: contract.SelectionSpec{
				AgentSummary: title,
				UseWhen:      []string{"查看单个知识空间下可见的企业术语、权限标记 canSetSpaceStatus、空间开关 spaceEnabled、实际生效状态 effectiveEnabled 及乐观锁 version"},
				AvoidWhen:    []string{"跨多空间或企业管理端查询使用 ec term ls；空间内启停术语使用 ec term space enable/disable"},
				Examples:     []string{example},
			},
			Result: contextResultSpec([]contract.ResultOutcome{contract.ResultOutcomeSuccess, contract.ResultOutcomeFailure}, map[string]any{
				"total":             contextLearningField("integer", "符合条件的术语总数"),
				"page":              contextLearningField("integer", "当前页码"),
				"pageSize":          contextLearningField("integer", "每页条数"),
				"hasMore":           contextLearningField("boolean", "是否存在下一页"),
				"globalEnabled":     contextLearningField("boolean", "企业术语总开关当前是否开启"),
				"canSetSpaceStatus": contextLearningField("boolean", "当前身份是否具备该空间术语启停配置权限（SPACE_CONFIGURE）"),
				"items":             map[string]any{"type": "array", "items": map[string]any{"type": "object"}, "description": "单空间术语列表（含 termId、version、status、scope[可返回 SHARED]、spaceEnabled、effectiveEnabled）"},
				"traceId":           contextLearningField("string", "服务端跟踪标识"),
			}),
		},
		Validate: func(cmd *cobra.Command, _ []string) error {
			if err := contextValidateTermSpaceID(cmd); err != nil {
				return err
			}
			if cmd.Flags().Changed("scope") {
				raw, _ := cmd.Flags().GetString("scope")
				scope := strings.ToUpper(strings.TrimSpace(raw))
				if scope == "SHARED" {
					return apperrors.NewValidation("--scope 不接受 SHARED（SHARED 仅作返回值表示术语关联多空间，查询请使用 ALL、GLOBAL 或 SPACE）",
						apperrors.WithReason("context_term_input_invalid"))
				}
				if scope != "ALL" && scope != "GLOBAL" && scope != "SPACE" {
					return apperrors.NewValidation("单空间查询 --scope 仅支持 ALL、GLOBAL 或 SPACE", apperrors.WithReason("context_term_input_invalid"))
				}
			}
			if cmd.Flags().Changed("keyword") {
				kw, _ := cmd.Flags().GetString("keyword")
				if utf8.RuneCountInString(strings.TrimSpace(kw)) > 256 {
					return apperrors.NewValidation("--keyword 不能超过 256 个字符", apperrors.WithReason("context_term_input_invalid"))
				}
			}
			return contextValidateTermPageFlags(cmd)
		},
		ResultInvoke: func(c *corecmd.Ctx, args map[string]any) (output.CommandResult, error) {
			if scope := stringMapValue(args, "scope"); scope != "" {
				args["scope"] = strings.ToUpper(scope)
			}
			reqPage := 1
			if c.Command().Flags().Changed("page") {
				reqPage, _ = c.Command().Flags().GetInt("page")
			} else {
				delete(args, "page")
			}
			if !c.Command().Flags().Changed("page-size") {
				delete(args, "pageSize")
			}
			receipt, dry, err := runtime.invokeContextTerm(c, contextTermListSpaceTermsTool, args)
			if err != nil {
				return nil, err
			}
			if dry {
				return output.Success(receipt, output.WithDryRun()), nil
			}
			meta, err := contextTermPageMeta(receipt, reqPage, contextTermListSpaceTermsTool)
			if err != nil {
				return nil, err
			}
			return output.Success(receipt, output.WithMeta(meta)), nil
		},
	})
}

func newContextTermSpaceToggleCommand(runtime *contextRuntime, enable bool) *cobra.Command {
	use, name, status := "disable", "term_space_disable", "DISABLED"
	title, actionVerb := "在指定空间内停用单条企业术语", "停用"
	if enable {
		use, name, status = "enable", "term_space_enable", "ENABLED"
		title, actionVerb = "在指定空间内启用单条企业术语", "启用"
	}
	path := "ec term space " + use
	example := "dws " + path + " --context-set <空间ID> --term-id <术语ID> --expected-version 1 --format json"
	return newContextLeaf(corecmd.Spec{
		Use:     use,
		Short:   title,
		Long:    fmt.Sprintf("在指定知识空间（--context-set）内按 --term-id 与正整数乐观锁 --expected-version %s单条企业术语（status=%s，需 enterpriseKnowledge 与空间配置权限 SPACE_CONFIGURE）。操作仅修改当前空间的启停设置，保留术语内容版本；服务端禁用自动重试。遇 VERSION_CONFLICT 须先用 ec term space ls 重新读取最新 version 并确认修改，禁止盲目重试；实际状态以 readbackCommand 回读的 spaceEnabled/effectiveEnabled 为准。", actionVerb, status),
		Example: "  " + example,
		Flags: []corecmd.FlagSpec{
			contextRequiredFlag("context-set", "contextSetId", "目标知识空间 ID（1～128 字符）"),
			contextRequiredFlag("term-id", "termId", fmt.Sprintf("待在空间内%s的企业术语 ID", actionVerb)),
			{Name: "expected-version", Bind: "expectedVersion", Kind: corecmd.KindInt, Required: true, MarkRequired: true, Usage: "乐观锁版本号（正整数，来自 ec term space ls 的 version 字段）"},
			{Name: "request-id", Bind: "requestId", OmitEmpty: true, Trim: true, Usage: "幂等请求标识（1～128 字符；省略时自动生成，重试请复用原值）"},
		},
		Safety:        contract.SafetySpec{Effect: "write", Risk: "medium", Confirmation: "user_required", Idempotency: "idempotent"},
		OutputRollout: output.RolloutUnifiedActive,
		Contract: corecmd.ContractDecl{
			Identity:    contract.ToolIdentitySpec{ProductID: "ec", Name: name, CanonicalPath: "ec." + name, CLIPath: path, PrimaryCLIPath: path},
			Description: title,
			Interface:   contextCompositeInterface("通过 10780 调用 " + contextTermUpdateSpaceStatusTool + "（HSF updateSpaceStatus），切换空间内术语状态为 " + status),
			DryRun:      &contract.DryRunSpec{PreviewKind: contract.DryRunPreviewRequest},
			Parameters: []contract.ParamDecl{
				{Name: "context-set", Property: "contextSetId", Required: contextBoolPtr(true), Description: "目标知识空间 ID"},
				{Name: "term-id", Property: "termId", Required: contextBoolPtr(true), Description: fmt.Sprintf("待%s的企业术语 ID", actionVerb)},
				{Name: "expected-version", Property: "expectedVersion", InterfaceType: "integer", Required: contextBoolPtr(true), Description: "乐观锁版本号（正整数）"},
				{Name: "request-id", Property: "requestId", Description: "幂等请求标识（1～128 字符，省略时自动生成）"},
			},
			Selection: contract.SelectionSpec{
				AgentSummary: title,
				UseWhen:      []string{fmt.Sprintf("在单个知识空间内%s某条企业术语（不影响术语正文版本与其他空间）", actionVerb)},
				AvoidWhen:    []string{"切换术语在全企业的整体启停使用 ec term enable/disable；切换企业总开关使用 ec term global-status"},
				Examples:     []string{example},
			},
			Result: contextResultSpec([]contract.ResultOutcome{contract.ResultOutcomeSuccess, contract.ResultOutcomeFailure}, map[string]any{
				"updated":         contextLearningField("boolean", "服务端布尔操作结果；实际状态以 readbackCommand 回读的 spaceEnabled/effectiveEnabled 为准"),
				"contextSetId":    contextLearningField("string", "目标知识空间 ID"),
				"termId":          contextLearningField("string", "目标企业术语 ID"),
				"status":          contextLearningField("string", "本次请求的目标空间状态 ENABLED 或 DISABLED"),
				"expectedVersion": contextLearningField("integer", "本次校验的乐观锁版本号"),
				"requestId":       contextLearningField("string", "本次提交使用的幂等请求标识"),
				"readbackCommand": contextLearningField("string", "通过 ec term space ls 回读最新 spaceEnabled 与 effectiveEnabled 的命令"),
				"traceId":         contextLearningField("string", "服务端跟踪标识"),
			}),
		},
		Validate: func(cmd *cobra.Command, _ []string) error {
			if err := contextValidateTermSpaceID(cmd); err != nil {
				return err
			}
			if err := contextValidateTermID(cmd); err != nil {
				return err
			}
			if err := contextValidateTermExpectedVersion(cmd, "ec term space ls"); err != nil {
				return err
			}
			return contextValidateTermRequestID(cmd)
		},
		ResultInvoke: func(c *corecmd.Ctx, args map[string]any) (output.CommandResult, error) {
			args["status"] = status
			if err := contextEnsureTermRequestID(runtime, args); err != nil {
				return nil, err
			}
			receipt, dry, err := runtime.invokeContextTerm(c, contextTermUpdateSpaceStatusTool, args)
			if err != nil {
				return nil, err
			}
			if dry {
				return output.Success(receipt, output.WithDryRun()), nil
			}
			spaceID := stringMapValue(args, "contextSetId")
			receipt["contextSetId"] = spaceID
			receipt["termId"] = stringMapValue(args, "termId")
			receipt["status"] = status
			receipt["expectedVersion"] = args["expectedVersion"]
			receipt["requestId"] = stringMapValue(args, "requestId")
			if cmd := contextTermSpaceListReadbackCommand(spaceID); cmd != "" {
				receipt["readbackCommand"] = cmd
			}
			return output.Success(receipt), nil
		},
	})
}

func newContextTermGetCommand(runtime *contextRuntime) *cobra.Command {
	const path = "ec term get"
	title := "查询单条企业术语详情"
	example := "dws ec term get --term-id <术语ID> --format json"
	return newContextLeaf(corecmd.Spec{
		Use:     "get",
		Short:   title,
		Long:    "按 --term-id 回读单条企业术语的完整名称、全称、释义、近似关键词、绑定空间（含 spaces[].creatorName，未解析到姓名时可为空）、启停状态及当前版本号 version（用于后续 update/enable/disable/rm 的 --expected-version）。",
		Example: "  " + example,
		Flags: []corecmd.FlagSpec{
			contextRequiredFlag("term-id", "termId", "企业术语 ID（来自 ec term ls 或 ec term create）"),
		},
		Safety:        contextReadSafety(),
		OutputRollout: output.RolloutUnifiedActive,
		Contract: corecmd.ContractDecl{
			Identity:    contract.ToolIdentitySpec{ProductID: "ec", Name: "term_get", CanonicalPath: "ec.term_get", CLIPath: path, PrimaryCLIPath: path},
			Description: title,
			Interface:   contextCompositeInterface("通过 10780 调用 " + contextTermGetTool + "，按 termId 查询详情"),
			DryRun:      &contract.DryRunSpec{PreviewKind: contract.DryRunPreviewRequest},
			Parameters: []contract.ParamDecl{
				{Name: "term-id", Property: "termId", Required: contextBoolPtr(true), Description: "企业术语 ID"},
			},
			Selection: contract.SelectionSpec{
				AgentSummary: title,
				UseWhen:      []string{"按 termId 核对术语完整内容、绑定空间（含可空 creatorName）、启停状态及最新乐观锁版本号 version"},
				AvoidWhen:    []string{"浏览术语列表使用 ec term ls；查询变更记录使用 ec term history"},
				Examples:     []string{example},
			},
			Result: contextResultSpec([]contract.ResultOutcome{contract.ResultOutcomeSuccess, contract.ResultOutcomeFailure}, map[string]any{
				"termId":        contextLearningField("string", "企业术语 ID"),
				"name":          contextLearningField("string", "术语名称"),
				"fullName":      contextLearningField("string", "术语全称"),
				"meaning":       contextLearningField("string", "术语释义"),
				"aliases":       map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "近似关键词列表"},
				"contextSetIds": map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "绑定知识空间 ID 列表，空表示全组织公用"},
				"spaces":        map[string]any{"type": "array", "items": map[string]any{"type": "object"}, "description": "关联空间详情列表（contextSetId、name、creatorName[可空]、documentCount）"},
				"status":        contextLearningField("string", "启停状态 ENABLED 或 DISABLED"),
				"version":       contextLearningField("integer", "当前版本号（乐观锁 expectedVersion）"),
				"traceId":       contextLearningField("string", "服务端跟踪标识"),
			}),
		},
		Validate: func(cmd *cobra.Command, _ []string) error {
			return contextValidateTermID(cmd)
		},
		ResultInvoke: func(c *corecmd.Ctx, args map[string]any) (output.CommandResult, error) {
			receipt, dry, err := runtime.invokeContextTerm(c, contextTermGetTool, args)
			if err != nil {
				return nil, err
			}
			if dry {
				return output.Success(receipt, output.WithDryRun()), nil
			}
			return output.Success(receipt), nil
		},
	})
}

func contextTermSaveFlags(isUpdate bool) []corecmd.FlagSpec {
	flags := []corecmd.FlagSpec{}
	if isUpdate {
		flags = append(flags,
			contextRequiredFlag("term-id", "termId", "待修改的企业术语 ID"),
			corecmd.FlagSpec{Name: "expected-version", Bind: "expectedVersion", Kind: corecmd.KindInt, Required: true, MarkRequired: true, Usage: "乐观锁版本号（正整数，须与 ec term get 返回的 version 一致）"},
		)
	}
	flags = append(flags,
		contextRequiredFlag("name", "name", "术语名称，必填，最多 256 字"),
		corecmd.FlagSpec{Name: "full-name", Bind: "fullName", OmitEmpty: true, Trim: true, Usage: "术语全称，选填，最多 256 字，留空沿用术语名称"},
		corecmd.FlagSpec{Name: "meaning", Bind: "meaning", OmitEmpty: true, Trim: true, Usage: "术语释义，选填，最多 4096 字"},
		corecmd.FlagSpec{Name: "aliases", Bind: "aliases", Kind: corecmd.KindStringSlice, Usage: "近似关键词列表（可重复或逗号分隔，最多 10 个，每个限 256 字）"},
		corecmd.FlagSpec{Name: "context-sets", Bind: "contextSetIds", Kind: corecmd.KindStringSlice, Usage: "绑定的知识空间 ID 列表（留空表示全组织公用）"},
		corecmd.FlagSpec{Name: "status", Bind: "status", OmitEmpty: true, Trim: true, Usage: "启停状态：ENABLED（默认）或 DISABLED"},
		corecmd.FlagSpec{Name: "request-id", Bind: "requestId", OmitEmpty: true, Trim: true, Usage: "幂等请求标识（1～128 字符；省略时由 CLI 自动生成，重试请复用原值）"},
	)
	return flags
}

func contextTermSaveParams(isUpdate bool) []contract.ParamDecl {
	params := []contract.ParamDecl{}
	if isUpdate {
		params = append(params,
			contract.ParamDecl{Name: "term-id", Property: "termId", Required: contextBoolPtr(true), Description: "待修改的企业术语 ID"},
			contract.ParamDecl{Name: "expected-version", Property: "expectedVersion", InterfaceType: "integer", Required: contextBoolPtr(true), Description: "乐观锁版本号（正整数）"},
		)
	}
	params = append(params,
		contract.ParamDecl{Name: "name", Property: "name", Required: contextBoolPtr(true), Description: "术语名称，最多 256 字"},
		contract.ParamDecl{Name: "full-name", Property: "fullName", Description: "术语全称，最多 256 字"},
		contract.ParamDecl{Name: "meaning", Property: "meaning", Description: "术语释义，最多 4096 字"},
		contract.ParamDecl{Name: "aliases", Property: "aliases", InterfaceType: "array", Description: "近似关键词列表，最多 10 个"},
		contract.ParamDecl{Name: "context-sets", Property: "contextSetIds", InterfaceType: "array", Description: "绑定的知识空间 ID 列表，留空表示全组织公用"},
		contract.ParamDecl{Name: "status", Property: "status", Description: "启停状态 ENABLED 或 DISABLED"},
		contract.ParamDecl{Name: "request-id", Property: "requestId", Description: "幂等请求标识（1～128 字符，省略时自动生成）"},
	)
	return params
}

func contextValidateTermSaveArgs(cmd *cobra.Command, isUpdate bool) error {
	if isUpdate {
		if err := contextValidateTermID(cmd); err != nil {
			return err
		}
		if err := contextValidateTermExpectedVersion(cmd, "ec term get"); err != nil {
			return err
		}
	}
	name, _ := cmd.Flags().GetString("name")
	name = strings.TrimSpace(name)
	if name == "" || utf8.RuneCountInString(name) > contextTermMaxNameRunes {
		return apperrors.NewValidation(fmt.Sprintf("--name 须为 1～%d 个非空字符", contextTermMaxNameRunes), apperrors.WithReason("context_term_input_invalid"))
	}
	if cmd.Flags().Changed("full-name") {
		fullName, _ := cmd.Flags().GetString("full-name")
		if utf8.RuneCountInString(strings.TrimSpace(fullName)) > contextTermMaxNameRunes {
			return apperrors.NewValidation(fmt.Sprintf("--full-name 不能超过 %d 个字符", contextTermMaxNameRunes), apperrors.WithReason("context_term_input_invalid"))
		}
	}
	if cmd.Flags().Changed("meaning") {
		meaning, _ := cmd.Flags().GetString("meaning")
		if utf8.RuneCountInString(strings.TrimSpace(meaning)) > contextTermMaxMeaningRunes {
			return apperrors.NewValidation(fmt.Sprintf("--meaning 不能超过 %d 个字符", contextTermMaxMeaningRunes), apperrors.WithReason("context_term_input_invalid"))
		}
	}
	if cmd.Flags().Changed("aliases") {
		aliases, _ := cmd.Flags().GetStringSlice("aliases")
		if _, err := contextCanonicalTermStrings(aliases, "aliases", contextTermMaxAliases, contextTermMaxNameRunes); err != nil {
			return err
		}
	}
	if cmd.Flags().Changed("context-sets") {
		sets, _ := cmd.Flags().GetStringSlice("context-sets")
		if _, err := contextCanonicalTermStrings(sets, "context-sets", 0, 128); err != nil {
			return err
		}
	}
	if cmd.Flags().Changed("status") {
		st, _ := cmd.Flags().GetString("status")
		if _, err := contextValidateTermStatusValue(st); err != nil {
			return err
		}
	}
	return contextValidateTermRequestID(cmd)
}

func invokeContextTermSave(c *corecmd.Ctx, runtime *contextRuntime, args map[string]any) (output.CommandResult, error) {
	if c.Command().Flags().Changed("aliases") {
		raw, _ := args["aliases"].([]string)
		aliases, err := contextCanonicalTermStrings(raw, "aliases", contextTermMaxAliases, contextTermMaxNameRunes)
		if err != nil {
			return nil, err
		}
		args["aliases"] = aliases
	} else {
		delete(args, "aliases")
	}
	if c.Command().Flags().Changed("context-sets") {
		raw, _ := args["contextSetIds"].([]string)
		sets, err := contextCanonicalTermStrings(raw, "context-sets", 0, 128)
		if err != nil {
			return nil, err
		}
		args["contextSetIds"] = sets
	} else {
		delete(args, "contextSetIds")
	}
	if st := stringMapValue(args, "status"); st != "" {
		args["status"] = strings.ToUpper(st)
	}
	if err := contextEnsureTermRequestID(runtime, args); err != nil {
		return nil, err
	}
	receipt, dry, err := runtime.invokeContextTerm(c, contextTermSaveTool, args)
	if err != nil {
		return nil, err
	}
	if dry {
		return output.Success(receipt, output.WithDryRun()), nil
	}
	termID := firstNonEmpty(stringMapValue(receipt, "termId"), stringMapValue(args, "termId"))
	if cmd := contextTermReadbackCommand(termID); cmd != "" {
		receipt["readbackCommand"] = cmd
	}
	return output.Success(receipt), nil
}

func newContextTermCreateCommand(runtime *contextRuntime) *cobra.Command {
	const path = "ec term create"
	title := "新增单条企业术语"
	example := "dws ec term create --name 'EC' --full-name 'Enterprise Context' --meaning '钉钉企业知识底座' --aliases '企业知识底座,知识空间底座' --format json"
	return newContextLeaf(corecmd.Spec{
		Use:           "create",
		Short:         title,
		Long:          "新增单条企业术语。省略 --context-sets 表示全组织公用；指定 --context-sets 则仅在目标空间生效。--request-id 省略时由 CLI 自动生成，重试请显式传入原值。批量新增请使用 ec term import-preview。",
		Example:       "  " + example + "\n  dws ec term create --name 'EC' --context-sets <空间ID> --format json",
		Flags:         contextTermSaveFlags(false),
		Safety:        contract.SafetySpec{Effect: "write", Risk: "medium", Confirmation: "user_required", Idempotency: "non_idempotent"},
		OutputRollout: output.RolloutUnifiedActive,
		Contract: corecmd.ContractDecl{
			Identity:    contract.ToolIdentitySpec{ProductID: "ec", Name: "term_create", CanonicalPath: "ec.term_create", CLIPath: path, PrimaryCLIPath: path},
			Description: title,
			Interface:   contextCompositeInterface("通过 10780 调用 " + contextTermSaveTool + "，新增单条企业术语"),
			DryRun:      &contract.DryRunSpec{PreviewKind: contract.DryRunPreviewRequest},
			Parameters:  contextTermSaveParams(false),
			Selection: contract.SelectionSpec{
				AgentSummary: title,
				UseWhen:      []string{"向企业术语词典新增单条术语（全组织公用或绑定指定空间）"},
				AvoidWhen:    []string{"修改已有术语使用 ec term update；批量导入多条使用 ec term import-preview"},
				Examples:     []string{example},
			},
			Result: contextResultSpec([]contract.ResultOutcome{contract.ResultOutcomeSuccess, contract.ResultOutcomeFailure}, map[string]any{
				"termId":          contextLearningField("string", "新建的企业术语 ID"),
				"version":         contextLearningField("integer", "当前版本号"),
				"changed":         contextLearningField("boolean", "是否产生变更"),
				"readbackCommand": contextLearningField("string", "回读新建术语详情的命令"),
				"traceId":         contextLearningField("string", "服务端跟踪标识"),
			}),
		},
		Validate: func(cmd *cobra.Command, _ []string) error {
			return contextValidateTermSaveArgs(cmd, false)
		},
		ResultInvoke: func(c *corecmd.Ctx, args map[string]any) (output.CommandResult, error) {
			return invokeContextTermSave(c, runtime, args)
		},
	})
}

func newContextTermUpdateCommand(runtime *contextRuntime) *cobra.Command {
	const path = "ec term update"
	title := "修改已有企业术语（乐观锁全量保存）"
	example := "dws ec term update --term-id <术语ID> --expected-version 1 --name 'EC' --full-name 'Enterprise Context' --meaning '更新后的释义' --format json"
	return newContextLeaf(corecmd.Spec{
		Use:           "update",
		Short:         title,
		Long:          "按 --term-id 与 --expected-version 全量更新已有企业术语。修改前须先用 ec term get 核对最新版本号 version 与现有字段，避免覆盖未传字段或触发 VERSION_CONFLICT。",
		Example:       "  " + example,
		Flags:         contextTermSaveFlags(true),
		Safety:        contract.SafetySpec{Effect: "write", Risk: "medium", Confirmation: "user_required", Idempotency: "idempotent"},
		OutputRollout: output.RolloutUnifiedActive,
		Contract: corecmd.ContractDecl{
			Identity:    contract.ToolIdentitySpec{ProductID: "ec", Name: "term_update", CanonicalPath: "ec.term_update", CLIPath: path, PrimaryCLIPath: path},
			Description: title,
			Interface:   contextCompositeInterface("通过 10780 调用 " + contextTermSaveTool + "，带乐观锁版本号全量更新企业术语"),
			DryRun:      &contract.DryRunSpec{PreviewKind: contract.DryRunPreviewRequest},
			Parameters:  contextTermSaveParams(true),
			Selection: contract.SelectionSpec{
				AgentSummary: title,
				UseWhen:      []string{"修改已有企业术语的名称、全称、释义、近似关键词或绑定空间"},
				AvoidWhen:    []string{"仅启停术语使用 ec term enable/disable；仅启停单空间内术语使用 ec term space enable/disable；新增术语使用 ec term create"},
				Examples:     []string{example},
			},
			Result: contextResultSpec([]contract.ResultOutcome{contract.ResultOutcomeSuccess, contract.ResultOutcomeFailure}, map[string]any{
				"termId":          contextLearningField("string", "修改后的企业术语 ID"),
				"version":         contextLearningField("integer", "更新后的最新版本号"),
				"changed":         contextLearningField("boolean", "是否产生变更"),
				"readbackCommand": contextLearningField("string", "回读修改后详情的命令"),
				"traceId":         contextLearningField("string", "服务端跟踪标识"),
			}),
		},
		Validate: func(cmd *cobra.Command, _ []string) error {
			return contextValidateTermSaveArgs(cmd, true)
		},
		ResultInvoke: func(c *corecmd.Ctx, args map[string]any) (output.CommandResult, error) {
			return invokeContextTermSave(c, runtime, args)
		},
	})
}

func newContextTermToggleCommand(runtime *contextRuntime, enable bool) *cobra.Command {
	use, name, status := "disable", "term_disable", "DISABLED"
	title, actionVerb := "停用单条企业术语（整体状态）", "停用"
	if enable {
		use, name, status = "enable", "term_enable", "ENABLED"
		title, actionVerb = "启用单条企业术语（整体状态）", "启用"
	}
	path := "ec term " + use
	example := "dws " + path + " --term-id <术语ID> --expected-version 1 --format json"
	return newContextLeaf(corecmd.Spec{
		Use:     use,
		Short:   title,
		Long:    fmt.Sprintf("按 --term-id 与乐观锁 --expected-version %s单条企业术语整体状态（status=%s，不附带空间标识）。操作前请先用 ec term get 取得当前版本号，完成后用 readbackCommand 回读核验；仅针对单个空间启停请使用 ec term space %s。", actionVerb, status, use),
		Example: "  " + example,
		Flags: []corecmd.FlagSpec{
			contextRequiredFlag("term-id", "termId", fmt.Sprintf("待%s的企业术语 ID", actionVerb)),
			{Name: "expected-version", Bind: "expectedVersion", Kind: corecmd.KindInt, Required: true, MarkRequired: true, Usage: "乐观锁版本号（正整数，来自 ec term get）"},
			{Name: "request-id", Bind: "requestId", OmitEmpty: true, Trim: true, Usage: "幂等请求标识（1～128 字符；省略时自动生成）"},
		},
		Safety:        contract.SafetySpec{Effect: "write", Risk: "medium", Confirmation: "user_required", Idempotency: "idempotent"},
		OutputRollout: output.RolloutUnifiedActive,
		Contract: corecmd.ContractDecl{
			Identity:    contract.ToolIdentitySpec{ProductID: "ec", Name: name, CanonicalPath: "ec." + name, CLIPath: path, PrimaryCLIPath: path},
			Description: title,
			Interface:   contextCompositeInterface("通过 10780 调用 " + contextTermUpdateStatusTool + "，将术语整体状态切换为 " + status),
			DryRun:      &contract.DryRunSpec{PreviewKind: contract.DryRunPreviewRequest},
			Parameters: []contract.ParamDecl{
				{Name: "term-id", Property: "termId", Required: contextBoolPtr(true), Description: fmt.Sprintf("待%s的企业术语 ID", actionVerb)},
				{Name: "expected-version", Property: "expectedVersion", InterfaceType: "integer", Required: contextBoolPtr(true), Description: "乐观锁版本号（正整数）"},
				{Name: "request-id", Property: "requestId", Description: "幂等请求标识（1～128 字符，省略时自动生成）"},
			},
			Selection: contract.SelectionSpec{
				AgentSummary: title,
				UseWhen:      []string{fmt.Sprintf("%s指定企业术语的整体状态", actionVerb)},
				AvoidWhen:    []string{"仅在单个空间内启停使用 ec term space enable/disable；切换企业总开关使用 ec term global-status；修改正文使用 ec term update"},
				Examples:     []string{example},
			},
			Result: contextResultSpec([]contract.ResultOutcome{contract.ResultOutcomeSuccess, contract.ResultOutcomeFailure}, map[string]any{
				"termId":          contextLearningField("string", "目标企业术语 ID"),
				"version":         contextLearningField("integer", "更新后的最新版本号"),
				"changed":         contextLearningField("boolean", "是否产生状态变更"),
				"readbackCommand": contextLearningField("string", "回读最新状态与版本号的命令"),
				"traceId":         contextLearningField("string", "服务端跟踪标识"),
			}),
		},
		Validate: func(cmd *cobra.Command, _ []string) error {
			if err := contextValidateTermID(cmd); err != nil {
				return err
			}
			if err := contextValidateTermExpectedVersion(cmd, "ec term get"); err != nil {
				return err
			}
			return contextValidateTermRequestID(cmd)
		},
		ResultInvoke: func(c *corecmd.Ctx, args map[string]any) (output.CommandResult, error) {
			args["status"] = status
			if err := contextEnsureTermRequestID(runtime, args); err != nil {
				return nil, err
			}
			receipt, dry, err := runtime.invokeContextTerm(c, contextTermUpdateStatusTool, args)
			if err != nil {
				return nil, err
			}
			if dry {
				return output.Success(receipt, output.WithDryRun()), nil
			}
			termID := firstNonEmpty(stringMapValue(receipt, "termId"), stringMapValue(args, "termId"))
			if cmd := contextTermReadbackCommand(termID); cmd != "" {
				receipt["readbackCommand"] = cmd
			}
			return output.Success(receipt), nil
		},
	})
}

func newContextTermDeleteCommand(runtime *contextRuntime) *cobra.Command {
	const path = "ec term rm"
	title := "删除单条企业术语"
	example := "dws ec term rm --term-id <术语ID> --expected-version 1 --format json"
	return newContextLeaf(corecmd.Spec{
		Use:     "rm",
		Short:   title,
		Long:    "按 --term-id 与乐观锁 --expected-version 删除单条企业术语。高风险操作，执行前请先用 ec term get 核对目标术语和当前版本号，经用户确认后再执行。",
		Example: "  " + example,
		Flags: []corecmd.FlagSpec{
			contextRequiredFlag("term-id", "termId", "待删除的企业术语 ID"),
			{Name: "expected-version", Bind: "expectedVersion", Kind: corecmd.KindInt, Required: true, MarkRequired: true, Usage: "乐观锁版本号（正整数，来自 ec term get）"},
			{Name: "request-id", Bind: "requestId", OmitEmpty: true, Trim: true, Usage: "幂等请求标识（1～128 字符；省略时自动生成）"},
		},
		Safety:        contract.SafetySpec{Effect: "write", Risk: "high", Confirmation: "user_required", Idempotency: "idempotent"},
		OutputRollout: output.RolloutUnifiedActive,
		Contract: corecmd.ContractDecl{
			Identity:    contract.ToolIdentitySpec{ProductID: "ec", Name: "term_rm", CanonicalPath: "ec.term_rm", CLIPath: path, PrimaryCLIPath: path},
			Description: title,
			Interface:   contextCompositeInterface("通过 10780 调用 " + contextTermDeleteTool + "，按 termId 与 expectedVersion 删除术语"),
			DryRun:      &contract.DryRunSpec{PreviewKind: contract.DryRunPreviewRequest},
			Parameters: []contract.ParamDecl{
				{Name: "term-id", Property: "termId", Required: contextBoolPtr(true), Description: "待删除的企业术语 ID"},
				{Name: "expected-version", Property: "expectedVersion", InterfaceType: "integer", Required: contextBoolPtr(true), Description: "乐观锁版本号（正整数）"},
				{Name: "request-id", Property: "requestId", Description: "幂等请求标识（1～128 字符，省略时自动生成）"},
			},
			Selection: contract.SelectionSpec{
				AgentSummary: title,
				UseWhen:      []string{"按明确授权永久删除不再使用的企业术语"},
				AvoidWhen:    []string{"仅临时停用保留术语时使用 ec term disable；仅在单空间停用使用 ec term space disable"},
				Examples:     []string{example},
			},
			Result: contextResultSpec([]contract.ResultOutcome{contract.ResultOutcomeSuccess, contract.ResultOutcomeFailure}, map[string]any{
				"termId":  contextLearningField("string", "已删除的企业术语 ID"),
				"version": contextLearningField("integer", "删除后版本号"),
				"changed": contextLearningField("boolean", "是否产生删除变更"),
				"traceId": contextLearningField("string", "服务端跟踪标识"),
			}),
		},
		Validate: func(cmd *cobra.Command, _ []string) error {
			if err := contextValidateTermID(cmd); err != nil {
				return err
			}
			if err := contextValidateTermExpectedVersion(cmd, "ec term get"); err != nil {
				return err
			}
			return contextValidateTermRequestID(cmd)
		},
		ResultInvoke: func(c *corecmd.Ctx, args map[string]any) (output.CommandResult, error) {
			if err := contextEnsureTermRequestID(runtime, args); err != nil {
				return nil, err
			}
			receipt, dry, err := runtime.invokeContextTerm(c, contextTermDeleteTool, args)
			if err != nil {
				return nil, err
			}
			if dry {
				return output.Success(receipt, output.WithDryRun()), nil
			}
			return output.Success(receipt), nil
		},
	})
}

func newContextTermHistoryCommand(runtime *contextRuntime) *cobra.Command {
	const path = "ec term history"
	title := "查询企业术语变更历史"
	example := "dws ec term history --term-id <术语ID> --page 1 --page-size 20 --format json"
	return newContextLeaf(corecmd.Spec{
		Use:     "history",
		Short:   title,
		Long:    "分页查询指定企业术语（--term-id）的历次变更版本、操作方式、操作人名称与字段 diff。",
		Example: "  " + example,
		Flags: []corecmd.FlagSpec{
			contextRequiredFlag("term-id", "termId", "企业术语 ID"),
			{Name: "page", Bind: "page", Kind: corecmd.KindInt, Usage: "页码，默认 1，正整数"},
			{Name: "page-size", Bind: "pageSize", Kind: corecmd.KindInt, Usage: "每页条数，默认 20，范围 1～100"},
		},
		Safety:        contextReadSafety(),
		OutputRollout: output.RolloutUnifiedActive,
		Contract: corecmd.ContractDecl{
			Identity:    contract.ToolIdentitySpec{ProductID: "ec", Name: "term_history", CanonicalPath: "ec.term_history", CLIPath: path, PrimaryCLIPath: path},
			Description: title,
			Interface:   contextCompositeInterface("通过 10780 调用 " + contextTermHistoryTool + "，查询术语变更历史"),
			DryRun:      &contract.DryRunSpec{PreviewKind: contract.DryRunPreviewRequest},
			Parameters: []contract.ParamDecl{
				{Name: "term-id", Property: "termId", Required: contextBoolPtr(true), Description: "企业术语 ID"},
				{Name: "page", Property: "page", InterfaceType: "integer", Description: "页码，默认 1，正整数"},
				{Name: "page-size", Property: "pageSize", InterfaceType: "integer", Description: "每页条数，默认 20，范围 1～100"},
			},
			Selection: contract.SelectionSpec{
				AgentSummary: title,
				UseWhen:      []string{"审计或核对某条企业术语的历史版本修改记录与字段差异"},
				AvoidWhen:    []string{"查看当前最新术语内容使用 ec term get"},
				Examples:     []string{example},
			},
			Result: contextResultSpec([]contract.ResultOutcome{contract.ResultOutcomeSuccess, contract.ResultOutcomeFailure}, map[string]any{
				"total":   contextLearningField("integer", "变更记录总数"),
				"hasMore": contextLearningField("boolean", "是否存在下一页"),
				"items":   map[string]any{"type": "array", "items": map[string]any{"type": "object"}, "description": "变更记录列表（version、method、actorName、changedAt、diff）"},
				"traceId": contextLearningField("string", "服务端跟踪标识"),
			}),
		},
		Validate: func(cmd *cobra.Command, _ []string) error {
			if err := contextValidateTermID(cmd); err != nil {
				return err
			}
			return contextValidateTermPageFlags(cmd)
		},
		ResultInvoke: func(c *corecmd.Ctx, args map[string]any) (output.CommandResult, error) {
			page := 1
			if c.Command().Flags().Changed("page") {
				page, _ = c.Command().Flags().GetInt("page")
			} else {
				delete(args, "page")
			}
			if !c.Command().Flags().Changed("page-size") {
				delete(args, "pageSize")
			}
			receipt, dry, err := runtime.invokeContextTerm(c, contextTermHistoryTool, args)
			if err != nil {
				return nil, err
			}
			if dry {
				return output.Success(receipt, output.WithDryRun()), nil
			}
			meta, err := contextTermPageMeta(receipt, page, contextTermHistoryTool)
			if err != nil {
				return nil, err
			}
			return output.Success(receipt, output.WithMeta(meta)), nil
		},
	})
}

func contextValidateTermImportPayload(cmd *cobra.Command) error {
	if cmd.Flags().Changed("csv") {
		csvText, _ := cmd.Flags().GetString("csv")
		if strings.TrimSpace(csvText) == "" {
			return apperrors.NewValidation("--csv 不能为空白文本", apperrors.WithReason("context_term_content_empty"))
		}
		if len(csvText) > contextTermMaxCSVBytes {
			return apperrors.NewValidation("--csv 文本不能超过 2 MB", apperrors.WithReason("context_term_content_too_large"))
		}
	}
	if cmd.Flags().Changed("file") {
		path, _ := cmd.Flags().GetString("file")
		if _, _, err := contextReadTermImportFile(strings.TrimSpace(path)); err != nil {
			return err
		}
	}
	return nil
}

func contextAttachTermImportPayload(args map[string]any) error {
	path := stringMapValue(args, "importFile")
	if path == "" {
		return nil
	}
	csvText, xlsxBase64, err := contextReadTermImportFile(path)
	if err != nil {
		return err
	}
	delete(args, "importFile")
	if xlsxBase64 != "" {
		args["xlsxBase64"] = xlsxBase64
	} else {
		args["csvText"] = csvText
	}
	return nil
}

func newContextTermImportPreviewCommand(runtime *contextRuntime) *cobra.Command {
	const path = "ec term import-preview"
	title := "预览批量导入企业术语（CSV 或 XLSX）"
	example := "dws ec term import-preview --file ./terms.csv --format json"
	return newContextLeaf(corecmd.Spec{
		Use:     "import-preview",
		Short:   title,
		Long:    "只读预检待批量导入的企业术语文件（支持 UTF-8 CSV 最大 2 MB，或 .xlsx 最大 1 MiB，每批最多 200 条；列顺序为：术语名称,全称,术语含义,近似关键词,知识空间,术语ID，可用 ec term export --mode TEMPLATE 获取模板）。预检不写入数据，全部通过时返回 valid=true 与 previewToken；确认无误后携带同一份文件与 previewToken 执行 ec term import-confirm。",
		Example: "  " + example + "\n  dws ec term import-preview --file ./terms.xlsx --format json\n  dws ec term import-preview --csv '术语名称,全称,术语含义,近似关键词,知识空间,术语ID\nEC,Enterprise Context,企业知识底座,知识底座,,' --format json",
		Flags: []corecmd.FlagSpec{
			{Name: "file", Bind: "importFile", OmitEmpty: true, Trim: true, Usage: "本地 UTF-8 CSV（最大 2 MB）或 .xlsx（最大 1 MiB）文件路径（与 --csv 互斥）"},
			{Name: "csv", Bind: "csvText", OmitEmpty: true, Usage: "内联 UTF-8 CSV 文本（与 --file 互斥）"},
		},
		Constraints: []corecmd.Constraint{
			{Kind: corecmd.MutuallyExclusive, Flags: []string{"file", "csv"}},
			{Kind: corecmd.AtLeastOne, Flags: []string{"file", "csv"}},
		},
		Safety:        contextReadSafety(),
		OutputRollout: output.RolloutUnifiedActive,
		Contract: corecmd.ContractDecl{
			Identity:    contract.ToolIdentitySpec{ProductID: "ec", Name: "term_import_preview", CanonicalPath: "ec.term_import_preview", CLIPath: path, PrimaryCLIPath: path},
			Description: title,
			Interface:   contextCompositeInterface("通过 10780 调用 " + contextTermImportPreviewTool + "，只读预检 CSV/XLSX 并签发 previewToken"),
			DryRun:      &contract.DryRunSpec{PreviewKind: contract.DryRunPreviewRequest},
			Parameters: []contract.ParamDecl{
				{Name: "file", Property: "importFile", Description: "本地 CSV 或 XLSX 导入文件路径（与 --csv 互斥）"},
				{Name: "csv", Property: "csvText", Description: "内联 UTF-8 CSV 文本（与 --file 互斥）"},
			},
			Selection: contract.SelectionSpec{
				AgentSummary: title,
				UseWhen:      []string{"批量新增或更新企业术语前，预检 CSV/XLSX 逐行动作并取得 previewToken"},
				AvoidWhen:    []string{"单条新增使用 ec term create；已有 previewToken 提交导入使用 ec term import-confirm"},
				Examples:     []string{example},
			},
			Result: contextResultSpecWithSensitivePaths([]contract.ResultOutcome{contract.ResultOutcomeSuccess, contract.ResultOutcomeFailure}, map[string]any{
				"valid":        contextLearningField("boolean", "整批预检是否全部通过"),
				"previewToken": contextLearningField("string", "有效预检签发的预览令牌（确认导入时须携带同一份输入）"),
				"rows":         map[string]any{"type": "array", "items": map[string]any{"type": "object"}, "description": "逐行预检明细（line、name、action、aliases、spaces、errorCode、errorMsg）"},
				"nextCommand":  contextLearningField("string", "预检通过后的确认导入命令模板"),
				"traceId":      contextLearningField("string", "服务端跟踪标识"),
			}, "previewToken"),
		},
		Validate: func(cmd *cobra.Command, _ []string) error {
			return contextValidateTermImportPayload(cmd)
		},
		ResultInvoke: func(c *corecmd.Ctx, args map[string]any) (output.CommandResult, error) {
			origFile := stringMapValue(args, "importFile")
			if err := contextAttachTermImportPayload(args); err != nil {
				return nil, err
			}
			receipt, dry, err := runtime.invokeContextTerm(c, contextTermImportPreviewTool, args)
			if err != nil {
				return nil, err
			}
			if dry {
				return output.Success(receipt, output.WithDryRun()), nil
			}
			if valid, _ := receipt["valid"].(bool); valid {
				if origFile != "" {
					receipt["nextCommand"] = "dws ec term import-confirm --file <同一导入文件> --preview-token <previewToken> --format json"
				} else {
					receipt["nextCommand"] = "dws ec term import-confirm --csv <同一CSV文本> --preview-token <previewToken> --format json"
				}
			}
			return output.Success(receipt), nil
		},
	})
}

func newContextTermImportConfirmCommand(runtime *contextRuntime) *cobra.Command {
	const path = "ec term import-confirm"
	title := "确认批量导入企业术语（CSV 或 XLSX）"
	example := "dws ec term import-confirm --file ./terms.csv --preview-token <previewToken> --format json"
	return newContextLeaf(corecmd.Spec{
		Use:     "import-confirm",
		Short:   title,
		Long:    "使用与 ec term import-preview 完全一致的 CSV/XLSX 输入、预检返回的 --preview-token 及幂等 --request-id 提交批量导入。若数据在预检后发生变化或令牌过期将返回 PREVIEW_EXPIRED，需重新预检。完成后用 ec term ls 回读核验。",
		Example: "  " + example,
		Flags: []corecmd.FlagSpec{
			contextRequiredFlag("preview-token", "previewToken", "同员工下 import-preview 返回的预览令牌"),
			{Name: "file", Bind: "importFile", OmitEmpty: true, Trim: true, Usage: "与 import-preview 完全一致的本地 CSV 或 .xlsx 文件路径（与 --csv 互斥）"},
			{Name: "csv", Bind: "csvText", OmitEmpty: true, Usage: "与 import-preview 完全一致的内联 UTF-8 CSV 文本（与 --file 互斥）"},
			{Name: "request-id", Bind: "requestId", OmitEmpty: true, Trim: true, Usage: "幂等请求标识（1～128 字符；省略时自动生成）"},
		},
		Constraints: []corecmd.Constraint{
			{Kind: corecmd.MutuallyExclusive, Flags: []string{"file", "csv"}},
			{Kind: corecmd.AtLeastOne, Flags: []string{"file", "csv"}},
		},
		Safety:        contract.SafetySpec{Effect: "write", Risk: "medium", Confirmation: "user_required", Idempotency: "idempotent"},
		OutputRollout: output.RolloutUnifiedActive,
		Contract: corecmd.ContractDecl{
			Identity:    contract.ToolIdentitySpec{ProductID: "ec", Name: "term_import_confirm", CanonicalPath: "ec.term_import_confirm", CLIPath: path, PrimaryCLIPath: path},
			Description: title,
			Interface:   contextCompositeInterface("通过 10780 调用 " + contextTermImportConfirmTool + "，提交经预检确认的批量术语导入"),
			DryRun:      &contract.DryRunSpec{PreviewKind: contract.DryRunPreviewRequest},
			Parameters: []contract.ParamDecl{
				{Name: "preview-token", Property: "previewToken", Required: contextBoolPtr(true), Description: "import-preview 返回的预览令牌"},
				{Name: "file", Property: "importFile", Description: "与预检一致的本地 CSV 或 XLSX 文件路径（与 --csv 互斥）"},
				{Name: "csv", Property: "csvText", Description: "与预检一致的内联 UTF-8 CSV 文本（与 --file 互斥）"},
				{Name: "request-id", Property: "requestId", Description: "幂等请求标识（1～128 字符，省略时自动生成）"},
			},
			Selection: contract.SelectionSpec{
				AgentSummary: title,
				UseWhen:      []string{"在 import-preview 返回 valid=true 并经用户确认后，正式提交批量术语导入"},
				AvoidWhen:    []string{"尚未预检文件时先执行 ec term import-preview"},
				Examples:     []string{example},
			},
			Result: contextResultSpec([]contract.ResultOutcome{contract.ResultOutcomeSuccess, contract.ResultOutcomeFailure}, map[string]any{
				"created":         contextLearningField("integer", "本次新增术语条数"),
				"updated":         contextLearningField("integer", "本次更新术语条数"),
				"unchanged":       contextLearningField("integer", "内容无变化跳过条数"),
				"readbackCommand": contextLearningField("string", "回读术语列表核验的命令"),
				"traceId":         contextLearningField("string", "服务端跟踪标识"),
			}),
		},
		Validate: func(cmd *cobra.Command, _ []string) error {
			if err := contextValidateTermImportPayload(cmd); err != nil {
				return err
			}
			return contextValidateTermRequestID(cmd)
		},
		ResultInvoke: func(c *corecmd.Ctx, args map[string]any) (output.CommandResult, error) {
			if err := contextAttachTermImportPayload(args); err != nil {
				return nil, err
			}
			if err := contextEnsureTermRequestID(runtime, args); err != nil {
				return nil, err
			}
			receipt, dry, err := runtime.invokeContextTerm(c, contextTermImportConfirmTool, args)
			if err != nil {
				return nil, err
			}
			if dry {
				return output.Success(receipt, output.WithDryRun()), nil
			}
			receipt["readbackCommand"] = "dws ec term ls --format json"
			return output.Success(receipt), nil
		},
	})
}

func newContextTermExportCommand(runtime *contextRuntime) *cobra.Command {
	const path = "ec term export"
	title := "导出企业术语批量导入模板或全量 CSV"
	example := "dws ec term export --mode TEMPLATE --format json"
	return newContextLeaf(corecmd.Spec{
		Use:     "export",
		Short:   title,
		Long:    "导出企业术语批量导入模板（--mode TEMPLATE，返回含表头与填写说明的 csvText 及 xlsxBase64，无分页）或分页导出全量企业术语（--mode ALL，每页最多 100 条，可用 --cursor 续页；首屏 csvText 含服务端原始表头，续页按相同列序返回数据行且可能不含重复表头，跨页拼接以首屏表头为准，不改服务端列序）。仅 --mode ALL 时允许传入 --cursor。",
		Example: "  " + example + "\n  dws ec term export --mode ALL --format json",
		Flags: []corecmd.FlagSpec{
			contextRequiredFlag("mode", "mode", "导出模式：TEMPLATE（批量导入模板）或 ALL（全量企业术语 CSV）"),
			{Name: "cursor", Bind: "cursor", OmitEmpty: true, Usage: "续页游标（仅 --mode ALL 时可用）"},
		},
		Safety:        contextReadSafety(),
		OutputRollout: output.RolloutUnifiedActive,
		Contract: corecmd.ContractDecl{
			Identity:    contract.ToolIdentitySpec{ProductID: "ec", Name: "term_export", CanonicalPath: "ec.term_export", CLIPath: path, PrimaryCLIPath: path},
			Description: title + "（仅 --mode ALL 支持游标分页；--mode TEMPLATE 无分页且不可传 --cursor）",
			Interface:   contextCompositeInterface("通过 10780 调用 " + contextTermExportTool + "，导出模板（不分页）或分页导出全量 CSV（仅 mode=ALL）"),
			DryRun:      &contract.DryRunSpec{PreviewKind: contract.DryRunPreviewRequest},
			Pagination:  &contract.PaginationSpec{Kind: contract.PaginationKindCursor, CursorParameter: "cursor", MetaPath: contract.PaginationMetaPath, EndpointExhaustedPath: contract.PaginationExhaustedPath, NextTokenPath: contract.PaginationNextTokenPath},
			Parameters: []contract.ParamDecl{
				{Name: "mode", Property: "mode", Required: contextBoolPtr(true), Description: "导出模式：TEMPLATE（无分页）或 ALL（支持 --cursor 分页）"},
				{Name: "cursor", Property: "cursor", Description: "仅 mode=ALL 时的续页游标（mode=TEMPLATE 不可传入）"},
			},
			Selection: contract.SelectionSpec{
				AgentSummary: title + "（仅 ALL 模式分页）",
				UseWhen:      []string{"获取企业术语批量导入标准模板（--mode TEMPLATE，单次返回无分页），或分页导出当前企业全部术语 CSV（--mode ALL，按 meta.pagination 续页）"},
				AvoidWhen:    []string{"按关键词或空间分页查看结构化术语列表使用 ec term ls"},
				Examples:     []string{example},
			},
			Result: contextResultSpec([]contract.ResultOutcome{contract.ResultOutcomeSuccess, contract.ResultOutcomeFailure}, map[string]any{
				"fileName":   contextLearningField("string", "建议导出文件名"),
				"csvText":    contextLearningField("string", "UTF-8 CSV 文本内容"),
				"xlsxBase64": contextLearningField("string", "mode=TEMPLATE 时附带的 XLSX 模板 Base64"),
				"nextCursor": contextLearningField("string", "仅 mode=ALL 时下一页游标，空表示已取完；mode=TEMPLATE 无分页"),
				"traceId":    contextLearningField("string", "服务端跟踪标识"),
			}),
		},
		Validate: func(cmd *cobra.Command, _ []string) error {
			mode, _ := cmd.Flags().GetString("mode")
			mode = strings.ToUpper(strings.TrimSpace(mode))
			if mode != "TEMPLATE" && mode != "ALL" {
				return apperrors.NewValidation("--mode 仅支持 TEMPLATE 或 ALL", apperrors.WithReason("context_term_input_invalid"))
			}
			cursor, _ := cmd.Flags().GetString("cursor")
			if mode == "TEMPLATE" && cursor != "" {
				return apperrors.NewValidation("--mode TEMPLATE 时不支持传入 --cursor", apperrors.WithReason("context_term_input_invalid"))
			}
			return nil
		},
		ResultInvoke: func(c *corecmd.Ctx, args map[string]any) (output.CommandResult, error) {
			mode := strings.ToUpper(stringMapValue(args, "mode"))
			args["mode"] = mode
			receipt, dry, err := runtime.invokeContextTerm(c, contextTermExportTool, args)
			if err != nil {
				return nil, err
			}
			if dry {
				return output.Success(receipt, output.WithDryRun()), nil
			}
			if mode == "ALL" {
				reqCursor, _ := args["cursor"].(string)
				nextCursor, err := contextTermOptionalCursor(receipt, contextTermExportTool, reqCursor)
				if err != nil {
					return nil, err
				}
				return output.Success(receipt, output.WithMeta(&output.Meta{
					Pagination: &output.Pagination{
						EndpointExhausted: nextCursor == "",
						NextToken:         nextCursor,
						Pages:             1,
					},
				})), nil
			}
			delete(receipt, "nextCursor")
			return output.Success(receipt), nil
		},
	})
}

func contextTermOptionalCursor(receipt map[string]any, tool, reqCursor string) (string, error) {
	raw, exists := receipt["nextCursor"]
	if !exists || raw == nil {
		return "", nil
	}
	cursor, ok := raw.(string)
	if !ok || (cursor != "" && strings.TrimSpace(cursor) == "") {
		return "", apperrors.NewAPI("企业术语分页回执的 nextCursor 格式无效",
			apperrors.WithReason("pagination_inconsistent"),
			apperrors.WithHint("保留原始响应并停止翻页；不要把当前页当作完整结果。"),
			apperrors.WithDetails(map[string]any{"mcp_tool": tool, "nextCursor": raw}),
			apperrors.WithTraceID(contextBusinessTraceID(receipt)))
	}
	if cursor != "" && reqCursor != "" && cursor == reqCursor {
		return "", apperrors.NewAPI("企业术语分页回执的 nextCursor 未前进",
			apperrors.WithReason("pagination_inconsistent"),
			apperrors.WithHint("保留原始响应并停止翻页；不要把当前页当作完整结果。"),
			apperrors.WithDetails(map[string]any{"mcp_tool": tool, "requestCursor": reqCursor, "nextCursor": cursor}),
			apperrors.WithTraceID(contextBusinessTraceID(receipt)))
	}
	return cursor, nil
}
