// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

//go:build !darwin && !linux && !windows

package runtimecontext

import "time"

func collectProcessAncestry(int) ([]ancestorProcess, bool) {
	return nil, false
}

func processAge(ancestorProcess, time.Time) (time.Duration, bool) {
	return 0, false
}
