// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package helpers

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/netpolicy"
)

func TestCrossPlatformCoverageConnectGateway(t *testing.T) {
	var hits atomic.Int32
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		switch r.URL.Path {
		case "/gw/v1.0/oauth2/accessToken":
			fmt.Fprint(w, `{"accessToken":"fixture"}`)
		case "/gw/card", "/gw/v1.0/robot/groupMessages/send":
			fmt.Fprint(w, "{}")
		default:
			t.Errorf("unexpected endpoint %s", r.URL.Path)
			w.WriteHeader(404)
		}
	}))
	defer gateway.Close()
	policy := func(mapping string) context.Context {
		file := filepath.Join(t.TempDir(), "map.json")
		if err := os.WriteFile(file, []byte(mapping), 0600); err != nil {
			t.Fatal(err)
		}
		p, err := netpolicy.Resolve(netpolicy.Settings{}, netpolicy.Overrides{}, netpolicy.Environment{"DWS_PROXY": "direct", "DWS_DOMAIN_MAP_ENABLED": "1", "DWS_DOMAIN_MAP_FILE": file, "DWS_DOMAIN_MAP_STRICT": "1"})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(p.CloseIdleConnections)
		return netpolicy.WithPolicy(context.Background(), p)
	}
	ctx := policy(fmt.Sprintf(`{"api.dingtalk.com":"%s/gw"}`, gateway.URL))
	deny := policy("{}")
	c := newAICardClient("fixture", "", "")
	poll := &atMentionPoller{botClient: c}
	check := func(err error) {
		t.Helper()
		if err == nil || !strings.Contains(err.Error(), "strict denied") {
			t.Fatal("expected strict denial")
		}
	}
	_, err := c.accessToken(deny)
	check(err)
	if _, err = c.callRaw(ctx, http.MethodPost, "/card", nil); err != nil {
		t.Fatal(err)
	}
	if err = poll.sendGroupReply(ctx, "group", "hello"); err != nil {
		t.Fatal(err)
	}
	_, err = c.callRaw(deny, http.MethodPost, "/card", nil)
	check(err)
	check(poll.sendGroupReply(deny, "group", "hello"))
	if hits.Load() != 3 {
		t.Fatal(hits.Load())
	}
}
