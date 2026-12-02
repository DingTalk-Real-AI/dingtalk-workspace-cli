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

package personal

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math/big"
	"reflect"
	"strings"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/event/transport"
)

// AITableValueSlot preserves absent, unavailable, redacted and actual null values.
// RawMessage is used only for field-type-specific public values, never an envelope.
type AITableValueSlot[T any] struct {
	State string `json:"state" required:"true" description:"present/unavailable/redacted/not_applicable"`
	Value T      `json:"value,omitempty" description:"仅 present 携带；null 和空集合是实际值"`
}

type AITableTenant struct {
	Type   string `json:"type" required:"true" description:"organization 或 personal"`
	CorpID string `json:"corpId,omitempty" description:"组织域公开 corpId；个人域省略"`
}

type AITableResource struct {
	Type   string `json:"type" required:"true" description:"固定 aitable"`
	BaseID string `json:"baseId" required:"true" description:"公开 dentryUUID；消费后可按此筛选"`
}

type AITableActor struct {
	Type   string `json:"type" required:"true" description:"user/application/system/mixed/unknown"`
	IDType string `json:"idType,omitempty" description:"dingtalk_user_id 或 app_id；不使用内部 uid"`
	ID     string `json:"id,omitempty" description:"已确认的公开用户或应用 ID"`
}

type AITableVersion struct {
	Domain string `json:"domain" required:"true" description:"delta_op_version 或 core_data_version"`
	Start  string `json:"start" required:"true" description:"包含端点的非负十进制版本字符串"`
	End    string `json:"end" required:"true" description:"包含端点且不小于 start 的版本字符串"`
}

type AITableSource struct {
	System        string         `json:"system" required:"true" description:"notable_delta 或 notable_core"`
	SourceEventID string         `json:"sourceEventId" required:"true" description:"源提交标识"`
	Version       AITableVersion `json:"version" required:"true" description:"源提交版本；不代表查询当前态"`
}

type AITableDetail struct {
	Level   string   `json:"level" required:"true" description:"object_ids/table_ids/summary"`
	Status  string   `json:"status" required:"true" description:"complete/partial/unavailable/redacted；仅对声明范围有效"`
	Reasons []string `json:"reasons" required:"true" description:"非 complete 必须给出原因；完整时为空数组"`
}

type AITableCellValue struct {
	FieldID   string                            `json:"fieldId" required:"true" description:"公开字段 ID"`
	FieldType string                            `json:"fieldType" required:"true" description:"现有 MCP 公开字段类型"`
	Value     AITableValueSlot[json.RawMessage] `json:"value" required:"true" description:"公开字段值及可用性；不做当前态补查"`
}

type AITableRecordSnapshot struct {
	Cells    *[]AITableCellValue `json:"cells,omitempty" description:"完整记录或实际变化字段；空记录使用空数组"`
	Position json.RawMessage     `json:"position,omitempty" description:"持久化记录位置；未携带不表示清空"`
}

type AITableFieldSnapshot struct {
	Name     *string         `json:"name,omitempty" description:"公开字段名"`
	Type     *string         `json:"type,omitempty" description:"公开字段类型"`
	Config   json.RawMessage `json:"config,omitempty" description:"该字段类型的公开配置"`
	Position json.RawMessage `json:"position,omitempty" description:"字段的持久化位置"`
}

type AITableViewSnapshot struct {
	Name     *string         `json:"name,omitempty" description:"视图名称"`
	Type     *string         `json:"type,omitempty" description:"公开视图类型"`
	Config   json.RawMessage `json:"config,omitempty" description:"公开筛选、排序、分组、可见字段及布局配置"`
	Position json.RawMessage `json:"position,omitempty" description:"持久化视图位置"`
}

type AITableTableSnapshot struct {
	Name     *string         `json:"name,omitempty" description:"内部数据表名称，不是 Base 名称"`
	Config   json.RawMessage `json:"config,omitempty" description:"内部表公开元信息；不含整表数据"`
	Position json.RawMessage `json:"position,omitempty" description:"内部表持久化位置"`
}

// AITableObjectData is instantiated with each object's typed snapshot. IDs and
// action-specific members are narrowed by the event's generated schema.
type AITableObjectData[S any] struct {
	TableID           string               `json:"tableId" required:"true" description:"公开内部数据表 ID"`
	RecordID          string               `json:"recordId,omitempty" description:"记录事件的公开记录 ID"`
	FieldID           string               `json:"fieldId,omitempty" description:"字段事件的公开字段 ID"`
	ViewID            string               `json:"viewId,omitempty" description:"视图事件的公开视图 ID"`
	CreationType      string               `json:"creationType,omitempty" description:"创建事件：new/restored；结构对象允许 unknown"`
	DeleteMode        string               `json:"deleteMode,omitempty" description:"删除事件：soft/hard/unknown"`
	ChangedProperties []string             `json:"changedProperties,omitempty" description:"修改事件实际变化的 Snapshot 顶层属性"`
	ChangedFieldIDs   *[]string            `json:"changedFieldIds,omitempty" description:"记录修改的实际变化字段；纯位置变化为空数组"`
	SnapshotScope     string               `json:"snapshotScope" required:"true" description:"创建/删除为 object，修改为 changed_properties"`
	Before            AITableValueSlot[*S] `json:"before" required:"true" description:"事件发生时的历史快照及可用性"`
	After             AITableValueSlot[*S] `json:"after" required:"true" description:"事件发生版本的快照及可用性；不是通知后当前态"`
}

type AITableEventOutput[D any] struct {
	Type          string          `json:"type" required:"true" description:"完整 user_aitable_<对象>_<动作> eventKey"`
	EventID       string          `json:"event_id" required:"true" description:"平台事件 ID"`
	Timestamp     int64           `json:"timestamp" required:"true" description:"平台时间戳" format:"timestamp_ms"`
	SubscribeID   string          `json:"subscribe_id" required:"true" description:"真实订阅 ID"`
	BizID         string          `json:"biz_id" required:"true" description:"重试稳定的业务幂等标识；消费方需持久去重"`
	EventTime     int64           `json:"event_time" required:"true" description:"源业务发生时间" format:"timestamp_ms"`
	SchemaVersion string          `json:"schema_version" required:"true" description:"业务协议版本字符串，当前 1.0"`
	Tenant        AITableTenant   `json:"tenant" required:"true" description:"公开身份组织域"`
	Resource      AITableResource `json:"resource" required:"true" description:"目标 AI 表格 Base"`
	Actor         AITableActor    `json:"actor" required:"true" description:"已投影的操作主体"`
	Source        AITableSource   `json:"source" required:"true" description:"源系统、提交及版本"`
	Detail        AITableDetail   `json:"detail" required:"true" description:"实际粒度和完整性"`
	Data          D               `json:"data" required:"true" description:"对象变更；按 before/after 状态解释"`
	CorrelationID string          `json:"correlation_id,omitempty" description:"仅有可验证因果关系时提供"`
}

type aitableBody[D any] struct {
	SchemaVersion string          `json:"schemaVersion"`
	EventKey      string          `json:"eventKey"`
	BizID         string          `json:"bizId"`
	OccurredAt    *int64          `json:"occurredAt"`
	Tenant        AITableTenant   `json:"tenant"`
	Resource      AITableResource `json:"resource"`
	Actor         AITableActor    `json:"actor"`
	Source        AITableSource   `json:"source"`
	Detail        AITableDetail   `json:"detail"`
	Data          D               `json:"data"`
	CorrelationID string          `json:"correlationId,omitempty"`
}

// Invalid projections deliberately contain no business ID, resource or body:
// those fields are untrusted until consistency and public identity are checked.
type aitableProjectionErrorOutput struct {
	Type            string `json:"type" required:"true" description:"路由事件名"`
	EventID         string `json:"event_id" required:"true" description:"平台事件 ID"`
	Timestamp       int64  `json:"timestamp" required:"true" description:"平台时间戳"`
	SubscribeID     string `json:"subscribe_id" required:"true" description:"订阅 ID"`
	ProjectionError string `json:"projection_error" required:"true" description:"固定错误类别；存在时不得作为业务事件处理"`
}

func aitableEventParts(key string) (object, action string, ok bool) {
	parts := strings.Split(key, "_")
	if len(parts) != 4 || parts[0] != "user" || parts[1] != "aitable" {
		return "", "", false
	}
	return parts[2], parts[3], oneOf(parts[2], "record", "field", "view", "table", "dashboard") && oneOf(parts[3], "created", "updated", "deleted")
}

func isAITableEvent(key string) bool {
	_, _, ok := aitableEventParts(key)
	return ok
}

// A body claiming an official AI table identity must not escape validation
// when both routing keys are wrong or absent.
func aitableBodyEventKey(raw json.RawMessage) string {
	var payload struct {
		Body struct {
			EventKey  string          `json:"eventKey"`
			EventType string          `json:"eventType"`
			DocID     json.RawMessage `json:"docId"`
			BaseID    json.RawMessage `json:"baseId"`
			Resource  struct {
				Type string `json:"type"`
			} `json:"resource"`
		} `json:"body"`
	}
	_ = json.Unmarshal(raw, &payload)
	// The producer claims a reserved identity with baseId/docId and eventType;
	// it has no public resource or schemaVersion. Also guard malformed bodies.
	if (len(payload.Body.DocID) > 0 || len(payload.Body.BaseID) > 0) && isAITableEvent(payload.Body.EventType) {
		return payload.Body.EventType
	}
	// An arbitrary application payload may also have a body.eventKey field.
	// Only the reserved key plus an explicit AI table resource claims this body contract.
	if payload.Body.Resource.Type != "aitable" {
		return ""
	}
	return payload.Body.EventKey
}

func isAITableOutputEvent(eventType string, data personalEventData) bool {
	return isAITableEvent(eventType) || isAITableEvent(data.EventKey) || isAITableEvent(aitableBodyEventKey(data.Payload))
}

// Inspect only identity fields when an unrelated envelope field fails typed
// decoding; a malformed ID must not turn an AI table event into raw output.
func isAITableRawEventData(raw string) bool {
	encoded := []byte(strings.TrimSpace(raw))
	for depth := 0; depth < 2; depth++ {
		var quoted string
		if json.Unmarshal(encoded, &quoted) != nil {
			break
		}
		encoded = []byte(strings.TrimSpace(quoted))
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(encoded, &fields) != nil {
		return false
	}
	var key string
	_ = json.Unmarshal(fields["eventKey"], &key)
	return isAITableEvent(key) || isAITableEvent(aitableBodyEventKey(fields["payload"]))
}

func aitableProjectionFailure(ev transport.Event, reason string) (any, error) {
	return aitableProjectionErrorOutput{ev.EventType, ev.EventID, ev.EventBornTime, ev.SubscribeID, reason}, fmt.Errorf("project aitable event: %s", reason)
}

// projectAITableOutput validates both output modes before publishing any body.
// The default mode re-encodes reviewed fields in their declared value format,
// excluding receivers, uid/orgId and unknown envelope extensions.
// Debug raw remains explicit opt-in.
func projectAITableOutput(ev transport.Event, data personalEventData, flatten bool) (any, error) {
	var candidate struct {
		Body map[string]json.RawMessage `json:"body"`
	}
	if json.Unmarshal(data.Payload, &candidate) == nil && candidate.Body != nil {
		_, hasDocID := candidate.Body["docId"]
		_, hasBaseID := candidate.Body["baseId"]
		_, hasVersion := candidate.Body["schemaVersion"]
		if (hasDocID || hasBaseID) && !hasVersion {
			return projectAITableNotice(ev, data, flatten)
		}
	}
	if ev.EventType == "" {
		ev.EventType = firstNonEmptyOutput(data.EventKey, aitableBodyEventKey(data.Payload))
	}
	object, _, _ := aitableEventParts(firstNonEmptyOutput(ev.EventType, data.EventKey))
	switch object {
	case "record":
		return projectAITableTyped[AITableRecordSnapshot](ev, data, flatten)
	case "field":
		return projectAITableTyped[AITableFieldSnapshot](ev, data, flatten)
	case "view":
		return projectAITableTyped[AITableViewSnapshot](ev, data, flatten)
	case "table":
		return projectAITableTyped[AITableTableSnapshot](ev, data, flatten)
	case "dashboard":
		return aitableProjectionFailure(ev, "unsupported_object:dashboard")
	default:
		return aitableProjectionFailure(ev, "protocol_conflict:eventKey")
	}
}

func projectAITableTyped[S any](ev transport.Event, data personalEventData, flatten bool) (any, error) {
	var payload struct {
		BizID     *string                             `json:"bizid"`
		EventTime *int64                              `json:"event_time"`
		Body      *aitableBody[*AITableObjectData[S]] `json:"body"`
	}
	if json.Unmarshal(data.Payload, &payload) != nil || payload.Body == nil || hasNullAITableSnapshot(data.Payload) {
		return aitableProjectionFailure(ev, "invalid_payload")
	}
	var envelope map[string]json.RawMessage
	_ = json.Unmarshal(data.Payload, &envelope)
	for _, name := range []string{"bizid", "event_time"} {
		if value, present := envelope[name]; present && bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
			return aitableProjectionFailure(ev, "invalid_payload")
		}
	}
	body := payload.Body
	if reason := validateAITableBody(ev, data, body, payload.BizID, payload.EventTime); reason != "" {
		return aitableProjectionFailure(ev, reason)
	}
	output := AITableEventOutput[*AITableObjectData[S]]{
		Type: body.EventKey, EventID: firstNonEmptyOutput(data.EventID, ev.EventID), Timestamp: firstNonZeroOutput(data.OccurredAtMS, ev.EventBornTime),
		SubscribeID: firstNonEmptyOutput(ev.SubscribeID, data.SubID), BizID: body.BizID, EventTime: *body.OccurredAt,
		SchemaVersion: body.SchemaVersion, Tenant: body.Tenant, Resource: body.Resource, Actor: body.Actor,
		Source: body.Source, Detail: body.Detail, Data: body.Data, CorrelationID: body.CorrelationID,
	}
	if flatten {
		return output, nil
	}
	// Never retain the incoming payload when serializing the normal envelope.
	encoded, err := marshalPersonalTransportData(struct {
		EventID      string `json:"eventId"`
		EventKey     string `json:"eventKey"`
		OccurredAtMS int64  `json:"occurredAtMs"`
		SubID        string `json:"subId"`
		Payload      any    `json:"payload"`
	}{output.EventID, output.Type, output.Timestamp, output.SubscribeID, struct {
		BizID     string `json:"bizid"`
		EventTime int64  `json:"event_time"`
		Body      any    `json:"body"`
	}{body.BizID, *body.OccurredAt, body}})
	if err != nil {
		return aitableProjectionFailure(ev, "invalid_payload")
	}
	safe := ev
	safe.Type = transport.FrameTypeEvent
	safe.EventID, safe.EventType, safe.SubscribeID = output.EventID, output.Type, output.SubscribeID
	safe.Data = string(encoded)
	// Headers are transport implementation details and may contain credentials.
	safe.Headers = nil
	return safe, nil
}

func validateAITableBody[S any](ev transport.Event, data personalEventData, b *aitableBody[*AITableObjectData[S]], bizID *string, eventTime *int64) string {
	if b.SchemaVersion != "1.0" {
		return "unsupported_schema_version"
	}
	if !isAITableEvent(b.EventKey) || (ev.EventType != "" && ev.EventType != b.EventKey) || (data.EventKey != "" && data.EventKey != b.EventKey) {
		return "protocol_conflict:eventKey"
	}
	if strings.TrimSpace(b.BizID) == "" || b.OccurredAt == nil || *b.OccurredAt < 0 || b.Data == nil {
		return "missing_required_field:body"
	}
	if (bizID != nil && *bizID != b.BizID) || (eventTime != nil && *eventTime != *b.OccurredAt) ||
		(ev.EventID != "" && data.EventID != "" && ev.EventID != data.EventID) || (ev.SubscribeID != "" && data.SubID != "" && ev.SubscribeID != data.SubID) {
		return "protocol_conflict:envelope"
	}
	if !oneOf(b.Tenant.Type, "organization", "personal") || (b.Tenant.Type == "organization" && strings.TrimSpace(b.Tenant.CorpID) == "") || (b.Tenant.Type == "personal" && b.Tenant.CorpID != "") {
		return "invalid_field:tenant"
	}
	if b.Resource.Type != "aitable" || strings.TrimSpace(b.Resource.BaseID) == "" {
		return "missing_required_field:resource"
	}
	if !oneOf(b.Actor.Type, "user", "application", "system", "mixed", "unknown") ||
		(b.Actor.Type == "user" && (b.Actor.IDType != "dingtalk_user_id" || strings.TrimSpace(b.Actor.ID) == "")) ||
		(b.Actor.Type == "application" && (b.Actor.IDType != "app_id" || strings.TrimSpace(b.Actor.ID) == "")) ||
		(oneOf(b.Actor.Type, "system", "mixed", "unknown") && (b.Actor.IDType != "" || b.Actor.ID != "")) {
		return "invalid_field:actor"
	}
	v := b.Source.Version
	start, startOK := decimalVersion(v.Start)
	end, endOK := decimalVersion(v.End)
	if !startOK || !endOK || start.Cmp(end) > 0 || strings.TrimSpace(b.Source.SourceEventID) == "" ||
		!((b.Source.System == "notable_delta" && v.Domain == "delta_op_version") || (b.Source.System == "notable_core" && v.Domain == "core_data_version")) {
		return "invalid_field:source"
	}
	if !oneOf(b.Detail.Level, "object_ids", "table_ids", "summary") || !oneOf(b.Detail.Status, "complete", "partial", "unavailable", "redacted") ||
		b.Detail.Reasons == nil || (b.Detail.Status != "complete" && len(b.Detail.Reasons) == 0) {
		return "invalid_field:detail"
	}
	for _, reason := range b.Detail.Reasons {
		if strings.TrimSpace(reason) == "" {
			return "invalid_field:detail"
		}
	}
	return validateAITableObject(b.EventKey, b.Data, b.Detail)
}

func validateAITableObject[S any](key string, d *AITableObjectData[S], detail AITableDetail) string {
	object, action, _ := aitableEventParts(key)
	if strings.TrimSpace(d.TableID) == "" || (object == "record" && strings.TrimSpace(d.RecordID) == "") || (object == "field" && strings.TrimSpace(d.FieldID) == "") || (object == "view" && strings.TrimSpace(d.ViewID) == "") {
		return "missing_required_field:data.id"
	}
	if (object != "record" && (d.RecordID != "" || d.ChangedFieldIDs != nil)) || (object != "field" && d.FieldID != "") || (object != "view" && d.ViewID != "") {
		return "protocol_conflict:data.id"
	}
	if !validAITableSlot(d.Before.State, d.Before.Value != nil) || !validAITableSlot(d.After.State, d.After.Value != nil) {
		return "invalid_field:data.snapshot"
	}
	switch action {
	case "created":
		if d.SnapshotScope != "object" || d.Before.State != "not_applicable" || d.After.State == "not_applicable" || !oneOf(d.CreationType, "new", "restored", "unknown") || (object == "record" && d.CreationType == "unknown") || d.DeleteMode != "" || len(d.ChangedProperties) > 0 || d.ChangedFieldIDs != nil {
			return "invalid_field:data.created"
		}
		if d.CreationType == "unknown" && (detail.Status != "partial" || !oneOf("source_no_lifecycle_history", detail.Reasons...)) {
			return "invalid_field:data.creationType"
		}
	case "deleted":
		if d.SnapshotScope != "object" || d.After.State != "not_applicable" || d.Before.State == "not_applicable" || !oneOf(d.DeleteMode, "soft", "hard", "unknown") || d.CreationType != "" || len(d.ChangedProperties) > 0 || d.ChangedFieldIDs != nil {
			return "invalid_field:data.deleted"
		}
	case "updated":
		if d.SnapshotScope != "changed_properties" || len(d.ChangedProperties) == 0 || d.CreationType != "" || d.DeleteMode != "" || d.Before.State == "not_applicable" || d.After.State == "not_applicable" || (object == "record" && d.ChangedFieldIDs == nil) {
			return "invalid_field:data.updated"
		}
		seen := map[string]bool{}
		for _, property := range d.ChangedProperties {
			if seen[property] || !aitableSnapshotProperty(object, property) {
				return "invalid_field:data.changedProperties"
			}
			seen[property] = true
		}
		if object == "record" && ((seen["cells"] && len(*d.ChangedFieldIDs) == 0) || (!seen["cells"] && len(*d.ChangedFieldIDs) != 0)) {
			return "invalid_field:data.changedFieldIds"
		}
		if d.ChangedFieldIDs != nil {
			ids := map[string]bool{}
			for _, id := range *d.ChangedFieldIDs {
				if strings.TrimSpace(id) == "" || ids[id] {
					return "invalid_field:data.changedFieldIds"
				}
				ids[id] = true
			}
		}
	}
	for _, snapshot := range []*S{d.Before.Value, d.After.Value} {
		if snapshot == nil {
			continue
		}
		if reason := validateAITableSnapshot(object, action, snapshot, d.ChangedProperties, d.ChangedFieldIDs); reason != "" {
			return reason
		}
	}
	return ""
}

func validateAITableSnapshot[S any](object, action string, snapshot *S, properties []string, fieldIDs *[]string) string {
	encoded, _ := json.Marshal(snapshot)
	var fields map[string]json.RawMessage
	_ = json.Unmarshal(encoded, &fields)
	if config, present := fields["config"]; object == "field" && present {
		trimmed := bytes.TrimSpace(config)
		if !bytes.Equal(trimmed, []byte("null")) && !bytes.HasPrefix(trimmed, []byte("{")) {
			return "invalid_field:snapshot.config"
		}
	}
	if action == "updated" {
		if len(fields) != len(properties) {
			return "protocol_conflict:snapshot.properties"
		}
		for _, property := range properties {
			if _, ok := fields[property]; !ok {
				return "missing_required_field:snapshot.property"
			}
		}
	} else {
		required := []string{"name"}
		if object == "record" {
			required = []string{"cells"}
		}
		if oneOf(object, "field", "view") {
			required = []string{"name", "type", "config"}
		}
		for _, property := range required {
			if _, ok := fields[property]; !ok {
				return "missing_required_field:snapshot.property"
			}
		}
	}
	if record, ok := any(snapshot).(*AITableRecordSnapshot); ok && record.Cells != nil {
		seen := map[string]bool{}
		for _, cell := range *record.Cells {
			if strings.TrimSpace(cell.FieldID) == "" || strings.TrimSpace(cell.FieldType) == "" || seen[cell.FieldID] || !validAITableSlot(cell.Value.State, len(cell.Value.Value) != 0) {
				return "invalid_field:snapshot.cells"
			}
			seen[cell.FieldID] = true
		}
		if action == "updated" && fieldIDs != nil {
			if len(seen) != len(*fieldIDs) {
				return "protocol_conflict:snapshot.changedFieldIds"
			}
			for _, id := range *fieldIDs {
				if !seen[id] {
					return "protocol_conflict:snapshot.changedFieldIds"
				}
				delete(seen, id)
			}
		}
	}
	return ""
}

func validAITableSlot(state string, hasValue bool) bool {
	return (state == "present" && hasValue) || (oneOf(state, "unavailable", "redacted", "not_applicable") && !hasValue)
}

func decimalVersion(value string) (*big.Int, bool) {
	if value == "" || strings.IndexFunc(value, func(r rune) bool { return r < '0' || r > '9' }) >= 0 {
		return nil, false
	}
	return new(big.Int).SetString(value, 10)
}

func oneOf(value string, choices ...string) bool {
	for _, choice := range choices {
		if value == choice {
			return true
		}
	}
	return false
}

func aitableSnapshotProperty(object, property string) bool {
	if object == "record" {
		return oneOf(property, "cells", "position")
	}
	if object == "table" {
		return oneOf(property, "name", "config", "position")
	}
	return oneOf(property, "name", "type", "config", "position")
}

func aitableOutputType(key string) reflect.Type {
	object, _, _ := aitableEventParts(key)
	switch object {
	case "record":
		return reflect.TypeOf(AITableEventOutput[*AITableObjectData[AITableRecordSnapshot]]{})
	case "field":
		return reflect.TypeOf(AITableEventOutput[*AITableObjectData[AITableFieldSnapshot]]{})
	case "view":
		return reflect.TypeOf(AITableEventOutput[*AITableObjectData[AITableViewSnapshot]]{})
	default:
		return reflect.TypeOf(AITableEventOutput[*AITableObjectData[AITableTableSnapshot]]{})
	}
}

// Preserve explicit JSON null inside a ValueSlot, but reject it for a snapshot.
// The typed decoder cannot distinguish absent from null pointers on its own.
func hasNullAITableSnapshot(raw json.RawMessage) bool {
	var payload struct {
		Body struct {
			Data struct {
				Before, After struct{ Value json.RawMessage }
			}
		}
	}
	// The typed payload has already decoded successfully before this presence
	// check; a second failure is impossible for these RawMessage-only fields.
	_ = json.Unmarshal(raw, &payload)
	return bytes.Equal(bytes.TrimSpace(payload.Body.Data.Before.Value), []byte("null")) || bytes.Equal(bytes.TrimSpace(payload.Body.Data.After.Value), []byte("null"))
}
