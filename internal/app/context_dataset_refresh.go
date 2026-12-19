// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package app

import (
	"strings"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd/contract"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
	"github.com/spf13/cobra"
)

const (
	contextDatasetRefreshPolicyGetTool = "get_context_set_refresh_policy"
	contextDatasetRefreshPolicySetTool = "set_context_set_refresh_policy"
	contextDatasetRefreshUpdatePath    = "ec task refresh-policy update"
)

func newContextDatasetRefreshPolicyGetCommand(runtime *contextRuntime) *cobra.Command {
	const path = "ec task refresh-policy status"
	const example = "dws " + path + " --context-set <空间UUID>"
	return newContextLeaf(corecmd.Spec{
		Use: "status", Short: "查询 Dataset 知识空间定时刷新配置",
		Long:          "用 ec ls 获取目标 Dataset 空间 UUID，再查询各平台和来源类别的开关、周期和下次刷新时间。ACTIVE 和 PAUSED 表示配置状态。查询 SC 空间的策略请使用 ec stat。",
		Example:       "  " + example,
		Flags:         []corecmd.FlagSpec{contextScopeFlag()},
		Safety:        contextReadSafety(),
		OutputRollout: output.RolloutUnifiedActive,
		Validate:      contextValidateDatasetRefreshScope,
		Contract: corecmd.ContractDecl{
			Identity:    contract.ToolIdentitySpec{ProductID: "ec", Name: "get_refresh_policy", CanonicalPath: "ec.get_refresh_policy", CLIPath: path, PrimaryCLIPath: path},
			Description: "查询 Dataset 知识空间各来源类别的定时刷新配置",
			Interface:   contextCompositeInterface("通过 10780 调用 get_context_set_refresh_policy，身份由网关注入"),
			Parameters:  []contract.ParamDecl{contextScopeParam()},
			Selection: contract.SelectionSpec{
				AgentSummary: "读回 Dataset 定时刷新配置",
				UseWhen:      []string{"查看当前配置或核对定时刷新设置是否生效"},
				AvoidWhen:    []string{"查询 SC 空间策略使用 ec stat；查学习进度使用 ec item status"},
				Examples:     []string{example},
			},
			Result: contextResultSpec([]contract.ResultOutcome{contract.ResultOutcomeSuccess, contract.ResultOutcomeFailure}, map[string]any{
				"contextSetId":    contextLearningField("string", "所查知识空间 ID"),
				"refreshPolicies": map[string]any{"type": "array", "description": "分类定时刷新配置", "items": map[string]any{"type": "object", "additionalProperties": true}},
			}, "contextSetId", "refreshPolicies"),
		},
		ResultInvoke: func(c *corecmd.Ctx, args map[string]any) (output.CommandResult, error) {
			return invokeContextDatasetRefresh(c, runtime, contextDatasetRefreshPolicyGetTool, args)
		},
	})
}

func newContextDatasetRefreshPolicySetCommand(runtime *contextRuntime) *cobra.Command {
	const path = contextDatasetRefreshUpdatePath
	const example = "dws " + path + " --context-set <空间UUID> --platform DINGTALK --source-type KNOWLEDGE_BASE --enabled=true --interval-minutes 60"
	return newContextLeaf(corecmd.Spec{
		Use: "update", Short: "设置 Dataset 知识空间定时刷新",
		Long:          "用 ec ls 获取目标 Dataset 空间 UUID，再按平台和来源类别设置定时刷新。钉钉支持 KNOWLEDGE_BASE、FLASH_NOTE、CALENDAR、MAIL、TODO、APPROVAL；飞书支持 DOCUMENT、KNOWLEDGE_BASE、FLASH_NOTE、CALENDAR。关闭传 --enabled=false，仍需提供周期。保存后用 ec task refresh-policy status 回读。",
		Example:       "  " + example,
		OutputRollout: output.RolloutUnifiedActive,
		Flags: []corecmd.FlagSpec{
			contextScopeFlag(),
			{Name: "platform", Usage: "DINGTALK 或 FEISHU", Enum: []string{"DINGTALK", "FEISHU"}, Required: true, MarkRequired: true, Bind: "platform"},
			{Name: "source-type", Usage: "平台对应的来源类别", Enum: []string{"KNOWLEDGE_BASE", "FLASH_NOTE", "CALENDAR", "MAIL", "TODO", "APPROVAL", "DOCUMENT"}, Required: true, MarkRequired: true, Bind: "sourceType"},
			{Name: "enabled", Usage: "显式 true 开启或 false 关闭", Kind: corecmd.KindBool, Required: true, MarkRequired: true, Bind: "enabled"},
			{Name: "interval-minutes", Usage: "刷新周期，60～43200 分钟", Kind: corecmd.KindInt, Required: true, MarkRequired: true, Bind: "intervalMinutes"},
		},
		Validate: contextValidateDatasetRefreshUpdate,
		Safety:   contract.SafetySpec{Effect: "write", Risk: "medium", Confirmation: "user_required", Idempotency: "unknown"},
		Contract: corecmd.ContractDecl{
			Identity:    contract.ToolIdentitySpec{ProductID: "ec", Name: "update_dataset_refresh_policy", CanonicalPath: "ec.update_dataset_refresh_policy", CLIPath: path, PrimaryCLIPath: path},
			Description: "配置 Dataset 知识空间一个来源类别的定时刷新开关和周期",
			Interface:   contextCompositeInterface("通过 10780 调用 set_context_set_refresh_policy，身份由网关注入"),
			DryRun:      &contract.DryRunSpec{PreviewKind: contract.DryRunPreviewRequest},
			Parameters: []contract.ParamDecl{contextScopeParam(),
				{Name: "platform", Property: "platform", InterfaceType: "string", Required: contextBoolPtr(true)},
				{Name: "source-type", Property: "sourceType", InterfaceType: "string", Required: contextBoolPtr(true)},
				{Name: "enabled", Property: "enabled", InterfaceType: "boolean", Required: contextBoolPtr(true)},
				{Name: "interval-minutes", Property: "intervalMinutes", InterfaceType: "integer", Required: contextBoolPtr(true)},
			},
			Selection: contract.SelectionSpec{
				AgentSummary: "修改 Dataset 知识空间定时刷新",
				UseWhen:      []string{"需要开启、关闭或调整指定类别的定时刷新周期"},
				AvoidWhen:    []string{"只查询设置使用 ec task refresh-policy status"},
				Examples:     []string{example},
			},
			Result: contextResultSpec([]contract.ResultOutcome{contract.ResultOutcomeSuccess, contract.ResultOutcomeFailure}, map[string]any{
				"contextSetId": contextLearningField("string", "已保存刷新配置的知识空间 ID"),
			}, "contextSetId"),
		},
		ResultInvoke: func(c *corecmd.Ctx, args map[string]any) (output.CommandResult, error) {
			return invokeContextDatasetRefresh(c, runtime, contextDatasetRefreshPolicySetTool, args)
		},
	})
}

func contextValidateDatasetRefreshScope(cmd *cobra.Command, args []string) error {
	if err := contextValidateScope(cmd, args); err != nil {
		return err
	}
	id, _ := cmd.Flags().GetString("context-set")
	if !contextIsDatasetID(strings.TrimSpace(id)) {
		return apperrors.NewValidation("Dataset 定时刷新需要空间 UUID", apperrors.WithReason("context_refresh_dataset_required"))
	}
	return nil
}

func contextValidateDatasetRefreshUpdate(cmd *cobra.Command, args []string) error {
	if err := contextValidateDatasetRefreshScope(cmd, args); err != nil {
		return err
	}
	platform, _ := cmd.Flags().GetString("platform")
	sourceType, _ := cmd.Flags().GetString("source-type")
	switch sourceType {
	case "DOCUMENT":
		if platform != "FEISHU" {
			return apperrors.NewValidation("DOCUMENT 仅支持 FEISHU", apperrors.WithReason("context_refresh_category_invalid"))
		}
	case "MAIL", "TODO", "APPROVAL":
		if platform != "DINGTALK" {
			return apperrors.NewValidation("MAIL、TODO、APPROVAL 仅支持 DINGTALK", apperrors.WithReason("context_refresh_category_invalid"))
		}
	}
	minutes, _ := cmd.Flags().GetInt("interval-minutes")
	if minutes < 60 || minutes > 43200 {
		return apperrors.NewValidation("--interval-minutes 必须为 60～43200 分钟", apperrors.WithReason("context_refresh_interval_invalid"))
	}
	return nil
}

func invokeContextDatasetRefresh(c *corecmd.Ctx, runtime *contextRuntime, tool string, args map[string]any) (output.CommandResult, error) {
	if runtime.dryRun() {
		return output.Success(map[string]any{"tool": tool, "params": args, "executed": false}, output.WithDryRun()), nil
	}
	id := args["contextSetId"].(string)
	ctx := c.Command().Context()
	session, err := runtime.session(ctx, contextSourceMCPID, []string{id})
	if err != nil {
		return nil, err
	}
	payload, err := session.call(ctx, tool, args)
	if err != nil {
		return nil, err
	}
	if payload["success"] != true {
		return nil, contextManagementResponseError("定时刷新回执缺少有效的 success 标记")
	}
	result := map[string]any{"contextSetId": id}
	if tool == contextDatasetRefreshPolicyGetTool {
		policies, ok := payload["refreshPolicies"].([]any)
		if !ok {
			return nil, contextManagementResponseError("定时刷新查询回执缺少 refreshPolicies 数组")
		}
		result["refreshPolicies"] = policies
	} else if err := contextManagementIdentity(payload, id); err != nil {
		return nil, err
	}
	return output.Success(result), nil
}
