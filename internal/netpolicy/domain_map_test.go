// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");
package netpolicy

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/pkg/edition"
)

func TestCrossPlatformCoverageGatewayRedirect(t *testing.T) {
	file := filepath.Join(t.TempDir(), "domain-map.json")
	if err := os.WriteFile(file, []byte(`{"api.example.com":"https://gateway.example/api"}`), 0600); err != nil {
		t.Fatal(err)
	}
	p, err := Resolve(Settings{}, Overrides{}, Environment{"DWS_DOMAIN_MAP_ENABLED": "1", "DWS_DOMAIN_MAP_FILE": file})
	if err != nil {
		t.Fatal(err)
	}
	req, _ := http.NewRequest("GET", "https://api.example.com/a%2Fb", nil)
	req = req.WithContext(WithPolicy(req.Context(), p))
	calls := 0
	client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.URL.EscapedPath() != "/api/a%2Fb" || r.Host != "" {
			t.Fatal(r.URL, r.Host)
		}
		return &http.Response{StatusCode: 302, Header: http.Header{"Location": []string{"https://outside.example/"}}, Body: io.NopCloser(strings.NewReader(""))}, nil
	})}
	_, err = Do(client, req)
	if err == nil || !strings.Contains(err.Error(), "gateway redirect denied") || calls != 1 || req.URL.Host != "api.example.com" {
		t.Fatal(err, calls, req.URL)
	}
}

func TestCrossPlatformCoverageDomainMapStrictDial(t *testing.T) {
	file := filepath.Join(t.TempDir(), "domain-map.json")
	if err := os.WriteFile(file, []byte(`{"api.example":"gw.example"}`), 0600); err != nil {
		t.Fatal(err)
	}
	p, err := Resolve(Settings{}, Overrides{}, Environment{"DWS_DOMAIN_MAP_ENABLED": "1", "DWS_DOMAIN_MAP_FILE": file, "DWS_DOMAIN_MAP_STRICT": "1", "DWS_DOMAIN_MAP_BYPASS": "ok.example,.internal,192.0.2.0/24", "DWS_PROXY": "http://proxy.example:8080"})
	if err != nil {
		t.Fatal(err)
	}
	reached := errors.New("test dial reached")
	base := &http.Transport{DialContext: func(context.Context, string, string) (net.Conn, error) { return nil, reached }}
	dial := p.Transport(base).DialContext
	for addr, allow := range map[string]bool{"gw.example:443": true, "proxy.example:8080": true, "proxy.example:80": false, "ok.example:443": true, "sub.ok.example:443": false, "sub.internal:443": true, "192.0.2.10:443": true, "10.0.0.1:443": true, "public.invalid:443": false} {
		_, err := dial(context.Background(), "tcp", addr)
		if errors.Is(err, reached) != allow {
			t.Fatal(addr, err)
		}
	}
	if _, err := base.DialContext(context.Background(), "tcp", "public.invalid:443"); err != reached {
		t.Fatal("caller transport changed")
	}
}

func gatewayTestPolicy(t *testing.T, bypass string) *Policy {
	t.Helper()
	file := filepath.Join(t.TempDir(), "domain-map.json")
	if err := os.WriteFile(file, []byte(`{"api.example":"https://gw.example/api"}`), 0600); err != nil {
		t.Fatal(err)
	}
	p, err := Resolve(Settings{}, Overrides{}, Environment{"DWS_PROXY": "direct", "DWS_DOMAIN_MAP_ENABLED": "1", "DWS_DOMAIN_MAP_STRICT": "1", "DWS_DOMAIN_MAP_FILE": file, "DWS_DOMAIN_MAP_BYPASS": bypass})
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestCrossPlatformCoverageDomainMapPolicyBoundaries(t *testing.T) {
	p := gatewayTestPolicy(t, "allow.example:443")
	for target, action := range map[string]string{"https://api.example/x": "mapped", "https://allow.example:8443": "blocked", "https://allow.example": "bypass"} {
		u, err := url.Parse(target)
		if err != nil {
			t.Fatal(err)
		}
		e, err := p.Explain(u)
		if err != nil || e.DomainMapAction != action || !e.DomainMapEnabled || !e.DomainMapStrict || e.DomainMapRules != 1 {
			t.Fatal(e, err)
		}
		if action == "blocked" && e.Route != "blocked" || action == "mapped" && e.Gateway != "https://gw.example" {
			t.Fatal(e)
		}
	}
	u, _ := url.Parse("https://other.example")
	if e, err := gatewayTestPolicy(t, "*").Explain(u); err != nil || e.DomainMapAction != "bypass" {
		t.Fatal(e, err)
	}
	if _, err := Resolve(Settings{}, Overrides{}, Environment{"DWS_DOMAIN_MAP_ENABLED": "invalid"}); err == nil {
		t.Fatal("accepted invalid flag")
	}
	file := filepath.Join(t.TempDir(), "map")
	if err := os.WriteFile(file, []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Resolve(Settings{}, Overrides{}, Environment{"DWS_DOMAIN_MAP_ENABLED": "1", "DWS_DOMAIN_MAP_FILE": file, "DWS_DOMAIN_MAP_BYPASS": "invalid/path"}); err == nil {
		t.Fatal("accepted invalid bypass")
	}
	dial := p.Transport(&http.Transport{}).DialContext
	if _, err := dial(context.Background(), "tcp", "missing-port"); err == nil {
		t.Fatal("accepted missing port")
	}
	for proxy, addr := range map[string]string{"https://proxy.example": "proxy.example:443", "http://proxy.example": "proxy.example:80", "socks5://proxy.example": "proxy.example:1080"} {
		u, _ := url.Parse(proxy)
		if !proxyAddress(u, addr) {
			t.Fatal(proxy, addr)
		}
	}
	if proxyAddress(nil, "addr") {
		t.Fatal("matched absent proxy")
	}
	req, _ := http.NewRequest("POST", "https://other.example", nil)
	body := &gatewayTestBody{Reader: strings.NewReader("payload")}
	req.Body = body
	if _, err := p.RoundTripper(nil).RoundTrip(req); err == nil || !body.closed {
		t.Fatal("denied request body", err, body.closed)
	}
	req, _ = http.NewRequest("GET", "https://allow.example", nil)
	sentinel := errors.New("base invoked")
	rt := p.RoundTripper(roundTripFunc(func(got *http.Request) (*http.Response, error) {
		if got != req {
			t.Fatal("bypass changed request")
		}
		return nil, sentinel
	}))
	if _, err := rt.RoundTrip(req); err != sentinel {
		t.Fatal(err)
	}
}

type gatewayTestBody struct {
	*strings.Reader
	closed bool
}

func (b *gatewayTestBody) Close() error { b.closed = true; return nil }

func TestCrossPlatformCoverageGatewayRedirectBoundaries(t *testing.T) {
	p := gatewayTestPolicy(t, "")
	req, _ := http.NewRequest("GET", "https://api.example/start", nil)
	for _, tc := range []struct {
		location string
		wantErr  string
	}{{"next%2Fpart?q=x", ""}, {"https://gw.example/%61pi/resource", "gateway redirect denied"}, {"%zz", "invalid gateway redirect"}} {
		next := req.Clone(req.Context())
		next.Response = &http.Response{Header: http.Header{"Location": {tc.location}}}
		var checked bool
		check := gatewayRedirectPolicy(p.domainMap, func(r *http.Request, via []*http.Request) error {
			checked = true
			if r.URL.String() != "https://api.example/next%2Fpart?q=x" || len(via) != 1 {
				t.Fatal(r.URL, via)
			}
			return nil
		})
		err := check(next, []*http.Request{req})
		if tc.wantErr == "" {
			if err != nil || !checked {
				t.Fatal(err, checked)
			}
		} else if err == nil || !strings.Contains(err.Error(), tc.wantErr) || checked {
			t.Fatal(err, checked)
		}
	}
	direct, _ := http.NewRequest("GET", "https://localhost/x", nil)
	check := gatewayRedirectPolicy(p.domainMap, nil)
	via := []*http.Request{direct}
	if err := check(direct, via); err != nil {
		t.Fatal(err)
	}
	for len(via) < 10 {
		via = append(via, direct)
	}
	if err := check(direct, via); err == nil || !strings.Contains(err.Error(), "10 redirects") {
		t.Fatal(err)
	}
}

func TestCrossPlatformCoverageGatewayOverlay(t *testing.T) {
	old := edition.Get()
	t.Cleanup(func() { edition.Override(old) })
	hooks := *old
	file := filepath.Join(t.TempDir(), "domain-map.json")
	if err := os.WriteFile(file, []byte(`{"*.example.com":"https://gateway.example/files"}`), 0600); err != nil {
		t.Fatal(err)
	}
	env := Environment{"DWS_DOMAIN_MAP_ENABLED": "1", "DWS_DOMAIN_MAP_FILE": file, "DWS_DOMAIN_MAP_BYPASS": "skip.example.com", "DWS_PROXY": "http://proxy.example:8080"}
	p := mustPolicy(t, Settings{}, Overrides{}, env)
	calls, sends := 0, 0
	failed := errors.New("overlay rejected request")
	base := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		sends++
		if r.Body != nil {
			defer r.Body.Close()
		}
		if r.Method == http.MethodPut && r.URL.Host == "gateway.example" {
			body, err := io.ReadAll(r.Body)
			if err != nil || string(body) != "payload" || r.Host != "" || r.URL.RequestURI() != "/files/a%2Fb?q=x%20y" || r.Header.Get("X-Overlay") != "yes" {
				t.Fatal("mapped upload changed")
			}
		} else if r.Header.Get("X-Overlay") != "" {
			t.Fatal("overlay header leaked")
		}
		return &http.Response{StatusCode: 200, Body: http.NoBody, Request: r}, nil
	})
	hooks.GatewayRoundTrip = func(r *http.Request, next http.RoundTripper) (*http.Response, error) {
		calls++
		if r.URL.Host != "gateway.example" {
			t.Fatal("unexpected overlay destination")
		}
		if r.URL.Path == "/files/reject" {
			return nil, failed
		}
		r.Header.Set("X-Overlay", "yes")
		return next.RoundTrip(r)
	}
	edition.Override(&hooks)
	rt := p.RoundTripper(base)
	req, err := http.NewRequest(http.MethodPut, "https://api.example.com/a%2Fb?q=x%20y", strings.NewReader("payload"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = rt.RoundTrip(req); err != nil || calls != 1 || sends != 1 || req.Header.Get("X-Overlay") != "" || req.URL.Host != "api.example.com" {
		t.Fatal("overlay did not isolate upload", err)
	}
	for _, raw := range []string{"https://skip.example.com", "https://other.example", "http://api.example.com", "ws://api.example.com", "wss://api.example.com", "https://gateway.example/files/already"} {
		r, _ := http.NewRequest(http.MethodGet, raw, nil)
		if _, err := rt.RoundTrip(r); err != nil || calls != 1 {
			t.Fatal(raw, err)
		}
	}
	before := sends
	reject, _ := http.NewRequest(http.MethodGet, "https://api.example.com/reject", nil)
	if _, err = rt.RoundTrip(reject); !errors.Is(err, failed) || calls != 2 || sends != before {
		t.Fatal("unexpected fallback", err)
	}
	env["DWS_DOMAIN_MAP_STRICT"] = "1"
	strict := mustPolicy(t, Settings{}, Overrides{}, env)
	blocked, _ := http.NewRequest(http.MethodGet, "https://unknown.example", nil)
	if _, err = strict.RoundTripper(base).RoundTrip(blocked); err == nil || calls != 2 || sends != before {
		t.Fatal("strict denial bypassed")
	}
	hooks2 := *old
	hooks2.GatewayRoundTrip = func(r *http.Request, next http.RoundTripper) (*http.Response, error) {
		return next.RoundTrip(r)
	}
	edition.Override(&hooks2)
	managed := &http.Transport{DialContext: func(_ context.Context, _, addr string) (net.Conn, error) {
		if addr != "proxy.example:8080" {
			t.Errorf("managed proxy lost: %s", addr)
		}
		return nil, failed
	}}
	if _, err = strict.RoundTripper(managed).RoundTrip(reject); !errors.Is(err, failed) {
		t.Fatal(err)
	}
}

func TestCrossPlatformCoverageGatewayGuard(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	for _, tc := range []string{"scheme", "host", "authority", "prefix", "traversal", "userinfo", "context", "reject", "replay", "nil"} {
		t.Run(tc, func(t *testing.T) {
			body := &gatewayTestBody{Reader: strings.NewReader("data")}
			req, _ := http.NewRequestWithContext(ctx, "POST", "https://gateway.example/api/file", body)
			req.Host = "" // Same as the mapped request passed to the hook.
			if tc == "traversal" {
				req.URL.Path = "/api/../other"
			}
			sends := 0
			base := roundTripFunc(func(r *http.Request) (*http.Response, error) {
				sends++
				r.Body.Close()
				return &http.Response{StatusCode: 200, Body: http.NoBody}, nil
			})
			_, err := gatewayHop(req, base, func(r *http.Request, next http.RoundTripper) (*http.Response, error) {
				switch tc {
				case "scheme":
					r.URL.Scheme = "http"
				case "host":
					r.URL.Host = "other.example"
				case "authority":
					r.Host = "other.example"
				case "prefix":
					r.URL.Path = "/elsewhere"
				case "userinfo":
					r.URL.User = url.User("unexpected")
				case "context":
					r = r.WithContext(context.Background())
				case "reject":
					return nil, errors.New("rejected")
				case "nil":
					return nil, nil
				case "replay":
					if _, err := next.RoundTrip(r); err != nil {
						t.Fatal(err)
					}
				}
				return next.RoundTrip(r)
			})
			if !body.closed || (tc != "nil" && err == nil) {
				t.Fatal("guard failed", err, body.closed)
			}
			if tc == "replay" {
				if sends != 1 || !strings.Contains(err.Error(), "already used") {
					t.Fatal(sends, err)
				}
			} else if sends != 0 {
				t.Fatal("unexpected send")
			}
		})
	}
}

func TestCrossPlatformCoverageExplainPlainHTTP(t *testing.T) {
	file := filepath.Join(t.TempDir(), "map.json")
	if err := os.WriteFile(file, []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, strict := range []string{"0", "1"} {
		p := mustPolicy(t, Settings{}, Overrides{}, Environment{"DWS_DOMAIN_MAP_ENABLED": "1", "DWS_DOMAIN_MAP_FILE": file, "DWS_DOMAIN_MAP_STRICT": strict, "DWS_DOMAIN_MAP_BYPASS": "skip.example:80"})
		for _, raw := range []string{"http://example.com", "http://skip.example", "http://127.0.0.1", "ws://example.com", "wss://example.com"} {
			u, _ := url.Parse(raw)
			want := "bypass"
			if strict == "1" && raw == "http://example.com" {
				want = "blocked"
			}
			if e, err := p.Explain(u); err != nil || e.DomainMapAction != want {
				t.Fatal(raw, e.DomainMapAction, err)
			}
		}
	}
}
