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
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/testseam"
)

func TestCrossPlatformCoverageTelemetryWorkerStale(t *testing.T) {
	now := time.Date(2026, 12, 7, 3, 0, 0, 0, time.UTC)
	limit := workerLifetime + staleTelemetryWorkerGrace
	if workerLifetime != 6*time.Second || staleTelemetryWorkerGrace != 2*time.Second {
		t.Fatalf("lifetime=%s grace=%s", workerLifetime, staleTelemetryWorkerGrace)
	}
	if telemetryWorkerStale(time.Time{}, now) || telemetryWorkerStale(now, now) || telemetryWorkerStale(now.Add(time.Second), now) {
		t.Fatal("zero, current, or future creation time is stale")
	}
	if telemetryWorkerStale(time.Date(1601, 1, 1, 0, 0, 0, 0, time.UTC), now) {
		t.Fatal("uninitialized FILETIME is stale")
	}
	if telemetryWorkerStale(now.Add(-limit), now) {
		t.Fatal("exact grace window is stale")
	}
	if !telemetryWorkerStale(now.Add(-limit-time.Nanosecond), now) {
		t.Fatal("past the grace window was kept")
	}
}

func TestCrossPlatformCoverageSameExecutable(t *testing.T) {
	for _, tc := range []struct {
		a, b string
		want bool
	}{
		{`\\?\C:\Program Files\dws\dws.exe`, `c:/program files/dws/dws.exe`, true},
		{`C:\Program Files\dws\..\dws\dws.exe`, `C:\Program Files\dws\dws.exe`, true},
		{`C:\.\dws.exe`, `C:\dws.exe`, true},
		{`C:\..\dws.exe`, `C:\dws.exe`, true},
		{`\\?\UNC\server\share\bin\dws.exe`, `\\server\share\bin\dws.exe`, true},
		{`foo\..\dws.exe`, `dws.exe`, true},
		{`C:\`, `c:/`, true},
		{`C:\Program Files\dws\dws.exe`, `C:\Program Files\other\dws.exe`, false},
		{"", `C:\dws.exe`, false},
		{`C:\dws.exe`, "", false},
	} {
		if got := sameExecutable(tc.a, tc.b); got != tc.want {
			t.Fatalf("same(%q, %q)=%v want %v", tc.a, tc.b, got, tc.want)
		}
	}
	dir := t.TempDir()
	original := filepath.Join(dir, "dws-a.exe")
	linked := filepath.Join(dir, "dws-b.exe")
	other := filepath.Join(dir, "other.exe")
	if err := os.WriteFile(original, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(other, []byte("y"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(original, linked); err != nil {
		t.Fatal(err)
	}
	if !sameExecutable(original, linked) {
		t.Fatal("hard link differed")
	}
	if sameExecutable(original, other) {
		t.Fatal("different files matched")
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
	ReapStaleTelemetryWorkers()
	if killed != os.Getpid()+1 {
		t.Fatalf("killed=%d", killed)
	}
	testseam.Swap(t, &loadTelemetryProcesses, func() ([]telemetryOSProcess, error) {
		panic("scanner failed")
	})
	ReapStaleTelemetryWorkers()
}
