// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0

package helpers

import (
	"context"
	"errors"

	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/pkg/paging"
	"github.com/spf13/cobra"
)

var validateRuntimeResult = output.ValidateResult

// ReturnIncompleteResult closes an incomplete-result invocation according to
// the command's output rollout without issuing another business request.
//
// Unified commands return the structured terminal error and publish no
// success-shaped payload. Dual-validation commands validate the once-built
// shadow result, preserve the established legacy bytes, and then return the
// structured terminal error. Legacy commands preserve both their output and
// their historical terminal error (which may be nil).
func ReturnIncompleteResult(
	cmd *cobra.Command,
	shadow output.CommandResult,
	terminalErr error,
	legacyErr error,
	writeLegacy func() error,
) error {
	if output.UsesUnifiedResult(cmd) {
		return terminalErr
	}
	if output.CommandRollout(cmd) == output.RolloutDualValidate {
		if validationErr := validateRuntimeResult(shadow); validationErr != nil {
			return errors.Join(terminalErr, validationErr)
		}
	}
	if outputErr := writeLegacy(); outputErr != nil {
		return outputErr
	}
	if output.CommandRollout(cmd) == output.RolloutDualValidate {
		return terminalErr
	}
	return legacyErr
}

// PagedReadFailure carries recovered business data alongside the original
// failure. Only unified commands return it to the root result adapter.
type PagedReadFailure struct {
	Cause         error
	PartialResult map[string]any
}

func (e *PagedReadFailure) Error() string { return e.Cause.Error() }
func (e *PagedReadFailure) Unwrap() error { return e.Cause }

func PagedFailureForCommand(cmd *cobra.Command, cause error, partial map[string]any) error {
	if cause != nil && partial != nil && output.ActiveContract(cmd) == output.ContractUnified {
		return &PagedReadFailure{Cause: cause, PartialResult: partial}
	}
	return cause
}

// PagingError converts an incomplete read into a failure only when there was
// an actual error, an unproven empty result, or a deadline before the first page.
func PagingError(result paging.Result, operation string) error {
	switch result.StopReason {
	case paging.StopDeadline:
		if result.Pages > 0 {
			return nil
		}
		return apperrors.NewAPI("读取第一页前已到时限",
			apperrors.WithOperation(operation),
			apperrors.WithFailureStage("pagination"),
			apperrors.WithReason("timeout"),
			apperrors.WithRetryable(true),
			apperrors.WithCause(context.DeadlineExceeded))
	case paging.StopPageLimit:
		return nil
	}
	if result.EmptyUnproven() && result.Err == nil {
		return apperrors.NewAPI("服务端返回空页，缺少有效的分页结束证据",
			apperrors.WithOperation(operation),
			apperrors.WithFailureStage("pagination"),
			apperrors.WithExecutionStarted(true),
			apperrors.WithReason(string(result.StopReason)))
	}
	return result.Err
}

func AddPagingOutcome(payload map[string]any, result paging.Result) {
	payload["complete"] = result.Complete
	payload["stopReason"] = string(result.StopReason)
	payload["warnings"] = append([]string{}, result.Warnings...)
}

// PagingMeta publishes the framework's two supported states. When unread
// data has no safe continuation, the business payload describes that stop.
func PagingMeta(result paging.Result) *output.Meta {
	meta := &output.Meta{Count: output.NewCount(result.Items)}
	if result.Complete || result.LastCursor != "" {
		meta.Pagination = &output.Pagination{
			EndpointExhausted: result.Complete,
			NextToken:         result.LastCursor,
			Pages:             result.Pages,
			Items:             result.Items,
		}
	}
	return meta
}
