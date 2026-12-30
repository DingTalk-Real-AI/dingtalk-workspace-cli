// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0

package oa

import (
	"reflect"
	"strings"
	"testing"

	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
)

func TestCrossPlatformCoverageMyInitiatedCreationTime(t *testing.T) {
	t.Setenv("DWS_TIMEZONE", "UTC")
	const page = `{"success":true,"result":{"hasMore":false,"values":[]}}`
	for _, tc := range []struct {
		name     string
		args     []string
		from, to string
	}{
		{"millis", []string{"--start", "1795708800000"}, "2026-11-27", ""},
		{"date", []string{"--start", "2026-11-27"}, "2026-11-27", ""},
		{"end only", []string{"--end", "1795708800000"}, "", "2026-11-27"},
		{"Shanghai day end", []string{"--start", "2026-11-27T15:59:59.999Z", "--end", "2026-11-27"}, "2026-11-27", "2026-11-27"},
		{"local datetime", []string{"--start", "2026-11-27 16:00", "--end", "20261128"}, "2026-11-28", "2026-11-28"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			caller := &oaCoverageCaller{responses: map[string][]string{"get_submitted_instances": {page}}}
			args := append([]string{"--query", "报销", "--page", "2", "--limit", "3"}, tc.args...)
			if _, err := runOACoverage(t, MyInitiated, caller, args...); err != nil {
				t.Fatal(err)
			}
			want := map[string]any{"pageNumber": float64(2), "pageSize": float64(3), "query": "报销"}
			if tc.from != "" {
				want["createTimeFrom"] = tc.from
			}
			if tc.to != "" {
				want["createTimeTo"] = tc.to
			}
			if len(caller.arguments) != 1 || !reflect.DeepEqual(caller.arguments[0], want) {
				t.Fatalf("requests = %#v, want one %#v", caller.arguments, want)
			}
		})
	}
}

func TestCrossPlatformCoverageMyInitiatedInvalidTime(t *testing.T) {
	for _, tc := range []struct {
		name string
		args []string
		want string
	}{
		{"invalid date", []string{"--start", "2026-02-30"}, "--start"},
		{"empty end", []string{"--end="}, "--end"},
		{"malformed millis", []string{"--end", "179570880000x"}, "--end"},
		{"reversed", []string{"--start", "2026-11-28", "--end", "1795708800000"}, "不能晚于"},
		{"explicit midnight", []string{"--start", "2026-11-27T10:00:00+08:00", "--end", "2026-11-27T00:00:00+08:00"}, "不能晚于"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			caller := &oaCoverageCaller{}
			_, err := runOACoverage(t, MyInitiated, caller, tc.args...)
			if err == nil || apperrors.ExitCode(err) != 3 || !strings.Contains(err.Error(), tc.want) || len(caller.history) != 0 {
				t.Fatalf("error = %v, calls = %v, want validation/3 mentioning %q before MCP", err, caller.history, tc.want)
			}
		})
	}
}
