// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0

package unit_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWhiteboardSkillTopLevelDescriptionsPreserveContainerRouting(t *testing.T) {
	readDescription := func(path string) string {
		t.Helper()
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		parts := strings.SplitN(string(data), "---", 3)
		if len(parts) != 3 {
			t.Fatalf("%s has no YAML front matter", path)
		}
		for _, line := range strings.Split(parts[1], "\n") {
			if strings.HasPrefix(line, "description: ") {
				return strings.TrimPrefix(line, "description: ")
			}
		}
		t.Fatalf("%s has no top-level description", path)
		return ""
	}

	docDescription := readDescription("../../skills/multi/dingtalk-doc/SKILL.md")
	for _, required := range []string{
		"文档内白板卡片容器的插入、定位、删除",
		"白板图形内容创建或修改走 dingtalk-misc",
	} {
		if !strings.Contains(docDescription, required) {
			t.Errorf("dingtalk-doc description missing routing boundary %q", required)
		}
	}
	if strings.Contains(docDescription, "白板走 dingtalk-misc") {
		t.Error("dingtalk-doc description routes whiteboard card containers away from doc")
	}

	miscDescription := readDescription("../../skills/multi/dingtalk-misc/SKILL.md")
	for _, required := range []string{
		"独立白板（白板文件）",
		"文档内嵌白板仅在已有承载文档 nodeId 和 partId 时提供图形内容读写",
		"两类目标相互独立，不互相推断或切换",
		"已有 nodeId 和 partId 的文档内嵌白板图形内容读写",
	} {
		if !strings.Contains(miscDescription, required) {
			t.Errorf("dingtalk-misc description missing embedded-content boundary %q", required)
		}
	}
	if strings.Contains(miscDescription, "独立及文档内嵌白板") {
		t.Error("dingtalk-misc description claims unqualified embedded whiteboard ownership")
	}

	paths := []string{
		"../../skills/multi/dingtalk-misc/SKILL.md",
		"../../skills/multi/dingtalk-misc/references/whiteboard.md",
		"../../skills/multi/dingtalk-shared/references/routing.md",
	}
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		text := string(data)
		for _, forbidden := range []string{
			"没有文档内 `partId` 时默认独立白板",
			"没有 `partId` 时默认独立白板",
			"未提供 `partId` 时默认独立白板",
			"无 part-id，默认独立",
			"独立与文档内嵌白板",
		} {
			if strings.Contains(text, forbidden) {
				t.Errorf("%s conflates independent and embedded targets with %q", path, forbidden)
			}
		}
	}

	whiteboardReference, err := os.ReadFile("../../skills/multi/dingtalk-misc/references/whiteboard.md")
	if err != nil {
		t.Fatal(err)
	}
	for _, required := range []string{
		"### 文档内嵌白板 part 的图形内容",
		"### 独立白板文件",
		"不能把其中一组当作另一组的创建、发现或失败回退流程",
	} {
		if !strings.Contains(string(whiteboardReference), required) {
			t.Errorf("whiteboard reference missing separate-target boundary %q", required)
		}
	}
	if strings.Contains(string(whiteboardReference), "# 新建文档和白板卡片") {
		t.Error("whiteboard content reference must not own embedded card-container creation")
	}
}

func TestWhiteboardProtocolDocumentsLocalAndServerValidationBoundaries(t *testing.T) {
	for _, path := range []string{
		"../../skills/multi/dingtalk-misc/references/whiteboard/open-nodes-v1.md",
	} {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		content := string(data)
		for _, required := range []string{
			"原子 `whiteboard update` 本地预检",
			"`whiteboard +update` 还在调用服务前校验",
			"端点类型/有限坐标", "`nodeRef`", "anchor、marker、routing", "waypoints",
			"本地校验失败不会调用服务", "仍由白板服务完整校验",
			"读回失败不代表未写入", "`data.receipt`", "`dryRun=true/executed=false`",
		} {
			if !strings.Contains(content, required) {
				t.Errorf("%s missing validation boundary %q", path, required)
			}
		}
		for _, stale := range []string{"CLI 只预检", "任一层失败都不会保留部分更新"} {
			if strings.Contains(content, stale) {
				t.Errorf("%s retains misleading validation guarantee %q", path, stale)
			}
		}
	}
}

func TestWhiteboardOperationReferencesPublishValidEnvelopes(t *testing.T) {
	cases := []struct {
		path      string
		overwrite bool
		nodeType  string
	}{
		{"../../skills/multi/dingtalk-misc/references/whiteboard/compose.md", false, "shape"},
		{"../../skills/multi/dingtalk-misc/references/whiteboard/vector.md", false, "vector"},
		{"../../skills/multi/dingtalk-misc/references/whiteboard/replace.md", true, ""},
	}
	for _, tc := range cases {
		t.Run(filepath.Base(tc.path), func(t *testing.T) {
			data, err := os.ReadFile(tc.path)
			if err != nil {
				t.Fatal(err)
			}
			payload := firstJSONFence(t, string(data))
			if payload["overwrite"] != tc.overwrite {
				t.Fatalf("overwrite = %#v, want %t", payload["overwrite"], tc.overwrite)
			}
			source, ok := payload["source"].(map[string]any)
			if !ok || source["schemaVersion"] != "1.0" || source["catalogVersion"] != "dml-v1" {
				t.Fatalf("invalid OpenNodes source envelope: %#v", payload["source"])
			}
			nodes, ok := source["nodes"].([]any)
			if !ok {
				t.Fatalf("source.nodes = %#v, want array", source["nodes"])
			}
			if tc.nodeType == "" {
				if len(nodes) != 0 {
					t.Fatalf("clear envelope nodes = %#v, want empty", nodes)
				}
			} else {
				if len(nodes) == 0 {
					t.Fatal("operation envelope has no nodes")
				}
				for index, rawNode := range nodes {
					node, ok := rawNode.(map[string]any)
					if !ok || strings.TrimSpace(stringValue(node["id"])) == "" || strings.TrimSpace(stringValue(node["type"])) == "" {
						t.Fatalf("source.nodes[%d] must have stable id and type: %#v", index, rawNode)
					}
				}
				node, _ := nodes[0].(map[string]any)
				if node["type"] != tc.nodeType {
					t.Fatalf("first node type = %#v, want %q", node["type"], tc.nodeType)
				}
			}
			var commands []string
			for _, fence := range bashFences(string(data)) {
				for _, line := range strings.Split(fence, "\n") {
					fields := strings.Fields(line)
					if len(fields) >= 3 && fields[0] == "dws" && fields[1] == "whiteboard" {
						commands = append(commands, fields[2])
					}
				}
				if strings.Contains(fence, "--yes") {
					t.Errorf("stored write example must not pre-authorize execution:\n%s", fence)
				}
			}
			if tc.overwrite && strings.Join(commands, " ") != "+query +diff +update" {
				t.Errorf("overwrite default commands = %v, want one pre-write snapshot, diff, then one internally verified update", commands)
			}
			if tc.overwrite && !strings.Contains(string(data), "--expected-source-digest <DIFF_SOURCE_DIGEST>") {
				t.Error("overwrite update must bind the confirmed diff source digest")
			}
		})
	}
}

func TestWhiteboardOperationReferencesKeepReviewedCapabilities(t *testing.T) {
	required := map[string][]string{
		"../../skills/multi/dingtalk-misc/references/whiteboard/compose.md": {
			"## 首次远端写入前检查",
			"connector `nodeRef` 和 `parentId`",
			"绝对 `M` + 显式绝对",
			"connector 不放入 Frame",
			`"type": "linearGradient"`,
			`"type": "shadow"`,
			`"parentId": "stage"`,
			`"type": "connector"`,
			`"id": "start-to-finish"`,
			"禁止 waypoints",
			"同一请求的",
			`"type": "frame"`,
			`"catalogId": "task/task-done"`,
			`"data": "M0,18 Q60,2 125,16 Q190,30 250,10"`,
		},
		"../../skills/multi/dingtalk-misc/references/whiteboard/vector.md": {
			"上传只准备资源，不插入文档正文",
			`"kind": "managed"`,
			`"resourceId": "<RESOURCE_ID>"`,
			`"url": "<RESOURCE_URL>"`,
		},
		"../../skills/multi/dingtalk-misc/references/whiteboard/replace.md": {
			`"overwrite": true`,
			`"nodes": []`,
			"不要先清空再追加",
			"不再追加 `+query`",
			"仅用户明确要求更新后完整快照时",
			"分别报告更新已验证成功、快照获取失败",
			"不能报告完整成功",
			"最多再对同一目标 `+query` 一次只读对账",
			"不自动重放 overwrite、清空或追加",
		},
	}
	for path, markers := range required {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		for _, marker := range markers {
			if !strings.Contains(string(data), marker) {
				t.Errorf("%s missing %q", filepath.Base(path), marker)
			}
		}
	}
}

func stringValue(value any) string {
	text, _ := value.(string)
	return text
}

func bashFences(markdown string) []string {
	const marker = "```bash\n"
	var fences []string
	for {
		start := strings.Index(markdown, marker)
		if start < 0 {
			return fences
		}
		markdown = markdown[start+len(marker):]
		end := strings.Index(markdown, "\n```")
		if end < 0 {
			return fences
		}
		fences = append(fences, markdown[:end])
		markdown = markdown[end+len("\n```"):]
	}
}

func firstJSONFence(t *testing.T, markdown string) map[string]any {
	t.Helper()
	const marker = "```json\n"
	start := strings.Index(markdown, marker)
	if start < 0 {
		t.Fatal("markdown has no JSON fence")
	}
	start += len(marker)
	end := strings.Index(markdown[start:], "\n```")
	if end < 0 {
		t.Fatal("JSON fence is not closed")
	}
	var payload map[string]any
	if err := json.Unmarshal([]byte(markdown[start:start+end]), &payload); err != nil {
		t.Fatalf("decode first JSON fence: %v", err)
	}
	return payload
}
