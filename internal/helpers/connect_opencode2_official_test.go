// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package helpers

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// Opt in with the absolute path to @opencode/cli. The real CLI gets an
// isolated home, database and a loopback provider with no real API key.
func TestOpenCode2OfficialCLI(t *testing.T) {
	bin := os.Getenv("DWS_OPENCODE2_TEST_BIN")
	if bin == "" {
		t.Skip("set DWS_OPENCODE2_TEST_BIN to run the official CLI smoke test")
	}
	root := t.TempDir()
	for _, k := range []string{"HOME", "USERPROFILE", "XDG_CONFIG_HOME", "XDG_DATA_HOME", "XDG_STATE_HOME", "XDG_CACHE_HOME", "DWS_CONFIG_DIR"} {
		t.Setenv(k, root)
	}
	t.Setenv("OPENCODE_DISABLE_MODELS_FETCH", "1")
	t.Setenv("OPENCODE_CONFIG_CONTENT", "")
	t.Setenv("OPENCODE_CONFIG_DIR", root)
	t.Setenv("OPENCODE_CONFIG", filepath.Join(root, "opencode.json"))
	cmd := exec.CommandContext(t.Context(), bin, "--version")
	cmd.Env = opencode2Env()
	version, err := cmd.Output()
	if err != nil || !isOpencode2(bin) {
		t.Fatalf("expected v2: %q %v", version, err)
	}
	t.Logf("CLI %s", strings.TrimSpace(string(version)))
	var requests atomic.Int32
	var history, attachment atomic.Bool
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		body, _ := io.ReadAll(r.Body)
		if strings.Contains(string(body), "FIRST_MARKER") && strings.Contains(string(body), "SECOND_MARKER") {
			history.Store(true)
		}
		if strings.Contains(string(body), "ATTACHMENT_MARKER") {
			attachment.Store(true)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		for _, part := range []string{"hello", " world"} {
			fmt.Fprintf(w, "data: {\"id\":\"chatcmpl-test\",\"object\":\"chat.completion.chunk\",\"created\":1,\"model\":\"mock\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":%q},\"finish_reason\":null}]}\n\n", part)
		}
		fmt.Fprint(w, "data: {\"id\":\"chatcmpl-test\",\"object\":\"chat.completion.chunk\",\"created\":1,\"model\":\"mock\",\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
	}))
	defer provider.Close()
	cfg := fmt.Sprintf(`{"model":"local/mock","provider":{"local":{"npm":"@ai-sdk/openai-compatible","name":"local","options":{"baseURL":"%s/v1","apiKey":"fixture"},"models":{"mock":{"name":"mock"}}}}}`, provider.URL)
	if err := os.WriteFile(os.Getenv("OPENCODE_CONFIG"), []byte(cfg), 0600); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(root, "attachment #1.txt")
	if err := os.WriteFile(file, []byte("ATTACHMENT_MARKER"), 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	start := func() *opencode2Forwarder {
		f, err := newOpencode2Forwarder(bin, 20*time.Second, connectAgentOptions{WorkDir: root, Model: "local/mock", Memory: true, PrivateDiagnostics: true}, "bot")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = f.close() })
		if err := prepareEmployeeForwarder(ctx, f); err != nil {
			t.Fatal(err)
		}
		return f
	}
	f := start()
	if requests.Load() != 0 {
		t.Fatal("preflight called provider")
	}
	var preview string
	result, err := f.forwardStreamWithAttachments(ctx, "chat", "FIRST_MARKER", []connectMediaAttachment{{LocalPath: file, MediaType: "file"}}, func(s string) { preview = s })
	if err != nil || result != "hello world" || preview != result {
		t.Fatalf("stream %q %q %v", preview, result, err)
	}
	id := runnerSessions(f, "chat").currentID()
	_ = f.close()
	f = start()
	result, err = f.forward(ctx, "chat", "SECOND_MARKER")
	if err != nil || result != "hello world" || id == "" || runnerSessions(f, "chat").currentID() != id || !history.Load() || !attachment.Load() {
		t.Fatalf("resume: result %q err %v history %t attachment %t", result, err, history.Load(), attachment.Load())
	}
	if err = f.clearSession(ctx, "chat"); err != nil {
		t.Fatal(err)
	}
	if err = f.server.json(ctx, "GET", "/session/"+id, nil, nil); err != errOpencode2Missing {
		t.Fatalf("clear: %v", err)
	}
	t.Log("preflight, SSE, attachment, restart/resume, model override and DELETE verified")
}
