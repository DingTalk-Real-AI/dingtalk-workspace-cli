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

package edition

import "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/syncdata"

// DefaultOSSClawType is the fixed wire value for request header claw-type in
// the open-source build. It is intentionally independent of caller-provided
// environment variables so PAT and routing behaviour stays predictable.
const DefaultOSSClawType = "openClaw"

// defaultHooks returns the open-source edition defaults.
//
// MergeHeaders is the only hook that ships with behaviour: it supplies
// DefaultOSSClawType so every open-source MCP request has a stable default.
// DWS_AGENT_PRODUCT is sent through a separate observability Header and never
// changes claw-type. All other fields are nil — the internal code interprets
// nil as "use standard open-source behaviour".
func defaultHooks() *Hooks {
	return &Hooks{
		Name: "open",
		MergeHeaders: func(base map[string]string) map[string]string {
			if base == nil {
				base = make(map[string]string)
			}
			base["claw-type"] = DefaultOSSClawType
			return base
		},
		StaticServers:     defaultStaticServers,
		SupplementServers: defaultSupplementServers,
		VisibleProducts:   defaultVisibleProducts,
	}
}

// openSupplementServers returns explicitly wired MCP endpoints owned by the
// open CLI. They are callable by explicit server ID but are deliberately
// excluded from VisibleProducts, so this hook never generates a top-level
// product command. A public command using one of these endpoints must register
// its Cobra tree explicitly via helpers.RegisterPublic.
func openSupplementServers() []ServerInfo {
	return []ServerInfo{
		{
			ID:       "mcp-meta",
			Name:     "MCP 元服务",
			Endpoint: "https://mcp-gw.dingtalk.com/server/89833ea5debf30c260a07ffcb5127ffa3bf0c830cd76babadb293d9861485d44",
		},
		{
			ID:       "conference",
			Name:     "钉钉视频会议",
			Endpoint: "https://mcp-gw.dingtalk.com/server/8bdad53455a0f4fe88bda77ecca5147d12d1bdef1cf6aa8ed41e01d8111d5d9b",
		},
		{
			ID:       "mind",
			Name:     "钉钉脑图",
			Endpoint: "https://mcp-gw.dingtalk.com/server/mind",
		},
		{
			ID:       "whiteboard",
			Name:     "钉钉白板",
			Endpoint: "https://mcp-gw.dingtalk.com/server/whiteboard",
		},
		{
			ID:       "contract",
			Name:     "智能合同",
			Endpoint: "https://mcp-gw.dingtalk.com/server/571e843ffa2f7546207fcae482d0d47a43bb7e5317bc717172998e1e00691710",
		},
		{
			ID:       "drive-internal",
			Name:     "钉钉知识管理-内部",
			Endpoint: "https://mcp-gw.dingtalk.com/server/e48ff8134b3e4ff6fe3a9cbae8b440869083f0213bd8879c91b080e703162e02",
		},
		{
			ID:       "dingtalk-file",
			Name:     "钉钉文件服务",
			Endpoint: "https://mcp-gw.dingtalk.com/server/d48b09ddafc89bf921b777ff428f8fc88b14805ccdd9680e02b7be318e7ed4b4",
		},
		{
			ID:       "sport",
			Name:     "企业运动健康",
			Endpoint: "https://mcp-gw.dingtalk.com/server/8dfdd41a0171a9e8b6575b0dee9b69960412c36675f2a891e63ddac63be08157",
			Prefixes: []string{"sport"},
		},
		{
			ID:       "outbound-call",
			Name:     "AI 语音外呼",
			Endpoint: "https://mcp-gw.dingtalk.com/server/1b382233a46b7208b9adeb2396bcaac5ffc344b97502f11dea0a3eaa13853e5f",
			Prefixes: []string{"outbound-call"},
		},
		{
			// 服务窗 MCP 登记在正式网关 mcp-gw 上（server/11126），实例与组织
			// 由网关按调用者登录身份解析，端点里不能带 access_key。只登记端点
			// （helper-only），工具名由 helpers 显式声明为 service-window
			// 产品树的叶子命令（本期 16 个，文章创作类待素材能力就绪后恢复）。
			ID:       "service-window",
			Name:     "钉钉服务窗",
			Endpoint: "https://mcp-gw.dingtalk.com/server/11126",
		},
	}
}

func openStaticServers() []ServerInfo {
	raw := syncdata.StaticServers()
	out := make([]ServerInfo, len(raw))
	for i, s := range raw {
		out[i] = ServerInfo{
			ID:       s.ID,
			Name:     s.Name,
			Endpoint: s.Endpoint,
			Prefixes: s.Prefixes,
		}
	}
	return out
}

func openVisibleProducts() []string {
	servers := openStaticServers()
	out := make([]string, 0, len(servers)+3)
	seen := make(map[string]bool, len(servers)+3)
	for _, server := range servers {
		if server.ID == "" || seen[server.ID] {
			continue
		}
		seen[server.ID] = true
		out = append(out, server.ID)
	}
	// Context and dingtalk-tag have no matching static server ID (ec spans two
	// published services; dingtalk-tag backs onto direct-runtime deap-dev).
	// Both are pruned when ungranted and belong in product navigation and
	// `dws schema <product> --summary` once enrolled.
	for _, id := range []string{"ec", "dingtalk-tag"} {
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	if !seen["conference"] {
		out = append(out, "conference")
	}
	return out
}
