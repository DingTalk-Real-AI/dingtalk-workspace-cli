// Copyright 2026 Alibaba Group
// SPDX-License-Identifier: Apache-2.0

package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/helpers"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/pipeline"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/testseam"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/pkg/edition"
	"github.com/spf13/cobra"
)

type pagingWireCaller struct {
	calls int
	fail  int
	cause error
}

func (c *pagingWireCaller) CallTool(_ context.Context, _, _ string, args map[string]any) (*edition.ToolResult, error) {
	c.calls++
	if c.calls == c.fail {
		return nil, c.cause
	}
	text := `{"result":{"messages":[{"id":"first"}],"hasMore":true,"nextCursor":"resume"}}`
	if args["cursor"] == "resume" {
		text = `{"result":{"messages":[{"id":"second"}],"hasMore":true,"nextCursor":"third"}}`
	}
	return &edition.ToolResult{Content: []edition.ContentBlock{{Type: "text", Text: text}}}, nil
}

func (*pagingWireCaller) Format() string { return "json" }
func (*pagingWireCaller) DryRun() bool   { return false }
func (*pagingWireCaller) Fields() string { return "" }
func (*pagingWireCaller) JQ() string     { return "" }

func TestCrossPlatformCoveragePagedReadCancellationOverridesRetry(t *testing.T) {
	limited := apperrors.NewAPI("busy", apperrors.WithRetryable(true),
		apperrors.WithRetryAfterSeconds(17), apperrors.WithNextRetryAt(time.Unix(1700000000, 0)))
	err := &helpers.PagedReadFailure{
		Cause:         errors.Join(limited, context.Canceled),
		PartialResult: map[string]any{"count": 1},
	}
	info := errorInfoFromExecutionError(err)
	if info.Retryable || info.RetryAfterSeconds != nil || info.NextRetryAt != "" ||
		info.ExitCode != 1 || info.Type != "api" || info.Details["partialResult"] == nil {
		t.Fatalf("canceled page advertised a retry or lost its result: %#v", info)
	}
	caller := &pagingWireCaller{fail: 2, cause: err.Cause}
	code, stdout, stderr := runPagingWireCLI(t, output.RolloutUnifiedActive, caller)
	var wire map[string]any
	if code != 1 || stderr != "" || json.Unmarshal([]byte(stdout), &wire) != nil {
		t.Fatalf("exit=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
	body := wire["error"].(map[string]any)
	if body["retryable"] == true || body["retry_after_seconds"] != nil || body["next_retry_at"] != nil ||
		body["details"].(map[string]any)["partialResult"] == nil {
		t.Fatalf("cancellation retry metadata leaked: %s", stdout)
	}
}

func TestCrossPlatformCoveragePagedReadFailurePreservesWireAndExitCode(t *testing.T) {
	limited := apperrors.NewAPI("rate limited", apperrors.WithReason("busy"),
		apperrors.WithRetryable(true), apperrors.WithRetryAfterSeconds(17),
		apperrors.WithDetails(map[string]any{"upstream": "fixture"}))
	auth := &helpers.CLIError{Code: helpers.CodeAuthTokenExpired, Message: "HTTP 401"}
	pat := &helpers.PATError{RawJSON: `{"success":false,"code":"PAT_NO_PERMISSION","data":{}}`}
	for _, rollout := range []output.RolloutState{output.RolloutLegacyOnly, output.RolloutUnifiedActive} {
		for _, tc := range []struct {
			name     string
			failPage int
			cause    error
			exit     int
			category string
		}{
			{name: "limited read"},
			{name: "first-page API failure", failPage: 1, cause: limited, exit: 1, category: "api"},
			{name: "later API failure", failPage: 2, cause: limited, exit: 1, category: "api"},
			{name: "later 401", failPage: 2, cause: auth, exit: 2, category: "auth"},
			{name: "later PAT failure", failPage: 2, cause: pat, exit: 4, category: "permission"},
		} {
			t.Run(string(rollout)+"/"+tc.name, func(t *testing.T) {
				caller := &pagingWireCaller{fail: tc.failPage, cause: tc.cause}
				code, stdout, stderr := runPagingWireCLI(t, rollout, caller)
				if code != tc.exit {
					t.Fatalf("exit=%d want %d stdout=%s stderr=%s", code, tc.exit, stdout, stderr)
				}
				if tc.failPage == 1 && rollout == output.RolloutLegacyOnly {
					if stdout != "" || !strings.Contains(stderr, `"code": 1`) {
						t.Fatalf("legacy first-page error stdout=%q stderr=%q", stdout, stderr)
					}
					return
				}
				var wire map[string]any
				if err := json.Unmarshal([]byte(stdout), &wire); err != nil {
					t.Fatalf("stdout must have one JSON document: %v\n%s", err, stdout)
				}
				if rollout == output.RolloutLegacyOnly {
					if wire["outcome"] != nil || wire["paging"] == nil {
						t.Fatalf("legacy output changed shape: %s", stdout)
					}
					if tc.cause == pat {
						if strings.TrimSpace(stderr) != pat.RawJSON {
							t.Fatalf("legacy PAT receipt changed: %q", stderr)
						}
					} else if tc.failPage == 2 && !strings.Contains(stderr, "pagination stopped at page 2") {
						t.Fatalf("legacy pagination diagnostic lost: %q", stderr)
					}
					return
				}
				if stderr != "" {
					t.Fatalf("unified emitted a legacy error: %q", stderr)
				}
				if tc.failPage == 0 {
					data := wire["data"].(map[string]any)
					state := data["paging"].(map[string]any)
					if wire["outcome"] != "success" || state["complete"] != false ||
						state["stopReason"] != "page_limit" || len(state["warnings"].([]any)) != 1 || caller.calls != 2 {
						t.Fatalf("unified page limit: %s", stdout)
					}
					return
				}
				body := wire["error"].(map[string]any)
				details, _ := body["details"].(map[string]any)
				if wire["outcome"] != "failure" || wire["data"] != nil ||
					body["type"] != tc.category || body["exit_code"] != float64(tc.exit) {
					t.Fatalf("unified error lost the cause: %s", stdout)
				}
				if tc.cause == limited && (body["retry_after_seconds"] != float64(17) || details["upstream"] != "fixture") {
					t.Fatalf("upstream error fields lost: %s", stdout)
				}
				if tc.failPage == 1 {
					if details["partialResult"] != nil || caller.calls != 1 {
						t.Fatalf("first-page failure published partial data: %s", stdout)
					}
					return
				}
				partial := details["partialResult"].(map[string]any)
				rows := partial["result"].(map[string]any)["messages"].([]any)
				state := partial["paging"].(map[string]any)
				if len(rows) != 1 || rows[0].(map[string]any)["id"] != "first" ||
					state["lastCursor"] != "resume" || state["complete"] != false {
					t.Fatalf("partial result lost: %s", stdout)
				}
			})
		}
	}
}

func runPagingWireCLI(t *testing.T, rollout output.RolloutState, caller *pagingWireCaller) (int, string, string) {
	t.Helper()
	home := t.TempDir()
	setTestHome(t, home)
	t.Setenv("DWS_CONFIG_DIR", home)
	t.Cleanup(CloseFileLogger)
	errorsFile, err := os.CreateTemp(home, "paging-stderr-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = errorsFile.Close() })
	testseam.Swap(t, &os.Stderr, errorsFile)
	args := []string{"--page-all", "--page-limit", "2", "--page-delay", "0", "--format", "json"}
	testseam.Swap(t, &os.Args, append([]string{"dws"}, args...))
	testseam.Swap(t, &rootNormalizeProcessProfileArgs, func() func() { return func() {} })
	testseam.Swap(t, &rootRunPreParse, func(*cobra.Command, *pipeline.Engine) error { return nil })
	testseam.Swap(t, &rootExecuteCommand, corecmd.ExecuteCForTest)
	helpers.InitDepsForTest(t, caller)
	var stdout bytes.Buffer
	helpers.GetFormatter().SetWriters(&stdout, errorsFile)
	testseam.Swap(t, &rootNewRootCommandWithEngine, func(ctx context.Context, _ *pipeline.Engine) *cobra.Command {
		cmd := &cobra.Command{
			Use: "dws", SilenceErrors: true, SilenceUsage: true,
			RunE: func(cmd *cobra.Command, _ []string) error {
				return helpers.RunPagedMCPCommand(cmd, helpers.PagedMCPCommandConfig{
					ServerID: "chat", ToolName: "search_messages",
					ItemPath: "result.messages", CursorPath: "result.nextCursor", HasMorePath: "result.hasMore",
					CursorArg: "cursor", BuildArgs: func(*cobra.Command) (map[string]any, error) { return map[string]any{}, nil },
					Fallback: func(map[string]any) error { return nil },
				})
			},
		}
		cmd.SetContext(ctx)
		cmd.SetOut(&stdout)
		cmd.SetErr(errorsFile)
		cmd.SetArgs(args)
		cmd.Flags().String("format", "json", "")
		helpers.AddPagedMCPFlags(cmd)
		output.SetCommandRollout(cmd, rollout)
		if rollout == output.RolloutUnifiedActive {
			cmd.PostRunE = func(cmd *cobra.Command, _ []string) error {
				_, _, err := output.EmitStoredResult(cmd)
				return err
			}
		}
		return cmd
	})
	code := Execute()
	if _, err := errorsFile.Seek(0, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	stderr, err := io.ReadAll(errorsFile)
	if err != nil {
		t.Fatal(err)
	}
	return code, stdout.String(), string(stderr)
}
