// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package app

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func TestCrossPlatformCoverageConferenceTopLevelRegistration(t *testing.T) {
	root := NewRootCommand()
	product, remaining, err := root.Find([]string{"conference"})
	if err != nil || len(remaining) != 0 || product == root || product.Hidden {
		t.Fatalf("conference must register as a visible top-level product: command=%v remaining=%v err=%v", product, remaining, err)
	}

	var helpOut bytes.Buffer
	root.SetOut(&helpOut)
	root.SetErr(&helpOut)
	root.SetArgs([]string{"--help"})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(helpOut.String(), "conference") {
		t.Fatalf("top-level help missing conference product:\n%s", helpOut.String())
	}

	listCmd, rem, err := root.Find([]string{"conference", "member", "list"})
	if err != nil || len(rem) != 0 || listCmd == nil || listCmd.Hidden || !listCmd.Runnable() {
		t.Fatalf("conference member list must be visible and runnable: cmd=%v rem=%v err=%v", listCmd, rem, err)
	}
}

func TestCrossPlatformCoverageConferenceMemberListSchemaAndDryRun(t *testing.T) {
	root := NewRootCommand()
	var schemaOut bytes.Buffer
	root.SetOut(&schemaOut)
	root.SetErr(&schemaOut)
	root.SetArgs([]string{"schema", "conference member list", "--compact", "--format", "json"})
	if err := root.Execute(); err != nil {
		t.Fatalf("schema command failed: %v\n%s", err, schemaOut.String())
	}

	var doc map[string]any
	if err := json.Unmarshal(schemaOut.Bytes(), &doc); err != nil {
		t.Fatalf("parse schema json: %v\n%s", err, schemaOut.String())
	}
	if doc["cli_path"] != "conference member list" {
		t.Fatalf("cli_path = %v, want conference member list", doc["cli_path"])
	}
	pagination, _ := doc["pagination"].(map[string]any)
	if pagination["kind"] != "cursor" || pagination["cursor_parameter"] != "next-token" {
		t.Fatalf("pagination = %#v, want cursor/next-token", pagination)
	}
	if doc["confirmation"] != "not_required" {
		t.Fatalf("confirmation = %v, want not_required", doc["confirmation"])
	}

	dryRoot := NewRootCommand()
	var dryOut bytes.Buffer
	dryRoot.SetOut(&dryOut)
	dryRoot.SetErr(&dryOut)
	dryRoot.SetArgs([]string{"conference", "member", "list", "--room-code", "123 456-789", "--dry-run", "--format", "json"})
	if err := dryRoot.Execute(); err != nil {
		t.Fatalf("dry-run failed: %v\n%s", err, dryOut.String())
	}
	var env map[string]any
	if err := json.Unmarshal(dryOut.Bytes(), &env); err != nil {
		t.Fatalf("parse dry-run json: %v\n%s", err, dryOut.String())
	}
	if env["dry_run"] != true || env["outcome"] != "success" {
		t.Fatalf("unexpected dry-run envelope: %#v", env)
	}
	data, _ := env["data"].(map[string]any)
	args, _ := data["arguments"].(map[string]any)
	if data["tool"] != "list_meeting_members" || args["roomCode"] != "123456789" {
		t.Fatalf("unexpected dry-run payload: %#v", data)
	}
}
