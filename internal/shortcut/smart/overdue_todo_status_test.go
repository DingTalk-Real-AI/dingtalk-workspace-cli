// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package smart

import (
	"bytes"
	"encoding/json"
	"reflect"
	"testing"

	"github.com/spf13/cobra"
)

func TestCrossPlatformCoverageOverdueTodoStatus(t *testing.T) {
	const key = "todo/get_user_todos_in_current_org"
	caller := &smartCoverageCaller{responses: map[string][]string{
		key: {
			`{"result":{"hasMore":true,"todoCards":[
				{"taskId":"a","dueTime":1,"isDone":true},
				{"taskId":"b","dueTime":1,"done":true},
				{"taskId":"c","dueTime":1,"finalStatusStage":"FINISHED"}
			]}}`,
			`{"result":{"hasMore":false,"todoCards":[
				{"taskId":"future","dueTime":9999999999999},
				{"taskId":"undated"},
				{"taskId":"open","subject":"Review","dueTime":1234,"bizTag":"certify_todo"}
			]}}`,
		},
	}}
	var out bytes.Buffer
	if err := executeUncoveredShortcut(t, Overdue, caller, func(cmd *cobra.Command) {
		cmd.SetOut(&out)
	}); err != nil {
		t.Fatal(err)
	}

	requests := caller.arguments[key]
	if len(requests) != 2 {
		t.Fatalf("got %d list requests, want 2", len(requests))
	}
	for i, args := range requests {
		if args["todoStatus"] != "false" || !reflect.DeepEqual(args["roleTypes"], []string{"executor"}) {
			t.Errorf("page %d: want todoStatus=%q and roleTypes=[executor], got %#v", i+1, "false", args)
		}
	}

	var got struct {
		Complete   bool             `json:"complete"`
		StopReason string           `json:"stopReason"`
		Overdue    []map[string]any `json:"overdue"`
	}
	if err := json.Unmarshal(out.Bytes(), &got); err != nil {
		t.Fatalf("decode output: %v (output %s)", err, out.String())
	}
	want := []map[string]any{{"subject": "Review", "dueTime": float64(1234), "taskId": "open"}}
	if !got.Complete || got.StopReason != "complete" || !reflect.DeepEqual(got.Overdue, want) {
		t.Errorf("got %s, want complete overdue %v", out.String(), want)
	}
}
