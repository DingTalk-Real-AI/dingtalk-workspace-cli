package server_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/app"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/execctx"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/server"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/pkg/edition"
)

func request(client *http.Client, url string, argv []string, token, trace, cwd string, timeout int64) (int, server.Response, error) {
	data, _ := json.Marshal(map[string]any{"argv": argv, "cwd": cwd, "timeout_ms": timeout, "env": map[string]string{"HOME": "/poison", "DWS_CONFIG_DIR": "/poison", "HTTPS_PROXY": "http://127.0.0.1:1"}})
	req, _ := http.NewRequest("POST", url+"/v1/exec", bytes.NewReader(data))
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	req.Header.Set("X-Dingtalk-Trace-Id", trace)
	req.Header.Set("X-Dws-Corp-Id", "corp-"+trace)
	resp, err := client.Do(req)
	if err != nil {
		return 0, server.Response{}, err
	}
	defer resp.Body.Close()
	var result server.Response
	err = json.NewDecoder(resp.Body).Decode(&result)
	return resp.StatusCode, result, err
}
func todoArgs(title string) []string {
	return []string{"todo", "task", "create", "--title", title, "--executors", "fixture-user", "-f", "json"}
}

func TestSuite2ThousandConcurrentIsolatedRequests(t *testing.T) {
	var mismatches, upstream atomic.Int64
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstream.Add(1)
		trace := r.Header.Get("X-Dingtalk-Trace-Id")
		token := r.Header.Get("X-User-Access-Token")
		if token != "token-"+trace && token != "expired-"+trace && token != "error-"+trace {
			mismatches.Add(1)
		}
		if r.Header.Get("Authorization") != "Bearer "+token {
			mismatches.Add(1)
		}
		if strings.HasPrefix(token, "expired-") {
			http.Error(w, "expired", 401)
			return
		}
		if strings.HasPrefix(token, "error-") {
			http.Error(w, "controlled upstream failure", 500)
			return
		}
		value, _ := json.Marshal(map[string]any{"tenant": trace})
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": 3, "result": map[string]any{"content": []any{map[string]any{"type": "text", "text": string(value)}}}})
	}))
	defer mock.Close()
	t.Setenv("DINGTALK_TODO_MCP_URL", mock.URL)
	t.Setenv("DWS_ALLOW_HTTP_ENDPOINTS", "1")
	rt := app.NewServerRuntime()
	backend, err := app.NewServerBackend(rt, 16<<20)
	if err != nil {
		t.Fatal(err)
	}
	actual := backend.Execute
	backend.Execute = func(ctx context.Context, r server.Request) server.Response {
		if strings.HasPrefix(r.Context.Auth.AccessToken, "panic-") {
			panic("controlled tenant panic")
		}
		if strings.HasPrefix(r.Context.Auth.AccessToken, "timeout-") {
			<-ctx.Done()
			return server.Response{Stderr: "collected timeout"}
		}
		return actual(ctx, r)
	}
	root := t.TempDir()
	for i := 0; i < 100; i++ {
		if err := os.Mkdir(filepath.Join(root, fmt.Sprintf("tenant-%03d", i)), 0700); err != nil {
			t.Fatal(err)
		}
	}
	cfg := server.DefaultConfig()
	cfg.MaxConcurrency = 128
	cfg.DefaultTimeout = time.Minute
	cfg.MaxTimeout = time.Minute
	cfg.FSMode = execctx.FSModeJailed
	cfg.FSRoot = root
	svc, err := server.New(cfg, backend, nil)
	if err != nil {
		t.Fatal(err)
	}
	baseline := runtime.NumGoroutine()
	ts := httptest.NewServer(svc)
	client := &http.Client{Transport: &http.Transport{MaxIdleConns: 128, MaxIdleConnsPerHost: 128}, Timeout: 2 * time.Minute}
	var success, normal, completed atomic.Int64
	for round := 0; round < 10; round++ {
		var wg sync.WaitGroup
		start := make(chan struct{})
		for i := 0; i < 100; i++ {
			wg.Add(1)
			go func(i, round int) {
				defer wg.Done()
				<-start
				tenant := fmt.Sprintf("T%03dR%02d-end", i, round)
				token := "token-" + tenant
				args := todoArgs(tenant)
				want, statusWant := 0, 200
				var timeout int64
				switch i % 10 {
				case 1:
					args = append(args, "--fields", "tenant", "--jq", ".tenant")
				case 2:
					args = append(args, "--format", "raw")
				case 3:
					args = append(args, "--dry-run")
				case 4:
					args = append(args, "--unknown-flag")
					want = 3
				case 5:
					token = "timeout-" + tenant
					timeout = 2
					want = 124
					statusWant = 504
				case 6:
					token = "panic-" + tenant
					want = 5
				case 7:
					token = "error-" + tenant
					want = 1
				case 8:
					token = "expired-" + tenant
					want = 2
				case 9:
					args = append(args, "--output", fmt.Sprintf("round-%02d.json", round))
				}
				status, result, err := request(client, ts.URL, args, token, tenant, fmt.Sprintf("tenant-%03d", i), timeout)
				completed.Add(1)
				if err != nil || status != statusWant || result.ExitCode != want {
					t.Errorf("tenant=%s status=%d/%d exit=%d/%d err=%v stderr=%q", tenant, status, statusWant, result.ExitCode, want, err, result.Stderr)
					return
				}
				if want == 0 {
					normal.Add(1)
					success.Add(1)
				}
				out := result.Stdout + result.Stderr
				if i%10 == 9 {
					data, err := os.ReadFile(filepath.Join(root, fmt.Sprintf("tenant-%03d", i), fmt.Sprintf("round-%02d.json", round)))
					if err != nil {
						t.Error(err)
					}
					out += string(data)
				}
				if want == 0 && !strings.Contains(out, tenant) {
					t.Errorf("own output missing %s", tenant)
				}
				for j := 0; j < 100; j++ {
					if j != i && strings.Contains(out, fmt.Sprintf("T%03dR", j)) {
						t.Errorf("tenant output crossed: %s -> %d", tenant, j)
					}
				}
				if strings.Contains(out, token) {
					t.Errorf("credential echoed for %s", tenant)
				}
			}(i, round)
		}
		close(start)
		wg.Wait()
	}
	client.CloseIdleConnections()
	ts.Close()
	if err := rt.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for runtime.NumGoroutine() > baseline+5 && time.Now().Before(deadline) {
		runtime.GC()
		time.Sleep(20 * time.Millisecond)
	}
	delta := runtime.NumGoroutine() - baseline
	if completed.Load() != 1000 || normal.Load() != 500 || success.Load() != 500 || mismatches.Load() != 0 || delta > 5 {
		t.Fatalf("completed=%d normal=%d success=%d mismatches=%d goroutine_delta=%d", completed.Load(), normal.Load(), success.Load(), mismatches.Load(), delta)
	}
	t.Logf("Suite 2: requests=%d normal_success=%d/%d credential_trace_mismatches=%d goroutine_delta=%d upstream=%d", completed.Load(), success.Load(), normal.Load(), mismatches.Load(), delta, upstream.Load())
}

func TestSuite3HTTPAndUDSSecurity(t *testing.T) {
	for _, uds := range []bool{false, true} {
		t.Run(fmt.Sprintf("uds=%t", uds), func(t *testing.T) {
			if uds && runtime.GOOS == "windows" {
				t.Skip("Windows TCP only")
			}
			home := t.TempDir()
			if err := os.Mkdir(filepath.Join(home, ".dws"), 0700); err != nil {
				t.Fatal(err)
			}
			sentinel := filepath.Join(home, ".dws", "profiles.json")
			original := []byte(`{"version":1,"currentProfile":"sentinel","profiles":[{"name":"sentinel","corpId":"host-corp","userId":"host-user"}]}`)
			os.WriteFile(sentinel, original, 0600)
			t.Setenv("HOME", home)
			t.Setenv("DWS_CONFIG_DIR", filepath.Join(home, ".dws"))
			t.Setenv("DWS_TOKEN", "host-secret")
			var writes atomic.Int64
			mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				writes.Add(1)
				io.WriteString(w, `{"jsonrpc":"2.0","id":3,"result":{"content":[{"type":"text","text":"{}"}]}}`)
			}))
			defer mock.Close()
			t.Setenv("DINGTALK_TODO_MCP_URL", mock.URL)
			t.Setenv("DWS_ALLOW_HTTP_ENDPOINTS", "1")
			rt := app.NewServerRuntime()
			defer rt.Close(context.Background())
			backend, err := app.NewServerBackend(rt, 128)
			if err != nil {
				t.Fatal(err)
			}
			var entered atomic.Int64
			blockEntered, blockRelease := make(chan struct{}), make(chan struct{})
			execute := backend.Execute
			backend.Execute = func(ctx context.Context, r server.Request) server.Response {
				entered.Add(1)
				if r.Context.Auth.AccessToken == "block-fixture" {
					close(blockEntered)
					<-blockRelease
					return server.Response{}
				}
				return execute(ctx, r)
			}
			cfg := server.DefaultConfig()
			cfg.MaxOutputBytes = 128
			cfg.MaxConcurrency = 1
			var logs safeBuffer
			svc, err := server.New(cfg, backend, slog.New(slog.NewJSONHandler(&logs, nil)))
			if err != nil {
				t.Fatal(err)
			}
			address := "127.0.0.1:0"
			if uds {
				address = "unix://" + filepath.Join(shortSocketDir(t), "server.sock")
			}
			listener, cleanup, err := server.Listen(address)
			if err != nil {
				t.Fatal(err)
			}
			defer cleanup()
			ctx, cancel := context.WithCancel(context.Background())
			done := make(chan error, 1)
			go func() { done <- svc.Run(ctx, listener) }()
			url := "http://" + listener.Addr().String()
			transport := &http.Transport{}
			if uds {
				url = "http://uds"
				transport.DialContext = func(ctx context.Context, _, _ string) (net.Conn, error) {
					return (&net.Dialer{}).DialContext(ctx, "unix", strings.TrimPrefix(address, "unix://"))
				}
			}
			client := &http.Client{Transport: transport, Timeout: time.Minute}
			defer func() {
				client.CloseIdleConnections()
				cancel()
				if err := <-done; err != nil {
					t.Error(err)
				}
			}()
			for _, args := range [][]string{todoArgs("no-auth"), {"api", "GET", "/v1.0/test"}} {
				status, r, err := request(client, url, args, "", "fixture", "", 0)
				if err != nil || status != 200 || r.ExitCode != 2 {
					t.Fatal(status, r, err)
				}
			}
			if writes.Load() != 0 {
				t.Fatal("credential fallback sent upstream")
			}
			after, _ := os.ReadFile(sentinel)
			if !bytes.Equal(original, after) {
				t.Fatal("sentinel changed")
			}
			before := entered.Load()
			for _, args := range [][]string{{"chat", "crypto", "decrypt"}, {"auth", "login"}, {"auth", "logout"}, {"auth", "import"}, {"auth", "reset"}, {"auth", "migrate-keychain"}, {"auth", "exchange"}, {"config", "network"}, {"cache", "clear"}, {"completion", "bash"}, {"-f", "json", "auth", "export"}, {"--format=json", "profile", "list"}, {"upgrade"}, {"plugin", "install"}, {"skill", "setup"}, {"event", "listen"}, {"dev", "connect"}, {"serve"}, {"todo", "task", "create", "--token=secret_xyz"}, {"--clientSecret", "sec_123", "todo"}} {
				status, _, err := request(client, url, args, "secret_abc", "fixture", "", 0)
				if err != nil || status != 403 {
					t.Fatal(args, status, err)
				}
			}
			if entered.Load() != before {
				t.Fatal("SEC-05 forbidden command entered execution")
			}
			var elapsed time.Duration
			var status int
			var r server.Response
			for _, command := range [][]string{{"todo", "task", "delete", "--task-id", "fixture"}, {"todo", "+create", "--title", "fixture", "--executors", "fixture-user"}} {
				start := time.Now()
				var err error
				status, r, err = request(client, url, command, "fixture-token", "fixture", "", 0)
				elapsed = time.Since(start)
				if err != nil || status != 200 || r.ExitCode == 0 || elapsed >= 100*time.Millisecond || writes.Load() != 0 {
					t.Fatal("SEC-06", status, r, elapsed, writes.Load(), err)
				}
			}

			status, r, err = request(client, url, []string{"--help"}, "", "fixture", "", 0)
			if err != nil || status != 200 || !r.StdoutTruncated || len(r.Stdout) > 128 {
				t.Fatal("SEC-07 output", status, r, err)
			}
			status, r, err = request(client, url, append(todoArgs("disabled"), "--output", "forbidden"), "fixture-token", "fixture", "", 0)
			if err != nil || status != 200 || r.ExitCode != 3 {
				t.Fatal("SEC-04", status, r, err)
			}

			var proxyConnections atomic.Int64
			honeypot := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { proxyConnections.Add(1); w.WriteHeader(502) }))
			defer honeypot.Close()
			beforeEnv := os.Environ()
			poison := map[string]string{}
			for _, key := range []string{"DWS_PROXY", "HTTPS_PROXY", "DWS_CA_BUNDLE", "DWS_TRUSTED_DOMAINS", "DWS_CONFIG_DIR", "HOME"} {
				poison[key] = honeypot.URL
			}
			body, _ := json.Marshal(map[string]any{"argv": todoArgs("env"), "env": poison})
			poisonReq, _ := http.NewRequest("POST", url+"/v1/exec", bytes.NewReader(body))
			poisonReq.Header.Set("Authorization", "Bearer fixture-token")
			poisonResp, err := client.Do(poisonReq)
			if err != nil {
				t.Fatal(err)
			}
			var poisonResult server.Response
			err = json.NewDecoder(poisonResp.Body).Decode(&poisonResult)
			poisonResp.Body.Close()
			if err != nil || poisonResp.StatusCode != 200 || poisonResult.ExitCode != 0 || proxyConnections.Load() != 0 || !reflect.DeepEqual(beforeEnv, os.Environ()) {
				t.Fatal("SEC-02", poisonResult, proxyConnections.Load(), err)
			}

			blockDone := make(chan error, 1)
			go func() {
				status, _, err := request(client, url, []string{"--help"}, "block-fixture", "fixture", "", 0)
				if err == nil && status != 200 {
					err = fmt.Errorf("blocked request status %d", status)
				}
				blockDone <- err
			}()
			<-blockEntered
			status, _, err = request(client, url, []string{"--help"}, "fixture-token", "fixture", "", 0)
			close(blockRelease)
			if blockErr := <-blockDone; blockErr != nil {
				t.Fatal(blockErr)
			}
			if err != nil || status != 429 {
				t.Fatal("SEC-07 concurrency", status, err)
			}
			largeReq, _ := http.NewRequest("POST", url+"/v1/exec", strings.NewReader(strings.Repeat("x", int(cfg.MaxRequestBytes)+1)))
			largeResp, err := client.Do(largeReq)
			if err != nil {
				t.Fatal(err)
			}
			io.Copy(io.Discard, largeResp.Body)
			largeResp.Body.Close()
			if largeResp.StatusCode != 413 {
				t.Fatal("SEC-07 request limit", largeResp.StatusCode)
			}
			for _, secret := range []string{"secret_xyz", "sec_123", "secret_abc", "host-secret"} {
				if strings.Contains(logs.String(), secret) {
					t.Fatal("SEC-03 log leak")
				}
			}
			t.Logf("Suite 3 uds=%t: SEC-01 upstream=0, SEC-03 plaintext=0, SEC-04 disabled denied, SEC-05 engine=0, SEC-06=%v writes=0, SEC-07 truncated", uds, elapsed)
		})
	}
}

type safeBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (b *safeBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.Write(p)
}
func (b *safeBuffer) String() string { b.mu.Lock(); defer b.mu.Unlock(); return b.b.String() }

func shortSocketDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "dws-u-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	return dir
}

func TestSuite3FilesystemModesOverBothListeners(t *testing.T) {
	for _, uds := range []bool{false, true} {
		for _, mode := range []execctx.FSMode{execctx.FSModeJailed, execctx.FSModeDisabled, execctx.FSModeEphemeral} {
			t.Run(fmt.Sprintf("uds=%v/%s", uds, mode), func(t *testing.T) {
				if uds && runtime.GOOS == "windows" {
					t.Skip("Windows TCP only")
				}
				root := t.TempDir()
				outside := t.TempDir()
				if err := os.Symlink(outside, filepath.Join(root, "escape")); err != nil {
					if runtime.GOOS == "windows" {
						t.Skip("symlink privilege unavailable")
					}
					t.Fatal(err)
				}
				observed := make(chan string, 10)
				rt := app.NewServerRuntime()
				defer rt.Close(context.Background())
				backend, err := app.NewServerBackend(rt, 1024)
				if err != nil {
					t.Fatal(err)
				}
				// Capture the actual ephemeral root at the in-process caller boundary.
				backend.Execute = func(ctx context.Context, r server.Request) server.Response {
					return app.ExecuteRequest(ctx, app.ExecRequest{Runtime: rt, ExecCtx: r.Context, Argv: r.Argv, Caller: fsObserver{path: observed}})
				}
				cfg := server.DefaultConfig()
				cfg.FSMode = mode
				if mode == execctx.FSModeJailed {
					cfg.FSRoot = root
				}
				svc, err := server.New(cfg, backend, nil)
				if err != nil {
					t.Fatal(err)
				}
				address := "127.0.0.1:0"
				if uds {
					address = "unix://" + filepath.Join(shortSocketDir(t), "fs.sock")
				}
				listener, cleanup, err := server.Listen(address)
				if err != nil {
					t.Fatal(err)
				}
				defer cleanup()
				ctx, cancel := context.WithCancel(context.Background())
				done := make(chan error, 1)
				go func() { done <- svc.Run(ctx, listener) }()
				transport := &http.Transport{}
				url := "http://" + listener.Addr().String()
				if uds {
					url = "http://localhost"
					transport.DialContext = func(ctx context.Context, _, _ string) (net.Conn, error) {
						return (&net.Dialer{}).DialContext(ctx, "unix", strings.TrimPrefix(address, "unix://"))
					}
				}
				client := &http.Client{Transport: transport}
				defer func() {
					transport.CloseIdleConnections()
					cancel()
					if err := <-done; err != nil {
						t.Error(err)
					}
				}()
				paths := []string{"../escaped", filepath.Join(outside, "absolute"), "escape/symlink"}
				if mode == execctx.FSModeDisabled {
					paths = append(paths, "local")
				}
				if mode == execctx.FSModeEphemeral {
					paths = paths[:2]
				}
				for _, p := range paths {
					status, r, err := request(client, url, append(todoArgs("fs"), "--output", p), "fixture-token", "fs", "", 0)
					if err != nil || status != 200 || r.ExitCode != 3 {
						t.Fatalf("path %q: %d %+v %v", p, status, r, err)
					}
				}
				if mode != execctx.FSModeDisabled {
					cwd := ""
					if mode == execctx.FSModeEphemeral {
						cwd = "nested"
						status, r, err := request(client, url, todoArgs("fs"), "fixture-token", "fs", "../escape", 0)
						if err != nil || status != 200 || r.ExitCode != 3 {
							t.Fatal("ephemeral cwd escape", status, r, err)
						}
					}
					status, r, err := request(client, url, append(todoArgs("fs"), "--output", "allowed.json"), "fixture-token", "fs", cwd, 0)
					if err != nil || status != 200 || r.ExitCode != 0 {
						t.Fatal(status, r, err)
					}
					if mode == execctx.FSModeJailed {
						if _, err := os.Stat(filepath.Join(root, "allowed.json")); err != nil {
							t.Fatal(err)
						}
					}
					if mode == execctx.FSModeEphemeral {
						observedRoot := <-observed
						if observedRoot == "" {
							t.Fatal("ephemeral root not observed")
						}
						if _, err := os.Stat(observedRoot); !os.IsNotExist(err) {
							t.Fatalf("ephemeral root survived: %s %v", observedRoot, err)
						}
					}
				}
			})
		}
	}
}

type fsObserver struct{ path chan string }

func (f fsObserver) CallTool(ctx context.Context, _, _ string, _ map[string]any) (*edition.ToolResult, error) {
	ec, _ := execctx.From(ctx)
	f.path <- ec.FS.AllowedRoot
	return &edition.ToolResult{Content: []edition.ContentBlock{{Type: "text", Text: `{"ok":true}`}}}, nil
}
func (fsObserver) Format() string { return "json" }
func (fsObserver) Fields() string { return "" }
func (fsObserver) JQ() string     { return "" }
func (fsObserver) DryRun() bool   { return false }
