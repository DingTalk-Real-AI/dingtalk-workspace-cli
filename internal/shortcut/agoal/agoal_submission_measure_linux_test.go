// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0

package agoal

import (
	"syscall"
	"time"
)

func init() {
	agoalSubmissionProcessCPU = func() (time.Duration, error) {
		var usage syscall.Rusage
		if err := syscall.Getrusage(syscall.RUSAGE_SELF, &usage); err != nil {
			return 0, err
		}
		return time.Duration(usage.Utime.Nano() + usage.Stime.Nano()), nil
	}
}
