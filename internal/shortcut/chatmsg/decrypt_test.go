// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.

package chatmsg

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	messagecrypto "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/msgcrypto/message"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/testseam"
)

const decryptTestCiphertext = "QUJDREVGR0hJSktMTU5PUFFSU1RVVldYWVphYmNkZWZnaGlqa2xtbm9wcQ==||2||1||196"
const decryptTestFailingCiphertext = "YTFhMmEzYTRhNWE2YTdhOGFhOWIwYjFiMmIzYjRiNWI2YjdiOGM4YzljOWNkZGVkZg==||2||1||196"

type decryptTestCipher struct {
	decryptByText map[string]string
	errByText     map[string]error
	plain         string
}

func (c *decryptTestCipher) EncryptMessage(_ context.Context, _, _ string, plaintext []byte) ([]byte, error) {
	return plaintext, nil
}

func (c *decryptTestCipher) DecryptMessage(_ context.Context, _, _ string, ciphertext []byte) ([]byte, error) {
	if c.decryptByText != nil {
		if plain, ok := c.decryptByText[string(ciphertext)]; ok {
			return []byte(plain), nil
		}
	}
	if err, ok := c.errByText[string(ciphertext)]; ok {
		return nil, err
	}
	return []byte(c.plain), nil
}

type decryptTestCall struct {
	product string
	tool    string
	params  map[string]any
}

type decryptTestRuntime struct {
	dryRun   bool
	reads    []decryptTestCall
	writes   []decryptTestCall
	read     map[string]any
	write    map[string]any
	readErr  error
	writeErr error
}

func (r *decryptTestRuntime) CallMCPReadData(product, tool string, params map[string]any) (map[string]any, error) {
	r.reads = append(r.reads, decryptTestCall{product: product, tool: tool, params: params})
	if r.readErr != nil {
		return nil, r.readErr
	}
	return r.read, nil
}

func (r *decryptTestRuntime) CallMCPWriteDataStrict(product, tool string, params map[string]any) (map[string]any, error) {
	r.writes = append(r.writes, decryptTestCall{product: product, tool: tool, params: params})
	if r.writeErr != nil {
		return nil, r.writeErr
	}
	return r.write, nil
}

func (r *decryptTestRuntime) DryRun() bool { return r.dryRun }

func newDecryptTestClient(cipher *decryptTestCipher, backendReady bool) *messagecrypto.Client {
	return &messagecrypto.Client{
		Identity: func(context.Context, string) (messagecrypto.Identity, error) {
			return messagecrypto.Identity{CorpID: "corp-1", StaffID: "staff-1"}, nil
		},
		OpenSession: func(context.Context, messagecrypto.SessionOptions) (*messagecrypto.Session, error) {
			return &messagecrypto.Session{Cipher: cipher, CorpID: "corp-1", StaffID: "staff-1", Close: func() error { return nil }}, nil
		},
		BackendReady: func() bool { return backendReady },
		PolicyCache:  messagecrypto.NewPolicyCache(time.Now),
	}
}

var decryptTestPolicyRead = map[string]any{"result": map[string]any{
	"mode":                messagecrypto.ModeRequired,
	"provider":            "safechat",
	"keyServer":           "https://keys.example.test",
	"allowedRedirectHost": "auth.example.test",
	"staffIdTransform":    "raw",
	"ttlSeconds":          int64(60),
	"reason":              "admin_enabled",
}}

func swapDecryptTestClient(t *testing.T, client *messagecrypto.Client) {
	t.Helper()
	testseam.Swap(t, &messageDecryptClient, client)
}

func TestDecryptChatMessageItemsShouldReturnNilWhenDecryptSkipped(t *testing.T) {
	swapDecryptTestClient(t, newDecryptTestClient(&decryptTestCipher{plain: "plain"}, true))
	items := []map[string]any{{"openMessageId": "m1", "content": decryptTestCiphertext}}

	if got := DecryptChatMessageItems(context.Background(), &decryptTestRuntime{dryRun: true}, items); got != nil {
		t.Fatalf("dry-run ledger = %#v, want nil", got)
	}
	var nilRuntime messagecrypto.Runtime
	if got := DecryptChatMessageItems(context.Background(), nilRuntime, items); got != nil {
		t.Fatalf("nil runtime ledger = %#v, want nil", got)
	}
	swapDecryptTestClient(t, newDecryptTestClient(&decryptTestCipher{plain: "plain"}, false))
	if got := DecryptChatMessageItems(context.Background(), &decryptTestRuntime{}, items); got != nil {
		t.Fatalf("backend-not-ready ledger = %#v, want nil", got)
	}
}

func TestDecryptChatMessageItemsShouldReturnZeroLedgerWithoutCandidates(t *testing.T) {
	swapDecryptTestClient(t, newDecryptTestClient(&decryptTestCipher{plain: "plain"}, true))
	rt := &decryptTestRuntime{}

	got := DecryptChatMessageItems(context.Background(), rt, []map[string]any{
		{"openMessageId": "m1", "openConversationId": "cid-1", "content": "plain hello"},
	})
	if got == nil {
		t.Fatal("ledger = nil, want zero-value ledger")
	}
	for key, want := range map[string]int{
		"decryptCandidateCount": 0,
		"decryptAllowedCount":   0,
		"decryptedCount":        0,
		"decryptFailedCount":    0,
	} {
		if got[key] != want {
			t.Fatalf("ledger[%s] = %v, want %d", key, got[key], want)
		}
	}
	if _, ok := got["decryptFailures"]; ok {
		t.Fatalf("ledger has decryptFailures: %#v", got)
	}
	if _, ok := got["partial"]; ok {
		t.Fatalf("ledger has partial: %#v", got)
	}
	if len(rt.reads) != 0 || len(rt.writes) != 0 {
		t.Fatalf("MCP calls = %d reads/%d writes, want none", len(rt.reads), len(rt.writes))
	}
}

func TestDecryptChatMessageItemsShouldRewriteDecryptedItems(t *testing.T) {
	swapDecryptTestClient(t, newDecryptTestClient(&decryptTestCipher{plain: "ding-cipher"}, true))
	rt := &decryptTestRuntime{read: decryptTestPolicyRead, write: map[string]any{"result": map[string]any{"items": []any{
		map[string]any{"messageId": "m1", "conversationId": "cid-1", "status": "success", "plaintextContent": "秘密内容", "keyVersion": 3},
	}}}}
	item := map[string]any{"openMessageId": "m1", "openConversationId": "cid-1", "content": decryptTestCiphertext}

	got := DecryptChatMessageItems(context.Background(), rt, []map[string]any{item})
	if got == nil {
		t.Fatal("ledger = nil")
	}
	if item["content"] != "秘密内容" || item["contentDecrypted"] != true || item["cryptoLayer"] != "ding+safechat" {
		t.Fatalf("item = %#v", item)
	}
	if item["dingKeyVersion"] != 3 {
		t.Fatalf("dingKeyVersion = %v, want 3", item["dingKeyVersion"])
	}
	for key, want := range map[string]int{
		"decryptCandidateCount": 1,
		"decryptAllowedCount":   1,
		"decryptedCount":        1,
		"decryptFailedCount":    0,
	} {
		if got[key] != want {
			t.Fatalf("ledger[%s] = %v, want %d", key, got[key], want)
		}
	}
	if _, ok := got["partial"]; ok {
		t.Fatalf("ledger has partial: %#v", got)
	}
	if len(rt.writes) != 1 || rt.writes[0].product != "im" || rt.writes[0].tool != "batch_ding_decrypt_messages" {
		t.Fatalf("writes = %#v", rt.writes)
	}
}

func TestDecryptChatMessageItemsShouldRecordFailedItemsWithoutBreakingCommand(t *testing.T) {
	swapDecryptTestClient(t, newDecryptTestClient(&decryptTestCipher{plain: "ding-cipher"}, true))
	rt := &decryptTestRuntime{read: decryptTestPolicyRead, write: map[string]any{"result": map[string]any{"items": []any{
		map[string]any{"messageId": "m1", "conversationId": "cid-1", "status": "failed", "reason": "bad_key"},
		map[string]any{"messageId": "m2", "conversationId": "cid-1", "status": "success", "plaintextContent": " "},
	}}}}
	item1 := map[string]any{"openMessageId": "m1", "openConversationId": "cid-1", "content": decryptTestCiphertext}
	item2 := map[string]any{"openMessageId": "m2", "openConversationId": "cid-1", "content": decryptTestCiphertext}
	item3 := map[string]any{"openMessageId": "m3", "openConversationId": "cid-1", "content": "明文"}

	got := DecryptChatMessageItems(context.Background(), rt, []map[string]any{item1, item2, item3})
	if got == nil {
		t.Fatal("ledger = nil")
	}
	if got["decryptedCount"] != 0 || got["decryptFailedCount"] != 2 || got["partial"] != true {
		t.Fatalf("ledger = %#v", got)
	}
	failures, ok := got["decryptFailures"].([]map[string]any)
	if !ok || len(failures) != 2 {
		t.Fatalf("decryptFailures = %#v", got["decryptFailures"])
	}
	if failures[0]["messageId"] != "m1" || failures[0]["reason"] != "bad_key" || failures[0]["stage"] != "message-decrypt" || failures[0]["conversationId"] != "cid-1" {
		t.Fatalf("failure[0] = %#v", failures[0])
	}
	if failures[1]["messageId"] != "m2" || failures[1]["reason"] != "empty_plaintext" {
		t.Fatalf("failure[1] = %#v", failures[1])
	}
	if item3["content"] != "明文" {
		t.Fatalf("plaintext item rewritten: %#v", item3)
	}
	if item2["contentDecrypted"] == true {
		t.Fatalf("failed item marked decrypted: %#v", item2)
	}
}

func TestDecryptChatMessageItemsShouldRecordPolicyDisabled(t *testing.T) {
	swapDecryptTestClient(t, newDecryptTestClient(&decryptTestCipher{plain: "ding-cipher"}, true))
	rt := &decryptTestRuntime{read: map[string]any{"result": map[string]any{
		"mode":       messagecrypto.ModeOff,
		"ttlSeconds": int64(60),
		"reason":     "org_crypto_disabled",
	}}}
	item := map[string]any{"openMessageId": "m1", "openConversationId": "cid-1", "content": decryptTestCiphertext}

	got := DecryptChatMessageItems(context.Background(), rt, []map[string]any{item})
	if got == nil {
		t.Fatal("ledger = nil")
	}
	if got["decryptCandidateCount"] != 1 || got["decryptAllowedCount"] != 0 || got["decryptFailedCount"] != 1 || got["partial"] != true {
		t.Fatalf("ledger = %#v", got)
	}
	failures, ok := got["decryptFailures"].([]map[string]any)
	if !ok || len(failures) != 1 || failures[0]["reason"] != "org_crypto_disabled" || failures[0]["messageId"] != "m1" {
		t.Fatalf("decryptFailures = %#v", got["decryptFailures"])
	}
	if failures[0]["hint"] != messagecrypto.CryptoDisabledGuidance {
		t.Fatalf("fallback hint = %#v", failures[0])
	}
	if item["contentDecrypted"] == true {
		t.Fatalf("ciphertext must be kept when policy disabled: %#v", item)
	}
	if len(rt.writes) != 0 {
		t.Fatalf("batch decrypt must not run when policy disabled: %#v", rt.writes)
	}
}

func TestDecryptChatMessageItemsShouldRecordPolicyError(t *testing.T) {
	swapDecryptTestClient(t, newDecryptTestClient(&decryptTestCipher{plain: "ding-cipher"}, true))
	rt := &decryptTestRuntime{readErr: context.DeadlineExceeded}
	item := map[string]any{"openMessageId": "m1", "openConversationId": "cid-1", "content": decryptTestCiphertext}

	got := DecryptChatMessageItems(context.Background(), rt, []map[string]any{item})
	if got == nil {
		t.Fatal("ledger = nil")
	}
	if got["decryptAllowedCount"] != 0 || got["decryptFailedCount"] != 1 || got["partial"] != true {
		t.Fatalf("ledger = %#v", got)
	}
	failures, ok := got["decryptFailures"].([]map[string]any)
	if !ok || len(failures) != 1 || failures[0]["reason"] != ReasonPolicyQueryFailed {
		t.Fatalf("decryptFailures = %#v", got["decryptFailures"])
	}
	if _, has := failures[0]["hint"]; has {
		t.Fatalf("policy query failure must not carry onboarding hint: %#v", failures[0])
	}
}

func TestDecryptChatMessageItemsShouldFallbackWhenPolicyOffWithoutReason(t *testing.T) {
	swapDecryptTestClient(t, newDecryptTestClient(&decryptTestCipher{plain: "ding-cipher"}, true))
	rt := &decryptTestRuntime{read: map[string]any{"result": map[string]any{
		"mode": messagecrypto.ModeOff,
	}}}
	item := map[string]any{"openMessageId": "m1", "openConversationId": "cid-1", "content": decryptTestCiphertext}

	got := DecryptChatMessageItems(context.Background(), rt, []map[string]any{item})
	failures, _ := got["decryptFailures"].([]map[string]any)
	if len(failures) != 1 || failures[0]["reason"] != ReasonPolicyDisabled {
		t.Fatalf("decryptFailures = %#v", got["decryptFailures"])
	}
}

func TestDecryptPolicyFailureReasonShouldKeepServerReasonAndSplitQueryError(t *testing.T) {
	if got := DecryptPolicyFailureReason(messagecrypto.PolicyDecision{}, context.DeadlineExceeded); got != ReasonPolicyQueryFailed {
		t.Fatalf("query error reason = %q", got)
	}
	decision := messagecrypto.PolicyDecision{Policy: messagecrypto.Policy{Mode: messagecrypto.ModeOff, Reason: "crypto_disabled_by_switch"}}
	if got := DecryptPolicyFailureReason(decision, nil); got != "crypto_disabled_by_switch" {
		t.Fatalf("policy reason = %q", got)
	}
	if got := DecryptPolicyFailureReason(messagecrypto.PolicyDecision{}, nil); got != ReasonPolicyDisabled {
		t.Fatalf("fallback reason = %q", got)
	}
}

func TestDecryptChatMessageItemsShouldRecordOverallBatchError(t *testing.T) {
	swapDecryptTestClient(t, newDecryptTestClient(&decryptTestCipher{plain: "ding-cipher"}, true))
	rt := &decryptTestRuntime{read: decryptTestPolicyRead, writeErr: context.Canceled}
	item := map[string]any{"openMessageId": "m1", "openConversationId": "cid-1", "content": decryptTestCiphertext}

	got := DecryptChatMessageItems(context.Background(), rt, []map[string]any{item})
	if got == nil {
		t.Fatal("ledger = nil")
	}
	if got["decryptCandidateCount"] != 1 || got["decryptAllowedCount"] != 1 || got["decryptedCount"] != 0 || got["decryptFailedCount"] != 1 || got["partial"] != true {
		t.Fatalf("ledger = %#v", got)
	}
	failures, ok := got["decryptFailures"].([]map[string]any)
	if !ok || len(failures) != 1 {
		t.Fatalf("decryptFailures = %#v", got["decryptFailures"])
	}
	if failures[0]["stage"] != "message-decrypt" || failures[0]["reason"] != ReasonBatchDecryptFailed {
		t.Fatalf("failure = %#v", failures[0])
	}
	if failures[0]["messageId"] != "m1" || failures[0]["conversationId"] != "cid-1" {
		t.Fatalf("batch failure must stay attributable to its message: %#v", failures[0])
	}
	if item["contentDecrypted"] == true {
		t.Fatalf("ciphertext must be kept on batch error: %#v", item)
	}
}

func TestCrossPlatformCoverageChatDecryptRecordsPolicyQueryFailure(t *testing.T) {
	swapDecryptTestClient(t, newDecryptTestClient(&decryptTestCipher{plain: "ding-cipher"}, true))
	rt := &decryptTestRuntime{readErr: context.DeadlineExceeded}
	item := map[string]any{"openMessageId": "m1", "openConversationId": "cid-1", "content": decryptTestCiphertext}

	got := DecryptChatMessageItems(context.Background(), rt, []map[string]any{item})
	if got == nil {
		t.Fatal("ledger = nil")
	}
	if got["decryptAllowedCount"] != 0 || got["decryptFailedCount"] != 1 || got["partial"] != true {
		t.Fatalf("ledger = %#v", got)
	}
	failures, ok := got["decryptFailures"].([]map[string]any)
	if !ok || len(failures) != 1 || failures[0]["reason"] != ReasonPolicyQueryFailed {
		t.Fatalf("decryptFailures = %#v", got["decryptFailures"])
	}
	if _, has := failures[0]["hint"]; has {
		t.Fatalf("policy query failure must not carry onboarding hint: %#v", failures[0])
	}
	if item["contentDecrypted"] == true {
		t.Fatalf("ciphertext must be kept on policy query failure: %#v", item)
	}
	if len(rt.writes) != 0 {
		t.Fatalf("batch decrypt must not run when policy query fails: %#v", rt.writes)
	}
}

func TestCrossPlatformCoverageChatDecryptRecordsOverallBatchFailure(t *testing.T) {
	swapDecryptTestClient(t, newDecryptTestClient(&decryptTestCipher{plain: "ding-cipher"}, true))
	rt := &decryptTestRuntime{read: decryptTestPolicyRead, writeErr: context.Canceled}
	item := map[string]any{"openMessageId": "m1", "openConversationId": "cid-1", "content": decryptTestCiphertext}

	got := DecryptChatMessageItems(context.Background(), rt, []map[string]any{item})
	if got == nil {
		t.Fatal("ledger = nil")
	}
	if got["decryptCandidateCount"] != 1 || got["decryptAllowedCount"] != 1 || got["decryptedCount"] != 0 || got["decryptFailedCount"] != 1 || got["partial"] != true {
		t.Fatalf("ledger = %#v", got)
	}
	failures, ok := got["decryptFailures"].([]map[string]any)
	if !ok || len(failures) != 1 {
		t.Fatalf("decryptFailures = %#v", got["decryptFailures"])
	}
	if failures[0]["stage"] != "message-decrypt" || failures[0]["reason"] != ReasonBatchDecryptFailed {
		t.Fatalf("failure = %#v", failures[0])
	}
	if failures[0]["messageId"] != "m1" || failures[0]["conversationId"] != "cid-1" {
		t.Fatalf("batch failure must stay attributable to its message: %#v", failures[0])
	}
	if item["contentDecrypted"] == true {
		t.Fatalf("ciphertext must be kept on batch error: %#v", item)
	}
}

func TestDecryptChatMessageItemsShouldReusePolicyCacheAcrossItems(t *testing.T) {
	swapDecryptTestClient(t, newDecryptTestClient(&decryptTestCipher{plain: "ding-cipher"}, true))
	rt := &decryptTestRuntime{read: decryptTestPolicyRead, write: map[string]any{"result": map[string]any{"items": []any{
		map[string]any{"messageId": "m1", "conversationId": "cid-1", "status": "success", "plaintextContent": "一"},
		map[string]any{"messageId": "m2", "conversationId": "cid-1", "status": "success", "plaintextContent": "二"},
	}}}}
	items := []map[string]any{
		{"openMessageId": "m1", "openConversationId": "cid-1", "content": decryptTestCiphertext},
		{"openMessageId": "m2", "openConversationId": "cid-1", "content": decryptTestCiphertext},
	}

	got := DecryptChatMessageItems(context.Background(), rt, items)
	if got == nil || got["decryptedCount"] != 2 {
		t.Fatalf("ledger = %#v", got)
	}
	if len(rt.reads) != 1 {
		t.Fatalf("policy reads = %d, want 1 (PolicyCache reuse)", len(rt.reads))
	}
	if len(rt.writes) != 1 {
		t.Fatalf("batch decrypt calls = %d, want 1", len(rt.writes))
	}
	if wrote, ok := rt.writes[0].params["items"].([]map[string]any); !ok || len(wrote) != 2 {
		t.Fatalf("batch items = %#v", rt.writes[0].params["items"])
	}
}

func TestDecryptChatMessageItemsShouldRewriteTextKeyWhenContentAbsent(t *testing.T) {
	swapDecryptTestClient(t, newDecryptTestClient(&decryptTestCipher{plain: "ding-cipher"}, true))
	rt := &decryptTestRuntime{read: decryptTestPolicyRead, write: map[string]any{"result": map[string]any{"items": []any{
		map[string]any{"messageId": "m1", "conversationId": "cid-1", "status": "success", "plaintextContent": "明文内容", "keyVersion": 1},
	}}}}
	item := map[string]any{"openMessageId": "m1", "openConversationId": "cid-1", "text": decryptTestCiphertext}

	got := DecryptChatMessageItems(context.Background(), rt, []map[string]any{item})
	if got == nil || got["decryptedCount"] != 1 {
		t.Fatalf("ledger = %#v", got)
	}
	if item["text"] != "明文内容" || item["contentDecrypted"] != true {
		t.Fatalf("item = %#v", item)
	}
	if _, ok := item["content"]; ok {
		t.Fatalf("rewrite must land on the ciphertext's own key: %#v", item)
	}
}

func TestSetMessageDecryptClientShouldFallbackToDefaultOnNil(t *testing.T) {
	swapDecryptTestClient(t, newDecryptTestClient(&decryptTestCipher{plain: "plain"}, true))
	SetMessageDecryptClient(nil)
	if messageDecryptClient.BackendReady() {
		t.Fatal("nil injection should fall back to default backend-less client")
	}
	if got := DecryptChatMessageItems(context.Background(), &decryptTestRuntime{}, []map[string]any{
		{"openMessageId": "m1", "content": decryptTestCiphertext},
	}); got != nil {
		t.Fatalf("ledger = %#v, want nil", got)
	}
}

func TestMergeDecryptLedgerShouldAccumulateCountersAndKeepPartial(t *testing.T) {
	payload := map[string]any{
		"decryptCandidateCount": 1,
		"decryptAllowedCount":   1,
		"decryptedCount":        0,
		"decryptFailedCount":    1,
		"decryptFailures":       []map[string]any{{"messageId": "f0"}},
		"partial":               true,
	}
	MergeDecryptLedger(payload, map[string]any{
		"decryptCandidateCount": 2,
		"decryptAllowedCount":   1,
		"decryptedCount":        2,
		"decryptFailedCount":    1,
		"decryptFailures":       []map[string]any{{"messageId": "f1"}},
		"partial":               false,
	})
	for key, want := range map[string]int{
		"decryptCandidateCount": 3,
		"decryptAllowedCount":   2,
		"decryptedCount":        2,
		"decryptFailedCount":    2,
	} {
		if payload[key] != want {
			t.Fatalf("payload[%s] = %v, want %d", key, payload[key], want)
		}
	}
	failures, ok := payload["decryptFailures"].([]map[string]any)
	if !ok || len(failures) != 2 || failures[0]["messageId"] != "f0" || failures[1]["messageId"] != "f1" {
		t.Fatalf("decryptFailures = %#v", payload["decryptFailures"])
	}
	if payload["partial"] != true {
		t.Fatalf("partial = %v, want true (or-merge)", payload["partial"])
	}

	untouched := map[string]any{"decryptedCount": 1}
	MergeDecryptLedger(untouched, nil)
	if untouched["decryptedCount"] != 1 || len(untouched) != 1 {
		t.Fatalf("nil ledger mutated payload: %#v", untouched)
	}
}

func TestDecryptChatMessageItemsShouldSkipCandidatesWithoutMessageID(t *testing.T) {
	swapDecryptTestClient(t, newDecryptTestClient(&decryptTestCipher{plain: "plain"}, true))
	rt := &decryptTestRuntime{}
	items := []map[string]any{
		{"content": decryptTestCiphertext},
		{"openMessageId": nil, "content": decryptTestCiphertext},
		{"openMessageId": "   ", "content": decryptTestCiphertext},
	}

	got := DecryptChatMessageItems(context.Background(), rt, items)
	if got == nil {
		t.Fatal("ledger = nil")
	}
	if got["decryptCandidateCount"] != 0 || got["decryptAllowedCount"] != 0 || got["decryptFailedCount"] != 0 {
		t.Fatalf("ledger = %#v, want zero candidates", got)
	}
	if _, ok := got["partial"]; ok {
		t.Fatalf("ledger has partial: %#v", got)
	}
	for i, item := range items {
		if item["content"] != decryptTestCiphertext {
			t.Fatalf("items[%d] rewritten: %#v", i, item)
		}
	}
	if len(rt.reads) != 0 || len(rt.writes) != 0 {
		t.Fatalf("MCP calls = %d reads/%d writes, want none", len(rt.reads), len(rt.writes))
	}
}

func TestDecryptChatMessageItemsShouldNormalizeNilConversationID(t *testing.T) {
	swapDecryptTestClient(t, newDecryptTestClient(&decryptTestCipher{plain: "ding-cipher"}, true))
	rt := &decryptTestRuntime{read: decryptTestPolicyRead, write: map[string]any{"result": map[string]any{"items": []any{
		map[string]any{"messageId": "m1", "status": "success", "plaintextContent": "明文"},
	}}}}
	item := map[string]any{"openMessageId": "m1", "content": decryptTestCiphertext}

	got := DecryptChatMessageItems(context.Background(), rt, []map[string]any{item})
	if got == nil || got["decryptedCount"] != 1 {
		t.Fatalf("ledger = %#v, want decryptedCount 1", got)
	}
	wrote, ok := rt.writes[0].params["items"].([]map[string]any)
	if !ok || len(wrote) != 1 {
		t.Fatalf("batch items = %#v", rt.writes[0].params["items"])
	}
	if wrote[0]["conversationId"] != "" {
		t.Fatalf("batch conversationId = %#v, want \"\" (nil normalized)", wrote[0]["conversationId"])
	}
	if item["content"] != "明文" || item["contentDecrypted"] != true {
		t.Fatalf("item = %#v", item)
	}
}

func TestDecryptChatMessageItemsShouldIgnoreResponsesWithoutDecryptCandidate(t *testing.T) {
	swapDecryptTestClient(t, newDecryptTestClient(&decryptTestCipher{plain: "ding-cipher"}, true))
	rt := &decryptTestRuntime{read: decryptTestPolicyRead, write: map[string]any{"result": map[string]any{"items": []any{
		map[string]any{"messageId": "m1", "conversationId": "cid-1", "status": "success", "plaintextContent": "一"},
		map[string]any{"messageId": "m2", "conversationId": "cid-1", "status": "success", "plaintextContent": "二"},
	}}}}
	items := []map[string]any{
		{"openMessageId": "m1", "openConversationId": "cid-1", "content": decryptTestCiphertext},
		{"openMessageId": "m2", "openConversationId": "cid-1"},
	}

	got := DecryptChatMessageItems(context.Background(), rt, items)
	if got == nil || got["decryptedCount"] != 1 {
		t.Fatalf("ledger = %#v, want decryptedCount 1", got)
	}
	if items[0]["content"] != "一" || items[0]["contentDecrypted"] != true {
		t.Fatalf("candidate item = %#v", items[0])
	}
	if _, ok := items[1]["content"]; ok || items[1]["contentDecrypted"] == true {
		t.Fatalf("non-candidate item rewritten: %#v", items[1])
	}
}

func TestDecryptChatMessageItemsShouldMatchConversationAndMessageIDs(t *testing.T) {
	swapDecryptTestClient(t, newDecryptTestClient(&decryptTestCipher{plain: "ding-cipher"}, true))
	rt := &decryptTestRuntime{read: decryptTestPolicyRead, write: map[string]any{"result": map[string]any{"items": []any{
		map[string]any{"messageId": "shared", "conversationId": "cid-1", "status": "success", "plaintextContent": "会话一明文"},
		map[string]any{"messageId": "shared", "conversationId": "cid-2", "status": "success", "plaintextContent": "会话二明文"},
	}}}}
	items := []map[string]any{
		{"openMessageId": "shared", "openConversationId": "cid-1", "content": decryptTestCiphertext},
		{"openMessageId": "shared", "openConversationId": "cid-2", "text": decryptTestCiphertext},
	}

	got := DecryptChatMessageItems(context.Background(), rt, items)
	if got == nil || got["decryptedCount"] != 2 || got["decryptFailedCount"] != 0 {
		t.Fatalf("ledger = %#v, want two successful decryptions", got)
	}
	if items[0]["content"] != "会话一明文" || items[0]["contentDecrypted"] != true {
		t.Fatalf("first conversation item = %#v", items[0])
	}
	if items[1]["text"] != "会话二明文" || items[1]["contentDecrypted"] != true {
		t.Fatalf("second conversation item = %#v", items[1])
	}
}

func TestDecryptChatMessageItemsShouldRecordCipherFailuresFromBatchResult(t *testing.T) {
	swapDecryptTestClient(t, newDecryptTestClient(&decryptTestCipher{
		decryptByText: map[string]string{decryptTestCiphertext: "一"},
		errByText:     map[string]error{decryptTestFailingCiphertext: context.DeadlineExceeded},
	}, true))
	rt := &decryptTestRuntime{read: decryptTestPolicyRead, write: map[string]any{"result": map[string]any{"items": []any{
		map[string]any{"messageId": "m1", "conversationId": "cid-1", "status": "success", "plaintextContent": "一"},
	}}}}
	item1 := map[string]any{"openMessageId": "m1", "openConversationId": "cid-1", "content": decryptTestCiphertext}
	item2 := map[string]any{"openMessageId": "m2", "openConversationId": "cid-1", "content": decryptTestFailingCiphertext}

	got := DecryptChatMessageItems(context.Background(), rt, []map[string]any{item1, item2})
	if got == nil {
		t.Fatal("ledger = nil")
	}
	if got["decryptedCount"] != 1 || got["decryptFailedCount"] != 1 || got["partial"] != true {
		t.Fatalf("ledger = %#v", got)
	}
	failures, ok := got["decryptFailures"].([]map[string]any)
	if !ok || len(failures) != 1 {
		t.Fatalf("decryptFailures = %#v", got["decryptFailures"])
	}
	if failures[0]["messageId"] != "m2" || failures[0]["reason"] != "safechat_decrypt_failed" || failures[0]["conversationId"] != "cid-1" {
		t.Fatalf("failure = %#v", failures[0])
	}
	if item2["content"] != decryptTestFailingCiphertext || item2["contentDecrypted"] == true {
		t.Fatalf("failed item rewritten: %#v", item2)
	}
	if item1["content"] != "一" {
		t.Fatalf("success item not rewritten: %#v", item1)
	}
}

func TestDecryptChatMessageItemsShouldSkipItemsWithoutContentOrTextKey(t *testing.T) {
	swapDecryptTestClient(t, newDecryptTestClient(&decryptTestCipher{plain: "plain"}, true))
	rt := &decryptTestRuntime{}

	got := DecryptChatMessageItems(context.Background(), rt, []map[string]any{
		{"openMessageId": "m1", "openConversationId": "cid-1"},
	})
	if got == nil {
		t.Fatal("ledger = nil")
	}
	if got["decryptCandidateCount"] != 0 || got["decryptAllowedCount"] != 0 || got["decryptFailedCount"] != 0 {
		t.Fatalf("ledger = %#v, want zero candidates", got)
	}
	if _, ok := got["partial"]; ok {
		t.Fatalf("ledger has partial: %#v", got)
	}
	if len(rt.reads) != 0 || len(rt.writes) != 0 {
		t.Fatalf("MCP calls = %d reads/%d writes, want none", len(rt.reads), len(rt.writes))
	}
}

func TestMergeDecryptLedgerShouldSkipNonIntegerCounters(t *testing.T) {
	payload := map[string]any{"decryptedCount": 1}
	MergeDecryptLedger(payload, map[string]any{
		"decryptCandidateCount": "2",
		"decryptAllowedCount":   int64(5),
		"decryptedCount":        3,
	})
	if _, ok := payload["decryptCandidateCount"]; ok {
		t.Fatalf("string counter materialized in payload: %#v", payload)
	}
	if _, ok := payload["decryptAllowedCount"]; ok {
		t.Fatalf("int64 counter materialized in payload: %#v", payload)
	}
	if payload["decryptedCount"] != 4 {
		t.Fatalf("decryptedCount = %v, want 4", payload["decryptedCount"])
	}
}

// firstNonEmptyDecryptReason is only called from decryptFailure, whose second
// argument is the non-empty "decrypt_failed" literal, so the all-blank return
// is defensively unreachable through production inputs; call it directly here.
func TestFirstNonEmptyDecryptReasonShouldReturnEmptyWhenAllBlank(t *testing.T) {
	if got := firstNonEmptyDecryptReason("", "   "); got != "" {
		t.Fatalf("firstNonEmptyDecryptReason = %q, want empty", got)
	}
	if got := firstNonEmptyDecryptReason("", "  x ", "y"); got != "x" {
		t.Fatalf("firstNonEmptyDecryptReason = %q, want x", got)
	}
}

func TestCrossPlatformCoverageDecryptQuotedMessages(t *testing.T) {
	for _, tc := range []struct {
		alias, field, policyMode, status, wantText, wantReason string
		duplicate, explicitConversation                        bool
	}{
		{"quotedMessage", "text", "required", "success", "plain quote", "", true, false},
		{"replyMessage", "content", "required", "success", "plain quote", "", false, true},
		{"quoted", "text", "required", "failed", "[加密消息，无法解码]", "bad_key", false, false},
		{"replyToMessage", "content", "off", "", "[加密消息，无法解码]", ReasonPolicyDisabled, false, false},
	} {
		t.Run(tc.alias, func(t *testing.T) {
			swapDecryptTestClient(t, newDecryptTestClient(&decryptTestCipher{plain: "ding"}, true))
			conversationID := "parent-cid"
			quote := map[string]any{
				"messageId": "quoted-id", tc.field: decryptTestCiphertext,
				"quotedMessage": map[string]any{"messageId": "nested", "text": decryptTestCiphertext},
			}
			if tc.explicitConversation {
				conversationID = "quote-cid"
				quote["conversationId"] = conversationID
			}
			parent := map[string]any{"conversationId": "parent-cid", "text": "plain reply", tc.alias: quote}
			items := []map[string]any{parent}
			top := map[string]any{"messageId": "quoted-id", "conversationId": conversationID, "content": decryptTestCiphertext}
			if tc.duplicate {
				items = append(items, top)
				quote["content"] = "alternate body"
			}
			rt := &decryptTestRuntime{
				read: map[string]any{"result": map[string]any{"mode": tc.policyMode}},
				write: map[string]any{"result": map[string]any{"items": []any{
					map[string]any{"messageId": "quoted-id", "conversationId": conversationID,
						"status": tc.status, "plaintextContent": "plain quote", "reason": "bad_key"},
				}}},
			}
			ledger := DecryptChatMessageItems(context.Background(), rt, items)
			if ledger["decryptCandidateCount"] != 1 || len(rt.reads) != 1 ||
				rt.reads[0].params["openConversationId"] != conversationID {
				t.Fatalf("ledger = %#v, policy calls = %#v", ledger, rt.reads)
			}
			if tc.policyMode == "off" {
				if len(rt.writes) != 0 || ledger["decryptAllowedCount"] != 0 {
					t.Fatalf("disabled policy submitted a candidate: %#v, %#v", ledger, rt.writes)
				}
			} else {
				if len(rt.writes) != 1 {
					t.Fatalf("decrypt calls = %#v", rt.writes)
				}
				batch := rt.writes[0].params["items"].([]map[string]any)
				if len(batch) != 1 || batch[0]["conversationId"] != conversationID {
					t.Fatalf("decrypt calls = %#v", rt.writes)
				}
			}
			if tc.wantReason == "" {
				if ledger["decryptedCount"] != 1 || quote[tc.field] != tc.wantText {
					t.Fatalf("decryption ledger = %#v, quote = %#v", ledger, quote)
				}
				if tc.duplicate && (top["content"] != tc.wantText || quote["content"] != "alternate body") {
					t.Fatalf("decryption did not update both original fields: top=%#v quote=%#v", top, quote)
				}
			} else {
				failures, _ := ledger["decryptFailures"].([]map[string]any)
				if len(failures) != 1 || failures[0]["messageId"] != "quoted-id" ||
					failures[0]["conversationId"] != conversationID || failures[0]["reason"] != tc.wantReason ||
					ledger["partial"] != true || quote[tc.field] != decryptTestCiphertext {
					t.Fatalf("failure ledger = %#v, quote = %#v", ledger, quote)
				}
			}
			if got := QuotedMessage(parent)["text"]; got != tc.wantText {
				t.Fatalf("projected quote text = %q, want %q", got, tc.wantText)
			}
			if got := quote["quotedMessage"].(map[string]any)["text"]; got != decryptTestCiphertext {
				t.Fatalf("nested quote was decrypted: %q", got)
			}
		})
	}
}

func TestCrossPlatformCoverageDecryptQuoteKeepsConversationScopesSeparate(t *testing.T) {
	swapDecryptTestClient(t, newDecryptTestClient(&decryptTestCipher{plain: "ding"}, true))
	quote := map[string]any{"messageId": "shared", "conversationId": "quote-cid", "content": decryptTestCiphertext}
	parent := map[string]any{
		"messageId": "shared", "conversationId": "parent-cid", "content": decryptTestCiphertext,
		"quotedMessage": quote,
	}
	rt := &decryptTestRuntime{read: decryptTestPolicyRead, write: map[string]any{"result": map[string]any{"items": []any{
		map[string]any{"messageId": "shared", "conversationId": "parent-cid", "plaintextContent": "parent text"},
		map[string]any{"messageId": "shared", "conversationId": "quote-cid", "plaintextContent": "quote text"},
		map[string]any{"messageId": "shared", "plaintextContent": "ambiguous text"},
	}}}}
	ledger := DecryptChatMessageItems(context.Background(), rt, []map[string]any{parent})
	if ledger["decryptCandidateCount"] != 2 || ledger["decryptedCount"] != 2 {
		t.Fatalf("unexpected decrypt ledger: %#v", ledger)
	}
	if parent["content"] != "parent text" || quote["content"] != "quote text" {
		t.Fatalf("unexpected plaintext: parent=%#v quote=%#v", parent["content"], quote["content"])
	}
}

func TestCrossPlatformCoverageDecryptNestedQuotedCiphertext(t *testing.T) {
	t.Run("decrypts nested quote content.text in place", func(t *testing.T) {
		swapDecryptTestClient(t, newDecryptTestClient(&decryptTestCipher{plain: "ding"}, true))
		nested := map[string]any{"text": decryptTestCiphertext}
		quote := map[string]any{"messageId": "nested-quote", "content": nested}
		parent := map[string]any{"messageId": "parent", "conversationId": "cid-nested", "text": "reply", "quotedMessage": quote}
		rt := &decryptTestRuntime{read: decryptTestPolicyRead, write: map[string]any{"result": map[string]any{"items": []any{
			map[string]any{"messageId": "nested-quote", "conversationId": "cid-nested", "plaintextContent": "nested plain"},
		}}}}

		ledger := DecryptChatMessageItems(context.Background(), rt, []map[string]any{parent})
		if ledger["decryptCandidateCount"] != 1 || ledger["decryptAllowedCount"] != 1 || ledger["decryptedCount"] != 1 || ledger["decryptFailedCount"] != 0 {
			t.Fatalf("unexpected ledger: %#v", ledger)
		}
		if nested["text"] != "nested plain" || quote["contentDecrypted"] != true {
			t.Fatalf("nested quote not rewritten in place: %#v", quote)
		}
		if got := QuotedMessage(parent)["text"]; got != "nested plain" {
			t.Fatalf("projected nested quote text = %q, want nested plain", got)
		}
	})

	t.Run("policy disabled records failure for nested quote ciphertext", func(t *testing.T) {
		swapDecryptTestClient(t, newDecryptTestClient(&decryptTestCipher{plain: "ding"}, true))
		nested := map[string]any{"richText": decryptTestCiphertext}
		quote := map[string]any{"messageId": "nested-quote", "content": nested}
		parent := map[string]any{"messageId": "parent", "conversationId": "cid-nested", "text": "reply", "quotedMessage": quote}
		rt := &decryptTestRuntime{read: map[string]any{"result": map[string]any{"mode": "off"}}}

		ledger := DecryptChatMessageItems(context.Background(), rt, []map[string]any{parent})
		if ledger["decryptCandidateCount"] != 1 || ledger["decryptAllowedCount"] != 0 || ledger["decryptFailedCount"] != 1 || ledger["partial"] != true {
			t.Fatalf("unexpected ledger: %#v", ledger)
		}
		if len(rt.writes) != 0 || nested["richText"] != decryptTestCiphertext {
			t.Fatalf("disabled policy should not decrypt nested quote: writes=%#v quote=%#v", rt.writes, quote)
		}
		if got := QuotedMessage(parent)["text"]; got != "[加密消息，无法解码]" {
			t.Fatalf("projected nested quote text = %q, want placeholder", got)
		}
	})
}

func TestCrossPlatformCoverageDecryptRecordsUnmatchedAmbiguousResultAsFailure(t *testing.T) {
	swapDecryptTestClient(t, newDecryptTestClient(&decryptTestCipher{plain: "ding"}, true))
	quote := map[string]any{"messageId": "shared", "conversationId": "quote-cid", "content": decryptTestCiphertext}
	parent := map[string]any{
		"messageId": "shared", "conversationId": "parent-cid", "content": decryptTestCiphertext,
		"quotedMessage": quote,
	}
	rt := &decryptTestRuntime{read: decryptTestPolicyRead, write: map[string]any{"result": map[string]any{"items": []any{
		map[string]any{"messageId": "shared", "plaintextContent": "ambiguous text"},
		map[string]any{"messageId": "unknown", "conversationId": "other-cid", "plaintextContent": "ignored"},
	}}}}

	ledger := DecryptChatMessageItems(context.Background(), rt, []map[string]any{parent})
	if ledger["decryptCandidateCount"] != 2 || ledger["decryptAllowedCount"] != 2 ||
		ledger["decryptedCount"] != 0 || ledger["decryptFailedCount"] != 2 || ledger["partial"] != true {
		t.Fatalf("unexpected ambiguous ledger: %#v", ledger)
	}
	failures, _ := ledger["decryptFailures"].([]map[string]any)
	if len(failures) != 2 {
		t.Fatalf("decryptFailures = %#v, want 2", failures)
	}
	wantCIDs := []string{"parent-cid", "quote-cid"}
	for i, wantCID := range wantCIDs {
		if failures[i]["messageId"] != "shared" || failures[i]["conversationId"] != wantCID ||
			failures[i]["reason"] != ReasonUnmatchedDecryptResult {
			t.Fatalf("failure[%d] = %#v, want cid=%s reason=%s", i, failures[i], wantCID, ReasonUnmatchedDecryptResult)
		}
	}
	if parent["content"] != decryptTestCiphertext || quote["content"] != decryptTestCiphertext {
		t.Fatalf("ambiguous result must not rewrite ciphertext: parent=%#v quote=%#v", parent["content"], quote["content"])
	}
}

func TestCrossPlatformCoverageDecryptTargetAndApplyEdges(t *testing.T) {
	if HasEncryptedText(map[string]any{"text": "plain"}) {
		t.Fatal("HasEncryptedText returned true for plaintext")
	}
	if !HasEncryptedText(map[string]any{"content": map[string]any{"text": decryptTestCiphertext}}) {
		t.Fatal("HasEncryptedText returned false for nested ciphertext")
	}

	messages := []map[string]any{
		{
			"openMessageId":      "root",
			"openConversationId": "cid-1",
			"content":            decryptTestCiphertext,
			"forwardMessages": []any{
				map[string]any{"openMessageId": "fwd-empty", "openConversationId": "cid-1", "content": decryptTestCiphertext},
				map[string]any{"openMessageId": "fwd-fail", "openConversationId": "cid-1", "content": decryptTestCiphertext},
				map[string]any{"openMessageId": "fwd-no-text", "openConversationId": "cid-1"},
			},
		},
	}
	items, targets := CollectDecryptItems(messages, true)
	if len(items) != 3 {
		t.Fatalf("collected items = %#v, want 3", items)
	}
	if len(targets.Matching("root", "cid-1")) != 1 || len(targets.Matching("root", "")) != 1 || len(targets.Matching("missing", "cid-1")) != 0 {
		t.Fatalf("unexpected Matching results")
	}

	decryptedCount, failures := targets.ApplyBatchDecryptResult(items, messagecrypto.BatchDecryptResult{
		Items: []messagecrypto.BatchDecryptItemResult{
			{MessageID: "root", ConversationID: "cid-1", Status: "success", PlaintextContent: "ok", KeyVersion: 5},
			{MessageID: "fwd-empty", ConversationID: "cid-1", Status: "success", PlaintextContent: "   "},
		},
		Failures: []messagecrypto.BatchDecryptItemResult{
			{MessageID: "fwd-fail", ConversationID: "cid-1", Reason: "safechat_decrypt_failed"},
		},
	})
	if decryptedCount != 1 || len(failures) != 2 {
		t.Fatalf("ApplyBatchDecryptResult = (%d, %#v), want (1, 2 failures)", decryptedCount, failures)
	}
	if messages[0]["dingKeyVersion"] != 5 || failures[0]["reason"] != "empty_plaintext" || failures[1]["reason"] != "safechat_decrypt_failed" {
		t.Fatalf("unexpected rewrite/failures: msg=%#v failures=%#v", messages[0], failures)
	}
}

func TestCrossPlatformCoverageBatchDecryptFailureWithoutServerHint(t *testing.T) {
	item := messagecrypto.BatchDecryptItemResult{
		MessageID: "m1", Reason: ReasonBatchDecryptLimitExceeded, MaxBatchSize: 20,
	}
	if got := BatchDecryptFailureForItemResult(item); got["maxBatchSize"] != 20 || got["errorCode"] != messagecrypto.BatchLimitExceededCode ||
		got["hint"] != "服务端批量解密上限为 20 条，请将单批条数控制在 20 条以内，分批提交后重试。" {
		t.Fatalf("failure = %#v", got)
	}
	item.MaxBatchSize = 0
	failure := BatchDecryptFailureForItemResult(item)
	if _, has := failure["maxBatchSize"]; has || !strings.Contains(failure["hint"].(string), "分批") {
		t.Fatalf("failure = %#v", failure)
	}
}

func TestCrossPlatformCoverageChatDecryptRecordsBatchLimitExceeded(t *testing.T) {
	swapDecryptTestClient(t, newDecryptTestClient(&decryptTestCipher{plain: "ding-cipher"}, true))
	rt := &decryptTestRuntime{read: decryptTestPolicyRead, writeErr: errors.New(
		`{"success":false,"errorCode":"CRYPTO_BATCH_LIMIT_EXCEEDED",` +
			`"errorMsg":"批量解密条数超过服务端上限，请按 maxBatchSize 分批提交后重试: actualCount=1, maxBatchSize=1"}`)}
	item := map[string]any{"openMessageId": "m1", "openConversationId": "cid-1", "content": decryptTestCiphertext}

	got := DecryptChatMessageItems(context.Background(), rt, []map[string]any{item})
	if got == nil {
		t.Fatal("ledger = nil")
	}
	if got["decryptFailedCount"] != 1 || got["partial"] != true || got["decryptedCount"] != 0 {
		t.Fatalf("ledger = %#v", got)
	}
	failures, ok := got["decryptFailures"].([]map[string]any)
	if !ok || len(failures) != 1 || failures[0]["reason"] != ReasonBatchDecryptLimitExceeded {
		t.Fatalf("decryptFailures = %#v", got["decryptFailures"])
	}
	if failures[0]["actualCount"] != 1 || failures[0]["maxBatchSize"] != 1 {
		t.Fatalf("failure = %#v", failures[0])
	}
	if item["contentDecrypted"] == true {
		t.Fatalf("ciphertext must be kept on over-limit rejection: %#v", item)
	}
}
