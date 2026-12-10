// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package app

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/cli"
)

func TestCrossPlatformCoverageContextCommandNames(t *testing.T) {
	data, err := os.ReadFile("testdata/context_command_names.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Primary   string   `json:"primary"`
		Hidden    bool     `json:"hidden"`
		Removed   []string `json:"removed"`
		Arguments []string `json:"arguments"`
	}
	if err := json.Unmarshal(data, &cases); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	t.Chdir(dir)
	t.Setenv("DWS_CONFIG_DIR", filepath.Join(dir, "config"))
	t.Cleanup(CloseFileLogger)
	t.Setenv("DWS_SCHEMA_CACHE_DIR", filepath.Join(dir, "schema"))
	t.Setenv("DO_NOT_TRACK", "1")
	for name, content := range map[string]string{
		"recommendations.json": `[]`,
		"article.md":           "# Synthetic fixture\n",
		"sources.json":         `[{"sourceType":"DOCUMENT","platform":"DINGTALK","sourceIds":["fixture-doc"]}]`,
	} {
		if err := os.WriteFile(name, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}

	root := newECTrialTestRoot()
	registry, err := cli.BuildEffectiveCommandRegistry(root)
	if err != nil {
		t.Fatal(err)
	}
	primaries := make(map[string]bool)
	for _, command := range registry.Commands {
		if strings.HasPrefix(command.PrimaryCLIPath, "ec ") {
			primaries[command.PrimaryCLIPath] = true
		}
	}
	runtime := &contextRuntime{
		flags: &GlobalFlags{DryRun: true},
		sessionFn: func(context.Context, string, []string) (contextSession, error) {
			t.Fatal("offline preview attempted to use a business session")
			return contextSession{}, nil
		},
	}
	for _, test := range cases {
		path := "ec " + test.Primary
		if primaries[path] == test.Hidden {
			t.Fatalf("unexpected primary Schema visibility for %s, hidden=%t", path, test.Hidden)
		}
		delete(primaries, path)
		t.Run(test.Primary, func(t *testing.T) {
			spec := registry.ByCLIPath[path]
			if len(spec.Aliases) != 0 {
				t.Fatalf("%s has Schema aliases: %v", path, spec.Aliases)
			}
			for _, removed := range test.Removed {
				oldPath := "ec " + removed
				if _, ok := registry.ByCLIPath[oldPath]; ok {
					t.Errorf("removed path still in Schema: %s", oldPath)
				}
				cmd, remaining, err := root.Find(strings.Fields(oldPath))
				if err == nil && cmd.Runnable() && len(remaining) == 0 {
					t.Errorf("removed path is still runnable: %s", oldPath)
				}
			}
			segments := strings.Fields(path)
			cmd, remaining, err := root.Find(segments)
			if err != nil || !cmd.Runnable() || cmd.Hidden != test.Hidden || len(remaining) != 0 || len(cmd.Aliases) != 0 {
				t.Fatalf("expected an exact runnable path: %s, %v %v", path, remaining, err)
			}
			help := executeHelpOutputWithRoot(t, newECTrialTestRoot(), append(segments, "--help")...)
			if !strings.Contains(help, "Usage:") {
				t.Fatalf("could not read Help for %s: %s", path, help)
			}
			if test.Arguments == nil {
				return // The init and SPEC lifecycle tests execute these locally.
			}
			argv := append(strings.Fields(test.Primary), test.Arguments...)
			got, exit := contextGuidanceRunRoot(t, runtime, append(argv, "--dry-run")...)
			if exit != 0 || got["outcome"] != "success" || got["dry_run"] != true {
				t.Fatalf("%s did not return a dry-run success: %v", path, got)
			}
		})
	}
	if len(primaries) != 0 {
		t.Fatalf("unreviewed primary Schema paths: %v", primaries)
	}
}
