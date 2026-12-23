// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0

package calendarcompat

import (
	"fmt"
	"strings"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/shortcut/responsecheck"
)

const BusyStatusOperation = "calendar/query_busy_status"

// BusyResponseSlots reads the explicit result array used for suggestion
// preflight and the smart calendar shortcuts.
func BusyResponseSlots(data map[string]any, users []string) ([]map[string]any, error) {
	result, err := responsecheck.RequireResult(data, BusyStatusOperation)
	if err != nil {
		return nil, err
	}
	entries, ok := result.([]any)
	if !ok {
		return nil, responsecheck.Error(BusyStatusOperation, "malformed_result", "响应 result 不是显式忙闲数组")
	}
	return BusySlots(entries, users)
}

// BusySlots requires a readable row with the exact ID of each requested user
// before an empty list of busy slots can mean "free".
func BusySlots(entries []any, users []string) ([]map[string]any, error) {
	read := make(map[string]bool, len(users))
	denied := make(map[string]bool)
	for _, userID := range users {
		read[userID] = false
	}
	slots := make([]map[string]any, 0)
	for index, value := range entries {
		row, ok := value.(map[string]any)
		if !ok || len(row) == 0 {
			return nil, responsecheck.Error(BusyStatusOperation, "malformed_result_item", fmt.Sprintf("result[%d] 不是非空对象", index))
		}
		if id, _ := row["userId"].(string); id != "" {
			if _, requested := read[id]; requested {
				if !emptyBusyValue(row["error"]) {
					denied[id] = true
					continue
				}
				read[id] = true
			}
		}
		var err error
		slots, err = appendBusySlots(slots, row, index, len(users) > 0)
		if err != nil {
			return nil, err
		}
	}
	var unread []string
	for _, userID := range users {
		if !read[userID] || denied[userID] {
			unread = append(unread, userID)
		}
	}
	if len(unread) > 0 {
		return nil, responsecheck.Error(BusyStatusOperation, "busy_status_unread", fmt.Sprintf(
			"没有读到这些用户的忙闲：%s（userId 不存在或无权查看），无法确认空闲", strings.Join(unread, "、")))
	}
	return slots, nil
}

func appendBusySlots(slots []map[string]any, row map[string]any, index int, verifyUsers bool) ([]map[string]any, error) {
	rawItems, present := row["scheduleItems"]
	if !present {
		return nil, responsecheck.Error(BusyStatusOperation, "missing_schedule_items", fmt.Sprintf("result[%d] 缺少 scheduleItems", index))
	}
	items, ok := rawItems.([]any)
	if !ok {
		return nil, responsecheck.Error(BusyStatusOperation, "malformed_schedule_items", fmt.Sprintf("result[%d].scheduleItems 不是数组", index))
	}
	for itemIndex, value := range items {
		item, ok := value.(map[string]any)
		if !ok || len(item) == 0 {
			return nil, responsecheck.Error(BusyStatusOperation, "malformed_schedule_item", fmt.Sprintf("scheduleItems[%d] 不是非空对象", itemIndex))
		}
		rawStart, hasStart := item["start"]
		rawEnd, hasEnd := item["end"]
		start, end := busyBoundary(rawStart), busyBoundary(rawEnd)
		// An all-null slot is evidence of an empty schedule only when the
		// requested users are checked against readable rows.
		if status, present := item["status"]; verifyUsers && present && status == nil && hasStart && hasEnd && start == nil && end == nil {
			continue
		}
		if emptyBusyValue(start) || emptyBusyValue(end) {
			return nil, responsecheck.Error(BusyStatusOperation, "malformed_schedule_time", fmt.Sprintf("scheduleItems[%d] 缺少开始或结束时间", itemIndex))
		}
		slots = append(slots, map[string]any{"start": start, "end": end})
	}
	return slots, nil
}

func busyBoundary(value any) any {
	if object, ok := value.(map[string]any); ok {
		if dateTime := object["dateTime"]; dateTime != nil {
			return dateTime
		}
		if date, present := object["date"]; present {
			return date
		}
		if dateTime, present := object["dateTime"]; present {
			return dateTime
		}
	}
	return value
}

func emptyBusyValue(value any) bool {
	if text, ok := value.(string); ok {
		return strings.TrimSpace(text) == ""
	}
	return value == nil
}
