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
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/testseam"
)

func TestCrossPlatformCoverageBuildNeedsYouNotifyRequest(t *testing.T) {
	bot := runnerOrcaBotInfo{ID: "bot-1", Name: "Codex Bot"}
	nowMs := int64(1_700_000_000_000)

	// Invalid status or empty UID ignored.
	if _, ok := buildNeedsYouNotifyRequest("b1", bot, orcaBotItemRecord{Status: "needs_you"}, nowMs); ok {
		t.Fatal("empty uid should be ignored")
	}
	if _, ok := buildNeedsYouNotifyRequest("b1", bot, orcaBotItemRecord{UID: "u1", Status: "done"}, nowMs); ok {
		t.Fatal("non-needs-you status should be ignored")
	}

	// Snoozed into the future is skipped.
	future := nowMs + 60_000
	if _, ok := buildNeedsYouNotifyRequest("b1", bot, orcaBotItemRecord{UID: "u1", Status: "needs_you", SnoozeMs: &future}, nowMs); ok {
		t.Fatal("future snoozed item should be skipped")
	}

	// Past snooze + question event + chat: prefix normalization.
	past := nowMs - 1_000
	req, ok := buildNeedsYouNotifyRequest("b1", bot, orcaBotItemRecord{
		UID:      "itm_1",
		Number:   7,
		Title:    "Confirm deployment",
		Status:   "needs-you",
		SnoozeMs: &past,
		Updated:  nowMs - 500,
		Chat: &struct {
			ID    string `json:"id"`
			Kind  string `json:"kind"`
			Title string `json:"title"`
			Gone  bool   `json:"gone"`
		}{ID: "chat:chat-abc", Kind: "chat", Title: "Deploy"},
		Question: &orcaBotItemQuestionRec{EventID: "ev_q1", Text: "Line 1\r\nLine 2"},
	}, nowMs)
	if !ok {
		t.Fatal("expected valid needs-you request")
	}
	if req.EventID != "item:itm_1:ev_q1" || req.ChatID != "chat-abc" || req.Title != "#7 Confirm deployment" || req.Summary != "Line 1\nLine 2" || req.OccurredAtMs != nowMs-500 {
		t.Fatalf("unexpected request: %+v", req)
	}

	// Fallback markers & summaries & gone chat.
	reqWait, ok := buildNeedsYouNotifyRequest("b1", bot, orcaBotItemRecord{
		UID:      "itm_2",
		Status:   "needs_you",
		LastEvID: "ev_last",
		Chat: &struct {
			ID    string `json:"id"`
			Kind  string `json:"kind"`
			Title string `json:"title"`
			Gone  bool   `json:"gone"`
		}{ID: "chat-gone", Gone: true},
		Wait: &struct {
			Text string `json:"text"`
			At   int64  `json:"at"`
		}{Text: "Waiting for approval"},
	}, nowMs)
	if !ok || reqWait.EventID != "item:itm_2:ev_last" || reqWait.ChatID != "" || reqWait.Summary != "Waiting for approval" || reqWait.OccurredAtMs != nowMs {
		t.Fatalf("unexpected wait fallback request: %+v", reqWait)
	}

	reqDesc, ok := buildNeedsYouNotifyRequest("b1", bot, orcaBotItemRecord{
		UID:     "itm_3",
		Status:  "needs_you",
		Version: 4,
		Desc:    "Description body",
	}, nowMs)
	if !ok || reqDesc.EventID != "item:itm_3:v4" || reqDesc.Summary != "Description body" {
		t.Fatalf("unexpected desc fallback: %+v", reqDesc)
	}

	reqTitle, ok := buildNeedsYouNotifyRequest("b1", bot, orcaBotItemRecord{
		UID:    "itm_4",
		Status: "needs_you",
		Title:  "Only title",
	}, nowMs)
	if !ok || reqTitle.Summary != "Only title" {
		t.Fatalf("unexpected title fallback: %+v", reqTitle)
	}

	reqDefault, ok := buildNeedsYouNotifyRequest("b1", bot, orcaBotItemRecord{
		UID:    "itm_5",
		Status: "needs_you",
	}, nowMs)
	if !ok || reqDefault.Summary == "" {
		t.Fatalf("unexpected default fallback: %+v", reqDefault)
	}
}

func TestCrossPlatformCoverageBuildDoneItemNotifyRequestAndDetail(t *testing.T) {
	bot := runnerOrcaBotInfo{ID: "bot-1", Name: "Codex Bot"}
	nowMs := int64(1_700_000_000_000)

	// Invalid status / empty UID ignored.
	if _, ok := buildDoneItemNotifyRequest("b1", bot, orcaBotItemRecord{UID: "", Status: "done"}, "", nowMs); ok {
		t.Fatal("empty uid must be ignored")
	}
	if _, ok := buildDoneItemNotifyRequest("b1", bot, orcaBotItemRecord{UID: "u1", Status: "in_progress"}, "", nowMs); ok {
		t.Fatal("non-done status must be ignored")
	}

	// ClosedAt marker + closeNote + numbered title + chat normalization.
	req1, ok := buildDoneItemNotifyRequest("b1", bot, orcaBotItemRecord{
		UID:       "u1",
		Number:    3,
		Title:     "预发回归验证",
		Status:    "done",
		CloseNote: "全部单测通过。",
		ClosedAt:  nowMs - 200,
		Chat: &struct {
			ID    string `json:"id"`
			Kind  string `json:"kind"`
			Title string `json:"title"`
			Gone  bool   `json:"gone"`
		}{ID: "chat:chat-done-1"},
	}, "ignored comment", nowMs)
	if !ok || req1.Kind != runnerNotifyKindBotReport || !isDoneItemNotifyRequest(req1) ||
		req1.EventID != fmt.Sprintf("item:u1:done:%d", nowMs-200) || req1.Title != "#3 预发回归验证" ||
		req1.Summary != "全部单测通过。" || req1.ChatID != "chat-done-1" || req1.OccurredAtMs != nowMs-200 {
		t.Fatalf("unexpected done item request: %+v", req1)
	}

	// Fallback markers (lastEventId -> version) and fallback summaries (closeComment -> doneMeans -> desc -> title -> default) + gone chat.
	req2, ok := buildDoneItemNotifyRequest("b1", bot, orcaBotItemRecord{
		UID:      "u2",
		Status:   "done",
		LastEvID: "e15",
		Updated:  nowMs - 100,
		Chat: &struct {
			ID    string `json:"id"`
			Kind  string `json:"kind"`
			Title string `json:"title"`
			Gone  bool   `json:"gone"`
		}{ID: "chat-gone", Gone: true},
	}, "Bot closing summary", nowMs)
	if !ok || req2.EventID != "item:u2:done:e15" || req2.Summary != "Bot closing summary" || req2.ChatID != "" || req2.OccurredAtMs != nowMs-100 {
		t.Fatalf("unexpected closeComment fallback: %+v", req2)
	}

	req3, ok := buildDoneItemNotifyRequest("b1", bot, orcaBotItemRecord{
		UID:       "u3",
		Status:    "done",
		Version:   5,
		DoneMeans: "验收标准已满足",
	}, "", nowMs)
	if !ok || req3.EventID != "item:u3:done:v5" || req3.Summary != "验收标准已满足" || req3.OccurredAtMs != nowMs {
		t.Fatalf("unexpected doneMeans fallback: %+v", req3)
	}

	req4, ok := buildDoneItemNotifyRequest("b1", bot, orcaBotItemRecord{
		UID:    "u4",
		Status: "done",
		Desc:   "Item description",
	}, "", nowMs)
	if !ok || req4.Summary != "Item description" {
		t.Fatalf("unexpected desc fallback: %+v", req4)
	}

	req5, ok := buildDoneItemNotifyRequest("b1", bot, orcaBotItemRecord{
		UID:    "u5",
		Status: "done",
		Title:  "Only title",
	}, "", nowMs)
	if !ok || req5.Summary != "Only title" {
		t.Fatalf("unexpected title fallback: %+v", req5)
	}

	req6, ok := buildDoneItemNotifyRequest("b1", bot, orcaBotItemRecord{
		UID:    "u6",
		Status: "done",
	}, "", nowMs)
	if !ok || req6.Summary == "" {
		t.Fatalf("unexpected default summary fallback: %+v", req6)
	}

	// listBotDoneItems and inspectDoneItemDetail edge cases.
	f := scriptedOrca(t,
		orcaFailure("bot item list --bot bot-1 --status done --limit 20", "runtime_error"),
		orcaOK("bot item list --bot bot-1 --status done --limit 20", `{"items":"bad"}`),
		orcaFailure("bot item show u-err", "runtime_error"),
		orcaOK("bot item show u-bad", `{"events":"bad"}`),
		orcaOK("bot item show u-owner", `{"events":[
			{"kind":"commented","actor":{"kind":"bot"},"data":{"text":"working"}},
			{"kind":"status","actor":{"kind":"owner"},"data":{"to":"done"}}
		]}`),
		orcaOK("bot item show u-bot", `{"events":[
			{"kind":"commented","actor":{"kind":"bot"},"data":{"text":"已完成全部验证，可合并。"}},
			{"kind":"status","actor":{"kind":"bot"},"data":{"to":"done"}}
		]}`),
	)
	if _, ok := f.listBotDoneItems(context.Background(), "bot-1"); ok {
		t.Fatal("expected failure on done item list error")
	}
	if _, ok := f.listBotDoneItems(context.Background(), "bot-1"); ok {
		t.Fatal("expected failure on done item list malformed json")
	}
	if owner, comment, ok := f.inspectDoneItemDetail(context.Background(), "u-err"); ok || owner || comment != "" {
		t.Fatalf("show error = (%v, %q, %v)", owner, comment, ok)
	}
	if owner, comment, ok := f.inspectDoneItemDetail(context.Background(), "u-bad"); ok || owner || comment != "" {
		t.Fatalf("show malformed = (%v, %q, %v)", owner, comment, ok)
	}
	if owner, comment, ok := f.inspectDoneItemDetail(context.Background(), "u-owner"); !ok || !owner || comment != "" {
		t.Fatalf("owner closed = (%v, %q, %v)", owner, comment, ok)
	}
	if owner, comment, ok := f.inspectDoneItemDetail(context.Background(), "u-bot"); !ok || owner || comment != "已完成全部验证，可合并。" {
		t.Fatalf("bot closed = (%v, %q, %v)", owner, comment, ok)
	}
}

func TestCrossPlatformCoverageBuildAutomationRunNotifyRequest(t *testing.T) {
	bot := runnerOrcaBotInfo{ID: "bot-1", Name: "Codex Bot"}
	nowMs := int64(1_700_000_000_000)
	auto := orcaAutomationRecord{
		ID:      "auto-1",
		Name:    "Morning Digest",
		Enabled: true,
		Bot: &struct {
			BotID string `json:"botId"`
			Chat  *struct {
				SessionID string `json:"sessionId"`
				Title     string `json:"title"`
			} `json:"chat"`
		}{
			BotID: "bot-1",
			Chat: &struct {
				SessionID string `json:"sessionId"`
				Title     string `json:"title"`
			}{SessionID: "chat:fallback-chat"},
		},
	}

	// Ignored cases: empty ID, manual trigger, skipped_*, pending, dispatched without waiting, quiet waiting, short waiting.
	for _, run := range []orcaAutomationRunRecord{
		{ID: "", Trigger: "scheduled", Status: "completed"},
		{ID: "r1", Trigger: "manual", Status: "completed"},
		{ID: "r2", Trigger: "scheduled", Status: "skipped_precheck"},
		{ID: "r3", Trigger: "scheduled", Status: "pending"},
		{ID: "r4", Trigger: "scheduled", Status: "dispatched"},
		{ID: "r5", Trigger: "scheduled", Status: "dispatched", Waiting: &struct {
			On    string `json:"on"`
			Since int64  `json:"since"`
			What  string `json:"what"`
		}{On: "quiet", Since: nowMs - 120_000}},
		{ID: "r6", Trigger: "scheduled", Status: "dispatched", Waiting: &struct {
			On    string `json:"on"`
			Since int64  `json:"since"`
			What  string `json:"what"`
		}{On: "permission", Since: nowMs - 10_000}},
	} {
		if _, ok := buildAutomationRunNotifyRequest("b1", bot, auto, run, nowMs); ok {
			t.Fatalf("expected run %+v to be ignored", run)
		}
	}

	// Completed with object outputSnapshot (real Orca format) and explicit chatSessionId.
	reqDone, ok := buildAutomationRunNotifyRequest("b1", bot, auto, orcaAutomationRunRecord{
		ID:             "run-1",
		Trigger:        "scheduled",
		Status:         "completed",
		ScheduledFor:   nowMs - 5_000,
		ChatSessionID:  "chat:run-chat-1",
		OutputSnapshot: json.RawMessage(`{"format":"plain_text","content":"  All checks passed.\r\n\r\n2 PRs merged.  ","truncated":false}`),
	}, nowMs)
	if !ok || reqDone.Kind != runnerNotifyKindAutomationCompleted || reqDone.EventID != "auto:auto-1:run-1:completed" ||
		reqDone.ChatID != "run-chat-1" || reqDone.Summary != "All checks passed.\n\n2 PRs merged." || reqDone.Title != "Morning Digest" {
		t.Fatalf("unexpected completed request: %+v", reqDone)
	}

	// Completed with plain string outputSnapshot & null/non-string fallback.
	if got := extractOrcaRunTextField(json.RawMessage(`"plain text"`)); got != "plain text" {
		t.Fatalf("plain outputSnapshot = %q", got)
	}
	if got := extractOrcaRunTextField(json.RawMessage(`null`)); got != "" {
		t.Fatalf("null outputSnapshot = %q", got)
	}
	if got := extractOrcaRunTextField(json.RawMessage(`{"format":"plain_text"}`)); got != "" {
		t.Fatalf("empty object outputSnapshot = %q", got)
	}

	// Completed fallback summary + fallback title from run + fallback chat from automation.bot.chat + occurredAt fallback.
	autoNoName := auto
	autoNoName.Name = ""
	reqDoneFallback, ok := buildAutomationRunNotifyRequest("b1", bot, autoNoName, orcaAutomationRunRecord{
		ID:      "run-2",
		Title:   "Run Title",
		Trigger: "event",
		Status:  "completed",
	}, nowMs)
	if !ok || reqDoneFallback.Title != "Run Title" || reqDoneFallback.ChatID != "fallback-chat" || reqDoneFallback.OccurredAtMs != nowMs || reqDoneFallback.Summary == "" {
		t.Fatalf("unexpected completed fallback: %+v", reqDoneFallback)
	}

	// dispatch_failed with string error, object error, and without error.
	reqFail, ok := buildAutomationRunNotifyRequest("b1", bot, auto, orcaAutomationRunRecord{
		ID:      "run-3",
		Trigger: "scheduled",
		Status:  "dispatch_failed",
		Error:   json.RawMessage(`{"message":"agent crashed"}`),
	}, nowMs)
	if !ok || reqFail.Kind != runnerNotifyKindAutomationFailed || reqFail.Summary != "agent crashed" {
		t.Fatalf("unexpected failed request: %+v", reqFail)
	}
	reqFailDefault, ok := buildAutomationRunNotifyRequest("b1", bot, auto, orcaAutomationRunRecord{
		ID:      "run-4",
		Trigger: "scheduled",
		Status:  "dispatch_failed",
		Error:   json.RawMessage(`null`),
	}, nowMs)
	if !ok || reqFailDefault.Summary == "" {
		t.Fatalf("unexpected failed default: %+v", reqFailDefault)
	}

	// Waiting permission & question (with and without what) emit waitingOn metadata.
	since := nowMs - 60_000
	reqPerm, ok := buildAutomationRunNotifyRequest("b1", bot, auto, orcaAutomationRunRecord{
		ID:      "run-5",
		Trigger: "scheduled",
		Status:  "dispatched",
		Waiting: &struct {
			On    string `json:"on"`
			Since int64  `json:"since"`
			What  string `json:"what"`
		}{On: "permission", Since: since},
	}, nowMs)
	if !ok || reqPerm.Kind != runnerNotifyKindAutomationWaiting || reqPerm.EventID != fmt.Sprintf("auto:auto-1:run-5:waiting:permission:%d", since) || reqPerm.OccurredAtMs != since || reqPerm.Summary == "" || !strings.Contains(reqPerm.MetaJSON, `"waitingOn":"permission"`) {
		t.Fatalf("unexpected permission wait: %+v", reqPerm)
	}

	reqQ, ok := buildAutomationRunNotifyRequest("b1", bot, auto, orcaAutomationRunRecord{
		ID:      "run-6",
		Trigger: "event",
		Status:  "dispatched",
		Waiting: &struct {
			On    string `json:"on"`
			Since int64  `json:"since"`
			What  string `json:"what"`
		}{On: "question", Since: since},
	}, nowMs)
	if !ok || reqQ.Kind != runnerNotifyKindAutomationWaiting || reqQ.Summary == "" || !strings.Contains(reqQ.MetaJSON, `"waitingOn":"question"`) {
		t.Fatalf("unexpected question wait: %+v", reqQ)
	}

	// Sanitize multiline: preserves indentation, collapses excess blank lines, strips control chars, truncates.
	if got := sanitizeOrcaNotifyMultiline("abcdef", 3); got != "abc…" {
		t.Fatalf("sanitizeOrcaNotifyMultiline truncate = %q", got)
	}
	if got := sanitizeOrcaNotifyMultiline("\n\n```go\n    fmt.Println(\"hi\")\x00\n\n\n\n```\n", 0); got != "```go\n    fmt.Println(\"hi\")\n\n```" {
		t.Fatalf("sanitizeOrcaNotifyMultiline markdown = %q", got)
	}
}

func TestCrossPlatformCoverageRegisterProactiveBotChatSessionP01(t *testing.T) {
	dir := t.TempDir()
	sessionPath := filepath.Join(dir, "orca-sessions.json")
	f := &orcaForwarder{
		bin:         "orca",
		bot:         "bot-default",
		localRunner: true,
		sessions:    newOpencodeSessions(sessionPath),
	}
	w := &runnerWorker{
		binding: runnerBinding{BindingID: "b1", Channel: "orca", Profile: "p1"},
		fwd:     f,
	}

	// Invalid IDs fail.
	if _, err := w.registerProactiveBotChatSession("bad bot", "chat-1"); err == nil {
		t.Fatal("expected invalid bot/chat error")
	}

	// Missing sessions map fails closed.
	wNoSess := &runnerWorker{fwd: &orcaForwarder{bin: "orca"}}
	if _, err := wNoSess.registerProactiveBotChatSession("bot-default", "chat-1"); !errors.Is(err, errRunnerResumeStrictFailed) {
		t.Fatalf("expected strict resume err without sessions, got %v", err)
	}

	// Disk persistence failure rolls back in-memory issued state.
	testseam.Swap(t, &connectSessionRename, func(_, _ string) error {
		return errors.New("disk full")
	})
	if _, err := w.registerProactiveBotChatSession("bot-default", "chat-1"); err == nil {
		t.Fatal("expected persist error")
	}
	if w.issued["orca-bot:bot-default:chat-1"] != "" || w.issued["chat-1"] != "" {
		t.Fatalf("memory state must be rolled back on persist failure: %+v", w.issued)
	}

	// Restore real rename: persists both full ID and plain default-bot chat ID.
	testseam.Swap(t, &connectSessionRename, os.Rename)
	fullID, err := w.registerProactiveBotChatSession("bot-default", "chat:chat-1")
	if err != nil || fullID != "orca-bot:bot-default:chat-1" {
		t.Fatalf("registerProactiveBotChatSession = (%q, %v)", fullID, err)
	}
	// Idempotent second call succeeds without error.
	if again, err := w.registerProactiveBotChatSession("bot-default", "chat-1"); err != nil || again != fullID {
		t.Fatalf("second register = (%q, %v)", again, err)
	}

	// Fenced chat is never overwritten.
	w.issued["orca-bot:bot-default:chat-fenced"] = "fenced"
	if _, err := w.registerProactiveBotChatSession("bot-default", "chat-fenced"); !errors.Is(err, errProactiveBotChatFenced) {
		t.Fatalf("expected errProactiveBotChatFenced, got %v", err)
	}
	if w.issued["orca-bot:bot-default:chat-fenced"] != "fenced" {
		t.Fatal("fenced marker must remain intact")
	}

	// Verify disk persistence survives worker restart and passes strict resume lookup.
	wRestarted := &runnerWorker{
		binding: runnerBinding{BindingID: "b1", Channel: "orca", Profile: "p1"},
		fwd: &orcaForwarder{
			bin:         "orca",
			bot:         "bot-default",
			localRunner: true,
			sessions:    newOpencodeSessions(sessionPath),
		},
	}
	s := runnerSessions(wRestarted.fwd, "")
	s.mu.Lock()
	wRestarted.ensureIssuedLoadedLocked(s)
	gotFull := wRestarted.issued["orca-bot:bot-default:chat-1"]
	gotPlain := wRestarted.issued["chat-1"]
	s.mu.Unlock()
	if gotFull != "1" || gotPlain != "1" {
		t.Fatalf("restarted issued map missing entries: full=%q plain=%q", gotFull, gotPlain)
	}
}

func TestCrossPlatformCoverageOrcaNotifyLedgerPersistenceAndPruning(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "orca-notify-state.json")

	// Missing file -> fresh state.
	st := loadOrcaNotifyLedger(path)
	if st.BaselineDone || len(st.SeenEvents) != 0 || len(st.Pending) != 0 {
		t.Fatalf("unexpected fresh state: %+v", st)
	}

	// Corrupt JSON / wrong version -> fresh state.
	if err := os.WriteFile(path, []byte("{bad"), 0o600); err != nil {
		t.Fatal(err)
	}
	if loadOrcaNotifyLedger(path).BaselineDone {
		t.Fatal("corrupt ledger should reset")
	}
	if err := os.WriteFile(path, []byte(`{"version":99,"baselineDone":true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if loadOrcaNotifyLedger(path).BaselineDone {
		t.Fatal("mismatched version should reset")
	}
	// Valid JSON with nil maps initializes maps.
	if err := os.WriteFile(path, []byte(`{"version":1,"baselineDone":true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	loaded := loadOrcaNotifyLedger(path)
	if !loaded.BaselineDone || loaded.SeenEvents == nil || loaded.Pending == nil {
		t.Fatalf("expected initialized maps: %+v", loaded)
	}

	// Pruning seen events and pending outbox preserves newest & deterministic order.
	for i := 0; i < orcaNotifyMaxSeenEvents+5; i++ {
		ts := int64(i / 2)
		loaded.SeenEvents[fmt.Sprintf("ev-%04d", i)] = ts
	}
	for i := 0; i < orcaNotifyMaxOutbox+5; i++ {
		ts := int64(i / 2)
		id := fmt.Sprintf("pend-%03d", i)
		loaded.Pending[id] = &orcaNotifyPendingItem{
			Request: runnerNotifyRequest{EventID: id, OccurredAtMs: ts},
		}
	}
	if err := saveOrcaNotifyLedger(path, loaded); err != nil {
		t.Fatalf("saveOrcaNotifyLedger err = %v", err)
	}
	reloaded := loadOrcaNotifyLedger(path)
	if len(reloaded.SeenEvents) != orcaNotifyMaxSeenEvents || len(reloaded.Pending) != orcaNotifyMaxOutbox {
		t.Fatalf("pruned sizes = (%d, %d)", len(reloaded.SeenEvents), len(reloaded.Pending))
	}
}

func TestCrossPlatformCoverageOrcaNotifyScannersPaginationAndErrors(t *testing.T) {
	// Paginated needs-you items + duplicate cursor stop + max pages stop.
	f := scriptedOrca(t,
		orcaOK("bot item list --bot bot-1 --status needs-you --limit 50", `{"items":[{"uid":"u1","status":"needs_you"}],"nextCursor":"c1"}`),
		orcaOK("bot item list --bot bot-1 --status needs-you --limit 50 --cursor c1", `{"items":[{"uid":"u2","status":"needs_you"}],"nextCursor":"c1"}`),
	)
	items, ok := f.listBotNeedsYouItems(context.Background(), "bot-1")
	if !ok || len(items) != 2 {
		t.Fatalf("paginated items = (%d, %v)", len(items), ok)
	}

	// Max pages cap.
	var maxSteps []orcaStep
	for i := 0; i < orcaNotifyMaxPages; i++ {
		cmd := "bot item list --bot bot-1 --status needs-you --limit 50"
		if i > 0 {
			cmd += fmt.Sprintf(" --cursor p%d", i)
		}
		maxSteps = append(maxSteps, orcaOK(cmd, fmt.Sprintf(`{"items":[{"uid":"u%d","status":"needs_you"}],"nextCursor":"p%d"}`, i, i+1)))
	}
	fMax := scriptedOrca(t, maxSteps...)
	items, ok = fMax.listBotNeedsYouItems(context.Background(), "bot-1")
	if !ok || len(items) != orcaNotifyMaxPages {
		t.Fatalf("max pages items = (%d, %v)", len(items), ok)
	}

	// Error & malformed JSON in items / automations / runs.
	fBad := scriptedOrca(t,
		orcaFailure("bot item list --bot bot-1 --status needs-you --limit 50", "runtime_error"),
		orcaOK("bot item list --bot bot-1 --status needs-you --limit 50", `{"items":"bad"}`),
		orcaFailure("automations list", "runtime_error"),
		orcaOK("automations list", `{"automations":"bad"}`),
		orcaFailure("automations runs --id a1 --limit 20", "runtime_error"),
		orcaOK("automations runs --id a1 --limit 20", `{"runs":"bad"}`),
	)
	if _, ok := fBad.listBotNeedsYouItems(context.Background(), "bot-1"); ok {
		t.Fatal("expected failure on item list error")
	}
	if _, ok := fBad.listBotNeedsYouItems(context.Background(), "bot-1"); ok {
		t.Fatal("expected failure on item list malformed json")
	}
	if _, ok := fBad.listLocalBotAutomations(context.Background(), map[string]runnerOrcaBotInfo{"bot-1": {ID: "bot-1"}}); ok {
		t.Fatal("expected failure on automations list error")
	}
	if _, ok := fBad.listLocalBotAutomations(context.Background(), map[string]runnerOrcaBotInfo{"bot-1": {ID: "bot-1"}}); ok {
		t.Fatal("expected failure on automations list malformed json")
	}
	if _, ok := fBad.listAutomationRuns(context.Background(), "a1"); ok {
		t.Fatal("expected failure on runs error")
	}
	if _, ok := fBad.listAutomationRuns(context.Background(), "a1"); ok {
		t.Fatal("expected failure on runs malformed json")
	}

	// Filtering automations: only enabled + owned local bot + non-empty ID.
	fAuto := scriptedOrca(t, orcaOK("automations list", `{"automations":[
		{"id":"a-ok","name":"Good","enabled":true,"bot":{"botId":"bot-1"}},
		{"id":"a-off","name":"Off","enabled":false,"bot":{"botId":"bot-1"}},
		{"id":"a-nobot","name":"Plain","enabled":true},
		{"id":"a-foreign","name":"Foreign","enabled":true,"bot":{"botId":"bot-other"}},
		{"id":"","name":"Empty","enabled":true,"bot":{"botId":"bot-1"}}
	]}`))
	autos, ok := fAuto.listLocalBotAutomations(context.Background(), map[string]runnerOrcaBotInfo{"bot-1": {ID: "bot-1"}})
	if !ok || len(autos) != 1 || autos[0].ID != "a-ok" {
		t.Fatalf("filtered automations = (%+v, %v)", autos, ok)
	}
}

func TestCrossPlatformCoverageCollectProactiveEventsEdgeCases(t *testing.T) {
	nowMs := int64(1_700_000_000_000)
	w := &runnerWorker{binding: runnerBinding{BindingID: "b1", Channel: "orca", Profile: "p1"}}

	// Bots unavailable -> not complete.
	fUnavail := scriptedOrca(t, orcaFailure("bot list", "runtime_error"))
	if _, _, complete := w.collectProactiveEvents(context.Background(), fUnavail, nil, nowMs); complete {
		t.Fatal("unavailable bots must return complete=false")
	}

	// Only paused bots -> empty, complete=true.
	fPaused := scriptedOrca(t, orcaOK("bot list", `{"bots":[{"id":"bot-p","name":"Paused","paused":true}]}`))
	if evs, _, complete := w.collectProactiveEvents(context.Background(), fPaused, nil, nowMs); !complete || len(evs) != 0 {
		t.Fatalf("paused only = (%d, %v)", len(evs), complete)
	}

	// Partial failures (item list fail + done list fail + runs fail) & dedup + sorting.
	fPartial := scriptedOrca(t,
		orcaOK("bot list", `{"bots":[{"id":"bot-1","name":"B1"},{"id":"bot-2","name":"B2"}]}`),
		orcaFailure("bot item list --bot bot-1 --status needs-you --limit 50", "runtime_error"),
		orcaFailure("bot item list --bot bot-1 --status done --limit 20", "runtime_error"),
		orcaOK("bot item list --bot bot-2 --status needs-you --limit 50", `{"items":[
			{"uid":"u1","status":"needs_you","lastEventId":"e1","title":"T1"},
			{"uid":"u1","status":"needs_you","lastEventId":"e1","title":"T1 dup"}
		]}`),
		orcaOK("bot item list --bot bot-2 --status done --limit 20", `{"items":[
			{"uid":"d1","status":"done","closedAt":1700000000000,"title":"D1","closeNote":"Done!"},
			{"uid":"d1","status":"done","closedAt":1700000000000,"title":"D1 dup"},
			{"uid":"","status":"done","title":"Invalid"}
		]}`),
		orcaOK("automations list", `{"automations":[
			{"id":"a1","name":"A1","enabled":true,"bot":{"botId":"bot-1"}},
			{"id":"a2","name":"A2","enabled":true,"bot":{"botId":"bot-2"}}
		]}`),
		orcaFailure("automations runs --id a1 --limit 20", "runtime_error"),
		orcaOK("automations runs --id a2 --limit 20", `{"runs":[
			{"id":"r1","trigger":"scheduled","status":"completed","outputSnapshot":"ok"},
			{"id":"r1","trigger":"scheduled","status":"completed","outputSnapshot":"dup"}
		]}`),
		orcaOK("worktree ps", `{"worktrees":[]}`),
	)
	evs, _, complete := w.collectProactiveEvents(context.Background(), fPartial, nil, nowMs)
	if complete || len(evs) != 3 || evs[0].EventID != "auto:a2:r1:completed" || evs[1].EventID != "item:d1:done:1700000000000" || evs[2].EventID != "item:u1:e1" {
		t.Fatalf("partial scan = (%+v, %v)", evs, complete)
	}

	// Automations list failure sets complete=false (use fresh worker to bypass cache from previous scan).
	wAutoFail := &runnerWorker{binding: runnerBinding{BindingID: "b1", Channel: "orca", Profile: "p1"}}
	fAutoFail := scriptedOrca(t,
		orcaOK("bot list", `{"bots":[{"id":"bot-1","name":"B1"}]}`),
		orcaOK("bot item list --bot bot-1 --status needs-you --limit 50", `{"items":[]}`),
		orcaOK("bot item list --bot bot-1 --status done --limit 20", `{"items":[]}`),
		orcaFailure("automations list", "runtime_error"),
		orcaOK("worktree ps", `{"worktrees":[]}`),
	)
	if _, _, complete := wAutoFail.collectProactiveEvents(context.Background(), fAutoFail, nil, nowMs); complete {
		t.Fatal("automations list failure must set complete=false")
	}

	// Automation roster cache avoids redundant automations list calls within TTL.
	wCache := &runnerWorker{binding: runnerBinding{BindingID: "b1", Channel: "orca", Profile: "p1"}}
	fCache := scriptedOrca(t,
		orcaOK("bot list", `{"bots":[{"id":"bot-1","name":"B1"}]}`),
		orcaOK("bot item list --bot bot-1 --status needs-you --limit 50", `{"items":[]}`),
		orcaOK("bot item list --bot bot-1 --status done --limit 20", `{"items":[]}`),
		orcaOK("automations list", `{"automations":[{"id":"a1","name":"A1","enabled":true,"bot":{"botId":"bot-1"}}]}`),
		orcaOK("automations runs --id a1 --limit 20", `{"runs":[]}`),
		orcaOK("worktree ps", `{"worktrees":[]}`),
		// Second scan 10s later skips `automations list` and hits cached a1 directly.
		orcaOK("bot list", `{"bots":[{"id":"bot-1","name":"B1"}]}`),
		orcaOK("bot item list --bot bot-1 --status needs-you --limit 50", `{"items":[]}`),
		orcaOK("bot item list --bot bot-1 --status done --limit 20", `{"items":[]}`),
		orcaOK("automations runs --id a1 --limit 20", `{"runs":[]}`),
		orcaOK("worktree ps", `{"worktrees":[]}`),
	)
	if _, _, complete := wCache.collectProactiveEvents(context.Background(), fCache, nil, nowMs); !complete {
		t.Fatal("initial cached scan must succeed")
	}
	if _, _, complete := wCache.collectProactiveEvents(context.Background(), fCache, nil, nowMs+10_000); !complete {
		t.Fatal("cached scan within TTL must succeed without calling automations list again")
	}

	// Context cancellation mid-bot loop (before done list and before next bot) and mid-automation loop.
	ctx1, cancel1 := context.WithCancel(context.Background())
	fCancel1 := &orcaForwarder{bin: "orca"}
	step1 := 0
	testseam.Swap(t, &orcaExecCommand, func(_ context.Context, _ string, _ ...string) *exec.Cmd {
		step1++
		if step1 == 1 {
			fCancel1.env = []string{`ORCA_TEST_RESPONSE={"ok":true,"result":{"bots":[{"id":"bot-1","name":"B1"},{"id":"bot-2","name":"B2"}]}}`}
		} else {
			cancel1()
			fCancel1.env = []string{`ORCA_TEST_RESPONSE={"ok":true,"result":{"items":[]}}`}
		}
		return exec.CommandContext(context.Background(), "sh", "-c", `printf '%s' "$ORCA_TEST_RESPONSE"`)
	})
	if _, _, complete := w.collectProactiveEvents(ctx1, fCancel1, nil, nowMs); complete {
		t.Fatal("canceled ctx mid-item loop must return false")
	}

	ctx1b, cancel1b := context.WithCancel(context.Background())
	fCancel1b := &orcaForwarder{bin: "orca"}
	step1b := 0
	testseam.Swap(t, &orcaExecCommand, func(_ context.Context, _ string, _ ...string) *exec.Cmd {
		step1b++
		switch step1b {
		case 1:
			fCancel1b.env = []string{`ORCA_TEST_RESPONSE={"ok":true,"result":{"bots":[{"id":"bot-1","name":"B1"},{"id":"bot-2","name":"B2"}]}}`}
		case 2:
			fCancel1b.env = []string{`ORCA_TEST_RESPONSE={"ok":true,"result":{"items":[]}}`}
		default:
			cancel1b()
			fCancel1b.env = []string{`ORCA_TEST_RESPONSE={"ok":true,"result":{"items":[]}}`}
		}
		return exec.CommandContext(context.Background(), "sh", "-c", `printf '%s' "$ORCA_TEST_RESPONSE"`)
	})
	if _, _, complete := w.collectProactiveEvents(ctx1b, fCancel1b, nil, nowMs); complete {
		t.Fatal("canceled ctx before second bot must return false")
	}

	ctx2, cancel2 := context.WithCancel(context.Background())
	fCancel2 := &orcaForwarder{bin: "orca"}
	step := 0
	testseam.Swap(t, &orcaExecCommand, func(_ context.Context, _ string, _ ...string) *exec.Cmd {
		step++
		switch step {
		case 1:
			fCancel2.env = []string{`ORCA_TEST_RESPONSE={"ok":true,"result":{"bots":[{"id":"bot-1","name":"B1"}]}}`}
		case 2, 3:
			fCancel2.env = []string{`ORCA_TEST_RESPONSE={"ok":true,"result":{"items":[]}}`}
		case 4:
			fCancel2.env = []string{`ORCA_TEST_RESPONSE={"ok":true,"result":{"automations":[{"id":"a1","name":"A1","enabled":true,"bot":{"botId":"bot-1"}},{"id":"a2","name":"A2","enabled":true,"bot":{"botId":"bot-1"}}]}}`}
		default:
			cancel2()
			fCancel2.env = []string{`ORCA_TEST_RESPONSE={"ok":true,"result":{"runs":[]}}`}
		}
		return exec.CommandContext(context.Background(), "sh", "-c", `printf '%s' "$ORCA_TEST_RESPONSE"`)
	})
	if _, _, complete := w.collectProactiveEvents(ctx2, fCancel2, nil, nowMs); complete {
		t.Fatal("canceled ctx mid-runs loop must return false")
	}
}

func TestCrossPlatformCoverageOrcaProactiveNotifyCycleAndLoop(t *testing.T) {
	cfgDir := t.TempDir()
	testseam.Swap(t, &runnerConfigDir, func() string { return cfgDir })
	now := time.Unix(1_700_000_000, 0)
	testseam.Swap(t, &runnerNow, func() time.Time { return now })
	testseam.Swap(t, &orcaNotifyRetryBase, 10*time.Second)
	testseam.Swap(t, &orcaNotifyRetryMax, 25*time.Second)

	sessionPath := filepath.Join(cfgDir, "orca-sessions.json")
	client := &stubRunnerBridgeClient{orcaBotsEnabled: true, proactiveNotifyEnabled: true}
	f := &orcaForwarder{bin: "orca", localRunner: true, sessions: newOpencodeSessions(sessionPath)}
	w := &runnerWorker{
		binding:                runnerBinding{BindingID: "b-notify", Channel: "orca", Profile: "p1"},
		client:                 client,
		fwd:                    f,
		proactiveNotifyTrigger: make(chan struct{}, 1),
	}
	ledgerPath := w.proactiveNotifyLedgerPath()
	ledger := newOrcaNotifyLedgerState()

	// Disabled -> no-op.
	w.runOrcaProactiveNotifyCycle(context.Background(), f, ledger, ledgerPath)
	if ledger.BaselineDone {
		t.Fatal("disabled cycle must no-op")
	}

	// Enable bots & proactive notify.
	w.setServerBotsEnabled(true)
	w.setServerProactiveNotifyEnabled(true)
	// Trigger when channel already buffered covers default branch.
	w.triggerProactiveNotifyScan()
	// Nil trigger channel covers guard branch.
	(&runnerWorker{}).triggerProactiveNotifyScan()

	// Cycle 1: incomplete baseline scan does NOT mark BaselineDone.
	fInc := scriptedOrca(t, orcaFailure("bot list", "runtime_error"))
	w.runOrcaProactiveNotifyCycle(context.Background(), fInc, ledger, ledgerPath)
	if ledger.BaselineDone {
		t.Fatal("incomplete scan must not finish baseline")
	}

	// Cycle 2: complete baseline records existing items (needs_you + done) and chat turns WITHOUT pushing.
	fBase := scriptedOrca(t,
		orcaOK("bot list", `{"bots":[{"id":"bot-1","name":"B1"}]}`),
		orcaOK("bot item list --bot bot-1 --status needs-you --limit 50", `{"items":[{"uid":"old","status":"needs_you","lastEventId":"e0","title":"Old"}]}`),
		orcaOK("bot item list --bot bot-1 --status done --limit 20", `{"items":[{"uid":"old-done","status":"done","closedAt":1699999999000,"title":"Old Done"}]}`),
		orcaOK("automations list", `{"automations":[]}`),
		orcaOK("worktree ps", `{"worktrees":[{"botHome":true,"bot":"B1","agents":[{"orcaSessionId":"chat-old","state":"done","stateStartedAt":1699999997000}]}]}`),
	)
	w.runOrcaProactiveNotifyCycle(context.Background(), fBase, ledger, ledgerPath)
	if !ledger.BaselineDone || !ledger.DoneItemsBaselineDone || !ledger.ChatTurnsBaselineDone || len(client.notifies) != 0 ||
		ledger.SeenEvents["item:old:e0"] == 0 || ledger.SeenEvents["item:old-done:done:1699999999000"] == 0 || ledger.SeenEvents["chat:bot-1:chat-old:1699999997000"] == 0 {
		t.Fatalf("baseline failed: done=%v doneBase=%v chatBase=%v notifies=%d seen=%+v", ledger.BaselineDone, ledger.DoneItemsBaselineDone, ledger.ChatTurnsBaselineDone, len(client.notifies), ledger.SeenEvents)
	}

	// Cycle 2b: upgraded ledger (BaselineDone=true, DoneItemsBaselineDone=false, ChatTurnsBaselineDone=false) must NEVER flood historical done items or chat turns.
	now = now.Add(2 * time.Minute)
	upgraded := &orcaNotifyLedgerState{
		Version:               orcaNotifyLedgerVersion,
		BaselineDone:          true,
		DoneItemsBaselineDone: false,
		ChatTurnsBaselineDone: false,
		SeenEvents:            map[string]int64{},
		Pending:               map[string]*orcaNotifyPendingItem{},
	}
	// Incomplete scan skips done items & chat turns without marking baselines done.
	fUpgradeInc := scriptedOrca(t,
		orcaOK("bot list", `{"bots":[{"id":"bot-1","name":"B1"}]}`),
		orcaOK("bot item list --bot bot-1 --status needs-you --limit 50", `{"items":[]}`),
		orcaOK("bot item list --bot bot-1 --status done --limit 20", `{"items":[{"uid":"hist-done","status":"done","closedAt":1699999998000,"title":"Hist"}]}`),
		orcaFailure("automations list", "runtime_error"),
		orcaOK("worktree ps", `{"worktrees":[{"botHome":true,"bot":"B1","agents":[{"orcaSessionId":"chat-hist","state":"done","stateStartedAt":1699999996000}]}]}`),
	)
	w.runOrcaProactiveNotifyCycle(context.Background(), fUpgradeInc, upgraded, ledgerPath)
	if upgraded.DoneItemsBaselineDone || upgraded.ChatTurnsBaselineDone || len(client.notifies) != 0 {
		t.Fatalf("incomplete upgrade scan must not mark baselines or push: doneBase=%v chatBase=%v notifies=%d", upgraded.DoneItemsBaselineDone, upgraded.ChatTurnsBaselineDone, len(client.notifies))
	}
	// Complete scan seeds historical done items & chat turns silently and marks both baselines done.
	now = now.Add(2 * time.Minute)
	fUpgradeOK := scriptedOrca(t,
		orcaOK("bot list", `{"bots":[{"id":"bot-1","name":"B1"}]}`),
		orcaOK("bot item list --bot bot-1 --status needs-you --limit 50", `{"items":[]}`),
		orcaOK("bot item list --bot bot-1 --status done --limit 20", `{"items":[{"uid":"hist-done","status":"done","closedAt":1699999998000,"title":"Hist"}]}`),
		orcaOK("automations list", `{"automations":[]}`),
		orcaOK("worktree ps", `{"worktrees":[{"botHome":true,"bot":"B1","agents":[{"orcaSessionId":"chat-hist","state":"done","stateStartedAt":1699999996000}]}]}`),
	)
	w.runOrcaProactiveNotifyCycle(context.Background(), fUpgradeOK, upgraded, ledgerPath)
	if !upgraded.DoneItemsBaselineDone || !upgraded.ChatTurnsBaselineDone || len(client.notifies) != 0 ||
		upgraded.SeenEvents["item:hist-done:done:1699999998000"] == 0 || upgraded.SeenEvents["chat:bot-1:chat-hist:1699999996000"] == 0 {
		t.Fatalf("upgrade baseline failed: doneBase=%v chatBase=%v notifies=%d seen=%+v", upgraded.DoneItemsBaselineDone, upgraded.ChatTurnsBaselineDone, len(client.notifies), upgraded.SeenEvents)
	}

	// Cycle 3: advance past automation cache TTL -> new needs_you + new bot-closed done item (with bot comment) + owner-closed done item (silently skipped) + new automation completion + direct chat turn!
	now = now.Add(2 * time.Minute)
	fNew := scriptedOrca(t,
		orcaOK("bot list", `{"bots":[{"id":"bot-1","name":"B1"}]}`),
		orcaOK("bot item list --bot bot-1 --status needs-you --limit 50", `{"items":[
			{"uid":"old","status":"needs_you","lastEventId":"e0","title":"Old"},
			{"uid":"new1","status":"needs_you","lastEventId":"e1","title":"Need approval","chat":{"id":"chat-new1"}}
		]}`),
		orcaOK("bot item list --bot bot-1 --status done --limit 20", `{"items":[
			{"uid":"done-bot","number":3,"status":"done","closedAt":1700000100000,"title":"压测验证","chat":{"id":"chat-done1"}},
			{"uid":"done-owner","number":4,"status":"done","closedAt":1700000101000,"title":"手动关闭","chat":{"id":"chat-done2"}}
		]}`),
		orcaOK("bot item show done-bot", `{"events":[
			{"kind":"commented","actor":{"kind":"bot"},"data":{"text":"压测指标全部达标，已完成。"}},
			{"kind":"status","actor":{"kind":"bot"},"data":{"to":"done"}}
		]}`),
		orcaOK("bot item show done-owner", `{"events":[
			{"kind":"status","actor":{"kind":"owner"},"data":{"to":"done"}}
		]}`),
		orcaOK("automations list", `{"automations":[{"id":"auto-1","name":"Daily","enabled":true,"bot":{"botId":"bot-1"}}]}`),
		orcaOK("automations runs --id auto-1 --limit 20", `{"runs":[{"id":"r1","trigger":"scheduled","status":"completed","chatSessionId":"chat-auto1","outputSnapshot":"All green"}]}`),
		orcaOK("worktree ps", `{"worktrees":[{"botHome":true,"bot":"B1","agents":[
			{"orcaSessionId":"chat-direct1","state":"done","prompt":"帮我计算 5 的阶乘","mainAgent":{"state":"done","outcome":"success","stateStartedAt":1700000105000}},
			{"orcaSessionId":"chat-done1","state":"done","prompt":"跑压测","mainAgent":{"state":"done","outcome":"success","stateStartedAt":1700000102000}},
			{"orcaSessionId":"chat-auto1","state":"done","prompt":"Daily check","mainAgent":{"state":"done","outcome":"success","stateStartedAt":1700000103000}}
		]}]}`),
		orcaOK("agent read orca_session_id:chat-direct1 --limit 100", `{"state":"done","entries":[
			{"kind":"message","role":"user","text":"帮我计算 5 的阶乘"},
			{"kind":"message","role":"assistant","text":"5! = 120"}
		]}`),
		orcaOK("agent read orca_session_id:chat-auto1 --limit 100", `{"state":"done","entries":[
			{"kind":"message","role":"user","text":"Daily check"},
			{"kind":"message","role":"assistant","text":"All green"}
		]}`),
	)
	w.runOrcaProactiveNotifyCycle(context.Background(), fNew, ledger, ledgerPath)
	if len(client.notifies) != 4 {
		t.Fatalf("expected 4 notifies (needs_you + bot-done + automation + direct chat), got %+v", client.notifies)
	}
	if w.issued["orca-bot:bot-1:chat-new1"] != "1" || w.issued["orca-bot:bot-1:chat-done1"] != "1" || w.issued["orca-bot:bot-1:chat-auto1"] != "1" || w.issued["orca-bot:bot-1:chat-direct1"] != "1" {
		t.Fatalf("P0-1 issued map missing new chats: %+v", w.issued)
	}
	if ledger.SeenEvents["item:done-owner:done:1700000101000"] == 0 || ledger.SeenEvents["chat:bot-1:chat-done1:1700000102000"] == 0 || ledger.SeenEvents["chat:bot-1:chat-auto1:1700000103000"] == 0 {
		t.Fatalf("owner-closed done item & deduped chats should be recorded seen without notifying: %+v", ledger.SeenEvents)
	}

	// Cycle 4: same events again (advance past cache TTL) -> zero duplicates and zero extra item show/agent read calls!
	now = now.Add(2 * time.Minute)
	fRepeat := scriptedOrca(t,
		orcaOK("bot list", `{"bots":[{"id":"bot-1","name":"B1"}]}`),
		orcaOK("bot item list --bot bot-1 --status needs-you --limit 50", `{"items":[{"uid":"new1","status":"needs_you","lastEventId":"e1","title":"Need approval","chat":{"id":"chat-new1"}}]}`),
		orcaOK("bot item list --bot bot-1 --status done --limit 20", `{"items":[
			{"uid":"done-bot","number":3,"status":"done","closedAt":1700000100000,"title":"压测验证","chat":{"id":"chat-done1"}},
			{"uid":"done-owner","number":4,"status":"done","closedAt":1700000101000,"title":"手动关闭","chat":{"id":"chat-done2"}}
		]}`),
		orcaOK("automations list", `{"automations":[]}`),
		orcaOK("worktree ps", `{"worktrees":[{"botHome":true,"bot":"B1","agents":[
			{"orcaSessionId":"chat-direct1","state":"done","prompt":"帮我计算 5 的阶乘","mainAgent":{"state":"done","outcome":"success","stateStartedAt":1700000105000}}
		]}]}`),
	)
	w.runOrcaProactiveNotifyCycle(context.Background(), fRepeat, ledger, ledgerPath)
	if len(client.notifies) != 4 {
		t.Fatalf("expected no duplicate notifies, got %d", len(client.notifies))
	}

	// Cycle 5: fenced chat degrades to read-only reminder (ChatID cleared),
	// stale answered needs_you is pruned on complete scan,
	// session persist failure schedules retry, future NextAttemptMs is skipped,
	// INVALID_ARGUMENT, ORG_FORBIDDEN, NOTIFY_OUTCOME_UNKNOWN & NOTIFY_DELIVERY_FAILED drop permanently,
	// RATE_LIMITED retries and hits maxAttempts, and pending drains in OccurredAtMs order.
	now = now.Add(2 * time.Minute)
	baseOccMs := now.UnixMilli()
	w.issued["orca-bot:bot-1:chat-fenced"] = "fenced"
	ledger.Pending["ev-stale-answered"] = &orcaNotifyPendingItem{
		Request:       runnerNotifyRequest{BindingID: "b-notify", EventID: "ev-stale-answered", Kind: runnerNotifyKindNeedsYou, BotID: "bot-1", Summary: "already answered"},
		NextAttemptMs: baseOccMs,
	}
	ledger.Pending["ev-fenced"] = &orcaNotifyPendingItem{
		Request:       runnerNotifyRequest{BindingID: "b-notify", EventID: "ev-fenced", Kind: runnerNotifyKindAutomationCompleted, BotID: "bot-1", ChatID: "chat-fenced", Summary: "fenced", OccurredAtMs: baseOccMs - 500},
		NextAttemptMs: baseOccMs,
	}
	ledger.Pending["ev-future"] = &orcaNotifyPendingItem{
		Request:       runnerNotifyRequest{BindingID: "b-notify", EventID: "ev-future", Kind: runnerNotifyKindAutomationCompleted, BotID: "bot-1", Summary: "later", OccurredAtMs: baseOccMs - 400},
		NextAttemptMs: baseOccMs + 60_000,
	}
	ledger.Pending["ev-invalid"] = &orcaNotifyPendingItem{
		Request:       runnerNotifyRequest{BindingID: "b-notify", EventID: "ev-invalid", Kind: runnerNotifyKindAutomationCompleted, BotID: "bot-1", Summary: "bad", OccurredAtMs: baseOccMs - 300},
		NextAttemptMs: baseOccMs,
	}
	ledger.Pending["ev-unknown"] = &orcaNotifyPendingItem{
		Request:       runnerNotifyRequest{BindingID: "b-notify", EventID: "ev-unknown", Kind: runnerNotifyKindAutomationCompleted, BotID: "bot-1", Summary: "unk", OccurredAtMs: baseOccMs - 300},
		NextAttemptMs: baseOccMs,
	}
	ledger.Pending["ev-rate"] = &orcaNotifyPendingItem{
		Request:       runnerNotifyRequest{BindingID: "b-notify", EventID: "ev-rate", Kind: runnerNotifyKindAutomationCompleted, BotID: "bot-1", Summary: "rl", OccurredAtMs: baseOccMs - 200},
		Attempts:      orcaNotifyMaxAttempts - 1,
		NextAttemptMs: baseOccMs,
	}
	ledger.Pending["ev-retry"] = &orcaNotifyPendingItem{
		Request:       runnerNotifyRequest{BindingID: "b-notify", EventID: "ev-retry", Kind: runnerNotifyKindAutomationCompleted, BotID: "bot-1", Summary: "tmp", OccurredAtMs: baseOccMs - 100},
		NextAttemptMs: baseOccMs,
	}
	var gotFencedChat string
	var sendOrder []string
	client.notifyFn = func(req runnerNotifyRequest) (runnerNotifyData, error) {
		sendOrder = append(sendOrder, req.EventID)
		switch req.EventID {
		case "ev-fenced":
			gotFencedChat = req.ChatID
			return runnerNotifyData{EventID: req.EventID, DeliveryState: "bridged"}, nil
		case "ev-invalid":
			return runnerNotifyData{}, &runnerRPCError{Tool: runnerToolNotify, Code: runnerErrInvalidArgument, Message: "bad"}
		case "ev-unknown":
			return runnerNotifyData{}, &runnerRPCError{Tool: runnerToolNotify, Code: runnerErrServiceDisabled, Message: "personal message delivery outcome unknown"}
		case "ev-rate":
			return runnerNotifyData{}, &runnerRPCError{Tool: runnerToolNotify, Code: runnerErrRateLimited, Message: "limit"}
		default:
			return runnerNotifyData{}, errors.New("network timeout")
		}
	}
	fEmpty := scriptedOrca(t,
		orcaOK("bot list", `{"bots":[{"id":"bot-1","name":"B1"}]}`),
		orcaOK("bot item list --bot bot-1 --status needs-you --limit 50", `{"items":[{"uid":"new1","status":"needs_you","lastEventId":"e1","title":"T"}]}`),
		orcaOK("bot item list --bot bot-1 --status done --limit 20", `{"items":[]}`),
		orcaOK("automations list", `{"automations":[]}`),
		orcaOK("worktree ps", `{"worktrees":[]}`),
	)
	// Also put an already-pending event id into items to cover `_, pending := ledger.Pending[ev.EventID]` skip.
	ledger.Pending["item:new1:e1"] = &orcaNotifyPendingItem{
		Request:       runnerNotifyRequest{EventID: "item:new1:e1", Kind: runnerNotifyKindNeedsYou},
		NextAttemptMs: now.UnixMilli() + 60_000,
	}
	delete(ledger.SeenEvents, "item:new1:e1")
	w.runOrcaProactiveNotifyCycle(context.Background(), fEmpty, ledger, ledgerPath)
	if _, ok := ledger.Pending["ev-stale-answered"]; ok || ledger.SeenEvents["ev-stale-answered"] == 0 {
		t.Fatal("stale answered needs_you event should be pruned without sending")
	}
	if len(sendOrder) < 2 || sendOrder[0] != "ev-fenced" {
		t.Fatalf("expected chronological send order starting with ev-fenced, got %v", sendOrder)
	}
	if gotFencedChat != "" {
		t.Fatalf("fenced chat should have cleared ChatID, got %q", gotFencedChat)
	}
	if _, ok := ledger.Pending["ev-invalid"]; ok || ledger.SeenEvents["ev-invalid"] == 0 {
		t.Fatal("invalid event should be dropped and marked seen")
	}
	if _, ok := ledger.Pending["ev-unknown"]; ok || ledger.SeenEvents["ev-unknown"] == 0 {
		t.Fatal("outcome_unknown event should be dropped and marked seen")
	}
	if _, ok := ledger.Pending["ev-rate"]; ok || ledger.SeenEvents["ev-rate"] == 0 {
		t.Fatal("max-attempts event should be dropped and marked seen")
	}
	if ledger.Pending["ev-retry"] == nil || ledger.Pending["ev-retry"].Attempts != 1 {
		t.Fatalf("ev-retry should be scheduled for retry: %+v", ledger.Pending["ev-retry"])
	}
	// Verify backoff cap.
	if d := orcaNotifyRetryDelay(10); d != orcaNotifyRetryMax {
		t.Fatalf("retry delay cap = %v, want %v", d, orcaNotifyRetryMax)
	}

	// Cycle 6: P0-1 disk failure retries instead of sending without resume registration.
	now = now.Add(2 * time.Minute)
	ledger.Pending = map[string]*orcaNotifyPendingItem{
		"ev-persist": {
			Request:       runnerNotifyRequest{BindingID: "b-notify", EventID: "ev-persist", Kind: runnerNotifyKindAutomationCompleted, BotID: "bot-1", ChatID: "chat-unreg", Summary: "hi"},
			NextAttemptMs: now.UnixMilli(),
		},
	}
	testseam.Swap(t, &connectSessionRename, func(_, _ string) error { return errors.New("ro fs") })
	fEmpty2 := scriptedOrca(t,
		orcaOK("bot list", `{"bots":[{"id":"bot-1","name":"B1"}]}`),
		orcaOK("bot item list --bot bot-1 --status needs-you --limit 50", `{"items":[]}`),
		orcaOK("bot item list --bot bot-1 --status done --limit 20", `{"items":[]}`),
		orcaOK("automations list", `{"automations":[]}`),
		orcaOK("worktree ps", `{"worktrees":[]}`),
	)
	w.runOrcaProactiveNotifyCycle(context.Background(), fEmpty2, ledger, ledgerPath)
	if ledger.Pending["ev-persist"] == nil || ledger.Pending["ev-persist"].Attempts != 1 {
		t.Fatalf("persist failure should schedule retry: %+v", ledger.Pending["ev-persist"])
	}
	testseam.Swap(t, &connectSessionRename, os.Rename)

	// Cycle 7: PROACTIVE_NOTIFY_DISABLED flips toggle off without disabling permanently.
	now = now.Add(2 * time.Minute)
	ledger.Pending = map[string]*orcaNotifyPendingItem{
		"ev-dis": {
			Request:       runnerNotifyRequest{BindingID: "b-notify", EventID: "ev-dis", Kind: runnerNotifyKindAutomationCompleted, BotID: "bot-1", Summary: "hi"},
			NextAttemptMs: now.UnixMilli(),
		},
	}
	client.notifyFn = func(runnerNotifyRequest) (runnerNotifyData, error) {
		return runnerNotifyData{}, &runnerRPCError{Tool: runnerToolNotify, Code: runnerErrProactiveNotifyDisabled, Message: "orca bot proactive notify is disabled"}
	}
	fEmpty3 := scriptedOrca(t,
		orcaOK("bot list", `{"bots":[{"id":"bot-1","name":"B1"}]}`),
		orcaOK("bot item list --bot bot-1 --status needs-you --limit 50", `{"items":[]}`),
		orcaOK("bot item list --bot bot-1 --status done --limit 20", `{"items":[]}`),
		orcaOK("automations list", `{"automations":[]}`),
		orcaOK("worktree ps", `{"worktrees":[]}`),
	)
	w.runOrcaProactiveNotifyCycle(context.Background(), fEmpty3, ledger, ledgerPath)
	if w.proactiveNotifyEnabled.Load() || w.proactiveNotifyUnsupported.Load() {
		t.Fatal("disabled RPC should turn off toggle without marking unsupported")
	}

	// Re-enable and test unsupported tool -> permanently disables proactive notify only.
	now = now.Add(2 * time.Minute)
	w.setServerProactiveNotifyEnabled(true)
	client.notifyFn = func(runnerNotifyRequest) (runnerNotifyData, error) {
		return runnerNotifyData{}, errors.New("tool not found: local_runner_notify")
	}
	fEmpty4 := scriptedOrca(t,
		orcaOK("bot list", `{"bots":[{"id":"bot-1","name":"B1"}]}`),
		orcaOK("bot item list --bot bot-1 --status needs-you --limit 50", `{"items":[]}`),
		orcaOK("bot item list --bot bot-1 --status done --limit 20", `{"items":[]}`),
		orcaOK("automations list", `{"automations":[]}`),
		orcaOK("worktree ps", `{"worktrees":[]}`),
	)
	w.runOrcaProactiveNotifyCycle(context.Background(), fEmpty4, ledger, ledgerPath)
	if !w.proactiveNotifyUnsupported.Load() || w.proactiveNotifyEnabled.Load() {
		t.Fatal("unsupported tool must disable proactive notify permanently for this worker")
	}
	// Attempting to re-enable stays false.
	w.setServerProactiveNotifyEnabled(true)
	if w.proactiveNotifyEnabled.Load() {
		t.Fatal("unsupported worker must ignore re-enable")
	}

	// Helper classification coverage (typed codes + rolling-upgrade legacy text).
	if isRunnerNotifyToolUnsupportedErr(nil) || isRunnerNotifyToolUnsupportedErr(&runnerRPCError{Code: runnerErrUnauthorized, Message: "tool not found"}) {
		t.Fatal("unexpected unsupported classification")
	}
	if !isRunnerProactiveNotifyDisabledErr(&runnerRPCError{Code: runnerErrProactiveNotifyDisabled}) ||
		!isRunnerProactiveNotifyDisabledErr(&runnerRPCError{Code: runnerErrServiceDisabled, Message: "orca bot proactive notify is disabled"}) ||
		isRunnerProactiveNotifyDisabledErr(errors.New("other")) {
		t.Fatal("unexpected proactive notify disabled classification")
	}
	if !isRunnerNotifyPermanentDropErr(&runnerRPCError{Code: runnerErrOrgForbidden}) ||
		!isRunnerNotifyPermanentDropErr(&runnerRPCError{Code: runnerErrNotifyOutcomeUnknown}) ||
		!isRunnerNotifyPermanentDropErr(&runnerRPCError{Code: runnerErrNotifyDeliveryFailed}) ||
		isRunnerNotifyPermanentDropErr(&runnerRPCError{Code: runnerErrNotifyRouteUnavailable}) {
		t.Fatal("unexpected permanent drop classification")
	}
	bTrue, bFalse := true, false
	if v, ok := effectiveProactiveNotifyEnabled(&bTrue, ""); !v || !ok {
		t.Fatalf("expected true/true, got %v/%v", v, ok)
	}
	if v, ok := effectiveProactiveNotifyEnabled(&bFalse, `{"proactiveNotifyEnabled":true}`); !v || !ok {
		t.Fatalf("expected true/true from configJson override, got %v/%v", v, ok)
	}
	if v, ok := effectiveProactiveNotifyEnabled(&bFalse, ""); v || !ok {
		t.Fatalf("expected false/true for explicit false, got %v/%v", v, ok)
	}
	if v, ok := effectiveProactiveNotifyEnabled(nil, `{"proactiveNotifyEnabled":false}`); v || !ok {
		t.Fatalf("expected false/true from configJson false, got %v/%v", v, ok)
	}
	if v, ok := effectiveProactiveNotifyEnabled(nil, ""); v || ok {
		t.Fatalf("expected false/false for old pod nil+empty, got %v/%v", v, ok)
	}
	if v, ok := effectiveProactiveNotifyEnabled(nil, "{bad"); v || ok {
		t.Fatalf("expected false/false for nil+bad json, got %v/%v", v, ok)
	}

	// Context canceled right after collect and right inside NotifyOwner.
	w2 := &runnerWorker{
		binding:                runnerBinding{BindingID: "b-notify", Channel: "orca", Profile: "p1"},
		client:                 client,
		fwd:                    f,
		proactiveNotifyTrigger: make(chan struct{}, 1),
	}
	w2.setServerBotsEnabled(true)
	w2.setServerProactiveNotifyEnabled(true)
	ctxAfterCollect, cancelAfterCollect := context.WithCancel(context.Background())
	fCancelCollect := &orcaForwarder{bin: "orca"}
	testseam.Swap(t, &orcaExecCommand, func(_ context.Context, _ string, _ ...string) *exec.Cmd {
		cancelAfterCollect()
		fCancelCollect.env = []string{`ORCA_TEST_RESPONSE={"ok":true,"result":{"bots":[]}}`}
		return exec.CommandContext(context.Background(), "sh", "-c", `printf '%s' "$ORCA_TEST_RESPONSE"`)
	})
	w2.runOrcaProactiveNotifyCycle(ctxAfterCollect, fCancelCollect, newOrcaNotifyLedgerState(), ledgerPath)

	// Cancel mid-pending loop + during NotifyOwner.
	ctxMidLoop, cancelMidLoop := context.WithCancel(context.Background())
	client.notifyFn = func(runnerNotifyRequest) (runnerNotifyData, error) {
		cancelMidLoop()
		return runnerNotifyData{}, context.Canceled
	}
	lMid := &orcaNotifyLedgerState{
		Version:      orcaNotifyLedgerVersion,
		BaselineDone: true,
		SeenEvents:   map[string]int64{},
		Pending: map[string]*orcaNotifyPendingItem{
			"a": {Request: runnerNotifyRequest{EventID: "a", Kind: runnerNotifyKindAutomationCompleted, BotID: "bot-1", Summary: "1"}, NextAttemptMs: now.UnixMilli()},
			"b": {Request: runnerNotifyRequest{EventID: "b", Kind: runnerNotifyKindAutomationCompleted, BotID: "bot-1", Summary: "2"}, NextAttemptMs: now.UnixMilli()},
		},
	}
	fEmpty5 := scriptedOrca(t,
		orcaOK("bot list", `{"bots":[{"id":"bot-1","name":"B1"}]}`),
		orcaOK("bot item list --bot bot-1 --status needs-you --limit 50", `{"items":[]}`),
		orcaOK("bot item list --bot bot-1 --status done --limit 20", `{"items":[]}`),
		orcaOK("automations list", `{"automations":[]}`),
		orcaOK("worktree ps", `{"worktrees":[]}`),
	)
	w2.runOrcaProactiveNotifyCycle(ctxMidLoop, fEmpty5, lMid, ledgerPath)

	// Loop goroutine lifecycle: immediate run + trigger + ticker + non-positive period fallback + ctx cancel.
	testseam.Swap(t, &orcaNotifyPollInterval, 0)
	var mu sync.Mutex
	calls := 0
	doneCh := make(chan struct{}, 4)
	fLoop := &orcaForwarder{bin: "orca", localRunner: true, sessions: newOpencodeSessions(sessionPath)}
	testseam.Swap(t, &orcaExecCommand, func(_ context.Context, _ string, _ ...string) *exec.Cmd {
		mu.Lock()
		calls++
		mu.Unlock()
		select {
		case doneCh <- struct{}{}:
		default:
		}
		fLoop.env = []string{`ORCA_TEST_RESPONSE={"ok":true,"result":{"bots":[{"id":"p1","name":"P","paused":true}]}}`}
		return exec.CommandContext(context.Background(), "sh", "-c", `printf '%s' "$ORCA_TEST_RESPONSE"`)
	})
	wLoop := &runnerWorker{
		binding:                runnerBinding{BindingID: "b-loop", Channel: "orca", Profile: "p1"},
		client:                 client,
		fwd:                    fLoop,
		proactiveNotifyTrigger: make(chan struct{}, 1),
	}
	wLoop.setServerBotsEnabled(true)
	wLoop.proactiveNotifyEnabled.Store(true)
	loopCtx, loopCancel := context.WithCancel(context.Background())
	wLoop.startOrcaProactiveNotifyLoop(loopCtx, fLoop)
	<-doneCh // initial scan
	wLoop.triggerProactiveNotifyScan()
	<-doneCh // trigger branch
	loopCancel()
	wLoop.wg.Wait()

	// Ticker branch with short positive interval (fresh channel so ticker.C definitely fires).
	testseam.Swap(t, &orcaNotifyPollInterval, 5*time.Millisecond)
	tickDone := make(chan struct{}, 8)
	testseam.Swap(t, &orcaExecCommand, func(_ context.Context, _ string, _ ...string) *exec.Cmd {
		select {
		case tickDone <- struct{}{}:
		default:
		}
		fLoop.env = []string{`ORCA_TEST_RESPONSE={"ok":true,"result":{"bots":[{"id":"p1","name":"P","paused":true}]}}`}
		return exec.CommandContext(context.Background(), "sh", "-c", `printf '%s' "$ORCA_TEST_RESPONSE"`)
	})
	wTick := &runnerWorker{
		binding:                runnerBinding{BindingID: "b-tick", Channel: "orca", Profile: "p1"},
		client:                 client,
		fwd:                    fLoop,
		proactiveNotifyTrigger: make(chan struct{}, 1),
	}
	wTick.setServerBotsEnabled(true)
	wTick.proactiveNotifyEnabled.Store(true) // skip trigger so only initial + ticker fire
	loopCtx2, loopCancel2 := context.WithCancel(context.Background())
	wTick.startOrcaProactiveNotifyLoop(loopCtx2, fLoop)
	<-tickDone
	<-tickDone
	loopCancel2()
	wTick.wg.Wait()

	// Also verify disable-on-second-item loop break branch.
	now = now.Add(2 * time.Minute)
	lBreak := &orcaNotifyLedgerState{
		Version:      orcaNotifyLedgerVersion,
		BaselineDone: true,
		SeenEvents:   map[string]int64{},
		Pending: map[string]*orcaNotifyPendingItem{
			"a": {Request: runnerNotifyRequest{EventID: "a", Kind: runnerNotifyKindAutomationCompleted, BotID: "bot-1", Summary: "1"}, NextAttemptMs: now.UnixMilli()},
			"b": {Request: runnerNotifyRequest{EventID: "b", Kind: runnerNotifyKindAutomationCompleted, BotID: "bot-1", Summary: "2"}, NextAttemptMs: now.UnixMilli()},
		},
	}
	client.notifyFn = func(req runnerNotifyRequest) (runnerNotifyData, error) {
		w2.proactiveNotifyEnabled.Store(false)
		return runnerNotifyData{EventID: req.EventID, DeliveryState: "bridged"}, nil
	}
	w2.setServerProactiveNotifyEnabled(true)
	fEmpty6 := scriptedOrca(t,
		orcaOK("bot list", `{"bots":[{"id":"bot-1","name":"B1"}]}`),
		orcaOK("bot item list --bot bot-1 --status needs-you --limit 50", `{"items":[]}`),
		orcaOK("bot item list --bot bot-1 --status done --limit 20", `{"items":[]}`),
		orcaOK("automations list", `{"automations":[]}`),
		orcaOK("worktree ps", `{"worktrees":[]}`),
	)
	w2.runOrcaProactiveNotifyCycle(context.Background(), fEmpty6, lBreak, ledgerPath)
	if len(lBreak.Pending) != 1 {
		t.Fatalf("expected second item skipped after toggle turned off mid-loop, pending=%+v", lBreak.Pending)
	}
}

func TestCrossPlatformCoverageRunnerContractNotifyOwnerAndRateLimitLogging(t *testing.T) {
	caller := &runnerFakeMCPCaller{
		responses: map[string][]string{
			runnerToolNotify: {
				`{"success":true,"data":{"eventId":"ev-1","deliveryState":"bridged","bridgeReady":true}}`,
			},
		},
	}
	oldDeps := deps
	deps = &Deps{Caller: caller}
	t.Cleanup(func() { deps = oldDeps })

	out, err := newRunnerBridgeClient().NotifyOwner(context.Background(), runnerNotifyRequest{
		BindingID: "b1",
		EventID:   "ev-1",
		Kind:      runnerNotifyKindNeedsYou,
		BotID:     "bot-1",
		Summary:   "Please review",
	})
	if err != nil || out.DeliveryState != "bridged" || !out.BridgeReady {
		t.Fatalf("NotifyOwner = (%+v, %v)", out, err)
	}
	if len(caller.calls) != 1 || caller.calls[0].productID != xiaodingRunnerServerID || caller.calls[0].toolName != runnerToolNotify || caller.calls[0].args["eventId"] != "ev-1" {
		t.Fatalf("unexpected MCP call: %+v", caller.calls)
	}

	// Rate limit error code allowed in logError without panic.
	w := &runnerWorker{binding: runnerBinding{Channel: "orca"}}
	w.logError("notify", "", "RPC_FAILED", &runnerRPCError{Tool: runnerToolNotify, Code: runnerErrRateLimited, Message: "limit"})

	// Verify Heartbeat propagates proactiveNotifyEnabled dynamically.
	client := &stubRunnerBridgeClient{orcaBotsEnabled: true, proactiveNotifyEnabled: true}
	wHB := &runnerWorker{
		binding:                runnerBinding{BindingID: "b1", Channel: "orca"},
		client:                 client,
		fwd:                    &orcaForwarder{bin: "orca", localRunner: true},
		proactiveNotifyTrigger: make(chan struct{}, 1),
	}
	if err := wHB.sendHeartbeat(context.Background(), 1, nil, nil); err != nil {
		t.Fatalf("sendHeartbeat err = %v", err)
	}
	if !wHB.proactiveNotifyEnabled.Load() {
		t.Fatal("heartbeat should enable proactive notify")
	}
	client.proactiveNotifyEnabled = false
	if err := wHB.sendHeartbeat(context.Background(), 1, nil, nil); err != nil {
		t.Fatalf("sendHeartbeat disable err = %v", err)
	}
	if wHB.proactiveNotifyEnabled.Load() {
		t.Fatal("heartbeat should dynamically disable proactive notify")
	}
}

func TestCrossPlatformCoverageOrcaBotDirectChatTurnNotifyAndEdges(t *testing.T) {
	// 1. resolveWorktreeBot: bot.json match, non-botHome, direct ID match, unique name match, ambiguous name reject, missing bot.
	botDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(botDir, "bot.json"), []byte(`{"id":"bot-1","name":"Alpha"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	bots := map[string]runnerOrcaBotInfo{
		"bot-1": {ID: "bot-1", Name: "Alpha"},
		"bot-2": {ID: "bot-2", Name: "Dup"},
		"bot-3": {ID: "bot-3", Name: "dup"},
	}
	if _, ok := resolveWorktreeBot(orcaWorktreePSRecord{BotHome: false, Path: botDir, Bot: "Alpha"}, bots); ok {
		t.Fatal("non-botHome must not match")
	}
	if b, ok := resolveWorktreeBot(orcaWorktreePSRecord{BotHome: true, Path: botDir, Bot: "Other"}, bots); !ok || b.ID != "bot-1" {
		t.Fatalf("bot.json match = (%+v, %v)", b, ok)
	}
	if b, ok := resolveWorktreeBot(orcaWorktreePSRecord{BotHome: true, Bot: "bot-1"}, bots); !ok || b.ID != "bot-1" {
		t.Fatalf("bot ID match = (%+v, %v)", b, ok)
	}
	if b, ok := resolveWorktreeBot(orcaWorktreePSRecord{BotHome: true, Bot: "Alpha"}, bots); !ok || b.ID != "bot-1" {
		t.Fatalf("unique bot name match = (%+v, %v)", b, ok)
	}
	if _, ok := resolveWorktreeBot(orcaWorktreePSRecord{BotHome: true, Bot: "Dup"}, bots); ok {
		t.Fatal("ambiguous bot name must not match")
	}
	if _, ok := resolveWorktreeBot(orcaWorktreePSRecord{BotHome: true, Bot: ""}, bots); ok {
		t.Fatal("empty bot name without bot.json must not match")
	}

	// 2. Prompt / NO_REPLY / title / dedup helper edges.
	if isOrcaAgentMailPrompt("") || isOrcaAgentMailPrompt("帮我算一下 4 的阶乘") {
		t.Fatal("plain owner prompts must not be treated as agent mail")
	}
	if !isOrcaAgentMailPrompt("──── From: TERM_123") || !isOrcaAgentMailPrompt("hi [Agent mail. foo]") ||
		!isOrcaAgentMailPrompt(`x [Payload: {"botRequest":{"from":"a"}}]`) || !isOrcaAgentMailPrompt("[Reply: orca orchestration reply --id m1]") {
		t.Fatal("agent mail markers must be detected")
	}
	if !isOrcaNoReplyText("") || !isOrcaNoReplyText("  no_reply ") || isOrcaNoReplyText("24") {
		t.Fatal("NO_REPLY detection mismatch")
	}
	if got := firstNonEmptyLine("\r\n  \r\n第一行任务\n第二行"); got != "第一行任务" {
		t.Fatalf("firstNonEmptyLine = %q", got)
	}
	if got := firstNonEmptyLine("   \n\t "); got != "" {
		t.Fatalf("firstNonEmptyLine blank = %q", got)
	}
	if got := buildBotChatTurnTitle("Home", "帮我计算 5 的阶乘"); got != "帮我计算 5 的阶乘" {
		t.Fatalf("Home title = %q", got)
	}
	if got := buildBotChatTurnTitle("旧首轮标题", "8的阶乘"); got != "8的阶乘" {
		t.Fatalf("short real question must keep user prompt, got %q", got)
	}
	if got := buildBotChatTurnTitle("架构评审", "继续。"); got != "架构评审" {
		t.Fatalf("continuation prompt should prefer meaningful chat title, got %q", got)
	}
	if got := buildBotChatTurnTitle("your owner's agent: 任务", "继续"); got != "继续" {
		t.Fatalf("generic owner-agent title should fall back to short prompt, got %q", got)
	}
	if got := buildBotChatTurnTitle("Home", ""); got != "" {
		t.Fatalf("generic title + empty prompt = %q", got)
	}
	if !chatTurnCoveredByItem([]int64{1_000_000}, 1_050_000) || chatTurnCoveredByItem([]int64{1_000_000}, 1_200_000) {
		t.Fatal("chatTurnCoveredByItem window mismatch")
	}
	if !chatTurnCoveredByAutomation([]orcaAutomationRunRecord{{OutputSnapshot: json.RawMessage(`"prefix"`)}}, "prefix and more", 1_000_000, 2, false, "follow-up") {
		t.Fatal("automation output prefix must cover turn")
	}
	if !chatTurnCoveredByAutomation([]orcaAutomationRunRecord{{ScheduledFor: 1_000_000}}, "different", 1_010_000, 1, false, "Daily check") {
		t.Fatal("single-turn automation within window must cover turn")
	}
	if chatTurnCoveredByAutomation([]orcaAutomationRunRecord{{ScheduledFor: 1_000_000, OutputSnapshot: json.RawMessage(`"old run"`)}}, "new follow-up answer", 1_010_000, 2, false, "follow-up") {
		t.Fatal("owner follow-up turn in automation chat must NOT be suppressed")
	}
	if chatTurnCoveredByAutomation([]orcaAutomationRunRecord{{ScheduledFor: 1_000_000, OutputSnapshot: json.RawMessage(`"old run"`)}}, "long follow-up answer", 1_010_000, 0, true, "请深度排查这个内存泄漏") {
		t.Fatal("truncated long owner follow-up turn (>100 entries) must NOT be swallowed by automation window")
	}
	if !chatTurnCoveredByAutomation([]orcaAutomationRunRecord{{ScheduledFor: 1_000_000}}, "long run output", 1_010_000, 0, true, "巡检\n[Orca: it is 2026-12-16T07:23:10.000Z]") {
		t.Fatal("truncated single-turn automation prompt must still be covered")
	}

	// 3. worktreeAgentDoneTimestamp edges.
	if _, ok := worktreeAgentDoneTimestamp(orcaWorktreeAgentInfo{State: "done", Interrupted: true, StateStartedAt: 10}); ok {
		t.Fatal("interrupted agent must not emit")
	}
	if _, ok := worktreeAgentDoneTimestamp(orcaWorktreeAgentInfo{State: "working", StateStartedAt: 10}); ok {
		t.Fatal("working agent must not emit")
	}
	if _, ok := worktreeAgentDoneTimestamp(orcaWorktreeAgentInfo{
		State: "done",
		MainAgent: &struct {
			State          string `json:"state"`
			Outcome        string `json:"outcome"`
			StateStartedAt int64  `json:"stateStartedAt"`
		}{State: "done", Outcome: "error", StateStartedAt: 10},
	}); ok {
		t.Fatal("non-success outcome must not emit")
	}
	if ts, ok := worktreeAgentDoneTimestamp(orcaWorktreeAgentInfo{
		State: "done",
		MainAgent: &struct {
			State          string `json:"state"`
			Outcome        string `json:"outcome"`
			StateStartedAt int64  `json:"stateStartedAt"`
		}{State: "done", Outcome: "success"},
		UpdatedAt: 99,
	}); !ok || ts != 99 {
		t.Fatalf("UpdatedAt fallback = (%d, %v)", ts, ok)
	}
	if _, ok := worktreeAgentDoneTimestamp(orcaWorktreeAgentInfo{State: "done"}); ok {
		t.Fatal("zero timestamp must not emit")
	}

	// 4. listWorktreePS & readBotChatTurn error/malformed/pending/error-entry paths.
	fBad := scriptedOrca(t,
		orcaFailure("worktree ps", "runtime_error"),
		orcaOK("worktree ps", `{"worktrees":"bad"}`),
		orcaFailure("agent read orca_session_id:c1 --limit 100", "runtime_error"),
		orcaOK("agent read orca_session_id:c1 --limit 100", `{"entries":"bad"}`),
		orcaOK("agent read orca_session_id:c2 --limit 100", `{"state":"working","entries":[{"kind":"approval","pending":true}]}`),
		orcaOK("agent read orca_session_id:c3 --limit 100", `{"state":"done","entries":[{"kind":"message","role":"user","text":"q"},{"kind":"error","text":"boom"}]}`),
	)
	if _, ok := fBad.listWorktreePS(context.Background()); ok {
		t.Fatal("listWorktreePS error must fail")
	}
	if _, ok := fBad.listWorktreePS(context.Background()); ok {
		t.Fatal("listWorktreePS bad json must fail")
	}
	if _, ok := fBad.readBotChatTurn(context.Background(), "c1"); ok {
		t.Fatal("readBotChatTurn error must fail")
	}
	if _, ok := fBad.readBotChatTurn(context.Background(), "c1"); ok {
		t.Fatal("readBotChatTurn bad json must fail")
	}
	if res, ok := fBad.readBotChatTurn(context.Background(), "c2"); !ok || !res.HasPending || res.State != "working" {
		t.Fatalf("pending approval read = (%+v, %v)", res, ok)
	}
	if res, ok := fBad.readBotChatTurn(context.Background(), "c3"); !ok || !res.TrailingError {
		t.Fatalf("trailing error read = (%+v, %v)", res, ok)
	}

	// 5. collectProactiveEvents full chat-turn branch coverage:
	//    - non-botHome / empty sessionId / non-done / duplicate eventId
	//    - agent mail pre-filter & post-read filter
	//    - read fail -> complete=false
	//    - working/pending skipped without marking seen
	//    - trailing error / NO_REPLY / control-only summary marked seen
	//    - fallback to ag.Prompt when user message scrolled out (>40 tools)
	//    - activity.Title picked for short prompt
	nowMs := int64(1_700_000_500_000)
	w := &runnerWorker{binding: runnerBinding{BindingID: "b1", Channel: "orca", Profile: "p1"}}
	ledger := &orcaNotifyLedgerState{
		Version:               orcaNotifyLedgerVersion,
		BaselineDone:          true,
		DoneItemsBaselineDone: true,
		ChatTurnsBaselineDone: true,
		SeenEvents:            map[string]int64{},
		Pending:               map[string]*orcaNotifyPendingItem{},
	}
	fMix := scriptedOrca(t,
		orcaOK("bot list", `{"bots":[{"id":"bot-1","name":"B1"}]}`),
		orcaOK("bot item list --bot bot-1 --status needs-you --limit 50", `{"items":[]}`),
		orcaOK("bot item list --bot bot-1 --status done --limit 20", `{"items":[]}`),
		orcaOK("automations list", `{"automations":[]}`),
		orcaOK("worktree ps", `{"worktrees":[
			{"botHome":false,"bot":"B1","agents":[{"orcaSessionId":"ignore-nonbot","state":"done","stateStartedAt":100}]},
			{"botHome":true,"bot":"B1","agents":[
				{"orcaSessionId":"","state":"done","stateStartedAt":100},
				{"orcaSessionId":"c-working","state":"working","stateStartedAt":101},
				{"orcaSessionId":"c-mail-pre","state":"done","prompt":"──── From: TERM_1","stateStartedAt":102},
				{"orcaSessionId":"c-read-fail","state":"done","prompt":"task fail read","stateStartedAt":103},
				{"orcaSessionId":"c-read-working","state":"done","prompt":"task still running","stateStartedAt":104},
				{"orcaSessionId":"c-read-err","state":"done","prompt":"task crashed","stateStartedAt":105},
				{"orcaSessionId":"c-read-noreply","state":"done","prompt":"look around","stateStartedAt":106},
				{"orcaSessionId":"c-read-ctrl","state":"done","prompt":"ctrl only","stateStartedAt":107},
				{"orcaSessionId":"c-read-mail","state":"done","prompt":"short","stateStartedAt":108},
				{"orcaSessionId":"c-ok","state":"done","prompt":"继续","activity":{"title":"架构评审"},"stateStartedAt":109},
				{"orcaSessionId":"c-ok","state":"done","prompt":"继续","stateStartedAt":109}
			]}
		]}`),
		orcaFailure("agent read orca_session_id:c-read-fail --limit 100", "runtime_error"),
		orcaOK("agent read orca_session_id:c-read-working --limit 100", `{"state":"working","entries":[]}`),
		orcaOK("agent read orca_session_id:c-read-err --limit 100", `{"state":"done","entries":[{"kind":"message","role":"user","text":"task crashed"},{"kind":"error","text":"boom"}]}`),
		orcaOK("agent read orca_session_id:c-read-noreply --limit 100", `{"state":"done","entries":[{"kind":"message","role":"user","text":"look around"},{"kind":"message","role":"assistant","text":"NO_REPLY"}]}`),
		orcaOK("agent read orca_session_id:c-read-ctrl --limit 100", `{"state":"done","entries":[{"kind":"message","role":"user","text":"ctrl only"},{"kind":"message","role":"assistant","text":"\u0000\u0007"}]}`),
		orcaOK("agent read orca_session_id:c-read-mail --limit 100", `{"state":"done","entries":[{"kind":"message","role":"user","text":"[Agent mail. x]"},{"kind":"message","role":"assistant","text":"ack"}]}`),
		orcaOK("agent read orca_session_id:c-ok --limit 100", `{"state":"done","entries":[{"kind":"tool","name":"shell"},{"kind":"message","role":"assistant","text":"中间说明"},{"kind":"message","role":"assistant","text":"最终架构结论已完成"}]}`),
	)
	evs, _, complete := w.collectProactiveEvents(context.Background(), fMix, ledger, nowMs)
	if complete {
		t.Fatal("agent read failure should set complete=false")
	}
	if len(evs) != 1 || evs[0].EventID != "chat:bot-1:c-ok:109" || evs[0].Title != "架构评审" || evs[0].Summary != "最终架构结论已完成" {
		t.Fatalf("unexpected direct chat events: %+v", evs)
	}
	if ledger.SeenEvents["chat:bot-1:c-read-working:104"] != 0 {
		t.Fatal("still-working chat must NOT be marked seen")
	}
	for _, skippedID := range []string{
		"chat:bot-1:c-mail-pre:102",
		"chat:bot-1:c-read-err:105",
		"chat:bot-1:c-read-noreply:106",
		"chat:bot-1:c-read-ctrl:107",
		"chat:bot-1:c-read-mail:108",
	} {
		if ledger.SeenEvents[skippedID] == 0 {
			t.Fatalf("expected %s marked seen", skippedID)
		}
	}

	// 6. worktree ps failure & context cancel before worktree ps and mid-agents loop.
	wPSFail := &runnerWorker{binding: runnerBinding{BindingID: "b1", Channel: "orca", Profile: "p1"}}
	fPSFail := scriptedOrca(t,
		orcaOK("bot list", `{"bots":[{"id":"bot-1","name":"B1"}]}`),
		orcaOK("bot item list --bot bot-1 --status needs-you --limit 50", `{"items":[]}`),
		orcaOK("bot item list --bot bot-1 --status done --limit 20", `{"items":[]}`),
		orcaOK("automations list", `{"automations":[]}`),
		orcaFailure("worktree ps", "runtime_error"),
	)
	if _, _, complete := wPSFail.collectProactiveEvents(context.Background(), fPSFail, ledger, nowMs); complete {
		t.Fatal("worktree ps failure must set complete=false")
	}

	ctxBeforePS, cancelBeforePS := context.WithCancel(context.Background())
	fCancelBeforePS := &orcaForwarder{bin: "orca"}
	stepBeforePS := 0
	testseam.Swap(t, &orcaExecCommand, func(_ context.Context, _ string, _ ...string) *exec.Cmd {
		stepBeforePS++
		switch stepBeforePS {
		case 1:
			fCancelBeforePS.env = []string{`ORCA_TEST_RESPONSE={"ok":true,"result":{"bots":[{"id":"bot-1","name":"B1"}]}}`}
		case 2, 3:
			fCancelBeforePS.env = []string{`ORCA_TEST_RESPONSE={"ok":true,"result":{"items":[]}}`}
		default:
			cancelBeforePS()
			fCancelBeforePS.env = []string{`ORCA_TEST_RESPONSE={"ok":true,"result":{"automations":[]}}`}
		}
		return exec.CommandContext(context.Background(), "sh", "-c", `printf '%s' "$ORCA_TEST_RESPONSE"`)
	})
	if _, _, complete := (&runnerWorker{binding: runnerBinding{BindingID: "b1"}}).collectProactiveEvents(ctxBeforePS, fCancelBeforePS, ledger, nowMs); complete {
		t.Fatal("canceled ctx before worktree ps must return false")
	}

	ctxMidAgents, cancelMidAgents := context.WithCancel(context.Background())
	fCancelMidAgents := &orcaForwarder{bin: "orca"}
	stepMidAgents := 0
	testseam.Swap(t, &orcaExecCommand, func(_ context.Context, _ string, _ ...string) *exec.Cmd {
		stepMidAgents++
		switch stepMidAgents {
		case 1:
			fCancelMidAgents.env = []string{`ORCA_TEST_RESPONSE={"ok":true,"result":{"bots":[{"id":"bot-1","name":"B1"}]}}`}
		case 2, 3:
			fCancelMidAgents.env = []string{`ORCA_TEST_RESPONSE={"ok":true,"result":{"items":[]}}`}
		case 4:
			fCancelMidAgents.env = []string{`ORCA_TEST_RESPONSE={"ok":true,"result":{"automations":[]}}`}
		case 5:
			fCancelMidAgents.env = []string{`ORCA_TEST_RESPONSE={"ok":true,"result":{"worktrees":[{"botHome":true,"bot":"B1","agents":[{"orcaSessionId":"c1","state":"done","prompt":"p1","stateStartedAt":10},{"orcaSessionId":"c2","state":"done","prompt":"p2","stateStartedAt":11}]}]}}`}
		default:
			cancelMidAgents()
			fCancelMidAgents.env = []string{`ORCA_TEST_RESPONSE={"ok":true,"result":{"state":"working","entries":[]}}`}
		}
		return exec.CommandContext(context.Background(), "sh", "-c", `printf '%s' "$ORCA_TEST_RESPONSE"`)
	})
	if _, _, complete := (&runnerWorker{binding: runnerBinding{BindingID: "b1"}}).collectProactiveEvents(ctxMidAgents, fCancelMidAgents, ledger, nowMs); complete {
		t.Fatal("canceled ctx mid-worktree agents must return false")
	}
}

func TestCrossPlatformCoverageOrcaProactiveNotifyPerChatFIFOAndHeartbeatRollingResilience(t *testing.T) {
	t.Setenv("DWS_CONFIG_DIR", t.TempDir())
	t.Setenv("DWS_ORCA_BOTS_ENABLED", "true")

	now := time.UnixMilli(1797360000000)
	testseam.Swap(t, &runnerNow, func() time.Time { return now })

	if got := proactiveNotifyChatOrderKey(runnerNotifyRequest{BotID: "b1", ChatID: ""}); got != "" {
		t.Fatalf("expected empty order key for empty chat, got %q", got)
	}

	var delivered []string
	failFirst := true
	client := &stubRunnerBridgeClient{
		orcaBotsEnabled:        true,
		proactiveNotifyEnabled: true,
		notifyFn: func(req runnerNotifyRequest) (runnerNotifyData, error) {
			if req.EventID == "chat1-t1" && failFirst {
				failFirst = false
				return runnerNotifyData{}, errors.New("transient PRE mixed-pool error")
			}
			delivered = append(delivered, req.EventID)
			return runnerNotifyData{EventID: req.EventID, DeliveryState: "bridged", BridgeReady: true}, nil
		},
	}

	fEmpty := func() *orcaForwarder {
		return scriptedOrca(t,
			orcaOK("bot list", `{"bots":[{"id":"bot-1","name":"B1"}]}`),
			orcaOK("bot item list --bot bot-1 --status needs-you --limit 50", `{"items":[]}`),
			orcaOK("bot item list --bot bot-1 --status done --limit 20", `{"items":[]}`),
			orcaOK("automations list", `{"automations":[]}`),
			orcaOK("worktree ps", `{"worktrees":[]}`),
		)
	}
	sessions := newOpencodeSessions(filepath.Join(t.TempDir(), "sessions.json"))
	f0 := fEmpty()
	f0.localRunner = true
	f0.sessions = sessions

	w := &runnerWorker{
		binding:                runnerBinding{BindingID: "b-fifo", Channel: "orca", Profile: "p1"},
		client:                 client,
		fwd:                    f0,
		proactiveNotifyTrigger: make(chan struct{}, 1),
	}
	w.setServerBotsEnabled(true)
	w.setServerProactiveNotifyEnabled(true)

	ledgerPath := filepath.Join(t.TempDir(), "ledger.json")
	nowMs := now.UnixMilli()
	ledger := &orcaNotifyLedgerState{
		Version:               orcaNotifyLedgerVersion,
		BaselineDone:          true,
		DoneItemsBaselineDone: true,
		ChatTurnsBaselineDone: true,
		SeenEvents:            map[string]int64{},
		Pending: map[string]*orcaNotifyPendingItem{
			"chat1-t1": {
				Request:       runnerNotifyRequest{BindingID: "b-fifo", EventID: "chat1-t1", Kind: runnerNotifyKindBotReport, BotID: "bot-1", ChatID: "chat-1", Summary: "t1", OccurredAtMs: nowMs - 3000},
				NextAttemptMs: nowMs,
			},
			"chat2-t1": {
				Request:       runnerNotifyRequest{BindingID: "b-fifo", EventID: "chat2-t1", Kind: runnerNotifyKindBotReport, BotID: "bot-1", ChatID: "chat-2", Summary: "c2", OccurredAtMs: nowMs - 2000},
				NextAttemptMs: nowMs,
			},
			"chat1-t2": {
				Request:       runnerNotifyRequest{BindingID: "b-fifo", EventID: "chat1-t2", Kind: runnerNotifyKindBotReport, BotID: "bot-1", ChatID: "chat-1", Summary: "t2", OccurredAtMs: nowMs - 1000},
				NextAttemptMs: nowMs,
			},
		},
	}

	// Pass 1: chat1-t1 fails -> chat2-t1 delivers immediately, chat1-t2 waits without advancing attempts.
	w.runOrcaProactiveNotifyCycle(context.Background(), f0, ledger, ledgerPath)
	if len(delivered) != 1 || delivered[0] != "chat2-t1" {
		t.Fatalf("expected only chat2-t1 delivered when chat1-t1 failed, got %v", delivered)
	}
	if ledger.Pending["chat1-t2"] == nil || ledger.Pending["chat1-t2"].Attempts != 0 {
		t.Fatalf("expected chat1-t2 preserved with 0 attempts, got %+v", ledger.Pending["chat1-t2"])
	}

	fEmptyCached := func() *orcaForwarder {
		return scriptedOrca(t,
			orcaOK("bot list", `{"bots":[{"id":"bot-1","name":"B1"}]}`),
			orcaOK("bot item list --bot bot-1 --status needs-you --limit 50", `{"items":[]}`),
			orcaOK("bot item list --bot bot-1 --status done --limit 20", `{"items":[]}`),
			orcaOK("worktree ps", `{"worktrees":[]}`),
		)
	}
	// Pass 2 (before backoff expires): chat1-t1 NextAttemptMs > nowMs must also keep chat1-t2 blocked.
	now = now.Add(5 * time.Second)
	f1 := fEmptyCached()
	f1.localRunner = true
	f1.sessions = sessions
	w.fwd = f1
	w.runOrcaProactiveNotifyCycle(context.Background(), f1, ledger, ledgerPath)
	if len(delivered) != 1 {
		t.Fatalf("expected chat1-t2 still blocked while chat1-t1 is in backoff, got %v", delivered)
	}

	// Pass 3 (after backoff): chat1-t1 succeeds -> chat1-t2 immediately follows in exact chronological order.
	now = now.Add(20 * time.Second)
	f2 := fEmptyCached()
	f2.localRunner = true
	f2.sessions = sessions
	w.fwd = f2
	w.runOrcaProactiveNotifyCycle(context.Background(), f2, ledger, ledgerPath)
	want := []string{"chat2-t1", "chat1-t1", "chat1-t2"}
	if len(delivered) != len(want) || delivered[0] != want[0] || delivered[1] != want[1] || delivered[2] != want[2] {
		t.Fatalf("expected FIFO delivery order %v, got %v", want, delivered)
	}
	if len(ledger.Pending) != 0 {
		t.Fatalf("expected empty pending after FIFO recovery, got %+v", ledger.Pending)
	}

	// Also verify SESSION_PERSIST_FAILED blocks later events on the same chat.
	now = now.Add(10 * time.Second)
	nowMs = now.UnixMilli()
	testseam.Swap(t, &connectSessionRename, func(_, _ string) error {
		return errors.New("disk full")
	})
	fPersistErr := fEmptyCached()
	fPersistErr.localRunner = true
	fPersistErr.sessions = newOpencodeSessions(filepath.Join(t.TempDir(), "sessions-err.json"))
	w.fwd = fPersistErr
	ledgerPersist := &orcaNotifyLedgerState{
		Version:               orcaNotifyLedgerVersion,
		BaselineDone:          true,
		DoneItemsBaselineDone: true,
		ChatTurnsBaselineDone: true,
		SeenEvents:            map[string]int64{},
		Pending: map[string]*orcaNotifyPendingItem{
			"p1": {Request: runnerNotifyRequest{BindingID: "b-fifo", EventID: "p1", Kind: runnerNotifyKindBotReport, BotID: "bot-1", ChatID: "chat-p", Summary: "1", OccurredAtMs: nowMs - 2000}, NextAttemptMs: nowMs},
			"p2": {Request: runnerNotifyRequest{BindingID: "b-fifo", EventID: "p2", Kind: runnerNotifyKindBotReport, BotID: "bot-1", ChatID: "chat-p", Summary: "2", OccurredAtMs: nowMs - 1000}, NextAttemptMs: nowMs},
		},
	}
	w.runOrcaProactiveNotifyCycle(context.Background(), fPersistErr, ledgerPersist, ledgerPath)
	if ledgerPersist.Pending["p1"].Attempts != 1 || ledgerPersist.Pending["p2"].Attempts != 0 {
		t.Fatalf("expected SESSION_PERSIST_FAILED on p1 to block p2, got p1=%+v p2=%+v", ledgerPersist.Pending["p1"], ledgerPersist.Pending["p2"])
	}

	// Rolling deploy Heartbeat resilience: nil+empty from an old pod must not turn off proactiveNotifyEnabled.
	client.mu.Lock()
	client.proactiveNotifyEnabled = false
	client.proactiveNotifyOmit = true // old pod omits flag and configJson
	client.mu.Unlock()
	if err := w.sendHeartbeat(context.Background(), 1, []string{runnerCapOrcaBots}, []string{runnerOpELTaskV1, runnerOpELOrcaBotV1}); err != nil {
		t.Fatalf("sendHeartbeat old pod failed: %v", err)
	}
	if !w.proactiveNotifyEnabled.Load() {
		t.Fatal("heartbeat from old pod (nil flag + empty configJson) must not disable proactiveNotifyEnabled")
	}
}

func TestCrossPlatformCoverageOrcaNotifySeenEventsLRURefreshStaleCutoffAndFailClosedDetail(t *testing.T) {
	t.Setenv("DWS_CONFIG_DIR", t.TempDir())
	t.Setenv("DWS_ORCA_BOTS_ENABLED", "true")

	now := time.Date(2026, 12, 16, 11, 0, 0, 0, time.UTC)
	testseam.Swap(t, &runnerNow, func() time.Time { return now })
	nowMs := now.UnixMilli()

	// 1. SeenEvents true LRU refresh in memory (without dirty disk writes) + survival across 2048 prune.
	client := &stubRunnerBridgeClient{
		orcaBotsEnabled:        true,
		proactiveNotifyEnabled: true,
	}
	sessions := newOpencodeSessions(filepath.Join(t.TempDir(), "sessions-lru.json"))
	doneAtMs := now.Add(-2 * time.Hour).UnixMilli()
	chatEventID := fmt.Sprintf("chat:bot-1:chat-static:%d", doneAtMs)
	doneItemEventID := doneItemNotifyEventID(orcaBotItemRecord{UID: "u-static", Status: "done", Updated: doneAtMs})

	fLRU := scriptedOrca(t,
		orcaOK("bot list", `{"bots":[{"id":"bot-1","name":"B1"}]}`),
		orcaOK("bot item list --bot bot-1 --status needs-you --limit 50", `{"items":[]}`),
		orcaOK("bot item list --bot bot-1 --status done --limit 20", fmt.Sprintf(`{"items":[{"uid":"u-static","status":"done","title":"Static Done","updatedAt":%d}]}`, doneAtMs)),
		orcaOK("automations list", `{"automations":[]}`),
		orcaOK("worktree ps", fmt.Sprintf(`{"worktrees":[{"botHome":true,"bot":"B1","agents":[{"orcaSessionId":"chat-static","state":"done","prompt":"static","stateStartedAt":%d}]}]}`, doneAtMs)),
	)
	fLRU.localRunner = true
	fLRU.sessions = sessions

	w := &runnerWorker{
		binding:                runnerBinding{BindingID: "b-lru", Channel: "orca", Profile: "p1"},
		client:                 client,
		fwd:                    fLRU,
		proactiveNotifyTrigger: make(chan struct{}, 1),
	}
	w.setServerBotsEnabled(true)
	w.setServerProactiveNotifyEnabled(true)

	ledger := &orcaNotifyLedgerState{
		Version:               orcaNotifyLedgerVersion,
		BaselineDone:          true,
		DoneItemsBaselineDone: true,
		ChatTurnsBaselineDone: true,
		SeenEvents:            make(map[string]int64, orcaNotifyMaxSeenEvents+2),
		Pending:               map[string]*orcaNotifyPendingItem{},
	}
	// Pre-populate 2048 vanished entries newer than the 2 old static entries.
	ledger.SeenEvents[chatEventID] = 100
	ledger.SeenEvents[doneItemEventID] = 101
	for i := 0; i < orcaNotifyMaxSeenEvents; i++ {
		ledger.SeenEvents[fmt.Sprintf("vanished-%04d", i)] = int64(1000 + i)
	}

	ledgerPath := filepath.Join(t.TempDir(), "lru-ledger.json")

	// Clean cycle: both static entries must refresh to nowMs in memory without forcing a disk write.
	w.runOrcaProactiveNotifyCycle(context.Background(), fLRU, ledger, ledgerPath)
	if ledger.SeenEvents[chatEventID] != nowMs || ledger.SeenEvents[doneItemEventID] != nowMs {
		t.Fatalf("expected LRU timestamps refreshed to %d, got chat=%d done=%d", nowMs, ledger.SeenEvents[chatEventID], ledger.SeenEvents[doneItemEventID])
	}
	if _, err := os.Stat(ledgerPath); !os.IsNotExist(err) {
		t.Fatalf("clean LRU refresh should not write ledger to disk, stat err=%v", err)
	}

	// Next cycle triggers 1 new event + sees an already-pending chat turn -> saveOrcaNotifyLedger prunes to 2048, keeping both refreshed static IDs.
	newDoneMs := now.Add(-1 * time.Minute).UnixMilli()
	pendingChatID := fmt.Sprintf("chat:bot-1:chat-pending:%d", newDoneMs)
	ledger.Pending[pendingChatID] = &orcaNotifyPendingItem{
		Request: runnerNotifyRequest{
			BindingID: "b-lru", EventID: pendingChatID, Kind: runnerNotifyKindBotReport,
			BotID: "bot-1", ChatID: "chat-pending", Summary: "pending chat", OccurredAtMs: newDoneMs,
		},
		NextAttemptMs: nowMs + 60_000,
	}
	fPrune := scriptedOrca(t,
		orcaOK("bot list", `{"bots":[{"id":"bot-1","name":"B1"}]}`),
		orcaOK("bot item list --bot bot-1 --status needs-you --limit 50", `{"items":[]}`),
		orcaOK("bot item list --bot bot-1 --status done --limit 20", fmt.Sprintf(`{"items":[{"uid":"u-static","status":"done","title":"Static Done","updatedAt":%d},{"uid":"u-fresh","status":"done","title":"Fresh Done","updatedAt":%d}]}`, doneAtMs, newDoneMs)),
		orcaOK("bot item show u-fresh", `{"events":[{"kind":"status","actor":{"kind":"bot"},"data":{"to":"done"}}]}`),
		orcaOK("worktree ps", fmt.Sprintf(`{"worktrees":[{"botHome":true,"bot":"B1","agents":[{"orcaSessionId":"chat-static","state":"done","prompt":"static","stateStartedAt":%d},{"orcaSessionId":"chat-pending","state":"done","prompt":"pending","stateStartedAt":%d}]}]}`, doneAtMs, newDoneMs)),
	)
	fPrune.localRunner = true
	fPrune.sessions = sessions
	w.fwd = fPrune
	w.runOrcaProactiveNotifyCycle(context.Background(), fPrune, ledger, ledgerPath)
	if ledger.SeenEvents[chatEventID] == 0 || ledger.SeenEvents[doneItemEventID] == 0 {
		t.Fatalf("refreshed active events must survive 2048 LRU prune")
	}
	if ledger.SeenEvents["vanished-0000"] != 0 {
		t.Fatalf("oldest vanished entry should have been evicted")
	}
	if len(client.notifies) != 1 || client.notifies[0].Title != "Fresh Done" {
		t.Fatalf("expected only Fresh Done sent, got %+v", client.notifies)
	}

	// 2. 7-day stale cutoff: old terminal events are silently marked seen, while live waiting items still push.
	staleMs := now.Add(-8 * 24 * time.Hour).UnixMilli()
	staleLedger := &orcaNotifyLedgerState{
		Version:               orcaNotifyLedgerVersion,
		BaselineDone:          true,
		DoneItemsBaselineDone: true,
		ChatTurnsBaselineDone: true,
		SeenEvents:            map[string]int64{},
		Pending:               map[string]*orcaNotifyPendingItem{},
	}
	client.mu.Lock()
	client.notifies = nil
	client.mu.Unlock()
	fStale := scriptedOrca(t,
		orcaOK("bot list", `{"bots":[{"id":"bot-1","name":"B1"}]}`),
		orcaOK("bot item list --bot bot-1 --status needs-you --limit 50", fmt.Sprintf(`{"items":[{"uid":"u-wait","status":"needs_you","title":"Still Waiting","updatedAt":%d}]}`, staleMs)),
		orcaOK("bot item list --bot bot-1 --status done --limit 20", fmt.Sprintf(`{"items":[{"uid":"u-old-done","status":"done","title":"Ancient Done","updatedAt":%d}]}`, staleMs)),
		orcaOK("bot item show u-old-done", `{"events":[{"kind":"status","actor":{"kind":"bot"},"data":{"to":"done"}}]}`),
		orcaOK("worktree ps", `{"worktrees":[]}`),
	)
	fStale.localRunner = true
	fStale.sessions = sessions
	w.fwd = fStale
	stalePath := filepath.Join(t.TempDir(), "stale-ledger.json")
	w.runOrcaProactiveNotifyCycle(context.Background(), fStale, staleLedger, stalePath)
	if len(client.notifies) != 1 || client.notifies[0].Kind != runnerNotifyKindNeedsYou || client.notifies[0].Title != "Still Waiting" {
		t.Fatalf("expected live needs_you delivered and stale item_done suppressed, got %+v", client.notifies)
	}
	staleDoneID := doneItemNotifyEventID(orcaBotItemRecord{UID: "u-old-done", Status: "done", Updated: staleMs})
	if staleLedger.SeenEvents[staleDoneID] == 0 {
		t.Fatalf("stale terminal event should be silently recorded in SeenEvents")
	}

	// 3. inspectDoneItemDetail fail-closed: transient show failure must neither emit nor mark seen; next cycle checks cleanly.
	client.mu.Lock()
	client.notifies = nil
	client.mu.Unlock()
	fcLedger := &orcaNotifyLedgerState{
		Version:               orcaNotifyLedgerVersion,
		BaselineDone:          true,
		DoneItemsBaselineDone: true,
		ChatTurnsBaselineDone: true,
		SeenEvents:            map[string]int64{},
		Pending:               map[string]*orcaNotifyPendingItem{},
	}
	fDetailFail := scriptedOrca(t,
		orcaOK("bot list", `{"bots":[{"id":"bot-1","name":"B1"}]}`),
		orcaOK("bot item list --bot bot-1 --status needs-you --limit 50", `{"items":[]}`),
		orcaOK("bot item list --bot bot-1 --status done --limit 20", fmt.Sprintf(`{"items":[{"uid":"u-owner-flaky","status":"done","title":"Owner Closed","updatedAt":%d}]}`, newDoneMs)),
		orcaFailure("bot item show u-owner-flaky", "transient_ipc_error"),
		orcaOK("worktree ps", `{"worktrees":[]}`),
	)
	fDetailFail.localRunner = true
	fDetailFail.sessions = sessions
	w.fwd = fDetailFail
	fcPath := filepath.Join(t.TempDir(), "fc-ledger.json")
	w.runOrcaProactiveNotifyCycle(context.Background(), fDetailFail, fcLedger, fcPath)
	if len(client.notifies) != 0 || len(fcLedger.SeenEvents) != 0 || len(fcLedger.Pending) != 0 {
		t.Fatalf("transient show failure must fail closed, notifies=%v seen=%v pending=%v", client.notifies, fcLedger.SeenEvents, fcLedger.Pending)
	}

	fDetailOK := scriptedOrca(t,
		orcaOK("bot list", `{"bots":[{"id":"bot-1","name":"B1"}]}`),
		orcaOK("bot item list --bot bot-1 --status needs-you --limit 50", `{"items":[]}`),
		orcaOK("bot item list --bot bot-1 --status done --limit 20", fmt.Sprintf(`{"items":[{"uid":"u-owner-flaky","status":"done","title":"Owner Closed","updatedAt":%d}]}`, newDoneMs)),
		orcaOK("bot item show u-owner-flaky", `{"events":[{"kind":"status","actor":{"kind":"owner"},"data":{"to":"done"}}]}`),
		orcaOK("worktree ps", `{"worktrees":[]}`),
	)
	fDetailOK.localRunner = true
	fDetailOK.sessions = sessions
	w.fwd = fDetailOK
	w.runOrcaProactiveNotifyCycle(context.Background(), fDetailOK, fcLedger, fcPath)
	if len(client.notifies) != 0 {
		t.Fatalf("owner-closed item must still be suppressed once detail succeeds, got %+v", client.notifies)
	}
	ownerClosedID := doneItemNotifyEventID(orcaBotItemRecord{UID: "u-owner-flaky", Status: "done", Updated: newDoneMs})
	if fcLedger.SeenEvents[ownerClosedID] == 0 {
		t.Fatalf("owner-closed item should be marked seen once confirmed")
	}
}

func TestCrossPlatformCoverageOrcaProactiveNotifyHardeningRegressions(t *testing.T) {
	t.Setenv("DWS_CONFIG_DIR", t.TempDir())
	t.Setenv("DWS_ORCA_BOTS_ENABLED", "true")

	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	testseam.Swap(t, &runnerNow, func() time.Time { return now })

	// 1. Rolling-deploy resilience: HSF METHOD_NOT_FOUND & runnerRPCError must NOT brick proactive notify.
	if isRunnerNotifyToolUnsupportedErr(&runnerRPCError{Tool: runnerToolNotify, Code: "METHOD_NOT_FOUND", Message: "Method not found"}) {
		t.Fatal("structured runnerRPCError METHOD_NOT_FOUND must not permanently disable proactive notify")
	}
	if isRunnerNotifyToolUnsupportedErr(&runnerRPCError{Tool: runnerToolNotify, Code: "INTERNAL_ERROR", Message: "route not found"}) {
		t.Fatal("structured runnerRPCError with 'not found' must not permanently disable proactive notify")
	}
	if isRunnerNotifyToolUnsupportedErr(errors.New("HSFException: Method not found: notifyOwner")) {
		t.Fatal("HSF rolling-deploy 'method not found' must be retryable, not permanently unsupported")
	}
	if !isRunnerNotifyToolUnsupportedErr(errors.New(`tool "local_runner_notify" not found`)) {
		t.Fatal("explicit missing MCP tool error must still disable proactive notify")
	}
	if orcaNotifyRPCTimeout <= 15*time.Second {
		t.Fatalf("orcaNotifyRPCTimeout = %v, must exceed MCP 15s server timeout", orcaNotifyRPCTimeout)
	}

	// 2. NO_REPLY markdown/punctuation tolerance + leading-dash IDs rejected safely.
	for _, nr := range []string{"", "NO_REPLY", "`NO_REPLY`", "**NO_REPLY**.", "NO_REPLY。", " \"NO_REPLY\"! "} {
		if !isOrcaNoReplyText(nr) {
			t.Fatalf("isOrcaNoReplyText(%q) = false, want true", nr)
		}
	}
	if isOrcaNoReplyText("...") || isOrcaNoReplyText("正常回复 NO_REPLY") {
		t.Fatal("non-NO_REPLY text must not be filtered")
	}
	if _, ok := buildNeedsYouNotifyRequest("b1", runnerOrcaBotInfo{ID: "bot-1"}, orcaBotItemRecord{UID: "-flag", Status: "needs_you"}, now.UnixMilli()); ok {
		t.Fatal("leading-dash item UID must be rejected")
	}
	if id := doneItemNotifyEventID(orcaBotItemRecord{UID: "--help", Status: "done"}); id != "" {
		t.Fatalf("leading-dash done item UID must be rejected, got %q", id)
	}
	fDashAuto := scriptedOrca(t, orcaOK("automations list", `{"automations":[{"id":"--bad","name":"Bad","enabled":true,"bot":{"botId":"bot-1"}}]}`))
	if autos, ok := fDashAuto.listLocalBotAutomations(context.Background(), map[string]runnerOrcaBotInfo{"bot-1": {ID: "bot-1"}}); !ok || len(autos) != 0 {
		t.Fatalf("leading-dash automation ID must be skipped, got (%+v, %v)", autos, ok)
	}

	// 3. Outbox >64 overflow marks evicted entries in SeenEvents (zero re-add thrashing) + OwnerClosed LRU cap 256.
	ovLedger := &orcaNotifyLedgerState{
		Version:     orcaNotifyLedgerVersion,
		Pending:     make(map[string]*orcaNotifyPendingItem, orcaNotifyMaxOutbox+4),
		OwnerClosed: make(map[string]int64, orcaNotifyMaxOwnerClosed+4),
	}
	for i := 0; i < orcaNotifyMaxOutbox+4; i++ {
		id := fmt.Sprintf("ev-%03d", i)
		ovLedger.Pending[id] = &orcaNotifyPendingItem{
			Request: runnerNotifyRequest{EventID: id, OccurredAtMs: now.UnixMilli() + int64(i)*1000},
		}
	}
	for i := 0; i < orcaNotifyMaxOwnerClosed+4; i++ {
		ovLedger.OwnerClosed[fmt.Sprintf("oc-%03d", i)] = int64(i + 1)
	}
	pruneOrcaNotifyLedger(ovLedger)
	if len(ovLedger.Pending) != orcaNotifyMaxOutbox {
		t.Fatalf("overflow Pending len = %d, want %d", len(ovLedger.Pending), orcaNotifyMaxOutbox)
	}
	for i := 0; i < 4; i++ {
		id := fmt.Sprintf("ev-%03d", i)
		if ovLedger.SeenEvents[id] == 0 {
			t.Fatalf("evicted overflow pending item %s must be recorded in SeenEvents", id)
		}
	}
	if len(ovLedger.OwnerClosed) != orcaNotifyMaxOwnerClosed || ovLedger.OwnerClosed["oc-000"] != 0 {
		t.Fatalf("OwnerClosed LRU prune failed: len=%d oc-000=%d", len(ovLedger.OwnerClosed), ovLedger.OwnerClosed["oc-000"])
	}

	// 4. Paused bot at baseline -> restarted -> partial unpause (fail-closed) -> complete unpause (silent re-baseline) -> new event pushes; vanished paused bot cleaned.
	sessions := newOpencodeSessions(filepath.Join(t.TempDir(), "sessions.json"))
	client := &stubRunnerBridgeClient{orcaBotsEnabled: true, proactiveNotifyEnabled: true}
	ledgerPath := filepath.Join(t.TempDir(), "paused-ledger.json")
	ledger := newOrcaNotifyLedgerState()
	fStartPaused := scriptedOrca(t,
		orcaOK("bot list", `{"bots":[{"id":"bot-p","name":"PausedBot","paused":true},{"id":"bot-gone","name":"GoneBot","paused":true}]}`),
	)
	fStartPaused.localRunner = true
	fStartPaused.sessions = sessions
	w := &runnerWorker{
		binding:                runnerBinding{BindingID: "b-pause", Channel: "orca", Profile: "p1"},
		client:                 client,
		fwd:                    fStartPaused,
		proactiveNotifyTrigger: make(chan struct{}, 1),
	}
	w.setServerBotsEnabled(true)
	w.setServerProactiveNotifyEnabled(true)

	// 4a. Baseline persist failure rolls back BaselineDone (fail-closed) and logs LEDGER_SAVE_FAILED.
	roPath := filepath.Join(t.TempDir(), "file-as-dir")
	if err := os.WriteFile(roPath, []byte("x"), 0o600); err != nil {
		t.Fatalf("write blocker: %v", err)
	}
	w.runOrcaProactiveNotifyCycle(context.Background(), fStartPaused, ledger, filepath.Join(roPath, "ledger.json"))
	if ledger.BaselineDone {
		t.Fatal("failed baseline persistence must roll back BaselineDone")
	}

	// 4a2. If a previously paused bot unpauses while initial baseline is retrying, unpausingBots clears cleanly.
	fUnpauseInitial := scriptedOrca(t,
		orcaOK("bot list", `{"bots":[{"id":"bot-p","name":"PausedBot","paused":false},{"id":"bot-gone","name":"GoneBot","paused":true}]}`),
		orcaOK("bot item list --bot bot-p --status needs-you --limit 50", `{"items":[]}`),
		orcaOK("bot item list --bot bot-p --status done --limit 20", `{"items":[]}`),
		orcaOK("automations list", `{"automations":[]}`),
		orcaOK("worktree ps", `{"worktrees":[]}`),
	)
	fUnpauseInitial.localRunner = true
	fUnpauseInitial.sessions = sessions
	w.fwd = fUnpauseInitial
	w.runOrcaProactiveNotifyCycle(context.Background(), fUnpauseInitial, ledger, filepath.Join(roPath, "ledger.json"))
	if ledger.BaselineDone || ledger.PausedBots["bot-p"] {
		t.Fatalf("initial baseline retry should clear unpausing bot-p and still roll back BaselineDone: %+v", ledger)
	}

	// 4b. Baseline with only paused bots succeeds and persists PausedBots.
	fStartPaused2 := scriptedOrca(t,
		orcaOK("bot list", `{"bots":[{"id":"bot-p","name":"PausedBot","paused":true},{"id":"bot-gone","name":"GoneBot","paused":true}]}`),
	)
	fStartPaused2.localRunner = true
	fStartPaused2.sessions = sessions
	w.fwd = fStartPaused2
	ledger.PausedBots = nil // cover lazy map init when PausedBots is nil
	w.runOrcaProactiveNotifyCycle(context.Background(), fStartPaused2, ledger, ledgerPath)
	if !ledger.BaselineDone || !ledger.PausedBots["bot-p"] || !ledger.PausedBots["bot-gone"] {
		t.Fatalf("expected paused bots persisted at baseline: %+v", ledger)
	}

	// 4c. Reload ledger (restart), unpause bot-p, drop bot-gone; fail worktree ps -> partial scan must NOT push bot-p history and must keep bot-p in PausedBots.
	reloaded := loadOrcaNotifyLedger(ledgerPath)
	now = now.Add(2 * time.Minute)
	fUnpausePartial := scriptedOrca(t,
		orcaOK("bot list", `{"bots":[{"id":"bot-p","name":"PausedBot","paused":false}]}`),
		orcaOK("bot item list --bot bot-p --status needs-you --limit 50", fmt.Sprintf(`{"items":[{"uid":"u-old","status":"needs_you","lastEventId":"e1","title":"Old Wait","updatedAt":%d}]}`, now.Add(-10*time.Minute).UnixMilli())),
		orcaOK("bot item list --bot bot-p --status done --limit 20", fmt.Sprintf(`{"items":[{"uid":"d-old","status":"done","closedAt":%d,"title":"Old Done"}]}`, now.Add(-10*time.Minute).UnixMilli())),
		orcaOK("automations list", `{"automations":[]}`),
		orcaFailure("worktree ps", "runtime_error"),
	)
	fUnpausePartial.localRunner = true
	fUnpausePartial.sessions = sessions
	w.fwd = fUnpausePartial
	w.runOrcaProactiveNotifyCycle(context.Background(), fUnpausePartial, reloaded, ledgerPath)
	if len(client.notifies) != 0 || !reloaded.PausedBots["bot-p"] || reloaded.PausedBots["bot-gone"] {
		t.Fatalf("partial unpause scan must stay fail-closed and prune gone bot: notifies=%v paused=%+v", client.notifies, reloaded.PausedBots)
	}

	// 4d. Next complete scan silently seeds all old bot-p history (needs_you, done, chat_turn) without calling item show or agent read.
	now = now.Add(2 * time.Minute)
	oldTs := now.Add(-10 * time.Minute).UnixMilli()
	fUnpauseFull := scriptedOrca(t,
		orcaOK("bot list", `{"bots":[{"id":"bot-p","name":"PausedBot","paused":false}]}`),
		orcaOK("bot item list --bot bot-p --status needs-you --limit 50", fmt.Sprintf(`{"items":[{"uid":"u-old","status":"needs_you","lastEventId":"e1","title":"Old Wait","updatedAt":%d}]}`, oldTs)),
		orcaOK("bot item list --bot bot-p --status done --limit 20", fmt.Sprintf(`{"items":[{"uid":"d-old","status":"done","closedAt":%d,"title":"Old Done"}]}`, oldTs)),
		orcaOK("automations list", `{"automations":[]}`),
		orcaOK("worktree ps", fmt.Sprintf(`{"worktrees":[{"botHome":true,"bot":"PausedBot","agents":[{"orcaSessionId":"c-old","state":"done","prompt":"old chat","stateStartedAt":%d}]}]}`, oldTs)),
	)
	fUnpauseFull.localRunner = true
	fUnpauseFull.sessions = sessions
	w.fwd = fUnpauseFull
	w.runOrcaProactiveNotifyCycle(context.Background(), fUnpauseFull, reloaded, ledgerPath)
	if len(client.notifies) != 0 || reloaded.PausedBots["bot-p"] {
		t.Fatalf("complete unpause scan must silently re-baseline bot-p: notifies=%v paused=%+v", client.notifies, reloaded.PausedBots)
	}
	if reloaded.SeenEvents["item:u-old:e1"] == 0 || reloaded.SeenEvents[fmt.Sprintf("chat:bot-p:c-old:%d", oldTs)] == 0 {
		t.Fatalf("unpaused bot history must be in SeenEvents: %+v", reloaded.SeenEvents)
	}

	// 4e. Brand-new event on unpaused bot-p now notifies immediately!
	now = now.Add(2 * time.Minute)
	fAfterUnpause := scriptedOrca(t,
		orcaOK("bot list", `{"bots":[{"id":"bot-p","name":"PausedBot","paused":false}]}`),
		orcaOK("bot item list --bot bot-p --status needs-you --limit 50", fmt.Sprintf(`{"items":[{"uid":"u-new","status":"needs_you","lastEventId":"e2","title":"Fresh After Unpause","updatedAt":%d}]}`, now.UnixMilli())),
		orcaOK("bot item list --bot bot-p --status done --limit 20", `{"items":[]}`),
		orcaOK("automations list", `{"automations":[]}`),
		orcaOK("worktree ps", `{"worktrees":[]}`),
	)
	fAfterUnpause.localRunner = true
	fAfterUnpause.sessions = sessions
	w.fwd = fAfterUnpause
	w.runOrcaProactiveNotifyCycle(context.Background(), fAfterUnpause, reloaded, ledgerPath)
	if len(client.notifies) != 1 || client.notifies[0].Title != "Fresh After Unpause" {
		t.Fatalf("expected fresh event after unpause to push, got %+v", client.notifies)
	}

	// 5. Stale 60s automation cache refreshed when a brand-new chat turn completes -> single automation_completed, ZERO duplicate bot_report!
	client.mu.Lock()
	client.notifies = nil
	client.mu.Unlock()
	// Cycle A seeds empty automation cache.
	fAutoSeed := scriptedOrca(t,
		orcaOK("bot list", `{"bots":[{"id":"bot-1","name":"B1"}]}`),
		orcaOK("bot item list --bot bot-1 --status needs-you --limit 50", `{"items":[]}`),
		orcaOK("bot item list --bot bot-1 --status done --limit 20", `{"items":[]}`),
		orcaOK("automations list", `{"automations":[]}`),
		orcaOK("worktree ps", `{"worktrees":[]}`),
	)
	fAutoSeed.localRunner = true
	fAutoSeed.sessions = sessions
	wAuto := &runnerWorker{
		binding:                runnerBinding{BindingID: "b-auto", Channel: "orca", Profile: "p1"},
		client:                 client,
		fwd:                    fAutoSeed,
		proactiveNotifyTrigger: make(chan struct{}, 1),
	}
	wAuto.setServerBotsEnabled(true)
	wAuto.setServerProactiveNotifyEnabled(true)
	autoLedger := newOrcaNotifyLedgerState()
	autoLedger.BaselineDone = true
	autoLedger.DoneItemsBaselineDone = true
	autoLedger.ChatTurnsBaselineDone = true
	autoLedgerPath := filepath.Join(t.TempDir(), "auto-ledger.json")
	wAuto.runOrcaProactiveNotifyCycle(context.Background(), fAutoSeed, autoLedger, autoLedgerPath)

	// Cycle B (15s later, cache still hot!): new --once automation finishes in chat-once1.
	now = now.Add(15 * time.Second)
	runTs := now.UnixMilli()
	fAutoFresh := scriptedOrca(t,
		orcaOK("bot list", `{"bots":[{"id":"bot-1","name":"B1"}]}`),
		orcaOK("bot item list --bot bot-1 --status needs-you --limit 50", `{"items":[]}`),
		orcaOK("bot item list --bot bot-1 --status done --limit 20", `{"items":[]}`),
		orcaOK("worktree ps", fmt.Sprintf(`{"worktrees":[{"botHome":true,"bot":"B1","agents":[{"orcaSessionId":"chat-once1","state":"done","prompt":"巡检\n[Orca: it is 2026-12-16]","stateStartedAt":%d}]}]}`, runTs)),
		orcaOK("agent read orca_session_id:chat-once1 --limit 100", `{"state":"done","entries":[{"kind":"message","role":"user","text":"巡检\n[Orca: it is 2026-12-16]"},{"kind":"message","role":"assistant","text":"巡检全绿"}]}`),
		// Cache refresh triggered before emitting bot_report:
		orcaOK("automations list", `{"automations":[{"id":"a-once","name":"即时巡检","enabled":true,"bot":{"botId":"bot-1"}}]}`),
		orcaOK("automations runs --id a-once --limit 20", fmt.Sprintf(`{"runs":[{"id":"r-once","trigger":"scheduled","status":"completed","scheduledFor":%d,"chatSessionId":"chat-once1","outputSnapshot":"巡检全绿"}]}`, runTs)),
	)
	fAutoFresh.localRunner = true
	fAutoFresh.sessions = sessions
	wAuto.fwd = fAutoFresh
	wAuto.runOrcaProactiveNotifyCycle(context.Background(), fAutoFresh, autoLedger, autoLedgerPath)
	if len(client.notifies) != 1 || client.notifies[0].Kind != runnerNotifyKindAutomationCompleted || client.notifies[0].EventID != "auto:a-once:r-once:completed" {
		t.Fatalf("expected single automation_completed with zero bot_report duplicate, got %+v", client.notifies)
	}

	// 5b. Cache refresh error paths (automations list fail, runs fail, ctx cancel during refresh) fail closed without emitting duplicate bot_report.
	for _, mode := range []string{"list-fail", "runs-fail", "ctx-cancel"} {
		now = now.Add(5 * time.Second)
		ts := now.UnixMilli()
		wAuto.notifyAutoCache = orcaNotifyAutomationCache{botSig: "bot-1", fetchedMs: now.UnixMilli(), items: nil}
		subCtx, subCancel := context.WithCancel(context.Background())
		var fErr *orcaForwarder
		switch mode {
		case "list-fail":
			fErr = scriptedOrca(t,
				orcaOK("bot list", `{"bots":[{"id":"bot-1","name":"B1"}]}`),
				orcaOK("bot item list --bot bot-1 --status needs-you --limit 50", `{"items":[]}`),
				orcaOK("bot item list --bot bot-1 --status done --limit 20", `{"items":[]}`),
				orcaOK("worktree ps", fmt.Sprintf(`{"worktrees":[{"botHome":true,"bot":"B1","agents":[{"orcaSessionId":"chat-rf1","state":"done","prompt":"hi","stateStartedAt":%d}]}]}`, ts)),
				orcaOK("agent read orca_session_id:chat-rf1 --limit 100", `{"state":"done","entries":[{"kind":"message","role":"user","text":"hi"},{"kind":"message","role":"assistant","text":"ok"}]}`),
				orcaFailure("automations list", "runtime_error"),
			)
		case "runs-fail":
			fErr = scriptedOrca(t,
				orcaOK("bot list", `{"bots":[{"id":"bot-1","name":"B1"}]}`),
				orcaOK("bot item list --bot bot-1 --status needs-you --limit 50", `{"items":[]}`),
				orcaOK("bot item list --bot bot-1 --status done --limit 20", `{"items":[]}`),
				orcaOK("worktree ps", fmt.Sprintf(`{"worktrees":[{"botHome":true,"bot":"B1","agents":[{"orcaSessionId":"chat-rf2","state":"done","prompt":"hi","stateStartedAt":%d}]}]}`, ts)),
				orcaOK("agent read orca_session_id:chat-rf2 --limit 100", `{"state":"done","entries":[{"kind":"message","role":"user","text":"hi"},{"kind":"message","role":"assistant","text":"ok"}]}`),
				orcaOK("automations list", `{"automations":[{"id":"a-rf","name":"RF","enabled":true,"bot":{"botId":"bot-1"}}]}`),
				orcaFailure("automations runs --id a-rf --limit 20", "runtime_error"),
			)
		case "ctx-cancel":
			fErr = &orcaForwarder{bin: "orca"}
			step := 0
			testseam.Swap(t, &orcaExecCommand, func(_ context.Context, _ string, _ ...string) *exec.Cmd {
				step++
				var resp string
				switch step {
				case 1:
					resp = `{"ok":true,"result":{"bots":[{"id":"bot-1","name":"B1"}]}}`
				case 2, 3:
					resp = `{"ok":true,"result":{"items":[]}}`
				case 4:
					resp = fmt.Sprintf(`{"ok":true,"result":{"worktrees":[{"botHome":true,"bot":"B1","agents":[{"orcaSessionId":"chat-rf3","state":"done","prompt":"hi","stateStartedAt":%d}]}]}}`, ts)
				case 5:
					resp = `{"ok":true,"result":{"state":"done","entries":[{"kind":"message","role":"user","text":"hi"},{"kind":"message","role":"assistant","text":"ok"}]}}`
				case 6:
					resp = `{"ok":true,"result":{"automations":[{"id":"a-c1","name":"C1","enabled":true,"bot":{"botId":"bot-1"}},{"id":"a-c2","name":"C2","enabled":true,"bot":{"botId":"bot-1"}}]}}`
				default:
					subCancel()
					resp = `{"ok":true,"result":{"runs":[]}}`
				}
				fErr.env = []string{"ORCA_TEST_RESPONSE=" + resp}
				return exec.CommandContext(context.Background(), "sh", "-c", `printf '%s' "$ORCA_TEST_RESPONSE"`)
			})
		}
		if evs, _, comp := wAuto.collectProactiveEvents(subCtx, fErr, autoLedger, ts); comp || len(evs) != 0 {
			t.Fatalf("mode %s expected fail-closed (nil, false), got (%+v, %v)", mode, evs, comp)
		}
		subCancel()
	}

	// 6. OwnerClosed persistence across restart: owner-closed item must NOT suppress a real desktop chat turn in same chat after restart.
	ocLedgerPath := filepath.Join(t.TempDir(), "oc-ledger.json")
	ocLedger := &orcaNotifyLedgerState{
		Version:               orcaNotifyLedgerVersion,
		BaselineDone:          true,
		DoneItemsBaselineDone: true,
		ChatTurnsBaselineDone: true,
		SeenEvents:            map[string]int64{},
		Pending:               map[string]*orcaNotifyPendingItem{},
	}
	client.mu.Lock()
	client.notifies = nil
	client.mu.Unlock()
	now = now.Add(2 * time.Minute)
	ocTs := now.UnixMilli()
	fOwnerClose := scriptedOrca(t,
		orcaOK("bot list", `{"bots":[{"id":"bot-1","name":"B1"}]}`),
		orcaOK("bot item list --bot bot-1 --status needs-you --limit 50", `{"items":[]}`),
		orcaOK("bot item list --bot bot-1 --status done --limit 20", fmt.Sprintf(`{"items":[{"uid":"u-oc","status":"done","closedAt":%d,"title":"Owner Closed","chat":{"id":"chat-oc"}}]}`, ocTs)),
		orcaOK("bot item show u-oc", `{"events":[{"kind":"status","actor":{"kind":"owner"},"data":{"to":"done"}}]}`),
		orcaOK("automations list", `{"automations":[]}`),
		orcaOK("worktree ps", `{"worktrees":[]}`),
	)
	fOwnerClose.localRunner = true
	fOwnerClose.sessions = sessions
	wOC1 := &runnerWorker{binding: runnerBinding{BindingID: "b-oc", Channel: "orca", Profile: "p1"}, client: client, fwd: fOwnerClose}
	wOC1.setServerBotsEnabled(true)
	wOC1.setServerProactiveNotifyEnabled(true)
	wOC1.runOrcaProactiveNotifyCycle(context.Background(), fOwnerClose, ocLedger, ocLedgerPath)
	if len(client.notifies) != 0 || ocLedger.OwnerClosed[fmt.Sprintf("item:u-oc:done:%d", ocTs)] == 0 {
		t.Fatalf("owner-closed item must persist in OwnerClosed: notifies=%v oc=%+v", client.notifies, ocLedger.OwnerClosed)
	}

	// Restart worker (reload ledger from disk), desktop chat turn completes in chat-oc 30s later -> MUST notify!
	ocReloaded := loadOrcaNotifyLedger(ocLedgerPath)
	now = now.Add(30 * time.Second)
	chatTs := now.UnixMilli()
	fAfterRestart := scriptedOrca(t,
		orcaOK("bot list", `{"bots":[{"id":"bot-1","name":"B1"}]}`),
		orcaOK("bot item list --bot bot-1 --status needs-you --limit 50", `{"items":[]}`),
		orcaOK("bot item list --bot bot-1 --status done --limit 20", fmt.Sprintf(`{"items":[{"uid":"u-oc","status":"done","closedAt":%d,"title":"Owner Closed","chat":{"id":"chat-oc"}}]}`, ocTs)),
		orcaOK("automations list", `{"automations":[]}`),
		orcaOK("worktree ps", fmt.Sprintf(`{"worktrees":[{"botHome":true,"bot":"B1","agents":[{"orcaSessionId":"chat-oc","state":"done","prompt":"重启后继续聊","stateStartedAt":%d}]}]}`, chatTs)),
		orcaOK("agent read orca_session_id:chat-oc --limit 100", `{"state":"done","entries":[{"kind":"message","role":"user","text":"重启后继续聊"},{"kind":"message","role":"assistant","text":"重启后新结论"}]}`),
	)
	fAfterRestart.localRunner = true
	fAfterRestart.sessions = sessions
	wOC2 := &runnerWorker{binding: runnerBinding{BindingID: "b-oc", Channel: "orca", Profile: "p1"}, client: client, fwd: fAfterRestart}
	wOC2.setServerBotsEnabled(true)
	wOC2.setServerProactiveNotifyEnabled(true)
	wOC2.runOrcaProactiveNotifyCycle(context.Background(), fAfterRestart, ocReloaded, ocLedgerPath)
	if len(client.notifies) != 1 || client.notifies[0].Summary != "重启后新结论" {
		t.Fatalf("desktop chat after restart must not be suppressed by persisted owner-closed item, got %+v", client.notifies)
	}

	// 7. Stale (>7d) pending terminal item pruned on drain + stateless runner clears ChatID instead of retrying 12x + fenced plain default-bot chat.
	client.mu.Lock()
	client.notifies = nil
	client.mu.Unlock()
	statelessFwd := scriptedOrca(t,
		orcaOK("bot list", `{"bots":[{"id":"bot-1","name":"B1"}]}`),
		orcaOK("bot item list --bot bot-1 --status needs-you --limit 50", `{"items":[]}`),
		orcaOK("bot item list --bot bot-1 --status done --limit 20", `{"items":[]}`),
		orcaOK("automations list", `{"automations":[]}`),
		orcaOK("worktree ps", `{"worktrees":[]}`),
	)
	statelessFwd.localRunner = true
	statelessFwd.sessions = nil // stateless --agent-memory=false
	wStateless := &runnerWorker{binding: runnerBinding{BindingID: "b-sl", Channel: "orca", Profile: "p1"}, client: client, fwd: statelessFwd}
	wStateless.setServerBotsEnabled(true)
	wStateless.setServerProactiveNotifyEnabled(true)
	slLedger := newOrcaNotifyLedgerState()
	slLedger.BaselineDone = true
	slLedger.DoneItemsBaselineDone = true
	slLedger.ChatTurnsBaselineDone = true
	slLedger.Pending["ev-stale-pending"] = &orcaNotifyPendingItem{
		Request:       runnerNotifyRequest{BindingID: "b-sl", EventID: "ev-stale-pending", Kind: runnerNotifyKindBotReport, BotID: "bot-1", Summary: "ancient", OccurredAtMs: now.Add(-8 * 24 * time.Hour).UnixMilli()},
		NextAttemptMs: now.UnixMilli(),
	}
	slLedger.Pending["ev-stateless-chat"] = &orcaNotifyPendingItem{
		Request:       runnerNotifyRequest{BindingID: "b-sl", EventID: "ev-stateless-chat", Kind: runnerNotifyKindBotReport, BotID: "bot-1", ChatID: "chat-sl", Summary: "live stateless", OccurredAtMs: now.UnixMilli() - 1000},
		NextAttemptMs: now.UnixMilli(),
	}
	wStateless.runOrcaProactiveNotifyCycle(context.Background(), statelessFwd, slLedger, filepath.Join(t.TempDir(), "sl-ledger.json"))
	if slLedger.SeenEvents["ev-stale-pending"] == 0 || slLedger.Pending["ev-stale-pending"] != nil {
		t.Fatalf("stale pending terminal event must be pruned without sending: %+v", slLedger)
	}
	if len(client.notifies) != 1 || client.notifies[0].EventID != "ev-stateless-chat" || client.notifies[0].ChatID != "" {
		t.Fatalf("stateless runner should clear ChatID and deliver non-resumable alert, got %+v", client.notifies)
	}

	// Default-bot fenced plain chat ID must also return errProactiveBotChatFenced.
	fDefFenced := &orcaForwarder{bin: "orca", bot: "bot-def", localRunner: true, sessions: newOpencodeSessions(filepath.Join(t.TempDir(), "def.json"))}
	wDefFenced := &runnerWorker{fwd: fDefFenced, issued: map[string]string{"chat-plain-fenced": "fenced"}}
	if _, err := wDefFenced.registerProactiveBotChatSession("bot-def", "chat-plain-fenced"); !errors.Is(err, errProactiveBotChatFenced) {
		t.Fatalf("default bot plain fenced chat must return errProactiveBotChatFenced, got %v", err)
	}
}

func TestCrossPlatformCoverageOrcaNeedsYouChoiceCard(t *testing.T) {
	nowMs := time.Now().UnixMilli()
	bot := runnerOrcaBotInfo{ID: "bot-66", Name: "66"}

	// 1. Structured single-select Needs you item builds full choice card payload (tags, title, subtitle, context + option details, recommended).
	item := orcaBotItemRecord{
		UID:    "item-850",
		Number: 850,
		Title:  "Release 模板 V53→V55 推全量 (default 100%)",
		Status: "needs_you",
		Chat: &struct {
			ID    string `json:"id"`
			Kind  string `json:"kind"`
			Title string `json:"title"`
			Gone  bool   `json:"gone"`
		}{ID: "chat-850", Kind: "chat"},
		Question: &orcaBotItemQuestionRec{
			EventID: "e23",
			Text:    "已复核原单，只剩最终审批确认。\n\nAICF 12175607 普通审批2 请你本人点，点完回「批了」？\n   - 好了 (recommended): 立即继续推进\n   - 稍后再说: 先挂起",
			Gist:    "短摘要",
			Decisions: []orcaBotItemDecisionRec{{
				Question: "AICF 12175607 普通审批2 请你本人点，点完回「批了」？",
				Replies: []orcaBotItemReplyRec{
					{Label: "好了", Detail: "立即继续推进", Recommended: true},
					{Label: "稍后再说", Detail: "先挂起"},
				},
			}},
		},
	}
	req, emit := buildNeedsYouNotifyRequest("bind-1", bot, item, nowMs)
	if !emit {
		t.Fatalf("expected needs_you item to emit")
	}
	var meta struct {
		Source     string                   `json:"source"`
		ItemUID    string                   `json:"itemUid"`
		ItemNumber int                      `json:"itemNumber"`
		ItemTitle  string                   `json:"itemTitle"`
		Choice     *orcaNotifyChoicePayload `json:"choice"`
	}
	if err := json.Unmarshal([]byte(req.MetaJSON), &meta); err != nil {
		t.Fatalf("unmarshal metaJson: %v", err)
	}
	if meta.Choice == nil {
		t.Fatalf("expected structured choice payload in metaJson, got %s", req.MetaJSON)
	}
	if meta.ItemNumber != 850 || meta.ItemTitle != "Release 模板 V53→V55 推全量 (default 100%)" {
		t.Fatalf("unexpected item metadata: %+v", meta)
	}
	if len(meta.Choice.Tags) != 2 || meta.Choice.Tags[0] != "Orca · 66" || meta.Choice.Tags[1] != "Needs you" {
		t.Fatalf("unexpected tags: %+v", meta.Choice.Tags)
	}
	if meta.Choice.Title != "AICF 12175607 普通审批2 请你本人点，点完回「批了」？" {
		t.Fatalf("unexpected choice title: %q", meta.Choice.Title)
	}
	if meta.Choice.Text != "事项 #850 · Release 模板 V53→V55 推全量 (default 100%)" {
		t.Fatalf("unexpected choice subtitle: %q", meta.Choice.Text)
	}
	if !strings.Contains(meta.Choice.Context, "已复核原单，只剩最终审批确认。") || !strings.Contains(meta.Choice.Context, "A. 好了：立即继续推进") {
		t.Fatalf("unexpected choice context: %q", meta.Choice.Context)
	}
	if meta.Choice.Recommended == nil || *meta.Choice.Recommended != 0 {
		t.Fatalf("expected recommended=0, got %+v", meta.Choice.Recommended)
	}

	// 2. Context fallbacks (gist, desc, detail-only) + subtitle variants + nameless bot + UTF-8 truncation.
	if got := truncateUTF8Bytes("你好世界", 5); got != "你" {
		t.Fatalf("expected clean UTF-8 truncation, got %q", got)
	}
	gistItem := item
	gistItem.Number = 0
	gistItem.Title = "无编号事项"
	gistItem.Question = &orcaBotItemQuestionRec{
		EventID: "e24",
		Text:    "是否发布？",
		Gist:    "来自 gist 的上下文",
		Decisions: []orcaBotItemDecisionRec{{
			Question: "是否发布？",
			Replies:  []orcaBotItemReplyRec{{Label: "发布"}, {Label: "取消"}},
		}},
	}
	if c := buildNeedsYouChoicePayload(runnerOrcaBotInfo{ID: "bot-noname"}, gistItem); c == nil || c.Tags[0] != "Orca" || c.Text != "无编号事项" || c.Context != "来自 gist 的上下文" {
		t.Fatalf("unexpected gist fallback choice: %+v", c)
	}

	descItem := gistItem
	descItem.Number = 12
	descItem.Title = ""
	descItem.Desc = "来自 description 的上下文"
	descItem.Question = &orcaBotItemQuestionRec{
		EventID: "e25",
		Text:    "继续吗？",
		Decisions: []orcaBotItemDecisionRec{{
			Question: "继续吗？",
			Replies:  []orcaBotItemReplyRec{{Label: "是"}, {Label: "否"}},
		}},
	}
	if c := buildNeedsYouChoicePayload(bot, descItem); c == nil || c.Text != "事项 #12" || c.Context != "来自 description 的上下文" {
		t.Fatalf("unexpected desc fallback choice: %+v", c)
	}

	detailOnly := descItem
	detailOnly.Desc = ""
	detailOnly.Question = &orcaBotItemQuestionRec{
		EventID: "e26",
		Text:    "选哪个？",
		Decisions: []orcaBotItemDecisionRec{{
			Question: "选哪个？",
			Replies:  []orcaBotItemReplyRec{{Label: "甲", Detail: "快"}, {Label: "乙"}},
		}},
	}
	if c := buildNeedsYouChoicePayload(bot, detailOnly); c == nil || c.Context != "A. 甲：快" {
		t.Fatalf("unexpected detail-only context: %+v", c)
	}

	// 3. Guardrails & data-driven contract eval matrix:
	// non-resumable chat, multi-select, multi-decision, <2/>6 options, empty prompt/label,
	// duplicate labels, exact 80/40 rune boundaries vs 81/41 over-limit (must NOT truncate — fall back to Markdown).
	noChat := item
	noChat.Chat = nil
	reqNoChat, emitNoChat := buildNeedsYouNotifyRequest("bind-1", bot, noChat, nowMs)
	if !emitNoChat || strings.Contains(reqNoChat.MetaJSON, `"choice"`) {
		t.Fatalf("non-resumable item must not emit choice card: %s", reqNoChat.MetaJSON)
	}
	evalCases := []struct {
		name        string
		item        orcaBotItemRecord
		wantChoice  bool
		wantOpts    int
		wantRec     *int
		wantTitleIn string
	}{
		{
			name:       "nil_question_falls_back_to_markdown",
			item:       orcaBotItemRecord{UID: "u-nil-q", Status: "needs_you"},
			wantChoice: false,
		},
		{
			name:       "multi_select_falls_back_to_markdown",
			item:       orcaBotItemRecord{UID: "u-multi", Status: "needs_you", Question: &orcaBotItemQuestionRec{Decisions: []orcaBotItemDecisionRec{{Question: "多选？", Multi: true, Replies: []orcaBotItemReplyRec{{Label: "A"}, {Label: "B"}}}}}},
			wantChoice: false,
		},
		{
			name: "multi_decision_falls_back_to_markdown",
			item: orcaBotItemRecord{UID: "u-two-ask", Status: "needs_you", Question: &orcaBotItemQuestionRec{Decisions: []orcaBotItemDecisionRec{
				{Question: "问题1？", Replies: []orcaBotItemReplyRec{{Label: "A"}, {Label: "B"}}},
				{Question: "问题2？", Replies: []orcaBotItemReplyRec{{Label: "C"}, {Label: "D"}}},
			}}},
			wantChoice: false,
		},
		{
			name:       "zero_options_falls_back_to_markdown",
			item:       orcaBotItemRecord{UID: "u-zero-opt", Status: "needs_you", Question: &orcaBotItemQuestionRec{Decisions: []orcaBotItemDecisionRec{{Question: "纯文本问询？"}}}},
			wantChoice: false,
		},
		{
			name:       "one_option_falls_back_to_markdown",
			item:       orcaBotItemRecord{UID: "u-one-opt", Status: "needs_you", Question: &orcaBotItemQuestionRec{Decisions: []orcaBotItemDecisionRec{{Question: "单选？", Replies: []orcaBotItemReplyRec{{Label: "A"}}}}}},
			wantChoice: false,
		},
		{
			name: "seven_options_falls_back_to_markdown",
			item: orcaBotItemRecord{UID: "u-seven-opt", Status: "needs_you", Question: &orcaBotItemQuestionRec{Decisions: []orcaBotItemDecisionRec{{Question: "七选一？", Replies: []orcaBotItemReplyRec{
				{Label: "1"}, {Label: "2"}, {Label: "3"}, {Label: "4"}, {Label: "5"}, {Label: "6"}, {Label: "7"},
			}}}}},
			wantChoice: false,
		},
		{
			name: "six_options_allowed_with_recommended",
			item: orcaBotItemRecord{UID: "u-six-opt", Status: "needs_you", Question: &orcaBotItemQuestionRec{Decisions: []orcaBotItemDecisionRec{{Question: "六选一？", Replies: []orcaBotItemReplyRec{
				{Label: "1"}, {Label: "2"}, {Label: "3", Recommended: true}, {Label: "4"}, {Label: "5"}, {Label: "6"},
			}}}}},
			wantChoice:  true,
			wantOpts:    6,
			wantRec:     func() *int { v := 2; return &v }(),
			wantTitleIn: "六选一？",
		},
		{
			name:       "empty_question_falls_back_to_markdown",
			item:       orcaBotItemRecord{UID: "u-empty-q", Status: "needs_you", Question: &orcaBotItemQuestionRec{Decisions: []orcaBotItemDecisionRec{{Question: "   ", Replies: []orcaBotItemReplyRec{{Label: "A"}, {Label: "B"}}}}}},
			wantChoice: false,
		},
		{
			name:       "empty_label_falls_back_to_markdown",
			item:       orcaBotItemRecord{UID: "u-empty-lbl", Status: "needs_you", Question: &orcaBotItemQuestionRec{Decisions: []orcaBotItemDecisionRec{{Question: "空标签？", Replies: []orcaBotItemReplyRec{{Label: "A"}, {Label: "   "}}}}}},
			wantChoice: false,
		},
		{
			name:       "duplicate_labels_fall_back_to_markdown",
			item:       orcaBotItemRecord{UID: "u-dup-lbl", Status: "needs_you", Question: &orcaBotItemQuestionRec{Decisions: []orcaBotItemDecisionRec{{Question: "重复？", Replies: []orcaBotItemReplyRec{{Label: "A"}, {Label: "A"}}}}}},
			wantChoice: false,
		},
		{
			name: "exact_80_rune_question_and_40_rune_option_allowed",
			item: orcaBotItemRecord{UID: "u-exact-limit", Status: "needs_you", Question: &orcaBotItemQuestionRec{Decisions: []orcaBotItemDecisionRec{{
				Question: strings.Repeat("问", 80),
				Replies:  []orcaBotItemReplyRec{{Label: strings.Repeat("选", 40)}, {Label: "取消"}},
			}}}},
			wantChoice:  true,
			wantOpts:    2,
			wantTitleIn: strings.Repeat("问", 80),
		},
		{
			name: "over_80_rune_question_must_not_truncate_and_falls_back",
			item: orcaBotItemRecord{UID: "u-over-q", Status: "needs_you", Question: &orcaBotItemQuestionRec{Decisions: []orcaBotItemDecisionRec{{
				Question: strings.Repeat("问", 81),
				Replies:  []orcaBotItemReplyRec{{Label: "同意"}, {Label: "拒绝"}},
			}}}},
			wantChoice: false,
		},
		{
			name: "over_40_rune_option_must_not_truncate_and_falls_back",
			item: orcaBotItemRecord{UID: "u-over-opt", Status: "needs_you", Question: &orcaBotItemQuestionRec{Decisions: []orcaBotItemDecisionRec{{
				Question: "是否执行？",
				Replies:  []orcaBotItemReplyRec{{Label: strings.Repeat("选", 41)}, {Label: "暂缓"}},
			}}}},
			wantChoice: false,
		},
		{
			name: "whitespace_collapsed_within_limit_allowed",
			item: orcaBotItemRecord{UID: "u-ws-collapse", Status: "needs_you", Question: &orcaBotItemQuestionRec{Decisions: []orcaBotItemDecisionRec{{
				Question: "   " + strings.Repeat("问", 78) + "   \n\t  吗 ",
				Replies:  []orcaBotItemReplyRec{{Label: "  " + strings.Repeat("选", 38) + "   项 "}, {Label: "取消"}},
			}}}},
			wantChoice: true,
			wantOpts:   2,
		},
	}
	for _, tc := range evalCases {
		t.Run(tc.name, func(t *testing.T) {
			c := buildNeedsYouChoicePayload(bot, tc.item)
			if !tc.wantChoice {
				if c != nil {
					t.Fatalf("expected nil choice for %s, got %+v", tc.name, c)
				}
				return
			}
			if c == nil {
				t.Fatalf("expected choice payload for %s, got nil", tc.name)
			}
			if len(c.Options) != tc.wantOpts {
				t.Fatalf("expected %d options, got %d (%+v)", tc.wantOpts, len(c.Options), c.Options)
			}
			if tc.wantRec != nil && (c.Recommended == nil || *c.Recommended != *tc.wantRec) {
				t.Fatalf("expected recommended=%d, got %+v", *tc.wantRec, c.Recommended)
			}
			if tc.wantTitleIn != "" && c.Title != tc.wantTitleIn {
				t.Fatalf("expected exact untruncated title %q, got %q", tc.wantTitleIn, c.Title)
			}
		})
	}

	// 4. Post-question approval constraints must be preserved while duplicate prompt/option lines are removed.
	postConstraintItem := orcaBotItemRecord{
		UID:    "item-post-constraint",
		Number: 851,
		Title:  "发布审批",
		Status: "needs_you",
		Question: &orcaBotItemQuestionRec{
			EventID: "e27",
			Text:    "已复核。\n是否发布？\n\n- 发布 (recommended): 先发灰度\n* 暂缓\n仅批准灰度，禁止全量\n- 发布：禁止在周五执行",
			Decisions: []orcaBotItemDecisionRec{{
				Question: "是否发布？",
				Replies: []orcaBotItemReplyRec{
					{Label: "发布", Detail: "先发灰度", Recommended: true},
					{Label: "暂缓"},
				},
			}},
		},
	}
	cPost := buildNeedsYouChoicePayload(bot, postConstraintItem)
	if cPost == nil {
		t.Fatalf("expected choice payload for post-constraint item")
	}
	if !strings.Contains(cPost.Context, "已复核。") || !strings.Contains(cPost.Context, "仅批准灰度，禁止全量") || !strings.Contains(cPost.Context, "- 发布：禁止在周五执行") {
		t.Fatalf("post-question approval constraints must be preserved, got %q", cPost.Context)
	}
	if strings.Contains(cPost.Context, "是否发布？") || strings.Contains(cPost.Context, "- 发布 (recommended)") || strings.Contains(cPost.Context, "* 暂缓") {
		t.Fatalf("duplicate prompt/option lines should be stripped from context, got %q", cPost.Context)
	}
	if !strings.Contains(cPost.Context, "A. 发布：先发灰度") {
		t.Fatalf("expected structured option detail in context, got %q", cPost.Context)
	}

	// Non-duplicate bullet lines inside option block (different detail or non-matching text) must be preserved.
	nonDupBulletItem := orcaBotItemRecord{
		UID:    "item-nondup-bullet",
		Number: 852,
		Title:  "额外约束审批",
		Status: "needs_you",
		Question: &orcaBotItemQuestionRec{
			EventID: "e28",
			Text:    "是否发布？\n- 发布：仅限灰度集群\n- 发布前先备份",
			Decisions: []orcaBotItemDecisionRec{{
				Question: "是否发布？",
				Replies: []orcaBotItemReplyRec{
					{Label: "发布", Detail: "常规发布"},
					{Label: "取消"},
				},
			}},
		},
	}
	cNonDup := buildNeedsYouChoicePayload(bot, nonDupBulletItem)
	if cNonDup == nil || !strings.Contains(cNonDup.Context, "- 发布：仅限灰度集群") || !strings.Contains(cNonDup.Context, "- 发布前先备份") {
		t.Fatalf("non-duplicate bullet constraints must not be stripped, got %+v", cNonDup)
	}

	// Question at line 0 followed immediately by constraint (no pre-question text).
	afterOnlyItem := orcaBotItemRecord{
		UID:    "item-after-only",
		Number: 853,
		Title:  "后置约束",
		Status: "needs_you",
		Question: &orcaBotItemQuestionRec{
			EventID: "e29",
			Text:    "是否发布？\n仅批准灰度，禁止全量",
			Gist:    "不应该覆盖后置正文",
			Decisions: []orcaBotItemDecisionRec{{
				Question: "是否发布？",
				Replies:  []orcaBotItemReplyRec{{Label: "发布"}, {Label: "取消"}},
			}},
		},
	}
	cAfterOnly := buildNeedsYouChoicePayload(bot, afterOnlyItem)
	if cAfterOnly == nil || cAfterOnly.Context != "仅批准灰度，禁止全量" {
		t.Fatalf("expected post-question constraint preserved over gist, got %+v", cAfterOnly)
	}
}

func TestCrossPlatformCoverageOrcaNeedsYouChoiceMixedBatchIsolation(t *testing.T) {
	nowMs := int64(1_700_001_000_000)
	f := scriptedOrca(t,
		orcaOK("bot list", `{"bots":[{"id":"bot-1","name":"小6"}]}`),
		orcaOK("bot item list --bot bot-1 --status needs-you --limit 50", `{"items":[
			{
				"uid":"u-bad-decisions-obj",
				"number":101,
				"title":"异常 decisions 对象",
				"status":"needs_you",
				"updatedAt":1700000900000,
				"chat":{"id":"chat-101","kind":"chat"},
				"question":{
					"eventId":"e1",
					"text":"请确认异常 decisions 事项",
					"decisions":{"question":"旧形状对象"},
					"partiallyAnswered":{"nested":true}
				}
			},
			{
				"uid":"u-bad-detail-obj",
				"number":102,
				"title":"异常 detail 对象",
				"status":"needs_you",
				"updatedAt":1700000901000,
				"chat":{"id":"chat-102","kind":"chat"},
				"question":{
					"eventId":"e2",
					"text":"请确认异常 detail 事项",
					"decisions":[{"question":"是否继续？","replies":[{"label":"是","detail":{"nested":"obj"}},{"label":"否"}]}]
				}
			},
			{
				"uid":"u-bad-gist-valid-choice",
				"number":103,
				"title":"异常 gist 但卡片正常",
				"description":"来自 desc 的兜底上下文",
				"status":"needs_you",
				"updatedAt":1700000902000,
				"chat":{"id":"chat-103","kind":"chat"},
				"question":{
					"eventId":"e3",
					"text":"是否上线？",
					"gist":{"unexpected":"obj"},
					"partiallyAnswered":"legacy-string",
					"decisions":[{"question":"是否上线？","replies":[{"label":"上线"},{"label":"暂缓"}]}]
				}
			},
			{
				"uid":"u-good-choice",
				"number":104,
				"title":"正常单选事项",
				"status":"needs_you",
				"updatedAt":1700000903000,
				"chat":{"id":"chat-104","kind":"chat"},
				"question":{
					"eventId":"e4",
					"text":"是否通过？",
					"gist":"来自 JSON raw gist",
					"decisions":[{"question":"是否通过？","replies":[{"label":"通过","recommended":true},{"label":"打回"}]}]
				}
			},
			{
				"uid":"u-plain-no-decisions",
				"number":105,
				"title":"无 decisions 纯文本",
				"status":"needs_you",
				"updatedAt":1700000904000,
				"chat":{"id":"chat-105","kind":"chat"},
				"question":{
					"eventId":"e5",
					"text":"请补充说明"
				}
			}
		]}`),
		orcaOK("bot item list --bot bot-1 --status done --limit 20", `{"items":[]}`),
		orcaOK("automations list", `{"automations":[]}`),
		orcaOK("worktree ps", `{"worktrees":[]}`),
	)

	w := &runnerWorker{binding: runnerBinding{BindingID: "b-mix", Channel: "orca", Profile: "p1"}}
	ledger := newOrcaNotifyLedgerState()
	ledger.BaselineDone = true
	ledger.DoneItemsBaselineDone = true
	ledger.ChatTurnsBaselineDone = true

	events, _, complete := w.collectProactiveEvents(context.Background(), f, ledger, nowMs)
	if !complete {
		t.Fatalf("mixed batch with malformed optional choice fields must still complete")
	}
	if len(events) != 5 {
		t.Fatalf("expected all 5 items emitted without blocking batch, got %d: %+v", len(events), events)
	}

	byID := make(map[string]runnerNotifyRequest, len(events))
	for _, ev := range events {
		byID[ev.EventID] = ev
	}
	parseMeta := func(ev runnerNotifyRequest) (choice *orcaNotifyChoicePayload) {
		var m struct {
			Choice *orcaNotifyChoicePayload `json:"choice"`
		}
		if err := json.Unmarshal([]byte(ev.MetaJSON), &m); err != nil {
			t.Fatalf("unmarshal metaJson for %s: %v", ev.EventID, err)
		}
		return m.Choice
	}

	// Malformed decisions object -> falls back to Markdown, original summary intact.
	ev1 := byID["item:u-bad-decisions-obj:e1"]
	if ev1.Summary != "请确认异常 decisions 事项" || parseMeta(ev1) != nil {
		t.Fatalf("expected Markdown fallback for bad decisions object, got %+v", ev1)
	}
	// Malformed reply.detail object -> falls back to Markdown, original summary intact.
	ev2 := byID["item:u-bad-detail-obj:e2"]
	if ev2.Summary != "请确认异常 detail 事项" || parseMeta(ev2) != nil {
		t.Fatalf("expected Markdown fallback for bad reply detail object, got %+v", ev2)
	}
	// Malformed gist + string partiallyAnswered -> ignored safely, valid choice card still built with desc fallback.
	ev3 := byID["item:u-bad-gist-valid-choice:e3"]
	c3 := parseMeta(ev3)
	if c3 == nil || c3.Title != "是否上线？" || c3.Context != "来自 desc 的兜底上下文" {
		t.Fatalf("expected valid choice card with desc fallback, got %+v", c3)
	}
	// Normal choice item in same batch -> emits full choice card with JSON raw gist.
	ev4 := byID["item:u-good-choice:e4"]
	c4 := parseMeta(ev4)
	if c4 == nil || c4.Title != "是否通过？" || c4.Context != "来自 JSON raw gist" || c4.Recommended == nil || *c4.Recommended != 0 {
		t.Fatalf("expected full choice card for normal item, got %+v", c4)
	}
	// Plain item without decisions -> emits Markdown.
	ev5 := byID["item:u-plain-no-decisions:e5"]
	if ev5.Summary != "请补充说明" || parseMeta(ev5) != nil {
		t.Fatalf("expected Markdown for plain item without decisions, got %+v", ev5)
	}
}
