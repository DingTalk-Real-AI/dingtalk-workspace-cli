// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0

package attendance

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd/contractfinal"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/helpers"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/shortcut"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/pkg/edition"
	"github.com/santhosh-tekuri/jsonschema/v6"
)

func TestCrossPlatformCoverageCollabAttendanceCollectionSchema(t *testing.T) {
	period := map[string]string{"users": "u1", "start": "2026-01-01", "end": "2026-01-31"}
	for _, tc := range []struct {
		cmd    shortcut.Shortcut
		flags  map[string]string
		result string
	}{
		{CheckResult, period, `[{"id":1,"userId":"u1","workDate":1768003200000}]`},
		{CheckRecord, period, `[{"id":1,"userId":"u1","userCheckTime":1768003200000}]`},
		{ListApprove, map[string]string{"users": "u1", "types": "leave", "start": "2026-01-01", "end": "2026-01-31"}, `[{"id":1,"userId":"u1","bizType":3,"beginTime":1768003200000,"endTime":1768006800000}]`},
		{SearchClass, nil, `{"items":[{"id":1}],"totalPage":1}`},
		{SearchAdjustmentRule, nil, `{"adjustmentList":[{"id":1}],"totalPage":1}`},
		{SearchOvertimeRule, nil, `{"atRuleList":[{"id":1}],"totalPage":1}`},
	} {
		t.Run(tc.cmd.Command, func(t *testing.T) {
			helpers.InitDepsForTest(t, &attendanceCoverageCaller{text: `{"success":true,"result":` + tc.result + `}`})
			rt := attendanceRuntimeForTest(t, tc.cmd, tc.flags)
			var buf bytes.Buffer
			rt.Command().SetOut(&buf)
			if err := tc.cmd.Execute(rt); err != nil {
				t.Fatal(err)
			}
			if code, emitted, err := output.EmitStoredResult(rt.Command()); err != nil || !emitted || code != 0 {
				t.Fatalf("emit code=%d emitted=%t err=%v", code, emitted, err)
			}
			var envelope struct{ Data map[string]any }
			if err := json.Unmarshal(buf.Bytes(), &envelope); err != nil {
				t.Fatal(err)
			}
			data := envelope.Data
			if data["count"] != float64(1) || data["complete"] != true || data["stopReason"] != "complete" || data["warnings"] == nil {
				t.Fatalf("unexpected collection %v", data)
			}
			final, ok := contractfinal.RuntimeContractFinal(rt.Command())
			if !ok || final.Result == nil {
				t.Fatal("missing final result contract")
			}
			var schema any
			if err := json.Unmarshal(final.Result.DataSchema, &schema); err != nil {
				t.Fatal(err)
			}
			const uri = "https://dws.test/attendance-collection.json"
			compiler := jsonschema.NewCompiler()
			if err := compiler.AddResource(uri, schema); err != nil {
				t.Fatal(err)
			}
			compiled, err := compiler.Compile(uri)
			if err != nil {
				t.Fatal(err)
			}
			if err := compiled.Validate(data); err != nil {
				t.Fatalf("successful data violates DataSchema: %v", err)
			}
			data["unexpected"] = true
			if compiled.Validate(data) == nil {
				t.Fatal("collection must reject undeclared fields")
			}
			delete(data, "unexpected")
			data["warnings"] = []any{true}
			if compiled.Validate(data) == nil {
				t.Fatal("warnings must contain only strings")
			}
		})
	}
}

type collabAttendanceCaller struct {
	attendanceCoverageCaller
	profile string
}

func (c *collabAttendanceCaller) CallTool(ctx context.Context, product, tool string, args map[string]any) (*edition.ToolResult, error) {
	if tool == "get_current_user_profile" {
		return &edition.ToolResult{Content: []edition.ContentBlock{{Type: "text", Text: c.profile}}}, nil
	}
	if c.calls > 0 {
		return nil, errors.New("offline")
	}
	return c.attendanceCoverageCaller.CallTool(ctx, product, tool, args)
}

func TestCrossPlatformCoverageCollabAttendance(t *testing.T) {
	for _, cmd := range []shortcut.Shortcut{CheckResult, CheckRecord, ListApprove, GetSchedule, GetComplexOvertimeSetting, QueryReportData, QueryReportLeave, GetLeaveBalance} {
		if err := executeAttendanceTransportError(t, cmd, nil); err == nil {
			t.Fatal(cmd.Command)
		}
	}
	for _, d := range []shortcut.Shortcut{QueryReportLeave, GetLeaveBalance} {
		args := map[string]string{"users": "u", "leave-code": "annual"}
		if d.Command == QueryReportLeave.Command {
			args = map[string]string{"users": "u", "start": "2026-01-01 00:00:00", "end": "2026-01-02 00:00:00"}
		}
		c, err := executeAttendanceResponse(t, d, args, `{"success":true,"result":[]}`)
		if err != nil || c.calls != 1 {
			t.Fatal(err, c.calls)
		}
	}
	for _, profile := range []string{`{"success":true,"result":[]}`, `{"success":false}`, `{"success":true,"result":{"name":"x"}}`, `{"success":true,"result":{"userId":"a","orgEmployeeModel":{"userId":"b"}}}`} {
		if _, err := executeAttendanceResponse(t, CheckResult, nil, profile); err == nil {
			t.Fatal(profile)
		}
	}
	c := &collabAttendanceCaller{profile: `{"success":true,"result":[{"orgEmployeeModel":{"userId":"u"}}]}`}
	helpers.InitDepsForTest(t, c)
	c.text = `{"success":true,"result":[{"id":1,"userId":"u","workDate":1775001600000}]}`
	rt := attendanceRuntimeForTest(t, CheckResult, map[string]string{"start": "2026-03-31", "end": "2026-04-02", "limit": "1", "page-all": "true"})
	if err := CheckResult.Validate(rt); err != nil {
		t.Fatal(err)
	}
	err := CheckResult.Execute(rt)
	var f *helpers.PagedReadFailure
	if !errors.As(err, &f) || f.PartialResult["count"] != 1 || c.arguments[0]["QueryCheckResultRequest"].(map[string]any)["userIds"].([]string)[0] != "u" {
		t.Fatalf("%T %v %v", err, err, c.arguments)
	}
}
