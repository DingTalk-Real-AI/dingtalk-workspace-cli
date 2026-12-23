// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package main

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestRun(t *testing.T) {
	profile := filepath.Join(t.TempDir(), "coverage.out")
	body := "mode: atomic\nexample.com/project/internal/a.go:10.1,12.2 5 1\n"
	if err := os.WriteFile(profile, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	args := []string{
		"--overall-profile", profile,
		"--diff-profile", profile,
		"--base-ref", "base",
		"--module", "example.com/project",
		"--baseline-overall", "100",
		"--target", "80",
		"--enforce-overall-target=true",
	}
	loader := func(ref string) (map[string][]lineRange, error) {
		if ref != "base" {
			t.Fatalf("base ref=%q", ref)
		}
		return map[string][]lineRange{"internal/a.go": {{Start: 10, End: 12}}}, nil
	}
	var stdout, stderr bytes.Buffer
	if code := run(args, &stdout, &stderr, loader, nil); code != 0 {
		t.Fatalf("run code=%d stderr=%s", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "overall coverage: 100.0000%") || !strings.Contains(stdout.String(), "changed code coverage: 100.0000%") {
		t.Fatalf("unexpected output %q", stdout.String())
	}

	stderr.Reset()
	if code := run(nil, &stdout, &stderr, loader, nil); code != 2 {
		t.Fatalf("missing arguments code=%d, want 2", code)
	}
	stderr.Reset()
	badLoader := func(string) (map[string][]lineRange, error) { return nil, errors.New("diff failed") }
	if code := run(args, &stdout, &stderr, badLoader, nil); code != 2 || !strings.Contains(stderr.String(), "diff failed") {
		t.Fatalf("loader failure code=%d stderr=%q", code, stderr.String())
	}
}

func TestCrossPlatformCoverageRunDefaultsTo80Percent(t *testing.T) {
	profile := filepath.Join(t.TempDir(), "coverage.out")
	args := []string{
		"--changed-only", "--overall-floor", "75",
		"--diff-profile", profile, "--base-ref", "base", "--module", "example.com/project",
	}
	loader := func(string) (map[string][]lineRange, error) {
		return map[string][]lineRange{"internal/a.go": {{Start: 10, End: 13}}}, nil
	}
	for _, tc := range []struct {
		covered, missed int
		wantCode        int
	}{
		{8000, 2000, 0},
		{7999, 2001, 1},
	} {
		body := fmt.Sprintf("mode: atomic\nexample.com/project/internal/a.go:10.1,12.2 %d 1\nexample.com/project/internal/a.go:13.1,13.2 %d 0\n", tc.covered, tc.missed)
		if err := os.WriteFile(profile, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		var stdout, stderr bytes.Buffer
		code := run(args, &stdout, &stderr, loader, nil)
		if code != tc.wantCode || !strings.Contains(stdout.String(), "target 80.0000%") ||
			(code == 1 && !strings.Contains(stderr.String(), "changed code coverage 79.9900% is below target 80.0000%")) {
			t.Fatalf("covered %d: code=%d, stdout=%s stderr=%s", tc.covered, code, stdout.String(), stderr.String())
		}
	}
}

func TestCrossPlatformCoverageRunOverallThresholds(t *testing.T) {
	loader := func(string) (map[string][]lineRange, error) { return map[string][]lineRange{}, nil }
	for _, tc := range []struct {
		name    string
		covered int
		flags   []string
		failure string
	}{
		{"floor disabled by default", 7400, nil, ""},
		{"below floor despite tolerance", 7499, []string{"--overall-floor=75"}, "below floor 75.0000%"},
		{"at floor", 7500, []string{"--overall-floor=75"}, ""},
		{"above floor despite regression", 7600, []string{"--overall-floor=75"}, ""},
		{"strict regression", 7600, []string{"--enforce-overall-non-regression"}, "overall coverage regressed"},
		{"strict within tolerance", 8990, []string{"--enforce-overall-non-regression"}, ""},
		{"overall target independent of floor", 7600, []string{"--overall-floor=75", "--enforce-overall-target"}, "below target 80.0000%"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			profile := filepath.Join(t.TempDir(), "coverage.out")
			body := fmt.Sprintf("mode: atomic\nexample.com/project/a.go:1.1,1.2 %d 1\nexample.com/project/a.go:2.1,2.2 %d 0\n", tc.covered, 10000-tc.covered)
			if err := os.WriteFile(profile, []byte(body), 0o600); err != nil {
				t.Fatal(err)
			}
			args := []string{
				"--overall-profile", profile, "--diff-profile", profile,
				"--baseline-overall", "90", "--overall-tolerance", "0.1",
				"--base-ref", "base", "--module", "example.com/project",
			}
			var stdout, stderr bytes.Buffer
			code := run(append(args, tc.flags...), &stdout, &stderr, loader, nil)
			wantCode := 0
			if tc.failure != "" {
				wantCode = 1
			}
			if code != wantCode || !strings.Contains(stderr.String(), tc.failure) {
				t.Fatalf("code=%d, want %d, stderr=%s", code, wantCode, stderr.String())
			}
			trend := fmt.Sprintf("overall coverage: %.4f%% (merge-base 90.0000%%; delta %+.4fpp", float64(tc.covered)/100, float64(tc.covered-9000)/100)
			if !strings.Contains(stdout.String(), trend) || !strings.Contains(stdout.String(), "changed code coverage: n/a") {
				t.Fatalf("unexpected report: %s", stdout.String())
			}
		})
	}
}

func TestCrossPlatformCoverageRunRejectsInvalidOverallFloor(t *testing.T) {
	for _, value := range []string{"-1", "101", "NaN"} {
		var stderr bytes.Buffer
		code := run([]string{"--overall-floor", value}, &bytes.Buffer{}, &stderr, nil, nil)
		if code != 2 || !strings.Contains(stderr.String(), "--overall-floor") {
			t.Fatalf("floor %s: code=%d, stderr=%s", value, code, stderr.String())
		}
	}
}

func TestCrossPlatformCoverageRunEmptyScope(t *testing.T) {
	dir := t.TempDir()
	profile := func(name, body string) string {
		t.Helper()
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	empty := profile("empty.out", "mode: atomic\n")
	uncovered := profile("uncovered.out", "mode: atomic\nexample.org/main.go:1.1,1.2 1 0\n")
	zeroStatements := profile("zero.out", "mode: atomic\nexample.org/main.go:1.1,1.2 0 0\n")
	truncated := profile("truncated.out", "")
	invalid := profile("invalid.out", "mode: invalid\n")
	const belowFloor = "below floor 75.0000%"

	for _, tc := range []struct {
		name      string
		candidate string
		flags     []string
		changed   bool
		wantCode  int
		wantError string
	}{
		{"empty scope", empty, []string{"--baseline-profile", empty}, false, 0, ""},
		{"zero statement blocks", zeroStatements, []string{"--baseline-profile", zeroStatements}, false, 0, ""},
		{"nonempty raw baseline", empty, []string{"--baseline-profile", uncovered}, false, 1, belowFloor},
		{"numeric baseline", empty, []string{"--baseline-overall=90"}, false, 1, belowFloor},
		{"numeric zero baseline", empty, []string{"--baseline-overall=0"}, false, 1, belowFloor},
		{"changed production file", empty, []string{"--baseline-profile", empty}, true, 1, belowFloor},
		{"zero percent is measurable", uncovered, []string{"--baseline-profile", empty}, false, 1, belowFloor},
		{"explicit target still applies", empty, []string{"--baseline-profile", empty, "--enforce-overall-target"}, false, 1, "below target 80.0000%"},
		{"truncated candidate", truncated, []string{"--baseline-profile", empty}, false, 2, "empty coverage profile"},
		{"truncated baseline", empty, []string{"--baseline-profile", truncated}, false, 2, "empty coverage profile"},
		{"invalid header", invalid, []string{"--baseline-profile", empty}, false, 2, "invalid coverage profile line"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			args := []string{"--overall-profile", tc.candidate, "--diff-profile", tc.candidate,
				"--base-ref", "base", "--module", "example.org", "--overall-floor=75"}
			loader := func(string) (map[string][]lineRange, error) {
				if tc.changed {
					return map[string][]lineRange{"main.go": {{Start: 1, End: 1}}}, nil
				}
				return nil, nil
			}
			var stdout, stderr bytes.Buffer
			code := run(append(args, tc.flags...), &stdout, &stderr, loader, nil)
			if code != tc.wantCode || !strings.Contains(stderr.String(), tc.wantError) {
				t.Fatalf("code=%d, want %d; stdout=%s stderr=%s", code, tc.wantCode, stdout.String(), stderr.String())
			}
			if code == 0 && (!strings.Contains(stdout.String(), "overall coverage: n/a") ||
				!strings.Contains(stdout.String(), "changed code coverage: n/a")) {
				t.Fatalf("missing empty scope report: %s", stdout.String())
			}
			if tc.wantError != belowFloor && strings.Contains(stderr.String(), belowFloor) {
				t.Fatalf("unexpected floor failure: %s", stderr.String())
			}
		})
	}
}

func TestCrossPlatformCoverageRunEvaluatesBaselineProfileWithCandidateCoverageModel(t *testing.T) {
	profile := filepath.Join(t.TempDir(), "coverage.out")
	body := "mode: atomic\n" +
		"example.com/project/internal/a.go:10.1,12.2 5 0\n" +
		"example.com/project/internal/a.go:10.1,12.2 5 1\n" +
		"example.com/project/internal/a.go:20.1,22.2 5 0\n"
	if err := os.WriteFile(profile, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	baseline := filepath.Join(t.TempDir(), "baseline.out")
	baselineBody := body + "example.com/project/internal/deleted.go:1.1,2.2 100 1\n"
	if err := os.WriteFile(baseline, []byte(baselineBody), 0o600); err != nil {
		t.Fatal(err)
	}
	args := []string{
		"--overall-profile", profile,
		"--baseline-profile", baseline,
		"--diff-profile", profile,
		"--base-ref", "base",
		"--module", "example.com/project",
	}
	loader := func(string) (map[string][]lineRange, error) {
		return map[string][]lineRange{}, nil
	}
	var stdout, stderr bytes.Buffer
	if code := run(args, &stdout, &stderr, loader, nil); code != 0 {
		t.Fatalf("run code=%d stderr=%s", code, stderr.String())
	}
	// Candidate overall stays 50%; merge-base ignores the deleted 100%-covered
	// package so non-regression compares the shared file set only.
	if !strings.Contains(stdout.String(), "overall coverage: 50.0000% (merge-base 50.0000%") {
		t.Fatalf("shared-file baseline comparison failed: %q", stdout.String())
	}
}

func TestRunFailsClosedWhenBaselineProfileIsMissing(t *testing.T) {
	profile := filepath.Join(t.TempDir(), "coverage.out")
	body := "mode: atomic\nexample.com/project/internal/a.go:10.1,12.2 5 1\n"
	if err := os.WriteFile(profile, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	args := []string{
		"--overall-profile", profile,
		"--baseline-profile", filepath.Join(t.TempDir(), "missing.out"),
		"--diff-profile", profile,
		"--base-ref", "base",
		"--module", "example.com/project",
	}
	loader := func(string) (map[string][]lineRange, error) {
		return map[string][]lineRange{}, nil
	}
	var stdout, stderr bytes.Buffer
	if code := run(args, &stdout, &stderr, loader, nil); code != 2 {
		t.Fatalf("missing baseline profile code=%d, want 2; stdout=%s stderr=%s", code, stdout.String(), stderr.String())
	}
	if !strings.Contains(stderr.String(), "open coverage profile") {
		t.Fatalf("missing baseline profile did not fail closed: %q", stderr.String())
	}
}

func TestRunRejectsConflictingBaselineSources(t *testing.T) {
	args := []string{
		"--overall-profile", "candidate.out",
		"--baseline-profile", "baseline.out",
		"--baseline-overall", "100",
		"--diff-profile", "candidate.out",
		"--base-ref", "base",
		"--module", "example.com/project",
	}
	var stdout, stderr bytes.Buffer
	if code := run(args, &stdout, &stderr, nil, nil); code != 2 {
		t.Fatalf("conflicting baseline sources code=%d, want 2; stdout=%s stderr=%s", code, stdout.String(), stderr.String())
	}
	if !strings.Contains(stderr.String(), "either --baseline-profile or --baseline-overall, not both") {
		t.Fatalf("conflicting baseline sources were not rejected clearly: %q", stderr.String())
	}
}

func TestCrossPlatformCoverageRunUnionsRepeatedOverallProfiles(t *testing.T) {
	dir := t.TempDir()
	uncovered := filepath.Join(dir, "uncovered.out")
	covered := filepath.Join(dir, "covered.out")
	if err := os.WriteFile(uncovered, []byte("mode: atomic\nexample.com/project/internal/a.go:10.1,12.2 5 0\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(covered, []byte("mode: atomic\nexample.com/project/internal/a.go:10.1,12.2 5 1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	args := []string{
		"--overall-profile", uncovered,
		"--overall-profile", covered,
		"--diff-profile", uncovered,
		"--diff-profile", covered,
		"--base-ref", "base",
		"--module", "example.com/project",
		"--baseline-overall", "100",
		"--target", "80",
	}
	loader := func(string) (map[string][]lineRange, error) {
		return map[string][]lineRange{"internal/a.go": {{Start: 10, End: 12}}}, nil
	}
	var stdout, stderr bytes.Buffer
	if code := run(args, &stdout, &stderr, loader, nil); code != 0 {
		t.Fatalf("run code=%d stderr=%s", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "overall coverage: 100.0000%") || !strings.Contains(stdout.String(), "changed code coverage: 100.0000%") {
		t.Fatalf("repeated profiles were not unioned: %q", stdout.String())
	}
}

func TestCrossPlatformCoverageChangedPackageProbe(t *testing.T) {
	profile := filepath.Join(t.TempDir(), "probe.out")
	if err := os.WriteFile(profile, []byte("mode: atomic\nexample.org/pkg/a.go:2.1,2.15 1 1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	load := func(string) (map[string][]lineRange, error) {
		return map[string][]lineRange{"pkg/a.go": {{2, 2}}, "pkg/child/b.go": {{2, 2}}, "pkg/plain.go": {{2, 2}}}, nil
	}
	pkgArgs := []string{"--changed-package", "./pkg", "--module", "example.org", "--base-ref", "base", "--diff-profile", profile}
	var stdout, stderr bytes.Buffer
	if code := run(pkgArgs, &stdout, &stderr, load, nil); code != 2 || !strings.Contains(stderr.String(), "requires --changed-only") {
		t.Fatalf("overall gate accepted package scope: %d %s", code, stderr.String())
	}
	stderr.Reset()
	fileArgs := []string{"--changed-file", "pkg/a.go", "--module", "example.org", "--base-ref", "base", "--diff-profile", profile}
	if code := run(fileArgs, &stdout, &stderr, load, nil); code != 2 || !strings.Contains(stderr.String(), "--changed-file requires --changed-only") {
		t.Fatalf("overall gate accepted file scope: %d %s", code, stderr.String())
	}
	stdout.Reset()
	stderr.Reset()
	scopedArgs := append(append([]string{}, pkgArgs...), "--changed-file", "pkg/a.go", "--changed-only")
	if code := run(scopedArgs, &stdout, &stderr, load, nil); code != 0 || !strings.Contains(stdout.String(), "100.0000% (1 executable statements") {
		t.Fatalf("scoped gate: %d %s %s", code, stdout.String(), stderr.String())
	}
}

func TestRunChangedOnlyWithBuildableScope(t *testing.T) {
	profile := filepath.Join(t.TempDir(), "coverage.out")
	body := "mode: atomic\nexample.com/project/internal/a.go:10.1,12.2 5 1\n"
	if err := os.WriteFile(profile, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	args := []string{
		"--changed-only",
		"--scope-buildable",
		"--diff-profile", profile,
		"--base-ref", "base",
		"--module", "example.com/project",
		"--target", "80",
	}
	loader := func(string) (map[string][]lineRange, error) {
		return map[string][]lineRange{
			"internal/a.go":         {{Start: 10, End: 12}},
			"internal/a_windows.go": {{Start: 1, End: 3}},
		}, nil
	}
	buildableLoader := func() (map[string]bool, error) {
		return map[string]bool{"internal/a.go": true}, nil
	}
	var stdout, stderr bytes.Buffer
	if code := run(args, &stdout, &stderr, loader, buildableLoader); code != 0 {
		t.Fatalf("run code=%d stderr=%s", code, stderr.String())
	}
	if strings.Contains(stdout.String(), "overall coverage") || !strings.Contains(stdout.String(), "changed code coverage: 100.0000%") {
		t.Fatalf("unexpected changed-only output %q", stdout.String())
	}

	missingProfileScope := func() (map[string]bool, error) {
		return map[string]bool{"internal/a.go": true, "internal/a_windows.go": true}, nil
	}
	stdout.Reset()
	stderr.Reset()
	if code := run(args, &stdout, &stderr, loader, missingProfileScope); code != 1 || !strings.Contains(stderr.String(), "internal/a_windows.go") {
		t.Fatalf("missing native profile code=%d stderr=%q", code, stderr.String())
	}

	brokenScope := func() (map[string]bool, error) { return nil, errors.New("go list failed") }
	stdout.Reset()
	stderr.Reset()
	if code := run(args, &stdout, &stderr, loader, brokenScope); code != 2 || !strings.Contains(stderr.String(), "go list failed") {
		t.Fatalf("scope failure code=%d stderr=%q", code, stderr.String())
	}
}

func TestReadProfiles(t *testing.T) {
	path := filepath.Join(t.TempDir(), "coverage.out")
	if err := os.WriteFile(path, []byte("mode: set\nexample.com/project/internal/a.go:1.1,2.2 3 1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	blocks, err := readProfiles([]string{path}, "example.com/project")
	if err != nil {
		t.Fatal(err)
	}
	if len(blocks) != 1 ||
		blocks[0].File != "internal/a.go" ||
		blocks[0].StartColumn != 1 ||
		blocks[0].EndColumn != 2 ||
		blocks[0].Statements != 3 {
		t.Fatalf("blocks=%v", blocks)
	}
	if _, err := readProfiles([]string{filepath.Join(t.TempDir(), "missing")}, "example.com/project"); err == nil {
		t.Fatal("missing profile should fail")
	}
}

func TestParseChangedLinesRejectsInvalidHunk(t *testing.T) {
	_, err := parseChangedLines([]byte("+++ b/internal/a.go\n@@ invalid @@\n"))
	if err == nil {
		t.Fatal("invalid hunk should fail")
	}
}

func TestGitChangedLines(t *testing.T) {
	repository := t.TempDir()
	runGit := func(args ...string) string {
		t.Helper()
		command := exec.Command("git", args...)
		command.Dir = repository
		output, err := command.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, output)
		}
		return strings.TrimSpace(string(output))
	}
	runGit("init")
	runGit("config", "user.email", "coverage@example.com")
	runGit("config", "user.name", "Coverage Test")
	path := filepath.Join(repository, "a.go")
	if err := os.WriteFile(path, []byte("package sample\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	runGit("add", "a.go")
	runGit("commit", "-m", "base")
	base := runGit("rev-parse", "HEAD")
	if err := os.WriteFile(path, []byte("package sample\n\nfunc added() int { return 1 }\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	runGit("add", "a.go")
	runGit("commit", "-m", "change")
	if err := os.WriteFile(path, []byte("package sample\n\nfunc added() int { return 1 }\nfunc workingTree() int { return 2 }\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	previous, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(repository); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(previous) })
	changed, err := gitChangedLines(base)
	if err != nil {
		t.Fatal(err)
	}
	if len(changed["a.go"]) == 0 {
		t.Fatalf("changed lines=%v", changed)
	}
	last := changed["a.go"][len(changed["a.go"])-1]
	if last.End < 4 {
		t.Fatalf("working-tree line was not included: %v", changed["a.go"])
	}
}

func TestParseChangedLines(t *testing.T) {
	diff := []byte("diff --git a/internal/a.go b/internal/a.go\n+++ b/internal/a.go\n@@ -1,0 +2,3 @@\n+one\n+two\n+three\n" +
		"diff --git a/internal/a_test.go b/internal/a_test.go\n+++ b/internal/a_test.go\n@@ -0,0 +1,2 @@\n+test\n")
	got, err := parseChangedLines(diff)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string][]lineRange{"internal/a.go": {{Start: 2, End: 4}}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("parseChangedLines() = %#v, want %#v", got, want)
	}
}

func TestFilterChangedFiles(t *testing.T) {
	changed := map[string][]lineRange{
		"internal/a.go":         {{Start: 1, End: 2}},
		"internal/a_windows.go": {{Start: 3, End: 4}},
	}
	got := filterChangedFiles(changed, map[string]bool{"internal/a_windows.go": true})
	want := map[string][]lineRange{"internal/a_windows.go": {{Start: 3, End: 4}}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("filterChangedFiles() = %#v, want %#v", got, want)
	}
}

func TestEvaluateAllowsNonRegressionAndCoveredChanges(t *testing.T) {
	result := evaluate(gateInput{
		EnforceOverallNonRegression: true,
		Overall: []coverageBlock{
			{File: "internal/a.go", Statements: 8, Count: 1},
			{File: "internal/a.go", Statements: 2, Count: 0},
		},
		Diff: []coverageBlock{
			{File: "internal/a.go", StartLine: 10, EndLine: 12, Statements: 4, Count: 1},
			{File: "internal/a.go", StartLine: 20, EndLine: 22, Statements: 1, Count: 0},
		},
		Changed:         map[string][]lineRange{"internal/a.go": {{Start: 10, End: 22}}},
		BaselineOverall: 80,
		Target:          80,
	})
	if len(result.Failures) != 0 {
		t.Fatalf("unexpected failures: %v", result.Failures)
	}
	if result.ChangedCoverage != 80 {
		t.Fatalf("changed coverage = %.1f, want 80", result.ChangedCoverage)
	}
}

func TestCrossPlatformCoverageUnionsDuplicateCrossPackageCoverageBlocks(t *testing.T) {
	duplicate := coverageBlock{File: "internal/a.go", StartLine: 10, EndLine: 12, Statements: 4}
	covered := duplicate
	covered.Count = 3
	result := evaluate(gateInput{
		Overall: []coverageBlock{duplicate, covered},
		Diff:    []coverageBlock{duplicate, covered},
		Changed: map[string][]lineRange{"internal/a.go": {{Start: 10, End: 12}}},
		Target:  80,
	})
	if len(result.Failures) != 0 {
		t.Fatalf("duplicate blocks should be unioned: %v", result.Failures)
	}
	if result.Overall != 100 || result.ChangedCoverage != 100 || result.ChangedStatements != 4 {
		t.Fatalf("result = %#v, want one fully covered four-statement block", result)
	}
}

func TestCoverageKeepsDistinctBlocksOnTheSameLine(t *testing.T) {
	result := evaluate(gateInput{
		Diff: []coverageBlock{
			{
				File:        "internal/a.go",
				StartLine:   10,
				StartColumn: 1,
				EndLine:     10,
				EndColumn:   5,
				Statements:  1,
				Count:       1,
			},
			{
				File:        "internal/a.go",
				StartLine:   10,
				StartColumn: 6,
				EndLine:     10,
				EndColumn:   10,
				Statements:  1,
				Count:       0,
			},
		},
		Changed:     map[string][]lineRange{"internal/a.go": {{Start: 10, End: 10}}},
		Target:      100,
		ChangedOnly: true,
	})
	if result.ChangedCoverage != 50 || result.ChangedStatements != 2 {
		t.Fatalf("same-line blocks were collapsed: %#v", result)
	}
	if len(result.Failures) != 1 ||
		!strings.Contains(result.Failures[0], "changed code coverage 50.0000% is below target 100.0000%") {
		t.Fatalf("same-line uncovered block did not fail the gate: %v", result.Failures)
	}
}

func TestEvaluateAllowsMeasurementTolerance(t *testing.T) {
	result := evaluate(gateInput{
		EnforceOverallNonRegression: true,
		Overall:                     []coverageBlock{{Statements: 403, Count: 1}, {Statements: 597, Count: 0}},
		Changed:                     map[string][]lineRange{},
		BaselineOverall:             40.4,
		OverallTolerance:            0.1,
		Target:                      80,
	})
	if len(result.Failures) != 0 {
		t.Fatalf("measurement tolerance should allow 40.3%% vs 40.4%%: %v", result.Failures)
	}
}

func TestCrossPlatformCoverageFilterBlocksByFilesDropsDeletedPackages(t *testing.T) {
	if filtered := filterBlocksByFiles([]coverageBlock{{File: "internal/keep.go", Statements: 1, Count: 1}}, nil); filtered != nil {
		t.Fatalf("empty allowlist = %#v, want nil", filtered)
	}
	baseline := []coverageBlock{
		{File: "internal/keep.go", StartLine: 1, EndLine: 10, Statements: 50, Count: 1},
		{File: "internal/keep.go", StartLine: 11, EndLine: 20, Statements: 50, Count: 0},
		{File: "internal/deleted.go", StartLine: 1, EndLine: 40, Statements: 100, Count: 1},
	}
	currentFiles := profileFiles([]coverageBlock{
		{File: "internal/keep.go", StartLine: 1, EndLine: 8, Statements: 40, Count: 1},
	})
	filtered := filterBlocksByFiles(baseline, currentFiles)
	got := coveragePercent(filtered)
	if got != 50 {
		t.Fatalf("shared-file baseline = %.4f%%, want 50%% (deleted 100%%-covered package excluded)", got)
	}
	if len(profileFiles(filtered)) != 1 || !profileFiles(filtered)["internal/keep.go"] {
		t.Fatalf("filtered files = %#v, want only keep.go", profileFiles(filtered))
	}
}

func TestEvaluateDefaultsToZeroOverallTolerance(t *testing.T) {
	result := evaluate(gateInput{
		EnforceOverallNonRegression: true,
		Overall:                     []coverageBlock{{Statements: 403, Count: 1}, {Statements: 597, Count: 0}},
		Changed:                     map[string][]lineRange{},
		BaselineOverall:             40.4,
		OverallTolerance:            0,
		Target:                      100,
	})
	if len(result.Failures) != 1 ||
		!strings.Contains(result.Failures[0], "overall coverage regressed from 40.4000% to 40.3000%") {
		t.Fatalf("zero-tolerance regression failures = %v", result.Failures)
	}
}

func TestEvaluateRejectsRegressionHiddenByOneDecimalRounding(t *testing.T) {
	result := evaluate(gateInput{
		EnforceOverallNonRegression: true,
		Overall: []coverageBlock{
			{Statements: 1999, Count: 1},
			{Statements: 1, Count: 0},
		},
		Changed:         map[string][]lineRange{},
		BaselineOverall: 100,
		Target:          100,
	})
	if len(result.Failures) != 1 ||
		!strings.Contains(result.Failures[0], "overall coverage regressed from 100.0000% to 99.9500%") {
		t.Fatalf("sub-tenth regression failures = %v", result.Failures)
	}
}

func TestEvaluateRejectsChangedCoverageBelow100WithoutRounding(t *testing.T) {
	result := evaluate(gateInput{
		Diff: []coverageBlock{
			{File: "internal/a.go", StartLine: 1, EndLine: 1999, Statements: 1999, Count: 1},
			{File: "internal/a.go", StartLine: 2000, EndLine: 2000, Statements: 1, Count: 0},
		},
		Changed:     map[string][]lineRange{"internal/a.go": {{Start: 1, End: 2000}}},
		Target:      100,
		ChangedOnly: true,
	})
	if len(result.Failures) != 1 ||
		!strings.Contains(result.Failures[0], "changed code coverage 99.9500% is below target 100.0000%") {
		t.Fatalf("sub-100 changed-code failures = %v", result.Failures)
	}
}

func TestEvaluateFailsClosed(t *testing.T) {
	result := evaluate(gateInput{
		EnforceOverallNonRegression: true,
		Overall: []coverageBlock{
			{File: "internal/base.go", StartLine: 1, EndLine: 2, Statements: 10, Count: 1},
			{File: "internal/base.go", StartLine: 3, EndLine: 4, Statements: 10, Count: 0},
		},
		Diff:            []coverageBlock{{File: "internal/a.go", StartLine: 1, EndLine: 2, Statements: 2, Count: 0}},
		Changed:         map[string][]lineRange{"internal/a.go": {{Start: 1, End: 2}}, "internal/missing.go": {{Start: 1, End: 1}}},
		BaselineOverall: 54.2,
		Target:          80,
	})
	if len(result.Failures) != 3 {
		t.Fatalf("got failures %v, want overall, changed-code, and missing-profile failures", result.Failures)
	}
}

func TestEvaluateOverallTargetCanBeEnabled(t *testing.T) {
	result := evaluate(gateInput{
		Overall:         []coverageBlock{{Statements: 60, Count: 1}, {Statements: 40, Count: 0}},
		Diff:            []coverageBlock{},
		Changed:         map[string][]lineRange{},
		BaselineOverall: 54.2,
		Target:          80,
		EnforceOverall:  true,
	})
	if len(result.Failures) != 1 {
		t.Fatalf("failures = %v, want overall target failure", result.Failures)
	}
}

func TestCrossPlatformCoverageExemptNonExecutableFiles(t *testing.T) {
	changed := map[string][]lineRange{
		"internal/cli/gen.go":  {{Start: 1, End: 5}},
		"internal/cli/doc.go":  {{Start: 1, End: 2}},
		"internal/cli/code.go": {{Start: 10, End: 12}},
	}
	filtered, exempted := exemptNonExecutableFiles(changed, func(path string) bool {
		return path == "internal/cli/code.go"
	})
	want := map[string][]lineRange{"internal/cli/code.go": {{Start: 10, End: 12}}}
	if !reflect.DeepEqual(filtered, want) {
		t.Fatalf("filtered = %#v, want %#v", filtered, want)
	}
	// 豁免列表按字典序返回，供调用方日志化而非静默丢弃。
	if !reflect.DeepEqual(exempted, []string{"internal/cli/doc.go", "internal/cli/gen.go"}) {
		t.Fatalf("exempted = %v, want sorted exempted paths", exempted)
	}
}

func TestCrossPlatformCoverageFileHasExecutableStatements(t *testing.T) {
	dir := t.TempDir()
	write := func(name, source string) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(source), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	cases := []struct {
		name string
		path string
		want bool
	}{
		{
			name: "pragma-only file has no executable statements",
			path: write("gen.go", "// Comment only.\npackage cli\n\n//go:generate echo hi\n"),
			want: false,
		},
		{
			name: "function body counts as executable",
			path: write("code.go", "package cli\n\nfunc f() int { return 1 }\n"),
			want: true,
		},
		{
			name: "empty function body is not executable",
			path: write("empty.go", "package cli\n\nfunc f() {}\n"),
			want: false,
		},
		{
			name: "package-level function literal counts as executable",
			path: write("lit.go", "package cli\n\nvar f = func() int { return 1 }\n"),
			want: true,
		},
		{
			name: "missing file stays conservative",
			path: filepath.Join(dir, "nonexistent.go"),
			want: true,
		},
		{
			name: "unparsable file stays conservative",
			path: write("broken.go", "package cli\n\nfunc {{{\n"),
			want: true,
		},
	}
	for _, tc := range cases {
		if got := fileHasExecutableStatements(tc.path); got != tc.want {
			t.Errorf("%s: fileHasExecutableStatements() = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestCrossPlatformCoverageExemptGeneratedFiles(t *testing.T) {
	changed := map[string][]lineRange{
		"internal/cli/schemacachepb/schema_cache.pb.go": {{Start: 1, End: 100}},
		"internal/cli/schemaruntime/cache_codec.go":     {{Start: 10, End: 12}},
		"internal/cli/code.go":                          {{Start: 1, End: 5}},
	}
	filtered, exempted := exemptGeneratedFiles(changed, func(path string) bool {
		return path == "internal/cli/schemacachepb/schema_cache.pb.go"
	})
	want := map[string][]lineRange{
		"internal/cli/schemaruntime/cache_codec.go": {{Start: 10, End: 12}},
		"internal/cli/code.go":                      {{Start: 1, End: 5}},
	}
	if !reflect.DeepEqual(filtered, want) {
		t.Fatalf("filtered = %#v, want %#v", filtered, want)
	}
	if !reflect.DeepEqual(exempted, []string{"internal/cli/schemacachepb/schema_cache.pb.go"}) {
		t.Fatalf("exempted = %v, want sorted exempted paths", exempted)
	}
}

func TestCrossPlatformCoverageFileIsGenerated(t *testing.T) {
	dir := t.TempDir()
	write := func(name, source string) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(source), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	cases := []struct {
		name string
		path string
		want bool
	}{
		{
			name: "protoc-gen-go marker before package clause",
			path: write("schema_cache.pb.go", "// Code generated by protoc-gen-go. DO NOT EDIT.\n// versions:\n// \tprotoc-gen-go v1.33.0\n\npackage schemacachepb\n"),
			want: true,
		},
		{
			name: "marker after package clause is not generated",
			path: write("late.go", "package cli\n\n// Code generated by protoc-gen-go. DO NOT EDIT.\n\nfunc f() {}\n"),
			want: false,
		},
		{
			name: "hand-written file is not generated",
			path: write("code.go", "package cli\n\nfunc f() int { return 1 }\n"),
			want: false,
		},
		{
			name: "missing file is not generated",
			path: filepath.Join(dir, "nonexistent.go"),
			want: false,
		},
		{
			name: "unparsable file is not generated",
			path: write("broken.go", "package cli\n\nfunc {{{\n"),
			want: false,
		},
	}
	for _, tc := range cases {
		if got := fileIsGenerated(tc.path); got != tc.want {
			t.Errorf("%s: fileIsGenerated() = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestCrossPlatformCoverageRunLogsExemptedNonExecutableFiles(t *testing.T) {
	dir := t.TempDir()
	pragmaOnly := filepath.Join(dir, "gen.go")
	if err := os.WriteFile(pragmaOnly, []byte("// pragma carrier\npackage cli\n\n//go:generate echo hi\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	profile := filepath.Join(dir, "coverage.out")
	body := "mode: atomic\nexample.com/project/internal/a.go:10.1,12.2 5 1\n"
	if err := os.WriteFile(profile, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	args := []string{
		"--overall-profile", profile,
		"--diff-profile", profile,
		"--base-ref", "base",
		"--module", "example.com/project",
		"--baseline-overall", "100",
		"--target", "80",
	}
	loader := func(string) (map[string][]lineRange, error) {
		return map[string][]lineRange{
			"internal/a.go": {{Start: 10, End: 12}},
			pragmaOnly:      {{Start: 1, End: 4}},
		}, nil
	}
	var stdout, stderr bytes.Buffer
	if code := run(args, &stdout, &stderr, loader, nil); code != 0 {
		t.Fatalf("run code=%d stderr=%s", code, stderr.String())
	}
	if !strings.Contains(stderr.String(), "exempting "+pragmaOnly) {
		t.Fatalf("stderr = %q, want exemption log for pragma-only file", stderr.String())
	}
}

func TestCrossPlatformCoverageRunLogsExemptedGeneratedFiles(t *testing.T) {
	dir := t.TempDir()
	generated := filepath.Join(dir, "schema_cache.pb.go")
	if err := os.WriteFile(generated, []byte("// Code generated by protoc-gen-go. DO NOT EDIT.\npackage pb\n\nfunc Keep() { println(\"generated\") }\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	profile := filepath.Join(dir, "coverage.out")
	body := "mode: atomic\nexample.com/project/internal/a.go:10.1,12.2 5 1\n"
	if err := os.WriteFile(profile, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	args := []string{
		"--overall-profile", profile,
		"--diff-profile", profile,
		"--base-ref", "base",
		"--module", "example.com/project",
		"--baseline-overall", "100",
		"--target", "80",
	}
	loader := func(string) (map[string][]lineRange, error) {
		return map[string][]lineRange{
			"internal/a.go": {{Start: 10, End: 12}},
			generated:       {{Start: 1, End: 20}},
		}, nil
	}
	var stdout, stderr bytes.Buffer
	if code := run(args, &stdout, &stderr, loader, nil); code != 0 {
		t.Fatalf("run code=%d stderr=%s", code, stderr.String())
	}
	if !strings.Contains(stderr.String(), "exempting "+generated+" (generated code)") {
		t.Fatalf("stderr = %q, want generated-code exemption log", stderr.String())
	}
}

func TestCrossPlatformCoveragePhysicalPath(t *testing.T) {
	real := t.TempDir()
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(real, link); err != nil {
		t.Fatalf("symlink: %v", err)
	}
	expected, err := filepath.EvalSymlinks(real)
	if err != nil {
		t.Fatalf("EvalSymlinks(real): %v", err)
	}
	if got := physicalPath(link); got != expected {
		t.Fatalf("physicalPath(%q) = %q, want %q", link, got, expected)
	}
	missing := filepath.Join(t.TempDir(), "missing")
	if got := physicalPath(missing); got != missing {
		t.Fatalf("physicalPath(%q) = %q, want path returned unchanged", missing, got)
	}
}

func TestCrossPlatformCoverageGoListBuildableFilesIncludesSelfPackage(t *testing.T) {
	buildable, err := goListBuildableFiles()
	if err != nil {
		t.Fatalf("goListBuildableFiles: %v", err)
	}
	if !buildable["scripts/policy/coverage-gate/main.go"] {
		t.Fatalf("buildable files missing self package; sample keys: %v", firstKeys(buildable, 3))
	}
}

func TestCrossPlatformCoverageStringListFlagValue(t *testing.T) {
	var values stringList
	if values.String() != "" {
		t.Fatalf("empty String = %q", values.String())
	}
	if err := values.Set("a"); err != nil {
		t.Fatal(err)
	}
	if err := values.Set("b"); err != nil {
		t.Fatal(err)
	}
	if values.String() != "a,b" {
		t.Fatalf("String = %q, want a,b", values.String())
	}
}

func TestCrossPlatformCoverageRunAllowsOmittingBaselineWhenNonRegressionDisabled(t *testing.T) {
	dir := t.TempDir()
	writeProfile := func(name, body string) string {
		t.Helper()
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	passing := writeProfile("passing.out", "mode: atomic\n"+
		"example.com/project/internal/a.go:10.1,12.2 8 1\n"+
		"example.com/project/internal/a.go:13.1,14.2 2 0\n")
	belowFloor := writeProfile("below-floor.out", "mode: atomic\n"+
		"example.com/project/internal/a.go:10.1,12.2 7 1\n"+
		"example.com/project/internal/a.go:13.1,14.2 3 0\n")
	empty := writeProfile("empty.out", "mode: atomic\n")

	t.Run("enforces floor and changed target without baseline", func(t *testing.T) {
		args := []string{
			"--overall-profile", passing,
			"--diff-profile", passing,
			"--base-ref", "base",
			"--module", "example.com/project",
			"--overall-floor", "75",
			"--target", "80",
		}
		loader := func(string) (map[string][]lineRange, error) {
			return map[string][]lineRange{"internal/a.go": {{Start: 10, End: 14}}}, nil
		}
		var stdout, stderr bytes.Buffer
		if code := run(args, &stdout, &stderr, loader, nil); code != 0 {
			t.Fatalf("code=%d stderr=%s", code, stderr.String())
		}
		if !strings.Contains(stdout.String(), "overall coverage: 80.0000% (merge-base skipped; floor 75.0000%") {
			t.Fatalf("unexpected stdout: %q", stdout.String())
		}
		if !strings.Contains(stdout.String(), "changed code coverage: 80.0000%") {
			t.Fatalf("unexpected changed coverage stdout: %q", stdout.String())
		}
	})

	t.Run("fails below overall floor without baseline", func(t *testing.T) {
		args := []string{
			"--overall-profile", belowFloor,
			"--diff-profile", belowFloor,
			"--base-ref", "base",
			"--module", "example.com/project",
			"--overall-floor", "75",
		}
		loader := func(string) (map[string][]lineRange, error) {
			return map[string][]lineRange{}, nil
		}
		var stdout, stderr bytes.Buffer
		if code := run(args, &stdout, &stderr, loader, nil); code != 1 || !strings.Contains(stderr.String(), "below floor 75.0000%") {
			t.Fatalf("code=%d stdout=%s stderr=%s", code, stdout.String(), stderr.String())
		}
	})

	t.Run("empty scoped profile without baseline skips floor when no production files changed", func(t *testing.T) {
		args := []string{
			"--overall-profile", empty,
			"--diff-profile", empty,
			"--base-ref", "base",
			"--module", "example.com/project",
			"--overall-floor", "75",
		}
		loader := func(string) (map[string][]lineRange, error) {
			return map[string][]lineRange{}, nil
		}
		var stdout, stderr bytes.Buffer
		if code := run(args, &stdout, &stderr, loader, nil); code != 0 {
			t.Fatalf("code=%d stdout=%s stderr=%s", code, stdout.String(), stderr.String())
		}
		if !strings.Contains(stdout.String(), "overall coverage: n/a (no changed production files or statements in profile; merge-base skipped; overall floor skipped)") {
			t.Fatalf("unexpected empty scope stdout: %q", stdout.String())
		}
	})

	t.Run("empty scoped profile without baseline still fails when production file changed", func(t *testing.T) {
		args := []string{
			"--overall-profile", empty,
			"--diff-profile", empty,
			"--base-ref", "base",
			"--module", "example.com/project",
			"--overall-floor", "75",
		}
		loader := func(string) (map[string][]lineRange, error) {
			return map[string][]lineRange{"internal/a.go": {{Start: 10, End: 12}}}, nil
		}
		var stdout, stderr bytes.Buffer
		if code := run(args, &stdout, &stderr, loader, nil); code != 1 ||
			!strings.Contains(stderr.String(), "below floor 75.0000%") ||
			!strings.Contains(stderr.String(), "missing from coverage profiles") {
			t.Fatalf("code=%d stdout=%s stderr=%s", code, stdout.String(), stderr.String())
		}
	})

	t.Run("rejects missing baseline when non-regression enforcement is enabled", func(t *testing.T) {
		args := []string{
			"--overall-profile", passing,
			"--diff-profile", passing,
			"--base-ref", "base",
			"--module", "example.com/project",
			"--enforce-overall-non-regression=true",
		}
		var stdout, stderr bytes.Buffer
		if code := run(args, &stdout, &stderr, nil, nil); code != 2 ||
			!strings.Contains(stderr.String(), "--enforce-overall-non-regression") {
			t.Fatalf("code=%d stdout=%s stderr=%s", code, stdout.String(), stderr.String())
		}
	})
}

func firstKeys(m map[string]bool, n int) []string {
	keys := make([]string, 0, n)
	for key := range m {
		keys = append(keys, key)
		if len(keys) == n {
			break
		}
	}
	return keys
}
