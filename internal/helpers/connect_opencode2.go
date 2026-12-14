// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package helpers

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
)

type opencode2Forwarder struct {
	bin, dir, db         string
	model                map[string]string
	yolo, restrictRunner bool
	timeout              time.Duration
	sessions             *convSessions
	life                 context.Context
	cancel               context.CancelFunc
	mu                   sync.Mutex
	active               sync.WaitGroup
	locks                runnerKeyLocks
	server               *opencode2Server
}

func newOpencode2Forwarder(bin string, timeout time.Duration, opts connectAgentOptions, scope string) (*opencode2Forwarder, error) {
	dir := opts.WorkDir
	if dir == "" {
		dir = connectWorkDir()
	}
	info, err := os.Stat(dir)
	if err != nil || !info.IsDir() {
		return nil, apperrors.NewValidation("OpenCode v2 工作目录不可用")
	}
	f := &opencode2Forwarder{bin: bin, dir: dir, db: ":memory:", timeout: timeout, yolo: opts.Yolo}
	if opts.Model != "" {
		provider, rest, _ := strings.Cut(opts.Model, "/")
		id, variant, hasVariant := strings.Cut(rest, "#")
		if provider == "" || id == "" || strings.Contains(provider, "#") || (hasVariant && (variant == "" || strings.Contains(variant, "#"))) {
			return nil, apperrors.NewValidation("OpenCode v2 的 --agent-model 格式为 provider/model 或 provider/model#variant")
		}
		f.model = map[string]string{"providerID": provider, "id": id}
		if hasVariant {
			f.model["variant"] = variant
		}
	}
	if opts.Memory {
		path := ""
		if scope != "" {
			// v1 and v2 otherwise both default to opencode.db.
			f.db = "dws-opencode2-" + runnerScopeHash(scope) + ".db"
			path = filepath.Join(filepath.Dir(connectSessionStorePath(scope)), "opencode2-sessions.json")
		}
		f.sessions = newConvSessions(path)
	}
	f.life, f.cancel = context.WithCancel(context.Background())
	return f, nil
}

func (f *opencode2Forwarder) label() string   { return "opencode2-server:" + f.bin }
func (f *opencode2Forwarder) canStream() bool { return true }

// Registration and shutdown share a mutex. Close cancels even queued turns
// before waiting, then releases the one process owned by this forwarder.
func (f *opencode2Forwarder) begin(parent context.Context, key string) (context.Context, func(), error) {
	f.mu.Lock()
	if f.life.Err() != nil {
		f.mu.Unlock()
		return nil, nil, context.Canceled
	}
	f.active.Add(1)
	f.mu.Unlock()
	ctx, cancel := context.WithCancel(parent)
	stop := context.AfterFunc(f.life, cancel)
	finish := func() { stop(); cancel(); f.active.Done() }
	release, err := f.locks.acquire(ctx, key)
	if err != nil {
		finish()
		return nil, nil, err
	}
	return ctx, func() { release(); finish() }, nil
}

func (f *opencode2Forwarder) close() error {
	f.cancel()
	f.mu.Lock()
	defer f.mu.Unlock()
	f.active.Wait()
	if f.server != nil {
		f.server.stop()
		f.server = nil
	}
	return nil
}

func (f *opencode2Forwarder) ensure(ctx context.Context) (*opencode2Server, error) {
	unlock, err := f.locks.acquire(ctx, "server")
	if err != nil {
		return nil, err
	}
	defer unlock()
	if f.server != nil {
		select {
		case <-f.server.done:
			f.server.stop()
		default:
			return f.server, nil
		}
	}
	cmd := exec.Command(f.bin, "serve", "--stdio", "--hostname", "127.0.0.1", "--port", "0", "--log-level", "none")
	cmd.Env = append(opencode2Env(), "OPENCODE_DB="+f.db)
	cmd.Dir = f.dir
	f.server, err = startOpencode2(ctx, cmd)
	return f.server, err
}

func (f *opencode2Forwarder) prepare(parent context.Context) error {
	ctx, finish, err := f.begin(parent, "prepare")
	if err != nil {
		return err
	}
	defer finish()
	_, err = f.ensure(ctx)
	return err
}

func (f *opencode2Forwarder) forward(ctx context.Context, conv, text string) (string, error) {
	return f.forwardStream(ctx, conv, text, nil)
}

func (f *opencode2Forwarder) forwardStream(ctx context.Context, conv, text string, delta func(string)) (string, error) {
	return f.forwardStreamWithAttachments(ctx, conv, text, nil, delta)
}

func (f *opencode2Forwarder) forwardWithAttachments(ctx context.Context, conv, text string, files []connectMediaAttachment) (string, error) {
	return f.forwardStreamWithAttachments(ctx, conv, text, files, nil)
}

func (f *opencode2Forwarder) forwardStreamWithAttachments(ctx context.Context, conv, text string, files []connectMediaAttachment, delta func(string)) (string, error) {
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

func (f *opencode2Forwarder) sessionID(conv string) string {
	if f.sessions == nil {
		return ""
	}
	f.sessions.mu.Lock()
	defer f.sessions.mu.Unlock()
	return f.sessions.m[convSessionKey(conv)]
}

func (f *opencode2Forwarder) resetSession(conv string) {
	_, finish, err := f.begin(context.Background(), "conv:"+convSessionKey(conv))
	if err == nil {
		defer finish()
		if f.sessions != nil {
			f.sessions.reset(conv)
		}
	}
}

var opencode2SessionID = regexp.MustCompile(`^ses_[a-zA-Z0-9_-]{1,120}$`)

func (f *opencode2Forwarder) clearSession(parent context.Context, conv string) error {
	ctx, finish, err := f.begin(parent, "conv:"+convSessionKey(conv))
	if err != nil {
		return err
	}
	defer finish()
	id := f.sessionID(conv)
	if id == "" {
		return nil
	}
	unlock, err := f.locks.acquire(ctx, "session:"+id)
	if err != nil {
		return err
	}
	defer unlock()
	if !opencode2SessionID.MatchString(id) {
		return errOpencode2Missing
	}
	s, err := f.ensure(ctx)
	if err != nil {
		return err
	}
	if err = s.json(ctx, "DELETE", "/session/"+id, nil, nil); err != nil && !errors.Is(err, errOpencode2Missing) {
		return err
	}
	f.sessions.reset(conv)
	return nil
}

// Rules are ordered, last match wins. There is no interactive approver in
// this transport. Never carry a previous yolo permission into a restricted turn.
func (f *opencode2Forwarder) permissions() []map[string]string {
	rule := func(action, effect string) map[string]string {
		return map[string]string{"action": action, "resource": "*", "effect": effect}
	}
	if f.restrictRunner {
		return []map[string]string{rule("*", "deny")}
	}
	if f.yolo {
		return []map[string]string{rule("*", "allow"), rule("question", "deny")}
	}
	return []map[string]string{rule("*", "deny"), rule("read", "allow"), rule("glob", "allow"), rule("grep", "allow")}
}

func (f *opencode2Forwarder) session(ctx context.Context, s *opencode2Server, id string) (string, error) {
	turn, _ := runnerTurnFrom(ctx)
	if turn.strictID != "" && turn.strictID != id {
		return "", errRunnerResumeStrictFailed
	}
	var result struct {
		Data struct {
			ID       string
			Location struct{ Directory string }
		}
	}
	body := map[string]any{"permissions": f.permissions()}
	if id != "" {
		if !opencode2SessionID.MatchString(id) {
			return "", errRunnerResumeStrictFailed
		}
		path := "/session/" + id
		err := s.json(ctx, "GET", path, nil, &result)
		if err == nil {
			expected, e1 := os.Stat(f.dir)
			actual, e2 := os.Stat(result.Data.Location.Directory)
			if result.Data.ID != id || e1 != nil || e2 != nil || !os.SameFile(expected, actual) {
				return "", fmt.Errorf("%w: OpenCode v2 会话或工作目录不匹配", errRunnerResumeStrictFailed)
			}
			// A previous interrupt can time out or fail. Never steer a still
			// running turn or change its permissions, even across Runner keys.
			if err := s.requireIdle(ctx, id); err != nil {
				return "", err
			}
			if err = s.json(ctx, "PATCH", path, body, nil); err != nil {
				return "", err
			}
			if f.model != nil {
				err = s.json(ctx, "POST", path+"/model", map[string]any{"model": f.model}, nil)
			}
			return id, err
		}
		if !errors.Is(err, errOpencode2Missing) {
			return "", err
		}
	}
	if turn.strictID != "" {
		return "", errRunnerResumeStrictFailed
	}
	if f.model != nil {
		body["model"] = f.model
	}
	// Location defaults to the private server's cwd.
	if err := s.json(ctx, "POST", "/session", body, &result); err != nil {
		return "", err
	}
	if !opencode2SessionID.MatchString(result.Data.ID) {
		return "", errors.New("OpenCode v2 未返回合法会话 ID")
	}
	return result.Data.ID, nil
}

func (f *opencode2Forwarder) forwardProgress(parent context.Context, conv, text string, emit func(agentProgress), files ...connectMediaAttachment) (reply string, err error) {
	parent, cancel := applyTimeout(parent, f.timeout)
	defer cancel()
	key := convSessionKey(conv)
	ctx, finish, err := f.begin(parent, "conv:"+key)
	if err != nil {
		return "", err
	}
	defer finish()
	defer func() {
		if ctx.Err() != nil {
			reply, err = "", ctx.Err()
		}
	}()
	s, err := f.ensure(ctx)
	if err != nil {
		return "", err
	}
	prev := f.sessionID(key)
	if prev != "" {
		// Runner may explicitly resume the same native ID under another key.
		unlock, err := f.locks.acquire(ctx, "session:"+prev)
		if err != nil {
			return "", err
		}
		defer unlock()
	}
	id, err := f.session(ctx, s, prev)
	if err != nil {
		return "", err
	}
	reply, err = s.prompt(ctx, id, text, files, emit)
	if err == nil && f.sessions != nil && id != prev {
		f.sessions.mu.Lock()
		f.sessions.m[key] = id
		f.sessions.persistLocked()
		f.sessions.mu.Unlock()
	}
	if f.sessions == nil || (err != nil && id != prev) {
		s.cleanup("DELETE", "/session/"+id)
	}
	return reply, err
}
