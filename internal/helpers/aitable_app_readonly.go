// Copyright 2026 Alibaba Group
// SPDX-License-Identifier: Apache-2.0

package helpers

import (
	"context"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd/contract"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
	"github.com/spf13/cobra"
	"strings"
)

func newAitableAppReadonlyCommand(pages bool) *cobra.Command {
	use, name, path, tool := "inspect", "app_inspect", "aitable app inspect", "get_app"
	short := "只读查看应用信息"
	pageBoundary := ""
	long := "只读获取 Base 已有 App 的信息和可见页面摘要，返回 created=false、appId 及可用链接；页面保持导航顺序，最多 100 页。"
	result := aitableAppReadonlyGetResultSpec()
	if pages {
		use, name, path, tool = "list-readonly", "app_page_list_readonly", "aitable app page list-readonly", "list_app_pages"
		short, result = "只读列出应用页面", aitableAppPageListResultSpecForMode(true)
		pageBoundary = "只返回可见 type=page，保持导航顺序，最多 100 页；已有 App 无可见页面时成功返回 pages=[]/total=0，无 App 则失败返回 APP_NOT_FOUND，不能混同空成功。"
		long = "只读列出 Base 已有 App 的可见仪表盘页面。" + pageBoundary + "列表回执不含初始化标记，不能据空列表证明未发生初始化；服务端只读能力须先验收。"
	}
	long += "固定发送 autoCreate=false，不提供覆盖参数。\nApp 尚未初始化时返回 APP_NOT_FOUND，不自动补建；能力未知或旧服务不支持时停止，不降级调用初始化入口。"
	long += "\n一次仅支持一个 --profile；多个身份请分别执行，多身份请求在能力发现及业务调用前拒绝。"
	long += "\n业务调用前检查上游 " + tool + " 的 MCP tools/list inputSchema.autoCreate，必须明确支持 JSON boolean false。这是上游工具参数，不是 CLI 参数；CLI 未暴露 autoCreate 是预期行为，不能据此判断 MCP 能力。"
	long += "\n工具上线须等待 MCP 项目发布，并验收全部 Provider/路由的真实 false 行为；tools/list 元数据不能单独证明全部 Provider 已就绪。MCP 参数能力未知或 Provider/流量池未确认时，停止业务调用，不删除 false、不改成字符串、不回退初始化入口，并明确说明上述发布前置条件。"
	return NewLeafCommand(LeafSpec{
		Use: use, Short: short,
		Long:    long,
		Example: "  dws " + path + " --base-id BASE_ID",
		Tool:    tool, OutputRollout: output.RolloutUnifiedActive,
		ResultCall:  callAitableAppReadonlyResult,
		ConstParams: map[string]any{"autoCreate": false},
		Safety:      aitableSafetyRead(), Flags: []LeafFlag{aitableAppBaseIDFlag()},
		Contract: aitableAppContract(name, path, tool,
			"只读查看已初始化 App；固定 autoCreate=false，无 App 返回 APP_NOT_FOUND；上游 MCP 参数能力和 Provider 发布状态须独立确认。",
			short+"；不初始化 App；一次仅支持一个 --profile，多个身份请分别执行。"+pageBoundary+"Safety：effect=read、risk=low、confirmation=not_required、idempotency=idempotent。上游 tools/list 的 inputSchema.autoCreate 不是 CLI 参数；元数据不能证明全部 Provider 就绪，工具上线须等待 MCP 项目发布及全部路由验收，状态未知时停止。",
			[]string{short + "，只查看而不接受初始化时"},
			[]string{"明确要求初始化默认 App 时使用 app get 或 app page list；普通 Base 信息用 base get"},
			[]string{"dws " + path + " --base-id <BASE_ID>"},
			[]contract.ParamDecl{aitableAppParam("base-id", "baseId", "string", true)}, result),
	})
}

func requireAitableReadonlyCapability(ctx context.Context, tool string) error {
	var supported bool
	if deps != nil && deps.Caller != nil {
		if reader, ok := deps.Caller.(interface {
			SupportsMCPBooleanParameter(context.Context, string, string, string) (bool, error)
		}); ok {
			var err error
			supported, err = reader.SupportsMCPBooleanParameter(ctx, aitableAppMCPServer, tool, "autoCreate")
			if err != nil {
				return err
			}
		}
	}
	if supported {
		return nil
	}
	return apperrors.NewDiscovery("MCP 未明确支持 autoCreate:boolean，无法保证只读；未调用 App 业务接口",
		apperrors.WithReason("app_readonly_capability_unavailable"), apperrors.WithRetryable(false))
}

func callAitableAppReadonlyResult(cmd *cobra.Command, tool string, args map[string]any) (output.CommandResult, error) {
	if args["autoCreate"] != false {
		return nil, apperrors.NewInternal("App 只读入口缺少固定 autoCreate=false")
	}
	selector := strings.TrimSpace(invocationProfileSelector(cmd))
	if strings.Contains(selector, ",") {
		var validator interface{ ValidateAitableAppReadonlyProfile(string) error }
		if deps != nil && deps.Caller != nil {
			validator, _ = deps.Caller.(interface{ ValidateAitableAppReadonlyProfile(string) error })
		}
		if validator == nil {
			return nil, apperrors.NewDiscovery("调用器无法确认 App 只读请求的单一身份；未执行能力发现或业务调用",
				apperrors.WithReason("app_readonly_profile_unavailable"), apperrors.WithRetryable(false))
		}
		if err := validator.ValidateAitableAppReadonlyProfile(selector); err != nil {
			return nil, err
		}
	}
	// A preview must not resolve credentials or discover live capabilities.
	if corecmd.BoolFlag(cmd, "dry-run") || (deps != nil && deps.Caller != nil && deps.Caller.DryRun()) {
		return output.Success(map[string]any{"server": aitableAppMCPServer, "tool": tool, "arguments": args, "executed": false}, output.WithDryRun()), nil
	}
	if err := requireAitableReadonlyCapability(cmd.Context(), tool); err != nil {
		return nil, err
	}
	raw, err := CallMCPToolDataOnServer(cmd.Context(), aitableAppMCPServer, tool, args)
	if err != nil {
		return nil, err
	}
	envelope, _ := raw.(map[string]any)
	data, _ := envelope["data"].(map[string]any)
	if err := validateAitableAppReadonlyResult(tool, data); err != nil {
		return nil, err
	}
	return output.Success(data), nil
}

func validateAitableAppReadonlyResult(tool string, data map[string]any) error {
	invalid := func() error {
		return apperrors.NewAPI("App 只读响应不符合协议，未自动重试",
			apperrors.WithReason("app_readonly_contract_violation"), apperrors.WithRetryable(false))
	}
	var rawPages any
	if tool == "get_app" {
		created, valid := data["created"].(bool)
		app, _ := data["app"].(map[string]any)
		id, _ := app["appId"].(string)
		if created {
			details := map[string]any{"observed_initialization": true}
			if strings.TrimSpace(id) != "" {
				details["app_id"] = id
			}
			return apperrors.NewAPI("autoCreate=false 请求却观测到 App 初始化；停止并保留回执，禁止自动重放",
				apperrors.WithReason("app_readonly_initialization_observed"), apperrors.WithExecutionStarted(true),
				apperrors.WithRetryable(false), apperrors.WithDetails(details))
		}
		if !valid || strings.TrimSpace(id) == "" {
			return invalid()
		}
		rawPages = app["pages"]
	} else if tool == "list_app_pages" {
		rawPages = data["pages"]
	} else {
		return invalid()
	}
	pages, ok := rawPages.([]any)
	if !ok || len(pages) > 100 {
		return invalid()
	}
	ids := map[string]bool{}
	for _, raw := range pages {
		page, _ := raw.(map[string]any)
		id, _ := page["pageId"].(string)
		if strings.TrimSpace(id) == "" || ids[id] {
			return invalid()
		}
		if tool == "list_app_pages" {
			name, named := page["pageName"].(string)
			if page["type"] != "page" || !named || strings.TrimSpace(name) == "" {
				return invalid()
			}
		}
		ids[id] = true
	}
	if tool == "list_app_pages" {
		// The wire decoder uses JSON numbers; reject strings, fractions and mismatched totals.
		total, ok := data["total"].(float64)
		if !ok || total != float64(len(pages)) {
			return invalid()
		}
	}
	return nil
}

func aitableAppReadonlyGetResultSpec() *contract.ResultSpec {
	return aitableAppGetResultSpecForMode(true)
}
