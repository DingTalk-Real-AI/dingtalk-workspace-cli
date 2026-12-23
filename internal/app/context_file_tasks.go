// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License").

package app

import (
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd/contract"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
	"github.com/spf13/cobra"
)

const contextTaskListHelp = "忘记回执时，从 ec ls 获取 Dataset 空间 ID，按时间倒序列出本人近七天仍有权限查看的导入批次。用 ec task status --operation-id <taskId> 查详情。即使当前页为空，只要返回 nextCursor 就保持筛选条件并传 --cursor 继续。ACCEPTED 表示已接入，SUCCEEDED 才表示学习完成，UNKNOWN 表示尚未确认。"

func contextTaskPageFlags(limit string) []corecmd.FlagSpec {
	return []corecmd.FlagSpec{
		{Name: "cursor", Bind: "cursor", OmitEmpty: true, Usage: "原查询返回的 nextCursor，保持查询条件不变"},
		{Name: "limit", Bind: "limit", Kind: corecmd.KindInt, Default: limit, Usage: "每页条数，1 至 100"},
	}
}

func contextTaskParams(flags []corecmd.FlagSpec) []contract.ParamDecl {
	var params []contract.ParamDecl
	for _, f := range flags {
		p := contract.ParamDecl{Name: f.Name, Property: f.Bind, Description: f.Usage, InterfaceType: "string"}
		if f.Required {
			p.Required = contextBoolPtr(true)
		}
		if f.Kind == corecmd.KindInt {
			p.InterfaceType = "integer"
		}
		params = append(params, p)
	}
	return params
}

func contextValidateTaskPage(c *cobra.Command) error {
	n, _ := c.Flags().GetInt("limit")
	if n < 1 || n > 100 {
		return apperrors.NewValidation("--limit 必须为 1 至 100")
	}
	return nil
}

func newContextFileTaskListCommand(r *contextRuntime) *cobra.Command {
	flags := []corecmd.FlagSpec{
		contextRequiredFlag("context-set", "contextSetId", "ec ls 返回的 Dataset 空间 ID"),
		{Name: "status", Bind: "status", OmitEmpty: true, Enum: []string{"ACCEPTED", "QUEUED", "PROCESSING", "SUCCEEDED", "FAILED", "PARTIAL_FAILED", "UNKNOWN", "STOPPED", "UNSUPPORTED"}, Usage: "学习状态。FAILED 也匹配含失败文件的批次"},
		{Name: "from", Bind: "from", OmitEmpty: true, Usage: "起始 Unix 毫秒（含）"},
		{Name: "to", Bind: "to", OmitEmpty: true, Usage: "截止 Unix 毫秒（不含）"},
	}
	flags = append(flags, contextTaskPageFlags("10")...)
	decl := contextFileContract("task_list", "ec task list", contextTaskListHelp, contextTaskParams(flags))
	decl.Selection.Examples = []string{"dws ec task list --context-set <空间ID> --status FAILED --limit 10 --format json"}
	decl.Pagination = &contract.PaginationSpec{Kind: "cursor", CursorParameter: "cursor"}
	decl.Result = contextResultSpec([]contract.ResultOutcome{contract.ResultOutcomeSuccess, contract.ResultOutcomeFailure}, map[string]any{
		"items":                map[string]any{"type": "array", "description": "按提交时间倒序的批次，含 taskId、submittedAt、taskType、source、status、counts", "items": map[string]any{"type": "object", "additionalProperties": true}},
		"nextCursor":           contextLearningField("string", "下一页的不透明游标"),
		"historyAvailableFrom": map[string]any{"type": []string{"integer", "string", "null"}, "description": "最早可查的 Unix 毫秒时间"},
	})
	return newContextLeaf(corecmd.Spec{Use: "list", Short: "只凭知识空间找回近期文件学习批次", Long: contextTaskListHelp, Example: "  " + decl.Selection.Examples[0], Flags: flags, Safety: contextReadSafety(), Contract: decl, OutputRollout: output.RolloutUnifiedActive,
		Validate: func(c *cobra.Command, _ []string) error { return contextValidateTaskPage(c) },
		ResultInvoke: func(c *corecmd.Ctx, args map[string]any) (output.CommandResult, error) {
			space := stringMapValue(args, "contextSetId")
			if !contextIsDatasetID(space) {
				return nil, apperrors.NewValidation("--context-set 请使用 ec ls 返回的 Dataset 空间 ID")
			}
			var start int64
			for _, name := range []string{"from", "to"} {
				if !c.Command().Flags().Changed(name) {
					delete(args, name)
					continue
				}
				n, err := strconv.ParseInt(stringMapValue(args, name), 10, 64)
				if err != nil || n < 0 || name == "to" && n <= start {
					return nil, apperrors.NewValidation("--from 和 --to 使用非负 Unix 毫秒，截止时间须晚于起始时间")
				}
				args[name] = n
				start = n
			}
			if r.dryRun() {
				return output.Success(map[string]any{"executed": false, "params": args}, output.WithDryRun()), nil
			}
			ctx := c.Command().Context()
			s, err := r.session(ctx, contextSourceMCPID, []string{space})
			if err != nil {
				return nil, err
			}
			page, err := s.call(ctx, "context_task_list", args)
			if err != nil {
				return nil, err
			}
			items, ok := page["items"].([]any)
			if !ok {
				return nil, contextFileResponseError()
			}
			for _, raw := range items {
				summary, _ := raw.(map[string]any)
				if !contextTaskSummaryValid(summary) {
					return nil, contextFileResponseError()
				}
			}
			return output.Success(page, contextTaskPagination(page, len(items))), nil
		}})
}

func contextTaskPagination(page map[string]any, count int) output.ResultOption {
	next, _ := page["nextCursor"].(string)
	return output.WithMeta(&output.Meta{Pagination: &output.Pagination{
		EndpointExhausted: next == "", NextToken: next, Pages: 1, Items: count,
	}})
}

func contextTaskSummaryValid(summary map[string]any) bool {
	id := stringMapValue(summary, "taskId")
	return strings.HasPrefix(id, "ecb_") && contextRecoverySafeID(id) && stringMapValue(summary, "status") != "" && stringMapValue(summary, "taskType") != "" && stringMapValue(summary, "source") != "" && summary["submittedAt"] != nil
}

func contextTaskDetail(ctx context.Context, s contextSession, id string, args map[string]any) (output.CommandResult, error) {
	req := map[string]any{"taskId": id, "limit": args["limit"]}
	if cursor := stringMapValue(args, "cursor"); cursor != "" {
		req["cursor"] = cursor
	}
	detail, err := s.call(ctx, "context_task_get", req)
	if err != nil {
		return nil, err
	}
	summary, _ := detail["summary"].(map[string]any)
	items, ok := detail["items"].([]any)
	if !ok || !contextTaskSummaryValid(summary) || stringMapValue(summary, "taskId") != id {
		return nil, contextFileResponseError()
	}
	data := map[string]any{"result": detail, "learningReady": summary["status"] == "SUCCEEDED"}
	return output.Success(data, contextTaskPagination(detail, len(items))), nil
}

// A registration binds the exact preflight manifest to the server's upload
// keys. Never infer a key from an ID or use response order as the file index.
func contextTaskUploadKeys(reg map[string]any, count int) (string, []string, error) {
	id := stringMapValue(reg, "taskId")
	rows, ok := reg["items"].([]any)
	if !ok || len(rows) != count || !strings.HasPrefix(id, "ecb_") || !contextRecoverySafeID(id) {
		return "", nil, contextFileResponseError()
	}
	keys := make([]string, count)
	seen := make(map[string]bool, count)
	for _, raw := range rows {
		row, _ := raw.(map[string]any)
		i, valid := contextGeneration(row["index"])
		key, _ := row["idempotencyKey"].(string)
		if !valid || i >= count || keys[i] != "" || key == "" || strings.TrimSpace(key) != key || seen[key] {
			return "", nil, contextFileResponseError()
		}
		keys[i] = key
		seen[key] = true
	}
	return id, keys, nil
}

func contextManifestFile(path string, caps map[string]any) (map[string]any, os.FileInfo, error) {
	f, err := openContextInput(path)
	if err != nil {
		return nil, nil, apperrors.NewValidation("无法读取本地文件", apperrors.WithCause(err))
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() < 1 {
		return nil, nil, apperrors.NewValidation("仅支持非空普通文件")
	}
	if err := contextFileAdmission(caps, contextUploadInput{Name: info.Name(), Size: info.Size()}); err != nil {
		return nil, nil, err
	}
	entry, err := contextHashManifestFile(f, info)
	return entry, info, err
}

func contextHashManifestFile(f io.Reader, info os.FileInfo) (map[string]any, error) {
	hash := sha256.New()
	if n, err := io.Copy(hash, f); err != nil || n != info.Size() {
		return nil, apperrors.NewValidation("文件摘要读取失败，请检查文件是否变化")
	}
	return map[string]any{"originalName": info.Name(), "byteSize": info.Size(), "sha256": fmt.Sprintf("%x", hash.Sum(nil))}, nil
}

func (r *contextRuntime) registerContextBatch(ctx context.Context, batch *contextBatchUploadSession, space string, files []string, states []contextBatchUploadRecovery, rows []contextFileBatchResult) (string, error) {
	var manifest []any
	var indices []int
	for i, path := range files {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		entry, info, err := contextManifestFile(path, batch.capabilities)
		if err != nil {
			rows[i].err = err
			continue
		}
		states[i].fileInfo = info
		indices = append(indices, i)
		manifest = append(manifest, entry)
	}
	if len(manifest) == 0 {
		return "", nil
	}
	key, err := r.requestKey()
	if err != nil {
		return "", err
	}
	reg, err := batch.session.call(ctx, "context_file_batch_register", map[string]any{"contextSetId": space, "submissionKey": key, "files": manifest})
	if err != nil {
		return "", err
	}
	taskID, keys, err := contextTaskUploadKeys(reg, len(indices))
	if err != nil {
		return "", err
	}
	for index, i := range indices {
		states[i].initKey = keys[index]
	}
	return taskID, nil
}
