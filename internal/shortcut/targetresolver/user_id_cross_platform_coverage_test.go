// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0

package targetresolver

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
)

const testEmployeeOpenID = "DAAAAAAAAAAAiE"

type employeeLookupStep struct {
	tool string
	args map[string]any
	data map[string]any
	err  error
}

func runEmployeeLookup(t *testing.T, query string, need IdentityRequirement, steps ...employeeLookupStep) (UserResolution, error) {
	t.Helper()
	calls := 0
	reader := resolverReaderFunc(func(product, tool string, args map[string]any) (map[string]any, error) {
		if calls >= len(steps) {
			t.Fatalf("unexpected %s/%s: %#v", product, tool, args)
		}
		step := steps[calls]
		calls++
		if product != "contact" || tool != step.tool || !reflect.DeepEqual(args, step.args) {
			t.Fatalf("call = %s/%s %#v, want contact/%s %#v", product, tool, args, step.tool, step.args)
		}
		return step.data, step.err
	})
	result, err := ResolveUserNameOrStableID(reader, query, need)
	if calls != len(steps) {
		t.Fatalf("got %d calls, want %d", calls, len(steps))
	}
	return result, err
}

func employeeSearch(query string, rows ...any) employeeLookupStep {
	return employeeLookupStep{
		tool: "search_contact_by_key_word", args: map[string]any{"keyword": query},
		data: map[string]any{"result": rows},
	}
}

func employeeProfile(id string, model map[string]any) employeeLookupStep {
	return employeeLookupStep{
		tool: "get_user_info_by_user_ids", args: map[string]any{"user_id_list": []string{id}},
		data: map[string]any{"success": true, "result": []any{map[string]any{"orgEmployeeModel": model}}},
	}
}

func assertEmployeeReason(t *testing.T, err error, reason string) *apperrors.Error {
	t.Helper()
	var typed *apperrors.Error
	if !errors.As(err, &typed) || typed.Reason != reason {
		t.Fatalf("error = %v (%#v), want %s", err, typed, reason)
	}
	return typed
}

func TestCrossPlatformCoverageResolveExactEmployeeID(t *testing.T) {
	const id = "01234"
	unrelated := map[string]any{"userId": "1234", "name": "项目01234"}
	profile := employeeProfile(id, map[string]any{"orgUserId": id, "orgUserName": "测试员工"})
	got, err := runEmployeeLookup(t, " "+id+" ", IdentityUserID, employeeSearch(id, unrelated), profile)
	if err != nil || got.MatchType != "stable_id" || got.Selected != (User{UserID: id, Name: "测试员工"}) {
		t.Fatalf("resolved = %#v, err = %v", got, err)
	}
	for name, model := range map[string]map[string]any{
		"another employee": {"orgUserId": "1234"},
		"untrimmed ID":     {"orgUserId": id + " "},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := runEmployeeLookup(t, id, IdentityUserID, employeeSearch(id, unrelated), employeeProfile(id, model))
			assertEmployeeReason(t, err, "identity_mismatch")
		})
	}
	absent := profile
	absent.data = map[string]any{"success": true, "result": []any{}}
	_, err = runEmployeeLookup(t, id, IdentityUserID, employeeSearch(id), absent)
	assertEmployeeReason(t, err, "resolution_not_found")

	remote := profile
	remote.data = map[string]any{"success": false}
	_, err = runEmployeeLookup(t, id, IdentityUserID, employeeSearch(id), remote)
	assertEmployeeReason(t, err, "remote_failure")

	down := errors.New("contact unavailable")
	failingSearch := employeeSearch(id)
	failingSearch.err = down
	_, err = runEmployeeLookup(t, id, IdentityUserID, failingSearch)
	if !errors.Is(err, down) {
		t.Fatal(err)
	}
	failingProfile := profile
	failingProfile.err = down
	_, err = runEmployeeLookup(t, id, IdentityUserID, employeeSearch(id), failingProfile)
	if !errors.Is(err, down) {
		t.Fatal(err)
	}
	failingProfile.args = map[string]any{"user_id_list": []string{"id-without-digits"}}
	_, err = runEmployeeLookup(t, "id-without-digits", IdentityUserID, employeeSearch("id-without-digits"), failingProfile)
	if !errors.Is(err, down) {
		t.Fatal(err)
	}
}

func TestCrossPlatformCoverageResolveEmployeeProfileIdentity(t *testing.T) {
	const id = "nonexistent_uid"
	fuzzy := employeeSearch(id, map[string]any{"userId": "other", "name": id + " suffix"})
	for _, tc := range []struct {
		name   string
		model  map[string]any
		reason string
	}{
		{"empty object", map[string]any{}, "resolution_not_found"},
		{"null fields", map[string]any{"depts": nil, "labels": nil, "orgId": nil, "positions": nil}, "resolution_not_found"},
		{"empty IDs", map[string]any{"orgUserId": "", "userId": ""}, "resolution_not_found"},
		{"blank ID", map[string]any{"userId": "  "}, "resolution_not_found"},
		{"different fallback ID", map[string]any{"orgUserId": "", "userId": "other"}, "identity_mismatch"},
		{"invalid ID type", map[string]any{"orgUserId": 42}, "malformed_result"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := runEmployeeLookup(t, id, IdentityUserID, fuzzy, employeeProfile(id, tc.model))
			assertEmployeeReason(t, err, tc.reason)
			if got != (UserResolution{}) {
				t.Fatalf("selected an unverified employee: %#v", got)
			}
		})
	}
}

func TestCrossPlatformCoverageResolveEmployeeLookupFailureDoesNotChooseFuzzy(t *testing.T) {
	const query = "alice"
	fuzzy := employeeSearch(query, map[string]any{"userId": "fuzzy-user", "name": "Alice Smith"})
	exact := employeeProfile(query, map[string]any{"orgUserId": query})
	exactRow := exact.data["result"].([]any)[0]
	permissionDenied := apperrors.NewAPI("profile access denied", apperrors.WithReason("permission_denied"))
	for _, tc := range []struct {
		name      string
		transport error
		data      map[string]any
		reason    string
	}{
		{name: "canceled", transport: context.Canceled},
		{name: "deadline", transport: context.DeadlineExceeded},
		{name: "permission", transport: permissionDenied},
		{name: "remote failure", data: map[string]any{"success": false}, reason: "remote_failure"},
		{name: "missing result", data: map[string]any{"success": true}, reason: "missing_collection"},
		{name: "multiple profiles", data: map[string]any{"success": true, "result": []any{exactRow, exactRow}}, reason: "unexpected_detail_count"},
		{name: "invalid model", data: map[string]any{"success": true, "result": []any{map[string]any{"orgEmployeeModel": "broken"}}}, reason: "malformed_result"},
		{name: "nonmatching profile", data: employeeProfile(query, map[string]any{"orgUserId": "another-user"}).data, reason: "identity_mismatch"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			profile := exact
			profile.err, profile.data = tc.transport, tc.data
			got, err := runEmployeeLookup(t, query, IdentityUserID, fuzzy, profile)
			if got != (UserResolution{}) {
				t.Fatalf("unverified identity selected: %#v", got)
			}
			if tc.transport != nil {
				if !errors.Is(err, tc.transport) {
					t.Fatalf("error = %v, want %v", err, tc.transport)
				}
			} else {
				assertEmployeeReason(t, err, tc.reason)
			}
			t.Logf("profile rejected without selecting fuzzy candidate: %v", err)
		})
	}
	for name, rows := range map[string][]any{
		"empty result":           {},
		"explicit empty profile": {map[string]any{"orgEmployeeModel": nil}},
	} {
		t.Run(name, func(t *testing.T) {
			profile := exact
			profile.data = map[string]any{"success": true, "result": rows}
			got, err := runEmployeeLookup(t, query, IdentityUserID, fuzzy, profile)
			if err != nil || got.MatchType != "unique" || got.Selected.UserID != "fuzzy-user" {
				t.Fatalf("resolved = %#v, err = %v, want unique name fallback", got, err)
			}
			t.Logf("confirmed empty profile allowed name fallback: %s", got.Selected.UserID)
		})
	}
}

func TestCrossPlatformCoverageResolveEmployeeKeywordDisambiguation(t *testing.T) {
	employee := map[string]any{"userId": "id-1", "name": "测试同名", "openDingTalkId": "open-1"}
	other := map[string]any{"userId": "id-2", "name": "测试同名", "openDingTalkId": "open-2"}
	_, err := runEmployeeLookup(t, "测试同名", IdentityUserID, employeeSearch("测试同名", employee, other))
	assertEmployeeReason(t, err, "resolution_ambiguous")
	got, err := runEmployeeLookup(t, "id-1", IdentityUserAndOpenID, employeeSearch("id-1", other, employee))
	if err != nil || got.Selected.UserID != "id-1" || got.Selected.OpenDingTalkID != "open-1" {
		t.Fatalf("resolved = %#v, err = %v", got, err)
	}
	collision := map[string]any{"userId": "id-3", "name": "id-1"}
	_, err = runEmployeeLookup(t, "id-1", IdentityUserID, employeeSearch("id-1", employee, collision))
	assertEmployeeReason(t, err, "resolution_ambiguous")
	missingOpenID := map[string]any{"userId": "id-4", "name": "只有员工身份"}
	_, err = runEmployeeLookup(t, "只有员工身份", IdentityUserAndOpenID, employeeSearch("只有员工身份", missingOpenID))
	assertEmployeeReason(t, err, "resolution_not_found")
	nameWithDigit := map[string]any{"userId": "id-1", "name": "组1"}
	got, err = runEmployeeLookup(t, "组1", IdentityUserID, employeeSearch("组1", nameWithDigit))
	if err != nil || got.MatchType != "exact" {
		t.Fatalf("exact name = %#v, err = %v", got, err)
	}
	partial := employeeSearch("测试")
	partial.data["hasMore"] = true
	_, err = runEmployeeLookup(t, "测试", IdentityUserID, partial)
	assertEmployeeReason(t, err, "resolution_incomplete")
}

func TestCrossPlatformCoverageResolveEmployeeTruncatedCollisionPolicy(t *testing.T) {
	const id = "id-1"
	stable := map[string]any{"userId": id, "name": "Alice Smith"}
	exactName := map[string]any{"userId": "id-2", "name": id}
	for _, tc := range []struct {
		name      string
		truncated bool
		collision bool
		reason    string
	}{
		{name: "complete ID match"},
		{name: "complete visible collision", collision: true, reason: "resolution_ambiguous"},
		{name: "truncated ID match", truncated: true, reason: "resolution_incomplete"},
		{name: "truncated visible collision", truncated: true, collision: true, reason: "resolution_ambiguous"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rows := []any{stable}
			if tc.collision {
				rows = append(rows, exactName)
			}
			page := employeeSearch(id, rows...)
			page.data["hasMore"] = tc.truncated
			got, err := runEmployeeLookup(t, id, IdentityUserID, page)
			if tc.reason == "" {
				if err != nil || got.MatchType != "stable_id" || got.Selected.UserID != id {
					t.Fatalf("resolved = %#v, err = %v", got, err)
				}
				t.Logf("selected stable ID on terminal page: %s", got.Selected.UserID)
				return
			}
			typed := assertEmployeeReason(t, err, tc.reason)
			if got != (UserResolution{}) {
				t.Fatalf("ambiguous identity selected: %#v", got)
			}
			t.Logf("no selection: %s", typed.Reason)
		})
	}
}

func TestCrossPlatformCoverageEmployeeOpenIDReverseSearch(t *testing.T) {
	const id = "user-without-digit"
	const name = "测试同名"
	profile := employeeProfile(id, map[string]any{"userId": id, "orgUserName": name})
	noName := employeeProfile(id, map[string]any{"orgUserId": id})
	first := employeeSearch(id, map[string]any{"userId": "wrong", "openDingTalkId": "open-wrong", "name": id + " fuzzy"})
	match := map[string]any{"userId": id, "name": name, "openDingTalkId": "open-confirmed"}
	rows := make([]any, userSearchDefaultResultLimit)
	for i := range rows {
		rows[i] = map[string]any{"userId": fmt.Sprint(i), "name": name, "openDingTalkId": fmt.Sprintf("open-%d", i)}
	}
	_, err := runEmployeeLookup(t, id, IdentityOpenDingTalkID, first, profile, employeeSearch(name, rows...))
	typed := assertEmployeeReason(t, err, "resolution_incomplete")
	if !strings.Contains(typed.Hint, "直接传 openDingTalkId") {
		t.Fatalf("hint = %q", typed.Hint)
	}
	got, err := runEmployeeLookup(t, id, IdentityUserAndOpenID, first, profile, employeeSearch(name, append(rows[:19], match)...))
	if err != nil || got.Selected != (User{UserID: id, Name: name, OpenDingTalkID: "open-confirmed"}) {
		t.Fatalf("resolved = %#v, err = %v", got, err)
	}

	_, err = runEmployeeLookup(t, id, IdentityOpenDingTalkID, first, profile, employeeSearch(name, rows[:1]...))
	assertEmployeeReason(t, err, "resolution_not_found")
	_, err = runEmployeeLookup(t, id, IdentityOpenDingTalkID, first, noName)
	assertEmployeeReason(t, err, "resolution_not_found")
	conflict := map[string]any{"userId": id, "openDingTalkId": "other-open-id", "name": name}
	_, err = runEmployeeLookup(t, id, IdentityOpenDingTalkID, first, profile, employeeSearch(name, match, match, conflict))
	assertEmployeeReason(t, err, "resolution_ambiguous")
	failure := employeeSearch(name)
	failure.err = errors.New("reverse search unavailable")
	_, err = runEmployeeLookup(t, id, IdentityOpenDingTalkID, first, profile, failure)
	if !errors.Is(err, failure.err) {
		t.Fatal(err)
	}
}

func TestCrossPlatformCoverageEmployeeOpenIDDirectRoutes(t *testing.T) {
	got, err := runEmployeeLookup(t, testEmployeeOpenID, IdentityOpenDingTalkID)
	if err != nil || got.Selected.OpenDingTalkID != testEmployeeOpenID {
		t.Fatalf("resolved = %#v, err = %v", got, err)
	}
	_, err = runEmployeeLookup(t, testEmployeeOpenID, IdentityUserID)
	assertEmployeeReason(t, err, "target_type_mismatch")
	reader := employeeLookupStep{
		tool: "get_user_id_by_open_dingtalk_id", args: map[string]any{"open_dingtalk_id": testEmployeeOpenID},
		data: map[string]any{"success": true, "user_id": "1234"},
	}
	got, err = runEmployeeLookup(t, testEmployeeOpenID, IdentityUserAndOpenID, reader)
	if err != nil || got.Selected.UserID != "1234" || got.Selected.OpenDingTalkID != testEmployeeOpenID {
		t.Fatalf("resolved = %#v, err = %v", got, err)
	}
	reader.data = map[string]any{"success": true}
	_, err = runEmployeeLookup(t, testEmployeeOpenID, IdentityUserAndOpenID, reader)
	assertEmployeeReason(t, err, "resolution_not_found")
	reader.data["success"] = false
	_, err = runEmployeeLookup(t, testEmployeeOpenID, IdentityUserAndOpenID, reader)
	assertEmployeeReason(t, err, "remote_failure")
	reader.err = errors.New("open ID unavailable")
	_, err = runEmployeeLookup(t, testEmployeeOpenID, IdentityUserAndOpenID, reader)
	if !errors.Is(err, reader.err) {
		t.Fatal(err)
	}
}
