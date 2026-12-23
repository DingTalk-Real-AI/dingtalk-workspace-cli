// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0

package todo

import (
	"errors"
	"strings"
	"testing"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/helpers"
)

func TestCrossPlatformCoverageCollabTodoCollectionSchema(t *testing.T) {
	schema := string(todoCollectionResult("tasks", "待办列表").DataSchema)
	for _, key := range []string{"complete", "stopReason", "warnings"} {
		if strings.Count(schema, `"`+key+`":`) != 1 {
			t.Fatalf("expected one declaration of %s in %s", key, schema)
		}
	}
}

func TestCrossPlatformCoverageCollabTodo(t *testing.T) {
	c := &todoCoverageCaller{responses: map[string][]string{
		"list_sub_tasks":                {`{"success":true,"result":{"list":[]}}`},
		"list_todo_attachment":          {`{"success":true,"result":{"list":[]}}`},
		"get_user_todos_in_current_org": {`{"success":true,"result":{"todoCards":[{"taskId":"one"}],"hasMore":true}}`, "__ERROR__"}}}
	if err := runTodoCoverage(t, ListSub, c, "--task-id", "x"); err != nil {
		t.Fatal(err)
	}
	if err := runTodoCoverage(t, ListAttachment, c, "--task-id", "x"); err != nil {
		t.Fatal(err)
	}
	err := runTodoCoverage(t, GetMyTasks, c, "--all")
	var f *helpers.PagedReadFailure
	if !errors.As(err, &f) || f.PartialResult["count"] != 1 {
		t.Fatal(err)
	}
}
