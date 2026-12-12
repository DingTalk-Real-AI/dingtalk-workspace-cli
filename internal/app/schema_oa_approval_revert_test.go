// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package app

import (
	"bytes"
	"encoding/json"
	"testing"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/cli"
)

// Regression for #1406: oa approval revert-task / revert-activities were
// executable but absent from runtime Schema, so Agents gating writes on
// effect could never use them.
func TestCrossPlatformCoverageOAApprovalRevertCommandsReachRuntimeSchema(t *testing.T) {
	tests := []struct {
		cliPath      string
		canonical    string
		effect       string
		risk         string
		confirmation string
		params       []string
	}{
		{
			cliPath:      "oa approval revert-activities",
			canonical:    "oa.get_inst_revert_activities",
			effect:       "read",
			risk:         "low",
			confirmation: "not_required",
			params:       []string{"task-id"},
		},
		{
			cliPath:      "oa approval revert-task",
			canonical:    "oa.revert_task",
			effect:       "write",
			risk:         "medium",
			confirmation: "not_required",
			params:       []string{"instance-id", "task-id", "target-activity-id", "action", "remark"},
		},
	}

	exclusions, err := cli.ReviewedRuntimeSchemaExclusions()
	if err != nil {
		t.Fatal(err)
	}
	for _, exclusion := range exclusions {
		for _, test := range tests {
			if exclusion.CLIPath == test.cliPath {
				t.Fatalf("%s must not remain in runtime Schema exclusions", test.cliPath)
			}
		}
	}

	for _, test := range tests {
		t.Run(test.cliPath, func(t *testing.T) {
			root := NewRootCommand()
			meta, ok := cli.ResolveMeta(test.cliPath)
			if !ok {
				t.Fatalf("ResolveMeta(%q) not found", test.cliPath)
			}
			if meta.Identity.Canonical != test.canonical {
				t.Fatalf("canonical = %q, want %q", meta.Identity.Canonical, test.canonical)
			}
			if meta.Safety.Effect != test.effect || meta.Safety.Risk != test.risk || meta.Safety.Confirmation != test.confirmation {
				t.Fatalf("safety = %#v, want effect=%s risk=%s confirmation=%s", meta.Safety, test.effect, test.risk, test.confirmation)
			}

			var stdout, stderr bytes.Buffer
			root.SetOut(&stdout)
			root.SetErr(&stderr)
			root.SetArgs([]string{"schema", "--cli-path", test.cliPath, "--compact", "--format", "json"})
			if err := root.Execute(); err != nil {
				t.Fatalf("schema --cli-path %q: %v; %s", test.cliPath, err, stderr.String())
			}
			var payload map[string]any
			if err := json.Unmarshal(stdout.Bytes(), &payload); err != nil {
				t.Fatal(err)
			}
			if payload["canonical_path"] != test.canonical || payload["cli_path"] != test.cliPath {
				t.Fatalf("schema canonical=%v cli_path=%v", payload["canonical_path"], payload["cli_path"])
			}
			if payload["effect"] != test.effect || payload["confirmation"] != test.confirmation {
				t.Fatalf("schema effect=%v confirmation=%v", payload["effect"], payload["confirmation"])
			}
			parameters, _ := payload["parameters"].(map[string]any)
			if len(parameters) != len(test.params) {
				t.Fatalf("parameters = %v, want %v", parameters, test.params)
			}
			for _, name := range test.params {
				if _, ok := parameters[name]; !ok {
					t.Fatalf("parameter %q missing: %v", name, parameters)
				}
			}
		})
	}
}
