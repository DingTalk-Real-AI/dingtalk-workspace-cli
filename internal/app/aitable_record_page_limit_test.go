// Copyright 2026 Alibaba Group
// SPDX-License-Identifier: Apache-2.0

package app

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/aitableprotocol"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/audit"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/executor"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/testseam"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/transport"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/pkg/authretry"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/pkg/edition"
)

func TestCrossPlatformCoverageRecordQueryPageLimitPreventsImplicitReplay(t *testing.T) {
	t.Setenv("DWS_CONFIG_DIR", t.TempDir())
	old := edition.Get()
	t.Cleanup(func() { edition.Override(old) })
	edition.Override(&edition.Hooks{})

	scopeErr := apperrors.NewAuth("aitable:read", apperrors.WithReason("insufficient_scope"))
	for _, tc := range []struct {
		name    string
		bounded bool
		result  transport.ToolCallResult
		err     error
	}{
		{name: "bounded transport", bounded: true, err: scopeErr},
		{name: "legacy transport", err: scopeErr},
		{name: "bounded business", bounded: true, result: transport.ToolCallResult{IsError: true, Blocks: []transport.ContentBlock{{Text: "missing_scope aitable:read"}}}},
		{name: "legacy business", result: transport.ToolCallResult{IsError: true, Blocks: []transport.ContentBlock{{Text: "missing_scope aitable:read"}}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			if tc.bounded {
				ctx = aitableprotocol.WithSingleRecordPageRequest(ctx)
			}
			replay := errors.New("PAT recovery called")
			testseam.Swap(t, &runnerRetryWithPatAuthRetry, func(context.Context, executor.Runner, executor.Invocation, *PatScopeError, string, io.Writer) (executor.Result, error) {
				return executor.Result{}, replay
			})
			calls := 0
			client := transport.NewClient(nil)
			testseam.Swap(t, &runnerCallTool, func(client *transport.Client, _ context.Context, _, _ string, _ map[string]any) (transport.ToolCallResult, error) {
				calls++
				if client.MaxRetries != 0 {
					t.Fatal("tools/call unexpectedly retries at the transport layer")
				}
				if tc.bounded && !errors.Is(client.HTTPClient.CheckRedirect(&http.Request{}, nil), http.ErrUseLastResponse) {
					t.Fatal("a bounded request followed a redirect")
				}
				return tc.result, tc.err
			})
			r := &runtimeRunner{transport: client, globalFlags: &GlobalFlags{Token: "fixture-only"}, auditSink: audit.NopSink{}}
			_, err := r.executeInvocation(ctx, "https://fixture.test", executor.Invocation{CanonicalProduct: "aitable", Tool: "query_records"})
			if calls != 1 {
				t.Fatalf("wire calls: %d", calls)
			}
			if tc.bounded {
				var typed *apperrors.Error
				if !errors.As(err, &typed) || !isPatScopeError(err) || (tc.err != nil && !errors.Is(err, tc.err)) {
					t.Fatalf("expected original permission rejection, got %v", err)
				}
			} else if !errors.Is(err, replay) {
				t.Fatalf("legacy PAT recovery changed: %v", err)
			}
		})
	}
}

func TestCrossPlatformCoverageRecordQueryPageLimitPreventsAuthHooksFromReplaying(t *testing.T) {
	t.Setenv("DWS_CONFIG_DIR", t.TempDir())
	old := edition.Get()
	t.Cleanup(func() { edition.Override(old) })
	pat := &apperrors.PATError{RawJSON: `{"code":"PAT_NO_PERMISSION"}`}
	expired := apperrors.NewAuth("token expired", apperrors.WithReason("http_401"))
	refresh := &authretry.AuthRefreshRequired{Cause: expired}
	for _, scenario := range []string{"legacy HTTP", "bounded HTTP", "edition PAT", "structured PAT", "edition refresh"} {
		t.Run(scenario, func(t *testing.T) {
			ctx := context.Background()
			if scenario != "legacy HTTP" {
				ctx = aitableprotocol.WithSingleRecordPageRequest(ctx)
			}
			var authCalls int
			edition.Override(&edition.Hooks{
				OnAuthError: func(string, error) error {
					authCalls++
					return refresh
				},
				ClassifyToolResult: func(map[string]any) error {
					switch scenario {
					case "edition PAT":
						return pat
					case "edition refresh":
						return refresh
					}
					return nil
				},
			})
			testseam.Swap(t, &runnerHandlePatAuthCheck, func(context.Context, *runtimeRunner, executor.Invocation, *apperrors.PATError, string, io.Writer) (executor.Result, error) {
				t.Fatal("bounded page requested PAT authorization")
				return executor.Result{}, nil
			})
			var calls int
			testseam.Swap(t, &runnerCallTool, func(*transport.Client, context.Context, string, string, map[string]any) (transport.ToolCallResult, error) {
				calls++
				switch scenario {
				case "legacy HTTP", "bounded HTTP":
					return transport.ToolCallResult{}, expired
				case "structured PAT":
					return transport.ToolCallResult{Content: map[string]any{"code": "PAT_NO_PERMISSION", "data": map[string]any{"flowId": "fixture"}}}, nil
				}
				return transport.ToolCallResult{}, nil
			})
			flags := &GlobalFlags{Token: "fixture-only"}
			if scenario == "edition refresh" {
				flags.Token = ""
				testseam.Swap(t, &runnerResolveAuthSnapshot, func(*runtimeRunner, context.Context) (AccessTokenSnapshot, error) {
					return AccessTokenSnapshot{AccessToken: "fixture-oauth"}, nil
				})
				testseam.Swap(t, &runnerForceRefreshRejectedAccessToken, func(context.Context, string, string) (string, error) {
					t.Fatal("bounded page attempted to refresh the default OAuth identity")
					return "", nil
				})
			}
			r := &runtimeRunner{transport: transport.NewClient(nil), globalFlags: flags, auditSink: audit.NopSink{}}
			_, err := r.executeInvocation(ctx, "https://fixture.test", executor.Invocation{CanonicalProduct: "aitable", Tool: "query_records"})
			wantAuthCalls := 0
			if scenario == "legacy HTTP" {
				wantAuthCalls = 1
			}
			if calls != 1 || authCalls != wantAuthCalls {
				t.Fatalf("wire calls=%d, auth hook calls=%d, err=%v", calls, authCalls, err)
			}
			if scenario == "edition PAT" || scenario == "structured PAT" {
				if apperrors.AsPatAuthCheckError(err) == nil {
					t.Fatalf("expected PAT error, got %v", err)
				}
			} else if !errors.Is(err, expired) {
				t.Fatalf("expected original auth failure, got %v", err)
			}
		})
	}
}

func TestCrossPlatformCoverageRecordQueryPageLimitHelpAndSchema(t *testing.T) {
	root := NewRootCommand()
	leaf, _, err := root.Find([]string{"aitable", "+record-query"})
	if err != nil {
		t.Fatal(err)
	}
	flag := leaf.Flags().Lookup("page-limit")
	if flag == nil || flag.Value.Type() != "int" || !strings.Contains(flag.Usage, "正整数") {
		t.Fatalf("unexpected Help flag: %v", flag)
	}
	for _, args := range [][]string{
		{"--cli-path", "aitable +record-query"},
		{"--cli-path", "aitable +record-query", "--compact"},
	} {
		tool := executeShortcutSchemaQuery(t, args...)
		parameters, _ := tool["parameters"].(map[string]any)
		pageLimit, _ := parameters["page-limit"].(map[string]any)
		description, _ := pageLimit["description"].(string)
		if !strings.Contains(description, "正整数") || !strings.Contains(description, "分页请求次数") {
			t.Fatalf("schema flags drifted: %#v", pageLimit)
		}
	}
}

func TestCrossPlatformCoverageRecordQueryPageLimitRejectsMultipleProfiles(t *testing.T) {
	testseam.Swap(t, &runnerResolveMultiProfileSelections, func(string, string) ([]multiProfileSelection, bool, error) {
		return nil, true, nil
	})
	ctx := aitableprotocol.WithSingleRecordPageRequest(context.Background())
	_, err := (&runtimeRunner{}).Run(ctx, executor.Invocation{CanonicalProduct: "aitable", Tool: "query_records"})
	if err == nil || apperrors.ExitCode(err) != apperrors.ExitCodeValidation || !strings.Contains(err.Error(), "--page-limit") {
		t.Fatalf("expected page-limit validation before profile fan-out, got %v", err)
	}
}
