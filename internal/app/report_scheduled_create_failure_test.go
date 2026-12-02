// Copyright 2026 Alibaba Group
// SPDX-License-Identifier: Apache-2.0

package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/audit"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/helpers"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/testseam"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/transport"
)

// TestCrossPlatformCoverageReportScheduledCreateRunnerFailureDelivery 走真实
// root→toolCallerAdapter→runtimeRunner 链路（CR C1）：runner 对无细分诊断的
// isError/success:false 返回 *apperrors.Error，定时创建必须保留
// execution_started=true、operation 与回读语义；服务端细分诊断、鉴权类别与
// 显式 execution_started 不得被改写。
func TestCrossPlatformCoverageReportScheduledCreateRunnerFailureDelivery(t *testing.T) {
	const readback = "用 dws report scheduled list 核对是否实际创建"
	contents := `[{"key":"Done","sort":"0","content":"work","contentType":"markdown","type":"1"}]`
	for _, tc := range []struct {
		name          string
		body          string
		isError       bool
		wantReason    string
		wantCategory  apperrors.Category
		wantStarted   *bool
		wantOperation string
		wantReadback  bool
		wantMessage   string
	}{
		{
			name:          "business_error",
			body:          `{"success":false,"errorMsg":"计划时间过远"}`,
			wantReason:    "business_error",
			wantCategory:  apperrors.CategoryAPI,
			wantStarted:   boolPtr(true),
			wantOperation: "report/create_report",
			wantReadback:  true,
			wantMessage:   "计划时间过远",
		},
		{
			name:          "mcp_tool_error",
			body:          `{"message":"服务端内部错误"}`,
			isError:       true,
			wantReason:    "mcp_tool_error",
			wantCategory:  apperrors.CategoryAPI,
			wantStarted:   boolPtr(true),
			wantOperation: "report/create_report",
			wantReadback:  true,
		},
		{
			name:         "classified_param_error",
			body:         `{"success":false,"errorMsg":"参数错误","errorCode":"PARAM_ERROR"}`,
			wantReason:   "invalid_request",
			wantCategory: apperrors.CategoryAPI,
			wantStarted:  nil,
		},
		{
			name:         "auth_category",
			body:         `{"success":false,"errorMsg":"权限不足","error":{"type":"AUTH"}}`,
			wantReason:   "business_error",
			wantCategory: apperrors.CategoryAuth,
			wantStarted:  nil,
		},
		{
			name:          "explicit_execution_started_false",
			body:          `{"success":false,"errorMsg":"服务端明确未执行","error":{"execution_started":false}}`,
			wantReason:    "business_error",
			wantCategory:  apperrors.CategoryAPI,
			wantStarted:   boolPtr(false),
			wantOperation: "report/create_report",
			wantReadback:  true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("DWS_CONFIG_DIR", t.TempDir())
			// ExecuteC bypasses the CLI logger teardown; close before TempDir cleanup.
			t.Cleanup(CloseFileLogger)
			// runSingle prefetches the runtime token in a background goroutine;
			// the real token manager writes into DWS_CONFIG_DIR and would race
			// the TempDir cleanup. Stub the seam and join it before restore.
			prefetchDone := make(chan struct{})
			testseam.Swap(t, &runnerGetCachedRuntimeToken, func(context.Context) (string, error) {
				defer close(prefetchDone)
				return "fixture-token", nil
			})
			t.Cleanup(func() {
				select {
				case <-prefetchDone:
				case <-time.After(5 * time.Second):
					t.Error("token prefetch did not finish before restoring its stub")
				}
			})
			calls := 0
			testseam.Swap(t, &runnerCallTool, func(_ *transport.Client, _ context.Context, _, tool string, args map[string]any) (transport.ToolCallResult, error) {
				calls++
				if tool != "create_report" || args["scheduledSendTime"] != "2026-10-21T09:00:00+08:00" {
					t.Fatalf("changed scheduled create: %s %#v", tool, args)
				}
				wire, err := json.Marshal(map[string]any{
					"content": []any{map[string]any{"type": "text", "text": tc.body}},
					"isError": tc.isError,
				})
				if err != nil {
					t.Fatal(err)
				}
				var result transport.ToolCallResult
				if err := json.Unmarshal(wire, &result); err != nil {
					t.Fatal(err)
				}
				return result, nil
			})
			args := []string{
				"report", "entry", "submit",
				"--template-id=template", "--contents=" + contents,
				"--to-user-ids=u1", "--scheduled-send-time=2026-10-21T09:00:00+08:00",
				"--format=json",
			}
			testseam.Swap(t, &os.Args, append([]string{"dws"}, args...))
			root := NewRootCommand()
			flags := &GlobalFlags{Token: "fixture-only", Format: "json"}
			runner := &runtimeRunner{transport: transport.NewClient(nil), globalFlags: flags, auditSink: audit.NopSink{}}
			helpers.InitDepsForTest(t, newToolCallerAdapter(runner, flags))
			var buf bytes.Buffer
			root.SetOut(&buf)
			root.SetErr(&buf)
			root.SetArgs(args)
			_, err := root.ExecuteC()
			if err == nil || calls != 1 {
				t.Fatalf("expected one failed scheduled create: %v calls=%d", err, calls)
			}
			var typed *apperrors.Error
			if !errors.As(err, &typed) {
				t.Fatalf("scheduled create error not structured: %v", err)
			}
			if typed.Reason != tc.wantReason || typed.Category != tc.wantCategory {
				t.Fatalf("reason/category=%q/%q want %q/%q", typed.Reason, typed.Category, tc.wantReason, tc.wantCategory)
			}
			switch {
			case tc.wantStarted == nil:
				if typed.ExecutionStarted != nil {
					t.Fatalf("classified error gained execution_started=%v", *typed.ExecutionStarted)
				}
			case typed.ExecutionStarted == nil || *typed.ExecutionStarted != *tc.wantStarted:
				t.Fatalf("execution_started=%v want %v", typed.ExecutionStarted, *tc.wantStarted)
			}
			if tc.wantOperation != "" && typed.Operation != tc.wantOperation {
				t.Fatalf("operation=%q want %q", typed.Operation, tc.wantOperation)
			}
			if tc.wantMessage != "" && typed.Message != tc.wantMessage {
				t.Fatalf("message=%q want %q", typed.Message, tc.wantMessage)
			}
			found := false
			for _, action := range typed.Actions {
				if action == readback {
					found = true
				}
			}
			if found != tc.wantReadback {
				t.Fatalf("readback action present=%t want %t: %#v", found, tc.wantReadback, typed.Actions)
			}
			if tc.wantStarted != nil && *tc.wantStarted {
				if !typed.RetryableSet || typed.Retryable {
					t.Fatalf("unknown-effect write marked retryable: %+v", typed)
				}
				info := errorInfoFromExecutionError(err)
				if info.ExecutionStarted == nil || !*info.ExecutionStarted {
					t.Fatalf("failure envelope lost execution_started: %#v", info)
				}
			}
		})
	}
}

func boolPtr(value bool) *bool { return &value }
