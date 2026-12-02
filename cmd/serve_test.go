// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/testseam"
)

func TestMaybeServeOnlyMatchesServe(t *testing.T) {
	cases := []struct {
		name string
		args []string
		want bool
	}{
		{name: "empty", args: nil, want: false},
		{name: "other command", args: []string{"chat", "message", "list"}, want: false},
		{name: "serve prefix only", args: []string{"serve-mode"}, want: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			handled, _ := maybeServe(tc.args)
			if handled != tc.want {
				t.Fatalf("maybeServe(%v) handled = %v, want %v", tc.args, handled, tc.want)
			}
		})
	}
}

func TestServeAddr(t *testing.T) {
	cases := []struct {
		name string
		args []string
		want string
		ok   bool
	}{
		{name: "default", args: nil, want: "127.0.0.1:7799", ok: true},
		{name: "custom loopback", args: []string{"--addr", "127.0.0.1:9000"}, want: "127.0.0.1:9000", ok: true},
		{name: "localhost", args: []string{"--addr", "localhost:9000"}, want: "localhost:9000", ok: true},
		{name: "wildcard rejected", args: []string{"--addr", "0.0.0.0:9000"}, ok: false},
		{name: "lan address rejected", args: []string{"--addr", "192.168.1.10:9000"}, ok: false},
		{name: "missing port rejected", args: []string{"--addr", "127.0.0.1"}, ok: false},
		{name: "unknown flag rejected", args: []string{"--nope"}, ok: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			addr, ok := serveAddr(tc.args)
			if ok != tc.ok {
				t.Fatalf("serveAddr(%v) ok = %v, want %v", tc.args, ok, tc.ok)
			}
			if ok && addr != tc.want {
				t.Fatalf("serveAddr(%v) = %q, want %q", tc.args, addr, tc.want)
			}
		})
	}
}

func TestServeInvokeExecutesArgs(t *testing.T) {
	var received []string
	mux := newServeMux(func(args []string) serveResponse {
		received = args
		return serveResponse{OK: true, ExitCode: 0, Stdout: "ok\n"}
	})

	body := `{"args":["chat","message","list","--limit","5"]}`
	response := serveRequestTo(t, mux, "/invoke", body)

	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusOK)
	}
	if strings.Join(received, " ") != "chat message list --limit 5" {
		t.Fatalf("executor received %v", received)
	}
	var payload serveResponse
	decodeServe(t, response, &payload)
	if !payload.OK || payload.Stdout != "ok\n" {
		t.Fatalf("payload = %+v", payload)
	}
}

func TestServeInvokeRejects(t *testing.T) {
	cases := []struct {
		name   string
		method string
		body   string
		want   int
	}{
		{name: "wrong method", method: http.MethodGet, body: "", want: http.StatusMethodNotAllowed},
		{name: "bad json", method: http.MethodPost, body: `{"args":`, want: http.StatusBadRequest},
		{name: "empty args", method: http.MethodPost, body: `{"args":[]}`, want: http.StatusBadRequest},
		{name: "nested serve", method: http.MethodPost, body: `{"args":["serve"]}`, want: http.StatusBadRequest},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mux := newServeMux(func(args []string) serveResponse {
				t.Fatalf("executor must not run, got %v", args)
				return serveResponse{}
			})
			request := httptest.NewRequest(tc.method, "/invoke", strings.NewReader(tc.body))
			response := httptest.NewRecorder()
			mux.ServeHTTP(response, request)
			if response.Code != tc.want {
				t.Fatalf("status = %d, want %d", response.Code, tc.want)
			}
		})
	}
}

func TestServeSendBuildsArgv(t *testing.T) {
	noAITag := false
	cases := []struct {
		name string
		body serveRequest
		want string
	}{
		{
			name: "required fields only",
			body: serveRequest{ConversationID: "cid-1", Text: "hello"},
			want: "chat message send --conversation-id cid-1 --content hello -f json --yes",
		},
		{
			name: "optional fields",
			body: serveRequest{
				ConversationID: "cid-1",
				Text:           "hello",
				Title:          "topic",
				IdempotencyKey: "k-1",
				AtOpenIDs:      "id-1,id-2",
			},
			want: "chat message send --conversation-id cid-1 --content hello -f json --yes --title topic --idempotency-key k-1 --at-open-dingtalk-ids id-1,id-2",
		},
		{
			name: "ai tag disabled",
			body: serveRequest{ConversationID: "cid-1", Text: "hello", AI: &noAITag},
			want: "chat message send --conversation-id cid-1 --content hello -f json --yes --ai-tag=false",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := strings.Join(buildSendArgs(tc.body), " "); got != tc.want {
				t.Fatalf("buildSendArgs() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestServeSendRequiresFields(t *testing.T) {
	cases := []struct {
		name string
		body string
	}{
		{name: "missing text", body: `{"conversationId":"cid-1"}`},
		{name: "missing conversation", body: `{"text":"hello"}`},
		{name: "blank text", body: `{"conversationId":"cid-1","text":"   "}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mux := newServeMux(func(args []string) serveResponse {
				t.Fatalf("executor must not run, got %v", args)
				return serveResponse{}
			})
			response := serveRequestTo(t, mux, "/send", tc.body)
			if response.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want %d", response.Code, http.StatusBadRequest)
			}
		})
	}
}

func TestServeHealthReportsProcess(t *testing.T) {
	mux := newServeMux(func(args []string) serveResponse { return serveResponse{} })
	request := httptest.NewRequest(http.MethodGet, "/health", nil)
	response := httptest.NewRecorder()
	mux.ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusOK)
	}
	var payload map[string]any
	decodeServe(t, response, &payload)
	if payload["ok"] != true {
		t.Fatalf("ok = %v, want true", payload["ok"])
	}
	if _, exists := payload["pid"]; !exists {
		t.Fatal("health payload has no pid")
	}
}

func TestExecuteArgsCapturesOutput(t *testing.T) {
	testseam.Swap(t, &appExecute, func() (int, string, string) {
		fmt.Fprint(os.Stdout, "captured\n")
		return 0, "path", ""
	})

	result := executeArgs([]string{"version"})
	if !result.OK || result.ExitCode != 0 {
		t.Fatalf("result = %+v", result)
	}
	if !strings.Contains(result.Stdout, "captured") {
		t.Fatalf("stdout = %q", result.Stdout)
	}
}

func TestExecuteArgsReportsFailure(t *testing.T) {
	testseam.Swap(t, &appExecute, func() (int, string, string) {
		fmt.Fprint(os.Stdout, "boom\n")
		return 3, "path", "sanitized"
	})

	result := executeArgs([]string{"sheet", "read"})
	if result.OK || result.ExitCode != 3 {
		t.Fatalf("result = %+v", result)
	}
	if result.Error != "sanitized" || !strings.Contains(result.Stderr, "boom") {
		t.Fatalf("result = %+v", result)
	}
}

func TestIsLoopbackAddr(t *testing.T) {
	cases := []struct {
		addr string
		want bool
	}{
		{addr: "127.0.0.1:7799", want: true},
		{addr: "localhost:7799", want: true},
		{addr: "[::1]:7799", want: true},
		{addr: "0.0.0.0:7799", want: false},
		{addr: "192.168.1.10:7799", want: false},
		{addr: "127.0.0.1", want: false},
		{addr: "not-an-address", want: false},
	}
	for _, tc := range cases {
		t.Run(tc.addr, func(t *testing.T) {
			if got := isLoopbackAddr(tc.addr); got != tc.want {
				t.Fatalf("isLoopbackAddr(%q) = %v, want %v", tc.addr, got, tc.want)
			}
		})
	}
}

func serveRequestTo(t *testing.T, handler http.Handler, path string, body string) *httptest.ResponseRecorder {
	t.Helper()
	request := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	return response
}

func decodeServe(t *testing.T, response *httptest.ResponseRecorder, target any) {
	t.Helper()
	if err := json.Unmarshal(response.Body.Bytes(), target); err != nil {
		t.Fatalf("decode response: %v", err)
	}
}

func TestServeRunRejectsInvalidAddress(t *testing.T) {
	testseam.Swap(t, &os.Args, []string{"dws", "serve", "--addr", "127.0.0.1"})
	if code := run(); code != 2 {
		t.Fatalf("run() = %d, want 2", code)
	}
}

func TestServeRunReportsListenFailure(t *testing.T) {
	t.Setenv("DWS_NO_UPDATE_CHECK", "")
	t.Setenv("DWS_AUDIT", "")
	_, code := maybeServe([]string{"serve", "--addr", "127.0.0.1:65536"})
	if code != 4 {
		t.Fatalf("exit code = %d, want 4", code)
	}
}

func TestServeSendEndpoint(t *testing.T) {
	want := []string{
		"chat", "message", "send", "--conversation-id", "test-conversation",
		"--content", "hello world", "-f", "json", "--yes", "--ai-tag=false",
	}
	mux := newServeMux(func(args []string) serveResponse {
		if !slices.Equal(args, want) {
			t.Fatalf("executor args = %q, want %q", args, want)
		}
		return serveResponse{OK: true, Stdout: "receipt"}
	})
	body := `{"conversationId":"test-conversation","text":"hello world","aiTag":false}`
	response := serveRequestTo(t, mux, "/send", body)
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", response.Code)
	}
	if got := response.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("Cache-Control = %q, want no-store", got)
	}
	var payload serveResponse
	decodeServe(t, response, &payload)
	if !payload.OK || payload.Stdout != "receipt" {
		t.Fatalf("payload = %+v", payload)
	}
}

func TestServeSendRejectsInvalidRequest(t *testing.T) {
	cases := []struct {
		name   string
		method string
		body   string
		want   int
	}{
		{name: "wrong method", method: http.MethodGet, want: http.StatusMethodNotAllowed},
		{name: "malformed body", method: http.MethodPost, body: `{"text":`, want: http.StatusBadRequest},
	}
	mux := newServeMux(func(args []string) serveResponse {
		t.Fatalf("executor must not run, got %v", args)
		return serveResponse{}
	})
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			request := httptest.NewRequest(tc.method, "/send", strings.NewReader(tc.body))
			response := httptest.NewRecorder()
			mux.ServeHTTP(response, request)
			if response.Code != tc.want {
				t.Fatalf("status = %d, want %d", response.Code, tc.want)
			}
		})
	}
}

func TestServeRunServesHealth(t *testing.T) {
	t.Setenv("DWS_NO_UPDATE_CHECK", "")
	t.Setenv("DWS_AUDIT", "")
	type runningServer struct {
		server *http.Server
		addr   string
	}
	started := make(chan runningServer, 1)
	testseam.Swap(t, &serveHTTP, func(server *http.Server, listener net.Listener) error {
		started <- runningServer{server: server, addr: listener.Addr().String()}
		return server.Serve(listener)
	})
	testseam.Swap(t, &os.Args, []string{"dws", "serve", "--addr", "127.0.0.1:0"})
	done := make(chan int, 1)
	go func() { done <- run() }()

	var running runningServer
	select {
	case running = <-started:
	case code := <-done:
		t.Fatalf("run() returned %d before serving", code)
	}
	defer func() {
		if err := running.server.Close(); err != nil {
			t.Errorf("close HTTP server: %v", err)
		}
		if code := <-done; code != 0 {
			t.Errorf("run() after HTTP server closes = %d, want 0", code)
		}
	}()

	client := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{DisableKeepAlives: true}}
	response, err := client.Get("http://" + running.addr + "/health")
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	var health struct {
		OK  bool `json:"ok"`
		PID int  `json:"pid"`
	}
	if err := json.NewDecoder(response.Body).Decode(&health); err != nil {
		t.Fatal(err)
	}
	if response.StatusCode != http.StatusOK || !health.OK || health.PID != os.Getpid() {
		t.Fatalf("status = %d, body = %+v", response.StatusCode, health)
	}
}

func TestServeRunReportsServerFailure(t *testing.T) {
	t.Setenv("DWS_NO_UPDATE_CHECK", "")
	t.Setenv("DWS_AUDIT", "")
	testseam.Swap(t, &serveHTTP, func(_ *http.Server, listener net.Listener) error {
		_ = listener.Close()
		return errors.New("HTTP server stopped unexpectedly")
	})
	if code := runServe([]string{"--addr", "127.0.0.1:0"}); code != 4 {
		t.Fatalf("runServe() = %d, want 4", code)
	}
}

func TestExecuteArgsReportsPipeFailure(t *testing.T) {
	previous := os.Args
	testseam.Swap(t, &servePipe, func() (*os.File, *os.File, error) {
		return nil, nil, errors.New("pipe unavailable")
	})
	result := executeArgs([]string{"version"})
	if result.OK || result.Error != "pipe unavailable" {
		t.Fatalf("result = %+v", result)
	}
	if !slices.Equal(os.Args, previous) {
		t.Fatalf("process argv = %q, want %q", os.Args, previous)
	}
}
