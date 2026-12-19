// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0

package agoal

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"reflect"
	"strings"
	"testing"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/helpers"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/shortcut"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/pkg/edition"
	"github.com/spf13/cobra"
)

type agoalCoverageCall struct {
	tool   string
	params map[string]any
}

type agoalCoverageCaller struct {
	responses map[string][]map[string]any
	calls     []agoalCoverageCall
	dryRun    bool
}

func (c *agoalCoverageCaller) CallTool(_ context.Context, _, tool string, params map[string]any) (*edition.ToolResult, error) {
	c.calls = append(c.calls, agoalCoverageCall{tool: tool, params: params})
	queue := c.responses[tool]
	if len(queue) == 0 {
		return nil, errors.New("unexpected agoal coverage call: " + tool)
	}
	payload := queue[0]
	c.responses[tool] = queue[1:]
	encoded, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	return &edition.ToolResult{Content: []edition.ContentBlock{{Type: "text", Text: string(encoded)}}}, nil
}

func (*agoalCoverageCaller) Format() string { return "json" }
func (c *agoalCoverageCaller) DryRun() bool { return c.dryRun }
func (*agoalCoverageCaller) Fields() string { return "" }
func (*agoalCoverageCaller) JQ() string     { return "" }

func runAgoalCoverage(t *testing.T, declaration shortcut.Shortcut, caller *agoalCoverageCaller, args ...string) error {
	t.Helper()
	helpers.InitDepsForTest(t, caller)
	root := newAgoalCoverageRoot()
	service := &cobra.Command{Use: productAgoal}
	service.AddCommand(corecmd.New(shortcut.FromShortcut(declaration)))
	root.AddCommand(service)
	root.SetArgs(append([]string{productAgoal, declaration.Command}, args...))
	return corecmd.ExecuteForTest(root)
}

func newAgoalCoverageRoot() *cobra.Command {
	root := &cobra.Command{Use: "dws", SilenceErrors: true, SilenceUsage: true}
	root.PersistentFlags().Bool("yes", false, "")
	root.PersistentFlags().Bool("dry-run", false, "")
	root.PersistentFlags().String("format", "json", "")
	root.SetOut(io.Discard)
	root.SetErr(io.Discard)
	root.SetIn(strings.NewReader(""))
	return root
}

func agoalRegistered(command string) (shortcut.Shortcut, bool) {
	for _, item := range shortcut.All() {
		if item.Service == productAgoal && item.Command == command {
			return item, true
		}
	}
	return shortcut.Shortcut{}, false
}

func TestCrossPlatformCoverageAgoalStrictResponseValidation(t *testing.T) {
	for _, tc := range []struct {
		name string
		data map[string]any
	}{
		{name: "empty", data: nil},
		{name: "missing success", data: map[string]any{"content": []any{}}},
		{name: "wrong success", data: map[string]any{"success": "true", "content": []any{}}},
		{name: "explicit failure", data: map[string]any{"success": false, "content": []any{}}},
		{name: "conflicting error", data: map[string]any{"success": true, "errorCode": "DENIED", "content": []any{}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := requireAgoalSuccess(tc.data, "agoal/test"); err == nil {
				t.Fatal("malformed response was accepted")
			}
		})
	}

	for _, tc := range []struct {
		name  string
		value any
	}{
		{name: "missing collection", value: nil},
		{name: "wrong collection", value: map[string]any{}},
		{name: "bad element", value: []any{"bad"}},
		{name: "missing id", value: []any{map[string]any{"title": "template"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := requireAgoalList(map[string]any{"success": true}, "agoal/test", tc.value, "id"); err == nil {
				t.Fatal("malformed collection was accepted")
			}
		})
	}
}

func TestCrossPlatformCoverageAgoalPublicReadsUseExactToolsAndShapes(t *testing.T) {
	t.Run("report nonempty", func(t *testing.T) {
		caller := &agoalCoverageCaller{responses: map[string][]map[string]any{
			"list_report_statistics": {{"success": true, "content": []any{map[string]any{"templateId": "template"}}}},
		}}
		if err := runAgoalCoverage(t, ReportStatisticsList, caller, "--keyword", "weekly"); err != nil {
			t.Fatal(err)
		}
		want := []agoalCoverageCall{{tool: "list_report_statistics", params: map[string]any{"keyword": "weekly"}}}
		if !reflect.DeepEqual(caller.calls, want) {
			t.Fatalf("calls = %#v, want %#v", caller.calls, want)
		}
	})

	t.Run("report legal zero", func(t *testing.T) {
		caller := &agoalCoverageCaller{responses: map[string][]map[string]any{
			"list_report_statistics": {{"success": true, "content": []any{}}},
		}}
		if err := runAgoalCoverage(t, ReportStatisticsList, caller, "--keyword", "guaranteed-zero"); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("template nonempty page", func(t *testing.T) {
		caller := &agoalCoverageCaller{responses: map[string][]map[string]any{
			"list_obj_template": {{"success": true, "content": map[string]any{
				"page": 2, "pageSize": 5, "totalCount": 6,
				"result": []any{map[string]any{"id": "template"}},
			}}},
		}}
		if err := runAgoalCoverage(t, ObjectTemplateList, caller, "--keyword", "target", "--page", "2", "--page-size", "5"); err != nil {
			t.Fatal(err)
		}
		want := []agoalCoverageCall{{tool: "list_obj_template", params: map[string]any{"keyword": "target", "page": 2, "pageSize": 5}}}
		if !reflect.DeepEqual(caller.calls, want) {
			t.Fatalf("calls = %#v, want %#v", caller.calls, want)
		}
	})

	t.Run("template rejects false pagination", func(t *testing.T) {
		caller := &agoalCoverageCaller{responses: map[string][]map[string]any{
			"list_obj_template": {{"success": true, "content": map[string]any{
				"page": 1, "pageSize": 20, "totalCount": 0,
				"result": []any{map[string]any{"id": "impossible"}},
			}}},
		}}
		if err := runAgoalCoverage(t, ObjectTemplateList, caller); err == nil {
			t.Fatal("impossible pagination total was accepted")
		}
	})
}

func TestCrossPlatformCoverageAgoalTemplatePaginationContract(t *testing.T) {
	fallback := map[string]any{"templateId": "fallback", "title": "same"}
	original := map[string]any{"id": "original", "title": "same"}
	items := []any{fallback, original, original}

	for _, tc := range []struct {
		name        string
		args        []string
		page        any
		size        any
		total       any
		items       []any
		wantParams  map[string]any
		wantReason  string
		wantMessage string
	}{
		{name: "default and omitted keyword", page: 1, size: 20, total: 3, items: items},
		{name: "explicit empty keyword and empty page", args: []string{"--keyword="}, page: 1, size: 20, total: 0,
			items: []any{}, wantParams: map[string]any{"page": 1, "pageSize": 20, "keyword": ""}},
		{name: "trimmed keyword and explicit page", args: []string{"--keyword", "  target  ", "--page", "2", "--page-size", "5"},
			page: 2, size: 5, total: 6, items: []any{fallback},
			wantParams: map[string]any{"page": 2, "pageSize": 5, "keyword": "target"}},
		{name: "dry run read", args: []string{"--dry-run"}, page: 1, size: 20, total: 3, items: items},
		{name: "array validated before page facts", page: "1", size: 5, total: 0,
			items: []any{fallback, map[string]any{"title": "same"}}, wantReason: "missing_item_id",
			wantMessage: "业务集合第 1 项缺少稳定身份字段"},
		{name: "numeric string before echo and total", page: "1", size: 5, total: 0, items: items, wantReason: "malformed_pagination"},
		{name: "negative size", page: 1, size: -1, total: 3, items: items, wantReason: "malformed_pagination"},
		{name: "fractional total", page: 1, size: 20, total: 3.5, items: items, wantReason: "malformed_pagination"},
		{name: "missing page", size: 20, total: 3, items: items, wantReason: "malformed_pagination"},
		{name: "echo before total", page: 2, size: 20, total: 0, items: items, wantReason: "pagination_mismatch"},
		{name: "impossible total", page: 1, size: 20, total: 2, items: items, wantReason: "impossible_total"},
		{name: "invalid page before invalid size", args: []string{"--page=0", "--page-size=0"}, wantMessage: "--page 必须大于等于 1"},
		{name: "invalid page", args: []string{"--page=0"}, wantMessage: "--page 必须大于等于 1"},
		{name: "zero page size", args: []string{"--page-size=0"}, wantMessage: "--page-size 必须在 1 到 100 之间"},
		{name: "oversized page", args: []string{"--page-size=101"}, wantMessage: "--page-size 必须在 1 到 100 之间"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const tool = "list_obj_template"
			page := map[string]any{"pageSize": tc.size, "totalCount": tc.total, "result": tc.items}
			if tc.page != nil {
				page["page"] = tc.page
			}
			pageBefore, err := json.Marshal(page)
			if err != nil {
				t.Fatal(err)
			}
			caller := &agoalCoverageCaller{responses: map[string][]map[string]any{
				tool: {{"success": true, "content": page}},
			}}
			helpers.InitDepsForTest(t, caller)
			declaration, ok := agoalRegistered("+obj-template-list")
			if !ok {
				t.Fatal("missing registered template shortcut")
			}
			root := &cobra.Command{Use: "dws", SilenceErrors: true, SilenceUsage: true}
			root.PersistentFlags().Bool("yes", false, "")
			root.PersistentFlags().Bool("dry-run", false, "")
			root.PersistentFlags().String("format", "json", "")
			service := &cobra.Command{Use: productAgoal}
			service.AddCommand(corecmd.New(shortcut.FromShortcut(declaration)))
			root.AddCommand(service)
			var stdout bytes.Buffer
			root.SetOut(&stdout)
			root.SetErr(io.Discard)
			root.SetArgs(append([]string{"agoal", "+obj-template-list"}, tc.args...))
			var exitCode int
			root.PersistentPostRunE = func(executed *cobra.Command, _ []string) error {
				code, emitted, err := output.EmitStoredResult(executed)
				exitCode = code
				if err == nil && !emitted {
					return errors.New("template result was not emitted")
				}
				return err
			}

			err = corecmd.ExecuteForTest(root)
			if tc.wantReason == "" && tc.wantMessage != "" {
				if err == nil || apperrors.ExitCode(err) != 3 || !strings.Contains(err.Error(), tc.wantMessage) {
					t.Fatalf("validation error = %v, want exit 3 and %q", err, tc.wantMessage)
				}
				if len(caller.calls) != 0 || stdout.Len() != 0 {
					t.Fatalf("invalid input yielded calls=%v, stdout=%q", caller.calls, stdout.String())
				}
				return
			}

			wantParams := tc.wantParams
			if wantParams == nil {
				wantParams = map[string]any{"page": 1, "pageSize": 20}
			}
			if want := []agoalCoverageCall{{tool: tool, params: wantParams}}; !reflect.DeepEqual(caller.calls, want) {
				t.Fatalf("calls = %#v, want %#v", caller.calls, want)
			}
			pageAfter, marshalErr := json.Marshal(page)
			if marshalErr != nil || !bytes.Equal(pageBefore, pageAfter) {
				t.Fatalf("fixture changed from %s to %s (%v)", pageBefore, pageAfter, marshalErr)
			}

			if tc.wantReason != "" {
				messages := map[string]string{
					"malformed_pagination": "分页响应缺少非负整数 page/pageSize/totalCount",
					"pagination_mismatch":  "服务端分页回显与请求不一致",
					"impossible_total":     "totalCount 小于当前页记录数",
				}
				wantMessage := tc.wantMessage
				if wantMessage == "" {
					wantMessage = messages[tc.wantReason]
				}
				var typed *apperrors.Error
				if !errors.As(err, &typed) || typed.Reason != tc.wantReason ||
					typed.Operation != "agoal/list_obj_template" || typed.Message != wantMessage ||
					apperrors.ExitCode(err) != 1 || stdout.Len() != 0 {
					t.Fatalf("error = %#v, stdout = %q, want %s / %s", typed, stdout.String(), tc.wantReason, wantMessage)
				}
				return
			}

			if err != nil || exitCode != 0 {
				t.Fatalf("execution error = %v, exit = %d", err, exitCode)
			}
			var envelope output.Envelope
			if err := json.Unmarshal(stdout.Bytes(), &envelope); err != nil {
				t.Fatalf("decode stdout %q: %v", stdout.String(), err)
			}
			wantData, err := json.Marshal(map[string]any{
				"count": len(tc.items), "templates": tc.items, "page": tc.page, "pageSize": tc.size, "totalCount": tc.total,
			})
			if err != nil {
				t.Fatal(err)
			}
			gotData, err := json.Marshal(envelope.Data)
			if err != nil || !envelope.OK || envelope.Outcome != output.OutcomeSuccess || envelope.Error != nil ||
				!bytes.Equal(gotData, wantData) {
				t.Fatalf("stdout = %q, want success with data %s", stdout.String(), wantData)
			}
		})
	}
}

func TestCrossPlatformCoverageAgoalResidualReads(t *testing.T) {
	t.Run("contract fields known and guaranteed zero", func(t *testing.T) {
		items := []map[string]any{{"id": "field-1", "code": "revenue", "title": "Revenue"}}
		if got := filterAgoalItems(items, "revenue", "id", "code", "title"); len(got) != 1 {
			t.Fatalf("known field projection = %#v", got)
		}
		if got := filterAgoalItems(items, "guaranteed-zero", "id", "code", "title"); len(got) != 0 {
			t.Fatalf("zero field projection = %#v", got)
		}
		caller := &agoalCoverageCaller{responses: map[string][]map[string]any{
			"list_op_contract_fields": {{"success": true, "content": []any{items[0]}}},
		}}
		if err := runAgoalCoverage(t, ContractFields, caller, "--keyword", "revenue"); err != nil {
			t.Fatal(err)
		}
		want := []agoalCoverageCall{{tool: "list_op_contract_fields", params: map[string]any{}}}
		if !reflect.DeepEqual(caller.calls, want) {
			t.Fatalf("calls = %#v, want %#v", caller.calls, want)
		}
	})

	t.Run("user rules exact filter", func(t *testing.T) {
		caller := &agoalCoverageCaller{responses: map[string][]map[string]any{
			"get_user_rules": {{"success": true, "content": map[string]any{
				"rules": []any{map[string]any{"id": "rule-1", "ruleName": "Rule"}},
			}}},
		}}
		if err := runAgoalCoverage(t, UserRules, caller, "--user-id", "user", "--rule-id", "rule-1"); err != nil {
			t.Fatal(err)
		}
		want := []agoalCoverageCall{{tool: "get_user_rules", params: map[string]any{"dingUserId": "user"}}}
		if !reflect.DeepEqual(caller.calls, want) {
			t.Fatalf("calls = %#v, want %#v", caller.calls, want)
		}
		zero := &agoalCoverageCaller{responses: map[string][]map[string]any{
			"get_user_rules": {{"success": true, "content": map[string]any{
				"rules": []any{map[string]any{"id": "rule-1"}},
			}}},
		}}
		if err := runAgoalCoverage(t, UserRules, zero, "--rule-id", "guaranteed-zero"); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("report submission page and privacy identity", func(t *testing.T) {
		caller := &agoalCoverageCaller{responses: map[string][]map[string]any{
			"get_submit_detail": {{"success": true, "content": map[string]any{
				"page": 1, "pageSize": 20, "totalCount": 1,
				"result": []any{map[string]any{"reportId": nil, "user": map[string]any{"dingUserId": "user"}}},
			}}},
		}}
		if err := runAgoalCoverage(t, ReportSubmitDetail,
			caller, "--template-id", "template", "--submit-state", "NOT_SUBMITTED", "--page", "1", "--page-size", "20"); err != nil {
			t.Fatal(err)
		}
		want := []agoalCoverageCall{{tool: "get_submit_detail", params: map[string]any{
			"templateId": "template", "submitState": "NOT_SUBMITTED", "page": 1, "pageSize": 20,
		}}}
		if !reflect.DeepEqual(caller.calls, want) {
			t.Fatalf("calls = %#v, want %#v", caller.calls, want)
		}
	})

	t.Run("report keyword scans then filters locally", func(t *testing.T) {
		items := []map[string]any{
			{"reportId": "report-1", "user": map[string]any{"dingUserId": "user-1", "name": "Known Person"}},
			{"reportId": "report-2", "user": map[string]any{"dingUserId": "user-2", "name": "Another Person"}},
		}
		if got := filterAgoalSubmissions(items, "known"); len(got) != 1 {
			t.Fatalf("known submission projection = %#v", got)
		}
		if got := filterAgoalSubmissions(items, "guaranteed-zero"); len(got) != 0 {
			t.Fatalf("zero submission projection = %#v", got)
		}
		caller := &agoalCoverageCaller{responses: map[string][]map[string]any{
			"get_submit_detail": {{"success": true, "content": map[string]any{
				"page": 1, "pageSize": agoalSubmissionReadPageSize, "totalCount": 2,
				"result": []any{items[0], items[1]},
			}}},
		}}
		if err := runAgoalCoverage(t, ReportSubmitDetail,
			caller, "--template-id", "template", "--submit-state", "NOT_SUBMITTED", "--keyword", "guaranteed-zero", "--page", "1", "--page-size", "20"); err != nil {
			t.Fatal(err)
		}
		want := []agoalCoverageCall{{tool: "get_submit_detail", params: map[string]any{
			"templateId": "template", "submitState": "NOT_SUBMITTED", "page": 1, "pageSize": agoalSubmissionReadPageSize,
		}}}
		if !reflect.DeepEqual(caller.calls, want) {
			t.Fatalf("calls = %#v, want %#v", caller.calls, want)
		}
	})

	t.Run("report keyword scan rejects duplicate pages", func(t *testing.T) {
		item := map[string]any{"reportId": "report-1", "user": map[string]any{"id": "user-1", "name": "Known"}}
		caller := &agoalCoverageCaller{responses: map[string][]map[string]any{
			"get_submit_detail": {
				{"success": true, "content": map[string]any{"page": 1, "pageSize": agoalSubmissionReadPageSize, "totalCount": 2, "result": []any{item}}},
				{"success": true, "content": map[string]any{"page": 2, "pageSize": agoalSubmissionReadPageSize, "totalCount": 2, "result": []any{item}}},
			},
		}}
		if err := runAgoalCoverage(t, ReportSubmitDetail,
			caller, "--template-id", "template", "--submit-state", "NOT_SUBMITTED", "--keyword", "known"); err == nil {
			t.Fatal("duplicate submission pagination was accepted")
		}
	})

	t.Run("report keyword scan rejects changing total", func(t *testing.T) {
		caller := &agoalCoverageCaller{responses: map[string][]map[string]any{
			"get_submit_detail": {
				{"success": true, "content": map[string]any{"page": 1, "pageSize": agoalSubmissionReadPageSize, "totalCount": 2, "result": []any{map[string]any{"reportId": "report-1", "user": map[string]any{"id": "user-1", "name": "Known"}}}}},
				{"success": true, "content": map[string]any{"page": 2, "pageSize": agoalSubmissionReadPageSize, "totalCount": 3, "result": []any{map[string]any{"reportId": "report-2", "user": map[string]any{"id": "user-2", "name": "Known"}}}}},
			},
		}}
		if err := runAgoalCoverage(t, ReportSubmitDetail,
			caller, "--template-id", "template", "--submit-state", "NOT_SUBMITTED", "--keyword", "known"); err == nil {
			t.Fatal("changing pagination total was accepted")
		}
	})

	t.Run("report keyword scan rejects stalled page", func(t *testing.T) {
		caller := &agoalCoverageCaller{responses: map[string][]map[string]any{
			"get_submit_detail": {
				{"success": true, "content": map[string]any{"page": 1, "pageSize": agoalSubmissionReadPageSize, "totalCount": 2, "result": []any{map[string]any{"reportId": "report-1", "user": map[string]any{"id": "user-1", "name": "Known"}}}}},
				{"success": true, "content": map[string]any{"page": 2, "pageSize": agoalSubmissionReadPageSize, "totalCount": 2, "result": []any{}}},
			},
		}}
		if err := runAgoalCoverage(t, ReportSubmitDetail,
			caller, "--template-id", "template", "--submit-state", "NOT_SUBMITTED", "--keyword", "known"); err == nil {
			t.Fatal("stalled pagination was accepted")
		}
	})

	t.Run("report projection drops unreviewed personnel fields", func(t *testing.T) {
		items, err := requireAgoalSubmissionList([]any{map[string]any{
			"reportId": "report", "unreviewed": "drop",
			"user": map[string]any{"id": "user", "name": "Known", "email": "drop"},
		}})
		if err != nil {
			t.Fatal(err)
		}
		if _, found := items[0]["unreviewed"]; found {
			t.Fatal("unreviewed submission field was projected")
		}
		user := items[0]["user"].(map[string]any)
		if _, found := user["email"]; found {
			t.Fatal("unreviewed personnel field was projected")
		}
	})

	for _, tc := range []struct {
		name    string
		content map[string]any
	}{
		{name: "missing stable user", content: map[string]any{"page": 1, "pageSize": 20, "totalCount": 1, "result": []any{map[string]any{"user": map[string]any{"name": "x"}}}}},
		{name: "page mismatch", content: map[string]any{"page": 2, "pageSize": 20, "totalCount": 0, "result": []any{}}},
		{name: "impossible total", content: map[string]any{"page": 1, "pageSize": 20, "totalCount": 0, "result": []any{map[string]any{"user": map[string]any{"id": "user"}}}}},
	} {
		t.Run("report rejects "+tc.name, func(t *testing.T) {
			caller := &agoalCoverageCaller{responses: map[string][]map[string]any{
				"get_submit_detail": {{"success": true, "content": tc.content}},
			}}
			if err := runAgoalCoverage(t, ReportSubmitDetail,
				caller, "--template-id", "template", "--submit-state", "ON_TIME", "--page", "1", "--page-size", "20"); err == nil {
				t.Fatal("malformed submission page was accepted")
			}
		})
	}
}

func TestCrossPlatformCoverageAgoalInvalidInputMakesZeroCalls(t *testing.T) {
	for _, args := range [][]string{{"--page", "0"}, {"--page-size", "0"}, {"--page-size", "101"}} {
		caller := &agoalCoverageCaller{}
		err := runAgoalCoverage(t, ObjectTemplateList, caller, args...)
		var typed *apperrors.Error
		if !errors.As(err, &typed) {
			t.Fatalf("invalid args %v error = %#v", args, err)
		}
		if len(caller.calls) != 0 {
			t.Fatalf("invalid args %v called MCP: %#v", args, caller.calls)
		}
	}
	for _, args := range [][]string{
		{"--template-id", "template", "--submit-state", "ON_TIME", "--page", "0"},
		{"--template-id", "template", "--submit-state", "ON_TIME", "--page-size", "101"},
		{"--template-id", "template", "--submit-state", "ON_TIME", "--query-date", "not-a-date"},
	} {
		caller := &agoalCoverageCaller{}
		if err := runAgoalCoverage(t, ReportSubmitDetail, caller, args...); err == nil {
			t.Fatalf("invalid submission args %v were accepted", args)
		}
		if len(caller.calls) != 0 {
			t.Fatalf("invalid submission args %v called MCP: %#v", args, caller.calls)
		}
	}
}

func TestCrossPlatformCoverageAgoalReviewedInventory(t *testing.T) {
	total := 0
	public := 0
	unavailable := 0
	for _, item := range shortcut.All() {
		if item.Service != productAgoal {
			continue
		}
		total++
		if item.Availability == shortcut.AvailabilityUnavailable {
			unavailable++
			if !item.Hidden || shortcut.InPublicCatalog(item.Service, item.Command) {
				t.Errorf("unavailable %s must remain hidden/non-public", item.Command)
			}
			continue
		}
		if shortcut.InPublicCatalog(item.Service, item.Command) {
			public++
			if item.Hidden || item.Availability != shortcut.AvailabilityAvailable {
				t.Errorf("public %s visibility/availability = %v/%q", item.Command, item.Hidden, item.Availability)
			}
			if item.OutputRollout != output.RolloutUnifiedActive {
				t.Errorf("public %s rollout = %q", item.Command, item.OutputRollout)
			}
			if item.Contract.Result == nil || item.Contract.Interface == nil || strings.TrimSpace(item.Contract.Description) == "" {
				t.Errorf("public %s has incomplete Contract/Result", item.Command)
			}
			if item.Safety.Effect == "" || item.Safety.Risk == "" || item.Safety.Confirmation == "" || item.Safety.Idempotency == "" {
				t.Errorf("public %s has incomplete Safety", item.Command)
			}
		}
	}
	if total != 16 || public != 5 || unavailable != 11 {
		t.Fatalf("agoal inventory total/public/unavailable = %d/%d/%d, want 16/5/11", total, public, unavailable)
	}
}

func TestCrossPlatformCoverageAgoalUnavailableCommandsMakeZeroCalls(t *testing.T) {
	for _, spec := range unavailableAgoalSpecs {
		declaration, found := agoalRegistered(spec.command)
		if !found {
			t.Fatalf("registered unavailable command missing: %s", spec.command)
		}
		args := make([]string, 0)
		for _, flag := range declaration.Flags {
			if !flag.Required {
				continue
			}
			args = append(args, "--"+flag.Name)
			switch flag.Name {
			case "scope-type":
				args = append(args, "PERSONAL")
			case "tracking-period-type":
				args = append(args, "MONTHLY")
			case "submit-state":
				args = append(args, "ON_TIME")
			default:
				if flag.Type != shortcut.FlagBool {
					args = append(args, "fixture")
				}
			}
		}
		caller := &agoalCoverageCaller{}
		err := runAgoalCoverage(t, declaration, caller, args...)
		if err == nil || !strings.Contains(err.Error(), spec.reason) {
			t.Errorf("%s unavailable error = %v", spec.command, err)
		}
		if len(caller.calls) != 0 {
			t.Errorf("%s unavailable command called MCP: %#v", spec.command, caller.calls)
		}
	}
}

func TestCrossPlatformCoverageAgoalC0002ContractGetUnavailable(t *testing.T) {
	const command = "+contract-get"
	const refusal = "raw 对不存在 contractId 返回 null 且无 success 终态，列表又无非空 fixture，无法绑定稳定身份"
	declaration, found := agoalRegistered(command)
	if !found {
		t.Fatal("C0002 shortcut is missing")
	}
	if declaration.Availability != shortcut.AvailabilityUnavailable || shortcut.InPublicCatalog(productAgoal, command) {
		t.Fatal("C0002 must remain unavailable and excluded from the public catalog")
	}

	cases := []struct {
		name   string
		args   []string
		dryRun bool
		want   string
	}{
		{name: "known_id", args: []string{"--contract-id", "C"}, want: refusal},
		{name: "missing_object", args: []string{"--contract-id", "MISSING"}, want: refusal},
		{name: "yes", args: []string{"--contract-id", "C", "--yes"}, want: refusal},
		{name: "dry_run", args: []string{"--contract-id", "C", "--dry-run"}, dryRun: true, want: refusal},
		{name: "yes_and_dry_run", args: []string{"--contract-id", "C", "--yes", "--dry-run"}, dryRun: true, want: refusal},
		{name: "missing_required_flag", want: "缺少必填参数 --contract-id"},
		{name: "unknown_flag", args: []string{"--contract-id", "C", "--unknown-c0002"}, want: "unknown flag: --unknown-c0002"},
		{name: "unknown_flag_before_missing_required", args: []string{"--unknown-c0002"}, want: "unknown flag: --unknown-c0002"},
		{name: "atomic_only_flag", args: []string{"--contract-id", "C", "--request-id", "fixture"}, want: "unknown flag: --request-id"},
		{name: "shortcut_help", args: []string{"--help"}},
		{name: "group_help", args: []string{"--help"}},
		{name: "atomic_help", args: []string{"contract", "detail", "--help"}},
		{name: "atomic_dry_run", args: []string{"contract", "detail", "--contract-id", "C", "--request-id", "fixture", "--dry-run"}, dryRun: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			caller := &agoalCoverageCaller{dryRun: tc.dryRun}
			helpers.InitDepsForTest(t, caller)
			var stdout, stderr bytes.Buffer
			helpers.GetFormatter().SetWriters(&stdout, &stderr)
			root := newAgoalCoverageRoot()
			root.SetOut(&stdout)
			root.SetErr(&stderr)
			for _, service := range helpers.NewPublicCommands(nil) {
				if service.Name() == productAgoal {
					root.AddCommand(service)
					leaf := corecmd.New(shortcut.FromShortcut(declaration))
					if !leaf.Hidden {
						t.Fatal("C0002 leaf is visible in Cobra discovery")
					}
					service.AddCommand(leaf)
					break
				}
			}
			args := []string{productAgoal}
			if tc.want != "" || tc.name == "shortcut_help" {
				args = append(args, command)
			}
			root.SetArgs(append(args, tc.args...))
			executed, err := corecmd.ExecuteCForTest(root)
			if len(caller.calls) != 0 {
				t.Fatalf("MCP calls = %#v, want zero reads and writes", caller.calls)
			}
			if tc.want != "" {
				var typed *apperrors.Error
				if !errors.As(err, &typed) || typed.Category != apperrors.CategoryValidation ||
					apperrors.ExitCode(err) != 3 || !strings.Contains(err.Error(), tc.want) {
					t.Fatalf("error = %v, want validation/3 containing %q", err, tc.want)
				}
				if tc.want != refusal && strings.Contains(err.Error(), refusal) {
					t.Fatalf("leaf refusal masked the first error: %v", err)
				}
				if _, stored, emitErr := output.EmitStoredResult(executed); stored || emitErr != nil {
					t.Fatalf("unexpected stored result: stored=%v, error=%v", stored, emitErr)
				}
				if stdout.Len() != 0 || stderr.Len() != 0 {
					t.Fatalf("unexpected output before error rendering: stdout=%q stderr=%q", &stdout, &stderr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			help := stdout.String()
			switch tc.name {
			case "shortcut_help":
				if !strings.Contains(help, command) || !strings.Contains(help, "--contract-id") || strings.Contains(help, "--request-id") {
					t.Fatalf("unexpected shortcut help: %s", help)
				}
			case "group_help":
				if strings.Contains(help, command) || !strings.Contains(help, "contract") {
					t.Fatalf("unexpected Agoal help: %s", help)
				}
			case "atomic_help":
				if executed.CommandPath() != "dws agoal contract detail" ||
					!strings.Contains(help, "--request-id") || !strings.Contains(help, "--contract-id") {
					t.Fatalf("unexpected atomic route or help: %s", help)
				}
			case "atomic_dry_run":
				var preview struct {
					DryRun    bool              `json:"dry_run"`
					Executed  bool              `json:"executed"`
					Tool      string            `json:"tool"`
					Arguments map[string]string `json:"arguments"`
				}
				if err := json.Unmarshal(stdout.Bytes(), &preview); err != nil {
					t.Fatalf("decode atomic dry-run preview: %v", err)
				}
				if !preview.DryRun || preview.Executed || preview.Tool != "get_op_contract_detail" ||
					preview.Arguments["contractId"] != "C" || preview.Arguments["requestId"] != "fixture" {
					t.Fatalf("unexpected atomic preview: %+v", preview)
				}
			}
		})
	}
}
