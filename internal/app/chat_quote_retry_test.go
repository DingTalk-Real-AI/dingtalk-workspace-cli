// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0

package app

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/audit"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/executor"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/helpers"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/transport"
	"github.com/spf13/cobra"
)

// Exercise the real tools/call decoder, runner, reply preflight and error emitter.
// Fake time lets us check every retry interval without sleeping in CI.
func TestCrossPlatformCoverageChatQuoteRetryAfter(t *testing.T) {
	for _, tc := range []struct {
		name, result, header, hint string
		seconds                    int
	}{
		{"business", `{"content":{"success":false,"errorCode":430104,"errorMsg":"操作频繁","traceId":"trace","retry_after_seconds":3}}`, "", "等待 3 秒后重试", 3},
		{"tool error", `{"isError":true,"content":{"message":"操作频繁","error":{"code":"430104","trace_id":"trace","retryAfterSeconds":"4","hint":"等待下一窗口"}}}`, "", "等待下一窗口", 4},
		{"HTTP 429", "", "5", "等待 5 秒后重试", 5},
		{"long delay", "", "120", "等待 120 秒后重试", 120},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("DWS_CONFIG_DIR", t.TempDir())
			var attempts []time.Duration
			var start time.Time
			client := transport.NewClient(&http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
				defer req.Body.Close()
				var request struct{ Params struct{ Name string } }
				if err := json.NewDecoder(req.Body).Decode(&request); err != nil || request.Params.Name != "list_messages_by_ids" {
					t.Fatalf("expected only preflight reads, got %q (%v)", request.Params.Name, err)
				}
				attempts = append(attempts, time.Since(start))
				resp := &http.Response{StatusCode: http.StatusOK, Header: make(http.Header)}
				body := `{"jsonrpc":"2.0","id":3,"result":` + tc.result + `}`
				if tc.header != "" {
					resp.StatusCode = http.StatusTooManyRequests
					resp.Header.Set("Retry-After", tc.header)
					resp.Header.Set("X-Trace-Id", "trace")
					body = ""
				}
				resp.Body = io.NopCloser(strings.NewReader(body))
				return resp, nil
			})})
			flags := &GlobalFlags{Token: "fixture-only", Format: "json"}
			rt := &runtimeRunner{transport: client, globalFlags: flags, auditSink: audit.NopSink{}}
			runner := &mockRunner{runFunc: func(ctx context.Context, inv executor.Invocation) (executor.Result, error) {
				return rt.executeInvocation(ctx, "https://quote-test.invalid", inv)
			}}
			helpers.InitDepsForTest(t, newToolCallerAdapter(runner, flags))
			root := &cobra.Command{Use: "dws", SilenceUsage: true, SilenceErrors: true}
			root.AddCommand(helpers.NewPublicCommands(runner)...)
			root.SetArgs([]string{"chat", "message", "reply", "--conversation-id", "cid", "--ref-msg-id", "m", "--ref-sender", "DAAAAAAAAAAAiE", "--text", "回复"})
			synctest.Test(t, func(t *testing.T) {
				start = time.Now()
				err := corecmd.ExecuteForTest(root)
				if err == nil {
					t.Fatal("expected preflight failure")
				}
				delay := time.Duration(min(tc.seconds, 10)) * time.Second
				if !slices.Equal(attempts, []time.Duration{0, delay, 2 * delay}) {
					t.Errorf("read attempts at %v, want two %v waits", attempts, delay)
				}
				exit, envelope := emitChatResultWireForTest(t, output.FailureWithExitCode(errorInfoFromExecutionError(err), apperrors.ExitCode(err)))
				info, _ := envelope["error"].(map[string]any)
				hint, _ := info["hint"].(string)
				message, _ := info["message"].(string)
				if exit != 1 || info["operation"] != "im/list_messages_by_ids" || info["trace_id"] != "trace" ||
					info["retryable"] != true || info["retry_after_seconds"] != float64(tc.seconds) ||
					!strings.Contains(hint, tc.hint) || !strings.Contains(message, "尚未发送") ||
					(tc.header == "" && info["upstream_code"] != "430104") || (tc.header != "" && info["http_status"] != float64(429)) {
					t.Fatalf("lost retry guidance: %#v", envelope)
				}
			})
		})
	}
}
