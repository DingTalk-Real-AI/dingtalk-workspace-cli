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
	"fmt"
	"strings"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/event/transport"
)

// XiaodingTaskAvailableOutput is the flattened wake-up signal emitted for the
// non-public internal_xiaoding_task_available_v1 personal stream event. It
// carries task/assignment identifiers only; the prompt is fetched separately
// via local_runner_claim.
type XiaodingTaskAvailableOutput struct {
	Type         string `json:"type" description:"事件类型，固定为 internal_xiaoding_task_available_v1"`
	EventID      string `json:"event_id" description:"平台事件 ID"`
	Timestamp    int64  `json:"timestamp" description:"平台事件时间戳" format:"timestamp_ms"`
	SubscribeID  string `json:"subscribe_id" description:"订阅 ID"`
	BizID        string `json:"biz_id" description:"生产方业务事件标识，重发时保持不变"`
	EventTime    int64  `json:"event_time" description:"业务事件发生时间" format:"timestamp_ms"`
	TaskID       string `json:"task_id" description:"任务 ID"`
	AssignmentID string `json:"assignment_id" description:"派单 ID，用于调 local_runner_claim 认领"`
	ExpiresAt    string `json:"expires_at,omitempty" description:"唤醒过期时间（RFC3339）"`
}

func projectXiaodingTaskAvailableEvent(ev transport.Event, base baseEventOutput, raw json.RawMessage) (any, error) {
	var payload struct {
		BizID     string `json:"bizid"`
		EventTime int64  `json:"event_time"`
		Body      struct {
			TaskID       string `json:"taskId"`
			AssignmentID string `json:"assignmentId"`
			ExpiresAt    string `json:"expiresAt"`
		} `json:"body"`
	}
	if err := decodeRequiredPayload(raw, &payload); err != nil {
		return ev, fmt.Errorf("decode personal xiaoding task payload: %w", err)
	}
	taskID := strings.TrimSpace(payload.Body.TaskID)
	assignmentID := strings.TrimSpace(payload.Body.AssignmentID)
	if taskID == "" || assignmentID == "" {
		return ev, fmt.Errorf("decode personal xiaoding task payload: taskId and assignmentId are required")
	}
	return XiaodingTaskAvailableOutput{
		Type:         base.Type,
		EventID:      base.EventID,
		Timestamp:    base.Timestamp,
		SubscribeID:  base.SubscribeID,
		BizID:        strings.TrimSpace(payload.BizID),
		EventTime:    payload.EventTime,
		TaskID:       taskID,
		AssignmentID: assignmentID,
		ExpiresAt:    strings.TrimSpace(payload.Body.ExpiresAt),
	}, nil
}
