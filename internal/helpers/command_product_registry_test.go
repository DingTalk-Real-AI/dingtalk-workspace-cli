// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package helpers

import (
	"os"
	"sync"
	"testing"
)

func assertHelpersPanics(t *testing.T, name string, fn func()) {
	t.Helper()
	defer func() {
		if r := recover(); r == nil {
			t.Fatalf("%s: expected panic, got nil", name)
		}
	}()
	fn()
}

func TestCrossPlatformCoverageRegisterCommandProduct(t *testing.T) {
	cmdToProductMu.Lock()
	prev := make(map[string]string, len(cmdToProduct))
	for k, v := range cmdToProduct {
		prev[k] = v
	}
	cmdToProductMu.Unlock()
	t.Cleanup(func() {
		cmdToProductMu.Lock()
		cmdToProduct = prev
		cmdToProductMu.Unlock()
	})

	RegisterCommandProduct("custom-cmd", "custom-prod")
	// Idempotent re-registration with same mapping succeeds.
	RegisterCommandProduct("custom-cmd", "custom-prod")

	prevArgs := os.Args
	t.Cleanup(func() { os.Args = prevArgs })
	os.Args = []string{"dws", "--json", "custom-cmd", "list"}
	if got := resolveProductID(); got != "custom-prod" {
		t.Fatalf("resolveProductID() = %q, want %q", got, "custom-prod")
	}

	assertHelpersPanics(t, "empty command", func() {
		RegisterCommandProduct("", "custom-prod")
	})
	assertHelpersPanics(t, "padded command", func() {
		RegisterCommandProduct(" custom-cmd ", "custom-prod")
	})
	assertHelpersPanics(t, "empty product", func() {
		RegisterCommandProduct("custom-cmd2", "")
	})
	assertHelpersPanics(t, "padded product", func() {
		RegisterCommandProduct("custom-cmd2", " custom-prod ")
	})
	assertHelpersPanics(t, "conflicting mapping", func() {
		RegisterCommandProduct("custom-cmd", "other-prod")
	})
}

func TestCrossPlatformCoverageRegisterCommandProductConcurrency(t *testing.T) {
	cmdToProductMu.Lock()
	prev := make(map[string]string, len(cmdToProduct))
	for k, v := range cmdToProduct {
		prev[k] = v
	}
	cmdToProductMu.Unlock()
	t.Cleanup(func() {
		cmdToProductMu.Lock()
		cmdToProduct = prev
		cmdToProductMu.Unlock()
	})

	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			name := "concurrent-cmd-" + string(rune('a'+idx))
			RegisterCommandProduct(name, name)
			if pid, ok := lookupCommandProduct(name); !ok || pid != name {
				t.Errorf("lookupCommandProduct(%q) = (%q, %v)", name, pid, ok)
			}
		}(i)
	}
	wg.Wait()
}
