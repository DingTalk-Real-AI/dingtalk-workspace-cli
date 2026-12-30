// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package app

type contextRecoveryDecision struct {
	Category string
	Action   string
	Hint     string
}

func contextClassifyRetrievalCode(code string) (contextRecoveryDecision, bool) {
	switch code {
	case "NOT_FOUND_OR_FORBIDDEN":
		return contextRecoveryDecision{
			Category: "permission_restricted",
			Action:   "stop",
			Hint:     "来源不可用或无权，无法确认。停止回读或重试，不要探测来源是否存在或扩大查询范围。",
		}, true
	case "PERMISSION_DENIED", "FORBIDDEN", "PRODUCT_PERMISSION_DENIED", "ENTERPRISE_NOT_ENABLED",
		"ORGANIZATION_CAPABILITY_DENIED", "UNAUTHORIZED", "IDENTITY_INVALID", "API_KEY_ACCESS_DENIED",
		"DOCUMENT_PERMISSION_DENIED", "DOCUMENT_DOWNLOAD_DENIED", "STRUCTURED_DOCUMENT_DOWNLOAD_DENIED",
		"DIRECTORY_CONTEXT_SCOPE_REQUIRED":
		return contextRecoveryDecision{
			Category: "permission_restricted",
			Action:   "stop",
			Hint:     "权限不足，无法确认。停止回读或重试，不探测无权资源或扩大授权范围。",
		}, true
	case "REF_EXPIRED", "REFERENCE_EXPIRED":
		return contextRecoveryDecision{
			Category: "reference_or_version_changed",
			Action:   "relocate",
			Hint:     "引用已失效，请在原授权范围内重新定位并回读。",
		}, true
	case "VERSION_MISMATCH", "PUBLISHED_VERSION_CHANGED", "VERSION_CHANGED", "SOURCE_GENERATION_CHANGED", "CONTEXT_SET_CHANGED", "CURSOR_INVALID":
		return contextRecoveryDecision{
			Category: "reference_or_version_changed",
			Action:   "relocate",
			Hint:     "内容已更新，丢弃旧片段并重新读取，禁止跨版本拼接。",
		}, true
	case "NOT_FOUND", "CONTENT_NOT_FOUND":
		return contextRecoveryDecision{
			Category: "reference_or_version_changed",
			Action:   "relocate",
			Hint:     "引用对应内容未找到，请在原授权范围内重新定位，勿扩大查询范围。",
		}, true
	case "CAPABILITY_DISABLED", "WIKI_NOT_BUILT", "CONTEXT_WIKI_NOT_ENABLED", "ALGORITHM_CAPABILITY_UNSUPPORTED", "CAPABILITY_UNSUPPORTED", "WIKI_PUBLICATION_INCOMPLETE":
		return contextRecoveryDecision{
			Category: "coverage_limited",
			Action:   "switch_source",
			Hint:     "目标空间未开启或不支持所请求的检索能力；勿重复同一来源，可在同范围换用已开启来源，或用 ec stat --view metadata 核对 capabilities。",
		}, true
	case "SCAN_INCOMPLETE":
		return contextRecoveryDecision{
			Category: "coverage_limited",
			Action:   "narrow_scope",
			Hint:     "保留已有命中，不重复全空间扫描。已有 readRef 时用 dws ec read --read-ref <引用> --match <原句> 核对，按需用 nextReadRef 续读。缺少引用时先在原范围用 dws ec search --query <关键词> 定位。",
		}, true
	case "CONTENT_BUDGET_EXCEEDED", "CONTEXT_SET_LIMIT_EXCEEDED", "CONTENT_LIMIT_EXCEEDED", "SOURCE_LIMIT_EXCEEDED", "CANDIDATE_LIMIT":
		return contextRecoveryDecision{
			Category: "coverage_limited",
			Action:   "narrow_scope",
			Hint:     "请求或候选超出覆盖预算上限，请缩小 --context-set、--max-bytes、--limit、查询词或下钻目录后单次重试。",
		}, true
	case "SEARCH_TIMEOUT", "QUERY_DEADLINE_EXCEEDED", "QUERY_OVERLOADED":
		return contextRecoveryDecision{
			Category: "not_ready_or_unavailable",
			Action:   "narrow_scope",
			Hint:     "检索超时或暂不可用，请保留已有结果，缩小空间或来源范围后单次复查，禁止无差别并发重试。",
		}, true
	case "GRAPH_NOT_READY":
		return contextRecoveryDecision{
			Category: "not_ready_or_unavailable",
			Action:   "wait_for_condition",
			Hint:     "目标空间图谱尚未就绪。先用 ec item status --scope space --algorithm-id graph 核对构建进度，待条件变化再查；同范围可改用 ec search 查原文或 Wiki，禁止无差别并发重试。",
		}, true
	case "WIKI_NOT_READY", "WIKI_GENERATING":
		return contextRecoveryDecision{
			Category: "not_ready_or_unavailable",
			Action:   "wait_for_condition",
			Hint:     "目标空间 Wiki 尚未就绪。用 ec wiki stat 核对构建和发布进度，待条件变化再查；同范围可先换用 --source raw，禁止无差别并发重试。",
		}, true
	case "INDEX_NOT_READY", "CONTEXT_SET_NOT_READY":
		return contextRecoveryDecision{
			Category: "not_ready_or_unavailable",
			Action:   "wait_for_condition",
			Hint:     "目标空间检索索引尚未就绪。用 ec item status 或 ec wiki stat 核对学习进度，待条件变化再查，勿重复导入或无差别并发重试。",
		}, true
	case "RECALL_UNAVAILABLE", "DEPENDENCY_UNAVAILABLE", "UPSTREAM_UNAVAILABLE", "SPACE_UNAVAILABLE",
		"SPACE_DISCOVERY_FAILED", "SOURCE_UNAVAILABLE", "SOURCE_DEPENDENCY_UNAVAILABLE",
		"PERMISSION_UNAVAILABLE", "PRODUCT_PERMISSION_UNAVAILABLE":
		return contextRecoveryDecision{
			Category: "not_ready_or_unavailable",
			Action:   "wait_for_condition",
			Hint:     "检索依赖暂不可用，保留已有结果与覆盖缺口；同范围可先换用其他可用来源，或待条件恢复后再查，禁止无差别并发重试。",
		}, true
	case "INVALID_ARGUMENT", "INVALID_PARAMETER", "SOURCE_INVALID", "SOURCE_REFERENCE_INVALID", "SOURCE_REFERENCE_MISSING", "ASK_INTENT_REQUIRED":
		return contextRecoveryDecision{
			Category: "invalid_input",
			Action:   "fix_input",
			Hint:     "请求参数不符合当前命令约束，请对照 --help 修正入参后再试，修正前不要重复调用。",
		}, true
	default:
		return contextRecoveryDecision{}, false
	}
}

func contextPrimaryFailureCode(payload map[string]any) string {
	if errEntry := contextFirstErrorEntry(payload); errEntry != nil {
		if code := stringMapValue(errEntry, "code"); code != "" {
			return code
		}
	}
	if routes, ok := payload["sourceResults"].([]any); ok {
		for _, entry := range routes {
			route, _ := entry.(map[string]any)
			if code := stringMapValue(route, "reason"); code != "" {
				return code
			}
		}
	}
	return stringMapValue(payload, "reason")
}

func contextEvidenceHint(code string) string {
	if decision, ok := contextClassifyRetrievalCode(code); ok {
		return decision.Hint
	}
	return ""
}
