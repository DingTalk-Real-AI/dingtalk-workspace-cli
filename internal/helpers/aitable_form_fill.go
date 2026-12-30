// Copyright 2026 Alibaba Group
// SPDX-License-Identifier: Apache-2.0

package helpers

import (
	"context"
	"math"

	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/i18n"
)

// ReadAitableFormFillModel checks that the gateway returned a versioned filling
// model. Older gateways can ignore purpose and return the management list.
func ReadAitableFormFillModel(ctx context.Context, args map[string]any, purpose string) error {
	if purpose != "fill" {
		return apperrors.NewValidation(i18n.T("--purpose 可省略，或传 fill"))
	}
	args["purpose"] = purpose
	const tool = "list_form_fields"
	if deps.Caller.DryRun() {
		return CallMCPToolOnServerContext(ctx, "aitable-helper", tool, args)
	}
	receipt, err := readVersionedFormFillModel(ctx, args)
	if err != nil {
		return err
	}
	return renderAitableReceipt(tool, receipt)
}

// CheckAitableFormFillOnly asks only for the exact form, never the answers or a
// client token. A management list or an older filling model cannot opt us in.
func CheckAitableFormFillOnly(ctx context.Context, scope FormSubmissionScope) (bool, error) {
	return scope.hasFillCapability(ctx, "fillOnly")
}

func (scope FormSubmissionScope) hasFillCapability(ctx context.Context, name string) (bool, error) {
	args := scope.formArgs()
	args["purpose"] = "fill"
	model, err := readVersionedFormFillModel(ctx, args)
	if err != nil {
		return false, err
	}
	capabilities, _ := aitableReceiptData(model)["capabilities"].(map[string]any)
	return capabilities[name] == true, nil
}

func readVersionedFormFillModel(ctx context.Context, args map[string]any) (any, error) {
	receipt, err := CallMCPToolDataOnServer(ctx, "aitable-helper", "list_form_fields", args)
	if err != nil {
		return nil, err
	}
	data := aitableReceiptData(receipt)
	version, validVersion := formShareInteger(data["docVersion"])
	capabilities, _ := data["capabilities"].(map[string]any)
	_, validCapability := capabilities["keyedWrite"].(bool)
	_, validFields := data["fields"].([]any)
	validRules := data["ruleStatus"] == "available" || data["ruleStatus"] == "unknown"
	if !validVersion || version < 0 || version > math.MaxInt32 ||
		!validCapability || !validFields || !validRules || data["baseId"] != args["baseId"] ||
		data["tableId"] != args["tableId"] || data["viewId"] != args["viewId"] {
		return nil, apperrors.NewAPI(i18n.T("服务端未返回可确认版本的填写模型，检查网关和表单服务是否支持 purpose=fill"),
			apperrors.WithReason("form_fill_model_unavailable"), apperrors.WithRetryable(false))
	}
	return receipt, nil
}
