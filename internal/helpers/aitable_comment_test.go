// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0

package helpers

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd/contractfinal"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
)

func TestCrossPlatformCoverageAitableCommentDispatch(t *testing.T) {
	tests := []struct {
		name     string
		args     []string
		tool     string
		wantArgs map[string]any
	}{
		{
			name:     "list with cursor",
			args:     []string{"comment", "list", "--base-id", "base-1", "--table-id", "table-1", "--record-id", "record-1", "--limit", "25", "--cursor", "next-1"},
			tool:     "list_comments",
			wantArgs: map[string]any{"baseId": "base-1", "tableId": "table-1", "recordId": "record-1", "pageSize": 25, "nextToken": "next-1"},
		},
		{
			name:     "list uses default page size",
			args:     []string{"comment", "list", "--base-id", "base-1", "--table-id", "table-1", "--record-id", "record-1"},
			tool:     "list_comments",
			wantArgs: map[string]any{"baseId": "base-1", "tableId": "table-1", "recordId": "record-1", "pageSize": 50},
		},
		{
			name: "create plain text",
			args: []string{"comment", "create", "--base", "base-1", "--table-id", "table-1", "--record-id", "record-1", "--content", " 请确认\n第二行 "},
			tool: "create_comment",
			wantArgs: map[string]any{
				"baseId": "base-1", "tableId": "table-1", "recordId": "record-1",
				"richContent": []any{map[string]any{"type": "text", "text": " 请确认\n第二行 "}},
			},
		},
		{
			name: "reply maps reply key",
			args: []string{"comment", "reply", "--base-id", "base-1", "--table-id", "table-1", "--record-id", "record-1", "--topic-id", "topic-1", "--comment-key", "comment-1", "--content", "已确认"},
			tool: "reply_comment",
			wantArgs: map[string]any{
				"baseId": "base-1", "tableId": "table-1", "recordId": "record-1", "topicId": "topic-1", "replyCommentKey": "comment-1",
				"richContent": []any{map[string]any{"type": "text", "text": "已确认"}},
			},
		},
		{
			name: "reply keeps scoped compatibility alias",
			args: []string{"comment", "reply", "--base-id", "base-1", "--table-id", "table-1", "--record-id", "record-1", "--topic-id", "topic-1", "--reply-comment-key", "comment-1", "--content", "已确认"},
			tool: "reply_comment",
			wantArgs: map[string]any{
				"baseId": "base-1", "tableId": "table-1", "recordId": "record-1", "topicId": "topic-1", "replyCommentKey": "comment-1",
				"richContent": []any{map[string]any{"type": "text", "text": "已确认"}},
			},
		},
		{
			name: "update rich content",
			args: []string{"comment", "update", "--base-id", "base-1", "--table-id", "table-1", "--record-id", "record-1", "--topic-id", "topic-1", "--comment-key", "comment-1", "--rich-content", `[{"type":"text","text":"请看 "},{"type":"mention","userId":"user-1","corpId":"corp-1"},{"type":"image","url":"/core/api/resources/res_1/detail","width":800,"height":600}]`},
			tool: "update_comment",
			wantArgs: map[string]any{
				"baseId": "base-1", "tableId": "table-1", "recordId": "record-1", "topicId": "topic-1", "commentKey": "comment-1",
				"richContent": []map[string]any{
					{"type": "text", "text": "请看 "},
					{"type": "mention", "userId": "user-1", "corpId": "corp-1"},
					{"type": "image", "url": "/core/api/resources/res_1/detail", "width": json.Number("800"), "height": json.Number("600")},
				},
			},
		},
		{
			name: "empty text node is valid beside a mention",
			args: []string{"comment", "create", "--base-id", "base-1", "--table-id", "table-1", "--record-id", "record-1", "--rich-content", `[{"type":"text","text":""},{"type":"mention","userId":"user-1"}]`},
			tool: "create_comment",
			wantArgs: map[string]any{
				"baseId": "base-1", "tableId": "table-1", "recordId": "record-1",
				"richContent": []map[string]any{{"type": "text", "text": ""}, {"type": "mention", "userId": "user-1"}},
			},
		},
		{
			name:     "delete",
			args:     []string{"comment", "delete", "--base-id", "base-1", "--table-id", "table-1", "--record-id", "record-1", "--topic-id", "topic-1", "--comment-key", "comment-1", "--yes"},
			tool:     "delete_comment",
			wantArgs: map[string]any{"baseId": "base-1", "tableId": "table-1", "recordId": "record-1", "topicId": "topic-1", "commentKey": "comment-1"},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			caller := &aitableTestCaller{}
			if err := runAitableCoverageCommand(t, caller, test.args...); err != nil {
				t.Fatalf("execute: %v", err)
			}
			if len(caller.calls) != 1 {
				t.Fatalf("calls = %d, want 1", len(caller.calls))
			}
			call := caller.calls[0]
			if call.tool != test.tool {
				t.Fatalf("call = %s/%s, want tool %s", call.server, call.tool, test.tool)
			}
			if !reflect.DeepEqual(call.args, test.wantArgs) {
				t.Fatalf("args = %#v, want %#v", call.args, test.wantArgs)
			}
		})
	}
}

func TestCrossPlatformCoverageAitableCommentListProjectsUnifiedPagination(t *testing.T) {
	payload, meta, err := normalizeAitableCommentListResult(map[string]any{
		"comments":  []any{map[string]any{"topicId": "topic-1", "commentKey": "comment-1"}},
		"hasMore":   true,
		"nextToken": "next-2",
	}, map[string]any{"nextToken": "next-1"})
	if err != nil {
		t.Fatalf("normalize comment list: %v", err)
	}
	if _, exists := payload["hasMore"]; exists {
		t.Fatalf("payload leaked hasMore: %#v", payload)
	}
	if _, exists := payload["nextToken"]; exists {
		t.Fatalf("payload leaked nextToken: %#v", payload)
	}
	if len(payload["comments"].([]any)) != 1 || meta == nil || meta.Count == nil || *meta.Count != 1 {
		t.Fatalf("payload/meta count = %#v / %#v", payload, meta)
	}
	if meta.Pagination == nil || meta.Pagination.EndpointExhausted || meta.Pagination.NextToken != "next-2" || meta.Pagination.Pages != 1 || meta.Pagination.Items != 1 {
		t.Fatalf("pagination = %#v", meta.Pagination)
	}
}

func TestCrossPlatformCoverageAitableCommentListRejectsMalformedPagination(t *testing.T) {
	for name, page := range map[string]map[string]any{
		"missing comments": {"hasMore": false},
		"missing cursor":   {"comments": []any{}, "hasMore": true},
		"terminal cursor":  {"comments": []any{}, "hasMore": false, "nextToken": "unexpected"},
		"stalled cursor":   {"comments": []any{}, "hasMore": true, "nextToken": "same"},
	} {
		t.Run(name, func(t *testing.T) {
			_, _, err := normalizeAitableCommentListResult(page, map[string]any{"nextToken": "same"})
			if err == nil {
				t.Fatalf("accepted malformed page: %#v", page)
			}
		})
	}
}

func TestCrossPlatformCoverageAitableCommentUnifiedResponseBoundaries(t *testing.T) {
	listCases := []struct {
		name string
		data any
	}{
		{name: "non-object page", data: []any{}},
		{name: "invalid comment", data: map[string]any{"comments": []any{map[string]any{}}, "hasMore": false}},
		{name: "invalid hasMore", data: map[string]any{"comments": []any{}, "hasMore": "false"}},
		{name: "invalid nextToken", data: map[string]any{"comments": []any{}, "hasMore": true, "nextToken": true}},
	}
	for _, test := range listCases {
		t.Run(test.name, func(t *testing.T) {
			if _, _, err := normalizeAitableCommentListResult(test.data, nil); err == nil {
				t.Fatalf("accepted malformed list payload: %#v", test.data)
			}
		})
	}

	validIdentity := func(extra map[string]any) map[string]any {
		item := map[string]any{"topicId": "topic-1", "commentKey": "comment-1"}
		for key, value := range extra {
			item[key] = value
		}
		return item
	}
	itemCases := []struct {
		name string
		data any
	}{
		{name: "non-object item", data: []any{}},
		{name: "optional string type", data: validIdentity(map[string]any{"content": true})},
		{name: "rich content type", data: validIdentity(map[string]any{"richContent": "text"})},
		{name: "rich content node", data: validIdentity(map[string]any{"richContent": []any{"text"}})},
		{name: "timestamp type", data: validIdentity(map[string]any{"createTime": 1.5})},
	}
	for _, test := range itemCases {
		t.Run(test.name, func(t *testing.T) {
			if _, err := normalizeAitableCommentItem("create_comment", test.data); err == nil {
				t.Fatalf("accepted malformed comment item: %#v", test.data)
			}
		})
	}
	if _, err := normalizeAitableCommentItem("create_comment", validIdentity(map[string]any{
		"replyCommentKey": "reply-1", "content": "ok", "creatorUserId": "u", "creatorCorpId": "c",
		"richContent": []any{map[string]any{"type": "text"}}, "createTime": json.Number("1"), "updateTime": uint64(2),
	})); err != nil {
		t.Fatalf("valid complete comment item: %v", err)
	}

	dryCaller := &aitableTestCaller{dryRun: true}
	installAitableDeps(t, dryCaller)
	cmd := newAitableCommentCommand()
	result, err := callAitableCommentResult(cmd, "create_comment", map[string]any{"baseId": "b"})
	if err != nil || result == nil || len(dryCaller.calls) != 0 {
		t.Fatalf("comment dry-run result=%#v err=%v calls=%#v", result, err, dryCaller.calls)
	}
}

func TestCrossPlatformCoverageAitableUnifiedDryRunPreservesPlan(t *testing.T) {
	caller := &aitableTestCaller{dryRun: true}
	installAitableDeps(t, caller)
	result, ok := aitableUnifiedDryRunResult(legacyTestContext(), "create_comment", map[string]any{"baseId": "base-1"})
	if !ok {
		t.Fatal("dry-run result was not selected")
	}
	envelope, err := output.EnvelopeFromResult(result)
	if err != nil {
		t.Fatalf("dry-run envelope: %v", err)
	}
	data, ok := envelope.Data.(map[string]any)
	if !ok || !envelope.DryRun || data["executed"] != false || data["tool"] != "create_comment" {
		t.Fatalf("dry-run envelope = %#v", envelope)
	}
	if len(caller.calls) != 0 {
		t.Fatalf("dry-run invoked MCP: %#v", caller.calls)
	}
}

func TestCrossPlatformCoverageAitableUnifiedDataRequiresDeclaredData(t *testing.T) {
	caller := &aitableTestCaller{responses: []string{`{"success":true}`}}
	installAitableDeps(t, caller)
	if _, err := callAitableUnifiedDataContext(legacyTestContext(), "create_comment", map[string]any{}); err == nil || !strings.Contains(err.Error(), "缺少非空 data") {
		t.Fatalf("missing data error = %v", err)
	}
}

func TestCrossPlatformCoverageAitableCommentValidation(t *testing.T) {
	tests := []struct {
		name           string
		args           []string
		wantErr        string
		wantValidation bool
	}{
		{name: "missing content", args: []string{"comment", "create", "--base-id", "b", "--table-id", "t", "--record-id", "r"}, wantErr: "请指定 --content、--rich-content 之一"},
		{name: "two content forms", args: []string{"comment", "create", "--base-id", "b", "--table-id", "t", "--record-id", "r", "--content", "x", "--rich-content", `[{"type":"text","text":"y"}]`}, wantErr: "只能指定其一"},
		{name: "blank content", args: []string{"comment", "create", "--base-id", "b", "--table-id", "t", "--record-id", "r", "--content", "  "}, wantErr: "请指定 --content、--rich-content 之一"},
		{name: "bad page size", args: []string{"comment", "list", "--base-id", "b", "--table-id", "t", "--record-id", "r", "--limit", "101"}, wantErr: "1-100", wantValidation: true},
		{name: "unknown node", args: []string{"comment", "create", "--base-id", "b", "--table-id", "t", "--record-id", "r", "--rich-content", `[{"type":"link","url":"https://example.com"}]`}, wantErr: "只允许 text、mention 或 image"},
		{name: "external image URL", args: []string{"comment", "create", "--base-id", "b", "--table-id", "t", "--record-id", "r", "--rich-content", `[{"type":"image","url":"https://example.com/a.png"}]`}, wantErr: "/core/api/resources/", wantValidation: true},
		{name: "whitespace only rich content", args: []string{"comment", "create", "--base-id", "b", "--table-id", "t", "--record-id", "r", "--rich-content", `[{"type":"text","text":"  \n"}]`}, wantErr: "必须包含非空文本、mention 或 image"},
		{name: "fractional image dimension", args: []string{"comment", "create", "--base-id", "b", "--table-id", "t", "--record-id", "r", "--rich-content", `[{"type":"image","url":"/core/api/resources/image-1/detail","width":1.5}]`}, wantErr: "必须是 1-20000 的整数"},
		{name: "text rejects undeclared field", args: []string{"comment", "create", "--base-id", "b", "--table-id", "t", "--record-id", "r", "--rich-content", `[{"type":"text","text":"x","foo":true}]`}, wantErr: "text 节点包含未声明字段 foo", wantValidation: true},
		{name: "mention rejects undeclared field", args: []string{"comment", "create", "--base-id", "b", "--table-id", "t", "--record-id", "r", "--rich-content", `[{"type":"mention","userId":"u","label":"某人"}]`}, wantErr: "mention 节点包含未声明字段 label", wantValidation: true},
		{name: "image rejects undeclared field", args: []string{"comment", "create", "--base-id", "b", "--table-id", "t", "--record-id", "r", "--rich-content", `[{"type":"image","url":"/core/api/resources/r/detail","alt":"图片"}]`}, wantErr: "image 节点包含未声明字段 alt", wantValidation: true},
		{name: "reply alias is scoped", args: []string{"comment", "update", "--base-id", "b", "--table-id", "t", "--record-id", "r", "--topic-id", "p", "--reply-comment-key", "c", "--content", "x"}, wantErr: "unknown flag: --reply-comment-key"},
		{name: "delete confirmation", args: []string{"comment", "delete", "--base-id", "b", "--table-id", "t", "--record-id", "r", "--topic-id", "p", "--comment-key", "c"}, wantErr: "--yes"},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			caller := &aitableTestCaller{}
			err := runAitableCoverageCommand(t, caller, test.args...)
			if err == nil || !strings.Contains(err.Error(), test.wantErr) {
				t.Fatalf("error = %v, want containing %q", err, test.wantErr)
			}
			if test.wantValidation {
				var typed *apperrors.Error
				if !errors.As(err, &typed) {
					t.Fatalf("error type = %T, want *errors.Error", err)
				}
				if typed.Category != apperrors.CategoryValidation {
					t.Fatalf("error category = %q, want %q", typed.Category, apperrors.CategoryValidation)
				}
				if code := apperrors.ExitCode(err); code != apperrors.ExitCodeValidation {
					t.Fatalf("exit code = %d, want %d", code, apperrors.ExitCodeValidation)
				}
			}
			if len(caller.calls) != 0 {
				t.Fatalf("tool calls = %d, want 0", len(caller.calls))
			}
		})
	}
}

func TestCrossPlatformCoverageAitableCommentRichContentLimits(t *testing.T) {
	tests := []struct {
		name    string
		raw     string
		wantErr string
	}{
		{name: "trailing value", raw: `[{"type":"text","text":"x"}] []`, wantErr: "只能包含一个 JSON 数组"},
		{name: "text utf16 limit", raw: `[{"type":"text","text":"` + strings.Repeat("😀", 5001) + `"}]`, wantErr: "10000 个 UTF-16 字符"},
		{name: "mention count", raw: repeatedAitableCommentNodes(`{"type":"mention","userId":"u"}`, 21), wantErr: "mention 节点不能超过 20 个"},
		{name: "image count", raw: repeatedAitableCommentNodes(`{"type":"image","url":"/core/api/resources/image-1/detail"}`, 10), wantErr: "image 节点不能超过 9 个"},
		{name: "node count", raw: repeatedAitableCommentNodes(`{"type":"text","text":"x"}`, 101), wantErr: "节点数必须在 1-100 之间"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, err := parseAitableCommentRichContent(test.raw)
			if err == nil || !strings.Contains(err.Error(), test.wantErr) {
				t.Fatalf("error = %v, want containing %q", err, test.wantErr)
			}
		})
	}
}

func TestCrossPlatformCoverageAitableCommentContentEdgeCases(t *testing.T) {
	if _, err := aitableCommentTextContent(" \n "); err == nil || !strings.Contains(err.Error(), "不能为空") {
		t.Fatalf("blank text error = %v", err)
	}
	if _, err := aitableCommentTextContent(strings.Repeat("😀", 5001)); err == nil || !strings.Contains(err.Error(), "10000") {
		t.Fatalf("long text error = %v", err)
	}

	tests := []struct {
		name    string
		raw     string
		wantErr string
	}{
		{name: "invalid json", raw: `{`, wantErr: "有效的 JSON 对象数组"},
		{name: "empty nodes", raw: `[]`, wantErr: "节点数必须在 1-100"},
		{name: "missing type", raw: `[{"text":"x"}]`, wantErr: ".type 必须是非空字符串"},
		{name: "non-string type", raw: `[{"type":1}]`, wantErr: ".type 必须是非空字符串"},
		{name: "text value is not a string", raw: `[{"type":"text","text":1}]`, wantErr: "必须包含字符串 text"},
		{name: "mention rejects text", raw: `[{"type":"mention","userId":"u","text":"x"}]`, wantErr: "mention 节点包含未声明字段 text"},
		{name: "mention requires user id", raw: `[{"type":"mention"}]`, wantErr: "必须包含非空外部 userId"},
		{name: "mention rejects invalid corp id", raw: `[{"type":"mention","userId":"u","corpId":1}]`, wantErr: ".corpId 必须是非空字符串"},
		{name: "image rejects text", raw: `[{"type":"image","url":"/core/api/resources/r/detail","text":"x"}]`, wantErr: "image 节点包含未声明字段 text"},
		{name: "image requires string url", raw: `[{"type":"image","url":1}]`, wantErr: ".url 必须匹配"},
		{name: "image dimension requires number", raw: `[{"type":"image","url":"/core/api/resources/r/detail","height":"1"}]`, wantErr: "必须是 1-20000 的整数"},
		{name: "image dimension must be positive", raw: `[{"type":"image","url":"/core/api/resources/r/detail","height":0}]`, wantErr: "必须是 1-20000 的整数"},
		{name: "image dimension must not overflow", raw: `[{"type":"image","url":"/core/api/resources/r/detail","height":9223372036854775808}]`, wantErr: "必须是 1-20000 的整数"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, err := parseAitableCommentRichContent(test.raw)
			if err == nil || !strings.Contains(err.Error(), test.wantErr) {
				t.Fatalf("error = %v, want containing %q", err, test.wantErr)
			}
		})
	}
}

func TestCrossPlatformCoverageAitableCommentImageURLBoundaries(t *testing.T) {
	longID := strings.Repeat("a", 129)
	tests := []struct {
		name  string
		value string
		want  bool
	}{
		{name: "valid", value: "/core/api/resources/aZ09_-/detail", want: true},
		{name: "wrong prefix", value: "core/api/resources/r/detail"},
		{name: "wrong suffix", value: "/core/api/resources/r"},
		{name: "empty resource", value: "/core/api/resources//detail"},
		{name: "long resource", value: "/core/api/resources/" + longID + "/detail"},
		{name: "invalid resource character", value: "/core/api/resources/a.b/detail"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := validAitableCommentImageURL(test.value); got != test.want {
				t.Fatalf("validAitableCommentImageURL(%q) = %v, want %v", test.value, got, test.want)
			}
		})
	}
}

func repeatedAitableCommentNodes(node string, count int) string {
	return "[" + strings.TrimSuffix(strings.Repeat(node+",", count), ",") + "]"
}

func TestCrossPlatformCoverageAitableCommentRetryPolicy(t *testing.T) {
	if !isAitableReadRetryTool("list_comments") {
		t.Fatal("list_comments must use the reviewed read retry policy")
	}
	for _, tool := range []string{"create_comment", "reply_comment", "update_comment", "delete_comment"} {
		if isAitableReadRetryTool(tool) {
			t.Fatalf("write tool %s must not be retried", tool)
		}
		caller := &aitableTestCaller{errors: []error{errors.New("timeout: retryable: true")}}
		installAitableDeps(t, caller)
		if err := callAitableCommentTool(newAitableCommentCommand(), tool, map[string]any{}); err == nil {
			t.Fatalf("%s returned nil error", tool)
		}
		if len(caller.calls) != 1 {
			t.Fatalf("%s calls = %d, want 1", tool, len(caller.calls))
		}
	}
}

func TestCrossPlatformCoverageAitableCommentContracts(t *testing.T) {
	root := newAitableCommand()
	tests := []struct {
		path, rpc, effect, confirmation, idempotency string
	}{
		{"aitable comment list", "list_comments", "read", "not_required", "idempotent"},
		{"aitable comment create", "create_comment", "write", "not_required", "non_idempotent"},
		{"aitable comment reply", "reply_comment", "write", "not_required", "non_idempotent"},
		{"aitable comment update", "update_comment", "write", "not_required", "unknown"},
		{"aitable comment delete", "delete_comment", "destructive", "user_required", "unknown"},
	}
	for _, test := range tests {
		leaf := findCLIPath(root, test.path)
		if leaf == nil {
			t.Fatalf("missing leaf %q", test.path)
		}
		final, ok := contractfinal.RuntimeContractFinal(leaf)
		if !ok || final.Interface == nil || final.Interface.Ref == nil {
			t.Fatalf("%s missing interface contract", test.path)
		}
		if final.Interface.Ref.ProductID != "aitable" || final.Interface.Ref.RPCName != test.rpc {
			t.Fatalf("%s interface = %#v", test.path, final.Interface)
		}
		if final.Safety.Effect != test.effect || final.Safety.Confirmation != test.confirmation || final.Safety.Idempotency != test.idempotency {
			t.Fatalf("%s safety = %#v", test.path, final.Safety)
		}
		if final.Result == nil || len(final.Result.DataSchema) == 0 {
			t.Fatalf("%s missing result schema", test.path)
		}
		if output.CommandRollout(leaf) != output.RolloutUnifiedActive {
			t.Fatalf("%s rollout = %q", test.path, output.CommandRollout(leaf))
		}
		if final.DryRun == nil || final.DryRun.PreviewKind != "request" || final.DryRun.RemoteReads {
			t.Fatalf("%s dry-run contract = %#v", test.path, final.DryRun)
		}
		if test.rpc == "list_comments" && (final.Pagination == nil || final.Pagination.CursorParameter != "cursor") {
			t.Fatalf("%s pagination contract = %#v", test.path, final.Pagination)
		}
		if test.rpc == "list_comments" && (strings.Contains(string(final.Result.DataSchema), "hasMore") || strings.Contains(string(final.Result.DataSchema), "nextToken")) {
			t.Fatalf("%s data schema leaked pagination controls: %s", test.path, final.Result.DataSchema)
		}
	}
}

func TestCrossPlatformCoverageAitableCommentDeleteExamplesRequireConfirmation(t *testing.T) {
	leaf := findCLIPath(newAitableCommand(), "aitable comment delete")
	if leaf == nil {
		t.Fatal("missing aitable comment delete command")
	}
	if strings.Contains(leaf.Example, "--yes") {
		t.Fatalf("Cobra example must not pre-populate --yes: %q", leaf.Example)
	}
	final, ok := contractfinal.RuntimeContractFinal(leaf)
	if !ok || final.Selection == nil {
		t.Fatal("aitable comment delete missing selection contract")
	}
	for _, example := range final.Selection.Examples {
		if strings.Contains(example, "--yes") {
			t.Fatalf("Schema selection example must not pre-populate --yes: %q", example)
		}
	}
}
