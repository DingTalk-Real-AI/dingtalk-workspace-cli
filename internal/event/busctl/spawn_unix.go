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

//go:build !windows

package busctl

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"syscall"
)

// Spawn forks a
// detached `dws event _bus --client-id <id>` child and waits for the inherited
// ready pipe. Windows has a named-pipe implementation in spawn_windows.go.
//
// stdio detach (plan invariant #7):
//   - cmd.Stdout / cmd.Stderr set to nil so the child's own writes don't
//     pollute the parent's NDJSON stream
//   - Setsid on Unix so the child survives parent SIGHUP / parent exit
//   - CREATE_NEW_PROCESS_GROUP on Windows (set in spawn_windows.go)
//
// Child startup (handled by the eventcmd._bus handler, P6):
//   - Opens os.NewFile(<DWS_EVENT_BUS_READY_FD>, "ready")
//   - On startup success → writes 'R' and closes
//   - On startup failure  → writes 'E' and closes (child exits)
//
// Parent (this function):
//   - Holds the read end open until either 1 byte is read or ReadyTimeout
//   - Returns ErrSpawnFailed for 'E', ErrSpawnTimeout otherwise
func Spawn(cfg SpawnConfig) (pid int, err error) {
	if cfg.ClientID == "" {
		return 0, errors.New("busctl: SpawnConfig.ClientID is required")
	}
	if cfg.ExecPath == "" {
		execPath, err := spawnExecutable()
		if err != nil {
			return 0, fmt.Errorf("busctl: locate executable: %w", err)
		}
		cfg.ExecPath = execPath
	}
	if cfg.Env == nil {
		cfg.Env = os.Environ()
	}

	pr, pw, err := spawnPipe()
	if err != nil {
		return 0, fmt.Errorf("busctl: pipe: %w", err)
	}
	defer pr.Close()
	// pw is passed to the child; close in parent after Start so only the
	// child holds the write end (so reads return EOF if child dies before
	// signalling, helping us distinguish death from slow startup).

	args := append([]string{"event", "_bus", "--client-id", cfg.ClientID}, cfg.ExtraArgs...)
	cmd := exec.Command(cfg.ExecPath, args...)
	cmd.Env = append(cfg.Env, ReadyFDEnv+"=3")
	cmd.ExtraFiles = []*os.File{pw} // child sees fd 3 = pw
	cmd.Stdin = nil
	cmd.Stdout = nil
	cmd.Stderr = nil
	applyDetach(cmd) // platform-specific Setsid / new process group

	if err := cmd.Start(); err != nil {
		_ = pw.Close()
		return 0, fmt.Errorf("busctl: start %s: %w", cfg.ExecPath, err)
	}
	pid = cmd.Process.Pid

	// Close parent's copy of the write end immediately. Now only the child
	// holds it; reading on pr will return EOF when the child exits without
	// signalling, instead of blocking forever.
	_ = pw.Close()

	// The detached child owns its own process group. Wait in the background to
	// release its process resources; the caller only retains the numeric PID.
	go func() { _ = cmd.Wait() }()

	// Wait for ready byte.
	if err := waitReady(callerContext(cfg.Context), pr); err != nil {
		return pid, err
	}
	return pid, nil
}

// applyDetach configures the child to live past parent death and not share
// the parent's controlling terminal. Setsid puts the child in a new
// session, so SIGHUP on the parent's controlling tty (e.g. SSH disconnect)
// does not propagate. Setpgid is implied by Setsid.
func applyDetach(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{
		Setsid: true,
	}
}
