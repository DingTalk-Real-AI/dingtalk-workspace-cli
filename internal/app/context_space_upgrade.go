// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package app

import (
	"errors"
	"slices"
	"strings"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd/contract"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
	"github.com/spf13/cobra"
)

const contextSpaceUpgradeTool = "context_set_learning_upgrade"
const contextSpaceUpgradePath = "ec space upgrade"

const contextUpgradeMethodsHelp = "目标学习方式：wiki、emb、graph 的非空不重复组合（rag 等同于 emb），可重复传入，按选择原样透传。"

func newContextSpaceUpgradeCommand(runtime *contextRuntime) *cobra.Command {
	const title = "为已有知识空间开启 Wiki 或图谱"
	const wiki = "dws ec space upgrade --context-set <空间UUID> --learning-method emb --learning-method wiki"
	const graph = wiki + " --learning-method graph"
	return newContextLeaf(corecmd.Spec{
		Use: "upgrade", Short: title,
		Long: "用 ec ls 找到已有 Dataset 空间的 UUID，用 ec stat 核对当前学习策略和配置权限。" + contextUpgradeMethodsHelp +
			"CLI 不做组合拦截，也不自动补齐或降级其他层。非强制兼容性提示：上游升级接口当前可能要求完整目标策略（如包含 emb，开启图谱时包含 wiki + emb）；若服务端拒绝，CLI 原样返回错误和可用 trace，不自动改写参数或重试。先用 --dry-run 核对范围和出站策略，确认后提交。回执显示已保存的策略，任务 ID 可能缺失或沿用旧值。用 ec item status --scope space 核对构建进度，再验证产物。修改名称、描述和 Wiki 学习规则用 ec space edit。需要完整流程时执行 dws ec spec read --id " + contextSpaceUpgradeSpecID + " --format json。",
		Example: "  " + wiki + "\n  " + graph,
		Flags: []corecmd.FlagSpec{contextScopeFlag(),
			{Name: "learning-method", Usage: contextUpgradeMethodsHelp, Kind: corecmd.KindStringSlice, Required: true, MarkRequired: true,
				Enum: []string{"emb", "rag", "wiki", "graph"}, Bind: "learningMethods"},
		},
		OutputRollout: output.RolloutUnifiedActive,
		Safety:        contract.SafetySpec{Effect: "write", Risk: "medium", Confirmation: "user_required", Idempotency: "unknown"},
		Contract: corecmd.ContractDecl{
			Identity:    contract.ToolIdentitySpec{ProductID: "ec", Name: "set_learning_upgrade", CanonicalPath: "ec.set_learning_upgrade", CLIPath: contextSpaceUpgradePath, PrimaryCLIPath: contextSpaceUpgradePath},
			Description: title,
			Interface:   contextCompositeInterface("通过 10780 调用 " + contextSpaceUpgradeTool + "，按空间 UUID 限定请求范围，身份由网关注入"),
			DryRun:      &contract.DryRunSpec{PreviewKind: contract.DryRunPreviewRequest},
			Parameters: []contract.ParamDecl{contextScopeParam(),
				{Name: "learning-method", Property: "learningMethods", InterfaceType: "array", Required: contextBoolPtr(true), Description: contextUpgradeMethodsHelp},
			},
			Selection: contract.SelectionSpec{AgentSummary: title, UseWhen: []string{title},
				AvoidWhen: []string{"创建空间使用 ec mkdir，编辑空间资料使用 ec space edit，只查看进度使用 ec item status"}, Examples: []string{wiki, graph}},
			Result: contextResultSpec([]contract.ResultOutcome{contract.ResultOutcomeSuccess, contract.ResultOutcomeFailure}, map[string]any{
				"contextSetId":          contextLearningField("string", "目标知识空间 UUID"),
				"learningMethods":       map[string]any{"type": "array", "description": "服务端已保存的学习策略，可保留更高档的已有能力", "items": map[string]any{"type": "string"}},
				"learningUpgradeTaskId": map[string]any{"type": []string{"string", "null"}, "description": "服务端返回的可选任务 ID。可能沿用旧值，状态以空间进度为准"},
				"progressCommand":       contextLearningField("string", "回读空间级学习进度的命令"),
				"tool":                  contextLearningField("string", "预览的 MCP 工具"),
				"arguments":             map[string]any{"type": "object", "description": "dry-run 的请求参数", "additionalProperties": true},
				"executed":              contextLearningField("boolean", "dry-run 是否执行远端调用"),
			}),
		},
		Validate: func(cmd *cobra.Command, args []string) error {
			if err := contextValidateScope(cmd, args); err != nil {
				return err
			}
			id, _ := cmd.Flags().GetString("context-set")
			if !contextIsDatasetID(strings.TrimSpace(id)) {
				return apperrors.NewValidation("升级学习策略需要 Dataset 空间 UUID", apperrors.WithReason("context_learning_upgrade_dataset_required"))
			}
			methods, _ := cmd.Flags().GetStringSlice("learning-method")
			_, err := contextCanonicalUpgradeMethods(methods)
			return err
		},
		ResultInvoke: func(c *corecmd.Ctx, args map[string]any) (output.CommandResult, error) {
			return invokeContextSpaceUpgrade(c, runtime, args)
		},
	})
}

func contextCanonicalUpgradeMethods(methods []string) ([]string, error) {
	seen := make(map[string]bool, len(methods))
	invalid := func() error {
		return apperrors.NewValidation(contextUpgradeMethodsHelp+" 学习方式不能为空或重复。", apperrors.WithReason("context_learning_methods_invalid"))
	}
	if len(methods) == 0 {
		return nil, invalid()
	}
	for _, method := range methods {
		if method == "rag" {
			method = "emb"
		}
		if seen[method] || !slices.Contains(contextSupportedLearningMethods, method) {
			return nil, invalid()
		}
		seen[method] = true
	}
	ordered := make([]string, 0, len(seen))
	for _, method := range contextSupportedLearningMethods {
		if seen[method] {
			ordered = append(ordered, method)
		}
	}
	return ordered, nil
}

func invokeContextSpaceUpgrade(c *corecmd.Ctx, runtime *contextRuntime, args map[string]any) (output.CommandResult, error) {
	// Validate has checked the same slice. Argument binding only trims or
	// drops whitespace that validation already rejects.
	methods, _ := contextCanonicalUpgradeMethods(args["learningMethods"].([]string))
	args["learningMethods"] = methods
	if runtime.dryRun() {
		return output.Success(map[string]any{"tool": contextSpaceUpgradeTool, "arguments": args, "executed": false}, output.WithDryRun()), nil
	}
	id := args["contextSetId"].(string)
	ctx := c.Command().Context()
	session, err := runtime.session(ctx, contextSourceMCPID, []string{id})
	if err != nil {
		return nil, err
	}
	payload, err := session.call(ctx, contextSpaceUpgradeTool, args)
	if err != nil {
		var typed *apperrors.Error
		if errors.As(err, &typed) && typed.Reason == "published_mcp_tool_not_found" {
			return nil, contextUpgradeContractUnavailable()
		}
		return nil, err
	}
	if err := contextManagementIdentity(payload, id); err != nil {
		return nil, err
	}
	actual, _ := payload["learningMethods"].([]any)
	for _, method := range methods {
		if !slices.Contains(actual, any(method)) {
			return nil, contextManagementResponseError("回执未确认所请求的学习策略，先回读空间配置")
		}
	}
	payload["progressCommand"] = contextStatusNextCommand(id, nil) + " --format json"
	return output.Success(payload), nil
}

func contextUpgradeContractUnavailable() error {
	return apperrors.NewDiscovery("已发布 MCP 尚未开放知识空间学习策略升级，请求尚未发送",
		apperrors.WithReason("context_learning_upgrade_contract_unavailable"), apperrors.WithExecutionStarted(false),
		apperrors.WithHint("等 MCP 发布学习策略升级工具及其输入契约后再提交。"),
		apperrors.WithActions("dws mcp published tools "+contextSourceMCPID+" --format json"))
}
