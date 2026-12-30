// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0

package smart

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/helpers"
)

func TestCrossPlatformCoverageCollabRelatedTasks(t *testing.T) {
	const tool = "todo/get_user_todos_in_current_org"
	const records = `{"success":true,"result":{"todoCards":[{"taskId":"a","finalStatusStage":"DONE"},{"taskId":"b","isDone":false},{"taskId":"b","isDone":true},{"taskId":"c","status":"TODO"}],"hasMore":false}}`
	for _, tc := range []struct {
		status, want string
		count        int
	}{{"done", "true", 1}, {"undone", "false", 2}} {
		c := &calendarSmartTestCaller{steps: map[string][]calendarSmartTestStep{tool: {{text: records}}}}
		data, raw, err := runCalendarSmartCLI(t, c, "todo", "+get-related-tasks", "--status", tc.status)
		if err != nil || data["count"] != float64(tc.count) || c.calls[0].args["todoStatus"] != tc.want || strings.Contains(strings.ReplaceAll(raw, " ", ""), `"taskId":"a"`) != (tc.status == "done") {
			t.Fatalf("%v %v %s", err, c.calls, raw)
		}
	}
	if _, _, err := runCalendarSmartCLI(t, &calendarSmartTestCaller{}, "todo", "+get-related-tasks", "--status", "bad"); err == nil {
		t.Fatal("bad status")
	}
	unknown := &calendarSmartTestCaller{steps: map[string][]calendarSmartTestStep{tool: {{text: `{"success":true,"result":{"todoCards":[{"taskId":"x"}],"hasMore":false}}`}}}}
	if data, _, err := runCalendarSmartCLI(t, unknown, "todo", "+get-related-tasks", "--status", "undone"); err != nil || data["count"] != float64(0) || data["complete"] != false || data["stopReason"] != "bad_items" {
		t.Fatal(data, err)
	}
	malformed := &calendarSmartTestCaller{steps: map[string][]calendarSmartTestStep{tool: {{text: `{"success":true,"result":{}}`}}}}
	if _, _, err := runCalendarSmartCLI(t, malformed, "todo", "+get-related-tasks"); err == nil {
		t.Fatal("malformed todo page")
	}
	unavailable := &calendarSmartTestCaller{steps: map[string][]calendarSmartTestStep{tool: {{err: apperrors.NewAuth("expired")}}}}
	if _, _, err := runCalendarSmartCLI(t, unavailable, "todo", TodoDone.Command, "--task", "review", "--dry-run"); err == nil || len(unavailable.calls) != 1 {
		t.Fatal(err, unavailable.calls)
	}
	for code, cause := range map[int]error{1: apperrors.NewAPI("failed"), 2: apperrors.NewAuth("expired"), 4: &apperrors.PATError{RawJSON: "{}"}} {
		c := &calendarSmartTestCaller{steps: map[string][]calendarSmartTestStep{tool: {{text: strings.Replace(records, "false}}", "true}}", 1)}, {err: cause}}}}
		_, _, err := runCalendarSmartCLI(t, c, "todo", "+get-related-tasks", "--status", "done")
		var f *helpers.PagedReadFailure
		if !errors.As(err, &f) || apperrors.ExitCode(err) != code || f.PartialResult["count"] != 1 {
			t.Fatalf("%d %T %v", code, err, err)
		}
	}
}

func TestCrossPlatformCoverageRelatedTasksLimit(t *testing.T) {
	const tool = "todo/get_user_todos_in_current_org"
	for _, invalid := range []string{"0", "-1", "abc"} {
		c := &calendarSmartTestCaller{}
		_, _, err := runCalendarSmartCLI(t, c, "todo", "+get-related-tasks", "--max-items", invalid)
		if apperrors.ExitCode(err) != 3 || len(c.calls) != 0 {
			t.Fatalf("max-items=%s: err=%v calls=%v", invalid, err, c.calls)
		}
	}

	const first = `{"todoCards":[{"taskId":"x","isDone":true},{"taskId":"a","subject":"same","isDone":false}],"hasMore":true}`
	const last = `{"todoCards":[{"taskId":"a","isDone":false},{"taskId":"b","subject":"same","isDone":false},{"taskId":"c","isDone":false}],"hasMore":false}`
	for _, tc := range []struct {
		limit, stop string
		want        []string
	}{
		{"2", "max_items", []string{"a", "b"}},
		{"3", "complete", []string{"a", "b", "c"}},
	} {
		c := &calendarSmartTestCaller{steps: map[string][]calendarSmartTestStep{tool: {{text: first}, {text: last}}}}
		data, raw, err := runCalendarSmartCLI(t, c, "todo", "+get-related-tasks", "--status", "undone", "--max-items", tc.limit)
		if err != nil || len(c.calls) != 2 || c.calls[0].args["pageSize"] != "20" ||
			data["count"] != float64(len(tc.want)) || data["complete"] != (tc.stop == "complete") || data["stopReason"] != tc.stop {
			t.Fatalf("max-items=%s: err=%v calls=%v result=%s", tc.limit, err, c.calls, raw)
		}
		var ids []string
		for _, task := range data["tasks"].([]any) {
			ids = append(ids, task.(map[string]any)["taskId"].(string))
		}
		if !slices.Equal(ids, tc.want) {
			t.Fatalf("got %v, want %v", ids, tc.want)
		}
	}
}

func TestCrossPlatformCoverageRelatedTasksLimitFetchError(t *testing.T) {
	const tool = "todo/get_user_todos_in_current_org"
	const first = `{"todoCards":[{"taskId":"a"},{"taskId":"b"}],"hasMore":true}`
	for _, limit := range []int{1, 2} {
		cause := apperrors.NewAuth("expired")
		c := &calendarSmartTestCaller{steps: map[string][]calendarSmartTestStep{tool: {{text: first}, {err: cause}}}}
		_, _, err := runCalendarSmartCLI(t, c, "todo", "+get-related-tasks", "--max-items", fmt.Sprint(limit))
		var partial *helpers.PagedReadFailure
		if !errors.As(err, &partial) || !errors.Is(err, cause) || apperrors.ExitCode(err) != 2 || len(c.calls) != 2 {
			t.Fatalf("limit=%d: err=%v calls=%v", limit, err, c.calls)
		}
		data := partial.PartialResult
		tasks, _ := data["tasks"].([]map[string]any)
		if data["complete"] != false || data["stopReason"] != "fetch_error" || data["count"] != limit ||
			len(tasks) != limit || tasks[0]["taskId"] != "a" {
			t.Fatalf("limit=%d: unexpected partial tasks: %v", limit, data)
		}
		warnings, _ := data["warnings"].([]string)
		if len(warnings) == 0 || warnings[0] != "分页未完成（fetch_error）" {
			t.Fatalf("lost fetch warning: %v", warnings)
		}
		if limit == 2 {
			if data["retryCursor"] != "2" || len(warnings) != 1 || tasks[1]["taskId"] != "b" {
				t.Fatalf("uncut page must remain resumable: %v", data)
			}
			continue
		}
		if _, exists := data["retryCursor"]; exists || len(warnings) != 2 ||
			!strings.Contains(warnings[1], "截断") || !strings.Contains(warnings[1], "跳过") {
			t.Fatalf("unsafe continuation or missing truncation warning: %v", data)
		}
	}
}

func TestCrossPlatformCoverageRelatedTasksLimitUnknownStatus(t *testing.T) {
	const tool = "todo/get_user_todos_in_current_org"
	const page = `{"todoCards":[{"taskId":"x"},{"taskId":"a","isDone":false},{"taskId":"b","isDone":false}],"hasMore":false}`
	c := &calendarSmartTestCaller{steps: map[string][]calendarSmartTestStep{tool: {{text: page}}}}
	data, raw, err := runCalendarSmartCLI(t, c, "todo", "+get-related-tasks", "--status", "undone", "--max-items", "1")
	tasks, _ := data["tasks"].([]any)
	if err != nil || data["complete"] != false || data["stopReason"] != "bad_items" ||
		data["count"] != float64(1) || len(tasks) != 1 || tasks[0].(map[string]any)["taskId"] != "a" {
		t.Fatalf("err=%v result=%s", err, raw)
	}
	warnings, _ := data["warnings"].([]any)
	if len(warnings) != 2 || !strings.Contains(warnings[0].(string), "缺少可判定的完成状态") ||
		!strings.Contains(warnings[1].(string), "截断") || strings.Contains(warnings[1].(string), "游标") {
		t.Fatalf("unexpected warnings: %v", warnings)
	}
}

func TestCrossPlatformCoverageRelatedTasksStatus(t *testing.T) {
	const tool = "todo/get_user_todos_in_current_org"
	const numeric = `
		{"taskId":"a","subject":"same","finalStatusStage":2},
		{"taskId":"b","subject":"same","finalStatusStage":0}`
	const mixed = numeric + `,
		{"taskId":"c","isDone":true},{"taskId":"d","status":"TODO"},
		{"taskId":"e","finalStatusStage":"2"},{"taskId":"f","finalStatusStage":"0"}`
	for _, tc := range []struct {
		name, cards  string
		done, undone []string
	}{
		{"numeric", numeric, []string{"a"}, []string{"b"}},
		{"mixed", mixed, []string{"a", "c", "e"}, []string{"b", "d", "f"}},
	} {
		for _, status := range []string{"true", "done", "false", "undone"} {
			t.Run(tc.name+"/"+status, func(t *testing.T) {
				want, param := tc.undone, "false"
				if status == "true" || status == "done" {
					want, param = tc.done, "true"
				}
				records := `{"success":true,"result":{"todoCards":[` + tc.cards + `],"hasMore":false}}`
				c := &calendarSmartTestCaller{steps: map[string][]calendarSmartTestStep{tool: {{text: records}}}}
				data, raw, err := runCalendarSmartCLI(t, c, "todo", "+get-related-tasks", "--status", status)
				if err != nil || len(c.calls) != 1 || c.calls[0].args["todoStatus"] != param {
					t.Fatalf("err=%v calls=%v", err, c.calls)
				}
				tasks, ok := data["tasks"].([]any)
				if !ok || data["count"] != float64(len(want)) || data["complete"] != true || data["stopReason"] != "complete" {
					t.Fatalf("want IDs %v and a complete result, got %s", want, raw)
				}
				var ids []string
				for _, task := range tasks {
					card, _ := task.(map[string]any)
					id, _ := card["taskId"].(string)
					ids = append(ids, id)
				}
				if !slices.Equal(ids, want) {
					t.Fatalf("got IDs %v, want %v", ids, want)
				}
			})
		}
	}
}

func TestCrossPlatformCoverageRelatedCompletion(t *testing.T) {
	for _, tc := range []struct {
		stage any
		want  string
	}{
		{2, "true"}, {int64(2), "true"}, {float64(2), "true"}, {json.Number("2"), "true"}, {"2", "true"},
		{0, "false"}, {int64(0), "false"}, {float64(0), "false"}, {json.Number("0"), "false"}, {"0", "false"},
		{true, "true"}, {false, "false"}, {"DONE", "true"}, {"undone", "false"},
		{1, ""}, {2.5, ""}, {json.Number("3"), ""}, {"unknown", ""}, {nil, ""},
	} {
		if got := relatedCompletion(map[string]any{"finalStatusStage": tc.stage}); got != tc.want {
			t.Errorf("stage %T(%v) = %q, want %q", tc.stage, tc.stage, got, tc.want)
		}
	}
	if relatedCompletion(map[string]any{"isDone": false, "finalStatusStage": 2}) != "false" ||
		relatedCompletion(map[string]any{"finalStatusStage": 1, "status": "DONE"}) != "true" ||
		relatedCompletion(map[string]any{"status": 2}) != "" {
		t.Fatal("unexpected completion field precedence or numeric mapping outside finalStatusStage")
	}
}

func TestCrossPlatformCoverageCollabRelatedTasksPageLimit(t *testing.T) {
	const tool = "todo/get_user_todos_in_current_org"
	steps := make([]calendarSmartTestStep, todoMaxPages)
	for i := range steps {
		steps[i].text = fmt.Sprintf(`{"success":true,"result":{"todoCards":[{"taskId":"t%d"}],"hasMore":true}}`, i)
	}
	c := &calendarSmartTestCaller{steps: map[string][]calendarSmartTestStep{tool: steps}}
	_, _, err := runCalendarSmartCLI(t, c, "todo", "+get-related-tasks")
	var api *apperrors.Error
	var partial *helpers.PagedReadFailure
	if len(c.calls) != 40 || apperrors.ExitCode(err) != 1 || !errors.As(err, &api) || api.Reason != "pagination_limit_reached" {
		t.Fatalf("calls=%d err=%v", len(c.calls), err)
	}
	if !errors.As(err, &partial) || partial.PartialResult["count"] != 40 || partial.PartialResult["stopReason"] != "page_limit" || partial.PartialResult["retryCursor"] != "41" {
		t.Fatalf("lost partial tasks: %#v", partial)
	}
	tasks, _ := partial.PartialResult["tasks"].([]map[string]any)
	if len(tasks) != 40 || tasks[0]["taskId"] != "t0" || tasks[39]["taskId"] != "t39" {
		t.Fatalf("unexpected partial tasks: %v", tasks)
	}
}

func TestCrossPlatformCoverageCollabMailAndRemind(t *testing.T) {
	for _, cmd := range []string{"+search-mail", "+triage"} {
		c := &calendarSmartTestCaller{steps: map[string][]calendarSmartTestStep{"mail/search_emails": {{text: `{"success":true,"messages":[{"id":"m","from":"a@example.org"}],"nextCursor":"next"}`}, {text: `{"success":true,"messages":[],"nextCursor":"$"}`}}}}
		data, _, err := runCalendarSmartCLI(t, c, "mail", cmd, "--query", "测试", "--email", "a@example.org", "--page-all")
		if err != nil || data["complete"] != true || len(c.calls) != 2 || c.calls[0].args["query"] != `subject:"测试" OR body:"测试"` || c.calls[1].args["cursor"] != "next" {
			t.Fatal(cmd, data, err, c.calls)
		}
	}
	if smartMailKQL("from:alice") != "from:alice" || smartMailKQL(`a" OR x`) != `subject:"a\" OR x" OR body:"a\" OR x"` {
		t.Fatal("KQL quoting")
	}
	for _, zone := range []string{"", "UTC"} {
		t.Setenv("DWS_TIMEZONE", zone)
		loc := time.Local
		if zone == "UTC" {
			loc = time.UTC
		}
		data, _, err := runCalendarSmartCLI(t, &calendarSmartTestCaller{}, "todo", "+remind", "--task", "review", "--at", "2026-12-09 10:00", "--dry-run")
		if err != nil || data["complete"] != true || data["executed"] != false || data["dueTime"] != float64(time.Date(2026, 12, 9, 10, 0, 0, 0, loc).UnixMilli()) {
			t.Fatal(err, data)
		}
	}
}
