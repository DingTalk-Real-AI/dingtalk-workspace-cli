// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package helpers

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/auth"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/spf13/cobra"
)

// Paseo CLI contract: status and provider ls discover the local daemon and provider.
// workspace create --background binds a local directory; run starts a new agent.
// send appends to an inspected agent. Both commands return JSON receipts without waiting.
// logs -f previews the turn; wait and a full logs snapshot establish the result.
// stop and delete require a positive count and the target agent ID in the receipt.
const (
	paseoOverrideMessage       = "Paseo 只支持官方 CLI，请移除 --agent-cmd 和 DWS_AGENT_CMD"
	paseoCodeResultUnknown     = "paseo_result_unknown"
	paseoCodePermissionPending = "paseo_permission_pending"
	paseoCodeTurnFailed        = "paseo_turn_failed"
	paseoCodeCheckTimeout      = "paseo_check_timeout"
)

type paseoTurnError struct {
	Code  string
	Cause error
}

func (e *paseoTurnError) Unwrap() error { return e.Cause }
func (e *paseoTurnError) Error() string {
	switch e.Code {
	case paseoCodePermissionPending:
		return "任务等待授权，请到 Paseo 处理审批，勿重复提交。"
	case paseoCodeTurnFailed:
		return "本轮任务执行失败。"
	case paseoCodeCheckTimeout:
		return "Paseo 会话检查超时，本轮未发送。如有先前任务，请先在 Paseo 中核实状态，勿重复提交。"
	default:
		return "本轮任务可能已提交，结果待确认。请先在 Paseo 中核实或手动停止，勿重复提交。"
	}
}

func (e *paseoTurnError) submitted() bool { return e.Code != paseoCodeCheckTimeout }

func paseoError(err error) *paseoTurnError {
	pe, _ := errors.AsType[*paseoTurnError](err)
	return pe
}

func paseoPreSendError(err error) error {
	if errors.Is(err, context.DeadlineExceeded) {
		return &paseoTurnError{Code: paseoCodeCheckTimeout, Cause: err}
	}
	return err
}

func paseoUnknown(cause error) error {
	return &paseoTurnError{Code: paseoCodeResultUnknown, Cause: cause}
}

func paseoOptions(cmd *cobra.Command) (connectAgentOptions, error) {
	flags := cmd.Flags()
	if flags.Changed("agent-cmd") || strings.TrimSpace(os.Getenv("DWS_AGENT_CMD")) != "" {
		return connectAgentOptions{}, apperrors.NewValidation(paseoOverrideMessage)
	}
	if flags.Changed("agent-permission-mode") || flags.Changed("agent-approval-mode") || flags.Changed("yolo") || strings.TrimSpace(os.Getenv("DWS_AGENT_PERMISSION_MODE")) != "" || strings.TrimSpace(os.Getenv("DWS_AGENT_APPROVAL_MODE")) != "" {
		return connectAgentOptions{}, apperrors.NewValidation("权限由 Paseo 管理，请移除 --agent-permission-mode、--agent-approval-mode、--yolo 和环境变量 DWS_AGENT_PERMISSION_MODE、DWS_AGENT_APPROVAL_MODE")
	}
	opts := readConnectAgentOptions(cmd, false)
	_, err := parsePaseoModel(opts.Model)
	return opts, err
}

type paseoModel struct{ provider, model, thinking string }

func parsePaseoModel(raw string) (paseoModel, error) {
	if raw == "" {
		return paseoModel{}, nil
	}
	base, thinking, hasThinking := strings.Cut(raw, "#")
	provider, model, hasModel := strings.Cut(base, "/")
	if provider == "" || hasModel && model == "" || hasThinking && (thinking == "" || strings.ContainsAny(thinking, "#/")) ||
		strings.HasPrefix(provider, "-") || strings.HasPrefix(model, "-") || strings.HasPrefix(thinking, "-") || strings.ContainsAny(raw, " \t\r\n") {
		return paseoModel{}, apperrors.NewValidation("Paseo 的 --agent-model 格式为 provider[/model][#thinking]")
	}
	return paseoModel{provider, model, thinking}, nil
}

func paseoSubprocessEnv() []string {
	env := []string{"DWS_DUMP_RAW=0"}
	for _, v := range os.Environ() {
		k, _, _ := strings.Cut(v, "=")
		k = strings.ToUpper(k)
		if strings.HasPrefix(k, "DWS_") {
			continue
		}
		switch k {
		case "PASEO_AGENT_ID", "PASEO_WORKSPACE_ID", "PASEO_SERVER_ID", "PASEO_CALLER_AGENT_ID", "PASEO_HOST":
			continue
		}
		env = append(env, v)
	}
	return env
}

type paseoForwarder struct {
	paseoModel
	bin, dir, scope, workspaceDir string
	timeout                       time.Duration
	memory                        bool
	preflightMu                   sync.Mutex
	sessions                      *convSessions
	locks                         runnerKeyLocks
	blocked                       sync.Map // agent IDs whose stop was not confirmed
}

func newPaseoForwarder(bin string, timeout time.Duration, opts connectAgentOptions, scope string) (forwarder, error) {
	model, err := parsePaseoModel(opts.Model)
	if err != nil {
		return nil, err
	}
	dir := opts.WorkDir
	if dir == "" {
		dir = connectWorkDir()
	}
	dir, err = filepath.Abs(dir)
	info, statErr := os.Stat(dir)
	if err != nil || statErr != nil || !info.IsDir() {
		return nil, apperrors.NewValidation("Paseo 工作目录不可用")
	}
	return &paseoForwarder{bin: bin, dir: dir, scope: scope, paseoModel: model, timeout: timeout, memory: opts.Memory}, nil
}

func (f *paseoForwarder) label() string   { return "paseo:" + f.bin }
func (f *paseoForwarder) canStream() bool { return true }

var paseoCommand = exec.CommandContext

func (f *paseoForwarder) command(ctx context.Context, args ...string) *exec.Cmd {
	cmd := paseoCommand(ctx, f.bin, args...)
	cmd.Env = paseoSubprocessEnv()
	cmd.WaitDelay = 2 * time.Second
	return cmd
}

var (
	errPaseoMissingAgent     = errors.New("本机 Paseo 会话不存在")
	errPaseoMissingWorkspace = errors.New("本机 Paseo 工作区不存在")
)

func (f *paseoForwarder) call(ctx context.Context, result any, args ...string) error {
	if args[0] != "run" {
		args = append(args, "--json")
	}
	cmd := f.command(ctx, args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		var failure struct{ Error struct{ Code string } }
		if json.Unmarshal(stderr.Bytes(), &failure) == nil {
			switch failure.Error.Code {
			case "WORKSPACE_NOT_FOUND":
				return errPaseoMissingWorkspace
			case "AGENT_NOT_FOUND":
				return errPaseoMissingAgent
			}
		}
		return fmt.Errorf("调用 paseo %s 失败", args[0])
	}
	if json.Unmarshal(out, result) != nil {
		return fmt.Errorf("命令 paseo %s 返回格式异常", args[0])
	}
	return nil
}

func (f *paseoForwarder) preflight(parent context.Context) error {
	f.preflightMu.Lock()
	defer f.preflightMu.Unlock()
	if f.workspaceDir != "" {
		return nil
	}

	ctx, cancel := context.WithTimeout(parent, 15*time.Second)
	defer cancel()
	type providerStatus struct {
		Provider  string
		Available bool
	}
	var status struct {
		ConnectedDaemon, ServerID string
		Providers                 []providerStatus
	}
	if f.call(ctx, &status, "status") != nil || status.ConnectedDaemon != "reachable" {
		return errors.New("无法连接本机 Paseo，请启动 daemon 并检查 paseo status --json")
	}
	var providers []struct{ Provider, Status, Enabled string }
	if err := f.call(ctx, &providers, "provider", "ls"); err != nil {
		if errors.Is(parent.Err(), context.Canceled) {
			return parent.Err()
		}
		return errors.New("无法获取本机 Paseo provider 列表，请检查 paseo provider ls --json")
	}
	var available []string
	for _, p := range providers {
		if p.Provider == "" || p.Status != "available" || p.Enabled != "Enabled" {
			continue
		}
		if len(status.Providers) > 0 && !slices.ContainsFunc(status.Providers, func(s providerStatus) bool {
			return s.Provider == p.Provider && s.Available
		}) {
			continue
		}
		available = append(available, p.Provider)
	}
	switch {
	case len(available) == 0 || f.provider != "" && !slices.Contains(available, f.provider):
		return errors.New("paseo_provider_unavailable：请用 paseo provider ls 检查所选 provider 是否已启用且可用")
	case f.provider == "" && len(available) > 1:
		return fmt.Errorf("paseo_provider_ambiguous：请用 --agent-model 指定 provider（%s）", strings.Join(available, ", "))
	case f.provider == "":
		f.provider = available[0]
	}
	key := runnerScopeHash(status.ServerID + "\x00" + os.Getenv("PASEO_HOME") + "\x00" + f.dir)
	f.workspaceDir = filepath.Dir(connectSessionStorePath("paseo-" + key))
	if f.memory {
		var path string
		if f.scope != "" {
			dir := filepath.Dir(connectSessionStorePath(f.scope))
			path = filepath.Join(dir, runnerScopeHash(key+"\x00"+f.provider), "paseo-sessions.json")
		}
		f.sessions = newConvSessions(path)
	}
	return nil
}

// Share a background workspace across bindings, including concurrent CLI processes.
// A stale receipt must not evict another caller's freshly recreated workspace.
func (f *paseoForwarder) workspace(ctx context.Context, stale string) (string, error) {
	lock, err := auth.AcquireDualLock(ctx, f.workspaceDir)
	if err != nil {
		return "", errors.New("本机 Paseo 工作区缓存锁不可用")
	}
	defer lock.Release()
	path := filepath.Join(f.workspaceDir, "paseo-workspaces.json")
	if id := loadConvSessionMap(path)[f.dir]; id != "" && id != stale {
		return id, nil
	}
	var w struct{ WorkspaceID string }
	if f.call(ctx, &w, "workspace", "create", "--isolation", "local", "--path", f.dir, "--background", "--title", "dws-"+runnerScopeHash(f.dir)[:8]) != nil || w.WorkspaceID == "" {
		return "", errors.New("无法创建 Paseo 后台工作区")
	}
	saveConvSessionMap(path, map[string]string{f.dir: w.WorkspaceID})
	return w.WorkspaceID, nil
}

type paseoReceipt struct{ AgentID, Status string }

func (f *paseoForwarder) run(ctx context.Context, text string, images []string) (string, error) {
	args := []string{"run", "--json", "--no-wait", "--provider", f.provider, "--cwd", f.dir}
	if f.model != "" {
		args = append(args, "--model", f.model)
	}
	if f.thinking != "" {
		args = append(args, "--thinking", f.thinking)
	}
	args = append(args, images...)
	stale := ""
	for {
		ws, err := f.workspace(ctx, stale)
		if err != nil {
			return "", err
		}
		if ctx.Err() != nil {
			return "", paseoPreSendError(ctx.Err())
		}
		var r paseoReceipt
		submit, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		err = f.call(submit, &r, append(args, "--workspace", ws, "--", text)...)
		cancel()
		if errors.Is(err, errPaseoMissingWorkspace) {
			if stale != "" {
				return "", err
			}
			stale = ws
			continue
		}
		id, idErr := validateRunnerResumeSessionID(r.AgentID)
		if err != nil || idErr != nil || id == "" || id != r.AgentID || (r.Status != "running" && r.Status != "created") {
			return "", paseoUnknown(err)
		}
		return r.AgentID, nil
	}
}

func (f *paseoForwarder) send(ctx context.Context, id, text string, images []string) error {
	tmp, err := os.CreateTemp("", "dws-paseo-*")
	if err != nil {
		return errors.New("无法创建 Paseo 消息文件")
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.WriteString(text)
	if closeErr := tmp.Close(); err != nil || closeErr != nil {
		return errors.New("无法写入 Paseo 消息文件")
	}
	if ctx.Err() != nil {
		return paseoPreSendError(ctx.Err())
	}
	submit, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	var r paseoReceipt
	args := []string{"send", id, "--no-wait", "--behavior", "queue", "--prompt-file", tmp.Name()}
	// After dispatch even a lost receipt cannot safely undo a Runner resume.
	if turn, _ := runnerTurnFrom(ctx); turn.onSubmit != nil {
		turn.onSubmit()
	}
	if err = f.call(submit, &r, append(args, images...)...); err != nil || r.AgentID != id || r.Status == "" || r.Status == "error" {
		return paseoUnknown(err)
	}
	return nil
}

func (f *paseoForwarder) check(ctx context.Context, id string) error {
	var a struct {
		ID, Provider, Cwd, Status string
		Archived                  bool
		PendingPermissions        []json.RawMessage
	}
	if err := f.call(ctx, &a, "inspect", id); err != nil {
		return err
	}
	if a.ID != id {
		return errors.New("本机 Paseo 会话 ID 不匹配")
	}
	if a.Archived {
		return errPaseoMissingAgent
	}
	expected, e1 := os.Stat(f.dir)
	actual, e2 := os.Stat(a.Cwd)
	if e1 != nil || e2 != nil || !os.SameFile(expected, actual) || a.Provider != f.provider {
		return errors.New("本机 Paseo 工作目录或 provider 不匹配")
	}
	if (a.Status != "idle" && a.Status != "error") || len(a.PendingPermissions) > 0 {
		return errors.New("本机 Paseo 会话尚未空闲，请在 Paseo 中核实")
	}
	return nil
}

func (f *paseoForwarder) remove(ctx context.Context, id string) error {
	var d struct {
		DeletedCount int
		AgentIDs     []string
	}
	err := f.call(ctx, &d, "delete", id)
	if errors.Is(err, errPaseoMissingAgent) || (err == nil && d.DeletedCount > 0 && slices.Contains(d.AgentIDs, id)) {
		f.blocked.Delete(id)
		return nil
	}
	return errors.New("未能确认删除 Paseo 会话")
}

func (f *paseoForwarder) resetSession(conv string) {
	if f.sessions != nil {
		unlock, _ := f.locks.acquire(context.Background(), "conv:"+convSessionKey(conv))
		defer unlock()
		f.sessions.reset(conv)
	}
}

func (f *paseoForwarder) sessionID(conv string) string {
	id := runnerSessions(f, conv).currentID()
	if valid, err := validateRunnerResumeSessionID(id); err != nil || valid != id {
		f.sessions.reset(conv)
		return ""
	}
	return id
}

func (f *paseoForwarder) clearSession(ctx context.Context, conv string) error {
	unlock, err := f.locks.acquire(ctx, "conv:"+convSessionKey(conv))
	if err != nil {
		return err
	}
	defer unlock()
	id := f.sessionID(conv)
	if id == "" {
		return nil
	}
	release, err := f.locks.acquire(ctx, "agent:"+id)
	if err != nil {
		return err
	}
	defer release()
	if err = f.remove(ctx, id); err != nil {
		return err
	}
	f.sessions.reset(conv)
	return nil
}

func (f *paseoForwarder) wait(ctx context.Context, id string) error {
	seconds := "60"
	if _, runner := runnerTurnFrom(ctx); runner {
		seconds = "15"
	}
	for ctx.Err() == nil {
		var r paseoReceipt
		err := f.call(ctx, &r, "wait", id, "--timeout", seconds)
		if err != nil || r.AgentID != id {
			if ctx.Err() != nil {
				break
			}
			return paseoUnknown(err)
		}
		switch r.Status {
		case "timeout":
			continue
		case "idle":
			return nil
		case "permission":
			return &paseoTurnError{Code: paseoCodePermissionPending}
		case "error":
			return &paseoTurnError{Code: paseoCodeTurnFailed}
		default:
			return paseoUnknown(nil)
		}
	}
	stop, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	var s struct {
		StoppedCount int
		AgentIDs     []string
	}
	if f.call(stop, &s, "stop", id) == nil && s.StoppedCount > 0 && slices.Contains(s.AgentIDs, id) {
		return ctx.Err()
	}
	// The turn may have finished between wait cancellation and stop.
	if f.check(stop, id) != nil {
		f.blocked.Store(id, true)
	}
	return paseoUnknown(ctx.Err())
}

func (f *paseoForwarder) forward(ctx context.Context, conv, text string) (string, error) {
	return f.forwardProgress(ctx, conv, text, nil)
}
func (f *paseoForwarder) forwardWithAttachments(ctx context.Context, conv, text string, files []connectMediaAttachment) (string, error) {
	return f.forwardProgress(ctx, conv, text, agentProgressSink(ctx), files...)
}
func (f *paseoForwarder) forwardStream(ctx context.Context, conv, text string, delta func(string)) (string, error) {
	return f.forwardStreamWithAttachments(ctx, conv, text, nil, delta)
}
func (f *paseoForwarder) forwardStreamWithAttachments(ctx context.Context, conv, text string, files []connectMediaAttachment, delta func(string)) (string, error) {
	emit := agentProgressSink(ctx)
	if delta != nil {
		emit = func(p agentProgress) {
			if p.Kind == "answer" {
				delta(p.Text)
			} else if sink := agentProgressSink(ctx); sink != nil {
				sink(p)
			}
		}
	}
	return f.forwardProgress(ctx, conv, text, emit, files...)
}

func (f *paseoForwarder) forwardProgress(parent context.Context, conv, text string, emit func(agentProgress), files ...connectMediaAttachment) (string, error) {
	ctx, cancel := applyTimeout(parent, f.timeout)
	defer cancel()
	if err := f.preflight(ctx); err != nil {
		return "", err
	}
	key := convSessionKey(conv)
	unlock, err := f.locks.acquire(ctx, "conv:"+key)
	if err != nil {
		return "", paseoPreSendError(err)
	}
	defer unlock()

	var images []string
	for _, file := range files {
		switch strings.ToLower(filepath.Ext(file.LocalPath)) {
		case ".png", ".jpg", ".jpeg", ".gif", ".webp":
			path, err := filepath.Abs(file.LocalPath)
			if err != nil {
				return "", errors.New("本机 Paseo 图片路径不可用")
			}
			images = append(images, "--image", path)
		}
	}
	turn, _ := runnerTurnFrom(ctx)
	id := f.sessionID(key)
	if turn.strictID != "" && turn.strictID != id {
		return "", errRunnerResumeStrictFailed
	}
	var before []json.RawMessage
	if id != "" {
		// Distinct Runner keys can point to the same native agent.
		release, err := f.locks.acquire(ctx, "agent:"+id)
		if err != nil {
			return "", paseoPreSendError(err)
		}
		_, blocked := f.blocked.Load(id)
		if err = f.check(ctx, id); err != nil {
			release()
			if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
				return "", paseoPreSendError(err)
			}
			if blocked {
				return "", paseoUnknown(err)
			}
			if turn.strictID != "" {
				return "", errRunnerResumeStrictFailed
			}
			if !errors.Is(err, errPaseoMissingAgent) {
				return "", err
			}
			f.sessions.reset(key)
			id = ""
		} else {
			defer release()
			before, err = f.logs(ctx, id)
			if err != nil {
				if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
					return "", paseoPreSendError(err)
				}
				if blocked {
					return "", paseoUnknown(err)
				}
				return "", err
			}
			f.blocked.Delete(id)
		}
	}

	// run creates a fresh agent with an empty history; send appends to the
	// exact snapshot above. Only a proven missing workspace permits replay.
	fresh := id == ""
	if fresh {
		id, err = f.run(ctx, text, images)
		if err != nil {
			return "", err
		}
		release, _ := f.locks.acquire(context.Background(), "agent:"+id)
		defer release()
		if f.sessions != nil {
			f.sessions.mu.Lock()
			f.sessions.m[key] = id
			f.sessions.persistLocked()
			f.sessions.mu.Unlock()
		}
	}
	stopLogs := f.follow(ctx, id, paseoPrompt(text), fresh, emit)
	if !fresh {
		if err = f.send(ctx, id, text, images); err != nil {
			stopLogs(err)
			return "", err
		}
	}
	err = f.wait(ctx, id)
	stopLogs(err)
	// Once idle, retrieve the authoritative snapshot even if the caller's
	// deadline expires. Leave unresolved or permission-blocked agents intact.
	var reply string
	if err == nil {
		final, done := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		items, readErr := f.logs(final, id)
		done()
		if readErr != nil {
			return "", paseoUnknown(readErr)
		}
		reply = paseoReply(before, items, text)
		if reply == "" {
			return "", paseoUnknown(nil)
		}
	}
	if pe := paseoError(err); pe != nil && pe.Code != paseoCodeTurnFailed {
		return "", err
	}
	if f.sessions == nil {
		cleanup, done := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer done()
		_ = f.remove(cleanup, id)
	}
	return reply, err
}
