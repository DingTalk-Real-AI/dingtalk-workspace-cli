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
	"testing/synctest"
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
	for _, getErr := range []error{nil, keyringpkg.ErrNotFound} {
		name := "success"
		if getErr != nil {
			name = "missing"
		}
		t.Run(name, func(t *testing.T) {
			t.Setenv(StorageDirEnv, t.TempDir())
			t.Setenv(DisableKeychainEnv, "")
			testseam.Swap(t, &dekCacheNow, func() time.Time { return time.Unix(100, 0) })
			want := bytes.Repeat([]byte{0x4c}, dekBytes)
			var calls atomic.Int32
			var release chan struct{}
			SwapDarwinKeyringForTest(t, func() (string, error) {
				if calls.Add(1) == 1 {
					<-release
					if getErr != nil {
						return "", getErr
					}
				}
				return base64.StdEncoding.EncodeToString(want), nil
			}, func(string) error { return errors.New("unexpected Keychain write") })

			const service = "svc-concurrent"
			synctest.Test(t, func(t *testing.T) {
				release = make(chan struct{})
				var wg sync.WaitGroup
				for i := range 10 {
					wg.Go(func() {
						key, err := getSystemDEKReadOnly(service)
						if getErr != nil {
							if !IsDEKMissing(err) {
								t.Errorf("worker %d: error = %v, want ErrDEKMissing", i, err)
							}
							return
						}
						if err != nil || !bytes.Equal(key, want) {
							t.Errorf("worker %d: wrong key or error: %v", i, err)
							return
						}
						// Caller mutations must not race with other callers or corrupt the cache.
						key[0] ^= byte(i + 1)
					})
				}
				synctest.Wait()
				close(release)
				wg.Wait()
			})
			if calls.Load() != 1 {
				t.Fatalf("coalesced lookup calls = %d, want 1", calls.Load())
			}
			got, err := getSystemDEKReadOnly(service)
			if err != nil || !bytes.Equal(got, want) {
				t.Fatalf("next lookup returned wrong key or error: %v", err)
			}
			wantCalls := int32(1)
			if getErr != nil {
				wantCalls = 2
			}
			if calls.Load() != wantCalls {
				t.Fatalf("total lookup calls = %d, want %d", calls.Load(), wantCalls)
			}
		})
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

func TestCrossPlatformCoverageDarwinDEKCacheSetRechecksSystemKey(t *testing.T) {
	const service = "svc-write"
	oldKey := bytes.Repeat([]byte{1}, dekBytes)
	newKey := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{2}, dekBytes))
	ciphertext, err := encryptData("original", oldKey)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name    string
		encoded string
		getErr  error
		wantErr func(error) bool
	}{
		{"rotated", newKey, nil, IsCiphertextKeyMismatch},
		{"deleted", "", keyringpkg.ErrNotFound, IsDEKMissing},
		{"unavailable", "", errors.New("keychain locked"), IsUnavailable},
	} {
		for _, account := range []string{AccountToken, AccountToken + ":corp"} {
			t.Run(tc.name+"/"+account, func(t *testing.T) {
				t.Setenv(StorageDirEnv, t.TempDir())
				t.Setenv(DisableKeychainEnv, "")
				setCalls := stubMacOSSystemDEK(t, oldKey, nil)
				dir := StorageDir(service)
				if err := os.MkdirAll(dir, 0700); err != nil {
					t.Fatal(err)
				}
				anchor := filepath.Join(dir, safeFileName(AccountToken))
				if err := os.WriteFile(anchor, ciphertext, 0600); err != nil {
					t.Fatal(err)
				}
				if got, err := Get(service, AccountToken); err != nil || got != "original" {
					t.Fatalf("warm Get() = %q, %v", got, err)
				}

				// Only the Keychain changes. The cached DEK still decrypts the anchor.
				testseam.Swap(t, &keyringGet, func(string, string) (string, error) {
					return tc.encoded, tc.getErr
				})
				if err := Set(service, account, "replacement"); !tc.wantErr(err) {
					t.Errorf("unexpected Set error after DEK %s: %v", tc.name, err)
				}
				if *setCalls != 0 {
					t.Errorf("unexpected keyring.Set calls: %d", *setCalls)
				}
				if after, err := os.ReadFile(anchor); err != nil || !bytes.Equal(after, ciphertext) {
					t.Errorf("original ciphertext changed or missing: %v", err)
				}
				if account != AccountToken {
					if _, err := os.Stat(filepath.Join(dir, safeFileName(account))); !os.IsNotExist(err) {
						t.Errorf("expected absent profile ciphertext, stat error: %v", err)
					}
				}
			})
		}
	}
}

func TestCrossPlatformCoverageDarwinDEKCacheRechecksBeforeValidationAndMigration(t *testing.T) {
	const service = "svc-validate"
	t.Setenv(StorageDirEnv, t.TempDir())
	t.Setenv(DisableKeychainEnv, "")
	stubMacOSSystemDEK(t, bytes.Repeat([]byte{1}, dekBytes), nil)
	if err := Set(service, AccountToken, "original"); err != nil {
		t.Fatal(err)
	}
	anchor := filepath.Join(StorageDir(service), safeFileName(AccountToken))
	original, err := os.ReadFile(anchor)
	if err != nil {
		t.Fatal(err)
	}
	for _, op := range []string{"validate", "migrate", "migrate-dry-run"} {
		t.Run(op, func(t *testing.T) {
			if _, err := Get(service, AccountToken); err != nil {
				t.Fatal(err)
			}
			testseam.Swap(t, &keyringGet, func(string, string) (string, error) {
				return "", keyringpkg.ErrNotFound
			})
			var err error
			if op == "validate" {
				err = ValidateAuthTokenEntries(service)
			} else {
				_, err = MigrateToFileDEK(service, op == "migrate-dry-run")
			}
			if !IsDEKMissing(err) {
				t.Fatalf("expected missing system DEK, got %v", err)
			}
			if _, err := os.Stat(filepath.Join(StorageDir(service), "dek")); !os.IsNotExist(err) {
				t.Fatalf("unexpected file DEK, stat error: %v", err)
			}
			if after, err := os.ReadFile(anchor); err != nil || !bytes.Equal(after, original) {
				t.Fatalf("original ciphertext changed or went missing: %v", err)
			}
		})
	}
}

func TestCrossPlatformCoverageDarwinDEKCacheTTL(t *testing.T) {
	for _, fill := range []string{"read", "confirmed-create"} {
		t.Run(fill, func(t *testing.T) {
			const service = "svc-expiry"
			t.Setenv(StorageDirEnv, t.TempDir())
			t.Setenv(DisableKeychainEnv, "")
			now := time.Unix(100, 0)
			testseam.Swap(t, &dekCacheNow, func() time.Time { return now })

			want := bytes.Repeat([]byte{1}, dekBytes)
			var reads int
			var unavailable bool
			stored := fill == "read"
			SwapDarwinKeyringForTest(t, func() (string, error) {
				reads++
				switch {
				case unavailable:
					return "", errors.New("keychain locked")
				case !stored:
					return "", keyringpkg.ErrNotFound
				default:
					return base64.StdEncoding.EncodeToString(want), nil
				}
			}, func(string) error {
				stored = true
				return nil
			})

			if fill == "confirmed-create" {
				if _, err := getOrCreateDEK(service); err != nil {
					t.Fatal(err)
				}
			} else if _, err := getSystemDEKReadOnly(service); err != nil {
				t.Fatal(err)
			}
			initialReads := reads
			cacheKey := makeDarwinSystemDEKCacheKey(service)
			original := darwinSystemDEKs.entries[cacheKey].key
			if !bytes.Equal(original, want) {
				t.Fatal("expected cached key before expiry")
			}

			unavailable = true
			now = now.Add(30*time.Second - time.Nanosecond)
			if got, err := getSystemDEKReadOnly(service); err != nil || !bytes.Equal(got, want) || reads != initialReads {
				t.Fatalf("pre-expiry read did not hit cache: reads=%d, err=%v", reads, err)
			}
			now = now.Add(time.Nanosecond)
			if _, err := getSystemDEKReadOnly(service); !IsUnavailable(err) || reads != initialReads+1 {
				t.Fatalf("read at deadline did not recheck Keychain: reads=%d, err=%v", reads, err)
			}
			if _, ok := darwinSystemDEKs.entries[cacheKey]; ok || !bytes.Equal(original, make([]byte, dekBytes)) {
				t.Fatal("expired entry was not removed and zeroed")
			}

			now = now.Add(time.Second)
			unavailable = false
			want = bytes.Repeat([]byte{2}, dekBytes)
			if got, err := getSystemDEKReadOnly(service); err != nil || !bytes.Equal(got, want) || reads != initialReads+2 {
				t.Fatalf("post-expiry recovery failed: reads=%d, err=%v", reads, err)
			}
		})
	}
}

func TestCrossPlatformCoverageDarwinDEKCacheFollowerRotation(t *testing.T) {
	const service = "svc-follower"
	t.Setenv(StorageDirEnv, t.TempDir())
	t.Setenv(DisableKeychainEnv, "")
	testseam.Swap(t, &dekCacheNow, func() time.Time { return time.Unix(100, 0) })
	key1 := bytes.Repeat([]byte{1}, dekBytes)
	key2 := bytes.Repeat([]byte{2}, dekBytes)
	cipher1, err := encryptData("original", key1)
	if err != nil {
		t.Fatal(err)
	}
	cipher2, err := encryptData("rotated", key2)
	if err != nil {
		t.Fatal(err)
	}

	var reads atomic.Int32
	var releaseFirst, releaseRefresh chan struct{}
	SwapDarwinKeyringForTest(t, func() (string, error) {
		if reads.Add(1) == 1 {
			<-releaseFirst
			return base64.StdEncoding.EncodeToString(key1), nil
		}
		<-releaseRefresh
		return base64.StdEncoding.EncodeToString(key2), nil
	}, func(string) error { return errors.New("unexpected Keychain write") })

	synctest.Test(t, func(t *testing.T) {
		releaseFirst, releaseRefresh = make(chan struct{}), make(chan struct{})
		defer close(releaseRefresh)
		go func() {
			if got, _, err := decryptWithAvailableDEK(service, cipher1); err != nil || got != "original" {
				t.Errorf("leader could not read original ciphertext: %v", err)
			}
		}()
		synctest.Wait()
		if reads.Load() != 1 {
			close(releaseFirst)
			t.Fatalf("leader lookup count = %d, want 1", reads.Load())
		}

		for i := range 6 {
			go func() {
				if got, _, err := decryptWithAvailableDEK(service, cipher2); err != nil || got != "rotated" {
					t.Errorf("follower %d could not read rotated ciphertext: %v", i, err)
				}
			}()
		}
		synctest.Wait()
		close(releaseFirst)
		synctest.Wait()
		if reads.Load() != 2 {
			t.Fatalf("followers started %d lookups in total, want 2", reads.Load())
		}
	})
	if got, _, err := decryptWithAvailableDEK(service, cipher2); err != nil || got != "rotated" || reads.Load() != 2 {
		t.Fatalf("refreshed generation was not cached: reads=%d, err=%v", reads.Load(), err)
	}
}

func TestCrossPlatformCoverageDarwinDEKCacheCreateConfirmation(t *testing.T) {
	for _, tc := range []struct {
		name         string
		initialRead  bool
		setErr       error
		readbackErr  error
		wantSetCalls int
		wantReads    int
	}{
		{name: "existing", initialRead: true, wantReads: 1},
		{name: "confirmed-different-key", wantSetCalls: 1, wantReads: 2},
		{name: "conflict-with-confirmation", setErr: errors.New("duplicate"), wantSetCalls: 1, wantReads: 2},
		{name: "unconfirmed-write", readbackErr: errors.New("keychain locked"), wantSetCalls: 1, wantReads: 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const service = "svc-create"
			t.Setenv(StorageDirEnv, t.TempDir())
			t.Setenv(DisableKeychainEnv, "")
			candidate := bytes.Repeat([]byte{1}, dekBytes)
			stored := bytes.Repeat([]byte{2}, dekBytes)
			var reads, writes int
			testseam.Swap(t, &keychainRandRead, func(out []byte) (int, error) {
				return copy(out, candidate), nil
			})
			SwapDarwinKeyringForTest(t, func() (string, error) {
				reads++
				if !tc.initialRead && reads == 1 {
					return "", keyringpkg.ErrNotFound
				}
				if tc.readbackErr != nil {
					return "", tc.readbackErr
				}
				return base64.StdEncoding.EncodeToString(stored), nil
			}, func(value string) error {
				writes++
				if value != base64.StdEncoding.EncodeToString(candidate) {
					t.Error("Set did not use the generated candidate")
				}
				return tc.setErr
			})

			want := stored
			if tc.readbackErr != nil {
				want = candidate
			}
			if got, err := getOrCreateDEK(service); err != nil || !bytes.Equal(got, want) || writes != tc.wantSetCalls {
				t.Fatalf("unexpected key or creation result: writes=%d, err=%v", writes, err)
			}
			got, err := getSystemDEKReadOnly(service)
			if tc.readbackErr != nil {
				if !IsUnavailable(err) {
					t.Fatalf("next read hid the Keychain failure: %v", err)
				}
			} else if err != nil || !bytes.Equal(got, stored) {
				t.Fatalf("next read did not reuse confirmed key: %v", err)
			}
			if reads != tc.wantReads {
				t.Fatalf("Keychain reads = %d, want %d", reads, tc.wantReads)
			}
		})
	}
}

func TestCrossPlatformCoverageDarwinDEKCacheInvalidateDetachesLookup(t *testing.T) {
	const service = "svc-invalidate"
	t.Setenv(StorageDirEnv, t.TempDir())
	t.Setenv(DisableKeychainEnv, "")
	oldKey := bytes.Repeat([]byte{1}, dekBytes)
	newKey := bytes.Repeat([]byte{2}, dekBytes)
	var release chan struct{}
	var reads atomic.Int32
	SwapDarwinKeyringForTest(t, func() (string, error) {
		if reads.Add(1) == 1 {
			<-release
			return base64.StdEncoding.EncodeToString(oldKey), nil
		}
		return base64.StdEncoding.EncodeToString(newKey), nil
	}, func(string) error { return errors.New("unexpected Keychain write") })

	synctest.Test(t, func(t *testing.T) {
		release = make(chan struct{})
		go func() { _, _ = getSystemDEKReadOnly(service) }()
		synctest.Wait()

		InvalidateDEKCache(service)
		fresh, err := getSystemDEKReadOnly(service)
		close(release)
		synctest.Wait()

		if err != nil || !bytes.Equal(fresh, newKey) {
			t.Fatalf("lookup after invalidation joined an older generation: %v", err)
		}
		cached, err := getSystemDEKReadOnly(service)
		if err != nil || !bytes.Equal(cached, newKey) || reads.Load() != 2 {
			t.Fatalf("older lookup displaced the fresh key: reads=%d, err=%v", reads.Load(), err)
		}
	})
}
