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

package corecmd

import (
	"context"
	"fmt"
	"sync/atomic"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
	"github.com/spf13/cobra"
)

// ExecuteForTest prepares standalone test commands as the app factory does,
// then executes them. Reusing a prepared command preserves Cobra flag state;
// tests of independent invocations must construct fresh commands.
// Production must prepare during assembly and call Cobra directly.
func ExecuteForTest(cmd *cobra.Command) error {
	_, err := ExecuteCForTest(cmd)
	return err
}

// ExecuteCForTest is ExecuteForTest with Cobra's executed-command result.
// Preparation-contract tests should call PrepareCommandTree directly instead.
func ExecuteCForTest(cmd *cobra.Command) (*cobra.Command, error) {
	if cmd == nil {
		return nil, fmt.Errorf("corecmd.ExecuteCForTest: cmd is nil")
	}
	root := cmd.Root()
	if root.Annotations[preparedCommandAnnotation] == "" {
		if err := PrepareCommandTree(root); err != nil {
			return nil, err
		}
	}
	// Production installs a result store at the root execution boundary
	// (internal/app/root.go); mirror it so ResultInvoke commands under test
	// can StoreResult. Emission stays with the caller: tests capture output
	// by setting the writer after execution and calling EmitStoredResult.
	ctx := cmd.Context()
	if ctx == nil {
		ctx = context.Background()
	}
	ctx, _ = output.WithResultStore(ctx)
	cmd.SetContext(ctx)
	observer := executionCaptureForTest.Load()
	if observer == nil {
		return cmd.ExecuteC()
	}
	type savedRun struct {
		cmd *cobra.Command
		run func(*cobra.Command, []string) error
	}
	var saved []savedRun
	var ends []func(error)
	var decorate func(*cobra.Command)
	decorate = func(node *cobra.Command) {
		if node.RunE != nil {
			inner := node.RunE
			saved = append(saved, savedRun{node, inner})
			node.RunE = func(current *cobra.Command, args []string) error {
				if end := observer.begin(current, args); end != nil {
					ends = append(ends, end)
				}
				return inner(current, args)
			}
		}
		for _, child := range node.Commands() {
			decorate(child)
		}
	}
	decorate(root)
	defer func() {
		for _, entry := range saved {
			entry.cmd.RunE = entry.run
		}
	}()
	executed, err := cmd.ExecuteC()
	for _, end := range ends {
		end(err)
	}
	return executed, err
}

// ExecuteContextForTest prepares and executes with the supplied Cobra context.
func ExecuteContextForTest(cmd *cobra.Command, ctx context.Context) error {
	_, err := ExecuteContextCForTest(cmd, ctx)
	return err
}

// ExecuteContextCForTest preserves ExecuteContextC context assignment semantics.
func ExecuteContextCForTest(cmd *cobra.Command, ctx context.Context) (*cobra.Command, error) {
	if cmd == nil {
		return nil, fmt.Errorf("corecmd.ExecuteContextCForTest: cmd is nil")
	}
	cmd.SetContext(ctx)
	return ExecuteCForTest(cmd)
}

// Acceptance recording is available only through the standalone test executor.
// The CLI/Server production execution path never calls this facility.
type executionCaptureSlot struct {
	begin func(*cobra.Command, []string) func(error)
}

var executionCaptureForTest atomic.Pointer[executionCaptureSlot]

func RegisterExecutionCaptureForTest(begin func(*cobra.Command, []string) func(error)) {
	if begin == nil || !executionCaptureForTest.CompareAndSwap(nil, &executionCaptureSlot{begin: begin}) {
		panic("execution capture already registered")
	}
}

// BeginExecutionCaptureForTest observes direct declaration-level test execution.
// It is never used by production command construction or execution.
func BeginExecutionCaptureForTest(cmd *cobra.Command, args []string) func(error) {
	if observer := executionCaptureForTest.Load(); observer != nil {
		return observer.begin(cmd, args)
	}
	return nil
}
