// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package app

import (
	"encoding/json"
	"io"
	"reflect"
	"strings"
	"testing"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/pipeline"
)

func TestCrossPlatformCoverageCalendarEventShareRejectsIdentityFlags(t *testing.T) {
	// Fuzzy correction must never turn an operator --uid into a second --id.
	for _, flag := range []string{"--uid", "--org-id", "--user-id", "--userid", "--staff-id"} {
		root := NewRootCommand()
		root.SetOut(io.Discard)
		root.SetErr(io.Discard)
		args := []string{"calendar", "event", "share", "--dry-run", "--id", "event", "--open-conversation-id", "cid", flag, "operator"}
		root.SetArgs(args)
		_, err := pipeline.RunPreParseArgs(root, newPipelineEngine(), args)
		if err == nil {
			err = root.Execute()
		}
		if err == nil || !strings.Contains(err.Error(), flag) {
			t.Fatalf("expected rejection of %s, got %v", flag, err)
		}
	}
}

func TestCrossPlatformCoverageCalendarEventShareDeliveredSchema(t *testing.T) {
	const path = "calendar event share"
	const canonical = "calendar.send_calendar_event_card"
	var fullResult map[string]any
	for _, query := range [][]string{{"--cli-path", path}, {canonical, "--compact"}} {
		raw, err := executeRootCaptureStdout(t, append([]string{"schema", "--format", "json"}, query...))
		if err != nil {
			t.Fatal(err)
		}
		var leaf struct {
			Path         string                    `json:"cli_path"`
			Effect       string                    `json:"effect"`
			Risk         string                    `json:"risk"`
			Confirmation string                    `json:"confirmation"`
			Idempotency  string                    `json:"idempotency"`
			Parameters   map[string]map[string]any `json:"parameters"`
			Result       map[string]any            `json:"result"`
		}
		if err := json.Unmarshal([]byte(raw), &leaf); err != nil {
			t.Fatal(err)
		}
		if leaf.Path != path || leaf.Effect != "write" || leaf.Risk != "medium" || leaf.Confirmation != "user_required" || leaf.Idempotency != "non_idempotent" {
			t.Fatalf("%v: incorrect safety or path: %+v", query, leaf)
		}
		if len(leaf.Parameters) != 3 || leaf.Parameters["calendar-id"]["default"] != "primary" || !reflect.DeepEqual(leaf.Parameters["calendar-id"]["enum"], []any{"primary"}) {
			t.Fatalf("%v: incorrect parameters: %v", query, leaf.Parameters)
		}
		for flag, property := range map[string]string{"id": "eventId", "open-conversation-id": "openConversationId", "calendar-id": "calendarId"} {
			p := leaf.Parameters[flag]
			required := flag != "calendar-id"
			if p["type"] != "string" || p["required"] != required || (required && p["cli_required"] != true) || (fullResult == nil && p["property"] != property) {
				t.Fatalf("%v: incorrect flag %s: %v", query, flag, p)
			}
		}
		if fullResult == nil {
			schema, _ := leaf.Result["data_schema"].(map[string]any)
			props, _ := schema["properties"].(map[string]any)
			success, _ := props["success"].(map[string]any)
			if success["type"] != "boolean" || !reflect.DeepEqual(schema["required"], []any{"success"}) {
				t.Fatalf("missing success contract: %v", leaf.Result)
			}
			fullResult = leaf.Result
		} else if !reflect.DeepEqual(leaf.Result, fullResult) {
			t.Fatalf("compact result differs: %v vs %v", leaf.Result, fullResult)
		}
	}
}
