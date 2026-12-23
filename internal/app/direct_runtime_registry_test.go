// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package app

import (
	"sync"
	"testing"
)

func cloneDirectRuntimeStringMap(src map[string]string) map[string]string {
	if src == nil {
		return nil
	}
	dst := make(map[string]string, len(src))
	for k, v := range src {
		dst[k] = v
	}
	return dst
}

func cloneDirectRuntimeBoolMap(src map[string]bool) map[string]bool {
	if src == nil {
		return nil
	}
	dst := make(map[string]bool, len(src))
	for k, v := range src {
		dst[k] = v
	}
	return dst
}

func resetRegisteredDirectRuntimeProductsForTest(t *testing.T) {
	t.Helper()
	dynamicMu.Lock()
	prevRegistered := cloneDirectRuntimeBoolMap(registeredDirectRuntimeProducts)
	prevEndpoints := cloneDirectRuntimeStringMap(dynamicEndpoints)
	prevProducts := cloneDirectRuntimeBoolMap(dynamicProducts)
	prevAliases := cloneDirectRuntimeStringMap(dynamicAliases)
	prevToolEndpoints := cloneDirectRuntimeStringMap(dynamicToolEndpoints)
	registeredDirectRuntimeProducts = nil
	dynamicMu.Unlock()

	t.Cleanup(func() {
		dynamicMu.Lock()
		registeredDirectRuntimeProducts = prevRegistered
		dynamicEndpoints = prevEndpoints
		dynamicProducts = prevProducts
		dynamicAliases = prevAliases
		dynamicToolEndpoints = prevToolEndpoints
		dynamicMu.Unlock()
	})
}

func assertAppPanics(t *testing.T, name string, fn func()) {
	t.Helper()
	defer func() {
		if r := recover(); r == nil {
			t.Fatalf("%s: expected panic, got nil", name)
		}
	}()
	fn()
}

func TestCrossPlatformCoverageRegisterDirectRuntimeProduct(t *testing.T) {
	resetRegisteredDirectRuntimeProductsForTest(t)

	RegisterDirectRuntimeProduct("custom-direct-a")
	RegisterDirectRuntimeProduct("custom-direct-a") // deduplicated
	RegisterDirectRuntimeProduct("custom-direct-b")

	// Clearing dynamic servers must not wipe registered built-in direct-runtime products.
	SetDynamicServers(nil)

	ids := DirectRuntimeProductIDs()
	if !ids["custom-direct-a"] || !ids["custom-direct-b"] {
		t.Fatalf("DirectRuntimeProductIDs() missing registered entries: %#v", ids)
	}

	assertAppPanics(t, "empty productID", func() {
		RegisterDirectRuntimeProduct("")
	})
	assertAppPanics(t, "padded productID", func() {
		RegisterDirectRuntimeProduct(" custom ")
	})
}

func TestCrossPlatformCoverageRegisterDirectRuntimeProductConcurrency(t *testing.T) {
	resetRegisteredDirectRuntimeProductsForTest(t)

	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			id := "concurrent-direct-" + string(rune('a'+idx))
			RegisterDirectRuntimeProduct(id)
			ids := DirectRuntimeProductIDs()
			if !ids[id] {
				t.Errorf("DirectRuntimeProductIDs() missing %q", id)
			}
		}(i)
	}
	wg.Wait()
}
