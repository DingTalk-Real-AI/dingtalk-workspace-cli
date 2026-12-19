// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package telemetry

import (
	"os"
	"time"
)

type telemetryOSProcess struct {
	PID     int
	Path    string
	Args    []string
	Created time.Time
}

var (
	loadTelemetryProcesses  = platformTelemetryProcesses
	killTelemetryProcess    = platformKillTelemetryProcess
	telemetrySelfExecutable = platformSelfExecutable
	telemetrySelfPID        = os.Getpid
)

func reapWorkersSafely() {
	defer func() { _ = recover() }()
	reapStaleTelemetryWorkers(time.Now())
}

func reapStaleTelemetryWorkers(now time.Time) {
	self, err := telemetrySelfExecutable()
	if err != nil || self == "" {
		return
	}
	procs, _ := loadTelemetryProcesses()
	selfPID := telemetrySelfPID()
	for _, proc := range procs {
		if !shouldReapTelemetryWorker(proc, self, selfPID, now) {
			continue
		}
		_ = killTelemetryProcess(proc.PID)
	}
}

func shouldReapTelemetryWorker(proc telemetryOSProcess, selfPath string, selfPID int, now time.Time) bool {
	if proc.PID <= 0 || proc.PID == selfPID || !telemetryWorkerStale(proc.Created, now) {
		return false
	}
	// exec.Command(exe, "--_dws-telemetry-worker=1") is exactly two argv
	// slots. A longer command line is a normal invocation that happens to
	// mention the private flag.
	if len(proc.Args) != 2 || proc.Args[1] != workerArgument {
		return false
	}
	return sameExecutable(proc.Path, selfPath)
}

func telemetryWorkerStale(created, now time.Time) bool {
	if created.IsZero() || !created.Before(now) {
		return false
	}
	// A zero FILETIME decodes near year 1601. Treat that as unknown rather
	// than as a long-lived process.
	if created.Before(time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)) {
		return false
	}
	return now.Sub(created) > workerLifetime
}

// Compare the kernel-reported image paths literally. Case, aliases and hard
// links can distinguish installations. Never stat a candidate (including UNC).
func sameExecutable(a, b string) bool {
	return a != "" && a == b
}
