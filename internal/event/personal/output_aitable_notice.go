// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package personal

import (
	"encoding/json"
	"reflect"
	"strconv"
	"strings"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/event/transport"
)

// AITableNotice is a CLI projection of Notable's unversioned DWS_EVENT body.
// It deliberately does not claim the public 1.0 snapshot contract. Internal
// document IDs retain their own namespace; they must never become MCP baseId.
type AITableNotice struct {
	Projection        string                     `json:"projection" required:"true" description:"CLI 投影标记 notable_dws_notice，不是服务端协议版本"`
	BaseID            string                     `json:"base_id,omitempty" description:"源消息明确提供的公开 baseId（dentryUUID），可用于 MCP；与 document_id 互斥"`
	DocumentID        string                     `json:"document_id,omitempty" description:"仅兼容旧消息的内部 docId 字符串；不是公开 baseId，不能直接交给 MCP"`
	ObjectType        string                     `json:"object_type" required:"true" description:"record/field/view/table/dashboard"`
	Action            string                     `json:"action" required:"true" description:"created/updated/deleted；不推断恢复或软硬删除"`
	ObjectID          string                     `json:"object_id" required:"true" description:"源消息 objectId，保持对象自身 ID 域"`
	TableID           string                     `json:"table_id,omitempty" description:"源消息 sheetId；仪表盘无此字段"`
	Source            string                     `json:"source,omitempty" description:"源消息来源；DDL 未提供时省略"`
	RecordDataVersion string                     `json:"record_data_version,omitempty" description:"源消息明确提供的记录版本字符串；不从 bizid 推断"`
	DetailStatus      string                     `json:"detail_status" required:"true" description:"固定 partial；通知不能作为完整快照或前后值差分"`
	Reasons           []string                   `json:"reasons" required:"true" description:"具体公开身份缺口；仅旧消息可能缺公开 Base，不表示省略新值"`
	ValueFormat       string                     `json:"value_format,omitempty" description:"创建/更新固定 notable_core；after 保留源字段名和值格式，不是 MCP 写入参数"`
	After             map[string]json.RawMessage `json:"after,omitempty" description:"创建/更新的源变更后值；记录为 fieldValues/rank，结构对象为业务元数据；删除省略"`
}

type AITableNoticeOutput struct {
	Type        string        `json:"type" required:"true" description:"官方 AI 表格事件名"`
	EventID     string        `json:"event_id" required:"true" description:"平台事件 ID"`
	Timestamp   int64         `json:"timestamp" required:"true" description:"平台时间戳" format:"timestamp_ms"`
	SubscribeID string        `json:"subscribe_id" required:"true" description:"订阅 ID"`
	BizID       string        `json:"biz_id" required:"true" description:"原始业务幂等标识，消费方需持久去重"`
	EventTime   int64         `json:"event_time" required:"true" description:"生产方发生时间" format:"timestamp_ms"`
	Notice      AITableNotice `json:"notification" required:"true" description:"安全的变更通知；不会补查当前态伪装历史"`
}

type aitableNoticePayload struct {
	BizID     string        `json:"bizid" required:"true" description:"原始业务幂等标识"`
	EventTime int64         `json:"event_time" required:"true" description:"源发生时间"`
	Body      AITableNotice `json:"body" required:"true" description:"CLI 安全通知投影，非原始 Core 对象"`
}

type aitableNoticeEnvelope struct {
	EventID      string               `json:"eventId" required:"true" description:"平台事件 ID"`
	EventKey     string               `json:"eventKey" required:"true" description:"事件名"`
	OccurredAtMS int64                `json:"occurredAtMs" required:"true" description:"平台发生时间"`
	SubID        string               `json:"subId" required:"true" description:"订阅 ID"`
	Payload      aitableNoticePayload `json:"payload" required:"true" description:"经安全投影的业务通知"`
}

// Both the outer event key and the body identity must agree before publishing
// any IDs or values. Project reviewed business properties only, excluding
// transport recipients and internal operator/tenant/audit fields.
func projectAITableNotice(ev transport.Event, data personalEventData, flatten bool) (any, error) {
	var payload struct {
		BizID     string `json:"bizid"`
		EventTime *int64 `json:"event_time"`
		Body      struct {
			BaseID    json.RawMessage            `json:"baseId"`
			DocID     json.RawMessage            `json:"docId"`
			EventType string                     `json:"eventType"`
			Source    string                     `json:"source"`
			Body      map[string]json.RawMessage `json:"body"`
		} `json:"body"`
	}
	if json.Unmarshal(data.Payload, &payload) != nil || payload.Body.Body == nil ||
		strings.TrimSpace(payload.BizID) == "" || payload.EventTime == nil || *payload.EventTime <= 0 {
		return aitableProjectionFailure(ev, "invalid_notable_notification")
	}
	key := firstNonEmptyOutput(ev.EventType, data.EventKey, payload.Body.EventType)
	object, action, ok := aitableEventParts(key)
	if !ok || payload.Body.EventType != key || (data.EventKey != "" && data.EventKey != key) {
		return aitableProjectionFailure(ev, "protocol_conflict:eventKey")
	}
	if (ev.EventID != "" && data.EventID != "" && ev.EventID != data.EventID) ||
		(ev.SubscribeID != "" && data.SubID != "" && ev.SubscribeID != data.SubID) {
		return aitableProjectionFailure(ev, "protocol_conflict:envelope")
	}
	var baseID, docID string
	valid := false
	if len(payload.Body.BaseID) > 0 {
		valid = json.Unmarshal(payload.Body.BaseID, &baseID) == nil && baseID != "" && strings.TrimSpace(baseID) == baseID
	} else {
		docID, valid = aitableDecimalID(payload.Body.DocID, false)
	}
	detail := payload.Body.Body
	var objectID, sheetID string
	if json.Unmarshal(detail["objectId"], &objectID) != nil || !valid || strings.TrimSpace(objectID) == "" {
		return aitableProjectionFailure(ev, "invalid_notable_notification")
	}
	if object != "dashboard" && (json.Unmarshal(detail["sheetId"], &sheetID) != nil || strings.TrimSpace(sheetID) == "") {
		return aitableProjectionFailure(ev, "invalid_notable_notification")
	}
	version := ""
	if raw := detail["recordDataVersion"]; len(raw) > 0 && string(raw) != "null" {
		version, valid = aitableDecimalID(raw, true)
		if !valid || object != "record" {
			return aitableProjectionFailure(ev, "invalid_notable_notification")
		}
	}
	notice := AITableNotice{
		Projection: "notable_dws_notice", BaseID: baseID, DocumentID: docID, ObjectType: object, Action: action,
		ObjectID: objectID, Source: payload.Body.Source, RecordDataVersion: version,
		DetailStatus: "partial", Reasons: []string{"public_actor_unavailable"},
	}
	if baseID == "" {
		notice.Reasons = append(notice.Reasons, "public_base_id_unavailable")
	}
	if object != "dashboard" {
		notice.TableID = sheetID
	}
	if action != "deleted" {
		notice.After, valid = aitableNoticeAfter(object, detail)
		if !valid {
			return aitableProjectionFailure(ev, "invalid_notable_after_values")
		}
		notice.ValueFormat = "notable_core"
	}
	if flatten {
		return AITableNoticeOutput{key, firstNonEmptyOutput(data.EventID, ev.EventID), firstNonZeroOutput(data.OccurredAtMS, ev.EventBornTime),
			firstNonEmptyOutput(ev.SubscribeID, data.SubID), payload.BizID, *payload.EventTime, notice}, nil
	}
	// Rebuild the envelope instead of copying the producer body or any unknown
	// transport extensions. No network lookup or identity/architecture inference.
	safeData, err := marshalPersonalTransportData(aitableNoticeEnvelope{
		EventID: firstNonEmptyOutput(data.EventID, ev.EventID), EventKey: key,
		OccurredAtMS: firstNonZeroOutput(data.OccurredAtMS, ev.EventBornTime), SubID: firstNonEmptyOutput(data.SubID, ev.SubscribeID),
		Payload: aitableNoticePayload{payload.BizID, *payload.EventTime, notice},
	})
	if err != nil {
		return aitableProjectionFailure(ev, "invalid_notable_notification")
	}
	safe := ev
	safe.Type = transport.FrameTypeEvent
	safe.EventID, safe.SubscribeID = firstNonEmptyOutput(data.EventID, ev.EventID), firstNonEmptyOutput(ev.SubscribeID, data.SubID)
	safe.EventType, safe.Data, safe.Headers = key, string(safeData), nil
	return safe, nil
}

// Match the source producer's business properties, not the entire Core BO.
// RawMessage preserves numbers, null, empty collections and nested field values.
// Do not query current state to fill an event-time value that the source omitted.
func aitableNoticeAfter(object string, detail map[string]json.RawMessage) (map[string]json.RawMessage, bool) {
	var values map[string]json.RawMessage
	if object == "record" {
		values = detail
		raw, exists := detail["fieldValues"]
		var fields map[string]json.RawMessage
		if exists && string(raw) != "null" && (json.Unmarshal(raw, &fields) != nil || fields == nil) {
			return nil, false
		}
		if !exists {
			rank, hasRank := detail["rank"]
			if !hasRank || strings.TrimSpace(string(rank)) == "null" {
				return nil, false
			}
		}
	} else {
		key := object
		if object == "table" {
			key = "sheet"
		}
		if json.Unmarshal(detail[key], &values) != nil || values == nil {
			return nil, false
		}
	}
	after := make(map[string]json.RawMessage)
	for _, key := range aitableNoticeValueProperties(object) {
		if raw, exists := values[key]; exists {
			after[key] = raw
		}
	}
	return after, len(after) > 0
}

func aitableNoticeValueProperties(object string) []string {
	switch object {
	case "record":
		return []string{"fieldValues", "rank"}
	case "field":
		return []string{"name", "type", "config", "dataType", "editable", "isPrimary", "decoratorCode", "hidden", "description", "refId", "extendFrom", "nullable"}
	case "view":
		return []string{"name", "type", "subType", "columns", "filter", "flags", "sort", "group", "conditionalFormats", "aggregate", "custom", "description"}
	case "table":
		return []string{"name", "description", "views", "config", "extension", "flag"}
	default: // dashboard; the event key was validated before this call.
		return []string{"name", "layout", "filters", "theme", "dashboardIndex", "config", "extension", "flag"}
	}
}

// Decode numeric source IDs without float64, including values above 2^53.
func aitableDecimalID(raw json.RawMessage, allowZero bool) (string, bool) {
	text := strings.TrimSpace(string(raw))
	if strings.HasPrefix(text, `"`) {
		if json.Unmarshal(raw, &text) != nil {
			return "", false
		}
	}
	value, err := strconv.ParseUint(text, 10, 63)
	return text, err == nil && (allowZero || value > 0) && strconv.FormatUint(value, 10) == text
}

func aitableNoticeSchema(key string) map[string]any {
	schema := schemaForStruct(reflect.TypeOf(AITableNoticeOutput{}))
	properties := schema["properties"].(map[string]any)
	properties["type"].(map[string]any)["enum"] = []string{key}
	configureAITableNoticeSchema(properties["notification"].(map[string]any), key)
	schema["additionalProperties"] = false
	return schema
}

func configureAITableNoticeSchema(schema map[string]any, key string) {
	object, action, _ := aitableEventParts(key)
	p := schema["properties"].(map[string]any)
	p["projection"].(map[string]any)["const"] = "notable_dws_notice"
	p["object_type"].(map[string]any)["const"] = object
	p["action"].(map[string]any)["const"] = action
	p["detail_status"].(map[string]any)["const"] = "partial"
	p["base_id"].(map[string]any)["minLength"] = 1
	schema["oneOf"] = []any{
		map[string]any{"required": []string{"base_id"}},
		map[string]any{"required": []string{"document_id"}},
	}
	if action == "deleted" {
		delete(p, "after")
		delete(p, "value_format")
	} else {
		properties := map[string]any{}
		for _, name := range aitableNoticeValueProperties(object) {
			properties[name] = map[string]any{}
		}
		after := map[string]any{"type": "object", "properties": properties, "additionalProperties": false, "minProperties": 1}
		if object == "record" {
			properties["fieldValues"] = map[string]any{"type": []string{"object", "null"}, "additionalProperties": true}
			after["anyOf"] = []any{
				map[string]any{"required": []string{"fieldValues"}},
				map[string]any{"required": []string{"rank"}, "properties": map[string]any{"rank": map[string]any{"not": map[string]any{"type": "null"}}}},
			}
		}
		p["after"] = after
		p["value_format"].(map[string]any)["const"] = "notable_core"
		schema["required"] = append(schema["required"].([]string), "after", "value_format")
	}
	schema["additionalProperties"] = false
	if object == "dashboard" {
		delete(p, "table_id")
	} else {
		schema["required"] = append(schema["required"].([]string), "table_id")
	}
}

// Both success shapes are explicit; a missing source schemaVersion is never
// silently promoted into 1.0. anyOf is needed for transport string annotations.
func aitableOutputSchema(key string) map[string]any {
	notice := aitableNoticeSchema(key)
	object, _, _ := aitableEventParts(key)
	if object == "dashboard" {
		return withAITableErrorSchema(notice)
	}
	draft := aitableDraftOutputSchema(key)["oneOf"].([]any)[0].(map[string]any)
	return unionAITableSchemas(draft, notice)
}

func aitableTransportSchema(key string) map[string]any {
	notice := transportEnvelopeSchema(key)
	notice["required"] = aitableTransportRequiredFields()
	decoded := schemaForStruct(reflect.TypeOf(aitableNoticeEnvelope{}))
	properties := decoded["properties"].(map[string]any)
	properties["eventKey"].(map[string]any)["const"] = key
	body := properties["payload"].(map[string]any)["properties"].(map[string]any)["body"].(map[string]any)
	configureAITableNoticeSchema(body, key)
	notice["properties"].(map[string]any)["data"].(map[string]any)["content_schema"] = decoded
	object, _, _ := aitableEventParts(key)
	if object == "dashboard" {
		return withAITableErrorSchema(notice)
	}
	draft := aitableDraftTransportSchema(key)["oneOf"].([]any)[0].(map[string]any)
	result := unionAITableSchemas(draft, notice)
	// Publish both decoded string shapes in the common documentation projection.
	data := result["properties"].(map[string]any)["data"].(map[string]any)
	old := draft["properties"].(map[string]any)["data"].(map[string]any)["content_schema"]
	dataCopy := map[string]any{}
	for name, value := range data {
		dataCopy[name] = value
	}
	dataCopy["content_schema"] = map[string]any{"anyOf": []any{old, decoded}}
	result["properties"].(map[string]any)["data"] = dataCopy
	return result
}

func unionAITableSchemas(first, second map[string]any) map[string]any {
	properties := map[string]any{}
	for _, schema := range []map[string]any{first, second} {
		for name, property := range schema["properties"].(map[string]any) {
			properties[name] = property
		}
	}
	return withAITableErrorSchema(map[string]any{"type": "object", "properties": properties, "anyOf": []any{first, second}})
}

func aitableTransportRequiredFields() []string {
	var required []string
	typ := reflect.TypeOf(transport.Event{})
	for i := 0; i < typ.NumField(); i++ {
		tag := typ.Field(i).Tag.Get("json")
		if !strings.Contains(tag, ",omitempty") {
			required = append(required, strings.Split(tag, ",")[0])
		}
	}
	return required
}
