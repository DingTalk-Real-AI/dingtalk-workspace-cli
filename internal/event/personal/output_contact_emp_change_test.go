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
	"strings"
	"testing"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/event/transport"
)

func personalContactEmpTitleChangeData() string {
	return `{
		"eventId":"contact-emp-title-event",
		"eventKey":"user_contact_emp_modify",
		"occurredAtMs":1763500000123,
		"subId":"contact-emp-sub",
		"payload":{
			"bizid":"contact_emp_100000001_staff-1_title_1763500000000",
			"event_time":1763500000000,
			"corpid":"ding-test-corp",
			"orgId":100000001,
			"uid":467340,
			"body":{
				"orgId":100000001,
				"targetUid":300,
				"staffId":"staff-1",
				"changedFields":["title"],
				"title":{"prev":"旧职位","curr":"新职位"},
				"occurTime":1763500000000
			}
		}
	}`
}

func personalContactEmpDeptChangeData() string {
	return `{
		"eventId":"contact-emp-dept-event",
		"eventKey":"user_contact_emp_modify",
		"occurredAtMs":1763500000456,
		"subId":"contact-emp-sub",
		"payload":{
			"bizid":"contact_emp_100000001_staff-1_dept_1763500000000",
			"event_time":1763500000000,
			"corpid":"ding-test-corp",
			"orgId":100000001,
			"uid":467340,
			"body":{
				"orgId":100000001,
				"targetUid":300,
				"staffId":"staff-1",
				"changedFields":["dept"],
				"dept":{"prevChains":[[1,2]],"curChains":[[1,3]]},
				"occurTime":1763500000000
			}
		}
	}`
}

func TestCrossPlatformCoverageProjectOutputContactEmpTitleChange(t *testing.T) {
	projected, err := ProjectOutput(transport.Event{
		EventID:       "outer-event",
		EventBornTime: 11,
		EventType:     EventContactEmpModify,
		SubscribeID:   "outer-sub",
		Data:          personalContactEmpTitleChangeData(),
	})
	if err != nil {
		t.Fatalf("ProjectOutput() error = %v", err)
	}
	want := ContactEmpChangeOutput{
		Type:          EventContactEmpModify,
		EventID:       "contact-emp-title-event",
		Timestamp:     1763500000123,
		SubscribeID:   "outer-sub",
		BizID:         "contact_emp_100000001_staff-1_title_1763500000000",
		CorpID:        "ding-test-corp",
		OrgID:         100000001,
		TargetUID:     300,
		StaffID:       "staff-1",
		ChangedFields: []string{"title"},
		Title:         &ContactEmpTitleChange{Prev: "旧职位", Curr: "新职位"},
		OccurTime:     1763500000000,
	}
	if !reflect.DeepEqual(projected, want) {
		t.Fatalf("ProjectOutput() = %#v, want %#v", projected, want)
	}
}

func TestCrossPlatformCoverageProjectOutputContactEmpDeptChange(t *testing.T) {
	projected, err := ProjectOutput(transport.Event{
		EventID:       "outer-event",
		EventBornTime: 11,
		EventType:     EventContactEmpModify,
		SubscribeID:   "outer-sub",
		Data:          personalContactEmpDeptChangeData(),
	})
	if err != nil {
		t.Fatalf("ProjectOutput() error = %v", err)
	}
	want := ContactEmpChangeOutput{
		Type:          EventContactEmpModify,
		EventID:       "contact-emp-dept-event",
		Timestamp:     1763500000456,
		SubscribeID:   "outer-sub",
		BizID:         "contact_emp_100000001_staff-1_dept_1763500000000",
		CorpID:        "ding-test-corp",
		OrgID:         100000001,
		TargetUID:     300,
		StaffID:       "staff-1",
		ChangedFields: []string{"dept"},
		Dept:          &ContactEmpDeptChange{PrevChains: [][]int64{{1, 2}}, CurChains: [][]int64{{1, 3}}},
		OccurTime:     1763500000000,
	}
	if !reflect.DeepEqual(projected, want) {
		t.Fatalf("ProjectOutput() = %#v, want %#v", projected, want)
	}
}

func TestCrossPlatformCoverageProjectOutputContactEmpChangeFallsBackToPayloadOrgID(t *testing.T) {
	const data = `{
		"eventId":"contact-emp-title-event",
		"eventKey":"user_contact_emp_modify",
		"occurredAtMs":1763500000123,
		"subId":"contact-emp-sub",
		"payload":{
			"bizid":"contact_emp_100000001_staff-1_title_1763500000000",
			"corpid":"ding-test-corp",
			"orgId":100000001,
			"body":{
				"targetUid":300,
				"staffId":"staff-1",
				"changedFields":["title"],
				"title":{"prev":"旧职位","curr":"新职位"},
				"occurTime":1763500000000
			}
		}
	}`
	projected, err := ProjectOutput(transport.Event{
		EventID:       "outer-event",
		EventBornTime: 11,
		EventType:     EventContactEmpModify,
		SubscribeID:   "outer-sub",
		Data:          data,
	})
	if err != nil {
		t.Fatalf("ProjectOutput() error = %v", err)
	}
	got, ok := projected.(ContactEmpChangeOutput)
	if !ok {
		t.Fatalf("ProjectOutput() = %#v, want ContactEmpChangeOutput", projected)
	}
	if got.OrgID != 100000001 {
		t.Fatalf("OrgID = %d, want payload fallback 100000001", got.OrgID)
	}
}

func TestCrossPlatformCoverageProjectOutputContactEmpChangeFailsClosed(t *testing.T) {
	const envelope = `{"eventId":"contact-emp-event","eventKey":"user_contact_emp_modify","occurredAtMs":1,"subId":"sub"}`
	for _, tt := range []struct {
		name    string
		payload string
		missing string
	}{
		{
			name:    "missing payload body",
			payload: `{"orgId":1,"uid":2}`,
			missing: "payload body is missing",
		},
		{
			name:    "missing bizid",
			payload: `{"orgId":1,"uid":2,"body":{"targetUid":3,"staffId":"s","changedFields":["title"],"title":{"prev":"a","curr":"b"}}}`,
			missing: "bizid is required",
		},
		{
			name:    "missing target uid",
			payload: `{"bizid":"b","orgId":1,"body":{"staffId":"s","changedFields":["title"],"title":{"prev":"a","curr":"b"}}}`,
			missing: "targetUid and staffId are required",
		},
		{
			name:    "missing staff id",
			payload: `{"bizid":"b","orgId":1,"body":{"targetUid":3,"changedFields":["title"],"title":{"prev":"a","curr":"b"}}}`,
			missing: "targetUid and staffId are required",
		},
		{
			name:    "empty changed fields",
			payload: `{"bizid":"b","orgId":1,"body":{"targetUid":3,"staffId":"s","changedFields":[],"title":{"prev":"a","curr":"b"}}}`,
			missing: "changedFields is required",
		},
		{
			name:    "title field without section",
			payload: `{"bizid":"b","orgId":1,"body":{"targetUid":3,"staffId":"s","changedFields":["title"]}}`,
			missing: "title section is missing",
		},
		{
			name:    "dept field without section",
			payload: `{"bizid":"b","orgId":1,"body":{"targetUid":3,"staffId":"s","changedFields":["dept"]}}`,
			missing: "dept section is missing",
		},
		{
			name:    "unsupported changed field",
			payload: `{"bizid":"b","orgId":1,"body":{"targetUid":3,"staffId":"s","changedFields":["role"]}}`,
			missing: `unsupported changed field "role"`,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			data := strings.TrimSuffix(envelope, "}") + `,"payload":` + tt.payload + `}`
			ev := transport.Event{EventID: "outer-event", EventType: EventContactEmpModify, Data: data}
			projected, err := ProjectOutput(ev)
			if err == nil || !strings.Contains(err.Error(), tt.missing) {
				t.Fatalf("ProjectOutput() error = %v, want %q", err, tt.missing)
			}
			if got, ok := projected.(transport.Event); !ok || !reflect.DeepEqual(got, ev) {
				t.Fatalf("ProjectOutput() fallback = %#v, want %#v", projected, ev)
			}
		})
	}
}

func TestContactEmpModifyDefinitionIsPublicAllRule(t *testing.T) {
	def, ok := Lookup(EventContactEmpModify)
	if !ok {
		t.Fatalf("Lookup(%q) not found", EventContactEmpModify)
	}
	if !def.Public || def.Status != StatusEnabled || def.Category != "contact" || def.RuleType != "all" {
		t.Fatalf("definition = %#v, want public enabled contact all-rule event", def)
	}
	found := false
	for _, item := range Catalog("contact", true, false) {
		if item.EventKey == EventContactEmpModify {
			found = true
		}
	}
	if !found {
		t.Fatalf("Catalog(contact) does not list %q", EventContactEmpModify)
	}
	ruleType, ruleParam, err := BuildRuleParam(EventContactEmpModify, RuleOptions{})
	if err != nil || ruleType != "all" || len(ruleParam) != 0 {
		t.Fatalf("BuildRuleParam() = %q, %#v, %v; want all, empty, nil", ruleType, ruleParam, err)
	}
}

func TestCrossPlatformCoverageContactEmpModifySchemaPublishesBusinessFields(t *testing.T) {
	def, _ := Lookup(EventContactEmpModify)
	doc := BuildSchemaDocumentForMode(def, true)
	if doc.JQRootPath != "." {
		t.Fatalf("jq_root_path = %q, want %q", doc.JQRootPath, ".")
	}
	properties, ok := doc.Schema["properties"].(map[string]any)
	if !ok {
		t.Fatalf("schema properties = %#v", doc.Schema["properties"])
	}
	// outputSchema is the `event schema --flatten` entry point and must resolve
	// the same reviewed DTO as the flatten schema document.
	directProperties, ok := outputSchema(EventContactEmpModify)["properties"].(map[string]any)
	if !ok {
		t.Fatalf("outputSchema properties = %#v", outputSchema(EventContactEmpModify)["properties"])
	}
	for _, name := range []string{
		"type", "event_id", "timestamp", "subscribe_id",
		"bizid", "corpid", "orgId", "targetUid", "staffId",
		"changedFields", "title", "dept", "occurTime",
	} {
		if _, ok := properties[name]; !ok {
			t.Errorf("schema properties missing %q: %#v", name, properties)
		}
		if _, ok := directProperties[name]; !ok {
			t.Errorf("outputSchema properties missing %q: %#v", name, directProperties)
		}
	}
	typeProperty, ok := properties["type"].(map[string]any)
	if !ok {
		t.Fatalf("type property = %#v", properties["type"])
	}
	if !reflect.DeepEqual(typeProperty["enum"], []string{EventContactEmpModify}) {
		t.Errorf("type enum = %#v", typeProperty["enum"])
	}
	title, ok := properties["title"].(map[string]any)
	if !ok {
		t.Fatalf("title property = %#v", properties["title"])
	}
	titleProperties, ok := title["properties"].(map[string]any)
	if !ok {
		t.Fatalf("title properties = %#v", title["properties"])
	}
	for _, name := range []string{"prev", "curr"} {
		if _, ok := titleProperties[name]; !ok {
			t.Errorf("title schema missing %q", name)
		}
	}
}
