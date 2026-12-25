//go:build windows

package runtimecontext

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unsafe"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/testseam"
	"github.com/ebitengine/purego"
)

func nativeInitializerForTest(call func(int32, uintptr) int32) nativeInitializer {
	return func(environment int32, callback uintptr) int32 {
		return call(environment, callback)
	}
}

func invokeNativeCallbackForTest(callback any, pointer unsafe.Pointer, code int32) uintptr {
	return callback.(nativeCallbackFunc)(pointer, code)
}

func agentCallbacksForTest(get func(int32, *int32) uintptr, free func(unsafe.Pointer) uintptr) (uintptr, uintptr) {
	return purego.NewCallback(get), purego.NewCallback(free)
}

func TestCrossPlatformCoverageNativeConfigEnvironment(t *testing.T) {
	const key = "SKILLTRACE_CONFIG"
	for _, exists := range []bool{false, true} {
		t.Run(map[bool]string{false: "absent", true: "present"}[exists], func(t *testing.T) {
			t.Setenv(key, "previous")
			if !exists {
				if err := os.Unsetenv(key); err != nil {
					t.Fatal(err)
				}
			}
			restore, err := setNativeAgentConfig("runtime-test-config")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(restore)
			if got := os.Getenv(key); got != "runtime-test-config" {
				t.Fatalf("configured value = %q", got)
			}
			restore()
			got, present := os.LookupEnv(key)
			if present != exists || (exists && got != "previous") {
				t.Fatalf("restored value = %q, present=%v", got, present)
			}
		})
	}
	t.Setenv(key, "unchanged")
	if restore, err := setNativeAgentConfig("invalid\x00path"); err == nil || restore != nil {
		t.Fatal("invalid native environment accepted")
	}
	if os.Getenv(key) != "unchanged" {
		t.Fatal("failed configuration changed environment")
	}
}

func TestCrossPlatformCoverageWindowsStartNativePreparesConfigBeforeLoadLibrary(t *testing.T) {
	const key = "SKILLTRACE_CONFIG"

	t.Run("sets and restores SKILLTRACE_CONFIG when adjacent skt.bin exists", func(t *testing.T) {
		dir := t.TempDir()
		dllPath := filepath.Join(dir, "x7k2m9p4q1w864.dll")
		configPath := filepath.Join(dir, "skt.bin")
		if err := os.WriteFile(configPath, []byte("cfg"), 0o600); err != nil {
			t.Fatal(err)
		}

		for _, hadPrev := range []bool{false, true} {
			t.Run(map[bool]string{false: "absent", true: "present"}[hadPrev], func(t *testing.T) {
				t.Setenv(key, "previous-value")
				if !hadPrev {
					if err := os.Unsetenv(key); err != nil {
						t.Fatal(err)
					}
				}
				var seenDuringLoad string
				testseam.Swap(t, &openNativeLibrary, func(path string) (uintptr, error) {
					if path != dllPath {
						t.Fatalf("path = %q, want %q", path, dllPath)
					}
					seenDuringLoad = os.Getenv(key)
					return 0, errors.New("stop-after-load")
				})
				if _, _, err := startNative(dllPath, func([]byte, int32, error) {}); !errors.Is(err, errNativeLoad) {
					t.Fatalf("startNative err = %v, want errNativeLoad", err)
				}
				if seenDuringLoad != configPath {
					t.Fatalf("SKILLTRACE_CONFIG during LoadLibrary = %q, want %q", seenDuringLoad, configPath)
				}
				got, exists := os.LookupEnv(key)
				if exists != hadPrev || (hadPrev && got != "previous-value") {
					t.Fatalf("restored env = (%q, %v), want hadPrev=%v", got, exists, hadPrev)
				}
			})
		}
	})

	t.Run("does not touch env when skt.bin is absent", func(t *testing.T) {
		dir := t.TempDir()
		dllPath := filepath.Join(dir, "x7k2m9p4q1w864.dll")
		t.Setenv(key, "keep-me")
		var seenDuringLoad string
		testseam.Swap(t, &openNativeLibrary, func(string) (uintptr, error) {
			seenDuringLoad = os.Getenv(key)
			return 0, errors.New("stop-after-load")
		})
		if _, _, err := startNative(dllPath, func([]byte, int32, error) {}); !errors.Is(err, errNativeLoad) {
			t.Fatalf("startNative err = %v, want errNativeLoad", err)
		}
		if seenDuringLoad != "keep-me" || os.Getenv(key) != "keep-me" {
			t.Fatalf("env changed without skt.bin: during=%q after=%q", seenDuringLoad, os.Getenv(key))
		}
	})

	t.Run("config error does not block UMID library load", func(t *testing.T) {
		dir := t.TempDir()
		dllPath := filepath.Join(dir, "x7k2m9p4q1w864.dll")
		if err := os.WriteFile(filepath.Join(dir, "skt.bin"), []byte("cfg"), 0o600); err != nil {
			t.Fatal(err)
		}
		testseam.Swap(t, &configureAgentEnvironment, func(string) (func(), error) {
			return nil, errors.New("env failed")
		})
		called := false
		testseam.Swap(t, &openNativeLibrary, func(string) (uintptr, error) {
			called = true
			return 0, errors.New("stop-after-load")
		})
		if _, _, err := startNative(dllPath, func([]byte, int32, error) {}); !errors.Is(err, errNativeLoad) || !called {
			t.Fatalf("startNative err = %v called=%v", err, called)
		}
	})

	t.Run("concurrent startNative does not block while collectNativeAgent holds same config", func(t *testing.T) {
		dir := t.TempDir()
		dllPath := filepath.Join(dir, "x7k2m9p4q1w864.dll")
		configPath := filepath.Join(dir, "skt.bin")
		if err := os.WriteFile(configPath, []byte("cfg"), 0o600); err != nil {
			t.Fatal(err)
		}
		t.Setenv(key, "orig-value")

		buffer := []byte(`{"agent":7,"match_tier":"high"}` + "\x00")
		inCollect := make(chan struct{})
		releaseCollect := make(chan struct{})
		var releaseOnce sync.Once
		releaseAll := func() { releaseOnce.Do(func() { close(releaseCollect) }) }
		var seenByStartNative string

		testseam.Swap(t, &openNativeLibrary, func(path string) (uintptr, error) {
			if path != dllPath {
				t.Errorf("path = %q, want %q", path, dllPath)
			}
			select {
			case <-inCollect:
				// Invoked from concurrent startNative while collectNativeAgent is blocked in get().
				seenByStartNative = os.Getenv(key)
				return 0, errors.New("stop-after-load")
			default:
				return 21, nil
			}
		})
		testseam.Swap(t, &lookupNativeSymbol, func(uintptr, string) (uintptr, error) { return 22, nil })
		testseam.Swap(t, &bindAgentFunctions, func(uintptr, uintptr) (func(int32, *int32) unsafe.Pointer, func(unsafe.Pointer)) {
			return func(_ int32, code *int32) unsafe.Pointer {
				*code = 0
				close(inCollect)
				<-releaseCollect
				return unsafe.Pointer(&buffer[0])
			}, func(unsafe.Pointer) {}
		})

		collectFinished := make(chan struct{})
		startFinished := make(chan struct{})
		var (
			collectErr    error
			startErr      error
			startLaunched bool
		)
		t.Cleanup(func() {
			releaseAll()
			<-collectFinished
			if startLaunched {
				<-startFinished
			}
		})

		go func() {
			defer close(collectFinished)
			_, _, collectErr = collectNativeAgent(dllPath, configPath)
		}()
		select {
		case <-inCollect:
		case <-time.After(time.Second):
			t.Fatal("collectNativeAgent did not enter native get() call")
		}

		startLaunched = true
		go func() {
			defer close(startFinished)
			_, _, startErr = startNative(dllPath, func([]byte, int32, error) {})
		}()
		select {
		case <-startFinished:
			if !errors.Is(startErr, errNativeLoad) {
				t.Fatalf("startNative err = %v, want errNativeLoad", startErr)
			}
		case <-time.After(200 * time.Millisecond):
			t.Fatal("startNative blocked while collectNativeAgent held same config")
		}
		if seenByStartNative != configPath {
			t.Fatalf("SKILLTRACE_CONFIG during concurrent startNative = %q, want %q", seenByStartNative, configPath)
		}
		if got := os.Getenv(key); got != configPath {
			t.Fatalf("SKILLTRACE_CONFIG restored prematurely after startNative: got %q want %q", got, configPath)
		}

		releaseAll()
		select {
		case <-collectFinished:
			if collectErr != nil {
				t.Fatalf("collectNativeAgent err = %v", collectErr)
			}
		case <-time.After(time.Second):
			t.Fatal("collectNativeAgent did not exit after release")
		}
		if got := os.Getenv(key); got != "orig-value" {
			t.Fatalf("SKILLTRACE_CONFIG not restored after collectNativeAgent exited: got %q", got)
		}
		runtime.KeepAlive(buffer)
	})
}

func TestCrossPlatformCoverageNativeAgentConfigRefcountConcurrency(t *testing.T) {
	t.Run("same config is non-blocking and restores only after last caller exits", func(t *testing.T) {
		var configured, restored atomic.Int32
		testseam.Swap(t, &configureAgentEnvironment, func(config string) (func(), error) {
			if config != "config/skt.bin" {
				t.Errorf("unexpected config = %q", config)
			}
			configured.Add(1)
			return func() { restored.Add(1) }, nil
		})
		testseam.Swap(t, &openNativeLibrary, func(string) (uintptr, error) { return 11, nil })
		testseam.Swap(t, &lookupNativeSymbol, func(uintptr, string) (uintptr, error) { return 12, nil })

		buffer := []byte(`{"agent":7,"match_tier":"high"}` + "\x00")
		inCollect := make(chan struct{})
		releaseCollect := make(chan struct{})
		testseam.Swap(t, &bindAgentFunctions, func(uintptr, uintptr) (func(int32, *int32) unsafe.Pointer, func(unsafe.Pointer)) {
			return func(_ int32, code *int32) unsafe.Pointer {
				*code = 0
				close(inCollect)
				<-releaseCollect
				return unsafe.Pointer(&buffer[0])
			}, func(unsafe.Pointer) {}
		})

		collectDone := make(chan error, 1)
		go func() {
			_, _, err := collectNativeAgent("library", "config/skt.bin")
			collectDone <- err
		}()
		<-inCollect

		started := time.Now()
		releaseSecond, err := acquireNativeAgentConfig("config/skt.bin")
		elapsed := time.Since(started)
		if err != nil {
			t.Fatalf("concurrent acquireNativeAgentConfig failed: %v", err)
		}
		if elapsed >= 50*time.Millisecond {
			t.Fatalf("same-config acquire blocked for %v while collectNativeAgent was running", elapsed)
		}
		if configured.Load() != 1 || restored.Load() != 0 {
			t.Fatalf("configured=%d restored=%d, want 1/0", configured.Load(), restored.Load())
		}
		// Releasing the second caller (idempotently) must NOT restore while collectNativeAgent still runs.
		releaseSecond()
		releaseSecond()
		if restored.Load() != 0 {
			t.Fatalf("restored prematurely while collectNativeAgent still active: %d", restored.Load())
		}

		close(releaseCollect)
		if err := <-collectDone; err != nil {
			t.Fatalf("collectNativeAgent err = %v", err)
		}
		if configured.Load() != 1 || restored.Load() != 1 {
			t.Fatalf("final configured=%d restored=%d, want 1/1", configured.Load(), restored.Load())
		}
		runtime.KeepAlive(buffer)
	})

	t.Run("different config waits until active config drains", func(t *testing.T) {
		var activeCfg atomic.Value
		activeCfg.Store("")
		testseam.Swap(t, &configureAgentEnvironment, func(config string) (func(), error) {
			activeCfg.Store(config)
			return func() { activeCfg.Store("") }, nil
		})

		releaseA, err := acquireNativeAgentConfig("config/a/skt.bin")
		if err != nil {
			t.Fatal(err)
		}

		acquiredB := make(chan func(), 1)
		go func() {
			rel, err := acquireNativeAgentConfig("config/b/skt.bin")
			if err != nil {
				t.Errorf("acquire B failed: %v", err)
				return
			}
			acquiredB <- rel
		}()

		select {
		case <-acquiredB:
			t.Fatal("different config acquired before active config released")
		case <-time.After(20 * time.Millisecond):
		}
		if got := activeCfg.Load().(string); got != "config/a/skt.bin" {
			t.Fatalf("active config changed prematurely: %q", got)
		}

		releaseA()
		select {
		case releaseB := <-acquiredB:
			if got := activeCfg.Load().(string); got != "config/b/skt.bin" {
				t.Fatalf("active config after handoff = %q", got)
			}
			releaseB()
		case <-time.After(time.Second):
			t.Fatal("config B did not wake after config A released")
		}
		if got := activeCfg.Load().(string); got != "" {
			t.Fatalf("active config not restored after config B released: %q", got)
		}
	})
}
