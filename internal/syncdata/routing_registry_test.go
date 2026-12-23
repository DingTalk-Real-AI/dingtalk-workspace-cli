// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package syncdata

import (
	"sync"
	"testing"
)

func resetRegisteredCmdToProductForTest(t *testing.T) {
	t.Helper()
	cmdToProductMu.Lock()
	prev := make(map[string]string, len(registeredCmdToProduct))
	for k, v := range registeredCmdToProduct {
		prev[k] = v
	}
	registeredCmdToProduct = map[string]string{}
	cmdToProductMu.Unlock()

	t.Cleanup(func() {
		cmdToProductMu.Lock()
		registeredCmdToProduct = prev
		cmdToProductMu.Unlock()
	})
}

func assertSyncdataPanics(t *testing.T, name string, fn func()) {
	t.Helper()
	defer func() {
		if r := recover(); r == nil {
			t.Fatalf("%s: expected panic, got nil", name)
		}
	}()
	fn()
}

func TestCrossPlatformCoverageRegisterCmdToProduct(t *testing.T) {
	resetRegisteredCmdToProductForTest(t)

	RegisterCmdToProduct("custom-route", "custom-product")
	// Idempotent re-registration succeeds.
	RegisterCmdToProduct("custom-route", "custom-product")

	routes := CmdToProduct()
	if got := routes["custom-route"]; got != "custom-product" {
		t.Fatalf("CmdToProduct()[custom-route] = %q, want custom-product", got)
	}
	// Mutating returned map must not affect subsequent calls.
	routes["custom-route"] = "mutated"
	if got := CmdToProduct()["custom-route"]; got != "custom-product" {
		t.Fatalf("CmdToProduct() backing storage mutated: got %q", got)
	}

	assertSyncdataPanics(t, "empty command", func() {
		RegisterCmdToProduct("", "p")
	})
	assertSyncdataPanics(t, "padded command", func() {
		RegisterCmdToProduct(" c ", "p")
	})
	assertSyncdataPanics(t, "empty product", func() {
		RegisterCmdToProduct("c2", "")
	})
	assertSyncdataPanics(t, "padded product", func() {
		RegisterCmdToProduct("c2", " p ")
	})
	assertSyncdataPanics(t, "conflict with base mapping", func() {
		RegisterCmdToProduct("oa", "different-product")
	})
	assertSyncdataPanics(t, "conflict with registered mapping", func() {
		RegisterCmdToProduct("custom-route", "other-product")
	})
}

func TestCrossPlatformCoverageRegisterCmdToProductConcurrency(t *testing.T) {
	resetRegisteredCmdToProductForTest(t)

	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			name := "concurrent-route-" + string(rune('a'+idx))
			RegisterCmdToProduct(name, name)
			routes := CmdToProduct()
			if routes[name] != name {
				t.Errorf("CmdToProduct()[%q] = %q, want %q", name, routes[name], name)
			}
		}(i)
	}
	wg.Wait()
}
