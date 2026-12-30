// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0

package oa

import (
	"reflect"
	"strings"
	"testing"

	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/shortcut"
)

// The fixed month-end sample must not acquire a window from the current clock.
func TestCrossPlatformCoverageOPT09CreationAndCompletionFields(t *testing.T) {
	const page = `{"success":true,"result":{"hasMore":false,"values":[{"processInstanceId":"created-before-completed-in-window","title":"fixture"}]}}`
	for _, test := range []struct {
		name string
		args []string
		want map[string]any
	}{
		{"omitted", nil, map[string]any{}},
		{"creation start only", []string{"--start", "2026-11-20"}, map[string]any{"createTimeFrom": "2026-11-20"}},
		{"creation end only", []string{"--end", "2026-11-30"}, map[string]any{"createTimeTo": "2026-11-30"}},
		{"canonical creation", []string{"--create-time-from", "2026-11-01", "--create-time-to", "2026-11-30"}, map[string]any{"createTimeFrom": "2026-11-01", "createTimeTo": "2026-11-30"}},
		{"completion only", []string{"--finish-time-from", "2026-11-20", "--finish-time-to", "2026-11-30"}, map[string]any{"finishTimeFrom": "2026-11-20", "finishTimeTo": "2026-11-30"}},
		{"separate ranges", []string{"--start", "2026-10-01", "--end", "2026-10-31", "--finish-time-from", "2026-11-20", "--finish-time-to", "2026-11-30"}, map[string]any{"createTimeFrom": "2026-10-01", "createTimeTo": "2026-10-31", "finishTimeFrom": "2026-11-20", "finishTimeTo": "2026-11-30"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			caller := &oaCoverageCaller{responses: map[string][]string{"get_done_tasks": {page}}}
			if _, err := runOACoverage(t, ListExecuted, caller, test.args...); err != nil {
				t.Fatal(err)
			}
			want := map[string]any{"pageNumber": 1, "pageSize": 20}
			for key, value := range test.want {
				want[key] = value
			}
			if len(caller.arguments) != 1 || !reflect.DeepEqual(caller.arguments[0], want) {
				t.Fatalf("requests = %#v, want one %#v", caller.arguments, want)
			}
		})
	}
}

func TestCrossPlatformCoverageOPT09InvalidTimeMakesNoRequest(t *testing.T) {
	for _, test := range []struct {
		name    string
		leaf    shortcut.Shortcut
		args    []string
		message string
	}{
		{"date example", ListExecuted, []string{"--start", "2026/11/20"}, "例如 2026-08-01"},
		{"invalid calendar date", ListExecuted, []string{"--end", "2026-11-31"}, "yyyy-MM-dd"},
		{"epoch not a date", ListExecuted, []string{"--start", "1785513600000"}, "不接受 epoch"},
		{"reversed creation", ListExecuted, []string{"--start", "2026-11-30", "--end", "2026-11-01"}, "不能晚于"},
		{"reversed completion", ListExecuted, []string{"--finish-time-from", "2026-11-30", "--finish-time-to", "2026-11-01"}, "不能晚于"},
		{"pending explicit zero", ListPending, []string{"--start", "0", "--end", "0"}, "epoch 毫秒范围"},
		{"pending single end", ListPending, []string{"--end", "1788191999000"}, "--start"},
		{"pending negative start", ListPending, []string{"--start", "-1"}, "--start"},
		{"pending zero end", ListPending, []string{"--start", "2026-08-01", "--end", "0"}, "--end"},
		{"pending negative end", ListPending, []string{"--start", "2026-08-01", "--end", "-1"}, "--end"},
		{"pending invalid date", ListPending, []string{"--start", "2026-02-30"}, "--start"},
		{"pending invalid end", ListPending, []string{"--start", "2026-08-01", "--end", "invalid"}, "--end"},
		{"pending mixed instants", ListPending, []string{"--start", "2026-11-20", "--end", "1788191999000"}, "不能晚于"},
		{"pending same day reversed", ListPending, []string{"--start", "2026-08-01 12:30", "--end", "2026-08-01 12:29"}, "不能晚于"},
		{"pending reversed instants", ListPending, []string{"--start", "2026-11-27T23:00:00+08:00", "--end", "2026-11-27T01:00:00+08:00"}, "不能晚于"},
		{"pending explicit midnight", ListPending, []string{"--start", "2026-11-27T10:00:00+08:00", "--end", "2026-11-27T00:00:00+08:00"}, "不能晚于"},
		{"pending reversed dates", ListPending, []string{"--start", "2026-11-28", "--end", "2026-11-27"}, "不能晚于"},
		{"pending overridden from", ListPending, []string{"--start", "1785513600000", "--end", "1788191999000", "--create-time-from", "2026-09-01"}, "--create-time-from 不能晚于 --create-time-to"},
		{"pending overridden to", ListPending, []string{"--start", "2026-11-27", "--create-time-to", "2026-11-26"}, "--create-time-from 不能晚于 --create-time-to"},
		{"pending range example", ListPending, []string{"--start", "1788191999000", "--end", "1785513600000"}, "epoch 毫秒范围"},
	} {
		t.Run(test.name, func(t *testing.T) {
			caller := &oaCoverageCaller{responses: map[string][]string{}}
			_, err := runOACoverage(t, test.leaf, caller, test.args...)
			if err == nil || apperrors.ExitCode(err) != 3 || !strings.Contains(err.Error(), test.message) {
				t.Fatalf("error = %v, want validation/3 containing %q", err, test.message)
			}
			if len(caller.history) != 0 {
				t.Fatalf("invalid time made requests: %v", caller.history)
			}
		})
	}
}

func TestCrossPlatformCoverageOPT09LegacyAndSmartDefaults(t *testing.T) {
	const page = `{"success":true,"result":{"hasMore":false,"values":[]}}`
	for _, test := range []struct {
		name string
		leaf shortcut.Shortcut
		tool string
		args []string
		want map[string]any
	}{
		{"pending epoch", ListPending, "get_todo_tasks", []string{"--start", "1785513600000", "--end", "1788191999000"}, map[string]any{"pageNumber": 1, "pageSize": 20, "createTimeFrom": "2026-08-01", "createTimeTo": "2026-08-31"}},
		{"pending creation only", ListPending, "get_todo_tasks", []string{"--create-time-from", "2026-08-01"}, map[string]any{"pageNumber": 1, "pageSize": 20, "createTimeFrom": "2026-08-01"}},
		{"pending completion only", ListPending, "get_todo_tasks", []string{"--finish-time-to", "2026-08-31"}, map[string]any{"pageNumber": 1, "pageSize": 20, "finishTimeTo": "2026-08-31"}},
		{"pending before only", ListPending, "get_todo_tasks", []string{"--create-before", "2026-08-31"}, map[string]any{"pageNumber": 1, "pageSize": 20, "createBefore": "2026-08-31"}},
		{"pending explicit date priority", ListPending, "get_todo_tasks", []string{"--start", "1785513600000", "--end", "1788191999000", "--create-time-from", "2026-08-02"}, map[string]any{"pageNumber": 1, "pageSize": 20, "createTimeFrom": "2026-08-02", "createTimeTo": "2026-08-31"}},
		{"smart no new window", MyInitiated, "get_submitted_instances", nil, map[string]any{"pageNumber": float64(1), "pageSize": float64(20)}},
		{"initiated month via submitted", ListSubmitted, "get_submitted_instances", []string{"--create-time-from", "2026-11-01", "--create-time-to", "2026-11-30"}, map[string]any{"pageNumber": 1, "pageSize": 20, "createTimeFrom": "2026-11-01", "createTimeTo": "2026-11-30"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			caller := &oaCoverageCaller{responses: map[string][]string{test.tool: {page}}}
			if _, err := runOACoverage(t, test.leaf, caller, test.args...); err != nil {
				t.Fatal(err)
			}
			if len(caller.arguments) != 1 || !reflect.DeepEqual(caller.arguments[0], test.want) {
				t.Fatalf("requests = %#v, want one %#v", caller.arguments, test.want)
			}
		})
	}
}
