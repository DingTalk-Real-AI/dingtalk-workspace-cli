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

// service-window my：当前用户本人数据自查（uid 由平台按登录身份注入）。
func newServiceWindowMyGroup() *cobra.Command {
	myCmd := newGroupCommand(&cobra.Command{
		Use:   serviceWindowMyGroup,
		Short: "我的关注、推送与可见文章",
		Long: `当前用户本人视角的服务窗数据：我关注的服务窗、我收到的推送、我关注服务窗的可见文章。

uid 由平台按当前登录身份注入，无需也无法传入；这些命令只返回本人数据，
与 article/tag/follower 的管理员视角不同。`,
		RunE: GroupRunE,
	})
	myCmd.AddCommand(
		newServiceWindowMyAccountsCommand(),
		newServiceWindowMyMessagesCommand(),
		newServiceWindowMyArticlesCommand(),
	)
	return myCmd
}

// service-window follower：服务窗关注人（管理员视角）。
func newServiceWindowFollowerGroup() *cobra.Command {
	followerCmd := newGroupCommand(&cobra.Command{
		Use:   serviceWindowFollowerGroup,
		Short: "服务窗关注人（管理员视角）",
		Long: `管理员视角分页查看服务窗关注人名单，可按粉丝标签过滤。

普通用户查自己关注的服务窗请用 my accounts；本组需要企业管理员权限（CRM 应用权限）。`,
		RunE: GroupRunE,
	})
	followerCmd.AddCommand(newServiceWindowFollowerListCommand())
	return followerCmd
}

// serviceWindowOptionalTagKeyFlag 用于可选的标签过滤（follower list）。
func serviceWindowOptionalTagKeyFlag() corecmd.FlagSpec {
	return corecmd.FlagSpec{
		Name: "tag-key", Bind: "tagKey", Trim: true, OmitEmpty: true,
		Usage: "按粉丝标签过滤，tagKey 可通过 tag list 获取；不传查看全部关注人",
	}
}

func serviceWindowOptionalTagKeyParam() contract.ParamDecl {
	return serviceWindowParam("tag-key", "tagKey", "string", "按粉丝标签过滤，不传查看全部")
}

func newServiceWindowMyAccountsCommand() *cobra.Command {
	return NewLeafCommand(LeafSpec{
		Use:           "accounts",
		Short:         "我关注的服务窗",
		Long:          "获取当前用户本人关注的服务窗列表，返回服务窗 id、swAccountId、名称与 logo。这是用户视角；管理员查服务窗粉丝名单用 follower list。my messages / my articles 可用返回的 id 作为 --account-id 指定服务窗。",
		Example:       "  dws service-window my accounts --format json",
		OutputRollout: output.RolloutUnifiedActive,
		Server:        serviceWindowServerID,
		Tool:          "list_followed_accounts",
		Safety:        serviceWindowReadSafety(),
		ResultCall:    serviceWindowCall,
		Contract: corecmd.ContractDecl{
			Identity:    serviceWindowIdentity("list_followed_accounts", serviceWindowMyGroup, "service-window my accounts"),
			Description: "查询当前用户关注的服务窗列表",
			Result:      serviceWindowResult("当前用户关注的服务窗（id/swAccountId/名称/logo）"),
			Interface:   serviceWindowInterface("list_followed_accounts"),
			Selection: contract.SelectionSpec{
				AgentSummary: "列出我关注的服务窗，拿 accountId",
				UseWhen:      []string{"用户要确认自己关注了哪些服务窗，或需要服务窗 id 作为 my messages / my articles 的 --account-id"},
				AvoidWhen: []string{
					"管理员要查服务窗关注人名单时用 follower list",
					"查询企业内部通讯录用 dws contact",
				},
				Examples: []string{"dws service-window my accounts --format json"},
			},
		},
	})
}

func newServiceWindowMyMessagesCommand() *cobra.Command {
	return NewLeafCommand(LeafSpec{
		Use:           "messages",
		Short:         "我收到的推送",
		Long:          "分页获取发给当前用户的系统推送消息记录（pushId/标题/摘要/发送时间/状态）。查订阅的文章内容用 my articles；--account-id 可选（my accounts 返回的 id），不传聚合查询全部关注服务窗；offset 从 0 起，size 默认 10、上限 200。",
		Example:       "  dws service-window my messages --format json",
		OutputRollout: output.RolloutUnifiedActive,
		Server:        serviceWindowServerID,
		Tool:          "list_pushed_messages",
		Flags: []corecmd.FlagSpec{
			serviceWindowAccountIDFlag(),
			serviceWindowOffsetFlag(),
			serviceWindowSizeFlag(),
		},
		Safety:     serviceWindowReadSafety(),
		Validate:   serviceWindowValidatePageSize,
		ResultCall: serviceWindowCall,
		Contract: corecmd.ContractDecl{
			Identity:    serviceWindowIdentity("list_pushed_messages", serviceWindowMyGroup, "service-window my messages"),
			Description: "分页查询发给当前用户的推送消息",
			Result:      serviceWindowResult("推送消息列表（pushId/标题/摘要/时间/状态）与分页信息"),
			Interface:   serviceWindowInterface("list_pushed_messages"),
			Selection: contract.SelectionSpec{
				AgentSummary: "查看我收到的服务窗推送消息",
				UseWhen:      []string{"用户要查自己收到的服务窗推送记录"},
				AvoidWhen: []string{
					"要看文章内容本身时用 my articles",
					"群消息、单聊消息用 dws chat，不属于服务窗推送",
				},
				Examples: []string{"dws service-window my messages --format json"},
			},
			Parameters: []contract.ParamDecl{
				serviceWindowAccountIDParam(),
				serviceWindowOffsetParam(),
				serviceWindowSizeParam(),
			},
		},
	})
}

func newServiceWindowMyArticlesCommand() *cobra.Command {
	return NewLeafCommand(LeafSpec{
		Use:           "articles",
		Short:         "我关注服务窗的可见文章",
		Long:          "分页获取当前用户关注服务窗的可见文章列表（长文内容，含标题/摘要/封面/发布时间）。--account-id 可选（my accounts 返回的 id），不传聚合查询全部关注服务窗；startTime/endTime 为 RFC3339；offset 从 0 起，size 默认 10、上限 200。",
		Example:       "  dws service-window my articles --format json",
		OutputRollout: output.RolloutUnifiedActive,
		Server:        serviceWindowServerID,
		Tool:          "list_followed_articles",
		Flags: []corecmd.FlagSpec{
			{Name: "start-time", Bind: "startTime", Trim: true, OmitEmpty: true, Format: "date-time",
				Usage: "发布时间起点，RFC3339 格式"},
			{Name: "end-time", Bind: "endTime", Trim: true, OmitEmpty: true, Format: "date-time",
				Usage: "发布时间终点，RFC3339 格式"},
			serviceWindowAccountIDFlag(),
			serviceWindowOffsetFlag(),
			serviceWindowSizeFlag(),
		},
		Safety:     serviceWindowReadSafety(),
		Validate:   serviceWindowValidatePageSize,
		ResultCall: serviceWindowCall,
		Contract: corecmd.ContractDecl{
			Identity:    serviceWindowIdentity("list_followed_articles", serviceWindowMyGroup, "service-window my articles"),
			Description: "分页查询我关注服务窗的可见文章",
			Result:      serviceWindowResult("可见文章列表（标题/摘要/封面/发布时间）与分页信息"),
			Interface:   serviceWindowInterface("list_followed_articles"),
			Selection: contract.SelectionSpec{
				AgentSummary: "查看我关注服务窗的可见文章",
				UseWhen:      []string{"用户要以订阅者视角浏览服务窗文章内容"},
				AvoidWhen: []string{
					"管理员要管理文章列表、草稿或发布时用 article list",
					"要查推送记录时用 my messages",
				},
				Examples: []string{"dws service-window my articles --format json"},
			},
			Parameters: []contract.ParamDecl{
				serviceWindowParam("start-time", "startTime", "string", "发布时间起点，RFC3339"),
				serviceWindowParam("end-time", "endTime", "string", "发布时间终点，RFC3339"),
				serviceWindowAccountIDParam(),
				serviceWindowOffsetParam(),
				serviceWindowSizeParam(),
			},
		},
	})
}

func newServiceWindowFollowerListCommand() *cobra.Command {
	return NewLeafCommand(LeafSpec{
		Use:   "list",
		Short: "服务窗关注人（管理员视角）",
		Long: `管理员视角分页获取指定服务窗的关注人名单，可按粉丝标签 tagKey 过滤。

游标分页：首次不传 --cursor，翻页传上一页返回的 nextCursor；--page-size 默认 10。
--skip-count 为 true 时服务端不统计总数，total 返回 -1（大名单更快）。`,
		Example:       "  dws service-window follower list --page-size 20 --format json",
		OutputRollout: output.RolloutUnifiedActive,
		Server:        serviceWindowServerID,
		Tool:          "list_service_window_followers",
		Flags: []corecmd.FlagSpec{
			{Name: "cursor", Bind: "cursor", Kind: corecmd.KindInt,
				Usage: "游标；首次不传，翻页传上一页返回的 nextCursor"},
			{Name: "page-size", Bind: "pageSize", Kind: corecmd.KindInt, ArgDefault: "10",
				Usage: "每页条数（默认 10）"},
			{Name: "skip-count", Bind: "skipCount", Kind: corecmd.KindBool,
				Usage: "不统计总数（total 返回 -1），大名单查询更快"},
			serviceWindowOptionalTagKeyFlag(),
			serviceWindowSwAccountFlag(),
		},
		Safety:     serviceWindowReadSafety(),
		ResultCall: serviceWindowCall,
		Contract: corecmd.ContractDecl{
			Identity:    serviceWindowIdentity("list_service_window_followers", serviceWindowFollowerGroup, "service-window follower list"),
			Description: "管理员视角分页查询服务窗关注人名单，可按标签过滤",
			Result:      serviceWindowResult("关注人名单、总数与 nextCursor 分页信息"),
			Interface:   serviceWindowInterface("list_service_window_followers"),
			Selection: contract.SelectionSpec{
				AgentSummary: "管理员分页查看服务窗关注人，可按标签过滤",
				UseWhen:      []string{"管理员要导出/浏览服务窗关注人名单，或按标签筛选关注人"},
				AvoidWhen: []string{
					"普通用户查自己关注的服务窗用 my accounts",
					"查某个标签下的成员用 tag followers",
				},
				Examples: []string{
					"dws service-window follower list --page-size 20 --format json",
					"dws service-window follower list --tag-key <tagKey> --skip-count --format json",
				},
			},
			Parameters: []contract.ParamDecl{
				serviceWindowParam("cursor", "cursor", "integer", "游标，首次不传"),
				serviceWindowParam("page-size", "pageSize", "integer", "每页条数，默认 10"),
				serviceWindowParam("skip-count", "skipCount", "boolean", "不统计总数"),
				serviceWindowOptionalTagKeyParam(),
				serviceWindowSwAccountParam(),
			},
		},
	})
}
