// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");
package chat

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/helpers"
	messagecrypto "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/msgcrypto/message"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/pkg/edition"
)

type mgetTestCaller struct {
	larkAlignmentCaller
	call func(string, map[string]any) (map[string]any, error)
}

func (f *mgetTestCaller) CallTool(_ context.Context, product, tool string, args map[string]any) (*edition.ToolResult, error) {
	f.calls = append(f.calls, larkAlignmentCall{product: product, tool: tool, args: args})
	data, err := f.call(product+"/"+tool, args)
	if err != nil {
		return nil, err
	}
	b, err := json.Marshal(data)
	return &edition.ToolResult{Content: []edition.ContentBlock{{Type: "text", Text: string(b)}}}, err
}
func (f *mgetTestCaller) CallReadTool(ctx context.Context, product, tool string, args map[string]any) (*edition.ToolResult, error) {
	return f.CallTool(ctx, product, tool, args)
}

func invalidMgetIDError() error {
	return apperrors.NewAPI("invalid openMsgId: fixture", apperrors.WithReason("invalid_request"), apperrors.WithServerDiag(apperrors.ServerDiagnostics{ServerErrorCode: "PARAM_ERROR"}))
}

func runMgetTest(t *testing.T, f *mgetTestCaller, args ...string) (map[string]any, error) {
	t.Helper()
	helpers.InitDeps(f)
	root := newPlatformCoverageRoot()
	var buf bytes.Buffer
	root.SetOut(&buf)
	root.SetArgs(append([]string{"chat", "+messages-mget"}, args...))
	err := corecmd.ExecuteForTest(root)
	out := map[string]any{}
	if buf.Len() > 0 {
		if e := json.Unmarshal(buf.Bytes(), &out); e != nil {
			t.Fatal(e)
		}
	}
	return out, err
}

func TestCrossPlatformCoverageMgetForwardedResourceAuth(t *testing.T) {
	quote := func(id string) map[string]any {
		return map[string]any{"openMessageId": id, "openConversationId": "cid-" + id, "mediaId": "@" + id}
	}
	image := map[string]any{
		"openMessageId": "image", "openConversationId": "cid-image", "msgType": "picture",
		"content": `{"mediaId":"@photo","fileId":"drive-file"}`, "quotedMessage": quote("image-quote"),
	}
	record := func(id string, child map[string]any) map[string]any {
		return map[string]any{
			"openMessageId": id, "openConversationId": "cid-" + id, "msgType": "chatRecord",
			"forwardMessages": []any{child},
		}
	}
	inner := record("inner", image)
	for _, tc := range []struct {
		name  string
		child map[string]any
		path  []string
	}{
		{"single", image, []string{"outer", "image"}},
		{"nested", inner, []string{"outer", "inner", "image"}},
		{"three levels", record("middle", inner), []string{"outer", "middle", "inner", "image"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			outer := record("outer", tc.child)
			outer["quotedMessage"] = quote("outer-quote")
			caller := &mgetTestCaller{call: func(tool string, _ map[string]any) (map[string]any, error) {
				if tool != "im/list_messages_by_ids" {
					t.Fatalf("unexpected call to %s", tool)
				}
				return map[string]any{"result": []any{outer}}, nil
			}}
			out, err := runMgetTest(t, caller, "--msg-ids", "outer", "--no-reactions", "--no-threads")
			if err != nil {
				t.Fatal(err)
			}
			row := out["messages"].([]any)[0].(map[string]any)
			for depth, id := range tc.path {
				if depth > 0 {
					row = row["forwarded"].([]any)[0].(map[string]any)
				}
				if row["messageId"] != id || row["conversationId"] != "cid-"+id ||
					row["msgType"] != row["messageType"] || row["msgType"] == nil {
					t.Fatalf("%s lost its identity or type alias: %#v", id, row)
				}
				want := map[string]string{"@photo": "outer", "@image-quote": "image-quote", "drive-file": ""}
				if id == "outer" {
					want["@outer-quote"] = "outer-quote"
				}
				checkMgetDownloadArgs(t, row, want)
				if id == "outer" || id == "image" {
					quoted := row["quotedMessage"].(map[string]any)
					quoteID := id + "-quote"
					if quoted["messageId"] != quoteID || quoted["conversationId"] != "cid-"+quoteID {
						t.Fatalf("%s lost quote identity: %#v", id, quoted)
					}
					checkMgetDownloadArgs(t, quoted, map[string]string{"@" + quoteID: quoteID})
				}
			}
		})
	}
}

func checkMgetDownloadArgs(t *testing.T, row map[string]any, wantOwners map[string]string) {
	t.Helper()
	refs, _ := row["resourceRefs"].([]any)
	// Each media ID has a download owner. Drive files need only their file ID.
	for _, raw := range refs {
		ref := raw.(map[string]any)
		id := ref["resourceId"].(string)
		owner, ok := wantOwners[id]
		if !ok {
			t.Fatalf("%v unexpected resource %q", row["messageId"], id)
		}
		delete(wantOwners, id)
		want := map[string]any{"type": "fileId", "resource-id": id}
		if owner != "" {
			want = map[string]any{"type": "mediaId", "resource-id": id, "message-id": owner, "open-conversation-id": "cid-" + owner}
		}
		download := ref["download"].(map[string]any)
		if download["ready"] != true || !reflect.DeepEqual(download["arguments"], want) {
			t.Errorf("%v resource %s download = %#v, want ready with %#v", row["messageId"], id, download, want)
		}
	}
	if len(wantOwners) != 0 {
		t.Fatalf("%v missing resources: %v", row["messageId"], wantOwners)
	}
}

func TestCrossPlatformCoverageMgetIsolatesBadIDsAndKeepsRequestOrder(t *testing.T) {
	f := &mgetTestCaller{call: func(tool string, args map[string]any) (map[string]any, error) {
		if tool != "im/list_messages_by_ids" {
			t.Fatalf("unexpected %s", tool)
		}
		ids := args["openMsgIds"].([]string)
		for _, id := range ids {
			if strings.HasPrefix(id, "bad") {
				return nil, invalidMgetIDError()
			}
		}
		items := []map[string]any{{"openMessageId": "foreign", "content": "must not escape"}}
		for i := len(ids) - 1; i >= 0; i-- {
			if ids[i] != "missing" {
				items = append(items, map[string]any{"openMessageId": ids[i]}, map[string]any{"openMessageId": ids[i]})
			}
		}
		return map[string]any{"result": items}, nil
	}}
	out, err := runMgetTest(t, f, "--message-id", "ok2,bad1,ok1,missing,bad2,ok2", "--no-reactions", "--no-threads")
	if err != nil {
		t.Fatal(err)
	}
	if out["foundCount"] != float64(2) || out["notFoundCount"] != float64(3) || out["complete"] != false || out["messagesComplete"] != false {
		t.Fatalf("counts: %#v", out)
	}
	items := out["messages"].([]any)
	if len(items) != 2 || items[0].(map[string]any)["messageId"] != "ok2" || items[1].(map[string]any)["messageId"] != "ok1" {
		t.Fatalf("items: %#v", items)
	}
	failures := out["failures"].([]any)
	for i, want := range []string{"invalid_message_id", "not_returned", "invalid_message_id"} {
		if failures[i].(map[string]any)["reason"] != want {
			t.Fatalf("failures: %#v", failures)
		}
	}
	if len(f.calls) > 9 {
		t.Fatalf("unbounded %d", len(f.calls))
	}
}

func TestCrossPlatformCoverageMgetSplitBoundAndNoSystemicFanout(t *testing.T) {
	t.Run("all invalid bounded", func(t *testing.T) {
		f := &mgetTestCaller{call: func(string, map[string]any) (map[string]any, error) { return nil, invalidMgetIDError() }}
		ids := []string{}
		for i := 0; i < 50; i++ {
			ids = append(ids, fmt.Sprintf("bad%d", i))
		}
		out, err := runMgetTest(t, f, "--msg-ids", strings.Join(ids, ","), "--no-reactions", "--no-threads")
		var typed *apperrors.Error
		if !errors.As(err, &typed) || typed.Reason != "message_batch_failed" || len(f.calls) != 99 || typed.Details["foundCount"] != 0 || len(typed.Details["failures"].([]map[string]any)) != 50 {
			t.Fatalf("all-invalid: %#v %v calls=%d", out, err, len(f.calls))
		}
	})
	for _, cause := range []error{apperrors.NewAuth("expired"), apperrors.NewAPI("limited", apperrors.WithReason("rate_limited")), apperrors.NewAPI("other required argument", apperrors.WithReason("invalid_request"), apperrors.WithServerDiag(apperrors.ServerDiagnostics{ServerErrorCode: "PARAM_ERROR"})), fmt.Errorf("invalid openMsgId: untyped")} {
		t.Run(cause.Error(), func(t *testing.T) {
			f := &mgetTestCaller{call: func(string, map[string]any) (map[string]any, error) { return nil, cause }}
			_, err := runMgetTest(t, f, "--msg-ids", "ok,bad", "--no-reactions", "--no-threads")
			if err == nil || len(f.calls) != 1 {
				t.Fatalf("systemic error fanout: %v %d", err, len(f.calls))
			}
		})
	}
	t.Run("systemic after success retains data", func(t *testing.T) {
		f := &mgetTestCaller{call: func(_ string, args map[string]any) (map[string]any, error) {
			ids := args["openMsgIds"].([]string)
			if len(ids) == 3 {
				return nil, invalidMgetIDError()
			}
			if ids[0] == "ok" {
				return map[string]any{"result": []map[string]any{{"openMessageId": "ok"}}}, nil
			}
			return nil, apperrors.NewAuth("expired")
		}}
		out, err := runMgetTest(t, f, "--msg-ids", "ok,bad,unknown")
		if err != nil || len(f.calls) != 3 || out["foundCount"] != float64(1) {
			t.Fatalf("lost partial: %#v %v", out, err)
		}
		for _, failure := range out["failures"].([]any) {
			if failure.(map[string]any)["reason"] != "query_aborted" {
				t.Fatal(failure)
			}
		}
	})
}

func TestCrossPlatformCoverageMgetEnrichesReactionsAndBoundedThreads(t *testing.T) {
	f := &mgetTestCaller{call: func(tool string, args map[string]any) (map[string]any, error) {
		switch tool {
		case "im/list_messages_by_ids":
			return map[string]any{"result": []map[string]any{
				{"openMessageId": "root", "openConversationId": "cid", "openConvThreadId": "thread", "atOpenDingTalkIds": []string{"D-mention"}, "atAll": true},
				{"openMessageId": "same-thread", "openConversationId": "cid", "openConvThreadId": "thread"},
			}}, nil
		case "chat/list_topic_replies":
			if !reflect.DeepEqual(args, map[string]any{"openconversationId": "cid", "topicId": "thread", "pageSize": 10, "forward": false}) {
				t.Fatal(args)
			}
			items := []map[string]any{}
			for i := 0; i < 12; i++ {
				items = append(items, map[string]any{"openMessageId": fmt.Sprintf("reply%d", i), "content": "reply"})
			}
			return map[string]any{"result": map[string]any{"messages": items, "hasMore": false}}, nil
		case "im/list_message_emotion_replies":
			ids := args["openMessageIds"].([]string)
			if len(ids) > 20 {
				t.Fatal("reaction budget")
			}
			items := []map[string]any{}
			for _, id := range ids {
				items = append(items, map[string]any{"openMessageId": id, "emotionReplyList": []map[string]any{{
					"emoji": "smile", "replyUsers": []string{"u1"}, "replyUsersScope": "sample",
					"replyUserDetails": []map[string]any{{"openDingTalkId": "D-reaction"}},
					"emotionId":        "text-1", "backgroundId": "im_bg_1",
				}}})
			}
			return map[string]any{"result": map[string]any{"messages": items}}, nil
		default:
			t.Fatalf("unexpected %s", tool)
			return nil, nil
		}
	}}
	out, err := runMgetTest(t, f, "--message-ids", "root,same-thread")
	if err != nil {
		t.Fatal(err)
	}
	ledger := out["enrichment"].(map[string]any)
	if out["messagesComplete"] != true || out["complete"] != false || ledger["threadRequests"] != float64(1) || ledger["threadReplyCount"] != float64(10) {
		t.Fatal(out)
	}
	rows := out["messages"].([]any)
	first, second := rows[0].(map[string]any), rows[1].(map[string]any)
	if first["reactions"] == nil || second["reactions"] == nil || second["thread"] != nil {
		t.Fatal(rows)
	}
	if first["atAll"] != true || !reflect.DeepEqual(first["atOpenDingTalkIds"], []any{"D-mention"}) {
		t.Fatalf("batch lookup lost mentions: %#v", first)
	}
	for _, item := range []map[string]any{first, second} {
		detail := item["reactions"].(map[string]any)["details"].([]any)[0].(map[string]any)
		if detail["replyUsersScope"] != "sample" ||
			!reflect.DeepEqual(detail["replyUserDetails"], []any{map[string]any{"openDingTalkId": "D-reaction"}}) ||
			!reflect.DeepEqual(detail["replyUsers"], []any{"u1"}) ||
			detail["emotionId"] != "text-1" || detail["backgroundId"] != "im_bg_1" {
			t.Fatalf("dedicated reaction lookup lost people: %#v", detail)
		}
	}
	view := first["thread"].(map[string]any)
	if view["rawReplies"] != nil || view["complete"] != false {
		t.Fatal(view)
	}
	for _, reply := range view["replies"].([]any) {
		item := reply.(map[string]any)
		if item["reactions"] == nil || item["conversationId"] != "cid" || item["threadId"] != "thread" {
			t.Fatal(item)
		}
	}
}

func TestCrossPlatformCoverageMgetDeduplicatesThreadRepliesWithOrWithoutRoot(t *testing.T) {
	for _, withRoot := range []bool{true, false} {
		t.Run(fmt.Sprint(withRoot), func(t *testing.T) {
			ids := "known,overlap"
			messages := []map[string]any{
				{"openMessageId": "known", "openConversationId": "cid", "openConvThreadId": "topic", "threadRootMessage": false},
				{"openMessageId": "overlap", "openConversationId": "cid"},
			}
			if withRoot {
				ids += ",root"
				messages = append(messages, map[string]any{
					"openMessageId": "root", "openConversationId": "cid", "openConvThreadId": "topic", "threadRootMessage": true,
				})
			}
			f := &mgetTestCaller{call: func(tool string, _ map[string]any) (map[string]any, error) {
				switch tool {
				case "im/list_messages_by_ids":
					return map[string]any{"result": messages}, nil
				case "chat/list_topic_replies":
					return map[string]any{"result": map[string]any{
						"messages": []map[string]any{
							{"openMessageId": "known"}, {"openMessageId": "overlap"},
							{"openMessageId": "nested"}, {"openMessageId": "nested"},
						},
						"hasMore": true, "nextCursor": 1780000000000,
					}}, nil
				default:
					t.Fatalf("unexpected %s", tool)
					return nil, nil
				}
			}}
			out, err := runMgetTest(t, f, "--msg-ids", ids, "--no-reactions")
			if err != nil || len(f.calls) != 2 {
				t.Fatalf("output=%#v err=%v calls=%v", out, err, f.calls)
			}
			rows := out["messages"].([]any)
			overlap := rows[1].(map[string]any)
			if overlap["threadId"] != "topic" || overlap["threadRootMessage"] != false || overlap["thread"] != nil {
				t.Fatal(overlap)
			}
			anchor := rows[0].(map[string]any)
			if withRoot {
				if anchor["thread"] != nil {
					t.Fatal(anchor)
				}
				anchor = rows[2].(map[string]any)
			}
			view := anchor["thread"].(map[string]any)
			replies := view["replies"].([]any)
			if view["complete"] != false || view["hasMore"] != true || view["nextCursor"] != float64(1780000000000) ||
				len(replies) != 1 || replies[0].(map[string]any)["messageId"] != "nested" {
				t.Fatal(view)
			}
		})
	}
}

func TestCrossPlatformCoverageMgetEnrichmentFailureKeepsMessages(t *testing.T) {
	for _, mode := range []string{"error", "unknown", "missing", "malformed", "empty", "no-threads"} {
		t.Run(mode, func(t *testing.T) {
			f := &mgetTestCaller{call: func(tool string, args map[string]any) (map[string]any, error) {
				if tool == "im/list_messages_by_ids" {
					return map[string]any{"result": []map[string]any{{"openMessageId": "root", "openConversationId": "cid", "openConvThreadId": "thread"}}}, nil
				}
				if tool == "chat/list_topic_replies" {
					if mode == "no-threads" {
						t.Fatal("must skip threads")
					}
					return map[string]any{"result": map[string]any{"messages": []any{}, "hasMore": false}}, nil
				}
				switch mode {
				case "error":
					return nil, fmt.Errorf("offline")
				case "unknown":
					return map[string]any{"success": true}, nil
				case "malformed":
					return map[string]any{"result": map[string]any{"messages": []map[string]any{{"openMessageId": "root", "emotionReplyList": []any{"invalid"}}}}}, nil
				case "missing":
					return map[string]any{"result": map[string]any{"messages": []any{}}}, nil
				default:
					return map[string]any{"result": map[string]any{"messages": []map[string]any{{"openMessageId": "root", "emotionReplyList": []any{}}}}}, nil
				}
			}}
			args := []string{"--msg-ids", "root"}
			if mode == "no-threads" {
				args = append(args, "--no-threads")
			}
			out, err := runMgetTest(t, f, args...)
			if err != nil || out["foundCount"] != float64(1) || out["messagesComplete"] != true {
				t.Fatalf("%#v %v", out, err)
			}
			wantComplete := mode == "empty" || mode == "no-threads"
			if out["complete"] != wantComplete {
				t.Fatalf("complete: %#v", out)
			}
		})
	}
}

func TestCrossPlatformCoverageMessageMarkdownDetails(t *testing.T) {
	f := &mgetTestCaller{call: func(tool string, args map[string]any) (map[string]any, error) {
		if tool != "im/list_messages_by_ids" {
			t.Fatalf("unexpected %s", tool)
		}
		return map[string]any{"result": []map[string]any{
			{"openMessageId": "same-id", "messageType": "markdown", "markdownTitle": " title ", "content": "body"},
			{"openMessageId": "historical", "msgType": "markdown", "markdownTitle": " ", "content": "historical body"},
		}}, nil
	}}
	out, err := runMgetTest(t, f, "--msg-ids", "same-id,historical", "--no-reactions", "--no-threads")
	if err != nil {
		t.Fatal(err)
	}
	rows := out["messages"].([]any)
	row := rows[0].(map[string]any)
	if row["messageId"] != "same-id" || row["messageType"] != "markdown" || row["msgType"] != "markdown" ||
		row["markdownTitle"] != " title " || row["text"] != "body" {
		t.Fatalf("details = %#v", row)
	}
	historical := rows[1].(map[string]any)
	if historical["messageType"] != "markdown" || historical["msgType"] != "markdown" || historical["text"] != "historical body" {
		t.Fatalf("legacy type or body = %#v", historical)
	}
	if _, present := historical["markdownTitle"]; present {
		t.Fatalf("blank title = %#v", historical)
	}
}

func TestCrossPlatformCoverageMgetMediaAndMessageState(t *testing.T) {
	f := &mgetTestCaller{call: func(tool string, args map[string]any) (map[string]any, error) {
		switch tool {
		case "im/list_messages_by_ids":
			return map[string]any{"result": []map[string]any{
				{"openMessageId": "audio", "openConversationId": "cid", "readStatus": "READ",
					"mediaContent": map[string]any{"type": "audio_transcript", "status": "available", "text": "spoken words"}},
				{"openMessageId": "image", "openConversationId": "cid", "readStatus": "UNREAD",
					"mediaContent": map[string]any{"type": "image_ocr", "status": "available", "text": "image words"}},
				{"openMessageId": "file", "openConversationId": "other", "resources": []map[string]any{
					{"resourceId": "fc", "resourceIdType": "fileId", "resourceType": "file", "fileName": "report.pdf", "fileType": "pdf"},
				}},
			}}, nil
		case "im/list_pin_messages":
			if args["openConversationId"] == "other" {
				return nil, apperrors.NewAPI("pin query failed")
			}
			return map[string]any{"result": map[string]any{
				"messages": []map[string]any{{"openMessageId": "audio"}}, "hasMore": true, "nextCursor": 120,
			}}, nil
		case "im/list_message_favorites":
			return map[string]any{"result": map[string]any{
				"items": []map[string]any{{"openMessageId": "image"}}, "hasMore": false,
			}}, nil
		default:
			t.Fatalf("unexpected %s", tool)
			return nil, nil
		}
	}}
	out, err := runMgetTest(t, f, "--msg-ids", "audio,image,file", "--no-reactions", "--no-threads", "--with-message-state")
	if err != nil {
		t.Fatal(err)
	}
	if len(f.calls) != 4 || out["complete"] != false || out["messagesComplete"] != true {
		t.Fatalf("calls=%d output=%#v", len(f.calls), out)
	}
	items := out["messages"].([]any)
	audio, image, file := items[0].(map[string]any), items[1].(map[string]any), items[2].(map[string]any)
	if audio["readStatus"] != "READ" || audio["pinned"] != true || audio["favorited"] != false ||
		audio["mediaContent"].(map[string]any)["text"] != "spoken words" {
		t.Fatalf("audio: %#v", audio)
	}
	if image["readStatus"] != "UNREAD" || image["pinned"] != nil || image["favorited"] != true ||
		image["mediaContent"].(map[string]any)["text"] != "image words" {
		t.Fatalf("image: %#v", image)
	}
	if file["readStatus"] != nil || file["pinned"] != nil || file["favorited"] != false || file["mediaContent"] != nil {
		t.Fatalf("file: %#v", file)
	}
	ref := file["resourceRefs"].([]any)[0].(map[string]any)
	if ref["fileType"] != "pdf" || ref["name"] != "report.pdf" || ref["download"].(map[string]any)["ready"] != true {
		t.Fatalf("resource: %#v", ref)
	}
	state := out["messageState"].(map[string]any)
	pins := state["pinQueries"].([]any)
	if state["complete"] != false || pins[0].(map[string]any)["nextCursor"] != float64(120) ||
		pins[1].(map[string]any)["status"] != "lookup_failed" {
		t.Fatalf("state: %#v", state)
	}
}

func TestCrossPlatformCoverageMgetStateKeepsUnknownWhenFavoriteResponseFails(t *testing.T) {
	f := &mgetTestCaller{call: func(tool string, _ map[string]any) (map[string]any, error) {
		switch tool {
		case "im/list_messages_by_ids":
			return map[string]any{"result": []map[string]any{{"openMessageId": "m", "openConversationId": "cid"}}}, nil
		case "im/list_pin_messages":
			return map[string]any{"messages": []any{}, "hasMore": false}, nil
		case "im/list_message_favorites":
			return map[string]any{"result": map[string]any{"hasMore": false}}, nil
		default:
			t.Fatalf("unexpected %s", tool)
			return nil, nil
		}
	}}
	out, err := runMgetTest(t, f, "--msg-ids", "m", "--no-reactions", "--no-threads", "--with-message-state")
	if err != nil {
		t.Fatal(err)
	}
	message := out["messages"].([]any)[0].(map[string]any)
	state := out["messageState"].(map[string]any)
	if message["pinned"] != false || message["favorited"] != nil || out["complete"] != false ||
		state["favoriteQuery"].(map[string]any)["status"] != "response_shape_unknown" {
		t.Fatalf("output: %#v", out)
	}
}

func TestCrossPlatformCoverageMgetStatePreservesUnknownForUnidentifiedFavorites(t *testing.T) {
	f := &mgetTestCaller{call: func(tool string, _ map[string]any) (map[string]any, error) {
		switch tool {
		case "im/list_messages_by_ids":
			return map[string]any{"messages": []map[string]any{{"openMessageId": "m"}, {"openMessageId": "other"}}}, nil
		case "im/list_message_favorites":
			return map[string]any{"items": []map[string]any{{"openMsgId": "m"}, {"openMessageId": true}}, "hasMore": false}, nil
		default:
			t.Fatalf("unexpected %s", tool)
			return nil, nil
		}
	}}
	out, err := runMgetTest(t, f, "--msg-ids", "m,other", "--no-reactions", "--no-threads", "--with-message-state")
	if err != nil {
		t.Fatal(err)
	}
	items := out["messages"].([]any)
	first, other := items[0].(map[string]any), items[1].(map[string]any)
	state := out["messageState"].(map[string]any)
	pins := state["pinQueries"].([]any)
	if first["favorited"] != true || other["favorited"] != nil || first["pinned"] != nil ||
		len(pins) != 1 || pins[0].(map[string]any)["status"] != "conversation_missing" {
		t.Fatalf("output: %#v", out)
	}
}

func TestCrossPlatformCoverageMgetStateSkipsEmptyOrAbortedBatches(t *testing.T) {
	t.Run("empty", func(t *testing.T) {
		f := &mgetTestCaller{call: func(tool string, _ map[string]any) (map[string]any, error) {
			if tool != "im/list_messages_by_ids" {
				t.Fatalf("unexpected %s", tool)
			}
			return map[string]any{"messages": []any{}}, nil
		}}
		out, err := runMgetTest(t, f, "--msg-ids", "missing", "--no-reactions", "--no-threads", "--with-message-state")
		if err != nil || out["messageState"].(map[string]any)["favoriteQuery"].(map[string]any)["status"] != "no_messages" {
			t.Fatalf("output: %#v err=%v", out, err)
		}
	})
	t.Run("aborted after partial result", func(t *testing.T) {
		f := &mgetTestCaller{call: func(tool string, args map[string]any) (map[string]any, error) {
			if tool != "im/list_messages_by_ids" {
				t.Fatalf("unexpected %s", tool)
			}
			ids := args["openMsgIds"].([]string)
			if len(ids) > 1 {
				return nil, invalidMgetIDError()
			}
			if ids[0] == "m" {
				return map[string]any{"messages": []map[string]any{{"openMessageId": "m", "readStatus": "READ"}}}, nil
			}
			return nil, errors.New("transport stopped")
		}}
		out, err := runMgetTest(t, f, "--msg-ids", "m,bad", "--no-reactions", "--no-threads", "--with-message-state")
		if err != nil {
			t.Fatal(err)
		}
		if out["messageState"].(map[string]any)["status"] != "query_aborted" ||
			out["messages"].([]any)[0].(map[string]any)["readStatus"] != "READ" || out["complete"] != false {
			t.Fatalf("output: %#v", out)
		}
	})
}

func TestCrossPlatformCoverageMgetRetainsDecryptLedgerForOverlappingReplies(t *testing.T) {
	swapMessageReadCryptoClient(t, &messagecrypto.Client{
		Identity: func(context.Context, string) (messagecrypto.Identity, error) {
			return messagecrypto.Identity{CorpID: "corp-1", StaffID: "staff-1"}, nil
		},
		OpenSession: func(context.Context, messagecrypto.SessionOptions) (*messagecrypto.Session, error) {
			return &messagecrypto.Session{Cipher: messageReadFakeCipher{}, CorpID: "corp-1", StaffID: "staff-1"}, nil
		},
		BackendReady: func() bool { return true },
		PolicyCache:  messagecrypto.NewPolicyCache(nil),
	})
	f := &larkAlignmentCaller{responses: map[string]string{
		"chat/list_topic_replies":        `{"result":{"messages":[{"openMessageId":"fav","openConversationId":"cid"},{"openMessageId":"new","openConversationId":"cid","content":"` + testCipher + `"}],"hasMore":false}}`,
		"im/get_message_crypto_policy":   `{"result":{"mode":"required","reason":"admin-required"}}`,
		"im/batch_ding_decrypt_messages": `{"result":{"items":[{"messageId":"fav","status":"success","plaintextContent":"fav decrypted"},{"messageId":"new","status":"success","plaintextContent":"new decrypted"}]}}`,
	}}
	rt := optimizationRuntime(t, f, MessagesMget, map[string]string{"no-reactions": "true"})
	retained := map[string]any{"openMessageId": "fav", "openConversationId": "cid", "openConvThreadId": "topic", "content": testCipher}
	ledger, views, _ := EnrichMessageDetails(rt, []map[string]any{retained})
	if ledger["complete"] != true || ledger["threadReplyCount"] != 2 {
		t.Fatalf("ledger = %#v", ledger)
	}
	view := views["fav"]
	if view == nil || view["complete"] != true {
		t.Fatalf("view = %#v", view)
	}
	if retained["content"] != "fav decrypted" {
		t.Fatalf("retained message was not decrypted: %#v", retained["content"])
	}
	replies := view["replies"].([]map[string]any)
	if len(replies) != 1 {
		t.Fatalf("overlapping reply duplicated in view replies: %#v", replies)
	}
	if replies[0]["messageId"] != "new" || replies[0]["text"] != "new decrypted" {
		t.Fatalf("view replies = %#v", replies)
	}
}

func TestCrossPlatformCoverageMgetReportsMissingAnchorIdentityAsIncomplete(t *testing.T) {
	f := &larkAlignmentCaller{responses: map[string]string{
		"chat/list_topic_replies": `{"result":{"messages":[{"openMessageId":"r1","openConversationId":"cid"}],"hasMore":false}}`,
	}}
	rt := optimizationRuntime(t, f, MessagesMget, map[string]string{"no-reactions": "true"})
	anchored := map[string]any{"openMessageId": "anchor", "openConversationId": "cid", "openConvThreadId": "t1", "threadRootMessage": true}
	orphan := map[string]any{"openConvThreadId": "t2"}
	ledger, views, _ := EnrichMessageDetails(rt, []map[string]any{anchored, orphan})
	if ledger["complete"] != false || ledger["threadRequests"] != 1 {
		t.Fatalf("ledger = %#v", ledger)
	}
	failures := ledger["failures"].([]map[string]any)
	if len(failures) != 0 {
		t.Fatalf("identity disclosure must not count as a query failure: %#v", failures)
	}
	disclosures := ledger["disclosures"].([]map[string]any)
	if len(disclosures) != 1 {
		t.Fatalf("disclosures = %#v", disclosures)
	}
	entry := disclosures[0]
	if entry["reason"] != "anchor_identity_missing" || entry["threadId"] != "t2" {
		t.Fatalf("disclosure entry = %#v", entry)
	}
	view := views["anchor"]
	if view == nil || view["complete"] != true {
		t.Fatalf("anchored view must stay complete via hasMore=false: %#v", view)
	}
	if len(f.calls) != 1 {
		t.Fatalf("unanchorable row must not trigger a thread lookup: %#v", f.calls)
	}
	if orphan["openConvThreadId"] != "t2" {
		t.Fatalf("orphan row must be kept unbound: %#v", orphan)
	}
}
