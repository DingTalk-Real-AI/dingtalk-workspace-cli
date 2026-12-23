// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License").

package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd/contract"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/execctx"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/netpolicy"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
	"github.com/spf13/cobra"
)

const (
	contextFileBatchLimit    = 5
	contextFileStatusWorkers = 2
)

type contextBatchUploadSession struct {
	session      contextSession
	capabilities map[string]any
	transfer     func(context.Context, contextUploadInput, map[string]any) error
}

type contextBatchUploadRecovery struct {
	operationID string
	complete    map[string]any
	expiresAt   int64
	fileInfo    os.FileInfo
	progress    func(string)
}

type contextFileBatchResult struct {
	value map[string]any
	err   error
}

func newContextFileUploadBatchCommand(r *contextRuntime) *cobra.Command {
	const usage = "上传文件列表或目录内的可见普通文件到同一个已有空间。CLI 自动分组，每组最多 5 个，默认同时上传 5 个，可用 --concurrency 调低。进度写到 stderr，最终回执逐项给出接入状态。用 ec task status-batch 核对接入，用 ec item status 查询学习和发布。"
	decl := contextFileBatchContract("file_upload_batch", "ec put-batch", usage,
		"dws ec put-batch --context-set <空间ID> --files ./一.md --files ./二.md",
		contextScopeParam(),
		contract.ParamDecl{Name: "directory", Property: "directory", InterfaceType: "string", Description: "上传目录下一级可见普通文件"},
		contract.ParamDecl{Name: "files", Property: "files", InterfaceType: "array", Description: "同一空间的本地文件路径，可重复指定"},
		contract.ParamDecl{Name: "concurrency", Property: "concurrency", InterfaceType: "integer", Description: "同时上传的文件数，1 至 5，默认 5"})
	return newContextLeaf(corecmd.Spec{
		Use: "put-batch", Short: "分批上传本地文件到同一知识空间", Long: usage,
		Example: "  " + decl.Selection.Examples[0], OutputRollout: output.RolloutUnifiedActive,
		Flags: []corecmd.FlagSpec{
			contextRequiredFlag("context-set", "contextSetId", "目标知识空间 ID（必填）"),
			{Name: "files", Bind: "files", Kind: corecmd.KindStringSlice, Usage: "本地文件路径，可重复"},
			{Name: "directory", Bind: "directory", Usage: "上传目录下一级可见普通文件"},
			{Name: "concurrency", Bind: "concurrency", Kind: corecmd.KindInt, Default: "5", Usage: "同时上传的文件数，1 至 5，默认 5"},
		},
		Constraints: []corecmd.Constraint{{Kind: corecmd.ExactlyOne, Flags: []string{"files", "directory"}}},
		Safety:      contract.SafetySpec{Effect: "write", Risk: "medium", Confirmation: "user_required", Idempotency: "unknown"},
		Contract:    decl,
		ResultInvoke: func(c *corecmd.Ctx, args map[string]any) (output.CommandResult, error) {
			space, _ := args["contextSetId"].(string)
			files, _ := args["files"].([]string)
			concurrency, _ := args["concurrency"].(int)
			if concurrency < 1 || concurrency > contextFileBatchLimit {
				return nil, apperrors.NewValidation("--concurrency 必须在 1 至 5 之间")
			}
			if err := contextSourceSetID(space); err != nil {
				return nil, err
			}
			if directory, _ := args["directory"].(string); directory != "" {
				var err error
				files, err = contextUploadDirectoryFilesForContext(c.Command().Context(), directory)
				if err != nil {
					return nil, err
				}
			}
			if err := validateContextFileBatch(files, "files", filepath.Clean); err != nil {
				return nil, err
			}
			if r.dryRun() {
				return output.Success(map[string]any{"executed": false, "contextSetId": space, "files": files, "concurrency": concurrency}, output.WithDryRun()), nil
			}
			return r.uploadContextFileBatch(c.Command().Context(), space, files, concurrency, c.Command().ErrOrStderr())
		},
	})
}

func newContextFileOperationBatchCommand(r *contextRuntime) *cobra.Command {
	const usage = "并行查询多个文件接入任务。operationId 使用上传回执中的原值。返回逐项接入状态，学习和发布进度另用 ec item status 查询。"
	decl := contextFileBatchContract("file_operation_batch", "ec task status-batch", usage,
		"dws ec task status-batch --operation-ids <任务1> --operation-ids <任务2>",
		contract.ParamDecl{Name: "operation-ids", Property: "operationIds", InterfaceType: "array", Required: contextBoolPtr(true), Description: "上传回执中的接入任务 ID，可重复指定"})
	return newContextLeaf(corecmd.Spec{
		Use: "status-batch", Short: "并行查询文件接入任务状态", Long: usage,
		Example: "  " + decl.Selection.Examples[0], OutputRollout: output.RolloutUnifiedActive,
		Flags:  []corecmd.FlagSpec{{Name: "operation-ids", Kind: corecmd.KindStringSlice, Bind: "operationIds", Required: true, MarkRequired: true, Usage: "接入任务 ID，可重复"}},
		Safety: contextReadSafety(), Contract: decl,
		ResultInvoke: func(c *corecmd.Ctx, args map[string]any) (output.CommandResult, error) {
			ids, _ := args["operationIds"].([]string)
			if err := validateContextFileBatch(ids, "operation-ids", strings.TrimSpace); err != nil {
				return nil, err
			}
			for _, id := range ids {
				if !contextRecoverySafeID(id) {
					return nil, apperrors.NewValidation("operation-ids 包含无效的任务 ID")
				}
			}
			if r.dryRun() {
				return output.Success(map[string]any{"executed": false, "operationIds": ids}, output.WithDryRun()), nil
			}
			ctx := c.Command().Context()
			session, err := r.session(ctx, contextSourceMCPID, nil)
			if err != nil {
				return nil, err
			}
			rows := make([]contextFileBatchResult, len(ids))
			runContextFileBatch(len(ids), contextFileStatusWorkers, func(i int) {
				rows[i].value, rows[i].err = contextFileBatchOperation(ctx, session, ids[i])
			})
			return contextFileBatchOutput(ids, rows, false)
		},
	})
}

func contextFileBatchContract(name, path, usage, example string, params ...contract.ParamDecl) corecmd.ContractDecl {
	decl := contextFileContract(name, path, usage, params)
	decl.Identity.Name = name
	decl.Identity.CanonicalPath = "ec." + name
	decl.Selection.Examples = []string{example}
	decl.Result = contextResultSpec([]contract.ResultOutcome{
		contract.ResultOutcomeSuccess, contract.ResultOutcomePending, contract.ResultOutcomePartialFailure, contract.ResultOutcomeFailure,
	}, map[string]any{
		"items": map[string]any{"type": "array", "description": "逐项回执，有 operationId 时可独立查询", "items": map[string]any{"type": "object"}},
	})
	return decl
}

func validateContextFileBatch(values []string, name string, normalize func(string) string) error {
	if len(values) == 0 {
		return apperrors.NewValidation("--" + name + " 至少提供一项")
	}
	seen := make(map[string]bool, len(values))
	for _, value := range values {
		if strings.TrimSpace(value) == "" || seen[normalize(value)] {
			return apperrors.NewValidation("--" + name + " 包含空项或重复项")
		}
		seen[normalize(value)] = true
	}
	return nil
}

func contextUploadDirectoryFiles(directory string) ([]string, error) {
	return contextUploadDirectoryFilesForContext(context.Background(), directory)
}
func contextUploadDirectoryFilesForContext(ctx context.Context, directory string) ([]string, error) {
	var entries []os.DirEntry
	var err error
	if execctx.IsServerMode(ctx) {
		entries, err = execctx.ReadDir(ctx, directory)
	} else {
		entries, err = os.ReadDir(directory)
	}
	if err != nil {
		return nil, apperrors.NewValidation("无法读取指定上传目录")
	}
	var files []string
	for _, entry := range entries {
		if !strings.HasPrefix(entry.Name(), ".") && entry.Type().IsRegular() {
			files = append(files, filepath.Join(directory, entry.Name()))
		}
	}
	if len(files) == 0 {
		return nil, apperrors.NewValidation("目录内没有可上传的普通文件")
	}
	return files, nil
}

func (recovery *contextBatchUploadRecovery) report(stage string) {
	if recovery != nil && recovery.progress != nil {
		recovery.progress(stage)
	}
}

func runContextFileBatch(count, concurrency int, execute func(int)) {
	var workers sync.WaitGroup
	workerCount := min(concurrency, count)
	for worker := range workerCount {
		workers.Go(func() {
			for i := worker; i < count; i += workerCount {
				execute(i)
			}
		})
	}
	workers.Wait()
}

func (r *contextRuntime) uploadContextFileBatch(ctx context.Context, space string, files []string, concurrency int, progress io.Writer) (output.CommandResult, error) {
	session, err := r.session(ctx, contextSourceMCPID, []string{space})
	if err != nil {
		return nil, err
	}
	caps, err := session.call(ctx, "context_file_capabilities", map[string]any{"contextSetId": space})
	if err != nil {
		return nil, err
	}

	transfer := r.transfer
	if transfer == nil {
		transport := http.DefaultTransport.(*http.Transport).Clone()
		transport.MaxIdleConnsPerHost = concurrency
		defer transport.CloseIdleConnections()
		client := &http.Client{Transport: transport, Timeout: 5 * time.Minute, CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		}}
		transfer = func(ctx context.Context, input contextUploadInput, meta map[string]any) error {
			return contextTransferUpload(ctx, input, meta, func(req *http.Request) (*http.Response, error) { return netpolicy.Do(client, req) })
		}
	}
	batch := &contextBatchUploadSession{session: session, capabilities: caps, transfer: transfer}
	rows := make([]contextFileBatchResult, len(files))
	recovery := make([]contextBatchUploadRecovery, len(files))
	jobs := make(chan int, contextFileBatchLimit)
	slots := make(chan struct{}, concurrency)
	var progressMu sync.Mutex
	upload := func(i int, state *contextBatchUploadRecovery) contextFileBatchResult {
		select {
		case slots <- struct{}{}:
			defer func() { <-slots }()
		case <-ctx.Done():
			return contextFileBatchResult{err: ctx.Err()}
		}
		args := map[string]any{"contextSetId": space, "file": files[i]}
		result, err := r.uploadContextFileWithSession(ctx, args, batch, state)
		if err != nil {
			return contextFileBatchResult{err: err}
		}
		return contextFileBatchResult{value: result.Data().(map[string]any)["result"].(map[string]any)}
	}

	var reconcile sync.WaitGroup
	for range contextFileStatusWorkers {
		reconcile.Go(func() {
			for i := range jobs {
				state := recovery[i]
				state.report("核对原接入任务")
				observed, err := contextFileBatchOperation(ctx, session, state.operationID)
				if err != nil {
					state.report("待核对")
					continue
				}
				value := reconcileContextFileBatchUpload(ctx, session, state, observed)
				if value != nil && stringMapValue(value, "phase") == "FAILED" {
					if stringMapValue(value, "errorCode") == "FILE_UPLOAD_EXPIRED" {
						state.report("原任务已过期，重新申请上传凭据")
						rows[i] = upload(i, &contextBatchUploadRecovery{fileInfo: state.fileInfo, progress: state.progress})
					} else {
						_, err := contextFileOperationResult(value)
						rows[i] = contextFileBatchResult{err: err}
					}
				} else if value != nil {
					rows[i] = contextFileBatchResult{value: value}
				}
				state.report(contextFileBatchProgress(rows[i]))
			}
		})
	}
	for start := 0; start < len(files); start += contextFileBatchLimit {
		group := files[start:min(start+contextFileBatchLimit, len(files))]
		runContextFileBatch(len(group), concurrency, func(offset int) {
			i := start + offset
			state := &recovery[i]
			state.progress = func(stage string) {
				progressMu.Lock()
				defer progressMu.Unlock()
				fmt.Fprintf(progress, "[%d/%d] %q %s\n", i+1, len(files), filepath.Base(files[i]), stage)
			}
			rows[i] = upload(i, state)
			if rows[i].err != nil && canReconcileContextFileUpload(rows[i].err, *state) {
				jobs <- i
			} else {
				state.report(contextFileBatchProgress(rows[i]))
			}
		})
	}
	close(jobs)
	reconcile.Wait()
	return contextFileBatchOutput(files, rows, true)
}

func contextFileBatchProgress(row contextFileBatchResult) string {
	if row.err != nil {
		var typed *apperrors.Error
		if errors.As(row.err, &typed) {
			if id := stringMapValue(typed.Details, "operationId"); contextRecoverySafeID(id) {
				return "接入未确认，查看本项回执 operationId=" + id
			}
		}
		return "接入未确认，查看本项回执"
	}
	message := "接入状态 " + stringMapValue(row.value, "phase") + " operationId=" + stringMapValue(row.value, "operationId")
	if id := stringMapValue(row.value, "fileId"); contextRecoverySafeID(id) {
		message += " fileId=" + id
	}
	return message
}

func canReconcileContextFileUpload(err error, state contextBatchUploadRecovery) bool {
	if state.operationID == "" {
		return false
	}
	var typed *apperrors.Error
	if errors.As(err, &typed) && typed.ServerDiag.ServerErrorCode == "FILE_UPLOAD_EXPIRED" {
		return true
	}
	return state.complete != nil && isContextFileConfirmUncertain(err) ||
		state.expiresAt > 0 && time.Now().UnixMilli() >= state.expiresAt
}

func isContextFileConfirmUncertain(err error) bool {
	var typed *apperrors.Error
	if !errors.As(err, &typed) {
		return false
	}
	return typed.Reason == "published_mcp_execution_unknown" ||
		typed.ServerDiag.ServerErrorCode == "NOT_FOUND_OR_FORBIDDEN" ||
		typed.ServerDiag.ServerErrorCode == "DEPENDENCY_UNAVAILABLE" ||
		typed.Reason == "context_file_response_invalid"
}

func contextFileBatchOperation(ctx context.Context, session contextSession, id string) (map[string]any, error) {
	result, err := session.call(ctx, "context_file_operation_get", map[string]any{"operationId": id})
	if err != nil {
		return nil, err
	}
	if stringMapValue(result, "operationId") == id {
		switch stringMapValue(result, "phase") {
		case "SUCCEEDED", "FAILED", "PENDING", "RUNNING", "CLEANUP_PENDING":
			return result, nil
		}
	}
	return nil, contextFileResponseError()
}

// Only confirm an object already sent by this invocation. A lost init/PUT
// response does not license allocating another document or copying a ticket.
func reconcileContextFileBatchUpload(ctx context.Context, session contextSession, recovery contextBatchUploadRecovery, observed map[string]any) map[string]any {
	switch stringMapValue(observed, "phase") {
	case "SUCCEEDED", "RUNNING", "CLEANUP_PENDING", "FAILED":
		return observed
	case "PENDING":
		if recovery.complete == nil {
			return nil
		}
		result, err := session.call(ctx, "context_file_upload_complete", recovery.complete)
		if err != nil || stringMapValue(result, "operationId") != recovery.operationID {
			return nil
		}
		switch stringMapValue(result, "phase") {
		case "SUCCEEDED", "PENDING", "RUNNING", "CLEANUP_PENDING", "FAILED":
			return result
		}
	}
	return nil
}

func contextFileBatchOutput(targets []string, rows []contextFileBatchResult, uploading bool) (output.CommandResult, error) {
	accepted := make([]any, 0, len(rows))
	failed := make([]output.PartialFailedEntry, 0)
	unknown := make([]output.PartialUnknownEntry, 0)
	var pending *output.OperationInfo
	for i, row := range rows {
		target := targets[i]
		if row.err != nil {
			info := errorInfoFromExecutionError(row.err)
			if uploading && (isContextFileConfirmUncertain(row.err) || info.Subtype == "context_file_transfer_unconfirmed") {
				if operation := stringMapValue(info.Details, "operationId"); operation != "" {
					unknown = append(unknown, output.PartialUnknownEntry{ID: operation, Reason: fmt.Sprintf("%s 接入结果未确认。用 ec task status --operation-id %s 查询原任务", target, operation)})
					continue
				}
				if info.Details["write_request_sent"] == true {
					unknown = append(unknown, output.PartialUnknownEntry{ID: target, Reason: "接入写请求结果未确认，且未收到任务 ID。"})
					continue
				}
			}
			failed = append(failed, output.PartialFailedEntry{ID: target, Error: info})
			continue
		}
		id := stringMapValue(row.value, "operationId")
		phase := stringMapValue(row.value, "phase")
		entry := map[string]any{"operationId": id, "phase": phase}
		if uploading {
			entry["file"] = target
		}
		for _, key := range []string{"fileId", "errorCode", "retryable"} {
			if value, exists := row.value[key]; exists {
				entry[key] = value
			}
		}
		accepted = append(accepted, entry)
		if uploading && phase != "SUCCEEDED" && pending == nil {
			pending = &output.OperationInfo{ID: id, State: phase, NextCommand: "dws ec task status --operation-id " + id}
		}
	}
	if len(failed)+len(unknown) != 0 {
		if len(accepted) == 0 {
			return nil, apperrors.NewAPI("本批没有可确认成功的回执",
				apperrors.WithReason("context_file_batch_unconfirmed"),
				apperrors.WithDetails(map[string]any{"failed": failed, "unknown": unknown}))
		}
		partial, err := output.NewPartialData(len(rows), accepted, failed, unknown)
		if err != nil {
			return nil, err
		}
		return output.Partial(partial), nil
	}
	data := map[string]any{"items": accepted}
	if pending != nil {
		return output.Pending(data, pending), nil
	}
	return output.Success(data), nil
}
