// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package helpers

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/google/uuid"
)

// The official prompt endpoint accepts file: URLs up to 20 MB. Only hand
// over downloaded regular files. Never ask it to expand directories or video.
func opencode2Files(text string, files []connectMediaAttachment) (string, []map[string]string) {
	var out []map[string]string
	for _, file := range files {
		kind := inboundMediaType(file.MediaType)
		path := filepath.ToSlash(file.LocalPath)
		if kind == "audio" || kind == "video" || !filepath.IsAbs(file.LocalPath) || strings.HasPrefix(path, "//") || !opencode2RegularFile(file.LocalPath) {
			if file.LocalPath != "" {
				text = strings.ReplaceAll(text, file.LocalPath, "[附件未传入]")
			}
			text += "\n（此附件未传入，请依据已有文字或转写回答，不要推测附件内容。）"
			continue
		}
		uri := url.URL{Scheme: "file", Path: "/" + strings.TrimPrefix(path, "/")}
		out = append(out, map[string]string{"uri": uri.String(), "name": filepath.Base(file.LocalPath)})
	}
	return text, out
}

func opencode2RegularFile(path string) bool {
	info, err := os.Lstat(path)
	return err == nil && info.Mode().IsRegular() && info.Size() <= 20_000_000
}

func (s *opencode2Server) cleanup(method, path string) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_ = s.json(ctx, method, path, nil, nil)
}

func (s *opencode2Server) requireIdle(ctx context.Context, id string) error {
	// Check undelivered items first so a queued message promoted between
	// these two reads is also caught by the server's active-session map.
	var inbox struct{ Data []struct{} }
	if err := s.json(ctx, "GET", "/session/"+id+"/inbox", nil, &inbox); err != nil {
		return err
	}
	var active struct{ Data map[string]struct{} }
	if err := s.json(ctx, "GET", "/session/active", nil, &active); err != nil {
		return err
	}
	if _, busy := active.Data[id]; busy || active.Data == nil || inbox.Data == nil || len(inbox.Data) != 0 {
		return fmt.Errorf("%w: OpenCode v2 尚未确认上一轮结束，请稍后重试", errRunnerBackend)
	}
	return nil
}

type opencode2Event struct {
	Type string
	Data struct {
		SessionID, InboxID, AssistantMessageID, ID, Name, Text string
		Ordinal                                                int
		Delta                                                  json.RawMessage // unrelated events may have a structured delta
		Form                                                   struct{ SessionID string }
	}
}

func nextOpencode2Event(scanner *bufio.Scanner) (opencode2Event, error) {
	var event opencode2Event
	var data strings.Builder
	for scanner.Scan() {
		line := scanner.Text()
		if line == "" && data.Len() > 0 {
			if json.Unmarshal([]byte(data.String()), &event) != nil {
				return event, errors.New("OpenCode v2 事件格式无效")
			}
			return event, nil
		}
		if field, ok := strings.CutPrefix(line, "data:"); ok {
			if data.Len()+len(field) > 4<<20 {
				return event, errors.New("OpenCode v2 事件超出限制")
			}
			data.WriteString(field)
			data.WriteByte('\n')
		}
	}
	return event, fmt.Errorf("%w: OpenCode v2 事件流提前结束", errRunnerBackend)
}

func (s *opencode2Server) prompt(ctx context.Context, id, text string, files []connectMediaAttachment, emit func(agentProgress)) (reply string, err error) {
	streamCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	timer := time.AfterFunc(30*time.Second, cancel)
	defer timer.Stop()
	body, err := s.request(streamCtx, "GET", "/event", nil)
	if err != nil {
		return "", err
	}
	defer body.Close()
	scanner := bufio.NewScanner(body)
	scanner.Buffer(make([]byte, 4096), 4<<20)
	if first, err := nextOpencode2Event(scanner); err != nil || first.Type != "server.connected" {
		return "", errors.New("OpenCode v2 事件流握手失败")
	}
	timer.Stop()
	// Subscribe before submitting. Like the official client, wait for *this*
	// inbox item to be delivered before accepting assistant events.
	msg := "msg_" + uuid.NewString()
	text, attachments := opencode2Files(text, files)
	input := map[string]any{"id": msg, "text": text, "delivery": "steer"}
	if len(attachments) > 0 {
		input["files"] = attachments
	}
	var admission struct {
		Data struct{ ID, SessionID string }
	}
	path := "/session/" + id
	defer func() {
		if err != nil {
			// The official inbox cancellation is a no-op after delivery.
			s.cleanup("DELETE", path+"/inbox/"+msg)
			s.cleanup("POST", path+"/interrupt")
		}
	}()
	if err = s.json(ctx, "POST", path+"/prompt", input, &admission); err != nil {
		return "", err
	}
	if admission.Data.ID != msg || admission.Data.SessionID != id {
		return "", errors.New("OpenCode v2 消息回执不匹配")
	}
	return readOpencode2Turn(ctx, scanner, id, msg, emit)
}

func readOpencode2Turn(ctx context.Context, scanner *bufio.Scanner, id, msg string, emit func(agentProgress)) (reply string, err error) {
	tools := agentToolProgress{emit: emit}
	defer func() { tools.finish(agentToolEndStatus(ctx, err)) }()
	started, delivered := false, false
	type block struct {
		message string
		ordinal int
	}
	parts := make(map[block]string)
	var order []block
	for {
		event, err := nextOpencode2Event(scanner)
		if err != nil {
			return "", err
		}
		d := event.Data
		if event.Type == "form.created" && d.Form.SessionID == id || event.Type == "permission.asked" && d.SessionID == id {
			return "", fmt.Errorf("%w: OpenCode v2 需要交互确认，本轮已停止", errRunnerBackend)
		}
		if d.SessionID != id {
			continue
		}
		switch event.Type {
		case "session.execution.started":
			started = true
		case "session.execution.failed", "session.execution.interrupted":
			// These events have no inbox ID. Ignore a late terminal event
			// before this execution has started or our message was delivered.
			if started || delivered {
				return "", fmt.Errorf("%w: OpenCode v2 执行中断或失败，请检查提供商及模型配置", errRunnerBackend)
			}
		case "session.inbox.delivered":
			if delivered && d.InboxID != msg {
				return "", errors.New("OpenCode v2 会话收到其他消息")
			}
			delivered = d.InboxID == msg
		case "session.inbox.cancelled":
			if d.InboxID == msg {
				return "", errRunnerBackend
			}
		}
		if !delivered {
			continue
		}
		// Positive allowlist: reasoning, input, output and provider errors
		// are never copied into public callbacks.
		switch event.Type {
		case "session.text.delta", "session.text.ended":
			key := block{d.AssistantMessageID, d.Ordinal}
			previous, seen := parts[key]
			if !seen {
				order = append(order, key)
			}
			value := d.Text
			if event.Type == "session.text.delta" {
				var delta string
				if json.Unmarshal(d.Delta, &delta) != nil {
					return "", errors.New("OpenCode v2 文本增量无效")
				}
				value = previous + delta
			}
			if previous == value {
				continue
			}
			parts[key] = value
			var b strings.Builder
			for _, k := range order {
				b.WriteString(parts[k])
			}
			reply = b.String()
			if emit != nil {
				emit(agentProgress{Kind: "answer", Text: reply})
			}
		case "session.tool.input.started", "session.tool.called":
			tools.update(d.ID, d.Name, "running")
		case "session.tool.success":
			tools.update(d.ID, d.Name, "completed")
		case "session.tool.failed":
			tools.update(d.ID, d.Name, "failed")
		case "session.execution.succeeded":
			if strings.TrimSpace(reply) == "" {
				return "（本地 agent 无文本输出）", nil
			}
			return strings.TrimSpace(reply), nil
		}
	}
}
