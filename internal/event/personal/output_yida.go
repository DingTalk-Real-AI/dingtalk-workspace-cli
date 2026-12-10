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
	"reflect"
	"strings"
)

type yidaEventOutput struct {
	baseEventOutput
	BizID              string `json:"biz_id" description:"业务事件幂等键；同次事件重投时保持不变"`
	EventTime          int64  `json:"event_time" description:"业务事件实际发生时间，重投时保持不变" format:"timestamp_ms"`
	CorpID             string `json:"corp_id" description:"事件所属企业，取自业务正文 corpId"`
	AppType            string `json:"app_type" description:"宜搭应用编码"`
	FormUUID           string `json:"form_uuid" description:"宜搭表单标识"`
	FormInstID         string `json:"form_inst_id,omitempty" description:"宜搭表单记录 ID"`
	ProcessInstanceID  string `json:"process_instance_id,omitempty" description:"审批流程实例 ID"`
	TaskID             string `json:"task_id,omitempty" description:"审批任务 ID；转交事件使用原任务 ID"`
	ProcessCode        string `json:"process_code,omitempty" description:"审批流程定义编码"`
	ActivityID         string `json:"activity_id,omitempty" description:"抄送节点定义 ID"`
	ActivityInstanceID string `json:"activity_instance_id,omitempty" description:"本次抄送节点运行实例 ID"`
	CommentID          string `json:"comment_id,omitempty" description:"已持久化的表单评论或回复 ID"`
	Status             string `json:"status,omitempty" description:"业务状态，保留宜搭原值"`
	Result             string `json:"result,omitempty" description:"办结结果，保留宜搭原值"`
	FinishTime         int64  `json:"finish_time,omitempty" description:"原审批任务结束时间，取自事件正文的 finishTime" format:"timestamp_ms"`
}

type yidaProjectionErrorOutput struct {
	baseEventOutput
	ProjectionError string `json:"projection_error" description:"异常类别和字段；该记录无业务字段，不应触发动作"`
}

type yidaPayload struct {
	BizID     string                     `json:"bizid"`
	EventTime *int64                     `json:"event_time"`
	Body      map[string]json.RawMessage `json:"body"`
}

// Only the fields defined for the current event are decoded and advertised.
// In particular, receiver metadata and fields from other event types cannot
// appear in the projected output or cause its validation to fail.
type yidaBodyField struct {
	wireName   string
	outputName string
	target     *string
	required   bool
}

func (out *yidaEventOutput) bodyFields() []yidaBodyField {
	fields := []yidaBodyField{
		{"corpId", "corp_id", &out.CorpID, true},
		{"appType", "app_type", &out.AppType, true},
		{"formUuid", "form_uuid", &out.FormUUID, true},
	}
	switch out.Type {
	case EventYidaFormRecordCreated, EventYidaFormRecordEdited, EventYidaFormRecordDeleted, EventYidaFormRecordCommented:
		fields = append(fields, yidaBodyField{"formInstId", "form_inst_id", &out.FormInstID, true})
		if out.Type == EventYidaFormRecordCommented {
			fields = append(fields, yidaBodyField{"commentId", "comment_id", &out.CommentID, true})
		}
		return fields
	}
	fields = append(fields,
		yidaBodyField{"formInstId", "form_inst_id", &out.FormInstID, false},
		yidaBodyField{"processInstanceId", "process_instance_id", &out.ProcessInstanceID, true},
	)
	switch out.Type {
	case EventYidaApprovalTaskCreated, EventYidaApprovalTaskFinished, EventYidaApprovalTaskRedirected:
		fields = append(fields, yidaBodyField{"taskId", "task_id", &out.TaskID, true})
	case EventYidaApprovalInstanceStarted, EventYidaApprovalInstanceCC, EventYidaApprovalInstanceFinished:
		fields = append(fields, yidaBodyField{"processCode", "process_code", &out.ProcessCode, true})
	}
	switch out.Type {
	case EventYidaApprovalTaskFinished, EventYidaApprovalTaskRedirected, EventYidaApprovalInstanceStarted, EventYidaApprovalInstanceFinished:
		fields = append(fields, yidaBodyField{"status", "status", &out.Status, false})
	case EventYidaApprovalInstanceCC:
		fields = append(fields,
			yidaBodyField{"activityId", "activity_id", &out.ActivityID, false},
			yidaBodyField{"activityInstanceId", "activity_instance_id", &out.ActivityInstanceID, false},
		)
	}
	if out.Type == EventYidaApprovalTaskFinished || out.Type == EventYidaApprovalInstanceFinished {
		fields = append(fields, yidaBodyField{"result", "result", &out.Result, false})
	}
	return fields
}

func yidaTaskEnded(eventKey string) bool {
	return eventKey == EventYidaApprovalTaskFinished || eventKey == EventYidaApprovalTaskRedirected
}

func yidaProjectionError(base baseEventOutput, reason string) (any, error) {
	return yidaProjectionErrorOutput{baseEventOutput: base, ProjectionError: reason}, fmt.Errorf("project personal YiDA event: %s", reason)
}

func projectYidaEvent(base baseEventOutput, raw json.RawMessage) (any, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return yidaProjectionError(base, "missing_payload")
	}
	var payload yidaPayload
	if err := json.Unmarshal(trimmed, &payload); err != nil {
		return yidaProjectionError(base, "invalid_payload")
	}
	if strings.TrimSpace(payload.BizID) == "" {
		return yidaProjectionError(base, "missing_required_field:biz_id")
	}
	if payload.EventTime == nil {
		return yidaProjectionError(base, "missing_required_field:event_time")
	}
	if *payload.EventTime <= 0 {
		return yidaProjectionError(base, "invalid_field_value:event_time")
	}
	if payload.Body == nil {
		return yidaProjectionError(base, "missing_required_field:body")
	}
	var bodyEventID string
	if reason := decodeYidaBodyString(payload.Body, yidaBodyField{"eventId", "body.eventId", &bodyEventID, true}); reason != "" {
		return yidaProjectionError(base, reason)
	}
	if bodyEventID != payload.BizID {
		return yidaProjectionError(base, "invalid_field_value:body.eventId")
	}
	out := yidaEventOutput{baseEventOutput: base, BizID: payload.BizID, EventTime: *payload.EventTime}
	for _, field := range out.bodyFields() {
		if reason := decodeYidaBodyString(payload.Body, field); reason != "" {
			return yidaProjectionError(base, reason)
		}
	}
	if yidaTaskEnded(base.Type) {
		var finishTime *int64
		if value, ok := payload.Body["finishTime"]; ok {
			if err := json.Unmarshal(value, &finishTime); err != nil {
				return yidaProjectionError(base, "invalid_field_type:finish_time")
			}
		}
		if finishTime == nil {
			return yidaProjectionError(base, "missing_required_field:finish_time")
		}
		if *finishTime <= 0 {
			return yidaProjectionError(base, "invalid_field_value:finish_time")
		}
		out.FinishTime = *finishTime
	}
	return out, nil
}

func decodeYidaBodyString(body map[string]json.RawMessage, field yidaBodyField) string {
	if value, ok := body[field.wireName]; ok {
		if err := json.Unmarshal(value, field.target); err != nil {
			return "invalid_field_type:" + field.outputName
		}
	}
	if strings.TrimSpace(*field.target) != "" {
		return ""
	}
	if field.required {
		return "missing_required_field:" + field.outputName
	}
	*field.target = ""
	return ""
}

func yidaOutputSchema(eventKey string) map[string]any {
	schema := schemaForStruct(reflect.TypeFor[baseEventOutput]())
	properties := schema["properties"].(map[string]any)
	properties["type"].(map[string]any)["enum"] = []string{eventKey}
	properties["event_id"].(map[string]any)["description"] = "平台投递事件 ID；业务去重使用 biz_id"
	properties["timestamp"].(map[string]any)["description"] = "平台投递时间；业务排序使用 event_time"
	errorProperties := schemaForStruct(reflect.TypeFor[yidaProjectionErrorOutput]())["properties"].(map[string]any)
	properties["projection_error"] = errorProperties["projection_error"]
	failureProperties := cloneMap(properties)
	outputProperties := schemaForStruct(reflect.TypeFor[yidaEventOutput]())["properties"].(map[string]any)
	outputProperties["event_time"].(map[string]any)["minimum"] = 1
	outputProperties["finish_time"].(map[string]any)["minimum"] = 1
	successRequired := []string{"biz_id", "event_time"}
	for _, name := range successRequired {
		properties[name] = outputProperties[name]
	}
	out := yidaEventOutput{baseEventOutput: baseEventOutput{Type: eventKey}}
	for _, field := range out.bodyFields() {
		properties[field.outputName] = outputProperties[field.outputName]
		if field.required {
			successRequired = append(successRequired, field.outputName)
		}
	}
	if yidaTaskEnded(eventKey) {
		properties["finish_time"] = outputProperties["finish_time"]
		successRequired = append(successRequired, "finish_time")
	}
	schema["required"] = []string{"type", "event_id", "timestamp", "subscribe_id"}
	schema["additionalProperties"] = false
	schema["oneOf"] = []map[string]any{
		{"required": successRequired, "not": map[string]any{"required": []string{"projection_error"}}},
		{"required": []string{"projection_error"}, "properties": failureProperties, "additionalProperties": false},
	}
	return schema
}
