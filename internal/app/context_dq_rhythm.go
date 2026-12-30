// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package app

import (
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd/contract"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
	"github.com/spf13/cobra"
)

const (
	contextDQRhythmGetTool = "get_personal_rhythm"
	contextDQRhythmSetTool = "set_active_hours"
)

func newContextDQRhythmGetCommand(runtime *contextRuntime) *cobra.Command {
	const path = "ec dq rhythm get"
	title := "读取我的作息与当前生效可打扰时段"
	example := "dws ec dq rhythm get --format json"
	return newContextLeaf(corecmd.Spec{
		Use:     "get",
		Short:   title,
		Long:    "查询当前用户的上下班活跃时段、当前生效可打扰时段、最忙整点与 overrideVersion。日常默认传 includeStats=false；需查看近 14 天每小时/周几活跃分布明细时加 --include-stats。\n下一步：如需修改或重置可打扰时段，将返回的 overrideVersion 传给 dws ec dq rhythm set --expected-override-version。",
		Example: "  " + example + "\n  dws ec dq rhythm get --include-stats --format json",
		Flags: []corecmd.FlagSpec{
			{Name: "include-stats", Bind: "includeStats", Kind: corecmd.KindBool, Default: "false", Usage: "是否附带近 14 天每小时/周几活跃分布统计（默认 false）"},
		},
		Safety:        contextReadSafety(),
		OutputRollout: output.RolloutUnifiedActive,
		Contract: corecmd.ContractDecl{
			Identity:    contract.ToolIdentitySpec{ProductID: "ec", Name: "dq_rhythm_get", CanonicalPath: "ec.dq_rhythm_get", CLIPath: path, PrimaryCLIPath: path},
			Description: title,
			Interface:   contextCompositeInterface("通过 11137 调用 " + contextDQRhythmGetTool + "，读取本人作息与可打扰时段"),
			DryRun:      &contract.DryRunSpec{PreviewKind: contract.DryRunPreviewRequest},
			Parameters: []contract.ParamDecl{
				{Name: "include-stats", Property: "includeStats", InterfaceType: "boolean", Description: "是否包含近 14 天活跃分布统计（默认 false）"},
			},
			Selection: contract.SelectionSpec{
				AgentSummary: title,
				UseWhen:      []string{"查看当前可打扰时间、上下班活跃时段、最忙整点或修改作息前读取 overrideVersion"},
				AvoidWhen:    []string{"修改或重置可打扰时段使用 dws ec dq rhythm set；查看日历日程或闲忙使用 dws calendar"},
				Examples:     []string{example},
			},
			Result: contextResultSpec([]contract.ResultOutcome{contract.ResultOutcomeSuccess, contract.ResultOutcomeFailure}, contextDQCommonResultFields(nil)),
		},
		ResultInvoke: func(c *corecmd.Ctx, args map[string]any) (output.CommandResult, error) {
			includeStats, _ := c.Command().Flags().GetBool("include-stats")
			args["includeStats"] = includeStats
			receipt, dry, err := runtime.invokeContextDQ(c, contextDQRhythmGetTool, args)
			if err != nil {
				return nil, err
			}
			if dry {
				return output.Success(receipt, output.WithDryRun()), nil
			}
			if err := contextDQCheckReceiptError(c.Command(), contextDQRhythmGetTool, receipt); err != nil {
				return nil, err
			}
			return output.Success(receipt), nil
		},
	})
}

func newContextDQRhythmSetCommand(runtime *contextRuntime) *cobra.Command {
	const path = "ec dq rhythm set"
	title := "设置或重置我的可打扰时段"
	example := "dws ec dq rhythm set --start '09:30' --end '21:00' --note '工作日可打扰时段' --format json"
	resetExample := "dws ec dq rhythm set --reset --format json"
	return newContextLeaf(corecmd.Spec{
		Use:   "set",
		Short: title,
		Long: "设置本人的可打扰/活跃时段（--start 与 --end 成对，北京时间 HH:MM，仅支持同日时段，开始时间须早于结束时间），或传 --reset 清空手设并恢复系统自动推断。\n" +
			"建议先运行 dws ec dq rhythm get 读取 overrideVersion 并通过 --expected-override-version 传入；遇到 OVERRIDE_VERSION_CONFLICT 时重新读取当前配置后再决定，禁止盲目覆盖。",
		Example: "  " + example + "\n  " + resetExample,
		Flags: []corecmd.FlagSpec{
			{Name: "start", Bind: "start", OmitEmpty: true, Trim: true, Usage: "开始时间，北京时间 HH:MM（与 --end 成对，与 --reset 互斥，同日且开始早于结束）"},
			{Name: "end", Bind: "end", OmitEmpty: true, Trim: true, Usage: "结束时间，北京时间 HH:MM（与 --start 成对，与 --reset 互斥，同日且开始早于结束）"},
			{Name: "reset", Bind: "reset", Kind: corecmd.KindBool, Usage: "清空手设并恢复系统自动推断（与 --start/--end 互斥）"},
			{Name: "note", Bind: "note", OmitEmpty: true, Trim: true, Usage: "调整原因备注（≤200 字）"},
			{Name: "expected-override-version", Bind: "expectedOverrideVersion", Kind: corecmd.KindInt, Usage: "可选乐观锁版本（取自 dws ec dq rhythm get 的 overrideVersion）"},
		},
		Safety:        contextDQWriteSafety("medium", "idempotent"),
		OutputRollout: output.RolloutUnifiedActive,
		Contract: corecmd.ContractDecl{
			Identity:    contract.ToolIdentitySpec{ProductID: "ec", Name: "dq_rhythm_set", CanonicalPath: "ec.dq_rhythm_set", CLIPath: path, PrimaryCLIPath: path},
			Description: title,
			Interface:   contextCompositeInterface("通过 11137 调用 " + contextDQRhythmSetTool + "，设置或重置本人可打扰时段"),
			DryRun:      &contract.DryRunSpec{PreviewKind: contract.DryRunPreviewRequest},
			Parameters: []contract.ParamDecl{
				{Name: "start", Property: "start", Description: "北京时间 HH:MM，须早于同日的 end"},
				{Name: "end", Property: "end", Description: "北京时间 HH:MM，须晚于同日的 start"},
				{Name: "reset", Property: "reset", InterfaceType: "boolean", Description: "恢复系统自动推断（与 start/end 互斥）"},
				{Name: "note", Property: "note", Description: "调整说明备注（≤200 字）"},
				{Name: "expected-override-version", Property: "expectedOverrideVersion", InterfaceType: "integer", Description: "乐观锁覆写版本"},
			},
			Selection: contract.SelectionSpec{
				AgentSummary: title,
				UseWhen:      []string{"用户明确要求设置同日可打扰时间段或重置恢复系统自动推断"},
				AvoidWhen:    []string{"仅查询当前作息与可打扰时段使用 dws ec dq rhythm get"},
				Examples:     []string{example, resetExample},
			},
			Result: contextResultSpec([]contract.ResultOutcome{contract.ResultOutcomeSuccess, contract.ResultOutcomeFailure}, contextDQCommonResultFields(nil)),
		},
		Validate: func(cmd *cobra.Command, _ []string) error {
			start := strings.TrimSpace(flagString(cmd, "start"))
			end := strings.TrimSpace(flagString(cmd, "end"))
			reset, _ := cmd.Flags().GetBool("reset")
			if reset {
				if start != "" || end != "" {
					return apperrors.NewValidation("--reset 与 --start/--end 互斥，重置时请勿传起止时间")
				}
			} else {
				if start == "" || end == "" {
					return apperrors.NewValidation("设置可打扰时段必须同时指定 --start 和 --end（或使用 --reset 恢复自动推断）")
				}
				startMin, err := contextDQValidateHHMM("start", start)
				if err != nil {
					return err
				}
				endMin, err := contextDQValidateHHMM("end", end)
				if err != nil {
					return err
				}
				if startMin >= endMin {
					return apperrors.NewValidation("--start 须早于同日的 --end（暂不支持跨午夜时段）")
				}
			}
			if note := strings.TrimSpace(flagString(cmd, "note")); utf8.RuneCountInString(note) > 200 {
				return apperrors.NewValidation("--note 不能超过 200 个字符")
			}
			if cmd.Flags().Changed("expected-override-version") {
				ver, _ := cmd.Flags().GetInt("expected-override-version")
				if ver < 0 {
					return apperrors.NewValidation("--expected-override-version 须为非负整数")
				}
			}
			return nil
		},
		ResultInvoke: func(c *corecmd.Ctx, args map[string]any) (output.CommandResult, error) {
			cmd := c.Command()
			if cmd.Flags().Changed("expected-override-version") {
				ver, _ := cmd.Flags().GetInt("expected-override-version")
				args["expectedOverrideVersion"] = ver
			} else {
				delete(args, "expectedOverrideVersion")
			}
			if reset, ok := args["reset"].(bool); ok && !reset {
				delete(args, "reset")
			}
			receipt, dry, err := runtime.invokeContextDQ(c, contextDQRhythmSetTool, args)
			if err != nil {
				return nil, err
			}
			if dry {
				return output.Success(receipt, output.WithDryRun()), nil
			}
			if err := contextDQCheckReceiptError(cmd, contextDQRhythmSetTool, receipt); err != nil {
				return nil, err
			}
			return output.Success(receipt), nil
		},
	})
}

func contextDQValidateHHMM(flagName, value string) (int, error) {
	if len(value) != 5 || value[2] != ':' {
		return 0, apperrors.NewValidation(fmt.Sprintf("--%s 须为北京时间 HH:MM 格式（如 09:30）", flagName))
	}
	hour, errH := strconv.Atoi(value[:2])
	minute, errM := strconv.Atoi(value[3:])
	if errH != nil || errM != nil || hour < 0 || hour > 23 || minute < 0 || minute > 59 {
		return 0, apperrors.NewValidation(fmt.Sprintf("--%s 须为有效 24 小时制 HH:MM（00:00～23:59）", flagName))
	}
	return hour*60 + minute, nil
}
