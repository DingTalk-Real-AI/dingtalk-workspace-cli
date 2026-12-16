package server

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func testBackend() Backend {
	return Backend{Execute: func(ctx context.Context, r Request) Response {
		if r.Argv[0] == "panic" {
			panic("sensitive stack")
		}
		if r.Argv[0] == "wait" {
			<-ctx.Done()
			return Response{Stderr: "collected before timeout"}
		}
		return Response{ExitCode: 2, ErrorType: "auth", Stdout: strings.Repeat("output", 100)}
	}, Schema: func(context.Context, string, string) (any, error) { return map[string]bool{"schema": true}, nil }}
}
func post(t *testing.T, client *http.Client, url, body string) (int, Response) {
	t.Helper()
	r, err := client.Post(url, "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer r.Body.Close()
	var value Response
	if err := json.NewDecoder(r.Body).Decode(&value); err != nil {
		t.Fatal(err)
	}
	return r.StatusCode, value
}

func TestProtocolStatusLimitsAndPanic(t *testing.T) {
	cfg := DefaultConfig()
	cfg.MaxRequestBytes = 128
	cfg.MaxOutputBytes = 32
	var logs bytes.Buffer
	s, err := New(cfg, testBackend(), slog.New(slog.NewJSONHandler(&logs, nil)))
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(s)
	defer ts.Close()
	for _, c := range []struct {
		body   string
		status int
	}{{`{`, 400}, {`{"argv":[]}`, 400}, {`{"argv":["read"],"unknown":1}`, 400}, {`{"argv":["read"],"timeout_ms":-1}`, 400}, {`{"argv":["read"],"timeout_ms":99999999}`, 400}, {`{"argv":["auth","login"]}`, 403}, {`{"argv":["-f","json","auth","login"]}`, 403}, {`{"argv":["read","--token=secret_xyz"]}`, 403}, {`{"argv":["read","--clientSecret","sec_123"]}`, 403}, {strings.Repeat("x", 129), 413}} {
		status, _ := post(t, ts.Client(), ts.URL+"/v1/exec", c.body)
		if status != c.status {
			t.Errorf("status %d expected %d", status, c.status)
		}
	}
	status, r := post(t, ts.Client(), ts.URL+"/v1/exec", `{"argv":["read"]}`)
	if status != 200 || r.ExitCode != 2 || !r.StdoutTruncated || len(r.Stdout) > 32 {
		t.Fatal(status, r)
	}
	status, r = post(t, ts.Client(), ts.URL+"/v1/exec", `{"argv":["wait"],"timeout_ms":5}`)
	if status != 504 || r.ExitCode != 124 || r.Stderr != "collected before timeout" {
		t.Fatal(status, r)
	}
	status, r = post(t, ts.Client(), ts.URL+"/v1/exec", `{"argv":["panic"]}`)
	if status != 200 || r.ExitCode != 5 || strings.Contains(r.Stderr, "stack") {
		t.Fatal(status, r)
	}
	ts.Close()
	if strings.Contains(logs.String(), "secret_xyz") || strings.Contains(logs.String(), "sec_123") {
		t.Fatal("secret in structured log")
	}
}

func TestConcurrencyDrainAndReadiness(t *testing.T) {
	cfg := DefaultConfig()
	cfg.MaxConcurrency = 1
	cfg.ShutdownTimeout = time.Second
	entered, release := make(chan struct{}), make(chan struct{})
	backend := testBackend()
	backend.Execute = func(context.Context, Request) Response { close(entered); <-release; return Response{} }
	s, err := New(cfg, backend, nil)
	if err != nil {
		t.Fatal(err)
	}
	listener, cleanup, err := Listen("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- s.Run(ctx, listener) }()
	url := "http://" + listener.Addr().String()
	first := make(chan struct{})
	go func() {
		defer close(first)
		resp, err := http.Post(url+"/v1/exec", "application/json", strings.NewReader(`{"argv":["read"]}`))
		if err == nil {
			io.Copy(io.Discard, resp.Body)
			resp.Body.Close()
		}
	}()
	<-entered
	status, _ := post(t, http.DefaultClient, url+"/v1/exec", `{"argv":["read"]}`)
	if status != 429 {
		t.Fatal(status)
	}
	cancel()
	deadline := time.Now().Add(time.Second)
	for s.Ready() && time.Now().Before(deadline) {
		runtime.Gosched()
	}
	r, err := http.Get(url + "/readyz")
	if err != nil {
		t.Fatal(err)
	}
	r.Body.Close()
	if r.StatusCode != 503 {
		t.Fatal(r.StatusCode)
	}
	status, _ = post(t, http.DefaultClient, url+"/v1/exec", `{"argv":["read"]}`)
	if status != 503 {
		t.Fatal(status)
	}
	close(release)
	<-first
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestUnixSocketOwnershipModeAndCleanup(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("UDS is intentionally unsupported on Windows")
	}
	path := filepath.Join(shortSocketDir(t), "service.sock")
	if err := os.WriteFile(path, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := Listen("unix://" + path); err == nil {
		t.Fatal("replaced regular file")
	}
	os.Remove(path)
	l, cleanup, err := Listen("unix://" + path)
	if err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0600 {
		t.Fatal(info, err)
	}
	if _, _, err := Listen("unix://" + path); err == nil {
		t.Fatal("replaced active socket")
	}
	l.Close()
	cleanup()
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("socket residual")
	}
	// Leave a socket inode behind, then establish that it is stale safely.
	l, _, err = Listen("unix://" + path)
	if err != nil {
		t.Fatal(err)
	}
	l.Close()
	l, cleanup, err = Listen("unix://" + path)
	if err != nil {
		t.Fatal(err)
	}
	l.Close()
	cleanup()
}

func TestConfigValidation(t *testing.T) {
	for _, edit := range []func(*Config){func(c *Config) { c.MaxConcurrency = 0 }, func(c *Config) { c.MaxTimeout = time.Second }, func(c *Config) { c.FSMode = "host-native" }, func(c *Config) { c.FSMode = "jailed"; c.FSRoot = "relative" }, func(c *Config) { c.Listen = "unix://relative" }, func(c *Config) { c.AllowCommands = []string{"*"} }} {
		cfg := DefaultConfig()
		edit(&cfg)
		if cfg.Validate() == nil {
			t.Fatal(cfg)
		}
	}
}

func shortSocketDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "dws-u-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	return dir
}

func TestRequestHeadersAndEnvironmentAreScoped(t *testing.T) {
	cfg := DefaultConfig()
	backend := testBackend()
	backend.Execute = func(ctx context.Context, r Request) Response {
		a := r.Context.Auth
		if a.Type != "app" || a.AccessToken != "secret-token" || a.ClientID != "fixture-id" || a.ClientSecret != "secret-key" || a.CorpID != "corp" || a.UserID != "user" || a.LoginRegion != "intl" || a.AllowLocalFallback {
			t.Error("auth context mismatch")
		}
		tr := r.Context.Trace
		if tr.AgentName != "agent" || tr.TraceID != "trace" || tr.SessionID != "session" || tr.MessageID != "message" || tr.AgentHost != "host" || tr.AgentProduct != "product" {
			t.Error("trace context mismatch")
		}
		if len(r.Env) != 0 {
			t.Errorf("hard-denied environment reached backend: %v", r.Env)
		}
		return Response{Stdout: "secret-token secret-key"}
	}
	svc, err := New(cfg, backend, nil)
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(svc)
	defer ts.Close()
	req, _ := http.NewRequest("POST", ts.URL+"/v1/exec", strings.NewReader(`{"argv":["read"],"env":{"HOME":"/escape","HTTPS_PROXY":"http://evil","DWS_TOKEN":"other"}}`))
	for key, value := range map[string]string{"Authorization": "Bearer secret-token", "X-Dws-Auth-Type": "app", "X-Dws-Client-Id": "fixture-id", "X-Dws-Client-Secret": "secret-key", "X-Dws-Corp-Id": "corp", "X-Dws-User-Id": "user", "X-Dws-Login-Region": "intl", "X-Dingtalk-Agent": "agent", "X-Dingtalk-Trace-Id": "trace", "X-Dingtalk-Session-Id": "session", "X-Dingtalk-Message-Id": "message", "X-Dws-Agent-Host": "host", "X-Dws-Agent-Product": "product"} {
		req.Header.Set(key, value)
	}
	resp, err := ts.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 || strings.Contains(string(data), "secret-token") || strings.Contains(string(data), "secret-key") {
		t.Fatal(resp.StatusCode, string(data))
	}
}

func TestShutdownBudgetDoesNotWaitForUncooperativeBackend(t *testing.T) {
	cfg := DefaultConfig()
	cfg.ShutdownTimeout = 20 * time.Millisecond
	entered, release := make(chan struct{}), make(chan struct{})
	backend := testBackend()
	backend.Execute = func(context.Context, Request) Response { close(entered); <-release; return Response{} }
	svc, err := New(cfg, backend, nil)
	if err != nil {
		t.Fatal(err)
	}
	listener, _, err := Listen("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- svc.Run(ctx, listener) }()
	requested := make(chan struct{})
	go func() {
		defer close(requested)
		r, err := http.Post("http://"+listener.Addr().String()+"/v1/exec", "application/json", strings.NewReader(`{"argv":["read"]}`))
		if err == nil {
			r.Body.Close()
		}
	}()
	<-entered
	start := time.Now()
	cancel()
	err = <-done
	close(release)
	svc.active.Wait()
	<-requested
	if err != ErrShutdownTimeout || time.Since(start) > 500*time.Millisecond {
		t.Fatal(err, time.Since(start))
	}
}

func TestServerDeniesHostLifecycleCommands(t *testing.T) {
	s, err := New(DefaultConfig(), testBackend(), nil)
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(s)
	defer ts.Close()
	for _, path := range []string{"ec memory link", "dev runner connect", "dev runner detect", "event listen", "chat crypto decrypt"} {
		body, err := json.Marshal(Request{Argv: strings.Fields(path)})
		if err != nil {
			t.Fatal(err)
		}
		status, result := post(t, ts.Client(), ts.URL+"/v1/exec", string(body))
		if status != http.StatusForbidden || result.ErrorType != "FORBIDDEN_IN_SERVER_MODE" {
			t.Errorf("%s: %d %s", path, status, result.ErrorType)
		}
	}
}
