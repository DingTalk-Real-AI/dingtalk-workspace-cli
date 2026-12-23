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

package smart

import (
	"encoding/json"
	"strings"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd/contract"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/shortcut"
	todoshortcut "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/shortcut/todo"
)

// Assign: create a todo AND assign it to a person by NAME, in one command.
//
// Steps: resolve the assignee name → userId → create a personal todo with that
// user as executor. Replaces `contact +search-user` (copy userId) →
// `todo +create --executors <id>`.
//
//	dws todo +assign --to 张三 --task "整理周报"
var Assign = shortcut.Shortcut{
	OutputRollout: output.RolloutUnifiedActive,
	Service:       "todo",
	Command:       "+assign",
	Product:       "todo",
	Description:   "按姓名或 userId 创建并指派单人待办",
	Intent:        "要为一位同事创建待办时使用。--to 接受姓名、花名或 userId，重名时传 userId。--dry-run 通过 assignee 回显姓名(userId)。",
	Risk:          shortcut.RiskWrite,
	Safety: contract.SafetySpec{
		Effect: "write", Risk: "medium",
		Confirmation: "user_required", Idempotency: "unknown",
	},
	Contract: corecmd.ContractDecl{
		Identity: contract.ToolIdentitySpec{
			ProductID:      "todo",
			Name:           "shortcut_assign",
			CanonicalPath:  "todo.shortcut_assign",
			CLIPath:        "todo +assign",
			PrimaryCLIPath: "todo +assign",
		},
		Description: "按姓名或 userId 创建并指派单人待办",
		DryRun:      &contract.DryRunSpec{PreviewKind: contract.DryRunPreviewPlan, RemoteReads: true},
		Result:      &contract.ResultSpec{Outcomes: []contract.ResultOutcome{contract.ResultOutcomeSuccess}, DataSchema: json.RawMessage(`{"type":"object","description":"已验证的单人指派待办","properties":{"taskId":{"type":"string","description":"新待办稳定 taskId"},"subject":{"type":"string","description":"待办标题"},"executorId":{"type":"string","description":"解析出的执行人 userId"},"verified":{"type":"boolean","description":"是否完成详情读回核验"}},"required":["taskId","subject","executorId","verified"],"additionalProperties":false}`)},
		Interface: &contract.InterfaceSpec{
			Mode:         "composite",
			Availability: "available",
			Reason:       "Reviewed built-in shortcut adapter: the executable CLI owns validation, optional multi-step orchestration, output projection, and confirmation; the complete command contract is not represented by one pinned MCP interface_ref.",
		},
		Selection: contract.SelectionSpec{
			AgentSummary:        "按姓名或 userId 创建并指派单人待办",
			UseWhen:             []string{"要为一位同事创建待办时使用。--to 接受姓名、花名或 userId，重名时传 userId。--dry-run 通过 assignee 回显姓名(userId)。"},
			AvoidWhen:           []string{"需要该 Shortcut 未公开的底层参数、原始响应或不同执行语义时，改用对应原子命令"},
			Examples:            []string{"dws todo +assign --to 张三 --task \"整理周报\""},
			ExampleDispositions: todoStatefulPreviewExampleDispositions(),
		},
	},
	Flags: []shortcut.Flag{
		{Name: "to", Type: shortcut.FlagString, Desc: "执行人姓名、花名或 userId", Required: true},
		{Name: "task", Type: shortcut.FlagString, Desc: "待办标题/内容", Required: true},
		{Name: "due", Type: shortcut.FlagString, Desc: "截止时间（ISO8601，可选）"},
	},
	Tips: []string{`dws todo +assign --to 张三 --task "整理周报"`},
	Execute: func(rt *shortcut.RuntimeContext) error {
		name := strings.TrimSpace(rt.Str("to"))
		task := strings.TrimSpace(rt.Str("task"))
		var dueMillis int64
		dueProvided := rt.Changed("due")
		if dueProvided {
			var err error
			dueMillis, err = shortcutRemindParseMillis("due", rt.Str("due"))
			if err != nil {
				return err
			}
		}
		// Step 1 — resolve the assignee name to a unique userId.
		user, err := resolveUser(rt, name)
		if err != nil {
			return err
		}
		if rt.DryRun() {
			preview := map[string]any{"dryRun": true, "executed": false, "preview_kind": "plan", "subject": task, "assigneeQuery": name, "executorId": user.userID, "assignee": personLabel(user)}
			if dueProvided {
				preview["dueTime"] = dueMillis
			}
			return rt.Output(preview)
		}

		// Step 2 — create the todo with that user as executor. create_personal_todo
		// accepts executorIds directly, so assignment is part of creation.
		vo := map[string]any{
			"subject":     task,
			"executorIds": []string{user.userID},
		}
		if dueProvided {
			vo["dueTime"] = dueMillis
		}
		params := map[string]any{
			"PersonalTodoCreateVO": vo,
		}
		data, err := rt.CallMCPWriteDataStrict("todo", "create_personal_todo", params)
		if err != nil {
			return err
		}
		taskID, _, err := todoshortcut.VerifyCreatedTodo(rt, data, "todo/create_personal_todo", task)
		if err != nil {
			return err
		}
		return rt.Output(map[string]any{"taskId": taskID, "subject": task, "executorId": user.userID, "verified": true})
	},
}

func init() {
	shortcut.Register(Assign)
}
