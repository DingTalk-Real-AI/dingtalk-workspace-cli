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

//go:build darwin

package keychain

import (
	"bytes"
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/testseam"
	keyringpkg "github.com/zalando/go-keyring"
)

func TestCrossPlatformCoverageDarwinDEKCacheReuseAndIsolation(t *testing.T) {
	resetSystemDEKCache()
	t.Cleanup(resetSystemDEKCache)

	root1 := t.TempDir()
	root2 := t.TempDir()
	t.Setenv(StorageDirEnv, root1)
	t.Setenv(DisableKeychainEnv, "")

	defaultKeychainPath := filepath.Join(t.TempDir(), "login.keychain-db")
	if err := os.WriteFile(defaultKeychainPath, nil, 0600); err != nil {
		t.Fatalf("WriteFile(default keychain) error = %v", err)
	}

	dekA := bytes.Repeat([]byte{0x1a}, dekBytes)
	dekB := bytes.Repeat([]byte{0x2b}, dekBytes)

	var defaultCalls atomic.Int32
	var getCalls atomic.Int32
	var setCalls atomic.Int32

	testseam.Swap(t, &readDefaultKeychain, func() ([]byte, error) {
		defaultCalls.Add(1)
		return []byte("\"" + defaultKeychainPath + "\"\n"), nil
	})
	testseam.Swap(t, &keyringGet, func(service, account string) (string, error) {
		getCalls.Add(1)
		if service == "svc-b" {
			return base64.StdEncoding.EncodeToString(dekB), nil
		}
		return base64.StdEncoding.EncodeToString(dekA), nil
	})
	testseam.Swap(t, &keyringSet, func(string, string, string) error {
		setCalls.Add(1)
		return errors.New("unexpected keyring.Set")
	})

	// Seed multiple ciphertexts under svc-a and verify repeated Get hits cache.
	dirA := StorageDir("svc-a")
	if err := os.MkdirAll(dirA, 0700); err != nil {
		t.Fatalf("MkdirAll() error = %v", err)
	}
	for _, tc := range []struct {
		account string
		value   string
	}{
		{AccountToken, "token-legacy"},
		{AccountToken + ":corp-1", "token-corp-1"},
		{"appsecret_demo", "secret-demo"},
	} {
		ct, err := encryptData(tc.value, dekA)
		if err != nil {
			t.Fatalf("encryptData(%q) error = %v", tc.account, err)
		}
		if err := os.WriteFile(filepath.Join(dirA, safeFileName(tc.account)), ct, 0600); err != nil {
			t.Fatalf("WriteFile(%q) error = %v", tc.account, err)
		}
	}

	for i := 0; i < 3; i++ {
		for _, tc := range []struct {
			account string
			want    string
		}{
			{AccountToken, "token-legacy"},
			{AccountToken + ":corp-1", "token-corp-1"},
			{"appsecret_demo", "secret-demo"},
		} {
			got, err := Get("svc-a", tc.account)
			if err != nil || got != tc.want {
				t.Fatalf("Get(%q) iter %d = %q, %v; want %q", tc.account, i, got, err, tc.want)
			}
		}
	}
	if defaultCalls.Load() != 1 || getCalls.Load() != 1 {
		t.Fatalf("9 reads made default=%d get=%d calls, want 1 and 1", defaultCalls.Load(), getCalls.Load())
	}

	// Verify returned key is a defensive copy: mutating it must not poison cache.
	keyCopy, err := getSystemDEKReadOnly("svc-a")
	if err != nil || !bytes.Equal(keyCopy, dekA) {
		t.Fatalf("getSystemDEKReadOnly(svc-a) = %x, %v", keyCopy, err)
	}
	keyCopy[0] ^= 0xff
	keyAgain, err := getSystemDEKReadOnly("svc-a")
	if err != nil || !bytes.Equal(keyAgain, dekA) {
		t.Fatalf("cached key mutated after caller modified slice: got %x, want %x", keyAgain, dekA)
	}
	if defaultCalls.Load() != 1 || getCalls.Load() != 1 {
		t.Fatalf("defensive copy check caused extra calls: default=%d get=%d", defaultCalls.Load(), getCalls.Load())
	}

	// Service isolation: svc-b must miss independently and return dekB.
	gotB, err := getSystemDEKReadOnly("svc-b")
	if err != nil || !bytes.Equal(gotB, dekB) {
		t.Fatalf("getSystemDEKReadOnly(svc-b) = %x, %v; want %x", gotB, err, dekB)
	}
	if defaultCalls.Load() != 2 || getCalls.Load() != 2 {
		t.Fatalf("service isolation calls: default=%d get=%d, want 2 and 2", defaultCalls.Load(), getCalls.Load())
	}

	// StorageDir isolation: changing DWS_KEYCHAIN_DIR must miss independently.
	t.Setenv(StorageDirEnv, root2)
	gotA2, err := getSystemDEKReadOnly("svc-a")
	if err != nil || !bytes.Equal(gotA2, dekA) {
		t.Fatalf("getSystemDEKReadOnly(svc-a, root2) = %x, %v", gotA2, err)
	}
	if defaultCalls.Load() != 3 || getCalls.Load() != 3 {
		t.Fatalf("storageDir isolation calls: default=%d get=%d, want 3 and 3", defaultCalls.Load(), getCalls.Load())
	}

	// DisableKeychainEnv bypasses system DEK cache completely.
	t.Setenv(DisableKeychainEnv, "1")
	if err := Set("svc-a", AccountToken, "file-mode-value"); err != nil {
		t.Fatalf("Set(file mode) error = %v", err)
	}
	if got, err := Get("svc-a", AccountToken); err != nil || got != "file-mode-value" {
		t.Fatalf("Get(file mode) = %q, %v", got, err)
	}
	if defaultCalls.Load() != 3 || getCalls.Load() != 3 || setCalls.Load() != 0 {
		t.Fatalf("file mode touched system keychain: default=%d get=%d set=%d", defaultCalls.Load(), getCalls.Load(), setCalls.Load())
	}
}

func TestCrossPlatformCoverageDarwinDEKCacheSingleflightAndFailureNotCached(t *testing.T) {
	resetSystemDEKCache()
	t.Cleanup(resetSystemDEKCache)

	t.Setenv(StorageDirEnv, t.TempDir())
	t.Setenv(DisableKeychainEnv, "")

	defaultKeychainPath := filepath.Join(t.TempDir(), "login.keychain-db")
	if err := os.WriteFile(defaultKeychainPath, nil, 0600); err != nil {
		t.Fatalf("WriteFile(default keychain) error = %v", err)
	}

	wantDEK := bytes.Repeat([]byte{0x4c}, dekBytes)
	encoded := base64.StdEncoding.EncodeToString(wantDEK)

	var defaultCalls atomic.Int32
	var getCalls atomic.Int32
	started := make(chan struct{})
	release := make(chan struct{})

	testseam.Swap(t, &readDefaultKeychain, func() ([]byte, error) {
		defaultCalls.Add(1)
		return []byte("\"" + defaultKeychainPath + "\"\n"), nil
	})
	testseam.Swap(t, &keyringGet, func(string, string) (string, error) {
		if getCalls.Add(1) == 1 {
			close(started)
			<-release
		}
		return encoded, nil
	})

	const workers = 10
	var wg sync.WaitGroup
	results := make([][]byte, workers)
	errs := make([]error, workers)
	wg.Add(workers)
	for i := 0; i < workers; i++ {
		idx := i
		go func() {
			defer wg.Done()
			key, err := getSystemDEKReadOnly("svc-concurrent")
			if key != nil {
				// Mutate own copy to assert no shared backing array under -race.
				cp := append([]byte(nil), key...)
				key[0] ^= byte(idx + 1)
				results[idx] = cp
			}
			errs[idx] = err
		}()
	}

	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for singleflight leader to enter keyringGet")
	}
	// Give sibling goroutines time to join the in-flight call.
	time.Sleep(15 * time.Millisecond)
	close(release)
	wg.Wait()

	for i := 0; i < workers; i++ {
		if errs[i] != nil || !bytes.Equal(results[i], wantDEK) {
			t.Fatalf("worker %d got %x, %v; want %x", i, results[i], errs[i], wantDEK)
		}
	}
	if defaultCalls.Load() != 1 || getCalls.Load() != 1 {
		t.Fatalf("singleflight calls: default=%d get=%d, want 1 and 1", defaultCalls.Load(), getCalls.Load())
	}

	// Concurrent failure is coalesced, NOT cached, and subsequent call retries and succeeds.
	errStarted := make(chan struct{})
	errRelease := make(chan struct{})
	var failCalls atomic.Int32
	testseam.Swap(t, &keyringGet, func(string, string) (string, error) {
		n := failCalls.Add(1)
		if n == 1 {
			close(errStarted)
			<-errRelease
			return "", keyringpkg.ErrNotFound
		}
		return encoded, nil
	})

	var errWG sync.WaitGroup
	failErrs := make([]error, 2)
	errWG.Add(2)
	for i := 0; i < 2; i++ {
		idx := i
		go func() {
			defer errWG.Done()
			_, failErrs[idx] = getSystemDEKReadOnly("svc-retry")
		}()
	}
	<-errStarted
	time.Sleep(15 * time.Millisecond)
	close(errRelease)
	errWG.Wait()

	for i, err := range failErrs {
		if !IsDEKMissing(err) {
			t.Fatalf("coalesced failure[%d] = %v, want ErrDEKMissing", i, err)
		}
	}
	if failCalls.Load() != 1 {
		t.Fatalf("coalesced failure get calls = %d, want 1", failCalls.Load())
	}

	// Next call must retry Keychain (failure was not cached) and succeed.
	got, err := getSystemDEKReadOnly("svc-retry")
	if err != nil || !bytes.Equal(got, wantDEK) {
		t.Fatalf("retry after ErrDEKMissing = %x, %v; want %x", got, err, wantDEK)
	}
	if failCalls.Load() != 2 {
		t.Fatalf("post-recovery get calls = %d, want 2", failCalls.Load())
	}
}

func TestCrossPlatformCoverageDarwinDEKCacheTimeoutAndLateWorkerGeneration(t *testing.T) {
	resetSystemDEKCache()
	t.Cleanup(resetSystemDEKCache)

	t.Setenv(StorageDirEnv, t.TempDir())
	t.Setenv(DisableKeychainEnv, "")

	defaultKeychainPath := filepath.Join(t.TempDir(), "login.keychain-db")
	if err := os.WriteFile(defaultKeychainPath, nil, 0600); err != nil {
		t.Fatalf("WriteFile(default keychain) error = %v", err)
	}

	oldDEK := bytes.Repeat([]byte{0x61}, dekBytes)
	newDEK := bytes.Repeat([]byte{0x72}, dekBytes)

	testseam.Swap(t, &readDefaultKeychain, func() ([]byte, error) {
		return []byte("\"" + defaultKeychainPath + "\"\n"), nil
	})

	// 1. Slow worker times out and detaches in-flight, bumping generation.
	slowRelease := make(chan struct{})
	slowRuntime := snapshotDarwinKeychainRuntime()
	slowRuntime.timeout = 5 * time.Millisecond
	slowRuntime.get = func(string, string) (string, error) {
		<-slowRelease
		return base64.StdEncoding.EncodeToString(oldDEK), nil
	}

	_, _, _, err, slowDone := darwinSystemDEKs.getWithDone("svc-timeout", slowRuntime)
	if !IsUnavailable(err) {
		t.Fatalf("slow lookup error = %v, want unavailable timeout", err)
	}

	// 2. Fast retry succeeds with newDEK before slow worker finishes.
	fastRuntime := snapshotDarwinKeychainRuntime()
	fastRuntime.get = func(string, string) (string, error) {
		return base64.StdEncoding.EncodeToString(newDEK), nil
	}
	got, _, fromCache, err, fastDone := darwinSystemDEKs.getWithDone("svc-timeout", fastRuntime)
	if err != nil || fromCache || !bytes.Equal(got, newDEK) {
		t.Fatalf("fast retry = %x, fromCache=%v, err=%v; want newDEK", got, fromCache, err)
	}
	waitDarwinKeychainWorkerDone(t, fastDone)

	// 3. Release slow old worker: its stale oldDEK must NOT overwrite newDEK in cache.
	close(slowRelease)
	waitDarwinKeychainWorkerDone(t, slowDone)

	cached, _, fromCache, err, _ := darwinSystemDEKs.getWithDone("svc-timeout", fastRuntime)
	if err != nil || !fromCache || !bytes.Equal(cached, newDEK) {
		t.Fatalf("cache after late worker = %x, fromCache=%v, err=%v; want cached newDEK", cached, fromCache, err)
	}

	// 4. getOrCreateDEK invalidates an existing cached entry and refreshes it on success.
	rotatedDEK := bytes.Repeat([]byte{0x83}, dekBytes)
	testseam.Swap(t, &keyringGet, func(string, string) (string, error) {
		return base64.StdEncoding.EncodeToString(rotatedDEK), nil
	})
	gotCreated, err := getOrCreateDEK("svc-timeout")
	if err != nil || !bytes.Equal(gotCreated, rotatedDEK) {
		t.Fatalf("getOrCreateDEK() = %x, %v; want rotatedDEK", gotCreated, err)
	}
	cachedAfterCreate, _, fromCache, err, _ := darwinSystemDEKs.getWithDone("svc-timeout", fastRuntime)
	if err != nil || !fromCache || !bytes.Equal(cachedAfterCreate, rotatedDEK) {
		t.Fatalf("cache after getOrCreateDEK = %x, fromCache=%v, err=%v; want cached rotatedDEK", cachedAfterCreate, fromCache, err)
	}
}

func TestCrossPlatformCoverageDarwinDEKCacheDecryptRefreshEdges(t *testing.T) {
	resetSystemDEKCache()
	t.Cleanup(resetSystemDEKCache)

	t.Setenv(StorageDirEnv, t.TempDir())
	t.Setenv(DisableKeychainEnv, "")

	defaultKeychainPath := filepath.Join(t.TempDir(), "login.keychain-db")
	if err := os.WriteFile(defaultKeychainPath, nil, 0600); err != nil {
		t.Fatalf("WriteFile(default keychain) error = %v", err)
	}

	oldDEK := bytes.Repeat([]byte{0x11}, dekBytes)
	newDEK := bytes.Repeat([]byte{0x22}, dekBytes)
	unknownDEK := bytes.Repeat([]byte{0x33}, dekBytes)

	currentDEK := oldDEK
	var currentErr error
	var getCalls atomic.Int32

	testseam.Swap(t, &readDefaultKeychain, func() ([]byte, error) {
		return []byte("\"" + defaultKeychainPath + "\"\n"), nil
	})
	testseam.Swap(t, &keyringGet, func(string, string) (string, error) {
		getCalls.Add(1)
		if currentErr != nil {
			return "", currentErr
		}
		return base64.StdEncoding.EncodeToString(currentDEK), nil
	})

	const service = "svc-refresh"
	oldCT, err := encryptData("old-secret", oldDEK)
	if err != nil {
		t.Fatalf("encryptData(old) error = %v", err)
	}
	newCT, err := encryptData("rotated-secret", newDEK)
	if err != nil {
		t.Fatalf("encryptData(new) error = %v", err)
	}
	unknownCT, err := encryptData("unknown-secret", unknownDEK)
	if err != nil {
		t.Fatalf("encryptData(unknown) error = %v", err)
	}

	// Warm the cache with oldDEK.
	got, _, err := decryptWithAvailableDEK(service, oldCT)
	if err != nil || got != "old-secret" {
		t.Fatalf("initial decrypt = %q, %v", got, err)
	}
	if getCalls.Load() != 1 {
		t.Fatalf("initial getCalls = %d, want 1", getCalls.Load())
	}

	// Truncated ciphertext must NOT invalidate cache or trigger Keychain re-read.
	if _, _, err := decryptWithAvailableDEK(service, []byte("short")); !IsCiphertextKeyMismatch(err) {
		t.Fatalf("truncated decrypt error = %v, want ErrCiphertextKeyMismatch", err)
	}
	if getCalls.Load() != 1 {
		t.Fatalf("truncated decrypt triggered refresh: getCalls = %d, want 1", getCalls.Load())
	}

	// External DEK rotation: cached oldDEK fails decrypt, triggers single refresh, succeeds with newDEK.
	currentDEK = newDEK
	got, _, err = decryptWithAvailableDEK(service, newCT)
	if err != nil || got != "rotated-secret" {
		t.Fatalf("post-rotation decrypt = %q, %v; want rotated-secret", got, err)
	}
	if getCalls.Load() != 2 {
		t.Fatalf("post-rotation getCalls = %d, want 2", getCalls.Load())
	}

	// Subsequent read hits cache with newDEK (no extra Keychain call).
	got, _, err = decryptWithAvailableDEK(service, newCT)
	if err != nil || got != "rotated-secret" {
		t.Fatalf("warm post-rotation decrypt = %q, %v", got, err)
	}
	if getCalls.Load() != 2 {
		t.Fatalf("warm post-rotation getCalls = %d, want 2", getCalls.Load())
	}

	// Hybrid file-DEK ciphertext decrypts via fileDEKReadOnly without invalidating system DEK cache.
	fKey, err := fileDEK(service)
	if err != nil {
		t.Fatalf("fileDEK() error = %v", err)
	}
	fileCT, err := encryptData("file-secret", fKey)
	if err != nil {
		t.Fatalf("encryptData(file) error = %v", err)
	}
	got, _, err = decryptWithAvailableDEK(service, fileCT)
	if err != nil || got != "file-secret" {
		t.Fatalf("hybrid file-DEK decrypt = %q, %v", got, err)
	}
	if getCalls.Load() != 2 {
		t.Fatalf("hybrid file-DEK read invalidated system cache: getCalls = %d, want 2", getCalls.Load())
	}

	// Unknown ciphertext triggers 1 refresh; if still undecryptable, returns ErrCiphertextKeyMismatch.
	if _, _, err := decryptWithAvailableDEK(service, unknownCT); !IsCiphertextKeyMismatch(err) {
		t.Fatalf("unknown ciphertext error = %v, want ErrCiphertextKeyMismatch", err)
	}
	if getCalls.Load() != 3 {
		t.Fatalf("unknown ciphertext refresh getCalls = %d, want 3", getCalls.Load())
	}

	// Refresh returning UnavailableError surfaces UnavailableError (fail-closed).
	currentErr = errors.New("keychain locked")
	if _, _, err := decryptWithAvailableDEK(service, unknownCT); !IsUnavailable(err) {
		t.Fatalf("refresh unavailable error = %v, want UnavailableError", err)
	}
	if getCalls.Load() != 4 {
		t.Fatalf("unavailable refresh getCalls = %d, want 4", getCalls.Load())
	}

	// Remove file DEK, re-warm cache, then simulate Keychain DEK deletion on refresh -> ErrDEKMissing.
	if err := os.Remove(filepath.Join(StorageDir(service), "dek")); err != nil {
		t.Fatalf("Remove(file DEK) error = %v", err)
	}
	currentErr = nil
	if _, _, err := decryptWithAvailableDEK(service, newCT); err != nil {
		t.Fatalf("rewarm decrypt error = %v", err)
	}
	currentErr = keyringpkg.ErrNotFound
	if _, _, err := decryptWithAvailableDEK(service, unknownCT); !IsDEKMissing(err) {
		t.Fatalf("deleted DEK on refresh error = %v, want ErrDEKMissing", err)
	}
}
