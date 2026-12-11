// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.

package helpers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
)

// The topic-quote guard runs read-only lookups before a quote reply is sent.
// Only those reads are retried, and only for confirmed rate limiting; the
// reply write itself is never retried here.
const (
	topicQuoteGuardMaxRetries  = 2
	topicQuoteGuardInitialWait = time.Second
	// A server-suggested delay longer than this is surfaced to the caller
	// (retry_after_seconds) instead of blocking the command.
	topicQuoteGuardMaxWait = 5 * time.Second
)

// topicQuoteGuardRateLimitCodes are server error codes that positively
// identify rate limiting on the guard's read-only lookups.
var topicQuoteGuardRateLimitCodes = map[string]bool{
	"430104":           true, // IM「操作频繁，请稍后再试」
	"RATE_LIMIT_ERROR": true,
}

// topicQuoteGuardWait is the injectable backoff wait; tests swap it through
// testseam.Swap.
var topicQuoteGuardWait = func(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

type topicQuoteGuardStep struct {
	product string
	tool    string
	label   string
}

func (s topicQuoteGuardStep) operation() string { return s.product + "/" + s.tool }

var (
	topicQuoteGuardMessageStep      = topicQuoteGuardStep{product: "im", tool: "list_messages_by_ids", label: "读取被引用消息"}
	topicQuoteGuardConversationStep = topicQuoteGuardStep{product: "chat", tool: "get_conversation_info", label: "读取会话信息"}
	topicQuoteGuardSearchStep       = topicQuoteGuardStep{product: "im", tool: "search_groups", label: "查询会话类型"}
)

// readTopicQuoteGuard performs one read-only guard lookup with bounded
// backoff for confirmed rate limiting. Failures keep the upstream error
// contract and state that the reply has not been sent.
func readTopicQuoteGuard(ctx context.Context, step topicQuoteGuardStep, args map[string]any) (string, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	for attempt := 1; ; attempt++ {
		raw, err := callMCPToolReturnTextOnServer(ctx, step.product, step.tool, args)
		if err == nil {
			return raw, nil
		}
		rateLimited, retryAfter := topicQuoteGuardRateLimit(err)
		if !rateLimited || attempt > topicQuoteGuardMaxRetries {
			return "", topicQuoteGuardReadFailed(step, err, rateLimited, attempt)
		}
		wait := topicQuoteGuardInitialWait << (attempt - 1)
		if retryAfter != nil {
			wait = time.Duration(*retryAfter) * time.Second
		}
		if wait > topicQuoteGuardMaxWait {
			return "", topicQuoteGuardReadFailed(step, err, rateLimited, attempt)
		}
		if waitErr := topicQuoteGuardWait(ctx, wait); waitErr != nil {
			return "", waitErr
		}
	}
}

// topicQuoteGuardRateLimit identifies rate limiting from typed fields only,
// never from message text.
func topicQuoteGuardRateLimit(err error) (bool, *int64) {
	var typed *apperrors.Error
	if errors.As(err, &typed) {
		code := strings.ToUpper(strings.TrimSpace(typed.ServerDiag.ServerErrorCode))
		if typed.Reason == "rate_limited" || topicQuoteGuardRateLimitCodes[code] {
			return true, typed.RetryAfterSeconds
		}
		return false, nil
	}
	var cliErr *CLIError
	if errors.As(err, &cliErr) && topicQuoteGuardRateLimitCodes[strings.ToUpper(strings.TrimSpace(cliErr.ServerCode))] {
		return true, nil
	}
	return false, nil
}

type topicQuoteGuardUpstream struct {
	category   apperrors.Category
	message    string
	reason     string
	operation  string
	serverKey  string
	origin     string
	stage      string
	hint       string
	actions    []string
	retryable  *bool
	retryAfter *int64
	nextRetry  *time.Time
	diag       apperrors.ServerDiagnostics
	details    map[string]any
}

// topicQuoteGuardReadFailed adapts a failed guard read without discarding the
// upstream classification. Errors whose own contract drives recovery flows
// (auth, PAT permission, other ExitCoders) pass through unchanged.
func topicQuoteGuardReadFailed(step topicQuoteGuardStep, err error, rateLimited bool, attempts int) error {
	upstream, ok := topicQuoteGuardUpstreamFrom(err)
	if !ok {
		return err
	}
	message := strings.TrimSpace(upstream.message)
	if message == "" {
		message = "未返回错误信息"
	}
	code := strings.TrimSpace(upstream.diag.ServerErrorCode)
	codeSuffix := ""
	if code != "" && !strings.Contains(message, code) {
		codeSuffix = "（" + code + "）"
	}

	reason := strings.TrimSpace(upstream.reason)
	if reason == "" {
		reason = "topic_quote_guard_unavailable"
	}
	var text, hint string
	actions := upstream.actions
	retryable := upstream.retryable
	if rateLimited {
		reason = "rate_limited"
		value := true
		retryable = &value
		text = fmt.Sprintf("%s时触发限流%s：%s；已尝试 %d 次，回复尚未发送，请稍后重试", step.label, codeSuffix, message, attempts)
		if upstream.retryAfter != nil {
			hint = fmt.Sprintf("回复尚未发送；请等待 %d 秒后使用相同参数重试", *upstream.retryAfter)
		} else {
			hint = "回复尚未发送；请降低请求频率，等待数秒后使用相同参数重试"
		}
		actions = []string{
			"等待后使用相同参数重新执行回复命令",
			"降低同一账号短时间内的消息读取与回复频率",
			"持续失败时保留 Trace ID 和 Server Code 联系服务端排查",
		}
	} else {
		text = fmt.Sprintf("%s失败%s：%s；无法确认是否属于话题圈，回复尚未发送", step.label, codeSuffix, message)
		hint = "回复尚未发送；确认消息与会话信息可读取后重试，Thread 回复请使用 chat thread reply"
		if upstreamHint := strings.TrimSpace(upstream.hint); upstreamHint != "" {
			hint = "回复尚未发送；" + upstreamHint
		}
		if retryable == nil && reason == "topic_quote_guard_unavailable" {
			value := true
			retryable = &value
		}
	}

	details := map[string]any{}
	for key, value := range upstream.details {
		details[key] = value
	}
	details["failed_step"] = step.label
	details["reply_sent"] = false
	details["attempts"] = attempts
	details["upstream_message"] = message
	if upstream.reason != "" {
		details["upstream_reason"] = upstream.reason
	}
	if upstream.operation != "" && upstream.operation != step.operation() {
		details["upstream_operation"] = upstream.operation
	}

	serverKey := upstream.serverKey
	if serverKey == "" {
		serverKey = step.product
	}
	origin := upstream.origin
	if origin == "" {
		origin = "mcp_gateway"
	}
	opts := []apperrors.Option{
		apperrors.WithOperation(step.operation()),
		apperrors.WithReason(reason),
		apperrors.WithServerKey(serverKey),
		apperrors.WithOrigin(origin),
		apperrors.WithFailureStage(upstream.stage),
		apperrors.WithExecutionStarted(false),
		apperrors.WithHint(hint),
		apperrors.WithActions(actions...),
		apperrors.WithDetails(details),
		apperrors.WithServerDiag(upstream.diag),
		apperrors.WithCause(err),
	}
	if retryable != nil {
		opts = append(opts, apperrors.WithRetryable(*retryable))
	}
	if upstream.retryAfter != nil {
		opts = append(opts, apperrors.WithRetryAfterSeconds(*upstream.retryAfter))
	}
	if upstream.nextRetry != nil {
		opts = append(opts, apperrors.WithNextRetryAt(*upstream.nextRetry))
	}
	category := upstream.category
	if category == "" {
		category = apperrors.CategoryAPI
	}
	adapted := apperrors.NewAPI(text, opts...)
	var typed *apperrors.Error
	if errors.As(adapted, &typed) {
		typed.Category = category
	}
	return adapted
}

func topicQuoteGuardUpstreamFrom(err error) (topicQuoteGuardUpstream, bool) {
	var typed *apperrors.Error
	if errors.As(err, &typed) {
		upstream := topicQuoteGuardUpstream{
			category:   typed.Category,
			message:    typed.Message,
			reason:     typed.Reason,
			operation:  typed.Operation,
			serverKey:  typed.ServerKey,
			origin:     typed.Origin,
			stage:      typed.FailureStage,
			hint:       typed.Hint,
			actions:    typed.Actions,
			retryAfter: typed.RetryAfterSeconds,
			nextRetry:  typed.NextRetryAt,
			diag:       typed.ServerDiag,
			details:    typed.Details,
		}
		if typed.RetryableSet {
			value := typed.Retryable
			upstream.retryable = &value
		}
		return upstream, true
	}
	var cliErr *CLIError
	if errors.As(err, &cliErr) {
		switch cliErr.ExitCode() {
		case ExitAuth, ExitPermission:
			// Login and permission recovery depend on the original error.
			return topicQuoteGuardUpstream{}, false
		}
		return topicQuoteGuardUpstream{
			category: apperrors.CategoryAPI,
			message:  topicQuoteGuardCLIErrorMessage(cliErr),
			hint:     cliErr.Suggestion,
			diag:     apperrors.ServerDiagnostics{ServerErrorCode: strings.TrimSpace(cliErr.ServerCode)},
			details:  cliErr.Details,
		}, true
	}
	if apperrors.DeclaresClassification(err) || errors.Is(err, context.Canceled) {
		return topicQuoteGuardUpstream{}, false
	}
	return topicQuoteGuardUpstream{category: apperrors.CategoryAPI, message: err.Error()}, true
}

// topicQuoteGuardCLIErrorMessage extracts the upstream business message from a
// CLIError whose Message keeps the raw response body.
func topicQuoteGuardCLIErrorMessage(cliErr *CLIError) string {
	body := map[string]any{}
	if json.Unmarshal([]byte(cliErr.Message), &body) == nil {
		if message := strings.TrimSpace(businessErrorMessage(body)); message != "" {
			return message
		}
	}
	return cliErr.Message
}
