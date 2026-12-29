// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0

package mock_mcp_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/app"
)

// The Skill resolves "dws" via PATH. Run that child as the CLI instead of the
// Go test driver, without relying on a shell wrapper or an installed binary.
func TestMain(m *testing.M) {
	name := filepath.Base(os.Args[0])
	if os.Getenv(mockMCPSmokeHelperEnv) == "1" && (name == "dws" || name == "dws.exe") {
		os.Args = append([]string{"dws", "--token", "ci-smoke-token"}, os.Args[1:]...)
		os.Exit(app.Execute())
	}
	os.Exit(m.Run())
}

// Only the MCP responses are fixtures. The Skill invokes the real CLI entrypoint
// for both book discovery and every page, including its sorting/filtering step.
func TestMockMCPSmoke_CalendarAgenda(t *testing.T) {
	bin := t.TempDir()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	name := "dws"
	link := os.Symlink
	if runtime.GOOS == "windows" {
		name, link = "dws.exe", os.Link
	}
	if err := link(exe, filepath.Join(bin, name)); err != nil {
		t.Fatal(err)
	}
	script, err := filepath.Abs("../../skills/multi/dingtalk-calendar/scripts/calendar_today_agenda.py")
	if err != nil {
		t.Fatal(err)
	}
	const (
		owned = `{"calendarId":"mine","type":"primary","privilege":"owner"}`
		alias = `{"id":"mine","type":"shared","privilege":"owner"}`
		bad   = `{"summary":"missing id"}`
		empty = `{"attendees":null,"categories":null,"meetingRooms":null,"reminders":null}`
		first = `{"id":"a","start":{"dateTime":"2026-11-24T09:00:00+08:00"},"end":{"dateTime":"2026-11-24T10:00:00+08:00"}}`
		point = `{"id":"b","start":{"dateTime":"2026-11-24T10:00:00+08:00"},"end":{"dateTime":"2026-11-24T10:00:00+08:00"}}`
	)
	for _, tc := range []struct {
		name, book, rows, next, failure string
		wantIDs                         []string
	}{
		{"missing id", owned, bad, "", "第 1 页第 1 条", nil},
		{"mixed", owned, point + "," + bad + "," + first, "", "第 1 页第 2 条", []string{"a", "b"}},
		{"empty", owned, "", "", "", nil},
		{"terminal placeholder", owned, empty, "", "", nil},
		{"second page", owned, first, bad + "," + point, "第 2 页第 1 条", []string{"a", "b"}},
		{"continue after bad page", owned, bad, point, "第 1 页第 1 条", []string{"b"}},
		{"book id alias", alias, point, "", "", []string{"b"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var req struct {
					ID     any
					Params struct {
						Name      string
						Arguments map[string]any
					}
				}
				if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
					t.Error(err)
					return
				}
				args := req.Params.Arguments
				var result string
				switch {
				case req.Params.Name == "list_calendars":
					result = "[" + tc.book + `,{"calendarId":"other","type":"shared","privilege":"reader"}]`
				case req.Params.Name != "list_calendar_events" || args["calendarId"] != "mine":
					t.Errorf("unexpected request: %+v", req.Params)
					return
				case args["cursor"] == nil && tc.next != "":
					result = `{"events":[` + tc.rows + `],"hasMore":true,"nextCursor":"page2"}`
				case args["cursor"] == "page2" && tc.next != "":
					result = `{"events":[` + tc.next + `],"hasMore":false}`
				case args["cursor"] == nil:
					result = `{"events":[` + tc.rows + `],"hasMore":false}`
				default:
					t.Errorf("unexpected cursor: %v", args)
					return
				}
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(map[string]any{
					"jsonrpc": "2.0", "id": req.ID,
					"result": map[string]any{"content": []map[string]string{{
						"type": "text", "text": `{"success":true,"result":` + result + "}",
					}}},
				})
			}))
			defer server.Close()
			ctx, cancel := context.WithTimeout(context.Background(), mockMCPCLIExecutionTimeout)
			defer cancel()
			cmd := exec.CommandContext(ctx, "python3", "-B", script,
				"--start", "2026-11-24T00:00:00+08:00", "--end", "2026-11-25T00:00:00+08:00", "--format", "json")
			cmd.Dir = bin
			cmd.Env = append(isolatedCLIEnv(t, map[string]string{
				"DINGTALK_CALENDAR_MCP_URL": server.URL + "/mcp/calendar",
				"PYTHONUTF8":                "1",
				"DO_NOT_TRACK":              "1",
				"DWS_NO_UPDATE_CHECK":       "1",
			}), "PATH="+bin)
			out, err := cmd.Output()
			var report struct {
				Complete  bool
				Calendars []struct {
					Complete bool
					Pages    int
				}
				Events   []struct{ EventID string }
				Failures []struct{ Stage, Message, CalendarID string }
			}
			wantExit, pages := 0, 1
			if tc.failure != "" {
				wantExit = 1
			}
			if tc.next != "" {
				pages++
			}
			if json.Unmarshal(out, &report) != nil || cmd.ProcessState.ExitCode() != wantExit ||
				report.Complete != (wantExit == 0) || len(report.Calendars) != 1 ||
				report.Calendars[0].Complete != report.Complete || report.Calendars[0].Pages != pages ||
				len(report.Failures) != wantExit {
				t.Fatalf("exit=%v err=%v report=%s", cmd.ProcessState, err, out)
			}
			if tc.failure != "" {
				f := report.Failures[0]
				if f.Stage != "event" || f.CalendarID != "mine" || !strings.Contains(f.Message, tc.failure) {
					t.Fatalf("wrong failure location: %+v", f)
				}
			}
			var ids []string
			for _, event := range report.Events {
				ids = append(ids, event.EventID)
			}
			if !slices.Equal(ids, tc.wantIDs) {
				t.Fatalf("events=%v want=%v", ids, tc.wantIDs)
			}
		})
	}
}
