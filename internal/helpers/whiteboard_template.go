// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package helpers

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd/contract"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
	whiteboardcore "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/whiteboard"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/pkg/edition"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/pkg/paging"
	"github.com/spf13/cobra"
)

func newWhiteboardTemplateCommand() *cobra.Command {
	root := newDeepGroupCommand(&cobra.Command{
		Use: "template", Short: "独立白板模板管理", RunE: groupRunE,
	})
	personal := newDeepGroupCommand(&cobra.Command{
		Use: "personal", Short: "个人独立白板模板", RunE: groupRunE,
	})
	team := newDeepGroupCommand(&cobra.Command{
		Use: "team", Short: "团队独立白板模板", RunE: groupRunE,
	})
	public := newDeepGroupCommand(&cobra.Command{
		Use: "public", Short: "公共独立白板模板", RunE: groupRunE,
	})
	personal.AddCommand(
		newWhiteboardTemplateSaveCommand(whiteboardcore.TemplateScopePersonal),
		newWhiteboardTemplateListCommand(whiteboardcore.TemplateScopePersonal),
		newWhiteboardTemplateCreateCommand(whiteboardcore.TemplateScopePersonal),
	)
	team.AddCommand(
		newWhiteboardTemplateSaveCommand(whiteboardcore.TemplateScopeTeam),
		newWhiteboardTemplateListCommand(whiteboardcore.TemplateScopeTeam),
		newWhiteboardTemplateCreateCommand(whiteboardcore.TemplateScopeTeam),
	)
	public.AddCommand(
		newWhiteboardTemplateListCommand(whiteboardcore.TemplateScopePublic),
		newWhiteboardTemplateCreateCommand(whiteboardcore.TemplateScopePublic),
	)
	root.AddCommand(personal, team, public)
	return root
}

func newWhiteboardTemplateSaveCommand(scope whiteboardcore.TemplateScope) *cobra.Command {
	tool := whiteboardcore.PersonalTemplateSaveTool
	if scope == whiteboardcore.TemplateScopeTeam {
		tool = whiteboardcore.TeamTemplateSaveTool
	}
	path := "whiteboard template " + string(scope) + " save"
	spec := LeafSpec{
		Use: "save", Short: "保存独立白板为" + whiteboardTemplateScopeLabel(scope) + "模板",
		Long:    "将一份独立 .adraw 白板保存为" + whiteboardTemplateScopeLabel(scope) + "模板。类型固定为 DRAW(9)，不支持文档内嵌白板。执行前先预览并取得用户确认。",
		Example: "  dws " + path + " --node <WHITEBOARD_NODE_ID> --name \"项目复盘模板\" --request-id wb-tpl-save-001 --format json",
		Server:  whiteboardServerID, Tool: tool, OutputRollout: output.RolloutUnifiedActive,
		Flags: []LeafFlag{
			{Name: "node", Usage: "源独立白板节点 ID/URL（必填）", Bind: "sourceNodeId", Required: true, MarkRequired: true, Trim: true},
			{Name: "name", Usage: "模板名称（必填，允许重名）", Bind: "name", Required: true, MarkRequired: true, Trim: true},
			{Name: "language", Usage: "模板语言，如 zh_CN、en_US；未传或空白默认 zh_CN", Bind: "language", Default: "zh_CN", ArgDefault: "zh_CN", Transform: func(raw string) (any, error) {
				value := strings.TrimSpace(raw)
				if value == "" {
					value = "zh_CN"
				}
				return value, nil
			}},
			{Name: "request-id", Usage: "1-128 字符稳定幂等请求 ID（必填）", Bind: "requestId", Required: true, MarkRequired: true, Trim: true, Transform: validateWhiteboardTemplateRequestID},
		},
		Safety: contract.SafetySpec{Effect: "write", Risk: "medium", Confirmation: "user_required", Idempotency: "idempotent"},
		Contract: LeafContract{
			Identity:    contract.ToolIdentitySpec{ProductID: "whiteboard", Name: tool, CanonicalPath: "whiteboard." + tool, CLIPath: path, PrimaryCLIPath: path},
			Description: "经用户确认后把独立白板保存为" + whiteboardTemplateScopeLabel(scope) + "模板",
			DryRun:      &contract.DryRunSpec{PreviewKind: contract.DryRunPreviewRequest, RemoteReads: true},
			Interface:   whiteboardTemplateCompositeInterface(tool),
			Selection:   whiteboardTemplateSaveSelection(scope, path),
			Parameters: []contract.ParamDecl{
				{Name: "node", Property: "sourceNodeId", Required: boolPtr(true)},
				{Name: "name", Property: "name", Required: boolPtr(true)},
				{Name: "language", Property: "language", Required: boolPtr(false)},
				{Name: "request-id", Property: "requestId", Required: boolPtr(true)},
			},
			Result: whiteboardTemplateSaveResultSpec(),
		},
		ResultCall: whiteboardTemplateResultCall,
	}
	if scope == whiteboardcore.TemplateScopeTeam {
		spec.Flags = append(spec.Flags, LeafFlag{Name: "template-workspace", Usage: "目标团队知识库加密 ID；未传默认源白板所属知识库，需要目标知识库编辑权限", Bind: "templateWorkspaceId", Trim: true, OmitEmpty: true})
		spec.Contract.Parameters = append(spec.Contract.Parameters, contract.ParamDecl{Name: "template-workspace", Property: "templateWorkspaceId", Required: boolPtr(false)})
	}
	return NewLeafCommand(spec)
}

func newWhiteboardTemplateListCommand(scope whiteboardcore.TemplateScope) *cobra.Command {
	tool := whiteboardcore.PersonalTemplateListTool
	if scope == whiteboardcore.TemplateScopeTeam {
		tool = whiteboardcore.TeamTemplateListTool
	} else if scope == whiteboardcore.TemplateScopePublic {
		tool = whiteboardcore.PublicTemplateListTool
	}
	path := "whiteboard template " + string(scope) + " list"
	flags := []LeafFlag{
		// Preserve an explicit unfiltered query on the wire instead of
		// silently dropping the caller's empty string.
		{Name: "query", Usage: "可选模板名称关键词；提供时在当前 scope 内搜索", Bind: "query", Trim: true},
		{Name: "limit", Usage: "单页返回数量，默认 20，最大 50", Kind: LeafInt, Bind: "maxResults", Default: "20", ArgDefault: "20"},
		{Name: "cursor", Usage: "分页游标；首次不传，续页原样回填 next_token", Bind: "nextCursor", Trim: true, OmitEmpty: true},
		{Name: "page-all", Usage: "有界读取全部分页，返回 complete、stopReason、warnings", Kind: LeafBool, Bind: "pageAll"},
		{Name: "max-pages", Usage: "--page-all 最大页数，默认 10，最大 100", Kind: LeafInt, Bind: "maxPages", Default: "10", ArgDefault: "10"},
	}
	params := []contract.ParamDecl{
		{Name: "query", Property: "query", Required: boolPtr(false)},
		{Name: "limit", Property: "maxResults", Required: boolPtr(false)},
		{Name: "cursor", Property: "nextCursor", Required: boolPtr(false)},
		{Name: "page-all", Required: boolPtr(false)},
		{Name: "max-pages", Required: boolPtr(false)},
	}
	if scope == whiteboardcore.TemplateScopeTeam {
		flags = append([]LeafFlag{{Name: "template-workspace", Usage: "团队模板所属 Workspace ID（必填）", Bind: "templateWorkspaceId", Required: true, MarkRequired: true, Trim: true}}, flags...)
		params = append([]contract.ParamDecl{{Name: "template-workspace", Property: "templateWorkspaceId", Required: boolPtr(true)}}, params...)
	}
	return NewLeafCommand(LeafSpec{
		Use: "list", Short: "查询" + whiteboardTemplateScopeLabel(scope) + "独立白板模板",
		Long:    "分页列出" + whiteboardTemplateScopeLabel(scope) + "独立白板模板；提供 --query 时在相同 scope 内按名称搜索，不跨 scope 回退。",
		Example: "  dws " + path + whiteboardTemplateWorkspaceExample(scope) + " --limit 20 --format json",
		Server:  whiteboardServerID, Tool: tool, OutputRollout: output.RolloutUnifiedActive,
		Flags:    flags,
		Safety:   contract.SafetySpec{Effect: "read", Risk: "low", Confirmation: "not_required", Idempotency: "idempotent"},
		Validate: validateWhiteboardTemplateList,
		Contract: LeafContract{
			Identity:    contract.ToolIdentitySpec{ProductID: "whiteboard", Name: tool, CanonicalPath: "whiteboard." + tool, CLIPath: path, PrimaryCLIPath: path},
			Description: "分页查询" + whiteboardTemplateScopeLabel(scope) + "独立白板模板",
			Interface:   whiteboardTemplateCompositeInterface(tool),
			Selection:   whiteboardTemplateListSelection(scope, path),
			Parameters:  params,
			Result:      whiteboardTemplateListResultSpec(),
			Pagination:  &contract.PaginationSpec{Kind: contract.PaginationKindCursor, CursorParameter: "cursor"},
		},
		ResultCall: whiteboardTemplateResultCall,
	})
}

func newWhiteboardTemplateCreateCommand(scope whiteboardcore.TemplateScope) *cobra.Command {
	tool := whiteboardcore.PersonalTemplateCreateTool
	if scope == whiteboardcore.TemplateScopeTeam {
		tool = whiteboardcore.TeamTemplateCreateTool
	} else if scope == whiteboardcore.TemplateScopePublic {
		tool = whiteboardcore.PublicTemplateCreateTool
	}
	path := "whiteboard template " + string(scope) + " create"
	flags := []LeafFlag{
		{Name: "template-id", Usage: "白板模板稳定 ID（必填）", Bind: "templateId", Required: true, MarkRequired: true, Trim: true},
		{Name: "name", Usage: "新白板名称；未提供时使用模板标题", Bind: "name", Trim: true, OmitEmpty: true},
		{Name: "folder", Usage: "新白板目标文件夹节点 ID/URL", Bind: "folderId", Trim: true, OmitEmpty: true},
		{Name: "workspace", Usage: "新白板目标知识库 ID/URL", Bind: "workspaceId", Trim: true, OmitEmpty: true},
		{Name: "request-id", Usage: "1-128 字符稳定幂等请求 ID（必填）", Bind: "requestId", Required: true, MarkRequired: true, Trim: true, Transform: validateWhiteboardTemplateRequestID},
	}
	params := []contract.ParamDecl{
		{Name: "template-id", Property: "templateId", Required: boolPtr(true)},
		{Name: "name", Property: "name", Required: boolPtr(false)},
		{Name: "folder", Property: "folderId", Required: boolPtr(false)},
		{Name: "workspace", Property: "workspaceId", Required: boolPtr(false)},
		{Name: "request-id", Property: "requestId", Required: boolPtr(true)},
	}
	if scope == whiteboardcore.TemplateScopeTeam {
		flags = append([]LeafFlag{{Name: "template-workspace", Usage: "团队模板所属 Workspace ID（必填）", Bind: "templateWorkspaceId", Required: true, MarkRequired: true, Trim: true}}, flags...)
		params = append([]contract.ParamDecl{{Name: "template-workspace", Property: "templateWorkspaceId", Required: boolPtr(true)}}, params...)
	}
	return NewLeafCommand(LeafSpec{
		Use: "create", Short: "从" + whiteboardTemplateScopeLabel(scope) + "模板创建独立白板",
		Long:    "从指定" + whiteboardTemplateScopeLabel(scope) + " DRAW(9) 模板幂等创建独立 .adraw 白板；不会回退到其他 scope。",
		Example: "  dws " + path + whiteboardTemplateWorkspaceExample(scope) + " --template-id <TEMPLATE_ID> --name \"项目复盘\" --request-id wb-tpl-create-001 --format json",
		Server:  whiteboardServerID, Tool: tool, OutputRollout: output.RolloutUnifiedActive,
		Flags:       flags,
		Constraints: []LeafConstraint{{Kind: LeafMutuallyExclusive, Flags: []string{"folder", "workspace"}}},
		Safety:      contract.SafetySpec{Effect: "write", Risk: "medium", Confirmation: "not_required", Idempotency: "idempotent"},
		Contract: LeafContract{
			Identity:    contract.ToolIdentitySpec{ProductID: "whiteboard", Name: tool, CanonicalPath: "whiteboard." + tool, CLIPath: path, PrimaryCLIPath: path},
			Description: "从" + whiteboardTemplateScopeLabel(scope) + "模板幂等创建独立白板",
			DryRun:      &contract.DryRunSpec{PreviewKind: contract.DryRunPreviewRequest, RemoteReads: true},
			Interface:   whiteboardTemplateCompositeInterface(tool),
			Selection:   whiteboardTemplateCreateSelection(scope, path),
			Parameters:  params,
			Result:      whiteboardTemplateCreateResultSpec(),
		},
		ResultCall: whiteboardTemplateResultCall,
	})
}

func whiteboardTemplateSaveSelection(scope whiteboardcore.TemplateScope, path string) contract.SelectionSpec {
	selection := contract.SelectionSpec{
		AgentSummary: "把已有独立白板保存为个人模板；用户未指定共享范围时默认保存到个人模板库",
		UseWhen: []string{
			"用户明确要保存为个人、我的模板，或只说保存为白板模板且没有团队、知识库或共享范围要求时",
		},
		AvoidWhen: []string{
			"用户要求保存为团队或知识库模板时使用 team save；公共模板中心不支持用户保存；文档内嵌白板不支持直接保存模板",
		},
		Examples: []string{"dws " + path + " --node <WHITEBOARD_NODE_ID> --name \"项目复盘模板\" --request-id wb-tpl-save-001 --format json"},
	}
	if scope == whiteboardcore.TemplateScopeTeam {
		selection.AgentSummary = "把已有独立白板保存为指定团队知识库中的共享模板"
		selection.UseWhen = []string{
			"用户明确要保存为团队模板、知识库模板或供团队共享的白板模板时；可指定目标 template-workspace，未指定则使用源白板所属知识库",
		}
		selection.AvoidWhen = []string{
			"用户要保存为个人或我的模板，或没有团队共享意图时使用 personal save；公共模板中心不支持用户保存；文档内嵌白板不支持直接保存模板",
		}
	}
	return selection
}

func whiteboardTemplateListSelection(scope whiteboardcore.TemplateScope, path string) contract.SelectionSpec {
	example := "dws " + path + whiteboardTemplateWorkspaceExample(scope) + " --limit 20 --format json"
	switch scope {
	case whiteboardcore.TemplateScopeTeam:
		return contract.SelectionSpec{
			AgentSummary: "浏览或搜索指定团队知识库中的共享白板模板",
			UseWhen: []string{
				"用户明确要查团队模板、知识库模板或某个团队空间共享的白板模板，并能确定模板所属 template-workspace 时",
			},
			AvoidWhen: []string{
				"查我的模板使用 personal list；查模板中心、公共或官方模板使用 public list；目标白板要创建到某知识库不能反推模板属于团队 scope",
			},
			Examples: []string{example},
		}
	case whiteboardcore.TemplateScopePublic:
		return contract.SelectionSpec{
			AgentSummary: "浏览或搜索模板中心面向所有用户提供的公共白板模板",
			UseWhen: []string{
				"用户要查模板中心、公共、官方或推荐白板模板；用户泛指查找可用白板模板且没有个人或团队来源限定时，也从公共模板中心查询",
			},
			AvoidWhen: []string{
				"查我的、个人或自己保存的模板使用 personal list；查指定团队知识库的共享模板使用 team list；公共模板不支持保存",
			},
			Examples: []string{example},
		}
	default:
		return contract.SelectionSpec{
			AgentSummary: "浏览或搜索当前用户自己保存的个人白板模板",
			UseWhen: []string{
				"用户明确要查个人、我的模板或自己保存的白板模板时",
			},
			AvoidWhen: []string{
				"查团队或知识库共享模板使用 team list；查模板中心、公共、官方、推荐模板，或没有来源限定地查找可用模板时使用 public list",
			},
			Examples: []string{example},
		}
	}
}

func whiteboardTemplateCreateSelection(scope whiteboardcore.TemplateScope, path string) contract.SelectionSpec {
	example := "dws " + path + whiteboardTemplateWorkspaceExample(scope) + " --template-id <TEMPLATE_ID> --name \"项目复盘\" --request-id wb-tpl-create-001 --format json"
	commonAvoid := "只有 templateId 而不知道来源时先确认模板来自个人、团队知识库还是公共模板中心；新白板的目标 folder/workspace 不代表模板 scope；创建空白白板使用普通文件创建"
	switch scope {
	case whiteboardcore.TemplateScopeTeam:
		return contract.SelectionSpec{
			AgentSummary: "使用已确认属于指定团队知识库的模板创建独立白板",
			UseWhen: []string{
				"templateId 来自 team list，或用户明确说明它是某个团队知识库的模板，并且能够沿用同一个 template-workspace 时",
			},
			AvoidWhen: []string{commonAvoid + "；个人模板使用 personal create，模板中心公共模板使用 public create"},
			Examples:  []string{example},
		}
	case whiteboardcore.TemplateScopePublic:
		return contract.SelectionSpec{
			AgentSummary: "使用已确认来自模板中心的公共模板创建独立白板",
			UseWhen: []string{
				"templateId 来自 public list、模板中心，或用户明确说明它是公共、官方或推荐模板时",
			},
			AvoidWhen: []string{commonAvoid + "；个人模板使用 personal create，团队知识库模板使用 team create"},
			Examples:  []string{example},
		}
	default:
		return contract.SelectionSpec{
			AgentSummary: "使用已确认属于当前用户的个人模板创建独立白板",
			UseWhen: []string{
				"templateId 来自 personal list，或用户明确说明它是个人、我的或自己保存的模板时",
			},
			AvoidWhen: []string{commonAvoid + "；团队知识库模板使用 team create，模板中心公共模板使用 public create"},
			Examples:  []string{example},
		}
	}
}

func whiteboardTemplateScopeLabel(scope whiteboardcore.TemplateScope) string {
	if scope == whiteboardcore.TemplateScopeTeam {
		return "团队"
	}
	if scope == whiteboardcore.TemplateScopePublic {
		return "公共"
	}
	return "个人"
}

func whiteboardTemplateWorkspaceExample(scope whiteboardcore.TemplateScope) string {
	if scope == whiteboardcore.TemplateScopeTeam {
		return " --template-workspace <TEAM_WORKSPACE_ID>"
	}
	return ""
}

func whiteboardTemplateCompositeInterface(tool string) *contract.InterfaceSpec {
	return &contract.InterfaceSpec{Mode: contract.InterfaceModeComposite, Availability: contract.InterfaceAvailable,
		Reason: "CLI 固定白板类型和模板 scope，执行 dry-run/分页/回执校验后调用 whiteboard 服务的 " + tool}
}

func validateWhiteboardTemplateRequestID(raw string) (any, error) {
	raw = strings.TrimSpace(raw)
	if err := whiteboardcore.ValidateTemplateRequestID(raw); err != nil {
		return nil, err
	}
	return raw, nil
}

func validateWhiteboardTemplateList(cmd *cobra.Command, _ []string) error {
	limit, _ := cmd.Flags().GetInt("limit")
	if err := whiteboardcore.ValidateTemplatePageSize(limit); err != nil {
		return err
	}
	cursor, _ := cmd.Flags().GetString("cursor")
	if err := whiteboardcore.ValidateTemplateCursor(cursor); err != nil {
		return err
	}
	maxPages, _ := cmd.Flags().GetInt("max-pages")
	if err := whiteboardcore.ValidateTemplateMaxPages(maxPages); err != nil {
		return err
	}
	if cmd.Flags().Changed("max-pages") {
		pageAll, _ := cmd.Flags().GetBool("page-all")
		if !pageAll {
			return fmt.Errorf("--max-pages 只能与 --page-all 一起使用")
		}
	}
	return nil
}

func whiteboardTemplateResultCall(cmd *cobra.Command, tool string, args map[string]any) (output.CommandResult, error) {
	if tool == whiteboardcore.PersonalTemplateListTool || tool == whiteboardcore.TeamTemplateListTool || tool == whiteboardcore.PublicTemplateListTool {
		return callWhiteboardTemplateListResult(cmd, tool, args)
	}
	callArgs := cloneWhiteboardTemplateArgs(args)
	if deps.Caller.DryRun() {
		callArgs["dryRun"] = true
		response, err := callWhiteboardTemplatePreview(cmd, tool, callArgs)
		if err != nil {
			return nil, err
		}
		result := unwrapWhiteboardResult(response)
		if result == nil {
			return nil, invalidWhiteboardTemplateResult(tool, whiteboardTemplateDiagnostic(fmt.Errorf("dry-run response must be an object"), response, result))
		}
		if executed, present := result["executed"]; !present || executed != false {
			return nil, invalidWhiteboardTemplateResult(tool, whiteboardTemplateDiagnostic(fmt.Errorf("dry-run response executed must be present and false"), response, result))
		}
		if err := validateWhiteboardTemplateDryRunResult(result, args, tool); err != nil {
			return nil, invalidWhiteboardTemplateResult(tool, whiteboardTemplateDiagnostic(err, response, result))
		}
		return output.Success(result, output.WithDryRun()), nil
	}
	response, err := callWhiteboardToolResult(cmd, tool, callArgs)
	if err != nil {
		return nil, err
	}
	result := unwrapWhiteboardResult(response)
	switch tool {
	case whiteboardcore.PersonalTemplateSaveTool, whiteboardcore.TeamTemplateSaveTool:
		if err := validateWhiteboardTemplateSaveResult(result, args, tool); err != nil {
			return nil, invalidWhiteboardTemplateResult(tool, err)
		}
	case whiteboardcore.PersonalTemplateCreateTool, whiteboardcore.TeamTemplateCreateTool, whiteboardcore.PublicTemplateCreateTool:
		if err := validateStandaloneWhiteboardCreateResponse(response, whiteboardString(args["requestId"])); err != nil {
			return nil, err
		}
		if err := validateWhiteboardTemplateCreateResult(result, args, tool); err != nil {
			return nil, invalidWhiteboardTemplateResult(tool, err)
		}
	}
	return output.Success(result), nil
}

func validateWhiteboardTemplateDryRunResult(result map[string]any, args map[string]any, tool string) error {
	if err := requireWhiteboardTemplateType(result["resourceType"], result["type"]); err != nil {
		return err
	}
	wantScope := whiteboardTemplateScopeForTool(tool)
	gotScope := strings.TrimSpace(whiteboardString(result["scope"]))
	if tool == whiteboardcore.PersonalTemplateCreateTool || tool == whiteboardcore.TeamTemplateCreateTool || tool == whiteboardcore.PublicTemplateCreateTool {
		gotScope = strings.TrimSpace(whiteboardString(result["templateScope"]))
	}
	if gotScope != wantScope {
		return fmt.Errorf("dry-run scope %q does not match %q", gotScope, wantScope)
	}
	if wantScope == "team" {
		got := strings.TrimSpace(whiteboardString(result["templateWorkspaceId"]))
		want := strings.TrimSpace(whiteboardString(args["templateWorkspaceId"]))
		// Omitted team-save destination defaults to the source; explicit destinations must match.
		if got == "" || (want != "" && got != want) {
			return fmt.Errorf("dry-run templateWorkspaceId %q does not match the request", got)
		}
	}
	return nil
}

func callWhiteboardTemplateListResult(cmd *cobra.Command, tool string, args map[string]any) (output.CommandResult, error) {
	pageAll, _ := args["pageAll"].(bool)
	maxPages := whiteboardTemplateInt(args["maxPages"], 10)
	cursor := strings.TrimSpace(whiteboardString(args["nextCursor"]))
	result := paging.FetchAll(cmd.Context(), func(ctx context.Context, cursor string) (paging.Page, error) {
		request := cloneWhiteboardTemplateArgs(args)
		delete(request, "pageAll")
		delete(request, "maxPages")
		if cursor == "" {
			delete(request, "nextCursor")
		} else {
			request["nextCursor"] = cursor
		}
		text, err := callMCPToolReturnTextOnServer(ctx, whiteboardServerID, tool, request)
		if err != nil {
			return paging.Page{}, err
		}
		response, err := decodeWhiteboardToolResult(tool, text)
		if err != nil {
			return paging.Page{}, err
		}
		items, next, more, err := validateWhiteboardTemplatePage(unwrapWhiteboardResult(response), tool, args)
		if err != nil {
			return paging.Page{}, invalidWhiteboardTemplateResult(tool, err)
		}
		return paging.Page{Records: items, NextCursor: next, Exhausted: !more}, nil
	}, paging.Options{InitialCursor: cursor, SinglePage: !pageAll, PageLimit: maxPages})
	operation := whiteboardServerID + "/" + tool
	switch result.StopReason {
	case paging.StopPageLimit:
		result.Err = apperrors.NewAPI(fmt.Sprintf("白板模板在 --max-pages=%d 内未耗尽", maxPages),
			apperrors.WithOperation(operation), apperrors.WithFailureStage("pagination"),
			apperrors.WithReason("page_limit_reached"), apperrors.WithCause(result.Err))
	case paging.StopCursorCycle:
		result.Err = apperrors.NewAPI("白板模板分页游标形成循环",
			apperrors.WithOperation(operation), apperrors.WithFailureStage("pagination"),
			apperrors.WithReason("cyclic_cursor"), apperrors.WithCause(result.Err))
	case paging.StopEmptyPages:
		result.Err = invalidWhiteboardTemplateResult(tool, apperrors.NewAPI("白板模板连续返回空页，无法确认分页结束",
			apperrors.WithOperation(operation), apperrors.WithFailureStage("pagination"),
			apperrors.WithReason(string(result.StopReason)), apperrors.WithExecutionStarted(true)))
	default:
		result.Err = PagingError(result, operation)
	}
	data := map[string]any{"scope": whiteboardTemplateScopeForTool(tool), "templates": result.Records}
	if query := strings.TrimSpace(whiteboardString(args["query"])); query != "" {
		data["query"] = query
	}
	AddPagingOutcome(data, result)
	if result.Err != nil {
		if result.Pages == 0 {
			return nil, result.Err
		}
		if result.LastCursor != "" {
			data["retryCursor"] = result.LastCursor
		}
		return nil, PagedFailureForCommand(cmd, result.Err, data)
	}
	return output.Success(data, output.WithMeta(PagingMeta(result))), nil
}

func validateWhiteboardTemplatePage(result map[string]any, tool string, args map[string]any) ([]any, string, bool, error) {
	if result == nil {
		return nil, "", false, fmt.Errorf("response result must be an object")
	}
	rawItems, ok := result["templates"]
	if !ok {
		rawItems = result["items"]
	}
	items, ok := rawItems.([]any)
	if !ok {
		return nil, "", false, fmt.Errorf("response templates must be an array")
	}
	scope := whiteboardTemplateScopeForTool(tool)
	wantWorkspace := strings.TrimSpace(whiteboardString(args["templateWorkspaceId"]))
	for i, raw := range items {
		item, ok := raw.(map[string]any)
		if !ok {
			return nil, "", false, fmt.Errorf("templates[%d] must be an object", i)
		}
		if strings.TrimSpace(whiteboardString(item["templateId"])) == "" {
			return nil, "", false, fmt.Errorf("templates[%d] missing templateId", i)
		}
		if err := requireWhiteboardTemplateType(item["resourceType"], item["type"]); err != nil {
			return nil, "", false, fmt.Errorf("templates[%d]: %w", i, err)
		}
		if got := strings.TrimSpace(whiteboardString(item["scope"])); got != "" && got != scope {
			return nil, "", false, fmt.Errorf("templates[%d] scope %q does not match %q", i, got, scope)
		}
		if scope == "team" {
			got := strings.TrimSpace(whiteboardString(item["templateWorkspaceId"]))
			if got != "" && got != wantWorkspace {
				return nil, "", false, fmt.Errorf("templates[%d] workspace %q does not match request", i, got)
			}
		}
	}
	next := strings.TrimSpace(whiteboardString(result["nextCursor"]))
	hasMore, known := result["hasMore"].(bool)
	if !known || (!hasMore && next != "") {
		return nil, "", false, fmt.Errorf("invalid template pagination")
	}
	if hasMore && next == "" {
		return nil, "", false, fmt.Errorf("hasMore=true requires nextCursor")
	}
	return items, next, hasMore, nil
}

func validateWhiteboardTemplateSaveResult(result map[string]any, args map[string]any, tool string) error {
	if result == nil {
		return fmt.Errorf("response result must be an object")
	}
	if strings.TrimSpace(whiteboardString(result["templateId"])) == "" {
		return fmt.Errorf("response missing templateId")
	}
	if got, want := strings.TrimSpace(whiteboardString(result["requestId"])), strings.TrimSpace(whiteboardString(args["requestId"])); got == "" || got != want {
		return fmt.Errorf("response requestId %q does not match request %q", got, want)
	}
	if err := requireWhiteboardTemplateType(result["resourceType"], result["type"]); err != nil {
		return err
	}
	wantScope := whiteboardTemplateScopeForTool(tool)
	if got := strings.TrimSpace(whiteboardString(result["scope"])); got != wantScope {
		return fmt.Errorf("response scope %q does not match %q", got, wantScope)
	}
	if wantScope == "team" && strings.TrimSpace(whiteboardString(result["templateWorkspaceId"])) == "" {
		return fmt.Errorf("team save response missing templateWorkspaceId")
	}
	if wantScope == "team" {
		want := strings.TrimSpace(whiteboardString(args["templateWorkspaceId"]))
		got := strings.TrimSpace(whiteboardString(result["templateWorkspaceId"]))
		if want != "" && got != want {
			return fmt.Errorf("response templateWorkspaceId %q does not match request %q", got, want)
		}
	}
	return nil
}

func validateWhiteboardTemplateCreateResult(result map[string]any, args map[string]any, tool string) error {
	if result == nil {
		return fmt.Errorf("response result must be an object")
	}
	if got, want := strings.TrimSpace(whiteboardString(result["templateId"])), strings.TrimSpace(whiteboardString(args["templateId"])); got == "" || got != want {
		return fmt.Errorf("response templateId %q does not match request %q", got, want)
	}
	if err := requireWhiteboardTemplateType(result["resourceType"], result["type"]); err != nil {
		return err
	}
	wantScope := whiteboardTemplateScopeForTool(tool)
	if got := strings.TrimSpace(whiteboardString(result["templateScope"])); got != wantScope {
		return fmt.Errorf("response templateScope %q does not match %q", got, wantScope)
	}
	if wantScope == "team" {
		got := strings.TrimSpace(whiteboardString(result["templateWorkspaceId"]))
		want := strings.TrimSpace(whiteboardString(args["templateWorkspaceId"]))
		if got == "" || got != want {
			return fmt.Errorf("response templateWorkspaceId %q does not match request %q", got, want)
		}
	}
	if raw, exists := result["verified"]; exists {
		verified, ok := raw.(bool)
		if !ok || !verified {
			return fmt.Errorf("verified must be true when present")
		}
	}
	return nil
}

func requireWhiteboardTemplateType(values ...any) error {
	for _, raw := range values {
		if raw == nil {
			continue
		}
		if whiteboardTemplateInt(raw, -1) == whiteboardcore.TemplateType {
			return nil
		}
		return fmt.Errorf("resourceType must be %d", whiteboardcore.TemplateType)
	}
	return fmt.Errorf("response missing resourceType")
}

func whiteboardTemplateInt(value any, fallback int) int {
	switch typed := value.(type) {
	case int:
		return typed
	case float64:
		return int(typed)
	case json.Number:
		parsed, err := strconv.Atoi(typed.String())
		if err == nil {
			return parsed
		}
	case string:
		parsed, err := strconv.Atoi(strings.TrimSpace(typed))
		if err == nil {
			return parsed
		}
	}
	return fallback
}

func whiteboardTemplateScopeForTool(tool string) string {
	if tool == whiteboardcore.TeamTemplateSaveTool || tool == whiteboardcore.TeamTemplateListTool || tool == whiteboardcore.TeamTemplateCreateTool {
		return "team"
	}
	if tool == whiteboardcore.PublicTemplateListTool || tool == whiteboardcore.PublicTemplateCreateTool {
		return "public"
	}
	return "personal"
}

func cloneWhiteboardTemplateArgs(args map[string]any) map[string]any {
	copy := make(map[string]any, len(args))
	for key, value := range args {
		copy[key] = value
	}
	return copy
}

// Report only known field types, never raw payloads, board content or credentials.
func whiteboardTemplateDiagnostic(err error, response, result map[string]any) error {
	return fmt.Errorf("%w; response types: result=%T resultJson=%T data=%T; business types: executed=%T dryRun=%T scope=%T resourceType=%T success=%T", err,
		response["result"], response["resultJson"], response["data"],
		result["executed"], result["dryRun"], result["scope"], result["resourceType"], result["success"])
}

func invalidWhiteboardTemplateResult(tool string, err error) error {
	return &CLIError{Code: CodeMCPToolError, Message: "白板模板服务返回了不符合约定的结果",
		Suggestion: "不要跨个人、团队或公共 scope 重试；保留 request-id、响应和 trace 信息排查",
		Operation:  whiteboardServerID + "/" + tool, Cause: err}
}

func whiteboardTemplateSaveResultSpec() *contract.ResultSpec {
	return &contract.ResultSpec{
		Outcomes:       []contract.ResultOutcome{contract.ResultOutcomeSuccess, contract.ResultOutcomeFailure},
		DataSchema:     json.RawMessage(`{"type":"object","description":"独立白板保存模板结果","properties":{"templateId":{"type":"string","description":"新模板稳定 ID"},"name":{"type":"string","description":"模板名称"},"scope":{"type":"string","description":"模板所有权域"},"templateWorkspaceId":{"type":"string","description":"团队模板所属 Workspace ID"},"resourceType":{"type":"integer","description":"固定为独立白板模板类型 9"},"sourceNodeId":{"type":"string","description":"源独立白板节点 ID"},"requestId":{"type":"string","description":"服务端回显的幂等请求 ID"},"idempotentReplay":{"type":"boolean","description":"是否命中幂等重放"}},"required":["templateId","scope","resourceType","requestId"],"additionalProperties":true}`),
		SensitivePaths: []string{"templateId", "templateWorkspaceId", "sourceNodeId", "requestId"},
	}
}

func whiteboardTemplateListResultSpec() *contract.ResultSpec {
	return &contract.ResultSpec{
		Outcomes:       []contract.ResultOutcome{contract.ResultOutcomeSuccess, contract.ResultOutcomeFailure},
		DataSchema:     json.RawMessage(`{"type":"object","description":"独立白板模板查询结果；续页信息位于 meta.pagination","properties":{"complete":{"type":"boolean","description":"当前范围是否完整"},"stopReason":{"type":"string","description":"停止翻页的原因"},"warnings":{"type":"array","description":"分页提示","items":{"type":"string","description":"提示信息"}},"scope":{"type":"string","description":"模板所有权域"},"query":{"type":"string","description":"本次名称搜索关键词"},"templates":{"type":"array","description":"白板模板列表","items":{"type":"object","description":"白板模板摘要","properties":{"templateId":{"type":"string","description":"模板稳定 ID"},"name":{"type":"string","description":"模板名称"},"description":{"type":"string","description":"模板描述"},"coverUrl":{"type":"string","description":"模板封面 URL"},"scope":{"type":"string","description":"模板所有权域"},"templateWorkspaceId":{"type":"string","description":"团队模板所属 Workspace ID"},"resourceType":{"type":"integer","description":"固定为独立白板模板类型 9"}},"required":["templateId","resourceType"],"additionalProperties":true}}},"required":["scope","templates"],"additionalProperties":true}`),
		SensitivePaths: []string{"templates.templateId", "templates.templateWorkspaceId"},
	}
}

func whiteboardTemplateCreateResultSpec() *contract.ResultSpec {
	return &contract.ResultSpec{
		Outcomes: []contract.ResultOutcome{contract.ResultOutcomeSuccess, contract.ResultOutcomeFailure},
		DataSchema: json.RawMessage(`{
			"type":"object",
			"description":"从固定所有权域模板幂等创建独立白板的结果",
			"properties":{
				"templateId":{"type":"string","description":"实际使用的模板稳定 ID"},
				"templateScope":{"type":"string","description":"模板所有权域，personal、team 或 public"},
				"templateWorkspaceId":{"type":"string","description":"团队模板所属 Workspace ID"},
				"resourceType":{"type":"integer","description":"模板资源类型，固定为独立白板 9"},
				"verified":{"type":"boolean","description":"服务端是否完成 scope、类型和 Workspace 校验"},
				"nodeId":{"type":"string","description":"新建独立白板节点 ID"},
				"folderId":{"type":"string","description":"实际父目录 ID"},
				"name":{"type":"string","description":"白板名称"},
				"docUrl":{"type":"string","description":"桌面端访问链接"},
				"mobileUrl":{"type":"string","description":"移动端访问链接"},
				"contentType":{"type":"string","description":"网关投影该字段时固定为 WBD"},
				"extension":{"type":"string","description":"白板扩展名，通常为 adraw"},
				"status":{"type":"string","description":"创建状态"},
				"initializationMode":{"type":"string","description":"初始化方式"},
				"revision":{"type":"integer","description":"初始白板 revision"},
				"requestId":{"type":"string","description":"服务端回显的请求幂等 ID"},
				"idempotentReplay":{"type":"boolean","description":"是否命中幂等重放"},
				"requestMatched":{"type":"boolean","description":"历史幂等请求是否与本次参数一致"},
				"message":{"type":"string","description":"服务端结果说明"}
			},
			"required":["templateId","templateScope","resourceType","requestId","nodeId","revision"],
			"additionalProperties":true
		}`),
		SensitivePaths: []string{"templateId", "templateWorkspaceId", "nodeId", "folderId"},
	}
}

func callWhiteboardTemplatePreview(cmd *cobra.Command, tool string, args map[string]any) (map[string]any, error) {
	if err := whiteboardcore.ValidateTemplatePreviewCall(whiteboardServerID, tool, args); err != nil {
		return nil, err
	}
	caller, ok := deps.Caller.(edition.WhiteboardTemplatePreviewCaller)
	if !ok {
		return nil, fmt.Errorf("当前运行时不支持白板模板服务端预检；请升级 CLI，不会执行实际写入")
	}
	result, err := caller.CallWhiteboardTemplatePreview(cmd.Context(), tool, args)
	text, err := parseMCPToolTextResult(whiteboardServerID, tool, result, err)
	if err != nil {
		return nil, err
	}
	return decodeWhiteboardToolResult(tool, text)
}
