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

package bus

import (
	"os"
	"time"
)

const childStartupDeadlineEnv = "DWS_EVENT_BUS_STARTUP_DEADLINE"

// StartupTimeoutExitCode distinguishes an expired startup deadline from a
// daemon that rejected its startup configuration.
const StartupTimeoutExitCode = 124

var childStartupTimer *time.Timer

// ChildStartupDeadlineEnv passes the current startup deadline to a detached
// Windows bus, which can outlive the listener that launched it.
func ChildStartupDeadlineEnv(deadline time.Time) string {
	return childStartupDeadlineEnv + "=" + deadline.UTC().Format(time.RFC3339Nano)
}

// ArmChildStartupDeadline is called once, before CLI initialization. The bus
// process enforces this deadline even if the spawning process has exited.
func ArmChildStartupDeadline(args []string) {
	if len(args) < 2 || args[0] != "event" || args[1] != "_bus" {
		return
	}
	deadline, err := time.Parse(time.RFC3339Nano, os.Getenv(childStartupDeadlineEnv))
	if err != nil {
		return
	}
	remaining := time.Until(deadline)
	if remaining <= 0 {
		os.Exit(StartupTimeoutExitCode)
	}
	childStartupTimer = time.AfterFunc(remaining, func() {
		os.Exit(StartupTimeoutExitCode)
	})
}

// MarkChildReady disarms the startup deadline once this process owns its IPC
// listener. A pipe bound by another bus does not disarm this process's timer.
func MarkChildReady() {
	if childStartupTimer != nil {
		childStartupTimer.Stop()
	}
}
