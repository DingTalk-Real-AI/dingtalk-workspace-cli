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
	"strings"
	"testing"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/event/transport"
)

func TestCrossPlatformCoverageXiaodingTaskAvailableRegistryAndProjection(t *testing.T) {
	def, ok := Lookup(EventXiaodingTaskAvailable)
	if !ok {
		t.Fatalf("Lookup(%q) = false, want registered", EventXiaodingTaskAvailable)
	}
	if def.Public || IsPublic(EventXiaodingTaskAvailable) {
		t.Fatalf("%s must remain non-public", EventXiaodingTaskAvailable)
	}
	if def.Category != "xiaoding" || def.RuleType != "all" || def.Status != StatusEnabled || def.Auth["identity"] != "user" {
		t.Fatalf("unexpected definition: %+v", def)
	}
	for _, item := range Catalog("", false, true) {
		if item.EventKey == EventXiaodingTaskAvailable {
			t.Fatalf("non-public %s leaked into public Catalog", EventXiaodingTaskAvailable)
		}
	}
	ruleType, ruleParam, err := BuildRuleParam(EventXiaodingTaskAvailable, RuleOptions{})
	if err != nil || ruleType != "all" || len(ruleParam) != 0 {
		t.Fatalf("BuildRuleParam = (%q, %v, %v), want (all, {}, nil)", ruleType, ruleParam, err)
	}

	doc := BuildSchemaDocumentForMode(def, true)
	props, _ := doc.Schema["properties"].(map[string]any)
	for _, key := range []string{"type", "event_id", "timestamp", "subscribe_id", "biz_id", "event_time", "task_id", "assignment_id", "expires_at"} {
		if _, exists := props[key]; !exists {
			t.Errorf("flatten schema missing property %q", key)
		}
	}

	evData := map[string]any{
		"eventKey":     EventXiaodingTaskAvailable,
		"eventId":      "evt-xd-1",
		"occurredAtMs": int64(1788441872239),
		"subId":        "sub-xd-1",
		"payload": map[string]any{
			"bizid":      "xiaoding_task_available_asg-1",
			"event_time": int64(1788441872000),
			"body": map[string]any{
				"taskId":       "task-1",
				"assignmentId": "asg-1",
				"expiresAt":    "2026-12-09T18:00:00Z",
			},
		},
	}
	raw, _ := json.Marshal(evData)
	out, err := ProjectOutput(transport.Event{
		Type:        transport.FrameTypeEvent,
		EventType:   EventXiaodingTaskAvailable,
		EventID:     "evt-xd-1",
		SubscribeID: "sub-xd-1",
		Data:        string(raw),
	})
	if err != nil {
		t.Fatalf("ProjectOutput error = %v", err)
	}
	got, ok := out.(XiaodingTaskAvailableOutput)
	if !ok {
		t.Fatalf("ProjectOutput type = %T, want XiaodingTaskAvailableOutput", out)
	}
	if got.Type != EventXiaodingTaskAvailable || got.BizID != "xiaoding_task_available_asg-1" ||
		got.EventTime != 1788441872000 || got.TaskID != "task-1" ||
		got.AssignmentID != "asg-1" || got.ExpiresAt != "2026-12-09T18:00:00Z" {
		t.Fatalf("unexpected projected output: %+v", got)
	}

	// Missing payload body fails projection.
	badPayloadRaw, _ := json.Marshal(map[string]any{
		"eventKey": EventXiaodingTaskAvailable,
		"payload":  map[string]any{},
	})
	if _, err := ProjectOutput(transport.Event{EventType: EventXiaodingTaskAvailable, Data: string(badPayloadRaw)}); err == nil || !strings.Contains(err.Error(), "xiaoding task payload") {
		t.Fatalf("expected missing payload error, got %v", err)
	}

	// Missing taskId/assignmentId fails projection.
	missingIDRaw, _ := json.Marshal(map[string]any{
		"eventKey": EventXiaodingTaskAvailable,
		"payload": map[string]any{
			"bizid": "biz-1",
			"body":  map[string]any{"taskId": "task-1"},
		},
	})
	if _, err := ProjectOutput(transport.Event{EventType: EventXiaodingTaskAvailable, Data: string(missingIDRaw)}); err == nil || !strings.Contains(err.Error(), "taskId and assignmentId are required") {
		t.Fatalf("expected missing assignmentId error, got %v", err)
	}
}
