// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package conference

import (
	"encoding/json"
	"strings"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/jsonutil"
)

// MemberPageReceipt normalizes the upstream page payload into the flat
// MeetingMemberPageMcpDTO contract while surfacing explicit failure and
// cursor-pagination facts for the unified CLI envelope.
type MemberPageReceipt struct {
	Data              any
	Failed            bool
	Message           string
	Code              any
	HasMemberCount    bool
	MemberCount       int
	EndpointExhausted bool
	NextToken         string
}

var pageMetadataKeys = []string{"conferenceId", "roomCode", "meetingStatus", "totalCount"}

// ReceiptError separates a stable diagnostic reason from user-facing text.
type ReceiptError struct {
	Reason  string
	message string
}

func (e *ReceiptError) Error() string { return e.message }

// ParseMemberPageReceipt parses a strict JSON text payload from list_meeting_members.
func ParseMemberPageReceipt(text string) (MemberPageReceipt, error) {
	var receipt MemberPageReceipt
	if strings.TrimSpace(text) == "" {
		return receipt, &ReceiptError{Reason: "missing_text", message: "会议参会人查询接口未返回文本内容"}
	}
	decoder := json.NewDecoder(strings.NewReader(text))
	decoder.UseNumber()
	var data any
	if err := decoder.Decode(&data); err != nil || strings.Trim(text[decoder.InputOffset():], " \t\r\n") != "" {
		return receipt, &ReceiptError{Reason: "invalid_json", message: "会议参会人查询接口返回无效 JSON"}
	}
	if err := jsonutil.RejectDuplicateObjectKeys([]byte(text)); err != nil {
		return receipt, &ReceiptError{Reason: "duplicate_fields", message: "会议参会人查询接口返回重复 JSON 字段"}
	}
	if data == nil {
		return receipt, &ReceiptError{Reason: "empty_value", message: "会议参会人查询接口返回空值"}
	}
	object, ok := data.(map[string]any)
	if !ok {
		return receipt, &ReceiptError{Reason: "invalid_shape", message: "会议参会人查询接口返回结构必须是 JSON 对象"}
	}

	success, hasSuccess := object["success"].(bool)
	isError, _ := object["isError"].(bool)
	if (hasSuccess && !success) || isError {
		receipt.Data = object
		receipt.Failed = true
		for _, key := range []string{"errorMsg", "message", "msg"} {
			if message, ok := object[key].(string); ok && strings.TrimSpace(message) != "" {
				receipt.Message = strings.TrimSpace(message)
				break
			}
		}
		for _, key := range []string{"errorCode", "code"} {
			if code, ok := object[key]; ok {
				receipt.Code = code
				break
			}
		}
		return receipt, nil
	}

	pageObj := extractPageObject(object)
	members, ok := pageObj["members"].([]any)
	if !ok {
		return receipt, &ReceiptError{Reason: "invalid_shape", message: "会议参会人查询接口缺少有效的 members 列表"}
	}
	receipt.Data = pageObj
	receipt.HasMemberCount = true
	receipt.MemberCount = len(members)

	if rawNextToken, exists := pageObj["nextToken"]; exists && rawNextToken != nil {
		nextToken, ok := rawNextToken.(string)
		if !ok {
			return receipt, &ReceiptError{Reason: "invalid_pagination", message: "会议参会人查询接口返回无效的 nextToken 字段"}
		}
		receipt.NextToken = strings.TrimSpace(nextToken)
	}

	rawHasMore, hasHasMore := pageObj["hasMore"]
	if hasHasMore {
		hasMore, ok := rawHasMore.(bool)
		if !ok {
			return receipt, &ReceiptError{Reason: "invalid_pagination", message: "会议参会人查询接口返回无效的 hasMore 字段"}
		}
		if hasMore && receipt.NextToken == "" {
			return receipt, &ReceiptError{Reason: "invalid_pagination", message: "会议参会人查询接口声明仍有下一页但缺少 nextToken"}
		}
		receipt.EndpointExhausted = !hasMore
	} else if receipt.NextToken != "" {
		receipt.EndpointExhausted = false
	} else {
		return receipt, &ReceiptError{Reason: "invalid_pagination", message: "会议参会人查询接口缺少分页状态字段 hasMore"}
	}
	return receipt, nil
}

func extractPageObject(object map[string]any) map[string]any {
	if _, ok := object["members"]; ok {
		return object
	}
	for _, key := range []string{"result", "data"} {
		if nested, ok := object[key].(map[string]any); ok {
			merged := make(map[string]any, len(nested)+len(pageMetadataKeys))
			for k, v := range nested {
				merged[k] = v
			}
			for _, metaKey := range pageMetadataKeys {
				if _, exists := merged[metaKey]; !exists {
					if val, ok := object[metaKey]; ok {
						merged[metaKey] = val
					}
				}
			}
			return merged
		}
	}
	return object
}
