//go:build skill_verify
// +build skill_verify

// Package skill_static_test verifies that every `dws ...` command example
// referenced in skill documentation can actually be dispatched by the
// open-source dws CLI command tree.
//
// Build tag rationale: this is a repository-wide documentation audit and is
// intentionally opt-in rather than part of every package's unit-test loop.
// Run explicitly with: `go test -tags skill_verify ./test/skill_static/...`
//
// Layer A of the skill verification matrix:
//  1. Every backtick `dws ...` command in skills/**/*.md is parsed.
//  2. For each, the sub-command path (tokens before first --flag) is
//     checked against the Cobra tree constructed from the current source.
//  3. Registered aliases are accepted; unknown descendants are rejected.
//  4. Flags in recursively discovered multi-skill docs are checked against
//     the registered leaf command. Skill docs include bad-case
//     examples and are path-checked only.
//
// The test deliberately tolerates a small whitelist of intentional
// anti-pattern references (e.g. "dws minutes detail" appearing in the
// 「高频错误命令对照表」 column of a 错例 → 正解 table). Anything else
// must dispatch cleanly.
package skill_static_test

import (
	"bufio"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/app"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/cli"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/pkg/cmdutil"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

var (
	backtickCmd = regexp.MustCompile("`(dws\\s+[^`]+?)`")

	// Sub-paths intentionally referenced as anti-pattern examples
	// (kept in docs to guide LLMs away from common hallucinations).
	antiPatternAllowlist = map[string]bool{
		"dws api describe":          true, // OpenAPI escape-hatch docs explicitly say this subcommand does not exist.
		"dws api search":            true, // Discovery uses the official llms.txt hierarchy, not a local API catalog.
		"dws calendar list":         true, // calendar.md: "CLI doesn't have this; do not invent it"
		"dws minutes detail":        true, // minutes.md anti-pattern table
		"dws minutes info":          true, // (top-level, not under `get`)
		"dws minutes summary":       true,
		"dws minutes transcribe":    true, // minutes.md anti-pattern table: LLM 凭印象编造的子命令，正解是 `get transcription`
		"dws minutes transcription": true,
		"dws report inbox":          true, // explicit "禁止编造" warnings
		"dws skill add":             true, // backward-compat stub, exists but not in Available Commands
		"dws skill find":            true, // backward-compat stub
	}

	// Full command lines intentionally shown as wrong usage inside fenced
	// 「错误示例」 blocks (kept in docs to steer LLMs away from hallucinated
	// flags). Matched against the exact extracted command text.
	antiPatternExactCommands = map[string]bool{
		"dws report inbox list --start-date 2026-05-04 --end-date 2026-05-11 --format json": true, // report.md: 禁止 --start-date/--end-date
		"dws report inbox list --date 2026-05-11 --format json":                             true, // report.md: 禁止 --date
	}

	// Commands in this set are runnable leaves whose following token is a
	// positional argument rather than another Cobra subcommand.
	positionalLeafCommands = map[string]bool{
		"dws schema": true,
	}

	// Argument-like tokens the parser should not mistake for sub-commands.
	dateLikeRe = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}`)
)

func repoRoot(t *testing.T) string {
	t.Helper()
	_, here, _, _ := runtime.Caller(0)
	// test/skill_static/skill_static_test.go → repo root
	return filepath.Clean(filepath.Join(filepath.Dir(here), "..", ".."))
}

func appendMultiReferenceMarkdown(files []string, multiRoot string) ([]string, error) {
	err := filepath.WalkDir(multiRoot, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() || !strings.EqualFold(filepath.Ext(path), ".md") {
			return nil
		}
		rel, err := filepath.Rel(multiRoot, path)
		if err != nil {
			return err
		}
		parts := strings.Split(filepath.ToSlash(rel), "/")
		if len(parts) >= 3 && parts[1] == "references" {
			files = append(files, path)
		}
		return nil
	})
	return files, err
}

type cmdRef struct {
	File string
	Line int
	Cmd  string
}

// extractCommands scans skills/multi/**/*.md for every `dws ...` command reference:
// inline-backtick commands in prose, plus command lines inside fenced ``` code
// blocks (lines whose trimmed text starts with an optional "$ " prefix
// followed by "dws "). Backslash-continuation lines inside fenced blocks are
// joined before parsing so multi-line invocations audit as one command.
func extractCommands(root string) ([]cmdRef, error) {
	multiRoot := filepath.Join(root, "skills", "multi")
	files, err := filepath.Glob(filepath.Join(multiRoot, "*", "SKILL.md"))
	if err != nil {
		return nil, err
	}
	files, err = appendMultiReferenceMarkdown(files, multiRoot)
	if err != nil {
		return nil, err
	}
	var refs []cmdRef
	for _, f := range files {
		data, err := readFile(f)
		if err != nil {
			return nil, err
		}
		var lines []string
		scanner := bufio.NewScanner(strings.NewReader(data))
		scanner.Buffer(make([]byte, 1024*1024), 1024*1024*4)
		for scanner.Scan() {
			lines = append(lines, scanner.Text())
		}
		inFence := false
		for i := 0; i < len(lines); i++ {
			lineNo := i + 1
			trimmed := strings.TrimSpace(lines[i])
			if strings.HasPrefix(trimmed, "```") {
				inFence = !inFence
				continue
			}
			if !inFence {
				matches := backtickCmd.FindAllStringSubmatch(lines[i], -1)
				for _, m := range matches {
					cmd := strings.TrimSpace(m[1])
					if shouldSkip(cmd) {
						continue
					}
					refs = append(refs, cmdRef{File: f, Line: lineNo, Cmd: cmd})
				}
				continue
			}
			// Inside a fenced block: only lines that *start* with an
			// (optionally "$ "-prefixed) dws invocation are commands;
			// everything else is illustrative output.
			cmdText := strings.TrimPrefix(trimmed, "$ ")
			if !strings.HasPrefix(cmdText, "dws ") {
				continue
			}
			// Join backslash-continuation lines into one logical command.
			for strings.HasSuffix(cmdText, "\\") && i+1 < len(lines) {
				next := strings.TrimSpace(lines[i+1])
				if strings.HasPrefix(next, "```") {
					break
				}
				cmdText = strings.TrimSuffix(cmdText, "\\")
				cmdText = strings.TrimSpace(cmdText) + " " + next
				i++
			}
			cmdText = strings.TrimSpace(cmdText)
			// Strip a trailing inline shell comment ("dws ...  # 说明") so the
			// annotation text is not parsed as flags or positional arguments.
			if idx := strings.Index(cmdText, " # "); idx >= 0 {
				cmdText = strings.TrimSpace(cmdText[:idx])
			}
			if shouldSkip(cmdText) {
				continue
			}
			refs = append(refs, cmdRef{File: f, Line: lineNo, Cmd: cmdText})
		}
	}
	return refs, nil
}

func readFile(p string) (string, error) {
	b, err := os.ReadFile(p)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

// anglePlaceholderRe matches any <...> placeholder. We check raw cmd because
// placeholders with spaces (e.g. <url 或 dentryUuid>) confuse word-based
// parsing — easier to reject upfront.
var anglePlaceholderRe = regexp.MustCompile(`<[^>]*>`)

func shouldSkip(cmd string) bool {
	if strings.HasPrefix(cmd, "dws dev ") || cmd == "dws dev" {
		// dev (product id: devapp) is a target MCP-discovered command tree. Until the MCP product
		// is published into the open-source registry, validate its Agent routing
		// through test/skill_tests.md rather than static cobra dispatch.
		return true
	}
	if strings.Contains(cmd, "[flags]") || strings.Contains(cmd, "[command]") {
		return true
	}
	if strings.Contains(cmd, "|") || strings.Contains(cmd, "$(") || strings.Contains(cmd, " & ") {
		return true
	}
	if strings.Contains(cmd, "...") || strings.Contains(cmd, " > ") {
		return true
	}
	// Markdown optional-flag notation like `[--limit <1-20>]` or `[--yes]`
	// confuses word-based parsing. Treat any "[--" as a templated example.
	if strings.Contains(cmd, "[--") {
		return true
	}
	// Replace placeholders with a safe token, then check sub-path portion
	// for any remaining noise. If the placeholder contains spaces it would
	// already have polluted word-based parsing — easier to skip entirely.
	if anglePlaceholderRe.MatchString(cmd) {
		// Allow only commands where placeholder is entirely inside flag values
		// (after first " --"). Sub-path tokens (before first --flag) must be clean.
		idx := strings.Index(cmd, " --")
		if idx < 0 {
			return true // no --flag, but has <>, so whole cmd is templated
		}
		if anglePlaceholderRe.MatchString(cmd[:idx]) {
			return true
		}
		// Placeholder inside flag values is fine — but if it spans spaces,
		// our word-based parser would break. Detect spaces inside any <...>.
		for _, m := range anglePlaceholderRe.FindAllString(cmd, -1) {
			if strings.Contains(m, " ") {
				return true
			}
		}
	}
	// Reject "/" or "*" within sub-path tokens.
	subPart := cmd
	if idx := strings.Index(cmd, " --"); idx >= 0 {
		subPart = cmd[:idx]
	}
	for _, t := range strings.Fields(subPart) {
		if strings.Contains(t, "/") || strings.Contains(t, "*") {
			return true
		}
	}
	return false
}

// quotedRe matches double-quoted substrings (possibly with spaces inside).
var quotedRe = regexp.MustCompile(`"[^"]*"`)

// parseSubPath returns (sub-path, leaf, flags). sub-path is tokens up to but
// not including the first --flag and any clearly-non-subcommand token.
func parseSubPath(cmd string) (subPath, leaf string, flags []string) {
	// Collapse "quoted strings" to a single placeholder so word-split works.
	cmd = quotedRe.ReplaceAllString(cmd, "__QUOTED__")
	tokens := strings.Fields(cmd)
	var subTokens []string
	for i := 0; i < len(tokens); i++ {
		t := tokens[i]
		if strings.HasPrefix(t, "--") || (strings.HasPrefix(t, "-") && len(t) > 1 && !strings.ContainsAny(string(t[1]), "0123456789")) {
			// flag, take name before '='
			flags = append(flags, strings.SplitN(t, "=", 2)[0])
			// skip its value if present
			if i+1 < len(tokens) && !strings.HasPrefix(tokens[i+1], "-") {
				i++
			}
			continue
		}
		if len(subTokens) == 0 && t != "dws" {
			break // doesn't start with dws → not a real cmd
		}
		if positionalLeafCommands[strings.Join(subTokens, " ")] {
			break
		}
		// Stop sub-path on noise tokens
		if dateLikeRe.MatchString(t) || strings.Contains(t, "/") || strings.Contains(t, "*") {
			break
		}
		subTokens = append(subTokens, t)
	}
	if len(subTokens) < 2 {
		return "", "", flags
	}
	subPath = strings.Join(subTokens, " ")
	leaf = subTokens[len(subTokens)-1]
	return subPath, leaf, flags
}

func TestParseSubPathStopsAtSchemaPathArgument(t *testing.T) {
	subPath, leaf, _ := parseSubPath("dws schema event.consume")
	if subPath != "dws schema" || leaf != "schema" {
		t.Fatalf("parseSubPath() = (%q, %q), want (%q, %q)", subPath, leaf, "dws schema", "schema")
	}
}

// exactCommand walks the current source tree's Cobra command graph without
// executing a subprocess. Aliases are accepted because they dispatch to the
// same registered command at runtime.
func exactCommand(root *cobra.Command, sub string) *cobra.Command {
	tokens := strings.Fields(strings.TrimPrefix(sub, "dws "))
	current := root
	for i, token := range tokens {
		var next *cobra.Command
		for _, child := range current.Commands() {
			if child.Name() == token || child.HasAlias(token) {
				next = child
				break
			}
		}
		if next == nil {
			// Once a runnable command is reached, remaining non-flag tokens are
			// positional arguments rather than descendants. A command that has
			// registered child commands treats an unknown next token as a
			// misspelled subcommand, not a positional argument. For true
			// leaves, validate positionals with the command's Cobra Args
			// contract when one is present.
			if current.Runnable() {
				if len(current.Commands()) > 0 {
					return nil
				}
				args := tokens[i:]
				if current.Args == nil || current.Args(current, args) == nil {
					return current
				}
			}
			return nil
		}
		current = next
	}
	return current
}

// commandHasFlag mirrors runtime dispatch semantics (handlers/semantic_alias):
// only "--" long tokens reach flag lookup and the generated alias layer;
// multi-character single-dash tokens like "-limit" are not long flags at
// runtime and must stay rejected. Alias resolution happens once on the morphed
// name and the canonical target must be a real registered flag. Blocked
// aliases are never in the Aliases map and stay rejected.
func commandHasFlag(command *cobra.Command, flag string) bool {
	command.InitDefaultHelpFlag()
	switch {
	case strings.HasPrefix(flag, "--"):
		raw := strings.TrimPrefix(flag, "--")
		if raw == "" {
			return false
		}
		if hasRegisteredFlag(command, raw) {
			return true
		}
		entry, ok := cli.LookupParamAlias(command.CommandPath())
		if !ok {
			return false
		}
		target, isAlias := entry.ResolveAlias(cmdutil.Morph(raw))
		return isAlias && hasRegisteredFlag(command, target)
	case strings.HasPrefix(flag, "-") && len(flag) == 2:
		return hasRegisteredShorthand(command, flag[1:])
	default:
		return false
	}
}

// hasRegisteredFlag matches runtime flag lookup, which normalizes names through
// cmdutil.Morph: a token spelling resolves to any registered flag with the
// same morphed name (e.g. --agentCode vs a flag registered as "agentCode" or
// "agent-code").
func hasRegisteredFlag(command *cobra.Command, name string) bool {
	if command.Flags().Lookup(name) != nil ||
		command.PersistentFlags().Lookup(name) != nil ||
		command.InheritedFlags().Lookup(name) != nil {
		return true
	}
	morphed := cmdutil.Morph(name)
	for _, fs := range []*pflag.FlagSet{command.Flags(), command.PersistentFlags(), command.InheritedFlags()} {
		matched := false
		fs.VisitAll(func(f *pflag.Flag) {
			if cmdutil.Morph(f.Name) == morphed {
				matched = true
			}
		})
		if matched {
			return true
		}
	}
	return false
}

func hasRegisteredShorthand(command *cobra.Command, name string) bool {
	return command.Flags().ShorthandLookup(name) != nil ||
		command.PersistentFlags().ShorthandLookup(name) != nil ||
		command.InheritedFlags().ShorthandLookup(name) != nil
}

func availableCommands(root *cobra.Command, sub string) []string {
	tokens := strings.Fields(strings.TrimPrefix(sub, "dws "))
	if len(tokens) > 0 {
		tokens = tokens[:len(tokens)-1]
	}
	parent := root
	for _, token := range tokens {
		next := exactCommand(parent, "dws "+token)
		if next == nil {
			return nil
		}
		parent = next
	}
	var names []string
	for _, child := range parent.Commands() {
		names = append(names, child.Name())
	}
	return names
}

func TestSkillCommandsDispatch(t *testing.T) {
	repo := repoRoot(t)
	// Keep command-tree construction isolated from the developer's plugins and
	// macOS Keychain while validating the open-source surface.
	t.Setenv("HOME", t.TempDir())
	t.Setenv("DWS_CONFIG_DIR", t.TempDir())
	t.Setenv("DWS_DISABLE_KEYCHAIN", "1")
	t.Setenv("DWS_KEYCHAIN_DIR", t.TempDir())
	commandRoot := app.NewRootCommand()

	refs, err := extractCommands(repo)
	if err != nil {
		t.Fatalf("extract: %v", err)
	}
	t.Logf("Extracted %d command references from skill docs", len(refs))

	type failure struct {
		ref    cmdRef
		reason string
	}
	var fails []failure
	seen := map[string]bool{} // dedupe identical sub-path and flag sets

	for _, r := range refs {
		if antiPatternExactCommands[r.Cmd] {
			continue
		}
		sub, _, flags := parseSubPath(r.Cmd)
		if sub == "" {
			continue
		}
		if antiPatternAllowlist[sub] {
			continue
		}
		key := sub + "|" + strings.Join(flags, ",") + "|" + r.File
		if seen[key] {
			continue
		}
		seen[key] = true
		if command := exactCommand(commandRoot, sub); command != nil {
			var unknownFlags []string
			if strings.Contains(filepath.ToSlash(r.File), "/skills/multi/") {
				for _, flag := range flags {
					if !commandHasFlag(command, flag) {
						unknownFlags = append(unknownFlags, flag)
					}
				}
			}
			if len(unknownFlags) > 0 {
				fails = append(fails, failure{ref: r, reason: fmt.Sprintf("unknown flags for `%s`: %v", sub, unknownFlags)})
			}
			continue
		}
		tokens := strings.Fields(sub)
		if len(tokens) < 2 {
			continue
		}
		parent := strings.Join(tokens[:len(tokens)-1], " ")
		leaf := tokens[len(tokens)-1]
		available := availableCommands(commandRoot, sub)
		fails = append(fails, failure{ref: r, reason: fmt.Sprintf("`%s` not in Available Commands of `%s`: %v", leaf, parent, available)})
	}

	if len(fails) == 0 {
		t.Logf("✓ All extracted commands dispatch cleanly (sub-paths registered, anti-patterns whitelisted)")
		return
	}

	// Format failure report
	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("Found %d skill-doc commands that don't dispatch in the current open-source dws command tree:\n\n", len(fails)))
	for _, f := range fails {
		rel, _ := filepath.Rel(repo, f.ref.File)
		sb.WriteString(fmt.Sprintf("  ❌ %s:%d\n     cmd: %s\n     reason: %s\n\n", rel, f.ref.Line, f.ref.Cmd, f.reason))
	}
	t.Fatal(sb.String())
}

// TestCommandHasFlagAliasSemantics pins commandHasFlag to the runtime's
// semantic-alias behavior: generated aliases resolve once for "--" long tokens
// onto real registered flags, multi-character single-dash tokens never reach
// the long-flag layer, and blocked aliases stay rejected.
func TestCommandHasFlagAliasSemantics(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("DWS_CONFIG_DIR", t.TempDir())
	t.Setenv("DWS_DISABLE_KEYCHAIN", "1")
	t.Setenv("DWS_KEYCHAIN_DIR", t.TempDir())
	command := exactCommand(app.NewRootCommand(), "dws todo +get-related-tasks")
	if command == nil {
		t.Fatal("dws todo +get-related-tasks not found in command tree")
	}
	tests := []struct {
		flag string
		want bool
	}{
		{"--max-items", true},     // canonical registered flag
		{"--limit", true},         // generated alias resolving to --max-items
		{"--todo-status", true},   // generated alias resolving to --status
		{"-limit", false},         // multi-char single-dash token is not a long flag at runtime
		{"--role", false},         // blocked alias must stay rejected
		{"--no-such-flag", false}, // unknown long flag
		{"-s", false},             // unregistered shorthand
	}
	for _, tc := range tests {
		if got := commandHasFlag(command, tc.flag); got != tc.want {
			t.Errorf("commandHasFlag(%q) = %v, want %v", tc.flag, got, tc.want)
		}
	}
}
