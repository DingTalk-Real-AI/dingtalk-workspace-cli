//go:build darwin || windows || (linux && !openharmony)

package runtimecontext

import (
	"fmt"
	"runtime"
	"sync"
	"unsafe"
)

const (
	agentInfoSymbol     = "r7Qk3Wzp"
	freeAgentInfoSymbol = "m2Xt9Bvn"
)

var (
	nativeEnvironmentMu       sync.Mutex
	nativeEnvironmentCond     = sync.NewCond(&nativeEnvironmentMu)
	nativeEnvironmentActive   int
	nativeEnvironmentConfig   string
	nativeEnvironmentRestore  func()
	bindAgentFunctions        = bindNativeAgent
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

func collectNativeAgent(path, config string) (raw []byte, code int32, err error) {
	defer func() {
		if recover() != nil {
			err = errNativeBinding
		}
	}()
	release, err := acquireNativeAgentConfig(config)
	if err != nil {
		return nil, 0, err
	}
	defer release()
	handle, err := openNativeLibrary(path)
	if err != nil {
		return nil, 0, fmt.Errorf("%w", errNativeLoad)
	}
	getSymbol, err := lookupNativeSymbol(handle, agentInfoSymbol)
	if err != nil {
		return nil, 0, fmt.Errorf("%w", errNativeSymbol)
	}
	freeSymbol, err := lookupNativeSymbol(handle, freeAgentInfoSymbol)
	if err != nil {
		return nil, 0, fmt.Errorf("%w", errNativeSymbol)
	}
	get, free := bindAgentFunctions(getSymbol, freeSymbol)
	pointer := get(0, &code)
	runtime.KeepAlive(&code)
	if pointer == nil {
		return nil, code, nil
	}
	// Installed before copying/parsing: every non-NULL allocation is freed once,
	// including malformed/oversized results and results arriving after timeout.
	defer free(pointer)
	raw, err = copyAgentCString(pointer)
	return raw, code, err
}

func copyAgentCString(pointer unsafe.Pointer) ([]byte, error) {
	if pointer == nil {
		return nil, nil
	}
	for i := 0; i <= MaxAgentJSONBytes; i++ {
		if *(*byte)(unsafe.Add(pointer, i)) == 0 {
			raw := make([]byte, i)
			copy(raw, unsafe.Slice((*byte)(pointer), i))
			return raw, nil
		}
	}
	return nil, errAgentTooLarge
}
