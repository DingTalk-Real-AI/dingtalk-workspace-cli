// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package chatmsg

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestCrossPlatformCoverageSender(t *testing.T) {
	// The display name lives under the bare "sender" key.
	if got := Sender(map[string]any{"sender": "念晨", "senderOpenDingTalkId": "D1"}); got != "念晨" {
		t.Fatalf("sender = %v, want 念晨", got)
	}
	// Falls back to the open id when no display name is present.
	if got := Sender(map[string]any{"senderOpenDingTalkId": "DXYZ"}); got != "DXYZ" {
		t.Fatalf("sender fallback = %v, want DXYZ", got)
	}
	// forwardMessages entries carry the literal string "null" — treat as absent.
	if got := Sender(map[string]any{"sender": "null"}); got != nil {
		t.Fatalf("sender \"null\" = %v, want nil", got)
	}
	if got := Sender(map[string]any{"sender": "null", "senderName": "念晨"}); got != "念晨" {
		t.Fatalf("sender \"null\" fallthrough = %v, want 念晨", got)
	}
	// A nested {name:…} sender object yields its display name, not the raw map.
	if got := Sender(map[string]any{"sender": map[string]any{"name": "Alice"}}); got != "Alice" {
		t.Fatalf("nested sender = %v, want Alice", got)
	}
	// A nested sender object with no usable name must not block the fallback.
	if got := Sender(map[string]any{"sender": map[string]any{"foo": "bar"}, "senderName": "Bob"}); got != "Bob" {
		t.Fatalf("nested-no-name fallthrough = %v, want Bob", got)
	}
	// A scalar numeric id is returned as-is.
	if got := Sender(map[string]any{"senderId": float64(42)}); got != float64(42) {
		t.Fatalf("numeric sender id = %v", got)
	}
}

func TestCrossPlatformCoverageProjectMessageParticipants(t *testing.T) {
	mentions := []any{"D-mention-1", "D-mention-2"}
	people := []map[string]any{
		{"openDingTalkId": "D-reactor-1", "name": "同名用户"},
		{"openDingTalkId": "D-reactor-2"},
	}
	source := map[string]any{
		"content":           "@同名用户 @同名用户 @所有人",
		"atOpenDingTalkIds": mentions,
		"atAll":             true,
		"emotionReplyList": []any{map[string]any{
			"emoji": "赞", "replyUsers": []string{"同名用户"}, "replyUserDetails": people, "replyUsersScope": "sample",
		}},
		"quotedMessage":   map[string]any{"atOpenDingTalkIds": []string{"D-quoted"}},
		"forwardMessages": []any{map[string]any{"atAll": true}},
	}
	got := ProjectMessageV1(source, true)
	if !reflect.DeepEqual(got["atOpenDingTalkIds"], mentions) || got["atAll"] != true || got["text"] != source["content"] {
		t.Fatalf("unexpected mention projection: %#v", got)
	}
	reactions := got["reactions"].(map[string]any)
	wantDetails := []map[string]any{{
		"emoji": "赞", "replyUsers": []any{"同名用户"}, "replyUserDetails": people, "replyUsersScope": "sample",
	}}
	if !reflect.DeepEqual(reactions["details"], wantDetails) ||
		!reflect.DeepEqual(reactions["counts"], []map[string]any{{"emoji": "赞", "count": 2}}) {
		t.Fatalf("unexpected reactions: %#v", reactions)
	}
	quoted := got["quotedMessage"].(map[string]any)
	if !reflect.DeepEqual(quoted["atOpenDingTalkIds"], []string{"D-quoted"}) || quoted["atAll"] != nil {
		t.Fatalf("quoted mentions = %#v", quoted)
	}
	forwarded := got["forwarded"].([]map[string]any)[0]
	if forwarded["atAll"] != true || forwarded["atOpenDingTalkIds"] != nil {
		t.Fatalf("forwarded mentions = %#v", forwarded)
	}
	if got := ProjectMessageV1(source, false); got["reactions"] != nil || got["atAll"] != true {
		t.Fatalf("reaction opt-out removed mentions or retained reactions: %#v", got)
	}
}

func TestCrossPlatformCoverageProjectMessageV1PublishesSharedIdentityAndContext(t *testing.T) {
	row := ProjectMessageV1(map[string]any{
		"openMessageId":      "msg-1",
		"openConversationId": "cid-1",
		"openConvThreadId":   "thread-1",
		"sender": map[string]any{
			"name":           "张三",
			"openDingTalkId": "D1",
			"senderType":     "user",
		},
		"msgType":           "text",
		"messageAiSendFlag": "DWS",
		"content":           "你好",
		"createTime":        "2026-08-03 10:00:00",
	}, true)
	for key, want := range map[string]any{
		"messageId":         "msg-1",
		"conversationId":    "cid-1",
		"threadId":          "thread-1",
		"sender":            "张三",
		"senderId":          "D1",
		"senderType":        "user",
		"messageType":       "text",
		"messageAiSendFlag": "DWS",
		"text":              "你好",
	} {
		if row[key] != want {
			t.Errorf("%s = %#v, want %#v; row=%#v", key, row[key], want, row)
		}
	}
}

func TestCrossPlatformCoverageCleanText(t *testing.T) {
	// Out-of-office auto-reply: readable body lives in items[].data.text; the
	// decorative preview/config JSON lines and "empty" placeholder are dropped.
	autoReply := "* 仅你和对方可见\n" +
		`[{"text":{"minSupportVersion":"1.1","translateMap":{},"version":"1.2","items":[{"fallbackKey":"","data":{"text":"你好，我在出差中，消息回复可能不及时。"},"style":{"size":15,"bold":0},"type":"text"}]},"type":"markdown"}]` + "\n" +
		`{"previewUrl":"dingtalk://x","title":{"text":"自动回复","type":"text"}}` + "\n" +
		"empty\n" +
		`{"autoLayout":false,"enableForward":false}`
	if got, want := CleanText(autoReply), "* 仅你和对方可见\n你好，我在出差中，消息回复可能不及时。"; got != want {
		t.Fatalf("auto-reply cleaned = %q, want %q", got, want)
	}

	// P1 regression: ordinary text whose middle line is a JSON fragment (no
	// rich-content block anywhere) must be returned VERBATIM, not rewritten.
	mixed := "payload:\n{\"approved\":false}\nplease check"
	if got := CleanText(mixed); got != mixed {
		t.Fatalf("mixed text was rewritten: got %q, want %q", got, mixed)
	}

	// An ordinary JSON line must also survive when a different line contains a
	// recognised rich-content block. Card mode is not permission to discard
	// unrelated user-authored JSON.
	richAndPlain := `[{"items":[{"data":{"text":"卡片正文"}}]}]` + "\n" +
		`{"approved":false}`
	if got, want := CleanText(richAndPlain), "卡片正文\n{\"approved\":false}"; got != want {
		t.Fatalf("mixed rich/plain JSON was rewritten: got %q, want %q", got, want)
	}

	// Malformed items (non-map item, item whose "data" isn't a map) are skipped;
	// only the well-formed item's text is extracted.
	blob := `[{"items":["notmap",{"data":"notmap"},{"data":{"text":"有效正文"}}]}]`
	if got := CleanText(blob); got != "有效正文" {
		t.Fatalf("CleanText rich edge = %q, want 有效正文", got)
	}

	tests := map[string]string{
		"上周五 7.1 KW": "上周五 7.1 KW",
		"上周客户统计的[图片消息](mediaId=@lQ)":                              "上周客户统计的[图片消息](mediaId=@lQ)",
		"[文件] 简历.pdf fileId: qnY 注意：如需下载使用dws drive download命令下载": "[文件] 简历.pdf fileId: qnY 注意：如需下载使用dws drive download命令下载",
		"[讨论] 排期\n明天开会":                                           "[讨论] 排期\n明天开会",
		// a lone JSON object that isn't a rich-content block is left untouched
		`{"autoLayout":false,"enableForward":false}`: `{"autoLayout":false,"enableForward":false}`,
	}
	for in, want := range tests {
		if got := CleanText(in); got != want {
			t.Errorf("CleanText(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestCrossPlatformCoverageIsEncryptedAndMarker(t *testing.T) {
	cipher := "SwzNkAraDE6lUHUNlVT3mjFdbxL6dWvmt77XtjACdpJx9VFibzTbW9KtDbkzGOYP\n" +
		"7oDptklFO+YzDltH+myErV6rkc8URHYykpeSDsMP6kznFa9E320NsIntfY771dx+\n" +
		"||2||1||196"
	if !IsEncrypted(cipher) {
		t.Fatalf("ciphertext not detected: %q", cipher)
	}
	if got := CleanText(cipher); !strings.Contains(got, "加密消息") || strings.Contains(got, "||2||1||") {
		t.Fatalf("encrypted cleaned = %q, want marker not ciphertext", got)
	}
	for _, s := range []string{
		"上周五 7.1 KW",
		"价格 100||2||1||3",
		"[图片消息](mediaId=@lQLPJwDw3VmNDcfMos0DhLB3OHPQeTBlzgov2Oi1ly4A)",
		"大哥，我看了一下我觉得有几个点可以关注一下",
		strings.Repeat("好", 20) + "||2||1||1", // long CJK body + trailer, not base64
	} {
		if IsEncrypted(s) {
			t.Errorf("false positive: %q flagged as encrypted", s)
		}
	}
}

func TestCrossPlatformCoverageText(t *testing.T) {
	if got := Text(map[string]any{"content": "你好"}); got != "你好" {
		t.Errorf("Text string = %v", got)
	}
	if got := Text(map[string]any{"content": map[string]any{"text": "嵌套"}}); got != "嵌套" {
		t.Errorf("Text nested = %v", got)
	}
	if got := Text(map[string]any{"plainText": "纯文本"}); got != "纯文本" {
		t.Errorf("Text plainText = %v", got)
	}
	if got := Text(map[string]any{"foo": 1}); got != nil {
		t.Errorf("Text none = %v, want nil", got)
	}
}

func TestCrossPlatformCoverageCreateTime(t *testing.T) {
	if got := CreateTime(map[string]any{"sendTime": "2026-07-19 13:37:03"}); got != "2026-07-19 13:37:03" {
		t.Errorf("CreateTime = %v", got)
	}
	if got := CreateTime(map[string]any{}); got != nil {
		t.Errorf("CreateTime empty = %v, want nil", got)
	}
}

func TestCrossPlatformCoverageStableMessageIdentity(t *testing.T) {
	message := map[string]any{
		"openMessageId":      "msg-1",
		"openConversationId": "cid-1",
		"openConvThreadId":   "thread-1",
		"msgType":            "text",
	}
	if got := MessageID(message); got != "msg-1" {
		t.Errorf("MessageID = %v", got)
	}
	if got := ConversationID(message); got != "cid-1" {
		t.Errorf("ConversationID = %v", got)
	}
	if got := ThreadID(message); got != "thread-1" {
		t.Errorf("ThreadID = %v", got)
	}
	if got := MessageType(message); got != "text" {
		t.Errorf("MessageType = %v", got)
	}
}

func TestCrossPlatformCoverageMessageLedgerNilAndCursorOnlyBoundaries(t *testing.T) {
	contract := CurrentMessageResultContract()
	if contract.Version != MessageListContractVersion || len(contract.MessageFields) == 0 || len(contract.EnvelopeFields) == 0 {
		t.Fatalf("message result contract = %#v", contract)
	}
	contract.MessageFields[0] = "mutated"
	contract.EnvelopeFields[0] = "mutated"
	second := CurrentMessageResultContract()
	if second.MessageFields[0] == "mutated" || second.EnvelopeFields[0] == "mutated" {
		t.Fatal("message result contract leaked mutable storage")
	}
	foundAISendFlag := false
	for _, field := range second.MessageFields {
		if field == "messageAiSendFlag" {
			foundAISendFlag = true
			break
		}
	}
	if !foundAISendFlag {
		t.Fatalf("message result contract omits messageAiSendFlag: %#v", second.MessageFields)
	}
	payload := NewMessageListPayload(nil)
	if payload["count"] != 0 || payload["messages"] == nil {
		t.Fatalf("nil message ledger = %#v", payload)
	}
	if StableMessageID(map[string]any{}) != "" {
		t.Fatal("missing message identity was fabricated")
	}
	ApplyMessagePagination(payload, map[string]any{"result": map[string]any{"nextCursor": "next"}}, nil, "older")
	if payload["paginationKnown"] != false || payload["failedCount"] != 1 {
		t.Fatalf("cursor-only pagination = %#v", payload)
	}
}

func TestCrossPlatformCoverageMessagePaginationCursorTypeEdges(t *testing.T) {
	for _, tc := range []struct {
		name  string
		value any
		ok    bool
	}{
		{name: "int", value: int(1), ok: true},
		{name: "int32", value: int32(2), ok: true},
		{name: "float32", value: float32(3), ok: true},
		{name: "float64", value: float64(4), ok: true},
		{name: "string", value: "5", ok: true},
		{name: "fractional float32", value: float32(1.5)},
		{name: "negative float64", value: float64(-1)},
		{name: "invalid string", value: "not-a-cursor"},
		{name: "unsupported", value: true},
		{name: "zero", value: int64(0)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			key, boundary, err := messagePaginationCursorBoundary(tc.value)
			if tc.ok {
				if err != nil || key == "" || boundary == "" {
					t.Fatalf("cursor = (%q, %q, %v)", key, boundary, err)
				}
				return
			}
			if err == nil {
				t.Fatalf("invalid cursor unexpectedly succeeded: (%q, %q)", key, boundary)
			}
		})
	}

	payload := NewMessageListPayload(nil)
	ApplyMessagePagination(payload, map[string]any{
		"result": map[string]any{"hasMore": true, "nextCursor": int64(1)},
	}, nil, "older")
	if payload["failedCount"] != 0 || payload["complete"] != false || payload["nextPage"] == nil {
		t.Fatalf("empty continuing page = %#v", payload)
	}
}

func TestCrossPlatformCoverageQuotedMessageIsBoundedAndSemantic(t *testing.T) {
	got := QuotedMessage(map[string]any{
		"quotedMessage": map[string]any{
			"openMessageId":      "quoted-1",
			"openConversationId": "cid-1",
			"openConvThreadId":   "thread-1",
			"sender":             "Alice",
			"content":            "原消息",
			"createTime":         "2026-07-28 10:00:00",
			"messageAiSendFlag":  "DWS",
			"quotedMessage":      map[string]any{"openMessageId": "nested-must-not-expand"},
		},
	})
	if got["messageId"] != "quoted-1" || got["sender"] != "Alice" || got["text"] != "原消息" {
		t.Fatalf("quoted message = %#v", got)
	}
	if got["threadId"] != "thread-1" {
		t.Fatalf("quoted thread identity = %#v", got)
	}
	if got["messageAiSendFlag"] != "DWS" {
		t.Fatalf("quoted AI send flag = %#v", got)
	}
	if _, recursive := got["quotedMessage"]; recursive {
		t.Fatalf("quoted message expanded recursively: %#v", got)
	}
}

func TestCrossPlatformCoverageResourcesRespectNestedMessageOwnership(t *testing.T) {
	message := map[string]any{
		"openMessageId":      "parent",
		"openConversationId": "cid-parent",
		"content":            map[string]any{"mediaId": "media-parent"},
		"quotedMessage": map[string]any{
			"openMessageId": "quoted",
			"content":       map[string]any{"mediaId": "media-quoted"},
		},
		"forwardMessages": []any{
			map[string]any{
				"openMessageId":      "forwarded",
				"openConversationId": "cid-forwarded",
				"content":            map[string]any{"mediaId": "media-forwarded"},
			},
		},
	}
	owned := Resources(message)
	if len(owned) != 1 || owned[0]["resourceId"] != "media-parent" {
		t.Fatalf("parent resources crossed message boundary: %#v", owned)
	}

	deep := ResourcesDeep(message)
	if len(deep) != 3 {
		t.Fatalf("deep resources = %#v", deep)
	}
	argumentsByResource := map[string]map[string]any{}
	for _, resource := range deep {
		download := resource["download"].(map[string]any)
		argumentsByResource[resource["resourceId"].(string)] = download["arguments"].(map[string]any)
	}
	for resourceID, want := range map[string][2]string{
		"media-parent":    {"parent", "cid-parent"},
		"media-quoted":    {"quoted", "cid-parent"},
		"media-forwarded": {"parent", "cid-parent"},
	} {
		arguments := argumentsByResource[resourceID]
		if arguments["message-id"] != want[0] ||
			arguments["open-conversation-id"] != want[1] {
			t.Errorf("%s arguments = %#v, want message=%q conversation=%q",
				resourceID, arguments, want[0], want[1])
		}
	}
}

func TestCrossPlatformCoverageForwardedResourcesUseOutermostDownloadAuth(t *testing.T) {
	message := map[string]any{
		"openMessageId":      "outer",
		"openConversationId": "cid-outer",
		"msgType":            "chatRecord",
		"forwardMessages": []any{
			map[string]any{
				"openMessageId":      "inner-record",
				"openConversationId": "cid-inner",
				"forwardMessages": []any{
					map[string]any{
						"openMessageId":      "inner-image",
						"openConversationId": "cid-source",
						"content":            map[string]any{"mediaId": "media-nested"},
					},
				},
			},
		},
	}
	deep := ResourcesDeep(message)
	if len(deep) != 1 || deep[0]["resourceId"] != "media-nested" {
		t.Fatalf("deep resources = %#v", deep)
	}
	arguments := deep[0]["download"].(map[string]any)["arguments"].(map[string]any)
	if arguments["message-id"] != "outer" || arguments["open-conversation-id"] != "cid-outer" {
		t.Fatalf("nested forwarded arguments = %#v", arguments)
	}

	row := ProjectMessageV1(message, false)
	forwarded := row["forwarded"].([]map[string]any)
	innerRecord := forwarded[0]
	innerForwarded := innerRecord["forwarded"].([]map[string]any)
	innerResources := innerForwarded[0]["resourceRefs"].([]map[string]any)
	innerArgs := innerResources[0]["download"].(map[string]any)["arguments"].(map[string]any)
	if innerArgs["message-id"] != "outer" || innerArgs["open-conversation-id"] != "cid-outer" {
		t.Fatalf("projected nested forwarded arguments = %#v", innerArgs)
	}

	membership := ResourcesForDownload(message)
	if len(membership) != 1 || membership[0]["resourceId"] != "media-nested" {
		t.Fatalf("download membership = %#v", membership)
	}

	duplicate := map[string]any{
		"openMessageId":      "outer",
		"openConversationId": "cid-outer",
		"forwardMessages": []any{
			map[string]any{"openMessageId": "inner-a", "content": map[string]any{"mediaId": "media-shared"}},
			map[string]any{"openMessageId": "inner-b", "content": map[string]any{"mediaId": "media-shared"}},
		},
	}
	deduped := ResourcesForDownload(duplicate)
	if len(deduped) != 1 || deduped[0]["resourceId"] != "media-shared" || deduped[0]["type"] != "mediaId" {
		t.Fatalf("duplicate forwarded membership = %#v", deduped)
	}
	mixed := map[string]any{
		"openMessageId":      "outer",
		"openConversationId": "cid-outer",
		"content":            map[string]any{"fileId": "shared-id"},
		"forwardMessages": []any{
			map[string]any{"openMessageId": "inner", "content": map[string]any{"mediaId": "shared-id"}},
		},
	}
	kept := ResourcesForDownload(mixed)
	if len(kept) != 2 {
		t.Fatalf("cross-type membership = %#v", kept)
	}
}

func TestCrossPlatformCoverageForwardedDownloadAuthDoesNotFillMissingMetadata(t *testing.T) {
	source := map[string]any{
		"openMessageId": "outer", "openConversationId": "cid-outer", "msgType": "chatRecord",
		"forwardMessages": []any{map[string]any{
			"msgType": "picture", "mediaId": "@photo",
			"quotedMessage": map[string]any{
				"openMessageId": "quote", "openConversationId": "cid-quote", "msgType": "picture", "mediaId": "@quoted",
			},
		}},
	}
	row := ProjectMessageV1WithOverrides(source, false, func(raw, row map[string]any) {
		row["msgType"] = raw["msgType"]
	})
	child := row["forwarded"].([]map[string]any)[0]
	quote := child["quotedMessage"].(map[string]any)
	if row["msgType"] != "chatRecord" || child["msgType"] != "picture" || quote["msgType"] != nil {
		t.Fatalf("reader overrides crossed the quote boundary: %#v", row)
	}
	if child["messageId"] != nil || child["conversationId"] != nil {
		t.Fatalf("download identity leaked into child metadata: %#v", child)
	}
	refs := child["resourceRefs"].([]map[string]any)
	download := refs[0]["download"].(map[string]any)
	args := download["arguments"].(map[string]any)
	if refs[0]["resourceId"] != "@photo" || download["ready"] != true || len(download["missing"].([]string)) != 0 ||
		args["message-id"] != "outer" || args["open-conversation-id"] != "cid-outer" {
		t.Fatalf("incomplete forwarded download: %#v", refs)
	}
	if members := ResourcesForDownload(source); len(members) != 1 || members[0]["resourceId"] != "@photo" {
		t.Fatalf("nested quote included in download membership: %#v", members)
	}
}

func TestCrossPlatformCoverageForwardedIncompleteRootAuth(t *testing.T) {
	for _, tc := range []struct {
		name, messageID, conversationID string
		missing                         []string
	}{
		{"no conversation", "outer", "", []string{"open-conversation-id"}},
		{"no message", "", "group", []string{"message-id"}},
		{"neither", "", "", []string{"message-id", "open-conversation-id"}},
	} {
		for depth := 1; depth <= 3; depth++ {
			t.Run(fmt.Sprintf("%s/depth=%d", tc.name, depth), func(t *testing.T) {
				child := map[string]any{"messageId": "image", "conversationId": "src", "mediaId": "@photo"}
				for level := 1; level < depth; level++ {
					child = map[string]any{
						"messageId": fmt.Sprint(level), "conversationId": "intermediate",
						"forwardMessages": []any{child},
					}
				}
				outer := map[string]any{"forwardMessages": []any{child}}
				want := map[string]any{"type": "mediaId", "resource-id": "@photo"}
				if tc.messageID != "" {
					outer["messageId"], want["message-id"] = tc.messageID, tc.messageID
				}
				if tc.conversationID != "" {
					outer["conversationId"], want["open-conversation-id"] = tc.conversationID, tc.conversationID
				}
				check := func(refs []map[string]any) {
					t.Helper()
					if len(refs) != 1 {
						t.Fatalf("unexpected resources: %#v", refs)
					}
					d := refs[0]["download"].(map[string]any)
					if d["ready"] != false || !reflect.DeepEqual(d["missing"], tc.missing) || !reflect.DeepEqual(d["arguments"], want) {
						t.Fatalf("download = %#v, want %#v missing %v", d, want, tc.missing)
					}
				}
				check(ResourcesDeep(outer))
				check(ResourcesDeepAuthorized(child, tc.messageID, tc.conversationID))
				row := ProjectMessageV1(outer, false)
				source := outer
				for level := 0; level <= depth; level++ {
					if level > 0 {
						row = row["forwarded"].([]map[string]any)[0]
						source = source["forwardMessages"].([]any)[0].(map[string]any)
					}
					if row["messageId"] != source["messageId"] || row["conversationId"] != source["conversationId"] {
						t.Fatalf("level %d lost original identity: %#v", level, row)
					}
					check(row["resourceRefs"].([]map[string]any))
				}
			})
		}
	}
}

func TestCrossPlatformCoverageIncompleteForwardAuthLeavesQuotesAndFilesAlone(t *testing.T) {
	quote := func(id string) map[string]any {
		return map[string]any{"messageId": id, "conversationId": "cid-" + id, "mediaId": "@" + id}
	}
	file := map[string]any{"fileId": "drive-file"}
	outerQuote, innerQuote := quote("outer-quote"), quote("inner-quote")
	outer := map[string]any{
		"messageId": "outer", "quotedMessage": outerQuote,
		"forwardMessages": []any{map[string]any{
			"messageId": "child", "conversationId": "src", "quotedMessage": innerQuote, "content": file,
		}},
	}
	row := ProjectMessageV1(outer, false)
	child := row["forwarded"].([]map[string]any)[0]
	for _, tc := range []struct {
		row, quote map[string]any
	}{
		{row, outerQuote}, {child, innerQuote},
	} {
		quoted := tc.row["quotedMessage"].(map[string]any)
		if !reflect.DeepEqual(quoted["resourceRefs"], Resources(tc.quote)) {
			t.Fatalf("quote inherited incomplete root identity: %#v", quoted)
		}
	}
	want := append(Resources(outerQuote), Resources(file)...)
	want = append(want, Resources(innerQuote)...)
	if !reflect.DeepEqual(row["resourceRefs"], want) || !reflect.DeepEqual(child["resourceRefs"], want[1:]) {
		t.Fatalf("aggregate changed quote or file identity: %#v", row)
	}
}

func TestCrossPlatformCoverageResourceBoundaryHelpers(t *testing.T) {
	encoded := map[string]any{
		"openMessageId":      "parent",
		"openConversationId": "cid",
		"content":            `{"quotedMessage":{"openMessageId":"encoded-child","mediaId":"nested"}}`,
	}
	if got := Resources(encoded); got != nil {
		t.Fatalf("encoded nested resource bound to parent: %#v", got)
	}
	if got := ResourcesDeep(encoded); len(got) != 1 {
		t.Fatalf("encoded nested resources = %#v", got)
	} else {
		arguments := got[0]["download"].(map[string]any)["arguments"].(map[string]any)
		if arguments["message-id"] != "encoded-child" ||
			arguments["open-conversation-id"] != "cid" {
			t.Fatalf("encoded child arguments = %#v", arguments)
		}
	}
	if got := resourcesDeep(map[string]any{"mediaId": "x"}, "", maxResourceMessageDepth+1, downloadAuth{}); got != nil {
		t.Fatalf("over-depth resources = %#v", got)
	}
	if got := resourcesDeep(
		map[string]any{"mediaId": "x"},
		"",
		maxResourceMessageDepth,
		downloadAuth{},
	); len(got) != 1 {
		t.Fatalf("max-depth owned resources = %#v", got)
	}
	if got := nestedMessageMaps([]map[string]any{{"id": "a"}}); len(got) != 1 {
		t.Fatalf("map slice = %#v", got)
	}
	if got := nestedMessageMaps(`[{"id":"a"}]`); len(got) != 1 {
		t.Fatalf("encoded message list = %#v", got)
	}
	if got := nestedMessageMaps([]any{"bad", map[string]any{"id": "a"}}); len(got) != 1 {
		t.Fatalf("mixed message list = %#v", got)
	}
	if got := nestedMessageMaps("{"); got != nil {
		t.Fatalf("invalid encoded messages = %#v", got)
	}
	if got := nestedMessageChildren([]map[string]any{
		{"content": "plain"},
		{"content": `{"forwardedMessages":[{"openMessageId":"m"}]}`},
	}); len(got) != 1 {
		t.Fatalf("nested message children = %#v", got)
	}
	if got := nestedMessageChildren([]any{
		"plain",
		map[string]any{"quoted": map[string]any{"openMessageId": "m"}},
	}); len(got) != 1 {
		t.Fatalf("mixed nested message children = %#v", got)
	}
	if got := nestedMessageChildren("{"); len(got) != 0 {
		t.Fatalf("invalid nested children = %#v", got)
	}
	if isNestedMessageBoundaryKey("content") {
		t.Fatal("ordinary content treated as a message boundary")
	}
}

func TestCrossPlatformCoverageUpdateTimeOmitsUneditedEcho(t *testing.T) {
	if got := UpdateTime(map[string]any{
		"createTime": "2026-07-19 13:37:03",
		"updateTime": "2026-07-19 13:37:03",
	}); got != nil {
		t.Errorf("UpdateTime echoed create time = %v, want nil", got)
	}
	if got := UpdateTime(map[string]any{
		"createTime": "2026-07-19 13:37:03",
		"updateTime": "2026-07-19 14:00:00",
	}); got != "2026-07-19 14:00:00" {
		t.Errorf("UpdateTime edited = %v", got)
	}
}

func TestCrossPlatformCoverageReactionsNormalizesEmotionReplyList(t *testing.T) {
	got := Reactions(map[string]any{
		"emotionReplyList": []any{
			map[string]any{
				"emoji":        "赞",
				"replyUsers":   []any{"user-a", "user-b"},
				"emotionId":    "corp_text_1",
				"backgroundId": "im_bg_1",
			},
			map[string]any{
				"emotionName":  "收到",
				"replyCount":   float64(3),
				"backgroundId": "  ",
			},
		},
	})
	counts, ok := got["counts"].([]map[string]any)
	if !ok || len(counts) != 2 {
		t.Fatalf("reaction counts = %#v", got["counts"])
	}
	if counts[0]["emoji"] != "赞" || counts[0]["count"] != 2 {
		t.Errorf("first reaction count = %#v", counts[0])
	}
	if counts[1]["emoji"] != "收到" || counts[1]["count"] != float64(3) {
		t.Errorf("second reaction count = %#v", counts[1])
	}
	details, ok := got["details"].([]map[string]any)
	if !ok || len(details) != 2 {
		t.Fatalf("reaction details = %#v", got["details"])
	}
	users, ok := details[0]["replyUsers"].([]any)
	if !ok || len(users) != 2 {
		t.Errorf("reaction users = %#v", details[0]["replyUsers"])
	}
	if details[0]["emotionId"] != "corp_text_1" || details[0]["backgroundId"] != "im_bg_1" {
		t.Errorf("text emotion IDs = %#v", details[0])
	}
	for _, key := range []string{"emotionId", "backgroundId"} {
		if _, exists := details[1][key]; exists {
			t.Errorf("reaction without %s has %#v", key, details[1])
		}
		if _, exists := counts[0][key]; exists {
			t.Errorf("reaction count contains %s: %#v", key, counts[0])
		}
	}
	if got := Reactions(map[string]any{}); got != nil {
		t.Errorf("empty reactions = %#v, want nil", got)
	}
}

func TestCrossPlatformCoverageApplyPaginationReadsNestedEnvelope(t *testing.T) {
	ApplyTruncation(nil)
	payload := map[string]any{"count": 98}
	ApplyPagination(payload, map[string]any{
		"result": map[string]any{
			"hasMore":    true,
			"nextCursor": "cursor-redacted-in-audits",
		},
	})
	if payload["hasMore"] != true || payload["complete"] != false {
		t.Errorf("pagination completeness = %#v", payload)
	}
	if payload["nextCursor"] != "cursor-redacted-in-audits" {
		t.Errorf("nextCursor = %#v", payload["nextCursor"])
	}

	payload = map[string]any{}
	ApplyPagination(payload, map[string]any{
		"data": map[string]any{"has_more": false},
	})
	if payload["hasMore"] != false || payload["complete"] != true {
		t.Errorf("completed pagination = %#v", payload)
	}
}

func TestCrossPlatformCoverageApplyMessagePaginationUsesAuthoritativeMillisecondCursor(t *testing.T) {
	const cursorMillis int64 = 1785919699136
	payload := map[string]any{}
	ApplyMessagePagination(payload, map[string]any{
		"result": map[string]any{
			"hasMore":    true,
			"nextCursor": cursorMillis,
		},
	}, []map[string]any{
		{"createTime": "2026-07-28 10:00:00"},
		{"createTime": "2026-07-28 09:00:00"},
	}, "older")
	if _, leaked := payload["nextCursor"]; leaked {
		t.Fatalf("message pagination exposed cursor outside nextPage: %#v", payload)
	}
	wantBoundary := time.UnixMilli(cursorMillis).UTC().Format(time.RFC3339Nano)
	next, ok := payload["nextPage"].(map[string]any)
	if !ok || next["time"] != wantBoundary || next["nextCursor"] != cursorMillis || next["direction"] != "older" {
		t.Fatalf("message nextPage = %#v", payload["nextPage"])
	}
}

func TestCrossPlatformCoverageApplyMessagePaginationStopsWhenComplete(t *testing.T) {
	payload := map[string]any{}
	ApplyMessagePagination(payload, map[string]any{
		"result": map[string]any{"hasMore": false},
	}, nil, "older")
	if payload["paginationKnown"] != true || payload["hasMore"] != false || payload["complete"] != true {
		t.Fatalf("completed message pagination = %#v", payload)
	}
	if _, ok := payload["nextPage"]; ok {
		t.Fatalf("completed message pagination unexpectedly exposed nextPage: %#v", payload)
	}
}

func TestCrossPlatformCoverageApplyMessagePaginationFailsClosedWhenCompletenessIsUnknown(t *testing.T) {
	payload := map[string]any{}
	ApplyMessagePagination(payload, map[string]any{"result": map[string]any{"messages": []any{}}}, nil, "older")
	if payload["contractVersion"] != MessageListContractVersion ||
		payload["complete"] != false || payload["paginationKnown"] != false ||
		payload["failedCount"] != 1 {
		t.Fatalf("unknown pagination contract = %#v", payload)
	}
	failures, _ := payload["failures"].([]map[string]any)
	if len(failures) != 1 || failures[0]["stage"] != "pagination" {
		t.Fatalf("unknown pagination failures = %#v", failures)
	}
}

func TestCrossPlatformCoverageResourcesBuildsActionableDownloadReferences(t *testing.T) {
	resources := Resources(map[string]any{
		"openMessageId":      "msg-1",
		"openConversationId": "cid-1",
		"content":            `图片 [图片消息](mediaId=@image-a)`,
		"attachments": []any{
			map[string]any{"mediaId": "@image-b"},
			map[string]any{"content": `{"mediaId":"@image-a"}`},
		},
	})
	if len(resources) != 2 {
		t.Fatalf("resources = %#v", resources)
	}
	first := resources[0]
	if first["resourceId"] != "@image-a" || first["type"] != "mediaId" {
		t.Fatalf("first resource = %#v", first)
	}
	download, _ := first["download"].(map[string]any)
	arguments, _ := download["arguments"].(map[string]any)
	if download["ready"] != true ||
		arguments["message-id"] != "msg-1" ||
		arguments["open-conversation-id"] != "cid-1" ||
		arguments["resource-id"] != "@image-a" {
		t.Fatalf("download = %#v", download)
	}
}

func TestCrossPlatformCoverageResourcesKeepsNestedResourceNamesWithTheirOwner(t *testing.T) {
	message := map[string]any{
		"openMessageId":      "parent-message",
		"openConversationId": "cid-1",
		"content":            `{"fileId":"parent-file","fileName":"parent.pdf"}`,
		"quotedMessage": map[string]any{
			"openMessageId": "quoted-message",
			"content":       `{"fileId":"quoted-file","file_name":"quoted.pdf"}`,
		},
	}
	resources := ResourcesDeep(message)
	if len(resources) != 2 {
		t.Fatalf("resources = %#v", resources)
	}
	if resources[0]["resourceId"] != "parent-file" || resources[0]["name"] != "parent.pdf" {
		t.Fatalf("parent resource = %#v", resources[0])
	}
	if resources[1]["resourceId"] != "quoted-file" || resources[1]["name"] != "quoted.pdf" {
		t.Fatalf("quoted resource = %#v", resources[1])
	}
}

func TestCrossPlatformCoverageResourcesReportsMissingDownloadContext(t *testing.T) {
	resources := Resources(map[string]any{"content": `{"mediaId":"@image-a"}`})
	if len(resources) != 1 {
		t.Fatalf("resources = %#v", resources)
	}
	download, _ := resources[0]["download"].(map[string]any)
	if download["ready"] != false {
		t.Fatalf("download = %#v", download)
	}
	missing, _ := download["missing"].([]string)
	if len(missing) != 2 || missing[0] != "message-id" || missing[1] != "open-conversation-id" {
		t.Fatalf("missing = %#v", missing)
	}
}

func TestCrossPlatformCoverageResourcesTextMediaIDRequiresWordBoundary(t *testing.T) {
	resources := Resources(map[string]any{
		"openMessageId":      "msg-1",
		"openConversationId": "cid-1",
		"content":            `notmediaId=@false mediaId=@real`,
	})
	if len(resources) != 1 || resources[0]["resourceId"] != "@real" {
		t.Fatalf("resources = %#v, want only the bounded mediaId", resources)
	}
}

func TestCrossPlatformCoverageForwarded(t *testing.T) {
	var project func(m map[string]any) map[string]any
	project = func(m map[string]any) map[string]any {
		row := map[string]any{"text": Text(m)}
		if fwd := Forwarded(m, project); len(fwd) > 0 { // recurse
			row["forwarded"] = fwd
		}
		return row
	}
	if got := Forwarded(map[string]any{"content": "x"}, project); got != nil {
		t.Errorf("Forwarded none = %v", got)
	}
	fwd := Forwarded(map[string]any{
		"forwardMessages": []any{
			map[string]any{"content": "a"},
			"not-a-map",
			map[string]any{"content": "b", "forwardMessages": []any{
				map[string]any{"content": "nested"},
			}},
		},
	}, project)
	if len(fwd) != 2 || fwd[0]["text"] != "a" || fwd[1]["text"] != "b" {
		t.Fatalf("Forwarded = %#v", fwd)
	}
	nested, ok := fwd[1]["forwarded"].([]map[string]any)
	if !ok || len(nested) != 1 || nested[0]["text"] != "nested" {
		t.Errorf("nested forwarded = %#v", fwd[1]["forwarded"])
	}
}

func TestCrossPlatformCoverageListMessageItemsUnwrapsCommonEnvelope(t *testing.T) {
	if ListMessageItems(nil) != nil {
		t.Fatal("nil list envelope returned messages")
	}
	items := ListMessageItems(map[string]any{
		"result": map[string]any{
			"messages": []any{
				map[string]any{"openMessageId": "msg-1"},
				"invalid",
			},
		},
	})
	if len(items) != 1 || items[0]["openMessageId"] != "msg-1" {
		t.Fatalf("items = %#v", items)
	}
}

func TestCrossPlatformCoverageSearchMessageItemsFlattensConversationGroups(t *testing.T) {
	if SearchMessageItems(nil) != nil {
		t.Fatal("nil search envelope returned messages")
	}
	items := SearchMessageItems(map[string]any{
		"result": map[string]any{
			"conversationMessagesList": []any{
				map[string]any{
					"openConversationId": "cid-1",
					"title":              "项目群",
					"singleChat":         false,
					"messages": []any{
						map[string]any{"openMessageId": "msg-1"},
					},
				},
			},
		},
	})
	if len(items) != 1 || items[0]["openConversationId"] != "cid-1" ||
		items[0]["conversationTitle"] != "项目群" || items[0]["singleChat"] != false {
		t.Fatalf("items = %#v", items)
	}
	if SearchMessageItems(map[string]any{"result": "invalid"}) != nil {
		t.Fatal("non-map result was accepted")
	}
}

func TestCrossPlatformCoverageResourcesKeepContentAndIdentifierTypesSeparate(t *testing.T) {
	message := map[string]any{
		"openMessageId": "parent", "openConversationId": "cid-parent",
		"attachments": []any{
			map[string]any{"mediaId": "image-a", "resourceId": "image-a", "resourceType": "image"},
			map[string]any{"fileId": "file-a", "resourceId": "file-a", "resourceType": "file"},
		},
		"quotedMessage": map[string]any{"openMessageId": "child", "resourceId": "image-a", "resourceType": "video"},
	}
	resources := Resources(message)
	if len(resources) != 2 {
		t.Fatalf("resources=%#v", resources)
	}
	for _, r := range resources {
		wantIDType, wantContentType := "mediaId", "image"
		if r["resourceId"] == "file-a" {
			wantIDType, wantContentType = "fileId", "file"
		}
		if r["resourceIdType"] != wantIDType || r["contentType"] != wantContentType {
			t.Fatalf("resource types crossed resource/message ownership: %#v", r)
		}
	}
}

func TestCrossPlatformCoverageCleanTextRichLinks(t *testing.T) {
	for _, tc := range []struct{ name, body, want string }{
		{"label and target", `{"contents":[{"text":{"items":[{"type":"link","data":{"text":"详情","url":"https://example.com/a"}}]}}]}`, "详情（https://example.com/a）"},
		{"target only", `{"items":[{"type":"link","data":{"url":" https://example.com/a "}}]}`, "https://example.com/a"},
		{"same label", `{"items":[{"type":"link","data":{"text":" https://example.com/a ","url":"https://example.com/a"}}]}`, "https://example.com/a"},
		{"empty target", `{"items":[{"type":"link","data":{"text":"详情","url":" "}}]}`, "详情"},
		{"invalid target", `{"items":[{"type":"link","data":{"text":"详情","url":{}}}]}`, "详情"},
		{"invalid label", `{"items":[{"type":"link","data":{"text":42,"url":"https://example.com/a"}}]}`, "https://example.com/a"},
		{"mixed image and link", `{"items":[{"type":"text","data":{"text":"前文"}},{"type":"image","data":{"url":"https://example.com/image"}},{"type":"link","data":{"text":"详情","url":"https://example.com/a"}},{"type":"text","data":{"text":"后文"}}]}`, "前文\n详情（https://example.com/a）\n后文"},
		{"unknown type", `{"items":[{"type":"unknown","data":{"text":"正文","url":"https://example.com/a","href":"https://example.com/b","link":"https://example.com/c"}}]}`, "正文"},
		{"ordinary json", `{"url":"https://example.com/a","text":"正文"}`, `{"url":"https://example.com/a","text":"正文"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := CleanText(tc.body); got != tc.want {
				t.Errorf("CleanText() = %q, want %q", got, tc.want)
			}
			if got := Text(map[string]any{"content": tc.body}); got != tc.want {
				t.Errorf("Text() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestCrossPlatformCoverageMessageMetadataPreservesPresenceAndOwnership(t *testing.T) {
	row := ProjectMessageV1(map[string]any{
		"sender":     map[string]any{"openDingTalkId": "outer-sender", "senderType": "user"},
		"sendType":   2,
		"contact":    nil,
		"flowStatus": 0,
		"quotedMessage": map[string]any{
			"senderOpenDingTalkId": "quoted-sender",
			"sendType":             0,
		},
		"forwardMessages": []any{map[string]any{
			"openMessageId": "forwarded",
			"contact":       map[string]any{"name": "example"},
			"quotedMessage": map[string]any{"flowStatus": nil},
		}},
	}, false)
	if row["senderId"] != "outer-sender" || row["senderType"] != "user" || row["flowStatus"] != 0 {
		t.Fatalf("outer metadata: %#v", row)
	}
	if contact, ok := row["contact"]; !ok || contact != nil {
		t.Fatalf("explicit null contact: %#v", row)
	}
	quote := row["quotedMessage"].(map[string]any)
	if quote["senderId"] != "quoted-sender" || quote["senderType"] != 0 {
		t.Fatalf("quoted sender metadata: %#v", quote)
	}
	for _, field := range []string{"contact", "flowStatus", "isEmotion", "emotionType"} {
		if _, ok := quote[field]; ok {
			t.Errorf("quoted message inherited %s: %#v", field, quote)
		}
	}
	forward := row["forwarded"].([]map[string]any)[0]
	if contact, ok := forward["contact"].(map[string]any); !ok || contact["name"] != "example" {
		t.Fatalf("forwarded contact: %#v", forward)
	}
	for _, field := range []string{"senderId", "senderType", "flowStatus"} {
		if _, ok := forward[field]; ok {
			t.Errorf("forwarded message inherited %s: %#v", field, forward)
		}
	}
	forwardQuote := forward["quotedMessage"].(map[string]any)
	if value, ok := forwardQuote["flowStatus"]; !ok || value != nil {
		t.Fatalf("explicit null flow status: %#v", forwardQuote)
	}
}

func TestCrossPlatformCoveragePaginationWarningPreservesMessageWarnings(t *testing.T) {
	existing := map[string]any{"kind": "identity_unverified"}
	payload := map[string]any{"warnings": []map[string]any{existing}}
	AddPaginationWarning(payload, "page_limit", "bounded")
	got := payload["warnings"].([]map[string]any)
	if payload["warningCount"] != 2 || len(got) != 2 ||
		got[0]["kind"] != "identity_unverified" || got[1]["kind"] != "page_limit" || got[1]["message"] != "bounded" {
		t.Fatalf("warnings = %#v", payload)
	}
}
