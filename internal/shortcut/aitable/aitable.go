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

// Package aitable provides declarative shortcuts for the DingTalk AI 表格
// (aitable) service: Base / table / field / record / view / form / dashboard /
// chart / workflow / advanced-permission / section management. Each shortcut maps
// 1:1 onto an MCP tool declared in internal/helpers/aitable.go.
//
// Tool routing follows the public aitable snapshot.
package aitable

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/aitableprotocol"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/helpers"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd/contract"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/shortcut"
)

// serverMain is the primary aitable MCP server id.
const serverMain = "aitable"

// serverHelper is the historical split-service route. The shared helper
// dispatch boundary capability-checks this route against serverMain at runtime,
// so old split deployments and new unified deployments both execute exactly
// one tool call.
const serverHelper = "aitable-helper"

func boolPtr(value bool) *bool { return &value }

// parseJSONAny parses an arbitrary JSON string (object or array) into any.
func parseJSONAny(flag, s string) (any, error) {
	var v any
	if err := json.Unmarshal([]byte(s), &v); err != nil {
		return nil, fmt.Errorf("--%s JSON 解析失败: %w", flag, err)
	}
	return v, nil
}

// parseJSONObject parses a JSON string into a map[string]any, erroring on arrays.
func parseJSONObject(flag, s string) (map[string]any, error) {
	v, err := parseJSONAny(flag, s)
	if err != nil {
		return nil, err
	}
	m, ok := v.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("--%s 必须是 JSON 对象，got %T", flag, v)
	}
	return m, nil
}

// parseJSONArray parses a JSON string into an array and rejects other JSON values.
func parseJSONArray(flag, s string) ([]any, error) {
	v, err := parseJSONAny(flag, s)
	if err != nil {
		return nil, err
	}
	items, ok := v.([]any)
	if !ok {
		return nil, fmt.Errorf("--%s 必须是 JSON 数组，got %T", flag, v)
	}
	return items, nil
}

// trimNonEmpty returns a copy of ss with each element trimmed of surrounding
// whitespace and all empty entries dropped. Used to sanitize string-slice
// flags (e.g. --field-ids) before they reach the downstream MCP tool.
func trimNonEmpty(ss []string) []string {
	out := ss[:0]
	for _, s := range ss {
		if t := strings.TrimSpace(s); t != "" {
			out = append(out, t)
		}
	}
	return out
}

// resolveNamedList finds a list in a response envelope without conflating a
// missing/malformed collection with a legitimate empty array. Some AITable MCP
// versions use a direct collection key while others wrap it one level below
// data/result, so all reviewed shapes are accepted but at least one explicit
// JSON array must be present.
func resolveNamedList(operation string, data map[string]any, outerKeys, innerKeys []string) ([]any, error) {
	if data == nil {
		return nil, fmt.Errorf("%s response is nil and does not establish a list result", operation)
	}
	invalid := make([]string, 0)
	for _, key := range outerKeys {
		value, exists := data[key]
		if !exists {
			continue
		}
		if list, ok := value.([]any); ok {
			return list, nil
		}
		envelope, ok := value.(map[string]any)
		if !ok {
			invalid = append(invalid, fmt.Sprintf("%s=%T", key, value))
			continue
		}
		foundInner := false
		for _, innerKey := range innerKeys {
			innerValue, innerExists := envelope[innerKey]
			if !innerExists {
				continue
			}
			foundInner = true
			if list, ok := innerValue.([]any); ok {
				return list, nil
			}
			invalid = append(invalid, fmt.Sprintf("%s.%s=%T", key, innerKey, innerValue))
		}
		if !foundInner {
			invalid = append(invalid, fmt.Sprintf("%s has no recognized collection", key))
		}
	}
	if len(invalid) > 0 {
		return nil, fmt.Errorf("%s response has no valid list collection (%v)", operation, invalid)
	}
	return nil, fmt.Errorf("%s response is missing its list collection", operation)
}

// ─────────────────────────────────────────────────────────────
// base: Base 管理（server: aitable）
// ─────────────────────────────────────────────────────────────

// BaseList 获取 AI 表格列表（list_bases）。
var BaseList = shortcut.Shortcut{
	Service:     "aitable",
	Command:     "+base-list",
	Product:     serverMain,
	Description: "获取当前用户可访问的 AI 表格 Base 列表（最近访问，支持游标分页）。" + helpers.AitableBaseListFallbackGuidance,
	Intent:      "当你不知道具体 baseId、想先浏览自己最近用过或可访问的 AI 表格清单以便定位目标时使用；支持游标分页，返回 Base 列表及其 baseId。" + helpers.AitableBaseListFallbackGuidance,
	Risk:        shortcut.RiskRead,
	Safety: contract.SafetySpec{
		Effect: "read", Risk: "low",
		Confirmation: "not_required", Idempotency: "idempotent",
	},
	Contract: corecmd.ContractDecl{
		Identity: contract.ToolIdentitySpec{
			ProductID:      "aitable",
			Name:           "shortcut_base_list",
			CanonicalPath:  "aitable.shortcut_base_list",
			CLIPath:        "aitable +base-list",
			PrimaryCLIPath: "aitable +base-list",
		},
		Description: "获取当前用户可访问的 AI 表格 Base 列表（最近访问，支持游标分页）。" + helpers.AitableBaseListFallbackGuidance,
		Interface: &contract.InterfaceSpec{
			Mode:         "composite",
			Availability: "available",
			Reason:       "Reviewed built-in shortcut adapter: the executable CLI owns validation, optional multi-step orchestration, output projection, and confirmation; the complete command contract is not represented by one pinned MCP interface_ref.",
		},
		Selection: contract.SelectionSpec{
			AgentSummary: "获取当前用户可访问的 AI 表格 Base 列表（最近访问，支持游标分页）。" + helpers.AitableBaseListFallbackGuidance,
			UseWhen:      []string{"当你不知道具体 baseId、想先浏览自己最近用过或可访问的 AI 表格清单以便定位目标时使用；支持游标分页，返回 Base 列表及其 baseId。"},
			AvoidWhen:    []string{"需要该 Shortcut 未公开的底层参数、原始响应或不同执行语义时，改用对应原子命令"},
			Examples: []string{
				"dws aitable +base-list",
				"dws aitable +base-list --limit 5 --cursor NEXT",
			},
		},
	},
	Flags: []shortcut.Flag{
		{Name: "limit", Type: shortcut.FlagInt, Desc: "每页数量，默认 10，最大 10"},
		{Name: "cursor", Type: shortcut.FlagString, Desc: "分页游标，首次不传"},
	},
	Tips: []string{`dws aitable +base-list`, `dws aitable +base-list --limit 5 --cursor NEXT`},
	Execute: func(rt *shortcut.RuntimeContext) error {
		params := map[string]any{}
		if rt.Changed("limit") {
			params["limit"] = rt.Int("limit")
		}
		if rt.Changed("cursor") {
			params["cursor"] = rt.Str("cursor")
		}
		data, err := rt.CallMCPData(serverMain, "list_bases", params)
		if err != nil {
			return err
		}
		bases, err := baseListProject("list_bases", data)
		if err != nil {
			return err
		}
		return outputBasePage(rt, bases, data)
	},
}

// baseListProject normalizes list_bases / search_bases identities to baseId and
// baseName while preserving each item's returned url/links unchanged. Both the
// list container and the per-item identity field names are probed across
// candidate keys. An explicitly returned empty array is a successful empty
// result; a missing/malformed collection is a protocol error and must not be
// reported as count=0.
func baseListProject(operation string, data map[string]any) ([]map[string]any, error) {
	raw, err := baseListResolveList(operation, data)
	if err != nil {
		return nil, err
	}
	out := make([]map[string]any, 0, len(raw))
	for index, item := range raw {
		m, ok := item.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("%s response item %d must be an object, got %T", operation, index, item)
		}
		row := map[string]any{}
		if v, ok := baseListFirst(m, "baseId", "base_id", "id"); ok {
			row["baseId"] = v
		}
		if v, ok := baseListFirst(m, "baseName", "base_name", "name", "title"); ok {
			row["baseName"] = v
		}
		for _, key := range []string{"url", "links"} {
			if value, exists := m[key]; exists {
				row[key] = value
			}
		}
		if _, ok := row["baseId"]; !ok {
			return nil, fmt.Errorf("%s response item %d is missing baseId", operation, index)
		}
		out = append(out, row)
	}
	return out, nil
}

// baseListResolveList locates the list payload inside the response, tolerating a
// bare top-level array container or nesting one level under a common envelope.
func baseListResolveList(operation string, data map[string]any) ([]any, error) {
	return resolveNamedList(operation, data,
		[]string{"bases", "result", "data", "list", "items", "records"},
		[]string{"bases", "list", "items", "result", "data", "records"})
}

// baseListFirst returns the first present candidate key's value.
func baseListFirst(m map[string]any, keys ...string) (any, bool) {
	for _, k := range keys {
		if v, ok := m[k]; ok {
			return v, true
		}
	}
	return nil, false
}

// BaseSearch 按名称关键词搜索 AI 表格（search_bases）。
var BaseSearch = shortcut.Shortcut{
	Service:     "aitable",
	Command:     "+base-search",
	Product:     serverMain,
	Description: "按名称关键词搜索 AI 表格 Base。" + helpers.AitableBaseListFallbackGuidance,
	Intent:      "当你知道某个 AI 表格的名字或部分关键词、想直接定位到它并拿到 baseId 时使用；输入名称关键词，返回匹配的 Base 列表。" + helpers.AitableBaseListFallbackGuidance,
	Risk:        shortcut.RiskRead,
	Safety: contract.SafetySpec{
		Effect: "read", Risk: "low",
		Confirmation: "not_required", Idempotency: "idempotent",
	},
	Contract: corecmd.ContractDecl{
		Identity: contract.ToolIdentitySpec{
			ProductID:      "aitable",
			Name:           "shortcut_base_search",
			CanonicalPath:  "aitable.shortcut_base_search",
			CLIPath:        "aitable +base-search",
			PrimaryCLIPath: "aitable +base-search",
		},
		Description: "按名称关键词搜索 AI 表格 Base。" + helpers.AitableBaseListFallbackGuidance,
		Interface: &contract.InterfaceSpec{
			Mode:         "composite",
			Availability: "available",
			Reason:       "Reviewed built-in shortcut adapter: the executable CLI owns validation, optional multi-step orchestration, output projection, and confirmation; the complete command contract is not represented by one pinned MCP interface_ref.",
		},
		Selection: contract.SelectionSpec{
			AgentSummary: "按名称关键词搜索 AI 表格 Base。" + helpers.AitableBaseListFallbackGuidance,
			UseWhen:      []string{"当你知道某个 AI 表格的名字或部分关键词、想直接定位到它并拿到 baseId 时使用；输入名称关键词，返回匹配的 Base 列表。"},
			AvoidWhen:    []string{"需要该 Shortcut 未公开的底层参数、原始响应或不同执行语义时，改用对应原子命令"},
			Examples:     []string{"dws aitable +base-search --query \"项目管理\""},
		},
	},
	Flags: []shortcut.Flag{
		{Name: "query", Type: shortcut.FlagString, Desc: "Base 名称关键词", Required: true},
		{Name: "cursor", Type: shortcut.FlagString, Desc: "分页游标，首次不传"},
	},
	Tips: []string{`dws aitable +base-search --query "项目管理"`},
	Execute: func(rt *shortcut.RuntimeContext) error {
		params := map[string]any{"query": rt.Str("query")}
		if rt.Changed("cursor") {
			params["cursor"] = rt.Str("cursor")
		}
		data, err := rt.CallMCPData(serverMain, "search_bases", params)
		if err != nil {
			return err
		}
		bases, err := baseListProject("search_bases", data)
		if err != nil {
			return err
		}
		return outputBasePage(rt, bases, data)
	},
}

// BaseGet 获取 AI 表格信息（get_base）。
var BaseGet = shortcut.Shortcut{
	Service:     "aitable",
	Command:     "+base-get",
	Product:     serverMain,
	Description: "获取指定 Base 的目录信息（tables / dashboards summary）",
	Intent:      "当你已有 baseId、需要了解这个表格里有哪些数据表和仪表盘（拿到 tableId/dashboardId）以便进一步操作时使用；返回 Base 的目录结构概要。",
	Risk:        shortcut.RiskRead,
	Safety: contract.SafetySpec{
		Effect: "read", Risk: "low",
		Confirmation: "not_required", Idempotency: "idempotent",
	},
	Contract: corecmd.ContractDecl{
		Identity: contract.ToolIdentitySpec{
			ProductID:      "aitable",
			Name:           "shortcut_base_get",
			CanonicalPath:  "aitable.shortcut_base_get",
			CLIPath:        "aitable +base-get",
			PrimaryCLIPath: "aitable +base-get",
		},
		Description: "获取指定 Base 的目录信息（tables / dashboards summary）",
		Interface: &contract.InterfaceSpec{
			Mode:         "composite",
			Availability: "available",
			Reason:       "Reviewed built-in shortcut adapter: the executable CLI owns validation, optional multi-step orchestration, output projection, and confirmation; the complete command contract is not represented by one pinned MCP interface_ref.",
		},
		Selection: contract.SelectionSpec{
			AgentSummary: "获取指定 Base 的目录信息（tables / dashboards summary）",
			UseWhen:      []string{"当你已有 baseId、需要了解这个表格里有哪些数据表和仪表盘（拿到 tableId/dashboardId）以便进一步操作时使用；返回 Base 的目录结构概要。"},
			AvoidWhen:    []string{"需要该 Shortcut 未公开的底层参数、原始响应或不同执行语义时，改用对应原子命令"},
			Examples:     []string{"dws aitable +base-get --base-id BASE_ID"},
		},
	},
	Flags: []shortcut.Flag{
		{Name: "base-id", Type: shortcut.FlagString, Desc: "Base ID", Required: true},
	},
	Tips: []string{`dws aitable +base-get --base-id BASE_ID`},
	Execute: func(rt *shortcut.RuntimeContext) error {
		return rt.CallMCP("get_base", map[string]any{"baseId": rt.Str("base-id")})
	},
}

// BaseGetPrimaryDocID 获取记录主键文档 ID（get_cell_doc）。
var BaseGetPrimaryDocID = shortcut.Shortcut{
	Service:     "aitable",
	Command:     "+base-get-primary-doc-id",
	Product:     serverMain,
	Description: "根据 baseId/tableId/recordId 查询主键文档是否存在及其 dentryUuid",
	Intent:      "当某条记录的主键列是文档类型、你需要确认主键文档是否已创建或拿到其 dentryUuid 时使用；返回 exists，已创建时同时返回 nodeId，未创建时可改用 +record-primary-doc-create。",
	Risk:        shortcut.RiskRead,
	Flags: []shortcut.Flag{
		{Name: "base-id", Type: shortcut.FlagString, Desc: "Base ID", Required: true},
		{Name: "table-id", Type: shortcut.FlagString, Desc: "Table ID", Required: true},
		{Name: "record-id", Type: shortcut.FlagString, Desc: "记录 ID", Required: true},
	},
	Tips: []string{`dws aitable +base-get-primary-doc-id --base-id B --table-id T --record-id R`},
	Execute: func(rt *shortcut.RuntimeContext) error {
		return callCompatibleAITableRead(rt, "get_cell_doc", "get_base_primary_doc_id", map[string]any{
			"baseId":   rt.Str("base-id"),
			"tableId":  rt.Str("table-id"),
			"recordId": rt.Str("record-id"),
		})
	},
}

// BaseCreate 创建 AI 表格（create_base）。
// BaseUpdate 更新 AI 表格（update_base）。
var BaseUpdate = shortcut.Shortcut{
	Service:     "aitable",
	Command:     "+base-update",
	Product:     serverMain,
	Description: "更新 Base 名称（可选备注）",
	Intent:      "当你要给已有 AI 表格改名或修改备注说明时使用；会实际修改指定 Base 的名称/描述。",
	Risk:        shortcut.RiskWrite,
	Flags: []shortcut.Flag{
		{Name: "base-id", Type: shortcut.FlagString, Desc: "Base ID", Required: true},
		{Name: "name", Type: shortcut.FlagString, Desc: "新名称，1-50 字符", Required: true},
		{Name: "desc", Type: shortcut.FlagString, Desc: "备注文本（可选）"},
	},
	Tips: []string{`dws aitable +base-update --base-id BASE_ID --name "新名称"`},
	Execute: func(rt *shortcut.RuntimeContext) error {
		params := map[string]any{
			"baseId":      rt.Str("base-id"),
			"newBaseName": rt.Str("name"),
		}
		if rt.Changed("desc") {
			params["description"] = rt.Str("desc")
		}
		return rt.CallMCP("update_base", params)
	},
}

// BaseDelete 删除 AI 表格（delete_base）。
var BaseDelete = shortcut.Shortcut{
	Service:     "aitable",
	Command:     "+base-delete",
	Product:     serverMain,
	Description: "删除整个 Base 及其中的所有数据表和记录（不可逆）",
	Intent:      "当你确认要彻底删除某个 AI 表格时使用；会不可逆地删除整个 Base 及其所有数据表和记录，操作前务必核对 baseId。",
	Risk:        shortcut.RiskHighWrite,
	Flags: []shortcut.Flag{
		{Name: "base-id", Type: shortcut.FlagString, Desc: "待删除 Base ID", Required: true},
		{Name: "reason", Type: shortcut.FlagString, Desc: "删除原因（可选）"},
	},
	Tips: []string{`dws aitable +base-delete --base-id BASE_ID`},
	Execute: func(rt *shortcut.RuntimeContext) error {
		params := map[string]any{"baseId": rt.Str("base-id"), "confirm": true}
		if rt.Changed("reason") {
			params["reason"] = rt.Str("reason")
		}
		return rt.CallMCP("delete_base", params)
	},
}

// BaseCopy 复制 AI 表格（copy_base）。
var BaseCopy = shortcut.Shortcut{
	Service:       "aitable",
	Command:       "+base-copy",
	Product:       serverMain,
	Description:   "复制 AI 表格（可选目标目录，可仅复制结构）。" + helpers.AitableNavigationGuidance,
	Intent:        "当你想基于现有表格快速复刻一份（如做模板或备份）时使用；未指定目标时复制到源 Base 所在工作区根目录。" + helpers.AitableNavigationGuidance,
	Risk:          shortcut.RiskWrite,
	Safety:        contract.SafetySpec{Effect: "write", Risk: "medium", Confirmation: "user_required", Idempotency: "unknown"},
	OutputRollout: output.RolloutUnifiedActive,
	Contract: aitableCompositeContractWithResult(
		"+base-copy", "复制 Base，可选重命名，并读回验证新 Base。"+helpers.AitableNavigationGuidance,
		"需要复刻已有 Base 并验证副本时使用。"+helpers.AitableNavigationGuidance,
		"只需原子复制用 base copy；创建空白 Base 用 base create",
		`dws aitable +base-copy --base-id BASE_ID --new-name "副本名称"`,
		aitableBaseCompositeResultSpec("base_copy"),
	),
	Flags: []shortcut.Flag{
		{Name: "base-id", Type: shortcut.FlagString, Desc: "源 Base ID 或标准 Base 节点 URL", Required: true},
		{Name: "target-folder-id", Type: shortcut.FlagString, Desc: "可选目标文件夹 dentryUuid、标准节点 URL 或 Drive 文件夹 URL；不传时使用源 Base 工作区根目录"},
		{Name: "only-struct", Type: shortcut.FlagBool, Desc: "仅复制结构（不含数据），默认 false"},
		{Name: "new-name", Type: shortcut.FlagString, Desc: "复制后设置的新 Base 名称（1-50 个字符）"},
	},
	Tips: []string{
		`dws aitable +base-copy --base-id BASE_ID --new-name "副本名称"`,
		`dws aitable +base-copy --base-id BASE_URL --target-folder-id FOLDER_URL --only-struct`,
	},
	Execute: func(rt *shortcut.RuntimeContext) error {
		return executeBaseCopy(rt)
	},
}

// ─────────────────────────────────────────────────────────────
// table: 数据表管理（server: aitable）
// ─────────────────────────────────────────────────────────────

// TableGet 获取数据表（get_tables）。
var TableGet = shortcut.Shortcut{
	Service:     "aitable",
	Command:     "+table-get",
	Product:     serverMain,
	Description: "批量获取指定数据表的表级信息、字段目录与视图目录",
	Intent:      "当你已进入某个 Base、需要了解其中某些数据表有哪些字段（拿 fieldId）、有哪些视图（拿 viewId）以便读写数据时使用；批量返回表信息、字段目录和视图目录。",
	Risk:        shortcut.RiskRead,
	Safety: contract.SafetySpec{
		Effect: "read", Risk: "low",
		Confirmation: "not_required", Idempotency: "idempotent",
	},
	Contract: corecmd.ContractDecl{
		Identity: contract.ToolIdentitySpec{
			ProductID:      "aitable",
			Name:           "shortcut_table_get",
			CanonicalPath:  "aitable.shortcut_table_get",
			CLIPath:        "aitable +table-get",
			PrimaryCLIPath: "aitable +table-get",
		},
		Description: "批量获取指定数据表的表级信息、字段目录与视图目录",
		Interface: &contract.InterfaceSpec{
			Mode:         "composite",
			Availability: "available",
			Reason:       "Reviewed built-in shortcut adapter: the executable CLI owns validation, optional multi-step orchestration, output projection, and confirmation; the complete command contract is not represented by one pinned MCP interface_ref.",
		},
		Result: helpers.AitableTablesNavigationResultSpec(),
		Selection: contract.SelectionSpec{
			AgentSummary: "批量获取指定数据表的表级信息、字段目录与视图目录",
			UseWhen:      []string{"当你已进入某个 Base、需要了解其中某些数据表有哪些字段（拿 fieldId）、有哪些视图（拿 viewId）以便读写数据时使用；批量返回表信息、字段目录和视图目录。"},
			AvoidWhen:    []string{"需要该 Shortcut 未公开的底层参数、原始响应或不同执行语义时，改用对应原子命令"},
			Examples: []string{
				"dws aitable +table-get --base-id BASE_ID",
				"dws aitable +table-get --base-id B --table-ids tbl1,tbl2",
			},
		},
	},
	Flags: []shortcut.Flag{
		{Name: "base-id", Type: shortcut.FlagString, Desc: "Base ID", Required: true},
		{Name: "table-ids", Type: shortcut.FlagStringSlice, Desc: "Table ID 列表，逗号分隔，单次最多 10 个（可选）"},
	},
	Tips: []string{`dws aitable +table-get --base-id BASE_ID`, `dws aitable +table-get --base-id B --table-ids tbl1,tbl2`},
	Execute: func(rt *shortcut.RuntimeContext) error {
		params := map[string]any{"baseId": rt.Str("base-id")}
		if rt.Changed("table-ids") {
			params["tableIds"] = rt.StrSlice("table-ids")
		}
		return rt.CallMCP("get_tables", params)
	},
}

// TableCreate 创建数据表（create_table）。
// TableUpdate 更新数据表（update_table）。
var TableUpdate = shortcut.Shortcut{
	Service:       "aitable",
	Command:       "+table-update",
	Product:       serverMain,
	Description:   "更新数据表名称 / 备注 / 行命名规则。" + helpers.AitableNavigationGuidance,
	Intent:        "当你要给数据表改名、改备注，或调整行的命名规则（如按 task/project 命名）时使用；会实际更新表级属性。" + helpers.AitableNavigationGuidance,
	Risk:          shortcut.RiskWrite,
	Safety:        contract.SafetySpec{Effect: "write", Risk: "medium", Confirmation: "user_required", Idempotency: "unknown"},
	OutputRollout: output.RolloutUnifiedActive,
	Contract: corecmd.ContractDecl{
		Identity: contract.ToolIdentitySpec{
			ProductID: "aitable", Name: "shortcut_table_update", CanonicalPath: "aitable.shortcut_table_update",
			CLIPath: "aitable +table-update", PrimaryCLIPath: "aitable +table-update",
		},
		Description: "更新数据表属性并返回服务端核验状态。" + helpers.AitableNavigationGuidance,
		Interface: &contract.InterfaceSpec{Mode: contract.InterfaceModeComposite, Availability: contract.InterfaceAvailable,
			Reason: reviewedAITableShortcutInterfaceReason},
		Parameters: []contract.ParamDecl{
			{Name: "base-id", Property: "baseId"}, {Name: "table-id", Property: "tableId"},
			{Name: "name", Property: "name"}, {Name: "description", Property: "description"},
			{Name: "record-name-key", Property: "recordNameKey"},
		},
		Result: helpers.AitableNavigationBusinessResultSpec(),
		Selection: contract.SelectionSpec{
			AgentSummary: "更新数据表属性并返回服务端核验状态。" + helpers.AitableNavigationGuidance,
			UseWhen:      []string{"需要更新数据表名称、备注或行命名规则时使用"},
			AvoidWhen:    []string{"修改 Base 名称用 base update；修改字段用 field update"},
			Examples:     []string{`dws aitable +table-update --base-id B --table-id T --name "新表名"`},
		},
	},
	Flags: []shortcut.Flag{
		{Name: "base-id", Type: shortcut.FlagString, Desc: "Base ID", Required: true},
		{Name: "table-id", Type: shortcut.FlagString, Desc: "Table ID", Required: true},
		{Name: "name", Type: shortcut.FlagString, Desc: "新表名（可选）"},
		{Name: "description", Type: shortcut.FlagString, Desc: "备注说明（可选）"},
		{Name: "record-name-key", Type: shortcut.FlagString, Desc: "行命名规则枚举键，如 task/project（可选）"},
	},
	Tips: []string{`dws aitable +table-update --base-id B --table-id T --name "新表名"`},
	Execute: func(rt *shortcut.RuntimeContext) error {
		params := map[string]any{
			"baseId":  rt.Str("base-id"),
			"tableId": rt.Str("table-id"),
		}
		if rt.Changed("name") {
			params["newTableName"] = rt.Str("name")
		}
		if rt.Changed("description") {
			params["description"] = rt.Str("description")
		}
		if rt.Changed("record-name-key") {
			params["recordNameKey"] = rt.Str("record-name-key")
		}
		return helpers.ExecuteAitableNavigationResult(rt.Command(), "update_table", params)
	},
}

// TableDelete 删除数据表（delete_table）。
var TableDelete = shortcut.Shortcut{
	Service:     "aitable",
	Command:     "+table-delete",
	Product:     serverMain,
	Description: "删除指定数据表及其记录和视图（不可逆）",
	Intent:      "当你确认要删除整张数据表（连同其所有记录和视图）时使用；不可逆，操作前请核对 tableId。",
	Risk:        shortcut.RiskHighWrite,
	Flags: []shortcut.Flag{
		{Name: "base-id", Type: shortcut.FlagString, Desc: "Base ID", Required: true},
		{Name: "table-id", Type: shortcut.FlagString, Desc: "待删除 Table ID", Required: true},
		{Name: "reason", Type: shortcut.FlagString, Desc: "删除原因（可选）"},
	},
	Tips: []string{`dws aitable +table-delete --base-id B --table-id T`},
	Execute: func(rt *shortcut.RuntimeContext) error {
		params := map[string]any{
			"baseId":  rt.Str("base-id"),
			"tableId": rt.Str("table-id"),
			"confirm": true,
		}
		if rt.Changed("reason") {
			params["reason"] = rt.Str("reason")
		}
		return rt.CallMCP("delete_table", params)
	},
}

// ─────────────────────────────────────────────────────────────
// field: 字段管理（server: aitable）
// ─────────────────────────────────────────────────────────────

// FieldGet 获取字段详情（get_fields）。
var FieldGet = shortcut.Shortcut{
	Service:     "aitable",
	Command:     "+field-get",
	Product:     serverMain,
	Description: "批量获取字段详情（含类型相关完整配置）",
	Intent:      "当你需要查看字段的完整类型配置（如单选选项、关联表设置、AI 配置）以便正确写入数据或改配置时使用；批量返回字段详情。",
	Risk:        shortcut.RiskRead,
	Safety: contract.SafetySpec{
		Effect: "read", Risk: "low",
		Confirmation: "not_required", Idempotency: "idempotent",
	},
	Contract: corecmd.ContractDecl{
		Identity: contract.ToolIdentitySpec{
			ProductID:      "aitable",
			Name:           "shortcut_field_get",
			CanonicalPath:  "aitable.shortcut_field_get",
			CLIPath:        "aitable +field-get",
			PrimaryCLIPath: "aitable +field-get",
		},
		Description: "批量获取字段详情（含类型相关完整配置）",
		Interface: &contract.InterfaceSpec{
			Mode:         "composite",
			Availability: "available",
			Reason:       "Reviewed built-in shortcut adapter: the executable CLI owns validation, optional multi-step orchestration, output projection, and confirmation; the complete command contract is not represented by one pinned MCP interface_ref.",
		},
		Selection: contract.SelectionSpec{
			AgentSummary: "批量获取字段详情（含类型相关完整配置）",
			UseWhen:      []string{"当你需要查看字段的完整类型配置（如单选选项、关联表设置、AI 配置）以便正确写入数据或改配置时使用；批量返回字段详情。"},
			AvoidWhen:    []string{"需要该 Shortcut 未公开的底层参数、原始响应或不同执行语义时，改用对应原子命令"},
			Examples:     []string{"dws aitable +field-get --base-id B --table-id T"},
		},
	},
	Flags: []shortcut.Flag{
		{Name: "base-id", Type: shortcut.FlagString, Desc: "Base ID", Required: true},
		{Name: "table-id", Type: shortcut.FlagString, Desc: "Table ID", Required: true},
		{Name: "field-ids", Type: shortcut.FlagStringSlice, Desc: "字段 ID 列表，逗号分隔。单次最多 10 个。不传则返回当前身份可读的全部字段"},
	},
	Tips: []string{`dws aitable +field-get --base-id B --table-id T`},
	Execute: func(rt *shortcut.RuntimeContext) error {
		params := map[string]any{
			"baseId":  rt.Str("base-id"),
			"tableId": rt.Str("table-id"),
		}
		if rt.Changed("field-ids") {
			params["fieldIds"] = rt.StrSlice("field-ids")
		}
		return helpers.RenderAitableFieldDetails(rt.Command().Context(), params)
	},
}

// FieldCreate 创建字段（create_fields）。
// FieldUpdate 更新字段（update_field）。
var FieldUpdate = shortcut.Shortcut{
	Service:     "aitable",
	Command:     "+field-update",
	Product:     serverMain,
	Description: "更新字段名称 / 说明 / 配置 / AI 配置（类型不可改）",
	Intent:      "当你要改字段名，或调整字段配置/AI 配置（注意字段类型本身不可改）时使用；会实际更新指定字段。返回携带Web 对象定位参数的 url/links；实际定位由 Web 页面处理。",
	Risk:        shortcut.RiskWrite,
	Safety:      contract.SafetySpec{Effect: "write", Risk: "medium", Confirmation: "user_required", Idempotency: "unknown"},
	Contract:    aitableCompositeContractWithResult("+field-update", "更新字段并返回访问链接；实际定位由 Web 页面处理", "已有字段需修改名称、说明或配置时", "新建字段使用 +field-create", `dws aitable +field-update --base-id B --table-id T --field-id F --name 新名称`, helpers.AitableObjectNavigationResultSpec()),
	Flags: []shortcut.Flag{
		{Name: "base-id", Type: shortcut.FlagString, Desc: "Base ID", Required: true},
		{Name: "table-id", Type: shortcut.FlagString, Desc: "Table ID", Required: true},
		{Name: "field-id", Type: shortcut.FlagString, Desc: "Field ID", Required: true},
		{Name: "name", Type: shortcut.FlagString, Desc: "新字段名（可选）"},
		{Name: "description", Type: shortcut.FlagString, Desc: "字段说明；显式空字符串清除说明，省略保留"},
		{Name: "config", Type: shortcut.FlagString, Desc: "字段配置 JSON（可选）"},
		{Name: "ai-config", Type: shortcut.FlagString, Desc: "AI 配置 JSON；内置插件传 type=builtin/pluginId/formData/referFieldIds，可选 autoRecompute，不要求 prompt/outputType；由 MCP 校验和转换"},
	},
	Tips: []string{`dws aitable +field-update --base-id B --table-id T --field-id F --name "新名"`},
	Execute: func(rt *shortcut.RuntimeContext) error {
		params := map[string]any{
			"baseId":  rt.Str("base-id"),
			"tableId": rt.Str("table-id"),
			"fieldId": rt.Str("field-id"),
		}
		if rt.Changed("name") {
			if err := aitableprotocol.ValidateFieldName(rt.Str("name")); err != nil {
				return fmt.Errorf("--name: %w", err)
			}
			params["newFieldName"] = rt.Str("name")
		}
		if rt.Changed("description") {
			params["description"], _ = rt.Command().Flags().GetString("description")
		}
		if rt.Changed("config") {
			cfg, err := parseJSONObject("config", rt.Str("config"))
			if err != nil {
				return err
			}
			params["config"] = cfg
		}
		if rt.Changed("ai-config") {
			cfg, err := parseJSONObject("ai-config", rt.Str("ai-config"))
			if err != nil {
				return err
			}
			params["aiConfig"] = cfg
		}
		return rt.CallMCP("update_field", params)
	},
}

// FieldSearchOptions 搜索单选/多选字段选项（search_field_options）。
// FieldDelete 删除字段（delete_field）。
var FieldDelete = shortcut.Shortcut{
	Service:     "aitable",
	Command:     "+field-delete",
	Product:     serverMain,
	Description: "删除指定字段（不可逆）",
	Intent:      "当你确认要删除某个字段（连同该列在所有记录里的数据）时使用；不可逆，操作前请核对 fieldId。",
	Risk:        shortcut.RiskHighWrite,
	Flags: []shortcut.Flag{
		{Name: "base-id", Type: shortcut.FlagString, Desc: "Base ID", Required: true},
		{Name: "table-id", Type: shortcut.FlagString, Desc: "Table ID", Required: true},
		{Name: "field-id", Type: shortcut.FlagString, Desc: "待删除字段 ID", Required: true},
	},
	Tips: []string{`dws aitable +field-delete --base-id B --table-id T --field-id F`},
	Execute: func(rt *shortcut.RuntimeContext) error {
		return rt.CallMCP("delete_field", map[string]any{
			"baseId":  rt.Str("base-id"),
			"tableId": rt.Str("table-id"),
			"fieldId": rt.Str("field-id"),
			"confirm": true,
		})
	},
}

// ─────────────────────────────────────────────────────────────
// record: 记录管理（server: aitable）
// ─────────────────────────────────────────────────────────────

const (
	recordQueryDescription = "查询单表记录，支持准确 ID、视图、条件、全量分页与 NDJSON 文件"
	recordQueryIntent      = "字段和值必须先按字段类型解析。读取单表明细；默认返回一页及续页信息，--all 在 max-records 上限内完整读取，--export-output 输出 NDJSON 及行数、哈希、列信息。view-id 的筛选/排序可由显式 filters/sort 覆盖；复杂视图条件无法转换时明确失败。读取结果的 data.complete、stopReason 和 warnings 说明当前覆盖范围。"
	recordQueryAvoidPsql   = "多表关联、跨表分析或 SQL 聚合/窗口计算时使用 psql。"
	recordQueryAvoidAll    = "数据量超过 10000 行时，本入口不会截断冒充完整；需要更大规模读取请使用有明确范围的原子 record query。"
	recordQueryAvoidStats  = "只需要标量或分组统计时使用 +data-query 或 record stats/group-stats，不拉明细做汇总。"
	recordQueryAvoidExport = "需要 CSV/Excel 原生文件格式时使用 aitable export data；本入口只输出 NDJSON。"
)

// RecordQuery 获取行记录（query_records）。
var RecordQuery = shortcut.Shortcut{
	Service:     "aitable",
	Command:     "+record-query",
	Product:     serverMain,
	Description: recordQueryDescription,
	Intent:      recordQueryIntent,
	Risk:        shortcut.RiskRead,
	Safety: contract.SafetySpec{
		Effect: "read", Risk: "low",
		Confirmation: "not_required", Idempotency: "idempotent",
	},
	Contract: corecmd.ContractDecl{
		Identity: contract.ToolIdentitySpec{
			ProductID:      "aitable",
			Name:           "shortcut_record_query",
			CanonicalPath:  "aitable.shortcut_record_query",
			CLIPath:        "aitable +record-query",
			PrimaryCLIPath: "aitable +record-query",
		},
		Description: recordQueryDescription,
		Interface: &contract.InterfaceSpec{
			Mode:         "composite",
			Availability: "available",
			Reason:       "Reviewed built-in shortcut adapter: the executable CLI owns validation, optional multi-step orchestration, output projection, and confirmation; the complete command contract is not represented by one pinned MCP interface_ref.",
		},
		Selection: contract.SelectionSpec{
			AgentSummary: recordQueryDescription,
			UseWhen:      []string{recordQueryIntent},
			AvoidWhen:    []string{recordQueryAvoidPsql, recordQueryAvoidAll, recordQueryAvoidStats, recordQueryAvoidExport},
			Examples: []string{
				recordQueryPageLimitExample,
				"dws aitable +record-query --base-id B --table-id T --record-ids R1,R2 --field-ids F_NAME,F_STATUS",
			},
		},
	},
	Flags: []shortcut.Flag{
		{Name: "base-id", Type: shortcut.FlagString, Desc: "Base ID", Required: true},
		{Name: "table-id", Type: shortcut.FlagString, Desc: "Table ID", Required: true},
		{Name: "record-ids", Type: shortcut.FlagStringSlice, Desc: "记录 ID 列表，单次最多 100（可选）"},
		{Name: "field-ids", Type: shortcut.FlagStringSlice, Desc: "返回字段 ID 列表（可选）；必须先通过 field get 获取真实 fieldId，不要传字段中文名"},
		{Name: "filters", Type: shortcut.FlagString, Desc: aitableprotocol.RecordFiltersHelp + "；先用 field get 完整读一遍表头，确定字段和类型。人员、部门、群组禁止原值透传，必须分别经 aisearch person、contact +resolve-dept、chat +chat-search 唯一解析为 userId、deptId、openConversationId，再传结构化 ID 数组"},
		{Name: "sort", Type: shortcut.FlagString, Desc: "排序条件 JSON 数组（可选）；fieldId 必须来自 field get，direction 仅用 asc/desc"},
		{Name: "query", Type: shortcut.FlagString, Desc: "全文关键词（可选）"},
		{Name: "limit", Type: shortcut.FlagInt, Desc: "默认单次最大记录数 100；--all 普通查询时作为每个请求的页大小，上限 100；按 ID 查询仍按最多 20 条分片（可选）"},
		{Name: "view-id", Type: shortcut.FlagString, Desc: "准确视图 ID；读取其筛选/排序，显式 filters/sort 覆盖；与 record-ids 互斥"},
		{Name: "export-output", Type: shortcut.FlagString, Desc: "将完整结果写成 NDJSON 文件并返回哈希、行数和列信息；必须 --all，路径限工作目录内，不覆盖已有文件；全局 --output/-o 仍用于保存命令返回值"},
		{Name: "all", Type: shortcut.FlagBool, Desc: "有界读取全部匹配记录"},
		{Name: "page-limit", Type: shortcut.FlagInt, Desc: recordQueryPageLimitRule + "；包含失败请求和回退，需单一身份。与 --all、--record-ids 互斥"},
		{Name: "max-records", Type: shortcut.FlagInt, Default: "10000", Desc: "--all 最多返回的记录数量，1-10000，超限明确失败"},
		{Name: "cursor", Type: shortcut.FlagString, Desc: "分页游标（可选）；首次不传，后续只能原样使用上一页 data.nextCursor，并保持全部查询条件不变；普通扫描满 limit 后成功返回空续页属于正常情况，records 为空时仍以 nextCursor 是否为空判断继续或完成；不得复用旧 cursor 或自行构造。INVALID_CURSOR/CURSOR_SNAPSHOT_CHANGED 必须丢弃累计结果与旧游标，不传 --cursor 从第一页只读重查；CURSOR_SNAPSHOT_UNAVAILABLE 先等待服务修复；CURSOR_OFFSET_LIMIT 表示排序 offset 已达上限（100000），须先收窄 --filters（或改用 --record-ids/分段条件）再从第一页重查，直接重查会再次触顶。失效快照不提供续传 cursor，不按 recordId 去重拼接新旧页，也不重跑含写入的整条命令"},
	},
	Constraints: []shortcut.Constraint{
		{Kind: shortcut.ConstraintMutuallyExclusive, Flags: []string{"record-ids", "view-id"}, Description: "按准确 ID 读取与按视图查询互斥"},
		{Kind: shortcut.ConstraintMutuallyExclusive, Flags: []string{"all", "cursor"}, Description: "全量查询必须从第一页开始，不能指定续页游标"},
		{Kind: shortcut.ConstraintMutuallyExclusive, Flags: []string{"page-limit", "all"}, Description: "限定页请求数与完整读取互斥"},
		{Kind: shortcut.ConstraintMutuallyExclusive, Flags: []string{"page-limit", "record-ids"}, Description: "页请求上限仅用于普通扫描"},
		{Kind: shortcut.ConstraintCustom, Flags: []string{"page-limit"}, Description: recordQueryPageLimitRule},
	},
	Validate: func(rt *shortcut.RuntimeContext) error {
		if rt.Changed("page-limit") {
			return validateRecordQueryPageLimit(rt.Int("page-limit"))
		}
		return nil
	},
	Tips: []string{
		recordQueryPageLimitExample,
		`dws aitable +record-query --base-id B --table-id T --query "关键词" --limit 50`,
		`dws aitable +record-query --base-id B --table-id T --record-ids R1,R2 --field-ids F_NAME,F_STATUS`,
	},
	Execute: func(rt *shortcut.RuntimeContext) error {
		params := map[string]any{
			"baseId":  rt.Str("base-id"),
			"tableId": rt.Str("table-id"),
		}
		if rt.Changed("record-ids") {
			params["recordIds"] = rt.StrSlice("record-ids")
		}
		if rt.Changed("field-ids") {
			params["fieldIds"] = rt.StrSlice("field-ids")
		}
		if rt.Changed("filters") {
			f, err := parseRecordQueryFilters(rt.Str("filters"))
			if err != nil {
				return err
			}
			params["filters"] = f
		}
		if rt.Changed("sort") {
			s, err := parseJSONAny("sort", rt.Str("sort"))
			if err != nil {
				return err
			}
			params["sort"] = s
		}
		if rt.Changed("query") {
			params["keyword"] = rt.Str("query")
		}
		if rt.Changed("limit") {
			params["limit"] = rt.Int("limit")
		}
		if rt.Changed("cursor") {
			params["cursor"] = rt.Str("cursor")
		}
		return executeRecordQuery(rt, params)
	},
}

// RecordCreate 新增记录（create_records）。
// RecordUpdate 更新记录（update_records）。
var RecordUpdate = shortcut.Shortcut{
	Service:     "aitable",
	Command:     "+record-update",
	Product:     serverMain,
	Description: "批量更新记录，自动按 100 条分片并逐批读回验证",
	Intent:      "当你要批量修改已有行的字段值（每条须带 recordId）时使用；自动按 100 条分片并逐批读回。写入已提交但结果 unknown、PARTIALLY_COMPLETED 或附件 [] 清空后读回失败时，保持 unknown 和 retryable=false，不重放、不按 nextOffset 继续写入。只读核对模板（尚未执行）：dws aitable +record-query --base-id <BASE_ID> --table-id <TABLE_ID> --record-ids <RECORD_ID> --format json。读回只证明当前字段值，不证明首次操作的历史归因；清空按字段类型与空值契约核验，当前值可 verified，原回执保留，无须重新写入以刷新 verified。" + recordReadbackHelp + recordAttachmentRecoveryHelp + "\n\n" + aitableprotocol.RecordRecoveryReviewHelp,
	Risk:        shortcut.RiskWrite,
	Flags: []shortcut.Flag{
		{Name: "base-id", Type: shortcut.FlagString, Desc: "Base ID", Required: true},
		{Name: "table-id", Type: shortcut.FlagString, Desc: "Table ID", Required: true},
		{Name: "records", Type: shortcut.FlagString, Desc: "记录 JSON 数组，如 '[{\"recordId\":\"rec\",\"cells\":{...}}]'。" + aitableprotocol.RecordWriteInputHelp + aitableprotocol.AttachmentReferenceHelp, Required: true},
	},
	Tips:    []string{`dws aitable +record-update --base-id B --table-id T --records '[{"recordId":"rec","cells":{"fldStatusId":"已完成"}}]'`},
	Execute: executeRecordUpdateBatches,
}

// RecordDelete 删除行记录（delete_records）。
var RecordDelete = shortcut.Shortcut{
	Service:     "aitable",
	Command:     "+record-delete",
	Product:     serverMain,
	Description: "仅删除指定数据表中的目标记录（不可逆），自动按 100 条分片并逐批确认记录已不存在",
	Intent:      "仅删除指定数据表中的目标记录，范围由 record-ids 指定。自动按 100 条分片，只有每批全部 recordId 读回均不存在才判定成功，否则非零退出并给出 nextOffset。",
	Risk:        shortcut.RiskHighWrite,
	Flags: []shortcut.Flag{
		{Name: "base-id", Type: shortcut.FlagString, Desc: "Base ID", Required: true},
		{Name: "table-id", Type: shortcut.FlagString, Desc: "Table ID", Required: true},
		{Name: "record-ids", Type: shortcut.FlagStringSlice, Desc: "待删除记录 ID 列表，逗号分隔；最多 10000 个唯一 ID", Required: true},
	},
	Tips:    []string{`dws aitable +record-delete --base-id B --table-id T --record-ids rec1,rec2`},
	Execute: executeRecordDeleteBatches,
}

// RecordQueryEmpty 查询空行（query_empty_records，server: aitable）。
var RecordQueryEmpty = shortcut.Shortcut{
	Service:     "aitable",
	Command:     "+record-query-empty",
	Product:     serverHelper,
	Description: "扫描并过滤出完全没填用户字段的空行",
	Intent:      "当你想清理表格、需要先找出那些所有用户字段都为空的空行时使用；扫描并返回空行列表，支持分页预算。",
	Risk:        shortcut.RiskRead,
	Safety: contract.SafetySpec{
		Effect: "read", Risk: "low",
		Confirmation: "not_required", Idempotency: "idempotent",
	},
	Contract: corecmd.ContractDecl{
		Identity: contract.ToolIdentitySpec{
			ProductID:      "aitable",
			Name:           "shortcut_record_query_empty",
			CanonicalPath:  "aitable.shortcut_record_query_empty",
			CLIPath:        "aitable +record-query-empty",
			PrimaryCLIPath: "aitable +record-query-empty",
		},
		Description: "扫描并过滤出完全没填用户字段的空行",
		Interface: &contract.InterfaceSpec{
			Mode:         "composite",
			Availability: "available",
			Reason:       "Reviewed built-in shortcut adapter: the executable CLI owns validation, optional multi-step orchestration, output projection, and confirmation; the complete command contract is not represented by one pinned MCP interface_ref.",
		},
		Selection: contract.SelectionSpec{
			AgentSummary: "扫描并过滤出完全没填用户字段的空行",
			UseWhen:      []string{"当你想清理表格、需要先找出那些所有用户字段都为空的空行时使用；扫描并返回空行列表，支持分页预算。"},
			AvoidWhen:    []string{"需要该 Shortcut 未公开的底层参数、原始响应或不同执行语义时，改用对应原子命令"},
			Examples:     []string{"dws aitable +record-query-empty --base-id B --table-id T"},
		},
	},
	Flags: []shortcut.Flag{
		{Name: "base-id", Type: shortcut.FlagString, Desc: "Base ID", Required: true},
		{Name: "table-id", Type: shortcut.FlagString, Desc: "Table ID", Required: true},
		{Name: "limit", Type: shortcut.FlagInt, Desc: "单次扫描预算，范围 [1,100]（可选）"},
		{Name: "cursor", Type: shortcut.FlagString, Desc: "分页游标（可选）；首次不传，后续原样使用上一页 nextCursor；records 为空不是错误，nextCursor 非空则继续扫，为空表示已扫完全表并正常完成"},
	},
	Tips: []string{`dws aitable +record-query-empty --base-id B --table-id T`},
	Execute: func(rt *shortcut.RuntimeContext) error {
		params := map[string]any{
			"baseId":  rt.Str("base-id"),
			"tableId": rt.Str("table-id"),
		}
		if rt.Changed("limit") {
			params["limit"] = rt.Int("limit")
		}
		if rt.Changed("cursor") {
			params["cursor"] = rt.Str("cursor")
		}
		return rt.CallMCP("query_empty_records", params)
	},
}

// RecordHistoryList 查询记录变更历史（query_record_history，server: aitable）。
var RecordHistoryList = shortcut.Shortcut{
	Service:     "aitable",
	Command:     "+record-history-list",
	Product:     serverHelper,
	Description: "按 recordId 查询单条记录的变更历史",
	Intent:      "当你要追溯某条记录曾被谁在何时改过哪些字段时使用；按 recordId 分页返回该行的变更历史。",
	Risk:        shortcut.RiskRead,
	Safety: contract.SafetySpec{
		Effect: "read", Risk: "low",
		Confirmation: "not_required", Idempotency: "idempotent",
	},
	Contract: corecmd.ContractDecl{
		Identity: contract.ToolIdentitySpec{
			ProductID:      "aitable",
			Name:           "shortcut_record_history_list",
			CanonicalPath:  "aitable.shortcut_record_history_list",
			CLIPath:        "aitable +record-history-list",
			PrimaryCLIPath: "aitable +record-history-list",
		},
		Description: "按 recordId 查询单条记录的变更历史",
		Interface: &contract.InterfaceSpec{
			Mode:         "composite",
			Availability: "available",
			Reason:       "Reviewed built-in shortcut adapter: the executable CLI owns validation, optional multi-step orchestration, output projection, and confirmation; the complete command contract is not represented by one pinned MCP interface_ref.",
		},
		Selection: contract.SelectionSpec{
			AgentSummary: "按 recordId 查询单条记录的变更历史",
			UseWhen:      []string{"当你要追溯某条记录曾被谁在何时改过哪些字段时使用；按 recordId 分页返回该行的变更历史。"},
			AvoidWhen:    []string{"需要该 Shortcut 未公开的底层参数、原始响应或不同执行语义时，改用对应原子命令"},
			Examples:     []string{"dws aitable +record-history-list --base-id B --table-id T --record-id R"},
		},
	},
	Flags: []shortcut.Flag{
		{Name: "base-id", Type: shortcut.FlagString, Desc: "Base ID", Required: true},
		{Name: "table-id", Type: shortcut.FlagString, Desc: "Table ID", Required: true},
		{Name: "record-id", Type: shortcut.FlagString, Desc: "记录 ID", Required: true},
		{Name: "offset", Type: shortcut.FlagInt, Desc: "分页偏移量，默认 0（可选）"},
		{Name: "limit", Type: shortcut.FlagInt, Desc: "每页数量，默认 20，最大 50（可选）"},
	},
	Tips: []string{`dws aitable +record-history-list --base-id B --table-id T --record-id R`},
	Execute: func(rt *shortcut.RuntimeContext) error {
		params := map[string]any{
			"baseId":   rt.Str("base-id"),
			"tableId":  rt.Str("table-id"),
			"recordId": rt.Str("record-id"),
		}
		if rt.Changed("offset") {
			params["offset"] = rt.Int("offset")
		}
		if rt.Changed("limit") {
			params["limit"] = rt.Int("limit")
		}
		return rt.CallMCP("query_record_history", params)
	},
}

// RecordShareURL 批量获取记录分享链接（get_record_share_url，server: aitable）。
var RecordShareURL = shortcut.Shortcut{
	Service:     "aitable",
	Command:     "+record-share-url",
	Product:     serverHelper,
	Description: "按 recordId 批量获取记录分享链接，单次最多 20 条",
	Intent:      "当你要把某几条记录以链接形式分享给他人（可带视图上下文）时使用；按 recordId 批量返回分享链接，单次最多 20 条。",
	Risk:        shortcut.RiskRead,
	Safety: contract.SafetySpec{
		Effect: "read", Risk: "low",
		Confirmation: "not_required", Idempotency: "idempotent",
	},
	Contract: corecmd.ContractDecl{
		Identity: contract.ToolIdentitySpec{
			ProductID:      "aitable",
			Name:           "shortcut_record_share_url",
			CanonicalPath:  "aitable.shortcut_record_share_url",
			CLIPath:        "aitable +record-share-url",
			PrimaryCLIPath: "aitable +record-share-url",
		},
		Description: "按 recordId 批量获取记录分享链接，单次最多 20 条",
		Interface: &contract.InterfaceSpec{
			Mode:         "composite",
			Availability: "available",
			Reason:       "Reviewed built-in shortcut adapter: the executable CLI owns validation, optional multi-step orchestration, output projection, and confirmation; the complete command contract is not represented by one pinned MCP interface_ref.",
		},
		Selection: contract.SelectionSpec{
			AgentSummary: "按 recordId 批量获取记录分享链接，单次最多 20 条",
			UseWhen:      []string{"当你要把某几条记录以链接形式分享给他人（可带视图上下文）时使用；按 recordId 批量返回分享链接，单次最多 20 条。"},
			AvoidWhen:    []string{"需要该 Shortcut 未公开的底层参数、原始响应或不同执行语义时，改用对应原子命令"},
			Examples:     []string{"dws aitable +record-share-url --base-id B --table-id T --record-ids rec1,rec2"},
		},
	},
	Flags: []shortcut.Flag{
		{Name: "base-id", Type: shortcut.FlagString, Desc: "Base ID", Required: true},
		{Name: "table-id", Type: shortcut.FlagString, Desc: "Table ID", Required: true},
		{Name: "record-ids", Type: shortcut.FlagStringSlice, Desc: "记录 ID 列表，单次最多 20", Required: true},
		{Name: "view-id", Type: shortcut.FlagString, Desc: "视图 ID，生成带视图上下文的链接（可选）"},
	},
	Tips: []string{`dws aitable +record-share-url --base-id B --table-id T --record-ids rec1,rec2`},
	Execute: func(rt *shortcut.RuntimeContext) error {
		params := map[string]any{
			"baseId":    rt.Str("base-id"),
			"tableId":   rt.Str("table-id"),
			"recordIds": rt.StrSlice("record-ids"),
		}
		if rt.Changed("view-id") {
			params["viewId"] = rt.Str("view-id")
		}
		return rt.CallMCP("get_record_share_url", params)
	},
}

// RecordUpsert 批量创建或更新记录（record_upsert，server: aitable）。
var RecordUpsert = shortcut.Shortcut{
	Service:     "aitable",
	Command:     "+record-upsert",
	Product:     serverHelper,
	Description: "按 recordId 自动拆分 create/update，按 100 条分片并读回验证",
	Intent:      "当一批数据中部分新增、部分更新时使用；按 recordId 拆分并以 100 条为批次写入，创建必须返回新 recordId，全部批次都需读回验证。包含创建的批次在发出前将原 token、身份和请求摘要原子保存到 DWS 配置目录 aitable/write-intents；保存失败时不发出该批写入。clientToken 仅作用于创建分组；超时或回执丢失时禁止重放整个 upsert（即使使用同一 token），按原 token 只读对账创建分组，并按输入 recordId 独立读回更新分组；创建结果不能证明更新已生效。更新分组只读核对模板（尚未执行）：dws aitable +record-query --base-id <BASE_ID> --table-id <TABLE_ID> --record-ids <RECORD_ID> --format json。" + recordWriteIntentRecoveryHelp + recordReadbackHelp + recordAttachmentRecoveryHelp + "\n\n" + aitableprotocol.RecordRecoveryReviewHelp,
	Risk:        shortcut.RiskWrite,
	Flags: []shortcut.Flag{
		{Name: "base-id", Type: shortcut.FlagString, Desc: "Base ID", Required: true},
		{Name: "table-id", Type: shortcut.FlagString, Desc: "Table ID", Required: true},
		{Name: "records", Type: shortcut.FlagString, Desc: "记录 JSON 数组，单次最多 100 条。" + aitableprotocol.RecordWriteInputHelp + aitableprotocol.AttachmentReferenceHelp, Required: true},
		{Name: "client-token", Type: shortcut.FlagString, Desc: "可选 UUID v4；写入结果不明时必须复用原值对账"},
	},
	Tips:    []string{`dws aitable +record-upsert --base-id B --table-id T --records '[{"cells":{"fldTitle":"任务"}}]' --client-token <NEW_UUID_V4>`},
	Execute: executeRecordUpsertBatches,
}

func invalidRecordWriteResult(cause error) error {
	return apperrors.NewAPI("记录写入尚未确认，或对账回执身份/结构不匹配；不能证明写入结果",
		apperrors.WithReason("invalid_record_write_result"), apperrors.WithRetryable(false),
		apperrors.WithHint("先核对 baseId/tableId/clientToken 是否为原写入值；确认无误后保留原三参数只读对账，不得据此重放或补写"),
		apperrors.WithCause(cause))
}

// RecordPrimaryDocGet 查询记录主键文档（get_cell_doc）。
var RecordPrimaryDocGet = shortcut.Shortcut{
	Service:     "aitable",
	Command:     "+record-primary-doc-get",
	Product:     serverMain,
	Description: "查询记录关联的主键文档 nodeId",
	Intent:      "当某记录已关联主键文档、你需要拿到该文档的 nodeId 以便打开或编辑时使用；返回主键文档 nodeId。",
	Risk:        shortcut.RiskRead,
	Flags: []shortcut.Flag{
		{Name: "base-id", Type: shortcut.FlagString, Desc: "Base ID", Required: true},
		{Name: "table-id", Type: shortcut.FlagString, Desc: "Table ID", Required: true},
		{Name: "record-id", Type: shortcut.FlagString, Desc: "记录 ID", Required: true},
	},
	Tips: []string{`dws aitable +record-primary-doc-get --base-id B --table-id T --record-id R`},
	Execute: func(rt *shortcut.RuntimeContext) error {
		return executeRecordPrimaryDocGet(rt)
	},
}

// RecordPrimaryDocCreate 为记录创建主键文档（create_cell_doc）。
var RecordPrimaryDocCreate = shortcut.Shortcut{
	Service:     "aitable",
	Command:     "+record-primary-doc-create",
	Product:     serverMain,
	Description: "为记录创建主键文档（幂等），fieldId 须为 primaryDoc 类型",
	Intent:      "当某记录的主键文档列还没有对应文档、你要为它新建一个时使用；幂等操作，fieldId 须为 primaryDoc 类型，会实际生成主键文档。",
	Risk:        shortcut.RiskWrite,
	Flags: []shortcut.Flag{
		{Name: "base-id", Type: shortcut.FlagString, Desc: "Base ID", Required: true},
		{Name: "table-id", Type: shortcut.FlagString, Desc: "Table ID", Required: true},
		{Name: "field-id", Type: shortcut.FlagString, Desc: "主键字段 ID（primaryDoc 类型）", Required: true},
		{Name: "record-id", Type: shortcut.FlagString, Desc: "记录 ID", Required: true},
		{Name: "doc-name", Type: shortcut.FlagString, Desc: "可选，主键文档名称"},
		{Name: "template-doc-id", Type: shortcut.FlagString, Desc: "可选，复制该模板文档内容"},
	},
	Tips: []string{`dws aitable +record-primary-doc-create --base-id B --table-id T --field-id F --record-id R`},
	Execute: func(rt *shortcut.RuntimeContext) error {
		params := map[string]any{
			"baseId":   rt.Str("base-id"),
			"tableId":  rt.Str("table-id"),
			"fieldId":  rt.Str("field-id"),
			"recordId": rt.Str("record-id"),
		}
		if rt.Changed("doc-name") {
			params["docName"] = rt.Str("doc-name")
		}
		if rt.Changed("template-doc-id") {
			params["templateDocId"] = rt.Str("template-doc-id")
		}
		return rt.CallMCP("create_cell_doc", params)
	},
}

// ─────────────────────────────────────────────────────────────
// template / attachment（server: aitable）
// ─────────────────────────────────────────────────────────────

// TemplateSearch 搜索模板（search_templates）。
var TemplateSearch = shortcut.Shortcut{
	Service:     "aitable",
	Command:     "+template-search",
	Product:     serverMain,
	Description: "按名称关键词搜索 AI 表格模板",
	Intent:      "当你要新建表格并想套用现成模板、需要先按关键词找模板（不传关键词则返回热门）时使用；返回模板列表及其模板 ID。",
	Risk:        shortcut.RiskRead,
	Safety: contract.SafetySpec{
		Effect: "read", Risk: "low",
		Confirmation: "not_required", Idempotency: "idempotent",
	},
	Contract: corecmd.ContractDecl{
		Identity: contract.ToolIdentitySpec{
			ProductID:      "aitable",
			Name:           "shortcut_template_search",
			CanonicalPath:  "aitable.shortcut_template_search",
			CLIPath:        "aitable +template-search",
			PrimaryCLIPath: "aitable +template-search",
		},
		Description: "按名称关键词搜索 AI 表格模板",
		Interface: &contract.InterfaceSpec{
			Mode:         "composite",
			Availability: "available",
			Reason:       "Reviewed built-in shortcut adapter: the executable CLI owns validation, optional multi-step orchestration, output projection, and confirmation; the complete command contract is not represented by one pinned MCP interface_ref.",
		},
		Selection: contract.SelectionSpec{
			AgentSummary: "按名称关键词搜索 AI 表格模板",
			UseWhen:      []string{"当你要新建表格并想套用现成模板、需要先按关键词找模板（不传关键词则返回热门）时使用；返回模板列表及其模板 ID。"},
			AvoidWhen:    []string{"需要该 Shortcut 未公开的底层参数、原始响应或不同执行语义时，改用对应原子命令"},
			Examples:     []string{"dws aitable +template-search --query \"项目管理\""},
		},
	},
	Flags: []shortcut.Flag{
		{Name: "query", Type: shortcut.FlagString, Desc: "模板名称关键词（可选，不传返回热门）"},
		{Name: "limit", Type: shortcut.FlagInt, Desc: "每页数量，默认 10，最大 30（可选）"},
		{Name: "cursor", Type: shortcut.FlagString, Desc: "分页游标（可选）"},
	},
	Tips: []string{`dws aitable +template-search --query "项目管理"`},
	Execute: func(rt *shortcut.RuntimeContext) error {
		params := map[string]any{}
		if rt.Changed("query") {
			params["query"] = rt.Str("query")
		}
		if rt.Changed("limit") {
			params["limit"] = rt.Int("limit")
		}
		if rt.Changed("cursor") {
			params["cursor"] = rt.Str("cursor")
		}
		data, err := rt.CallMCPData(serverMain, "search_templates", params)
		if err != nil {
			return err
		}
		templates, err := templateSearchProject(data)
		if err != nil {
			return err
		}
		return rt.Output(map[string]any{"count": len(templates), "templates": templates})
	},
}

// templateSearchProject reshapes the raw search_templates response into a clean
// {templateId, templateName} list — clean output projection. Both
// the list container and the per-item field names are probed defensively across
// candidate keys. Only an explicit array can establish a successful result.
func templateSearchProject(data map[string]any) ([]map[string]any, error) {
	raw, err := templateSearchResolveList(data)
	if err != nil {
		return nil, err
	}
	out := make([]map[string]any, 0, len(raw))
	for index, item := range raw {
		m, ok := item.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("search_templates response item %d must be an object, got %T", index, item)
		}
		row := map[string]any{}
		if v, ok := templateSearchFirst(m, "templateId", "template_id", "id"); ok {
			row["templateId"] = v
		}
		if v, ok := templateSearchFirst(m, "templateName", "template_name", "name", "title"); ok {
			row["templateName"] = v
		}
		if _, ok := row["templateId"]; !ok {
			return nil, fmt.Errorf("search_templates response item %d is missing templateId", index)
		}
		out = append(out, row)
	}
	return out, nil
}

// templateSearchResolveList locates the list payload inside the response,
// tolerating a bare top-level array container or nesting one level under a
// common envelope key.
func templateSearchResolveList(data map[string]any) ([]any, error) {
	return resolveNamedList("search_templates", data,
		[]string{"templates", "result", "data", "list", "items"},
		[]string{"templates", "list", "items", "result", "data"})
}

// templateSearchFirst returns the first present candidate key's value.
func templateSearchFirst(m map[string]any, keys ...string) (any, bool) {
	for _, k := range keys {
		if v, ok := m[k]; ok {
			return v, true
		}
	}
	return nil, false
}

// AttachmentUpload 准备附件上传（prepare_attachment_upload）。
var AttachmentUpload = shortcut.Shortcut{
	Service:     "aitable",
	Command:     "+attachment-upload",
	Product:     serverMain,
	Description: "为 attachment 字段申请 OSS 直传地址（uploadUrl / fileToken）",
	Intent:      "当你要往 attachment（附件）字段上传文件、需要先申请 OSS 直传地址时使用；返回 uploadUrl、uploadHeaders 和 fileToken，PUT 时原样携带 uploadHeaders，上传后再写入记录。",
	Risk:        shortcut.RiskWrite,
	Flags: []shortcut.Flag{
		{Name: "base-id", Type: shortcut.FlagString, Desc: "Base ID", Required: true},
		{Name: "file-name", Type: shortcut.FlagString, Desc: "文件名（含扩展名）", Required: true},
		{Name: "size", Type: shortcut.FlagInt, Desc: "文件大小（字节），须 > 0", Required: true},
		{Name: "mime-type", Type: shortcut.FlagString, Desc: "MIME type，如 image/png（可选）"},
	},
	Tips: []string{`dws aitable +attachment-upload --base-id B --file-name report.xlsx --size 204800`},
	Execute: func(rt *shortcut.RuntimeContext) error {
		params := map[string]any{
			"baseId":   rt.Str("base-id"),
			"fileName": rt.Str("file-name"),
			"size":     rt.Int("size"),
		}
		if rt.Changed("mime-type") {
			params["mimeType"] = rt.Str("mime-type")
		}
		return rt.CallMCP("prepare_attachment_upload", params)
	},
}

// ─────────────────────────────────────────────────────────────
// view: 视图管理（server: aitable）
// ─────────────────────────────────────────────────────────────

// ViewGet 获取视图详情（get_views）。
var ViewGet = shortcut.Shortcut{
	Service:     "aitable",
	Command:     "+view-get",
	Product:     serverMain,
	Description: "获取视图完整信息（列顺序、筛选、排序、分组等）",
	Intent:      "当你要了解某个视图当前的列顺序、筛选、排序、分组等完整配置以便复用或修改时使用；批量返回视图详情。" + "\n" + aitableprotocol.ConditionalFormatReadHelp,
	Risk:        shortcut.RiskRead,
	Safety: contract.SafetySpec{
		Effect: "read", Risk: "low",
		Confirmation: "not_required", Idempotency: "idempotent",
	},
	Contract: corecmd.ContractDecl{
		Identity: contract.ToolIdentitySpec{
			ProductID:      "aitable",
			Name:           "shortcut_view_get",
			CanonicalPath:  "aitable.shortcut_view_get",
			CLIPath:        "aitable +view-get",
			PrimaryCLIPath: "aitable +view-get",
		},
		Description: "获取视图完整信息（列顺序、筛选、排序、分组等）",
		Interface: &contract.InterfaceSpec{
			Mode:         "composite",
			Availability: "available",
			Reason:       "Reviewed built-in shortcut adapter: the executable CLI owns validation, optional multi-step orchestration, output projection, and confirmation; the complete command contract is not represented by one pinned MCP interface_ref.",
		},
		Selection: contract.SelectionSpec{
			AgentSummary: "获取视图完整信息（列顺序、筛选、排序、分组等）",
			UseWhen:      []string{"当你要了解某个视图当前的列顺序、筛选、排序、分组等完整配置以便复用或修改时使用；批量返回视图详情。" + "\n" + aitableprotocol.ConditionalFormatReadHelp},
			AvoidWhen:    []string{"需要该 Shortcut 未公开的底层参数、原始响应或不同执行语义时，改用对应原子命令"},
			Examples:     []string{"dws aitable +view-get --base-id B --table-id T"},
		},
	},
	Flags: []shortcut.Flag{
		{Name: "base-id", Type: shortcut.FlagString, Desc: "Base ID", Required: true},
		{Name: "table-id", Type: shortcut.FlagString, Desc: "Table ID", Required: true},
		{Name: "view-ids", Type: shortcut.FlagStringSlice, Desc: "View ID 列表，单次最多 10 个（可选）"},
	},
	Tips: []string{`dws aitable +view-get --base-id B --table-id T`},
	Execute: func(rt *shortcut.RuntimeContext) error {
		params := map[string]any{
			"baseId":  rt.Str("base-id"),
			"tableId": rt.Str("table-id"),
		}
		if rt.Changed("view-ids") {
			params["viewIds"] = rt.StrSlice("view-ids")
		}
		data, err := rt.CallMCPData(serverMain, "get_views", params)
		if err != nil {
			return err
		}
		views, err := viewGetProject(data)
		if err != nil {
			return err
		}
		return rt.Output(map[string]any{"count": len(views), "views": views})
	},
}

// viewGetProject preserves the full get_views configuration while normalizing
// identity aliases. Both
// the list container and the per-item field names are probed defensively across
// candidate keys. Only an explicit array can establish a successful result.
func viewGetProject(data map[string]any) ([]map[string]any, error) {
	raw, err := viewGetResolveList(data)
	if err != nil {
		return nil, err
	}
	out := make([]map[string]any, 0, len(raw))
	for index, item := range raw {
		m, ok := item.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("get_views response item %d must be an object, got %T", index, item)
		}
		row := make(map[string]any, len(m)+3)
		for key, value := range m {
			row[key] = value
		}
		if v, ok := viewGetFirst(m, "viewId", "view_id", "id"); ok {
			row["viewId"] = v
		}
		if v, ok := viewGetFirst(m, "viewName", "view_name", "name", "title"); ok {
			row["viewName"] = v
		}
		if v, ok := viewGetFirst(m, "viewType", "view_type", "type"); ok {
			row["viewType"] = v
		}
		if _, ok := row["viewId"]; !ok {
			return nil, fmt.Errorf("get_views response item %d is missing viewId", index)
		}
		out = append(out, row)
	}
	return out, nil
}

// viewGetResolveList locates the list payload inside the response, tolerating a
// bare top-level array container or nesting one level under a common envelope
// key.
func viewGetResolveList(data map[string]any) ([]any, error) {
	return resolveNamedList("get_views", data,
		[]string{"views", "result", "data", "list", "items"},
		[]string{"views", "list", "items", "result", "data"})
}

// viewGetFirst returns the first present candidate key's value.
func viewGetFirst(m map[string]any, keys ...string) (any, bool) {
	for _, k := range keys {
		if v, ok := m[k]; ok {
			return v, true
		}
	}
	return nil, false
}

// ViewCreate 创建视图（create_view）。
// ViewUpdate 更新视图（update_view）。
var ViewUpdate = shortcut.Shortcut{
	Service:     "aitable",
	Command:     "+view-update",
	Product:     serverMain,
	Description: "更新视图名称 / 描述 / 配置（含类型校验后的筛选）",
	Intent:      "当你要调整视图的展示——改可见列、排序、分组或改名时使用；config.filter 复用原子入口的字段类型校验、日期/人员协议归一化并读回核对。返回携带Web 对象定位参数的 url/links；实际定位由 Web 页面处理。",
	Risk:        shortcut.RiskWrite,
	Safety:      contract.SafetySpec{Effect: "write", Risk: "medium", Confirmation: "user_required", Idempotency: "unknown"},
	Contract:    aitableCompositeContractWithResult("+view-update", "更新视图并返回携带目标标识的 url/links；实际定位由 Web 页面处理", "需要修改已有视图时", "创建对象使用对应 create 入口", `dws aitable +view-update --base-id B --table-id T --view-id V --name 新视图名`, helpers.AitableObjectNavigationResultSpec()),
	Flags: []shortcut.Flag{
		{Name: "base-id", Type: shortcut.FlagString, Desc: "Base ID", Required: true},
		{Name: "table-id", Type: shortcut.FlagString, Desc: "Table ID", Required: true},
		{Name: "view-id", Type: shortcut.FlagString, Desc: "View ID", Required: true},
		{Name: "name", Type: shortcut.FlagString, Desc: "新视图名（可选）"},
		{Name: "desc", Type: shortcut.FlagString, Desc: "视图描述 JSON（可选）"},
		{Name: "config", Type: shortcut.FlagString, Desc: "视图配置更新项 JSON（可选）"},
	},
	Tips: []string{`dws aitable +view-update --base-id B --table-id T --view-id V --config '{"visibleFieldIds":["fld1"]}'`},
	Execute: func(rt *shortcut.RuntimeContext) error {
		params := map[string]any{
			"baseId":  rt.Str("base-id"),
			"tableId": rt.Str("table-id"),
			"viewId":  rt.Str("view-id"),
		}
		if rt.Changed("name") {
			params["newViewName"] = rt.Str("name")
		}
		if rt.Changed("desc") {
			d, err := parseJSONObject("desc", rt.Str("desc"))
			if err != nil {
				return err
			}
			params["viewDescription"] = d
		}
		if rt.Changed("config") {
			c, err := parseJSONObject("config", rt.Str("config"))
			if err != nil {
				return err
			}
			if _, hasFilter := c["filter"]; hasFilter {
				return executeFilteredViewUpdate(rt, params, c)
			}
			params["config"] = c
		}
		return helpers.AnnotateViewUpdateError(rt.CallMCP("update_view", params))
	},
}

// ViewDuplicate 复制视图（duplicate_view，server: aitable）。
var ViewDuplicate = shortcut.Shortcut{
	Service:     "aitable",
	Command:     "+view-duplicate",
	Product:     serverHelper,
	Description: "复制视图，生成配置相同的新视图",
	Intent:      "当你想基于某个已配置好的视图快速再造一个相同配置的视图时使用；会实际复制生成新视图。",
	Risk:        shortcut.RiskWrite,
	Flags: []shortcut.Flag{
		{Name: "base-id", Type: shortcut.FlagString, Desc: "Base ID", Required: true},
		{Name: "table-id", Type: shortcut.FlagString, Desc: "Table ID", Required: true},
		{Name: "view-id", Type: shortcut.FlagString, Desc: "源 View ID", Required: true},
		{Name: "new-name", Type: shortcut.FlagString, Desc: "新视图名（可选）"},
	},
	Tips: []string{`dws aitable +view-duplicate --base-id B --table-id T --view-id V`},
	Execute: func(rt *shortcut.RuntimeContext) error {
		params := map[string]any{
			"baseId":       rt.Str("base-id"),
			"tableId":      rt.Str("table-id"),
			"sourceViewId": rt.Str("view-id"),
		}
		if rt.Changed("new-name") {
			params["newViewName"] = rt.Str("new-name")
		}
		return rt.CallMCP("duplicate_view", params)
	},
}

// ViewDelete 删除视图（delete_view）。
var ViewDelete = shortcut.Shortcut{
	Service:     "aitable",
	Command:     "+view-delete",
	Product:     serverMain,
	Description: "删除指定视图（不可逆）",
	Intent:      "当你确认要删除某个视图时使用；不可逆，仅删除该展示视图、不影响底层记录数据。",
	Risk:        shortcut.RiskHighWrite,
	Flags: []shortcut.Flag{
		{Name: "base-id", Type: shortcut.FlagString, Desc: "Base ID", Required: true},
		{Name: "table-id", Type: shortcut.FlagString, Desc: "Table ID", Required: true},
		{Name: "view-id", Type: shortcut.FlagString, Desc: "待删除 View ID", Required: true},
	},
	Tips: []string{`dws aitable +view-delete --base-id B --table-id T --view-id V`},
	Execute: func(rt *shortcut.RuntimeContext) error {
		return rt.CallMCP("delete_view", map[string]any{
			"baseId":  rt.Str("base-id"),
			"tableId": rt.Str("table-id"),
			"viewId":  rt.Str("view-id"),
			"confirm": true,
		})
	},
}

// ViewGetLock 获取视图锁定状态（get_view_lock_status，server: aitable）。
var ViewGetLock = shortcut.Shortcut{
	Service:     "aitable",
	Command:     "+view-get-lock",
	Product:     serverHelper,
	Description: "获取视图锁定状态",
	Intent:      "当你想确认某视图是否已被锁定（以防他人误改其配置）时使用；返回该视图的锁定状态。",
	Risk:        shortcut.RiskRead,
	Safety: contract.SafetySpec{
		Effect: "read", Risk: "low",
		Confirmation: "not_required", Idempotency: "idempotent",
	},
	Contract: corecmd.ContractDecl{
		Identity: contract.ToolIdentitySpec{
			ProductID:      "aitable",
			Name:           "shortcut_view_get_lock",
			CanonicalPath:  "aitable.shortcut_view_get_lock",
			CLIPath:        "aitable +view-get-lock",
			PrimaryCLIPath: "aitable +view-get-lock",
		},
		Description: "获取视图锁定状态",
		Interface: &contract.InterfaceSpec{
			Mode:         "composite",
			Availability: "available",
			Reason:       "Reviewed built-in shortcut adapter: the executable CLI owns validation, optional multi-step orchestration, output projection, and confirmation; the complete command contract is not represented by one pinned MCP interface_ref.",
		},
		Selection: contract.SelectionSpec{
			AgentSummary: "获取视图锁定状态",
			UseWhen:      []string{"当你想确认某视图是否已被锁定（以防他人误改其配置）时使用；返回该视图的锁定状态。"},
			AvoidWhen:    []string{"需要该 Shortcut 未公开的底层参数、原始响应或不同执行语义时，改用对应原子命令"},
			Examples:     []string{"dws aitable +view-get-lock --base-id B --table-id T --view-id V"},
		},
	},
	Flags: []shortcut.Flag{
		{Name: "base-id", Type: shortcut.FlagString, Desc: "Base ID", Required: true},
		{Name: "table-id", Type: shortcut.FlagString, Desc: "Table ID", Required: true},
		{Name: "view-id", Type: shortcut.FlagString, Desc: "View ID", Required: true},
	},
	Tips: []string{`dws aitable +view-get-lock --base-id B --table-id T --view-id V`},
	Execute: func(rt *shortcut.RuntimeContext) error {
		return rt.CallMCP("get_view_lock_status", map[string]any{
			"baseId":  rt.Str("base-id"),
			"tableId": rt.Str("table-id"),
			"viewId":  rt.Str("view-id"),
		})
	},
}

// ViewLock 锁定/解锁视图（lock_or_unlock_view，server: aitable）。
var ViewLock = shortcut.Shortcut{
	Service:     "aitable",
	Command:     "+view-lock",
	Product:     serverHelper,
	Description: "锁定视图（默认）或解锁（--off）",
	Intent:      "当你要锁定视图以防止他人修改其配置、或反过来解锁时使用；默认锁定，加 --off 解锁，会实际改变视图锁定状态。",
	Risk:        shortcut.RiskWrite,
	Flags: []shortcut.Flag{
		{Name: "base-id", Type: shortcut.FlagString, Desc: "Base ID", Required: true},
		{Name: "table-id", Type: shortcut.FlagString, Desc: "Table ID", Required: true},
		{Name: "view-id", Type: shortcut.FlagString, Desc: "View ID", Required: true},
		{Name: "off", Type: shortcut.FlagBool, Desc: "传入则解锁（unlock），默认锁定（lock）"},
	},
	Tips: []string{`dws aitable +view-lock --base-id B --table-id T --view-id V`, `dws aitable +view-lock --base-id B --table-id T --view-id V --off`},
	Execute: func(rt *shortcut.RuntimeContext) error {
		action := "lock"
		if rt.Bool("off") {
			action = "unlock"
		}
		return rt.CallMCP("lock_or_unlock_view", map[string]any{
			"baseId":  rt.Str("base-id"),
			"tableId": rt.Str("table-id"),
			"viewId":  rt.Str("view-id"),
			"action":  action,
		})
	},
}

// ViewGetFrozenCols 获取视图冻结列数（get_frozen_columns_of_view，server: aitable）。
var ViewGetFrozenCols = shortcut.Shortcut{
	Service:     "aitable",
	Command:     "+view-get-frozen-cols",
	Product:     serverHelper,
	Description: "获取视图当前冻结的左侧列数",
	Intent:      "当你想知道某视图当前冻结了左侧几列时使用；返回冻结列数。",
	Risk:        shortcut.RiskRead,
	Safety: contract.SafetySpec{
		Effect: "read", Risk: "low",
		Confirmation: "not_required", Idempotency: "idempotent",
	},
	Contract: corecmd.ContractDecl{
		Identity: contract.ToolIdentitySpec{
			ProductID:      "aitable",
			Name:           "shortcut_view_get_frozen_cols",
			CanonicalPath:  "aitable.shortcut_view_get_frozen_cols",
			CLIPath:        "aitable +view-get-frozen-cols",
			PrimaryCLIPath: "aitable +view-get-frozen-cols",
		},
		Description: "获取视图当前冻结的左侧列数",
		Interface: &contract.InterfaceSpec{
			Mode:         "composite",
			Availability: "available",
			Reason:       "Reviewed built-in shortcut adapter: the executable CLI owns validation, optional multi-step orchestration, output projection, and confirmation; the complete command contract is not represented by one pinned MCP interface_ref.",
		},
		Selection: contract.SelectionSpec{
			AgentSummary: "获取视图当前冻结的左侧列数",
			UseWhen:      []string{"当你想知道某视图当前冻结了左侧几列时使用；返回冻结列数。"},
			AvoidWhen:    []string{"需要该 Shortcut 未公开的底层参数、原始响应或不同执行语义时，改用对应原子命令"},
			Examples:     []string{"dws aitable +view-get-frozen-cols --base-id B --table-id T --view-id V"},
		},
	},
	Flags: []shortcut.Flag{
		{Name: "base-id", Type: shortcut.FlagString, Desc: "Base ID", Required: true},
		{Name: "table-id", Type: shortcut.FlagString, Desc: "Table ID", Required: true},
		{Name: "view-id", Type: shortcut.FlagString, Desc: "View ID", Required: true},
	},
	Tips: []string{`dws aitable +view-get-frozen-cols --base-id B --table-id T --view-id V`},
	Execute: func(rt *shortcut.RuntimeContext) error {
		return rt.CallMCP("get_frozen_columns_of_view", map[string]any{
			"baseId":  rt.Str("base-id"),
			"tableId": rt.Str("table-id"),
			"viewId":  rt.Str("view-id"),
		})
	},
}

// ViewSetFrozenCols 设置视图冻结列数（set_frozen_columns_of_view，server: aitable）。
var ViewSetFrozenCols = shortcut.Shortcut{
	Service:     "aitable",
	Command:     "+view-set-frozen-cols",
	Product:     serverHelper,
	Description: "设置视图冻结列数（0 表示取消冻结）",
	Intent:      "当你要冻结视图左侧若干列、以便横向滚动时保持这些列可见（0 表示取消冻结）时使用；会实际修改视图冻结列数。",
	Risk:        shortcut.RiskWrite,
	Flags: []shortcut.Flag{
		{Name: "base-id", Type: shortcut.FlagString, Desc: "Base ID", Required: true},
		{Name: "table-id", Type: shortcut.FlagString, Desc: "Table ID", Required: true},
		{Name: "view-id", Type: shortcut.FlagString, Desc: "View ID", Required: true},
		{Name: "count", Type: shortcut.FlagInt, Desc: "冻结列数，须 >= 0", Required: true},
	},
	Tips: []string{`dws aitable +view-set-frozen-cols --base-id B --table-id T --view-id V --count 1`},
	Execute: func(rt *shortcut.RuntimeContext) error {
		return rt.CallMCP("set_frozen_columns_of_view", map[string]any{
			"baseId":  rt.Str("base-id"),
			"tableId": rt.Str("table-id"),
			"viewId":  rt.Str("view-id"),
			"count":   rt.Int("count"),
		})
	},
}

// ViewGetRowHeight 获取视图行高（get_cell_height_of_view，server: aitable）。
var ViewGetRowHeight = shortcut.Shortcut{
	Service:     "aitable",
	Command:     "+view-get-row-height",
	Product:     serverHelper,
	Description: "获取视图单元格行高（像素）",
	Intent:      "当你想知道某视图当前的行高档位时使用；返回单元格行高的像素值。",
	Risk:        shortcut.RiskRead,
	Safety: contract.SafetySpec{
		Effect: "read", Risk: "low",
		Confirmation: "not_required", Idempotency: "idempotent",
	},
	Contract: corecmd.ContractDecl{
		Identity: contract.ToolIdentitySpec{
			ProductID:      "aitable",
			Name:           "shortcut_view_get_row_height",
			CanonicalPath:  "aitable.shortcut_view_get_row_height",
			CLIPath:        "aitable +view-get-row-height",
			PrimaryCLIPath: "aitable +view-get-row-height",
		},
		Description: "获取视图单元格行高（像素）",
		Interface: &contract.InterfaceSpec{
			Mode:         "composite",
			Availability: "available",
			Reason:       "Reviewed built-in shortcut adapter: the executable CLI owns validation, optional multi-step orchestration, output projection, and confirmation; the complete command contract is not represented by one pinned MCP interface_ref.",
		},
		Selection: contract.SelectionSpec{
			AgentSummary: "获取视图单元格行高（像素）",
			UseWhen:      []string{"当你想知道某视图当前的行高档位时使用；返回单元格行高的像素值。"},
			AvoidWhen:    []string{"需要该 Shortcut 未公开的底层参数、原始响应或不同执行语义时，改用对应原子命令"},
			Examples:     []string{"dws aitable +view-get-row-height --base-id B --table-id T --view-id V"},
		},
	},
	Flags: []shortcut.Flag{
		{Name: "base-id", Type: shortcut.FlagString, Desc: "Base ID", Required: true},
		{Name: "table-id", Type: shortcut.FlagString, Desc: "Table ID", Required: true},
		{Name: "view-id", Type: shortcut.FlagString, Desc: "View ID", Required: true},
	},
	Tips: []string{`dws aitable +view-get-row-height --base-id B --table-id T --view-id V`},
	Execute: func(rt *shortcut.RuntimeContext) error {
		return rt.CallMCP("get_cell_height_of_view", map[string]any{
			"baseId":  rt.Str("base-id"),
			"tableId": rt.Str("table-id"),
			"viewId":  rt.Str("view-id"),
		})
	},
}

// ViewSetRowHeight 设置视图行高（set_cell_height_of_view，server: aitable）。
var ViewSetRowHeight = shortcut.Shortcut{
	Service:     "aitable",
	Command:     "+view-set-row-height",
	Product:     serverHelper,
	Description: "设置视图单元格行高（像素，合法档位 32/56/88/128）",
	Intent:      "当你要调整视图行高、让内容显示更宽松或更紧凑（合法档位 32/56/88/128）时使用；会实际修改视图行高。",
	Risk:        shortcut.RiskWrite,
	Flags: []shortcut.Flag{
		{Name: "base-id", Type: shortcut.FlagString, Desc: "Base ID", Required: true},
		{Name: "table-id", Type: shortcut.FlagString, Desc: "Table ID", Required: true},
		{Name: "view-id", Type: shortcut.FlagString, Desc: "View ID", Required: true},
		{Name: "cell-height", Type: shortcut.FlagInt, Desc: "单元格高度（像素），须 > 0", Required: true},
	},
	Tips: []string{`dws aitable +view-set-row-height --base-id B --table-id T --view-id V --cell-height 56`},
	Execute: func(rt *shortcut.RuntimeContext) error {
		return rt.CallMCP("set_cell_height_of_view", map[string]any{
			"baseId":     rt.Str("base-id"),
			"tableId":    rt.Str("table-id"),
			"viewId":     rt.Str("view-id"),
			"cellHeight": rt.Int("cell-height"),
		})
	},
}

// ViewSetFillColorRule 更新视图数据高亮规则（set_view_fill_color_rule，server: aitable）。
var ViewSetFillColorRule = shortcut.Shortcut{
	Service:     "aitable",
	Command:     "+view-set-fill-color-rule",
	Product:     serverMain,
	Description: "全量覆盖 Grid 视图的条件填色规则（传 '[]' 清空）",
	Intent:      "当你要为 Grid 视图设置条件填色（按规则给符合条件的行/单元格上色），或传空数组清空所有填色规则时使用；会全量覆盖该视图的填色规则。\n" + aitableprotocol.ConditionalFormatHelp,
	Risk:        shortcut.RiskWrite,
	Flags: []shortcut.Flag{
		{Name: "base-id", Type: shortcut.FlagString, Desc: "Base ID", Required: true},
		{Name: "table-id", Type: shortcut.FlagString, Desc: "Table ID", Required: true},
		{Name: "view-id", Type: shortcut.FlagString, Desc: "View ID", Required: true},
		{Name: "json", Type: shortcut.FlagString, Desc: "conditionalFormats JSON 数组（最多 40 条、整组替换；颜色用 red_light 等英文语义名）", Required: true},
	},
	Tips: []string{`dws aitable +view-set-fill-color-rule --base-id B --table-id T --view-id V --json '[]'`},
	Execute: func(rt *shortcut.RuntimeContext) error {
		arr, err := aitableprotocol.ParseConditionalFormatsJSON(rt.Str("json"))
		if err != nil {
			return err
		}
		return rt.CallMCP("set_view_fill_color_rule", map[string]any{
			"baseId":             rt.Str("base-id"),
			"tableId":            rt.Str("table-id"),
			"viewId":             rt.Str("view-id"),
			"conditionalFormats": arr,
		})
	},
}

// ─────────────────────────────────────────────────────────────
// form: 表单管理（server: aitable）
// ─────────────────────────────────────────────────────────────

// FormCreate 创建表单视图（create_view, viewType=FormDesigner，server: aitable）。
// FormList 列出表单视图（list_form_views，server: aitable）。
var FormList = shortcut.Shortcut{
	Service:     "aitable",
	Command:     "+form-list",
	Product:     serverHelper,
	Description: "列出指定数据表下的所有表单视图",
	Intent:      "当你要查看某数据表下已有哪些收集表单时使用；返回该表的全部表单视图列表。",
	Risk:        shortcut.RiskRead,
	Safety: contract.SafetySpec{
		Effect: "read", Risk: "low",
		Confirmation: "not_required", Idempotency: "idempotent",
	},
	Contract: corecmd.ContractDecl{
		Identity: contract.ToolIdentitySpec{
			ProductID:      "aitable",
			Name:           "shortcut_form_list",
			CanonicalPath:  "aitable.shortcut_form_list",
			CLIPath:        "aitable +form-list",
			PrimaryCLIPath: "aitable +form-list",
		},
		Description: "列出指定数据表下的所有表单视图",
		Interface: &contract.InterfaceSpec{
			Mode:         "composite",
			Availability: "available",
			Reason:       "Reviewed built-in shortcut adapter: the executable CLI owns validation, optional multi-step orchestration, output projection, and confirmation; the complete command contract is not represented by one pinned MCP interface_ref.",
		},
		Selection: contract.SelectionSpec{
			AgentSummary: "列出指定数据表下的所有表单视图",
			UseWhen:      []string{"当你要查看某数据表下已有哪些收集表单时使用；返回该表的全部表单视图列表。"},
			AvoidWhen:    []string{"需要该 Shortcut 未公开的底层参数、原始响应或不同执行语义时，改用对应原子命令"},
			Examples:     []string{"dws aitable +form-list --base-id B --table-id T"},
		},
	},
	Flags: []shortcut.Flag{
		{Name: "base-id", Type: shortcut.FlagString, Desc: "Base ID", Required: true},
		{Name: "table-id", Type: shortcut.FlagString, Desc: "Table ID", Required: true},
	},
	Tips: []string{`dws aitable +form-list --base-id B --table-id T`},
	Execute: func(rt *shortcut.RuntimeContext) error {
		data, err := rt.CallMCPData(serverHelper, "list_form_views", map[string]any{
			"baseId":  rt.Str("base-id"),
			"tableId": rt.Str("table-id"),
		})
		if err != nil {
			return err
		}
		forms, err := formListProject(data)
		if err != nil {
			return err
		}
		return rt.Output(map[string]any{"count": len(forms), "forms": forms})
	},
}

// formListProject reshapes the raw list_form_views response into a clean form
// view list ({viewId, viewName, viewType}) — clean output projection.
// Both the list container and the per-item field names are probed defensively
// across candidate keys. Only an explicit array can establish success.
func formListProject(data map[string]any) ([]map[string]any, error) {
	raw, err := formListResolveList(data)
	if err != nil {
		return nil, err
	}
	out := make([]map[string]any, 0, len(raw))
	for index, item := range raw {
		m, ok := item.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("list_form_views response item %d must be an object, got %T", index, item)
		}
		row := map[string]any{}
		if v, ok := formListFirst(m, "viewId", "view_id", "id"); ok {
			row["viewId"] = v
		}
		if v, ok := formListFirst(m, "viewName", "view_name", "name", "title"); ok {
			row["viewName"] = v
		}
		if v, ok := formListFirst(m, "viewType", "view_type", "type"); ok {
			row["viewType"] = v
		}
		if _, ok := row["viewId"]; !ok {
			return nil, fmt.Errorf("list_form_views response item %d is missing viewId", index)
		}
		out = append(out, row)
	}
	return out, nil
}

// formListResolveList locates the list payload inside the response, tolerating a
// bare top-level array container or nesting one level under a common envelope.
func formListResolveList(data map[string]any) ([]any, error) {
	return resolveNamedList("list_form_views", data,
		[]string{"forms", "views", "formViews", "result", "data", "list", "items"},
		[]string{"forms", "views", "formViews", "list", "items", "result", "data"})
}

// formListFirst returns the first present candidate key's value.
func formListFirst(m map[string]any, keys ...string) (any, bool) {
	for _, k := range keys {
		if v, ok := m[k]; ok {
			return v, true
		}
	}
	return nil, false
}

// FormDelete 删除表单（delete_form_view，server: aitable）。
var FormDelete = shortcut.Shortcut{
	Service:     "aitable",
	Command:     "+form-delete",
	Product:     serverHelper,
	Description: "删除指定表单视图（不可逆）",
	Intent:      "当你确认要删除某个收集表单时使用；不可逆，仅删除该表单视图。",
	Risk:        shortcut.RiskHighWrite,
	Flags: []shortcut.Flag{
		{Name: "base-id", Type: shortcut.FlagString, Desc: "Base ID", Required: true},
		{Name: "table-id", Type: shortcut.FlagString, Desc: "Table ID", Required: true},
		{Name: "view-id", Type: shortcut.FlagString, Desc: "表单 View ID", Required: true},
	},
	Tips: []string{`dws aitable +form-delete --base-id B --table-id T --view-id V`},
	Execute: func(rt *shortcut.RuntimeContext) error {
		return rt.CallMCP("delete_form_view", map[string]any{
			"baseId":  rt.Str("base-id"),
			"tableId": rt.Str("table-id"),
			"viewId":  rt.Str("view-id"),
		})
	},
}

// FormUpdate 更新表单配置（update_form_info，server: aitable）。
var FormUpdate = shortcut.Shortcut{
	Service:     "aitable",
	Command:     "+form-update",
	Product:     serverHelper,
	Description: "更新表单标题 / 描述",
	Intent:      "当你要修改表单对外展示的标题或说明文案时使用；会实际更新表单的标题/描述。返回携带Web 对象定位参数的 url/links；实际定位由 Web 页面处理。",
	Risk:        shortcut.RiskWrite,
	Safety:      contract.SafetySpec{Effect: "write", Risk: "medium", Confirmation: "user_required", Idempotency: "unknown"},
	Contract:    aitableCompositeContractWithResult("+form-update", "更新表单并返回携带目标标识的管理 url/links；实际定位由 Web 页面处理", "需要修改已有表单时", "创建对象使用对应 create 入口", `dws aitable +form-update --base-id B --table-id T --view-id V --title 新表单名`, helpers.AitableObjectNavigationResultSpec()),
	Flags: []shortcut.Flag{
		{Name: "base-id", Type: shortcut.FlagString, Desc: "Base ID", Required: true},
		{Name: "table-id", Type: shortcut.FlagString, Desc: "Table ID", Required: true},
		{Name: "view-id", Type: shortcut.FlagString, Desc: "表单 View ID", Required: true},
		{Name: "title", Type: shortcut.FlagString, Desc: "表单标题（可选）"},
		{Name: "description", Type: shortcut.FlagString, Desc: "表单描述（可选）"},
	},
	Tips: []string{`dws aitable +form-update --base-id B --table-id T --view-id V --title "员工信息收集"`},
	Execute: func(rt *shortcut.RuntimeContext) error {
		params := map[string]any{
			"baseId":  rt.Str("base-id"),
			"tableId": rt.Str("table-id"),
			"viewId":  rt.Str("view-id"),
		}
		if rt.Changed("title") {
			params["title"] = rt.Str("title")
		}
		if rt.Changed("description") {
			params["description"] = rt.Str("description")
		}
		return rt.CallMCP("update_form_info", params)
	},
}

// FormFieldList 列出表单字段（list_form_fields，server: aitable）。
var FormFieldList = shortcut.Shortcut{
	Service:     "aitable",
	Command:     "+form-field-list",
	Product:     serverHelper,
	Description: "列出表单视图当前可见的字段及其配置",
	Intent:      "查看表单可见字段及条件题配置；displayConditionStatus=available 时条件 null 或缺失表示无条件，unknown/unsupported/状态缺失不能证明无条件。",
	Risk:        shortcut.RiskRead,
	Safety: contract.SafetySpec{
		Effect: "read", Risk: "low",
		Confirmation: "not_required", Idempotency: "idempotent",
	},
	Contract: corecmd.ContractDecl{
		Identity: contract.ToolIdentitySpec{
			ProductID:      "aitable",
			Name:           "shortcut_form_field_list",
			CanonicalPath:  "aitable.shortcut_form_field_list",
			CLIPath:        "aitable +form-field-list",
			PrimaryCLIPath: "aitable +form-field-list",
		},
		Description: "列出表单视图当前可见的字段及其配置",
		Interface: &contract.InterfaceSpec{
			Mode:         "composite",
			Availability: "available",
			Reason:       "Reviewed built-in shortcut adapter: the executable CLI owns validation, optional multi-step orchestration, output projection, and confirmation; the complete command contract is not represented by one pinned MCP interface_ref.",
		},
		Selection: contract.SelectionSpec{
			AgentSummary: "列出表单视图当前可见的字段及其配置",
			UseWhen:      []string{"当你要查看某表单当前放出了哪些字段供填写及其是否必填等配置时使用；返回表单可见字段列表。"},
			AvoidWhen:    []string{"需要该 Shortcut 未公开的底层参数、原始响应或不同执行语义时，改用对应原子命令"},
			Examples:     []string{"dws aitable +form-field-list --base-id B --table-id T --view-id V"},
		},
	},
	Flags: []shortcut.Flag{
		{Name: "base-id", Type: shortcut.FlagString, Desc: "Base ID", Required: true},
		{Name: "table-id", Type: shortcut.FlagString, Desc: "Table ID", Required: true},
		{Name: "view-id", Type: shortcut.FlagString, Desc: "表单 View ID", Required: true},
	},
	Tips: []string{`dws aitable +form-field-list --base-id B --table-id T --view-id V`},
	Execute: func(rt *shortcut.RuntimeContext) error {
		return rt.CallMCP("list_form_fields", map[string]any{
			"baseId":  rt.Str("base-id"),
			"tableId": rt.Str("table-id"),
			"viewId":  rt.Str("view-id"),
		})
	},
}

// FormFieldUpdate 更新表单字段（update_form_field，server: aitable）。
var FormFieldUpdate = shortcut.Shortcut{
	OutputRollout: output.RolloutUnifiedActive,
	Service:       "aitable",
	Command:       "+form-field-update",
	Product:       serverHelper,
	Description:   "更新表单字段必填、描述或条件显隐",
	Intent:        "按本表单单选答案显示题目；支持单层and/or与1至20个eq，值用选项ID。clear-display-condition=true清除条件并保留必填、固定隐藏。至少一项有效更新；多项非原子。查看verificationStatus与completedOperations，pending/unknown只读核对，不自动重放。",
	Risk:          shortcut.RiskWrite,
	Safety:        contract.SafetySpec{Effect: "write", Risk: "medium", Confirmation: "user_required", Idempotency: "unknown"},
	Contract: corecmd.ContractDecl{
		Identity:    contract.ToolIdentitySpec{ProductID: "aitable", Name: "shortcut_form_field_update", CanonicalPath: "aitable.shortcut_form_field_update", CLIPath: "aitable +form-field-update", PrimaryCLIPath: "aitable +form-field-update"},
		Description: "更新表单字段必填、描述和条件显隐，并独立读回。",
		Interface:   &contract.InterfaceSpec{Mode: "composite", Availability: "available", Reason: reviewedAITableShortcutInterfaceReason},
		Selection: contract.SelectionSpec{
			AgentSummary: "修改表单题目条件显隐、必填或描述。",
			UseWhen:      []string{"需要在是否担任管理岗等单选为是时显示题目，并保留必填时"},
			AvoidWhen:    []string{"永久隐藏用 +form-field-hide；只读当前配置用 +form-field-list"},
			Examples:     []string{"dws aitable +form-field-update --base-id B --table-id T --view-id V --field-id F --required true"},
		},
		Parameters: helpers.AitableFormFieldUpdateParameters(),
		Result:     helpers.AitableFormFieldUpdateResultSpec(),
	},
	Constraints: []shortcut.Constraint{{Kind: shortcut.ConstraintCustom, Flags: []string{"required", "field-description", "display-condition", "clear-display-condition"}, Description: helpers.AitableFormFieldUpdateConstraint}},
	Validate: func(rt *shortcut.RuntimeContext) error {
		_, err := helpers.AitableFormFieldUpdateParams(rt.Command())
		return err
	},
	Flags: []shortcut.Flag{
		{Name: "base-id", Type: shortcut.FlagString, Desc: "Base ID", Required: true},
		{Name: "table-id", Type: shortcut.FlagString, Desc: "Table ID", Required: true},
		{Name: "view-id", Type: shortcut.FlagString, Desc: "表单 View ID", Required: true},
		{Name: "field-id", Type: shortcut.FlagString, Desc: "Field ID", Required: true},
		{Name: "required", Type: shortcut.FlagBool, Desc: "是否必填（可选）；" + helpers.AitableFormFieldUpdateConstraint},
		{Name: "field-description", Type: shortcut.FlagString, Desc: "字段描述（可选）；空字符串省略，纯空白报错；" + helpers.AitableFormFieldUpdateConstraint},
		{Name: "display-condition", Type: shortcut.FlagString, Desc: "整体替换显示条件 JSON：单层and/or与1至20个eq [字段ID,选项ID]；" + helpers.AitableFormFieldUpdateConstraint},
		{Name: "clear-display-condition", Type: shortcut.FlagBool, Desc: "仅true清除条件，保留必填和固定隐藏；" + helpers.AitableFormFieldUpdateConstraint},
	},
	Tips: []string{`dws aitable +form-field-update --base-id B --table-id T --view-id V --field-id F --required true`},
	Execute: func(rt *shortcut.RuntimeContext) error {
		params, err := helpers.AitableFormFieldUpdateParams(rt.Command())
		if err != nil {
			return err
		}
		for key, value := range map[string]any{
			"baseId":  rt.Str("base-id"),
			"tableId": rt.Str("table-id"),
			"viewId":  rt.Str("view-id"),
			"fieldId": rt.Str("field-id"),
		} {
			params[key] = value
		}
		return helpers.RunAitableFormFieldUpdate(rt.Command(), params)
	},
}

// FormFieldHide 切换表单字段隐藏（update_form_field_hidden，server: aitable）。
var FormFieldHide = shortcut.Shortcut{
	Service:     "aitable",
	Command:     "+form-field-hide",
	Product:     serverHelper,
	Description: "切换表单字段的隐藏/显示状态",
	Intent:      "当你要在表单里隐藏或重新显示某个字段时使用；会实际切换该字段在表单中的显示状态。",
	Risk:        shortcut.RiskWrite,
	Flags: []shortcut.Flag{
		{Name: "base-id", Type: shortcut.FlagString, Desc: "Base ID", Required: true},
		{Name: "table-id", Type: shortcut.FlagString, Desc: "Table ID", Required: true},
		{Name: "view-id", Type: shortcut.FlagString, Desc: "表单 View ID", Required: true},
		{Name: "field-id", Type: shortcut.FlagString, Desc: "Field ID", Required: true},
		{Name: "hidden", Type: shortcut.FlagBool, Desc: "true 隐藏 / false 显示", Required: true},
	},
	Tips: []string{`dws aitable +form-field-hide --base-id B --table-id T --view-id V --field-id F --hidden true`},
	Execute: func(rt *shortcut.RuntimeContext) error {
		return rt.CallMCP("update_form_field_hidden", map[string]any{
			"baseId":  rt.Str("base-id"),
			"tableId": rt.Str("table-id"),
			"viewId":  rt.Str("view-id"),
			"fieldId": rt.Str("field-id"),
			"hidden":  rt.Bool("hidden"),
		})
	},
}

// FormShareGet 获取表单分享配置（get_share_form_config，server: aitable）。
var FormShareGet = shortcut.Shortcut{
	OutputRollout: output.RolloutUnifiedActive,
	Service:       "aitable",
	Command:       "+form-share-get",
	Product:       serverHelper,
	Description:   "读取表单分享配置及服务端真实 UUID、状态和封面",
	Intent:        "当你要查看某视图是否已分享，或诊断 shareFormUuid、status、formCover 时使用；该命令只读，不修改 CP。",
	Risk:          shortcut.RiskRead,
	Safety: contract.SafetySpec{
		Effect: "read", Risk: "low",
		Confirmation: "not_required", Idempotency: "idempotent",
	},
	Contract: corecmd.ContractDecl{
		Identity: contract.ToolIdentitySpec{
			ProductID:      "aitable",
			Name:           "shortcut_form_share_get",
			CanonicalPath:  "aitable.shortcut_form_share_get",
			CLIPath:        "aitable +form-share-get",
			PrimaryCLIPath: "aitable +form-share-get",
		},
		Description: "读取表单分享配置及服务端真实 UUID、状态和封面",
		Interface: &contract.InterfaceSpec{
			Mode:         "composite",
			Availability: "available",
			Reason:       "Reviewed built-in shortcut adapter: the executable CLI owns validation, optional multi-step orchestration, output projection, and confirmation; the complete command contract is not represented by one pinned MCP interface_ref.",
		},
		Selection: contract.SelectionSpec{
			AgentSummary: "读取表单分享配置及服务端真实 UUID、状态和封面",
			UseWhen:      []string{"当你要查看某视图是否已分享，或诊断 shareFormUuid、status、formCover 时使用；该命令只读，不修改 CP。"},
			AvoidWhen:    []string{"需要该 Shortcut 未公开的底层参数、原始响应或不同执行语义时，改用对应原子命令"},
			Examples:     []string{"dws aitable +form-share-get --base-id B --table-id T --view-id V"},
		},
		Result: helpers.AitableFormShareGetResultSpec(),
	},
	Flags: []shortcut.Flag{
		{Name: "base-id", Type: shortcut.FlagString, Desc: "Base ID", Required: true},
		{Name: "table-id", Type: shortcut.FlagString, Desc: "Table ID", Required: true},
		{Name: "view-id", Type: shortcut.FlagString, Desc: "View ID", Required: true},
	},
	Tips: []string{`dws aitable +form-share-get --base-id B --table-id T --view-id V`},
	Execute: func(rt *shortcut.RuntimeContext) error {
		return executeFormShareMCP(rt, "get_share_form_config", map[string]any{
			"baseId":  rt.Str("base-id"),
			"tableId": rt.Str("table-id"),
			"viewId":  rt.Str("view-id"),
		}, false)
	},
}

// FormShareUpdate 更新分享表单配置（update_share_form，server: aitable）。
var FormShareUpdate = shortcut.Shortcut{
	OutputRollout: output.RolloutUnifiedActive,
	Service:       "aitable",
	Command:       "+form-share-update",
	Product:       serverHelper,
	Description:   "部分更新分享表单配置，并返回经服务端回读和 CP 投影校验的真实终态",
	Intent:        "回答契约：用户仅询问用法时，最终回答必须先给出完整命令；缺少必填 ID 时则给出带明确占位符的完整命令模板，禁止猜测。随后明确说明“未传入的分享配置保持原值”；不得执行目标写操作或声称已经执行。发现门禁：即使 Skill 或参考文档已提供完整示例，回答前也必须实际执行一次且仅执行一次目标 leaf 的安全 help/schema 查询；不得仅依据 Skill 或参考文档直接作答。第一行已有的必填值必须原样使用，缺少的值保留为 <BASE_ID>、<TABLE_ID>、<VIEW_ID> 等明确占位符；仅当存在占位符时第二行才说明需要替换的占位符，已知短 ID 也不能要求替换。最终只输出两行纯文本，无标题或代码围栏；第一行必须保留 --format json；所有 ID 已知时第二行原样为：未传入的分享配置保持原值。本次仅查询 help/schema，未执行写操作。仅询问写法时唯一允许的查询是 dws schema --cli-path \"aitable +form-share-update\" --compact --format json，成功后不再查询 help/schema。当你要开启、关闭或调整表单分享配置时使用；新建表单首次开启分享且已知标题时，同一次调用传入 --form-name；未传入的配置保持原值。成功后检查 shareFormUuid、status、formCover、cpSynced、verified 和 unverified；权限、匿名、查看范围、通知、时间及封面等已回读配置按语义比对，缺少回读或资源对应证明时保留 unverified。成员不可用提示保留在 data.warnings，null 不代表成员清空；只有 cpSynced=true 才表示闭环完成；cpSynced=false/缺失/类型错误、enabled/status 相互矛盾或其他必需字段无效时返回 partial_failure 和退出码7；原始回执在 data.succeeded[0].response，失败信息在 data.failed[0].error，含 execution_started=true，不自动重放写入；部分失败不得当作成功；DWS 不自行调用第二个 View 更新命令补偿 CP。get 不返回 cpSynced，不能用 get 回读该字段或确认 CP 已恢复；只能诊断分享配置，CP 未确认时需服务端诊断。即使外层仍为 ok=true 或返回结构不符合契约，也不得为再次校验 CP 而执行或建议重发 form share update / +form-share-update（包括稍后传相同配置）；诊断不能新增写入，只保留回执并交由服务端排查。",
	Risk:          shortcut.RiskWrite,
	Safety: contract.SafetySpec{
		Effect: "write", Risk: "medium",
		Confirmation: "user_required", Idempotency: "unknown",
	},
	Contract: corecmd.ContractDecl{
		Identity: contract.ToolIdentitySpec{
			ProductID:      "aitable",
			Name:           "shortcut_form_share_update",
			CanonicalPath:  "aitable.shortcut_form_share_update",
			CLIPath:        "aitable +form-share-update",
			PrimaryCLIPath: "aitable +form-share-update",
		},
		Description: "部分更新分享表单配置，并返回经服务端回读和 CP 投影校验的真实终态",
		Interface: &contract.InterfaceSpec{
			Mode:         "composite",
			Availability: "available",
			Reason:       "Reviewed built-in shortcut adapter: the executable CLI owns validation, optional multi-step orchestration, output projection, and confirmation; the complete command contract is not represented by one pinned MCP interface_ref.",
		},
		Selection: contract.SelectionSpec{
			AgentSummary: "部分更新表单分享配置，并返回真实 UUID、状态、封面及 CP 同步结果",
			UseWhen:      []string{"需要通过内置 +form-share-update Shortcut 开启、关闭或调整表单分享配置时；成功后检查 shareFormUuid、status、formCover、cpSynced，新建表单已知标题时同一次调用传入 --form-name"},
			AvoidWhen:    []string{"只查询用 +form-share-get；DWS 不自行调用第二个 View 更新命令补偿 CP"},
			Examples:     []string{`dws aitable +form-share-update --base-id B --table-id T --view-id V --enabled true --form-name "活动报名" --format json`},
		},
		Result: helpers.AitableFormShareUpdateResultSpec(),
	},
	Flags: []shortcut.Flag{
		{Name: "base-id", Type: shortcut.FlagString, Desc: "Base ID", Required: true},
		{Name: "table-id", Type: shortcut.FlagString, Desc: "Table ID", Required: true},
		{Name: "view-id", Type: shortcut.FlagString, Desc: "View ID", Required: true},
		// 布尔更新项保留字符串 flag，以兼容已有的 "--enabled false" 空格写法；调用 MCP 前再转为 JSON boolean。
		{Name: "enabled", Type: shortcut.FlagString, Desc: "分享开关", Enum: []string{"true", "false"}},
		{Name: "auth-type-code", Type: shortcut.FlagInt, Desc: "授权类型 code：0 企业内成员，1 钉钉用户，2 指定成员，6 免登录，3/4/5 为教育业务"},
		{Name: "auth-data", Type: shortcut.FlagString, Desc: "指定成员：当前组织 userId，逗号分隔，1-100 人；不接受内部 uid；非指定成员模式可显式传空字符串清除残留授权，未传保持原值"},
		{Name: "submit-times-limit", Type: shortcut.FlagInt, Desc: "所有人合计提交次数上限"},
		{Name: "submit-times-user-limit", Type: shortcut.FlagInt, Desc: "单用户提交限制 code：0 不限制，1 仅一次，2 每天一次，3 每周期一次"},
		{Name: "form-start-time", Type: shortcut.FlagInt, Desc: "表单生效时间，毫秒时间戳"},
		{Name: "form-end-time", Type: shortcut.FlagInt, Desc: "表单失效时间，毫秒时间戳"},
		{Name: "form-start-at", Type: shortcut.FlagString, Desc: "表单生效时间，带时区的 RFC3339"},
		{Name: "form-end-at", Type: shortcut.FlagString, Desc: "表单失效时间，带时区的 RFC3339"},
		{Name: "form-name", Type: shortcut.FlagString, Desc: "分享表单名称；新建表单首次开启分享时传入已知标题"},
		{Name: "form-desc", Type: shortcut.FlagString, Desc: "分享表单描述"},
		{Name: "anonymous-submit", Type: shortcut.FlagString, Desc: "是否匿名提交（不同于免登录）；免登录时必须为 true", Enum: []string{"true", "false"}},
		{Name: "load-last-submit", Type: shortcut.FlagString, Desc: "是否允许提交后查看/修改；免登录时必须为 false", Enum: []string{"true", "false"}},
		{Name: "submit-record-view-mode", Type: shortcut.FlagInt, Desc: "提交后查看范围：0 最近一次，1 全部历史", Enum: []string{"0", "1"}},
		{Name: "reply-notice", Type: shortcut.FlagString, Desc: "有人填写后是否通知分享人", Enum: []string{"true", "false"}},
		{Name: "share-uid-list", Type: shortcut.FlagString, Desc: "回复通知接收人的 userId，逗号分隔，最多 100 人；空字符串清除"},
		{Name: "form-cover", Type: shortcut.FlagString, Desc: helpers.FormCoverURLDescription},
		{Name: "form-cover-file", Type: shortcut.FlagString, Desc: "本地 PNG/JPEG/GIF 图片，最大 10 MiB；上传后同步页面与分享卡片"},
		{Name: "form-cover-resource-id", Type: shortcut.FlagString, Desc: helpers.FormCoverResourceDescription},
	},
	Constraints: []shortcut.Constraint{{
		Kind:         shortcut.ConstraintAtLeastOne,
		PresenceOnly: true,
		Description:  "至少显式传入一个更新参数；空字符串也算更新，未传参数保持原值",
		Flags: []string{
			"enabled", "auth-type-code", "auth-data", "submit-times-limit", "submit-times-user-limit",
			"form-start-time", "form-end-time", "form-name", "form-desc", "anonymous-submit",
			"form-start-at", "form-end-at", "load-last-submit", "reply-notice", "share-uid-list",
			"submit-record-view-mode", "form-cover", "form-cover-file", "form-cover-resource-id",
		},
	}, {Kind: shortcut.ConstraintMutuallyExclusive, Flags: []string{"form-cover", "form-cover-file", "form-cover-resource-id"}},
		{Kind: shortcut.ConstraintMutuallyExclusive, Flags: []string{"form-start-time", "form-start-at"}},
		{Kind: shortcut.ConstraintMutuallyExclusive, Flags: []string{"form-end-time", "form-end-at"}}},
	Tips: []string{
		`dws aitable +form-share-update --base-id B --table-id T --view-id V --enabled true --form-name "活动报名" --format json`,
		`dws aitable +form-share-update --base-id B --table-id T --view-id V --form-name "活动报名" --anonymous-submit true --format json`,
	},
	Execute: func(rt *shortcut.RuntimeContext) error {
		params := map[string]any{
			"baseId":  rt.Str("base-id"),
			"tableId": rt.Str("table-id"),
			"viewId":  rt.Str("view-id"),
		}
		for name, property := range map[string]string{
			"enabled": "enabled", "anonymous-submit": "anonymousSubmit",
			"load-last-submit": "loadLastSubmit", "reply-notice": "replyNotice",
		} {
			if rt.Changed(name) {
				params[property] = strings.EqualFold(rt.Str(name), "true")
			}
		}
		for name, property := range map[string]string{"form-start-at": "formStartTime", "form-end-at": "formEndTime"} {
			if rt.Changed(name) {
				value, err := helpers.ParseFormShareTime(rt.Str(name), name)
				if err != nil {
					return err
				}
				params[property] = value
			}
		}
		for name, property := range map[string]string{
			"auth-type-code": "authTypeCode", "submit-times-limit": "submitTimesLimit",
			"submit-times-user-limit": "submitTimesUserLimit", "form-start-time": "formStartTime",
			"form-end-time": "formEndTime",
		} {
			if rt.Changed(name) {
				params[property] = rt.Int(name)
			}
		}
		for name, property := range map[string]string{
			"auth-data": "authData", "form-name": "formName", "form-desc": "formDesc",
			"share-uid-list": "shareUidList", "form-cover": "formCover", "form-cover-resource-id": "formCoverResourceId",
		} {
			if rt.Changed(name) {
				value := rt.Str(name)
				if name == "form-cover" || name == "form-cover-resource-id" {
					// Str trims whitespace; cover validation must inspect the original input and reject padding.
					value, _ = rt.Command().Flags().GetString(name)
				}
				params[property] = value
			}
		}
		if rt.Changed("submit-record-view-mode") {
			// Runtime validates the declared Enum before Execute; keep a single validation boundary.
			params["submitRecordViewMode"] = rt.Int("submit-record-view-mode")
		}
		return helpers.RunAitableFormShareUpdate(rt.Command(), params, func(args map[string]any) error {
			return executeFormShareMCP(rt, "update_share_form", args, true)
		})
	},
}

func executeFormShareMCP(rt *shortcut.RuntimeContext, tool string, params map[string]any, write bool) error {
	if rt.DryRun() {
		return rt.CallMCP(tool, params)
	}
	// CallMCPData/CallMCPWriteDataStrict return the raw MCP envelope
	// {"success":..,"data":..} (see runner.callMCPData/callMCPWriteData: plain
	// json.Unmarshal, no envelope stripping). Extracting envelope["data"] here is
	// the single required unwrap, mirroring the atomic path in helpers/aitable.go;
	// it is not a double-unwrap.
	var (
		envelope map[string]any
		err      error
	)
	if write {
		envelope, err = rt.CallMCPWriteDataStrict(serverHelper, tool, params)
	} else {
		envelope, err = rt.CallMCPData(serverHelper, tool, params)
	}
	if err != nil {
		return err
	}
	if write {
		return output.StoreResult(rt.Command().Context(), helpers.AitableFormShareUpdateResult(envelope, params))
	}
	result, err := helpers.AitableFormShareGetResult(envelope)
	if err != nil {
		return err
	}
	return output.StoreResult(rt.Command().Context(), result)
}

// ─────────────────────────────────────────────────────────────
// workflow: 自动化工作流（server: aitable）
// ─────────────────────────────────────────────────────────────

// WorkflowEnable 启用工作流（enable_workflow）。
var WorkflowEnable = shortcut.Shortcut{
	Service:     "aitable",
	Command:     "+workflow-enable",
	Product:     serverHelper,
	Description: "启用指定 Base 中的自动化工作流",
	Intent:      "当你要启用某个已配置好的自动化工作流、让它重新生效时使用；会实际把该 workflow 置为启用。",
	Risk:        shortcut.RiskWrite,
	Flags: []shortcut.Flag{
		{Name: "base-id", Type: shortcut.FlagString, Desc: "Base ID", Required: true},
		{Name: "workflow-id", Type: shortcut.FlagString, Desc: "Workflow ID", Required: true},
	},
	Tips: []string{`dws aitable +workflow-enable --base-id B --workflow-id W`},
	Execute: func(rt *shortcut.RuntimeContext) error {
		return rt.CallMCP("enable_workflow", map[string]any{
			"baseId":     rt.Str("base-id"),
			"workflowId": rt.Str("workflow-id"),
		})
	},
}

// WorkflowDisable 禁用工作流（disable_workflow）。
var WorkflowDisable = shortcut.Shortcut{
	Service:     "aitable",
	Command:     "+workflow-disable",
	Product:     serverHelper,
	Description: "禁用指定 Base 中的自动化工作流（影响业务自动化）",
	Intent:      "当你要停用某个自动化工作流时使用；会实际停用该 workflow，可能中断依赖它的业务自动化，请谨慎确认。",
	Risk:        shortcut.RiskHighWrite,
	Flags: []shortcut.Flag{
		{Name: "base-id", Type: shortcut.FlagString, Desc: "Base ID", Required: true},
		{Name: "workflow-id", Type: shortcut.FlagString, Desc: "Workflow ID", Required: true},
	},
	Tips: []string{`dws aitable +workflow-disable --base-id B --workflow-id W`},
	Execute: func(rt *shortcut.RuntimeContext) error {
		return rt.CallMCP("disable_workflow", map[string]any{
			"baseId":     rt.Str("base-id"),
			"workflowId": rt.Str("workflow-id"),
		})
	},
}

// WorkflowGet 获取工作流详情（get_workflow）。
var WorkflowGet = shortcut.Shortcut{
	Service:     "aitable",
	Command:     "+workflow-get",
	Product:     serverHelper,
	Description: "获取单个自动化工作流的详细信息",
	Intent:      "当你要查看某个自动化工作流的触发条件与执行动作等详情时使用；返回单个 workflow 的完整信息。",
	Risk:        shortcut.RiskRead,
	Flags: []shortcut.Flag{
		{Name: "base-id", Type: shortcut.FlagString, Desc: "Base ID", Required: true},
		{Name: "workflow-id", Type: shortcut.FlagString, Desc: "Workflow ID", Required: true},
	},
	Tips: []string{`dws aitable +workflow-get --base-id B --workflow-id W`},
	Execute: func(rt *shortcut.RuntimeContext) error {
		return rt.CallMCP("get_workflow", map[string]any{
			"baseId":     rt.Str("base-id"),
			"workflowId": rt.Str("workflow-id"),
		})
	},
}

// WorkflowList 列出工作流（list_workflows）。
var WorkflowList = shortcut.Shortcut{
	Service:     "aitable",
	Command:     "+workflow-list",
	Product:     serverHelper,
	Description: "列出指定 Base 中的自动化工作流（分页）",
	Intent:      "当你想了解某 Base 里配置了哪些自动化工作流及其开关状态时使用；分页返回 workflow 列表。",
	Risk:        shortcut.RiskRead,
	Flags: []shortcut.Flag{
		{Name: "base-id", Type: shortcut.FlagString, Desc: "Base ID", Required: true},
		{Name: "limit", Type: shortcut.FlagInt, Desc: "每页数量，默认 20，最大 100（可选）"},
		{Name: "all", Type: shortcut.FlagBool, Desc: "有界遍历全部工作流"},
		{Name: "page-limit", Type: shortcut.FlagInt, Default: "50", Desc: "全量遍历页数上限，1-1000"},
		{Name: "status", Type: shortcut.FlagString, Desc: "在完整集合中过滤状态，必须 --all", Enum: []string{"enabled", "disabled"}},
		{Name: "offset", Type: shortcut.FlagInt, Desc: "分页偏移量，默认 0（可选）"},
	},
	Tips:    []string{`dws aitable +workflow-list --base-id B`},
	Execute: executeWorkflowList,
}

// workflowListProject reshapes the raw list_workflows response into a clean
// workflow list ({workflowId, name, status/enabled}) — output-projection
// clean output projection. Only an explicit array can establish success.
func workflowListProject(data map[string]any) ([]map[string]any, error) {
	raw, err := workflowListResolveList(data)
	if err != nil {
		return nil, err
	}
	out := make([]map[string]any, 0, len(raw))
	for index, item := range raw {
		m, ok := item.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("list_workflows response item %d must be an object, got %T", index, item)
		}
		row := map[string]any{}
		if v, ok := workflowListFirst(m, "workflowId", "flowId", "workflow_id", "id"); ok {
			row["workflowId"] = v
		}
		if v, ok := workflowListFirst(m, "name", "workflowName", "title"); ok {
			row["name"] = v
		}
		if v, ok := workflowListFirst(m, "status", "enabled", "isEnabled", "state"); ok {
			row["status"] = v
		}
		if _, ok := row["workflowId"]; !ok {
			return nil, fmt.Errorf("list_workflows response item %d is missing workflowId", index)
		}
		out = append(out, row)
	}
	return out, nil
}

// workflowListResolveList locates the list payload inside the response,
// tolerating a bare top-level array container or nesting one level under a
// common envelope.
func workflowListResolveList(data map[string]any) ([]any, error) {
	return resolveNamedList("list_workflows", data,
		[]string{"workflows", "result", "data", "list", "items"},
		[]string{"workflows", "list", "items", "result", "data"})
}

// workflowListFirst returns the first present candidate key's value.
func workflowListFirst(m map[string]any, keys ...string) (any, bool) {
	for _, k := range keys {
		if v, ok := m[k]; ok {
			return v, true
		}
	}
	return nil, false
}

// ─────────────────────────────────────────────────────────────
// dashboard: 仪表盘管理（server: aitable）
// ─────────────────────────────────────────────────────────────

// DashboardConfigExample 获取仪表盘配置示例（get_dashboard_config_example）。
var DashboardConfigExample = shortcut.Shortcut{
	Service:     "aitable",
	Command:     "+dashboard-config-example",
	Product:     serverMain,
	Description: "获取 dashboard config 的结构示例",
	Intent:      "当你准备创建或更新仪表盘、需要先了解 dashboard config 的字段结构长什么样时使用；返回一份配置结构示例供参考。",
	Risk:        shortcut.RiskRead,
	Safety: contract.SafetySpec{
		Effect: "read", Risk: "low",
		Confirmation: "not_required", Idempotency: "idempotent",
	},
	Contract: corecmd.ContractDecl{
		Identity: contract.ToolIdentitySpec{
			ProductID:      "aitable",
			Name:           "shortcut_dashboard_config_example",
			CanonicalPath:  "aitable.shortcut_dashboard_config_example",
			CLIPath:        "aitable +dashboard-config-example",
			PrimaryCLIPath: "aitable +dashboard-config-example",
		},
		Description: "获取 dashboard config 的结构示例",
		Interface: &contract.InterfaceSpec{
			Mode:         "composite",
			Availability: "available",
			Reason:       "Reviewed built-in shortcut adapter: the executable CLI owns validation, optional multi-step orchestration, output projection, and confirmation; the complete command contract is not represented by one pinned MCP interface_ref.",
		},
		Selection: contract.SelectionSpec{
			AgentSummary: "获取 dashboard config 的结构示例",
			UseWhen:      []string{"当你准备创建或更新仪表盘、需要先了解 dashboard config 的字段结构长什么样时使用；返回一份配置结构示例供参考。"},
			AvoidWhen:    []string{"需要该 Shortcut 未公开的底层参数、原始响应或不同执行语义时，改用对应原子命令"},
			Examples:     []string{"dws aitable +dashboard-config-example"},
		},
	},
	Tips: []string{`dws aitable +dashboard-config-example`},
	Execute: func(rt *shortcut.RuntimeContext) error {
		return rt.CallMCP("get_dashboard_config_example", map[string]any{})
	},
}

// DashboardGet 获取仪表盘信息（get_dashboard）。
var DashboardGet = shortcut.Shortcut{
	// Preserve the established raw MCP JSON while validating the reviewed
	// result contract in shadow. Moving to unified output is a separate rollout.
	OutputRollout: output.RolloutDualValidate,
	Service:       "aitable",
	Command:       "+dashboard-get",
	Product:       serverMain,
	Description:   "获取指定 dashboard 的详细信息（含只读 schemaVersion 类型证据与 charts summary）",
	Intent:        "当你要查看某仪表盘的配置详情、规划 12/48 列根布局或获取 chartId 时使用；原样保留 meta.schemaVersion 与 schemaVersionTypeVerified。",
	Risk:          shortcut.RiskRead,
	Safety: contract.SafetySpec{
		Effect: "read", Risk: "low",
		Confirmation: "not_required", Idempotency: "idempotent",
	},
	Contract: corecmd.ContractDecl{
		Identity: contract.ToolIdentitySpec{
			ProductID:      "aitable",
			Name:           "shortcut_dashboard_get",
			CanonicalPath:  "aitable.shortcut_dashboard_get",
			CLIPath:        "aitable +dashboard-get",
			PrimaryCLIPath: "aitable +dashboard-get",
		},
		Description: "获取指定 dashboard 的详细信息（含只读 schemaVersion 类型证据与 charts summary）",
		Interface: &contract.InterfaceSpec{
			Mode:         "composite",
			Availability: "available",
			Reason:       "Reviewed built-in shortcut adapter: the executable CLI owns validation, optional multi-step orchestration, output projection, and confirmation; the complete command contract is not represented by one pinned MCP interface_ref.",
		},
		Selection: contract.SelectionSpec{
			AgentSummary: "获取指定 dashboard 的详细信息（含只读 schemaVersion 类型证据与 charts summary）",
			UseWhen:      []string{"当你要查看某仪表盘的配置详情、规划 12/48 列根布局或获取 chartId 时使用；原样保留 meta.schemaVersion 与 schemaVersionTypeVerified。"},
			AvoidWhen:    []string{"需要该 Shortcut 未公开的底层参数、原始响应或不同执行语义时，改用对应原子命令"},
			Examples:     []string{"dws aitable +dashboard-get --base-id B --dashboard-id D"},
		},
		Result: dashboardGetResultSpec(),
	},
	Flags: []shortcut.Flag{
		{Name: "base-id", Type: shortcut.FlagString, Desc: "Base ID", Required: true},
		{Name: "dashboard-id", Type: shortcut.FlagString, Desc: "Dashboard ID", Required: true},
	},
	Tips: []string{`dws aitable +dashboard-get --base-id B --dashboard-id D`},
	Execute: func(rt *shortcut.RuntimeContext) error {
		return rt.CallMCP("get_dashboard", map[string]any{
			"baseId":      rt.Str("base-id"),
			"dashboardId": rt.Str("dashboard-id"),
		})
	},
}

// DashboardCreate 创建仪表盘（create_dashboard）。
// DashboardUpdate 更新仪表盘（update_dashboard）。
var DashboardUpdate = shortcut.Shortcut{
	Service:     "aitable",
	Command:     "+dashboard-update",
	Product:     serverMain,
	Description: "更新指定 dashboard 的配置",
	Intent:      "当你要修改仪表盘的名称或整体配置时使用；会实际更新指定 dashboard 的配置。",
	Risk:        shortcut.RiskWrite,
	Flags: []shortcut.Flag{
		{Name: "base-id", Type: shortcut.FlagString, Desc: "Base ID", Required: true},
		{Name: "dashboard-id", Type: shortcut.FlagString, Desc: "Dashboard ID", Required: true},
		{Name: "config", Type: shortcut.FlagString, Desc: "dashboard 配置 JSON（可选，与 --name 二选一）"},
		{Name: "name", Type: shortcut.FlagString, Desc: "dashboard 名称（可选，与 --config 二选一）"},
	},
	Tips: []string{`dws aitable +dashboard-update --base-id B --dashboard-id D --name "新名称"`},
	Execute: func(rt *shortcut.RuntimeContext) error {
		cfg := map[string]any{}
		if rt.Changed("config") {
			m, err := parseJSONObject("config", rt.Str("config"))
			if err != nil {
				return err
			}
			cfg = m
		}
		if rt.Changed("name") {
			cfg["name"] = rt.Str("name")
		}
		if len(cfg) == 0 {
			return fmt.Errorf("必须指定 --config 或 --name")
		}
		return rt.CallMCP("update_dashboard", map[string]any{
			"baseId":      rt.Str("base-id"),
			"dashboardId": rt.Str("dashboard-id"),
			"config":      cfg,
		})
	},
}

// DashboardDelete 删除仪表盘（delete_dashboard）。
var DashboardDelete = shortcut.Shortcut{
	Service:     "aitable",
	Command:     "+dashboard-delete",
	Product:     serverMain,
	Description: "删除指定 dashboard（级联删除其 chart，不可逆）",
	Intent:      "当你确认要删除某个仪表盘时使用；会级联删除其下所有图表，不可逆。",
	Risk:        shortcut.RiskHighWrite,
	Flags: []shortcut.Flag{
		{Name: "base-id", Type: shortcut.FlagString, Desc: "Base ID", Required: true},
		{Name: "dashboard-id", Type: shortcut.FlagString, Desc: "Dashboard ID", Required: true},
		{Name: "reason", Type: shortcut.FlagString, Desc: "删除原因（可选）"},
	},
	Tips: []string{`dws aitable +dashboard-delete --base-id B --dashboard-id D`},
	Execute: func(rt *shortcut.RuntimeContext) error {
		params := map[string]any{
			"baseId":      rt.Str("base-id"),
			"dashboardId": rt.Str("dashboard-id"),
			"confirm":     true,
		}
		if rt.Changed("reason") {
			params["reason"] = rt.Str("reason")
		}
		return rt.CallMCP("delete_dashboard", params)
	},
}

// DashboardArrange 用户明确要求时统一按行重排图表布局（align_dashboard，server: aitable）。
var DashboardArrange = shortcut.Shortcut{
	Service:     "aitable",
	Command:     "+dashboard-arrange",
	Product:     serverHelper,
	Description: "统一按行重排仪表盘图表位置和尺寸",
	Intent:      "仅在用户明确要求统一按行重排时使用；会改变图表位置、宽度、高度及叠放关系。大小卡混排、已有设计布局、纵向叠放或明确指定坐标时保留声明布局，创建图表后不默认追加 arrange。",
	Risk:        shortcut.RiskWrite,
	Safety: contract.SafetySpec{
		Effect: "write", Risk: "medium",
		Confirmation: "user_required", Idempotency: "unknown",
	},
	Contract: corecmd.ContractDecl{
		Identity: contract.ToolIdentitySpec{
			ProductID:      "aitable",
			Name:           "shortcut_dashboard_arrange",
			CanonicalPath:  "aitable.shortcut_dashboard_arrange",
			CLIPath:        "aitable +dashboard-arrange",
			PrimaryCLIPath: "aitable +dashboard-arrange",
		},
		Title:       "统一按行重排仪表盘图表位置和尺寸",
		Description: "用户明确要求时统一按行重排仪表盘，改变图表位置、宽高及叠放关系。",
		Interface: &contract.InterfaceSpec{
			Mode:         contract.InterfaceModeComposite,
			Availability: contract.InterfaceAvailable,
			Reason:       reviewedAITableShortcutInterfaceReason,
		},
		Selection: contract.SelectionSpec{
			AgentSummary: "统一按行重排仪表盘，改变图表位置、宽高及叠放关系；仅用户明确要求这种排版时执行。",
			UseWhen:      []string{"用户明确要求自动将指定仪表盘按行铺满网格，并接受图表位置、宽高和叠放关系改变时"},
			AvoidWhen: []string{
				"大小卡混排、已有设计布局、纵向叠放或明确指定坐标需要保留时，不使用 arrange，也不作为创建图表的默认收尾",
				"仅查看布局或核验设计时使用 +dashboard-get 与 +chart-get；修改仪表盘名称或元数据用 +dashboard-update",
			},
			Examples: []string{"dws aitable +dashboard-arrange --base-id B --dashboard-id D"},
		},
	},
	Flags: []shortcut.Flag{
		{Name: "base-id", Type: shortcut.FlagString, Desc: "Base ID", Required: true},
		{Name: "dashboard-id", Type: shortcut.FlagString, Desc: "Dashboard ID", Required: true},
	},
	Tips: []string{`dws aitable +dashboard-arrange --base-id B --dashboard-id D`},
	Execute: func(rt *shortcut.RuntimeContext) error {
		return rt.CallMCP("align_dashboard", map[string]any{
			"baseId":      rt.Str("base-id"),
			"dashboardId": rt.Str("dashboard-id"),
		})
	},
}

// DashboardShareGet 获取仪表盘分享配置（get_dashboard_share）。
var DashboardShareGet = shortcut.Shortcut{
	Service:     "aitable",
	Command:     "+dashboard-share-get",
	Product:     serverMain,
	Description: "查询 dashboard 的分享配置",
	Intent:      "当你要查看某仪表盘是否已开启对外分享及其分享方式时使用；返回 dashboard 的分享配置。",
	Risk:        shortcut.RiskRead,
	Flags: []shortcut.Flag{
		{Name: "base-id", Type: shortcut.FlagString, Desc: "Base ID", Required: true},
		{Name: "dashboard-id", Type: shortcut.FlagString, Desc: "Dashboard ID", Required: true},
	},
	Tips: []string{`dws aitable +dashboard-share-get --base-id B --dashboard-id D`},
	Execute: func(rt *shortcut.RuntimeContext) error {
		return rt.CallMCP("get_dashboard_share", map[string]any{
			"baseId":      rt.Str("base-id"),
			"dashboardId": rt.Str("dashboard-id"),
		})
	},
}

// DashboardShareUpdate 更新仪表盘分享配置（update_dashboard_share）。
var DashboardShareUpdate = shortcut.Shortcut{
	Service:     "aitable",
	Command:     "+dashboard-share-update",
	Product:     serverMain,
	Description: "开启/关闭 dashboard 分享并可设置分享类型",
	Intent:      "当你要对外开启或关闭仪表盘分享（可选公开 PUBLIC 或仅组织内 ORG）时使用；会实际改变 dashboard 的分享设置。",
	Risk:        shortcut.RiskWrite,
	Flags: []shortcut.Flag{
		{Name: "base-id", Type: shortcut.FlagString, Desc: "Base ID", Required: true},
		{Name: "dashboard-id", Type: shortcut.FlagString, Desc: "Dashboard ID", Required: true},
		{Name: "enabled", Type: shortcut.FlagBool, Desc: "是否开启分享", Required: true},
		{Name: "share-type", Type: shortcut.FlagString, Desc: "分享类型（仅开启时生效）", Enum: []string{"PUBLIC", "ORG"}},
		{Name: "allow-back-to-doc", Type: shortcut.FlagBool, Desc: "是否允许回到文档（可选）"},
	},
	Tips: []string{`dws aitable +dashboard-share-update --base-id B --dashboard-id D --enabled true --share-type PUBLIC`},
	Execute: func(rt *shortcut.RuntimeContext) error {
		params := map[string]any{
			"baseId":      rt.Str("base-id"),
			"dashboardId": rt.Str("dashboard-id"),
			"enabled":     rt.Bool("enabled"),
		}
		if rt.Changed("share-type") {
			params["shareType"] = rt.Str("share-type")
		}
		if rt.Changed("allow-back-to-doc") {
			params["allowBackToDoc"] = rt.Bool("allow-back-to-doc")
		}
		return rt.CallMCP("update_dashboard_share", params)
	},
}

// ─────────────────────────────────────────────────────────────
// chart: 图表管理（server: aitable）
// ─────────────────────────────────────────────────────────────

// ChartWidgetsExample 获取图表配置示例（get_dashboard_widgets_example）。
var ChartWidgetsExample = shortcut.Shortcut{
	Service:     "aitable",
	Command:     "+chart-widgets-example",
	Product:     serverMain,
	Description: "获取所有图表类型的 widget config 示例",
	Intent:      "当你准备创建或修改图表、需要先参考各类图表 widget config 的示例结构时使用；返回所有图表类型的配置示例。",
	Risk:        shortcut.RiskRead,
	Safety: contract.SafetySpec{
		Effect: "read", Risk: "low",
		Confirmation: "not_required", Idempotency: "idempotent",
	},
	Contract: corecmd.ContractDecl{
		Identity: contract.ToolIdentitySpec{
			ProductID:      "aitable",
			Name:           "shortcut_chart_widgets_example",
			CanonicalPath:  "aitable.shortcut_chart_widgets_example",
			CLIPath:        "aitable +chart-widgets-example",
			PrimaryCLIPath: "aitable +chart-widgets-example",
		},
		Description: "获取所有图表类型的 widget config 示例",
		Interface: &contract.InterfaceSpec{
			Mode:         "composite",
			Availability: "available",
			Reason:       "Reviewed built-in shortcut adapter: the executable CLI owns validation, optional multi-step orchestration, output projection, and confirmation; the complete command contract is not represented by one pinned MCP interface_ref.",
		},
		Selection: contract.SelectionSpec{
			AgentSummary: "获取所有图表类型的 widget config 示例",
			UseWhen:      []string{"当你准备创建或修改图表、需要先参考各类图表 widget config 的示例结构时使用；返回所有图表类型的配置示例。"},
			AvoidWhen:    []string{"需要该 Shortcut 未公开的底层参数、原始响应或不同执行语义时，改用对应原子命令"},
			Examples:     []string{"dws aitable +chart-widgets-example"},
		},
	},
	Tips: []string{`dws aitable +chart-widgets-example`},
	Execute: func(rt *shortcut.RuntimeContext) error {
		return rt.CallMCP("get_dashboard_widgets_example", map[string]any{})
	},
}

// ChartGet 获取图表信息（get_chart）。
var ChartGet = shortcut.Shortcut{
	Service:     "aitable",
	Command:     "+chart-get",
	Product:     serverMain,
	Description: "获取指定 chart 的详细信息",
	Intent:      "当你要查看某个图表的配置详情（统计维度、样式等）时使用；返回指定 chart 的详细信息。",
	Risk:        shortcut.RiskRead,
	Safety: contract.SafetySpec{
		Effect: "read", Risk: "low",
		Confirmation: "not_required", Idempotency: "idempotent",
	},
	Contract: corecmd.ContractDecl{
		Identity: contract.ToolIdentitySpec{
			ProductID:      "aitable",
			Name:           "shortcut_chart_get",
			CanonicalPath:  "aitable.shortcut_chart_get",
			CLIPath:        "aitable +chart-get",
			PrimaryCLIPath: "aitable +chart-get",
		},
		Description: "获取指定 chart 的详细信息",
		Interface: &contract.InterfaceSpec{
			Mode:         "composite",
			Availability: "available",
			Reason:       "Reviewed built-in shortcut adapter: the executable CLI owns validation, optional multi-step orchestration, output projection, and confirmation; the complete command contract is not represented by one pinned MCP interface_ref.",
		},
		Selection: contract.SelectionSpec{
			AgentSummary: "获取指定 chart 的详细信息",
			UseWhen:      []string{"当你要查看某个图表的配置详情（统计维度、样式等）时使用；返回指定 chart 的详细信息。"},
			AvoidWhen:    []string{"需要该 Shortcut 未公开的底层参数、原始响应或不同执行语义时，改用对应原子命令"},
			Examples:     []string{"dws aitable +chart-get --base-id B --dashboard-id D --chart-id C"},
		},
	},
	Flags: []shortcut.Flag{
		{Name: "base-id", Type: shortcut.FlagString, Desc: "Base ID", Required: true},
		{Name: "dashboard-id", Type: shortcut.FlagString, Desc: "Dashboard ID", Required: true},
		{Name: "chart-id", Type: shortcut.FlagString, Desc: "Chart ID", Required: true},
	},
	Tips: []string{`dws aitable +chart-get --base-id B --dashboard-id D --chart-id C`},
	Execute: func(rt *shortcut.RuntimeContext) error {
		return rt.CallMCP("get_chart", map[string]any{
			"baseId":      rt.Str("base-id"),
			"dashboardId": rt.Str("dashboard-id"),
			"chartId":     rt.Str("chart-id"),
		})
	},
}

// ChartCreate 创建图表（create_chart）。
// ChartUpdate 更新图表（update_chart）。
var ChartUpdate = shortcut.Shortcut{
	Service:     "aitable",
	Command:     "+chart-update",
	Product:     serverMain,
	Description: "更新指定 chart 的配置或布局（--config 必填；layout 写前强制校验 12/48 列协议）",
	Intent:      "当你要修改某图表的配置（如改名、换统计维度）或调整其在仪表盘上的布局时使用；传 layout 时会先读取 Dashboard 元信息并校验根网格。",
	Risk:        shortcut.RiskWrite,
	Flags: []shortcut.Flag{
		{Name: "base-id", Type: shortcut.FlagString, Desc: "Base ID", Required: true},
		{Name: "dashboard-id", Type: shortcut.FlagString, Desc: "Dashboard ID", Required: true},
		{Name: "chart-id", Type: shortcut.FlagString, Desc: "Chart ID", Required: true},
		{Name: "config", Type: shortcut.FlagString, Desc: "图表配置 JSON（至少含 chartName）", Required: true},
		{Name: "layout", Type: shortcut.FlagString, Desc: "布局 JSON（可选）"},
		{Name: "is-app-mode", Type: shortcut.FlagBool, Desc: "只读应用模式上下文；仅已确认应用模式且更新 layout 时传 true，不写入图表配置"},
	},
	Tips: []string{`dws aitable +chart-update --base-id B --dashboard-id D --chart-id C --config '{"chartName":"柱图"}'`},
	Execute: func(rt *shortcut.RuntimeContext) error {
		cfg, err := parseJSONObject("config", rt.Str("config"))
		if err != nil {
			return err
		}
		if err := aitableprotocol.ValidateDashboardPersistentMetadata("config", cfg); err != nil {
			return err
		}
		params := map[string]any{
			"baseId":      rt.Str("base-id"),
			"dashboardId": rt.Str("dashboard-id"),
			"chartId":     rt.Str("chart-id"),
			"config":      cfg,
		}
		if rt.Changed("layout") {
			layout, err := parseJSONObject("layout", rt.Str("layout"))
			if err != nil {
				return err
			}
			if err := aitableprotocol.ValidateDashboardPersistentMetadata("layout", layout); err != nil {
				return err
			}
			dashboard, err := rt.CallMCPData(serverMain, "get_dashboard", map[string]any{
				"baseId":      rt.Str("base-id"),
				"dashboardId": rt.Str("dashboard-id"),
			})
			if err != nil {
				return err
			}
			totalColumns, err := aitableprotocol.ResolveDashboardRootColumns(
				dashboard,
				rt.Str("base-id"),
				rt.Str("dashboard-id"),
				rt.Changed("is-app-mode") && rt.Bool("is-app-mode"))
			if err != nil {
				return apperrors.NewAPI(
					fmt.Sprintf("Chart 布局写前验证失败：%v；未执行 update_chart", err),
					apperrors.WithOperation("aitable/get_dashboard"),
					apperrors.WithOrigin("mcp"),
					apperrors.WithFailureStage("response_validation"),
					apperrors.WithExecutionStarted(false),
					apperrors.WithRetryable(false),
					apperrors.WithReason("dashboard_protocol_evidence_invalid"),
				)
			}
			if err := aitableprotocol.ValidateRootChartLayout(layout, totalColumns); err != nil {
				return apperrors.NewValidation(
					fmt.Sprintf("Chart 布局写前验证失败：%v；未执行 update_chart", err),
					apperrors.WithReason("invalid_chart_layout"),
					apperrors.WithFailureStage("request_validation"),
					apperrors.WithExecutionStarted(false),
					apperrors.WithRetryable(false),
				)
			}
			params["layout"] = layout
			params["isAppMode"] = rt.Bool("is-app-mode")
		}
		return rt.CallMCP("update_chart", params)
	},
}

// ChartDelete 删除图表（delete_chart）。
var ChartDelete = shortcut.Shortcut{
	Service:     "aitable",
	Command:     "+chart-delete",
	Product:     serverMain,
	Description: "删除指定 chart 及其布局项（不可逆）",
	Intent:      "当你确认要删除某个图表时使用；会连同其在仪表盘上的布局项一并移除，不可逆。",
	Risk:        shortcut.RiskHighWrite,
	Flags: []shortcut.Flag{
		{Name: "base-id", Type: shortcut.FlagString, Desc: "Base ID", Required: true},
		{Name: "dashboard-id", Type: shortcut.FlagString, Desc: "Dashboard ID", Required: true},
		{Name: "chart-id", Type: shortcut.FlagString, Desc: "Chart ID", Required: true},
		{Name: "reason", Type: shortcut.FlagString, Desc: "删除原因（可选）"},
	},
	Tips: []string{`dws aitable +chart-delete --base-id B --dashboard-id D --chart-id C`},
	Execute: func(rt *shortcut.RuntimeContext) error {
		params := map[string]any{
			"baseId":      rt.Str("base-id"),
			"dashboardId": rt.Str("dashboard-id"),
			"chartId":     rt.Str("chart-id"),
			"confirm":     true,
		}
		if rt.Changed("reason") {
			params["reason"] = rt.Str("reason")
		}
		return rt.CallMCP("delete_chart", params)
	},
}

// ChartShareGet 获取图表分享配置（get_chart_share）。
var ChartShareGet = shortcut.Shortcut{
	Service:     "aitable",
	Command:     "+chart-share-get",
	Product:     serverMain,
	Description: "查询 chart 的分享配置",
	Intent:      "当你要查看某图表是否已开启对外分享及其分享方式时使用；返回 chart 的分享配置。",
	Risk:        shortcut.RiskRead,
	Flags: []shortcut.Flag{
		{Name: "base-id", Type: shortcut.FlagString, Desc: "Base ID", Required: true},
		{Name: "dashboard-id", Type: shortcut.FlagString, Desc: "Dashboard ID", Required: true},
		{Name: "chart-id", Type: shortcut.FlagString, Desc: "Chart ID", Required: true},
	},
	Tips: []string{`dws aitable +chart-share-get --base-id B --dashboard-id D --chart-id C`},
	Execute: func(rt *shortcut.RuntimeContext) error {
		return rt.CallMCP("get_chart_share", map[string]any{
			"baseId":      rt.Str("base-id"),
			"dashboardId": rt.Str("dashboard-id"),
			"chartId":     rt.Str("chart-id"),
		})
	},
}

// ChartShareUpdate 更新图表分享配置（update_chart_share）。
var ChartShareUpdate = shortcut.Shortcut{
	Service:     "aitable",
	Command:     "+chart-share-update",
	Product:     serverMain,
	Description: "开启/关闭 chart 分享并可设置分享类型",
	Intent:      "当你要对外开启或关闭单个图表的分享（可选公开 PUBLIC 或仅组织内 ORG）时使用；会实际改变 chart 的分享设置。",
	Risk:        shortcut.RiskWrite,
	Flags: []shortcut.Flag{
		{Name: "base-id", Type: shortcut.FlagString, Desc: "Base ID", Required: true},
		{Name: "dashboard-id", Type: shortcut.FlagString, Desc: "Dashboard ID", Required: true},
		{Name: "chart-id", Type: shortcut.FlagString, Desc: "Chart ID", Required: true},
		{Name: "enabled", Type: shortcut.FlagBool, Desc: "是否开启分享", Required: true},
		{Name: "share-type", Type: shortcut.FlagString, Desc: "分享类型（仅开启时生效）", Enum: []string{"PUBLIC", "ORG"}},
		{Name: "allow-back-to-doc", Type: shortcut.FlagBool, Desc: "是否允许回到文档（可选）"},
	},
	Tips: []string{`dws aitable +chart-share-update --base-id B --dashboard-id D --chart-id C --enabled true --share-type ORG`},
	Execute: func(rt *shortcut.RuntimeContext) error {
		params := map[string]any{
			"baseId":      rt.Str("base-id"),
			"dashboardId": rt.Str("dashboard-id"),
			"chartId":     rt.Str("chart-id"),
			"enabled":     rt.Bool("enabled"),
		}
		if rt.Changed("share-type") {
			params["shareType"] = rt.Str("share-type")
		}
		if rt.Changed("allow-back-to-doc") {
			params["allowBackToDoc"] = rt.Bool("allow-back-to-doc")
		}
		return rt.CallMCP("update_chart_share", params)
	},
}

// ─────────────────────────────────────────────────────────────
// export / import（server: aitable）
// ─────────────────────────────────────────────────────────────

// ExportData 导出数据（export_data）。
var ExportData = shortcut.Shortcut{
	Service:     "aitable",
	Command:     "+export-data",
	Product:     serverMain,
	Description: "导出 AI 表格数据（创建导出任务或按 taskId 续等）",
	Intent:      "当你要把 AI 表格数据导出为 Excel/附件（可选整个 Base、某张表或某个视图），或用已有 taskId 继续等待之前导出任务完成时使用；返回导出任务状态与下载结果。",
	Risk:        shortcut.RiskRead,
	Flags: []shortcut.Flag{
		{Name: "base-id", Type: shortcut.FlagString, Desc: "Base ID", Required: true},
		{Name: "task-id", Type: shortcut.FlagString, Desc: "已有导出任务 ID（传入则续等，不重新创建）"},
		{Name: "scope", Type: shortcut.FlagString, Desc: "导出范围", Enum: []string{"all", "table", "view"}},
		{Name: "format", Type: shortcut.FlagString, Desc: "导出格式",
			Enum: []string{"excel", "attachment", "excel_and_attachment", "excel_with_inline_images"}},
		{Name: "table-id", Type: shortcut.FlagString, Desc: "Table ID（scope=table/view 时）"},
		{Name: "view-id", Type: shortcut.FlagString, Desc: "View ID（scope=view 时）"},
		{Name: "timeout-ms", Type: shortcut.FlagInt, Desc: "单次等待超时（毫秒）；未指定时默认 5000ms 并按 --timeout 自动续等（可选）"},
	},
	Tips: []string{`dws aitable +export-data --base-id B --scope all --format excel`},
	Execute: func(rt *shortcut.RuntimeContext) error {
		params := map[string]any{"baseId": rt.Str("base-id")}
		if rt.Changed("task-id") {
			params["taskId"] = rt.Str("task-id")
		} else {
			if !rt.Changed("scope") || !rt.Changed("format") {
				return fmt.Errorf("需指定 --task-id，或同时指定 --scope 和 --format")
			}
			params["scope"] = rt.Str("scope")
			params["format"] = rt.Str("format")
		}
		if rt.Changed("table-id") {
			params["tableId"] = rt.Str("table-id")
		}
		if rt.Changed("view-id") {
			params["viewId"] = rt.Str("view-id")
		}
		explicitTimeoutMS := false
		if rt.Changed("timeout-ms") && rt.Int("timeout-ms") > 0 {
			params["timeoutMs"] = rt.Int("timeout-ms")
			explicitTimeoutMS = true
		}
		return helpers.RunAitableExportData(rt.Command(), rt.Command().Context(), params, explicitTimeoutMS)
	},
}

// ImportUpload 准备导入文件上传（prepare_import_upload）。
var ImportUpload = shortcut.Shortcut{
	Service:     "aitable",
	Command:     "+import-upload",
	Product:     serverMain,
	Description: "为导入任务申请 OSS 直传地址（uploadUrl / importId）",
	Intent:      "当你要把本地文件（如 Excel）导入 AI 表格、需要先申请上传地址时使用；返回 uploadUrl 和 importId，供直传文件后再调用导入。",
	Risk:        shortcut.RiskWrite,
	Flags: []shortcut.Flag{
		{Name: "base-id", Type: shortcut.FlagString, Desc: "Base ID", Required: true},
		{Name: "file-name", Type: shortcut.FlagString, Desc: "文件名（含扩展名）", Required: true},
		{Name: "file-size", Type: shortcut.FlagInt, Desc: "文件大小（字节，必须大于 0）", Required: true},
	},
	Constraints: []shortcut.Constraint{
		{
			Kind:        shortcut.ConstraintCustom,
			Flags:       []string{"file-size"},
			Description: "--file-size 必须是大于 0 的整数（实际文件大小，单位字节）",
		},
	},
	Tips: []string{`dws aitable +import-upload --base-id B --file-name data.xlsx --file-size 204800`},
	Validate: func(rt *shortcut.RuntimeContext) error {
		if rt.Int("file-size") <= 0 {
			return fmt.Errorf("flag --file-size is required and must be a positive integer")
		}
		return nil
	},
	Execute: func(rt *shortcut.RuntimeContext) error {
		params := map[string]any{
			"baseId":   rt.Str("base-id"),
			"fileName": rt.Str("file-name"),
			"fileSize": rt.Int("file-size"),
		}
		return rt.CallMCP("prepare_import_upload", params)
	},
}

// ImportData 导入数据（import_data）。
var ImportData = shortcut.Shortcut{
	Service:     "aitable",
	Command:     "+import-data",
	Product:     serverMain,
	Description: "将已上传文件导入 AI 表格（新建表或追加到已有表）",
	Intent:      "当文件已上传、你要真正把它导入成新表或追加到已有表（可设表头行、指定源 Sheet、做字段映射）时使用；会实际写入数据。",
	Risk:        shortcut.RiskWrite,
	Flags: []shortcut.Flag{
		{Name: "import-id", Type: shortcut.FlagString, Desc: "import upload 返回的 importId", Required: true},
		{Name: "table-id", Type: shortcut.FlagString, Desc: "追加导入的目标 Table ID（可选）"},
		{Name: "timeout", Type: shortcut.FlagInt, Desc: "等待超时（可选）"},
		{Name: "header-row", Type: shortcut.FlagInt, Desc: "表头行号（可选）"},
		{Name: "src-sheet-name", Type: shortcut.FlagString, Desc: "源 Sheet 名（可选）"},
		{Name: "field-mapping", Type: shortcut.FlagString, Desc: "字段映射 JSON 对象，key=目标字段名 value=源列名（可选）"},
	},
	Tips: []string{`dws aitable +import-data --import-id IMPORT_ID`, `dws aitable +import-data --import-id IMPORT_ID --table-id T`},
	Execute: func(rt *shortcut.RuntimeContext) error {
		params := map[string]any{"importId": rt.Str("import-id")}
		if rt.Changed("table-id") {
			params["tableId"] = rt.Str("table-id")
		}
		if rt.Changed("timeout") {
			params["timeout"] = rt.Int("timeout")
		}
		if rt.Changed("header-row") {
			params["headerRow"] = rt.Int("header-row")
		}
		if rt.Changed("src-sheet-name") {
			params["srcSheetName"] = rt.Str("src-sheet-name")
		}
		if rt.Changed("field-mapping") {
			m, err := parseJSONObject("field-mapping", rt.Str("field-mapping"))
			if err != nil {
				return err
			}
			params["fieldMapping"] = m
		}
		return rt.CallMCP("import_data", params)
	},
}

// ─────────────────────────────────────────────────────────────
// advperm / role: 高级权限与自定义角色（server: aitable）
// ─────────────────────────────────────────────────────────────

// AdvpermEnable 开启高级权限总开关（set_advanced_permission, enabled=true）。
var AdvpermEnable = shortcut.Shortcut{
	Service:     "aitable",
	Command:     "+advperm-enable",
	Product:     serverHelper,
	Description: "开启指定 Base 的高级权限总开关",
	Intent:      "当你要为某 Base 打开高级权限总开关、以便后续配置自定义角色和精细权限时使用；会实际开启该 Base 的高级权限。",
	Risk:        shortcut.RiskWrite,
	Flags: []shortcut.Flag{
		{Name: "base-id", Type: shortcut.FlagString, Desc: "Base ID", Required: true},
	},
	Tips: []string{`dws aitable +advperm-enable --base-id B`},
	Execute: func(rt *shortcut.RuntimeContext) error {
		return rt.CallMCP("set_advanced_permission", map[string]any{
			"baseId":  rt.Str("base-id"),
			"enabled": true,
		})
	},
}

// AdvpermDisable 关闭高级权限总开关（set_advanced_permission, enabled=false）。
var AdvpermDisable = shortcut.Shortcut{
	Service:     "aitable",
	Command:     "+advperm-disable",
	Product:     serverHelper,
	Description: "关闭指定 Base 的高级权限总开关（所有自定义角色失效）",
	Intent:      "当你要关闭某 Base 的高级权限总开关时使用；会使该 Base 下所有自定义角色失效、影响成员访问权限，请谨慎确认。",
	Risk:        shortcut.RiskHighWrite,
	Flags: []shortcut.Flag{
		{Name: "base-id", Type: shortcut.FlagString, Desc: "Base ID", Required: true},
	},
	Tips: []string{`dws aitable +advperm-disable --base-id B`},
	Execute: func(rt *shortcut.RuntimeContext) error {
		return rt.CallMCP("set_advanced_permission", map[string]any{
			"baseId":  rt.Str("base-id"),
			"enabled": false,
		})
	},
}

// RoleList 列出 Base 下所有角色（list_roles）。
var RoleList = shortcut.Shortcut{
	Service:     "aitable",
	Command:     "+role-list",
	Product:     serverHelper,
	Description: "列出指定 Base 下的全部角色",
	Intent:      "当你要查看某 Base 下配置了哪些角色（拿 roleId）时使用；返回全部角色列表。",
	Risk:        shortcut.RiskRead,
	Safety: contract.SafetySpec{
		Effect: "read", Risk: "low",
		Confirmation: "not_required", Idempotency: "idempotent",
	},
	Contract: corecmd.ContractDecl{
		Identity: contract.ToolIdentitySpec{
			ProductID:      "aitable",
			Name:           "shortcut_role_list",
			CanonicalPath:  "aitable.shortcut_role_list",
			CLIPath:        "aitable +role-list",
			PrimaryCLIPath: "aitable +role-list",
		},
		Description: "列出指定 Base 下的全部角色",
		Interface: &contract.InterfaceSpec{
			Mode:         "composite",
			Availability: "available",
			Reason:       "Reviewed built-in shortcut adapter: the executable CLI owns validation, optional multi-step orchestration, output projection, and confirmation; the complete command contract is not represented by one pinned MCP interface_ref.",
		},
		Selection: contract.SelectionSpec{
			AgentSummary: "列出指定 Base 下的全部角色",
			UseWhen:      []string{"当你要查看某 Base 下配置了哪些角色（拿 roleId）时使用；返回全部角色列表。"},
			AvoidWhen:    []string{"需要该 Shortcut 未公开的底层参数、原始响应或不同执行语义时，改用对应原子命令"},
			Examples:     []string{"dws aitable +role-list --base-id B"},
		},
	},
	Flags: []shortcut.Flag{
		{Name: "base-id", Type: shortcut.FlagString, Desc: "Base ID", Required: true},
	},
	Tips: []string{`dws aitable +role-list --base-id B`},
	Execute: func(rt *shortcut.RuntimeContext) error {
		return rt.CallMCP("list_roles", map[string]any{"baseId": rt.Str("base-id")})
	},
}

// RoleGet 获取单个角色配置（get_role）。
var RoleGet = shortcut.Shortcut{
	Service:     "aitable",
	Command:     "+role-get",
	Product:     serverHelper,
	Description: "获取单个角色的完整配置",
	Intent:      "当你要查看某个角色的完整权限配置（含各表/字段的授权级别）时使用；返回单个角色的详情。",
	Risk:        shortcut.RiskRead,
	Flags: []shortcut.Flag{
		{Name: "base-id", Type: shortcut.FlagString, Desc: "Base ID", Required: true},
		{Name: "role-id", Type: shortcut.FlagString, Desc: "Role ID", Required: true},
	},
	Tips: []string{`dws aitable +role-get --base-id B --role-id R`},
	Execute: func(rt *shortcut.RuntimeContext) error {
		return rt.CallMCP("get_role", map[string]any{
			"baseId": rt.Str("base-id"),
			"roleId": rt.Str("role-id"),
		})
	},
}

// RoleCreate 创建自定义角色（create_role）。
var RoleCreate = shortcut.Shortcut{
	Service:     "aitable",
	Command:     "+role-create",
	Product:     serverHelper,
	Description: "在指定 Base 下创建自定义角色",
	Intent:      "当你要在已开启高级权限的 Base 下新建一个自定义角色并设定其对各表的读写权限时使用；会实际创建角色。",
	Risk:        shortcut.RiskWrite,
	Flags: []shortcut.Flag{
		{Name: "base-id", Type: shortcut.FlagString, Desc: "Base ID", Required: true},
		{Name: "name", Type: shortcut.FlagString, Desc: "角色名称", Required: true},
		{Name: "role-type", Type: shortcut.FlagString, Desc: "角色类型（可选）"},
		{Name: "flow-type", Type: shortcut.FlagString, Desc: "流转类型（可选）"},
		{Name: "sub-roles", Type: shortcut.FlagString, Desc: "子角色 JSON 数组（可选）"},
	},
	Tips: []string{`dws aitable +role-create --base-id B --name "市场可读" --sub-roles '[{"targetId":"tbl","targetType":"sheet","authLevel":"read"}]'`},
	Execute: func(rt *shortcut.RuntimeContext) error {
		params := map[string]any{
			"baseId": rt.Str("base-id"),
			"name":   rt.Str("name"),
		}
		if rt.Changed("role-type") {
			params["roleType"] = rt.Str("role-type")
		}
		if rt.Changed("flow-type") {
			params["flowType"] = rt.Str("flow-type")
		}
		if rt.Changed("sub-roles") {
			sr, err := parseJSONAny("sub-roles", rt.Str("sub-roles"))
			if err != nil {
				return err
			}
			params["subRoles"] = sr
		}
		return rt.CallMCP("create_role", params)
	},
}

// RoleUpdate 增量更新自定义角色（patch_role）。
var RoleUpdate = shortcut.Shortcut{
	Service:     "aitable",
	Command:     "+role-update",
	Product:     serverHelper,
	Description: "按 PATCH 语义增量更新自定义角色",
	Intent:      "当你要按需增量调整某自定义角色的名称或子权限（PATCH 语义，只改传入项）时使用；会实际更新该角色。",
	Risk:        shortcut.RiskWrite,
	Flags: []shortcut.Flag{
		{Name: "base-id", Type: shortcut.FlagString, Desc: "Base ID", Required: true},
		{Name: "role-id", Type: shortcut.FlagString, Desc: "Role ID", Required: true},
		{Name: "name", Type: shortcut.FlagString, Desc: "新角色名（可选）"},
		{Name: "role-type", Type: shortcut.FlagString, Desc: "角色类型（可选）"},
		{Name: "flow-type", Type: shortcut.FlagString, Desc: "流转类型（可选）"},
		{Name: "sub-roles", Type: shortcut.FlagString, Desc: "子角色 JSON 数组（可选）"},
	},
	Tips: []string{`dws aitable +role-update --base-id B --role-id R --name "新名字"`},
	Execute: func(rt *shortcut.RuntimeContext) error {
		params := map[string]any{
			"baseId": rt.Str("base-id"),
			"roleId": rt.Str("role-id"),
		}
		if rt.Changed("name") {
			params["name"] = rt.Str("name")
		}
		if rt.Changed("role-type") {
			params["roleType"] = rt.Str("role-type")
		}
		if rt.Changed("flow-type") {
			params["flowType"] = rt.Str("flow-type")
		}
		if rt.Changed("sub-roles") {
			sr, err := parseJSONAny("sub-roles", rt.Str("sub-roles"))
			if err != nil {
				return err
			}
			params["subRoles"] = sr
		}
		return rt.CallMCP("patch_role", params)
	},
}

// RoleDelete 删除自定义角色（delete_role）。
var RoleDelete = shortcut.Shortcut{
	Service:     "aitable",
	Command:     "+role-delete",
	Product:     serverHelper,
	Description: "删除 Base 下指定的自定义角色（不可逆）",
	Intent:      "当你确认要删除某个自定义角色时使用；不可逆，删除后被授予该角色的成员将失去对应权限。",
	Risk:        shortcut.RiskHighWrite,
	Flags: []shortcut.Flag{
		{Name: "base-id", Type: shortcut.FlagString, Desc: "Base ID", Required: true},
		{Name: "role-id", Type: shortcut.FlagString, Desc: "Role ID（数字 long 字符串）", Required: true},
	},
	Tips: []string{`dws aitable +role-delete --base-id B --role-id R`},
	Execute: func(rt *shortcut.RuntimeContext) error {
		return rt.CallMCP("delete_role", map[string]any{
			"baseId": rt.Str("base-id"),
			"roleId": rt.Str("role-id"),
		})
	},
}

func advancedPermissionResultSpec() *contract.ResultSpec {
	return &contract.ResultSpec{
		Outcomes:   []contract.ResultOutcome{contract.ResultOutcomeSuccess, contract.ResultOutcomeFailure},
		DataSchema: json.RawMessage(`{"type":"object","description":"高级权限 MCP 操作的服务端业务结果","additionalProperties":true}`),
	}
}

func executeAdvancedPermissionMCP(rt *shortcut.RuntimeContext, tool string, params map[string]any, write bool) error {
	if rt.DryRun() {
		return rt.CallMCP(tool, params)
	}
	var (
		envelope map[string]any
		err      error
	)
	if write {
		envelope, err = rt.CallMCPWriteDataStrict(serverMain, tool, params)
	} else {
		envelope, err = rt.CallMCPData(serverMain, tool, params)
	}
	if err != nil {
		return err
	}
	data, ok := envelope["data"]
	if !ok || data == nil {
		return apperrors.NewInternal(fmt.Sprintf("%s/%s 返回值缺少非空 data", serverMain, tool))
	}
	return rt.Output(data)
}

func validateAdvancedPermissionMembers(rt *shortcut.RuntimeContext) error {
	_, err := parseRoleMembers(rt.Str("members"))
	return err
}

func validateAdvancedPermissionMemberUpdate(rt *shortcut.RuntimeContext) error {
	if err := validateAdvancedPermissionMembers(rt); err != nil {
		return err
	}
	mode := rt.Int("default-role-mode")
	if mode < 0 || mode > 2 {
		return apperrors.NewValidation("--default-role-mode 仅支持 0、1 或 2")
	}
	if mode == 1 && (!rt.Changed("default-role-id") || strings.TrimSpace(rt.Str("default-role-id")) == "") {
		return apperrors.NewValidation("--default-role-mode=1 时必须传 --default-role-id")
	}
	return nil
}

// Role-member prose describes the wire contract without adding parser enums.
const (
	roleMembersDescription  = `members 为 JSON array，最多 200 项；每项 id 和 memberType 必须是非空 String。id 按类型填写：用户填 uid（不是 userId）、群填群 id、部门填部门 id、组织填 orgid，其他组填对应稳定 ID。memberType 是字符串编码："1"=群 / "2"=用户 / "3"=组织 / "4"=部门 / "5"=虚拟组 / "6"=角色组 / "8"=动态组；不能用 user/conv 或数字 2。memberIdBelongOrgId 可选，类型为 JSON number（Java Long 整数，不加引号）；同文档组织可省略，由服务端回填 docOrgId；跨组织须填成员所属组织 ID。`
	roleMembersAddIntent    = "当你已取得按类型匹配的稳定成员 ID（用户为 uid 而非 userId），且只需向自定义角色追加成员时使用；需 Base 管理员，不移除现有成员，返回写后最新成员列表 {roleId, members}，写后须回读核验。"
	roleMembersUpdateIntent = "当你已读取当前角色成员和 defaultRole，且要完整替换自定义角色成员时使用；需 Base 管理员，返回写后最新成员列表 {roleId, members}，写后须回读核验。DWS 强制 members（非空全替换，包含所有需保留成员，[] 清空，不接受 null）和 default-role-mode（0/1/2）；mode=1 还需 default-role-id，按回读值显式保留默认角色。"
	roleCopyIntent          = "当你要基于明确的自定义角色创建配置副本时使用；需 Base 管理员，沿用 roleType、flowType、subRoles，不复制成员，系统角色不可复制。name 省略或空字符串使用「源角色名 副本」；返回新角色完整配置。"
	roleQueryUserIntent     = "当你要确认某用户在指定 Base 中实际命中的高级权限角色时使用；targetUid 可选，省略或空字符串查询当前调用人，不替换调用身份。返回 enabled 和 roles 角色配置，不含成员；高级权限关闭时 roles 通常为空。"
)

// RoleMembersAdd 向自定义角色增量追加成员（add_role_members）。
var RoleMembersAdd = shortcut.Shortcut{
	OutputRollout: output.RolloutUnifiedActive,
	Service:       "aitable",
	Command:       "+role-members-add",
	Product:       serverMain,
	Description:   "向自定义角色增量追加成员",
	Intent:        roleMembersAddIntent,
	Risk:          shortcut.RiskWrite,
	Safety: contract.SafetySpec{
		Effect: "write", Risk: "medium", Confirmation: "user_required", Idempotency: "non_idempotent",
	},
	Contract: advancedPermissionShortcutContract("role_members_add", "向自定义角色增量追加成员", roleMembersAddIntent, "目标是系统角色、非 Base 管理员或未取得按类型匹配的稳定成员 ID 时不得使用；完整替换成员用 +role-members-update", `dws aitable +role-members-add --base-id <BASE_ID> --role-id <ROLE_ID> --members '[{"id":"<UID>","memberType":"2"}]'`),
	Flags: []shortcut.Flag{
		{Name: "base-id", Type: shortcut.FlagString, Desc: "目标 Base ID（String）", Required: true},
		{Name: "role-id", Type: shortcut.FlagString, Desc: "目标自定义角色 ID（long 形态 String）", Required: true},
		{Name: "members", Type: shortcut.FlagString, Desc: "增量追加，不移除现有成员；" + roleMembersDescription, Required: true},
	},
	Tips:        []string{`dws aitable +role-members-add --base-id <BASE_ID> --role-id <ROLE_ID> --members '[{"id":"<UID>","memberType":"2"}]'`, roleMembersDescription},
	Constraints: []shortcut.Constraint{{Kind: shortcut.ConstraintCustom, Flags: []string{"members"}, Description: roleMembersDescription}},
	Validate:    validateAdvancedPermissionMembers,
	Execute: func(rt *shortcut.RuntimeContext) error {
		members, err := parseRoleMembers(rt.Str("members"))
		if err != nil {
			return err
		}
		return executeAdvancedPermissionMCP(rt, "add_role_members", map[string]any{
			"baseId": rt.Str("base-id"), "roleId": rt.Str("role-id"), "members": members,
		}, true)
	},
}

// RoleMembersUpdate 以完整成员列表替换自定义角色成员（update_role_members）。
var RoleMembersUpdate = shortcut.Shortcut{
	OutputRollout: output.RolloutUnifiedActive,
	Service:       "aitable",
	Command:       "+role-members-update",
	Product:       serverMain,
	Description:   "完整替换自定义角色成员并显式保留默认角色",
	Intent:        roleMembersUpdateIntent,
	Risk:          shortcut.RiskWrite,
	Safety: contract.SafetySpec{
		Effect: "write", Risk: "medium", Confirmation: "user_required", Idempotency: "idempotent",
	},
	Contract: advancedPermissionShortcutContract("role_members_update", "完整替换自定义角色成员并显式保留默认角色", roleMembersUpdateIntent, "目标是系统角色、非 Base 管理员、未回读 defaultRole 或目标成员 ID 类型不明时不得使用；仅追加成员用 +role-members-add", `dws aitable +role-members-update --base-id <BASE_ID> --role-id <ROLE_ID> --members '[{"id":"<UID>","memberType":"2","memberIdBelongOrgId":123456}]' --default-role-mode 0`),
	Flags: []shortcut.Flag{
		{Name: "base-id", Type: shortcut.FlagString, Desc: "目标 Base ID（String）", Required: true},
		{Name: "role-id", Type: shortcut.FlagString, Desc: "目标自定义角色 ID（long 形态 String）", Required: true},
		{Name: "members", Type: shortcut.FlagString, Desc: "DWS 必填，非空全替换，[] 清空，不接受 null；" + roleMembersDescription, Required: true},
		{Name: "default-role-mode", Type: shortcut.FlagInt, Desc: "DWS 必填，仅支持 0/1/2，须按 role-list 回读值保留默认角色：0=无兜底、1=指定自定义角色、2=继承文档权限", Required: true},
		{Name: "default-role-id", Type: shortcut.FlagString, Desc: "仅 default-role-mode=1 时必填且非空，使用当前默认自定义角色 ID（long 形态 String）", RequiredWhen: "default-role-mode=1"},
	},
	Tips: []string{`dws aitable +role-members-update --base-id <BASE_ID> --role-id <ROLE_ID> --members '[]' --default-role-mode 0`, roleMembersDescription},
	Constraints: []shortcut.Constraint{
		{Kind: shortcut.ConstraintCustom, Flags: []string{"members"}, Description: "DWS 必填，非空全替换，[] 清空，不接受 null；" + roleMembersDescription},
		{Kind: shortcut.ConstraintCustom, Flags: []string{"default-role-mode"}, Description: "DWS 必填，仅支持 0/1/2，须按 role-list 回读值保留默认角色"},
		{Kind: shortcut.ConstraintCustom, Flags: []string{"default-role-id"}, Description: "仅 default-role-mode=1 时必填且非空，使用当前默认自定义角色 ID（long 形态 String）"},
	},
	Validate: validateAdvancedPermissionMemberUpdate,
	Execute: func(rt *shortcut.RuntimeContext) error {
		members, err := parseRoleMembers(rt.Str("members"))
		if err != nil {
			return err
		}
		mode := rt.Int("default-role-mode")
		if mode < 0 || mode > 2 {
			return apperrors.NewValidation("--default-role-mode 仅支持 0、1 或 2")
		}
		params := map[string]any{
			"baseId": rt.Str("base-id"), "roleId": rt.Str("role-id"), "members": members, "defaultRoleMode": mode,
		}
		if mode == 1 {
			defaultRoleID := strings.TrimSpace(rt.Str("default-role-id"))
			if !rt.Changed("default-role-id") || defaultRoleID == "" {
				return apperrors.NewValidation("--default-role-mode=1 时必须传 --default-role-id")
			}
			params["defaultRoleId"] = defaultRoleID
		}
		return executeAdvancedPermissionMCP(rt, "update_role_members", params, true)
	},
}

// RoleCopy 复制自定义角色配置，不复制成员（copy_role）。
var RoleCopy = shortcut.Shortcut{
	OutputRollout: output.RolloutUnifiedActive,
	Service:       "aitable",
	Command:       "+role-copy",
	Product:       serverMain,
	Description:   "复制自定义角色配置（不复制成员）",
	Intent:        roleCopyIntent,
	Risk:          shortcut.RiskWrite,
	Safety: contract.SafetySpec{
		Effect: "write", Risk: "medium", Confirmation: "user_required", Idempotency: "non_idempotent",
	},
	Contract: advancedPermissionShortcutContract("role_copy", "复制自定义角色配置（不复制成员）", roleCopyIntent, "系统角色或非 Base 管理员不可复制；需要复制成员时须另用成员命令", "dws aitable +role-copy --base-id <BASE_ID> --source-role-id <ROLE_ID> --name 新角色"),
	Flags: []shortcut.Flag{
		{Name: "base-id", Type: shortcut.FlagString, Desc: "目标 Base ID（String）", Required: true},
		{Name: "source-role-id", Type: shortcut.FlagString, Desc: "源自定义角色 ID（long 形态 String）；系统角色不可复制", Required: true},
		{Name: "name", Type: shortcut.FlagString, Desc: "新角色名称（String）；省略或空字符串使用「源角色名 副本」"},
	},
	Tips: []string{`dws aitable +role-copy --base-id <BASE_ID> --source-role-id <ROLE_ID> --name "市场可读副本"`, roleCopyIntent},
	Execute: func(rt *shortcut.RuntimeContext) error {
		params := map[string]any{"baseId": rt.Str("base-id"), "sourceRoleId": rt.Str("source-role-id")}
		if rt.Changed("name") {
			params["name"] = rt.Str("name")
		}
		return executeAdvancedPermissionMCP(rt, "copy_role", params, true)
	},
}

// RoleQueryUser 查询用户实际命中的高级权限角色（query_user_roles）。
var RoleQueryUser = shortcut.Shortcut{
	OutputRollout: output.RolloutUnifiedActive,
	Service:       "aitable",
	Command:       "+role-query-user",
	Product:       serverMain,
	Description:   "查询用户实际命中的高级权限角色",
	Intent:        roleQueryUserIntent,
	Risk:          shortcut.RiskRead,
	Safety: contract.SafetySpec{
		Effect: "read", Risk: "low", Confirmation: "not_required", Idempotency: "idempotent",
	},
	Contract: advancedPermissionShortcutContract("role_query_user", "查询用户实际命中的高级权限角色", roleQueryUserIntent, "targetUid 仅指定查询对象，不能替代调用人身份；获取角色成员用 +role-list，修改角色或成员用对应写命令", "dws aitable +role-query-user --base-id <BASE_ID> --target-uid <TARGET_UID>"),
	Flags: []shortcut.Flag{
		{Name: "base-id", Type: shortcut.FlagString, Desc: "目标 Base ID（String）", Required: true},
		{Name: "target-uid", Type: shortcut.FlagString, Desc: "目标用户 uid（long 形态 String，不是 userId）；可选，省略或空字符串查询当前调用人，不替换调用身份"},
	},
	Tips: []string{`dws aitable +role-query-user --base-id <BASE_ID> --target-uid <TARGET_UID>`, roleQueryUserIntent},
	Execute: func(rt *shortcut.RuntimeContext) error {
		params := map[string]any{"baseId": rt.Str("base-id")}
		if rt.Changed("target-uid") {
			params["targetUid"] = rt.Str("target-uid")
		}
		return executeAdvancedPermissionMCP(rt, "query_user_roles", params, false)
	},
}

func parseRoleMembers(raw string) ([]any, error) {
	members, err := parseJSONArray("members", raw)
	if err != nil {
		return nil, err
	}
	if len(members) > 200 {
		return nil, apperrors.NewValidation("--members 最多 200 项")
	}
	for index, rawMember := range members {
		member, ok := rawMember.(map[string]any)
		id, idOK := member["id"].(string)
		memberType, memberTypeOK := member["memberType"].(string)
		id = strings.TrimSpace(id)
		memberType = strings.TrimSpace(memberType)
		if !ok || !idOK || !memberTypeOK || id == "" || memberType == "" {
			return nil, apperrors.NewValidation(fmt.Sprintf("--members[%d] 必须包含非空 id 和 memberType", index))
		}
		member["id"] = id
		member["memberType"] = memberType
	}
	return members, nil
}

func advancedPermissionShortcutContract(name, title, useWhen, avoidWhen, example string) corecmd.ContractDecl {
	return corecmd.ContractDecl{
		Title: title, Description: useWhen,
		Interface: &contract.InterfaceSpec{Mode: contract.InterfaceModeComposite, Availability: contract.InterfaceAvailable, Reason: reviewedAITableShortcutInterfaceReason},
		Selection: contract.SelectionSpec{
			AgentSummary: title, UseWhen: []string{useWhen},
			AvoidWhen: []string{avoidWhen},
			Examples:  []string{example},
		},
		Result:   advancedPermissionResultSpec(),
		Identity: contract.ToolIdentitySpec{ProductID: "aitable", Name: "shortcut_" + name, CanonicalPath: "aitable.shortcut_" + name, CLIPath: "aitable +" + strings.ReplaceAll(name, "_", "-"), PrimaryCLIPath: "aitable +" + strings.ReplaceAll(name, "_", "-")},
	}
}

// ─────────────────────────────────────────────────────────────
// section: 文件夹与节点管理（server: aitable）
// ─────────────────────────────────────────────────────────────

// SectionCreate 创建文件夹（create_section）。
var SectionCreate = shortcut.Shortcut{
	Service:     "aitable",
	Command:     "+section-create",
	Product:     serverHelper,
	Description: "在指定 Base 下创建文件夹（组织 table / dashboard）",
	Intent:      "当你要在 Base 内新建文件夹来归类数据表和仪表盘时使用；会实际创建文件夹，可指定父文件夹和插入位置。",
	Risk:        shortcut.RiskWrite,
	Flags: []shortcut.Flag{
		{Name: "base-id", Type: shortcut.FlagString, Desc: "Base ID", Required: true},
		{Name: "name", Type: shortcut.FlagString, Desc: "文件夹名称", Required: true},
		{Name: "parent-section-id", Type: shortcut.FlagString, Desc: "父文件夹 ID，空表示根目录（可选）"},
		{Name: "index", Type: shortcut.FlagInt, Default: "-1", Desc: "0-based 位置，不传追加到末尾（可选）"},
	},
	Tips: []string{`dws aitable +section-create --base-id B --name 我的文件夹`},
	Execute: func(rt *shortcut.RuntimeContext) error {
		params := map[string]any{
			"baseId": rt.Str("base-id"),
			"name":   rt.Str("name"),
		}
		if rt.Changed("parent-section-id") {
			params["parentSectionId"] = rt.Str("parent-section-id")
		}
		if idx := rt.Int("index"); idx >= 0 {
			params["index"] = idx
		}
		return rt.CallMCP("create_section", params)
	},
}

// SectionRename 重命名文件夹（rename_section）。
var SectionRename = shortcut.Shortcut{
	Service:     "aitable",
	Command:     "+section-rename",
	Product:     serverHelper,
	Description: "重命名指定文件夹",
	Intent:      "当你要给 Base 内某个文件夹改名时使用；会实际重命名该 section。",
	Risk:        shortcut.RiskWrite,
	Flags: []shortcut.Flag{
		{Name: "base-id", Type: shortcut.FlagString, Desc: "Base ID", Required: true},
		{Name: "section-id", Type: shortcut.FlagString, Desc: "Section ID", Required: true},
		{Name: "new-name", Type: shortcut.FlagString, Desc: "新名称", Required: true},
	},
	Tips: []string{`dws aitable +section-rename --base-id B --section-id S --new-name 新名称`},
	Execute: func(rt *shortcut.RuntimeContext) error {
		return rt.CallMCP("rename_section", map[string]any{
			"baseId":    rt.Str("base-id"),
			"sectionId": rt.Str("section-id"),
			"newName":   rt.Str("new-name"),
		})
	},
}

// SectionDelete 删除文件夹（delete_section）。
var SectionDelete = shortcut.Shortcut{
	Service:     "aitable",
	Command:     "+section-delete",
	Product:     serverHelper,
	Description: "删除指定文件夹（不可逆）",
	Intent:      "当你确认要删除 Base 内某个文件夹时使用；不可逆，操作前请确认其内节点的处置。",
	Risk:        shortcut.RiskHighWrite,
	Flags: []shortcut.Flag{
		{Name: "base-id", Type: shortcut.FlagString, Desc: "Base ID", Required: true},
		{Name: "section-id", Type: shortcut.FlagString, Desc: "Section ID", Required: true},
	},
	Tips: []string{`dws aitable +section-delete --base-id B --section-id S`},
	Execute: func(rt *shortcut.RuntimeContext) error {
		return rt.CallMCP("delete_section", map[string]any{
			"baseId":    rt.Str("base-id"),
			"sectionId": rt.Str("section-id"),
		})
	},
}

// SectionReorder 调整文件夹顺序（reorder_section）。
var SectionReorder = shortcut.Shortcut{
	Service:     "aitable",
	Command:     "+section-reorder",
	Product:     serverHelper,
	Description: "在当前父文件夹下调整文件夹的展示顺序",
	Intent:      "当你要在同一父文件夹下调整某文件夹的排列先后顺序时使用；会实际把它移动到指定的 0-based 位置。",
	Risk:        shortcut.RiskWrite,
	Flags: []shortcut.Flag{
		{Name: "base-id", Type: shortcut.FlagString, Desc: "Base ID", Required: true},
		{Name: "section-id", Type: shortcut.FlagString, Desc: "Section ID", Required: true},
		{Name: "target-index", Type: shortcut.FlagInt, Desc: "0-based 目标位置", Required: true},
	},
	Tips: []string{`dws aitable +section-reorder --base-id B --section-id S --target-index 0`},
	Execute: func(rt *shortcut.RuntimeContext) error {
		return rt.CallMCP("reorder_section", map[string]any{
			"baseId":      rt.Str("base-id"),
			"sectionId":   rt.Str("section-id"),
			"targetIndex": rt.Int("target-index"),
		})
	},
}

// SectionListEmpty 列出空文件夹（list_empty_sections）。
var SectionListEmpty = shortcut.Shortcut{
	Service:     "aitable",
	Command:     "+section-list-empty",
	Product:     serverHelper,
	Description: "列出指定 Base 下所有没有子节点的空文件夹",
	Intent:      "当你想清理 Base、需要先找出所有没有任何子节点的空文件夹时使用；返回空文件夹列表。",
	Risk:        shortcut.RiskRead,
	Safety: contract.SafetySpec{
		Effect: "read", Risk: "low",
		Confirmation: "not_required", Idempotency: "idempotent",
	},
	Contract: corecmd.ContractDecl{
		Identity: contract.ToolIdentitySpec{
			ProductID:      "aitable",
			Name:           "shortcut_section_list_empty",
			CanonicalPath:  "aitable.shortcut_section_list_empty",
			CLIPath:        "aitable +section-list-empty",
			PrimaryCLIPath: "aitable +section-list-empty",
		},
		Description: "列出指定 Base 下所有没有子节点的空文件夹",
		Interface: &contract.InterfaceSpec{
			Mode:         "composite",
			Availability: "available",
			Reason:       "Reviewed built-in shortcut adapter: the executable CLI owns validation, optional multi-step orchestration, output projection, and confirmation; the complete command contract is not represented by one pinned MCP interface_ref.",
		},
		Selection: contract.SelectionSpec{
			AgentSummary: "列出指定 Base 下所有没有子节点的空文件夹",
			UseWhen:      []string{"当你想清理 Base、需要先找出所有没有任何子节点的空文件夹时使用；返回空文件夹列表。"},
			AvoidWhen:    []string{"需要该 Shortcut 未公开的底层参数、原始响应或不同执行语义时，改用对应原子命令"},
			Examples:     []string{"dws aitable +section-list-empty --base-id B"},
		},
	},
	Flags: []shortcut.Flag{
		{Name: "base-id", Type: shortcut.FlagString, Desc: "Base ID", Required: true},
	},
	Tips: []string{`dws aitable +section-list-empty --base-id B`},
	Execute: func(rt *shortcut.RuntimeContext) error {
		return rt.CallMCP("list_empty_sections", map[string]any{"baseId": rt.Str("base-id")})
	},
}

// SectionListNodes 列出全部节点（list_nsheet_nodes）。
var SectionListNodes = shortcut.Shortcut{
	Service:     "aitable",
	Command:     "+section-list-nodes",
	Product:     serverHelper,
	Description: "列出指定 Base 当前版本下的全部 nsheet 节点",
	Intent:      "当你要总览某 Base 当前版本下的全部节点（表、仪表盘、文件夹等）目录结构时使用；返回所有 nsheet 节点。",
	Risk:        shortcut.RiskRead,
	Safety: contract.SafetySpec{
		Effect: "read", Risk: "low",
		Confirmation: "not_required", Idempotency: "idempotent",
	},
	Contract: corecmd.ContractDecl{
		Identity: contract.ToolIdentitySpec{
			ProductID:      "aitable",
			Name:           "shortcut_section_list_nodes",
			CanonicalPath:  "aitable.shortcut_section_list_nodes",
			CLIPath:        "aitable +section-list-nodes",
			PrimaryCLIPath: "aitable +section-list-nodes",
		},
		Description: "列出指定 Base 当前版本下的全部 nsheet 节点",
		Interface: &contract.InterfaceSpec{
			Mode:         "composite",
			Availability: "available",
			Reason:       "Reviewed built-in shortcut adapter: the executable CLI owns validation, optional multi-step orchestration, output projection, and confirmation; the complete command contract is not represented by one pinned MCP interface_ref.",
		},
		Selection: contract.SelectionSpec{
			AgentSummary: "列出指定 Base 当前版本下的全部 nsheet 节点",
			UseWhen:      []string{"当你要总览某 Base 当前版本下的全部节点（表、仪表盘、文件夹等）目录结构时使用；返回所有 nsheet 节点。"},
			AvoidWhen:    []string{"需要该 Shortcut 未公开的底层参数、原始响应或不同执行语义时，改用对应原子命令"},
			Examples:     []string{"dws aitable +section-list-nodes --base-id B"},
		},
	},
	Flags: []shortcut.Flag{
		{Name: "base-id", Type: shortcut.FlagString, Desc: "Base ID", Required: true},
		{Name: "type", Type: shortcut.FlagString, Desc: "仅返回指定 nodeType；使用目录实际返回的类型值"},
		{Name: "parent-id", Type: shortcut.FlagString, Desc: "仅返回该父分区直接子项；显式空值筛根目录"},
	},
	Tips: []string{`dws aitable +section-list-nodes --base-id B`},
	Execute: func(rt *shortcut.RuntimeContext) error {
		if rt.Changed("type") || rt.Changed("parent-id") {
			return outputFilteredBaseNodes(rt)
		}
		return rt.CallMCP("list_nsheet_nodes", map[string]any{"baseId": rt.Str("base-id")})
	},
}

// SectionMoveNode 移动节点（move_nsheet_node）。
var SectionMoveNode = shortcut.Shortcut{
	Service:     "aitable",
	Command:     "+section-move-node",
	Product:     serverHelper,
	Description: "把任意 nsheet 节点移动到目标文件夹下（可选调整位置）",
	Intent:      "当你要把某张表/仪表盘/文件夹移动到另一个文件夹下、或移到 Base 根目录（可选调整位置）时使用；会实际改变节点在目录树中的位置。",
	Risk:        shortcut.RiskWrite,
	Flags: []shortcut.Flag{
		{Name: "base-id", Type: shortcut.FlagString, Desc: "Base ID", Required: true},
		{Name: "node-id", Type: shortcut.FlagString, Desc: "待移动节点 ID", Required: true},
		{Name: "new-parent-section-id", Type: shortcut.FlagString, Desc: "目标父文件夹 ID，空字符串表示 Base 根目录"},
		{Name: "target-index", Type: shortcut.FlagInt, Default: "-1", Desc: "0-based 全局下标（可选）"},
	},
	Tips: []string{`dws aitable +section-move-node --base-id B --node-id N --new-parent-section-id S`},
	Execute: func(rt *shortcut.RuntimeContext) error {
		params := map[string]any{
			"baseId":             rt.Str("base-id"),
			"nodeId":             rt.Str("node-id"),
			"newParentSectionId": rt.Str("new-parent-section-id"),
		}
		if idx := rt.Int("target-index"); idx >= 0 {
			params["targetIndex"] = idx
		}
		return rt.CallMCP("move_nsheet_node", params)
	},
}

func init() {
	shortcut.Register(withReviewedAITableShortcutContracts(
		BaseList,
		BaseSearch,
		BaseGet,
		BaseGetPrimaryDocID,
		BaseUpdate,
		BaseDelete,
		BaseCopy,
		BaseSchemaSnapshot,
		BaseBootstrap,
		TableGet,
		TableBootstrap,
		TableCopy,
		TableUpdate,
		TableDelete,
		FieldGet,
		FieldUpdate,
		FieldDelete,
		RecordQuery,
		RecordUpdate,
		RecordDelete,
		RecordQueryEmpty,
		RecordHistoryList,
		RecordShareURL,
		RecordUpsert,
		RecordUpsertByKey,
		RecordBulkPatch,
		RecordPrimaryDocGet,
		RecordPrimaryDocCreate,
		TemplateSearch,
		AttachmentUpload,
		AttachmentPut,
		AttachmentRemove,
		ViewGet,
		ViewUpdate,
		ViewPresetApply,
		ViewDuplicate,
		ViewDelete,
		ViewGetLock,
		ViewLock,
		ViewGetFrozenCols,
		ViewSetFrozenCols,
		ViewGetRowHeight,
		ViewSetRowHeight,
		ViewSetFillColorRule,
		FormList,
		FormDelete,
		FormUpdate,
		FormFieldList,
		FormFieldUpdate,
		FormFieldHide,
		FormShareGet,
		FormShareUpdate,
		WorkflowEnable,
		WorkflowDisable,
		WorkflowGet,
		WorkflowList,
		WorkflowDeploy,
		DashboardConfigExample,
		DashboardGet,
		DashboardUpdate,
		DashboardDelete,
		DashboardArrange,
		DashboardShareGet,
		DashboardShareUpdate,
		ChartWidgetsExample,
		ChartGet,
		ChartUpdate,
		ChartDelete,
		ChartShareGet,
		ChartShareUpdate,
		ExportData,
		ImportFile,
		ImportUpload,
		ImportData,
		AdvpermEnable,
		AdvpermDisable,
		RoleList,
		RoleGet,
		RoleCreate,
		RoleUpdate,
		RoleDelete,
		RoleMembersAdd,
		RoleMembersUpdate,
		RoleCopy,
		RoleQueryUser,
		SectionCreate,
		SectionRename,
		SectionDelete,
		SectionReorder,
		SectionListEmpty,
		SectionListNodes,
		SectionMoveNode,
		URLResolve,
	)...)
}
