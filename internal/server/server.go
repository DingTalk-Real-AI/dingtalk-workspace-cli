package server

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/execctx"
)

type Request struct {
	Argv      []string          `json:"argv"`
	CWD       string            `json:"cwd"`
	Env       map[string]string `json:"env"`
	Stdin     string            `json:"stdin"`
	TimeoutMS int64             `json:"timeout_ms"`
	Context   *execctx.Context  `json:"-"`
}
type Response struct {
	RequestID       string `json:"request_id"`
	CommandPath     string `json:"command_path"`
	ExitCode        int    `json:"exit_code"`
	Stdout          string `json:"stdout"`
	Stderr          string `json:"stderr"`
	StdoutTruncated bool   `json:"stdout_truncated"`
	StderrTruncated bool   `json:"stderr_truncated"`
	ErrorType       string `json:"error_type"`
	DurationMS      int64  `json:"duration_ms"`
}

// ErrShutdownTimeout means admission stopped and active requests were cancelled.
var ErrShutdownTimeout = errors.New("server shutdown deadline exceeded")

type Backend struct {
	Execute func(context.Context, Request) Response
	// Preflight returns an immediate business response or a forbidden response.
	Preflight func(context.Context, Request) *Response
	Schema    func(context.Context, string, string) (any, error)
}
type Service struct {
	cfg     Config
	backend Backend
	logger  *slog.Logger
	slots   chan struct{}
	mu      sync.Mutex
	ready   bool
	active  sync.WaitGroup
}

func New(cfg Config, backend Backend, logger *slog.Logger) (*Service, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	if backend.Execute == nil || backend.Schema == nil {
		return nil, errors.New("server backend is incomplete")
	}
	cfg.AllowCommands = append([]string(nil), cfg.AllowCommands...)
	if logger == nil {
		logger = slog.New(slog.NewJSONHandler(io.Discard, nil))
	}
	return &Service{cfg: cfg, backend: backend, logger: logger, slots: make(chan struct{}, cfg.MaxConcurrency), ready: true}, nil
}
func (s *Service) BeginDrain() { s.mu.Lock(); s.ready = false; s.mu.Unlock() }
func (s *Service) Ready() bool { s.mu.Lock(); defer s.mu.Unlock(); return s.ready }
func (s *Service) acquire() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.ready {
		return 503
	}
	select {
	case s.slots <- struct{}{}:
		s.active.Add(1)
		return 0
	default:
		return 429
	}
}
func (s *Service) release() { <-s.slots; s.active.Done() }

func requestID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic("request entropy unavailable")
	}
	return hex.EncodeToString(b[:])
}
func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
func protocolError(w http.ResponseWriter, status int, kind string) {
	writeJSON(w, status, Response{ExitCode: 3, ErrorType: kind, Stderr: kind})
}

func (s *Service) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	status := 200
	id := ""
	defer func() {
		if recover() != nil {
			status = 200
			writeJSON(w, 200, Response{RequestID: id, ExitCode: 5, ErrorType: "internal", Stderr: "internal panic"})
		}
		// Deliberately exclude argv, query, headers, credentials and payloads.
		s.logger.Info("request", "request_id", id, "status", status, "duration_ms", time.Since(start).Milliseconds())
	}()
	id = requestID()
	switch r.URL.Path {
	case "/healthz":
		if r.Method != "GET" {
			status = 405
			protocolError(w, status, "method_not_allowed")
			return
		}
		writeJSON(w, 200, map[string]bool{"alive": true})
		return
	case "/readyz":
		if r.Method != "GET" {
			status = 405
			protocolError(w, status, "method_not_allowed")
			return
		}
		if !s.Ready() {
			status = 503
		}
		writeJSON(w, status, map[string]bool{"ready": status == 200})
		return
	case "/v1/schema":
		if r.Method != "GET" {
			status = 405
			protocolError(w, status, "method_not_allowed")
			return
		}
		if status = s.acquire(); status != 0 {
			protocolError(w, status, "unavailable")
			return
		}
		defer s.release()
		value, err := s.backend.Schema(r.Context(), r.URL.Query().Get("product"), r.URL.Query().Get("path"))
		if err != nil {
			status = 400
			protocolError(w, status, "invalid_schema_query")
			return
		}
		status = 200
		writeJSON(w, status, value)
		return
	case "/v1/exec":
		if r.Method != "POST" {
			status = 405
			protocolError(w, status, "method_not_allowed")
			return
		}
	default:
		status = 404
		protocolError(w, status, "not_found")
		return
	}
	if !s.Ready() {
		status = 503
		protocolError(w, status, "unavailable")
		return
	}
	if r.ContentLength > s.cfg.MaxRequestBytes {
		status = 413
		protocolError(w, status, "request_too_large")
		return
	}
	if status = s.acquire(); status != 0 {
		protocolError(w, status, "unavailable")
		return
	}
	defer s.release()
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, s.cfg.MaxRequestBytes))
	decoder.DisallowUnknownFields()
	var req Request
	err := decoder.Decode(&req)
	if err == nil {
		var extra any
		if e := decoder.Decode(&extra); e != io.EOF {
			if e == nil {
				err = errors.New("trailing JSON")
			} else {
				err = e
			}
		}
	}
	if err != nil {
		var large *http.MaxBytesError
		status = 400
		if errors.As(err, &large) {
			status = 413
		}
		protocolError(w, status, "invalid_request")
		return
	}
	if len(req.Argv) == 0 || strings.TrimSpace(req.Argv[0]) == "" || req.TimeoutMS < 0 || req.TimeoutMS > int64(s.cfg.MaxTimeout/time.Millisecond) {
		status = 400
		protocolError(w, status, "invalid_request")
		return
	}
	if !CoarseCheck(req.Argv) {
		status = 403
		protocolError(w, status, "FORBIDDEN_IN_SERVER_MODE")
		return
	}

	budget := s.cfg.DefaultTimeout
	if req.TimeoutMS > 0 {
		budget = time.Duration(req.TimeoutMS) * time.Millisecond
	}
	ctx, cancel := context.WithTimeout(r.Context(), budget)
	defer cancel()
	auth := execctx.AuthContext{Type: execctx.AuthType(r.Header.Get("X-Dws-Auth-Type")), ClientID: r.Header.Get("X-Dws-Client-Id"), ClientSecret: r.Header.Get("X-Dws-Client-Secret"), CorpID: r.Header.Get("X-Dws-Corp-Id"), UserID: r.Header.Get("X-Dws-User-Id"), LoginRegion: r.Header.Get("X-Dws-Login-Region")}
	if value := r.Header.Get("Authorization"); value != "" {
		parts := strings.Fields(value)
		if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") {
			status = 400
			protocolError(w, status, "invalid_authorization")
			return
		}
		auth.AccessToken = parts[1]
	}
	if auth.Type == "" || auth.Type == "user" {
		auth.Type = execctx.AuthTypeOAuth
	}
	if auth.Type != execctx.AuthTypeOAuth && auth.Type != execctx.AuthTypePAT && auth.Type != execctx.AuthTypeApp {
		status = 400
		protocolError(w, status, "invalid_auth_type")
		return
	}
	req.Context = &execctx.Context{Mode: execctx.ModeServer, Auth: auth, Trace: execctx.TraceContext{RequestID: id, AgentName: r.Header.Get("X-Dingtalk-Agent"), TraceID: r.Header.Get("X-Dingtalk-Trace-Id"), SessionID: r.Header.Get("X-Dingtalk-Session-Id"), MessageID: r.Header.Get("X-Dingtalk-Message-Id"), AgentHost: r.Header.Get("X-Dws-Agent-Host"), AgentProduct: r.Header.Get("X-Dws-Agent-Product")}, FS: execctx.FSContext{Mode: s.cfg.FSMode, AllowedRoot: s.cfg.FSRoot, WorkDir: req.CWD}}
	filteredEnv := execctx.FilterEnv(req.Env, execctx.RequestEnvAllowlist())
	req.Env = make(map[string]string)
	for _, key := range execctx.RequestEnvAllowlist() {
		if value, ok := filteredEnv(key); ok {
			req.Env[key] = value
		}
	}
	req.Context.Env = filteredEnv
	req.Context.CommandPolicyCheck = func(path string) error {
		if Forbidden(path, s.cfg.AllowCommands) {
			return errors.New("FORBIDDEN_IN_SERVER_MODE")
		}
		return nil
	}
	if s.cfg.FSMode == execctx.FSModeJailed {
		if req.Context.FS.WorkDir == "" {
			req.Context.FS.WorkDir = s.cfg.FSRoot
		}
		resolved, err := execctx.ResolvePath(execctx.With(ctx, req.Context), ".")
		if err != nil {
			status = 400
			protocolError(w, status, "invalid_cwd")
			return
		}
		req.Context.FS.WorkDir = resolved
	}
	var response Response
	if s.backend.Preflight != nil {
		if value := s.backend.Preflight(ctx, req); value != nil {
			response = *value
		} else {
			response = s.backend.Execute(ctx, req)
		}
	} else {
		response = s.backend.Execute(ctx, req)
	}
	response.RequestID = id
	response.DurationMS = time.Since(start).Milliseconds()
	status = 200
	if response.ErrorType == "forbidden" {
		status = 403
	}
	if errors.Is(ctx.Err(), context.DeadlineExceeded) || errors.Is(ctx.Err(), context.Canceled) {
		status = 504
		response.ExitCode = 124
		response.ErrorType = "timeout"
	}
	// Also constrain injected backends; production app already bounds its writers.
	if int64(len(response.Stdout)) > s.cfg.MaxOutputBytes {
		response.Stdout = boundedText(response.Stdout, int(s.cfg.MaxOutputBytes))
		response.StdoutTruncated = true
	}
	if int64(len(response.Stderr)) > s.cfg.MaxOutputBytes {
		response.Stderr = boundedText(response.Stderr, int(s.cfg.MaxOutputBytes))
		response.StderrTruncated = true
	}
	redaction := execctx.With(ctx, req.Context)
	response.Stdout = execctx.Redact(redaction, response.Stdout)
	response.Stderr = execctx.Redact(redaction, response.Stderr)
	if int64(len(response.Stdout)) > s.cfg.MaxOutputBytes {
		response.Stdout = boundedText(response.Stdout, int(s.cfg.MaxOutputBytes))
		response.StdoutTruncated = true
	}
	if int64(len(response.Stderr)) > s.cfg.MaxOutputBytes {
		response.Stderr = boundedText(response.Stderr, int(s.cfg.MaxOutputBytes))
		response.StderrTruncated = true
	}
	response.Stdout = boundedText(response.Stdout, int(s.cfg.MaxOutputBytes))
	response.Stderr = boundedText(response.Stderr, int(s.cfg.MaxOutputBytes))
	writeJSON(w, status, response)
}

// Run keeps readiness observable while draining, then closes both listeners and
// idle connections. In-flight contexts are cancelled only at the shutdown budget.
func (s *Service) Run(ctx context.Context, listener net.Listener) error {
	base, cancel := context.WithCancel(context.Background())
	defer cancel()
	httpServer := &http.Server{Handler: s, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: s.cfg.MaxTimeout, IdleTimeout: 90 * time.Second, MaxHeaderBytes: 16 << 10, BaseContext: func(net.Listener) context.Context { return base }}
	served := make(chan error, 1)
	go func() { served <- httpServer.Serve(listener) }()
	select {
	case err := <-served:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	case <-ctx.Done():
	}
	s.BeginDrain()
	drained := make(chan struct{})
	go func() { s.active.Wait(); close(drained) }()
	shutdown, cancelShutdown := context.WithTimeout(context.Background(), s.cfg.ShutdownTimeout)
	defer cancelShutdown()
	timedOut := false
	select {
	case <-drained:
		if err := httpServer.Shutdown(shutdown); err != nil {
			cancel()
			_ = httpServer.Close()
		}
	case <-shutdown.Done():
		timedOut = true
		cancel()
		_ = httpServer.Close()
	}
	err := <-served
	if timedOut {
		return ErrShutdownTimeout
	}
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

func boundedText(s string, limit int) string {
	s = strings.ToValidUTF8(s, "\uFFFD")
	if len(s) > limit {
		s = s[:limit]
	}
	for len(s) > 0 && !utf8.ValidString(s) {
		s = s[:len(s)-1]
	}
	return s
}
