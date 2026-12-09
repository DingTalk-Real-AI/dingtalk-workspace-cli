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
	"reflect"
)

// AITable event schemas are generated from the same public types as consume.
// Per-key narrowing only supplies discriminator/action constraints, never a
// second handwritten copy of the object fields.
func aitableDraftOutputSchema(key string) map[string]any {
	schema := schemaForStruct(aitableOutputType(key))
	p := schema["properties"].(map[string]any)
	p["type"].(map[string]any)["enum"] = []string{key}
	p["schema_version"].(map[string]any)["enum"] = []string{"1.0"}
	data := p["data"].(map[string]any)
	fields := data["properties"].(map[string]any)
	object, action, _ := aitableEventParts(key)
	required := data["required"].([]string)
	for _, id := range []string{"recordId", "fieldId", "viewId"} {
		if id == object+"Id" {
			required = append(required, id)
		} else {
			delete(fields, id)
		}
	}
	if object != "record" || action != "updated" {
		delete(fields, "changedFieldIds")
	} else {
		required = append(required, "changedFieldIds")
	}
	scope := "object"
	if action == "created" {
		required = append(required, "creationType")
		delete(fields, "deleteMode")
		delete(fields, "changedProperties")
	} else if action == "deleted" {
		required = append(required, "deleteMode")
		delete(fields, "creationType")
		delete(fields, "changedProperties")
	} else {
		scope = "changed_properties"
		required = append(required, "changedProperties")
		fields["changedProperties"].(map[string]any)["minItems"] = 1
		fields["changedProperties"].(map[string]any)["uniqueItems"] = true
		delete(fields, "creationType")
		delete(fields, "deleteMode")
	}
	fields["snapshotScope"].(map[string]any)["enum"] = []string{scope}
	if object == "field" {
		for _, side := range []string{"before", "after"} {
			slot := fields[side].(map[string]any)["properties"].(map[string]any)
			snapshot := slot["value"].(map[string]any)["properties"].(map[string]any)
			snapshot["config"].(map[string]any)["type"] = []string{"object", "null"}
		}
	}
	data["required"] = required
	addAITableSlotSchemas(schema)
	return withAITableErrorSchema(schema)
}

func addAITableSlotSchemas(schema map[string]any) {
	properties, _ := schema["properties"].(map[string]any)
	if state, ok := properties["state"].(map[string]any); ok {
		state["enum"] = []string{"present", "unavailable", "redacted", "not_applicable"}
		schema["oneOf"] = []any{
			map[string]any{"properties": map[string]any{"state": map[string]any{"const": "present"}}, "required": []string{"value"}},
			map[string]any{"properties": map[string]any{"state": map[string]any{"enum": []string{"unavailable", "redacted", "not_applicable"}}}, "not": map[string]any{"required": []string{"value"}}},
		}
	}
	for _, property := range properties {
		addAITableSlotSchemas(property.(map[string]any))
	}
	if items, ok := schema["items"].(map[string]any); ok {
		addAITableSlotSchemas(items)
	}
}

func withAITableErrorSchema(success map[string]any) map[string]any {
	errorSchema := schemaForStruct(reflect.TypeOf(aitableProjectionErrorOutput{}))
	errorSchema["additionalProperties"] = false
	success["not"] = map[string]any{"required": []string{"projection_error"}}
	properties := map[string]any{}
	for name, property := range success["properties"].(map[string]any) {
		properties[name] = property
	}
	properties["projection_error"] = errorSchema["properties"].(map[string]any)["projection_error"]
	// In normal mode the successful frame type is event, but a failure's type
	// is its business event key. Keep constraints inside the respective branch.
	properties["type"] = map[string]any{"type": "string", "description": "正常为业务事件名；异常记录保留收到的路由名"}
	return map[string]any{"type": "object", "properties": properties, "oneOf": []any{success, errorSchema}}
}

func aitableDraftTransportSchema(key string) map[string]any {
	schema := transportEnvelopeSchema(key)
	schema["required"] = aitableTransportRequiredFields()
	// data is a JSON string on the wire. Its decoded schema documents the exact
	// body contract without pretending that transport data is an object.
	flat := aitableDraftOutputSchema(key)
	flatProperties := flat["oneOf"].([]any)[0].(map[string]any)["properties"].(map[string]any)
	bodyProperties := map[string]any{}
	bodyRequired := []string{}
	for _, pair := range [][2]string{{"schema_version", "schemaVersion"}, {"type", "eventKey"}, {"biz_id", "bizId"}, {"event_time", "occurredAt"}, {"tenant", "tenant"}, {"resource", "resource"}, {"actor", "actor"}, {"source", "source"}, {"detail", "detail"}, {"data", "data"}, {"correlation_id", "correlationId"}} {
		bodyProperties[pair[1]] = flatProperties[pair[0]]
		if pair[1] != "correlationId" {
			bodyRequired = append(bodyRequired, pair[1])
		}
	}
	body := map[string]any{"type": "object", "properties": bodyProperties, "required": bodyRequired}
	payload := map[string]any{"type": "object", "required": []string{"bizid", "event_time", "body"}, "properties": map[string]any{"bizid": map[string]any{"type": "string"}, "event_time": map[string]any{"type": "integer"}, "body": body}}
	decoded := map[string]any{"type": "object", "required": []string{"eventId", "eventKey", "occurredAtMs", "subId", "payload"}, "properties": map[string]any{"eventId": map[string]any{"type": "string"}, "eventKey": map[string]any{"type": "string", "const": key}, "occurredAtMs": map[string]any{"type": "integer"}, "subId": map[string]any{"type": "string"}, "payload": payload}}
	schema["properties"].(map[string]any)["data"].(map[string]any)["content_schema"] = decoded
	return withAITableErrorSchema(schema)
}
