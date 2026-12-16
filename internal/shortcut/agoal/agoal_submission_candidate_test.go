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
	"runtime"
	"runtime/metrics"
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

// collectAgoalSubmissionCandidate is the C0008 keyword-path candidate. The
// reader supplies current-page projections through the production validator.
func collectAgoalSubmissionCandidate(read func(int) ([]map[string]any, int, error), keyword string, page, size int) ([]map[string]any, int, error) {
	keyword = strings.ToLower(strings.TrimSpace(keyword))
	selected := make([]map[string]any, 0)
	seen := make(map[string]bool)
	wantTotal, collected, matched := -1, 0, 0
	for index := 1; index <= agoalSubmissionMaxPages; index++ {
		items, total, err := read(index)
		if err != nil {
			return nil, 0, err
		}
		if wantTotal < 0 {
			wantTotal = total
		} else if total != wantTotal {
			return nil, 0, agoalResponseError("agoal/get_submit_detail", "pagination_total_changed", "分页遍历期间 totalCount 发生变化")
		}
		for _, item := range items {
			identity := agoalSubmissionIdentity(item)
			if seen[identity] {
				return nil, 0, agoalResponseError("agoal/get_submit_detail", "pagination_duplicate", "分页遍历出现重复人员提交身份")
			}
			seen[identity] = true
			collected++
			user, _ := item["user"].(map[string]any)
			if strings.Contains(strings.ToLower(agoalFirstString(user, "name")), keyword) {
				if matched/size == page-1 {
					selected = append(selected, item)
				}
				matched++
			}
		}
		if collected == wantTotal {
			return selected, matched, nil
		}
		if len(items) == 0 {
			return nil, 0, agoalResponseError("agoal/get_submit_detail", "pagination_stall", "尚有记录时服务返回空页，分页无法推进")
		}
	}
	return nil, 0, agoalResponseError("agoal/get_submit_detail", "readback_page_limit", "人员提交详情超过有界分页上限")
}

func agoalSubmissionCandidateShortcut(baseline shortcut.Shortcut) shortcut.Shortcut {
	candidate := baseline
	candidate.Execute = func(rt *shortcut.RuntimeContext) error {
		keyword := strings.TrimSpace(rt.Str("keyword"))
		if keyword == "" {
			return baseline.Execute(rt)
		}
		page, size := rt.Int("page"), rt.Int("page-size")
		params := map[string]any{"templateId": rt.Str("template-id"), "submitState": strings.ToUpper(rt.Str("submit-state"))}
		if rt.Changed("query-date") {
			params["queryDate"], _ = normalizeAgoalQueryDate(rt.Str("query-date"))
		}
		items, matched, err := collectAgoalSubmissionCandidate(func(index int) ([]map[string]any, int, error) {
			return readAgoalSubmissionPage(rt, params, index, agoalSubmissionReadPageSize)
		}, keyword, page, size)
		if err != nil {
			return err
		}
		return rt.Output(map[string]any{"count": len(items), "submissions": items, "page": page, "pageSize": size, "totalCount": matched})
	}
	return candidate
}

func agoalSubmissionReviewPage(page, size, total int, items ...any) map[string]any {
	if items == nil {
		items = []any{}
	}
	return map[string]any{"success": true, "content": map[string]any{
		"page": page, "pageSize": size, "totalCount": total, "result": items,
	}}
}

func agoalSubmissionReviewItem(id string, name any) map[string]any {
	return map[string]any{"reportId": "report-" + id, "user": map[string]any{
		"dingUserId": id, "name": name, "mobile": "synthetic-private-value",
	}}
}

type agoalSubmissionReviewCaller struct {
	agoalCoverageCaller
	cancelAfterFirst context.CancelFunc
}

func (c *agoalSubmissionReviewCaller) CallTool(ctx context.Context, product, tool string, params map[string]any) (*edition.ToolResult, error) {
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

func agoalSubmissionReviewRoot(declaration shortcut.Shortcut, args []string, stdout, stderr io.Writer) *cobra.Command {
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

func runAgoalSubmissionReview(t *testing.T, declaration shortcut.Shortcut, responses []map[string]any, args []string, cancelAfterFirst bool) (string, string, int, []agoalCoverageCall, error) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	caller := &agoalSubmissionReviewCaller{agoalCoverageCaller: agoalCoverageCaller{responses: map[string][]map[string]any{"get_submit_detail": responses}}}
	if cancelAfterFirst {
		caller.cancelAfterFirst = cancel
	}
	helpers.InitDepsForTest(t, caller)
	var stdout, stderr bytes.Buffer
	root := agoalSubmissionReviewRoot(declaration, args, &stdout, &stderr)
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

func TestCrossPlatformCoverageAgoalSubmissionKeywordCandidate(t *testing.T) {
	baseline, ok := agoalRegistered(ReportSubmitDetail.Command)
	if !ok {
		t.Fatal("report submission shortcut is missing")
	}
	first := agoalSubmissionReviewItem("1", "HIT")
	second := agoalSubmissionReviewItem("2", "Hit")
	third := agoalSubmissionReviewItem("3", "hit")
	fourth := agoalSubmissionReviewItem("4", "late hit")
	unmatched := agoalSubmissionReviewItem("5", 42)
	pages := []map[string]any{
		agoalSubmissionReviewPage(1, 100, 5, first, second),
		agoalSubmissionReviewPage(2, 100, 5, unmatched, third),
		agoalSubmissionReviewPage(3, 100, 5, fourth),
	}
	limited := make([]map[string]any, 0, agoalSubmissionMaxPages)
	for page := 1; page <= agoalSubmissionMaxPages; page++ {
		limited = append(limited, agoalSubmissionReviewPage(page, 100, agoalSubmissionMaxPages+1, agoalSubmissionReviewItem(fmt.Sprint(page), "hit")))
	}
	fallback := map[string]any{"user": map[string]any{"id": "fallback", "name": "other"}}
	malformedTotal := func(value any) map[string]any {
		response := agoalSubmissionReviewPage(2, 100, 5, third)
		response["content"].(map[string]any)["totalCount"] = value
		return response
	}
	allHits := []map[string]any{agoalSubmissionReviewPage(1, 100, 4, first, second), agoalSubmissionReviewPage(2, 100, 4, third, fourth)}
	for _, tc := range []struct {
		name      string
		args      []string
		responses []map[string]any
		calls     int
		wantError bool
		reason    string
	}{
		{"blank", []string{"--keyword", "  ", "--page", "3", "--page-size", "7"}, []map[string]any{agoalSubmissionReviewPage(3, 7, 8, first)}, 1, false, ""},
		{"cross page", []string{"--keyword", " HiT ", "--page", "2", "--page-size", "2", "--query-date", "2026-11-29T18:00:00Z"}, pages, 3, false, ""},
		{"zero hits", []string{"--keyword", "absent"}, pages, 3, false, ""},
		{"last page only", []string{"--keyword", "late"}, pages, 3, false, ""},
		{"extreme page", []string{"--keyword", "hit", "--page", fmt.Sprint(math.MaxInt), "--page-size", "100"}, pages, 3, false, ""},
		{"duplicate", []string{"--keyword", "absent"}, []map[string]any{pages[0], agoalSubmissionReviewPage(2, 100, 5, first)}, 2, true, "pagination_duplicate"},
		{"changed total before duplicate", []string{"--keyword", "hit"}, []map[string]any{pages[0], agoalSubmissionReviewPage(2, 100, 6, first)}, 2, true, "pagination_total_changed"},
		{"page limit after target filled", []string{"--keyword", "hit", "--page-size", "1"}, limited, agoalSubmissionMaxPages, true, "readback_page_limit"},
		{"stall", []string{"--keyword", "hit"}, []map[string]any{pages[0], agoalSubmissionReviewPage(2, 100, 5)}, 2, true, "pagination_stall"},
		{"invalid identity before page echo", []string{"--keyword", "hit"}, []map[string]any{pages[0], agoalSubmissionReviewPage(9, 100, 5, map[string]any{"user": map[string]any{"name": "other"}})}, 2, true, "missing_item_id"},
		{"error after target filled", []string{"--keyword", "hit", "--page-size", "1"}, []map[string]any{pages[0], pages[1], {"success": false}}, 3, true, ""},
		{"absent keyword", []string{"--page", "3", "--page-size", "7"}, []map[string]any{agoalSubmissionReviewPage(3, 7, 8, first)}, 1, false, ""},
		{"100 percent", []string{"--keyword", "hit", "--page", "2", "--page-size", "2"}, allHits, 2, false, ""},
		{"date only", []string{"--query-date", "2026-11-30"}, []map[string]any{agoalSubmissionReviewPage(1, 20, 1, first)}, 1, false, ""},
		{"missing timezone database", []string{"--keyword", "hit", "--query-date", "2026-11-29T18:00:00Z"}, pages, 3, false, ""},
		{"canceled after page one", []string{"--keyword", "hit", "--page-size", "1"}, pages, 2, true, ""},
		{"user identity fallback duplicate", []string{"--keyword", "hit"}, []map[string]any{agoalSubmissionReviewPage(1, 100, 5, fallback), agoalSubmissionReviewPage(2, 100, 5, fallback)}, 2, true, "pagination_duplicate"},
		{"negative total", []string{"--keyword", "hit"}, []map[string]any{pages[0], malformedTotal(-1)}, 2, true, "malformed_pagination"},
		{"fractional total", []string{"--keyword", "hit"}, []map[string]any{pages[0], malformedTotal(1.5)}, 2, true, "malformed_pagination"},
		{"string total", []string{"--keyword", "hit"}, []map[string]any{pages[0], malformedTotal("5")}, 2, true, "malformed_pagination"},
		{"total smaller than page", []string{"--keyword", "hit"}, []map[string]any{pages[0], malformedTotal(0)}, 2, true, "impossible_total"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.name == "missing timezone database" {
				testseam.Swap(t, &agoalLoadLocation, func(string) (*time.Location, error) { return nil, errors.New("missing zoneinfo") })
			}
			canceled := tc.name == "canceled after page one"
			oldOutput, oldStderr, oldCode, oldCalls, oldErr := runAgoalSubmissionReview(t, baseline, tc.responses, tc.args, canceled)
			newOutput, newStderr, newCode, newCalls, newErr := runAgoalSubmissionReview(t, agoalSubmissionCandidateShortcut(baseline), tc.responses, tc.args, canceled)
			if (oldErr != nil) != tc.wantError || (newErr != nil) != tc.wantError {
				t.Fatalf("old error = %v, candidate error = %v, want error = %t", oldErr, newErr, tc.wantError)
			}
			var oldAPI, newAPI *apperrors.Error
			oldStructured := errors.As(oldErr, &oldAPI)
			newStructured := errors.As(newErr, &newAPI)
			if fmt.Sprint(oldErr) != fmt.Sprint(newErr) || oldStructured != newStructured ||
				!reflect.DeepEqual(oldAPI, newAPI) || (oldErr != nil && apperrors.ExitCode(oldErr) != apperrors.ExitCode(newErr)) {
				t.Fatalf("old error = %#v, candidate error = %#v", oldErr, newErr)
			}
			if len(oldCalls) != tc.calls || !reflect.DeepEqual(oldCalls, newCalls) {
				t.Fatalf("old calls = %#v, candidate calls = %#v, want %d calls", oldCalls, newCalls, tc.calls)
			}
			if oldCode != newCode || oldStderr != newStderr || strings.Contains(newStderr, "synthetic-private-value") {
				t.Fatalf("legacy stderr/exit = %q/%d, candidate = %q/%d", oldStderr, oldCode, newStderr, newCode)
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
				t.Fatalf("old output = %q, candidate output = %q", oldOutput, newOutput)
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

// Scripted replies are immutable. Each invocation decodes fresh pages via
// the production MCP parser and validator before aggregation and rendering.
type agoalSubmissionBenchmarkCaller struct {
	agoalCoverageCaller
	replies   []string
	callsMade int
	sample    func()
}

func (c *agoalSubmissionBenchmarkCaller) CallTool(_ context.Context, _, _ string, params map[string]any) (*edition.ToolResult, error) {
	if c.sample != nil {
		c.sample()
	}
	c.callsMade++
	page := params["page"].(int)
	return &edition.ToolResult{Content: []edition.ContentBlock{{Type: "text", Text: c.replies[page-1]}}}, nil
}

func BenchmarkAgoalSubmissionKeywordScan(b *testing.B) {
	const size = 20
	legacy, ok := agoalRegistered(ReportSubmitDetail.Command)
	if !ok {
		b.Fatal("report submission shortcut is missing")
	}
	candidate := agoalSubmissionCandidateShortcut(legacy)
	for _, pages := range []int{1, 5, 20} {
		for _, hitPercent := range []int{0, 10, 100} {
			total := pages * agoalSubmissionReadPageSize
			replies := make([]string, pages)
			for page := range replies {
				items := make([]any, agoalSubmissionReadPageSize)
				for i := range items {
					name := "Another Person"
					if i < hitPercent {
						name = "Hit Person"
					}
					items[i] = agoalSubmissionReviewItem(fmt.Sprint(page*agoalSubmissionReadPageSize+i), name)
				}
				reply, err := json.Marshal(agoalSubmissionReviewPage(page+1, agoalSubmissionReadPageSize, total, items...))
				if err != nil {
					b.Fatal(err)
				}
				replies[page] = string(reply)
			}
			last := max(1, (total*hitPercent/100+size-1)/size)
			prefix := fmt.Sprintf("pages=%d/hit=%d", pages, hitPercent)
			benchmarkAgoalSubmissionPair(b, prefix+"/first", legacy, candidate, replies, "hit", 1, size)
			if last > 1 {
				benchmarkAgoalSubmissionPair(b, prefix+"/last", legacy, candidate, replies, "hit", last, size)
			}
			if pages == 1 && hitPercent == 0 {
				benchmarkAgoalSubmissionPair(b, "blank", legacy, candidate, replies, "  ", 1, agoalSubmissionReadPageSize)
				benchmarkAgoalSubmissionPair(b, "absent", legacy, candidate, replies, "", 1, agoalSubmissionReadPageSize)
			}
		}
	}
}

type agoalSubmissionSampleWriter struct{ sample func() }

func (w agoalSubmissionSampleWriter) Write(data []byte) (int, error) {
	w.sample()
	return len(data), nil
}

// Linux admission sets this sampler to process user plus system CPU time.
var agoalSubmissionProcessCPU func() (time.Duration, error)

func benchmarkAgoalSubmissionPair(b *testing.B, name string, legacy, candidate shortcut.Shortcut, replies []string, keyword string, page, size int) {
	for _, variant := range []struct {
		name        string
		declaration shortcut.Shortcut
	}{{"legacy", legacy}, {"candidate", candidate}} {
		b.Run(name+"/"+variant.name, func(b *testing.B) {
			args := []string{"--page", fmt.Sprint(page), "--page-size", fmt.Sprint(size)}
			if keyword != "" {
				args = append(args, "--keyword", keyword)
			}
			caller := &agoalSubmissionBenchmarkCaller{replies: replies}
			helpers.InitDepsForTest(b, caller)
			run := func(stdout io.Writer) {
				caller.callsMade = 0
				root := agoalSubmissionReviewRoot(variant.declaration, args, stdout, io.Discard)
				executed, err := corecmd.ExecuteCForTest(root)
				if err != nil {
					b.Fatal(err)
				}
				if code, emitted, err := output.EmitStoredResult(executed); err != nil || !emitted || code != 0 || caller.callsMade != len(replies) {
					b.Fatalf("exit=%d emitted=%t error=%v calls=%d (want %d)", code, emitted, err, caller.callsMade, len(replies))
				}
			}
			b.ReportAllocs()
			readCPU := func() time.Duration {
				if agoalSubmissionProcessCPU == nil {
					return 0
				}
				value, err := agoalSubmissionProcessCPU()
				if err != nil {
					b.Fatal(err)
				}
				return value
			}
			beforeCPU := readCPU()
			for b.Loop() {
				run(io.Discard)
			}
			usedCPU := readCPU() - beforeCPU
			if agoalSubmissionProcessCPU != nil {
				b.ReportMetric(float64(usedCPU.Nanoseconds())/float64(b.N), "cpu-ns/op")
			}
			// Keep forced-GC samples out of the timed and allocation measurements.
			samples := []metrics.Sample{{Name: "/gc/heap/live:bytes"}, {Name: "/gc/heap/objects:objects"}}
			readLive := func() (uint64, uint64) {
				runtime.GC()
				metrics.Read(samples)
				return samples[0].Value.Uint64(), samples[1].Value.Uint64()
			}
			baselineBytes, baselineObjects := readLive()
			peakBytes, peakObjects := baselineBytes, baselineObjects
			caller.sample = func() {
				liveBytes, liveObjects := readLive()
				peakBytes = max(peakBytes, liveBytes)
				peakObjects = max(peakObjects, liveObjects)
			}
			run(agoalSubmissionSampleWriter{sample: caller.sample})
			b.ReportMetric(float64(peakBytes-baselineBytes), "peak-live-B")
			b.ReportMetric(float64(peakObjects-baselineObjects), "peak-live-objects")
		})
	}
}
