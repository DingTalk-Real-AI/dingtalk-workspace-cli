//go:build windows

package runtimecontext

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"unsafe"

	"github.com/ebitengine/purego"
	"golang.org/x/sys/windows"
)

const initSymbol = "k9Xm2pQv"

type nativeInitializer func(int32, uintptr) int32
type nativeCallbackFunc func(unsafe.Pointer, int32) uintptr

var (
	openNativeLibrary = func(path string) (uintptr, error) {
		return sharedNativeLibrary(path, func(path string) (uintptr, error) {
			handle, err := windows.LoadLibrary(path)
			return uintptr(handle), err
		})
	}
	lookupNativeSymbol = func(handle uintptr, name string) (uintptr, error) {
		return windows.GetProcAddress(windows.Handle(handle), name)
	}
	makeNativeCallback   = purego.NewCallback
	bindNativeInitialize = func(symbol uintptr) nativeInitializer {
		var initialize nativeInitializer
		purego.RegisterFunc(&initialize, symbol)
		return initialize
	}

	nativeEnvironmentMu       sync.Mutex
	nativeEnvironmentCond     = sync.NewCond(&nativeEnvironmentMu)
	nativeEnvironmentActive   int
	nativeEnvironmentConfig   string
	nativeEnvironmentRestore  func()
	configureAgentEnvironment = setNativeAgentConfig
)

// acquireNativeAgentConfig reference-counts SKILLTRACE_CONFIG for concurrent
// callers targeting the same config path (e.g. UMID LoadLibrary and Agent
// collection on Windows) without holding the mutex across blocking native
// calls. Callers with a different config path wait until active callers drain.
func acquireNativeAgentConfig(config string) (func(), error) {
	nativeEnvironmentMu.Lock()
	defer nativeEnvironmentMu.Unlock()
	for nativeEnvironmentActive > 0 && nativeEnvironmentConfig != config {
		nativeEnvironmentCond.Wait()
	}
	if nativeEnvironmentActive == 0 {
		restore, err := configureAgentEnvironment(config)
		if err != nil {
			return nil, err
		}
		nativeEnvironmentConfig = config
		nativeEnvironmentRestore = restore
	}
	nativeEnvironmentActive++

	var releaseOnce sync.Once
	return func() {
		releaseOnce.Do(func() {
			nativeEnvironmentMu.Lock()
			defer nativeEnvironmentMu.Unlock()
			nativeEnvironmentActive--
			if nativeEnvironmentActive == 0 {
				restore := nativeEnvironmentRestore
				nativeEnvironmentConfig = ""
				nativeEnvironmentRestore = nil
				if restore != nil {
					restore()
				}
				nativeEnvironmentCond.Broadcast()
			}
		})
	}, nil
}

func openWindowsNativeLibrary(path string) (uintptr, error) {
	config := filepath.Join(filepath.Dir(path), "skt.bin")
	if info, err := os.Stat(config); err == nil && info.Mode().IsRegular() {
		if release, err := acquireNativeAgentConfig(config); err == nil {
			defer release()
		}
	}
	return openNativeLibrary(path)
}

func startNative(path string, callback func([]byte, int32, error)) (session nativeSession, accepted int32, err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			err = fmt.Errorf("%w: %v", errNativeBinding, recovered)
		}
	}()
	handle, err := openWindowsNativeLibrary(path)
	if err != nil {
		return nativeSession{}, 0, fmt.Errorf("%w: %v", errNativeLoad, err)
	}
	session.handle = handle
	symbol, err := lookupNativeSymbol(handle, initSymbol)
	if err != nil {
		return session, 0, fmt.Errorf("%w: %v", errNativeSymbol, err)
	}
	callbackPointer := makeNativeCallback(nativeCallbackFunc(func(token unsafe.Pointer, code int32) uintptr {
		raw, copyErr := copyCString(token)
		callback(raw, code, copyErr)
		return 0
	}))
	session.callback = callbackPointer
	initialize := bindNativeInitialize(symbol)
	accepted = initialize(initializationEnvironment, callbackPointer)
	return session, accepted, nil
}

func bindNativeAgent(getSymbol, freeSymbol uintptr) (func(int32, *int32) unsafe.Pointer, func(unsafe.Pointer)) {
	var get func(int32, *int32) unsafe.Pointer
	var free func(unsafe.Pointer)
	purego.RegisterFunc(&get, getSymbol)
	purego.RegisterFunc(&free, freeSymbol)
	return get, free
}

// On Windows os.Setenv uses the native SetEnvironmentVariableW API.
// Set it before LoadLibrary so the SDK private CRT sees it at initialization.
func setNativeAgentConfig(path string) (func(), error) {
	const key = "SKILLTRACE_CONFIG"
	previous, exists := os.LookupEnv(key)
	if err := os.Setenv(key, path); err != nil {
		return nil, err
	}
	return func() {
		if exists {
			_ = os.Setenv(key, previous)
		} else {
			_ = os.Unsetenv(key)
		}
	}, nil
}
