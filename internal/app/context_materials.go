// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package app

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf16"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd/contract"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/jsonutil"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/transport"
	"github.com/spf13/cobra"
)

const (
	contextRecallMaterialsTool      = "recall_space_materials"
	contextAdminRecallMaterialsTool = "admin_recall_space_materials"
	contextSaveRecommendationsTool  = "save_space_recommendations"
	contextMaterialsQuestionLimit   = 2000
	contextRecommendationsMaxBytes  = 128 << 10
)

var (
	contextMaterialSourceTypes = []string{"DOC", "MINUTES", "WIKI", "IM"}
	contextRecommendationKey   = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)
	contextQuestionerUID       = regexp.MustCompile(`^[0-9]+$`)
)

func mountContextMaterials(root *cobra.Command, runtime *contextRuntime) {
	materials := contextGroup("material", "召回建空间的候选资料片段")
	materials.AddCommand(newContextMaterialRecallCommand(runtime, false), newContextMaterialRecallCommand(runtime, true))
	recommendations := contextGroup("recommendation", "保存知识空间推荐卡片")
	recommendations.AddCommand(newContextRecommendationSaveCommand(runtime))
	root.AddCommand(materials, recommendations)
}

func newContextMaterialRecallCommand(runtime *contextRuntime, admin bool) *cobra.Command {
	use := "recall"
	tool := contextRecallMaterialsTool
	short := "按单个贡献者召回建空间的候选资料"
	help := "按当前调用授权召回候选片段，逐位传真实内部 UID 单独查询。团队构建按 create-team-space SPEC 确认贡献者并选择 DOC、WIKI、MINUTES。检查召回及各来源状态，再核对资料类型、正文、归属、权限和筛选条件。返回片段受条数上限约束。新版召回成功时，JSON 的 data.questioner 原样回显贡献者 UID，即使 items 为空。"
	example := "dws ec material recall --question '新人入职流程' --questioner 123456 --source-type DOC,WIKI,MINUTES"
	limitHelp := "片段总数上限 1～50，省略时由服务端默认取 20"
	flags := []corecmd.FlagSpec{
		contextRequiredFlag("question", "question", "空间建设目的、问题或主题（必填）"),
	}
	params := []contract.ParamDecl{
		{Name: "question", Property: "question", InterfaceType: "string"},
	}
	resultFields := map[string]any{
		"status":          contextLearningField("string", "MCP 召回状态；还须核对 sources，部分来源失败不能当成无命中"),
		"sources":         map[string]any{"description": "所请求的各来源状态与诊断", "type": "array", "items": map[string]any{"type": "object"}},
		"items":           map[string]any{"description": "候选资料的片段、资源标识和展示信息", "type": "array", "items": map[string]any{"type": "object"}},
		"resultTruncated": contextLearningField("boolean", "服务端是否裁剪了回执内容"),
		"traceId":         contextLearningField("string", "服务端召回链路标识"),
	}
	if admin {
		use = "admin-recall"
		tool = contextAdminRecallMaterialsTool
		short = "以当前组织管理员身份召回企业文档"
		help = "按建设目的或子主题召回当前组织内的 DOC 片段。服务端用当前登录身份校验组织管理员资格。核对召回状态和返回范围，按 create-enterprise-space SPEC 复核标题、时间、实际阅读人数、权限和敏感性。"
		example = "dws ec material admin-recall --question '新人入职流程' --limit 20"
		limitHelp = "DOC 片段返回上限（正整数）"
	} else {
		flags = append(flags,
			contextRequiredFlag("questioner", "questioner", "单个贡献者的真实钉钉内部 UID（正整数字符串，必填）"),
			corecmd.FlagSpec{
				Name: "source-type", Bind: "sourceTypes", Kind: corecmd.KindStringSlice,
				Usage: "来源类型 DOC、MINUTES、WIKI、IM；按适用场景选择，可重复或用逗号分隔（必填）",
				Enum:  contextMaterialSourceTypes, Required: true, MarkRequired: true,
			},
			corecmd.FlagSpec{
				Name: "keyword", Bind: "keywordList", Kind: corecmd.KindStringSlice,
				Usage: "可重复；非空关键词去首尾空白并拼接，替代 question 用于检索和重排",
			},
		)
		params = append(params,
			contract.ParamDecl{Name: "questioner", Property: "questioner", InterfaceType: "string"},
			contract.ParamDecl{Name: "source-type", Property: "sourceTypes", InterfaceType: "array"},
			contract.ParamDecl{Name: "keyword", Property: "keywordList", InterfaceType: "array"},
		)
		resultFields["questioner"] = contextLearningField("string", "MCP 原样返回的贡献者 UID，召回成功时即使 items 为空也会回显")
	}
	flags = append(flags, corecmd.FlagSpec{Name: "limit", Bind: "limit", Kind: corecmd.KindInt, Usage: limitHelp})
	params = append(params, contract.ParamDecl{Name: "limit", Property: "limit", InterfaceType: "number"})

	path := "ec material " + use
	return newContextLeaf(corecmd.Spec{
		Use: use, Short: short, Long: help, Example: "  " + example, Flags: flags,
		Safety: contextReadSafety(), OutputRollout: output.RolloutUnifiedActive,
		Contract: corecmd.ContractDecl{
			Identity:    contract.ToolIdentitySpec{ProductID: "ec", Name: tool, CanonicalPath: "ec." + tool, CLIPath: path, PrimaryCLIPath: path},
			Description: help,
			Interface:   contextCompositeInterface("按当前登录身份调用已发布 MCP 10780 " + tool + " 并返回召回状态"),
			Parameters:  params,
			Selection: contract.SelectionSpec{
				AgentSummary: short,
				UseWhen:      []string{short},
				AvoidWhen:    []string{"已有知识空间的检索用 ec search；召回片段不能代替正文或权限核对"},
				Examples:     []string{example},
			},
			Result: contextResultSpec(
				[]contract.ResultOutcome{contract.ResultOutcomeSuccess, contract.ResultOutcomeFailure},
				resultFields, "status", "sources", "items"),
		},
		Validate: func(cmd *cobra.Command, _ []string) error {
			return contextValidateMaterialRecall(cmd, admin)
		},
		ResultInvoke: func(c *corecmd.Ctx, args map[string]any) (output.CommandResult, error) {
			if runtime.dryRun() {
				return output.Success(map[string]any{"tool": tool, "executed": false}, output.WithDryRun()), nil
			}
			ctx := c.Command().Context()
			session, err := runtime.session(ctx, contextSourceMCPID, nil)
			if err != nil {
				return nil, err
			}
			result, err := session.call(ctx, tool, args)
			if err != nil {
				return nil, err
			}
			if strings.TrimSpace(stringMapValue(result, "status")) == "" {
				return nil, contextManagementResponseError("召回回执缺少 status")
			}
			for _, field := range []string{"sources", "items"} {
				if _, ok := result[field].([]any); !ok {
					return nil, contextManagementResponseError("召回回执缺少 " + field + " 数组")
				}
			}
			return output.Success(result), nil
		},
	})
}

func contextValidateMaterialRecall(cmd *cobra.Command, admin bool) error {
	question, _ := cmd.Flags().GetString("question")
	if !admin && contextUTF16Length(strings.TrimSpace(question)) > contextMaterialsQuestionLimit {
		return apperrors.NewValidation("--question 长度不能超过 2000")
	}
	limit, _ := cmd.Flags().GetInt("limit")
	if cmd.Flags().Changed("limit") && (limit < 1 || (!admin && limit > 50)) {
		if admin {
			return apperrors.NewValidation("--limit 必须为正整数")
		}
		return apperrors.NewValidation("--limit 必须为 1～50 的整数")
	}
	if admin {
		return nil
	}
	uid, _ := cmd.Flags().GetString("questioner")
	uid = strings.TrimSpace(uid)
	numericUID, err := strconv.ParseInt(uid, 10, 64)
	if err != nil || numericUID <= 0 || !contextQuestionerUID.MatchString(uid) {
		return apperrors.NewValidation("--questioner 必须为真实钉钉内部 UID，以正整数字符串传入")
	}
	keywords, _ := cmd.Flags().GetStringSlice("keyword")
	if contextUTF16Length(strings.Join(contextRecallKeywords(keywords), " ")) > contextMaterialsQuestionLimit {
		return apperrors.NewValidation("--keyword 拼接后的长度不能超过 2000")
	}
	return nil
}

func contextRecallKeywords(keywords []string) []string {
	clean := make([]string, 0, len(keywords))
	for _, keyword := range keywords {
		if word := strings.TrimSpace(keyword); word != "" {
			clean = append(clean, word)
		}
	}
	return clean
}

const contextRecommendationHelp = "保存用户或宿主明确要求留存的推荐卡片。ORGANIZATION 供团队和企业推荐共用，PERSONAL 用于个人推荐。文件为 JSON 数组，每项包含 name、description、materials；引用的 sourceType、sourceId 来自召回片段的 sourceType、resourceId，有标题或链接时原样填 sourceName、sourceUrl。先筛选相关且有权使用的资料，不能用空数组掩盖召回失败。重试沿用原 request-id、范围、完整数组及顺序。部分卡片写入成功时服务端也可能返回成功，应保留请求标识，回执不确认每张卡片均已保存。保存不创建正式空间、修改资料权限或触发学习。"

func newContextRecommendationSaveCommand(runtime *contextRuntime) *cobra.Command {
	const path = "ec recommendation save"
	const example = "dws ec recommendation save --recommendation-scope ORGANIZATION --request-id card-042 --recommendations-file recommendations.json --dry-run"
	scope := contextRequiredFlag("recommendation-scope", "recommendationScope", "批次范围 ORGANIZATION 或 PERSONAL（必填）")
	scope.Enum = []string{"PERSONAL", "ORGANIZATION"}
	return newContextLeaf(corecmd.Spec{
		Use: "save", Short: "保存已确认的知识空间推荐卡片", Long: contextRecommendationHelp, Example: "  " + example,
		Flags: []corecmd.FlagSpec{
			scope,
			contextRequiredFlag("request-id", "requestId", "本轮保存的唯一标识；显式重试时原样复用（必填）"),
			contextRequiredFlag("recommendations-file", "recommendationsFile", "本地 JSON 文件，0～10 条推荐；每条含名称、描述和 1～50 条资料引用（必填）"),
		},
		Safety:        contract.SafetySpec{Effect: "write", Risk: "medium", Confirmation: "user_required", Idempotency: "idempotent"},
		OutputRollout: output.RolloutUnifiedActive,
		Contract: corecmd.ContractDecl{
			Identity:    contract.ToolIdentitySpec{ProductID: "ec", Name: contextSaveRecommendationsTool, CanonicalPath: "ec." + contextSaveRecommendationsTool, CLIPath: path, PrimaryCLIPath: path},
			Description: contextRecommendationHelp,
			Interface:   contextCompositeInterface("读取本地推荐数组，按当前登录身份提交到 MCP 10780 save_space_recommendations"),
			Parameters: []contract.ParamDecl{
				{Name: "recommendation-scope", Property: "recommendationScope", InterfaceType: "string"},
				{Name: "request-id", Property: "requestId", InterfaceType: "string"},
				{Name: "recommendations-file", Description: "本地 JSON 数组。引用只传 sourceType、sourceId、可选 sourceName 和 sourceUrl"},
			},
			Selection: contract.SelectionSpec{
				AgentSummary: "保存已确认的知识空间推荐卡片",
				UseWhen:      []string{"需要留存按项目或建设目的筛选出的推荐卡片"},
				AvoidWhen:    []string{"创建正式空间用对应的 SPEC 和 ec mkdir；召回失败应保留失败回执"},
				Examples:     []string{example},
			},
			Result: contextResultSpec(
				[]contract.ResultOutcome{contract.ResultOutcomeSuccess, contract.ResultOutcomeFailure},
				map[string]any{
					"requestId":           map[string]any{"description": "本轮保存的幂等请求标识", "type": "string"},
					"recommendationScope": map[string]any{"description": "本次保存使用的批次范围", "type": "string"},
					"submittedCount":      map[string]any{"type": "integer", "description": "提交的推荐数量"},
					"accepted":            map[string]any{"type": "boolean", "description": "MCP 确认本次提交，非空时可能部分保存"},
					"warning":             map[string]any{"description": "服务端没有逐项保存结果时的提示", "type": "string"},
				}),
		},
		Validate: func(cmd *cobra.Command, _ []string) error {
			key, _ := cmd.Flags().GetString("request-id")
			if !contextRecommendationKey.MatchString(strings.TrimSpace(key)) {
				return apperrors.NewValidation("--request-id 必须由 1～128 个字母、数字、下划线或连字符组成")
			}
			return nil
		},
		ResultInvoke: func(c *corecmd.Ctx, args map[string]any) (output.CommandResult, error) {
			recommendations, err := contextReadRecommendations(stringMapValue(args, "recommendationsFile"))
			if err != nil {
				return nil, err
			}
			request := map[string]any{
				"requestId": args["requestId"], "recommendationScope": args["recommendationScope"],
				"recommendations": recommendations,
			}
			wire, err := json.Marshal(request)
			if err != nil || len(wire) > contextRecommendationsMaxBytes {
				return nil, apperrors.NewValidation("推荐写入参数不能超过 128 KiB")
			}
			response := map[string]any{
				"requestId": args["requestId"], "recommendationScope": args["recommendationScope"],
				"submittedCount": len(recommendations),
			}
			if runtime.dryRun() {
				response["tool"], response["executed"] = contextSaveRecommendationsTool, false
				return output.Success(response, output.WithDryRun()), nil
			}
			ctx := c.Command().Context()
			session, err := runtime.session(ctx, contextSourceMCPID, nil)
			if err != nil {
				return nil, err
			}
			if _, err := session.call(ctx, contextSaveRecommendationsTool, request); err != nil {
				return nil, err
			}
			response["accepted"] = true
			if len(recommendations) > 0 {
				response["warning"] = "回执不包含逐项结果，无法确认每张卡片均已保存。"
			}
			return output.Success(response), nil
		},
	})
}

func contextRecommendationReceipt(result transport.ToolCallResult) (map[string]any, error) {
	payload, err := contextBusinessPayload(result)
	if err != nil {
		return nil, err
	}
	if payload["success"] != true || payload["result"] != true {
		return nil, contextManagementResponseError("保存推荐回执缺少可确认的布尔结果")
	}
	return payload, nil
}

type contextRecommendation struct {
	Name        string                          `json:"name"`
	Description string                          `json:"description"`
	Materials   []contextRecommendationMaterial `json:"materials"`
}

type contextRecommendationMaterial struct {
	SourceType string          `json:"sourceType"`
	SourceID   string          `json:"sourceId"`
	SourceName json.RawMessage `json:"sourceName,omitempty"`
	SourceURL  json.RawMessage `json:"sourceUrl,omitempty"`
}

func contextReadRecommendations(path string) ([]contextRecommendation, error) {
	file, err := openContextInput(path)
	if err != nil {
		return nil, apperrors.NewValidation("无法打开 --recommendations-file")
	}
	defer file.Close()
	stat, err := file.Stat()
	if err != nil || !stat.Mode().IsRegular() {
		return nil, apperrors.NewValidation("--recommendations-file 必须是普通文件")
	}
	raw, err := io.ReadAll(io.LimitReader(file, contextRecommendationsMaxBytes+1))
	if err != nil || len(raw) > contextRecommendationsMaxBytes {
		return nil, apperrors.NewValidation("--recommendations-file 无法读取或超过 128 KiB")
	}
	if err := jsonutil.RejectDuplicateObjectKeys(raw); err != nil {
		return nil, apperrors.NewValidation("推荐清单必须是有效的 JSON 数组且不能含有重复字段")
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	var recommendations []contextRecommendation
	if decoder.Decode(&recommendations) != nil || recommendations == nil || len(recommendations) > 10 {
		return nil, apperrors.NewValidation("推荐清单应为 0～10 条、字段符合协议的 JSON 数组")
	}
	for i, recommendation := range recommendations {
		name := contextUTF16Length(strings.TrimSpace(recommendation.Name))
		description := contextUTF16Length(strings.TrimSpace(recommendation.Description))
		if name < 1 || name > 128 || description < 1 || description > 2000 || len(recommendation.Materials) < 1 || len(recommendation.Materials) > 50 {
			return nil, apperrors.NewValidation(fmt.Sprintf("推荐第 %d 项需要 1～128 长度的名称、1～2000 长度的描述和 1～50 条资料引用", i+1))
		}
		for j, material := range recommendation.Materials {
			if !contextValidRecommendationMaterial(material) {
				return nil, apperrors.NewValidation(fmt.Sprintf("推荐第 %d 项的资料引用第 %d 项不符合来源协议", i+1, j+1))
			}
		}
	}
	return recommendations, nil
}

func contextValidRecommendationMaterial(material contextRecommendationMaterial) bool {
	if !slices.Contains(contextMaterialSourceTypes, material.SourceType) || strings.TrimSpace(material.SourceID) == "" {
		return false
	}
	if material.SourceName != nil && !contextRecommendationString(material.SourceName, new(string)) {
		return false
	}
	if material.SourceURL == nil {
		return true
	}
	var link string
	if !contextRecommendationString(material.SourceURL, &link) {
		return false
	}
	parsed, err := url.Parse(link)
	return err == nil && parsed.Hostname() != "" && parsed.User == nil &&
		(parsed.Scheme == "http" || parsed.Scheme == "https" || parsed.Scheme == "dingtalk")
}

func contextRecommendationString(raw json.RawMessage, value *string) bool {
	return len(raw) > 0 && raw[0] == '"' && json.Unmarshal(raw, value) == nil
}

func contextUTF16Length(value string) int {
	return len(utf16.Encode([]rune(value)))
}
