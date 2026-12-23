// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.

package message

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
)

type fakeRuntime struct {
	dryRun      bool
	reads       []fakeCall
	writes      []fakeCall
	read        map[string]any
	write       map[string]any
	readErr     error
	writeErr    error
	writeErrSeq []error
	writeSeq    []map[string]any
}

type fakeCall struct {
	product string
	tool    string
	params  map[string]any
}

func (r *fakeRuntime) CallMCPReadData(product, tool string, params map[string]any) (map[string]any, error) {
	r.reads = append(r.reads, fakeCall{product: product, tool: tool, params: cloneMap(params)})
	if r.readErr != nil {
		return nil, r.readErr
	}
	return r.read, nil
}

func (r *fakeRuntime) CallMCPWriteDataStrict(product, tool string, params map[string]any) (map[string]any, error) {
	r.writes = append(r.writes, fakeCall{product: product, tool: tool, params: cloneMap(params)})
	if len(r.writeErrSeq) > 0 {
		err := r.writeErrSeq[0]
		r.writeErrSeq = r.writeErrSeq[1:]
		if err != nil {
			return nil, err
		}
		return r.currentWrite(), nil
	}
	if r.writeErr != nil {
		return nil, r.writeErr
	}
	return r.currentWrite(), nil
}

func (r *fakeRuntime) currentWrite() map[string]any {
	if len(r.writeSeq) > 0 {
		write := r.writeSeq[0]
		r.writeSeq = r.writeSeq[1:]
		if write != nil {
			return write
		}
	}
	return r.write
}

func (r *fakeRuntime) DryRun() bool {
	return r.dryRun
}

type fakeCipher struct {
	encryptCorp   string
	encryptStaff  string
	encryptPlain  []byte
	decryptCorp   string
	decryptStaff  string
	decryptText   []byte
	decryptByText map[string]fakeDecrypt
	decryptErr    error
}

type fakeDecrypt struct {
	plain []byte
	err   error
}

func (c *fakeCipher) EncryptMessage(_ context.Context, corpID, staffID string, plaintext []byte) ([]byte, error) {
	c.encryptCorp = corpID
	c.encryptStaff = staffID
	c.encryptPlain = append([]byte(nil), plaintext...)
	return []byte("safe:" + string(plaintext)), nil
}

func (c *fakeCipher) DecryptMessage(_ context.Context, corpID, staffID string, ciphertext []byte) ([]byte, error) {
	c.decryptCorp = corpID
	c.decryptStaff = staffID
	c.decryptText = append([]byte(nil), ciphertext...)
	if c.decryptErr != nil {
		return nil, c.decryptErr
	}
	if c.decryptByText != nil {
		if got, ok := c.decryptByText[string(ciphertext)]; ok {
			return got.plain, got.err
		}
	}
	return []byte("ding-cipher"), nil
}

func TestDefaultClientShouldBePolicyCacheReadyAndBackendDisabled(t *testing.T) {
	client := DefaultClient()
	if client.BackendReady() {
		t.Fatal("default backend should be disabled")
	}
	if client.PolicyCache == nil {
		t.Fatal("default policy cache is nil")
	}
}

func TestPolicyDecisionShouldReusePolicyCacheWithinTTL(t *testing.T) {
	now := time.Unix(100, 0)
	rt := &fakeRuntime{
		read: map[string]any{"result": map[string]any{"mode": ModeOff, "ttlSeconds": 60}},
	}
	client, _ := newTestClient(t)
	client.PolicyCache = NewPolicyCache(func() time.Time { return now })

	if _, err := client.PolicyDecision(context.Background(), rt, testOptions()); err != nil {
		t.Fatal(err)
	}
	if _, err := client.PolicyDecision(context.Background(), rt, testOptions()); err != nil {
		t.Fatal(err)
	}
	if len(rt.reads) != 1 {
		t.Fatalf("policy reads = %d, want 1", len(rt.reads))
	}
}

func TestPolicyDecisionShouldReturnDisabledWhenPolicyModeOff(t *testing.T) {
	rt := &fakeRuntime{read: map[string]any{"success": true}}
	client, _ := newTestClient(t)

	got, err := client.PolicyDecision(context.Background(), rt, testOptions())
	if err != nil {
		t.Fatal(err)
	}
	if got.Enabled || got.Policy.Mode != ModeOff {
		t.Fatalf("decision = %#v", got)
	}
}

func TestPolicyDecisionShouldReturnEnabledWhenPolicyRequiresCrypto(t *testing.T) {
	rt := &fakeRuntime{read: map[string]any{"result": map[string]any{
		"mode":                ModeRequired,
		"provider":            "safechat",
		"keyServer":           "https://keys.example.test",
		"allowedRedirectHost": "auth.example.test",
		"staffIdTransform":    "raw",
		"ttlSeconds":          int64(30),
		"reason":              "admin_enabled",
	}}}
	client, _ := newTestClient(t)

	got, err := client.PolicyDecision(context.Background(), rt, testOptions())
	if err != nil {
		t.Fatal(err)
	}
	if !got.Enabled || got.Policy.TTL != 30*time.Second || got.Policy.Reason != "admin_enabled" {
		t.Fatalf("decision = %#v", got)
	}
}

func TestPolicyDecisionShouldReturnIdentityError(t *testing.T) {
	client, _ := newTestClient(t)
	client.Identity = func(context.Context, string) (Identity, error) {
		return Identity{}, errors.New("identity boom")
	}

	_, err := client.PolicyDecision(context.Background(), &fakeRuntime{}, testOptions())
	if err == nil || !strings.Contains(err.Error(), "identity boom") {
		t.Fatalf("err = %v", err)
	}
}

func TestPolicyDecisionShouldFailWithoutIdentityProvider(t *testing.T) {
	_, err := (&Client{}).PolicyDecision(context.Background(), &fakeRuntime{}, testOptions())
	if err == nil || !strings.Contains(err.Error(), "identity provider") {
		t.Fatalf("err = %v", err)
	}
}

func TestPolicyDecisionShouldReturnPolicyReadError(t *testing.T) {
	client, _ := newTestClient(t)

	_, err := client.PolicyDecision(context.Background(), &fakeRuntime{readErr: errors.New("policy boom")}, testOptions())
	if err == nil || !strings.Contains(err.Error(), "policy boom") {
		t.Fatalf("err = %v", err)
	}
}

func TestPolicyDecisionShouldRejectUnknownPolicyMode(t *testing.T) {
	client, _ := newTestClient(t)

	_, err := client.PolicyDecision(context.Background(), &fakeRuntime{read: map[string]any{"mode": "mystery"}}, testOptions())
	if err == nil || !strings.Contains(err.Error(), "未知 mode") {
		t.Fatalf("err = %v", err)
	}
}

func TestPolicyDecisionShouldKeepOffReasonAndHint(t *testing.T) {
	rt := &fakeRuntime{read: map[string]any{"result": map[string]any{
		"success":      true,
		"mode":         ModeOff,
		"reason":       "org_crypto_disabled",
		"friendlyHint": "当前组织未开通消息解密功能",
	}}}
	client, _ := newTestClient(t)

	got, err := client.PolicyDecision(context.Background(), rt, testOptions())
	if err != nil {
		t.Fatal(err)
	}
	if got.Enabled || got.Policy.Mode != ModeOff || got.Policy.Reason != "org_crypto_disabled" {
		t.Fatalf("decision = %#v", got)
	}
	if got.Policy.FriendlyHint != "当前组织未开通消息解密功能" {
		t.Fatalf("friendlyHint = %q", got.Policy.FriendlyHint)
	}
}

func TestPolicyDisabledHintFallsBackToGuidance(t *testing.T) {
	if got := PolicyDisabledHint("  服务端指引  "); got != "服务端指引" {
		t.Fatalf("server hint = %q", got)
	}
	if got := PolicyDisabledHint(""); got != CryptoDisabledGuidance {
		t.Fatalf("fallback hint = %q", got)
	}
	if got := PolicyDisabledHint("   "); got != CryptoDisabledGuidance {
		t.Fatalf("blank hint = %q", got)
	}
}

func TestPolicyDecisionShouldRejectMissingModeWithPolicyPayload(t *testing.T) {
	client, _ := newTestClient(t)

	for name, read := range map[string]map[string]any{
		"reason_only": {"result": map[string]any{"success": true, "reason": "org_crypto_disabled"}},
		"hint_only":   {"success": true, "friendlyHint": "当前组织未开通消息解密功能"},
		"failure":     {"success": false, "errorCode": "CRYPTO_DISABLED"},
	} {
		_, err := client.PolicyDecision(context.Background(), &fakeRuntime{read: read}, testOptions())
		if err == nil || !strings.Contains(err.Error(), "未知 mode") {
			t.Fatalf("%s: err = %v", name, err)
		}
	}
}

func TestDecryptInboundShouldDecryptSafeChatThenDing(t *testing.T) {
	rt := &fakeRuntime{write: map[string]any{"result": map[string]any{"items": []any{
		map[string]any{"messageId": "manual", "status": "success", "plaintextContent": "hello", "keyVersion": 9},
	}}}}
	client, cipher := newTestClient(t)

	got, err := client.DecryptInbound(context.Background(), rt, Options{Layer: "full", Ciphertext: "safe-cipher"})
	if err != nil {
		t.Fatal(err)
	}
	if got.Plaintext != "hello" || got.DingCiphertext != "ding-cipher" || got.KeyVersion != 9 {
		t.Fatalf("result = %#v", got)
	}
	if string(cipher.decryptText) != "safe-cipher" || len(rt.writes) != 1 {
		t.Fatalf("decryptText=%q writes=%#v", cipher.decryptText, rt.writes)
	}
	if rt.writes[0].tool != "batch_ding_decrypt_messages" {
		t.Fatalf("ding decrypt tool = %q", rt.writes[0].tool)
	}
	items, _ := rt.writes[0].params["items"].([]map[string]any)
	if len(items) != 1 || !reflect.DeepEqual(items[0], map[string]any{"messageId": "manual", "dingCiphertext": "ding-cipher"}) {
		t.Fatalf("ding batch decrypt params = %#v", rt.writes[0].params)
	}
}

func TestDecryptInboundShouldDefaultToFullLayer(t *testing.T) {
	rt := &fakeRuntime{write: map[string]any{"result": map[string]any{"items": []any{
		map[string]any{"messageId": "manual", "status": "success", "plaintextContent": "hello"},
	}}}}
	client, _ := newTestClient(t)

	got, err := client.DecryptInbound(context.Background(), rt, Options{Ciphertext: "safe-cipher"})
	if err != nil {
		t.Fatal(err)
	}
	if got.Layer != "full" || got.Plaintext != "hello" {
		t.Fatalf("result = %#v", got)
	}
}

func TestDecryptInboundShouldCallDingBatchDirectlyForDingLayer(t *testing.T) {
	rt := &fakeRuntime{write: map[string]any{"items": []any{
		map[string]any{"msgId": "manual", "plaintext": "hello-from-ding", "keyVersion": float64(7)},
	}}}
	client, cipher := newTestClient(t)

	got, err := client.DecryptInbound(context.Background(), rt, Options{Layer: "ding", Ciphertext: " ding-cipher-only "})
	if err != nil {
		t.Fatal(err)
	}
	if got.Plaintext != "hello-from-ding" || got.DingCiphertext != "ding-cipher-only" || got.KeyVersion != 7 {
		t.Fatalf("result = %#v", got)
	}
	if cipher.decryptText != nil {
		t.Fatalf("safechat decrypt should not run, decryptText=%q", cipher.decryptText)
	}
	items, _ := rt.writes[0].params["items"].([]map[string]any)
	if len(items) != 1 || !reflect.DeepEqual(items[0], map[string]any{"messageId": "manual", "dingCiphertext": "ding-cipher-only"}) {
		t.Fatalf("ding batch decrypt params = %#v", rt.writes[0].params)
	}
}

func TestDecryptInboundShouldReturnSafeChatPlaintextWhenLayerSafeChat(t *testing.T) {
	rt := &fakeRuntime{}
	client, _ := newTestClient(t)

	got, err := client.DecryptInbound(context.Background(), rt, Options{Layer: "safechat", Ciphertext: "safe-cipher"})
	if err != nil {
		t.Fatal(err)
	}
	if got.Plaintext != "ding-cipher" || got.DingCiphertext != "ding-cipher" {
		t.Fatalf("result = %#v", got)
	}
	if len(rt.writes) != 0 {
		t.Fatalf("writes = %#v", rt.writes)
	}
}

func TestDecryptInboundShouldFailWhenSafeChatSessionMissing(t *testing.T) {
	client, _ := newTestClient(t)
	client.OpenSession = nil

	_, err := client.DecryptInbound(context.Background(), &fakeRuntime{}, Options{Layer: "full", Ciphertext: "safe-cipher"})
	if err == nil || !strings.Contains(err.Error(), "session provider") {
		t.Fatalf("err = %v", err)
	}
}

func TestDecryptInboundShouldFailWhenSafeChatDecryptFails(t *testing.T) {
	client, cipher := newTestClient(t)
	cipher.decryptErr = errors.New("safechat boom")

	_, err := client.DecryptInbound(context.Background(), &fakeRuntime{}, Options{Layer: "full", Ciphertext: "safe-cipher"})
	if err == nil || !strings.Contains(err.Error(), "safechat boom") {
		t.Fatalf("err = %v", err)
	}
}

func TestDecryptInboundShouldFailWhenDingBatchCallFails(t *testing.T) {
	client, _ := newTestClient(t)

	_, err := client.DecryptInbound(context.Background(), &fakeRuntime{writeErr: errors.New("ding boom")}, Options{Layer: "ding", Ciphertext: "ding-cipher"})
	if err == nil || !strings.Contains(err.Error(), "ding boom") {
		t.Fatalf("err = %v", err)
	}
}

func TestDecryptInboundShouldFailWhenDingBatchReturnsNoItems(t *testing.T) {
	client, _ := newTestClient(t)

	_, err := client.DecryptInbound(context.Background(), &fakeRuntime{write: map[string]any{"result": map[string]any{}}}, Options{Layer: "ding", Ciphertext: "ding-cipher"})
	if err == nil || !strings.Contains(err.Error(), "未返回 plaintextContent") {
		t.Fatalf("err = %v", err)
	}
}

func TestDecryptInboundShouldFailWhenDingBatchItemFails(t *testing.T) {
	client, _ := newTestClient(t)
	rt := &fakeRuntime{write: map[string]any{"result": map[string]any{"results": []any{
		map[string]any{"messageId": "manual", "status": "failed", "error": "bad_key"},
	}}}}

	_, err := client.DecryptInbound(context.Background(), rt, Options{Layer: "ding", Ciphertext: "ding-cipher"})
	if err == nil || !strings.Contains(err.Error(), "bad_key") {
		t.Fatalf("err = %v", err)
	}
}

func TestDecryptInboundShouldFailWhenDingBatchPlaintextEmpty(t *testing.T) {
	client, _ := newTestClient(t)
	rt := &fakeRuntime{write: map[string]any{"result": map[string]any{"messages": []any{
		map[string]any{"messageId": "manual", "status": "success", "plaintextContent": "  "},
	}}}}

	_, err := client.DecryptInbound(context.Background(), rt, Options{Layer: "ding", Ciphertext: "ding-cipher"})
	if err == nil || !strings.Contains(err.Error(), "未返回 plaintextContent") {
		t.Fatalf("err = %v", err)
	}
}

func TestDecryptInboundShouldRejectUnknownLayer(t *testing.T) {
	rt := &fakeRuntime{}
	client, _ := newTestClient(t)

	_, err := client.DecryptInbound(context.Background(), rt, Options{Layer: "unknown", Ciphertext: "safe-cipher"})
	if err == nil {
		t.Fatal("expected error")
	}
}

func TestBatchDecryptInboundShouldDecryptSafeChatAndCallDingBatchOnce(t *testing.T) {
	rt := &fakeRuntime{write: map[string]any{"result": map[string]any{"items": []any{
		"ignored",
		map[string]any{"messageId": "m1", "status": "success", "plaintextContent": "hello", "keyVersion": 4},
		map[string]any{"messageId": "m2", "status": "failed", "reason": "bad_key"},
	}}}}
	client, cipher := newTestClient(t)

	got, err := client.BatchDecryptInbound(context.Background(), rt, Options{}, []BatchDecryptItem{
		{MessageID: "m1", ConversationID: "cid", Ciphertext: "safe-1"},
		{MessageID: "m2", ConversationID: "cid", Ciphertext: "safe-2"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(rt.writes) != 1 || rt.writes[0].product != "im" || rt.writes[0].tool != "batch_ding_decrypt_messages" {
		t.Fatalf("writes = %#v", rt.writes)
	}
	if _, ok := rt.writes[0].params["corpId"]; ok {
		t.Fatalf("batch ding decrypt params should not expose corpId: %#v", rt.writes[0].params)
	}
	items, _ := rt.writes[0].params["items"].([]map[string]any)
	if len(items) != 2 || items[0]["dingCiphertext"] != "ding-cipher" || items[1]["messageId"] != "m2" {
		t.Fatalf("batch items = %#v", rt.writes[0].params["items"])
	}
	if len(got.Items) != 2 || got.Items[0].PlaintextContent != "hello" || got.Items[0].KeyVersion != 4 ||
		got.Items[1].Status != "failed" || got.Items[1].Reason != "bad_key" {
		t.Fatalf("result = %#v", got)
	}
	if string(cipher.decryptText) != "safe-2" {
		t.Fatalf("last safechat ciphertext = %q", cipher.decryptText)
	}
}

func TestBatchDecryptInboundShouldReturnEmptyForInvalidItems(t *testing.T) {
	rt := &fakeRuntime{}
	client, _ := newTestClient(t)

	got, err := client.BatchDecryptInbound(context.Background(), rt, Options{}, []BatchDecryptItem{
		{MessageID: " ", Ciphertext: "safe-1"},
		{MessageID: "m1", Ciphertext: " "},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Items) != 0 || len(got.Failures) != 0 || len(rt.writes) != 0 {
		t.Fatalf("result=%#v writes=%#v", got, rt.writes)
	}
}

func TestBatchDecryptInboundShouldDeduplicateAndTrimItems(t *testing.T) {
	rt := &fakeRuntime{write: map[string]any{"result": map[string]any{"items": []any{
		map[string]any{"messageId": "m1", "status": "success", "plaintextContent": "hello"},
	}}}}
	client, cipher := newTestClient(t)
	cipher.decryptByText = map[string]fakeDecrypt{
		"safe-1": {plain: []byte("ding-1")},
	}

	_, err := client.BatchDecryptInbound(context.Background(), rt, Options{}, []BatchDecryptItem{
		{MessageID: " m1 ", ConversationID: " cid ", Ciphertext: " safe-1 "},
		{MessageID: "m1", ConversationID: "cid", Ciphertext: "safe-duplicate"},
	})
	if err != nil {
		t.Fatal(err)
	}
	items, _ := rt.writes[0].params["items"].([]map[string]any)
	if len(items) != 1 || items[0]["messageId"] != "m1" || items[0]["conversationId"] != "cid" || items[0]["dingCiphertext"] != "ding-1" {
		t.Fatalf("batch items = %#v", items)
	}
}

func TestBatchDecryptInboundShouldRecordSafeChatFailuresAndSkipDingWhenAllFail(t *testing.T) {
	rt := &fakeRuntime{}
	client, cipher := newTestClient(t)
	cipher.decryptErr = errors.New("bad safechat")

	got, err := client.BatchDecryptInbound(context.Background(), rt, Options{}, []BatchDecryptItem{
		{MessageID: "m1", ConversationID: "cid", Ciphertext: "safe-1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(rt.writes) != 0 {
		t.Fatalf("writes = %#v", rt.writes)
	}
	if len(got.Failures) != 1 || got.Failures[0].MessageID != "m1" || got.Failures[0].Reason != "safechat_decrypt_failed" {
		t.Fatalf("result = %#v", got)
	}
}

func TestBatchDecryptInboundShouldReturnSessionError(t *testing.T) {
	client, _ := newTestClient(t)
	client.OpenSession = nil

	_, err := client.BatchDecryptInbound(context.Background(), &fakeRuntime{}, Options{}, []BatchDecryptItem{
		{MessageID: "m1", Ciphertext: "safe-1"},
	})
	if err == nil || !strings.Contains(err.Error(), "session provider") {
		t.Fatalf("err = %v", err)
	}
}

func TestBatchDecryptInboundShouldRecordDingBatchCallErrorAsItemFailure(t *testing.T) {
	client, _ := newTestClient(t)

	got, err := client.BatchDecryptInbound(context.Background(), &fakeRuntime{writeErr: errors.New("ding boom")}, Options{}, []BatchDecryptItem{
		{MessageID: "m1", Ciphertext: "safe-1"},
	})
	if err != nil {
		t.Fatalf("chunk failure should stay isolated, err = %v", err)
	}
	if len(got.Items) != 0 || len(got.Failures) != 1 ||
		got.Failures[0].MessageID != "m1" || got.Failures[0].Reason != batchDecryptFailedReason {
		t.Fatalf("result = %#v", got)
	}
}

func TestBatchDecryptInboundShouldSplitBatchesAtTwentyItems(t *testing.T) {
	rt := &fakeRuntime{write: map[string]any{"result": map[string]any{"items": []any{}}}}
	client, _ := newTestClient(t)
	items := make([]BatchDecryptItem, 0, 25)
	for i := 0; i < 25; i++ {
		items = append(items, BatchDecryptItem{MessageID: fmt.Sprintf("m%d", i), ConversationID: "cid", Ciphertext: fmt.Sprintf("safe-%d", i)})
	}

	got, err := client.BatchDecryptInbound(context.Background(), rt, Options{}, items)
	if err != nil {
		t.Fatal(err)
	}
	if len(rt.writes) != 2 {
		t.Fatalf("writes = %d, want 2", len(rt.writes))
	}
	first, _ := rt.writes[0].params["items"].([]map[string]any)
	second, _ := rt.writes[1].params["items"].([]map[string]any)
	if len(first) != 20 || len(second) != 5 {
		t.Fatalf("chunk sizes = %d + %d, want 20 + 5", len(first), len(second))
	}
	if len(got.Items) != 0 && got.Items[0].MessageID != "" {
		t.Fatalf("unexpected items = %#v", got.Items)
	}
}

func TestBatchDecryptInboundShouldSplitSmallerOnlyOnExplicitLimitError(t *testing.T) {
	t.Run("legacy_parameter_error", func(t *testing.T) {
		testBatchDecryptSplit(t, limitError())
	})
	t.Run("legacy_stable_error_code", func(t *testing.T) {
		err := apperrors.NewAPI("batch size exceeded",
			apperrors.WithServerDiag(apperrors.ServerDiagnostics{ServerErrorCode: BatchLimitExceededCode}))
		testBatchDecryptSplit(t, err)
	})
}

func testBatchDecryptSplit(t *testing.T, limitErr error) {
	t.Helper()
	rt := &fakeRuntime{
		writeSeq: []map[string]any{
			{"result": map[string]any{"items": []any{
				map[string]any{"messageId": "m1", "status": "success", "plaintextContent": "p1"},
			}}},
			{"result": map[string]any{"items": []any{
				map[string]any{"messageId": "m2", "status": "success", "plaintextContent": "p2"},
				map[string]any{"messageId": "m3", "status": "success", "plaintextContent": "p3"},
			}}},
		},
		writeErrSeq: []error{limitErr},
	}
	client, _ := newTestClient(t)

	got, err := client.BatchDecryptInbound(context.Background(), rt, Options{}, []BatchDecryptItem{
		{MessageID: "m1", ConversationID: "cid", Ciphertext: "safe-1"},
		{MessageID: "m2", ConversationID: "cid", Ciphertext: "safe-2"},
		{MessageID: "m3", ConversationID: "cid", Ciphertext: "safe-3"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(rt.writes) != 3 {
		t.Fatalf("writes = %d, want 1 over-limit call plus 2 split calls", len(rt.writes))
	}
	first, _ := rt.writes[0].params["items"].([]map[string]any)
	left, _ := rt.writes[1].params["items"].([]map[string]any)
	right, _ := rt.writes[2].params["items"].([]map[string]any)
	if len(first) != 3 || len(left) != 1 || len(right) != 2 {
		t.Fatalf("chunk sizes = %d, %d, %d, want 3, 1, 2", len(first), len(left), len(right))
	}
	if left[0]["messageId"] != "m1" || right[0]["messageId"] != "m2" || right[1]["messageId"] != "m3" {
		t.Fatalf("split halves = %#v / %#v", left, right)
	}
	if len(got.Items) != 3 || len(got.Failures) != 0 {
		t.Fatalf("result = %#v", got)
	}
}

func TestBatchDecryptInboundShouldRecordFailureWhenLimitErrorPersistsAtSingleItem(t *testing.T) {
	rt := &fakeRuntime{writeErr: limitError()}
	client, _ := newTestClient(t)

	got, err := client.BatchDecryptInbound(context.Background(), rt, Options{}, []BatchDecryptItem{
		{MessageID: "m1", ConversationID: "cid", Ciphertext: "safe-1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(rt.writes) != 1 {
		t.Fatalf("writes = %d, want a single attempt without splitting a one-item batch", len(rt.writes))
	}
	if len(got.Failures) != 1 || got.Failures[0].MessageID != "m1" || got.Failures[0].Reason != batchDecryptFailedReason {
		t.Fatalf("result = %#v", got)
	}
}

func TestBatchDecryptInboundShouldIsolateNonLimitChunkFailures(t *testing.T) {
	rt := &fakeRuntime{
		write:       map[string]any{"result": map[string]any{"items": []any{}}},
		writeErrSeq: []error{errors.New("ding boom")},
	}
	client, _ := newTestClient(t)
	items := make([]BatchDecryptItem, 0, 21)
	for i := 0; i < 21; i++ {
		items = append(items, BatchDecryptItem{MessageID: fmt.Sprintf("m%d", i), ConversationID: "cid", Ciphertext: fmt.Sprintf("safe-%d", i)})
	}

	got, err := client.BatchDecryptInbound(context.Background(), rt, Options{}, items)
	if err != nil {
		t.Fatal(err)
	}
	if len(rt.writes) != 2 {
		t.Fatalf("writes = %d, want 2 (failed first chunk still isolates the second)", len(rt.writes))
	}
	if len(got.Failures) != 20 || got.Failures[0].Reason != batchDecryptFailedReason {
		t.Fatalf("failures = %d, want 20 isolated first-chunk items", len(got.Failures))
	}
}

func TestIsBatchDecryptLimitErrorShouldMatchExplicitSignalsOnly(t *testing.T) {
	if !isBatchDecryptLimitError(limitError()) {
		t.Fatal("explicit server limit diagnostics should match")
	}
	if !isBatchDecryptLimitError(apperrors.NewAPI("Too many items")) {
		t.Fatal("explicit English server limit should match")
	}
	for name, err := range map[string]error{
		"plain":       errors.New("items 批量超过上限"),
		"other_api":   apperrors.NewAPI("ding boom"),
		"batch_error": apperrors.NewAPI("批量解密服务不可用"),
		"batch_size":  apperrors.NewAPI("permission denied while checking maximum batch size"),
		"other_code":  apperrors.NewAPI("param invalid", apperrors.WithServerDiag(apperrors.ServerDiagnostics{ServerErrorCode: "PARAM_ERROR"})),
		"nil":         nil,
	} {
		if isBatchDecryptLimitError(err) {
			t.Fatalf("%s error should not match", name)
		}
	}
}

func limitError() error {
	return apperrors.NewAPI("批量解密条目数超过单批上限",
		apperrors.WithServerDiag(apperrors.ServerDiagnostics{
			ServerErrorCode: "PARAM_ERROR",
			TechnicalDetail: "batch size 25 exceeds max batch limit 20",
		}))
}

func TestPolicyCacheShouldDropExpiredAndSkipNonPositiveTTL(t *testing.T) {
	now := time.Unix(200, 0)
	cache := NewPolicyCache(func() time.Time { return now })
	cache.Set("off", Policy{Mode: ModeRequired})
	if _, ok := cache.Get("off"); ok {
		t.Fatal("non-positive ttl policy should not be cached")
	}
	cache.Set("short", Policy{Mode: ModeRequired, TTL: time.Second})
	now = now.Add(2 * time.Second)
	if _, ok := cache.Get("short"); ok {
		t.Fatal("expired policy should not be returned")
	}
}

func TestNewPolicyCacheShouldUseDefaultClockWhenNil(t *testing.T) {
	cache := NewPolicyCache(nil)
	cache.Set("key", Policy{Mode: ModeRequired, TTL: time.Second})
	if got, ok := cache.Get("key"); !ok || got.Mode != ModeRequired {
		t.Fatalf("cache get = %#v, %v", got, ok)
	}
}

func TestHelpersShouldParseIntegerFieldVariants(t *testing.T) {
	data := map[string]any{
		"i":      int(1),
		"l":      int64(2),
		"f":      float64(3),
		"s":      "4",
		"j":      json.Number("5"),
		"badnum": json.Number("x"),
		"bad":    "x",
	}
	for key, want := range map[string]int{"i": 1, "l": 2, "f": 3, "s": 4, "j": 5} {
		if got := intField(data, key); got != want {
			t.Fatalf("intField(%s) = %d, want %d", key, got, want)
		}
	}
	if got := intField(data, "badnum"); got != 0 {
		t.Fatalf("badnum intField = %d", got)
	}
	if got := intField(data, "bad", "missing"); got != 0 {
		t.Fatalf("bad intField = %d", got)
	}
}

func TestParseBatchDecryptResultsShouldParseJsonNumberKeyVersion(t *testing.T) {
	got := parseBatchDecryptResults(map[string]any{"items": []any{
		map[string]any{"messageId": "m1", "status": "success", "plaintextContent": "hello", "keyVersion": json.Number("3")},
	}})
	if len(got) != 1 {
		t.Fatalf("results = %#v", got)
	}
	if got[0].KeyVersion != 3 {
		t.Fatalf("keyVersion = %d, want 3", got[0].KeyVersion)
	}
}

func TestCrossPlatformCoveragePolicyDecisionShouldPreferIdentityWithRuntimeAndPassRuntimeToOpenSession(t *testing.T) {
	rt := &fakeRuntime{
		read: map[string]any{"result": map[string]any{"mode": ModeRequired, "ttlSeconds": 60}},
		write: map[string]any{"result": map[string]any{"items": []any{
			map[string]any{"messageId": "manual", "status": "success", "plaintextContent": "hello"},
		}}},
	}
	cipher := &fakeCipher{}
	var gotIdentityRT Runtime
	var gotSessionRT Runtime
	var closeErr error
	client := &Client{
		Identity: func(context.Context, string) (Identity, error) {
			t.Fatal("Identity should not be called when IdentityWithRuntime is configured")
			return Identity{}, nil
		},
		IdentityWithRuntime: func(_ context.Context, runtime Runtime, _ string) (Identity, error) {
			gotIdentityRT = runtime
			return Identity{CorpID: "corp-rt", StaffID: "staff-rt"}, nil
		},
		OpenSession: func(_ context.Context, opts SessionOptions) (*Session, error) {
			gotSessionRT = opts.Runtime
			return &Session{Cipher: cipher, CorpID: "corp-rt", StaffID: "staff-rt", Close: func() error { return closeErr }}, nil
		},
		BackendReady: func() bool { return true },
		PolicyCache:  NewPolicyCache(time.Now),
	}

	decision, err := client.PolicyDecision(context.Background(), rt, testOptions())
	if err != nil || !decision.Enabled {
		t.Fatalf("PolicyDecision() = %#v, %v", decision, err)
	}
	if gotIdentityRT != rt {
		t.Fatalf("IdentityWithRuntime runtime = %#v, want %#v", gotIdentityRT, rt)
	}

	res, err := client.DecryptInbound(context.Background(), rt, Options{Layer: "full", Ciphertext: "safe-cipher"})
	if err != nil || res.Plaintext != "hello" {
		t.Fatalf("DecryptInbound() = %#v, %v", res, err)
	}
	if gotSessionRT != rt {
		t.Fatalf("OpenSession runtime = %#v, want %#v", gotSessionRT, rt)
	}

	// Session cleanup errors must surface from both DecryptInbound and BatchDecryptInbound.
	closeErr = errors.New("cleanup failed")
	if _, err := client.DecryptInbound(context.Background(), rt, Options{Layer: "safechat", Ciphertext: "safe-cipher"}); !errors.Is(err, closeErr) {
		t.Fatalf("DecryptInbound close error = %v, want %v", err, closeErr)
	}
	if _, err := client.BatchDecryptInbound(context.Background(), rt, Options{}, []BatchDecryptItem{
		{MessageID: "manual", Ciphertext: "safe-cipher"},
	}); !errors.Is(err, closeErr) {
		t.Fatalf("BatchDecryptInbound close error = %v, want %v", err, closeErr)
	}
	if err := closeSession(nil); err != nil {
		t.Fatalf("closeSession(nil) = %v", err)
	}
}

func TestCrossPlatformCoverageMessageCryptoPackage(t *testing.T) {
	cases := []struct {
		name string
		run  func(*testing.T)
	}{
		{"default_client", TestDefaultClientShouldBePolicyCacheReadyAndBackendDisabled},
		{"policy_cache_reuse", TestPolicyDecisionShouldReusePolicyCacheWithinTTL},
		{"policy_off", TestPolicyDecisionShouldReturnDisabledWhenPolicyModeOff},
		{"policy_required", TestPolicyDecisionShouldReturnEnabledWhenPolicyRequiresCrypto},
		{"identity_error", TestPolicyDecisionShouldReturnIdentityError},
		{"missing_identity_provider", TestPolicyDecisionShouldFailWithoutIdentityProvider},
		{"identity_with_runtime", TestCrossPlatformCoveragePolicyDecisionShouldPreferIdentityWithRuntimeAndPassRuntimeToOpenSession},
		{"policy_read_error", TestPolicyDecisionShouldReturnPolicyReadError},
		{"unknown_policy_mode", TestPolicyDecisionShouldRejectUnknownPolicyMode},
		{"plain_ack_fail_closed", TestPolicyDecisionShouldRejectMissingModeWithPolicyPayload},
		{"decrypt_full", TestDecryptInboundShouldDecryptSafeChatThenDing},
		{"decrypt_default_layer", TestDecryptInboundShouldDefaultToFullLayer},
		{"decrypt_ding_layer", TestDecryptInboundShouldCallDingBatchDirectlyForDingLayer},
		{"decrypt_safechat_layer", TestDecryptInboundShouldReturnSafeChatPlaintextWhenLayerSafeChat},
		{"decrypt_missing_session", TestDecryptInboundShouldFailWhenSafeChatSessionMissing},
		{"decrypt_safechat_error", TestDecryptInboundShouldFailWhenSafeChatDecryptFails},
		{"decrypt_ding_call_error", TestDecryptInboundShouldFailWhenDingBatchCallFails},
		{"decrypt_no_items", TestDecryptInboundShouldFailWhenDingBatchReturnsNoItems},
		{"decrypt_failed_item", TestDecryptInboundShouldFailWhenDingBatchItemFails},
		{"decrypt_empty_plaintext", TestDecryptInboundShouldFailWhenDingBatchPlaintextEmpty},
		{"unknown_layer", TestDecryptInboundShouldRejectUnknownLayer},
		{"batch_success", TestBatchDecryptInboundShouldDecryptSafeChatAndCallDingBatchOnce},
		{"batch_invalid_items", TestBatchDecryptInboundShouldReturnEmptyForInvalidItems},
		{"batch_dedupe", TestBatchDecryptInboundShouldDeduplicateAndTrimItems},
		{"batch_safechat_failures", TestBatchDecryptInboundShouldRecordSafeChatFailuresAndSkipDingWhenAllFail},
		{"batch_session_error", TestBatchDecryptInboundShouldReturnSessionError},
		{"batch_ding_call_error", TestBatchDecryptInboundShouldRecordDingBatchCallErrorAsItemFailure},
		{"batch_split_twenty", TestBatchDecryptInboundShouldSplitBatchesAtTwentyItems},
		{"batch_limit_split", TestBatchDecryptInboundShouldSplitSmallerOnlyOnExplicitLimitError},
		{"batch_limit_single_item", TestBatchDecryptInboundShouldRecordFailureWhenLimitErrorPersistsAtSingleItem},
		{"batch_chunk_isolation", TestBatchDecryptInboundShouldIsolateNonLimitChunkFailures},
		{"batch_limit_matcher", TestIsBatchDecryptLimitErrorShouldMatchExplicitSignalsOnly},
		{"cache_expired", TestPolicyCacheShouldDropExpiredAndSkipNonPositiveTTL},
		{"cache_default_clock", TestNewPolicyCacheShouldUseDefaultClockWhenNil},
		{"int_variants", TestHelpersShouldParseIntegerFieldVariants},
		{"int_json_number_key_version", TestParseBatchDecryptResultsShouldParseJsonNumberKeyVersion},
	}
	for _, tc := range cases {
		t.Run(tc.name, tc.run)
	}
}

func newTestClient(t *testing.T) (*Client, *fakeCipher) {
	t.Helper()
	cipher := &fakeCipher{}
	return &Client{
		Identity: func(context.Context, string) (Identity, error) {
			return Identity{CorpID: "corp-1", StaffID: "staff-1"}, nil
		},
		OpenSession: func(context.Context, SessionOptions) (*Session, error) {
			return &Session{Cipher: cipher, CorpID: "corp-1", StaffID: "staff-1", Close: func() error { return nil }}, nil
		},
		BackendReady: func() bool { return true },
		PolicyCache:  NewPolicyCache(time.Now),
	}, cipher
}

func testOptions() Options {
	return Options{
		Identity:           "user",
		MsgType:            "text",
		OpenConversationID: "cid-1",
	}
}

func cloneMap(in map[string]any) map[string]any {
	out := make(map[string]any, len(in))
	for key, value := range in {
		out[key] = value
	}
	return out
}

func TestCrossPlatformCoverageDetectBatchLimitExceededShouldParseStructuredPayload(t *testing.T) {
	payload := `[MCP_TOOL_ERROR] {"success":false,"errorCode":"CRYPTO_BATCH_LIMIT_EXCEEDED",` +
		`"errorMsg":"请按服务端上限分批重试",` +
		`"arguments":[25,20]} (operation: im/batch_ding_decrypt_messages)`

	info, ok := DetectBatchLimitExceeded(errors.New(payload))
	if !ok || info != (BatchLimitExceeded{ActualCount: 25, MaxBatchSize: 20, Hint: "请按服务端上限分批重试"}) {
		t.Fatalf("info = %#v, classified = %t", info, ok)
	}
}

func TestCrossPlatformCoverageDetectBatchLimitExceededShouldFallBackToCountMarkers(t *testing.T) {
	info, ok := DetectBatchLimitExceeded(errors.New("call failed: CRYPTO_BATCH_LIMIT_EXCEEDED actualCount=31, maxBatchSize=30"))
	if !ok {
		t.Fatal("expected over-limit classification")
	}
	if info.ActualCount != 31 || info.MaxBatchSize != 30 || info.Hint != "" {
		t.Fatalf("info = %#v", info)
	}
}

func TestCrossPlatformCoverageDetectBatchLimitExceededShouldRejectOtherErrors(t *testing.T) {
	if _, ok := DetectBatchLimitExceeded(nil); ok {
		t.Fatal("nil error must not classify")
	}
	for _, text := range []string{
		`{"success":false,"errorCode":"PERMISSION_DENIED","errorMsg":"denied"}`,
		"network timeout",
		"LEGACY_CRYPTO_BATCH_LIMIT_EXCEEDED_OTHER",
		`{"success":false,"errorCode":"KEY_LOAD_FAILED","errorMsg":"prior error CRYPTO_BATCH_LIMIT_EXCEEDED"}`,
		`{"success":false,"error_code":"PERMISSION_DENIED","message":"prior error CRYPTO_BATCH_LIMIT_EXCEEDED"}`,
		`{"error":{"code":"KEY_LOAD_FAILED","message":"prior error CRYPTO_BATCH_LIMIT_EXCEEDED"}}`,
	} {
		if _, ok := DetectBatchLimitExceeded(errors.New(text)); ok {
			t.Fatalf("unexpected classification for %q", text)
		}
	}
}

func TestCrossPlatformCoverageBatchDecryptInboundShouldReportStructuredRejectionWithoutRetry(t *testing.T) {
	writeErr := errors.New(`[MCP_TOOL_ERROR] {"success":false,"errorCode":"CRYPTO_BATCH_LIMIT_EXCEEDED",` +
		`"errorMsg":"批量解密条数超过服务端上限，请按 maxBatchSize 分批提交后重试: actualCount=25, maxBatchSize=20"}`)
	rt := &fakeRuntime{writeErr: writeErr}
	client, _ := newTestClient(t)

	got, err := client.BatchDecryptInbound(context.Background(), rt, Options{}, []BatchDecryptItem{
		{MessageID: "m1", ConversationID: "cid", Ciphertext: "safe-1"},
		{MessageID: "m2", ConversationID: "cid", Ciphertext: "safe-2"},
	})
	if err != nil || len(rt.writes) != 1 || len(got.Failures) != 2 {
		t.Fatalf("calls = %d, result = %#v, err = %v", len(rt.writes), got, err)
	}
	if got.Failures[1].MessageID != "m2" {
		t.Fatalf("result = %#v", got)
	}
	failure := got.Failures[0]
	if failure.MessageID != "m1" || failure.Reason != batchDecryptLimitExceededReason {
		t.Fatalf("failure = %#v", failure)
	}
	if failure.ActualCount != 25 || failure.MaxBatchSize != 20 || !strings.Contains(failure.Hint, "actualCount=25") {
		t.Fatalf("structured counts or hint missing: %#v", failure)
	}
}

func TestCrossPlatformCoverageDetectTypedBatchLimitDetails(t *testing.T) {
	err := apperrors.NewAPI("批量解密超限",
		apperrors.WithDetails(map[string]any{"actualCount": 25}),
		apperrors.WithServerDiag(apperrors.ServerDiagnostics{
			ServerErrorCode: BatchLimitExceededCode,
			FriendlyHint:    "请分批重试",
			Details:         map[string]any{"maxBatchSize": 20},
		}))
	got, ok := DetectBatchLimitExceeded(err)
	if !ok || got != (BatchLimitExceeded{ActualCount: 25, MaxBatchSize: 20, Hint: "请分批重试"}) {
		t.Fatalf("info = %#v, classified = %t", got, ok)
	}
	permission := apperrors.NewAPI("previous batch exceeded limit: "+BatchLimitExceededCode,
		apperrors.WithServerDiag(apperrors.ServerDiagnostics{ServerErrorCode: "PERMISSION_DENIED"}))
	if _, ok := DetectBatchLimitExceeded(permission); ok || isBatchDecryptLimitError(permission) {
		t.Fatal("explicit permission error must not trigger a split")
	}
	legacy := errors.New("call failed: " + BatchLimitExceededCode + " {invalid")
	if _, ok := DetectBatchLimitExceeded(legacy); !ok {
		t.Fatal("legacy error text must preserve the stable code")
	}
	malformed := errors.New("call failed: " + BatchLimitExceededCode + " {invalid}")
	if info, ok := DetectBatchLimitExceeded(malformed); !ok || info != (BatchLimitExceeded{}) {
		t.Fatalf("malformed detail = %#v, classified = %t", info, ok)
	}
}
