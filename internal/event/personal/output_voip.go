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
	"strconv"
	"strings"
)

const VoIPSDKTokenHeader = "X-Mozi-Agent-Sdk-Token"

const (
	voipEndedErrInvalidData       = "invalid_data"
	voipEndedErrMissingPayload    = "missing_payload"
	voipEndedErrInvalidPayload    = "invalid_payload"
	voipEndedErrMissingField      = "missing_required_field"
	voipEndedErrInvalidFieldType  = "invalid_field_type"
	voipEndedErrInvalidFieldValue = "invalid_field_value"
)

// VoIPCallReceiveInviteOutput is the stable business-facing output emitted
// when the current user receives a VoIP call invitation. BizID is preserved
// because it is the business event's retry-stable deduplication key.
type VoIPCallReceiveInviteOutput struct {
	Type                 string `json:"type" description:"事件类型，固定为当前 event_key"`
	EventID              string `json:"event_id" description:"transport 事件 ID，可用于传输层去重"`
	Timestamp            int64  `json:"timestamp" description:"事件发生时间戳" format:"timestamp_ms"`
	SubscribeID          string `json:"subscribe_id" description:"订阅 ID"`
	BizID                string `json:"biz_id" description:"业务事件唯一 ID；同一事件重试时保持不变，可用于业务去重"`
	CorpID               string `json:"corp_id" description:"事件所属组织的 corpId"`
	CallID               string `json:"call_id" description:"通话会话 ID"`
	CallerUID            string `json:"caller_uid" description:"主叫用户标识；读取上游 callerUserId，并按字符串保留原值"`
	CallerCorpID         string `json:"caller_corp_id" description:"主叫用户所属组织 corpId"`
	CallerOpenDingTalkID string `json:"caller_open_dingtalk_id,omitempty" description:"主叫的 openDingTalkId（订阅者视角的定向加密 ID，D 前缀）；服务端未提供时不输出"`
	CalleeUID            string `json:"callee_uid" description:"被叫用户标识，按上游协议保留字符串原值"`
	CalleeCorpID         string `json:"callee_corp_id" description:"被叫用户所属组织 corpId"`
	CallType             string `json:"call_type" description:"通话类型；值以服务端实际推送为准"`
	RoomID               string `json:"room_id" description:"会议房间 ID"`
	SDKAppID             string `json:"sdk_app_id,omitempty" description:"MeetingSDK appId，与动态 sdkToken 配对使用"`
	SDKExpireTime        int64  `json:"sdk_expire_time,omitempty" description:"MeetingSDK sdkToken 过期时间，Unix 秒"`
	SDKToken             string `json:"sdk_token,omitempty" description:"MeetingSDK 动态凭证；仅显式 --include-voip-sdk-token 时输出"`
	CreateTime           int64  `json:"create_time" description:"通话邀请创建时间" format:"timestamp_ms"`
	EventTime            int64  `json:"event_time" description:"通话邀请事件业务时间" format:"timestamp_ms"`
}

// VoIPCallEndedEventOutput lists every field explicitly because schemaForStruct
// skips embedded structs.
type VoIPCallEndedEventOutput struct {
	Type                 string `json:"type" description:"事件类型，固定为 user_voip_call_ended"`
	EventID              string `json:"event_id" description:"平台投递事件 ID；仅用于排查，业务去重使用 biz_id"`
	Timestamp            int64  `json:"timestamp" description:"平台事件时间戳" format:"timestamp_ms"`
	SubscribeID          string `json:"subscribe_id" description:"个人事件订阅 ID"`
	BizID                string `json:"biz_id" description:"单事件每订阅者业务幂等键，重投保持不变，按此去重；不得解析其内容"`
	EventTime            int64  `json:"event_time" description:"通话结束业务事件时间，重投保持不变；需要排序时按此字段" format:"timestamp_ms"`
	CorpID               string `json:"corp_id,omitempty" description:"通话所属组织 corpId，可选；个人通话无所属组织时省略"`
	BizType              string `json:"biz_type" description:"通话业务类型：audio_talk（含 AI 语音外呼）或 single_talk"`
	CallerOpenDingTalkID string `json:"caller_open_dingtalk_id,omitempty" description:"主叫在当前订阅者视角的 openDingTalkId（D 前缀）；缺失时省略" format:"open_dingtalk_id"`
	CalleeOpenDingTalkID string `json:"callee_open_dingtalk_id,omitempty" description:"被叫在当前订阅者视角的 openDingTalkId（D 前缀）；SIP 等非钉钉域缺失时省略" format:"open_dingtalk_id"`
	CallerNickName       string `json:"caller_nick_name,omitempty" description:"主叫昵称，可选；缺失时省略"`
	CalleeNickName       string `json:"callee_nick_name,omitempty" description:"被叫昵称，可选；缺失时省略"`
	Connected            bool   `json:"connected" description:"本通通话是否真实接通"`
	EndReason            string `json:"end_reason" description:"通话结束原因：CALLER_HANGUP、CALLEE_HANGUP、CALLER_CANCELED、CALLEE_REJECTED、CALLEE_NO_ANSWER、CALLEE_BUSY、AI_AGENT_FAILED、HEARTBEAT_LOSS、INTERRUPTION、NO_PERMISSION、SYSTEM_CLOSE"`
	StartTime            int64  `json:"start_time" description:"通话发起/创建时间" format:"timestamp_ms"`
	ConnectTime          *int64 `json:"connect_time,omitempty" description:"被叫接通时间，可选；仅 connected=true 且大于 0 时输出，未接通省略" format:"timestamp_ms"`
	EndTime              int64  `json:"end_time" description:"通话结束时间" format:"timestamp_ms"`
	DurationMS           int64  `json:"duration_ms" description:"有效通话时长（毫秒）；未接通时为 0"`
	TaskID               string `json:"task_id,omitempty" description:"AI 语音外呼任务 ID，可选；仅 AI 语音外呼通话携带，普通 VoIP 省略"`
	ProjectionError      string `json:"projection_error,omitempty" description:"仅异常记录出现：错误类别与字段路径，如 missing_required_field:end_reason；存在时不含业务字段，不作为业务事件处理"`
}

// voIPCallEndedProjectionErrorOutput never carries raw data, payload or receivers.
type voIPCallEndedProjectionErrorOutput struct {
	Type            string `json:"type"`
	EventID         string `json:"event_id"`
	Timestamp       int64  `json:"timestamp"`
	SubscribeID     string `json:"subscribe_id"`
	BizID           string `json:"biz_id,omitempty"`
	ProjectionError string `json:"projection_error"`
}

type personalVoIPCallReceiveInvitePayload struct {
	BizID     string                            `json:"bizid"`
	EventTime int64                             `json:"event_time"`
	CorpID    string                            `json:"corpid"`
	Body      personalVoIPCallReceiveInviteBody `json:"body"`
}

type personalVoIPCallReceiveInviteBody struct {
	CallID               string              `json:"callId"`
	CallerUserID         voIPUserIdentifier  `json:"callerUserId"`
	LegacyCallerUID      voIPUserIdentifier  `json:"callerUid"`
	CallerCorpID         string              `json:"callerCorpId"`
	CallerOpenDingTalkID string              `json:"callerOpenDingTalkId"`
	CalleeUID            voIPUserIdentifier  `json:"calleeUid"`
	CalleeCorpID         string              `json:"calleeCorpId"`
	CallType             string              `json:"callType"`
	RoomID               string              `json:"roomId"`
	SDKAuth              personalVoIPSDKAuth `json:"sdkAuth"`
	CreateTime           int64               `json:"createTime"`
}

type personalVoIPSDKAuth struct {
	AppID      string `json:"appId"`
	ExpireTime int64  `json:"expireTime"`
	SDKToken   string `json:"sdkToken"`
}

// voIPUserIdentifier preserves the String contract introduced by the VoIP
// provider while accepting legacy Long payloads during a rolling deployment.
// The stable flattened output is always a string.
type voIPUserIdentifier string

func (id *voIPUserIdentifier) UnmarshalJSON(data []byte) error {
	var value string
	if err := json.Unmarshal(data, &value); err == nil {
		*id = voIPUserIdentifier(value)
		return nil
	}

	var legacy int64
	if err := json.Unmarshal(data, &legacy); err != nil {
		return fmt.Errorf("VoIP user identifier must be a string or legacy integer: %w", err)
	}
	*id = voIPUserIdentifier(strconv.FormatInt(legacy, 10))
	return nil
}

type voIPCallEndedPayload struct {
	BizID     string             `json:"bizid"`
	EventTime *int64             `json:"event_time"`
	Body      *voIPCallEndedBody `json:"body"`
}

type voIPCallEndedBody struct {
	CorpID               string `json:"corpId"`
	BizType              string `json:"bizType"`
	CallerOpenDingTalkID string `json:"callerOpenDingTalkId"`
	CalleeOpenDingTalkID string `json:"calleeOpenDingTalkId"`
	CallerNickName       string `json:"callerNickName"`
	CalleeNickName       string `json:"calleeNickName"`
	Connected            *bool  `json:"connected"`
	EndReason            string `json:"endReason"`
	StartTime            *int64 `json:"startTime"`
	ConnectTime          *int64 `json:"connectTime"`
	EndTime              *int64 `json:"endTime"`
	DurationMS           *int64 `json:"durationMs"`
	TaskID               string `json:"taskId"`
}

// IsVoIPEvent reports whether key is one of the personal VoIP EventKeys.
func IsVoIPEvent(eventKey string) bool {
	return eventKey == EventVoIPCallReceiveInvite || eventKey == EventVoIPCallEnded
}

func redactVoIPTransportPayload(eventKey string, raw json.RawMessage, includeSDKToken bool) (json.RawMessage, error) {
	if eventKey == EventVoIPCallEnded {
		return redactVoIPCallEndedTransportPayload(raw)
	}
	return redactVoIPSensitiveFields(raw, includeSDKToken)
}

func redactVoIPSensitiveFields(raw json.RawMessage, includeSDKToken bool) (json.RawMessage, error) {
	return redactSensitivePayloadFields(raw, false, func(normalized string) bool {
		return normalized == "roomcode" || (normalized == "sdktoken" && !includeSDKToken)
	})
}

func redactVoIPCallEndedTransportPayload(raw json.RawMessage) (json.RawMessage, error) {
	return redactSensitivePayloadFields(raw, true, func(normalized string) bool {
		return normalized == "receivers" || normalized == "roomcode" || normalized == "sdktoken"
	})
}

func projectVoIPEvent(base baseEventOutput, raw json.RawMessage, headers map[string]string, options ProjectionOptions) (any, error) {
	switch base.Type {
	case EventVoIPCallReceiveInvite:
		return projectVoIPCallReceiveInviteEvent(base, raw, headers, options)
	case EventVoIPCallEnded:
		return projectVoIPCallEndedEvent(base, raw)
	default:
		return voIPCallEndedProjectionError(base, "", voipEndedErrInvalidData)
	}
}

func projectVoIPCallReceiveInviteEvent(base baseEventOutput, raw json.RawMessage, headers map[string]string, options ProjectionOptions) (any, error) {
	var payload personalVoIPCallReceiveInvitePayload
	if err := decodeRequiredPayload(raw, &payload); err != nil {
		return base, fmt.Errorf("decode personal VoIP payload: %w", err)
	}
	if strings.TrimSpace(payload.BizID) == "" {
		return base, fmt.Errorf("decode personal VoIP payload: bizid is required")
	}

	callerUID := string(payload.Body.CallerUserID)
	if strings.TrimSpace(callerUID) == "" {
		callerUID = string(payload.Body.LegacyCallerUID)
	}
	output := VoIPCallReceiveInviteOutput{
		Type:                 base.Type,
		EventID:              base.EventID,
		Timestamp:            base.Timestamp,
		SubscribeID:          base.SubscribeID,
		BizID:                payload.BizID,
		CorpID:               payload.CorpID,
		CallID:               payload.Body.CallID,
		CallerUID:            callerUID,
		CallerCorpID:         payload.Body.CallerCorpID,
		CallerOpenDingTalkID: payload.Body.CallerOpenDingTalkID,
		CalleeUID:            string(payload.Body.CalleeUID),
		CalleeCorpID:         payload.Body.CalleeCorpID,
		CallType:             payload.Body.CallType,
		RoomID:               payload.Body.RoomID,
		SDKAppID:             payload.Body.SDKAuth.AppID,
		SDKExpireTime:        payload.Body.SDKAuth.ExpireTime,
		CreateTime:           payload.Body.CreateTime,
		EventTime:            payload.EventTime,
	}
	if options.IncludeVoIPSDKToken {
		output.SDKToken = payload.Body.SDKAuth.SDKToken
		if strings.TrimSpace(output.SDKToken) == "" {
			output.SDKToken = headerValueEqualFold(headers, VoIPSDKTokenHeader)
		}
	}
	return output, nil
}

func voIPCallEndedProjectionError(base baseEventOutput, bizID, reason string) (any, error) {
	return voIPCallEndedProjectionErrorOutput{
		Type:            base.Type,
		EventID:         base.EventID,
		Timestamp:       base.Timestamp,
		SubscribeID:     base.SubscribeID,
		BizID:           strings.TrimSpace(bizID),
		ProjectionError: reason,
	}, fmt.Errorf("project personal VoIP call ended event: %s", reason)
}

func projectVoIPCallEndedEvent(base baseEventOutput, raw json.RawMessage) (any, error) {
	var payload voIPCallEndedPayload
	if bizID, reason := decodeVoIPCallEndedPayload(raw, &payload); reason != "" {
		return voIPCallEndedProjectionError(base, bizID, reason)
	}
	if strings.TrimSpace(payload.BizID) == "" {
		return voIPCallEndedProjectionError(base, payload.BizID, voipEndedErrMissingField+":biz_id")
	}
	if reason := requirePositiveVoIPTime(payload.EventTime, "event_time"); reason != "" {
		return voIPCallEndedProjectionError(base, payload.BizID, reason)
	}

	body := payload.Body
	if strings.TrimSpace(body.BizType) == "" {
		return voIPCallEndedProjectionError(base, payload.BizID, voipEndedErrMissingField+":biz_type")
	}
	if body.Connected == nil {
		return voIPCallEndedProjectionError(base, payload.BizID, voipEndedErrMissingField+":connected")
	}
	if strings.TrimSpace(body.EndReason) == "" {
		return voIPCallEndedProjectionError(base, payload.BizID, voipEndedErrMissingField+":end_reason")
	}
	if reason := requirePositiveVoIPTime(body.StartTime, "start_time"); reason != "" {
		return voIPCallEndedProjectionError(base, payload.BizID, reason)
	}
	if reason := requirePositiveVoIPTime(body.EndTime, "end_time"); reason != "" {
		return voIPCallEndedProjectionError(base, payload.BizID, reason)
	}
	if body.DurationMS == nil {
		return voIPCallEndedProjectionError(base, payload.BizID, voipEndedErrMissingField+":duration_ms")
	}
	if *body.DurationMS < 0 {
		return voIPCallEndedProjectionError(base, payload.BizID, voipEndedErrInvalidFieldValue+":duration_ms")
	}

	var connectTime *int64
	if *body.Connected && body.ConnectTime != nil && *body.ConnectTime > 0 {
		v := *body.ConnectTime
		connectTime = &v
	}

	return VoIPCallEndedEventOutput{
		Type:                 base.Type,
		EventID:              base.EventID,
		Timestamp:            base.Timestamp,
		SubscribeID:          base.SubscribeID,
		BizID:                payload.BizID,
		EventTime:            *payload.EventTime,
		CorpID:               body.CorpID,
		BizType:              body.BizType,
		CallerOpenDingTalkID: body.CallerOpenDingTalkID,
		CalleeOpenDingTalkID: body.CalleeOpenDingTalkID,
		CallerNickName:       body.CallerNickName,
		CalleeNickName:       body.CalleeNickName,
		Connected:            *body.Connected,
		EndReason:            body.EndReason,
		StartTime:            *body.StartTime,
		ConnectTime:          connectTime,
		EndTime:              *body.EndTime,
		DurationMS:           *body.DurationMS,
		TaskID:               body.TaskID,
	}, nil
}

// decodeVoIPCallEndedPayload returns a best-effort bizid alongside a projection
// error reason; the reason never contains payload values.
func decodeVoIPCallEndedPayload(raw json.RawMessage, target *voIPCallEndedPayload) (string, string) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return "", voipEndedErrMissingPayload
	}
	if err := json.Unmarshal(trimmed, target); err != nil {
		var typeErr *json.UnmarshalTypeError
		if errors.As(err, &typeErr) && typeErr.Field != "" {
			return target.BizID, voipEndedErrInvalidFieldType + ":" + voIPCallEndedFieldPath(typeErr.Field)
		}
		return "", voipEndedErrInvalidPayload
	}
	if target.Body == nil {
		return target.BizID, voipEndedErrMissingField + ":body"
	}
	return "", ""
}

func requirePositiveVoIPTime(value *int64, path string) string {
	if value == nil {
		return voipEndedErrMissingField + ":" + path
	}
	if *value <= 0 {
		return voipEndedErrInvalidFieldValue + ":" + path
	}
	return ""
}

// voIPCallEndedFieldPath maps upstream JSON paths to flatten field names.
func voIPCallEndedFieldPath(jsonPath string) string {
	switch jsonPath {
	case "bizid":
		return "biz_id"
	case "event_time":
		return "event_time"
	case "body":
		return "body"
	case "body.corpId":
		return "corp_id"
	case "body.bizType":
		return "biz_type"
	case "body.callerOpenDingTalkId":
		return "caller_open_dingtalk_id"
	case "body.calleeOpenDingTalkId":
		return "callee_open_dingtalk_id"
	case "body.callerNickName":
		return "caller_nick_name"
	case "body.calleeNickName":
		return "callee_nick_name"
	case "body.connected":
		return "connected"
	case "body.endReason":
		return "end_reason"
	case "body.startTime":
		return "start_time"
	case "body.connectTime":
		return "connect_time"
	case "body.endTime":
		return "end_time"
	case "body.durationMs":
		return "duration_ms"
	case "body.taskId":
		return "task_id"
	default:
		return "payload"
	}
}
