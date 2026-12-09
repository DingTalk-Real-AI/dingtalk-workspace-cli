// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package app

import (
	"context"
	"crypto/rand"
	"fmt"
	"strings"
	"unicode"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd/contract"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
	"github.com/spf13/cobra"
)

const (
	contextSetMetadataTool         = "context_set_metadata_get"
	contextSetRefreshPolicyTool    = "context_set_refresh_policy"
	contextSourceChangeListTool    = "context_source_change_list"
	contextSourceChangeRefreshTool = "context_source_change_refresh"
)

func contextScopeFlag() corecmd.FlagSpec {
	return corecmd.FlagSpec{Name: "context-set", Usage: "目标知识空间 ID (必填)", Required: true, MarkRequired: true, Trim: true, Bind: "contextSetId"}
}

func contextScopeParam() contract.ParamDecl {
	return contract.ParamDecl{Name: "context-set", Property: "contextSetId", InterfaceType: "string", Required: contextBoolPtr(true)}
}

func contextValidateScope(cmd *cobra.Command, _ []string) error {
	id, _ := cmd.Flags().GetString("context-set")
	return contextSourceSetID(strings.TrimSpace(id))
}

func newContextSetGetCommand(runtime *contextRuntime) *cobra.Command {
	return newContextRuntimeGetCommand(runtime)
}

func contextRequireSCSpace(id string) error {
	if !contextIsDatasetID(strings.TrimSpace(id)) {
		return nil
	}
	return apperrors.NewValidation("当前 Dataset 空间不支持此操作，写请求未发送",
		apperrors.WithReason("context_dataset_operation_unavailable"),
		apperrors.WithHint("可通过 dws ec --help 查看当前提供的命令。"),
		apperrors.WithActions("dws ec --help"))
}

func contextCheckConfigReceipt(payload map[string]any, id string) error {
	_, valid := contextGeneration(payload["generation"])
	if stringMapValue(payload, "contextSetId") != id || !valid {
		return apperrors.NewAPI("空间配置回执缺少匹配的 contextSetId 或有效 generation", apperrors.WithReason("context_output_contract_missing"))
	}
	return nil
}

func newContextSetRefreshPolicyCommand(runtime *contextRuntime) *cobra.Command {
	return newContextLeaf(corecmd.Spec{
		Use: "update", Short: "设置 SC 知识空间刷新频率或事件推送", Hidden: true,
		Long:          "定时刷新必须同时提供 --enabled 和 --interval-minutes（60～43200 分钟）。省略类别更新默认策略；--platform 与 --source-type 成对选择类别。钉钉支持 IM、KNOWLEDGE_BASE、FLASH_NOTE、CALENDAR、MAIL、TODO、APPROVAL；飞书支持 IM、DOCUMENT、KNOWLEDGE_BASE、FLASH_NOTE、CALENDAR。事件推送仅支持 DINGTALK KNOWLEDGE_BASE，独立于定时刷新；显式 false 表示关闭。DWS 先读取当前 generation，再以稳定幂等键提交；配置保存不代表依赖就绪或学习完成。",
		Example:       "  dws ec task watch update --context-set <空间ID> --platform DINGTALK --source-type KNOWLEDGE_BASE --enabled=true --interval-minutes 60\n  dws ec task watch update --context-set <空间ID> --platform DINGTALK --source-type KNOWLEDGE_BASE --event-push-enabled=false",
		OutputRollout: output.RolloutUnifiedActive,
		Flags: []corecmd.FlagSpec{
			contextScopeFlag(),
			{Name: "platform", Usage: "刷新类别平台 DINGTALK 或 FEISHU；与 --source-type 成对", Enum: []string{"DINGTALK", "FEISHU"}, OmitEmpty: true, Bind: "platform"},
			{Name: "source-type", Usage: "刷新类别来源类型，见命令说明", Enum: []string{"IM", "KNOWLEDGE_BASE", "FLASH_NOTE", "CALENDAR", "MAIL", "TODO", "APPROVAL", "DOCUMENT"}, OmitEmpty: true, Bind: "sourceType"},
			{Name: "enabled", Usage: "定时刷新开关；显式 true 或 false；与 --interval-minutes 成对", Kind: corecmd.KindBool, Bind: "enabled"},
			{Name: "interval-minutes", Usage: "定时刷新间隔，60～43200 分钟；与 --enabled 成对", Kind: corecmd.KindInt, Bind: "intervalMinutes"},
			{Name: "event-push-enabled", Usage: "事件推送开关；仅钉钉知识库；省略保持原值", Kind: corecmd.KindBool, Bind: "eventPushEnabled"},
		},
		Validate: contextValidateRefreshPolicy,
		Constraints: []corecmd.Constraint{
			{Kind: corecmd.Custom, Flags: []string{"platform", "source-type"}, Description: "平台和来源类型成对指定支持的刷新类别；省略两者更新默认策略"},
			{Kind: corecmd.Custom, Flags: []string{"enabled", "interval-minutes", "event-push-enabled"}, Description: "定时开关与周期成对；至少设置定时或事件推送；事件推送仅钉钉知识库"},
		},
		Safety: contract.SafetySpec{Effect: "write", Risk: "medium", Confirmation: "user_required", Idempotency: "unknown"},
		Contract: corecmd.ContractDecl{
			Identity:    contract.ToolIdentitySpec{ProductID: "ec", Name: "set_refresh_policy", CanonicalPath: "ec.set_refresh_policy", CLIPath: "ec task watch update", PrimaryCLIPath: "ec task watch update"},
			Description: "设置默认或分类定时刷新策略，或钉钉知识库事件推送开关",
			Interface:   contextCompositeInterface("读取 10780 context_set_metadata_get 的当前代次后，以幂等键调用 context_set_refresh_policy"),
			Parameters: []contract.ParamDecl{contextScopeParam(),
				{Name: "platform", Property: "platform", InterfaceType: "string"},
				{Name: "source-type", Property: "sourceType", InterfaceType: "string"},
				{Name: "enabled", Property: "enabled", InterfaceType: "boolean"},
				{Name: "interval-minutes", Property: "intervalMinutes", InterfaceType: "integer"},
				{Name: "event-push-enabled", Property: "eventPushEnabled", InterfaceType: "boolean"},
			},
			Selection: contract.SelectionSpec{
				AgentSummary: "修改空间自动更新周期或钉钉知识库事件推送",
				UseWhen:      []string{"用户要求开启、暂停定时更新或调整刷新周期，以及切换钉钉知识库事件推送时"},
				AvoidWhen:    []string{"只看设置使用 ec stat；立即更新某个来源使用 ec source refresh"},
				Examples:     []string{"dws ec task watch update --context-set <空间ID> --enabled=true --interval-minutes 60", "dws ec task watch update --context-set <空间ID> --platform DINGTALK --source-type KNOWLEDGE_BASE --event-push-enabled=false"},
			},
			Result: contextResultSpec([]contract.ResultOutcome{contract.ResultOutcomeSuccess, contract.ResultOutcomeFailure}, map[string]any{
				"contextSetId":  map[string]any{"type": "string", "description": "目标空间 ID"},
				"generation":    map[string]any{"type": "integer", "description": "保存后的配置代次"},
				"refreshPolicy": map[string]any{"type": "object", "description": "空间默认策略；类别策略请重新读取 metadata.refreshPolicies", "additionalProperties": true},
			}, "contextSetId", "generation"),
		},
		ResultInvoke: func(c *corecmd.Ctx, args map[string]any) (output.CommandResult, error) {
			if runtime.dryRun() {
				return output.Success(map[string]any{"tool": contextSetRefreshPolicyTool, "executed": false}, output.WithDryRun()), nil
			}
			ctx := c.Command().Context()
			id := args["contextSetId"].(string)
			session, err := runtime.session(ctx, contextSourceMCPID, []string{id})
			if err != nil {
				return nil, err
			}
			metadata, err := session.call(ctx, contextSetMetadataTool, map[string]any{"contextSetId": id})
			if err != nil {
				return nil, err
			}
			if err := contextManagementIdentity(metadata, id); err != nil {
				return nil, err
			}
			if err := contextCheckConfigReceipt(metadata, id); err != nil {
				return nil, err
			}
			generation, _ := contextGeneration(metadata["generation"])
			args["expectedGeneration"] = generation
			args["idempotencyKey"] = "dws-context-policy-" + rand.Text()
			payload, err := session.callIdempotent(ctx, contextSetRefreshPolicyTool, args)
			if err != nil {
				return nil, err
			}
			if err := contextCheckConfigReceipt(payload, id); err != nil {
				return nil, err
			}
			return output.Success(payload), nil
		},
	})
}

func contextValidateRefreshPolicy(cmd *cobra.Command, args []string) error {
	if err := contextValidateScope(cmd, args); err != nil {
		return err
	}
	id, _ := cmd.Flags().GetString("context-set")
	if err := contextRequireSCSpace(id); err != nil {
		return err
	}
	platform, _ := cmd.Flags().GetString("platform")
	sourceType, _ := cmd.Flags().GetString("source-type")
	valid := platform == "" && sourceType == ""
	if platform == "DINGTALK" {
		valid = sourceType != "" && sourceType != "DOCUMENT"
	}
	if platform == "FEISHU" {
		valid = sourceType == "IM" || sourceType == "DOCUMENT" || sourceType == "KNOWLEDGE_BASE" || sourceType == "FLASH_NOTE" || sourceType == "CALENDAR"
	}
	if !valid {
		return apperrors.NewValidation("--platform 与 --source-type 需成对指定支持的刷新类别", apperrors.WithReason("context_refresh_category_invalid"))
	}
	enabled := cmd.Flags().Changed("enabled")
	interval := cmd.Flags().Changed("interval-minutes")
	event := cmd.Flags().Changed("event-push-enabled")
	if enabled != interval || (!enabled && !event) {
		return apperrors.NewValidation("--enabled 与 --interval-minutes 必须成对；至少提供定时刷新或事件推送设置", apperrors.WithReason("context_refresh_policy_invalid"))
	}
	minutes, _ := cmd.Flags().GetInt("interval-minutes")
	if interval && (minutes < 60 || minutes > 43200) {
		return apperrors.NewValidation("--interval-minutes 必须为 60～43200 分钟", apperrors.WithReason("context_refresh_interval_invalid"))
	}
	if event && (platform != "DINGTALK" || sourceType != "KNOWLEDGE_BASE") {
		return apperrors.NewValidation("--event-push-enabled 仅支持 DINGTALK KNOWLEDGE_BASE", apperrors.WithReason("context_event_push_category_invalid"))
	}
	return nil
}

func newContextSourceChangeListCommand(runtime *contextRuntime) *cobra.Command {
	return newContextLeaf(corecmd.Spec{
		Use: "log", Short: "查看 SC 来源更新日志",
		Long:          "仅支持 SC 空间。Dataset 尚未开放来源更新日志。按显式空间范围自动取完所有更新分页，保留来源 ID、事件、可刷新状态和禁用原因；空页且仍有后页时继续查询。",
		Example:       "  dws ec source log --context-set <空间ID> --view pending\n  dws ec source log --context-set <空间ID> --view history",
		OutputRollout: output.RolloutUnifiedActive,
		Flags: []corecmd.FlagSpec{contextScopeFlag(),
			{Name: "view", Usage: "更新视图 pending 或 history (必填)", Required: true, MarkRequired: true, Enum: []string{"pending", "history"}, Bind: "view", Transform: func(raw string) (any, error) { return strings.ToUpper(raw), nil }},
			{Name: "page-size", Usage: "每页事件数，1～100；默认 20", Kind: corecmd.KindInt, Default: "20", Bind: "pageSize"},
			{Name: "cursor", Usage: "从同空间、视图和页大小的原始游标继续；省略从首页开始", OmitEmpty: true, Bind: "cursor"},
		},
		Validate: func(cmd *cobra.Command, args []string) error {
			if err := contextValidateScope(cmd, args); err != nil {
				return err
			}
			size, _ := cmd.Flags().GetInt("page-size")
			if size < 1 || size > 100 {
				return apperrors.NewValidation("--page-size 必须为 1～100", apperrors.WithReason("context_page_size_invalid"))
			}
			return nil
		},
		Safety: contextReadSafety(),
		Contract: corecmd.ContractDecl{
			Identity:    contract.ToolIdentitySpec{ProductID: "ec", Name: "source_change_list", CanonicalPath: "ec.source_change_list", CLIPath: "ec source log", PrimaryCLIPath: "ec source log"},
			Description: "完整查看待更新或历史更新日志，保留来源可用性和事件状态",
			Interface:   contextCompositeInterface("仅支持 SC 空间，以目标空间 Header 自动分页调用 10780 context_source_change_list，映射 view 为 PENDING/HISTORY"),
			Parameters: []contract.ParamDecl{contextScopeParam(),
				{Name: "view", Property: "view", InterfaceType: "string", Required: contextBoolPtr(true)},
				{Name: "page-size", Property: "pageSize", InterfaceType: "integer"},
				{Name: "cursor", Property: "cursor", InterfaceType: "string"},
			},
			Pagination: &contract.PaginationSpec{Kind: "cursor", CursorParameter: "cursor", MetaPath: "meta.pagination", EndpointExhaustedPath: "meta.pagination.endpoint_exhausted", NextTokenPath: "meta.pagination.next_token"},
			Selection: contract.SelectionSpec{
				AgentSummary: "查看某个知识空间的待更新事件或历史更新记录",
				UseWhen:      []string{"需要查看新增、删除事件，或取得用于立即刷新的真实 sourceScopeId 时"},
				AvoidWhen:    []string{"Dataset 尚未开放来源更新日志", "查看学习进度使用 ec item status"},
				Examples:     []string{"dws ec source log --context-set <空间ID> --view pending", "dws ec source log --context-set <空间ID> --view history"},
			},
			Result: contextSourcePagesResultSpec(false),
		},
		ResultInvoke: func(c *corecmd.Ctx, args map[string]any) (output.CommandResult, error) {
			id := args["contextSetId"].(string)
			if err := contextRequireSCSourceOperation(id, "来源更新日志", nil); err != nil {
				return nil, err
			}
			if runtime.dryRun() {
				return output.Success(map[string]any{"tool": contextSourceChangeListTool, "executed": false}, output.WithDryRun()), nil
			}
			pages, err := runtime.changePages(c.Command().Context(), args)
			if err != nil {
				if len(pages) > 0 {
					return contextSourcePagesPartial(id, pages, err), nil
				}
				return nil, err
			}
			return contextSourcePagesSuccess(id, pages), nil
		},
	})
}

func (r *contextRuntime) changePages(ctx context.Context, args map[string]any) ([]map[string]any, error) {
	id := args["contextSetId"].(string)
	session, err := r.session(ctx, contextSourceMCPID, []string{id})
	if err != nil {
		return nil, err
	}
	pages := make([]map[string]any, 0)
	seen := map[string]bool{}
	if cursor, _ := args["cursor"].(string); cursor != "" {
		seen[cursor] = true
	}
	for page := 1; page <= contextMaxPages; page++ {
		payload, err := session.call(ctx, contextSourceChangeListTool, args)
		if err != nil {
			return pages, fmt.Errorf("更新日志第 %d 页失败: %w", page, err)
		}
		_, itemsValid := payload["items"].([]any)
		hasMore, hasMoreValid := payload["hasMore"].(bool)
		if !itemsValid || !hasMoreValid {
			return pages, apperrors.NewAPI("更新日志分页缺少 items 或 hasMore", apperrors.WithReason("context_output_contract_missing"))
		}
		pages = append(pages, payload)
		if !hasMore {
			return pages, nil
		}
		next := stringMapValue(payload, "nextCursor")
		if strings.TrimSpace(next) == "" || seen[next] {
			return pages, apperrors.NewAPI("更新日志分页游标无效或重复", apperrors.WithReason("context_invalid_cursor"))
		}
		seen[next] = true
		args["cursor"] = next
	}
	return pages, apperrors.NewAPI("更新日志超过安全分页上限", apperrors.WithReason("context_page_limit"))
}

func newContextSourceChangeRefreshCommand(runtime *contextRuntime) *cobra.Command {
	return newContextTenantLeaf(corecmd.Spec{
		Use: "refresh", Short: "立即更新 SC 空间的指定来源",
		Long:          "仅支持 SC 空间。Dataset 尚未开放单来源刷新。仅刷新更新日志返回的真实 sourceScopeId，不扩大到整个空间。服务端保留订阅、可用性及权限校验；受理不等于学习或发布完成。无服务端幂等键，不自动重试。",
		Example:       "  dws ec source refresh --context-set <空间ID> --source-id <来源ID>",
		OutputRollout: output.RolloutUnifiedActive,
		Flags:         []corecmd.FlagSpec{contextScopeFlag(), {Name: "source-id", Usage: "同空间更新列表返回的 sourceScopeId，不是 sourceIds 中的原始资源ID (必填)", Required: true, MarkRequired: true, Trim: true, Bind: "sourceScopeId"}},
		Validate: func(cmd *cobra.Command, args []string) error {
			if err := contextValidateScope(cmd, args); err != nil {
				return err
			}
			id, _ := cmd.Flags().GetString("source-id")
			if strings.TrimSpace(id) == "" || len(id) > 512 || strings.IndexFunc(id, unicode.IsControl) >= 0 {
				return apperrors.NewValidation("--source-id 需为有效来源 ID，长度不超过 512", apperrors.WithReason("context_source_id_invalid"))
			}
			return nil
		},
		Safety: contract.SafetySpec{Effect: "write", Risk: "medium", Confirmation: "user_required", Idempotency: "non_idempotent"},
		Contract: corecmd.ContractDecl{
			Identity:    contract.ToolIdentitySpec{ProductID: "ec", Name: "source_change_refresh", CanonicalPath: "ec.source_change_refresh", CLIPath: "ec source refresh", PrimaryCLIPath: "ec source refresh"},
			Description: "立即提交一个来源的待更新事件，受理不表示学习完成",
			Interface:   contextCompositeInterface("仅支持 SC 空间，以目标空间 Header 调用 10780 context_source_change_refresh，明确传递单个 sourceScopeId"),
			Parameters:  []contract.ParamDecl{contextScopeParam(), {Name: "source-id", Property: "sourceScopeId", InterfaceType: "string", Required: contextBoolPtr(true)}},
			Selection: contract.SelectionSpec{
				AgentSummary: "立即提交指定来源的待更新内容",
				UseWhen:      []string{"用户明确要求立即更新更新列表中的一个来源时"},
				AvoidWhen:    []string{"Dataset 尚未开放单来源刷新", "先用 ec source log 确认指定来源是否可刷新"},
				Examples:     []string{"dws ec source refresh --context-set <空间ID> --source-id <来源ID>"},
			},
			Result: contextResultSpec([]contract.ResultOutcome{contract.ResultOutcomePending, contract.ResultOutcomeFailure}, map[string]any{
				"contextSetId":  map[string]any{"type": "string", "description": "目标空间 ID"},
				"sourceScopeId": map[string]any{"type": "string", "description": "本次刷新的来源 ID"},
				"result":        map[string]any{"type": "object", "description": "服务端受理回执；submittedEventCount 可能尚未知", "additionalProperties": true},
			}, "contextSetId", "sourceScopeId", "result"),
		},
		ResultInvoke: func(c *corecmd.Ctx, args map[string]any) (output.CommandResult, error) {
			id := args["contextSetId"].(string)
			sourceID := args["sourceScopeId"].(string)
			if err := contextRequireSCSourceOperation(id, "单来源刷新", []string{sourceID}); err != nil {
				return nil, err
			}
			ctx := c.Command().Context()
			if runtime.dryRun() {
				preview := map[string]any{"tool": contextSourceChangeRefreshTool, "executed": false}
				return output.Success(contextTenantArgs(ctx, contextSourceChangeRefreshTool, preview), output.WithDryRun()), nil
			}
			session, err := runtime.session(ctx, contextSourceMCPID, []string{id})
			if err != nil {
				return nil, err
			}
			payload, err := session.call(ctx, contextSourceChangeRefreshTool, args)
			if err != nil {
				return nil, err
			}
			if accepted, _ := payload["accepted"].(bool); !accepted {
				return nil, apperrors.NewAPI("来源更新未获明确受理", apperrors.WithReason("context_source_refresh_not_accepted"))
			}
			return output.Pending(map[string]any{"contextSetId": id, "sourceScopeId": sourceID, "result": payload}, &output.OperationInfo{ID: sourceID, State: "ACCEPTED", NextCommand: contextStatusNextCommand(id, []string{sourceID})}), nil
		},
	}, contextTenantHelp)
}
