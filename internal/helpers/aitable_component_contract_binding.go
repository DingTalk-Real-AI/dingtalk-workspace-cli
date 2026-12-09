// Copyright 2026 Alibaba Group
// SPDX-License-Identifier: Apache-2.0

package helpers

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/aitableprotocol"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/spf13/cobra"
)

// prepareAitableComponentContract binds only explicit opt-in writes. Omitting
// the flag preserves old calls, including their request count and payload.
func prepareAitableComponentContract(cmd *cobra.Command, args map[string]any) error {
	if !cmd.Flags().Changed("component-contract-version") {
		return nil
	}
	version, _ := cmd.Flags().GetString("component-contract-version")
	if strings.TrimSpace(version) == "" {
		return apperrors.NewValidation("--component-contract-version must not be blank")
	}
	if Caller(CommandContext(cmd)).DryRun() {
		args["componentContractVersion"] = version
		return nil // A preview does not claim that the live service was verified.
	}
	config, _ := args["config"].(map[string]any)
	chartType, _ := config["chartType"].(string)
	chartTypes := []string{chartType}
	response, err := CallMCPToolDataOnServer(cmd.Context(), "aitable", "get_dashboard_widget_templates", map[string]any{"chartTypes": chartTypes, "includeSchema": true})
	if err != nil {
		return err // Read/auth/transport failures never authorize a legacy write.
	}
	if !aitableprotocol.SupportsChartComponentContract(aitableReceiptData(response), version, chartTypes) {
		return apperrors.NewAPI("Component contract is unavailable or changed; refresh it before writing",
			apperrors.WithReason("component_contract_unavailable"), apperrors.WithExecutionStarted(false),
			apperrors.WithRetryable(false), apperrors.WithDetails(map[string]any{"mutationSubmitted": false}))
	}
	args["componentContractVersion"] = version
	return nil
}

// callAitableChartWriteWithContract keeps legacy formatting and request counts.
// An explicit version needs a matching server acknowledgement; missing evidence
// after a write is unknown delivery, never permission to downgrade or replay.
func callAitableChartWriteWithContract(ctx context.Context, tool string, args map[string]any) error {
	version, bound := args["componentContractVersion"]
	if !bound || Caller(ctx).DryRun() {
		if tool == "create_chart" {
			return callMCPToolContext(ctx, tool, args)
		}
		return callAitableToolContext(ctx, tool, args)
	}
	raw, err := CallMCPToolTextOnServerContext(ctx, "aitable", tool, args)
	if err != nil {
		return err
	}
	var receipt map[string]any
	decodeErr := json.Unmarshal([]byte(raw), &receipt)
	data := aitableReceiptData(receipt)
	if decodeErr != nil || receipt["status"] != "success" || data["componentContractVersion"] != version {
		details := map[string]any{"deliveryStatus": "unknown"}
		for _, key := range []string{"baseId", "dashboardId", "chartId"} {
			if value, ok := args[key].(string); ok && value != "" {
				details[key] = value
			}
		}
		if value, ok := data["chartId"].(string); ok && value != "" && details["chartId"] == nil {
			details["chartId"] = value
		}
		return apperrors.NewAPI("Chart write lacks component-version acknowledgement; reconcile known IDs without replay",
			apperrors.WithReason("component_contract_acknowledgement_missing"), apperrors.WithExecutionStarted(true),
			apperrors.WithRetryable(false), apperrors.WithDetails(details))
	}
	// Inspect the acknowledgement without re-encoding config numbers or strings.
	return renderLegacyMCPText(ctx, tool, raw, false)
}
