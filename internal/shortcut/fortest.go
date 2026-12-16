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

package shortcut

import (
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	"github.com/spf13/cobra"
)

// Cross-package test helpers. Production code must not call these; the
// ForTest suffix is the boundary.

// RuntimeContextForTest constructs a RuntimeContext for cross-package tests.
func RuntimeContextForTest(cmd *cobra.Command, s Shortcut) *RuntimeContext {
	return &RuntimeContext{cmd: cmd, shortcut: s}
}

// ExecuteDeclarationForTest preserves direct test invocation and optional
// acceptance recording without changing the production Shortcut runtime.
func ExecuteDeclarationForTest(s Shortcut, rt *RuntimeContext) error {
	cmd := rt.Command()
	if cmd.Annotations == nil {
		cmd.Annotations = map[string]string{}
	}
	cmd.Annotations["dws.acceptance.capture.path"] = s.Service + " " + s.Command
	end := corecmd.BeginExecutionCaptureForTest(cmd, nil)
	err := s.Execute(rt)
	if end != nil {
		end(err)
	}
	return err
}
