// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0

package smart

import (
	"errors"
	"strings"
	"testing"

	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/helpers"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
)

func TestCrossPlatformCoverageTodoSmartNullPage(t *testing.T) {
	const tool = "todo/get_user_todos_in_current_org"
	const first = `{"todoCards":[{"taskId":"one","subject":"review"}],"hasMore":true}`
	const last = `{"success":true,"result":{"todoCards":null,"hasMore":false}}`
	type pageCase struct {
		name  string
		pages []calendarSmartTestStep
		want  int
	}
	cases := []pageCase{
		{"empty", []calendarSmartTestStep{{text: last}}, 0},
		{"after records", []calendarSmartTestStep{{text: first}, {text: last}}, 1},
		{"empty token", []calendarSmartTestStep{{text: `{"data":{"todoCards":null,"hasMore":false,"nextToken":""}}`}}, 0},
	}
	for name, fields := range map[string]string{
		"query":          `"code":0,"message":"查询成功"`,
		"operation":      `"code":0,"message":"操作成功"`,
		"no tasks":       `"code":0,"message":"No tasks found"`,
		"message only":   `"message":"No tasks found"`,
		"errmsg ok":      `"errmsg":"ok"`,
		"errmsg success": `"errmsg":"success"`,
	} {
		end := calendarSmartTestStep{text: `{"success":true,"result":{` + fields + `,"todoCards":null,"hasMore":false}}`}
		cases = append(cases,
			pageCase{name, []calendarSmartTestStep{end}, 0},
			pageCase{name + " after records", []calendarSmartTestStep{{text: first}, end}, 1},
		)
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := &calendarSmartTestCaller{steps: map[string][]calendarSmartTestStep{tool: tc.pages}}
			data, raw, err := runCalendarSmartCLI(t, c, "todo", "+get-related-tasks")
			tasks, ok := data["tasks"].([]any)
			if err != nil || !ok || len(tasks) != tc.want || data["count"] != float64(tc.want) ||
				data["complete"] != true || data["stopReason"] != "complete" || len(c.calls) != len(tc.pages) {
				t.Fatalf("result=%s calls=%d err=%v", raw, len(c.calls), err)
			}
			if tc.want == 1 {
				task, _ := tasks[0].(map[string]any)
				if task["taskId"] != "one" {
					t.Fatalf("expected first page task, got %v", tasks)
				}
			}
		})
	}

	t.Run("incomplete page preserves prior results", func(t *testing.T) {
		c := &calendarSmartTestCaller{steps: map[string][]calendarSmartTestStep{
			tool: {{text: first}, {text: `{"todoCards":null,"hasMore":true,"nextToken":"more"}`}},
		}}
		_, _, err := runCalendarSmartCLI(t, c, "todo", "+get-related-tasks")
		var partial *helpers.PagedReadFailure
		if !errors.As(err, &partial) || partial.PartialResult["complete"] != false ||
			partial.PartialResult["count"] != 1 || len(c.calls) != 2 {
			t.Fatalf("partial=%v calls=%d err=%v", partial, len(c.calls), err)
		}
		tasks, _ := partial.PartialResult["tasks"].([]map[string]any)
		if len(tasks) != 1 || tasks[0]["taskId"] != "one" {
			t.Fatalf("expected first page task in partial result, got %v", tasks)
		}
	})

	t.Run("write requires real arrays", func(t *testing.T) {
		c := &calendarSmartTestCaller{steps: map[string][]calendarSmartTestStep{tool: {{text: first}, {text: last}}}}
		_, _, err := runCalendarSmartCLI(t, c, "todo", "+todo-done", "--task", "review", "--yes")
		var api *apperrors.Error
		if !errors.As(err, &api) || api.Reason != "malformed_collection" || len(c.calls) != 2 || c.counts[tool] != 2 {
			t.Fatalf("unexpected write preflight: calls=%v err=%v", c.calls, err)
		}
	})
}

func TestCrossPlatformCoverageTodoSmartNullBusinessErrors(t *testing.T) {
	const tool = "todo/get_user_todos_in_current_org"
	const first = `{"todoCards":[{"taskId":"one"}],"hasMore":true}`
	const end = `"todoCards":null,"hasMore":false`
	for name, page := range map[string]string{
		"error":        `{"success":true,"result":{"error":"backend failure",` + end + `}}`,
		"code":         `{"success":true,"result":{"code":500,` + end + `}}`,
		"errmsg":       `{"success":true,"result":{"errmsg":"system error","message":"查询成功",` + end + `}}`,
		"mixed":        `{"result":{"code":500,"errmsg":"ok","message":"操作成功",` + end + `}}`,
		"numeric text": `{"result":{"code":"500",` + end + `}}`,
		"named code":   `{"result":{"code":"INTERNAL_ERROR",` + end + `}}`,
		"middle":       `{"result":{"errcode":"410","data":{"code":0,` + end + `}}}`,
		"outer":        `{"failed":true,"result":{` + end + `}}`,
	} {
		t.Run(name, func(t *testing.T) {
			for _, pages := range [][]calendarSmartTestStep{{{text: page}}, {{text: first}, {text: page}}} {
				c := &calendarSmartTestCaller{steps: map[string][]calendarSmartTestStep{tool: pages}}
				data, raw, err := runCalendarSmartCLI(t, c, "todo", "+get-related-tasks")
				var api *apperrors.Error
				if !errors.As(err, &api) || api.Reason != "remote_failure" || data["complete"] == true ||
					len(c.calls) != len(pages) || strings.Contains(err.Error(), "backend failure") {
					t.Fatalf("page %d: result=%s calls=%d err=%v", len(pages), raw, len(c.calls), err)
				}
				var partial *helpers.PagedReadFailure
				if errors.As(err, &partial) != (len(pages) == 2) {
					t.Fatalf("page %d: unexpected partial result: %v", len(pages), err)
				}
				if partial != nil {
					result := partial.PartialResult
					tasks, _ := result["tasks"].([]map[string]any)
					if result["complete"] != false || result["count"] != 1 || len(tasks) != 1 || tasks[0]["taskId"] != "one" {
						t.Fatalf("partial result = %v", result)
					}
				}
			}
		})
	}
}

func TestCrossPlatformCoverageTodoSmartNullBusinessMarkers(t *testing.T) {
	for _, marker := range []map[string]any{
		{"error": map[string]any{"message": "failed"}}, {"error": []any{"failed"}},
		{"errcode": float64(1)}, {"errorCode": "500"}, {"code": true},
		{"errmsg": "timeout"}, {"errorMessage": "timeout"}, {"message": "backend failure", "error": "failed"},
		{"fail": true}, {"failed": "true"}, {"status": "ERROR"},
	} {
		marker["data"] = map[string]any{"todoCards": nil, "hasMore": false}
		if _, _, err := shortcutTodoCardsStrict(map[string]any{"result": marker}, true); err == nil {
			t.Errorf("accepted failure marker: %v", marker)
		}
	}
	for _, empty := range []any{nil, "", map[string]any{}, []any{}} {
		if key := todoPageFailureField(map[string]any{"error": empty}); key != "" {
			t.Errorf("empty error %#v classified as %s", empty, key)
		}
	}
	for _, code := range []any{float64(0), "0", float64(200), "200", "OK", "ok", "success"} {
		page := map[string]any{"result": map[string]any{
			"code": code, "message": "OK", "errcode": "0", "errorCode": float64(0),
			"error": nil, "errmsg": " ", "failed": false, "fail": "false", "todoCards": nil, "hasMore": false,
		}}
		if cards, more, err := shortcutTodoCardsStrict(page, true); err != nil || more || cards == nil || len(cards) != 0 {
			t.Errorf("success code %#v: cards=%v more=%v err=%v", code, cards, more, err)
		}
	}
}

func TestCrossPlatformCoverageTodoSmartNullAndInvalidCollections(t *testing.T) {
	const tool = "todo/get_user_todos_in_current_org"
	for _, tc := range []struct {
		name, page, reason, actual string
	}{
		{"more", `{"todoCards":null,"hasMore":true}`, "malformed_collection", "null"},
		{"missing end", `{"todoCards":null}`, "malformed_collection", "null"},
		{"string end", `{"todoCards":null,"hasMore":"false"}`, "malformed_collection", "null"},
		{"contradictory token", `{"todoCards":null,"hasMore":false,"nextToken":"more"}`, "malformed_collection", "null"},
		{"outer continuation", `{"hasMore":true,"result":{"todoCards":null,"hasMore":false}}`, "malformed_collection", "null"},
		{"nested failure", `{"result":{"success":false,"todoCards":null,"hasMore":false}}`, "malformed_collection", "null"},
		{"object", `{"todoCards":{},"hasMore":false}`, "malformed_collection", "object"},
		{"string", `{"todoCards":"","hasMore":false}`, "malformed_collection", "string"},
		{"number", `{"todoCards":42,"hasMore":false}`, "malformed_collection", "number"},
		{"boolean", `{"todoCards":false,"hasMore":false}`, "malformed_collection", "boolean"},
		{"missing", `{"hasMore":false}`, "missing_collection", "missing"},
		{"bad element", `{"todoCards":["bad"],"hasMore":false}`, "malformed_item", "string"},
		{"null element", `{"todoCards":[null],"hasMore":false}`, "malformed_item", "null"},
		{"array element", `{"todoCards":[[]],"hasMore":false}`, "malformed_item", "array"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := &calendarSmartTestCaller{steps: map[string][]calendarSmartTestStep{tool: {{text: tc.page}}}}
			data, _, err := runCalendarSmartCLI(t, c, "todo", "+get-related-tasks")
			var api *apperrors.Error
			if !errors.As(err, &api) || api.Reason != tc.reason || !strings.Contains(err.Error(), tc.actual) ||
				data["complete"] == true || len(c.calls) != 1 {
				t.Fatalf("data=%v calls=%d err=%v", data, len(c.calls), err)
			}
		})
	}
}

func TestCrossPlatformCoverageTodoSmartPagerRequiresHasMoreAndStableItems(t *testing.T) {
	valid := map[string]any{"success": true, "result": map[string]any{"todoCards": []any{}, "hasMore": false, "page": float64(1), "size": float64(20)}}
	items, hasMore, err := shortcutTodoCardsStrict(valid, true)
	if err != nil || hasMore || len(items) != 0 {
		t.Fatalf("valid empty page = %#v, %v, %v", items, hasMore, err)
	}
	for name, response := range map[string]map[string]any{
		"missing cards":   {"success": true, "result": map[string]any{"hasMore": false}},
		"missing hasMore": {"success": true, "result": map[string]any{"todoCards": []any{}}},
		"bad element":     {"success": true, "result": map[string]any{"todoCards": []any{"bad"}, "hasMore": false}},
		"missing id":      {"success": true, "result": map[string]any{"todoCards": []any{map[string]any{"subject": "x"}}, "hasMore": false}},
	} {
		t.Run(name, func(t *testing.T) {
			if _, _, err := shortcutTodoCardsStrict(response, true); err == nil {
				t.Fatalf("malformed response accepted: %#v", response)
			}
		})
	}
}

func TestAllShortcutsTodoSmartContractsAndRelatedAlias(t *testing.T) {
	if RelatedTasks.Command != "+get-related-tasks" || len(RelatedTasks.Aliases) != 1 || RelatedTasks.Aliases[0] != "+related-tasks" {
		t.Fatalf("related command/alias = %q / %#v", RelatedTasks.Command, RelatedTasks.Aliases)
	}
	for _, item := range []struct {
		name    string
		rollout output.RolloutState
		result  bool
		dryRun  bool
	}{
		{"related", RelatedTasks.OutputRollout, RelatedTasks.Contract.Result != nil, RelatedTasks.Contract.DryRun != nil},
		{"due-today", DueToday.OutputRollout, DueToday.Contract.Result != nil, DueToday.Contract.DryRun != nil},
		{"assign", Assign.OutputRollout, Assign.Contract.Result != nil, Assign.Contract.DryRun != nil},
		{"assign-multi", AssignMulti.OutputRollout, AssignMulti.Contract.Result != nil, AssignMulti.Contract.DryRun != nil},
		{"created", CreatedTodos.OutputRollout, CreatedTodos.Contract.Result != nil, CreatedTodos.Contract.DryRun != nil},
		{"overdue", Overdue.OutputRollout, Overdue.Contract.Result != nil, Overdue.Contract.DryRun != nil},
		{"todo-done", TodoDone.OutputRollout, TodoDone.Contract.Result != nil, TodoDone.Contract.DryRun != nil},
		{"remind", Remind.OutputRollout, Remind.Contract.Result != nil, Remind.Contract.DryRun != nil},
	} {
		if item.rollout != output.RolloutUnifiedActive || !item.result {
			t.Errorf("%s missing unified Result contract", item.name)
		}
		wantDryRun := item.name == "assign" || item.name == "assign-multi" || item.name == "todo-done" || item.name == "remind"
		if item.dryRun != wantDryRun {
			t.Errorf("%s dry-run declaration=%v, want %v", item.name, item.dryRun, wantDryRun)
		}
	}
	if !strings.Contains(Assign.Intent, "创建") {
		t.Fatal("legacy +assign semantics must remain create-and-assign")
	}
}
