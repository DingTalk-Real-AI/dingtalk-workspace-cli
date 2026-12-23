// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0

// Package collabpaging projects validated collaboration lists onto the CLI's
// existing paging and failure contracts. Product adapters own wire validation.
package collabpaging

import (
	"context"
	"fmt"

	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/helpers"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/shortcut"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/pkg/paging"
)

type Rows = []map[string]any

const pageLimitRule = "--page-limit 仅与 --page-all 一起使用，范围 1-500"

func Enable(commands ...*shortcut.Shortcut) {
	for _, cmd := range commands {
		cmd.Flags = append(cmd.Flags,
			shortcut.Flag{Name: "page-all", Type: shortcut.FlagBool, Desc: "自动翻页，结果含 complete、stopReason、warnings。" + pageLimitRule},
			shortcut.Flag{Name: "page-limit", Type: shortcut.FlagInt, Default: "50", Desc: "最多请求页数。" + pageLimitRule},
		)
		cmd.Constraints = append(cmd.Constraints, shortcut.Constraint{Kind: shortcut.ConstraintCustom, Flags: []string{"page-all", "page-limit"}, Description: pageLimitRule})
		validate := cmd.Validate
		cmd.Validate = func(rt *shortcut.RuntimeContext) error {
			if rt.Changed("page-limit") && (!rt.Bool("page-all") || rt.Int("page-limit") < 1 || rt.Int("page-limit") > 500) {
				return fmt.Errorf(pageLimitRule)
			}
			if validate != nil {
				return validate(rt)
			}
			return nil
		}
	}
}

func Single(data map[string]any, complete bool) map[string]any {
	reason := paging.StopSinglePage
	if complete {
		reason = paging.StopComplete
	}
	helpers.AddPagingOutcome(data, paging.Result{Complete: complete, StopReason: reason})
	return data
}

func Failure(rt *shortcut.RuntimeContext, r paging.Result, data map[string]any) error {
	if r.Pages == 0 {
		return r.Err
	}
	helpers.AddPagingOutcome(data, r)
	if r.LastCursor != "" {
		data["retryCursor"] = r.LastCursor
	}
	return shortcut.PagedReadFailure(rt, r.Err, data)
}

// List accepts only validated pages. A product that cannot prove exhaustion
// must supply a continuation, or return its own response error.
func List(rt *shortcut.RuntimeContext, key, legacyNext string, opts paging.Options, fetch func(context.Context, string) (Rows, string, error)) error {
	rows := Rows{}
	result := paging.FetchAll(rt.Command().Context(), func(ctx context.Context, cursor string) (paging.Page, error) {
		items, next, err := fetch(ctx, cursor)
		if err != nil {
			return paging.Page{}, err
		}
		rows = append(rows, items...)
		return paging.Page{Collected: len(items), NextCursor: next, Exhausted: next == ""}, nil
	}, opts)
	data := map[string]any{key: rows, "count": len(rows)}
	operation := rt.Command().CommandPath()
	result.Err = helpers.PagingError(result, operation)
	// Prior rows do not prove exhaustion or give us a safe resume cursor.
	if result.StopReason == paging.StopEmptyPages && result.Err == nil {
		result.Err = apperrors.NewAPI("列表连续返回空页，无法确认分页结束",
			apperrors.WithOperation(operation), apperrors.WithFailureStage("pagination"),
			apperrors.WithReason(string(result.StopReason)), apperrors.WithExecutionStarted(true))
	}
	if result.Err != nil {
		return Failure(rt, result, data)
	}
	helpers.AddPagingOutcome(data, result)
	meta := helpers.PagingMeta(result)
	if result.LastCursor != "" && !output.UsesUnifiedResult(rt.Command()) {
		data[legacyNext] = result.LastCursor
	}
	return rt.OutputWithMeta(data, meta)
}

func Options(rt *shortcut.RuntimeContext, cursor string) paging.Options {
	return paging.Options{SinglePage: !rt.Bool("page-all"), PageLimit: rt.Int("page-limit"), InitialCursor: cursor}
}
