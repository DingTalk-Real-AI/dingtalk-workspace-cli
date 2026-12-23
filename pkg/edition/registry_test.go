// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package edition

import (
	"reflect"
	"slices"
	"sync"
	"testing"
)

func resetRegisteredForTest(t *testing.T) {
	t.Helper()
	prevHooks := Get()

	registryMu.Lock()
	prevStatic := append([]ServerInfo(nil), registeredStaticServers...)
	prevSupp := append([]ServerInfo(nil), registeredSupplementServers...)
	prevVisible := append([]string(nil), registeredVisibleProducts...)
	registeredStaticServers = nil
	registeredSupplementServers = nil
	registeredVisibleProducts = nil
	registryMu.Unlock()

	Override(defaultHooks())

	t.Cleanup(func() {
		registryMu.Lock()
		registeredStaticServers = prevStatic
		registeredSupplementServers = prevSupp
		registeredVisibleProducts = prevVisible
		registryMu.Unlock()
		Override(prevHooks)
	})
}

func assertEditionPanics(t *testing.T, name string, fn func()) {
	t.Helper()
	defer func() {
		if r := recover(); r == nil {
			t.Fatalf("%s: expected panic, got nil", name)
		}
	}()
	fn()
}

func TestCrossPlatformCoverageEditionUpdatePreservesFieldsAndNoOpNil(t *testing.T) {
	resetRegisteredForTest(t)

	before := Get()
	Update(nil)
	if Get() != before {
		t.Fatal("Update(nil) should be a no-op")
	}

	RegisterStaticServer(ServerInfo{
		ID:       "custom-static-update",
		Name:     "Custom Static",
		Endpoint: "https://example.invalid/static",
		Prefixes: []string{"custom-static-update"},
	})
	RegisterSupplementServer(ServerInfo{
		ID:       "custom-supp-update",
		Name:     "Custom Supp",
		Endpoint: "https://example.invalid/supp",
		Prefixes: []string{"custom-supp-update"},
	})
	RegisterVisibleProduct("custom-visible-update")

	Update(func(h *Hooks) {
		h.Name = "updated-overlay"
		h.ScenarioCode = "SCENARIO_X"
	})

	after := Get()
	if after == before {
		t.Fatal("Update must publish a copied Hooks struct")
	}
	if before.Name != "open" {
		t.Fatalf("Update mutated previous Hooks pointer: before.Name = %q", before.Name)
	}
	if after.Name != "updated-overlay" || after.ScenarioCode != "SCENARIO_X" {
		t.Fatalf("Update fields = (%q, %q), want (updated-overlay, SCENARIO_X)", after.Name, after.ScenarioCode)
	}
	if after.MergeHeaders == nil {
		t.Fatal("Update dropped existing MergeHeaders hook")
	}
	if !hasServerID(after.StaticServers(), "custom-static-update") {
		t.Fatal("Update lost registered static server")
	}
	if !hasServerID(after.SupplementServers(), "custom-supp-update") {
		t.Fatal("Update lost registered supplement server")
	}
	if !slices.Contains(after.VisibleProducts(), "custom-visible-update") {
		t.Fatal("Update lost registered visible product")
	}

	// Custom Override still replaces hooks cleanly without leaking registered servers.
	Override(&Hooks{
		Name: "isolated",
		SupplementServers: func() []ServerInfo {
			return []ServerInfo{{ID: "only-one", Endpoint: "https://example.invalid/only"}}
		},
	})
	if got := Get().SupplementServers(); len(got) != 1 || got[0].ID != "only-one" {
		t.Fatalf("Override SupplementServers = %#v, want only-one", got)
	}
}

func TestCrossPlatformCoverageEditionIncrementalServerRegistration(t *testing.T) {
	resetRegisteredForTest(t)

	// Register out of alphabetical order to verify deterministic ordering.
	staticBPrefixes := []string{"custom-b", "cb"}
	RegisterStaticServer(ServerInfo{
		ID:       "custom-b",
		Name:     "Custom B",
		Endpoint: "https://example.invalid/b",
		Prefixes: staticBPrefixes,
	})
	RegisterStaticServer(ServerInfo{
		ID:       "custom-a",
		Name:     "Custom A",
		Endpoint: "https://example.invalid/a",
		Prefixes: []string{"custom-a"},
	})
	// Mutating caller slice must not affect stored registration.
	staticBPrefixes[0] = "mutated"

	suppBPrefixes := []string{"supp-b"}
	RegisterSupplementServer(ServerInfo{
		ID:       "supp-b",
		Name:     "Supp B",
		Endpoint: "https://example.invalid/supp-b",
		Prefixes: suppBPrefixes,
	})
	RegisterSupplementServer(ServerInfo{
		ID:       "supp-a",
		Name:     "Supp A",
		Endpoint: "https://example.invalid/supp-a",
		Prefixes: []string{"supp-a"},
	})
	suppBPrefixes[0] = "mutated"

	RegisterVisibleProduct("vis-b")
	RegisterVisibleProduct("vis-a")
	RegisterVisibleProduct("vis-a") // idempotent deduplication

	gotStatic := Get().StaticServers()
	baseStatic := openStaticServers()
	if len(gotStatic) != len(baseStatic)+2 {
		t.Fatalf("StaticServers len = %d, want %d", len(gotStatic), len(baseStatic)+2)
	}
	tailStatic := gotStatic[len(baseStatic):]
	if tailStatic[0].ID != "custom-a" || tailStatic[1].ID != "custom-b" {
		t.Fatalf("registered static servers order = [%s, %s], want [custom-a, custom-b]", tailStatic[0].ID, tailStatic[1].ID)
	}
	if !reflect.DeepEqual(tailStatic[1].Prefixes, []string{"custom-b", "cb"}) {
		t.Fatalf("stored Prefixes mutated by caller: %#v", tailStatic[1].Prefixes)
	}

	gotSupp := Get().SupplementServers()
	baseSupp := openSupplementServers()
	if len(gotSupp) != len(baseSupp)+2 {
		t.Fatalf("SupplementServers len = %d, want %d", len(gotSupp), len(baseSupp)+2)
	}
	tailSupp := gotSupp[len(baseSupp):]
	if tailSupp[0].ID != "supp-a" || tailSupp[1].ID != "supp-b" {
		t.Fatalf("registered supplement servers order = [%s, %s], want [supp-a, supp-b]", tailSupp[0].ID, tailSupp[1].ID)
	}
	if !reflect.DeepEqual(tailSupp[1].Prefixes, []string{"supp-b"}) {
		t.Fatalf("stored supplement Prefixes mutated by caller: %#v", tailSupp[1].Prefixes)
	}

	// VisibleProducts includes registered static servers + explicit visible products,
	// and excludes registered supplement servers.
	gotVisible := Get().VisibleProducts()
	for _, wantID := range []string{"custom-a", "custom-b", "vis-a", "vis-b"} {
		if !slices.Contains(gotVisible, wantID) {
			t.Errorf("VisibleProducts missing %q", wantID)
		}
	}
	for _, hiddenID := range []string{"supp-a", "supp-b"} {
		if slices.Contains(gotVisible, hiddenID) {
			t.Errorf("VisibleProducts must not include supplement server %q", hiddenID)
		}
	}

	// Mutating returned slices must not affect subsequent reads.
	gotStatic[len(gotStatic)-1].Endpoint = "https://mutated.invalid"
	gotStatic[len(gotStatic)-1].Prefixes[0] = "mutated"
	gotSupp[len(gotSupp)-1].Prefixes[0] = "mutated"
	gotVisible[0] = "mutated"

	freshStatic := Get().StaticServers()
	if freshStatic[len(freshStatic)-1].Endpoint != "https://example.invalid/b" ||
		freshStatic[len(freshStatic)-1].Prefixes[0] != "custom-b" {
		t.Fatal("StaticServers returned mutable backing storage")
	}
	freshSupp := Get().SupplementServers()
	if freshSupp[len(freshSupp)-1].Prefixes[0] != "supp-b" {
		t.Fatal("SupplementServers returned mutable backing storage")
	}
	freshVisible := Get().VisibleProducts()
	if slices.Contains(freshVisible, "mutated") {
		t.Fatal("VisibleProducts returned mutable backing storage")
	}
}

func TestCrossPlatformCoverageEditionRegistrationValidationPanics(t *testing.T) {
	resetRegisteredForTest(t)

	assertEditionPanics(t, "empty static ID", func() {
		RegisterStaticServer(ServerInfo{ID: "", Endpoint: "https://example.invalid/x"})
	})
	assertEditionPanics(t, "padded static ID", func() {
		RegisterStaticServer(ServerInfo{ID: " x ", Endpoint: "https://example.invalid/x"})
	})
	assertEditionPanics(t, "empty static Endpoint", func() {
		RegisterStaticServer(ServerInfo{ID: "x", Endpoint: ""})
	})
	assertEditionPanics(t, "padded static Endpoint", func() {
		RegisterStaticServer(ServerInfo{ID: "x", Endpoint: " https://example.invalid/x "})
	})
	assertEditionPanics(t, "empty visible product", func() {
		RegisterVisibleProduct("")
	})
	assertEditionPanics(t, "padded visible product", func() {
		RegisterVisibleProduct(" vis ")
	})

	// Collide with built-in open static and supplement servers.
	assertEditionPanics(t, "duplicate built-in static ID", func() {
		RegisterStaticServer(ServerInfo{ID: "oa", Endpoint: "https://example.invalid/oa"})
	})
	assertEditionPanics(t, "duplicate built-in supplement ID", func() {
		RegisterSupplementServer(ServerInfo{ID: "mcp-meta", Endpoint: "https://example.invalid/meta"})
	})

	// Collide across registered static and supplement servers.
	RegisterStaticServer(ServerInfo{ID: "dup-check", Endpoint: "https://example.invalid/dup"})
	assertEditionPanics(t, "duplicate registered static ID", func() {
		RegisterStaticServer(ServerInfo{ID: "dup-check", Endpoint: "https://example.invalid/dup2"})
	})
	assertEditionPanics(t, "cross-table duplicate ID", func() {
		RegisterSupplementServer(ServerInfo{ID: "dup-check", Endpoint: "https://example.invalid/dup3"})
	})
}

func TestCrossPlatformCoverageEditionRegistryConcurrency(t *testing.T) {
	resetRegisteredForTest(t)

	const workers = 4
	expectedIDs := make([]string, workers)
	for i := 0; i < workers; i++ {
		expectedIDs[i] = "concurrent-vis-" + string(rune('a'+i))
	}

	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(id string) {
			defer wg.Done()
			RegisterVisibleProduct(id)
			Update(func(h *Hooks) {
				h.Name = id
			})
			if len(Get().StaticServers()) == 0 {
				t.Errorf("StaticServers() unexpectedly empty during concurrent update")
			}
			if len(Get().SupplementServers()) == 0 {
				t.Errorf("SupplementServers() unexpectedly empty during concurrent update")
			}
			if !slices.Contains(Get().VisibleProducts(), id) {
				t.Errorf("VisibleProducts() missing registered %q", id)
			}
		}(expectedIDs[i])
	}
	wg.Wait()

	after := Get()
	if !slices.Contains(expectedIDs, after.Name) {
		t.Fatalf("final Hooks.Name = %q, want one of %v", after.Name, expectedIDs)
	}
	if after.MergeHeaders == nil || after.StaticServers == nil || after.SupplementServers == nil || after.VisibleProducts == nil {
		t.Fatalf("concurrent Update dropped Hooks fields: %#v", after)
	}
	gotVisible := after.VisibleProducts()
	for _, id := range expectedIDs {
		if !slices.Contains(gotVisible, id) {
			t.Errorf("final VisibleProducts() missing %q", id)
		}
	}
	if !slices.Contains(gotVisible, "oa") {
		t.Error("final VisibleProducts() lost built-in product oa")
	}
}
