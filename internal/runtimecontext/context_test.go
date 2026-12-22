package runtimecontext

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unsafe"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/testseam"
)

func TestCrossPlatformCoverageProviderReadyAndHeader(t *testing.T) {
	if initializationEnvironment != 0 || defaultTimeout != 1500*time.Millisecond || LoginTimeout != 3*time.Second || DoctorTimeout != 3*time.Second {
		t.Fatalf("runtime defaults = env %d, timeout %v, login %v, doctor %v", initializationEnvironment, defaultTimeout, LoginTimeout, DoctorTimeout)
	}
	if defaultAgentProvider.timeout != 3*time.Second {
		t.Fatalf("defaultAgentProvider.timeout = %v, want 3s", defaultAgentProvider.timeout)
	}
	provider := newProvider(func(path string, callback func([]byte, int32, error)) (nativeSession, int32, error) {
		if path != "/payload/library" {
			t.Fatalf("path = %q", path)
		}
		callback([]byte("device-value"), 0, nil)
		callback([]byte("duplicate-value"), 0, nil)
		return nativeSession{handle: 7, callback: 9}, 1, nil
	}, func() (string, error) {
		return "/payload/library", nil
	}, time.Second)

	testseam.Swap(t, &defaultProvider, provider)
	testseam.Swap(t, &defaultAgentProvider, &agentProvider{collect: func(string, string) ([]byte, int32, error) { return nil, 0, nil }, locate: successfulLocator, timeout: time.Second})
	result := Resolve()
	if result.State != StateReady || result.token != "device-value" {
		t.Fatalf("result = %#v", result)
	}
	if provider.session.handle != 7 || provider.session.callback != 9 {
		t.Fatalf("native session was not retained: %#v", provider.session)
	}
	if value, ok := result.HeaderValue(); !ok || value != `{"umid":"device-value","agent_id":0}` {
		t.Fatalf("header = %q, %v", value, ok)
	}
	fixture := ReadyResultForTest("fixture-value")
	if value, ok := fixture.HeaderValue(); !ok || value != `{"umid":"fixture-value","agent_id":0}` {
		t.Fatalf("test fixture header = %q, %v", value, ok)
	}
	detail := result.DiagnosticDetail()
	if detail["token_length"] != 12 || detail["token_fingerprint"] == "" {
		t.Fatalf("detail = %#v", detail)
	}
	if strings.Contains(strings.Join(mapValues(detail), " "), result.token) {
		t.Fatalf("diagnostic leaked token: %#v", detail)
	}
	if formatted := fmt.Sprintf("%#v", result); strings.Contains(formatted, result.token) {
		t.Fatalf("formatted result leaked token: %s", formatted)
	}
}

func TestCrossPlatformCoverageProviderFailureOutcomes(t *testing.T) {
	tests := []struct {
		name      string
		starter   nativeStarter
		locator   libraryLocator
		wantState State
		wantError string
	}{
		{
			name: "missing payload",
			locator: func() (string, error) {
				return "", errors.New("runtime payload unavailable")
			},
			wantState: StateUnavailable,
			wantError: "payload_unavailable",
		},
		{
			name:    "load failure",
			locator: successfulLocator,
			starter: func(string, func([]byte, int32, error)) (nativeSession, int32, error) {
				return nativeSession{}, 0, errors.New("load")
			},
			wantState: StateError,
			wantError: "load_failed",
		},
		{
			name:    "symbol unavailable",
			locator: successfulLocator,
			starter: func(string, func([]byte, int32, error)) (nativeSession, int32, error) {
				return nativeSession{handle: 1}, 0, fmt.Errorf("%w: test", errNativeSymbol)
			},
			wantState: StateError,
			wantError: "symbol_unavailable",
		},
		{
			name:    "binding failure",
			locator: successfulLocator,
			starter: func(string, func([]byte, int32, error)) (nativeSession, int32, error) {
				return nativeSession{handle: 1}, 0, fmt.Errorf("%w: test", errNativeBinding)
			},
			wantState: StateError,
			wantError: "binding_failed",
		},
		{
			name:    "rejected",
			locator: successfulLocator,
			starter: func(string, func([]byte, int32, error)) (nativeSession, int32, error) {
				return nativeSession{}, 0, nil
			},
			wantState: StateError,
			wantError: "initialization_rejected",
		},
		{
			name:    "callback error",
			locator: successfulLocator,
			starter: func(_ string, callback func([]byte, int32, error)) (nativeSession, int32, error) {
				callback(nil, 42, nil)
				return nativeSession{}, 1, nil
			},
			wantState: StateError,
			wantError: "callback_failed",
		},
		{
			name:    "invalid value",
			locator: successfulLocator,
			starter: func(_ string, callback func([]byte, int32, error)) (nativeSession, int32, error) {
				callback([]byte("bad\nvalue"), 0, nil)
				return nativeSession{}, 1, nil
			},
			wantState: StateError,
			wantError: "invalid_value",
		},
		{
			name:    "callback copy failure",
			locator: successfulLocator,
			starter: func(_ string, callback func([]byte, int32, error)) (nativeSession, int32, error) {
				callback(nil, 0, errors.New("copy"))
				return nativeSession{}, 1, nil
			},
			wantState: StateError,
			wantError: "invalid_value",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			provider := newProvider(test.starter, test.locator, 20*time.Millisecond)
			result := provider.resolve()
			if result.State != test.wantState || result.ErrorCategory != test.wantError {
				t.Fatalf("result = %#v", result)
			}
			if detail := result.DiagnosticDetail(); detail["error_category"] != test.wantError {
				t.Fatalf("diagnostic detail = %#v", detail)
			}
			value, ok := result.HeaderValue()
			if !ok {
				t.Fatalf("missing header for %s", test.name)
			}
			var decoded struct {
				UMID      string `json:"umid"`
				AgentID   *int64 `json:"agent_id"`
				UMIDState State  `json:"umid_state"`
				UMIDErr   string `json:"umid_err"`
				UMIDCode  *int32 `json:"umid_code"`
			}
			if err := json.Unmarshal([]byte(value), &decoded); err != nil {
				t.Fatalf("invalid header json %q: %v", value, err)
			}
			if decoded.UMID != "" || decoded.AgentID == nil || *decoded.AgentID != 0 || decoded.UMIDState != test.wantState || decoded.UMIDErr != test.wantError {
				t.Fatalf("unexpected header = %q", value)
			}
			if test.wantError == "callback_failed" {
				if decoded.UMIDCode == nil || *decoded.UMIDCode != 42 {
					t.Fatalf("missing callback code in header = %q", value)
				}
			} else if decoded.UMIDCode != nil {
				t.Fatalf("unexpected callback code in header = %q", value)
			}
		})
	}
}

func TestCrossPlatformCoverageValidateTokenAndHeaderBoundaries(t *testing.T) {
	invalid := [][]byte{
		nil,
		{},
		[]byte("bad\tvalue"),
		{0xff},
		[]byte(strings.Repeat("x", maxHeaderBytes)),
	}
	for _, value := range invalid {
		if _, err := validateToken(value); err == nil {
			t.Fatalf("validateToken accepted %q", value)
		}
	}
	value, err := validateToken([]byte(`quoted"value`))
	if err != nil {
		t.Fatal(err)
	}
	result := Result{State: StateReady, token: value}
	if header, ok := result.HeaderValue(); !ok || header != `{"umid":"quoted\"value","agent_id":0}` {
		t.Fatalf("header = %q, %v", header, ok)
	}
	code := int32(71)
	diagnostic := Result{State: StateError, callbackCode: code, hasCallbackCode: true}.DiagnosticDetail()
	if diagnostic["callback_code"] != code || diagnostic["token_length"] != 0 || diagnostic["token_fingerprint"] != "" {
		t.Fatalf("diagnostic = %#v", diagnostic)
	}
	if header, ok := (Result{State: StateReady, token: strings.Repeat("x", maxHeaderBytes)}).HeaderValue(); ok || header != "" {
		t.Fatalf("oversized header = %q, %v", header, ok)
	}
}

func TestCrossPlatformCoverageProviderTimeoutIgnoresLateCallback(t *testing.T) {
	late := make(chan func([]byte, int32, error), 1)
	provider := newProvider(func(_ string, callback func([]byte, int32, error)) (nativeSession, int32, error) {
		late <- callback
		return nativeSession{handle: 1, callback: 2}, 1, nil
	}, successfulLocator, 5*time.Millisecond)

	result := provider.resolve()
	if result.State != StateTimeout {
		t.Fatalf("result = %#v", result)
	}
	if header, ok := result.HeaderValue(); !ok || !strings.Contains(header, `"umid_state":"timeout"`) || !strings.Contains(header, `"umid_err":"initialization_timeout"`) {
		t.Fatalf("timeout header missing diagnostics: %q, %v", header, ok)
	}
	(<-late)([]byte("too-late"), 0, nil)
	if second := provider.resolve(); second.State != StateTimeout || second.token != "" {
		t.Fatalf("late callback changed result: %#v", second)
	}
}

func TestCrossPlatformCoverageProviderConcurrentCallersInitializeOnce(t *testing.T) {
	var calls atomic.Int32
	provider := newProvider(func(_ string, callback func([]byte, int32, error)) (nativeSession, int32, error) {
		calls.Add(1)
		callback([]byte("shared"), 0, nil)
		return nativeSession{}, 1, nil
	}, successfulLocator, time.Second)

	var wait sync.WaitGroup
	for range 16 {
		wait.Add(1)
		go func() {
			defer wait.Done()
			if result := provider.resolve(); result.token != "shared" {
				t.Errorf("result = %#v", result)
			}
		}()
	}
	wait.Wait()
	if got := calls.Load(); got != 1 {
		t.Fatalf("start calls = %d", got)
	}
}

func TestCrossPlatformCoverageRuntimeLibraryName(t *testing.T) {
	tests := map[string]string{
		"darwin/amd64":  "x7k2m9p4q1w8.dylib",
		"darwin/arm64":  "x7k2m9p4q1w8.dylib",
		"linux/amd64":   "libx7k2m9p4q1w8.so",
		"linux/arm64":   "libx7k2m9p4q1w8.so",
		"windows/amd64": "x7k2m9p4q1w864.dll",
		"windows/arm64": "x7k2m9p4q1w864.dll",
	}
	for platform, want := range tests {
		goos, goarch, _ := strings.Cut(platform, "/")
		got, err := libraryName(goos, goarch)
		if err != nil || got != want {
			t.Fatalf("libraryName(%s) = %q, %v", platform, got, err)
		}
	}
	if _, err := libraryName("plan9", "amd64"); err == nil {
		t.Fatal("unsupported platform accepted")
	}
}

func TestCrossPlatformCoverageCopyCString(t *testing.T) {
	terminated := make([]byte, maxHeaderBytes)
	copy(terminated, "copied-value")
	got, err := copyCString(unsafe.Pointer(&terminated[0]))
	if err != nil || string(got) != "copied-value" {
		t.Fatalf("copyCString = %q, %v", got, err)
	}
	terminated[0] = 'X'
	if string(got) != "copied-value" {
		t.Fatalf("copyCString retained native memory: %q", got)
	}
	if _, err := copyCString(nil); err == nil {
		t.Fatal("copyCString accepted nil")
	}
	lastByteTerminated := make([]byte, maxHeaderBytes)
	for index := range lastByteTerminated[:maxHeaderBytes-1] {
		lastByteTerminated[index] = 'x'
	}
	got, err = copyCString(unsafe.Pointer(&lastByteTerminated[0]))
	if err != nil || len(got) != maxHeaderBytes-1 {
		t.Fatalf("copyCString last-byte terminator = %d bytes, %v", len(got), err)
	}

	unterminated := make([]byte, maxHeaderBytes)
	for index := range unterminated {
		unterminated[index] = 'x'
	}
	if _, err := copyCString(unsafe.Pointer(&unterminated[0])); err == nil {
		t.Fatal("copyCString accepted unterminated input")
	}

	terminatorBeyondLimit := make([]byte, maxHeaderBytes+1)
	for index := range terminatorBeyondLimit[:maxHeaderBytes] {
		terminatorBeyondLimit[index] = 'x'
	}
	if _, err := copyCString(unsafe.Pointer(&terminatorBeyondLimit[0])); err == nil {
		t.Fatal("copyCString read a terminator beyond the scan limit")
	}
}

func TestCrossPlatformCoverageResolveLibraryPathUsesResolvedExecutable(t *testing.T) {
	root := t.TempDir()
	realDir := filepath.Join(root, "libexec")
	expected := filepath.Join(realDir, "library")
	testseam.Swap(t, &osExecutable, func() (string, error) { return filepath.Join(root, "bin", "dws"), nil })
	testseam.Swap(t, &evalSymlinks, func(string) (string, error) { return filepath.Join(realDir, "dws"), nil })
	testseam.Swap(t, &materializeAdjacentPayload, func(dir, goos, goarch string) (string, error) {
		if dir != realDir {
			t.Fatalf("adjacent directory = %q", dir)
		}
		return expected, nil
	})
	testseam.Swap(t, &materializeRuntimePayload, func(string, string, string) (string, error) { t.Fatal("unexpected cache fallback"); return "", nil })
	if got, err := resolveLibraryPath(); err != nil || got != expected {
		t.Fatalf("path = %q, %v", got, err)
	}
	t.Run("unsupported", func(t *testing.T) {
		testseam.Swap(t, &currentGOOS, "plan9")
		if _, err := resolveLibraryPath(); err == nil || classifyLocationError(err) != "unsupported_platform" {
			t.Fatalf("error = %v", err)
		}
	})
}

func TestCrossPlatformCoverageResolveLibraryPathUsesEmbeddedPayload(t *testing.T) {
	if _, err := materializeRuntimePayload(t.TempDir(), runtime.GOOS, runtime.GOARCH); err != nil {
		t.Fatal(err)
	}
	expected := filepath.Join(t.TempDir(), "library")
	testseam.Swap(t, &materializeAdjacentPayload, func(string, string, string) (string, error) { return "", errors.New("unwritable directory") })
	testseam.Swap(t, &materializeRuntimePayload, func(string, string, string) (string, error) { return expected, nil })
	testseam.Swap(t, &userCacheDir, func() (string, error) { return t.TempDir(), nil })
	for _, scenario := range []string{"adjacent failure", "executable failure", "symlink failure", "both fail", "no cache directory"} {
		t.Run(scenario, func(t *testing.T) {
			switch scenario {
			case "executable failure":
				testseam.Swap(t, &osExecutable, func() (string, error) { return "", errors.New("private/path") })
			case "symlink failure":
				testseam.Swap(t, &evalSymlinks, func(string) (string, error) { return "", errors.New("private/path") })
			case "both fail":
				testseam.Swap(t, &materializeRuntimePayload, func(string, string, string) (string, error) { return "", errors.New("private/path") })
			case "no cache directory":
				testseam.Swap(t, &userCacheDir, func() (string, error) { return "", errors.New("private/path") })
			}
			got, err := resolveLibraryPath()
			if scenario == "both fail" || scenario == "no cache directory" {
				if err == nil || got != "" || err.Error() != "runtime payload unavailable" {
					t.Fatalf("path = %q, %v", got, err)
				}
				return
			}
			if err != nil || got != expected {
				t.Fatalf("path = %q, %v", got, err)
			}
		})
	}
}

func successfulLocator() (string, error) { return "/payload/library", nil }

func mapValues(input map[string]any) []string {
	result := make([]string, 0, len(input))
	for _, value := range input {
		result = append(result, fmt.Sprint(value))
	}
	return result
}

func runtimeGOOS() string   { return runtime.GOOS }
func runtimeGOARCH() string { return runtime.GOARCH }

func TestCrossPlatformCoverageAdjacentActualSymlinkAndWorkingDirectory(t *testing.T) {
	root := t.TempDir()
	realDir := filepath.Join(root, "libexec")
	binDir := filepath.Join(root, "bin")
	for _, dir := range []string{realDir, binDir} {
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	realExecutable := filepath.Join(realDir, "dws")
	if err := os.WriteFile(realExecutable, []byte("fixture"), 0700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(binDir, "dws")
	if err := os.Symlink(realExecutable, link); err != nil {
		t.Skip("symlinks unavailable")
	}
	cwd := t.TempDir()
	t.Chdir(cwd)
	testseam.Swap(t, &osExecutable, func() (string, error) { return link, nil })
	got, err := resolveLibraryPath()
	if err != nil {
		t.Fatal(err)
	}
	resolved, _ := filepath.EvalSymlinks(realDir)
	if filepath.Dir(got) != resolved {
		t.Fatal("resources not beside resolved executable")
	}
	for _, dir := range []string{cwd, binDir} {
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		for _, entry := range entries {
			if entry.Name() != "dws" {
				t.Fatal("wrote outside real executable directory")
			}
		}
	}
}

func TestCrossPlatformCoverageCachedLibraryLocator(t *testing.T) {
	t.Run("nil locator returns error without caching", func(t *testing.T) {
		locator := newCachedLibraryLocator(nil)
		if path, err := locator.Resolve(); err == nil || path != "" {
			t.Fatalf("nil locator = %q, %v; want error", path, err)
		}
	})

	t.Run("failure and empty path are not cached, subsequent success is cached", func(t *testing.T) {
		var calls atomic.Int32
		locator := newCachedLibraryLocator(func() (string, error) {
			switch calls.Add(1) {
			case 1:
				return "", errors.New("transient error")
			case 2:
				return "", nil
			default:
				return "/resolved/runtime/lib", nil
			}
		})

		if path, err := locator.Resolve(); err == nil || path != "" {
			t.Fatalf("first resolve = %q, %v; want error", path, err)
		}
		if path, err := locator.Resolve(); err != nil || path != "" {
			t.Fatalf("second resolve = %q, %v; want empty nil", path, err)
		}
		if path, err := locator.Resolve(); err != nil || path != "/resolved/runtime/lib" {
			t.Fatalf("third resolve = %q, %v; want /resolved/runtime/lib", path, err)
		}
		if path, err := locator.Resolve(); err != nil || path != "/resolved/runtime/lib" {
			t.Fatalf("fourth resolve = %q, %v; want cached path", path, err)
		}
		if got := calls.Load(); got != 3 {
			t.Fatalf("underlying locate calls = %d, want 3", got)
		}
	})

	t.Run("concurrent callers invoke underlying locator once", func(t *testing.T) {
		var calls atomic.Int32
		started := make(chan struct{})
		release := make(chan struct{})
		locator := newCachedLibraryLocator(func() (string, error) {
			if calls.Add(1) == 1 {
				close(started)
				<-release
			}
			return "/shared/runtime/lib", nil
		})

		const workers = 16
		results := make(chan string, workers)
		var wg sync.WaitGroup
		wg.Add(workers)
		for range workers {
			go func() {
				defer wg.Done()
				path, err := locator.Resolve()
				if err != nil {
					t.Errorf("concurrent resolve error: %v", err)
					return
				}
				results <- path
			}()
		}
		<-started
		close(release)
		wg.Wait()
		close(results)

		if got := calls.Load(); got != 1 {
			t.Fatalf("concurrent locate calls = %d, want 1", got)
		}
		count := 0
		for path := range results {
			if path != "/shared/runtime/lib" {
				t.Fatalf("concurrent path = %q, want /shared/runtime/lib", path)
			}
			count++
		}
		if count != workers {
			t.Fatalf("received %d results, want %d", count, workers)
		}
	})
}

func TestCrossPlatformCoverageResolveConcurrentUMIDAndAgentBudgets(t *testing.T) {
	if agentBusinessBudget != 50*time.Millisecond || doctorAgentTimeout != 6*time.Second {
		t.Fatalf("agent budgets = business %v, doctor %v", agentBusinessBudget, doctorAgentTimeout)
	}

	t.Run("Resolve runs UMID and Agent concurrently and caps slow Agent to business budget", func(t *testing.T) {
		umidStarted := make(chan struct{})
		agentStarted := make(chan struct{})
		agentRelease := make(chan struct{})
		agentDone := make(chan struct{})

		up := newProvider(func(_ string, callback func([]byte, int32, error)) (nativeSession, int32, error) {
			close(umidStarted)
			// Proves Agent started concurrently before UMID finishes.
			select {
			case <-agentStarted:
			case <-time.After(time.Second):
				t.Error("Agent did not start concurrently with UMID")
			}
			callback([]byte("concurrent-umid"), 0, nil)
			return nativeSession{}, 1, nil
		}, successfulLocator, time.Second)

		ap := &agentProvider{
			locate:  successfulLocator,
			timeout: agentTimeout,
			collect: func(string, string) ([]byte, int32, error) {
				close(agentStarted)
				defer close(agentDone)
				<-agentRelease
				return []byte(`{"agent":7,"match_tier":"high","os":"mac","execution_mode":"local"}`), 0, nil
			},
		}
		t.Cleanup(func() {
			close(agentRelease)
			<-agentDone
			<-ap.ready
		})

		testseam.Swap(t, &defaultProvider, up)
		testseam.Swap(t, &defaultAgentProvider, ap)

		started := time.Now()
		res := Resolve()
		elapsed := time.Since(started)

		if res.State != StateReady || res.token != "concurrent-umid" {
			t.Fatalf("UMID result = %+v", res)
		}
		if res.agent.State != StateTimeout || res.agent.AgentID != 0 {
			t.Fatalf("expected short-budget Agent timeout, got %+v", res.agent)
		}
		if elapsed >= 500*time.Millisecond {
			t.Fatalf("Resolve blocked on slow Agent: %v", elapsed)
		}
		header, ok := res.HeaderValue()
		if !ok || header != `{"umid":"concurrent-umid","agent_id":0}` {
			t.Fatalf("header = %q, %v", header, ok)
		}
	})

	t.Run("ResolveWithTimeout keeps short business budget for login URLs", func(t *testing.T) {
		agentRelease := make(chan struct{})
		agentDone := make(chan struct{})
		up := newProvider(func(_ string, callback func([]byte, int32, error)) (nativeSession, int32, error) {
			callback([]byte("login-umid"), 0, nil)
			return nativeSession{}, 1, nil
		}, successfulLocator, LoginTimeout)
		ap := &agentProvider{
			locate:  successfulLocator,
			timeout: agentTimeout,
			collect: func(string, string) ([]byte, int32, error) {
				defer close(agentDone)
				<-agentRelease
				return []byte(`{"agent":7,"match_tier":"high"}`), 0, nil
			},
		}
		t.Cleanup(func() {
			close(agentRelease)
			<-agentDone
			<-ap.ready
		})

		testseam.Swap(t, &defaultProvider, up)
		testseam.Swap(t, &defaultAgentProvider, ap)

		started := time.Now()
		res := ResolveWithTimeout(LoginTimeout)
		elapsed := time.Since(started)
		if res.State != StateReady || res.token != "login-umid" {
			t.Fatalf("login result = %+v", res)
		}
		if elapsed >= 500*time.Millisecond {
			t.Fatalf("ResolveWithTimeout(LoginTimeout) blocked on slow Agent: %v", elapsed)
		}
	})

	t.Run("ResolveFresh waits with doctor budget and persists agent cache", func(t *testing.T) {
		cacheDir := t.TempDir()
		now := time.Unix(1_795_700_000, 0)
		testseam.Swap(t, &userCacheDir, func() (string, error) { return cacheDir, nil })
		testseam.Swap(t, &agentCacheNow, func() time.Time { return now })
		testseam.Swap(t, &agentCacheAncestry, func() ([]ancestorProcess, bool) {
			return []ancestorProcess{{PID: 7171, PPID: 1, StartTime: 333, Comm: "host"}}, true
		})
		t.Setenv(disableAgentCacheEnv, "")

		raw := []byte(`{"agent":7,"match_tier":"high","os":"mac","execution_mode":"local"}`)
		up := newProvider(func(_ string, callback func([]byte, int32, error)) (nativeSession, int32, error) {
			callback([]byte("doctor-umid"), 0, nil)
			return nativeSession{}, 1, nil
		}, successfulLocator, DoctorTimeout)
		ap := &agentProvider{
			locate:   successfulLocator,
			timeout:  agentTimeout,
			useCache: true,
			collect: func(string, string) ([]byte, int32, error) {
				// Exceeds agentBusinessBudget (50ms), well within doctorAgentTimeout (6s).
				time.Sleep(120 * time.Millisecond)
				return raw, 0, nil
			},
		}
		testseam.Swap(t, &defaultProvider, up)
		testseam.Swap(t, &defaultAgentProvider, ap)

		res := ResolveFresh(100 * time.Millisecond)
		if res.State != StateReady || res.token != "doctor-umid" {
			t.Fatalf("ResolveFresh UMID = %+v", res)
		}
		if res.agent.State != StateReady || res.agent.AgentID != 7 {
			t.Fatalf("ResolveFresh Agent = %+v, want StateReady id=7", res.agent)
		}
		key, ok := computeAgentCacheKey()
		if !ok {
			t.Fatal("expected cache key")
		}
		cached, hit := loadCachedAgentSnapshot(key)
		if !hit || cached.State != StateReady || cached.AgentID != 7 {
			t.Fatalf("doctor warm-up did not persist agent cache: hit=%v cached=%+v", hit, cached)
		}
	})

	t.Run("Resolve reclaims UMID wait window for in-flight Agent with zero extra delay", func(t *testing.T) {
		var ap *agentProvider
		ap = &agentProvider{
			locate:  successfulLocator,
			timeout: agentTimeout,
			collect: func(string, string) ([]byte, int32, error) {
				// Exceeds agentBusinessBudget (50ms) so remaining budget is <= 0 when UMID finishes.
				time.Sleep(agentBusinessBudget + 15*time.Millisecond)
				return []byte(`{"agent":7,"match_tier":"high","os":"windows","execution_mode":"local"}`), 0, nil
			},
		}
		up := newProvider(func(_ string, callback func([]byte, int32, error)) (nativeSession, int32, error) {
			go func() {
				// Deterministic ordering: finish UMID strictly after Agent has closed ap.ready.
				<-ap.ready
				callback([]byte("overlap-umid"), 0, nil)
			}()
			return nativeSession{}, 1, nil
		}, successfulLocator, time.Second)

		testseam.Swap(t, &defaultProvider, up)
		testseam.Swap(t, &defaultAgentProvider, ap)

		res := Resolve()
		if res.State != StateReady || res.token != "overlap-umid" {
			t.Fatalf("UMID result = %+v", res)
		}
		if res.agent.State != StateReady || res.agent.AgentID != 7 {
			t.Fatalf("expected reclaimed Agent StateReady id=7, got %+v", res.agent)
		}
	})

	t.Run("Resolve returns StateTimeout when UMID finishes first and late Agent still persists", func(t *testing.T) {
		cacheDir := t.TempDir()
		now := time.Unix(1_795_700_000, 0)
		testseam.Swap(t, &userCacheDir, func() (string, error) { return cacheDir, nil })
		testseam.Swap(t, &agentCacheNow, func() time.Time { return now })
		testseam.Swap(t, &agentCacheAncestry, func() ([]ancestorProcess, bool) {
			return []ancestorProcess{{PID: 7272, PPID: 1, StartTime: 444, Comm: "host"}}, true
		})
		t.Setenv(disableAgentCacheEnv, "")

		agentEntered := make(chan struct{})
		agentRelease := make(chan struct{})
		var releaseOnce sync.Once
		releaseAgent := func() { releaseOnce.Do(func() { close(agentRelease) }) }

		raw := []byte(`{"agent":7,"match_tier":"high","os":"windows","execution_mode":"local"}`)
		up := newProvider(func(_ string, callback func([]byte, int32, error)) (nativeSession, int32, error) {
			callback([]byte("fast-umid"), 0, nil)
			return nativeSession{}, 1, nil
		}, successfulLocator, time.Second)
		ap := &agentProvider{
			locate:   successfulLocator,
			timeout:  agentTimeout,
			useCache: true,
			collect: func(string, string) ([]byte, int32, error) {
				close(agentEntered)
				<-agentRelease
				return raw, 0, nil
			},
		}
		testseam.Swap(t, &defaultProvider, up)
		testseam.Swap(t, &defaultAgentProvider, ap)
		t.Cleanup(func() {
			releaseAgent()
			if ap.ready != nil {
				<-ap.ready
			}
		})

		res := Resolve()
		if res.State != StateReady || res.token != "fast-umid" {
			t.Fatalf("UMID result = %+v", res)
		}
		if res.agent.State != StateTimeout || res.agent.AgentID != 0 {
			t.Fatalf("expected Agent StateTimeout while blocked, got %+v", res.agent)
		}
		<-agentEntered

		releaseAgent()
		<-ap.ready
		if late := ap.resolveWithTimeout(0); late.State != StateReady || late.AgentID != 7 {
			t.Fatalf("late in-process snapshot = %+v, want StateReady id=7", late)
		}
		key, ok := computeAgentCacheKey()
		if !ok {
			t.Fatal("expected cache key")
		}
		if cached, hit := loadCachedAgentSnapshot(key); !hit || cached.State != StateReady || cached.AgentID != 7 {
			t.Fatalf("late Agent did not persist to disk cache: hit=%v cached=%+v", hit, cached)
		}
	})

	t.Run("Resolve runs UMID without waiting on blocked agent cache lookup", func(t *testing.T) {
		t.Setenv(disableAgentCacheEnv, "")
		lookupEntered := make(chan struct{})
		lookupRelease := make(chan struct{})
		var releaseOnce sync.Once
		releaseLookup := func() { releaseOnce.Do(func() { close(lookupRelease) }) }

		testseam.Swap(t, &agentCacheAncestry, func() ([]ancestorProcess, bool) {
			return []ancestorProcess{{PID: 8383, PPID: 1, StartTime: 555, Comm: "host"}}, true
		})
		testseam.Swap(t, &agentCacheLookup, func(string) (AgentSnapshot, bool) {
			close(lookupEntered)
			<-lookupRelease
			return AgentSnapshot{}, false
		})

		umidStarted := make(chan struct{})
		up := newProvider(func(_ string, callback func([]byte, int32, error)) (nativeSession, int32, error) {
			close(umidStarted)
			callback([]byte("unblocked-umid"), 0, nil)
			return nativeSession{}, 1, nil
		}, successfulLocator, time.Second)
		ap := &agentProvider{
			locate:   successfulLocator,
			timeout:  agentTimeout,
			useCache: true,
			collect: func(string, string) ([]byte, int32, error) {
				return []byte(`{"agent":7,"match_tier":"high"}`), 0, nil
			},
		}
		testseam.Swap(t, &defaultProvider, up)
		testseam.Swap(t, &defaultAgentProvider, ap)
		t.Cleanup(func() {
			releaseLookup()
			if ap.ready != nil {
				<-ap.ready
			}
		})

		resolveDone := make(chan Result, 1)
		go func() {
			resolveDone <- Resolve()
		}()

		select {
		case <-umidStarted:
		case <-time.After(time.Second):
			t.Fatal("UMID was delayed by blocked agent cache lookup")
		}
		select {
		case <-lookupEntered:
		case <-time.After(time.Second):
			t.Fatal("agent cache lookup did not start concurrently")
		}

		var res Result
		select {
		case res = <-resolveDone:
		case <-time.After(time.Second):
			t.Fatal("Resolve blocked past business budget while agent cache lookup was stalled")
		}
		if res.State != StateReady || res.token != "unblocked-umid" {
			t.Fatalf("UMID result = %+v", res)
		}
		if res.agent.State != StateTimeout || res.agent.AgentID != 0 {
			t.Fatalf("expected StateTimeout while cache lookup is blocked, got %+v", res.agent)
		}

		releaseLookup()
		<-ap.ready
	})
}
