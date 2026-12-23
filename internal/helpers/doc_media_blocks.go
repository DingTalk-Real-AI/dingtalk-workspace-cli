// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0

package helpers

import (
	"encoding/json"
	"strings"
)

// CollectJSONMLMediaItems walks JSONML block payloads returned by
// list_document_blocks (format=jsonml) and returns media rows for
// attachments and images, including those nested inside table cells that
// element-format listings collapse into plain text. Each entry in blocks may
// be a JSONML element array, a block map carrying an encoded jsonml/content
// string, or a nested element map. Rows carry the enclosing top-level block
// id plus a location marker (table-cell or body).
func CollectJSONMLMediaItems(blocks []any) []map[string]any {
	rows := []map[string]any{}
	for _, block := range blocks {
		blockID := mapBlockIdentity(block, "")
		if element, ok := block.([]any); ok {
			if _, attrs, elementOK := jsonMLElementParts(element); elementOK {
				blockID = mapBlockIdentity(attrs, "")
			}
		}
		rows = append(rows, collectJSONMLMediaValue(block, blockID, false)...)
	}
	return rows
}

// MergeMediaItems merges media rows discovered through a nested-container
// scan (nested) into the body-level rows from an element-format listing
// (body). Rows from table cells are always kept; body-level nested rows are
// dropped when an element row already reports the same resource.
func MergeMediaItems(body, nested []map[string]any) []map[string]any {
	bodyKeys := map[string]bool{}
	for _, row := range body {
		if key := mediaRowKey(row); key != "" {
			bodyKeys[key] = true
		}
	}
	merged := make([]map[string]any, 0, len(body)+len(nested))
	merged = append(merged, body...)
	seen := map[string]bool{}
	for _, row := range nested {
		if location, _ := row["location"].(string); location != "table-cell" {
			if key := mediaRowKey(row); key != "" && bodyKeys[key] {
				continue
			}
		}
		dedupe := mediaRowKey(row) + "\x00" + stringValue(row["blockId"])
		if seen[dedupe] {
			continue
		}
		seen[dedupe] = true
		merged = append(merged, row)
	}
	return merged
}

func mediaRowKey(row map[string]any) string {
	if id := stringValue(row["resourceId"]); id != "" {
		return "id:" + id
	}
	if url := firstNestedNonEmptyString(row, "resourceUrl"); url != "" {
		return "url:" + url
	}
	return ""
}

func collectJSONMLMediaValue(value any, blockID string, inTable bool) []map[string]any {
	switch typed := value.(type) {
	case []any:
		if tag, attrs, ok := jsonMLElementParts(typed); ok {
			rows := []map[string]any{}
			if row, isMedia := mediaAttrsRow(attrs, blockID, inTable); isMedia {
				rows = append(rows, row)
			}
			childInTable := inTable || tag == "tc"
			for _, child := range typed[2:] {
				rows = append(rows, collectJSONMLMediaValue(child, blockID, childInTable)...)
			}
			return rows
		}
		rows := []map[string]any{}
		for _, child := range typed {
			rows = append(rows, collectJSONMLMediaValue(child, blockID, inTable)...)
		}
		return rows
	case map[string]any:
		if row, isMedia := mediaAttrsRow(typed, blockID, inTable); isMedia {
			return []map[string]any{row}
		}
		rows := []map[string]any{}
		innerBlockID := mapBlockIdentity(typed, blockID)
		for key, child := range typed {
			if encoded, ok := child.(string); ok && isJSONMLStringPayloadKey(key) {
				var decoded any
				if json.Unmarshal([]byte(encoded), &decoded) == nil {
					rows = append(rows, collectJSONMLMediaValue(decoded, innerBlockID, inTable)...)
				}
				continue
			}
			rows = append(rows, collectJSONMLMediaValue(child, blockID, inTable)...)
		}
		return rows
	}
	return nil
}

func mediaAttrsRow(attrs map[string]any, blockID string, inTable bool) (map[string]any, bool) {
	resourceID := strings.TrimSpace(stringValue(attrs["resourceId"]))
	resourceURL := firstNestedNonEmptyString(attrs, "resourceUrl", "src", "imageUrl", "downloadUrl")
	if resourceID == "" && resourceURL == "" {
		return nil, false
	}
	row := map[string]any{"blockId": blockID}
	if resourceID != "" {
		row["resourceId"] = resourceID
	}
	if resourceURL != "" {
		row["resourceUrl"] = resourceURL
	}
	for _, key := range []string{"name", "type", "mimeType", "viewType", "cardType"} {
		if value, ok := attrs[key]; ok {
			row[key] = value
		}
	}
	if inTable {
		row["location"] = "table-cell"
	} else {
		row["location"] = "body"
	}
	return row, true
}

func jsonMLElementParts(element []any) (string, map[string]any, bool) {
	if len(element) < 2 {
		return "", nil, false
	}
	tag, ok := element[0].(string)
	if !ok || strings.TrimSpace(tag) == "" {
		return "", nil, false
	}
	attrs, ok := element[1].(map[string]any)
	if !ok {
		return "", nil, false
	}
	return tag, attrs, true
}

func mapBlockIdentity(value any, inherited string) string {
	block, ok := value.(map[string]any)
	if !ok {
		return inherited
	}
	for _, key := range []string{"blockId", "id", "uuid"} {
		if id := strings.TrimSpace(stringValue(block[key])); id != "" {
			return id
		}
	}
	return inherited
}

func isJSONMLStringPayloadKey(key string) bool {
	normalized := strings.ToLower(strings.ReplaceAll(strings.ReplaceAll(key, "_", ""), "-", ""))
	return normalized == "jsonml" || normalized == "content"
}

func firstNestedNonEmptyString(value map[string]any, keys ...string) string {
	for _, key := range keys {
		if text := stringValue(value[key]); text != "" {
			return text
		}
	}
	return ""
}
