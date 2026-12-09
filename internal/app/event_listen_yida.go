// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.

package app

import (
	"os"
	"strings"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd/contract"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/event/personal"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/helpers"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
	"github.com/spf13/cobra"
)

func newEventListenYidaCommand(globalFlags ...*GlobalFlags) *cobra.Command {
	var opts personalConsumeOptions
	cmd := &cobra.Command{
		Use:   "+listen-yida",
		Short: "一键监听当前用户的宜搭审批与表单个人事件",
		Long: "使用当前钉钉用户身份订阅 CLI 内置的全部宜搭审批和表单个人事件（10 类），默认以扁平 NDJSON 输出。" +
			"每类事件建立独立订阅，本地消费者注册后 stderr 输出 [event] ready。" +
			"--dry-run 将订阅计划写入 stderr。" +
			"启动失败或监听结束时会尝试按已取得的 ID 退订，失败的 ID 可用于重试。" +
			"按事件码选择子集用 event consume，查看字段用 event schema。",
		Example: `  dws event +listen-yida --duration 10m
  dws event +listen-yida --dry-run`,
		Args:              cobra.NoArgs,
		DisableAutoGenTag: true,
		RunE: func(c *cobra.Command, _ []string) error {
			definitions := personal.Catalog("yida", true, false)
			consumeOpts := opts
			consumeOpts.EventKeys = make([]string, 0, len(definitions))
			for _, definition := range definitions {
				consumeOpts.EventKeys = append(consumeOpts.EventKeys, definition.EventKey)
			}
			consumeOpts.ExplicitToken = eventExplicitToken(globalFlags)
			consumeOpts.ClientIDOverride = eventExplicitClientID(globalFlags)
			return eventRunPersonalConsume(c, consumeOpts)
		},
	}

	f := cmd.Flags()
	f.StringVarP(&opts.Common.FormatRaw, "format", "f", "ndjson", "输出格式 (ndjson/json/pretty/raw/compact)，默认 ndjson")
	f.BoolVar(&opts.Flatten, "flatten", true, "将事件投影为稳定的顶层业务字段；用 --flatten=false 查看传输信封")
	f.StringVar(&opts.Common.OutputDir, "output-dir", "", "每条事件写入指定目录；与 stdout 互斥")
	f.StringArrayVar(&opts.Common.RoutesRaw, "route", nil, "按正则匹配事件类型并写入目录：'<regex>=dir:<path>'，可重复")
	f.IntVar(&opts.Common.MaxEvents, "max-events", 0, "所有订阅累计收到 N 条后退出 (0 = 不限)")
	f.DurationVar(&opts.Common.Duration, "duration", 0, "监听时长上限 (Go duration，如 30s/5m；0 = 不限)")
	f.BoolVar(&opts.Common.Quiet, "quiet", false, "抑制 stderr 状态信息")
	f.BoolVar(&opts.Common.DryRun, "dry-run", false, "使用当前身份预览订阅计划，不创建订阅或连接 bus")
	f.StringVar(&opts.Name, "name", "", "个人事件订阅名称")
	f.DurationVar(&opts.TTL, "ttl", 0, "个人订阅有效期 (Go duration，如 24h；0 表示不过期)")
	f.StringVar(&opts.ControlBaseURL, "personal-event-base-url", "", "个人事件控制面 base URL")
	f.StringVar(&opts.StreamTicketMode, "stream-ticket-mode", strings.TrimSpace(os.Getenv("DWS_STREAM_TICKET_MODE")), "个人 Stream 建联模式")
	f.StringVar(&opts.StreamTicketURL, "stream-ticket-url", strings.TrimSpace(os.Getenv("DWS_STREAM_TICKET_URL")), "个人 Stream 取票 URL")
	f.StringVar(&opts.StreamSourceID, "stream-source-id", strings.TrimSpace(os.Getenv("DWS_STREAM_SOURCE_ID")), "个人 Stream sourceId")
	hideEventInternalFlags(cmd, "personal-event-base-url", "stream-ticket-mode", "stream-ticket-url", "stream-source-id")

	helpers.DeclareLeafMetadata(cmd, helpers.LeafSpec{
		// AGENTS.md treats continuous streams as command-specific protocols.
		// Keep events on stdout and the preview and diagnostics on stderr.
		OutputRollout: output.RolloutLegacyOnly,
		Safety: contract.SafetySpec{
			Effect: "write", Risk: "medium", Confirmation: "not_required", Idempotency: "non_idempotent",
		},
		Contract: helpers.LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "event",
				Name:           "listen_yida",
				CanonicalPath:  "event.listen_yida",
				CLIPath:        "event +listen-yida",
				PrimaryCLIPath: "event +listen-yida",
			},
			Description: "一键订阅并监听当前用户的 10 类宜搭审批和表单个人事件，默认输出扁平 NDJSON。",
			Interface: &contract.InterfaceSpec{
				Mode: "composite", Availability: "available",
				Reason: "Selects every enabled official YiDA personal event and reuses multi-event subscription, Stream consumption, rollback and cleanup.",
			},
			Selection: contract.SelectionSpec{
				AgentSummary: "监听当前用户的全部宜搭审批和表单个人事件。默认 stdout 逐条输出扁平 NDJSON，ready 和 --dry-run 计划写入 stderr。",
				UseWhen:      []string{"需要同时监听宜搭审批任务、审批单以及普通表单记录的未来事件"},
				AvoidWhen:    []string{"只订阅部分事件码用 event consume；只看目录或字段用 event list / event schema"},
				Examples:     []string{"dws event +listen-yida --duration 10m", "dws event +listen-yida --dry-run"},
			},
			Parameters: []contract.ParamDecl{
				{Name: "dry-run", Property: "dryRun"},
				{Name: "duration", Property: "duration"},
				{Name: "flatten", Property: "flatten"},
				{Name: "max-events", Property: "maxEvents"},
				{Name: "name", Property: "name"},
				{Name: "output-dir", Property: "outputDir"},
				{Name: "quiet", Property: "quiet"},
				{Name: "route", Property: "route"},
				{Name: "ttl", Property: "ttl"},
			},
		},
	})
	return cmd
}
