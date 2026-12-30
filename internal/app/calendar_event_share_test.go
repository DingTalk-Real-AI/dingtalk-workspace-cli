// Copyright 2026 Alibaba Group
// SPDX-License-Identifier: Apache-2.0

package app

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/pipeline"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/testseam"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/transport"
)

// Exercise the real runner and adapter: a helper-only mock misses synthesized success flags.
func TestCrossPlatformCoverageCalendarEventShareReceipt(t *testing.T) {
	home := t.TempDir()
	setTestHome(t, home)
	t.Setenv("DWS_CONFIG_DIR", home)
	t.Setenv("DWS_DISABLE_KEYCHAIN", "1")
	t.Setenv("DWS_NO_UPDATE_CHECK", "1")
	t.Setenv("DO_NOT_TRACK", "1")
	t.Setenv("DINGTALK_CALENDAR_MCP_URL", "https://calendar.example.test")
	testseam.Swap(t, &runnerResolveAuthSnapshot, func(*runtimeRunner, context.Context) (AccessTokenSnapshot, error) {
		return AccessTokenSnapshot{AccessToken: "fixture-only"}, nil
	})
	for _, tc := range []struct {
		name, text, want string
	}{
		{"empty object", `{}`, "submission_unknown"},
		{"missing success", `{"result":null}`, "submission_unknown"},
		{"string success", `{"success":"true"}`, "submission_unknown"},
		{"malformed", "ok", "submission_unknown"},
		{"confirmed", `{"success":true,"result":null}`, "success"},
		{"denied", `{"success":false,"errorCode":"320000","errorMsg":"PERMISSION_DENIED"}`, "business_error"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			testseam.Swap(t, &os.Args, []string{"dws", "calendar", "event", "share", "--id=event", "--open-conversation-id=cid", "--yes", "--format=json"})
			var stdout, stderr bytes.Buffer
			testseam.Swap(t, &rootNewRootCommandWithEngine, func(ctx context.Context, engine *pipeline.Engine) *cobra.Command {
				root := NewRootCommandWithEngine(ctx, engine)
				root.SetOut(&stdout)
				root.SetErr(&stderr)
				return root
			})
			calls := 0
			testseam.Swap(t, &runnerCallTool, func(_ *transport.Client, _ context.Context, _, tool string, _ map[string]any) (transport.ToolCallResult, error) {
				calls++
				if tool != "send_calendar_event_card" {
					t.Fatalf("unexpected tool %q", tool)
				}
				wire, err := json.Marshal(map[string]any{"content": []transport.ContentBlock{{Type: "text", Text: tc.text}}})
				if err != nil {
					t.Fatal(err)
				}
				var result transport.ToolCallResult
				if err := json.Unmarshal(wire, &result); err != nil {
					t.Fatal(err)
				}
				return result, nil
			})

			code := Execute()
			var env output.Envelope
			if err := json.Unmarshal(stdout.Bytes(), &env); err != nil || calls != 1 {
				t.Fatalf("calls=%d exit=%d decode=%v stdout=%s stderr=%s", calls, code, err, &stdout, &stderr)
			}
			if tc.want == "success" {
				if code != 0 || !env.OK || env.Outcome != output.OutcomeSuccess {
					t.Fatalf("expected success: exit=%d output=%s", code, &stdout)
				}
				return
			}
			if code == 0 || env.OK || env.Outcome != output.OutcomeFailure || env.Error == nil || env.Error.Subtype != tc.want {
				t.Fatalf("expected %s: exit=%d output=%s", tc.want, code, &stdout)
			}
			if tc.want == "business_error" {
				if env.Error.UpstreamCode != "320000" || !strings.Contains(env.Error.Message, "PERMISSION_DENIED") {
					t.Fatalf("lost business error: %s", &stdout)
				}
			} else if env.Error.Retryable || !strings.Contains(env.Error.Hint, "不要自动重试") {
				t.Fatalf("unsafe retry guidance: %s", &stdout)
			}
		})
	}
}
