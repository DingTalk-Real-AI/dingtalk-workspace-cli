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
	"fmt"
	"strings"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd/contract"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/shortcut"
)

// Book: create a calendar event AND (optionally) invite participants BY NAME,
// in one command, with automatic rollback if inviting fails.
//
// Steps: create the event (summary + start/end) → if --with is given, resolve
// each name to a unique userId and add them all as participants; if that add
// fails, delete the just-created event so we never leave a half-built event
// behind. Replaces `calendar event create` (copy eventId) →
// `contact +search-user` (copy each userId) → `calendar attendee add`.
//
//	dws calendar +book --title "Q1 复盘会" \
//	  --start "2026-03-10T14:00:00+08:00" --end "2026-03-10T15:00:00+08:00" \
//	  --with 张三,李四
var Book = shortcut.Shortcut{
	Service:     "calendar",
	Command:     "+book",
	Product:     "calendar",
	Description: "创建日程并按姓名或 userId 邀请参会人",
	Intent:      "创建带参会人的日程时使用。--with 接受姓名或 userId，重名时传 userId。先确认全部参会人，再创建日程；邀请失败会回滚。--dry-run 通过 invitees 回显姓名(userId)。",
	Risk:        shortcut.RiskWrite,
	Safety: contract.SafetySpec{
		Effect: "write", Risk: "medium",
		Confirmation: "user_required", Idempotency: "unknown",
	},
	Contract: corecmd.ContractDecl{
		Identity: contract.ToolIdentitySpec{
			ProductID:      "calendar",
			Name:           "shortcut_book",
			CanonicalPath:  "calendar.shortcut_book",
			CLIPath:        "calendar +book",
			PrimaryCLIPath: "calendar +book",
		},
		Description: "创建日程并按姓名或 userId 邀请参会人",
		Interface: &contract.InterfaceSpec{
			Mode:         "composite",
			Availability: "available",
			Reason:       "Reviewed built-in shortcut adapter: the executable CLI owns validation, optional multi-step orchestration, output projection, and confirmation; the complete command contract is not represented by one pinned MCP interface_ref.",
		},
		Selection: contract.SelectionSpec{
			AgentSummary: "创建日程并按姓名或 userId 邀请参会人",
			UseWhen:      []string{"创建带参会人的日程时使用。--with 接受姓名或 userId，重名时传 userId。先确认全部参会人，再创建日程；邀请失败会回滚。--dry-run 通过 invitees 回显姓名(userId)。"},
			AvoidWhen:    []string{"需要该 Shortcut 未公开的底层参数、原始响应或不同执行语义时，改用对应原子命令"},
			Examples: []string{
				"dws calendar +book --title \"周会\" --start \"2026-03-10T14:00:00+08:00\" --end \"2026-03-10T15:00:00+08:00\"",
				"dws calendar +book --title \"Q1 复盘会\" --start \"2026-03-10T14:00:00+08:00\" --end \"2026-03-10T15:00:00+08:00\" --with 张三,李四",
			},
		},
	},
	Flags: []shortcut.Flag{
		{Name: "title", Type: shortcut.FlagString, Desc: "日程标题", Required: true},
		{Name: "start", Type: shortcut.FlagString, Desc: "开始时间（ISO8601，如 2026-03-10T14:00:00+08:00）", Required: true},
		{Name: "end", Type: shortcut.FlagString, Desc: "结束时间（ISO8601，如 2026-03-10T15:00:00+08:00）", Required: true},
		{Name: "with", Type: shortcut.FlagString, Desc: "参会人姓名或 userId，逗号分隔（可选）"},
	},
	Tips: []string{
		`dws calendar +book --title "周会" --start "2026-03-10T14:00:00+08:00" --end "2026-03-10T15:00:00+08:00"`,
		`dws calendar +book --title "Q1 复盘会" --start "2026-03-10T14:00:00+08:00" --end "2026-03-10T15:00:00+08:00" --with 张三,李四`,
	},
	Execute: func(rt *shortcut.RuntimeContext) error {
		start := rt.Str("start")
		end := rt.Str("end")
		if err := calendarSmartValidateRange(start, end); err != nil {
			return err
		}
		// create_calendar_event params copied verbatim from the helper's create
		// call site: summary + startDateTime/endDateTime (ISO strings, not millis).
		createArgs := map[string]any{
			"summary":       rt.Str("title"),
			"startDateTime": start,
			"endDateTime":   end,
		}

		// Step 1 — resolve every participant name to a unique userId BEFORE
		// creating the event, so an unknown/ambiguous name fails cheaply without
		// leaving a dangling event behind.
		var userIDs []string
		invitees := []string{}
		withPeople := rt.Changed("with") && strings.TrimSpace(rt.Str("with")) != ""
		if withPeople {
			for _, name := range strings.Split(rt.Str("with"), ",") {
				name = strings.TrimSpace(name)
				if name == "" {
					continue
				}
				user, err := resolveUser(rt, name)
				if err != nil {
					return err
				}
				userIDs = append(userIDs, user.userID)
				invitees = append(invitees, personLabel(user))
			}
			if len(userIDs) == 0 {
				return apperrors.NewValidation("--with 需要至少一个有效的参会人姓名或 userId")
			}
		}

		// Under --dry-run we resolved names (reads) to validate them, but must not
		// create the event or send invites. Preview what would happen and return.
		if rt.DryRun() {
			return rt.Output(map[string]any{
				"success":      true,
				"dryRun":       true,
				"executed":     false,
				"wouldCreate":  createArgs,
				"inviteeCount": len(userIDs),
				"invitees":     invitees,
			})
		}

		// Step 2 — create the event and require an explicit terminal receipt plus
		// a stable id. Empty/unknown write acknowledgements are never success.
		created, err := rt.CallMCPWriteDataStrict("calendar", "create_calendar_event", createArgs)
		if err != nil {
			return err
		}
		if err := calendarSmartWriteReceipt(created, "calendar/create_calendar_event"); err != nil {
			return err
		}
		eventID := calendarSmartEventID(created)
		if eventID == "" {
			return calendarSmartError("calendar/create_calendar_event", "missing_event_id", "创建回执缺少稳定日程 id，远端效果未知")
		}

		// Step 3 — add all participants in one batch. attendeesToAdd copied
		// verbatim from the helper's `attendee add` call site.
		if len(userIDs) > 0 {
			added, addErr := rt.CallMCPWriteDataStrict("calendar", "add_calendar_participant", map[string]any{
				"eventId":        eventID,
				"attendeesToAdd": userIDs,
			})
			if addErr == nil {
				addErr = calendarSmartWriteReceipt(added, "calendar/add_calendar_participant")
			}
			if addErr != nil {
				// Rollback itself is not enough: verify the newly-created event is
				// absent before saying rollback succeeded.
				if rollbackErr := calendarSmartDeleteAndVerify(rt, eventID); rollbackErr != nil {
					return apperrors.NewValidation(fmt.Sprintf(
						"添加参会人失败：%v；回滚删除或删除后验证失败：%v，请人工核查日程状态",
						addErr, rollbackErr))
				}
				return apperrors.NewValidation(fmt.Sprintf("添加参会人失败：%v；新建日程已回滚并验证不存在", addErr))
			}
		}

		// Step 4 — verify the created event. Participant identities cannot be
		// read back, so their addition is confirmed by the write receipt above.
		readback, err := rt.CallMCPData("calendar", "get_calendar_detail", map[string]any{"eventId": eventID})
		if err != nil {
			return err
		}
		event, err := calendarSmartRequireEvent(readback, "calendar/get_calendar_detail", eventID)
		if err != nil {
			return err
		}
		if err := calendarSmartVerifyCreatedEvent(event, eventID, rt.Str("title"), start, end); err != nil {
			return err
		}
		result := map[string]any{
			"success":       true,
			"eventId":       eventID,
			"verified":      len(userIDs) == 0,
			"eventVerified": true,
			"event":         event,
		}
		if len(userIDs) > 0 {
			result["attendeesAcknowledged"] = true
		}
		return rt.Output(result)
	},
}

func init() {
	finalizeCalendarSmart(&Book, "已创建的日程；eventVerified=true 表示日程 ID、标题和时间已读回验证；带参会人时 attendeesAcknowledged=true、verified=false，仅依据添加接口成功回执确认邀请；不带参会人时 verified=true")
	shortcut.Register(Book)
}
