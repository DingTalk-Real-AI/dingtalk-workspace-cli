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
	"reflect"
	"strings"
	"testing"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/event/transport"
)

func TestCrossPlatformCoverageIsVoIPEvent(t *testing.T) {
	if !IsVoIPEvent(EventVoIPCallReceiveInvite) {
		t.Fatalf("IsVoIPEvent(%q) = false, want true", EventVoIPCallReceiveInvite)
	}
	if !IsVoIPEvent(EventVoIPCallEnded) {
		t.Fatalf("IsVoIPEvent(%q) = false, want true", EventVoIPCallEnded)
	}
	for _, key := range []string{"", EventMention, EventMeetingEnded} {
		if IsVoIPEvent(key) {
			t.Fatalf("IsVoIPEvent(%q) = true, want false", key)
		}
	}
}

func TestCrossPlatformCoverageProjectVoIPCallEndedEventConnectedWithAIOutbound(t *testing.T) {
	ev := transport.Event{
		EventType:     EventVoIPCallEnded,
		EventID:       "outer-event-1",
		EventBornTime: 1775000120500,
		SubscribeID:   "sub-voip-ended",
		Data: `{
			"eventKey": "user_voip_call_ended",
			"eventId": "inner-event-1",
			"occurredAtMs": 1775000120200,
			"subId": "sub-inner",
			"payload": {
				"bizid": "user_voip_call_ended:room-001:10001",
				"event_time": 1775000120000,
				"receivers": [{"uid": 10001}],
				"body": {
					"corpId": "dingcorp001",
					"bizType": "audio_talk",
					"callerOpenDingTalkId": "Dcaller001",
					"calleeOpenDingTalkId": "Dcallee002",
					"callerNickName": "张三",
					"calleeNickName": "李四",
					"connected": true,
					"endReason": "CALLER_HANGUP",
					"startTime": 1775000000000,
					"connectTime": 1775000008000,
					"endTime": 1775000120000,
					"durationMs": 112000,
					"taskId": "task-ai-outbound-001"
				}
			}
		}`,
	}

	got, err := ProjectOutput(ev)
	if err != nil {
		t.Fatalf("ProjectOutput() error = %v", err)
	}
	connectTime := int64(1775000008000)
	want := VoIPCallEndedEventOutput{
		Type:                 EventVoIPCallEnded,
		EventID:              "inner-event-1",
		Timestamp:            1775000120200,
		SubscribeID:          "sub-voip-ended",
		BizID:                "user_voip_call_ended:room-001:10001",
		EventTime:            1775000120000,
		CorpID:               "dingcorp001",
		BizType:              "audio_talk",
		CallerOpenDingTalkID: "Dcaller001",
		CalleeOpenDingTalkID: "Dcallee002",
		CallerNickName:       "张三",
		CalleeNickName:       "李四",
		Connected:            true,
		EndReason:            "CALLER_HANGUP",
		StartTime:            1775000000000,
		ConnectTime:          &connectTime,
		EndTime:              1775000120000,
		DurationMS:           112000,
		TaskID:               "task-ai-outbound-001",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ProjectOutput() = %#v, want %#v", got, want)
	}
	encoded, err := json.Marshal(got)
	if err != nil {
		t.Fatalf("Marshal() error = %v", err)
	}
	text := string(encoded)
	if strings.Contains(text, "receivers") || strings.Contains(text, "projection_error") {
		t.Fatalf("serialized output contains forbidden fields: %s", text)
	}
}

func TestCrossPlatformCoverageProjectVoIPCallEndedEventUnconnectedPersonalAndSIP(t *testing.T) {
	ev := transport.Event{
		EventType:     EventVoIPCallEnded,
		EventID:       "outer-event-2",
		EventBornTime: 1775000120500,
		SubscribeID:   "sub-voip-ended",
		Data: `{
			"eventKey": "user_voip_call_ended",
			"payload": {
				"bizid": "user_voip_call_ended:room-002:10002",
				"event_time": 1775000060000,
				"body": {
					"bizType": "single_talk",
					"callerOpenDingTalkId": "Dcaller002",
					"callerNickName": "王五",
					"connected": false,
					"endReason": "FUTURE_REASON",
					"startTime": 1775000000000,
					"connectTime": 1775000010000,
					"endTime": 1775000060000,
					"durationMs": 0
				}
			}
		}`,
	}

	got, err := ProjectOutput(ev)
	if err != nil {
		t.Fatalf("ProjectOutput() error = %v", err)
	}
	want := VoIPCallEndedEventOutput{
		Type:                 EventVoIPCallEnded,
		EventID:              "outer-event-2",
		Timestamp:            1775000120500,
		SubscribeID:          "sub-voip-ended",
		BizID:                "user_voip_call_ended:room-002:10002",
		EventTime:            1775000060000,
		BizType:              "single_talk",
		CallerOpenDingTalkID: "Dcaller002",
		CallerNickName:       "王五",
		Connected:            false,
		EndReason:            "FUTURE_REASON",
		StartTime:            1775000000000,
		ConnectTime:          nil,
		EndTime:              1775000060000,
		DurationMS:           0,
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ProjectOutput() = %#v, want %#v", got, want)
	}
	encoded, err := json.Marshal(got)
	if err != nil {
		t.Fatalf("Marshal() error = %v", err)
	}
	var fields map[string]any
	if err := json.Unmarshal(encoded, &fields); err != nil {
		t.Fatalf("Unmarshal() error = %v", err)
	}
	for _, omitted := range []string{"corp_id", "callee_open_dingtalk_id", "callee_nick_name", "connect_time", "task_id", "projection_error"} {
		if _, ok := fields[omitted]; ok {
			t.Fatalf("optional field %q should be omitted, got %v", omitted, fields[omitted])
		}
	}
	if fields["connected"] != false || fields["duration_ms"] != float64(0) {
		t.Fatalf("expected connected=false and duration_ms=0, got %v", fields)
	}
}

func TestCrossPlatformCoverageProjectVoIPCallEndedEventProjectionErrors(t *testing.T) {
	tests := []struct {
		name      string
		data      string
		wantBizID string
		wantErr   string
	}{
		{
			name:    "invalid_data",
			data:    "{not-json",
			wantErr: "invalid_data",
		},
		{
			name:    "missing_payload",
			data:    `{"eventKey":"user_voip_call_ended"}`,
			wantErr: "missing_payload",
		},
		{
			name:    "invalid_payload",
			data:    `{"eventKey":"user_voip_call_ended","payload":"bad"}`,
			wantErr: "invalid_payload",
		},
		{
			name:      "missing_body",
			data:      `{"eventKey":"user_voip_call_ended","payload":{"bizid":"b1","event_time":1000}}`,
			wantBizID: "b1",
			wantErr:   "missing_required_field:body",
		},
		{
			name:    "missing_biz_id",
			data:    `{"eventKey":"user_voip_call_ended","payload":{"event_time":1000,"body":{"bizType":"audio_talk","connected":false,"endReason":"CALLER_CANCELED","startTime":100,"endTime":200,"durationMs":0}}}`,
			wantErr: "missing_required_field:biz_id",
		},
		{
			name:      "missing_event_time",
			data:      `{"eventKey":"user_voip_call_ended","payload":{"bizid":"b2","body":{"bizType":"audio_talk","connected":false,"endReason":"CALLER_CANCELED","startTime":100,"endTime":200,"durationMs":0}}}`,
			wantBizID: "b2",
			wantErr:   "missing_required_field:event_time",
		},
		{
			name:      "non_positive_event_time",
			data:      `{"eventKey":"user_voip_call_ended","payload":{"bizid":"b3","event_time":0,"body":{"bizType":"audio_talk","connected":false,"endReason":"CALLER_CANCELED","startTime":100,"endTime":200,"durationMs":0}}}`,
			wantBizID: "b3",
			wantErr:   "invalid_field_value:event_time",
		},
		{
			name:      "missing_biz_type",
			data:      `{"eventKey":"user_voip_call_ended","payload":{"bizid":"b4","event_time":1000,"body":{"connected":false,"endReason":"CALLER_CANCELED","startTime":100,"endTime":200,"durationMs":0}}}`,
			wantBizID: "b4",
			wantErr:   "missing_required_field:biz_type",
		},
		{
			name:      "missing_connected",
			data:      `{"eventKey":"user_voip_call_ended","payload":{"bizid":"b5","event_time":1000,"body":{"bizType":"audio_talk","endReason":"CALLER_CANCELED","startTime":100,"endTime":200,"durationMs":0}}}`,
			wantBizID: "b5",
			wantErr:   "missing_required_field:connected",
		},
		{
			name:      "missing_end_reason",
			data:      `{"eventKey":"user_voip_call_ended","payload":{"bizid":"b6","event_time":1000,"body":{"bizType":"audio_talk","connected":false,"startTime":100,"endTime":200,"durationMs":0}}}`,
			wantBizID: "b6",
			wantErr:   "missing_required_field:end_reason",
		},
		{
			name:      "missing_start_time",
			data:      `{"eventKey":"user_voip_call_ended","payload":{"bizid":"b7","event_time":1000,"body":{"bizType":"audio_talk","connected":false,"endReason":"CALLER_CANCELED","endTime":200,"durationMs":0}}}`,
			wantBizID: "b7",
			wantErr:   "missing_required_field:start_time",
		},
		{
			name:      "non_positive_start_time",
			data:      `{"eventKey":"user_voip_call_ended","payload":{"bizid":"b8","event_time":1000,"body":{"bizType":"audio_talk","connected":false,"endReason":"CALLER_CANCELED","startTime":0,"endTime":200,"durationMs":0}}}`,
			wantBizID: "b8",
			wantErr:   "invalid_field_value:start_time",
		},
		{
			name:      "missing_end_time",
			data:      `{"eventKey":"user_voip_call_ended","payload":{"bizid":"b9","event_time":1000,"body":{"bizType":"audio_talk","connected":false,"endReason":"CALLER_CANCELED","startTime":100,"durationMs":0}}}`,
			wantBizID: "b9",
			wantErr:   "missing_required_field:end_time",
		},
		{
			name:      "non_positive_end_time",
			data:      `{"eventKey":"user_voip_call_ended","payload":{"bizid":"b10","event_time":1000,"body":{"bizType":"audio_talk","connected":false,"endReason":"CALLER_CANCELED","startTime":100,"endTime":-1,"durationMs":0}}}`,
			wantBizID: "b10",
			wantErr:   "invalid_field_value:end_time",
		},
		{
			name:      "missing_duration_ms",
			data:      `{"eventKey":"user_voip_call_ended","payload":{"bizid":"b11","event_time":1000,"body":{"bizType":"audio_talk","connected":false,"endReason":"CALLER_CANCELED","startTime":100,"endTime":200}}}`,
			wantBizID: "b11",
			wantErr:   "missing_required_field:duration_ms",
		},
		{
			name:      "negative_duration_ms",
			data:      `{"eventKey":"user_voip_call_ended","payload":{"bizid":"b12","event_time":1000,"body":{"bizType":"audio_talk","connected":false,"endReason":"CALLER_CANCELED","startTime":100,"endTime":200,"durationMs":-5}}}`,
			wantBizID: "b12",
			wantErr:   "invalid_field_value:duration_ms",
		},
		{
			name:      "invalid_field_type_duration_ms",
			data:      `{"eventKey":"user_voip_call_ended","payload":{"bizid":"b13","event_time":1000,"receivers":[{"uid":999}],"body":{"bizType":"audio_talk","connected":false,"endReason":"CALLER_CANCELED","startTime":100,"endTime":200,"durationMs":"bad"}}}`,
			wantBizID: "b13",
			wantErr:   "invalid_field_type:duration_ms",
		},
		{
			name:      "invalid_field_type_connected",
			data:      `{"eventKey":"user_voip_call_ended","payload":{"bizid":"b14","event_time":1000,"body":{"bizType":"audio_talk","connected":"yes","endReason":"CALLER_CANCELED","startTime":100,"endTime":200,"durationMs":0}}}`,
			wantBizID: "b14",
			wantErr:   "invalid_field_type:connected",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ev := transport.Event{
				EventType:     EventVoIPCallEnded,
				EventID:       "evt-err",
				EventBornTime: 1775000000001,
				SubscribeID:   "sub-err",
				Data:          tt.data,
			}
			got, err := ProjectOutput(ev)
			if err == nil {
				t.Fatalf("ProjectOutput() err = nil, want %q", tt.wantErr)
			}
			want := voIPCallEndedProjectionErrorOutput{
				Type:            EventVoIPCallEnded,
				EventID:         "evt-err",
				Timestamp:       1775000000001,
				SubscribeID:     "sub-err",
				BizID:           tt.wantBizID,
				ProjectionError: tt.wantErr,
			}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("ProjectOutput() = %#v, want %#v", got, want)
			}
			encoded, marshalErr := json.Marshal(got)
			if marshalErr != nil {
				t.Fatalf("Marshal() error = %v", marshalErr)
			}
			if strings.Contains(string(encoded), "receivers") || strings.Contains(string(encoded), "bad") {
				t.Fatalf("projection error output leaked payload contents: %s", encoded)
			}
		})
	}
}

func TestCrossPlatformCoverageVoIPCallEndedFieldPath(t *testing.T) {
	tests := []struct {
		path string
		want string
	}{
		{"bizid", "biz_id"},
		{"event_time", "event_time"},
		{"body", "body"},
		{"body.corpId", "corp_id"},
		{"body.bizType", "biz_type"},
		{"body.callerOpenDingTalkId", "caller_open_dingtalk_id"},
		{"body.calleeOpenDingTalkId", "callee_open_dingtalk_id"},
		{"body.callerNickName", "caller_nick_name"},
		{"body.calleeNickName", "callee_nick_name"},
		{"body.connected", "connected"},
		{"body.endReason", "end_reason"},
		{"body.startTime", "start_time"},
		{"body.connectTime", "connect_time"},
		{"body.endTime", "end_time"},
		{"body.durationMs", "duration_ms"},
		{"body.taskId", "task_id"},
		{"body.unknown", "payload"},
	}
	for _, tt := range tests {
		t.Run(tt.path, func(t *testing.T) {
			if got := voIPCallEndedFieldPath(tt.path); got != tt.want {
				t.Fatalf("voIPCallEndedFieldPath(%q) = %q, want %q", tt.path, got, tt.want)
			}
		})
	}
}

func TestCrossPlatformCoverageProjectVoIPEventRejectsUnknownType(t *testing.T) {
	base := baseEventOutput{Type: "unknown", EventID: "evt-unknown", Timestamp: 19, SubscribeID: "sub-unknown"}
	payload := json.RawMessage(`{"bizid":"b1","body":{"sdkToken":"secret"}}`)
	got, err := projectVoIPEvent(base, payload, nil, ProjectionOptions{})
	if err == nil || !strings.HasSuffix(err.Error(), ": invalid_data") {
		t.Fatalf("projectVoIPEvent() error = %v, want invalid_data", err)
	}
	want := voIPCallEndedProjectionErrorOutput{
		Type:            base.Type,
		EventID:         base.EventID,
		Timestamp:       base.Timestamp,
		SubscribeID:     base.SubscribeID,
		ProjectionError: "invalid_data",
	}
	if got != want {
		t.Fatalf("projectVoIPEvent() = %#v, want %#v", got, want)
	}
}

func TestCrossPlatformCoverageProjectTransportVoIPCallEndedRedactsSensitiveFields(t *testing.T) {
	ev := transport.Event{
		EventType:     EventVoIPCallEnded,
		EventID:       "evt-transport-1",
		EventBornTime: 1775000120500,
		SubscribeID:   "sub-transport-1",
		Headers: map[string]string{
			VoIPSDKTokenHeader: "SECRET-HEADER-TOKEN",
			"X-Trace-Id":       "trace-keep",
		},
		Data: `{
			"eventKey": "user_voip_call_ended",
			"payload": {
				"bizid": "user_voip_call_ended:room-003:10003",
				"event_time": 1775000120000,
				"receivers": [{"uid": 10003}],
				"body": {
					"bizType": "audio_talk",
					"connected": true,
					"endReason": "CALLEE_HANGUP",
					"startTime": 1775000000000,
					"connectTime": null,
					"endTime": 1775000120000,
					"durationMs": 120000,
					"roomCode": "123456789",
					"sdkToken": "SECRET-BODY-TOKEN"
				}
			}
		}`,
	}

	// Even when IncludeVoIPSDKToken is true (e.g. combined subscription with invite),
	// user_voip_call_ended must still strip receivers, roomCode, sdkToken and header.
	for _, includeToken := range []bool{false, true} {
		got, err := ProjectTransportOutputWithOptions(ev, ProjectionOptions{IncludeVoIPSDKToken: includeToken})
		if err != nil {
			t.Fatalf("ProjectTransportOutputWithOptions(include=%v) error = %v", includeToken, err)
		}
		safe, ok := got.(transport.Event)
		if !ok {
			t.Fatalf("got type %T, want transport.Event", got)
		}
		if _, exists := safe.Headers[VoIPSDKTokenHeader]; exists {
			t.Fatalf("VoIPSDKTokenHeader leaked for ended event (include=%v): %#v", includeToken, safe.Headers)
		}
		if safe.Headers["X-Trace-Id"] != "trace-keep" {
			t.Fatalf("non-sensitive header dropped: %#v", safe.Headers)
		}
		for _, forbidden := range []string{"receivers", "roomCode", "123456789", "sdkToken", "SECRET-BODY-TOKEN", "SECRET-HEADER-TOKEN"} {
			if strings.Contains(safe.Data, forbidden) {
				t.Fatalf("transport output leaked %q (include=%v): %s", forbidden, includeToken, safe.Data)
			}
		}
		if !strings.Contains(safe.Data, `"endReason":"CALLEE_HANGUP"`) {
			t.Fatalf("transport output lost business field: %s", safe.Data)
		}
	}

	badEv := transport.Event{
		EventType:     EventVoIPCallEnded,
		EventID:       "evt-bad",
		EventBornTime: 19,
		SubscribeID:   "sub-bad",
		Data:          "{broken",
	}
	fallback, err := ProjectTransportOutputWithOptions(badEv, ProjectionOptions{})
	if err == nil {
		t.Fatal("ProjectTransportOutputWithOptions(broken) expected error")
	}
	wantFallback := baseEventOutput{Type: EventVoIPCallEnded, EventID: "evt-bad", Timestamp: 19, SubscribeID: "sub-bad"}
	if !reflect.DeepEqual(fallback, wantFallback) {
		t.Fatalf("fallback = %#v, want %#v", fallback, wantFallback)
	}
}
