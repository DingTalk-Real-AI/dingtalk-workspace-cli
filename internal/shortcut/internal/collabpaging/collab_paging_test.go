// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0

package collabpaging

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"testing"

	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/helpers"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/shortcut"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/pkg/edition"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/pkg/paging"
	"github.com/spf13/cobra"
)

func TestCrossPlatformCoverageCollabListEmptyPagesAfterRows(t *testing.T) {
	cmd := &cobra.Command{Use: "list"}
	ctx, _ := output.WithResultStore(context.Background())
	cmd.SetContext(ctx)
	output.SetCommandRollout(cmd, output.RolloutUnifiedActive)
	rt := shortcut.RuntimeContextForTest(cmd, shortcut.Shortcut{})
	helpers.InitDepsForTest(t, collabCaller{})
	calls := 0
	err := List(rt, "rows", "next", paging.Options{}, func(_ context.Context, cursor string) (Rows, string, error) {
		calls++
		if cursor == "" {
			return Rows{{"id": "first"}}, "1", nil
		}
		return Rows{}, strconv.Itoa(calls), nil
	})
	var failure *helpers.PagedReadFailure
	var api *apperrors.Error
	if calls != 4 || apperrors.ExitCode(err) != 1 || !errors.As(err, &failure) || !errors.As(err, &api) || api.Reason != "empty_pages" {
		t.Fatalf("calls=%d err=%v", calls, err)
	}
	data := failure.PartialResult
	rows, _ := data["rows"].(Rows)
	if _, retry := data["retryCursor"]; retry || data["complete"] != false || data["stopReason"] != "empty_pages" ||
		data["count"] != 1 || len(rows) != 1 || rows[0]["id"] != "first" {
		t.Fatalf("unexpected partial result: %v", data)
	}
}

func TestCrossPlatformCoverageCollabList(t *testing.T) {
	d := shortcut.Shortcut{}
	Enable(&d)
	for _, flag := range d.Flags {
		if !strings.Contains(flag.Desc, d.Constraints[0].Description) {
			t.Fatalf("--%s help omits the paging rule: %q", flag.Name, flag.Desc)
		}
	}
	cmd := &cobra.Command{Use: "list"}
	ctx, _ := output.WithResultStore(context.Background())
	cmd.SetContext(ctx)
	cmd.Flags().Bool("page-all", false, "")
	cmd.Flags().Int("page-limit", 50, "")
	rt := shortcut.RuntimeContextForTest(cmd, d)
	if d.Validate(rt) != nil || !Options(rt, "").SinglePage {
		t.Fatal("single")
	}
	_ = cmd.Flags().Set("page-limit", "2")
	if d.Validate(rt) == nil {
		t.Fatal("unpaired")
	}
	d.Validate = func(*shortcut.RuntimeContext) error { return errors.New("product") }
	Enable(&d)
	_ = cmd.Flags().Set("page-all", "true")
	if err := d.Validate(rt); err == nil || err.Error() != "product" {
		t.Fatal(err)
	}
	if Single(map[string]any{}, true)["stopReason"] != "complete" || Single(map[string]any{}, false)["complete"] != false {
		t.Fatal("single page")
	}
	cause := errors.New("offline")
	for _, first := range []bool{true, false} {
		err := List(rt, "rows", "next", Options(rt, ""), func(_ context.Context, c string) (Rows, string, error) {
			if first || c != "" {
				return nil, "", cause
			}
			return Rows{{"id": "one"}}, "two", nil
		})
		if err == nil {
			t.Fatal("missing failure")
		}
	}
	cmd2 := &cobra.Command{Use: "list"}
	cmd2.SetContext(ctx)
	rt2 := shortcut.RuntimeContextForTest(cmd2, d)
	helpers.InitDepsForTest(t, collabCaller{})
	_ = List(rt2, "rows", "next", paging.Options{SinglePage: true}, func(context.Context, string) (Rows, string, error) { return Rows{}, "two", nil })
}

type collabCaller struct{ edition.ToolCaller }

func (collabCaller) Format() string { return "json" }
func (collabCaller) Fields() string { return "" }
func (collabCaller) JQ() string     { return "" }
func (collabCaller) DryRun() bool   { return false }
