// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package app

import (
	"fmt"
	"io"
	"maps"
	"strings"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
)

func contextEvidenceLine(item map[string]any) string {
	review, _ := item["evidenceReview"].(map[string]any)
	version := map[string]string{
		"latest_published": "回读时当前已发布版本", "continuation": "服务端校验续读版本",
		"provided": "版本见回执", "unknown": "版本未提供",
	}[stringMapValue(review, "versionBasis")]
	scope := map[string]string{"full": "全文", "fragment": "片段，范围未确认", "truncated": "已截断", "snippet": "摘要", "candidates": "候选", "more": "尚有下一页", "empty": "无匹配"}[stringMapValue(review, "coverage")]
	evidenceLabel := map[string]string{
		"direct_text": "有原文，结论待核对",
		"candidates":  "已有候选，无直接原句，无法确认",
		"no_match":    "未命中，无直接原句，无法确认",
		"uncovered":   "未覆盖，无直接原句，无法确认",
	}[stringMapValue(review, "evidenceState")]
	if evidenceLabel == "" {
		if review["directText"] == true {
			evidenceLabel = "有原文，结论待核对"
		} else {
			evidenceLabel = "无直接原句，无法确认"
		}
	}
	coverageLabel := map[string]string{
		"complete":  "覆盖完成",
		"partial":   "部分覆盖",
		"truncated": "范围截断",
		"fragment":  "片段范围未确认",
		"uncovered": "未覆盖",
	}[stringMapValue(review, "coverageState")]
	if coverageLabel != "" {
		return fmt.Sprintf("%s · %s · %s · %s · %s\n   下一步 %s\n", review["label"], scope, coverageLabel, version, evidenceLabel, review["nextStep"])
	}
	return fmt.Sprintf("%s · %s · %s · %s\n   下一步 %s\n", review["label"], scope, version, evidenceLabel, review["nextStep"])
}

func renderContextEvidenceTable(w io.Writer, data any) error {
	payload := maps.Clone(data.(map[string]any))
	if _, err := io.WriteString(w, contextEvidenceLine(payload)); err != nil {
		return err
	}
	if matchInfo, ok := payload["match"].(map[string]any); ok {
		return renderContextReadMatchTable(w, payload, matchInfo)
	}
	delete(payload, "evidenceReview")
	return output.Write(w, output.FormatTable, payload)
}

func renderContextReadMatchTable(w io.Writer, payload, matchInfo map[string]any) error {
	var body strings.Builder
	scopeText := "已读范围（未读完）"
	if matchInfo["scopeComplete"] == true {
		scopeText = "全文"
	}
	fmt.Fprintf(&body, "字面定位 %q · 命中 %v 处 · 范围 %s\n",
		output.SanitizeForTerminal(stringMapValue(matchInfo, "query")),
		matchInfo["totalMatchLines"],
		scopeText,
	)
	if title := output.SanitizeForTerminal(stringMapValue(payload, "title")); title != "" {
		fmt.Fprintf(&body, "标题 %s\n", title)
	}
	if kind := output.SanitizeForTerminal(stringMapValue(payload, "kind")); kind != "" {
		fmt.Fprintf(&body, "来源 %s\n", kind)
	}
	matches, _ := payload["matches"].([]any)
	integrityLabels := map[string]string{
		"complete_line":        "整行",
		"leading_fragment":     "跨段残片(段首截断)",
		"trailing_fragment":    "跨段残片(段尾截断)",
		"cross_chunk_fragment": "跨段残片",
	}
	for i, raw := range matches {
		m, _ := raw.(map[string]any)
		label := firstNonEmpty(integrityLabels[stringMapValue(m, "lineIntegrity")], stringMapValue(m, "lineIntegrity"))
		lineDesc := fmt.Sprintf("L%v", m["line"])
		if endLine, ok := m["endLine"]; ok && endLine != nil {
			lineDesc = fmt.Sprintf("L%v-L%v", m["line"], endLine)
		}
		fmt.Fprintf(&body, "\n[%d] %s (%s)\n", i+1, lineDesc, label)
		display := stringMapValue(m, "excerpt")
		if display == "" {
			display = stringMapValue(m, "text")
		}
		body.WriteString(output.SanitizeForTerminal(display))
		body.WriteByte('\n')
	}
	if next := stringMapValue(payload, "nextReadRef"); next != "" {
		fmt.Fprintf(&body, "\n续读 nextReadRef=%s\n", output.SanitizeForTerminal(next))
	}
	_, err := io.WriteString(w, body.String())
	return err
}
