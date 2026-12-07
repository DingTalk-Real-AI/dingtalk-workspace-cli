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

//go:build windows

package telemetry

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"reflect"
	"sync/atomic"
	"testing"
	"time"
	"unsafe"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/testseam"
	"golang.org/x/sys/windows"
)

func TestCrossPlatformCoverageGuardedDelivery(t *testing.T) {
	t.Setenv("DWS_TELEMETRY_STARTUP_EXPERIMENT", "legacy")
	if reflect.ValueOf(platformLauncher()).Pointer() != reflect.ValueOf(launchDetached).Pointer() {
		t.Fatal("unexpected default launcher")
	}
	t.Setenv("DWS_TELEMETRY_STARTUP_EXPERIMENT", "guarded")
	exerciseDetachedLaunch(t, platformLauncher())
}

// The process belongs to the job before the parent can get its PID back.
// Keep the original thread suspended to model a reader that never starts.
func suspendStartup(t *testing.T, created func(windows.ProcessInformation)) {
	t.Helper()
	testseam.Swap(t, &createStartupProcess, func(app, args *uint16, pa, ta *windows.SecurityAttributes, inherit bool, flags uint32, env, dir *uint16, si *windows.StartupInfo, pi *windows.ProcessInformation) error {
		err := windows.CreateProcess(app, args, pa, ta, inherit, flags|windows.CREATE_SUSPENDED, env, dir, si, pi)
		if err == nil {
			created(*pi)
		}
		return err
	})
}

func openWorkerForWait(t *testing.T, pid uint32) windows.Handle {
	t.Helper()
	h, err := windows.OpenProcess(windows.SYNCHRONIZE|windows.PROCESS_TERMINATE, false, pid)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		windows.TerminateProcess(h, 1)
		windows.CloseHandle(h)
	})
	return h
}

func assertWorkerExited(t *testing.T, h windows.Handle) {
	t.Helper()
	if status, err := windows.WaitForSingleObject(h, 3000); err != nil || status != windows.WAIT_OBJECT_0 {
		t.Fatalf("worker survived guard: wait=%d err=%v", status, err)
	}
}

func TestCrossPlatformCoverageGuardedUnresponsiveReader(t *testing.T) {
	for _, size := range []int{128, maxIPCBytes} {
		t.Run(fmt.Sprint(size), func(t *testing.T) {
			var worker windows.Handle
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			suspendStartup(t, func(pi windows.ProcessInformation) {
				worker = openWorkerForWait(t, pi.ProcessId)
				time.AfterFunc(100*time.Millisecond, cancel)
			})
			if err := launchGuarded(ctx, make([]byte, size)); err == nil {
				t.Fatal("released suspended worker after a buffered write")
			}
			assertWorkerExited(t, worker)
		})
	}
}

func TestCrossPlatformCoverageGuardedParentExit(t *testing.T) {
	if os.Getenv("DWS_TEST_EXIT_DURING_WORKER_START") == "1" {
		suspendStartup(t, func(pi windows.ProcessInformation) {
			fmt.Println(pi.ProcessId)
			var reply [1]byte
			if _, err := io.ReadFull(os.Stdin, reply[:]); err != nil {
				t.Fatal(err)
			}
			os.Exit(0) // simulate CLI exit before startGuardedProcess returns
		})
		t.Fatal(launchGuarded(context.Background(), []byte("test")))
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, "-test.run=^TestCrossPlatformCoverageGuardedParentExit$")
	cmd.Env = append(os.Environ(), "DWS_TEST_EXIT_DURING_WORKER_START=1")
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if cmd.ProcessState == nil {
			cmd.Process.Kill()
			cmd.Wait()
		}
	}()
	var pid uint32
	if _, err := fmt.Fscanln(bufio.NewReader(out), &pid); err != nil {
		t.Fatal(err)
	}
	worker := openWorkerForWait(t, pid)
	if _, err := in.Write([]byte{1}); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Wait(); err != nil {
		t.Fatal(err)
	}
	assertWorkerExited(t, worker)
}

func TestCrossPlatformCoverageGuardedSetupFailures(t *testing.T) {
	denied := windows.ERROR_ACCESS_DENIED
	check := func(t *testing.T) {
		t.Helper()
		if err := launchGuarded(context.Background(), []byte("x")); err == nil {
			t.Fatal("setup failure accepted")
		}
	}
	t.Run("executable", func(t *testing.T) {
		testseam.Swap(t, &findExecutable, func() (string, error) { return "", denied })
		check(t)
	})
	t.Run("pipe", func(t *testing.T) {
		testseam.Swap(t, &openPipe, func() (*os.File, *os.File, error) { return nil, nil, denied })
		check(t)
	})
	t.Run("job", func(t *testing.T) {
		testseam.Swap(t, &createStartupJob, func(*windows.SecurityAttributes, *uint16) (windows.Handle, error) { return 0, denied })
		check(t)
	})
	t.Run("limit", func(t *testing.T) {
		testseam.Swap(t, &setStartupJobInfo, func(windows.Handle, uint32, uintptr, uint32) (int, error) { return 0, denied })
		check(t)
	})
	t.Run("invalid executable", func(t *testing.T) {
		testseam.Swap(t, &findExecutable, func() (string, error) { return "invalid\x00path", nil })
		check(t)
	})
	t.Run("NUL", func(t *testing.T) {
		testseam.Swap(t, &openStartupNull, func(string, int, os.FileMode) (*os.File, error) { return nil, denied })
		check(t)
	})
	t.Run("duplicate", func(t *testing.T) {
		testseam.Swap(t, &duplicateStartupHandle, func(windows.Handle, windows.Handle, windows.Handle, *windows.Handle, uint32, bool, uint32) error {
			return denied
		})
		check(t)
	})
	t.Run("attribute list", func(t *testing.T) {
		testseam.Swap(t, &newStartupAttributes, func(uint32) (*windows.ProcThreadAttributeListContainer, error) { return nil, denied })
		check(t)
	})
	for _, attr := range []uintptr{windows.PROC_THREAD_ATTRIBUTE_HANDLE_LIST, procThreadAttributeJobList} {
		t.Run(fmt.Sprint(attr), func(t *testing.T) {
			testseam.Swap(t, &updateStartupAttribute, func(al *windows.ProcThreadAttributeListContainer, key uintptr, value unsafe.Pointer, size uintptr) error {
				if key == attr {
					return denied
				}
				return al.Update(key, value, size)
			})
			check(t)
		})
	}
	t.Run("create process", func(t *testing.T) {
		testseam.Swap(t, &findExecutable, func() (string, error) { return t.TempDir() + `\missing.exe`, nil })
		check(t)
	})
	t.Run("cancel before spawn", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if err := launchGuarded(ctx, nil); !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	})
}

// An explicit field probe, not a timing assertion for shared CI runners.
// Each sample has its own short-lived parent and uses Submit's real budget.
func TestWindowsTelemetryBudgetAB(t *testing.T) {
	if os.Getenv("DWS_TEST_TELEMETRY_PROBE_PARENT") == "1" {
		Submit(sampleEvent())
		return
	}
	if os.Getenv("DWS_TEST_TELEMETRY_BUDGET_AB") != "1" {
		t.Skip("manual Windows delivery-rate probe")
	}
	t.Setenv("DO_NOT_TRACK", "")
	t.Setenv("DWS_TELEMETRY_TEST_MODE", "wire")
	t.Setenv("LOCALAPPDATA", t.TempDir())
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"legacy", "guarded"} {
		t.Run(mode, func(t *testing.T) {
			var received atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = io.Copy(io.Discard, r.Body)
				received.Add(1)
				w.WriteHeader(http.StatusNoContent)
			}))
			defer server.Close()
			t.Setenv("DWS_TELEMETRY_TEST_ENDPOINT", server.URL)
			t.Setenv("DWS_TELEMETRY_STARTUP_EXPERIMENT", mode)
			const attempts = 10
			for i := 0; i < attempts; i++ {
				ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
				cmd := exec.CommandContext(ctx, exe, "-test.run=^TestWindowsTelemetryBudgetAB$")
				cmd.Env = append(os.Environ(), "DWS_TEST_TELEMETRY_PROBE_PARENT=1")
				err := cmd.Run()
				cancel()
				if err != nil {
					t.Fatal(err)
				}
			}
			// The control uses a test executable, so there is no subsequent CLI
			// startup to reap a legacy reader stuck before entering TestMain.
			time.Sleep(workerLifetime + 100*time.Millisecond)
			reapWorkersSafely()
			t.Logf("mode=%s attempts=%d loopback_requests=%d", mode, attempts, received.Load())
		})
	}
}
