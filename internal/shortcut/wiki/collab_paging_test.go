// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0

package wiki

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/helpers"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/shortcut"
)

func TestCrossPlatformCoverageCollabWikiPageLimitContract(t *testing.T) {
	for _, cmd := range []shortcut.Shortcut{SpaceList, NodeList, NodeSearch, FeedList} {
		if !slices.ContainsFunc(cmd.Constraints, func(c shortcut.Constraint) bool {
			return c.Kind == shortcut.ConstraintCustom && slices.Equal(c.Flags, []string{"page-all", "page-limit"}) && strings.Contains(c.Description, "--page-limit 仅与 --page-all") && strings.Contains(c.Description, "大于 0")
		}) {
			t.Fatalf("%s does not publish the page-limit constraint", cmd.Command)
		}
		for _, name := range []string{"page-all", "page-limit"} {
			if !slices.ContainsFunc(cmd.Flags, func(f shortcut.Flag) bool {
				return f.Name == name && strings.Contains(f.Desc, wikiPageLimitRule)
			}) {
				t.Fatalf("%s --%s missing help", cmd.Command, name)
			}
		}
	}
	for _, args := range [][]string{{"--page-limit", "2"}, {"--page-all", "--page-limit", "0"}} {
		c := &wikiCoverageCaller{}
		_, err := runWikiCoverageCLI(t, c, append([]string{"+space-list"}, args...)...)
		if apperrors.ExitCode(err) != 3 || len(c.calls) != 0 {
			t.Fatalf("%v: %v (%d calls)", args, err, len(c.calls))
		}
	}
}

func TestCrossPlatformCoverageCollabWikiEmptyPages(t *testing.T) {
	const tool = "wiki/list_wikiSpaces"
	empty := []string{
		`{"wikiSpaces":[],"hasMore":true,"nextCursor":"a"}`,
		`{"wikiSpaces":[],"hasMore":true,"nextCursor":"b"}`,
		`{"wikiSpaces":[],"hasMore":true,"nextCursor":"c"}`,
	}
	for _, count := range []int{0, 1} {
		pages := empty
		if count == 1 {
			pages = append([]string{`{"wikiSpaces":[{"workspaceId":"w"}],"hasMore":true,"nextCursor":"first"}`}, empty...)
		}
		c := &wikiCoverageCaller{responses: map[string][]string{tool: pages}}
		out, err := runWikiCoverageCLI(t, c, "+space-list", "--page-all")
		var failure *helpers.PagedReadFailure
		if len(c.calls) != len(pages) || out != nil || apperrors.ExitCode(err) != 1 || !errors.As(err, &failure) {
			t.Fatalf("calls=%d data=%v err=%v", len(c.calls), out, err)
		}
		data := failure.PartialResult
		rows, _ := data["spaces"].([]map[string]any)
		if _, retry := data["retryCursor"]; retry || data["stopReason"] != "empty_pages" || data["complete"] != false ||
			data["count"] != count || len(rows) != count || (count == 1 && rows[0]["workspaceId"] != "w") {
			t.Fatalf("unexpected partial result: %v", data)
		}
	}
}

func TestCrossPlatformCoverageCollabWikiDeadline(t *testing.T) {
	for _, prior := range []bool{false, true} {
		cmd := corecmd.New(shortcut.FromShortcut(SpaceList))
		if err := cmd.Flags().Set("page-all", "true"); err != nil {
			t.Fatal(err)
		}
		rt := shortcut.RuntimeContextForTest(cmd, SpaceList)
		items, page, err := collectWikiPages(rt, "wiki/list_wikiSpaces", 20, []string{"wikiSpaces"}, func(_ context.Context, cursor string, _ int) (map[string]any, error) {
			if prior && cursor == "" {
				return map[string]any{"wikiSpaces": []any{map[string]any{"workspaceId": "w"}}, "hasMore": true, "nextCursor": "resume"}, nil
			}
			return nil, context.DeadlineExceeded
		})
		if !prior {
			if apperrors.ExitCode(err) != 1 || !errors.Is(err, context.DeadlineExceeded) || page != nil {
				t.Fatalf("first page timeout: %v %v", err, page)
			}
			continue
		}
		out := map[string]any{}
		addWikiPagination(out, page)
		if err != nil || len(items) != 1 || out["complete"] != false || out["stopReason"] != "deadline" || out["nextCursor"] != "resume" {
			t.Fatalf("resume after timeout: %v %v", out, err)
		}
	}
}

func TestCrossPlatformCoverageCollabWiki(t *testing.T) {
	c := &wikiCoverageCaller{errors: map[string][]error{"wiki/list_wikiSpaces": {nil, errors.New("offline")}}, responses: map[string][]string{"wiki/list_wikiSpaces": {`{"wikiSpaces":[{"workspaceId":"a"}],"hasMore":true,"nextCursor":"c2"}`}}}
	if _, err := runWikiCoverageCLI(t, c, "+space-list", "--page-limit", "2"); err == nil {
		t.Fatal("unpaired limit")
	}
	_, err := runWikiCoverageCLI(t, c, "+space-list", "--page-all")
	var f *helpers.PagedReadFailure
	if !errors.As(err, &f) || f.PartialResult["count"] != 1 || f.PartialResult["spaces"] == nil || f.PartialResult["requestedType"] != "orgWikiSpace" {
		t.Fatalf("%T %v", err, err)
	}
}
