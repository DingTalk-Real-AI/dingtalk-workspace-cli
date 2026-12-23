// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd/contract"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
	"github.com/spf13/cobra"
)

const (
	contextSourceGetTool         = "context_sources_get"
	contextPersonalSourceGetTool = "context_personal_sources_list"
	contextSourceStatusTool      = "context_sources_status"
	contextSourceValidateTool    = "context_sources_validate"
	contextSourceAddTool         = "context_sources_add"
)

var contextSafeCommandID = regexp.MustCompile(`^[A-Za-z0-9_:-]+$`)

func newContextSourceListCommand(runtime *contextRuntime) *cobra.Command {
	return newContextLeaf(corecmd.Spec{
		Use: "ls", Short: "查看指定知识空间已接入的来源",
		Long:          "按空间 ID 查询已接入的来源。DWS 用空间 ID 设置请求范围，服务端按当前身份校验。按服务端游标自动翻页；无法确认末页时会提示覆盖范围。",
		Example:       "  dws ec source ls --context-set <空间ID>",
		OutputRollout: output.RolloutUnifiedActive,
		Flags:         []corecmd.FlagSpec{{Name: "context-set", Usage: "目标知识空间 ID (必填)", Required: true, MarkRequired: true, Trim: true, Bind: "contextSetId"}},
		Safety:        contextReadSafety(),
		Contract: corecmd.ContractDecl{
			Identity:    contract.ToolIdentitySpec{ProductID: "ec", Name: "source_list", CanonicalPath: "ec.source_list", CLIPath: "ec source ls", PrimaryCLIPath: "ec source ls"},
			Description: "列出指定知识空间的来源及服务端实际返回的配置版本",
			Interface:   contextCompositeInterface("以空间 ID 设置范围 Header，调用 10780 context_personal_sources_list，按来源游标分页"),
			Parameters:  []contract.ParamDecl{{Name: "context-set", Property: "contextSetId", InterfaceType: "string", Required: contextBoolPtr(true)}},
			Selection: contract.SelectionSpec{
				AgentSummary: "查看目标知识空间已经挂载的来源",
				UseWhen:      []string{"需要判断空间中已有何种来源时"},
				AvoidWhen:    []string{"查询 Dataset 的学习条目使用 ec item ls；查询空间进度使用 ec item status --scope space"},
				Examples:     []string{"dws ec source ls --context-set <空间ID>"},
			},
			Result: contextSourcePagesResultSpec(false),
		},
		ResultInvoke: func(c *corecmd.Ctx, args map[string]any) (output.CommandResult, error) {
			id := stringMapValue(args, "contextSetId")
			if runtime.dryRun() {
				return output.Success(map[string]any{"tool": contextPersonalSourceGetTool, "executed": false}, output.WithDryRun()), nil
			}
			pages, complete, err := runtime.sourcePages(c.Command().Context(), contextPersonalSourceGetTool, id, nil)
			if err != nil {
				if len(pages) > 0 {
					return contextSourcePagesPartial(id, pages, err), nil
				}
				return nil, err
			}
			return contextSourcePagesReadResult(id, pages, complete), nil
		},
	})
}

func newContextSourceValidateCommand(runtime *contextRuntime) *cobra.Command {
	return newContextLeaf(corecmd.Spec{
		Use: "validate", Short: "排查来源可用性或清单结构",
		Long:          "添加来源遇到异常时，按需排查。用 --sources-file --local-only 检查本地清单结构，无需提供 --context-set。远端仅支持 SC 空间，须传 --context-set 并选择 --source 或 --sources-file。Dataset 远端预检会在本地拒绝，接入时由 ec add-resource 校验来源准入。" + contextSourceManifestHelp,
		Example:       contextSourceCommandExampleText("ec source validate"),
		OutputRollout: output.RolloutUnifiedActive,
		Flags: []corecmd.FlagSpec{
			{Name: "context-set", Usage: "远端来源排查的 SC 空间；本地清单校验可省略", Trim: true, Bind: "contextSetId"},
			{Name: "source", Usage: "钉钉文档链接；可重复，与 --sources-file 互斥", Kind: corecmd.KindStringSlice, Bind: "sourceLinks"},
			contextSourceFileFlag(),
			{Name: "local-only", Usage: "与 --sources-file 同用，仅校验清单结构；不检查可用性或权限", Kind: corecmd.KindBool, Bind: "localOnly"},
		},
		Constraints: append(contextSourcesExclusive(), corecmd.Constraint{Kind: corecmd.ExactlyOne, Flags: []string{"source", "sources-file"}}),
		Validate:    validateContextSourcePreflight,
		Safety:      contextReadSafety(),
		Contract: corecmd.ContractDecl{
			Identity:    contract.ToolIdentitySpec{ProductID: "ec", Name: "source_validate", CanonicalPath: "ec.source_validate", CLIPath: "ec source validate", PrimaryCLIPath: "ec source validate"},
			Description: "只读排查 SC 来源的可用性，或检查来源清单结构",
			Interface:   contextCompositeInterface("仅 SC 远端排查调用 10780 context_sources_validate 并设置空间 Header；local-only 检查清单结构，不调用 MCP"),
			Parameters: []contract.ParamDecl{
				contextSourceFileParam(),
				{Name: "local-only", Description: "与 --sources-file 同用，仅进行本地结构校验；availabilityChecked=false"},
				{Name: "context-set", Property: "contextSetId", InterfaceType: "string", Description: "远端来源排查必填 SC 空间 ID；本地清单校验可省略"},
				{Name: "source", Description: "仅用于 SC 远端排查，传钉钉 adoc 文档链接，与 --sources-file 互斥"},
			},
			Selection: contract.SelectionSpec{
				AgentSummary: "接入异常时检查来源清单结构，或核查 SC 空间是否可用该来源",
				UseWhen:      []string{"来源接入失败，需要定位清单结构或 SC 来源可用性时"},
				AvoidWhen:    []string{"Dataset 空间只用 --sources-file --local-only 排查清单结构", "正常添加来源直接使用 ec add-resource，由服务端在提交时校验"},
				Examples:     contextSourceCommandExamples("ec source validate"),
			},
			Result: contextResultSpec([]contract.ResultOutcome{contract.ResultOutcomeSuccess, contract.ResultOutcomePartialFailure, contract.ResultOutcomeFailure}, map[string]any{
				"validationLevel":     map[string]any{"type": "string", "description": "LOCAL_ONLY 表示尚未校验资源权限及可用性"},
				"availabilityChecked": map[string]any{"type": "boolean", "description": "是否经过服务端资源可用性校验"},
				"count":               map[string]any{"type": "integer", "description": "本地校验的来源数量"},
				"contextSetId":        map[string]any{"type": "string", "description": "目标知识空间 ID"},
				"results":             map[string]any{"type": "array", "description": "预检的逐项业务结果", "items": map[string]any{"type": "object", "additionalProperties": true}},
			}),
		},
		ResultInvoke: func(c *corecmd.Ctx, args map[string]any) (output.CommandResult, error) {
			if path, _ := args["sourcesFile"].(string); path != "" {
				sources, err := contextReadSources(path)
				if err != nil {
					return nil, err
				}
				if local, _ := args["localOnly"].(bool); local {
					return output.Success(map[string]any{"validationLevel": "LOCAL_ONLY", "availabilityChecked": false, "count": len(sources)}), nil
				}
				id, _ := args["contextSetId"].(string)
				return runtime.validateManifestSources(c.Command().Context(), id, sources)
			}
			id, _ := args["contextSetId"].(string)
			if runtime.dryRun() {
				return output.Success(map[string]any{"tool": contextSourceValidateTool, "executed": false}, output.WithDryRun()), nil
			}
			ctx := c.Command().Context()
			links, _ := args["sourceLinks"].([]string)
			sources, err := runtime.documentSources(ctx, links)
			if err != nil {
				return nil, err
			}
			session, err := runtime.session(ctx, contextSourceMCPID, []string{id})
			if err != nil {
				return nil, err
			}
			result, err := session.call(ctx, contextSourceValidateTool, map[string]any{"contextSetId": id, "sources": sources})
			if err != nil {
				return nil, err
			}
			return contextValidationResult(id, result, len(sources))
		},
	})
}

func validateContextSourcePreflight(cmd *cobra.Command, _ []string) error {
	local, _ := cmd.Flags().GetBool("local-only")
	if local {
		path, _ := cmd.Flags().GetString("sources-file")
		if path == "" {
			return apperrors.NewValidation("--local-only 必须与 --sources-file 同用")
		}
		return nil
	}
	id, _ := cmd.Flags().GetString("context-set")
	if id == "" {
		return apperrors.NewValidation("远端来源排查必须指定 SC 空间的 --context-set；排查清单结构请用 --sources-file --local-only")
	}
	if err := contextSourceSetID(id); err != nil {
		return err
	}
	if contextIsDatasetID(id) {
		return apperrors.NewValidation("Dataset 空间不支持远端来源预检，请求未发送",
			apperrors.WithReason("context_dataset_operation_unavailable"),
			apperrors.WithExecutionStarted(false),
			apperrors.WithHint("检查清单结构用 --sources-file <文件> --local-only。实际接入时使用 ec add-resource，由服务端校验准入。"),
			apperrors.WithActions("dws ec source validate --help", "dws ec add-resource --help"))
	}
	return nil
}

func contextValidationResult(id string, result map[string]any, count int) (output.CommandResult, error) {
	accepted, rejected, err := contextSourceReceipts(result, count, "ALLOWED")
	if err != nil {
		return nil, err
	}
	if len(rejected) > 0 {
		if len(accepted) == 0 {
			return nil, contextRejectedReceiptError("所有来源均未通过预检", rejected[0])
		}
		// Receipts already establish the complete partition, unique doc-N IDs,
		// nonempty accepted items and typed API errors. Thus PartialData's
		// invariants hold; the emitter also validates them before output.
		partial, _ := output.NewPartialData(count, accepted, rejected, nil)
		return output.Partial(partial), nil
	}
	return output.Success(map[string]any{"contextSetId": id, "results": result["results"], "result": result, "validationLevel": "SERVER", "availabilityChecked": true}), nil
}

const contextSourceRemoveTool = "context_source_remove"

func newContextSourceRemoveCommand(runtime *contextRuntime) *cobra.Command {
	return newContextManagementCommand(runtime, contextManagementSpec{
		use: "rm", path: "ec source rm", name: "source_remove", tool: contextSourceRemoveTool,
		short:   "从指定知识空间移除单个来源，包括已失效的来源",
		flags:   []corecmd.FlagSpec{contextRequiredFlag("source-id", "sourceScopeId", "目标空间的 sourceScopeId（必填）")},
		version: "generation", effect: "destructive",
	})
}

func newContextSourceAddCommand(runtime *contextRuntime) *cobra.Command {
	return newContextTenantLeaf(corecmd.Spec{
		Use: "add-resource", Short: "向知识空间添加文档或完整来源清单",
		Long:          "向已有知识空间提交来源，由服务端校验权限和准入。--source 接受钉钉 adoc 文档链接。连接器文档及其他完整来源使用 --sources-file。" + contextConnectorSourceHelp + contextSourceManifestHelp,
		Example:       contextSourceCommandExampleText("ec add-resource"),
		OutputRollout: output.RolloutUnifiedActive,
		Flags: []corecmd.FlagSpec{
			{Name: "context-set", Usage: "目标 owner 知识空间 ID (必填)", Required: true, MarkRequired: true, Trim: true, Bind: "contextSetId"},
			{Name: "source", Usage: "钉钉文档链接；可重复，与 --sources-file 互斥", Kind: corecmd.KindStringSlice, Bind: "sourceLinks"},
			contextSourceFileFlag(),
		},
		Constraints: append(contextSourcesExclusive(), corecmd.Constraint{Kind: corecmd.ExactlyOne, Flags: []string{"source", "sources-file"}}),
		Safety:      contract.SafetySpec{Effect: "write", Risk: "medium", Confirmation: "user_required", Idempotency: "unknown"},
		Contract: corecmd.ContractDecl{
			Identity:    contract.ToolIdentitySpec{ProductID: "ec", Name: "source_add", CanonicalPath: "ec.source_add", CLIPath: "ec add-resource", PrimaryCLIPath: "ec add-resource"},
			Description: "添加钉钉文档链接、连接器文档或其他完整来源；受理后查询学习状态",
			Interface:   contextCompositeInterface("连接器来源调用 context_connector_sources_add；普通来源沿用现有接入工具和空间路由"),
			Parameters: []contract.ParamDecl{
				{Name: "context-set", Property: "contextSetId", InterfaceType: "string", Required: contextBoolPtr(true)},
				{Name: "source", Description: "文档链接由可信来源解析步骤转换为 MCP sources 数组"},
				{Name: "sources-file", Description: contextConnectorSourceInputDescription + "\n" + contextSourceInputDescription},
			},
			Selection: contract.SelectionSpec{
				AgentSummary: "把 adoc、已选连接器文档或其他来源添加到已有空间；连接器先用 ec connector 选源，再提交单独的 JSON 清单",
				UseWhen:      []string{"用户明确添加钉钉、飞书、业务系统来源或已选中的连接器文档到已有空间时"},
				AvoidWhen:    []string{"仅需诊断来源异常时用 ec source validate；查询学习进度使用 ec item status"},
				Examples:     contextSourceCommandExamples("ec add-resource"),
			},
			Result: contextResultSpec([]contract.ResultOutcome{contract.ResultOutcomeSuccess, contract.ResultOutcomePending, contract.ResultOutcomePartialFailure, contract.ResultOutcomeFailure}, map[string]any{
				"contextSetId": map[string]any{"type": "string", "description": "目标知识空间 ID"},
				"results":      map[string]any{"type": "array", "description": "逐项挂载或受理回执", "items": map[string]any{"type": "object", "additionalProperties": true}},
			}),
		},
		ResultInvoke: func(c *corecmd.Ctx, args map[string]any) (output.CommandResult, error) {
			if path, _ := args["sourcesFile"].(string); path != "" {
				return runtime.addCompleteSources(c.Command().Context(), args)
			}
			ctx := c.Command().Context()
			id := stringMapValue(args, "contextSetId")
			complete := contextIsDatasetID(id) || contextCommandTenant(ctx) != ""
			if runtime.dryRun() {
				tool := contextSourceAddTool
				if complete {
					tool = contextCompleteAddTool
				}
				return output.Success(contextTenantArgs(ctx, tool, map[string]any{"tool": tool, "executed": false}), output.WithDryRun()), nil
			}
			if err := contextSourceSetID(id); err != nil {
				return nil, err
			}
			links, _ := args["sourceLinks"].([]string)
			sources, err := runtime.documentSources(ctx, links)
			if err != nil {
				return nil, err
			}
			if complete {
				for i, source := range sources {
					// documentSources returns verified adoc references wrapped for the legacy tool.
					sources[i] = source.(map[string]any)["source"]
				}
				return runtime.addContextSourceReferences(ctx, id, sources)
			}
			session, err := runtime.session(ctx, contextSourceMCPID, []string{id})
			if err != nil {
				return nil, err
			}
			result, err := runtime.addDocumentSources(ctx, session, id, sources)
			if err != nil {
				return nil, err
			}
			accepted, rejected, err := contextSourceReceipts(result, len(sources), "ADDED", "ALREADY_ATTACHED")
			if err != nil {
				return nil, err
			}
			if len(rejected) > 0 {
				if len(accepted) == 0 {
					return nil, contextRejectedReceiptError("所有来源均未获挂载受理", rejected[0])
				}
				// contextSourceReceipts confirms unique request IDs and a complete partition.
				partial, _ := output.NewPartialData(len(sources), accepted, rejected, nil)
				return output.Partial(partial), nil
			}
			status := strings.ToUpper(stringMapValue(result, "status"))
			if status == "" {
				return nil, apperrors.NewAPI("添加回执缺少状态", apperrors.WithReason("context_output_contract_missing"))
			}
			return output.Pending(map[string]any{"contextSetId": id, "results": result["results"], "result": result},
				&output.OperationInfo{ID: id, State: status,
					NextCommand: contextStatusNextCommand(id, contextAcceptedSourceIDs(accepted))}), nil
		},
	}, contextTenantHelp)
}

func (r *contextRuntime) addDocumentSources(ctx context.Context, session contextSession, id string, sources []any) (map[string]any, error) {
	for attempt := 0; ; attempt++ {
		pages, _, err := r.sourcePages(ctx, contextSourceGetTool, id, nil)
		if err != nil {
			return nil, fmt.Errorf("读取来源配置版本: %w", err)
		}
		generation, err := contextPagesGeneration(pages)
		if err != nil {
			return nil, err
		}
		result, err := session.callIdempotent(ctx, contextSourceAddTool, map[string]any{
			"contextSetId": id, "sources": sources, "expectedGeneration": generation, "idempotencyKey": "dws-context-add-" + contextRequestID(),
		})
		if err == nil {
			return result, nil
		}
		var business *apperrors.Error
		if attempt == 0 && errors.As(err, &business) && business.ServerDiag.ServerErrorCode == "VERSION_CONFLICT" {
			continue
		}
		return nil, fmt.Errorf("添加来源: %w", err)
	}
}

func newContextSourceStatusCommand(runtime *contextRuntime) *cobra.Command {
	flags := []corecmd.FlagSpec{
		{Name: "context-set", Usage: "目标知识空间 ID (必填)", Required: true, MarkRequired: true, Trim: true, Bind: "contextSetId"},
		{Name: "source-id", Usage: "按来源范围 ID 筛选；可重复", Kind: corecmd.KindStringSlice, Bind: "sourceScopeIds"},
		{Name: "wait", Usage: "等待构建完成或失败", Kind: corecmd.KindBool, Bind: "localWait"},
		{Name: "wait-timeout", Usage: "等待时限，单位秒；仅与 --wait 同用", Kind: corecmd.KindInt, Default: "300", Bind: "localWaitTimeout"},
		{Name: "after-learning-generation", Usage: "等待单个来源的学习代次大于该值且发布完成；仅与 --wait 和单个 --source-id 同用", Kind: corecmd.KindInt, Bind: "localAfterGeneration"},
	}
	return newContextLeaf(corecmd.Spec{
		Use: "status", Short: "查询 SC 知识来源构建状态",
		Long:          "仅支持 SC 空间。Dataset 空间使用 ec item status 查询学习进度。按服务端游标翻页返回原始构建状态，保留配置版本和学习版本。--wait 持续查询，直到来源和发布均 READY、出现失败或超时。无法继续翻页且无法确认末页时，提示无法确认是否就绪。提供 --source-id 时只等待所选来源完整就绪。",
		Example:       "  dws ec source status --context-set <空间ID> --source-id <来源ID>",
		OutputRollout: output.RolloutUnifiedActive,
		Flags:         flags,
		Safety:        contextReadSafety(),
		Contract: corecmd.ContractDecl{
			Identity:    contract.ToolIdentitySpec{ProductID: "ec", Name: "source_status", CanonicalPath: "ec.source_status", CLIPath: "ec source status", PrimaryCLIPath: "ec source status"},
			Description: "完整查询指定知识空间的来源构建进度，区分配置与学习版本",
			Interface:   contextCompositeInterface("仅支持 SC 空间，按当前身份调用 10780 context_sources_status；Dataset 进度使用 ec item status"),
			Parameters: []contract.ParamDecl{
				{Name: "context-set", Property: "contextSetId", InterfaceType: "string", Required: contextBoolPtr(true)},
				{Name: "source-id", Property: "sourceScopeIds", InterfaceType: "array"},
				{Name: "wait", Description: "本地轮询直到 READY、失败或超时；有 source-id 时只等待所选来源"},
				{Name: "wait-timeout", Description: "本地等待秒数，非全局 HTTP 超时"},
				{Name: "after-learning-generation", Description: "刷新前的 learningGeneration；仅在单个来源推进到更新代次并 READY 后成功，不使用空间配置 generation"},
			},
			Selection: contract.SelectionSpec{
				AgentSummary: "查询来源采集、解析、学习、生成和发布阶段的真实状态",
				UseWhen:      []string{"SC 空间的来源已挂载，需要判断何时可用于问答或定位失败阶段时"},
				AvoidWhen:    []string{"Dataset 空间使用 ec item status 查询条目进度", "不能把添加受理状态直接当成构建就绪"},
				Examples:     []string{"dws ec source status --context-set <空间ID>"},
			},
			Result: contextSourcePagesResultSpec(true),
		},
		Validate: func(cmd *cobra.Command, _ []string) error {
			wait, _ := cmd.Flags().GetBool("wait")
			if cmd.Flags().Changed("wait-timeout") && !wait {
				return apperrors.NewValidation("--wait-timeout 只能与 --wait 一起使用")
			}
			timeout, _ := cmd.Flags().GetInt("wait-timeout")
			if timeout <= 0 {
				return apperrors.NewValidation("--wait-timeout 必须为正整数秒")
			}
			if cmd.Flags().Changed("after-learning-generation") {
				after, _ := cmd.Flags().GetInt("after-learning-generation")
				ids, _ := cmd.Flags().GetStringSlice("source-id")
				if !wait || after < 0 || len(ids) != 1 || strings.TrimSpace(ids[0]) == "" {
					return apperrors.NewValidation("--after-learning-generation 必须非负，且与 --wait 和单个 --source-id 同用")
				}
			}
			return nil
		},
		// This command owns its local --wait loop. Orchestrate avoids the
		// framework's declarative WaitSpec phase, which would try to start a
		// second wait loop for the same flag after ResultInvoke returns pending.
		Orchestrate: func(c *corecmd.Ctx) error {
			// These flags have no transforms or environment fallbacks.
			// Cobra has already parsed both integer flags and their defaults.
			args, _ := corecmd.BuildArgs(c.Command(), flags)
			id, _ := args["contextSetId"].(string)
			filter, _ := args["sourceScopeIds"].([]string)
			if err := contextRequireSCSourceOperation(id, "来源构建状态", filter); err != nil {
				return err
			}
			ctx := c.Command().Context()
			if runtime.dryRun() {
				return output.StoreResult(ctx, output.Success(map[string]any{"tool": contextSourceStatusTool, "executed": false}, output.WithDryRun()))
			}
			if wait, _ := args["localWait"].(bool); wait {
				timeout, _ := args["localWaitTimeout"].(int)
				var after *int
				if c.Command().Flags().Changed("after-learning-generation") {
					value, _ := c.Command().Flags().GetInt("after-learning-generation")
					after = &value
				}
				result, err := runtime.waitSourceStatusAfter(ctx, id, filter, time.Duration(timeout)*time.Second, after)
				if err != nil {
					return err
				}
				return output.StoreResult(ctx, result)
			}
			pages, complete, err := runtime.sourcePages(ctx, contextSourceStatusTool, id, filter)
			if err != nil {
				if len(pages) == 0 {
					return err
				}
				return output.StoreResult(ctx, contextSourcePagesPartial(id, pages, err))
			}
			return output.StoreResult(ctx, contextSourcePagesReadResult(id, pages, complete))
		},
	})
}

func contextRejectedReceiptError(prefix string, rejected output.PartialFailedEntry) error {
	code, _ := rejected.Error.UpstreamCode.(string)
	return apperrors.NewAPI(prefix+"："+rejected.Error.Message,
		apperrors.WithReason("context_source_not_accepted"),
		apperrors.WithHint(rejected.Error.Hint),
		apperrors.WithServerDiag(apperrors.ServerDiagnostics{ServerErrorCode: code}))
}

func contextSourceReceipts(payload map[string]any, count int, statuses ...string) ([]any, []output.PartialFailedEntry, error) {
	items, ok := payload["results"].([]any)
	if !ok || len(items) != count {
		return nil, nil, apperrors.NewAPI("来源操作的逐项回执数量与请求不符", apperrors.WithReason("context_output_contract_missing"))
	}
	allowed := make(map[string]bool, len(statuses))
	for _, status := range statuses {
		allowed[status] = true
	}
	seen := make(map[string]bool, count)
	accepted := make([]any, 0, count)
	rejected := make([]output.PartialFailedEntry, 0)
	for _, raw := range items {
		item, ok := raw.(map[string]any)
		if !ok {
			return nil, nil, apperrors.NewAPI("来源操作返回无效逐项回执", apperrors.WithReason("context_output_contract_missing"))
		}
		id := stringMapValue(item, "clientItemId")
		status := strings.ToUpper(stringMapValue(item, "status"))
		if id == "" || seen[id] || !contextExpectedClientItemID(id, count) {
			return nil, nil, apperrors.NewAPI("来源操作返回无效或重复的 clientItemId", apperrors.WithReason("context_output_contract_missing"))
		}
		seen[id] = true
		if !allowed[status] {
			code := stringMapValue(item, "errorCode")
			message := status
			if code != "" {
				message += ": " + code
			}
			rejected = append(rejected, output.PartialFailedEntry{ID: id, Error: &output.ErrorInfo{
				Type: "api", Subtype: "context_source_item_rejected", UpstreamCode: code, Message: message,
				Hint: contextErrorHint("context_source_not_accepted", code),
			}})
		} else {
			accepted = append(accepted, map[string]any{"id": id, "receipt": item})
		}
	}
	return accepted, rejected, nil
}

func contextExpectedClientItemID(id string, count int) bool {
	for i := 1; i <= count; i++ {
		if id == fmt.Sprintf("doc-%d", i) {
			return true
		}
	}
	return false
}

func contextAcceptedSourceIDs(accepted []any) []string {
	ids := make([]string, 0, len(accepted))
	seen := make(map[string]bool, len(accepted))
	for _, raw := range accepted {
		entry, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		receipt, ok := entry["receipt"].(map[string]any)
		if !ok {
			continue
		}
		id := stringMapValue(receipt, "sourceScopeId")
		if id != "" && contextSafeCommandID.MatchString(id) && !seen[id] {
			ids = append(ids, id)
			seen[id] = true
		}
	}
	return ids
}

// These OAuth source operations are available only on SC. The Dataset
// progress command reads learning state without claiming to refresh a source.
func contextRequireSCSourceOperation(id, operation string, sourceIDs []string) error {
	if !contextIsDatasetID(id) {
		return nil
	}
	return apperrors.NewValidation("当前 Dataset 空间未开放"+operation+"，业务请求未发送",
		apperrors.WithReason("context_dataset_operation_unavailable"),
		apperrors.WithExecutionStarted(false),
		apperrors.WithHint("可另行查看条目学习进度。"),
		apperrors.WithActions(contextStatusNextCommand(id, sourceIDs)))
}

func contextStatusNextCommand(id string, sourceIDs []string) string {
	if !contextSafeCommandID.MatchString(id) {
		return "dws ec item status --context-set <空间ID> --scope space"
	}
	if contextIsDatasetID(id) {
		command := "dws ec item status --context-set " + id
		if len(sourceIDs) == 1 && contextSafeCommandID.MatchString(sourceIDs[0]) {
			return command + " --source-id " + sourceIDs[0]
		}
		return command + " --scope space"
	}
	command := "dws ec source status --context-set " + id
	for _, sourceID := range sourceIDs {
		if contextSafeCommandID.MatchString(sourceID) {
			command += " --source-id " + sourceID
		}
	}
	return command + " --wait"
}

func contextPagesGeneration(pages []map[string]any) (int, error) {
	if len(pages) == 0 {
		return 0, apperrors.NewAPI("来源列表为空，无法读取配置版本", apperrors.WithReason("context_output_contract_missing"))
	}
	value, ok := contextGeneration(pages[0]["generation"])
	if !ok {
		return 0, apperrors.NewAPI("来源列表缺少有效 generation", apperrors.WithReason("context_output_contract_missing"))
	}
	for _, page := range pages[1:] {
		other, valid := contextGeneration(page["generation"])
		if !valid || other != value {
			return 0, apperrors.NewAPI("来源分页的 generation 不一致", apperrors.WithReason("context_generation_changed"))
		}
	}
	return value, nil
}

func contextGeneration(raw any) (int, bool) {
	encoded, err := json.Marshal(raw)
	if err != nil {
		return 0, false
	}
	parsed, err := strconv.ParseInt(string(encoded), 10, 64)
	if err != nil || parsed < 0 || int64(int(parsed)) != parsed {
		return 0, false
	}
	return int(parsed), true
}

func (r *contextRuntime) waitSourceStatus(ctx context.Context, id string, filter []string, timeout time.Duration) (output.CommandResult, error) {
	return r.waitSourceStatusAfter(ctx, id, filter, timeout, nil)
}

func (r *contextRuntime) waitSourceStatusAfter(ctx context.Context, id string, filter []string, timeout time.Duration, after *int) (output.CommandResult, error) {
	waitCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	state := "PENDING"
	data := map[string]any{"contextSetId": id, "pages": []map[string]any{}, "complete": false, "status": state}
	if len(filter) > 0 {
		data["sourceScopeIds"] = filter
	}
	next := contextStatusNextCommand(id, filter)
	if after != nil {
		next += " --after-learning-generation " + strconv.Itoa(*after)
	}
	timedOut := func() (output.CommandResult, error) {
		return output.Pending(data, &output.OperationInfo{ID: id, State: state, TimedOut: true, NextCommand: next}), nil
	}
	for {
		pages, complete, err := r.sourcePages(waitCtx, contextSourceStatusTool, id, filter)
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			if waitCtx.Err() != nil {
				return timedOut()
			}
			if len(pages) > 0 {
				return contextSourcePagesPartial(id, pages, err), nil
			}
			return nil, err
		}
		if !complete {
			return contextSourcePagesReadResult(id, pages, false), nil
		}
		// A pre-refresh READY (or FAILED) snapshot is not the new run's result.
		if after != nil && !contextSourceGenerationAdvanced(pages, filter, *after) {
			_, err = contextSourceBuildState(pages, nil)
			state = "PENDING"
		} else {
			state, err = contextSourceBuildState(pages, filter)
		}
		if err != nil {
			return nil, err
		}
		data = map[string]any{"contextSetId": id, "pages": pages, "complete": true, "status": state}
		if len(filter) > 0 {
			data["sourceScopeIds"] = filter
		}
		switch state {
		case "READY":
			return output.Success(data), nil
		case "FAILED":
			return nil, apperrors.NewAPI("知识来源构建失败；请查看不带 --wait 的完整状态", apperrors.WithReason("context_source_build_failed"))
		}
		select {
		case <-waitCtx.Done():
			// The child also closes when the caller cancels. Preserve the
			// caller's error instead of treating it as a local wait timeout.
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			return timedOut()
		case <-time.After(3 * time.Second):
		}
	}
}

func contextSourceGenerationAdvanced(pages []map[string]any, filter []string, after int) bool {
	if len(filter) != 1 {
		return false
	}
	matched := 0
	for _, page := range pages {
		sources, _ := page["sources"].([]any)
		for _, raw := range sources {
			source, _ := raw.(map[string]any)
			if stringMapValue(source, "sourceScopeId") != filter[0] {
				continue
			}
			generation, ok := contextGeneration(source["learningGeneration"])
			if !ok || generation <= after {
				return false
			}
			matched++
		}
	}
	return matched == 1
}

func contextSourceBuildState(pages []map[string]any, filter []string) (string, error) {
	if len(pages) == 0 {
		return "", apperrors.NewAPI("构建状态为空", apperrors.WithReason("context_output_contract_missing"))
	}
	root := strings.ToUpper(stringMapValue(pages[0], "status"))
	if root == "" {
		return "", apperrors.NewAPI("构建状态缺少 status", apperrors.WithReason("context_output_contract_missing"))
	}
	if contextFailedStatus(root) {
		return "FAILED", nil
	}
	requested := make(map[string]bool, len(filter))
	for _, id := range filter {
		requested[id] = true
	}
	seen := make(map[string]bool, len(filter))
	count := 0
	allReady := true
	// Acceptance and a READY learning status do not prove that the current
	// source task was compiled and published. Missing artifact counts are unknown.
	requiredStages := []string{"SOURCE_DISCOVERY", "DOCUMENT_CONVERSION", "SOURCE_SET", "WIKI_COMPILE", "VERSION_PUBLISH"}
	for _, page := range pages {
		if strings.ToUpper(stringMapValue(page, "status")) != root {
			return "", apperrors.NewAPI("构建状态分页不一致", apperrors.WithReason("context_output_contract_missing"))
		}
		items, ok := page["sources"].([]any)
		if !ok {
			return "", apperrors.NewAPI("构建状态缺少 sources", apperrors.WithReason("context_output_contract_missing"))
		}
		for _, raw := range items {
			source, ok := raw.(map[string]any)
			if !ok {
				return "", apperrors.NewAPI("构建状态包含无效来源", apperrors.WithReason("context_output_contract_missing"))
			}
			count++
			if len(filter) > 0 {
				id := stringMapValue(source, "sourceScopeId")
				if id == "" || !requested[id] || seen[id] {
					return "", apperrors.NewAPI("来源筛选回执包含未请求、缺少标识或重复的来源", apperrors.WithReason("context_output_contract_missing"))
				}
				seen[id] = true
			}
			for _, field := range []string{"status", "learningStatus", "algorithmStatus"} {
				status := strings.ToUpper(stringMapValue(source, field))
				if contextFailedStatus(status) {
					return "FAILED", nil
				}
				if status != "READY" && !(field == "algorithmStatus" && status == "SUCCEEDED") {
					allReady = false
				}
			}
			if strings.ToUpper(stringMapValue(source, "completeness")) != "COMPLETE" {
				allReady = false
			}
			steps, _ := source["progressSteps"].([]any)
			stageStates := make(map[string]string, len(steps))
			for _, rawStep := range steps {
				step, ok := rawStep.(map[string]any)
				if !ok {
					allReady = false
					continue
				}
				stage := strings.ToUpper(stringMapValue(step, "stage"))
				status := strings.ToUpper(stringMapValue(step, "status"))
				if contextFailedStatus(status) {
					return "FAILED", nil
				}
				if _, duplicate := stageStates[stage]; duplicate {
					allReady = false
				}
				stageStates[stage] = status
			}
			for _, stage := range requiredStages {
				if stageStates[stage] != "SUCCEEDED" {
					allReady = false
				}
			}
			if failed, ok := contextGeneration(source["failedArtifactCount"]); !ok {
				allReady = false
			} else if failed > 0 {
				return "FAILED", nil
			}
			if waiting, ok := contextGeneration(source["waitingArtifactCount"]); !ok || waiting > 0 {
				allReady = false
			}
			readyCount, readyOK := contextGeneration(source["readyArtifactCount"])
			totalCount, totalOK := contextGeneration(source["totalArtifactCount"])
			if !readyOK || !totalOK || readyCount != totalCount {
				allReady = false
			}
		}
	}
	if count == 0 || len(filter) > 0 && len(seen) != len(requested) {
		return "PENDING", nil
	}
	// The top-level status summarizes the space, including unrelated sources.
	// An explicit selection is ready only after every requested identity and all
	// its publication stages/counts are confirmed. Keep the raw summary intact.
	if allReady && (root == "READY" || len(filter) > 0) {
		return "READY", nil
	}
	if root == "READY" {
		return "PENDING", nil
	}
	return root, nil
}

func contextFailedStatus(status string) bool {
	switch status {
	case "FAILED", "ERROR", "CANCELLED":
		return true
	}
	return false
}

func contextSourcePagesResultSpec(withWaitStatus bool) *contract.ResultSpec {
	properties := map[string]any{
		"contextSetId": map[string]any{"type": "string", "description": "查询的知识空间 ID"},
		"pages":        map[string]any{"type": "array", "description": "已收到的原始来源或构建状态分页", "items": map[string]any{"type": "object", "additionalProperties": true}},
		"complete":     map[string]any{"type": "boolean", "description": "是否完整取完所有分页"},
		"warning":      map[string]any{"type": "string", "description": "无法继续翻页且无法确认末页时说明结果的覆盖范围"},
		"nextCommand":  map[string]any{"type": "string", "description": "分页不完整时可用于查看空间条目汇总的命令"},
		"total":        map[string]any{"type": "integer", "description": "部分失败时的覆盖单元数"},
		"succeeded":    map[string]any{"type": "array", "description": "部分失败时已取到的分页", "items": map[string]any{"type": "object", "additionalProperties": true}},
		"failed":       map[string]any{"type": "array", "description": "部分失败时明确失败的单元", "items": map[string]any{"type": "object", "additionalProperties": true}},
		"unknown":      map[string]any{"type": "array", "description": "部分失败时未覆盖的分页", "items": map[string]any{"type": "object", "additionalProperties": true}},
	}
	if withWaitStatus {
		properties["status"] = map[string]any{"type": "string", "description": "等待模式下对来源与发布阶段计算出的状态；提供 source-id 时仅表示所选来源，pages 保留空间汇总"}
		properties["sourceScopeIds"] = map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "等待模式下明确选择的来源 ID；省略表示等待整个空间"}
	}
	return contextResultSpec([]contract.ResultOutcome{contract.ResultOutcomeSuccess, contract.ResultOutcomePending, contract.ResultOutcomePartialFailure, contract.ResultOutcomeFailure}, properties)
}

func contextSourcePagesReadResult(id string, pages []map[string]any, complete bool) output.CommandResult {
	if complete {
		return contextSourcePagesSuccess(id, pages)
	}
	data := map[string]any{
		"contextSetId": id, "pages": pages, "complete": false,
		"warning": "服务端未提供可继续翻页的游标，也无法确认到达末页。仅展示已返回的数据，无法确认来源是否已取全或构建是否就绪。可查看空间条目汇总。",
	}
	if contextRecoverySafeID(id) {
		data["nextCommand"] = "dws ec item status --context-set " + id + " --scope space --format json"
	}
	return output.Success(data)
}

func contextSourcePagesSuccess(id string, pages []map[string]any) output.CommandResult {
	return output.Success(map[string]any{"contextSetId": id, "pages": pages, "complete": true}, output.WithMeta(&output.Meta{
		Pagination: &output.Pagination{EndpointExhausted: true, Pages: len(pages)},
	}))
}

func contextSourcePagesPartial(id string, pages []map[string]any, cause error) output.CommandResult {
	// Both paginators supply a nonempty pagination or page-numbered upstream
	// error after a successful page. The two result IDs are fixed and distinct.
	partial, _ := output.NewPartialData(2,
		[]any{map[string]any{"id": "completed-pages", "contextSetId": id, "pages": pages, "complete": false}},
		nil,
		[]output.PartialUnknownEntry{{ID: "remaining-pages", Reason: cause.Error()}},
	)
	return output.Partial(partial)
}

func (r *contextRuntime) sourcePages(ctx context.Context, tool, id string, filter []string) ([]map[string]any, bool, error) {
	if err := contextSourceSetID(id); err != nil {
		return nil, false, err
	}
	if len(filter) > 100 {
		return nil, false, apperrors.NewValidation("--source-id 一次最多提供 100 个来源 ID", apperrors.WithReason("context_source_id_limit"))
	}
	session, err := r.session(ctx, contextSourceMCPID, []string{id})
	if err != nil {
		return nil, false, err
	}
	pages := make([]map[string]any, 0)
	seen := map[string]bool{}
	cursor := ""
	for page := 1; page <= contextMaxPages; page++ {
		args := map[string]any{"contextSetId": id, "pageSize": contextPageSize}
		if cursor != "" {
			args["cursor"] = cursor
		}
		if len(filter) > 0 {
			// Published MCP input validation expects decoded JSON arrays ([]any).
			// A Go []string is rejected before the request reaches 10780.
			ids := make([]any, len(filter))
			for index, id := range filter {
				ids[index] = id
			}
			args["sourceScopeIds"] = ids
		}
		payload, err := session.call(ctx, tool, args)
		if err == nil && tool == contextPersonalSourceGetTool {
			payload, err = contextPersonalSourcePage(payload, id)
		}
		if err != nil {
			return pages, false, fmt.Errorf("来源查询第 %d 页失败: %w", page, err)
		}
		pagination := payload["hasMore"]
		hasMore, known := pagination.(bool)
		if pagination != nil && !known {
			return pages, false, apperrors.NewAPI("来源分页结果的 hasMore 类型无效", apperrors.WithReason("context_output_contract_missing"))
		}
		pages = append(pages, payload)
		if known && !hasMore {
			return pages, true, nil
		}
		rawNext := payload["nextCursor"]
		next, ok := rawNext.(string)
		if !known && (rawNext == nil || (ok && next == "")) {
			sources, present := payload["sources"].([]any)
			// A cursor request reached an explicit empty page. On the first
			// response, omitted pagination fields cannot prove exhaustion.
			return pages, cursor != "" && present && len(sources) == 0, nil
		}
		if !ok || strings.TrimSpace(next) == "" || seen[next] {
			return pages, false, apperrors.NewAPI("来源分页游标无效或重复", apperrors.WithReason("context_invalid_cursor"))
		}
		seen[next] = true
		cursor = next
	}
	return pages, false, apperrors.NewAPI("来源查询超过安全分页上限", apperrors.WithReason("context_page_limit"))
}

// The published context_personal_sources_list tool uses the paged space read
// for every Dataset space. Its source pagination is separate from runtime pagination.
func contextPersonalSourcePage(payload map[string]any, id string) (map[string]any, error) {
	sources, sourcesOK := payload["sources"].([]any)
	more, moreOK := payload["sourceHasMore"].(bool)
	if stringMapValue(payload, "contextSetId") != id || !sourcesOK || !moreOK {
		return nil, apperrors.NewAPI("空间来源回执缺少匹配的空间 ID、sources 或 sourceHasMore",
			apperrors.WithReason("context_output_contract_missing"))
	}
	return map[string]any{
		"contextSetId": id, "sources": sources, "hasMore": more,
		"nextCursor": payload["sourceNextCursor"], "generation": payload["generation"],
	}, nil
}

func contextSourceSetID(id string) error {
	if !validContextSetID(id) {
		return apperrors.NewValidation("--context-set 不是有效的知识空间 ID", apperrors.WithReason("context_invalid_scope"))
	}
	return nil
}
