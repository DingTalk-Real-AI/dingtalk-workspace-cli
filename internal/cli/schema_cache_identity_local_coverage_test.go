// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package cli

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"testing"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/schemacache"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/testseam"
)

func TestCrossPlatformCoverageSchemaCacheIdentityAndLocalRemaining(t *testing.T) {
	if schemaRaceInstrumentation {
		t.Skip("race:cli skips real-cache assembly coverage to stay inside the shard budget")
	}
	if got := (SchemaCacheOptions{}).cacheEdition(); got != "open" {
		t.Fatalf("empty cacheEdition = %q", got)
	}

	if err := validateSchemaCacheOptions(SchemaCacheOptions{
		AllowGenerate: true, Edition: "NOT VALID", GOOS: "linux", GOARCH: "amd64",
	}); err == nil {
		t.Fatal("invalid generated edition accepted")
	}
	if err := validateSchemaCacheOptions(SchemaCacheOptions{
		GOOS: "linux", GOARCH: "amd64", Identity: SchemaCacheIdentity{Edition: "open"},
	}); err == nil {
		t.Fatal("incomplete identity accepted")
	}

	if _, err := IdentityFromArtifacts("NOT VALID", SchemaCacheArtifacts{}); err == nil {
		t.Fatal("invalid edition identity accepted")
	}
	if _, err := IdentityFromArtifacts("open", SchemaCacheArtifacts{SourceHash: "nope"}); err == nil {
		t.Fatal("invalid source hash accepted")
	}
	badHex := "sha256:" + strings.Repeat("zz", 32)
	if _, err := IdentityFromArtifacts("open", SchemaCacheArtifacts{
		SourceHash: "sha256:" + strings.Repeat("ab", 32), SurfaceHash: badHex,
	}); err == nil {
		t.Fatal("invalid surface hash accepted")
	}
	if _, err := IdentityFromArtifacts("open", SchemaCacheArtifacts{
		SourceHash: "sha256:" + strings.Repeat("ab", 32), SurfaceHash: "sha256:" + strings.Repeat("cd", 32),
		Payload: []byte{0, 0},
	}); err == nil {
		t.Fatal("short payload pins accepted")
	}
	huge := make([]byte, 8)
	huge[3] = 100
	if _, err := IdentityFromArtifacts("open", SchemaCacheArtifacts{
		SourceHash: "sha256:" + strings.Repeat("ab", 32), SurfaceHash: "sha256:" + strings.Repeat("cd", 32),
		Payload: huge,
	}); err == nil {
		t.Fatal("overflow payload pins accepted")
	}

	t.Cleanup(restorePackageCLISchemaDeliveryForTest)
	restorePackageCLISchemaDeliveryForTest()
	loaded := deliverySchemaCatalog()
	artifacts, err := buildSchemaCacheArtifactsFromLoaded(loaded)
	if err != nil {
		t.Fatal(err)
	}
	testseam.Swap(t, &marshalSchemaCacheFileDescriptor, func() ([]byte, error) {
		return nil, errors.New("forced descriptor marshal")
	})
	if _, err := IdentityFromArtifacts("open", artifacts); err == nil {
		t.Fatal("forced descriptor marshal succeeded")
	}

	testseam.Swap(t, &marshalSchemaCacheFileDescriptor, marshalSchemaCacheFileDescriptorDefault)
	testseam.Swap(t, &readSchemaCacheBuildInfo, func() (*debug.BuildInfo, bool) { return nil, false })
	if _, err := IdentityFromArtifacts("open", artifacts); err != nil {
		t.Fatal(err)
	}
	testseam.Swap(t, &readSchemaCacheBuildInfo, func() (*debug.BuildInfo, bool) {
		return &debug.BuildInfo{Deps: []*debug.Module{{Path: "google.golang.org/protobuf", Version: "v1.36.11"}}}, true
	})
	identity, err := IdentityFromArtifacts("open", artifacts)
	if err != nil {
		t.Fatal(err)
	}
	if schemaCacheIdentityAbsent(identity) {
		t.Fatal("valid identity reported absent")
	}

	if LocalSchemaCacheIdentityFileName() != "identity.json" {
		t.Fatal("stable identity file name")
	}
	ensureSchemaCacheOpenable(t)
	if _, ok := TryLoadLocalSchemaCacheIdentity("  "); ok {
		t.Fatal("blank edition loaded")
	}
	coverageSchemaCacheHome(t)
	if _, ok := TryLoadLocalSchemaCacheIdentity("open"); ok {
		t.Fatal("missing cache loaded")
	}
	created, err := schemacache.Open("open")
	if err != nil {
		t.Fatal(err)
	}
	if err := created.Close(); err != nil {
		t.Fatal(err)
	}
	if _, ok := TryLoadLocalSchemaCacheIdentity("open"); ok {
		t.Fatal("empty cache sidecar loaded")
	}

	dir := t.TempDir()
	store := identityDirectory(dir)
	if _, err := loadLocalSchemaCacheIdentity(store); err == nil {
		t.Fatal("missing sidecar loaded")
	}
	legacy := filepath.Join(dir, "identity.legacyfp.json")
	if err := os.WriteFile(legacy, []byte(`{"version":1,"edition":"open"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := loadLocalSchemaCacheIdentity(store); err == nil {
		t.Fatal("legacy fingerprint sidecar loaded as primary identity")
	}
	name := filepath.Join(dir, LocalSchemaCacheIdentityFileName())
	if err := os.WriteFile(name, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := loadLocalSchemaCacheIdentity(store); err == nil {
		t.Fatal("garbage sidecar loaded")
	}
	if err := os.WriteFile(name, []byte(`{"version":99,"fingerprint":"ignored"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := loadLocalSchemaCacheIdentity(store); err == nil {
		t.Fatal("unsupported sidecar version loaded")
	}
	raw := identityToRaw(identity)
	running := schemaCacheBinaryDigest()
	record := localSchemaCacheIdentityRecord{
		Version: localSchemaCacheIdentityVersion,
		Edition: raw.Edition, SourceSHA256: "nope", SurfaceSHA256: raw.SurfaceSHA256, BuildID: raw.BuildID,
		MetaLength: raw.MetaLength, MetaSHA256: raw.MetaSHA256, RegistryLength: raw.RegistryLength,
		RegistrySHA256: raw.RegistrySHA256, PayloadLength: raw.PayloadLength, PayloadSHA256: raw.PayloadSHA256,
		PayloadIndexLength: raw.PayloadIndexLength, PayloadIndexSHA256: raw.PayloadIndexSHA256,
		// Matching binary_build_id is required to reach ParseIdentity validation.
		BinaryBuildID: hex.EncodeToString(running[:]),
	}
	body, err := json.Marshal(record)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(name, body, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := loadLocalSchemaCacheIdentity(store); err == nil {
		t.Fatal("invalid parsed sidecar loaded")
	}

	// clearSchemaTreeIdentities must no-op when the tree is missing or not a directory.
	clearSchemaTreeIdentities(filepath.Join(dir, "missing", "dws", "schema"))
	filePath := filepath.Join(dir, "not-a-dir")
	if err := os.WriteFile(filePath, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	clearSchemaTreeIdentities(filePath)
	// Real directory that is not .../dws/schema must hit the path-shape guard.
	wrongShape := filepath.Join(dir, "not-dws-schema")
	if err := os.MkdirAll(wrongShape, 0o700); err != nil {
		t.Fatal(err)
	}
	keep := filepath.Join(wrongShape, "identity.json")
	if err := os.WriteFile(keep, []byte(`{"version":1}`), 0o600); err != nil {
		t.Fatal(err)
	}
	clearSchemaTreeIdentities(wrongShape)
	if _, err := os.Stat(keep); err != nil {
		t.Fatalf("non-dws/schema identity.json was deleted: %v", err)
	}
	// schema under a non-dws parent is also rejected by the same guard.
	schemaNotUnderDWS := filepath.Join(dir, "other", "schema")
	if err := os.MkdirAll(schemaNotUnderDWS, 0o700); err != nil {
		t.Fatal(err)
	}
	clearSchemaTreeIdentities(schemaNotUnderDWS)

	// Relative cache env values must be ignored by invalidation base discovery.
	t.Setenv("DWS_SCHEMA_CACHE_DIR", "relative/cache")
	t.Setenv("DWS_SCHEMA_CACHE_SHARED_DIR", "also/relative")
	bases := schemaCacheInvalidationBases()
	for _, base := range bases {
		if !filepath.IsAbs(base) {
			t.Fatalf("relative invalidation base leaked: %q", base)
		}
		if base == "relative/cache" || base == "also/relative" {
			t.Fatalf("relative env base accepted: %q", base)
		}
	}
	// Clear relative overrides so later Open() uses coverageSchemaCacheHome again.
	t.Setenv("DWS_SCHEMA_CACHE_DIR", "")
	t.Setenv("DWS_SCHEMA_CACHE_SHARED_DIR", "")

	if err := persistLocalSchemaCacheIdentity(store, SchemaCacheIdentity{}); err == nil {
		t.Fatal("invalid persist succeeded")
	}
	if err := persistLocalSchemaCacheIdentity(store, identity); err != nil {
		t.Fatal(err)
	}
	if _, err := loadLocalSchemaCacheIdentity(store); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(legacy); !os.IsNotExist(err) {
		t.Fatalf("legacy fingerprint sidecar not cleaned: %v", err)
	}
	if info, err := os.Stat(name); err != nil || info.Size() == 0 {
		t.Fatalf("stable identity.json missing after persist: info=%v err=%v", info, err)
	}
	opened, err := schemacache.Open("open")
	if err != nil {
		t.Fatal(err)
	}
	if err := persistLocalSchemaCacheIdentity(identityStore(opened), identity); err != nil {
		t.Fatal(err)
	}
	if err := opened.Close(); err != nil {
		t.Fatal(err)
	}
	if loaded, ok := TryLoadLocalSchemaCacheIdentity("open"); !ok || loaded.Edition != identity.Edition {
		t.Fatalf("TryLoad after persist = %#v ok=%v", loaded, ok)
	}
	testseam.Swap(t, &createLocalIdentityTempFile, func(string, string) (localIdentityTempFile, error) {
		return nil, errors.New("create")
	})
	if err := persistLocalSchemaCacheIdentity(store, identity); err == nil {
		t.Fatal("create persist succeeded")
	}
	testseam.Swap(t, &createLocalIdentityTempFile, func(dir, pattern string) (localIdentityTempFile, error) {
		return os.CreateTemp(dir, pattern)
	})
	testseam.Swap(t, &schemaCacheJSONMarshal, func(any) ([]byte, error) { return nil, errors.New("forced json") })
	if err := persistLocalSchemaCacheIdentity(store, identity); err == nil {
		t.Fatal("forced json persist succeeded")
	}

	tmpName := filepath.Join(dir, "sidecar.tmp")
	testseam.Swap(t, &schemaCacheJSONMarshal, json.Marshal)
	testseam.Swap(t, &createLocalIdentityTempFile, func(string, string) (localIdentityTempFile, error) {
		return failLocalIdentityTemp{name: tmpName, chmod: errors.New("chmod")}, nil
	})
	if err := persistLocalSchemaCacheIdentity(store, identity); err == nil {
		t.Fatal("chmod persist succeeded")
	}
	testseam.Swap(t, &createLocalIdentityTempFile, func(string, string) (localIdentityTempFile, error) {
		return failLocalIdentityTemp{name: tmpName, write: errors.New("write")}, nil
	})
	if err := persistLocalSchemaCacheIdentity(store, identity); err == nil {
		t.Fatal("write persist succeeded")
	}
	testseam.Swap(t, &createLocalIdentityTempFile, func(string, string) (localIdentityTempFile, error) {
		return failLocalIdentityTemp{name: tmpName, sync: errors.New("sync")}, nil
	})
	if err := persistLocalSchemaCacheIdentity(store, identity); err == nil {
		t.Fatal("sync persist succeeded")
	}
	testseam.Swap(t, &createLocalIdentityTempFile, func(string, string) (localIdentityTempFile, error) {
		return failLocalIdentityTemp{name: tmpName, close: errors.New("close")}, nil
	})
	if err := persistLocalSchemaCacheIdentity(store, identity); err == nil {
		t.Fatal("close persist succeeded")
	}
	testseam.Swap(t, &createLocalIdentityTempFile, osCreateLocalIdentityTemp)
	testseam.Swap(t, &globLegacyIdentitySidecars, func(string) ([]string, error) {
		return nil, errors.New("glob")
	})
	if err := persistLocalSchemaCacheIdentity(store, identity); err != nil {
		t.Fatal(err)
	}
	blocked := filepath.Join(t.TempDir(), "blocked-identity")
	if err := os.Mkdir(blocked, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(blocked, LocalSchemaCacheIdentityFileName()), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := persistLocalSchemaCacheIdentity(identityDirectory(blocked), identity); err == nil {
		t.Fatal("rename onto identity.json directory succeeded")
	}
	testseam.Swap(t, &globLegacyIdentitySidecars, filepath.Glob)
	testseam.Swap(t, &globLegacyIdentitySidecars, func(string) ([]string, error) {
		return []string{filepath.Join(dir, LocalSchemaCacheIdentityFileName()), filepath.Join(dir, "identity.stale.json")}, nil
	})
	testseam.Swap(t, &removeLegacyIdentitySidecar, func(string) error { return errors.New("remove") })
	if err := persistLocalSchemaCacheIdentity(store, identity); err != nil {
		t.Fatal(err)
	}
}

func osCreateLocalIdentityTemp(dir, pattern string) (localIdentityTempFile, error) {
	return os.CreateTemp(dir, pattern)
}

func TestCrossPlatformCoverageSchemaCachePublishGeneratedRemaining(t *testing.T) {
	if schemaRaceInstrumentation {
		t.Skip("race:cli skips live schema assembly coverage to stay inside the shard budget")
	}
	ensureSchemaCacheOpenable(t)
	t.Cleanup(restorePackageCLISchemaDeliveryForTest)
	restorePackageCLISchemaDeliveryForTest()
	r := newSchemaCacheRuntime(SchemaCacheOptions{AllowGenerate: true, Edition: "open"})
	r.publishGeneratedOrMatching(nil, loadedSchemaCatalog{})
	r.publishGeneratedOrMatching(&schemacache.Cache{}, loadedSchemaCatalog{})

	loaded := deliverySchemaCatalog()
	coverageSchemaCacheHome(t)
	goos, goarch := coverageCacheGOOSARCH()
	if err := RegisterSchemaCacheOptions(SchemaCacheOptions{
		Enabled: true, AllowGenerate: true, Edition: "open", GOOS: goos, GOARCH: goarch,
		RuntimeEligible: func() bool { return true },
	}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = RegisterSchemaCacheOptions(SchemaCacheOptions{}) })
	registered := activeSchemaCacheRuntime()
	if registered == nil {
		t.Fatal("allow-generate runtime missing")
	}
	cache, err := schemacache.Open("open")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cache.Close() })
	registered.publishGeneratedOrMatching(cache, loaded)
	if !schemaCacheIdentityReady(registered.optionsSnapshot().Identity) {
		t.Fatal("generated identity was not adopted")
	}

	invalid := r.optionsSnapshot()
	invalid.Edition = "NOT VALID"
	r.storeOptions(invalid)
	r.publishGeneratedOrMatching(cache, loaded)

	artifacts, err := buildSchemaCacheArtifactsFromLoaded(loaded)
	if err != nil {
		t.Fatal(err)
	}
	matching := coverageIdentityFromArtifacts(t, artifacts)
	matching.Edition = ""
	matching.BuildID = [sha256.Size]byte{}
	matched := r.optionsSnapshot()
	matched.Identity = matching
	r.storeOptions(matched)
	r.publishGeneratedOrMatching(cache, loaded)
}

func TestCrossPlatformCoverageLocalIdentityIgnoresFingerprintLeftoversAndRepublishes(t *testing.T) {
	if schemaRaceInstrumentation {
		t.Skip("race:cli skips real-cache assembly coverage to stay inside the shard budget")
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
	cache, err := schemacache.Open("open")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cache.Close() })
	legacy := filepath.Join(cache.Directory(), "identity.oldfingerprint.json")
	if err := os.WriteFile(legacy, []byte(`{"version":1,"fingerprint":"old"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := loadLocalSchemaCacheIdentity(identityStore(cache)); err == nil {
		t.Fatal("legacy fingerprint sidecar loaded")
	}
	loaded := deliverySchemaCatalog()
	activeSchemaCacheRuntime().publishGeneratedOrMatching(cache, loaded)
	if _, err := os.Stat(legacy); !os.IsNotExist(err) {
		t.Fatalf("legacy sidecar remained: %v", err)
	}
	identity, err := loadLocalSchemaCacheIdentity(identityStore(cache))
	if err != nil {
		t.Fatal(err)
	}
	stale := identity
	stale.SourceSHA256 = sha256.Sum256([]byte("stale-live-declarations"))
	if err := persistLocalSchemaCacheIdentity(identityStore(cache), stale); err != nil {
		t.Fatal(err)
	}
	activeSchemaCacheRuntime().publishGeneratedOrMatching(cache, loaded)
	refreshed, err := loadLocalSchemaCacheIdentity(identityStore(cache))
	if err != nil {
		t.Fatal(err)
	}
	if refreshed.SourceSHA256 == stale.SourceSHA256 {
		t.Fatal("live mismatch did not regenerate identity.json")
	}
	if refreshed.BuildID != identity.BuildID {
		t.Fatalf("regenerated build %x want %x", refreshed.BuildID, identity.BuildID)
	}
}

type failLocalIdentityTemp struct {
	name  string
	chmod error
	write error
	sync  error
	close error
}

func (f failLocalIdentityTemp) Chmod(os.FileMode) error { return f.chmod }
func (f failLocalIdentityTemp) Write(p []byte) (int, error) {
	if f.write != nil {
		return 0, f.write
	}
	return len(p), nil
}
func (f failLocalIdentityTemp) Sync() error  { return f.sync }
func (f failLocalIdentityTemp) Close() error { return f.close }
func (f failLocalIdentityTemp) Name() string { return f.name }

// TestCrossPlatformCoverageCacheEditionPrefersRequest pins the requested
// edition as the cache-directory binding: an identity loaded from disk must
// never substitute its own edition for the one the process asked for.
func TestCrossPlatformCoverageCacheEditionPrefersRequest(t *testing.T) {
	if got := (SchemaCacheOptions{Edition: "open", Identity: SchemaCacheIdentity{Edition: "beta"}}).cacheEdition(); got != "open" {
		t.Fatalf("sidecar identity overrode requested edition: %q", got)
	}
	if got := (SchemaCacheOptions{Identity: SchemaCacheIdentity{Edition: "beta"}}).cacheEdition(); got != "beta" {
		t.Fatalf("identity edition dropped without a request: %q", got)
	}
	if !schemaCacheEditionMatches(" Beta ", "beta") || schemaCacheEditionMatches("beta", "open") {
		t.Fatal("schemaCacheEditionMatches normalization changed")
	}
}

// TestCrossPlatformCoverageLocalIdentityBindsRequestedEdition pins that a
// well-formed sidecar copied from another edition's directory is a plain
// miss: identity binds the (directory, record) edition pair, so the foreign
// edition's artifacts cannot authenticate as the requested edition.
func TestCrossPlatformCoverageLocalIdentityBindsRequestedEdition(t *testing.T) {
	if schemaRaceInstrumentation {
		t.Skip("race:cli skips real-cache assembly coverage to stay inside the shard budget")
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
	cache, err := schemacache.Open("open")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cache.Close() })
	activeSchemaCacheRuntime().publishGeneratedOrMatching(cache, deliverySchemaCatalog())
	identity, err := loadLocalSchemaCacheIdentity(identityStore(cache))
	if err != nil {
		t.Fatal(err)
	}
	if identity.Edition != "open" {
		t.Fatalf("published identity edition = %q, want open", identity.Edition)
	}
	foreign := identity
	foreign.Edition = "beta"
	if err := persistLocalSchemaCacheIdentity(identityStore(cache), foreign); err != nil {
		t.Fatal(err)
	}
	if loaded, ok := TryLoadLocalSchemaCacheIdentity("open"); ok {
		t.Fatalf("foreign-edition sidecar loaded as %q", loaded.Edition)
	}
	if err := persistLocalSchemaCacheIdentity(identityStore(cache), identity); err != nil {
		t.Fatal(err)
	}
	if loaded, ok := TryLoadLocalSchemaCacheIdentity("open"); !ok || loaded.Edition != "open" {
		t.Fatalf("matching sidecar rejected: ok=%v edition=%q", ok, loaded.Edition)
	}
}
