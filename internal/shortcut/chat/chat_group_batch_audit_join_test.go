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

package chat

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"reflect"
	"strings"
	"testing"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/helpers"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/shortcut"
	"github.com/spf13/cobra"
)

func runBatchAuditJoinShortcut(t *testing.T, fake *larkAlignmentCaller, args ...string) ([]byte, error) {
	t.Helper()
	helpers.InitDeps(fake)
	root := &cobra.Command{
		Use:           "dws",
		SilenceUsage:  true,
		SilenceErrors: true,
		PersistentPreRunE: func(cmd *cobra.Command, _ []string) error {
			ctx, _ := output.WithResultStore(cmd.Context())
			cmd.SetContext(ctx)
			return nil
		},
		PersistentPostRunE: func(cmd *cobra.Command, _ []string) error {
			if !output.UsesUnifiedResult(cmd) {
				return nil
			}
			_, _, err := output.EmitStoredResult(cmd)
			return err
		},
	}
	var stdout bytes.Buffer
	ctx, _ := output.WithResultStore(context.Background())
	root.SetContext(ctx)
	root.SetOut(&stdout)
	root.SetErr(io.Discard)
	root.PersistentFlags().Bool("yes", false, "")
	root.PersistentFlags().Bool("dry-run", false, "")
	root.PersistentFlags().String("format", "json", "")
	root.AddCommand(shortcut.Commands()...)
	root.SetArgs(append(append([]string{"chat"}, args...), "--yes"))
	err := corecmd.ExecuteForTest(root)
	return stdout.Bytes(), err
}

const batchAuditJoinShortcutUserItems = `[{"applyRecordId":9007199254740993,"status":"AuditApprove","applicantUserId":"1001","inviterUserId":"2002"}]`

func TestCrossPlatformCoverageChatBatchAuditJoinRoutesAndArgs(t *testing.T) {
	fake := &larkAlignmentCaller{responses: map[string]string{
		"im/batch_audit_join_group": `{"success":true,"result":{"batchStatus":"success","totalCount":1,"successCount":1,"failCount":0,"alreadyHandledCount":0,"results":[{"index":0,"applyRecordId":9007199254740993,"status":"success"}]}}`,
	}}
	stdout, err := runBatchAuditJoinShortcut(t, fake, "+chat-batch-audit-join", "--group", "cid-fixture", "--items", batchAuditJoinShortcutUserItems)
	if err != nil {
		t.Fatal(err)
	}
	if len(fake.calls) != 1 {
		t.Fatalf("calls = %#v, want one batch audit call", fake.calls)
	}
	call := fake.calls[0]
	want := map[string]any{
		"openConversationId": "cid-fixture",
		"items": []map[string]any{
			{"applyRecordId": int64(9007199254740993), "status": "AuditApprove", "applicantUserId": "1001", "inviterUserId": "2002"},
		},
	}
	if call.product != "im" || call.tool != "batch_audit_join_group" || !reflect.DeepEqual(call.args, want) {
		t.Fatalf("call = %s/%s %#v, want im/batch_audit_join_group %#v", call.product, call.tool, call.args, want)
	}
	var envelope map[string]any
	decoder := json.NewDecoder(bytes.NewReader(stdout))
	decoder.UseNumber()
	if err := decoder.Decode(&envelope); err != nil {
		t.Fatalf("stdout = %s decode err = %v", stdout, err)
	}
	if envelope["outcome"] != "success" {
		t.Fatalf("outcome = %#v, want success", envelope["outcome"])
	}
}

func TestCrossPlatformCoverageChatBatchAuditJoinConversationIDAlias(t *testing.T) {
	fake := &larkAlignmentCaller{responses: map[string]string{
		"im/batch_audit_join_group": `{"success":true,"result":{"batchStatus":"success","totalCount":1,"successCount":1,"failCount":0,"alreadyHandledCount":0,"results":[{"index":0,"applyRecordId":1,"status":"success"}]}}`,
	}}
	if _, err := runBatchAuditJoinShortcut(t, fake, "+chat-batch-audit-join", "--conversation-id", "cid-alias", "--items",
		`[{"applyRecordId":1,"status":"AuditRefuse","applicantOpenDingTalkId":"D-a","inviterOpenDingTalkId":"D-b"}]`); err != nil {
		t.Fatal(err)
	}
	if fake.calls[0].args["openConversationId"] != "cid-alias" {
		t.Fatalf("alias not routed: %#v", fake.calls[0].args)
	}
}

func TestCrossPlatformCoverageChatBatchAuditJoinPartialEnvelope(t *testing.T) {
	fake := &larkAlignmentCaller{responses: map[string]string{
		"im/batch_audit_join_group": `{"success":true,"result":{"batchStatus":"partial_failure","totalCount":2,"successCount":1,"failCount":1,"alreadyHandledCount":0,"results":[{"index":0,"applyRecordId":123,"status":"success"},{"index":1,"applyRecordId":456,"status":"failed","executionState":"confirmed_failed","errorCode":"BATCH_NOT_STARTED","errorMsg":"审批已结束"}]}}`,
	}}
	stdout, err := runBatchAuditJoinShortcut(t, fake, "+chat-batch-audit-join", "--group", "cid-fixture", "--items",
		`[{"applyRecordId":123,"status":"AuditApprove","applicantUserId":"1","inviterUserId":"2"},{"applyRecordId":456,"status":"AuditRefuse","applicantUserId":"3","inviterUserId":"4"}]`)
	if err != nil {
		t.Fatal(err)
	}
	var envelope map[string]any
	decoder := json.NewDecoder(bytes.NewReader(stdout))
	decoder.UseNumber()
	if err := decoder.Decode(&envelope); err != nil {
		t.Fatalf("stdout = %s decode err = %v", stdout, err)
	}
	if envelope["outcome"] != "partial_failure" {
		t.Fatalf("outcome = %#v, want partial_failure", envelope["outcome"])
	}
	data, _ := envelope["data"].(map[string]any)
	if data == nil {
		t.Fatalf("data missing: %s", stdout)
	}
	succeeded, _ := data["succeeded"].([]any)
	failed, _ := data["failed"].([]any)
	unknown, _ := data["unknown"].([]any)
	if len(succeeded) != 1 || len(failed) != 1 || len(unknown) != 0 {
		t.Fatalf("channels = %d/%d/%d", len(succeeded), len(failed), len(unknown))
	}
	failedRow, _ := failed[0].(map[string]any)
	failedError, _ := failedRow["error"].(map[string]any)
	if failedError == nil || failedError["upstream_code"] != "BATCH_NOT_STARTED" {
		t.Fatalf("failed row = %#v", failedRow)
	}
}

func TestCrossPlatformCoverageChatBatchAuditJoinDryRunPreview(t *testing.T) {
	fake := &larkAlignmentCaller{}
	_, err := runBatchAuditJoinShortcut(t, fake, "+chat-batch-audit-join", "--group", "cid-fixture", "--items", batchAuditJoinShortcutUserItems, "--dry-run")
	if err != nil {
		t.Fatal(err)
	}
	if len(fake.calls) != 0 {
		t.Fatalf("dry run made calls: %#v", fake.calls)
	}
}

func TestCrossPlatformCoverageChatBatchAuditJoinValidation(t *testing.T) {
	for _, tc := range []struct {
		name string
		args []string
		want string
	}{
		{"missing group", []string{"--items", batchAuditJoinShortcutUserItems}, "--group"},
		{"empty group", []string{"--group", "", "--items", batchAuditJoinShortcutUserItems}, "--group"},
		{"missing items", []string{"--group", "cid-fixture"}, "--items"},
		{"invalid items", []string{"--group", "cid-fixture", "--items", "{}"}, "JSON array"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fake := &larkAlignmentCaller{}
			_, err := runBatchAuditJoinShortcut(t, fake, append([]string{"+chat-batch-audit-join"}, tc.args...)...)
			if err == nil || !strings.Contains(err.Error(), tc.want) || apperrors.ExitCode(err) != 3 {
				t.Fatalf("err = %v, want validation/3 containing %q", err, tc.want)
			}
			if len(fake.calls) != 0 {
				t.Fatalf("validation called MCP: %#v", fake.calls)
			}
		})
	}
}
