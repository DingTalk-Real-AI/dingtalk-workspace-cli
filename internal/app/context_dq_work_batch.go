// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package app

import (
	"fmt"
	"strings"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd/contract"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
	"github.com/spf13/cobra"
)

const contextDQWorkBatchUpdateTool = "batch_update_work_ledger_status"

var contextDQWorkBatchActions = []string{"done", "in_progress", "blocked", "open", "snooze", "cancel", "undo_status"}

func newContextDQWorkBatchUpdateCommand(runtime *contextRuntime) *cobra.Command {
	const path = "ec dq work batch-update"
	title := "批量修改多条工作事项状态"
	example := "dws ec dq work batch-update --item-ids 'wl_001,wl_002' --action done --format json"
	return newContextLeaf(corecmd.Spec{
		Use:     "batch-update",
		Short:   title,
		Long:    "批量将多条工作台账事项（1～50 条，建议 2 条以上）一次修改为同一状态（done|in_progress|blocked|open|snooze|cancel|undo_status）。\n每条独立生效；若返回 PARTIAL（部分失败）或 ALL_FAILED，回执完整保留逐项 results 与失败原因，便于只处理失败项。--action snooze 须同时传 --snooze-until。",
		Example: "  " + example + "\n  dws ec dq work batch-update --item-ids 'wl_001,wl_002' --action snooze --snooze-until '2026-12-25' --format json",
		Flags: []corecmd.FlagSpec{
			{Name: "item-ids", Bind: "itemIds", Kind: corecmd.KindStringSlice, Required: true, Usage: "待修改的事项 ID 列表（1～50 个，可重复或逗号分隔）"},
			{Name: "action", Bind: "action", Required: true, Trim: true, Enum: contextDQWorkBatchActions, Usage: "目标状态动作，必填（done|in_progress|blocked|open|snooze|cancel|undo_status）"},
			{Name: "snooze-until", Bind: "snoozeUntil", OmitEmpty: true, Trim: true, Usage: "延后截止时间（仅 --action snooze 时必填，YYYY-MM-DD 或 RFC 3339）"},
		},
		Safety:        contextDQWriteSafety("high", "non_idempotent"),
		OutputRollout: output.RolloutUnifiedActive,
		Contract: corecmd.ContractDecl{
			Identity:    contract.ToolIdentitySpec{ProductID: "ec", Name: "dq_work_batch_update", CanonicalPath: "ec.dq_work_batch_update", CLIPath: path, PrimaryCLIPath: path},
			Description: title,
			Interface:   contextCompositeInterface("通过 11137 调用 " + contextDQWorkBatchUpdateTool + "，批量更新工作事项状态并保留逐项回执"),
			DryRun:      &contract.DryRunSpec{PreviewKind: contract.DryRunPreviewRequest},
			Parameters: []contract.ParamDecl{
				{Name: "item-ids", Property: "itemIds", Required: contextBoolPtr(true), Description: "待更新的事项 ID 列表（1～50 个）"},
				{Name: "action", Property: "action", Required: contextBoolPtr(true), Description: "目标状态动作"},
				{Name: "snooze-until", Property: "snoozeUntil", Description: "延后截止时间（仅 snooze 时必填）"},
			},
			Selection: contract.SelectionSpec{
				AgentSummary: title,
				UseWhen:      []string{"用户明确要求批量把多条工作事项一次改为完成、进行中、受阻、重开、延后、取消或撤销状态"},
				AvoidWhen:    []string{"单条修改、改属性或忽略/删除事项使用 dws ec dq work update"},
				Examples:     []string{example},
			},
			Result: contextResultSpec([]contract.ResultOutcome{contract.ResultOutcomeSuccess, contract.ResultOutcomePartialFailure, contract.ResultOutcomeFailure}, contextDQCommonResultFields(nil)),
		},
		Validate: func(cmd *cobra.Command, _ []string) error {
			rawIDs, _ := cmd.Flags().GetStringSlice("item-ids")
			if _, err := contextDQParseUniqueIDs(rawIDs, "item-ids", 1, 50); err != nil {
				return err
			}
			action := strings.TrimSpace(flagString(cmd, "action"))
			snoozeUntil := strings.TrimSpace(flagString(cmd, "snooze-until"))
			if action == "snooze" {
				if snoozeUntil == "" {
					return apperrors.NewValidation("--action snooze 必须同时指定 --snooze-until")
				}
				return contextDQValidateDateOrRFC3339("snooze-until", snoozeUntil, false)
			}
			if snoozeUntil != "" {
				return apperrors.NewValidation("--snooze-until 仅可与 --action snooze 一起使用")
			}
			return nil
		},
		ResultInvoke: func(c *corecmd.Ctx, args map[string]any) (output.CommandResult, error) {
			rawIDs, _ := c.Command().Flags().GetStringSlice("item-ids")
			ids, err := contextDQParseUniqueIDs(rawIDs, "item-ids", 1, 50)
			if err != nil {
				return nil, err
			}
			args["itemIds"] = strings.Join(ids, ",")
			receipt, dry, err := runtime.invokeContextDQ(c, contextDQWorkBatchUpdateTool, args)
			if err != nil {
				return nil, err
			}
			if dry {
				return output.Success(receipt, output.WithDryRun()), nil
			}
			code := strings.ToUpper(firstNonEmpty(stringMapValue(receipt, "code"), stringMapValue(receipt, "errorCode")))
			if code == "PARTIAL" {
				return contextDQBatchPartialResult(ids, receipt)
			}
			if err := contextDQCheckReceiptError(c.Command(), contextDQWorkBatchUpdateTool, receipt); err != nil {
				return nil, err
			}
			return output.Success(receipt), nil
		},
	})
}

func contextDQParseUniqueIDs(raw []string, flagName string, minCount, maxCount int) ([]string, error) {
	seen := make(map[string]bool, len(raw))
	ids := make([]string, 0, len(raw))
	for _, entry := range raw {
		id := strings.TrimSpace(entry)
		if id == "" || seen[id] {
			return nil, apperrors.NewValidation(fmt.Sprintf("--%s 不能包含空值或重复 ID", flagName))
		}
		seen[id] = true
		ids = append(ids, id)
	}
	if len(ids) < minCount || len(ids) > maxCount {
		return nil, apperrors.NewValidation(fmt.Sprintf("--%s 须提供 %d～%d 个有效 ID", flagName, minCount, maxCount))
	}
	return ids, nil
}

func contextDQBatchPartialResult(ids []string, receipt map[string]any) (output.CommandResult, error) {
	data := contextDQDataMap(receipt)
	traceID := contextBusinessTraceID(receipt, data)
	rows, _ := data["results"].([]any)
	const tool = contextDQWorkBatchUpdateTool
	unconfirmed := func() (output.CommandResult, error) {
		return nil, apperrors.NewAPI("批量回执无法确认部分成功，请先核对各事项状态，勿整批重试",
			apperrors.WithReason("context_business_error"),
			apperrors.WithServerDiag(apperrors.ServerDiagnostics{TraceID: traceID, ServerErrorCode: "PARTIAL"}),
			apperrors.WithDetails(map[string]any{"mcp_tool": tool, "mcp_id": contextDQMCPID, "itemIds": ids, "results": rows, "requestId": contextBusinessRequestID(receipt, data)}),
			apperrors.WithActions("dws ec dq work ls --format json"))
	}
	byID := make(map[string]map[string]any, len(ids))
	for _, id := range ids {
		byID[id] = nil
	}
	for _, raw := range rows {
		row, _ := raw.(map[string]any)
		id := firstNonEmpty(stringMapValue(row, "itemId"), stringMapValue(row, "id"))
		if prev, requested := byID[id]; !requested || prev != nil {
			return unconfirmed()
		}
		byID[id] = row
	}
	var succeeded []any
	var failed []output.PartialFailedEntry
	var unknown []output.PartialUnknownEntry
	for _, itemID := range ids {
		row := byID[itemID]
		itemCode := strings.ToUpper(strings.TrimSpace(firstNonEmpty(stringMapValue(row, "code"), stringMapValue(row, "errorCode"))))
		itemStatus := strings.ToUpper(strings.TrimSpace(stringMapValue(row, "status")))
		okFlag, hasOK := row["ok"].(bool)
		successFlag, hasSuccess := row["success"].(bool)
		codeOK := itemCode == "OK" || itemCode == "SUCCESS"
		rejected := (hasOK && !okFlag) || (hasSuccess && !successFlag) || itemStatus == "FAILED" || itemStatus == "ERROR" ||
			(itemCode != "" && !codeOK && itemCode != "UNKNOWN") || stringMapValue(row, "error") != "" || stringMapValue(row, "errorMsg") != ""
		if !rejected {
			confirmed := okFlag || successFlag || codeOK || itemStatus == "OK" || itemStatus == "SUCCESS" || itemStatus == "UPDATED" || itemStatus == "SUCCEEDED"
			if confirmed && itemStatus != "UNKNOWN" && itemCode != "UNKNOWN" {
				succeeded = append(succeeded, row)
			} else {
				unknown = append(unknown, output.PartialUnknownEntry{ID: itemID, Reason: "缺少明确结果，请用 dws ec dq work ls 核对实际状态"})
			}
			continue
		}
		msg := firstNonEmpty(stringMapValue(row, "message"), stringMapValue(row, "errorMsg"), stringMapValue(row, "error"), itemCode, "该事项更新失败")
		failed = append(failed, output.PartialFailedEntry{
			ID: itemID,
			Error: &output.ErrorInfo{
				Type:         "api",
				Subtype:      "context_business_error",
				UpstreamCode: itemCode,
				Message:      msg,
				TraceID:      traceID,
				Details:      map[string]any{"mcp_tool": tool, "result": row},
			},
		})
	}
	if len(succeeded) == 0 || len(succeeded) == len(ids) {
		return unconfirmed()
	}
	partial, err := output.NewPartialData(len(ids), succeeded, failed, unknown)
	if err != nil {
		return unconfirmed()
	}
	return output.Partial(partial), nil
}
