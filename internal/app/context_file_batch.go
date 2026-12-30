// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License").

package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd/contract"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/transport"
	"github.com/spf13/cobra"
)

const (
	contextFileBatchLimit    = 5
	contextFileStatusWorkers = 2

	contextFileBatchUnconfirmed   = "context_file_batch_unconfirmed"
	contextFileBatchLocalReadHint = "请检查文件是否存在且可读，修正路径后只重试此文件"

	// The gateway can return this error without an authoritative tool outcome.
	contextFileBatchGatewayUnknownCode = "CHAT-B100-02-01-001"
)

type contextBatchUploadSession struct {
	session      contextSession
	capabilities map[string]any
	transfer     func(context.Context, contextUploadInput, map[string]any) error
}

type contextBatchUploadRecovery struct {
	initKey     string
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
	const usage = "上传文件列表或目录内的可见普通文件到同一个已有空间。Dataset 先登记文件清单（最多 1000 个），按 taskId 查询学习状态。仅凭空间用 ec task list 找回。CLI 自动分组，每组最多 5 个，默认同时上传 5 个，可用 --concurrency 调低。遇到限流或权限核验暂不可用时，CLI 对原请求有限退避。进度写到 stderr，最终回执逐项给出接入状态。用 ec task status-batch 核对接入。Dataset 文件已接入且返回文件 ID 时，按回执给出的只读命令跟进学习。"
	decl := contextFileBatchContract("file_upload_batch", "ec put-batch", usage,
		"dws ec put-batch --context-set <空间ID> --files ./一.md --files ./二.md",
		contextScopeParam(),
		contract.ParamDecl{Name: "directory", Property: "directory", InterfaceType: "string", Description: "上传目录下一级可见普通文件（排除隐藏文件及服务端 folderExclusions 规则）"},
		contract.ParamDecl{Name: "files", Property: "files", InterfaceType: "array", Description: "同一空间的本地文件路径，可重复指定"},
		contract.ParamDecl{Name: "concurrency", Property: "concurrency", InterfaceType: "integer", Description: "同时上传的文件数，1 至 5，默认 5"})
	return newContextLeaf(corecmd.Spec{
		Use: "put-batch", Short: "分批上传本地文件到同一知识空间", Long: usage + "\n\n" + contextUploadTimeoutGuidance,
		Example: "  " + decl.Selection.Examples[0], OutputRollout: output.RolloutUnifiedActive,
		Flags: []corecmd.FlagSpec{
			contextRequiredFlag("context-set", "contextSetId", "目标知识空间 ID（必填）"),
			{Name: "files", Bind: "files", Kind: corecmd.KindStringSlice, Usage: "本地文件路径，可重复"},
			{Name: "directory", Bind: "directory", Usage: "上传目录下一级可见普通文件（排除隐藏文件及服务端 folderExclusions 规则）"},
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
			directory, _ := args["directory"].(string)
			directoryLeaf := ""
			if directory != "" {
				var err error
				directory, directoryLeaf, err = contextResolveUploadDirectory(directory)
				if err != nil {
					return nil, err
				}
				files, err = contextUploadDirectoryFiles(directory)
				if err != nil {
					return nil, err
				}
			}
			if err := validateContextFileBatch(files, "files", filepath.Clean); err != nil {
				return nil, err
			}
			if directory == "" && contextIsDatasetID(space) && len(files) > 1000 {
				return nil, apperrors.NewValidation("Dataset 单个批次最多登记 1000 份文件")
			}
			if r.dryRun() {
				preview := map[string]any{"executed": false, "contextSetId": space, "files": files, "concurrency": concurrency}
				if directory != "" {
					pending := []string{"folderExclusions"}
					if contextIsDatasetID(space) {
						pending = append(pending, "datasetBatchLimit1000")
					}
					preview["pendingCapabilityChecks"] = pending
				}
				return output.Success(preview, output.WithDryRun()), nil
			}
			return r.uploadContextFileBatchInput(c.Command().Context(), space, files, directory, directoryLeaf, concurrency, c.Command().ErrOrStderr())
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
			return contextFileBatchOutput(ids, rows, false, "", "", "")
		},
	})
}

func contextFileBatchContract(name, path, usage, example string, params ...contract.ParamDecl) corecmd.ContractDecl {
	decl := contextFileContract(name, path, usage, params)
	decl.Identity.Name = name
	decl.Identity.CanonicalPath = "ec." + name
	decl.Selection.Examples = []string{example}
	properties := map[string]any{
		"items": map[string]any{"type": "array", "description": "逐项回执，有 operationId 时可独立查询", "items": map[string]any{"type": "object"}},
	}
	if name == "file_upload_batch" {
		properties["taskId"] = contextLearningField("string", "Dataset 批次 ID，传给 ec task status --operation-id")
		properties["next_command"] = map[string]any{"type": "string", "description": "直接查询本批已接入 Dataset 文件的学习状态"}
		properties["learning_hint"] = map[string]any{"type": "string", "description": "接入与学习状态的区别和当前命令覆盖范围"}
	}
	decl.Result = contextResultSpec([]contract.ResultOutcome{
		contract.ResultOutcomeSuccess, contract.ResultOutcomePending, contract.ResultOutcomePartialFailure, contract.ResultOutcomeFailure,
	}, properties)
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

func contextResolveUploadDirectory(rawDir string) (string, string, error) {
	if strings.TrimSpace(rawDir) == "" {
		return "", "", apperrors.NewValidation("无法读取指定上传目录")
	}
	// Resolve against the OS first without lexical filepath.Clean so invalid
	// intermediate segments (e.g. missing/../real) or symlink/.. cannot silently
	// retarget to a different directory.
	rawInfo, err := os.Stat(rawDir)
	if err != nil {
		return "", "", apperrors.NewValidation("无法读取指定上传目录")
	}
	if !rawInfo.IsDir() {
		return "", "", apperrors.NewValidation("指定上传目录不是有效目录")
	}
	resolved, err := filepath.EvalSymlinks(rawDir)
	if err != nil {
		return "", "", apperrors.NewValidation("无法解析指定上传目录路径")
	}
	realDir, err := filepath.Abs(resolved)
	if err != nil {
		return "", "", apperrors.NewValidation("无法解析指定上传目录路径")
	}
	realInfo, err := os.Stat(realDir)
	if err != nil || !realInfo.IsDir() || !os.SameFile(rawInfo, realInfo) {
		return "", "", apperrors.NewValidation("无法确认指定上传目录目标")
	}
	return realDir, contextUploadRequestedDirLeaf(rawDir), nil
}

func contextUploadRequestedDirLeaf(rawDir string) string {
	// Strip only trailing separators and trailing "." segments without lexically resolving "..".
	cleaned := rawDir
	for {
		trimmed := strings.TrimRightFunc(cleaned, func(r rune) bool {
			return r == filepath.Separator || r == '/'
		})
		if trimmed == "" || trimmed == "." || trimmed == filepath.VolumeName(trimmed) {
			return ""
		}
		if strings.HasSuffix(trimmed, "/.") || (filepath.Separator != '/' && strings.HasSuffix(trimmed, string(filepath.Separator)+".")) {
			cleaned = trimmed[:len(trimmed)-2]
			continue
		}
		base := filepath.Base(trimmed)
		if base == "." || base == ".." || base == string(filepath.Separator) || base == "/" {
			return ""
		}
		return base
	}
}

func contextUploadDirectoryFiles(directory string) ([]string, error) {
	entries, err := os.ReadDir(directory)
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

func contextFolderExclusionSet(capabilities map[string]any, field string) map[string]bool {
	raw, ok := capabilities["folderExclusions"].(map[string]any)
	if !ok {
		return nil
	}
	items, ok := raw[field].([]any)
	if !ok {
		return nil
	}
	excluded := make(map[string]bool, len(items))
	for _, item := range items {
		name, ok := item.(string)
		if !ok {
			continue
		}
		normalized := strings.ToLower(strings.TrimSpace(name))
		if normalized != "" {
			excluded[normalized] = true
		}
	}
	return excluded
}

func contextDirectoryExcluded(realDir, rawLeaf string, dirExcluded map[string]bool) bool {
	if len(dirExcluded) == 0 {
		return false
	}
	if dirName := strings.ToLower(filepath.Base(realDir)); dirExcluded[dirName] {
		return true
	}
	if rawLeaf != "" && dirExcluded[strings.ToLower(rawLeaf)] {
		return true
	}
	return false
}

func contextFilterDirectoryFiles(realDir, rawLeaf string, files []string, capabilities map[string]any) []string {
	dirExcluded := contextFolderExclusionSet(capabilities, "directoryNames")
	if contextDirectoryExcluded(realDir, rawLeaf, dirExcluded) {
		return nil
	}
	fileExcluded := contextFolderExclusionSet(capabilities, "fileNames")
	filtered := make([]string, 0, len(files))
	for _, path := range files {
		base := filepath.Base(path)
		if strings.HasPrefix(base, ".") || fileExcluded[strings.ToLower(base)] {
			continue
		}
		filtered = append(filtered, path)
	}
	return filtered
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
	return r.uploadContextFileBatchInput(ctx, space, files, "", "", concurrency, progress)
}

func (r *contextRuntime) uploadContextFileBatchInput(ctx context.Context, space string, files []string, directory, directoryLeaf string, concurrency int, progress io.Writer) (output.CommandResult, error) {
	session, err := r.session(ctx, contextSourceMCPID, []string{space})
	if err != nil {
		return nil, err
	}
	caps, err := callContextFileBatch(ctx, session, "context_file_capabilities", map[string]any{"contextSetId": space})
	if err != nil {
		return nil, err
	}
	if directory != "" {
		files = contextFilterDirectoryFiles(directory, directoryLeaf, files, caps)
		if len(files) == 0 {
			return nil, apperrors.NewValidation("目录内没有可上传的普通文件")
		}
		if contextIsDatasetID(space) && len(files) > 1000 {
			return nil, apperrors.NewValidation("Dataset 单个批次最多登记 1000 份文件")
		}
	}

	transfer := r.transfer
	if transfer == nil {
		transport := http.DefaultTransport.(*http.Transport).Clone()
		transport.MaxIdleConnsPerHost = concurrency
		defer transport.CloseIdleConnections()
		client := newContextUploadClient(transport)
		transfer = func(ctx context.Context, input contextUploadInput, meta map[string]any) error {
			return contextTransferUpload(ctx, input, meta, client.Do)
		}
	}
	batch := &contextBatchUploadSession{session: session, capabilities: caps, transfer: transfer}
	rows := make([]contextFileBatchResult, len(files))
	recovery := make([]contextBatchUploadRecovery, len(files))
	var taskID string
	if contextIsDatasetID(space) {
		taskID, err = r.registerContextBatch(ctx, batch, space, files, recovery, rows)
		if err != nil {
			return nil, err
		}
		if taskID != "" {
			fmt.Fprintf(progress, "已登记批次，学习状态请运行 dws ec task status --operation-id %s --format json\n", taskID)
		}
	}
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
					state.report("待核对，请先运行 dws ec task status --operation-id " + state.operationID + "，核实后再决定是否补传")
					continue
				}
				value := reconcileContextFileBatchUpload(ctx, session, state, observed)
				if value != nil && stringMapValue(value, "phase") == "FAILED" {
					if state.initKey == "" && stringMapValue(value, "errorCode") == "FILE_UPLOAD_EXPIRED" {
						state.report("原任务已过期，重新申请上传凭据")
						rows[i] = upload(i, &contextBatchUploadRecovery{fileInfo: state.fileInfo, progress: state.progress})
					} else {
						_, err := contextFileOperationResult(value)
						rows[i] = contextFileBatchResult{err: err}
					}
				} else if value != nil {
					rows[i] = contextFileBatchResult{value: value}
				}
				state.report(contextFileBatchProgress(files[i], rows[i]))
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
			if rows[i].err == nil {
				rows[i] = upload(i, state)
			}
			if rows[i].err != nil && canReconcileContextFileUpload(rows[i].err, *state) {
				jobs <- i
			} else {
				state.report(contextFileBatchProgress(files[i], rows[i]))
			}
		})
	}
	close(jobs)
	reconcile.Wait()
	next, hint := contextFileBatchLearningCommand(space, rows)
	if next != "" {
		fmt.Fprintf(progress, "%s\n%s\n", hint, next)
	}
	return contextFileBatchOutput(files, rows, true, taskID, next, hint)
}

func contextFileBatchLearningCommand(space string, rows []contextFileBatchResult) (string, string) {
	if !contextIsDatasetID(space) {
		return "", ""
	}
	ids := make([]string, 0, len(rows))
	seen := make(map[string]bool, len(rows))
	accepted := 0
	for _, row := range rows {
		id := stringMapValue(row.value, "fileId")
		if row.err == nil && stringMapValue(row.value, "phase") == "SUCCEEDED" && contextIsDatasetID(id) {
			accepted++
			key := strings.ToLower(id)
			if !seen[key] {
				seen[key] = true
				ids = append(ids, id)
			}
		}
	}
	if len(ids) == 0 {
		return "", ""
	}
	next := "dws ec item status-batch --context-set " + space + " --item-ids " + strings.Join(ids, " --item-ids ") + " --format json"
	hint := fmt.Sprintf("接入成功后由后台学习。此命令覆盖本批 %d/%d 份已接入且有文件 ID 的文件。", accepted, len(rows))
	return next, hint
}

func contextFileLocalReadError(err error) bool {
	var typed *apperrors.Error
	var pathErr *os.PathError
	return errors.As(err, &typed) && typed.Category == apperrors.CategoryValidation && errors.As(typed.Cause, &pathErr)
}

func contextFileBatchLocalReadMessage(path, message string) string {
	return fmt.Sprintf("%s %q。%s", message, path, contextFileBatchLocalReadHint)
}

func contextFileBatchProgress(path string, row contextFileBatchResult) string {
	if row.err != nil {
		if contextFileLocalReadError(row.err) {
			return contextFileBatchLocalReadMessage(path, row.err.Error())
		}
		var typed *apperrors.Error
		if errors.As(row.err, &typed) {
			if typed.FailureStage == "file_upload_init" {
				return "未取得可用上传凭据，文件尚未直传"
			}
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
		typed.ServerDiag.ServerErrorCode == contextFileBatchGatewayUnknownCode ||
		typed.ServerDiag.ServerErrorCode == "NOT_FOUND_OR_FORBIDDEN" ||
		typed.ServerDiag.ServerErrorCode == "DEPENDENCY_UNAVAILABLE" ||
		typed.Reason == "context_file_response_invalid"
}

// A batch retries the same tool arguments, including the original write key.
// An ambiguous completion goes through operation status before any replay.
func callContextFileBatch(ctx context.Context, session contextSession, tool string, args map[string]any) (map[string]any, error) {
	return callContextFileBatchWithRetry(ctx, session, tool, args, tool != "context_file_upload_complete")
}

func callContextFileBatchWithRetry(ctx context.Context, session contextSession, tool string, args map[string]any, retryUnknown bool) (map[string]any, error) {
	const maxRetries = 2
	for attempt := 0; ; attempt++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		result, err := session.call(ctx, tool, args)
		if err == nil || attempt == maxRetries {
			return result, err
		}
		delay, retry := contextFileBatchRetryDelay(err, attempt, retryUnknown)
		if !retry {
			return result, err
		}
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return result, err
		case <-timer.C:
		}
	}
}

func contextFileBatchRetryDelay(err error, attempt int, retryUnknown bool) (time.Duration, bool) {
	const maxDelay = 30 * time.Second
	var typed *apperrors.Error
	if !errors.As(err, &typed) {
		return 0, false
	}
	gatewayUnknown := typed.ServerDiag.ServerErrorCode == contextFileBatchGatewayUnknownCode
	unknown := gatewayUnknown || typed.Reason == "published_mcp_execution_unknown"
	if unknown && !retryUnknown {
		return 0, false
	}
	var callErr *transport.CallError
	httpLimited := errors.As(err, &callErr) && callErr.HTTPStatus == http.StatusTooManyRequests
	limited := httpLimited || strings.EqualFold(strings.TrimSpace(typed.ServerDiag.ServerErrorCode), "RATE_LIMIT_ERROR")
	if !limited && typed.ServerDiag.ServerErrorCode != "PRODUCT_PERMISSION_UNAVAILABLE" && !unknown {
		return 0, false
	}
	delay := time.Second << attempt
	if limited {
		delay *= 10
	} else if gatewayUnknown {
		delay *= 3
	}
	if typed.RetryAfterSeconds != nil {
		if *typed.RetryAfterSeconds > int64(maxDelay/time.Second) {
			return 0, false
		}
		delay = max(delay, time.Duration(*typed.RetryAfterSeconds)*time.Second)
	}
	if callErr != nil && callErr.RetryAfter != "" {
		retryAfter := strings.TrimSpace(callErr.RetryAfter)
		if seconds, err := strconv.ParseInt(retryAfter, 10, 64); err == nil && seconds >= 0 {
			if seconds > int64(maxDelay/time.Second) {
				return 0, false
			}
			delay = max(delay, time.Duration(seconds)*time.Second)
		} else if when, err := http.ParseTime(retryAfter); err == nil {
			delay = max(delay, time.Until(when))
		}
	}
	if typed.NextRetryAt != nil {
		delay = max(delay, time.Until(*typed.NextRetryAt))
	}
	if delay > maxDelay {
		return 0, false
	}
	return delay + rand.N(min(500*time.Millisecond, maxDelay-delay)+1), true
}

func contextFileBatchOperation(ctx context.Context, session contextSession, id string) (map[string]any, error) {
	result, err := callContextFileBatch(ctx, session, "context_file_operation_get", map[string]any{"operationId": id})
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

// Only confirm an object already sent by this invocation.
func reconcileContextFileBatchUpload(ctx context.Context, session contextSession, recovery contextBatchUploadRecovery, observed map[string]any) map[string]any {
	switch stringMapValue(observed, "phase") {
	case "SUCCEEDED", "RUNNING", "CLEANUP_PENDING", "FAILED":
		return observed
	case "PENDING":
		if recovery.complete == nil || recovery.initKey != "" {
			return nil
		}
		result, err := callContextFileBatch(ctx, session, "context_file_upload_complete", recovery.complete)
		if isContextFileConfirmUncertain(err) {
			result, err = contextFileBatchOperation(ctx, session, recovery.operationID)
		}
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

func contextFileBatchOutput(targets []string, rows []contextFileBatchResult, uploading bool, taskID, learningNext, learningHint string) (output.CommandResult, error) {
	accepted := make([]any, 0, len(rows))
	failed := make([]output.PartialFailedEntry, 0)
	unknown := make([]output.PartialUnknownEntry, 0)
	localReadFailures := 0
	var pending *output.OperationInfo
	for i, row := range rows {
		target := targets[i]
		if row.err != nil {
			info := errorInfoFromExecutionError(row.err)
			if uploading && contextFileLocalReadError(row.err) {
				localReadFailures++
				info.Hint = contextFileBatchLocalReadHint
			}
			if uploading && info.Stage == "file_upload_init" {
				// Allocating a ticket cannot transfer the file or submit ingestion.
				info.Message = "未取得可用上传凭据，文件尚未直传。 " + info.Message
				failed = append(failed, output.PartialFailedEntry{ID: target, Error: info})
				continue
			}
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
			if taskID != "" {
				entry["taskId"] = taskID
			}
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
			message := "本批没有可确认成功的回执"
			details := map[string]any{"failed": failed, "unknown": unknown}
			if taskID != "" {
				details["taskId"] = taskID
			}
			opts := []apperrors.Option{
				apperrors.WithReason(contextFileBatchUnconfirmed),
				apperrors.WithDetails(details),
			}
			if localReadFailures == len(rows) {
				message = contextFileBatchLocalReadMessage(failed[0].ID, failed[0].Error.Message)
				opts = append(opts, apperrors.WithCause(rows[0].err))
			}
			return nil, apperrors.NewAPI(message, opts...)
		}
		partial, err := output.NewPartialData(len(rows), accepted, failed, unknown)
		if err != nil {
			return nil, err
		}
		if learningNext != "" {
			return output.Partial(partial, output.WithMeta(&output.Meta{
				Operation: &output.OperationInfo{NextCommand: learningNext},
			})), nil
		}
		return output.Partial(partial), nil
	}
	data := map[string]any{"items": accepted}
	if taskID != "" {
		data["taskId"] = taskID
	}
	if learningNext != "" {
		data["next_command"] = learningNext
		data["learning_hint"] = learningHint
	}
	if pending != nil {
		return output.Pending(data, pending), nil
	}
	return output.Success(data), nil
}
