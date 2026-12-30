// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package app

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"reflect"
	"testing"

	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/google/uuid"
	"github.com/spf13/cobra"
)

const (
	availabilityFileA = "252aaa80-73ba-46ee-a113-b49054300f78"
	availabilityFileB = "ea157752-e2ba-4d3e-95e1-73d2334d01bc"
	availabilityFileD = "0edc2b77-d080-4aa3-b838-1af20fa56cd1"
	availabilityTask  = "ecb_24abed33-bfe8-4e0a-b3ea-4ff63767d493_batch1"
)

func availabilitySampleItem(fileID, name, embAvail, embReason string) map[string]any {
	return map[string]any{
		"fileId":       fileID,
		"documentName": name,
		"uploadPhase":  "UNKNOWN",
		"status":       "finish",
		"progress":     100,
		"methods": map[string]any{
			"emb": map[string]any{
				"stage":        "FINISH",
				"progress":     100,
				"availability": embAvail,
				"reason":       embReason,
				"retryAction":  "RECHECK",
			},
			"wiki": map[string]any{
				"stage":        "SKIPPED",
				"progress":     100,
				"availability": "NOT_READY",
				"reason":       "SKIPPED",
				"retryAction":  "RECHECK",
			},
			"graph": map[string]any{
				"stage":        "DISABLED",
				"availability": "DISABLED",
				"reason":       "DISABLED",
			},
		},
	}
}

func TestCrossPlatformCoverageContextItemAvailabilityQueries(t *testing.T) {
	t.Run("single file all three methods preserves UNKNOWN and RECHECK", func(t *testing.T) {
		resp := map[string]any{
			"total": 1,
			"summary": map[string]any{
				"emb":   map[string]any{"UNKNOWN": 1},
				"wiki":  map[string]any{"NOT_READY": 1},
				"graph": map[string]any{"DISABLED": 1},
			},
			"items": []any{availabilitySampleItem(availabilityFileA, "team-smoke.md", "UNKNOWN", "VERSION_UNCONFIRMED")},
		}
		env, calls, err := executeLearningForSpace(t, learningDatasetID,
			[]string{"item", "availability", "--context-set", learningDatasetID, "--item-ids", availabilityFileA},
			resp, nil, false)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(calls) != 1 || calls[0].tool != contextLearningAvailabilityTool {
			t.Fatalf("unexpected calls: %+v", calls)
		}
		wantReq := map[string]any{
			"contextSetId": learningDatasetID,
			"fileIds":      []string{availabilityFileA},
			"limit":        100,
		}
		if !reflect.DeepEqual(calls[0].args, wantReq) {
			t.Fatalf("request mismatch:\ngot:  %#v\nwant: %#v", calls[0].args, wantReq)
		}
		data, _ := env["data"].(map[string]any)
		items, _ := data["items"].([]any)
		if len(items) != 1 {
			t.Fatalf("unexpected items: %#v", data)
		}
		emb := items[0].(map[string]any)["methods"].(map[string]any)["emb"].(map[string]any)
		if emb["availability"] != "UNKNOWN" || emb["reason"] != "VERSION_UNCONFIRMED" || emb["retryAction"] != "RECHECK" {
			t.Fatalf("availability semantics altered: %#v", emb)
		}
		meta, _ := env["meta"].(map[string]any)
		pagination, _ := meta["pagination"].(map[string]any)
		if pagination["endpoint_exhausted"] != true || pagination["next_token"] != nil {
			t.Fatalf("unexpected pagination: %#v", pagination)
		}
	})

	t.Run("cross-batch multi-file order preserved and cursor pagination", func(t *testing.T) {
		resp := map[string]any{
			"total":      2,
			"nextCursor": " 1.opaque-sig ",
			"summary": map[string]any{
				"emb":   map[string]any{"UNKNOWN": 2},
				"wiki":  map[string]any{"NOT_READY": 2},
				"graph": map[string]any{"DISABLED": 2},
			},
			"items": []any{availabilitySampleItem(availabilityFileA, "a.md", "UNKNOWN", "VERSION_UNCONFIRMED")},
		}
		env, calls, err := executeLearningForSpace(t, learningDatasetID,
			[]string{"item", "availability", "--context-set", learningDatasetID, "--item-ids", availabilityFileA, "--item-ids", availabilityFileD, "--limit", "1"},
			resp, nil, false)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		wantReq := map[string]any{
			"contextSetId": learningDatasetID,
			"fileIds":      []string{availabilityFileA, availabilityFileD},
			"limit":        1,
		}
		if !reflect.DeepEqual(calls[0].args, wantReq) {
			t.Fatalf("request mismatch: %#v", calls[0].args)
		}
		meta := env["meta"].(map[string]any)
		pagination := meta["pagination"].(map[string]any)
		if pagination["endpoint_exhausted"] != false || pagination["next_token"] != " 1.opaque-sig " {
			t.Fatalf("expected cursor pagination: %#v", pagination)
		}
	})

	t.Run("batch task-id query omits fileIds and preserves VERSION_UNBOUND", func(t *testing.T) {
		resp := map[string]any{
			"taskId": availabilityTask,
			"total":  1,
			"summary": map[string]any{
				"emb":   map[string]any{"UNKNOWN": 1},
				"wiki":  map[string]any{"UNKNOWN": 1},
				"graph": map[string]any{"UNKNOWN": 1},
			},
			"items": []any{availabilitySampleItem(availabilityFileB, "b.md", "UNKNOWN", "VERSION_UNBOUND")},
		}
		env, calls, err := executeLearningForSpace(t, learningDatasetID,
			[]string{"item", "availability", "--context-set", learningDatasetID, "--task-id", availabilityTask, "--limit", "20", "--cursor", " 0.sig "},
			resp, nil, false)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		wantReq := map[string]any{
			"contextSetId": learningDatasetID,
			"taskId":       availabilityTask,
			"limit":        20,
			"cursor":       " 0.sig ",
		}
		if !reflect.DeepEqual(calls[0].args, wantReq) {
			t.Fatalf("request mismatch: %#v", calls[0].args)
		}
		data := env["data"].(map[string]any)
		if data["taskId"] != availabilityTask {
			t.Fatalf("unexpected taskId: %#v", data)
		}
	})

	t.Run("task-id and item-ids intersection with algorithm-id graph", func(t *testing.T) {
		resp := map[string]any{
			"taskId":  availabilityTask,
			"total":   1,
			"summary": map[string]any{"graph": map[string]any{"READY": 1}},
			"items": []any{
				map[string]any{
					"fileId":        availabilityFileA,
					"documentName":  "graph-doc.md",
					"sourceVersion": "v2",
					"methods": map[string]any{
						"graph": map[string]any{
							"stage":                "FINISH",
							"progress":             100,
							"availability":         "READY",
							"servingSourceVersion": "v2",
							"artifactVersion":      "g-2",
						},
					},
				},
			},
		}
		_, calls, err := executeLearningForSpace(t, learningDatasetID,
			[]string{"item", "availability", "--context-set", learningDatasetID, "--task-id", availabilityTask, "--item-ids", availabilityFileA + "," + availabilityFileB, "--algorithm-id", "graph"},
			resp, nil, false)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		wantReq := map[string]any{
			"contextSetId": learningDatasetID,
			"taskId":       availabilityTask,
			"fileIds":      []string{availabilityFileA, availabilityFileB},
			"algorithmId":  "graph",
			"limit":        100,
		}
		if !reflect.DeepEqual(calls[0].args, wantReq) {
			t.Fatalf("request mismatch: %#v", calls[0].args)
		}
	})

	t.Run("dry-run previews tool and params without remote session", func(t *testing.T) {
		env, calls, err := executeLearningForSpace(t, learningDatasetID,
			[]string{"item", "availability", "--context-set", learningDatasetID, "--item-ids", availabilityFileA, "--algorithm-id", "emb"},
			nil, nil, true)
		if err != nil {
			t.Fatalf("unexpected dry-run error: %v", err)
		}
		if len(calls) != 0 || env["dry_run"] != true {
			t.Fatalf("unexpected dry-run outcome: %v %#v", calls, env)
		}
		data := env["data"].(map[string]any)
		if data["tool"] != contextLearningAvailabilityTool || data["executed"] != false {
			t.Fatalf("unexpected dry-run data: %#v", data)
		}
	})
}

func TestCrossPlatformCoverageContextItemAvailabilityValidationAndErrors(t *testing.T) {
	tooMany := make([]string, 0, contextLearningAvailabilityMax+1)
	for i := 0; i <= contextLearningAvailabilityMax; i++ {
		tooMany = append(tooMany, uuid.NewString())
	}
	tooManyArgv := []string{"item", "availability", "--context-set", learningDatasetID}
	for _, id := range tooMany {
		tooManyArgv = append(tooManyArgv, "--item-ids", id)
	}

	cases := []struct {
		name string
		argv []string
	}{
		{"non-dataset context-set", []string{"item", "availability", "--context-set", learningSetID, "--item-ids", availabilityFileA}},
		{"missing item-ids and task-id", []string{"item", "availability", "--context-set", learningDatasetID}},
		{"invalid item-id uuid", []string{"item", "availability", "--context-set", learningDatasetID, "--item-ids", "not-a-uuid"}},
		{"duplicate item-ids case-insensitive", []string{"item", "availability", "--context-set", learningDatasetID, "--item-ids", availabilityFileA, "--item-ids", "252AAA80-73BA-46EE-A113-B49054300F78"}},
		{"empty item-ids slice", []string{"item", "availability", "--context-set", learningDatasetID, "--item-ids", ""}},
		{"more than 100 item-ids", tooManyArgv},
		{"blank task-id", []string{"item", "availability", "--context-set", learningDatasetID, "--task-id", "   "}},
		{"unsafe task-id", []string{"item", "availability", "--context-set", learningDatasetID, "--task-id", "bad task id"}},
		{"invalid algorithm-id", []string{"item", "availability", "--context-set", learningDatasetID, "--item-ids", availabilityFileA, "--algorithm-id", "bogus"}},
		{"limit below 1", []string{"item", "availability", "--context-set", learningDatasetID, "--item-ids", availabilityFileA, "--limit", "0"}},
		{"limit above 100", []string{"item", "availability", "--context-set", learningDatasetID, "--item-ids", availabilityFileA, "--limit", "101"}},
		{"blank cursor", []string{"item", "availability", "--context-set", learningDatasetID, "--item-ids", availabilityFileA, "--cursor", "   "}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, calls, err := executeLearningForSpace(t, learningDatasetID, tc.argv, nil, nil, false)
			if err == nil || len(calls) != 0 {
				t.Fatalf("expected validation error with 0 calls, got err=%v calls=%d", err, len(calls))
			}
			var typed *apperrors.Error
			if !errors.As(err, &typed) || typed.Category != apperrors.CategoryValidation {
				t.Fatalf("expected CategoryValidation, got %v", err)
			}
		})
	}

	t.Run("session error propagates", func(t *testing.T) {
		runtime := &contextRuntime{
			flags: &GlobalFlags{},
			sessionFn: func(context.Context, string, []string) (contextSession, error) {
				return contextSession{}, apperrors.NewAPI("session boom", apperrors.WithReason("context_tool_error"))
			},
		}
		_, err := runLearningTree(t, runtime, []string{"item", "availability", "--context-set", learningDatasetID, "--item-ids", availabilityFileA})
		if err == nil {
			t.Fatal("expected session error")
		}
	})

	t.Run("remote business error propagates", func(t *testing.T) {
		_, _, err := executeLearningForSpace(t, learningDatasetID,
			[]string{"item", "availability", "--context-set", learningDatasetID, "--item-ids", availabilityFileA},
			map[string]any{"success": false, "errorCode": "NOT_FOUND", "errorMsg": "Dataset space not found"}, nil, false)
		if err == nil {
			t.Fatal("expected remote error")
		}
		var typed *apperrors.Error
		if !errors.As(err, &typed) || typed.ServerDiag.ServerErrorCode != "NOT_FOUND" {
			t.Fatalf("expected NOT_FOUND server diag, got %+v", err)
		}
	})
}

func TestCrossPlatformCoverageContextItemAvailabilityContractsAndHelpers(t *testing.T) {
	validItem := availabilitySampleItem(availabilityFileA, "a.md", "READY", "")
	baseReq := map[string]any{"contextSetId": learningDatasetID, "fileIds": []string{availabilityFileA}, "limit": 100}

	badPayloads := []struct {
		name    string
		req     map[string]any
		payload map[string]any
		reason  string
	}{
		{"missing items", baseReq, map[string]any{"summary": map[string]any{}, "total": 0}, "context_output_contract_missing"},
		{"missing summary", baseReq, map[string]any{"items": []any{}, "total": 0}, "context_output_contract_missing"},
		{"missing total", baseReq, map[string]any{"items": []any{}, "summary": map[string]any{}}, "context_output_contract_missing"},
		{"total smaller than items", baseReq, map[string]any{"items": []any{validItem}, "summary": map[string]any{}, "total": 0}, "context_output_contract_missing"},
		{"mismatched taskId", map[string]any{"taskId": availabilityTask}, map[string]any{"taskId": "ecb_other", "items": []any{}, "summary": map[string]any{}, "total": 0}, "context_invalid_response"},
		{"non-object item", baseReq, map[string]any{"items": []any{"bad"}, "summary": map[string]any{}, "total": 1}, "context_invalid_response"},
		{"item missing methods", baseReq, map[string]any{"items": []any{map[string]any{"fileId": availabilityFileA}}, "summary": map[string]any{}, "total": 1}, "context_output_contract_missing"},
		{"missing requested algorithmId", map[string]any{"algorithmId": "graph"}, map[string]any{"items": []any{map[string]any{"fileId": availabilityFileA, "methods": map[string]any{"emb": map[string]any{"availability": "READY"}}}}, "summary": map[string]any{}, "total": 1}, "context_output_contract_missing"},
		{"method missing availability", baseReq, map[string]any{"items": []any{map[string]any{"fileId": availabilityFileA, "methods": map[string]any{"emb": map[string]any{"stage": "FINISH"}}}}, "summary": map[string]any{}, "total": 1}, "context_output_contract_missing"},
		{"non-string nextCursor", baseReq, map[string]any{"items": []any{}, "summary": map[string]any{}, "total": 0, "nextCursor": 123}, "context_invalid_cursor"},
		{"whitespace nextCursor", baseReq, map[string]any{"items": []any{}, "summary": map[string]any{}, "total": 0, "nextCursor": "   "}, "context_invalid_cursor"},
		{"non-advancing nextCursor", map[string]any{"cursor": "same.sig"}, map[string]any{"items": []any{}, "summary": map[string]any{}, "total": 0, "nextCursor": "same.sig"}, "context_invalid_cursor"},
	}
	for _, tc := range badPayloads {
		t.Run(tc.name, func(t *testing.T) {
			_, err := contextLearningAvailabilityResult(tc.req, tc.payload)
			var typed *apperrors.Error
			if !errors.As(err, &typed) || typed.Reason != tc.reason {
				t.Fatalf("expected reason %s, got %+v", tc.reason, err)
			}
		})
	}

	// Verify helper numeric types & edge cases
	for _, tc := range []struct {
		in   any
		want int
		ok   bool
	}{
		{int(3), 3, true},
		{int(-1), -1, false},
		{int64(5), 5, true},
		{int64(-2), -2, false},
		{json.Number("4"), 4, true},
		{json.Number("-1"), 0, false},
		{json.Number("1.5"), 0, false},
		{float64(7), 7, true},
		{float64(1.5), 0, false},
		{math.NaN(), 0, false},
		{math.Inf(1), 0, false},
		{"3", 0, false},
	} {
		got, ok := contextAvailabilityCount(tc.in)
		if ok != tc.ok || (ok && got != tc.want) {
			t.Fatalf("contextAvailabilityCount(%#v) = (%d, %v), want (%d, %v)", tc.in, got, ok, tc.want, tc.ok)
		}
	}

	if _, err := normalizeContextAvailabilityFileIDs(nil); err == nil {
		t.Fatal("expected error for nil file IDs")
	}

	// Verify buildContextLearningAvailabilityRequest error path when called directly with bad item-ids
	cmd := &cobra.Command{}
	cmd.Flags().StringSlice("item-ids", nil, "")
	if err := cmd.Flags().Set("item-ids", "bad-id"); err != nil {
		t.Fatal(err)
	}
	if _, err := buildContextLearningAvailabilityRequest(cmd, map[string]any{"contextSetId": learningDatasetID, "limit": 100}); err == nil {
		t.Fatal("expected build error for invalid item-ids")
	}
}
