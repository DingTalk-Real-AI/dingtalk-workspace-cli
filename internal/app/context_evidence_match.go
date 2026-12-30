// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package app

import "strings"

const (
	contextReadMatchMaxBytes        = 1024
	contextReadMatchMaxContextLines = 20
	contextReadMatchMaxResults      = 50
)

type contextReadLine struct {
	Number     int
	StartByte  int
	EndByte    int
	HasNewline bool
}

func contextSplitReadLines(content string) []contextReadLine {
	if content == "" {
		return nil
	}
	var lines []contextReadLine
	start := 0
	num := 1
	for start < len(content) {
		rel := strings.IndexByte(content[start:], '\n')
		if rel < 0 {
			lines = append(lines, contextReadLine{
				Number:     num,
				StartByte:  start,
				EndByte:    len(content),
				HasNewline: false,
			})
			break
		}
		nlPos := start + rel
		end := nlPos
		if end > start && content[end-1] == '\r' {
			end--
		}
		lines = append(lines, contextReadLine{
			Number:     num,
			StartByte:  start,
			EndByte:    end,
			HasNewline: true,
		})
		start = nlPos + 1
		num++
	}
	return lines
}

func contextLineIndexForByte(lines []contextReadLine, offset int) int {
	lo, hi := 0, len(lines)-1
	for lo < hi {
		mid := lo + (hi-lo)/2
		nextStart := len(lines)
		if mid+1 < len(lines) {
			nextStart = lines[mid+1].StartByte
			if offset < nextStart {
				hi = mid
			} else {
				lo = mid + 1
			}
		} else {
			hi = mid
		}
	}
	return lo
}

func contextLineIntegrity(lines []contextReadLine, firstIdx, lastIdx int, chunkStartsAtDocBegin, chunkEndsAtDocEnd bool) (string, bool) {
	startComplete := firstIdx > 0 || chunkStartsAtDocBegin
	endComplete := lines[lastIdx].HasNewline || lastIdx < len(lines)-1 || chunkEndsAtDocEnd
	switch {
	case startComplete && endComplete:
		return "complete_line", true
	case !startComplete && !endComplete:
		return "cross_chunk_fragment", false
	case !startComplete:
		return "leading_fragment", false
	default:
		return "trailing_fragment", false
	}
}

func contextApplyReadMatch(payload map[string]any, review map[string]any, pattern string, contextLines int) (map[string]any, []any) {
	content, _ := payload["content"].(string)
	coverage := contextReadCoverage(payload)
	loc, _ := payload["location"].(map[string]any)
	start, okStart := contextGeneration(loc["start"])
	end, okEnd := contextGeneration(loc["end"])
	total, okTotal := contextGeneration(loc["totalBytes"])

	chunkStartsAtDocBegin := okStart && start == 0
	chunkEndsAtDocEnd := coverage == "full" || (payload["hasMore"] == false && payload["contentTruncated"] != true && okEnd && okTotal && end >= total)
	lines := contextSplitReadLines(content)

	type spanKey struct {
		startIdx int
		endIdx   int
	}
	var spanOrder []spanKey
	spanCounts := map[spanKey]int{}
	totalOccurrences := 0
	if len(lines) > 0 && pattern != "" {
		searchFrom := 0
		for searchFrom <= len(content)-len(pattern) {
			rel := strings.Index(content[searchFrom:], pattern)
			if rel < 0 {
				break
			}
			matchStart := searchFrom + rel
			matchEnd := matchStart + len(pattern)
			endProbe := matchEnd - 1
			if endProbe < matchStart {
				endProbe = matchStart
			}
			startIdx := contextLineIndexForByte(lines, matchStart)
			endIdx := contextLineIndexForByte(lines, endProbe)
			key := spanKey{startIdx: startIdx, endIdx: endIdx}
			if spanCounts[key] == 0 {
				spanOrder = append(spanOrder, key)
			}
			spanCounts[key]++
			totalOccurrences++
			searchFrom = matchEnd
		}
	}

	matches := make([]any, 0, min(len(spanOrder), contextReadMatchMaxResults))
	hasFragmentMatch := false
	for i, key := range spanOrder {
		if i >= contextReadMatchMaxResults {
			break
		}
		integrity, complete := contextLineIntegrity(lines, key.startIdx, key.endIdx, chunkStartsAtDocBegin, chunkEndsAtDocEnd)
		if !complete {
			hasFragmentMatch = true
		}
		entry := map[string]any{
			"line":          lines[key.startIdx].Number,
			"lineIntegrity": integrity,
			"completeLine":  complete,
			"occurrences":   spanCounts[key],
			"text":          content[lines[key.startIdx].StartByte:lines[key.endIdx].EndByte],
		}
		if key.endIdx > key.startIdx {
			entry["endLine"] = lines[key.endIdx].Number
		}
		if contextLines > 0 {
			ctxStart := max(0, key.startIdx-contextLines)
			ctxEnd := min(len(lines)-1, key.endIdx+contextLines)
			ctxIntegrity, _ := contextLineIntegrity(lines, ctxStart, ctxEnd, chunkStartsAtDocBegin, chunkEndsAtDocEnd)
			entry["excerptStartLine"] = lines[ctxStart].Number
			entry["excerptEndLine"] = lines[ctxEnd].Number
			entry["excerptIntegrity"] = ctxIntegrity
			entry["excerpt"] = content[lines[ctxStart].StartByte:lines[ctxEnd].EndByte]
		}
		matches = append(matches, entry)
	}

	lineBasis := "read_fragment"
	if chunkStartsAtDocBegin {
		lineBasis = "document"
	}
	searchedScope := "read_range_only"
	scopeComplete := coverage == "full"
	if scopeComplete {
		searchedScope = "full"
	}
	summary := map[string]any{
		"query":            pattern,
		"contextLines":     contextLines,
		"matchCount":       len(matches),
		"totalMatchLines":  len(spanOrder),
		"totalOccurrences": totalOccurrences,
		"lineNumberBasis":  lineBasis,
		"searchedScope":    searchedScope,
		"scopeComplete":    scopeComplete,
	}
	if len(spanOrder) > len(matches) {
		summary["matchesTruncated"] = true
	}
	if len(spanOrder) == 0 && !scopeComplete {
		summary["note"] = "仅针对当前已读范围进行字面匹配，未命中不代表文档后续部分不存在。"
	}

	if len(spanOrder) == 0 {
		review["evidenceState"] = "no_match"
		if scopeComplete {
			review["reason"] = "no_match"
			review["nextStep"] = "当前全文范围内未命中该字面内容；可调整 --match 措辞或不带 --match 核对正文。"
		} else {
			review["reason"] = "no_match_in_read_range"
			if stringMapValue(payload, "nextReadRef") != "" {
				review["nextStep"] = "当前已读范围内未命中，文档未读完（不代表全文不存在）。可将 nextReadRef 原样传给 dws ec read --read-ref 续读后再匹配。"
			} else {
				review["nextStep"] = "当前已读范围内未命中且未返回续读引用，未读部分无法确认。"
			}
		}
	} else if hasFragmentMatch {
		next := stringMapValue(review, "nextStep")
		review["nextStep"] = "命中包含跨段残片（见 lineIntegrity），如需完整上下文请结合前后段续读确认。" + next
	}
	return summary, matches
}
