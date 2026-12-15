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
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	orcaNotifyLedgerVersion        = 1
	orcaNotifySummaryMaxRunes      = 1000
	orcaNotifyErrorSummaryMaxRunes = 320
	orcaNotifyTitleMaxRunes        = 140
	orcaNotifyMaxPages             = 10
	orcaNotifyDoneItemsLimit       = 20
	orcaNotifyRunsLimit            = 20
	orcaNotifyMaxOutbox            = 64
	orcaNotifyMaxSeenEvents        = 2048
	orcaNotifyMaxAttempts          = 12
)

var (
	errProactiveBotChatFenced = errors.New("orca bot chat is fenced")

	orcaNotifyPollInterval       = 30 * time.Second
	orcaNotifyAutomationCacheTTL = 60 * time.Second
	orcaNotifyWaitingThreshold   = 45 * time.Second
	orcaNotifyCallTimeout        = 10 * time.Second
	orcaNotifyRetryBase          = 15 * time.Second
	orcaNotifyRetryMax           = 5 * time.Minute
)

type orcaNotifyAutomationCache struct {
	botSig    string
	fetchedMs int64
	items     []orcaAutomationRecord
}

type orcaBotItemRecord struct {
	UID       string `json:"uid"`
	Number    int    `json:"number"`
	Title     string `json:"title"`
	Desc      string `json:"description"`
	DoneMeans string `json:"doneMeans"`
	CloseNote string `json:"closeNote"`
	Status    string `json:"status"`
	Version   int    `json:"version"`
	LastEvID  string `json:"lastEventId"`
	SnoozeMs  *int64 `json:"snoozedUntil"`
	Updated   int64  `json:"updatedAt"`
	ClosedAt  int64  `json:"closedAt"`
	Chat      *struct {
		ID    string `json:"id"`
		Kind  string `json:"kind"`
		Title string `json:"title"`
		Gone  bool   `json:"gone"`
	} `json:"chat"`
	Question *struct {
		EventID string `json:"eventId"`
		Text    string `json:"text"`
	} `json:"question"`
	Wait *struct {
		Text string `json:"text"`
		At   int64  `json:"at"`
	} `json:"wait"`
}

type orcaBotItemEventRecord struct {
	Kind  string `json:"kind"`
	Actor *struct {
		Kind string `json:"kind"`
	} `json:"actor"`
	Data struct {
		To   string `json:"to"`
		Text string `json:"text"`
	} `json:"data"`
}

type orcaAutomationRecord struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Enabled bool   `json:"enabled"`
	Bot     *struct {
		BotID string `json:"botId"`
		Chat  *struct {
			SessionID string `json:"sessionId"`
			Title     string `json:"title"`
		} `json:"chat"`
	} `json:"bot"`
}

type orcaAutomationRunRecord struct {
	ID             string          `json:"id"`
	AutomationID   string          `json:"automationId"`
	Title          string          `json:"title"`
	Trigger        string          `json:"trigger"`
	Status         string          `json:"status"`
	ScheduledFor   int64           `json:"scheduledFor"`
	ChatSessionID  string          `json:"chatSessionId"`
	OutputSnapshot json.RawMessage `json:"outputSnapshot"`
	Error          json.RawMessage `json:"error"`
	Waiting        *struct {
		On    string `json:"on"`
		Since int64  `json:"since"`
		What  string `json:"what"`
	} `json:"waiting"`
}

func extractOrcaRunTextField(raw json.RawMessage) string {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return ""
	}
	var plain string
	if json.Unmarshal(raw, &plain) == nil {
		return plain
	}
	var obj struct {
		Content string `json:"content"`
		Message string `json:"message"`
		Text    string `json:"text"`
		Summary string `json:"summary"`
	}
	if json.Unmarshal(raw, &obj) == nil {
		for _, candidate := range []string{obj.Content, obj.Message, obj.Text, obj.Summary} {
			if strings.TrimSpace(candidate) != "" {
				return candidate
			}
		}
	}
	return ""
}

type orcaNotifyPendingItem struct {
	Request       runnerNotifyRequest `json:"request"`
	Attempts      int                 `json:"attempts"`
	NextAttemptMs int64               `json:"nextAttemptMs"`
}

type orcaNotifyLedgerState struct {
	Version               int                               `json:"version"`
	BaselineDone          bool                              `json:"baselineDone"`
	DoneItemsBaselineDone bool                              `json:"doneItemsBaselineDone,omitempty"`
	SeenEvents            map[string]int64                  `json:"seenEvents,omitempty"`
	Pending               map[string]*orcaNotifyPendingItem `json:"pending,omitempty"`
}

func newOrcaNotifyLedgerState() *orcaNotifyLedgerState {
	return &orcaNotifyLedgerState{
		Version:    orcaNotifyLedgerVersion,
		SeenEvents: make(map[string]int64),
		Pending:    make(map[string]*orcaNotifyPendingItem),
	}
}

func (w *runnerWorker) proactiveNotifyLedgerPath() string {
	return filepath.Join(runnerConfigDir(), "runners", runnerScopeHash(w.binding.Profile+"\x00"+w.binding.BindingID), "orca-notify-state.json")
}

func loadOrcaNotifyLedger(path string) *orcaNotifyLedgerState {
	state := newOrcaNotifyLedgerState()
	raw, err := os.ReadFile(path)
	if err != nil {
		return state
	}
	var loaded orcaNotifyLedgerState
	if err := json.Unmarshal(raw, &loaded); err != nil || loaded.Version != orcaNotifyLedgerVersion {
		return state
	}
	if loaded.SeenEvents == nil {
		loaded.SeenEvents = make(map[string]int64)
	}
	if loaded.Pending == nil {
		loaded.Pending = make(map[string]*orcaNotifyPendingItem)
	}
	return &loaded
}

func pruneOrcaNotifyLedger(state *orcaNotifyLedgerState) {
	if len(state.SeenEvents) > orcaNotifyMaxSeenEvents {
		type seenEntry struct {
			id string
			ts int64
		}
		entries := make([]seenEntry, 0, len(state.SeenEvents))
		for id, ts := range state.SeenEvents {
			entries = append(entries, seenEntry{id: id, ts: ts})
		}
		sort.Slice(entries, func(i, j int) bool {
			if entries[i].ts != entries[j].ts {
				return entries[i].ts > entries[j].ts
			}
			return entries[i].id < entries[j].id
		})
		trimmed := make(map[string]int64, orcaNotifyMaxSeenEvents)
		for _, e := range entries[:orcaNotifyMaxSeenEvents] {
			trimmed[e.id] = e.ts
		}
		state.SeenEvents = trimmed
	}
	if len(state.Pending) > orcaNotifyMaxOutbox {
		ids := make([]string, 0, len(state.Pending))
		for id := range state.Pending {
			ids = append(ids, id)
		}
		sort.Slice(ids, func(i, j int) bool {
			ai, aj := state.Pending[ids[i]], state.Pending[ids[j]]
			if ai.Request.OccurredAtMs != aj.Request.OccurredAtMs {
				return ai.Request.OccurredAtMs > aj.Request.OccurredAtMs
			}
			return ids[i] < ids[j]
		})
		trimmed := make(map[string]*orcaNotifyPendingItem, orcaNotifyMaxOutbox)
		for _, id := range ids[:orcaNotifyMaxOutbox] {
			trimmed[id] = state.Pending[id]
		}
		state.Pending = trimmed
	}
}

func saveOrcaNotifyLedger(path string, state *orcaNotifyLedgerState) error {
	pruneOrcaNotifyLedger(state)
	return writeEmployeeJSON(path, state)
}

// registerProactiveBotChatSession durably records a verified local Orca Bot
// chat into w.issued before Runtime publishes a resumable quote anchor (P0-1).
// It never clears an existing "fenced" marker and fails closed if disk
// persistence fails so restarts cannot lose quote-to-resume continuity.
func (w *runnerWorker) registerProactiveBotChatSession(botID, chatID string) (string, error) {
	fullID := encodeOrcaBotSessionID(botID, chatID)
	if fullID == "" {
		return "", errors.New("invalid orca bot chat session id")
	}
	s := runnerSessions(w.fwd, "")
	if s.mu == nil {
		return "", errRunnerResumeStrictFailed
	}
	unlock := w.lockSessionUpdate(s)
	defer unlock()
	w.ensureIssuedLoadedLocked(s)
	if w.issued[fullID] == "fenced" {
		return "", errProactiveBotChatFenced
	}
	if w.issued[fullID] != "" {
		return fullID, nil
	}
	w.issued[fullID] = "1"
	addedPlain := false
	normalizedChat := normalizeOrcaBotChatID(chatID)
	if f, ok := w.fwd.(*orcaForwarder); ok && f.bot != "" && strings.TrimSpace(botID) == f.bot && w.issued[normalizedChat] == "" {
		w.issued[normalizedChat] = "1"
		addedPlain = true
	}
	if err := saveConvSessionMapStrict(s.issuedPath(), w.issued); err != nil {
		delete(w.issued, fullID)
		if addedPlain {
			delete(w.issued, normalizedChat)
		}
		return "", err
	}
	return fullID, nil
}

func (f *orcaForwarder) listBotNeedsYouItems(ctx context.Context, botID string) ([]orcaBotItemRecord, bool) {
	var all []orcaBotItemRecord
	seenCursors := make(map[string]bool)
	cursor := ""
	for page := 0; page < orcaNotifyMaxPages; page++ {
		args := []string{"bot", "item", "list", "--bot", botID, "--status", "needs-you", "--limit", "50"}
		if cursor != "" {
			args = append(args, "--cursor", cursor)
		}
		callCtx, cancel := context.WithTimeout(ctx, orcaNotifyCallTimeout)
		res := f.call(callCtx, args)
		cancel()
		if !res.parsed || !res.env.OK {
			return nil, false
		}
		var out struct {
			Items      []orcaBotItemRecord `json:"items"`
			NextCursor string              `json:"nextCursor"`
		}
		if err := json.Unmarshal(res.env.Result, &out); err != nil {
			return nil, false
		}
		all = append(all, out.Items...)
		next := strings.TrimSpace(out.NextCursor)
		if next == "" || seenCursors[next] {
			return all, true
		}
		seenCursors[next] = true
		cursor = next
	}
	return all, true
}

func (f *orcaForwarder) listBotDoneItems(ctx context.Context, botID string) ([]orcaBotItemRecord, bool) {
	callCtx, cancel := context.WithTimeout(ctx, orcaNotifyCallTimeout)
	res := f.call(callCtx, []string{"bot", "item", "list", "--bot", botID, "--status", "done", "--limit", strconv.Itoa(orcaNotifyDoneItemsLimit)})
	cancel()
	if !res.parsed || !res.env.OK {
		return nil, false
	}
	var out struct {
		Items []orcaBotItemRecord `json:"items"`
	}
	if err := json.Unmarshal(res.env.Result, &out); err != nil {
		return nil, false
	}
	return out.Items, true
}

// inspectDoneItemDetail fetches a newly completed item's event log once to
// (1) skip items the owner closed manually in Orca, and (2) extract the bot's
// final closing comment when closeNote is empty.
func (f *orcaForwarder) inspectDoneItemDetail(ctx context.Context, itemUID string) (closedByOwner bool, closeComment string) {
	callCtx, cancel := context.WithTimeout(ctx, orcaNotifyCallTimeout)
	res := f.call(callCtx, []string{"bot", "item", "show", itemUID})
	cancel()
	if !res.parsed || !res.env.OK {
		return false, ""
	}
	var out struct {
		Events []orcaBotItemEventRecord `json:"events"`
	}
	if err := json.Unmarshal(res.env.Result, &out); err != nil {
		return false, ""
	}
	checkedDoneActor := false
	for i := len(out.Events) - 1; i >= 0; i-- {
		ev := out.Events[i]
		kind := strings.ToLower(strings.TrimSpace(ev.Kind))
		actorKind := ""
		if ev.Actor != nil {
			actorKind = strings.ToLower(strings.TrimSpace(ev.Actor.Kind))
		}
		if !checkedDoneActor && kind == "status" && strings.ToLower(strings.TrimSpace(ev.Data.To)) == "done" {
			checkedDoneActor = true
			if actorKind == "owner" {
				return true, ""
			}
			continue
		}
		if closeComment == "" && kind == "commented" && actorKind == "bot" {
			if text := sanitizeOrcaNotifyMultiline(ev.Data.Text, orcaNotifySummaryMaxRunes); text != "" {
				closeComment = text
				if checkedDoneActor {
					break
				}
			}
		}
	}
	return false, closeComment
}

func (f *orcaForwarder) listLocalBotAutomations(ctx context.Context, localBots map[string]runnerOrcaBotInfo) ([]orcaAutomationRecord, bool) {
	callCtx, cancel := context.WithTimeout(ctx, orcaNotifyCallTimeout)
	res := f.call(callCtx, []string{"automations", "list"})
	cancel()
	if !res.parsed || !res.env.OK {
		return nil, false
	}
	var out struct {
		Automations []orcaAutomationRecord `json:"automations"`
	}
	if err := json.Unmarshal(res.env.Result, &out); err != nil {
		return nil, false
	}
	matched := make([]orcaAutomationRecord, 0, len(out.Automations))
	for _, auto := range out.Automations {
		if !auto.Enabled || auto.Bot == nil {
			continue
		}
		botID := strings.TrimSpace(auto.Bot.BotID)
		if _, owned := localBots[botID]; !owned {
			continue
		}
		if strings.TrimSpace(auto.ID) == "" {
			continue
		}
		matched = append(matched, auto)
	}
	return matched, true
}

func (f *orcaForwarder) listAutomationRuns(ctx context.Context, automationID string) ([]orcaAutomationRunRecord, bool) {
	callCtx, cancel := context.WithTimeout(ctx, orcaNotifyCallTimeout)
	res := f.call(callCtx, []string{"automations", "runs", "--id", automationID, "--limit", strconv.Itoa(orcaNotifyRunsLimit)})
	cancel()
	if !res.parsed || !res.env.OK {
		return nil, false
	}
	var out struct {
		Runs []orcaAutomationRunRecord `json:"runs"`
	}
	if err := json.Unmarshal(res.env.Result, &out); err != nil {
		return nil, false
	}
	return out.Runs, true
}

func buildNeedsYouNotifyRequest(bindingID string, bot runnerOrcaBotInfo, item orcaBotItemRecord, nowMs int64) (runnerNotifyRequest, bool) {
	uid := strings.TrimSpace(item.UID)
	status := strings.ToLower(strings.TrimSpace(item.Status))
	if uid == "" || (status != "needs_you" && status != "needs-you") {
		return runnerNotifyRequest{}, false
	}
	if item.SnoozeMs != nil && *item.SnoozeMs > nowMs {
		return runnerNotifyRequest{}, false
	}
	marker := ""
	if item.Question != nil {
		marker = strings.TrimSpace(item.Question.EventID)
	}
	if marker == "" {
		marker = strings.TrimSpace(item.LastEvID)
	}
	if marker == "" {
		marker = fmt.Sprintf("v%d", item.Version)
	}
	eventID := fmt.Sprintf("item:%s:%s", uid, marker)

	title := sanitizeOrcaBotText(item.Title, orcaNotifyTitleMaxRunes)
	if item.Number > 0 && title != "" {
		title = sanitizeOrcaBotText(fmt.Sprintf("#%d %s", item.Number, title), orcaNotifyTitleMaxRunes)
	}

	summary := ""
	if item.Question != nil {
		summary = sanitizeOrcaNotifyMultiline(item.Question.Text, orcaNotifySummaryMaxRunes)
	}
	if summary == "" && item.Wait != nil {
		summary = sanitizeOrcaNotifyMultiline(item.Wait.Text, orcaNotifySummaryMaxRunes)
	}
	if summary == "" {
		summary = sanitizeOrcaNotifyMultiline(item.Desc, orcaNotifySummaryMaxRunes)
	}
	if summary == "" {
		summary = title
	}
	if summary == "" {
		summary = "有事项需要你确认"
	}

	chatID := ""
	if item.Chat != nil && !item.Chat.Gone {
		chatID = normalizeOrcaBotChatID(item.Chat.ID)
	}
	occurredAt := item.Updated
	if occurredAt <= 0 {
		occurredAt = nowMs
	}
	metaRaw, _ := json.Marshal(struct {
		Source     string `json:"source"`
		ItemUID    string `json:"itemUid"`
		ItemNumber int    `json:"itemNumber,omitempty"`
	}{
		Source:     "orca_bot_item",
		ItemUID:    uid,
		ItemNumber: item.Number,
	})
	return runnerNotifyRequest{
		BindingID:    bindingID,
		EventID:      eventID,
		Kind:         runnerNotifyKindNeedsYou,
		BotID:        bot.ID,
		BotName:      bot.Name,
		ChatID:       chatID,
		Title:        title,
		Summary:      summary,
		OccurredAtMs: occurredAt,
		MetaJSON:     string(metaRaw),
	}, true
}

func doneItemNotifyEventID(item orcaBotItemRecord) string {
	uid := strings.TrimSpace(item.UID)
	if uid == "" || strings.ToLower(strings.TrimSpace(item.Status)) != "done" {
		return ""
	}
	marker := ""
	if item.ClosedAt > 0 {
		marker = strconv.FormatInt(item.ClosedAt, 10)
	} else if ev := strings.TrimSpace(item.LastEvID); ev != "" {
		marker = ev
	} else {
		marker = fmt.Sprintf("v%d", item.Version)
	}
	return fmt.Sprintf("item:%s:done:%s", uid, marker)
}

func isDoneItemNotifyRequest(req runnerNotifyRequest) bool {
	return req.Kind == runnerNotifyKindBotReport && strings.Contains(req.MetaJSON, `"source":"orca_bot_item_done"`)
}

func buildDoneItemNotifyRequest(bindingID string, bot runnerOrcaBotInfo, item orcaBotItemRecord, closeComment string, nowMs int64) (runnerNotifyRequest, bool) {
	eventID := doneItemNotifyEventID(item)
	if eventID == "" {
		return runnerNotifyRequest{}, false
	}
	title := sanitizeOrcaBotText(item.Title, orcaNotifyTitleMaxRunes)
	if item.Number > 0 && title != "" {
		title = sanitizeOrcaBotText(fmt.Sprintf("#%d %s", item.Number, title), orcaNotifyTitleMaxRunes)
	}
	summary := sanitizeOrcaNotifyMultiline(item.CloseNote, orcaNotifySummaryMaxRunes)
	if summary == "" {
		summary = sanitizeOrcaNotifyMultiline(closeComment, orcaNotifySummaryMaxRunes)
	}
	if summary == "" {
		summary = sanitizeOrcaNotifyMultiline(item.DoneMeans, orcaNotifySummaryMaxRunes)
	}
	if summary == "" {
		summary = sanitizeOrcaNotifyMultiline(item.Desc, orcaNotifySummaryMaxRunes)
	}
	if summary == "" {
		summary = title
	}
	if summary == "" {
		summary = "任务已完成，可在 Orca 中查看完整记录。"
	}
	chatID := ""
	if item.Chat != nil && !item.Chat.Gone {
		chatID = normalizeOrcaBotChatID(item.Chat.ID)
	}
	occurredAt := item.ClosedAt
	if occurredAt <= 0 {
		occurredAt = item.Updated
	}
	if occurredAt <= 0 {
		occurredAt = nowMs
	}
	metaRaw, _ := json.Marshal(struct {
		Source     string `json:"source"`
		ItemUID    string `json:"itemUid"`
		ItemNumber int    `json:"itemNumber,omitempty"`
	}{
		Source:     "orca_bot_item_done",
		ItemUID:    strings.TrimSpace(item.UID),
		ItemNumber: item.Number,
	})
	return runnerNotifyRequest{
		BindingID:    bindingID,
		EventID:      eventID,
		Kind:         runnerNotifyKindBotReport,
		BotID:        bot.ID,
		BotName:      bot.Name,
		ChatID:       chatID,
		Title:        title,
		Summary:      summary,
		OccurredAtMs: occurredAt,
		MetaJSON:     string(metaRaw),
	}, true
}

func buildAutomationRunNotifyRequest(
	bindingID string,
	bot runnerOrcaBotInfo,
	auto orcaAutomationRecord,
	run orcaAutomationRunRecord,
	nowMs int64,
) (runnerNotifyRequest, bool) {
	runID := strings.TrimSpace(run.ID)
	if runID == "" {
		return runnerNotifyRequest{}, false
	}
	trigger := strings.ToLower(strings.TrimSpace(run.Trigger))
	if trigger == "manual" {
		return runnerNotifyRequest{}, false
	}
	status := strings.ToLower(strings.TrimSpace(run.Status))
	if strings.HasPrefix(status, "skipped_") {
		return runnerNotifyRequest{}, false
	}

	title := sanitizeOrcaBotText(auto.Name, orcaNotifyTitleMaxRunes)
	if title == "" {
		title = sanitizeOrcaBotText(run.Title, orcaNotifyTitleMaxRunes)
	}

	var eventID, kind, summary, waitingOn string
	switch status {
	case "completed":
		kind = runnerNotifyKindAutomationCompleted
		eventID = fmt.Sprintf("auto:%s:%s:completed", auto.ID, runID)
		summary = sanitizeOrcaNotifyMultiline(extractOrcaRunTextField(run.OutputSnapshot), orcaNotifySummaryMaxRunes)
		if summary == "" {
			summary = "任务已完成，可在 Orca 中查看完整记录。"
		}
	case "dispatch_failed":
		kind = runnerNotifyKindAutomationFailed
		eventID = fmt.Sprintf("auto:%s:%s:failed", auto.ID, runID)
		summary = sanitizeOrcaNotifyMultiline(extractOrcaRunTextField(run.Error), orcaNotifyErrorSummaryMaxRunes)
		if summary == "" {
			summary = "任务派发失败，可在 Orca 中查看具体原因。"
		}
	case "dispatched":
		if run.Waiting == nil {
			return runnerNotifyRequest{}, false
		}
		on := strings.ToLower(strings.TrimSpace(run.Waiting.On))
		if on != "permission" && on != "question" {
			return runnerNotifyRequest{}, false
		}
		if run.Waiting.Since <= 0 || nowMs-run.Waiting.Since < orcaNotifyWaitingThreshold.Milliseconds() {
			return runnerNotifyRequest{}, false
		}
		kind = runnerNotifyKindAutomationWaiting
		waitingOn = on
		eventID = fmt.Sprintf("auto:%s:%s:waiting:%s:%d", auto.ID, runID, on, run.Waiting.Since)
		summary = sanitizeOrcaNotifyMultiline(run.Waiting.What, orcaNotifySummaryMaxRunes)
		if summary == "" {
			if on == "permission" {
				summary = "正在等待本机权限确认。"
			} else {
				summary = "正在等待你的回复。"
			}
		}
	default:
		return runnerNotifyRequest{}, false
	}

	chatID := normalizeOrcaBotChatID(run.ChatSessionID)
	if chatID == "" && auto.Bot != nil && auto.Bot.Chat != nil {
		chatID = normalizeOrcaBotChatID(auto.Bot.Chat.SessionID)
	}
	occurredAt := run.ScheduledFor
	if kind == runnerNotifyKindAutomationWaiting && run.Waiting != nil && run.Waiting.Since > 0 {
		occurredAt = run.Waiting.Since
	}
	if occurredAt <= 0 {
		occurredAt = nowMs
	}
	metaRaw, _ := json.Marshal(struct {
		Source       string `json:"source"`
		AutomationID string `json:"automationId"`
		RunID        string `json:"runId"`
		Trigger      string `json:"trigger,omitempty"`
		WaitingOn    string `json:"waitingOn,omitempty"`
	}{
		Source:       "orca_automation_run",
		AutomationID: auto.ID,
		RunID:        runID,
		Trigger:      trigger,
		WaitingOn:    waitingOn,
	})
	return runnerNotifyRequest{
		BindingID:    bindingID,
		EventID:      eventID,
		Kind:         kind,
		BotID:        bot.ID,
		BotName:      bot.Name,
		ChatID:       chatID,
		Title:        title,
		Summary:      summary,
		OccurredAtMs: occurredAt,
		MetaJSON:     string(metaRaw),
	}, true
}

func sanitizeOrcaNotifyMultiline(raw string, maxRunes int) string {
	cleaned := strings.ReplaceAll(raw, "\r\n", "\n")
	cleaned = strings.ReplaceAll(cleaned, "\r", "\n")
	lines := strings.Split(cleaned, "\n")
	out := make([]string, 0, len(lines))
	for _, line := range lines {
		trimmed := sanitizeOrcaBotText(line, 0)
		if trimmed != "" {
			out = append(out, trimmed)
		}
	}
	joined := strings.TrimSpace(strings.Join(out, "\n"))
	if maxRunes > 0 {
		joined = truncateRunes(joined, maxRunes)
	}
	return joined
}

func activeBotRosterSignature(bots []runnerOrcaBotInfo) string {
	ids := make([]string, len(bots))
	for i, b := range bots {
		ids[i] = b.ID
	}
	sort.Strings(ids)
	return strings.Join(ids, "\x00")
}

func (w *runnerWorker) resolveLocalBotAutomations(
	ctx context.Context,
	f *orcaForwarder,
	activeBots []runnerOrcaBotInfo,
	localBotMap map[string]runnerOrcaBotInfo,
	nowMs int64,
) ([]orcaAutomationRecord, bool) {
	sig := activeBotRosterSignature(activeBots)
	ttlMs := orcaNotifyAutomationCacheTTL.Milliseconds()
	if ttlMs > 0 && w.notifyAutoCache.fetchedMs > 0 && w.notifyAutoCache.botSig == sig &&
		nowMs >= w.notifyAutoCache.fetchedMs && nowMs-w.notifyAutoCache.fetchedMs < ttlMs {
		return w.notifyAutoCache.items, true
	}
	autos, ok := f.listLocalBotAutomations(ctx, localBotMap)
	if !ok {
		return nil, false
	}
	w.notifyAutoCache = orcaNotifyAutomationCache{
		botSig:    sig,
		fetchedMs: nowMs,
		items:     autos,
	}
	return autos, true
}

func (w *runnerWorker) collectProactiveEvents(ctx context.Context, f *orcaForwarder, ledger *orcaNotifyLedgerState, nowMs int64) ([]runnerNotifyRequest, bool) {
	status, allBots := f.listAllLocalBots(ctx)
	if status != "ready" {
		return nil, false
	}
	activeBots := make([]runnerOrcaBotInfo, 0, len(allBots))
	localBotMap := make(map[string]runnerOrcaBotInfo, len(allBots))
	for _, b := range allBots {
		if b.Paused {
			continue
		}
		activeBots = append(activeBots, b)
		localBotMap[b.ID] = b
	}
	if len(activeBots) == 0 {
		w.notifyAutoCache = orcaNotifyAutomationCache{}
		return nil, true
	}

	complete := true
	seen := make(map[string]bool)
	var events []runnerNotifyRequest

	for _, bot := range activeBots {
		if ctx.Err() != nil {
			return nil, false
		}
		items, ok := f.listBotNeedsYouItems(ctx, bot.ID)
		if !ok {
			complete = false
		} else {
			for _, item := range items {
				req, emit := buildNeedsYouNotifyRequest(w.binding.BindingID, bot, item, nowMs)
				if !emit || seen[req.EventID] {
					continue
				}
				seen[req.EventID] = true
				events = append(events, req)
			}
		}

		if ctx.Err() != nil {
			return nil, false
		}
		doneItems, doneOK := f.listBotDoneItems(ctx, bot.ID)
		if !doneOK {
			complete = false
			continue
		}
		for _, item := range doneItems {
			eventID := doneItemNotifyEventID(item)
			if eventID == "" || seen[eventID] {
				continue
			}
			closeComment := ""
			if ledger != nil && ledger.BaselineDone && ledger.DoneItemsBaselineDone &&
				ledger.SeenEvents[eventID] == 0 && ledger.Pending[eventID] == nil {
				closedByOwner, comment := f.inspectDoneItemDetail(ctx, strings.TrimSpace(item.UID))
				if closedByOwner {
					ledger.SeenEvents[eventID] = nowMs
					seen[eventID] = true
					continue
				}
				closeComment = comment
			}
			req, _ := buildDoneItemNotifyRequest(w.binding.BindingID, bot, item, closeComment, nowMs)
			seen[req.EventID] = true
			events = append(events, req)
		}
	}

	autos, ok := w.resolveLocalBotAutomations(ctx, f, activeBots, localBotMap, nowMs)
	if !ok {
		complete = false
	} else {
		for _, auto := range autos {
			if ctx.Err() != nil {
				return nil, false
			}
			runs, runsOK := f.listAutomationRuns(ctx, auto.ID)
			if !runsOK {
				w.notifyAutoCache.fetchedMs = 0
				complete = false
				continue
			}
			bot := localBotMap[strings.TrimSpace(auto.Bot.BotID)]
			for _, run := range runs {
				req, emit := buildAutomationRunNotifyRequest(w.binding.BindingID, bot, auto, run, nowMs)
				if !emit || seen[req.EventID] {
					continue
				}
				seen[req.EventID] = true
				events = append(events, req)
			}
		}
	}

	sort.Slice(events, func(i, j int) bool {
		return events[i].EventID < events[j].EventID
	})
	return events, complete
}

func isRunnerNotifyToolUnsupportedErr(err error) bool {
	if err == nil {
		return false
	}
	if isRunnerTerminalRPCError(err) {
		return false
	}
	lower := strings.ToLower(err.Error())
	return strings.Contains(lower, "tool not found") ||
		strings.Contains(lower, "unknown tool") ||
		strings.Contains(lower, "method not found") ||
		strings.Contains(lower, "no such tool") ||
		strings.Contains(lower, "unsupported tool") ||
		(strings.Contains(lower, runnerToolNotify) && strings.Contains(lower, "not found"))
}

func isRunnerProactiveNotifyDisabledErr(err error) bool {
	code := runnerErrorCode(err)
	if code == runnerErrProactiveNotifyDisabled {
		return true
	}
	return code == runnerErrServiceDisabled && strings.Contains(strings.ToLower(err.Error()), "proactive notify is disabled")
}

func isRunnerNotifyPermanentDropErr(err error) bool {
	switch runnerErrorCode(err) {
	case runnerErrInvalidArgument, runnerErrOrgForbidden, runnerErrNotifyOutcomeUnknown, runnerErrNotifyDeliveryFailed:
		return true
	}
	return strings.Contains(strings.ToLower(err.Error()), "outcome unknown")
}

func orcaNotifyRetryDelay(attempts int) time.Duration {
	delay := orcaNotifyRetryBase
	for i := 1; i < attempts && delay < orcaNotifyRetryMax; i++ {
		delay *= 2
	}
	if delay > orcaNotifyRetryMax {
		return orcaNotifyRetryMax
	}
	return delay
}

func (w *runnerWorker) runOrcaProactiveNotifyCycle(ctx context.Context, f *orcaForwarder, ledger *orcaNotifyLedgerState, ledgerPath string) {
	if !w.proactiveNotifyEnabled.Load() || !w.botsEnabled.Load() || !w.supportsOrcaProactiveNotify() {
		return
	}
	nowMs := runnerNow().UnixMilli()
	seenBefore := len(ledger.SeenEvents)
	events, complete := w.collectProactiveEvents(ctx, f, ledger, nowMs)
	if ctx.Err() != nil {
		return
	}
	dirty := len(ledger.SeenEvents) != seenBefore
	if !ledger.BaselineDone {
		if !complete {
			return
		}
		for _, ev := range events {
			ledger.SeenEvents[ev.EventID] = nowMs
		}
		ledger.BaselineDone = true
		ledger.DoneItemsBaselineDone = true
		_ = saveOrcaNotifyLedger(ledgerPath, ledger)
		return
	}
	if !ledger.DoneItemsBaselineDone && complete {
		for _, ev := range events {
			if isDoneItemNotifyRequest(ev) {
				ledger.SeenEvents[ev.EventID] = nowMs
			}
		}
		ledger.DoneItemsBaselineDone = true
		dirty = true
	}

	activeEvents := make(map[string]bool, len(events))
	for _, ev := range events {
		activeEvents[ev.EventID] = true
		if isDoneItemNotifyRequest(ev) && !ledger.DoneItemsBaselineDone {
			continue
		}
		if _, seen := ledger.SeenEvents[ev.EventID]; seen {
			continue
		}
		if _, pending := ledger.Pending[ev.EventID]; pending {
			continue
		}
		ledger.Pending[ev.EventID] = &orcaNotifyPendingItem{
			Request:       ev,
			NextAttemptMs: nowMs,
		}
		dirty = true
	}
	if complete {
		for id, item := range ledger.Pending {
			if item != nil && (item.Request.Kind == runnerNotifyKindNeedsYou || item.Request.Kind == runnerNotifyKindAutomationWaiting) && !activeEvents[id] {
				ledger.SeenEvents[id] = nowMs
				delete(ledger.Pending, id)
				dirty = true
			}
		}
	}
	if dirty {
		_ = saveOrcaNotifyLedger(ledgerPath, ledger)
		dirty = false
	}

	pendingIDs := make([]string, 0, len(ledger.Pending))
	for id, item := range ledger.Pending {
		if item != nil {
			pendingIDs = append(pendingIDs, id)
		}
	}
	sort.Slice(pendingIDs, func(i, j int) bool {
		ai, aj := ledger.Pending[pendingIDs[i]], ledger.Pending[pendingIDs[j]]
		if ai.Request.OccurredAtMs != aj.Request.OccurredAtMs {
			return ai.Request.OccurredAtMs < aj.Request.OccurredAtMs
		}
		return pendingIDs[i] < pendingIDs[j]
	})

	for _, id := range pendingIDs {
		if ctx.Err() != nil || !w.proactiveNotifyEnabled.Load() || !w.botsEnabled.Load() || !w.supportsOrcaProactiveNotify() {
			break
		}
		item := ledger.Pending[id]
		if item.NextAttemptMs > nowMs {
			continue
		}
		if item.Request.ChatID != "" {
			if _, err := w.registerProactiveBotChatSession(item.Request.BotID, item.Request.ChatID); err != nil {
				if errors.Is(err, errProactiveBotChatFenced) {
					item.Request.ChatID = ""
					dirty = true
				} else {
					w.scheduleNotifyRetry(ledger, id, item, nowMs, "SESSION_PERSIST_FAILED", err)
					dirty = true
					continue
				}
			}
		}

		callCtx, cancel := context.WithTimeout(ctx, orcaNotifyCallTimeout)
		_, err := w.client.NotifyOwner(callCtx, item.Request)
		cancel()
		if err == nil {
			ledger.SeenEvents[id] = nowMs
			delete(ledger.Pending, id)
			dirty = true
			continue
		}
		if ctx.Err() != nil {
			break
		}
		if isRunnerNotifyToolUnsupportedErr(err) {
			w.logError("notify", "", "NOTIFY_UNSUPPORTED", err)
			w.disableUnsupportedProactiveNotify()
			break
		}
		if isRunnerProactiveNotifyDisabledErr(err) {
			w.setServerProactiveNotifyEnabled(false)
			break
		}
		if isRunnerNotifyPermanentDropErr(err) {
			w.logError("notify", "", "NOTIFY_DROPPED", err)
			ledger.SeenEvents[id] = nowMs
			delete(ledger.Pending, id)
			dirty = true
			continue
		}
		w.scheduleNotifyRetry(ledger, id, item, nowMs, "NOTIFY_RPC_FAILED", err)
		dirty = true
	}

	if dirty {
		_ = saveOrcaNotifyLedger(ledgerPath, ledger)
	}
}

func (w *runnerWorker) scheduleNotifyRetry(ledger *orcaNotifyLedgerState, id string, item *orcaNotifyPendingItem, nowMs int64, code string, err error) {
	item.Attempts++
	w.logError("notify", "", code, err)
	if item.Attempts >= orcaNotifyMaxAttempts {
		ledger.SeenEvents[id] = nowMs
		delete(ledger.Pending, id)
		return
	}
	item.NextAttemptMs = nowMs + orcaNotifyRetryDelay(item.Attempts).Milliseconds()
}

func (w *runnerWorker) startOrcaProactiveNotifyLoop(ctx context.Context, f *orcaForwarder) {
	w.wg.Add(1)
	go func() {
		defer w.wg.Done()
		ledgerPath := w.proactiveNotifyLedgerPath()
		ledger := loadOrcaNotifyLedger(ledgerPath)
		period := orcaNotifyPollInterval
		if period <= 0 {
			period = 30 * time.Second
		}
		ticker := time.NewTicker(period)
		defer ticker.Stop()

		if w.proactiveNotifyEnabled.Load() {
			w.runOrcaProactiveNotifyCycle(ctx, f, ledger, ledgerPath)
		}
		for {
			select {
			case <-ctx.Done():
				return
			case <-w.proactiveNotifyTrigger:
				w.runOrcaProactiveNotifyCycle(ctx, f, ledger, ledgerPath)
			case <-ticker.C:
				w.runOrcaProactiveNotifyCycle(ctx, f, ledger, ledgerPath)
			}
		}
	}()
}
