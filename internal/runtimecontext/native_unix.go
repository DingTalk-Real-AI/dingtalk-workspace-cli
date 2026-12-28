//go:build darwin || (linux && !openharmony)

package runtimecontext

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"unsafe"

	"github.com/ebitengine/purego"
)

const (
	initSymbol              = "k9Xm2pQv"
	nativeAgentConfigEnvKey = "SKILLTRACE_CONFIG"
)

type nativeInitializer func(purego.CDecl, int32, uintptr) int32
type nativeCallbackFunc func(purego.CDecl, unsafe.Pointer, int32) uintptr

var (
	openNativeLibrary = func(path string) (uintptr, error) {
		return sharedNativeLibrary(path, func(path string) (uintptr, error) {
			return purego.Dlopen(path, purego.RTLD_NOW|purego.RTLD_LOCAL)
		})
	}
	lookupNativeSymbol   = purego.Dlsym
	makeNativeCallback   = purego.NewCallback
	bindNativeInitialize = func(symbol uintptr) nativeInitializer {
		var initialize nativeInitializer
		purego.RegisterFunc(&initialize, symbol)
		return initialize
	}

	unixNativeEnvMu          sync.Mutex
	unixNativeEnvInitialized bool
	unixSetGoEnv             = os.Setenv
	configureUnixAgentEnv    = setUnixNativeAgentConfig
)

// ensureUnixNativeAgentConfig initializes SKILLTRACE_CONFIG at most once per
// process under a shared mutex before any native library load or background
// C++ thread starts, and never unsets it during process execution.
func ensureUnixNativeAgentConfig(config string) error {
	unixNativeEnvMu.Lock()
	defer unixNativeEnvMu.Unlock()
	if unixNativeEnvInitialized {
		return nil
	}
	if err := configureUnixAgentEnv(config); err != nil {
		return err
	}
	unixNativeEnvInitialized = true
	return nil
}

func prepareUnixNativeAgentConfig(libraryPath string) error {
	config := filepath.Join(filepath.Dir(libraryPath), "skt.bin")
	if info, err := os.Stat(config); err == nil && info.Mode().IsRegular() {
		return ensureUnixNativeAgentConfig(config)
	}
	return nil
}

func acquireNativeAgentConfig(config string) (func(), error) {
	if err := ensureUnixNativeAgentConfig(config); err != nil {
		return nil, err
	}
	return nil, nil
}

func startNative(path string, callback func([]byte, int32, error)) (session nativeSession, accepted int32, err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			err = fmt.Errorf("%w: %v", errNativeBinding, recovered)
		}
	}()
	if err := prepareUnixNativeAgentConfig(path); err != nil {
		return nativeSession{}, 0, fmt.Errorf("%w: %w", errNativeBinding, err)
	}
	handle, err := openNativeLibrary(path)
	if err != nil {
		return nativeSession{}, 0, fmt.Errorf("%w: %v", errNativeLoad, err)
	}
	session.handle = handle
	symbol, err := lookupNativeSymbol(handle, initSymbol)
	if err != nil {
		return session, 0, fmt.Errorf("%w: %v", errNativeSymbol, err)
	}
	callbackPointer := makeNativeCallback(nativeCallbackFunc(func(_ purego.CDecl, token unsafe.Pointer, code int32) uintptr {
		raw, copyErr := copyCString(token)
		callback(raw, code, copyErr)
		return 0
	}))
	session.callback = callbackPointer
	initialize := bindNativeInitialize(symbol)
	accepted = initialize(purego.CDecl{}, initializationEnvironment, callbackPointer)
	return session, accepted, nil
}

func bindNativeAgent(getSymbol, freeSymbol uintptr) (func(int32, *int32) unsafe.Pointer, func(unsafe.Pointer)) {
	var get func(purego.CDecl, int32, *int32) unsafe.Pointer
	var free func(purego.CDecl, unsafe.Pointer)
	purego.RegisterFunc(&get, getSymbol)
	purego.RegisterFunc(&free, freeSymbol)
	return func(full int32, code *int32) unsafe.Pointer { return get(purego.CDecl{}, full, code) },
		func(pointer unsafe.Pointer) { free(purego.CDecl{}, pointer) }
}

func checkUnixNativeEnvBounded(getenv func(purego.CDecl, string) unsafe.Pointer, key string) error {
	pointer := getenv(purego.CDecl{}, key)
	if pointer == nil {
		return nil
	}
	for i := 0; ; i++ {
		if *(*byte)(unsafe.Add(pointer, i)) == 0 {
			return nil
		}
		if i >= 1<<20 {
			return errNativeBinding
		}
	}
}

func libcEnvEquals(getenv func(purego.CDecl, string) unsafe.Pointer, key, want string) bool {
	pointer := getenv(purego.CDecl{}, key)
	if pointer == nil {
		return false
	}
	for i := 0; i < len(want); i++ {
		if *(*byte)(unsafe.Add(pointer, i)) != want[i] {
			return false
		}
	}
	return *(*byte)(unsafe.Add(pointer, len(want))) == 0
}

// setUnixNativeAgentConfig writes SKILLTRACE_CONFIG once when the target
// config file exists and either Go's environment or libc's environ differs.
// Updating both keeps CGO_ENABLED=1 and CGO_ENABLED=0 binaries consistent
// without ever calling unsetenv during runtime.
func setUnixNativeAgentConfig(path string) error {
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return errNativeBinding
	}
	var getenv func(purego.CDecl, string) unsafe.Pointer
	var setenv func(purego.CDecl, string, string, int32) int32
	for _, binding := range []struct {
		name string
		fn   any
	}{
		{"getenv", &getenv}, {"setenv", &setenv},
	} {
		symbol, err := lookupNativeSymbol(purego.RTLD_DEFAULT, binding.name)
		if err != nil {
			return errNativeSymbol
		}
		purego.RegisterFunc(binding.fn, symbol)
	}
	if err := checkUnixNativeEnvBounded(getenv, nativeAgentConfigEnvKey); err != nil {
		return err
	}
	if goValue, goExists := os.LookupEnv(nativeAgentConfigEnvKey); !goExists || goValue != path {
		if err := unixSetGoEnv(nativeAgentConfigEnvKey, path); err != nil {
			return errNativeBinding
		}
	}
	if !libcEnvEquals(getenv, nativeAgentConfigEnvKey, path) {
		if setenv(purego.CDecl{}, nativeAgentConfigEnvKey, path, 1) != 0 {
			return errNativeBinding
		}
	}
	return nil
}
