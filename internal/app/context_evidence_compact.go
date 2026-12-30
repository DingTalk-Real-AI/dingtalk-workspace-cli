// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package app

import (
	"bytes"
	"encoding/json"
	"io"

	"github.com/spf13/cobra"
)

// The unified emitter writes one complete, already redacted envelope. Only
// compact that write; preserve the original sink for subsequent command use.
type contextSearchJSONWriter struct {
	cmd *cobra.Command
	dst io.Writer
}

func (w contextSearchJSONWriter) Write(p []byte) (int, error) {
	w.cmd.SetOut(w.dst)
	var buf bytes.Buffer
	buf.Grow(len(p))
	if err := json.Compact(&buf, p); err != nil {
		return 0, err
	}
	buf.WriteByte('\n')
	if n, err := buf.WriteTo(w.dst); err != nil {
		return int(n), err
	}
	return len(p), nil
}

const contextAggregateSampleLimit = 5

func contextAggregateSourceResults(raw any) []any {
	entries, ok := raw.([]any)
	if !ok {
		return nil
	}
	if len(entries) == 0 {
		return []any{}
	}
	type groupKey struct {
		source string
		status string
		reason string
		engine string
	}
	type groupVal struct {
		key           groupKey
		count         int
		contextSetIDs []string
		omitted       int
	}
	var order []groupKey
	groups := map[groupKey]*groupVal{}
	for _, item := range entries {
		row, ok := item.(map[string]any)
		if !ok {
			continue
		}
		key := groupKey{
			source: stringMapValue(row, "source"),
			status: stringMapValue(row, "status"),
			reason: stringMapValue(row, "reason"),
			engine: stringMapValue(row, "engine"),
		}
		g, exists := groups[key]
		if !exists {
			g = &groupVal{key: key}
			groups[key] = g
			order = append(order, key)
		}
		g.count++
		if id := stringMapValue(row, "contextSetId"); id != "" {
			if len(g.contextSetIDs) < contextAggregateSampleLimit {
				g.contextSetIDs = append(g.contextSetIDs, id)
			} else {
				g.omitted++
			}
		}
	}
	out := make([]any, 0, len(order))
	for _, key := range order {
		g := groups[key]
		entry := map[string]any{}
		if key.source != "" {
			entry["source"] = key.source
		}
		if key.engine != "" {
			entry["engine"] = key.engine
		}
		if key.status != "" {
			entry["status"] = key.status
		}
		if key.reason != "" {
			entry["reason"] = key.reason
			if decision, ok := contextClassifyRetrievalCode(key.reason); ok {
				entry["category"] = decision.Category
				entry["action"] = decision.Action
			}
		}
		if g.count > 1 {
			entry["count"] = g.count
		}
		if len(g.contextSetIDs) == 1 && g.count == 1 {
			entry["contextSetId"] = g.contextSetIDs[0]
		} else if len(g.contextSetIDs) > 0 {
			entry["contextSetIds"] = g.contextSetIDs
			if g.omitted > 0 {
				entry["omittedCount"] = g.omitted
			}
		}
		out = append(out, entry)
	}
	return out
}

func contextAggregateErrors(raw any) []any {
	entries, ok := raw.([]any)
	if !ok || len(entries) == 0 {
		return nil
	}
	type groupKey struct {
		code   string
		source string
		field  string
	}
	type groupVal struct {
		key           groupKey
		count         int
		contextSetIDs []string
		omitted       int
		traceIDs      []string
		requestIDs    []string
		message       string
	}
	var order []groupKey
	groups := map[groupKey]*groupVal{}
	addUniqueBounded := func(dst *[]string, val string) {
		if val == "" || len(*dst) >= contextAggregateSampleLimit {
			return
		}
		for _, existing := range *dst {
			if existing == val {
				return
			}
		}
		*dst = append(*dst, val)
	}
	for _, item := range entries {
		row, ok := item.(map[string]any)
		if !ok {
			continue
		}
		key := groupKey{
			code:   stringMapValue(row, "code"),
			source: stringMapValue(row, "source"),
			field:  stringMapValue(row, "field"),
		}
		g, exists := groups[key]
		if !exists {
			g = &groupVal{key: key}
			groups[key] = g
			order = append(order, key)
		}
		g.count++
		if id := stringMapValue(row, "contextSetId"); id != "" {
			if len(g.contextSetIDs) < contextAggregateSampleLimit {
				g.contextSetIDs = append(g.contextSetIDs, id)
			} else {
				g.omitted++
			}
		}
		addUniqueBounded(&g.traceIDs, contextBusinessTraceID(row))
		addUniqueBounded(&g.requestIDs, contextBusinessRequestID(row))
		if g.message == "" {
			g.message = stringMapValue(row, "message")
		}
	}
	out := make([]any, 0, len(order))
	for _, key := range order {
		g := groups[key]
		entry := map[string]any{}
		if key.code != "" {
			entry["code"] = key.code
		}
		if key.source != "" {
			entry["source"] = key.source
		}
		if key.field != "" {
			entry["field"] = key.field
		}
		if g.count > 1 {
			entry["count"] = g.count
		}
		if len(g.contextSetIDs) == 1 && g.count == 1 {
			entry["contextSetId"] = g.contextSetIDs[0]
		} else if len(g.contextSetIDs) > 0 {
			entry["contextSetIds"] = g.contextSetIDs
			if g.omitted > 0 {
				entry["omittedCount"] = g.omitted
			}
		}
		if len(g.traceIDs) == 1 {
			entry["traceId"] = g.traceIDs[0]
		} else if len(g.traceIDs) > 1 {
			entry["traceIds"] = g.traceIDs
		}
		if len(g.requestIDs) == 1 {
			entry["requestId"] = g.requestIDs[0]
		} else if len(g.requestIDs) > 1 {
			entry["requestIds"] = g.requestIDs
		}
		if decision, ok := contextClassifyRetrievalCode(key.code); ok {
			entry["category"] = decision.Category
			entry["action"] = decision.Action
			entry["nextStep"] = decision.Hint
		} else if g.message != "" {
			entry["message"] = g.message
		}
		out = append(out, entry)
	}
	return out
}

func contextProjectSearchPayload(payload map[string]any, detail string) map[string]any {
	if detail == contextDetailFull {
		return payload
	}
	out := map[string]any{
		"status": payload["status"],
	}
	rawHits, _ := payload["evidence"].([]any)
	hits := make([]any, 0, len(rawHits))
	for _, raw := range rawHits {
		hit, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		projected := map[string]any{}
		for _, key := range []string{"title", "kind", "contextSetId", "path", "documentId", "snippet", "readRef"} {
			if value := stringMapValue(hit, key); value != "" {
				projected[key] = value
			}
		}
		if hit["contentTruncated"] == true {
			projected["contentTruncated"] = true
		}
		hits = append(hits, projected)
	}
	out["evidence"] = hits
	if answer := stringMapValue(payload, "answer"); answer != "" {
		out["answer"] = answer
	}
	if reason := stringMapValue(payload, "reason"); reason != "" {
		out["reason"] = reason
	}
	if aggregated := contextAggregateSourceResults(payload["sourceResults"]); aggregated != nil {
		out["sourceResults"] = aggregated
	}
	if aggregated := contextAggregateErrors(payload["errors"]); len(aggregated) > 0 {
		out["errors"] = aggregated
	}
	if traceID := contextBusinessTraceID(payload); traceID != "" {
		out["traceId"] = traceID
	}
	if requestID := contextBusinessRequestID(payload); requestID != "" {
		out["requestId"] = requestID
	}
	if review := payload["evidenceReview"]; review != nil {
		out["evidenceReview"] = review
	}
	return out
}

func contextProjectReadPayload(payload map[string]any, detail string, hasMatch bool) map[string]any {
	if detail == contextDetailFull {
		return payload
	}
	out := map[string]any{
		"status": payload["status"],
	}
	for _, key := range []string{"kind", "title", "contextSetId", "path", "version"} {
		if value := stringMapValue(payload, key); value != "" {
			out[key] = value
		}
	}
	if loc, ok := payload["location"]; ok && loc != nil {
		out["location"] = loc
	}
	if hasMore, exists := payload["hasMore"]; exists && hasMore != nil {
		out["hasMore"] = hasMore
	}
	if next := stringMapValue(payload, "nextReadRef"); next != "" {
		out["nextReadRef"] = next
	}
	if payload["compressed"] == true {
		out["compressed"] = true
	}
	if payload["contentTruncated"] == true {
		out["contentTruncated"] = true
	}
	if hasMatch {
		if summary, ok := payload["match"]; ok {
			out["match"] = summary
		}
		if matches, ok := payload["matches"]; ok {
			out["matches"] = matches
		}
	} else if content, exists := payload["content"]; exists {
		out["content"] = content
	}
	if aggregated := contextAggregateSourceResults(payload["sourceResults"]); len(aggregated) > 0 {
		out["sourceResults"] = aggregated
	}
	if aggregated := contextAggregateErrors(payload["errors"]); len(aggregated) > 0 {
		out["errors"] = aggregated
	}
	if traceID := contextBusinessTraceID(payload); traceID != "" {
		out["traceId"] = traceID
	}
	if requestID := contextBusinessRequestID(payload); requestID != "" {
		out["requestId"] = requestID
	}
	if review := payload["evidenceReview"]; review != nil {
		out["evidenceReview"] = review
	}
	return out
}
