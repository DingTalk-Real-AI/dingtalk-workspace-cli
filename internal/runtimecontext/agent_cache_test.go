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

	stored := make(chan struct{}, 4)
	testseam.Swap(t, &agentCacheStore, func(key string, snapshot AgentSnapshot) {
		storeCachedAgentSnapshot(key, snapshot)
		stored <- struct{}{}
	})
	waitStored := func() {
		t.Helper()
		select {
		case <-stored:
		case <-time.After(time.Second):
			t.Fatal("async cache store did not complete")
		}
	}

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
	if first.State != StateReady || first.AgentID != 7 || calls.Load() != 1 {
		t.Fatalf("first = %+v calls=%d", first, calls.Load())
	}
	waitStored()

	second := newCachingProvider().resolve()
	if second.State != StateReady || second.AgentID != 7 || second.OS != "mac" || string(second.JSON()) != string(raw) || calls.Load() != 1 {
		t.Fatalf("second = %+v calls=%d", second, calls.Load())
	}

	t.Setenv(disableAgentCacheEnv, "1")
	bypass := newCachingProvider().resolve()
	if bypass.State != StateReady || calls.Load() != 2 {
		t.Fatalf("bypass = %+v calls=%d", bypass, calls.Load())
	}
	t.Setenv(disableAgentCacheEnv, "")

	now = now.Add(agentCacheTTL + time.Second)
	expired := newCachingProvider().resolve()
	if expired.State != StateReady || calls.Load() != 3 {
		t.Fatalf("expired = %+v calls=%d", expired, calls.Load())
	}
	waitStored()
}

func TestCrossPlatformCoverageAgentCacheWriteDoesNotBlockAndLateResultIsNotCached(t *testing.T) {
	t.Run("blocked cache write still delivers native result", func(t *testing.T) {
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
		t.Cleanup(func() {
			close(release)
			select {
			case <-finished:
			case <-time.After(time.Second):
			}
		})

		p := &agentProvider{
			locate:   successfulLocator,
			timeout:  80 * time.Millisecond,
			useCache: true,
			collect: func(string, string) ([]byte, int32, error) {
				return []byte(`{"agent":7,"match_tier":"high","os":"mac","execution_mode":"local"}`), 0, nil
			},
		}
		got := p.resolve()
		if got.State != StateReady || got.AgentID != 7 {
			t.Fatalf("blocked cache write broke recognition: %+v", got)
		}
		select {
		case <-started:
		case <-time.After(time.Second):
			t.Fatal("expected async cache store to start")
		}
	})

	t.Run("late native result after timeout is not persisted", func(t *testing.T) {
		cacheDir := t.TempDir()
		testseam.Swap(t, &userCacheDir, func() (string, error) { return cacheDir, nil })
		testseam.Swap(t, &agentCacheAncestry, func() ([]ancestorProcess, bool) {
			return []ancestorProcess{{PID: 6161, PPID: 1, StartTime: 222, Comm: "host"}}, true
		})
		t.Setenv(disableAgentCacheEnv, "")

		var storeCalls atomic.Int32
		testseam.Swap(t, &agentCacheStore, func(key string, snapshot AgentSnapshot) {
			storeCalls.Add(1)
			storeCachedAgentSnapshot(key, snapshot)
		})

		release, completed := make(chan struct{}), make(chan struct{})
		p := &agentProvider{
			locate:   successfulLocator,
			timeout:  10 * time.Millisecond,
			useCache: true,
			collect: func(string, string) ([]byte, int32, error) {
				defer close(completed)
				<-release
				return []byte(`{"agent":7,"match_tier":"high","os":"mac","execution_mode":"local"}`), 0, nil
			},
		}

		got := p.resolve()
		if got.State != StateTimeout || got.ErrorCategory != "collection_timeout" || got.AgentID != 0 {
			t.Fatalf("expected timeout snapshot, got %+v", got)
		}
		close(release)
		<-completed

		if storeCalls.Load() != 0 {
			t.Fatalf("late native result triggered %d cache stores", storeCalls.Load())
		}
		key, ok := computeAgentCacheKey()
		if !ok {
			t.Fatal("expected cache key")
		}
		if _, hit := loadCachedAgentSnapshot(key); hit {
			t.Fatal("late native result was persisted to cache")
		}
	})

	t.Run("blocked cache lookup respects collection timeout", func(t *testing.T) {
		testseam.Swap(t, &agentCacheKey, func() (string, bool) { return "blocked-key", true })
		started, release, finished := make(chan struct{}), make(chan struct{}), make(chan struct{})
		testseam.Swap(t, &agentCacheLookup, func(string) (AgentSnapshot, bool) {
			close(started)
			defer close(finished)
			<-release
			return AgentSnapshot{State: StateReady, AgentID: 7}, true
		})
		t.Cleanup(func() {
			close(release)
			select {
			case <-finished:
			case <-time.After(time.Second):
			}
		})

		p := &agentProvider{
			locate:   successfulLocator,
			timeout:  15 * time.Millisecond,
			useCache: true,
			collect: func(string, string) ([]byte, int32, error) {
				t.Error("native collect should not run during blocked lookup")
				return nil, 0, nil
			},
		}
		got := p.resolve()
		if got.State != StateTimeout || got.ErrorCategory != "collection_timeout" {
			t.Fatalf("expected timeout during blocked lookup, got %+v", got)
		}
		select {
		case <-started:
		case <-time.After(time.Second):
			t.Fatal("expected cache lookup to start")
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
	if _, ok := walkProcessAncestry(1, 4, 2, func(int) (ancestorProcess, bool) { return ancestorProcess{}, true }); ok {
		t.Fatal("accepted pid below minPID")
	}
	if _, ok := walkProcessAncestry(10, 0, 2, func(int) (ancestorProcess, bool) { return ancestorProcess{}, true }); ok {
		t.Fatal("accepted zero maxDepth")
	}
	if _, ok := walkProcessAncestry(10, 4, 2, func(int) (ancestorProcess, bool) { return ancestorProcess{}, false }); ok {
		t.Fatal("accepted failed lookup")
	}
	cyclic, ok := walkProcessAncestry(10, 6, 2, func(pid int) (ancestorProcess, bool) {
		if pid == 10 {
			return ancestorProcess{PID: 10, PPID: 20}, true
		}
		return ancestorProcess{PID: 20, PPID: 10}, true
	})
	if !ok || len(cyclic) != 2 {
		t.Fatalf("cyclic walk = %+v, %v", cyclic, ok)
	}
	rooted, ok := walkProcessAncestry(10, 6, 2, func(pid int) (ancestorProcess, bool) {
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

	// WriteFile failure branch.
	validSnap := AgentSnapshot{State: StateReady, raw: []byte(`{"agent":7,"match_tier":"high"}`)}
	testseam.Swap(t, &agentCacheWriteFile, func(string, []byte, os.FileMode) error { return errors.New("disk full") })
	storeCachedAgentSnapshot(key, validSnap)
	testseam.Swap(t, &agentCacheWriteFile, os.WriteFile)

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

func TestCrossPlatformCoverageAgentCacheAnchoringAndWrapperPenetration(t *testing.T) {
	t.Setenv(disableAgentCacheEnv, "")
	testseam.Swap(t, &agentCacheProcessAge, func(proc ancestorProcess, now time.Time) (time.Duration, bool) {
		return unixNanoProcessAge(proc.StartTime, now)
	})
	now := time.Unix(1_795_700_000, 0)
	host := ancestorProcess{
		PID:       100,
		PPID:      1,
		StartTime: now.Add(-time.Hour).UnixNano(),
		Comm:      "host-agent",
	}
	longShell := ancestorProcess{
		PID:       200,
		PPID:      100,
		StartTime: now.Add(-30 * time.Minute).UnixNano(),
		Comm:      "zsh",
	}

	// 1. Extended passthrough wrappers normalize to the same host key.
	testseam.Swap(t, &agentCacheAncestry, func() ([]ancestorProcess, bool) {
		return []ancestorProcess{host}, true
	})
	hostKey, ok := computeAgentCacheKey()
	if !ok {
		t.Fatal("expected host cache key")
	}
	for _, wrapper := range []string{
		"env", "/usr/bin/env", "timeout", "gtimeout", "nice", "nohup",
		"time", "xargs", "stdbuf", "setsid", "-env", "timeout.exe",
	} {
		testseam.Swap(t, &agentCacheAncestry, func() ([]ancestorProcess, bool) {
			return []ancestorProcess{
				{PID: 9001, PPID: 200, StartTime: now.Add(-100 * time.Millisecond).UnixNano(), Comm: wrapper},
				longShell,
				host,
			}, true
		})
		gotKey, ok := computeAgentCacheKey()
		if !ok || gotKey != hostKey {
			t.Fatalf("wrapper %q changed cache key: got %q want %q", wrapper, gotKey, hostKey)
		}
	}

	// 2. Short-lived script (<5s) anchors cache to matched process.pid without writing a throwaway key,
	// and a subsequent fresh short-lived script penetrates through itself and a long-lived shell to hit the anchor.
	cacheDir := t.TempDir()
	testseam.Swap(t, &userCacheDir, func() (string, error) { return cacheDir, nil })
	testseam.Swap(t, &agentCacheNow, func() time.Time { return now })

	storedKeys := make(chan string, 8)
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

	hostRaw := []byte(`{"agent":7,"match_tier":"high","os":"mac","execution_mode":"local","process":{"pid":100}}`)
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

	shortPy1 := ancestorProcess{PID: 201, PPID: 200, StartTime: now.Add(-150 * time.Millisecond).UnixNano(), Comm: "python3"}
	testseam.Swap(t, &agentCacheAncestry, func() ([]ancestorProcess, bool) {
		return []ancestorProcess{shortPy1, longShell, host}, true
	})
	first := newProvider(hostRaw).resolve()
	if first.State != StateReady || first.AgentID != 7 || collectCalls.Load() != 1 {
		t.Fatalf("first short-lived script = %+v calls=%d", first, collectCalls.Load())
	}
	anchorKey := computeAgentCacheKeyForChain([]ancestorProcess{host})
	if gotStored := waitKey(); gotStored != anchorKey {
		t.Fatalf("stored key = %q, want anchored host key %q", gotStored, anchorKey)
	}
	select {
	case extra := <-storedKeys:
		t.Fatalf("short-lived wrapper unexpectedly wrote extra key %q", extra)
	case <-time.After(30 * time.Millisecond):
	}

	// Next invocation from a different short-lived node process penetrates to the anchored host key.
	shortNode := ancestorProcess{PID: 202, PPID: 200, StartTime: now.Add(-200 * time.Millisecond).UnixNano(), Comm: "node"}
	testseam.Swap(t, &agentCacheAncestry, func() ([]ancestorProcess, bool) {
		return []ancestorProcess{shortNode, longShell, host}, true
	})
	second := newProvider(hostRaw).resolve()
	if second.State != StateReady || second.AgentID != 7 || collectCalls.Load() != 1 {
		t.Fatalf("second short-lived script missed anchor cache: %+v calls=%d", second, collectCalls.Load())
	}

	// 3. Long-lived nested agent (>=5s) MUST NOT penetrate into outer host cache.
	nestedAgent := ancestorProcess{PID: 300, PPID: 200, StartTime: now.Add(-10 * time.Second).UnixNano(), Comm: "nested-agent"}
	nestedRaw := []byte(`{"agent":9,"match_tier":"high","os":"mac","execution_mode":"local","process":{"pid":300}}`)
	testseam.Swap(t, &agentCacheAncestry, func() ([]ancestorProcess, bool) {
		return []ancestorProcess{nestedAgent, longShell, host}, true
	})
	nested := newProvider(nestedRaw).resolve()
	if nested.State != StateReady || nested.AgentID != 9 || collectCalls.Load() != 2 {
		t.Fatalf("long-lived nested agent penetrated outer cache: %+v calls=%d", nested, collectCalls.Load())
	}
	nestedPrimaryKey := computeAgentCacheKeyForChain([]ancestorProcess{nestedAgent, longShell, host})
	if gotStored := waitKey(); gotStored != nestedPrimaryKey {
		t.Fatalf("nested agent stored key = %q, want %q", gotStored, nestedPrimaryKey)
	}

	// 4. Long-lived non-agent batch script (>=5s) whose matched process.pid is the outer host
	// writes both anchorKey and primaryKey, then hits primaryKey directly on subsequent calls.
	longScript := ancestorProcess{PID: 400, PPID: 100, StartTime: now.Add(-10 * time.Minute).UnixNano(), Comm: "python3"}
	testseam.Swap(t, &agentCacheAncestry, func() ([]ancestorProcess, bool) {
		return []ancestorProcess{longScript, host}, true
	})
	batch1 := newProvider(hostRaw).resolve()
	if batch1.State != StateReady || batch1.AgentID != 7 || collectCalls.Load() != 3 {
		t.Fatalf("long-lived batch script first call = %+v calls=%d", batch1, collectCalls.Load())
	}
	k1, k2 := waitKey(), waitKey()
	longScriptPrimary := computeAgentCacheKeyForChain([]ancestorProcess{longScript, host})
	if k1 != anchorKey || k2 != longScriptPrimary {
		t.Fatalf("long-lived script stored keys = (%q, %q), want (%q, %q)", k1, k2, anchorKey, longScriptPrimary)
	}
	batch2 := newProvider(hostRaw).resolve()
	if batch2.State != StateReady || batch2.AgentID != 7 || collectCalls.Load() != 3 {
		t.Fatalf("long-lived batch script second call missed primary cache: %+v calls=%d", batch2, collectCalls.Load())
	}

	// 5. Ephemeral wrapper returning AgentUnknown anchors to the first long-lived ancestor
	// so consecutive short-lived scripts in non-agent terminals also hit cache without throwaway files.
	terminalHost := ancestorProcess{PID: 600, PPID: 1, StartTime: now.Add(-time.Hour).UnixNano(), Comm: "terminal-host"}
	unknownRaw := []byte(`{"agent":0,"match_tier":"none","os":"mac","execution_mode":"local"}`)
	beforeUnknown := collectCalls.Load()
	testseam.Swap(t, &agentCacheAncestry, func() ([]ancestorProcess, bool) {
		return []ancestorProcess{
			{PID: 601, PPID: 200, StartTime: now.Add(-100 * time.Millisecond).UnixNano(), Comm: "python3"},
			longShell,
			terminalHost,
		}, true
	})
	unk1 := newProvider(unknownRaw).resolve()
	if unk1.State != AgentUnknown || collectCalls.Load() != beforeUnknown+1 {
		t.Fatalf("unknown first short-lived script = %+v calls=%d", unk1, collectCalls.Load())
	}
	terminalAnchorKey := computeAgentCacheKeyForChain([]ancestorProcess{terminalHost})
	if gotStored := waitKey(); gotStored != terminalAnchorKey {
		t.Fatalf("unknown stored key = %q, want terminal anchor %q", gotStored, terminalAnchorKey)
	}
	testseam.Swap(t, &agentCacheAncestry, func() ([]ancestorProcess, bool) {
		return []ancestorProcess{
			{PID: 602, PPID: 200, StartTime: now.Add(-150 * time.Millisecond).UnixNano(), Comm: "node"},
			longShell,
			terminalHost,
		}, true
	})
	unk2 := newProvider(unknownRaw).resolve()
	if unk2.State != AgentUnknown || collectCalls.Load() != beforeUnknown+1 {
		t.Fatalf("unknown second short-lived script missed terminal anchor: %+v calls=%d", unk2, collectCalls.Load())
	}

	// 6. Missing StartTime (0) or future clock rollback fails closed and does NOT penetrate.
	for _, tc := range []struct {
		name  string
		start int64
	}{
		{name: "missing start time", start: 0},
		{name: "clock rollback", start: now.Add(10 * time.Second).UnixNano()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := collectCalls.Load()
			proc := ancestorProcess{PID: 500, PPID: 100, StartTime: tc.start, Comm: "python3"}
			testseam.Swap(t, &agentCacheAncestry, func() ([]ancestorProcess, bool) {
				return []ancestorProcess{proc, host}, true
			})
			got := newProvider(unknownRaw).resolve()
			if got.State != AgentUnknown || collectCalls.Load() != before+1 {
				t.Fatalf("%s unexpectedly penetrated outer host cache: %+v calls=%d", tc.name, got, collectCalls.Load())
			}
			_ = waitKey()
		})
	}

	// 6. Edge branches on direct helpers.
	if got := extractMatchedAgentPID(nil); got != 0 {
		t.Fatalf("extractMatchedAgentPID(nil) = %d", got)
	}
	if got := extractMatchedAgentPID([]byte(`invalid`)); got != 0 {
		t.Fatalf("extractMatchedAgentPID(invalid) = %d", got)
	}
	if got := extractMatchedAgentPID([]byte(`{"process":{"pid":-1}}`)); got != 0 {
		t.Fatalf("extractMatchedAgentPID(-1) = %d", got)
	}
	if _, _, hit := lookupCachedAgentForChainWithIdentity(nil, agentCacheExeIdentity{}, now, loadCachedAgentSnapshot); hit {
		t.Fatal("empty chain hit cache")
	}
	if keys := resolveAgentCacheStoreKeys(nil, "", agentCacheExeIdentity{}, AgentSnapshot{State: StateError}, now); len(keys) != 0 {
		t.Fatalf("error snapshot produced store keys: %v", keys)
	}
	if keys := resolveAgentCacheStoreKeys(nil, "", agentCacheExeIdentity{}, AgentSnapshot{State: StateReady, raw: hostRaw}, now); len(keys) != 0 {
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

func TestCrossPlatformCoverageProcessAgeHelpers(t *testing.T) {
	now := time.Unix(1_795_700_000, 500_000_000)

	// Darwin/Windows Unix-nanosecond processAge helper.
	if age, ok := unixNanoProcessAge(now.Add(-2*time.Second).UnixNano(), now); !ok || age != 2*time.Second {
		t.Fatalf("unixNanoProcessAge valid = (%v, %v), want (2s, true)", age, ok)
	}
	if age, ok := unixNanoProcessAge(0, now); ok || age != 0 {
		t.Fatalf("unixNanoProcessAge zero = (%v, %v), want (0, false)", age, ok)
	}
	if age, ok := unixNanoProcessAge(-100, now); ok || age != 0 {
		t.Fatalf("unixNanoProcessAge negative = (%v, %v), want (0, false)", age, ok)
	}
	if age, ok := unixNanoProcessAge(now.Add(time.Second).UnixNano(), now); ok || age != 0 {
		t.Fatalf("unixNanoProcessAge future = (%v, %v), want (0, false)", age, ok)
	}

	// Linux /proc/stat btime parser.
	sampleProcStat := []byte("cpu  100 200 300\nintr 1 2\nbtime 1795600000\nprocesses 42\n")
	if btime, ok := parseLinuxBootTime(sampleProcStat); !ok || btime != 1_795_600_000 {
		t.Fatalf("parseLinuxBootTime valid = (%d, %v), want (1795600000, true)", btime, ok)
	}
	for _, bad := range [][]byte{
		[]byte("cpu 1 2 3\n"),
		[]byte("btime notanumber\n"),
		[]byte("btime 0\n"),
		[]byte("btime -5\n"),
	} {
		if btime, ok := parseLinuxBootTime(bad); ok || btime != 0 {
			t.Fatalf("parseLinuxBootTime(%q) = (%d, %v), want (0, false)", bad, btime, ok)
		}
	}

	// Linux clock-ticks processAge helper (including long uptime without int64 overflow).
	const btime = int64(1_795_600_000)
	const clkTck = int64(100)
	// Process started at btime + 99998.50s => 2s before now (1795700000.5s).
	startTicks := int64(99998*100 + 50)
	if age, ok := linuxTicksProcessAge(startTicks, btime, clkTck, now); !ok || age != 2*time.Second {
		t.Fatalf("linuxTicksProcessAge short-lived = (%v, %v), want (2s, true)", age, ok)
	}
	// Long uptime (>1200 days) must not overflow ticks * time.Second.
	longUptimeSec := int64(1200 * 86400)
	longNow := time.Unix(btime+longUptimeSec+10, 0)
	longTicks := longUptimeSec * clkTck
	if age, ok := linuxTicksProcessAge(longTicks, btime, clkTck, longNow); !ok || age != 10*time.Second {
		t.Fatalf("linuxTicksProcessAge long uptime = (%v, %v), want (10s, true)", age, ok)
	}
	// Fail-closed invalid inputs & clock rollback.
	if _, ok := linuxTicksProcessAge(0, btime, clkTck, now); ok {
		t.Fatal("accepted zero startTicks")
	}
	if _, ok := linuxTicksProcessAge(100, 0, clkTck, now); ok {
		t.Fatal("accepted zero btime")
	}
	if _, ok := linuxTicksProcessAge(100, btime, 0, now); ok {
		t.Fatal("accepted zero clkTck")
	}
	if _, ok := linuxTicksProcessAge(100001*100, btime, clkTck, now); ok {
		t.Fatal("accepted future startTicks (clock rollback)")
	}
}
