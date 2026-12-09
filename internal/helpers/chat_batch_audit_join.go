// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package helpers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/execctx"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/localio"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
)

// 批量入群审批（batch_audit_join_group）双入口共享的解析与输出映射。
// shortcut（chat +chat-batch-audit-join）与 dev leaf
// （chat group batch-audit-join-validation）必须保持同一校验口径与三通道输出。

const (
	batchAuditJoinMinItems = 1
	batchAuditJoinMaxItems = 50
)

const batchAuditJoinItemsDescription = `JSON array（1-50 项）或 @相对文件路径；每项含 applyRecordId（int64 正整数，同批去重）、status（AuditApprove 通过 / AuditRefuse 拒绝）、可选 auditDescription；身份字段二选一且同批统一：applicantUserId+inviterUserId（字符串组织 userId，MCP 换算 UID）或 applicantOpenDingTalkId+inviterOpenDingTalkId（字符串开放 ID）。`

// batchAuditJoinParseError 统一解析层错误为 validation/3：数量、类型、身份
// 路径等校验失败都属于用户输入错误，两个入口共享同一退出码。
func batchAuditJoinParseError(format string, args ...any) error {
	return apperrors.NewValidation(fmt.Sprintf(format, args...),
		apperrors.WithReason("batch_items_invalid"))
}

// ParseBatchAuditJoinItems 解析 --items 字面量 JSON 或 @相对文件（路径必须落在
// 工作目录内），产出 batch_audit_join_group 的 items 参数。解析固定
// json.Decoder + json.Number，applyRecordId 等整数值无损承载（禁 float64）；
// 小数、非正数、超 int64、缺失/双填/混用身份字段、同批身份路径不统一、重复
// applyRecordId 一律报错并引用原始下标 items[i]。预检不发起任何网络调用。
func ParseBatchAuditJoinItems(itemsFlag string) ([]map[string]any, error) {
	return ParseBatchAuditJoinItemsContext(context.Background(), itemsFlag)
}

func ParseBatchAuditJoinItemsContext(ctx context.Context, itemsFlag string) ([]map[string]any, error) {
	raw, err := readBatchAuditJoinItemsInputContext(ctx, itemsFlag)
	if err != nil {
		return nil, err
	}
	decoder := json.NewDecoder(strings.NewReader(raw))
	decoder.UseNumber()
	var rows []json.RawMessage
	if err := decoder.Decode(&rows); err != nil {
		return nil, batchAuditJoinParseError("--items 必须是 JSON array: %v", err)
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return nil, batchAuditJoinParseError("--items 必须是单个 JSON array（末尾存在多余内容）")
	}
	if len(rows) < batchAuditJoinMinItems || len(rows) > batchAuditJoinMaxItems {
		return nil, batchAuditJoinParseError("--items 数量必须在 %d-%d 之间，当前 %d 项", batchAuditJoinMinItems, batchAuditJoinMaxItems, len(rows))
	}
	items := make([]map[string]any, 0, len(rows))
	var userIDPath bool
	recordIDs := make(map[int64]int, len(rows))
	for i, rawRow := range rows {
		item, err := parseBatchAuditJoinItem(i, rawRow)
		if err != nil {
			return nil, err
		}
		_, usesUserID := item["applicantUserId"]
		if i > 0 && usesUserID != userIDPath {
			return nil, batchAuditJoinParseError("items[%d] 与 items[0] 的身份路径不一致；同批必须统一一种身份路径", i)
		}
		userIDPath = usesUserID
		recordID := item["applyRecordId"].(int64)
		if first, exists := recordIDs[recordID]; exists {
			return nil, batchAuditJoinParseError("items[%d].applyRecordId %d 与 items[%d] 重复；同一申请记录同批只允许出现一次", i, recordID, first)
		}
		recordIDs[recordID] = i
		items = append(items, item)
	}
	return items, nil
}

// parseBatchAuditJoinItem 校验单条申请，保留 int64 记录 ID 和字符串身份。
func parseBatchAuditJoinItem(index int, rawRow json.RawMessage) (map[string]any, error) {
	rowDecoder := json.NewDecoder(strings.NewReader(string(rawRow)))
	rowDecoder.UseNumber()
	var row map[string]any
	if err := rowDecoder.Decode(&row); err != nil {
		return nil, batchAuditJoinParseError("items[%d] 必须是 JSON object: %v", index, err)
	}
	for key := range row {
		switch key {
		case "applyRecordId", "status", "auditDescription",
			"applicantUserId", "inviterUserId", "applicantOpenDingTalkId", "inviterOpenDingTalkId":
		default:
			return nil, batchAuditJoinParseError("items[%d].%s 不是 batch_audit_join_group 支持的字段", index, key)
		}
	}
	recordID, err := batchAuditJoinInt64(row, index, "applyRecordId")
	if err != nil {
		return nil, err
	}
	status, err := batchAuditJoinString(row, index, "status")
	if err != nil {
		return nil, err
	}
	if status != "AuditApprove" && status != "AuditRefuse" {
		return nil, batchAuditJoinParseError("items[%d].status %q 不支持；批量审批仅允许 AuditApprove(通过) 或 AuditRefuse(拒绝)", index, status)
	}

	uidPath, _, err := batchAuditJoinIdentityPath(row, index)
	if err != nil {
		return nil, err
	}
	item := map[string]any{
		"applyRecordId": recordID,
		"status":        status,
	}
	fields := [2]string{"applicantOpenDingTalkId", "inviterOpenDingTalkId"}
	if uidPath {
		fields = [2]string{"applicantUserId", "inviterUserId"}
	}
	for _, field := range fields {
		value, err := batchAuditJoinString(row, index, field)
		if err != nil {
			return nil, err
		}
		item[field] = value
	}
	if description, present := row["auditDescription"]; present {
		text, ok := description.(string)
		if !ok {
			return nil, batchAuditJoinParseError("items[%d].auditDescription 必须是字符串", index)
		}
		if strings.TrimSpace(text) != "" {
			item["auditDescription"] = text
		}
	}
	return item, nil
}

// batchAuditJoinIdentityPath 要求单条 item 的身份字段恰好构成一条完整路径：
// applicantUserId+inviterUserId（userId 路径）或 applicantOpenDingTalkId+
// inviterOpenDingTalkId（openDingTalkId 路径），缺失/双填/混用均拒绝。
func batchAuditJoinIdentityPath(row map[string]any, index int) (uidPath, openPath bool, err error) {
	_, applicantUser := row["applicantUserId"]
	_, inviterUser := row["inviterUserId"]
	_, applicantOpenID := row["applicantOpenDingTalkId"]
	_, inviterOpenID := row["inviterOpenDingTalkId"]
	switch {
	case applicantUser && inviterUser && !applicantOpenID && !inviterOpenID:
		return true, false, nil
	case applicantOpenID && inviterOpenID && !applicantUser && !inviterUser:
		return false, true, nil
	case !applicantUser && !inviterUser && !applicantOpenID && !inviterOpenID:
		return false, false, batchAuditJoinParseError("items[%d] 缺少身份字段；每项必须提供 applicantUserId+inviterUserId 或 applicantOpenDingTalkId+inviterOpenDingTalkId", index)
	case applicantUser != inviterUser:
		return false, false, batchAuditJoinParseError("items[%d] 身份字段不完整：%s 必须与 %s 同时提供", index, batchAuditJoinFieldName(applicantUser, "applicantUserId"), batchAuditJoinFieldName(inviterUser, "inviterUserId"))
	case applicantOpenID != inviterOpenID:
		return false, false, batchAuditJoinParseError("items[%d] 身份字段不完整：%s 必须与 %s 同时提供", index, batchAuditJoinFieldName(applicantOpenID, "applicantOpenDingTalkId"), batchAuditJoinFieldName(inviterOpenID, "inviterOpenDingTalkId"))
	default:
		return false, false, batchAuditJoinParseError("items[%d] 身份字段混用；同一条 item 只能使用 userId 路径（applicantUserId+inviterUserId）或 openDingTalkId 路径（applicantOpenDingTalkId+inviterOpenDingTalkId）之一", index)
	}
}

func batchAuditJoinFieldName(present bool, name string) string {
	if present {
		return name
	}
	return "缺失的 " + name
}

// batchAuditJoinInt64 读取必填整数字段：json.Number 无损转 int64；小数、非法
// 数字、越界一律报错（数值类字段禁止 float64 路径）。
func batchAuditJoinInt64(row map[string]any, index int, field string) (int64, error) {
	value, present := row[field]
	if !present || value == nil {
		return 0, batchAuditJoinParseError("items[%d].%s 必须是不超过 64 位有符号整数的正整数", index, field)
	}
	number, ok := value.(json.Number)
	if !ok {
		return 0, batchAuditJoinParseError("items[%d].%s 必须是整数（当前类型 %T）", index, field, value)
	}
	parsed, err := strconv.ParseInt(string(number), 10, 64)
	if err != nil {
		return 0, batchAuditJoinParseError("items[%d].%s %s 必须是不超过 64 位有符号整数的正整数（无损解析失败）", index, field, number)
	}
	if parsed <= 0 {
		return 0, batchAuditJoinParseError("items[%d].%s %d 必须为正整数", index, field, parsed)
	}
	return parsed, nil
}

func batchAuditJoinString(row map[string]any, index int, field string) (string, error) {
	value, present := row[field]
	if !present || value == nil {
		return "", batchAuditJoinParseError("items[%d].%s 必须是非空字符串", index, field)
	}
	text, ok := value.(string)
	if !ok {
		return "", batchAuditJoinParseError("items[%d].%s 必须是字符串（当前类型 %T）", index, field, value)
	}
	text = strings.TrimSpace(text)
	if text == "" {
		return "", batchAuditJoinParseError("items[%d].%s 不能为空", index, field)
	}
	return text, nil
}

// readBatchAuditJoinItemsInput 解析 --items 取值来源：内联 JSON 原样返回；
// @相对文件在读取前做工作目录边界校验（词法 + 符号链接真路径），拒绝绝对
// 路径与逃逸路径。
func readBatchAuditJoinItemsInput(itemsFlag string) (string, error) {
	return readBatchAuditJoinItemsInputContext(context.Background(), itemsFlag)
}

func readBatchAuditJoinItemsInputContext(ctx context.Context, itemsFlag string) (string, error) {
	if execctx.IsServerMode(ctx) {
		raw, err := localio.ReadTextInputContext(ctx, itemsFlag, nil, 8<<20)
		if err != nil {
			return "", batchAuditJoinParseError("--items 文件读取失败: %v", err)
		}
		return raw, nil
	}
	raw := strings.TrimSpace(itemsFlag)
	if raw == "" {
		return "", batchAuditJoinParseError("--items 不能为空\n  hint: 传内联 JSON array，或 --items @items.json 相对文件")
	}
	path, fromFile := strings.CutPrefix(raw, "@")
	if !fromFile {
		return itemsFlag, nil
	}
	path = strings.TrimSpace(path)
	if path == "" {
		return "", batchAuditJoinParseError("--items 文件路径不能为空\n  hint: 使用 --items @items.json（工作目录内相对路径）")
	}
	// VolumeName 同时拒绝 Windows 盘符相对路径（如 C:items.json）。
	if volume := filepath.VolumeName(path); volume != "" || filepath.IsAbs(path) {
		return "", batchAuditJoinParseError("--items 仅支持工作目录内的相对路径，不接受绝对路径 %q", path)
	}
	// Getwd 失败（如当前目录被删除）不单独报错：返回的空/陈旧路径会让
	// EvalSymlinks 在下方失败并落入"文件读取失败"，保持 fail-closed。
	cwd, _ := os.Getwd()
	root := filepath.Clean(cwd)
	target := filepath.Join(root, filepath.FromSlash(path))
	rel, relErr := filepath.Rel(root, target)
	if relErr != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", batchAuditJoinParseError("--items 路径 %q 逃逸出工作目录", path)
	}
	// EvalSymlinks(root) 在 Getwd 成功后不会失败（root 各组件均存在且可解析）；
	// 万一竞态失败，空 realRoot 会让下方 Rel 报错并落入逃逸分支，保持 fail-closed。
	realRoot, _ := filepath.EvalSymlinks(root)
	// EvalSymlinks(target) 同时校验存在性：文件缺失、悬空符号链接或链接环
	// 都在此处报错（Lstat 预检无法区分这些形态，省去可减少一个重复分支）。
	realTarget, err := filepath.EvalSymlinks(target)
	if err != nil {
		return "", batchAuditJoinParseError("--items 文件读取失败: %v\n  hint: 文件必须存在于工作目录内，如 --items @batch-items.json", err)
	}
	realRel, err := filepath.Rel(realRoot, realTarget)
	if err != nil || realRel == ".." || strings.HasPrefix(realRel, ".."+string(filepath.Separator)) {
		return "", batchAuditJoinParseError("--items 路径 %q 逃逸出工作目录", path)
	}
	data, err := os.ReadFile(realTarget)
	if err != nil {
		return "", batchAuditJoinParseError("--items 文件读取失败: %v", err)
	}
	if len(data) == 0 {
		return "", batchAuditJoinParseError("--items 文件 %q 内容为空", path)
	}
	return string(data), nil
}

// CallBatchAuditJoinTool 调用 batch_audit_join_group 并以 json.Number 无损
// 解析响应。请求级失败（预检/权限/传输）返回分类错误（此时整批 0 写）。
func CallBatchAuditJoinTool(ctx context.Context, args map[string]any) (map[string]any, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	text, err := CallMCPToolTextOnServerContext(ctx, "im", "batch_audit_join_group", args)
	if err != nil {
		return nil, batchAuditJoinRequestError(err)
	}
	if strings.TrimSpace(text) == "" {
		return nil, apperrors.NewAPI("batch_audit_join_group 返回空响应；远端效果未知",
			apperrors.WithOperation("im/batch_audit_join_group"),
			apperrors.WithOrigin("mcp"),
			apperrors.WithFailureStage("response_validation"),
			apperrors.WithExecutionStarted(true),
			apperrors.WithRetryable(false),
			apperrors.WithReason("empty_tool_response"))
	}
	decoder := json.NewDecoder(strings.NewReader(text))
	decoder.UseNumber()
	var resp map[string]any
	if err := decoder.Decode(&resp); err != nil {
		return nil, apperrors.NewAPI(fmt.Sprintf("解析 batch_audit_join_group 响应失败；远端效果未知: %v", err),
			apperrors.WithOperation("im/batch_audit_join_group"),
			apperrors.WithOrigin("mcp"),
			apperrors.WithFailureStage("response_validation"),
			apperrors.WithExecutionStarted(true),
			apperrors.WithRetryable(false),
			apperrors.WithReason("malformed_tool_response"))
	}
	return resp, nil
}

// StoreBatchAuditJoinResult 供两个命令入口共享调用、响应校验和统一结果存储。
func StoreBatchAuditJoinResult(ctx context.Context, args map[string]any) error {
	resp, err := CallBatchAuditJoinTool(ctx, args)
	if err != nil {
		return err
	}
	outcome, err := BuildBatchAuditJoinOutcome(resp)
	if err != nil {
		return err
	}
	result, err := outcome.CommandResult()
	if err != nil {
		return err
	}
	return output.StoreResult(ctx, result)
}

// batchAuditJoinRequestError 把运行时对 success=false 信封的 CLIError 投影
// （Message 保留原始 JSON）还原为 batch_request_rejected 分类错误：下游
// 错误码进 ServerDiag，整批 0 写。其他传输/鉴权错误原样透传，保留框架分类。
func batchAuditJoinRequestError(err error) error {
	cliErr, ok := errors.AsType[*CLIError](err)
	if !ok || cliErr.Code != CodeMCPToolError {
		return err
	}
	decoder := json.NewDecoder(strings.NewReader(cliErr.Message))
	decoder.UseNumber()
	var body map[string]any
	if err := decoder.Decode(&body); err != nil {
		return err
	}
	if success, ok := body["success"].(bool); ok && success {
		return err
	}
	return batchAuditJoinRequestFailure(body)
}

// BatchAuditJoinOutcome 是响应解析后的中间形态：三通道明细 + 完整服务端
// 汇总，供统一输出渲染。
type BatchAuditJoinOutcome struct {
	Result    map[string]any
	Succeeded []any
	Failed    []output.PartialFailedEntry
	Unknown   []output.PartialUnknownEntry
}

// BuildBatchAuditJoinOutcome 校验响应形态并按逐项 status/executionState 划分
// 三通道：success/already_handled → succeeded；failed+confirmed_failed/
// not_started → failed；failed+unknown → unknown。results 数量、计数恒等式
// 或逐项枚举越界时整体视为不可信响应（批量已执行但逐项结果不可用于汇报，
// 走 failure + 未知效果），绝不部分采信。
func BuildBatchAuditJoinOutcome(resp map[string]any) (*BatchAuditJoinOutcome, error) {
	success, _ := resp["success"].(bool)
	result, _ := resp["result"].(map[string]any)
	if !success || result == nil {
		return nil, batchAuditJoinRequestFailure(resp)
	}
	rows, _ := result["results"].([]any)
	total, hasTotal := batchAuditJoinRespInt(result, "totalCount")
	if !hasTotal || total != len(rows) {
		return nil, batchAuditJoinMalformed("results 与 totalCount 数量不一致", resp)
	}
	outcome := &BatchAuditJoinOutcome{Result: result}
	seenIDs := make(map[string]bool, len(rows))
	alreadyRows := 0
	for i, rawRow := range rows {
		row, _ := rawRow.(map[string]any)
		if row == nil {
			return nil, batchAuditJoinMalformed(fmt.Sprintf("results[%d] 不是对象", i), resp)
		}
		id := batchAuditJoinRowID(i, row)
		if seenIDs[id] {
			return nil, batchAuditJoinMalformed(fmt.Sprintf("results[%d] 的 id %s 重复", i, id), resp)
		}
		seenIDs[id] = true
		status, _ := row["status"].(string)
		switch status {
		case "success", "already_handled":
			if status == "already_handled" {
				alreadyRows++
			}
			outcome.Succeeded = append(outcome.Succeeded, batchAuditJoinSucceededEntry(i, row))
		case "failed":
			state, _ := row["executionState"].(string)
			switch state {
			case "confirmed_failed", "not_started":
				outcome.Failed = append(outcome.Failed, batchAuditJoinFailedEntry(i, row, id))
			case "unknown":
				outcome.Unknown = append(outcome.Unknown, output.PartialUnknownEntry{
					ID:     id,
					Reason: batchAuditJoinUnknownReason(row),
				})
			default:
				return nil, batchAuditJoinMalformed(fmt.Sprintf("results[%d].executionState %q 非法", i, state), resp)
			}
		default:
			return nil, batchAuditJoinMalformed(fmt.Sprintf("results[%d].status %q 非法", i, status), resp)
		}
	}
	successCount, okS := batchAuditJoinRespInt(result, "successCount")
	failCount, okF := batchAuditJoinRespInt(result, "failCount")
	alreadyCount, okA := batchAuditJoinRespInt(result, "alreadyHandledCount")
	if !okS || !okF || !okA {
		return nil, batchAuditJoinMalformed("缺少 successCount/failCount/alreadyHandledCount 汇总计数", resp)
	}
	if successCount+failCount+alreadyCount != total {
		return nil, batchAuditJoinMalformed("服务端计数不满足 totalCount=successCount+failCount+alreadyHandledCount", resp)
	}
	// 逐项通道与汇总计数交叉校验：status=success 与 already_handled 的行数、
	// status=failed（含 unknown 终态）的行数必须与计数一致，防止部分采信
	// 自相矛盾的响应。
	if len(outcome.Succeeded)-alreadyRows != successCount || alreadyRows != alreadyCount ||
		len(outcome.Failed)+len(outcome.Unknown) != failCount {
		return nil, batchAuditJoinMalformed("逐项结果与汇总计数不一致", resp)
	}
	return outcome, nil
}

// batchAuditJoinRowID 返回行的稳定标识：优先 applyRecordId 十进制文本（避免
// int64 精度丢失），缺失时回退 items[index]。
func batchAuditJoinRowID(index int, row map[string]any) string {
	if number, ok := row["applyRecordId"].(json.Number); ok {
		if _, err := number.Int64(); err == nil {
			return string(number)
		}
	}
	return fmt.Sprintf("items[%d]", index)
}

func batchAuditJoinSucceededEntry(index int, row map[string]any) map[string]any {
	entry := map[string]any{
		"id":     batchAuditJoinRowID(index, row),
		"index":  batchAuditJoinIndexValue(index, row),
		"status": row["status"],
	}
	if number, ok := row["applyRecordId"].(json.Number); ok {
		entry["applyRecordId"] = string(number)
	}
	if handled, ok := row["handledStatus"].(string); ok && handled != "" {
		entry["handledStatus"] = handled
	}
	return entry
}

func batchAuditJoinIndexValue(index int, row map[string]any) int {
	if number, ok := row["index"].(json.Number); ok {
		if parsed, err := number.Int64(); err == nil && parsed >= 0 {
			return int(parsed)
		}
	}
	return index
}

// batchAuditJoinFailedEntry 保留原始行与输入下标，供 Agent 分支与人工回查；
// UpstreamCode 透传下游错误码（如 BATCH_NOT_STARTED）。
func batchAuditJoinFailedEntry(index int, row map[string]any, id string) output.PartialFailedEntry {
	message, _ := row["errorMsg"].(string)
	if strings.TrimSpace(message) == "" {
		message = "该项未完成审批"
	}
	details := map[string]any{"index": batchAuditJoinIndexValue(index, row)}
	if number, ok := row["applyRecordId"].(json.Number); ok {
		details["applyRecordId"] = string(number)
	}
	if state, ok := row["executionState"].(string); ok && state != "" {
		details["executionState"] = state
	}
	entry := output.PartialFailedEntry{
		ID: id,
		Error: &output.ErrorInfo{
			Type:         "api",
			Message:      message,
			UpstreamCode: row["errorCode"],
			Details:      details,
		},
	}
	return entry
}

func batchAuditJoinUnknownReason(row map[string]any) string {
	if message, ok := row["errorMsg"].(string); ok && strings.TrimSpace(message) != "" {
		return message + "；审批请求可能已发起，先用 dws chat group list-join-requests 回查该申请记录，不要盲目重试"
	}
	return "审批请求可能已发起，服务端未确认终态；先用 dws chat group list-join-requests 回查该申请记录，不要盲目重试"
}

// batchAuditJoinRespInt 以 json.Number 读取响应整数汇总字段。
func batchAuditJoinRespInt(result map[string]any, field string) (int, bool) {
	number, ok := result[field].(json.Number)
	if !ok {
		return 0, false
	}
	parsed, err := number.Int64()
	if err != nil || parsed < 0 {
		return 0, false
	}
	return int(parsed), true
}

// batchAuditJoinRequestFailure 处理外层 ServiceResult 失败：预检/权限失败时
// 整批 0 写，逐项结果不可用。
func batchAuditJoinRequestFailure(resp map[string]any) error {
	message, _ := resp["errorMsg"].(string)
	if strings.TrimSpace(message) == "" {
		message = "批量审批请求被拒绝，整批未执行"
	}
	details := map[string]any{}
	if result, ok := resp["result"].(map[string]any); ok && result != nil {
		details["batchResult"] = result
	}
	diag := apperrors.ServerDiagnostics{}
	if code, ok := resp["errorCode"]; ok && code != nil {
		if number, isNumber := code.(json.Number); isNumber {
			diag.ServerErrorCode = string(number)
		} else if text, isString := code.(string); isString && text != "" {
			diag.ServerErrorCode = text
		}
	}
	return apperrors.NewAPI(message,
		apperrors.WithOperation("im/batch_audit_join_group"),
		apperrors.WithOrigin("mcp"),
		apperrors.WithReason("batch_request_rejected"),
		apperrors.WithRetryable(false),
		apperrors.WithServerDiag(diag),
		apperrors.WithDetails(details))
}

// batchAuditJoinMalformed 处理不可信响应：批量可能已执行，但逐项结果不足以
// 诚实汇报，统一走 failure + 未知效果，禁止部分采信。
func batchAuditJoinMalformed(reason string, resp map[string]any) error {
	return apperrors.NewAPI("批量审批响应不可信，逐项结果未知: "+reason,
		apperrors.WithOperation("im/batch_audit_join_group"),
		apperrors.WithOrigin("mcp"),
		apperrors.WithFailureStage("response_validation"),
		apperrors.WithExecutionStarted(true),
		apperrors.WithRetryable(false),
		apperrors.WithReason("malformed_tool_response"),
		apperrors.WithDetails(map[string]any{"batchResult": resp["result"]}))
}

// batchAuditJoinPartialData 是 partial 汇总的测试缝：三通道在 Build 时已保证
// 至少一个成功项，NewPartialData 正常不会失败，仅测试注入错误可覆盖该分支。
var batchAuditJoinPartialData = output.NewPartialData

// CommandResult 渲染统一输出契约：全部 success/already_handled → success；
// 有成功有失败/未知 → partial（exit 7，框架构造器强制 total 对账）；全部
// 失败/未知 → failure（已生成的服务端汇总放 error.details.batchResult）。
func (o *BatchAuditJoinOutcome) CommandResult() (output.CommandResult, error) {
	if len(o.Succeeded) > 0 && len(o.Failed) == 0 && len(o.Unknown) == 0 {
		return output.Success(o.Result), nil
	}
	if len(o.Succeeded) == 0 {
		return output.Failure(&output.ErrorInfo{
			Type:             "api",
			Message:          fmt.Sprintf("批量审批 %d 项全部未完成，已生成的逐项结果见 details.batchResult", len(o.Failed)+len(o.Unknown)),
			UpstreamCode:     o.Result["batchStatus"],
			ExecutionStarted: new(true),
			Details:          map[string]any{"batchResult": o.Result},
			Hint:             "unknown 状态的申请先用 dws chat group list-join-requests 回查终态，再决定是否重试未执行项",
		}), nil
	}
	partial, err := batchAuditJoinPartialData(len(o.Succeeded)+len(o.Failed)+len(o.Unknown), o.Succeeded, o.Failed, o.Unknown)
	if err != nil {
		return nil, err
	}
	return output.Partial(partial), nil
}
