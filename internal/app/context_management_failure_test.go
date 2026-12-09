package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"reflect"
	"strings"
	"testing"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/transport"
)

func TestCrossPlatformCoverageContextManagementExplicitVersion(t *testing.T) {
	for _, tc := range []struct {
		argv []string
		key  string
	}{
		{[]string{"archive", "--archived=false", "--expected-generation", "9007199254740993"}, "expectedGeneration"},
		{[]string{"acl", "set", "--enabled=false", "--expected-access-version", "1"}, "expectedAccessVersion"},
	} {
		f := &contextManagementFixture{}
		_, err := f.run(t, false, append(tc.argv, "--context-set", "cs-test", "--idempotency-key", "replay-key")...)
		if err != nil {
			t.Fatal(err)
		}
		if len(f.calls) != 1 || f.calls[0].args[tc.key] == nil {
			t.Fatalf("explicit version must skip snapshot: %v", f.calls)
		}
	}
	for _, version := range []string{"-1", "1.5", "9223372036854775808", "", "1e3"} {
		f := &contextManagementFixture{}
		_, err := f.run(t, true, "archive", "--context-set", "cs-test", "--archived=true", "--expected-generation", version)
		if err == nil || f.discoveries != 0 {
			t.Fatalf("invalid version %q: %v", version, err)
		}
	}
}

func TestCrossPlatformCoverageContextDatasetRemoveUsesOptionalGeneration(t *testing.T) {
	calls := 0
	r := &contextRuntime{sessionFn: func(_ context.Context, mcp string, scope []string) (contextSession, error) {
		if mcp != contextSourceMCPID || !reflect.DeepEqual(scope, []string{learningDatasetID}) {
			t.Fatalf("unexpected scope: %s %v", mcp, scope)
		}
		return contextSession{invoke: func(_ context.Context, tool string, args map[string]any) (transport.ToolCallResult, error) {
			calls++
			if tool != contextSourceRemoveTool || args["expectedGeneration"] != nil ||
				args["contextSetId"] != learningDatasetID || args["sourceScopeId"] != "source-a" {
				t.Fatalf("unexpected request: %s %v", tool, args)
			}
			return contextTestResult(t, map[string]any{"contextSetId": learningDatasetID}), nil
		}}, nil
	}}
	cmd := newContextSourceRemoveCommand(r)
	cmd.SetIn(strings.NewReader("yes\n"))
	cmd.SetOut(io.Discard)
	cmd.SetArgs([]string{"--context-set", learningDatasetID, "--source-id", "source-a"})
	if err := corecmd.ExecuteForTest(cmd); err != nil || calls != 1 {
		t.Fatalf("Dataset removal made %d calls: %v", calls, err)
	}
}

func TestCrossPlatformCoverageContextManagementResponseFailures(t *testing.T) {
	for _, payload := range []map[string]any{
		{"contextSetId": "other", "generation": 0},
		{"contextSetId": "cs-test"},
		{"contextSetId": "cs-test", "generation": -1},
		{"contextSetId": "cs-test", "generation": 1.5},
		{"contextSetId": "cs-test", "generation": json.Number("9223372036854775808")},
	} {
		f := &contextManagementFixture{respond: func(string, map[string]any) (transport.ToolCallResult, error) {
			return contextTestResult(t, payload), nil
		}}
		if _, err := f.run(t, false, "archive", "--context-set", "cs-test", "--archived=true"); err == nil || len(f.calls) != 1 {
			t.Fatalf("snapshot accepted: %v %v", payload, err)
		}
	}
	for _, members := range []string{
		`[{"principal":{"type":"USER","id":"9223372036854775808"},"spaceRole":"SPACE_MEMBER","contentVisibility":"SOURCE_ACL"}]`,
		`[{"principal":{"type":"USER","id":"123"},"spaceRole":"SPACE_MEMBER","contentVisibility":"SOURCE_ACL","expiresAt":null}]`,
	} {
		f := &contextManagementFixture{}
		if _, err := f.run(t, true, "acl", "grant", "--context-set", "cs-test", "--bindings", members); err == nil {
			t.Fatalf("invalid members accepted: %s", members)
		}
	}
}

func TestCrossPlatformCoverageContextDeleteRecoversOriginalSpace(t *testing.T) {
	for _, tc := range []struct {
		name    string
		receipt map[string]any
	}{
		{"missing status", map[string]any{"contextSetId": "cs-test"}},
		{"nonboolean status", map[string]any{"contextSetId": "cs-test", "deleted": "true"}},
		{"different space", map[string]any{"contextSetId": "cs-other", "deleted": true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := &contextManagementFixture{respond: func(string, map[string]any) (transport.ToolCallResult, error) {
				return contextTestResult(t, tc.receipt), nil
			}}
			_, err := f.run(t, false, "rm", "--context-set", "cs-test")
			var typed *apperrors.Error
			wantActions := []string{"dws ec stat --context-set cs-test --view metadata --format json"}
			if !errors.As(err, &typed) || typed.Reason != "context_output_contract_missing" ||
				len(f.calls) != 1 || f.calls[0].tool != "context_set_delete" ||
				typed.Details["idempotencyKey"] != f.calls[0].args["idempotencyKey"] ||
				typed.Details["contextSetId"] != "cs-test" || !reflect.DeepEqual(typed.Actions, wantActions) {
				t.Fatalf("unexpected deletion recovery: %+v, calls: %v", typed, f.calls)
			}
		})
	}
}

func TestCrossPlatformCoverageContextDeleteUnknownExecutionUsesOriginalScope(t *testing.T) {
	f := &contextManagementFixture{respond: func(string, map[string]any) (transport.ToolCallResult, error) {
		return transport.ToolCallResult{}, apperrors.NewAPI("write result unknown",
			apperrors.WithReason("published_mcp_execution_unknown"), apperrors.WithRetryable(false))
	}}
	_, err := f.run(t, false, "rm", "--context-set", "cs-test", "--idempotency-key", "delete-key")
	var typed *apperrors.Error
	if !errors.As(err, &typed) || typed.Reason != "published_mcp_execution_unknown" || typed.Retryable ||
		len(f.calls) != 2 || !reflect.DeepEqual(f.calls[0], f.calls[1]) ||
		typed.Details["idempotencyKey"] != "delete-key" || typed.Details["contextSetId"] != "cs-test" ||
		!reflect.DeepEqual(typed.Actions, []string{"dws ec stat --context-set cs-test --view metadata --format json"}) {
		t.Fatalf("unexpected deletion recovery: %+v, calls: %v", typed, f.calls)
	}
}

func TestCrossPlatformCoverageContextManagementUnknownResultReplaysSameRequest(t *testing.T) {
	writes := 0
	f := &contextManagementFixture{respond: func(tool string, _ map[string]any) (transport.ToolCallResult, error) {
		if tool == "context_set_metadata_get" {
			return contextTestResult(t, map[string]any{"contextSetId": "cs-test", "generation": 3}), nil
		}
		writes++
		if writes == 1 {
			return transport.ToolCallResult{}, apperrors.NewAPI("unknown", apperrors.WithReason("published_mcp_execution_unknown"))
		}
		return contextTestResult(t, map[string]any{"contextSetId": "cs-test", "status": "READY"}), nil
	}}
	if _, err := f.run(t, false, "archive", "--context-set", "cs-test", "--archived=false"); err != nil {
		t.Fatal(err)
	}
	if len(f.calls) != 3 || !reflect.DeepEqual(f.calls[1], f.calls[2]) {
		t.Fatalf("retry changed request: %v", f.calls)
	}
}

func TestCrossPlatformCoverageContextManagementConfirmationAndDiscovery(t *testing.T) {
	want := errors.New("discovery unavailable")
	f := &contextManagementFixture{sessionErr: want}
	if _, err := f.run(t, false, "stat", "--context-set", "cs-test"); !errors.Is(err, want) {
		t.Fatal(err)
	}
}

func TestCrossPlatformCoverageContextDestructiveConfirmation(t *testing.T) {
	const space, request = "cs-test", "confirmation-fixture"
	for _, tc := range []struct {
		tool, versionArg string
		argv             []string
		params           map[string]any
	}{
		{"context_set_delete", "", []string{"rm"}, nil},
		{contextSourceRemoveTool, "expectedGeneration", []string{"source", "rm", "--source-id", "source-1", "--expected-generation", "3"}, map[string]any{"sourceScopeId": "source-1"}},
		{contextACLRevokeTool, "expectedAccessVersion", []string{"acl", "revoke", "--grant-id", "grant-1,grant-2", "--expected-access-version", "3"}, map[string]any{"grantIds": []any{"grant-1", "grant-2"}}},
	} {
		t.Run(tc.tool, func(t *testing.T) {
			wantArgs := map[string]any{"contextSetId": space, "idempotencyKey": request}
			if tc.versionArg != "" {
				wantArgs[tc.versionArg] = int64(3)
			}
			for key, value := range tc.params {
				wantArgs[key] = value
			}
			for _, input := range []string{"no\n", "", "yes\n"} {
				discoveries, calls := 0, 0
				runtime := &contextRuntime{flags: &GlobalFlags{}, sessionFn: func(_ context.Context, service string, scope []string) (contextSession, error) {
					discoveries++
					if service != contextSourceMCPID || !reflect.DeepEqual(scope, []string{space}) {
						t.Fatalf("wrong service or scope: %s %v", service, scope)
					}
					return contextSession{invoke: func(_ context.Context, tool string, args map[string]any) (transport.ToolCallResult, error) {
						calls++
						if tool != tc.tool || !reflect.DeepEqual(args, wantArgs) {
							t.Fatalf("unexpected request: %s %v, want %s %v", tool, args, tc.tool, wantArgs)
						}
						return contextTestResult(t, map[string]any{"success": true, "result": map[string]any{
							"contextSetId": space, "deleted": true, "status": "READY", "outcome": "COMMITTED", "contractVersion": 1,
							"accessVersion": 4, "committedAccessVersion": 4, "organizationWideEnabled": false, "grantIds": []any{"grant-1", "grant-2"},
						}}), nil
					}}, nil
				}}
				root := newContextCommandWithRuntime(runtime)
				root.PersistentFlags().Bool("yes", false, "确认写操作")
				root.SetIn(strings.NewReader(input))
				root.SetOut(io.Discard)
				root.SetErr(io.Discard)
				root.SetArgs(append(tc.argv, "--context-set", space, "--idempotency-key", request))
				err := corecmd.ExecuteForTest(root)
				if input == "yes\n" {
					if err != nil || discoveries != 1 || calls != 1 {
						t.Fatalf("confirmation: err=%v discoveries=%d calls=%d", err, discoveries, calls)
					}
				} else if err == nil || discoveries != 0 || calls != 0 {
					t.Fatalf("input %q bypassed confirmation: err=%v discoveries=%d calls=%d", input, err, discoveries, calls)
				}
			}
		})
	}
}

func TestCrossPlatformCoverageContextManagementVersionRepresentations(t *testing.T) {
	for _, raw := range []any{make(chan int), nil, "0", true, float64(-1), 1.5, math.NaN(), math.Inf(1), float64(9007199254740992), json.Number("-1"), json.Number("9223372036854775808")} {
		if _, ok := contextManagementVersion(raw); ok {
			t.Fatalf("unsafe version accepted: %v", raw)
		}
	}
	for _, raw := range []any{0, int64(9223372036854775807), float64(1), json.Number("9007199254740993")} {
		if _, ok := contextManagementVersion(raw); !ok {
			t.Fatalf("valid version rejected: %v", raw)
		}
	}
}

func TestCrossPlatformCoverageContextManagementAdditionalFailurePaths(t *testing.T) {
	for _, name := range []string{"description", "icon", "color"} {
		f := &contextManagementFixture{}
		if _, err := f.run(t, true, "space", "edit", "--context-set", "cs-test", "--"+name, strings.Repeat("x", 2049)); err == nil {
			t.Fatal("oversized profile accepted")
		}
	}
	for _, ids := range []string{strings.Repeat("id,", 50) + "last", "id,id"} {
		f := &contextManagementFixture{}
		if _, err := f.run(t, true, "acl", "revoke", "--context-set", "cs-test", "--grant-id", ids); err == nil {
			t.Fatal("invalid revoke batch accepted")
		}
	}
	if _, err := contextACLBindings(`[{"principal":{"type":"USER","id":"123"},"spaceRole":"SPACE_MEMBER","contentVisibility":"SOURCE_ACL","expiresAt":17}]`); err == nil {
		t.Fatal("legacy expiry accepted by the new contract")
	}
	sentinel := errors.New("read failed")
	f := &contextManagementFixture{respond: func(string, map[string]any) (transport.ToolCallResult, error) {
		return transport.ToolCallResult{}, sentinel
	}}
	if _, err := f.run(t, false, "archive", "--context-set", "cs-test", "--archived=true"); !errors.Is(err, sentinel) || len(f.calls) != 1 {
		t.Fatalf("snapshot error: %v", err)
	}
	g := &contextManagementFixture{respond: func(string, map[string]any) (transport.ToolCallResult, error) {
		return contextTestResult(t, map[string]any{"contextSetId": "other"}), nil
	}}
	if _, err := g.run(t, false, "stat", "--context-set", "cs-test"); err == nil {
		t.Fatal("foreign response accepted")
	}
}

func TestCrossPlatformCoverageContextManagementPageResponseFailures(t *testing.T) {
	for i, payload := range []map[string]any{
		{"items": nil},
		{"items": []any{}, "nextCursor": 3},
		{"items": []any{}, "nextCursor": "next", "hasMore": false},
		{"items": []any{}, "hasMore": true},
		{"items": []any{}, "nextCursor": "same"},
	} {
		t.Run(fmt.Sprint(i), func(t *testing.T) {
			payload["contractVersion"] = 1
			payload["accessVersion"] = 1
			f := &contextManagementFixture{respond: func(string, map[string]any) (transport.ToolCallResult, error) {
				return contextTestResult(t, payload), nil
			}}
			if _, err := f.run(t, false, "acl", "ls", "--context-set", "cs-test", "--cursor", "same"); err == nil {
				t.Fatalf("malformed page accepted: %v", payload)
			}
		})
	}
	f := &contextManagementFixture{respond: func(string, map[string]any) (transport.ToolCallResult, error) {
		return contextTestResult(t, map[string]any{"contextSetId": "cs-test", "deleted": false}), nil
	}}
	result, err := f.run(t, false, "rm", "--context-set", "cs-test")
	if err != nil || result["outcome"] != "pending" {
		t.Fatalf("async deletion: %v %v", result, err)
	}
}

func TestCrossPlatformCoverageContextManagementValidGrantLimits(t *testing.T) {
	members := make([]string, 50)
	for i := range members {
		members[i] = fmt.Sprintf(`{"principal":{"type":"USER","id":"%d"},"spaceRole":"SPACE_MEMBER","contentVisibility":"SOURCE_ACL"}`, i+1)
	}
	for _, raw := range []string{contextACLGrantExample, `[{"principal":{"type":"DIRECTORY_ROLE","id":"123"},"spaceRole":"SPACE_ADMIN","contentVisibility":"SPACE_ALL"}]`, "[" + strings.Join(members, ",") + "]", `[{"principal":{"type":"USER","id":"9223372036854775807"},"spaceRole":"SPACE_MEMBER","contentVisibility":"SOURCE_ACL"}]`} {
		if _, err := contextACLBindings(raw); err != nil {
			t.Fatal(err)
		}
	}
	for _, raw := range []string{"[" + strings.Join(append(members, members[0]), ",") + "]", "[" + members[0] + "," + members[0] + "]"} {
		if _, err := contextACLBindings(raw); err == nil {
			t.Fatal("invalid grant batch accepted")
		}
	}
}
