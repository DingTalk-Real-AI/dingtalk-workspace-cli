// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package app

import (
	"crypto/rand"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd/contract"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/helpers"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
	"github.com/spf13/cobra"
)

// Version reads and writes share one scoped session. A conflict is returned to
// the caller; it must never be hidden by re-reading and overwriting a new version.
type contextManagementSpec struct {
	use, path, name, short, tool, version string
	flags                                 []corecmd.FlagSpec
	effect                                string
	pending, scOnly                       bool
}

func (s contextManagementSpec) example() string {
	suffix := map[string]string{
		"set_update":  " --description '更新空间说明'",
		"set_refresh": " --mode incremental", "set_archive": " --archived=true",
		"mcp_set": " --target space --enabled=true", "set_access_organization": " --enabled=true",
		"set_member_list": " --page-size 20", "set_member_grant": " --bindings @bindings.json",
		"set_member_update": " --grant-id <授权ID> --space-role KNOWLEDGE_CONTRIBUTOR",
		"set_member_revoke": " --grant-id <授权ID>",
		"source_remove":     " --source-id <来源ID>",
	}[s.name]
	return "dws " + s.path + " --context-set <空间ID>" + suffix
}

func (s contextManagementSpec) examples() []string {
	examples := []string{s.example()}
	if s.name == "set_update" {
		examples = append(examples, `dws ec space edit --context-set <空间ID> --wiki-learning-instructions '{"wikiPageInstructions":"保留出处与日期"}'`)
	}
	if s.name == "set_refresh" {
		examples = append(examples, "dws ec refresh --context-set <空间ID> --mode full")
	}
	if s.name == "set_archive" {
		examples = append(examples, "dws ec archive --context-set <空间ID> --archived=false")
	}
	if s.name == "set_member_update" {
		examples = append(examples, "dws ec acl update --context-set <空间ID> --grant-id <授权ID> --content-visibility SOURCE_ACL")
	}
	return examples
}

func contextRequiredFlag(name, bind, usage string) corecmd.FlagSpec {
	return corecmd.FlagSpec{Name: name, Bind: bind, Usage: usage, Required: true, MarkRequired: true, Trim: true}
}

func contextExplicitBool(name, bind string) corecmd.FlagSpec {
	f := contextRequiredFlag(name, bind, "显式指定 true 或 false（必填）")
	f.Kind = corecmd.KindBool
	return f
}

func mountContextManagement(root *cobra.Command, runtime *contextRuntime) {
	mode := contextRequiredFlag("mode", "mode", "刷新方式 incremental 或 full（必填）")
	mode.Enum = []string{"incremental", "full"}
	profile := []corecmd.FlagSpec{}
	for _, name := range []string{"name", "description", "icon", "color"} {
		profile = append(profile, corecmd.FlagSpec{Name: name, Bind: name, Usage: "更新 " + name + "；空字符串清空（name 除外）"})
	}
	profile = append(profile, contextWikiRulesFlagSpec())
	space := contextGroup("space", "知识空间资料与学习策略")
	space.AddCommand(newContextManagementCommand(runtime, contextManagementSpec{use: "edit", path: "ec space edit", name: "set_update", short: "更新空间资料或 Wiki 学习规则", tool: contextSetProfileUpdateTool, flags: profile, effect: "write"}))
	space.AddCommand(newContextSpaceUpgradeCommand(runtime))
	root.AddCommand(space)
	for _, s := range []contextManagementSpec{
		{use: "refresh", path: "ec refresh", name: "set_refresh", short: "提交增量或全量刷新", tool: "context_set_refresh_incremental", flags: []corecmd.FlagSpec{mode}, version: "generation", effect: "write", pending: true, scOnly: true},
		{use: "archive", path: "ec archive", name: "set_archive", short: "归档或恢复知识空间", tool: "context_set_archive_update", flags: []corecmd.FlagSpec{contextExplicitBool("archived", "archived")}, version: "generation", effect: "write", pending: true, scOnly: true},
		{use: "rm", path: "ec rm", name: "set_delete", short: "删除知识空间", tool: "context_set_delete", effect: "destructive"},
	} {
		root.AddCommand(newContextManagementCommand(runtime, s))
	}
	mcp := contextGroup("mcp", "空间 MCP 查询开关")
	mcp.Hidden = true
	target := contextRequiredFlag("target", "target", "操作对象，目前仅支持 space")
	target.Enum = []string{"space"}
	mcp.AddCommand(newContextManagementCommand(runtime, contextManagementSpec{use: "set", path: "ec mcp set", name: "mcp_set", short: "设置空间级 MCP 查询开关", tool: "context_set_mcp_update", flags: []corecmd.FlagSpec{target, contextExplicitBool("enabled", "mcpQueryEnabled")}, version: "generation", effect: "write", scOnly: true}))
	root.AddCommand(mcp)
	root.AddCommand(newContextACLGroup(runtime))
}

func newContextManagementCommand(runtime *contextRuntime, s contextManagementSpec) *cobra.Command {
	flags := []corecmd.FlagSpec{contextRequiredFlag("context-set", "contextSetId", "知识空间 ID（必填）")}
	flags = append(flags, s.flags...)
	keyed := s.effect != "" && s.name != "set_update"
	if keyed {
		flags = append(flags, corecmd.FlagSpec{Name: "idempotency-key", Bind: "idempotencyKey", Usage: "重放同一请求时复用的幂等键；省略时生成", OmitEmpty: true})
	}
	versionArg := "expectedGeneration"
	if s.version == "accessVersion" {
		versionArg = "expectedAccessVersion"
	}
	if s.version != "" {
		versionFlag := "expected-generation"
		versionRange := "非负整数"
		if s.version == "accessVersion" {
			versionFlag = "expected-access-version"
			versionRange = "正整数"
		}
		flags = append(flags, corecmd.FlagSpec{Name: versionFlag, Bind: versionArg, Usage: "预期版本（" + versionRange + "）；省略时读取当前版本，重放时与幂等键一同复用", OmitEmpty: true, Transform: contextManagementVersionInput})
	}
	safety := contextReadSafety()
	if s.effect != "" {
		safety = contract.SafetySpec{Effect: s.effect, Risk: "medium", Confirmation: "user_required", Idempotency: "idempotent"}
	}
	if s.effect == "destructive" {
		safety.Risk = "high"
	}
	if s.name == "set_update" {
		safety.Idempotency = "unknown"
	}
	params := make([]contract.ParamDecl, 0, len(flags))
	for _, f := range flags {
		p := contract.ParamDecl{Name: f.Name, Property: f.Bind, Required: contextBoolPtr(f.Required)}
		if f.Name == "bindings" || f.Name == "grant-id" && f.Kind == corecmd.KindStringSlice {
			p.InterfaceType = "array"
		}
		if f.Name == "expected-generation" || f.Name == "expected-access-version" {
			p.InterfaceType = "integer"
		}
		if f.Name == contextWikiRulesFlag {
			p = contextWikiRulesParam()
		}
		params = append(params, p)
	}
	long := s.short + "。写操作使用当前身份与空间范围。版本冲突直接返回。"
	if s.scOnly {
		long += " 仅支持 SC 空间。刷新及归档回执表示请求受理。"
	}
	var constraints []corecmd.Constraint
	switch s.tool {
	case contextSetProfileUpdateTool:
		long = s.short + "。只修改显式提供的资料字段。省略 --wiki-learning-instructions 保留原规则，传 {} 清空，传非空对象整体替换。修改后用 ec stat 回读。仅对后续构建生效时，保存规则即可。用户确认按新规则重建已有 Wiki 时，保存成功后再用 ec wiki rebuild。规则入参适用于支持 Wiki 学习规则的 Dataset 空间。"
	case contextSourceRemoveTool:
		long = s.short + "。Dataset 空间按空间 ID 和来源 ID 移除，可省略 --expected-generation；其他空间省略时读取最新配置代次。"
	case contextACLGrantTool:
		long = s.short + "。--bindings 接受 1～50 条 JSON 授权。spaceRole 可选 SPACE_MEMBER、KNOWLEDGE_CONTRIBUTOR、SPACE_ADMIN。contentVisibility 可选 SOURCE_ACL（已有原文权限）或 SPACE_ALL（空间全部知识）。先用 dws ec acl ls 核对现有授权，写后回读。USER 示例中的 123 须替换为目标组织中被授权人的钉钉原生 UID，不能凭数字格式把工号或通讯录 userId 当作 UID。--dry-run 只检查和展示请求结构，不核实身份。人员授权示例 " + contextACLGrantExample
	case contextACLUpdateTool:
		long = s.short + "。可选一项或同时修改两项；只指定一项时读取同一版本的原授权，保留另一项。版本冲突时重新核对授权。"
		constraints = []corecmd.Constraint{{Kind: corecmd.AtLeastOne, Flags: []string{"space-role", "content-visibility"}}}
	}
	spec := corecmd.Spec{
		Use: s.use, Short: s.short,
		Long:    long,
		Example: "  " + strings.Join(s.examples(), "\n  "),
		Hidden:  s.scOnly, OutputRollout: output.RolloutUnifiedActive, Flags: flags, Constraints: constraints, Safety: safety,
		Contract: corecmd.ContractDecl{
			Identity:    contract.ToolIdentitySpec{ProductID: "ec", Name: s.name, CanonicalPath: "ec." + s.name, CLIPath: s.path, PrimaryCLIPath: s.path},
			Description: s.short, Interface: contextCompositeInterface("调用 10780 " + s.tool + "；按操作读取当前版本并保留幂等键"), Parameters: params,
			Selection: contract.SelectionSpec{AgentSummary: s.short, UseWhen: []string{s.short}, AvoidWhen: []string{"来源接入与进度查询使用 ec source"}, Examples: s.examples()},
			Result: contextResultSpec([]contract.ResultOutcome{contract.ResultOutcomeSuccess, contract.ResultOutcomePending, contract.ResultOutcomeFailure}, map[string]any{
				"contextSetId": map[string]any{"type": "string", "description": "知识空间 ID"},
				"result":       map[string]any{"type": "object", "additionalProperties": true, "description": "服务端业务回执；受理不表示异步任务已完成"},
				"tool":         map[string]any{"type": "string", "description": "预览的 MCP 工具"}, "executed": map[string]any{"type": "boolean", "description": "是否执行远端调用"},
				"arguments":     map[string]any{"type": "object", "additionalProperties": true, "description": "预览参数；省略的版本和授权字段将在执行时读取"},
				"versionSource": map[string]any{"type": "string", "description": "执行时读取的版本字段"}, "idempotencyKey": map[string]any{"type": "string", "description": "本次写操作的幂等键"},
			}, "contextSetId"),
		},
		Validate: func(cmd *cobra.Command, _ []string) error { return contextManagementValidate(cmd, s) },
		ResultInvoke: func(c *corecmd.Ctx, args map[string]any) (output.CommandResult, error) {
			id := args["contextSetId"].(string)
			tool := s.tool
			if s.name == "set_refresh" && args["mode"] == "full" {
				tool = "context_set_refresh_full"
			}
			versionSource := s.version
			if tool == contextSourceRemoveTool && contextIsDatasetID(id) {
				versionSource = ""
			}
			delete(args, "view")
			delete(args, "mode")
			delete(args, "target")
			if s.name == "set_member_revoke" {
				ids := args["grantIds"].([]string)
				values := make([]any, len(ids))
				for i, id := range ids {
					values[i] = id
				}
				args["grantIds"] = values
			}
			if s.name == "set_update" {
				for _, name := range []string{"name", "description", "icon", "color"} {
					if !c.Command().Flags().Changed(name) {
						delete(args, name)
					}
				}
			}
			if keyed && args["idempotencyKey"] == nil {
				args["idempotencyKey"] = "dws-context-" + rand.Text()
			}
			if runtime.dryRun() {
				return output.Success(map[string]any{"contextSetId": id, "tool": tool, "arguments": contextTenantArgs(c.Command().Context(), tool, args), "versionSource": versionSource, "executed": false}, output.WithDryRun()), nil
			}
			ctx := c.Command().Context()
			session, err := runtime.session(ctx, contextSourceMCPID, []string{id})
			if err != nil {
				return nil, err
			}
			if tool == contextACLUpdateTool {
				if err := contextACLPrepareUpdate(ctx, session, args); err != nil {
					return nil, err
				}
			}
			if versionSource != "" && args[versionArg] == nil {
				readTool := "context_set_metadata_get"
				expected := "expectedGeneration"
				if s.version == "accessVersion" {
					readTool = contextACLGetTool
					expected = "expectedAccessVersion"
				}
				snapshot, err := session.call(ctx, readTool, map[string]any{"contextSetId": id})
				if err != nil {
					return nil, err
				}
				if err := contextManagementIdentity(snapshot, id); err != nil {
					return nil, err
				}
				version, ok := contextManagementVersion(snapshot[s.version])
				if s.version == "accessVersion" {
					version, err = contextACLVersion(snapshot)
					if err != nil {
						return nil, err
					}
					ok = true
				}
				if !ok {
					return nil, contextManagementResponseError("回执缺少有效 " + s.version)
				}
				args[expected] = version
			}
			var payload map[string]any
			if keyed {
				payload, err = session.callIdempotent(ctx, tool, args)
			} else {
				payload, err = session.call(ctx, tool, args)
			}
			if s.name == "set_delete" {
				key := stringMapValue(args, "idempotencyKey")
				if err != nil {
					return nil, contextSpaceWriteError(err, key, id)
				}
				result, err := contextDeleteResult(payload, id, key)
				return result, contextSpaceWriteError(err, key, id)
			}
			if err != nil {
				return nil, err
			}
			// listBindings is scoped to one space but its HSF page has no
			// contextSetId. Validate the versioned page instead.
			if tool != contextACLListTool {
				if err := contextManagementIdentity(payload, id); err != nil {
					return nil, err
				}
			}
			if tool == contextACLGetTool {
				if _, err := contextACLVersion(payload); err != nil {
					return nil, err
				}
			}
			if s.version == "accessVersion" {
				if err := contextACLValidateReceipt(payload); err != nil {
					return nil, err
				}
			}
			data := map[string]any{"contextSetId": id, "result": payload}
			if keyed {
				data["idempotencyKey"] = args["idempotencyKey"]
			}
			if s.pending {
				next := fmt.Sprintf("dws ec stat --context-set %s --view metadata", helpers.ShellQuoteArg(id))
				return output.Pending(data, &output.OperationInfo{ID: id, State: "ACCEPTED", NextCommand: next}), nil
			}
			if s.name == "set_member_list" {
				return contextManagementPage(data, payload, args)
			}
			return output.Success(data), nil
		},
	}
	if contextSupportsTenant(s.tool) {
		return newContextTenantLeaf(spec, contextTenantHelp)
	}
	return newContextLeaf(spec)
}

func contextDeleteResult(payload map[string]any, id, key string) (output.CommandResult, error) {
	if err := contextManagementIdentity(payload, id); err != nil {
		return nil, err
	}
	deleted, ok := payload["deleted"].(bool)
	if !ok {
		return nil, contextManagementResponseError("删除回执缺少 deleted 布尔值")
	}
	data := map[string]any{"contextSetId": id, "result": payload, "idempotencyKey": key}
	if !deleted {
		return output.Pending(data, &output.OperationInfo{ID: id, State: "ACCEPTED", NextCommand: contextSpaceStatCommand(id)}), nil
	}
	return output.Success(data), nil
}

func contextManagementValidate(cmd *cobra.Command, s contextManagementSpec) error {
	id, _ := cmd.Flags().GetString("context-set")
	if err := contextSourceSetID(id); err != nil {
		return err
	}
	if s.scOnly {
		if err := contextRequireSCSpace(id); err != nil {
			return err
		}
	}
	for _, name := range []string{"expected-generation", "expected-access-version"} {
		if cmd.Flags().Changed(name) {
			value, _ := cmd.Flags().GetString(name)
			parsed, err := contextManagementVersionInput(value)
			if err != nil {
				return err
			}
			if name == "expected-access-version" && parsed == int64(0) {
				return contextManagementInputError("预期权限版本必须大于 0")
			}
		}
	}
	if cmd.Flags().Lookup("idempotency-key") != nil && cmd.Flags().Changed("idempotency-key") {
		key, _ := cmd.Flags().GetString("idempotency-key")
		if !contextManagementKey.MatchString(key) {
			return contextManagementInputError("幂等键需为 1～128 位字母、数字、冒号、下划线或连字符")
		}
	}
	if s.tool == contextSourceRemoveTool {
		sourceID, _ := cmd.Flags().GetString("source-id")
		if strings.TrimSpace(sourceID) == "" || len(sourceID) > 512 || strings.IndexFunc(sourceID, unicode.IsControl) >= 0 {
			return contextManagementInputError("--source-id 需为有效来源 ID，长度不超过 512")
		}
	}
	if s.name == "set_update" {
		if err := contextValidateWikiRulesFlag(cmd); err != nil {
			return err
		}
		changed := cmd.Flags().Changed(contextWikiRulesFlag)
		for _, name := range []string{"name", "description", "icon", "color"} {
			if !cmd.Flags().Changed(name) {
				continue
			}
			changed = true
			value, _ := cmd.Flags().GetString(name)
			if name == "name" && (strings.TrimSpace(value) == "" || utf8.RuneCountInString(value) > 128) {
				return contextManagementInputError("名称需为 1～128 个非空字符")
			}
			if name != "name" && utf8.RuneCountInString(value) > 2048 {
				return contextManagementInputError(name + " 最多 2048 个字符")
			}
		}
		if !changed {
			return contextManagementInputError("至少提供 name、description、icon、color 或 wiki-learning-instructions 中的一个字段")
		}
	}
	if s.name == "set_member_list" {
		size, _ := cmd.Flags().GetInt("page-size")
		if size < 1 || size > 100 {
			return contextManagementInputError("page-size 必须为 1～100")
		}
	}
	if s.name == "set_member_revoke" {
		ids, _ := cmd.Flags().GetStringSlice("grant-id")
		if len(ids) < 1 || len(ids) > 50 {
			return contextManagementInputError("grant-id 数量需为 1～50")
		}
		seen := map[string]bool{}
		for _, id := range ids {
			if !contextManagementGrantID.MatchString(id) || seen[id] {
				return contextManagementInputError("grant-id 格式无效或重复")
			}
			seen[id] = true
		}
	}
	if s.tool == contextACLUpdateTool {
		id, _ := cmd.Flags().GetString("grant-id")
		if !contextManagementGrantID.MatchString(id) {
			return contextManagementInputError("grant-id 格式无效")
		}
	}
	return nil
}

func contextManagementIdentity(payload map[string]any, id string) error {
	if payload["contextSetId"] != id {
		return contextManagementResponseError("回执 contextSetId 与请求不一致")
	}
	return nil
}

func contextManagementResponseError(message string) error {
	return apperrors.NewAPI(message, apperrors.WithReason("context_output_contract_missing"))
}

func contextManagementPage(data, payload, args map[string]any) (output.CommandResult, error) {
	items, next, _, err := contextACLPage(payload, stringMapValue(args, "cursor"))
	if err != nil {
		return nil, err
	}
	return output.Success(data, output.WithMeta(&output.Meta{Count: output.NewCount(len(items)), Pagination: &output.Pagination{EndpointExhausted: next == "", Pages: 1, Items: len(items), NextToken: next}})), nil
}
