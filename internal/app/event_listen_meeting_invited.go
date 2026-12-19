// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package app

import (
	"os"
	"strings"
	"time"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd/contract"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/event/personal"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/helpers"
	"github.com/spf13/cobra"
)

type listenMeetingInvitedOptions struct {
	MaxEvents        int
	Duration         time.Duration
	DryRun           bool
	ControlBaseURL   string
	StreamTicketMode string
	StreamTicketURL  string
	StreamSourceID   string
}

func newEventListenMeetingInvitedCommand(globalFlags ...*GlobalFlags) *cobra.Command {
	var opts listenMeetingInvitedOptions
	cmd := &cobra.Command{
		Use:   "+listen-meeting-invited",
		Short: "监听发给当前用户的会议邀请",
		Long: "把“接收会议邀请”意图固定编译为 user_meeting_invited 并开启 --flatten，" +
			"复用 event consume 的订阅、ready marker、NDJSON、取消、回滚和清理生命周期。" +
			"输出 room_id 供 MeetingSDK 入会，按 biz_id 去重、按 event_time 排序；" +
			"sdk_token 是敏感入会凭证，默认输出，只把 stdout 安全管道传给入会进程。" +
			"本命令只处理会议邀请，不接收会议开始、参会人入会、会议结束或语音通话邀请。",
		Args:              cobra.NoArgs,
		DisableAutoGenTag: true,
		RunE: func(c *cobra.Command, _ []string) error {
			consumeOpts := personalConsumeOptions{
				EventKey:         personal.EventMeetingInvited,
				EventKeys:        []string{personal.EventMeetingInvited},
				Flatten:          true,
				ControlBaseURL:   opts.ControlBaseURL,
				StreamTicketMode: opts.StreamTicketMode,
				StreamTicketURL:  opts.StreamTicketURL,
				StreamSourceID:   opts.StreamSourceID,
				ExplicitToken:    eventExplicitToken(globalFlags),
				ClientIDOverride: eventExplicitClientID(globalFlags),
				Common: commonConsumeOptions{
					FormatRaw: "ndjson",
					MaxEvents: opts.MaxEvents,
					Duration:  opts.Duration,
					DryRun:    opts.DryRun,
				},
			}
			return eventRunPersonalConsume(c, consumeOpts)
		},
	}
	f := cmd.Flags()
	f.IntVar(&opts.MaxEvents, "max-events", 0, "收到 N 条邀请后退出 (0 = 不限)")
	f.DurationVar(&opts.Duration, "duration", 0, "运行时长上限 (Go duration，如 30s/5m；0 = 不限)")
	f.BoolVar(&opts.DryRun, "dry-run", false, "打印订阅计划，不创建订阅或连接 bus")
	f.StringVar(&opts.ControlBaseURL, "personal-event-base-url", "", "个人事件控制面 base URL；默认由 MCP base 派生 /dws")
	f.StringVar(&opts.StreamTicketMode, "stream-ticket-mode", strings.TrimSpace(os.Getenv("DWS_STREAM_TICKET_MODE")), "个人 Stream 建联模式；默认 normal")
	f.StringVar(&opts.StreamSourceID, "stream-source-id", strings.TrimSpace(os.Getenv("DWS_STREAM_SOURCE_ID")), "个人 Stream sourceId；开源版默认 open")
	f.StringVar(&opts.StreamTicketURL, "stream-ticket-url", strings.TrimSpace(os.Getenv("DWS_STREAM_TICKET_URL")), "个人 Stream 取票 URL")
	hideEventInternalFlags(cmd, "personal-event-base-url", "stream-ticket-mode", "stream-source-id", "stream-ticket-url")
	helpers.DeclareLeafMetadata(cmd, helpers.LeafSpec{
		Safety: contract.SafetySpec{
			Effect: "write", Risk: "medium",
			Confirmation: "not_required", Idempotency: "non_idempotent",
		},
		Contract: helpers.LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "event",
				Name:           "listen_meeting_invited",
				CanonicalPath:  "event.listen_meeting_invited",
				CLIPath:        "event +listen-meeting-invited",
				PrimaryCLIPath: "event +listen-meeting-invited",
			},
			Description: "监听发给当前用户的会议邀请（user_meeting_invited），固定开启 flatten 输出 room_id、invite_time 与 MeetingSDK 凭证，复用 event consume 的订阅与消费生命周期。",
			Interface: &contract.InterfaceSpec{
				Mode:         "composite",
				Availability: "available",
				Reason:       "Reviewed meeting invitation facade: it pins the public personal EventKey user_meeting_invited with rule type all and flatten output, then delegates to the existing subscription, bus, ready-marker, NDJSON, rollback, cancellation, and cleanup lifecycle.",
			},
			Selection: contract.SelectionSpec{
				AgentSummary: "接收发给当前用户的会议邀请，拿到 room_id 与 MeetingSDK 凭证后可直接入会",
				UseWhen: []string{
					"用户要求接收/监听会议邀请（如“帮我接收所有会议邀请”“有人拉我进会议就通知我”）时使用；无需目标参数，输出 room_id 供 MeetingSDK 入会，sdk_token 默认输出且敏感",
				},
				AvoidWhen: []string{
					"监听会议开始、参会人入会或会议结束用 event consume 对应 EventKey；语音通话邀请用 user_voip_call_receive_invite；查日程或预约会议用 calendar；主动发起或邀请他人入会不属于本命令",
				},
				Examples: []string{
					"dws event +listen-meeting-invited --max-events 1",
					"dws event +listen-meeting-invited --duration 10m",
				},
			},
			Parameters: []contract.ParamDecl{
				{Name: "dry-run", Property: "dryRun"},
				{Name: "duration", Property: "duration"},
				{Name: "max-events", Property: "maxEvents"},
			},
		},
	})
	return cmd
}
