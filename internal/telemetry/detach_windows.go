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
	"context"
	"os"
	"os/exec"
	"syscall"
)

const detachedFlags = 0x00000008 | 0x00000200

func detach(cmd *exec.Cmd) {
	// Detached console process, separate Ctrl+C group, and no console window.
	// Standard handles are explicitly supplied by os/exec (stdin pipe / NUL).
	// DETACHED_PROCESS prevents console creation; HideWindow is redundant here.
	// A sender suspended before the Go runtime never runs its 6s timer.
	// StartStaleWorkerReaper is the wall-clock backstop. Do not replace it
	// with a job CPU-time limit: a Suspended process does not accumulate one.
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: detachedFlags, HideWindow: true}
}

// Keep the shipping default until delivery and orphan rates are measured on
// the affected installation. Both arms use the same sender and anonymous pipe.
func platformLauncher() func(context.Context, []byte) error {
	if os.Getenv("DWS_TELEMETRY_STARTUP_EXPERIMENT") == "guarded" {
		return launchGuarded
	}
	return launchDetached
}
