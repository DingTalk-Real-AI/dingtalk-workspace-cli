// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package smart

import (
	"bytes"
	"encoding/json"
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/helpers"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/shortcut"
)

func TestCrossPlatformCoverageSafeResourceQueryDownloadsStayReadOnly(t *testing.T) {
	for _, command := range []shortcut.Shortcut{AtMe, ChatMessages, SearchMsg, ThreadReplies} {
		if command.Risk != shortcut.RiskRead {
			t.Errorf("%s risk contract = %q", command.Command, command.Risk)
		}
	}
}

func TestCrossPlatformCoverageAtMeEmptyResultKeepsMessagesAndItemsIterable(t *testing.T) {
	caller := &platformCoverageCaller{}
	helpers.InitDeps(caller)
	root := newPlatformCoverageRoot()
	var output bytes.Buffer
	root.SetOut(&output)
	root.SetArgs([]string{"chat", "+at-me", "--format", "json"})
	if err := corecmd.ExecuteForTest(root); err != nil {
		t.Fatal(err)
	}
	var payload map[string]any
	if err := json.Unmarshal(output.Bytes(), &payload); err != nil {
		t.Fatalf("decode output: %v\n%s", err, output.String())
	}
	for _, key := range []string{"messages", "items"} {
		rows, ok := payload[key].([]any)
		if !ok || len(rows) != 0 {
			t.Fatalf("%s = %#v, want empty array", key, payload[key])
		}
	}
}

func TestCrossPlatformCoverageMessageReadShortcutsPublishResourceDownloadPlans(t *testing.T) {
	message := `{
		"openMessageId":"msg", "openConversationId":"cid", "content":"{\"mediaId\":\"@image\"}",
		"resources":[{"resourceId":"folder1","resourceIdType":"dentryUuid","resourceType":"folder","fileName":"docs"}],
		"quotedMessage":{"openMessageId":"quoted","content":"{\"fileId\":\"@quoted-file\"}"},
		"forwardMessages":[{
			"openMessageId":"record", "openConversationId":"cid-record", "msgType":"chatRecord",
			"forwardMessages":[{
				"openMessageId":"image", "openConversationId":"cid-image", "msgType":"picture",
				"senderName":"Alice", "msgTime":"t", "threadRootMessage":false, "content":{"mediaId":"@photo"}
			}]
		}]
	}`
	tests := []struct {
		name      string
		tool      string
		response  string
		args      []string
		resultKey string
	}{
		{
			name:      "chat messages",
			tool:      "chat/list_conversation_message_v2",
			response:  `{"result":{"hasMore":false,"messages":[` + message + `]}}`,
			args:      []string{"chat", "+chat-messages", "--no-reactions", "--conversation-id", "cid"},
			resultKey: "messages",
		},
		{
			name:      "search",
			tool:      "im/search_messages",
			response:  `{"result":{"messages":[` + message + `],"hasMore":false}}`,
			args:      []string{"chat", "+search-msg", "--no-reactions", "--query", "x", "--no-enrich"},
			resultKey: "messages",
		},
		{
			name:      "at me",
			tool:      "chat/search_at_me_message",
			response:  `{"result":{"conversationMessagesList":[{"openConversationId":"cid","messages":[` + message + `]}]}}`,
			args:      []string{"chat", "+at-me"},
			resultKey: "messages",
		},
		{
			name:      "thread replies",
			tool:      "chat/list_topic_replies",
			response:  `{"result":{"hasMore":false,"messages":[` + message + `]}}`,
			args:      []string{"chat", "+thread-replies", "--no-reactions", "--group", "cid", "--thread-id", "thread"},
			resultKey: "replies",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			caller := &smartCoverageCaller{responses: map[string][]string{
				tc.tool: {tc.response},
			}}
			helpers.InitDeps(caller)
			root := newPlatformCoverageRoot()
			var output bytes.Buffer
			root.SetOut(&output)
			args := append([]string{}, tc.args...)
			args = append(args, "--download-resources", "--output-dir", "./downloads", "--dry-run")
			root.SetArgs(args)
			if err := corecmd.ExecuteForTest(root); err != nil {
				t.Fatal(err)
			}
			if caller.counts[tc.tool] != 1 {
				t.Fatalf("lower calls = %#v", caller.counts)
			}
			var payload map[string]any
			if err := json.Unmarshal(output.Bytes(), &payload); err != nil {
				t.Fatalf("decode output: %v\n%s", err, output.String())
			}
			rows, ok := payload[tc.resultKey].([]any)
			if !ok || len(rows) != 1 {
				t.Fatalf("payload missing %s: %#v", tc.resultKey, payload)
			}
			row, _ := rows[0].(map[string]any)
			resources, _ := row["resourceRefs"].([]any)
			if len(resources) != 4 {
				t.Fatalf("visible resources = %#v", resources)
			}
			folder := resources[1].(map[string]any)
			browse := folder["browse"].(map[string]any)
			if folder["name"] != "docs" ||
				folder["resourceId"] != "folder1" ||
				folder["type"] != "dentryUuid" ||
				folder["resourceIdType"] != "dentryUuid" ||
				folder["resourceType"] != "folder" ||
				folder["download"] != nil ||
				browse["shortcut"] != "+messages-resource-folder" ||
				browse["arguments"].(map[string]any)["folder"] != "folder1" {
				t.Fatal(folder)
			}
			record := row["forwarded"].([]any)[0].(map[string]any)
			image := record["forwarded"].([]any)[0].(map[string]any)
			checkForwardedPhoto(t, row, "msg", "cid")
			checkForwardedPhoto(t, record, "record", "cid-record")
			checkForwardedPhoto(t, image, "image", "cid-image")
			if (tc.name == "at me" || tc.name == "search") && (image["sender"] != "Alice" || image["time"] != "t") {
				t.Errorf("missing forwarded sender/time aliases: %#v", image)
			}
			if tc.name == "at me" && (image["conversation"] != "cid-image" || image["threadRootMessage"] != nil) {
				t.Errorf("unexpected @me fields: %#v", image)
			}
			ledger, _ := payload["resourceDownloads"].(map[string]any)
			if ledger["dryRun"] != true ||
				ledger["discoveredCount"] != float64(4) ||
				ledger["requestedCount"] != float64(4) {
				t.Fatalf("resource plan = %#v", ledger)
			}
		})
	}
}

func checkForwardedPhoto(t *testing.T, row map[string]any, messageID, conversationID string) {
	t.Helper()
	if row["messageId"] != messageID || row["conversationId"] != conversationID {
		t.Fatalf("%s lost its original identity: %#v", messageID, row)
	}
	refs, _ := row["resourceRefs"].([]any)
	for _, raw := range refs {
		ref := raw.(map[string]any)
		if ref["resourceId"] != "@photo" {
			continue
		}
		args := ref["download"].(map[string]any)["arguments"].(map[string]any)
		if args["message-id"] != "msg" || args["open-conversation-id"] != "cid" || args["resource-id"] != "@photo" {
			t.Errorf("%s forwarded photo download arguments = %#v", row["messageId"], args)
		}
		return
	}
	t.Fatalf("%s missing forwarded photo: %#v", row["messageId"], refs)
}

func TestCrossPlatformCoverageMessageReadersKeepIncompleteForwardedAuth(t *testing.T) {
	for _, reader := range []struct {
		tool string
		args []string
	}{
		{"im/list_messages_by_ids", []string{"+messages-mget", "--msg-ids", "outer", "--no-threads"}},
		{"im/search_messages", []string{"+search-msg", "--query", "x", "--no-enrich"}},
		{"chat/search_at_me_message", []string{"+at-me"}},
		{"chat/list_conversation_message_v2", []string{"+chat-messages", "--conversation-id", "group"}},
	} {
		for _, tc := range []struct {
			identity, missing string
			want              map[string]any
		}{
			{`"messageId":"outer"`, "open-conversation-id", map[string]any{"type": "mediaId", "resource-id": "@photo", "message-id": "outer"}},
			{`"conversationId":"group"`, "message-id", map[string]any{"type": "mediaId", "resource-id": "@photo", "open-conversation-id": "group"}},
		} {
			child := `{"messageId":"image","conversationId":"src","mediaId":"@photo"}`
			for depth := 1; depth <= 3; depth++ {
				response := `{"result":{"hasMore":false,"messages":[{` + tc.identity + `,"forwardMessages":[` + child + `]}]}}`
				child = fmt.Sprintf(`{"messageId":"record%d","conversationId":"intermediate","forwardMessages":[%s]}`, depth, child)
				t.Run(fmt.Sprintf("%s/missing-%s/depth=%d", reader.args[0], tc.missing, depth), func(t *testing.T) {
					helpers.InitDeps(&smartCoverageCaller{responses: map[string][]string{reader.tool: {response}}})
					root := newPlatformCoverageRoot()
					var output bytes.Buffer
					root.SetOut(&output)
					args := append([]string{"chat"}, reader.args...)
					root.SetArgs(append(args, "--no-reactions"))
					err := corecmd.ExecuteForTest(root)
					if reader.args[0] == "+search-msg" && tc.missing == "message-id" {
						// Search rejects unidentified results before projection.
						if err == nil || err.Error() != "搜索项缺少消息身份" {
							t.Fatalf("expected missing search identity, got %v", err)
						}
						return
					}
					if err != nil {
						t.Fatal(err)
					}
					var payload map[string]any
					if err := json.Unmarshal(output.Bytes(), &payload); err != nil {
						t.Fatalf("decode output: %v\n%s", err, output.String())
					}
					rows, _ := payload["messages"].([]any)
					if reader.args[0] == "+messages-mget" && tc.missing == "message-id" {
						// A result without an ID cannot be matched to the requested message.
						if len(rows) != 0 || !reflect.DeepEqual(payload["notFoundMessageIds"], []any{"outer"}) {
							t.Fatalf("unmatched message leaked: %#v", payload)
						}
						return
					}
					if len(rows) != 1 {
						t.Fatalf("expected one message: %#v", payload)
					}
					row := rows[0].(map[string]any)
					for level := 0; level <= depth; level++ {
						if level > 0 {
							row = row["forwarded"].([]any)[0].(map[string]any)
						}
						ref := row["resourceRefs"].([]any)[0].(map[string]any)
						d := ref["download"].(map[string]any)
						if d["ready"] != false || !reflect.DeepEqual(d["missing"], []any{tc.missing}) || !reflect.DeepEqual(d["arguments"], tc.want) {
							t.Fatalf("level %d download = %#v", level, d)
						}
					}
				})
			}
		}
	}
}

func TestCrossPlatformCoverageMessageReadShortcutResourceOutputValidation(t *testing.T) {
	for _, args := range [][]string{
		{"chat", "+chat-messages", "--no-reactions", "--conversation-id", "cid"},
		{"chat", "+search-msg", "--no-reactions", "--query", "x", "--no-enrich"},
		{"chat", "+at-me"},
		{"chat", "+thread-replies", "--no-reactions", "--group", "cid", "--thread-id", "thread"},
	} {
		helpers.InitDeps(&smartCoverageCaller{})
		root := newPlatformCoverageRoot()
		root.SetArgs(append(args, "--download-resources", "--output-dir", "../outside", "--yes"))
		if err := corecmd.ExecuteForTest(root); err == nil {
			t.Fatalf("unsafe output accepted: %v", args)
		}
	}
}

func TestCrossPlatformCoverageChatMessagesDefaultsToRecentHistory(t *testing.T) {
	caller := &platformCoverageCaller{}
	helpers.InitDeps(caller)
	root := newPlatformCoverageRoot()
	before := time.Now().Add(-2 * time.Second)
	root.SetArgs([]string{"chat", "+chat-messages", "--no-reactions", "--conversation-id", "cid", "--limit", "5"})
	if err := corecmd.ExecuteForTest(root); err != nil {
		t.Fatal(err)
	}
	after := time.Now().Add(2 * time.Second)
	if len(caller.calls) != 1 {
		t.Fatalf("calls = %#v", caller.calls)
	}
	call := caller.calls[0]
	if call.args["forward"] != false {
		t.Fatalf("default forward = %#v, want false", call.args["forward"])
	}
	boundary, err := time.ParseInLocation(
		"2006-01-02 15:04:05",
		call.args["time"].(string),
		dingTalkMessageLocation,
	)
	if err != nil {
		t.Fatal(err)
	}
	if boundary.Before(before) || boundary.After(after) {
		t.Fatalf("default time = %s, want current boundary", boundary)
	}
}

func TestCrossPlatformCoverageFormatDingTalkMessageBoundaryDoesNotDependOnProcessTimezone(t *testing.T) {
	now := time.Date(2026, time.July, 29, 1, 2, 3, 0, time.UTC)
	if got := formatDingTalkMessageBoundary(now); got != "2026-07-29 09:02:03" {
		t.Fatalf("UTC process boundary = %q, want DingTalk UTC+8 wall time", got)
	}
}

func TestCrossPlatformCoverageChatMessagesPreservesExplicitTime(t *testing.T) {
	caller := &platformCoverageCaller{}
	helpers.InitDeps(caller)
	root := newPlatformCoverageRoot()
	root.SetArgs([]string{
		"chat", "+chat-messages", "--no-reactions",
		"--conversation-id", "cid",
		"--time", "2026-07-01 12:34:56",
		"--yes",
	})
	if err := corecmd.ExecuteForTest(root); err != nil {
		t.Fatal(err)
	}
	if len(caller.calls) != 1 ||
		caller.calls[0].args["time"] != "2026-07-01 12:34:56" {
		t.Fatalf("explicit time call = %#v", caller.calls)
	}
}

func TestCrossPlatformCoverageSearchMsgFlattensRealGroupedResponse(t *testing.T) {
	original := map[string]any{"openMessageId": "m1"}
	items := searchMsgItems(map[string]any{
		"result": map[string]any{
			"conversationMessagesList": []any{
				"invalid-group",
				map[string]any{"messages": "invalid"},
				map[string]any{
					"openConversationId": "cid",
					"title":              "会话",
					"singleChat":         true,
					"messages": []any{
						"invalid-message",
						original,
						map[string]any{
							"openMessageId":      "m2",
							"openConversationId": "own-cid",
							"conversationTitle":  "own-title",
							"singleChat":         false,
						},
					},
				},
			},
		},
	})
	if len(items) != 2 {
		t.Fatalf("grouped items = %#v", items)
	}
	if items[0]["openConversationId"] != "cid" || items[0]["conversationTitle"] != "会话" ||
		items[0]["singleChat"] != true {
		t.Fatalf("injected group context = %#v", items[0])
	}
	if items[1]["openConversationId"] != "own-cid" || items[1]["conversationTitle"] != "own-title" ||
		items[1]["singleChat"] != false {
		t.Fatalf("message context was overwritten: %#v", items[1])
	}
	if _, mutated := original["openConversationId"]; mutated {
		t.Fatalf("source message mutated: %#v", original)
	}
	if searchMsgItems(map[string]any{"result": "invalid"}) != nil {
		t.Fatal("non-map child was accepted")
	}
}

func TestCrossPlatformCoverageFolderAtMeDenied(t *testing.T) {
	t.Chdir(t.TempDir())
	const browse = "im/list_message_resource_folder"
	caller := &smartCoverageCaller{responses: map[string][]string{
		"chat/search_at_me_message": {`{"result":{"hasMore":false,"conversationMessagesList":[{"openConversationId":"cid","messages":[{"openMessageId":"msg","content":"fileId: root","resources":[{"resourceId":"root","resourceIdType":"dentryUuid","resourceType":"folder"}]}]}]}}`},
		browse:                      {`{"success":false,"errorCode":"FEATURE_DISABLED","message":"folder browse disabled"}`},
	}}
	helpers.InitDeps(caller)
	root := newPlatformCoverageRoot()
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetArgs([]string{"chat", "+at-me", "--download-resources"})
	err := corecmd.ExecuteForTest(root)
	var payload map[string]any
	if err == nil || !bytes.Contains(out.Bytes(), []byte("FEATURE_DISABLED")) || json.Unmarshal(out.Bytes(), &payload) != nil || payload["partial"] != true || payload["complete"] != false ||
		payload["messagesComplete"] != true || payload["stopReason"] != "resource_download_failed" || payload["failedCount"] != float64(1) ||
		caller.counts[browse] != 1 || caller.counts["drive/download_file"] != 0 {
		t.Fatalf("error=%v output=%s calls=%v", err, out.String(), caller.counts)
	}
	if len(payload["messages"].([]any)) != 1 || payload["failures"].([]any)[0].(map[string]any)["resourceStage"] != "folder-list" {
		t.Fatal(payload)
	}
}
