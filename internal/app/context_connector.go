// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package app

import (
	"encoding/json"
	"strconv"
	"strings"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd/contract"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/jsonutil"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
	"github.com/spf13/cobra"
)

const contextConnectorListTool = "context_connectors_list"
const contextConnectorCallTool = "context_connector_tool_call"

func newContextConnectorCommand(runtime *contextRuntime) *cobra.Command {
	group := contextGroup("connector", "发现并读取当前组织已配置的连接器资料")
	group.Long = "先用 connector ls 获取实例、工具及输入 Schema，再用 connector call 查询候选或读取正文。添加选中的文档使用 ec add-resource。"
	outcomes := []contract.ResultOutcome{contract.ResultOutcomeSuccess, contract.ResultOutcomeFailure}
	group.AddCommand(newContextLeaf(corecmd.Spec{
		Use: "ls", Short: "列出连接器实例、授权状态及工具 Schema",
		Long:          "列出当前组织和成员可见的连接器。查看每个实例的 authorizationStatus 和 tools。授权状态要求接入时，请用户在连接器页面完成授权后重新发现；只有 tools 中实际返回的工具可调用。",
		OutputRollout: output.RolloutUnifiedActive,
		Flags: []corecmd.FlagSpec{
			{Name: "connector-id", Bind: "connectorId", Usage: "可选，按已知连接器 ID 精确筛选", Trim: true},
		},
		Safety: contextReadSafety(),
		Contract: corecmd.ContractDecl{
			Identity:    contract.ToolIdentitySpec{ProductID: "ec", Name: "connector_list", CanonicalPath: "ec.connector_list", CLIPath: "ec connector ls", PrimaryCLIPath: "ec connector ls"},
			Description: "查找当前成员可使用的已配置连接器，并返回各实例的工具和输入 Schema",
			Interface:   contextCompositeInterface("通过 Context MCP 发现当前成员可调用的连接器工具"),
			Parameters: []contract.ParamDecl{
				{Name: "connector-id", Property: "connectorId", InterfaceType: "string", Description: "省略时列出当前成员可见连接器"},
			},
			Selection: contract.SelectionSpec{
				AgentSummary: "从当前成员的目录取得实例、授权状态、工具、分组、能力版本和输入 Schema；tools 为空时先核对实例授权和工具是否开放",
				UseWhen:      []string{"用户要查找已配置连接器中的文档或资料"},
				AvoidWhen:    []string{"已经知道目标知识空间内条目时，使用 ec item get"},
				Examples:     []string{"dws ec connector ls --connector-id yuque"},
			},
			Result: contextResultSpec(outcomes, map[string]any{"connectors": map[string]any{
				"type": "array", "description": "当前成员可见实例、授权状态及工具 Schema",
				"items": map[string]any{"type": "object", "additionalProperties": true},
			}}, "connectors"),
		},
		ResultInvoke: func(c *corecmd.Ctx, args map[string]any) (output.CommandResult, error) {
			request := map[string]any{}
			if id := stringMapValue(args, "connectorId"); id != "" {
				request["connectorId"] = id
			}
			return runtime.runConnectorTool(c, contextConnectorListTool, request)
		},
	}))
	group.AddCommand(newContextLeaf(corecmd.Spec{
		Use: "call", Short: "按发现结果调用连接器的只读工具",
		Long:          "从 ec connector ls 的同一实例及工具条目取 connectorId、instanceId、groupId、toolName 和 capabilityVersion。--arguments 按其 inputSchema 填 JSON 对象，无参传 {}。工具提供 list_options 时先逐层选候选，再用 list_resources 取资源。候选引用、资源定位符和游标从 structuredContent 原样取用，保留选源时的 selectedPath；正文见 content。版本变化后重新发现工具。",
		OutputRollout: output.RolloutUnifiedActive,
		Flags: []corecmd.FlagSpec{
			contextRequiredFlag("connector-id", "connectorId", "目录返回的连接器 ID"),
			contextRequiredFlag("instance-id", "instanceId", "同一连接器的实例 ID"),
			contextRequiredFlag("group-id", "groupId", "所选工具的分组 ID"),
			contextRequiredFlag("tool-name", "toolName", "所选工具名"),
			contextRequiredFlag("capability-version", "capabilityVersion", "所选工具的正整数版本，原样传入"),
			contextRequiredFlag("arguments", "arguments", "所选工具的 JSON 参数对象，无参传 {}"),
		},
		Safety: contextReadSafety(),
		Contract: corecmd.ContractDecl{
			Identity:    contract.ToolIdentitySpec{ProductID: "ec", Name: "connector_call", CanonicalPath: "ec.connector_call", CLIPath: "ec connector call", PrimaryCLIPath: "ec connector call"},
			Description: "调用当前成员可用的已发现连接器只读工具，返回正文块和结构化结果",
			Interface:   contextCompositeInterface("通过 Context MCP 调用目录中具备授权的连接器工具"),
			Parameters: []contract.ParamDecl{
				{Name: "connector-id", Property: "connectorId", InterfaceType: "string"},
				{Name: "instance-id", Property: "instanceId", InterfaceType: "string"},
				{Name: "group-id", Property: "groupId", InterfaceType: "string"},
				{Name: "tool-name", Property: "toolName", InterfaceType: "string"},
				{Name: "capability-version", Property: "capabilityVersion", InterfaceType: "string", Description: "目录给出的十进制正整数版本，按原值传递"},
				{Name: "arguments", Property: "arguments", InterfaceType: "string", Description: "按工具 inputSchema 生成的 JSON 对象字符串"},
			},
			Selection: contract.SelectionSpec{
				AgentSummary: "在同一个目录条目上按 Schema 查询候选、资源或正文，可原样续传游标",
				UseWhen:      []string{"已经从 ec connector ls 得到所选工具的完整路由和 Schema"},
				AvoidWhen:    []string{"用户要求将选中资源添加到知识空间时，使用 ec add-resource"},
				Examples:     []string{`dws ec connector call --connector-id <连接器ID> --instance-id <实例ID> --group-id <分组ID> --tool-name <工具名> --capability-version <版本> --arguments '{"order":0,"selectedPath":[]}'`},
			},
			Result: contextResultSpec(outcomes, map[string]any{
				"content": map[string]any{"type": "array", "description": "正文和其他内容块",
					"items": map[string]any{"type": "object", "additionalProperties": true}},
				"structuredContent": map[string]any{"type": []string{"object", "null"}, "description": "具体工具返回的候选、资源或分页信息", "additionalProperties": true},
			}, "content"),
		},
		ResultInvoke: func(c *corecmd.Ctx, args map[string]any) (output.CommandResult, error) {
			version, err := strconv.ParseInt(stringMapValue(args, "capabilityVersion"), 10, 64)
			if err != nil || version <= 0 {
				return nil, apperrors.NewValidation("--capability-version 需要 ec connector ls 返回的正整数版本")
			}
			raw := stringMapValue(args, "arguments")
			var params map[string]any
			decoder := json.NewDecoder(strings.NewReader(raw))
			decoder.UseNumber()
			if jsonutil.RejectDuplicateObjectKeys([]byte(raw)) != nil || decoder.Decode(&params) != nil || params == nil {
				return nil, apperrors.NewValidation("--arguments 需要连接器工具 Schema 对应的 JSON 对象")
			}
			args["capabilityVersion"] = version
			args["arguments"] = params
			return runtime.runConnectorTool(c, contextConnectorCallTool, args)
		},
	}))
	return group
}

func (r *contextRuntime) runConnectorTool(c *corecmd.Ctx, tool string, request map[string]any) (output.CommandResult, error) {
	if r.dryRun() {
		return output.Success(map[string]any{"tool": tool, "executed": false, "request": request}, output.WithDryRun()), nil
	}
	ctx := c.Command().Context()
	session, err := r.session(ctx, contextSourceMCPID, nil)
	if err != nil {
		return nil, err
	}
	result, err := session.call(ctx, tool, request)
	if err != nil {
		return nil, err
	}
	return output.Success(result), nil
}
