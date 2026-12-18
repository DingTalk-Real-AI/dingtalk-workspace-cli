// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

//go:build darwin

package runtimecontext

import (
	"testing"
	"time"
)

func TestCrossPlatformCoverageDarwinLookupProcessInvalidPID(t *testing.T) {
	if _, ok := darwinLookupProcess(-1); ok {
		t.Fatal("expected invalid pid lookup to fail")
	}
	now := time.Unix(1_795_700_000, 0)
	if age, ok := processAge(ancestorProcess{StartTime: now.Add(-time.Second).UnixNano()}, now); !ok || age != time.Second {
		t.Fatalf("darwin processAge = (%v, %v), want (1s, true)", age, ok)
	}
}
