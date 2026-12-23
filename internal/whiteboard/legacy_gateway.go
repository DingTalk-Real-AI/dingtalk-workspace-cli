// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0

package whiteboard

import (
	"encoding/json"
	"io"
	"maps"
	"reflect"
	"strings"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/jsonutil"
)

// LegacyGatewayResponse removes only the published legacy DOC gateway's
// {createdNodeIds:null} placeholder after validating its independent resultJson
// acknowledgement. It never supplies OP proof or admits an empty/partial OP ACK.
func LegacyGatewayResponse(data map[string]any, tool string, request map[string]any) (map[string]any, bool) {
	if tool != EmbeddedUpdateTool || request["mode"] != "overwrite" {
		return nil, false
	}
	envelope := data
	if content, ok := data["content"].(map[string]any); ok {
		for _, key := range []string{"success", "errorCode", "errorMsg", "errorMessage"} {
			if value, present := data[key]; present && !reflect.DeepEqual(value, content[key]) {
				return nil, false
			}
		}
		envelope = content
	}
	body := ServicePayload(envelope)
	placeholder, ok := body["writeReceipt"].(map[string]any)
	if !ok || len(placeholder) != 1 {
		return nil, false
	}
	if value, present := placeholder["createdNodeIds"]; !present || value != nil {
		return nil, false
	}
	for _, outer := range []map[string]any{data, envelope} {
		if value, present := outer["writeReceipt"]; present && !reflect.DeepEqual(value, placeholder) {
			return nil, false
		}
	}
	if envelope["success"] != true {
		return nil, false
	}
	headers := []map[string]any{envelope, body}
	if inner, ok := envelope["result"].(map[string]any); ok {
		if value, present := inner["success"]; present && value != true {
			return nil, false
		}
		headers = append(headers, inner)
	}
	for _, value := range headers {
		if code := value["errorCode"]; code != nil && code != "" && code != "0" {
			return nil, false
		}
		for _, key := range []string{"errorMsg", "errorMessage", "committedRevision", "verifiedRevision", "guid", "receiptVersion", "status"} {
			if field := value[key]; field != nil && field != "" {
				return nil, false
			}
		}
	}
	for _, key := range []string{"nodeId", "partId"} {
		if !receiptText(request[key]) || body[key] != request[key] {
			return nil, false
		}
	}
	if mode, present := body["mode"]; present && mode != request["mode"] {
		return nil, false
	}
	encoded, ok := body["resultJson"].(string)
	if !ok || jsonutil.RejectDuplicateObjectKeys([]byte(encoded)) != nil {
		return nil, false
	}
	decoder := json.NewDecoder(strings.NewReader(encoded))
	decoder.UseNumber()
	var result map[string]any
	var extra any
	if decoder.Decode(&result) != nil || decoder.Decode(&extra) != io.EOF || result["mode"] != "overwrite" || !receiptText(result["pageId"]) {
		return nil, false
	}
	for _, key := range []string{"receiptVersion", "status", "guid", "committedRevision", "verifiedRevision"} {
		if field := result[key]; field != nil {
			return nil, false
		}
	}
	if page, present := request["pageId"]; present && page != result["pageId"] {
		return nil, false
	}
	message, present := result["message"]
	if !present {
		message = body["message"]
	}
	if !receiptText(message) {
		return nil, false
	}
	var nodes []struct {
		ID string `json:"id"`
	}
	input, ok := request["nodes"].(string)
	if !ok || jsonutil.RejectDuplicateObjectKeys([]byte(input)) != nil || json.Unmarshal([]byte(input), &nodes) != nil || nodes == nil {
		return nil, false
	}
	created, ok := result["createdNodeIds"].([]any)
	ids, mapOK := result["idMap"].(map[string]any)
	if !ok || !mapOK || len(created) != len(nodes) || len(ids) != len(nodes) {
		return nil, false
	}
	seen := map[string]bool{}
	for index, node := range nodes {
		id, ok := created[index].(string)
		if !ok || !receiptText(id) || !receiptText(node.ID) || seen[id] || ids[node.ID] != id {
			return nil, false
		}
		seen[id] = true
	}
	if _, ok := receiptRevision(result["deletedNodeCount"]); !ok {
		return nil, false
	}
	// Remove the gateway artifact without mutating the original transport data
	// or legacy resultJson. The normal legacy verifier still checks readback.
	out := maps.Clone(envelope)
	if result, ok := envelope["result"].(map[string]any); ok {
		result = maps.Clone(result)
		delete(result, "writeReceipt")
		out["result"] = result
	} else {
		delete(out, "writeReceipt")
	}
	if _, wrapped := data["content"].(map[string]any); wrapped {
		wrapped := maps.Clone(data)
		wrapped["content"] = out
		return wrapped, true
	}
	return out, true
}
