// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0

package helpers

import (
	"encoding/json"
	"errors"
	"strings"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd/contract"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/jsonutil"
	whiteboardcore "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/whiteboard"
	"github.com/spf13/cobra"
)

func whiteboardAtomicUpdateResultSpec() *contract.ResultSpec {
	return &contract.ResultSpec{
		Outcomes: []contract.ResultOutcome{contract.ResultOutcomeSuccess, contract.ResultOutcomeFailure},
		DataSchema: json.RawMessage(`{"type":"object","description":"原子更新保留旧resultJson与原HSF/扁平回包；新OP仅接受已校验APPLIED，组合命令+update另做精确版本模型读回","properties":{
			"writeReceipt":{"type":"object","description":"扁平MCP形态中的可选2.0回执；非成功状态不会进入成功data","properties":{
				"receiptVersion":{"type":"string","const":"2.0","description":"业务回执版本"},"status":{"type":"string","const":"APPLIED","description":"经回执关系校验的服务端已验证状态"},
				"committedRevision":{"type":"integer","minimum":0,"description":"实际提交版，DOC时为承载文档版本"},"verifiedRevision":{"type":"integer","minimum":0,"description":"必须等于实际提交版"}
			},"required":["receiptVersion","status","committedRevision","verifiedRevision"],"additionalProperties":true},
			"result":{"type":"object","description":"HSF ServiceResult.result原业务对象，保留writeReceipt及旧resultJson","properties":{
				"writeReceipt":{"type":"object","description":"HSF候选回执；APPLIED须版本、目标、映射和服务端效果事实完整，失败保留在error.details中","properties":{
					"receiptVersion":{"type":"string","const":"2.0","description":"业务回执版本"},"status":{"type":"string","const":"APPLIED","description":"已通过回执关系校验的服务端状态"},
					"committedRevision":{"type":"integer","minimum":0,"description":"本次实际提交版"},"verifiedRevision":{"type":"integer","minimum":0,"description":"与提交版相同的效果验证版"}
				},"required":["receiptVersion","status","committedRevision","verifiedRevision"],"additionalProperties":true}
			},"additionalProperties":true}
		},"additionalProperties":true}`),
		SensitivePaths: []string{"nodeId", "partId", "requestId", "writeReceipt.guid", "result.writeReceipt.guid"},
	}
}

// CallWhiteboardUpdateResult preserves Long revisions before generic Shortcut
// decoding can convert them to float64. Non-success ServiceResult bodies are
// recovered only from this whiteboard call's original MCP business error.
func CallWhiteboardUpdateResult(cmd *cobra.Command, tool string, args map[string]any) (map[string]any, *whiteboardcore.WriteReceipt, error) {
	if tool != whiteboardUpdateTool && tool != standaloneWhiteboardUpdateTool || deps.Caller.DryRun() {
		return nil, nil, apperrors.NewValidation("白板写结果入口仅允许非 dry-run 的两个既有 update 工具")
	}
	text, callErr := callMCPToolReturnTextOnServer(cmd.Context(), whiteboardServerID, tool, args)
	recoverCallError := func() error {
		if failure := WhiteboardUpdateFailure(cmd, tool, args, callErr); failure != nil {
			return failure
		}
		return WithWhiteboardRecovery(callErr)
	}
	if callErr != nil {
		var typed *apperrors.Error
		if errors.As(callErr, &typed) && typed.Operation == whiteboardServerID+"/"+tool {
			if fields, ok := typed.Details["writeReceipt"].(map[string]any); ok {
				receipt, _ := whiteboardcore.NormalizeWriteReceipt(map[string]any{"success": false, "writeReceipt": fields}, tool, args)
				return nil, receipt, callErr
			}
		}
		var business *CLIError
		if !errors.As(callErr, &business) || business.Code != CodeMCPToolError {
			return nil, nil, recoverCallError()
		}
		text = business.Message
	}
	var data map[string]any
	decoder := json.NewDecoder(strings.NewReader(text))
	decoder.UseNumber()
	decodeErr := jsonutil.RejectDuplicateObjectKeys([]byte(text))
	if decodeErr == nil {
		decodeErr = decoder.Decode(&data)
	}
	if decodeErr == nil {
		decodeErr = ensureWhiteboardJSONEOF(decoder)
	}
	if callErr != nil && decodeErr != nil {
		return nil, nil, recoverCallError()
	}
	if decodeErr == nil && data != nil {
		if legacy, normalized := whiteboardcore.LegacyGatewayResponse(data, tool, args); normalized {
			// A legacy gateway may materialize only a null array under the
			// optional OP field. Preserve the independently validated old ACK.
			data = legacy
			encoded, _ := json.Marshal(data)
			text = string(encoded)
		}
		receipt, err := whiteboardcore.NormalizeWriteReceipt(data, tool, args)
		if receipt != nil || err != nil {
			if callErr != nil {
				if err == nil {
					err = receipt.Failure("whiteboard_response_conflict", callErr)
				}
				var failure *apperrors.Error
				if errors.As(err, &failure) {
					failure.Cause = callErr
				}
			}
			if err == nil {
				decoded, legacyErr := decodeWhiteboardToolResult(tool, text)
				if legacyErr != nil {
					return data, receipt, receipt.Failure("malformed_legacy_result_json", legacyErr)
				}
				data = decoded
			}
			return data, receipt, err
		}
	}
	if callErr != nil {
		return nil, nil, recoverCallError()
	}
	if strings.TrimSpace(text) == "" {
		return nil, nil, whiteboardUnconfirmedUpdateResponse(tool, args, nil)
	}
	if decodeErr != nil {
		return nil, nil, whiteboardUnconfirmedUpdateResponse(tool, args, invalidWhiteboardToolResult(tool, decodeErr))
	}
	// Keep the established resultJson decoding and public bytes for legacy writes.
	data, err := decodeWhiteboardToolResult(tool, text)
	if err != nil || len(data) == 0 {
		return nil, nil, whiteboardUnconfirmedUpdateResponse(tool, args, err)
	}
	return data, nil, nil
}
