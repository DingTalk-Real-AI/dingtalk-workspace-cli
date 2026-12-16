// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package app

import (
	"fmt"
	"strings"
	"unicode"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd/contract"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
	"github.com/spf13/cobra"
)

const contextItemFailuresRetryTool = "context_item_failures_retry"

func newContextItemRetryCommand(runtime *contextRuntime) *cobra.Command {
	return newContextLeaf(corecmd.Spec{
		Use: "retry", Short: "批量重试知识空间当前可重试的失败条目",
		Long: "对指定的本人知识空间提交失败条目批量重试，不接收单个来源或条目参数。" +
			"身份由平台注入；ACCEPTED/IN_PROGRESS 仅表示异步受理，使用回执中的 next_command 核对后续进度。" +
			"幂等键可自动生成并返回；结果未知时复用返回的 --idempotency-key，不同操作使用不同键。",
		Example:       "  dws ec retry --target space-failures --context-set <空间ID>",
		OutputRollout: output.RolloutUnifiedActive,
		Flags: []corecmd.FlagSpec{
			{Name: "target", Usage: "重试范围：space-failures (必填)", Required: true, MarkRequired: true, Trim: true, Enum: []string{"space-failures"}},
			{Name: "context-set", Usage: "目标知识空间 ID (必填)", Required: true, MarkRequired: true, Trim: true, Bind: "contextSetId"},
			{Name: "idempotency-key", Usage: "稳定操作键，1～256 字节；省略时生成，结果未知时复用返回的键", Trim: true, Bind: "idempotencyKey"},
		},
		Safety: contract.SafetySpec{Effect: "write", Risk: "medium", Confirmation: "user_required", Idempotency: "unknown"},
		Contract: corecmd.ContractDecl{
			Identity:    contract.ToolIdentitySpec{ProductID: "ec", Name: "item_retry", CanonicalPath: "ec.item_retry", CLIPath: "ec retry", PrimaryCLIPath: "ec retry"},
			Description: "对指定知识空间当前可重试的失败条目提交批量重试，受理不代表全部完成",
			Interface:   contextCompositeInterface("以单空间 Header 调用 10780 context_item_failures_retry；仅传 contextSetId 和 idempotencyKey，身份由平台注入"),
			DryRun:      &contract.DryRunSpec{PreviewKind: contract.DryRunPreviewRequest},
			Parameters: []contract.ParamDecl{
				{Name: "target", Description: "本地选择空间级失败重试，不作为 MCP 请求字段"},
				{Name: "context-set", Property: "contextSetId", InterfaceType: "string", Required: contextBoolPtr(true)},
				{Name: "idempotency-key", Property: "idempotencyKey", InterfaceType: "string", Description: "省略时生成；服务端请求始终携带稳定操作键"},
			},
			Selection: contract.SelectionSpec{
				AgentSummary: "对本人知识空间当前失败条目提交批量重试",
				UseWhen:      []string{"用户明确要求对指定空间失败知识一键重学时"},
				AvoidWhen:    []string{"仅需查看失败或学习进度时用 ec item status；本命令不重试健康条目或单个来源"},
				Examples:     []string{"dws ec retry --target space-failures --context-set <空间ID>"},
			},
			Result: contextResultSpec([]contract.ResultOutcome{contract.ResultOutcomeSuccess, contract.ResultOutcomePending, contract.ResultOutcomeFailure}, map[string]any{
				"contextSetId":   map[string]any{"type": "string", "description": "目标知识空间 ID"},
				"target":         map[string]any{"type": "string", "description": "重试范围，固定为 space-failures"},
				"idempotencyKey": map[string]any{"type": "string", "description": "本次操作键，未知结果重试时复用"},
				"tool":           map[string]any{"type": "string", "description": "调用的已发布 MCP 工具"},
				"executed":       map[string]any{"type": "boolean", "description": "是否已发起业务调用；dry-run 为 false"},
				"status":         map[string]any{"type": "string", "description": "受理结果 ACCEPTED、IN_PROGRESS 或 NOTHING_TO_RETRY；不代表重学完成"},
				"result":         map[string]any{"type": "object", "description": "原始受理回执，保留未知估计值和未支持来源计数；无可自动重试项不等于全部健康", "additionalProperties": true},
			}, "contextSetId", "target", "idempotencyKey", "tool", "executed"),
		},
		Validate: func(cmd *cobra.Command, positional []string) error {
			if len(positional) != 0 {
				return apperrors.NewValidation("空间失败重试不接受位置参数")
			}
			id, _ := cmd.Flags().GetString("context-set")
			if err := contextSourceSetID(strings.TrimSpace(id)); err != nil {
				return err
			}
			key, _ := cmd.Flags().GetString("idempotency-key")
			key = strings.TrimSpace(key)
			if cmd.Flags().Changed("idempotency-key") && (key == "" || len(key) > 256 || strings.IndexFunc(key, unicode.IsControl) >= 0) {
				return apperrors.NewValidation("--idempotency-key 需为 1～256 字节且不含控制字符", apperrors.WithReason("context_invalid_idempotency_key"))
			}
			return nil
		},
		ResultInvoke: func(c *corecmd.Ctx, args map[string]any) (output.CommandResult, error) {
			id, _ := args["contextSetId"].(string)
			key, _ := args["idempotencyKey"].(string)
			if key == "" {
				generated, err := runtime.requestKey()
				if err != nil {
					return nil, fmt.Errorf("生成重试幂等键: %w", err)
				}
				key = "dws-context-retry-" + generated
			}
			data := map[string]any{"contextSetId": id, "target": "space-failures", "idempotencyKey": key, "tool": contextItemFailuresRetryTool, "executed": false}
			if runtime.dryRun() {
				return output.Success(data, output.WithDryRun()), nil
			}
			ctx := c.Command().Context()
			session, err := runtime.session(ctx, contextSourceMCPID, []string{id})
			if err != nil {
				return nil, err
			}
			payload, err := session.callIdempotent(ctx, contextItemFailuresRetryTool, map[string]any{"contextSetId": id, "idempotencyKey": key})
			if err != nil {
				return nil, fmt.Errorf("重试空间失败条目（idempotencyKey=%s）: %w", key, err)
			}
			if stringMapValue(payload, "contextSetId") != id {
				return nil, apperrors.NewAPI("重试回执空间不匹配（idempotencyKey="+key+"）", apperrors.WithReason("context_output_contract_missing"))
			}
			status := stringMapValue(payload, "outcome")
			data["executed"], data["status"], data["result"] = true, status, payload
			switch status {
			case "ACCEPTED", "IN_PROGRESS":
				return output.Pending(data, &output.OperationInfo{ID: id, State: status, NextCommand: contextStatusNextCommand(id, nil)}), nil
			case "NOTHING_TO_RETRY":
				return output.Success(data), nil
			default:
				return nil, apperrors.NewAPI("重试回执缺少已知受理状态（idempotencyKey="+key+"）", apperrors.WithReason("context_output_contract_missing"))
			}
		},
	})
}
