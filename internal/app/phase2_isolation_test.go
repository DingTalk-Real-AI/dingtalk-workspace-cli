package app

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/executor"
	"net/http"
	"net/http/httptest"
	"net/http/httptrace"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/audit"
	authpkg "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/auth"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/execctx"
	httpserver "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/server"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/testseam"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/pkg/edition"
)

func TestPhase2SEC01SentinelNoFallback(t *testing.T) {
	home := t.TempDir()
	config := filepath.Join(home, ".dws")
	if err := os.MkdirAll(config, 0700); err != nil {
		t.Fatal(err)
	}
	writeProfilesJSON(t, config, "sentinel", []authpkg.Profile{{Name: "sentinel", CorpID: "host-corp", UserID: "host-user"}})
	t.Setenv("HOME", home)
	t.Setenv("DWS_CONFIG_DIR", config)
	t.Setenv("DWS_TOKEN", "sentinel-host-token")
	var reads, upstream atomic.Int64
	testseam.Swap(t, &newAccessTokenProvider, func(string) accessTokenGetter { reads.Add(1); return nil })
	testseam.Swap(t, &newLegacyTokenManager, func(string) legacyTokenGetter { reads.Add(1); return nil })
	testseam.Swap(t, &runnerResolveMultiProfileSelections, func(string, string) ([]multiProfileSelection, bool, error) {
		reads.Add(1)
		return nil, false, fmt.Errorf("sentinel profile read")
	})
	testseam.Swap(t, &runnerResolveProfile, func(string, string) (*authpkg.Profile, error) {
		reads.Add(1)
		return nil, fmt.Errorf("sentinel profile read")
	})
	testseam.Swap(t, &resolveProfileMetadata, func(string, string) (*authpkg.ProfileMetadata, error) {
		reads.Add(1)
		return nil, fmt.Errorf("sentinel read")
	})
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { upstream.Add(1) }))
	defer server.Close()
	t.Setenv("DINGTALK_TODO_MCP_URL", server.URL)
	runtime := NewServerRuntime()
	defer runtime.Close(context.Background())
	for _, argv := range [][]string{{"todo", "task", "create", "--title", "request", "--executors", "fixture"}, {"api", "GET", "/v1.0/test"}} {
		r := ExecuteRequest(context.Background(), ExecRequest{Runtime: runtime, Argv: argv})
		if r.ExitCode != 2 || !strings.Contains(r.Stdout+r.Stderr, "AUTH_NOT_CONFIGURED") {
			t.Fatalf("%v: %+v", argv, r)
		}
	}
	backend, err := NewServerBackend(runtime, 4096)
	if err != nil {
		t.Fatal(err)
	}
	service, err := httpserver.New(httpserver.DefaultConfig(), backend, nil)
	if err != nil {
		t.Fatal(err)
	}
	frontend := httptest.NewServer(service)
	defer frontend.Close()
	for _, argv := range [][]string{{"todo", "task", "create", "--title", "request", "--executors", "fixture"}, {"api", "GET", "/v1.0/test"}} {
		body, _ := json.Marshal(map[string]any{"argv": argv})
		resp, err := frontend.Client().Post(frontend.URL+"/v1/exec", "application/json", bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		var result ExecResponse
		err = json.NewDecoder(resp.Body).Decode(&result)
		resp.Body.Close()
		if err != nil || resp.StatusCode != 200 || result.ExitCode != 2 {
			t.Fatal(resp.StatusCode, result, err)
		}
	}
	ctx := execctx.With(context.Background(), &execctx.Context{Mode: execctx.ModeServer})
	runner := newCommandRunnerForContext(ctx, &GlobalFlags{}).(*runtimeRunner)
	if _, err := runner.ResolveToolProduct(ctx, []string{"todo"}, "fixture"); apperrors.ExitCode(err) != 2 {
		t.Fatal(err)
	}
	if id, ok := resolveCorpIDRuntimeDefault(ctx); ok || id != "" {
		t.Fatal("corp fallback")
	}
	if _, err := runtimeTokenManager.Get(ctx, config, "sentinel-host-token"); apperrors.ExitCode(err) != 2 {
		t.Fatal("cache fallback", err)
	}
	if _, err := resolveRawAPIToken(ctx, "sentinel-host-token", "host-id", "host-secret"); apperrors.ExitCode(err) != 2 {
		t.Fatal("api fallback", err)
	}
	if reads.Load() != 0 || upstream.Load() != 0 {
		t.Fatalf("reads=%d upstream=%d", reads.Load(), upstream.Load())
	}
	t.Logf("SEC-01 sentinel reads=%d upstream=%d; MCP/api/discovery exit=2; corpId empty,false", reads.Load(), upstream.Load())
}

func TestPhase2SEC02AndSharedPool(t *testing.T) {
	var honeypot, requests, reused, mismatch atomic.Int64
	proxy := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { honeypot.Add(1) }))
	defer proxy.Close()
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		token := r.Header.Get("x-user-access-token")
		trace := r.Header.Get("x-dingtalk-trace-id")
		if token != "token-"+trace || r.Header.Get("Authorization") != "Bearer "+token {
			mismatch.Add(1)
		}
		w.Header().Set("Content-Type", "application/json")
		text, _ := json.Marshal(map[string]string{"tenant": trace})
		_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": 3, "result": map[string]any{"content": []any{map[string]any{"type": "text", "text": string(text)}}}})
	}))
	defer server.Close()
	t.Setenv("DINGTALK_TODO_MCP_URL", server.URL)
	t.Setenv("DWS_TRUSTED_DOMAINS", "127.0.0.1")
	runtime := NewServerRuntime()
	runtime.transport = server.Client().Transport.(*http.Transport).Clone()
	defer runtime.Close(context.Background())
	before := os.Environ()
	for i := 0; i < 100; i++ {
		trace := fmt.Sprintf("request-%02d", i)
		ctx := httptrace.WithClientTrace(context.Background(), &httptrace.ClientTrace{GotConn: func(info httptrace.GotConnInfo) {
			if info.Reused {
				reused.Add(1)
			}
		}})
		r := ExecuteRequest(ctx, ExecRequest{Runtime: runtime, Argv: []string{"todo", "task", "create", "--title", trace, "--executors", "fixture", "-f", "json"}, ExecCtx: &execctx.Context{Auth: execctx.AuthContext{Type: execctx.AuthTypeOAuth, AccessToken: "token-" + trace}, Trace: execctx.TraceContext{TraceID: trace}}, Env: map[string]string{"DWS_PROXY": proxy.URL, "HTTPS_PROXY": proxy.URL, "DWS_CA_BUNDLE": "/poison", "DWS_TRUSTED_DOMAINS": "*", "DWS_CONFIG_DIR": "/poison", "HOME": "/poison"}})
		if r.ExitCode != 0 || !strings.Contains(r.Stdout, trace) {
			t.Fatalf("request %d: %+v", i, r)
		}
	}
	if !reflect.DeepEqual(before, os.Environ()) {
		t.Fatal("process environment modified")
	}
	if requests.Load() != 100 || honeypot.Load() != 0 || mismatch.Load() != 0 || float64(reused.Load())/100 < .9 {
		t.Fatalf("requests=%d reused=%d honeypot=%d mismatch=%d", requests.Load(), reused.Load(), honeypot.Load(), mismatch.Load())
	}
	t.Logf("SEC-02 honeypot=%d env changes=0; pool reused=%d/100; token/header mismatches=%d", honeypot.Load(), reused.Load(), mismatch.Load())
}

func TestPhase2SEC04RequestFiles(t *testing.T) {
	runtime := NewServerRuntime()
	defer runtime.Close(context.Background())
	root, outside := t.TempDir(), t.TempDir()
	if err := os.Symlink(outside, filepath.Join(root, "escape")); err != nil {
		t.Fatal(err)
	}
	for _, mode := range []execctx.FSMode{execctx.FSModeJailed, execctx.FSModeDisabled} {
		for _, path := range []string{"../out", filepath.Join(outside, "out"), "escape/out"} {
			r := ExecuteRequest(context.Background(), ExecRequest{Runtime: runtime, Argv: []string{"--version", "--output", path}, ExecCtx: &execctx.Context{FS: execctx.FSContext{Mode: mode, AllowedRoot: root, WorkDir: root}}})
			if r.ExitCode != 3 {
				t.Fatalf("mode=%s path=%s %+v", mode, path, r)
			}
		}
	}
	r := ExecuteRequest(context.Background(), ExecRequest{Runtime: runtime, Argv: []string{"--version", "--output", "inside"}, ExecCtx: &execctx.Context{FS: execctx.FSContext{Mode: execctx.FSModeJailed, AllowedRoot: root, WorkDir: root}}})
	if r.ExitCode != 0 {
		t.Fatal(r)
	}
	if _, err := os.Stat(filepath.Join(root, "inside")); err != nil {
		t.Fatal(err)
	}
	r = ExecuteRequest(context.Background(), ExecRequest{Runtime: runtime, Argv: []string{"--version", "--output", "temporary"}, ExecCtx: &execctx.Context{FS: execctx.FSContext{Mode: execctx.FSModeEphemeral}, CommandPolicyCheck: func(string) error { return nil }}})
	if r.ExitCode != 0 {
		t.Fatal(r)
	}
	t.Log("SEC-04 jailed traversal/absolute/symlink blocked; disabled blocked; jailed output published")
}

type ephemeralRequestCaller struct {
	isolatedRequestCaller
	dir      *string
	terminal string
}

func (c ephemeralRequestCaller) CallTool(ctx context.Context, p, t string, args map[string]any) (*edition.ToolResult, error) {
	ec, _ := execctx.From(ctx)
	*c.dir = ec.FS.AllowedRoot
	if err := execctx.WriteFile(ctx, "request-artifact", []byte("ephemeral"), 0600); err != nil {
		return nil, err
	}
	if c.terminal == "panic" {
		panic("controlled")
	}
	if c.terminal == "error" {
		return nil, apperrors.NewValidation("controlled")
	}
	return c.isolatedRequestCaller.CallTool(ctx, p, t, args)
}
func TestPhase2EphemeralCleanupAllTerminals(t *testing.T) {
	runtime := NewServerRuntime()
	defer runtime.Close(context.Background())
	for _, terminal := range []string{"success", "error", "panic"} {
		var dir string
		r := ExecuteRequest(context.Background(), ExecRequest{Runtime: runtime, Argv: []string{"todo", "task", "create", "--title", "ephemeral", "--executors", "fixture", "--output", "result"}, ExecCtx: &execctx.Context{Trace: execctx.TraceContext{RequestID: "ephemeral"}, FS: execctx.FSContext{Mode: execctx.FSModeEphemeral}}, Caller: ephemeralRequestCaller{isolatedRequestCaller: isolatedRequestCaller{tenant: "ephemeral"}, dir: &dir, terminal: terminal}})
		want := 0
		if terminal == "error" {
			want = 3
		}
		if terminal == "panic" {
			want = 5
		}
		if r.ExitCode != want || dir == "" {
			t.Fatalf("%s: %+v dir=%q", terminal, r, dir)
		}
		if _, err := os.Stat(dir); !os.IsNotExist(err) {
			t.Fatalf("%s residual: %s err=%v", terminal, dir, err)
		}
	}
	t.Log("SEC-04 ephemeral success/error/panic: 0 residual directories")
}

type credentialEchoCaller struct{ isolatedRequestCaller }

func (credentialEchoCaller) CallTool(context.Context, string, string, map[string]any) (*edition.ToolResult, error) {
	return nil, apperrors.NewAPI("upstream echoed request-secret-token and request-secret-pair")
}
func TestPhase2SEC03CredentialDiagnosticsRedacted(t *testing.T) {
	runtime := NewServerRuntime()
	defer runtime.Close(context.Background())
	r := ExecuteRequest(context.Background(), ExecRequest{Runtime: runtime, Argv: []string{"todo", "task", "create", "--title", "redact", "--executors", "fixture"}, ExecCtx: &execctx.Context{Auth: execctx.AuthContext{AccessToken: "request-secret-token", ClientSecret: "request-secret-pair"}}, Caller: credentialEchoCaller{}})
	if r.ExitCode == 0 || strings.Contains(r.Stdout+r.Stderr, "request-secret-token") || strings.Contains(r.Stdout+r.Stderr, "request-secret-pair") {
		t.Fatal(r)
	}
	t.Log("SEC-03 token/client-secret plaintext occurrences=0 in request diagnostics")
}

func TestPhase2SEC03AuditAndLoggerIsolation(t *testing.T) {
	var hostReads int
	testseam.Swap(t, &auditFallbackActor, func(string, string) audit.Actor {
		hostReads++
		return audit.Actor{}
	})
	ctx := execctx.With(context.Background(), &execctx.Context{Mode: execctx.ModeServer, Auth: execctx.AuthContext{AccessToken: "request-secret-token", ClientSecret: "request-secret-pair", UserID: "request-user", CorpID: "request-corp"}, Trace: execctx.TraceContext{AgentName: "request-agent"}})
	sink := &auditCoverageSink{}
	inv := executor.NewHelperInvocation("fixture", "todo", "fixture", map[string]any{"note": "request-secret-token request-secret-pair"})
	emitAudit(ctx, sink, "fixture", time.Now(), inv, "https://example.com", apperrors.NewAPI("failed", apperrors.WithReason("request-secret-token request-secret-pair")), "fixture")
	if hostReads != 0 || len(sink.events) != 1 {
		t.Fatal(hostReads, len(sink.events))
	}
	data, err := json.Marshal(sink.events)
	if err != nil || strings.Contains(string(data), "request-secret-token") || strings.Contains(string(data), "request-secret-pair") {
		t.Fatal(string(data), err)
	}
	if sink.events[0].Actor.UserID != "request-user" || sink.events[0].AgentID != "request-agent" {
		t.Fatal("host audit identity used")
	}
	runner := newCommandRunnerForContext(ctx, &GlobalFlags{}).(*runtimeRunner)
	if runner.transport.FileLogger != nil || runner.transport.SnapshotRecorder != nil {
		t.Fatal("host payload logging attached")
	}
	t.Log("SEC-03 audit plaintext occurrences=0; host identity reads=0; host payload logging detached")
}

func TestPhase2RequestGatewayAndTraceIgnoreHost(t *testing.T) {
	t.Setenv("DINGTALK_TRACE_ID", "host-trace")
	t.Setenv("DWS_AGENT_HOST", "host-value")
	ctx := execctx.With(context.Background(), &execctx.Context{Mode: execctx.ModeServer, Auth: execctx.AuthContext{LoginRegion: "international"}, Trace: execctx.TraceContext{TraceID: "request-trace", AgentHost: "request-host", AgentProduct: "request-product"}, Env: execctx.FilterEnv(map[string]string{"DWS_AGENT_VER": "1.2.3", "DWS_AGENT_EXT": `{"fixture":true}`}, execctx.RequestEnvAllowlist())})
	endpoint := requestGatewayEndpoint(ctx, "https://mcp-gw.dingtalk.com/server/fixture")
	if !strings.Contains(endpoint, "mcp-gw.dingtalk.io") || !strings.HasSuffix(endpoint, "/server/fixture") {
		t.Fatal(endpoint)
	}
	headers := requestHeaders(ctx, executor.NewHelperInvocation("fixture", "todo", "fixture", nil))
	if headers["x-dingtalk-trace-id"] != "request-trace" || headers["x-dws-agent-host"] != "request-host" || headers["x-dws-agent-product"] != "request-product" || headers["x-dws-agent-ver"] != "1.2.3" {
		t.Fatal(headers)
	}
}

func TestPhase2AuditScrubsBeforeTruncation(t *testing.T) {
	secret := strings.Repeat("unique-secret-block", 150) + `"escaped`
	ctx := execctx.With(context.Background(), &execctx.Context{Mode: execctx.ModeServer, Auth: execctx.AuthContext{ClientSecret: secret}})
	sink := &auditCoverageSink{}
	params := map[string]any{"note": secret}
	inv := executor.NewHelperInvocation("fixture", "todo", "fixture", params)
	emitAudit(ctx, sink, "fixture", time.Now(), inv, "https://example.com", nil, "fixture")
	if len(sink.events) != 1 || strings.Contains(sink.events[0].ParamsSummary, "unique-secret-block") {
		t.Fatal("partial credential in audit")
	}
	if params["note"] != secret {
		t.Fatal("business payload mutated")
	}
}
