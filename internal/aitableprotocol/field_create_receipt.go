// Copyright 2026 Alibaba Group
// SPDX-License-Identifier: Apache-2.0

package aitableprotocol

// CreateFieldsBatchStatus uses per-item results even when the MCP envelope
// reports success. Older providers may omit batchStatus entirely.
func CreateFieldsBatchStatus(data map[string]any) string {
	items, ok := data["results"].([]any)
	if !ok || len(items) == 0 {
		return ""
	}
	succeeded, pending := 0, false
	for _, raw := range items {
		item, _ := raw.(map[string]any)
		success, ok := item["success"].(bool)
		if !ok {
			return ""
		}
		if item["verificationStatus"] == "unknown" || item["errorCode"] == "CREATE_FIELD_OUTCOME_UNKNOWN" {
			return "unknown"
		}
		if success {
			succeeded++
			pending = pending || item["verificationStatus"] == "pending"
		}
	}
	if succeeded == 0 {
		return "failed"
	}
	if succeeded != len(items) {
		return "partial"
	}
	if pending {
		return "pending"
	}
	return "success"
}
