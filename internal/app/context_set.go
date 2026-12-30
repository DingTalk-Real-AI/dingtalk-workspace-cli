// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package app

import (
	"context"
	"maps"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd/contract"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
	"github.com/spf13/cobra"
)

const contextSetCreateTool = "context_spaces_create"
const contextDefaultLearningMethod = "emb"

const contextCreateReplayGuidance = "每次独立确认的创建生成并保存一个唯一操作键，首次提交即传 --idempotency-key。回执待确认或异常时按已知空间 ID 回读。恢复同一请求沿用原键、身份和全部参数，不换键重建。"

func contextDefaultLearningMethods() []any {
	return []any{contextDefaultLearningMethod}
}

func contextSpaceTypeFlag(usage string) corecmd.FlagSpec {
	return corecmd.FlagSpec{Name: "space-type", Usage: usage, Enum: []string{"TEAM", "ENTERPRISE", "PERSONAL"}, OmitEmpty: true, Bind: "spaceType"}
}

func contextTenantForSpaceType(spaceType string) string {
	switch spaceType {
	case "TEAM":
		return "ec"
	case "ENTERPRISE":
		return "ek"
	case "PERSONAL":
		return "pc"
	default:
		return ""
	}
}

func contextValidateSpaceType(cmd *cobra.Command) error {
	spaceType, _ := cmd.Flags().GetString("space-type")
	if cmd.Flags().Changed("space-type") && contextTenantForSpaceType(spaceType) == "" {
		return apperrors.NewValidation("--space-type 需为 TEAM、ENTERPRISE 或 PERSONAL")
	}
	return nil
}

var contextSupportedLearningMethods = []string{"wiki", "emb", "graph"}

func contextCanonicalCreateLearningMethods(methods []string) ([]any, error) {
	if len(methods) == 0 {
		return nil, apperrors.NewValidation("--learning-method 需指定 wiki、emb 或 graph 的非空不重复组合；省略时默认 emb。",
			apperrors.WithReason("context_learning_methods_invalid"))
	}
	seen := make(map[string]bool, len(methods))
	for _, method := range methods {
		if seen[method] || !slices.Contains(contextSupportedLearningMethods, method) {
			return nil, apperrors.NewValidation("--learning-method 仅支持 wiki、emb、graph，且不能重复或为空；省略时默认 emb。",
				apperrors.WithReason("context_learning_methods_invalid"))
		}
		seen[method] = true
	}
	canonical := make([]any, 0, len(seen))
	for _, method := range contextSupportedLearningMethods {
		if seen[method] {
			canonical = append(canonical, method)
		}
	}
	return canonical, nil
}

func contextValidateCreateLearningMethods(cmd *cobra.Command) error {
	if cmd.Flags().Changed("algorithm") {
		methods, _ := cmd.Flags().GetStringSlice("algorithm")
		if len(methods) == 1 && methods[0] == contextDefaultLearningMethod {
			return nil
		}
		if len(methods) == 2 && slices.Contains(methods, contextDefaultLearningMethod) &&
			(slices.Contains(methods, "wiki") || slices.Contains(methods, "wiki-v2")) {
			return nil
		}
		return apperrors.NewValidation("旧算法入口 --algorithm 仅支持 emb，或 emb 搭配 wiki / wiki-v2。新分层编译请改用 --learning-method。",
			apperrors.WithReason("context_learning_methods_invalid"))
	}
	methods, _ := cmd.Flags().GetStringSlice("learning-method")
	_, err := contextCanonicalCreateLearningMethods(methods)
	return err
}

func newContextSetCreateCommand(runtime *contextRuntime) *cobra.Command {
	const personalExample = "dws ec mkdir --name 我的资料 --space-type PERSONAL --format json"
	const wikiOnlyExample = "dws ec mkdir --name 项目百科 --learning-method wiki --format json"
	const combinedExample = "dws ec mkdir --name 项目指南 --learning-method emb --learning-method wiki --format json"
	sourceExamples := contextSourceCommandExamples("ec mkdir")
	helpExamples := append(sourceExamples,
		"dws ec mkdir --name 项目协作 --space-type TEAM --format json",
		"dws ec mkdir --name 公司制度 --space-type ENTERPRISE --format json",
		wikiOnlyExample,
		combinedExample,
		personalExample,
	)
	return newContextLeaf(corecmd.Spec{
		Use: "mkdir", Short: "创建知识空间并选择首批来源和学习方式",
		Long:          "以名称创建空间。--space-type TEAM 创建团队空间；ENTERPRISE 创建全组织可访问的企业空间；PERSONAL 创建个人知识库。省略时使用团队空间。明确确认全组织开放后再选择 ENTERPRISE。--source 保留已验证 adoc 链接入口；--sources-file 接收完整来源 JSON 数组；不提供来源时创建待上传空间。默认仅构建 RAG（emb）。可通过 --learning-method 单选 wiki、emb 或 graph，或重复传入任意不重复组合，CLI 按选择原样透传，不强制搭配或自动补齐其他层。非强制兼容性提示：上游服务端版本可能对单选 graph 等组合存在限制；若被服务端拒绝，CLI 将原样返回错误和可用 trace，不会自动改写参数或换组合重试。启用 Wiki 时可按需用 --wiki-learning-instructions 设置 Dataset 的 Wiki 学习规则。为已有空间调整或开启学习方式使用 ec space upgrade。旧算法入口 --algorithm 与 --learning-method 互斥，不与新学习方式混用。企业、团队和个人知识空间构建按适用 SPEC 核对真实资料并确认具体方案；可复用已掌握的 SPEC，不要求每次重查。回读来源和实际学习状态。已启用 Wiki 时核对页面和目录。受理不表示学习完成。" + contextCreateReplayGuidance + contextSourceManifestHelp,
		Example:       "  " + strings.Join(helpExamples, "\n  "),
		OutputRollout: output.RolloutUnifiedActive,
		Flags: []corecmd.FlagSpec{
			{Name: "name", Usage: "知识空间名称 (必填)", Required: true, MarkRequired: true, Trim: true, Bind: "name"},
			contextSpaceTypeFlag("TEAM、ENTERPRISE（全组织可访问）或 PERSONAL；省略默认 TEAM"),
			{Name: "source", Usage: "首批钉钉 adoc 文档链接；可重复", Kind: corecmd.KindStringSlice, Bind: "sourceLinks"},
			contextSourceFileFlag(),
			contextWikiRulesFlagSpec(),
			{Name: "idempotency-key", Usage: "创建请求幂等键。省略时生成，恢复时与原请求参数一同复用", Bind: "idempotencyKey", OmitEmpty: true},
			{Name: "learning-method", Usage: "wiki、emb（RAG）或 graph，可单选或重复组合，按选择原样透传；省略时默认 emb", Kind: corecmd.KindStringSlice, Enum: []string{"wiki", "emb", "graph"}, Default: contextDefaultLearningMethod, Bind: "learningMethods"},
			{Name: "algorithm", Usage: "旧算法 ID：emb，或 emb 加一个 Wiki 算法（wiki 或 wiki-v2）。与 --learning-method 互斥", Kind: corecmd.KindStringSlice, Bind: "algorithms"},
		},
		Constraints: append(contextSourcesExclusive(), corecmd.Constraint{Kind: corecmd.MutuallyExclusive, Flags: []string{"learning-method", "algorithm"}}),
		Safety:      contract.SafetySpec{Effect: "write", Risk: "medium", Confirmation: "user_required", Idempotency: "idempotent"},
		Validate: func(cmd *cobra.Command, _ []string) error {
			if err := contextValidateSpaceType(cmd); err != nil {
				return err
			}
			if err := contextValidateCreateLearningMethods(cmd); err != nil {
				return err
			}
			if cmd.Flags().Changed("idempotency-key") {
				key, _ := cmd.Flags().GetString("idempotency-key")
				if !contextManagementKey.MatchString(key) {
					return contextManagementInputError("创建幂等键需为 1～128 位字母、数字、冒号、下划线或连字符")
				}
			}
			return contextValidateWikiRulesFlag(cmd)
		},
		Contract: corecmd.ContractDecl{
			Identity:    contract.ToolIdentitySpec{ProductID: "ec", Name: "set_create", CanonicalPath: "ec.set_create", CLIPath: "ec mkdir", PrimaryCLIPath: "ec mkdir"},
			Description: "用名称、可选来源清单、学习方式和 Wiki 学习规则创建团队、企业或个人知识空间",
			Interface:   contextCompositeInterface("按空间类型映射 tenantId，使用 10780 context_set_create；默认透传 emb（RAG）"),
			Parameters: []contract.ParamDecl{
				{Name: "name", Property: "name", InterfaceType: "string", Required: contextBoolPtr(true)},
				{Name: "space-type", Property: "tenantId", InterfaceType: "string", Description: "TEAM 映射 ec，ENTERPRISE 映射 ek 且全组织可访问，PERSONAL 映射 pc"},
				{Name: "source", Description: "钉钉 adoc 链接经文档服务验证并转换为 MCP sources 数组"},
				contextSourceFileParam(),
				contextWikiRulesParam(),
				{Name: "idempotency-key", Property: "idempotencyKey", InterfaceType: "string", Description: contextCreateReplayGuidance},
				{Name: "learning-method", Property: "learningMethods", InterfaceType: "array", Description: "Dataset 学习方式，支持 wiki、emb（RAG）、graph 单选或任意不重复组合，按选择透传；默认仅 emb"},
				{Name: "algorithm", Description: "旧算法入口。emb 必填，可追加一个 wiki 或 wiki-v2。按原样转换为 algorithms[].algorithmId"},
			},
			Selection: contract.SelectionSpec{
				AgentSummary: "创建团队、企业或个人知识空间，支持 adoc、完整来源清单或待上传空空间",
				UseWhen:      []string{"需要创建知识空间、接入首批来源或准备上传本地文件时"},
				AvoidWhen:    []string{"已有空间可复用时先用 ec ls 发现空间"},
				Examples:     []string{sourceExamples[1], personalExample},
			},
			Result: contextResultSpec([]contract.ResultOutcome{contract.ResultOutcomeSuccess, contract.ResultOutcomePending, contract.ResultOutcomeFailure}, map[string]any{
				"tool":               map[string]any{"type": "string", "description": "本地预览的 MCP 工具"},
				"executed":           map[string]any{"type": "boolean", "description": "是否发起业务调用"},
				"request":            map[string]any{"type": "object", "additionalProperties": true, "description": "本地预览的创建请求，显式幂等键保持不变"},
				"contextSetId":       map[string]any{"type": "string", "description": "新建知识空间 ID"},
				"idempotencyKey":     map[string]any{"type": "string", "description": "提交创建实际使用的幂等键"},
				"status":             map[string]any{"type": "string", "description": "服务端返回的创建状态；Dataset 元数据回执可省略"},
				"requestedSpaceType": contextLearningField("string", "创建已受理、类型待回读时所请求的空间类型"),
				"result": map[string]any{
					"type": "object", "description": "服务端创建回执；缺失的空间类型由同一空间的元数据确认", "additionalProperties": true,
					"properties": map[string]any{
						"spaceType":               contextLearningField("string", "服务端确认的实际空间类型"),
						"learningMethods":         map[string]any{"type": "array", "description": "服务端返回的学习方式", "items": map[string]any{"type": "string"}},
						"spaceTenantId":           contextLearningField("string", "服务端返回的空间租户标识"),
						"organizationWideEnabled": contextLearningField("boolean", "空间当前是否全组织可访问"),
					},
				},
			}),
		},
		ResultInvoke: func(c *corecmd.Ctx, args map[string]any) (output.CommandResult, error) {
			name, _ := args["name"].(string)
			if strings.TrimSpace(name) == "" || utf8.RuneCountInString(name) > 128 {
				return nil, apperrors.NewValidation("--name 需为 1～128 个字符的非空空间名", apperrors.WithReason("context_set_name_invalid"))
			}
			spaceType, _ := args["spaceType"].(string)
			ctx := c.Command().Context()
			payload, key, err := runtime.completeCreate(ctx, args)
			if err != nil {
				return nil, contextSpaceWriteError(err, key, "")
			}
			if runtime.dryRun() {
				return output.Success(payload, output.WithDryRun()), nil
			}
			result, err := runtime.confirmCreatedSpace(ctx, payload, name, spaceType, key)
			return result, contextSpaceWriteError(err, key, stringMapValue(payload, "contextSetId"))
		},
	})
}

func (r *contextRuntime) confirmCreatedSpace(ctx context.Context, payload map[string]any, name, spaceType, key string) (output.CommandResult, error) {
	id := stringMapValue(payload, "contextSetId")
	returnedType := stringMapValue(payload, "spaceType")
	if contextIsDatasetID(id) && returnedType == "" && !contextFailedStatus(strings.ToUpper(stringMapValue(payload, "status"))) {
		session, err := r.session(ctx, contextSourceMCPID, []string{id})
		if err != nil {
			return contextCreateTypePending(id, spaceType, key, payload), nil
		}
		metadata, err := session.call(ctx, contextSetMetadataTool, map[string]any{"contextSetId": id})
		if err != nil {
			return contextCreateTypePending(id, spaceType, key, payload), nil
		}
		returnedType = stringMapValue(metadata, "spaceType")
		if stringMapValue(metadata, "contextSetId") != id || stringMapValue(metadata, "name") != name {
			return nil, contextCreateTypeError(id, spaceType, returnedType)
		}
		if contextTenantForSpaceType(returnedType) == "" {
			return contextCreateTypePending(id, spaceType, key, payload), nil
		}
		payload = maps.Clone(payload)
		payload["spaceType"] = returnedType
	}
	result, err := contextCreatedResult(payload, key)
	if err != nil {
		return nil, err
	}
	if spaceType != "" && returnedType != spaceType {
		return nil, contextCreateTypeError(id, spaceType, returnedType)
	}
	return result, nil
}

func contextCreateTypeError(id, requestedType, returnedType string) error {
	return apperrors.NewAPI("创建写入已受理，未能确认所请求的空间类型；请先核对回执空间，避免重复创建",
		apperrors.WithReason("context_create_space_type_unconfirmed"),
		apperrors.WithDetails(map[string]any{"contextSetId": id, "requestedSpaceType": requestedType, "returnedSpaceType": returnedType}))
}

func contextCreateTypePending(id, requestedType, key string, payload map[string]any) output.CommandResult {
	return output.Pending(
		map[string]any{"contextSetId": id, "requestedSpaceType": requestedType, "idempotencyKey": key, "result": payload},
		&output.OperationInfo{
			ID: id, State: "TYPE_VERIFICATION_PENDING",
			NextCommand: contextSpaceStatCommand(id),
		},
	)
}

func contextCreatedResult(payload map[string]any, key string) (output.CommandResult, error) {
	id := stringMapValue(payload, "contextSetId")
	if !validContextSetID(id) {
		return nil, apperrors.NewAPI("创建回执缺少有效空间 ID", apperrors.WithReason("context_output_contract_missing"))
	}
	data := map[string]any{"contextSetId": id, "idempotencyKey": key, "result": payload}
	// Dataset creation returns the new space metadata without a build status.
	rawStatus, statusIsString := payload["status"].(string)
	if (payload["status"] == nil || (statusIsString && strings.TrimSpace(rawStatus) == "")) && contextIsDatasetID(id) &&
		contextTenantForSpaceType(stringMapValue(payload, "spaceType")) != "" {
		return output.Success(data), nil
	}
	status := strings.ToUpper(stringMapValue(payload, "status"))
	if status == "" {
		return nil, apperrors.NewAPI("创建回执缺少有效状态，请先回读空间", apperrors.WithReason("context_output_contract_missing"))
	}
	if contextFailedStatus(status) {
		return nil, apperrors.NewAPI("创建知识空间失败", apperrors.WithReason("context_set_create_failed"))
	}
	data["status"] = status
	return output.Pending(data, &output.OperationInfo{ID: id, State: status, NextCommand: contextStatusNextCommand(id, nil)}), nil
}
