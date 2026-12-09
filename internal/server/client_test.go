package server

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestClientProtocolsCredentialsAndStreams(t *testing.T) {
	for _, scheme := range []string{"http", "https", "unix"} {
		t.Run(scheme, func(t *testing.T) {
			handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var req Request
				if e := json.NewDecoder(r.Body).Decode(&req); e != nil {
					t.Error(e)
				}
				if r.URL.Path != "/v1/exec" || r.Method != "POST" || r.Header.Get("Authorization") != "Bearer explicit" || r.Header.Get("X-Dws-Auth-Type") != "user" || r.Header.Get("X-Dws-Corp-Id") != "corp" {
					t.Error("headers/path", r.URL.Path, r.Header)
				}
				if !reflect.DeepEqual(req.Argv, []string{"contact", "user", "--help"}) || req.Stdin != "pipe" || req.CWD != "/fixture" || req.TimeoutMS != 1500 {
					t.Errorf("payload %+v", req)
				}
				_ = json.NewEncoder(w).Encode(Response{Stdout: "out", Stderr: "err", ExitCode: 2})
			})
			var endpoint string
			var client *http.Client
			switch scheme {
			case "http":
				s := httptest.NewServer(handler)
				defer s.Close()
				endpoint = s.URL
			case "https":
				s := httptest.NewTLSServer(handler)
				defer s.Close()
				endpoint = s.URL
				client = s.Client()
			case "unix":
				path := filepath.Join(t.TempDir(), "client.sock")
				ln, e := net.Listen("unix", path)
				if e != nil {
					t.Skip(e)
				}
				srv := &http.Server{Handler: handler}
				defer srv.Close()
				go srv.Serve(ln)
				endpoint = "unix://" + path
			}
			var out, err bytes.Buffer
			code := RunClient(context.Background(), ClientOptions{URL: endpoint, Args: []string{"contact", "user", "--token=explicit", "--help", "--timeout", "1.5"}, CWD: "/fixture", Env: func(k string) string {
				if k == "DWS_TOKEN" {
					return "env-token"
				}
				if k == "DWS_CORP_ID" {
					return "corp"
				}
				return ""
			}, ReadStdin: true, Stdin: strings.NewReader("pipe"), Stdout: &out, Stderr: &err, HTTPClient: client})
			if code != 2 || out.String() != "out" || err.String() != "err" {
				t.Fatalf("code=%d out=%s err=%s", code, &out, &err)
			}
		})
	}
}
func TestClientEnvAppAndFailClosed(t *testing.T) {
	for _, args := range [][]string{{"contact", "user"}, {"contact", "user", "--client-id=cli-id", "--client-secret", "cli-secret"}} {
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			want := "env"
			if len(args) > 2 {
				want = "cli"
			}
			if r.Header.Get("X-Dws-Client-Id") != want+"-id" || r.Header.Get("X-Dws-Client-Secret") != want+"-secret" || r.Header.Get("X-Dws-Auth-Type") != "app" {
				t.Error("app headers")
			}
			var req Request
			_ = json.NewDecoder(r.Body).Decode(&req)
			if len(req.Argv) != 2 {
				t.Error(req.Argv)
			}
			_ = json.NewEncoder(w).Encode(Response{})
		}))
		env := func(k string) string {
			switch k {
			case "DWS_CLIENT_ID":
				return "env-id"
			case "DWS_CLIENT_SECRET":
				return "env-secret"
			case "DWS_TOKEN":
				if len(args) > 2 {
					return "ignored-token"
				}
			}
			return ""
		}
		if c := RunClient(context.Background(), ClientOptions{URL: s.URL, Args: args, Env: env}); c != 0 {
			t.Fatal(c)
		}
		s.Close()
	}
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" || r.Header.Get("X-Dws-Client-Secret") != "" {
			t.Error("local fallback")
		}
		_ = json.NewEncoder(w).Encode(Response{ExitCode: 2, Stderr: "AUTH_NOT_CONFIGURED"})
	}))
	defer s.Close()
	if c := RunClient(context.Background(), ClientOptions{URL: s.URL, Args: []string{"todo"}}); c != 2 {
		t.Fatal(c)
	}
}
func TestClientErrorsLimitsAndRedirect(t *testing.T) {
	for _, status := range []int{400, 403, 413, 429, 503, 504, 302} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Location", "http://invalid.example")
				w.WriteHeader(status)
				_ = json.NewEncoder(w).Encode(Response{ExitCode: 3, Stderr: "private-secret"})
			}))
			defer s.Close()
			var err bytes.Buffer
			c := RunClient(context.Background(), ClientOptions{URL: s.URL, Args: []string{"todo", "--token", "private-secret"}, Stderr: &err})
			want := 3
			if status == 429 || status == 503 {
				want = 5
			}
			if status == 504 {
				want = 4
			}
			if c != want || strings.Contains(err.String(), "private-secret") {
				t.Fatalf("%d %s", c, &err)
			}
		})
	}
	for _, args := range [][]string{{"--token"}, {"--timeout=-1"}, {"--timeout=NaN"}, {"--", "--token=secret"}} {
		if c := RunClient(context.Background(), ClientOptions{URL: "http://127.0.0.1:1", Args: args}); c != 3 {
			t.Fatalf("%v: %d", args, c)
		}
	}
	if c := RunClient(context.Background(), ClientOptions{URL: "unix:///nonexistent/dws.sock", Args: []string{"todo"}}); c != 5 {
		t.Fatal(c)
	}
	if c := RunClient(context.Background(), ClientOptions{URL: "http://127.0.0.1:1", ReadStdin: true, Stdin: strings.NewReader(strings.Repeat("x", clientRequestLimit+1))}); c != 3 {
		t.Fatal(c)
	}
	for _, url := range []string{"file:///tmp/a", "unix://relative/x", "http://user:secret@host", "https://host/?token=secret"} {
		if c := RunClient(context.Background(), ClientOptions{URL: url}); c != 3 {
			t.Fatal(url, c)
		}
	}
}
func TestClientServeBypass(t *testing.T) {
	for _, args := range [][]string{{"serve"}, {"--format", "json", "serve"}, {"--token", "secret", "serve"}} {
		if !IsServeInvocation(args) {
			t.Fatal(args)
		}
	}
	for _, args := range [][]string{{"contact", "serve"}, {"--token", "serve", "contact"}, {"contact", "--help"}} {
		if IsServeInvocation(args) {
			t.Fatal(args)
		}
	}
}

func TestClientEnvironmentTokenAndProtocolFailure(t *testing.T) {
	for _, key := range []string{"DWS_TOKEN", "DWS_ACCESS_TOKEN"} {
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") != "Bearer env-only" {
				t.Error("token missing")
			}
			_ = json.NewEncoder(w).Encode(Response{Stdout: "ok", StdoutTruncated: true})
		}))
		var out, err bytes.Buffer
		code := RunClient(context.Background(), ClientOptions{URL: s.URL, Args: []string{"todo"}, Env: func(k string) string {
			if k == key {
				return "env-only"
			}
			return ""
		}, Stdout: &out, Stderr: &err})
		s.Close()
		if code != 0 || out.String() != "ok" || !strings.Contains(err.String(), "truncated") {
			t.Fatalf("%d %s %s", code, &out, &err)
		}
	}
	for _, tc := range []struct {
		status int
		body   string
		want   int
	}{{200, "{}", 5}, {200, `{"exit_code":300}`, 5}, {504, "<html>secret</html>", 4}, {503, "bad gateway", 5}, {500, `{"exit_code":3}`, 5}, {403, "denied", 3}} {
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(tc.status); fmt.Fprint(w, tc.body) }))
		var err bytes.Buffer
		code := RunClient(context.Background(), ClientOptions{URL: s.URL, Args: []string{"todo"}, Stderr: &err})
		s.Close()
		if code != tc.want || strings.Contains(err.String(), "secret") {
			t.Fatalf("%+v code=%d %s", tc, code, &err)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if c := RunClient(ctx, ClientOptions{URL: "http://127.0.0.1:1", Args: []string{"todo"}}); c == 0 {
		t.Fatal("cancelled request succeeded")
	}
}
