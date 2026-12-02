// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package chat

import (
	"strings"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd/contract"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/helpers"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/shortcut"
)

// MessagesResourceFolder 按文件夹 ID 或 URL 浏览钉盘目录（list_message_resource_folder, im）。
var MessagesResourceFolder = shortcut.Shortcut{
	OutputRollout: output.RolloutUnifiedActive,
	Service:       "chat",
	Command:       "+messages-resource-folder",
	Product:       "im",
	Description:   "浏览钉盘文件夹内容",
	Intent:        "按文件夹 dentryUuid 或 URL 查看钉盘目录；--folder 必填，CLI 自动解析 URL；默认返回一层子项，--recursive 返回嵌套目录树；按当前登录用户权限读取，完整性及部分失败通过 complete/truncated/stopReason/limits/errors 披露。",
	Risk:          shortcut.RiskRead,
	Safety: contract.SafetySpec{
		Effect: "read", Risk: "low",
		Confirmation: "not_required", Idempotency: "idempotent",
	},
	Contract: corecmd.ContractDecl{
		Identity: contract.ToolIdentitySpec{
			ProductID: "chat",
			Name:      "shortcut_messages_resource_folder",
			// Keep the stable Schema identity while using the preferred CLI spelling.
			CanonicalPath:  "chat.shortcut_messages_resource_folder",
			CLIPath:        "chat +messages-resource-folder",
			PrimaryCLIPath: "chat +messages-resource-folder",
		},
		Description: "浏览钉盘文件夹内容",
		Interface: &contract.InterfaceSpec{
			Mode:         contract.InterfaceModeComposite,
			Availability: contract.InterfaceAvailable,
			Reason:       "Reviewed Chat Shortcut composite: the executable CLI owns folder URL normalization, required folder validation, unified partial envelope assembly, and completeness projection over im/list_message_resource_folder.",
		},
		Selection: contract.SelectionSpec{
			AgentSummary: "浏览钉盘文件夹内容",
			UseWhen:      []string{"已知钉盘文件夹 ID 或 URL，需要查看一层子项及直接子项数，或递归浏览目录树时"},
			AvoidWhen:    []string{"下载消息中的文件资源使用 +messages-resource-download；读取聊天消息使用 +messages-mget"},
			Examples: []string{
				"dws chat +messages-resource-folder --folder dentryUuid1",
				"dws chat +messages-resource-folder --folder dentryUuid1 --recursive",
			},
		},
		Parameters: []contract.ParamDecl{
			{Name: "folder", Property: "folder"},
			{Name: "recursive", Property: "recursive"},
		},
		Result: &contract.ResultSpec{
			Outcomes:       []contract.ResultOutcome{contract.ResultOutcomeSuccess, contract.ResultOutcomePartialFailure, contract.ResultOutcomeFailure},
			DataSchema:     helpers.MessageResourceFolderResultSchema(),
			SensitivePaths: helpers.MessageResourceFolderSensitivePaths(),
		},
	},
	Flags: []shortcut.Flag{
		{Name: "folder", Type: shortcut.FlagString, Required: true, Desc: "钉盘文件夹 dentryUuid 或文件夹 URL（必填）；CLI 解析 URL，无法解析时透传由服务端报错；不能为空白"},
		{Name: "recursive", Type: shortcut.FlagBool, Desc: "true 时返回嵌套 children 树，默认 false 仅返回一层子项"},
	},
	Tips: []string{
		`dws chat +messages-resource-folder --folder dentryUuid1`,
		`dws chat +messages-resource-folder --folder dentryUuid1 --recursive`,
		"complete=false 且 errors 非空时，已获取快照原样透出（含 truncated/stopReason/limits/errors），NodeError 明细逐项进统一 partial 的 failed 通道，退出码 7。",
		"递归深度与节点数受服务端预算限制，超限返回 complete=false、stopReason=budget/depth 且 errors 为空，此时按 success 退出并保留截断标记；节点失败时 stopReason=error。",
	},
	Execute: executeMessagesResourceFolder,
}

func executeMessagesResourceFolder(rt *shortcut.RuntimeContext) error {
	folder := helpers.NormalizeMessageResourceFolderTarget(strings.TrimSpace(rt.Str("folder")))
	data, err := rt.CallMCPData("im", helpers.MessageResourceFolderToolName, helpers.MessageResourceFolderArgs(folder, rt.Bool("recursive")))
	if err != nil {
		return err
	}
	return output.StoreResult(rt.Command().Context(), helpers.MessageResourceFolderCommandResult(helpers.UnwrapMessageResourceFolderPayload(data)))
}
