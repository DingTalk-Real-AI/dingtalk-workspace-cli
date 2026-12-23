// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package runtimecontext

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/testseam"
)

func TestCrossPlatformCoverageAgentCacheRoundTripAndExpiry(t *testing.T) {
	if agentCacheTTL != 24*time.Hour {
		t.Fatalf("agentCacheTTL = %v, want 24h", agentCacheTTL)
	}
	cacheDir := t.TempDir()
	now := time.Unix(1_795_700_000, 0)
	testseam.Swap(t, &userCacheDir, func() (string, error) { return cacheDir, nil })
	testseam.Swap(t, &agentCacheNow, func() time.Time { return now })
	testseam.Swap(t, &agentCacheAncestry, func() ([]ancestorProcess, bool) {
		return []ancestorProcess{
			{PID: 4242, PPID: 1001, StartTime: 123456789, Comm: "host"},
		}, true
	})
	t.Setenv(disableAgentCacheEnv, "")

	var storeCalls atomic.Int32
	testseam.Swap(t, &agentCacheStore, func(key string, snapshot AgentSnapshot) {
		storeCachedAgentSnapshot(key, snapshot)
		storeCalls.Add(1)
	})

	raw := []byte(`{"agent":7,"match_tier":"high","os":"mac","execution_mode":"local"}`)
	var calls atomic.Int32
	newCachingProvider := func() *agentProvider {
		return &agentProvider{
			locate:   successfulLocator,
			timeout:  time.Second,
			useCache: true,
			collect: func(string, string) ([]byte, int32, error) {
				calls.Add(1)
				return raw, 0, nil
			},
		}
	}

	first := newCachingProvider().resolve()
	if first.State != StateReady || first.AgentID != 7 || calls.Load() != 1 || storeCalls.Load() != 1 {
		t.Fatalf("first = %+v calls=%d stores=%d", first, calls.Load(), storeCalls.Load())
	}

	// Deterministic fast path hits cache even with timeout=0.
	second := newCachingProvider().resolveWithTimeout(0)
	if second.State != StateReady || second.AgentID != 7 || second.OS != "mac" || string(second.JSON()) != string(raw) || calls.Load() != 1 {
		t.Fatalf("second = %+v calls=%d", second, calls.Load())
	}

	// Still valid right before the 24h boundary.
	now = now.Add(agentCacheTTL - time.Second)
	beforeExpiry := newCachingProvider().resolveWithTimeout(0)
	if beforeExpiry.State != StateReady || beforeExpiry.AgentID != 7 || calls.Load() != 1 {
		t.Fatalf("beforeExpiry = %+v calls=%d", beforeExpiry, calls.Load())
	}

	t.Setenv(disableAgentCacheEnv, "1")
	if _, ok := computeAgentCacheKey(); ok {
		t.Fatal("computeAgentCacheKey succeeded while cache disabled")
	}
	bypass := newCachingProvider().resolve()
	if bypass.State != StateReady || calls.Load() != 2 || storeCalls.Load() != 1 {
		t.Fatalf("bypass = %+v calls=%d stores=%d", bypass, calls.Load(), storeCalls.Load())
	}
	t.Setenv(disableAgentCacheEnv, "")

	// Past the 24h TTL boundary: triggers re-collection and cache refresh.
	now = now.Add(2 * time.Second)
	expired := newCachingProvider().resolve()
	if expired.State != StateReady || calls.Load() != 3 || storeCalls.Load() != 2 {
		t.Fatalf("expired = %+v calls=%d stores=%d", expired, calls.Load(), storeCalls.Load())
	}
}

func TestCrossPlatformCoverageAgentCacheFastPathAndLatePersistence(t *testing.T) {
	t.Run("fast path deterministically hits disk cache at timeout zero", func(t *testing.T) {
		cacheDir := t.TempDir()
		now := time.Unix(1_795_700_000, 0)
		testseam.Swap(t, &userCacheDir, func() (string, error) { return cacheDir, nil })
		testseam.Swap(t, &agentCacheNow, func() time.Time { return now })
		testseam.Swap(t, &agentCacheAncestry, func() ([]ancestorProcess, bool) {
			return []ancestorProcess{{PID: 5050, PPID: 1, StartTime: 100, Comm: "host"}}, true
		})
		t.Setenv(disableAgentCacheEnv, "")

		key, ok := computeAgentCacheKey()
		if !ok {
			t.Fatal("expected cache key")
		}
		raw := []byte(`{"agent":7,"match_tier":"high","os":"mac","execution_mode":"local"}`)
		storeCachedAgentSnapshot(key, parseAgentResult(raw, 0, nil))

		testseam.Swap(t, &defaultAgentProvider, &agentProvider{
			locate:   successfulLocator,
			timeout:  agentTimeout,
			useCache: true,
			collect: func(string, string) ([]byte, int32, error) {
				t.Fatal("native collect must not run on cache hit")
				return nil, 0, nil
			},
		})
		got := ResolveAgentWithTimeout(0)
		if got.State != StateReady || got.AgentID != 7 || string(got.JSON()) != string(raw) {
			t.Fatalf("ResolveAgentWithTimeout(0) = %+v", got)
		}
	})

	for _, tc := range []struct {
		name      string
		raw       []byte
		wantState State
		wantID    int64
	}{
		{"late StateReady persists to cache", []byte(`{"agent":7,"match_tier":"high","os":"mac","execution_mode":"local"}`), StateReady, 7},
		{"late AgentUnknown persists to cache", []byte(`{"agent":0,"match_tier":"none","os":"mac","execution_mode":"local"}`), AgentUnknown, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cacheDir := t.TempDir()
			now := time.Unix(1_795_700_000, 0)
			testseam.Swap(t, &userCacheDir, func() (string, error) { return cacheDir, nil })
			testseam.Swap(t, &agentCacheNow, func() time.Time { return now })
			testseam.Swap(t, &agentCacheAncestry, func() ([]ancestorProcess, bool) {
				return []ancestorProcess{{PID: 6161, PPID: 1, StartTime: 222, Comm: "host"}}, true
			})
			t.Setenv(disableAgentCacheEnv, "")

			var storeCalls atomic.Int32
			testseam.Swap(t, &agentCacheStore, func(key string, snapshot AgentSnapshot) {
				storeCachedAgentSnapshot(key, snapshot)
				storeCalls.Add(1)
			})

			release := make(chan struct{})
			var collectCalls atomic.Int32
			p := &agentProvider{
				locate:   successfulLocator,
				timeout:  agentTimeout,
				useCache: true,
				collect: func(string, string) ([]byte, int32, error) {
					collectCalls.Add(1)
					<-release
					return tc.raw, 0, nil
				},
			}

			started := time.Now()
			short := p.resolveWithTimeout(20 * time.Millisecond)
			elapsed := time.Since(started)
			if short.State != StateTimeout || short.ErrorCategory != "collection_timeout" || short.AgentID != 0 {
				t.Fatalf("expected short timeout snapshot, got %+v", short)
			}
			if elapsed >= 500*time.Millisecond {
				t.Fatalf("short budget blocked too long: %v", elapsed)
			}

			close(release)
			// Waiting for background completion guarantees synchronous disk persistence before ready closes.
			final := p.resolve()
			if final.State != tc.wantState || final.AgentID != tc.wantID || string(final.JSON()) != string(tc.raw) {
				t.Fatalf("final = %+v, want state=%s id=%d", final, tc.wantState, tc.wantID)
			}
			if collectCalls.Load() != 1 || storeCalls.Load() != 1 {
				t.Fatalf("collectCalls=%d storeCalls=%d, want 1/1", collectCalls.Load(), storeCalls.Load())
			}
			if nonBlocking := p.resolveWithTimeout(0); nonBlocking.State != tc.wantState || nonBlocking.AgentID != tc.wantID {
				t.Fatalf("post-completion non-blocking call = %+v", nonBlocking)
			}

			// A fresh provider in a later process hits the late-persisted cache directly.
			fresh := &agentProvider{
				locate:   successfulLocator,
				timeout:  agentTimeout,
				useCache: true,
				collect: func(string, string) ([]byte, int32, error) {
					t.Fatal("fresh provider should hit late-persisted cache")
					return nil, 0, nil
				},
			}
			hit := fresh.resolveWithTimeout(0)
			if hit.State != tc.wantState || hit.AgentID != tc.wantID || string(hit.JSON()) != string(tc.raw) {
				t.Fatalf("fresh provider cache hit = %+v", hit)
			}
		})
	}

	t.Run("blocked cache write respects caller budget then finishes cleanly", func(t *testing.T) {
		cacheDir := t.TempDir()
		testseam.Swap(t, &userCacheDir, func() (string, error) { return cacheDir, nil })
		testseam.Swap(t, &agentCacheAncestry, func() ([]ancestorProcess, bool) {
			return []ancestorProcess{{PID: 5151, PPID: 1, StartTime: 111, Comm: "host"}}, true
		})
		t.Setenv(disableAgentCacheEnv, "")

		started, release, finished := make(chan struct{}), make(chan struct{}), make(chan struct{})
		testseam.Swap(t, &agentCacheStore, func(string, AgentSnapshot) {
			close(started)
			defer close(finished)
			<-release
		})

		p := &agentProvider{
			locate:   successfulLocator,
			timeout:  time.Second,
			useCache: true,
			collect: func(string, string) ([]byte, int32, error) {
				return []byte(`{"agent":7,"match_tier":"high","os":"mac","execution_mode":"local"}`), 0, nil
			},
		}
		got := p.resolveWithTimeout(20 * time.Millisecond)
		if got.State != StateTimeout || got.ErrorCategory != "collection_timeout" {
			t.Fatalf("expected timeout while cache write is blocked, got %+v", got)
		}
		select {
		case <-started:
		case <-time.After(time.Second):
			t.Fatal("expected cache store to start")
		}
		close(release)
		<-finished
		if ready := p.resolve(); ready.State != StateReady || ready.AgentID != 7 {
			t.Fatalf("after store finished, resolve = %+v", ready)
		}
	})
}

func TestCrossPlatformCoverageAgentCacheTransientShellNormalizationAndPrune(t *testing.T) {
	t.Setenv(disableAgentCacheEnv, "")
	host := ancestorProcess{PID: 82299, PPID: 1, StartTime: 999888777, Comm: "host-agent"}

	testseam.Swap(t, &agentCacheAncestry, func() ([]ancestorProcess, bool) {
		return []ancestorProcess{
			{PID: 10001, PPID: 82299, StartTime: 111, Comm: "-zsh"},
			host,
		}, true
	})
	key1, ok := computeAgentCacheKey()
	if !ok {
		t.Fatal("expected key1")
	}

	testseam.Swap(t, &agentCacheAncestry, func() ([]ancestorProcess, bool) {
		return []ancestorProcess{
			{PID: 10002, PPID: 10003, StartTime: 222, Comm: "cmd.exe"},
			{PID: 10003, PPID: 82299, StartTime: 221, Comm: "bash"},
			host,
		}, true
	})
	key2, ok := computeAgentCacheKey()
	if !ok || key1 != key2 {
		t.Fatalf("transient wrapper shells changed cache key: %q vs %q", key1, key2)
	}

	// Single-layer shell ancestry must not be stripped to empty, and non-shell chains stay intact.
	single := normalizeAncestryForCache([]ancestorProcess{{PID: 77, PPID: 1, StartTime: 1, Comm: "zsh"}})
	if len(single) != 1 || single[0].PID != 77 {
		t.Fatalf("single shell stripped: %+v", single)
	}
	nonShell := normalizeAncestryForCache([]ancestorProcess{host, {PID: 2, PPID: 1, StartTime: 1, Comm: "launchd"}})
	if len(nonShell) != 2 || nonShell[0].PID != host.PID {
		t.Fatalf("non-shell chain altered: %+v", nonShell)
	}

	// Bounded pruning removes expired files and caps total cache entries across many chains.
	cacheDir := t.TempDir()
	now := time.Unix(1_795_700_000, 0)
	testseam.Swap(t, &userCacheDir, func() (string, error) { return cacheDir, nil })
	testseam.Swap(t, &agentCacheNow, func() time.Time { return now })
	testseam.Swap(t, &agentCacheMaxEntries, 3)

	samplePath, ok := agentCacheFilePath("k0")
	if !ok {
		t.Fatal("expected sample path")
	}
	dir := filepath.Dir(samplePath)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}

	// Put a non-.json file and an expired .json file.
	tmpFile := filepath.Join(dir, "ignore.tmp")
	if err := os.WriteFile(tmpFile, []byte("tmp"), 0o600); err != nil {
		t.Fatal(err)
	}
	expiredFile := filepath.Join(dir, "expired.json")
	if err := os.WriteFile(expiredFile, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	oldMod := now.Add(-agentCacheTTL - time.Minute)
	if err := os.Chtimes(expiredFile, oldMod, oldMod); err != nil {
		t.Fatal(err)
	}

	validSnap := AgentSnapshot{State: StateReady, raw: []byte(`{"agent":7,"match_tier":"high"}`)}
	for i := range 6 {
		key := fmt.Sprintf("chain-%d", i)
		storeCachedAgentSnapshot(key, validSnap)
		p, _ := agentCacheFilePath(key)
		ts := now.Add(time.Duration(i) * time.Second)
		_ = os.Chtimes(p, ts, ts)
	}
	// Make keepPath the oldest timestamp so pruneAgentCacheDir exercises skipping keepPath.
	keepPath, _ := agentCacheFilePath("chain-5")
	oldestValid := now.Add(-time.Minute)
	_ = os.Chtimes(keepPath, oldestValid, oldestValid)
	extraPath := filepath.Join(dir, "extra.json")
	if err := os.WriteFile(extraPath, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	_ = os.Chtimes(extraPath, now, now)
	pruneAgentCacheDir(dir, keepPath)

	if _, err := os.Stat(expiredFile); !os.IsNotExist(err) {
		t.Fatal("expired cache file was not removed")
	}
	if _, err := os.Stat(keepPath); err != nil {
		t.Fatalf("keepPath was unexpectedly removed: %v", err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	jsonCount := 0
	for _, entry := range entries {
		if strings.HasSuffix(entry.Name(), ".json") {
			jsonCount++
		}
	}
	if jsonCount > 3 {
		t.Fatalf("json cache files = %d, want <= 3", jsonCount)
	}

	// Error tolerance branches in pruneAgentCacheDir.
	pruneAgentCacheDir(filepath.Join(t.TempDir(), "missing"), "")
	testseam.Swap(t, &agentCacheLstat, func(string) (os.FileInfo, error) { return nil, errors.New("stat failed") })
	pruneAgentCacheDir(dir, keepPath)
}

func TestCrossPlatformCoverageAgentCacheEdgeCasesAndAncestryWalker(t *testing.T) {
	// Default ancestry closure exercises collectProcessAncestry on the live platform.
	if chain, ok := agentCacheAncestry(); !ok || len(chain) == 0 {
		t.Fatalf("agentCacheAncestry returned ok=%v len=%d", ok, len(chain))
	}

	// walkProcessAncestry edge branches: invalid start, lookup failure, cycle, and root stop.
	if _, ok := walkProcessAncestry(1, 4, 2, 0, func(int) (ancestorProcess, bool) { return ancestorProcess{}, true }); ok {
		t.Fatal("accepted pid below minPID")
	}
	if _, ok := walkProcessAncestry(10, 0, 2, 0, func(int) (ancestorProcess, bool) { return ancestorProcess{}, true }); ok {
		t.Fatal("accepted zero maxDepth")
	}
	if _, ok := walkProcessAncestry(10, 4, 2, 0, func(int) (ancestorProcess, bool) { return ancestorProcess{}, false }); ok {
		t.Fatal("accepted failed lookup")
	}
	cyclic, ok := walkProcessAncestry(10, 6, 2, 0, func(pid int) (ancestorProcess, bool) {
		if pid == 10 {
			return ancestorProcess{PID: 10, PPID: 20}, true
		}
		return ancestorProcess{PID: 20, PPID: 10}, true
	})
	if !ok || len(cyclic) != 2 {
		t.Fatalf("cyclic walk = %+v, %v", cyclic, ok)
	}
	rooted, ok := walkProcessAncestry(10, 6, 2, 0, func(pid int) (ancestorProcess, bool) {
		return ancestorProcess{PID: pid, PPID: 1}, true
	})
	if !ok || len(rooted) != 1 {
		t.Fatalf("rooted walk = %+v, %v", rooted, ok)
	}

	// computeAgentCacheKey with empty ancestry.
	t.Setenv(disableAgentCacheEnv, "")
	testseam.Swap(t, &agentCacheAncestry, func() ([]ancestorProcess, bool) { return nil, false })
	if _, ok := computeAgentCacheKey(); ok {
		t.Fatal("empty ancestry produced key")
	}

	// agentCacheFilePath with empty key or failing userCacheDir.
	if _, ok := agentCacheFilePath(""); ok {
		t.Fatal("empty key produced path")
	}
	testseam.Swap(t, &userCacheDir, func() (string, error) { return "", errors.New("no cache") })
	if _, ok := agentCacheFilePath("abc"); ok {
		t.Fatal("missing cache dir produced path")
	}
	if _, ok := loadCachedAgentSnapshot("abc"); ok {
		t.Fatal("loaded with missing cache dir")
	}
	storeCachedAgentSnapshot("abc", AgentSnapshot{State: StateReady, raw: []byte(`{"agent":1,"match_tier":"high"}`)})

	// Cache directory setup for read/write failure branches.
	cacheDir := t.TempDir()
	now := time.Unix(1_795_700_000, 0)
	testseam.Swap(t, &userCacheDir, func() (string, error) { return cacheDir, nil })
	testseam.Swap(t, &agentCacheNow, func() time.Time { return now })

	key := "testkey"
	path, ok := agentCacheFilePath(key)
	if !ok {
		t.Fatal("expected valid path")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}

	// Failed snapshot is not stored.
	storeCachedAgentSnapshot(key, AgentSnapshot{State: StateError, ErrorCode: 1004})
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("error snapshot should not be stored")
	}

	// ReadFile failure branch.
	if err := os.WriteFile(path, []byte(`{}`), 0o600); err != nil {
		t.Fatal(err)
	}
	testseam.Swap(t, &agentCacheReadFile, func(string) ([]byte, error) { return nil, errors.New("read failed") })
	if _, ok := loadCachedAgentSnapshot(key); ok {
		t.Fatal("loaded despite read error")
	}
	testseam.Swap(t, &agentCacheReadFile, os.ReadFile)

	// Malformed JSON branch.
	if err := os.WriteFile(path, []byte(`not-json`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, ok := loadCachedAgentSnapshot(key); ok {
		t.Fatal("loaded malformed json")
	}

	// Version/key mismatch branch.
	if err := os.WriteFile(path, []byte(`{"version":999,"payload_version":"old","key":"other"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, ok := loadCachedAgentSnapshot(key); ok {
		t.Fatal("loaded mismatched metadata")
	}

	// Invalid embedded raw agent JSON branch.
	badRaw := `{"version":1,"payload_version":"` + PayloadVersion + `","key":"testkey","created_at_unix":1795700000,"error_code":0,"raw":{"match_tier":"none"}}`
	if err := os.WriteFile(path, []byte(badRaw), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, ok := loadCachedAgentSnapshot(key); ok {
		t.Fatal("loaded invalid agent payload")
	}

	// Oversized snapshot skips write.
	storeCachedAgentSnapshot(key, AgentSnapshot{
		State: StateReady,
		raw:   bytes.Repeat([]byte("a"), agentCacheMaxFileBytes+1),
	})

	// CreateTemp failure branch.
	validSnap := AgentSnapshot{State: StateReady, raw: []byte(`{"agent":7,"match_tier":"high"}`)}
	testseam.Swap(t, &agentCacheCreateTemp, func(string, string) (agentCacheTempFile, error) { return nil, errors.New("disk full") })
	storeCachedAgentSnapshot(key, validSnap)
	testseam.Swap(t, &agentCacheCreateTemp, func(dir, pattern string) (agentCacheTempFile, error) {
		return os.CreateTemp(dir, pattern)
	})

	// Rename failure branch.
	testseam.Swap(t, &agentCacheRenameFile, func(string, string) error { return errors.New("rename failed") })
	storeCachedAgentSnapshot(key, validSnap)
	testseam.Swap(t, &agentCacheRenameFile, os.Rename)

	// MkdirAll failure branch (cache root is a regular file).
	fileAsDir := filepath.Join(t.TempDir(), "not-a-dir")
	if err := os.WriteFile(fileAsDir, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	testseam.Swap(t, &userCacheDir, func() (string, error) { return fileAsDir, nil })
	storeCachedAgentSnapshot(key, validSnap)
}

func TestCrossPlatformCoverageAgentCacheAnchoringAndWrapperIsolation(t *testing.T) {
	t.Setenv(disableAgentCacheEnv, "")
	now := time.Unix(1_795_700_000, 0)
	cacheDir := t.TempDir()
	testseam.Swap(t, &userCacheDir, func() (string, error) { return cacheDir, nil })
	testseam.Swap(t, &agentCacheNow, func() time.Time { return now })

	storedKeys := make(chan string, 16)
	testseam.Swap(t, &agentCacheStore, func(key string, snapshot AgentSnapshot) {
		storeCachedAgentSnapshot(key, snapshot)
		storedKeys <- key
	})
	waitKey := func() string {
		t.Helper()
		select {
		case k := <-storedKeys:
			return k
		case <-time.After(time.Second):
			t.Fatal("async cache store did not complete")
			return ""
		}
	}

	var collectCalls atomic.Int32
	newProvider := func(raw []byte) *agentProvider {
		return &agentProvider{
			locate:   successfulLocator,
			timeout:  time.Second,
			useCache: true,
			collect: func(string, string) ([]byte, int32, error) {
				collectCalls.Add(1)
				return raw, 0, nil
			},
		}
	}

	terminal := ancestorProcess{PID: 50, PPID: 1, StartTime: 1000, Comm: "terminal"}
	hostAgent := ancestorProcess{PID: 100, PPID: 1, StartTime: 2000, Comm: "host-agent"}
	shell := ancestorProcess{PID: 200, PPID: 100, StartTime: 3000, Comm: "zsh"}

	// 1. Extended transparent wrapper allowlist normalizes to the same host key.
	testseam.Swap(t, &agentCacheAncestry, func() ([]ancestorProcess, bool) {
		return []ancestorProcess{hostAgent}, true
	})
	hostKey, ok := computeAgentCacheKey()
	if !ok {
		t.Fatal("expected host cache key")
	}
	for _, wrapper := range []string{
		"sh", "bash", "zsh", "cmd", "pwsh",
		"env", "/usr/bin/env", "timeout", "gtimeout", "nice", "nohup",
		"time", "xargs", "stdbuf", "setsid", "-env", "timeout.exe",
	} {
		testseam.Swap(t, &agentCacheAncestry, func() ([]ancestorProcess, bool) {
			return []ancestorProcess{
				{PID: 9001, PPID: 200, StartTime: 9001, Comm: wrapper},
				shell,
				hostAgent,
			}, true
		})
		gotKey, ok := computeAgentCacheKey()
		if !ok || gotKey != hostKey {
			t.Fatalf("wrapper %q changed cache key: got %q want %q", wrapper, gotKey, hostKey)
		}
	}

	// 2. Scenario 1: Shared parent caches AgentUnknown first, then a freshly launched
	// non-wrapper agent (100ms old) MUST miss instead of reusing AgentUnknown.
	unknownRaw := []byte(`{"agent":0,"match_tier":"none","os":"mac","execution_mode":"local"}`)
	claudeRaw := []byte(`{"agent":11,"match_tier":"high","os":"mac","execution_mode":"local","process":{"pid":110}}`)
	testseam.Swap(t, &agentCacheAncestry, func() ([]ancestorProcess, bool) {
		return []ancestorProcess{terminal}, true
	})
	termSnap := newProvider(unknownRaw).resolve()
	if termSnap.State != AgentUnknown || collectCalls.Load() != 1 {
		t.Fatalf("terminal baseline = %+v calls=%d", termSnap, collectCalls.Load())
	}
	termKey := computeAgentCacheKeyForChain([]ancestorProcess{terminal})
	if got := waitKey(); got != termKey {
		t.Fatalf("terminal stored key = %q, want %q", got, termKey)
	}

	freshClaude := ancestorProcess{PID: 110, PPID: 50, StartTime: now.Add(-100 * time.Millisecond).UnixNano(), Comm: "claude"}
	testseam.Swap(t, &agentCacheAncestry, func() ([]ancestorProcess, bool) {
		return []ancestorProcess{freshClaude, terminal}, true
	})
	claudeSnap := newProvider(claudeRaw).resolve()
	if claudeSnap.State != StateReady || claudeSnap.AgentID != 11 || collectCalls.Load() != 2 {
		t.Fatalf("fresh agent reused parent AgentUnknown cache: %+v calls=%d", claudeSnap, collectCalls.Load())
	}
	claudeKey := computeAgentCacheKeyForChain([]ancestorProcess{freshClaude, terminal})
	if got := waitKey(); got != claudeKey {
		t.Fatalf("claude stored key = %q, want %q", got, claudeKey)
	}

	// 3. Scenario 2: Shared parent caches AgentA (StateReady), then freshly launched
	// AgentB (100ms old) MUST miss and stay isolated from AgentA.
	agentA := ancestorProcess{PID: 120, PPID: 50, StartTime: now.Add(-time.Minute).UnixNano(), Comm: "agent-a"}
	agentARaw := []byte(`{"agent":12,"match_tier":"high","os":"mac","execution_mode":"local","process":{"pid":120}}`)
	testseam.Swap(t, &agentCacheAncestry, func() ([]ancestorProcess, bool) {
		return []ancestorProcess{agentA, terminal}, true
	})
	snapA := newProvider(agentARaw).resolve()
	if snapA.State != StateReady || snapA.AgentID != 12 || collectCalls.Load() != 3 {
		t.Fatalf("agentA = %+v calls=%d", snapA, collectCalls.Load())
	}
	agentAKey := computeAgentCacheKeyForChain([]ancestorProcess{agentA, terminal})
	if got := waitKey(); got != agentAKey {
		t.Fatalf("agentA stored key = %q, want %q", got, agentAKey)
	}

	agentB := ancestorProcess{PID: 130, PPID: 50, StartTime: now.Add(-100 * time.Millisecond).UnixNano(), Comm: "agent-b"}
	agentBRaw := []byte(`{"agent":13,"match_tier":"high","os":"mac","execution_mode":"local","process":{"pid":130}}`)
	testseam.Swap(t, &agentCacheAncestry, func() ([]ancestorProcess, bool) {
		return []ancestorProcess{agentB, terminal}, true
	})
	snapB := newProvider(agentBRaw).resolve()
	if snapB.State != StateReady || snapB.AgentID != 13 || collectCalls.Load() != 4 {
		t.Fatalf("fresh agentB hit agentA cache: %+v calls=%d", snapB, collectCalls.Load())
	}
	agentBKey := computeAgentCacheKeyForChain([]ancestorProcess{agentB, terminal})
	if got := waitKey(); got != agentBKey || agentBKey == agentAKey {
		t.Fatalf("agentB stored key = %q, want isolated key %q", got, agentBKey)
	}
	// Re-checking AgentA still returns AgentA from cache without extra native collection.
	testseam.Swap(t, &agentCacheAncestry, func() ([]ancestorProcess, bool) {
		return []ancestorProcess{agentA, terminal}, true
	})
	if snapA2 := newProvider(agentARaw).resolve(); snapA2.State != StateReady || snapA2.AgentID != 12 || collectCalls.Load() != 4 {
		t.Fatalf("agentA cache overwritten: %+v calls=%d", snapA2, collectCalls.Load())
	}

	// 4. Scenario 3: HostAgent positive anchoring via process.pid writes both anchorKey
	// and primaryKey; transparent wrappers (sh/env/timeout/time) hit HostAgent, while
	// a freshly launched SubAgent (100ms old) MUST NOT hit HostAgent.
	hostRaw := []byte(`{"agent":7,"match_tier":"high","os":"mac","execution_mode":"local","process":{"pid":100}}`)
	batchScript := ancestorProcess{PID: 400, PPID: 100, StartTime: 4000, Comm: "python3"}
	testseam.Swap(t, &agentCacheAncestry, func() ([]ancestorProcess, bool) {
		return []ancestorProcess{batchScript, hostAgent}, true
	})
	hostAnchorSnap := newProvider(hostRaw).resolve()
	if hostAnchorSnap.State != StateReady || hostAnchorSnap.AgentID != 7 || collectCalls.Load() != 5 {
		t.Fatalf("host anchoring call = %+v calls=%d", hostAnchorSnap, collectCalls.Load())
	}
	anchorKey := computeAgentCacheKeyForChain([]ancestorProcess{hostAgent})
	scriptPrimaryKey := computeAgentCacheKeyForChain([]ancestorProcess{batchScript, hostAgent})
	k1, k2 := waitKey(), waitKey()
	if k1 != anchorKey || k2 != scriptPrimaryKey {
		t.Fatalf("anchored store keys = (%q, %q), want (%q, %q)", k1, k2, anchorKey, scriptPrimaryKey)
	}
	// Repeat call from the same script hits primaryKey directly.
	if repeat := newProvider(hostRaw).resolve(); repeat.State != StateReady || repeat.AgentID != 7 || collectCalls.Load() != 5 {
		t.Fatalf("repeat script call missed primary cache: %+v calls=%d", repeat, collectCalls.Load())
	}
	// Transparent wrappers under HostAgent hit the anchored HostAgent entry.
	for _, wrapper := range []string{"sh", "env", "timeout", "time"} {
		testseam.Swap(t, &agentCacheAncestry, func() ([]ancestorProcess, bool) {
			return []ancestorProcess{
				{PID: 9100, PPID: 200, StartTime: 9100, Comm: wrapper},
				shell,
				hostAgent,
			}, true
		})
		hit := newProvider(hostRaw).resolve()
		if hit.State != StateReady || hit.AgentID != 7 || collectCalls.Load() != 5 {
			t.Fatalf("transparent wrapper %q missed anchored HostAgent cache: %+v calls=%d", wrapper, hit, collectCalls.Load())
		}
	}
	// Freshly launched SubAgent (100ms old) under HostAgent MUST NOT hit HostAgent.
	subAgent := ancestorProcess{PID: 300, PPID: 200, StartTime: now.Add(-100 * time.Millisecond).UnixNano(), Comm: "sub-agent"}
	subAgentRaw := []byte(`{"agent":9,"match_tier":"high","os":"mac","execution_mode":"local","process":{"pid":300}}`)
	testseam.Swap(t, &agentCacheAncestry, func() ([]ancestorProcess, bool) {
		return []ancestorProcess{subAgent, shell, hostAgent}, true
	})
	subSnap := newProvider(subAgentRaw).resolve()
	if subSnap.State != StateReady || subSnap.AgentID != 9 || collectCalls.Load() != 6 {
		t.Fatalf("fresh SubAgent falsely hit HostAgent cache: %+v calls=%d", subSnap, collectCalls.Load())
	}
	subKey := computeAgentCacheKeyForChain([]ancestorProcess{subAgent, shell, hostAgent})
	if got := waitKey(); got != subKey {
		t.Fatalf("SubAgent stored key = %q, want %q", got, subKey)
	}

	// 5. Direct helper coverage: transparent-wrapper lookup walk, store key anchoring, and edge cases.
	exe := resolveAgentCacheExeIdentity()
	// Lookup penetrates leading transparent wrappers to hit anchored HostAgent.
	if cached, _, hit := lookupCachedAgentForChainWithIdentity([]ancestorProcess{
		{PID: 9200, PPID: 200, StartTime: 9200, Comm: "env"},
		shell,
		hostAgent,
	}, exe, loadCachedAgentSnapshot); !hit || cached.AgentID != 7 {
		t.Fatalf("transparent wrapper lookup walk = (%+v, %v), want AgentID=7 hit", cached, hit)
	}
	// Lookup stops immediately on any non-wrapper process even when HostAgent is cached above it.
	if _, _, hit := lookupCachedAgentForChainWithIdentity([]ancestorProcess{
		{PID: 9201, PPID: 200, StartTime: now.Add(-10 * time.Millisecond).UnixNano(), Comm: "python3"},
		shell,
		hostAgent,
	}, exe, loadCachedAgentSnapshot); hit {
		t.Fatal("non-wrapper process unexpectedly penetrated to HostAgent cache")
	}
	// Store keys for StateReady with empty primaryKey returns anchorKey alone.
	if keys := resolveAgentCacheStoreKeys([]ancestorProcess{batchScript, hostAgent}, "", exe, AgentSnapshot{State: StateReady, raw: hostRaw}); len(keys) != 1 || keys[0] != anchorKey {
		t.Fatalf("StateReady anchor-only store keys = %v, want [%s]", keys, anchorKey)
	}
	// Store keys for AgentUnknown skips only transparent wrappers (not unknown processes).
	if keys := resolveAgentCacheStoreKeys([]ancestorProcess{
		{PID: 9300, PPID: 50, StartTime: 9300, Comm: "env"},
		terminal,
	}, "ignored-wrapper-primary", exe, AgentSnapshot{State: AgentUnknown, raw: unknownRaw}); len(keys) != 1 || keys[0] != termKey {
		t.Fatalf("AgentUnknown wrapper store keys = %v, want [%s]", keys, termKey)
	}
	if keys := resolveAgentCacheStoreKeys([]ancestorProcess{
		{PID: 9301, PPID: 50, StartTime: 9301, Comm: "python3"},
		terminal,
	}, "py-primary", exe, AgentSnapshot{State: AgentUnknown, raw: unknownRaw}); len(keys) != 1 || keys[0] != "py-primary" {
		t.Fatalf("AgentUnknown non-wrapper store keys = %v, want [py-primary]", keys)
	}

	if got := extractMatchedAgentPID(nil); got != 0 {
		t.Fatalf("extractMatchedAgentPID(nil) = %d", got)
	}
	if got := extractMatchedAgentPID([]byte(`invalid`)); got != 0 {
		t.Fatalf("extractMatchedAgentPID(invalid) = %d", got)
	}
	if got := extractMatchedAgentPID([]byte(`{"process":{"pid":-1}}`)); got != 0 {
		t.Fatalf("extractMatchedAgentPID(-1) = %d", got)
	}
	if _, _, hit := lookupCachedAgentForChainWithIdentity(nil, exe, loadCachedAgentSnapshot); hit {
		t.Fatal("empty chain hit cache")
	}
	if keys := resolveAgentCacheStoreKeys(nil, "", exe, AgentSnapshot{State: StateError}); len(keys) != 0 {
		t.Fatalf("error snapshot produced store keys: %v", keys)
	}
	if keys := resolveAgentCacheStoreKeys(nil, "", exe, AgentSnapshot{State: StateReady, raw: hostRaw}); len(keys) != 0 {
		t.Fatalf("empty primaryKey and chain produced store keys: %v", keys)
	}

	// Fallback branch when ancestry fails but agentCacheKey succeeds.
	testseam.Swap(t, &agentCacheAncestry, func() ([]ancestorProcess, bool) { return nil, false })
	testseam.Swap(t, &agentCacheKey, func() (string, bool) { return anchorKey, true })
	beforeFallback := collectCalls.Load()
	fallbackHit := newProvider(hostRaw).resolve()
	if fallbackHit.State != StateReady || fallbackHit.AgentID != 7 || collectCalls.Load() != beforeFallback {
		t.Fatalf("agentCacheKey fallback missed cache: %+v calls=%d", fallbackHit, collectCalls.Load())
	}
}

type stubAgentCacheTempFile struct {
	*os.File
	writeErr error
	chmodErr error
	closeErr error
}

func (f *stubAgentCacheTempFile) Write(p []byte) (int, error) {
	if f.writeErr != nil {
		return 0, f.writeErr
	}
	return f.File.Write(p)
}

func (f *stubAgentCacheTempFile) Chmod(mode os.FileMode) error {
	if f.chmodErr != nil {
		return f.chmodErr
	}
	return f.File.Chmod(mode)
}

func (f *stubAgentCacheTempFile) Close() error {
	err := f.File.Close()
	if f.closeErr != nil {
		return f.closeErr
	}
	return err
}

func TestCrossPlatformCoverageAgentAncestryPIDReuseAndDeepNormalization(t *testing.T) {
	if agentCacheMaxDepth != 16 || agentCacheNormalizedMaxDepth != 6 {
		t.Fatalf("depths = (%d, %d), want (16, 6)", agentCacheMaxDepth, agentCacheNormalizedMaxDepth)
	}

	// Dead PPID reuse on hop 2+: parent started strictly after child must be rejected and stop walk.
	reused, ok := walkProcessAncestry(300, agentCacheMaxDepth, 1, 6000, func(pid int) (ancestorProcess, bool) {
		switch pid {
		case 300:
			return ancestorProcess{PID: 300, PPID: 200, StartTime: 5000, Comm: "cmd.exe"}, true
		case 200:
			return ancestorProcess{PID: 200, PPID: 100, StartTime: 4000, Comm: "host-agent.exe"}, true
		case 100:
			// PID 100 was reused by an unrelated process started later than PID 200.
			return ancestorProcess{PID: 100, PPID: 50, StartTime: 9000, Comm: "ghost-process.exe"}, true
		case 50:
			return ancestorProcess{PID: 50, PPID: 1, StartTime: 1000, Comm: "should-not-reach.exe"}, true
		default:
			return ancestorProcess{}, false
		}
	})
	if !ok || len(reused) != 2 || reused[0].PID != 300 || reused[1].PID != 200 {
		t.Fatalf("PID-reuse guard failed: ok=%v chain=%+v", ok, reused)
	}

	// First-hop direct parent PID reuse: firstParent.StartTime > selfStartTime must abandon cache path (nil, false).
	firstHopLookup := func(pid int) (ancestorProcess, bool) {
		switch pid {
		case 300:
			return ancestorProcess{PID: 300, PPID: 200, StartTime: 7000, Comm: "ghost-direct-parent.exe"}, true
		case 200:
			return ancestorProcess{PID: 200, PPID: 1, StartTime: 1000, Comm: "unrelated-ancestor.exe"}, true
		default:
			return ancestorProcess{}, false
		}
	}
	if chain, ok := walkProcessAncestry(300, agentCacheMaxDepth, 1, 5000, firstHopLookup); ok || chain != nil {
		t.Fatalf("first-hop PID reuse was not rejected: ok=%v chain=%+v", ok, chain)
	}

	// End-to-end agentProvider verification: first-hop PID reuse skips both cache lookup and store, running native collection directly.
	t.Setenv(disableAgentCacheEnv, "")
	var lookupCalls, storeCalls, collectCalls atomic.Int32
	testseam.Swap(t, &agentCacheAncestry, func() ([]ancestorProcess, bool) {
		return walkProcessAncestry(300, agentCacheMaxDepth, 1, 5000, firstHopLookup)
	})
	testseam.Swap(t, &agentCacheLookup, func(string) (AgentSnapshot, bool) {
		lookupCalls.Add(1)
		return AgentSnapshot{}, false
	})
	testseam.Swap(t, &agentCacheStore, func(string, AgentSnapshot) {
		storeCalls.Add(1)
	})
	p := &agentProvider{
		locate:   successfulLocator,
		timeout:  time.Second,
		useCache: true,
		collect: func(string, string) ([]byte, int32, error) {
			collectCalls.Add(1)
			return []byte(`{"agent":7,"match_tier":"high","os":"windows","execution_mode":"local"}`), 0, nil
		},
	}
	if snap := p.resolve(); snap.State != StateReady || snap.AgentID != 7 || collectCalls.Load() != 1 || lookupCalls.Load() != 0 || storeCalls.Load() != 0 {
		t.Fatalf("first-hop reuse provider = %+v collect=%d lookup=%d store=%d", snap, collectCalls.Load(), lookupCalls.Load(), storeCalls.Load())
	}

	// First-hop equal StartTime and unknown (0) StartTime on either side must pass conservatively and continue walking.
	for _, tc := range []struct {
		name        string
		selfStart   int64
		parentStart int64
	}{
		{"equal first-hop StartTime", 5000, 5000},
		{"self StartTime unavailable", 0, 5000},
		{"first parent StartTime unavailable", 5000, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			chain, ok := walkProcessAncestry(30, agentCacheMaxDepth, 1, tc.selfStart, func(pid int) (ancestorProcess, bool) {
				switch pid {
				case 30:
					return ancestorProcess{PID: 30, PPID: 20, StartTime: tc.parentStart, Comm: "cmd.exe"}, true
				case 20:
					return ancestorProcess{PID: 20, PPID: 1, StartTime: 2000, Comm: "host-agent.exe"}, true
				default:
					return ancestorProcess{}, false
				}
			})
			if !ok || len(chain) != 2 || chain[0].PID != 30 || chain[1].PID != 20 {
				t.Fatalf("%s truncated valid walk: ok=%v chain=%+v", tc.name, ok, chain)
			}
		})
	}

	// Equal StartTime or unknown (0) StartTime on hop 2+ must continue walking normally.
	monotonic, ok := walkProcessAncestry(30, agentCacheMaxDepth, 1, 2000, func(pid int) (ancestorProcess, bool) {
		switch pid {
		case 30:
			return ancestorProcess{PID: 30, PPID: 20, StartTime: 2000, Comm: "sh"}, true
		case 20:
			return ancestorProcess{PID: 20, PPID: 10, StartTime: 2000, Comm: "host"}, true
		case 10:
			return ancestorProcess{PID: 10, PPID: 5, StartTime: 0, Comm: "system"}, true
		case 5:
			return ancestorProcess{PID: 5, PPID: 1, StartTime: 1000, Comm: "init-parent"}, true
		default:
			return ancestorProcess{}, false
		}
	})
	if !ok || len(monotonic) != 4 {
		t.Fatalf("valid monotonic walk truncated: ok=%v chain=%+v", ok, monotonic)
	}

	// Deep transparent wrapper chain (> 6, <= 16) keeps stable SHA-256 key and preserves matchedPID.
	t.Setenv(disableAgentCacheEnv, "")
	realTail := []ancestorProcess{
		{PID: 500, PPID: 400, StartTime: 5000, Comm: "python3"},
		{PID: 400, PPID: 300, StartTime: 4000, Comm: "host-agent.exe"},
		{PID: 300, PPID: 200, StartTime: 3000, Comm: "launcher"},
		{PID: 200, PPID: 100, StartTime: 2000, Comm: "terminal"},
		{PID: 100, PPID: 50, StartTime: 1000, Comm: "explorer.exe"},
		{PID: 50, PPID: 40, StartTime: 500, Comm: "wininit.exe"},
		{PID: 40, PPID: 1, StartTime: 400, Comm: "smss.exe"},
	}
	wrappers := []ancestorProcess{
		{PID: 1008, PPID: 1007, StartTime: 10080, Comm: "bash.exe"},
		{PID: 1007, PPID: 1006, StartTime: 10070, Comm: "winpty-agent.exe"},
		{PID: 1006, PPID: 1005, StartTime: 10060, Comm: "winpty.exe"},
		{PID: 1005, PPID: 1004, StartTime: 10050, Comm: "OpenConsole.exe"},
		{PID: 1004, PPID: 1003, StartTime: 10040, Comm: "conhost.exe"},
		{PID: 1003, PPID: 1002, StartTime: 10030, Comm: "git-bash.exe"},
		{PID: 1002, PPID: 1001, StartTime: 10020, Comm: "git-cmd.exe"},
		{PID: 1001, PPID: 500, StartTime: 10010, Comm: "cmd.exe"},
	}
	deepChain := append(append([]ancestorProcess(nil), wrappers...), realTail...) // 15 entries <= 16
	shorterWrapperChain := append(append([]ancestorProcess(nil), wrappers[5:]...), realTail...)

	normDeep := normalizeAncestryForCache(deepChain)
	normShort := normalizeAncestryForCache(shorterWrapperChain)
	if len(normDeep) != agentCacheNormalizedMaxDepth {
		t.Fatalf("len(normDeep) = %d, want %d", len(normDeep), agentCacheNormalizedMaxDepth)
	}
	exe := resolveAgentCacheExeIdentity()
	keyDeep := computeAgentCacheKeyForChainWithIdentity(normDeep, exe)
	keyShort := computeAgentCacheKeyForChainWithIdentity(normShort, exe)
	if keyDeep != keyShort {
		t.Fatalf("extra outer wrappers drifted cache key: %q vs %q", keyDeep, keyShort)
	}

	// Verify matched host PID (400) remains inside normDeep and anchors cleanly.
	hostRaw := []byte(`{"agent":7,"match_tier":"high","os":"windows","execution_mode":"local","process":{"pid":400}}`)
	storeKeys := resolveAgentCacheStoreKeys(normDeep, keyDeep, exe, AgentSnapshot{State: StateReady, raw: hostRaw})
	wantAnchor := computeAgentCacheKeyForChainWithIdentity(normDeep[1:], exe)
	if len(storeKeys) != 2 || storeKeys[0] != wantAnchor || storeKeys[1] != keyDeep {
		t.Fatalf("deep normalized store keys = %v, want [%s %s]", storeKeys, wantAnchor, keyDeep)
	}
}

func TestCrossPlatformCoverageAgentCacheWindowsWrappersAndIsolation(t *testing.T) {
	t.Setenv(disableAgentCacheEnv, "")
	now := time.Unix(1_795_700_000, 0)
	cacheDir := t.TempDir()
	testseam.Swap(t, &userCacheDir, func() (string, error) { return cacheDir, nil })
	testseam.Swap(t, &agentCacheNow, func() time.Time { return now })

	hostAgent := ancestorProcess{PID: 100, PPID: 50, StartTime: 2000, Comm: "host-agent.exe"}
	testseam.Swap(t, &agentCacheAncestry, func() ([]ancestorProcess, bool) {
		return []ancestorProcess{hostAgent}, true
	})
	hostKey, ok := computeAgentCacheKey()
	if !ok {
		t.Fatal("expected hostKey")
	}

	// New Windows pure-transparent PTY/console/Git shell wrappers normalize to hostKey.
	for _, wrapper := range []string{
		"conhost", "conhost.exe", "CONHOST.EXE",
		"openconsole", "OpenConsole.exe",
		"winpty-agent", "winpty-agent.exe",
		"winpty", "winpty.exe",
		"git-bash", "git-bash.exe",
		"git-cmd", "GIT-CMD.EXE",
	} {
		if !isTransientWrapper(wrapper) {
			t.Fatalf("expected %q to be transient wrapper", wrapper)
		}
		testseam.Swap(t, &agentCacheAncestry, func() ([]ancestorProcess, bool) {
			return []ancestorProcess{
				{PID: 9001, PPID: 100, StartTime: 9001, Comm: wrapper},
				hostAgent,
			}, true
		})
		gotKey, ok := computeAgentCacheKey()
		if !ok || gotKey != hostKey {
			t.Fatalf("Windows wrapper %q changed cache key: got %q want %q", wrapper, gotKey, hostKey)
		}
	}

	// Strict cross-agent isolation redline: runtime/host/terminal processes must NEVER be transient wrappers.
	for _, forbidden := range []string{
		"node", "node.exe", "python", "python.exe", "python3", "py", "py.exe",
		"bun", "deno", "npx", "npm", "wt", "wt.exe", "code", "Code.exe",
		"explorer", "explorer.exe", "svchost", "svchost.exe", "sshd", "tmux", "screen",
	} {
		if isTransientWrapper(forbidden) {
			t.Fatalf("forbidden process %q must NOT be treated as transient wrapper", forbidden)
		}
	}

	// Regression: sibling agents under wt.exe / node.exe / python.exe stay strictly isolated.
	wtParent := ancestorProcess{PID: 50, PPID: 1, StartTime: 1000, Comm: "WindowsTerminal.exe"}
	wtShort := ancestorProcess{PID: 51, PPID: 50, StartTime: 1100, Comm: "wt.exe"}
	var collectCalls atomic.Int32
	newProv := func(raw []byte) *agentProvider {
		return &agentProvider{
			locate:   successfulLocator,
			timeout:  time.Second,
			useCache: true,
			collect: func(string, string) ([]byte, int32, error) {
				collectCalls.Add(1)
				return raw, 0, nil
			},
		}
	}
	unknownRaw := []byte(`{"agent":0,"match_tier":"none","os":"windows","execution_mode":"local"}`)
	agent1Raw := []byte(`{"agent":21,"match_tier":"high","os":"windows","execution_mode":"local","process":{"pid":601}}`)
	agent2Raw := []byte(`{"agent":22,"match_tier":"high","os":"windows","execution_mode":"local","process":{"pid":602}}`)

	testseam.Swap(t, &agentCacheAncestry, func() ([]ancestorProcess, bool) {
		return []ancestorProcess{
			{PID: 590, PPID: 51, StartTime: 1200, Comm: "OpenConsole.exe"},
			wtShort,
			wtParent,
		}, true
	})
	if snap := newProv(unknownRaw).resolve(); snap.State != AgentUnknown || collectCalls.Load() != 1 {
		t.Fatalf("wt baseline = %+v calls=%d", snap, collectCalls.Load())
	}

	// Agent 1 launched under node.exe -> OpenConsole.exe -> wt.exe must NOT hit wt's AgentUnknown.
	nodeAgent1 := ancestorProcess{PID: 601, PPID: 51, StartTime: now.Add(-100 * time.Millisecond).UnixNano(), Comm: "node.exe"}
	testseam.Swap(t, &agentCacheAncestry, func() ([]ancestorProcess, bool) {
		return []ancestorProcess{
			{PID: 611, PPID: 601, StartTime: now.Add(-50 * time.Millisecond).UnixNano(), Comm: "conhost.exe"},
			nodeAgent1,
			wtShort,
			wtParent,
		}, true
	})
	if snap := newProv(agent1Raw).resolve(); snap.State != StateReady || snap.AgentID != 21 || collectCalls.Load() != 2 {
		t.Fatalf("node agent1 reused wt cache: %+v calls=%d", snap, collectCalls.Load())
	}

	// Agent 2 launched under python.exe -> wt.exe must NOT hit Agent 1 or wt cache.
	pyAgent2 := ancestorProcess{PID: 602, PPID: 51, StartTime: now.Add(-100 * time.Millisecond).UnixNano(), Comm: "python.exe"}
	testseam.Swap(t, &agentCacheAncestry, func() ([]ancestorProcess, bool) {
		return []ancestorProcess{
			{PID: 612, PPID: 602, StartTime: now.Add(-50 * time.Millisecond).UnixNano(), Comm: "winpty-agent.exe"},
			pyAgent2,
			wtShort,
			wtParent,
		}, true
	})
	if snap := newProv(agent2Raw).resolve(); snap.State != StateReady || snap.AgentID != 22 || collectCalls.Load() != 3 {
		t.Fatalf("python agent2 reused foreign cache: %+v calls=%d", snap, collectCalls.Load())
	}

	// Default agentCacheKey is nil so failed ancestry lookup never re-runs full snapshot twice.
	var ancestryCalls atomic.Int32
	testseam.Swap(t, &agentCacheAncestry, func() ([]ancestorProcess, bool) {
		ancestryCalls.Add(1)
		return nil, false
	})
	if snap := newProv(agent1Raw).resolve(); snap.State != StateReady || ancestryCalls.Load() != 1 {
		t.Fatalf("failed ancestry triggered redundant lookup: calls=%d snap=%+v", ancestryCalls.Load(), snap)
	}
}

func TestCrossPlatformCoverageAgentCacheIORetryAndCreateTemp(t *testing.T) {
	if platformAgentCacheFileBusy(errors.New("plain error")) {
		t.Fatal("non-busy error classified as busy")
	}

	cacheDir := t.TempDir()
	now := time.Unix(1_795_700_000, 0)
	testseam.Swap(t, &userCacheDir, func() (string, error) { return cacheDir, nil })
	testseam.Swap(t, &agentCacheNow, func() time.Time { return now })

	key := "retry-key"
	validSnap := AgentSnapshot{State: StateReady, AgentID: 7, raw: []byte(`{"agent":7,"match_tier":"high","os":"windows","execution_mode":"local"}`)}
	storeCachedAgentSnapshot(key, validSnap)
	path, ok := agentCacheFilePath(key)
	if !ok {
		t.Fatal("expected cache path")
	}
	dir := filepath.Dir(path)

	// Verify atomic temp file write leaves no leftover .tmp files.
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.HasSuffix(entry.Name(), ".tmp") {
			t.Fatalf("unexpected leftover temp file: %s", entry.Name())
		}
	}

	busyErr := errors.New("sharing violation")
	var sleeps []time.Duration
	testseam.Swap(t, &agentCacheFileBusy, func(err error) bool { return errors.Is(err, busyErr) })
	testseam.Swap(t, &agentCacheSleep, func(d time.Duration) { sleeps = append(sleeps, d) })

	// 1. Read retry succeeds on 3rd attempt (after 2 busy failures).
	readAttempts := 0
	testseam.Swap(t, &agentCacheReadFile, func(p string) ([]byte, error) {
		readAttempts++
		if readAttempts <= 2 {
			return nil, busyErr
		}
		return os.ReadFile(p)
	})
	got, hit := loadCachedAgentSnapshot(key)
	if !hit || got.AgentID != 7 || readAttempts != 3 || len(sleeps) != 2 || sleeps[0] != 2*time.Millisecond || sleeps[1] != 5*time.Millisecond {
		t.Fatalf("read retry = hit:%v id:%d attempts:%d sleeps:%v", hit, got.AgentID, readAttempts, sleeps)
	}

	// 2. Read retry exhausts all 3 retries (4 total attempts) and returns miss.
	sleeps = nil
	readAttempts = 0
	testseam.Swap(t, &agentCacheReadFile, func(string) ([]byte, error) {
		readAttempts++
		return nil, busyErr
	})
	if _, hit := loadCachedAgentSnapshot(key); hit || readAttempts != 4 || len(sleeps) != 3 ||
		sleeps[0] != 2*time.Millisecond || sleeps[1] != 5*time.Millisecond || sleeps[2] != 10*time.Millisecond {
		t.Fatalf("read retry exhaustion = hit:%v attempts:%d sleeps:%v", hit, readAttempts, sleeps)
	}
	testseam.Swap(t, &agentCacheReadFile, os.ReadFile)

	// 3. Rename retry succeeds after transient sharing violation.
	key2 := "rename-retry-key"
	sleeps = nil
	renameAttempts := 0
	testseam.Swap(t, &agentCacheRenameFile, func(src, dst string) error {
		renameAttempts++
		if renameAttempts == 1 {
			return busyErr
		}
		return os.Rename(src, dst)
	})
	storeCachedAgentSnapshot(key2, validSnap)
	if renameAttempts != 2 || len(sleeps) != 1 || sleeps[0] != 2*time.Millisecond {
		t.Fatalf("rename retry = attempts:%d sleeps:%v", renameAttempts, sleeps)
	}
	if loaded, ok := loadCachedAgentSnapshot(key2); !ok || loaded.AgentID != 7 {
		t.Fatalf("key2 not stored after rename retry: ok=%v snap=%+v", ok, loaded)
	}

	// 4. Rename retry exhaustion removes the temporary file.
	key3 := "rename-exhaust-key"
	sleeps = nil
	renameAttempts = 0
	testseam.Swap(t, &agentCacheRenameFile, func(string, string) error {
		renameAttempts++
		return busyErr
	})
	storeCachedAgentSnapshot(key3, validSnap)
	if renameAttempts != 4 || len(sleeps) != 3 {
		t.Fatalf("rename exhaustion = attempts:%d sleeps:%v", renameAttempts, sleeps)
	}
	testseam.Swap(t, &agentCacheRenameFile, os.Rename)

	// 5. writeAgentCacheTempFile error cleanup branches: Write / Chmod / Close.
	for _, tc := range []struct {
		name string
		wrap func(*os.File) agentCacheTempFile
	}{
		{"write error", func(f *os.File) agentCacheTempFile {
			return &stubAgentCacheTempFile{File: f, writeErr: errors.New("write")}
		}},
		{"chmod error", func(f *os.File) agentCacheTempFile {
			return &stubAgentCacheTempFile{File: f, chmodErr: errors.New("chmod")}
		}},
		{"close error", func(f *os.File) agentCacheTempFile {
			return &stubAgentCacheTempFile{File: f, closeErr: errors.New("close")}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var createdPath string
			testseam.Swap(t, &agentCacheCreateTemp, func(d, pattern string) (agentCacheTempFile, error) {
				f, err := os.CreateTemp(d, pattern)
				if err != nil {
					return nil, err
				}
				createdPath = f.Name()
				return tc.wrap(f), nil
			})
			if tmpPath, err := writeAgentCacheTempFile(dir, []byte(`{}`)); err == nil || tmpPath != "" {
				t.Fatalf("expected error in %s, got %q %v", tc.name, tmpPath, err)
			}
			if _, err := os.Stat(createdPath); !os.IsNotExist(err) {
				t.Fatalf("temp file %q was not cleaned up on %s", createdPath, tc.name)
			}
		})
	}
}

func TestCrossPlatformCoverageAgentCacheSkipAnchorOverwriteAndLRU(t *testing.T) {
	t.Setenv(disableAgentCacheEnv, "")
	cacheDir := t.TempDir()
	now := time.Unix(1_795_700_000, 0)
	testseam.Swap(t, &userCacheDir, func() (string, error) { return cacheDir, nil })
	testseam.Swap(t, &agentCacheNow, func() time.Time { return now })

	var renames atomic.Int32
	testseam.Swap(t, &agentCacheRenameFile, func(src, dst string) error {
		renames.Add(1)
		return os.Rename(src, dst)
	})

	hostAgent := ancestorProcess{PID: 100, PPID: 1, StartTime: 1000, Comm: "host-agent.exe"}
	scriptA := ancestorProcess{PID: 201, PPID: 100, StartTime: 2000, Comm: "python.exe"}
	scriptB := ancestorProcess{PID: 202, PPID: 100, StartTime: 2100, Comm: "node.exe"}
	hostRaw := []byte(`{"agent":7,"match_tier":"high","os":"windows","execution_mode":"local","process":{"pid":100}}`)
	hostSnap := parseAgentResult(hostRaw, 0, nil)

	// 1. First store under scriptA writes both anchorKey and scriptA primaryKey.
	exe := resolveAgentCacheExeIdentity()
	anchorKey := computeAgentCacheKeyForChainWithIdentity([]ancestorProcess{hostAgent}, exe)
	primaryA := computeAgentCacheKeyForChainWithIdentity([]ancestorProcess{scriptA, hostAgent}, exe)
	for _, k := range resolveAgentCacheStoreKeys([]ancestorProcess{scriptA, hostAgent}, primaryA, exe, hostSnap) {
		storeCachedAgentSnapshot(k, hostSnap)
	}
	if renames.Load() != 2 {
		t.Fatalf("initial anchored writes = %d, want 2", renames.Load())
	}

	// 2. Second store under scriptB within 12h skips overwriting anchorKey and only writes primaryB.
	now = now.Add(agentCacheRefreshWindow - time.Minute)
	primaryB := computeAgentCacheKeyForChainWithIdentity([]ancestorProcess{scriptB, hostAgent}, exe)
	for _, k := range resolveAgentCacheStoreKeys([]ancestorProcess{scriptB, hostAgent}, primaryB, exe, hostSnap) {
		storeCachedAgentSnapshot(k, hostSnap)
	}
	if renames.Load() != 3 {
		t.Fatalf("second anchored writes = %d, want 3 (anchorKey skipped, primaryB written)", renames.Load())
	}

	// 3. Different State/AgentID within 12h must still overwrite immediately.
	changedSnap := parseAgentResult([]byte(`{"agent":9,"match_tier":"high","os":"windows","execution_mode":"local"}`), 0, nil)
	storeCachedAgentSnapshot(primaryB, changedSnap)
	if renames.Load() != 4 {
		t.Fatalf("changed AgentID did not overwrite: renames=%d", renames.Load())
	}
	if got, ok := loadCachedAgentSnapshot(primaryB); !ok || got.AgentID != 9 {
		t.Fatalf("primaryB after overwrite = %+v ok=%v", got, ok)
	}

	// 4. Once age >= 12h (remaining TTL <= 12h), anchorKey is refreshed normally.
	now = now.Add(2 * time.Minute) // total +12h01m from original creation
	storeCachedAgentSnapshot(anchorKey, hostSnap)
	if renames.Load() != 5 {
		t.Fatalf("anchorKey past 12h window was not refreshed: renames=%d", renames.Load())
	}

	// 5. Hot-key LRU Chtimes refresh and strict 24h TTL enforcement from CreatedAtUnix.
	lruDir := t.TempDir()
	baseNow := time.Unix(1_796_000_000, 0)
	now = baseNow
	testseam.Swap(t, &userCacheDir, func() (string, error) { return lruDir, nil })
	testseam.Swap(t, &agentCacheMaxEntries, 3)

	hotKey := "hot-session"
	storeCachedAgentSnapshot(hotKey, hostSnap)
	hotPath, _ := agentCacheFilePath(hotKey)
	if err := os.Chtimes(hotPath, baseNow, baseNow); err != nil {
		t.Fatal(err)
	}

	var touchCalls atomic.Int32
	testseam.Swap(t, &agentCacheChtimes, func(name string, atime, mtime time.Time) error {
		touchCalls.Add(1)
		return os.Chtimes(name, atime, mtime)
	})

	// Within 1h: read hit does NOT call Chtimes.
	now = baseNow.Add(30 * time.Minute)
	if snap, ok := loadCachedAgentSnapshot(hotKey); !ok || snap.AgentID != 7 || touchCalls.Load() != 0 {
		t.Fatalf("within-1h hit = ok:%v id:%d touches:%d", ok, snap.AgentID, touchCalls.Load())
	}

	// Add two newer cold entries at +40m and +50m.
	for idx, coldKey := range []string{"cold-1", "cold-2"} {
		tCold := baseNow.Add(time.Duration(40+idx*10) * time.Minute)
		now = tCold
		storeCachedAgentSnapshot(coldKey, hostSnap)
		p, _ := agentCacheFilePath(coldKey)
		_ = os.Chtimes(p, tCold, tCold)
	}

	// After > 1h: read hit refreshes ModTime via Chtimes (even if one call fails, hit still succeeds).
	now = baseNow.Add(2 * time.Hour)
	testseam.Swap(t, &agentCacheChtimes, func(string, time.Time, time.Time) error {
		return errors.New("chtimes denied")
	})
	if snap, ok := loadCachedAgentSnapshot(hotKey); !ok || snap.AgentID != 7 {
		t.Fatalf("chtimes error broke cache hit: ok=%v snap=%+v", ok, snap)
	}
	testseam.Swap(t, &agentCacheChtimes, func(name string, atime, mtime time.Time) error {
		touchCalls.Add(1)
		return os.Chtimes(name, atime, mtime)
	})
	if snap, ok := loadCachedAgentSnapshot(hotKey); !ok || snap.AgentID != 7 || touchCalls.Load() != 1 {
		t.Fatalf("after-1h hit did not touch ModTime: ok=%v id=%d touches=%d", ok, snap.AgentID, touchCalls.Load())
	}

	// Write a 4th entry to trigger pruning (max 3): hotKey survives, cold-1 (oldest ModTime) is evicted.
	now = baseNow.Add(3 * time.Hour)
	storeCachedAgentSnapshot("cold-3", hostSnap)
	p3, _ := agentCacheFilePath("cold-3")
	_ = os.Chtimes(p3, now, now)
	cold1Path, _ := agentCacheFilePath("cold-1")
	if _, err := os.Stat(hotPath); err != nil {
		t.Fatalf("active hot key was evicted by prune: %v", err)
	}
	if _, err := os.Stat(cold1Path); !os.IsNotExist(err) {
		t.Fatalf("oldest cold key was not evicted: err=%v", err)
	}

	// Strict 24h TTL invariant: touching ModTime at +23h MUST NOT extend expiration past CreatedAtUnix + 24h.
	now = baseNow.Add(23 * time.Hour)
	if snap, ok := loadCachedAgentSnapshot(hotKey); !ok || snap.AgentID != 7 {
		t.Fatalf("hotKey at +23h should still be valid: ok=%v snap=%+v", ok, snap)
	}
	info, err := os.Stat(hotPath)
	if err != nil || !info.ModTime().Equal(now) {
		t.Fatalf("hotKey ModTime not refreshed at +23h: err=%v mod=%v want=%v", err, info.ModTime(), now)
	}
	now = baseNow.Add(agentCacheTTL + time.Second)
	if _, ok := loadCachedAgentSnapshot(hotKey); ok {
		t.Fatal("hotKey expired past CreatedAtUnix+24h was still accepted after ModTime refresh")
	}
}
