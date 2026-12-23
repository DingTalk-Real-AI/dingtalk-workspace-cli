// Copyright 2026 Alibaba Group
// SPDX-License-Identifier: Apache-2.0

package aitable

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"testing/synctest"
	"time"

	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/helpers"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/shortcut"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/pkg/paging"
	"github.com/spf13/cobra"
)

const recordQueryEmptyContinuation = `{"records":[],"hasMore":true,"nextCursor":"c2"}`

func TestCrossPlatformCoverageRecordQueryReviewDeadlineCannotProveAbsence(t *testing.T) {
	for _, tc := range []struct {
		name, command string
		args          []string
		before        []string
	}{
		{"delete preflight", "+record-delete", []string{"--record-ids", "r", "--yes"}, nil},
		{"delete readback", "+record-delete", []string{"--record-ids", "r", "--yes"},
			[]string{`{"records":[{"recordId":"r"}],"hasMore":false}`, `{"success":true,"data":{"deletedCount":1}}`}},
		{"primary document", "+record-primary-doc-get", []string{"--record-id", "r"},
			[]string{`{"fields":[{"fieldId":"f","type":"primaryDoc"}]}`}},
		{"exact IDs", "+record-query", []string{"--record-ids", "r"}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithTimeout(context.Background(), time.Second)
				defer cancel()
				caller := &upsertByKeyCaller{callFn: func(index int, _, tool string, args map[string]any) (string, error) {
					if index < len(tc.before) {
						return tc.before[index], nil
					}
					if tool != "query_records" {
						t.Fatalf("unexpected request: %s", tool)
					}
					if index == len(tc.before) {
						return recordQueryEmptyContinuation, nil
					}
					if args["cursor"] != "c2" {
						t.Fatalf("unexpected continuation: %#v", args)
					}
					<-ctx.Done()
					return "", ctx.Err()
				}}
				args := append([]string{"--base-id", "b", "--table-id", "t"}, tc.args...)
				out, err := runAITableCompositeCLIContext(t, ctx, caller, tc.command, args...)
				var typed *apperrors.Error
				if out != "" || len(caller.calls) != len(tc.before)+2 || !errors.Is(err, context.DeadlineExceeded) ||
					!errors.As(err, &typed) || apperrors.ExitCode(err) != 1 {
					t.Fatalf("out=%q err=%#v calls=%v", out, err, caller.calls)
				}
				if tc.name == "delete readback" {
					result := typed.Details["result"].(compositeResult)
					if caller.calls[1].tool != "delete_records" || result.Status != "unknown" ||
						result.Verification["status"] != "failed" || !errors.As(errors.Unwrap(typed), &typed) {
						t.Fatalf("delete readback was not marked unknown: %+v", result)
					}
				}
				if typed.Reason != "timeout" || typed.Category != apperrors.CategoryAPI {
					t.Fatalf("timeout was misclassified: %#v", typed)
				}
			})
		})
	}
	if err := validateDeletionWindow(recordQueryWindow{Result: paging.Result{StopReason: paging.StopPageLimit}}, 1); err == nil {
		t.Fatal("an incomplete ID window cannot prove absence")
	}
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		helpers.InitDepsForTest(t, &upsertByKeyCaller{callFn: func(index int, _, _ string, _ map[string]any) (string, error) {
			if index == 0 {
				return recordQueryEmptyContinuation, nil
			}
			<-ctx.Done()
			return "", ctx.Err()
		}})
		cmd := &cobra.Command{Use: "query"}
		cmd.SetContext(ctx)
		rows, err := queryAllRecords(shortcut.RuntimeContextForTest(cmd, RecordQuery), map[string]any{}, 100)
		var typed *apperrors.Error
		if rows != nil || !errors.As(err, &typed) || typed.Reason != "timeout" || !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("composite full read accepted an incomplete set: rows=%v err=%v", rows, err)
		}
	})
}

func TestCrossPlatformCoverageRecordQueryReviewFallbackDeadline(t *testing.T) {
	for _, all := range []bool{false, true} {
		for _, first := range []bool{false, true} {
			t.Run(fmt.Sprintf("all=%t/expiredBeforeFirst=%t", all, first), func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					ctx, cancel := context.WithTimeout(context.Background(), time.Second)
					defer cancel()
					if first {
						<-ctx.Done()
					}
					caller := &upsertByKeyCaller{callFn: func(index int, _, _ string, args map[string]any) (string, error) {
						if args["limit"] != 20 {
							t.Fatalf("wrong fallback page size: %v", args)
						}
						if index == 0 {
							return `{"records":[{"recordId":"discard"}],"hasMore":true,"nextCursor":"c2"}`, nil
						}
						<-ctx.Done()
						return "", ctx.Err()
					}}
					helpers.InitDepsForTest(t, caller)
					rt := shortcut.RuntimeContextForTest(&cobra.Command{Use: "query"}, RecordQuery)
					policy := recordQueryReadPolicy{ctx: ctx, pageSize: recordQueryServicePageSize, scan: true}
					query := queryRecordWindowWithPolicy
					if all {
						query = queryAllRecordsWithPolicy
					}
					read, err := query(rt, map[string]any{}, 100, policy)
					var typed *apperrors.Error
					if !errors.Is(err, context.DeadlineExceeded) || !errors.As(err, &typed) || typed.Retryable || !typed.RetryableSet ||
						typed.Reason != "record_query_fallback_stopped" || typed.Details["discard_previous_results"] != true ||
						typed.Details["restart_from_first_page"] != true || read.StopReason != paging.StopDeadline ||
						(first && len(caller.calls) != 0) || (!first && (len(caller.calls) != 2 || read.Pages != 1)) {
						t.Fatalf("read=%+v err=%#v requests=%v", read, err, caller.calls)
					}
				})
			})
		}
	}
}

func TestCrossPlatformCoverageRecordQueryReviewLegacyFailures(t *testing.T) {
	for _, tc := range []struct {
		name       string
		cause      error
		atDeadline bool
		exit       int
		category   apperrors.Category
		retryable  bool
	}{
		{"permission", &helpers.CLIError{Code: helpers.CodeAuthPermission}, false, 4, "permission", false},
		{"validation", &helpers.CLIError{Code: helpers.CodeInvalidParam}, false, 3, apperrors.CategoryValidation, false},
		{"internal", &helpers.CLIError{Code: helpers.CodeUnclassified}, false, 5, apperrors.CategoryInternal, true},
		{"PAT", &helpers.PATError{RawJSON: `{"code":"PAT_NO_PERMISSION"}`}, false, 4, "permission", false},
		{"deadline with 401", apperrors.NewAuth("HTTP 401"), true, 2, apperrors.CategoryAuth, false},
		{"deadline with PAT", &helpers.PATError{RawJSON: `{"code":"PAT_NO_PERMISSION"}`}, true, 4, "permission", false},
		{"deadline with 429", apperrors.NewAPI("HTTP 429", apperrors.WithRetryable(true),
			apperrors.WithRetryAfterSeconds(17)), true, 1, apperrors.CategoryAPI, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithTimeout(context.Background(), time.Second)
				defer cancel()
				caller := &upsertByKeyCaller{callFn: func(index int, _, _ string, _ map[string]any) (string, error) {
					if index == 0 {
						return `{"records":[{"recordId":"kept"}],"hasMore":true,"nextCursor":"c2"}`, nil
					}
					if tc.atDeadline {
						<-ctx.Done()
					}
					return "", tc.cause
				}}
				payload, err := runRecordQueryShortcutCLIContext(t, ctx, caller, 100, "--all")
				if payload != nil || len(caller.calls) != 2 || !errors.Is(err, tc.cause) || apperrors.ExitCode(err) != tc.exit {
					t.Fatalf("payload=%#v err=%#v calls=%d", payload, err, len(caller.calls))
				}
				var typed *apperrors.Error
				if tc.exit == 4 {
					if err != tc.cause || errors.As(err, &typed) {
						t.Fatalf("permission error was wrapped: %#v", err)
					}
					var raw apperrors.RawStderrError
					if errors.As(err, &raw) {
						if raw.RawStderr() != `{"code":"PAT_NO_PERMISSION"}` {
							t.Fatalf("PAT receipt changed: %v", err)
						}
						return
					}
					var buf bytes.Buffer
					var wire struct{ Error map[string]any }
					if apperrors.PrintJSON(&buf, err) != nil || json.Unmarshal(buf.Bytes(), &wire) != nil ||
						wire.Error["category"] != string(tc.category) || wire.Error["retryable"] != tc.retryable {
						t.Fatalf("wrong permission wire: %s", buf.String())
					}
					return
				}
				if !errors.As(err, &typed) || typed.Category != tc.category || !typed.RetryableSet ||
					typed.Retryable != tc.retryable || typed.Details["partialResult"] == nil {
					t.Fatalf("lost failure details: %#v", err)
				}
				partial := typed.Details["partialResult"].(map[string]any)
				rows := partial["data"].(map[string]any)["records"].([]map[string]any)
				if len(rows) != 1 || recordID(rows[0]) != "kept" || responseCursor(partial) != "c2" ||
					(tc.exit == 1 && (typed.RetryAfterSeconds == nil || *typed.RetryAfterSeconds != 17)) {
					t.Fatalf("lost records or retry timing: %#v", typed)
				}
			})
		})
	}
}

func TestCrossPlatformCoverageRecordQueryReviewTruncatedScan(t *testing.T) {
	records := updateFixtureRecords(0, 9, "test")
	caller := &upsertByKeyCaller{steps: []upsertByKeyStep{
		{text: scanRecordQueryResponse(t, records, map[string]any{"limit": 8}, 8)},
	}}
	payload, err := runRecordQueryShortcutCLI(t, caller, 5)
	if err != nil || len(caller.calls) != 1 {
		t.Fatalf("scan failed: %v, calls=%d", err, len(caller.calls))
	}
	assertRecordQueryRows(t, payload, records[:5])
	data := payload["data"].(map[string]any)
	warnings, _ := data["warnings"].([]any)
	if _, cursor := data["nextCursor"]; cursor || data["hasMore"] != true || data["complete"] != false ||
		data["stopReason"] != "max_items" || data["truncatedWithinPage"] != true || len(warnings) == 0 {
		t.Fatalf("truncated page presented as exhausted or resumable: %#v", data)
	}
}
