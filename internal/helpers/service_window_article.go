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
	"github.com/spf13/cobra"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd/contract"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
)

// service-window article：文章文档解析与文章数据统计；创作类（草稿/预览/发布）本期下线。
func newServiceWindowArticleGroup() *cobra.Command {
	articleCmd := newGroupCommand(&cobra.Command{
		Use:   serviceWindowArticleGroup,
		Short: "文档解析与数据统计",
		Long: `服务窗文章的文档解析与数据统计。

内容管理：resolve-doc 解析文档地址。
数据统计：stat 指标汇总、metric-users 指标触达用户、metric-user-count 指标触达用户数、comments 评论列表、list 文章列表。

本期只开放只读能力：article draft / article preview / article publish 因正文素材（图片、视频、附件）上传能力尚未就绪而下线，待素材方案落地后恢复。`,
		RunE: GroupRunE,
	})
	articleCmd.AddCommand(
		newServiceWindowArticleResolveDocCommand(),
		// 本期下线：文章创作类命令（草稿/预览/发布）依赖素材上传能力（正文图片/视频/附件），
		// 服务窗 DTO 尚未提供对应字段。素材上传方案落地后取消注释恢复注册，
		// 叶子构造函数与测试用例均按原样保留。
		// newServiceWindowArticleDraftCommand(),
		// newServiceWindowArticlePreviewCommand(),
		// newServiceWindowArticlePublishCommand(),
		newServiceWindowArticleStatCommand(),
		newServiceWindowArticleMetricUsersCommand(),
		newServiceWindowArticleMetricUserCountCommand(),
		newServiceWindowArticleCommentsCommand(),
		newServiceWindowArticleListCommand(),
	)
	return articleCmd
}

// ── 文章内容 flag 与参数声明 ─────────────────────────────

// serviceWindowContentExampleShell 是 help 示例里可直接粘贴的 V2 文档 JSON
// 字面量（单引号包裹，避免 shell 转义）。
const serviceWindowContentExampleShell = `'["root",{},["p",{},["span",{"data-type":"text"},["span",{"data-type":"leaf"},"正文内容"]]]]'`

// serviceWindowContentFlags 是 article 内容对象的平铺 flag（content 嵌套由
// serviceWindowBuildArticleArgs 装配）。
func serviceWindowContentFlags() []corecmd.FlagSpec {
	return []corecmd.FlagSpec{
		{Name: "title", Bind: "title", Trim: true, OmitEmpty: true,
			Usage: "文章标题（内容必填）"},
		{Name: "content-source", Bind: "contentSource", Trim: true, OmitEmpty: true,
			Enum:  []string{"INLINE", "DOC_URL"},
			Usage: "内容来源: INLINE(直接正文) 或 DOC_URL(钉钉文档地址)（内容必填）"},
		{Name: "content", Bind: "content", Trim: true, OmitEmpty: true,
			Input: []string{corecmd.InputFile, corecmd.InputStdin},
			Usage: "正文 V2 文档 JSON（--content-source INLINE 时必填，勿传 HTML）；支持 @文件或 - 标准输入"},
		{Name: "doc-url", Bind: "docUrl", Trim: true, OmitEmpty: true,
			Usage: "钉钉文档地址（--content-source DOC_URL 时必填），可先用 resolve-doc 规范化"},
		{Name: "cover", Bind: "cover", Trim: true, OmitEmpty: true,
			Usage: "封面图片公网 URL（建议 16:9、不超 5MB；本地文件需先上传换链接，不能传本地路径/mediaId）"},
		{Name: "content-type", Bind: "contentType", Trim: true, OmitEmpty: true,
			Usage: "内容类型，缺省按图文 ARTICLE 处理"},
		{Name: "plain-text-length", Bind: "plainTextLength", Kind: corecmd.KindInt,
			Usage: "正文纯文本字数；不传时由 CLI 从 V2 正文计算（传值则以服务端上限默认 10000 校验）"},
	}
}

// serviceWindowContentParams 与 serviceWindowContentFlags 一一对应。
func serviceWindowContentParams() []contract.ParamDecl {
	return []contract.ParamDecl{
		serviceWindowParam("title", "content.title", "string", "文章标题"),
		serviceWindowParam("content-source", "content.contentSource", "string", "内容来源 INLINE/DOC_URL"),
		serviceWindowParam("content", "content.content", "string", "正文 V2 文档 JSON（INLINE 必填，勿传 HTML）"),
		serviceWindowParam("doc-url", "content.docUrl", "string", "钉钉文档地址（DOC_URL 必填）"),
		serviceWindowParam("cover", "content.cover", "string", "封面图片公网 URL（建议 16:9，需公开可访；本地文件先上传）"),
		serviceWindowParam("content-type", "content.contentType", "string", "内容类型，缺省 ARTICLE"),
		serviceWindowParam("plain-text-length", "content.plainTextLength", "number", "正文纯文本字数"),
	}
}

// serviceWindowContentToggleFlags 是文章互动与统计开关，仅用户显式传参才下发。
func serviceWindowContentToggleFlags() []corecmd.FlagSpec {
	return []corecmd.FlagSpec{
		{Name: "comment-enable", Bind: "commentEnable", Kind: corecmd.KindBool,
			Usage: "开启评论；显式传 --comment-enable=false 可关闭"},
		{Name: "view-stat-enable", Bind: "viewStatEnable", Kind: corecmd.KindBool,
			Usage: "开启阅读统计；显式传 --view-stat-enable=false 可关闭"},
	}
}

func serviceWindowContentToggleParams() []contract.ParamDecl {
	return []contract.ParamDecl{
		serviceWindowParam("comment-enable", "commentEnable", "boolean", "开启评论"),
		serviceWindowParam("view-stat-enable", "viewStatEnable", "boolean", "开启阅读统计"),
	}
}

// serviceWindowAudienceFlags 是发布受众的平铺 flag。
func serviceWindowAudienceFlags() []corecmd.FlagSpec {
	return []corecmd.FlagSpec{
		{Name: "push-scope", Bind: "pushScope", Trim: true, OmitEmpty: true,
			Enum:  []string{"ALL", "TAG"},
			Usage: "推送范围: ALL(全员) 或 TAG(按标签)；不传由服务端取默认受众"},
		{Name: "tag-keys", Bind: "tagKeys", Kind: corecmd.KindStringSlice,
			Usage: "标签 key 列表（--push-scope TAG 时必填），可重复传或逗号分隔；key 由 tag list 获取"},
	}
}

func serviceWindowAudienceParams() []contract.ParamDecl {
	return []contract.ParamDecl{
		serviceWindowParam("push-scope", "audience.pushScope", "string", "推送范围 ALL/TAG"),
		serviceWindowParam("tag-keys", "audience.tagKeys", "array", "标签 key 列表（TAG 范围必填）"),
	}
}

// serviceWindowMergeParams 拼接多组参数声明，保持声明顺序。
func serviceWindowMergeParams(groups ...[]contract.ParamDecl) []contract.ParamDecl {
	merged := make([]contract.ParamDecl, 0, 8)
	for _, group := range groups {
		merged = append(merged, group...)
	}
	return merged
}

func serviceWindowAppendFlags(groups ...[]corecmd.FlagSpec) []corecmd.FlagSpec {
	merged := make([]corecmd.FlagSpec, 0, 10)
	for _, group := range groups {
		merged = append(merged, group...)
	}
	return merged
}

// ── 内容管理与解析 ───────────────────────────────────────

func newServiceWindowArticleResolveDocCommand() *cobra.Command {
	return NewLeafCommand(LeafSpec{
		Use:           "resolve-doc",
		Short:         "解析钉钉文档地址",
		Long:          "解析钉钉文档地址，返回规范化 url、site 与 type 元信息。支持 alidocs.dingtalk.com 的完整链接或分享短链（如 https://alidocs.dingtalk.com/i/xxx）。本命令只做链接解析，不写任何数据。",
		Example:       "  dws service-window article resolve-doc --doc-url https://alidocs.dingtalk.com/i/xxx --format json",
		OutputRollout: output.RolloutUnifiedActive,
		Server:        serviceWindowServerID,
		Tool:          "get_doc_content_meta",
		Flags: []corecmd.FlagSpec{
			{Name: "doc-url", Bind: "docUrl", Required: true, Trim: true,
				Usage: "待解析的钉钉文档地址（必填）"},
		},
		Safety:     serviceWindowReadSafety(),
		ResultCall: serviceWindowCall,
		Contract: corecmd.ContractDecl{
			Identity:    serviceWindowIdentity("get_doc_content_meta", serviceWindowArticleGroup, "service-window article resolve-doc"),
			Description: "解析钉钉文档地址，返回规范化 URL、站点与类型元信息",
			Result:      serviceWindowResult("文档元信息（规范化 url、site、type）"),
			Interface:   serviceWindowInterface("get_doc_content_meta"),
			Selection: contract.SelectionSpec{
				AgentSummary: "解析钉钉文档地址，拿到规范化链接与类型",
				UseWhen:      []string{"用户给的文档链接需要先确认可解析、或需要规范化后的 url"},
				AvoidWhen:    []string{"已知完整可用的 alidocs 链接时可以不预解析"},
				Examples:     []string{"dws service-window article resolve-doc --doc-url https://alidocs.dingtalk.com/i/xxx --format json"},
			},
			Parameters: []contract.ParamDecl{
				serviceWindowRequiredParam("doc-url", "docUrl", "string", "待解析的钉钉文档地址"),
			},
		},
	})
}

func newServiceWindowArticleDraftCommand() *cobra.Command {
	// 本期下线（未注册）：正文素材上传能力就绪后再挂回 article 组。
	return NewLeafCommand(LeafSpec{
		Use:           "draft",
		Short:         "创建文章草稿（写操作）",
		Long:          "创建服务窗文章草稿并持久化，返回草稿 recordId，后续用 article publish --record-id 发布。\n\n内容至少提供 --title 与 --content-source：INLINE 时用 --content 传正文 V2 文档 JSON（与 Web 编辑器一致，不能传 HTML）；DOC_URL 时用 --doc-url（建议先用 article resolve-doc 规范化）。受众可选：--push-scope ALL 全员，或 --push-scope TAG 配合 --tag-keys 按标签推送。",
		Example:       "  dws service-window article draft --title 季度总结 --content-source INLINE --content " + serviceWindowContentExampleShell + " --format json",
		OutputRollout: output.RolloutUnifiedActive,
		Server:        serviceWindowServerID,
		Tool:          "create_article_draft",
		Flags: serviceWindowAppendFlags(
			serviceWindowContentFlags(),
			serviceWindowAudienceFlags(),
			serviceWindowContentToggleFlags(),
			[]corecmd.FlagSpec{serviceWindowSwAccountFlag()},
		),
		Safety:     serviceWindowDraftSafety(),
		Validate:   serviceWindowValidateArticleContentCommand,
		ResultCall: serviceWindowArticleResult,
		Contract: corecmd.ContractDecl{
			DryRun:      &contract.DryRunSpec{PreviewKind: contract.DryRunPreviewRequest, RemoteReads: false},
			Identity:    serviceWindowIdentity("create_article_draft", serviceWindowArticleGroup, "service-window article draft"),
			Description: "创建服务窗文章草稿并持久化，返回草稿 recordId",
			Result:      serviceWindowResult("草稿创建结果，含草稿 recordId"),
			Interface:   serviceWindowInterface("create_article_draft"),
			Selection: contract.SelectionSpec{
				AgentSummary: "创建服务窗文章草稿，返回可发布的 recordId",
				UseWhen: []string{
					"用户要写一篇服务窗文章并希望先保存草稿、后续再发布",
					"用户要基于已有内容/文档创建可复用的草稿记录",
				},
				AvoidWhen: []string{
					"只想看渲染效果、不需要草稿记录时用 article preview",
					"草稿已存在、要直接发布时用 article publish --record-id",
				},
				Examples: []string{
					"dws service-window article draft --title 季度总结 --content-source INLINE --content " + serviceWindowContentExampleShell + " --format json",
					"dws service-window article draft --title 季度总结 --content-source DOC_URL --doc-url https://alidocs.dingtalk.com/i/xxx --format json",
				},
			},
			Parameters: serviceWindowMergeParams(
				serviceWindowContentParams(),
				serviceWindowAudienceParams(),
				serviceWindowContentToggleParams(),
				[]contract.ParamDecl{serviceWindowSwAccountParam()},
			),
		},
	})
}

// newServiceWindowArticlePreviewCommand 本期下线（未注册）：正文素材上传能力就绪后
// 再挂回 article 组；预览不产生草稿记录，但仍属写操作（write/medium）。
func newServiceWindowArticlePreviewCommand() *cobra.Command {
	return NewLeafCommand(LeafSpec{
		Use:           "preview",
		Short:         "预览文章（发给本人）",
		Long:          "创建文章预览并发送给操作人本人查看渲染效果。预览不产生草稿记录、也不向关注者发布；草稿保存与正式发布本期未开放。预览不接受 --push-scope/--tag-keys。",
		Example:       "  dws service-window article preview --title 季度总结 --content-source INLINE --content " + serviceWindowContentExampleShell + " --format json",
		OutputRollout: output.RolloutUnifiedActive,
		Server:        serviceWindowServerID,
		Tool:          "create_article_preview",
		Flags: serviceWindowAppendFlags(
			serviceWindowContentFlags(),
			serviceWindowContentToggleFlags(),
			[]corecmd.FlagSpec{serviceWindowSwAccountFlag()},
		),
		Safety:     serviceWindowDraftSafety(),
		Validate:   serviceWindowValidateContentSourceCommand,
		ResultCall: serviceWindowArticleResult,
		Contract: corecmd.ContractDecl{
			DryRun:      &contract.DryRunSpec{PreviewKind: contract.DryRunPreviewRequest, RemoteReads: false},
			Identity:    serviceWindowIdentity("create_article_preview", serviceWindowArticleGroup, "service-window article preview"),
			Description: "创建文章预览并发送给操作人本人",
			Result:      serviceWindowResult("预览发送结果"),
			Interface:   serviceWindowInterface("create_article_preview"),
			Selection: contract.SelectionSpec{
				AgentSummary: "把文章渲染效果预览给操作人本人",
				UseWhen:      []string{"用户想先确认排版/渲染效果"},
				AvoidWhen: []string{
					"需要持久化草稿记录：本期未开放，如实告知用户暂不支持",
					"需要正式发布给关注者：本期未开放，如实告知用户暂不支持",
				},
				Examples: []string{"dws service-window article preview --title 季度总结 --content-source INLINE --content " + serviceWindowContentExampleShell + " --format json"},
			},
			Parameters: serviceWindowMergeParams(
				serviceWindowContentParams(),
				serviceWindowContentToggleParams(),
				[]contract.ParamDecl{serviceWindowSwAccountParam()},
			),
		},
	})
}

func newServiceWindowArticlePublishCommand() *cobra.Command {
	// 本期下线（未注册）：正文素材上传能力就绪后再挂回 article 组。
	return NewLeafCommand(LeafSpec{
		Use:   "publish",
		Short: "发布文章（立即/定时，写操作）",
		Long: `发布服务窗文章，面向服务窗关注者（不是群消息或 DING）。

两种发布方式，二选一：
  1. 基于草稿：--record-id <草稿ID>（推荐，先用 article draft 保存草稿）
  2. 直接带内容：--title + --content-source 及正文/文档地址

发布模式：--publish-mode IMMEDIATE 立即发布；--publish-mode SCHEDULE 定时发布且必须传 --schedule-time（RFC3339，如 2026-12-08T16:00:00+08:00）。
受众：--push-scope ALL 全员，或 --push-scope TAG 配合 --tag-keys 按标签；不传由服务端取默认受众。`,
		Example:       "  dws service-window article publish --record-id 123 --publish-mode IMMEDIATE --format json",
		OutputRollout: output.RolloutUnifiedActive,
		Server:        serviceWindowServerID,
		Tool:          "create_article_publish",
		Flags: serviceWindowAppendFlags(
			[]corecmd.FlagSpec{
				{Name: "record-id", Bind: "recordId", Kind: corecmd.KindInt,
					Usage: "草稿记录 ID；传了表示基于草稿发布，与直接内容二选一"},
				{Name: "publish-mode", Bind: "publishMode", Required: true, Trim: true,
					Enum:  []string{"IMMEDIATE", "SCHEDULE"},
					Usage: "发布模式: IMMEDIATE(立即) 或 SCHEDULE(定时)（必填）"},
				{Name: "schedule-time", Bind: "scheduleTime", Trim: true, OmitEmpty: true,
					Format: "date-time",
					Usage:  "定时发布时间，RFC3339 格式（--publish-mode SCHEDULE 时必填）"},
			},
			serviceWindowContentFlags(),
			serviceWindowAudienceFlags(),
			serviceWindowContentToggleFlags(),
			[]corecmd.FlagSpec{serviceWindowSwAccountFlag()},
		),
		Safety:     serviceWindowPublishSafety(),
		Validate:   serviceWindowValidatePublish,
		ResultCall: serviceWindowPublishResult,
		Contract: corecmd.ContractDecl{
			DryRun:      &contract.DryRunSpec{PreviewKind: contract.DryRunPreviewRequest, RemoteReads: false},
			Identity:    serviceWindowIdentity("create_article_publish", serviceWindowArticleGroup, "service-window article publish"),
			Description: "发布服务窗文章（基于草稿 recordId 或直接内容，立即或定时）",
			Result:      serviceWindowResult("发布结果，含发布后的文章记录信息"),
			Interface:   serviceWindowInterface("create_article_publish"),
			Selection: contract.SelectionSpec{
				AgentSummary: "发布服务窗文章给关注者，支持立即发布与定时发布",
				UseWhen: []string{
					"用户要把已保存的草稿发布出去",
					"用户要立即或定时发布一篇新文章给服务窗关注者",
				},
				AvoidWhen: []string{
					"只想确认渲染效果时用 article preview",
					"只想保存不发布时用 article draft",
					"发群消息或 DING 不属于服务窗文章发布，用 dws chat 或 DING 能力",
				},
				Examples: []string{
					"dws service-window article publish --record-id 123 --publish-mode IMMEDIATE --format json",
					"dws service-window article publish --record-id 123 --publish-mode SCHEDULE --schedule-time 2026-12-08T16:00:00+08:00 --format json",
				},
			},
			Parameters: serviceWindowMergeParams(
				[]contract.ParamDecl{
					serviceWindowParam("record-id", "recordId", "integer", "草稿记录 ID，与直接内容二选一"),
					serviceWindowRequiredParam("publish-mode", "publishMode", "string", "发布模式 IMMEDIATE/SCHEDULE"),
					serviceWindowParam("schedule-time", "scheduleTime", "string", "定时发布时间，RFC3339"),
				},
				serviceWindowContentParams(),
				serviceWindowAudienceParams(),
				serviceWindowContentToggleParams(),
				[]contract.ParamDecl{serviceWindowSwAccountParam()},
			),
		},
	})
}

// ── 文章数据统计 ─────────────────────────────────────────

func newServiceWindowArticleStatCommand() *cobra.Command {
	return NewLeafCommand(LeafSpec{
		Use:           "stat",
		Short:         "文章指标汇总",
		Long:          "查询指定文章的指标汇总：阅读/点赞/评论的 UV 与次数（visitUv/visitPv/likeUv/likeCount/commentUv/commentCount/commentOver2Uv）。recordId 为文章记录 ID，可通过 article list 获取。",
		Example:       "  dws service-window article stat --record-id 123 --format json",
		OutputRollout: output.RolloutUnifiedActive,
		Server:        serviceWindowServerID,
		Tool:          "get_article_stat_summary",
		Flags: []corecmd.FlagSpec{
			serviceWindowRecordIDFlag(),
			serviceWindowSwAccountFlag(),
		},
		Safety:     serviceWindowReadSafety(),
		ResultCall: serviceWindowCall,
		Contract: corecmd.ContractDecl{
			Identity:    serviceWindowIdentity("get_article_stat_summary", serviceWindowArticleGroup, "service-window article stat"),
			Description: "查询文章阅读/点赞/评论的 UV 与次数汇总",
			Result:      serviceWindowResult("文章指标汇总（阅读/点赞/评论 UV 与次数）"),
			Interface:   serviceWindowInterface("get_article_stat_summary"),
			Selection: contract.SelectionSpec{
				AgentSummary: "查询单篇文章的阅读、点赞、评论汇总数据",
				UseWhen:      []string{"用户问某篇文章的阅读量、点赞数、评论数等汇总指标"},
				AvoidWhen:    []string{"要具体用户名单时用 article metric-users；要评论内容时用 article comments"},
				Examples:     []string{"dws service-window article stat --record-id 123 --format json"},
			},
			Parameters: []contract.ParamDecl{
				serviceWindowRecordIDParam(),
				serviceWindowSwAccountParam(),
			},
		},
	})
}

func newServiceWindowArticleMetricUsersCommand() *cobra.Command {
	return NewLeafCommand(LeafSpec{
		Use:           "metric-users",
		Short:         "指标触达用户列表",
		Long:          "分页获取某文章某指标触达的用户 uid 列表（不含评论内容）。metric 取 VISIT（与 READ 等价）/LIKE/COMMENT；offset 从 0 起，size 默认 10、上限 200。",
		Example:       "  dws service-window article metric-users --record-id 123 --metric LIKE --format json",
		OutputRollout: output.RolloutUnifiedActive,
		Server:        serviceWindowServerID,
		Tool:          "list_article_metric_users",
		Flags: []corecmd.FlagSpec{
			serviceWindowRecordIDFlag(),
			serviceWindowMetricFlag(),
			serviceWindowOffsetFlag(),
			serviceWindowSizeFlag(),
			serviceWindowSwAccountFlag(),
		},
		Safety:     serviceWindowReadSafety(),
		Validate:   serviceWindowValidatePageSize,
		ResultCall: serviceWindowCall,
		Contract: corecmd.ContractDecl{
			Identity:    serviceWindowIdentity("list_article_metric_users", serviceWindowArticleGroup, "service-window article metric-users"),
			Description: "分页查询某文章某指标触达的用户 uid 列表",
			Result:      serviceWindowResult("指标触达用户 uid 列表与分页信息"),
			Interface:   serviceWindowInterface("list_article_metric_users"),
			Selection: contract.SelectionSpec{
				AgentSummary: "列出某文章某指标触达的用户 uid",
				UseWhen:      []string{"用户要阅读/点赞/评论过某篇文章的具体用户 uid"},
				AvoidWhen:    []string{"只要总数时用 article metric-user-count；要评论内容时用 article comments"},
				Examples:     []string{"dws service-window article metric-users --record-id 123 --metric LIKE --format json"},
			},
			Parameters: []contract.ParamDecl{
				serviceWindowRecordIDParam(),
				serviceWindowMetricParam(),
				serviceWindowOffsetParam(),
				serviceWindowSizeParam(),
				serviceWindowSwAccountParam(),
			},
		},
	})
}

func newServiceWindowArticleMetricUserCountCommand() *cobra.Command {
	return NewLeafCommand(LeafSpec{
		Use:           "metric-user-count",
		Short:         "指标触达用户数",
		Long:          "统计某文章某指标触达用户总数，仅返回数字。metric 取 VISIT（与 READ 等价）/LIKE/COMMENT；需要用户明细时用 article metric-users。",
		Example:       "  dws service-window article metric-user-count --record-id 123 --metric VISIT --format json",
		OutputRollout: output.RolloutUnifiedActive,
		Server:        serviceWindowServerID,
		Tool:          "get_article_metric_user_count",
		Flags: []corecmd.FlagSpec{
			serviceWindowRecordIDFlag(),
			serviceWindowMetricFlag(),
			serviceWindowSwAccountFlag(),
		},
		Safety:     serviceWindowReadSafety(),
		ResultCall: serviceWindowCall,
		Contract: corecmd.ContractDecl{
			Identity:    serviceWindowIdentity("get_article_metric_user_count", serviceWindowArticleGroup, "service-window article metric-user-count"),
			Description: "统计某文章某指标触达用户总数",
			Result:      serviceWindowResult("指标触达用户总数"),
			Interface:   serviceWindowInterface("get_article_metric_user_count"),
			Selection: contract.SelectionSpec{
				AgentSummary: "返回某文章某指标触达的用户数",
				UseWhen:      []string{"用户只问阅读/点赞/评论人数，不需要用户明细"},
				AvoidWhen:    []string{"需要 uid 明细时用 article metric-users"},
				Examples:     []string{"dws service-window article metric-user-count --record-id 123 --metric VISIT --format json"},
			},
			Parameters: []contract.ParamDecl{
				serviceWindowRecordIDParam(),
				serviceWindowMetricParam(),
				serviceWindowSwAccountParam(),
			},
		},
	})
}

func newServiceWindowArticleCommentsCommand() *cobra.Command {
	return NewLeafCommand(LeafSpec{
		Use:           "comments",
		Short:         "文章评论列表",
		Long:          "分页获取指定文章的完整评论列表，含评论人 uid、内容、时间、精选/置顶标记与点赞数。只要评论用户 ID 集合时用 article metric-users --metric COMMENT。offset 从 0 起，size 默认 10、上限 200。",
		Example:       "  dws service-window article comments --record-id 123 --format json",
		OutputRollout: output.RolloutUnifiedActive,
		Server:        serviceWindowServerID,
		Tool:          "list_article_comments",
		Flags: []corecmd.FlagSpec{
			serviceWindowRecordIDFlag(),
			serviceWindowOffsetFlag(),
			serviceWindowSizeFlag(),
			serviceWindowSwAccountFlag(),
		},
		Safety:     serviceWindowReadSafety(),
		Validate:   serviceWindowValidatePageSize,
		ResultCall: serviceWindowCall,
		Contract: corecmd.ContractDecl{
			Identity:    serviceWindowIdentity("list_article_comments", serviceWindowArticleGroup, "service-window article comments"),
			Description: "分页查询文章评论列表（含评论人与内容）",
			Result:      serviceWindowResult("评论列表与分页信息"),
			Interface:   serviceWindowInterface("list_article_comments"),
			Selection: contract.SelectionSpec{
				AgentSummary: "查看某篇文章的评论内容与评论人",
				UseWhen:      []string{"用户要看文章评论详情、精选/置顶评论或评论点赞"},
				AvoidWhen:    []string{"只要评论用户 ID 时用 article metric-users --metric COMMENT"},
				Examples:     []string{"dws service-window article comments --record-id 123 --format json"},
			},
			Parameters: []contract.ParamDecl{
				serviceWindowRecordIDParam(),
				serviceWindowOffsetParam(),
				serviceWindowSizeParam(),
				serviceWindowSwAccountParam(),
			},
		},
	})
}

func newServiceWindowArticleListCommand() *cobra.Command {
	return NewLeafCommand(LeafSpec{
		Use:           "list",
		Short:         "文章列表（含草稿）",
		Long:          "分页获取服务窗文章列表，可查看已发布（PUBLISHED，默认）或草稿（DRAFT）。startTime/endTime 为 RFC3339 发布时间范围；offset 从 0 起，size 默认 10、上限 200。查列表后可用 article stat / comments 深入单篇。",
		Example:       "  dws service-window article list --record-state PUBLISHED --format json",
		OutputRollout: output.RolloutUnifiedActive,
		Server:        serviceWindowServerID,
		Tool:          "list_articles",
		Flags: []corecmd.FlagSpec{
			{Name: "record-state", Bind: "recordState", Trim: true, OmitEmpty: true,
				Enum:  []string{"PUBLISHED", "DRAFT"},
				Usage: "记录状态: PUBLISHED(默认，已发布) 或 DRAFT(草稿)"},
			{Name: "created-by-me", Bind: "createdByMe", Kind: corecmd.KindBool,
				Usage: "只看当前操作人创建的文章"},
			{Name: "start-time", Bind: "startTime", Trim: true, OmitEmpty: true, Format: "date-time",
				Usage: "发布时间起点，RFC3339 格式"},
			{Name: "end-time", Bind: "endTime", Trim: true, OmitEmpty: true, Format: "date-time",
				Usage: "发布时间终点，RFC3339 格式"},
			serviceWindowOffsetFlag(),
			serviceWindowSizeFlag(),
			serviceWindowSwAccountFlag(),
		},
		Safety:     serviceWindowReadSafety(),
		Validate:   serviceWindowValidatePageSize,
		ResultCall: serviceWindowCall,
		Contract: corecmd.ContractDecl{
			Identity:    serviceWindowIdentity("list_articles", serviceWindowArticleGroup, "service-window article list"),
			Description: "分页查询服务窗文章列表（已发布或草稿）",
			Result:      serviceWindowResult("文章列表（标题/状态/发布时间等）与分页信息"),
			Interface:   serviceWindowInterface("list_articles"),
			Selection: contract.SelectionSpec{
				AgentSummary: "分页列出服务窗文章，含草稿与已发布",
				UseWhen: []string{
					"用户要看服务窗已发布文章列表，或找回自己的草稿 recordId",
					"需要文章 recordId 继续查 stat/comments/metric-users",
				},
				AvoidWhen: []string{
					"查当前用户关注服务窗的可见文章用 my articles",
					"查发给自己的推送消息用 my messages",
				},
				Examples: []string{
					"dws service-window article list --record-state PUBLISHED --format json",
					"dws service-window article list --record-state DRAFT --created-by-me --format json",
				},
			},
			Parameters: []contract.ParamDecl{
				serviceWindowParam("record-state", "recordState", "string", "记录状态 PUBLISHED/DRAFT"),
				serviceWindowParam("created-by-me", "createdByMe", "boolean", "只看自己创建的文章"),
				serviceWindowParam("start-time", "startTime", "string", "发布时间起点，RFC3339"),
				serviceWindowParam("end-time", "endTime", "string", "发布时间终点，RFC3339"),
				serviceWindowOffsetParam(),
				serviceWindowSizeParam(),
				serviceWindowSwAccountParam(),
			},
		},
	})
}
