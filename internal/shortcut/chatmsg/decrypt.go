// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.

package chatmsg

import (
	"context"
	"fmt"
	"strings"

	messagecrypto "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/msgcrypto/message"
)

const (
	// ReasonPolicyQueryFailed marks a policy lookup that produced no usable
	// decision. It is a different failure from a policy that resolved to off.
	ReasonPolicyQueryFailed = "policy_query_failed"
	// ReasonPolicyDisabled is the fallback for a server that resolves a policy
	// to off without saying why.
	ReasonPolicyDisabled = "policy_disabled"
	// ReasonBatchDecryptFailed marks a batch decrypt call that returned no
	// per-message results at all.
	ReasonBatchDecryptFailed        = "batch_decrypt_failed"
	ReasonBatchDecryptLimitExceeded = "crypto_batch_limit_exceeded"
	// ReasonUnmatchedDecryptResult marks a policy-allowed decrypt request that
	// could not be attributed to any unambiguous item in the batch response.
	ReasonUnmatchedDecryptResult = "unmatched_decrypt_result"
)

// DecryptPolicyFailureReason maps a policy decision to the stable ledger reason.
// The server-provided reason always wins so a concrete closure cause is never
// flattened into a generic value; a query error stays distinct from policy off.
func DecryptPolicyFailureReason(decision messagecrypto.PolicyDecision, err error) string {
	if err != nil {
		return ReasonPolicyQueryFailed
	}
	if reason := strings.TrimSpace(decision.Policy.Reason); reason != "" {
		return reason
	}
	return ReasonPolicyDisabled
}

// messageDecryptClient mirrors helpers.chatCryptoClient: the app wiring builds
// one crypto client and injects it into both consumers.
var messageDecryptClient = messagecrypto.DefaultClient()

type decryptItemKey struct {
	conversationID string
	messageID      string
}

// DecryptTarget is a ciphertext occurrence in the original message payload.
type DecryptTarget struct {
	Message    map[string]any
	ContentMap map[string]any
	ContentKey string
}

// DecryptTargets indexes every ciphertext occurrence by conversation and message.
type DecryptTargets struct {
	byKey       map[decryptItemKey][]DecryptTarget
	byMessageID map[string][]decryptItemKey
}

// CollectDecryptItems gathers each message and its immediate quote. The chat
// shortcut also opts in to its existing traversal of forwarded messages.
func CollectDecryptItems(messages []map[string]any, includeForwarded bool) ([]messagecrypto.BatchDecryptItem, DecryptTargets) {
	return CollectDecryptItemsWithFallback(messages, includeForwarded, "")
}

// CollectDecryptItemsWithFallback behaves like CollectDecryptItems, using
// fallbackConversationID for messages that carry no conversation identity
// (such as grouped search responses that hold openConversationId on the group).
func CollectDecryptItemsWithFallback(messages []map[string]any, includeForwarded bool, fallbackConversationID string) ([]messagecrypto.BatchDecryptItem, DecryptTargets) {
	fallbackConversationID = strings.TrimSpace(fallbackConversationID)
	items := make([]messagecrypto.BatchDecryptItem, 0)
	targets := DecryptTargets{
		byKey:       map[decryptItemKey][]DecryptTarget{},
		byMessageID: map[string][]decryptItemKey{},
	}
	add := func(message map[string]any, conversationID string, quoted bool) {
		messageID := decryptID(MessageID(message))
		if messageID == "" {
			return
		}
		contentMap, contentKey, ciphertext := encryptedItemContent(message, quoted)
		if contentKey == "" {
			return
		}
		key := decryptItemKey{conversationID: conversationID, messageID: messageID}
		if len(targets.byKey[key]) == 0 {
			targets.byMessageID[messageID] = append(targets.byMessageID[messageID], key)
			items = append(items, messagecrypto.BatchDecryptItem{
				MessageID:      messageID,
				ConversationID: conversationID,
				Ciphertext:     ciphertext,
			})
		}
		targets.byKey[key] = append(targets.byKey[key], DecryptTarget{
			Message:    message,
			ContentMap: contentMap,
			ContentKey: contentKey,
		})
	}
	var walk func(map[string]any)
	walk = func(message map[string]any) {
		conversationID := decryptID(ConversationID(message))
		if conversationID == "" {
			conversationID = fallbackConversationID
		}
		add(message, conversationID, false)
		if quote := quotedMessageMap(message); quote != nil {
			quoteConversationID := decryptID(ConversationID(quote))
			if quoteConversationID == "" {
				quoteConversationID = conversationID
			}
			add(quote, quoteConversationID, true)
		}
		if includeForwarded {
			forwarded, _ := message["forwardMessages"].([]any)
			for _, entry := range forwarded {
				if child, ok := entry.(map[string]any); ok {
					walk(child)
				}
			}
		}
	}
	for _, message := range messages {
		walk(message)
	}
	return items, targets
}

func (targets DecryptTargets) resolveKey(messageID, conversationID string) (decryptItemKey, bool) {
	if conversationID == "" {
		keys := targets.byMessageID[messageID]
		if len(keys) != 1 {
			return decryptItemKey{}, false
		}
		return keys[0], true
	}
	key := decryptItemKey{conversationID: conversationID, messageID: messageID}
	if len(targets.byKey[key]) == 0 {
		return decryptItemKey{}, false
	}
	return key, true
}

// Matching accepts legacy decrypt responses without a conversation ID only
// when the message ID identifies a single candidate.
func (targets DecryptTargets) Matching(messageID, conversationID string) []DecryptTarget {
	key, ok := targets.resolveKey(messageID, conversationID)
	if !ok {
		return nil
	}
	return targets.byKey[key]
}

func (targets DecryptTargets) rewriteKey(item messagecrypto.BatchDecryptItemResult) (decryptItemKey, bool) {
	key, ok := targets.resolveKey(item.MessageID, item.ConversationID)
	if !ok {
		return decryptItemKey{}, false
	}
	for _, target := range targets.byKey[key] {
		target.ContentMap[target.ContentKey] = item.PlaintextContent
		target.Message["contentDecrypted"] = true
		target.Message["cryptoLayer"] = "ding+safechat"
		if item.KeyVersion > 0 {
			target.Message["dingKeyVersion"] = item.KeyVersion
		}
	}
	return key, true
}

// ApplyBatchDecryptResult rewrites matched plaintext results into targets and
// reconciles every policy-allowed request against the batch response so an
// ambiguous or omitted backend item is recorded as a failure rather than
// disappearing from the ledger.
func (targets DecryptTargets) ApplyBatchDecryptResult(
	allowed []messagecrypto.BatchDecryptItem,
	result messagecrypto.BatchDecryptResult,
) (int, []map[string]any) {
	decryptedCount := 0
	failures := make([]map[string]any, 0, len(result.Failures))
	allowedSet := make(map[decryptItemKey]struct{}, len(allowed))
	for _, req := range allowed {
		allowedSet[decryptItemKey{conversationID: req.ConversationID, messageID: req.MessageID}] = struct{}{}
	}
	accounted := make(map[decryptItemKey]bool, len(allowed))
	for _, item := range result.Items {
		if item.Status != "" && item.Status != "success" {
			failures = append(failures, decryptFailure(item.MessageID, item.ConversationID, item.Reason))
			if key, ok := targets.resolveKey(item.MessageID, item.ConversationID); ok {
				accounted[key] = true
			}
			continue
		}
		if strings.TrimSpace(item.PlaintextContent) == "" {
			failures = append(failures, decryptFailure(item.MessageID, item.ConversationID, "empty_plaintext"))
			if key, ok := targets.resolveKey(item.MessageID, item.ConversationID); ok {
				accounted[key] = true
			}
			continue
		}
		key, ok := targets.resolveKey(item.MessageID, item.ConversationID)
		if !ok {
			continue
		}
		if _, permitted := allowedSet[key]; !permitted {
			continue
		}
		if _, rewritten := targets.rewriteKey(item); rewritten {
			decryptedCount++
			accounted[key] = true
		}
	}
	for _, item := range result.Failures {
		failures = append(failures, BatchDecryptFailureForItemResult(item))
		if key, ok := targets.resolveKey(item.MessageID, item.ConversationID); ok {
			accounted[key] = true
		}
	}
	for _, req := range allowed {
		key := decryptItemKey{conversationID: req.ConversationID, messageID: req.MessageID}
		if !accounted[key] {
			failures = append(failures, decryptFailure(req.MessageID, req.ConversationID, ReasonUnmatchedDecryptResult))
		}
	}
	return decryptedCount, failures
}

func decryptID(value any) string {
	id := strings.TrimSpace(fmt.Sprint(value))
	if id == "<nil>" {
		return ""
	}
	return id
}

// SetMessageDecryptClient injects the app-owned SafeChat/Ding crypto client
// for the smart read shortcuts. nil falls back to the default (backend-less)
// client.
func SetMessageDecryptClient(client *messagecrypto.Client) {
	if client == nil {
		messageDecryptClient = messagecrypto.DefaultClient()
		return
	}
	messageDecryptClient = client
}

// DecryptChatMessageItems decrypts encrypted message items in place before
// projection, mirroring the atomic helpers chat read path. It returns the
// decrypt ledger payload fields, or nil when decryption must not run
// (dry-run, missing runtime, or a stub build without the SafeChat backend).
// It never returns an error: per-message failures land in the ledger and the
// command exit code stays unchanged.
func DecryptChatMessageItems(ctx context.Context, rt messagecrypto.Runtime, items []map[string]any) map[string]any {
	if ctx == nil || rt == nil || rt.DryRun() ||
		messageDecryptClient == nil || messageDecryptClient.BackendReady == nil || !messageDecryptClient.BackendReady() {
		return nil
	}
	batchItems, targets := CollectDecryptItems(items, false)
	decryptCandidateCount := len(batchItems)
	batchItems, policyFailures := filterDecryptItemsByPolicy(ctx, rt, batchItems)
	ledger := map[string]any{
		"decryptCandidateCount": decryptCandidateCount,
		"decryptAllowedCount":   len(batchItems),
		"decryptedCount":        0,
		"decryptFailedCount":    len(policyFailures),
	}
	if len(policyFailures) > 0 {
		ledger["decryptFailures"] = policyFailures
		ledger["partial"] = true
	}
	if len(batchItems) == 0 {
		return ledger
	}
	result, err := messageDecryptClient.BatchDecryptInbound(ctx, rt, messagecrypto.Options{}, batchItems)
	if err != nil {
		// A failed batch call leaves every pending item without a body, so the
		// gap is recorded per message instead of as one opaque error string.
		failures := append([]map[string]any{}, policyFailures...)
		for _, item := range batchItems {
			failures = append(failures, decryptFailure(item.MessageID, item.ConversationID, ReasonBatchDecryptFailed))
		}
		ledger["decryptFailedCount"] = len(failures)
		ledger["decryptFailures"] = failures
		ledger["partial"] = true
		return ledger
	}
	decryptedCount, failures := targets.ApplyBatchDecryptResult(batchItems, result)
	failures = append(policyFailures, failures...)
	ledger["decryptedCount"] = decryptedCount
	ledger["decryptFailedCount"] = len(failures)
	if len(failures) > 0 {
		ledger["decryptFailures"] = failures
		ledger["partial"] = true
	}
	return ledger
}

// MergeDecryptLedger adds the decrypt ledger fields into an output payload.
// Counters accumulate, decryptFailures append, and partial is kept as an or so
// an earlier aggregation failure is never overwritten. A nil ledger (decrypt
// did not run) is a no-op so payloads stay byte-identical to the pre-decrypt
// output.
func MergeDecryptLedger(payload map[string]any, ledger map[string]any) {
	if payload == nil || ledger == nil {
		return
	}
	for _, key := range []string{"decryptCandidateCount", "decryptAllowedCount", "decryptedCount", "decryptFailedCount"} {
		value, ok := ledger[key].(int)
		if !ok {
			continue
		}
		existing, _ := payload[key].(int)
		payload[key] = existing + value
	}
	if failures, ok := ledger["decryptFailures"].([]map[string]any); ok && len(failures) > 0 {
		existing, _ := payload["decryptFailures"].([]map[string]any)
		merged := make([]map[string]any, 0, len(existing)+len(failures))
		merged = append(merged, existing...)
		merged = append(merged, failures...)
		payload["decryptFailures"] = merged
	}
	if partial, _ := ledger["partial"].(bool); partial {
		payload["partial"] = true
	}
}

func filterDecryptItemsByPolicy(ctx context.Context, rt messagecrypto.Runtime, items []messagecrypto.BatchDecryptItem) ([]messagecrypto.BatchDecryptItem, []map[string]any) {
	filtered := make([]messagecrypto.BatchDecryptItem, 0, len(items))
	failures := make([]map[string]any, 0)
	for _, item := range items {
		decision, err := messageDecryptClient.PolicyDecision(ctx, rt, messagecrypto.Options{
			Identity:           "user",
			MsgType:            "text",
			OpenConversationID: item.ConversationID,
		})
		if err != nil {
			failures = append(failures, decryptFailure(item.MessageID, item.ConversationID,
				DecryptPolicyFailureReason(decision, err)))
			continue
		}
		if !decision.Enabled {
			failures = append(failures, decryptFailureWithHint(item.MessageID, item.ConversationID,
				DecryptPolicyFailureReason(decision, nil),
				messagecrypto.PolicyDisabledHint(decision.Policy.FriendlyHint)))
			continue
		}
		filtered = append(filtered, item)
	}
	return filtered, failures
}

func decryptFailure(messageID, conversationID, reason string) map[string]any {
	failure := map[string]any{
		"stage":     "message-decrypt",
		"messageId": strings.TrimSpace(messageID),
		"reason":    firstNonEmptyDecryptReason(reason, "decrypt_failed"),
	}
	if strings.TrimSpace(conversationID) != "" {
		failure["conversationId"] = strings.TrimSpace(conversationID)
	}
	return failure
}

// BatchDecryptFailureForItemResult preserves the server counts on over-limit failures.
func BatchDecryptFailureForItemResult(item messagecrypto.BatchDecryptItemResult) map[string]any {
	if item.Reason == ReasonBatchDecryptLimitExceeded {
		failure := decryptFailureWithHint(item.MessageID, item.ConversationID,
			ReasonBatchDecryptLimitExceeded, batchLimitHint(item))
		failure["errorCode"] = messagecrypto.BatchLimitExceededCode
		if item.ActualCount > 0 {
			failure["actualCount"] = item.ActualCount
		}
		if item.MaxBatchSize > 0 {
			failure["maxBatchSize"] = item.MaxBatchSize
		}
		return failure
	}
	return decryptFailure(item.MessageID, item.ConversationID, item.Reason)
}

func batchLimitHint(item messagecrypto.BatchDecryptItemResult) string {
	if strings.TrimSpace(item.Hint) != "" {
		return item.Hint
	}
	if item.MaxBatchSize > 0 {
		return fmt.Sprintf("服务端批量解密上限为 %d 条，请将单批条数控制在 %d 条以内，分批提交后重试。",
			item.MaxBatchSize, item.MaxBatchSize)
	}
	return "本次提交超过服务端批量解密上限被整批拒绝，请减少单批条数分批重试。"
}

func decryptFailureWithHint(messageID, conversationID, reason, hint string) map[string]any {
	failure := decryptFailure(messageID, conversationID, reason)
	if trimmed := strings.TrimSpace(hint); trimmed != "" {
		failure["hint"] = trimmed
	}
	return failure
}

var messageContentFieldKeys = []string{"content", "text"}

func encryptedItemContent(item map[string]any, quoted bool) (map[string]any, string, string) {
	// QuotedMessage projects text using textFieldKeys (including one-level
	// nested objects such as content.text). Reuse the same locator so every
	// ciphertext that projection masks also enters policy check and decryption.
	keys := messageContentFieldKeys
	if quoted {
		keys = textFieldKeys
	}
	container, key, raw, ok := locateTextField(item, keys)
	if !ok {
		return nil, "", ""
	}
	content := strings.TrimSpace(raw)
	if !IsEncrypted(content) {
		return nil, "", ""
	}
	return container, key, content
}

func firstNonEmptyDecryptReason(values ...string) string {
	for _, value := range values {
		if trimmed := strings.TrimSpace(value); trimmed != "" {
			return trimmed
		}
	}
	return ""
}
