// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package app

import (
	"strings"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/spf13/cobra"
)

// Keep the published CLI contract for existing scripts. Semantic search cannot
// substitute for filename lookup or an exhaustive literal match.
func mountContextLegacyRetrieval(root *cobra.Command, runtime *contextRuntime, scope, source, cursor corecmd.FlagSpec) {
	title := corecmd.FlagSpec{Name: "query", Bind: "query", Usage: "标题、文件名或 Wiki 路径关键词，省略时浏览目录", OmitEmpty: true}
	prefix := corecmd.FlagSpec{Name: "path-prefix", Bind: "pathPrefix", Usage: "Wiki 相对目录前缀，最多 1024 UTF-8 字节", OmitEmpty: true}
	limit := corecmd.FlagSpec{Name: "limit", Bind: "limit", Kind: corecmd.KindInt, Default: "20", Usage: "本页条数（1–100）"}
	const findHint = "请用 dws ec tree --context-set <空间UUID> 浏览 Wiki，或用 dws ec search --query <问题> 检索内容。"
	const grepHint = "请先用 dws ec search --query <问题> 获取引用，再用 dws ec read --read-ref <引用> --match <原句> 核对原文。"
	find := newContextRetrievalCommand(runtime, "find", "find", "find",
		"按标题或路径定位知识对象（已弃用，查内容用 ec search，浏览 Wiki 用 ec tree）",
		"仅兼容仍提供 find 的环境按标题或路径定位知识对象时（已弃用，新流程改用 ec tree / ec search）",
		"仅兼容仍提供 find 的服务，需要 --context-set。"+findHint,
		[]string{"dws ec find --context-set <空间ID> --query '验收说明'"},
		[]corecmd.FlagSpec{scope, source, title, prefix, limit, cursor}, "items", true)
	grep := newContextRetrievalCommand(runtime, "grep", "grep", "grep",
		"按字面匹配正文（已弃用，先 ec search，再 ec read --match）",
		"仅兼容仍提供 grep 的环境按字面匹配正文时（已弃用，新流程改用 ec search + ec read --match）",
		"仅兼容仍提供 grep 的服务，需要 --context-set 或 --read-ref。"+grepHint,
		[]string{"dws ec grep --context-set <空间ID> --pattern EC_TIMEOUT"},
		[]corecmd.FlagSpec{scope, source, prefix, limit, cursor,
			{Name: "pattern", Bind: "pattern", Required: true, MarkRequired: true, Usage: "字面匹配文本，保留原始空格"},
			{Name: "read-ref", Bind: "readRefs", Kind: corecmd.KindStringSlice, Usage: "真实回读引用，可重复，最多 64 条，与 --path-prefix 互斥"},
		}, "matches", true)
	root.AddCommand(find, grep)
}

func contextValidateLegacyRetrieval(tool string, request map[string]any, scope []string) error {
	if len(scope) > 10 {
		return apperrors.NewValidation("--context-set 最多支持 10 个不同空间")
	}
	if prefix := stringMapValue(request, "pathPrefix"); prefix != "" && !contextValidRetrievalPrefix(prefix) {
		return apperrors.NewValidation("--path-prefix 必须为最多 1024 UTF-8 字节的 Wiki 相对目录（仅 wiki/ 下目录段允许 :: 命名空间，路径中不能含空段、.、..、反斜线、单冒号或控制字符）")
	}

	switch tool {
	case "find":
		if len(scope) == 0 {
			return apperrors.NewValidation("ec find 需要 --context-set。自然语言检索使用 ec search")
		}
	case "grep":
		refs, _ := request["readRefs"].([]string)
		if len(refs) == 0 {
			delete(request, "readRefs")
			if len(scope) == 0 {
				return apperrors.NewValidation("ec grep 需要 --context-set 或 --read-ref")
			}
		} else {
			if stringMapValue(request, "pathPrefix") != "" {
				return apperrors.NewValidation("--read-ref 与 --path-prefix 互斥")
			}
			if len(refs) > 64 {
				return apperrors.NewValidation("--read-ref 最多支持 64 条引用")
			}
			total := 0
			for _, ref := range refs {
				total += len(ref)
				if strings.TrimSpace(ref) == "" || !utf8.ValidString(ref) || len(utf16.Encode([]rune(ref))) > 24032 || total > 65536 {
					return apperrors.NewValidation("回读引用每条最多 24032 字符，合计不超过 64 KiB")
				}
			}
		}
	}
	return nil
}

func contextValidRetrievalPrefix(prefix string) bool {
	if len(prefix) > 1024 || !utf8.ValidString(prefix) || strings.TrimSpace(prefix) == "" ||
		strings.HasPrefix(prefix, "/") || strings.Contains(prefix, "\\") || strings.IndexFunc(prefix, unicode.IsControl) >= 0 {
		return false
	}
	trimmed := strings.TrimRight(prefix, "/")
	if strings.Contains(trimmed, ":") && !strings.HasPrefix(trimmed, "wiki/") {
		return false
	}
	for _, segment := range strings.Split(trimmed, "/") {
		if segment == "" || segment == "." || segment == ".." || !contextValidWikiColonSegment(segment) {
			return false
		}
	}
	return true
}
