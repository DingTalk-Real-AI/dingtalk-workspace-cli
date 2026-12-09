package servermode_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestBinaryClientProxy(t *testing.T) {
	root, e := filepath.Abs("../..")
	if e != nil {
		t.Fatal(e)
	}
	build := exec.Command("make", "build")
	build.Dir = root
	if b, e := build.CombinedOutput(); e != nil {
		t.Fatalf("build %v %s", e, b)
	}
	binary := filepath.Join(root, "dws")
	home := t.TempDir()
	home, e = filepath.EvalSymlinks(home)
	if e != nil {
		t.Fatal(e)
	}
	var extraEnv []string
	run := func(endpoint string, args ...string) (int, string, string) {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		c := exec.CommandContext(ctx, binary, args...)
		c.Dir = home
		for _, v := range os.Environ() {
			if !strings.HasPrefix(v, "DWS_") && !strings.HasPrefix(v, "HOME=") && !strings.HasPrefix(v, "CODEX_HOME=") {
				c.Env = append(c.Env, v)
			}
		}
		c.Env = append(c.Env, "HOME="+home, "DWS_CONFIG_DIR="+home, "DO_NOT_TRACK=1", "DWS_NO_UPDATE_CHECK=1", "DWS_CONNECT_NO_INSTALL=1", "DWS_SERVER_URL="+endpoint)
		c.Env = append(c.Env, extraEnv...)
		c.Stdin = strings.NewReader("binary-pipe")
		var out, err bytes.Buffer
		c.Stdout = &out
		c.Stderr = &err
		e := c.Run()
		code := 0
		if e != nil {
			if x, ok := e.(*exec.ExitError); ok {
				code = x.ExitCode()
			} else {
				t.Fatal(e)
			}
		}
		return code, out.String(), err.String()
	}
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Argv       []string `json:"argv"`
			CWD, Stdin string
		}
		if e := json.NewDecoder(r.Body).Decode(&req); e != nil {
			t.Error(e)
		}
		if r.Header.Get("Authorization") != "Bearer binary-token" || req.Stdin != "binary-pipe" || req.CWD != home || strings.Contains(strings.Join(req.Argv, " "), "binary-token") {
			t.Errorf("proxy mapping cwd=%q want=%q stdin=%q argv=%v", req.CWD, home, req.Stdin, req.Argv)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"exit_code": 2, "stdout": "binary-out", "stderr": "binary-err"})
	})
	s := httptest.NewServer(handler)
	defer s.Close()
	for _, endpoint := range []string{s.URL, "unix://" + filepath.Join(home, "proxy.sock")} {
		var srv *http.Server
		if strings.HasPrefix(endpoint, "unix:") {
			ln, e := net.Listen("unix", strings.TrimPrefix(endpoint, "unix://"))
			if e != nil {
				t.Skip(e)
			}
			srv = &http.Server{Handler: handler}
			go srv.Serve(ln)
		}
		code, out, err := run(endpoint, "contact", "user", "--token=binary-token")
		if srv != nil {
			srv.Close()
		}
		if code != 2 || out != "binary-out" || err != "binary-err" {
			t.Fatalf("%s: %d %q %q", endpoint, code, out, err)
		}
		t.Logf("PASS binary proxy %s stdout/stderr/exit/cwd/stdin/token", strings.Split(endpoint, ":")[0])
	}

	for _, tc := range []struct {
		env               []string
		token, id, secret string
	}{
		{[]string{"DWS_TOKEN=env-token"}, "env-token", "", ""},
		{[]string{"DWS_ACCESS_TOKEN=access-token"}, "access-token", "", ""},
		{[]string{"DWS_CLIENT_ID=env-id", "DWS_CLIENT_SECRET=env-secret"}, "", "env-id", "env-secret"},
	} {
		backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			token := r.Header.Get("Authorization")
			if tc.token != "" {
				if token != "Bearer "+tc.token {
					t.Error("env token")
				}
			} else if token != "" {
				t.Error("unexpected token")
			}
			if r.Header.Get("X-Dws-Client-Id") != tc.id || r.Header.Get("X-Dws-Client-Secret") != tc.secret {
				t.Error("env App credentials")
			}
			var payload map[string]any
			_ = json.NewDecoder(r.Body).Decode(&payload)
			if len(payload["argv"].([]any)) != 2 {
				t.Error("credentials in argv")
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"exit_code": 0, "stdout": "env-ok"})
		}))
		extraEnv = tc.env
		code, out, err := run(backend.URL, "contact", "user")
		extraEnv = nil
		backend.Close()
		if code != 0 || out != "env-ok" {
			t.Fatalf("env mapping %d %q %q", code, out, err)
		}
		t.Log("PASS binary explicit environment credentials")
	}
	for _, endpoint := range []string{"", s.URL} {
		code, out, err := run(endpoint, "serve", "--help")
		if code != 0 || !strings.Contains(out, "listen") {
			t.Fatalf("serve bypass %d %q %q", code, out, err)
		}
		t.Log("PASS serve --help bypass")
	}
	code, out, err := run("", "contact", "user", "--help")
	if code != 0 || out == "" {
		t.Fatalf("local %d %s", code, err)
	}
	t.Log("PASS unset URL original help")
	code, _, err = run("http://127.0.0.1:1", "contact", "user", "--help")
	if code != 5 || !strings.Contains(err, "cannot connect") {
		t.Fatalf("connection %d %s", code, err)
	}
	t.Log("PASS unavailable exit5")
}
