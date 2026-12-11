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
