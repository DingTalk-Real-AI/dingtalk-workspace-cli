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

const (
	meetingStartedPayload = `{"bizid":"BIZ_STARTED","event_time":1700000000100,"receivers":["RECEIVER_PLACEHOLDER"],"body":{"corpId":"CORP_PLACEHOLDER","status":"OPEN","title":"TITLE_PLACEHOLDER","roomCode":"012345","scheduledStartTime":1700000000000,"scheduledEndTime":1700003600000,"startedTime":1700000000050}}`
	meetingJoinedPayload  = `{"bizid":"BIZ_JOINED","event_time":1700000000200,"receivers":["RECEIVER_PLACEHOLDER"],"body":{"corpId":"CORP_PLACEHOLDER","status":"OPEN","title":"TITLE_PLACEHOLDER","roomCode":"012345","member":{"joinTime":1700000000150,"nickName":"NICK_PLACEHOLDER"}}}`
	meetingEndedPayload   = `{"bizid":"BIZ_ENDED","event_time":1700003600100,"receivers":["RECEIVER_PLACEHOLDER"],"body":{"corpId":"CORP_PLACEHOLDER","status":"CLOSED","title":"TITLE_PLACEHOLDER","roomCode":"012345","scheduledStartTime":1700000000000,"scheduledEndTime":1700003600000,"startedTime":1699999990000,"endTime":1700003600050}}`
	meetingInvitedPayload = `{"bizid":"BIZ_INVITED","event_time":1700000000300,"receivers":["RECEIVER_PLACEHOLDER"],"body":{"corpId":"CORP_PLACEHOLDER","status":"OPEN","title":"TITLE_PLACEHOLDER","roomCode":"012345","scheduledStartTime":1700000000000,"scheduledEndTime":1700003600000,"roomId":"ROOM_PLACEHOLDER","inviteTime":1700000000300,"inviterNickName":"NICK_PLACEHOLDER","sdkAuth":{"appId":"APP_PLACEHOLDER","appUid":"STAFF_PLACEHOLDER","sdkToken":"TOKEN_PLACEHOLDER","expireTime":1700003600}}}`
)

func meetingEventData(key, payload string) string {
	return `{"eventId":"platform-event","eventKey":"` + key + `","occurredAtMs":1234,"subId":"sub-1","payload":` + payload + `}`
}

func meetingOutputFields(t *testing.T, value any) map[string]any {
	t.Helper()
	encoded, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(encoded), "RECEIVER_PLACEHOLDER") || strings.Contains(string(encoded), "receivers") {
		t.Fatalf("output leaked receivers: %s", encoded)
	}
	var fields map[string]any
	if err := json.Unmarshal(encoded, &fields); err != nil {
		t.Fatal(err)
	}
	return fields
}

func TestCrossPlatformCoverageMeetingEventDefinitions(t *testing.T) {
	for _, key := range []string{EventMeetingStarted, EventMeetingMemberJoined, EventMeetingEnded, EventMeetingInvited} {
		t.Run(key, func(t *testing.T) {
			def, ok := Lookup(key)
			if !ok || def.Category != "meeting" || !def.Public || def.Status != StatusEnabled || def.Auth["identity"] != "user" || def.RuleType != "all" {
				t.Fatalf("definition: %#v", def)
			}
			rule, param, err := BuildRuleParam(key, RuleOptions{})
			if err != nil || rule != "all" || param == nil || len(param) != 0 {
				t.Fatalf("rule: %s %#v %v", rule, param, err)
			}
			for _, opts := range []RuleOptions{{UserID: "USER_PLACEHOLDER"}, {OpenDingTalkID: "OPEN_ID_PLACEHOLDER"}, {GroupID: "GROUP_PLACEHOLDER"}} {
				if _, _, err := BuildRuleParam(key, opts); err == nil {
					t.Fatalf("accepted target option %#v", opts)
				}
			}
			req := (&Client{}).buildCreateRequest(CreateSubscriptionRequest{EventKey: key, RuleType: rule, RuleParam: param})
			if req.FilterRule != "{}" || req.EventKey != key {
				t.Fatalf("request: %#v", req)
			}
		})
	}
}

func TestCrossPlatformCoverageMeetingEventSchemaFields(t *testing.T) {
	common := []string{"type", "event_id", "timestamp", "subscribe_id", "biz_id", "event_time", "corp_id", "status", "title", "room_code", "scheduled_start_time", "scheduled_end_time", "projection_error"}
	cases := map[string]struct {
		want   []string
		absent []string
	}{
		EventMeetingStarted:      {want: []string{"started_time"}, absent: []string{"created_time", "end_time", "member", "minutes", "receivers"}},
		EventMeetingMemberJoined: {want: []string{"member"}, absent: []string{"started_time", "created_time", "end_time", "minutes", "receivers"}},
		EventMeetingEnded:        {want: []string{"created_time", "end_time", "minutes"}, absent: []string{"started_time", "member", "receivers"}},
		EventMeetingInvited: {
			want:   []string{"room_id", "invite_time", "inviter_nick_name", "sdk_app_id", "sdk_app_uid", "sdk_expire_time", "sdk_token"},
			absent: []string{"started_time", "created_time", "end_time", "member", "minutes", "receivers"},
		},
	}
	for key, tc := range cases {
		props := outputSchema(key)["properties"].(map[string]any)
		for _, name := range append(append([]string{}, common...), tc.want...) {
			if _, ok := props[name]; !ok {
				t.Fatalf("%s schema missing %s: %#v", key, name, props)
			}
		}
		for _, name := range tc.absent {
			if _, ok := props[name]; ok {
				t.Fatalf("%s schema has unexpected %s", key, name)
			}
		}
	}
	member := outputSchema(EventMeetingMemberJoined)["properties"].(map[string]any)["member"].(map[string]any)
	memberProps, _ := member["properties"].(map[string]any)
	for _, name := range []string{"join_time", "nick_name"} {
		if _, ok := memberProps[name]; !ok {
			t.Fatalf("member schema missing %s: %#v", name, member)
		}
	}
	for _, name := range []string{"user_id", "corp_id"} {
		if _, ok := memberProps[name]; ok {
			t.Fatalf("member schema has unexpected %s: %#v", name, member)
		}
	}
	endedProps := outputSchema(EventMeetingEnded)["properties"].(map[string]any)
	minutesSchema := endedProps["minutes"].(map[string]any)
	minutesProps, _ := minutesSchema["properties"].(map[string]any)
	for _, name := range []string{"cloud_record_task_uuid", "ai_minutes_task_uuid"} {
		if _, ok := minutesProps[name]; !ok {
			t.Fatalf("minutes schema missing %s: %#v", name, minutesSchema)
		}
	}
	projectionError := endedProps["projection_error"].(map[string]any)
	if description, _ := projectionError["description"].(string); !strings.Contains(description, "missing_required_field:end_time") || strings.Contains(description, "member.join_time") {
		t.Fatalf("ended projection_error description: %#v", projectionError)
	}
}

func TestCrossPlatformCoverageMeetingEventProjectionFull(t *testing.T) {
	started, err := ProjectOutput(transport.Event{Data: meetingEventData(EventMeetingStarted, meetingStartedPayload)})
	if err != nil {
		t.Fatal(err)
	}
	s := started.(MeetingStartedEventOutput)
	if s.Type != EventMeetingStarted || s.EventID != "platform-event" || s.Timestamp != 1234 || s.SubscribeID != "sub-1" ||
		s.BizID != "BIZ_STARTED" || s.EventTime != 1700000000100 || s.CorpID != "CORP_PLACEHOLDER" || s.Status != "OPEN" ||
		s.Title != "TITLE_PLACEHOLDER" || s.RoomCode != "012345" || s.ScheduledStartTime == nil || *s.ScheduledStartTime != 1700000000000 ||
		s.ScheduledEndTime == nil || *s.ScheduledEndTime != 1700003600000 || s.StartedTime != 1700000000050 || s.ProjectionError != "" {
		t.Fatalf("started: %#v", s)
	}
	if _, ok := meetingOutputFields(t, s)["projection_error"]; ok {
		t.Fatal("valid started event must not carry projection_error")
	}

	joined, err := ProjectOutput(transport.Event{Data: meetingEventData(EventMeetingMemberJoined, meetingJoinedPayload)})
	if err != nil {
		t.Fatal(err)
	}
	j := joined.(MeetingMemberJoinedEventOutput)
	if j.BizID != "BIZ_JOINED" || j.EventTime != 1700000000200 || j.Member == nil || j.Member.JoinTime != 1700000000150 ||
		j.Member.NickName != "NICK_PLACEHOLDER" ||
		j.ScheduledStartTime != nil || j.ScheduledEndTime != nil {
		t.Fatalf("joined: %#v", j)
	}
	jFields := meetingOutputFields(t, j)
	for _, name := range []string{"scheduled_start_time", "scheduled_end_time", "projection_error"} {
		if _, ok := jFields[name]; ok {
			t.Fatalf("joined output should omit %s: %#v", name, jFields)
		}
	}
	memberFields := jFields["member"].(map[string]any)
	for _, name := range []string{"user_id", "corp_id"} {
		if _, ok := memberFields[name]; ok {
			t.Fatalf("joined member should not expose %s: %#v", name, memberFields)
		}
	}

	ended, err := ProjectOutput(transport.Event{Data: meetingEventData(EventMeetingEnded, meetingEndedPayload)})
	if err != nil {
		t.Fatal(err)
	}
	e := ended.(MeetingEndedEventOutput)
	if e.BizID != "BIZ_ENDED" || e.Status != "CLOSED" || e.CreatedTime != 1699999990000 || e.EndTime != 1700003600050 {
		t.Fatalf("ended: %#v", e)
	}
	eFields := meetingOutputFields(t, e)
	if _, ok := eFields["started_time"]; ok {
		t.Fatalf("ended output must not expose started_time: %#v", eFields)
	}
	if _, ok := eFields["minutes"]; ok {
		t.Fatalf("ended output without minutes should omit minutes: %#v", eFields)
	}
	if eFields["created_time"] != float64(1699999990000) {
		t.Fatalf("created_time: %#v", eFields["created_time"])
	}
}

func TestMeetingEndedProjectionMinutes(t *testing.T) {
	withMinutes := func(minutesJSON string) string {
		return strings.Replace(meetingEndedPayload, `"endTime":1700003600050}`, `"endTime":1700003600050,"minutes":`+minutesJSON+`}`, 1)
	}

	t.Run("both task uuids trimmed", func(t *testing.T) {
		payload := withMinutes(`{"cloudRecordTaskUuid":" CLOUD_TASK_UUID ","aiMinutesTaskUuid":" AI_TASK_UUID "}`)
		out, err := ProjectOutput(transport.Event{Data: meetingEventData(EventMeetingEnded, payload)})
		if err != nil {
			t.Fatal(err)
		}
		got := out.(MeetingEndedEventOutput)
		if got.Minutes == nil || got.Minutes.CloudRecordTaskUUID != "CLOUD_TASK_UUID" || got.Minutes.AIMinutesTaskUUID != "AI_TASK_UUID" {
			t.Fatalf("minutes = %#v", got.Minutes)
		}
		fields := meetingOutputFields(t, got)
		minutesFields := fields["minutes"].(map[string]any)
		if minutesFields["cloud_record_task_uuid"] != "CLOUD_TASK_UUID" || minutesFields["ai_minutes_task_uuid"] != "AI_TASK_UUID" {
			t.Fatalf("minutes json = %#v", minutesFields)
		}
	})

	t.Run("only cloud record task uuid", func(t *testing.T) {
		payload := withMinutes(`{"cloudRecordTaskUuid":"CLOUD_TASK_UUID"}`)
		out, err := ProjectOutput(transport.Event{Data: meetingEventData(EventMeetingEnded, payload)})
		if err != nil {
			t.Fatal(err)
		}
		fields := meetingOutputFields(t, out)
		minutesFields := fields["minutes"].(map[string]any)
		if minutesFields["cloud_record_task_uuid"] != "CLOUD_TASK_UUID" {
			t.Fatalf("minutes json = %#v", minutesFields)
		}
		if _, ok := minutesFields["ai_minutes_task_uuid"]; ok {
			t.Fatalf("should omit empty ai_minutes_task_uuid: %#v", minutesFields)
		}
	})

	t.Run("only ai minutes task uuid", func(t *testing.T) {
		payload := withMinutes(`{"aiMinutesTaskUuid":"AI_TASK_UUID"}`)
		out, err := ProjectOutput(transport.Event{Data: meetingEventData(EventMeetingEnded, payload)})
		if err != nil {
			t.Fatal(err)
		}
		fields := meetingOutputFields(t, out)
		minutesFields := fields["minutes"].(map[string]any)
		if minutesFields["ai_minutes_task_uuid"] != "AI_TASK_UUID" {
			t.Fatalf("minutes json = %#v", minutesFields)
		}
		if _, ok := minutesFields["cloud_record_task_uuid"]; ok {
			t.Fatalf("should omit empty cloud_record_task_uuid: %#v", minutesFields)
		}
	})

	for _, tc := range []struct {
		name        string
		minutesJSON string
	}{
		{"null", `null`},
		{"empty object", `{}`},
		{"blank values", `{"cloudRecordTaskUuid":"  ","aiMinutesTaskUuid":""}`},
	} {
		t.Run("omit "+tc.name, func(t *testing.T) {
			out, err := ProjectOutput(transport.Event{Data: meetingEventData(EventMeetingEnded, withMinutes(tc.minutesJSON))})
			if err != nil {
				t.Fatal(err)
			}
			fields := meetingOutputFields(t, out)
			if _, ok := fields["minutes"]; ok {
				t.Fatalf("should omit empty minutes: %#v", fields)
			}
			if _, ok := fields["projection_error"]; ok {
				t.Fatalf("unexpected projection_error: %#v", fields)
			}
		})
	}
}

func TestCrossPlatformCoverageMeetingEndedMinutesProjectionAndErrors(t *testing.T) {
	TestMeetingEndedProjectionMinutes(t)

	withMinutes := func(minutesJSON string) string {
		return strings.Replace(meetingEndedPayload, `"endTime":1700003600050}`, `"endTime":1700003600050,"minutes":`+minutesJSON+`}`, 1)
	}
	for _, tc := range []struct {
		name        string
		minutesJSON string
		wantErr     string
	}{
		{"invalid minutes object", `"bad"`, "invalid_field_type:minutes"},
		{"invalid cloudRecordTaskUuid", `{"cloudRecordTaskUuid":123}`, "invalid_field_type:minutes.cloud_record_task_uuid"},
		{"invalid aiMinutesTaskUuid", `{"aiMinutesTaskUuid":true}`, "invalid_field_type:minutes.ai_minutes_task_uuid"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out, err := ProjectOutput(transport.Event{Data: meetingEventData(EventMeetingEnded, withMinutes(tc.minutesJSON))})
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("err = %v, want substring %s", err, tc.wantErr)
			}
			fields := meetingOutputFields(t, out)
			if fields["projection_error"] != tc.wantErr {
				t.Fatalf("projection_error = %v, want %s", fields["projection_error"], tc.wantErr)
			}
		})
	}
}

func TestCrossPlatformCoverageMeetingEventProjectionMinimalOmitsOptional(t *testing.T) {
	cases := map[string]string{
		EventMeetingStarted:      `{"bizid":"BIZ","event_time":10,"body":{"corpId":"CORP_PLACEHOLDER","status":"OPEN","startedTime":5}}`,
		EventMeetingMemberJoined: `{"bizid":"BIZ","event_time":10,"body":{"corpId":"CORP_PLACEHOLDER","status":"OPEN","member":{"joinTime":5}}}`,
		EventMeetingEnded:        `{"bizid":"BIZ","event_time":10,"body":{"corpId":"CORP_PLACEHOLDER","status":"CLOSED","startedTime":1,"endTime":9,"scheduledStartTime":0,"scheduledEndTime":-1}}`,
	}
	for key, payload := range cases {
		out, err := ProjectOutput(transport.Event{Data: meetingEventData(key, payload)})
		if err != nil {
			t.Fatalf("%s: %v", key, err)
		}
		fields := meetingOutputFields(t, out)
		for _, name := range []string{"title", "room_code", "scheduled_start_time", "scheduled_end_time", "projection_error"} {
			if _, ok := fields[name]; ok {
				t.Fatalf("%s should omit %s: %#v", key, name, fields)
			}
		}
		if key == EventMeetingMemberJoined {
			if _, ok := fields["member"].(map[string]any)["nick_name"]; ok {
				t.Fatalf("nick_name should be omitted: %#v", fields)
			}
		}
	}
}

func TestCrossPlatformCoverageMeetingEventProjectionOptionalRoomCode(t *testing.T) {
	for _, tc := range []struct {
		key     string
		payload string
	}{
		{EventMeetingStarted, meetingStartedPayload},
		{EventMeetingMemberJoined, meetingJoinedPayload},
		{EventMeetingEnded, meetingEndedPayload},
	} {
		for _, roomCode := range []struct {
			name        string
			replacement string
		}{
			{"missing", ""},
			{"empty", `,"roomCode":""`},
		} {
			t.Run(tc.key+"/"+roomCode.name, func(t *testing.T) {
				payload := strings.Replace(tc.payload, `,"roomCode":"012345"`, roomCode.replacement, 1)
				out, err := ProjectOutput(transport.Event{Data: meetingEventData(tc.key, payload)})
				if err != nil {
					t.Fatal(err)
				}
				fields := meetingOutputFields(t, out)
				if fields["type"] != tc.key || fields["title"] != "TITLE_PLACEHOLDER" {
					t.Fatalf("valid event fields: %#v", fields)
				}
				for _, name := range []string{"room_code", "projection_error"} {
					if _, ok := fields[name]; ok {
						t.Fatalf("output should omit %s: %#v", name, fields)
					}
				}
			})
		}
	}
}

func TestCrossPlatformCoverageMeetingInvitedProjectionFull(t *testing.T) {
	out, err := ProjectOutput(transport.Event{Data: meetingEventData(EventMeetingInvited, meetingInvitedPayload)})
	if err != nil {
		t.Fatal(err)
	}
	got := out.(MeetingInvitedEventOutput)
	if got.Type != EventMeetingInvited || got.BizID != "BIZ_INVITED" || got.EventTime != 1700000000300 ||
		got.CorpID != "CORP_PLACEHOLDER" || got.Status != "OPEN" || got.Title != "TITLE_PLACEHOLDER" || got.RoomCode != "012345" ||
		got.RoomID != "ROOM_PLACEHOLDER" || got.InviteTime != 1700000000300 || got.InviterNickName != "NICK_PLACEHOLDER" ||
		got.SDKAppID != "APP_PLACEHOLDER" || got.SDKAppUID != "STAFF_PLACEHOLDER" || got.SDKToken != "TOKEN_PLACEHOLDER" ||
		got.SDKExpireTime != 1700003600 || got.ProjectionError != "" {
		t.Fatalf("invited: %#v", got)
	}
	fields := meetingOutputFields(t, got)
	if fields["room_id"] != "ROOM_PLACEHOLDER" || fields["sdk_token"] != "TOKEN_PLACEHOLDER" {
		t.Fatalf("invited must expose room_id and sdk_token by default: %#v", fields)
	}
	for _, name := range []string{"started_time", "created_time", "end_time", "member", "projection_error"} {
		if _, ok := fields[name]; ok {
			t.Fatalf("invited output must omit %s: %#v", name, fields)
		}
	}
}

func TestCrossPlatformCoverageMeetingInvitedProjectionWithoutCorpIDAndCredentials(t *testing.T) {
	payload := `{"bizid":"BIZ_INVITED","event_time":10,"body":{"status":"OPEN","roomId":"ROOM_PLACEHOLDER","inviteTime":9,"sdkAuth":{"appId":"APP_PLACEHOLDER","appUid":"STAFF_PLACEHOLDER","sdkToken":"TOKEN_PLACEHOLDER","expireTime":1700003600}}}`
	out, err := ProjectOutput(transport.Event{Data: meetingEventData(EventMeetingInvited, payload)})
	if err != nil {
		t.Fatalf("invitation without meeting organization must stay valid: %v", err)
	}
	fields := meetingOutputFields(t, out)
	if fields["room_id"] != "ROOM_PLACEHOLDER" || fields["sdk_token"] != "TOKEN_PLACEHOLDER" || fields["sdk_expire_time"] != float64(1700003600) {
		t.Fatalf("invited fields: %#v", fields)
	}
	for _, name := range []string{"corp_id", "title", "room_code", "inviter_nick_name", "scheduled_start_time", "scheduled_end_time", "projection_error"} {
		if _, ok := fields[name]; ok {
			t.Fatalf("invited should omit %s: %#v", name, fields)
		}
	}

	bare := `{"bizid":"BIZ_INVITED","event_time":10,"body":{"corpId":"CORP_PLACEHOLDER","status":"OPEN","roomId":"ROOM_PLACEHOLDER","inviteTime":9}}`
	out, err = ProjectOutput(transport.Event{Data: meetingEventData(EventMeetingInvited, bare)})
	if err != nil {
		t.Fatalf("invitation without credentials must stay valid: %v", err)
	}
	fields = meetingOutputFields(t, out)
	for _, name := range []string{"sdk_app_id", "sdk_app_uid", "sdk_token", "sdk_expire_time"} {
		if _, ok := fields[name]; ok {
			t.Fatalf("unsigned invitation should omit %s: %#v", name, fields)
		}
	}
}

func TestCrossPlatformCoverageMeetingFieldPath(t *testing.T) {
	common := []struct {
		field string
		want  string
	}{
		{"corpId", "corp_id"},
		{"status", "status"},
		{"title", "title"},
		{"roomCode", "room_code"},
		{"scheduledStartTime", "scheduled_start_time"},
		{"scheduledEndTime", "scheduled_end_time"},
	}
	for _, key := range []string{EventMeetingStarted, EventMeetingMemberJoined, EventMeetingEnded} {
		for _, tc := range common {
			for _, prefix := range []string{"body.", "body.meetingBodyCommon."} {
				path := prefix + tc.field
				t.Run(key+"/"+path, func(t *testing.T) {
					if got := meetingFieldPath(key, path); got != tc.want {
						t.Fatalf("meetingFieldPath(%q, %q) = %q, want %q", key, path, got, tc.want)
					}
				})
			}
		}
	}
	for _, tc := range []struct {
		key  string
		path string
		want string
	}{
		{EventMeetingStarted, "body.startedTime", "started_time"},
		{EventMeetingEnded, "body.startedTime", "created_time"},
		{EventMeetingEnded, "body.endTime", "end_time"},
		{EventMeetingEnded, "body.minutes", "minutes"},
		{EventMeetingEnded, "body.minutes.cloudRecordTaskUuid", "minutes.cloud_record_task_uuid"},
		{EventMeetingEnded, "body.minutes.aiMinutesTaskUuid", "minutes.ai_minutes_task_uuid"},
		{EventMeetingInvited, "body.roomId", "room_id"},
		{EventMeetingInvited, "body.inviteTime", "invite_time"},
		{EventMeetingInvited, "body.inviterNickName", "inviter_nick_name"},
		{EventMeetingInvited, "body.sdkAuth", "sdk_auth"},
		{EventMeetingInvited, "body.sdkAuth.appId", "sdk_app_id"},
		{EventMeetingInvited, "body.sdkAuth.appUid", "sdk_app_uid"},
		{EventMeetingInvited, "body.sdkAuth.sdkToken", "sdk_token"},
		{EventMeetingInvited, "body.sdkAuth.expireTime", "sdk_expire_time"},
		{EventMeetingStarted, "body.meetingBodyCommon.unknown", "payload"},
		{EventMeetingStarted, "body.other.roomCode", "payload"},
	} {
		t.Run(tc.key+"/"+tc.path, func(t *testing.T) {
			if got := meetingFieldPath(tc.key, tc.path); got != tc.want {
				t.Fatalf("meetingFieldPath(%q, %q) = %q, want %q", tc.key, tc.path, got, tc.want)
			}
		})
	}
}

func TestCrossPlatformCoverageMeetingEventProjectionErrors(t *testing.T) {
	cases := []struct {
		name    string
		key     string
		payload string
		want    string
		bizID   string
	}{
		{"null payload", EventMeetingStarted, `null`, "missing_payload", ""},
		{"payload not object", EventMeetingStarted, `"text"`, "invalid_payload", ""},
		{"numeric bizid", EventMeetingStarted, strings.Replace(meetingStartedPayload, `"bizid":"BIZ_STARTED"`, `"bizid":123`, 1), "invalid_field_type:biz_id", ""},
		{"body not object", EventMeetingStarted, `{"bizid":"BIZ","event_time":10,"body":123}`, "invalid_field_type:body", "BIZ"},
		{"missing body", EventMeetingStarted, `{"bizid":"BIZ","event_time":10}`, "missing_required_field:body", "BIZ"},
		{"missing bizid", EventMeetingStarted, strings.Replace(meetingStartedPayload, `"bizid":"BIZ_STARTED",`, ``, 1), "missing_required_field:biz_id", ""},
		{"missing event_time", EventMeetingStarted, strings.Replace(meetingStartedPayload, `"event_time":1700000000100,`, ``, 1), "missing_required_field:event_time", "BIZ_STARTED"},
		{"zero event_time", EventMeetingStarted, strings.Replace(meetingStartedPayload, `"event_time":1700000000100`, `"event_time":0`, 1), "invalid_field_value:event_time", "BIZ_STARTED"},
		{"missing corpId", EventMeetingStarted, strings.Replace(meetingStartedPayload, `"corpId":"CORP_PLACEHOLDER",`, ``, 1), "missing_required_field:corp_id", "BIZ_STARTED"},
		{"blank status", EventMeetingStarted, strings.Replace(meetingStartedPayload, `"status":"OPEN"`, `"status":" "`, 1), "missing_required_field:status", "BIZ_STARTED"},
		{"closed started status", EventMeetingStarted, strings.Replace(meetingStartedPayload, `"status":"OPEN"`, `"status":"CLOSED"`, 1), "invalid_field_value:status", "BIZ_STARTED"},
		{"closed joined status", EventMeetingMemberJoined, strings.Replace(meetingJoinedPayload, `"status":"OPEN"`, `"status":"CLOSED"`, 1), "invalid_field_value:status", "BIZ_JOINED"},
		{"open ended status", EventMeetingEnded, strings.Replace(meetingEndedPayload, `"status":"CLOSED"`, `"status":"OPEN"`, 1), "invalid_field_value:status", "BIZ_ENDED"},
		{"unknown started status", EventMeetingStarted, strings.Replace(meetingStartedPayload, `"status":"OPEN"`, `"status":"STATUS_PLACEHOLDER"`, 1), "invalid_field_value:status", "BIZ_STARTED"},
		{"unknown joined status", EventMeetingMemberJoined, strings.Replace(meetingJoinedPayload, `"status":"OPEN"`, `"status":"STATUS_PLACEHOLDER"`, 1), "invalid_field_value:status", "BIZ_JOINED"},
		{"unknown ended status", EventMeetingEnded, strings.Replace(meetingEndedPayload, `"status":"CLOSED"`, `"status":"STATUS_PLACEHOLDER"`, 1), "invalid_field_value:status", "BIZ_ENDED"},
		{"lowercase status", EventMeetingStarted, strings.Replace(meetingStartedPayload, `"status":"OPEN"`, `"status":"open"`, 1), "invalid_field_value:status", "BIZ_STARTED"},
		{"padded status", EventMeetingStarted, strings.Replace(meetingStartedPayload, `"status":"OPEN"`, `"status":" OPEN "`, 1), "invalid_field_value:status", "BIZ_STARTED"},
		{"missing startedTime", EventMeetingStarted, strings.Replace(meetingStartedPayload, `,"startedTime":1700000000050`, ``, 1), "missing_required_field:started_time", "BIZ_STARTED"},
		{"string event_time", EventMeetingStarted, strings.Replace(meetingStartedPayload, `"event_time":1700000000100`, `"event_time":"1700000000100"`, 1), "invalid_field_type:event_time", "BIZ_STARTED"},
		{"numeric roomCode", EventMeetingStarted, strings.Replace(meetingStartedPayload, `"roomCode":"012345"`, `"roomCode":12345`, 1), "invalid_field_type:room_code", "BIZ_STARTED"},
		{"numeric joined roomCode", EventMeetingMemberJoined, strings.Replace(meetingJoinedPayload, `"roomCode":"012345"`, `"roomCode":12345`, 1), "invalid_field_type:room_code", "BIZ_JOINED"},
		{"numeric ended roomCode", EventMeetingEnded, strings.Replace(meetingEndedPayload, `"roomCode":"012345"`, `"roomCode":12345`, 1), "invalid_field_type:room_code", "BIZ_ENDED"},
		{"numeric corpId", EventMeetingStarted, strings.Replace(meetingStartedPayload, `"corpId":"CORP_PLACEHOLDER"`, `"corpId":123`, 1), "invalid_field_type:corp_id", "BIZ_STARTED"},
		{"numeric status", EventMeetingStarted, strings.Replace(meetingStartedPayload, `"status":"OPEN"`, `"status":123`, 1), "invalid_field_type:status", "BIZ_STARTED"},
		{"numeric title", EventMeetingStarted, strings.Replace(meetingStartedPayload, `"title":"TITLE_PLACEHOLDER"`, `"title":123`, 1), "invalid_field_type:title", "BIZ_STARTED"},
		{"string scheduledStartTime", EventMeetingStarted, strings.Replace(meetingStartedPayload, `"scheduledStartTime":1700000000000`, `"scheduledStartTime":"x"`, 1), "invalid_field_type:scheduled_start_time", "BIZ_STARTED"},
		{"string scheduledEndTime", EventMeetingStarted, strings.Replace(meetingStartedPayload, `"scheduledEndTime":1700003600000`, `"scheduledEndTime":"x"`, 1), "invalid_field_type:scheduled_end_time", "BIZ_STARTED"},
		{"missing member", EventMeetingMemberJoined, `{"bizid":"BIZ","event_time":10,"body":{"corpId":"CORP_PLACEHOLDER","status":"OPEN"}}`, "missing_required_field:member", "BIZ"},
		{"member not object", EventMeetingMemberJoined, `{"bizid":"BIZ","event_time":10,"body":{"corpId":"CORP_PLACEHOLDER","status":"OPEN","member":123}}`, "invalid_field_type:member", "BIZ"},
		{"string member joinTime", EventMeetingMemberJoined, strings.Replace(meetingJoinedPayload, `"joinTime":1700000000150`, `"joinTime":"x"`, 1), "invalid_field_type:member.join_time", "BIZ_JOINED"},
		{"numeric member nickName", EventMeetingMemberJoined, strings.Replace(meetingJoinedPayload, `"nickName":"NICK_PLACEHOLDER"`, `"nickName":123`, 1), "invalid_field_type:member.nick_name", "BIZ_JOINED"},
		{"negative joinTime", EventMeetingMemberJoined, strings.Replace(meetingJoinedPayload, `"joinTime":1700000000150`, `"joinTime":-1`, 1), "invalid_field_value:member.join_time", "BIZ_JOINED"},
		{"missing created_time", EventMeetingEnded, strings.Replace(meetingEndedPayload, `"startedTime":1699999990000,`, ``, 1), "missing_required_field:created_time", "BIZ_ENDED"},
		{"string startedTime on ended", EventMeetingEnded, strings.Replace(meetingEndedPayload, `"startedTime":1699999990000`, `"startedTime":"x"`, 1), "invalid_field_type:created_time", "BIZ_ENDED"},
		{"zero endTime", EventMeetingEnded, strings.Replace(meetingEndedPayload, `"endTime":1700003600050`, `"endTime":0`, 1), "invalid_field_value:end_time", "BIZ_ENDED"},
		{"minutes not object", EventMeetingEnded, strings.Replace(meetingEndedPayload, `"endTime":1700003600050}`, `"endTime":1700003600050,"minutes":123}`, 1), "invalid_field_type:minutes", "BIZ_ENDED"},
		{"numeric minutes cloudRecordTaskUuid", EventMeetingEnded, strings.Replace(meetingEndedPayload, `"endTime":1700003600050}`, `"endTime":1700003600050,"minutes":{"cloudRecordTaskUuid":123}}`, 1), "invalid_field_type:minutes.cloud_record_task_uuid", "BIZ_ENDED"},
		{"numeric minutes aiMinutesTaskUuid", EventMeetingEnded, strings.Replace(meetingEndedPayload, `"endTime":1700003600050}`, `"endTime":1700003600050,"minutes":{"aiMinutesTaskUuid":123}}`, 1), "invalid_field_type:minutes.ai_minutes_task_uuid", "BIZ_ENDED"},
		{"missing invited room_id", EventMeetingInvited, strings.Replace(meetingInvitedPayload, `"roomId":"ROOM_PLACEHOLDER",`, ``, 1), "missing_required_field:room_id", "BIZ_INVITED"},
		{"blank invited room_id", EventMeetingInvited, strings.Replace(meetingInvitedPayload, `"roomId":"ROOM_PLACEHOLDER"`, `"roomId":" "`, 1), "missing_required_field:room_id", "BIZ_INVITED"},
		{"numeric invited room_id", EventMeetingInvited, strings.Replace(meetingInvitedPayload, `"roomId":"ROOM_PLACEHOLDER"`, `"roomId":123`, 1), "invalid_field_type:room_id", "BIZ_INVITED"},
		{"missing inviteTime", EventMeetingInvited, strings.Replace(meetingInvitedPayload, `,"inviteTime":1700000000300`, ``, 1), "missing_required_field:invite_time", "BIZ_INVITED"},
		{"zero inviteTime", EventMeetingInvited, strings.Replace(meetingInvitedPayload, `"inviteTime":1700000000300`, `"inviteTime":0`, 1), "invalid_field_value:invite_time", "BIZ_INVITED"},
		{"string inviteTime", EventMeetingInvited, strings.Replace(meetingInvitedPayload, `"inviteTime":1700000000300`, `"inviteTime":"x"`, 1), "invalid_field_type:invite_time", "BIZ_INVITED"},
		{"closed invited status", EventMeetingInvited, strings.Replace(meetingInvitedPayload, `"status":"OPEN"`, `"status":"CLOSED"`, 1), "invalid_field_value:status", "BIZ_INVITED"},
		{"missing invited status", EventMeetingInvited, strings.Replace(meetingInvitedPayload, `"status":"OPEN",`, ``, 1), "missing_required_field:status", "BIZ_INVITED"},
		{"missing invited bizid", EventMeetingInvited, strings.Replace(meetingInvitedPayload, `"bizid":"BIZ_INVITED",`, ``, 1), "missing_required_field:biz_id", ""},
		{"missing invited event_time", EventMeetingInvited, strings.Replace(meetingInvitedPayload, `"event_time":1700000000300,`, ``, 1), "missing_required_field:event_time", "BIZ_INVITED"},
		{"zero invited event_time", EventMeetingInvited, strings.Replace(meetingInvitedPayload, `"event_time":1700000000300`, `"event_time":0`, 1), "invalid_field_value:event_time", "BIZ_INVITED"},
		{"numeric inviterNickName", EventMeetingInvited, strings.Replace(meetingInvitedPayload, `"inviterNickName":"NICK_PLACEHOLDER"`, `"inviterNickName":123`, 1), "invalid_field_type:inviter_nick_name", "BIZ_INVITED"},
		{"sdkAuth not object", EventMeetingInvited, strings.Replace(meetingInvitedPayload, `{"appId":"APP_PLACEHOLDER","appUid":"STAFF_PLACEHOLDER","sdkToken":"TOKEN_PLACEHOLDER","expireTime":1700003600}`, `123`, 1), "invalid_field_type:sdk_auth", "BIZ_INVITED"},
		{"numeric sdkToken", EventMeetingInvited, strings.Replace(meetingInvitedPayload, `"sdkToken":"TOKEN_PLACEHOLDER"`, `"sdkToken":123`, 1), "invalid_field_type:sdk_token", "BIZ_INVITED"},
		{"string sdk expireTime", EventMeetingInvited, strings.Replace(meetingInvitedPayload, `"expireTime":1700003600`, `"expireTime":"x"`, 1), "invalid_field_type:sdk_expire_time", "BIZ_INVITED"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out, err := ProjectOutput(transport.Event{Data: meetingEventData(tc.key, tc.payload)})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want %s", err, tc.want)
			}
			if strings.Contains(err.Error(), "PLACEHOLDER") {
				t.Fatalf("error leaked payload values: %v", err)
			}
			got, ok := out.(meetingProjectionErrorOutput)
			if !ok {
				t.Fatalf("output type %T", out)
			}
			if got.Type != tc.key || got.EventID != "platform-event" || got.Timestamp != 1234 || got.SubscribeID != "sub-1" || got.ProjectionError != tc.want || got.BizID != tc.bizID {
				t.Fatalf("error output: %#v", got)
			}
			fields := meetingOutputFields(t, got)
			for name := range fields {
				switch name {
				case "type", "event_id", "timestamp", "subscribe_id", "biz_id", "projection_error":
				default:
					t.Fatalf("error output carries %s: %#v", name, fields)
				}
			}
		})
	}
}

func TestCrossPlatformCoverageMeetingEventProjectionUnknownType(t *testing.T) {
	base := baseEventOutput{
		Type:        "unknown_meeting_event",
		EventID:     "platform-event",
		Timestamp:   1234,
		SubscribeID: "sub-1",
	}
	out, err := projectMeetingEvent(base, json.RawMessage(meetingStartedPayload))
	if err == nil || err.Error() != "project personal meeting event: invalid_data" {
		t.Fatalf("error = %v, want invalid_data", err)
	}
	got, ok := out.(meetingProjectionErrorOutput)
	want := meetingProjectionErrorOutput{
		Type:            base.Type,
		EventID:         base.EventID,
		Timestamp:       base.Timestamp,
		SubscribeID:     base.SubscribeID,
		ProjectionError: "invalid_data",
	}
	if !ok || got != want {
		t.Fatalf("output = %#v, want %#v", out, want)
	}
	fields := meetingOutputFields(t, got)
	if len(fields) != 5 {
		t.Fatalf("error output carries business fields: %#v", fields)
	}
}

func TestCrossPlatformCoverageMeetingEventProjectionInvalidData(t *testing.T) {
	out, err := ProjectOutput(transport.Event{EventType: EventMeetingEnded, Data: `{`})
	if err == nil {
		t.Fatal("expected error")
	}
	got, ok := out.(meetingProjectionErrorOutput)
	if !ok || got.Type != EventMeetingEnded || got.ProjectionError != "invalid_data" || got.BizID != "" {
		t.Fatalf("output: %#v", out)
	}
}

func TestCrossPlatformCoverageMeetingInvitedIncompleteSdkAuthOmittedWholeGroup(t *testing.T) {
	cases := []struct {
		name    string
		sdkAuth string
	}{
		{"missing token", `{"appId":"APP_PLACEHOLDER","appUid":"STAFF_PLACEHOLDER","expireTime":1700003600}`},
		{"blank token", `{"appId":"APP_PLACEHOLDER","appUid":"STAFF_PLACEHOLDER","sdkToken":"   ","expireTime":1700003600}`},
		{"missing appId", `{"appUid":"STAFF_PLACEHOLDER","sdkToken":"TOKEN_PLACEHOLDER","expireTime":1700003600}`},
		{"missing appUid", `{"appId":"APP_PLACEHOLDER","sdkToken":"TOKEN_PLACEHOLDER","expireTime":1700003600}`},
		{"zero expireTime", `{"appId":"APP_PLACEHOLDER","appUid":"STAFF_PLACEHOLDER","sdkToken":"TOKEN_PLACEHOLDER","expireTime":0}`},
		{"missing expireTime", `{"appId":"APP_PLACEHOLDER","appUid":"STAFF_PLACEHOLDER","sdkToken":"TOKEN_PLACEHOLDER"}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			payload := strings.Replace(
				meetingInvitedPayload,
				`{"appId":"APP_PLACEHOLDER","appUid":"STAFF_PLACEHOLDER","sdkToken":"TOKEN_PLACEHOLDER","expireTime":1700003600}`,
				tc.sdkAuth,
				1,
			)
			out, err := ProjectOutput(transport.Event{Data: meetingEventData(EventMeetingInvited, payload)})
			if err != nil {
				t.Fatalf("ProjectOutput error = %v", err)
			}
			fields := meetingOutputFields(t, out)
			for _, field := range []string{"sdk_app_id", "sdk_app_uid", "sdk_token", "sdk_expire_time"} {
				if _, ok := fields[field]; ok {
					t.Fatalf("incomplete sdkAuth exposed %s: %#v", field, fields)
				}
			}
		})
	}
}

func TestCrossPlatformCoverageMeetingTransportOutputRedaction(t *testing.T) {
	cases := []struct {
		name    string
		key     string
		payload string
	}{
		{"started", EventMeetingStarted, meetingStartedPayload},
		{"joined", EventMeetingMemberJoined, meetingJoinedPayload},
		{"ended", EventMeetingEnded, meetingEndedPayload},
		{
			"ended with minutes",
			EventMeetingEnded,
			strings.Replace(meetingEndedPayload, `"endTime":1700003600050}`, `"endTime":1700003600050,"minutes":{"cloudRecordTaskUuid":"CLOUD_TASK_UUID","aiMinutesTaskUuid":"AI_TASK_UUID"}}`, 1),
		},
		{"invited", EventMeetingInvited, meetingInvitedPayload},
		{
			"invited with null optional fields",
			EventMeetingInvited,
			`{"bizid":"BIZ_INVITED","event_time":1700000000300,"receivers":{"scopes":[{"type":"UID","uids":[1001]}]},"body":{"corpId":null,"status":"OPEN","roomId":"ROOM_PLACEHOLDER","roomCode":"012345","inviteTime":1700000000300,"sdkAuth":{"appId":"APP_PLACEHOLDER","appUid":"STAFF_PLACEHOLDER","sdkToken":"TOKEN_PLACEHOLDER","expireTime":1700003600},"tags":["a",null]}}`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ev := transport.Event{
				EventID:     "outer-1",
				EventType:   tc.key,
				SubscribeID: "sub-1",
				Data:        meetingEventData(tc.key, tc.payload),
				Headers:     map[string]string{VoIPSDKTokenHeader: "HEADER_TOKEN_SECRET", "X-Keep": "1"},
			}
			out, err := ProjectTransportOutputWithOptions(ev, ProjectionOptions{IncludeVoIPSDKToken: true})
			if err != nil {
				t.Fatalf("ProjectTransportOutputWithOptions error = %v", err)
			}
			safe, ok := out.(transport.Event)
			if !ok {
				t.Fatalf("output type %T, want transport.Event", out)
			}
			for _, leaked := range []string{"receivers", "RECEIVER_PLACEHOLDER", "sdkToken", "TOKEN_PLACEHOLDER"} {
				if strings.Contains(safe.Data, leaked) {
					t.Fatalf("transport data leaked %s: %s", leaked, safe.Data)
				}
			}
			if _, ok := safe.Headers[VoIPSDKTokenHeader]; ok {
				t.Fatalf("transport headers leaked token header: %#v", safe.Headers)
			}
			if safe.Headers["X-Keep"] != "1" {
				t.Fatalf("transport headers dropped non-sensitive header: %#v", safe.Headers)
			}
			if !strings.Contains(safe.Data, `"roomCode":"012345"`) {
				t.Fatalf("transport data unexpectedly dropped roomCode: %s", safe.Data)
			}
		})
	}

	t.Run("invalid transport data fails closed without leaking", func(t *testing.T) {
		out, err := ProjectTransportOutput(transport.Event{
			EventID:     "outer-bad",
			EventType:   EventMeetingInvited,
			SubscribeID: "sub-1",
			Data:        `{RECEIVER_PLACEHOLDER TOKEN_PLACEHOLDER`,
		})
		if err == nil {
			t.Fatal("expected error for invalid data")
		}
		got, ok := out.(baseEventOutput)
		if !ok || got.Type != EventMeetingInvited || got.EventID != "outer-bad" {
			t.Fatalf("output = %#v", out)
		}
	})

	t.Run("missing or invalid payload fails closed without leaking", func(t *testing.T) {
		for _, badPayload := range []string{`null`, `{"a": [1, 2]}_trailing`} {
			data := `{"eventId":"inner-bad","eventKey":"` + EventMeetingInvited + `","occurredAtMs":1234,"subId":"sub-1","payload":` + badPayload + `}`
			out, err := ProjectTransportOutput(transport.Event{
				EventID:     "outer-bad",
				EventType:   EventMeetingInvited,
				SubscribeID: "sub-1",
				Data:        data,
			})
			if err == nil {
				t.Fatalf("expected error for payload %s", badPayload)
			}
			if _, ok := out.(baseEventOutput); !ok {
				t.Fatalf("output type = %T, want baseEventOutput", out)
			}
		}
	})
}
