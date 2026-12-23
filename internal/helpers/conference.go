// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package helpers

import (
	"errors"

	"github.com/spf13/cobra"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd/contract"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
)

// ──────────────────────────────────────────────────────────
// dws conference — 钉钉视频会议
//
// 接入工具：
//   list_meeting_members（查询会议参会人名单，会议云端 MCP 服务）
// ──────────────────────────────────────────────────────────

// conferenceServerID 是承载视频会议工具的云端 MCP 服务 ID，与 edition 补充服务一致。
const conferenceServerID = "conference"

func newConferenceCommand() *cobra.Command {
	contract.RegisterProductDecl(contract.ProductDecl{
		ID: conferenceServerID,
		HelpReferences: contract.HelpReferences{
			RelatedSkills: []string{"dingtalk-misc", "dingtalk-calendar", "dingtalk-event"},
			Documentation: []contract.HelpDocumentation{
				contract.SkillDocumentation("视频会议命令参考", "dingtalk-misc", "references/conference.md"),
				contract.SkillDocumentation("会议事件参考", "dingtalk-event", "references/event-meeting.md"),
			},
		},
		Selection: contract.ProductSelectionDecl{
			AgentSummary: "钉钉视频会议能力：按会议号或会议实例 ID 查询六个月内进行中及已结束会议的参会人名单",
			UseWhen: []string{
				"需要按会议号（roomCode）或会议实例 ID（conferenceId）查询六个月内进行中或已结束视频会议的参会人名单时",
			},
			AvoidWhen: []string{
				"预约会议日程、管理日程参与者、预订会议室或查询闲忙使用 dws calendar",
				"查询会议纪要、转写原文或待办使用 dws minutes",
				"实时监听会议开始、成员入会、会议结束或会议邀请事件使用 dws event",
				"开启或关闭个人 VoIP 通话纪要自动开启使用 dws voip",
				"发起实时视频会议或进行会中音视频控制在钉钉客户端操作",
			},
		},
	})

	root := newGroupCommand(&cobra.Command{
		Use:   conferenceServerID,
		Short: "视频会议",
		Long: `钉钉视频会议能力。

命令结构:
  dws conference member list          查询六个月内进行中或已结束会议的参会人名单`,
		RunE: groupRunE,
	})
	root.AddCommand(
		newConferenceMemberCommand(),
		newConferenceCompatMeetingCommand(),
	)
	return root
}

func runConferenceCompatUnavailable(*cobra.Command, []string) error {
	return apperrors.NewValidation("该兼容命令当前不可用：预约日程请使用 dws calendar event create，发起或邀请入会请在钉钉客户端操作")
}

func newConferenceCompatMeetingCommand() *cobra.Command {
	meetingCmd := newGroupCommand(&cobra.Command{
		Use:        "meeting",
		Short:      "会议管理",
		Deprecated: "预约日程请改用 dws calendar event create。",
		RunE:       groupRunE,
	})

	reserveCmd := &cobra.Command{
		Use:               "reserve",
		Aliases:           []string{"create"},
		Short:             "预约会议",
		Deprecated:        "预约日程请改用 dws calendar event create。",
		DisableAutoGenTag: true,
		RunE:              runConferenceCompatUnavailable,
	}
	reserveCmd.Flags().String("title", "", "会议标题")
	reserveCmd.Flags().String("start", "", "开始时间 ISO-8601 格式")
	reserveCmd.Flags().String("end", "", "结束时间 ISO-8601 格式")

	meetingCmd.AddCommand(reserveCmd)
	return meetingCmd
}

func conferenceMCPInterface(tool string) *contract.InterfaceSpec {
	return &contract.InterfaceSpec{
		Mode:         contract.InterfaceModeMCP,
		Availability: contract.InterfaceAvailable,
		Ref:          &contract.InterfaceRefSpec{ProductID: conferenceServerID, RPCName: tool},
	}
}

func conferenceDryRunResult(tool string, args map[string]any) output.CommandResult {
	return output.Success(map[string]any{
		"tool":      tool,
		"arguments": args,
		"executed":  false,
	}, output.WithDryRun())
}

func conferenceCallToolText(cmd *cobra.Command, tool string, args map[string]any) (string, error) {
	caller := GetCaller()
	if caller == nil {
		return "", apperrors.NewInternal("MCP caller is not initialized")
	}
	result, err := caller.CallTool(cmd.Context(), conferenceServerID, tool, args)
	if err != nil {
		var classified *apperrors.Error
		if errors.As(err, &classified) && (classified.Category != apperrors.CategoryAPI || (classified.ExecutionStarted != nil && !*classified.ExecutionStarted)) {
			return "", err
		}
		return "", WrapErrorWithOperation(err, tool)
	}
	if result == nil {
		return "", nil
	}
	for _, block := range result.Content {
		if block.Type == "text" {
			return block.Text, nil
		}
	}
	return "", nil
}

func conferenceIsDryRun(cmd *cobra.Command) bool {
	if corecmd.BoolFlag(cmd, "dry-run") {
		return true
	}
	caller := GetCaller()
	return caller != nil && caller.DryRun()
}
