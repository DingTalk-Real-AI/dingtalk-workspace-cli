package app

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/execctx"
)

func TestServerPolicyTransportNegotiatesHTTP2(t *testing.T) {
	s := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	s.EnableHTTP2 = true
	s.StartTLS()
	defer s.Close()
	r := NewServerRuntime()
	defer r.CloseIdleConnections()
	r.transport.TLSClientConfig = s.Client().Transport.(*http.Transport).TLSClientConfig.Clone()
	c := http.Client{Transport: r.network.Transport(r.transport)}
	resp, err := c.Get(s.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.ProtoMajor != 2 {
		t.Fatalf("got %s", resp.Proto)
	}
}

func TestServerBudgetKeepsMCPTimeoutRequestScoped(t *testing.T) {
	runtime := NewServerRuntime()
	defer runtime.CloseIdleConnections()
	for _, budget := range []time.Duration{120 * time.Second, 15 * time.Second, 30 * time.Second} {
		ctx, cancel := context.WithTimeout(context.Background(), budget)
		ctx = execctx.With(ctx, &execctx.Context{Mode: execctx.ModeServer, HTTPTransport: runtime.transport})
		flags := &GlobalFlags{Timeout: 30}
		runner := newCommandRunnerForContext(ctx, flags).(*runtimeRunner)
		runner.applyServerBudget(ctx)
		cancel()
		want := max(30*time.Second, budget)
		client := runner.transport.HTTPClient
		if flags.Timeout != int(want/time.Second) || client.Timeout > want || client.Timeout <= want-time.Second || client.Transport != runtime.transport {
			t.Fatalf("budget %s: flag %d, HTTP timeout %s, shared pool %v", budget, flags.Timeout, client.Timeout, client.Transport == runtime.transport)
		}
	}
}
