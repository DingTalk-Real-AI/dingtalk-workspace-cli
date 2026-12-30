// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package app

import (
	"context"
	"maps"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd/contract"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
	"github.com/spf13/cobra"
)

type contextTenantKey struct{}

func contextCommandTenant(ctx context.Context) string {
	tenant, _ := ctx.Value(contextTenantKey{}).(string)
	return tenant
}

func contextSupportsTenant(tool string) bool {
	switch tool {
	case contextACLGetTool, contextACLListTool, contextACLGrantTool, contextACLUpdateTool, contextACLRevokeTool, contextACLOrgTool,
		contextCompleteAddTool, contextConnectorAddTool, contextSourceChangeRefreshTool, contextSourceRemoveTool,
		contextListChunksTool,
		"context_set_metadata_get", "context_set_refresh_full", "context_set_refresh_incremental",
		"context_set_archive_update", "context_set_delete":
		return true
	default:
		return false
	}
}

func contextTenantArgs(ctx context.Context, tool string, args map[string]any) map[string]any {
	tenant := contextCommandTenant(ctx)
	if tenant == "" || !contextSupportsTenant(tool) {
		return args
	}
	request := maps.Clone(args)
	request["tenantId"] = tenant
	return request
}

func newContextTenantLeaf(spec corecmd.Spec, usage string) *cobra.Command {
	spec.Flags = append(spec.Flags, contextSpaceTypeFlag(usage))
	spec.Contract.Parameters = append(spec.Contract.Parameters, contract.ParamDecl{
		Name: "space-type", Property: "tenantId", InterfaceType: "string", Description: usage,
	})
	validate := spec.Validate
	spec.Validate = func(cmd *cobra.Command, args []string) error {
		if err := contextValidateSpaceType(cmd); err != nil {
			return err
		}
		if validate != nil {
			return validate(cmd, args)
		}
		return nil
	}
	invoke := spec.ResultInvoke
	spec.ResultInvoke = func(c *corecmd.Ctx, args map[string]any) (output.CommandResult, error) {
		spaceType, _ := args["spaceType"].(string)
		delete(args, "spaceType")
		if tenant := contextTenantForSpaceType(spaceType); tenant != "" {
			cmd := c.Command()
			ctx := cmd.Context()
			cmd.SetContext(context.WithValue(ctx, contextTenantKey{}, tenant))
			defer cmd.SetContext(ctx)
		}
		return invoke(c, args)
	}
	return newContextLeaf(spec)
}

const contextTenantHelp = "TEAM、ENTERPRISE 或 PERSONAL；指定类型时只使用对应租户，省略沿用原路由"

const contextTenantRoutingGuidance = "创建空间或按类型列出空间时使用 --space-type TEAM、ENTERPRISE 或 PERSONAL。读取空间详情、条目、来源、Wiki 或限定检索范围时，使用 --context-set 传空间 ID。"
