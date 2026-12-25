//go:build darwin || (linux && !openharmony)

package runtimecontext

import (
	"os"
	"testing"
	"unsafe"

	"github.com/ebitengine/purego"
)

func nativeInitializerForTest(call func(int32, uintptr) int32) nativeInitializer {
	return func(_ purego.CDecl, environment int32, callback uintptr) int32 {
		return call(environment, callback)
	}
}

func invokeNativeCallbackForTest(callback any, pointer unsafe.Pointer, code int32) uintptr {
	return callback.(nativeCallbackFunc)(purego.CDecl{}, pointer, code)
}

func agentCallbacksForTest(get func(int32, *int32) uintptr, free func(unsafe.Pointer) uintptr) (uintptr, uintptr) {
	return purego.NewCallback(func(_ purego.CDecl, full int32, code *int32) uintptr { return get(full, code) }),
		purego.NewCallback(func(_ purego.CDecl, pointer unsafe.Pointer) uintptr { return free(pointer) })
}

type unixEnvTestHelper struct {
	readLibc  func() (string, bool)
	setLibc   func(string)
	unsetLibc func()
}

// resetUnixNativeAgentConfigForTest isolates process-scoped SKILLTRACE_CONFIG
// initialization state and restores both Go and libc environment tables on
// cleanup without importing testing or unsetenv into production code.
func resetUnixNativeAgentConfigForTest(t *testing.T) unixEnvTestHelper {
	t.Helper()

	var getenv func(string) unsafe.Pointer
	var setenv func(string, string, int32) int32
	var unsetenv func(string) int32
	purego.RegisterLibFunc(&getenv, purego.RTLD_DEFAULT, "getenv")
	purego.RegisterLibFunc(&setenv, purego.RTLD_DEFAULT, "setenv")
	purego.RegisterLibFunc(&unsetenv, purego.RTLD_DEFAULT, "unsetenv")

	readLibc := func() (string, bool) {
		pointer := getenv(nativeAgentConfigEnvKey)
		if pointer == nil {
			return "", false
		}
		for n := 0; n <= 1<<20; n++ {
			if *(*byte)(unsafe.Add(pointer, n)) == 0 {
				return string(unsafe.Slice((*byte)(pointer), n)), true
			}
		}
		t.Fatal("unbounded native environment")
		return "", false
	}
	setLibc := func(value string) {
		if setenv(nativeAgentConfigEnvKey, value, 1) != 0 {
			t.Fatalf("libc setenv(%s) failed", nativeAgentConfigEnvKey)
		}
	}
	unsetLibc := func() {
		if unsetenv(nativeAgentConfigEnvKey) != 0 {
			t.Fatalf("libc unsetenv(%s) failed", nativeAgentConfigEnvKey)
		}
	}

	origGo, origGoExists := os.LookupEnv(nativeAgentConfigEnvKey)
	origLibc, origLibcExists := readLibc()

	resetState := func() {
		unixNativeEnvMu.Lock()
		unixNativeEnvInitialized = false
		unixNativeEnvMu.Unlock()
	}
	resetState()

	t.Cleanup(func() {
		resetState()
		if origGoExists {
			_ = os.Setenv(nativeAgentConfigEnvKey, origGo)
		} else {
			_ = os.Unsetenv(nativeAgentConfigEnvKey)
		}
		if origLibcExists {
			_ = setenv(nativeAgentConfigEnvKey, origLibc, 1)
		} else {
			_ = unsetenv(nativeAgentConfigEnvKey)
		}
	})

	return unixEnvTestHelper{
		readLibc:  readLibc,
		setLibc:   setLibc,
		unsetLibc: unsetLibc,
	}
}
