// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package app

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// CLI resource identifiers are deliberately separate from the legacy HSF DTO.
// No CLI-only field is forwarded to MCP. Legacy files remain readable, but a
// single entry must never combine the two contracts.
type contextSourceInput struct {
	SourceType     string   `json:"sourceType"`
	Platform       string   `json:"platform"`
	SourceUID      *int64   `json:"sourceUid"`
	SourceIDs      []string `json:"sourceIds"`
	MailboxID      string   `json:"mailboxId"`
	FolderIDs      []string `json:"folderIds"`
	CalendarID     string   `json:"calendarId"`
	WorkspaceKey   string   `json:"workspaceKey"`
	ResourceDomain string   `json:"resourceDomain"`
	DocumentType   string   `json:"documentType"`
	ChatType       string   `json:"chatType"`
	StartDateTime  string   `json:"startDateTime"`
	EndDateTime    string   `json:"endDateTime"`
}

func contextNormalizeSourceInput(raw json.RawMessage) ([]any, error) {
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil || len(fields) == 0 {
		return nil, fmt.Errorf("必须提供来源对象")
	}
	var sourceType, platform string
	_ = json.Unmarshal(fields["sourceType"], &sourceType)
	_ = json.Unmarshal(fields["platform"], &platform)
	if sourceType == "EC_CONNECTOR" || platform == "OPEN_PLATFORM" {
		return contextConnectorSourceInput(raw)
	}
	var sourceUID *int64
	if value, exists := fields["sourceUid"]; exists {
		if err := json.Unmarshal(value, &sourceUID); err != nil || sourceUID != nil && *sourceUID <= 0 {
			return nil, fmt.Errorf("sourceUid 必须是来源所属成员的正整数 UID（64 位 JSON 数字）")
		}
	}
	for key := range fields {
		if key != "sourceUid" && strings.EqualFold(key, "sourceUid") {
			return nil, fmt.Errorf("来源所属成员字段应写为 sourceUid")
		}
	}
	refs, err := contextNormalizeSourceFields(raw, fields)
	if err != nil {
		return nil, err
	}
	if sourceUID != nil {
		for _, value := range refs {
			value.(map[string]any)["sourceUid"] = json.Number(strconv.FormatInt(*sourceUID, 10))
		}
	}
	return refs, nil
}

func contextConnectorSourceInput(raw json.RawMessage) ([]any, error) {
	var source struct {
		SourceType string            `json:"sourceType"`
		Platform   string            `json:"platform"`
		Selection  map[string]string `json:"selection"`
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&source) != nil || source.SourceType != "EC_CONNECTOR" || source.Platform != "OPEN_PLATFORM" {
		return nil, fmt.Errorf("连接器来源应使用 EC_CONNECTOR / OPEN_PLATFORM 和 selection 字符串映射")
	}
	for _, key := range []string{"connectorId", "instanceId", "businessGroupId", "expectedCapabilityVersion", "resourceLocator", "pickerRefs"} {
		if strings.TrimSpace(source.Selection[key]) == "" {
			return nil, fmt.Errorf("连接器来源缺少 selection.%s，请从连接器发现和选源回包取得", key)
		}
	}
	for key := range source.Selection {
		switch key {
		case "connectorId", "instanceId", "businessGroupId", "expectedCapabilityVersion", "resourceLocator", "pickerRefs", "menuKey", "name":
		default:
			return nil, fmt.Errorf("不支持连接器来源字段 selection.%s", key)
		}
	}
	return []any{map[string]any{"sourceType": source.SourceType, "platform": source.Platform, "selection": source.Selection}}, nil
}

func contextNormalizeSourceFields(raw json.RawMessage, fields map[string]json.RawMessage) ([]any, error) {
	canonical := false
	for _, key := range []string{"sourceIds", "mailboxId", "folderIds", "calendarId", "workspaceKey", "resourceDomain", "documentType", "chatType", "startDateTime", "endDateTime"} {
		if _, ok := fields[key]; ok {
			canonical = true
		}
	}
	if !canonical {
		return contextLegacySourceInput(raw)
	}
	var input contextSourceInput
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&input); err != nil {
		return nil, fmt.Errorf("使用 sourceIds 和对应类型的业务字段；不要混用旧清单字段、未知字段或身份字段")
	}
	allowed := map[string]bool{"sourceType": true, "platform": true, "sourceIds": true, "sourceUid": true}
	if input.Platform == "BUSINESS_SYSTEM" {
		if input.SourceType != "DOCUMENT" && input.SourceType != "KNOWLEDGE_BASE" {
			return nil, fmt.Errorf("BUSINESS_SYSTEM 仅支持 DOCUMENT 或 KNOWLEDGE_BASE")
		}
	} else if input.Platform == "FEISHU" && input.SourceType == "FEISHU_ARCHIVE" {
		allowed["resourceDomain"] = true
		switch input.ResourceDomain {
		case "DOCUMENT":
			allowed["documentType"] = true
		case "CHAT":
			allowed["chatType"] = true
			allowed["startDateTime"] = true
		case "WIKI", "MINUTES":
		case "CALENDAR":
			allowed["calendarId"], allowed["startDateTime"], allowed["endDateTime"] = true, true, true
		default:
			return nil, fmt.Errorf("飞书 resourceDomain 必须为 DOCUMENT、WIKI、CHAT、MINUTES 或 CALENDAR")
		}
	} else if input.Platform == "DINGTALK" {
		switch input.SourceType {
		case "DOCUMENT", "KNOWLEDGE_BASE", "IM", "FLASH_NOTE", "TODO", "APPROVAL":
		case "DOCUMENT_DIRECTORY":
			allowed["workspaceKey"] = true
		case "CALENDAR":
			allowed["calendarId"] = true
		case "MAIL":
			for _, key := range []string{"mailboxId", "folderIds", "startDateTime", "endDateTime"} {
				allowed[key] = true
			}
		default:
			return nil, fmt.Errorf("该 sourceType 与 platform 组合未开放；本地文件使用 ec put")
		}
	} else {
		return nil, fmt.Errorf("sourceType 与 platform 组合未开放")
	}
	for key := range fields {
		if !allowed[key] {
			return nil, fmt.Errorf("字段 %s 不适用于该来源类型", key)
		}
	}
	if len(input.SourceIDs) > 0 && !contextInputIDsValid(input.SourceIDs) {
		return nil, fmt.Errorf("sourceIds 必须为 1～100 个非空、不重复的资源 ID 字符串，不接受空格或控制字符")
	}
	if input.SourceType == "MAIL" {
		return contextMailSourceInput(input, fields)
	}
	if input.Platform == "FEISHU" {
		return contextFeishuSourceInput(input, fields)
	}
	if !contextInputIDsValid(input.SourceIDs) {
		return nil, fmt.Errorf("sourceIds 必须为 1～100 个非空、不重复的资源 ID 字符串")
	}
	if input.SourceType == "CALENDAR" && !contextInputIDValid(input.CalendarID) {
		return nil, fmt.Errorf("CALENDAR 需要 calendarId，sourceIds 填事件 ID")
	}
	if _, exists := fields["workspaceKey"]; exists && !contextInputIDValid(input.WorkspaceKey) {
		return nil, fmt.Errorf("workspaceKey 必须为非空知识库标识")
	}
	var refs []any
	for _, id := range input.SourceIDs {
		ref := map[string]any{"sourceType": input.SourceType, "platform": input.Platform}
		switch input.SourceType {
		case "TODO":
			n, err := strconv.ParseInt(id, 10, 64)
			if err != nil || n <= 0 || strconv.FormatInt(n, 10) != id {
				return nil, fmt.Errorf("TODO sourceIds 必须填写正整数 taskId 字符串（64 位范围），不能填写成员 UID")
			}
			ref["memberIds"] = []any{id}
		case "FLASH_NOTE":
			ref["memberIds"] = []any{id}
		case "CALENDAR":
			ref["calendarEvents"] = []any{map[string]any{"calendarId": input.CalendarID, "eventId": id}}
		case "APPROVAL":
			ref["approvalInstances"] = []any{map[string]any{"processInstanceId": id}}
		default:
			ref["externalSourceId"] = id
			if input.WorkspaceKey != "" {
				ref["selection"] = map[string]any{"workspaceKey": input.WorkspaceKey}
			}
		}
		refs = append(refs, ref)
	}
	return refs, nil
}

func contextLegacySourceInput(raw json.RawMessage) ([]any, error) {
	var ref contextSourceReference
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&ref) != nil || !contextValidReference(ref) {
		return nil, contextManifestInvalid()
	}
	var value map[string]any
	_ = json.Unmarshal(raw, &value)
	// The caller restores a non-null sourceUid without float64 conversion.
	delete(value, "sourceUid")
	// Preserve optional empty values in old files and their idempotency payload.
	return []any{value}, nil
}

func contextInputIDValid(id string) bool {
	return id != "" && len(id) <= 8192 && strings.IndexFunc(id, func(r rune) bool {
		return unicode.IsControl(r) || unicode.IsSpace(r)
	}) < 0
}

func contextInputIDsValid(ids []string) bool {
	if len(ids) < 1 || len(ids) > 100 {
		return false
	}
	seen := map[string]bool{}
	for _, id := range ids {
		if !contextInputIDValid(id) || seen[id] {
			return false
		}
		seen[id] = true
	}
	return true
}

func contextSourceInputRange(start, end string) (time.Time, time.Time, error) {
	a, errA := time.Parse(time.RFC3339Nano, start)
	b, errB := time.Parse(time.RFC3339Nano, end)
	if errA != nil || errB != nil || a.UnixMilli() < 0 || !b.After(a) {
		return a, b, fmt.Errorf("时间范围需成对提供带时区 RFC3339 startDateTime/endDateTime，且结束时间晚于开始时间")
	}
	return a, b, nil
}

func contextMailSourceInput(input contextSourceInput, fields map[string]json.RawMessage) ([]any, error) {
	if !contextInputIDValid(input.MailboxID) {
		return nil, fmt.Errorf("MAIL 必须提供 mailboxId；sourceIds 填邮件 ID，不是邮箱 ID")
	}
	_, messages := fields["sourceIds"]
	_, folders := fields["folderIds"]
	if messages == folders {
		return nil, fmt.Errorf("MAIL 需要 sourceIds（邮件 ID 数组）或 folderIds（文件夹 ID 数组），二选一")
	}
	ids, key := input.SourceIDs, "messageIds"
	if folders {
		ids, key = input.FolderIDs, "folderIds"
	}
	if !contextInputIDsValid(ids) {
		return nil, fmt.Errorf("MAIL 选择项必须是非空、不重复的 ID 字符串数组，不接受 JSON 字符串")
	}
	encoded, _ := json.Marshal(ids)
	selection := map[string]any{key: string(encoded)}
	_, start := fields["startDateTime"]
	_, end := fields["endDateTime"]
	if start || end {
		if !folders {
			return nil, fmt.Errorf("MAIL 时间范围仅可用于 folderIds 模式")
		}
		a, b, err := contextSourceInputRange(input.StartDateTime, input.EndDateTime)
		if err != nil {
			return nil, err
		}
		selection["startTime"], selection["endTime"] = strconv.FormatInt(a.UnixMilli(), 10), strconv.FormatInt(b.UnixMilli(), 10)
	}
	return []any{map[string]any{"sourceType": "MAIL", "platform": "DINGTALK", "externalSourceId": input.MailboxID, "selection": selection}}, nil
}

func contextFeishuSourceInput(input contextSourceInput, fields map[string]json.RawMessage) ([]any, error) {
	f := map[string]any{"resourceDomain": input.ResourceDomain}
	_, start := fields["startDateTime"]
	_, end := fields["endDateTime"]
	if input.ResourceDomain == "DOCUMENT" {
		switch input.DocumentType {
		case "doc", "docx", "sheet", "bitable", "slides", "file":
		default:
			return nil, fmt.Errorf("飞书 DOCUMENT 必须提供 documentType：doc/docx/sheet/bitable/slides/file")
		}
	}
	if input.ResourceDomain == "CHAT" {
		if input.ChatType != "" && input.ChatType != "GROUP" && input.ChatType != "P2P" {
			return nil, fmt.Errorf("飞书 CHAT chatType 必须为 GROUP 或 P2P")
		}
		if start {
			at, err := time.Parse(time.RFC3339Nano, input.StartDateTime)
			if err != nil || at.UnixMilli() < 0 || input.ChatType == "" {
				return nil, fmt.Errorf("飞书 CHAT startDateTime 必须为带时区 RFC3339 时间，且必须提供 chatType")
			}
			f["startDateTime"] = input.StartDateTime
		}
	}
	if input.ResourceDomain == "CALENDAR" {
		if !contextInputIDValid(input.CalendarID) {
			return nil, fmt.Errorf("飞书 CALENDAR 必须提供 calendarId")
		}
		if start || end {
			if _, ok := fields["sourceIds"]; ok {
				return nil, fmt.Errorf("飞书 CALENDAR 的 sourceIds 事件模式与时间范围模式互斥")
			}
			if _, _, err := contextSourceInputRange(input.StartDateTime, input.EndDateTime); err != nil {
				return nil, err
			}
			f["calendarRanges"] = []any{map[string]any{"calendarId": input.CalendarID, "startDateTime": input.StartDateTime, "endDateTime": input.EndDateTime}}
			return []any{map[string]any{"sourceType": "FEISHU_ARCHIVE", "platform": "FEISHU", "feishuArchive": f}}, nil
		}
	}
	if !contextInputIDsValid(input.SourceIDs) {
		return nil, fmt.Errorf("飞书来源需要 sourceIds；按 resourceDomain 分别填写文档、知识库、会话、妙记或事件 ID")
	}
	resources := []any{}
	for _, id := range input.SourceIDs {
		resource := map[string]any{"id": id}
		if input.DocumentType != "" {
			resource["documentType"] = input.DocumentType
		}
		if input.ChatType != "" {
			resource["chatType"] = input.ChatType
		}
		if input.CalendarID != "" {
			resource["calendarId"] = input.CalendarID
		}
		resources = append(resources, resource)
	}
	f["resources"] = resources
	return []any{map[string]any{"sourceType": "FEISHU_ARCHIVE", "platform": "FEISHU", "feishuArchive": f}}, nil
}
