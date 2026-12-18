// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package runtimecontext

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/testseam"
)

func newTestBackoffStore(t *testing.T, now *time.Time) (*backoffStore, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "dws", "runtime-context", "umid-backoff.json")
	store := &backoffStore{
		pathFunc: func() (string, bool) { return path, true },
		now:      func() time.Time { return *now },
	}
	return store, path
}

func readBackoffRecord(t *testing.T, path string) umidBackoffRecord {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read backoff file: %v", err)
	}
	var rec umidBackoffRecord
	if err := json.Unmarshal(data, &rec); err != nil {
		t.Fatalf("unmarshal backoff file: %v", err)
	}
	return rec
}

func TestCrossPlatformCoverageBackoffScheduleAndCooldownShortCircuit(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	store, path := newTestBackoffStore(t, &now)

	wantDelays := []time.Duration{
		1 * time.Minute,
		5 * time.Minute,
		15 * time.Minute,
		1 * time.Hour,
		1 * time.Hour,
	}

	for i, wantDelay := range wantDelays {
		var locateCalls, startCalls atomic.Int32
		p := newProviderWithBackoff(
			func(_ string, cb func([]byte, int32, error)) (nativeSession, int32, error) {
				startCalls.Add(1)
				cb(nil, int32(100+i), nil)
				return nativeSession{}, 1, nil
			},
			func() (string, error) {
				locateCalls.Add(1)
				return "/payload/library", nil
			},
			time.Second,
			store,
		)
		res := p.resolve()
		if res.State != StateError || res.ErrorCategory != "callback_failed" || !res.hasCallbackCode || res.callbackCode != int32(100+i) {
			t.Fatalf("attempt %d result = %#v", i+1, res)
		}
		if locateCalls.Load() != 1 || startCalls.Load() != 1 {
			t.Fatalf("attempt %d calls locate=%d start=%d", i+1, locateCalls.Load(), startCalls.Load())
		}

		rec := readBackoffRecord(t, path)
		if rec.Version != backoffFormatVersion || rec.PayloadVersion != PayloadVersion || rec.ConsecutiveFailures != i+1 {
			t.Fatalf("attempt %d record = %#v", i+1, rec)
		}
		if gotDelay := time.Unix(rec.NextRetryAtUnix, 0).Sub(now); gotDelay != wantDelay {
			t.Fatalf("attempt %d delay = %v, want %v", i+1, gotDelay, wantDelay)
		}

		// Inside cooldown: next process short-circuits without calling locate/start.
		var shortLocate, shortStart atomic.Int32
		shortProvider := newProviderWithBackoff(
			func(string, func([]byte, int32, error)) (nativeSession, int32, error) {
				shortStart.Add(1)
				return nativeSession{}, 1, nil
			},
			func() (string, error) {
				shortLocate.Add(1)
				return "/payload/library", nil
			},
			time.Second,
			store,
		)
		shortRes := shortProvider.resolve()
		if shortLocate.Load() != 0 || shortStart.Load() != 0 {
			t.Fatalf("attempt %d cooldown did not short-circuit: locate=%d start=%d", i+1, shortLocate.Load(), shortStart.Load())
		}
		if shortRes.State != StateError || shortRes.ErrorCategory != "callback_failed" || !shortRes.hasCallbackCode || shortRes.callbackCode != int32(100+i) || shortRes.Elapsed != 0 {
			t.Fatalf("attempt %d short-circuit result = %#v", i+1, shortRes)
		}
		header, ok := shortRes.HeaderValue()
		if !ok || strings.Contains(header, `"umid_ms"`) || !strings.Contains(header, fmt.Sprintf(`"umid_code":%d`, 100+i)) {
			t.Fatalf("attempt %d short-circuit header = %q, %v", i+1, header, ok)
		}

		// Advance clock past cooldown to trigger the next retry step.
		now = now.Add(wantDelay + time.Second)
	}
}

func TestCrossPlatformCoverageBackoffResolveFreshBypassesAndClears(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	store, path := newTestBackoffStore(t, &now)

	// Record an active timeout backoff.
	store.recordFailure(Result{State: StateTimeout, ErrorCategory: "initialization_timeout"})
	if _, err := os.Lstat(path); err != nil {
		t.Fatalf("expected backoff file: %v", err)
	}

	validToken := "P1gA" + strings.Repeat("a", 84)
	var starts atomic.Int32
	p := newProviderWithBackoff(
		func(_ string, cb func([]byte, int32, error)) (nativeSession, int32, error) {
			starts.Add(1)
			cb([]byte(validToken), 0, nil)
			return nativeSession{}, 1, nil
		},
		successfulLocator,
		time.Second,
		store,
	)

	testseam.Swap(t, &defaultProvider, p)
	testseam.Swap(t, &defaultAgentProvider, &agentProvider{
		collect: func(string, string) ([]byte, int32, error) { return nil, 0, nil },
		locate:  successfulLocator,
		timeout: time.Second,
	})

	res := ResolveFresh(DoctorTimeout)
	if res.State != StateReady || res.token != validToken || starts.Load() != 1 {
		t.Fatalf("ResolveFresh result = %#v, starts = %d", res, starts.Load())
	}
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected backoff file removed after ResolveFresh, err = %v", err)
	}

	// Verify ResolveWithTimeout passes through timeout and honors default fallback on <=0.
	var receivedTimeout atomic.Bool
	p2 := newProviderWithBackoff(
		func(_ string, cb func([]byte, int32, error)) (nativeSession, int32, error) {
			cb([]byte(validToken), 0, nil)
			receivedTimeout.Store(true)
			return nativeSession{}, 1, nil
		},
		successfulLocator,
		0,
		store,
	)
	testseam.Swap(t, &defaultProvider, p2)
	if res2 := ResolveWithTimeout(0); res2.State != StateReady || !receivedTimeout.Load() {
		t.Fatalf("ResolveWithTimeout(0) = %#v", res2)
	}
}

func TestCrossPlatformCoverageBackoffHotPathZeroDiskWrites(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	baseDir := t.TempDir()
	cacheSubdir := filepath.Join(baseDir, "dws", "runtime-context")
	path := filepath.Join(cacheSubdir, "umid-backoff.json")
	store := &backoffStore{
		pathFunc: func() (string, bool) { return path, true },
		now:      func() time.Time { return now },
	}

	validToken := "P1gA" + strings.Repeat("b", 84)
	p := newProviderWithBackoff(
		func(_ string, cb func([]byte, int32, error)) (nativeSession, int32, error) {
			cb([]byte(validToken), 0, nil)
			return nativeSession{}, 1, nil
		},
		successfulLocator,
		time.Second,
		store,
	)
	res := p.resolve()
	if res.State != StateReady || res.token != validToken {
		t.Fatalf("hot path result = %#v", res)
	}
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("hot path created backoff file: err=%v", err)
	}
	if _, err := os.Lstat(cacheSubdir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("hot path created cache directory: err=%v", err)
	}
}

func TestCrossPlatformCoverageBackoffLateSuccessClearsWithoutMutatingTimeout(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	store, path := newTestBackoffStore(t, &now)

	lateCh := make(chan func([]byte, int32, error), 1)
	p := newProviderWithBackoff(
		func(_ string, cb func([]byte, int32, error)) (nativeSession, int32, error) {
			lateCh <- cb
			return nativeSession{}, 1, nil
		},
		successfulLocator,
		5*time.Millisecond,
		store,
	)

	res := p.resolve()
	if res.State != StateTimeout || res.ErrorCategory != "initialization_timeout" {
		t.Fatalf("timeout result = %#v", res)
	}
	if _, err := os.Lstat(path); err != nil {
		t.Fatalf("expected timeout backoff file: %v", err)
	}

	// Late failed callback must not clear the backoff file.
	cb := <-lateCh
	cb(nil, 77, nil)
	if _, err := os.Lstat(path); err != nil {
		t.Fatalf("late failed callback cleared backoff file: %v", err)
	}

	// Late valid callback clears the backoff file while keeping the published Result immutable.
	validToken := "P1gA" + strings.Repeat("c", 84)
	cb([]byte(validToken), 0, nil)
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("late success callback did not clear backoff file: %v", err)
	}
	if second := p.resolve(); second.State != StateTimeout || second.token != "" {
		t.Fatalf("late callback mutated published result: %#v", second)
	}

	// Concurrent race around timeout boundary: no data race and file state stays consistent.
	for range 20 {
		raceStore, racePath := newTestBackoffStore(t, &now)
		var wg sync.WaitGroup
		raceP := newProviderWithBackoff(
			func(_ string, callback func([]byte, int32, error)) (nativeSession, int32, error) {
				wg.Add(1)
				go func() {
					defer wg.Done()
					time.Sleep(time.Millisecond)
					callback([]byte(validToken), 0, nil)
				}()
				return nativeSession{}, 1, nil
			},
			successfulLocator,
			time.Millisecond,
			raceStore,
		)
		got := raceP.resolve()
		wg.Wait()
		if got.State != StateReady && got.State != StateTimeout {
			t.Fatalf("unexpected race state: %#v", got)
		}
		if _, err := os.Lstat(racePath); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("backoff file remained after eventual success (state=%s): %v", got.State, err)
		}
	}
}

func TestCrossPlatformCoverageBackoffInvalidationAndFileSafety(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	validToken := "P1gA" + strings.Repeat("d", 84)

	t.Run("payload version mismatch invalidates and cleans up", func(t *testing.T) {
		store, path := newTestBackoffStore(t, &now)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		raw, _ := json.Marshal(umidBackoffRecord{
			Version:             backoffFormatVersion,
			PayloadVersion:      "19990101",
			ConsecutiveFailures: 3,
			NextRetryAtUnix:     now.Add(10 * time.Minute).Unix(),
			LastErrorAtUnix:     now.Unix(),
			LastState:           StateTimeout,
			LastErrorCategory:   "initialization_timeout",
		})
		if err := os.WriteFile(path, raw, 0o600); err != nil {
			t.Fatal(err)
		}

		p := newProviderWithBackoff(
			func(_ string, cb func([]byte, int32, error)) (nativeSession, int32, error) {
				cb([]byte(validToken), 0, nil)
				return nativeSession{}, 1, nil
			},
			successfulLocator,
			time.Second,
			store,
		)
		if res := p.resolve(); res.State != StateReady {
			t.Fatalf("version mismatch blocked resolve: %#v", res)
		}
		if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("stale version file was not cleaned up: %v", err)
		}
	})

	t.Run("clock rollback invalidates cooldown", func(t *testing.T) {
		store, path := newTestBackoffStore(t, &now)
		store.recordFailure(Result{State: StateTimeout, ErrorCategory: "initialization_timeout"})

		// Roll clock back 2 hours so nextRetryAt - now > 1h.
		rolledBack := now.Add(-2 * time.Hour)
		rollbackStore := &backoffStore{
			pathFunc: func() (string, bool) { return path, true },
			now:      func() time.Time { return rolledBack },
		}
		p := newProviderWithBackoff(
			func(_ string, cb func([]byte, int32, error)) (nativeSession, int32, error) {
				cb([]byte(validToken), 0, nil)
				return nativeSession{}, 1, nil
			},
			successfulLocator,
			time.Second,
			rollbackStore,
		)
		if res := p.resolve(); res.State != StateReady {
			t.Fatalf("clock rollback still short-circuited: %#v", res)
		}
		if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("clock rollback file not cleaned up after recovery: %v", err)
		}
	})

	for _, tc := range []struct {
		name    string
		content []byte
	}{
		{"corrupt json", []byte("{not-json")},
		{"empty file", nil},
		{"oversized file", []byte(strings.Repeat("x", backoffMaxFileBytes+1))},
		{"invalid schema fields", []byte(`{"version":1,"payload_version":"` + PayloadVersion + `","consecutive_failures":0,"last_state":"ready","last_error_category":""}`)},
		{"unknown state", []byte(`{"version":1,"payload_version":"` + PayloadVersion + `","consecutive_failures":1,"last_state":"ready","last_error_category":"callback_failed"}`)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store, path := newTestBackoffStore(t, &now)
			if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, tc.content, 0o600); err != nil {
				t.Fatal(err)
			}
			p := newProviderWithBackoff(
				func(_ string, cb func([]byte, int32, error)) (nativeSession, int32, error) {
					cb([]byte(validToken), 0, nil)
					return nativeSession{}, 1, nil
				},
				successfulLocator,
				time.Second,
				store,
			)
			if res := p.resolve(); res.State != StateReady {
				t.Fatalf("%s blocked resolve: %#v", tc.name, res)
			}
			if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("%s file was not cleaned up after success: %v", tc.name, err)
			}
		})
	}

	t.Run("symlink ignored and preserved", func(t *testing.T) {
		store, path := newTestBackoffStore(t, &now)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		target := filepath.Join(t.TempDir(), "target.json")
		raw, _ := json.Marshal(umidBackoffRecord{
			Version:             backoffFormatVersion,
			PayloadVersion:      PayloadVersion,
			ConsecutiveFailures: 2,
			NextRetryAtUnix:     now.Add(5 * time.Minute).Unix(),
			LastErrorAtUnix:     now.Unix(),
			LastState:           StateTimeout,
			LastErrorCategory:   "initialization_timeout",
		})
		if err := os.WriteFile(target, raw, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, path); err != nil {
			t.Skip("symlinks unavailable")
		}

		// Record failure must not overwrite the symlink, and resolve must not short-circuit.
		store.recordFailure(Result{State: StateTimeout, ErrorCategory: "initialization_timeout"})
		p := newProviderWithBackoff(
			func(_ string, cb func([]byte, int32, error)) (nativeSession, int32, error) {
				cb([]byte(validToken), 0, nil)
				return nativeSession{}, 1, nil
			},
			successfulLocator,
			time.Second,
			store,
		)
		if res := p.resolve(); res.State != StateReady {
			t.Fatalf("symlink short-circuited resolve: %#v", res)
		}
		store.clear()
		info, err := os.Lstat(path)
		if err != nil || info.Mode()&os.ModeSymlink == 0 {
			t.Fatalf("symlink was modified or removed: info=%v err=%v", info, err)
		}
	})
}

func TestCrossPlatformCoverageBackoffEligibilityAndLocalErrors(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)

	localErrors := []struct {
		name    string
		locator libraryLocator
		starter nativeStarter
		wantErr string
	}{
		{
			name:    "unsupported platform",
			locator: func() (string, error) { return "", errors.New("unsupported runtime platform") },
			wantErr: "unsupported_platform",
		},
		{
			name:    "payload unavailable",
			locator: func() (string, error) { return "", errors.New("runtime payload unavailable") },
			wantErr: "payload_unavailable",
		},
		{
			name:    "load failed",
			locator: successfulLocator,
			starter: func(string, func([]byte, int32, error)) (nativeSession, int32, error) {
				return nativeSession{}, 0, errNativeLoad
			},
			wantErr: "load_failed",
		},
		{
			name:    "symbol unavailable",
			locator: successfulLocator,
			starter: func(string, func([]byte, int32, error)) (nativeSession, int32, error) {
				return nativeSession{}, 0, errNativeSymbol
			},
			wantErr: "symbol_unavailable",
		},
		{
			name:    "binding failed",
			locator: successfulLocator,
			starter: func(string, func([]byte, int32, error)) (nativeSession, int32, error) {
				return nativeSession{}, 0, errNativeBinding
			},
			wantErr: "binding_failed",
		},
	}

	for _, tc := range localErrors {
		t.Run(tc.name, func(t *testing.T) {
			store, path := newTestBackoffStore(t, &now)
			p := newProviderWithBackoff(tc.starter, tc.locator, time.Second, store)
			res := p.resolve()
			if res.ErrorCategory != tc.wantErr {
				t.Fatalf("result = %#v, want %s", res, tc.wantErr)
			}
			if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("local error %s wrote backoff file: %v", tc.name, err)
			}
		})
	}

	t.Run("initialization_rejected records backoff", func(t *testing.T) {
		store, path := newTestBackoffStore(t, &now)
		p := newProviderWithBackoff(
			func(string, func([]byte, int32, error)) (nativeSession, int32, error) {
				return nativeSession{}, 0, nil
			},
			successfulLocator,
			time.Second,
			store,
		)
		res := p.resolve()
		if res.State != StateError || res.ErrorCategory != "initialization_rejected" {
			t.Fatalf("result = %#v", res)
		}
		rec := readBackoffRecord(t, path)
		if rec.LastErrorCategory != "initialization_rejected" || rec.ConsecutiveFailures != 1 {
			t.Fatalf("record = %#v", rec)
		}
	})
}

func TestCrossPlatformCoverageTemporaryTokenFiltering(t *testing.T) {
	tests := []struct {
		name      string
		token     string
		temporary bool
	}{
		{"valid 88B P1gA", "P1gA" + strings.Repeat("x", 84), false},
		{"valid 88B p1g", "p1g0" + strings.Repeat("x", 84), false},
		{"temporary PT prefix", "PT" + strings.Repeat("x", 30), true},
		{"temporary lowercase pt prefix", "pt" + strings.Repeat("x", 86), true},
		{"temporary 32B non-p1g", "f59O" + strings.Repeat("z", 28), true},
		{"valid 32B P1g", "P1g" + strings.Repeat("z", 29), false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := isTemporaryToken(tc.token); got != tc.temporary {
				t.Fatalf("isTemporaryToken(%q) = %v, want %v", tc.token, got, tc.temporary)
			}

			// validateToken and AttachToURL semantics remain unchanged.
			if validated, err := validateToken([]byte(tc.token)); err != nil || validated != tc.token {
				t.Fatalf("validateToken(%q) = %q, %v", tc.token, validated, err)
			}
			ready := ReadyResultForTest(tc.token)
			if attachedURL, ok := ready.AttachToURL("https://example.test/auth"); !ok || !strings.Contains(attachedURL, "callerUmt=") {
				t.Fatalf("AttachToURL rejected %q: %q, %v", tc.token, attachedURL, ok)
			}

			now := time.Unix(1_700_000_000, 0)
			store, path := newTestBackoffStore(t, &now)
			p := newProviderWithBackoff(
				func(_ string, cb func([]byte, int32, error)) (nativeSession, int32, error) {
					cb([]byte(tc.token), 0, nil)
					return nativeSession{}, 1, nil
				},
				successfulLocator,
				time.Second,
				store,
			)
			res := p.resolve()
			if tc.temporary {
				if res.State != StateError || res.ErrorCategory != "invalid_value" || res.token != "" {
					t.Fatalf("temporary token result = %#v", res)
				}
				rec := readBackoffRecord(t, path)
				if rec.LastErrorCategory != "invalid_value" || strings.Contains(fmt.Sprintf("%#v", rec), tc.token) {
					t.Fatalf("unexpected backoff record = %#v", rec)
				}
			} else {
				if res.State != StateReady || res.token != tc.token {
					t.Fatalf("valid token result = %#v", res)
				}
				if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("valid token wrote backoff file: %v", err)
				}
			}
		})
	}
}

func TestCrossPlatformCoverageBackoffStoreEdgeCases(t *testing.T) {
	tmp := t.TempDir()
	testseam.Swap(t, &userCacheDir, func() (string, error) { return tmp, nil })
	gotPath, ok := defaultBackoffFilePath()
	wantPath := filepath.Join(tmp, "dws", "runtime-context", "umid-backoff.json")
	if !ok || gotPath != wantPath {
		t.Fatalf("defaultBackoffFilePath() = %q, %v; want %q", gotPath, ok, wantPath)
	}

	testseam.Swap(t, &userCacheDir, func() (string, error) { return "", errors.New("no cache") })
	if got, ok := defaultBackoffFilePath(); ok || got != "" {
		t.Fatalf("defaultBackoffFilePath() with error = %q, %v", got, ok)
	}

	var nilStore *backoffStore
	if _, valid, exists := nilStore.load(); valid || exists {
		t.Fatal("nil store load unexpectedly succeeded")
	}
	nilStore.recordFailure(Result{State: StateTimeout, ErrorCategory: "initialization_timeout"})
	nilStore.clear()
	if nilStore.currentTime().IsZero() {
		t.Fatal("nil store currentTime returned zero")
	}

	emptyStore := &backoffStore{pathFunc: func() (string, bool) { return "", false }}
	emptyStore.recordFailure(Result{State: StateTimeout, ErrorCategory: "initialization_timeout"})
	emptyStore.clear()

	if shouldRecordBackoff(Result{State: StateReady, ErrorCategory: "callback_failed"}) {
		t.Fatal("StateReady should not record backoff")
	}
	if shouldRecordBackoff(Result{State: StateError, ErrorCategory: "load_failed"}) {
		t.Fatal("local error should not record backoff")
	}
	if backoffDurationForFailures(0) != time.Minute {
		t.Fatalf("backoffDurationForFailures(0) = %v", backoffDurationForFailures(0))
	}

	// Unwritable parent path (regular file blocking directory creation) fails open.
	blocker := filepath.Join(t.TempDir(), "not-a-dir")
	if err := os.WriteFile(blocker, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	blockedStore := &backoffStore{
		pathFunc: func() (string, bool) { return filepath.Join(blocker, "umid-backoff.json"), true },
		now:      func() time.Time { return time.Unix(1_700_000_000, 0) },
	}
	blockedStore.recordFailure(Result{State: StateTimeout, ErrorCategory: "initialization_timeout"})
	if _, valid, exists := blockedStore.load(); valid || exists {
		t.Fatal("blocked store unexpectedly loaded a record")
	}
}
