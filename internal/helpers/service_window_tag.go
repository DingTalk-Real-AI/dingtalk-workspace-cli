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

// service-window tag：粉丝标签管理与批量打标。
func newServiceWindowTagGroup() *cobra.Command {
	tagCmd := newGroupCommand(&cobra.Command{
		Use:   serviceWindowTagGroup,
		Short: "粉丝标签与打标",
		Long: `服务窗粉丝标签管理：查看标签、创建/删除标签、查看标签成员、批量打标与取消标签。

tagKey 是标签元数据 uuid，先执行 tag list 获取；打标用户 uid 为通讯录用户 uid，多个用逗号分隔。`,
		RunE: GroupRunE,
	})
	tagCmd.AddCommand(
		newServiceWindowTagListCommand(),
		newServiceWindowTagCreateCommand(),
		newServiceWindowTagDeleteCommand(),
		newServiceWindowTagFollowersCommand(),
		newServiceWindowTagAddUsersCommand(),
		newServiceWindowTagRemoveUsersCommand(),
	)
	return tagCmd
}

// serviceWindowUIDsFlag 把逗号分隔的 uid 转为服务端要求的数值数组。
func serviceWindowUIDsFlag() corecmd.FlagSpec {
	return corecmd.FlagSpec{
		Name: "uids", Bind: "uids", Required: true, Trim: true,
		Transform: serviceWindowUIDs,
		Usage:     "目标用户 uid 列表，逗号分隔（如 1001,1002）；单次建议不超过 500 个（必填）",
	}
}

func serviceWindowUIDsParam() contract.ParamDecl {
	return serviceWindowRequiredParam("uids", "uids", "array", "目标用户 uid 列表（数值数组）")
}

func newServiceWindowTagListCommand() *cobra.Command {
	return NewLeafCommand(LeafSpec{
		Use:           "list",
		Short:         "粉丝标签列表",
		Long:          "获取服务窗全部粉丝标签定义（tagKey、名称、成员数），无需 tagKey。查指定标签下的用户名单用 tag followers。",
		Example:       "  dws service-window tag list --format json",
		OutputRollout: output.RolloutUnifiedActive,
		Server:        serviceWindowServerID,
		Tool:          "list_follower_tags",
		Flags: []corecmd.FlagSpec{
			serviceWindowSwAccountFlag(),
		},
		Safety:     serviceWindowReadSafety(),
		ResultCall: serviceWindowCall,
		Contract: corecmd.ContractDecl{
			Identity:    serviceWindowIdentity("list_follower_tags", serviceWindowTagGroup, "service-window tag list"),
			Description: "列出服务窗全部粉丝标签（tagKey/名称/成员数）",
			Result:      serviceWindowResult("粉丝标签定义列表"),
			Interface:   serviceWindowInterface("list_follower_tags"),
			Selection: contract.SelectionSpec{
				AgentSummary: "列出粉丝标签，拿 tagKey 供打标/查成员使用",
				UseWhen:      []string{"用户要查看有哪些标签、标签成员数，或需要 tagKey 继续操作"},
				AvoidWhen:    []string{"要看某个标签下的用户名单时用 tag followers"},
				Examples:     []string{"dws service-window tag list --format json"},
			},
			Parameters: []contract.ParamDecl{serviceWindowSwAccountParam()},
		},
	})
}

func newServiceWindowTagCreateCommand() *cobra.Command {
	return NewLeafCommand(LeafSpec{
		Use:           "create",
		Short:         "创建粉丝标签（写操作）",
		Long:          "创建服务窗粉丝标签并返回 tagKey。同名标签已存在时服务端返回 duplicated=true 与已有 tagKey，属于正常结果，不要重复创建。name 仅支持中英文数字，建议不超过 20 字符。",
		Example:       "  dws service-window tag create --name 高活跃粉丝 --format json",
		OutputRollout: output.RolloutUnifiedActive,
		Server:        serviceWindowServerID,
		Tool:          "create_follower_tag",
		Flags: []corecmd.FlagSpec{
			{Name: "name", Bind: "name", Required: true, Trim: true,
				Usage: "标签名称，仅中英文数字，建议不超过 20 字符（必填）"},
			serviceWindowSwAccountFlag(),
		},
		Safety:     serviceWindowTagCreateSafety(),
		ResultCall: serviceWindowCall,
		Contract: corecmd.ContractDecl{
			DryRun:      &contract.DryRunSpec{PreviewKind: contract.DryRunPreviewRequest, RemoteReads: false},
			Identity:    serviceWindowIdentity("create_follower_tag", serviceWindowTagGroup, "service-window tag create"),
			Description: "创建服务窗粉丝标签并返回 tagKey",
			Result:      serviceWindowResult("标签创建结果，含 tagKey 与 duplicated 标记"),
			Interface:   serviceWindowInterface("create_follower_tag"),
			Selection: contract.SelectionSpec{
				AgentSummary: "创建粉丝标签，返回 tagKey",
				UseWhen:      []string{"用户要新建一个粉丝标签用于后续打标"},
				AvoidWhen: []string{
					"只是打标时用 tag add-users（tagKey 从 tag list 获取）",
					"同名标签已存在（duplicated=true）时直接复用返回的 tagKey，不要重复创建",
				},
				Examples: []string{"dws service-window tag create --name 高活跃粉丝 --format json"},
			},
			Parameters: []contract.ParamDecl{
				serviceWindowRequiredParam("name", "name", "string", "标签名称"),
				serviceWindowSwAccountParam(),
			},
		},
	})
}

func newServiceWindowTagDeleteCommand() *cobra.Command {
	return NewLeafCommand(LeafSpec{
		Use:           "delete",
		Short:         "删除粉丝标签（不可恢复）",
		Long:          "删除指定粉丝标签，以返回 success 判断结果。删除后标签定义不可恢复；tagKey 可通过 tag list 获取。已有成员关系随标签一起移除，操作前须与用户确认标签名。",
		Example:       "  dws service-window tag delete --tag-key <tagKey> --format json",
		OutputRollout: output.RolloutUnifiedActive,
		Server:        serviceWindowServerID,
		Tool:          "delete_follower_tag",
		Flags: []corecmd.FlagSpec{
			serviceWindowTagKeyFlag(),
			serviceWindowSwAccountFlag(),
		},
		Safety:     serviceWindowDeleteSafety(),
		ResultCall: serviceWindowCall,
		Contract: corecmd.ContractDecl{
			DryRun:      &contract.DryRunSpec{PreviewKind: contract.DryRunPreviewRequest, RemoteReads: false},
			Identity:    serviceWindowIdentity("delete_follower_tag", serviceWindowTagGroup, "service-window tag delete"),
			Description: "删除服务窗粉丝标签（不可恢复）",
			Result:      serviceWindowResult("标签删除结果"),
			Interface:   serviceWindowInterface("delete_follower_tag"),
			Selection: contract.SelectionSpec{
				AgentSummary: "删除粉丝标签，不可恢复",
				UseWhen:      []string{"用户明确要删除某个粉丝标签"},
				AvoidWhen: []string{
					"只想移除标签下的部分成员时用 tag remove-users，不要删除标签",
					"未确认 tagKey 对应标签名时先执行 tag list 核对",
				},
				Examples: []string{"dws service-window tag delete --tag-key <tagKey> --format json"},
			},
			Parameters: []contract.ParamDecl{
				serviceWindowTagKeyParam(),
				serviceWindowSwAccountParam(),
			},
		},
	})
}

func newServiceWindowTagFollowersCommand() *cobra.Command {
	return NewLeafCommand(LeafSpec{
		Use:           "followers",
		Short:         "标签下的粉丝",
		Long:          "分页获取持有指定粉丝标签的成员名单（uid/staffId/姓名/别名/关注时间/头像）。tagKey 为标签元数据 uuid；offset 从 0 起，size 默认 10、上限 200。查看全部标签定义用 tag list。",
		Example:       "  dws service-window tag followers --tag-key <tagKey> --format json",
		OutputRollout: output.RolloutUnifiedActive,
		Server:        serviceWindowServerID,
		Tool:          "list_tag_followers",
		Flags: []corecmd.FlagSpec{
			serviceWindowTagKeyFlag(),
			serviceWindowOffsetFlag(),
			serviceWindowSizeFlag(),
			serviceWindowSwAccountFlag(),
		},
		Safety:     serviceWindowReadSafety(),
		Validate:   serviceWindowValidatePageSize,
		ResultCall: serviceWindowCall,
		Contract: corecmd.ContractDecl{
			Identity:    serviceWindowIdentity("list_tag_followers", serviceWindowTagGroup, "service-window tag followers"),
			Description: "分页查询指定标签下的粉丝成员",
			Result:      serviceWindowResult("标签成员名单与分页信息"),
			Interface:   serviceWindowInterface("list_tag_followers"),
			Selection: contract.SelectionSpec{
				AgentSummary: "查看某个粉丝标签下的成员",
				UseWhen:      []string{"用户要查某个标签下有哪些粉丝、或核对打标结果"},
				AvoidWhen: []string{
					"要看全部标签定义时用 tag list",
					"要看服务窗整体关注人名单时用 follower list",
				},
				Examples: []string{"dws service-window tag followers --tag-key <tagKey> --format json"},
			},
			Parameters: []contract.ParamDecl{
				serviceWindowTagKeyParam(),
				serviceWindowOffsetParam(),
				serviceWindowSizeParam(),
				serviceWindowSwAccountParam(),
			},
		},
	})
}

func newServiceWindowTagAddUsersCommand() *cobra.Command {
	return NewLeafCommand(LeafSpec{
		Use:           "add-users",
		Short:         "给用户打标签（写操作）",
		Long:          "给一批用户打指定粉丝标签，返回成功 addedUids 与被跳过 skippedUids。单次建议不超过 500 个 uid，超单标签容量由服务端自动分片。tagKey 可通过 tag list 获取；重复打标是幂等操作。",
		Example:       "  dws service-window tag add-users --tag-key <tagKey> --uids 1001,1002 --format json",
		OutputRollout: output.RolloutUnifiedActive,
		Server:        serviceWindowServerID,
		Tool:          "update_tag_followers",
		Flags: []corecmd.FlagSpec{
			serviceWindowTagKeyFlag(),
			serviceWindowUIDsFlag(),
			serviceWindowSwAccountFlag(),
		},
		Safety:     serviceWindowTagWriteSafety(),
		ResultCall: serviceWindowCall,
		Contract: corecmd.ContractDecl{
			DryRun:      &contract.DryRunSpec{PreviewKind: contract.DryRunPreviewRequest, RemoteReads: false},
			Identity:    serviceWindowIdentity("update_tag_followers", serviceWindowTagGroup, "service-window tag add-users"),
			Description: "给一批用户打指定粉丝标签",
			Result:      serviceWindowResult("打标结果，含成功 addedUids 与跳过 skippedUids"),
			Interface:   serviceWindowInterface("update_tag_followers"),
			Selection: contract.SelectionSpec{
				AgentSummary: "批量给用户打粉丝标签",
				UseWhen:      []string{"用户要把指定 uid 列表加入某个粉丝标签"},
				AvoidWhen: []string{
					"取消标签用 tag remove-users",
					"tagKey 未知时先执行 tag list",
				},
				Examples: []string{"dws service-window tag add-users --tag-key <tagKey> --uids 1001,1002 --format json"},
			},
			Parameters: []contract.ParamDecl{
				serviceWindowTagKeyParam(),
				serviceWindowUIDsParam(),
				serviceWindowSwAccountParam(),
			},
		},
	})
}

func newServiceWindowTagRemoveUsersCommand() *cobra.Command {
	return NewLeafCommand(LeafSpec{
		Use:           "remove-users",
		Short:         "取消用户标签（写操作）",
		Long:          "取消一批用户的指定粉丝标签（tag add-users 的反操作），语义上返回的 addedUids 表示本次成功取消标签的 uid，skippedUids 为跳过的 uid。单次建议不超过 500 个 uid；tagKey 可通过 tag list 获取。",
		Example:       "  dws service-window tag remove-users --tag-key <tagKey> --uids 1001,1002 --format json",
		OutputRollout: output.RolloutUnifiedActive,
		Server:        serviceWindowServerID,
		Tool:          "update_untag_followers",
		Flags: []corecmd.FlagSpec{
			serviceWindowTagKeyFlag(),
			serviceWindowUIDsFlag(),
			serviceWindowSwAccountFlag(),
		},
		Safety:     serviceWindowTagWriteSafety(),
		ResultCall: serviceWindowCall,
		Contract: corecmd.ContractDecl{
			DryRun:      &contract.DryRunSpec{PreviewKind: contract.DryRunPreviewRequest, RemoteReads: false},
			Identity:    serviceWindowIdentity("update_untag_followers", serviceWindowTagGroup, "service-window tag remove-users"),
			Description: "取消一批用户的指定粉丝标签",
			Result:      serviceWindowResult("取消标签结果，addedUids 表示成功取消的 uid，skippedUids 为跳过"),
			Interface:   serviceWindowInterface("update_untag_followers"),
			Selection: contract.SelectionSpec{
				AgentSummary: "批量取消用户的粉丝标签",
				UseWhen:      []string{"用户要把指定 uid 列表从某个粉丝标签移除"},
				AvoidWhen: []string{
					"要新增标签成员用 tag add-users",
					"要删除整个标签用 tag delete",
				},
				Examples: []string{"dws service-window tag remove-users --tag-key <tagKey> --uids 1001,1002 --format json"},
			},
			Parameters: []contract.ParamDecl{
				serviceWindowTagKeyParam(),
				serviceWindowUIDsParam(),
				serviceWindowSwAccountParam(),
			},
		},
	})
}
