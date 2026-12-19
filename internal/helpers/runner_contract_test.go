// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package helpers

import (
	"context"
	"errors"
	"os"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/auth"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/testseam"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/pkg/edition"
)

type runnerFakeMCPCaller struct {
	edition.ToolCaller
	calls     []runnerMCPCall
	responses map[string][]string
	errs      map[string]error
	nilResult bool
}

type runnerMCPCall struct {
	productID string
	toolName  string
	profile   string
	args      map[string]any
}

func (c *runnerFakeMCPCaller) DryRun() bool { return false }

func (c *runnerFakeMCPCaller) CallTool(_ context.Context, productID, toolName string, args map[string]any) (*edition.ToolResult, error) {
	c.calls = append(c.calls, runnerMCPCall{productID: productID, toolName: toolName, profile: auth.RuntimeProfile(), args: args})
	if err := c.errs[toolName]; err != nil {
		return nil, err
	}
	if c.nilResult {
		return nil, nil
	}
	queue := c.responses[toolName]
	if len(queue) == 0 {
		return &edition.ToolResult{}, nil
	}
	text := queue[0]
	if len(queue) > 1 {
		c.responses[toolName] = queue[1:]
	}
	return &edition.ToolResult{
		Content: []edition.ContentBlock{{Type: "text", Text: text}},
	}, nil
}

func TestCrossPlatformCoverageRunnerOrgErrorGuidance(t *testing.T) {
	caller := &runnerFakeMCPCaller{responses: map[string][]string{
		runnerToolRegister: {`{"success":false,"errorCode":"ORG_FORBIDDEN","errorMsg":"runner belongs to another organization"}`},
	}}
	InitDepsForTest(t, caller)
	cli := newRunnerBridgeClient()
	_, err := cli.Register(t.Context(), runnerRegisterRequest{BindingID: "old"})
	if runnerErrorCode(err) != runnerErrOrgForbidden || !strings.Contains(err.Error(), "--profile") {
		t.Fatalf("legacy MCP result: %v", err)
	}
	for _, message := range []string{runnerLegacyOrgError, "当前企业策略禁用", "当前账号尚未开通"} {
		api := &apperrors.Error{Message: message, ServerDiag: apperrors.ServerDiagnostics{ServerErrorCode: runnerErrOrgForbidden}}
		caller.errs = map[string]error{runnerToolRegister: api}
		_, err := cli.Register(t.Context(), runnerRegisterRequest{BindingID: "old"})
		var typed *apperrors.Error
		if !errors.As(err, &typed) || !isRunnerTerminalRPCError(err) || api.Message != message {
			t.Fatalf("lost diagnostics: %v", err)
		}
		if message == runnerLegacyOrgError {
			if !strings.Contains(typed.Message, "--binding-id") {
				t.Fatalf("no recovery guidance: %v", err)
			}
		} else if typed.Message != message {
			t.Fatalf("misclassified policy or gray denial: %v", err)
		}
	}
}

func TestCrossPlatformCoverageRunnerMCPBridgeClient(t *testing.T) {
	// Exercise SetInternalPersonalEventConsumer wiring.
	origConsumer := internalPersonalEventConsumer
	SetInternalPersonalEventConsumer(origConsumer)
	t.Cleanup(func() { SetInternalPersonalEventConsumer(origConsumer) })

	// Nil deps guard.
	origDeps := deps
	deps = nil
	t.Cleanup(func() { deps = origDeps })
	if err := callRunnerMCP(context.Background(), runnerToolRegister, runnerRegisterRequest{}, nil); err == nil {
		t.Fatal("expected error when deps is nil")
	}

	caller := &runnerFakeMCPCaller{
		responses: map[string][]string{
			runnerToolRegister:   {`{"success":true,"data":{"bindingId":"b1","state":"online","heartbeatIntervalSeconds":25,"hasPendingTasks":true}}`},
			runnerToolHeartbeat:  {`{"success":true,"data":{"bindingId":"b1","online":true,"revoked":false,"hasPendingTasks":true}}`},
			runnerToolList:       {`{"success":true,"data":{"runners":[{"bindingId":"b1","name":"Mac","channel":"codex","online":true}]}}`},
			runnerToolClaim:      {`{"success":true,"data":{"hasTask":true,"task":{"taskId":"t1","assignmentId":"a1","instruction":"hi"}}}`, `{"success":true,"data":{"hasTask":false}}`},
			runnerToolStart:      {`{"success":true,"data":{"taskId":"t1","state":"running","cancelRequested":false}}`},
			runnerToolEvent:      {`{"success":true,"data":{"taskId":"t1","assignmentId":"a1","seq":1,"cancelRequested":false}}`},
			runnerToolComplete:   {`{"success":true,"data":{"taskId":"t1","assignmentId":"a1","state":"completed"}}`},
			runnerToolUnregister: {`{"success":true,"data":{"bindingId":"b1","state":"unregistered"}}`},
		},
	}
	InitDepsForTest(t, caller)
	cli := newRunnerBridgeClient()
	ctx := context.Background()

	reg, err := cli.Register(ctx, runnerRegisterRequest{BindingID: "b1", Name: "Mac", Channel: "codex"})
	if err != nil || reg.BindingID != "b1" || !reg.HasPendingTasks {
		t.Fatalf("Register = (%+v, %v)", reg, err)
	}
	if _, err := cli.Heartbeat(ctx, runnerHeartbeatRequest{BindingID: "b1"}); err != nil {
		t.Fatal(err)
	}
	list, err := cli.List(ctx, runnerListRequest{IncludeOffline: true})
	if err != nil || len(list.Runners) != 1 {
		t.Fatalf("List = (%+v, %v)", list, err)
	}
	claim, err := cli.Claim(ctx, runnerClaimRequest{BindingID: "b1", WaitMs: 99999})
	if err != nil || !claim.HasTask || claim.Task.TaskID != "t1" {
		t.Fatalf("Claim = (%+v, %v)", claim, err)
	}
	if got := caller.calls[3].args["waitMs"]; got != float64(runnerClaimWaitMaxMS) {
		t.Fatalf("Claim waitMs not capped: %v", got)
	}
	if _, err := cli.Claim(ctx, runnerClaimRequest{BindingID: "b1", WaitMs: -5}); err != nil {
		t.Fatal(err)
	}
	if _, err := cli.Start(ctx, runnerStartRequest{BindingID: "b1", TaskID: "t1", AssignmentID: "a1"}); err != nil {
		t.Fatal(err)
	}
	if _, err := cli.ReportEvent(ctx, runnerEventRequest{BindingID: "b1", TaskID: "t1", AssignmentID: "a1", Seq: 1, Kind: runnerEventKindDelta, Text: "ok"}); err != nil {
		t.Fatal(err)
	}
	if _, err := cli.Complete(ctx, runnerCompleteRequest{BindingID: "b1", TaskID: "t1", AssignmentID: "a1", Status: "completed"}); err != nil {
		t.Fatal(err)
	}
	if _, err := cli.Unregister(ctx, runnerUnregisterRequest{BindingID: "b1", Reason: "unbind"}); err != nil {
		t.Fatal(err)
	}
	for _, call := range caller.calls {
		if call.productID != xiaodingRunnerServerID {
			t.Fatalf("unexpected productID %q", call.productID)
		}
		if _, has := call.args["corpId"]; has {
			t.Fatal("corpId must not be sent from CLI")
		}
		if _, has := call.args["userId"]; has {
			t.Fatal("userId must not be sent from CLI")
		}
	}

	// Marshal, unmarshal, nil result, empty text, invalid envelope, empty code, invalid data, and error helpers.
	if err := callRunnerMCP(ctx, runnerToolRegister, make(chan int), nil); err == nil {
		t.Fatal("expected marshal error")
	}
	if err := callRunnerMCP(ctx, runnerToolRegister, "not-an-object", nil); err == nil {
		t.Fatal("expected map unmarshal error")
	}
	caller.nilResult = true
	if err := callRunnerMCP(ctx, runnerToolRegister, runnerRegisterRequest{}, nil); err == nil {
		t.Fatal("expected nil result error")
	}
	caller.nilResult = false
	caller.responses[runnerToolRegister] = nil
	if err := callRunnerMCP(ctx, runnerToolRegister, runnerRegisterRequest{}, nil); err == nil {
		t.Fatal("expected empty payload error")
	}
	caller.responses[runnerToolRegister] = []string{"not-json"}
	if err := callRunnerMCP(ctx, runnerToolRegister, runnerRegisterRequest{}, nil); err == nil {
		t.Fatal("expected invalid envelope error")
	}
	caller.responses[runnerToolRegister] = []string{`{"success":false,"errorCode":"","errorMsg":""}`}
	if err := callRunnerMCP(ctx, runnerToolRegister, runnerRegisterRequest{}, nil); err == nil || !strings.Contains(err.Error(), "UNKNOWN_ERROR") || isRunnerTerminalRPCError(err) {
		t.Fatalf("unexpected empty-code RPC error: %v", err)
	}
	caller.responses[runnerToolRegister] = []string{`{"success":false,"errorCode":"RUNNER_REVOKED","errorMsg":"revoked"}`}
	_, err = cli.Register(ctx, runnerRegisterRequest{BindingID: "b1"})
	if err == nil || runnerErrorCode(err) != runnerErrRunnerRevoked || !isRunnerTerminalRPCError(err) || !strings.Contains(err.Error(), "revoked") {
		t.Fatalf("expected terminal RUNNER_REVOKED, got %v", err)
	}
	for code, message := range map[string]string{
		runnerErrOrgForbidden: "请用 --profile 核对企业，省略 --binding-id",
		runnerErrTaskConflict: "已达到 10 个绑定上限，请用 dev runner unbind",
	} {
		caller.responses[runnerToolRegister] = []string{`{"success":false,"errorCode":"` + code + `","errorMsg":"` + message + `"}`}
		_, err = cli.Register(ctx, runnerRegisterRequest{BindingID: "explicit"})
		if runnerErrorCode(err) != code || !strings.Contains(err.Error(), message) {
			t.Fatalf("runner guidance lost: %v", err)
		}
	}
	caller.responses[runnerToolRegister] = []string{`{"success":true,"data":{"bindingId":"last","bindingLimitReached":true}}`}
	last, err := cli.Register(ctx, runnerRegisterRequest{BindingID: "last"})
	if err != nil || !last.BindingLimitReached {
		t.Fatalf("missing limit notice: %+v %v", last, err)
	}
	caller.responses[runnerToolRegister] = []string{`{"success":true,"data":"not-an-object"}`}
	if _, err := cli.Register(ctx, runnerRegisterRequest{}); err == nil {
		t.Fatal("expected invalid data payload error")
	}
	caller.errs = map[string]error{runnerToolHeartbeat: errors.New("network down")}
	if _, err := cli.Heartbeat(ctx, runnerHeartbeatRequest{BindingID: "b1"}); err == nil || runnerErrorCode(err) != "" {
		t.Fatalf("expected plain network error, got %v", err)
	}

	// Helpers: scope hash, owner resolution, sanitize, resumeSessionId validation.
	if id, err := validateRunnerResumeSessionID("01a2653c-d1c0-7073-a80a-1e6e238b3067"); err != nil || id != "01a2653c-d1c0-7073-a80a-1e6e238b3067" {
		t.Fatalf("validateRunnerResumeSessionID valid = (%q, %v)", id, err)
	}
	for _, bad := range []string{"-flag", "../escape", "a/b", "has space"} {
		if _, err := validateRunnerResumeSessionID(bad); err == nil {
			t.Fatalf("validateRunnerResumeSessionID accepted %q", bad)
		}
	}
	if id := deriveRunnerBindingID("c1:u1", "dev-1", "Mac-Codex", "codex"); !strings.HasPrefix(id, "lr-") || len(runnerScopeHash(id)) != 32 {
		t.Fatalf("unexpected bindingID/hash %q", id)
	}
	if got := sanitizeRunnerSingleLine("line1\nline2", 20); got != "line1" {
		t.Fatalf("sanitizeRunnerSingleLine = %q", got)
	}
	if got := sanitizeRunnerWorkspaceName("/"); got != "" {
		t.Fatalf("sanitizeRunnerWorkspaceName('/') = %q", got)
	}

	// Default runnerCurrentOwner error, empty profile, and valid profile paths.
	cfgDir := t.TempDir()
	testseam.Swap(t, &runnerConfigDir, func() string { return cfgDir })
	prevProfile := auth.RuntimeProfile()
	auth.SetRuntimeProfile("")
	t.Cleanup(func() { auth.SetRuntimeProfile(prevProfile) })
	if _, err := runnerCurrentOwner(); err == nil {
		t.Fatal("expected missing profile error")
	}
	if err := os.WriteFile(auth.ProfilesPath(cfgDir), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := runnerCurrentOwner(); err == nil {
		t.Fatal("expected corrupted profiles error")
	}
	_ = os.Remove(auth.ProfilesPath(cfgDir))
	t.Setenv("DWS_KEYCHAIN_DIR", cfgDir+"/keychain")
	t.Setenv("DWS_DISABLE_KEYCHAIN", "1")
	if err := auth.SaveLoginTokenData(cfgDir, &auth.TokenData{CorpID: "c1", UserID: "u1", AccessToken: "tok", ExpiresAt: time.Now().Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	if owner, err := runnerCurrentOwner(); err != nil || owner.selector != "c1:u1" {
		t.Fatalf("runnerCurrentOwner = (%+v, %v)", owner, err)
	}
}

func TestCrossPlatformCoverageRunnerTransientBindingLookup(t *testing.T) {
	const missing = `{"success":false,"errorCode":"RUNNER_NOT_FOUND","errorMsg":"runner binding not found"}`
	const ok = `{"success":true,"data":{"cancelRequested":true}}`
	caller := &runnerFakeMCPCaller{}
	InitDepsForTest(t, caller)
	synctest.Test(t, func(t *testing.T) {
		for _, tool := range []string{runnerToolClaim, runnerToolStart, runnerToolHeartbeat, runnerToolEvent, runnerToolComplete, runnerToolUnregister, runnerToolRegister, runnerToolList} {
			caller.calls = nil
			caller.responses = map[string][]string{tool: {missing, missing, ok}}
			var req any = runnerEventRequest{BindingID: "fixture", TaskID: "t", AssignmentID: "a", Seq: 2}
			if tool == runnerToolUnregister {
				req = runnerUnregisterRequest{BindingID: "fixture", Reason: "shutdown"}
			}
			var out runnerEventData
			err := callRunnerMCP(t.Context(), tool, req, &out)
			if tool == runnerToolRegister || tool == runnerToolList {
				if err == nil || len(caller.calls) != 1 {
					t.Fatal(tool, err)
				}
				continue
			}
			if err != nil || !out.CancelRequested || len(caller.calls) != 3 || !reflect.DeepEqual(caller.calls[0], caller.calls[2]) {
				t.Fatal(tool, err, caller.calls)
			}
		}
		caller.calls = nil
		caller.responses = map[string][]string{runnerToolUnregister: {missing, ok}}
		if _, err := newRunnerBridgeClient().Unregister(t.Context(), runnerUnregisterRequest{BindingID: "fixture", Reason: "unbind"}); err == nil || len(caller.calls) != 1 {
			t.Fatal("explicit unbind must not retry", err, caller.calls)
		}
		for _, test := range []struct {
			code, msg string
			calls     int
		}{
			{runnerErrRunnerNotFound, "runner binding not found", 4},
			{runnerErrRunnerNotFound, "runner binding is not active", 1},
			{runnerErrRunnerRevoked, "runner binding not found", 1},
			{runnerErrOrgForbidden, "denied", 1},
			{runnerErrUnauthorized, "denied", 1},
		} {
			caller.calls = nil
			failure := &apperrors.Error{Message: test.msg, ServerDiag: apperrors.ServerDiagnostics{ServerErrorCode: test.code}}
			caller.errs = map[string]error{runnerToolEvent: failure}
			_, err := newRunnerBridgeClient().ReportEvent(t.Context(), runnerEventRequest{BindingID: "fixture"})
			if !errors.Is(err, failure) || len(caller.calls) != test.calls {
				t.Fatal(test, err, len(caller.calls))
			}
		}
		caller.errs = nil
		caller.calls = nil
		caller.responses = map[string][]string{runnerToolClaim: {missing, ok}}
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		_, err := newRunnerBridgeClient().Claim(ctx, runnerClaimRequest{BindingID: "fixture"})
		if !errors.Is(err, context.Canceled) || len(caller.calls) != 1 {
			t.Fatal("cancelled lookup retried", err)
		}
	})
}

func TestCrossPlatformCoverageRunnerPersonalStreamSourceID(t *testing.T) {
	if got := runnerPersonalStreamSourceID(""); got != "" {
		t.Fatalf("empty deviceID = %q, want empty", got)
	}
	if got := runnerPersonalStreamSourceID("   \t\n "); got != "" {
		t.Fatalf("blank deviceID = %q, want empty", got)
	}

	const wantGoldenA = "open-lr-098500fd8d1d"
	gotA := runnerPersonalStreamSourceID("device-alpha-secret")
	gotATrimmed := runnerPersonalStreamSourceID("  device-alpha-secret \n")
	gotB := runnerPersonalStreamSourceID("device-beta-secret")

	openPattern := regexp.MustCompile(`^open-lr-[0-9a-f]{12}$`)
	if !openPattern.MatchString(gotA) {
		t.Fatalf("unexpected sourceId format: %q", gotA)
	}
	if gotA != wantGoldenA {
		t.Fatalf("golden sourceId = %q, want %q (domain separator / truncation contract)", gotA, wantGoldenA)
	}
	if gotA != gotATrimmed {
		t.Fatalf("trimmed deviceID mismatch: %q vs %q", gotA, gotATrimmed)
	}
	if gotA == gotB {
		t.Fatalf("distinct devices collided on sourceId %q", gotA)
	}
	if strings.Contains(gotA, "alpha") || strings.Contains(gotA, "secret") {
		t.Fatalf("sourceId leaked raw deviceID: %q", gotA)
	}

	origHooks := edition.Get()
	custom := *origHooks
	custom.PersonalEventSourceID = "corp"
	edition.Override(&custom)
	t.Cleanup(func() { edition.Override(origHooks) })

	const wantGoldenCustom = "corp-lr-098500fd8d1d"
	gotCustom := runnerPersonalStreamSourceID("device-alpha-secret")
	corpPattern := regexp.MustCompile(`^corp-lr-[0-9a-f]{12}$`)
	if !corpPattern.MatchString(gotCustom) {
		t.Fatalf("unexpected custom edition sourceId format: %q", gotCustom)
	}
	if gotCustom != wantGoldenCustom {
		t.Fatalf("custom edition golden sourceId = %q, want %q", gotCustom, wantGoldenCustom)
	}
	if strings.TrimPrefix(gotCustom, "corp-") != strings.TrimPrefix(gotA, "open-") {
		t.Fatalf("hash suffix changed across editions: %q vs %q", gotCustom, gotA)
	}
}
