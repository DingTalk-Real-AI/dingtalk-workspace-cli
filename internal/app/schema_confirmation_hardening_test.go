// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.

package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/helpers"
)

// Exercise the delivered leaf queries, including the compact view consumed by
// Agents, rather than only inspecting the source declarations or a subset fixture.
func TestCrossPlatformCoverageDangerousConfirmationFinalSchema(t *testing.T) {
	root := NewRootCommand()
	for _, test := range []struct {
		path   string
		effect string
	}{
		{"calendar event delete", "destructive"},
		{"calendar attendee delete", "write"},
		{"calendar room delete", "write"},
		{"chat group members remove", "write"},
		{"minutes replace-text", "destructive"},
		{"doc permission update", "write"},
	} {
		t.Run(test.path, func(t *testing.T) {
			cmd := exactCommandForTest(root, test.path)
			if cmd == nil || !helpers.HasContractConfirmSafety(cmd) {
				t.Fatalf("%s has no declared runtime confirmation gate", test.path)
			}
			full := executeShortcutSchemaQuery(t, "--cli-path", test.path)
			compact := executeShortcutSchemaQuery(t, "--cli-path", test.path, "--compact")
			provenance := schemaContractMap(full["field_provenance"])
			for field, want := range map[string]string{
				"effect": test.effect, "risk": "high", "confirmation": "user_required", "idempotency": "unknown",
			} {
				if full[field] != want || compact[field] != want {
					t.Errorf("%s: full=%#v compact=%#v, want %q", field, full[field], compact[field], want)
				}
				if p := provenance[field]; p["precedence"] != "contract_final" || p["value"] != want {
					t.Errorf("%s winner differs from final delivery: %#v", field, p)
				}
			}
		})
	}
	// The five destructive controls from #1096 retain their existing contract.
	for _, path := range []string{"aitable base delete", "aitable record delete", "doc delete", "doc block delete", "todo task delete"} {
		t.Run(path, func(t *testing.T) {
			leaf := executeShortcutSchemaQuery(t, "--cli-path", path, "--compact")
			if leaf["effect"] != "destructive" || leaf["confirmation"] != "user_required" {
				t.Fatalf("control safety changed: effect=%#v confirmation=%#v", leaf["effect"], leaf["confirmation"])
			}
		})
	}
}

func TestCrossPlatformCoverageSkillCalendarDeletePathsAreCanonical(t *testing.T) {
	content, err := os.ReadFile(filepath.Join("..", "..", "skills", "multi", "dingtalk-calendar", "references", "calendar.md"))
	if err != nil {
		t.Fatal(err)
	}
	root := NewRootCommand()
	for _, path := range []string{"calendar event delete", "calendar attendee delete", "calendar room delete"} {
		if !strings.Contains(string(content), "dws "+path+" [flags]") {
			t.Errorf("Calendar reference is missing %s", path)
		}
		cmd := exactCommandForTest(root, path)
		if cmd == nil || strings.TrimPrefix(cmd.CommandPath(), root.CommandPath()+" ") != path {
			t.Errorf("Calendar reference must use a canonical CLI path: %s", path)
		}
	}
}
