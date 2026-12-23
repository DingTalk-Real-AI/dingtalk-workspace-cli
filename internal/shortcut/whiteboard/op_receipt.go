// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0

package whiteboard

import (
	"maps"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/shortcut"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/shortcut/responsecheck"
	whiteboardcore "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/whiteboard"
)

// A validated APPLIED provider receipt still goes through the Shortcut's own
// ID/property/count checks, once, at the ACK's actual version. Never read latest.
func verifyOPWhiteboardUpdate(rt *shortcut.RuntimeContext, target map[string]any, parsed *parsedUpdate, receipt *whiteboardcore.WriteReceipt) (map[string]any, error) {
	args := map[string]any{"nodeId": target["nodeId"], "revision": receipt.Committed}
	tool := toolQueryStandalone
	if target["partId"] != nil {
		tool, args["partId"] = toolQuery, target["partId"]
	} else {
		args["view"], args["pageId"] = "page", receipt.Data["pageId"]
	}
	data, err := rt.CallMCPData(serverWhiteboard, tool, args)
	if err != nil {
		return nil, receipt.Failure("readback_failed", err)
	}
	data = whiteboardcore.ServicePayload(data)
	if err := whiteboardcore.RequireQueryRevision(whiteboardcore.Call{Tool: tool, Args: args}, data); err != nil {
		return nil, receipt.Failure("readback_failed", err)
	}
	if data["nodeId"] != args["nodeId"] || target["partId"] != nil && data["partId"] != args["partId"] {
		return nil, receipt.Failure("readback_identity_mismatch", responsecheck.Error(serverWhiteboard+"/"+tool, "readback_identity_mismatch", "精确版本读回目标身份不一致"))
	}
	var projected map[string]any
	if tool == toolQuery {
		projected, err = projectWhiteboardQuery(data, rt.Str("node"), rt.Str("part-id"))
	} else {
		projected, err = projectStandaloneWhiteboardQueryResult(data, args, !parsed.Overwrite)
	}
	if err != nil {
		return nil, receipt.Failure("readback_failed", err)
	}
	idMap := make(map[string]string)
	for key, value := range receipt.Data["idMap"].(map[string]any) {
		idMap[key] = value.(string)
	}
	verification := projected
	// Embedded queries return all pages of the part. Created IDs must occur on
	// the receipt's actual page, not merely somewhere in the same document.
	if tool == toolQuery {
		source := projected["source"].(map[string]any)
		found := map[string]bool{}
		pageFound := false
		var targetPage map[string]any
		for _, raw := range source["pages"].([]any) {
			page := raw.(map[string]any)
			if page["id"] == receipt.Data["pageId"] {
				pageFound = true
				targetPage = page
				for _, rawNode := range page["nodes"].([]any) {
					found[rawNode.(map[string]any)["id"].(string)] = true
				}
			}
		}
		if !pageFound {
			return nil, receipt.Failure("readback_page_mismatch", responsecheck.Error(serverWhiteboard+"/"+tool, "readback_page_mismatch", "读回缺少提交回执的目标页"))
		}
		for _, id := range idMap {
			if !found[id] {
				return nil, receipt.Failure("readback_page_mismatch", responsecheck.Error(serverWhiteboard+"/"+tool, "readback_page_mismatch", "创建节点不在提交回执的目标页"))
			}
		}
		// DOC queries return every page in the part. Validate overwrite counts
		// on the receipt's page while preserving the complete query projection.
		scopedSource := maps.Clone(source)
		scopedSource["pages"] = []any{targetPage}
		verification = maps.Clone(projected)
		verification["source"] = scopedSource
	}
	if err := verifyWhiteboardUpdate(parsed, verification, idMap); err != nil {
		return nil, receipt.Failure("readback_failed", err)
	}
	publicReceipt := maps.Clone(receipt.Data)
	// The Java serializer hint is transport metadata, outside the public
	// Result contract. Keep the original receipt intact for audit evidence.
	delete(publicReceipt, "class")
	result := map[string]any{"nodeId": target["nodeId"], "mode": target["mode"], "previousRevision": receipt.Previous,
		"committedRevision": receipt.Committed, "verifiedRevision": receipt.Committed, "guid": receipt.Data["guid"],
		"verified": true, "verifiedNodeCount": len(parsed.Nodes), "summary": projected["summary"], "receipt": publicReceipt}
	for _, key := range []string{"partId", "pageId", "requestId"} {
		if value, present := receipt.Data[key]; present {
			result[key] = value
		}
	}
	return result, nil
}
