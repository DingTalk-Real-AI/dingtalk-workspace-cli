// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

func TestRunSkillCommandCheck(t *testing.T) {
	root := testCommandRoot()
	directory := t.TempDir()
	skills := filepath.Join(directory, "skills", "multi", "dingtalk-misc")
	if err := os.MkdirAll(skills, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(skills, "SKILL.md")
	body := "Use `dws auth login`.\nUse `dws auth login` again.\nUse `dws auth bogus-command`.\n"
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	if code := run(directory, root, &stdout, &stderr); code != 1 {
		t.Fatalf("invalid command code=%d stderr=%s", code, stderr.String())
	}
	if !strings.Contains(stderr.String(), "SKILL.md:3") || !strings.Contains(stderr.String(), "command path does not exist") {
		t.Fatalf("unexpected failure %q", stderr.String())
	}

	body = "Use `dws auth login`.\n占位写法 `dws <cmd> --help`.\n禁止使用 `dws auth bogus-command`.\n"
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	stdout.Reset()
	stderr.Reset()
	if code := run(directory, testCommandRoot(), &stdout, &stderr); code != 0 {
		t.Fatalf("valid commands code=%d stderr=%s", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "ok (1 executable command paths)") {
		t.Fatalf("unexpected success output %q", stdout.String())
	}

	stderr.Reset()
	if code := run(filepath.Join(directory, "missing"), testCommandRoot(), &stdout, &stderr); code != 2 {
		t.Fatalf("missing skills code=%d, want 2", code)
	}
}

func TestExtractReferences(t *testing.T) {
	directory := t.TempDir()
	markdown := filepath.Join(directory, "sample.md")
	body := "Inline `dws auth login`.\n```sh\n$ dws schema \"dev app create\"\nnot a command\n```\n❌ `dws bogus`\n"
	if err := os.WriteFile(markdown, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(directory, "ignored.txt"), []byte("dws bogus"), 0o600); err != nil {
		t.Fatal(err)
	}
	refs, err := extractReferences(directory)
	if err != nil {
		t.Fatal(err)
	}
	if len(refs) != 2 || refs[0].Line != 1 || refs[1].Line != 3 {
		t.Fatalf("references=%v", refs)
	}
}

func TestShellFieldsAndFailureFormatting(t *testing.T) {
	got := shellFields(`dws schema "dev app create" 'single value' escaped\ value`)
	want := []string{"dws", "schema", "dev app create", "single value", "escaped value"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("shellFields()=%v, want %v", got, want)
	}
	root := t.TempDir()
	ref := commandRef{File: filepath.Join(root, "skills", "SKILL.md"), Line: 7, Text: "dws bogus"}
	wantFailure := filepath.Join("skills", "SKILL.md") + ":7: `dws bogus`: missing"
	if got := formatFailure(root, ref, "missing"); got != wantFailure {
		t.Fatalf("formatFailure()=%q, want %q", got, wantFailure)
	}
	if !isAntiPatternLine("这是错误命令 dws bogus") || isAntiPatternLine("dws auth login") {
		t.Fatal("anti-pattern marker detection is incorrect")
	}
}

func testCommandRoot() *cobra.Command {
	root := &cobra.Command{Use: "dws", Args: cobra.NoArgs}
	auth := &cobra.Command{Use: "auth", Args: cobra.NoArgs}
	auth.AddCommand(&cobra.Command{Use: "login", Aliases: []string{"signin"}})
	root.AddCommand(auth, &cobra.Command{Use: "schema [path]", Args: cobra.MaximumNArgs(1)})
	return root
}

func TestParseReferenceExtractsCommandPath(t *testing.T) {
	path, flags, skip := parseReference(`dws doc read --node <DOC_ID> --format json`)
	if skip || path != "dws doc read" {
		t.Fatalf("parseReference() = %q, skip=%v", path, skip)
	}
	if len(flags) != 2 || flags[0] != "format" || flags[1] != "node" {
		t.Fatalf("flags = %v", flags)
	}
}

func TestParseReferenceSkipsCombinedDocumentationNotation(t *testing.T) {
	if _, _, skip := parseReference(`dws doc create/update --content-format jsonml`); !skip {
		t.Fatal("combined create/update notation should not be treated as an executable command")
	}
}

func TestParseReferenceSkipsShellComposition(t *testing.T) {
	if _, _, skip := parseReference(`dws A & dws B & wait`); !skip {
		t.Fatal("shell composition should not be treated as an executable command")
	}
}

func TestResolveCommandReference(t *testing.T) {
	root := &cobra.Command{Use: "dws", Args: cobra.NoArgs}
	auth := &cobra.Command{Use: "auth", Args: cobra.NoArgs}
	auth.AddCommand(&cobra.Command{Use: "login", Aliases: []string{"signin"}})
	sheet := &cobra.Command{Use: "sheet", Args: cobra.NoArgs}
	sheet.AddCommand(&cobra.Command{Use: "read"})
	root.AddCommand(
		auth,
		sheet,
		&cobra.Command{Use: "schema [path]", Args: cobra.MaximumNArgs(1)},
		&cobra.Command{Use: "plugin-info <name>", Args: cobra.ExactArgs(1)},
	)

	tests := []struct {
		name string
		path string
		want commandResolution
	}{
		{name: "existing leaf", path: "dws auth login", want: resolutionValid},
		{name: "existing group", path: "dws auth", want: resolutionValid},
		{name: "top-level alias", path: "dws auth signin", want: resolutionValid},
		{name: "missing top-level command", path: "dws bogus-command", want: resolutionInvalid},
		{name: "missing nested command", path: "dws auth bogus-command", want: resolutionInvalid},
		{name: "top-level placeholder", path: "dws <cmd>", want: resolutionSkip},
		{name: "nested placeholder", path: "dws sheet <command>", want: resolutionSkip},
		{name: "quoted positional argument", path: "dws schema dev app create", want: resolutionValid},
		{name: "leaf positional argument", path: "dws plugin-info example", want: resolutionValid},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := resolveCommandReference(root, test.path); got != test.want {
				t.Fatalf("resolveCommandReference(%q) = %d, want %d", test.path, got, test.want)
			}
		})
	}
}

func TestCrossPlatformCoveragePublicFlagIssue(t *testing.T) {
	root := testCommandRoot()
	login, _, err := root.Find([]string{"auth", "login"})
	if err != nil {
		t.Fatal(err)
	}
	login.Flags().String("public", "", "public input")
	login.Flags().String("legacy", "", "legacy input")
	login.PersistentFlags().String("command-persistent", "", "command persistent input")
	root.PersistentFlags().String("global", "", "global input")
	if err := login.Flags().MarkHidden("legacy"); err != nil {
		t.Fatal(err)
	}

	if issue := publicFlagIssue(root, "dws auth login", []string{"public"}); issue != "" {
		t.Fatalf("public flag rejected: %s", issue)
	}
	if issue := publicFlagIssue(root, "dws auth login", []string{"command-persistent"}); issue != "" {
		t.Fatalf("command persistent flag rejected: %s", issue)
	}
	if issue := publicFlagIssue(root, "dws auth login", []string{"legacy"}); !strings.Contains(issue, "--legacy is hidden") {
		t.Fatalf("hidden flag issue = %q", issue)
	}
	if issue := publicFlagIssue(root, "dws auth login", []string{"missing"}); !strings.Contains(issue, "--missing does not exist") {
		t.Fatalf("missing flag issue = %q", issue)
	}
	if issue := publicFlagIssue(root, "dws auth login", []string{"global"}); issue != "" {
		t.Fatalf("persistent flag rejected: %s", issue)
	}
	parentLocal := &cobra.Command{Use: "parent"}
	parentLocal.Flags().String("parent-local", "", "not inherited")
	child := &cobra.Command{Use: "child", RunE: func(*cobra.Command, []string) error { return nil }}
	parentLocal.AddCommand(child)
	root.AddCommand(parentLocal)
	if issue := publicFlagIssue(root, "dws parent child", []string{"parent-local"}); !strings.Contains(issue, "--parent-local does not exist") {
		t.Fatalf("parent local flag issue = %q", issue)
	}
	if issue := publicFlagIssue(root, "dws command-that-does-not-exist", []string{"missing"}); issue != "" {
		t.Fatalf("invalid command should be handled by path validation, got flag issue: %s", issue)
	}
	if flag := commandFlag(nil, "missing"); flag != nil {
		t.Fatalf("nil command returned flag: %#v", flag)
	}
}

func TestCrossPlatformCoverageEnforceVisibleFlags(t *testing.T) {
	root := t.TempDir()
	chat := filepath.Join(root, "skills", "multi", "dingtalk-chat", "references", "chat.md")
	if !enforceVisibleFlags(root, chat) {
		t.Fatal("chat multi skill must enforce visible flags")
	}
	for _, path := range []string{
		filepath.Join(root, "skills", "multi", "dingtalk-aitable", "SKILL.md"),
		filepath.Join(root, "skills", "multi", "dingtalk-aitable", "references", "record.md"),
	} {
		if !enforceVisibleFlags(root, path) || qualifiedShortcutProduct(path) != "aitable" {
			t.Fatalf("aitable flag audit skipped: %s", path)
		}
	}
	if qualifiedShortcutProduct(filepath.Join(root, "skills", "multi", "dingtalk-aitable-extra", "SKILL.md")) != "" {
		t.Fatal("sibling product was incorrectly matched")
	}
	if enforceVisibleFlags(root, filepath.Join(root, "skills", "multi", "dingtalk-calendar", "SKILL.md")) {
		t.Fatal("calendar skill unexpectedly enforces product-specific flag checks")
	}
}

func TestCrossPlatformCoverageAitableSkillFlagReferences(t *testing.T) {
	docPath := "skills/multi/dingtalk-aitable"
	directory := t.TempDir()
	path := filepath.Join(directory, filepath.FromSlash(docPath))
	if err := os.MkdirAll(path, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(path, "SKILL.md"), []byte("Use `+record-query --all --max-records 100`; 当前无 `+record-create`，当前没有 `+no-create`，不要猜 `+import-csv`.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	refs, err := extractReferences(filepath.Join(directory, "skills", "multi"))
	if err != nil || len(refs) != 1 || refs[0].Text != "dws aitable +record-query --all --max-records 100" {
		t.Fatalf("references: %#v / %v", refs, err)
	}
	root := &cobra.Command{Use: "dws"}
	product := &cobra.Command{Use: "aitable"}
	query := &cobra.Command{Use: "+record-query", Run: func(*cobra.Command, []string) {}}
	query.Flags().Bool("all", false, "")
	query.Flags().Int("max-records", 10000, "")
	product.AddCommand(query)
	root.AddCommand(product)
	var stdout, stderr bytes.Buffer
	if code := run(directory, root, &stdout, &stderr); code != 0 {
		t.Fatalf("valid flags rejected: %s", &stderr)
	}
	if err := query.Flags().MarkHidden("all"); err != nil {
		t.Fatal(err)
	}
	stderr.Reset()
	if code := run(directory, root, &stdout, &stderr); code != 1 || !strings.Contains(stderr.String(), "--all is hidden") {
		t.Fatalf("hidden flag accepted: %s", &stderr)
	}
	if err := os.WriteFile(filepath.Join(path, "SKILL.md"), []byte("Use `+record-query --missing value`.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	stderr.Reset()
	if code := run(directory, root, &stdout, &stderr); code != 1 || !strings.Contains(stderr.String(), "--missing does not exist") {
		t.Fatalf("missing flag accepted: %s", &stderr)
	}
}

func TestCrossPlatformCoverageExtractReferencesQualifiesChatShortcutSnippets(t *testing.T) {
	directory := t.TempDir()
	chat := filepath.Join(directory, "skills", "multi", "dingtalk-chat")
	if err := os.MkdirAll(chat, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(
		filepath.Join(chat, "SKILL.md"),
		[]byte("Use `+chat-create --name <name> --member-query <members>`.\n"),
		0o600,
	); err != nil {
		t.Fatal(err)
	}

	refs, err := extractReferences(filepath.Join(directory, "skills", "multi"))
	if err != nil {
		t.Fatal(err)
	}
	if len(refs) != 1 || refs[0].Text != "dws chat +chat-create --name <name> --member-query <members>" {
		t.Fatalf("chat shortcut refs = %#v", refs)
	}
}

func TestCrossPlatformCoverageExtractReferencesSkipsNonShortcutPlusSnippets(t *testing.T) {
	directory := t.TempDir()
	path := filepath.Join(directory, "skills", "multi", "dingtalk-aitable")
	if err := os.MkdirAll(path, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(path, "SKILL.md"), []byte("时区 `+08:00`，命令 `+record-query --all`。\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	refs, err := extractReferences(filepath.Join(directory, "skills", "multi"))
	if err != nil || len(refs) != 1 || refs[0].Text != "dws aitable +record-query --all" {
		t.Fatalf("non-command plus snippet was extracted: %#v / %v", refs, err)
	}
}

func TestCrossPlatformCoverageRunRejectsHiddenFlagInLaterChatReference(t *testing.T) {
	root := testCommandRoot()
	login, _, err := root.Find([]string{"auth", "login"})
	if err != nil {
		t.Fatal(err)
	}
	login.Flags().String("public", "", "public input")
	login.Flags().String("legacy", "", "legacy input")
	if err := login.Flags().MarkHidden("legacy"); err != nil {
		t.Fatal(err)
	}

	directory := t.TempDir()
	skills := filepath.Join(directory, "skills", "multi", "dingtalk-chat")
	if err := os.MkdirAll(skills, 0o755); err != nil {
		t.Fatal(err)
	}
	body := "Use `dws auth login --public value`.\nUse `dws auth login --legacy value`.\n"
	if err := os.WriteFile(filepath.Join(skills, "SKILL.md"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	if code := run(directory, root, &stdout, &stderr); code != 1 {
		t.Fatalf("hidden flag code=%d stderr=%s", code, stderr.String())
	}
	if !strings.Contains(stderr.String(), "--legacy is hidden") {
		t.Fatalf("missing hidden flag failure: %s", stderr.String())
	}
}

func TestCrossPlatformCoverageRunRejectsMissingFlagInChatReference(t *testing.T) {
	root := testCommandRoot()
	directory := t.TempDir()
	skills := filepath.Join(directory, "skills", "multi", "dingtalk-chat")
	if err := os.MkdirAll(skills, 0o755); err != nil {
		t.Fatal(err)
	}
	body := "Use `dws auth login --removed value`.\n"
	if err := os.WriteFile(filepath.Join(skills, "SKILL.md"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	if code := run(directory, root, &stdout, &stderr); code != 1 {
		t.Fatalf("missing flag code=%d stderr=%s", code, stderr.String())
	}
	if !strings.Contains(stderr.String(), "--removed does not exist") {
		t.Fatalf("missing flag failure: %s", stderr.String())
	}
}

func TestIsPlaceholder(t *testing.T) {
	for _, token := range []string{"<cmd>", "<子命令>", "[optional]"} {
		if !isPlaceholder(token) {
			t.Errorf("isPlaceholder(%q) = false, want true", token)
		}
	}
	for _, token := range []string{"cmd", "<cmd", "cmd>", "[optional"} {
		if isPlaceholder(token) {
			t.Errorf("isPlaceholder(%q) = true, want false", token)
		}
	}
}

func TestSchemaProjectionIssue(t *testing.T) {
	testCrossPlatformCoverageSchemaProjectionIssue(t)
}

func TestCrossPlatformCoverageSchemaProjectionIssue(t *testing.T) {
	testCrossPlatformCoverageSchemaProjectionIssue(t)

	root := testCommandRoot()
	directory := t.TempDir()
	skills := filepath.Join(directory, "skills", "multi", "dingtalk-misc")
	if err := os.MkdirAll(skills, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(skills, "SKILL.md")
	body := "Use `dws schema calendar`.\n"
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	if code := run(directory, root, &stdout, &stderr); code != 1 {
		t.Fatalf("schema projection failure code=%d stderr=%s", code, stderr.String())
	}
	if !strings.Contains(stderr.String(), "--compact") {
		t.Fatalf("expected compact guidance, got %q", stderr.String())
	}
}

func testCrossPlatformCoverageSchemaProjectionIssue(t *testing.T) {
	t.Helper()
	tests := []struct {
		command string
		wantErr bool
	}{
		{command: `dws schema`, wantErr: false},
		{command: `dws schema --all --format json`, wantErr: false},
		{command: `dws schema calendar`, wantErr: true},
		{command: `dws schema calendar --summary`, wantErr: false},
		{command: `dws schema "calendar event create" -f json`, wantErr: true},
		{command: `dws schema "calendar event create" --compact -f json`, wantErr: false},
		{command: `dws schema --cli-path "chat +messages-send" --compact --format json`, wantErr: false},
		{command: `dws schema --cli-path="chat +messages-send" --jq '.parameters'`, wantErr: false},
		{command: `dws schema --cli-path="chat +messages-send" --jq='.parameters'`, wantErr: false},
		{command: `dws schema "ding message send" --fields parameters`, wantErr: false},
		{command: `dws schema "ding message send" --fields=parameters`, wantErr: false},
		{command: `dws schema calendar --format=json`, wantErr: true},
		{command: `dws schema calendar -v`, wantErr: true},
		{command: `dws doc read --node <DOC_ID>`, wantErr: false},
	}
	for _, test := range tests {
		t.Run(test.command, func(t *testing.T) {
			if got := schemaProjectionIssue(test.command); (got != "") != test.wantErr {
				t.Fatalf("schemaProjectionIssue() = %q, wantErr=%v", got, test.wantErr)
			}
		})
	}
}
