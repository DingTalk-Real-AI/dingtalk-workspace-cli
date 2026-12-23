package chat

import (
	"fmt"
	"strings"

	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/helpers"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/shortcut"
)

// Only leaves enter the existing safe, flat download path. Count incomplete
// listings as failed work so a successful subset cannot imply completeness.
func expandResourceFolders(rt *shortcut.RuntimeContext, refs []map[string]any, seen map[string]bool) (files, failures []map[string]any, cause error, duplicates int) {
	failures = []map[string]any{}
	for _, ref := range refs {
		if ref["resourceType"] != "folder" {
			files = append(files, ref)
			continue
		}
		id := ref["resourceId"].(string)
		data, err := rt.CallMCPData("im", helpers.MessageResourceFolderToolName, helpers.MessageResourceFolderArgs(id, true))
		snapshot := helpers.UnwrapMessageResourceFolderPayload(data)
		if err == nil {
			var children []map[string]any
			children, err = folderFiles(snapshot)
			for _, child := range children {
				key := "fileid\x00" + child["resourceId"].(string)
				if seen[key] {
					duplicates++
					continue
				}
				seen[key] = true
				files = append(files, child)
			}
			nodeErrors, _ := snapshot["errors"].([]any)
			if err == nil && (len(nodeErrors) > 0 || snapshot["complete"] != true || snapshot["truncated"] == true) {
				err = apperrors.NewAPI(fmt.Sprintf("文件夹展开不完整 (stopReason=%v)", snapshot["stopReason"]))
			}
		}
		if err != nil {
			if cause == nil {
				cause = err
			}
			failure := map[string]any{
				"stage": "folder-list", "resourceId": id, "resourceType": "folder", "error": err.Error(),
				"truncated": snapshot["truncated"], "stopReason": snapshot["stopReason"],
			}
			if nodes, ok := snapshot["errors"].([]any); ok && len(nodes) > 0 {
				var details []map[string]any
				for _, raw := range nodes {
					if node, ok := raw.(map[string]any); ok {
						details = append(details, copyChatBusinessFields(node, "fileId", "stage", "errorCode"))
					}
				}
				failure["nodeErrors"] = details
			}
			failures = append(failures, failure)
		}
	}
	return files, failures, cause, duplicates
}

func folderFiles(snapshot map[string]any) ([]map[string]any, error) {
	var files []map[string]any
	var failure error
	stack := []map[string]any{snapshot}
	for len(stack) > 0 {
		last := len(stack) - 1
		nodes, err := StrictChatCollection(stack[last], "children")
		stack = stack[:last]
		if err != nil {
			failure = err
			continue
		}
		for _, node := range nodes {
			id, _ := node["fileId"].(string)
			id = strings.TrimSpace(id)
			switch {
			case node["type"] == "folder":
				stack = append(stack, node)
				if node["childrenComplete"] == false {
					failure = apperrors.NewAPI("子文件夹展开不完整")
				}
			case node["type"] == "file" && id != "":
				files = append(files, map[string]any{"type": "fileId", "resourceId": id, "name": node["name"]})
			default:
				failure = apperrors.NewAPI("文件夹子项缺少文件 ID 或类型未知")
			}
		}
	}
	return files, failure
}
