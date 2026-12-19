// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package app

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"strings"

	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/jsonutil"
)

var contextDocumentNodeID = regexp.MustCompile(`^[A-Za-z0-9_-]{16,128}$`)

// The verified Context source contract accepts a DingTalk adoc dentryUuid.
// Only the documented node URL is supported; each ID is checked against the
// document service before it is sent to Context.
func (r *contextRuntime) documentSources(ctx context.Context, links []string) ([]any, error) {
	if len(links) == 0 {
		return nil, apperrors.NewValidation("至少提供一个 --source 钉钉文档链接")
	}
	if len(links) > 100 {
		return nil, apperrors.NewValidation("--source 一次最多提供 100 个钉钉文档链接", apperrors.WithReason("context_source_limit"))
	}
	if r.caller == nil {
		return nil, apperrors.NewAPI("文档读取器不可用", apperrors.WithReason("context_document_lookup_unavailable"))
	}
	sources := make([]any, 0, len(links))
	seen := make(map[string]bool, len(links))
	for index, link := range links {
		nodeID, err := contextDocumentID(link)
		if err != nil {
			return nil, fmt.Errorf("第 %d 个来源: %w", index+1, err)
		}
		if seen[nodeID] {
			return nil, apperrors.NewValidation("--source 包含重复文档链接", apperrors.WithReason("context_duplicate_source"))
		}
		seen[nodeID] = true
		info, err := r.caller.CallTool(ctx, docProductID, docGetDocumentInfoTool, map[string]any{"nodeId": nodeID})
		if err != nil {
			return nil, fmt.Errorf("读取第 %d 个钉钉文档信息: %w", index+1, err)
		}
		if info == nil || len(info.Content) == 0 {
			return nil, apperrors.NewAPI("文档信息为空，无法确认来源类型", apperrors.WithReason("context_document_info_missing"))
		}
		var document map[string]any
		for _, block := range info.Content {
			if block.Type != "text" || strings.TrimSpace(block.Text) == "" {
				continue
			}
			if err := jsonutil.RejectDuplicateObjectKeys([]byte(block.Text)); err != nil || json.Unmarshal([]byte(block.Text), &document) != nil {
				return nil, apperrors.NewAPI("文档信息不是可信 JSON", apperrors.WithReason("context_document_info_invalid"))
			}
			break
		}
		if document == nil || document["success"] == false {
			return nil, apperrors.NewAPI("无法验证文档链接的访问权限或类型", apperrors.WithReason("context_document_info_failed"))
		}
		if nested, ok := document["result"].(map[string]any); ok {
			document = nested
		} else if nested, ok := document["data"].(map[string]any); ok {
			document = nested
		}
		if stringMapValue(document, "nodeId") != nodeID ||
			!strings.EqualFold(stringMapValue(document, "nodeType"), "file") ||
			!strings.EqualFold(stringMapValue(document, "extension"), "adoc") ||
			!strings.EqualFold(stringMapValue(document, "contentType"), "ALIDOC") {
			return nil, apperrors.NewValidation("--source 仅支持已验证、可访问的钉钉 adoc 文档链接", apperrors.WithReason("context_document_type_unsupported"))
		}
		sources = append(sources, map[string]any{
			"clientItemId": fmt.Sprintf("doc-%d", index+1),
			"source": map[string]any{
				"sourceType": "DOCUMENT", "platform": "DINGTALK", "externalSourceId": nodeID,
				"selectionFingerprint": "SELF",
			},
		})
	}
	return sources, nil
}

func contextDocumentID(raw string) (string, error) {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || parsed.Scheme != "https" || parsed.User != nil || parsed.Port() != "" ||
		!(strings.EqualFold(parsed.Hostname(), "alidocs.dingtalk.com") || strings.EqualFold(parsed.Hostname(), "pre-alidocs.dingtalk.com")) || parsed.RawPath != "" {
		return "", apperrors.NewValidation("--source 需使用钉钉文档的 /i/nodes/<文档ID> 链接", apperrors.WithReason("context_document_url_unsupported"))
	}
	parts := strings.Split(strings.TrimSuffix(parsed.Path, "/"), "/")
	if len(parts) != 4 || parts[0] != "" || parts[1] != "i" || parts[2] != "nodes" || !contextDocumentNodeID.MatchString(parts[3]) {
		return "", apperrors.NewValidation("--source 不是受支持的钉钉文档节点链接", apperrors.WithReason("context_document_url_unsupported"))
	}
	return parts[3], nil
}
