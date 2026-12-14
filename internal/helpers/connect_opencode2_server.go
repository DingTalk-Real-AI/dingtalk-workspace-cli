// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package helpers

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os/exec"
	"regexp"
	"time"
)

// serve --stdio prints one JSON announcement and holds a lease on stdin.
// Do not parse human startup messages or attach to the user's background daemon.
type opencode2Server struct {
	cmd            *exec.Cmd
	stdin          io.WriteCloser
	done           chan struct{}
	base, password string
	http           *http.Client
}

type opencode2Announcement struct {
	buf   []byte
	ready chan string
}

func (a *opencode2Announcement) Write(p []byte) (int, error) {
	if a.ready != nil {
		line, _, complete := bytes.Cut(p, []byte("\n"))
		if len(a.buf)+len(line) > 4096 {
			return 0, errors.New("OpenCode v2 启动信息过长")
		}
		a.buf = append(a.buf, line...)
		if complete {
			var msg struct{ URL string }
			_ = json.Unmarshal(a.buf, &msg)
			a.ready <- msg.URL
			a.ready = nil
		}
	}
	return len(p), nil
}

var opencode2LocalURL = regexp.MustCompile(`^http://127\.0\.0\.1:[1-9][0-9]{0,4}$`)

func startOpencode2(ctx context.Context, cmd *exec.Cmd) (*opencode2Server, error) {
	password := rand.Text()
	cmd.Env = append(cmd.Environ(), "OPENCODE_PASSWORD="+password)
	cmd.WaitDelay = time.Second
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	ready := make(chan string, 1)
	cmd.Stdout = &opencode2Announcement{ready: ready}
	if err := cmd.Start(); err != nil {
		_ = stdin.Close()
		return nil, errors.New("无法启动 OpenCode v2，请检查可执行文件及工作目录")
	}
	s := &opencode2Server{cmd: cmd, stdin: stdin, done: make(chan struct{}), password: password,
		http: &http.Client{
			Transport:     &http.Transport{ResponseHeaderTimeout: 30 * time.Second},
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}
	go func() { _ = cmd.Wait(); close(s.done) }()
	startup, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	select {
	case s.base = <-ready:
		// Only ever send the ephemeral password to the announced loopback port.
		if opencode2LocalURL.MatchString(s.base) {
			var info struct {
				Version string
				PID     int
			}
			err = s.json(startup, "GET", "/info", nil, &info)
			if err == nil && opencode2Version.MatchString(info.Version) && info.PID > 0 {
				return s, nil
			}
		}
	case <-s.done:
	case <-startup.Done():
		err = startup.Err()
	}
	s.stop()
	if err != nil {
		return nil, err
	}
	return nil, errors.New("OpenCode v2 服务握手失败")
}

func (s *opencode2Server) stop() {
	s.http.CloseIdleConnections()
	_ = s.stdin.Close()
	select {
	case <-s.done:
	case <-time.After(2 * time.Second):
		_ = s.cmd.Process.Kill()
		<-s.done
	}
}

var errOpencode2Missing = errors.New("OpenCode v2 会话不存在")

func (s *opencode2Server) request(ctx context.Context, method, path string, in any) (io.ReadCloser, error) {
	select {
	case <-s.done:
		return nil, errors.New("OpenCode v2 私有服务已退出")
	default:
	}
	var body bytes.Buffer
	if in != nil {
		if err := json.NewEncoder(&body).Encode(in); err != nil {
			return nil, err
		}
	}
	req, err := http.NewRequestWithContext(ctx, method, s.base+"/api"+path, &body)
	if err != nil {
		return nil, err
	}
	req.SetBasicAuth("opencode", s.password)
	req.Header.Set("Content-Type", "application/json")
	if path == "/event" {
		req.Header.Set("Accept", "text/event-stream")
	}
	resp, err := s.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("OpenCode v2 请求失败: %w", err)
	}
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return resp.Body, nil
	}
	defer resp.Body.Close()
	// Only a typed missing-session response permits non-strict recovery.
	// Never echo a provider error, command, prompt or tool payload to the chat.
	if resp.StatusCode == http.StatusNotFound {
		var problem struct {
			Tag string `json:"_tag"`
		}
		if json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&problem) == nil && problem.Tag == "SessionNotFoundError" {
			return nil, errOpencode2Missing
		}
	}
	return nil, fmt.Errorf("%w: OpenCode v2 HTTP %d", errRunnerBackend, resp.StatusCode)
}

func (s *opencode2Server) json(ctx context.Context, method, path string, in, out any) error {
	body, err := s.request(ctx, method, path, in)
	if err != nil {
		return err
	}
	defer body.Close()
	if out != nil && json.NewDecoder(io.LimitReader(body, 1<<20)).Decode(out) != nil {
		return errors.New("OpenCode v2 返回无效的协议响应")
	}
	return nil
}
