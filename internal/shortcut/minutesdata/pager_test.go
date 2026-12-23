// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0

package minutesdata

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"testing/synctest"
	"time"

	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/pkg/paging"
)

func TestCrossPlatformCoverageTranscriptCollectsPagesAndDeduplicatesE2E(t *testing.T) {
	calls := []string{}
	result, err := CollectTranscript(context.Background(), func(_ context.Context, token string) (map[string]any, error) {
		calls = append(calls, token)
		if token == "" {
			return decode(t, `{"result":{"paragraphList":[{"paragraphId":"p1"},{"paragraphId":"p2"}],"hasNext":true,"nextToken":"n2"}}`), nil
		}
		return decode(t, `{"result":{"paragraphList":[{"paragraphId":"p2"},{"paragraphId":"p3"}],"hasNext":false,"nextToken":""}}`), nil
	}, "", false, 10)
	if err != nil || !result.Complete || result.Pages != 2 || len(result.Paragraphs) != 3 || result.Duplicates != 1 || fmt.Sprint(calls) != "[ n2]" {
		t.Fatalf("collect = %#v calls=%v err=%v", result, calls, err)
	}
}

func TestCrossPlatformCoverageTranscriptPartialReadNeverBecomesSuccessE2E(t *testing.T) {
	result, err := CollectTranscript(context.Background(), func(_ context.Context, token string) (map[string]any, error) {
		if token == "" {
			return decode(t, `{"result":{"paragraphList":[{"paragraphId":"p1"}],"hasNext":true,"nextToken":"n2"}}`), nil
		}
		return nil, errors.New("backend failed")
	}, "", false, 10)
	if err == nil || result.Complete || result.Pages != 1 || len(result.Paragraphs) != 1 || result.FailurePage != 2 {
		t.Fatalf("partial read = %#v err=%v", result, err)
	}
}

func TestCrossPlatformCoverageTranscriptCursorCycleAndSinglePageE2E(t *testing.T) {
	cycle, err := CollectTranscript(context.Background(), func(context.Context, string) (map[string]any, error) {
		return decode(t, `{"result":{"paragraphList":[],"hasNext":true,"nextToken":"same"}}`), nil
	}, "same", false, 10)
	if err == nil || cycle.Complete {
		t.Fatalf("cursor cycle = %#v err=%v", cycle, err)
	}
	one, err := CollectTranscript(context.Background(), func(context.Context, string) (map[string]any, error) {
		return decode(t, `{"result":{"paragraphList":[{"paragraphId":"p1"}],"hasNext":true,"nextToken":"n2"}}`), nil
	}, "", true, 10)
	if err != nil || one.Complete || one.Pages != 1 || one.NextToken != "n2" {
		t.Fatalf("single page = %#v err=%v", one, err)
	}
}

func TestCrossPlatformCoverageTranscriptRejectsUnprovenEmptyAndClassifiesFirstTimeout(t *testing.T) {
	pager := func(_ context.Context, token string) (map[string]any, error) {
		return map[string]any{"result": map[string]any{"paragraphList": []any{}, "hasNext": true, "nextToken": token + "n"}}, nil
	}
	result, err := CollectTranscript(context.Background(), pager, "", false, 10)
	if err == nil || result.Complete || result.Pages != 3 || result.StopReason != paging.StopEmptyPages ||
		result.NextToken != "" || len(result.Warnings) != 1 {
		t.Fatalf("unproven empty transcript = %#v, err=%v", result, err)
	}
	result, err = CollectTranscript(context.Background(), func(context.Context, string) (map[string]any, error) {
		return map[string]any{"result": map[string]any{"paragraphList": []any{}}}, nil
	}, "", false, 1)
	if err == nil || result.Complete || result.StopReason != paging.StopMissingPagination ||
		result.FailurePage != 1 || TranscriptPayload("task", "0", result)["failurePage"] != 1 {
		t.Fatalf("missing transcript evidence = %#v, err=%v", result, err)
	}
	ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	result, err = CollectTranscript(ctx, pager, "", false, 10)
	var typed *apperrors.Error
	if !errors.As(err, &typed) || typed.Reason != "timeout" || typed.ExitCode() != 1 ||
		!typed.Retryable || result.Pages != 0 || result.StopReason != paging.StopDeadline {
		t.Fatalf("first-page timeout = %#v, err=%v", result, err)
	}
}

func TestCrossPlatformCoverageTranscriptDeadlineKeepsClassifiedFailure(t *testing.T) {
	for _, tc := range []struct {
		name  string
		cause error
		exit  int
	}{
		{"401", apperrors.NewAuth("HTTP 401"), 2},
		{"PAT", &apperrors.PATError{RawJSON: `{"code":"PAT_NO_PERMISSION"}`}, 4},
		{"429", apperrors.NewAPI("HTTP 429", apperrors.WithRetryAfterSeconds(17)), 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithTimeout(context.Background(), time.Second)
				defer cancel()
				result, err := CollectTranscript(ctx, func(ctx context.Context, token string) (map[string]any, error) {
					if token == "" {
						return decode(t, `{"result":{"paragraphList":[{"paragraphId":"p1"}],"hasNext":true,"nextToken":"n2"}}`), nil
					}
					<-ctx.Done()
					return nil, tc.cause
				}, "", false, 10)
				if err != tc.cause || apperrors.ExitCode(err) != tc.exit || result.StopReason != paging.StopFetchError ||
					result.FailurePage != 2 || len(result.Paragraphs) != 1 || result.NextToken != "n2" {
					t.Fatalf("transcript=%+v err=%v", result, err)
				}
				var typed *apperrors.Error
				if tc.exit == 1 && (!errors.As(err, &typed) || typed.RetryAfterSeconds == nil || *typed.RetryAfterSeconds != 17) {
					t.Fatalf("lost rate limit: %#v", err)
				}
			})
		})
	}
}
