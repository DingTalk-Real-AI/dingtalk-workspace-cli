// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package helpers

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"slices"
	"strings"
	"sync"
	"time"
)

type paseoItem struct {
	Type, Text, CallID, Name, Status string
}

func (f *paseoForwarder) logs(ctx context.Context, id string) ([]json.RawMessage, error) {
	var log struct {
		AgentID string
		Items   []json.RawMessage
	}
	if err := f.call(ctx, &log, "logs", id); err != nil {
		return nil, err
	}
	if log.AgentID != id || log.Items == nil {
		return nil, errors.New("无法核实 Paseo 历史记录")
	}
	return log.Items, nil
}

func paseoPrompt(s string) string {
	return strings.TrimSpace(strings.ReplaceAll(s, "\r\n", "\n"))
}

// Compare the complete prefix, including message IDs, not just its length.
// The prompt includes the same local attachment notes sent to Paseo.
func paseoReply(before, items []json.RawMessage, prompt string) string {
	if len(items) <= len(before) || !slices.EqualFunc(before, items[:len(before)], func(a, b json.RawMessage) bool { return bytes.Equal(a, b) }) {
		return ""
	}
	seen := false
	var reply strings.Builder
	lastTool := 0
	for _, raw := range items[len(before):] {
		var item paseoItem
		if json.Unmarshal(raw, &item) != nil {
			return ""
		}
		switch item.Type {
		case "user_message":
			if seen || paseoPrompt(item.Text) != paseoPrompt(prompt) {
				return ""
			}
			seen = true
		case "tool_call":
			lastTool = reply.Len()
		case "assistant_message":
			if seen {
				if reply.Len() > 0 && !strings.HasSuffix(reply.String(), "\n") {
					reply.WriteString("\n\n")
				}
				reply.WriteString(item.Text)
			}
		}
	}
	// Prefer the final answer after the last tool call, excluding progress text.
	// If no answer followed that call, keep the full text of this turn.
	if final := strings.TrimSpace(reply.String()[lastTool:]); final != "" {
		return final
	}
	return strings.TrimSpace(reply.String())
}

// JSON followers stay open after turn completion. Wait owns both pipes;
// cancellation and joining are synchronous so callbacks cannot outlive a turn.
func (f *paseoForwarder) follow(ctx context.Context, id, prompt string, fresh bool, emit func(agentProgress)) func(error) {
	if emit == nil {
		return func(error) {}
	}
	logCtx, cancelLogs := context.WithCancel(ctx)
	args := []string{"logs", "-f"}
	if !fresh { // run already logged the first prompt; only send starts after follow.
		args = append(args, "--tail", "0")
	}
	cmd := f.command(logCtx, append(args, "--json", id)...)
	stdout, out := io.Pipe()
	stderr, diag := io.Pipe()
	cmd.Stdout, cmd.Stderr = out, diag
	ready := make(chan struct{})
	var children sync.WaitGroup
	children.Go(func() {
		err := cmd.Run()
		out.CloseWithError(err)
		diag.CloseWithError(err)
	})
	children.Go(func() {
		defer stderr.Close()
		s := bufio.NewScanner(stderr)
		for s.Scan() {
			if strings.Contains(s.Text(), "--- Following logs") {
				close(ready)
				_, _ = io.Copy(io.Discard, stderr)
				return
			}
		}
		close(ready)
	})
	tools := agentToolProgress{emit: emit}
	children.Go(func() {
		defer stdout.Close()
		scanner := bufio.NewScanner(stdout)
		scanner.Buffer(nil, 1024*1024)
		var text strings.Builder
		seen := false
		for scanner.Scan() {
			var item paseoItem
			if json.Unmarshal(scanner.Bytes(), &item) != nil {
				continue
			}
			if !seen {
				seen = item.Type == "user_message" && paseoPrompt(item.Text) == prompt
				continue
			}
			switch item.Type {
			case "user_message":
				tools.emit = nil // Suppress pending tool updates from finish as well.
				return
			case "assistant_message":
				if text.Len() < agentProgressPreviewBytes {
					text.WriteString(item.Text)
					emit(agentProgress{Kind: "answer", Text: publicProgressPreview(text.String())})
				}
			case "tool_call":
				switch item.Status {
				case "running", "completed", "failed":
					tools.update(item.CallID, item.Name, item.Status)
				}
			}
		}
	})
	select {
	case <-ready:
	case <-ctx.Done():
	case <-time.After(3 * time.Second):
	}
	return func(err error) {
		cancelLogs()
		children.Wait()
		tools.finish(agentToolEndStatus(ctx, err))
	}
}
