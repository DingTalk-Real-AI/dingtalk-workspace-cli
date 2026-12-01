// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package helpers

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/jsonutil"
)

// ChatQuoteContent 统一聊天与数字员工的文本引用格式。
func ChatQuoteContent(messageID, sender, text string, atOpenDingTalkIDs []string, atAll bool) string {
	quote := map[string]any{
		"referenceOpenMessageId": messageID, "srcMsgSendOpenDingTalkId": sender,
		"replyMsgType": "text", "content": text,
	}
	SetChatGroupMentionParams(quote, atOpenDingTalkIDs, atAll)
	content, _ := jsonutil.Marshal(quote)
	return string(content)
}

func chatDeliveryResult(result map[string]any, conversationID, idempotencyKey string) map[string]any {
	openMessageID := firstJSONScalar(result, "openMessageId", "openMsgId", "messageId", "msgId")
	if conversationID == "" {
		conversationID = firstJSONScalar(result, "conversationId", "openConversationId", "openConvThreadId")
	}
	delivery := strings.ToLower(firstJSONScalar(result, "deliveryStatus", "sendStatus", "status"))
	if delivery != "delivered" && delivery != "success" && delivery != "accepted" {
		delivery = "unknown"
	} else {
		delivery = "delivered"
	}
	return map[string]any{
		"openMessageId": openMessageID, "conversationId": conversationID,
		"deliveryStatus": delivery, "idempotencyKey": idempotencyKey,
	}
}

// ResolveChatDelivery 查询已有发送任务；任何失败都不能触发重新发送。
func ResolveChatDelivery(ctx context.Context, sendResult map[string]any, conversationID, idempotencyKey string) (map[string]any, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	delivery := chatDeliveryResult(sendResult, conversationID, idempotencyKey)
	if strings.TrimSpace(jsonScalar(delivery["openMessageId"])) != "" {
		return delivery, nil
	}
	taskID := firstJSONScalar(sendResult, "openTaskId", "taskId")
	if taskID == "" {
		return nil, apperrors.NewInternal("数字员工发送响应缺少 openMessageId 和 openTaskId，无法确认投递结果")
	}
	// 整段查询共用 2 秒预算，包含请求耗时；重试不能重置截止时间。
	receiptCtx, cancel := context.WithTimeout(ctx, digitalEmployeeReceiptTimeout)
	defer cancel()
	for attempt := 0; attempt < digitalEmployeeReceiptAttempts; attempt++ {
		if receiptCtx.Err() != nil {
			break
		}
		if attempt > 0 {
			if err := deapChannelReceiptWait(receiptCtx, digitalEmployeeReceiptInterval); err != nil {
				if receiptCtx.Err() != nil {
					break
				}
				return nil, err
			}
		}
		// 等待结束与 deadline 同时就绪时，也不能在窗口外发起查询。
		if receiptCtx.Err() != nil {
			break
		}
		status, err := callMachineMCPJSON(receiptCtx, "im", "query_message_send_status", map[string]any{"openTaskId": taskID})
		if err != nil {
			if receiptCtx.Err() != nil {
				break
			}
			if errors.Is(err, errEmployeeReceiptNotVisible) {
				continue
			}
			return nil, fmt.Errorf("query digital employee message status: %w", err)
		}
		delivery = chatDeliveryResult(status, conversationID, idempotencyKey)
		if strings.TrimSpace(jsonScalar(delivery["openMessageId"])) != "" {
			return delivery, nil
		}
	}
	// 保留调用方取消或更短 deadline；本地预算耗尽只表示送达状态未知。
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return nil, apperrors.NewInternal("数字员工发送任务未在有限等待时间内返回 openMessageId，投递状态未知，请勿重新发送",
		apperrors.WithReason("delivery_unknown"), apperrors.WithRetryable(false),
		apperrors.WithHint("消息可能已经送达，请先核对原会话；不要重跑发送或 Agent 任务。"))
}

func waitForDigitalEmployeeReceipt(ctx context.Context, delay time.Duration) error {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
