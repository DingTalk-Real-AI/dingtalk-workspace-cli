// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package cli

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/buildversion"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/schemacache"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/testseam"
)

func TestCrossPlatformCoverageInvalidateSchemaCacheIdentitiesScopedToDWSSchema(t *testing.T) {
	root := t.TempDir()
	schemaTree := filepath.Join(root, "dws", "schema", "abcd", "v1")
	foreignTree := filepath.Join(root, "other-app")
	if err := os.MkdirAll(schemaTree, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(foreignTree, 0o700); err != nil {
		t.Fatal(err)
	}
	keep := filepath.Join(foreignTree, "identity.json")
	drop := filepath.Join(schemaTree, "identity.json")
	legacy := filepath.Join(schemaTree, "identity.old.json")
	wide := filepath.Join(root, "identity.json")
	for _, p := range []string{keep, drop, legacy, wide} {
		if err := os.WriteFile(p, []byte("{\"version\":1}\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	testseam.Swap(t, &schemaCacheUserCacheDir, func() (string, error) { return root, nil })
	testseam.Protect(t, &schemaCacheRuntimeGOOS)
	t.Setenv("DWS_SCHEMA_CACHE_DIR", root)
	t.Setenv("DWS_SCHEMA_CACHE_SHARED_DIR", "")
	t.Setenv("ProgramData", filepath.Join(root, "ProgramData"))

	for _, goos := range []string{"linux", "darwin", "windows", runtime.GOOS, "plan9"} {
		schemaCacheRuntimeGOOS = func() string { return goos }
		_ = schemaCacheInvalidationBases()
	}
	schemaCacheRuntimeGOOS = func() string { return runtime.GOOS }

	// Relative env values must be rejected by IsAbs before they enter the base list.
	t.Setenv("DWS_SCHEMA_CACHE_DIR", "relative/cache")
	t.Setenv("DWS_SCHEMA_CACHE_SHARED_DIR", "./also-relative")
	for _, base := range schemaCacheInvalidationBases() {
		if !filepath.IsAbs(base) {
			t.Fatalf("relative invalidation base leaked: %q", base)
		}
	}
	t.Setenv("DWS_SCHEMA_CACHE_DIR", root)
	t.Setenv("DWS_SCHEMA_CACHE_SHARED_DIR", "")

	InvalidatePersistedSchemaCacheIdentities()

	if _, err := os.Stat(drop); !os.IsNotExist(err) {
		t.Fatalf("dws/schema identity.json remained: %v", err)
	}
	if _, err := os.Stat(legacy); !os.IsNotExist(err) {
		t.Fatalf("legacy identity sidecar remained: %v", err)
	}
	if _, err := os.Stat(keep); err != nil {
		t.Fatalf("foreign identity.json was deleted: %v", err)
	}
	if _, err := os.Stat(wide); err != nil {
		t.Fatalf("wide-base identity.json was deleted: %v", err)
	}
}

func TestCrossPlatformCoverageUpgradeInvalidationClearsPersistedIdentityForABRegeneration(t *testing.T) {
	if schemaRaceInstrumentation {
		t.Skip("race:cli skips real-cache assembly coverage to stay inside the shard budget")
	}
	if !schemacache.PersistentBackendEnabled(runtime.GOOS, runtime.GOARCH) {
		t.Skip("persistent cache backend is intentionally disabled on this target")
	}
	ensureSchemaCacheOpenable(t)
	t.Cleanup(restorePackageCLISchemaDeliveryForTest)
	restorePackageCLISchemaDeliveryForTest()
	coverageSchemaCacheHome(t)
	goos, goarch := coverageCacheGOOSARCH()

	if err := RegisterSchemaCacheOptions(SchemaCacheOptions{
		Enabled: true, AllowGenerate: true, Edition: "open", GOOS: goos, GOARCH: goarch,
		RuntimeEligible: func() bool { return true },
	}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = RegisterSchemaCacheOptions(SchemaCacheOptions{}) })

	loaded := deliverySchemaCatalog()
	runtime := activeSchemaCacheRuntime()
	if runtime == nil {
		t.Fatal("runtime missing")
	}
	opened, err := runtime.opened()
	if err != nil {
		t.Fatal(err)
	}
	runtime.publishGeneratedOrMatching(opened, loaded)
	identity := runtime.optionsSnapshot().Identity
	if !schemaCacheIdentityReady(identity) {
		t.Fatal("identity A was not generated")
	}
	identityPath := filepath.Join(opened.Directory(), LocalSchemaCacheIdentityFileName())
	if _, err := os.Stat(identityPath); err != nil {
		t.Fatalf("identity.json missing after publish: %v", err)
	}

	// Simulate binary B after upgrade invalidation: sidecar cleared, AllowGenerate
	// remains true, ResolveMeta regenerates from live declarations.
	InvalidatePersistedSchemaCacheIdentities()
	if _, err := os.Stat(identityPath); !os.IsNotExist(err) {
		t.Fatalf("upgrade invalidation left identity.json: %v", err)
	}

	restorePackageCLISchemaDeliveryForTest()
	if err := RegisterSchemaCacheOptions(SchemaCacheOptions{
		Enabled: true, AllowGenerate: true, Edition: "open", GOOS: goos, GOARCH: goarch,
		RuntimeEligible: func() bool { return true },
	}); err != nil {
		t.Fatal(err)
	}
	if _, ok := SchemaCacheFastPathIdentity(); ok {
		t.Fatal("cleared identity must not enable fast path before regeneration")
	}
	meta, ok := ResolveMeta("calendar event create")
	if !ok || meta.Identity.Canonical != "calendar.create_calendar_event" {
		t.Fatalf("post-invalidation ResolveMeta = %#v ok=%v", meta, ok)
	}
	if _, ok := SchemaCacheFastPathIdentity(); !ok {
		t.Fatal("binary B did not regenerate identity after upgrade invalidation")
	}
	if _, err := os.Stat(identityPath); err != nil {
		t.Fatalf("regenerated identity.json missing: %v", err)
	}
	_ = identity
}

func TestCrossPlatformCoverageBinaryBuildIDMismatchMissesWithoutInvalidatingSidecar(t *testing.T) {
	dir := t.TempDir()
	store := identityDirectory(dir)

	stampA := sha256.Sum256([]byte("binary-stamp-A"))
	stampB := sha256.Sum256([]byte("binary-stamp-B"))
	testseam.Swap(t, &schemaCacheBinaryDigest, func() [sha256.Size]byte { return stampA })

	identity := coverageSchemaCacheIdentity()
	if err := persistLocalSchemaCacheIdentity(store, identity); err != nil {
		t.Fatal(err)
	}
	identityPath := filepath.Join(dir, LocalSchemaCacheIdentityFileName())
	payload, err := os.ReadFile(identityPath)
	if err != nil {
		t.Fatal(err)
	}
	var record localSchemaCacheIdentityRecord
	if err := json.Unmarshal(payload, &record); err != nil {
		t.Fatal(err)
	}
	if record.BinaryBuildID != hex.EncodeToString(stampA[:]) {
		t.Fatalf("persisted binary_build_id = %q want stamp A", record.BinaryBuildID)
	}
	if _, err := loadLocalSchemaCacheIdentity(store); err != nil {
		t.Fatalf("stamp A must load its own sidecar: %v", err)
	}

	// Keep cache artifacts + identity.json written by binary A; run as binary B.
	testseam.Swap(t, &schemaCacheBinaryDigest, func() [sha256.Size]byte { return stampB })
	if _, err := loadLocalSchemaCacheIdentity(store); err == nil {
		t.Fatal("binary B must not load binary A's identity sidecar")
	}
	// The lock-free load must not delete the sidecar: a concurrent publisher's
	// rename-over commit could be destroyed. Cleanup belongs to repair/publish
	// or InvalidatePersistedSchemaCacheIdentities.
	if _, err := os.Stat(identityPath); err != nil {
		t.Fatalf("mismatched identity.json must survive a lock-free miss: %v", err)
	}

	// Binary B regenerates a sidecar bound to its own stamp (not A's schema seal).
	identityB := coverageSchemaCacheIdentity()
	identityB.BuildID = sha256.Sum256([]byte("binary-B-build"))
	if err := persistLocalSchemaCacheIdentity(store, identityB); err != nil {
		t.Fatal(err)
	}
	refreshed, err := loadLocalSchemaCacheIdentity(store)
	if err != nil {
		t.Fatal(err)
	}
	if refreshed.BuildID != identityB.BuildID {
		t.Fatalf("regenerated build %x want %x", refreshed.BuildID, identityB.BuildID)
	}
	payload, err = os.ReadFile(identityPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(payload, &record); err != nil {
		t.Fatal(err)
	}
	if record.BinaryBuildID != hex.EncodeToString(stampB[:]) {
		t.Fatalf("regenerated binary_build_id = %q want stamp B", record.BinaryBuildID)
	}
}

func TestCrossPlatformCoverageUnstampedExeMaterialABMissWithoutInvalidate(t *testing.T) {
	// Real Digest path: unstamped stamp + injected ExecutableMaterial (stands in
	// for path/size/mtime metadata fingerprints A vs B) must miss A's sidecar
	// without calling Invalidate* and without reading whole executables.
	testseam.Swap(t, &schemaCacheBinaryDigest, buildversion.Digest)

	v, c, bt := buildversion.CurrentStampForTest()
	t.Cleanup(func() { buildversion.Set(v, c, bt) })
	buildversion.Set("dev", "unknown", "unknown")

	dir := t.TempDir()
	store := identityDirectory(dir)
	testseam.Swap(t, &buildversion.ExecutableMaterial, func() []byte { return []byte("process-exe-A") })
	sealA := buildversion.Digest()
	identity := coverageSchemaCacheIdentity()
	if err := persistLocalSchemaCacheIdentity(store, identity); err != nil {
		t.Fatal(err)
	}
	identityPath := filepath.Join(dir, LocalSchemaCacheIdentityFileName())
	payload, err := os.ReadFile(identityPath)
	if err != nil {
		t.Fatal(err)
	}
	var record localSchemaCacheIdentityRecord
	if err := json.Unmarshal(payload, &record); err != nil {
		t.Fatal(err)
	}
	if record.BinaryBuildID != hex.EncodeToString(sealA[:]) {
		t.Fatalf("persisted binary_build_id = %q want seal A", record.BinaryBuildID)
	}
	if loaded, err := loadLocalSchemaCacheIdentity(store); err != nil {
		t.Fatalf("exe A must load its own sidecar: %v", err)
	} else if loaded.BuildID != identity.BuildID {
		t.Fatalf("loaded build %x want %x", loaded.BuildID, identity.BuildID)
	}

	// Replace process as binary B: keep identity.json + artifacts on disk; do
	// not call InvalidatePersistedSchemaCacheIdentities.
	testseam.Swap(t, &buildversion.ExecutableMaterial, func() []byte { return []byte("process-exe-B") })
	sealB := buildversion.Digest()
	if sealA == sealB {
		t.Fatal("unstamped Digest must differ across exe materials")
	}
	if _, err := loadLocalSchemaCacheIdentity(store); err == nil {
		t.Fatal("binary B must not load binary A's identity sidecar")
	}
	if _, err := os.Stat(identityPath); err != nil {
		t.Fatalf("mismatched identity.json must survive a lock-free miss: %v", err)
	}

	identityB := coverageSchemaCacheIdentity()
	identityB.BuildID = sha256.Sum256([]byte("binary-B-build-from-exe"))
	if err := persistLocalSchemaCacheIdentity(store, identityB); err != nil {
		t.Fatal(err)
	}
	refreshed, err := loadLocalSchemaCacheIdentity(store)
	if err != nil {
		t.Fatal(err)
	}
	if refreshed.BuildID != identityB.BuildID {
		t.Fatalf("regenerated build %x want %x", refreshed.BuildID, identityB.BuildID)
	}
	payload, err = os.ReadFile(identityPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(payload, &record); err != nil {
		t.Fatal(err)
	}
	if record.BinaryBuildID != hex.EncodeToString(sealB[:]) {
		t.Fatalf("regenerated binary_build_id = %q want seal B", record.BinaryBuildID)
	}
}

func TestCrossPlatformCoverageLegacyBinaryBuildIDRejected(t *testing.T) {
	dir := t.TempDir()
	store := identityDirectory(dir)
	stamp := sha256.Sum256([]byte("running-binary-stamp"))
	testseam.Swap(t, &schemaCacheBinaryDigest, func() [sha256.Size]byte { return stamp })

	identity := coverageSchemaCacheIdentity()
	if err := persistLocalSchemaCacheIdentity(store, identity); err != nil {
		t.Fatal(err)
	}
	identityPath := filepath.Join(dir, LocalSchemaCacheIdentityFileName())
	payload, err := os.ReadFile(identityPath)
	if err != nil {
		t.Fatal(err)
	}
	var record localSchemaCacheIdentityRecord
	if err := json.Unmarshal(payload, &record); err != nil {
		t.Fatal(err)
	}
	// Legacy sidecar: omit binary_build_id (pre-stamp field).
	record.BinaryBuildID = ""
	legacy, err := json.Marshal(record)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(identityPath, append(legacy, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := loadLocalSchemaCacheIdentity(store); err == nil {
		t.Fatal("legacy sidecar without binary_build_id must be rejected")
	}
	if _, err := os.Stat(identityPath); err != nil {
		t.Fatalf("legacy identity.json must survive a lock-free miss: %v", err)
	}

	// Explicit mismatch without going through persist (tampered stamp).
	other := sha256.Sum256([]byte("other-binary"))
	record.BinaryBuildID = hex.EncodeToString(other[:])
	tampered, err := json.Marshal(record)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(identityPath, append(tampered, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := loadLocalSchemaCacheIdentity(store); err == nil {
		t.Fatal("mismatched binary_build_id must be rejected")
	}
	if _, err := os.Stat(identityPath); err != nil {
		t.Fatalf("mismatched identity.json must survive a lock-free miss: %v", err)
	}
}

func TestConcurrentBinaryBuildIDReadersDoNotDestroyPublishedSidecar(t *testing.T) {
	dir := t.TempDir()
	store := identityDirectory(dir)

	stampA := sha256.Sum256([]byte("concurrent-stamp-A"))
	stampB := sha256.Sum256([]byte("concurrent-stamp-B"))
	// All seam swaps complete before the goroutines start so the test stays
	// race-clean under -race.
	testseam.Swap(t, &schemaCacheBinaryDigest, func() [sha256.Size]byte { return stampA })
	identityA := coverageSchemaCacheIdentity()
	if err := persistLocalSchemaCacheIdentity(store, identityA); err != nil {
		t.Fatal(err)
	}
	testseam.Swap(t, &schemaCacheBinaryDigest, func() [sha256.Size]byte { return stampB })
	identityB := coverageSchemaCacheIdentity()
	identityB.BuildID = sha256.Sum256([]byte("concurrent-binary-B-build"))

	identityPath := filepath.Join(dir, LocalSchemaCacheIdentityFileName())

	const readers = 4
	const publisherRounds = 25
	var wg sync.WaitGroup
	for i := 0; i < readers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < publisherRounds*2; j++ {
				// Mismatch (A on disk) is a miss and must not delete; once a
				// publisher's rename-over lands it must load cleanly.
				_, _ = loadLocalSchemaCacheIdentity(store)
			}
		}()
	}
	for p := 0; p < 2; p++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < publisherRounds; j++ {
				if err := persistLocalSchemaCacheIdentity(store, identityB); err != nil {
					t.Errorf("publish: %v", err)
					return
				}
			}
		}()
	}
	wg.Wait()

	if _, err := os.Stat(identityPath); err != nil {
		t.Fatalf("published sidecar was destroyed by concurrent lock-free readers: %v", err)
	}
	loaded, err := loadLocalSchemaCacheIdentity(store)
	if err != nil {
		t.Fatalf("published sidecar must load after the race: %v", err)
	}
	if loaded.BuildID != identityB.BuildID {
		t.Fatalf("loaded build %x want %x", loaded.BuildID, identityB.BuildID)
	}
	payload, err := os.ReadFile(identityPath)
	if err != nil {
		t.Fatal(err)
	}
	var record localSchemaCacheIdentityRecord
	if err := json.Unmarshal(payload, &record); err != nil {
		t.Fatal(err)
	}
	if record.BinaryBuildID != hex.EncodeToString(stampB[:]) {
		t.Fatalf("final binary_build_id = %q want stamp B", record.BinaryBuildID)
	}
}

func TestCrossPlatformCoverageInvalidateSymlinkedUserCacheBase(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("Unix user cache aliases")
	}
	base := t.TempDir()
	alias := filepath.Join(t.TempDir(), "cache")
	if err := os.Symlink(base, alias); err != nil {
		t.Fatal(err)
	}
	tree := filepath.Join(base, "dws", "schema", "edition", "v1")
	if err := os.MkdirAll(tree, 0o700); err != nil {
		t.Fatal(err)
	}
	name := filepath.Join(tree, "identity.json")
	if err := os.WriteFile(name, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	testseam.Swap(t, &schemaCacheUserCacheDir, func() (string, error) { return alias, nil })
	t.Setenv("DWS_SCHEMA_CACHE_DIR", "")
	t.Setenv("DWS_SCHEMA_CACHE_SHARED_DIR", "")
	InvalidatePersistedSchemaCacheIdentities()
	if _, err := os.Stat(name); !os.IsNotExist(err) {
		t.Fatalf("identity under user cache alias survived invalidation: %v", err)
	}
}

func TestCrossPlatformCoverageInvalidateRejectsSymlinkedCacheComponents(t *testing.T) {
	root := t.TempDir()
	outside := filepath.Join(root, "outside")
	outsideEdition := filepath.Join(outside, "dws", "schema", "abcd", "v1")
	if err := os.MkdirAll(outsideEdition, 0o700); err != nil {
		t.Fatal(err)
	}
	sentinel := filepath.Join(outsideEdition, "identity.json")
	if err := os.WriteFile(sentinel, []byte("{\"version\":1}\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	testseam.Swap(t, &schemaCacheUserCacheDir, func() (string, error) { return root, nil })
	t.Setenv("DWS_SCHEMA_CACHE_DIR", root)
	t.Setenv("DWS_SCHEMA_CACHE_SHARED_DIR", "")
	t.Setenv("ProgramData", filepath.Join(root, "ProgramData"))

	// An intermediate dws component pointing outside the cache base must not
	// redirect the recursive identity cleanup.
	base := filepath.Join(root, "linked-base")
	if err := os.MkdirAll(base, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outside, "dws"), filepath.Join(base, "dws")); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DWS_SCHEMA_CACHE_DIR", base)
	InvalidatePersistedSchemaCacheIdentities()
	if _, err := os.Stat(sentinel); err != nil {
		t.Fatalf("outside identity.json was deleted through the dws symlink: %v", err)
	}

	// A symlinked schema leaf must not redirect cleanup either.
	leafBase := filepath.Join(root, "leaf-base")
	if err := os.MkdirAll(filepath.Join(leafBase, "dws"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outside, "dws", "schema"), filepath.Join(leafBase, "dws", "schema")); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DWS_SCHEMA_CACHE_DIR", leafBase)
	InvalidatePersistedSchemaCacheIdentities()
	if _, err := os.Stat(sentinel); err != nil {
		t.Fatalf("outside identity.json was deleted through the schema symlink: %v", err)
	}
}

func TestCrossPlatformCoverageInvalidateSkipsSymlinkedIdentityEntries(t *testing.T) {
	root := t.TempDir()
	edition := filepath.Join(root, "dws", "schema", "abcd", "v1")
	if err := os.MkdirAll(edition, 0o700); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(root, "outside-identity.json")
	if err := os.WriteFile(outside, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(edition, "identity.json")); err != nil {
		t.Fatal(err)
	}
	legacy := filepath.Join(edition, "identity.old.json")
	if err := os.WriteFile(legacy, []byte("drop"), 0o600); err != nil {
		t.Fatal(err)
	}

	testseam.Swap(t, &schemaCacheUserCacheDir, func() (string, error) { return filepath.Join(root, "unused"), nil })
	t.Setenv("DWS_SCHEMA_CACHE_DIR", root)
	t.Setenv("DWS_SCHEMA_CACHE_SHARED_DIR", "")
	t.Setenv("ProgramData", filepath.Join(root, "ProgramData"))

	clearSchemaTreeIdentities(filepath.Join(root, "dws", "schema"))

	if _, err := os.Stat(filepath.Join(edition, "identity.json")); err != nil {
		t.Fatalf("symlinked identity entry was removed: %v", err)
	}
	got, err := os.ReadFile(outside)
	if err != nil || string(got) != "keep" {
		t.Fatalf("outside target through symlinked identity entry = %q, %v", got, err)
	}
	if _, err := os.Stat(legacy); !os.IsNotExist(err) {
		t.Fatalf("legacy regular identity sidecar remained: %v", err)
	}
}
