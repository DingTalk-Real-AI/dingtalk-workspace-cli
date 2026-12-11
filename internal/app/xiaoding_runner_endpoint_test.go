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

package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/audit"
	authpkg "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/auth"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/cli"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/executor"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/testseam"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/transport"
)

func TestCrossPlatformCoverageXiaodingRunnerEndpointResolution(t *testing.T) {
	t.Setenv("DWS_XIAODING_RUNNER_MCP_URL", "")
	t.Setenv("DINGTALK_XIAODING_RUNNER_MCP_URL", "")

	for _, tt := range []struct {
		name, mcpBaseURL, gatewayHost string
	}{
		{"production", "https://mcp.dingtalk.com", "mcp-gw.dingtalk.com"},
		{"pre-release", "https://pre-mcp.dingtalk.com", "pre-mcp-gw.dingtalk.com"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			configDir := t.TempDir()
			if err := os.WriteFile(filepath.Join(configDir, "mcp_url"), []byte(tt.mcpBaseURL), 0o600); err != nil {
				t.Fatal(err)
			}
			t.Setenv("DWS_CONFIG_DIR", configDir)

			base := transport.NewClient(&http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
				body, err := io.ReadAll(req.Body)
				if err != nil || !strings.Contains(string(body), `"mcpId":"11231"`) || req.URL.Host != tt.gatewayHost {
					t.Fatalf("unexpected meta request host=%s body=%s", req.URL.Host, body)
				}
				var rpcReq struct {
					ID json.RawMessage `json:"id"`
				}
				_ = json.Unmarshal(body, &rpcReq)
				id := strings.TrimSpace(string(rpcReq.ID))
				if id == "" {
					id = "1"
				}
				response := fmt.Sprintf(`{"jsonrpc":"2.0","id":%s,"result":{"content":[{"type":"text","text":"{\"result\":{\"mcpURL\":\"https://mcp-gw.dingtalk.com/server/example?key=fixture\"}}"}]}}`, id)
				return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(response)), Request: req}, nil
			})})
			runner := &runtimeRunner{transport: base, globalFlags: &GlobalFlags{Token: "fixture"}}
			ctx := t.Context()
			if tt.name == "production" {
				testseam.Swap(t, &runnerResolveAuthSnapshotForProfile, func(*runtimeRunner, context.Context, string) (AccessTokenSnapshot, error) {
					return AccessTokenSnapshot{AccessToken: "fixture"}, nil
				})
			} else {
				ctx = context.WithValue(ctx, scopedAuthTokenKey, "fixture")
			}
			endpoint, ok, err := runner.runtimeEndpoint(ctx, "", xiaodingRunnerProductID, "")
			if err != nil || !ok {
				t.Fatalf("runtimeEndpoint: %v, %v", ok, err)
			}
			parsed, err := url.Parse(endpoint)
			if err != nil || parsed.Scheme != "https" || parsed.Host != tt.gatewayHost || parsed.Path != "/server/example" {
				t.Fatalf("unexpected endpoint %q", endpoint)
			}
		})
	}

	t.Setenv("DWS_XIAODING_RUNNER_MCP_URL", "https://dws-override.test/server/runner")
	if ep, ok := directRuntimeEndpoint(xiaodingRunnerProductID, ""); !ok || ep != "https://dws-override.test/server/runner" {
		t.Fatalf("env override = (%q, %v)", ep, ok)
	}
	if !DirectRuntimeProductIDs()[xiaodingRunnerProductID] {
		t.Fatal("xiaoding-runner missing from DirectRuntimeProductIDs")
	}
}

type runnerSnapshotProbe struct{ called bool }

func (p *runnerSnapshotProbe) RecordJSONRPC(string, string, []byte, []byte) string {
	p.called = true
	return ""
}

func TestCrossPlatformCoverageXiaodingRunnerPrivateTransportAndAudit(t *testing.T) {
	t.Setenv("DWS_CONFIG_DIR", t.TempDir())
	const gateway = "https://mcp-gw.dingtalk.com/server/fixture"
	const sentinel = "private-answer-fixture"

	var logs bytes.Buffer
	probe := &runnerSnapshotProbe{}
	base := transport.NewClient(&http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		body, _ := io.ReadAll(req.Body)
		var rpc struct{ ID int }
		_ = json.Unmarshal(body, &rpc)
		resp := fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"result":{"content":[{"type":"text","text":"ok"}]}}`, rpc.ID)
		if bytes.Contains(body, []byte("tools/list")) {
			resp = fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"result":{"tools":[]}}`, rpc.ID)
		}
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(resp)), Request: req}, nil
	})})
	base.FileLogger = slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	base.SnapshotRecorder = probe
	sink := &auditCoverageSink{}
	r := &runtimeRunner{transport: base, auditSink: sink, globalFlags: &GlobalFlags{}}
	ctx := context.WithValue(t.Context(), scopedAuthTokenKey, "fixture")
	inv := executor.NewHelperInvocation("runner.complete", xiaodingRunnerProductID, "local_runner_complete", map[string]any{
		"outputText": sentinel, "errorMsg": sentinel, "status": "completed", "taskId": "task-1",
	})
	if _, err := r.executeInvocation(ctx, gateway, inv); err != nil {
		t.Fatal(err)
	}
	if _, err := r.executeInvocation(ctx, "https://invalid.example", inv); err == nil {
		t.Fatal("untrusted gateway accepted")
	}
	if probe.called || strings.Contains(logs.String(), sentinel) || len(sink.events) != 2 {
		t.Fatalf("diagnostic boundary violated: snapshot=%t events=%d", probe.called, len(sink.events))
	}
	for _, ev := range sink.events {
		if strings.Contains(ev.ParamsSummary, sentinel) || !strings.Contains(ev.ParamsSummary, "outputBytes") {
			t.Fatalf("unexpected audit projection: %s", ev.ParamsSummary)
		}
	}

	// Non-runner invocations preserve local audit reason metadata.
	emitAuditWithActor(audit.WithLocalReason(t.Context(), "fixture-reason"), sink, "exec-1", time.Now(),
		executor.NewHelperInvocation("other.call", "other", "ping", map[string]any{"k": "v"}), gateway, nil, "dev", "", audit.Actor{}, false)
	if !strings.Contains(sink.events[len(sink.events)-1].ParamsSummary, "fixture-reason") {
		t.Fatalf("missing local audit reason: %s", sink.events[len(sink.events)-1].ParamsSummary)
	}

	testseam.Swap(t, &runnerResolveAuthSnapshotForProfile, func(*runtimeRunner, context.Context, string) (AccessTokenSnapshot, error) {
		return AccessTokenSnapshot{AccessToken: "fixture"}, nil
	})
	t.Setenv("DWS_XIAODING_RUNNER_MCP_URL", gateway)
	if _, err := r.listProductTools(ctx, xiaodingRunnerProductID, "", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := r.runSingle(ctx, executor.NewHelperInvocation("runner.list", xiaodingRunnerProductID, "local_runner_list", nil), false); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"http://mcp-gw.dingtalk.com/", "https://mcp-gw.dingtalk.com:8443/", "https://invalid.example/"} {
		t.Setenv("DWS_XIAODING_RUNNER_MCP_URL", bad)
		if _, err := r.listProductTools(ctx, xiaodingRunnerProductID, "", ""); err == nil {
			t.Fatalf("accepted untrusted endpoint %s", bad)
		}
	}

	testseam.Swap(t, &runnerResolveAuthSnapshotForProfile, func(*runtimeRunner, context.Context, string) (AccessTokenSnapshot, error) {
		return AccessTokenSnapshot{}, errors.New("missing profile")
	})
	t.Setenv("DWS_XIAODING_RUNNER_MCP_URL", "")
	if _, err := r.listProductTools(t.Context(), xiaodingRunnerProductID, "", ""); err == nil {
		t.Fatal("missing profile accepted in listProductTools")
	}
	if _, err := r.runSingle(t.Context(), executor.NewHelperInvocation("runner.list", xiaodingRunnerProductID, "local_runner_list", nil), false); err == nil {
		t.Fatal("missing profile accepted")
	}
}

func TestCrossPlatformCoverageXiaodingRunnerSchemaAndGrayAccess(t *testing.T) {
	rootHelp := executeHelpOutput(t, "--help")
	if strings.Contains(rootHelp, "xiaoding-runner") {
		t.Fatalf("hidden MCP product leaked into root help:\n%s", rootHelp)
	}
	wants := []finalSchemaSafetyWant{
		{canonical: "dev.runner_detect", effect: "read", risk: "low", confirmation: "not_required", idempotency: "idempotent"},
		{canonical: "dev.runner_connect", effect: "write", risk: "high", confirmation: "user_required", idempotency: "idempotent"},
		{canonical: "dev.runner_list", effect: "read", risk: "low", confirmation: "not_required", idempotency: "idempotent"},
		{canonical: "dev.runner_unbind", effect: "destructive", risk: "medium", confirmation: "user_required", idempotency: "idempotent"},
	}
	assertFinalSchemaSafety(t, wants)

	payload := schemaContractPayloadForBoundCanonicals(t, NewRootCommand(),
		"dev.runner_detect", "dev.runner_connect", "dev.runner_list", "dev.runner_unbind")
	for _, canonical := range []string{"dev.runner_connect", "dev.runner_unbind"} {
		dryRun, _ := payload.Tools[canonical]["dry_run"].(map[string]any)
		if dryRun["preview_kind"] != "plan" {
			t.Errorf("%s dry_run = %#v, want plan", canonical, payload.Tools[canonical]["dry_run"])
		}
	}

	// Gray gating: unenrolled hides runner and rejects live calls; enrolled allows dry-run and detect.
	t.Setenv("DWS_ALLOW_HTTP_ENDPOINTS", "1")
	t.Setenv("DWS_TRUSTED_DOMAINS", "127.0.0.1")
	var calls atomic.Int32
	var enrolled atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/cli/dws/gray" {
			http.NotFound(w, r)
			return
		}
		calls.Add(1)
		commands := "[]"
		if enrolled.Load() {
			commands = `["dev.runner_connect"]`
		}
		fmt.Fprintf(w, `{"grayProducts":[],"grayCommands":%s,"ttlSeconds":300}`, commands)
	}))
	t.Cleanup(server.Close)
	t.Cleanup(authpkg.PushMCPBaseURLOverride(server.URL))

	configDir := t.TempDir()
	_, cache := grayTestProfileIn(t, configDir)
	t.Cleanup(CloseFileLogger)

	run := func(args ...string) (string, error) {
		registerSchemaRuntimeDelivery()
		ctx, _ := output.WithResultStore(context.Background())
		ctx = context.WithValue(ctx, grayProcessArgsKey{}, args)
		root := newRootWithGrayAccess(ctx, nil, false, false, false, newGrayAccess)
		var out bytes.Buffer
		root.SetOut(&out)
		root.SetErr(&out)
		root.SilenceErrors = true
		root.SilenceUsage = true
		root.SetArgs(args)
		err := corecmd.ExecuteForTest(root)
		return out.String(), err
	}

	if devHelp, err := run("dev", "--help"); err != nil || strings.Contains(devHelp, "LocalRunner") {
		t.Fatalf("unenrolled dev --help leaked runner: %v\n%s", err, devHelp)
	}
	if _, err := run("dev", "runner", "detect", "--format", "json"); err == nil {
		t.Fatal("unenrolled detect should fail")
	} else {
		var cliErr *apperrors.Error
		if !errors.As(err, &cliErr) || cliErr.Reason != "gray_not_enabled" {
			t.Fatalf("expected gray_not_enabled, got %v", err)
		}
	}

	enrolled.Store(true)
	writeTestGraySnapshot(t, cache, cli.GrayGrants{Commands: []string{"dev.runner_connect"}}, time.Now().Add(time.Hour))
	beforeDryRun := calls.Load()
	if preview, err := run("dev", "runner", "connect", "--type", "dq", "--channel", "codex", "--dry-run", "--format", "json"); err != nil || !strings.Contains(preview, `"dry_run": true`) {
		t.Fatalf("enrolled dry-run = (%s, %v)", preview, err)
	}
	if calls.Load() != beforeDryRun {
		t.Fatalf("dry-run should stay offline, calls before=%d after=%d", beforeDryRun, calls.Load())
	}
	if detectOut, err := run("dev", "runner", "detect", "--format", "json"); err != nil || !strings.Contains(detectOut, `"codex"`) {
		t.Fatalf("enrolled detect = (%s, %v)", detectOut, err)
	}
}
