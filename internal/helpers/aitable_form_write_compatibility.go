// Copyright 2026 Alibaba Group
// SPDX-License-Identifier: Apache-2.0

package helpers

import (
	"context"

	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/i18n"
	"github.com/spf13/cobra"
)

type checkedFormWriteRoute struct{ tool string }

func formWritePreview(cmd *cobra.Command) bool {
	flag := cmd.Flag("dry-run")
	return (deps.Caller != nil && deps.Caller.DryRun()) || (flag != nil && flag.Value.String() == "true")
}

// Helper tools can also be served by the main gateway. Check the selected
// product before any write (including a cover upload) and reuse it for this
// tool only. Restore the context when the command finishes or fails.
func prepareFormHelperWrite(cmd *cobra.Command, tool, parameter, parameterType string) (func(), error) {
	if formWritePreview(cmd) {
		return func() {}, nil
	}
	previous := cmd.Context()
	ctx := previous
	if ctx == nil {
		ctx = context.Background()
	}
	product, err := resolveCompatibleToolServer(ctx, "aitable-helper", tool)
	if err != nil {
		return nil, err
	}
	if err := requireAitableFormWriteParameter(cmd, product, tool, parameter, parameterType); err != nil {
		return nil, err
	}
	cmd.SetContext(context.WithValue(ctx, checkedFormWriteRoute{tool}, product))
	return func() { cmd.SetContext(previous) }, nil
}

// requireAitableFormWriteParameter prevents sending a new mutation parameter to an older gateway.
func requireAitableFormWriteParameter(cmd *cobra.Command, product, tool, parameter, parameterType string) error {
	if formWritePreview(cmd) {
		return nil
	}
	reader, ok := deps.Caller.(interface {
		SupportsAitableFormWriteParameter(context.Context, string, string, string, string) (bool, error)
	})
	if ok {
		supported, err := reader.SupportsAitableFormWriteParameter(cmd.Context(), product, tool, parameter, parameterType)
		if err != nil {
			return err
		}
		if supported {
			return nil
		}
	}
	return apperrors.NewDiscovery(i18n.Tf("当前 MCP 写入路由未确认支持 %s 的 %s，表单写入未发送", tool, parameter),
		apperrors.WithReason("form_write_parameter_unavailable"), apperrors.WithExecutionStarted(false),
		apperrors.WithRetryable(false))
}
