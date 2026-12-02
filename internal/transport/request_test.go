package transport

import (
	"bytes"
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/execctx"
)

func TestRequestTransportClonesStateKeepsPoolAndFrozenTrust(t *testing.T) {
	t.Setenv("DWS_TRUSTED_DOMAINS", "*")
	t.Setenv("DWS_ALLOW_HTTP_ENDPOINTS", "1")
	pool := &http.Transport{MaxIdleConns: 256}
	defer pool.CloseIdleConnections()
	var firstErr, secondErr bytes.Buffer
	ctx := execctx.With(context.Background(), &execctx.Context{Mode: execctx.ModeServer, HTTPTransport: pool, HTTPTrustedDomains: []string{"trusted.example"}, IO: execctx.IOStreams{Err: &firstErr}})
	base := NewClientForContext(ctx, &http.Client{Timeout: time.Second})
	headers := map[string]string{"trace": "first"}
	first := base.WithAuth("token-first", headers).WithHTTPTimeout(2 * time.Second)
	headers["trace"] = "mutated"
	second := base.WithAuth("token-second", map[string]string{"trace": "second"}).WithHTTPTimeout(3 * time.Second)
	second.Stderr = &secondErr
	if first.HTTPClient.Transport != pool || second.HTTPClient.Transport != pool {
		t.Fatal("connection pool cloned")
	}
	if base.HTTPClient.Timeout != time.Second || first.HTTPClient.Timeout != 2*time.Second || second.HTTPClient.Timeout != 3*time.Second {
		t.Fatal("timeout crossed requests")
	}
	if first.AuthToken != "token-first" || second.AuthToken != "token-second" || first.ExtraHeaders["trace"] != "first" || first.Stderr != &firstErr || second.Stderr != &secondErr {
		t.Fatal("request state crossed")
	}
	if first.isEndpointTrusted("https://evil.example") || first.isEndpointTrusted("http://127.0.0.1") {
		t.Fatal("host trust read instead of frozen runtime snapshot")
	}
	if !first.isEndpointTrusted("https://trusted.example") {
		t.Fatal("frozen trust missing")
	}
}
