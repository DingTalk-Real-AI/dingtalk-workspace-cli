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
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/event/transport"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/testseam"
	"github.com/santhosh-tekuri/jsonschema/v6"
)

func aitableFixtures(t *testing.T) []struct {
	Name string
	Body map[string]any
} {
	t.Helper()
	raw, err := os.ReadFile("testdata/aitable-events-v1.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct {
		Cases []struct {
			Name string
			Body map[string]any
		}
	}
	if err := json.Unmarshal(raw, &fixture); err != nil {
		t.Fatal(err)
	}
	if len(fixture.Cases) != 12 {
		t.Fatal("fixture must cover all 12 keys")
	}
	return fixture.Cases
}

func aitableTransport(t *testing.T, body map[string]any) transport.Event {
	t.Helper()
	raw, err := json.Marshal(map[string]any{"eventId": "event-example", "eventKey": body["eventKey"], "occurredAtMs": 1794787200123, "subId": "subscription-example", "payload": map[string]any{"bizid": body["bizId"], "event_time": body["occurredAt"], "uid": 20002, "orgId": 21001, "receivers": map[string]any{"uids": []int{20002}}, "body": body}})
	if err != nil {
		t.Fatal(err)
	}
	return transport.Event{Type: transport.FrameTypeEvent, EventID: "event-example", EventType: body["eventKey"].(string), EventBornTime: 1794787200123, SubscribeID: "subscription-example", Data: string(raw), Headers: map[string]string{"secret": "INTERNAL_CANARY"}}
}

func aitableJSON(t *testing.T, value any) map[string]any {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	var result map[string]any
	if err := json.Unmarshal(raw, &result); err != nil {
		t.Fatal(err)
	}
	return result
}

func assertAITableSchema(t *testing.T, schema map[string]any, value any) {
	t.Helper()
	compiler := jsonschema.NewCompiler()
	if err := compiler.AddResource("https://dws.test/aitable.json", aitableJSON(t, schema)); err != nil {
		t.Fatal(err)
	}
	compiled, err := compiler.Compile("https://dws.test/aitable.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := compiled.Validate(aitableJSON(t, value)); err != nil {
		t.Fatal(err)
	}
}

func TestCrossPlatformCoverageAITableEvents(t *testing.T) {
	catalog := Catalog("aitable", true, false)
	if len(catalog) != 15 {
		t.Fatalf("catalog: %d", len(catalog))
	}
	seen := map[string]bool{}
	for _, def := range Definitions() {
		if seen[def.EventKey] {
			t.Fatal("duplicate key", def.EventKey)
		}
		seen[def.EventKey] = true
	}
	if isAITableEvent("user_aitable_content_changed") || isAITableEvent("user_aitable_record_future") {
		t.Fatal("unreviewed event activated")
	}
	for _, fixture := range aitableFixtures(t) {
		t.Run(fixture.Name, func(t *testing.T) {
			key := fixture.Body["eventKey"].(string)
			if strings.HasSuffix(key, "_updated") {
				data := fixture.Body["data"].(map[string]any)
				if reflect.DeepEqual(data["before"], data["after"]) {
					t.Fatal("positive update fixture must describe a real change")
				}
			}
			def, ok := Lookup(key)
			if !ok || def.Category != "aitable" || !def.Public || def.Auth["identity"] != "user" {
				t.Fatal(def)
			}
			rule, param, err := BuildRuleParam(key, RuleOptions{})
			if err != nil || rule != "all" || param == nil {
				t.Fatalf("rule %q %#v %v", rule, param, err)
			}
			req := (&Client{}).buildCreateRequest(CreateSubscriptionRequest{EventKey: key, RuleType: rule, RuleParam: param})
			if req.FilterRule != "{}" || req.EventKey != key {
				t.Fatalf("request: %#v", req)
			}
			ev := aitableTransport(t, fixture.Body)
			for _, flatten := range []bool{false, true} {
				project := ProjectTransportOutput
				if flatten {
					project = ProjectOutput
				}
				output, err := project(ev)
				if err != nil {
					t.Fatal(err)
				}
				fields := aitableJSON(t, output)
				if flatten {
					if fields["type"] != key || fields["schema_version"] != "1.0" || fields["biz_id"] != fixture.Body["bizId"] || fields["event_time"] != fixture.Body["occurredAt"] {
						t.Fatal(fields)
					}
					for _, name := range []string{"tenant", "resource", "actor", "source", "detail", "data"} {
						if !reflect.DeepEqual(fields[name], fixture.Body[name]) {
							t.Fatalf("%s changed: %#v", name, fields[name])
						}
					}
				} else {
					var decoded map[string]any
					if err := json.Unmarshal([]byte(fields["data"].(string)), &decoded); err != nil {
						t.Fatal(err)
					}
					body := decoded["payload"].(map[string]any)["body"].(map[string]any)
					if !reflect.DeepEqual(body, fixture.Body) {
						t.Fatalf("body changed: %#v", body)
					}
					content := aitableTransportSchema(key)["properties"].(map[string]any)["data"].(map[string]any)["content_schema"].(map[string]any)
					assertAITableSchema(t, content, decoded)
				}
				raw, _ := json.Marshal(fields)
				for _, forbidden := range []string{"INTERNAL_CANARY", `\"uid\"`, `\"orgId\"`, "receivers"} {
					if strings.Contains(string(raw), forbidden) {
						t.Fatal("internal transport leaked")
					}
				}
				assertAITableSchema(t, BuildSchemaDocumentForMode(def, flatten).Schema, output)
			}
		})
	}
}

func TestCrossPlatformCoverageAITableDashboardDraftIsExplicitlyUnsupported(t *testing.T) {
	body := aitableJSON(t, aitableFixtures(t)[0].Body)
	body["eventKey"] = EventAITableDashboardCreated
	ev := aitableTransport(t, body)
	for _, flatten := range []bool{false, true} {
		project := ProjectTransportOutput
		if flatten {
			project = ProjectOutput
		}
		projected, err := project(ev)
		if err == nil || aitableJSON(t, projected)["projection_error"] != "unsupported_object:dashboard" {
			t.Fatalf("unexpected dashboard draft result: %v %v", projected, err)
		}
	}
}

func TestCrossPlatformCoverageAITableFailuresAreSafe(t *testing.T) {
	for _, fixture := range aitableFixtures(t) {
		mutations := map[string]func(map[string]any){
			"version":         func(b map[string]any) { b["schemaVersion"] = "2.0" },
			"numeric-version": func(b map[string]any) { b["schemaVersion"] = 1 },
			"key-conflict":    func(b map[string]any) { b["eventKey"] = EventAITableRecordDeleted },
			"missing-biz":     func(b map[string]any) { delete(b, "bizId") },
			"missing-time":    func(b map[string]any) { delete(b, "occurredAt") },
			"negative-time":   func(b map[string]any) { b["occurredAt"] = -1 },
			"missing-data":    func(b map[string]any) { delete(b, "data") },
			"resource":        func(b map[string]any) { b["resource"] = map[string]any{"type": "aitable"} },
			"actor": func(b map[string]any) {
				b["actor"] = map[string]any{"type": "user", "idType": "uid", "id": "PRIVATE_CANARY"}
			},
			"tenant": func(b map[string]any) { b["tenant"] = map[string]any{"type": "organization"} },
			"source": func(b map[string]any) { b["source"].(map[string]any)["version"].(map[string]any)["end"] = "1" },
			"detail": func(b map[string]any) { b["detail"].(map[string]any)["status"] = "partial" },
			"id":     func(b map[string]any) { b["data"].(map[string]any)["tableId"] = 123 },
			"slot": func(b map[string]any) {
				b["data"].(map[string]any)["before"] = map[string]any{"state": "redacted", "value": nil}
			},
			"scope": func(b map[string]any) { b["data"].(map[string]any)["snapshotScope"] = "future" },
		}
		for name, mutate := range mutations {
			if name == "key-conflict" && fixture.Body["eventKey"] == EventAITableRecordDeleted {
				continue
			}
			t.Run(fixture.Name+"/"+name, func(t *testing.T) {
				body := aitableJSON(t, fixture.Body)
				ev := aitableTransport(t, body)
				mutate(body)
				// Keep original envelope identity to test body/envelope conflicts.
				var decoded map[string]any
				_ = json.Unmarshal([]byte(ev.Data), &decoded)
				decoded["payload"].(map[string]any)["body"] = body
				raw, _ := json.Marshal(decoded)
				ev.Data = string(raw)
				assertAITableFailure(t, ev)
			})
		}
	}
	for _, raw := range []string{"PRIVATE_CANARY", "null", `{}`, `{"payload":null}`, `{"payload":{"body":{}}}`} {
		assertAITableFailure(t, transport.Event{EventType: EventAITableTableUpdated, Data: raw})
	}
	for _, field := range []string{"eventKey", "bizid", "event_time", "subId", "eventId"} {
		ev := aitableTransport(t, aitableFixtures(t)[10].Body)
		var decoded map[string]any
		_ = json.Unmarshal([]byte(ev.Data), &decoded)
		if oneOf(field, "bizid", "event_time") {
			if field == "event_time" {
				decoded["payload"].(map[string]any)[field] = 1
			} else {
				decoded["payload"].(map[string]any)[field] = "PRIVATE_CANARY"
			}
		} else {
			decoded[field] = "PRIVATE_CANARY"
		}
		raw, _ := json.Marshal(decoded)
		ev.Data = string(raw)
		assertAITableFailure(t, ev)
	}
}

func assertAITableFailure(t *testing.T, ev transport.Event) {
	t.Helper()
	for _, projector := range []func(transport.Event) (any, error){ProjectOutput, ProjectTransportOutput} {
		got, err := projector(ev)
		if err == nil {
			t.Fatal("accepted invalid event")
		}
		fields := aitableJSON(t, got)
		if len(fields) != 5 || fields["projection_error"] == "" {
			t.Fatal(fields)
		}
		for _, key := range []string{"payload", "data", "resource", "biz_id", "tenant", "actor"} {
			if _, ok := fields[key]; ok {
				t.Fatal("business fallback", fields)
			}
		}
		if strings.Contains(err.Error(), "PRIVATE_CANARY") {
			t.Fatal("error contains payload")
		}
		def, _ := Lookup(ev.EventType)
		key := ev.EventType
		if !isAITableEvent(key) {
			data, _ := decodePersonalEventData(ev.Data)
			key = aitableBodyEventKey(data.Payload)
			def, _ = Lookup(key)
		}
		if isAITableEvent(key) {
			assertAITableSchema(t, BuildSchemaDocumentForMode(def, reflect.ValueOf(projector).Pointer() == reflect.ValueOf(ProjectOutput).Pointer()).Schema, got)
		}
	}
}

func TestCrossPlatformCoverageAITableValueSemantics(t *testing.T) {
	body := aitableFixtures(t)[1].Body
	data := body["data"].(map[string]any)
	for _, state := range []string{"present", "unavailable", "redacted"} {
		for _, value := range []any{nil, []any{}, "", 9007199254740992.0} {
			copy := aitableJSON(t, body)
			for _, side := range []string{"before", "after"} {
				cells := copy["data"].(map[string]any)[side].(map[string]any)["value"].(map[string]any)["cells"].([]any)
				slot := map[string]any{"state": state}
				if state == "present" {
					slot["value"] = value
				}
				cells[0].(map[string]any)["value"] = slot
			}
			if _, err := ProjectOutput(aitableTransport(t, copy)); err != nil {
				t.Fatal(err)
			}
		}
	}
	data["changedProperties"] = []string{"position"}
	data["changedFieldIds"] = []string{}
	data["before"] = map[string]any{"state": "present", "value": map[string]any{"position": "a"}}
	data["after"] = map[string]any{"state": "present", "value": map[string]any{"position": "b"}}
	body["tenant"] = map[string]any{"type": "personal"}
	body["actor"] = map[string]any{"type": "unknown"}
	body["correlationId"] = "cause-example"
	if _, err := ProjectOutput(aitableTransport(t, body)); err != nil {
		t.Fatal(err)
	}
	data["changedFieldIds"] = []string{"bad"}
	assertAITableFailure(t, aitableTransport(t, body))
	data["changedFieldIds"] = []string{}
	data["changedProperties"] = []string{"position", "position"}
	assertAITableFailure(t, aitableTransport(t, body))
}

func TestCrossPlatformCoverageAITableSharedNegativeFixtures(t *testing.T) {
	raw, err := os.ReadFile("testdata/aitable-events-v1.json")
	if err != nil {
		t.Fatal(err)
	}
	var shared struct {
		NegativeCases []struct {
			Name   string
			Path   []string
			Remove bool
			Value  any
		} `json:"negative_cases"`
	}
	if err := json.Unmarshal(raw, &shared); err != nil {
		t.Fatal(err)
	}
	if len(shared.NegativeCases) != 17 {
		t.Fatal("missing shared negative fixtures")
	}
	for _, fixture := range aitableFixtures(t) {
		for _, mutation := range shared.NegativeCases {
			t.Run(fixture.Name+"/"+mutation.Name, func(t *testing.T) {
				body := aitableJSON(t, fixture.Body)
				ev := aitableTransport(t, body)
				target := body
				for _, name := range mutation.Path[:len(mutation.Path)-1] {
					target = target[name].(map[string]any)
				}
				name := mutation.Path[len(mutation.Path)-1]
				if mutation.Remove {
					delete(target, name)
				} else {
					target[name] = mutation.Value
				}
				var decoded map[string]any
				_ = json.Unmarshal([]byte(ev.Data), &decoded)
				decoded["payload"].(map[string]any)["body"] = body
				encoded, _ := json.Marshal(decoded)
				ev.Data = string(encoded)
				assertAITableFailure(t, ev)
			})
		}
	}
}

func TestCrossPlatformCoverageAITablePublicProjectionBoundaries(t *testing.T) {
	body := aitableFixtures(t)[1].Body
	ev := aitableTransport(t, body)
	ev.Seq = 42
	ev.ReceivedAtUnixMS = 1794787200200
	got, err := ProjectTransportOutput(ev)
	if err != nil {
		t.Fatal(err)
	}
	safe := got.(transport.Event)
	if safe.Seq != 42 || safe.ReceivedAtUnixMS != ev.ReceivedAtUnixMS || safe.Headers != nil {
		t.Fatal("transport metadata changed")
	}
	// Opaque public JSON numbers bypass float64 decoding in both modes.
	ev.Data = strings.ReplaceAll(ev.Data, `"示例"`, `9007199254740993`)
	for _, projector := range []func(transport.Event) (any, error){ProjectOutput, ProjectTransportOutput} {
		got, err := projector(ev)
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := json.Marshal(got)
		if !strings.Contains(string(raw), "9007199254740993") || strings.Contains(string(raw), "9007199254740992") {
			t.Fatal("numeric public value lost precision")
		}
	}
	ev.EventType = ""
	if _, err := ProjectOutput(ev); err != nil {
		t.Fatal(err)
	}
	ev.EventType = EventMention
	assertAITableFailure(t, ev)
	// Two corrupt routing keys still cannot turn an official body into a raw
	// generic application event.
	ev = aitableTransport(t, body)
	var misrouted map[string]any
	_ = json.Unmarshal([]byte(ev.Data), &misrouted)
	misrouted["eventKey"] = "app_wrong_route"
	encoded, _ := json.Marshal(misrouted)
	ev.EventType = "app_wrong_route"
	ev.Data = string(encoded)
	assertAITableFailure(t, ev)
	delete(misrouted, "eventKey")
	encoded, _ = json.Marshal(misrouted)
	ev.EventType = ""
	ev.Data = string(encoded)
	if _, err := ProjectOutput(ev); err != nil {
		t.Fatal(err)
	}
	// A generic application's unrelated body field is not a second event identity.
	unrelated := transport.Event{EventType: "app_unrelated", Data: `{"eventKey":"app_unrelated","payload":{"body":{"eventKey":"user_aitable_record_updated"}}}`}
	if _, err := ProjectOutput(unrelated); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"bizid", "event_time"} {
		ev = aitableTransport(t, body)
		var decoded map[string]any
		_ = json.Unmarshal([]byte(ev.Data), &decoded)
		decoded["payload"].(map[string]any)[name] = nil
		raw, _ := json.Marshal(decoded)
		ev.Data = string(raw)
		assertAITableFailure(t, ev)
	}
	ev = aitableTransport(t, body)
	testseam.Swap(t, &marshalPersonalTransportData, func(any) ([]byte, error) { return nil, errors.New("PRIVATE_CANARY") })
	got, err = ProjectTransportOutput(ev)
	if err == nil || strings.Contains(err.Error(), "PRIVATE_CANARY") || aitableJSON(t, got)["projection_error"] != "invalid_payload" {
		t.Fatal("encoder failure leaked raw payload")
	}
}

func TestCrossPlatformCoverageAITableSnapshotAndIdentityBoundaries(t *testing.T) {
	base := aitableFixtures(t)[1].Body
	mutations := map[string]func(map[string]any, map[string]any){
		"missing-record-id": func(_ map[string]any, d map[string]any) { delete(d, "recordId") },
		"foreign-id":        func(_ map[string]any, d map[string]any) { d["fieldId"] = "foreign-field" },
		"unknown-slot":      func(_ map[string]any, d map[string]any) { d["before"].(map[string]any)["state"] = "future" },
		"extra-snapshot-property": func(_ map[string]any, d map[string]any) {
			d["after"].(map[string]any)["value"].(map[string]any)["position"] = "a"
		},
		"wrong-snapshot-property": func(_ map[string]any, d map[string]any) {
			d["after"].(map[string]any)["value"] = map[string]any{"position": "a"}
		},
		"empty-field-id":     func(_ map[string]any, d map[string]any) { d["changedFieldIds"] = []string{"fld_text", " "} },
		"duplicate-field-id": func(_ map[string]any, d map[string]any) { d["changedFieldIds"] = []string{"fld_text", "fld_text"} },
		"wrong-field-set":    func(_ map[string]any, d map[string]any) { d["changedFieldIds"] = []string{"fld_text", "other-field"} },
		"wrong-field-count":  func(_ map[string]any, d map[string]any) { d["changedFieldIds"] = []string{"fld_text"} },
		"empty-cell-type": func(_ map[string]any, d map[string]any) {
			d["after"].(map[string]any)["value"].(map[string]any)["cells"].([]any)[0].(map[string]any)["fieldType"] = ""
		},
		"duplicate-cell": func(_ map[string]any, d map[string]any) {
			d["after"].(map[string]any)["value"].(map[string]any)["cells"].([]any)[1].(map[string]any)["fieldId"] = "fld_text"
		},
		"invalid-cell-state": func(_ map[string]any, d map[string]any) {
			d["after"].(map[string]any)["value"].(map[string]any)["cells"].([]any)[0].(map[string]any)["value"].(map[string]any)["state"] = "redacted"
		},
		"empty-reason": func(b map[string]any, _ map[string]any) { b["detail"].(map[string]any)["reasons"] = []string{" "} },
	}
	for name, mutate := range mutations {
		t.Run(name, func(t *testing.T) {
			body := aitableJSON(t, base)
			mutate(body, body["data"].(map[string]any))
			assertAITableFailure(t, aitableTransport(t, body))
		})
	}
	for _, index := range []int{0, 3} {
		body := aitableFixtures(t)[index].Body
		d := body["data"].(map[string]any)
		d["after"].(map[string]any)["value"] = map[string]any{}
		assertAITableFailure(t, aitableTransport(t, body))
	}
	body := aitableFixtures(t)[3].Body
	d := body["data"].(map[string]any)
	d["creationType"] = "unknown"
	assertAITableFailure(t, aitableTransport(t, body))
	body["detail"].(map[string]any)["status"] = "partial"
	body["detail"].(map[string]any)["reasons"] = []string{"source_no_lifecycle_history"}
	body["actor"] = map[string]any{"type": "application", "idType": "app_id", "id": "app_example"}
	body["source"].(map[string]any)["system"] = "notable_core"
	body["source"].(map[string]any)["version"].(map[string]any)["domain"] = "core_data_version"
	if _, err := ProjectOutput(aitableTransport(t, body)); err != nil {
		t.Fatal(err)
	}
	body = aitableFixtures(t)[0].Body
	d = body["data"].(map[string]any)
	d["creationType"] = "restored"
	d["after"].(map[string]any)["value"] = map[string]any{"cells": []any{}}
	if _, err := ProjectOutput(aitableTransport(t, body)); err != nil {
		t.Fatal(err)
	}
	body = aitableFixtures(t)[1].Body
	d = body["data"].(map[string]any)
	d["before"] = map[string]any{"state": "unavailable"}
	d["after"] = map[string]any{"state": "redacted"}
	body["detail"].(map[string]any)["status"] = "partial"
	body["detail"].(map[string]any)["reasons"] = []string{"permission_filtered"}
	if _, err := ProjectOutput(aitableTransport(t, body)); err != nil {
		t.Fatal(err)
	}
}

func TestCrossPlatformCoverageAITableMalformedEnvelopeDoesNotLeak(t *testing.T) {
	for _, field := range []string{"eventId", "occurredAtMs", "subId"} {
		ev := aitableTransport(t, aitableFixtures(t)[1].Body)
		var data map[string]any
		_ = json.Unmarshal([]byte(ev.Data), &data)
		data[field] = map[string]any{"invalid": true}
		raw, _ := json.Marshal(data)
		ev.Data, ev.EventType = string(raw), "app_wrong_route"
		assertAITableFailure(t, ev)
		// A quoted gateway envelope must preserve the same safe failure.
		quoted, _ := json.Marshal(ev.Data)
		ev.Data = string(quoted)
		assertAITableFailure(t, ev)
		data["eventKey"] = "app_wrong_route"
		raw, _ = json.Marshal(data)
		ev.Data = string(raw)
		assertAITableFailure(t, ev)
	}
	if isAITableRawEventData("not json") || isAITableRawEventData(`{"eventKey":"app_other"}`) {
		t.Fatal("unrelated identity classified as aitable")
	}
}

func TestCrossPlatformCoverageAITableFieldConfigPublicShape(t *testing.T) {
	for _, value := range []any{42, true, "invalid", []any{}} {
		body := aitableFixtures(t)[3].Body
		body["data"].(map[string]any)["after"].(map[string]any)["value"].(map[string]any)["config"] = value
		assertAITableFailure(t, aitableTransport(t, body))
	}
	for _, value := range []any{nil, map[string]any{"formatter": "INT"}} {
		body := aitableFixtures(t)[3].Body
		body["data"].(map[string]any)["after"].(map[string]any)["value"].(map[string]any)["config"] = value
		got, err := ProjectOutput(aitableTransport(t, body))
		if err != nil {
			t.Fatal(err)
		}
		assertAITableSchema(t, aitableOutputSchema(EventAITableFieldCreated), got)
	}
}
