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

// Package runtimecontext supplies an optional, process-scoped request context.
package runtimecontext

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/requestmeta"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/runtimepayload"
)

const (
	HeaderName     = requestmeta.DingTalkExtHeader
	PayloadVersion = runtimepayload.PayloadVersion
	Environment    = "online"

	LoginTimeout  = 3 * time.Second
	DoctorTimeout = 3 * time.Second

	initializationEnvironment int32 = 0
	maxHeaderBytes                  = 8 * 1024
	defaultTimeout                  = 1500 * time.Millisecond
	agentBusinessBudget             = 50 * time.Millisecond
	doctorAgentTimeout              = 6 * time.Second
)

type State string

const (
	StateReady       State = "ready"
	StateUnavailable State = "unavailable"
	StateTimeout     State = "timeout"
	StateError       State = "error"
)

// Result is the immutable process result. Sensitive values stay private and
// cannot be serialized or formatted accidentally.
type Result struct {
	State           State         `json:"state"`
	PayloadVersion  string        `json:"payload_version"`
	Environment     string        `json:"environment"`
	Elapsed         time.Duration `json:"-"`
	ErrorCategory   string        `json:"error_category,omitempty"`
	agent           AgentSnapshot
	token           string
	callbackCode    int32
	hasCallbackCode bool
}

func (r Result) String() string {
	return fmt.Sprintf("runtime context state=%s", r.State)
}

func (r Result) GoString() string { return r.String() }

// HeaderValue composes independent UMID and Agent results into a bounded header.
// Missing or failed Agent collection is represented by the integer agent_id=0.
// When UMID collection does not reach StateReady, compact non-sensitive failure
// diagnostics (umid_state, umid_err, umid_code, umid_ms) are included so server
// logs can distinguish timeout, SDK callback errors, and local load failures.
func (r Result) HeaderValue() (string, bool) {
	payload := struct {
		UMID          string `json:"umid,omitempty"`
		AgentID       int64  `json:"agent_id"`
		OS            string `json:"os,omitempty"`
		ExecutionMode string `json:"execution_mode,omitempty"`
		UMIDState     State  `json:"umid_state,omitempty"`
		UMIDErr       string `json:"umid_err,omitempty"`
		UMIDCode      *int32 `json:"umid_code,omitempty"`
		UMIDMs        *int64 `json:"umid_ms,omitempty"`
	}{AgentID: r.agent.AgentID, OS: r.agent.OS, ExecutionMode: r.agent.ExecutionMode}
	if r.State == StateReady {
		payload.UMID = r.token
	} else if r.State != "" {
		payload.UMIDState = r.State
		payload.UMIDErr = r.ErrorCategory
		if r.hasCallbackCode {
			code := r.callbackCode
			payload.UMIDCode = &code
		}
		if r.Elapsed > 0 {
			ms := r.Elapsed.Milliseconds()
			payload.UMIDMs = &ms
		}
	}
	// 固定结构只含字符串和整数，JSON 编码不会失败。
	raw, _ := json.Marshal(payload)
	if len(raw) > maxHeaderBytes {
		// Preserve the existing UMID when the combined extension reaches its limit.
		payload.OS, payload.ExecutionMode = "", ""
		payload.UMIDState, payload.UMIDErr, payload.UMIDCode, payload.UMIDMs = "", "", nil, nil
		raw, _ = json.Marshal(payload)
		if len(raw) > maxHeaderBytes && payload.UMID != "" {
			raw, _ = json.Marshal(struct {
				UMID string `json:"umid"`
			}{payload.UMID})
		}
	}
	if len(raw) > maxHeaderBytes {
		return "", false
	}
	return string(raw), true
}

// AttachToURL attaches the private runtime value to a login authorization URL.
// The URL may be opened in a browser or shown as a manual login link. Callers
// must never send it to diagnostic logs or persist it as application state.
func (r Result) AttachToURL(rawURL string) (string, bool) {
	if r.State != StateReady {
		return rawURL, false
	}
	if _, err := validateToken([]byte(r.token)); err != nil {
		return rawURL, false
	}
	parsed, err := url.Parse(rawURL)
	if err != nil || parsed.Host == "" || (parsed.Scheme != "https" && parsed.Scheme != "http") || parsed.User != nil {
		return rawURL, false
	}
	query, err := url.ParseQuery(parsed.RawQuery)
	if err != nil {
		return rawURL, false
	}
	query.Set("callerUmt", r.token)
	query.Set("caller", "dws")
	parsed.RawQuery = query.Encode()
	return parsed.String(), true
}

// DiagnosticDetail returns redacted, stable diagnostic fields.
func (r Result) DiagnosticDetail() map[string]any {
	detail := map[string]any{
		"state":             r.State,
		"payload_version":   r.PayloadVersion,
		"environment":       r.Environment,
		"elapsed_ms":        r.Elapsed.Milliseconds(),
		"token_length":      len(r.token),
		"token_fingerprint": "",
	}
	if r.token != "" {
		sum := sha256.Sum256([]byte(r.token))
		detail["token_fingerprint"] = hex.EncodeToString(sum[:])[:12]
	}
	if r.ErrorCategory != "" {
		detail["error_category"] = r.ErrorCategory
	}
	if r.hasCallbackCode {
		detail["callback_code"] = r.callbackCode
	}
	return detail
}

type callbackResult struct {
	token string
	code  int32
	err   error
}

type nativeSession struct {
	handle   uintptr
	callback uintptr
}

type nativeStarter func(string, func([]byte, int32, error)) (nativeSession, int32, error)
type libraryLocator func() (string, error)

var (
	errNativeLoad    = errors.New("runtime library load failed")
	errNativeSymbol  = errors.New("runtime symbol unavailable")
	errNativeBinding = errors.New("runtime binding failed")
)

type provider struct {
	once    sync.Once
	result  Result
	session nativeSession
	start   nativeStarter
	locate  libraryLocator
	timeout time.Duration
	backoff *backoffStore
}

func newProvider(start nativeStarter, locate libraryLocator, timeout time.Duration) *provider {
	return &provider{start: start, locate: locate, timeout: timeout}
}

func newProviderWithBackoff(start nativeStarter, locate libraryLocator, timeout time.Duration, backoff *backoffStore) *provider {
	return &provider{start: start, locate: locate, timeout: timeout, backoff: backoff}
}

type cachedLibraryLocator struct {
	mu         sync.Mutex
	cachedPath string
	locate     libraryLocator
}

func newCachedLibraryLocator(locate libraryLocator) *cachedLibraryLocator {
	return &cachedLibraryLocator{locate: locate}
}

func (l *cachedLibraryLocator) Resolve() (string, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.cachedPath != "" {
		return l.cachedPath, nil
	}
	if l.locate == nil {
		return "", errors.New("runtime payload unavailable")
	}
	path, err := l.locate()
	if err != nil {
		return "", err
	}
	if path != "" {
		l.cachedPath = path
	}
	return path, nil
}

var (
	defaultCachedLibraryLocator = newCachedLibraryLocator(resolveLibraryPath)
	defaultProvider             = newProviderWithBackoff(startNative, defaultCachedLibraryLocator.Resolve, defaultTimeout, defaultBackoffStore)
)

// Resolve initializes and returns the process-scoped context using the default
// business request timeout budget. It never retries within a process: every
// caller observes the same immutable outcome.
func Resolve() Result { return resolveWithOptions(defaultTimeout, false) }

// ResolveWithTimeout initializes and returns the process-scoped context with a
// caller-supplied timeout budget.
func ResolveWithTimeout(timeout time.Duration) Result { return resolveWithOptions(timeout, false) }

// ResolveFresh initializes and returns the process-scoped context with a
// caller-supplied timeout budget while bypassing cross-process failure backoff.
func ResolveFresh(timeout time.Duration) Result { return resolveWithOptions(timeout, true) }

func resolveWithOptions(timeout time.Duration, bypassBackoff bool) Result {
	ap := defaultAgentProvider
	up := defaultProvider
	if bypassBackoff {
		agentBudget := max(timeout, doctorAgentTimeout)
		agentCh := make(chan AgentSnapshot, 1)
		go func() {
			agentCh <- ap.resolveWithTimeout(agentBudget)
		}()
		result := up.resolveWithOptions(timeout, true)
		result.agent = <-agentCh
		return result
	}
	started := time.Now()
	ap.ensureStarted()
	result := up.resolveWithOptions(timeout, false)
	result.agent = ap.resolveWithTimeout(agentBusinessBudget - time.Since(started))
	return result
}

func (p *provider) resolve() Result {
	return p.resolveWithOptions(p.timeout, false)
}

func (p *provider) resolveWithOptions(timeout time.Duration, bypassBackoff bool) Result {
	if timeout <= 0 {
		timeout = p.timeout
	}
	if timeout <= 0 {
		timeout = defaultTimeout
	}
	p.once.Do(func() {
		p.result = p.initialize(timeout, bypassBackoff)
	})
	return p.result
}

func (p *provider) initialize(timeout time.Duration, bypassBackoff bool) Result {
	started := time.Now()
	result := Result{PayloadVersion: PayloadVersion, Environment: Environment}

	backoffFileExists := false
	if p.backoff != nil {
		if rec, valid, exists := p.backoff.load(); exists {
			backoffFileExists = true
			if !bypassBackoff && valid && p.backoff.isInCooldown(rec) {
				result.State = rec.LastState
				result.ErrorCategory = rec.LastErrorCategory
				result.callbackCode = rec.LastErrorCode
				result.hasCallbackCode = rec.HasLastErrorCode
				result.Elapsed = 0
				return result
			}
		}
	}

	path, err := p.locate()
	if err != nil {
		result.State = StateUnavailable
		result.ErrorCategory = classifyLocationError(err)
		result.Elapsed = time.Since(started)
		return result
	}

	var (
		mu       sync.Mutex
		timedOut bool
	)
	callback := make(chan callbackResult, 1)
	session, accepted, err := p.start(path, func(raw []byte, code int32, callbackErr error) {
		value := callbackResult{code: code, err: callbackErr}
		if code == 0 && callbackErr == nil {
			token, valErr := validateToken(raw)
			if valErr == nil && isTemporaryToken(token) {
				token = ""
				valErr = errors.New("temporary runtime value")
			}
			value.token, value.err = token, valErr
		}
		mu.Lock()
		if timedOut {
			if value.code == 0 && value.err == nil && p.backoff != nil {
				p.backoff.clear()
			}
			mu.Unlock()
			return
		}
		select {
		case callback <- value:
		default:
		}
		mu.Unlock()
	})
	p.session = session
	if err != nil {
		result.State = StateError
		result.ErrorCategory = classifyStartError(err)
		result.Elapsed = time.Since(started)
		return result
	}
	if accepted == 0 {
		result.State = StateError
		result.ErrorCategory = "initialization_rejected"
		result.Elapsed = time.Since(started)
		if p.backoff != nil {
			p.backoff.recordFailure(result)
		}
		return result
	}

	applyCallback := func(value callbackResult) Result {
		result.Elapsed = time.Since(started)
		if value.code != 0 {
			result.State = StateError
			result.ErrorCategory = "callback_failed"
			result.callbackCode = value.code
			result.hasCallbackCode = true
			if p.backoff != nil {
				p.backoff.recordFailure(result)
			}
			return result
		}
		if value.err != nil {
			result.State = StateError
			result.ErrorCategory = "invalid_value"
			if p.backoff != nil {
				p.backoff.recordFailure(result)
			}
			return result
		}
		result.State = StateReady
		result.token = value.token
		if p.backoff != nil && (backoffFileExists || bypassBackoff) {
			p.backoff.clear()
		}
		return result
	}

	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case value := <-callback:
		return applyCallback(value)
	case <-timer.C:
		mu.Lock()
		select {
		case value := <-callback:
			mu.Unlock()
			return applyCallback(value)
		default:
		}
		timedOut = true
		result.State = StateTimeout
		result.ErrorCategory = "initialization_timeout"
		result.Elapsed = time.Since(started)
		if p.backoff != nil {
			p.backoff.recordFailure(result)
		}
		mu.Unlock()
		return result
	}
}

func isTemporaryToken(value string) bool {
	if strings.HasPrefix(strings.ToUpper(value), "PT") {
		return true
	}
	return len(value) == 32 && !strings.EqualFold(value[:3], "p1g")
}

func validateToken(raw []byte) (string, error) {
	if len(raw) == 0 || len(raw) > maxHeaderBytes || !utf8.Valid(raw) {
		return "", errors.New("invalid runtime value")
	}
	value := string(raw)
	for _, r := range value {
		if unicode.IsControl(r) {
			return "", errors.New("invalid runtime value")
		}
	}
	payload, err := json.Marshal(struct {
		UMID string `json:"umid"`
	}{UMID: value})
	if err != nil || len(payload) > maxHeaderBytes {
		return "", errors.New("invalid runtime value")
	}
	return value, nil
}

var (
	osExecutable              = os.Executable
	evalSymlinks              = filepath.EvalSymlinks
	userCacheDir              = os.UserCacheDir
	materializeRuntimePayload = func(cacheDir, goos, goarch string) (string, error) {
		return runtimepayload.Materialize(runtimepayload.Embedded(), cacheDir, goos, goarch)
	}
	materializeAdjacentPayload = func(root, goos, goarch string) (string, error) {
		return runtimepayload.MaterializeAdjacent(runtimepayload.Embedded(), root, goos, goarch)
	}
	currentGOOS   = runtime.GOOS
	currentGOARCH = runtime.GOARCH
)

func resolveLibraryPath() (string, error) {
	if _, err := libraryName(currentGOOS, currentGOARCH); err != nil {
		return "", err
	}
	if executable, err := osExecutable(); err == nil {
		if resolved, err := evalSymlinks(executable); err == nil {
			if path, err := materializeAdjacentPayload(filepath.Dir(resolved), currentGOOS, currentGOARCH); err == nil {
				return path, nil
			}
		}
	}
	if cacheDir, err := userCacheDir(); err == nil {
		if path, err := materializeRuntimePayload(cacheDir, currentGOOS, currentGOARCH); err == nil {
			return path, nil
		}
	}
	return "", errors.New("runtime payload unavailable")
}

func libraryName(goos, goarch string) (string, error) {
	return runtimepayload.LibraryName(goos, goarch)
}

func classifyLocationError(err error) string {
	if err != nil && strings.Contains(err.Error(), "unsupported runtime platform") {
		return "unsupported_platform"
	}
	return "payload_unavailable"
}

func classifyStartError(err error) string {
	switch {
	case errors.Is(err, errNativeSymbol):
		return "symbol_unavailable"
	case errors.Is(err, errNativeBinding):
		return "binding_failed"
	default:
		return "load_failed"
	}
}
