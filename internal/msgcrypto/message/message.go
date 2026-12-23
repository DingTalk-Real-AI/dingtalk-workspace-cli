// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.

package message

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
)

// batchDecryptChunkSize is the client-side split for the Ding batch decrypt
// call. The server rejects larger batches with an explicit limit error, which
// triggers a halving retry instead of a blind smaller split.
const batchDecryptChunkSize = 20

// batchDecryptFailedReason marks items of a chunk whose batch decrypt call
// failed; it mirrors the stable helper-layer ledger reason.
const batchDecryptFailedReason = "batch_decrypt_failed"

const batchDecryptLimitExceededReason = "crypto_batch_limit_exceeded"

var (
	batchLimitCodePattern  = regexp.MustCompile(`\bCRYPTO_BATCH_LIMIT_EXCEEDED\b`)
	batchLimitCountPattern = regexp.MustCompile(`actualCount=(\d+)`)
	batchLimitMaxPattern   = regexp.MustCompile(`maxBatchSize=(\d+)`)
)

const (
	ModeOff        = "off"
	ModeThirdParty = "third_party"
	ModeRequired   = "required"
	ModeDegraded   = "degraded"
)

// Runtime is the narrow MCP surface required by the DWS message crypto layer.
type Runtime interface {
	CallMCPReadData(product, tool string, params map[string]any) (map[string]any, error)
	CallMCPWriteDataStrict(product, tool string, params map[string]any) (map[string]any, error)
	DryRun() bool
}

type Identity struct {
	CorpID  string
	StaffID string
}

type Cipher interface {
	EncryptMessage(ctx context.Context, corpID, staffID string, plaintext []byte) ([]byte, error)
	DecryptMessage(ctx context.Context, corpID, staffID string, ciphertext []byte) ([]byte, error)
}

type Session struct {
	Cipher  Cipher
	CorpID  string
	StaffID string
	Close   func() error
}

type SessionOptions struct {
	ConfigDir           string
	CLIVersion          string
	KeyServer           string
	AllowedRedirectHost string
	KeystoreDir         string
	Runtime             Runtime
}

type Options struct {
	Identity            string
	MsgType             string
	OpenConversationID  string
	ReceiverOpenTalkID  string
	RequirePolicy       bool
	Layer               string
	Ciphertext          string
	ConfigDir           string
	CLIVersion          string
	KeyServer           string
	AllowedRedirectHost string
	KeystoreDir         string
	Now                 func() time.Time
}

type Policy struct {
	Mode                string
	Provider            string
	KeyServer           string
	AllowedRedirectHost string
	StaffIDTransform    string
	TTL                 time.Duration
	Reason              string
	FriendlyHint        string
}

// CryptoDisabledGuidance is the client-side fallback for a policy that resolved
// to off without a server-provided friendlyHint (e.g. server rollback per the
// delivery contract). It keeps the standard onboarding path visible to the
// caller instead of a bare reason.
const CryptoDisabledGuidance = "当前组织未开通消息解密功能，与登录授权无关。" +
	"请企业管理员通过邮件联系安恒，提供企业名称和企业 ID，" +
	"由安恒联系钉钉完成组织开通；开通后请重试。"

// PolicyDisabledHint picks the hint recorded for a policy-off failure entry:
// the server hint wins; without one the standard onboarding guidance applies.
func PolicyDisabledHint(hint string) string {
	if trimmed := strings.TrimSpace(hint); trimmed != "" {
		return trimmed
	}
	return CryptoDisabledGuidance
}

type DecryptResult struct {
	Layer          string
	Plaintext      string
	DingCiphertext string
	KeyVersion     int
}

type BatchDecryptItem struct {
	MessageID      string
	ConversationID string
	Ciphertext     string
}

type BatchDecryptItemResult struct {
	MessageID        string
	ConversationID   string
	Status           string
	PlaintextContent string
	KeyVersion       int
	Reason           string
	ActualCount      int
	MaxBatchSize     int
	Hint             string
}

type BatchDecryptResult struct {
	Items    []BatchDecryptItemResult
	Failures []BatchDecryptItemResult
}

// BatchLimitExceededCode identifies a server-side batch size rejection.
const BatchLimitExceededCode = "CRYPTO_BATCH_LIMIT_EXCEEDED"

const legacyBatchLimitMessage = "batch size exceeded"

// BatchLimitExceeded carries the server counts and retry guidance.
type BatchLimitExceeded struct {
	ActualCount  int
	MaxBatchSize int
	Hint         string
	legacy       bool
}

// DetectBatchLimitExceeded recognizes the stable code and recovers its diagnostics.
func DetectBatchLimitExceeded(err error) (BatchLimitExceeded, bool) {
	if err == nil {
		return BatchLimitExceeded{}, false
	}
	var typed *apperrors.Error
	if errors.As(err, &typed) {
		code := strings.TrimSpace(typed.ServerDiag.ServerErrorCode)
		if code != "" {
			if !strings.EqualFold(code, BatchLimitExceededCode) {
				return BatchLimitExceeded{}, false
			}
			detail := typed.ServerDiag.TechnicalDetail + " " + typed.Message
			info := parseBatchLimitInfo(detail, extractJSONObject(detail))
			for _, details := range []map[string]any{typed.Details, typed.ServerDiag.Details} {
				if info.ActualCount <= 0 {
					info.ActualCount = max(0, intField(details, "actualCount"))
				}
				if info.MaxBatchSize <= 0 {
					info.MaxBatchSize = max(0, intField(details, "maxBatchSize"))
				}
			}
			info.legacy = info.ActualCount == 0 && info.MaxBatchSize == 0 &&
				strings.EqualFold(firstNonEmpty(info.Hint, typed.Message), legacyBatchLimitMessage)
			info.Hint = firstNonEmpty(typed.ServerDiag.FriendlyHint, info.Hint)
			return info, true
		}
	}

	text := err.Error()
	body := extractJSONObject(text)
	nested, _ := body["error"].(map[string]any)
	code := firstNonEmpty(stringField(body, "errorCode", "error_code", "code"), stringField(nested, "code"))
	if code != "" {
		if !strings.EqualFold(code, BatchLimitExceededCode) {
			return BatchLimitExceeded{}, false
		}
	} else if !batchLimitCodePattern.MatchString(text) {
		return BatchLimitExceeded{}, false
	}
	info := parseBatchLimitInfo(text, body)
	info.legacy = info.ActualCount == 0 && info.MaxBatchSize == 0 &&
		strings.EqualFold(info.Hint, legacyBatchLimitMessage)
	return info, true
}

// BatchLimitPayload extracts the server diagnostics before MCP reduces the error to text.
func BatchLimitPayload(payload map[string]any) BatchLimitExceeded {
	return batchLimitPayload(payload, 0)
}

func batchLimitPayload(payload any, depth int) BatchLimitExceeded {
	if depth > 8 {
		return BatchLimitExceeded{}
	}
	switch body := payload.(type) {
	case []any:
		for _, child := range body {
			item, _ := child.(map[string]any)
			code := stringField(item, "errorCode", "error_code", "code")
			if len(body) > 1 && !strings.EqualFold(code, BatchLimitExceededCode) {
				continue
			}
			if info := batchLimitPayload(item, depth+1); info != (BatchLimitExceeded{}) {
				return info
			}
		}
	case map[string]any:
		info := BatchLimitExceeded{Hint: stringField(body, "errorMsg")}
		info.ActualCount, info.MaxBatchSize = max(0, intField(body, "actualCount")), max(0, intField(body, "maxBatchSize"))
		if counts, ok := body["arguments"].([]any); ok && len(counts) == 2 {
			if info.ActualCount == 0 {
				info.ActualCount = parseBatchCount(counts[0])
			}
			if info.MaxBatchSize == 0 {
				info.MaxBatchSize = parseBatchCount(counts[1])
			}
		}
		for _, key := range []string{"error", "errorDetail", "error_detail", "details", "result", "data", "content"} {
			nested := batchLimitPayload(body[key], depth+1)
			if nested == (BatchLimitExceeded{}) {
				continue
			}
			if info.ActualCount == 0 {
				info.ActualCount = nested.ActualCount
			}
			if info.MaxBatchSize == 0 {
				info.MaxBatchSize = nested.MaxBatchSize
			}
			info.Hint = firstNonEmpty(info.Hint, nested.Hint)
			break
		}
		return info
	}
	return BatchLimitExceeded{}
}

func parseBatchCount(raw any) int {
	count, _ := strconv.Atoi(fmt.Sprint(raw))
	return max(0, count)
}

func parseBatchLimitInfo(text string, body map[string]any) BatchLimitExceeded {
	info := BatchLimitPayload(body)

	if m := batchLimitCountPattern.FindStringSubmatch(text); info.ActualCount == 0 && m != nil {
		info.ActualCount, _ = strconv.Atoi(m[1])
	}
	if m := batchLimitMaxPattern.FindStringSubmatch(text); info.MaxBatchSize == 0 && m != nil {
		info.MaxBatchSize, _ = strconv.Atoi(m[1])
	}
	return info
}

// extractJSONObject recognizes the business payload wrapped by the MCP renderer.
func extractJSONObject(text string) map[string]any {
	start, end := strings.Index(text, "{"), strings.LastIndex(text, "}")
	if start < 0 || end <= start {
		return nil
	}
	var body map[string]any
	if json.Unmarshal([]byte(text[start:end+1]), &body) != nil {
		return nil
	}
	return body
}

type PolicyDecision struct {
	Policy  Policy
	Enabled bool
}

type Client struct {
	Identity            func(context.Context, string) (Identity, error)
	IdentityWithRuntime func(context.Context, Runtime, string) (Identity, error)
	OpenSession         func(context.Context, SessionOptions) (*Session, error)
	BackendReady        func() bool
	PolicyCache         *PolicyCache
}

func DefaultClient() *Client {
	return &Client{
		BackendReady: func() bool { return false },
		PolicyCache:  NewPolicyCache(time.Now),
	}
}

func (c *Client) PolicyDecision(ctx context.Context, rt Runtime, opts Options) (PolicyDecision, error) {
	identity, err := c.currentIdentity(ctx, rt, opts.ConfigDir)
	if err != nil {
		return PolicyDecision{}, err
	}
	policy, err := c.policy(ctx, rt, identity.CorpID, opts)
	if err != nil {
		return PolicyDecision{}, err
	}
	return PolicyDecision{Policy: policy, Enabled: policyRequiresEncryption(policy.Mode)}, nil
}

func (c *Client) DecryptInbound(ctx context.Context, rt Runtime, opts Options) (res DecryptResult, retErr error) {
	layer := strings.TrimSpace(opts.Layer)
	if layer == "" {
		layer = "full"
	}
	if layer != "full" && layer != "safechat" && layer != "ding" {
		return DecryptResult{}, fmt.Errorf("--layer 仅支持 full/safechat/ding")
	}
	dingCiphertext := strings.TrimSpace(opts.Ciphertext)
	if layer == "full" || layer == "safechat" {
		session, err := c.openSession(ctx, rt, opts, Policy{KeyServer: opts.KeyServer, AllowedRedirectHost: opts.AllowedRedirectHost})
		if err != nil {
			return DecryptResult{}, err
		}
		defer func() {
			if closeErr := closeSession(session); closeErr != nil {
				retErr = errors.Join(retErr, closeErr)
			}
		}()
		plain, err := session.Cipher.DecryptMessage(ctx, session.CorpID, session.StaffID, []byte(opts.Ciphertext))
		if err != nil {
			return DecryptResult{}, err
		}
		dingCiphertext = string(plain)
		if layer == "safechat" {
			return DecryptResult{Layer: layer, Plaintext: dingCiphertext, DingCiphertext: dingCiphertext}, nil
		}
	}
	data, err := rt.CallMCPWriteDataStrict("im", "batch_ding_decrypt_messages", map[string]any{
		"items": []map[string]any{{
			"messageId":      "manual",
			"dingCiphertext": dingCiphertext,
		}},
	})
	if err != nil {
		return DecryptResult{}, err
	}
	items := parseBatchDecryptResults(data)
	if len(items) == 0 {
		return DecryptResult{}, fmt.Errorf("im/batch_ding_decrypt_messages 未返回 plaintextContent")
	}
	item := items[0]
	if item.Status != "" && item.Status != "success" {
		return DecryptResult{}, fmt.Errorf("im/batch_ding_decrypt_messages 解密失败: %s", item.Reason)
	}
	plaintext := strings.TrimSpace(item.PlaintextContent)
	if plaintext == "" {
		return DecryptResult{}, fmt.Errorf("im/batch_ding_decrypt_messages 未返回 plaintextContent")
	}
	return DecryptResult{Layer: layer, Plaintext: plaintext, DingCiphertext: dingCiphertext, KeyVersion: item.KeyVersion}, nil
}

// dingDecryptItem pairs a normalized decrypt item with the server payload
// built from its SafeChat-layer plaintext, so a split retry reuses the local
// decrypt result instead of running the SafeChat cipher again.
type dingDecryptItem struct {
	source  BatchDecryptItem
	payload map[string]any
}

func (c *Client) BatchDecryptInbound(ctx context.Context, rt Runtime, opts Options, items []BatchDecryptItem) (res BatchDecryptResult, retErr error) {
	items = normalizeBatchDecryptItems(items)
	if len(items) == 0 {
		return BatchDecryptResult{}, nil
	}
	session, err := c.openSession(ctx, rt, opts, Policy{KeyServer: opts.KeyServer, AllowedRedirectHost: opts.AllowedRedirectHost})
	if err != nil {
		return BatchDecryptResult{}, err
	}
	defer func() {
		if closeErr := closeSession(session); closeErr != nil {
			retErr = errors.Join(retErr, closeErr)
		}
	}()
	dingItems := make([]dingDecryptItem, 0, len(items))
	result := BatchDecryptResult{}
	for _, item := range items {
		plain, err := session.Cipher.DecryptMessage(ctx, session.CorpID, session.StaffID, []byte(item.Ciphertext))
		if err != nil {
			result.Failures = append(result.Failures, BatchDecryptItemResult{
				MessageID:      item.MessageID,
				ConversationID: item.ConversationID,
				Status:         "failed",
				Reason:         "safechat_decrypt_failed",
			})
			continue
		}
		dingItems = append(dingItems, dingDecryptItem{
			source: item,
			payload: map[string]any{
				"messageId":      item.MessageID,
				"conversationId": item.ConversationID,
				"dingCiphertext": string(plain),
			},
		})
	}
	if len(dingItems) == 0 {
		return result, nil
	}
	c.decryptDingItems(ctx, rt, dingItems, &result)
	return result, nil
}

// decryptDingItems submits the Ding-layer ciphertexts in bounded chunks. A
// chunk failure stays isolated to its own items: the remaining chunks still
// decrypt and only the failed ones land in result.Failures.
func (c *Client) decryptDingItems(ctx context.Context, rt Runtime, items []dingDecryptItem, result *BatchDecryptResult) {
	for start := 0; start < len(items); start += batchDecryptChunkSize {
		end := start + batchDecryptChunkSize
		if end > len(items) {
			end = len(items)
		}
		c.decryptDingChunk(ctx, rt, items[start:end], result)
	}
}

func (c *Client) decryptDingChunk(ctx context.Context, rt Runtime, chunk []dingDecryptItem, result *BatchDecryptResult) {
	payloads := make([]map[string]any, 0, len(chunk))
	for _, item := range chunk {
		payloads = append(payloads, item.payload)
	}
	data, err := rt.CallMCPWriteDataStrict("im", "batch_ding_decrypt_messages", map[string]any{
		"items": payloads,
	})
	if err != nil {
		limit, isLimit := DetectBatchLimitExceeded(err)
		if len(chunk) > 1 && (limit.legacy || (!isLimit && isBatchDecryptLimitError(err))) {
			mid := len(chunk) / 2
			c.decryptDingChunk(ctx, rt, chunk[:mid], result)
			c.decryptDingChunk(ctx, rt, chunk[mid:], result)
			return
		}
		for _, item := range chunk {
			if isLimit {
				result.Failures = append(result.Failures, batchLimitFailure(item.source, limit))
				continue
			}
			result.Failures = append(result.Failures, BatchDecryptItemResult{
				MessageID:      item.source.MessageID,
				ConversationID: item.source.ConversationID,
				Status:         "failed",
				Reason:         batchDecryptFailedReason,
			})
		}
		return
	}
	result.Items = append(result.Items, parseBatchDecryptResults(data)...)
}

// isBatchDecryptLimitError reports whether the batch decrypt call failed
// specifically because the item count exceeded the server's single-batch
// limit. Only such an explicit signal justifies splitting a chunk smaller; a
// generic failure must not amplify into more requests.
func isBatchDecryptLimitError(err error) bool {
	var typed *apperrors.Error
	if !errors.As(err, &typed) {
		return false
	}
	if code := strings.TrimSpace(typed.ServerDiag.ServerErrorCode); code != "" && !strings.EqualFold(code, "PARAM_ERROR") {
		return false
	}
	for _, text := range []string{
		typed.Message,
		typed.Hint,
		typed.ServerDiag.ServerErrorCode,
		typed.ServerDiag.TechnicalDetail,
		typed.ServerDiag.FriendlyHint,
	} {
		if batchLimitSignal(text) {
			return true
		}
	}
	return false
}

func batchLimitFailure(source BatchDecryptItem, limit BatchLimitExceeded) BatchDecryptItemResult {
	return BatchDecryptItemResult{
		MessageID:      source.MessageID,
		ConversationID: source.ConversationID,
		Status:         "failed",
		Reason:         batchDecryptLimitExceededReason,
		ActualCount:    limit.ActualCount,
		MaxBatchSize:   limit.MaxBatchSize,
		Hint:           limit.Hint,
	}
}

func batchLimitSignal(text string) bool {
	lower := strings.ToLower(strings.ReplaceAll(strings.ReplaceAll(text, "_", " "), "-", " "))
	if strings.Contains(lower, "too many items") ||
		(containsAny(lower, "batch limit", "batch size") && containsAny(lower, "exceed", "too large", "limit reached")) {
		return true
	}
	if strings.Contains(text, "批量") && containsAny(text, "上限", "超限", "超过", "最大") {
		return true
	}
	return false
}

func containsAny(text string, needles ...string) bool {
	for _, needle := range needles {
		if strings.Contains(text, needle) {
			return true
		}
	}
	return false
}

func (c *Client) currentIdentity(ctx context.Context, rt Runtime, configDir string) (Identity, error) {
	if c != nil && c.IdentityWithRuntime != nil {
		return c.IdentityWithRuntime(ctx, rt, configDir)
	}
	if c != nil && c.Identity != nil {
		return c.Identity(ctx, configDir)
	}
	return Identity{}, fmt.Errorf("msgcrypto/message: identity provider is not configured")
}

func (c *Client) openSession(ctx context.Context, rt Runtime, opts Options, policy Policy) (*Session, error) {
	if c == nil || c.OpenSession == nil {
		return nil, fmt.Errorf("msgcrypto/message: SafeChat session provider is not configured")
	}
	keyServer := firstNonEmpty(policy.KeyServer, opts.KeyServer)
	redirectHost := firstNonEmpty(policy.AllowedRedirectHost, opts.AllowedRedirectHost)
	return c.OpenSession(ctx, SessionOptions{
		ConfigDir:           opts.ConfigDir,
		CLIVersion:          opts.CLIVersion,
		KeyServer:           keyServer,
		AllowedRedirectHost: redirectHost,
		KeystoreDir:         opts.KeystoreDir,
		Runtime:             rt,
	})
}

func closeSession(session *Session) error {
	if session != nil && session.Close != nil {
		return session.Close()
	}
	return nil
}

func (c *Client) policy(ctx context.Context, rt Runtime, corpID string, opts Options) (Policy, error) {
	key := policyCacheKey(corpID, opts)
	if c != nil && c.PolicyCache != nil {
		if policy, ok := c.PolicyCache.Get(key); ok {
			return policy, nil
		}
	}
	data, err := rt.CallMCPReadData("im", "get_message_crypto_policy", map[string]any{
		"openConversationId":     strings.TrimSpace(opts.OpenConversationID),
		"receiverOpenDingTalkId": strings.TrimSpace(opts.ReceiverOpenTalkID),
		"identity":               strings.TrimSpace(opts.Identity),
		"msgType":                strings.TrimSpace(opts.MsgType),
	})
	if err != nil {
		return Policy{}, err
	}
	policy, err := parsePolicy(data)
	if err != nil {
		return Policy{}, err
	}
	if c != nil && c.PolicyCache != nil {
		c.PolicyCache.Set(key, policy)
	}
	return policy, nil
}

type PolicyCache struct {
	now func() time.Time
	mu  sync.Mutex
	m   map[string]policyEntry
}

type policyEntry struct {
	policy    Policy
	expiresAt time.Time
}

func NewPolicyCache(now func() time.Time) *PolicyCache {
	if now == nil {
		now = time.Now
	}
	return &PolicyCache{now: now, m: map[string]policyEntry{}}
}

func (c *PolicyCache) Get(key string) (Policy, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	entry, ok := c.m[key]
	if !ok || !c.now().Before(entry.expiresAt) {
		delete(c.m, key)
		return Policy{}, false
	}
	return entry.policy, true
}

func (c *PolicyCache) Set(key string, policy Policy) {
	if policy.TTL <= 0 {
		return
	}
	c.mu.Lock()
	c.m[key] = policyEntry{policy: policy, expiresAt: c.now().Add(policy.TTL)}
	c.mu.Unlock()
}

func parsePolicy(data map[string]any) (Policy, error) {
	src := data
	if result, ok := data["result"].(map[string]any); ok {
		src = result
	}
	mode := strings.TrimSpace(stringField(src, "mode"))
	if mode == "" && isPlainPolicySuccessAck(src) {
		mode = ModeOff
	}
	if mode != ModeOff && mode != ModeThirdParty && mode != ModeRequired && mode != ModeDegraded {
		return Policy{}, fmt.Errorf("im/get_message_crypto_policy 返回未知 mode %q", mode)
	}
	return Policy{
		Mode:                mode,
		Provider:            firstNonEmpty(stringField(src, "provider"), "safechat"),
		KeyServer:           stringField(src, "keyServer"),
		AllowedRedirectHost: stringField(src, "allowedRedirectHost"),
		StaffIDTransform:    firstNonEmpty(stringField(src, "staffIdTransform"), "raw"),
		TTL:                 time.Duration(intField(src, "ttlSeconds")) * time.Second,
		Reason:              stringField(src, "reason"),
		FriendlyHint:        stringField(src, "friendlyHint"),
	}, nil
}

// isPlainPolicySuccessAck reports whether a policy response is a bare success
// acknowledgement carrying no policy payload. Only that shape may be read as
// mode=off for old servers; a response that omits mode but still carries a
// reason, hint or error field is a contract violation and fails closed instead
// of being silently downgraded to off.
func isPlainPolicySuccessAck(src map[string]any) bool {
	if src["success"] != true {
		return false
	}
	for _, key := range []string{
		"provider", "keyServer", "allowedRedirectHost", "staffIdTransform",
		"ttlSeconds", "reason", "errorCode", "errorMsg", "friendlyHint",
	} {
		if value, ok := src[key]; ok && value != nil && strings.TrimSpace(fmt.Sprint(value)) != "" {
			return false
		}
	}
	return true
}

func policyRequiresEncryption(mode string) bool {
	return mode == ModeRequired || mode == ModeThirdParty
}

func normalizeBatchDecryptItems(items []BatchDecryptItem) []BatchDecryptItem {
	out := make([]BatchDecryptItem, 0, len(items))
	seen := map[string]bool{}
	for _, item := range items {
		item.MessageID = strings.TrimSpace(item.MessageID)
		item.ConversationID = strings.TrimSpace(item.ConversationID)
		item.Ciphertext = strings.TrimSpace(item.Ciphertext)
		if item.MessageID == "" || item.Ciphertext == "" {
			continue
		}
		key := item.MessageID + "\x00" + item.ConversationID
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, item)
	}
	return out
}

func parseBatchDecryptResults(data map[string]any) []BatchDecryptItemResult {
	src := data
	if result, ok := data["result"].(map[string]any); ok {
		src = result
	}
	var raw []any
	for _, key := range []string{"items", "results", "messages"} {
		if arr, ok := src[key].([]any); ok {
			raw = arr
			break
		}
	}
	out := make([]BatchDecryptItemResult, 0, len(raw))
	for _, item := range raw {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		out = append(out, BatchDecryptItemResult{
			MessageID:        stringField(m, "messageId", "openMessageId", "msgId"),
			ConversationID:   stringField(m, "conversationId", "openConversationId"),
			Status:           firstNonEmpty(stringField(m, "status"), "success"),
			PlaintextContent: stringField(m, "plaintextContent", "plaintext"),
			KeyVersion:       intField(m, "keyVersion"),
			Reason:           stringField(m, "reason", "error"),
		})
	}
	return out
}

func policyCacheKey(corpID string, opts Options) string {
	return strings.Join([]string{corpID, opts.OpenConversationID, opts.ReceiverOpenTalkID, opts.Identity, opts.MsgType}, "\x00")
}

func stringField(data map[string]any, names ...string) string {
	for _, name := range names {
		if value, ok := data[name]; ok && value != nil {
			return strings.TrimSpace(fmt.Sprint(value))
		}
	}
	return ""
}

func intField(data map[string]any, names ...string) int {
	for _, name := range names {
		switch value := data[name].(type) {
		case int:
			return value
		case int64:
			return int(value)
		case float64:
			return int(value)
		case json.Number:
			if v, err := value.Int64(); err == nil {
				return int(v)
			}
		case string:
			var out int
			if _, err := fmt.Sscanf(value, "%d", &out); err == nil {
				return out
			}
		}
	}
	return 0
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if trimmed := strings.TrimSpace(value); trimmed != "" {
			return trimmed
		}
	}
	return ""
}
