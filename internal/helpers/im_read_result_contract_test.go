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

package helpers

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/spf13/cobra"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	messagecrypto "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/msgcrypto/message"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/shortcut/chatmsg"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/testseam"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/pkg/edition"
)

type imReadResultCall struct {
	productID string
	toolName  string
}

type imReadResultCaller struct {
	responses map[string]string
	results   map[string]*edition.ToolResult
	errors    map[string]error
	calls     []imReadResultCall
	args      map[string]any
	dryRun    bool
	policies  map[string]string
}

type imReadFakeCipher struct{}

func (imReadFakeCipher) EncryptMessage(context.Context, string, string, []byte) ([]byte, error) {
	return nil, errors.New("not used")
}

func (imReadFakeCipher) DecryptMessage(_ context.Context, _, _ string, ciphertext []byte) ([]byte, error) {
	return []byte("ding:" + string(ciphertext)), nil
}

type imReadSelectiveCipher struct{}

func (imReadSelectiveCipher) EncryptMessage(context.Context, string, string, []byte) ([]byte, error) {
	return nil, errors.New("not used")
}

func (imReadSelectiveCipher) DecryptMessage(_ context.Context, _, _ string, ciphertext []byte) ([]byte, error) {
	if string(ciphertext) == "safe-fail||2||1||1" {
		return nil, errors.New("safechat failed")
	}
	return []byte("ding:" + string(ciphertext)), nil
}

type imReadFailingCipher struct{}

func (imReadFailingCipher) EncryptMessage(context.Context, string, string, []byte) ([]byte, error) {
	return nil, errors.New("not used")
}

func (imReadFailingCipher) DecryptMessage(context.Context, string, string, []byte) ([]byte, error) {
	return nil, errors.New("safechat failed")
}

func (c *imReadResultCaller) CallTool(_ context.Context, productID, toolName string, args map[string]any) (*edition.ToolResult, error) {
	c.calls = append(c.calls, imReadResultCall{productID: productID, toolName: toolName})
	c.args = map[string]any{}
	for k, v := range args {
		c.args[k] = v
	}
	if err := c.errors[toolName]; err != nil {
		return nil, err
	}
	if result, ok := c.results[toolName]; ok {
		return result, nil
	}
	if toolName == "get_message_crypto_policy" && c.policies != nil {
		conversation, _ := args["openConversationId"].(string)
		return &edition.ToolResult{Content: []edition.ContentBlock{{Type: "text", Text: c.policies[conversation]}}}, nil
	}
	return &edition.ToolResult{Content: []edition.ContentBlock{{Type: "text", Text: c.responses[toolName]}}}, nil
}

func TestCrossPlatformCoverageChatMessageReadsPreserveToolOperationOnCallerError(t *testing.T) {
	caller := &imReadResultCaller{errors: map[string]error{
		"list_conversation_message_v2": errors.New("dial tcp: connection refused"),
	}}

	got, err := executeIMReadCommand(t, caller, []string{"dws", "chat"}, newChatCommand,
		"message", "list", "--group", "cid-1", "--time", "2026-07-14 00:00:00")
	if err == nil {
		t.Fatalf("chat message list unexpectedly succeeded with output %q", got)
	}
	if got != "" {
		t.Fatalf("chat message list output = %q, want no success payload", got)
	}
	var cliErr *CLIError
	if !errors.As(err, &cliErr) || cliErr.Operation != "chat/list_conversation_message_v2" {
		t.Fatalf("chat message list error = %#v", err)
	}

	existing := &CLIError{
		Code:      CodeNetworkTimeout,
		Message:   "request already classified",
		Operation: "chat/existing-operation",
	}
	caller = &imReadResultCaller{errors: map[string]error{
		"list_conversation_message_v2": existing,
	}}
	got, err = executeIMReadCommand(t, caller, []string{"dws", "chat"}, newChatCommand,
		"message", "list", "--group", "cid-1", "--time", "2026-07-14 00:00:00")
	if err != existing {
		t.Fatalf("chat message list error = %#v, want original %#v", err, existing)
	}
	if got != "" {
		t.Fatalf("chat message list output = %q, want no success payload", got)
	}

	caller = &imReadResultCaller{errors: map[string]error{
		"list_individual_chat_message": errors.New("dial tcp: connection refused"),
	}}
	got, err = executeIMReadCommand(t, caller, []string{"dws", "chat"}, newChatCommand,
		"message", "list-direct", "--user", "user-1", "--time", "2026-07-14 00:00:00")
	if err == nil {
		t.Fatalf("chat message list-direct unexpectedly succeeded with output %q", got)
	}
	if !errors.As(err, &cliErr) || cliErr.Operation != "chat/list_individual_chat_message" {
		t.Fatalf("chat message list-direct error = %#v", err)
	}
	if len(caller.calls) != 1 || caller.calls[0] != (imReadResultCall{productID: "chat", toolName: "list_individual_chat_message"}) {
		t.Fatalf("chat message list-direct calls = %#v, want chat/list_individual_chat_message", caller.calls)
	}

	for _, tt := range []struct {
		name      string
		toolName  string
		arguments []string
	}{
		{name: "im message collection", toolName: "list_messages_by_ids", arguments: []string{"message", "list-by-ids", "--msg-ids", "msg-1"}},
		{name: "im send status", toolName: "query_message_send_status", arguments: []string{"message", "query-send-status", "--open-task-id", "task-1"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			caller := &imReadResultCaller{errors: map[string]error{tt.toolName: errors.New("dial tcp: connection refused")}}
			got, err := executeIMReadCommand(t, caller, []string{"dws", "chat"}, newChatCommand, tt.arguments...)
			if err == nil {
				t.Fatalf("command unexpectedly succeeded with output %q", got)
			}
			if !errors.As(err, &cliErr) || cliErr.Operation != "im/"+tt.toolName {
				t.Fatalf("error = %#v, want operation im/%s", err, tt.toolName)
			}
			if len(caller.calls) != 1 || caller.calls[0] != (imReadResultCall{productID: "im", toolName: tt.toolName}) {
				t.Fatalf("calls = %#v, want im/%s", caller.calls, tt.toolName)
			}
		})
	}
}

func (*imReadResultCaller) Format() string { return "json" }
func (c *imReadResultCaller) DryRun() bool { return c.dryRun }
func (*imReadResultCaller) Fields() string { return "" }
func (*imReadResultCaller) JQ() string     { return "" }

func executeIMReadCommand(t *testing.T, caller *imReadResultCaller, processArgs []string, build func() *cobra.Command, args ...string) (string, error) {
	t.Helper()
	previousDeps := deps
	previousArgs := os.Args
	t.Cleanup(func() {
		deps = previousDeps
		os.Args = previousArgs
	})

	InitDeps(caller)
	var stdout bytes.Buffer
	deps.Out.w = &stdout
	deps.Out.errW = io.Discard
	os.Args = processArgs

	root := build()
	installExampleGlobalFlags(root)
	root.SetOut(&stdout)
	root.SilenceErrors = true
	root.SilenceUsage = true
	root.SetArgs(args)
	err := corecmd.ExecuteForTest(root)
	return stdout.String(), err
}

func requireSameJSON(t *testing.T, got, want string) {
	t.Helper()
	var gotValue any
	if err := json.Unmarshal([]byte(got), &gotValue); err != nil {
		t.Fatalf("decode command output: %v\noutput: %s", err, got)
	}
	var wantValue any
	if err := json.Unmarshal([]byte(want), &wantValue); err != nil {
		t.Fatalf("decode fixture: %v", err)
	}
	if !reflect.DeepEqual(gotValue, wantValue) {
		t.Fatalf("command output = %#v, want %#v", gotValue, wantValue)
	}
}

func TestCrossPlatformCoverageChatMessageListProjectsStableFieldsAcrossEnvelopes(t *testing.T) {
	payload := `{
		"result": {
			"messages": [
				{"openMessageId":"msg-1","content":{"text":"回复正文"},"createTime":101,"msgType":"reply","quotedMessage":{"msgType":"merged_forward","content":{"items":[{"text":"原消息"}]}}},
				{"openMessageId":"msg-2","content":{"text":"图片回复"},"createTime":102,"msgType":"reply","quotedMessage":{"msgType":"image","content":{"mediaId":"media-1"}}}
			],
			"hasMore": false
		}
	}`
	caller := &imReadResultCaller{responses: map[string]string{"list_conversation_message_v2": payload}}

	got, err := executeIMReadCommand(t, caller, []string{"dws", "chat"}, newChatCommand,
		"message", "list", "--group", "cid-1", "--time", "2026-07-14 00:00:00", "--limit", "50")
	if err != nil {
		t.Fatalf("chat message list returned error: %v", err)
	}
	if len(caller.calls) != 1 || caller.calls[0] != (imReadResultCall{productID: "chat", toolName: "list_conversation_message_v2"}) {
		t.Fatalf("calls = %#v, want chat/list_conversation_message_v2", caller.calls)
	}
	var result map[string]any
	if err := json.Unmarshal([]byte(got), &result); err != nil {
		t.Fatalf("decode command output: %v\noutput: %s", err, got)
	}
	if result["contractVersion"] != chatmsg.MessageListContractVersion || result["complete"] != true || result["paginationKnown"] != true || result["stopReason"] != "source_complete" {
		t.Fatalf("single-page contract/pagination ledger = %#v", result)
	}
	messages, ok := result["messages"].([]any)
	if !ok || len(messages) != 2 {
		t.Fatalf("messages = %#v", result["messages"])
	}
	first, ok := messages[0].(map[string]any)
	if !ok || first["messageId"] != "msg-1" || first["openMessageId"] != "msg-1" || first["text"] != "回复正文" {
		t.Fatalf("first projected message = %#v", messages[0])
	}
	if _, ok := first["content"].(map[string]any); !ok {
		t.Fatalf("legacy content not preserved: %#v", first)
	}
	quoted, ok := first["quotedMessage"].(map[string]any)
	if !ok || quoted["msgType"] != "merged_forward" {
		t.Fatalf("merged-forward quote = %#v", first["quotedMessage"])
	}
	quotedContent, ok := quoted["content"].(map[string]any)
	items, itemsOK := quotedContent["items"].([]any)
	if !ok || !itemsOK || len(items) != 1 {
		t.Fatalf("merged-forward quote content = %#v", quoted["content"])
	}
	second, ok := messages[1].(map[string]any)
	if !ok {
		t.Fatalf("second projected message = %#v", messages[1])
	}
	quoted, ok = second["quotedMessage"].(map[string]any)
	if !ok || quoted["msgType"] != "image" {
		t.Fatalf("image quote = %#v", second["quotedMessage"])
	}
	quotedContent, ok = quoted["content"].(map[string]any)
	if !ok || quotedContent["mediaId"] != "media-1" {
		t.Fatalf("image quote content = %#v", quoted["content"])
	}
	legacy, ok := result["result"].(map[string]any)
	if !ok {
		t.Fatalf("legacy result envelope missing: %#v", result["result"])
	}
	legacyMessages, ok := legacy["messages"].([]any)
	if !ok || len(legacyMessages) != 2 {
		t.Fatalf("legacy result.messages = %#v", legacy["messages"])
	}
	if !reflect.DeepEqual(legacyMessages, messages) {
		t.Fatalf("result.messages = %#v, want projected top-level messages %#v", legacyMessages, messages)
	}
}

func TestCrossPlatformCoverageChatMessageListDecryptsEncryptedMessagesInBatch(t *testing.T) {
	old := chatCryptoClient
	SetChatCryptoClient(&messagecrypto.Client{
		Identity: func(context.Context, string) (messagecrypto.Identity, error) {
			return messagecrypto.Identity{CorpID: "corp-1", StaffID: "staff-1"}, nil
		},
		OpenSession: func(context.Context, messagecrypto.SessionOptions) (*messagecrypto.Session, error) {
			return &messagecrypto.Session{Cipher: imReadFakeCipher{}, CorpID: "corp-1", StaffID: "staff-1"}, nil
		},
		BackendReady: func() bool { return true },
		PolicyCache:  messagecrypto.NewPolicyCache(nil),
	})
	t.Cleanup(func() { chatCryptoClient = old })

	const cipher = "SwzNkAraDE6lUHUNlVT3mjFdbxL6dWvmt77XtjACdpJx9VFibzTbW9KtDbkzGOYP||2||1||1"
	payload := `{"result":{"messages":[{"openMessageId":"msg-1","openConversationId":"cid","content":"` + cipher + `"}]}}`
	caller := &imReadResultCaller{responses: map[string]string{
		"list_conversation_message_v2": payload,
		"get_message_crypto_policy":    `{"result":{"mode":"required","reason":"admin-required"}}`,
		"batch_ding_decrypt_messages":  `{"result":{"items":[{"messageId":"msg-1","status":"success","plaintextContent":"明文","keyVersion":5}]}}`,
	}}
	got, err := executeIMReadCommand(t, caller, []string{"dws", "chat"}, newChatCommand,
		"message", "list", "--group", "cid", "--time", "2026-07-14 00:00:00")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(caller.calls, []imReadResultCall{
		{productID: "chat", toolName: "list_conversation_message_v2"},
		{productID: "im", toolName: "get_message_crypto_policy"},
		{productID: "im", toolName: "batch_ding_decrypt_messages"},
	}) {
		t.Fatalf("calls = %#v", caller.calls)
	}
	var result map[string]any
	if err := json.Unmarshal([]byte(got), &result); err != nil {
		t.Fatal(err)
	}
	body, _ := result["result"].(map[string]any)
	messages, _ := body["messages"].([]any)
	first, _ := messages[0].(map[string]any)
	if first["text"] != "明文" || first["content"] != "明文" || first["contentDecrypted"] != true {
		t.Fatalf("decrypted projection = %#v", first)
	}
}

func TestCrossPlatformCoverageChatMessageListSkipsCryptoWhenBackendUnavailable(t *testing.T) {
	old := chatCryptoClient
	SetChatCryptoClient(&messagecrypto.Client{
		Identity: func(context.Context, string) (messagecrypto.Identity, error) {
			t.Fatal("identity lookup must not run without the SafeChat backend")
			return messagecrypto.Identity{}, nil
		},
		BackendReady: func() bool { return false },
		PolicyCache:  messagecrypto.NewPolicyCache(nil),
	})
	t.Cleanup(func() { chatCryptoClient = old })

	const encrypted = "SwzNkAraDE6lUHUNlVT3mjFdbxL6dWvmt77XtjACdpJx9VFibzTbW9KtDbkzGOYP||2||1||1"
	caller := &imReadResultCaller{responses: map[string]string{
		"list_conversation_message_v2": `{"result":{"messages":[{"openMessageId":"msg-1","openConversationId":"cid","content":"` + encrypted + `"}]}}`,
	}}
	got, err := executeIMReadCommand(t, caller, []string{"dws", "chat"}, newChatCommand,
		"message", "list", "--group", "cid", "--time", "2026-07-14 00:00:00")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(caller.calls, []imReadResultCall{{productID: "chat", toolName: "list_conversation_message_v2"}}) {
		t.Fatalf("calls = %#v, want message list only", caller.calls)
	}
	var payload map[string]any
	if err := json.Unmarshal([]byte(got), &payload); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"decryptCandidateCount", "decryptAllowedCount", "decryptedCount", "decryptFailedCount", "decryptFailures"} {
		if _, ok := payload[key]; ok {
			t.Fatalf("unavailable backend emitted %q: %#v", key, payload)
		}
	}
	body, _ := payload["result"].(map[string]any)
	messages, _ := body["messages"].([]any)
	first, _ := messages[0].(map[string]any)
	if first["content"] != encrypted || first["contentDecrypted"] == true {
		t.Fatalf("message changed without backend: %#v", first)
	}
}

func TestCrossPlatformCoverageChatMessageListDecryptFailureLedgerEdges(t *testing.T) {
	old := chatCryptoClient
	t.Cleanup(func() { chatCryptoClient = old })

	const encrypted = "SwzNkAraDE6lUHUNlVT3mjFdbxL6dWvmt77XtjACdpJx9VFibzTbW9KtDbkzGOYP||2||1||1"
	t.Run("batch call failure degrades to ledger", func(t *testing.T) {
		SetChatCryptoClient(&messagecrypto.Client{
			Identity: func(context.Context, string) (messagecrypto.Identity, error) {
				return messagecrypto.Identity{CorpID: "corp-1", StaffID: "staff-1"}, nil
			},
			OpenSession: func(context.Context, messagecrypto.SessionOptions) (*messagecrypto.Session, error) {
				return &messagecrypto.Session{Cipher: imReadFakeCipher{}, CorpID: "corp-1", StaffID: "staff-1"}, nil
			},
			BackendReady: func() bool { return true },
			PolicyCache:  messagecrypto.NewPolicyCache(nil),
		})
		caller := &imReadResultCaller{
			responses: map[string]string{
				"list_conversation_message_v2": `{"result":{"messages":[{"openMessageId":"msg-1","openConversationId":"cid","content":"` + encrypted + `"}]}}`,
				"get_message_crypto_policy":    `{"result":{"mode":"required"}}`,
			},
			errors: map[string]error{"batch_ding_decrypt_messages": errors.New("ding batch failed")},
		}
		got, err := executeIMReadCommand(t, caller, []string{"dws", "chat"}, newChatCommand,
			"message", "list", "--group", "cid", "--time", "2026-07-14 00:00:00")
		if err != nil {
			t.Fatal(err)
		}
		var payload map[string]any
		if err := json.Unmarshal([]byte(got), &payload); err != nil {
			t.Fatal(err)
		}
		body, _ := payload["result"].(map[string]any)
		messages, _ := body["messages"].([]any)
		first, _ := messages[0].(map[string]any)
		if first["content"] != encrypted || first["contentDecrypted"] == true {
			t.Fatalf("degraded message = %#v", first)
		}
	})

	t.Run("item failures keep partial ledger", func(t *testing.T) {
		SetChatCryptoClient(&messagecrypto.Client{
			Identity: func(context.Context, string) (messagecrypto.Identity, error) {
				return messagecrypto.Identity{CorpID: "corp-1", StaffID: "staff-1"}, nil
			},
			OpenSession: func(context.Context, messagecrypto.SessionOptions) (*messagecrypto.Session, error) {
				return &messagecrypto.Session{Cipher: imReadSelectiveCipher{}, CorpID: "corp-1", StaffID: "staff-1"}, nil
			},
			BackendReady: func() bool { return true },
			PolicyCache:  messagecrypto.NewPolicyCache(nil),
		})
		caller := &imReadResultCaller{responses: map[string]string{
			"list_conversation_message_v2": `{"result":{"messages":[` +
				`{"openMessageId":"ok","openConversationId":"cid","content":"` + encrypted + `"},` +
				`{"openMessageId":"failed","openConversationId":"cid","content":"` + encrypted + `"},` +
				`{"openMessageId":"empty","openConversationId":"cid","content":"` + encrypted + `"},` +
				`{"openMessageId":"safe","openConversationId":"cid","content":"safe-fail||2||1||1"}` +
				`]}}`,
			"get_message_crypto_policy":   `{"result":{"mode":"required"}}`,
			"batch_ding_decrypt_messages": `{"result":{"items":[{"messageId":"ok","status":"success","plaintextContent":"ok text","keyVersion":3},{"messageId":"failed","status":"failed","reason":"bad_key"},{"messageId":"empty","status":"success","plaintextContent":"  "}]}}`,
		}}
		got, err := executeIMReadCommand(t, caller, []string{"dws", "chat"}, newChatCommand,
			"message", "list", "--group", "cid", "--time", "2026-07-14 00:00:00")
		if err != nil {
			t.Fatal(err)
		}
		var payload map[string]any
		if err := json.Unmarshal([]byte(got), &payload); err != nil {
			t.Fatal(err)
		}
		body, _ := payload["result"].(map[string]any)
		messages, _ := body["messages"].([]any)
		first, _ := messages[0].(map[string]any)
		second, _ := messages[1].(map[string]any)
		third, _ := messages[2].(map[string]any)
		fourth, _ := messages[3].(map[string]any)
		if first["content"] != "ok text" || first["contentDecrypted"] != true {
			t.Fatalf("decrypted message = %#v", first)
		}
		if second["content"] != encrypted || third["content"] != encrypted || fourth["content"] != "safe-fail||2||1||1" {
			t.Fatalf("degraded messages = %#v", messages)
		}
	})

	t.Run("direct helpers", func(t *testing.T) {
		if got := decryptProjectedChatMessagesByPolicy(nil, nil); got != nil {
			t.Fatalf("nil command ledger = %#v", got)
		}
		cmd := &cobra.Command{}
		cmd.Flags().Bool("dry-run", true, "")
		if got := decryptProjectedChatMessagesByPolicy(cmd, []map[string]any{{"openMessageId": "m", "content": encrypted}}); got != nil {
			t.Fatalf("dry-run ledger = %#v", got)
		}
		cmd = &cobra.Command{}
		SetChatCryptoClient(&messagecrypto.Client{
			Identity: func(context.Context, string) (messagecrypto.Identity, error) {
				return messagecrypto.Identity{CorpID: "corp-1", StaffID: "staff-1"}, nil
			},
			BackendReady: func() bool { return true },
			PolicyCache:  messagecrypto.NewPolicyCache(nil),
		})
		caller := &imReadResultCaller{responses: map[string]string{"get_message_crypto_policy": `{"result":{"mode":"off"}}`}}
		InitDeps(caller)
		ledger := decryptProjectedChatMessagesByPolicy(cmd, []map[string]any{{"openMessageId": "m", "content": encrypted}})
		if ledger["decryptCandidateCount"] != 1 || ledger["decryptAllowedCount"] != 0 || ledger["decryptFailedCount"] != 1 || ledger["partial"] != true {
			t.Fatalf("policy-off ledger = %#v", ledger)
		}
		ledgerFailures, _ := ledger["decryptFailures"].([]map[string]any)
		if len(ledgerFailures) != 1 || ledgerFailures[0]["hint"] != messagecrypto.CryptoDisabledGuidance {
			t.Fatalf("policy-off failure hint = %#v", ledger["decryptFailures"])
		}
		if got := projectChatMessagesPayload(map[string]any{"result": map[string]any{"messages": []any{}}}, false); got["messages"] == nil {
			t.Fatalf("projected payload = %#v", got)
		}
		failure := chatDecryptFailure(" msg ", " cid ", "")
		if failure["messageId"] != "msg" || failure["conversationId"] != "cid" || failure["reason"] != "decrypt_failed" {
			t.Fatalf("failure = %#v", failure)
		}
		if got := firstNonEmptyLiteral("", " value "); got != "value" {
			t.Fatalf("firstNonEmptyLiteral = %q", got)
		}
		if got := firstNonEmptyLiteral("", " "); got != "" {
			t.Fatalf("firstNonEmptyLiteral empty = %q", got)
		}
	})

	t.Run("legacy flags and policy failure helpers", func(t *testing.T) {
		cmd := &cobra.Command{}
		cmd.Flags().String("role-id", "", "")
		cmd.Flags().String("role-ids", "", "")
		if _, err := resolveChatGroupRoleSetUserRoleIDs(cmd); err == nil {
			t.Fatal("missing role id should fail")
		}
		if err := cmd.Flags().Set("role-id", ""); err != nil {
			t.Fatal(err)
		}
		if _, err := resolveChatGroupRoleSetUserRoleIDs(cmd); err == nil {
			t.Fatal("empty role id should fail")
		}

		cmd = &cobra.Command{}
		cmd.Flags().String("role-id", "", "")
		cmd.Flags().String("role-ids", "", "")
		if err := cmd.Flags().Set("role-id", "a,b"); err != nil {
			t.Fatal(err)
		}
		if _, err := resolveChatGroupRoleSetUserRoleIDs(cmd); err == nil {
			t.Fatal("multiple role ids through singular flag should fail")
		}

		cmd = &cobra.Command{}
		cmd.Flags().String("role-id", "", "")
		cmd.Flags().String("role-ids", "", "")
		if err := cmd.Flags().Set("role-id", "canonical"); err != nil {
			t.Fatal(err)
		}
		if err := cmd.Flags().Set("role-ids", "legacy-a,legacy-b"); err != nil {
			t.Fatal(err)
		}
		got, err := resolveChatGroupRoleSetUserRoleIDs(cmd)
		if err != nil || len(got) != 2 || got[0] != "legacy-a" || got[1] != "legacy-b" {
			t.Fatalf("role ids = %#v, %v", got, err)
		}
		if err := prepareChatGroupRoleSetUserRoleID(cmd); err == nil {
			t.Fatal("prepare should reject both role-id spellings")
		}

		cmd = &cobra.Command{}
		cmd.Flags().String("role-id", "", "")
		cmd.Flags().String("role-ids", "", "")
		if err := cmd.Flags().Set("role-ids", "one,two"); err != nil {
			t.Fatal(err)
		}
		got, err = resolveChatGroupRoleSetUserRoleIDs(cmd)
		if err != nil || len(got) != 2 || got[0] != "one" || got[1] != "two" {
			t.Fatalf("role-ids branch = %#v, %v", got, err)
		}

		cmd = &cobra.Command{}
		cmd.Flags().String("canonical", "", "")
		cmd.Flags().Bool("legacy", false, "")
		if err := cmd.Flags().Set("legacy", "true"); err != nil {
			t.Fatal(err)
		}
		if err := promoteLegacyChatString(cmd, "canonical", "legacy"); err == nil {
			t.Fatal("promoting non-string legacy flag should fail")
		}

		old := chatCryptoClient
		t.Cleanup(func() { chatCryptoClient = old })
		cmd = &cobra.Command{}
		cmd.Flags().Bool("dry-run", false, "")
		SetChatCryptoClient(&messagecrypto.Client{
			Identity: func(context.Context, string) (messagecrypto.Identity, error) {
				return messagecrypto.Identity{}, errors.New("policy unavailable")
			},
			BackendReady: func() bool { return true },
			PolicyCache:  messagecrypto.NewPolicyCache(nil),
		})
		ledger := decryptProjectedChatMessagesByPolicy(cmd, []map[string]any{
			{"messageId": "m", "conversationId": "cid", "content": encrypted},
		})
		if ledger["decryptCandidateCount"] != 1 || ledger["decryptAllowedCount"] != 0 || ledger["decryptFailedCount"] != 1 || ledger["partial"] != true {
			t.Fatalf("policy failure ledger = %#v", ledger)
		}

		scopeErr := nativeSearchScopeUnverifiedError([]string{"cid"}, []string{"msg"})
		if scopeErr == nil || !strings.Contains(scopeErr.Error(), "conversationId") {
			t.Fatalf("scope error = %v", scopeErr)
		}
		userIDs, openIDs := splitChatIDValues([]string{" user-a ", "DAAAAAAAAAAAiE", ""})
		if len(userIDs) != 1 || userIDs[0] != "user-a" || len(openIDs) != 1 || openIDs[0] != "DAAAAAAAAAAAiE" {
			t.Fatalf("split = %#v %#v", userIDs, openIDs)
		}
	})

	t.Run("safechat failure and string key version branches", func(t *testing.T) {
		old := chatCryptoClient
		t.Cleanup(func() { chatCryptoClient = old })
		cmd := &cobra.Command{}
		cmd.Flags().Bool("dry-run", false, "")

		SetChatCryptoClient(&messagecrypto.Client{
			Identity: func(context.Context, string) (messagecrypto.Identity, error) {
				return messagecrypto.Identity{CorpID: "corp-1", StaffID: "staff-1"}, nil
			},
			OpenSession: func(context.Context, messagecrypto.SessionOptions) (*messagecrypto.Session, error) {
				return &messagecrypto.Session{Cipher: imReadFailingCipher{}, CorpID: "corp-1", StaffID: "staff-1"}, nil
			},
			BackendReady: func() bool { return true },
			PolicyCache:  messagecrypto.NewPolicyCache(nil),
		})
		caller := &imReadResultCaller{responses: map[string]string{"get_message_crypto_policy": `{"result":{"mode":"required"}}`}}
		InitDeps(caller)
		messages := []map[string]any{{"messageId": "m-fail", "conversationId": "cid", "content": encrypted}}
		ledger := decryptProjectedChatMessagesByPolicy(cmd, messages)
		if ledger["decryptFailedCount"] != 1 || ledger["partial"] != true {
			t.Fatalf("safechat failure ledger = %#v", ledger)
		}
		ledger = decryptProjectedChatMessagesByPolicy(cmd, []map[string]any{
			{"content": encrypted},
			{"messageId": "<nil>", "content": encrypted},
		})
		if ledger["decryptCandidateCount"] != 0 {
			t.Fatalf("missing message id ledger = %#v", ledger)
		}

		SetChatCryptoClient(&messagecrypto.Client{
			Identity: func(context.Context, string) (messagecrypto.Identity, error) {
				return messagecrypto.Identity{CorpID: "corp-1", StaffID: "staff-1"}, nil
			},
			OpenSession: func(context.Context, messagecrypto.SessionOptions) (*messagecrypto.Session, error) {
				return &messagecrypto.Session{Cipher: imReadFakeCipher{}, CorpID: "corp-1", StaffID: "staff-1"}, nil
			},
			BackendReady: func() bool { return true },
			PolicyCache:  messagecrypto.NewPolicyCache(nil),
		})
		caller = &imReadResultCaller{responses: map[string]string{
			"get_message_crypto_policy":   `{"result":{"mode":"required"}}`,
			"batch_ding_decrypt_messages": `{"result":{"items":[{"messageId":"m-ok","status":"success","plaintextContent":"plain","keyVersion":"7"}]}}`,
		}}
		InitDeps(caller)
		messages = []map[string]any{{"messageId": "m-ok", "conversationId": "cid", "content": encrypted}}
		ledger = decryptProjectedChatMessagesByPolicy(cmd, messages)
		if ledger["decryptedCount"] != 1 || messages[0]["dingKeyVersion"] != 7 {
			t.Fatalf("key version ledger = %#v message = %#v", ledger, messages[0])
		}
	})
}

func TestCrossPlatformCoverageChatMessageListAllDecryptsEncryptedMessages(t *testing.T) {
	old := chatCryptoClient
	t.Cleanup(func() { chatCryptoClient = old })

	const encrypted = "SwzNkAraDE6lUHUNlVT3mjFdbxL6dWvmt77XtjACdpJx9VFibzTbW9KtDbkzGOYP||2||1||1"
	newCryptoClient := func() *messagecrypto.Client {
		return &messagecrypto.Client{
			Identity: func(context.Context, string) (messagecrypto.Identity, error) {
				return messagecrypto.Identity{CorpID: "corp-1", StaffID: "staff-1"}, nil
			},
			OpenSession: func(context.Context, messagecrypto.SessionOptions) (*messagecrypto.Session, error) {
				return &messagecrypto.Session{Cipher: imReadFakeCipher{}, CorpID: "corp-1", StaffID: "staff-1"}, nil
			},
			BackendReady: func() bool { return true },
			PolicyCache:  messagecrypto.NewPolicyCache(nil),
		}
	}
	payload := `{"result":{"conversationMessagesList":[{"openConversationId":"cid","title":"项目群","messages":[{"openMessageId":"msg-1","content":"` + encrypted + `"}]}],"hasMore":false}}`

	t.Run("plain messages keep their output when no decryption is needed", func(t *testing.T) {
		SetChatCryptoClient(newCryptoClient())
		caller := &imReadResultCaller{responses: map[string]string{
			"search_messages_by_time_range": `{"result":{"conversationMessagesList":[{"messages":null},{"messages":[{"openMessageId":"plain","content":"普通文本"}]}],"hasMore":false}}`,
		}}
		got, err := executeIMReadCommand(t, caller, []string{"dws", "chat"}, newChatCommand, "message", "list-all")
		if err != nil {
			t.Fatal(err)
		}
		var result map[string]any
		if err := json.Unmarshal([]byte(got), &result); err != nil {
			t.Fatal(err)
		}
		groups := result["result"].(map[string]any)["conversationMessagesList"].([]any)
		message := groups[1].(map[string]any)["messages"].([]any)[0].(map[string]any)
		if message["content"] != "普通文本" || len(caller.calls) != 1 {
			t.Fatalf("expected one history call and plain content, got %v and %#v", caller.calls, message)
		}
		if _, exists := result["decryptCandidateCount"]; exists {
			t.Fatalf("plain messages must not count as decryption candidates: %#v", result)
		}
	})

	t.Run("missing message collection has no decryption ledger", func(t *testing.T) {
		SetChatCryptoClient(newCryptoClient())
		cmd := &cobra.Command{Use: "list-all"}
		ledger := decryptChatMessageRangeAllEnvelope(cmd, map[string]any{
			"result": map[string]any{"conversationMessagesList": []any{map[string]any{"messages": nil}}},
		})
		if ledger != nil {
			t.Fatalf("unexpected ledger without a message collection: %#v", ledger)
		}
	})

	t.Run("flat response decrypts with the message conversation identity", func(t *testing.T) {
		SetChatCryptoClient(newCryptoClient())
		caller := &imReadResultCaller{responses: map[string]string{
			"search_messages_by_time_range": `{"result":{"messages":[{"openMessageId":"msg-1","openConversationId":"cid","content":"` + encrypted + `"}],"hasMore":false}}`,
			"get_message_crypto_policy":     `{"result":{"mode":"required"}}`,
			"batch_ding_decrypt_messages":   `{"result":{"items":[{"messageId":"msg-1","status":"success","plaintextContent":"明文"}]}}`,
		}}
		got, err := executeIMReadCommand(t, caller, []string{"dws", "chat"}, newChatCommand, "message", "list-all")
		if err != nil {
			t.Fatal(err)
		}
		var result map[string]any
		if err := json.Unmarshal([]byte(got), &result); err != nil {
			t.Fatal(err)
		}
		messages := result["result"].(map[string]any)["messages"].([]any)
		if len(messages) != 1 || messages[0].(map[string]any)["content"] != "明文" ||
			result["decryptedCount"] != float64(1) {
			t.Fatalf("expected one decrypted flat message, got %s", got)
		}
	})

	t.Run("writeback requires a permitted conversation and message pair", func(t *testing.T) {
		SetChatCryptoClient(newCryptoClient())
		caller := &imReadResultCaller{
			responses: map[string]string{
				"search_messages_by_time_range": `{"result":{"messages":[
					{"openMessageId":"shared","openConversationId":"allowed","content":"` + encrypted + `"},
					{"openMessageId":"shared","openConversationId":"denied","content":"` + encrypted + `"},
					{"openMessageId":"shared","openConversationId":"allowed","content":"keep existing text"}
				],"hasMore":false}}`,
				"batch_ding_decrypt_messages": `{"result":{"items":[
					{"messageId":"shared","conversationId":"allowed","plaintextContent":"allowed text"},
					{"messageId":"shared","conversationId":"denied","plaintextContent":"invalid response"},
					{"messageId":"shared","plaintextContent":"ambiguous response"}
				]}}`,
			},
			policies: map[string]string{
				"allowed": `{"result":{"mode":"required"}}`,
				"denied":  `{"result":{"mode":"off"}}`,
			},
		}
		got, err := executeIMReadCommand(t, caller, []string{"dws", "chat"}, newChatCommand, "message", "list-all")
		if err != nil {
			t.Fatal(err)
		}
		var result map[string]any
		if err := json.Unmarshal([]byte(got), &result); err != nil {
			t.Fatal(err)
		}
		messages := result["result"].(map[string]any)["messages"].([]any)
		for index, want := range []string{"allowed text", encrypted, "keep existing text"} {
			if message := messages[index].(map[string]any); message["content"] != want {
				t.Fatalf("messages[%d] = %#v, want content %q", index, message, want)
			}
		}
		if result["decryptCandidateCount"] != float64(2) || result["decryptAllowedCount"] != float64(1) || result["decryptedCount"] != float64(1) ||
			result["decryptFailedCount"] != float64(1) || result["partial"] != true {
			t.Fatalf("unexpected decrypt ledger: %s", got)
		}
	})

	t.Run("single page falls back to group conversation identity", func(t *testing.T) {
		SetChatCryptoClient(newCryptoClient())
		caller := &imReadResultCaller{responses: map[string]string{
			"search_messages_by_time_range": payload,
			"get_message_crypto_policy":     `{"result":{"mode":"required"}}`,
			"batch_ding_decrypt_messages":   `{"result":{"items":[{"messageId":"msg-1","status":"success","plaintextContent":"明文","keyVersion":2}]}}`,
		}}
		got, err := executeIMReadCommand(t, caller, []string{"dws", "chat"}, newChatCommand, "message", "list-all")
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(caller.calls, []imReadResultCall{
			{productID: "chat", toolName: "search_messages_by_time_range"},
			{productID: "im", toolName: "get_message_crypto_policy"},
			{productID: "im", toolName: "batch_ding_decrypt_messages"},
		}) {
			t.Fatalf("calls = %#v", caller.calls)
		}
		items, _ := caller.args["items"].([]map[string]any)
		if len(items) != 1 || items[0]["messageId"] != "msg-1" || items[0]["conversationId"] != "cid" {
			t.Fatalf("batch decrypt items = %#v, want the group conversation identity fallback", caller.args)
		}
		var result map[string]any
		if err := json.Unmarshal([]byte(got), &result); err != nil {
			t.Fatalf("decode command output: %v\noutput: %s", err, got)
		}
		first := firstGroupedChatMessage(result)
		if first["content"] != "明文" || first["contentDecrypted"] != true || first["dingKeyVersion"] != float64(2) {
			t.Fatalf("decrypted grouped message = %#v", first)
		}
		if result["decryptCandidateCount"] != float64(1) || result["decryptAllowedCount"] != float64(1) ||
			result["decryptedCount"] != float64(1) || result["decryptFailedCount"] != float64(0) {
			t.Fatalf("decrypt ledger = %#v", result)
		}
		if result["partial"] == true {
			t.Fatalf("fully decrypted output must not be partial: %#v", result)
		}
	})

	t.Run("page all decrypts aggregated conversations", func(t *testing.T) {
		SetChatCryptoClient(newCryptoClient())
		caller := &imReadResultCaller{responses: map[string]string{
			"search_messages_by_time_range": payload,
			"get_message_crypto_policy":     `{"result":{"mode":"required"}}`,
			"batch_ding_decrypt_messages":   `{"result":{"items":[{"messageId":"msg-1","status":"success","plaintextContent":"明文"}]}}`,
		}}
		got, err := executeIMReadCommand(t, caller, []string{"dws", "chat"}, newChatCommand, "message", "list-all", "--page-all")
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(caller.calls, []imReadResultCall{
			{productID: "chat", toolName: "search_messages_by_time_range"},
			{productID: "im", toolName: "get_message_crypto_policy"},
			{productID: "im", toolName: "batch_ding_decrypt_messages"},
		}) {
			t.Fatalf("calls = %#v", caller.calls)
		}
		var result map[string]any
		if err := json.Unmarshal([]byte(got), &result); err != nil {
			t.Fatalf("decode command output: %v\noutput: %s", err, got)
		}
		first := firstGroupedChatMessage(result)
		if first["content"] != "明文" || first["contentDecrypted"] != true {
			t.Fatalf("decrypted aggregated message = %#v", first)
		}
		if result["decryptCandidateCount"] != float64(1) || result["decryptedCount"] != float64(1) {
			t.Fatalf("decrypt ledger = %#v", result)
		}
		paging, ok := result["paging"].(map[string]any)
		if !ok || paging["pages"] != float64(1) {
			t.Fatalf("paging = %#v", result["paging"])
		}
	})

	t.Run("policy off keeps ciphertext and marks partial", func(t *testing.T) {
		SetChatCryptoClient(newCryptoClient())
		caller := &imReadResultCaller{responses: map[string]string{
			"search_messages_by_time_range": payload,
			"get_message_crypto_policy":     `{"result":{"mode":"off","reason":"org_crypto_disabled"}}`,
		}}
		got, err := executeIMReadCommand(t, caller, []string{"dws", "chat"}, newChatCommand, "message", "list-all")
		if err != nil {
			t.Fatal(err)
		}
		if len(caller.calls) != 2 {
			t.Fatalf("calls = %#v, want search plus policy only", caller.calls)
		}
		var result map[string]any
		if err := json.Unmarshal([]byte(got), &result); err != nil {
			t.Fatalf("decode command output: %v\noutput: %s", err, got)
		}
		first := firstGroupedChatMessage(result)
		if first["content"] != encrypted || first["contentDecrypted"] == true {
			t.Fatalf("policy-off message = %#v", first)
		}
		if result["decryptFailedCount"] != float64(1) || result["partial"] != true {
			t.Fatalf("policy-off ledger = %#v", result)
		}
	})
}

func TestCrossPlatformCoverageChatMessageListDefaultsTimeAndOlderDirection(t *testing.T) {
	payload := `{"result":{"messages":[],"hasMore":false}}`
	caller := &imReadResultCaller{responses: map[string]string{"list_conversation_message_v2": payload}}
	loc := shanghaiLocation()

	before := time.Now().In(loc)
	_, err := executeIMReadCommand(t, caller, []string{"dws", "chat"}, newChatCommand,
		"message", "list", "--group", "cid-1", "--limit", "50")
	after := time.Now().In(loc)
	if err != nil {
		t.Fatalf("chat message list returned error: %v", err)
	}
	if len(caller.calls) != 1 || caller.calls[0] != (imReadResultCall{productID: "chat", toolName: "list_conversation_message_v2"}) {
		t.Fatalf("calls = %#v, want chat/list_conversation_message_v2", caller.calls)
	}
	if got := caller.args["forward"]; got != false {
		t.Fatalf("forward = %#v, want false when --time is omitted", got)
	}
	timeRaw, ok := caller.args["time"].(string)
	if !ok || strings.TrimSpace(timeRaw) == "" {
		t.Fatalf("time arg = %#v, want generated current time", caller.args["time"])
	}
	gotTime, err := time.ParseInLocation("2006-01-02 15:04:05", timeRaw, loc)
	if err != nil {
		t.Fatalf("parse generated time %q: %v", timeRaw, err)
	}
	if gotTime.Before(before.Add(-time.Second)) || gotTime.After(after.Add(time.Second)) {
		t.Fatalf("time = %s, want between %s and %s", gotTime, before, after)
	}
}

func TestCrossPlatformCoverageChatMessageSearchProjectsStableFieldsAndPreservesLegacy(t *testing.T) {
	payload := `{
		"result": {
			"conversationMessagesList": [{
				"openConversationId": "cid-1",
				"title": "项目群",
				"messages": [{"openMessageId":"msg-search-1","messageId":"legacy-conflict","content":{"richText":"发布计划"},"createTime":201}]
			}],
			"nextCursor": "cursor-2"
		}
	}`
	caller := &imReadResultCaller{responses: map[string]string{"search_messages_by_keyword": payload}}

	got, err := executeIMReadCommand(t, caller, []string{"dws", "chat"}, newChatCommand,
		"message", "search", "--query", "发布计划",
		"--start", "2026-07-01T00:00:00+08:00", "--end", "2026-07-10T00:00:00+08:00")
	if err != nil {
		t.Fatalf("chat message search returned error: %v", err)
	}
	if len(caller.calls) != 1 || caller.calls[0] != (imReadResultCall{productID: "chat", toolName: "search_messages_by_keyword"}) {
		t.Fatalf("calls = %#v, want chat/search_messages_by_keyword", caller.calls)
	}
	var result map[string]any
	if err := json.Unmarshal([]byte(got), &result); err != nil {
		t.Fatalf("decode command output: %v\noutput: %s", err, got)
	}
	if _, exists := result["contractVersion"]; exists {
		t.Fatalf("typed search added an out-of-scope contract envelope: %#v", result)
	}
	messages, ok := result["messages"].([]any)
	if !ok || len(messages) != 1 {
		t.Fatalf("messages = %#v", result["messages"])
	}
	message, ok := messages[0].(map[string]any)
	if !ok || message["messageId"] != "msg-search-1" || message["openMessageId"] != "msg-search-1" ||
		message["conversationId"] != "cid-1" || message["text"] != "发布计划" {
		t.Fatalf("projected search message = %#v", messages[0])
	}
	if _, ok := message["content"].(map[string]any); !ok {
		t.Fatalf("legacy content not preserved: %#v", message)
	}
	legacy, ok := result["result"].(map[string]any)
	if !ok {
		t.Fatalf("legacy result envelope missing: %#v", result["result"])
	}
	legacyGroups, ok := legacy["conversationMessagesList"].([]any)
	if !ok || len(legacyGroups) != 1 {
		t.Fatalf("legacy result.conversationMessagesList = %#v", legacy["conversationMessagesList"])
	}
	nestedMessages, ok := legacyGroups[0].(map[string]any)["messages"].([]any)
	if !ok || len(nestedMessages) != 1 || !reflect.DeepEqual(nestedMessages[0], message) {
		t.Fatalf("nested search messages = %#v, want projected top-level message %#v", nestedMessages, message)
	}
	if legacy["nextCursor"] != "cursor-2" {
		t.Fatalf("legacy result.nextCursor = %#v", legacy["nextCursor"])
	}
}

func TestCrossPlatformCoverageChatAtomicMessageReadsProjectExistingCollections(t *testing.T) {
	tests := []struct {
		name     string
		serverID string
		toolName string
		args     []string
		payload  string
		message  func(map[string]any) map[string]any
	}{
		{
			name:     "direct list",
			serverID: "chat",
			toolName: "list_individual_chat_message",
			args:     []string{"message", "list-direct", "--user", "user-1", "--time", "2026-07-14 00:00:00"},
			payload:  `{"result":{"messages":[{"openMessageId":"msg-1","openConversationId":"cid-1","content":{"text":"正文"},"msgType":"text","legacy":"keep"}]}}`,
			message: func(payload map[string]any) map[string]any {
				return payload["result"].(map[string]any)["messages"].([]any)[0].(map[string]any)
			},
		},
		{
			name:     "all messages",
			serverID: "chat",
			toolName: "search_messages_by_time_range",
			args:     []string{"message", "list-all"},
			payload:  `{"result":{"conversationMessagesList":[{"openConversationId":"cid-1","title":"项目群","messages":[{"openMessageId":"msg-1","content":{"text":"正文"},"msgType":"text","legacy":"keep"}]}],"hasMore":false}}`,
			message:  firstGroupedChatMessage,
		},
		{
			name:     "messages by sender",
			serverID: "chat",
			toolName: "search_messages_by_sender",
			args:     []string{"message", "list-by-sender", "--sender-user-id", "user-1"},
			payload:  `{"result":{"conversationMessagesList":[{"openConversationId":"cid-1","messages":[{"openMessageId":"msg-1","content":{"text":"正文"},"msgType":"text","legacy":"keep"}]}],"hasMore":false}}`,
			message:  firstGroupedChatMessage,
		},
		{
			name:     "mentions",
			serverID: "chat",
			toolName: "search_at_me_message",
			args:     []string{"message", "list-mentions"},
			payload:  `{"result":{"conversationMessagesList":[{"openConversationId":"cid-1","messages":[{"openMessageId":"msg-1","content":{"text":"正文"},"msgType":"text","legacy":"keep"}]}],"hasMore":false}}`,
			message:  firstGroupedChatMessage,
		},
		{
			name:     "focused messages",
			serverID: "chat",
			toolName: "list_special_focus_messages",
			args:     []string{"message", "list-focused"},
			payload:  `{"result":{"messages":[{"openMessageId":"msg-1","openConversationId":"cid-1","content":{"text":"正文"},"msgType":"text","legacy":"keep"}],"hasMore":false}}`,
			message: func(payload map[string]any) map[string]any {
				return payload["result"].(map[string]any)["messages"].([]any)[0].(map[string]any)
			},
		},
		{
			name:     "advanced search",
			serverID: "im",
			toolName: "search_messages",
			args:     []string{"message", "search-advanced", "--query", "正文"},
			payload:  `{"result":{"conversationMessagesList":[{"openConversationId":"cid-1","messages":[{"openMessageId":"msg-1","content":{"text":"正文"},"msgType":"text","legacy":"keep"}]}],"hasMore":false}}`,
			message:  firstGroupedChatMessage,
		},
		{
			name:     "messages by ids",
			serverID: "im",
			toolName: "list_messages_by_ids",
			args:     []string{"message", "list-by-ids", "--msg-ids", "msg-1"},
			payload:  `{"result":[{"openMessageId":"msg-1","openConversationId":"cid-1","content":{"text":"正文"},"msgType":"text","legacy":"keep"}]}`,
			message: func(payload map[string]any) map[string]any {
				return payload["result"].([]any)[0].(map[string]any)
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			caller := &imReadResultCaller{responses: map[string]string{tt.toolName: tt.payload}}
			got, err := executeIMReadCommand(t, caller, []string{"dws", "chat"}, newChatCommand, tt.args...)
			if err != nil {
				t.Fatal(err)
			}
			if len(caller.calls) != 1 || caller.calls[0] != (imReadResultCall{productID: tt.serverID, toolName: tt.toolName}) {
				t.Fatalf("calls = %#v, want %s/%s", caller.calls, tt.serverID, tt.toolName)
			}
			var payload map[string]any
			if err := json.Unmarshal([]byte(got), &payload); err != nil {
				t.Fatalf("decode command output: %v\noutput: %s", err, got)
			}
			if _, exists := payload["messages"]; exists {
				t.Fatalf("atomic command added a redundant top-level messages collection: %#v", payload)
			}
			message := tt.message(payload)
			if message["messageId"] != "msg-1" || message["openMessageId"] != "msg-1" ||
				message["conversationId"] != "cid-1" || message["text"] != "正文" || message["legacy"] != "keep" {
				t.Fatalf("projected message = %#v", message)
			}
		})
	}
}

func firstGroupedChatMessage(payload map[string]any) map[string]any {
	result := payload["result"].(map[string]any)
	group := result["conversationMessagesList"].([]any)[0].(map[string]any)
	return group["messages"].([]any)[0].(map[string]any)
}

func TestCrossPlatformCoverageChatMessageProjectionHandlesSupportedAndUnsupportedShapes(t *testing.T) {
	payload := map[string]any{
		"messages": []map[string]any{{
			"messageId": "canonical-top", "text": "top text",
		}},
		"conversationMessagesList": []map[string]any{{
			"openConversationId": "group-cid",
			"title":              "group title",
			"singleChat":         true,
			"messages": []map[string]any{{
				"messageId": "canonical-group", "text": "group text",
				"conversationTitle": "message title", "singleChat": false,
			}},
		}},
		"result": []map[string]any{{
			"openMessageId": "legacy-result", "content": "result text",
		}},
	}

	projected := projectExistingChatMessageCollections(payload)
	top := projected["messages"].([]any)[0].(map[string]any)
	if top["openMessageId"] != "canonical-top" || top["content"] != "top text" {
		t.Fatalf("canonical-only top message = %#v", top)
	}
	group := projected["conversationMessagesList"].([]any)[0].(map[string]any)
	grouped := group["messages"].([]any)[0].(map[string]any)
	if grouped["openConversationId"] != "group-cid" || grouped["conversationTitle"] != "message title" ||
		grouped["singleChat"] != false || grouped["openMessageId"] != "canonical-group" ||
		grouped["content"] != "group text" {
		t.Fatalf("group-context message = %#v", grouped)
	}
	result := projected["result"].([]any)[0].(map[string]any)
	if result["messageId"] != "legacy-result" || result["text"] != "result text" {
		t.Fatalf("typed result messages = %#v", result)
	}

	for name, value := range map[string]any{
		"scalar": "unchanged",
		"mixed":  []any{map[string]any{"messageId": "ok"}, "not-a-message"},
	} {
		t.Run(name, func(t *testing.T) {
			if got := projectChatMessageItems(value, nil); !reflect.DeepEqual(got, value) {
				t.Fatalf("message items = %#v, want %#v", got, value)
			}
			if got := projectChatConversationMessageGroups(value); !reflect.DeepEqual(got, value) {
				t.Fatalf("conversation groups = %#v, want %#v", got, value)
			}
		})
	}
}

func TestCrossPlatformCoverageChatAtomicQuerySendStatusProjectsWorkflow(t *testing.T) {
	const payload = `{"result":{"taskId":"task-1","openMessageId":"msg-1","openConversationId":"cid-1","status":"SUCCESS"},"traceId":"trace-1"}`
	caller := &imReadResultCaller{responses: map[string]string{"query_message_send_status": payload}}

	got, err := executeIMReadCommand(t, caller, []string{"dws", "chat"}, newChatCommand,
		"message", "query-send-status", "--open-task-id", "task-1")
	if err != nil {
		t.Fatal(err)
	}
	var result map[string]any
	if err := json.Unmarshal([]byte(got), &result); err != nil {
		t.Fatalf("decode command output: %v\noutput: %s", err, got)
	}
	if result["traceId"] != "trace-1" || result["readyForMessageActions"] != true || result["openTaskId"] != "task-1" {
		t.Fatalf("projected send status = %#v", result)
	}
	messageRef, _ := result["messageRef"].(map[string]any)
	if messageRef["openMessageId"] != "msg-1" || messageRef["openConversationId"] != "cid-1" {
		t.Fatalf("messageRef = %#v", messageRef)
	}
	nextActions, _ := result["nextActions"].([]any)
	if len(nextActions) != 3 {
		t.Fatalf("nextActions = %#v", result["nextActions"])
	}
	raw, _ := result["result"].(map[string]any)
	if raw["status"] != "SUCCESS" || raw["taskId"] != "task-1" {
		t.Fatalf("raw send status was not preserved: %#v", raw)
	}
}

func TestCrossPlatformCoverageChatMessageScopedSearchProjectsStableFields(t *testing.T) {
	payload := `{
		"result": {
			"conversationMessagesList": [{
				"openConversationId": "cid-1",
				"messages": [{"openMessageId":"msg-scoped-1","content":{"text":"范围内消息"}}]
			}],
			"hasMore": false
		}
	}`
	caller := &imReadResultCaller{responses: map[string]string{
		"get_conversation_info":      `{}`,
		"search_messages_by_keyword": payload,
	}}

	got, err := executeIMReadCommand(t, caller, []string{"dws", "chat"}, newChatCommand,
		"message", "search", "--query", "范围内消息", "--group", "cid-1",
		"--start", "2026-07-01T00:00:00+08:00", "--end", "2026-07-10T00:00:00+08:00")
	if err != nil {
		t.Fatalf("scoped chat message search returned error: %v", err)
	}
	wantCalls := []imReadResultCall{
		{productID: "chat", toolName: "get_conversation_info"},
		{productID: "chat", toolName: "search_messages_by_keyword"},
	}
	if !reflect.DeepEqual(caller.calls, wantCalls) {
		t.Fatalf("calls = %#v, want %#v", caller.calls, wantCalls)
	}

	var result map[string]any
	if err := json.Unmarshal([]byte(got), &result); err != nil {
		t.Fatalf("decode command output: %v\noutput: %s", err, got)
	}
	messages, ok := result["messages"].([]any)
	if !ok || len(messages) != 1 {
		t.Fatalf("messages = %#v", result["messages"])
	}
	message, _ := messages[0].(map[string]any)
	if message["messageId"] != "msg-scoped-1" || message["openMessageId"] != "msg-scoped-1" ||
		message["conversationId"] != "cid-1" || message["text"] != "范围内消息" {
		t.Fatalf("projected scoped message = %#v", message)
	}
	scope, _ := result["scope"].(map[string]any)
	if scope["targetsValidated"] != true || scope["resultsWithinScope"] != true || scope["sourceComplete"] != true {
		t.Fatalf("scope = %#v", scope)
	}
	legacy, _ := result["result"].(map[string]any)
	if _, ok := legacy["conversationMessagesList"].([]any); !ok {
		t.Fatalf("legacy result envelope missing: %#v", legacy)
	}
}

func TestCrossPlatformCoverageChatMessageScopedSearchRejectsUnverifiableResults(t *testing.T) {
	payload := `{
		"result": {
			"conversationMessagesList": [{
				"messages": [{"openMessageId":"msg-unverified","content":{"text":"范围未知消息"}}]
			}],
			"hasMore": false
		}
	}`
	caller := &imReadResultCaller{responses: map[string]string{
		"get_conversation_info":      `{}`,
		"search_messages_by_keyword": payload,
	}}

	_, err := executeIMReadCommand(t, caller, []string{"dws", "chat"}, newChatCommand,
		"message", "search", "--query", "范围未知消息", "--group", "cid-1",
		"--start", "2026-07-01T00:00:00+08:00", "--end", "2026-07-10T00:00:00+08:00")
	if err == nil || !strings.Contains(err.Error(), "conversationId") {
		t.Fatalf("scoped search error = %v", err)
	}
}

func TestCrossPlatformCoverageChatMessageListPreservesNonJSONResponse(t *testing.T) {
	const payload = "upstream temporarily returned plain text"
	caller := &imReadResultCaller{responses: map[string]string{"list_conversation_message_v2": payload}}

	got, err := executeIMReadCommand(t, caller, []string{"dws", "chat"}, newChatCommand,
		"message", "list", "--group", "cid-1", "--time", "2026-07-14 00:00:00")
	if err != nil {
		t.Fatalf("chat message list returned error: %v", err)
	}
	if got != payload+"\n" {
		t.Fatalf("command output = %q, want raw payload", got)
	}
}

func TestCrossPlatformCoverageChatMessageReadsRejectEmptyToolResults(t *testing.T) {
	tests := []struct {
		name     string
		toolName string
		caller   *imReadResultCaller
		args     []string
	}{
		{
			name:     "list empty text",
			toolName: "list_conversation_message_v2",
			caller: &imReadResultCaller{responses: map[string]string{
				"list_conversation_message_v2": "  \n ",
			}},
			args: []string{"message", "list", "--group", "cid-1", "--time", "2026-07-14 00:00:00"},
		},
		{
			name:     "search without text content",
			toolName: "search_messages_by_keyword",
			caller: &imReadResultCaller{results: map[string]*edition.ToolResult{
				"search_messages_by_keyword": {Content: []edition.ContentBlock{{Type: "image"}}},
			}},
			args: []string{"message", "search", "--query", "发布计划",
				"--start", "2026-07-01T00:00:00+08:00", "--end", "2026-07-10T00:00:00+08:00"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := executeIMReadCommand(t, tc.caller, []string{"dws", "chat"}, newChatCommand, tc.args...)
			if err == nil {
				t.Fatalf("%s unexpectedly succeeded with output %q", tc.toolName, got)
			}
			if got != "" {
				t.Fatalf("%s output = %q, want no success payload", tc.toolName, got)
			}
			var apiErr *apperrors.Error
			if !errors.As(err, &apiErr) || apiErr.Reason != "empty_tool_response" ||
				apiErr.Operation != "chat/"+tc.toolName || !apiErr.RetryableSet || !apiErr.Retryable {
				t.Fatalf("%s error = %#v", tc.toolName, err)
			}
		})
	}
}

func TestCrossPlatformCoverageChatMessageListPreservesTopLevelMessageFields(t *testing.T) {
	payload := `{
		"messages": [{
			"openMessageId": "msg-top-1",
			"content": {"text": "顶层正文"},
			"msgType": "text",
			"sender": {"name": "张三", "department": "研发"},
			"senderName": "张三",
			"quotedMessage": {
				"msgType": "image",
				"content": {"mediaId": "media-1", "caption": "原图说明"},
				"extension": {"source": "legacy-quote"}
			},
			"forwarded": [{
				"openMessageId": "forward-1",
				"content": {"text": "转发正文"},
				"extension": {"source": "legacy-forward"}
			}],
			"reactions": [{
				"emoji": "like",
				"count": 2,
				"extension": {"source": "legacy-reaction"}
			}],
			"extensionField": {"source": "legacy"}
		}, {
			"messageId": "msg-top-2",
			"text": "稳定正文"
		}],
		"count": 99,
		"partial": true,
		"failedCount": 1,
		"failures": [{"stage":"legacy","error":"legacy failure"}],
		"hasMore": false
	}`
	caller := &imReadResultCaller{responses: map[string]string{"list_conversation_message_v2": payload}}

	got, err := executeIMReadCommand(t, caller, []string{"dws", "chat"}, newChatCommand,
		"message", "list", "--group", "cid-1", "--time", "2026-07-14 00:00:00")
	if err != nil {
		t.Fatalf("chat message list returned error: %v", err)
	}
	var result map[string]any
	if err := json.Unmarshal([]byte(got), &result); err != nil {
		t.Fatalf("decode command output: %v\noutput: %s", err, got)
	}
	messages, ok := result["messages"].([]any)
	if !ok || len(messages) != 2 {
		t.Fatalf("messages = %#v", result["messages"])
	}
	message, ok := messages[0].(map[string]any)
	if !ok {
		t.Fatalf("message = %#v", messages[0])
	}
	if message["messageId"] != "msg-top-1" || message["text"] != "顶层正文" {
		t.Fatalf("stable fields = %#v", message)
	}
	if message["msgType"] != "text" || message["senderName"] != "张三" {
		t.Fatalf("legacy message fields = %#v", message)
	}
	if !reflect.DeepEqual(message["sender"], map[string]any{"name": "张三", "department": "研发"}) {
		t.Fatalf("legacy sender = %#v", message["sender"])
	}
	wantQuoted := map[string]any{
		"msgType":   "image",
		"content":   map[string]any{"mediaId": "media-1", "caption": "原图说明"},
		"extension": map[string]any{"source": "legacy-quote"},
	}
	if !reflect.DeepEqual(message["quotedMessage"], wantQuoted) {
		t.Fatalf("legacy quotedMessage = %#v", message["quotedMessage"])
	}
	wantForwarded := []any{map[string]any{
		"openMessageId": "forward-1",
		"content":       map[string]any{"text": "转发正文"},
		"extension":     map[string]any{"source": "legacy-forward"},
	}}
	if !reflect.DeepEqual(message["forwarded"], wantForwarded) {
		t.Fatalf("legacy forwarded = %#v", message["forwarded"])
	}
	wantReactions := []any{map[string]any{
		"emoji":     "like",
		"count":     float64(2),
		"extension": map[string]any{"source": "legacy-reaction"},
	}}
	if !reflect.DeepEqual(message["reactions"], wantReactions) {
		t.Fatalf("legacy reactions = %#v", message["reactions"])
	}
	if extension, ok := message["extensionField"].(map[string]any); !ok || extension["source"] != "legacy" {
		t.Fatalf("extensionField = %#v", message["extensionField"])
	}
	stableOnly, ok := messages[1].(map[string]any)
	if !ok || stableOnly["openMessageId"] != "msg-top-2" || stableOnly["content"] != "稳定正文" {
		t.Fatalf("legacy aliases from stable fields = %#v", messages[1])
	}
	if result["count"] != float64(99) || result["partial"] != true || result["failedCount"] != float64(1) {
		t.Fatalf("legacy top-level envelope fields = %#v", result)
	}
	if result["contractVersion"] != chatmsg.MessageListContractVersion || result["complete"] != true || result["paginationKnown"] != true || result["stopReason"] != "source_complete" {
		t.Fatalf("single-page contract/pagination ledger = %#v", result)
	}
	failures, ok := result["failures"].([]any)
	if !ok || len(failures) != 1 || failures[0].(map[string]any)["stage"] != "legacy" {
		t.Fatalf("legacy failures = %#v", result["failures"])
	}
}

func TestCrossPlatformCoverageChatMessageListDryRunKeepsPreviewPath(t *testing.T) {
	caller := &imReadResultCaller{dryRun: true}

	got, err := executeIMReadCommand(t, caller, []string{"dws", "chat"}, newChatCommand,
		"message", "list", "--group", "cid-1", "--time", "2026-07-14 00:00:00")
	if err != nil {
		t.Fatalf("chat message list dry-run returned error: %v", err)
	}
	if len(caller.calls) != 0 {
		t.Fatalf("dry-run calls = %#v, want none", caller.calls)
	}
	var preview map[string]any
	if err := json.Unmarshal([]byte(got), &preview); err != nil {
		t.Fatalf("decode dry-run output: %v\noutput: %s", err, got)
	}
	if preview["dry_run"] != true || preview["executed"] != false || preview["tool"] != "list_conversation_message_v2" {
		t.Fatalf("dry-run preview = %#v", preview)
	}

	caller = &imReadResultCaller{dryRun: true}
	got, err = executeIMReadCommand(t, caller, []string{"dws", "chat"}, newChatCommand,
		"message", "list-direct", "--user", "user-1", "--time", "2026-07-14 00:00:00")
	if err != nil {
		t.Fatalf("chat message list-direct dry-run returned error: %v", err)
	}
	if len(caller.calls) != 0 {
		t.Fatalf("list-direct dry-run calls = %#v, want none", caller.calls)
	}
	preview = map[string]any{}
	if err := json.Unmarshal([]byte(got), &preview); err != nil {
		t.Fatalf("decode list-direct dry-run output: %v\noutput: %s", err, got)
	}
	if preview["dry_run"] != true || preview["executed"] != false || preview["tool"] != "list_individual_chat_message" {
		t.Fatalf("list-direct dry-run preview = %#v", preview)
	}

	for _, tt := range []struct {
		name      string
		toolName  string
		arguments []string
	}{
		{name: "im message collection", toolName: "list_messages_by_ids", arguments: []string{"message", "list-by-ids", "--msg-ids", "msg-1"}},
		{name: "im send status", toolName: "query_message_send_status", arguments: []string{"message", "query-send-status", "--open-task-id", "task-1"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			caller := &imReadResultCaller{dryRun: true}
			got, err := executeIMReadCommand(t, caller, []string{"dws", "chat"}, newChatCommand, tt.arguments...)
			if err != nil {
				t.Fatalf("dry-run returned error: %v", err)
			}
			if len(caller.calls) != 0 {
				t.Fatalf("dry-run calls = %#v, want none", caller.calls)
			}
			preview := map[string]any{}
			if err := json.Unmarshal([]byte(got), &preview); err != nil {
				t.Fatalf("decode dry-run output: %v\noutput: %s", err, got)
			}
			if preview["dry_run"] != true || preview["executed"] != false || preview["tool"] != tt.toolName {
				t.Fatalf("dry-run preview = %#v", preview)
			}
		})
	}
}

func TestCrossPlatformCoverageChatMessageListRawPreservesLargeIntegers(t *testing.T) {
	const payload = `{"messages":[{"openMessageId":"msg-1","content":{"text":"正文"},"sequence":9007199254740993}],"hasMore":false}`
	caller := &imReadResultCaller{responses: map[string]string{"list_conversation_message_v2": payload}}

	got, err := executeIMReadCommand(t, caller, []string{"dws", "chat"}, newChatCommand,
		"message", "list", "--group", "cid-1", "--time", "2026-07-14 00:00:00", "--format", "raw")
	if err != nil {
		t.Fatalf("chat message list returned error: %v", err)
	}
	if !bytes.Contains([]byte(got), []byte(`"sequence":9007199254740993`)) {
		t.Fatalf("raw output changed large integer: %s", got)
	}
}

func TestDingMessageListPreservesContent(t *testing.T) {
	payload := `{"result":{"dingMessages":[{"openDingId":"ding-1","status":"READ","content":"升级提醒"}]}}`
	caller := &imReadResultCaller{responses: map[string]string{"list_ding_messages": payload}}

	got, err := executeIMReadCommand(t, caller, []string{"dws", "ding"}, newDingCommand,
		"message", "list", "--type", "ALL")
	if err != nil {
		t.Fatalf("ding message list returned error: %v", err)
	}
	if len(caller.calls) != 1 || caller.calls[0] != (imReadResultCall{productID: "im", toolName: "list_ding_messages"}) {
		t.Fatalf("calls = %#v, want im/list_ding_messages", caller.calls)
	}
	requireSameJSON(t, got, payload)
}

func TestCrossPlatformCoverageAtomicChatListDecryptsQuotedMessage(t *testing.T) {
	const encrypted = "SwzNkAraDE6lUHUNlVT3mjFdbxL6dWvmt77XtjACdpJx9VFibzTbW9KtDbkzGOYP||2||1||1"
	for _, tc := range []struct {
		name            string
		quoteJSON       string
		policy          string
		response        string
		wantText        string
		wantDisplayText string
		wantReason      string
		checkDecrypted  func(t *testing.T, quote map[string]any)
	}{
		{
			name:       "success",
			quoteJSON:  `{"messageId":"quote","content":"` + encrypted + `","extension":"keep this"}`,
			policy:     "required",
			response:   `{"messageId":"quote","plaintextContent":"readable quote","keyVersion":7}`,
			wantText:   "readable quote",
			wantReason: "",
			checkDecrypted: func(t *testing.T, quote map[string]any) {
				if quote["content"] != "readable quote" {
					t.Fatalf("quote content was not decrypted in place: %#v", quote)
				}
			},
		},
		{
			name:            "failed text preserves ciphertext",
			quoteJSON:       `{"messageId":"quote","text":"` + encrypted + `","extension":"keep this"}`,
			policy:          "required",
			response:        `{"messageId":"quote","conversationId":"cid","status":"failed","reason":"bad_key"}`,
			wantText:        encrypted,
			wantDisplayText: "[加密消息，无法解码]",
			wantReason:      "bad_key",
		},
		{
			name:            "disabled text preserves ciphertext",
			quoteJSON:       `{"messageId":"quote","text":"` + encrypted + `","extension":"keep this"}`,
			policy:          "off",
			wantText:        encrypted,
			wantDisplayText: "[加密消息，无法解码]",
			wantReason:      "policy_disabled",
		},
		{
			name:            "disabled content",
			quoteJSON:       `{"messageId":"quote","content":"` + encrypted + `","extension":"keep this"}`,
			policy:          "off",
			wantText:        "[加密消息，无法解码]",
			wantDisplayText: "[加密消息，无法解码]",
			wantReason:      "policy_disabled",
			checkDecrypted: func(t *testing.T, quote map[string]any) {
				if quote["content"] != encrypted {
					t.Fatalf("quote content ciphertext was overwritten: %#v", quote)
				}
			},
		},
		{
			name:       "nested content.text success",
			quoteJSON:  `{"messageId":"quote","content":{"text":"` + encrypted + `"},"extension":"keep this"}`,
			policy:     "required",
			response:   `{"messageId":"quote","conversationId":"cid","plaintextContent":"nested readable"}`,
			wantText:   "nested readable",
			wantReason: "",
			checkDecrypted: func(t *testing.T, quote map[string]any) {
				content, _ := quote["content"].(map[string]any)
				if content["text"] != "nested readable" {
					t.Fatalf("nested quote content.text was not decrypted in place: %#v", quote)
				}
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			testseam.Swap(t, &chatCryptoClient, &messagecrypto.Client{
				Identity: func(context.Context, string) (messagecrypto.Identity, error) {
					return messagecrypto.Identity{CorpID: "corp-1", StaffID: "staff-1"}, nil
				},
				OpenSession: func(context.Context, messagecrypto.SessionOptions) (*messagecrypto.Session, error) {
					return &messagecrypto.Session{Cipher: imReadFakeCipher{}, CorpID: "corp-1", StaffID: "staff-1"}, nil
				},
				BackendReady: func() bool { return true },
				PolicyCache:  messagecrypto.NewPolicyCache(nil),
			})
			caller := &imReadResultCaller{responses: map[string]string{
				"list_conversation_message_v2": `{"result":{"hasMore":false,"messages":[
					{"messageId":"reply","conversationId":"cid","content":"plain reply","quotedMessage":` + tc.quoteJSON + `}
				]}}`,
				"get_message_crypto_policy":   `{"result":{"mode":"` + tc.policy + `"}}`,
				"batch_ding_decrypt_messages": `{"result":{"items":[` + tc.response + `]}}`,
			}}
			got, err := executeIMReadCommand(t, caller, []string{"dws", "chat"}, newChatCommand,
				"message", "list", "--group", "cid", "--time", "2026-07-14 00:00:00")
			if err != nil {
				t.Fatal(err)
			}
			var payload map[string]any
			if err := json.Unmarshal([]byte(got), &payload); err != nil {
				t.Fatal(err)
			}
			if payload["decryptCandidateCount"] != float64(1) {
				t.Fatalf("unexpected decrypt ledger: %#v", payload)
			}
			messages := payload["messages"].([]any)
			parent := messages[0].(map[string]any)
			quote := parent["quotedMessage"].(map[string]any)
			if parent["text"] != "plain reply" || quote["text"] != tc.wantText || quote["extension"] != "keep this" {
				t.Fatalf("unexpected message projection: %#v", parent)
			}
			if tc.wantDisplayText != "" {
				if quote["displayText"] != tc.wantDisplayText {
					t.Fatalf("quote displayText = %#v, want %q (quote=%#v)", quote["displayText"], tc.wantDisplayText, quote)
				}
			} else if _, exists := quote["displayText"]; exists {
				t.Fatalf("unexpected displayText on decrypted quote: %#v", quote)
			}
			if tc.checkDecrypted != nil {
				tc.checkDecrypted(t, quote)
			}
			if tc.wantReason == "" {
				if payload["decryptedCount"] != float64(1) {
					t.Fatalf("quote was not decrypted in place: %#v", payload)
				}
			} else {
				failures := payload["decryptFailures"].([]any)
				failure := failures[0].(map[string]any)
				if payload["partial"] != true || len(failures) != 1 || failure["messageId"] != "quote" ||
					failure["conversationId"] != "cid" || failure["reason"] != tc.wantReason {
					t.Fatalf("unexpected quote failure: %#v", payload)
				}
			}
			if tc.policy == "off" {
				if payload["decryptAllowedCount"] != float64(0) || len(caller.calls) != 2 {
					t.Fatalf("policy did not stop the decrypt call: %#v", caller.calls)
				}
			} else {
				batch := caller.args["items"].([]map[string]any)
				if len(batch) != 1 || batch[0]["conversationId"] != "cid" {
					t.Fatalf("unexpected decrypt batch: %#v", batch)
				}
			}
		})
	}

	t.Run("ambiguous batch result records unmatched failures", func(t *testing.T) {
		testseam.Swap(t, &chatCryptoClient, &messagecrypto.Client{
			Identity: func(context.Context, string) (messagecrypto.Identity, error) {
				return messagecrypto.Identity{CorpID: "corp-1", StaffID: "staff-1"}, nil
			},
			OpenSession: func(context.Context, messagecrypto.SessionOptions) (*messagecrypto.Session, error) {
				return &messagecrypto.Session{Cipher: imReadFakeCipher{}, CorpID: "corp-1", StaffID: "staff-1"}, nil
			},
			BackendReady: func() bool { return true },
			PolicyCache:  messagecrypto.NewPolicyCache(nil),
		})
		caller := &imReadResultCaller{responses: map[string]string{
			"list_conversation_message_v2": `{"result":{"hasMore":false,"messages":[
				{"messageId":"shared","conversationId":"parent-cid","content":"` + encrypted + `",
				 "quotedMessage":{"messageId":"shared","conversationId":"quote-cid","text":"` + encrypted + `"}}
			]}}`,
			"get_message_crypto_policy":   `{"result":{"mode":"required"}}`,
			"batch_ding_decrypt_messages": `{"result":{"items":[{"messageId":"shared","plaintextContent":"ambiguous"}]}}`,
		}}
		got, err := executeIMReadCommand(t, caller, []string{"dws", "chat"}, newChatCommand,
			"message", "list", "--group", "parent-cid", "--time", "2026-07-14 00:00:00")
		if err != nil {
			t.Fatal(err)
		}
		var payload map[string]any
		if err := json.Unmarshal([]byte(got), &payload); err != nil {
			t.Fatal(err)
		}
		if payload["decryptCandidateCount"] != float64(2) || payload["decryptAllowedCount"] != float64(2) ||
			payload["decryptedCount"] != float64(0) || payload["decryptFailedCount"] != float64(2) || payload["partial"] != true {
			t.Fatalf("unexpected ambiguous ledger: %#v", payload)
		}
		failures := payload["decryptFailures"].([]any)
		if len(failures) != 2 {
			t.Fatalf("decryptFailures = %#v", failures)
		}
		for i, wantCID := range []string{"parent-cid", "quote-cid"} {
			f := failures[i].(map[string]any)
			if f["messageId"] != "shared" || f["conversationId"] != wantCID || f["reason"] != chatmsg.ReasonUnmatchedDecryptResult {
				t.Fatalf("failure[%d] = %#v", i, f)
			}
		}
		parent := payload["messages"].([]any)[0].(map[string]any)
		quote := parent["quotedMessage"].(map[string]any)
		if quote["text"] != encrypted || quote["displayText"] != "[加密消息，无法解码]" {
			t.Fatalf("failed quote should preserve ciphertext and expose displayText: %#v", quote)
		}
	})
}

func TestCrossPlatformCoverageChatMessageListBatchLimitExceededClassification(t *testing.T) {
	old := chatCryptoClient
	t.Cleanup(func() { chatCryptoClient = old })

	const encrypted = "SwzNkAraDE6lUHUNlVT3mjFdbxL6dWvmt77XtjACdpJx9VFibzTbW9KtDbkzGOYP||2||1||1"
	SetChatCryptoClient(&messagecrypto.Client{
		Identity: func(context.Context, string) (messagecrypto.Identity, error) {
			return messagecrypto.Identity{CorpID: "corp-1", StaffID: "staff-1"}, nil
		},
		OpenSession: func(context.Context, messagecrypto.SessionOptions) (*messagecrypto.Session, error) {
			return &messagecrypto.Session{Cipher: imReadFakeCipher{}, CorpID: "corp-1", StaffID: "staff-1"}, nil
		},
		BackendReady: func() bool { return true },
		PolicyCache:  messagecrypto.NewPolicyCache(nil),
	})
	limitErr := errors.New(`{"success":false,"errorCode":"CRYPTO_BATCH_LIMIT_EXCEEDED",` +
		`"errorMsg":"批量解密条数超过服务端上限，请按 maxBatchSize 分批提交后重试: actualCount=2, maxBatchSize=1"}`)
	caller := &imReadResultCaller{
		responses: map[string]string{"get_message_crypto_policy": `{"result":{"mode":"required"}}`},
		errors:    map[string]error{"batch_ding_decrypt_messages": limitErr},
	}
	InitDeps(caller)
	ledger := decryptProjectedChatMessagesByPolicy(&cobra.Command{}, []map[string]any{
		{"openMessageId": "msg-1", "openConversationId": "cid", "content": encrypted},
		{"openMessageId": "msg-2", "openConversationId": "cid", "content": encrypted},
	})

	if ledger["decryptFailedCount"] != 2 || ledger["partial"] != true || ledger["decryptedCount"] != 0 {
		t.Fatalf("ledger = %#v", ledger)
	}
	failures, _ := ledger["decryptFailures"].([]map[string]any)
	if len(failures) != 2 || failures[0]["messageId"] != "msg-1" || failures[1]["messageId"] != "msg-2" {
		t.Fatalf("unexpected failures: %#v", failures)
	}
	for _, failure := range failures {
		if failure["reason"] != chatmsg.ReasonBatchDecryptLimitExceeded || failure["actualCount"] != 2 || failure["maxBatchSize"] != 1 {
			t.Fatalf("failure = %#v", failure)
		}
		if hint, _ := failure["hint"].(string); !strings.Contains(hint, "分批") {
			t.Fatalf("failure = %#v", failure)
		}
	}
}
