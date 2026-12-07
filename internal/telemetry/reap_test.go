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
	"errors"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/testseam"
)

func TestCrossPlatformCoverageTelemetryWorkerStale(t *testing.T) {
	now := time.Date(2026, 12, 7, 3, 0, 0, 0, time.UTC)
	limit := workerLifetime
	if workerLifetime != 6*time.Second {
		t.Fatalf("lifetime=%s", workerLifetime)
	}
	if telemetryWorkerStale(time.Time{}, now) || telemetryWorkerStale(now, now) || telemetryWorkerStale(now.Add(time.Second), now) {
		t.Fatal("zero, current, or future creation time is stale")
	}
	if telemetryWorkerStale(time.Date(1601, 1, 1, 0, 0, 0, 0, time.UTC), now) {
		t.Fatal("uninitialized FILETIME is stale")
	}
	if telemetryWorkerStale(now.Add(-limit), now) {
		t.Fatal("exact lifetime is stale")
	}
	if !telemetryWorkerStale(now.Add(-limit-time.Nanosecond), now) {
		t.Fatal("past the lifetime was kept")
	}
}

func TestCrossPlatformCoverageSameExecutable(t *testing.T) {
	const self = `C:\tools\dws.exe`
	if !sameExecutable(self, self) {
		t.Fatal("identical image paths differed")
	}
	for _, other := range []string{"", `C:\Tools\dws.exe`, `C:\tools\DWS.exe`, `\\server\tools\dws.exe`} {
		if sameExecutable(self, other) {
			t.Fatalf("matched a different image %q", other)
		}
	}
}

func TestCrossPlatformCoverageReapKillsOnlyStaleMatchingWorkers(t *testing.T) {
	now := time.Unix(1_700_000_000, 0).UTC()
	self := `C:\Program Files\dws\dws.exe`
	testseam.Swap(t, &telemetrySelfExecutable, func() (string, error) { return self, nil })
	testseam.Swap(t, &telemetrySelfPID, func() int { return 10 })
	var killed []int
	testseam.Swap(t, &killTelemetryProcess, func(pid int) error {
		killed = append(killed, pid)
		if pid == 3 {
			return errors.New("access denied")
		}
		return nil
	})
	stale := now.Add(-time.Hour)
	fresh := now.Add(-time.Second)
	worker := func(pid int, path string, created time.Time, args ...string) telemetryOSProcess {
		return telemetryOSProcess{PID: pid, Path: path, Args: args, Created: created}
	}
	testseam.Swap(t, &loadTelemetryProcesses, func() ([]telemetryOSProcess, error) {
		return []telemetryOSProcess{
			worker(10, self, stale, self, workerArgument),
			worker(2, self, fresh, self, workerArgument),
			worker(3, self, stale, self, workerArgument),
			worker(4, `C:\other\dws.exe`, stale, `C:\other\dws.exe`, workerArgument),
			worker(5, self, stale, self, "version"),
			worker(6, self, stale, self, workerArgument, "extra"),
			worker(7, self, stale, self, workerArgument),
			worker(0, self, stale, self, workerArgument),
			worker(8, self, time.Time{}, self, workerArgument),
			worker(9, self, stale, self, workerArgument+"-not"),
			worker(-1, self, stale, self, workerArgument),
		}, errors.New("partial snapshot")
	})
	reapStaleTelemetryWorkers(now)
	if !slices.Equal(killed, []int{3, 7}) {
		t.Fatalf("killed=%v", killed)
	}
}

func TestCrossPlatformCoverageReapSkipsWithoutExecutable(t *testing.T) {
	for _, ret := range []struct {
		path string
		err  error
	}{
		{err: errors.New("unavailable")},
		{path: ""},
	} {
		scanned := false
		testseam.Swap(t, &telemetrySelfExecutable, func() (string, error) { return ret.path, ret.err })
		testseam.Swap(t, &loadTelemetryProcesses, func() ([]telemetryOSProcess, error) {
			scanned = true
			return nil, nil
		})
		reapStaleTelemetryWorkers(time.Now())
		if scanned {
			t.Fatalf("scanned path=%q err=%v", ret.path, ret.err)
		}
	}
}

func TestCrossPlatformCoverageReapWrapperKillsAndRecovers(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	testseam.Swap(t, &telemetrySelfExecutable, func() (string, error) { return self, nil })
	testseam.Swap(t, &telemetrySelfPID, os.Getpid)
	var killed int
	testseam.Swap(t, &killTelemetryProcess, func(pid int) error {
		killed = pid
		return nil
	})
	testseam.Swap(t, &loadTelemetryProcesses, func() ([]telemetryOSProcess, error) {
		return []telemetryOSProcess{{
			PID: os.Getpid() + 1, Path: self, Created: time.Now().Add(-time.Hour),
			Args: []string{self, workerArgument},
		}}, nil
	})
	reapWorkersSafely()
	if killed != os.Getpid()+1 {
		t.Fatalf("killed=%d", killed)
	}
	testseam.Swap(t, &loadTelemetryProcesses, func() ([]telemetryOSProcess, error) {
		panic("scanner failed")
	})
	reapWorkersSafely()
}
