// Copyright 2026 Alibaba Group
// SPDX-License-Identifier: Apache-2.0

package shortcut

import (
	"errors"
	"testing"

	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/helpers"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
	"github.com/spf13/cobra"
)

func TestCrossPlatformCoverageShortcutPagedReadFailureUsesActiveContract(t *testing.T) {
	cmd := &cobra.Command{Use: "read"}
	rt := RuntimeContextForTest(cmd, Shortcut{})
	partial := map[string]any{"complete": false}
	pat := &apperrors.PATError{RawJSON: `{"success":false,"code":"PAT_NO_PERMISSION"}`}
	if err := PagedReadFailure(rt, pat, partial); err != pat {
		t.Fatalf("legacy PAT receipt changed: %v", err)
	}
	cause := apperrors.NewAuth("authentication expired", apperrors.WithRetryAfterSeconds(0))
	var typed *apperrors.Error
	if err := PagedReadFailure(rt, cause, partial); !errors.As(err, &typed) ||
		apperrors.ExitCode(err) != 2 || typed.Details["partialResult"] == nil ||
		typed.RetryAfterSeconds == nil || *typed.RetryAfterSeconds != 0 {
		t.Fatalf("legacy error lost its original classification or partial result: %v", err)
	}
	output.SetCommandRollout(cmd, output.RolloutUnifiedActive)
	var wrapped *helpers.PagedReadFailure
	if err := PagedReadFailure(rt, pat, partial); !errors.As(err, &wrapped) ||
		apperrors.ExitCode(err) != 4 || wrapped.PartialResult["complete"] != false {
		t.Fatalf("unified PAT error lost its original classification or partial result: %v", err)
	}
}
