// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.

package smart

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/helpers"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/shortcut/targetresolver"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/testseam"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/pkg/edition"
)

type searchMsgExecutionCaller struct {
	calls                 []platformCoverageCall
	failSecondPage        bool
	secondPageError       error
	failEnrichment        bool
	enrichmentError       error
	omitPagination        bool
	omitMgetItem          bool
	failPreflight         bool
	preflightError        error
	searchResponse        string
	searchPages           []string
	wrongMgetScope        bool
	missingMgetCID        bool
	firstResponse         string
	mgetResponse          string
	numericZeroEnd        bool
	contactResponse       string
	contactResponses      map[string]string
	groupResponse         string
	conversationResponses []string
	conversationCalls     int
	failConversationCall  int
	failContactKeyword    string
	failGroupKeyword      string
}

const (
	testCurrentDOpenID  = "DAAAAAAAAAAAiE"
	testCurrentDOpenID2 = "DAQEBAQEBAQEiE"
)

func (f *searchMsgExecutionCaller) CallTool(_ context.Context, product, tool string, args map[string]any) (*edition.ToolResult, error) {
	f.calls = append(f.calls, platformCoverageCall{product: product, tool: tool, args: args})
	if product == "chat" && tool == "get_conversation_info" {
		if f.preflightError != nil {
			return nil, f.preflightError
		}
		if f.failPreflight {
			return nil, errors.New("conversation not found")
		}
		return searchMsgToolResult(`{"result":{"openConversationId":"` + args["openConversationId"].(string) + `"}}`), nil
	}
	if product == "chat" && tool == "list_conversation_message_v2" {
		f.conversationCalls++
		if f.failConversationCall == f.conversationCalls {
			return nil, errors.New("fixture conversation stream failure")
		}
		response := `{"result":{"messages":[],"hasMore":false}}`
		if f.conversationCalls <= len(f.conversationResponses) {
			response = f.conversationResponses[f.conversationCalls-1]
		}
		return searchMsgToolResult(response), nil
	}
	if product == "contact" && tool == "search_contact_by_key_word" {
		if f.failContactKeyword != "" && args["keyword"] == f.failContactKeyword {
			return nil, errors.New("fixture contact failure")
		}
		if response, ok := f.contactResponses[args["keyword"].(string)]; ok {
			return searchMsgToolResult(response), nil
		}
		if f.contactResponse != "" {
			return searchMsgToolResult(f.contactResponse), nil
		}
		keyword := args["keyword"].(string)
		return searchMsgToolResult(`{"result":[{"userId":"user-` + keyword + `","openDingTalkId":"` + testCurrentDOpenID + `","name":"` + keyword + `"}],"hasMore":false}`), nil
	}
	if product != "im" {
		return nil, errors.New("unexpected product")
	}
	switch tool {
	case "search_groups":
		if f.failGroupKeyword != "" && args["keyword"] == f.failGroupKeyword {
			return nil, errors.New("fixture group failure")
		}
		if f.groupResponse != "" {
			return searchMsgToolResult(f.groupResponse), nil
		}
		return searchMsgToolResult(`{"result":[{"openConversationId":"cid-resolved-group","title":"` + args["keyword"].(string) + `"}],"hasMore":false}`), nil
	case "search_messages":
		if len(f.searchPages) > 0 {
			page := f.searchPages[0]
			f.searchPages = f.searchPages[1:]
			return searchMsgToolResult(page), nil
		}
		if f.searchResponse != "" {
			return searchMsgToolResult(f.searchResponse), nil
		}
		if f.omitPagination {
			return searchMsgToolResult(`{"result":{"messages":[{"openMessageId":"m1","openConversationId":"cid-1","content":"sparse-1"}]}}`), nil
		}
		if f.numericZeroEnd {
			return searchMsgToolResult(`{"result":{"messages":[{"openMessageId":"m1","content":"sparse-1"}],"hasMore":false,"nextCursor":0}}`), nil
		}
		if args["cursor"] == "c2" {
			if f.failSecondPage {
				if f.secondPageError != nil {
					return nil, f.secondPageError
				}
				return nil, errors.New("second page unavailable")
			}
			return searchMsgToolResult(`{"result":{"messages":[{"openMessageId":"m2","openConversationId":"cid-2","senderOpenDingTalkId":"` + testCurrentDOpenID + `","content":"sparse-2"}],"hasMore":false}}`), nil
		}
		if f.firstResponse != "" {
			return searchMsgToolResult(f.firstResponse), nil
		}
		return searchMsgToolResult(`{"result":{"messages":[{"openMessageId":"m1","openConversationId":"cid-1","senderOpenDingTalkId":"` + testCurrentDOpenID + `","content":"sparse-1"}],"hasMore":true,"nextCursor":"c2"}}`), nil
	case "list_messages_by_ids":
		if f.failEnrichment {
			if f.enrichmentError != nil {
				return nil, f.enrichmentError
			}
			return nil, errors.New("mget unavailable")
		}
		if f.wrongMgetScope {
			return searchMsgToolResult(`{"result":[{"openMessageId":"m1","openConversationId":"cid-other","content":"detail-1"}]}`), nil
		}
		if f.missingMgetCID {
			return searchMsgToolResult(`{"result":[{"openMessageId":"m1","openConversationId":null,"content":"detail-1"}]}`), nil
		}
		if f.omitMgetItem {
			return searchMsgToolResult(`{"result":[{"openMessageId":"m1","content":"detail-1"}]}`), nil
		}
		if f.mgetResponse != "" {
			return searchMsgToolResult(f.mgetResponse), nil
		}
		return searchMsgToolResult(`{"result":[{"openMessageId":"m1","content":"detail-1"},{"openMessageId":"m2","content":"detail-2"}]}`), nil
	default:
		return nil, errors.New("unexpected tool")
	}
}

func (f *searchMsgExecutionCaller) CallReadTool(ctx context.Context, product, tool string, args map[string]any) (*edition.ToolResult, error) {
	return f.CallTool(ctx, product, tool, args)
}

func (*searchMsgExecutionCaller) Format() string { return "json" }
func (*searchMsgExecutionCaller) DryRun() bool   { return false }
func (*searchMsgExecutionCaller) Fields() string { return "" }
func (*searchMsgExecutionCaller) JQ() string     { return "" }

func searchMsgToolResult(text string) *edition.ToolResult {
	return &edition.ToolResult{Content: []edition.ContentBlock{{Type: "text", Text: text}}}
}

func executeSearchMsg(t *testing.T, caller *searchMsgExecutionCaller, args ...string) map[string]any {
	t.Helper()
	payload, err := executeSearchMsgResult(caller, args...)
	if err != nil {
		t.Fatal(err)
	}
	return payload
}

func executePartialSearchMsg(t *testing.T, caller *searchMsgExecutionCaller, args ...string) map[string]any {
	t.Helper()
	p, err := executeSearchMsgResult(caller, args...)
	var typed *apperrors.Error
	if !errors.As(err, &typed) || typed.Reason != "incomplete_result" || p == nil {
		t.Fatalf("expected retained partial payload and typed error: %v %#v", err, p)
	}
	return p
}

func executeSearchMsgResult(caller *searchMsgExecutionCaller, args ...string) (map[string]any, error) {
	helpers.InitDeps(caller)
	root := newPlatformCoverageRoot()
	var output bytes.Buffer
	root.SetOut(&output)
	root.SetArgs(append([]string{"chat", "+search-msg", "--no-reactions", "--yes"}, args...))
	runErr := corecmd.ExecuteForTest(root)
	if output.Len() == 0 {
		return nil, runErr
	}
	var payload map[string]any
	if err := json.Unmarshal(output.Bytes(), &payload); err != nil {
		return nil, err
	}
	return payload, runErr
}

func executeSearchMsgIncomplete(t *testing.T, caller *searchMsgExecutionCaller, args ...string) (*apperrors.Error, map[string]any) {
	t.Helper()
	payload, err := executeSearchMsgResult(caller, args...)
	var typed *apperrors.Error
	if !errors.As(err, &typed) || typed.Reason != "search_messages_incomplete" {
		t.Fatalf("incomplete error = %#v", err)
	}
	partial, ok := typed.Details["partialResult"].(map[string]any)
	if !ok {
		t.Fatalf("partialResult = %#v", typed.Details["partialResult"])
	}
	if payload == nil {
		t.Fatal("dual_validate incomplete command omitted the established partial stdout payload")
	}
	normalizedJSON, marshalErr := json.Marshal(partial)
	if marshalErr != nil {
		t.Fatal(marshalErr)
	}
	var normalizedPartial map[string]any
	if unmarshalErr := json.Unmarshal(normalizedJSON, &normalizedPartial); unmarshalErr != nil {
		t.Fatal(unmarshalErr)
	}
	if !reflect.DeepEqual(payload, normalizedPartial) {
		t.Fatalf("stdout partial payload drifted from error details: stdout=%#v details=%#v", payload, normalizedPartial)
	}
	return typed, partial
}

func TestSearchMsgMixedSenderClassifiesFormatWithoutIDPreflight(t *testing.T) {
	tests := []string{"D-prefix-fixture-user", "d-prefix-fixture-user", "测试用户甲", "fixture-user-id"}
	for _, target := range tests {
		t.Run(target, func(t *testing.T) {
			caller := &searchMsgExecutionCaller{searchResponse: `{"result":{"messages":[],"hasMore":false}}`}
			payload := executeSearchMsg(t, caller, "--sender", target, "--no-enrich")
			if payload["complete"] != true || len(caller.calls) != 2 {
				t.Fatalf("payload=%#v calls=%#v", payload, caller.calls)
			}
			if caller.calls[0].product != "contact" || caller.calls[0].tool != "search_contact_by_key_word" ||
				caller.calls[1].tool != "search_messages" {
				t.Fatalf("calls=%#v", caller.calls)
			}
			if got, want := caller.calls[1].args["senderOpenDingTakIds"], []string{testCurrentDOpenID}; !reflect.DeepEqual(got, want) {
				t.Fatalf("senderOpenDingTakIds=%#v want=%#v", got, want)
			}
		})
	}

	caller := &searchMsgExecutionCaller{searchResponse: `{"result":{"messages":[],"hasMore":false}}`}
	executeSearchMsg(t, caller, "--sender", testCurrentDOpenID, "--no-enrich")
	if len(caller.calls) != 1 || caller.calls[0].tool != "search_messages" {
		t.Fatalf("format-valid ID unexpectedly preflighted: %#v", caller.calls)
	}
}

func TestSearchMsgSenderScopeFiltersBackendOverReturn(t *testing.T) {
	caller := &searchMsgExecutionCaller{searchResponse: `{"result":{"messages":[
		{"openMessageId":"wanted","senderOpenDingTalkId":"DAAAAAAAAAAAiE","content":"keep"},
		{"openMessageId":"other","senderOpenDingTalkId":"DAQEBAQEBAQEiE","content":"drop"}
	],"hasMore":false}}`}
	payload := executeSearchMsg(t, caller, "--sender", testCurrentDOpenID, "--no-enrich")
	if payload["count"] != float64(1) {
		t.Fatalf("payload=%#v", payload)
	}
	messages := payload["messages"].([]any)
	if messages[0].(map[string]any)["messageId"] != "wanted" {
		t.Fatalf("messages=%#v", messages)
	}
}

func TestCrossPlatformCoverageSearchMsgMultiSenderExactRange(t *testing.T) {
	caller := &searchMsgExecutionCaller{
		contactResponses: map[string]string{
			"成员甲": `{"result":[{"userId":"user-a","openDingTalkId":"` + testCurrentDOpenID + `","name":"成员甲"}],"hasMore":false}`,
			"成员乙": `{"result":[{"userId":"user-b","openDingTalkId":"` + testCurrentDOpenID2 + `","name":"成员乙"}],"hasMore":false}`,
		},
		searchResponse: `{"result":{"messages":[
			{"openMessageId":"m2","senderOpenDingTalkId":"` + testCurrentDOpenID2 + `","createTime":"2026-02-02 09:00:00","content":"项目更新乙"},
			{"openMessageId":"other","senderOpenDingTalkId":"DOTHERFIXTUREID","createTime":"2030-01-01 10:00:00","content":"越界"},
			{"openMessageId":"m1","senderOpenDingTalkId":"` + testCurrentDOpenID + `","createTime":"2026-02-01 09:00:00","content":"项目更新甲"}
		],"hasMore":false}}`,
	}
	payload := executeSearchMsg(t, caller,
		"--sender-query", "成员甲,成员乙",
		"--query", "项目更新",
		"--start", "2026-02-01T00:00:00+08:00",
		"--end", "2026-03-01T00:00:00+08:00",
		"--order", "asc",
		"--page-all",
		"--no-enrich",
	)
	if len(caller.calls) != 3 || caller.calls[2].tool != "search_messages" {
		t.Fatalf("calls=%#v, want two sender resolutions and one message search", caller.calls)
	}
	search := caller.calls[2].args
	if search["keyword"] != "项目更新" {
		t.Fatalf("keyword=%#v", search["keyword"])
	}
	if got, want := search["senderOpenDingTakIds"], []string{testCurrentDOpenID, testCurrentDOpenID2}; !reflect.DeepEqual(got, want) {
		t.Fatalf("senderOpenDingTakIds=%#v want=%#v", got, want)
	}
	start, _ := time.Parse(time.RFC3339, "2026-02-01T00:00:00+08:00")
	end, _ := time.Parse(time.RFC3339, "2026-03-01T00:00:00+08:00")
	if search["startTime"] != start.UnixMilli() || search["endTime"] != end.UnixMilli() {
		t.Fatalf("range start/end=%#v/%#v want=%d/%d", search["startTime"], search["endTime"], start.UnixMilli(), end.UnixMilli())
	}
	if payload["complete"] != true || payload["count"] != float64(2) || payload["failedCount"] != float64(0) {
		t.Fatalf("payload=%#v", payload)
	}
	messages := payload["messages"].([]any)
	if messages[0].(map[string]any)["messageId"] != "m1" || messages[1].(map[string]any)["messageId"] != "m2" {
		t.Fatalf("messages are not stable ascending filtered results: %#v", messages)
	}
}

func TestCrossPlatformCoverageSearchMsgReactionPredicateUsesEnrichedEvidence(t *testing.T) {
	caller := &searchMsgExecutionCaller{
		firstResponse: `{"result":{"messages":[{"openMessageId":"m1","openConversationId":"cid-1"},{"openMessageId":"m2","openConversationId":"cid-1"}],"hasMore":false}}`,
		mgetResponse:  `{"result":[{"openMessageId":"m1","openConversationId":"cid-1","emotionReplyList":[{"emoji":"赞","count":1}]},{"openMessageId":"m2","openConversationId":"cid-1"}]}`,
	}
	payload := executeSearchMsg(t, caller, "--has-reactions", "--page-all")
	if payload["complete"] != true || payload["count"] != float64(1) {
		t.Fatalf("reaction query payload=%#v", payload)
	}
	filter, ok := payload["reactionFilter"].(map[string]any)
	if !ok || filter["predicate"] != "present" || filter["sourceCount"] != float64(2) ||
		filter["matchedCount"] != float64(1) || filter["evidence"] != "message_detail_enrichment" {
		t.Fatalf("reaction filter=%#v", payload["reactionFilter"])
	}
	messages := payload["messages"].([]any)
	if messages[0].(map[string]any)["messageId"] != "m1" {
		t.Fatalf("reaction messages=%#v", messages)
	}
}

func TestCrossPlatformCoverageScopedReactionSearchUsesConversationStream(t *testing.T) {
	firstTime := time.Date(2026, 7, 3, 10, 0, 0, 0, time.UTC)
	secondTime := firstTime.Add(-time.Hour)
	nextCursor := firstTime.Add(-time.Millisecond).UnixMilli()
	caller := &searchMsgExecutionCaller{
		conversationResponses: []string{
			fmt.Sprintf(`{"result":{"messages":[{"openMessageId":"m1","createTime":%d},{"openMessageId":"m1","createTime":%d}],"hasMore":true,"nextCursor":%d}}`, firstTime.UnixMilli(), firstTime.UnixMilli(), nextCursor),
			fmt.Sprintf(`{"result":{"messages":[{"openMessageId":"m2","createTime":%d}],"hasMore":false}}`, secondTime.UnixMilli()),
		},
		mgetResponse: `{"result":[{"openMessageId":"m1","emotionReplyList":[{"emoji":"赞","count":1}]},{"openMessageId":"m2"}]}`,
	}
	payload := executeSearchMsg(t, caller,
		"--group", "cid-target",
		"--has-reactions",
		"--page-all",
		"--start", "2026-07-01T00:00:00Z",
		"--end", "2026-07-04T00:00:00Z",
	)

	if len(caller.calls) != 4 || caller.calls[0].tool != "get_conversation_info" ||
		caller.calls[1].tool != "list_conversation_message_v2" ||
		caller.calls[2].tool != "list_conversation_message_v2" ||
		caller.calls[3].tool != "list_messages_by_ids" {
		t.Fatalf("calls=%#v, want preflight, two conversation pages, and enrichment", caller.calls)
	}
	for _, call := range caller.calls {
		if call.tool == "search_messages" {
			t.Fatalf("scoped reaction search used lossy global search: %#v", caller.calls)
		}
	}
	if caller.calls[1].args["openconversation_id"] != "cid-target" || caller.calls[1].args["forward"] != false {
		t.Fatalf("first conversation request=%#v", caller.calls[1])
	}
	wantBoundary := time.UnixMilli(nextCursor).UTC().Format(time.RFC3339Nano)
	if caller.calls[2].args["time"] != wantBoundary {
		t.Fatalf("second page boundary=%#v, want %q", caller.calls[2].args["time"], wantBoundary)
	}
	if ids := caller.calls[3].args["openMsgIds"]; !reflect.DeepEqual(ids, []string{"m1", "m2"}) {
		t.Fatalf("enrichment ids=%#v, want stable deduplicated ids", ids)
	}
	if payload["searchStrategy"] != "conversation_stream" || payload["complete"] != true ||
		payload["count"] != float64(1) || payload["pagesFetched"] != float64(2) {
		t.Fatalf("payload=%#v", payload)
	}
	scope := payload["scope"].(map[string]any)
	if scope["filterMode"] != "source" || scope["sourceComplete"] != true || scope["resultsWithinScope"] != true {
		t.Fatalf("scope=%#v", scope)
	}
	filter := payload["reactionFilter"].(map[string]any)
	if filter["sourceCount"] != float64(2) || filter["matchedCount"] != float64(1) ||
		filter["evidence"] != "conversation_stream_and_message_detail_enrichment" {
		t.Fatalf("reactionFilter=%#v", filter)
	}
	messages := payload["messages"].([]any)
	if messages[0].(map[string]any)["messageId"] != "m1" || messages[0].(map[string]any)["conversationId"] != "cid-target" {
		t.Fatalf("messages=%#v", messages)
	}
}

func TestCrossPlatformCoverageScopedReactionSearchPreservesExplicitSearchCursor(t *testing.T) {
	for _, tc := range []struct {
		name  string
		flag  string
		value string
	}{
		{name: "cursor", flag: "--cursor", value: "cursor-resume"},
		{name: "page token alias", flag: "--page-token", value: "page-token-resume"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			caller := &searchMsgExecutionCaller{
				searchResponse: `{"result":{"messages":[{"openMessageId":"m1","openConversationId":"cid-target"}],"hasMore":false}}`,
				mgetResponse:   `{"result":[{"openMessageId":"m1","openConversationId":"cid-target","emotionReplyList":[{"emoji":"赞","count":1}]}]}`,
			}
			payload := executeSearchMsg(t, caller,
				"--group", "cid-target",
				"--has-reactions",
				"--page-all",
				tc.flag, tc.value,
			)

			if len(caller.calls) != 3 || caller.calls[0].tool != "get_conversation_info" ||
				caller.calls[1].tool != "search_messages" || caller.calls[2].tool != "list_messages_by_ids" {
				t.Fatalf("calls=%#v, want explicit cursor to preserve search_messages strategy", caller.calls)
			}
			if caller.calls[1].args["cursor"] != tc.value {
				t.Fatalf("search cursor=%#v, want %q", caller.calls[1].args["cursor"], tc.value)
			}
			if payload["complete"] != true || payload["count"] != float64(1) {
				t.Fatalf("payload=%#v", payload)
			}
			if _, switched := payload["searchStrategy"]; switched {
				t.Fatalf("payload=%#v, explicit search cursor was silently switched to conversation stream", payload)
			}
		})
	}
}

func TestCrossPlatformCoverageScopedReactionSearchCompletenessBranches(t *testing.T) {
	messageTime := time.Date(2026, 7, 3, 10, 0, 0, 0, time.UTC)
	nextCursor := messageTime.Add(-time.Millisecond).UnixMilli()
	baseArgs := []string{
		"--group", "cid-target",
		"--has-reactions",
		"--page-all",
		"--start", "2026-07-01T00:00:00Z",
		"--end", "2026-07-04T00:00:00Z",
	}
	reactionDetail := `{"result":[{"openMessageId":"m1","emotionReplyList":[{"emoji":"赞","count":1}]}]}`

	t.Run("invalid internal time range", func(t *testing.T) {
		err := executeScopedConversationReactionSearch(nil, map[string]any{}, searchResolvedFilters{}, []string{"cid-target"})
		if err == nil || !strings.Contains(err.Error(), "有效的搜索时间范围") {
			t.Fatalf("err=%v, want internal time-range rejection", err)
		}
	})

	t.Run("first page failure", func(t *testing.T) {
		caller := &searchMsgExecutionCaller{failConversationCall: 1}
		if _, err := executeSearchMsgResult(caller, baseArgs...); err == nil || !strings.Contains(err.Error(), "fixture conversation stream failure") {
			t.Fatalf("err=%v, want first-page failure", err)
		}
	})

	t.Run("page budget continuation", func(t *testing.T) {
		caller := &searchMsgExecutionCaller{
			conversationResponses: []string{fmt.Sprintf(
				`{"result":{"messages":[{"openMessageId":"m1","createTime":%d}],"hasMore":true,"nextCursor":%d}}`,
				messageTime.UnixMilli(), nextCursor,
			)},
			mgetResponse: reactionDetail,
		}
		payload := executeSearchMsg(t, caller, append(baseArgs, "--page-limit", "1")...)
		if payload["complete"] != false || payload["hasMore"] != true || payload["paginationKnown"] != true {
			t.Fatalf("payload=%#v", payload)
		}
		continuations := payload["continuations"].([]any)
		failures := payload["failures"].([]any)
		if len(continuations) != 1 || len(failures) != 0 {
			t.Fatalf("continuations=%#v failures=%#v", continuations, failures)
		}
	})

	t.Run("missing pagination evidence", func(t *testing.T) {
		caller := &searchMsgExecutionCaller{
			conversationResponses: []string{fmt.Sprintf(
				`{"result":{"messages":[{"openMessageId":"m1","createTime":%d}]}}`,
				messageTime.UnixMilli(),
			)},
			mgetResponse: reactionDetail,
		}
		_, payload := executeSearchMsgIncomplete(t, caller, baseArgs...)
		if payload["complete"] != false || payload["paginationKnown"] != false || payload["failedCount"] != 1 {
			t.Fatalf("payload=%#v", payload)
		}
		failure := payload["failures"].([]map[string]any)[0]
		if failure["stage"] != "pagination" || failure["conversationId"] != "cid-target" {
			t.Fatalf("failure=%#v", failure)
		}
	})

	t.Run("later page failure ledger", func(t *testing.T) {
		caller := &searchMsgExecutionCaller{
			conversationResponses: []string{fmt.Sprintf(
				`{"result":{"messages":[{"openMessageId":"m1","createTime":%d}],"hasMore":true,"nextCursor":%d}}`,
				messageTime.UnixMilli(), nextCursor,
			)},
			failConversationCall: 2,
			mgetResponse:         reactionDetail,
		}
		_, payload := executeSearchMsgIncomplete(t, caller, baseArgs...)
		if payload["complete"] != false || payload["failedCount"] != 1 {
			t.Fatalf("payload=%#v", payload)
		}
		failure := payload["failures"].([]map[string]any)[0]
		if failure["stage"] != "read" || failure["conversationId"] != "cid-target" {
			t.Fatalf("failure=%#v", failure)
		}
	})
}

func TestCrossPlatformCoverageScopedReactionSearchScopeAndOptionalOutputBranches(t *testing.T) {
	messageTime := time.Date(2026, 7, 3, 10, 0, 0, 0, time.UTC).UnixMilli()
	baseResponse := fmt.Sprintf(
		`{"result":{"messages":[{"openMessageId":"m1","createTime":%d}],"hasMore":false}}`,
		messageTime,
	)
	baseArgs := []string{
		"--has-reactions", "--page-all",
		"--start", "2026-07-01T00:00:00Z",
		"--end", "2026-07-04T00:00:00Z",
	}

	t.Run("cross-conversation dedupe preserves first scope", func(t *testing.T) {
		caller := &searchMsgExecutionCaller{
			conversationResponses: []string{baseResponse, baseResponse},
			mgetResponse:          `{"result":[{"openMessageId":"m1","openConversationId":null,"emotionReplyList":[{"emoji":"赞","count":1}]}]}`,
		}
		payload := executeSearchMsg(t, caller, append(baseArgs, "--groups", "cid-first,cid-second")...)
		messages := payload["messages"].([]any)
		if payload["complete"] != true || payload["count"] != float64(1) ||
			messages[0].(map[string]any)["conversationId"] != "cid-first" {
			t.Fatalf("payload=%#v", payload)
		}
	})

	t.Run("enrichment scope violation", func(t *testing.T) {
		caller := &searchMsgExecutionCaller{
			conversationResponses: []string{baseResponse},
			wrongMgetScope:        true,
		}
		_, err := executeSearchMsgResult(caller, append(baseArgs, "--group", "cid-target")...)
		if err == nil || !strings.Contains(err.Error(), "超出请求的会话范围") {
			t.Fatalf("err=%v, want scope violation", err)
		}
	})

	t.Run("resolved group and resource ledger", func(t *testing.T) {
		caller := &searchMsgExecutionCaller{
			groupResponse:         `{"result":[{"openConversationId":"cid-target","title":"项目群"}],"hasMore":false}`,
			conversationResponses: []string{`{"result":{"messages":[],"hasMore":false}}`},
		}
		payload := executeSearchMsg(t, caller, append(
			baseArgs,
			"--group", "项目群",
			"--download-resources", "--output-dir", "./downloads", "--dry-run",
		)...)
		if _, ok := payload["resolvedFilters"]; !ok {
			t.Fatalf("payload=%#v, want resolved group evidence", payload)
		}
		if _, ok := payload["resourceDownloads"]; !ok {
			t.Fatalf("payload=%#v, want resource download ledger", payload)
		}
	})
}

func TestCrossPlatformCoverageSearchMsgReactionPredicateValidationStopsBeforeRead(t *testing.T) {
	for _, args := range [][]string{
		{},
		{"--has-reactions"},
		{"--has-reactions", "--page-all", "--no-enrich"},
	} {
		caller := &searchMsgExecutionCaller{}
		_, err := executeSearchMsgResult(caller, args...)
		if err == nil {
			t.Fatalf("invalid reaction query succeeded: %v", args)
		}
		if len(caller.calls) != 0 {
			t.Fatalf("invalid reaction query reached lower service: %v => %#v", args, caller.calls)
		}
	}
}

func TestCrossPlatformCoverageSearchMsgSenderScopeIgnoresNonMatchingIdentityFamily(t *testing.T) {
	caller := &searchMsgExecutionCaller{searchResponse: `{"result":{"messages":[
		{"openMessageId":"wanted","senderOpenDingTalkId":"DAAAAAAAAAAAiE","content":"keep"},
		{"openMessageId":"other-family","senderUserId":"other-user","content":"drop"}
	],"hasMore":false}}`}
	payload := executeSearchMsg(t, caller, "--sender", testCurrentDOpenID, "--no-enrich")
	if payload["complete"] != true || payload["count"] != float64(1) || payload["failedCount"] != float64(0) {
		t.Fatalf("payload=%#v", payload)
	}

	filtered, unverifiable := filterSearchSenderScope(
		[]map[string]any{
			{"openMessageId": "wanted-user", "senderUserId": "wanted-user"},
			{"openMessageId": "other-open-family", "senderOpenDingTalkId": testCurrentDOpenID},
		},
		[]targetresolver.UserResolution{{Selected: targetresolver.User{UserID: "wanted-user"}}},
	)
	if len(filtered) != 1 || len(unverifiable) != 0 {
		t.Fatalf("reverse family filtered=%#v unverifiable=%#v", filtered, unverifiable)
	}
}

func TestCrossPlatformCoverageSearchMsgResolutionFailureEdges(t *testing.T) {
	for _, tc := range []struct {
		name   string
		caller *searchMsgExecutionCaller
		args   []string
	}{
		{
			name:   "group target",
			caller: &searchMsgExecutionCaller{failGroupKeyword: "missing-group"},
			args:   []string{"--group", "missing-group", "--no-enrich"},
		},
		{
			name:   "sender query",
			caller: &searchMsgExecutionCaller{failContactKeyword: "missing-query"},
			args:   []string{"--sender-query", "missing-query", "--no-enrich"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := executeSearchMsgResult(tc.caller, tc.args...); err == nil {
				t.Fatal("resolution failure unexpectedly succeeded")
			}
		})
	}
}

func TestCrossPlatformCoverageSearchMsgRejectsAmbiguousDirectSender(t *testing.T) {
	caller := &searchMsgExecutionCaller{contactResponse: `{"result":[
		{"userId":"fixture-user-1","name":"测试同名发送者"},
		{"userId":"fixture-user-2","name":"测试同名发送者"}
	],"hasMore":false}`}
	_, err := executeSearchMsgResult(caller, "--sender", "测试同名发送者", "--no-enrich")
	var typed *apperrors.Error
	if !errors.As(err, &typed) || typed.Reason != "resolution_ambiguous" {
		t.Fatalf("error=%#v, want resolution_ambiguous", err)
	}
}

func TestCrossPlatformCoverageSearchMsgStableUserIDContinuesWhenDirectoryIsUnavailable(t *testing.T) {
	t.Run("unrelated unique directory candidate never replaces the supplied user id", func(t *testing.T) {
		caller := &searchMsgExecutionCaller{
			contactResponse: `{"result":[{"userId":"other-user","name":"其他用户"}],"hasMore":false}`,
			searchResponse: `{"result":{"messages":[
				{"openMessageId":"wanted","senderUserId":"fixture-user-id","content":"keep"},
				{"openMessageId":"other","senderUserId":"other-user","content":"drop"}
			],"hasMore":false}}`,
		}
		payload := executeSearchMsg(t, caller, "--sender", "fixture-user-id", "--no-enrich")
		if len(caller.calls) != 2 || caller.calls[0].tool != "search_contact_by_key_word" ||
			caller.calls[1].tool != "search_messages" {
			t.Fatalf("calls=%#v", caller.calls)
		}
		if got := caller.calls[1].args["senderUserIds"]; !reflect.DeepEqual(got, []string{"fixture-user-id"}) {
			t.Fatalf("senderUserIds=%#v args=%#v", got, caller.calls[1].args)
		}
		if _, exists := caller.calls[1].args["senderOpenDingTakIds"]; exists {
			t.Fatalf("unrelated candidate leaked into request: %#v", caller.calls[1].args)
		}
		if payload["complete"] != false || payload["count"] != float64(1) ||
			payload["failedCount"] != float64(0) || payload["warningCount"] != float64(1) {
			t.Fatalf("payload=%#v", payload)
		}
		scope := payload["senderScope"].(map[string]any)
		if scope["status"] != "identity_unverified" || scope["targetsResolved"] != false {
			t.Fatalf("senderScope=%#v", scope)
		}
	})

	t.Run("mixed sender preserves positive matches and blocks complete negative conclusion", func(t *testing.T) {
		caller := &searchMsgExecutionCaller{
			failContactKeyword: "stable-user-id",
			searchResponse: `{"result":{"messages":[
				{"openMessageId":"wanted","senderUserId":"stable-user-id","content":"keep"},
				{"openMessageId":"other","senderUserId":"other-user","content":"drop"}
			],"hasMore":false}}`,
		}
		payload := executeSearchMsg(t, caller, "--sender", "stable-user-id", "--no-enrich")
		if len(caller.calls) != 2 || caller.calls[0].tool != "search_contact_by_key_word" ||
			caller.calls[1].tool != "search_messages" {
			t.Fatalf("calls=%#v", caller.calls)
		}
		if got := caller.calls[1].args["senderUserIds"]; !reflect.DeepEqual(got, []string{"stable-user-id"}) {
			t.Fatalf("senderUserIds=%#v", got)
		}
		if payload["count"] != float64(1) || payload["complete"] != false ||
			payload["failedCount"] != float64(0) || payload["warningCount"] != float64(1) {
			t.Fatalf("payload=%#v", payload)
		}
		scope := payload["senderScope"].(map[string]any)
		if scope["status"] != "identity_unverified" || scope["targetsResolved"] != false {
			t.Fatalf("senderScope=%#v", scope)
		}
	})

	t.Run("mixed sender without a stable id match cannot produce a complete negative conclusion", func(t *testing.T) {
		caller := &searchMsgExecutionCaller{
			failContactKeyword: "possibly-a-name",
			searchResponse:     `{"result":{"messages":[],"hasMore":false}}`,
		}
		payload := executeSearchMsg(t, caller, "--sender", "possibly-a-name", "--no-enrich")
		if payload["count"] != float64(0) || payload["complete"] != false ||
			payload["failedCount"] != float64(0) || payload["warningCount"] != float64(1) {
			t.Fatalf("payload=%#v", payload)
		}
		scope := payload["senderScope"].(map[string]any)
		if scope["status"] != "identity_unverified" || scope["targetsResolved"] != false {
			t.Fatalf("senderScope=%#v", scope)
		}
	})

	t.Run("id-only at target bypasses directory", func(t *testing.T) {
		caller := &searchMsgExecutionCaller{
			failContactKeyword: "stable-at-user-id",
			searchResponse:     `{"result":{"messages":[],"hasMore":false}}`,
		}
		payload := executeSearchMsg(t, caller, "--at-ids", "stable-at-user-id", "--no-enrich")
		if len(caller.calls) != 1 || caller.calls[0].tool != "search_messages" {
			t.Fatalf("calls=%#v", caller.calls)
		}
		if got := caller.calls[0].args["atUserIds"]; !reflect.DeepEqual(got, []string{"stable-at-user-id"}) {
			t.Fatalf("atUserIds=%#v", got)
		}
		if payload["complete"] != true {
			t.Fatalf("payload=%#v", payload)
		}
	})
}

func TestCrossPlatformCoverageSearchMsgSenderScopeFailureEdges(t *testing.T) {
	t.Run("execute rejects senderless backend rows", func(t *testing.T) {
		caller := &searchMsgExecutionCaller{searchResponse: `{"result":{"messages":[{"openMessageId":"senderless","content":"missing identity"}],"hasMore":false}}`}
		_, err := executeSearchMsgResult(caller, "--sender", testCurrentDOpenID, "--no-enrich")
		var typed *apperrors.Error
		if !errors.As(err, &typed) || typed.Reason != "search_sender_scope_unverified" {
			t.Fatalf("error=%#v", err)
		}
	})

	resolutions := []targetresolver.UserResolution{{
		Query:    "fixture-user",
		Selected: targetresolver.User{UserID: "wanted-user"},
	}}
	filtered, unverifiable := filterSearchSenderScope(
		[]map[string]any{
			{"content": "missing identity"},
			{"openMessageId": "wanted", "senderUserId": "wanted-user"},
			{"openMessageId": "open-family", "senderOpenDingTalkId": testCurrentDOpenID},
		},
		resolutions,
	)
	if len(filtered) != 1 || !reflect.DeepEqual(unverifiable, []string{"<unknown>"}) {
		t.Fatalf("filtered=%#v unverifiable=%#v", filtered, unverifiable)
	}
	err := searchSenderScopeUnverifiedError(
		append(resolutions, resolutions...),
		[]string{"message-1"},
	)
	var typed *apperrors.Error
	if !errors.As(err, &typed) || typed.Reason != "search_sender_scope_unverified" {
		t.Fatalf("error=%#v", err)
	}
}

func TestCrossPlatformCoverageSearchMsgExplicitDaysMetadata(t *testing.T) {
	caller := &searchMsgExecutionCaller{searchResponse: `{"result":{"messages":[],"hasMore":false}}`}
	payload := executeSearchMsg(t, caller, "--query", "fixture", "--days", "3", "--no-enrich")
	coverage := payload["timeCoverage"].(map[string]any)
	if coverage["source"] != "explicit_days" || coverage["days"] != float64(3) {
		t.Fatalf("coverage=%#v", coverage)
	}
}

func TestCrossPlatformCoverageSearchMsgRejectsNonConversationIDAlias(t *testing.T) {
	caller := &searchMsgExecutionCaller{}
	_, err := executeSearchMsgResult(caller, "--query", "fixture", "--chat-id", "group-name", "--no-enrich")
	var typed *apperrors.Error
	if !errors.As(err, &typed) || typed.Reason != "target_type_mismatch" {
		t.Fatalf("error=%#v", err)
	}
}

func TestCrossPlatformCoverageSearchMsgGroupNameAndDefaultWindowMetadata(t *testing.T) {
	caller := &searchMsgExecutionCaller{searchResponse: `{"result":{"messages":[],"hasMore":false}}`}
	payload := executeSearchMsg(t, caller, "--group", "项目讨论群", "--no-enrich")
	if len(caller.calls) != 3 || caller.calls[0].tool != "search_groups" ||
		caller.calls[1].tool != "get_conversation_info" || caller.calls[2].tool != "search_messages" {
		t.Fatalf("calls=%#v", caller.calls)
	}
	coverage := payload["timeCoverage"].(map[string]any)
	guard := payload["conclusionGuard"].(map[string]any)
	if coverage["source"] != "implicit_default" || coverage["days"] != float64(7) ||
		guard["absenceAcrossAllHistoryAllowed"] != false {
		t.Fatalf("coverage=%#v guard=%#v", coverage, guard)
	}
}

func TestCrossPlatformCoverageSearchMsgPagesAndEnrichesWithAdvancedFilters(t *testing.T) {
	caller := &searchMsgExecutionCaller{mgetResponse: `{"result":[{"openMessageId":"m1","singleChat":false,"resources":[{"resourceId":"file1","resourceType":"file","resourceIdType":"fileId"}],"content":"detail-1","messageAiSendFlag":"DWS"},{"openMessageId":"m2","singleChat":false,"resources":[{"resourceId":"file2","resourceType":"file","resourceIdType":"fileId"}],"content":"detail-2"}]}`}
	payload := executeSearchMsg(t, caller,
		"--query", "周报",
		"--chat-id", "cid-1,cid-2",
		"--sender", testCurrentDOpenID,
		"--at-ids", testCurrentDOpenID2,
		"--is-at-me",
		"--message-type", "file",
		"--only-robot",
		"--chat-type", "group",
		"--start", "2026-07-01T00:00:00+08:00",
		"--end", "2026-07-02T00:00:00+08:00",
		"--page-size", "50",
		"--page-token", "p0",
		"--page-all",
		"--page-limit", "3",
	)

	if len(caller.calls) != 5 {
		t.Fatalf("calls = %#v", caller.calls)
	}
	if caller.calls[0].tool != "get_conversation_info" || caller.calls[0].args["openConversationId"] != "cid-1" ||
		caller.calls[1].tool != "get_conversation_info" || caller.calls[1].args["openConversationId"] != "cid-2" {
		t.Fatalf("scope preflight calls = %#v", caller.calls[:2])
	}
	first := caller.calls[2]
	if first.product != "im" || first.tool != "search_messages" {
		t.Fatalf("first call = %#v", first)
	}
	for key, want := range map[string]any{
		"senderOpenDingTakIds": []string{testCurrentDOpenID},
		"atOpenDingTakIds":     []string{testCurrentDOpenID2},
		"messageType":          "file",
		"onlyRobotMessages":    true,
		"searchConvType":       "group_chat",
	} {
		if !reflect.DeepEqual(first.args[key], want) {
			t.Errorf("%s = %#v, want %#v", key, first.args[key], want)
		}
	}
	if _, exists := first.args["openConversationIds"]; exists {
		t.Fatalf("global fallback unexpectedly forwarded openConversationIds: %#v", first.args)
	}
	if caller.calls[3].args["cursor"] != "c2" {
		t.Fatalf("second cursor = %#v", caller.calls[3].args["cursor"])
	}
	if ids := caller.calls[4].args["openMsgIds"]; !reflect.DeepEqual(ids, []string{"m1", "m2"}) {
		t.Fatalf("mget ids = %#v", ids)
	}
	if payload["complete"] != true || payload["count"] != float64(2) ||
		payload["pagesFetched"] != float64(2) || payload["enrichedCount"] != float64(2) ||
		payload["failedCount"] != float64(0) {
		t.Fatalf("payload = %#v", payload)
	}
	messages, _ := payload["messages"].([]any)
	firstMessage, _ := messages[0].(map[string]any)
	if firstMessage["text"] != "detail-1" {
		t.Fatalf("enriched message = %#v", firstMessage)
	}
	if firstMessage["messageAiSendFlag"] != "DWS" {
		t.Fatalf("enriched AI send flag = %#v", firstMessage)
	}
	scope, _ := payload["scope"].(map[string]any)
	if scope["targetsValidated"] != true || scope["filterMode"] != "client" || scope["resultsWithinScope"] != true {
		t.Fatalf("scope = %#v", scope)
	}
}

func TestCrossPlatformCoverageSearchMsgLaterPageFailurePublishesPartialLedger(t *testing.T) {
	caller := &searchMsgExecutionCaller{failSecondPage: true}
	_, payload := executeSearchMsgIncomplete(t, caller,
		"--query", "周报",
		"--page-all",
		"--no-enrich",
	)
	if payload["complete"] != false || payload["count"] != 1 ||
		payload["failedCount"] != 1 {
		t.Fatalf("payload = %#v", payload)
	}
	failures, _ := payload["failures"].([]map[string]any)
	failure := failures[0]
	if failure["stage"] != "search-page" {
		t.Fatalf("failure = %#v", failure)
	}
}

func TestCrossPlatformCoverageSearchMsgIncompletePreservesTypedRetryDiagnostics(t *testing.T) {
	cause := apperrors.NewAPI(
		"search page rate limited",
		apperrors.WithRetryable(true),
		apperrors.WithRetryAfterSeconds(13),
		apperrors.WithRPCCode(-32029),
		apperrors.WithTraceID("trace-search-page"),
	)
	typed, payload := executeSearchMsgIncomplete(t, &searchMsgExecutionCaller{
		failSecondPage:  true,
		secondPageError: cause,
	}, "--query", "周报", "--page-all", "--no-enrich")
	if !errors.Is(typed, cause) || typed.Category != apperrors.CategoryAPI ||
		!typed.RetryableSet || !typed.Retryable || typed.RetryAfterSeconds == nil || *typed.RetryAfterSeconds != 13 ||
		typed.RPCCode != -32029 || typed.ServerDiag.TraceID != "trace-search-page" ||
		typed.FailureStage != "read" || payload["count"] != 1 {
		t.Fatalf("typed retry contract = %#v, partial=%#v", typed, payload)
	}
	if _, duplicated := typed.Details["failures"]; duplicated {
		t.Fatalf("error details duplicated canonical failure ledger: %#v", typed.Details)
	}
}

func TestCrossPlatformCoverageSearchMsgContinuationAndFailureClassificationBoundaries(t *testing.T) {
	for _, tc := range []struct {
		value any
		want  string
		ok    bool
	}{
		{value: " cursor-1 ", want: "cursor-1", ok: true},
		{value: json.Number("2"), want: "2", ok: true},
		{value: json.Number("0")},
		{value: json.Number("invalid")},
		{value: int(3), want: "3", ok: true},
		{value: int(0)},
		{value: int64(4), want: "4", ok: true},
		{value: int64(-1)},
		{value: float64(5), want: "5", ok: true},
		{value: float64(1.5)},
		{value: struct{}{}},
	} {
		got, ok := searchMsgContinuationCursor(tc.value)
		if got != tc.want || ok != tc.ok {
			t.Errorf("cursor %#v = %q, %t; want %q, %t", tc.value, got, ok, tc.want, tc.ok)
		}
	}

	payload := map[string]any{"nextActions": []map[string]any{{"cliPath": "existing"}}}
	attachSearchMsgEnrichmentRetries(payload, []map[string]any{{"stage": "message-enrichment"}})
	if actions := payload["nextActions"].([]map[string]any); len(actions) != 1 {
		t.Fatalf("empty enrichment IDs added a retry action: %#v", actions)
	}

	caller := &searchMsgExecutionCaller{searchResponse: `{"result":{"messages":[{"openMessageId":"m1","openConversationId":"cid","content":"{\"mediaId\":\"@resource\"}"}],"hasMore":false}}`}
	typed, partial := executeSearchMsgIncomplete(t, caller,
		"--query", "周报", "--no-enrich", "--download-resources", "--output-dir", "./downloads",
	)
	if typed.FailureStage != "resource_download" || typed.Operation != "chat/message_resource_download" || partial["stopReason"] != "resource_download_failure" {
		t.Fatalf("typed = %#v, partial = %#v", typed, partial)
	}

	t.Run("pagination construction failure", func(t *testing.T) {
		injected := errors.New("pagination construction failed")
		testseam.Swap(t, &newSearchResultPagination, func(bool, string) (*output.Pagination, error) {
			return nil, injected
		})
		_, err := executeSearchMsgResult(&searchMsgExecutionCaller{
			searchResponse: `{"result":{"messages":[],"hasMore":false}}`,
		}, "--query", "周报", "--no-enrich")
		var typed *apperrors.Error
		if !errors.As(err, &typed) || typed.Reason != "invalid_result_pagination" || !errors.Is(err, injected) {
			t.Fatalf("error = %#v, want injected pagination failure", err)
		}
	})
}

func TestCrossPlatformCoverageSearchMsgEnrichmentFailureKeepsSearchHits(t *testing.T) {
	caller := &searchMsgExecutionCaller{failEnrichment: true}
	_, payload := executeSearchMsgIncomplete(t, caller, "--query", "周报")
	if payload["complete"] != false || payload["count"] != 1 ||
		payload["enrichedCount"] != 0 || payload["failedCount"] != 1 {
		t.Fatalf("payload = %#v", payload)
	}
}

func TestCrossPlatformCoverageSearchMsgMissingPaginationCannotClaimComplete(t *testing.T) {
	caller := &searchMsgExecutionCaller{omitPagination: true}
	_, payload := executeSearchMsgIncomplete(t, caller, "--query", "周报", "--no-enrich")
	if payload["complete"] != false || payload["count"] != 1 ||
		payload["failedCount"] != 1 {
		t.Fatalf("payload = %#v", payload)
	}
	failures, _ := payload["failures"].([]map[string]any)
	failure := failures[0]
	if failure["stage"] != "search-pagination" {
		t.Fatalf("failure = %#v", failure)
	}
}

func TestCrossPlatformCoverageSearchMsgNumericZeroCursorIsComplete(t *testing.T) {
	caller := &searchMsgExecutionCaller{numericZeroEnd: true}
	payload := executeSearchMsg(t, caller, "--query", "周报", "--no-enrich")
	if payload["complete"] != true || payload["hasMore"] != false || payload["paginationKnown"] != true {
		t.Fatalf("numeric zero cursor pagination = %#v", payload)
	}
	if payload["nextCursor"] != "" {
		t.Fatalf("numeric zero cursor exposed as next page: %#v", payload["nextCursor"])
	}
}

func TestCrossPlatformCoverageSearchMsgMissingMgetItemPublishesFailureLedger(t *testing.T) {
	caller := &searchMsgExecutionCaller{omitMgetItem: true}
	_, payload := executeSearchMsgIncomplete(t, caller, "--query", "周报", "--page-all")
	if payload["complete"] != false || payload["count"] != 2 ||
		payload["enrichedCount"] != 1 || payload["failedCount"] != 1 {
		t.Fatalf("payload = %#v", payload)
	}
	failures, _ := payload["failures"].([]map[string]any)
	failure := failures[0]
	if failure["stage"] != "message-enrichment" {
		t.Fatalf("failure = %#v", failure)
	}
	if missing, _ := failure["missingMessageIds"].([]string); len(missing) != 1 || missing[0] != "m2" {
		t.Fatalf("failure = %#v", failure)
	}
}

func TestSearchMsgScopedFallbackFiltersGlobalResults(t *testing.T) {
	caller := &searchMsgExecutionCaller{searchResponse: `{
		"result": {
			"conversationMessagesList": [
				{"openConversationId":"cid-target","title":"目标群","messages":[{"openMessageId":"m-target","content":"目标"}]},
				{"openConversationId":"cid-other","title":"其他群","messages":[{"openMessageId":"m-other","content":"越界"}]}
			],
			"hasMore": false
		}
	}`}
	payload := executeSearchMsg(t, caller, "--group", "cid-target", "--query", "目标", "--no-enrich")
	if payload["count"] != float64(1) || payload["complete"] != true {
		t.Fatalf("payload = %#v", payload)
	}
	messages, _ := payload["messages"].([]any)
	message, _ := messages[0].(map[string]any)
	if message["conversationId"] != "cid-target" || message["messageId"] != "m-target" {
		t.Fatalf("messages = %#v", messages)
	}
	if len(caller.calls) != 2 || caller.calls[0].tool != "get_conversation_info" || caller.calls[1].tool != "search_messages" {
		t.Fatalf("calls = %#v", caller.calls)
	}
	if _, exists := caller.calls[1].args["openConversationIds"]; exists {
		t.Fatalf("global fallback unexpectedly forwarded scope: %#v", caller.calls[1].args)
	}
}

func TestSearchMsgScopedValidEmptyResultIsComplete(t *testing.T) {
	caller := &searchMsgExecutionCaller{searchResponse: `{"result":{"messages":[],"hasMore":false}}`}
	payload := executeSearchMsg(t, caller, "--group", "cid-empty", "--query", "不存在", "--no-enrich")
	if payload["count"] != float64(0) || payload["complete"] != true {
		t.Fatalf("payload = %#v", payload)
	}
	scope, _ := payload["scope"].(map[string]any)
	if scope["targetsValidated"] != true || scope["sourceComplete"] != true {
		t.Fatalf("scope = %#v", scope)
	}
}

func TestSearchMsgScopedEmptyPartialScanCannotClaimComplete(t *testing.T) {
	caller := &searchMsgExecutionCaller{searchResponse: `{
		"result": {
			"conversationMessagesList": [
				{"openConversationId":"cid-other","messages":[{"openMessageId":"m-other"}]}
			],
			"hasMore": true,
			"nextCursor": "c2"
		}
	}`}
	payload := executeSearchMsg(t, caller,
		"--group", "cid-target", "--query", "周报", "--no-enrich", "--page-limit", "1")
	if payload["count"] != float64(0) || payload["complete"] != false || payload["failedCount"] != float64(0) ||
		payload["stopReason"] != "page_limit" || payload["truncatedByPageLimit"] != true {
		t.Fatalf("payload = %#v", payload)
	}
	scope, _ := payload["scope"].(map[string]any)
	if scope["sourceComplete"] != false {
		t.Fatalf("scope = %#v", scope)
	}
	if failures, _ := payload["failures"].([]any); len(failures) != 0 {
		t.Fatalf("normal page-limit published failure = %#v", failures)
	}
}

func TestSearchMsgInvalidCIDStopsBeforeGlobalSearch(t *testing.T) {
	caller := &searchMsgExecutionCaller{failPreflight: true}
	_, err := executeSearchMsgResult(caller, "--group", "cid-invalid", "--query", "周报", "--no-enrich")
	if err == nil {
		t.Fatal("invalid CID unexpectedly succeeded")
	}
	var typed *apperrors.Error
	if !errors.As(err, &typed) || typed.Reason != "search_conversation_scope_invalid" {
		t.Fatalf("error = %#v", err)
	}
	if len(caller.calls) != 1 || caller.calls[0].tool != "get_conversation_info" {
		t.Fatalf("calls = %#v", caller.calls)
	}
}

func TestCrossPlatformCoverageSearchMsgPreservesAmbiguousPreflightMCPToolErrors(t *testing.T) {
	for _, test := range []struct {
		name string
		want *helpers.CLIError
	}{
		{
			name: "rate limited",
			want: &helpers.CLIError{
				Code:    helpers.CodeMCPToolError,
				Message: `{"success":false,"errorCode":"invalidRequest.rateLimited","errorMsg":"slow down"}`,
			},
		},
		{
			name: "permission denied",
			want: &helpers.CLIError{
				Code:    helpers.CodeMCPToolError,
				Message: `{"success":false,"errorCode":"forbidden.noPermission","errorMsg":"permission denied"}`,
			},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			caller := &searchMsgExecutionCaller{preflightError: test.want}
			_, err := executeSearchMsgResult(caller,
				"--group", "cid-target", "--query", "周报", "--no-enrich")
			if err != test.want {
				t.Fatalf("error = %#v, want original %#v", err, test.want)
			}
			if len(caller.calls) != 1 || caller.calls[0].tool != "get_conversation_info" {
				t.Fatalf("calls = %#v", caller.calls)
			}
		})
	}
}

func TestSearchMsgMissingConversationIdentityFailsClosed(t *testing.T) {
	caller := &searchMsgExecutionCaller{searchResponse: `{"result":{"messages":[{"openMessageId":"m1","content":"unknown"}],"hasMore":false}}`}
	_, err := executeSearchMsgResult(caller, "--group", "cid-target", "--query", "周报", "--no-enrich")
	if err == nil {
		t.Fatal("unverifiable scoped result unexpectedly succeeded")
	}
	var typed *apperrors.Error
	if !errors.As(err, &typed) || typed.Reason != "search_conversation_scope_unverified" {
		t.Fatalf("error = %#v", err)
	}
}

func TestCrossPlatformCoverageSearchMsgScopeFailureBranches(t *testing.T) {
	want := errors.New("preflight unavailable")
	caller := &searchMsgExecutionCaller{preflightError: want}
	_, err := executeSearchMsgResult(caller, "--group", "cid-target", "--query", "周报", "--no-enrich")
	if !errors.Is(err, want) {
		t.Fatalf("preflight error = %v, want %v", err, want)
	}

	caller = &searchMsgExecutionCaller{
		searchResponse: `{"result":{"messages":[{"openMessageId":"m1","openConversationId":"cid-target","content":"sparse"}],"hasMore":false}}`,
		missingMgetCID: true,
	}
	_, err = executeSearchMsgResult(caller, "--group", "cid-target", "--query", "周报")
	var typed *apperrors.Error
	if !errors.As(err, &typed) || typed.Reason != "search_conversation_scope_unverified" {
		t.Fatalf("enrichment scope error = %#v", err)
	}

	err = searchScopeViolationError(
		[]string{"cid-target"},
		[]map[string]any{{"openMessageId": "m-empty"}, {"openMessageId": "m-other", "openConversationId": "cid-other"}},
	)
	typed = nil
	if !errors.As(err, &typed) || typed.Reason != "search_conversation_scope_violation" {
		t.Fatalf("scope violation error = %#v", err)
	}
}

func TestSearchMsgEnrichmentCannotMoveMessageOutsideScope(t *testing.T) {
	caller := &searchMsgExecutionCaller{
		searchResponse: `{"result":{"messages":[{"openMessageId":"m1","openConversationId":"cid-target","content":"sparse"}],"hasMore":false}}`,
		wrongMgetScope: true,
	}
	_, err := executeSearchMsgResult(caller, "--group", "cid-target", "--query", "周报")
	if err == nil {
		t.Fatal("out-of-scope enrichment unexpectedly succeeded")
	}
	var typed *apperrors.Error
	if !errors.As(err, &typed) || typed.Reason != "search_conversation_scope_violation" {
		t.Fatalf("error = %#v", err)
	}
}

func TestCrossPlatformCoverageSearchMsgLarkTimeAliasesAndAscendingOrder(t *testing.T) {
	caller := &searchMsgExecutionCaller{
		firstResponse: `{"result":{"messages":[{"openMessageId":"m2","createTime":1782892800000,"content":"later"},{"openMessageId":"m1","createTime":1782806400000,"content":"earlier"}],"hasMore":false}}`,
	}
	payload := executeSearchMsg(t, caller,
		"--query", "周报",
		"--start-time", "2026-07-01T00:00:00+08:00",
		"--end-time", "2026-07-03T00:00:00+08:00",
		"--sort", "asc",
		"--no-enrich",
	)
	if len(caller.calls) != 1 {
		t.Fatalf("calls = %#v", caller.calls)
	}
	wantStart, _ := time.Parse(time.RFC3339, "2026-07-01T00:00:00+08:00")
	wantEnd, _ := time.Parse(time.RFC3339, "2026-07-03T00:00:00+08:00")
	if caller.calls[0].args["startTime"] != wantStart.UnixMilli() ||
		caller.calls[0].args["endTime"] != wantEnd.UnixMilli() {
		t.Fatalf("time params = %#v", caller.calls[0].args)
	}
	messages := payload["messages"].([]any)
	if messages[0].(map[string]any)["messageId"] != "m1" ||
		messages[1].(map[string]any)["messageId"] != "m2" {
		t.Fatalf("ascending messages = %#v", messages)
	}
	rangeMeta := payload["queryRange"].(map[string]any)
	if rangeMeta["order"] != "asc" || rangeMeta["semantics"] != "[start,end)" {
		t.Fatalf("queryRange = %#v", rangeMeta)
	}
}

func TestCrossPlatformCoverageSearchMsgPagingExitCodes(t *testing.T) {
	if _, err := executeSearchMsgResult(&searchMsgExecutionCaller{}, "--query", "周报", "--page-limit", "2"); apperrors.ExitCode(err) != apperrors.ExitCodeValidation {
		t.Fatalf("bare page-limit: %v", err)
	}
	for code, cause := range map[int]error{1: apperrors.NewAPI("api"), 2: apperrors.NewAuth("expired"), 4: &apperrors.PATError{RawJSON: `{"code":"denied"}`}} {
		payload, err := executeSearchMsgResult(&searchMsgExecutionCaller{failSecondPage: true, secondPageError: cause}, "--query", "周报", "--page-all", "--no-enrich")
		if apperrors.ExitCode(err) != code || payload["complete"] != false || payload["count"] != float64(1) || payload["stopReason"] != "read_failure" {
			t.Fatalf("code=%d err=%v payload=%v", code, err, payload)
		}
	}
}

func TestCrossPlatformCoverageSearchMsgPagingEvidence(t *testing.T) {
	caller := &searchMsgExecutionCaller{firstResponse: `{"result":{"messages":[{"openMessageId":"m2","openConversationId":"cid-2"}],"hasMore":true,"nextCursor":"c2"}}`}
	payload := executeSearchMsg(t, caller, "--query", "周报", "--no-enrich", "--page-all")
	if payload["count"] != float64(1) || payload["pagesFetched"] != float64(2) || payload["complete"] != true {
		t.Fatalf("duplicate rows: %v", payload)
	}
	caller = &searchMsgExecutionCaller{searchResponse: `{"result":{"messages":[{"openMessageId":"m1"}],"hasMore":true}}`}
	_, partial := executeSearchMsgIncomplete(t, caller, "--query", "周报", "--no-enrich", "--page-all")
	if partial["stopReason"] != "pagination_error" || partial["complete"] != false {
		t.Fatalf("unproven result: %v", partial)
	}
	malformed := &searchMsgExecutionCaller{searchResponse: `{"result":{"messages":"invalid","hasMore":false}}`}
	if _, err := executeSearchMsgResult(malformed, "--query", "周报", "--page-all"); apperrors.ExitCode(err) != 1 {
		t.Fatalf("bad rows: %v", err)
	}
}

func TestCrossPlatformCoverageSearchMsgScopePaginationFailure(t *testing.T) {
	const first = `{"result":{"messages":[{"openMessageId":"m1","openConversationId":"cid-1"}],"hasMore":true,"nextCursor":"A"}}`
	const second = `{"result":{"messages":[],"hasMore":true,"nextCursor":"B"}}`
	for _, tc := range []struct {
		name  string
		pages []string
	}{
		{"missing cursor", []string{first, `{"result":{"messages":[],"hasMore":true}}`}},
		{"missing pagination", []string{first, `{"result":{"messages":[]}}`}},
		{"cycle", []string{first, second, first}},
		{"empty pages", []string{first, second, `{"result":{"messages":[],"hasMore":true,"nextCursor":"C"}}`, `{"result":{"messages":[],"hasMore":true,"nextCursor":"D"}}`}},
	} {
		for _, flag := range []string{"group", "groups", "conversation-id", "id", "chat-id", "chat-query"} {
			t.Run(tc.name+"/"+flag, func(t *testing.T) {
				value := "cid-1"
				if flag == "chat-query" {
					value = "项目群"
				}
				caller := &searchMsgExecutionCaller{searchPages: tc.pages, groupResponse: `{"result":[{"openConversationId":"cid-1","title":"项目群"}],"hasMore":false}`}
				err, partial := executeSearchMsgIncomplete(t, caller, "--"+flag, value, "--all-time", "--no-enrich", "--page-all")
				scope, _ := partial["scope"].(map[string]any)
				if apperrors.ExitCode(err) != 1 || partial["stopReason"] != "pagination_error" || partial["complete"] != false ||
					partial["pagesFetched"] != len(tc.pages) || partial["count"] != 1 || scope["sourceComplete"] != false {
					t.Fatalf("unproven search scope: %v %#v", err, partial)
				}
			})
		}
	}
}

func TestCrossPlatformCoverageSearchMsgScopePageLimit(t *testing.T) {
	for _, flag := range []string{"group", "groups", "conversation-id", "id", "chat-id", "chat-query"} {
		t.Run(flag, func(t *testing.T) {
			value := "cid-1"
			if flag == "chat-query" {
				value = "项目群"
			}
			caller := &searchMsgExecutionCaller{searchResponse: `{"result":{"messages":[],"hasMore":true,"nextCursor":"n"}}`}
			got, err := executeSearchMsgResult(caller, "--"+flag, value, "--query", "周报", "--no-enrich", "--page-limit", "1")
			if err != nil || got["stopReason"] != "page_limit" || got["complete"] != false {
				t.Fatalf("flag=%s err=%v payload=%#v", flag, err, got)
			}
		})
	}
	for _, args := range [][]string{{"--groups", " "}, {"--conversation-type", "group"}, {"--at-me"}, {"--group", "cid-1", "--page-limit", "41"}} {
		caller := &searchMsgExecutionCaller{}
		_, err := executeSearchMsgResult(caller, append([]string{"--query", "周报", "--page-limit", "1"}, args...)...)
		if apperrors.ExitCode(err) != apperrors.ExitCodeValidation || len(caller.calls) != 0 {
			t.Fatalf("args=%v err=%v calls=%#v", args, err, caller.calls)
		}
	}
}
