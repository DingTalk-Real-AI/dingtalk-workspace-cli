// Copyright 2026 Alibaba Group
// SPDX-License-Identifier: Apache-2.0

package app

import (
	"context"
	"errors"
	"io"
	"os"
	"sync/atomic"

	authpkg "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/auth"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd/contract"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd/contractfinal"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/spf13/cobra"
)

type invocationPhaseKey struct{}

type invocationPhase struct {
	remote atomic.Bool
}

// beginRemoteWork records dispatch or credential resolution on the invocation
// that owns ctx, including when a runner uses a goroutine for token prefetch.
func beginRemoteWork(ctx context.Context) {
	if ctx == nil {
		return
	}
	if phase, ok := ctx.Value(invocationPhaseKey{}).(*invocationPhase); ok {
		phase.remote.Store(true)
	}
}

const invocationRunBoundary = "dws.internal.invocation.run_boundary"

// prepareInvocationRun installs the command wrappers once. Only the phase is
// renewed on reuse, so failed and successful invocations share no state.
func prepareInvocationRun(cmd *cobra.Command, scope *delegatorInvocation) {
	if cmd.Annotations[invocationRunBoundary] == "" {
		mode := "local"
		final, ok := contractfinal.RuntimeContractFinal(cmd)
		if ok && final.Interface != nil && (final.Interface.Mode == contract.InterfaceModeMCP || final.Interface.Mode == contract.InterfaceModeComposite) {
			mode = "remote"
			cmd.RunE = wrapInputErrorBoundary(cmd.RunE)
			cmd.PreRunE = wrapInputErrorBoundary(cmd.PreRunE)
		}
		installOutputSinkRunBoundary(cmd)
		// The delegator scope also has to be cleared if opening the output sink fails.
		cmd.RunE = wrapDelegatorInvocationHook(scope, cmd.RunE, false)
		if cmd.Annotations == nil {
			cmd.Annotations = make(map[string]string)
		}
		cmd.Annotations[invocationRunBoundary] = mode
	}
	if cmd.Annotations[invocationRunBoundary] == "remote" {
		cmd.SetContext(context.WithValue(cmd.Context(), invocationPhaseKey{}, &invocationPhase{}))
	}
}

func wrapInputErrorBoundary(run func(*cobra.Command, []string) error) func(*cobra.Command, []string) error {
	if run == nil {
		return nil
	}
	return func(cmd *cobra.Command, args []string) error {
		phase, _ := cmd.Context().Value(invocationPhaseKey{}).(*invocationPhase)
		err := run(cmd, args)
		if err == nil || apperrors.PreserveClassification(err) {
			return err
		}
		if errors.Is(err, authpkg.ErrTokenDataNotFound) {
			return tokenResolutionError(err)
		}
		if phase.remote.Load() {
			return err
		}
		// Some older leaves still return raw filesystem or stream errors. Keep
		// their internal category even if they have not reached the shared I/O layer.
		var pathErr *os.PathError
		var linkErr *os.LinkError
		if errors.As(err, &pathErr) || errors.As(err, &linkErr) ||
			errors.Is(err, io.ErrClosedPipe) || errors.Is(err, io.ErrShortWrite) {
			return err
		}
		return apperrors.NormalizeValidation(err, apperrors.WithReason("invalid_parameters"))
	}
}
