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

// Serve mode keeps one process alive and routes commands into it over loopback
// HTTP.
//
// Every `dws` invocation pays process start-up (package init, schema
// registration, i18n) before the command runs: measured 1.5-1.7s against about
// 0.3s of real work. A client that runs one command per message therefore pays
// start-up per message, 2.5-3.5s end to end. Serve mode pays it once and reuses
// the same process, bringing a single call back under 0.5s.
//
// Boundary: loopback only, no authentication (single-user machine). Never expose
// the listener to a network.
//
// Endpoints:
//
//	GET  /health -> {"ok":true,"pid":N,"version":"..."}
//	POST /invoke -> {"args":["chat","message","list","--limit","5"]}
//	POST /send   -> {"conversationId":"...","text":"..."} with optional title,
//	                idempotencyKey, atOpenDingTalkIds and aiTag
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/app"
)

// maxServeBody bounds a request body; command arguments are the only payload.
const maxServeBody = 1 << 20

// serveRequest is the convenient /send payload. /invoke takes raw argv instead.
type serveRequest struct {
	ConversationID string `json:"conversationId"`
	Text           string `json:"text"`
	Title          string `json:"title"`
	AI             *bool  `json:"aiTag"`
	IdempotencyKey string `json:"idempotencyKey"`
	AtOpenIDs      string `json:"atOpenDingTalkIds"`
}

// serveResponse is returned by /invoke and /send. The command writes to a single
// pipe, so Stdout and Stderr hold the same capture; Error carries the classified
// message the app layer produced.
type serveResponse struct {
	OK       bool   `json:"ok"`
	ExitCode int    `json:"exitCode"`
	Stdout   string `json:"stdout,omitempty"`
	Stderr   string `json:"stderr,omitempty"`
	Error    string `json:"error,omitempty"`
	Millis   int64  `json:"millis"`
}

// maybeServe handles `dws serve` before the normal run path builds the command
// tree, so start-up is paid once instead of per request.
func maybeServe(args []string) (bool, int) {
	if len(args) == 0 || args[0] != "serve" {
		return false, 0
	}
	return true, runServe(args[1:])
}

var serveHTTP = (*http.Server).Serve
var servePipe = os.Pipe

func runServe(args []string) int {
	addr, ok := serveAddr(args)
	if !ok {
		fmt.Fprintf(os.Stderr, "[serve] invalid --addr (loopback host:port required)\n")
		return 2
	}

	// Most commands issue a network version check (1.5-2s each); a long-lived
	// process cannot pay it per message.
	_ = os.Setenv("DWS_NO_UPDATE_CHECK", "1")
	// The audit subsystem costs 2-3s per command in-process (JSONL open, flush,
	// rotation), turning a 0.4s send into 3.4s. Use the CLI path when audit
	// records are required.
	_ = os.Setenv("DWS_AUDIT", "0")

	listener, err := net.Listen("tcp", addr)
	if err != nil {
		fmt.Fprintf(os.Stderr, "[serve] listen %s: %v\n", addr, err)
		return 4
	}

	server := &http.Server{
		Handler:           newServeMux(executeArgs),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
	}

	fmt.Printf("[serve] listening on http://%s (pid %d)\n", listener.Addr().String(), os.Getpid())
	if err := serveHTTP(server, listener); err != nil && err != http.ErrServerClosed {
		fmt.Fprintf(os.Stderr, "[serve] exit: %v\n", err)
		return 4
	}
	return 0
}

// serveAddr parses `serve` flags and rejects anything that is not loopback.
func serveAddr(args []string) (string, bool) {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	addr := fs.String("addr", "127.0.0.1:7799", "listen address (loopback only)")
	if err := fs.Parse(args); err != nil {
		return "", false
	}
	if !isLoopbackAddr(*addr) {
		return "", false
	}
	return *addr, true
}

// newServeMux builds the HTTP surface around an executor so tests can inject a
// stub instead of running real commands.
func newServeMux(execute func([]string) serveResponse) http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "pid": os.Getpid(), "version": app.RawVersion()})
	})

	mux.HandleFunc("/invoke", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, serveResponse{Error: "POST only"})
			return
		}
		var body struct {
			Args []string `json:"args"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, maxServeBody)).Decode(&body); err != nil {
			writeJSON(w, http.StatusBadRequest, serveResponse{Error: "bad json: " + err.Error()})
			return
		}
		if len(body.Args) == 0 {
			writeJSON(w, http.StatusBadRequest, serveResponse{Error: "empty args"})
			return
		}
		// A nested serve would start a second listener from inside the first.
		if body.Args[0] == "serve" {
			writeJSON(w, http.StatusBadRequest, serveResponse{Error: "refuse to nest serve"})
			return
		}
		writeJSON(w, http.StatusOK, execute(body.Args))
	})

	mux.HandleFunc("/send", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, serveResponse{Error: "POST only"})
			return
		}
		var body serveRequest
		if err := json.NewDecoder(io.LimitReader(r.Body, maxServeBody)).Decode(&body); err != nil {
			writeJSON(w, http.StatusBadRequest, serveResponse{Error: "bad json: " + err.Error()})
			return
		}
		if strings.TrimSpace(body.ConversationID) == "" || strings.TrimSpace(body.Text) == "" {
			writeJSON(w, http.StatusBadRequest, serveResponse{Error: "conversationId and text are required"})
			return
		}
		writeJSON(w, http.StatusOK, execute(buildSendArgs(body)))
	})

	return mux
}

// buildSendArgs maps the /send payload onto the chat message send command.
func buildSendArgs(body serveRequest) []string {
	args := []string{
		"chat", "message", "send",
		"--conversation-id", body.ConversationID,
		"--content", body.Text,
		"-f", "json",
		"--yes",
	}
	if body.Title != "" {
		args = append(args, "--title", body.Title)
	}
	if body.IdempotencyKey != "" {
		args = append(args, "--idempotency-key", body.IdempotencyKey)
	}
	if body.AtOpenIDs != "" {
		args = append(args, "--at-open-dingtalk-ids", body.AtOpenIDs)
	}
	if body.AI != nil && !*body.AI {
		args = append(args, "--ai-tag=false")
	}
	return args
}

// executeMu serialises commands: the command tree and output sinks are process
// level state, so concurrent runs would interleave their output. One command
// takes 0.3-0.5s, which is enough for a single client.
var executeMu sync.Mutex

// executeArgs runs one dws command in this process and captures its output.
func executeArgs(args []string) serveResponse {
	executeMu.Lock()
	defer executeMu.Unlock()

	start := time.Now()
	previous := os.Args
	os.Args = append([]string{previous[0]}, args...)
	defer func() { os.Args = previous }()

	reader, writer, err := servePipe()
	if err != nil {
		return serveResponse{OK: false, Error: err.Error()}
	}
	oldOut, oldErr := os.Stdout, os.Stderr
	os.Stdout, os.Stderr = writer, writer

	output := make(chan string, 1)
	go func() {
		var builder strings.Builder
		_, _ = io.Copy(&builder, reader)
		output <- builder.String()
	}()

	code, _, message := appExecute()

	_ = writer.Close()
	os.Stdout, os.Stderr = oldOut, oldErr
	text := <-output
	_ = reader.Close()

	result := serveResponse{
		OK:       code == 0,
		ExitCode: code,
		Stdout:   text,
		Millis:   time.Since(start).Milliseconds(),
	}
	if code != 0 {
		result.Stderr = text
		result.Error = message
	}
	return result
}

// isLoopbackAddr reports whether addr (host:port) is safe to bind for serve.
func isLoopbackAddr(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return false
	}
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("content-type", "application/json; charset=utf-8")
	w.Header().Set("cache-control", "no-store")
	w.WriteHeader(status)
	encoder := json.NewEncoder(w)
	encoder.SetEscapeHTML(false)
	_ = encoder.Encode(payload)
}
