// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package helpers

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/spf13/cobra"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/i18n"
)

// 内嵌电子表格在 JSONML 中是 cardType=hetu 且插件类型为 zongheng 的 card 块，
// workbookId 即独立 axls 工作簿节点 nodeId，可直接作为 sheet 命令 --node 入参。
// 白板（draw）、附件（attachment）等插件同样以 hetu card 承载，必须按插件类型
// 区分，不能只认 cardType。服务端 element 格式把这类块降级为
// blockType=unknown/rawType=card，读侧识别在 CLI 完成。
const (
	embeddedSheetCardType   = "hetu"
	embeddedSheetPluginType = "application/x-alidocs-plugin-zongheng"
)

type embeddedSheetCard struct {
	blockID    string
	workbookID string
	sheetID    string
}

// parseEmbeddedSheetCard 从单个 JSONML 块条目提取内嵌表格寻址信息。
// 非 card、非 hetu、非 zongheng 插件、无 blockId 的条目返回 false；zongheng
// 但 workbookId 为空时仍返回 true（workbookID 为空），由调用方决定错误契约。
func parseEmbeddedSheetCard(entry map[string]any) (embeddedSheetCard, bool) {
	blockID, _ := entry["blockId"].(string)
	raw, _ := entry["jsonml"].(string)
	if blockID == "" || raw == "" {
		return embeddedSheetCard{}, false
	}
	var node []any
	if err := json.Unmarshal([]byte(raw), &node); err != nil {
		return embeddedSheetCard{}, false
	}
	if len(node) < 2 {
		return embeddedSheetCard{}, false
	}
	tag, _ := node[0].(string)
	attrs, _ := node[1].(map[string]any)
	if tag != "card" || attrs == nil {
		return embeddedSheetCard{}, false
	}
	cardType, _ := attrs["cardType"].(string)
	if cardType != embeddedSheetCardType {
		return embeddedSheetCard{}, false
	}
	metadata, _ := attrs["metadata"].(map[string]any)
	pluginType, _ := metadata["type"].(string)
	if pluginType != embeddedSheetPluginType {
		return embeddedSheetCard{}, false
	}
	workbookID, _ := attrs["workbookId"].(string)
	sheetID, _ := attrs["sheetId"].(string)
	return embeddedSheetCard{blockID: blockID, workbookID: workbookID, sheetID: sheetID}, true
}

func parseEmbeddedSheetCards(blocks []any) []embeddedSheetCard {
	cards := make([]embeddedSheetCard, 0, len(blocks))
	for _, block := range blocks {
		entry, _ := block.(map[string]any)
		if entry == nil {
			continue
		}
		if card, ok := parseEmbeddedSheetCard(entry); ok {
			cards = append(cards, card)
		}
	}
	return cards
}

// elementPayloadHasUnknownCard 判断 element 格式块列表是否含被降级的 card 块。
func elementPayloadHasUnknownCard(payload map[string]any) bool {
	blocks, _ := payload["blocks"].([]any)
	for _, block := range blocks {
		entry, _ := block.(map[string]any)
		if entry == nil || entry["blockType"] != "unknown" {
			continue
		}
		element, _ := entry["element"].(map[string]any)
		unknown, _ := element["unknown"].(map[string]any)
		if unknown["rawType"] == "card" {
			return true
		}
	}
	return false
}

// enrichElementPayloadWithSheetCards 将内嵌表格 card 块识别为 blockType=sheet 并
// 给出 workbookId 定位标识；blockId/index 保持服务端原值。非表格插件 card 与缺
// workbookId 的 card 保持原 unknown 输出。返回是否发生识别。
func enrichElementPayloadWithSheetCards(payload map[string]any, cards []embeddedSheetCard) bool {
	byBlockID := make(map[string]embeddedSheetCard, len(cards))
	for _, card := range cards {
		if card.workbookID != "" {
			byBlockID[card.blockID] = card
		}
	}
	if len(byBlockID) == 0 {
		return false
	}
	changed := false
	blocks, _ := payload["blocks"].([]any)
	for _, block := range blocks {
		entry, _ := block.(map[string]any)
		if entry == nil || entry["blockType"] != "unknown" {
			continue
		}
		element, _ := entry["element"].(map[string]any)
		if element == nil {
			continue
		}
		unknown, _ := element["unknown"].(map[string]any)
		if unknown["rawType"] != "card" {
			continue
		}
		blockID, _ := element["id"].(string)
		card, ok := byBlockID[blockID]
		if !ok {
			continue
		}
		entry["blockType"] = "sheet"
		element["blockType"] = "sheet"
		element["sheet"] = map[string]any{
			"workbookId": card.workbookID,
			"sheetId":    card.sheetID,
		}
		delete(element, "unknown")
		changed = true
	}
	return changed
}

// fetchDocJsonMLBlocksRange 按 element 请求相同的位置范围取 jsonml 块列表，
// 用于 card 块识别；不继承 blockType 过滤（jsonml 与 element 类型口径不同）。
func fetchDocJsonMLBlocksRange(ctx context.Context, nodeID string, toolArgs map[string]any) ([]any, error) {
	args := map[string]any{"nodeId": nodeID, "format": "jsonml"}
	for _, key := range []string{"startIndex", "endIndex", "blockId"} {
		if v, ok := toolArgs[key]; ok {
			args[key] = v
		}
	}
	text, err := callMCPToolReturnTextOnServer(ctx, "doc", "list_document_blocks", args)
	if err != nil {
		return nil, err
	}
	var payload map[string]any
	if err := json.Unmarshal([]byte(text), &payload); err != nil {
		return nil, fmt.Errorf("%s: %w", i18n.T("解析 list_document_blocks jsonml 响应失败"), err)
	}
	payload = nestedDocMap(payload)
	blocks, ok := payload["blocks"].([]any)
	if !ok {
		return nil, fmt.Errorf("%s", i18n.T("list_document_blocks jsonml 响应缺少 blocks 数组"))
	}
	return blocks, nil
}

// runDocBlockListWithSheetIdentify 是 doc block list 的执行入口：jsonml 格式与
// DryRun 保持原透传；element 格式出现 unknown/card 块时追加一次 jsonml 调用
// 识别内嵌表格。jsonml 补充失败保留原输出并警告，不整体失败。
func runDocBlockListWithSheetIdentify(cmd *cobra.Command, toolArgs map[string]any) error {
	contentFormat, _ := cmd.Flags().GetString("content-format")
	if contentFormat == "jsonml" || deps.Caller.DryRun() {
		return callMCPTool("list_document_blocks", toolArgs)
	}
	ctx := cmd.Context()
	if ctx == nil {
		ctx = context.Background()
	}
	nodeID, _ := toolArgs["nodeId"].(string)
	text, err := callMCPToolReturnTextOnServer(ctx, "doc", "list_document_blocks", toolArgs)
	if err != nil {
		return err
	}
	var root map[string]any
	if err := json.Unmarshal([]byte(text), &root); err != nil {
		return renderLegacyMCPText("list_document_blocks", text, false)
	}
	payload := nestedDocMap(root)
	if !elementPayloadHasUnknownCard(payload) {
		return renderLegacyMCPText("list_document_blocks", text, false)
	}
	blocks, err := fetchDocJsonMLBlocksRange(ctx, nodeID, toolArgs)
	if err != nil {
		deps.Out.PrintWarning(i18n.Tf("内嵌表格识别补充查询失败，保留原始 unknown 块输出: %v", err))
		return renderLegacyMCPText("list_document_blocks", text, false)
	}
	if !enrichElementPayloadWithSheetCards(payload, parseEmbeddedSheetCards(blocks)) {
		return renderLegacyMCPText("list_document_blocks", text, false)
	}
	enriched, err := json.Marshal(root)
	if err != nil {
		return renderLegacyMCPText("list_document_blocks", text, false)
	}
	return renderLegacyMCPText("list_document_blocks", string(enriched), false)
}
