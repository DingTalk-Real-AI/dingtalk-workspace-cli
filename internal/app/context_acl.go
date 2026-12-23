// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package app

import (
	"context"
	"slices"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/helpers"
	"github.com/spf13/cobra"
)

const (
	contextACLGetTool    = "context_set_permission_get"
	contextACLListTool   = "context_set_permission_list"
	contextACLGrantTool  = "context_set_permission_grant"
	contextACLUpdateTool = "context_set_permission_update"
	contextACLRevokeTool = "context_set_permission_revoke"
	contextACLOrgTool    = "context_set_permission_org_set"

	contextACLGrantExample = `[{"principal":{"type":"USER","id":"123"},"spaceRole":"SPACE_MEMBER","contentVisibility":"SOURCE_ACL"}]`
)

var (
	contextACLPrincipalTypes   = []string{"USER", "DEPARTMENT", "DIRECTORY_ROLE"}
	contextACLRoleValues       = []string{"SPACE_MEMBER", "KNOWLEDGE_CONTRIBUTOR", "SPACE_ADMIN"}
	contextACLVisibilityValues = []string{"SOURCE_ACL", "SPACE_ALL"}
)

func newContextACLGroup(runtime *contextRuntime) *cobra.Command {
	acl := contextGroup("acl", "配置知识空间的成员权限和问答范围")
	acl.Long = "使用与网页相同的空间权限。全组织开关只开放成员已有原文权限的知识；单独授权支持个人、部门和通讯录角色，可分别设置空间角色与问答范围。"
	bindings := contextRequiredFlag("bindings", "bindings", "授权 JSON 数组，支持 @文件 或 -（标准输入）。USER 的 principal.id 填被授权人的钉钉原生 UID，勿用工号或未经核实的 userId。DEPARTMENT 填部门 ID，DIRECTORY_ROLE 填通讯录角色 ID")
	bindings.Input = []string{corecmd.InputFile, corecmd.InputStdin}
	bindings.Transform = contextACLBindings
	grants := contextRequiredFlag("grant-id", "grantIds", "撤销的授权 ID，可重复或逗号分隔")
	grants.Kind = corecmd.KindStringSlice
	for _, spec := range []contextManagementSpec{
		{use: "get", path: "ec acl get", name: "set_access_get", short: "读取当前身份的空间角色、问答范围、全组织开关和权限版本", tool: contextACLGetTool},
		{use: "set", path: "ec acl set", name: "set_access_organization", short: "设置全组织成员可查看和问答已有原文权限的知识", tool: contextACLOrgTool, flags: []corecmd.FlagSpec{contextExplicitBool("enabled", "enabled")}, version: "accessVersion", effect: "write"},
		{use: "ls", path: "ec acl ls", name: "set_member_list", short: "读取一页单独授权，使用 next_token 续读", tool: contextACLListTool, flags: []corecmd.FlagSpec{
			{Name: "cursor", Bind: "cursor", Usage: "上一页的 next_token", OmitEmpty: true},
			{Name: "page-size", Bind: "pageSize", Usage: "每页 1～100 条", Kind: corecmd.KindInt, Default: "20"},
		}},
		{use: "grant", path: "ec acl grant", name: "set_member_grant", short: "为个人、部门或通讯录角色设置空间角色和问答范围", tool: contextACLGrantTool, flags: []corecmd.FlagSpec{bindings}, version: "accessVersion", effect: "write"},
		{use: "update", path: "ec acl update", name: "set_member_update", short: "修改已有授权的空间角色和问答范围", tool: contextACLUpdateTool, flags: []corecmd.FlagSpec{
			contextRequiredFlag("grant-id", "grantId", "已有授权 ID（必填）"),
			{Name: "space-role", Bind: "spaceRole", Usage: "空间角色 SPACE_MEMBER、KNOWLEDGE_CONTRIBUTOR 或 SPACE_ADMIN", Enum: contextACLRoleValues, OmitEmpty: true},
			{Name: "content-visibility", Bind: "contentVisibility", Usage: "问答范围 SOURCE_ACL（已有原文权限）或 SPACE_ALL（空间全部知识）", Enum: contextACLVisibilityValues, OmitEmpty: true},
		}, version: "accessVersion", effect: "write"},
		{use: "revoke", path: "ec acl revoke", name: "set_member_revoke", short: "按授权 ID 撤销单独授权", tool: contextACLRevokeTool, flags: []corecmd.FlagSpec{grants}, version: "accessVersion", effect: "write"},
	} {
		acl.AddCommand(newContextManagementCommand(runtime, spec))
	}
	return acl
}

func contextACLVersion(payload map[string]any) (int64, error) {
	contractVersion, _ := contextManagementVersion(payload["contractVersion"])
	accessVersion, _ := contextManagementVersion(payload["accessVersion"])
	if contractVersion != 1 || accessVersion < 1 {
		return 0, contextManagementResponseError("新版空间权限回执缺少有效 contractVersion 或 accessVersion")
	}
	return accessVersion, nil
}

func contextACLValidateReceipt(payload map[string]any) error {
	accessVersion, err := contextACLVersion(payload)
	if err != nil {
		return err
	}
	committed, _ := contextManagementVersion(payload["committedAccessVersion"])
	outcome := stringMapValue(payload, "outcome")
	_, enabledPresent := payload["organizationWideEnabled"].(bool)
	_, grantsPresent := payload["grantIds"].([]any)
	if committed < 1 || committed > accessVersion || (outcome != "COMMITTED" && outcome != "REPLAYED") || !enabledPresent || !grantsPresent {
		return contextManagementResponseError("新版空间权限写回执缺少可确认的提交状态")
	}
	return nil
}

func contextACLPage(payload map[string]any, cursor string) ([]any, string, int64, error) {
	version, err := contextACLVersion(payload)
	if err != nil {
		return nil, "", 0, err
	}
	items, ok := payload["items"].([]any)
	if !ok {
		return nil, "", 0, contextManagementResponseError("授权回执缺少 items 数组")
	}
	next := ""
	if raw := payload["nextCursor"]; raw != nil {
		next, ok = raw.(string)
		if !ok || (next != "" && next == cursor) {
			return nil, "", 0, contextManagementResponseError("授权分页游标无效或未前进")
		}
	}
	if raw, exists := payload["hasMore"]; exists {
		if more, ok := raw.(bool); !ok || more != (next != "") {
			return nil, "", 0, contextManagementResponseError("授权分页回执不一致")
		}
	}
	return items, next, version, nil
}

func contextACLPrepareUpdate(ctx context.Context, session contextSession, args map[string]any) error {
	id := stringMapValue(args, "contextSetId")
	grantID := stringMapValue(args, "grantId")
	role := stringMapValue(args, "spaceRole")
	visibility := stringMapValue(args, "contentVisibility")
	if role == "" || visibility == "" {
		binding, version, err := contextACLFindBinding(ctx, session, id, grantID, args["expectedAccessVersion"])
		if err != nil {
			return err
		}
		if role == "" {
			role = stringMapValue(binding, "spaceRole")
		}
		if visibility == "" {
			visibility = stringMapValue(binding, "contentVisibility")
		}
		if !slices.Contains(contextACLRoleValues, role) || !slices.Contains(contextACLVisibilityValues, visibility) {
			return contextManagementResponseError("原授权缺少可保留的空间角色或问答范围")
		}
		args["expectedAccessVersion"] = version
	}
	args["bindings"] = []any{map[string]any{"grantId": grantID, "spaceRole": role, "contentVisibility": visibility}}
	delete(args, "grantId")
	delete(args, "spaceRole")
	delete(args, "contentVisibility")
	return nil
}

func contextACLFindBinding(ctx context.Context, session contextSession, id, grantID string, expected any) (map[string]any, int64, error) {
	version, _ := contextManagementVersion(expected)
	cursors := map[string]bool{}
	request := map[string]any{"contextSetId": id, "pageSize": 100}
	for len(cursors) < 100 {
		page, err := session.call(ctx, contextACLListTool, request)
		if err != nil {
			return nil, 0, err
		}
		items, next, current, err := contextACLPage(page, stringMapValue(request, "cursor"))
		if err != nil {
			return nil, 0, err
		}
		if version != 0 && version != current {
			return nil, 0, apperrors.NewAPI("权限版本已变化，未提交更新；请重新核对授权",
				apperrors.WithReason("context_acl_version_changed"),
				apperrors.WithActions("dws ec acl ls --context-set "+helpers.ShellQuoteArg(id)+" --format json"))
		}
		version = current
		for _, item := range items {
			binding, ok := item.(map[string]any)
			if !ok || !contextManagementGrantID.MatchString(stringMapValue(binding, "grantId")) {
				return nil, 0, contextManagementResponseError("授权回执包含无效的授权记录")
			}
			if binding["grantId"] == grantID {
				return binding, version, nil
			}
		}
		if next == "" {
			return nil, 0, contextManagementInputError("当前空间未找到该授权 ID，请用 dws ec acl ls 核对")
		}
		if cursors[next] {
			return nil, 0, contextManagementResponseError("授权分页游标循环")
		}
		cursors[next] = true
		request["cursor"] = next
	}
	return nil, 0, contextManagementResponseError("未能在分页范围内确认原授权，请核对授权后提供完整的两个权限字段")
}
