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
	"strings"
	"testing"
	"time"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/auth"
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
	args      map[string]any
}

func (c *runnerFakeMCPCaller) DryRun() bool { return false }

func (c *runnerFakeMCPCaller) CallTool(_ context.Context, productID, toolName string, args map[string]any) (*edition.ToolResult, error) {
	c.calls = append(c.calls, runnerMCPCall{productID: productID, toolName: toolName, args: args})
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
	if id := deriveRunnerBindingID("dev-1", "Mac-Codex", "codex"); !strings.HasPrefix(id, "lr-") || len(runnerScopeHash(id)) != 32 {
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
	if owner, err := runnerCurrentOwner(); err != nil || owner != "c1:u1" {
		t.Fatalf("runnerCurrentOwner = (%q, %v)", owner, err)
	}
}
