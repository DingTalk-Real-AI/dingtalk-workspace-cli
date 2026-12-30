// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package helpers

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"reflect"
	"strings"
	"testing"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
)

func runCalendarEventShare(t *testing.T, caller *scriptedToolCaller, args ...string) (output.Envelope, int, error) {
	t.Helper()
	installScriptedCaller(t, caller)
	root := newCalendarCommand()
	root.SetIn(strings.NewReader(""))
	root.SetErr(io.Discard)
	root.SetOut(io.Discard)
	root.PersistentFlags().Bool("yes", false, "confirm")
	root.PersistentFlags().Bool("dry-run", false, "preview")
	root.PersistentFlags().String("format", "json", "format")
	root.SetArgs(append([]string{"event", "share"}, args...))
	leaf, err := corecmd.ExecuteCForTest(root)
	var env output.Envelope
	if err != nil {
		return env, 0, err
	}
	var buf bytes.Buffer
	leaf.SetOut(&buf)
	code, emitted, err := output.EmitStoredResult(leaf)
	if err != nil || !emitted {
		t.Fatalf("emit result: emitted=%v err=%v", emitted, err)
	}
	if err := json.Unmarshal(buf.Bytes(), &env); err != nil {
		t.Fatalf("decode %s: %v", &buf, err)
	}
	return env, code, nil
}

func TestCrossPlatformCoverageCalendarEventShareDispatch(t *testing.T) {
	for _, calendar := range []string{"omitted", "primary"} {
		t.Run(calendar, func(t *testing.T) {
			caller := &scriptedToolCaller{format: "json", steps: []scriptedToolStep{{text: `{"success":true}`}}}
			args := []string{"--id", " event ", "--open-conversation-id", " cid+/== ", "--yes"}
			if calendar == "primary" {
				args = append(args, "--calendar-id", " "+calendar+" ")
			}
			env, code, err := runCalendarEventShare(t, caller, args...)
			if err != nil || code != 0 || !env.OK || env.DryRun || !reflect.DeepEqual(env.Data, map[string]any{"success": true}) {
				t.Fatalf("env=%#v code=%d err=%v", env, code, err)
			}
			want := map[string]any{"eventId": "event", "openConversationId": "cid+/==", "calendarId": "primary"}
			if caller.calls != 1 || caller.server != "calendar" || caller.tool != "send_calendar_event_card" || !reflect.DeepEqual(caller.args, want) {
				t.Fatalf("wrong dispatch: %#v", caller)
			}
		})
	}
}

func TestCrossPlatformCoverageCalendarEventShareGuards(t *testing.T) {
	for _, args := range [][]string{
		{"--id", "event", "--yes"},
		{"--id", "event", "--open-conversation-id", "cid", "--calendar-id", "shared-calendar", "--yes"},
		{"--id", "event", "--open-conversation-id", "cid", "--calendar-id", "custom", "--dry-run"},
		{"--open-conversation-id", "cid", "--yes"},
		{"--id", " ", "--open-conversation-id", "cid", "--yes"},
		{"--id", "event", "--open-conversation-id", " ", "--yes"},
		{"--id", "event", "--open-conversation-id", "cid", "--yes", "extra"},
		{"--id", "event", "--open-conversation-id", "cid"},
	} {
		caller := &scriptedToolCaller{format: "json"}
		if _, _, err := runCalendarEventShare(t, caller, args...); err == nil || caller.calls != 0 {
			t.Fatalf("args=%q err=%v calls=%d", args, err, caller.calls)
		}
	}
	caller := &scriptedToolCaller{format: "json"}
	env, code, err := runCalendarEventShare(t, caller, "--id", "event", "--open-conversation-id", "cid", "--dry-run")
	want := map[string]any{
		"tool": "send_calendar_event_card", "executed": false,
		"arguments": map[string]any{"eventId": "event", "openConversationId": "cid", "calendarId": "primary"},
	}
	if err != nil || code != 0 || !env.DryRun || !reflect.DeepEqual(env.Data, want) || caller.calls != 0 {
		t.Fatalf("preview=%#v code=%d err=%v calls=%d", env, code, err, caller.calls)
	}
}

func TestCrossPlatformCoverageCalendarEventShareFailures(t *testing.T) {
	for name, step := range map[string]scriptedToolStep{
		"denied":    {text: `{"success":false,"errorCode":"320000","errorMsg":"code: 320000, developerMessage: PERMISSION_DENIED","result":null}`},
		"empty":     {},
		"missing":   {text: `{"result":null}`},
		"malformed": {text: "ok"},
		"wrongType": {text: `{"success":"true"}`},
		"timeout":   {err: context.DeadlineExceeded},
	} {
		t.Run(name, func(t *testing.T) {
			caller := &scriptedToolCaller{format: "json", steps: []scriptedToolStep{step}}
			env, code, err := runCalendarEventShare(t, caller, "--id", "event", "--open-conversation-id", "cid", "--yes")
			if err != nil || code == 0 || env.OK || env.Outcome != "failure" || env.Error == nil || caller.calls != 1 {
				t.Fatalf("env=%#v code=%d err=%v calls=%d", env, code, err, caller.calls)
			}
			if name == "denied" {
				if env.Error.UpstreamCode != "320000" || !strings.Contains(env.Error.Message, "PERMISSION_DENIED") {
					t.Fatalf("lost business error: %#v", env.Error)
				}
			} else if env.Error.Subtype != "submission_unknown" || !strings.Contains(env.Error.Hint, "不要自动重试") {
				t.Fatalf("unsafe response: %#v", env.Error)
			}
		})
	}
}
