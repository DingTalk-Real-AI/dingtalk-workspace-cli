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

package app

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/event/consume"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/event/personal"
)

func TestCrossPlatformCoveragePersonalVoIPEventListSchemaAndValidation(t *testing.T) {
	list := newEventListCommand()
	list.SilenceUsage = true
	list.SilenceErrors = true
	var listOut bytes.Buffer
	list.SetOut(&listOut)
	list.SetArgs([]string{"--category", "voip"})
	if err := corecmd.ExecuteForTest(list); err != nil {
		t.Fatalf("event list --category voip error = %v", err)
	}
	for _, key := range []string{personal.EventVoIPCallReceiveInvite, personal.EventVoIPCallEnded} {
		if !strings.Contains(listOut.String(), key) {
			t.Fatalf("VoIP event list missing %s:\n%s", key, listOut.String())
		}
	}
	if strings.Contains(listOut.String(), personal.EventMention) || strings.Contains(listOut.String(), personal.EventOAApprovalTaskCreated) {
		t.Fatalf("VoIP category list leaked another category:\n%s", listOut.String())
	}

	schema := newEventSchemaCommand()
	schema.SilenceUsage = true
	schema.SilenceErrors = true
	var schemaOut bytes.Buffer
	schema.SetOut(&schemaOut)
	schema.SetArgs([]string{personal.EventVoIPCallReceiveInvite, "--flatten"})
	if err := corecmd.ExecuteForTest(schema); err != nil {
		t.Fatalf("event schema %s --flatten error = %v", personal.EventVoIPCallReceiveInvite, err)
	}
	var doc map[string]any
	if err := json.Unmarshal(schemaOut.Bytes(), &doc); err != nil {
		t.Fatalf("decode VoIP schema: %v\n%s", err, schemaOut.String())
	}
	if doc["event_key"] != personal.EventVoIPCallReceiveInvite || doc["category"] != "voip" || doc["rule_type"] != "all" || doc["jq_root_path"] != "." {
		t.Fatalf("VoIP schema document = %#v", doc)
	}
	schemaBody, ok := doc["schema"].(map[string]any)
	if !ok {
		t.Fatalf("VoIP schema body = %#v", doc["schema"])
	}
	properties, ok := schemaBody["properties"].(map[string]any)
	if !ok {
		t.Fatalf("VoIP schema properties = %#v", schemaBody["properties"])
	}
	for _, name := range []string{"biz_id", "call_id", "caller_uid", "caller_open_dingtalk_id", "callee_uid", "room_id", "sdk_app_id", "sdk_expire_time", "sdk_token", "event_time"} {
		if _, ok := properties[name].(map[string]any); !ok {
			t.Fatalf("VoIP schema property %s = %#v", name, properties[name])
		}
	}
	if _, ok := properties["room_code"]; ok {
		t.Fatalf("VoIP schema unexpectedly exposes sensitive room_code: %#v", properties["room_code"])
	}
	for _, name := range []string{"caller_uid", "callee_uid"} {
		property := properties[name].(map[string]any)
		if property["type"] != "string" {
			t.Fatalf("VoIP schema property %s type = %#v, want string", name, property["type"])
		}
	}
	if property := properties["sdk_token"].(map[string]any); !strings.Contains(property["description"].(string), "--include-voip-sdk-token") {
		t.Fatalf("VoIP sdk_token schema does not document explicit opt-in: %#v", property)
	}

	for _, eventKey := range []string{personal.EventVoIPCallReceiveInvite, personal.EventVoIPCallEnded} {
		if err := validatePersonalBusinessEventOptions(eventKey, personalConsumeOptions{}); err != nil {
			t.Fatalf("VoIP event %s without target/filter options error = %v", eventKey, err)
		}
		for name, opts := range map[string]personalConsumeOptions{
			"--user":             {UserID: "user-1"},
			"--open-dingtalk-id": {OpenDingTalkID: "open-user-1"},
			"--group":            {GroupID: "cid-1"},
			"--query":            {QueryCSV: "urgent"},
			"--filter-json":      {FilterJSON: `{"field":"content","op":"eq","value":"urgent"}`},
		} {
			err := validatePersonalBusinessEventOptions(eventKey, opts)
			if err == nil || !strings.Contains(err.Error(), name+" not supported for VoIP event "+eventKey) {
				t.Fatalf("VoIP %s %s validation error = %v", eventKey, name, err)
			}
		}
	}
}

func TestCrossPlatformCoveragePersonalVoIPCallEndedSchemaAndOutputMode(t *testing.T) {
	schema := newEventSchemaCommand()
	schema.SilenceUsage = true
	schema.SilenceErrors = true
	var schemaOut bytes.Buffer
	schema.SetOut(&schemaOut)
	schema.SetArgs([]string{personal.EventVoIPCallEnded, "--flatten"})
	if err := corecmd.ExecuteForTest(schema); err != nil {
		t.Fatalf("event schema %s --flatten error = %v", personal.EventVoIPCallEnded, err)
	}
	var doc map[string]any
	if err := json.Unmarshal(schemaOut.Bytes(), &doc); err != nil {
		t.Fatalf("decode VoIP ended schema: %v\n%s", err, schemaOut.String())
	}
	if doc["event_key"] != personal.EventVoIPCallEnded || doc["category"] != "voip" || doc["rule_type"] != "all" || doc["jq_root_path"] != "." {
		t.Fatalf("VoIP ended schema document = %#v", doc)
	}
	schemaBody := doc["schema"].(map[string]any)
	properties := schemaBody["properties"].(map[string]any)
	for _, name := range []string{
		"biz_id", "event_time", "corp_id", "biz_type",
		"caller_open_dingtalk_id", "callee_open_dingtalk_id",
		"caller_nick_name", "callee_nick_name",
		"connected", "end_reason", "start_time", "connect_time", "end_time",
		"duration_ms", "task_id", "projection_error",
	} {
		if _, ok := properties[name].(map[string]any); !ok {
			t.Fatalf("VoIP ended schema property %s = %#v", name, properties[name])
		}
	}
	for _, forbidden := range []string{"room_code", "sdk_token", "receivers"} {
		if _, ok := properties[forbidden]; ok {
			t.Fatalf("VoIP ended schema unexpectedly exposes %s: %#v", forbidden, properties[forbidden])
		}
	}

	// Single user_voip_call_ended rejects --include-voip-sdk-token and unguarded --format raw.
	if err := validatePersonalEventOutputModeWithOptions([]string{personal.EventVoIPCallEnded}, true, false, true, consume.FormatNDJSON); err == nil || !strings.Contains(err.Error(), "--include-voip-sdk-token requires event "+personal.EventVoIPCallReceiveInvite) {
		t.Fatalf("expected --include-voip-sdk-token rejection for ended event, got %v", err)
	}
	if err := validatePersonalEventOutputModeWithOptions([]string{personal.EventVoIPCallEnded}, false, false, false, consume.FormatRaw); err == nil || !strings.Contains(err.Error(), "--format raw for VoIP events requires explicit --debug-raw-events") {
		t.Fatalf("expected --format raw rejection for ended event, got %v", err)
	}
	if err := validatePersonalEventOutputModeWithOptions([]string{personal.EventVoIPCallEnded}, false, true, false, consume.FormatRaw); err != nil {
		t.Fatalf("expected --format raw with --debug-raw-events allowed, got %v", err)
	}

	// Combined consumption of invite + ended shares VoIP output guards seamlessly.
	combined := []string{personal.EventVoIPCallReceiveInvite, personal.EventVoIPCallEnded}
	if err := validatePersonalEventOutputModeWithOptions(combined, true, false, false, consume.FormatNDJSON); err != nil {
		t.Fatalf("combined VoIP flatten error = %v", err)
	}
	if err := validatePersonalEventOutputModeWithOptions(combined, true, false, true, consume.FormatNDJSON); err != nil {
		t.Fatalf("combined VoIP flatten with sdk token error = %v", err)
	}
	if err := validatePersonalEventOutputModeWithOptions(combined, false, false, false, consume.FormatRaw); err == nil || !strings.Contains(err.Error(), "--format raw for VoIP events requires explicit --debug-raw-events") {
		t.Fatalf("expected --format raw rejection for combined VoIP events, got %v", err)
	}
}
