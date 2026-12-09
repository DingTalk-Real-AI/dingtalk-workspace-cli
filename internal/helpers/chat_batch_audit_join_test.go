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
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/execctx"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/testseam"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/pkg/edition"
)

func batchAuditJoinRespJSON(t *testing.T, raw string) map[string]any {
	t.Helper()
	decoder := json.NewDecoder(strings.NewReader(raw))
	decoder.UseNumber()
	var data map[string]any
	if err := decoder.Decode(&data); err != nil {
		t.Fatal(err)
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		t.Fatalf("trailing content in fixture: %s", raw)
	}
	return data
}

func runBatchAuditJoinCommand(t *testing.T, caller edition.ToolCaller, args ...string) ([]byte, int, error) {
	t.Helper()
	testseam.Protect(t, &deps)
	InitDeps(caller)
	deps.Out.w = io.Discard
	deps.Out.errW = io.Discard
	var stdout bytes.Buffer
	root := newChatCommand()
	installExampleGlobalFlags(root)
	root.PersistentFlags().Bool("debug", false, "")
	root.PersistentFlags().Bool("verbose", false, "")
	root.SilenceErrors = true
	root.SilenceUsage = true
	root.SetOut(&stdout)
	root.SetErr(io.Discard)
	root.SetArgs(append(append([]string(nil), args...), "--yes"))
	ctx, _ := output.WithResultStore(context.Background())
	executed, err := corecmd.ExecuteContextCForTest(root, ctx)
	if err != nil {
		return stdout.Bytes(), 0, err
	}
	code, _, err := output.EmitStoredResult(executed)
	return stdout.Bytes(), code, err
}

// ── 解析层 ──────────────────────────────────────────────────────────────────

func TestCrossPlatformCoverageChatBatchAuditJoinParseUserIdPathKeepsStringIdentity(t *testing.T) {
	items, err := ParseBatchAuditJoinItems(`[
		{"applyRecordId":9007199254740993,"status":"AuditApprove","applicantUserId":"1001","inviterUserId":"2002","auditDescription":" welcome "},
		{"applyRecordId":456,"status":"AuditRefuse","applicantUserId":"1003","inviterUserId":"2004"}
	]`)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 2 {
		t.Fatalf("items = %d, want 2", len(items))
	}
	want := map[string]any{
		"applyRecordId":    int64(9007199254740993),
		"status":           "AuditApprove",
		"applicantUserId":  "1001",
		"inviterUserId":    "2002",
		"auditDescription": " welcome ",
	}
	if !reflect.DeepEqual(items[0], want) {
		t.Fatalf("items[0] = %#v, want %#v (int64 无损、字符串 userId 透传、auditDescription 保留原文)", items[0], want)
	}
	if !reflect.DeepEqual(items[1], map[string]any{
		"applyRecordId": int64(456), "status": "AuditRefuse",
		"applicantUserId": "1003", "inviterUserId": "2004",
	}) {
		t.Fatalf("items[1] = %#v", items[1])
	}
}

func TestCrossPlatformCoverageChatBatchAuditJoinParseOpenPathKeepsStringIdentity(t *testing.T) {
	items, err := ParseBatchAuditJoinItems(
		`[{"applyRecordId":123,"status":"AuditRefuse","applicantOpenDingTalkId":"D-a","inviterOpenDingTalkId":"D-b"}]`)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]any{
		"applyRecordId": int64(123), "status": "AuditRefuse",
		"applicantOpenDingTalkId": "D-a", "inviterOpenDingTalkId": "D-b",
	}
	if !reflect.DeepEqual(items[0], want) {
		t.Fatalf("items[0] = %#v, want %#v", items[0], want)
	}
}

func TestCrossPlatformCoverageChatBatchAuditJoinParseInvalidItems(t *testing.T) {
	for _, tc := range []struct{ name, raw, wantErr string }{
		{"decimal", `[{"applyRecordId":123.5,"status":"AuditApprove","applicantUserId":"1","inviterUserId":"2"}]`, "正整数"},
		{"zero", `[{"applyRecordId":0,"status":"AuditApprove","applicantUserId":"1","inviterUserId":"2"}]`, "正整数"},
		{"negative", `[{"applyRecordId":-3,"status":"AuditApprove","applicantUserId":"1","inviterUserId":"2"}]`, "正整数"},
		{"string", `[{"applyRecordId":"123","status":"AuditApprove","applicantUserId":"1","inviterUserId":"2"}]`, "必须是整数"},
		{"over int64", `[{"applyRecordId":9223372036854775808,"status":"AuditApprove","applicantUserId":"1","inviterUserId":"2"}]`, "64 位"},
		{"missing", `[{"status":"AuditApprove","applicantUserId":"1","inviterUserId":"2"}]`, "applyRecordId"},
		{"invalid status", `[{"applyRecordId":1,"status":"AuditPass",` + `"applicantUserId":"1","inviterUserId":"2"` + `}]`, "AuditApprove"},
		{"empty status", `[{"applyRecordId":1,"status":"",` + `"applicantUserId":"1","inviterUserId":"2"` + `}]`, "status"},
		{"missing status", `[{"applyRecordId":1,` + `"applicantUserId":"1","inviterUserId":"2"` + `}]`, "status"},
		{"unknown field", `[{"applyRecordId":1,"status":"AuditApprove","foo":"bar",` + `"applicantUserId":"1","inviterUserId":"2"` + `}]`, "foo"},
		{"missing identity", `[{"applyRecordId":1,"status":"AuditApprove"}]`, "缺少身份字段"},
		{"partial userId", `[{"applyRecordId":1,"status":"AuditApprove","applicantUserId":"1"}]`, "同时提供"},
		{"partial open", `[{"applyRecordId":1,"status":"AuditApprove","applicantOpenDingTalkId":"D-a"}]`, "同时提供"},
		{"mixed identity", `[{"applyRecordId":1,"status":"AuditApprove","applicantUserId":"1","inviterOpenDingTalkId":"D-b"}]`, "同时提供"},
		{"both pairs", `[{"applyRecordId":1,"status":"AuditApprove","applicantUserId":"1","inviterUserId":"2","applicantOpenDingTalkId":"D-a","inviterOpenDingTalkId":"D-b"}]`, "混用"},
		{"numeric userId", `[{"applyRecordId":1,"status":"AuditApprove","applicantUserId":1,"inviterUserId":"2"}]`, "必须是字符串"},
		{"numeric inviterUserId", `[{"applyRecordId":1,"status":"AuditApprove","applicantUserId":"1","inviterUserId":2}]`, "inviterUserId 必须是字符串"},
		{"numeric applicantOpenDingTalkId", `[{"applyRecordId":1,"status":"AuditApprove","applicantOpenDingTalkId":1,"inviterOpenDingTalkId":"D-b"}]`, "applicantOpenDingTalkId 必须是字符串"},
		{"numeric inviterOpenDingTalkId", `[{"applyRecordId":1,"status":"AuditApprove","applicantOpenDingTalkId":"D-a","inviterOpenDingTalkId":2}]`, "inviterOpenDingTalkId 必须是字符串"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ParseBatchAuditJoinItems(tc.raw)
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("err = %v, want contains %q", err, tc.wantErr)
			}
		})
	}
	if _, err := ParseBatchAuditJoinItems(`[{"applyRecordId":9223372036854775807,"status":"AuditApprove","applicantUserId":"1","inviterUserId":"2"}]`); err != nil {
		t.Fatalf("max int64 rejected: %v", err)
	}
}

func TestCrossPlatformCoverageChatBatchAuditJoinParseBoundaries(t *testing.T) {
	if _, err := ParseBatchAuditJoinItems(`[]`); err == nil || !strings.Contains(err.Error(), "1-50") {
		t.Fatalf("empty array err = %v", err)
	}
	if _, err := ParseBatchAuditJoinItems(`   `); err == nil || !strings.Contains(err.Error(), "--items 不能为空") {
		t.Fatalf("empty flag err = %v", err)
	}
	one := `[{"applyRecordId":1,"status":"AuditApprove","applicantUserId":"10","inviterUserId":"20"}]`
	if _, err := ParseBatchAuditJoinItems(one); err != nil {
		t.Fatalf("single item rejected: %v", err)
	}
	fifty := make([]string, 0, 50)
	for i := 1; i <= 50; i++ {
		fifty = append(fifty, `{"applyRecordId":`+strconv.FormatInt(int64(i), 10)+`,"status":"AuditApprove","applicantUserId":"10","inviterUserId":"20"}`)
	}
	if _, err := ParseBatchAuditJoinItems("[" + strings.Join(fifty, ",") + "]"); err != nil {
		t.Fatalf("50 items rejected: %v", err)
	}
	if _, err := ParseBatchAuditJoinItems("[" + strings.Join(fifty, ",") + "," + one[1:]); err != nil {
		if !strings.Contains(err.Error(), "1-50") {
			t.Fatalf("51 items err = %v, want 数量限制", err)
		}
	} else {
		t.Fatal("51 items accepted")
	}
}

func TestCrossPlatformCoverageChatBatchAuditJoinParseBatchUniformityAndDedupe(t *testing.T) {
	_, err := ParseBatchAuditJoinItems(`[
		{"applyRecordId":1,"status":"AuditApprove","applicantUserId":"10","inviterUserId":"20"},
		{"applyRecordId":2,"status":"AuditApprove","applicantOpenDingTalkId":"D-a","inviterOpenDingTalkId":"D-b"}
	]`)
	if err == nil || !strings.Contains(err.Error(), "同批必须统一") {
		t.Fatalf("mixed-path batch err = %v", err)
	}
	_, err = ParseBatchAuditJoinItems(`[
		{"applyRecordId":7,"status":"AuditApprove","applicantUserId":"10","inviterUserId":"20"},
		{"applyRecordId":7,"status":"AuditRefuse","applicantUserId":"11","inviterUserId":"21"}
	]`)
	if err == nil || !strings.Contains(err.Error(), "重复") {
		t.Fatalf("duplicate record err = %v", err)
	}
}

func TestCrossPlatformCoverageChatBatchAuditJoinParseDescriptionAndShape(t *testing.T) {
	// auditDescription 非字符串拒绝
	if _, err := ParseBatchAuditJoinItems(`[{"applyRecordId":1,"status":"AuditApprove","applicantUserId":"1","inviterUserId":"2","auditDescription":42}]`); err == nil {
		t.Fatal("non-string auditDescription accepted")
	}
	// 纯空白 auditDescription 不下发
	items, err := ParseBatchAuditJoinItems(`[{"applyRecordId":1,"status":"AuditApprove","applicantUserId":"1","inviterUserId":"2","auditDescription":"  "}]`)
	if err != nil {
		t.Fatal(err)
	}
	if _, present := items[0]["auditDescription"]; present {
		t.Fatalf("blank auditDescription should be omitted: %#v", items[0])
	}
	// 非 array / 尾随内容 / 非 object 行
	for _, raw := range []string{
		`{"applyRecordId":1}`,
		`[{"applyRecordId":1,"status":"AuditApprove","applicantUserId":"1","inviterUserId":"2"}] {"x":1}`,
		`[1]`,
	} {
		if _, err := ParseBatchAuditJoinItems(raw); err == nil {
			t.Fatalf("malformed items accepted: %s", raw)
		}
	}
}

func TestCrossPlatformCoverageChatBatchAuditJoinParseFileInput(t *testing.T) {
	dir := t.TempDir()
	previous, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(previous) })

	valid := `[{"applyRecordId":11,"status":"AuditApprove","applicantUserId":"1","inviterUserId":"2"}]`
	if err := os.WriteFile(filepath.Join(dir, "batch-items.json"), []byte(valid), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "nested"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "nested", "items.json"), []byte(valid), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := ParseBatchAuditJoinItems("@batch-items.json"); err != nil {
		t.Fatalf("@file in workdir rejected: %v", err)
	}
	if _, err := ParseBatchAuditJoinItems("@nested/items.json"); err != nil {
		t.Fatalf("@nested file rejected: %v", err)
	}
	outside := filepath.Join(t.TempDir(), "outside.json")
	if err := os.WriteFile(outside, []byte(valid), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, raw, wantErr string
	}{
		{"absolute", "@" + outside, "相对路径"},
		{"escape", "@../outside.json", "逃逸"},
		{"nested escape", "@nested/../../outside.json", "逃逸"},
		{"missing file", "@not-there.json", "读取失败"},
		{"directory", "@nested", "读取失败"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ParseBatchAuditJoinItems(tc.raw)
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("err = %v, want contains %q", err, tc.wantErr)
			}
		})
	}
	// 符号链接逃逸：工作目录内的软链指向外部文件必须被拒绝。
	if err := os.Symlink(outside, filepath.Join(dir, "escape-link.json")); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	if _, err := ParseBatchAuditJoinItems("@escape-link.json"); err == nil || !strings.Contains(err.Error(), "逃逸") {
		t.Fatalf("symlink escape err = %v", err)
	}
	// 工作目录内软链指向目录内部另一个真实文件：允许。
	if err := os.WriteFile(filepath.Join(dir, "real-items.json"), []byte(valid), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(dir, "real-items.json"), filepath.Join(dir, "alias-link.json")); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	if _, err := ParseBatchAuditJoinItems("@alias-link.json"); err != nil {
		t.Fatalf("in-root symlink rejected: %v", err)
	}
	// 空文件。
	if err := os.WriteFile(filepath.Join(dir, "empty.json"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := ParseBatchAuditJoinItems("@empty.json"); err == nil {
		t.Fatal("empty file accepted")
	}
}

// ── 调用层 ──────────────────────────────────────────────────────────────────

func TestCrossPlatformCoverageChatBatchAuditJoinCallEmptyAndMalformedResponse(t *testing.T) {
	for _, tc := range []struct {
		name, text, wantReason string
	}{
		{name: "empty", text: "   ", wantReason: "empty_tool_response"},
		{name: "malformed", text: "not-json", wantReason: "malformed_tool_response"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			caller := &scriptedToolCaller{steps: []scriptedToolStep{{text: tc.text}}}
			testseam.Protect(t, &deps)
			InitDeps(caller)
			_, err := CallBatchAuditJoinTool(context.Background(), map[string]any{})
			var typed *apperrors.Error
			if !errors.As(err, &typed) || typed.Reason != tc.wantReason {
				t.Fatalf("err = %v, want %s", err, tc.wantReason)
			}
			if caller.calls != 1 {
				t.Fatalf("calls = %d", caller.calls)
			}
		})
	}
}

// ── 映射层 ──────────────────────────────────────────────────────────────────

const batchAuditJoinSuccessRow = `{"index":0,"applyRecordId":9007199254740993,"status":"success"}`
const batchAuditJoinHandledRow = `{"index":1,"applyRecordId":456,"status":"already_handled","handledStatus":"AuditApprove"}`
const batchAuditJoinFailedRow = `{"index":2,"applyRecordId":789,"status":"failed","executionState":"confirmed_failed","errorCode":"GROUP_MEMBER_LIMIT","errorMsg":"群人数已达上限"}`

func batchAuditJoinResultsEnvelope(rows string, success, fail, already int) string {
	return `{"success":true,"result":{"batchStatus":"partial_failure","totalCount":` + strconv.Itoa(success+fail+already) +
		`,"successCount":` + strconv.Itoa(success) + `,"failCount":` + strconv.Itoa(fail) +
		`,"alreadyHandledCount":` + strconv.Itoa(already) + `,"results":[` + rows + `]}}`
}

func TestCrossPlatformCoverageChatBatchAuditJoinOutcomeAllSuccess(t *testing.T) {
	resp := batchAuditJoinRespJSON(t, `{"success":true,"result":{"batchStatus":"success","totalCount":2,"successCount":2,"failCount":0,"alreadyHandledCount":0,"results":[`+batchAuditJoinSuccessRow+`,`+`{"index":1,"applyRecordId":456,"status":"success"}]}}`)
	outcome, err := BuildBatchAuditJoinOutcome(resp)
	if err != nil {
		t.Fatal(err)
	}
	if len(outcome.Succeeded) != 2 || len(outcome.Failed) != 0 || len(outcome.Unknown) != 0 {
		t.Fatalf("channels = %d/%d/%d", len(outcome.Succeeded), len(outcome.Failed), len(outcome.Unknown))
	}
	entry := outcome.Succeeded[0].(map[string]any)
	if entry["id"] != "9007199254740993" || entry["applyRecordId"] != "9007199254740993" {
		t.Fatalf("int64 precision lost: %#v", entry)
	}
	result, err := outcome.CommandResult()
	if err != nil {
		t.Fatal(err)
	}
	if result.Outcome() != output.OutcomeSuccess || result.ExitCode() != 0 {
		t.Fatalf("outcome = %v code = %d", result.Outcome(), result.ExitCode())
	}
}

func TestCrossPlatformCoverageChatBatchAuditJoinOutcomeAlreadyHandledCarriesHandledStatus(t *testing.T) {
	resp := batchAuditJoinRespJSON(t, `{"success":true,"result":{"batchStatus":"success","totalCount":1,"successCount":0,"failCount":0,"alreadyHandledCount":1,"results":[`+batchAuditJoinHandledRow+`]}}`)
	outcome, err := BuildBatchAuditJoinOutcome(resp)
	if err != nil {
		t.Fatal(err)
	}
	if len(outcome.Succeeded) != 1 || outcome.Succeeded[0].(map[string]any)["handledStatus"] != "AuditApprove" {
		t.Fatalf("handledStatus lost: %#v", outcome.Succeeded)
	}
}

func TestCrossPlatformCoverageChatBatchAuditJoinOutcomePartialGoesPartialExit7(t *testing.T) {
	resp := batchAuditJoinRespJSON(t, batchAuditJoinResultsEnvelope(batchAuditJoinSuccessRow+","+batchAuditJoinFailedRow, 1, 1, 0))
	outcome, err := BuildBatchAuditJoinOutcome(resp)
	if err != nil {
		t.Fatal(err)
	}
	result, err := outcome.CommandResult()
	if err != nil {
		t.Fatal(err)
	}
	if result.Outcome() != output.OutcomePartialFailure || result.ExitCode() != 7 {
		t.Fatalf("outcome = %v code = %d, want partial/7", result.Outcome(), result.ExitCode())
	}
	data := result.Data().(*output.PartialData)
	if data.Total != 2 || len(data.Succeeded) != 1 || len(data.Failed) != 1 || len(data.Unknown) != 0 {
		t.Fatalf("partial channels = %#v", data)
	}
	failed := data.Failed[0]
	if failed.Error.Type != "api" || failed.Error.UpstreamCode != json.Number("GROUP_MEMBER_LIMIT") {
		if failed.Error.UpstreamCode != "GROUP_MEMBER_LIMIT" {
			t.Fatalf("upstream code = %#v", failed.Error.UpstreamCode)
		}
	}
	if failed.Error.Details["executionState"] != "confirmed_failed" || failed.Error.Details["applyRecordId"] != "789" {
		t.Fatalf("failed details = %#v", failed.Error.Details)
	}
	if failed.ID != "789" {
		t.Fatalf("failed id = %q", failed.ID)
	}
}

func TestCrossPlatformCoverageChatBatchAuditJoinOutcomeAllFailedGoesFailure(t *testing.T) {
	resp := batchAuditJoinRespJSON(t, batchAuditJoinResultsEnvelope(batchAuditJoinFailedRow, 0, 1, 0))
	outcome, err := BuildBatchAuditJoinOutcome(resp)
	if err != nil {
		t.Fatal(err)
	}
	result, err := outcome.CommandResult()
	if err != nil {
		t.Fatal(err)
	}
	if result.Outcome() != output.OutcomeFailure || result.ExitCode() == 0 {
		t.Fatalf("outcome = %v code = %d, want failure", result.Outcome(), result.ExitCode())
	}
}

func TestCrossPlatformCoverageChatBatchAuditJoinLeafCommandFailureEnvelopeKeepsBatchResult(t *testing.T) {
	caller := &scriptedToolCaller{steps: []scriptedToolStep{{
		text: batchAuditJoinResultsEnvelope(batchAuditJoinFailedRow, 0, 1, 0),
	}}}
	stdout, _, err := runBatchAuditJoinCommand(t, caller, batchAuditJoinLeafArgs...)
	var typed *apperrors.Error
	if err != nil && errors.As(err, &typed) {
		if details, ok := typed.Details["batchResult"].(map[string]any); !ok || details["failCount"] == nil {
			t.Fatalf("details = %#v", typed.Details)
		}
		return
	}
	var envelope map[string]any
	decoder := json.NewDecoder(bytes.NewReader(stdout))
	decoder.UseNumber()
	if decodeErr := decoder.Decode(&envelope); decodeErr != nil {
		t.Fatalf("stdout = %s decode err = %v", stdout, decodeErr)
	}
	data, _ := envelope["error"].(map[string]any)
	if data == nil {
		t.Fatalf("envelope error missing: %s", stdout)
	}
	details, _ := data["details"].(map[string]any)
	batch, _ := details["batchResult"].(map[string]any)
	if batch == nil || batch["failCount"] == nil {
		t.Fatalf("batchResult details missing: %s", stdout)
	}
}

func TestCrossPlatformCoverageChatBatchAuditJoinOutcomeUnknownRowGoesUnknownChannel(t *testing.T) {
	unknownRow := `{"index":0,"applyRecordId":321,"status":"failed","executionState":"unknown","errorMsg":"超时未确认"}`
	resp := batchAuditJoinRespJSON(t, batchAuditJoinResultsEnvelope(batchAuditJoinSuccessRow+","+unknownRow, 1, 1, 0))
	outcome, err := BuildBatchAuditJoinOutcome(resp)
	if err != nil {
		t.Fatal(err)
	}
	if len(outcome.Unknown) != 1 || outcome.Unknown[0].ID != "321" {
		t.Fatalf("unknown channel = %#v", outcome.Unknown)
	}
	if !strings.Contains(outcome.Unknown[0].Reason, "list-join-requests") || !strings.Contains(outcome.Unknown[0].Reason, "不要盲目重试") {
		t.Fatalf("unknown reason = %q", outcome.Unknown[0].Reason)
	}
	result, err := outcome.CommandResult()
	if err != nil {
		t.Fatal(err)
	}
	if result.Outcome() != output.OutcomePartialFailure || result.ExitCode() != 7 {
		t.Fatalf("outcome = %v code = %d", result.Outcome(), result.ExitCode())
	}
	// 全部 unknown → failure。
	resp = batchAuditJoinRespJSON(t, batchAuditJoinResultsEnvelope(unknownRow, 0, 1, 0))
	outcome, err = BuildBatchAuditJoinOutcome(resp)
	if err != nil {
		t.Fatal(err)
	}
	result, err = outcome.CommandResult()
	if err != nil {
		t.Fatal(err)
	}
	if result.Outcome() != output.OutcomeFailure {
		t.Fatalf("all-unknown outcome = %v, want failure", result.Outcome())
	}
}

func TestCrossPlatformCoverageChatBatchAuditJoinOutcomeRequestFailure(t *testing.T) {
	resp := batchAuditJoinRespJSON(t, `{"success":false,"errorCode":"NO_PERMISSION","errorMsg":"非群管理员"}`)
	_, err := BuildBatchAuditJoinOutcome(resp)
	var typed *apperrors.Error
	if !errors.As(err, &typed) || typed.Reason != "batch_request_rejected" {
		t.Fatalf("request failure err = %v", err)
	}
	if typed.ServerDiag.ServerErrorCode != "NO_PERMISSION" {
		t.Fatalf("server error code = %q", typed.ServerDiag.ServerErrorCode)
	}
}

func TestCrossPlatformCoverageChatBatchAuditJoinOutcomeMalformedResponses(t *testing.T) {
	cases := []struct {
		name, raw string
	}{
		{"totalCount mismatch", `{"success":true,"result":{"batchStatus":"success","totalCount":3,"successCount":1,"failCount":0,"alreadyHandledCount":0,"results":[` + batchAuditJoinSuccessRow + `]}}`},
		{"missing counts", `{"success":true,"result":{"batchStatus":"success","totalCount":1,"results":[` + batchAuditJoinSuccessRow + `]}}`},
		{"counts sum mismatch", `{"success":true,"result":{"batchStatus":"success","totalCount":2,"successCount":1,"failCount":0,"alreadyHandledCount":2,"results":[` + batchAuditJoinSuccessRow + `]}}`},
		{"row vs count mismatch", `{"success":true,"result":{"batchStatus":"partial_failure","totalCount":2,"successCount":2,"failCount":0,"alreadyHandledCount":0,"results":[` + batchAuditJoinSuccessRow + `]}}`},
		{"invalid row status", `{"success":true,"result":{"batchStatus":"success","totalCount":1,"successCount":1,"failCount":0,"alreadyHandledCount":0,"results":[{"index":0,"applyRecordId":1,"status":"pending"}]}}`},
		{"invalid executionState", `{"success":true,"result":{"batchStatus":"failure","totalCount":1,"successCount":0,"failCount":1,"alreadyHandledCount":0,"results":[{"index":0,"applyRecordId":1,"status":"failed","executionState":"maybe"}]}}`},
		{"duplicate id", `{"success":true,"result":{"batchStatus":"success","totalCount":2,"successCount":2,"failCount":0,"alreadyHandledCount":0,"results":[` + batchAuditJoinSuccessRow + `,` + batchAuditJoinSuccessRow + `]}}`},
		{"null row", `{"success":true,"result":{"batchStatus":"success","totalCount":1,"successCount":1,"failCount":0,"alreadyHandledCount":0,"results":[null]}}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := BuildBatchAuditJoinOutcome(batchAuditJoinRespJSON(t, tc.raw))
			var typed *apperrors.Error
			if !errors.As(err, &typed) || typed.Reason != "malformed_tool_response" {
				t.Fatalf("err = %v, want malformed_tool_response", err)
			}
		})
	}
}

// ── dev leaf 命令层 ─────────────────────────────────────────────────────────

var batchAuditJoinLeafArgs = []string{
	"group", "batch-audit-join-validation", "--group", "cid-fixture",
	"--items", `[{"applyRecordId":123,"status":"AuditApprove","applicantUserId":"1001","inviterUserId":"2002"},{"applyRecordId":456,"status":"AuditRefuse","applicantUserId":"1003","inviterUserId":"2004"}]`,
}

func TestCrossPlatformCoverageChatBatchAuditJoinLeafCommandRoutesAndArgs(t *testing.T) {
	caller := &scriptedToolCaller{steps: []scriptedToolStep{{
		text: `{"success":true,"result":{"batchStatus":"success","totalCount":2,"successCount":2,"failCount":0,"alreadyHandledCount":0,"results":[{"index":0,"applyRecordId":123,"status":"success"},{"index":1,"applyRecordId":456,"status":"success"}]}}`,
	}}}
	_, code, err := runBatchAuditJoinCommand(t, caller, batchAuditJoinLeafArgs...)
	if err != nil || code != 0 {
		t.Fatalf("code = %d err = %v", code, err)
	}
	if caller.calls != 1 || caller.server != "im" || caller.tool != "batch_audit_join_group" {
		t.Fatalf("call = count:%d server:%q tool:%q", caller.calls, caller.server, caller.tool)
	}
	want := map[string]any{
		"openConversationId": "cid-fixture",
		"items": []map[string]any{
			{"applyRecordId": int64(123), "status": "AuditApprove", "applicantUserId": "1001", "inviterUserId": "2002"},
			{"applyRecordId": int64(456), "status": "AuditRefuse", "applicantUserId": "1003", "inviterUserId": "2004"},
		},
	}
	if !reflect.DeepEqual(caller.args, want) {
		t.Fatalf("args = %#v, want %#v", caller.args, want)
	}
}

func TestCrossPlatformCoverageChatBatchAuditJoinLeafCommandPartialExit7(t *testing.T) {
	caller := &scriptedToolCaller{steps: []scriptedToolStep{{
		text: batchAuditJoinResultsEnvelope(`{"index":0,"applyRecordId":123,"status":"success"},{"index":1,"applyRecordId":456,"status":"failed","executionState":"confirmed_failed","errorCode":"BATCH_NOT_STARTED"}`, 1, 1, 0),
	}}}
	_, code, err := runBatchAuditJoinCommand(t, caller, batchAuditJoinLeafArgs...)
	if err != nil || code != 7 {
		t.Fatalf("code = %d err = %v, want partial/7", code, err)
	}
	if caller.calls != 1 {
		t.Fatalf("calls = %d", caller.calls)
	}
}

func TestCrossPlatformCoverageChatBatchAuditJoinLeafCommandDryRunMakesNoCall(t *testing.T) {
	caller := &scriptedToolCaller{steps: []scriptedToolStep{{text: `{"success":true}`}}, dry: true}
	_, code, err := runBatchAuditJoinCommand(t, caller, batchAuditJoinLeafArgs...)
	if err != nil || code != 0 {
		t.Fatalf("code = %d err = %v", code, err)
	}
	if caller.calls != 0 {
		t.Fatalf("dry run made %d calls", caller.calls)
	}
}

func TestCrossPlatformCoverageChatBatchAuditJoinLeafCommandValidationMakesNoCall(t *testing.T) {
	for _, tc := range []struct {
		name string
		args []string
	}{
		{"missing items", []string{"group", "batch-audit-join-validation", "--group", "cid"}},
		{"missing group", []string{"group", "batch-audit-join-validation", "--items", `[{"applyRecordId":1,"status":"AuditApprove","applicantUserId":"1","inviterUserId":"2"}]`}},
		{"empty items", []string{"group", "batch-audit-join-validation", "--group", "cid", "--items", ""}},
		{"bad items", []string{"group", "batch-audit-join-validation", "--group", "cid", "--items", `[{"applyRecordId":0,"status":"AuditApprove","applicantUserId":"1","inviterUserId":"2"}]`}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			caller := &scriptedToolCaller{}
			_, code, err := runBatchAuditJoinCommand(t, caller, tc.args...)
			if apperrors.ExitCode(err) != 3 {
				t.Fatalf("code = %d err = %v, want validation/3", code, err)
			}
			if caller.calls != 0 {
				t.Fatalf("made %d calls", caller.calls)
			}
		})
	}
}

func TestCrossPlatformCoverageChatBatchAuditJoinLeafCommandRequiresConfirmation(t *testing.T) {
	caller := &scriptedToolCaller{steps: []scriptedToolStep{{text: `{"success":true}`}}}
	testseam.Protect(t, &deps)
	InitDeps(caller)
	deps.Out.w = io.Discard
	deps.Out.errW = io.Discard
	root := newChatCommand()
	installExampleGlobalFlags(root)
	root.SilenceErrors = true
	root.SilenceUsage = true
	root.SetOut(io.Discard)
	root.SetErr(io.Discard)
	root.SetArgs([]string{"group", "batch-audit-join-validation", "--group", "cid", "--items",
		`[{"applyRecordId":123,"status":"AuditApprove","applicantUserId":"1","inviterUserId":"2"}]`})
	ctx, _ := output.WithResultStore(context.Background())
	if _, err := corecmd.ExecuteContextCForTest(root, ctx); !apperrors.IsConfirmationRequired(err) {
		t.Fatalf("err = %v, want confirmation_required", err)
	}
	if caller.calls != 0 {
		t.Fatalf("unconfirmed run made %d calls", caller.calls)
	}
}

func TestCrossPlatformCoverageChatBatchAuditJoinLeafCommandRequestFailureSurfacesErrorCode(t *testing.T) {
	caller := &scriptedToolCaller{steps: []scriptedToolStep{{
		text: `{"success":false,"errorCode":"NO_PERMISSION","errorMsg":"非群管理员"}`,
	}}}
	_, _, err := runBatchAuditJoinCommand(t, caller, batchAuditJoinLeafArgs...)
	var typed *apperrors.Error
	if !errors.As(err, &typed) || typed.Reason != "batch_request_rejected" {
		t.Fatalf("err = %v, want batch_request_rejected", err)
	}
	if typed.ServerDiag.ServerErrorCode != "NO_PERMISSION" {
		t.Fatalf("server error code = %q", typed.ServerDiag.ServerErrorCode)
	}
	if caller.calls != 1 {
		t.Fatalf("calls = %d", caller.calls)
	}
}

func TestCrossPlatformCoverageChatBatchAuditJoinLeafContractRegistered(t *testing.T) {
	root := newChatCommand()
	leaf, _, err := root.Find([]string{"group", "batch-audit-join-validation"})
	if err != nil {
		t.Fatal(err)
	}
	if leaf.SilenceUsage || leaf.Use != "batch-audit-join-validation" {
		t.Fatalf("leaf = %q", leaf.Use)
	}
	for _, flag := range []string{"conversation-id", "group", "items"} {
		if leaf.Flags().Lookup(flag) == nil {
			t.Fatalf("flag --%s missing", flag)
		}
	}
}

// ── 解析层补充分支 ──────────────────────────────────────────────────────────

func TestCrossPlatformCoverageChatBatchAuditJoinParseAtBlankPath(t *testing.T) {
	for _, raw := range []string{"@", "@   "} {
		_, err := ParseBatchAuditJoinItems(raw)
		if err == nil || !strings.Contains(err.Error(), "文件路径不能为空") {
			t.Fatalf("@ blank path err = %v, want 文件路径不能为空", err)
		}
	}
}

func TestCrossPlatformCoverageChatBatchAuditJoinParseUniformityOpenThenUid(t *testing.T) {
	_, err := ParseBatchAuditJoinItems(`[
		{"applyRecordId":1,"status":"AuditApprove","applicantOpenDingTalkId":"D-a","inviterOpenDingTalkId":"D-b"},
		{"applyRecordId":2,"status":"AuditApprove","applicantUserId":"1","inviterUserId":"2"}
	]`)
	if err == nil || !strings.Contains(err.Error(), "同批必须统一") {
		t.Fatalf("open-then-uid err = %v, want 同批必须统一", err)
	}
}

// ── 映射层补充分支 ──────────────────────────────────────────────────────────

func TestCrossPlatformCoverageChatBatchAuditJoinOutcomeRowIDAndIndexFallbacks(t *testing.T) {
	failed := `{"status":"failed","executionState":"not_started"}`
	succeeded := `{"status":"success"}`
	resp := batchAuditJoinRespJSON(t, batchAuditJoinResultsEnvelope(succeeded+","+failed, 1, 1, 0))
	outcome, err := BuildBatchAuditJoinOutcome(resp)
	if err != nil {
		t.Fatal(err)
	}
	if len(outcome.Failed) != 1 || outcome.Failed[0].ID != "items[1]" {
		t.Fatalf("failed = %#v, want id items[1] fallback", outcome.Failed)
	}
	if outcome.Failed[0].Error.Details["index"] != 1 {
		t.Fatalf("failed index = %#v, want 1 fallback", outcome.Failed[0].Error.Details["index"])
	}
	if outcome.Failed[0].Error.Message != "该项未完成审批" {
		t.Fatalf("message = %q, want fallback", outcome.Failed[0].Error.Message)
	}
	entry := outcome.Succeeded[0].(map[string]any)
	if entry["id"] != "items[0]" || entry["index"] != 0 {
		t.Fatalf("succeeded fallback = %#v", entry)
	}
}

func TestCrossPlatformCoverageChatBatchAuditJoinOutcomeUnknownRowWithoutMessage(t *testing.T) {
	row := `{"index":0,"applyRecordId":654,"status":"failed","executionState":"unknown"}`
	resp := batchAuditJoinRespJSON(t, batchAuditJoinResultsEnvelope(row, 0, 1, 0))
	outcome, err := BuildBatchAuditJoinOutcome(resp)
	if err != nil {
		t.Fatal(err)
	}
	if len(outcome.Unknown) != 1 || !strings.Contains(outcome.Unknown[0].Reason, "list-join-requests") {
		t.Fatalf("unknown = %#v", outcome.Unknown)
	}
}

func TestCrossPlatformCoverageChatBatchAuditJoinOutcomeNonIntegerCounts(t *testing.T) {
	var typed *apperrors.Error
	resp := batchAuditJoinRespJSON(t, `{"success":true,"result":{"batchStatus":"success","totalCount":1,"successCount":1.5,"failCount":0,"alreadyHandledCount":0,"results":[`+batchAuditJoinSuccessRow+`]}}`)
	_, err := BuildBatchAuditJoinOutcome(resp)
	if !errors.As(err, &typed) || typed.Reason != "malformed_tool_response" {
		t.Fatalf("decimal count err = %v, want malformed_tool_response", err)
	}
	resp = batchAuditJoinRespJSON(t, `{"success":true,"result":{"batchStatus":"failure","totalCount":1,"successCount":-1,"failCount":2,"alreadyHandledCount":0,"results":[`+batchAuditJoinSuccessRow+`]}}`)
	_, err = BuildBatchAuditJoinOutcome(resp)
	if !errors.As(err, &typed) || typed.Reason != "malformed_tool_response" {
		t.Fatalf("negative count err = %v, want malformed_tool_response", err)
	}
}

func TestCrossPlatformCoverageChatBatchAuditJoinRequestFailureFallbacks(t *testing.T) {
	var typed *apperrors.Error
	resp := batchAuditJoinRespJSON(t, `{"success":false,"errorCode":500,"result":{"batchStatus":"failure","totalCount":1,"successCount":0,"failCount":1,"alreadyHandledCount":0,"results":[`+batchAuditJoinFailedRow+`]}}`)
	_, err := BuildBatchAuditJoinOutcome(resp)
	if !errors.As(err, &typed) || typed.Reason != "batch_request_rejected" {
		t.Fatalf("err = %v, want batch_request_rejected", err)
	}
	if !strings.Contains(err.Error(), "整批未执行") {
		t.Fatalf("message = %q, want fallback", err.Error())
	}
	if typed.ServerDiag.ServerErrorCode != "500" {
		t.Fatalf("server code = %q, want 500", typed.ServerDiag.ServerErrorCode)
	}
	if typed.Details["batchResult"] == nil {
		t.Fatalf("batchResult details missing: %#v", typed.Details)
	}
	resp = batchAuditJoinRespJSON(t, `{"success":false,"errorCode":null,"errorMsg":"denied"}`)
	_, err = BuildBatchAuditJoinOutcome(resp)
	if !errors.As(err, &typed) || typed.Reason != "batch_request_rejected" || typed.ServerDiag.ServerErrorCode != "" {
		t.Fatalf("null errorCode err = %v code = %q", err, typed.ServerDiag.ServerErrorCode)
	}
}

func TestCrossPlatformCoverageChatBatchAuditJoinRequestErrorPassthrough(t *testing.T) {
	plain := errors.New("transport down")
	if err := batchAuditJoinRequestError(plain); err != plain {
		t.Fatalf("non-CLIError passthrough = %v", err)
	}
	malformed := &CLIError{Code: CodeMCPToolError, Message: "not-json"}
	if err := batchAuditJoinRequestError(malformed); err == nil || err == error(malformed) {
		t.Fatalf("malformed message should surface the decode error, got %v", err)
	}
	positive := &CLIError{Code: CodeMCPToolError, Message: `{"success":true}`}
	if err := batchAuditJoinRequestError(positive); err != error(positive) {
		t.Fatalf("success envelope passthrough = %v", err)
	}
	other := &CLIError{Code: "OTHER", Message: `{"success":false}`}
	if err := batchAuditJoinRequestError(other); err != error(other) {
		t.Fatalf("other code passthrough = %v", err)
	}
}

func TestCrossPlatformCoverageChatBatchAuditJoinCallNilContext(t *testing.T) {
	caller := &scriptedToolCaller{steps: []scriptedToolStep{{text: `{"success":true,"result":{}}`}}}
	testseam.Protect(t, &deps)
	InitDeps(caller)
	resp, err := CallBatchAuditJoinTool(nil, map[string]any{})
	if err != nil {
		t.Fatal(err)
	}
	if resp["success"] != true || caller.calls != 1 {
		t.Fatalf("resp = %#v calls = %d", resp, caller.calls)
	}
}

// ── dev leaf 命令层补充分支 ────────────────────────────────────────────────

func TestCrossPlatformCoverageChatBatchAuditJoinLeafCommandMalformedResponse(t *testing.T) {
	caller := &scriptedToolCaller{steps: []scriptedToolStep{{
		text: `{"success":true,"result":{"batchStatus":"success","totalCount":2,"successCount":1,"failCount":0,"alreadyHandledCount":0,"results":[{"index":0,"applyRecordId":123,"status":"success"}]}}`,
	}}}
	_, _, err := runBatchAuditJoinCommand(t, caller, batchAuditJoinLeafArgs...)
	var typed *apperrors.Error
	if !errors.As(err, &typed) || typed.Reason != "malformed_tool_response" {
		t.Fatalf("err = %v, want malformed_tool_response", err)
	}
}

func TestCrossPlatformCoverageChatBatchAuditJoinLeafCommandResultSeamFailure(t *testing.T) {
	caller := &scriptedToolCaller{steps: []scriptedToolStep{{
		text: batchAuditJoinResultsEnvelope(batchAuditJoinSuccessRow+","+batchAuditJoinFailedRow, 1, 1, 0),
	}}}
	testseam.Swap(t, &batchAuditJoinPartialData, func(int, []any, []output.PartialFailedEntry, []output.PartialUnknownEntry) (*output.PartialData, error) {
		return nil, errors.New("partial rejected")
	})
	_, _, err := runBatchAuditJoinCommand(t, caller, batchAuditJoinLeafArgs...)
	if err == nil || !strings.Contains(err.Error(), "partial rejected") {
		t.Fatalf("err = %v, want seam error", err)
	}
}

func TestCrossPlatformCoverageChatBatchAuditJoinOutcomeCountsBreakIdentity(t *testing.T) {
	resp := batchAuditJoinRespJSON(t, `{"success":true,"result":{"batchStatus":"partial_failure","totalCount":2,"successCount":1,"failCount":0,"alreadyHandledCount":0,"results":[`+
		batchAuditJoinSuccessRow+`,{"index":1,"applyRecordId":456,"status":"failed","executionState":"confirmed_failed"}]}}`)
	_, err := BuildBatchAuditJoinOutcome(resp)
	if err == nil || !strings.Contains(err.Error(), "totalCount=successCount+failCount+alreadyHandledCount") {
		t.Fatalf("err = %v, want count identity violation", err)
	}
}

func TestCrossPlatformCoverageChatBatchAuditJoinOutcomeRowSummaryMismatch(t *testing.T) {
	// 计数恒等式成立（0+1+1=2），但逐项通道与汇总计数互相矛盾：
	// 1 条 success 行对应 successCount=0、alreadyHandledCount=1。
	resp := batchAuditJoinRespJSON(t, `{"success":true,"result":{"batchStatus":"partial_failure","totalCount":2,"successCount":0,"failCount":1,"alreadyHandledCount":1,"results":[`+
		batchAuditJoinSuccessRow+`,{"index":1,"applyRecordId":456,"status":"failed","executionState":"confirmed_failed"}]}}`)
	_, err := BuildBatchAuditJoinOutcome(resp)
	if err == nil || !strings.Contains(err.Error(), "逐项结果与汇总计数不一致") {
		t.Fatalf("err = %v, want row/summary mismatch", err)
	}
}

func TestCrossPlatformCoverageChatBatchAuditJoinItemsFileMissing(t *testing.T) {
	// 缺失文件在 EvalSymlinks 处报 ENOENT（该分支同时覆盖悬空链接与链接环）。
	_, err := ParseBatchAuditJoinItems("@batch-audit-join-absent-items.json")
	if err == nil || !strings.Contains(err.Error(), "文件读取失败") || !strings.Contains(err.Error(), "hint") {
		t.Fatalf("missing file err = %v, want 文件读取失败 + hint", err)
	}
}

func TestCrossPlatformCoverageChatBatchAuditJoinItemsDeletedCwdFailsClosed(t *testing.T) {
	// 当前目录被删除时 Getwd 可能仍返回陈旧路径（darwin），但 EvalSymlinks
	// 必然失败：验证整体保持 fail-closed 而非静默读取。
	tmp := t.TempDir()
	inner := filepath.Join(tmp, "inner")
	if err := os.MkdirAll(inner, 0o755); err != nil {
		t.Fatal(err)
	}
	oldWd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(oldWd) })
	if err := os.Chdir(inner); err != nil {
		t.Fatal(err)
	}
	if rmErr := os.Remove(inner); rmErr != nil {
		t.Skipf("cannot remove cwd on this platform: %v", rmErr)
	}
	_, err = ParseBatchAuditJoinItems("@batch-items.json")
	if err == nil || !strings.Contains(err.Error(), "文件读取失败") {
		t.Fatalf("deleted cwd err = %v, want 文件读取失败", err)
	}
}

func TestCrossPlatformCoverageChatBatchAuditJoinItemsWindowsDriveRelative(t *testing.T) {
	// C:batch-items.json 是盘符相对路径而非 IsAbs 意义上的绝对路径，
	// 拒绝分支只在 Windows 可达（由平台分文件承载的 VolumeName 前缀暴露）。
	if runtime.GOOS != "windows" {
		t.Skip("盘符相对路径仅 Windows 可达")
	}
	_, err := ParseBatchAuditJoinItems(`@C:batch-items.json`)
	if err == nil || !strings.Contains(err.Error(), "不接受绝对路径") {
		t.Fatalf("drive-relative err = %v, want 绝对路径拒绝", err)
	}
}

func TestCrossPlatformCoverageChatBatchAuditJoinItemsFileReadDenied(t *testing.T) {
	// EvalSymlinks 成功但 ReadFile 被权限拒绝：覆盖存在性校验与真实读取
	// 之间的一致性分支（POSIX 权限位在 Windows 不生效）。
	if runtime.GOOS == "windows" {
		t.Skip("POSIX 权限位在 Windows 不生效")
	}
	tmp := t.TempDir()
	path := filepath.Join(tmp, "batch-items.json")
	if err := os.WriteFile(path, []byte(`[]`), 0o600); err != nil {
		t.Fatal(err)
	}
	oldWd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(oldWd) })
	if err := os.Chdir(tmp); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(path, 0o600) })
	_, err = ParseBatchAuditJoinItems("@batch-items.json")
	if err == nil || !strings.Contains(err.Error(), "文件读取失败") {
		t.Fatalf("unreadable file err = %v, want 文件读取失败", err)
	}
}

func TestBatchAuditJoinRequestFileIsolation(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	data := []byte(`[{"applyRecordId":1,"status":"AuditApprove","applicantUserId":"1","inviterUserId":"2"}]`)
	if err := os.WriteFile(filepath.Join(root, "items.json"), data, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(outside, "outside.json"), data, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "escape")); err != nil {
		t.Fatal(err)
	}
	ctx := execctx.With(context.Background(), &execctx.Context{Mode: execctx.ModeServer, FS: execctx.FSContext{Mode: execctx.FSModeJailed, AllowedRoot: root, WorkDir: root}})
	if _, err := ParseBatchAuditJoinItemsContext(ctx, "@items.json"); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"@../outside.json", "@escape/outside.json"} {
		if _, err := ParseBatchAuditJoinItemsContext(ctx, path); err == nil {
			t.Fatalf("accepted %s", path)
		}
	}
	disabled := execctx.With(context.Background(), &execctx.Context{Mode: execctx.ModeServer, FS: execctx.FSContext{Mode: execctx.FSModeDisabled}})
	if _, err := ParseBatchAuditJoinItemsContext(disabled, "@items.json"); err == nil {
		t.Fatal("disabled filesystem accepted file")
	}
}
