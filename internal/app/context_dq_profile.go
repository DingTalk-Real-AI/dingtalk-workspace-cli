// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package app

import (
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd/contract"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
	"github.com/spf13/cobra"
)

const contextDQProfileGetTool = "get_profile"

var contextDQProfileModes = []string{"full", "brief", "identity", "work_style"}

func newContextDQProfileGetCommand(runtime *contextRuntime) *cobra.Command {
	const path = "ec dq profile get"
	title := "读取我的个人工作画像"
	example := "dws ec dq profile get --mode brief --format json"
	return newContextLeaf(corecmd.Spec{
		Use:     "get",
		Short:   title,
		Long:    "读取本人个人工作画像（身份、汇报关系、近期重点、工作风格），返回 Markdown。快速了解传 --mode brief，完整分析传 full，仅看身份/工作风格传 identity / work_style。仅限本人，不查他人；返回 code=EMPTY 表示尚无画像，勿编造。",
		Example: "  " + example + "\n  dws ec dq profile get --mode full --include-stale=false --format json",
		Flags: []corecmd.FlagSpec{
			{Name: "mode", Bind: "mode", OmitEmpty: true, Trim: true, Enum: contextDQProfileModes, Usage: "输出范围（full|brief|identity|work_style，默认 full）"},
			{Name: "include-stale", Bind: "includeStale", Kind: corecmd.KindBool, Default: "true", Usage: "是否包含待刷新的画像内容（默认 true；传 --include-stale=false 只看已确认内容）"},
		},
		Safety:        contextReadSafety(),
		OutputRollout: output.RolloutUnifiedActive,
		Contract: corecmd.ContractDecl{
			Identity:    contract.ToolIdentitySpec{ProductID: "ec", Name: "dq_profile_get", CanonicalPath: "ec.dq_profile_get", CLIPath: path, PrimaryCLIPath: path},
			Description: title,
			Interface:   contextCompositeInterface("通过 11137 调用 " + contextDQProfileGetTool + "，读取本人工作画像"),
			DryRun:      &contract.DryRunSpec{PreviewKind: contract.DryRunPreviewRequest},
			Parameters: []contract.ParamDecl{
				{Name: "mode", Property: "mode", Description: "输出模式（full|brief|identity|work_style）"},
				{Name: "include-stale", Property: "includeStale", InterfaceType: "boolean", Description: "是否包含待刷新内容（默认 true）"},
			},
			Selection: contract.SelectionSpec{
				AgentSummary: title,
				UseWhen:      []string{"了解本人的工作画像、身份背景、汇报关系、近期重点或工作风格"},
				AvoidWhen:    []string{"读取表达语气和写作规范用 dws ec dq tone get；查询通讯录同事信息用 dws contact 或 aisearch"},
				Examples:     []string{example},
			},
			Result: contextResultSpec([]contract.ResultOutcome{contract.ResultOutcomeSuccess, contract.ResultOutcomeFailure}, contextDQCommonResultFields(nil)),
		},
		ResultInvoke: func(c *corecmd.Ctx, args map[string]any) (output.CommandResult, error) {
			receipt, dry, err := runtime.invokeContextDQ(c, contextDQProfileGetTool, args)
			if err != nil {
				return nil, err
			}
			if dry {
				return output.Success(receipt, output.WithDryRun()), nil
			}
			if err := contextDQCheckReceiptError(c.Command(), contextDQProfileGetTool, receipt); err != nil {
				return nil, err
			}
			return output.Success(receipt), nil
		},
	})
}
