// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0

package oa

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/helpers"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
)

func TestCrossPlatformCoverageCollabOAEmptyPagesAfterInstances(t *testing.T) {
	const first = `{"success":true,"result":{"values":[{"processInstanceId":"a"}],"hasMore":true}}`
	const empty = `{"success":true,"result":{"values":[],"hasMore":true}}`
	c := &oaCoverageCaller{responses: map[string][]string{"get_noticed_instances": {first, empty, empty, empty}}}
	_, err := runOACoverage(t, ListCc, c, "--page-all")
	var failure *helpers.PagedReadFailure
	if len(c.history) != 4 || c.arguments[3]["pageNumber"] != 4 || apperrors.ExitCode(err) != 1 || !errors.As(err, &failure) {
		t.Fatalf("requests=%v err=%v", c.arguments, err)
	}
	data := failure.PartialResult
	rows, _ := data["instances"].([]map[string]any)
	if _, retry := data["retryCursor"]; retry || data["complete"] != false || data["stopReason"] != "empty_pages" ||
		data["count"] != 1 || len(rows) != 1 || rows[0]["processInstanceId"] != "a" {
		t.Fatalf("unexpected partial result: %v", data)
	}
}

func TestCrossPlatformCoverageCollabOALookahead(t *testing.T) {
	const first = `{"success":true,"result":{"values":[{"processInstanceId":"a"}]}}`
	const second = `{"success":true,"result":{"values":[{"processInstanceId":"b"}]}}`
	const empty = `{"success":true,"result":{"values":[]}}`
	for _, tc := range []struct {
		name, probe string
		all         bool
	}{
		{"unmarked", second, false},
		{"last", `{"success":true,"result":{"values":[{"processInstanceId":"b"}],"hasMore":false}}`, false},
		{"more", `{"success":true,"result":{"values":[{"processInstanceId":"b"}],"hasMore":true}}`, false},
		{"auto", second, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := &oaCoverageCaller{responses: map[string][]string{"get_noticed_instances": {first, tc.probe, empty}}}
			args := []string{"--page", "4"}
			wantCalls, wantCount, wantStop, wantNext := 2, 1, "single_page", "5"
			if tc.all {
				args = append(args, "--page-all")
				wantCalls, wantCount, wantStop, wantNext = 3, 2, "complete", ""
			}
			cmd, err := runOACoverage(t, ListCc, c, args...)
			if err != nil || len(c.history) != wantCalls || c.arguments[0]["pageNumber"] != 4 || c.arguments[1]["pageNumber"] != 5 {
				t.Fatalf("requests = %v, err = %v", c.arguments, err)
			}
			var buf bytes.Buffer
			cmd.SetOut(&buf)
			if code, emitted, err := output.EmitStoredResult(cmd); err != nil || !emitted || code != 0 {
				t.Fatalf("emit = %d %t %v", code, emitted, err)
			}
			var got struct {
				Data struct {
					Instances  []struct{ ProcessInstanceID string }
					Count      int
					Complete   bool
					StopReason string
				}
				Meta struct{ Pagination output.Pagination }
			}
			if err := json.Unmarshal(buf.Bytes(), &got); err != nil {
				t.Fatal(err)
			}
			data := got.Data
			if data.Count != wantCount || len(data.Instances) != wantCount || data.Instances[0].ProcessInstanceID != "a" ||
				(tc.all && data.Instances[1].ProcessInstanceID != "b") || data.Complete != tc.all ||
				data.StopReason != wantStop || got.Meta.Pagination.NextToken != wantNext {
				t.Fatalf("unexpected OA result: %s", buf.String())
			}
		})
	}
}

func TestCrossPlatformCoverageCollabOA(t *testing.T) {
	const first = `{"success":true,"result":{"values":[{"processInstanceId":"a"}]}}`
	const empty = `{"success":true,"result":{"values":[]}}`
	for _, tc := range []struct {
		second string
		ok     bool
	}{{empty, true}, {first, false}, {"__ERROR__", false}} {
		c := &oaCoverageCaller{responses: map[string][]string{"get_noticed_instances": {first, tc.second}}}
		cmd, err := runOACoverage(t, ListCc, c)
		if len(c.history) != 2 || c.arguments[1]["pageNumber"] != 2 {
			t.Fatal(c.arguments)
		}
		if tc.ok {
			if err != nil {
				t.Fatal(err)
			}
			var buf bytes.Buffer
			cmd.SetOut(&buf)
			_, _, err = output.EmitStoredResult(cmd)
			if err != nil || !strings.Contains(buf.String(), "stopReason") || !strings.Contains(buf.String(), "processInstanceId") {
				t.Fatal(buf.String(), err)
			}
		} else {
			var f *helpers.PagedReadFailure
			if !errors.As(err, &f) || f.PartialResult["count"] != 1 {
				t.Fatalf("%T %v", err, err)
			}
		}
	}
	c := &oaCoverageCaller{responses: map[string][]string{"get_noticed_instances": {`{"success":true,"result":{"values":[{"processInstanceId":"a"}],"nextCursor":"x"}}`}}}
	if _, err := runOACoverage(t, ListCc, c); err == nil {
		t.Fatal("conflict")
	}
	legacy := ListCc
	legacy.OutputRollout = output.RolloutLegacyOnly
	c = &oaCoverageCaller{responses: map[string][]string{"get_noticed_instances": {`{"success":true,"result":{"values":[{"processInstanceId":"a"}],"hasMore":true}}`}}}
	if _, err := runOACoverage(t, legacy, c); err != nil {
		t.Fatal(err)
	}
}
