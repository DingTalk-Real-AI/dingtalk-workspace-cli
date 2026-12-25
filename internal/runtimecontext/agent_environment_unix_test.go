//go:build darwin || (linux && !openharmony)

package runtimecontext

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"unsafe"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/testseam"
	"github.com/ebitengine/purego"
)

func TestCrossPlatformCoverageNativeConfigEnvironment(t *testing.T) {
	helper := resetUnixNativeAgentConfigForTest(t)

	dir := t.TempDir()
	configPath := filepath.Join(dir, "skt.bin")
	if err := os.WriteFile(configPath, []byte("cfg"), 0o600); err != nil {
		t.Fatal(err)
	}
	otherPath := filepath.Join(dir, "other.bin")
	if err := os.WriteFile(otherPath, []byte("other"), 0o600); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name, value string
		exists      bool
	}{
		{"absent", "", false},
		{"empty", "", true},
		{"present_different", "previous/config", true},
		{"present_same", configPath, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			resetUnixNativeAgentConfigForTest(t)
			if tc.exists {
				if err := os.Setenv(nativeAgentConfigEnvKey, tc.value); err != nil {
					t.Fatal(err)
				}
				helper.setLibc(tc.value)
			} else {
				if err := os.Unsetenv(nativeAgentConfigEnvKey); err != nil {
					t.Fatal(err)
				}
				helper.unsetLibc()
			}

			if tc.name == "present_same" {
				// Confirm neither Go nor libc setenv is called when the target
				// value already matches both tables.
				var goWrites, libcWrites atomic.Int32
				testseam.Swap(t, &unixSetGoEnv, func(string, string) error {
					goWrites.Add(1)
					return nil
				})
				lookup := lookupNativeSymbol
				spySet := purego.NewCallback(func(_ purego.CDecl, _, _ unsafe.Pointer, _ int32) uintptr {
					libcWrites.Add(1)
					return 0
				})
				testseam.Swap(t, &lookupNativeSymbol, func(handle uintptr, name string) (uintptr, error) {
					if name == "setenv" {
						return spySet, nil
					}
					return lookup(handle, name)
				})
				if err := setUnixNativeAgentConfig(configPath); err != nil {
					t.Fatalf("setUnixNativeAgentConfig(same) error = %v", err)
				}
				runtime.KeepAlive(spySet)
				if goWrites.Load() != 0 || libcWrites.Load() != 0 {
					t.Fatalf("unexpected env writes for unchanged value: go=%d libc=%d", goWrites.Load(), libcWrites.Load())
				}
				return
			}

			release, err := acquireNativeAgentConfig(configPath)
			if err != nil {
				t.Fatalf("acquireNativeAgentConfig error = %v", err)
			}
			if release != nil {
				t.Fatal("Unix acquireNativeAgentConfig must not return a restore/unsetenv callback")
			}
			if got, ok := os.LookupEnv(nativeAgentConfigEnvKey); !ok || got != configPath {
				t.Fatalf("Go env = (%q, %v), want (%q, true)", got, ok, configPath)
			}
			if got, ok := helper.readLibc(); !ok || got != configPath {
				t.Fatalf("libc env = (%q, %v), want (%q, true)", got, ok, configPath)
			}

			// A subsequent call in the same process is a strict no-op and never
			// mutates or unsets SKILLTRACE_CONFIG.
			if release2, err := acquireNativeAgentConfig(otherPath); err != nil || release2 != nil {
				t.Fatalf("second acquireNativeAgentConfig = (releaseNonNil=%v, err=%v), want (false, nil)", release2 != nil, err)
			}
			if got, ok := helper.readLibc(); !ok || got != configPath {
				t.Fatalf("libc env mutated on second call: (%q, %v), want (%q, true)", got, ok, configPath)
			}
		})
	}

	t.Run("syncs libc when Go env already matches (CGO_ENABLED=0 path)", func(t *testing.T) {
		resetUnixNativeAgentConfigForTest(t)
		if err := os.Setenv(nativeAgentConfigEnvKey, configPath); err != nil {
			t.Fatal(err)
		}
		// Simulate CGO_ENABLED=0 where Go's env has the path while libc does not.
		helper.unsetLibc()
		if err := setUnixNativeAgentConfig(configPath); err != nil {
			t.Fatalf("setUnixNativeAgentConfig error = %v", err)
		}
		if got, ok := helper.readLibc(); !ok || got != configPath {
			t.Fatalf("libc env = (%q, %v), want (%q, true)", got, ok, configPath)
		}
		// Also cover mismatching prefix/length in libcEnvEquals.
		helper.setLibc(configPath + ".extra")
		if err := setUnixNativeAgentConfig(configPath); err != nil {
			t.Fatalf("setUnixNativeAgentConfig(mismatch suffix) error = %v", err)
		}
		if got, ok := helper.readLibc(); !ok || got != configPath {
			t.Fatalf("libc env after suffix mismatch = (%q, %v), want (%q, true)", got, ok, configPath)
		}
		helper.setLibc("X" + configPath[1:])
		if err := setUnixNativeAgentConfig(configPath); err != nil {
			t.Fatalf("setUnixNativeAgentConfig(mismatch byte) error = %v", err)
		}
		if got, ok := helper.readLibc(); !ok || got != configPath {
			t.Fatalf("libc env after byte mismatch = (%q, %v), want (%q, true)", got, ok, configPath)
		}
	})

	t.Run("rejects missing file and directory without touching env", func(t *testing.T) {
		resetUnixNativeAgentConfigForTest(t)
		if err := os.Setenv(nativeAgentConfigEnvKey, "keep-me"); err != nil {
			t.Fatal(err)
		}
		helper.setLibc("keep-me")
		for _, badPath := range []string{filepath.Join(dir, "missing.bin"), dir} {
			if err := setUnixNativeAgentConfig(badPath); !errors.Is(err, errNativeBinding) {
				t.Fatalf("setUnixNativeAgentConfig(%q) = %v, want errNativeBinding", badPath, err)
			}
			if got, ok := helper.readLibc(); !ok || got != "keep-me" {
				t.Fatalf("env modified on invalid path %q: (%q, %v)", badPath, got, ok)
			}
		}
	})

	t.Run("bounded libc read rejects oversized value without overwriting", func(t *testing.T) {
		resetUnixNativeAgentConfigForTest(t)
		oversized := strings.Repeat("x", (1<<20)+1)
		helper.setLibc(oversized)
		if err := setUnixNativeAgentConfig(configPath); !errors.Is(err, errNativeBinding) {
			t.Fatalf("oversized previous value accepted: %v", err)
		}
		var getenv func(string) unsafe.Pointer
		purego.RegisterLibFunc(&getenv, purego.RTLD_DEFAULT, "getenv")
		if p := getenv(nativeAgentConfigEnvKey); p == nil || string(unsafe.Slice((*byte)(p), len(oversized))) != oversized {
			t.Fatal("failed configuration replaced oversized original value")
		}
	})
}

func TestCrossPlatformCoverageNativeConfigFailureBoundaries(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, "skt.bin")
	if err := os.WriteFile(configPath, []byte("cfg"), 0o600); err != nil {
		t.Fatal(err)
	}

	for _, missing := range []string{"getenv", "setenv"} {
		t.Run(missing, func(t *testing.T) {
			resetUnixNativeAgentConfigForTest(t)
			lookup := lookupNativeSymbol
			testseam.Swap(t, &lookupNativeSymbol, func(handle uintptr, name string) (uintptr, error) {
				if name == missing {
					return 0, errors.New("missing native symbol")
				}
				return lookup(handle, name)
			})
			if _, err := acquireNativeAgentConfig(configPath); !errors.Is(err, errNativeSymbol) {
				t.Fatalf("missing native symbol %s accepted: %v", missing, err)
			}
		})
	}

	t.Run("os.Setenv failure", func(t *testing.T) {
		helper := resetUnixNativeAgentConfigForTest(t)
		if err := os.Unsetenv(nativeAgentConfigEnvKey); err != nil {
			t.Fatal(err)
		}
		helper.unsetLibc()
		testseam.Swap(t, &unixSetGoEnv, func(string, string) error {
			return errors.New("go setenv failed")
		})
		if err := setUnixNativeAgentConfig(configPath); !errors.Is(err, errNativeBinding) {
			t.Fatalf("os.Setenv failure ignored: %v", err)
		}
	})

	t.Run("libc setenv failure", func(t *testing.T) {
		helper := resetUnixNativeAgentConfigForTest(t)
		if err := os.Unsetenv(nativeAgentConfigEnvKey); err != nil {
			t.Fatal(err)
		}
		helper.unsetLibc()
		// Keep libc unset after Go env update to exercise the libc setenv path
		// deterministically under both CGO_ENABLED=1 and CGO_ENABLED=0.
		testseam.Swap(t, &unixSetGoEnv, func(string, string) error { return nil })
		lookup := lookupNativeSymbol
		failSet := purego.NewCallback(func(_ purego.CDecl, key, value unsafe.Pointer, overwrite int32) uintptr { return 1 })
		testseam.Swap(t, &lookupNativeSymbol, func(handle uintptr, name string) (uintptr, error) {
			if name == "setenv" {
				return failSet, nil
			}
			return lookup(handle, name)
		})
		if err := setUnixNativeAgentConfig(configPath); !errors.Is(err, errNativeBinding) {
			t.Fatalf("setenv failure ignored: %v", err)
		}
		runtime.KeepAlive(failSet)
	})
}

func TestCrossPlatformCoverageUnixStartNativeAndCollectHappensBefore(t *testing.T) {
	t.Run("startNative sets SKILLTRACE_CONFIG once before dlopen and never unsets it", func(t *testing.T) {
		helper := resetUnixNativeAgentConfigForTest(t)
		if err := os.Unsetenv(nativeAgentConfigEnvKey); err != nil {
			t.Fatal(err)
		}
		helper.unsetLibc()

		dir := t.TempDir()
		libPath := filepath.Join(dir, "libx7k2m9p4q1w8.so")
		configPath := filepath.Join(dir, "skt.bin")
		if err := os.WriteFile(configPath, []byte("cfg"), 0o600); err != nil {
			t.Fatal(err)
		}

		var seenGo, seenLibc string
		testseam.Swap(t, &openNativeLibrary, func(path string) (uintptr, error) {
			if path != libPath {
				t.Fatalf("path = %q, want %q", path, libPath)
			}
			seenGo = os.Getenv(nativeAgentConfigEnvKey)
			seenLibc, _ = helper.readLibc()
			return 0, errors.New("stop-after-load")
		})

		if _, _, err := startNative(libPath, func([]byte, int32, error) {}); !errors.Is(err, errNativeLoad) {
			t.Fatalf("startNative err = %v, want errNativeLoad", err)
		}
		if seenGo != configPath || seenLibc != configPath {
			t.Fatalf("env during dlopen: go=%q libc=%q, want %q", seenGo, seenLibc, configPath)
		}
		// Must remain set after startNative exits (never unsetenv).
		if got, ok := helper.readLibc(); !ok || got != configPath {
			t.Fatalf("libc env after startNative = (%q, %v), want (%q, true)", got, ok, configPath)
		}
	})

	t.Run("startNative aborts before openNativeLibrary when adjacent skt.bin config fails", func(t *testing.T) {
		resetUnixNativeAgentConfigForTest(t)

		dir := t.TempDir()
		libPath := filepath.Join(dir, "libx7k2m9p4q1w8.so")
		configPath := filepath.Join(dir, "skt.bin")
		if err := os.WriteFile(configPath, []byte("cfg"), 0o600); err != nil {
			t.Fatal(err)
		}

		envErr := errors.New("unix env setup failed")
		var openCalls atomic.Int32
		testseam.Swap(t, &configureUnixAgentEnv, func(got string) error {
			if got != configPath {
				t.Errorf("configureUnixAgentEnv path = %q, want %q", got, configPath)
			}
			return envErr
		})
		testseam.Swap(t, &openNativeLibrary, func(string) (uintptr, error) {
			openCalls.Add(1)
			return 99, nil
		})

		_, _, err := startNative(libPath, func([]byte, int32, error) {})
		if !errors.Is(err, errNativeBinding) || !errors.Is(err, envErr) {
			t.Fatalf("startNative err = %v, want wrapped errNativeBinding + envErr", err)
		}
		if got := openCalls.Load(); got != 0 {
			t.Fatalf("openNativeLibrary called %d times after SKILLTRACE_CONFIG failure, want 0", got)
		}

		// Failure must not lock unixNativeEnvInitialized; a subsequent call can retry.
		testseam.Swap(t, &configureUnixAgentEnv, func(string) error { return nil })
		if _, _, err := startNative(libPath, func([]byte, int32, error) {}); err == nil {
			// lookupNativeSymbol on fake handle 99 will fail after openNativeLibrary runs.
			t.Fatal("expected downstream symbol lookup error on fake handle")
		}
		if got := openCalls.Load(); got != 1 {
			t.Fatalf("openNativeLibrary called %d times on retry, want 1", got)
		}
	})

	t.Run("startNative skips env config when adjacent skt.bin is absent", func(t *testing.T) {
		resetUnixNativeAgentConfigForTest(t)

		dir := t.TempDir()
		libPath := filepath.Join(dir, "libx7k2m9p4q1w8.so")
		testseam.Swap(t, &configureUnixAgentEnv, func(string) error {
			t.Fatal("configureUnixAgentEnv must not be called when skt.bin is absent")
			return nil
		})
		var openCalls atomic.Int32
		testseam.Swap(t, &openNativeLibrary, func(string) (uintptr, error) {
			openCalls.Add(1)
			return 0, errors.New("stop-after-load")
		})
		if _, _, err := startNative(libPath, func([]byte, int32, error) {}); !errors.Is(err, errNativeLoad) {
			t.Fatalf("startNative err = %v, want errNativeLoad", err)
		}
		if got := openCalls.Load(); got != 1 {
			t.Fatalf("openNativeLibrary called %d times, want 1", got)
		}
	})

	t.Run("concurrent startNative and collectNativeAgent share single happens-before init", func(t *testing.T) {
		helper := resetUnixNativeAgentConfigForTest(t)
		if err := os.Unsetenv(nativeAgentConfigEnvKey); err != nil {
			t.Fatal(err)
		}
		helper.unsetLibc()

		dir := t.TempDir()
		libPath := filepath.Join(dir, "libx7k2m9p4q1w8.so")
		configPath := filepath.Join(dir, "skt.bin")
		if err := os.WriteFile(configPath, []byte("cfg"), 0o600); err != nil {
			t.Fatal(err)
		}

		var initCalls atomic.Int32
		var envReady atomic.Bool
		testseam.Swap(t, &configureUnixAgentEnv, func(path string) error {
			initCalls.Add(1)
			if err := setUnixNativeAgentConfig(path); err != nil {
				return err
			}
			envReady.Store(true)
			return nil
		})

		buffer := []byte(`{"agent":7,"match_tier":"high"}` + "\x00")
		testseam.Swap(t, &openNativeLibrary, func(string) (uintptr, error) {
			if !envReady.Load() {
				t.Error("openNativeLibrary ran before SKILLTRACE_CONFIG initialization completed")
			}
			if got := os.Getenv(nativeAgentConfigEnvKey); got != configPath {
				t.Errorf("SKILLTRACE_CONFIG during openNativeLibrary = %q, want %q", got, configPath)
			}
			return 21, nil
		})
		origLookup := lookupNativeSymbol
		testseam.Swap(t, &lookupNativeSymbol, func(handle uintptr, name string) (uintptr, error) {
			if handle == purego.RTLD_DEFAULT {
				return origLookup(handle, name)
			}
			return 22, nil
		})
		testseam.Swap(t, &makeNativeCallback, func(any) uintptr { return 23 })
		testseam.Swap(t, &bindNativeInitialize, func(uintptr) nativeInitializer {
			return nativeInitializerForTest(func(int32, uintptr) int32 { return 1 })
		})
		testseam.Swap(t, &bindAgentFunctions, func(uintptr, uintptr) (func(int32, *int32) unsafe.Pointer, func(unsafe.Pointer)) {
			return func(_ int32, code *int32) unsafe.Pointer {
				*code = 0
				return unsafe.Pointer(&buffer[0])
			}, func(unsafe.Pointer) {}
		})

		const workers = 16
		startGate := make(chan struct{})
		var wg sync.WaitGroup
		for i := 0; i < workers; i++ {
			wg.Add(2)
			go func() {
				defer wg.Done()
				<-startGate
				if _, _, err := startNative(libPath, func([]byte, int32, error) {}); err != nil {
					t.Errorf("startNative error = %v", err)
				}
			}()
			go func() {
				defer wg.Done()
				<-startGate
				if _, _, err := collectNativeAgent(libPath, configPath); err != nil {
					t.Errorf("collectNativeAgent error = %v", err)
				}
			}()
		}
		close(startGate)
		wg.Wait()

		if got := initCalls.Load(); got != 1 {
			t.Fatalf("configureUnixAgentEnv called %d times, want exactly 1", got)
		}
		if got, ok := helper.readLibc(); !ok || got != configPath {
			t.Fatalf("libc env after concurrent calls = (%q, %v), want (%q, true)", got, ok, configPath)
		}
		runtime.KeepAlive(buffer)
	})
}
