// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0

package helpers

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/whiteboard"
	"github.com/spf13/cobra"
)

func TestCrossPlatformCoverageCollabWhiteboardStops(t *testing.T) {
	for _, tc := range []struct {
		name, stop       string
		pages, templates int
	}{
		{"empty_pages", "empty_pages", 3, 0},
		{"empty_after_template", "empty_pages", 4, 1},
		{"page_limit", "page_limit", 1, 1},
		{"cursor_cycle", "cursor_cycle", 2, 0},
		{"deadline", "deadline", 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := &whiteboardTestCaller{response: func(_ whiteboardTestCall, i int) string {
				next := i + 1
				if tc.stop == "cursor_cycle" {
					next = 1
				}
				items := "[]"
				if i < tc.templates {
					items = `[{"templateId":"a","resourceType":9}]`
				}
				return fmt.Sprintf(`{"success":true,"templates":%s,"hasMore":true,"nextCursor":"%d"}`, items, next)
			}}
			installWhiteboardTestCaller(t, c)
			cmd := &cobra.Command{}
			output.SetCommandRollout(cmd, output.RolloutUnifiedActive)
			args := map[string]any{"pageAll": true}
			if tc.stop == "page_limit" {
				args["maxPages"] = 1
			}
			if tc.stop == "deadline" {
				ctx, cancel := context.WithDeadline(context.Background(), time.Unix(1, 0))
				defer cancel()
				cmd.SetContext(ctx)
			}
			_, err := callWhiteboardTemplateListResult(cmd, whiteboard.PersonalTemplateListTool, args)
			if apperrors.ExitCode(err) != 1 || len(c.calls) != tc.pages {
				t.Fatalf("calls=%d err=%v", len(c.calls), err)
			}
			var failure *PagedReadFailure
			if tc.pages == 0 {
				if errors.As(err, &failure) || !errors.Is(err, context.DeadlineExceeded) {
					t.Fatalf("unexpected first-page timeout: %v", err)
				}
				return
			}
			if !errors.As(err, &failure) || failure.PartialResult["stopReason"] != tc.stop || failure.PartialResult["complete"] != false {
				t.Fatalf("missing stop evidence: %#v", failure)
			}
			rows, ok := failure.PartialResult["templates"].([]any)
			if !ok || len(rows) != tc.templates || (len(rows) > 0 && rows[0].(map[string]any)["templateId"] != "a") {
				t.Fatalf("unexpected templates: %v", rows)
			}
			if _, present := failure.PartialResult["retryCursor"]; tc.stop == "empty_pages" && present {
				t.Fatalf("unsafe retry cursor: %v", failure.PartialResult)
			}
			if tc.stop == "page_limit" && (!strings.Contains(err.Error(), "--max-pages") || failure.PartialResult["retryCursor"] != "1") {
				t.Fatalf("lost page limit context: %#v", failure)
			}
		})
	}
}

func TestCrossPlatformCoverageCollabWhiteboard(t *testing.T) {
	for _, second := range []string{"error", "bad-json", `{"success":true,"result":{"templates":[]}}`} {
		c := &whiteboardTestCaller{format: "json", response: func(_ whiteboardTestCall, i int) string {
			if i == 0 {
				return `{"success":true,"result":{"templates":[{"templateId":"x","resourceType":9}],"hasMore":true,"nextCursor":"2"}}`
			}
			return second
		}, err: func(_ whiteboardTestCall, i int) error {
			if i == 1 && second == "error" {
				return errors.New("offline")
			}
			return nil
		}}
		installWhiteboardTestCaller(t, c)
		cmd := &cobra.Command{}
		output.SetCommandRollout(cmd, output.RolloutUnifiedActive)
		_, err := callWhiteboardTemplateListResult(cmd, whiteboard.PersonalTemplateListTool, map[string]any{"pageAll": true})
		var f *PagedReadFailure
		if !errors.As(err, &f) || len(f.PartialResult["templates"].([]any)) != 1 || f.PartialResult["complete"] != false {
			t.Fatalf("%s: %T %v", second, err, err)
		}
	}
	c := &whiteboardTestCaller{err: func(whiteboardTestCall, int) error { return errors.New("offline") }}
	installWhiteboardTestCaller(t, c)
	if _, err := callWhiteboardTemplateListResult(&cobra.Command{}, whiteboard.PersonalTemplateListTool, nil); err == nil {
		t.Fatal("first failure")
	}
}
