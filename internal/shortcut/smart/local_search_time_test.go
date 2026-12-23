// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0

package smart

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/helpers"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
	_ "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/shortcut/minutes"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/testseam"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/pkg/edition"
)

type localSearchTimeCaller struct {
	fixtureStart int64
	fixtureEnd   int64
	args         []map[string]any
}

func (f *localSearchTimeCaller) CallTool(_ context.Context, product, tool string, args map[string]any) (*edition.ToolResult, error) {
	f.args = append(f.args, args)
	var start, end int64
	switch product + "/" + tool {
	case "im/search_messages", "chat/search_at_me_message":
		start, _ = args["startTime"].(int64)
		end, _ = args["endTime"].(int64)
	case "minutes/list_by_keyword_and_time_range":
		lo, _ := args["createTimeStart"].(float64)
		hi, _ := args["createTimeEnd"].(float64)
		start, end = int64(lo), int64(hi)
	case "mail/search_emails":
		query := args["query"].(string)
		start, end = f.fixtureStart, f.fixtureEnd
		if query == "subject:old OR from:fixture" {
			return searchMsgToolResult(`{"success":true,"messages":[],"nextCursor":""}`), nil
		}
		want := "date>=" + time.UnixMilli(start).UTC().Format(time.RFC3339Nano) +
			" AND date<" + time.UnixMilli(end+1).UTC().Format(time.RFC3339Nano)
		if query != want {
			return nil, fmt.Errorf("mail query %q, want %q", query, want)
		}
	default:
		return nil, fmt.Errorf("unexpected tool %s/%s", product, tool)
	}

	var rows []map[string]any
	for _, fixture := range []struct {
		id string
		ms int64
	}{
		{"before", f.fixtureStart - 1},
		{"first", f.fixtureStart},
		{"last", f.fixtureEnd},
		{"after", f.fixtureEnd + 1},
	} {
		if fixture.ms >= start && fixture.ms <= end {
			rows = append(rows, map[string]any{
				"id": fixture.id, "openMessageId": fixture.id, "uuid": fixture.id,
				"openConversationId": "cid-fixture", "from": "sender@example.invalid",
				"content": "fixture", "title": "fixture", "createTime": fixture.ms,
			})
		}
	}
	if rows == nil {
		rows = []map[string]any{}
	}
	var data map[string]any
	switch tool {
	case "search_messages":
		data = map[string]any{"result": map[string]any{"messages": rows, "hasMore": false}}
	case "search_at_me_message":
		data = map[string]any{"result": map[string]any{"conversationMessagesList": []any{}, "hasMore": false}}
	case "list_by_keyword_and_time_range":
		data = map[string]any{"success": true, "result": map[string]any{"itemList": rows, "hasNext": false}}
	case "search_emails":
		data = map[string]any{"success": true, "messages": rows, "nextCursor": ""}
	}
	wire, err := json.Marshal(data)
	if err != nil {
		return nil, err
	}
	return searchMsgToolResult(string(wire)), nil
}

func (f *localSearchTimeCaller) CallReadTool(ctx context.Context, product, tool string, args map[string]any) (*edition.ToolResult, error) {
	return f.CallTool(ctx, product, tool, args)
}

func (*localSearchTimeCaller) Format() string { return "json" }
func (*localSearchTimeCaller) DryRun() bool   { return false }
func (*localSearchTimeCaller) Fields() string { return "" }
func (*localSearchTimeCaller) JQ() string     { return "" }

func runLocalSearchTimeCLI(t *testing.T, caller *localSearchTimeCaller, args ...string) (stdout string, code int, err error) {
	t.Helper()
	helpers.InitDepsForTest(t, caller)
	root := newPlatformCoverageRoot()
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetErr(io.Discard)
	root.SetArgs(args)
	executed, err := corecmd.ExecuteCForTest(root)
	if err != nil {
		return out.String(), apperrors.ExitCode(err), err
	}
	code, _, err = output.EmitStoredResult(executed)
	return out.String(), code, err
}

func TestCrossPlatformCoverageLocalSearchTimeWindows(t *testing.T) {
	testseam.Swap(t, &time.Local, time.FixedZone("UTC+08", 8*60*60))
	dayStart := time.Date(2026, 11, 19, 16, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name       string
		command    []string
		local, utc []string
		duration   time.Duration
	}{
		{"messages", []string{"chat", "+search-msg", "--no-enrich", "--no-reactions"}, []string{"--start", "2026-11-20"},
			[]string{"--start", "2026-11-19T16:00:00Z", "--end", "2026-11-20T15:59:59.999Z"}, 24 * time.Hour},
		{"minutes", []string{"minutes", "+search", "--scope", "mine"}, []string{"--start", "2026-11-20"},
			[]string{"--start", "2026-11-19T16:00:00Z", "--end", "2026-11-20T15:59:59.999Z"}, 24 * time.Hour},
		{"mail", []string{"mail", "+search-mail", "--email", "mail@example.invalid"}, []string{"--start", "2026-11-20 00:00", "--end", "2026-11-20 12:00"},
			[]string{"--start", "2026-11-19T16:00:00Z", "--end", "2026-11-20T04:00:00Z"}, 12 * time.Hour},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var wire map[string]any
			var result map[string]any
			for _, bounds := range [][]string{tc.local, tc.utc} {
				caller := &localSearchTimeCaller{fixtureStart: dayStart.UnixMilli(), fixtureEnd: dayStart.Add(tc.duration).UnixMilli() - 1}
				args := append(append([]string{}, tc.command...), bounds...)
				stdout, code, err := runLocalSearchTimeCLI(t, caller, args...)
				if code != 0 || err != nil || len(caller.args) != 1 {
					t.Fatalf("%v: code=%d err=%v calls=%v output=%q", args, code, err, caller.args, stdout)
				}
				for _, id := range []string{"first", "last"} {
					if !strings.Contains(stdout, `"`+id+`"`) {
						t.Fatalf("%v: missing %q in %s", args, id, stdout)
					}
				}
				for _, id := range []string{"before", "after"} {
					if strings.Contains(stdout, `"`+id+`"`) {
						t.Fatalf("%v: out-of-range %q in %s", args, id, stdout)
					}
				}
				var payload map[string]any
				if err := json.Unmarshal([]byte(stdout), &payload); err != nil {
					t.Fatalf("%v returned invalid JSON: %v", args, err)
				}
				if data, ok := payload["data"].(map[string]any); ok {
					payload = data
				}
				if wire != nil && (!reflect.DeepEqual(wire, caller.args[0]) || !reflect.DeepEqual(result, payload)) {
					t.Fatalf("UTC differs: wire=%v, output=%v", caller.args[0], payload)
				}
				wire, result = caller.args[0], payload
			}
		})
	}
}

func TestCrossPlatformCoverageLocalSearchTimeAtMe(t *testing.T) {
	testseam.Swap(t, &time.Local, time.FixedZone("UTC+08", 8*60*60))
	now := time.Date(2026, 11, 21, 0, 1, 0, 0, time.Local)
	testseam.Swap(t, &atMeNow, func() time.Time { return now })
	for _, tc := range []struct {
		flags []string
		start time.Time
		code  int
	}{
		{[]string{"--days", "2"}, now.AddDate(0, 0, -2), 0},
		{[]string{"--start", "2026-11-20"}, time.Date(2026, 11, 20, 0, 0, 0, 0, time.Local), 0},
		{[]string{"--days", "2", "--start", "2026-11-20"}, time.Time{}, 3},
		{[]string{"--start", ""}, time.Time{}, 3},
		{[]string{"--start", "2026-11-22"}, time.Time{}, 3},
	} {
		caller := &localSearchTimeCaller{}
		args := append([]string{"chat", "+at-me", "--no-reactions"}, tc.flags...)
		_, code, err := runLocalSearchTimeCLI(t, caller, args...)
		if code != tc.code {
			t.Fatalf("%v: exit=%d want %d: %v", args, code, tc.code, err)
		}
		if tc.code != 0 {
			if len(caller.args) != 0 {
				t.Fatalf("%v called MCP: %v", args, caller.args)
			}
			continue
		}
		if len(caller.args) != 1 || caller.args[0]["startTime"] != tc.start.UnixMilli() || caller.args[0]["endTime"] != now.UnixMilli() {
			t.Fatalf("%v: calls=%v", args, caller.args)
		}
	}
}

func TestCrossPlatformCoverageLocalSearchTimeLegacyMailKQL(t *testing.T) {
	caller := &localSearchTimeCaller{}
	query := "subject:old OR from:fixture"
	_, code, err := runLocalSearchTimeCLI(t, caller, "mail", "+search-mail", "--email", "mail@example.invalid", "--query", query)
	if code != 0 || err != nil || len(caller.args) != 1 || caller.args[0]["query"] != query {
		t.Fatalf("legacy query changed: calls=%v err=%v", caller.args, err)
	}
}

func TestCrossPlatformCoverageLocalSearchTimeRejectsBeforeLookup(t *testing.T) {
	for _, args := range [][]string{
		{"chat", "+search-msg", "--group", "fixture group", "--start", "2026-02-30"},
		{"chat", "+search-msg", "--start", "2026-11-21", "--end", "2026-11-20"},
		{"minutes", "+search", "--end", "2026-02-30"},
		{"mail", "+search-mail", "--start", "bad"},
		{"mail", "+search-mail", "--end", " "},
		{"mail", "+search-mail", "--start", " "},
		{"mail", "+search-mail", "--start", "2026-11-20T12:00:00Z", "--end", "2026-11-20T12:00:00Z"},
		{"chat", "+at-me", "--start", "bad"},
	} {
		caller := &localSearchTimeCaller{}
		_, code, err := runLocalSearchTimeCLI(t, caller, args...)
		if code != 3 || len(caller.args) != 0 {
			t.Fatalf("%v: err=%v calls=%v", args, err, caller.args)
		}
	}
}

func TestCrossPlatformCoverageLocalSearchTimeMailQueryComposition(t *testing.T) {
	testseam.Swap(t, &time.Local, time.FixedZone("UTC+08", 8*60*60))
	for _, tc := range []struct {
		flags map[string]string
		want  string
	}{
		{map[string]string{"query": "subject:old OR from:fixture", "start": "2026-11-20"},
			"(subject:old OR from:fixture) AND date>=2026-11-19T16:00:00Z AND date<2026-11-20T16:00:00Z"},
		{map[string]string{"query": "周报", "start": "2026-11-20"},
			`(subject:"周报" OR body:"周报") AND date>=2026-11-19T16:00:00Z AND date<2026-11-20T16:00:00Z`},
		{map[string]string{"start": "2026-11-20T12:00:00+08:00"}, "date>=2026-11-20T04:00:00Z"},
		{map[string]string{"end": "2026-11-20"}, "date<2026-11-20T16:00:00Z"},
	} {
		rt := smartMailRuntimeForCoverage(t, SearchMail, tc.flags)
		if got, err := searchMailQuery(rt); err != nil || got != tc.want {
			t.Fatalf("%v: query=%q want %q err=%v", tc.flags, got, tc.want, err)
		}
	}
}

func TestCrossPlatformCoverageLocalSearchTimeMailParserRejectsDirectCalls(t *testing.T) {
	for _, tc := range []struct {
		flags map[string]string
		want  string
	}{
		{map[string]string{"query": " ", "start": "2026-11-20"}, "--query"},
		{map[string]string{"start": " "}, "--start"},
		{map[string]string{"end": " "}, "--end"},
	} {
		rt := smartMailRuntimeForCoverage(t, SearchMail, tc.flags)
		if _, err := searchMailQuery(rt); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("parser accepted or misclassified %v: %v", tc.flags, err)
		}
		if err := SearchMail.Execute(rt); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("execution did not retain the parser rejection for %v: %v", tc.flags, err)
		}
	}
}
