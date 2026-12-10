// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0

package agoal

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/helpers"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/shortcut"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/testseam"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/pkg/edition"
	"github.com/spf13/cobra"
)

// Keep the command execution and page reader from d7ce82a80 as a test
// baseline for the extraction. Both versions use Cobra and the mock MCP transport.
func agoalLegacyPaginationShortcut(declaration shortcut.Shortcut) shortcut.Shortcut {
	declaration.Execute = func(rt *shortcut.RuntimeContext) error {
		wantPage, wantSize := rt.Int("page"), rt.Int("page-size")
		baseParams := map[string]any{
			"templateId": rt.Str("template-id"), "submitState": strings.ToUpper(rt.Str("submit-state")),
		}
		if rt.Changed("query-date") {
			// Validate has already accepted this exact immutable Cobra value.
			queryDate, _ := normalizeAgoalQueryDate(rt.Str("query-date"))
			baseParams["queryDate"] = queryDate
		}
		keyword := strings.TrimSpace(rt.Str("keyword"))
		if keyword == "" {
			items, total, err := readAgoalSubmissionPageBeforePageFacts(rt, baseParams, wantPage, wantSize)
			if err != nil {
				return err
			}
			return rt.Output(map[string]any{"count": len(items), "submissions": items, "page": wantPage, "pageSize": wantSize, "totalCount": total})
		}
		all, err := readAllAgoalSubmissionsBeforePageFacts(rt, baseParams)
		if err != nil {
			return err
		}
		filtered := filterAgoalSubmissions(all, keyword)
		start := len(filtered)
		pageOffset := wantPage - 1
		if pageOffset <= len(filtered)/wantSize {
			start = pageOffset * wantSize
		}
		end := start + wantSize
		if end > len(filtered) {
			end = len(filtered)
		}
		items := filtered[start:end]
		return rt.Output(map[string]any{"count": len(items), "submissions": items, "page": wantPage, "pageSize": wantSize, "totalCount": len(filtered)})
	}
	return declaration
}

func readAgoalSubmissionPageBeforePageFacts(rt *shortcut.RuntimeContext, baseParams map[string]any, page, pageSize int) ([]map[string]any, int, error) {
	params := make(map[string]any, len(baseParams)+2)
	for key, value := range baseParams {
		params[key] = value
	}
	params["page"] = page
	params["pageSize"] = pageSize
	raw, err := rt.CallMCPData(productAgoal, "get_submit_detail", params)
	if err != nil {
		return nil, 0, err
	}
	if _, err := requireAgoalSuccess(raw, "agoal/get_submit_detail"); err != nil {
		return nil, 0, err
	}
	content, ok := raw["content"].(map[string]any)
	if !ok {
		return nil, 0, agoalResponseError("agoal/get_submit_detail", "malformed_business_result", "成功响应 content 不是分页对象")
	}
	items, err := requireAgoalSubmissionList(content["result"])
	if err != nil {
		return nil, 0, err
	}
	gotPage, pageOK := agoalNonNegativeInt(content["page"])
	gotSize, sizeOK := agoalNonNegativeInt(content["pageSize"])
	total, totalOK := agoalNonNegativeInt(content["totalCount"])
	if !pageOK || !sizeOK || !totalOK {
		return nil, 0, agoalResponseError("agoal/get_submit_detail", "malformed_pagination", "分页响应缺少非负整数 page/pageSize/totalCount")
	}
	if gotPage != page || gotSize != pageSize {
		return nil, 0, agoalResponseError("agoal/get_submit_detail", "pagination_mismatch", "服务端分页回显与请求不一致")
	}
	if total < len(items) {
		return nil, 0, agoalResponseError("agoal/get_submit_detail", "impossible_total", "totalCount 小于当前页记录数")
	}
	return items, total, nil
}

func readAllAgoalSubmissionsBeforePageFacts(rt *shortcut.RuntimeContext, baseParams map[string]any) ([]map[string]any, error) {
	all := make([]map[string]any, 0)
	seen := map[string]bool{}
	wantTotal := -1
	for page := 1; page <= agoalSubmissionMaxPages; page++ {
		items, total, err := readAgoalSubmissionPageBeforePageFacts(rt, baseParams, page, agoalSubmissionReadPageSize)
		if err != nil {
			return nil, err
		}
		if wantTotal < 0 {
			wantTotal = total
		} else if total != wantTotal {
			return nil, agoalResponseError("agoal/get_submit_detail", "pagination_total_changed", "分页遍历期间 totalCount 发生变化")
		}
		for _, item := range items {
			identity := agoalSubmissionIdentity(item)
			if seen[identity] {
				return nil, agoalResponseError("agoal/get_submit_detail", "pagination_duplicate", "分页遍历出现重复人员提交身份")
			}
			seen[identity] = true
			all = append(all, item)
		}
		if len(all) == wantTotal {
			return all, nil
		}
		if len(items) == 0 {
			return nil, agoalResponseError("agoal/get_submit_detail", "pagination_stall", "尚有记录时服务返回空页，分页无法推进")
		}
	}
	return nil, agoalResponseError("agoal/get_submit_detail", "readback_page_limit", "人员提交详情超过有界分页上限")
}

func agoalPageFactsReviewPage(page, size, total int, items ...any) map[string]any {
	if items == nil {
		items = []any{}
	}
	return map[string]any{"success": true, "content": map[string]any{
		"page": page, "pageSize": size, "totalCount": total, "result": items,
	}}
}

func agoalPageFactsReviewItem(id string, name any) map[string]any {
	return map[string]any{"reportId": "report-" + id, "user": map[string]any{
		"dingUserId": id, "name": name, "mobile": "synthetic-private-value",
	}}
}

type agoalPageFactsReviewCaller struct {
	agoalCoverageCaller
	cancelAfterFirst context.CancelFunc
}

func (c *agoalPageFactsReviewCaller) CallTool(ctx context.Context, product, tool string, params map[string]any) (*edition.ToolResult, error) {
	if err := ctx.Err(); err != nil {
		c.calls = append(c.calls, agoalCoverageCall{tool: tool, params: params})
		return nil, err
	}
	result, err := c.agoalCoverageCaller.CallTool(ctx, product, tool, params)
	if c.cancelAfterFirst != nil && len(c.calls) == 1 {
		c.cancelAfterFirst()
	}
	return result, err
}

func agoalPageFactsReviewRoot(declaration shortcut.Shortcut, args []string, stdout, stderr io.Writer) *cobra.Command {
	root := &cobra.Command{Use: "dws", SilenceErrors: true, SilenceUsage: true}
	root.PersistentFlags().Bool("yes", false, "")
	root.PersistentFlags().Bool("dry-run", false, "")
	root.PersistentFlags().String("format", "json", "")
	service := &cobra.Command{Use: productAgoal}
	service.AddCommand(corecmd.New(shortcut.FromShortcut(declaration)))
	root.AddCommand(service)
	root.SetOut(stdout)
	root.SetErr(stderr)
	root.SetIn(strings.NewReader(""))
	root.SetArgs(append([]string{productAgoal, declaration.Command, "--template-id", "template", "--submit-state", "ON_TIME"}, args...))
	return root
}

func runAgoalPageFactsReview(t *testing.T, declaration shortcut.Shortcut, responses []map[string]any, args []string, cancelAfterFirst bool) (string, string, int, []agoalCoverageCall, error) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	caller := &agoalPageFactsReviewCaller{agoalCoverageCaller: agoalCoverageCaller{responses: map[string][]map[string]any{"get_submit_detail": responses}}}
	if cancelAfterFirst {
		caller.cancelAfterFirst = cancel
	}
	helpers.InitDepsForTest(t, caller)
	var stdout, stderr bytes.Buffer
	root := agoalPageFactsReviewRoot(declaration, args, &stdout, &stderr)
	executed, err := corecmd.ExecuteContextCForTest(root, ctx)
	code, emitted, emitErr := output.EmitStoredResult(executed)
	if err != nil && !emitted && emitErr == nil {
		// Use the real unified emitter. Compare original errors independently
		// because this harness does not run the process-level error mapper.
		info := &output.ErrorInfo{Type: "internal", Message: err.Error(), ExitCode: apperrors.ExitCode(err)}
		var typed *apperrors.Error
		if errors.As(err, &typed) {
			info.Type = string(typed.Category)
			info.Subtype = typed.Reason
			info.Operation = typed.Operation
			info.Origin = typed.Origin
			info.Stage = typed.FailureStage
			info.ExecutionStarted = typed.ExecutionStarted
		}
		code, emitErr = output.EmitResult(executed, output.FailureWithExitCode(info, info.ExitCode))
		emitted = emitErr == nil
	}
	wantCode := 0
	if err != nil {
		wantCode = apperrors.ExitCode(err)
	}
	if emitErr != nil || !emitted || code != wantCode {
		t.Fatalf("emit unified result: exit=%d emitted=%t error=%v execution=%v", code, emitted, emitErr, err)
	}
	return stdout.String(), stderr.String(), code, caller.calls, err
}

func TestCrossPlatformCoverageAgoalSubmissionPageFactsCompatibility(t *testing.T) {
	baseline, ok := agoalRegistered(ReportSubmitDetail.Command)
	if !ok {
		t.Fatal("report submission shortcut is missing")
	}
	first := agoalPageFactsReviewItem("1", "HIT")
	second := agoalPageFactsReviewItem("2", "Hit")
	third := agoalPageFactsReviewItem("3", "hit")
	fourth := agoalPageFactsReviewItem("4", "late hit")
	unmatched := agoalPageFactsReviewItem("5", 42)
	pages := []map[string]any{
		agoalPageFactsReviewPage(1, 100, 5, first, second),
		agoalPageFactsReviewPage(2, 100, 5, unmatched, third),
		agoalPageFactsReviewPage(3, 100, 5, fourth),
	}
	limited := make([]map[string]any, 0, agoalSubmissionMaxPages)
	for page := 1; page <= agoalSubmissionMaxPages; page++ {
		limited = append(limited, agoalPageFactsReviewPage(page, 100, agoalSubmissionMaxPages+1, agoalPageFactsReviewItem(fmt.Sprint(page), "hit")))
	}
	fallback := map[string]any{"user": map[string]any{"id": "fallback", "name": "other"}}
	malformedTotal := func(value any) map[string]any {
		response := agoalPageFactsReviewPage(2, 100, 5, third)
		response["content"].(map[string]any)["totalCount"] = value
		return response
	}
	allHits := []map[string]any{agoalPageFactsReviewPage(1, 100, 4, first, second), agoalPageFactsReviewPage(2, 100, 4, third, fourth)}
	for _, tc := range []struct {
		name      string
		args      []string
		responses []map[string]any
		calls     int
		wantError bool
		reason    string
	}{
		{"blank", []string{"--keyword", "  ", "--page", "3", "--page-size", "7"}, []map[string]any{agoalPageFactsReviewPage(3, 7, 8, first)}, 1, false, ""},
		{"cross page", []string{"--keyword", " HiT ", "--page", "2", "--page-size", "2", "--query-date", "2026-11-29T18:00:00Z"}, pages, 3, false, ""},
		{"zero hits", []string{"--keyword", "absent"}, pages, 3, false, ""},
		{"last page only", []string{"--keyword", "late"}, pages, 3, false, ""},
		{"extreme page", []string{"--keyword", "hit", "--page", fmt.Sprint(math.MaxInt), "--page-size", "100"}, pages, 3, false, ""},
		{"duplicate", []string{"--keyword", "absent"}, []map[string]any{pages[0], agoalPageFactsReviewPage(2, 100, 5, first)}, 2, true, "pagination_duplicate"},
		{"changed total before duplicate", []string{"--keyword", "hit"}, []map[string]any{pages[0], agoalPageFactsReviewPage(2, 100, 6, first)}, 2, true, "pagination_total_changed"},
		{"page limit after target filled", []string{"--keyword", "hit", "--page-size", "1"}, limited, agoalSubmissionMaxPages, true, "readback_page_limit"},
		{"stall", []string{"--keyword", "hit"}, []map[string]any{pages[0], agoalPageFactsReviewPage(2, 100, 5)}, 2, true, "pagination_stall"},
		{"invalid identity before page echo", []string{"--keyword", "hit"}, []map[string]any{pages[0], agoalPageFactsReviewPage(9, 100, 5, map[string]any{"user": map[string]any{"name": "other"}})}, 2, true, "missing_item_id"},
		{"error after target filled", []string{"--keyword", "hit", "--page-size", "1"}, []map[string]any{pages[0], pages[1], {"success": false}}, 3, true, ""},
		{"absent keyword", []string{"--page", "3", "--page-size", "7"}, []map[string]any{agoalPageFactsReviewPage(3, 7, 8, first)}, 1, false, ""},
		{"100 percent", []string{"--keyword", "hit", "--page", "2", "--page-size", "2"}, allHits, 2, false, ""},
		{"date only", []string{"--query-date", "2026-11-30"}, []map[string]any{agoalPageFactsReviewPage(1, 20, 1, first)}, 1, false, ""},
		{"missing timezone database", []string{"--keyword", "hit", "--query-date", "2026-11-29T18:00:00Z"}, pages, 3, false, ""},
		{"canceled after page one", []string{"--keyword", "hit", "--page-size", "1"}, pages, 2, true, ""},
		{"user identity fallback duplicate", []string{"--keyword", "hit"}, []map[string]any{agoalPageFactsReviewPage(1, 100, 5, fallback), agoalPageFactsReviewPage(2, 100, 5, fallback)}, 2, true, "pagination_duplicate"},
		{"negative total", []string{"--keyword", "hit"}, []map[string]any{pages[0], malformedTotal(-1)}, 2, true, "malformed_pagination"},
		{"fractional total", []string{"--keyword", "hit"}, []map[string]any{pages[0], malformedTotal(1.5)}, 2, true, "malformed_pagination"},
		{"string total", []string{"--keyword", "hit"}, []map[string]any{pages[0], malformedTotal("5")}, 2, true, "malformed_pagination"},
		{"numeric before echo and total", nil, []map[string]any{{
			"success": true, "content": map[string]any{"page": "2", "pageSize": 5, "totalCount": 0, "result": []any{first}},
		}}, 1, true, "malformed_pagination"},
		{"echo before total", nil, []map[string]any{agoalPageFactsReviewPage(2, 20, 0, first)}, 1, true, "pagination_mismatch"},
		{"full array before numeric", nil, []map[string]any{{
			"success": true, "content": map[string]any{"page": "2", "pageSize": 5, "totalCount": 0, "result": []any{first, map[string]any{"user": map[string]any{"name": "other"}}}},
		}}, 1, true, "missing_item_id"},
		{"total smaller than page", []string{"--keyword", "hit"}, []map[string]any{pages[0], malformedTotal(0)}, 2, true, "impossible_total"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.name == "missing timezone database" {
				testseam.Swap(t, &agoalLoadLocation, func(string) (*time.Location, error) { return nil, errors.New("missing zoneinfo") })
			}
			canceled := tc.name == "canceled after page one"
			oldOutput, oldStderr, oldCode, oldCalls, oldErr := runAgoalPageFactsReview(t, agoalLegacyPaginationShortcut(baseline), tc.responses, tc.args, canceled)
			newOutput, newStderr, newCode, newCalls, newErr := runAgoalPageFactsReview(t, baseline, tc.responses, tc.args, canceled)
			if (oldErr != nil) != tc.wantError || (newErr != nil) != tc.wantError {
				t.Fatalf("old error = %v, shared error = %v, want error = %t", oldErr, newErr, tc.wantError)
			}
			var oldAPI, newAPI *apperrors.Error
			oldStructured := errors.As(oldErr, &oldAPI)
			newStructured := errors.As(newErr, &newAPI)
			if fmt.Sprint(oldErr) != fmt.Sprint(newErr) || oldStructured != newStructured ||
				!reflect.DeepEqual(oldAPI, newAPI) || (oldErr != nil && apperrors.ExitCode(oldErr) != apperrors.ExitCode(newErr)) {
				t.Fatalf("old error = %#v, shared error = %#v", oldErr, newErr)
			}
			if len(oldCalls) != tc.calls || !reflect.DeepEqual(oldCalls, newCalls) {
				t.Fatalf("old calls = %#v, shared calls = %#v, want %d calls", oldCalls, newCalls, tc.calls)
			}
			if oldCode != newCode || oldStderr != newStderr || strings.Contains(newStderr, "synthetic-private-value") {
				t.Fatalf("legacy stderr/exit = %q/%d, shared = %q/%d", oldStderr, oldCode, newStderr, newCode)
			}
			if tc.wantError {
				var failure output.Envelope
				if oldOutput != newOutput || newStderr != "" || json.Unmarshal([]byte(newOutput), &failure) != nil || failure.OK || failure.Error == nil || failure.Error.ExitCode != newCode || newCode == 0 {
					t.Fatalf("unexpected failure streams: stdout=%q stderr=%q exit=%d", newOutput, newStderr, newCode)
				}
				if tc.reason != "" && failure.Error.Subtype != tc.reason {
					t.Fatalf("first failure reason = %q, want %q", failure.Error.Subtype, tc.reason)
				}
				if canceled && !errors.Is(newErr, context.Canceled) {
					t.Fatalf("cancellation cause was lost: %v", newErr)
				}
				return
			}
			for index, call := range newCalls {
				if call.tool != "get_submit_detail" {
					t.Fatalf("unexpected tool: %s", call.tool)
				}
				if tc.name == "cross page" && (call.params["page"] != index+1 || call.params["pageSize"] != 100) {
					t.Fatalf("wrong scan request: %#v", call.params)
				}
				if (tc.name == "blank" || tc.name == "absent keyword") && (call.params["page"] != 3 || call.params["pageSize"] != 7) {
					t.Fatalf("wrong single-page request: %#v", call.params)
				}
				gotDate, hasDate := call.params["queryDate"]
				wantsDate := tc.name == "cross page" || tc.name == "date only" || tc.name == "missing timezone database"
				if hasDate != wantsDate || (hasDate && gotDate != "2026-11-30") {
					t.Fatalf("queryDate = %v (present=%t), want date present=%t", gotDate, hasDate, wantsDate)
				}
			}
			var oldResult, newResult struct {
				OK      bool
				Outcome string
				Data    map[string]any
			}
			oldDecode := json.Unmarshal([]byte(oldOutput), &oldResult)
			newDecode := json.Unmarshal([]byte(newOutput), &newResult)
			if oldDecode != nil || newDecode != nil || !newResult.OK || newResult.Outcome != "success" || newResult.Data == nil ||
				!reflect.DeepEqual(oldResult, newResult) || strings.Contains(newOutput, "synthetic-private-value") {
				t.Fatalf("old output = %q, shared output = %q", oldOutput, newOutput)
			}
			if tc.name == "cross page" || tc.name == "100 percent" {
				items, ok := newResult.Data["submissions"].([]any)
				if !ok || len(items) != 2 || newResult.Data["totalCount"] != float64(4) {
					t.Fatalf("unexpected match window: %#v", newResult.Data)
				}
				for i, want := range []string{"report-3", "report-4"} {
					item, ok := items[i].(map[string]any)
					if !ok || item["reportId"] != want {
						t.Fatalf("submission %d = %#v, want %s", i, items[i], want)
					}
				}
			}
			if tc.name == "zero hits" || tc.name == "extreme page" {
				items, ok := newResult.Data["submissions"].([]any)
				if !ok || len(items) != 0 {
					t.Fatalf("expected empty JSON array, got %#v", newResult.Data["submissions"])
				}
			}
		})
	}
}
