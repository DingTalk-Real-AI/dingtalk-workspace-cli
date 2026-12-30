// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0

package oa

import (
	"reflect"
	"strings"
	"testing"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/cli"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/pipeline"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/pipeline/handlers"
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

func TestCrossPlatformCoverageOAListFlexibleTimes(t *testing.T) {
	const page = `{"success":true,"result":{"hasMore":false,"values":[]}}`
	for _, test := range []struct {
		name string
		leaf shortcut.Shortcut
		tool string
		args []string
		want map[string]any
	}{
		{"submitted millis", ListSubmitted, "get_submitted_instances",
			[]string{"--create-time-from", "1795708800000"},
			map[string]any{"createTimeFrom": "2026-11-27"}},
		{"executed aliases", ListExecuted, "get_done_tasks",
			[]string{"--start", "1795708800000", "--end", "2026-11-27"},
			map[string]any{"createTimeFrom": "2026-11-27", "createTimeTo": "2026-11-27"}},
		{"cc mixed bounds", ListCc, "get_noticed_instances",
			[]string{"--create-time-from", "2026-11-26T16:00:00Z", "--create-time-to", "2026-11-27 23:59:59",
				"--finish-time-from", "2026-11-27T16:00:00Z", "--finish-time-to", "1795795200000"},
			map[string]any{"createTimeFrom": "2026-11-27", "createTimeTo": "2026-11-27", "finishTimeFrom": "2026-11-28", "finishTimeTo": "2026-11-28"}},
		{"submitted through entire day", ListSubmitted, "get_submitted_instances",
			[]string{"--create-time-from", "2026-11-27T23:59:59.999+08:00", "--create-time-to", "2026-11-27"},
			map[string]any{"createTimeFrom": "2026-11-27", "createTimeTo": "2026-11-27"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Setenv("DWS_TIMEZONE", "Asia/Shanghai")
			caller := &oaCoverageCaller{responses: map[string][]string{test.tool: {page}}}
			if _, err := runOACoverage(t, test.leaf, caller, test.args...); err != nil {
				t.Fatal(err)
			}
			test.want["pageNumber"], test.want["pageSize"] = 1, 20
			if len(caller.arguments) != 1 || !reflect.DeepEqual(caller.arguments[0], test.want) {
				t.Fatalf("requests = %#v, want one %#v", caller.arguments, test.want)
			}
		})
	}
}

func TestCrossPlatformCoverageOAListDateOnlyEnd(t *testing.T) {
	t.Setenv("DWS_TIMEZONE", "Asia/Shanghai")
	const page = `{"success":true,"result":{"hasMore":false,"values":[]}}`
	// Submitted and CC resolve --start/--end in the root's pre-parse handler.
	aliases := handlers.SemanticAliasHandler{Lookup: func(path string) (map[string]string, []string, []string, bool) {
		entry, ok := cli.LookupParamAlias(path)
		return entry.Aliases, entry.Blocked, entry.Ambiguous, ok
	}}
	for _, list := range []struct {
		leaf shortcut.Shortcut
		tool string
	}{
		{ListSubmitted, "get_submitted_instances"},
		{ListExecuted, "get_done_tasks"},
		{ListCc, "get_noticed_instances"},
	} {
		for _, test := range []struct {
			name, start, end string
			reversed         bool
		}{
			{"dashed", "2026-11-27 10:00", "2026-11-27", false},
			{"slashed", "2026-11-27 10:00", "2026/11/27", false},
			{"compact", "2026-11-27 10:00", "20261127", false},
			{"midnight", "2026-11-27 10:00", "2026-11-27 00:00:00", true},
			{"reversed", "2026-11-27 23:00", "2026-11-27 01:00", true},
		} {
			t.Run(list.leaf.Command+"/"+test.name, func(t *testing.T) {
				ctx := &pipeline.Context{Command: "dws oa " + list.leaf.Command, Args: []string{"--start", test.start, "--end", test.end}}
				if err := aliases.Handle(ctx); err != nil {
					t.Fatal(err)
				}
				caller := &oaCoverageCaller{responses: map[string][]string{list.tool: {page}}}
				_, err := runOACoverage(t, list.leaf, caller, ctx.Args...)
				if test.reversed {
					if err == nil || apperrors.ExitCode(err) != 3 || !strings.Contains(err.Error(), "不能晚于") || len(caller.history) != 0 {
						t.Fatalf("want reversed range exit 3 without requests, got %v, %v", err, caller.history)
					}
					return
				}
				want := map[string]any{"pageNumber": 1, "pageSize": 20, "createTimeFrom": "2026-11-27", "createTimeTo": "2026-11-27"}
				if err != nil || len(caller.arguments) != 1 || !reflect.DeepEqual(caller.arguments[0], want) {
					t.Fatalf("error = %v, requests = %#v, want one %#v", err, caller.arguments, want)
				}
			})
		}
	}
}

func TestCrossPlatformCoverageOPT09InvalidTimeMakesNoRequest(t *testing.T) {
	for _, test := range []struct {
		name    string
		leaf    shortcut.Shortcut
		args    []string
		message string
	}{
		{"invalid date", ListExecuted, []string{"--start", "2026/11/31"}, "--create-time-from"},
		{"invalid calendar date", ListExecuted, []string{"--end", "2026-11-31"}, "--create-time-to"},
		{"malformed epoch", ListSubmitted, []string{"--create-time-from", "179570880000x"}, "--create-time-from"},
		{"reversed instants", ListCc, []string{"--finish-time-from", "2026-11-27T12:30:00+08:00", "--finish-time-to", "2026-11-27T04:29:00Z"}, "不能晚于"},
		{"reversed mixed", ListSubmitted, []string{"--create-time-from", "2026-11-28", "--create-time-to", "1795708800000"}, "不能晚于"},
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
