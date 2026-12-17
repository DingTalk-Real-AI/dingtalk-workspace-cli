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
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
)

const (
	runnerCapOrcaBots        = "orca_bots"
	orcaBotSessionPrefix     = "orca-bot:"
	orcaBotsLocalEnableEnv   = "DWS_ORCA_BOTS"
	runnerMaxOrcaBotsCount   = 32
	runnerMaxOrcaBotsBytes   = 16 * 1024
	runnerOrcaBotNameMax     = 64
	runnerOrcaBotSpecMax     = 120
	runnerOrcaBotSubjectMax  = 40
	runnerOrcaBotWatchPeriod = 5 * time.Second
	runnerOrcaBotRescanEvery = 60 * time.Second

	orcaCodeBotsDisabled       = "orca_bots_disabled"
	orcaCodeBotNotFound        = "orca_bot_not_found"
	orcaCodeBotPaused          = "orca_bot_paused"
	orcaCodeBotChatClosed      = "orca_bot_chat_closed"
	orcaCodeBotTurnFailed      = "orca_bot_turn_failed"
	orcaCodeBotSessionMismatch = "orca_bot_session_mismatch"
	orcaCodeBotNotSupported    = "orca_bot_not_supported"
	orcaCodeWaitCancelled      = "orca_wait_cancelled"
)

var (
	orcaBotIDPattern           = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)
	orcaBotRoutePollInterval   = time.Second
	orcaBotHealthCheckEvery    = 5
	orcaBotDoneGraceChecks     = 6
	orcaBotAnswerSettleChecks  = 2
	orcaBotUnknownObsMaxChecks = 4
	orcaBotDiscoverTimeout     = 10 * time.Second
	orcaBotWatchInterval       = runnerOrcaBotWatchPeriod
	orcaBotRescanInterval      = runnerOrcaBotRescanEvery
	orcaBotTransientMaxRetries = 3
	orcaBotsHomeDir            = homeDir
	orcaBotsReadDir            = os.ReadDir
	orcaBotsStat               = os.Stat
	orcaResolveExecAgent       = resolveExecAgent
)

type runnerOrcaBotInfo struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Specialty string `json:"specialty,omitempty"`
	Agent     string `json:"agent,omitempty"`
	Paused    bool   `json:"paused,omitempty"`
}

type runnerOrcaBotsSnapshot struct {
	Status       string              `json:"status"` // ready | disabled | unavailable
	DefaultBotID string              `json:"defaultBotId,omitempty"`
	UpdatedAtMS  int64               `json:"updatedAtMs,omitempty"`
	TotalCount   int                 `json:"totalCount,omitempty"`
	Truncated    bool                `json:"truncated,omitempty"`
	Bots         []runnerOrcaBotInfo `json:"bots,omitempty"`
}

type runnerOrcaBotRoute struct {
	Kind         string `json:"kind"`
	BotID        string `json:"botId"`
	BotName      string `json:"botName,omitempty"`
	SessionTitle string `json:"sessionTitle,omitempty"`
	NewSession   bool   `json:"newSession,omitempty"`
}

// orcaBotLocalEnabled allows local opt-out via DWS_ORCA_BOTS=0|false|off|no.
// Even when locally enabled, DWS never discovers or uploads local Bots until
// the server explicitly grants orcaBotsEnabled=true.
func orcaBotLocalEnabled() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv(orcaBotsLocalEnableEnv))) {
	case "0", "false", "off", "no":
		return false
	default:
		return true
	}
}

func validOrcaBotID(raw string) bool {
	return orcaBotIDPattern.MatchString(strings.TrimSpace(raw))
}

func normalizeOrcaBotChatID(raw string) string {
	id := strings.TrimSpace(raw)
	id = strings.TrimPrefix(id, "chat:")
	if id == "" || id == "new" || !orcaBotChatPattern.MatchString(id) || len(id) > 63 {
		return ""
	}
	return id
}

func encodeOrcaBotSessionID(botID, chatID string) string {
	botID = strings.TrimSpace(botID)
	chatID = normalizeOrcaBotChatID(chatID)
	if !validOrcaBotID(botID) || chatID == "" {
		return ""
	}
	full := orcaBotSessionPrefix + botID + ":" + chatID
	if len(full) > 128 {
		return ""
	}
	return full
}

func parseOrcaBotSessionID(raw string) (botID, chatID string, ok bool) {
	trimmed := strings.TrimSpace(raw)
	rest, found := strings.CutPrefix(trimmed, orcaBotSessionPrefix)
	if !found {
		return "", "", false
	}
	b, c, hasColon := strings.Cut(rest, ":")
	if !hasColon || !validOrcaBotID(b) {
		return "", "", false
	}
	chat := normalizeOrcaBotChatID(c)
	if chat == "" || strings.Contains(c, ":") {
		return "", "", false
	}
	return b, chat, true
}

// extractRunnerOrcaBotRoute extracts the host-trusted `_xiaoding_route` envelope
// from task.InputJSON without leaking internal routing metadata into the prompt.
func extractRunnerOrcaBotRoute(task runnerClaimedTask) (*runnerOrcaBotRoute, string, error) {
	if strings.TrimSpace(task.Operation) != runnerOpELOrcaBotV1 {
		return nil, buildRunnerPrompt(task), nil
	}
	rawInput := strings.TrimSpace(task.InputJSON)
	if rawInput == "" || rawInput == "{}" || rawInput == "null" {
		return nil, buildRunnerPrompt(task), nil
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal([]byte(rawInput), &obj); err != nil || obj == nil {
		return nil, buildRunnerPrompt(task), nil
	}
	rawRoute, hasRoute := obj["_xiaoding_route"]
	if !hasRoute {
		return nil, buildRunnerPrompt(task), nil
	}
	var route runnerOrcaBotRoute
	if err := json.Unmarshal(rawRoute, &route); err != nil {
		return nil, "", &orcaTurnError{Code: orcaCodeBotRefused, Detail: "无效的 Orca Bot 路由参数，本轮未发送"}
	}
	route.Kind = strings.TrimSpace(route.Kind)
	route.BotID = strings.TrimSpace(route.BotID)
	route.BotName = sanitizeOrcaBotText(route.BotName, runnerOrcaBotNameMax)
	route.SessionTitle = sanitizeOrcaBotText(route.SessionTitle, runnerOrcaBotSubjectMax)
	if route.Kind != "orca_bot" || !validOrcaBotID(route.BotID) {
		return nil, "", &orcaTurnError{Code: orcaCodeBotRefused, Detail: "无效的 Orca Bot 目标标识，本轮未发送"}
	}
	delete(obj, "_xiaoding_route")
	if len(obj) == 0 {
		return &route, strings.TrimSpace(task.Instruction), nil
	}
	restBytes, _ := json.Marshal(obj)
	cleanTask := task
	cleanTask.InputJSON = string(restBytes)
	return &route, buildRunnerPrompt(cleanTask), nil
}

func sanitizeOrcaBotText(raw string, maxRunes int) string {
	var b strings.Builder
	prevSpace := false
	for _, r := range strings.TrimSpace(raw) {
		if unicode.IsControl(r) || unicode.IsSpace(r) {
			if !prevSpace {
				b.WriteByte(' ')
				prevSpace = true
			}
			continue
		}
		b.WriteRune(r)
		prevSpace = false
	}
	out := strings.TrimSpace(b.String())
	if maxRunes > 0 {
		out = truncateRunes(out, maxRunes)
	}
	return out
}

func (f *orcaForwarder) prepareRunnerBotStorage(sessionPath, scope string) {
	digest := sha256.Sum256([]byte("runner-bot-mailbox\x00" + scope + "\x00" + f.workDir))
	f.mailboxTitle = fmt.Sprintf("dws-orca-runner-%x", digest[:8])
	if sessionPath == "" {
		f.mailboxHandles = newOpencodeSessions("")
		return
	}
	dir := filepath.Dir(sessionPath)
	f.mailboxHandles = newOpencodeSessions(filepath.Join(dir, "orca-bot-mailboxes.json"))
}

// listAllLocalBots reads the complete, untruncated local bot roster from Orca.
// Local lookups by exact ID always use this untruncated view so upload caps
// never hide valid local bots.
func (f *orcaForwarder) listAllLocalBots(ctx context.Context) (string, []runnerOrcaBotInfo) {
	callCtx, cancel := context.WithTimeout(ctx, orcaBotDiscoverTimeout)
	defer cancel()
	res := f.call(callCtx, []string{"bot", "list"})
	if !res.parsed {
		return "unavailable", nil
	}
	if !res.env.OK {
		if res.errorCode() == "bots_disabled" {
			return "disabled", nil
		}
		return "unavailable", nil
	}
	var out struct {
		Bots []struct {
			ID        string          `json:"id"`
			Name      string          `json:"name"`
			Specialty string          `json:"specialty"`
			Agent     string          `json:"agent"`
			Paused    bool            `json:"paused"`
			Server    json.RawMessage `json:"server"`
		} `json:"bots"`
	}
	if err := json.Unmarshal(res.env.Result, &out); err != nil {
		return "unavailable", nil
	}
	seen := make(map[string]bool, len(out.Bots))
	bots := make([]runnerOrcaBotInfo, 0, len(out.Bots))
	for _, entry := range out.Bots {
		// Security boundary: strictly expose only local bots (server == null).
		if serverRaw := strings.TrimSpace(string(entry.Server)); serverRaw != "" && serverRaw != "null" {
			continue
		}
		id := strings.TrimSpace(entry.ID)
		if !validOrcaBotID(id) || seen[id] {
			continue
		}
		seen[id] = true
		name := sanitizeOrcaBotText(entry.Name, runnerOrcaBotNameMax)
		if name == "" {
			name = id
		}
		agent := strings.TrimSpace(entry.Agent)
		if len(agent) > 32 || !orcaAgentIDPattern.MatchString(agent) {
			agent = ""
		}
		bots = append(bots, runnerOrcaBotInfo{
			ID:        id,
			Name:      name,
			Specialty: sanitizeOrcaBotText(entry.Specialty, runnerOrcaBotSpecMax),
			Agent:     agent,
			Paused:    entry.Paused,
		})
	}
	sort.Slice(bots, func(i, j int) bool {
		return bots[i].ID < bots[j].ID
	})
	if len(bots) == 0 {
		// Orca's `bots.roster` (`orca bot list`) returns ok:true with bots:[] even
		// when Settings › Bots is disabled. Probe `orca bot chats` (a standard
		// non-bot CLI RPC whose handler calls assertEnabled() first) to distinguish
		// `disabled` from `ready` with zero bots.
		probeCtx, probeCancel := context.WithTimeout(ctx, orcaBotDiscoverTimeout)
		probeRes := f.call(probeCtx, []string{"bot", "chats"})
		probeCancel()
		if probeRes.parsed && !probeRes.env.OK && probeRes.errorCode() == "bots_disabled" {
			return "disabled", nil
		}
	}
	return "ready", bots
}

func (f *orcaForwarder) discoverLocalBots(ctx context.Context) runnerOrcaBotsSnapshot {
	snap := runnerOrcaBotsSnapshot{
		Status:      "unavailable",
		UpdatedAtMS: runnerNow().UnixMilli(),
	}
	status, allBots := f.listAllLocalBots(ctx)
	snap.Status = status
	if status != "ready" {
		return snap
	}
	if validOrcaBotID(f.bot) {
		snap.DefaultBotID = strings.TrimSpace(f.bot)
	}
	snap.TotalCount = len(allBots)
	if len(allBots) > runnerMaxOrcaBotsCount {
		snap.Truncated = true
		snap.Bots = append([]runnerOrcaBotInfo(nil), allBots[:runnerMaxOrcaBotsCount]...)
	} else {
		snap.Bots = allBots
	}
	return snap
}

func marshalOrcaBotsSnapshot(snap runnerOrcaBotsSnapshot) string {
	if snap.TotalCount < len(snap.Bots) {
		snap.TotalCount = len(snap.Bots)
	}
	if snap.TotalCount > len(snap.Bots) {
		snap.Truncated = true
	}
	raw, _ := json.Marshal(snap)
	if len(raw) <= runnerMaxOrcaBotsBytes {
		return string(raw)
	}
	trimmed := snap
	trimmed.Bots = append([]runnerOrcaBotInfo(nil), snap.Bots...)
	for i := range trimmed.Bots {
		trimmed.Bots[i].Specialty = truncateRunes(trimmed.Bots[i].Specialty, 60)
	}
	if raw, _ = json.Marshal(trimmed); len(raw) <= runnerMaxOrcaBotsBytes {
		return string(raw)
	}
	for len(trimmed.Bots) > 0 {
		trimmed.Bots = trimmed.Bots[:len(trimmed.Bots)-1]
		trimmed.Truncated = true
		if raw, _ = json.Marshal(trimmed); len(raw) <= runnerMaxOrcaBotsBytes {
			return string(raw)
		}
	}
	raw, _ = json.Marshal(runnerOrcaBotsSnapshot{
		Status:       snap.Status,
		DefaultBotID: snap.DefaultBotID,
		UpdatedAtMS:  snap.UpdatedAtMS,
		TotalCount:   snap.TotalCount,
		Truncated:    snap.TotalCount > 0 || snap.Truncated,
	})
	return string(raw)
}

func botsSnapshotContentKey(snap runnerOrcaBotsSnapshot) string {
	snap.UpdatedAtMS = 0
	return marshalOrcaBotsSnapshot(snap)
}

func orcaBotsDirFingerprint() string {
	home := orcaBotsHomeDir()
	if home == "" {
		return ""
	}
	root := filepath.Join(home, ".orca", "bots")
	entries, err := orcaBotsReadDir(root)
	if err != nil {
		if os.IsNotExist(err) {
			return "absent"
		}
		return ""
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name())
	}
	sort.Strings(names)
	var b strings.Builder
	for _, name := range names {
		p := filepath.Join(root, name)
		info, err := orcaBotsStat(p)
		if err != nil {
			continue
		}
		b.WriteString(name)
		b.WriteByte('=')
		b.WriteString(strconv.FormatInt(info.ModTime().UnixNano(), 10))
		if info.IsDir() {
			for _, sub := range []string{"SOUL.md", "bot.json", "config.json"} {
				if si, serr := os.Stat(filepath.Join(p, sub)); serr == nil {
					b.WriteByte(',')
					b.WriteString(sub)
					b.WriteByte(':')
					b.WriteString(strconv.FormatInt(si.ModTime().UnixNano(), 10))
				}
			}
		}
		b.WriteByte(';')
	}
	sum := sha256.Sum256([]byte(b.String()))
	return fmt.Sprintf("%x", sum[:8])
}

func (f *orcaForwarder) lookupLocalBot(ctx context.Context, botID string) (runnerOrcaBotInfo, error) {
	status, allBots := f.listAllLocalBots(ctx)
	switch status {
	case "disabled":
		return runnerOrcaBotInfo{}, &orcaTurnError{Code: orcaCodeBotsDisabled, Detail: "本机 Orca 尚未开启 Bots（Settings › Bots › Enable bots），本轮未发送"}
	case "unavailable":
		return runnerOrcaBotInfo{}, &orcaTurnError{Code: orcaCodeUnavailable, Detail: "无法连接本机 Orca，本轮未发送"}
	}
	for _, b := range allBots {
		if b.ID == botID {
			if b.Paused {
				return runnerOrcaBotInfo{}, &orcaTurnError{Code: orcaCodeBotPaused, Detail: "目标 Orca Bot 当前已暂停，本轮未发送"}
			}
			return b, nil
		}
	}
	return runnerOrcaBotInfo{}, &orcaTurnError{Code: orcaCodeBotNotFound, Detail: "本机未找到目标 Orca Bot，本轮未发送"}
}

func resolveDefaultOrcaBot(ctx context.Context, opts connectAgentOptions) (runnerOrcaBotInfo, error) {
	argv, env, err := orcaResolveExecAgent("orca")
	if err != nil {
		return runnerOrcaBotInfo{}, err
	}
	probe := &orcaForwarder{
		localRunner: true,
		bin:         argv[0],
		env:         env,
		workDir:     opts.WorkDir,
	}
	return probe.selectDefaultLocalBot(ctx, opts.OrcaBot)
}

func (f *orcaForwarder) selectDefaultLocalBot(ctx context.Context, selector string) (runnerOrcaBotInfo, error) {
	status, allBots := f.listAllLocalBots(ctx)
	switch status {
	case "disabled":
		return runnerOrcaBotInfo{}, errors.New("请在 Orca 设置中启用 Bots（Settings › Bots › Enable bots）并创建第一个 Bot，或用 --orca-agent 连接普通 Chat")
	case "unavailable":
		return runnerOrcaBotInfo{}, errors.New("读取本机 Orca Bot 失败，请确认 Orca 已运行并检查 orca bot list")
	}
	return chooseDefaultOrcaBot(allBots, selector)
}

func chooseDefaultOrcaBot(bots []runnerOrcaBotInfo, selector string) (runnerOrcaBotInfo, error) {
	selector = strings.TrimSpace(selector)
	var matches []runnerOrcaBotInfo
	for _, b := range bots {
		if selector != "" {
			if b.ID != selector && !strings.EqualFold(b.Name, selector) {
				continue
			}
			matches = append(matches, b)
			continue
		}
		if !b.Paused {
			matches = append(matches, b)
		}
	}
	if len(matches) == 0 {
		if selector != "" {
			return runnerOrcaBotInfo{}, fmt.Errorf("未找到匹配的本机 Orca Bot %q，请用 orca bot list 核对，或改用 --orca-agent 连接普通 Chat", selector)
		}
		if len(bots) > 0 {
			return runnerOrcaBotInfo{}, errors.New("本机 Orca Bot 当前均已暂停，请先在 Orca 恢复，或改用 --orca-agent 连接普通 Chat")
		}
		return runnerOrcaBotInfo{}, errors.New("本机尚未创建 Orca Bot，请先在 Orca 创建第一个 Bot，或改用 --orca-agent 连接普通 Chat")
	}
	if len(matches) > 1 {
		names := make([]string, 0, min(len(matches), 6))
		for _, m := range matches[:min(len(matches), 6)] {
			names = append(names, fmt.Sprintf("%s(%s)", m.Name, m.ID))
		}
		return runnerOrcaBotInfo{}, fmt.Errorf("本机有多个可用的 Orca Bot（%s），请通过 --orca-bot 指定默认主 Bot（名称或 ID），或改用 --orca-agent 连接普通 Chat", strings.Join(names, "、"))
	}
	match := matches[0]
	if !validOrcaBotID(match.ID) || strings.TrimSpace(match.Name) == "" {
		return runnerOrcaBotInfo{}, errors.New("无法确认本机 Orca Bot 身份")
	}
	if match.Paused {
		return runnerOrcaBotInfo{}, fmt.Errorf("Orca Bot %q 已暂停，请先在 Orca 恢复", match.Name)
	}
	return match, nil
}

// resolveBotHomeChatID locates the sole open Home chat of a local Orca Bot so
// first-turn dispatches reuse the Bot's existing Home instead of creating a
// brand-new chat unless the user explicitly asked for a new session.
func (f *orcaForwarder) resolveBotHomeChatID(ctx context.Context, botID string) (string, error) {
	if errors.Is(ctx.Err(), context.Canceled) {
		return "", context.Canceled
	}
	callCtx, cancel := context.WithTimeout(ctx, orcaShortCallTimeout)
	defer cancel()
	res := f.call(callCtx, []string{"bot", "chats", "--bot", botID})
	if errors.Is(ctx.Err(), context.Canceled) {
		return "", context.Canceled
	}
	if res.parsed && !res.env.OK {
		switch res.errorCode() {
		case "bots_disabled":
			return "", &orcaTurnError{Code: orcaCodeBotsDisabled, Detail: "本机 Orca 尚未开启 Bots（Settings › Bots › Enable bots），本轮未发送"}
		case "bot_not_found":
			return "", &orcaTurnError{Code: orcaCodeBotNotFound, Detail: "本机未找到目标 Orca Bot，本轮未发送"}
		case "bot_paused":
			return "", &orcaTurnError{Code: orcaCodeBotPaused, Detail: "目标 Orca Bot 当前已暂停，本轮未发送"}
		}
	}
	var out struct {
		Chats []struct {
			ID     string `json:"id"`
			Home   bool   `json:"home"`
			Closed bool   `json:"closed"`
		} `json:"chats"`
	}
	if res.runErr != nil || !res.parsed || !res.env.OK || json.Unmarshal(res.env.Result, &out) != nil {
		return "", &orcaTurnError{Code: orcaCodeBotRefused, Detail: "无法查询 Orca Bot Home 会话，请先在 Orca 打开该 Bot，或明确说“新开会话”"}
	}
	var home string
	for _, chat := range out.Chats {
		if !chat.Home || chat.Closed {
			continue
		}
		norm := normalizeOrcaBotChatID(chat.ID)
		if home != "" || norm == "" {
			return "", &orcaTurnError{Code: orcaCodeBotRefused, Detail: "无法唯一确定 Orca Bot Home 会话，请在 Orca 核对或明确说“新开会话”"}
		}
		home = norm
	}
	if home == "" {
		return "", &orcaTurnError{Code: orcaCodeBotRefused, Detail: "未找到可用的 Orca Bot Home，请先在 Orca 打开该 Bot，或明确说“新开会话”"}
	}
	return home, nil
}

// forwardRunnerBot sends one turn to a local Orca Bot using a 3-state session
// policy:
//   - non-empty resumeChatID: strictly target that chat (lossless reopen on
//     closed tabs, fail-closed on missing chats);
//   - empty resumeChatID + newSession=true: explicitly open `--chat new`;
//   - empty resumeChatID + newSession=false: reuse the Bot's sole open Home
//     chat so existing context and `orca bot create --offer` work out of the box.
func (f *orcaForwarder) forwardRunnerBot(
	ctx context.Context,
	botID, sessionTitle, resumeChatID string,
	newSession bool,
	text string,
	emit func(agentProgress),
) (string, string, error) {
	ctx, cancel := applyTimeout(ctx, f.timeout)
	defer cancel()

	if _, err := f.lookupLocalBot(ctx, botID); err != nil {
		return "", "", err
	}
	terminal, err := f.botMailbox(ctx)
	if err != nil {
		return "", "", err
	}

	chat := "new"
	explicitResume := false
	pinnedExisting := false
	if norm := normalizeOrcaBotChatID(resumeChatID); norm != "" {
		chat = norm
		explicitResume = true
		pinnedExisting = true
	} else if !newSession {
		homeID, homeErr := f.resolveBotHomeChatID(ctx, botID)
		if homeErr != nil {
			return "", "", homeErr
		}
		chat = homeID
		pinnedExisting = true
	}

	subject := sanitizeOrcaBotText(sessionTitle, runnerOrcaBotSubjectMax)
	// Strip leading '-' so Orca's CLI parser cannot misread --subject's value as a flag (e.g. "--help" / "--json").
	subject = strings.TrimSpace(strings.TrimLeft(subject, "-"))
	if subject == "" {
		subject = "小钉任务"
	}

	requestID, admittedChat, err := f.sendRunnerBot(ctx, terminal, botID, chat, subject, text)
	if explicitResume && errors.Is(err, errOrcaSessionMissing) {
		// Never silently open a brand-new chat and lose context; try lossless reopen first.
		if f.reopenBotChat(ctx, botID, chat) {
			requestID, admittedChat, err = f.sendRunnerBot(ctx, terminal, botID, chat, subject, text)
		}
		if errors.Is(err, errOrcaSessionMissing) {
			return "", "", &orcaTurnError{Code: orcaCodeBotChatClosed, Detail: "原 Orca Bot 会话已关闭或不存在，本轮未发送"}
		}
	}
	if errors.Is(err, errOrcaSessionMissing) {
		return "", "", &orcaTurnError{Code: orcaCodeBotChatClosed, Detail: "原 Orca Bot 会话不接受消息，本轮未发送"}
	}
	if err != nil {
		return "", "", err
	}

	actualChat := chat
	if admittedChat != "" {
		if pinnedExisting && admittedChat != chat {
			return "", "", &orcaTurnError{Code: orcaCodeResultUnknown, Submitted: true, Detail: "Orca Bot 投递会话标识不一致，本轮结果待确认"}
		}
		actualChat = admittedChat
	}

	reply, session, err := f.waitRunnerBot(ctx, terminal, botID, requestID, actualChat, emit)
	if session != "" && (actualChat == "" || actualChat == "new") {
		actualChat = session
	}
	if err != nil {
		return "", actualChat, err
	}
	return reply, actualChat, nil
}

func (f *orcaForwarder) reopenBotChat(ctx context.Context, botID, chatID string) bool {
	callCtx, cancel := context.WithTimeout(ctx, orcaShortCallTimeout)
	defer cancel()
	res := f.call(callCtx, []string{"bot", "chats", "open", chatID, "--bot", botID})
	return res.runErr == nil && res.parsed && res.env.OK
}

func (f *orcaForwarder) sendRunnerBot(ctx context.Context, terminal, botID, chat, subject, text string) (string, string, error) {
	if ctx.Err() != nil {
		if errors.Is(ctx.Err(), context.Canceled) {
			return "", "", context.Canceled
		}
		return "", "", &orcaTurnError{Code: orcaCodeBotRefused, Detail: "Orca Bot 发送前已超时，本轮未发送"}
	}
	args := []string{
		"orchestration", "send",
		"--to", "bot:" + botID,
		"--from", terminal,
		"--chat", chat,
		"--type", "question",
		"--subject", subject,
		"--body-file", "-",
		"--full",
	}
	sendOnce := func(extra ...string) orcaCallResult {
		callCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), orcaShortCallTimeout)
		defer cancel()
		return f.callWithInput(callCtx, append(append([]string(nil), args...), extra...), strings.NewReader(text))
	}
	res := sendOnce()
	if !res.parsed && res.runErr != nil && isExecNotFound(res.runErr) {
		return "", "", &orcaTurnError{Code: orcaCodeUnavailable, Detail: "找不到 Orca CLI，本轮未发送"}
	}
	if res.parsed && !res.env.OK {
		code := res.errorCode()
		msg := res.errorMessage()
		if retryID := orcaRetryRequestID(res.env.Error); retryID != "" && orcaSendOutcomeUnknownCodes[code] {
			replay := sendOnce("--retry-request", retryID)
			if !replay.parsed || !replay.env.OK {
				return "", "", &orcaTurnError{Code: orcaCodeResultUnknown, Submitted: true, Detail: "Orca Bot 发送结果未知，回放仍未确认，未自动重发"}
			}
			res = replay
		} else {
			if code == "bot_chat_not_found" ||
				(code == "runtime_error" && strings.Contains(msg, " has no chat "+chat+", so pick one that `orca bot chats")) ||
				strings.HasPrefix(msg, "Agent session "+chat+" has ended: its chat was closed. No message was sent.") ||
				strings.Contains(msg, "chat was closed") {
				return "", "", errOrcaSessionMissing
			}
			switch code {
			case "bots_disabled":
				return "", "", &orcaTurnError{Code: orcaCodeBotsDisabled, Detail: "本机 Orca 尚未开启 Bots，本轮未发送"}
			case "bot_not_found":
				return "", "", &orcaTurnError{Code: orcaCodeBotNotFound, Detail: "本机未找到目标 Orca Bot，本轮未发送"}
			case "bot_paused":
				return "", "", &orcaTurnError{Code: orcaCodeBotPaused, Detail: "目标 Orca Bot 已暂停，本轮未发送"}
			case "no_active_sender_terminal", "terminal_handle_stale":
				return "", "", &orcaTurnError{Code: orcaCodeBotRefused, Detail: "Orca Bot 收件终端不可用，本轮未发送"}
			}
			var data struct {
				EffectsApplied *bool `json:"effectsApplied"`
			}
			_ = json.Unmarshal(res.env.Error.Data, &data)
			if data.EffectsApplied != nil && !*data.EffectsApplied {
				return "", "", &orcaTurnError{Code: orcaCodeBotRefused, Detail: "Orca Bot 拒绝了本轮消息，未发送"}
			}
			return "", "", &orcaTurnError{Code: orcaCodeResultUnknown, Submitted: true, Detail: "Orca Bot 发送结果未知，未自动重发"}
		}
	}
	var receipt struct {
		Message struct {
			ID string `json:"id"`
			To string `json:"to_handle"`
		} `json:"message"`
	}
	if res.runErr != nil || !res.parsed || !res.env.OK || json.Unmarshal(res.env.Result, &receipt) != nil ||
		strings.TrimSpace(receipt.Message.ID) == "" {
		return "", "", &orcaTurnError{Code: orcaCodeResultUnknown, Submitted: true, Detail: "Orca Bot 发送结果未知，未自动重发"}
	}
	session := ""
	if rawSession, ok := strings.CutPrefix(receipt.Message.To, orcaSessionAddressPrefix); ok {
		session = normalizeOrcaBotChatID(rawSession)
	}
	return strings.TrimSpace(receipt.Message.ID), session, nil
}

type orcaBotAnswer struct {
	msgID    string
	sequence int64
	reply    string
	session  string
	unusable bool
}

type orcaBotInboxResult struct {
	hasAnswer      bool
	answer         orcaBotAnswer
	hasNotice      bool
	noticeSequence int64
	noticeCode     string
	noticeSession  string
	noticeDetail   string
}

func classifyOrcaBotNotice(body string) (code, detail string, terminal bool) {
	text := strings.TrimSpace(body)
	if text == "" {
		return "", "", false
	}
	lower := strings.ToLower(text)
	// Orca `failed-continues` means the bot will automatically continue after a
	// usage-limit reset; keep waiting instead of declaring failure.
	if strings.Contains(lower, "continues on its own when the limit resets") {
		return "", "", false
	}
	switch {
	case strings.Contains(lower, "was paused before"):
		return orcaCodeBotPaused, "目标 Orca Bot 在处理前已暂停", true
	case strings.Contains(lower, "chat was deleted before"), strings.Contains(lower, "started a new chat before"):
		return orcaCodeBotChatClosed, "原 Orca Bot 会话已关闭或重建，未返回结果", true
	case strings.Contains(lower, "turn failed"),
		strings.Contains(lower, "ended its turn without answering"),
		strings.Contains(lower, "removed your"),
		strings.Contains(lower, "was deleted before"),
		strings.Contains(lower, "unpaired its computer"):
		return orcaCodeBotTurnFailed, "Orca Bot 本轮未能完成或已中断，未返回结果", true
	default:
		return "", "", false
	}
}

// checkBotInboxOnce scans the shared mailbox terminal (`ORDER BY sequence DESC`
// in Orca) and extracts the newest `botAnswer` for requestID as well as any
// host-authored failure/drop notice for the same thread.
func (f *orcaForwarder) checkBotInboxOnce(ctx context.Context, terminal, requestID, chat string) (orcaBotInboxResult, bool) {
	callCtx, cancel := context.WithTimeout(ctx, orcaShortCallTimeout)
	defer cancel()
	args := []string{"orchestration", "inbox", "--terminal", terminal, "--full", "--limit", strconv.Itoa(orcaBotInboxLimit)}
	res := f.call(callCtx, args)
	var inbox struct {
		Messages []struct {
			ID       string  `json:"id"`
			Sequence int64   `json:"sequence"`
			Type     string  `json:"type"`
			ThreadID string  `json:"thread_id"`
			From     string  `json:"from_handle"`
			Payload  string  `json:"payload"`
			Body     *string `json:"body"`
		} `json:"messages"`
	}
	if res.runErr != nil || !res.parsed || !res.env.OK || json.Unmarshal(res.env.Result, &inbox) != nil || inbox.Messages == nil {
		return orcaBotInboxResult{}, false
	}
	var out orcaBotInboxResult
	for _, row := range inbox.Messages {
		rawSession, ok := strings.CutPrefix(row.From, orcaSessionAddressPrefix)
		session := normalizeOrcaBotChatID(rawSession)
		if row.Type != "status" || row.ThreadID != requestID || !ok || session == "" || (chat != "" && chat != "new" && chat != session) {
			continue
		}
		var payload struct {
			RequestID string                     `json:"requestId"`
			BotAnswer map[string]json.RawMessage `json:"botAnswer"`
		}
		if json.Unmarshal([]byte(row.Payload), &payload) == nil && payload.RequestID == requestID && payload.BotAnswer != nil {
			cand := orcaBotAnswer{
				msgID:    strings.TrimSpace(row.ID),
				sequence: row.Sequence,
				session:  session,
			}
			if row.Body == nil {
				cand.unusable = true
			} else {
				cand.reply = *row.Body
				if strings.TrimSpace(cand.reply) == "" {
					cand.reply = "（Orca Bot 无文本输出）"
				}
			}
			// Real Orca returns rows in sequence DESC order (newest first). Pick the
			// strictly highest sequence; if sequences are absent/equal, keep the first
			// (newest in DESC order).
			if !out.hasAnswer || (cand.sequence > 0 && cand.sequence > out.answer.sequence) {
				out.hasAnswer = true
				out.answer = cand
			}
			continue
		}
		if row.Body != nil {
			if code, detail, isTerminal := classifyOrcaBotNotice(*row.Body); isTerminal {
				if !out.hasNotice || (row.Sequence > 0 && row.Sequence > out.noticeSequence) {
					out.hasNotice = true
					out.noticeSequence = row.Sequence
					out.noticeCode = code
					out.noticeSession = session
					out.noticeDetail = detail
				}
			}
		}
	}
	return out, true
}

type botChatObsKind string

const (
	botChatObsUnknown           botChatObsKind = ""
	botChatObsWorking           botChatObsKind = "working"
	botChatObsWaitingPermission botChatObsKind = "waiting_permission"
	botChatObsWaitingInput      botChatObsKind = "waiting_input"
	botChatObsWaitingUnknown    botChatObsKind = "waiting"
	botChatObsDone              botChatObsKind = "done"
	botChatObsSettledNonSuccess botChatObsKind = "settled_non_success"
)

func (k botChatObsKind) isActive() bool {
	switch k {
	case botChatObsWorking, botChatObsWaitingPermission, botChatObsWaitingInput, botChatObsWaitingUnknown:
		return true
	default:
		return false
	}
}

func (f *orcaForwarder) probeBotChatRead(ctx context.Context, chatID string) botChatObsKind {
	if chatID == "" || chatID == "new" {
		return botChatObsUnknown
	}
	callCtx, cancel := context.WithTimeout(ctx, orcaBotDiscoverTimeout)
	defer cancel()
	res := f.call(callCtx, []string{"agent", "read", orcaSessionAddressPrefix + chatID, "--limit", "20"})
	if res.runErr != nil || !res.parsed || !res.env.OK {
		return botChatObsUnknown
	}
	var out struct {
		State   string `json:"state"`
		Entries []struct {
			Kind    string `json:"kind"`
			Pending bool   `json:"pending"`
		} `json:"entries"`
	}
	if json.Unmarshal(res.env.Result, &out) != nil {
		return botChatObsUnknown
	}
	pendingQuestion := false
	for _, entry := range out.Entries {
		if !entry.Pending {
			continue
		}
		switch strings.ToLower(strings.TrimSpace(entry.Kind)) {
		case "approval":
			return botChatObsWaitingPermission
		case "question":
			pendingQuestion = true
		}
	}
	if pendingQuestion {
		return botChatObsWaitingInput
	}
	switch strings.ToLower(strings.TrimSpace(out.State)) {
	case "working":
		return botChatObsWorking
	case "done":
		return botChatObsDone
	case "":
		// Missing state alone is inconclusive. Only a trailing error is
		// evidence of a stop; older errors may belong to previous turns.
		if n := len(out.Entries); n > 0 && strings.EqualFold(strings.TrimSpace(out.Entries[n-1].Kind), "error") {
			return botChatObsSettledNonSuccess
		}
	}
	return botChatObsUnknown
}

func (f *orcaForwarder) probeBotChatShow(ctx context.Context, chatID string) (state string, hasPlaces bool, ok bool) {
	if chatID == "" || chatID == "new" {
		return "", false, false
	}
	callCtx, cancel := context.WithTimeout(ctx, orcaBotDiscoverTimeout)
	defer cancel()
	res := f.call(callCtx, []string{"agent", "show", orcaSessionAddressPrefix + chatID})
	if res.runErr != nil || !res.parsed || !res.env.OK {
		return "", false, false
	}
	var out struct {
		Places []struct {
			State string `json:"state"`
		} `json:"places"`
	}
	if json.Unmarshal(res.env.Result, &out) != nil {
		return "", false, false
	}
	if len(out.Places) == 0 {
		return "", false, true
	}
	for _, place := range out.Places {
		st := strings.ToLower(strings.TrimSpace(place.State))
		if st == "blocked" || st == "waiting" {
			return st, true, true
		}
	}
	for _, place := range out.Places {
		if strings.ToLower(strings.TrimSpace(place.State)) == "working" {
			return "working", true, true
		}
	}
	return strings.ToLower(strings.TrimSpace(out.Places[0].State)), true, true
}

// Only agent read can confirm success. agent show also reports done after
// failures and cancellations, so use it only to detect ongoing work.
func (f *orcaForwarder) probeBotChatObservation(ctx context.Context, chatID string) botChatObsKind {
	obs := f.probeBotChatRead(ctx, chatID)
	if obs.isActive() {
		return obs
	}
	showState, _, showOK := f.probeBotChatShow(ctx, chatID)
	if showOK {
		switch showState {
		case "working":
			return botChatObsWorking
		case "blocked", "waiting":
			// Without a confirmed pending approval or question entry from `agent read`,
			// report an unknown waiting state instead of fabricating permission approval.
			return botChatObsWaitingUnknown
		}
	}
	return obs
}

func sameBotAnswer(a, b orcaBotAnswer) bool {
	if a.msgID != "" || b.msgID != "" {
		return a.msgID == b.msgID && a.sequence == b.sequence
	}
	return a.sequence == b.sequence && a.reply == b.reply && a.unusable == b.unusable
}

func (f *orcaForwarder) waitRunnerBot(
	ctx context.Context,
	terminal, botID, requestID, chat string,
	emit func(agentProgress),
) (string, string, error) {
	poll := time.NewTicker(orcaBotRoutePollInterval)
	defer poll.Stop()

	lastPhase := ""
	emitPhase := func(phase, msg string) {
		if emit == nil || phase == "" || phase == lastPhase {
			return
		}
		emit(agentProgress{Kind: "orca_phase", Status: phase, Text: msg})
		lastPhase = phase
	}

	var (
		transientErrors      = 0
		finalReadErrors      = 0
		polls                = 0
		sawActive            = false
		settledNoAnswerCount = 0
		waitKind             = "" // "" | "permission" | "input" | "unknown"

		hasAnswer              = false
		latestAnswer           orcaBotAnswer
		doneSettleChecks       = 0
		nonSuccessSettleChecks = 0
		unknownObsChecks       = 0
	)

	stopOrTimeout := func() error {
		if errors.Is(ctx.Err(), context.Canceled) {
			return &orcaTurnError{
				Code:      orcaCodeWaitCancelled,
				Submitted: true,
				Detail:    "已停止等待，但本轮任务已提交给 Orca Bot，本机可能仍在继续执行，请在 Orca 中确认或手动停止",
			}
		}
		switch waitKind {
		case "permission":
			return &orcaTurnError{Code: orcaCodePermissionPending, Submitted: true, Detail: "Orca Bot 正在等待桌面确认授权，本轮结果待确认"}
		case "input":
			return &orcaTurnError{Code: orcaCodeResultUnknown, Submitted: true, Detail: "Orca Bot 正在等待你在 Orca 原会话补充输入，本轮结果待确认，未自动重发"}
		case "unknown":
			return &orcaTurnError{Code: orcaCodeResultUnknown, Submitted: true, Detail: "Orca Bot 正在等待人工处理，本轮结果待确认，未自动重发"}
		default:
			return &orcaTurnError{Code: orcaCodeResultUnknown, Submitted: true, Detail: "等待 Orca Bot 最终回复超时，本轮结果待确认，未自动重发"}
		}
	}

	applyObservation := func(obs botChatObsKind) {
		switch obs {
		case botChatObsWaitingPermission:
			sawActive = true
			settledNoAnswerCount = 0
			waitKind = "permission"
			emitPhase("waiting_permission", "请到 Orca 原会话确认授权，Bot 正在等待。")
		case botChatObsWaitingInput:
			sawActive = true
			settledNoAnswerCount = 0
			waitKind = "input"
			emitPhase("waiting_input", "Orca Bot 正在等待你在 Orca 原会话补充输入或回答问题。")
		case botChatObsWaitingUnknown:
			sawActive = true
			settledNoAnswerCount = 0
			waitKind = "unknown"
			emitPhase("waiting", "Orca Bot 当前正在等待处理，请到 Orca 原会话查看。")
		case botChatObsWorking:
			sawActive = true
			settledNoAnswerCount = 0
			waitKind = ""
			emitPhase("running", "Orca Bot 正在处理本轮任务。")
		default:
			waitKind = ""
		}
	}

	observeAnswer := func(ans orcaBotAnswer) bool {
		if hasAnswer && (ans.sequence < latestAnswer.sequence || sameBotAnswer(latestAnswer, ans)) {
			return false
		}
		if chat == "" || chat == "new" {
			chat = ans.session
		}
		hasAnswer = true
		latestAnswer = ans
		finalReadErrors = 0
		doneSettleChecks = 0
		nonSuccessSettleChecks = 0
		unknownObsChecks = 0
		return true
	}

	finishAnswer := func(ans orcaBotAnswer) (string, string, error) {
		if ans.unusable {
			return "", ans.session, &orcaTurnError{Code: orcaCodeReplyUnreadable, Submitted: true, Detail: "无法读取 Orca Bot 回复"}
		}
		return ans.reply, ans.session, nil
	}

	for ctx.Err() == nil {
		res, ok := f.checkBotInboxOnce(ctx, terminal, requestID, chat)
		if !ok {
			if ctx.Err() != nil {
				return "", chat, stopOrTimeout()
			}
			transientErrors++
			if transientErrors > orcaBotTransientMaxRetries {
				return "", chat, &orcaTurnError{Code: orcaCodeResultUnknown, Submitted: true, Detail: "无法读取 Orca Bot 收件箱，本轮结果待确认，未自动重发"}
			}
		} else {
			transientErrors = 0
			if res.hasAnswer {
				observeAnswer(res.answer)
			}
			if res.hasNotice && (!hasAnswer || (res.noticeSequence > 0 && res.noticeSequence > latestAnswer.sequence)) {
				// Confirm with one immediate final inbox read in case a newer botAnswer landed simultaneously.
				finalRes, finalOK := f.checkBotInboxOnce(ctx, terminal, requestID, chat)
				if !finalOK || !finalRes.hasAnswer || (res.noticeSequence > 0 && finalRes.answer.sequence <= res.noticeSequence) ||
					!observeAnswer(finalRes.answer) {
					noticeChat := chat
					if noticeChat == "" || noticeChat == "new" {
						noticeChat = res.noticeSession
					}
					return "", noticeChat, &orcaTurnError{Code: res.noticeCode, Submitted: true, Detail: res.noticeDetail}
				}
			}
		}

		polls++
		if hasAnswer {
			// Orca allows multiple `orchestration reply` calls on one question/handoff
			// (e.g. an initial ack followed by the final report). Success completion
			// REQUIRES credible terminal success evidence (`obs == botChatObsDone`)
			// plus a verified final confirmation inbox read. Non-success settlement,
			// persistent unknown state, or failed final inbox reads must NEVER deliver
			// a cached reply as completed.
			obs := f.probeBotChatObservation(ctx, chat)
			if ctx.Err() != nil {
				return "", chat, stopOrTimeout()
			}
			applyObservation(obs)
			switch {
			case obs.isActive():
				doneSettleChecks = 0
				nonSuccessSettleChecks = 0
				unknownObsChecks = 0
			case obs == botChatObsDone:
				nonSuccessSettleChecks = 0
				unknownObsChecks = 0
				doneSettleChecks++
				if doneSettleChecks >= orcaBotAnswerSettleChecks {
					finalRes, finalOK := f.checkBotInboxOnce(ctx, terminal, requestID, chat)
					if finalOK && finalRes.hasNotice && (finalRes.noticeSequence == 0 || finalRes.noticeSequence > latestAnswer.sequence) &&
						(!finalRes.hasAnswer || finalRes.answer.sequence <= finalRes.noticeSequence) {
						return "", finalRes.noticeSession, &orcaTurnError{Code: finalRes.noticeCode, Submitted: true, Detail: finalRes.noticeDetail}
					}
					// An empty or stale mailbox page does not confirm the cached answer.
					// Ordinary successful polls cannot reset the final-read retry budget.
					if !finalOK || !finalRes.hasAnswer || finalRes.answer.sequence < latestAnswer.sequence {
						if ctx.Err() != nil {
							return "", chat, stopOrTimeout()
						}
						finalReadErrors++
						if finalReadErrors > orcaBotTransientMaxRetries {
							return "", chat, &orcaTurnError{Code: orcaCodeResultUnknown, Submitted: true, Detail: "最终复核 Orca Bot 收件箱失败，已收到的回信无法确认为最终结果，请在 Orca 中查看"}
						}
						break
					}
					if sameBotAnswer(latestAnswer, finalRes.answer) {
						return finishAnswer(finalRes.answer)
					}
					observeAnswer(finalRes.answer)
				}
			case obs == botChatObsSettledNonSuccess:
				doneSettleChecks = 0
				unknownObsChecks = 0
				nonSuccessSettleChecks++
				if nonSuccessSettleChecks >= orcaBotAnswerSettleChecks {
					if finalRes, finalOK := f.checkBotInboxOnce(ctx, terminal, requestID, chat); finalOK {
						if finalRes.hasNotice && (finalRes.noticeSequence == 0 || finalRes.noticeSequence > latestAnswer.sequence) {
							return "", chat, &orcaTurnError{Code: finalRes.noticeCode, Submitted: true, Detail: finalRes.noticeDetail}
						}
						if finalRes.hasAnswer && observeAnswer(finalRes.answer) {
							break
						}
					}
					return "", chat, &orcaTurnError{Code: orcaCodeBotTurnFailed, Submitted: true, Detail: "Orca Bot 本轮非正常结束或已中断，已收到的回信无法确认为最终结果，请在 Orca 中查看"}
				}
			default: // botChatObsUnknown
				doneSettleChecks = 0
				nonSuccessSettleChecks = 0
				unknownObsChecks++
				if unknownObsChecks >= orcaBotUnknownObsMaxChecks {
					return "", chat, &orcaTurnError{Code: orcaCodeResultUnknown, Submitted: true, Detail: "已收到 Orca Bot 回信，但无法确认本轮是否已最终完成，请在 Orca 中查看"}
				}
			}
		} else if polls == 2 || (orcaBotHealthCheckEvery > 0 && polls%orcaBotHealthCheckEvery == 0) {
			obs := f.probeBotChatObservation(ctx, chat)
			if ctx.Err() != nil {
				return "", chat, stopOrTimeout()
			}
			applyObservation(obs)
			if obs == botChatObsDone || obs == botChatObsSettledNonSuccess {
				if sawActive || (obs == botChatObsSettledNonSuccess && polls >= 2) {
					settledNoAnswerCount++
					if settledNoAnswerCount >= orcaBotDoneGraceChecks {
						finalRes, finalOK := f.checkBotInboxOnce(ctx, terminal, requestID, chat)
						if !finalOK {
							if obs == botChatObsSettledNonSuccess {
								return "", chat, &orcaTurnError{Code: orcaCodeBotTurnFailed, Submitted: true, Detail: "Orca Bot 本轮任务已中断或失败，未返回结果"}
							}
							return "", chat, &orcaTurnError{Code: orcaCodeResultUnknown, Submitted: true, Detail: "最终复核 Orca Bot 收件箱失败，本轮结果待确认，请在 Orca 中查看"}
						}
						if finalRes.hasNotice && (!finalRes.hasAnswer || (finalRes.noticeSequence > 0 && finalRes.noticeSequence >= finalRes.answer.sequence)) {
							return "", chat, &orcaTurnError{Code: finalRes.noticeCode, Submitted: true, Detail: finalRes.noticeDetail}
						}
						if obs == botChatObsSettledNonSuccess {
							return "", chat, &orcaTurnError{Code: orcaCodeBotTurnFailed, Submitted: true, Detail: "Orca Bot 本轮任务已中断或失败，未返回结果"}
						}
						if !finalRes.hasAnswer {
							return "", chat, &orcaTurnError{Code: orcaCodeReplyUnreadable, Submitted: true, Detail: "Orca Bot 已结束本轮但暂未收到回信，请在 Orca 中查看"}
						}
						// A first reply arriving during the grace check may itself be an ack.
						observeAnswer(finalRes.answer)
					}
				}
			}
		}

		select {
		case <-ctx.Done():
			return "", chat, stopOrTimeout()
		case <-poll.C:
		}
	}
	return "", chat, stopOrTimeout()
}

func isRunnerExtraFieldUnsupportedErr(err error) bool {
	if err == nil {
		return false
	}
	code := runnerErrorCode(err)
	if code != "" && code != runnerErrInvalidArgument {
		return false
	}
	// Some older gateways return plain schema errors without an RPC code.
	// A transient error such as "too many concurrent operations" must not
	// disable Bot support for the rest of the worker's lifetime.
	msg := strings.ToLower(err.Error())
	if strings.Contains(msg, runnerOpELOrcaBotV1) || strings.Contains(msg, runnerCapOrcaBots) {
		return code == runnerErrInvalidArgument || strings.Contains(msg, "unsupported") || strings.Contains(msg, "unknown")
	}
	return (strings.Contains(msg, "botsjson") || strings.Contains(msg, "operations")) &&
		(strings.Contains(msg, "unknown field") || strings.Contains(msg, "additional properties") ||
			strings.Contains(msg, "unexpected parameter") || strings.Contains(msg, "unsupported field"))
}

func isRunnerBotsJSONUnsupportedErr(err error) bool {
	return isRunnerExtraFieldUnsupportedErr(err)
}
