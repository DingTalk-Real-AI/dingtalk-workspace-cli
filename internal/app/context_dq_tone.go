// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package app

import (
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd/contract"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
	"github.com/spf13/cobra"
)

const contextDQToneGetTool = "get_tone"

var (
	contextDQToneModes     = []string{"full", "brief", "reply", "outbound", "document", "rules"}
	contextDQToneAudiences = []string{"general", "manager", "peer", "external"}
)

func newContextDQToneGetCommand(runtime *contextRuntime) *cobra.Command {
	const path = "ec dq tone get"
	title := "读取我的表达风格与口吻规范"
	example := "dws ec dq tone get --mode reply --audience peer --format json"
	return newContextLeaf(corecmd.Spec{
		Use:     "get",
		Short:   title,
		Long:    "读取本人的表达语气与写作规范，返回 Markdown。替本人起草回复、主动沟通、汇报或文档前按场景选 --mode，明确对象时选 --audience。若简版返回 truncated=true 且需要完整规则，保持受众不变并改用 --mode full。仅限本人，不用于模仿他人；返回 code=NEEDS_REVIEW 或 EMPTY 时按通用得体风格写作，勿臆测。",
		Example: "  " + example + "\n  dws ec dq tone get --mode document --include-general=true --format json",
		Flags: []corecmd.FlagSpec{
			{Name: "mode", Bind: "mode", OmitEmpty: true, Trim: true, Enum: contextDQToneModes, Usage: "写作场景（full|brief|reply|outbound|document|rules，默认 full）"},
			{Name: "audience", Bind: "audience", OmitEmpty: true, Trim: true, Enum: contextDQToneAudiences, Usage: "沟通对象（general|manager|peer|external，省略不限）"},
			{Name: "include-general", Bind: "includeGeneral", Kind: corecmd.KindBool, Default: "true", Usage: "指定 --audience 时是否同时附带通用规则（默认 true）"},
		},
		Safety:        contextReadSafety(),
		OutputRollout: output.RolloutUnifiedActive,
		Contract: corecmd.ContractDecl{
			Identity:    contract.ToolIdentitySpec{ProductID: "ec", Name: "dq_tone_get", CanonicalPath: "ec.dq_tone_get", CLIPath: path, PrimaryCLIPath: path},
			Description: title,
			Interface:   contextCompositeInterface("通过 11137 调用 " + contextDQToneGetTool + "，读取本人表达风格与口吻"),
			DryRun:      &contract.DryRunSpec{PreviewKind: contract.DryRunPreviewRequest},
			Parameters: []contract.ParamDecl{
				{Name: "mode", Property: "mode", Description: "写作场景（full|brief|reply|outbound|document|rules）"},
				{Name: "audience", Property: "audience", Description: "沟通对象（general|manager|peer|external）"},
				{Name: "include-general", Property: "includeGeneral", InterfaceType: "boolean", Description: "是否附带通用规则（默认 true）"},
			},
			Selection: contract.SelectionSpec{
				AgentSummary: title,
				UseWhen:      []string{"替本人起草回复、主动沟通、向上汇报或撰写文档前，需要读取本人的表达语气与写作规范"},
				AvoidWhen:    []string{"了解本人工作画像用 dws ec dq profile get；读取个人工作习惯记忆用 dws ec dq memory get"},
				Examples:     []string{example},
			},
			Result: contextResultSpec([]contract.ResultOutcome{contract.ResultOutcomeSuccess, contract.ResultOutcomeFailure}, contextDQCommonResultFields(nil)),
		},
		ResultInvoke: func(c *corecmd.Ctx, args map[string]any) (output.CommandResult, error) {
			receipt, dry, err := runtime.invokeContextDQ(c, contextDQToneGetTool, args)
			if err != nil {
				return nil, err
			}
			if dry {
				return output.Success(receipt, output.WithDryRun()), nil
			}
			if err := contextDQCheckReceiptError(c.Command(), contextDQToneGetTool, receipt); err != nil {
				return nil, err
			}
			return output.Success(receipt), nil
		},
	})
}
