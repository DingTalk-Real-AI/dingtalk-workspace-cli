// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0

package drive

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/helpers"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/shortcut"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/pkg/edition"
)

type collabDriveAuth struct{ driveCoverageCaller }

func (*collabDriveAuth) CallTool(context.Context, string, string, map[string]any) (*edition.ToolResult, error) {
	return nil, apperrors.NewAuth("expired")
}

func TestCrossPlatformCoverageCollabDrive(t *testing.T) {
	const first = `{"success":true,"documents":[{"nodeId":"a"}],"hasMore":true,"nextPageToken":"n"}`
	args := []string{"--query", "x", "--page-all", "--page-limit", "2", "--cursor", "c"}
	c := &driveCoverageCaller{responses: map[string][]string{"search_documents": {first, "__ERROR__"}}}
	err := runDriveCoverage(t, SearchDocs, c, args...)
	var failure *helpers.PagedReadFailure
	if !errors.As(err, &failure) || failure.PartialResult["count"] != 1 || c.calls[1].args["pageToken"] != "n" {
		t.Fatalf("%v %v", err, c.calls)
	}
	for _, call := range c.calls {
		if _, sent := call.args["pageSize"]; sent {
			t.Fatal("an omitted --limit must leave pageSize to the server")
		}
	}
	if runDriveCoverage(t, SearchDocs, c, "--query", "x", "--limit", "0") == nil {
		t.Fatal("an explicit zero must not be treated as an omitted limit")
	}
	if runDriveCoverage(t, SearchDocs, c, "--query", "x", "--page-all", "--limit", "31") == nil {
		t.Fatal("bad page size")
	}
	if runDriveCoverage(t, SearchDocs, c, "--query", "x", "--page-limit", "2") == nil {
		t.Fatal("unpaired limit")
	}
	helpers.InitDepsForTest(t, &collabDriveAuth{})
	cmd := corecmd.New(shortcut.FromShortcut(SearchDocs))
	cmd.SetArgs([]string{"--query", "x"})
	if err := corecmd.ExecuteForTest(cmd); apperrors.ExitCode(err) != 2 {
		t.Fatal(err)
	}
}

func TestCrossPlatformCoverageDriveTotalLimit(t *testing.T) {
	for _, tc := range []struct {
		cmd                    shortcut.Shortcut
		tool, key, size, token string
		max                    int
		args                   []string
	}{
		{List, "list_files", "files", "maxResults", "nextToken", 50, []string{"--folder", "root"}},
		{SearchDocs, "search_documents", "docs", "pageSize", "pageToken", 30, []string{"--query", "方案"}},
	} {
		t.Run(tc.cmd.Command, func(t *testing.T) {
			page := func(start, count int, next string) string {
				rows := make([]map[string]string, count)
				for i := range rows {
					rows[i] = map[string]string{"nodeId": fmt.Sprint(start + i)}
				}
				return driveJSON(map[string]any{"success": true, tc.key: rows, "hasMore": next != "", "nextCursor": next})
			}
			for _, flags := range [][]string{{"--limit", "0"}, {"--limit", "-1"}, {"--limit", "501"}, {"--limit", "60", "--page-all"}, {"--limit", "60", "--page-limit", "2"}} {
				c := &driveCoverageCaller{}
				err := runDriveCoverage(t, tc.cmd, c, append(tc.args, flags...)...)
				if err == nil || len(c.calls) != 0 {
					t.Fatalf("accepted %v: %v, calls=%v", flags, err, c.calls)
				}
			}
			args := append(tc.args, "--limit", "60", "--cursor", "first")
			first := page(0, tc.max, "p2")
			// A repeated item can push the 60th unique result into a third page.
			pages := []string{first, page(tc.max-1, tc.max, "p3")}
			if tc.max == 30 {
				pages = append(pages, page(59, tc.max, "p4"))
			}
			sparse := make([]string, driveLimitPages)
			for i := range sparse {
				sparse[i] = page(i, 1, fmt.Sprintf("p%d", i+2))
			}
			for _, test := range []struct {
				name       string
				pages      []string
				count      int
				stop, next string
			}{
				{"within page", pages, 60, "max_items", ""},
				{"within last page", []string{first, page(tc.max, 59-tc.max, "p3"), page(59, 2, "")}, 60, "max_items", ""},
				{"short result", []string{first, page(tc.max, 2, "")}, tc.max + 2, "complete", ""},
				{"page boundary", []string{first, page(tc.max, 60-tc.max, "safe")}, 60, "max_items", "safe"},
				{"exhausted", []string{first, page(tc.max, 60-tc.max, "")}, 60, "complete", ""},
				{"budget", sparse, driveLimitPages, "page_limit", "p21"},
			} {
				t.Run(test.name, func(t *testing.T) {
					c := &driveCoverageCaller{responses: map[string][]string{tc.tool: test.pages}}
					raw, err := runDriveCoverageRaw(t, tc.cmd, c, args...)
					if err != nil || len(c.calls) != len(test.pages) {
						t.Fatalf("calls=%d err=%v", len(c.calls), err)
					}
					for i, call := range c.calls {
						cursor := fmt.Sprintf("p%d", i+1)
						if i == 0 {
							cursor = "first"
						}
						if call.args[tc.size] != tc.max || call.args[tc.token] != cursor || call.args["parentId"] != nil || (tc.key == "docs" && call.args["keyword"] != "方案") {
							t.Fatalf("page %d: %v", i+1, call.args)
						}
					}
					var out struct{ Data map[string]any }
					if err := json.Unmarshal([]byte(raw), &out); err != nil {
						t.Fatal(err)
					}
					d := out.Data
					rows, _ := d[tc.key].([]any)
					next, _ := d["nextCursor"].(string)
					if len(rows) != test.count || d["count"] != float64(test.count) || d["complete"] != (test.stop == "complete") || d["hasMore"] != (test.stop != "complete") || d["stopReason"] != test.stop || next != test.next {
						t.Fatalf("wrong page result: %v", d)
					}
					if test.stop == "max_items" && next == "" && (!strings.Contains(fmt.Sprint(d["warnings"]), "--page-all") || strings.Contains(raw, "nextToken")) {
						t.Fatalf("unsafe continuation: %s", raw)
					}
					for i, row := range rows {
						if row.(map[string]any)["nodeId"] != fmt.Sprint(i) {
							t.Fatalf("item %d: %v", i, row)
						}
					}
				})
			}
			c := &driveCoverageCaller{responses: map[string][]string{tc.tool: {first, "__ERROR__"}}}
			err := runDriveCoverage(t, tc.cmd, c, args...)
			var failure *helpers.PagedReadFailure
			if !errors.As(err, &failure) || failure.PartialResult["complete"] != false || failure.PartialResult["retryCursor"] != "p2" || failure.PartialResult["count"] != tc.max {
				t.Fatalf("missing partial result: %v, %v", failure, err)
			}
		})
	}
}

func TestCrossPlatformCoverageCollabDriveEmptyPagesAfterDocs(t *testing.T) {
	c := &driveCoverageCaller{responses: map[string][]string{"search_documents": {
		`{"success":true,"documents":[{"nodeId":"a"}],"hasMore":true,"nextPageToken":"1"}`,
		`{"success":true,"documents":[],"hasMore":true,"nextPageToken":"2"}`,
		`{"success":true,"documents":[],"hasMore":true,"nextPageToken":"3"}`,
		`{"success":true,"documents":[],"hasMore":true,"nextPageToken":"4"}`,
	}}}
	err := runDriveCoverage(t, SearchDocs, c, "--query", "x", "--page-all")
	var failure *helpers.PagedReadFailure
	var api *apperrors.Error
	if len(c.calls) != 4 || apperrors.ExitCode(err) != 1 || !errors.As(err, &failure) || !errors.As(err, &api) || api.Reason != "drive_pagination_empty_pages" {
		t.Fatalf("calls=%d err=%v", len(c.calls), err)
	}
	data := failure.PartialResult
	rows, _ := data["docs"].([]map[string]any)
	if _, retry := data["retryCursor"]; retry || data["complete"] != false || data["stopReason"] != "empty_pages" ||
		data["count"] != 1 || len(rows) != 1 || rows[0]["nodeId"] != "a" {
		t.Fatalf("unexpected partial result: %v", data)
	}
}

func TestCrossPlatformCoverageCollabSearchDocsLimit(t *testing.T) {
	const last = `{"success":true,"documents":[],"hasMore":false}`
	c := &driveCoverageCaller{responses: map[string][]string{"search_documents": {last, last}}}
	if err := runDriveCoverage(t, SearchDocs, c, "--query", "x"); err != nil {
		t.Fatal(err)
	}
	if _, present := c.calls[0].args["pageSize"]; present {
		t.Fatal("unexpected pageSize without --limit")
	}
	if err := runDriveCoverage(t, SearchDocs, c, "--query", "x", "--limit", "7"); err != nil {
		t.Fatal(err)
	}
	if got := c.calls[1].args["pageSize"]; got != 7 {
		t.Fatalf("explicit pageSize = %v, want 7", got)
	}
}

func TestCrossPlatformCoverageCollabSearchDocsServerPageSize(t *testing.T) {
	const pages = 17
	const size = 30
	responses := make([]string, pages)
	for i := range responses {
		docs := make([]map[string]string, size)
		for j := range docs {
			docs[j] = map[string]string{"nodeId": fmt.Sprintf("doc-%d-%d", i, j)}
		}
		page := map[string]any{"success": true, "documents": docs, "hasMore": i+1 < pages}
		if i+1 < pages {
			page["nextPageToken"] = fmt.Sprintf("c%d", i+1)
		}
		responses[i] = driveJSON(page)
	}
	c := &driveCoverageCaller{responses: map[string][]string{"search_documents": responses}}
	raw, err := runDriveCoverageRaw(t, SearchDocs, c, "--query", "x", "--page-all")
	if err != nil || len(c.calls) != pages {
		t.Fatalf("read %d pages: %v", len(c.calls), err)
	}
	for i, call := range c.calls {
		if _, sent := call.args["pageSize"]; sent || (i > 0 && call.args["pageToken"] != fmt.Sprintf("c%d", i)) {
			t.Fatalf("page %d: %v", i+1, call.args)
		}
	}
	var envelope struct {
		Data struct {
			Count      int
			Docs       []map[string]any
			Complete   bool
			StopReason string
		}
	}
	if err := json.Unmarshal([]byte(raw), &envelope); err != nil {
		t.Fatal(err)
	}
	data := envelope.Data
	if !data.Complete || data.StopReason != "complete" || data.Count != pages*size || len(data.Docs) != pages*size {
		t.Fatalf("count=%d docs=%d complete=%t stop=%s", data.Count, len(data.Docs), data.Complete, data.StopReason)
	}
}

func TestCrossPlatformCoverageCollabDriveManualPage(t *testing.T) {
	for _, tc := range []struct {
		page     map[string]any
		complete bool
	}{
		{map[string]any{}, false},
		{map[string]any{"hasMore": true, "nextToken": "t"}, false},
		{map[string]any{"hasMore": false}, true},
	} {
		out := map[string]any{}
		addDrivePagination(out, tc.page)
		if out["complete"] != tc.complete || out["warnings"] == nil || out["stopReason"] == nil {
			t.Fatal(out)
		}
	}
}
