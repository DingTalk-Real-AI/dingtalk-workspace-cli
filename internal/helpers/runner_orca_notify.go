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
	"unicode"
	"unicode/utf8"
)

const (
	orcaNotifyLedgerVersion        = 1
	orcaNotifySummaryMaxRunes      = 1000
	orcaNotifyErrorSummaryMaxRunes = 320
	orcaNotifyTitleMaxRunes        = 140
	orcaNotifyChatTitleMaxRunes    = 60
	orcaNotifyChatReadLimit        = 100
	orcaNotifyMaxPages             = 10
	orcaNotifyDoneItemsLimit       = 20
	orcaNotifyRunsLimit            = 20
	orcaNotifyMaxOutbox            = 64
	orcaNotifyMaxSeenEvents        = 2048
	orcaNotifyMaxOwnerClosed       = 256
	orcaNotifyMaxAttempts          = 12
)

var (
	errProactiveBotChatFenced = errors.New("orca bot chat is fenced")

	orcaNotifyPollInterval       = 15 * time.Second
	orcaNotifyAutomationCacheTTL = 60 * time.Second
	orcaNotifyWaitingThreshold   = 45 * time.Second
	orcaNotifyCallTimeout        = 10 * time.Second
	orcaNotifyRPCTimeout         = 20 * time.Second
	orcaNotifyRetryBase          = 15 * time.Second
	orcaNotifyRetryMax           = 5 * time.Minute
	orcaNotifyMaxEventAge        = 7 * 24 * time.Hour
)

type orcaNotifyAutomationCache struct {
	botSig    string
	fetchedMs int64
	items     []orcaAutomationRecord
}

type orcaBotItemReplyRec struct {
	Label       string `json:"label"`
	Detail      string `json:"detail"`
	Recommended bool   `json:"recommended"`
}

type orcaBotItemDecisionRec struct {
	Question string                `json:"question"`
	Replies  []orcaBotItemReplyRec `json:"replies"`
	Multi    bool                  `json:"multi"`
}

type orcaNotifyChoicePayload struct {
	Tags        []string `json:"tags,omitempty"`
	Title       string   `json:"title"`
	Text        string   `json:"text,omitempty"`
	Context     string   `json:"context,omitempty"`
	Options     []string `json:"options"`
	Recommended *int     `json:"recommended,omitempty"`
}

type orcaBotItemQuestionRec struct {
	EventID      string                   `json:"eventId"`
	Text         string                   `json:"text"`
	Gist         string                   `json:"-"`
	RawGist      json.RawMessage          `json:"gist,omitempty"`
	Decisions    []orcaBotItemDecisionRec `json:"-"`
	RawDecisions json.RawMessage          `json:"decisions,omitempty"`
}

func (q *orcaBotItemQuestionRec) resolvedGist() string {
	if q.Gist != "" {
		return q.Gist
	}
	if len(q.RawGist) == 0 {
		return ""
	}
	var gist string
	if err := json.Unmarshal(q.RawGist, &gist); err != nil {
		return ""
	}
	return gist
}

func (q *orcaBotItemQuestionRec) resolvedDecisions() ([]orcaBotItemDecisionRec, bool) {
	if q == nil {
		return nil, false
	}
	if len(q.Decisions) > 0 {
		return q.Decisions, true
	}
	if len(q.RawDecisions) == 0 {
		return nil, false
	}
	var decisions []orcaBotItemDecisionRec
	if err := json.Unmarshal(q.RawDecisions, &decisions); err != nil {
		return nil, false
	}
	return decisions, true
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
	Question *orcaBotItemQuestionRec `json:"question"`
	Wait     *struct {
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

type orcaWorktreePSRecord struct {
	Path    string                  `json:"path"`
	Bot     string                  `json:"bot"`
	BotHome bool                    `json:"botHome"`
	Agents  []orcaWorktreeAgentInfo `json:"agents"`
}

type orcaWorktreeAgentInfo struct {
	OrcaSessionID        string `json:"orcaSessionId"`
	State                string `json:"state"`
	Prompt               string `json:"prompt"`
	TaskTitle            string `json:"taskTitle"`
	LastAssistantMessage string `json:"lastAssistantMessage"`
	Interrupted          bool   `json:"interrupted"`
	StateStartedAt       int64  `json:"stateStartedAt"`
	UpdatedAt            int64  `json:"updatedAt"`
	MainAgent            *struct {
		State          string `json:"state"`
		Outcome        string `json:"outcome"`
		StateStartedAt int64  `json:"stateStartedAt"`
	} `json:"mainAgent"`
	Activity *struct {
		Title string `json:"title"`
	} `json:"activity"`
}

type orcaBotChatReadResult struct {
	State             string
	Limited           bool
	HasPending        bool
	TrailingError     bool
	UserMsgCount      int
	LastUserText      string
	LastAssistantText string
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
	ChatTurnsBaselineDone bool                              `json:"chatTurnsBaselineDone,omitempty"`
	SeenEvents            map[string]int64                  `json:"seenEvents,omitempty"`
	OwnerClosed           map[string]int64                  `json:"ownerClosed,omitempty"`
	PausedBots            map[string]bool                   `json:"pausedBots,omitempty"`
	Pending               map[string]*orcaNotifyPendingItem `json:"pending,omitempty"`
}

func newOrcaNotifyLedgerState() *orcaNotifyLedgerState {
	return &orcaNotifyLedgerState{
		Version:     orcaNotifyLedgerVersion,
		SeenEvents:  make(map[string]int64),
		OwnerClosed: make(map[string]int64),
		PausedBots:  make(map[string]bool),
		Pending:     make(map[string]*orcaNotifyPendingItem),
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
	if loaded.OwnerClosed == nil {
		loaded.OwnerClosed = make(map[string]int64)
	}
	if loaded.PausedBots == nil {
		loaded.PausedBots = make(map[string]bool)
	}
	if loaded.Pending == nil {
		loaded.Pending = make(map[string]*orcaNotifyPendingItem)
	}
	return &loaded
}

func pruneTimestampMap(m map[string]int64, limit int) map[string]int64 {
	if len(m) <= limit {
		return m
	}
	type tsEntry struct {
		id string
		ts int64
	}
	entries := make([]tsEntry, 0, len(m))
	for id, ts := range m {
		entries = append(entries, tsEntry{id: id, ts: ts})
	}
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].ts != entries[j].ts {
			return entries[i].ts > entries[j].ts
		}
		return entries[i].id < entries[j].id
	})
	trimmed := make(map[string]int64, limit)
	for _, e := range entries[:limit] {
		trimmed[e.id] = e.ts
	}
	return trimmed
}

func pruneOrcaNotifyLedger(state *orcaNotifyLedgerState) {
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
		if state.SeenEvents == nil {
			state.SeenEvents = make(map[string]int64)
		}
		nowMs := runnerNow().UnixMilli()
		for _, id := range ids[orcaNotifyMaxOutbox:] {
			ts := nowMs
			if item := state.Pending[id]; item != nil && item.Request.OccurredAtMs > ts {
				ts = item.Request.OccurredAtMs
			}
			state.SeenEvents[id] = ts
		}
		state.Pending = trimmed
	}
	state.SeenEvents = pruneTimestampMap(state.SeenEvents, orcaNotifyMaxSeenEvents)
	state.OwnerClosed = pruneTimestampMap(state.OwnerClosed, orcaNotifyMaxOwnerClosed)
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
	normalizedChat := normalizeOrcaBotChatID(chatID)
	isDefaultBot := false
	if f, ok := w.fwd.(*orcaForwarder); ok && f.bot != "" && strings.TrimSpace(botID) == f.bot {
		isDefaultBot = true
	}
	if w.issued[fullID] == "fenced" || (isDefaultBot && w.issued[normalizedChat] == "fenced") {
		return "", errProactiveBotChatFenced
	}
	if w.issued[fullID] != "" {
		return fullID, nil
	}
	w.issued[fullID] = "1"
	addedPlain := false
	if isDefaultBot && w.issued[normalizedChat] == "" {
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
// final closing comment when closeNote is empty. It fails closed (ok=false) on
// transient Orca CLI errors so owner-closed items are never pushed by mistake.
func (f *orcaForwarder) inspectDoneItemDetail(ctx context.Context, itemUID string) (closedByOwner bool, closeComment string, ok bool) {
	callCtx, cancel := context.WithTimeout(ctx, orcaNotifyCallTimeout)
	res := f.call(callCtx, []string{"bot", "item", "show", itemUID})
	cancel()
	if !res.parsed || !res.env.OK {
		return false, "", false
	}
	var out struct {
		Events []orcaBotItemEventRecord `json:"events"`
	}
	if err := json.Unmarshal(res.env.Result, &out); err != nil {
		return false, "", false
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
				return true, "", true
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
	return false, closeComment, true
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
		autoID := strings.TrimSpace(auto.ID)
		if autoID == "" || strings.HasPrefix(autoID, "-") {
			continue
		}
		auto.ID = autoID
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

func (f *orcaForwarder) listWorktreePS(ctx context.Context) ([]orcaWorktreePSRecord, bool) {
	callCtx, cancel := context.WithTimeout(ctx, orcaNotifyCallTimeout)
	res := f.call(callCtx, []string{"worktree", "ps"})
	cancel()
	if !res.parsed || !res.env.OK {
		return nil, false
	}
	var out struct {
		Worktrees []orcaWorktreePSRecord `json:"worktrees"`
	}
	if err := json.Unmarshal(res.env.Result, &out); err != nil {
		return nil, false
	}
	return out.Worktrees, true
}

func (f *orcaForwarder) readBotChatTurn(ctx context.Context, chatID string) (orcaBotChatReadResult, bool) {
	callCtx, cancel := context.WithTimeout(ctx, orcaNotifyCallTimeout)
	res := f.call(callCtx, []string{"agent", "read", orcaSessionAddressPrefix + chatID, "--limit", strconv.Itoa(orcaNotifyChatReadLimit)})
	cancel()
	if !res.parsed || !res.env.OK {
		return orcaBotChatReadResult{}, false
	}
	var out struct {
		State   string `json:"state"`
		Limited bool   `json:"limited"`
		Entries []struct {
			Kind    string `json:"kind"`
			Role    string `json:"role"`
			Text    string `json:"text"`
			Pending bool   `json:"pending"`
		} `json:"entries"`
	}
	if err := json.Unmarshal(res.env.Result, &out); err != nil {
		return orcaBotChatReadResult{}, false
	}
	parsed := orcaBotChatReadResult{
		State:   strings.ToLower(strings.TrimSpace(out.State)),
		Limited: out.Limited,
	}
	lastUserIdx := -1
	for i, e := range out.Entries {
		if e.Pending {
			parsed.HasPending = true
		}
		if strings.EqualFold(strings.TrimSpace(e.Kind), "message") && strings.EqualFold(strings.TrimSpace(e.Role), "user") {
			lastUserIdx = i
			parsed.LastUserText = e.Text
			parsed.UserMsgCount++
		}
	}
	if n := len(out.Entries); n > 0 && strings.EqualFold(strings.TrimSpace(out.Entries[n-1].Kind), "error") {
		parsed.TrailingError = true
	}
	for i := len(out.Entries) - 1; i > lastUserIdx; i-- {
		e := out.Entries[i]
		if strings.EqualFold(strings.TrimSpace(e.Kind), "message") && strings.EqualFold(strings.TrimSpace(e.Role), "assistant") {
			if strings.TrimSpace(e.Text) != "" {
				parsed.LastAssistantText = e.Text
				break
			}
		}
	}
	return parsed, true
}

func resolveWorktreeBot(wt orcaWorktreePSRecord, localBotMap map[string]runnerOrcaBotInfo) (runnerOrcaBotInfo, bool) {
	if !wt.BotHome {
		return runnerOrcaBotInfo{}, false
	}
	if p := strings.TrimSpace(wt.Path); p != "" {
		if raw, err := os.ReadFile(filepath.Join(p, "bot.json")); err == nil {
			var meta struct {
				ID string `json:"id"`
			}
			if json.Unmarshal(raw, &meta) == nil {
				if bot, ok := localBotMap[strings.TrimSpace(meta.ID)]; ok {
					return bot, true
				}
			}
		}
	}
	target := strings.TrimSpace(wt.Bot)
	if target == "" {
		return runnerOrcaBotInfo{}, false
	}
	if bot, ok := localBotMap[target]; ok {
		return bot, true
	}
	var matched runnerOrcaBotInfo
	count := 0
	for _, b := range localBotMap {
		if strings.EqualFold(strings.TrimSpace(b.Name), target) {
			matched = b
			count++
		}
	}
	if count == 1 {
		return matched, true
	}
	return runnerOrcaBotInfo{}, false
}

func isOrcaAgentMailPrompt(raw string) bool {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return false
	}
	return strings.HasPrefix(trimmed, "──── From:") ||
		strings.Contains(trimmed, "[Agent mail.") ||
		strings.Contains(trimmed, `[Payload: {"botRequest":`) ||
		strings.Contains(trimmed, "[Reply: orca orchestration reply")
}

func isOrcaNoReplyText(raw string) bool {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return true
	}
	cleaned := strings.Trim(trimmed, "`*\"'.。!！ \t\r\n")
	return strings.EqualFold(cleaned, "NO_REPLY")
}

func isOrcaAutomationPrompt(raw string) bool {
	return strings.Contains(raw, "[Orca: it is ")
}

func isChatTurnNotifyRequest(req runnerNotifyRequest) bool {
	return req.Kind == runnerNotifyKindBotReport && strings.Contains(req.MetaJSON, `"source":"orca_bot_chat_turn"`)
}

func worktreeAgentDoneTimestamp(ag orcaWorktreeAgentInfo) (int64, bool) {
	if ag.Interrupted {
		return 0, false
	}
	state := strings.ToLower(strings.TrimSpace(ag.State))
	var doneAt int64
	if ag.MainAgent != nil {
		if st := strings.ToLower(strings.TrimSpace(ag.MainAgent.State)); st != "" {
			state = st
		}
		if out := strings.ToLower(strings.TrimSpace(ag.MainAgent.Outcome)); out != "" && out != "success" {
			return 0, false
		}
		doneAt = ag.MainAgent.StateStartedAt
	}
	if state != "done" {
		return 0, false
	}
	if doneAt <= 0 {
		doneAt = ag.StateStartedAt
	}
	if doneAt <= 0 {
		doneAt = ag.UpdatedAt
	}
	return doneAt, doneAt > 0
}

func firstNonEmptyLine(raw string) string {
	normalized := strings.ReplaceAll(raw, "\r\n", "\n")
	normalized = strings.ReplaceAll(normalized, "\r", "\n")
	for _, line := range strings.Split(normalized, "\n") {
		if trimmed := strings.TrimSpace(line); trimmed != "" {
			return trimmed
		}
	}
	return ""
}

func isGenericBotChatTitle(title string) bool {
	lower := strings.ToLower(strings.TrimSpace(title))
	return lower == "" || lower == "home" || strings.HasPrefix(lower, "your owner's agent:")
}

func isContinuationShortPrompt(prompt string) bool {
	trimmed := strings.TrimSpace(strings.TrimRight(prompt, "。！!？?.,，~～"))
	switch strings.ToLower(trimmed) {
	case "继续", "好的", "好", "确认", "收到", "行", "可以", "嗯", "是", "开始", "执行",
		"ok", "okay", "yes", "y", "go", "continue", "proceed", "sure", "confirm":
		return true
	default:
		return false
	}
}

func buildBotChatTurnTitle(chatTitle, userPrompt string) string {
	promptTitle := sanitizeOrcaBotText(firstNonEmptyLine(userPrompt), orcaNotifyChatTitleMaxRunes)
	cleanChat := sanitizeOrcaBotText(chatTitle, orcaNotifyChatTitleMaxRunes)
	if promptTitle != "" && (!isContinuationShortPrompt(promptTitle) || isGenericBotChatTitle(cleanChat)) {
		return promptTitle
	}
	if !isGenericBotChatTitle(cleanChat) {
		return cleanChat
	}
	return promptTitle
}

func chatTurnCoveredByItem(itemTimestamps []int64, doneAt int64) bool {
	for _, ts := range itemTimestamps {
		if ts > 0 && doneAt >= ts-15_000 && doneAt <= ts+120_000 {
			return true
		}
	}
	return false
}

func chatTurnCoveredByAutomation(runs []orcaAutomationRunRecord, summary string, doneAt int64, userMsgCount int, limited bool, lastUser string) bool {
	singleTurnAuto := (!limited && userMsgCount == 1) || (limited && userMsgCount == 0 && isOrcaAutomationPrompt(lastUser))
	for _, run := range runs {
		runOut := sanitizeOrcaNotifyMultiline(extractOrcaRunTextField(run.OutputSnapshot), orcaNotifySummaryMaxRunes)
		if runOut != "" && (runOut == summary || strings.HasPrefix(summary, runOut)) {
			return true
		}
		if singleTurnAuto && run.ScheduledFor > 0 && doneAt >= run.ScheduledFor-15_000 && doneAt <= run.ScheduledFor+600_000 {
			return true
		}
	}
	return false
}

func buildBotChatTurnNotifyRequest(bindingID string, bot runnerOrcaBotInfo, chatID, eventID, title, summary string, doneAt int64) runnerNotifyRequest {
	metaRaw, _ := json.Marshal(struct {
		Source string `json:"source"`
		ChatID string `json:"chatId"`
	}{
		Source: "orca_bot_chat_turn",
		ChatID: chatID,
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
		OccurredAtMs: doneAt,
		MetaJSON:     string(metaRaw),
	}
}

func truncateUTF8Bytes(raw string, maxBytes int) string {
	if maxBytes <= 0 || len(raw) <= maxBytes {
		return raw
	}
	cut := maxBytes
	for cut > 0 && !utf8.RuneStart(raw[cut]) {
		cut--
	}
	return strings.TrimSpace(raw[:cut])
}

func stripNeedsYouOptionBullet(line string) (string, bool) {
	trimmed := sanitizeOrcaBotText(line, 0)
	for _, prefix := range []string{"- ", "* ", "• "} {
		if strings.HasPrefix(trimmed, prefix) {
			return strings.TrimSpace(strings.TrimPrefix(trimmed, prefix)), true
		}
	}
	return "", false
}

func isDuplicateNeedsYouOptionLine(line string, replies []orcaBotItemReplyRec) bool {
	content, ok := stripNeedsYouOptionBullet(line)
	if !ok {
		return false
	}
	for _, reply := range replies {
		label := sanitizeOrcaBotText(reply.Label, 0)
		if label == "" || !strings.HasPrefix(content, label) {
			continue
		}
		rest := strings.TrimSpace(content[len(label):])
		for _, tag := range []string{"(recommended)", "(Recommended)", "（推荐）", "(推荐)"} {
			if strings.HasPrefix(rest, tag) {
				rest = strings.TrimSpace(strings.TrimPrefix(rest, tag))
				break
			}
		}
		if rest == "" {
			return true
		}
		afterSep := ""
		matchedSep := false
		for _, sep := range []string{":", "："} {
			if strings.HasPrefix(rest, sep) {
				afterSep = strings.TrimSpace(strings.TrimPrefix(rest, sep))
				matchedSep = true
				break
			}
		}
		if matchedSep && afterSep != "" && afterSep == sanitizeOrcaBotText(reply.Detail, 160) {
			return true
		}
	}
	return false
}

func extractNeedsYouChoiceContext(item orcaBotItemRecord, questionPrompt string, replies []orcaBotItemReplyRec) string {
	var body string
	if item.Question != nil {
		rawText := strings.ReplaceAll(strings.ReplaceAll(item.Question.Text, "\r\n", "\n"), "\r", "\n")
		normalizedPrompt := sanitizeOrcaBotText(questionPrompt, 0)
		lines := strings.Split(rawText, "\n")
		kept := make([]string, 0, len(lines))
		removedPrompt := false
		inOptionBlock := false
		for _, line := range lines {
			normalizedLine := sanitizeOrcaBotText(line, 0)
			if !removedPrompt && normalizedPrompt != "" && normalizedLine == normalizedPrompt {
				removedPrompt = true
				inOptionBlock = true
				continue
			}
			if inOptionBlock {
				if normalizedLine == "" {
					continue
				}
				if isDuplicateNeedsYouOptionLine(line, replies) {
					continue
				}
				inOptionBlock = false
			}
			kept = append(kept, line)
		}
		body = sanitizeOrcaNotifyMultiline(strings.Join(kept, "\n"), 0)
		if body == "" {
			body = sanitizeOrcaNotifyMultiline(item.Question.resolvedGist(), 0)
		}
	}
	if body == "" {
		body = sanitizeOrcaNotifyMultiline(item.Desc, 0)
	}
	var detailLines []string
	for i, reply := range replies {
		if detail := sanitizeOrcaBotText(reply.Detail, 160); detail != "" {
			label := sanitizeOrcaBotText(reply.Label, 40)
			detailLines = append(detailLines, fmt.Sprintf("%c. %s：%s", 'A'+i, label, detail))
		}
	}
	if len(detailLines) > 0 {
		detailBlock := strings.Join(detailLines, "\n")
		if body != "" {
			body = body + "\n\n" + detailBlock
		} else {
			body = detailBlock
		}
	}
	return truncateUTF8Bytes(strings.TrimSpace(body), 1900)
}

func buildNeedsYouChoicePayload(bot runnerOrcaBotInfo, item orcaBotItemRecord) *orcaNotifyChoicePayload {
	decisions, ok := item.Question.resolvedDecisions()
	if !ok || len(decisions) != 1 {
		return nil
	}
	dec := decisions[0]
	if dec.Multi || len(dec.Replies) < 2 || len(dec.Replies) > 6 {
		return nil
	}
	title := sanitizeOrcaBotText(dec.Question, 0)
	if title == "" || utf8.RuneCountInString(title) > 80 {
		return nil
	}
	options := make([]string, 0, len(dec.Replies))
	seen := make(map[string]struct{}, len(dec.Replies))
	var recommended *int
	for i, reply := range dec.Replies {
		label := sanitizeOrcaBotText(reply.Label, 0)
		if label == "" || utf8.RuneCountInString(label) > 40 {
			return nil
		}
		if _, dup := seen[label]; dup {
			return nil
		}
		seen[label] = struct{}{}
		options = append(options, label)
		if reply.Recommended && recommended == nil {
			idx := i
			recommended = &idx
		}
	}
	botTag := "Orca"
	if name := sanitizeOrcaBotText(bot.Name, 16); name != "" {
		botTag = "Orca · " + name
	}
	tags := []string{botTag, "Needs you"}

	itemTitle := sanitizeOrcaBotText(item.Title, 120)
	subtitle := ""
	switch {
	case item.Number > 0 && itemTitle != "":
		subtitle = fmt.Sprintf("事项 #%d · %s", item.Number, itemTitle)
	case item.Number > 0:
		subtitle = fmt.Sprintf("事项 #%d", item.Number)
	default:
		subtitle = itemTitle
	}
	subtitle = truncateUTF8Bytes(subtitle, 480)
	ctxBody := extractNeedsYouChoiceContext(item, dec.Question, dec.Replies)

	return &orcaNotifyChoicePayload{
		Tags:        tags,
		Title:       title,
		Text:        subtitle,
		Context:     ctxBody,
		Options:     options,
		Recommended: recommended,
	}
}

func buildNeedsYouNotifyRequest(bindingID string, bot runnerOrcaBotInfo, item orcaBotItemRecord, nowMs int64) (runnerNotifyRequest, bool) {
	uid := strings.TrimSpace(item.UID)
	status := strings.ToLower(strings.TrimSpace(item.Status))
	if uid == "" || strings.HasPrefix(uid, "-") || (status != "needs_you" && status != "needs-you") {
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

	rawItemTitle := sanitizeOrcaBotText(item.Title, orcaNotifyTitleMaxRunes)
	title := rawItemTitle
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
	var choice *orcaNotifyChoicePayload
	if chatID != "" {
		choice = buildNeedsYouChoicePayload(bot, item)
	}
	metaRaw, _ := json.Marshal(struct {
		Source     string                   `json:"source"`
		ItemUID    string                   `json:"itemUid"`
		ItemNumber int                      `json:"itemNumber,omitempty"`
		ItemTitle  string                   `json:"itemTitle,omitempty"`
		Choice     *orcaNotifyChoicePayload `json:"choice,omitempty"`
	}{
		Source:     "orca_bot_item",
		ItemUID:    uid,
		ItemNumber: item.Number,
		ItemTitle:  rawItemTitle,
		Choice:     choice,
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
	if uid == "" || strings.HasPrefix(uid, "-") || strings.ToLower(strings.TrimSpace(item.Status)) != "done" {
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
	var stripped strings.Builder
	stripped.Grow(len(cleaned))
	for _, r := range cleaned {
		if r == '\n' || r == '\t' || !unicode.IsControl(r) {
			stripped.WriteRune(r)
		}
	}
	lines := strings.Split(stripped.String(), "\n")
	out := make([]string, 0, len(lines))
	blankCount := 0
	for _, line := range lines {
		rightTrimmed := strings.TrimRightFunc(line, unicode.IsSpace)
		if strings.TrimSpace(rightTrimmed) == "" {
			blankCount++
			if blankCount <= 1 && len(out) > 0 {
				out = append(out, "")
			}
			continue
		}
		blankCount = 0
		out = append(out, rightTrimmed)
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
) ([]orcaAutomationRecord, bool, bool) {
	sig := activeBotRosterSignature(activeBots)
	ttlMs := orcaNotifyAutomationCacheTTL.Milliseconds()
	if ttlMs > 0 && w.notifyAutoCache.fetchedMs > 0 && w.notifyAutoCache.botSig == sig &&
		nowMs >= w.notifyAutoCache.fetchedMs && nowMs-w.notifyAutoCache.fetchedMs < ttlMs {
		return w.notifyAutoCache.items, true, true
	}
	autos, ok := f.listLocalBotAutomations(ctx, localBotMap)
	if !ok {
		return nil, false, false
	}
	w.notifyAutoCache = orcaNotifyAutomationCache{
		botSig:    sig,
		fetchedMs: nowMs,
		items:     autos,
	}
	return autos, false, true
}

func (w *runnerWorker) collectBotAutomationEvents(
	ctx context.Context,
	f *orcaForwarder,
	autos []orcaAutomationRecord,
	localBotMap map[string]runnerOrcaBotInfo,
	nowMs int64,
	seen map[string]bool,
	automationRunsByChat map[string][]orcaAutomationRunRecord,
	events *[]runnerNotifyRequest,
) (complete bool, cancelled bool) {
	complete = true
	for _, auto := range autos {
		if ctx.Err() != nil {
			return false, true
		}
		runs, runsOK := f.listAutomationRuns(ctx, auto.ID)
		if !runsOK {
			w.notifyAutoCache.fetchedMs = 0
			complete = false
			continue
		}
		bot := localBotMap[strings.TrimSpace(auto.Bot.BotID)]
		for _, run := range runs {
			if runChat := normalizeOrcaBotChatID(run.ChatSessionID); runChat != "" {
				automationRunsByChat[runChat] = append(automationRunsByChat[runChat], run)
			}
			req, emit := buildAutomationRunNotifyRequest(w.binding.BindingID, bot, auto, run, nowMs)
			if !emit || seen[req.EventID] {
				continue
			}
			seen[req.EventID] = true
			*events = append(*events, req)
		}
	}
	return complete, false
}

func (w *runnerWorker) collectProactiveEvents(ctx context.Context, f *orcaForwarder, ledger *orcaNotifyLedgerState, nowMs int64) ([]runnerNotifyRequest, map[string]bool, bool) {
	status, allBots := f.listAllLocalBots(ctx)
	if status != "ready" {
		return nil, nil, false
	}
	activeBots := make([]runnerOrcaBotInfo, 0, len(allBots))
	localBotMap := make(map[string]runnerOrcaBotInfo, len(allBots))
	allBotIDs := make(map[string]bool, len(allBots))
	unpausingBots := make(map[string]bool)
	for _, b := range allBots {
		allBotIDs[b.ID] = true
		if b.Paused {
			if ledger != nil {
				if ledger.PausedBots == nil {
					ledger.PausedBots = make(map[string]bool)
				}
				ledger.PausedBots[b.ID] = true
			}
			continue
		}
		activeBots = append(activeBots, b)
		localBotMap[b.ID] = b
		if ledger != nil && ledger.PausedBots[b.ID] {
			unpausingBots[b.ID] = true
		}
	}
	if ledger != nil {
		for id := range ledger.PausedBots {
			if !allBotIDs[id] {
				delete(ledger.PausedBots, id)
			}
		}
	}
	if len(activeBots) == 0 {
		w.notifyAutoCache = orcaNotifyAutomationCache{}
		return nil, nil, true
	}

	complete := true
	seen := make(map[string]bool)
	var events []runnerNotifyRequest
	coveredChatTimes := make(map[string][]int64)
	automationRunsByChat := make(map[string][]orcaAutomationRunRecord)

	for _, bot := range activeBots {
		if ctx.Err() != nil {
			return nil, nil, false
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
				if req.ChatID != "" {
					coveredChatTimes[req.ChatID] = append(coveredChatTimes[req.ChatID], req.OccurredAtMs)
				}
			}
		}

		if ctx.Err() != nil {
			return nil, nil, false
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
				!unpausingBots[bot.ID] && ledger.SeenEvents[eventID] == 0 && ledger.Pending[eventID] == nil {
				closedByOwner, comment, detailOK := f.inspectDoneItemDetail(ctx, strings.TrimSpace(item.UID))
				if !detailOK {
					complete = false
					continue
				}
				if closedByOwner {
					if ledger.OwnerClosed == nil {
						ledger.OwnerClosed = make(map[string]int64)
					}
					ledger.OwnerClosed[eventID] = nowMs
					ledger.SeenEvents[eventID] = nowMs
					seen[eventID] = true
					continue
				}
				closeComment = comment
			}
			req, _ := buildDoneItemNotifyRequest(w.binding.BindingID, bot, item, closeComment, nowMs)
			seen[req.EventID] = true
			events = append(events, req)
			ownerClosed := ledger != nil && ledger.OwnerClosed[eventID] > 0
			if ownerClosed {
				ledger.OwnerClosed[eventID] = nowMs
			}
			if req.ChatID != "" && !ownerClosed {
				coveredChatTimes[req.ChatID] = append(coveredChatTimes[req.ChatID], req.OccurredAtMs)
			}
		}
	}

	autos, autosFromCache, ok := w.resolveLocalBotAutomations(ctx, f, activeBots, localBotMap, nowMs)
	if !ok {
		complete = false
	} else {
		runsComplete, cancelled := w.collectBotAutomationEvents(ctx, f, autos, localBotMap, nowMs, seen, automationRunsByChat, &events)
		if cancelled {
			return nil, nil, false
		}
		if !runsComplete {
			complete = false
		}
	}

	if ctx.Err() != nil {
		return nil, nil, false
	}
	worktrees, psOK := f.listWorktreePS(ctx)
	if !psOK {
		complete = false
	} else {
		chatBaselineReady := ledger != nil && ledger.BaselineDone && ledger.ChatTurnsBaselineDone
		for _, wt := range worktrees {
			bot, matched := resolveWorktreeBot(wt, localBotMap)
			if !matched {
				continue
			}
			for _, ag := range wt.Agents {
				if ctx.Err() != nil {
					return nil, nil, false
				}
				chatID := normalizeOrcaBotChatID(ag.OrcaSessionID)
				if chatID == "" {
					continue
				}
				doneAt, isDone := worktreeAgentDoneTimestamp(ag)
				if !isDone {
					continue
				}
				eventID := fmt.Sprintf("chat:%s:%s:%d", bot.ID, chatID, doneAt)
				if seen[eventID] {
					continue
				}
				if !chatBaselineReady || unpausingBots[bot.ID] {
					seen[eventID] = true
					events = append(events, buildBotChatTurnNotifyRequest(w.binding.BindingID, bot, chatID, eventID, "", "", doneAt))
					continue
				}
				if ledger.SeenEvents[eventID] > 0 {
					// Refresh LRU recency in memory so still-listed static chats
					// are never evicted ahead of vanished history when pruned.
					ledger.SeenEvents[eventID] = nowMs
					seen[eventID] = true
					continue
				}
				if ledger.Pending[eventID] != nil {
					seen[eventID] = true
					continue
				}
				if isOrcaAgentMailPrompt(ag.Prompt) || chatTurnCoveredByItem(coveredChatTimes[chatID], doneAt) {
					ledger.SeenEvents[eventID] = nowMs
					seen[eventID] = true
					continue
				}
				readRes, readOK := f.readBotChatTurn(ctx, chatID)
				if !readOK {
					complete = false
					continue
				}
				if readRes.State != "done" || readRes.HasPending {
					continue
				}
				if readRes.TrailingError {
					ledger.SeenEvents[eventID] = nowMs
					seen[eventID] = true
					continue
				}
				lastUser := readRes.LastUserText
				if strings.TrimSpace(lastUser) == "" {
					lastUser = ag.Prompt
				}
				if isOrcaAgentMailPrompt(lastUser) || isOrcaNoReplyText(readRes.LastAssistantText) {
					ledger.SeenEvents[eventID] = nowMs
					seen[eventID] = true
					continue
				}
				summary := sanitizeOrcaNotifyMultiline(readRes.LastAssistantText, orcaNotifySummaryMaxRunes)
				if summary == "" {
					ledger.SeenEvents[eventID] = nowMs
					seen[eventID] = true
					continue
				}
				// Refresh a cached automation roster once before emitting a brand-new
				// chat turn so a newly scheduled/one-shot automation run is classified
				// as automation_completed instead of double-notifying as bot_report.
				if autosFromCache && !chatTurnCoveredByAutomation(automationRunsByChat[chatID], summary, doneAt, readRes.UserMsgCount, readRes.Limited, lastUser) {
					w.notifyAutoCache.fetchedMs = 0
					autosFromCache = false
					refreshedAutos, _, refreshOK := w.resolveLocalBotAutomations(ctx, f, activeBots, localBotMap, nowMs)
					if !refreshOK {
						complete = false
						continue
					}
					automationRunsByChat = make(map[string][]orcaAutomationRunRecord)
					runsComplete, cancelled := w.collectBotAutomationEvents(ctx, f, refreshedAutos, localBotMap, nowMs, seen, automationRunsByChat, &events)
					if cancelled {
						return nil, nil, false
					}
					if !runsComplete {
						complete = false
						continue
					}
				}
				if chatTurnCoveredByAutomation(automationRunsByChat[chatID], summary, doneAt, readRes.UserMsgCount, readRes.Limited, lastUser) {
					ledger.SeenEvents[eventID] = nowMs
					seen[eventID] = true
					continue
				}
				chatTitle := ag.TaskTitle
				if ag.Activity != nil && strings.TrimSpace(ag.Activity.Title) != "" {
					chatTitle = ag.Activity.Title
				}
				title := buildBotChatTurnTitle(chatTitle, lastUser)
				seen[eventID] = true
				events = append(events, buildBotChatTurnNotifyRequest(w.binding.BindingID, bot, chatID, eventID, title, summary, doneAt))
			}
		}
	}

	sort.Slice(events, func(i, j int) bool {
		return events[i].EventID < events[j].EventID
	})
	return events, unpausingBots, complete
}

func isRunnerNotifyToolUnsupportedErr(err error) bool {
	if err == nil || isRunnerTerminalRPCError(err) {
		return false
	}
	// A structured runnerRPCError proves the MCP gateway found and dispatched
	// local_runner_notify; backend or rolling-deploy RPC errors (including HSF
	// METHOD_NOT_FOUND) must never permanently disable proactive notifications.
	var rpcErr *runnerRPCError
	if errors.As(err, &rpcErr) {
		return false
	}
	lower := strings.ToLower(err.Error())
	return strings.Contains(lower, "tool not found") ||
		strings.Contains(lower, "unknown tool") ||
		strings.Contains(lower, "no such tool") ||
		strings.Contains(lower, "unsupported tool") ||
		strings.Contains(lower, fmt.Sprintf("tool %q not found", runnerToolNotify))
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

func isStaleTerminalNotifyEvent(ev runnerNotifyRequest, nowMs int64) bool {
	if ev.Kind == runnerNotifyKindNeedsYou || ev.Kind == runnerNotifyKindAutomationWaiting {
		return false
	}
	maxAgeMs := orcaNotifyMaxEventAge.Milliseconds()
	return maxAgeMs > 0 && ev.OccurredAtMs > 0 && nowMs-ev.OccurredAtMs > maxAgeMs
}

func proactiveNotifyChatOrderKey(req runnerNotifyRequest) string {
	chatID := strings.TrimSpace(req.ChatID)
	if chatID == "" {
		return ""
	}
	return strings.TrimSpace(req.BotID) + "\x00" + chatID
}

func (w *runnerWorker) persistOrcaNotifyLedger(ledgerPath string, ledger *orcaNotifyLedgerState) bool {
	if err := saveOrcaNotifyLedger(ledgerPath, ledger); err != nil {
		w.logError("notify", "", "LEDGER_SAVE_FAILED", err)
		return false
	}
	return true
}

func (w *runnerWorker) runOrcaProactiveNotifyCycle(ctx context.Context, f *orcaForwarder, ledger *orcaNotifyLedgerState, ledgerPath string) {
	if !w.proactiveNotifyEnabled.Load() || !w.botsEnabled.Load() || !w.supportsOrcaProactiveNotify() {
		return
	}
	nowMs := runnerNow().UnixMilli()
	seenBefore := len(ledger.SeenEvents)
	pausedBefore := len(ledger.PausedBots)
	events, unpausingBots, complete := w.collectProactiveEvents(ctx, f, ledger, nowMs)
	if ctx.Err() != nil {
		return
	}
	dirty := len(ledger.SeenEvents) != seenBefore || len(ledger.PausedBots) != pausedBefore
	if !ledger.BaselineDone {
		if !complete {
			return
		}
		for _, ev := range events {
			ledger.SeenEvents[ev.EventID] = nowMs
		}
		for botID := range unpausingBots {
			delete(ledger.PausedBots, botID)
		}
		ledger.BaselineDone = true
		ledger.DoneItemsBaselineDone = true
		ledger.ChatTurnsBaselineDone = true
		if !w.persistOrcaNotifyLedger(ledgerPath, ledger) {
			ledger.BaselineDone = false
			ledger.DoneItemsBaselineDone = false
			ledger.ChatTurnsBaselineDone = false
		}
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
	if !ledger.ChatTurnsBaselineDone && complete {
		for _, ev := range events {
			if isChatTurnNotifyRequest(ev) {
				ledger.SeenEvents[ev.EventID] = nowMs
			}
		}
		ledger.ChatTurnsBaselineDone = true
		dirty = true
	}
	if len(unpausingBots) > 0 && complete {
		for _, ev := range events {
			if unpausingBots[ev.BotID] {
				ledger.SeenEvents[ev.EventID] = nowMs
			}
		}
		for botID := range unpausingBots {
			delete(ledger.PausedBots, botID)
		}
		dirty = true
	}

	activeEvents := make(map[string]bool, len(events))
	for _, ev := range events {
		activeEvents[ev.EventID] = true
		if unpausingBots[ev.BotID] {
			continue
		}
		if isDoneItemNotifyRequest(ev) && !ledger.DoneItemsBaselineDone {
			continue
		}
		if isChatTurnNotifyRequest(ev) && !ledger.ChatTurnsBaselineDone {
			continue
		}
		if _, seen := ledger.SeenEvents[ev.EventID]; seen {
			// Refresh LRU recency in memory without forcing idle disk writes.
			ledger.SeenEvents[ev.EventID] = nowMs
			continue
		}
		if _, pending := ledger.Pending[ev.EventID]; pending {
			continue
		}
		if isStaleTerminalNotifyEvent(ev, nowMs) {
			ledger.SeenEvents[ev.EventID] = nowMs
			dirty = true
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
		w.persistOrcaNotifyLedger(ledgerPath, ledger)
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

	blockedChats := make(map[string]bool)
	for _, id := range pendingIDs {
		if ctx.Err() != nil || !w.proactiveNotifyEnabled.Load() || !w.botsEnabled.Load() || !w.supportsOrcaProactiveNotify() {
			break
		}
		item := ledger.Pending[id]
		if isStaleTerminalNotifyEvent(item.Request, nowMs) {
			ledger.SeenEvents[id] = nowMs
			delete(ledger.Pending, id)
			dirty = true
			continue
		}
		chatKey := proactiveNotifyChatOrderKey(item.Request)
		if chatKey != "" && blockedChats[chatKey] {
			continue
		}
		if item.NextAttemptMs > nowMs {
			if chatKey != "" {
				blockedChats[chatKey] = true
			}
			continue
		}
		if item.Request.ChatID != "" {
			if _, err := w.registerProactiveBotChatSession(item.Request.BotID, item.Request.ChatID); err != nil {
				if errors.Is(err, errProactiveBotChatFenced) || errors.Is(err, errRunnerResumeStrictFailed) {
					item.Request.ChatID = ""
					dirty = true
				} else {
					w.scheduleNotifyRetry(ledger, id, item, nowMs, "SESSION_PERSIST_FAILED", err)
					if chatKey != "" && ledger.Pending[id] != nil {
						blockedChats[chatKey] = true
					}
					dirty = true
					continue
				}
			}
		}

		callCtx, cancel := context.WithTimeout(ctx, orcaNotifyRPCTimeout)
		_, err := w.client.NotifyOwner(callCtx, item.Request)
		cancel()
		if err == nil {
			ledger.SeenEvents[id] = nowMs
			delete(ledger.Pending, id)
			w.persistOrcaNotifyLedger(ledgerPath, ledger)
			dirty = false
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
			w.persistOrcaNotifyLedger(ledgerPath, ledger)
			dirty = false
			continue
		}
		w.scheduleNotifyRetry(ledger, id, item, nowMs, "NOTIFY_RPC_FAILED", err)
		if chatKey != "" && ledger.Pending[id] != nil {
			blockedChats[chatKey] = true
		}
		dirty = true
	}

	if dirty {
		w.persistOrcaNotifyLedger(ledgerPath, ledger)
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
			period = 15 * time.Second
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
