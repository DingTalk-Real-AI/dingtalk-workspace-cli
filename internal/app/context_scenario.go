// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package app

import (
	"encoding/base64"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd/contract"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
	"github.com/spf13/cobra"
)

func newContextScenarioCommand() *cobra.Command {
	group := contextGroup("spec", "内置场景目录与完整 SPEC（本地只读）")
	group.Long = contextScenarioRouting
	group.AddCommand(newContextScenarioLeaf(false), newContextScenarioLeaf(true))
	return group
}

func newContextScenarioLeaf(detail bool) *cobra.Command {
	use, name, title := "ls", "list", "查询轻量场景目录和适用条件"
	flags := []corecmd.FlagSpec{
		{Name: "page-size", Usage: "每页 1 至 100 项；默认一页返回全部内置场景", Kind: corecmd.KindInt, Default: "20", Bind: "pageSize"},
		{Name: "cursor", Usage: "上一页 next_token；绑定注册表修订和页大小", Bind: "cursor"},
	}
	var pagination *contract.PaginationSpec
	pagination = &contract.PaginationSpec{Kind: "cursor", CursorParameter: "cursor"}
	example := "dws ec spec ls --format json"
	if detail {
		use, name, title = "read", "get", "读取指定场景的完整 SPEC 和执行协议"
		flags = []corecmd.FlagSpec{{Name: "id", Usage: "spec ls 返回的稳定场景 ID（必填；不是路径）", Required: true, MarkRequired: true, Trim: true, Bind: "id"}}
		pagination = nil
		example = "dws ec spec read --id create-enterprise-space --format json"
	}
	path := "ec spec " + use
	return newContextLeaf(corecmd.Spec{
		Use: use, Short: title, Long: contextScenarioRouting, Example: example,
		OutputRollout: output.RolloutUnifiedActive, Flags: flags, Safety: contextReadSafety(),
		Contract: corecmd.ContractDecl{
			Identity:    contract.ToolIdentitySpec{ProductID: "ec", Name: "scenario_" + name, CanonicalPath: "ec.scenario_" + name, CLIPath: path, PrimaryCLIPath: path},
			Description: contextScenarioRouting,
			Interface:   &contract.InterfaceSpec{Mode: contract.InterfaceModeLocal, Availability: contract.InterfaceAvailable, Reason: "本地内置注册表；无模型、业务登录或业务调用"},
			Selection:   contract.SelectionSpec{AgentSummary: title + "。" + contextScenarioRouting, UseWhen: []string{title}, AvoidWhen: []string{"不在此执行构建；匹配后遵循完整 SPEC 调用已有命令，无匹配按 dws ec -h 继续"}, Examples: []string{example}},
			Result:      contextScenarioResultSpec(detail), Pagination: pagination,
		},
		ResultInvoke: func(c *corecmd.Ctx, args map[string]any) (output.CommandResult, error) {
			entries, revision := contextScenarioRegistry()
			if detail {
				for _, entry := range entries {
					if entry.ID == args["id"] {
						return output.Success(entry), nil
					}
				}
				return nil, contextScenarioInputError("未知或空场景 ID；ID 必须来自内置目录")
			}
			size, _ := c.Command().Flags().GetInt("page-size")
			if size < 1 || size > 100 {
				return nil, contextScenarioInputError("--page-size 必须在 1 至 100 之间")
			}
			cursor, _ := c.Command().Flags().GetString("cursor")
			offset, err := contextScenarioOffset(cursor, revision, size, len(entries))
			if err != nil {
				return nil, err
			}
			end := min(offset+size, len(entries))
			items := make([]contextScenarioSummary, 0, end-offset)
			for _, entry := range entries[offset:end] {
				items = append(items, entry.contextScenarioSummary)
			}
			next := ""
			if end < len(entries) {
				next = base64.RawURLEncoding.EncodeToString([]byte(fmt.Sprintf("%s:%d:%d", revision, size, end)))
			}
			return output.Success(map[string]any{"items": items, "registryRevision": revision, "routingGuidance": contextScenarioRouting, "fallback": contextScenarioFallbackRule()}, output.WithMeta(&output.Meta{Count: output.NewCount(len(items)), Pagination: &output.Pagination{EndpointExhausted: end == len(entries), NextToken: next, Pages: 1, Items: len(items)}})), nil
		},
	})
}

func contextScenarioInputError(message string) error {
	return apperrors.NewValidation(message, apperrors.WithReason("context_scenario_invalid_input"), apperrors.WithHint("执行 dws ec spec ls --format json 重新读取目录；无适用场景时按 dws ec -h 查找命令继续任务。"), apperrors.WithActions("dws ec spec ls --format json", "dws ec -h"))
}

func contextScenarioOffset(cursor, revision string, size, total int) (int, error) {
	if cursor == "" {
		return 0, nil
	}
	raw, err := base64.RawURLEncoding.DecodeString(cursor)
	parts := strings.Split(string(raw), ":")
	if err != nil || len(parts) != 3 || parts[0] != revision || parts[1] != strconv.Itoa(size) {
		return 0, contextScenarioInputError("游标无效或目录/页大小已变化；请去掉 --cursor 从第一页重新查询")
	}
	offset, err := strconv.Atoi(parts[2])
	if err != nil || offset <= 0 || offset >= total || offset%size != 0 {
		return 0, contextScenarioInputError("游标位置无效；请从第一页重新查询")
	}
	return offset, nil
}

// Only the two built-in read leaves bypass edition business-login hooks.
func isContextScenarioCommand(cmd *cobra.Command) bool {
	if cmd == nil {
		return false
	}
	switch strings.TrimPrefix(cmd.CommandPath(), cmd.Root().Name()+" ") {
	case "ec spec ls", "ec spec read":
		return true
	default:
		return false
	}
}

func contextScenarioResultSpec(detail bool) *contract.ResultSpec {
	field := contextLearningField
	stringArray := func(description string) map[string]any {
		return map[string]any{"type": "array", "description": description, "items": map[string]any{"type": "string"}}
	}
	props := map[string]any{
		"id": field("string", "稳定场景 ID"), "name": field("string", "场景名称"), "summary": field("string", "适用范围摘要"),
		"useWhen": stringArray("适用意图"), "avoidWhen": stringArray("不适用意图和澄清边界"), "requiredInputs": stringArray("场景所需输入"),
		"specVersion": field("string", "正文版本"), "workflowVersion": field("integer", "执行协议版本"), "specSha256": field("string", "完整 specMarkdown UTF-8 字节的 SHA256"), "readCommand": field("string", "读取完整 SPEC 的命令"),
	}
	common := map[string]any{"routingGuidance": field("string", "用途、场景优先顺序和受授权约束的回退规则"), "fallback": map[string]any{"type": "object", "description": "没有适用场景时的统一回退策略", "required": []string{"onNoMatch", "helpCommands", "stopOnNoMatch"}, "properties": map[string]any{"onNoMatch": field("string", "continue_with_command_help"), "helpCommands": stringArray("只包含 dws ec -h"), "stopOnNoMatch": field("boolean", "无匹配时不中止任务，固定 false")}}}
	if detail {
		props["specMarkdown"] = field("string", "所选版本的完整 SPEC 正文")
		props["limitations"] = stringArray("协议与真实业务能力的边界；不能落实的要求需报告阻塞")
		props["workflow"] = map[string]any{"type": "array", "description": "场景执行步骤", "items": map[string]any{"type": "object", "required": []string{"id", "title", "preconditions", "confirmationRequired", "commands", "completionEvidence"}, "properties": map[string]any{"id": field("string", "稳定步骤 ID"), "title": field("string", "阶段名称"), "preconditions": stringArray("阶段前置条件"), "confirmationRequired": field("boolean", "步骤是否需要用户确认"), "commands": stringArray("已有命令 Help 引用；不代表 CLI 已执行这些命令"), "completionEvidence": stringArray("真实完成证据；受理不等于完成")}}}
		for k, v := range common {
			props[k] = v
		}
	} else {
		common["items"] = map[string]any{"type": "array", "description": "当前页轻量场景目录；不含正文", "items": map[string]any{"type": "object", "properties": props, "required": []string{"id", "name", "summary", "useWhen", "avoidWhen", "requiredInputs", "specVersion", "workflowVersion", "specSha256", "readCommand"}}}
		common["registryRevision"] = field("string", "绑定完整正文、元数据和协议的目录修订摘要")
		props = common
	}
	required := make([]string, 0, len(props))
	// Stable required ordering keeps Schema assembly deterministic.
	for k := range props {
		required = append(required, k)
	}
	slices.Sort(required)
	return contextResultSpec([]contract.ResultOutcome{contract.ResultOutcomeSuccess}, props, required...)
}
