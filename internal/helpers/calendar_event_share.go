// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package helpers

import (
	"encoding/json"
	"errors"

	"github.com/spf13/cobra"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd/contract"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
)

const calendarEventShareTool = "send_calendar_event_card"

func newCalendarEventShareCommand() *cobra.Command {
	const preview = "dws calendar event share --id <EVENT_ID> --open-conversation-id <OPEN_CONVERSATION_ID> --dry-run"
	return NewLeafCommand(LeafSpec{
		Use:   "share",
		Short: "向单聊或群聊发送本人主日历本中的日程卡片",
		Long: `仅支持分享本人主日历本中有分享权限的日程。发送卡片可能将日程设为开放状态。
使用 dws calendar event list 获取日程 ID。目标必须是单聊或群聊的 openConversationId，不能填写姓名、用户 ID 或群名。
先用 --dry-run 预览，确认日程、目标会话和开放影响后再用 --yes 执行。
success=true 表示分享流程正常结束，不保证卡片送达。结果不确定时先核对会话，避免重复发送。
仅获取分享文案或入会信息请用 dws calendar event share-info。`,
		Example:       "  " + preview,
		Server:        "calendar",
		Tool:          calendarEventShareTool,
		OutputRollout: output.RolloutUnifiedActive,
		Flags: []LeafFlag{
			{Name: "id", Usage: "日程 ID (必填)", Required: true, MarkRequired: true, Trim: true, Bind: "eventId"},
			{Name: "open-conversation-id", Usage: "接收卡片的单聊或群聊 openConversationId (必填)", Required: true, MarkRequired: true, Trim: true, Bind: "openConversationId"},
			{Name: "calendar-id", Usage: "仅支持本人主日历本 primary", Default: "primary", Enum: []string{"primary"}, Trim: true, Bind: "calendarId"},
		},
		PostMount: func(cmd *cobra.Command) { cmd.Args = cobra.NoArgs },
		Safety:    contract.SafetySpec{Effect: "write", Risk: "medium", Confirmation: "user_required", Idempotency: "non_idempotent"},
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID: "calendar", Name: calendarEventShareTool, CanonicalPath: "calendar." + calendarEventShareTool,
				CLIPath: "calendar event share", PrimaryCLIPath: "calendar event share",
			},
			Description: "向指定单聊或群聊发送本人主日历本中的日程卡片，可能将日程设为开放状态",
			DryRun:      &contract.DryRunSpec{PreviewKind: contract.DryRunPreviewRequest, RemoteReads: false},
			Interface: &contract.InterfaceSpec{
				Mode: "mcp", Availability: "available",
				Ref: &contract.InterfaceRefSpec{ProductID: "calendar", RPCName: calendarEventShareTool},
			},
			Parameters: []contract.ParamDecl{
				{Name: "id", Property: "eventId", InterfaceType: "string", Required: boolPtr(true)},
				{Name: "open-conversation-id", Property: "openConversationId", InterfaceType: "string", Required: boolPtr(true)},
				{Name: "calendar-id", Property: "calendarId", InterfaceType: "string", Required: boolPtr(false)},
			},
			Selection: contract.SelectionSpec{
				AgentSummary: "向已确认的钉钉会话发送本人主日历本中的日程卡片，可能开放日程。请勿自动重试。",
				UseWhen:      []string{"用户明确要求发送日程卡片，已确认日程和目标会话的 openConversationId"},
				AvoidWhen:    []string{"只获取分享文案或入会信息用 dws calendar event share-info", "邀请参会人用 dws calendar attendee add"},
				Examples:     []string{preview},
			},
			Result: &contract.ResultSpec{
				Outcomes: []contract.ResultOutcome{contract.ResultOutcomeSuccess, contract.ResultOutcomeFailure},
				DataSchema: json.RawMessage(`{
					"type":"object",
					"properties":{"success":{"type":"boolean","description":"分享流程是否正常结束，不保证卡片送达"}},
					"required":["success"]
				}`),
			},
		},
		ResultCall: callCalendarEventShareResult,
	})
}

func callCalendarEventShareResult(cmd *cobra.Command, tool string, args map[string]any) (output.CommandResult, error) {
	if corecmd.BoolFlag(cmd, "dry-run") || deps.Caller.DryRun() {
		return output.Success(map[string]any{"tool": tool, "arguments": args, "executed": false}, output.WithDryRun()), nil
	}
	result, err := deps.Caller.CallTool(cmd.Context(), "calendar", tool, args)
	if writeSubmissionUncertain(err) || (err == nil && result == nil) {
		return calendarEventShareUnknown(), nil
	}
	text, err := parseMCPToolTextResult("calendar", tool, result, err)
	if err != nil {
		var upstream *CLIError
		var body map[string]any
		if errors.As(err, &upstream) && upstream.Code == CodeMCPToolError &&
			json.Unmarshal([]byte(upstream.Message), &body) == nil && isBusinessError(body) {
			return output.Failure(&output.ErrorInfo{
				Type: "api", Subtype: "business_error", UpstreamCode: businessErrorCode(body),
				Message: businessErrorDisplayMessage(body, "日程分享失败"),
				Hint:    "请核对日程分享权限和目标会话。",
			}), nil
		}
		return nil, err
	}
	// shareEvent returns a void business result. Only an explicit success
	// acknowledges the operation, and it does not constitute a delivery receipt.
	var reply struct {
		Success bool `json:"success"`
	}
	if json.Unmarshal([]byte(text), &reply) != nil || !reply.Success {
		return calendarEventShareUnknown(), nil
	}
	return output.Success(reply), nil
}

func calendarEventShareUnknown() output.CommandResult {
	return output.Failure(&output.ErrorInfo{
		Type: "api", Subtype: "submission_unknown", Message: "无法确认日程分享结果",
		Hint: "请先核对目标会话，不要自动重试，以免重复发送卡片。",
	})
}
