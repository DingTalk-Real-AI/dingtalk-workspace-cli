// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

//go:build windows

package runtimecontext

import (
	"errors"
	"fmt"
	"testing"

	"golang.org/x/sys/windows"
)

func TestCrossPlatformCoverageWindowsAgentCacheFileBusy(t *testing.T) {
	if !platformAgentCacheFileBusy(windows.ERROR_SHARING_VIOLATION) {
		t.Fatal("ERROR_SHARING_VIOLATION should be treated as busy")
	}
	if !platformAgentCacheFileBusy(fmt.Errorf("wrapped: %w", windows.ERROR_ACCESS_DENIED)) {
		t.Fatal("wrapped ERROR_ACCESS_DENIED should be treated as busy")
	}
	if platformAgentCacheFileBusy(errors.New("unrelated error")) {
		t.Fatal("unrelated error should not be treated as busy")
	}
}
