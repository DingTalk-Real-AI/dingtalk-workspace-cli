// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0

package whiteboard

import (
	"encoding/json"
	"maps"
	"reflect"
	"testing"
)

func legacyGatewayFixture() (map[string]any, map[string]any) {
	return map[string]any{
		"success": true, "nodeId": "doc", "partId": "part", "logId": "trace",
		"resultJson":   `{"mode":"overwrite","pageId":"page","message":"replaced","createdNodeIds":["real-1"],"idMap":{"input-1":"real-1"},"deletedNodeCount":2}`,
		"writeReceipt": map[string]any{"createdNodeIds": nil},
	}, map[string]any{"nodeId": "doc", "partId": "part", "mode": "overwrite", "nodes": `[{"id":"input-1","type":"group"}]`}
}

func TestCrossPlatformCoverageWhiteboardLegacyGatewayPlaceholder(t *testing.T) {
	for _, wrapper := range []string{"flat", "service", "content"} {
		t.Run(wrapper, func(t *testing.T) {
			data, request := legacyGatewayFixture()
			if wrapper != "flat" {
				key := map[string]string{"service": "result", "content": "content"}[wrapper]
				data = map[string]any{"success": true, key: data}
			}
			before, _ := json.Marshal(data)
			cleaned, ok := LegacyGatewayResponse(data, EmbeddedUpdateTool, request)
			if !ok || ServicePayload(cleaned)["writeReceipt"] != nil || ServicePayload(cleaned)["resultJson"] != ServicePayload(data)["resultJson"] {
				t.Fatalf("legacy ACK not retained: %#v", cleaned)
			}
			if receipt, err := NormalizeWriteReceipt(data, EmbeddedUpdateTool, request); receipt != nil || err != nil {
				t.Fatalf("placeholder promoted or rejected: %#v %v", receipt, err)
			}
			after, _ := json.Marshal(data)
			if !reflect.DeepEqual(before, after) {
				t.Fatal("original transport evidence mutated")
			}
		})
	}
	data, request := legacyGatewayFixture()
	data["message"] = "cleared"
	data["resultJson"] = `{"mode":"overwrite","pageId":"page","createdNodeIds":[],"idMap":{},"deletedNodeCount":1}`
	request["nodes"] = "[]"
	if _, ok := LegacyGatewayResponse(data, EmbeddedUpdateTool, request); !ok {
		t.Fatal("complete legacy clear ACK rejected")
	}
}

func TestCrossPlatformCoverageWhiteboardLegacyGatewayRejectsAmbiguousEvidence(t *testing.T) {
	cases := map[string]func(map[string]any, map[string]any){
		"nested-failed-success": func(d, r map[string]any) {
			inner := maps.Clone(d)
			inner["success"] = false
			clear(d)
			d["success"], d["result"] = true, inner
		},
		"nested-error-code": func(d, r map[string]any) {
			inner := maps.Clone(d)
			inner["errorCode"] = "ORIGINAL_CODE"
			clear(d)
			d["success"], d["errorCode"], d["result"] = true, "", inner
		},
		"legacy-json-op-marker": func(d, r map[string]any) {
			var result map[string]any
			_ = json.Unmarshal([]byte(d["resultJson"].(string)), &result)
			result["status"] = "UNKNOWN"
			encoded, _ := json.Marshal(result)
			d["resultJson"] = string(encoded)
		},
		"empty-receipt":          func(d, r map[string]any) { d["writeReceipt"] = map[string]any{} },
		"unknown-field":          func(d, r map[string]any) { d["writeReceipt"].(map[string]any)["future"] = nil },
		"explicit-status":        func(d, r map[string]any) { d["writeReceipt"].(map[string]any)["status"] = "UNKNOWN" },
		"null-status":            func(d, r map[string]any) { d["writeReceipt"].(map[string]any)["status"] = nil },
		"explicit-version":       func(d, r map[string]any) { d["writeReceipt"].(map[string]any)["receiptVersion"] = "2.0" },
		"non-null-created":       func(d, r map[string]any) { d["writeReceipt"] = map[string]any{"createdNodeIds": []any{}} },
		"different-placeholder":  func(d, r map[string]any) { d["writeReceipt"] = map[string]any{"idMap": nil} },
		"missing-success":        func(d, r map[string]any) { delete(d, "success") },
		"failed-success":         func(d, r map[string]any) { d["success"] = false },
		"error-code":             func(d, r map[string]any) { d["errorCode"] = "ORIGINAL_CODE" },
		"error-message":          func(d, r map[string]any) { d["errorMsg"] = "denied" },
		"error-message-alias":    func(d, r map[string]any) { d["errorMessage"] = "denied" },
		"reported-commit":        func(d, r map[string]any) { d["committedRevision"] = json.Number("9223372036854775806") },
		"foreign-node":           func(d, r map[string]any) { d["nodeId"] = "another" },
		"foreign-part":           func(d, r map[string]any) { d["partId"] = "another" },
		"missing-request-node":   func(d, r map[string]any) { delete(r, "nodeId") },
		"append-request":         func(d, r map[string]any) { r["mode"] = "append" },
		"conflicting-outer-mode": func(d, r map[string]any) { d["mode"] = "append" },
		"foreign-page":           func(d, r map[string]any) { r["pageId"] = "another" },
		"missing-result":         func(d, r map[string]any) { delete(d, "resultJson") },
		"object-result":          func(d, r map[string]any) { d["resultJson"] = map[string]any{"mode": "overwrite"} },
		"trailing-result":        func(d, r map[string]any) { d["resultJson"] = d["resultJson"].(string) + " {}" },
		"duplicate-result-key":   func(d, r map[string]any) { d["resultJson"] = `{"mode":"overwrite","mode":"overwrite"}` },
		"malformed-result":       func(d, r map[string]any) { d["resultJson"] = "{" },
		"malformed-nodes":        func(d, r map[string]any) { r["nodes"] = "{" },
		"null-nodes":             func(d, r map[string]any) { r["nodes"] = "null" },
		"duplicate-node-key":     func(d, r map[string]any) { r["nodes"] = `[{"id":"input-1","id":"input-1"}]` },
		"foreign-map":            func(d, r map[string]any) { r["nodes"] = `[{"id":"another"}]` },
		"missing-created-count":  func(d, r map[string]any) { r["nodes"] = "[]" },
	}
	for _, key := range []string{"message", "mode", "pageId", "createdNodeIds", "idMap", "deletedNodeCount"} {
		cases["missing-"+key] = func(d, r map[string]any) {
			var result map[string]any
			_ = json.Unmarshal([]byte(d["resultJson"].(string)), &result)
			delete(result, key)
			encoded, _ := json.Marshal(result)
			d["resultJson"] = string(encoded)
		}
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			data, request := legacyGatewayFixture()
			mutate(data, request)
			if _, ok := LegacyGatewayResponse(data, EmbeddedUpdateTool, request); ok {
				t.Fatal("ambiguous receipt accepted as legacy")
			}
			if _, err := NormalizeWriteReceipt(data, EmbeddedUpdateTool, request); err == nil {
				t.Fatal("unsupported receipt bypassed native guard")
			}
		})
	}
	data, request := legacyGatewayFixture()
	if _, ok := LegacyGatewayResponse(data, StandaloneUpdateTool, request); ok {
		t.Fatal("DOC placeholder admitted for standalone")
	}
	for _, wrapped := range []map[string]any{
		{"success": false, "content": data},
		{"success": true, "writeReceipt": map[string]any{"status": "UNKNOWN"}, "result": data},
	} {
		if _, ok := LegacyGatewayResponse(wrapped, EmbeddedUpdateTool, request); ok {
			t.Fatal("conflicting wrapper accepted")
		}
	}
}
