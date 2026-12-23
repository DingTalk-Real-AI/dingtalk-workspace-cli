// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0

package whiteboard

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

// Legacy McpWhiteboardUpdateResult exposes message beside resultJson. State's
// structural result need not repeat that description inside resultJson.
func TestCrossPlatformCoverageWhiteboardLegacyDOCOuterMessage(t *testing.T) {
	for _, mode := range []string{"append", "overwrite", "clear"} {
		for _, fault := range []string{"", "missing-result", "missing-map", "missing-message", "null-message", "invalid-message", "wrong-readback"} {
			t.Run(mode+"/"+fault, func(t *testing.T) {
				wireMode := mode
				if mode == "clear" {
					wireMode = "overwrite"
				}
				nodes, actual := `[{"id":"n1","type":"group","x":10}]`, `[{"id":"real-1","type":"group","x":10}]`
				ids, realIDs := []string{"n1"}, []string{"real-1"}
				if mode == "clear" {
					nodes, actual, ids, realIDs = "[]", "[]", []string{}, []string{}
				}
				var write map[string]any
				if err := json.Unmarshal([]byte(validWhiteboardUpdateResponse(wireMode, ids, realIDs, 0)), &write); err != nil {
					t.Fatal(err)
				}
				var result map[string]any
				if err := json.Unmarshal([]byte(write["resultJson"].(string)), &result); err != nil {
					t.Fatal(err)
				}
				delete(result, "message")
				write["message"] = "Whiteboard updated successfully."
				switch fault {
				case "missing-map":
					delete(result, "idMap")
				case "missing-message":
					delete(write, "message")
				case "null-message":
					result["message"] = nil
				case "invalid-message":
					result["message"] = 1
				case "wrong-readback":
					if mode == "clear" {
						actual = `[{"id":"leftover","type":"group"}]`
					} else {
						actual = `[{"id":"real-1","type":"group","x":11}]`
					}
				}
				body, err := json.Marshal(result)
				if err != nil {
					t.Fatal(err)
				}
				write["resultJson"] = string(body)
				if fault == "missing-result" {
					delete(write, "resultJson")
				}
				body, err = json.Marshal(map[string]any{"success": true, "result": write})
				if err != nil {
					t.Fatal(err)
				}
				caller := &whiteboardCoverageCaller{responses: map[string][]string{
					toolUpdate: {string(body)}, toolQuery: {validWhiteboardQueryResponse(actual)},
				}}
				source := fmt.Sprintf(`{"overwrite":%t,"source":{"schemaVersion":"1.0","catalogVersion":"dml-v1","nodes":%s}}`, mode != "append", nodes)
				out, err := runWhiteboardCoverageOutput(t, Update, caller, "", "--node", "doc", "--part-id", "part", "--source", source, "--yes")
				wantCalls := 1
				if fault == "" || fault == "wrong-readback" {
					wantCalls = 2
				}
				if len(caller.calls) != wantCalls || caller.calls[0].tool != toolUpdate {
					t.Fatalf("unexpected calls or write replay: %#v, err=%v", caller.calls, err)
				}
				if fault != "" {
					if err == nil {
						t.Fatalf("invalid legacy write accepted: %s", out)
					}
					return
				}
				if err != nil {
					t.Fatal(err)
				}
				var envelope struct {
					Data map[string]any `json:"data"`
				}
				if err := json.Unmarshal(out, &envelope); err != nil {
					t.Fatal(err)
				}
				if envelope.Data["verified"] != true || envelope.Data["receipt"].(map[string]any)["message"] != write["message"] || strings.Contains(string(out), "APPLIED") || envelope.Data["verifiedRevision"] != nil || envelope.Data["guid"] != nil {
					t.Fatalf("legacy result lost or promoted to native proof: %s", out)
				}
			})
		}
	}
}

func TestCrossPlatformCoverageWhiteboardLegacyStandaloneServiceResultReadback(t *testing.T) {
	for _, mode := range []string{"append", "overwrite", "clear"} {
		for _, status := range []string{"success", "outer-failure", "outer-error"} {
			t.Run(mode+"/"+status, func(t *testing.T) {
				wireMode := mode
				if mode == "clear" {
					wireMode = "overwrite"
				}
				nodes, actual := `[{"id":"n1","type":"group","x":10}]`, `[{"id":"real-1","type":"group","x":10}]`
				ids, realIDs := []string{"n1"}, []string{"real-1"}
				if mode == "clear" {
					nodes, actual, ids, realIDs = "[]", "[]", []string{}, []string{}
				}
				var read map[string]any
				if err := json.Unmarshal([]byte(validStandaloneWhiteboardQueryResponse("board", "page", 13, actual)), &read); err != nil {
					t.Fatal(err)
				}
				wrapped := map[string]any{"success": true, "result": read}
				if status == "outer-failure" {
					wrapped["success"] = false
				}
				if status == "outer-error" {
					wrapped["errorMsg"] = "read denied"
				}
				body, err := json.Marshal(wrapped)
				if err != nil {
					t.Fatal(err)
				}
				caller := &whiteboardCoverageCaller{responses: map[string][]string{
					toolUpdateStandalone: {validStandaloneWhiteboardUpdateResponse("board", wireMode, 12, 13, ids, realIDs, 0)},
					toolQueryStandalone:  {string(body)},
				}}
				source := fmt.Sprintf(`{"overwrite":%t,"source":{"schemaVersion":"1.0","catalogVersion":"dml-v1","nodes":%s}}`, mode != "append", nodes)
				out, err := runWhiteboardCoverageOutput(t, Update, caller, "", "--node", "board", "--expected-revision", "12", "--request-id", "legacy-request", "--page-id", "page-1", "--source", source, "--yes")
				if len(caller.calls) != 2 || caller.calls[1].tool != toolQueryStandalone {
					t.Fatalf("not one write and one read: %#v, err=%v", caller.calls, err)
				}
				if status != "success" {
					if err == nil || !strings.Contains(err.Error(), "读回校验失败") {
						t.Fatalf("outer failure lost: %s, err=%v", out, err)
					}
					return
				}
				if err != nil {
					t.Fatal(err)
				}
				var envelope struct {
					Data map[string]any `json:"data"`
				}
				if err := json.Unmarshal(out, &envelope); err != nil {
					t.Fatal(err)
				}
				if envelope.Data["verified"] != true || envelope.Data["committedRevision"] != float64(13) || envelope.Data["requestId"] != "legacy-request" || envelope.Data["verifiedRevision"] != nil || strings.Contains(string(out), "APPLIED") {
					t.Fatalf("legacy receipt lost or promoted: %s", out)
				}
			})
		}
	}
}

func TestCrossPlatformCoverageWhiteboardLegacyGatewayPlaceholderReadback(t *testing.T) {
	for _, scenario := range []string{"overwrite", "clear", "wrong-readback", "unknown-with-legacy"} {
		t.Run(scenario, func(t *testing.T) {
			nodes, actual := `[{"id":"input-1","type":"group","x":10}]`, `[{"id":"real-1","type":"group","x":10}]`
			inputIDs, realIDs := []string{"input-1"}, []string{"real-1"}
			if scenario == "clear" {
				nodes, actual, inputIDs, realIDs = "[]", "[]", []string{}, []string{}
			}
			if scenario == "wrong-readback" {
				actual = `[{"id":"real-1","type":"group","x":999}]`
			}
			var write map[string]any
			if err := json.Unmarshal([]byte(validWhiteboardUpdateResponse("overwrite", inputIDs, realIDs, 2)), &write); err != nil {
				t.Fatal(err)
			}
			var legacy map[string]any
			_ = json.Unmarshal([]byte(write["resultJson"].(string)), &legacy)
			legacy["pageId"] = "page-1"
			encoded, _ := json.Marshal(legacy)
			write["resultJson"] = string(encoded)
			placeholder := map[string]any{"createdNodeIds": nil}
			if scenario == "unknown-with-legacy" {
				placeholder["status"] = "UNKNOWN"
			}
			write["writeReceipt"] = placeholder
			body, _ := json.Marshal(write)
			caller := &whiteboardCoverageCaller{responses: map[string][]string{
				toolUpdate: {string(body)}, toolQuery: {validWhiteboardQueryResponse(actual)},
			}}
			source := fmt.Sprintf(`{"overwrite":true,"source":{"schemaVersion":"1.0","catalogVersion":"dml-v1","nodes":%s}}`, nodes)
			out, err := runWhiteboardCoverageOutput(t, Update, caller, "", "--node", "doc", "--part-id", "part", "--source", source, "--yes")
			wantCalls := 2
			if scenario == "unknown-with-legacy" {
				wantCalls = 1
			}
			if len(caller.calls) != wantCalls || caller.calls[0].tool != toolUpdate {
				t.Fatalf("write replayed or unexpected read: %#v %v", caller.calls, err)
			}
			if scenario == "wrong-readback" || scenario == "unknown-with-legacy" {
				if err == nil {
					t.Fatalf("unverified result became success: %s", out)
				}
				return
			}
			if err != nil || strings.Contains(string(out), "APPLIED") || strings.Contains(string(out), "verifiedRevision") || strings.Contains(string(out), "writeReceipt") {
				t.Fatalf("legacy receipt lost or promoted: %s %v", out, err)
			}
		})
	}
}
