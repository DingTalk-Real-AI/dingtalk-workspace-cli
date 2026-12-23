// Copyright 2026 Alibaba Group
// SPDX-License-Identifier: Apache-2.0

package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"testing"

	authpkg "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/auth"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd/contract"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd/contractfinal"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/localio"
	"github.com/spf13/cobra"
)

func newInputBoundaryTestRoot(mode string, run func(*cobra.Command, []string) error) *cobra.Command {
	scope := &delegatorInvocation{}
	root := &cobra.Command{
		Use: "dws", SilenceErrors: true, SilenceUsage: true,
		PersistentPreRun: func(cmd *cobra.Command, _ []string) { prepareInvocationRun(cmd, scope) },
	}
	root.PersistentFlags().String("output", "", "")
	leaf := &cobra.Command{Use: "leaf", RunE: run}
	contractfinal.RegisterRuntimeContractFinal(leaf, contract.ContractFinalPayload{
		Interface: &contract.InterfaceSpec{Mode: mode},
	})
	root.AddCommand(leaf)
	return root
}

func TestCrossPlatformCoverageInputBoundaryClassifiesBeforeDispatch(t *testing.T) {
	raw := errors.New("missing test parameter")
	pathErr := &os.PathError{Op: "read", Path: "input.json", Err: os.ErrPermission}
	linkErr := &os.LinkError{Op: "rename", Old: "input.json", New: "backup.json", Err: os.ErrPermission}
	for _, tc := range []struct {
		name   string
		mode   string
		err    error
		remote bool
		code   int
	}{
		{name: "mcp input", mode: contract.InterfaceModeMCP, err: raw, code: 3},
		{name: "composite input", mode: contract.InterfaceModeComposite, err: raw, code: 3},
		{name: "local command", mode: contract.InterfaceModeLocal, err: raw, code: 5},
		{name: "after dispatch", mode: contract.InterfaceModeMCP, err: raw, remote: true, code: 5},
		{name: "path I/O", mode: contract.InterfaceModeMCP, err: pathErr, code: 5},
		{name: "rename I/O", mode: contract.InterfaceModeMCP, err: linkErr, code: 5},
		{name: "closed pipe", mode: contract.InterfaceModeComposite, err: io.ErrClosedPipe, code: 5},
		{name: "short write", mode: contract.InterfaceModeMCP, err: io.ErrShortWrite, code: 5},
		{name: "cancellation", mode: contract.InterfaceModeMCP, err: context.Canceled, code: apperrors.ExitCode(context.Canceled)},
		{name: "declared failure", mode: contract.InterfaceModeMCP, err: apperrors.NewInternal("local I/O"), code: 5},
		{name: "missing token", mode: contract.InterfaceModeComposite, err: authpkg.ErrTokenDataNotFound, code: 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := newInputBoundaryTestRoot(tc.mode, func(cmd *cobra.Command, _ []string) error {
				if tc.remote {
					beginRemoteWork(cmd.Context())
				}
				return fmt.Errorf("leaf: %w", tc.err)
			})
			root.SetArgs([]string{"leaf"})
			_, err := corecmd.ExecuteCForTest(root)
			if !errors.Is(err, tc.err) || apperrors.ExitCode(err) != tc.code {
				t.Fatalf("execution error = %v (exit %d), want %v (exit %d)", err, apperrors.ExitCode(err), tc.err, tc.code)
			}
			if tc.code == 3 {
				var typed *apperrors.Error
				if !errors.As(err, &typed) || typed.Category != apperrors.CategoryValidation || typed.Reason != "invalid_parameters" {
					t.Fatalf("input classification = %#v", typed)
				}
			}
		})
	}
}

func TestCrossPlatformCoverageInputBoundaryReuseAndConcurrency(t *testing.T) {
	raw := errors.New("test failure")
	localStarted, dispatched, result := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	local := newInputBoundaryTestRoot(contract.InterfaceModeComposite, func(*cobra.Command, []string) error {
		close(localStarted)
		<-dispatched
		return raw
	})
	local.SetArgs([]string{"leaf"})
	go func() {
		_, err := corecmd.ExecuteCForTest(local)
		result <- err
	}()
	select {
	case <-localStarted:
	case err := <-result:
		t.Fatalf("local leaf did not start: %v", err)
	}
	remote := newInputBoundaryTestRoot(contract.InterfaceModeMCP, func(cmd *cobra.Command, _ []string) error {
		beginRemoteWork(cmd.Context())
		close(dispatched)
		return raw
	})
	remote.SetArgs([]string{"leaf"})
	_, remoteErr := corecmd.ExecuteCForTest(remote)
	if localErr := <-result; remoteErr != raw || apperrors.ExitCode(localErr) != 3 {
		t.Fatalf("overlap: remote %v, local %v (exit %d)", remoteErr, localErr, apperrors.ExitCode(localErr))
	}

	first := true
	var phases []*invocationPhase
	reusable := newInputBoundaryTestRoot(contract.InterfaceModeComposite, func(cmd *cobra.Command, _ []string) error {
		phases = append(phases, cmd.Context().Value(invocationPhaseKey{}).(*invocationPhase))
		if first {
			first = false
			beginRemoteWork(cmd.Context())
		}
		return raw
	})
	reusable.SetArgs([]string{"leaf"})
	for i, want := range []int{5, 3} {
		_, err := corecmd.ExecuteCForTest(reusable)
		if apperrors.ExitCode(err) != want {
			t.Fatalf("reused execution %d: %v, exit = %d, want %d", i, err, apperrors.ExitCode(err), want)
		}
	}
	if phases[0] == phases[1] || !phases[0].remote.Load() || phases[1].remote.Load() {
		t.Fatal("a reused leaf retained the previous execution phase")
	}
}

func TestCrossPlatformCoverageInputBoundarySharesPreRunPhase(t *testing.T) {
	root := newInputBoundaryTestRoot(contract.InterfaceModeMCP, func(*cobra.Command, []string) error {
		return errors.New("after read-only discovery")
	})
	leaf := root.Commands()[0]
	leaf.PreRunE = func(cmd *cobra.Command, _ []string) error {
		beginRemoteWork(cmd.Context())
		return nil
	}
	root.SetArgs([]string{"leaf"})
	_, err := corecmd.ExecuteCForTest(root)
	if apperrors.ExitCode(err) != 5 {
		t.Fatalf("RunE lost the dispatch recorded by PreRunE: %v", err)
	}
}

func TestCrossPlatformCoverageInputBoundaryLateCommandAndAbsentContext(t *testing.T) {
	// Cobra may create completion commands after the prepared tree was built.
	leaf := &cobra.Command{Use: "__complete", Run: func(*cobra.Command, []string) {}}
	prepareInvocationRun(leaf, &delegatorInvocation{})
	if leaf.Annotations[invocationRunBoundary] != "local" {
		t.Fatal("late command did not get the local execution boundary")
	}
	// Token and preflight callers outside a Cobra invocation have no phase.
	beginRemoteWork(nil)
	beginRemoteWork(context.Background())
}

func TestCrossPlatformCoverageInputBoundaryLiveLeaves(t *testing.T) {
	for _, args := range [][]string{
		{"doc", "read"},
		{"oa", "approval", "query-statistic-data"},
		{"drive", "+list", "--page-limit", "2"},
	} {
		t.Run(fmt.Sprint(args), func(t *testing.T) {
			root := NewRootCommand()
			root.SetOut(io.Discard)
			root.SetErr(io.Discard)
			root.SetArgs(append(args, "--format", "json"))
			err := root.Execute()
			if apperrors.ExitCode(err) != 3 {
				t.Fatalf("%v: %v (exit %d), want validation", args, err, apperrors.ExitCode(err))
			}
		})
	}
}

func TestCrossPlatformCoverageInputBoundaryLocalFileRead(t *testing.T) {
	t.Chdir(t.TempDir())
	root := newInputBoundaryTestRoot(contract.InterfaceModeComposite, func(*cobra.Command, []string) error {
		_, err := localio.ReadTextInput("@missing.txt", nil, 0)
		return err
	})
	root.SetArgs([]string{"leaf"})
	_, err := corecmd.ExecuteCForTest(root)
	var typed *apperrors.Error
	if !errors.As(err, &typed) || typed.Category != apperrors.CategoryInternal || apperrors.ExitCode(err) != 5 {
		t.Fatalf("local read classification = %v (exit %d)", err, apperrors.ExitCode(err))
	}
}
