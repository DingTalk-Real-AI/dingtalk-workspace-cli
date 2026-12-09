// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package scripts_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestSupportingCoverage(t *testing.T) {
	root := testPackagePlanRoot(t)
	repo := newChangedTestPackagesRepository(t)
	for path, body := range map[string]string{
		".gitignore":                             "coverage*.txt\n",
		"skills/embed.go":                        "package skills\nimport _ \"embed\"\n//go:embed multi/dingtalk-drive/SKILL.md\nvar document string\n",
		"skills/multi/dingtalk-drive/SKILL.md":   "Drive commands\n",
		"internal/helpers/helpers.go":            "package helpers\nimport _ \"example.com/fixture/skills\"\nfunc Value() int { return 1 }\n",
		"internal/shortcut/drive/operations.go":  "package drive\nimport \"example.com/fixture/internal/helpers\"\nfunc Value() int {return helpers.Value()}\n",
		"internal/shortcut/builtin/builtin.go":   "package builtin\nimport \"example.com/fixture/internal/shortcut/drive\"\nvar _ = drive.Value\n",
		"internal/app/app.go":                    "package app\nimport _ \"example.com/fixture/internal/shortcut/builtin\"\n",
		"internal/shortcut/usage/reader.go":      "package usage\n",
		"internal/shortcut/usage/reader_test.go": "package usage_test\nimport (\"testing\"; \"example.com/fixture/internal/shortcut/drive\")\nfunc TestCrossPlatformCoverageUsage(t *testing.T) { drive.Value() }\n",
		"internal/helpers/nested/other.go":       "package nested\n",
		"internal/shortcut/unrelated/other.go":   "package unrelated\nimport _ \"example.com/fixture/skills\"\n",
	} {
		writeChangedTestPackagesFixture(t, repo, path, body)
	}
	base := commitChangedTestPackagesFixture(t, repo, "cross-package fixture")

	// Record actual test invocations and inject failures in planning or the early-exit probe.
	bin := t.TempDir()
	goBin, err := exec.LookPath("go")
	if err != nil {
		t.Fatal(err)
	}
	err = os.WriteFile(filepath.Join(bin, "go"), []byte(`#!/bin/sh
if [ "$1" = list ] && [ "$2" = -test ]; then
  case "$GRAPH" in empty) exit 0;; failed) exit 1;; esac
fi
if [ "$1" = run ] && [ "$GRAPH" = probe-error ]; then exit 2; fi
if [ "$1" = test ]; then printf '%s\n' "$*" >> "$ARGS"; fi
exec "$REAL_GO" "$@"
`), 0o755)
	if err != nil {
		t.Fatal(err)
	}
	run := func(t *testing.T, baseRef, head, graph, cover, targets string) {
		t.Helper()
		log := filepath.Join(t.TempDir(), "args")
		summary := filepath.Join(t.TempDir(), "summary")
		cmd := exec.Command("python3", filepath.Join(root, "scripts/ci/run-supporting-coverage.py"))
		cmd.Dir = repo
		cmd.Env = append(os.Environ(), "PATH="+bin+":"+os.Getenv("PATH"), "REAL_GO="+goBin, "ARGS="+log, "GRAPH="+graph,
			"COVERAGE_BASE_REF="+baseRef, "COVERAGE_HEAD_REF="+head, "GITHUB_STEP_SUMMARY="+summary)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("supporting coverage: %v\n%s", err, out)
		}
		got, err := os.ReadFile(log)
		if cover == "" {
			if !os.IsNotExist(err) {
				t.Fatalf("unexpected go test: %s (%v)", got, err)
			}
			data, err := os.ReadFile(filepath.Join(repo, "coverage-shortcut.txt"))
			if err != nil || string(data) != "mode: atomic\n" {
				t.Fatalf("empty profile = %q (%v)", data, err)
			}
		} else {
			want := "test -count=1 -run ^(TestAllShortcuts|TestCrossPlatformCoverage) -coverpkg=" + cover + " -coverprofile=coverage-shortcut.txt -covermode=atomic " + targets
			lines := strings.Split(strings.TrimSpace(string(got)), "\n")
			if err != nil || lines[0] != want {
				t.Fatalf("got %s (%v)\nwant %s", got, err, want)
			}
			if graph == "probe-error" || graph == "app-needed" {
				if len(lines) != 4 || !strings.Contains(string(got), "-list ") ||
					strings.Count(string(got), "-covermode=atomic ./internal/app") != 2 ||
					!strings.Contains(string(got), "^(TestCrossPlatformCoverageApp)$") ||
					!strings.Contains(string(got), "^(TestCrossPlatformCoverageAppSchema)$") {
					t.Fatalf("expected two isolated app partitions: %s", got)
				}
				checker := filepath.Join(root, "scripts/policy/coverage-gate/main.go")
				runChangedTestPackagesCommand(t, repo, "go", "run", checker, "--changed-only",
					"--module", "example.com/fixture", "--base-ref", baseRef, "--diff-profile", "coverage-shortcut.txt")
			} else if len(lines) != 1 {
				t.Fatalf("unexpected extra tests: %s", got)
			}
		}
		if data, err := os.ReadFile(summary); err != nil || len(data) == 0 {
			t.Fatalf("missing step summary: %v", err)
		}
	}

	t.Run("outside scope and test-only changes", func(t *testing.T) {
		writeChangedTestPackagesFixture(t, repo, ".github/workflows/ci.yml", "name: CI\n")
		writeChangedTestPackagesFixture(t, repo, "internal/cli/run.go", "package cli\nfunc Run() int { return 1 }\n")
		writeChangedTestPackagesFixture(t, repo, "internal/app/app_test.go", "package app\n")
		writeChangedTestPackagesFixture(t, repo, "internal/helpers/nested/other.go", "package nested\n// revised\n")
		head := commitChangedTestPackagesFixture(t, repo, "no cross-scope production change")
		run(t, base, head, "", "", "")

		checker := filepath.Join(t.TempDir(), "coverage-gate")
		runChangedTestPackagesCommand(t, root, "go", "build", "-o", checker, "./scripts/policy/coverage-gate")
		writeChangedTestPackagesFixture(t, repo, "coverage.txt", "mode: atomic\nexample.com/fixture/internal/cli/run.go:2.16,2.28 1 1\n")
		out := runChangedTestPackagesCommand(t, repo, checker, "--base-ref", base, "--module", "example.com/fixture",
			"--overall-profile", "coverage.txt", "--baseline-overall", "100", "--diff-profile", "coverage.txt", "--diff-profile", "coverage-shortcut.txt")
		if !strings.Contains(out, "changed code coverage: 100.0000% (1 executable statements") {
			t.Fatal(out)
		}
		// A header-only supplement supplies no evidence for an executable change.
		cmd := exec.Command(checker, "--changed-only", "--base-ref", base, "--module", "example.com/fixture",
			"--diff-profile", "coverage-shortcut.txt")
		cmd.Dir = repo
		if out, err := cmd.CombinedOutput(); err == nil || !strings.Contains(string(out), "missing from coverage profiles: internal/cli/run.go") {
			t.Fatalf("empty profile alone should fail the changed-code gate: %v\n%s", err, out)
		}
	})

	const consumers = "./internal/shortcut/builtin ./internal/shortcut/drive ./internal/shortcut/usage"
	const full = "./internal/app ./internal/helpers ./internal/shortcut/..."
	previous := strings.TrimSpace(runChangedTestPackagesCommand(t, repo, "git", "rev-parse", "HEAD"))
	writeChangedTestPackagesFixture(t, repo, "internal/shortcut/drive/extra.go", "package drive\nconst Extra = true\n")
	head := commitChangedTestPackagesFixture(t, repo, "drive change")
	t.Run("drive includes external test consumer", func(t *testing.T) { run(t, previous, head, "", "./internal/shortcut/drive", consumers) })
	for _, scenario := range []struct{ name, base, graph string }{
		{"unresolvable base", "unknown-revision", ""},
		{"unresolved merge base", "", ""},
		{"dependency command failed", previous, "failed"},
		{"empty target set", previous, "empty"},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			run(t, scenario.base, head, scenario.graph, strings.ReplaceAll(full, " ", ","), full)
		})
	}

	writeChangedTestPackagesFixture(t, repo, "internal/helpers/extra.go", "package helpers\nconst Extra = true\n")
	next := commitChangedTestPackagesFixture(t, repo, "helpers change")
	t.Run("helpers includes all transitive consumers", func(t *testing.T) {
		run(t, head, next, "", "./internal/helpers", "./internal/helpers "+consumers)
	})
	t.Run("drive and embedded skill change", func(t *testing.T) {
		writeChangedTestPackagesFixture(t, repo, "internal/shortcut/drive/operations.go", "package drive\nimport \"example.com/fixture/internal/helpers\"\nfunc Value() int { return 2 * helpers.Value() }\n")
		writeChangedTestPackagesFixture(t, repo, "skills/multi/dingtalk-drive/SKILL.md", "Updated drive commands\n")
		writeChangedTestPackagesFixture(t, repo, "internal/cli/run.go", "package cli\nfunc Run() int { return 2 }\n")
		writeChangedTestPackagesFixture(t, repo, "internal/shortcut/drive/excluded.go", "//go:build fixture_disabled_tag\n\npackage drive\nfunc Excluded() int { return 1 }\n")
		mixed := commitChangedTestPackagesFixture(t, repo, "drive implementation and embedded skill")
		run(t, next, mixed, "", "./internal/shortcut/drive", consumers)
	})
	previous = strings.TrimSpace(runChangedTestPackagesCommand(t, repo, "git", "rev-parse", "HEAD"))
	t.Run("app alone reuses current full coverage", func(t *testing.T) {
		writeChangedTestPackagesFixture(t, repo, "internal/app/only.go", "package app\nfunc Only() int { return 1 }\n")
		head = commitChangedTestPackagesFixture(t, repo, "app only")
		run(t, previous, head, "", "", "")
	})
	t.Run("app fills the missing changed statement", func(t *testing.T) {
		writeChangedTestPackagesFixture(t, repo, "internal/shortcut/drive/operations.go", "package drive\nimport \"example.com/fixture/internal/helpers\"\nfunc Value() int { return 3 * helpers.Value() }\nfunc AppOnly() int { return 9 }\n")
		writeChangedTestPackagesFixture(t, repo, "internal/app/app_test.go", `package app
import ("testing"; "example.com/fixture/internal/shortcut/drive")
func TestCrossPlatformCoverageApp(t *testing.T) { drive.AppOnly() }
func TestCrossPlatformCoverageAppSchema(t *testing.T) {}
func TestUnrelated(t *testing.T) { t.Fatal("unexpected unrelated test") }
`)
		mixed := commitChangedTestPackagesFixture(t, repo, "two changed statements with different consumers")
		run(t, head, mixed, "app-needed", "./internal/shortcut/drive", consumers)
		run(t, head, mixed, "probe-error", "./internal/shortcut/drive", consumers)
	})
}
