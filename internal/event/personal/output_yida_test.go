// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//     http://www.apache.org/licenses/LICENSE-2.0
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package personal

import (
	"encoding/json"
	"maps"
	"reflect"
	"slices"
	"testing"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/event/transport"
)

type yidaProjectionTestCase struct {
	eventKey string
	fields   map[string]any
	optional []string
}

var yidaProjectionTestCases = []yidaProjectionTestCase{
	{EventYidaApprovalTaskCreated, map[string]any{
		"process_instance_id": "process-fixture", "task_id": "task-fixture", "form_inst_id": "form-record-fixture",
	}, []string{"form_inst_id"}},
	{EventYidaApprovalTaskFinished, map[string]any{
		"process_instance_id": "process-fixture", "task_id": "task-fixture", "form_inst_id": "form-record-fixture",
		"status": "COMPLETED", "result": "agree", "finish_time": 1002,
	}, []string{"form_inst_id", "status", "result"}},
	{EventYidaApprovalTaskRedirected, map[string]any{
		"process_instance_id": "process-fixture", "task_id": "task-fixture", "form_inst_id": "form-record-fixture",
		"status": "REDIRECTED", "finish_time": 1002,
	}, []string{"form_inst_id", "status"}},
	{EventYidaApprovalInstanceStarted, map[string]any{
		"process_instance_id": "process-fixture", "process_code": "process-code-fixture",
		"form_inst_id": "form-record-fixture", "status": "RUNNING",
	}, []string{"form_inst_id", "status"}},
	{EventYidaApprovalInstanceCC, map[string]any{
		"process_instance_id": "process-fixture", "process_code": "process-code-fixture", "form_inst_id": "form-record-fixture",
		"activity_id": "activity-fixture", "activity_instance_id": "activity-instance-fixture",
	}, []string{"form_inst_id", "activity_id", "activity_instance_id"}},
	{EventYidaApprovalInstanceFinished, map[string]any{
		"process_instance_id": "process-fixture", "process_code": "process-code-fixture",
		"form_inst_id": "form-record-fixture", "status": "COMPLETED", "result": "agree",
	}, []string{"form_inst_id", "status", "result"}},
	{EventYidaFormRecordCreated, map[string]any{"form_inst_id": "form-record-fixture"}, nil},
	{EventYidaFormRecordEdited, map[string]any{"form_inst_id": "form-record-fixture"}, nil},
	{EventYidaFormRecordDeleted, map[string]any{"form_inst_id": "form-record-fixture"}, nil},
	{EventYidaFormRecordCommented, map[string]any{"form_inst_id": "form-record-fixture", "comment_id": "comment-fixture"}, nil},
}

var yidaFixtureWireNames = map[string]string{
	"process_instance_id":  "processInstanceId",
	"process_code":         "processCode",
	"task_id":              "taskId",
	"form_inst_id":         "formInstId",
	"activity_id":          "activityId",
	"activity_instance_id": "activityInstanceId",
	"comment_id":           "commentId",
	"status":               "status",
	"result":               "result",
	"finish_time":          "finishTime",
}

func yidaFixtureBody(fields map[string]any) map[string]any {
	body := map[string]any{
		"eventId": "biz-fixture", "corpId": "corp-fixture", "appType": "app-fixture", "formUuid": "form-fixture",
		"title": "unrelated fixture title", "values": map[string]any{"input": "unrelated fixture value"},
	}
	for name, wireName := range yidaFixtureWireNames {
		if value, ok := fields[name]; ok {
			body[wireName] = value
		} else {
			body[wireName] = []string{"unrelated malformed field"}
		}
	}
	return body
}

func yidaFixturePayload(body map[string]any) map[string]any {
	return map[string]any{
		"bizid": "biz-fixture", "event_time": 1001, "body": body,
		"receivers": map[string]any{"scopes": []any{map[string]any{"type": "UID", "uids": []int{1}}}}, "uid": 1, "orgId": 2,
	}
}

func yidaFixtureEvent(t *testing.T, outerKey, innerKey string, payload any) transport.Event {
	t.Helper()
	data := yidaFixtureJSON(t, map[string]any{
		"eventId": "platform-fixture", "eventKey": innerKey, "subId": "inner-sub-fixture", "occurredAtMs": 2001, "payload": payload,
	})
	return transport.Event{
		EventType: outerKey, EventID: "outer-fixture", EventBornTime: 3001, SubscribeID: "outer-sub-fixture", Data: data,
		Headers: map[string]string{"internal": "unrelated fixture header"},
	}
}

func yidaFixtureJSON(t *testing.T, value any) string {
	t.Helper()
	encoded, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return string(encoded)
}

func assertYidaFixtureJSON(t *testing.T, got any, want map[string]any) {
	t.Helper()
	gotJSON := yidaFixtureJSON(t, got)
	var gotMap map[string]any
	if err := json.Unmarshal([]byte(gotJSON), &gotMap); err != nil {
		t.Fatal(err)
	}
	if wantJSON := yidaFixtureJSON(t, want); yidaFixtureJSON(t, gotMap) != wantJSON {
		t.Fatalf("projected JSON = %s, want %s", gotJSON, wantJSON)
	}
}

func TestCrossPlatformCoverageYidaProjectOutput(t *testing.T) {
	for _, test := range yidaProjectionTestCases {
		t.Run(test.eventKey, func(t *testing.T) {
			ev := yidaFixtureEvent(t, test.eventKey, test.eventKey, yidaFixturePayload(yidaFixtureBody(test.fields)))
			got, err := ProjectOutput(ev)
			if err != nil {
				t.Fatalf("ProjectOutput() error = %v", err)
			}
			if _, ok := got.(yidaEventOutput); !ok {
				t.Fatalf("ProjectOutput() type = %T, want yidaEventOutput", got)
			}
			want := map[string]any{
				"type": test.eventKey, "event_id": "platform-fixture", "timestamp": 2001, "subscribe_id": "outer-sub-fixture",
				"biz_id": "biz-fixture", "event_time": 1001, "corp_id": "corp-fixture", "app_type": "app-fixture", "form_uuid": "form-fixture",
			}
			maps.Copy(want, test.fields)
			assertYidaFixtureJSON(t, got, want)
		})
	}
}

func TestCrossPlatformCoverageYidaOptionalFieldsAndInnerEventKey(t *testing.T) {
	body := yidaFixtureBody(map[string]any{
		"process_instance_id": "process-fixture", "process_code": "process-code-fixture", "form_inst_id": nil,
		"activity_id": "", "activity_instance_id": "  ",
	})
	ev := yidaFixtureEvent(t, "", EventYidaApprovalInstanceCC, yidaFixturePayload(body))
	got, err := ProjectOutput(ev)
	if err != nil {
		t.Fatalf("ProjectOutput() error = %v", err)
	}
	assertYidaFixtureJSON(t, got, map[string]any{
		"type": EventYidaApprovalInstanceCC, "event_id": "platform-fixture", "timestamp": 2001, "subscribe_id": "outer-sub-fixture",
		"biz_id": "biz-fixture", "event_time": 1001, "corp_id": "corp-fixture", "app_type": "app-fixture", "form_uuid": "form-fixture",
		"process_instance_id": "process-fixture", "process_code": "process-code-fixture",
	})
}

func TestCrossPlatformCoverageYidaInvalidOutput(t *testing.T) {
	const eventKey = EventYidaApprovalTaskFinished
	for _, test := range []struct {
		name   string
		mutate func(map[string]any, map[string]any)
		reason string
	}{
		{"missing bizid", func(payload, _ map[string]any) { delete(payload, "bizid") }, "missing_required_field:biz_id"},
		{"missing event time", func(payload, _ map[string]any) { delete(payload, "event_time") }, "missing_required_field:event_time"},
		{"negative event time", func(payload, _ map[string]any) { payload["event_time"] = -1 }, "invalid_field_value:event_time"},
		{"invalid event time", func(payload, _ map[string]any) { payload["event_time"] = "unrelated fixture value" }, "invalid_payload"},
		{"null body", func(payload, _ map[string]any) { payload["body"] = nil }, "missing_required_field:body"},
		{"nonobject body", func(payload, _ map[string]any) { payload["body"] = []any{} }, "invalid_payload"},
		{"missing business event id", func(_, body map[string]any) { delete(body, "eventId") }, "missing_required_field:body.eventId"},
		{"mismatching business event id", func(_, body map[string]any) { body["eventId"] = "unrelated fixture value" }, "invalid_field_value:body.eventId"},
		{"recipient org cannot replace corp", func(_, body map[string]any) { delete(body, "corpId") }, "missing_required_field:corp_id"},
		{"missing process ID", func(_, body map[string]any) { delete(body, "processInstanceId") }, "missing_required_field:process_instance_id"},
		{"invalid task ID", func(_, body map[string]any) { body["taskId"] = map[string]any{"input": "unrelated fixture value"} }, "invalid_field_type:task_id"},
		{"invalid status", func(_, body map[string]any) { body["status"] = 123 }, "invalid_field_type:status"},
		{"missing finish time", func(_, body map[string]any) { delete(body, "finishTime") }, "missing_required_field:finish_time"},
		{"zero finish time", func(_, body map[string]any) { body["finishTime"] = 0 }, "invalid_field_value:finish_time"},
		{"noninteger finish time", func(_, body map[string]any) { body["finishTime"] = 1.5 }, "invalid_field_type:finish_time"},
	} {
		t.Run(test.name, func(t *testing.T) {
			body := yidaFixtureBody(map[string]any{
				"process_instance_id": "process-fixture", "task_id": "task-fixture", "form_inst_id": "form-record-fixture",
				"status": "COMPLETED", "result": "agree", "finish_time": 1002,
			})
			payload := yidaFixturePayload(body)
			test.mutate(payload, body)
			ev := yidaFixtureEvent(t, eventKey, eventKey, payload)
			got, err := ProjectOutput(ev)
			if err == nil || err.Error() != "project personal YiDA event: "+test.reason {
				t.Fatalf("ProjectOutput() error = %v, want safe reason %q", err, test.reason)
			}
			assertYidaFixtureJSON(t, got, map[string]any{
				"type": eventKey, "event_id": "platform-fixture", "timestamp": 2001, "subscribe_id": "outer-sub-fixture",
				"projection_error": test.reason,
			})
		})
	}
}

func TestCrossPlatformCoverageYidaMissingPayload(t *testing.T) {
	const key = EventYidaFormRecordCreated
	for _, data := range []string{`{"eventId":"stream-id"}`, `{"eventId":"stream-id","payload":null}`} {
		ev := transport.Event{EventType: key, EventID: "stream-id", SubscribeID: "sub", EventBornTime: 1001, Data: data}
		got, err := ProjectOutput(ev)
		if err == nil {
			t.Fatal("expected missing payload error")
		}
		assertYidaFixtureJSON(t, got, map[string]any{
			"type": key, "event_id": "stream-id", "timestamp": 1001, "subscribe_id": "sub", "projection_error": "missing_payload",
		})
	}
}

func TestCrossPlatformCoverageYidaInvalidEnvelope(t *testing.T) {
	const key = EventYidaFormRecordCreated
	payload := yidaFixturePayload(yidaFixtureBody(map[string]any{"form_inst_id": "form-record-fixture"}))
	for _, test := range []struct {
		name, outerKey, innerKey, reason string
	}{
		{"different YiDA keys", key, EventYidaFormRecordDeleted, "event_key_mismatch"},
		{"different outer key", "test_application_callback", key, "event_key_mismatch"},
		{"different inner key", key, "test_application_callback", "event_key_mismatch"},
	} {
		t.Run(test.name, func(t *testing.T) {
			got, err := ProjectOutput(yidaFixtureEvent(t, test.outerKey, test.innerKey, payload))
			if err == nil {
				t.Fatal("ProjectOutput() succeeded on a mismatched envelope")
			}
			assertYidaFixtureJSON(t, got, map[string]any{
				"type": key, "event_id": "platform-fixture", "timestamp": 2001, "subscribe_id": "outer-sub-fixture",
				"projection_error": test.reason,
			})
		})
	}
	ev := yidaFixtureEvent(t, key, key, payload)
	ev.Data = `{"invalid": "unrelated fixture data"`
	got, err := ProjectOutput(ev)
	if err == nil || err.Error() != "project personal YiDA event: invalid_data" {
		t.Fatalf("ProjectOutput() error = %v, want safe reason invalid_data", err)
	}
	assertYidaFixtureJSON(t, got, map[string]any{
		"type": key, "event_id": "outer-fixture", "timestamp": 3001, "subscribe_id": "outer-sub-fixture",
		"projection_error": "invalid_data",
	})
}

func TestCrossPlatformCoverageYidaOutputSchema(t *testing.T) {
	for _, test := range yidaProjectionTestCases {
		t.Run(test.eventKey, func(t *testing.T) {
			definition, ok := Lookup(test.eventKey)
			if !ok {
				t.Fatalf("Lookup(%q) did not return a definition", test.eventKey)
			}
			doc := BuildSchemaDocumentForMode(definition, true)
			if doc.JQRootPath != "." || doc.Schema["additionalProperties"] != false {
				t.Fatalf("unexpected flattened Schema: %#v", doc)
			}
			properties := doc.Schema["properties"].(map[string]any)
			if got := properties["type"].(map[string]any)["enum"]; !reflect.DeepEqual(got, []string{test.eventKey}) {
				t.Fatalf("Schema event type enum = %#v, want %q", got, test.eventKey)
			}
			base := []string{"type", "event_id", "timestamp", "subscribe_id"}
			requiredBusiness := []string{"biz_id", "event_time", "corp_id", "app_type", "form_uuid"}
			wantProperties := []string{"projection_error"}
			wantProperties = append(wantProperties, base...)
			wantProperties = append(wantProperties, requiredBusiness...)
			for field := range test.fields {
				wantProperties = append(wantProperties, field)
				if !slices.Contains(test.optional, field) {
					requiredBusiness = append(requiredBusiness, field)
				}
			}
			if got := slices.Sorted(maps.Keys(properties)); !slices.Equal(got, slices.Sorted(slices.Values(wantProperties))) {
				t.Fatalf("Schema property names = %v, want %v", got, wantProperties)
			}
			for _, name := range []string{"event_time", "timestamp", "finish_time"} {
				property, ok := properties[name].(map[string]any)
				if ok && (property["type"] != "integer" || property["format"] != "timestamp_ms") {
					t.Fatalf("Schema timestamp %q = %#v", name, property)
				}
			}
			if got := doc.Schema["required"].([]string); !slices.Equal(got, base) {
				t.Fatalf("required metadata = %v, want %v", got, base)
			}
			branches := doc.Schema["oneOf"].([]map[string]any)
			if got := branches[0]["required"].([]string); !slices.Equal(slices.Sorted(slices.Values(got)), slices.Sorted(slices.Values(requiredBusiness))) {
				t.Fatalf("required business fields = %v, want %v", got, requiredBusiness)
			}
			if got := branches[1]["required"].([]string); !slices.Equal(got, []string{"projection_error"}) {
				t.Fatalf("required projection failure fields = %v, want projection_error", got)
			}
			failureFields := slices.Sorted(maps.Keys(branches[1]["properties"].(map[string]any)))
			if want := slices.Sorted(slices.Values(append(base, "projection_error"))); !slices.Equal(failureFields, want) || branches[1]["additionalProperties"] != false {
				t.Fatalf("projection failure fields = %v, want only %v", failureFields, want)
			}
		})
	}
}
