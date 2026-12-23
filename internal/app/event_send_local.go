// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.

package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/apiclient"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd/contract"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/event/personal"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/helpers"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
	"github.com/google/uuid"
	"github.com/spf13/cobra"
)

func newEventSendLocalCommand(globalFlags ...*GlobalFlags) *cobra.Command {
	flags := &GlobalFlags{Timeout: 30}
	if len(globalFlags) > 0 && globalFlags[0] != nil {
		flags = globalFlags[0]
	}
	const example = `dws event send-local --type disk_alert --type-description '磁盘使用率达到阈值' --message '根分区使用率已达 95%' --dry-run`
	const taskExample = `dws event send-local --type task_completed --type-description '本地任务完成' --message '构建任务执行成功' --dry-run`
	return helpers.NewLeafCommand(helpers.LeafSpec{
		Use: "send-local", Short: "使用当前登录身份给自己发送本地事件",
		Long:    "将本地脚本或程序产生的自定义事件（如任务完成、状态变化、监控告警）以 user_local_event 上报到服务端，按订阅投递给当前用户。先运行 dws event consume user_local_event 监听。\n重试请沿用原 --event-id 和原内容。ACCEPTED 和 DUPLICATE 表示已接纳，送达需核对订阅端。\n--dry-run 仅预览，不读取凭证、文件或标准输入。",
		Example: "  " + example + "\n  " + taskExample, OutputRollout: output.RolloutUnifiedActive,
		Flags: []helpers.LeafFlag{
			{Name: "type", Bind: "type", Usage: "业务类型，例如 task_completed、disk_alert", Required: true, MarkRequired: true, Trim: true},
			{Name: "type-description", Bind: "typeDescription", Usage: "该类事件的含义和触发条件", Required: true, MarkRequired: true, Trim: true},
			{Name: "message", Bind: "message", Usage: "本次事件的具体描述", Required: true, MarkRequired: true, Trim: true},
			{Name: "data", Bind: "data", Usage: "可选 JSON 对象，支持 @file 和 - 读取标准输入", Trim: true, OmitEmpty: true},
			{Name: "event-id", Bind: "eventId", Usage: "请求 ID，最长 64 字符，默认自动生成", Trim: true, OmitEmpty: true},
			{Name: "occurred-at", Bind: "occurredAt", Usage: "带时区的 ISO 8601 时间", Trim: true, OmitEmpty: true},
		},
		Safety: contract.SafetySpec{Effect: "write", Risk: "medium", Confirmation: "not_required", Idempotency: "non_idempotent"},
		Contract: helpers.LeafContract{
			Identity:    contract.ToolIdentitySpec{ProductID: "event", Name: "send-local", CanonicalPath: "event.send-local", CLIPath: "event send-local", PrimaryCLIPath: "event send-local"},
			Description: "使用当前用户身份向服务端上报个人本地事件",
			Interface:   &contract.InterfaceSpec{Mode: contract.InterfaceModeComposite, Availability: contract.InterfaceAvailable, Reason: "Resolve the current user and submit one POST /dws/event/send request."},
			Selection:   contract.SelectionSpec{AgentSummary: "发送本地脚本或程序产生的自定义事件给当前用户", UseWhen: []string{"上报本地任务完成、状态变化、监控告警等自定义事件"}, AvoidWhen: []string{"企业应用事件用 event send"}, Examples: []string{example, taskExample}},
			Parameters:  []contract.ParamDecl{{Name: "type", Property: "type"}, {Name: "type-description", Property: "typeDescription"}, {Name: "message", Property: "message"}, {Name: "data", Property: "data"}, {Name: "event-id", Property: "eventId"}, {Name: "occurred-at", Property: "occurredAt"}},
			Result: &contract.ResultSpec{Outcomes: []contract.ResultOutcome{contract.ResultOutcomeSuccess, contract.ResultOutcomeFailure},
				DataSchema: json.RawMessage(`{"oneOf":[
                    {"type":"object","description":"本地事件回执","properties":{
                        "eventId":{"type":"string","description":"重试用的原请求 ID"},
                        "bizId":{"type":"string","description":"服务端生成的唯一业务 ID"},
                        "status":{"type":"string","enum":["ACCEPTED","DUPLICATE"],"description":"接纳状态"}
                    },"required":["eventId","bizId","status"],"additionalProperties":false},
                    {"type":"object","description":"本地事件请求预览","properties":{
                        "method":{"type":"string","description":"HTTP 方法"},
                        "url":{"type":"string","description":"发送地址"},
                        "identity":{"type":"string","description":"用户身份"},
                        "request":{"type":"object","description":"请求内容","additionalProperties":true},
                        "dataSource":{"type":"string","description":"延迟读取的文件或标准输入"}
                    },"required":["method","url","identity","request"],"additionalProperties":false}
                ]}`)},
			DryRun: &contract.DryRunSpec{PreviewKind: "request"},
		},
		ResultCall: func(cmd *cobra.Command, _ string, args map[string]any) (output.CommandResult, error) {
			return runEventSendLocal(cmd, flags, args)
		},
	})
}

func runEventSendLocal(cmd *cobra.Command, flags *GlobalFlags, args map[string]any) (output.CommandResult, error) {
	if flags.ClientID != "" || flags.ClientSecret != "" || flags.Token != "" {
		return nil, apperrors.NewValidation("send-local 仅使用当前登录身份，请通过 --profile 指定账号")
	}
	dir := defaultConfigDir()
	base := personalEventControlBaseURL("", dir)
	if base != "https://mcp.dingtalk.com/dws" && base != "https://pre-mcp.dingtalk.com/dws" {
		return nil, apperrors.NewValidation("本地事件只支持正式或预发环境")
	}
	id, _ := args["eventId"].(string)
	if id == "" {
		id = uuid.NewString()
	}
	if len([]rune(id)) > 64 {
		return nil, apperrors.NewValidation("--event-id 最长 64 字符")
	}
	occurred, _ := args["occurredAt"].(string)
	if occurred != "" {
		if at, err := time.Parse(time.RFC3339Nano, occurred); err != nil || at.UnixMilli() <= 0 {
			return nil, apperrors.NewValidation("--occurred-at 需要带时区的 ISO 8601 时间且晚于 Unix 纪元")
		}
	}
	body := map[string]any{}
	for _, k := range []string{"type", "typeDescription", "message"} {
		s, _ := args[k].(string)
		if strings.TrimSpace(s) == "" {
			return nil, apperrors.NewValidation(k + " 不能为空")
		}
		body[k] = s
	}
	req := personal.LocalRequest{EventKey: personal.EventLocal, EventID: id, OccurredAt: occurred, Payload: body}
	preview := map[string]any{"method": "POST", "url": base + "/event/send", "identity": "user", "request": req}
	if data, _ := args["data"].(string); data != "" {
		if flags.DryRun && apiclient.IsDeferredInput(data) {
			preview["dataSource"] = data
		} else {
			raw, err := readEventObject(data, cmd.InOrStdin(), "--data")
			if err != nil {
				return nil, err
			}
			body["data"] = raw
		}
	}
	if flags.DryRun {
		return output.Success(preview, output.WithDryRun()), nil
	}
	timeout := 30 * time.Second
	if flags.Timeout > 0 {
		timeout = time.Duration(flags.Timeout) * time.Second
	}
	ctx, cancel := context.WithTimeout(cmd.Context(), timeout)
	defer cancel()
	identity, err := eventResolvePersonal(ctx, dir, "")
	if err != nil {
		return nil, err
	}
	client := newPersonalEventControlClient(dir, base, identity)
	client.HTTPClient.CheckRedirect = runtimeTokenRedirectPolicy
	receipt, err := client.SendLocal(ctx, req)
	if err != nil {
		return nil, apperrors.NewAPI(fmt.Sprintf("本地事件发送失败 (eventId=%s): %v", id, err), apperrors.WithOperation("event.send-local"))
	}
	return output.Success(receipt), nil
}

// Keep duplicate keys visible to validation instead of decoding into a map first.
func localEventRule(raw string) (map[string]any, error) {
	if strings.TrimSpace(raw) == "" {
		return map[string]any{}, nil
	}
	invalid := errors.New(`user_local_event 的 --filter-json 仅支持 {} 或包含非空 type 字符串的对象，例如 {"type":"task_completed"}`)
	d := json.NewDecoder(strings.NewReader(raw))
	if t, err := d.Token(); err != nil || t != json.Delim('{') {
		return nil, invalid
	}
	rule := map[string]any{}
	if d.More() {
		k, err := d.Token()
		var value string
		if err != nil || k != "type" || d.Decode(&value) != nil || strings.TrimSpace(value) == "" || d.More() {
			return nil, invalid
		}
		rule["type"] = value
	}
	if t, err := d.Token(); err != nil || t != json.Delim('}') {
		return nil, invalid
	}
	if _, err := d.Token(); err != io.EOF {
		return nil, invalid
	}
	return rule, nil
}
