// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package helpers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd/contract"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/i18n"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
)

// selectEmbeddedSheetCard 按冻结错误契约定位目标内嵌表格块：
// 无表格块 SHEET_NOT_FOUND；多块未指定 INPUT_MISSING_PARAM（列候选）；
// 指定块不存在 RESOURCE_NOT_FOUND；指定块非表格 INPUT_INVALID_PARAM；
// 表格卡片缺 workbookId EMBEDDED_SHEET_NOT_ADDRESSABLE。
func selectEmbeddedSheetCard(blocks []any, cards []embeddedSheetCard, blockID string) (embeddedSheetCard, error) {
	if blockID != "" {
		found := false
		for _, block := range blocks {
			entry, _ := block.(map[string]any)
			if entry != nil && entry["blockId"] == blockID {
				found = true
				break
			}
		}
		if !found {
			return embeddedSheetCard{}, &CLIError{
				Code:       CodeResourceNotFound,
				Message:    i18n.Tf("块 %s 在文档中不存在", blockID),
				Suggestion: "先用 dws doc block list --node <DOC> --format json 确认 blockId",
			}
		}
		for _, card := range cards {
			if card.blockID == blockID {
				if card.workbookID == "" {
					return embeddedSheetCard{}, embeddedSheetNotAddressableError(blockID)
				}
				return card, nil
			}
		}
		return embeddedSheetCard{}, &CLIError{
			Code:       CodeInvalidParam,
			Message:    i18n.Tf("块 %s 不是内嵌电子表格卡片", blockID),
			Suggestion: "用 dws doc block list --node <DOC> --format json 查看 blockType=sheet 的块",
		}
	}
	switch len(cards) {
	case 0:
		return embeddedSheetCard{}, &CLIError{
			Code:       CodeSheetNotFound,
			Message:    i18n.T("文档中没有内嵌电子表格块"),
			Suggestion: "先用 dws doc block list --node <DOC> --format json 确认是否存在 blockType=sheet 的块；内嵌表格需先有 axls 工作簿再以 sheet 块插入",
		}
	case 1:
		if cards[0].workbookID == "" {
			return embeddedSheetCard{}, embeddedSheetNotAddressableError(cards[0].blockID)
		}
		return cards[0], nil
	default:
		candidates := make([]map[string]any, 0, len(cards))
		listing := make([]string, 0, len(cards))
		for _, card := range cards {
			candidates = append(candidates, map[string]any{
				"blockId":    card.blockID,
				"workbookId": card.workbookID,
			})
			listing = append(listing, fmt.Sprintf("%s(workbookId=%s)", card.blockID, card.workbookID))
		}
		// 候选同时进入 message 本体与 Details（统一信封 error.details.candidates），
		// 保证人读与机读任一输出形态下调用方都能拿到 blockId 清单。
		return embeddedSheetCard{}, &CLIError{
			Code:       CodeMissingParam,
			Message:    i18n.Tf("文档存在 %d 个内嵌电子表格块，需用 --block-id 指定。候选: %s", len(cards), strings.Join(listing, ", ")),
			Suggestion: "从候选中选择目标 blockId 后重试",
			Details:    map[string]any{"candidates": candidates},
		}
	}
}

func embeddedSheetNotAddressableError(blockID string) error {
	return &CLIError{
		Code:       CodeEmbeddedSheetNotAddressable,
		Message:    i18n.Tf("内嵌表格块 %s 缺少 workbookId，服务端未提供独立寻址标识，暂不支持读取", blockID),
		Suggestion: "可在钉钉文档中打开该表格查看内容；如持续出现请联系服务端排查该内嵌表格的 workbookId 落库",
	}
}

// resolveEmbeddedSheetTarget 在 get_all_sheets 结果中选择工作表，缺省第一个。
// --sheet-id 支持 ID 或名称；range 表名前缀（nameOnly）只按名称解析，避免
// 甲表 ID 恰等于乙表名称时首匹配选错表（服务端前缀契约按表名）。
func resolveEmbeddedSheetTarget(data map[string]any, sheetIDFlag string, nameOnly bool) (sheetID, sheetName string, err error) {
	sheets, _ := data["sheets"].([]any)
	if len(sheets) == 0 {
		return "", "", &CLIError{
			Code:       CodeSheetNotFound,
			Message:    i18n.T("内嵌表格工作簿中未找到任何工作表"),
			Suggestion: "用 dws sheet list --node <workbookId> --format json 核对工作簿状态",
		}
	}
	if sheetIDFlag == "" {
		first, _ := sheets[0].(map[string]any)
		id, _ := first["sheetId"].(string)
		name, _ := first["name"].(string)
		if id == "" {
			return "", "", &CLIError{Code: CodeMCPToolError, Message: i18n.T("工作表列表未返回 sheetId")}
		}
		return id, name, nil
	}
	available := make([]string, 0, len(sheets))
	for _, sheet := range sheets {
		entry, _ := sheet.(map[string]any)
		if entry == nil {
			continue
		}
		id, _ := entry["sheetId"].(string)
		name, _ := entry["name"].(string)
		available = append(available, fmt.Sprintf("%s(%s)", id, name))
		if name == sheetIDFlag || (!nameOnly && id == sheetIDFlag) {
			if id == "" {
				return "", "", &CLIError{Code: CodeMCPToolError, Message: i18n.T("工作表列表未返回 sheetId")}
			}
			return id, name, nil
		}
	}
	return "", "", &CLIError{
		Code:       CodeSheetNotFound,
		Message:    i18n.Tf("工作表 %s 不存在", sheetIDFlag),
		Suggestion: "可用工作表: " + strings.Join(available, ", "),
	}
}

// validateEmbeddedSheetCells 在 MCP 边界校验 cells 二维数组契约：合法回包必须
// 含 cells 数组（空数组合法），每行是数组且每个单元格是对象（与已发布 Result
// 的 data_schema 一致）。null、缺 cells、行或单元格类型错误都是无效回包，
// 不得报成功（对齐 sheet info 对 null 回包的拒绝口径）。
func validateEmbeddedSheetCells(payload map[string]any) error {
	invalid := &CLIError{
		Code:       CodeMCPToolError,
		Message:    i18n.T("get_cell_infos 回包无效：缺少或畸形的 cells 二维数组"),
		Operation:  "sheet/get_cell_infos",
		Suggestion: "请确认 --node 指向当前用户可访问的钉钉文档内嵌表格，稍后重试",
	}
	if payload == nil {
		return invalid
	}
	cells, ok := payload["cells"].([]any)
	if !ok {
		return invalid
	}
	for _, row := range cells {
		rowSlice, ok := row.([]any)
		if !ok {
			return invalid
		}
		for _, cell := range rowSlice {
			if _, ok := cell.(map[string]any); !ok {
				return invalid
			}
		}
	}
	return nil
}

// sensitive_paths 不覆盖错误文本；在此隔离原始业务数据，统一两种 RPC 错误载体的权限语义。
func projectSheetRPCError(err error) error {
	var cliErr *CLIError
	if errors.As(err, &cliErr) {
		if noPermissionServerCodes[cliErr.ServerCode] {
			cliErr.Code = CodeAuthPermission
			cliErr.Suggestion = permissionApplyGuidance
		}
		if cliErr.Code == CodeMCPToolError || cliErr.Code == CodeMCPServerError || cliErr.Code == CodeAuthPermission {
			cliErr.Message = i18n.T("sheet 通道返回业务失败，原始回包不予展示")
		}
		return err
	}
	var apiErr *apperrors.Error
	if !errors.As(err, &apiErr) || apiErr.Category != apperrors.CategoryAPI {
		return err
	}
	if noPermissionServerCodes[apiErr.ServerDiag.ServerErrorCode] {
		// 不把 api 错误链带入权限投影，否则 root 会再次按内层 api 类别覆盖 permission。
		return &CLIError{
			Code:       CodeAuthPermission,
			ServerCode: apiErr.ServerDiag.ServerErrorCode,
			Message:    i18n.T("sheet 通道返回业务失败，原始回包不予展示"),
			Operation:  apiErr.Operation,
			Suggestion: permissionApplyGuidance,
		}
	}
	projected := *apiErr
	projected.Message = i18n.T("sheet 通道返回业务失败，原始回包不予展示")
	projected.Details = nil
	projected.RPCData = nil
	projected.ServerDiag.TechnicalDetail = ""
	return &projected
}

func runDocSheetRead(cmd *cobra.Command, _ []string) error {
	nodeID, err := mustFlagOrFallback(cmd, "node", "url", "id", "node-id", "doc-id", "file-id")
	if err != nil {
		return err
	}
	ctx := cmd.Context()
	if ctx == nil {
		ctx = context.Background()
	}
	blockID, _ := cmd.Flags().GetString("block-id")
	var blocks []any
	if blockID != "" {
		// 已知块直接走服务端按块定位，避免全量分页扫描被后页失败或上限挡住。
		blocks, err = fetchDocJsonMLBlocksRange(ctx, nodeID, map[string]any{"blockId": blockID})
	} else {
		blocks, err = readAllDocBlocksForVerification(ctx, nodeID)
	}
	if err != nil {
		return err
	}
	card, err := selectEmbeddedSheetCard(blocks, parseEmbeddedSheetCards(blocks), blockID)
	if err != nil {
		return err
	}

	sheetsText, err := callMCPToolReturnTextOnServer(ctx, "sheet", "get_all_sheets", map[string]any{"nodeId": card.workbookID})
	if err != nil {
		return projectSheetRPCError(err)
	}
	sheetsData := unwrapSheetResult(sheetsText)
	if sheetsData == nil {
		return &CLIError{Code: CodeMCPToolError, Message: i18n.T("解析工作表列表失败"), Operation: "sheet/get_all_sheets"}
	}
	sheetIDFlag, _ := cmd.Flags().GetString("sheet-id")
	rangeFlag, _ := cmd.Flags().GetString("range")
	// get_cell_infos 契约中 range 的表名前缀优先于 sheetId（同 sheet range read），
	// 且前缀按表名解析。本地按同一口径解析出真实目标，保证回显与实际读取一致。
	nameOnly := false
	if i := strings.Index(rangeFlag, "!"); i >= 0 {
		sheetIDFlag = strings.TrimSpace(rangeFlag[:i])
		nameOnly = true
	}
	sheetID, sheetName, err := resolveEmbeddedSheetTarget(sheetsData, sheetIDFlag, nameOnly)
	if err != nil {
		return err
	}

	cellArgs := map[string]any{"nodeId": card.workbookID, "sheetId": sheetID}
	if rangeFlag != "" {
		cellArgs["range"] = rangeFlag
	}
	if v, _ := cmd.Flags().GetString("value-render-option"); v != "" {
		cellArgs["valueRenderOption"] = v
	}
	cellsText, err := callMCPToolReturnTextOnServer(ctx, "sheet", "get_cell_infos", cellArgs)
	if err != nil {
		return projectSheetRPCError(err)
	}
	var cellsPayload map[string]any
	if err := json.Unmarshal([]byte(cellsText), &cellsPayload); err != nil {
		return &CLIError{Code: CodeMCPToolError, Message: i18n.T("解析单元格数据失败"), Operation: "sheet/get_cell_infos"}
	}
	cellsPayload = nestedDocMap(cellsPayload)
	// 解包后的业务判错：嵌套 result 的 success:false / errorCode 不得因同层
	// 带合法 cells 而被报成成功（对齐 ClassifyMCPResponseText 的业务错误口径）。
	// 错误文案受控：原始回包可能带单元格数据，sensitive_paths 只覆盖 data，
	// 不得进入 error.message；权限业务码收敛为 AUTH_PERMISSION_DENIED。
	if isBusinessError(cellsPayload) {
		code := CodeMCPToolError
		suggestion := suggestForBusinessError(cellsPayload)
		if isNoPermissionError(cellsPayload) {
			code = CodeAuthPermission
			suggestion = permissionApplyGuidance
		}
		return &CLIError{
			Code:       code,
			Message:    i18n.T("get_cell_infos 返回业务失败"),
			Suggestion: suggestion,
			ServerCode: businessErrorCode(cellsPayload),
			Operation:  "sheet/get_cell_infos",
		}
	}
	if err := validateEmbeddedSheetCells(cellsPayload); err != nil {
		return err
	}

	out := map[string]any{
		"nodeId":     nodeID,
		"blockId":    card.blockID,
		"workbookId": card.workbookID,
		"sheetId":    sheetID,
		"sheetName":  sheetName,
	}
	for _, key := range []string{"cells", "rowIndices", "colIndices", "hasMore", "returnedRange", "resolvedRange", "truncationReasons"} {
		if v, ok := cellsPayload[key]; ok {
			out[key] = v
		}
	}
	return output.StoreResult(cmd.Context(), output.Success(out))
}

func docSheetReadResultSpec() *contract.ResultSpec {
	return &contract.ResultSpec{
		Outcomes: []contract.ResultOutcome{contract.ResultOutcomeSuccess, contract.ResultOutcomeFailure},
		DataSchema: json.RawMessage(`{
			"type":"object",
			"description":"内嵌表格单元格读取结果与实际读取目标回显",
			"properties":{
				"nodeId":{"type":"string","description":"宿主文档 nodeId"},
				"blockId":{"type":"string","description":"内嵌表格块 UUID"},
				"workbookId":{"type":"string","description":"内嵌表格对应的独立 axls 工作簿 nodeId"},
				"sheetId":{"type":"string","description":"实际读取的工作表 ID（range 表名前缀优先于 --sheet-id）"},
				"sheetName":{"type":"string","description":"实际读取的工作表名称"},
				"cells":{"type":"array","description":"单元格二维数组，按行组织；空工作表为空数组","items":{"type":"array","description":"一行单元格","items":{"type":"object","description":"单个单元格","properties":{"value":{"description":"单元格值，取值口径由 --value-render-option 决定"}},"additionalProperties":true}}},
				"rowIndices":{"type":"array","description":"返回数据对应的行号","items":{"type":"integer","description":"行号"}},
				"colIndices":{"type":"array","description":"返回数据对应的列字母","items":{"type":"string","description":"列字母"}},
				"hasMore":{"type":"boolean","description":"目标范围是否还有未返回数据；true 表示部分成功，需按 returnedRange 续读"},
				"returnedRange":{"type":"string","description":"本次实际完整返回的 A1 范围"},
				"resolvedRange":{"type":"string","description":"未传 --range 时底层解析出的完整目标范围"},
				"truncationReasons":{"type":"array","description":"部分返回原因（如 max_cells）","items":{"type":"string","description":"截断原因"}}
			},
			"required":["nodeId","blockId","workbookId","sheetId","sheetName","cells"],
			"additionalProperties":false
		}`),
		SensitivePaths: []string{"cells"},
	}
}

func newDocSheetCommand() *cobra.Command {
	root := newGroupCommand(&cobra.Command{
		Use:   "sheet",
		Short: i18n.T("文档内嵌电子表格"),
		Long:  i18n.T(`读取钉钉文档内嵌电子表格（sheet 块）的单元格数据。内嵌表格以 cardType=hetu 且插件类型为 zongheng 的 card 块承载，workbookId 即独立 axls 工作簿节点；白板、附件等其他 hetu 卡片不识别为表格。`),
		RunE:  groupRunE,
	})

	readCmd := &cobra.Command{
		Use:   "read",
		Short: i18n.T("读取内嵌表格单元格数据"),
		Long: i18n.T(`读取文档内嵌电子表格的单元格数据（含表头与数据行）。

经 JSONML 块列表定位内嵌表格块（cardType=hetu 且插件类型为 zongheng；白板、
附件等其他 hetu 卡片不识别为表格），提取 workbookId（独立 axls 工作簿
nodeId），再走 sheet 通道 get_all_sheets + get_cell_infos 读取。

文档存在多个内嵌表格块时必须用 --block-id 指定（已知块走服务端按块定位）；
缺省读第一个工作表的全部非空数据。--range 支持 表名!A1:B2 前缀，前缀优先于
--sheet-id，回显的 sheetId/sheetName 为实际读取目标。取值口径与
dws sheet range read 一致：formatted_value（默认）/ raw_value / formula。
合并单元格结构不随本命令返回，可用
dws sheet info --node <workbookId> --sheet-id <SHEET> 查看 mergedRanges。

错误契约：文档无内嵌表格→SHEET_NOT_FOUND；多块未指定→INPUT_MISSING_PARAM
（message 列候选 blockId/workbookId）；块不存在→RESOURCE_NOT_FOUND；块非内嵌表格→
INPUT_INVALID_PARAM；缺 workbookId→EMBEDDED_SHEET_NOT_ADDRESSABLE；回包缺
cells 二维数组→MCP_TOOL_ERROR。`),
		Example: `  dws doc sheet read --node DOC_ID --format json
  dws doc sheet read --node DOC_ID --block-id BLOCK_ID --format json
  dws doc sheet read --node DOC_ID --sheet-id SHEET_ID --range A1:C10 --format json
  dws doc sheet read --node DOC_ID --value-render-option raw_value --format json`,
		RunE: runDocSheetRead,
	}
	readCmd.Flags().String("node", "", i18n.T("宿主文档 ID 或 URL (必填)"))
	readCmd.Flags().String("block-id", "", i18n.T("内嵌表格块 UUID（文档存在多个 sheet 块时必填）"))
	readCmd.Flags().String("sheet-id", "", i18n.T("工作表 ID 或名称（缺省第一个工作表）"))
	readCmd.Flags().String("range", "", i18n.T("A1 记法范围，支持 表名!A1:B2 前缀（前缀优先于 --sheet-id；缺省读整个工作表全部非空数据）"))
	readCmd.Flags().String("value-render-option", "", i18n.T("取值模式: formatted_value(默认) / raw_value / formula"))
	for _, name := range []string{"url", "id", "node-id", "doc-id", "file-id"} {
		readCmd.Flags().String(name, "", i18n.T("--node 的兼容别名"))
		_ = readCmd.Flags().MarkHidden(name)
	}

	DeclareLeafMetadata(readCmd, LeafSpec{
		OutputRollout: output.RolloutUnifiedActive,
		Safety: contract.SafetySpec{
			Effect: "read", Risk: "low",
			Confirmation: "not_required", Idempotency: "idempotent",
		},
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "doc",
				Name:           "embedded_sheet_read",
				CanonicalPath:  "doc.embedded_sheet_read",
				CLIPath:        "doc sheet read",
				PrimaryCLIPath: "doc sheet read",
			},
			Description: "读取文档内嵌电子表格（sheet 块）的单元格数据",
			Result:      docSheetReadResultSpec(),
			Interface: &contract.InterfaceSpec{
				Mode:         "composite",
				Availability: "available",
				Reason:       "CLI orchestrates doc/list_document_blocks (jsonml) to resolve the embedded sheet card workbookId, then sheet/get_all_sheets and sheet/get_cell_infos; no single remote tool provides this contract.",
			},
			Selection: contract.SelectionSpec{
				AgentSummary: "读取文档内嵌电子表格的单元格数据（含表头与数据行）",
				UseWhen:      []string{"文档里内嵌了表格（sheet 块），要读回单元格内容或校验写入结果时"},
				AvoidWhen: []string{
					"独立在线表格（axls 节点）直接用 dws sheet range read",
					"只要块结构用 doc block list",
				},
				Examples: []string{
					"dws doc sheet read --node <DOC_ID> --format json",
					"dws doc sheet read --node <DOC_ID> --block-id <BLOCK_ID> --range A1:C10 --format json",
				},
			},
			Parameters: []contract.ParamDecl{
				{Name: "node", Property: "nodeId"},
				{Name: "block-id", Property: "blockId"},
				{Name: "sheet-id", Property: "sheetId"},
				{Name: "range", Property: "range"},
				{Name: "value-render-option", Property: "valueRenderOption"},
			},
		},
	})

	root.AddCommand(readCmd)
	return root
}
