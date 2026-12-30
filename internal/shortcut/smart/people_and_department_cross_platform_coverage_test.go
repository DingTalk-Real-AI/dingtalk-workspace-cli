// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0

package smart

import (
	"bytes"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd/contractfinal"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/helpers"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
	"github.com/santhosh-tekuri/jsonschema/v6"
)

const fixtureProfile = `{"success":true,"result":[{"orgEmployeeModel":{"orgUserId":"1234","orgUserName":"同名同事"}}]}`

func exactPersonSteps() map[string][]calendarSmartTestStep {
	return map[string][]calendarSmartTestStep{
		"contact/search_contact_by_key_word": {{text: `{"result":[{"userId":"other","name":"同名同事 1234"}]}`}},
		"contact/get_user_info_by_user_ids":  {{text: fixtureProfile}},
	}
}

func TestCrossPlatformCoverageSmartWritePreviewsShowVerifiedPerson(t *testing.T) {
	for _, tc := range []struct {
		name string
		args []string
		key  string
		want any
	}{
		{"book", []string{"calendar", "+book", "--title", "fixture", "--with", "1234", "--start", smartCoverageStart, "--end", smartCoverageEnd}, "invitees", []any{"同名同事(1234)"}},
		{"invite", []string{"calendar", "+invite", "--event", "e1", "--with", "1234"}, "invitees", []any{"同名同事(1234)"}},
		{"assign", []string{"todo", "+assign", "--task", "fixture", "--to", "1234"}, "assignee", "同名同事(1234)"},
		{"assign-multi", []string{"todo", "+assign-multi", "--task", "fixture", "--to", "1234"}, "executors", []any{"同名同事(1234)"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			steps := exactPersonSteps()
			steps["calendar/get_calendar_detail"] = []calendarSmartTestStep{{text: `{"success":true,"result":{"id":"e1"}}`}}
			caller := &calendarSmartTestCaller{steps: steps}
			payload, _, err := runCalendarSmartCLI(t, caller, append(tc.args, "--dry-run")...)
			if err != nil || !reflect.DeepEqual(payload[tc.key], tc.want) || payload["executed"] != false {
				t.Fatalf("preview = %#v, error = %v, want %s=%v", payload, err, tc.key, tc.want)
			}
			if caller.counts["contact/get_user_info_by_user_ids"] != 1 ||
				caller.counts["calendar/create_calendar_event"] != 0 ||
				caller.counts["calendar/add_calendar_participant"] != 0 ||
				caller.counts["todo/create_personal_todo"] != 0 {
				t.Fatalf("preview calls = %#v", caller.calls)
			}
		})
	}
	if got := personLabel(contactUser{userID: "1234"}); got != "1234" {
		t.Fatalf("identity with missing display name = %q", got)
	}
}

func TestCrossPlatformCoverageBookInviteeProfileIdentity(t *testing.T) {
	for _, tc := range []struct {
		name     string
		model    string
		category apperrors.Category
		reason   string
		exit     int
	}{
		{"not found", `{"depts":null,"labels":null,"orgId":null,"positions":null}`, apperrors.CategoryValidation, "resolution_not_found", 3},
		{"different ID", `{"orgUserId":"other"}`, apperrors.CategoryAPI, "identity_mismatch", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			caller := &calendarSmartTestCaller{steps: map[string][]calendarSmartTestStep{
				"contact/search_contact_by_key_word": {{text: `{"success":true,"result":[]}`}},
				"contact/get_user_info_by_user_ids":  {{text: `{"success":true,"result":[{"orgEmployeeModel":` + tc.model + `}]}`}},
			}}
			_, raw, err := runCalendarSmartCLI(t, caller, "calendar", "+book", "--title", "fixture",
				"--start", smartCoverageStart, "--end", smartCoverageEnd, "--with", "nonexistent_uid", "--dry-run")
			var typed *apperrors.Error
			if !errors.As(err, &typed) || typed.Category != tc.category || typed.Reason != tc.reason || typed.ExitCode() != tc.exit {
				t.Fatalf("got %#v, want %s/%s exit %d", err, tc.category, tc.reason, tc.exit)
			}
			if raw != "" || len(caller.calls) != 2 || caller.counts["contact/get_user_info_by_user_ids"] != 1 {
				t.Fatalf("unexpected preview or calls: output=%q calls=%#v", raw, caller.calls)
			}
		})
	}
}

func TestCrossPlatformCoverageSmartWritePreviewsRejectUnreadableProfile(t *testing.T) {
	for _, tc := range []struct {
		name string
		args []string
	}{
		{"book", []string{"calendar", "+book", "--title", "fixture", "--with", "alice", "--start", smartCoverageStart, "--end", smartCoverageEnd}},
		{"invite", []string{"calendar", "+invite", "--event", "e1", "--with", "alice"}},
		{"assign", []string{"todo", "+assign", "--task", "fixture", "--to", "alice"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			caller := &calendarSmartTestCaller{steps: map[string][]calendarSmartTestStep{
				"contact/search_contact_by_key_word": {{text: `{"result":[{"userId":"other","name":"Alice Smith"}]}`}},
				"contact/get_user_info_by_user_ids":  {{text: `{"success":false,"errorMsg":"profile unavailable"}`}},
				"calendar/get_calendar_detail":       {{text: `{"success":true,"result":{"id":"e1"}}`}},
			}}
			_, raw, err := runCalendarSmartCLI(t, caller, append(tc.args, "--dry-run")...)
			var typed *helpers.CLIError
			if !errors.As(err, &typed) || typed.Code != helpers.CodeMCPToolError || raw != "" {
				t.Fatalf("preview output=%q error=%v, want profile failure and no preview", raw, err)
			}
			if caller.counts["contact/get_user_info_by_user_ids"] != 1 ||
				caller.counts["calendar/create_calendar_event"] != 0 ||
				caller.counts["calendar/add_calendar_participant"] != 0 ||
				caller.counts["todo/create_personal_todo"] != 0 {
				t.Fatalf("calls = %#v", caller.calls)
			}
			t.Log(err)
		})
	}
}

func TestCrossPlatformCoverageCalendarAndTodoRejectBlankPeople(t *testing.T) {
	for _, tc := range []struct {
		name string
		args []string
		want string
	}{
		{"invite", []string{"calendar", "+invite", "--event", "e1", "--with", " , ", "--dry-run"}, "至少一个有效的参会人姓名或 userId"},
		{"assign-multi", []string{"todo", "+assign-multi", "--task", "fixture", "--to", " , ", "--dry-run"}, "必填参数 --to 不能为空"},
		{"suggest empty", []string{"calendar", "+suggest-time", "--with", "", "--start", smartCoverageStart, "--end", smartCoverageEnd}, "必填参数 --with 不能为空"},
		{"suggest blanks", []string{"calendar", "+suggest-time", "--with", " , ", "--start", smartCoverageStart, "--end", smartCoverageEnd}, "必填参数 --with 不能为空"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			caller := &calendarSmartTestCaller{}
			_, _, err := runCalendarSmartCLI(t, caller, tc.args...)
			var typed *apperrors.Error
			if !errors.As(err, &typed) || typed.ExitCode() != 3 || !strings.Contains(typed.Message, tc.want) || len(caller.calls) != 0 {
				t.Fatalf("validation=%v calls=%#v, want %q and zero reads", err, caller.calls, tc.want)
			}
		})
	}
}

func TestCrossPlatformCoverageSuggestTimeReadPreflightAndParticipants(t *testing.T) {
	for _, tc := range []struct {
		name, busy, wantReason string
		transport              error
	}{
		{"readable", `{"success":true,"result":[{"userId":"1234","scheduleItems":[{"status":null,"start":null,"end":null}]},{"userId":"u2","scheduleItems":[]}]}`, "", nil},
		{"missing", `{"success":true,"result":[{"userId":"1234","scheduleItems":[]},{"userId":null,"scheduleItems":[]}]}`, "busy_status_unread", nil},
		{"denied", `{"success":true,"result":[{"userId":"1234","scheduleItems":[]},{"userId":"u2","error":"forbidden","scheduleItems":[]}]}`, "busy_status_unread", nil},
		{"transport", "", "", errors.New("calendar unavailable")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			steps := exactPersonSteps()
			steps["contact/search_contact_by_key_word"] = append(steps["contact/search_contact_by_key_word"], calendarSmartTestStep{text: `{"result":[{"name":"另一个参会人","userId":"u2"}]}`})
			steps["calendar/query_busy_status"] = []calendarSmartTestStep{{text: tc.busy, err: tc.transport}}
			steps["calendar/list_suggested_event_times"] = []calendarSmartTestStep{{text: `{"success":true,"result":{"recommendEventTimes":[]}}`}}
			caller := &calendarSmartTestCaller{steps: steps}
			got, raw, err := runCalendarSmartCLI(t, caller, "calendar", "+suggest-time", "--with", "1234,另一个参会人", "--start", smartCoverageStart, "--end", smartCoverageEnd)
			switch {
			case tc.transport != nil:
				if err == nil || caller.counts["calendar/list_suggested_event_times"] != 0 {
					t.Fatalf("transport failure did not stop suggestion: err=%v calls=%#v", err, caller.calls)
				}
			case tc.wantReason != "":
				var typed *apperrors.Error
				if !errors.As(err, &typed) || typed.Reason != tc.wantReason || caller.counts["calendar/list_suggested_event_times"] != 0 || raw != "" {
					t.Fatalf("failure = %v, output=%q, calls=%#v", err, raw, caller.calls)
				}
			default:
				if err != nil || !reflect.DeepEqual(got["participants"], []any{"同名同事(1234)", "另一个参会人(u2)"}) ||
					caller.counts["calendar/list_suggested_event_times"] != 1 {
					t.Fatalf("suggestion = %#v, err = %v, calls = %#v", got, err, caller.calls)
				}
			}
		})
	}
	steps := exactPersonSteps()
	steps["calendar/query_busy_status"] = []calendarSmartTestStep{{text: `{"success":true,"result":[{"userId":"1234","scheduleItems":[]}]}`}}
	caller := &calendarSmartTestCaller{steps: steps}
	got, _, err := runCalendarSmartCLI(t, caller, "calendar", "+free", "--who", "1234", "--start", smartCoverageStart, "--end", smartCoverageEnd)
	if err != nil || got["free"] != true || got["userId"] != "1234" {
		t.Fatalf("free = %#v, err = %v", got, err)
	}
}

func TestCrossPlatformCoverageDocumentSharingUsesVerifiedEmployeeID(t *testing.T) {
	for _, cmd := range []string{"+share", "+share-doc", "+grant-and-share"} {
		t.Run(cmd, func(t *testing.T) {
			steps := exactPersonSteps()
			steps["contact/search_contact_by_key_word"] = append(steps["contact/search_contact_by_key_word"], calendarSmartTestStep{text: `{"result":[{"userId":"other","name":"同名同事","openDingTalkId":"open-other"},{"userId":"1234","name":"同名同事","openDingTalkId":"open-verified"}]}`})
			steps["doc/list_permission"] = []calendarSmartTestStep{{text: `{"result":[]}`}}
			caller := &calendarSmartTestCaller{steps: steps}
			args := []string{"doc", cmd, "--to", "1234", "--url", "https://example.com/doc", "--dry-run"}
			if cmd == "+grant-and-share" {
				args = append(args, "--node", "n")
			}
			got, raw, err := runCalendarSmartCLI(t, caller, args...)
			if err != nil || !strings.Contains(raw, "open-verified") || strings.Contains(raw, "open-other") || caller.counts["chat/send_personal_message"] != 0 || caller.counts["doc/add_permission"] != 0 {
				t.Fatalf("preview = %#v raw=%q error=%v calls=%#v", got, raw, err, caller.calls)
			}
		})
	}
}

func TestCrossPlatformCoverageContactRootAndDuplicateDepartments(t *testing.T) {
	for _, tc := range []struct {
		name, rows, reason string
	}{
		{"duplicate", `[{"deptId":-1,"deptName":"<red>根部门</red>"},{"deptId":"-1","deptName":"根部门"}]`, ""},
		{"one ID, two names", `[{"deptId":-1,"deptName":"根部门"},{"deptId":-1,"deptName":"另一个名称"}]`, "duplicate_stable_identity"},
		{"one name, two IDs", `[{"deptId":-1,"deptName":"根部门"},{"deptId":1,"deptName":"根部门"}]`, "ambiguous_department"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			caller := &calendarSmartTestCaller{steps: map[string][]calendarSmartTestStep{
				"contact/search_dept_by_keyword": {{text: `{"success":true,"deptList":` + tc.rows + `}`}},
			}}
			got, _, err := runCalendarSmartCLI(t, caller, "contact", "+resolve-dept", "--name", "根部门")
			if tc.reason == "" {
				if err != nil || got["deptId"] != "-1" || got["resolved"] != true {
					t.Fatalf("resolved = %#v, err = %v", got, err)
				}
				return
			}
			var typed *apperrors.Error
			if !errors.As(err, &typed) || typed.Reason != tc.reason || !strings.Contains(typed.Message, "核对") {
				t.Fatalf("err = %v, want %s with a hint", err, tc.reason)
			}
		})
	}
	for _, tc := range []struct {
		cmd, tool, key string
		want           any
	}{
		{"+org", "contact/get_dept_info_by_dept_id", "deptId", int64(-1)},
		{"+team", "contact/get_dept_members_by_deptId", "deptIds", []string{"-1"}},
	} {
		t.Run(tc.cmd, func(t *testing.T) {
			caller := &calendarSmartTestCaller{steps: map[string][]calendarSmartTestStep{
				"contact/search_contact_by_key_word": {{text: `{"success":true,"result":[{"userId":"1234","name":"同名同事"}]}`}},
				"contact/get_user_info_by_user_ids":  {{text: `{"success":true,"result":[{"orgEmployeeModel":{"orgUserId":"1234","depts":[{"deptId":-1}]}}]}`}},
				"contact/get_dept_info_by_dept_id":   {{text: `{"success":true,"result":{"deptId":-1,"deptName":"根部门"}}`}},
				"contact/get_dept_members_by_deptId": {{text: `{"success":true,"deptUserList":[]}`}},
			}}
			_, _, err := runCalendarSmartCLI(t, caller, "contact", tc.cmd, "--name", "同名同事")
			if err != nil || len(caller.calls) != 3 || caller.calls[2].key != tc.tool || !reflect.DeepEqual(caller.calls[2].args[tc.key], tc.want) {
				t.Fatalf("root department err=%v calls=%#v", err, caller.calls)
			}
		})
	}
}

func TestCrossPlatformCoverageContactOrgRootResultMatchesLeafSchema(t *testing.T) {
	caller := &calendarSmartTestCaller{steps: map[string][]calendarSmartTestStep{
		"contact/search_contact_by_key_word": {{text: `{"success":true,"result":[{"userId":"u1","name":"测试员工"}]}`}},
		"contact/get_user_info_by_user_ids":  {{text: `{"success":true,"result":[{"orgEmployeeModel":{"orgUserId":"u1","depts":[{"deptId":-1}]}}]}`}},
		"contact/get_dept_info_by_dept_id":   {{text: `{"success":true,"result":{"deptId":"-1","deptName":"根部门"}}`}},
	}}
	helpers.InitDepsForTest(t, caller)
	root := newPlatformCoverageRoot()
	var stdout bytes.Buffer
	root.SetOut(&stdout)
	root.SetArgs([]string{"contact", "+org", "--name", "测试员工"})
	leaf, err := corecmd.ExecuteCForTest(root)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := output.EmitStoredResult(leaf); err != nil {
		t.Fatal(err)
	}
	var envelope struct {
		OK   bool           `json:"ok"`
		Data map[string]any `json:"data"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &envelope); err != nil || !envelope.OK {
		t.Fatalf("successful output = %q, decode error = %v", stdout.String(), err)
	}
	department, ok := envelope.Data["department"].(map[string]any)
	if !ok || department["deptId"] != float64(-1) {
		t.Fatalf("department = %#v, want numeric deptId -1", envelope.Data["department"])
	}
	final, ok := contractfinal.RuntimeContractFinal(leaf)
	if !ok || final.Result == nil {
		t.Fatalf("%s does not publish a final Result", leaf.CommandPath())
	}
	var schema any
	if err := json.Unmarshal(final.Result.DataSchema, &schema); err != nil {
		t.Fatal(err)
	}
	const schemaURL = "https://dws.test/contact-org-result.json"
	compiler := jsonschema.NewCompiler()
	if err := compiler.AddResource(schemaURL, schema); err != nil {
		t.Fatal(err)
	}
	compiled, err := compiler.Compile(schemaURL)
	if err != nil {
		t.Fatal(err)
	}
	if err := compiled.Validate(envelope.Data); err != nil {
		t.Fatalf("%s output violates final Result: %v\n%s", leaf.CommandPath(), err, stdout.String())
	}
	t.Logf("%s output accepted by final Result: %s", leaf.CommandPath(), stdout.String())
	department["deptId"] = float64(1)
	if err := compiled.Validate(envelope.Data); err != nil {
		t.Fatalf("positive deptId violates final Result: %v", err)
	}
	for _, invalid := range []any{float64(0), float64(1.5), "-1"} {
		department["deptId"] = invalid
		if err := compiled.Validate(envelope.Data); err == nil {
			t.Fatalf("final Result accepts invalid deptId %#v", invalid)
		}
	}
}
