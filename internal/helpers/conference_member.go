// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package helpers

import (
	"encoding/json"

	"github.com/spf13/cobra"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/conference"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd/contract"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
)

const conferenceMemberListTool = "list_meeting_members"

func newConferenceMemberCommand() *cobra.Command {
	memberCmd := newGroupCommand(&cobra.Command{
		Use:   "member",
		Short: "会议参会人管理",
		Long:  "视频会议参会人相关能力，支持查询六个月内进行中及已结束会议的去重参会人名单。",
		RunE:  groupRunE,
	})
	memberCmd.AddCommand(
		newConferenceMemberListCommand(),
		newConferenceCompatMemberInviteCommand(),
	)
	return memberCmd
}

func newConferenceCompatMemberInviteCommand() *cobra.Command {
	inviteCmd := &cobra.Command{
		Use:               "invite",
		Short:             "邀请参会人入会",
		Deprecated:        "邀请入会请在钉钉客户端操作。",
		DisableAutoGenTag: true,
		RunE:              runConferenceCompatUnavailable,
	}
	inviteCmd.Flags().String("conference-id", "", "会议 ID")
	inviteCmd.Flags().String("meeting-id", "", "会议 ID 别名")
	inviteCmd.Flags().String("nicks", "", "被邀请人昵称，逗号分隔")
	inviteCmd.Flags().String("nick", "", "被邀请人昵称别名")
	inviteCmd.Flags().String("nicknames", "", "被邀请人昵称别名")
	inviteCmd.Flags().String("open-dingtalk-ids", "", "被邀请人 openDingTalkId，逗号分隔")
	inviteCmd.Flags().String("ids", "", "openDingTalkId 别名")
	_ = inviteCmd.Flags().MarkHidden("meeting-id")
	_ = inviteCmd.Flags().MarkHidden("nick")
	_ = inviteCmd.Flags().MarkHidden("nicknames")
	_ = inviteCmd.Flags().MarkHidden("ids")
	return inviteCmd
}

var conferenceMemberListResultSpec = &contract.ResultSpec{
	Outcomes: []contract.ResultOutcome{contract.ResultOutcomeSuccess, contract.ResultOutcomeFailure},
	DataSchema: json.RawMessage(`{
		"type": "object",
		"description": "会议实际入会参会人分页结果，同一人多端入会或掉线重入已按用户去重",
		"properties": {
			"conferenceId": {"type": "string", "description": "会议实例 ID"},
			"roomCode": {"type": "string", "description": "会议号"},
			"meetingStatus": {"type": "string", "description": "会议状态：ONGOING（进行中）或 ENDED（已结束）"},
			"totalCount": {"type": "integer", "description": "去重后的实际入会钉钉账号总参会人数"},
			"hasMore": {"type": "boolean", "description": "是否还有下一页"},
			"nextToken": {"type": "string", "description": "下一页游标，翻页时通过 --next-token 原样传入"},
			"members": {
				"type": "array",
				"description": "当前页去重后的实际入会参会人列表",
				"items": {
					"type": "object",
					"properties": {
						"openDingTalkId": {"type": "string", "description": "面向当前登录操作人的参会人 openDingTalkId"},
						"nickname": {"type": "string", "description": "参会人会中昵称"}
					}
				}
			}
		}
	}`),
}

func newConferenceMemberListCommand() *cobra.Command {
	const (
		exampleRoomCode = "dws conference member list --room-code 123456789 --format json"
		examplePaged    = "dws conference member list --room-code 123456789 --max-results 50 --format json"
		exampleNext     = "dws conference member list --next-token NEXT_TOKEN --format json"
	)

	var req conference.ListMembersRequest
	return NewLeafCommand(LeafSpec{
		Use:   "list",
		Short: "查询会议参会人名单（支持六个月内会议）",
		Long: `按会议号（--room-code）、会议实例 ID（--conference-id）或翻页游标（--next-token）查询视频会议参会人名单。
支持查询六个月内进行中（ONGOING）和已结束的历史会议（ENDED），返回实际入过会的钉钉账号参会人名单，对同一人多端入会或会中掉线重入自动去重。
仅返回参会人的 openDingTalkId 与 nickname，不返回 userId/uid 等敏感标识。
当前登录用户身份由服务端按登录态自动注入（会议创建人及实际入过会且未被踢出的参会人有权限查询），不接受操作人 uid 参数。
翻页时原样回传上一页返回的 meta.pagination.next_token，并以 meta.pagination.endpoint_exhausted 判断是否拉取完。`,
		Example:       "  " + exampleRoomCode + "\n  " + examplePaged + "\n  " + exampleNext,
		OutputRollout: output.RolloutUnifiedActive,
		Server:        conferenceServerID,
		Tool:          conferenceMemberListTool,
		Safety: contract.SafetySpec{
			Effect:       "read",
			Risk:         "low",
			Confirmation: "not_required",
			Idempotency:  "idempotent",
		},
		Flags: []LeafFlag{
			{Name: "room-code", Bind: "roomCode", Trim: true, OmitEmpty: true, Usage: "会议号（自动忽略空格与连字符；与 --conference-id、--next-token 至少提供其一）"},
			{Name: "conference-id", Bind: "conferenceId", Trim: true, OmitEmpty: true, Usage: "会议实例 ID（可选，可与会议事件的 room_id 串接；与 --room-code、--next-token 至少提供其一）"},
			{Name: "next-token", Bind: "nextToken", Trim: true, OmitEmpty: true, Usage: "分页游标，翻页时原样回传上一页返回的 meta.pagination.next_token"},
			{Name: "max-results", Bind: "maxResults", Kind: corecmd.KindInt, Usage: "每页返回条数，范围 1~100，默认 50"},
		},
		Constraints: []LeafConstraint{
			{Kind: LeafAtLeastOne, Flags: []string{"room-code", "conference-id", "next-token"}},
		},
		Validate: func(cmd *cobra.Command, _ []string) error {
			req = conference.ListMembersRequest{}
			maxResults, _ := cmd.Flags().GetInt("max-results")
			parsed, err := conference.NewListMembersRequest(
				MustGetStringFlag(cmd, "room-code"),
				MustGetStringFlag(cmd, "conference-id"),
				MustGetStringFlag(cmd, "next-token"),
				maxResults,
				cmd.Flags().Changed("max-results"),
			)
			if err != nil {
				return apperrors.NewValidation(err.Error())
			}
			req = parsed
			return nil
		},
		ResultCall: func(cmd *cobra.Command, tool string, _ map[string]any) (output.CommandResult, error) {
			return conferenceMemberListCall(cmd, tool, req.Arguments())
		},
		PostMount: func(cmd *cobra.Command) { cmd.Args = cobra.NoArgs },
		Contract: LeafContract{
			DryRun: &contract.DryRunSpec{PreviewKind: contract.DryRunPreviewRequest, RemoteReads: false},
			Identity: contract.ToolIdentitySpec{
				ProductID:      conferenceServerID,
				Name:           conferenceMemberListTool,
				Group:          "member",
				CanonicalPath:  "conference." + conferenceMemberListTool,
				CLIPath:        "conference member list",
				PrimaryCLIPath: "conference member list",
			},
			Description: "按会议号或会议实例 ID 分页查询六个月内进行中或已结束视频会议的去重参会人名单",
			Interface:   conferenceMCPInterface(conferenceMemberListTool),
			Pagination:  &contract.PaginationSpec{Kind: contract.PaginationKindCursor, CursorParameter: "next-token"},
			Result:      conferenceMemberListResultSpec,
			Parameters: []contract.ParamDecl{
				{Name: "room-code", Property: "roomCode", InterfaceType: "string"},
				{Name: "conference-id", Property: "conferenceId", InterfaceType: "string"},
				{Name: "next-token", Property: "nextToken", InterfaceType: "string"},
				{Name: "max-results", Property: "maxResults", InterfaceType: "integer"},
			},
			Selection: contract.SelectionSpec{
				AgentSummary: "按会议号或会议实例 ID 查询六个月内视频会议（进行中或已结束）的去重参会人名单，仅返回 openDingTalkId 与 nickname",
				UseWhen: []string{
					"用户给出会议号（roomCode）或会议实例 ID（conferenceId），要查看六个月内进行中或已结束会议的参会人名单时",
					"需要继续分页拉取会议参会人列表（持有上一页 next_token）时",
				},
				AvoidWhen: []string{
					"查询日历日程上的受邀人列表用 dws calendar +attendee-list",
					"读取会议纪要、发言人总结或逐字稿用 dws minutes",
					"实时监听新参会人入会事件用 dws event consume user_meeting_member_joined",
				},
				Examples: []string{exampleRoomCode, exampleNext},
			},
		},
	})
}

func conferenceMemberListCall(cmd *cobra.Command, tool string, args map[string]any) (output.CommandResult, error) {
	if conferenceIsDryRun(cmd) {
		return conferenceDryRunResult(tool, args), nil
	}
	text, err := conferenceCallToolText(cmd, tool, args)
	if err != nil {
		return nil, err
	}
	receipt, err := conference.ParseMemberPageReceipt(text)
	if err != nil {
		return output.Failure(&output.ErrorInfo{
			Type:    "api",
			Subtype: "invalid_response",
			Message: err.Error(),
		}), nil
	}
	if receipt.Failed {
		message := receipt.Message
		if message == "" {
			message = "会议参会人查询接口返回失败"
		}
		return output.Failure(&output.ErrorInfo{
			Type:         "api",
			Subtype:      "upstream_failure",
			Message:      message,
			UpstreamCode: receipt.Code,
			Hint:         "请核实会议号/会议 ID 是否存在，以及当前登录账号是否为该场会议的创建人或实际入过会且未被踢出的参会人。",
		}), nil
	}
	meta := &output.Meta{
		Pagination: &output.Pagination{
			EndpointExhausted: receipt.EndpointExhausted,
			NextToken:         receipt.NextToken,
		},
	}
	if receipt.HasMemberCount {
		meta.Count = output.NewCount(receipt.MemberCount)
	}
	return output.Success(receipt.Data, output.WithMeta(meta)), nil
}
