package server

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http/httptest"
	"testing"
)

func TestWebhookPolicyRejectsBeforeEngine(t *testing.T) {
	calls := 0
	backend := testBackend()
	backend.Execute = func(context.Context, Request) Response { calls++; return Response{} }
	cfg := DefaultConfig()
	cfg.AllowCommands = []string{"chat", "dingtalk-tag"}
	service, err := New(cfg, backend, slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(service)
	defer ts.Close()
	for _, argv := range [][]string{
		{"chat", "message", "send-by-webhook"},
		{"dingtalk-tag", "manage", "login"},
		{"chat", "+messages-send-by-webhook"},
		{"--format", "json", "chat", "message", "send-by-webhook"},
		{"--yes", "chat", "+messages-send-by-webhook"},
	} {
		body, _ := json.Marshal(map[string]any{"argv": argv})
		status, _ := post(t, ts.Client(), ts.URL+"/v1/exec", string(body))
		if status != 403 {
			t.Fatalf("%v: HTTP %d", argv, status)
		}
	}
	if calls != 0 {
		t.Fatalf("engine calls=%d", calls)
	}
}
