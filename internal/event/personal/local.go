// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.

package personal

import (
	"context"
	"errors"
	"net/http"
)

const localEventPath = "/event/send"

type LocalRequest struct {
	EventKey   string         `json:"eventKey"`
	EventID    string         `json:"eventId"`
	OccurredAt string         `json:"occurredAt,omitempty"`
	Payload    map[string]any `json:"payload"`
}

type LocalReceipt struct {
	EventID string `json:"eventId"`
	BizID   string `json:"bizId"`
	Status  string `json:"status"`
}

// SendLocal makes one attempt. Only the caller can decide to repeat the same event.
func (c *Client) SendLocal(ctx context.Context, req LocalRequest) (LocalReceipt, error) {
	var result LocalReceipt
	if err := c.do(ctx, http.MethodPost, localEventPath, nil, req, &result); err != nil {
		return LocalReceipt{}, err
	}
	if result.EventID != req.EventID || result.BizID == "" || (result.Status != "ACCEPTED" && result.Status != "DUPLICATE") {
		return LocalReceipt{}, errors.New("无效的本地事件回执")
	}
	return result, nil
}

func localEventPayloadSchema() map[string]any {
	body := map[string]any{
		"type": "object", "required": []string{"type", "typeDescription", "message"}, "additionalProperties": false,
		"properties": map[string]any{
			"type":            map[string]any{"type": "string", "description": "业务类型"},
			"typeDescription": map[string]any{"type": "string", "description": "类型和触发条件"},
			"message":         map[string]any{"type": "string", "description": "本次事件详情"},
			"data":            map[string]any{"type": "object", "description": "可选业务数据"},
		},
	}
	return map[string]any{"type": "object", "properties": map[string]any{
		"body": body, "bizid": map[string]any{"type": "string", "description": "服务端业务 ID"},
	}}
}
