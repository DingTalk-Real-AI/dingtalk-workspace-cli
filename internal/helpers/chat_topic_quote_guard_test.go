// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package helpers

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/testseam"
)

const topicQuoteGuardTestTraceID = "2104fdb917967806484665530e057a"

// topicQuoteGuardRateLimitError mirrors the typed error the runner produces
// when im/list_messages_by_ids answers 430104「操作频繁，请稍后再试」.
func topicQuoteGuardRateLimitError(opts ...apperrors.Option) error {
	base := []apperrors.Option{
		apperrors.WithOperation("tools/call"),
		apperrors.WithReason("business_error"),
		apperrors.WithServerKey("im"),
		apperrors.WithRetryable(false),
		apperrors.WithServerDiag(apperrors.ServerDiagnostics{
			ServerErrorCode: "430104",
			TraceID:         topicQuoteGuardTestTraceID,
		}),
	}
	return apperrors.NewAPI("操作频繁，请稍后再试", append(base, opts...)...)
}

func topicQuoteGuardOrdinaryResponses() map[string]string {
	return map[string]string{
		"im/list_messages_by_ids":    `{"result":{"messages":[{"openMessageId":"message-1","openConversationId":"cid"}]}}`,
		"chat/get_conversation_info": `{"success":true,"result":{"conversationInfo":{"openConversationId":"cid","convThreadEnabled":false}}}`,
	}
}

var topicQuoteGuardReplyArgs = []string{
	"message", "reply", "--conversation-id", "cid", "--ref-msg-id", "message-1",
	"--ref-sender", "DAAAAAAAAAAAiE", "--text", "收到",
}

func swapTopicQuoteGuardWait(t *testing.T) *[]time.Duration {
	t.Helper()
	waits := &[]time.Duration{}
	testseam.Swap(t, &topicQuoteGuardWait, func(ctx context.Context, d time.Duration) error {
		*waits = append(*waits, d)
		return ctx.Err()
	})
	return waits
}

func countTopicQuoteGuardCalls(caller *chatThreadCaller, tool string) int {
	count := 0
	for _, call := range caller.calls {
		if call.tool == tool {
			count++
		}
	}
	return count
}

func topicQuoteGuardErrorJSON(t *testing.T, err error) map[string]any {
	t.Helper()
	var buf bytes.Buffer
	if printErr := apperrors.PrintJSON(&buf, err); printErr != nil {
		t.Fatal(printErr)
	}
	var payload struct {
		Error map[string]any `json:"error"`
	}
	if jsonErr := json.Unmarshal(buf.Bytes(), &payload); jsonErr != nil {
		t.Fatalf("decode %s: %v", buf.String(), jsonErr)
	}
	return payload.Error
}

// #1717 验收场景 1：首次查消息返回 430104，退避后读取成功，最终只调用一次发送接口。
func TestCrossPlatformCoverageTopicQuoteGuardRetriesRateLimitedReadThenSendsOnce(t *testing.T) {
	for _, test := range []struct {
		name     string
		args     []string
		wantSend string
	}{
		{name: "personal reply", args: topicQuoteGuardReplyArgs, wantSend: "send_personal_message"},
		{name: "bot reply", args: []string{
			"message", "send-by-bot", "--robot-code", "robot-1", "--conversation-id", "cid",
			"--reply", "message-1", "--ref-sender", "DAAAAAAAAAAAiE", "--text", "收到",
		}, wantSend: "send_robot_group_message"},
	} {
		t.Run(test.name, func(t *testing.T) {
			waits := swapTopicQuoteGuardWait(t)
			caller := &chatThreadCaller{
				responses: topicQuoteGuardOrdinaryResponses(),
				errorQueues: map[string][]error{
					"im/list_messages_by_ids": {topicQuoteGuardRateLimitError()},
				},
			}
			if err := executeAtomicThreadCommand(t, caller, test.args...); err != nil {
				t.Fatal(err)
			}
			if got := countTopicQuoteGuardCalls(caller, "list_messages_by_ids"); got != 2 {
				t.Fatalf("list_messages_by_ids calls = %d, want 2: %#v", got, caller.calls)
			}
			if got := countTopicQuoteGuardCalls(caller, test.wantSend); got != 1 {
				t.Fatalf("%s calls = %d, want 1: %#v", test.wantSend, got, caller.calls)
			}
			if !reflect.DeepEqual(*waits, []time.Duration{time.Second}) {
				t.Fatalf("waits = %v, want [1s]", *waits)
			}
		})
	}
}

func TestCrossPlatformCoverageTopicQuoteGuardHonorsServerRetryAfter(t *testing.T) {
	waits := swapTopicQuoteGuardWait(t)
	caller := &chatThreadCaller{
		responses: topicQuoteGuardOrdinaryResponses(),
		errorQueues: map[string][]error{
			"im/list_messages_by_ids": {topicQuoteGuardRateLimitError(apperrors.WithRetryAfterSeconds(3))},
		},
	}
	if err := executeAtomicThreadCommand(t, caller, topicQuoteGuardReplyArgs...); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(*waits, []time.Duration{3 * time.Second}) {
		t.Fatalf("waits = %v, want [3s]", *waits)
	}
	if got := countTopicQuoteGuardCalls(caller, "send_personal_message"); got != 1 {
		t.Fatalf("send calls = %d, want 1", got)
	}
}

// The same 430104 code may also arrive as a business-error text body.
func TestCrossPlatformCoverageTopicQuoteGuardRetriesRateLimitedBusinessBody(t *testing.T) {
	waits := swapTopicQuoteGuardWait(t)
	responses := topicQuoteGuardOrdinaryResponses()
	caller := &chatThreadCaller{
		responses: responses,
		responseQueues: map[string][]string{
			"im/list_messages_by_ids": {
				`{"success":false,"errorCode":"430104","errorMsg":"操作频繁，请稍后再试"}`,
				responses["im/list_messages_by_ids"],
			},
		},
	}
	if err := executeAtomicThreadCommand(t, caller, topicQuoteGuardReplyArgs...); err != nil {
		t.Fatal(err)
	}
	if len(*waits) != 1 || countTopicQuoteGuardCalls(caller, "send_personal_message") != 1 {
		t.Fatalf("waits = %v calls = %#v", *waits, caller.calls)
	}
}

// #1717 验收场景 2：查消息持续限流，达到重试上限后退出，返回 430104 和可执行的重试提示，发送接口调用次数为 0。
func TestCrossPlatformCoverageTopicQuoteGuardStopsAfterBoundedRateLimitRetries(t *testing.T) {
	waits := swapTopicQuoteGuardWait(t)
	caller := &chatThreadCaller{
		responses: topicQuoteGuardOrdinaryResponses(),
		errors:    map[string]error{"im/list_messages_by_ids": topicQuoteGuardRateLimitError()},
	}
	err := executeAtomicThreadCommand(t, caller, topicQuoteGuardReplyArgs...)
	if err == nil {
		t.Fatal("expected rate limit error")
	}
	if got := countTopicQuoteGuardCalls(caller, "send_personal_message"); got != 0 {
		t.Fatalf("send calls = %d, want 0", got)
	}
	if got := countTopicQuoteGuardCalls(caller, "list_messages_by_ids"); got != topicQuoteGuardMaxRetries+1 {
		t.Fatalf("list calls = %d, want %d", got, topicQuoteGuardMaxRetries+1)
	}
	if len(*waits) != topicQuoteGuardMaxRetries || (*waits)[0] != time.Second {
		t.Fatalf("waits = %v", *waits)
	}
	var typed *apperrors.Error
	if !errors.As(err, &typed) {
		t.Fatalf("error = %T %v", err, err)
	}
	if typed.Reason == "topic_quote_reply_disabled" {
		t.Fatalf("read failure must not be reported as a confirmed topic: %v", err)
	}
	if typed.ExitCode() != 1 {
		t.Fatalf("exit code = %d, want 1", typed.ExitCode())
	}
	for _, want := range []string{"读取被引用消息", "限流", "430104", "操作频繁，请稍后再试", "回复尚未发送"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("message %q missing %q", err.Error(), want)
		}
	}
	payload := topicQuoteGuardErrorJSON(t, err)
	if payload["server_error_code"] != "430104" || payload["trace_id"] != topicQuoteGuardTestTraceID ||
		payload["retryable"] != true || payload["reason"] != "rate_limited" ||
		payload["operation"] != "im/list_messages_by_ids" || payload["execution_started"] != false {
		t.Fatalf("payload = %#v", payload)
	}
	if hint, _ := payload["hint"].(string); !strings.Contains(hint, "回复尚未发送") {
		t.Fatalf("hint = %q", hint)
	}
	details, _ := payload["details"].(map[string]any)
	if details["reply_sent"] != false || details["upstream_reason"] != "business_error" ||
		details["attempts"] != float64(topicQuoteGuardMaxRetries+1) {
		t.Fatalf("details = %#v", details)
	}
}

func TestCrossPlatformCoverageTopicQuoteGuardDoesNotWaitBeyondRetryAfterCap(t *testing.T) {
	waits := swapTopicQuoteGuardWait(t)
	caller := &chatThreadCaller{
		responses: topicQuoteGuardOrdinaryResponses(),
		errors: map[string]error{"im/list_messages_by_ids": topicQuoteGuardRateLimitError(
			apperrors.WithRetryAfterSeconds(int64(topicQuoteGuardMaxWait/time.Second) + 1))},
	}
	err := executeAtomicThreadCommand(t, caller, topicQuoteGuardReplyArgs...)
	if err == nil || len(*waits) != 0 || countTopicQuoteGuardCalls(caller, "list_messages_by_ids") != 1 {
		t.Fatalf("err = %v waits = %v calls = %#v", err, *waits, caller.calls)
	}
	payload := topicQuoteGuardErrorJSON(t, err)
	if payload["retry_after_seconds"] != float64(topicQuoteGuardMaxWait/time.Second+1) {
		t.Fatalf("retry_after_seconds not preserved: %#v", payload)
	}
}

// #1717 验收场景 3：查消息因无权限等不可重试错误失败，保留实际错误原因，发送接口调用次数为 0。
func TestCrossPlatformCoverageTopicQuoteGuardKeepsNonRetryableReadFailure(t *testing.T) {
	waits := swapTopicQuoteGuardWait(t)
	upstream := apperrors.NewAPI("无权限访问该消息",
		apperrors.WithOperation("tools/call"),
		apperrors.WithReason("permission_denied"),
		apperrors.WithServerKey("im"),
		apperrors.WithRetryable(false),
		apperrors.WithServerDiag(apperrors.ServerDiagnostics{ServerErrorCode: "403011", TraceID: "trace-403"}),
	)
	caller := &chatThreadCaller{
		responses: topicQuoteGuardOrdinaryResponses(),
		errors:    map[string]error{"im/list_messages_by_ids": upstream},
	}
	err := executeAtomicThreadCommand(t, caller, topicQuoteGuardReplyArgs...)
	if err == nil {
		t.Fatal("expected permission error")
	}
	if len(*waits) != 0 || countTopicQuoteGuardCalls(caller, "list_messages_by_ids") != 1 {
		t.Fatalf("non-retryable error was retried: waits = %v calls = %#v", *waits, caller.calls)
	}
	if got := countTopicQuoteGuardCalls(caller, "send_personal_message"); got != 0 {
		t.Fatalf("send calls = %d, want 0", got)
	}
	if !errors.Is(err, upstream) {
		t.Fatalf("upstream cause lost: %v", err)
	}
	for _, want := range []string{"读取被引用消息", "无权限访问该消息", "403011", "回复尚未发送"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("message %q missing %q", err.Error(), want)
		}
	}
	payload := topicQuoteGuardErrorJSON(t, err)
	if payload["reason"] != "permission_denied" || payload["retryable"] != false ||
		payload["server_error_code"] != "403011" || payload["trace_id"] != "trace-403" ||
		payload["code"] != float64(1) {
		t.Fatalf("payload = %#v", payload)
	}
}

func TestCrossPlatformCoverageTopicQuoteGuardKeepsConversationLookupFailure(t *testing.T) {
	waits := swapTopicQuoteGuardWait(t)
	caller := &chatThreadCaller{
		responses: topicQuoteGuardOrdinaryResponses(),
		errors:    map[string]error{"chat/get_conversation_info": topicQuoteGuardRateLimitError()},
	}
	err := executeAtomicThreadCommand(t, caller, topicQuoteGuardReplyArgs...)
	if err == nil || countTopicQuoteGuardCalls(caller, "send_personal_message") != 0 {
		t.Fatalf("err = %v calls = %#v", err, caller.calls)
	}
	if got := countTopicQuoteGuardCalls(caller, "list_messages_by_ids"); got != 1 {
		t.Fatalf("message lookup repeated on conversation retry: %d", got)
	}
	if len(*waits) != topicQuoteGuardMaxRetries {
		t.Fatalf("waits = %v", *waits)
	}
	payload := topicQuoteGuardErrorJSON(t, err)
	if payload["operation"] != "chat/get_conversation_info" || payload["server_error_code"] != "430104" {
		t.Fatalf("payload = %#v", payload)
	}
}

func TestCrossPlatformCoverageTopicQuoteGuardReportsMissingMessageDistinctly(t *testing.T) {
	caller := &chatThreadCaller{responses: map[string]string{
		"im/list_messages_by_ids": `{"success":true,"result":{"messages":[]}}`,
	}}
	err := executeAtomicThreadCommand(t, caller, topicQuoteGuardReplyArgs...)
	var typed *apperrors.Error
	if err == nil || !errors.As(err, &typed) || typed.Reason != "topic_quote_guard_unavailable" {
		t.Fatalf("error = %v", err)
	}
	for _, want := range []string{"不存在", "回复尚未发送"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("message %q missing %q", err.Error(), want)
		}
	}
	if typed.Details["guard_failure"] != "message_not_returned" {
		t.Fatalf("details = %#v", typed.Details)
	}
}

func TestCrossPlatformCoverageTopicQuoteGuardStopsRetryWhenContextCanceled(t *testing.T) {
	testseam.Swap(t, &topicQuoteGuardWait, func(context.Context, time.Duration) error {
		return context.Canceled
	})
	caller := &chatThreadCaller{
		responses: topicQuoteGuardOrdinaryResponses(),
		errors:    map[string]error{"im/list_messages_by_ids": topicQuoteGuardRateLimitError()},
	}
	err := executeAtomicThreadCommand(t, caller, topicQuoteGuardReplyArgs...)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want context.Canceled", err)
	}
	if countTopicQuoteGuardCalls(caller, "list_messages_by_ids") != 1 || countTopicQuoteGuardCalls(caller, "send_personal_message") != 0 {
		t.Fatalf("calls = %#v", caller.calls)
	}
}

func TestCrossPlatformCoverageTopicQuoteGuardDefaultWait(t *testing.T) {
	if err := topicQuoteGuardWait(context.Background(), 0); err != nil {
		t.Fatalf("zero wait = %v", err)
	}
	if err := topicQuoteGuardWait(context.Background(), time.Millisecond); err != nil {
		t.Fatalf("elapsed wait = %v", err)
	}
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	if err := topicQuoteGuardWait(canceled, time.Hour); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled wait = %v", err)
	}
}

func TestCrossPlatformCoverageTopicQuoteGuardReadDefaultsNilContext(t *testing.T) {
	testseam.Protect(t, &deps)
	caller := &chatThreadCaller{responses: topicQuoteGuardOrdinaryResponses()}
	InitDeps(caller)
	var ctx context.Context
	raw, err := readTopicQuoteGuard(ctx, topicQuoteGuardMessageStep, map[string]any{"openMsgIds": []string{"message-1"}})
	if err != nil || !strings.Contains(raw, "message-1") {
		t.Fatalf("raw = %q err = %v", raw, err)
	}
}

func TestCrossPlatformCoverageTopicQuoteGuardReadFailedAdaptsUpstreamShapes(t *testing.T) {
	step := topicQuoteGuardMessageStep

	t.Run("auth and cancellation pass through", func(t *testing.T) {
		for _, upstream := range []error{
			&CLIError{Code: CodeAuthTokenExpired, Message: "token expired"},
			&CLIError{Code: CodeAuthPermission, Message: "no permission"},
			context.Canceled,
		} {
			if got := topicQuoteGuardReadFailed(step, upstream, false, 1); got != upstream {
				t.Fatalf("got %v, want unchanged %v", got, upstream)
			}
		}
	})

	t.Run("plain error", func(t *testing.T) {
		err := topicQuoteGuardReadFailed(step, errors.New("boom"), false, 1)
		var typed *apperrors.Error
		if !errors.As(err, &typed) || typed.Category != apperrors.CategoryAPI ||
			typed.Reason != "topic_quote_guard_unavailable" || !typed.Retryable {
			t.Fatalf("error = %#v", err)
		}
		if !strings.Contains(err.Error(), "boom") || !strings.Contains(err.Error(), "回复尚未发送") {
			t.Fatalf("message = %q", err.Error())
		}
	})

	t.Run("typed error without message or category", func(t *testing.T) {
		next := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
		upstream := &apperrors.Error{
			Details:     map[string]any{"upstream_key": "kept"},
			NextRetryAt: &next,
		}
		err := topicQuoteGuardReadFailed(step, upstream, false, 1)
		var typed *apperrors.Error
		if !errors.As(err, &typed) || typed.Category != apperrors.CategoryAPI {
			t.Fatalf("error = %#v", err)
		}
		if !strings.Contains(err.Error(), "未返回错误信息") || typed.Details["upstream_key"] != "kept" ||
			typed.NextRetryAt == nil || !typed.NextRetryAt.Equal(next) {
			t.Fatalf("typed = %#v", typed)
		}
	})

	t.Run("CLIError business body", func(t *testing.T) {
		upstream := &CLIError{
			Code:       CodeMCPToolError,
			Message:    `{"success":false,"errorCode":"430104","errorMsg":"操作频繁，请稍后再试"}`,
			ServerCode: "430104",
		}
		rateLimited, _ := topicQuoteGuardRateLimit(upstream)
		if !rateLimited {
			t.Fatal("CLIError 430104 must be recognised as rate limiting")
		}
		err := topicQuoteGuardReadFailed(step, upstream, rateLimited, 3)
		var typed *apperrors.Error
		if !errors.As(err, &typed) || typed.Reason != "rate_limited" || typed.ServerDiag.ServerErrorCode != "430104" {
			t.Fatalf("error = %#v", err)
		}
		if !strings.Contains(err.Error(), "操作频繁，请稍后再试") || strings.Contains(err.Error(), "errorMsg") {
			t.Fatalf("message = %q", err.Error())
		}
	})
}
