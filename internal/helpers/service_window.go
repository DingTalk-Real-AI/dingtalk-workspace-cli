// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
// http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package helpers

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd/contract"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
)

// ──────────────────────────────────────────────────────────
// dws service-window — 钉钉服务窗
//
// 与 whiteboard 同形态：MCP 端点登记在 edition 补充服务（helper-only，
// 不进 VisibleProducts），Cobra 树由 helpers 显式注册并作为公开顶层产品
// 出现在 dws --help。
//
// 接入服务窗 MCP 的 16 个有效工具（原 19 个，其中 create_article_draft /
// create_article_preview / create_article_publish 本期下线），按能力分为四组：
//   article   文章文档解析与文章数据统计
//   tag       粉丝标签管理与批量打标
//   my        当前用户自查（关注的服务窗/推送/可见文章）
//   follower  服务窗关注人（管理员视角）
//
// orgId 与 uid/operatorUid 均由 MCP 平台按登录身份注入，CLI 不暴露这些
// 参数。文章/标签/关注人的管理员侧命令用 swAccountId（corpId）可选指定服务窗；
// my messages / my articles 按 MCP v3 入参用 accountId（my accounts 返回的 id），
// 不传聚合查询全部关注服务窗。
// ──────────────────────────────────────────────────────────

const (
	// serviceWindowServerID 同时是 edition 补充服务的 ID 与叶子派发路由。
	serviceWindowServerID = "service-window"

	serviceWindowArticleGroup  = "article"
	serviceWindowTagGroup      = "tag"
	serviceWindowMyGroup       = "my"
	serviceWindowFollowerGroup = "follower"
)

func newServiceWindowCommand() *cobra.Command {
	contract.RegisterProductDecl(contract.ProductDecl{
		ID: serviceWindowServerID,
		HelpReferences: contract.HelpReferences{
			// 命令文档随灰度 Skill 包 context_skill/service-window 内嵌（未命中不可见），
			// help 只链接公共 Skill 中的通用指南。
			RelatedSkills: []string{"dingtalk-shared", "dingtalk-misc"},
			Documentation: []contract.HelpDocumentation{
				contract.SkillDocumentation("DWS Schema 使用指南", "dingtalk-shared", "references/schema-usage.md"),
				contract.SkillDocumentation("已发布 MCP 调用指南", "dingtalk-misc", "references/dev/mcp.md"),
			},
		},
		Selection: contract.ProductSelectionDecl{
			AgentSummary: "钉钉服务窗：文章阅读点赞评论等数据、粉丝标签与打标、用户关注/推送/可见文章查询",
			UseWhen: []string{
				"用户要查服务窗文章列表、阅读点赞评论指标、评论内容与指标触达用户",
				"用户要管理粉丝标签（创建/删除/列表）、给用户打标或取消标签、查看标签成员",
				"用户要查自己关注的服务窗、收到的推送、关注服务窗的可见文章",
				"管理员要分页查看服务窗关注人，或按标签过滤关注人",
			},
			AvoidWhen: []string{
				"查询企业内部部门与人员通讯录用 dws contact，不要用本产品",
				"查询群会话、群成员或收发群消息用 dws chat，不要用本产品",
				"服务窗文章面向服务窗关注者，不等于群消息或 DING；不要用 chat/ding 替代",
			},
		},
	})

	root := newGroupCommand(&cobra.Command{
		Use:   serviceWindowServerID,
		Short: "钉钉服务窗",
		Long: `钉钉服务窗：文章数据统计、粉丝标签管理、用户关注与推送查询。

命令结构:
  dws service-window article resolve-doc       解析钉钉文档地址
  dws service-window article stat              文章指标汇总
  dws service-window article metric-users      指标触达用户列表
  dws service-window article metric-user-count 指标触达用户数
  dws service-window article comments          文章评论列表
  dws service-window article list              文章列表（含草稿）
  dws service-window tag list                  粉丝标签列表
  dws service-window tag create                创建粉丝标签（写操作）
  dws service-window tag delete                删除粉丝标签（不可恢复）
  dws service-window tag followers             标签下的粉丝
  dws service-window tag add-users             给用户打标签（写操作）
  dws service-window tag remove-users          取消用户标签（写操作）
  dws service-window my accounts               我关注的服务窗
  dws service-window my messages               我收到的推送
  dws service-window my articles               我关注服务窗的可见文章
  dws service-window follower list             服务窗关注人（管理员视角）

组织与操作人由当前登录身份注入，无需也无法传入 orgId/uid。管理员侧命令
（article/tag/follower）可用 --sw-account-id 指定服务窗账号 corpId；
my messages / my articles 用 --account-id 指定服务窗（取自 my accounts 返回的 id），
不传则聚合查询全部关注服务窗。
文章/指标/标签及 follower list 需要企业管理员权限（CRM 应用权限），非管理员
会收到 PERMISSION_DENIED；my 组只返回当前用户本人数据。

本期未开放：article draft（创建草稿）、article preview（预览给本人）与 article publish（发布正文）。
三者的正文素材（图片/视频/附件）依赖尚未就绪的上传能力，待素材方案落地后恢复。`,
		RunE: GroupRunE,
	})

	root.AddCommand(
		newServiceWindowArticleGroup(),
		newServiceWindowTagGroup(),
		newServiceWindowMyGroup(),
		newServiceWindowFollowerGroup(),
	)
	return root
}

// serviceWindowIdentity 生成叶子身份：CanonicalPath 必须等于
// ProductID + "." + Name（装配期强校验）。
func serviceWindowIdentity(tool, group, cliPath string) contract.ToolIdentitySpec {
	return contract.ToolIdentitySpec{
		ProductID:      serviceWindowServerID,
		Name:           tool,
		CanonicalPath:  serviceWindowServerID + "." + tool,
		CLIPath:        cliPath,
		PrimaryCLIPath: cliPath,
		Group:          group,
	}
}

func serviceWindowInterface(tool string) *contract.InterfaceSpec {
	return &contract.InterfaceSpec{
		Mode:         contract.InterfaceModeMCP,
		Availability: contract.InterfaceAvailable,
		Ref:          &contract.InterfaceRefSpec{ProductID: serviceWindowServerID, RPCName: tool},
	}
}

// serviceWindowResult 声明服务窗统一 ServiceResult 信封。业务字段保留在
// result 中，CLI 不投影、不改写服务端原值。
func serviceWindowResult(description string) *contract.ResultSpec {
	return &contract.ResultSpec{
		Outcomes: []contract.ResultOutcome{contract.ResultOutcomeSuccess, contract.ResultOutcomeFailure},
		DataSchema: json.RawMessage(fmt.Sprintf(
			`{"type":"object","description":%q,"properties":{"success":{"type":"boolean","description":"调用是否成功"},"errorCode":{"type":["string","null"],"description":"失败错误码枚举名，成功时为空"},"errorMsg":{"type":["string","null"],"description":"失败可读信息，成功时为空"},"result":{"description":%q}},"required":["success"],"additionalProperties":true}`,
			description, description)),
	}
}

func serviceWindowReadSafety() contract.SafetySpec {
	return contract.SafetySpec{Effect: "read", Risk: "low", Confirmation: "not_required", Idempotency: "idempotent"}
}

func serviceWindowDraftSafety() contract.SafetySpec {
	return contract.SafetySpec{Effect: "write", Risk: "medium", Confirmation: "user_required", Idempotency: "non_idempotent"}
}

func serviceWindowPublishSafety() contract.SafetySpec {
	return contract.SafetySpec{Effect: "write", Risk: "high", Confirmation: "user_required", Idempotency: "non_idempotent"}
}

func serviceWindowTagWriteSafety() contract.SafetySpec {
	return contract.SafetySpec{Effect: "write", Risk: "medium", Confirmation: "user_required", Idempotency: "idempotent"}
}

func serviceWindowTagCreateSafety() contract.SafetySpec {
	return contract.SafetySpec{Effect: "write", Risk: "low", Confirmation: "user_required", Idempotency: "idempotent"}
}

func serviceWindowDeleteSafety() contract.SafetySpec {
	return contract.SafetySpec{Effect: "destructive", Risk: "high", Confirmation: "user_required", Idempotency: "idempotent"}
}

// serviceWindowValidateResultEnvelope 校验非 dry-run 回执符合 serviceWindowResult
// 声明的 ServiceResult 信封：必须是对象且带布尔 success。统一解析层把空回执
// 转成 {}、把 success=false 分类为错误，但「缺 success」本身不会被拒绝；不校验
// 就会把空回执误报成成功（写命令会声称已完成）。success=true 时 result 为空
// 或空列表仍是合法业务状态，原样透传。
func serviceWindowValidateResultEnvelope(tool string, data any) error {
	envelope, ok := data.(map[string]any)
	if !ok {
		return apperrors.NewAPI(fmt.Sprintf("服务窗工具 %s 返回不是 ServiceResult 对象，无法确认执行结果", tool))
	}
	success, ok := envelope["success"].(bool)
	if !ok {
		return apperrors.NewAPI(fmt.Sprintf("服务窗工具 %s 返回缺少布尔 success 字段（可能是空回执），不能当作成功", tool))
	}
	if !success {
		return apperrors.NewAPI(fmt.Sprintf("服务窗工具 %s 返回 success=false", tool))
	}
	return nil
}

// serviceWindowCall 走 helpers 统一 MCP 调用通道，保留服务端原始信封形状。
// 业务 success=false 由统一层分类为错误；缺失或空回执在这里 fail-closed。
// dry-run 只在本地返回请求预览。
func serviceWindowCall(cmd *cobra.Command, tool string, args map[string]any) (output.CommandResult, error) {
	caller := GetCaller()
	if caller == nil {
		return nil, apperrors.NewInternal("MCP caller is not initialized")
	}
	if corecmd.BoolFlag(cmd, "dry-run") || caller.DryRun() {
		return output.Success(map[string]any{
			"tool": tool, "arguments": args, "executed": false,
		}, output.WithDryRun()), nil
	}
	data, err := CallMCPToolDataOnServer(cmd.Context(), serviceWindowServerID, tool, args)
	if err != nil {
		return nil, err
	}
	if err := serviceWindowValidateResultEnvelope(tool, data); err != nil {
		return nil, err
	}
	return output.Success(data), nil
}

// ── 公共参数 ─────────────────────────────────────────────

func serviceWindowSwAccountFlag() corecmd.FlagSpec {
	return corecmd.FlagSpec{
		Name: "sw-account-id", Bind: "swAccountId", Trim: true, OmitEmpty: true,
		Usage: "服务窗账号 corpId（通常以 ding 开头）；不传使用当前组织默认服务窗",
	}
}

// serviceWindowAccountIDFlag 是 my 组（list_pushed_messages / list_followed_articles）
// 的 accountId：取自 my accounts 返回的 id，不传则聚合查询全部关注服务窗。
func serviceWindowAccountIDFlag() corecmd.FlagSpec {
	return corecmd.FlagSpec{
		Name: "account-id", Bind: "accountId", Trim: true, OmitEmpty: true,
		Usage: "服务窗账号 id（my accounts 返回的 id，uid-botUid 或纯数字 botUid）；不传聚合查询全部关注服务窗",
	}
}

func serviceWindowOffsetFlag() corecmd.FlagSpec {
	return corecmd.FlagSpec{
		Name: "offset", Bind: "offset", Kind: corecmd.KindInt,
		Usage: "分页偏移，从 0 开始",
	}
}

// serviceWindowMaxPageSize 是 --size 的本地上限，与 help/Skill 的「上限 200」
// 承诺一致；越界在参数校验边界拒绝，不下发远端。
const serviceWindowMaxPageSize = 200

// serviceWindowValidatePageSize 落实 --size 的本地范围（1-200）：未传时沿用
// 服务端默认分页；显式传 0/负数或超过上限一律 validation，不再静默按 ArgDefault
// 默认化或把越界值下发。
func serviceWindowValidatePageSize(cmd *cobra.Command, _ []string) error {
	if !cmd.Flags().Changed("size") {
		return nil
	}
	size, _ := cmd.Flags().GetInt("size")
	if size < 1 || size > serviceWindowMaxPageSize {
		return apperrors.NewValidation(fmt.Sprintf("--size 取值范围为 1-%d", serviceWindowMaxPageSize))
	}
	return nil
}

func serviceWindowSizeFlag() corecmd.FlagSpec {
	return corecmd.FlagSpec{
		Name: "size", Bind: "size", Kind: corecmd.KindInt, ArgDefault: "10",
		Usage: "每页条数（默认 10，上限 200）",
	}
}

func serviceWindowRecordIDFlag() corecmd.FlagSpec {
	return corecmd.FlagSpec{
		Name: "record-id", Bind: "recordId", Kind: corecmd.KindInt, Required: true,
		Usage: "文章记录 ID（必填）",
	}
}

func serviceWindowMetricFlag() corecmd.FlagSpec {
	return corecmd.FlagSpec{
		Name: "metric", Bind: "metric", Required: true, Trim: true,
		Enum:  []string{"VISIT", "READ", "LIKE", "COMMENT"},
		Usage: "指标: VISIT(同 READ)/LIKE/COMMENT（必填）",
	}
}

func serviceWindowTagKeyFlag() corecmd.FlagSpec {
	return corecmd.FlagSpec{
		Name: "tag-key", Bind: "tagKey", Required: true, Trim: true,
		Usage: "粉丝标签 tagKey（标签元数据 uuid，可通过 tag list 获取，必填）",
	}
}

func serviceWindowSwAccountParam() contract.ParamDecl {
	return serviceWindowParam("sw-account-id", "swAccountId", "string", "服务窗账号 corpId；不传使用默认服务窗")
}

func serviceWindowAccountIDParam() contract.ParamDecl {
	return serviceWindowParam("account-id", "accountId", "string", "服务窗账号 id（my accounts 返回的 id）；不传聚合查询全部关注服务窗")
}

func serviceWindowOffsetParam() contract.ParamDecl {
	return serviceWindowParam("offset", "offset", "integer", "分页偏移，从 0 开始")
}

func serviceWindowSizeParam() contract.ParamDecl {
	return serviceWindowParam("size", "size", "integer", "每页条数，默认 10，上限 200")
}

func serviceWindowRecordIDParam() contract.ParamDecl {
	return serviceWindowRequiredParam("record-id", "recordId", "integer", "文章记录 ID")
}

func serviceWindowMetricParam() contract.ParamDecl {
	return serviceWindowRequiredParam("metric", "metric", "string", "指标: VISIT/READ/LIKE/COMMENT")
}

func serviceWindowTagKeyParam() contract.ParamDecl {
	return serviceWindowRequiredParam("tag-key", "tagKey", "string", "粉丝标签 tagKey")
}

func serviceWindowParam(name, property, interfaceType, description string) contract.ParamDecl {
	return contract.ParamDecl{
		Name: name, Property: property, InterfaceType: interfaceType, Description: description,
	}
}

func serviceWindowRequiredParam(name, property, interfaceType, description string) contract.ParamDecl {
	param := serviceWindowParam(name, property, interfaceType, description)
	param.Required = boolPtr(true)
	return param
}

// ── 文章内容入参装配 ─────────────────────────────────────

// serviceWindowContentArgKeys 是平铺 flag 到嵌套 content 对象的字段集合。
var serviceWindowContentArgKeys = []string{
	"title", "contentSource", "content", "docUrl", "cover", "contentType", "plainTextLength",
}

// serviceWindowContentFlagNames 是上述字段对应的 CLI flag 名。
var serviceWindowContentFlagNames = []string{
	"title", "content-source", "content", "doc-url", "cover", "content-type", "plain-text-length",
}

// serviceWindowBuildArticleArgs 把叶子 flag 装配为服务窗要求的嵌套入参：
// {swAccountId, content:{...}, audience:{...}, commentEnable, viewStatEnable}
// 发布时额外带上 recordId/publishMode/scheduleTime。空的 content/audience
// 不下发，保持「可选对象缺省」语义。
func serviceWindowBuildArticleArgs(args map[string]any, publish bool) map[string]any {
	payload := make(map[string]any, len(args))
	for _, key := range []string{"swAccountId", "commentEnable", "viewStatEnable"} {
		if value, ok := args[key]; ok {
			payload[key] = value
		}
	}
	if publish {
		for _, key := range []string{"recordId", "publishMode", "scheduleTime"} {
			if value, ok := args[key]; ok {
				payload[key] = value
			}
		}
	}
	content := make(map[string]any, len(serviceWindowContentArgKeys))
	for _, key := range serviceWindowContentArgKeys {
		if value, ok := args[key]; ok {
			content[key] = value
		}
	}
	if len(content) > 0 {
		serviceWindowApplyPlainTextLength(content)
		payload["content"] = content
	}
	audience := make(map[string]any, 2)
	if value, ok := args["pushScope"]; ok {
		audience["pushScope"] = value
	}
	if value, ok := args["tagKeys"]; ok {
		audience["tagKeys"] = value
	}
	if len(audience) > 0 {
		payload["audience"] = audience
	}
	return payload
}

// serviceWindowArticleResult 用于草稿/预览：只装配内容与受众。
func serviceWindowArticleResult(cmd *cobra.Command, tool string, args map[string]any) (output.CommandResult, error) {
	return serviceWindowCall(cmd, tool, serviceWindowBuildArticleArgs(args, false))
}

// serviceWindowPublishResult 用于发布：在内容入参基础上带上发布模式。
func serviceWindowPublishResult(cmd *cobra.Command, tool string, args map[string]any) (output.CommandResult, error) {
	return serviceWindowCall(cmd, tool, serviceWindowBuildArticleArgs(args, true))
}

func serviceWindowFlagValue(cmd *cobra.Command, name string) string {
	return strings.TrimSpace(MustGetStringFlag(cmd, name))
}

// serviceWindowValidateContentSource 校验内容来源与正文/文档地址的条件必填。
// 内容对象在服务端同时要求 title 与 contentSource，因此在本地提前拦截。
func serviceWindowValidateContentSource(cmd *cobra.Command) error {
	if serviceWindowFlagValue(cmd, "title") == "" {
		return apperrors.NewValidation("文章内容必须提供 --title 标题")
	}
	source := serviceWindowFlagValue(cmd, "content-source")
	switch source {
	case "INLINE":
		content := serviceWindowFlagValue(cmd, "content")
		if content == "" {
			return apperrors.NewValidation("--content-source INLINE 时必须提供 --content 正文（V2 文档 JSON）")
		}
		if _, err := serviceWindowValidateV2Content(content); err != nil {
			return err
		}
	case "DOC_URL":
		if serviceWindowFlagValue(cmd, "doc-url") == "" {
			return apperrors.NewValidation("--content-source DOC_URL 时必须提供 --doc-url")
		}
	default:
		return apperrors.NewValidation("--content-source 仅支持 INLINE 或 DOC_URL")
	}
	return serviceWindowValidateCover(cmd)
}

// serviceWindowValidateCover 拦截把本地文件路径当封面 URL 传：服务窗端上按 URL
// 直接加载封面，本地路径必然裂图；CLI 不上传本地素材，非 URL 值（mediaId、
// recordId、裸文件名）也一律在参数边界拒绝。
func serviceWindowValidateCover(cmd *cobra.Command) error {
	cover := serviceWindowFlagValue(cmd, "cover")
	if cover == "" {
		return nil
	}
	lower := strings.ToLower(cover)
	if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") {
		return nil
	}
	// 只拦“明显是本地路径/句柄”的输入（绝对路径、. 相对路径、file://、Windows 盘符），
	// 其余交给服务端按 cover URL 校验，避免误伤未来可能出现的合法写法。
	localPath := strings.HasPrefix(cover, "/") || strings.HasPrefix(cover, "./") ||
		strings.HasPrefix(cover, "../") || strings.HasPrefix(lower, "file://") ||
		(len(cover) > 2 && cover[1] == ':' && (cover[2] == '\\' || cover[2] == '/'))
	if localPath {
		return apperrors.NewValidation("--cover 需要公网可访问的图片 URL，本地文件不能直接作为封面；先上传换到链接再传（如 https://static.dingtalk.com/media/...），也不要传 mediaId 或本地路径")
	}
	return nil
}

// serviceWindowValidateArticleContent 校验内容来源与受众的条件必填。
func serviceWindowValidateArticleContent(cmd *cobra.Command) error {
	if err := serviceWindowValidateContentSource(cmd); err != nil {
		return err
	}
	return serviceWindowValidateAudience(cmd)
}

// serviceWindowValidateAudience 校验发布受众：pushScope 与 tagKeys 成对。
func serviceWindowValidateAudience(cmd *cobra.Command) error {
	scope := serviceWindowFlagValue(cmd, "push-scope")
	tagKeys, _ := cmd.Flags().GetStringSlice("tag-keys")
	switch scope {
	case "":
		if len(tagKeys) > 0 {
			return apperrors.NewValidation("--tag-keys 只在 --push-scope TAG 时使用；全员发布不要传 --tag-keys")
		}
	case "ALL":
		if len(tagKeys) > 0 {
			return apperrors.NewValidation("--push-scope ALL 时不要传 --tag-keys")
		}
	case "TAG":
		if len(tagKeys) == 0 {
			return apperrors.NewValidation("--push-scope TAG 时必须提供 --tag-keys（可用 tag list 获取）")
		}
	default:
		return apperrors.NewValidation("--push-scope 仅支持 ALL 或 TAG")
	}
	return nil
}

// serviceWindowValidateContentSourceCommand 是 preview 的 Validate 适配器
// （LeafSpec.Validate 带位置参数签名）。
func serviceWindowValidateContentSourceCommand(cmd *cobra.Command, _ []string) error {
	return serviceWindowValidateContentSource(cmd)
}

// serviceWindowValidateArticleContentCommand 是 draft 的 Validate 适配器。
func serviceWindowValidateArticleContentCommand(cmd *cobra.Command, _ []string) error {
	return serviceWindowValidateArticleContent(cmd)
}

// serviceWindowArticleContentProvided 判断发布命令是否显式带了文章内容。
func serviceWindowArticleContentProvided(cmd *cobra.Command) bool {
	for _, name := range serviceWindowContentFlagNames {
		if cmd.Flags().Changed(name) {
			return true
		}
	}
	return false
}

// serviceWindowValidatePublish 校验发布模式、定时时间与内容/草稿二选一。
func serviceWindowValidatePublish(cmd *cobra.Command, _ []string) error {
	mode := serviceWindowFlagValue(cmd, "publish-mode")
	scheduleTime := serviceWindowFlagValue(cmd, "schedule-time")
	switch mode {
	case "IMMEDIATE":
		if scheduleTime != "" {
			return apperrors.NewValidation("--schedule-time 只在 --publish-mode SCHEDULE 时使用")
		}
	case "SCHEDULE":
		if scheduleTime == "" {
			return apperrors.NewValidation("--publish-mode SCHEDULE 时必须提供 --schedule-time")
		}
		if _, err := time.Parse(time.RFC3339, scheduleTime); err != nil {
			return apperrors.NewValidation("--schedule-time 必须是 RFC3339 时间，如 2026-12-08T16:00:00+08:00")
		}
	default:
		return apperrors.NewValidation("--publish-mode 仅支持 IMMEDIATE 或 SCHEDULE")
	}

	recordProvided := cmd.Flags().Changed("record-id")
	contentProvided := serviceWindowArticleContentProvided(cmd)
	if recordProvided && contentProvided {
		return apperrors.NewValidation("发布二选一：--record-id 基于草稿发布，不要再传文章内容；或省略 --record-id 直接带内容发布")
	}
	if recordProvided {
		recordID, _ := cmd.Flags().GetInt("record-id")
		if recordID < 1 {
			return apperrors.NewValidation("--record-id 必须是正整数")
		}
	}
	if !recordProvided && !contentProvided {
		return apperrors.NewValidation("发布需要 --record-id（基于草稿）或文章内容（至少 --title、--content-source 及正文/文档地址）")
	}
	if contentProvided {
		if serviceWindowFlagValue(cmd, "title") == "" || serviceWindowFlagValue(cmd, "content-source") == "" {
			return apperrors.NewValidation("直接发布内容时必须提供 --title 与 --content-source")
		}
		return serviceWindowValidateArticleContent(cmd)
	}
	return serviceWindowValidateAudience(cmd)
}

// serviceWindowUIDs 把逗号分隔的用户 uid 转为数字数组（去重、保序），
// 服务端 DTO 要求数值数组而不是字符串数组。
func serviceWindowUIDs(raw string) (any, error) {
	parts := strings.Split(raw, ",")
	uids := make([]int64, 0, len(parts))
	seen := make(map[int64]bool, len(parts))
	for index, part := range parts {
		part = strings.TrimSpace(part)
		if part == "" {
			return nil, apperrors.NewValidation(fmt.Sprintf("--uids 第 %d 项为空", index+1))
		}
		uid, err := strconv.ParseInt(part, 10, 64)
		if err != nil || uid <= 0 {
			return nil, apperrors.NewValidation(fmt.Sprintf("--uids 第 %d 项 %q 不是有效的用户 uid（正整数）", index+1, part))
		}
		if seen[uid] {
			continue
		}
		seen[uid] = true
		uids = append(uids, uid)
	}
	return uids, nil
}
