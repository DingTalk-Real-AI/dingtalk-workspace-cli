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

// Package attendance provides declarative shortcuts for the DingTalk attendance
// (考勤) service: attendance records, check results/records, approvals, shifts,
// schedules, class/group/rule management, statistics, settings, reports and
// vacation. Each shortcut maps 1:1 onto an MCP tool declared in
// internal/helpers/attendance.go.
//
// Note: most attendance MCP tools are served by the "attendance-wukong" MCP
// server; a few (get_user_attendance_record, batch_get_employee_shifts,
// query_attendance_group_or_rules) are served by the default "attendance"
// server. The Product field of each shortcut reflects the ground-truth server.
package attendance

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd/contract"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/helpers"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/i18n"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/shortcut"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/shortcut/internal/collabpaging"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/shortcut/responsecheck"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/pkg/cmdutil"
)

const (
	serverDefault = "attendance"
	serverWukong  = "attendance-wukong"
)

// ── shared helpers ──────────────────────────────────────────

// dayMillis parses a YYYY-MM-DD date into a local millisecond timestamp.
func dayMillis(s string) (int64, error) {
	t, err := time.ParseInLocation("2006-01-02", strings.TrimSpace(s), time.Local)
	if err != nil {
		return 0, fmt.Errorf("日期格式错误，应为 YYYY-MM-DD（如 2026-04-01）: %w", err)
	}
	return t.UnixMilli(), nil
}

// dayDateTime parses a YYYY-MM-DD date and renders it as "yyyy-MM-dd HH:mm:ss".
func dayDateTime(s string) (string, error) {
	t, err := time.ParseInLocation("2006-01-02", strings.TrimSpace(s), time.Local)
	if err != nil {
		return "", fmt.Errorf("日期格式错误，应为 YYYY-MM-DD（如 2026-04-01）: %w", err)
	}
	return t.Format("2006-01-02 15:04:05"), nil
}

// flexMillis parses YYYY-MM-DD or "yyyy-MM-dd HH:mm:ss" into a local ms timestamp.
func flexMillis(s string) (int64, error) {
	s = strings.TrimSpace(s)
	if t, err := time.ParseInLocation("2006-01-02 15:04:05", s, time.Local); err == nil {
		return t.UnixMilli(), nil
	}
	if t, err := time.ParseInLocation("2006-01-02", s, time.Local); err == nil {
		return t.UnixMilli(), nil
	}
	return 0, fmt.Errorf("日期格式错误，应为 YYYY-MM-DD 或 yyyy-MM-dd HH:mm:ss")
}

// flexDateTime parses YYYY-MM-DD or "yyyy-MM-dd HH:mm:ss" into "yyyy-MM-dd HH:mm:ss".
func flexDateTime(s string) (string, error) {
	s = strings.TrimSpace(s)
	if t, err := time.ParseInLocation("2006-01-02 15:04:05", s, time.Local); err == nil {
		return t.Format("2006-01-02 15:04:05"), nil
	}
	if t, err := time.ParseInLocation("2006-01-02", s, time.Local); err == nil {
		return t.Format("2006-01-02 15:04:05"), nil
	}
	return "", fmt.Errorf("日期格式错误，应为 YYYY-MM-DD 或 yyyy-MM-dd HH:mm:ss")
}

// dateToMillis parses YYYY-MM-DD / datetime; when endOfDay is set a bare date
// resolves to the final millisecond before the next local calendar day.
func dateToMillis(s string, endOfDay bool) (int64, error) {
	s = strings.TrimSpace(s)
	if t, err := time.ParseInLocation("2006-01-02 15:04:05", s, time.Local); err == nil {
		return t.UnixMilli(), nil
	}
	if t, err := time.ParseInLocation("2006-01-02", s, time.Local); err == nil {
		if endOfDay {
			return t.AddDate(0, 0, 1).Add(-time.Millisecond).UnixMilli(), nil
		}
		return t.UnixMilli(), nil
	}
	return 0, fmt.Errorf("日期格式错误，应为 YYYY-MM-DD 或 yyyy-MM-dd HH:mm:ss")
}

// convertClassCheckTime converts "HH:mm" checkTime strings inside a classVO to
// millisecond offsets (1970-01-01 HH:mm in UTC+8), mirroring the helper.
func convertClassCheckTime(classVO map[string]any) {
	cst := time.FixedZone("CST", 8*3600)
	convertOne := func(obj map[string]any) {
		v, ok := obj["checkTime"]
		if !ok || v == nil {
			return
		}
		if ct, ok := v.(string); ok {
			ct = strings.TrimSpace(ct)
			if t, err := time.ParseInLocation("2006-01-02 15:04", "1970-01-01 "+ct, cst); err == nil {
				obj["checkTime"] = float64(t.UnixMilli())
			}
		}
	}
	if sections, ok := classVO["sections"].([]any); ok {
		for _, sec := range sections {
			if secMap, ok := sec.(map[string]any); ok {
				if times, ok := secMap["times"].([]any); ok {
					for _, t := range times {
						if tMap, ok := t.(map[string]any); ok {
							convertOne(tMap)
						}
					}
				}
			}
		}
	}
	if setting, ok := classVO["setting"].(map[string]any); ok {
		if restList, ok := setting["topRestTimeList"].([]any); ok {
			for _, item := range restList {
				if itemMap, ok := item.(map[string]any); ok {
					convertOne(itemMap)
				}
			}
		}
	}
}

// approveTypeMapping maps query keywords to bizType numbers (query_user_approve).
var approveTypeMapping = map[string]int{
	"overtime": 1, "加班": 1,
	"trip": 2, "travel": 2, "business_trip": 2, "business-trip": 2, "出差": 2, "外出": 2,
	"leave": 3, "请假": 3,
	"patch": 4, "repair_check": 4, "repair-check": 4, "补卡": 4,
}

// approveTemplateTypeMapping maps keywords to template approveType strings.
var approveTemplateTypeMapping = map[string]string{
	"repair_check": "REPAIR_CHECK", "repair-check": "REPAIR_CHECK", "patch": "REPAIR_CHECK", "补卡": "REPAIR_CHECK",
	"leave": "LEAVE", "请假": "LEAVE",
	"overtime": "OVERTIME", "加班": "OVERTIME",
	"travel": "TRAVEL", "外出": "TRAVEL",
	"out": "OUT", "trip": "OUT", "business_trip": "OUT", "business-trip": "OUT", "出差": "OUT",
}

func attendanceApproveDurationResult() *contract.ResultSpec {
	return &contract.ResultSpec{
		Outcomes:       []contract.ResultOutcome{contract.ResultOutcomeSuccess, contract.ResultOutcomeFailure},
		DataSchema:     json.RawMessage(`{"type":"object","description":"考勤审批时长计算结果","properties":{"value":{"type":"object","description":"服务端按排班与考勤规则计算的完整结果","properties":{"durationUnit":{"type":"string","description":"计算结果的时长单位"},"durationInDay":{"type":"number","description":"按天表示的审批时长"},"durationInHour":{"type":"number","description":"按小时表示的审批时长"},"durationInMinutes":{"type":"number","description":"按分钟表示的审批时长"},"calculateMode":{"type":"integer","description":"服务端采用的计算模式"},"detailList":{"type":"array","description":"逐日或逐时段的计算明细","items":{"type":"object","description":"单个审批时长明细","additionalProperties":true}},"compressedValue":{"type":"string","description":"后续审批提交链路使用的压缩计算值"},"message":{"type":"string","description":"服务端返回的业务提示"},"modifiable":{"type":"boolean","description":"总时长是否允许用户修改"},"excludePrincipalUserIds":{"type":"array","description":"不允许批量提交的同行人用户 ID","items":{"type":"string","description":"同行人用户 ID"}}},"additionalProperties":true}},"required":["value"],"additionalProperties":false}`),
		SensitivePaths: []string{"value.compressedValue", "value.detailList", "value.excludePrincipalUserIds", "value.featureMap"},
	}
}

func attendanceCompanionScheduleResult() *contract.ResultSpec {
	return &contract.ResultSpec{
		Outcomes:       []contract.ResultOutcome{contract.ResultOutcomeSuccess, contract.ResultOutcomeFailure},
		DataSchema:     json.RawMessage(`{"type":"object","description":"出差或外出同行人班次校验结果","properties":{"value":{"type":"object","description":"同行人班次是否允许提交的业务校验结果","properties":{"valid":{"type":"boolean","description":"是否允许继续提交；false 是正常业务拒绝，不是系统异常"},"userIds":{"type":"array","description":"存在班次冲突的同行人用户 ID","items":{"type":"string","description":"冲突用户 ID"}},"title":{"type":"string","description":"业务提示标题"},"alertInfo":{"type":"string","description":"班次冲突的详细提示"}},"required":["valid"],"additionalProperties":true}},"required":["value"],"additionalProperties":false}`),
		SensitivePaths: []string{"value.userIds", "value.title", "value.alertInfo"},
	}
}

func attendanceComplexOvertimeSettingResult() *contract.ResultSpec {
	return &contract.ResultSpec{
		Outcomes:       []contract.ResultOutcome{contract.ResultOutcomeSuccess, contract.ResultOutcomeFailure},
		DataSchema:     json.RawMessage(`{"type":"object","description":"指定员工适用的复杂加班规则","properties":{"value":{"type":"object","description":"服务端返回的完整加班交互模式和规则配置","properties":{"interactMode":{"type":"integer","enum":[1,2,3],"description":"前端交互单位：1-天，2-半天，3-小时"},"interactModeMap":{"type":"object","description":"不同日期类型对应的交互单位映射","additionalProperties":{"type":"integer","description":"日期类型对应的交互单位编码"}},"overtimeSettingVO":{"type":"object","description":"完整加班规则明细","additionalProperties":true}},"additionalProperties":true}},"required":["value"],"additionalProperties":false}`),
		SensitivePaths: []string{"value.interactModeMap", "value.overtimeSettingVO"},
	}
}

// attendancePositiveFiniteNumber 要求时长提议值为有限且大于零的数字（number 或数字字符串）。
// 服务端直接采信逐日/总时长提议值、不做裁决截断：负数、零、NaN/Inf、null 或非数字
// 都会以错误的加班时长进入后续审批组装，必须在调用前拒绝。
func attendancePositiveFiniteNumber(value any) error {
	switch n := value.(type) {
	case string:
		parsed, err := strconv.ParseFloat(n, 64)
		if err != nil || math.IsNaN(parsed) || math.IsInf(parsed, 0) || parsed <= 0 {
			return fmt.Errorf("必须为大于 0 的有限数字")
		}
	case float64:
		if math.IsNaN(n) || math.IsInf(n, 0) || n <= 0 {
			return fmt.Errorf("必须为大于 0 的有限数字")
		}
	default:
		return fmt.Errorf("必须为数字或数字字符串")
	}
	return nil
}

// ── record ──────────────────────────────────────────────────

// GetRecord 查询个人考勤详情（get_user_attendance_record）。
// ── check ───────────────────────────────────────────────────

const (
	checkResultStartDesc = "--start 支持 YYYY-MM-DD、YYYY-MM-DD HH:mm:ss 或 ISO8601，按输入日期查询整天"
	checkResultEndDesc   = "--end 格式同 --start，省略时只查起始日，不能早于 --start，跨度不超过 1 个月"
)

func checkResultTime(flag, value string) (time.Time, bool, error) {
	parsed, err := cmdutil.ParseFlexibleTime(flag, value)
	if err != nil {
		return time.Time{}, false, err
	}
	// An explicit midnight is an instant. Only a bare date spans the entire day.
	value = strings.Trim(strings.TrimSpace(value), "\"'")
	dateOnly := value == parsed.Format(time.DateOnly) || value == parsed.Format("2006/01/02") || value == parsed.Format("20060102")
	// Epoch and UTC instants use the local work day. Preserve explicit offsets.
	if !dateOnly && parsed.Location() == time.UTC {
		parsed = parsed.In(time.Local)
	}
	return parsed, !dateOnly, nil
}

func checkResultDay(parsed time.Time) time.Time {
	year, month, day := parsed.Date()
	return time.Date(year, month, day, 0, 0, 0, 0, time.Local)
}

func checkResultRange(rt *shortcut.RuntimeContext) (time.Time, time.Time, error) {
	start, startTimed, err := checkResultTime("start", rt.Str("start"))
	if err != nil {
		return time.Time{}, time.Time{}, err
	}
	end := start
	if rt.Changed("end") {
		var endTimed bool
		end, endTimed, err = checkResultTime("end", rt.Str("end"))
		if err != nil {
			return time.Time{}, time.Time{}, err
		}
		if startTimed && endTimed && start.After(end) {
			return time.Time{}, time.Time{}, fmt.Errorf("--end 不能早于 --start")
		}
	}
	start, end = checkResultDay(start), checkResultDay(end)
	return start, end, attendanceValidateMonthBounds(start, end)
}

// CheckResult 查询打卡结果（query_check_result）。
var CheckResult = shortcut.Shortcut{
	Service:     "attendance",
	Command:     "+check-result",
	Product:     serverWukong,
	Description: "查询用户打卡结果（迟到/早退/缺卡等）",
	Intent:      "当你需要批量统计一批员工在某段时间的打卡结果（正常/迟到/早退/缺卡等判定结论）时使用，例如做月度考勤汇总或异常人员排查；输入多个 userId（最多 100 人）和不超过 1 个月的日期区间，返回每人每天的打卡结果状态，支持分页。",
	Risk:        shortcut.RiskRead,
	Safety: contract.SafetySpec{
		Effect: "read", Risk: "low",
		Confirmation: "not_required", Idempotency: "idempotent",
	},
	Contract: corecmd.ContractDecl{
		Identity: contract.ToolIdentitySpec{
			ProductID:      "attendance",
			Name:           "shortcut_check_result",
			CanonicalPath:  "attendance.shortcut_check_result",
			CLIPath:        "attendance +check-result",
			PrimaryCLIPath: "attendance +check-result",
		},
		Description: "查询用户打卡结果（迟到/早退/缺卡等）",
		Interface: &contract.InterfaceSpec{
			Mode:         "composite",
			Availability: "available",
			Reason:       "Reviewed built-in shortcut adapter: the executable CLI owns validation, optional multi-step orchestration, output projection, and confirmation; the complete command contract is not represented by one pinned MCP interface_ref.",
		},
		Selection: contract.SelectionSpec{
			AgentSummary: "查询用户打卡结果（迟到/早退/缺卡等）",
			UseWhen:      []string{"当你需要批量统计一批员工在某段时间的打卡结果（正常/迟到/早退/缺卡等判定结论）时使用，例如做月度考勤汇总或异常人员排查；输入多个 userId（最多 100 人）和不超过 1 个月的日期区间，返回每人每天的打卡结果状态，支持分页。"},
			AvoidWhen:    []string{"需要该 Shortcut 未公开的底层参数、原始响应或不同执行语义时，改用对应原子命令"},
			Examples:     []string{"dws attendance +check-result --users userId1,userId2 --start 2026-04-01 --end 2026-04-30 --limit 50"},
		},
	},
	Flags: []shortcut.Flag{
		{Name: "users", Type: shortcut.FlagStringSlice, Desc: "省略时查询当前登录用户本人；显式指定时，用户 ID 列表不能为空，逗号分隔，最多 100 个且不能重复；兼容 --user，两种写法不可同时提供", Aliases: []string{"user"}, AliasesVisible: true},
		{Name: "start", Type: shortcut.FlagString, Desc: checkResultStartDesc, Required: true},
		{Name: "end", Type: shortcut.FlagString, Desc: checkResultEndDesc},
		{Name: "offset", Type: shortcut.FlagInt, Default: "0", Desc: "--offset 不能小于 0，默认 0"},
		{Name: "limit", Type: shortcut.FlagInt, Default: "100", Desc: "--limit 必须大于 0 且不超过 1000，默认 100"},
	},
	Constraints: []shortcut.Constraint{
		{Kind: shortcut.ConstraintCustom, Flags: []string{"users"}, Description: "省略时查询本人；显式传入 --users（兼容 --user）不能为空，用户 ID 不能重复，最多 100 个，两种写法不可同时提供"},
		{Kind: shortcut.ConstraintCustom, Flags: []string{"start"}, Description: checkResultStartDesc},
		{Kind: shortcut.ConstraintCustom, Flags: []string{"end"}, Description: checkResultEndDesc},
		{Kind: shortcut.ConstraintCustom, Flags: []string{"limit"}, Description: "--limit 必须大于 0 且不超过 1000"},
		{Kind: shortcut.ConstraintCustom, Flags: []string{"offset"}, Description: "--offset 不能小于 0"},
	},
	Validate: func(rt *shortcut.RuntimeContext) error {
		if rt.Changed("users") && rt.Changed("user") {
			return fmt.Errorf("--users 与 --user 不可同时提供")
		}
		if rt.Changed("users") || rt.Changed("user") {
			if err := attendanceValidateUserIDs(attendanceCheckResultUsers(rt), 100); err != nil {
				return err
			}
		}
		if _, _, err := checkResultRange(rt); err != nil {
			return err
		}
		if limit := rt.Int("limit"); limit < 1 || limit > 1000 {
			return fmt.Errorf("--limit 必须在 1 到 1000 之间")
		}
		if rt.Int("offset") < 0 {
			return fmt.Errorf("--offset 不能小于 0")
		}
		return nil
	},
	Tips: []string{`dws attendance +check-result --users userId1,userId2 --start 2026-04-01 --end 2026-04-30 --limit 50`},
	Execute: func(rt *shortcut.RuntimeContext) error {
		start, end, err := checkResultRange(rt)
		if err != nil {
			return err
		}
		users, err := attendanceReadUsers(rt)
		if err != nil {
			return err
		}
		limit, offset := rt.Int("limit"), rt.Int("offset")
		if limit < 1 || limit > 1000 {
			return fmt.Errorf("--limit 必须在 1 到 1000 之间")
		}
		if offset < 0 {
			return fmt.Errorf("--offset 不能小于 0")
		}
		from, to := start.Format(time.DateTime), end.Format(time.DateTime)
		startMillis, endMillis := start.UnixMilli(), end.AddDate(0, 0, 1).UnixMilli()-1
		return collabpaging.List(rt, "records", "nextOffset", collabpaging.Options(rt, strconv.Itoa(offset)), func(ctx context.Context, token string) (collabpaging.Rows, string, error) {
			offset, _ := strconv.Atoi(token)
			params := map[string]any{
				"QueryCheckResultRequest": map[string]any{
					"userIds":      users,
					"workDateFrom": from,
					"workDateTo":   to,
					"offset":       offset,
					"limit":        limit,
				},
			}
			data, err := rt.CallMCPReadDataContext(ctx, serverWukong, "query_check_result", params)
			if err != nil {
				return nil, "", err
			}
			records, err := responsecheck.RequireObjectCollection(data, serverWukong+"/query_check_result", "result")
			if err != nil {
				return nil, "", err
			}
			if err := attendanceValidatePositiveIntegerIDs(records, serverWukong+"/query_check_result", "id"); err != nil {
				return nil, "", err
			}
			if err := attendanceValidateUserAndTimeBinding(records, serverWukong+"/query_check_result", users, "userId", "workDate", startMillis, endMillis); err != nil {
				return nil, "", err
			}
			next := ""
			if len(records) >= limit {
				next = strconv.Itoa(offset + len(records))
			}
			return records, next, nil
		})
	},
}

func attendanceCheckResultUsers(rt *shortcut.RuntimeContext) []string {
	if rt.Changed("user") {
		return rt.StrSlice("user")
	}
	return rt.StrSlice("users")
}

const (
	checkRecordUsersDesc = "用户 ID，兼容 --user，多个 ID 以逗号分隔。显式指定时不能为空，用户 ID 不能重复。省略时查询当前登录用户本人"
	checkRecordStartDesc = "--start 和 --end 须成对提供，格式 YYYY-MM-DD。仅显式指定一人时可同时省略，默认查本地当天"
	checkRecordEndDesc   = "--end 必须是 YYYY-MM-DD，不能早于 --start，且与 --start 跨度不超过 1 个月"
)

func checkRecordToday(rt *shortcut.RuntimeContext) bool {
	return !rt.Changed("start") && !rt.Changed("end") && len(rt.StrSlice("users")) == 1
}

// CheckRecord 查询打卡流水（query_check_record）。
var CheckRecord = shortcut.Shortcut{
	Service:     "attendance",
	Command:     "+check-record",
	Product:     serverWukong,
	Description: "查询用户打卡流水（打卡时间/地点/定位方式）",
	Intent:      "当你要查看员工每一次实际打卡的原始记录（具体打卡时刻、打卡地点、定位/Wifi/蓝牙等方式）而不是判定结论时使用，例如核实某人是否在指定地点打卡；输入 userId 列表和不超过 1 个月的日期区间，返回逐条打卡流水。与 +check-result 的区别是这里返回明细流水而非迟到早退结论。",
	Risk:        shortcut.RiskRead,
	Safety: contract.SafetySpec{
		Effect: "read", Risk: "low",
		Confirmation: "not_required", Idempotency: "idempotent",
	},
	Contract: corecmd.ContractDecl{
		Identity: contract.ToolIdentitySpec{
			ProductID:      "attendance",
			Name:           "shortcut_check_record",
			CanonicalPath:  "attendance.shortcut_check_record",
			CLIPath:        "attendance +check-record",
			PrimaryCLIPath: "attendance +check-record",
		},
		Description: "查询用户打卡流水（打卡时间/地点/定位方式）",
		Interface: &contract.InterfaceSpec{
			Mode:         "composite",
			Availability: "available",
			Reason:       "Reviewed built-in shortcut adapter: the executable CLI owns validation, optional multi-step orchestration, output projection, and confirmation; the complete command contract is not represented by one pinned MCP interface_ref.",
		},
		Selection: contract.SelectionSpec{
			AgentSummary: "查询用户打卡流水（打卡时间/地点/定位方式）",
			UseWhen:      []string{"当你要查看员工每一次实际打卡的原始记录（具体打卡时刻、打卡地点、定位/Wifi/蓝牙等方式）而不是判定结论时使用，例如核实某人是否在指定地点打卡；输入 userId 列表和不超过 1 个月的日期区间，返回逐条打卡流水。与 +check-result 的区别是这里返回明细流水而非迟到早退结论。"},
			AvoidWhen:    []string{"需要该 Shortcut 未公开的底层参数、原始响应或不同执行语义时，改用对应原子命令"},
			Examples:     []string{"dws attendance +check-record --users userId1 --start 2026-04-01 --end 2026-04-30"},
		},
	},
	Flags: []shortcut.Flag{
		{Name: "users", Type: shortcut.FlagStringSlice, Desc: checkRecordUsersDesc},
		{Name: "start", Type: shortcut.FlagString, Desc: checkRecordStartDesc},
		{Name: "end", Type: shortcut.FlagString, Desc: checkRecordEndDesc},
	},
	Constraints: []shortcut.Constraint{
		{Kind: shortcut.ConstraintCustom, Flags: []string{"users"}, Description: checkRecordUsersDesc},
		{Kind: shortcut.ConstraintCustom, Flags: []string{"start"}, Description: checkRecordStartDesc},
		{Kind: shortcut.ConstraintCustom, Flags: []string{"end"}, Description: checkRecordEndDesc},
	},
	Validate: func(rt *shortcut.RuntimeContext) error {
		if rt.Changed("users") {
			if err := attendanceValidateUserIDs(rt.StrSlice("users"), 0); err != nil {
				return err
			}
		}
		if checkRecordToday(rt) {
			return nil
		}
		if rt.Str("start") == "" || rt.Str("end") == "" {
			return fmt.Errorf("请同时提供 --start 和 --end，仅显式指定一人时可同时省略以查询本地当天")
		}
		return attendanceValidateMonthRange(rt.Str("start"), rt.Str("end"))
	},
	Tips: []string{`dws attendance +check-record --users userId1 --start 2026-04-01 --end 2026-04-30`},
	Execute: func(rt *shortcut.RuntimeContext) error {
		users, err := attendanceReadUsers(rt)
		if err != nil {
			return err
		}
		start, end := rt.Str("start"), rt.Str("end")
		if checkRecordToday(rt) {
			start = time.Now().Format(time.DateOnly)
			end = start
		}
		from, err := dayDateTime(start)
		if err != nil {
			return err
		}
		to, err := dayDateTime(end)
		if err != nil {
			return err
		}
		data, err := rt.CallMCPData(serverWukong, "query_check_record", map[string]any{
			"QueryCheckRecordRequest": map[string]any{
				"userIds":       users,
				"checkDateFrom": from,
				"checkDateTo":   to,
			},
		})
		if err != nil {
			return err
		}
		operation := serverWukong + "/query_check_record"
		items, err := responsecheck.RequireObjectCollection(data, operation, "result")
		if err != nil {
			return err
		}
		if err := attendanceValidatePositiveIntegerIDs(items, operation, "id"); err != nil {
			return err
		}
		startMillis, _ := dayMillis(start)
		endMillis, _ := dateToMillis(end, true)
		if err := attendanceValidateUserAndTimeBinding(items, operation, users, "userId", "userCheckTime", startMillis, endMillis); err != nil {
			return err
		}
		return attendanceOutputCollection(rt, "records", items, true, nil, false, "")
	},
}

// ── approve ─────────────────────────────────────────────────

const (
	listApproveIntent    = "查询已提交的考勤审批单。默认查本人最近 30 个自然日（含今天）的全部类型，可按员工、审批类型和日期区间筛选。"
	listApproveUsersDesc = "省略时查询当前登录用户本人。--user 是 --users 的别名，二者不能混用。多个用户 ID 用逗号分隔，不能为空或重复"
	listApproveTypesDesc = "省略时查询全部类型。可选 overtime/加班、trip/travel/出差/外出、leave/请假、patch/补卡，显式指定时不能为空，映射后的类型不能重复"
	listApproveStartDesc = "开始日期，" + helpers.AttendanceApprovalDayFormat + "。--start 和 --end 须成对提供，同时省略时查最近 30 个自然日（含今天）"
	listApproveEndDesc   = "结束日期，" + helpers.AttendanceApprovalDayFormat + "。须与 --start 同时提供或同时省略，不能早于 --start"
)

func listApproveRange(rt *shortcut.RuntimeContext) (time.Time, time.Time, error) {
	if rt.Changed("start") != rt.Changed("end") {
		return time.Time{}, time.Time{}, errors.New(i18n.T("请同时提供 --start 和 --end，或同时省略以查询最近 30 天"))
	}
	if !rt.Changed("start") {
		now := time.Now()
		today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.Local)
		return today.AddDate(0, 0, -29), today, nil
	}
	from, err := helpers.ParseAttendanceApprovalDay(rt.Str("start"), time.Local)
	if err != nil {
		return time.Time{}, time.Time{}, err
	}
	to, err := helpers.ParseAttendanceApprovalDay(rt.Str("end"), time.Local)
	if err != nil {
		return time.Time{}, time.Time{}, err
	}
	if to.Before(from) {
		return time.Time{}, time.Time{}, errors.New(i18n.T("--end 不能早于 --start"))
	}
	return from, to, nil
}

func listApproveTypes(rt *shortcut.RuntimeContext) ([]int, error) {
	if !rt.Changed("types") {
		// query_user_approve groups business trips and outings under bizType 2.
		return []int{1, 2, 3, 4}, nil
	}
	var types []int
	seen := map[int]struct{}{}
	for _, value := range rt.StrSlice("types") {
		mapped, ok := approveTypeMapping[strings.ToLower(strings.TrimSpace(value))]
		if !ok {
			return nil, errors.New(i18n.Tf("无效的审批类型: %s", value))
		}
		if _, duplicate := seen[mapped]; duplicate {
			return nil, errors.New(i18n.T("审批类型不能重复"))
		}
		seen[mapped] = struct{}{}
		types = append(types, mapped)
	}
	if len(types) == 0 {
		return nil, errors.New(i18n.T("--types 不能为空"))
	}
	return types, nil
}

// ListApprove 查询用户考勤审批单（query_user_approve）。
var ListApprove = shortcut.Shortcut{
	Service:     "attendance",
	Command:     "+list-approve",
	Product:     serverWukong,
	Description: "查询用户考勤审批单（补卡/加班/请假/出差外出）",
	Intent:      listApproveIntent,
	Risk:        shortcut.RiskRead,
	Safety: contract.SafetySpec{
		Effect: "read", Risk: "low",
		Confirmation: "not_required", Idempotency: "idempotent",
	},
	Contract: corecmd.ContractDecl{
		Identity: contract.ToolIdentitySpec{
			ProductID:      "attendance",
			Name:           "shortcut_list_approve",
			CanonicalPath:  "attendance.shortcut_list_approve",
			CLIPath:        "attendance +list-approve",
			PrimaryCLIPath: "attendance +list-approve",
		},
		Description: "查询用户考勤审批单（补卡/加班/请假/出差外出）",
		Interface: &contract.InterfaceSpec{
			Mode:         "composite",
			Availability: "available",
			Reason:       "Reviewed built-in shortcut adapter: the executable CLI owns validation, optional multi-step orchestration, output projection, and confirmation; the complete command contract is not represented by one pinned MCP interface_ref.",
		},
		Selection: contract.SelectionSpec{
			AgentSummary: "查询用户考勤审批单（补卡/加班/请假/出差外出）",
			UseWhen:      []string{listApproveIntent},
			AvoidWhen:    []string{"需要该 Shortcut 未公开的底层参数、原始响应或不同执行语义时，改用对应原子命令"},
			Examples:     []string{"dws attendance +list-approve", "dws attendance +list-approve --users userId1 --types overtime,leave --start 2026-04-01 --end 2026-04-30"},
		},
	},
	Flags: []shortcut.Flag{
		{Name: "users", Type: shortcut.FlagStringSlice, Desc: listApproveUsersDesc},
		{Name: "types", Type: shortcut.FlagStringSlice, Desc: listApproveTypesDesc},
		{Name: "start", Type: shortcut.FlagString, Desc: listApproveStartDesc},
		{Name: "end", Type: shortcut.FlagString, Desc: listApproveEndDesc},
	},
	Constraints: []shortcut.Constraint{
		{Kind: shortcut.ConstraintCustom, Flags: []string{"users"}, Description: listApproveUsersDesc},
		{Kind: shortcut.ConstraintCustom, Flags: []string{"types"}, Description: listApproveTypesDesc},
		{Kind: shortcut.ConstraintCustom, Flags: []string{"start"}, Description: listApproveStartDesc},
		{Kind: shortcut.ConstraintCustom, Flags: []string{"end"}, Description: listApproveEndDesc},
	},
	Validate: func(rt *shortcut.RuntimeContext) error {
		if rt.Changed("users") {
			if err := attendanceValidateUserIDs(rt.StrSlice("users"), 0); err != nil {
				return err
			}
		}
		if _, _, err := listApproveRange(rt); err != nil {
			return err
		}
		_, err := listApproveTypes(rt)
		return err
	},
	Tips: []string{`dws attendance +list-approve --users userId1 --types overtime,leave --start 2026-04-01 --end 2026-04-30`},
	Execute: func(rt *shortcut.RuntimeContext) error {
		from, to, err := listApproveRange(rt)
		if err != nil {
			return err
		}
		bizTypes, err := listApproveTypes(rt)
		if err != nil {
			return err
		}
		users, err := attendanceReadUsers(rt)
		if err != nil {
			return err
		}
		return attendanceCallCollection(rt, serverWukong, "query_user_approve", map[string]any{
			"QueryUserApproveRequest": map[string]any{
				"userIds":  users,
				"bizTypes": bizTypes,
				"fromDate": from.Format("2006-01-02 15:04:05"),
				"toDate":   to.Format("2006-01-02 15:04:05"),
			},
		}, "approvals", true, nil, func(items []map[string]any) error {
			if err := attendanceValidatePositiveIntegerIDs(items, serverWukong+"/query_user_approve", "id"); err != nil {
				return err
			}
			requestedTypes := make(map[int]struct{}, len(bizTypes))
			for _, value := range bizTypes {
				requestedTypes[value] = struct{}{}
			}
			return attendanceValidateApprovalBinding(items, serverWukong+"/query_user_approve", users, requestedTypes, from.UnixMilli(), to.AddDate(0, 0, 1).Add(-time.Millisecond).UnixMilli())
		}, "result")
	},
}

// GetApproveTemplate 查询考勤审批提交链接（query_at_approve_template）。
var GetApproveTemplate = shortcut.Shortcut{
	Service:     "attendance",
	Command:     "+get-approve-template",
	Product:     serverWukong,
	Description: "查询补卡/请假/加班/外出/出差审批提交链接",
	Intent:      "当用户需要发起考勤审批时使用：加班、外出、出差场景返回可直接打开填写并提交的审批链接（本命令只返回链接、不代替提交）；请假与补卡场景作为 dws oa 域发起工作流的第一步模板定位（返回 formName/processCode/submitUrl），并为 CLI 暂不支持的模板（哺乳假、需上传证明材料的请假；含需上传证据图片控件的补卡）提供客户端提交链接兜底。",
	Risk:        shortcut.RiskRead,
	Safety: contract.SafetySpec{
		Effect: "read", Risk: "low",
		Confirmation: "not_required", Idempotency: "idempotent",
	},
	Contract: corecmd.ContractDecl{
		Identity: contract.ToolIdentitySpec{
			ProductID:      "attendance",
			Name:           "shortcut_get_approve_template",
			CanonicalPath:  "attendance.shortcut_get_approve_template",
			CLIPath:        "attendance +get-approve-template",
			PrimaryCLIPath: "attendance +get-approve-template",
		},
		Description: "查询补卡/请假/加班/外出/出差审批提交链接",
		Interface: &contract.InterfaceSpec{
			Mode:         "composite",
			Availability: "available",
			Reason:       "Reviewed built-in shortcut adapter: the executable CLI owns validation, optional multi-step orchestration, output projection, and confirmation; the complete command contract is not represented by one pinned MCP interface_ref.",
		},
		Selection: contract.SelectionSpec{
			AgentSummary: "查询补卡/请假/加班/外出/出差审批提交链接",
			UseWhen:      []string{"当用户需要发起考勤审批时使用：加班、外出、出差场景返回可直接打开填写并提交的审批链接（本命令只返回链接、不代替提交）；请假与补卡场景作为 dws oa 域发起工作流的第一步模板定位（返回 formName/processCode/submitUrl），并为 CLI 暂不支持的模板（哺乳假、需上传证明材料的请假；含需上传证据图片控件的补卡）提供客户端提交链接兜底。"},
			AvoidWhen: []string{
				"需要该 Shortcut 未公开的底层参数、原始响应或不同执行语义时，改用对应原子命令",
				"请假模板支持 CLI 直接发起（请假套件）时，不要停留在提交链接引导，应继续走请假工作流（oa approval form-schema → attendance approve leave-duration → attendance approve leave-check → oa approval create-instance）",
			},
			Examples: []string{"dws attendance +get-approve-template --type leave"},
		},
	},
	Flags: []shortcut.Flag{
		{Name: "type", Type: shortcut.FlagString, Desc: "审批类型：repair-check/补卡、leave/请假、overtime/加班、travel/外出、out/出差（或 REPAIR_CHECK/LEAVE/OVERTIME/TRAVEL/OUT）", Required: true},
	},
	Tips: []string{`dws attendance +get-approve-template --type leave`},
	Execute: func(rt *shortcut.RuntimeContext) error {
		input := strings.TrimSpace(rt.Str("type"))
		approveType, ok := approveTemplateTypeMapping[strings.ToLower(input)]
		if !ok {
			approveType = strings.ToUpper(input)
		}
		switch approveType {
		case "REPAIR_CHECK", "LEAVE", "OVERTIME", "TRAVEL", "OUT":
		default:
			return fmt.Errorf("无效的审批类型: %s，支持: repair-check/补卡、leave/请假、overtime/加班、travel/外出、out/出差，或 REPAIR_CHECK/LEAVE/OVERTIME/TRAVEL/OUT", input)
		}
		return attendanceCallCollection(rt, serverWukong, "query_at_approve_template", map[string]any{
			"approveType": approveType,
		}, "templates", true, nil, func(items []map[string]any) error {
			return attendanceValidateApproveTemplates(items, serverWukong+"/query_at_approve_template", approveType)
		}, "result")
	},
}

// CalculateApproveDuration 按考勤规则计算审批时长（calculate_approve_duration）。
var CalculateApproveDuration = shortcut.Shortcut{
	OutputRollout: output.RolloutUnifiedActive,
	Service:       "attendance",
	Command:       "+calculate-approve-duration",
	Product:       serverWukong,
	Description:   "计算加班/请假/外出等考勤审批时长",
	Intent:        "当用户已确定考勤审批类型和起止时间，需要在提交前按企业排班及考勤规则计算审批时长、每日明细和后续提交所需数据时使用；支持天、半天、小时、半小时和分钟模式。本命令只计算，不提交审批。",
	Risk:          shortcut.RiskRead,
	Safety: contract.SafetySpec{
		Effect: "read", Risk: "low",
		Confirmation: "not_required", Idempotency: "idempotent",
	},
	Contract: corecmd.ContractDecl{
		Identity: contract.ToolIdentitySpec{
			ProductID:      "attendance",
			Name:           "shortcut_calculate_approve_duration",
			CanonicalPath:  "attendance.shortcut_calculate_approve_duration",
			CLIPath:        "attendance +calculate-approve-duration",
			PrimaryCLIPath: "attendance +calculate-approve-duration",
		},
		Description: "计算加班/请假/外出等考勤审批时长",
		Parameters: []contract.ParamDecl{
			{Name: "biz-type", Property: "bizType"},
			{Name: "approve-biz-type", Property: "approveBizType"},
			{Name: "duration-mode", Property: "durationMode"},
			{Name: "start", Property: "fromDate"},
			{Name: "end", Property: "toDate"},
			{Name: "half-start", Property: "halfFromDate"},
			{Name: "half-end", Property: "halfToDate"},
			{Name: "push-tag", Property: "pushTag"},
			{Name: "request-id", Property: "requestId"},
			{Name: "new-overtime", Property: "newOvertime"},
			{Name: "principal-users", Property: "principalUserIds"},
			{Name: "nature-day", Property: "natureDay"},
			{Name: "duration-in-hour", Property: "durationInHour"},
			{Name: "duration-in-day", Property: "durationInDay"},
			{Name: "detail-list", Property: "detailList"},
			{Name: "modified-date", Property: "modifiedDate"},
		},
		Interface: &contract.InterfaceSpec{
			Mode:         "composite",
			Availability: "available",
			Reason:       "Reviewed built-in shortcut adapter: the executable CLI converts readable local date-times into MCP millisecond timestamps, validates half-day dependencies, and preserves the complete calculation result.",
		},
		Selection: contract.SelectionSpec{
			AgentSummary: "按排班和考勤规则计算审批时长，不提交审批",
			UseWhen:      []string{"已知审批业务类型、时长模式和起止时间，需要获取准确审批时长或提交所需压缩值时使用"},
			AvoidWhen:    []string{"只需查询已提交审批记录时使用 +list-approve；需要实际提交审批时使用对应提交流程"},
			Examples:     []string{`dws attendance +calculate-approve-duration --biz-type 1 --duration-mode 3 --start "2026-08-31 09:00:00" --end "2026-08-31 18:00:00" --new-overtime`, `dws attendance +calculate-approve-duration --biz-type 1 --duration-mode 3 --start "2026-09-01 19:00:00" --end "2026-09-02 07:00:00" --new-overtime --detail-list '[{"workDate":"2026-09-01 00:00:00","durationInHour":"4"},{"workDate":"2026-09-02 00:00:00","durationInHour":"7"}]'`},
		},
		Result: attendanceApproveDurationResult(),
	},
	Flags: []shortcut.Flag{
		{Name: "biz-type", Type: shortcut.FlagInt, Desc: "审批业务类型，--biz-type 必须在 1 到 8 之间：1-加班，2-普通审批，3-请假，4-补卡，5-外出，6-换班，7-考勤证明，8-单次外出", Required: true},
		{Name: "approve-biz-type", Type: shortcut.FlagString, Desc: "普通审批场景的原始审批子类型，用于区分外出、出差等；不确定时不传"},
		{Name: "duration-mode", Type: shortcut.FlagInt, Desc: "时长模式，--duration-mode 必须在 1 到 5 之间：1-天，2-半天，3-小时，4-半小时，5-分钟", Required: true},
		{Name: "start", Type: shortcut.FlagString, Desc: "开始时间，--start 必须为 YYYY-MM-DD 或 yyyy-MM-dd HH:mm:ss", Required: true},
		{Name: "end", Type: shortcut.FlagString, Desc: "结束时间，--end 必须为 YYYY-MM-DD 或 yyyy-MM-dd HH:mm:ss，且不得早于 --start", Required: true},
		{Name: "half-start", Type: shortcut.FlagString, Enum: []string{"AM", "PM"}, RequiredWhen: "duration-mode=2", Desc: "半天模式开始时段：AM 或 PM；半天模式必须同时提供 --half-start 和 --half-end"},
		{Name: "half-end", Type: shortcut.FlagString, Enum: []string{"AM", "PM"}, RequiredWhen: "duration-mode=2", Desc: "半天模式结束时段：AM 或 PM；半天模式必须同时提供 --half-start 和 --half-end"},
		{Name: "push-tag", Type: shortcut.FlagString, Desc: "可选审批业务标签"},
		{Name: "request-id", Type: shortcut.FlagString, Desc: "可选业务请求唯一标识"},
		{Name: "new-overtime", Type: shortcut.FlagBool, Desc: "是否使用新版加班规则；仅明确为新版加班时传"},
		{Name: "principal-users", Type: shortcut.FlagStringSlice, Desc: "出差、外出等场景的同行人员工 userId，逗号分隔"},
		{Name: "nature-day", Type: shortcut.FlagBool, Desc: "是否按自然日计算；不传时沿用业务默认规则"},
		{Name: "duration-in-hour", Type: shortcut.FlagString, Desc: "提议总时长（小时，大于 0 的数字）；歧义窗口（班中起始/跨天）携带，仅 --duration-mode 3"},
		{Name: "duration-in-day", Type: shortcut.FlagString, Desc: "提议总时长（天，大于 0 的数字）；歧义窗口携带，仅 --duration-mode 1/2"},
		{Name: "detail-list", Type: shortcut.FlagString, Desc: "多日逐日明细 JSON 数组，每项含 workDate（yyyy-MM-dd HH:mm:ss 或 13 位毫秒时间戳整数）与大于 0 的 durationInHour 或 durationInDay（互斥且与单位匹配），如 [{\"workDate\":\"2026-09-01 00:00:00\",\"durationInHour\":\"4\"}]；跨天/歧义窗口在两阶段确认的二阶段携带，首阶段省略以获取服务端逐日骨架"},
		{Name: "modified-date", Type: shortcut.FlagString, Desc: "明细修改日，--modified-date 格式为 yyyy-MM-dd HH:mm:ss；逐日明细编辑确认时携带"},
	},
	Constraints: []shortcut.Constraint{
		{Kind: shortcut.ConstraintCustom, Flags: []string{"biz-type"}, Description: "--biz-type 必须在 1 到 8 之间"},
		{Kind: shortcut.ConstraintCustom, Flags: []string{"duration-mode"}, Description: "--duration-mode 必须在 1 到 5 之间"},
		{Kind: shortcut.ConstraintCustom, Flags: []string{"half-start", "half-end"}, Description: "半天模式必须同时提供 --half-start 和 --half-end"},
		{Kind: shortcut.ConstraintCustom, Flags: []string{"start"}, Description: "--start 必须为 YYYY-MM-DD 或 yyyy-MM-dd HH:mm:ss"},
		{Kind: shortcut.ConstraintCustom, Flags: []string{"end"}, Description: "--end 必须为 YYYY-MM-DD 或 yyyy-MM-dd HH:mm:ss，且不得早于 --start"},
		{Kind: shortcut.ConstraintCustom, Flags: []string{"duration-in-hour", "duration-in-day"}, Description: "--duration-in-hour/--duration-in-day 互斥，必须为大于 0 的数字且与 --duration-mode 单位匹配"},
		{Kind: shortcut.ConstraintCustom, Flags: []string{"detail-list"}, Description: "--detail-list 必须为 JSON 数组，每项含 workDate（yyyy-MM-dd HH:mm:ss 或 13 位毫秒时间戳整数）与大于 0 的 durationInHour 或 durationInDay（互斥且与单位匹配）"},
		{Kind: shortcut.ConstraintCustom, Flags: []string{"modified-date"}, Description: "--modified-date 格式为 yyyy-MM-dd HH:mm:ss"},
	},
	Validate: func(rt *shortcut.RuntimeContext) error {
		if rt.Int("biz-type") < 1 || rt.Int("biz-type") > 8 {
			return fmt.Errorf("--biz-type 必须在 1 到 8 之间")
		}
		mode := rt.Int("duration-mode")
		if mode < 1 || mode > 5 {
			return fmt.Errorf("--duration-mode 必须在 1 到 5 之间")
		}
		start, err := flexMillis(rt.Str("start"))
		if err != nil {
			return fmt.Errorf("--start %w", err)
		}
		end, err := flexMillis(rt.Str("end"))
		if err != nil {
			return fmt.Errorf("--end %w", err)
		}
		if end < start {
			return fmt.Errorf("--end 不能早于 --start")
		}
		hasHalfStart := rt.Str("half-start") != ""
		hasHalfEnd := rt.Str("half-end") != ""
		if mode == 2 && (!hasHalfStart || !hasHalfEnd) {
			return fmt.Errorf("半天模式必须同时提供 --half-start 和 --half-end")
		}
		if mode != 2 && (hasHalfStart || hasHalfEnd) {
			return fmt.Errorf("--half-start 和 --half-end 仅适用于 --duration-mode 2")
		}
		if users := rt.StrSlice("principal-users"); len(users) > 0 {
			if err := attendanceValidateUserIDs(users, 0); err != nil {
				return err
			}
		}
		durHour := rt.Str("duration-in-hour")
		durDay := rt.Str("duration-in-day")
		if durHour != "" && durDay != "" {
			return fmt.Errorf("--duration-in-hour 与 --duration-in-day 互斥")
		}
		if durHour != "" {
			if v, err := strconv.ParseFloat(durHour, 64); err != nil || math.IsNaN(v) || math.IsInf(v, 0) || v <= 0 {
				return fmt.Errorf("--duration-in-hour 必须为大于 0 的有限数字")
			}
			if mode != 3 {
				return fmt.Errorf("--duration-in-hour 仅适用于 --duration-mode 3（小时）")
			}
		}
		if durDay != "" {
			if v, err := strconv.ParseFloat(durDay, 64); err != nil || math.IsNaN(v) || math.IsInf(v, 0) || v <= 0 {
				return fmt.Errorf("--duration-in-day 必须为大于 0 的有限数字")
			}
			if mode != 1 && mode != 2 {
				return fmt.Errorf("--duration-in-day 仅适用于 --duration-mode 1/2（天/半天）")
			}
		}
		if v := rt.Str("modified-date"); v != "" {
			if _, err := time.Parse("2006-01-02 15:04:05", v); err != nil {
				return fmt.Errorf("--modified-date 格式必须为 yyyy-MM-dd HH:mm:ss")
			}
		}
		if v := rt.Str("detail-list"); v != "" {
			var dl []map[string]any
			if err := json.Unmarshal([]byte(v), &dl); err != nil {
				return fmt.Errorf("--detail-list 必须为 JSON 数组，如 [{\"workDate\":\"2026-09-01 00:00:00\",\"durationInHour\":\"4\"}]")
			}
			if len(dl) == 0 {
				return fmt.Errorf("--detail-list 不能为空数组")
			}
			for i, item := range dl {
				switch wd := item["workDate"].(type) {
				case string:
					if wd == "" {
						return fmt.Errorf("--detail-list 第 %d 项缺少 workDate", i+1)
					}
					if _, err := time.Parse("2006-01-02 15:04:05", wd); err != nil {
						return fmt.Errorf("--detail-list 第 %d 项 workDate 格式必须为 yyyy-MM-dd HH:mm:ss", i+1)
					}
				case float64:
					// 13 位毫秒时间戳：有限、整数且在 [1e12, 1e13) 内（2001-2286 年）。
					// 字符串输入经 UnixMilli() 归一化必然落在此形态；小数、秒级 10 位或超限值
					// 会被服务端错误解释或只在下游失败，必须在 MCP 调用前拒绝。
					if math.IsNaN(wd) || math.IsInf(wd, 0) || wd != math.Trunc(wd) || wd < 1e12 || wd >= 1e13 {
						return fmt.Errorf("--detail-list 第 %d 项 workDate 必须为 13 位毫秒时间戳整数", i+1)
					}
				default:
					return fmt.Errorf("--detail-list 第 %d 项 workDate 必须为 yyyy-MM-dd HH:mm:ss 字符串或毫秒时间戳", i+1)
				}
				hourRaw, hasHour := item["durationInHour"]
				dayRaw, hasDay := item["durationInDay"]
				if !hasHour && !hasDay {
					return fmt.Errorf("--detail-list 第 %d 项缺少 durationInHour 或 durationInDay", i+1)
				}
				if hasHour && hasDay {
					return fmt.Errorf("--detail-list 第 %d 项 durationInHour 与 durationInDay 互斥", i+1)
				}
				if hasHour {
					if mode != 3 {
						return fmt.Errorf("--detail-list 第 %d 项 durationInHour 仅适用于 --duration-mode 3（小时）", i+1)
					}
					if err := attendancePositiveFiniteNumber(hourRaw); err != nil {
						return fmt.Errorf("--detail-list 第 %d 项 durationInHour %w", i+1, err)
					}
				}
				if hasDay {
					if mode != 1 && mode != 2 {
						return fmt.Errorf("--detail-list 第 %d 项 durationInDay 仅适用于 --duration-mode 1/2（天/半天）", i+1)
					}
					if err := attendancePositiveFiniteNumber(dayRaw); err != nil {
						return fmt.Errorf("--detail-list 第 %d 项 durationInDay %w", i+1, err)
					}
				}
			}
		}
		return nil
	},
	Tips: []string{`dws attendance +calculate-approve-duration --biz-type 3 --duration-mode 2 --start 2026-09-01 --end 2026-09-01 --half-start AM --half-end PM`},
	Execute: func(rt *shortcut.RuntimeContext) error {
		fromDate, err := flexMillis(rt.Str("start"))
		if err != nil {
			return err
		}
		toDate, err := flexMillis(rt.Str("end"))
		if err != nil {
			return err
		}
		params := map[string]any{
			"bizType":      rt.Int("biz-type"),
			"durationMode": rt.Int("duration-mode"),
			"fromDate":     fromDate,
			"toDate":       toDate,
		}
		optionalStrings := map[string]string{
			"approveBizType": rt.Str("approve-biz-type"),
			"halfFromDate":   rt.Str("half-start"),
			"halfToDate":     rt.Str("half-end"),
			"pushTag":        rt.Str("push-tag"),
			"requestId":      rt.Str("request-id"),
		}
		for key, value := range optionalStrings {
			if value != "" {
				params[key] = value
			}
		}
		if users := rt.StrSlice("principal-users"); len(users) > 0 {
			params["principalUserIds"] = users
		}
		if rt.Changed("new-overtime") {
			params["newOvertime"] = rt.Bool("new-overtime")
		}
		if rt.Changed("nature-day") {
			params["natureDay"] = rt.Bool("nature-day")
		}
		// durationInHour/durationInDay/modifiedDate 按字符串形态透传：MCP schema 声明为 number，但预发实证服务端兼容（2026-09-11 复核仍无碍）；
		// detailList.workDate 例外——服务端仅采信毫秒 number，下方统一转换。
		if v := rt.Str("duration-in-hour"); v != "" {
			params["durationInHour"] = v
		}
		if v := rt.Str("duration-in-day"); v != "" {
			params["durationInDay"] = v
		}
		if v := rt.Str("modified-date"); v != "" {
			params["modifiedDate"] = v
		}
		if v := rt.Str("detail-list"); v != "" {
			var dl []any
			if err := json.Unmarshal([]byte(v), &dl); err != nil {
				return fmt.Errorf("--detail-list JSON 解析失败: %w", err)
			}
			// detailList.workDate 归一化为 13 位毫秒 number：当前服务端（2026-09-11 发版后）仅采信毫秒 number 形态，
			// 字符串形态会被静默忽略并返回 durationInHour=0 且不报错；CLI 侧仍接受可读字符串以保持易用性，透传前统一转换。
			// 注意区分：请假/加班提交载荷里 extValue 的 workDate 必须原样透传服务端响应值，禁止转换——那是响应侧规范。
			for _, item := range dl {
				m, ok := item.(map[string]any)
				if !ok {
					continue
				}
				if s, ok := m["workDate"].(string); ok && s != "" {
					if t, err := time.ParseInLocation("2006-01-02 15:04:05", s, time.Local); err == nil {
						m["workDate"] = t.UnixMilli()
					}
				}
			}
			params["detailList"] = dl
		}
		return attendanceCallObject(rt, serverWukong, "calculate_approve_duration", params)
	},
}

// CheckCompanionSchedules 校验出差/外出同行人班次（check_companion_schedules）。
var CheckCompanionSchedules = shortcut.Shortcut{
	OutputRollout: output.RolloutUnifiedActive,
	Service:       "attendance",
	Command:       "+check-companion-schedules",
	Product:       serverWukong,
	Description:   "校验出差/外出同行人的班次是否允许一起提交",
	Intent:        "当发起出差或外出审批并已选同行人时，在提交前校验同行人的班次是否与申请时间段兼容；返回 valid、冲突用户和提示文案。valid=false 是正常业务校验结果，不代表接口异常。",
	Risk:          shortcut.RiskRead,
	Safety: contract.SafetySpec{
		Effect: "read", Risk: "low",
		Confirmation: "not_required", Idempotency: "idempotent",
	},
	Contract: corecmd.ContractDecl{
		Identity: contract.ToolIdentitySpec{
			ProductID:      "attendance",
			Name:           "shortcut_check_companion_schedules",
			CanonicalPath:  "attendance.shortcut_check_companion_schedules",
			CLIPath:        "attendance +check-companion-schedules",
			PrimaryCLIPath: "attendance +check-companion-schedules",
		},
		Description: "校验出差/外出同行人的班次是否允许一起提交",
		Parameters: []contract.ParamDecl{
			{Name: "approve-type", Property: "approveType"},
			{Name: "starts", Property: "workDateList[].startTimestampMs"},
			{Name: "ends", Property: "workDateList[].endTimestampMs"},
			{Name: "principal-users", Property: "principalUserIds"},
			{Name: "duration-unit", Property: "durationUnit"},
		},
		Interface: &contract.InterfaceSpec{
			Mode:         "composite",
			Availability: "available",
			Reason:       "Reviewed built-in shortcut adapter: the executable CLI pairs readable start/end lists, converts them to the MCP time-range model, and preserves valid=false as a successful business response.",
		},
		Selection: contract.SelectionSpec{
			AgentSummary: "提交出差或外出审批前校验同行人班次",
			UseWhen:      []string{"出差或外出审批包含同行人，需要确认这些同行人的班次是否允许共同提交时使用"},
			AvoidWhen:    []string{"没有同行人时无需调用；本命令不校验重复审批单，也不提交审批"},
			Examples:     []string{`dws attendance +check-companion-schedules --approve-type 2 --starts "2026-08-31 09:00:00" --ends "2026-08-31 18:00:00" --principal-users userId1,userId2 --duration-unit HOUR`},
		},
		Result: attendanceCompanionScheduleResult(),
	},
	Flags: []shortcut.Flag{
		{Name: "approve-type", Type: shortcut.FlagInt, Desc: "审批类型，--approve-type 只能为 1（出差）或 2（外出）", Required: true},
		{Name: "starts", Type: shortcut.FlagStringSlice, Desc: "申请时间段开始时间列表，不能为空，YYYY-MM-DD 或 yyyy-MM-dd HH:mm:ss；与 --ends 按位置一一对应", Required: true},
		{Name: "ends", Type: shortcut.FlagStringSlice, Desc: "申请时间段结束时间列表，不能为空，格式同 --starts；与 --starts 数量必须一致", Required: true},
		{Name: "principal-users", Type: shortcut.FlagStringSlice, Desc: "同行人员工 userId 列表，逗号分隔"},
		{Name: "duration-unit", Type: shortcut.FlagString, Enum: []string{"DAY", "HOUR"}, Desc: "审批时长单位：DAY 或 HOUR", Required: true},
	},
	Constraints: []shortcut.Constraint{
		{Kind: shortcut.ConstraintCustom, Flags: []string{"approve-type"}, Description: "--approve-type 只能为 1（出差）或 2（外出）"},
		{Kind: shortcut.ConstraintCustom, Flags: []string{"starts", "ends"}, Description: "起止列表不能为空、数量必须一致，且每个结束时间不得早于对应开始时间"},
	},
	Validate: func(rt *shortcut.RuntimeContext) error {
		if rt.Int("approve-type") != 1 && rt.Int("approve-type") != 2 {
			return fmt.Errorf("--approve-type 只能为 1（出差）或 2（外出）")
		}
		starts := rt.StrSlice("starts")
		ends := rt.StrSlice("ends")
		if len(starts) == 0 || len(ends) == 0 || len(starts) != len(ends) {
			return fmt.Errorf("--starts 与 --ends 不能为空且数量必须一致")
		}
		for index := range starts {
			start, err := flexMillis(starts[index])
			if err != nil {
				return fmt.Errorf("--starts 第 %d 项 %w", index+1, err)
			}
			end, err := flexMillis(ends[index])
			if err != nil {
				return fmt.Errorf("--ends 第 %d 项 %w", index+1, err)
			}
			if end < start {
				return fmt.Errorf("第 %d 个时间段的结束时间不能早于开始时间", index+1)
			}
		}
		if users := rt.StrSlice("principal-users"); len(users) > 0 {
			return attendanceValidateUserIDs(users, 0)
		}
		return nil
	},
	Tips: []string{`多个时间段可按相同顺序传入：--starts "2026-08-31 09:00:00,2026-09-01 09:00:00" --ends "2026-08-31 18:00:00,2026-09-01 18:00:00"`},
	Execute: func(rt *shortcut.RuntimeContext) error {
		starts := rt.StrSlice("starts")
		ends := rt.StrSlice("ends")
		workDateList := make([]map[string]any, 0, len(starts))
		for index := range starts {
			start, err := flexMillis(starts[index])
			if err != nil {
				return err
			}
			end, err := flexMillis(ends[index])
			if err != nil {
				return err
			}
			workDateList = append(workDateList, map[string]any{
				"startTimestampMs": start,
				"endTimestampMs":   end,
			})
		}
		params := map[string]any{
			"approveType":  rt.Int("approve-type"),
			"workDateList": workDateList,
			"durationUnit": rt.Str("duration-unit"),
		}
		if users := rt.StrSlice("principal-users"); len(users) > 0 {
			params["principalUserIds"] = users
		}
		data, err := rt.CallMCPData(serverWukong, "check_companion_schedules", params)
		if err != nil {
			return err
		}
		value, err := responsecheck.RequireSingleObjectResult(data, serverWukong+"/check_companion_schedules")
		if err != nil {
			return err
		}
		if _, ok := value["valid"].(bool); !ok {
			return responsecheck.Error(serverWukong+"/check_companion_schedules", "invalid_business_result", "返回结果缺少 boolean 类型的 valid 字段")
		}
		return rt.Output(map[string]any{"value": value})
	},
}

// GetComplexOvertimeSetting 查询复杂加班规则（get_complex_overtime_setting）。
var GetComplexOvertimeSetting = shortcut.Shortcut{
	OutputRollout: output.RolloutUnifiedActive,
	Service:       "attendance",
	Command:       "+get-complex-overtime-setting",
	Product:       serverWukong,
	Description:   "查询员工在指定日期适用的复杂加班规则",
	Intent:        "当计算或填写加班审批前，需要查询一名或多名员工在指定日期适用的加班交互单位及完整规则配置时使用；不传日期时由服务端使用当前时间。",
	Risk:          shortcut.RiskRead,
	Safety: contract.SafetySpec{
		Effect: "read", Risk: "low",
		Confirmation: "not_required", Idempotency: "idempotent",
	},
	Contract: corecmd.ContractDecl{
		Identity: contract.ToolIdentitySpec{
			ProductID:      "attendance",
			Name:           "shortcut_get_complex_overtime_setting",
			CanonicalPath:  "attendance.shortcut_get_complex_overtime_setting",
			CLIPath:        "attendance +get-complex-overtime-setting",
			PrimaryCLIPath: "attendance +get-complex-overtime-setting",
		},
		Description: "查询员工在指定日期适用的复杂加班规则",
		Parameters: []contract.ParamDecl{
			{Name: "users", Property: "userIds"},
			{Name: "work-date", Property: "workDate"},
		},
		Interface: &contract.InterfaceSpec{
			Mode:         "composite",
			Availability: "available",
			Reason:       "Reviewed built-in shortcut adapter: the executable CLI validates employee IDs, converts an optional readable work date to the MCP millisecond value, and returns the complete rule object.",
		},
		Selection: contract.SelectionSpec{
			AgentSummary: "查询员工指定日期适用的加班交互单位和完整规则",
			UseWhen:      []string{"填写或计算加班审批前，需要知道员工适用的天、半天或小时交互模式及加班规则时使用"},
			AvoidWhen:    []string{"按规则 ID 查询管理侧规则详情时使用 +get-overtime-rule；本命令不创建或修改规则"},
			Examples:     []string{`dws attendance +get-complex-overtime-setting --users userId1,userId2 --work-date 2026-08-31`},
		},
		Result: attendanceComplexOvertimeSettingResult(),
	},
	Flags: []shortcut.Flag{
		{Name: "users", Type: shortcut.FlagStringSlice, Desc: "省略时查询当前登录用户本人；显式指定时，员工 userId 列表，不能为空、不能重复，逗号分隔"},
		{Name: "work-date", Type: shortcut.FlagString, Desc: "规则生效日期，--work-date 如传入，必须为 YYYY-MM-DD 或 yyyy-MM-dd HH:mm:ss；不传时使用服务端当前时间"},
	},
	Constraints: []shortcut.Constraint{
		{Kind: shortcut.ConstraintCustom, Flags: []string{"users"}, Description: "省略时查询本人；显式传入 --users 时不能为空且用户 ID 不能重复"},
		{Kind: shortcut.ConstraintCustom, Flags: []string{"work-date"}, Description: "--work-date 如传入，必须为 YYYY-MM-DD 或 yyyy-MM-dd HH:mm:ss"},
	},
	Validate: func(rt *shortcut.RuntimeContext) error {
		if rt.Changed("users") {
			if err := attendanceValidateUserIDs(rt.StrSlice("users"), 0); err != nil {
				return err
			}
		}
		if rt.Str("work-date") != "" {
			if _, err := flexMillis(rt.Str("work-date")); err != nil {
				return fmt.Errorf("--work-date %w", err)
			}
		}
		return nil
	},
	Tips: []string{`dws attendance +get-complex-overtime-setting --users userId1`},
	Execute: func(rt *shortcut.RuntimeContext) error {
		users, err := attendanceReadUsers(rt)
		if err != nil {
			return err
		}
		params := map[string]any{"userIds": users}
		if rt.Str("work-date") != "" {
			workDate, err := flexMillis(rt.Str("work-date"))
			if err != nil {
				return err
			}
			params["workDate"] = workDate
		}
		return attendanceCallObject(rt, serverWukong, "get_complex_overtime_setting", params)
	},
}

// ── shift ───────────────────────────────────────────────────

// ListShift 批量查询员工班次信息（batch_get_employee_shifts）。
// ── schedule ────────────────────────────────────────────────

// GetSchedule 获取指定用户的排班记录（getScheduleByRange）。
var GetSchedule = shortcut.Shortcut{
	Service:     "attendance",
	Command:     "+get-schedule",
	Product:     serverWukong,
	Description: "获取指定用户一段时间内的排班记录",
	Intent:      "当你要查看排班制考勤组下员工在某段时间的排班记录（含排班 id、班次、是否休息）时使用，尤其是需要拿到排班 id 用于后续 BOSS 改签打卡（+boss-check）的场景；输入 userId 列表和起止时间，返回逐日排班明细。",
	Risk:        shortcut.RiskRead,
	Safety: contract.SafetySpec{
		Effect: "read", Risk: "low",
		Confirmation: "not_required", Idempotency: "idempotent",
	},
	Contract: corecmd.ContractDecl{
		Identity: contract.ToolIdentitySpec{
			ProductID:      "attendance",
			Name:           "shortcut_get_schedule",
			CanonicalPath:  "attendance.shortcut_get_schedule",
			CLIPath:        "attendance +get-schedule",
			PrimaryCLIPath: "attendance +get-schedule",
		},
		Description: "获取指定用户一段时间内的排班记录",
		Interface: &contract.InterfaceSpec{
			Mode:         "composite",
			Availability: "available",
			Reason:       "Reviewed built-in shortcut adapter: the executable CLI owns validation, optional multi-step orchestration, output projection, and confirmation; the complete command contract is not represented by one pinned MCP interface_ref.",
		},
		Selection: contract.SelectionSpec{
			AgentSummary: "获取指定用户一段时间内的排班记录",
			UseWhen:      []string{"当你要查看排班制考勤组下员工在某段时间的排班记录（含排班 id、班次、是否休息）时使用，尤其是需要拿到排班 id 用于后续 BOSS 改签打卡（+boss-check）的场景；输入 userId 列表和起止时间，返回逐日排班明细。"},
			AvoidWhen:    []string{"需要该 Shortcut 未公开的底层参数、原始响应或不同执行语义时，改用对应原子命令"},
			Examples:     []string{"dws attendance +get-schedule --users user001,user002 --start 2026-04-01 --end 2026-04-30"},
		},
	},
	Flags: []shortcut.Flag{
		{Name: "users", Type: shortcut.FlagStringSlice, Desc: "省略时查询当前登录用户本人；显式指定时，--users 不能为空，用户 ID 不能重复，逗号分隔"},
		{Name: "start", Type: shortcut.FlagString, Desc: "--start 必须是 YYYY-MM-DD 或 yyyy-MM-dd HH:mm:ss", Required: true},
		{Name: "end", Type: shortcut.FlagString, Desc: "--end 必须是 YYYY-MM-DD 或 yyyy-MM-dd HH:mm:ss，且不能早于 --start", Required: true},
	},
	Constraints: []shortcut.Constraint{
		{Kind: shortcut.ConstraintCustom, Flags: []string{"users"}, Description: "省略时查询本人；显式传入 --users 时不能为空，用户 ID 不能重复"},
		{Kind: shortcut.ConstraintCustom, Flags: []string{"start"}, Description: "--start 必须是 YYYY-MM-DD 或 yyyy-MM-dd HH:mm:ss"},
		{Kind: shortcut.ConstraintCustom, Flags: []string{"end"}, Description: "--end 必须是 YYYY-MM-DD 或 yyyy-MM-dd HH:mm:ss，且不能早于 --start"},
	},
	Validate: func(rt *shortcut.RuntimeContext) error {
		if rt.Changed("users") {
			if err := attendanceValidateUserIDs(rt.StrSlice("users"), 0); err != nil {
				return err
			}
		}
		start, err := dateToMillis(rt.Str("start"), false)
		if err != nil {
			return err
		}
		end, err := dateToMillis(rt.Str("end"), true)
		if err != nil {
			return err
		}
		if end < start {
			return fmt.Errorf("--end 不能早于 --start")
		}
		return nil
	},
	Tips: []string{`dws attendance +get-schedule --users user001,user002 --start 2026-04-01 --end 2026-04-30`},
	Execute: func(rt *shortcut.RuntimeContext) error {
		users, err := attendanceReadUsers(rt)
		if err != nil {
			return err
		}
		begin, err := dateToMillis(rt.Str("start"), false)
		if err != nil {
			return err
		}
		end, err := dateToMillis(rt.Str("end"), true)
		if err != nil {
			return err
		}
		return attendanceCallCollection(rt, serverWukong, "getScheduleByRange", map[string]any{
			"GetScheduleByRangeRequest": map[string]any{
				"userIdList":    users,
				"workDateBegin": begin,
				"workDateEnd":   end,
			},
		}, "schedules", true, nil, func(items []map[string]any) error {
			if err := attendanceValidatePositiveIntegerIDs(items, serverWukong+"/getScheduleByRange", "id"); err != nil {
				return err
			}
			return attendanceValidateUserAndTimeBinding(items, serverWukong+"/getScheduleByRange", users, "userId", "workDate", begin, end)
		}, "result")
	},
}

// ImportSchedule 导入排班记录到排班制考勤组（generateTurnSchedule）。
var ImportSchedule = shortcut.Shortcut{
	Service:     "attendance",
	Command:     "+import-schedule",
	Product:     serverWukong,
	Description: "导入排班记录到排班制考勤组",
	Intent:      "当管理员需要为排班制考勤组批量设置员工某几天上哪个班或休息时使用；输入考勤组 ID 和一组排班记录 JSON（含 userId/workDate/classId/isRest），会实际写入并生成员工的排班，直接影响这些人后续的打卡要求，务必确认 classId 和日期正确。",
	Risk:        shortcut.RiskWrite,
	Flags: []shortcut.Flag{
		{Name: "group-id", Type: shortcut.FlagInt, Desc: "考勤组 ID", Required: true},
		{Name: "schedules", Type: shortcut.FlagString, Desc: `排班记录 JSON 数组，每条含 userId/workDate(yyyy-MM-dd HH:mm:ss)/classId/isRest(Y|N)`, Required: true},
	},
	Tips: []string{`dws attendance +import-schedule --group-id 123456 --schedules '[{"userId":"user001","workDate":"2026-04-22 09:00:00","classId":123,"isRest":"N"}]'`},
	Execute: func(rt *shortcut.RuntimeContext) error {
		var scheduleVOS []map[string]any
		if err := json.Unmarshal([]byte(rt.Str("schedules")), &scheduleVOS); err != nil {
			return fmt.Errorf("invalid --schedules JSON: %w", err)
		}
		if len(scheduleVOS) == 0 {
			return fmt.Errorf("--schedules 至少需要一条排班记录")
		}
		required := []string{"userId", "workDate", "classId", "isRest"}
		for i, sched := range scheduleVOS {
			for _, field := range required {
				if _, ok := sched[field]; !ok {
					return fmt.Errorf("schedule[%d] 缺少必填字段: %s（必填: userId, workDate, classId, isRest）", i, field)
				}
			}
			if wd, ok := sched["workDate"].(string); ok {
				norm, err := flexDateTime(wd)
				if err != nil {
					return fmt.Errorf("schedule[%d] workDate 格式错误: %w", i, err)
				}
				sched["workDate"] = norm
			}
		}
		return rt.CallMCP("generateTurnSchedule", map[string]any{
			"GenerateTurnScheduleRequest": map[string]any{
				"groupId":     int64(rt.Int("group-id")),
				"scheduleVOS": scheduleVOS,
				"param": map[string]any{
					"useHistoryGroupAndShift": false,
				},
			},
		})
	},
}

// ── class ───────────────────────────────────────────────────

// SearchClass 查询当前用户可管理的班次列表（get_class_list）。
var SearchClass = shortcut.Shortcut{
	Service:     "attendance",
	Command:     "+search-class",
	Product:     serverWukong,
	Description: "查询当前用户可管理的班次详情列表",
	Intent:      "当你要浏览或按名称查找当前用户能管理的班次、以便拿到班次 ID 用于建组、排班或改班次时使用；可选按班次名关键字模糊搜索、按 ALL/我负责的过滤并分页，返回班次列表及详情。要看某个具体班次的完整配置用 +get-class。",
	Risk:        shortcut.RiskRead,
	Safety: contract.SafetySpec{
		Effect: "read", Risk: "low",
		Confirmation: "not_required", Idempotency: "idempotent",
	},
	Contract: corecmd.ContractDecl{
		Identity: contract.ToolIdentitySpec{
			ProductID:      "attendance",
			Name:           "shortcut_search_class",
			CanonicalPath:  "attendance.shortcut_search_class",
			CLIPath:        "attendance +search-class",
			PrimaryCLIPath: "attendance +search-class",
		},
		Description: "查询当前用户可管理的班次详情列表",
		Interface: &contract.InterfaceSpec{
			Mode:         "composite",
			Availability: "available",
			Reason:       "Reviewed built-in shortcut adapter: the executable CLI owns validation, optional multi-step orchestration, output projection, and confirmation; the complete command contract is not represented by one pinned MCP interface_ref.",
		},
		Selection: contract.SelectionSpec{
			AgentSummary: "查询当前用户可管理的班次详情列表",
			UseWhen:      []string{"当你要浏览或按名称查找当前用户能管理的班次、以便拿到班次 ID 用于建组、排班或改班次时使用；可选按班次名关键字模糊搜索、按 ALL/我负责的过滤并分页，返回班次列表及详情。要看某个具体班次的完整配置用 +get-class。"},
			AvoidWhen:    []string{"需要该 Shortcut 未公开的底层参数、原始响应或不同执行语义时，改用对应原子命令"},
			Examples:     []string{"dws attendance +search-class --query \"早班\" --filter-type MINE_OWN"},
		},
	},
	Flags: []shortcut.Flag{
		{Name: "query", Type: shortcut.FlagString, Desc: "班次名称关键字，模糊搜索"},
		{Name: "filter-type", Type: shortcut.FlagString, Enum: []string{"ALL", "MINE_OWN"}, Desc: "班次类型：ALL 全部 / MINE_OWN 我负责的"},
		{Name: "page", Type: shortcut.FlagInt, Default: "1", Desc: "--page 必须大于 0，从 1 开始"},
		{Name: "limit", Type: shortcut.FlagInt, Default: "20", Desc: "--limit 必须大于 0 且不超过 200"},
	},
	Constraints: []shortcut.Constraint{
		{Kind: shortcut.ConstraintCustom, Flags: []string{"page"}, Description: "--page 必须大于 0"},
		{Kind: shortcut.ConstraintCustom, Flags: []string{"limit"}, Description: "--limit 必须大于 0 且不超过 200"},
	},
	Validate: attendanceValidatePageRequest,
	Tips:     []string{`dws attendance +search-class --query "早班" --filter-type MINE_OWN`},
	Execute: func(rt *shortcut.RuntimeContext) error {
		page, limit, err := attendancePageInput(rt)
		if err != nil {
			return err
		}
		pageQuery := map[string]any{"pageIndex": page, "pageSize": limit}
		shiftParam := map[string]any{}
		if v := rt.Str("query"); v != "" {
			shiftParam["searchName"] = v
		}
		if v := rt.Str("filter-type"); v != "" {
			shiftParam["filterType"] = v
		}
		params := map[string]any{}
		if len(pageQuery) > 0 {
			params["PageQuery"] = pageQuery
		}
		if len(shiftParam) > 0 {
			params["ShiftParamVO"] = shiftParam
		}
		data, err := rt.CallMCPData(serverWukong, "get_class_list", params)
		if err != nil {
			return err
		}
		classes, err := searchClassProject(data)
		if err != nil {
			return err
		}
		complete, extra, err := attendancePageEvidence(data, serverWukong+"/get_class_list", page, limit, len(classes))
		if err != nil {
			return err
		}
		nextToken := ""
		if !complete {
			nextToken = strconv.Itoa(page + 1)
		}
		return attendanceOutputCollection(rt, "classes", classes, complete, extra, true, nextToken)
	},
}

// searchClassProject reshapes the raw get_class_list response into a clean class
// list ({classId, name, ownerName}) — clean output projection. Both
// the list container and per-item field names are probed defensively across
// result.items is the reviewed wire path. Missing/wrong collections and bad
// rows fail closed instead of becoming an empty list.
func searchClassProject(data map[string]any) ([]map[string]any, error) {
	raw, err := responsecheck.RequireObjectCollection(data, serverWukong+"/get_class_list", "result.items")
	if err != nil {
		return nil, err
	}
	out := make([]map[string]any, 0, len(raw))
	for index, item := range raw {
		m := item
		// get_class_list wraps each shift's identity/label under shiftVO
		// (item = {"shiftVO": {id, name, ...}}); unwrap it first, otherwise every
		// row projects empty and the whole command silently returns nothing.
		if value, present := m["shiftVO"]; present {
			vo, ok := value.(map[string]any)
			if !ok || len(vo) == 0 {
				return nil, responsecheck.Error(serverWukong+"/get_class_list", "malformed_item", fmt.Sprintf("result.items[%d].shiftVO 不是非空对象", index))
			}
			m = vo
		}
		row := map[string]any{}
		v, ok := attendanceFirst(m, "id", "classId", "class_id")
		identity, validIdentity := attendancePositiveInteger(v)
		if !ok || !validIdentity {
			return nil, responsecheck.Error(serverWukong+"/get_class_list", "missing_item_identity", fmt.Sprintf("result.items[%d] 缺少班次 ID", index))
		}
		row["classId"] = identity
		if v, ok := attendanceFirst(m, "name", "className", "class_name"); ok {
			row["name"] = v
		}
		if v, ok := attendanceFirst(m, "ownerName", "owner_name", "owner"); ok {
			row["ownerName"] = v
		}
		out = append(out, row)
	}
	if err := attendanceValidatePositiveIntegerIDs(out, serverWukong+"/get_class_list", "classId"); err != nil {
		return nil, err
	}
	return out, nil
}

// attendanceFirst returns the first present candidate key's value.
func attendanceFirst(m map[string]any, keys ...string) (any, bool) {
	for _, k := range keys {
		if v, ok := m[k]; ok {
			return v, true
		}
	}
	return nil, false
}

// GetClass 根据班次 ID 查询班次详情（get_class_detail）。
var GetClass = shortcut.Shortcut{
	Service:     "attendance",
	Command:     "+get-class",
	Product:     serverWukong,
	Description: "根据班次 ID 查询班次详情",
	Intent:      "当你已知某个班次的 ID、想查看它的完整配置（上下班时间段、休息时段、负责人等）时使用，例如更新班次前先读取现状；输入班次 ID，返回该班次的详细设置。若不知道班次 ID，先用 +search-class 搜索。",
	Risk:        shortcut.RiskRead,
	Safety: contract.SafetySpec{
		Effect: "read", Risk: "low",
		Confirmation: "not_required", Idempotency: "idempotent",
	},
	Contract: corecmd.ContractDecl{
		Identity: contract.ToolIdentitySpec{
			ProductID:      "attendance",
			Name:           "shortcut_get_class",
			CanonicalPath:  "attendance.shortcut_get_class",
			CLIPath:        "attendance +get-class",
			PrimaryCLIPath: "attendance +get-class",
		},
		Description: "根据班次 ID 查询班次详情",
		Interface: &contract.InterfaceSpec{
			Mode:         "composite",
			Availability: "available",
			Reason:       "Reviewed built-in shortcut adapter: the executable CLI owns strict response validation and output projection for this attendance detail operation.",
		},
		Selection: contract.SelectionSpec{
			AgentSummary: "根据班次 ID 查询班次详情",
			UseWhen:      []string{"当你已知某个班次的 ID、想查看它的完整配置（上下班时间段、休息时段、负责人等）时使用，例如更新班次前先读取现状；输入班次 ID，返回该班次的详细设置。若不知道班次 ID，先用 +search-class 搜索。"},
			AvoidWhen:    []string{"不知道班次 ID 时先用 +search-class；不要用本读取命令代替创建或更新班次。"},
			Examples:     []string{"dws attendance +get-class --class-id 12345"},
		},
	},
	Flags: []shortcut.Flag{
		{Name: "class-id", Type: shortcut.FlagInt, Desc: "--class-id 必须大于 0，表示班次 ID", Required: true},
	},
	Constraints: []shortcut.Constraint{{Kind: shortcut.ConstraintCustom, Flags: []string{"class-id"}, Description: "--class-id 必须大于 0"}},
	Validate: func(rt *shortcut.RuntimeContext) error {
		if rt.Int("class-id") <= 0 {
			return fmt.Errorf("--class-id 必须大于 0")
		}
		return nil
	},
	Tips: []string{`dws attendance +get-class --class-id 1170996821`},
	Execute: func(rt *shortcut.RuntimeContext) error {
		requested := int64(rt.Int("class-id"))
		data, err := rt.CallMCPData(serverWukong, "get_class_detail", map[string]any{"classId": requested})
		if err != nil {
			return err
		}
		value, err := responsecheck.RequireSingleObjectResult(data, serverWukong+"/get_class_detail")
		if err != nil {
			return err
		}
		identityValue, ok := attendanceNestedValue(value, "shiftVO", "id")
		identity, valid := attendancePositiveInteger(identityValue)
		if !ok || !valid || identity != requested {
			return responsecheck.Error(serverWukong+"/get_class_detail", "object_identity_mismatch", "响应 shiftVO.id 与请求 classId 不一致")
		}
		return rt.Output(map[string]any{"value": value})
	},
}

// CreateClass 创建班次（create_class_setting）。
var CreateClass = shortcut.Shortcut{
	Service:     "attendance",
	Command:     "+create-class",
	Product:     serverWukong,
	Description: "创建班次（checkTime 用 HH:mm，自动转时间戳）",
	Intent:      "当你要新建一个考勤班次（定义几点上班、几点下班、休息时段等）供后续排班或考勤组使用时使用；输入班次名称和包含 sections 上下班时间段的 class-vo JSON（checkTime 用 HH:mm），会实际在企业里创建一个新班次。",
	Risk:        shortcut.RiskWrite,
	Flags: []shortcut.Flag{
		{Name: "name", Type: shortcut.FlagString, Desc: "班次名称", Required: true},
		{Name: "owner", Type: shortcut.FlagString, Desc: "班次负责人 userId"},
		{Name: "class-vo", Type: shortcut.FlagString, Desc: `完整 TopAtClassVO JSON，必须含 sections（如 {"sections":[{"times":[{"checkType":"OnDuty","checkTime":"09:00","across":0},{"checkType":"OffDuty","checkTime":"18:00","across":0}]}]}）`, Required: true},
	},
	Tips: []string{`dws attendance +create-class --name "早班" --class-vo '{"sections":[{"times":[{"checkType":"OnDuty","checkTime":"08:00","across":0},{"checkType":"OffDuty","checkTime":"17:00","across":0}]}]}'`},
	Execute: func(rt *shortcut.RuntimeContext) error {
		classVO := map[string]any{}
		if raw := rt.Str("class-vo"); raw != "" {
			if err := json.Unmarshal([]byte(raw), &classVO); err != nil {
				return fmt.Errorf("invalid --class-vo JSON: %w", err)
			}
		}
		if rt.Changed("name") {
			classVO["name"] = rt.Str("name")
		}
		if rt.Changed("owner") {
			classVO["owner"] = rt.Str("owner")
		}
		if classVO["name"] == nil || classVO["name"] == "" {
			return fmt.Errorf("--name 是必填项，请指定班次名称")
		}
		if classVO["sections"] == nil {
			return fmt.Errorf("--class-vo 中必须包含 sections 字段（班次上下班时间段）")
		}
		convertClassCheckTime(classVO)
		return rt.CallMCP("create_class_setting", map[string]any{
			"TopAtClassVO": classVO,
		})
	},
}

// UpdateClass 更新班次（update_class_setting）。
var UpdateClass = shortcut.Shortcut{
	Service:     "attendance",
	Command:     "+update-class",
	Product:     serverWukong,
	Description: "更新已有班次（仅传要修改的字段）",
	Intent:      "当你要修改一个已存在班次的配置（改名、换负责人或调整上下班时间段）时使用；输入班次 ID 和需要变更的字段（其余保持原值），会实际更新该班次设置，进而影响所有使用该班次的员工打卡要求。建议先用 +get-class 确认现状。",
	Risk:        shortcut.RiskWrite,
	Flags: []shortcut.Flag{
		{Name: "class-id", Type: shortcut.FlagInt, Desc: "班次 ID", Required: true},
		{Name: "name", Type: shortcut.FlagString, Desc: "班次名称（不传则保持原值）"},
		{Name: "owner", Type: shortcut.FlagString, Desc: "班次负责人 userId（不传则保持原值）"},
		{Name: "class-vo", Type: shortcut.FlagString, Desc: "完整 TopAtClassVO JSON（checkTime 用 HH:mm，自动转时间戳）"},
	},
	Tips: []string{`dws attendance +update-class --class-id 1170996821 --name "新早班"`},
	Execute: func(rt *shortcut.RuntimeContext) error {
		classVO := map[string]any{}
		if raw := rt.Str("class-vo"); raw != "" {
			if err := json.Unmarshal([]byte(raw), &classVO); err != nil {
				return fmt.Errorf("invalid --class-vo JSON: %w", err)
			}
		}
		classVO["id"] = int64(rt.Int("class-id"))
		if rt.Changed("name") {
			classVO["name"] = rt.Str("name")
		}
		if rt.Changed("owner") {
			classVO["owner"] = rt.Str("owner")
		}
		convertClassCheckTime(classVO)
		return rt.CallMCP("update_class_setting", map[string]any{
			"TopAtClassVO": classVO,
		})
	},
}

// ── adjustment rule ─────────────────────────────────────────

// GetAdjustmentRule 查询补卡规则详情（get_adjustment_rule_detail）。
var GetAdjustmentRule = shortcut.Shortcut{
	Service:     "attendance",
	Command:     "+get-adjustment-rule",
	Product:     serverWukong,
	Description: "根据补卡规则主键 ID 查询补卡规则详情",
	Intent:      "当你已知某条补卡规则的主键 ID、想查看它的具体规则内容（每月可补卡次数、时限、适用范围等）时使用；输入 adjustmentId，返回该补卡规则的完整详情。不知道 ID 时先用 +search-adjustment-rule 列出。",
	Risk:        shortcut.RiskRead,
	Safety: contract.SafetySpec{
		Effect: "read", Risk: "low",
		Confirmation: "not_required", Idempotency: "idempotent",
	},
	Contract: corecmd.ContractDecl{
		Identity: contract.ToolIdentitySpec{
			ProductID:      "attendance",
			Name:           "shortcut_get_adjustment_rule",
			CanonicalPath:  "attendance.shortcut_get_adjustment_rule",
			CLIPath:        "attendance +get-adjustment-rule",
			PrimaryCLIPath: "attendance +get-adjustment-rule",
		},
		Description: "根据补卡规则主键 ID 查询补卡规则详情",
		Interface: &contract.InterfaceSpec{
			Mode:         contract.InterfaceModeComposite,
			Availability: contract.InterfaceAvailable,
			Reason:       attendanceCompatibilityInterfaceReason,
		},
		Selection: contract.SelectionSpec{
			AgentSummary: "根据补卡规则主键 ID 查询补卡规则详情",
			UseWhen:      []string{"当你已知某条补卡规则的主键 ID、想查看它的具体规则内容（每月可补卡次数、时限、适用范围等）时使用；输入 adjustmentId，返回该补卡规则的完整详情。不知道 ID 时先用 +search-adjustment-rule 列出。"},
			AvoidWhen:    []string{"需要该 Shortcut 未公开的底层参数、原始响应或不同执行语义时，改用对应原子命令"},
			Examples:     []string{"dws attendance +get-adjustment-rule --adjustment-id 12345"},
		},
	},
	Flags: []shortcut.Flag{
		{Name: "adjustment-id", Type: shortcut.FlagInt, Desc: "补卡规则主键 ID", Required: true},
	},
	Tips: []string{`dws attendance +get-adjustment-rule --adjustment-id 12345`},
	Execute: func(rt *shortcut.RuntimeContext) error {
		return attendanceCallObject(rt, serverWukong, "get_adjustment_rule_detail", map[string]any{
			"adjustmentId": int64(rt.Int("adjustment-id")),
		})
	},
}

// SearchAdjustmentRule 查询补卡规则列表（get_adjustment_rule）。
var SearchAdjustmentRule = shortcut.Shortcut{
	Service:     "attendance",
	Command:     "+search-adjustment-rule",
	Product:     serverWukong,
	Description: "查询当前用户可管理的补卡规则列表",
	Intent:      "当你要浏览或按名称查找当前用户可管理的补卡规则时使用；可选按规则名关键字模糊搜索并分页，返回带稳定候选 ID 的补卡规则列表。当前下游详情接口对搜索得到的 ID 返回空 result，因此本命令不承诺可继续读取详情。",
	Risk:        shortcut.RiskRead,
	Safety: contract.SafetySpec{
		Effect: "read", Risk: "low",
		Confirmation: "not_required", Idempotency: "idempotent",
	},
	Contract: corecmd.ContractDecl{
		Identity: contract.ToolIdentitySpec{
			ProductID:      "attendance",
			Name:           "shortcut_search_adjustment_rule",
			CanonicalPath:  "attendance.shortcut_search_adjustment_rule",
			CLIPath:        "attendance +search-adjustment-rule",
			PrimaryCLIPath: "attendance +search-adjustment-rule",
		},
		Description: "查询当前用户可管理的补卡规则列表",
		Interface: &contract.InterfaceSpec{
			Mode:         "composite",
			Availability: "available",
			Reason:       "Reviewed built-in shortcut adapter: the executable CLI owns validation, optional multi-step orchestration, output projection, and confirmation; the complete command contract is not represented by one pinned MCP interface_ref.",
		},
		Selection: contract.SelectionSpec{
			AgentSummary: "查询当前用户可管理的补卡规则列表",
			UseWhen:      []string{"当你要浏览或按名称查找当前用户可管理的补卡规则时使用；可选按规则名关键字模糊搜索并分页，返回带稳定候选 ID 的补卡规则列表。当前下游详情接口对搜索得到的 ID 返回空 result，因此本命令不承诺可继续读取详情。"},
			AvoidWhen:    []string{"需要完整补卡规则详情时应报告当前下游详情能力 unavailable，不要把搜索摘要或空 result 当作详情成功"},
			Examples:     []string{"dws attendance +search-adjustment-rule --query \"标准\" --page 1 --limit 50"},
		},
	},
	Flags: []shortcut.Flag{
		{Name: "query", Type: shortcut.FlagString, Desc: "补卡规则名称关键字，模糊搜索"},
		{Name: "page", Type: shortcut.FlagInt, Default: "1", Desc: "--page 必须大于 0，从 1 开始"},
		{Name: "limit", Type: shortcut.FlagInt, Default: "20", Desc: "--limit 必须大于 0 且不超过 200"},
	},
	Constraints: []shortcut.Constraint{
		{Kind: shortcut.ConstraintCustom, Flags: []string{"page"}, Description: "--page 必须大于 0"},
		{Kind: shortcut.ConstraintCustom, Flags: []string{"limit"}, Description: "--limit 必须大于 0 且不超过 200"},
	},
	Validate: attendanceValidatePageRequest,
	Tips:     []string{`dws attendance +search-adjustment-rule --query "标准" --page 1 --limit 50`},
	Execute: func(rt *shortcut.RuntimeContext) error {
		param := map[string]any{}
		if v := rt.Str("query"); v != "" {
			param["name"] = v
		}
		page, limit, err := attendancePageInput(rt)
		if err != nil {
			return err
		}
		param["currentPage"] = page
		param["pageSize"] = limit
		data, err := rt.CallMCPData(serverWukong, "get_adjustment_rule", map[string]any{
			"ATRuleQueryParam": param,
		})
		if err != nil {
			return err
		}
		rules, err := searchRuleProject(data, serverWukong+"/get_adjustment_rule", "result.adjustmentList")
		if err != nil {
			return err
		}
		complete, extra, err := attendancePageEvidence(data, serverWukong+"/get_adjustment_rule", page, limit, len(rules))
		if err != nil {
			return err
		}
		nextToken := ""
		if !complete {
			nextToken = strconv.Itoa(page + 1)
		}
		return attendanceOutputCollection(rt, "rules", rules, complete, extra, true, nextToken)
	},
}

// searchRuleProject reshapes the raw get_adjustment_rule / get_overtime_rule
// response into a clean rule list ({ruleId, name}). Each caller supplies the
// single reviewed collection path; missing/wrong collections and malformed
// rows fail closed instead of becoming an empty list.
func searchRuleProject(data map[string]any, operation string, paths ...string) ([]map[string]any, error) {
	// get_overtime_rule nests the list under result.atRuleList and
	// get_adjustment_rule under result.adjustmentList; both wrap each rule's
	// identity/label under entityVO. Probe those container keys AND unwrap
	// entityVO, otherwise +search-overtime-rule / +search-adjustment-rule
	// silently return empty despite the backend returning rules.
	raw, err := responsecheck.RequireObjectCollection(data, operation, paths...)
	if err != nil {
		return nil, err
	}
	out := make([]map[string]any, 0, len(raw))
	for index, item := range raw {
		m := item
		if value, present := m["entityVO"]; present {
			vo, ok := value.(map[string]any)
			if !ok || len(vo) == 0 {
				return nil, responsecheck.Error(operation, "malformed_item", fmt.Sprintf("规则结果第 %d 项 entityVO 不是非空对象", index))
			}
			m = vo
		}
		row := map[string]any{}
		v, ok := attendanceFirst(m, "id", "ruleId", "rule_id", "adjustmentId", "overtimeId")
		identity, validIdentity := attendancePositiveInteger(v)
		if !ok || !validIdentity {
			return nil, responsecheck.Error(operation, "missing_item_identity", fmt.Sprintf("规则结果第 %d 项缺少规则 ID", index))
		}
		row["ruleId"] = identity
		if v, ok := attendanceFirst(m, "name", "ruleName", "rule_name"); ok {
			row["name"] = v
		}
		out = append(out, row)
	}
	if err := attendanceValidatePositiveIntegerIDs(out, operation, "ruleId"); err != nil {
		return nil, err
	}
	return out, nil
}

// ── overtime rule ───────────────────────────────────────────

// GetOvertimeRule 查询加班规则详情（get_overtime_rule_detail）。
var GetOvertimeRule = shortcut.Shortcut{
	Service:     "attendance",
	Command:     "+get-overtime-rule",
	Product:     serverWukong,
	Description: "根据加班规则主键 ID 查询加班规则详情",
	Intent:      "当你已知某条加班规则的主键 ID、想查看它的具体内容（工作日/休息日/节假日加班计算方式、适用范围等）时使用；输入 overtimeId，返回该加班规则的完整详情。不知道 ID 时先用 +search-overtime-rule 列出。",
	Risk:        shortcut.RiskRead,
	Safety: contract.SafetySpec{
		Effect: "read", Risk: "low",
		Confirmation: "not_required", Idempotency: "idempotent",
	},
	Contract: corecmd.ContractDecl{
		Identity: contract.ToolIdentitySpec{
			ProductID:      "attendance",
			Name:           "shortcut_get_overtime_rule",
			CanonicalPath:  "attendance.shortcut_get_overtime_rule",
			CLIPath:        "attendance +get-overtime-rule",
			PrimaryCLIPath: "attendance +get-overtime-rule",
		},
		Description: "根据加班规则主键 ID 查询加班规则详情",
		Interface: &contract.InterfaceSpec{
			Mode:         "composite",
			Availability: "available",
			Reason:       "Reviewed built-in shortcut adapter: the executable CLI owns validation, optional multi-step orchestration, output projection, and confirmation; the complete command contract is not represented by one pinned MCP interface_ref.",
		},
		Selection: contract.SelectionSpec{
			AgentSummary: "根据加班规则主键 ID 查询加班规则详情",
			UseWhen:      []string{"当你已知某条加班规则的主键 ID、想查看它的具体内容（工作日/休息日/节假日加班计算方式、适用范围等）时使用；输入 overtimeId，返回该加班规则的完整详情。不知道 ID 时先用 +search-overtime-rule 列出。"},
			AvoidWhen:    []string{"需要该 Shortcut 未公开的底层参数、原始响应或不同执行语义时，改用对应原子命令"},
			Examples:     []string{"dws attendance +get-overtime-rule --overtime-id 12345"},
		},
	},
	Flags: []shortcut.Flag{
		{Name: "overtime-id", Type: shortcut.FlagInt, Desc: "--overtime-id 必须大于 0，表示加班规则主键 ID", Required: true},
	},
	Constraints: []shortcut.Constraint{{Kind: shortcut.ConstraintCustom, Flags: []string{"overtime-id"}, Description: "--overtime-id 必须大于 0"}},
	Validate: func(rt *shortcut.RuntimeContext) error {
		if rt.Int("overtime-id") <= 0 {
			return fmt.Errorf("--overtime-id 必须大于 0")
		}
		return nil
	},
	Tips: []string{`dws attendance +get-overtime-rule --overtime-id 12345`},
	Execute: func(rt *shortcut.RuntimeContext) error {
		requested := int64(rt.Int("overtime-id"))
		data, err := rt.CallMCPData(serverWukong, "get_overtime_rule_detail", map[string]any{"overtimeId": requested})
		if err != nil {
			return err
		}
		value, err := responsecheck.RequireSingleObjectResult(data, serverWukong+"/get_overtime_rule_detail")
		if err != nil {
			return err
		}
		identity, valid := attendancePositiveInteger(value["id"])
		if !valid || identity != requested {
			return responsecheck.Error(serverWukong+"/get_overtime_rule_detail", "object_identity_mismatch", "响应 id 与请求 overtimeId 不一致")
		}
		return rt.Output(map[string]any{"value": value})
	},
}

// SearchOvertimeRule 查询加班规则列表（get_overtime_rule）。
var SearchOvertimeRule = shortcut.Shortcut{
	Service:     "attendance",
	Command:     "+search-overtime-rule",
	Product:     serverWukong,
	Description: "查询当前用户可管理的加班规则列表",
	Intent:      "当你要浏览或按名称查找当前用户可管理的加班规则、以便拿到规则 ID 做进一步查看时使用；可选按规则名关键字模糊搜索并分页，返回加班规则列表。要看某条规则的完整内容用 +get-overtime-rule。",
	Risk:        shortcut.RiskRead,
	Safety: contract.SafetySpec{
		Effect: "read", Risk: "low",
		Confirmation: "not_required", Idempotency: "idempotent",
	},
	Contract: corecmd.ContractDecl{
		Identity: contract.ToolIdentitySpec{
			ProductID:      "attendance",
			Name:           "shortcut_search_overtime_rule",
			CanonicalPath:  "attendance.shortcut_search_overtime_rule",
			CLIPath:        "attendance +search-overtime-rule",
			PrimaryCLIPath: "attendance +search-overtime-rule",
		},
		Description: "查询当前用户可管理的加班规则列表",
		Interface: &contract.InterfaceSpec{
			Mode:         "composite",
			Availability: "available",
			Reason:       "Reviewed built-in shortcut adapter: the executable CLI owns validation, optional multi-step orchestration, output projection, and confirmation; the complete command contract is not represented by one pinned MCP interface_ref.",
		},
		Selection: contract.SelectionSpec{
			AgentSummary: "查询当前用户可管理的加班规则列表",
			UseWhen:      []string{"当你要浏览或按名称查找当前用户可管理的加班规则、以便拿到规则 ID 做进一步查看时使用；可选按规则名关键字模糊搜索并分页，返回加班规则列表。要看某条规则的完整内容用 +get-overtime-rule。"},
			AvoidWhen:    []string{"需要该 Shortcut 未公开的底层参数、原始响应或不同执行语义时，改用对应原子命令"},
			Examples:     []string{"dws attendance +search-overtime-rule --query \"节假日\" --page 1 --limit 50"},
		},
	},
	Flags: []shortcut.Flag{
		{Name: "query", Type: shortcut.FlagString, Desc: "加班规则名称关键字，模糊搜索"},
		{Name: "page", Type: shortcut.FlagInt, Default: "1", Desc: "--page 必须大于 0，从 1 开始"},
		{Name: "limit", Type: shortcut.FlagInt, Default: "20", Desc: "--limit 必须大于 0 且不超过 200"},
	},
	Constraints: []shortcut.Constraint{
		{Kind: shortcut.ConstraintCustom, Flags: []string{"page"}, Description: "--page 必须大于 0"},
		{Kind: shortcut.ConstraintCustom, Flags: []string{"limit"}, Description: "--limit 必须大于 0 且不超过 200"},
	},
	Validate: attendanceValidatePageRequest,
	Tips:     []string{`dws attendance +search-overtime-rule --query "节假日" --page 1 --limit 50`},
	Execute: func(rt *shortcut.RuntimeContext) error {
		param := map[string]any{}
		if v := rt.Str("query"); v != "" {
			param["name"] = v
		}
		page, limit, err := attendancePageInput(rt)
		if err != nil {
			return err
		}
		param["currentPage"] = page
		param["pageSize"] = limit
		data, err := rt.CallMCPData(serverWukong, "get_overtime_rule", map[string]any{
			"ATRuleQueryParam": param,
		})
		if err != nil {
			return err
		}
		rules, err := searchRuleProject(data, serverWukong+"/get_overtime_rule", "result.atRuleList")
		if err != nil {
			return err
		}
		complete, extra, err := attendancePageEvidence(data, serverWukong+"/get_overtime_rule", page, limit, len(rules))
		if err != nil {
			return err
		}
		nextToken := ""
		if !complete {
			nextToken = strconv.Itoa(page + 1)
		}
		return attendanceOutputCollection(rt, "rules", rules, complete, extra, true, nextToken)
	},
}

// ── group ───────────────────────────────────────────────────

// SearchGroup 查询当前用户可管理的考勤组列表（get_simple_groups）。
var SearchGroup = shortcut.Shortcut{
	Service:     "attendance",
	Command:     "+search-group",
	Product:     serverWukong,
	Description: "查询当前用户可管理的考勤组列表",
	Intent:      "当你要浏览或按名称查找当前用户可管理的考勤组、以便拿到考勤组 ID 用于查看详情、改成员或改配置时使用；可选按名称关键字、考勤组类型（固定班制/排班制/自由工时）过滤，并可选带出定位/Wifi/蓝牙信息，分页返回考勤组简要列表。",
	Risk:        shortcut.RiskRead,
	Safety: contract.SafetySpec{
		Effect: "read", Risk: "low",
		Confirmation: "not_required", Idempotency: "idempotent",
	},
	Contract: corecmd.ContractDecl{
		Identity: contract.ToolIdentitySpec{
			ProductID:      "attendance",
			Name:           "shortcut_search_group",
			CanonicalPath:  "attendance.shortcut_search_group",
			CLIPath:        "attendance +search-group",
			PrimaryCLIPath: "attendance +search-group",
		},
		Description: "查询当前用户可管理的考勤组列表",
		Interface: &contract.InterfaceSpec{
			Mode:         contract.InterfaceModeComposite,
			Availability: contract.InterfaceAvailable,
			Reason:       attendanceCompatibilityInterfaceReason,
		},
		Selection: contract.SelectionSpec{
			AgentSummary: "查询当前用户可管理的考勤组列表",
			UseWhen:      []string{"当你要浏览或按名称查找当前用户可管理的考勤组、以便拿到考勤组 ID 用于查看详情、改成员或改配置时使用；可选按名称关键字、考勤组类型（固定班制/排班制/自由工时）过滤，并可选带出定位/Wifi/蓝牙信息，分页返回考勤组简要列表。"},
			AvoidWhen:    []string{"需要该 Shortcut 未公开的底层参数、原始响应或不同执行语义时，改用对应原子命令"},
			Examples:     []string{"dws attendance +search-group --query \"研发\" --type FIXED --limit 50"},
		},
	},
	Flags: []shortcut.Flag{
		{Name: "query", Type: shortcut.FlagString, Desc: "考勤组名称关键字，模糊搜索"},
		{Name: "type", Type: shortcut.FlagString, Enum: []string{"FIXED", "TURN", "NONE"}, Desc: "考勤组类型：FIXED 固定班制 / TURN 排班制 / NONE 自由工时"},
		{Name: "query-position", Type: shortcut.FlagBool, Desc: "是否查询地理定位和 Wifi 名称"},
		{Name: "query-ble", Type: shortcut.FlagBool, Desc: "是否查询蓝牙设备列表"},
		{Name: "page", Type: shortcut.FlagInt, Default: "1", Desc: "页码，从 1 开始"},
		{Name: "limit", Type: shortcut.FlagInt, Default: "20", Desc: "每页条数，200 以内"},
	},
	Tips: []string{`dws attendance +search-group --query "研发" --type FIXED --limit 50`},
	Execute: func(rt *shortcut.RuntimeContext) error {
		searchParam := map[string]any{}
		if v := rt.Str("query"); v != "" {
			searchParam["queryStr"] = v
		}
		if v := rt.Str("type"); v != "" {
			searchParam["type"] = v
		}
		if rt.Changed("query-position") {
			searchParam["queryPositionAndWifiNames"] = rt.Bool("query-position")
		}
		if rt.Changed("query-ble") {
			searchParam["queryBleDeviceList"] = rt.Bool("query-ble")
		}
		if len(searchParam) == 0 {
			searchParam["queryPositionAndWifiNames"] = false
			searchParam["queryBleDeviceList"] = false
		}
		page, limit, err := attendancePageInput(rt)
		if err != nil {
			return err
		}
		data, err := rt.CallMCPData(serverWukong, "get_simple_groups", map[string]any{
			"param": searchParam,
			"pageQuery": map[string]any{
				"pageIndex": page,
				"pageSize":  limit,
			},
		})
		if err != nil {
			return err
		}
		groups, err := searchGroupProject(data)
		if err != nil {
			return err
		}
		complete, extra, err := attendancePageEvidence(data, serverWukong+"/get_simple_groups", page, limit, len(groups))
		if err != nil {
			return err
		}
		return rt.Output(attendanceCollectionPayload("groups", groups, complete, extra))
	},
}

// searchGroupProject reshapes the raw get_simple_groups response into a clean
// attendance-group list ({groupId, name, type}) — clean output projection.
// The exact result.items collection and each row identity are required, so an
// unknown shape cannot masquerade as a legitimate empty search result.
func searchGroupProject(data map[string]any) ([]map[string]any, error) {
	raw, err := responsecheck.RequireObjectCollection(data, serverWukong+"/get_simple_groups", "result.items")
	if err != nil {
		return nil, err
	}
	out := make([]map[string]any, 0, len(raw))
	for index, m := range raw {
		row := map[string]any{}
		v, ok := attendanceFirst(m, "id", "groupId", "group_id")
		if !ok || v == nil {
			return nil, responsecheck.Error(serverWukong+"/get_simple_groups", "missing_item_identity", fmt.Sprintf("result.items[%d] 缺少考勤组 ID", index))
		}
		row["groupId"] = v
		if v, ok := attendanceFirst(m, "name", "groupName", "group_name"); ok {
			row["name"] = v
		}
		if v, ok := attendanceFirst(m, "type", "groupType", "group_type"); ok {
			row["type"] = v
		}
		out = append(out, row)
	}
	return out, nil
}

// GetGroup 根据考勤组 ID 查询考勤组全量信息（get_group_detail）。
var GetGroup = shortcut.Shortcut{
	Service:     "attendance",
	Command:     "+get-group",
	Product:     serverWukong,
	Description: "根据考勤组 ID 查询考勤组全量信息",
	Intent:      "当你已知考勤组 ID、想一次性看它的全部配置（成员、班次、打卡地点、Wifi、蓝牙、规则等）时使用，例如修改考勤组前先了解现状；输入考勤组 ID，返回该组的全量信息。只想取部分子集时用 +get-group-filtered。",
	Risk:        shortcut.RiskRead,
	Flags: []shortcut.Flag{
		{Name: "group-id", Type: shortcut.FlagInt, Desc: "考勤组 ID", Required: true},
	},
	Tips: []string{`dws attendance +get-group --group-id 123456`},
	Execute: func(rt *shortcut.RuntimeContext) error {
		return rt.CallMCP("get_group_detail", map[string]any{
			"groupId": int64(rt.Int("group-id")),
		})
	},
}

// GetGroupFiltered 按需查询考勤组成员/地址/蓝牙/Wifi（get_group_filtered_detail）。
var GetGroupFiltered = shortcut.Shortcut{
	Service:     "attendance",
	Command:     "+get-group-filtered",
	Product:     serverWukong,
	Description: "按需查询考勤组成员/打卡地址/蓝牙/Wifi 子集",
	Intent:      "当你只想要考勤组的某几类信息（成员、打卡地址、Wifi、蓝牙），不需要整组全量数据以减少返回体积时使用；输入考勤组 ID 并用开关指定要哪些子集，只返回勾选的部分。需要全部信息时用 +get-group。",
	Risk:        shortcut.RiskRead,
	Flags: []shortcut.Flag{
		{Name: "group-id", Type: shortcut.FlagInt, Desc: "考勤组 ID", Required: true},
		{Name: "member", Type: shortcut.FlagBool, Desc: "是否查询考勤组成员信息"},
		{Name: "position", Type: shortcut.FlagBool, Desc: "是否查询打卡地址"},
		{Name: "wifi", Type: shortcut.FlagBool, Desc: "是否查询打卡 Wifi"},
		{Name: "bles", Type: shortcut.FlagBool, Desc: "是否查询打卡蓝牙"},
	},
	Tips: []string{`dws attendance +get-group-filtered --group-id 123456 --member --position`},
	Execute: func(rt *shortcut.RuntimeContext) error {
		return rt.CallMCP("get_group_filtered_detail", map[string]any{
			"groupId": int64(rt.Int("group-id")),
			"GroupResultFilter": map[string]any{
				"includeMember":   rt.Bool("member"),
				"includePosition": rt.Bool("position"),
				"includeWifi":     rt.Bool("wifi"),
				"includeBles":     rt.Bool("bles"),
			},
		})
	},
}

// UpdateGroupMembers 更新考勤组成员（update_group_member）。
var UpdateGroupMembers = shortcut.Shortcut{
	Service:     "attendance",
	Command:     "+update-group-members",
	Product:     serverWukong,
	Description: "更新考勤组成员（增删考勤人员/部门/无需考勤人员）",
	Intent:      "当你要把员工或部门加入/移出某个考勤组，或调整无需考勤人员名单时使用，例如新人入职后加入考勤组、离职后移出；输入考勤组 ID 和要增删的 userId/部门列表，会实际变更该考勤组成员，直接影响这些人是否需要打卡。",
	Risk:        shortcut.RiskWrite,
	Flags: []shortcut.Flag{
		{Name: "group-id", Type: shortcut.FlagInt, Desc: "考勤组 ID", Required: true},
		{Name: "add-users", Type: shortcut.FlagStringSlice, Desc: "添加考勤人员 userId 列表，逗号分隔，最多 20 个"},
		{Name: "remove-users", Type: shortcut.FlagStringSlice, Desc: "删除考勤人员 userId 列表，逗号分隔，最多 20 个"},
		{Name: "add-extra-users", Type: shortcut.FlagStringSlice, Desc: "添加无需考勤人员 userId 列表，逗号分隔，最多 20 个"},
		{Name: "remove-extra-users", Type: shortcut.FlagStringSlice, Desc: "删除无需考勤成员 userId 列表，逗号分隔，最多 20 个"},
		{Name: "add-depts", Type: shortcut.FlagStringSlice, Desc: "添加考勤部门 ID 列表，逗号分隔（全公司根部门 id 为 -1）"},
		{Name: "remove-depts", Type: shortcut.FlagStringSlice, Desc: "删除考勤部门 ID 列表，逗号分隔（全公司根部门 id 为 -1）"},
	},
	Tips: []string{`dws attendance +update-group-members --group-id 123456 --add-users userId1,userId2`},
	Execute: func(rt *shortcut.RuntimeContext) error {
		updateParam := map[string]any{}
		if v := rt.StrSlice("add-users"); len(v) > 0 {
			updateParam["addUsers"] = v
		}
		if v := rt.StrSlice("remove-users"); len(v) > 0 {
			updateParam["removeUsers"] = v
		}
		if v := rt.StrSlice("add-extra-users"); len(v) > 0 {
			updateParam["addExtraUsers"] = v
		}
		if v := rt.StrSlice("remove-extra-users"); len(v) > 0 {
			updateParam["removeExtraUsers"] = v
		}
		if v := rt.StrSlice("add-depts"); len(v) > 0 {
			updateParam["addDepts"] = v
		}
		if v := rt.StrSlice("remove-depts"); len(v) > 0 {
			updateParam["removeDepts"] = v
		}
		if len(updateParam) == 0 {
			return fmt.Errorf("至少需要指定一个变更项：--add-users / --remove-users / --add-extra-users / --remove-extra-users / --add-depts / --remove-depts")
		}
		return rt.CallMCP("update_group_member", map[string]any{
			"groupId":     int64(rt.Int("group-id")),
			"updateParam": updateParam,
		})
	},
}

// CreateGroup 创建考勤组（create_group_setting）。
var CreateGroup = shortcut.Shortcut{
	Service:     "attendance",
	Command:     "+create-group",
	Product:     serverWukong,
	Description: "创建考勤组（复杂子对象用 --group-vo JSON 传入）",
	Intent:      "当你要为团队新建一个考勤组（选定固定班制/排班制/自由工时、班次、打卡范围等）时使用；输入考勤组名称、类型和 group-vo JSON（固定班制须含 workDayClassList 和 defaultClassId），会实际创建一个新的考勤组。",
	Risk:        shortcut.RiskWrite,
	Flags: []shortcut.Flag{
		{Name: "name", Type: shortcut.FlagString, Desc: "考勤组名称", Required: true},
		{Name: "type", Type: shortcut.FlagString, Enum: []string{"FIXED", "TURN", "NONE"}, Desc: "考勤组类型：FIXED 固定班制 / TURN 排班制 / NONE 自由工时", Required: true},
		{Name: "owner", Type: shortcut.FlagString, Desc: "考勤组主负责人 userId"},
		{Name: "group-vo", Type: shortcut.FlagString, Desc: `完整 groupVO JSON（FIXED 时须含 workDayClassList 和 defaultClassId）`},
	},
	Tips: []string{`dws attendance +create-group --name "研发考勤组" --type FIXED --group-vo '{"defaultClassId":1170996821,"workDayClassList":[0,1170996821,0,0,0,0,0]}'`},
	Execute: func(rt *shortcut.RuntimeContext) error {
		groupType := rt.Str("type")
		groupVO := map[string]any{}
		if raw := rt.Str("group-vo"); raw != "" {
			if err := json.Unmarshal([]byte(raw), &groupVO); err != nil {
				return fmt.Errorf("invalid --group-vo JSON: %w", err)
			}
		}
		groupVO["name"] = rt.Str("name")
		groupVO["type"] = groupType
		if rt.Changed("owner") {
			groupVO["owner"] = rt.Str("owner")
		}
		if groupType == "FIXED" {
			workDayClassList, ok := groupVO["workDayClassList"]
			if !ok || workDayClassList == nil {
				return fmt.Errorf("固定班制(FIXED)时 --group-vo 必须包含 workDayClassList（工作日班次列表，不能为空）")
			}
			if list, ok := workDayClassList.([]any); ok && len(list) == 0 {
				return fmt.Errorf("workDayClassList 不能为空数组，至少需包含一个班次 ID")
			}
			if defaultClassID, ok := groupVO["defaultClassId"]; !ok || defaultClassID == nil {
				return fmt.Errorf("固定班制(FIXED)时 --group-vo 必须包含 defaultClassId（默认班次 ID）")
			}
		}
		return rt.CallMCP("create_group_setting", map[string]any{
			"groupVO": groupVO,
		})
	},
}

// UpdateGroup 更新考勤组配置（update_group_setting）。
var UpdateGroup = shortcut.Shortcut{
	Service:     "attendance",
	Command:     "+update-group",
	Product:     serverWukong,
	Description: "更新考勤组配置（仅修改需要变更的字段）",
	Intent:      "当你要修改已存在考勤组的配置（改名、改类型/负责人、是否允许外勤打卡、更换所选班次等）时使用；输入考勤组 ID 和需要变更的字段，会实际更新该组配置，影响组内成员的打卡规则。改成员用 +update-group-members，建议先用 +get-group 确认现状。",
	Risk:        shortcut.RiskWrite,
	Flags: []shortcut.Flag{
		{Name: "group-id", Type: shortcut.FlagInt, Desc: "考勤组 ID", Required: true},
		{Name: "name", Type: shortcut.FlagString, Desc: "考勤组名称"},
		{Name: "type", Type: shortcut.FlagString, Enum: []string{"FIXED", "TURN", "NONE"}, Desc: "考勤组类型：FIXED / TURN / NONE"},
		{Name: "owner", Type: shortcut.FlagString, Desc: "考勤组主负责人 userId"},
		{Name: "enable-outside-check", Type: shortcut.FlagString, Enum: []string{"true", "false"}, Desc: "是否允许外勤打卡，传 true 或 false"},
		{Name: "class-ids", Type: shortcut.FlagString, Desc: `所选班次 id 列表 JSON 数组，如 '[123,456]'`},
		{Name: "group-vo", Type: shortcut.FlagString, Desc: "完整 groupVO JSON，用于修改复杂子对象"},
	},
	Tips: []string{`dws attendance +update-group --group-id 123456 --name "研发考勤组"`},
	Execute: func(rt *shortcut.RuntimeContext) error {
		groupVO := map[string]any{}
		if raw := rt.Str("group-vo"); raw != "" {
			if err := json.Unmarshal([]byte(raw), &groupVO); err != nil {
				return fmt.Errorf("invalid --group-vo JSON: %w", err)
			}
		}
		if rt.Changed("name") {
			groupVO["name"] = rt.Str("name")
		}
		if rt.Changed("type") {
			groupVO["type"] = rt.Str("type")
		}
		if rt.Changed("owner") {
			groupVO["owner"] = rt.Str("owner")
		}
		if rt.Changed("enable-outside-check") {
			v, err := strconv.ParseBool(rt.Str("enable-outside-check"))
			if err != nil {
				return fmt.Errorf("--enable-outside-check 值必须为 true 或 false")
			}
			groupVO["enableOutsideCheck"] = v
		}
		if rt.Changed("class-ids") {
			var ids []any
			if err := json.Unmarshal([]byte(rt.Str("class-ids")), &ids); err != nil {
				return fmt.Errorf("invalid --class-ids JSON array: %w", err)
			}
			groupVO["classIds"] = ids
		}
		if len(groupVO) == 0 {
			return fmt.Errorf("至少需要指定一个修改项：--name / --type / --owner / --enable-outside-check / --class-ids / --group-vo")
		}
		groupVO["id"] = int64(rt.Int("group-id"))
		return rt.CallMCP("update_group_setting", map[string]any{
			"groupId": int64(rt.Int("group-id")),
			"groupVO": groupVO,
		})
	},
}

// ── summary ─────────────────────────────────────────────────

// GetSummary 查询个人考勤统计摘要（get_user_attendance_summary）。
var GetSummary = shortcut.Shortcut{
	Service:     "attendance",
	Command:     "+get-summary",
	Product:     serverWukong,
	Description: "查询某个人的考勤统计摘要（周/月）",
	Intent:      "当你想快速了解某个人一周或一月的考勤汇总（出勤天数、迟到早退次数、加班、请假时长等统计口径）而不是逐天明细时使用；输入 userId、所在周期内的任意日期和统计类型（week/month），返回该周期的考勤统计摘要。",
	Risk:        shortcut.RiskRead,
	Safety: contract.SafetySpec{
		Effect: "read", Risk: "low",
		Confirmation: "not_required", Idempotency: "idempotent",
	},
	Contract: corecmd.ContractDecl{
		Identity: contract.ToolIdentitySpec{
			ProductID:      "attendance",
			Name:           "shortcut_get_summary",
			CanonicalPath:  "attendance.shortcut_get_summary",
			CLIPath:        "attendance +get-summary",
			PrimaryCLIPath: "attendance +get-summary",
		},
		Description: "查询某个人的考勤统计摘要（周/月）",
		Interface: &contract.InterfaceSpec{
			Mode:         "composite",
			Availability: "available",
			Reason:       "Reviewed built-in shortcut adapter: the executable CLI owns validation, optional multi-step orchestration, output projection, and confirmation; the complete command contract is not represented by one pinned MCP interface_ref.",
		},
		Selection: contract.SelectionSpec{
			AgentSummary: "查询某个人的考勤统计摘要（周/月）",
			UseWhen:      []string{"当你想快速了解某个人一周或一月的考勤汇总（出勤天数、迟到早退次数、加班、请假时长等统计口径）而不是逐天明细时使用；输入 userId、所在周期内的任意日期和统计类型（week/month），返回该周期的考勤统计摘要。"},
			AvoidWhen:    []string{"需要该 Shortcut 未公开的底层参数、原始响应或不同执行语义时，改用对应原子命令"},
			Examples:     []string{"dws attendance +get-summary --user USER_ID --date 2026-03-12 --stats-type week"},
		},
	},
	Flags: []shortcut.Flag{
		{Name: "user", Type: shortcut.FlagString, Desc: "单个钉钉用户 userId；兼容 --users，两种写法不可同时提供", Required: true, Aliases: []string{"users"}, AliasesVisible: true},
		{Name: "date", Type: shortcut.FlagString, Desc: "查询日期 YYYY-MM-DD 或 yyyy-MM-dd HH:mm:ss", Required: true},
		{Name: "stats-type", Type: shortcut.FlagString, Enum: []string{"week", "month"}, Desc: "统计类型：week 周统计 / month 月统计", Required: true},
	},
	Constraints: []shortcut.Constraint{
		{Kind: shortcut.ConstraintCustom, Flags: []string{"user"}, Description: "--user（兼容 --users）只接受一个用户 ID，两种写法不可同时提供"},
	},
	Validate: func(rt *shortcut.RuntimeContext) error {
		if rt.Changed("user") && rt.Changed("users") {
			return fmt.Errorf("--user 与 --users 不可同时提供")
		}
		if strings.Contains(rt.StrFirst("user", "users"), ",") {
			return fmt.Errorf("--user（兼容 --users）只接受一个用户 ID")
		}
		return nil
	},
	Tips: []string{`dws attendance +get-summary --user USER_ID --date 2026-03-12 --stats-type week`},
	Execute: func(rt *shortcut.RuntimeContext) error {
		queryDate, err := flexMillis(rt.Str("date"))
		if err != nil {
			return err
		}
		return attendanceCallObject(rt, serverWukong, "get_user_attendance_summary", map[string]any{
			"userId":    rt.StrFirst("user", "users"),
			"queryDate": queryDate,
			"statsType": rt.Str("stats-type"),
		})
	},
}

// ── rules ───────────────────────────────────────────────────

// GetRules 查询考勤组与考勤规则（query_attendance_group_or_rules）。
// ── self setting ────────────────────────────────────────────

// GetSelfSetting 查询个人规则设置（query_self_setting）。
var GetSelfSetting = shortcut.Shortcut{
	Service:     "attendance",
	Command:     "+get-self-setting",
	Product:     serverWukong,
	Description: "查询个人规则设置（打卡提醒/极速打卡/缺卡提醒等）",
	Intent:      "当你想查看某个用户在指定场景下的个人考勤规则开关配置（如打卡提醒、极速打卡、缺卡提醒、考勤结果通知等是否开启）时使用；输入设置场景 settingScene 和用户 userId，返回该用户对应场景的个人设置。查企业全局设置用 +get-global-setting。",
	Risk:        shortcut.RiskRead,
	Safety: contract.SafetySpec{
		Effect: "read", Risk: "low",
		Confirmation: "not_required", Idempotency: "idempotent",
	},
	Contract: corecmd.ContractDecl{
		Identity: contract.ToolIdentitySpec{
			ProductID:      "attendance",
			Name:           "shortcut_get_self_setting",
			CanonicalPath:  "attendance.shortcut_get_self_setting",
			CLIPath:        "attendance +get-self-setting",
			PrimaryCLIPath: "attendance +get-self-setting",
		},
		Description: "查询个人规则设置（打卡提醒/极速打卡/缺卡提醒等）",
		Interface: &contract.InterfaceSpec{
			Mode:         "composite",
			Availability: "available",
			Reason:       "Reviewed built-in shortcut adapter: the executable CLI owns validation, optional multi-step orchestration, output projection, and confirmation; the complete command contract is not represented by one pinned MCP interface_ref.",
		},
		Selection: contract.SelectionSpec{
			AgentSummary: "查询个人规则设置（打卡提醒/极速打卡/缺卡提醒等）",
			UseWhen:      []string{"当你想查看某个用户在指定场景下的个人考勤规则开关配置（如打卡提醒、极速打卡、缺卡提醒、考勤结果通知等是否开启）时使用；输入设置场景 settingScene 和用户 userId，返回该用户对应场景的个人设置。查企业全局设置用 +get-global-setting。"},
			AvoidWhen:    []string{"需要该 Shortcut 未公开的底层参数、原始响应或不同执行语义时，改用对应原子命令"},
			Examples:     []string{"dws attendance +get-self-setting --setting-scene checkRemind --user USER_ID"},
		},
	},
	Flags: []shortcut.Flag{
		{Name: "setting-scene", Type: shortcut.FlagString, Enum: []string{"checkRemind", "fastCheck", "checkResultNotify", "lackRemind", "personalAttendStatNotify", "bossAttendStatNotify"}, Desc: "查询设置项场景", Required: true},
		{Name: "user", Type: shortcut.FlagString, Desc: "--user 不能为空，表示查询用户 userId", Required: true},
	},
	Constraints: []shortcut.Constraint{{Kind: shortcut.ConstraintCustom, Flags: []string{"user"}, Description: "--user 不能为空"}},
	Validate: func(rt *shortcut.RuntimeContext) error {
		if rt.Str("user") == "" {
			return fmt.Errorf("--user 不能为空")
		}
		return nil
	},
	Tips: []string{`dws attendance +get-self-setting --setting-scene checkRemind --user USER_ID`},
	Execute: func(rt *shortcut.RuntimeContext) error {
		userID := rt.Str("user")
		scene := rt.Str("setting-scene")
		data, err := rt.CallMCPData(serverWukong, "query_self_setting", map[string]any{
			"RuleMcpQuerySelfSettingRequest": map[string]any{
				"settingScene": scene,
				"userId":       userID,
			},
		})
		if err != nil {
			return err
		}
		value, err := responsecheck.RequireSingleObjectResult(data, serverWukong+"/query_self_setting")
		if err != nil {
			return err
		}
		if err := attendanceValidateSelfSetting(value, userID, scene); err != nil {
			return err
		}
		return rt.Output(map[string]any{"value": value})
	},
}

func attendanceValidateSelfSetting(value map[string]any, requestedUser, scene string) error {
	operation := serverWukong + "/query_self_setting"
	requestedUser = strings.TrimSpace(requestedUser)
	if requestedUser == "" {
		return responsecheck.Error(operation, "object_identity_mismatch", "请求 userId 不能为空")
	}
	returnedUser, ok := value["userId"].(string)
	if !ok || returnedUser == "" || returnedUser != requestedUser {
		return responsecheck.Error(operation, "object_identity_mismatch", "响应 userId 与请求用户不一致")
	}
	type sceneContract struct {
		field string
		valid func(any) bool
	}
	contracts := map[string]sceneContract{
		"checkRemind":              {field: "checkRemindSetting", valid: func(v any) bool { _, ok := v.(map[string]any); return ok }},
		"fastCheck":                {field: "fastCheckLateNeedConfirm", valid: func(v any) bool { _, ok := v.(bool); return ok }},
		"checkResultNotify":        {field: "checkResultMsg", valid: attendanceSettingInteger},
		"lackRemind":               {field: "lackRemindUser", valid: attendanceSettingInteger},
		"personalAttendStatNotify": {field: "personDailyReportSwitch", valid: attendanceSettingInteger},
		"bossAttendStatNotify":     {field: "bossMonthReportType", valid: attendanceSettingInteger},
	}
	expected, ok := contracts[scene]
	if !ok {
		return fmt.Errorf("无效的 --setting-scene: %s", scene)
	}
	setting, present := value[expected.field]
	if !present || setting == nil {
		return responsecheck.Error(operation, "setting_scene_mismatch", "响应缺少请求场景对应的非空设置字段")
	}
	if !expected.valid(setting) {
		return responsecheck.Error(operation, "malformed_setting", "响应中请求场景的设置字段类型不正确")
	}
	return nil
}

func attendanceSettingInteger(value any) bool {
	number, ok := value.(float64)
	return ok && !math.IsNaN(number) && !math.IsInf(number, 0) && math.Trunc(number) == number
}

// ── global setting ──────────────────────────────────────────

// GetGlobalSetting 查询全局规则设置（query_global_setting，仅管理员）。
var GetGlobalSetting = shortcut.Shortcut{
	Service:     "attendance",
	Command:     "+get-global-setting",
	Product:     serverWukong,
	Description: "查询全局规则设置（仅管理员）",
	Intent:      "当管理员想查看企业层面某场景的全局考勤规则设置（如全公司的打卡提醒、极速打卡、缺卡提醒等默认配置）时使用；输入设置场景 settingScene 和范围确认，返回企业全局设置。仅管理员可用；查某个人的设置用 +get-self-setting。",
	Risk:        shortcut.RiskRead,
	Flags: []shortcut.Flag{
		{Name: "setting-scene", Type: shortcut.FlagString, Enum: []string{"checkRemind", "fastCheck", "checkResultNotify", "lackRemind", "personalAttendStatNotify", "bossAttendStatNotify"}, Desc: "查询设置项场景", Required: true},
		{Name: "scope", Type: shortcut.FlagString, Enum: []string{"企业", "全公司", "所有人"}, Desc: "全局范围确认：企业/全公司/所有人", Required: true},
	},
	Tips: []string{`dws attendance +get-global-setting --scope 企业 --setting-scene checkRemind`},
	Execute: func(rt *shortcut.RuntimeContext) error {
		return rt.CallMCP("query_global_setting", map[string]any{
			"RuleMcpQueryGlobalSettingRequest": map[string]any{
				"settingScene": rt.Str("setting-scene"),
			},
		})
	},
}

// ── report ──────────────────────────────────────────────────

// ListReportColumns 获取企业考勤字段列表（get_report_columns）。
var ListReportColumns = shortcut.Shortcut{
	Service:     "attendance",
	Command:     "+list-report-columns",
	Product:     serverWukong,
	Description: "获取企业考勤报表字段列表（仅管理员）",
	Intent:      "当你准备查考勤报表数据、需要先知道企业有哪些可查字段及其字段 ID（如出勤天数、迟到次数、加班时长等列）时使用；无需参数，返回全部报表字段列表，拿到 columnId 后再配合 +query-report-data 查具体数值。仅管理员可用。",
	Risk:        shortcut.RiskRead,
	Tips:        []string{`dws attendance +list-report-columns`},
	Execute: func(rt *shortcut.RuntimeContext) error {
		return rt.CallMCP("get_report_columns", map[string]any{})
	},
}

// QueryReportData 根据字段查询考勤数据（get_report_columns_value）。
var QueryReportData = shortcut.Shortcut{
	Service:     "attendance",
	Command:     "+query-report-data",
	Product:     serverWukong,
	Description: "根据字段查询考勤报表数据（仅管理员）",
	Intent:      "当你要按指定考勤字段导出/查询一批员工在某时间段的报表数值（如各人的出勤天数、迟到次数、加班时长）时使用，常用于做考勤汇总或核算；输入 userId 列表（最多 20 人）、字段 ID 列表（来自 +list-report-columns）和不超过 32 天的时间区间，返回对应字段的数据。仅管理员可用。",
	Risk:        shortcut.RiskRead,
	Safety: contract.SafetySpec{
		Effect: "read", Risk: "low",
		Confirmation: "not_required", Idempotency: "idempotent",
	},
	Contract: corecmd.ContractDecl{
		Identity: contract.ToolIdentitySpec{
			ProductID:      "attendance",
			Name:           "shortcut_query_report_data",
			CanonicalPath:  "attendance.shortcut_query_report_data",
			CLIPath:        "attendance +query-report-data",
			PrimaryCLIPath: "attendance +query-report-data",
		},
		Description: "根据字段查询考勤报表数据（仅管理员）",
		Interface: &contract.InterfaceSpec{
			Mode:         contract.InterfaceModeComposite,
			Availability: contract.InterfaceAvailable,
			Reason:       attendanceCompatibilityInterfaceReason,
		},
		Selection: contract.SelectionSpec{
			AgentSummary: "根据字段查询考勤报表数据（仅管理员）",
			UseWhen:      []string{"当你要按指定考勤字段导出/查询一批员工在某时间段的报表数值（如各人的出勤天数、迟到次数、加班时长）时使用，常用于做考勤汇总或核算；输入 userId 列表（最多 20 人）、字段 ID 列表（来自 +list-report-columns）和不超过 32 天的时间区间，返回对应字段的数据。仅管理员可用。"},
			AvoidWhen:    []string{"需要该 Shortcut 未公开的底层参数、原始响应或不同执行语义时，改用对应原子命令"},
			Examples:     []string{"dws attendance +query-report-data --users userId1,userId2 --columns 1001,1002 --start \"2026-03-01 00:00:00\" --end \"2026-03-31 23:59:59\""},
		},
	},
	Flags: []shortcut.Flag{
		{Name: "users", Type: shortcut.FlagStringSlice, Desc: "省略时查询当前登录用户本人；显式指定时，目标用户 userId 列表，逗号分隔，最多 20 人"},
		{Name: "columns", Type: shortcut.FlagStringSlice, Desc: "字段 ID 列表，逗号分隔（可用 +list-report-columns 获取）", Required: true},
		{Name: "start", Type: shortcut.FlagString, Desc: "开始时间 yyyy-MM-dd HH:mm:ss", Required: true},
		{Name: "end", Type: shortcut.FlagString, Desc: "结束时间 yyyy-MM-dd HH:mm:ss，跨度不超过 32 天", Required: true},
	},
	Tips: []string{`dws attendance +query-report-data --users userId1,userId2 --columns 1001,1002 --start "2026-03-01 00:00:00" --end "2026-03-31 23:59:59"`},
	Execute: func(rt *shortcut.RuntimeContext) error {
		users, err := attendanceReadUsers(rt)
		if err != nil {
			return err
		}
		startStr := rt.Str("start")
		endStr := rt.Str("end")
		if _, err := time.ParseInLocation("2006-01-02 15:04:05", startStr, time.Local); err != nil {
			return fmt.Errorf("--start 格式错误，应为 yyyy-MM-dd HH:mm:ss: %w", err)
		}
		if _, err := time.ParseInLocation("2006-01-02 15:04:05", endStr, time.Local); err != nil {
			return fmt.Errorf("--end 格式错误，应为 yyyy-MM-dd HH:mm:ss: %w", err)
		}
		var columnIds []int64
		for _, c := range rt.StrSlice("columns") {
			c = strings.TrimSpace(c)
			if c == "" {
				continue
			}
			id, err := strconv.ParseInt(c, 10, 64)
			if err != nil {
				return fmt.Errorf("无效的字段 ID %q，必须为数字: %w", c, err)
			}
			columnIds = append(columnIds, id)
		}
		return attendanceCallValue(rt, serverWukong, "get_report_columns_value", map[string]any{
			"McpQueryParam": map[string]any{
				"targetUserIds": users,
				"columnIds":     columnIds,
				"fromDate":      startStr,
				"toDate":        endStr,
			},
		})
	},
}

// QueryReportLeave 查询用户假期数据（get_leave_time_by_leave_names）。
var QueryReportLeave = shortcut.Shortcut{
	Service:     "attendance",
	Command:     "+query-report-leave",
	Product:     serverWukong,
	Description: "查询用户假期数据（仅管理员）",
	Intent:      "当你要统计一批员工在某时间段内按假期类型的休假时长（如各人休了多少年假、病假）时使用，常用于假期核算或报表；输入 userId 列表（最多 20 人）、可选的假期名称列表（不填查全部）和不超过 32 天的时间区间，返回各假期类型的时长数据。仅管理员可用。",
	Risk:        shortcut.RiskRead,
	Flags: []shortcut.Flag{
		{Name: "users", Type: shortcut.FlagStringSlice, Desc: "省略时查询当前登录用户本人；显式指定时，目标用户 userId 列表，逗号分隔，最多 20 人"},
		{Name: "leave-names", Type: shortcut.FlagStringSlice, Desc: "假期类型名称列表，逗号分隔，不填则查询所有假期类型"},
		{Name: "start", Type: shortcut.FlagString, Desc: "开始时间 yyyy-MM-dd HH:mm:ss", Required: true},
		{Name: "end", Type: shortcut.FlagString, Desc: "结束时间 yyyy-MM-dd HH:mm:ss，跨度不超过 32 天", Required: true},
	},
	Tips: []string{`dws attendance +query-report-leave --users userId1 --leave-names 年假,病假 --start "2026-03-01 00:00:00" --end "2026-03-31 23:59:59"`},
	Execute: func(rt *shortcut.RuntimeContext) error {
		users, err := attendanceReadUsers(rt)
		if err != nil {
			return err
		}
		startStr := rt.Str("start")
		endStr := rt.Str("end")
		if _, err := time.ParseInLocation("2006-01-02 15:04:05", startStr, time.Local); err != nil {
			return fmt.Errorf("--start 格式错误，应为 yyyy-MM-dd HH:mm:ss: %w", err)
		}
		if _, err := time.ParseInLocation("2006-01-02 15:04:05", endStr, time.Local); err != nil {
			return fmt.Errorf("--end 格式错误，应为 yyyy-MM-dd HH:mm:ss: %w", err)
		}
		return rt.CallMCP("get_leave_time_by_leave_names", map[string]any{
			"McpLeaveQueryParam": map[string]any{
				"targetUserIds": users,
				"leaveNames":    rt.StrSlice("leave-names"),
				"fromDate":      startStr,
				"toDate":        endStr,
			},
		})
	},
}

// ── vacation ────────────────────────────────────────────────

// ListLeaveTypes 查询当前用户假期规则列表（get_leave_types）。
var ListLeaveTypes = shortcut.Shortcut{
	Service:     "attendance",
	Command:     "+list-leave-types",
	Product:     serverWukong,
	Description: "查询当前用户可用的假期规则列表",
	Intent:      "当你想知道企业有哪些假期类型（年假、事假、病假等）及其对应的假期编码 code、单位、是否带薪时使用，通常是查余额或改假期规则前先拿到 leaveCode；无需参数，返回当前用户可用的假期规则列表。",
	Risk:        shortcut.RiskRead,
	Safety: contract.SafetySpec{
		Effect: "read", Risk: "low",
		Confirmation: "not_required", Idempotency: "idempotent",
	},
	Contract: corecmd.ContractDecl{
		Identity: contract.ToolIdentitySpec{
			ProductID:      "attendance",
			Name:           "shortcut_list_leave_types",
			CanonicalPath:  "attendance.shortcut_list_leave_types",
			CLIPath:        "attendance +list-leave-types",
			PrimaryCLIPath: "attendance +list-leave-types",
		},
		Description: "查询当前用户可用的假期规则列表",
		Interface: &contract.InterfaceSpec{
			Mode:         "composite",
			Availability: "available",
			Reason:       "Reviewed built-in shortcut adapter: the executable CLI owns validation, optional multi-step orchestration, output projection, and confirmation; the complete command contract is not represented by one pinned MCP interface_ref.",
		},
		Selection: contract.SelectionSpec{
			AgentSummary: "查询当前用户可用的假期规则列表",
			UseWhen:      []string{"当你想知道企业有哪些假期类型（年假、事假、病假等）及其对应的假期编码 code、单位、是否带薪时使用，通常是查余额或改假期规则前先拿到 leaveCode；无需参数，返回当前用户可用的假期规则列表。"},
			AvoidWhen:    []string{"需要该 Shortcut 未公开的底层参数、原始响应或不同执行语义时，改用对应原子命令"},
			Examples:     []string{"dws attendance +list-leave-types"},
		},
	},
	Tips: []string{`dws attendance +list-leave-types`},
	Execute: func(rt *shortcut.RuntimeContext) error {
		return attendanceCallCollection(rt, serverWukong, "get_leave_types", map[string]any{
			"McpLeaveTypeRequest": map[string]any{},
		}, "leaveTypes", true, nil, func(items []map[string]any) error {
			return attendanceValidateExpectedStrings(items, serverWukong+"/get_leave_types", "leaveCode", "")
		}, "result")
	},
}

// GetLeaveBalance 查询指定员工假期余额（get_leave_balance_quota）。
var GetLeaveBalance = shortcut.Shortcut{
	Service:     "attendance",
	Command:     "+get-leave-balance",
	Product:     serverWukong,
	Description: "查询指定员工的假期余额",
	Intent:      "当你想知道某些员工当前还剩多少假（如还有几天年假可用）时使用；输入 userId 列表，可选传假期规则 code 只查某类假（不传则返回所有假期类型的余额），返回各员工的假期剩余额度。假期 code 可用 +list-leave-types 获取。",
	Risk:        shortcut.RiskRead,
	Flags: []shortcut.Flag{
		{Name: "users", Type: shortcut.FlagStringSlice, Desc: "省略时查询当前登录用户本人；显式指定时，目标员工 userId 列表，逗号分隔"},
		{Name: "leave-code", Type: shortcut.FlagString, Desc: "假期规则 code（不传则查询所有假期）"},
	},
	Tips: []string{`dws attendance +get-leave-balance --users userId1,userId2 --leave-code a1b2c3d4-e5f6-7890-abcd-ef1234567890`},
	Execute: func(rt *shortcut.RuntimeContext) error {
		users, err := attendanceReadUsers(rt)
		if err != nil {
			return err
		}
		req := map[string]any{
			"targetUserIds": users,
		}
		if v := rt.Str("leave-code"); v != "" {
			req["leaveCode"] = v
		}
		return rt.CallMCP("get_leave_balance_quota", map[string]any{
			"McpLeaveBalanceRequest": req,
		})
	},
}

// GetLeaveRecords 查询指定员工假期余额变更记录（get_leave_balance_records_v2）。
var GetLeaveRecords = shortcut.Shortcut{
	Service:     "attendance",
	Command:     "+get-leave-records",
	Product:     serverWukong,
	Description: "查询指定员工的假期余额变更记录",
	Intent:      "当你想追溯某个员工假期额度的变动流水（何时发放、扣减、因请假消耗多少）以核对余额来龙去脉时使用；输入单个 userId、日期区间，可选假期 code（不传查所有假期），返回该员工在该时间段的余额变更记录。只想看当前余额用 +get-leave-balance。",
	Risk:        shortcut.RiskRead,
	Safety: contract.SafetySpec{
		Effect: "read", Risk: "low",
		Confirmation: "not_required", Idempotency: "idempotent",
	},
	Contract: corecmd.ContractDecl{
		Identity: contract.ToolIdentitySpec{
			ProductID:      "attendance",
			Name:           "shortcut_get_leave_records",
			CanonicalPath:  "attendance.shortcut_get_leave_records",
			CLIPath:        "attendance +get-leave-records",
			PrimaryCLIPath: "attendance +get-leave-records",
		},
		Description: "查询指定员工的假期余额变更记录",
		Interface: &contract.InterfaceSpec{
			Mode:         "composite",
			Availability: "available",
			Reason:       "Reviewed built-in shortcut adapter: the executable CLI owns validation, optional multi-step orchestration, output projection, and confirmation; the complete command contract is not represented by one pinned MCP interface_ref.",
		},
		Selection: contract.SelectionSpec{
			AgentSummary: "查询指定员工的假期余额变更记录",
			UseWhen:      []string{"当你想追溯某个员工假期额度的变动流水（何时发放、扣减、因请假消耗多少）以核对余额来龙去脉时使用；输入单个 userId、日期区间，可选假期 code（不传查所有假期），返回该员工在该时间段的余额变更记录。只想看当前余额用 +get-leave-balance。"},
			AvoidWhen:    []string{"需要该 Shortcut 未公开的底层参数、原始响应或不同执行语义时，改用对应原子命令"},
			Examples:     []string{"dws attendance +get-leave-records --user USER_ID --leave-code a1b2c3d4-e5f6-7890-abcd-ef1234567890 --start 2026-04-01 --end 2026-04-22"},
		},
	},
	Flags: []shortcut.Flag{
		{Name: "user", Type: shortcut.FlagString, Desc: "目标员工 userId", Required: true},
		{Name: "leave-code", Type: shortcut.FlagString, Desc: "假期规则 code（不传则查询所有假期）"},
		{Name: "start", Type: shortcut.FlagString, Desc: "查询开始日期 YYYY-MM-DD", Required: true},
		{Name: "end", Type: shortcut.FlagString, Desc: "查询结束日期 YYYY-MM-DD", Required: true},
	},
	Constraints: []shortcut.Constraint{
		{Kind: shortcut.ConstraintCustom, Flags: []string{"user"}, Description: "--user 去空白后必须非空"},
		{Kind: shortcut.ConstraintCustom, Flags: []string{"start", "end"}, Description: "--start/--end 必须是 YYYY-MM-DD 且 end 不早于 start"},
	},
	Validate: func(rt *shortcut.RuntimeContext) error {
		if rt.Str("user") == "" {
			return fmt.Errorf("--user 不能为空")
		}
		start, err := dayMillis(rt.Str("start"))
		if err != nil {
			return err
		}
		end, err := dayMillis(rt.Str("end"))
		if err != nil {
			return err
		}
		if end < start {
			return fmt.Errorf("--end 不能早于 --start")
		}
		return nil
	},
	Tips: []string{`dws attendance +get-leave-records --user USER_ID --leave-code a1b2c3d4-e5f6-7890-abcd-ef1234567890 --start 2026-04-01 --end 2026-04-22`},
	Execute: func(rt *shortcut.RuntimeContext) error {
		start, err := dayMillis(rt.Str("start"))
		if err != nil {
			return err
		}
		end, err := dayMillis(rt.Str("end"))
		if err != nil {
			return err
		}
		req := map[string]any{
			"targetUserId":   rt.Str("user"),
			"startTimeStamp": start,
			"endTimeStamp":   end,
		}
		if v := rt.Str("leave-code"); v != "" {
			req["leaveCode"] = v
		}
		return attendanceCallCollection(rt, serverWukong, "get_leave_balance_records_v2", map[string]any{
			"McpLeaveRecordRequest": req,
		}, "records", true, nil, nil, "result")
	},
}

// UpdateLeaveType 更新假期规则（save_leave_type）。
var UpdateLeaveType = shortcut.Shortcut{
	Service:     "attendance",
	Command:     "+update-leave-type",
	Product:     serverWukong,
	Description: "更新已有假期规则（仅传要修改的字段）",
	Intent:      "当管理员要修改某类假期的规则设置（改名称、假期单位、是否带薪、一天折算小时数、新员工可请假时机、适用范围等）时使用；输入假期编码 leaveCode 和需要变更的字段，会实际更新该假期规则，影响全体适用员工的请假规则。",
	Risk:        shortcut.RiskWrite,
	Flags: []shortcut.Flag{
		{Name: "leave-code", Type: shortcut.FlagString, Desc: "假期编码", Required: true},
		{Name: "name", Type: shortcut.FlagString, Desc: "假期名称"},
		{Name: "unit", Type: shortcut.FlagString, Enum: []string{"day", "halfDay", "hour"}, Desc: "假期单位：day/halfDay/hour"},
		{Name: "paid", Type: shortcut.FlagBool, Desc: "是否带薪假期"},
		{Name: "per-hours", Type: shortcut.FlagInt, Desc: "一天折算小时数"},
		{Name: "when-can-leave", Type: shortcut.FlagString, Enum: []string{"entry", "formal"}, Desc: "新员工请假规则：entry/formal"},
		{Name: "visibility-rules", Type: shortcut.FlagString, Desc: `适用范围规则 JSON 数组，如 [{"type":"dept","visible":["1","2"]}]；全公司可见传 [{"type":"dept","visible":["-1"]}]`},
	},
	Tips: []string{`dws attendance +update-leave-type --leave-code a1b2c3d4-e5f6-7890-abcd-ef1234567890 --name "事假（修改版）"`},
	Execute: func(rt *shortcut.RuntimeContext) error {
		req := map[string]any{
			"leaveCode": rt.Str("leave-code"),
		}
		changed := 0
		if rt.Changed("name") {
			req["leaveName"] = rt.Str("name")
			changed++
		}
		if rt.Changed("unit") {
			req["leaveUnit"] = rt.Str("unit")
			changed++
		}
		if rt.Changed("paid") {
			req["paidLeave"] = rt.Bool("paid")
			changed++
		}
		if rt.Changed("per-hours") {
			if v := rt.Int("per-hours"); v > 0 {
				req["perHoursInDay"] = v
			}
			changed++
		}
		if rt.Changed("when-can-leave") {
			if v := rt.Str("when-can-leave"); v != "" {
				req["whenCanLeave"] = v
			}
			changed++
		}
		if rt.Changed("visibility-rules") {
			raw := strings.TrimSpace(rt.Str("visibility-rules"))
			if raw != "" {
				var rules []map[string]any
				if err := json.Unmarshal([]byte(raw), &rules); err != nil {
					return fmt.Errorf("invalid --visibility-rules JSON: %w", err)
				}
				if len(rules) == 0 {
					return fmt.Errorf("--visibility-rules 不能是空数组，如需改为全公司可见请显式传 [{\"type\":\"dept\",\"visible\":[\"-1\"]}]")
				}
				req["visibilityRules"] = rules
			}
			changed++
		}
		if changed == 0 {
			return fmt.Errorf("至少需要指定一个更新字段：--name / --unit / --paid / --per-hours / --when-can-leave / --visibility-rules")
		}
		return rt.CallMCP("save_leave_type", map[string]any{
			"McpSaveLeaveTypeRequest": req,
		})
	},
}

// SaveLeaveBalance 设置员工假期余额（update_leave_balance）。
var SaveLeaveBalance = shortcut.Shortcut{
	Service:     "attendance",
	Command:     "+save-leave-balance",
	Product:     serverWukong,
	Description: "设置员工假期余额（SET 覆盖，非累加）",
	Intent:      "当管理员要给某员工发放或调整某类假期的余额（如年度发放年假、手工修正额度）时使用；输入员工 userId、假期编码、目标数量和变更原因，可选有效期。注意这是 SET 覆盖写入（把余额直接设为该数量而非在原基础上累加），会实际改变员工可用假期，操作前务必确认数量。",
	Risk:        shortcut.RiskWrite,
	Flags: []shortcut.Flag{
		{Name: "target", Type: shortcut.FlagString, Desc: "目标员工工号 userId", Required: true},
		{Name: "leave-code", Type: shortcut.FlagString, Desc: "假期编码", Required: true},
		{Name: "num", Type: shortcut.FlagString, Desc: "余额数量（如 8 天传 8，7.5 天传 7.5）", Required: true},
		{Name: "reason", Type: shortcut.FlagString, Desc: "变更原因，最长 100 字符", Required: true},
		{Name: "start", Type: shortcut.FlagString, Desc: "有效期开始日期 YYYY-MM-DD"},
		{Name: "end", Type: shortcut.FlagString, Desc: "有效期结束日期 YYYY-MM-DD"},
	},
	Tips: []string{`dws attendance +save-leave-balance --target user001 --leave-code a1b2c3d4-e5f6-7890-abcd-ef1234567890 --num 8 --reason "年度发放"`},
	Execute: func(rt *shortcut.RuntimeContext) error {
		numFloat, err := strconv.ParseFloat(rt.Str("num"), 64)
		if err != nil {
			return fmt.Errorf("--num 格式错误: %w（应为数字，如 8 或 7.5）", err)
		}
		req := map[string]any{
			"targetUserId": rt.Str("target"),
			"leaveCode":    rt.Str("leave-code"),
			"quotaNum":     strconv.Itoa(int(numFloat * 100)),
			"reason":       rt.Str("reason"),
		}
		if v := rt.Str("start"); v != "" {
			ts, err := dateToMillis(v, false)
			if err != nil {
				return err
			}
			req["startTime"] = ts
		}
		if v := rt.Str("end"); v != "" {
			ts, err := dateToMillis(v, true)
			if err != nil {
				return err
			}
			req["endTime"] = ts
		}
		return rt.CallMCP("update_leave_balance", map[string]any{
			"McpUpdateLeaveBalanceRequest": req,
		})
	},
}

// ── checkin ─────────────────────────────────────────────────

// GetCheckinRecord 查询指定员工的签到记录（get_checkin_record）。
var GetCheckinRecord = shortcut.Shortcut{
	Service:     "attendance",
	Command:     "+get-checkin-record",
	Product:     serverWukong,
	Description: "查询指定员工一段时间内的签到记录",
	Intent:      "当你要查看员工的外勤/移动办公签到记录（signin/checkin，区别于考勤打卡）时使用，例如核实业务员的拜访签到轨迹；需提供操作者企业 ID 与员工 ID、目标员工 ID 列表（最多 100 人）以及不超过 7 天的时间区间，返回这些人的签到明细。",
	Risk:        shortcut.RiskRead,
	Safety: contract.SafetySpec{
		Effect: "read", Risk: "low",
		Confirmation: "not_required", Idempotency: "idempotent",
	},
	Contract: corecmd.ContractDecl{
		Identity: contract.ToolIdentitySpec{
			ProductID:      "attendance",
			Name:           "shortcut_get_checkin_record",
			CanonicalPath:  "attendance.shortcut_get_checkin_record",
			CLIPath:        "attendance +get-checkin-record",
			PrimaryCLIPath: "attendance +get-checkin-record",
		},
		Description: "查询指定员工一段时间内的签到记录",
		Interface: &contract.InterfaceSpec{
			Mode:         "composite",
			Availability: "available",
			Reason:       "Reviewed built-in shortcut adapter: the executable CLI owns validation, optional multi-step orchestration, output projection, and confirmation; the complete command contract is not represented by one pinned MCP interface_ref.",
		},
		Selection: contract.SelectionSpec{
			AgentSummary: "查询指定员工一段时间内的签到记录",
			UseWhen:      []string{"当你要查看员工的外勤/移动办公签到记录（signin/checkin，区别于考勤打卡）时使用，例如核实业务员的拜访签到轨迹；需提供操作者企业 ID 与员工 ID、目标员工 ID 列表（最多 100 人）以及不超过 7 天的时间区间，返回这些人的签到明细。"},
			AvoidWhen:    []string{"需要该 Shortcut 未公开的底层参数、原始响应或不同执行语义时，改用对应原子命令"},
			Examples:     []string{"dws attendance +get-checkin-record --operator-corp-id dingXXX --operator-staff-id op001 --staff-ids user001,user002 --start \"2026-04-01 00:00:00\" --end \"2026-04-07 00:00:00\""},
		},
	},
	Flags: []shortcut.Flag{
		{Name: "operator-corp-id", Type: shortcut.FlagString, Desc: "当前 profile 的企业 ID（auth status 的 corp_id）", Required: true},
		{Name: "operator-staff-id", Type: shortcut.FlagString, Desc: "当前 profile 的操作者员工 ID（auth status 的 user_id）", Required: true},
		{Name: "staff-ids", Type: shortcut.FlagStringSlice, Desc: "目标员工 ID 列表，逗号分隔，最多 100 人", Required: true},
		{Name: "start", Type: shortcut.FlagString, Desc: "开始时间：" + helpers.AttendanceCheckinStartFormat, Required: true},
		{Name: "end", Type: shortcut.FlagString, Desc: "结束时间：" + helpers.AttendanceCheckinEndFormat + "，跨度最多 7 天", Required: true},
	},
	Constraints: []shortcut.Constraint{
		{Kind: shortcut.ConstraintCustom, Flags: []string{"staff-ids"}, Description: "--staff-ids 去空白后必须为 1..100 个且不能重复"},
		{Kind: shortcut.ConstraintCustom, Flags: []string{"start", "end"}, Description: "--start：" + helpers.AttendanceCheckinStartFormat + "；--end：" + helpers.AttendanceCheckinEndFormat + "；结束不早于开始，跨度最多 7 天"},
	},
	Validate: func(rt *shortcut.RuntimeContext) error {
		if err := attendanceValidateUserIDs(rt.StrSlice("staff-ids"), 100); err != nil {
			return err
		}
		if rt.Str("operator-corp-id") == "" || rt.Str("operator-staff-id") == "" {
			return fmt.Errorf("--operator-corp-id 与 --operator-staff-id 不能为空")
		}
		start, _, err := helpers.ParseAttendanceCheckinBound(rt.Str("start"), false)
		if err != nil {
			return fmt.Errorf("--start: %w", err)
		}
		end, _, err := helpers.ParseAttendanceCheckinBound(rt.Str("end"), true)
		if err != nil {
			return fmt.Errorf("--end: %w", err)
		}
		if end.Before(start) {
			return fmt.Errorf("--end 不能早于 --start")
		}
		if end.Sub(start) > 7*24*time.Hour {
			return fmt.Errorf("--start 到 --end 的跨度不能超过 7 天")
		}
		return nil
	},
	Tips: []string{`dws attendance +get-checkin-record --operator-corp-id dingXXX --operator-staff-id op001 --staff-ids user001,user002 --start "2026-04-01 00:00:00" --end "2026-04-07 00:00:00"`},
	Execute: func(rt *shortcut.RuntimeContext) error {
		startT, startStr, err := helpers.ParseAttendanceCheckinBound(rt.Str("start"), false)
		if err != nil {
			return fmt.Errorf("--start: %w", err)
		}
		endT, endStr, err := helpers.ParseAttendanceCheckinBound(rt.Str("end"), true)
		if err != nil {
			return fmt.Errorf("--end: %w", err)
		}
		if endT.Before(startT) {
			return fmt.Errorf("--end 不能早于 --start")
		}
		return attendanceCallCollection(rt, serverWukong, "get_checkin_record", map[string]any{
			"QueryMcpUserRecordRequest": map[string]any{
				"operatorCorpId":  rt.Str("operator-corp-id"),
				"operatorStaffId": rt.Str("operator-staff-id"),
				"staffIds":        rt.StrSlice("staff-ids"),
				"startTime":       startStr,
				"endTime":         endStr,
			},
		}, "records", true, nil, nil, "result.list")
	},
}

// ── boss check ──────────────────────────────────────────────

// BossCheck BOSS 改签打卡记录（boss_check）。
var BossCheck = shortcut.Shortcut{
	Service:     "attendance",
	Command:     "+boss-check",
	Product:     serverWukong,
	Description: "BOSS 改签打卡记录（管理员修改打卡时间/结果）",
	Intent:      "当管理员/主管要手工修正某次打卡（改打卡时间、把结果改成正常或指定迟到/早退/缺卡等）时使用，例如员工漏打卡或异常需纠正；需提供排班 planId 或打卡结果 resultId（二选一，可由 +get-schedule 获取），并指定新时间/结果/缺勤分钟/备注。会实际改写该员工的考勤结果，属敏感操作。",
	Risk:        shortcut.RiskWrite,
	Flags: []shortcut.Flag{
		{Name: "plan-id", Type: shortcut.FlagString, Desc: "排班 ID（与 --result-id 二选一，可由 +get-schedule 获取 id）"},
		{Name: "result-id", Type: shortcut.FlagString, Desc: "打卡结果 ID（与 --plan-id 二选一，优先使用）"},
		{Name: "time", Type: shortcut.FlagString, Desc: "新打卡时间 yyyy-MM-dd HH:mm"},
		{Name: "result", Type: shortcut.FlagString, Enum: []string{"Normal", "TimesResultA", "TimesResultB", "TimesResultC", "TimesResultD", "TimesResultE", "TimesResultF"}, Desc: "打卡结果：Normal/迟到 A/早退 B/缺卡 C/迟到+早退 D/缺卡+早退 E/迟到+缺卡 F"},
		{Name: "absent-min", Type: shortcut.FlagInt, Desc: "缺勤时长（分钟），异常结果时传值"},
		{Name: "remark", Type: shortcut.FlagString, Desc: "备注，最长 500 字符"},
	},
	Constraints: []shortcut.Constraint{
		{Kind: shortcut.ConstraintAtLeastOne, Flags: []string{"plan-id", "result-id"}},
	},
	Tips: []string{`dws attendance +boss-check --plan-id 123456 --time "2026-04-21 08:30"`},
	Execute: func(rt *shortcut.RuntimeContext) error {
		req := map[string]any{}
		if resultID := rt.Str("result-id"); resultID != "" {
			req["resultId"] = resultID
		} else if planID := rt.Str("plan-id"); planID != "" {
			req["planId"] = planID
		}
		if rt.Changed("time") {
			req["bossCheckTime"] = rt.Str("time")
		}
		if rt.Changed("result") {
			req["result"] = rt.Str("result")
		}
		if rt.Changed("absent-min") {
			req["absentMin"] = rt.Int("absent-min")
		}
		if rt.Changed("remark") {
			req["remark"] = rt.Str("remark")
		}
		return rt.CallMCP("boss_check", map[string]any{
			"BossCheckMcpRequest": req,
		})
	},
}

func init() {
	collabpaging.Enable(&CheckResult)
	hardenPublicAttendanceContracts()
	shortcut.Register(
		CheckResult,
		CheckRecord,
		ListApprove,
		GetApproveTemplate,
		CalculateApproveDuration,
		CheckCompanionSchedules,
		GetComplexOvertimeSetting,
		GetSchedule,
		ImportSchedule,
		SearchClass,
		GetClass,
		CreateClass,
		UpdateClass,
		GetAdjustmentRule,
		SearchAdjustmentRule,
		GetOvertimeRule,
		SearchOvertimeRule,
		SearchGroup,
		GetGroup,
		GetGroupFiltered,
		UpdateGroupMembers,
		CreateGroup,
		UpdateGroup,
		GetSummary,
		GetSelfSetting,
		GetGlobalSetting,
		ListReportColumns,
		QueryReportData,
		QueryReportLeave,
		ListLeaveTypes,
		GetLeaveBalance,
		GetLeaveRecords,
		UpdateLeaveType,
		SaveLeaveBalance,
		GetCheckinRecord,
		BossCheck,
	)
}
