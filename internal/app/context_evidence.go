// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package app

import "strings"

const (
	contextRawLookup = "在同一授权空间用 dws ec search --context-set <ID> --source raw --query <原问题> 查原文，再用 dws ec read --read-ref <原样引用> 核对。"

	contextDetailSimple = "simple"
	contextDetailFull   = "full"
)

type contextRetrievalOptions struct {
	Detail       string
	Match        string
	HasMatch     bool
	ContextLines int
}

func (o contextRetrievalOptions) detailMode() string {
	if o.Detail == contextDetailFull {
		return contextDetailFull
	}
	return contextDetailSimple
}

func contextEvidenceSchema(description string) map[string]any {
	field := contextLearningField("object", description)
	field["properties"] = map[string]any{
		"evidenceState":    contextLearningField("string", "证据可用性：direct_text（已取得原文正文）、candidates（已有候选）、no_match（未命中）或 uncovered（未覆盖）"),
		"coverageState":    contextLearningField("string", "覆盖完整性：complete（本次已选来源完成，语义 Top-K 不代表穷尽）、partial（部分覆盖）、truncated（单文档截断）、fragment（范围未确认）或 uncovered（未覆盖）"),
		"type":             contextLearningField("string", "raw、wiki、graph、mixed 或 unknown"),
		"label":            contextLearningField("string", "证据类型说明"),
		"directText":       contextLearningField("boolean", "是否取得原文文本，仍须逐句核对结论"),
		"versionBasis":     contextLearningField("string", "latest_published、continuation、provided 或 unknown"),
		"coverage":         contextLearningField("string", "snippet、candidates、more、empty、truncated、fragment 或 full，仅描述返回范围"),
		"partial":          contextLearningField("boolean", "业务覆盖不完整"),
		"reason":           contextLearningField("string", "缺少直接原文或未命中的原因"),
		"recoveryCategory": contextLearningField("string", "部分失败或覆盖受限时的原因分类：not_ready_or_unavailable、coverage_limited、reference_or_version_changed、permission_restricted 或 invalid_input"),
		"recoveryAction":   contextLearningField("string", "建议动作类别：stop、switch_source、narrow_scope、relocate、wait_for_condition 或 fix_input"),
		"nextStep":         contextLearningField("string", "条件式核对步骤或恢复方式"),
	}
	return field
}

func contextHasCompleteSource(payload map[string]any) bool {
	routes, ok := payload["sourceResults"].([]any)
	if !ok {
		return false
	}
	for _, entry := range routes {
		route, _ := entry.(map[string]any)
		if stringMapValue(route, "status") == "complete" {
			return true
		}
	}
	return false
}

// directText describes available source text, never entailment of the user's claim.
func contextEvidenceReview(tool string, item map[string]any, ref string, partial bool) map[string]any {
	kind := stringMapValue(item, "kind")
	version, coverage, reason := "unknown", "snippet", "not_read"
	label, next := "来源未确认", contextRawLookup
	evidenceState, coverageState := "candidates", "complete"
	if partial {
		coverageState = "partial"
	}
	direct := false
	switch tool {
	case "graph_search", "graph_expand":
		kind, label, coverage, reason = "graph", "图谱推断", "candidates", "inference"
		rows, _ := item["items"].([]any)
		if tool == "graph_expand" {
			rows, _ = item["edges"].([]any)
		}
		if stringMapValue(item, "nextCursor") != "" {
			coverage = "more"
			if !partial {
				coverageState = "truncated"
			}
			next = "保持实体和方向不变，用 nextCursor 续页。" + next
		} else if len(rows) == 0 {
			coverage, reason, evidenceState = "empty", "no_match", "no_match"
			next = "未命中不能证明关系不存在。" + next
		}
	case contextAskTool, contextReadTool:
		if tool == contextAskTool && item == nil {
			kind, coverage, reason, evidenceState = "unknown", "empty", "no_match", "no_match"
			label = "未命中"
			next = "未找到匹配的证据，无法确认。请核对原空间和查询词，不要据此断言知识不存在。"
			break
		}
		switch kind {
		case "raw":
			label = "原文命中"
			if stringMapValue(item, "readRef") != "" {
				next = "用 dws ec read --read-ref <原样引用> 核对原句（可加 --match 定位）。"
			}
		case "wiki":
			label, reason = "Wiki 整理", "summary"
		default:
			kind, reason = "unknown", "unverified_source"
		}
		if tool == contextReadTool {
			switch {
			case strings.HasPrefix(ref, "raw://"), strings.HasPrefix(ref, "wiki://"):
				version = "latest_published"
			case strings.HasPrefix(ref, "cur1_"), strings.HasPrefix(ref, "rc1."), strings.HasPrefix(ref, "wc1."):
				version = "continuation"
			case stringMapValue(item, "version") != "":
				version = "provided"
			}
			coverage = contextReadCoverage(item)
			if !partial {
				switch coverage {
				case "full":
					coverageState = "complete"
				case "truncated":
					coverageState = "truncated"
				default:
					coverageState = "fragment"
				}
			}
			if kind == "raw" {
				label = "原文回读"
				direct = stringMapValue(item, "content") != "" && item["compressed"] != true
				if direct {
					evidenceState = "direct_text"
					reason = ""
					next = "仅引用已逐字核实、直接支持结论的原句。缺少依据的事实说明无法确认。"
				} else {
					evidenceState = "candidates"
					reason = "no_verbatim_text"
				}
			} else if kind == "wiki" {
				evidenceState = "candidates"
			}
			if stringMapValue(item, "nextReadRef") != "" {
				next = "将 nextReadRef 原样传给 dws ec read --read-ref 续读；若当前已读范围足够定位事实，可据实作答并标注未读完。" + next
			} else if coverage == "truncated" || item["contentTruncated"] == true {
				next = "未返回续读引用，缺失部分无法确认。" + next
			}
		} else if stringMapValue(item, "readRef") == "" {
			reason = "missing_read_ref"
		}
	}
	if item["contentTruncated"] == true {
		coverage = "truncated"
		if !partial {
			coverageState = "truncated"
		}
	}
	if partial {
		next = "覆盖不完整，先核对 sourceResults 和 errors。" + next
	}
	review := map[string]any{
		"evidenceState": evidenceState,
		"coverageState": coverageState,
		"type":          kind,
		"label":         label,
		"directText":    direct,
		"versionBasis":  version,
		"coverage":      coverage,
		"partial":       partial,
		"reason":        reason,
		"nextStep":      next,
	}
	if partial {
		if decision, ok := contextClassifyRetrievalCode(contextPrimaryFailureCode(item)); ok {
			review["recoveryCategory"] = decision.Category
			review["recoveryAction"] = decision.Action
		}
	}
	return review
}

func contextSearchTopReview(request, payload map[string]any, partial bool) map[string]any {
	hits, _ := payload["evidence"].([]any)
	coverageState := "complete"
	if partial {
		coverageState = "partial"
	}
	var review map[string]any
	if len(hits) == 0 {
		review = contextEvidenceReview(contextAskTool, nil, "", partial)
		if partial && !contextHasCompleteSource(payload) {
			review["evidenceState"] = "uncovered"
			review["reason"] = "uncovered"
			review["label"] = "未覆盖"
		}
		if !partial && contextSearchIncludedWiki(request, payload) {
			review["nextStep"] = contextWikiMissGuidance
		} else if partial {
			review["nextStep"] = "覆盖不完整且未命中，不能推出不存在；请核对 sourceResults 和 errors，按错误类别决定换来源、收窄范围、等待恢复或停止。"
		}
	} else {
		hasRaw, hasWiki, hasOther, hasRef := false, false, false, false
		for _, raw := range hits {
			hit, _ := raw.(map[string]any)
			switch stringMapValue(hit, "kind") {
			case "raw":
				hasRaw = true
			case "wiki":
				hasWiki = true
			default:
				hasOther = true
			}
			if strings.TrimSpace(stringMapValue(hit, "readRef")) != "" {
				hasRef = true
			}
		}
		kind, label, reason := "unknown", "来源未确认", "unverified_source"
		switch {
		case hasRaw && !hasWiki && !hasOther:
			kind, label, reason = "raw", "原文命中", "not_read"
		case hasWiki && !hasRaw && !hasOther:
			kind, label, reason = "wiki", "Wiki 整理", "summary"
		case hasRaw || hasWiki:
			kind, label, reason = "mixed", "混合候选", "not_read"
		}
		if !hasRef && reason == "not_read" {
			reason = "missing_read_ref"
		}
		var next string
		switch {
		case partial && hasRef:
			next = "已有可用候选，优先用 readRef 回读最相关原文（可加 --match 定位），不要把部分覆盖当成检索失败或反复重试；若需穷举、计数或否定判断，再按 sourceResults 和 errors 核对未覆盖来源。"
		case partial:
			next = "已有候选但缺少可回读引用，不要把部分覆盖当成检索失败或反复重试；请核对 sourceResults 和 errors 并在原授权范围内查原文。"
		case hasRef:
			next = "已有候选。若需核对原句，用 dws ec read --read-ref <原样引用> 回读（可加 --match 定位）；语义 Top-K 完成不构成穷举或不存在证明。"
		default:
			next = "已有候选但缺少可回读引用。若需核对原句，" + contextRawLookup
		}
		review = map[string]any{
			"evidenceState": "candidates",
			"coverageState": coverageState,
			"type":          kind,
			"label":         label,
			"directText":    false,
			"versionBasis":  "unknown",
			"coverage":      "snippet",
			"partial":       partial,
			"reason":        reason,
			"nextStep":      next,
		}
	}
	if partial {
		code := contextPrimaryFailureCode(payload)
		if len(hits) > 0 && code == "RECALL_UNAVAILABLE" {
			code = contextPrimaryFailureCodeExcluding(payload, "RECALL_UNAVAILABLE")
		}
		if decision, ok := contextClassifyRetrievalCode(code); ok {
			review["recoveryCategory"] = decision.Category
			review["recoveryAction"] = decision.Action
		}
	}
	return review
}

func contextPrimaryFailureCodeExcluding(payload map[string]any, excluded string) string {
	if payload == nil {
		return ""
	}
	if errs, ok := payload["errors"].([]any); ok {
		for _, entry := range errs {
			row, _ := entry.(map[string]any)
			if code := stringMapValue(row, "code"); code != "" && code != excluded {
				return code
			}
		}
	}
	if routes, ok := payload["sourceResults"].([]any); ok {
		for _, entry := range routes {
			route, _ := entry.(map[string]any)
			if code := stringMapValue(route, "reason"); code != "" && code != excluded {
				return code
			}
		}
	}
	if code := stringMapValue(payload, "reason"); code != "" && code != excluded {
		return code
	}
	return ""
}

func contextReadCoverage(item map[string]any) string {
	if item["hasMore"] == true || stringMapValue(item, "nextReadRef") != "" {
		return "truncated"
	}
	loc, _ := item["location"].(map[string]any)
	start, okStart := contextGeneration(loc["start"])
	end, okEnd := contextGeneration(loc["end"])
	total, okTotal := contextGeneration(loc["totalBytes"])
	if okEnd && okTotal && end < total {
		return "truncated"
	}
	content, _ := item["content"].(string)
	if loc["unit"] == "utf8_byte" && okStart && okEnd && okTotal && start == 0 && end == total && total > 0 &&
		len(content) == total && item["hasMore"] == false && item["status"] == "complete" && item["compressed"] != true {
		return "full"
	}
	return "fragment"
}
