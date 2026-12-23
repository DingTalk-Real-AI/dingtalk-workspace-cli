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
	"errors"
	"fmt"
	"strings"
)

const (
	meetingErrInvalidData       = "invalid_data"
	meetingErrMissingPayload    = "missing_payload"
	meetingErrInvalidPayload    = "invalid_payload"
	meetingErrMissingField      = "missing_required_field"
	meetingErrInvalidFieldType  = "invalid_field_type"
	meetingErrInvalidFieldValue = "invalid_field_value"
)

// Meeting outputs list every field explicitly because schemaForStruct skips
// embedded structs.
type MeetingStartedEventOutput struct {
	Type               string `json:"type" description:"事件类型，固定为 user_meeting_started"`
	EventID            string `json:"event_id" description:"平台投递事件 ID；仅用于排查，业务去重使用 biz_id"`
	Timestamp          int64  `json:"timestamp" description:"平台事件时间戳" format:"timestamp_ms"`
	SubscribeID        string `json:"subscribe_id" description:"个人事件订阅 ID"`
	BizID              string `json:"biz_id" description:"单事件业务幂等键，重投保持不变，按此去重；不是会议关联键，不能用于串联开始、入会、结束事件，不得解析其内容"`
	EventTime          int64  `json:"event_time" description:"业务事件发生时间，重投保持不变；需要排序时按此字段，不依赖到达顺序" format:"timestamp_ms"`
	CorpID             string `json:"corp_id" description:"会议所属组织 corpId"`
	Status             string `json:"status" description:"会议状态，开始事件为 OPEN"`
	Title              string `json:"title,omitempty" description:"会议标题，可选；缺失时省略"`
	RoomCode           string `json:"room_code,omitempty" description:"会议号，可选，保留前导零；仅用于展示，可能复用，不是会议实例 ID"`
	ScheduledStartTime *int64 `json:"scheduled_start_time,omitempty" description:"预约开始时间，可选；非预约会议省略" format:"timestamp_ms"`
	ScheduledEndTime   *int64 `json:"scheduled_end_time,omitempty" description:"预约结束时间，可选；非预约会议省略" format:"timestamp_ms"`
	StartedTime        int64  `json:"started_time" description:"会议实际开始时间：首个成功入会成员的入会时间" format:"timestamp_ms"`
	ProjectionError    string `json:"projection_error,omitempty" description:"仅异常记录出现：错误类别与字段路径，如 missing_required_field:started_time；存在时不含业务字段，不作为业务事件处理"`
}

type MeetingMemberJoinedEventOutput struct {
	Type               string               `json:"type" description:"事件类型，固定为 user_meeting_member_joined"`
	EventID            string               `json:"event_id" description:"平台投递事件 ID；仅用于排查，业务去重使用 biz_id"`
	Timestamp          int64                `json:"timestamp" description:"平台事件时间戳" format:"timestamp_ms"`
	SubscribeID        string               `json:"subscribe_id" description:"个人事件订阅 ID"`
	BizID              string               `json:"biz_id" description:"单事件业务幂等键，重投保持不变，按此去重；同一成员每次入会都不同；不是会议关联键，不能用于串联开始、入会、结束事件，不得解析其内容"`
	EventTime          int64                `json:"event_time" description:"业务事件发生时间，重投保持不变；需要排序时按此字段，不依赖到达顺序" format:"timestamp_ms"`
	CorpID             string               `json:"corp_id" description:"会议所属组织 corpId"`
	Status             string               `json:"status" description:"会议状态，入会事件为 OPEN"`
	Title              string               `json:"title,omitempty" description:"会议标题，可选；缺失时省略"`
	RoomCode           string               `json:"room_code,omitempty" description:"会议号，可选，保留前导零；仅用于展示，可能复用，不是会议实例 ID"`
	ScheduledStartTime *int64               `json:"scheduled_start_time,omitempty" description:"预约开始时间，可选；非预约会议省略" format:"timestamp_ms"`
	ScheduledEndTime   *int64               `json:"scheduled_end_time,omitempty" description:"预约结束时间，可选；非预约会议省略" format:"timestamp_ms"`
	Member             *MeetingMemberOutput `json:"member,omitempty" description:"本次入会成员；合法事件必有"`
	ProjectionError    string               `json:"projection_error,omitempty" description:"仅异常记录出现：错误类别与字段路径，如 missing_required_field:member.join_time；存在时不含业务字段，不作为业务事件处理"`
}

type MeetingMemberOutput struct {
	JoinTime int64  `json:"join_time" description:"成员本次入会时间" format:"timestamp_ms"`
	NickName string `json:"nick_name,omitempty" description:"成员昵称，可选；缺失时省略"`
}

type MeetingEndedEventOutput struct {
	Type               string                     `json:"type" description:"事件类型，固定为 user_meeting_ended"`
	EventID            string                     `json:"event_id" description:"平台投递事件 ID；仅用于排查，业务去重使用 biz_id"`
	Timestamp          int64                      `json:"timestamp" description:"平台事件时间戳" format:"timestamp_ms"`
	SubscribeID        string                     `json:"subscribe_id" description:"个人事件订阅 ID"`
	BizID              string                     `json:"biz_id" description:"单事件业务幂等键，重投保持不变，按此去重；不是会议关联键，不能用于串联开始、入会、结束事件，不得解析其内容"`
	EventTime          int64                      `json:"event_time" description:"业务事件发生时间，重投保持不变；需要排序时按此字段，不依赖到达顺序" format:"timestamp_ms"`
	CorpID             string                     `json:"corp_id" description:"会议所属组织 corpId"`
	Status             string                     `json:"status" description:"会议状态，结束事件为 CLOSED"`
	Title              string                     `json:"title,omitempty" description:"会议标题，可选；缺失时省略"`
	RoomCode           string                     `json:"room_code,omitempty" description:"会议号，可选，保留前导零；仅用于展示，可能复用，不是会议实例 ID"`
	ScheduledStartTime *int64                     `json:"scheduled_start_time,omitempty" description:"预约开始时间，可选；非预约会议省略" format:"timestamp_ms"`
	ScheduledEndTime   *int64                     `json:"scheduled_end_time,omitempty" description:"预约结束时间，可选；非预约会议省略" format:"timestamp_ms"`
	CreatedTime        int64                      `json:"created_time" description:"创会时间，不是会议开始事件的 started_time；不要用 end_time - created_time 当作实际会议时长" format:"timestamp_ms"`
	EndTime            int64                      `json:"end_time" description:"会议结束时间" format:"timestamp_ms"`
	Minutes            *MeetingEndedMinutesOutput `json:"minutes,omitempty" description:"会议关联听记标识，可选；无云录制听记且无 AI 听记时省略。仅携带 taskUuid，会议结束时听记内容可能仍在生成中，且不代表当前用户已具备查看权限"`
	ProjectionError    string                     `json:"projection_error,omitempty" description:"仅异常记录出现：错误类别与字段路径，如 missing_required_field:end_time；存在时不含业务字段，不作为业务事件处理"`
}

type MeetingEndedMinutesOutput struct {
	CloudRecordTaskUUID string `json:"cloud_record_task_uuid,omitempty" description:"云录制听记 taskUuid，可选；无云录制听记时省略，可用于 dws minutes +detail 或 +apply-permission 的 --id 参数"`
	AIMinutesTaskUUID   string `json:"ai_minutes_task_uuid,omitempty" description:"AI 听记 taskUuid，可选；无 AI 听记时省略，可用于 dws minutes +detail 或 +apply-permission 的 --id 参数"`
}

// MeetingInvitedEventOutput carries the invitation addressed to the current
// user. CorpID stays optional because invitations also reach members outside
// the meeting organization and meetings without an organization.
type MeetingInvitedEventOutput struct {
	Type               string `json:"type" description:"事件类型，固定为 user_meeting_invited"`
	EventID            string `json:"event_id" description:"平台投递事件 ID；仅用于排查，业务去重使用 biz_id"`
	Timestamp          int64  `json:"timestamp" description:"平台事件时间戳" format:"timestamp_ms"`
	SubscribeID        string `json:"subscribe_id" description:"个人事件订阅 ID"`
	BizID              string `json:"biz_id" description:"单事件业务幂等键，重投保持不变，按此去重；每次邀请都不同，不是会议关联键，不得解析其内容"`
	EventTime          int64  `json:"event_time" description:"业务事件发生时间，重投保持不变；需要排序时按此字段，不依赖到达顺序" format:"timestamp_ms"`
	CorpID             string `json:"corp_id,omitempty" description:"会议所属组织 corpId，可选；会议无所属组织时省略"`
	Status             string `json:"status" description:"会议状态，邀请事件为 OPEN"`
	Title              string `json:"title,omitempty" description:"会议标题，可选；缺失时省略"`
	RoomCode           string `json:"room_code,omitempty" description:"会议号，可选，保留前导零；仅用于展示，可能复用，不是会议实例 ID"`
	ScheduledStartTime *int64 `json:"scheduled_start_time,omitempty" description:"预约开始时间，可选；非预约会议省略" format:"timestamp_ms"`
	ScheduledEndTime   *int64 `json:"scheduled_end_time,omitempty" description:"预约结束时间，可选；非预约会议省略" format:"timestamp_ms"`
	RoomID             string `json:"room_id" description:"会议实例 ID，MeetingSDK 入会使用此值，不要用 room_code 代替"`
	InviteTime         int64  `json:"invite_time" description:"本次邀请发起时间" format:"timestamp_ms"`
	InviterNickName    string `json:"inviter_nick_name,omitempty" description:"邀请人昵称，可选；缺失时省略"`
	SDKAppID           string `json:"sdk_app_id,omitempty" description:"MeetingSDK appId，与 sdk_token 配对使用；服务端未签发凭证时省略"`
	SDKAppUID          string `json:"sdk_app_uid,omitempty" description:"MeetingSDK 登录身份，被邀请人在其主企业下的员工 userId（staffId）"`
	SDKExpireTime      int64  `json:"sdk_expire_time,omitempty" description:"MeetingSDK sdk_token 过期时间，Unix 秒"`
	SDKToken           string `json:"sdk_token,omitempty" description:"MeetingSDK 动态入会凭证（敏感，默认输出）；仅用于把 stdout 安全管道传给入会进程，不要写入日志或转发；不代表会议入会鉴权通过"`
	ProjectionError    string `json:"projection_error,omitempty" description:"仅异常记录出现：错误类别与字段路径，如 missing_required_field:room_id；存在时不含业务字段，不作为业务事件处理"`
}

// meetingProjectionErrorOutput never carries raw data, payload or receivers.
type meetingProjectionErrorOutput struct {
	Type            string `json:"type"`
	EventID         string `json:"event_id"`
	Timestamp       int64  `json:"timestamp"`
	SubscribeID     string `json:"subscribe_id"`
	BizID           string `json:"biz_id,omitempty"`
	ProjectionError string `json:"projection_error"`
}

type meetingPayload[B any] struct {
	BizID     string `json:"bizid"`
	EventTime *int64 `json:"event_time"`
	Body      *B     `json:"body"`
}

type meetingBodyCommon struct {
	CorpID             string `json:"corpId"`
	Status             string `json:"status"`
	Title              string `json:"title"`
	RoomCode           string `json:"roomCode"`
	ScheduledStartTime *int64 `json:"scheduledStartTime"`
	ScheduledEndTime   *int64 `json:"scheduledEndTime"`
}

type meetingStartedBody struct {
	meetingBodyCommon
	StartedTime *int64 `json:"startedTime"`
}

type meetingMemberJoinedBody struct {
	meetingBodyCommon
	Member *struct {
		JoinTime *int64 `json:"joinTime"`
		NickName string `json:"nickName"`
	} `json:"member"`
}

type meetingEndedBody struct {
	meetingBodyCommon
	StartedTime *int64 `json:"startedTime"`
	EndTime     *int64 `json:"endTime"`
	Minutes     *struct {
		CloudRecordTaskUUID string `json:"cloudRecordTaskUuid"`
		AIMinutesTaskUUID   string `json:"aiMinutesTaskUuid"`
	} `json:"minutes"`
}

type meetingInvitedBody struct {
	meetingBodyCommon
	RoomID          string `json:"roomId"`
	InviteTime      *int64 `json:"inviteTime"`
	InviterNickName string `json:"inviterNickName"`
	SdkAuth         *struct {
		AppID      string `json:"appId"`
		AppUID     string `json:"appUid"`
		SDKToken   string `json:"sdkToken"`
		ExpireTime *int64 `json:"expireTime"`
	} `json:"sdkAuth"`
}

// IsMeetingEvent reports whether key is one of the personal meeting EventKeys.
func IsMeetingEvent(key string) bool {
	return key == EventMeetingStarted || key == EventMeetingMemberJoined || key == EventMeetingEnded || key == EventMeetingInvited
}

func redactMeetingTransportPayload(raw json.RawMessage) (json.RawMessage, error) {
	return redactSensitivePayloadFields(raw, true, func(normalized string) bool {
		return normalized == "receivers" || normalized == "sdktoken"
	})
}

func meetingProjectionError(base baseEventOutput, bizID, reason string) (any, error) {
	return meetingProjectionErrorOutput{
		Type:            base.Type,
		EventID:         base.EventID,
		Timestamp:       base.Timestamp,
		SubscribeID:     base.SubscribeID,
		BizID:           strings.TrimSpace(bizID),
		ProjectionError: reason,
	}, fmt.Errorf("project personal meeting event: %s", reason)
}

func projectMeetingEvent(base baseEventOutput, raw json.RawMessage) (any, error) {
	switch base.Type {
	case EventMeetingStarted:
		var payload meetingPayload[meetingStartedBody]
		if bizID, reason := decodeMeetingPayload(base.Type, raw, &payload); reason != "" {
			return meetingProjectionError(base, bizID, reason)
		}
		body := payload.Body
		if reason := validateMeetingCommon(payload.BizID, payload.EventTime, body.meetingBodyCommon, "OPEN"); reason != "" {
			return meetingProjectionError(base, payload.BizID, reason)
		}
		if reason := requirePositiveMeetingTime(body.StartedTime, "started_time"); reason != "" {
			return meetingProjectionError(base, payload.BizID, reason)
		}
		return MeetingStartedEventOutput{
			Type: base.Type, EventID: base.EventID, Timestamp: base.Timestamp, SubscribeID: base.SubscribeID,
			BizID: payload.BizID, EventTime: *payload.EventTime,
			CorpID: body.CorpID, Status: body.Status, Title: body.Title, RoomCode: body.RoomCode,
			ScheduledStartTime: positiveMeetingTime(body.ScheduledStartTime),
			ScheduledEndTime:   positiveMeetingTime(body.ScheduledEndTime),
			StartedTime:        *body.StartedTime,
		}, nil
	case EventMeetingMemberJoined:
		var payload meetingPayload[meetingMemberJoinedBody]
		if bizID, reason := decodeMeetingPayload(base.Type, raw, &payload); reason != "" {
			return meetingProjectionError(base, bizID, reason)
		}
		body := payload.Body
		if reason := validateMeetingCommon(payload.BizID, payload.EventTime, body.meetingBodyCommon, "OPEN"); reason != "" {
			return meetingProjectionError(base, payload.BizID, reason)
		}
		member := body.Member
		if member == nil {
			return meetingProjectionError(base, payload.BizID, meetingErrMissingField+":member")
		}
		if reason := requirePositiveMeetingTime(member.JoinTime, "member.join_time"); reason != "" {
			return meetingProjectionError(base, payload.BizID, reason)
		}
		return MeetingMemberJoinedEventOutput{
			Type: base.Type, EventID: base.EventID, Timestamp: base.Timestamp, SubscribeID: base.SubscribeID,
			BizID: payload.BizID, EventTime: *payload.EventTime,
			CorpID: body.CorpID, Status: body.Status, Title: body.Title, RoomCode: body.RoomCode,
			ScheduledStartTime: positiveMeetingTime(body.ScheduledStartTime),
			ScheduledEndTime:   positiveMeetingTime(body.ScheduledEndTime),
			Member: &MeetingMemberOutput{
				JoinTime: *member.JoinTime,
				NickName: member.NickName,
			},
		}, nil
	case EventMeetingEnded:
		var payload meetingPayload[meetingEndedBody]
		if bizID, reason := decodeMeetingPayload(base.Type, raw, &payload); reason != "" {
			return meetingProjectionError(base, bizID, reason)
		}
		body := payload.Body
		if reason := validateMeetingCommon(payload.BizID, payload.EventTime, body.meetingBodyCommon, "CLOSED"); reason != "" {
			return meetingProjectionError(base, payload.BizID, reason)
		}
		if reason := requirePositiveMeetingTime(body.StartedTime, "created_time"); reason != "" {
			return meetingProjectionError(base, payload.BizID, reason)
		}
		if reason := requirePositiveMeetingTime(body.EndTime, "end_time"); reason != "" {
			return meetingProjectionError(base, payload.BizID, reason)
		}
		output := MeetingEndedEventOutput{
			Type: base.Type, EventID: base.EventID, Timestamp: base.Timestamp, SubscribeID: base.SubscribeID,
			BizID: payload.BizID, EventTime: *payload.EventTime,
			CorpID: body.CorpID, Status: body.Status, Title: body.Title, RoomCode: body.RoomCode,
			ScheduledStartTime: positiveMeetingTime(body.ScheduledStartTime),
			ScheduledEndTime:   positiveMeetingTime(body.ScheduledEndTime),
			CreatedTime:        *body.StartedTime,
			EndTime:            *body.EndTime,
		}
		if minutes := body.Minutes; minutes != nil {
			cloudRecordTaskUUID := strings.TrimSpace(minutes.CloudRecordTaskUUID)
			aiMinutesTaskUUID := strings.TrimSpace(minutes.AIMinutesTaskUUID)
			if cloudRecordTaskUUID != "" || aiMinutesTaskUUID != "" {
				output.Minutes = &MeetingEndedMinutesOutput{
					CloudRecordTaskUUID: cloudRecordTaskUUID,
					AIMinutesTaskUUID:   aiMinutesTaskUUID,
				}
			}
		}
		return output, nil
	case EventMeetingInvited:
		var payload meetingPayload[meetingInvitedBody]
		if bizID, reason := decodeMeetingPayload(base.Type, raw, &payload); reason != "" {
			return meetingProjectionError(base, bizID, reason)
		}
		body := payload.Body
		if reason := validateInvitedCommon(payload.BizID, payload.EventTime, body.Status); reason != "" {
			return meetingProjectionError(base, payload.BizID, reason)
		}
		if strings.TrimSpace(body.RoomID) == "" {
			return meetingProjectionError(base, payload.BizID, meetingErrMissingField+":room_id")
		}
		if reason := requirePositiveMeetingTime(body.InviteTime, "invite_time"); reason != "" {
			return meetingProjectionError(base, payload.BizID, reason)
		}
		output := MeetingInvitedEventOutput{
			Type: base.Type, EventID: base.EventID, Timestamp: base.Timestamp, SubscribeID: base.SubscribeID,
			BizID: payload.BizID, EventTime: *payload.EventTime,
			CorpID: body.CorpID, Status: body.Status, Title: body.Title, RoomCode: body.RoomCode,
			ScheduledStartTime: positiveMeetingTime(body.ScheduledStartTime),
			ScheduledEndTime:   positiveMeetingTime(body.ScheduledEndTime),
			RoomID:             body.RoomID,
			InviteTime:         *body.InviteTime,
			InviterNickName:    body.InviterNickName,
		}
		if auth := body.SdkAuth; auth != nil {
			appID := strings.TrimSpace(auth.AppID)
			appUID := strings.TrimSpace(auth.AppUID)
			sdkToken := strings.TrimSpace(auth.SDKToken)
			expire := positiveMeetingTime(auth.ExpireTime)
			if appID != "" && appUID != "" && sdkToken != "" && expire != nil {
				output.SDKAppID = appID
				output.SDKAppUID = appUID
				output.SDKToken = sdkToken
				output.SDKExpireTime = *expire
			}
		}
		return output, nil
	default:
		return meetingProjectionError(base, "", meetingErrInvalidData)
	}
}

// decodeMeetingPayload returns a best-effort bizid alongside a projection
// error reason; the reason never contains payload values.
func decodeMeetingPayload[B any](eventType string, raw json.RawMessage, target *meetingPayload[B]) (string, string) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return "", meetingErrMissingPayload
	}
	if err := json.Unmarshal(trimmed, target); err != nil {
		var typeErr *json.UnmarshalTypeError
		if errors.As(err, &typeErr) && typeErr.Field != "" {
			return target.BizID, meetingErrInvalidFieldType + ":" + meetingFieldPath(eventType, typeErr.Field)
		}
		return "", meetingErrInvalidPayload
	}
	if target.Body == nil {
		return target.BizID, meetingErrMissingField + ":body"
	}
	return "", ""
}

func validateMeetingCommon(bizID string, eventTime *int64, body meetingBodyCommon, expectedStatus string) string {
	if strings.TrimSpace(bizID) == "" {
		return meetingErrMissingField + ":biz_id"
	}
	if reason := requirePositiveMeetingTime(eventTime, "event_time"); reason != "" {
		return reason
	}
	if strings.TrimSpace(body.CorpID) == "" {
		return meetingErrMissingField + ":corp_id"
	}
	if strings.TrimSpace(body.Status) == "" {
		return meetingErrMissingField + ":status"
	}
	if body.Status != expectedStatus {
		return meetingErrInvalidFieldValue + ":status"
	}
	return ""
}

// validateInvitedCommon keeps corp_id optional: invitations reach members
// outside the meeting organization and meetings without an organization.
func validateInvitedCommon(bizID string, eventTime *int64, status string) string {
	if strings.TrimSpace(bizID) == "" {
		return meetingErrMissingField + ":biz_id"
	}
	if reason := requirePositiveMeetingTime(eventTime, "event_time"); reason != "" {
		return reason
	}
	if strings.TrimSpace(status) == "" {
		return meetingErrMissingField + ":status"
	}
	if status != "OPEN" {
		return meetingErrInvalidFieldValue + ":status"
	}
	return ""
}

func requirePositiveMeetingTime(value *int64, path string) string {
	if value == nil {
		return meetingErrMissingField + ":" + path
	}
	if *value <= 0 {
		return meetingErrInvalidFieldValue + ":" + path
	}
	return ""
}

func positiveMeetingTime(value *int64) *int64 {
	if value == nil || *value <= 0 {
		return nil
	}
	v := *value
	return &v
}

// meetingFieldPath maps upstream JSON paths to flatten field names.
func meetingFieldPath(eventType, jsonPath string) string {
	// Legacy encoding/json includes anonymous Go fields in error paths.
	if field, ok := strings.CutPrefix(jsonPath, "body.meetingBodyCommon."); ok {
		jsonPath = "body." + field
	}
	switch jsonPath {
	case "bizid":
		return "biz_id"
	case "event_time":
		return "event_time"
	case "body":
		return "body"
	case "body.corpId":
		return "corp_id"
	case "body.status":
		return "status"
	case "body.title":
		return "title"
	case "body.roomCode":
		return "room_code"
	case "body.scheduledStartTime":
		return "scheduled_start_time"
	case "body.scheduledEndTime":
		return "scheduled_end_time"
	case "body.startedTime":
		if eventType == EventMeetingEnded {
			return "created_time"
		}
		return "started_time"
	case "body.endTime":
		return "end_time"
	case "body.minutes":
		return "minutes"
	case "body.minutes.cloudRecordTaskUuid":
		return "minutes.cloud_record_task_uuid"
	case "body.minutes.aiMinutesTaskUuid":
		return "minutes.ai_minutes_task_uuid"
	case "body.member":
		return "member"
	case "body.member.joinTime":
		return "member.join_time"
	case "body.member.nickName":
		return "member.nick_name"
	case "body.roomId":
		return "room_id"
	case "body.inviteTime":
		return "invite_time"
	case "body.inviterNickName":
		return "inviter_nick_name"
	case "body.sdkAuth":
		return "sdk_auth"
	case "body.sdkAuth.appId":
		return "sdk_app_id"
	case "body.sdkAuth.appUid":
		return "sdk_app_uid"
	case "body.sdkAuth.sdkToken":
		return "sdk_token"
	case "body.sdkAuth.expireTime":
		return "sdk_expire_time"
	default:
		return "payload"
	}
}
