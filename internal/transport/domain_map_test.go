// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");
package transport

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestCrossPlatformCoverageDomainMapMCPQuery(t *testing.T) {
	seen := make(chan string, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen <- r.URL.RequestURI()
		fmt.Fprint(w, `{"jsonrpc":"2.0","id":3,"result":{"content":[]}}`)
	}))
	defer server.Close()
	dir := t.TempDir()
	file := filepath.Join(dir, "domain-map.json")
	if err := os.WriteFile(file, []byte(fmt.Sprintf(`{"mcp-gw.dingtalk.com":"%s/gw","untrusted.invalid":"%s"}`, server.URL, server.URL)), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DWS_DOMAIN_MAP_ENABLED", "1")
	t.Setenv("DWS_DOMAIN_MAP_FILE", file)
	t.Setenv("DWS_PROXY", "direct")
	c := NewClient(server.Client())
	if err := c.ValidateTrustedEndpoint("https://untrusted.invalid"); err == nil {
		t.Fatal("mapping granted upstream trust")
	}
	_, err := c.CallTool(context.Background(), "https://mcp-gw.dingtalk.com/path?id=a%2Fb", "demo", nil)
	if err != nil {
		t.Fatal(err)
	}
	if path := <-seen; path != "/gw/path?id=a%2Fb" {
		t.Fatal(path)
	}
}
