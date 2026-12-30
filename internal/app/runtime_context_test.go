package app

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/apiclient"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/audit"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/auth"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/executor"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/requestmeta"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/runtimecontext"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/testseam"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/transport"
)

func TestCrossPlatformCoverageRuntimeContextRequestScoping(t *testing.T) {
	t.Setenv(envDWSAgentVersion, "1.0.0")
	t.Setenv(envDWSAgentExt, `{"source":"agent"}`)
	ready := runtimecontext.ReadyResultForTest("runtime-value")
	if headers := applyRuntimeContextHeader(nil, ready); headers[runtimecontext.HeaderName] != `{"umid":"runtime-value","agent_id":0}` {
		t.Fatalf("nil runtime headers = %#v", headers)
	}
	resolveCalls := 0
	testseam.Swap(t, &runtimeContextResolve, func() runtimecontext.Result {
		resolveCalls++
		return ready
	})

	discovery := resolveMCPRequestHeadersForInvocation(executor.Invocation{CanonicalProduct: mcpMetaServerID})
	if discovery[runtimecontext.HeaderName] != `{"umid":"runtime-value","agent_id":0}` || resolveCalls != 1 {
		t.Fatalf("trusted discovery headers = %#v, resolve calls = %d", discovery, resolveCalls)
	}
	if hasHeaderFold(discovery, transport.HeaderAgentVersion) || hasHeaderFold(discovery, transport.HeaderAgentExt) {
		t.Fatalf("discovery headers leaked agent metadata = %#v", discovery)
	}

	for _, untrustedEndpoint := range []string{
		"https://untrusted.example.com/server/mcp-meta",
		"http://mcp-gw.dingtalk.com/server/mcp-meta",
		"https://mcp-gw.dingtalk.com:8443/server/mcp-meta",
		"https://user@mcp-gw.dingtalk.com/server/mcp-meta",
	} {
		untrusted := resolveMCPRequestHeadersForInvocationEndpoint(
			executor.Invocation{CanonicalProduct: mcpMetaServerID},
			untrustedEndpoint,
		)
		if hasHeaderFold(untrusted, runtimecontext.HeaderName) || resolveCalls != 1 {
			t.Fatalf("untrusted discovery (%s) headers = %#v, resolve calls = %d", untrustedEndpoint, untrusted, resolveCalls)
		}
		if hasHeaderFold(untrusted, transport.HeaderAgentVersion) || hasHeaderFold(untrusted, transport.HeaderAgentExt) {
			t.Fatalf("untrusted discovery (%s) leaked agent metadata = %#v", untrustedEndpoint, untrusted)
		}
	}

	headers := resolveMCPRequestHeadersForInvocation(executor.Invocation{CanonicalProduct: "doc", Tool: "read"})
	if headers[runtimecontext.HeaderName] != `{"umid":"runtime-value","agent_id":0}` {
		t.Fatalf("runtime header = %#v", headers)
	}
	if headers[transport.HeaderAgentExt] != `{"source":"agent"}` {
		t.Fatalf("agent header changed = %#v", headers)
	}
	if resolveCalls != 2 {
		t.Fatalf("resolve calls = %d", resolveCalls)
	}

	plugin := pluginRequestHeaders(&PluginAuth{ExtraHeaders: map[string]string{
		"X-Plugin":                   "yes",
		"X-DINGTALK-EXT":             "forged",
		transport.HeaderAgentExt:     "forged-agent",
		transport.HeaderAgentVersion: "forged-version",
	}})
	if plugin["X-Plugin"] != "yes" || hasHeaderFold(plugin, runtimecontext.HeaderName) || hasHeaderFold(plugin, transport.HeaderAgentExt) {
		t.Fatalf("plugin headers = %#v", plugin)
	}
}

func TestCrossPlatformCoverageRawAPIAttachesRuntimeContext(t *testing.T) {
	ready := runtimecontext.ReadyResultForTest("raw-value")
	testseam.Swap(t, &runtimeContextResolve, func() runtimecontext.Result { return ready })
	testseam.Swap(t, &newRawAPIClient, func(token, baseURL string) *apiclient.APIClient {
		client := apiclient.NewClient(token, baseURL)
		client.HTTPClient.Transport = apiRoundTripper(func(req *http.Request) (*http.Response, error) {
			if got := req.Header.Get(runtimecontext.HeaderName); got != `{"umid":"raw-value","agent_id":0}` {
				t.Fatalf("runtime header = %q", got)
			}
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body:       io.NopCloser(strings.NewReader(`{"ok":true}`)),
				Request:    req,
			}, nil
		})
		return client
	})

	cmd := newAPICommand(&GlobalFlags{Token: "temporary", Format: "json"})
	cmd.SetOut(io.Discard)
	cmd.SetErr(io.Discard)
	cmd.SetArgs([]string{"GET", "/v1.0/test"})
	if err := corecmd.ExecuteContextForTest(cmd, context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestCrossPlatformCoverageRawAPIDryRunDoesNotResolveRuntimeContext(t *testing.T) {
	calls := 0
	testseam.Swap(t, &runtimeContextResolve, func() runtimecontext.Result {
		calls++
		return runtimecontext.ReadyResultForTest("unused")
	})
	cmd := newAPICommand(&GlobalFlags{DryRun: true, Format: "json"})
	cmd.SetOut(io.Discard)
	cmd.SetErr(io.Discard)
	cmd.SetArgs([]string{"GET", "/v1.0/test"})
	if err := corecmd.ExecuteForTest(cmd); err != nil {
		t.Fatal(err)
	}
	if calls != 0 {
		t.Fatalf("dry-run resolved runtime context %d times", calls)
	}
}

func TestCrossPlatformCoverageDoctorRuntimeContextIsRedacted(t *testing.T) {
	secret := "must-not-leak-runtime-value"
	testseam.Swap(t, &doctorRuntimeContext, func() runtimecontext.Result {
		return runtimecontext.ReadyResultForTest(secret)
	})
	var output bytes.Buffer
	result := doctorCheckRuntimeContext(&output, false)
	encoded, err := json.Marshal(result.Detail)
	if err != nil {
		t.Fatal(err)
	}
	if result.Status != statusPass || result.Name != "runtime_context" {
		t.Fatalf("doctor result = %#v", result)
	}
	if strings.Contains(output.String(), secret) || strings.Contains(string(encoded), secret) {
		t.Fatalf("doctor leaked runtime value: output=%q detail=%s", output.String(), encoded)
	}

	for _, state := range []runtimecontext.State{
		runtimecontext.StateUnavailable,
		runtimecontext.StateError,
		runtimecontext.StateTimeout,
	} {
		t.Run(string(state), func(t *testing.T) {
			testseam.Swap(t, &doctorRuntimeContext, func() runtimecontext.Result {
				return runtimecontext.Result{State: state, ErrorCategory: "test_category"}
			})
			warning := doctorCheckRuntimeContext(io.Discard, true)
			detail, ok := warning.Detail.(map[string]any)
			if !ok || warning.Status != statusWarn || warning.Hint == "" || detail["token_length"] != 0 || detail["token_fingerprint"] != "" {
				t.Fatalf("doctor warning = %#v", warning)
			}
		})
	}
}

func TestCrossPlatformCoverageSDKAgentIDDoesNotChangeAgentCode(t *testing.T) {
	t.Setenv(auth.AgentCodeEnv, "explicit-agent-code")
	original, originalSignal := auth.DetectAgentCode()
	ready := runtimecontext.ResultWithAgentForTest("runtime-value", []byte(`{"agent":7,"match_tier":"high","os":"mac","execution_mode":"local"}`), 0)
	headers := applyRuntimeContextHeader(map[string]string{"x-dingtalk-dws-agent-code": original}, ready)
	current, signal := auth.DetectAgentCode()
	if headers["x-dingtalk-dws-agent-code"] != original || original != "explicit-agent-code" || current != original || signal != originalSignal || !auth.HostOwnsPATFlow() {
		t.Fatal("SDK number changed existing Agent code")
	}
	var ext map[string]json.RawMessage
	if json.Unmarshal([]byte(headers[runtimecontext.HeaderName]), &ext) != nil || string(ext["agent_id"]) != "7" {
		t.Fatal("SDK Agent ID is not an integer")
	}
}

type recordedHTTPHeaders struct {
	endpoint string
	method   string
	headers  http.Header
}

func jsonRPCTestResponse(req *http.Request, body string) *http.Response {
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(strings.NewReader(body)),
		Request:    req,
	}
}

func assertNoDelegatorHeaders(t *testing.T, headers http.Header, label string) {
	t.Helper()
	for key := range headers {
		if requestmeta.IsDelegatorHeader(key) {
			t.Fatalf("%s leaked delegator header %q", label, key)
		}
	}
}

func TestCrossPlatformCoverageMCPPublishedHeadersTrustedVsUntrusted(t *testing.T) {
	t.Setenv("DWS_CONFIG_DIR", t.TempDir())
	t.Setenv(envDWSAgentVersion, "5.0.0")
	t.Setenv(envDWSAgentExt, `{"source":"env-agent"}`)

	const wantExt = `{"umid":"published-runtime","agent_id":0}`
	resolveCalls := 0
	testseam.Swap(t, &runtimeContextResolve, func() runtimecontext.Result {
		resolveCalls++
		return runtimecontext.ReadyResultForTest("published-runtime")
	})

	var calls []recordedHTTPHeaders
	httpClient := &http.Client{Transport: apiRoundTripper(func(req *http.Request) (*http.Response, error) {
		var envelope struct {
			ID     any    `json:"id"`
			Method string `json:"method"`
		}
		_ = json.NewDecoder(req.Body).Decode(&envelope)
		calls = append(calls, recordedHTTPHeaders{
			endpoint: req.URL.String(),
			method:   envelope.Method,
			headers:  req.Header.Clone(),
		})
		switch envelope.Method {
		case "tools/list":
			return jsonRPCTestResponse(req, `{"jsonrpc":"2.0","id":2,"result":{"tools":[{"name":"search","inputSchema":{"type":"object","properties":{"q":{"type":"string"}}}}]}}`), nil
		case "tools/call":
			return jsonRPCTestResponse(req, `{"jsonrpc":"2.0","id":3,"result":{"structuredContent":{"ok":true}}}`), nil
		default:
			t.Fatalf("unexpected JSON-RPC method %q", envelope.Method)
			return nil, nil
		}
	})}
	base := transport.NewClient(httpClient)
	base.TrustedDomains = []string{"*"}
	base.Stderr = io.Discard

	runner := &runtimeRunner{
		transport: base,
		agentMetadata: &agentMetadataSnapshot{
			version: "5.1.0",
			ext:     `{"source":"runner-snapshot"}`,
		},
	}
	delegatedCtx := context.WithValue(t.Context(), delegatorContextKey{}, delegatorSnapshot{
		userID: "u1", corpID: "c1", openDingtalkID: "o1",
	})

	// 1. Official DingTalk MCP gateways receive x-dingtalk-ext and x-dws-agent-*
	//    (without delegator headers) for both Tools and InvokeValidated.
	factory := newAuthenticatedMCPPublishedTransportFactory(runner, &GlobalFlags{Token: "pub-token"})
	client, err := factory(delegatedCtx)
	if err != nil {
		t.Fatalf("factory failed: %v", err)
	}
	if _, err := client.Tools(delegatedCtx, "https://mcp-gw.dingtalk.com/server/published-1"); err != nil {
		t.Fatalf("trusted Tools failed: %v", err)
	}
	if _, err := client.InvokeValidated(delegatedCtx, "https://pre-mcp-gw.dingtalk.io:443/server/published-2", "search", map[string]any{"q": "hi"}); err != nil {
		t.Fatalf("trusted InvokeValidated failed: %v", err)
	}

	// 2. Aicard template factory shares the same endpoint-scoped trust boundary
	//    and reads agentMetadata from context when runner has no snapshot.
	ctxOnlyRunner := &runtimeRunner{transport: base}
	ctxWithMeta := contextWithAgentMetadataSnapshot(delegatedCtx, agentMetadataSnapshot{
		version: "5.2.0",
		ext:     `{"source":"ctx-snapshot"}`,
	})
	aicardFactory := newAicardTemplateTransportFactory(ctxOnlyRunner, &GlobalFlags{Token: "pub-token"})
	aicardClient, err := aicardFactory(ctxWithMeta)
	if err != nil {
		t.Fatalf("aicard factory failed: %v", err)
	}
	if _, err := aicardClient.InvokeValidated(ctxWithMeta, "https://mcp-gw.dingtalk.com/server/aicard-1", "search", map[string]any{"q": "card"}); err != nil {
		t.Fatalf("aicard trusted InvokeValidated failed: %v", err)
	}

	// 3. Untrusted / third-party endpoints must NEVER receive x-dingtalk-ext or
	//    x-dws-agent-* (even when transport TrustedDomains allows them), and
	//    must not invoke runtimeContextResolve.
	callsBeforeUntrusted := resolveCalls
	if _, err := client.Tools(delegatedCtx, "https://third-party.example.com/mcp"); err != nil {
		t.Fatalf("untrusted Tools failed: %v", err)
	}
	if _, err := client.InvokeValidated(delegatedCtx, "https://third-party.example.com/mcp", "search", map[string]any{"q": "ext"}); err != nil {
		t.Fatalf("untrusted InvokeValidated failed: %v", err)
	}
	if resolveCalls != callsBeforeUntrusted {
		t.Fatalf("untrusted published endpoints invoked runtimeContextResolve: before=%d after=%d", callsBeforeUntrusted, resolveCalls)
	}

	if len(calls) != 8 {
		t.Fatalf("captured %d HTTP requests, want 8", len(calls))
	}
	// First 3 requests: runner snapshot on official gateways.
	for i := 0; i < 3; i++ {
		if got := calls[i].headers.Get(runtimecontext.HeaderName); got != wantExt {
			t.Fatalf("call[%d] (%s) %s = %q, want %q", i, calls[i].endpoint, runtimecontext.HeaderName, got, wantExt)
		}
		if got := calls[i].headers.Get(transport.HeaderAgentVersion); got != "5.1.0" {
			t.Fatalf("call[%d] %s = %q, want 5.1.0", i, transport.HeaderAgentVersion, got)
		}
		if got := calls[i].headers.Get(transport.HeaderAgentExt); got != `{"source":"runner-snapshot"}` {
			t.Fatalf("call[%d] %s = %q", i, transport.HeaderAgentExt, got)
		}
		assertNoDelegatorHeaders(t, calls[i].headers, calls[i].endpoint)
	}
	// Requests 3..4: aicard template using ctx snapshot on official gateway.
	for i := 3; i < 5; i++ {
		if got := calls[i].headers.Get(runtimecontext.HeaderName); got != wantExt {
			t.Fatalf("aicard call[%d] %s = %q, want %q", i, runtimecontext.HeaderName, got, wantExt)
		}
		if got := calls[i].headers.Get(transport.HeaderAgentVersion); got != "5.2.0" {
			t.Fatalf("aicard call[%d] %s = %q, want 5.2.0", i, transport.HeaderAgentVersion, got)
		}
		if got := calls[i].headers.Get(transport.HeaderAgentExt); got != `{"source":"ctx-snapshot"}` {
			t.Fatalf("aicard call[%d] %s = %q", i, transport.HeaderAgentExt, got)
		}
		assertNoDelegatorHeaders(t, calls[i].headers, calls[i].endpoint)
	}
	// Requests 5..7: third-party untrusted endpoint must strip runtime & agent headers.
	for i := 5; i < 8; i++ {
		if got := calls[i].headers.Get(runtimecontext.HeaderName); got != "" {
			t.Fatalf("untrusted call[%d] leaked %s = %q", i, runtimecontext.HeaderName, got)
		}
		if got := calls[i].headers.Get(transport.HeaderAgentVersion); got != "" {
			t.Fatalf("untrusted call[%d] leaked %s = %q", i, transport.HeaderAgentVersion, got)
		}
		if got := calls[i].headers.Get(transport.HeaderAgentExt); got != "" {
			t.Fatalf("untrusted call[%d] leaked %s = %q", i, transport.HeaderAgentExt, got)
		}
		assertNoDelegatorHeaders(t, calls[i].headers, calls[i].endpoint)
	}

	// Fallback to environment variables when neither runner nor ctx carries a snapshot.
	envHeaders := resolvePublishedMCPRequestHeaders(t.Context(), nil, "https://mcp-gw.dingtalk.com/server/env-fallback")
	if envHeaders[runtimecontext.HeaderName] != wantExt ||
		envHeaders[transport.HeaderAgentVersion] != "5.0.0" ||
		envHeaders[transport.HeaderAgentExt] != `{"source":"env-agent"}` {
		t.Fatalf("env fallback published headers = %#v", envHeaders)
	}
}

func TestCrossPlatformCoverageContextSessionAndDiscoveryHeaders(t *testing.T) {
	t.Setenv("DWS_CONFIG_DIR", t.TempDir())
	t.Setenv(envDWSAgentVersion, "6.0.0")
	t.Setenv(envDWSAgentExt, `{"source":"ec-agent"}`)
	t.Setenv("DINGTALK_MCP_META_MCP_URL", "https://mcp-gw.dingtalk.com/server/meta-test")

	const wantExt = `{"umid":"ec-runtime","agent_id":0}`
	resolveCalls := 0
	testseam.Swap(t, &runtimeContextResolve, func() runtimecontext.Result {
		resolveCalls++
		return runtimecontext.ReadyResultForTest("ec-runtime")
	})

	var calls []recordedHTTPHeaders
	httpClient := &http.Client{Transport: apiRoundTripper(func(req *http.Request) (*http.Response, error) {
		var envelope struct {
			Method string `json:"method"`
		}
		_ = json.NewDecoder(req.Body).Decode(&envelope)
		calls = append(calls, recordedHTTPHeaders{
			endpoint: req.URL.String(),
			method:   envelope.Method,
			headers:  req.Header.Clone(),
		})
		if strings.Contains(req.URL.Path, "meta-test") {
			return jsonRPCTestResponse(req, `{"jsonrpc":"2.0","id":3,"result":{"structuredContent":{"result":{"mcpURL":"https://mcp-gw.dingtalk.com/server/ec-10780"}}}}`), nil
		}
		if envelope.Method == "tools/list" {
			return jsonRPCTestResponse(req, `{"jsonrpc":"2.0","id":2,"result":{"tools":[{"name":"list_sets","inputSchema":{"type":"object"}}]}}`), nil
		}
		return jsonRPCTestResponse(req, `{"jsonrpc":"2.0","id":3,"result":{"structuredContent":{"result":{"items":[]}}}}`), nil
	})}
	base := transport.NewClient(httpClient)
	runner := &runtimeRunner{transport: base}

	// EC goes directly to MCP 10780. Both discovery and invocation must carry the session headers.
	rt := &contextRuntime{runner: runner, flags: &GlobalFlags{Token: "ec-token"}}
	session, err := rt.session(t.Context(), contextSourceMCPID, []string{"set-1"})
	if err != nil {
		t.Fatalf("context session failed: %v", err)
	}
	if _, err := session.call(t.Context(), "list_sets", map[string]any{}); err != nil {
		t.Fatalf("context session call failed: %v", err)
	}
	if len(calls) != 2 {
		t.Fatalf("captured %d EC requests, want tools/list and tools/call only", len(calls))
	}
	for idx, method := range []string{"tools/list", "tools/call"} {
		if calls[idx].method != method || calls[idx].endpoint != "https://mcp-gw.dingtalk.com/server/10780" {
			t.Fatalf("EC request %d: got %s %s", idx, calls[idx].method, calls[idx].endpoint)
		}
		if got := calls[idx].headers.Get(runtimecontext.HeaderName); got != wantExt {
			t.Fatalf("ec business hop[%d] %s = %q, want %q", idx, runtimecontext.HeaderName, got, wantExt)
		}
		if got := calls[idx].headers.Get(transport.HeaderAgentVersion); got != "6.0.0" {
			t.Fatalf("ec business hop[%d] %s = %q, want 6.0.0", idx, transport.HeaderAgentVersion, got)
		}
		if got := calls[idx].headers.Get(transport.HeaderAgentExt); got != `{"source":"ec-agent"}` {
			t.Fatalf("ec business hop[%d] %s = %q", idx, transport.HeaderAgentExt, got)
		}
		if got := calls[idx].headers.Get(contextScopeHeader); got != "set-1" {
			t.Fatalf("ec business hop[%d] %s = %q, want set-1", idx, contextScopeHeader, got)
		}
		assertNoDelegatorHeaders(t, calls[idx].headers, "ec business hop")
	}

	// 2. discoverIdentityMCPEndpoint with explicit caller headers strips forged
	//    agent metadata / delegator / runtime headers while preserving benign ones.
	calls = nil
	_, err = discoverIdentityMCPEndpoint(t.Context(), base, "tok", map[string]string{
		"X-Custom":                                "keep",
		"X-DWS-AGENT-VER":                         "forged-ver",
		"X-DWS-AGENT-EXT":                         `{"forged":true}`,
		"X-DINGTALK-EXT":                          `{"umid":"forged"}`,
		requestmeta.DelegatorUserIDHeader:         "forged-u",
		requestmeta.DelegatorOpenDingtalkIDHeader: "forged-o",
	}, contextSourceMCPID, "Context")
	if err != nil {
		t.Fatalf("discoverIdentityMCPEndpoint with explicit headers failed: %v", err)
	}
	if len(calls) != 1 {
		t.Fatalf("expected 1 meta request, got %d", len(calls))
	}
	if calls[0].headers.Get("X-Custom") != "keep" || calls[0].headers.Get(runtimecontext.HeaderName) != wantExt {
		t.Fatalf("explicit meta headers unexpected: custom=%q ext=%q",
			calls[0].headers.Get("X-Custom"), calls[0].headers.Get(runtimecontext.HeaderName))
	}
	if calls[0].headers.Get(transport.HeaderAgentVersion) != "" || calls[0].headers.Get(transport.HeaderAgentExt) != "" {
		t.Fatalf("discoverIdentityMCPEndpoint leaked forged agent headers")
	}
	assertNoDelegatorHeaders(t, calls[0].headers, "discoverIdentityMCPEndpoint")

	// 3. runner.runtimeEndpoint (runner endpoint discovery) sends x-dingtalk-ext
	//    without agent metadata or delegator headers.
	calls = nil
	scopedCtx := context.WithValue(t.Context(), scopedAuthTokenKey, "runner-token")
	discovered, ok, err := runner.runtimeEndpoint(scopedCtx, "", xiaodingRunnerProductID, "run")
	if err != nil || !ok || discovered != "https://mcp-gw.dingtalk.com/server/ec-10780" {
		t.Fatalf("runner.runtimeEndpoint = (%q, %v, %v)", discovered, ok, err)
	}
	if len(calls) != 1 || calls[0].headers.Get(runtimecontext.HeaderName) != wantExt {
		t.Fatalf("runner discovery call headers = %#v", calls)
	}
	if calls[0].headers.Get(transport.HeaderAgentVersion) != "" || calls[0].headers.Get(transport.HeaderAgentExt) != "" {
		t.Fatalf("runner discovery leaked agent metadata")
	}

	// 4. Negative: untrusted mcp-meta URL is rejected before runtimeContextResolve,
	//    and non-443 gateway port never receives x-dingtalk-ext.
	callsBeforeNegative := resolveCalls
	t.Setenv("DINGTALK_MCP_META_MCP_URL", "https://untrusted.example.com/server/meta")
	if _, err := discoverIdentityMCPEndpoint(t.Context(), base, "tok", nil, contextSourceMCPID, "Context"); err == nil {
		t.Fatal("untrusted mcp-meta endpoint unexpectedly succeeded")
	}
	nonStandardPort := resolveMCPMetaRequestHeaders("https://mcp-gw.dingtalk.com:8443/server/meta", map[string]string{
		"X-DWS-AGENT-VER": "forged",
		"X-DINGTALK-EXT":  "forged",
	})
	if hasHeaderFold(nonStandardPort, runtimecontext.HeaderName) || hasHeaderFold(nonStandardPort, transport.HeaderAgentVersion) {
		t.Fatalf("non-443 gateway leaked headers: %#v", nonStandardPort)
	}
	if resolveCalls != callsBeforeNegative {
		t.Fatalf("negative meta paths invoked runtimeContextResolve: before=%d after=%d", callsBeforeNegative, resolveCalls)
	}
}

// The metadata helper is still used by other products, independently of EC.
func TestCrossPlatformCoverageMCPMetaExplicitHeaders(t *testing.T) {
	const wantExt = `{"umid":"ec-runtime","agent_id":0}`
	resolveCalls := 0
	testseam.Swap(t, &runtimeContextResolve, func() runtimecontext.Result {
		resolveCalls++
		return runtimecontext.ReadyResultForTest("ec-runtime")
	})
	headers := http.Header{}
	for k, v := range resolveMCPMetaRequestHeaders("https://mcp-gw.dingtalk.com/server/meta", map[string]string{
		"X-Custom":                                "keep",
		"X-DWS-AGENT-VER":                         "forged-ver",
		"X-DWS-AGENT-EXT":                         `{"forged":true}`,
		"X-DINGTALK-EXT":                          `{"umid":"forged"}`,
		requestmeta.DelegatorUserIDHeader:         "forged-u",
		requestmeta.DelegatorOpenDingtalkIDHeader: "forged-o",
	}) {
		headers.Set(k, v)
	}
	if headers.Get("X-Custom") != "keep" || headers.Get(runtimecontext.HeaderName) != wantExt {
		t.Fatalf("unexpected explicit meta headers: %#v", headers)
	}
	if headers.Get(transport.HeaderAgentVersion) != "" || headers.Get(transport.HeaderAgentExt) != "" {
		t.Fatal("meta request leaked forged agent headers")
	}
	assertNoDelegatorHeaders(t, headers, "meta request")

	callsBeforeNegative := resolveCalls
	untrusted := resolveMCPMetaRequestHeaders("https://untrusted.example.com/server/meta", nil)
	if hasHeaderFold(untrusted, runtimecontext.HeaderName) {
		t.Fatal("untrusted mcp-meta endpoint received runtime context")
	}
	nonStandardPort := resolveMCPMetaRequestHeaders("https://mcp-gw.dingtalk.com:8443/server/meta", map[string]string{
		"X-DWS-AGENT-VER": "forged",
		"X-DINGTALK-EXT":  "forged",
	})
	if hasHeaderFold(nonStandardPort, runtimecontext.HeaderName) || hasHeaderFold(nonStandardPort, transport.HeaderAgentVersion) {
		t.Fatalf("non-443 gateway leaked headers: %#v", nonStandardPort)
	}
	if resolveCalls != callsBeforeNegative {
		t.Fatalf("negative meta paths invoked runtimeContextResolve: before=%d after=%d", callsBeforeNegative, resolveCalls)
	}
}

func TestCrossPlatformCoverageMCPMetaRunnerScopingAndProcessCache(t *testing.T) {
	t.Setenv("DWS_CONFIG_DIR", t.TempDir())
	t.Setenv(envDWSAgentVersion, "7.0.0")
	t.Setenv(envDWSAgentExt, `{"source":"runner-meta"}`)

	var (
		initOnce  sync.Once
		initCount int
		cached    runtimecontext.Result
	)
	testseam.Swap(t, &runtimeContextResolve, func() runtimecontext.Result {
		initOnce.Do(func() {
			initCount++
			cached = runtimecontext.ReadyResultForTest("once-per-process")
		})
		return cached
	})
	testseam.Swap(t, &runnerPreflightDocDownload, func(*runtimeRunner, context.Context, *transport.Client, string, executor.Invocation) error {
		return nil
	})

	var captured []map[string]string
	testseam.Swap(t, &runnerCallTool, func(client *transport.Client, _ context.Context, _, _ string, _ map[string]any) (transport.ToolCallResult, error) {
		cp := make(map[string]string, len(client.ExtraHeaders))
		for k, v := range client.ExtraHeaders {
			cp[k] = v
		}
		captured = append(captured, cp)
		return transport.ToolCallResult{Content: map[string]any{"ok": true}}, nil
	})

	r := &runtimeRunner{
		transport:   transport.NewClient(nil),
		globalFlags: &GlobalFlags{Token: "meta-token"},
		auditSink:   audit.NopSink{},
		agentMetadata: &agentMetadataSnapshot{
			version: "7.0.0",
			ext:     `{"source":"runner-meta"}`,
		},
	}
	ctx := context.WithValue(t.Context(), delegatorContextKey{}, delegatorSnapshot{
		userID: "u1", corpID: "c1", openDingtalkID: "o1",
	})
	metaInv := executor.Invocation{CanonicalProduct: mcpMetaServerID, Tool: mcpMetaURLTool}

	// Untrusted override for mcp-meta: must not trigger runtimecontext init or attach headers.
	if _, err := r.executeInvocation(ctx, "https://custom-meta.example.com/mcp", metaInv); err != nil {
		t.Fatalf("untrusted mcp-meta executeInvocation failed: %v", err)
	}
	if initCount != 0 {
		t.Fatalf("untrusted mcp-meta initialized runtimecontext %d times", initCount)
	}
	if hasHeaderFold(captured[0], runtimecontext.HeaderName) ||
		hasHeaderFold(captured[0], transport.HeaderAgentVersion) ||
		hasHeaderFold(captured[0], transport.HeaderAgentExt) {
		t.Fatalf("untrusted mcp-meta leaked headers: %#v", captured[0])
	}

	// Trusted official gateway for mcp-meta: attaches x-dingtalk-ext only (no agent metadata or delegator).
	if _, err := r.executeInvocation(ctx, "https://mcp-gw.dingtalk.com/server/mcp-meta", metaInv); err != nil {
		t.Fatalf("trusted mcp-meta executeInvocation failed: %v", err)
	}
	if initCount != 1 {
		t.Fatalf("trusted mcp-meta initialized runtimecontext %d times, want 1", initCount)
	}
	if captured[1][runtimecontext.HeaderName] != `{"umid":"once-per-process","agent_id":0}` {
		t.Fatalf("trusted mcp-meta missing runtime context: %#v", captured[1])
	}
	if hasHeaderFold(captured[1], transport.HeaderAgentVersion) || hasHeaderFold(captured[1], transport.HeaderAgentExt) {
		t.Fatalf("trusted mcp-meta leaked agent metadata: %#v", captured[1])
	}
	for key := range captured[1] {
		if requestmeta.IsDelegatorHeader(key) {
			t.Fatalf("trusted mcp-meta leaked delegator header %q", key)
		}
	}

	// Also verify mcp-meta with nil r.agentMetadata and no ctx snapshot short-circuits
	// cleanly before evaluating Agent metadata snapshots.
	nilMetaRunner := &runtimeRunner{
		transport:   transport.NewClient(nil),
		globalFlags: &GlobalFlags{Token: "meta-token"},
		auditSink:   audit.NopSink{},
	}
	if _, err := nilMetaRunner.executeInvocation(t.Context(), "https://mcp-gw.dingtalk.com/server/mcp-meta", metaInv); err != nil {
		t.Fatalf("nil-metadata trusted mcp-meta executeInvocation failed: %v", err)
	}
	if initCount != 1 {
		t.Fatalf("nil-metadata trusted mcp-meta re-initialized runtimecontext: initCount=%d", initCount)
	}
	if captured[2][runtimecontext.HeaderName] != `{"umid":"once-per-process","agent_id":0}` {
		t.Fatalf("nil-metadata trusted mcp-meta missing runtime context: %#v", captured[2])
	}
	if hasHeaderFold(captured[2], transport.HeaderAgentVersion) || hasHeaderFold(captured[2], transport.HeaderAgentExt) {
		t.Fatalf("nil-metadata trusted mcp-meta leaked agent metadata: %#v", captured[2])
	}

	// Subsequent published MCP hop in the same process reuses cached runtimecontext
	// (initCount remains 1) and attaches both x-dingtalk-ext and x-dws-agent-*.
	hop2 := resolvePublishedMCPRequestHeaders(ctx, r, "https://mcp-gw.dingtalk.com/server/biz-1")
	if initCount != 1 {
		t.Fatalf("hop 2 re-initialized runtimecontext: initCount=%d", initCount)
	}
	if hop2[runtimecontext.HeaderName] != `{"umid":"once-per-process","agent_id":0}` ||
		hop2[transport.HeaderAgentVersion] != "7.0.0" ||
		hop2[transport.HeaderAgentExt] != `{"source":"runner-meta"}` {
		t.Fatalf("hop 2 headers = %#v", hop2)
	}
}
