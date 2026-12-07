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
	"strings"
	"time"
)

// staleTelemetryWorkerGrace is wall-clock slack after workerLifetime.
// AfterFunc(6s) can fire slightly late, and a second command that starts
// while a healthy sender is still inside that window must not kill it.
// A Job Object CPU-time limit is not a substitute: a Suspended thread does
// not accumulate user or kernel time, so JOB_OBJECT_LIMIT_PROCESS_TIME and
// JOB_OBJECT_LIMIT_JOB_TIME never fire. KILL_ON_JOB_CLOSE held by the
// command process would also kill a sender that still needs to outlive the
// 10ms handoff.
const staleTelemetryWorkerGrace = 2 * time.Second

type telemetryOSProcess struct {
	PID     int
	Path    string
	Args    []string
	Created time.Time
}

var (
	loadTelemetryProcesses  = platformTelemetryProcesses
	killTelemetryProcess    = platformKillTelemetryProcess
	telemetrySelfExecutable = os.Executable
	telemetrySelfPID        = os.Getpid
	statExecutable          = os.Stat
)

// ReapStaleTelemetryWorkers terminates this executable's telemetry senders
// that have already outlived their wall-clock lifetime. It is best-effort
// and never changes the caller's exit. Unix has no detached-worker leak of
// this shape and does nothing.
func ReapStaleTelemetryWorkers() {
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
	return now.Sub(created) > workerLifetime+staleTelemetryWorkerGrace
}

func sameExecutable(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	if strings.EqualFold(normalizeWindowsExePath(a), normalizeWindowsExePath(b)) {
		return true
	}
	infoA, errA := statExecutable(a)
	infoB, errB := statExecutable(b)
	if errA != nil || errB != nil {
		return false
	}
	return os.SameFile(infoA, infoB)
}

// normalizeWindowsExePath folds the path forms QueryFullProcessImageName and
// os.Executable disagree on (\\?\ prefix, slashes, "." and "..") without
// using filepath.Clean, whose separator rules follow GOOS.
func normalizeWindowsExePath(path string) string {
	path = strings.TrimSpace(path)
	if len(path) >= 8 && strings.EqualFold(path[:8], `\\?\UNC\`) {
		path = `\\` + path[8:]
	} else if len(path) >= 4 && strings.EqualFold(path[:4], `\\?\`) {
		path = path[4:]
	}
	path = strings.ReplaceAll(path, "/", `\`)
	unc := strings.HasPrefix(path, `\\`)
	volume := ""
	body := path
	if unc {
		body = path[2:]
	} else if len(path) >= 2 && path[1] == ':' {
		volume = path[:2]
		body = path[2:]
	}
	var stack []string
	for _, part := range strings.Split(body, `\`) {
		switch part {
		case "", ".":
			continue
		case "..":
			if len(stack) > 0 {
				stack = stack[:len(stack)-1]
			}
		default:
			stack = append(stack, part)
		}
	}
	joined := strings.Join(stack, `\`)
	switch {
	case volume != "":
		if joined == "" {
			return volume + `\`
		}
		return volume + `\` + joined
	case unc:
		return `\\` + joined
	default:
		return joined
	}
}
