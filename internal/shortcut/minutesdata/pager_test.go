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

func TestCrossPlatformCoverageTranscriptImplicitTail(t *testing.T) {
	for _, tc := range []struct {
		name, cursor, response string
		want                   paging.StopReason
	}{
		{"only page", "", `{"result":{"paragraphList":[{"paragraphId":"p1"}]}}`, paging.StopComplete},
		{"empty tail", "n2", `{"result":{"paragraphList":[],"nextToken":""}}`, paging.StopComplete},
		{"unproven empty first page", "", `{"result":{"paragraphList":[]}}`, paging.StopMissingPagination},
		{"intermediate end flag", "", `{"data":{"hasMore":false,"result":{"paragraphList":[]}}}`, paging.StopComplete},
		{"end flag with nested cursor", "", `{"hasNext":false,"result":{"paragraphList":[],"data":{"cursor":"n2"}}}`, paging.StopInvalidPagination},
		{"missing promised cursor", "n2", `{"result":{"paragraphList":[],"hasNext":true}}`, paging.StopInvalidPagination},
		{"contradictory cursor", "n2", `{"result":{"paragraphList":[],"hasNext":false,"nextToken":"n3"}}`, paging.StopInvalidPagination},
		{"malformed flag", "n2", `{"result":{"paragraphList":[],"hasNext":"true"}}`, paging.StopInvalidPagination},
		{"malformed cursor", "n2", `{"result":{"paragraphList":[]},"nextCursor":{}}`, paging.StopInvalidPagination},
	} {
		t.Run(tc.name, func(t *testing.T) {
			result, err := CollectTranscript(t.Context(), func(context.Context, string) (map[string]any, error) {
				return decode(t, tc.response), nil
			}, tc.cursor, false, 1)
			complete := tc.want == paging.StopComplete
			if result.StopReason != tc.want || result.Complete != complete || (err == nil) != complete {
				t.Fatalf("result=%+v err=%v, want %s", result, err, tc.want)
			}
		})
	}
}

func TestCrossPlatformCoverageTranscriptPaginationTypes(t *testing.T) {
	for _, tc := range []struct{ name, response string }{
		{"false with object token", `{"result":{"paragraphList":[{"paragraphId":"p1"}],"hasNext":false,"nextToken":{}}}`},
		{"numeric token", `{"result":{"paragraphList":[{"paragraphId":"p1"}],"nextToken":123}}`},
		{"string flag with token", `{"result":{"paragraphList":[{"paragraphId":"p1"}],"hasNext":"true","nextToken":"n2"}}`},
		{"shadowed flag", `{"result":{"paragraphList":[],"hasNext":false,"hasMore":0}}`},
		{"shadowed cursor", `{"result":{"paragraphList":[],"nextToken":"n2","nextCursor":false}}`},
		{"outer token", `{"nextToken":123,"result":{"paragraphList":[],"hasNext":true,"nextToken":"n2"}}`},
		{"nested cursor", `{"data":{"cursor":[],"result":{"paragraphList":[],"hasNext":false}}}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls []string
			result, err := CollectTranscript(t.Context(), func(_ context.Context, token string) (map[string]any, error) {
				calls = append(calls, token)
				if len(calls) == 1 {
					return decode(t, tc.response), nil
				}
				return decode(t, `{"result":{"paragraphList":[],"hasNext":false}}`), nil
			}, "", false, 2)
			if err == nil || result.StopReason != paging.StopInvalidPagination || result.Complete || len(calls) != 1 ||
				result.Pages != 0 || result.FailurePage != 1 || len(result.Paragraphs) != 0 {
				t.Fatalf("calls=%q result=%+v err=%v", calls, result, err)
			}
		})
	}
	t.Run("null fields allow aliases", func(t *testing.T) {
		page, err := ParseTranscriptPage(decode(t, `{"result":{"paragraphList":[],"hasNext":null,"hasMore":true,"nextToken":null,"nextCursor":"n2","cursor":null}}`))
		if err != nil || !page.HasMoreKnown || !page.HasMore || page.NextToken != "n2" {
			t.Fatalf("page=%+v err=%v", page, err)
		}
	})
}

func TestCrossPlatformCoverageTranscriptPaginationLayers(t *testing.T) {
	for _, tc := range []struct{ name, first string }{
		{"intermediate token", `{"data":{"nextToken":"n2","result":{"paragraphList":[{"paragraphId":"p1"}]}}}`},
		{"cursor alias", `{"result":{"paragraphList":[{"paragraphId":"p1"}],"cursor":"n2"}}`},
		{"deep collection", `{"result":{"data":{"hasMore":true,"data":{"result":{"paragraphList":[{"paragraphId":"p1"}]}}}},"nextCursor":"n2"}`},
		{"deep cursor", `{"paragraphList":[{"paragraphId":"p1"}],"result":{"data":{"result":{"nextCursor":" n2 "}}}}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls []string
			result, err := CollectTranscript(t.Context(), func(_ context.Context, token string) (map[string]any, error) {
				calls = append(calls, token)
				if token == "" {
					return decode(t, tc.first), nil
				}
				return decode(t, `{"result":{"paragraphList":[{"paragraphId":"p2","data":{"cursor":"paragraph metadata"}}]}}`), nil
			}, "", false, 2)
			if err != nil || !result.Complete || result.StopReason != paging.StopComplete || result.Pages != 2 ||
				len(calls) != 2 || calls[1] != "n2" || len(result.Paragraphs) != 2 ||
				result.Paragraphs[0]["paragraphId"] != "p1" || result.Paragraphs[1]["paragraphId"] != "p2" {
				t.Fatalf("calls=%q result=%+v err=%v", calls, result, err)
			}
		})
	}

	for _, tc := range []struct{ name, response string }{
		{"deep numeric token", `{"paragraphList":[{"paragraphId":"p1"}],"result":{"data":{"result":{"nextToken":123}}}}`},
		{"deep invalid flag", `{"result":{"paragraphList":[],"hasNext":false},"data":{"result":{"data":{"hasMore":"false"}}}}`},
		{"intermediate missing token", `{"data":{"hasNext":true,"result":{"paragraphList":[{"paragraphId":"p1"}]}}}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			result, err := CollectTranscript(t.Context(), func(context.Context, string) (map[string]any, error) {
				return decode(t, tc.response), nil
			}, "", false, 1)
			if err == nil || result.Complete || result.StopReason != paging.StopInvalidPagination || result.Pages != 0 || result.FailurePage != 1 {
				t.Fatalf("result=%+v err=%v", result, err)
			}
		})
	}
}

func TestCrossPlatformCoverageTranscriptSignalConflicts(t *testing.T) {
	for _, tc := range []struct{ name, response string }{
		{"cross layer flags", `{"hasNext":true,"result":{"paragraphList":[{"paragraphId":"p1"}],"hasNext":false}}`},
		{"same layer flags", `{"result":{"paragraphList":[{"paragraphId":"p1"}],"hasNext":false,"hasMore":true}}`},
		{"deep conflict with token", `{"hasMore":false,"data":{"result":{"data":{"paragraphList":[],"hasNext":true,"nextToken":"n2"}}}}`},
		{"nested denial", `{"data":{"success":false,"errorCode":"FORBIDDEN","result":{"paragraphList":[{"paragraphId":"p1"}]}}}`},
		{"nested failure", `{"success":true,"result":{"paragraphList":[],"hasNext":false,"data":{"success":false}}}`},
		{"nested errorCode", `{"paragraphList":[{"paragraphId":"p1"}],"result":{"data":{"errorCode":"FORBIDDEN"}}}`},
		{"nested errcode", `{"result":{"paragraphList":[],"hasNext":false},"data":{"errcode":403}}`},
		{"root errcode", `{"errcode":"403","result":{"paragraphList":[{"paragraphId":"p1"}]}}`},
		{"nested dingOpenErrcode", `{"data":{"dingOpenErrcode":403,"result":{"paragraphList":[],"hasMore":false}}}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			result, err := CollectTranscript(t.Context(), func(context.Context, string) (map[string]any, error) {
				calls++
				return decode(t, tc.response), nil
			}, "", false, 2)
			if err == nil || result.Complete || result.StopReason != paging.StopInvalidPagination || calls != 1 ||
				result.Pages != 0 || result.FailurePage != 1 || len(result.Paragraphs) != 0 {
				t.Fatalf("calls=%d result=%+v err=%v", calls, result, err)
			}
		})
	}
	t.Run("failed wrapper on second page", func(t *testing.T) {
		result, err := CollectTranscript(t.Context(), func(_ context.Context, token string) (map[string]any, error) {
			if token == "" {
				return decode(t, `{"paragraphList":[{"paragraphId":"p1"}],"nextToken":"n2"}`), nil
			}
			return decode(t, `{"data":{"success":false,"result":{"paragraphList":[{"paragraphId":"p2"}]}}}`), nil
		}, "", false, 2)
		if err == nil || result.Complete || result.StopReason != paging.StopInvalidPagination || result.FailurePage != 2 ||
			result.Pages != 1 || len(result.Paragraphs) != 1 || result.Paragraphs[0]["paragraphId"] != "p1" {
			t.Fatalf("result=%+v err=%v", result, err)
		}
	})
	t.Run("consistent signals", func(t *testing.T) {
		result, err := CollectTranscript(t.Context(), func(_ context.Context, token string) (map[string]any, error) {
			if token == "" {
				return decode(t, `{"hasNext":true,"data":{"success":true,"errcode":"0","hasMore":true,"result":{"paragraphList":[{"paragraphId":"p1"}],"hasNext":null,"nextToken":"n2"}}}`), nil
			}
			return decode(t, `{"data":{},"result":{"errcode":0,"hasNext":false,"hasMore":false,"paragraphList":[]}}`), nil
		}, "", false, 2)
		if err != nil || !result.Complete || result.Pages != 2 || len(result.Paragraphs) != 1 {
			t.Fatalf("result=%+v err=%v", result, err)
		}
	})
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
