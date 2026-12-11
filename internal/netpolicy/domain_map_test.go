// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");
package netpolicy

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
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
