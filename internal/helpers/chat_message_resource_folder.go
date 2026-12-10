// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package helpers

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strings"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
)

// IM-906 文件夹浏览的参数校验、URL 归一化及统一结果整形。
const (
	MessageResourceFolderToolName  = "list_message_resource_folder"
	messageResourceFolderServerID  = "im"
	messageResourceFolderOperation = messageResourceFolderServerID + "/" + MessageResourceFolderToolName
)

// newMessageResourceFolderPartialData 是 output.NewPartialData 的包内 seam，
// 仅用于单测注入 partial 纪律违例、覆盖防御分支（跟随 feed_shortcuts 惯例）。
var newMessageResourceFolderPartialData = output.NewPartialData

// NormalizeMessageResourceFolderTarget 把钉盘文件夹 URL 归一化为 dentryUuid。
// 仅识别确定形态：查询参数里的 dentryUuid/fileId/folderId/nodeId，以及路径中
// folder/folders 段的下一跳，以及 /i/nodes/<dentryUuid>。spaceId 不是 dentryUuid，
// 刻意不作为归一化来源。
// 非 URL 原样返回；解析不到时把原值原样透传给服务端，由服务端报明确错误。
func NormalizeMessageResourceFolderTarget(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	parsed, err := url.Parse(raw)
	if err != nil || (parsed.Scheme == "" && parsed.Host == "") {
		return raw
	}
	for _, key := range []string{"dentryUuid", "fileId", "folderId", "nodeId"} {
		if value := strings.TrimSpace(parsed.Query().Get(key)); value != "" {
			return value
		}
	}
	if rest, ok := strings.CutPrefix(parsed.Path, "/i/nodes/"); ok {
		nodeID, _, _ := strings.Cut(rest, "/")
		if value := strings.TrimSpace(nodeID); value != "" {
			return value
		}
	}
	segments := strings.Split(strings.Trim(parsed.Path, "/"), "/")
	for index, segment := range segments {
		if index+1 >= len(segments) {
			break
		}
		switch segment {
		case "folder", "folders":
			if value := strings.TrimSpace(segments[index+1]); value != "" {
				return value
			}
		}
	}
	return raw
}

// MessageResourceFolderArgs 装配必填 folder，显式下发 recursive（默认 false）。
func MessageResourceFolderArgs(folder string, recursive bool) map[string]any {
	return map[string]any{"folder": strings.TrimSpace(folder), "recursive": recursive}
}

// UnwrapMessageResourceFolderPayload 解开 MCP 响应常见的 result/data 包装层，
// 定位携带 complete 的业务对象；无法识别时原样透传，由上层契约字段自证。
func UnwrapMessageResourceFolderPayload(data map[string]any) map[string]any {
	if data == nil {
		return map[string]any{}
	}
	if _, ok := data["complete"]; ok {
		return data
	}
	for _, key := range []string{"result", "data"} {
		if nested, ok := data[key].(map[string]any); ok {
			if _, hasComplete := nested["complete"]; hasComplete {
				return nested
			}
		}
	}
	return data
}

// MessageResourceFolderFile 是文件夹树中一个可下载的文件节点。Dir 是从根文件夹
// 到该文件父目录的原始名称段（服务端返回、未经清洗），调用方落盘前必须自行清洗。
type MessageResourceFolderFile struct {
	FileID string
	Name   string
	Dir    []string
}

// MessageResourceFolderExpansion 是一次递归浏览展开后的扁平文件清单。
// Complete=false 表示服务端快照不完整（预算/深度截断或节点错误）或存在
// 未展开的子目录，调用方不得把它当作完整文件夹内容。
type MessageResourceFolderExpansion struct {
	RootID     string
	RootName   string
	Files      []MessageResourceFolderFile
	Complete   bool
	StopReason string
	// Incomplete 逐项说明不完整原因（节点错误、未展开目录、截断），供账本披露。
	Incomplete []string
}

// ExpandMessageResourceFolder 把 list_message_resource_folder 的递归快照展开为
// 文件清单。只有载荷带 root.fileId 且 children 为数组时才认定为文件夹；
// 其余形态返回 ok=false，调用方应保留原始下载错误，不得把普通文件误判为文件夹。
func ExpandMessageResourceFolder(data map[string]any) (MessageResourceFolderExpansion, bool) {
	payload := UnwrapMessageResourceFolderPayload(data)
	root, _ := payload["root"].(map[string]any)
	rootID := resourceFolderStringValue(root["fileId"])
	children, isList := payload["children"].([]any)
	if rootID == "" || !isList {
		return MessageResourceFolderExpansion{}, false
	}
	expansion := MessageResourceFolderExpansion{
		RootID:     rootID,
		RootName:   resourceFolderStringValue(root["name"]),
		Complete:   payload["complete"] == true,
		StopReason: resourceFolderStringValue(payload["stopReason"]),
	}
	if !expansion.Complete {
		reason := expansion.StopReason
		if reason == "" {
			reason = "unknown"
		}
		expansion.Incomplete = append(expansion.Incomplete, "文件夹浏览不完整 stopReason="+reason)
	}
	for _, failure := range messageResourceFolderPartialFailures(payload) {
		expansion.Incomplete = append(expansion.Incomplete, failure.ID+": "+failure.Error.Message)
	}
	expandMessageResourceFolderNodes(children, nil, 0, &expansion)
	return expansion, true
}

// maxMessageResourceFolderDepth 只防御畸形或循环载荷；服务端自身另有深度预算。
const maxMessageResourceFolderDepth = 64

func expandMessageResourceFolderNodes(nodes []any, dir []string, depth int, expansion *MessageResourceFolderExpansion) {
	for _, item := range nodes {
		node, ok := item.(map[string]any)
		if !ok {
			continue
		}
		fileID := resourceFolderStringValue(node["fileId"])
		name := resourceFolderStringValue(node["name"])
		if name == "" {
			name = fileID
		}
		switch resourceFolderStringValue(node["type"]) {
		case "file":
			if fileID == "" {
				expansion.Complete = false
				expansion.Incomplete = append(expansion.Incomplete, "文件节点缺少 fileId: "+strings.Join(append(append([]string{}, dir...), name), "/"))
				continue
			}
			expansion.Files = append(expansion.Files, MessageResourceFolderFile{
				FileID: fileID, Name: name, Dir: append([]string(nil), dir...),
			})
		case "folder":
			childPath := append(append([]string(nil), dir...), name)
			children, expanded := node["children"].([]any)
			if !expanded || depth+1 >= maxMessageResourceFolderDepth {
				expansion.Complete = false
				expansion.Incomplete = append(expansion.Incomplete, "子目录未展开: "+strings.Join(childPath, "/"))
				continue
			}
			if node["childrenComplete"] == false {
				expansion.Complete = false
				expansion.Incomplete = append(expansion.Incomplete, "子目录内容不完整: "+strings.Join(childPath, "/"))
			}
			expandMessageResourceFolderNodes(children, childPath, depth+1, expansion)
		}
	}
}

// MessageResourceFolderCommandResult 按契约映射结果 outcome：
// complete=true → success；complete=false 且服务端 errors 非空 → partial
// （统一 partial 信封，已获取快照进 succeeded，服务端 errors 逐项进 failed，
// 不吞错误）；complete=false 且 errors 为空即纯预算/深度截断 → success，
// 快照原样透出并保留 truncated/stopReason 完整性披露（partial 纪律要求
// 存在失败或未知项，纯截断不属于失败，见 unified-command-framework-2.0 §3）。
// 其余既未声明 complete 又未披露截断且无错误明细的载荷不符合契约、无法自证，
// 按 failure 整体透出，不伪装成 partial/success。
// 整体调用失败由调用方把 MCP 错误原样返回，走 failure。
func MessageResourceFolderCommandResult(payload map[string]any) output.CommandResult {
	if payload == nil {
		payload = map[string]any{}
	}
	if payload["complete"] == true {
		return output.Success(payload)
	}
	failed := messageResourceFolderPartialFailures(payload)
	if len(failed) == 0 && payload["truncated"] != true {
		return output.Failure(&output.ErrorInfo{
			Type:      "api",
			Subtype:   "resource_folder_payload_invalid",
			Message:   "MCP 响应缺少 complete 字段且未披露截断或节点错误，结果无法映射",
			Operation: messageResourceFolderOperation,
			Origin:    "mcp",
		})
	}
	if len(failed) == 0 {
		return output.Success(payload)
	}
	partial, err := newMessageResourceFolderPartialData(1+len(failed), []any{payload}, failed, nil)
	if err != nil {
		// 本函数内构造的 total/succeeded/failed 必然满足 partial 三通道纪律；
		// 该分支只防御 output 包契约变化，参照 devapp 降级为 failure 信封。
		return output.Failure(&output.ErrorInfo{Type: "internal", Message: err.Error()})
	}
	return output.Partial(partial)
}

// messageResourceFolderPartialFailures 把服务端 NodeError 明细映射为统一
// partial 的 failed 通道；id 由 fileId+stage 组成，重复时追加序号保持可识别。
func messageResourceFolderPartialFailures(payload map[string]any) []output.PartialFailedEntry {
	raw, _ := payload["errors"].([]any)
	entries := make([]output.PartialFailedEntry, 0, len(raw))
	seen := map[string]int{}
	for _, item := range raw {
		node, ok := item.(map[string]any)
		if !ok {
			continue
		}
		fileID := resourceFolderStringValue(node["fileId"])
		stage := resourceFolderStringValue(node["stage"])
		code := resourceFolderStringValue(node["errorCode"])
		message := resourceFolderStringValue(node["errorMsg"])
		id := "node:" + stage
		if fileID != "" {
			id += ":" + fileID
		}
		count := seen[id]
		seen[id] = count + 1
		if count > 0 {
			id = fmt.Sprintf("%s:%d", id, count)
		}
		info := &output.ErrorInfo{
			Type:         "api",
			Subtype:      "resource_folder_node_error",
			Message:      message,
			UpstreamCode: code,
			Operation:    messageResourceFolderOperation,
			Origin:       "mcp",
		}
		if info.Message == "" {
			info.Message = "下层节点读取失败且未返回错误说明"
		}
		entries = append(entries, output.PartialFailedEntry{ID: id, Error: info})
	}
	return entries
}

func resourceFolderStringValue(value any) string {
	if text, ok := value.(string); ok {
		return strings.TrimSpace(text)
	}
	return ""
}

// MessageResourceFolderResultSchema 返回文件夹浏览的 reviewed Result
// data_schema（描述信封 data 业务值，不重复框架外层信封字段）。
func MessageResourceFolderResultSchema() json.RawMessage {
	folderRef := map[string]any{
		"type":        "object",
		"description": "定位到的钉盘文件夹引用",
		"properties": map[string]any{
			"fileId":  map[string]any{"type": "string", "description": "文件夹 dentryUuid"},
			"name":    map[string]any{"type": "string", "description": "文件夹显示名称"},
			"spaceId": map[string]any{"type": "string", "description": "所属钉盘空间 ID"},
		},
		"required": []string{"fileId"}, "additionalProperties": true,
	}
	nodeError := map[string]any{
		"type":        "object",
		"description": "单个节点的尽力而为失败明细",
		"properties": map[string]any{
			"fileId":    map[string]any{"type": "string", "description": "失败节点的 dentryUuid"},
			"stage":     map[string]any{"type": "string", "enum": []string{"list"}, "description": "失败阶段"},
			"errorCode": map[string]any{"type": "string", "description": "服务端错误码"},
			"errorMsg":  map[string]any{"type": "string", "description": "服务端错误说明"},
		},
		"required": []string{"stage"}, "additionalProperties": true,
	}
	folderNode := map[string]any{
		"type":        "object",
		"description": "文件夹树中的一个节点（folder 或 file）",
		"properties": map[string]any{
			"fileId":                map[string]any{"type": "string", "description": "节点 dentryUuid"},
			"name":                  map[string]any{"type": "string", "description": "节点显示名称"},
			"type":                  map[string]any{"type": "string", "enum": []string{"folder", "file"}, "description": "节点类型"},
			"size":                  map[string]any{"type": "integer", "description": "文件字节大小；文件夹缺省"},
			"updatedAt":             map[string]any{"type": "integer", "description": "毫秒时间戳，可得时返回"},
			"childrenCount":         map[string]any{"type": "integer", "description": "仅 folder 节点：当前用户可见直接子项数；尽力而为，不可得缺省"},
			"childrenCountComplete": map[string]any{"type": "boolean", "description": "childrenCount 是否可信"},
			"children": map[string]any{
				"type": "array", "description": "仅 recursive=true 且该节点被展开时存在；空目录为 []",
				"items": map[string]any{"type": "object", "description": "递归子节点，结构与本节点一致"},
			},
			"childrenComplete": map[string]any{"type": "boolean", "description": "该节点子树是否完整；失败或未展开目录为 false"},
		},
		"required": []string{"fileId", "type"}, "additionalProperties": true,
	}
	browse := map[string]any{
		"type":        "object",
		"description": "一次文件夹浏览快照：complete/truncated/stopReason/limits/errors 原样披露完整性",
		"properties": map[string]any{
			"root": map[string]any{
				"type": "object", "description": "目标文件夹",
				"properties": folderRef["properties"], "required": folderRef["required"], "additionalProperties": true,
			},
			"children": map[string]any{
				"type": "array", "description": "一层子项（recursive=false）或递归树根的子项（recursive=true）",
				"items": folderNode,
			},
			"complete":   map[string]any{"type": "boolean", "description": "主体内容是否完整"},
			"truncated":  map[string]any{"type": "boolean", "description": "是否因预算、深度或错误截断"},
			"stopReason": map[string]any{"type": "string", "enum": []string{"none", "budget", "depth", "error"}, "description": "不完整原因"},
			"limits": map[string]any{
				"type": "object", "description": "服务端递归预算",
				"properties": map[string]any{
					"maxDepth": map[string]any{"type": "integer", "description": "最大递归深度"},
					"maxNodes": map[string]any{"type": "integer", "description": "最大节点数"},
				},
				"additionalProperties": true,
			},
			"errors": map[string]any{"type": "array", "description": "部分失败明细", "items": nodeError},
		},
		"required": []string{"complete"}, "additionalProperties": true,
	}
	partialEnvelope := map[string]any{
		"type":        "object",
		"description": "统一 partial 信封：complete=false 时保留已获取快照并逐项登记失败",
		"properties": map[string]any{
			"total": map[string]any{"type": "integer", "minimum": 1, "description": "处理单元总数"},
			"succeeded": map[string]any{
				"type": "array", "minItems": 1, "description": "已获取并校验的浏览快照，含 complete/truncated/stopReason/limits/errors",
				"items": browse,
			},
			"failed": map[string]any{
				"type": "array", "description": "失败的处理单元",
				"items": map[string]any{
					"type": "object", "description": "统一 partial 失败条目",
					"properties": map[string]any{
						"id":    map[string]any{"type": "string", "description": "失败节点标识 node:<stage>:<fileId>"},
						"error": map[string]any{"type": "object", "description": "框架 ErrorInfo 失败明细"},
					},
					"required": []string{"id"}, "additionalProperties": true,
				},
			},
			"unknown": map[string]any{
				"type": "array", "description": "本命令只读，不产生终态不明条目，始终为空数组",
				"items": map[string]any{"type": "object"},
			},
		},
		"required": []string{"total", "succeeded", "failed", "unknown"}, "additionalProperties": false,
	}
	// This declaration contains only fixed JSON-safe maps, slices and scalar
	// values. NormalizeResultSpec still validates the complete result contract.
	schema, _ := json.Marshal(map[string]any{
		"type":        "object",
		"description": "消息资源文件夹浏览结果：完整浏览或统一 partial 信封",
		"oneOf":       []any{browse, partialEnvelope},
	})
	return schema
}

// MessageResourceFolderSensitivePaths 返回文件夹浏览的敏感字段路径。
func MessageResourceFolderSensitivePaths() []string {
	return []string{
		"root.fileId", "root.name",
		"children.fileId", "children.name",
		"children.children.fileId", "children.children.name",
		"succeeded.root.fileId", "succeeded.root.name",
		"succeeded.children.fileId", "succeeded.children.name",
		"succeeded.children.children.fileId", "succeeded.children.children.name",
	}
}
