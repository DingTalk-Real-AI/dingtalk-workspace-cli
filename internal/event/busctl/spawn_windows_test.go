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

package busctl

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/event/bus"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/event/transport"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/testseam"
	"golang.org/x/sys/windows"
)

func TestCrossPlatformCoverageWindowsSpawnUsesNamedPipeReadiness(t *testing.T) {
	endpoint := fmt.Sprintf(`\\.\pipe\dws-event-spawn-test-%d-%d`, os.Getpid(), time.Now().UnixNano())
	pid, err := spawnWithMarker(t, "windows-ready", func(cfg *SpawnConfig) {
		cfg.IPCEndpoint = endpoint
		cfg.Env = append(cfg.Env, childEndpointEnv+"="+endpoint)
	})
	if err != nil {
		t.Fatalf("Spawn() = %v", err)
	}
	if pid <= 0 {
		t.Fatalf("Spawn() pid = %d", pid)
	}
	proc, err := os.FindProcess(pid)
	if err != nil {
		t.Fatal(err)
	}
	_ = proc.Kill()
}

func TestCrossPlatformCoverageWindowsSpawnReportsEarlyExit(t *testing.T) {
	endpoint := fmt.Sprintf(`\\.\pipe\dws-event-spawn-fail-%d-%d`, os.Getpid(), time.Now().UnixNano())
	_, err := spawnWithMarker(t, "windows-fail", func(cfg *SpawnConfig) {
		cfg.IPCEndpoint = endpoint
	})
	if !errors.Is(err, ErrSpawnFailed) {
		t.Fatalf("Spawn() error = %v, want ErrSpawnFailed", err)
	}
}

func TestCrossPlatformCoverageWindowsSpawnReportsCleanEarlyExit(t *testing.T) {
	endpoint := fmt.Sprintf(`\\.\pipe\dws-event-spawn-exit-%d-%d`, os.Getpid(), time.Now().UnixNano())
	_, err := spawnWithMarker(t, "windows-exit", func(cfg *SpawnConfig) {
		cfg.IPCEndpoint = endpoint
	})
	if !errors.Is(err, ErrSpawnFailed) {
		t.Fatalf("Spawn() error = %v, want ErrSpawnFailed", err)
	}
}

func TestCrossPlatformCoverageWindowsSpawnResolvesExecutable(t *testing.T) {
	endpoint := fmt.Sprintf(`\\.\pipe\dws-event-spawn-resolve-%d-%d`, os.Getpid(), time.Now().UnixNano())
	testseam.Swap(t, &spawnExecutable, func() (string, error) { return os.Args[0], nil })
	pid, err := spawnWithMarker(t, "windows-ready", func(cfg *SpawnConfig) {
		cfg.ExecPath = ""
		cfg.IPCEndpoint = endpoint
		cfg.Env = append(cfg.Env, childEndpointEnv+"="+endpoint)
	})
	if err != nil {
		t.Fatalf("Spawn() = %v", err)
	}
	proc, err := os.FindProcess(pid)
	if err != nil {
		t.Fatal(err)
	}
	_ = proc.Kill()
}

func TestCrossPlatformCoverageWindowsSpawnValidationAndStartErrors(t *testing.T) {
	endpoint := fmt.Sprintf(`\\.\pipe\dws-event-spawn-errors-%d-%d`, os.Getpid(), time.Now().UnixNano())
	if _, err := Spawn(SpawnConfig{ClientID: "client"}); err == nil {
		t.Fatal("missing endpoint unexpectedly succeeded")
	}
	testseam.Swap(t, &spawnExecutable, func() (string, error) {
		return "", errors.New("executable unavailable")
	})
	if _, err := Spawn(SpawnConfig{ClientID: "client", IPCEndpoint: endpoint}); err == nil {
		t.Fatal("executable lookup unexpectedly succeeded")
	}
	if _, err := Spawn(SpawnConfig{
		ClientID:    "client",
		IPCEndpoint: endpoint,
		ExecPath:    `C:\\definitely-missing-dws.exe`,
	}); err == nil {
		t.Fatal("missing executable unexpectedly started")
	}
}

func TestCrossPlatformCoverageWindowsSpawnReadyTimeoutTerminatesChild(t *testing.T) {
	endpoint := fmt.Sprintf(`\\.\pipe\dws-event-spawn-stall-%d-%d`, os.Getpid(), time.Now().UnixNano())
	testseam.Swap(t, &ReadyTimeout, 100*time.Millisecond)
	_, err := spawnWithMarker(t, "windows-stall", func(cfg *SpawnConfig) {
		cfg.IPCEndpoint = endpoint
	})
	if !errors.Is(err, ErrSpawnTimeout) {
		t.Fatalf("Spawn() error = %v, want ErrSpawnTimeout", err)
	}
}

func TestCrossPlatformCoverageWindowsSpawnRemovesInheritedReadyFD(t *testing.T) {
	env := withoutReadyFDEnv([]string{
		"PATH=C:\\Windows",
		ReadyFDEnv + "=3",
		strings.ToLower(ReadyFDEnv) + "=4",
	})
	if len(env) != 1 || !strings.HasPrefix(env[0], "PATH=") {
		t.Fatalf("withoutReadyFDEnv() = %#v", env)
	}
}

func TestCrossPlatformCoverageWindowsSpawnRequiresClientID(t *testing.T) {
	if _, err := Spawn(SpawnConfig{}); err == nil {
		t.Fatal("Spawn accepted an empty client ID")
	}
}

func TestCrossPlatformCoverageWindowsCallerCancellationLeavesBusRunning(t *testing.T) {
	endpoint := fmt.Sprintf(`\\.\pipe\dws-c51-%d-%d`, os.Getpid(), time.Now().UnixNano())
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	testseam.Swap(t, &spawnWindowsDial, func(dialCtx context.Context, _ string) (net.Conn, error) {
		cancel()
		return nil, dialCtx.Err()
	})
	pid, err := spawnWithMarker(t, "windows-ready", func(cfg *SpawnConfig) {
		cfg.Context = ctx
		cfg.IPCEndpoint = endpoint
		cfg.Env = append(cfg.Env, childEndpointEnv+"="+endpoint)
	})
	if pid <= 0 || err != context.Canceled {
		t.Fatalf("spawn: pid=%d err=%v", pid, err)
	}
	proc, err := os.FindProcess(pid)
	if err != nil {
		t.Fatal(err)
	}
	defer proc.Kill()
	until := time.Now().Add(5 * time.Second)
	for time.Now().Before(until) {
		conn, err := transport.Dial(endpoint)
		if err == nil {
			_ = conn.Close()
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("shared bus never became available after caller cancellation")
}

func TestCrossPlatformCoverageWindowsCanceledCallerLeavesStartupDeadline(t *testing.T) {
	endpoint := fmt.Sprintf(`\\.\pipe\dws-c51-stalled-%d-%d`, os.Getpid(), time.Now().UnixNano())
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	testseam.Swap(t, &ReadyTimeout, time.Second)
	testseam.Swap(t, &spawnWindowsDial, func(dialCtx context.Context, _ string) (net.Conn, error) {
		cancel()
		return nil, dialCtx.Err()
	})

	pid, err := spawnWithMarker(t, "windows-stall", func(cfg *SpawnConfig) {
		cfg.Context = ctx
		cfg.IPCEndpoint = endpoint
	})
	if pid <= 0 || err != context.Canceled {
		t.Fatalf("spawn: pid=%d err=%v", pid, err)
	}
	proc, err := os.FindProcess(pid)
	if err != nil {
		t.Fatal(err)
	}
	defer proc.Release()
	defer proc.Kill()
	handle, err := windows.OpenProcess(windows.SYNCHRONIZE|windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(handle)
	wait, err := windows.WaitForSingleObject(handle, 5000)
	if wait != windows.WAIT_OBJECT_0 || err != nil {
		t.Fatalf("stalled child outlived its startup deadline: wait=%d err=%v", wait, err)
	}
	var exitCode uint32
	if err := windows.GetExitCodeProcess(handle, &exitCode); err != nil || exitCode != bus.StartupTimeoutExitCode {
		t.Fatalf("child did not enforce its own startup deadline: exit=%d err=%v", exitCode, err)
	}
}
