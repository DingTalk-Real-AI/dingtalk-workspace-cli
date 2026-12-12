package app

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	dwserrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/skillprovenance"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/skillstate"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/testseam"
)

func TestSkillSetupCommandRegistered(t *testing.T) {
	root := buildSkillCommand()
	var found bool
	for _, sub := range root.Commands() {
		if sub.Name() == "setup" {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("dws skill setup not registered as subcommand")
	}
}

func TestCrossPlatformCoverageSkillSetupRejectsRetiredMode(t *testing.T) {
	for _, tc := range []struct {
		name, flag, env, want string
	}{
		{"flag", "mono", "", "--mode: mono 模式已退役"},
		{"env", "", " MONO ", "DWS_SKILL_MODE: mono 模式已退役"},
		{"env with explicit multi", "multi", "mono", "DWS_SKILL_MODE: mono 模式已退役"},
		{"unsupported value", "hybrid", "", "仅支持 multi"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("DWS_SKILL_MODE", tc.env)
			testseam.Swap(t, &skillSetupResolveSource, func(string) (string, func(), error) {
				t.Fatal("invalid mode reached source resolution")
				return "", nil, nil
			})
			cmd := skillSetupCoverageCommand(t, tc.flag, true)
			err := cmd.RunE(cmd, nil)
			var validation *dwserrors.Error
			if !errors.As(err, &validation) || validation.ExitCode() != dwserrors.ExitCodeValidation ||
				!strings.Contains(err.Error(), tc.want) {
				t.Fatalf("expected validation error %q, got %v", tc.want, err)
			}
		})
	}
}

func TestCrossPlatformCoverageSkillSetupRejectsLegacyBundleSource(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{"dws", "mono", "multi"} {
		dir := filepath.Join(root, name)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte("old dws Skill"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if got, err := resolveSkillSetupSource(root); got != "" || err == nil {
		t.Fatalf("legacy bundle resolved as a product Skill source: %q, %v", got, err)
	}
}

// TestCrossPlatformCoverageSkillSetupExamplesDoNotBypassConfirmation guards
// the P1 review finding: copyable examples must preview or enter the normal
// confirmation path, never carry the scripting-only confirmation bypass.
func TestCrossPlatformCoverageSkillSetupExamplesDoNotBypassConfirmation(t *testing.T) {
	cmd := newSkillSetupCommand()
	var examples []string
	for _, line := range strings.Split(cmd.Example, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		examples = append(examples, line)
		if strings.Contains(line, "--yes") {
			t.Fatalf("skill setup example bypasses confirmation: %q", line)
		}
	}
	if len(examples) != 2 || !strings.Contains(examples[0], "--dry-run") || strings.Contains(examples[1], "--dry-run") {
		t.Fatalf("examples must show preview then interactive confirmation: %v", examples)
	}
}

func TestCrossPlatformCoverageSkillSetupHelpDescribesFullUpgradeRefresh(t *testing.T) {
	help := newSkillSetupCommand().Long
	for _, want := range []string{"每次 dws upgrade", "全量覆盖预制 skill", "本地删除", "会在升级时恢复", "全量安装时清理旧的 <agent-home>/dws/"} {
		if !strings.Contains(help, want) {
			t.Fatalf("skill setup help missing full-refresh contract %q:\n%s", want, help)
		}
	}
	for _, stale := range []string{"跳过本地已删除", "--force 恢复全量"} {
		if strings.Contains(help, stale) {
			t.Fatalf("skill setup help still advertises retired incremental behavior %q:\n%s", stale, help)
		}
	}
}

// TestCrossPlatformCoverageSkillSetupDeclinedConfirmationNeverRemoves verifies
// the destructive half of the setup contract: when the user declines the
// confirmation prompt, nothing is installed and nothing is removed (neither
// the opposite-mode leftovers nor stale skills). Confirming must then run the
// exact cleanup previewed earlier: leftovers are backed up to
// ~/.dws/skill-backups/ before they disappear.
func TestCrossPlatformCoverageSkillSetupDeclinedConfirmationNeverRemoves(t *testing.T) {
	home := t.TempDir()
	setTestHome(t, home)

	multiSrc := writeMultiSkillSource(t, []string{"dingtalk-aitable", "dingtalk-calendar"})
	agentHome := filepath.Join(home, ".claude", "skills")

	// Opposite-mode leftover (mono dws/) plus a stale multi skill the full
	// install would clean; both must survive a declined confirmation.
	for _, leftover := range []string{filepath.Join(agentHome, "dws"), filepath.Join(agentHome, "dingtalk-stale")} {
		if err := os.MkdirAll(leftover, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(leftover, "SKILL.md"), []byte("keep-me"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	useManagedSkillNames(t, "dingtalk-stale")

	oldConfirm := skillSetupConfirmPlan
	t.Cleanup(func() { skillSetupConfirmPlan = oldConfirm })

	// Declined confirmation: nothing may change on disk.
	skillSetupConfirmPlan = func(io.Writer, *skillSetupPlan) (bool, error) { return false, nil }
	cmd := newSkillSetupCommand()
	var out, errOut bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&errOut)
	cmd.SetArgs([]string{"--mode", "multi", "--target", "claude", "--source", multiSrc})
	if err := corecmd.ExecuteForTest(cmd); err != nil {
		t.Fatalf("declined setup should succeed as a no-op: %v (%s)", err, errOut.String())
	}
	if !strings.Contains(out.String(), "已取消") {
		t.Fatalf("expected cancellation notice, got %q", out.String())
	}
	for _, survivor := range []string{filepath.Join(agentHome, "dws"), filepath.Join(agentHome, "dingtalk-stale")} {
		if _, err := os.Stat(filepath.Join(survivor, "SKILL.md")); err != nil {
			t.Fatalf("declined confirmation removed %s: %v", survivor, err)
		}
	}
	if _, err := os.Stat(filepath.Join(agentHome, "dingtalk-aitable")); !os.IsNotExist(err) {
		t.Fatalf("declined confirmation must not install either: %v", err)
	}

	// Confirmed: the previewed victims are backed up + removed, bundle skills land.
	skillSetupConfirmPlan = func(io.Writer, *skillSetupPlan) (bool, error) { return true, nil }
	out.Reset()
	errOut.Reset()
	cmd = newSkillSetupCommand()
	cmd.SetOut(&out)
	cmd.SetErr(&errOut)
	cmd.SetArgs([]string{"--mode", "multi", "--target", "claude", "--source", multiSrc})
	if err := corecmd.ExecuteForTest(cmd); err != nil {
		t.Fatalf("confirmed setup failed: %v (%s)", err, errOut.String())
	}
	for _, gone := range []string{filepath.Join(agentHome, "dws"), filepath.Join(agentHome, "dingtalk-stale")} {
		if _, err := os.Stat(gone); !os.IsNotExist(err) {
			t.Fatalf("confirmed setup should remove %s (stat err=%v)", gone, err)
		}
	}
	for _, n := range []string{"dingtalk-aitable", "dingtalk-calendar"} {
		if _, err := os.Stat(filepath.Join(agentHome, n, "SKILL.md")); err != nil {
			t.Fatalf("confirmed setup missing %s: %v", n, err)
		}
	}
	// Every removal went through the reversible backup path, not a hard delete.
	backupRoot := filepath.Join(home, ".dws", "skill-backups")
	entries, err := os.ReadDir(backupRoot)
	if err != nil || len(entries) == 0 {
		t.Fatalf("confirmed setup must preserve victims under %s (entries=%v, err=%v)", backupRoot, entries, err)
	}
	if !strings.Contains(out.String(), "已备份并清理旧版 dws Skill") || !strings.Contains(out.String(), "已备份并清理过期 skill") {
		t.Fatalf("expected backup-and-remove log lines, got %q", out.String())
	}
}

// TestCrossPlatformCoverageSkillSetupNonInteractiveRequiresYes pins the real
// non-TTY safety boundary: an explicit mode alone is not consent to move
// directories. The same command with --yes performs the previewed backup and
// installation.
func TestCrossPlatformCoverageSkillSetupNonInteractiveRequiresYes(t *testing.T) {
	home := t.TempDir()
	setTestHome(t, home)
	oldInteractive := skillSetupInteractive
	skillSetupInteractive = func() bool { return false }
	t.Cleanup(func() { skillSetupInteractive = oldInteractive })

	multiSrc := writeMultiSkillSource(t, []string{"dingtalk-aitable"})
	agentHome := filepath.Join(home, ".claude", "skills")
	mono := filepath.Join(agentHome, "dws")
	if err := os.MkdirAll(mono, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(mono, "SKILL.md"), []byte("keep-me"), 0o644); err != nil {
		t.Fatal(err)
	}

	run := func(extra ...string) error {
		cmd := newSkillSetupCommand()
		cmd.SetOut(io.Discard)
		cmd.SetErr(io.Discard)
		args := []string{"--mode", "multi", "--target", "claude", "--source", multiSrc}
		cmd.SetArgs(append(args, extra...))
		return corecmd.ExecuteForTest(cmd)
	}

	if err := run(); err == nil || !strings.Contains(err.Error(), "--yes") {
		t.Fatalf("non-interactive setup error = %v, want explicit --yes requirement", err)
	}
	if data, err := os.ReadFile(filepath.Join(mono, "SKILL.md")); err != nil || string(data) != "keep-me" {
		t.Fatalf("unconfirmed setup changed mono (data=%q, err=%v)", string(data), err)
	}
	if _, err := os.Stat(filepath.Join(agentHome, "dingtalk-aitable")); !os.IsNotExist(err) {
		t.Fatalf("unconfirmed setup installed multi, stat err=%v", err)
	}
	if _, err := os.Stat(filepath.Join(home, ".dws", "skill-backups")); !os.IsNotExist(err) {
		t.Fatalf("unconfirmed setup created backup state, stat err=%v", err)
	}

	if err := run("--yes"); err != nil {
		t.Fatalf("explicitly confirmed setup failed: %v", err)
	}
	if _, err := os.Stat(mono); !os.IsNotExist(err) {
		t.Fatalf("confirmed setup kept mono, stat err=%v", err)
	}
	if _, err := os.Stat(filepath.Join(agentHome, "dingtalk-aitable", "SKILL.md")); err != nil {
		t.Fatalf("confirmed setup did not install multi: %v", err)
	}
	backupFound := false
	_ = filepath.Walk(filepath.Join(home, ".dws", "skill-backups"), func(path string, info os.FileInfo, walkErr error) error {
		if walkErr == nil && info != nil && !info.IsDir() && info.Name() == "SKILL.md" {
			if data, readErr := os.ReadFile(path); readErr == nil && string(data) == "keep-me" {
				backupFound = true
			}
		}
		return nil
	})
	if !backupFound {
		t.Fatal("confirmed setup did not back up mono")
	}
}

func TestIsCharDeviceRejectsNilAndRegularFiles(t *testing.T) {
	if isCharDevice(nil) {
		t.Fatal("nil file must not be treated as interactive")
	}

	file, err := os.CreateTemp(t.TempDir(), "stdout")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()

	if isCharDevice(file) {
		t.Fatal("regular files must not be treated as interactive terminals")
	}
}

func TestResolveSkillSetupSourceErrorWhenMissing(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("DWS_SKILL_SOURCE", "")
	// Isolate HOME so the ~/.dws/skills/<mode>/ fallback (added by the release
	// pipeline cache work) does not pick up real cached content on the
	// developer machine.
	setTestHome(t, t.TempDir())
	_, err := resolveSkillSetupSource(tmp)
	if err == nil {
		t.Fatalf("expected error when source missing")
	}
	if !strings.Contains(err.Error(), "未找到") {
		t.Fatalf("expected 未找到 message, got %v", err)
	}
}

func TestResolveSkillSetupTargetsUnknown(t *testing.T) {
	if _, err := resolveSkillSetupTargets("nonsense"); err == nil {
		t.Fatalf("expected error for unknown target")
	}
}

func TestResolveSkillSetupTargetsMultiOmitsDwsTail(t *testing.T) {
	home := t.TempDir()
	originalHome := skillSetupUserHomeDir
	skillSetupUserHomeDir = func() (string, error) { return home, nil }
	t.Cleanup(func() { skillSetupUserHomeDir = originalHome })
	got, err := resolveSkillSetupTargets("claude")
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("expected canonical + Claude, got %d", len(got))
	}
	want := filepath.Join(home, ".claude", "skills")
	if filepath.Clean(got[1]) != filepath.Clean(want) {
		t.Fatalf("expected %s, got %s", want, got[1])
	}
}

func TestCrossPlatformCoverageResolveSkillSetupTargetsPrefersSpecificAgentRoot(t *testing.T) {
	home := t.TempDir()
	testseam.Swap(t, &skillSetupUserHomeDir, func() (string, error) { return home, nil })
	testseam.Swap(t, &skillSetupAgentHomes, []string{".agents/skills", ".codex/skills"})
	if err := os.MkdirAll(filepath.Join(home, ".codex"), 0o755); err != nil {
		t.Fatal(err)
	}

	got, err := resolveSkillSetupTargets("all")
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(home, ".codex", "skills")
	if len(got) != 2 || filepath.Clean(got[1]) != filepath.Clean(want) {
		t.Fatalf("targets = %v, want canonical + %s", got, want)
	}
}

func TestCrossPlatformCoverageResolveSkillSetupTargetsDetectsZCode(t *testing.T) {
	home := t.TempDir()
	testseam.Swap(t, &skillSetupUserHomeDir, func() (string, error) { return home, nil })
	if err := os.MkdirAll(filepath.Join(home, ".zcode"), 0o755); err != nil {
		t.Fatal(err)
	}
	// 机器级 /Applications 探测绕过 HOME 隔离：本机装有 ZCode.app 或
	// MiniMax Code.app 时会向 targets 注入额外条目，测试必须显式屏蔽，
	// 只验证 HOME 内 .zcode 目录的检测路径。
	machineApps := map[string]bool{
		filepath.Join(string(filepath.Separator), "Applications", "ZCode.app"):        true,
		filepath.Join(string(filepath.Separator), "Applications", "MiniMax Code.app"): true,
	}
	originalStat := skillSetupStat
	testseam.Swap(t, &skillSetupStat, func(path string) (os.FileInfo, error) {
		if machineApps[path] {
			return nil, os.ErrNotExist
		}
		return originalStat(path)
	})

	got, err := resolveSkillSetupTargets("all")
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(home, ".zcode", "skills")
	if len(got) != 2 || filepath.Clean(got[1]) != filepath.Clean(want) {
		t.Fatalf("targets = %v, want canonical + %s", got, want)
	}

	explicit, err := resolveSkillSetupTargets("zcode")
	if err != nil {
		t.Fatal(err)
	}
	if len(explicit) != 2 || filepath.Clean(explicit[1]) != filepath.Clean(want) {
		t.Fatalf("explicit zcode targets = %v, want canonical + %s", explicit, want)
	}
}

// writeMultiSkillSource builds a fake skills/multi/ layout containing N
// dingtalk-* subdirs, each with a SKILL.md and one references/<name>.md
// file. Returns the absolute skill source root.
func writeMultiSkillSource(t *testing.T, names []string) string {
	t.Helper()
	root := t.TempDir()
	for _, n := range names {
		sub := filepath.Join(root, n)
		if err := os.MkdirAll(filepath.Join(sub, "references"), 0o755); err != nil {
			t.Fatal(err)
		}
		skillBody := "---\nname: " + n + "\ndescription: test skill\n---\n\n# " + n + "\n"
		if err := os.WriteFile(filepath.Join(sub, "SKILL.md"), []byte(skillBody), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(sub, "references", n+".md"), []byte("ref "+n), 0o644); err != nil {
			t.Fatal(err)
		}
		if n == multiEventSkill {
			for _, ref := range eventMigrationRequiredReferences {
				if err := os.WriteFile(filepath.Join(sub, "references", ref), []byte("ref "+ref+"\n"), 0o644); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
	return root
}

func TestCrossPlatformCoverageInstallMultiSkillToHomes(t *testing.T) {
	names := []string{"dingtalk-aitable", "dingtalk-calendar", "dingtalk-doc"}
	src := writeMultiSkillSource(t, names)

	got, err := listMultiSkillNames(src)
	if err != nil {
		t.Fatalf("listMultiSkillNames err: %v", err)
	}
	if len(got) != len(names) {
		t.Fatalf("expected %d skills, got %d (%v)", len(names), len(got), got)
	}

	dst1 := filepath.Join(t.TempDir(), ".claude", "skills")
	dst2 := filepath.Join(t.TempDir(), ".cursor", "skills")

	var stdout, stderr bytes.Buffer
	installed, skipped, err := installMultiSkillToHomes(src, got, []string{dst1, dst2}, &stdout, &stderr, false)
	if err != nil {
		t.Fatalf("installMultiSkillToHomes err: %v", err)
	}
	if installed != len(names)*2 || skipped != 0 {
		t.Fatalf("expected installed=%d skipped=0, got %d/%d (stderr=%q)", len(names)*2, installed, skipped, stderr.String())
	}
	for _, d := range []string{dst1, dst2} {
		for _, n := range names {
			sub := filepath.Join(d, n)
			if _, err := os.Stat(filepath.Join(sub, "SKILL.md")); err != nil {
				t.Fatalf("missing %s/SKILL.md: %v", sub, err)
			}
			if _, err := os.Stat(filepath.Join(sub, "references", n+".md")); err != nil {
				t.Fatalf("missing %s/references/%s.md: %v", sub, n, err)
			}
		}
		// dws/ should NOT exist (multi mode is pure siblings)
		if _, err := os.Stat(filepath.Join(d, "dws")); err == nil {
			t.Fatalf("unexpected dws/ subdir in multi-mode install at %s", d)
		}
	}
}

func TestCrossPlatformCoverageSkillSetupMutualExclusion(t *testing.T) {
	names := []string{"dingtalk-aitable", "dingtalk-calendar"}
	src := writeMultiSkillSource(t, names)

	// Simulate a pre-existing mono install under <agent-home>/dws/
	homeRoot := t.TempDir()
	setTestHome(t, homeRoot)
	agentHome := filepath.Join(homeRoot, ".claude", "skills")
	monoLeftover := filepath.Join(agentHome, "dws")
	if err := os.MkdirAll(filepath.Join(monoLeftover, "references"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(monoLeftover, "SKILL.md"), []byte("old mono"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Sanity: leftover exists before
	if _, err := os.Stat(monoLeftover); err != nil {
		t.Fatalf("setup: mono leftover should exist before, err=%v", err)
	}

	// Confirm mutualExclusionVictims sees the leftover
	victims, vErr := legacySkillVictims(agentHome)
	if vErr != nil {
		t.Fatalf("mutualExclusionVictims err: %v", vErr)
	}
	if len(victims) != 1 || victims[0] != monoLeftover {
		t.Fatalf("expected victims=[%s], got %v", monoLeftover, victims)
	}

	var stdout, stderr bytes.Buffer
	installed, skipped, err := installMultiSkillToHomes(src, names, []string{agentHome}, &stdout, &stderr, false)
	if err != nil {
		t.Fatalf("install err: %v (stderr=%s)", err, stderr.String())
	}
	if installed != len(names) || skipped != 0 {
		t.Fatalf("expected installed=%d skipped=0, got %d/%d", len(names), installed, skipped)
	}

	// mono leftover should be gone
	if _, err := os.Stat(monoLeftover); !os.IsNotExist(err) {
		t.Fatalf("expected mono leftover removed, stat err=%v", err)
	}
	// multi skills should be in place
	for _, n := range names {
		if _, err := os.Stat(filepath.Join(agentHome, n, "SKILL.md")); err != nil {
			t.Fatalf("missing %s/%s/SKILL.md: %v", agentHome, n, err)
		}
	}
	// the cleanup line should appear in stdout (best-effort observability)
	if !strings.Contains(stdout.String(), "已备份并清理旧版 dws Skill") {
		t.Fatalf("expected cleanup log line, got stdout=%q", stdout.String())
	}
}

func TestNormalizeMultiSkillName(t *testing.T) {
	cases := []struct {
		in, want string
	}{
		{"aitable", "dingtalk-aitable"},
		{"dingtalk-aitable", "dingtalk-aitable"},
		{"  Calendar  ", "dingtalk-calendar"},
		{"DINGTALK-DOC", "dingtalk-doc"},
		{"", ""},
		{"   ", ""},
	}
	for _, c := range cases {
		if got := normalizeMultiSkillName(c.in); got != c.want {
			t.Errorf("normalizeMultiSkillName(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestFilterMultiSkillNames(t *testing.T) {
	all := []string{"dingtalk-aitable", "dingtalk-calendar", "dingtalk-doc", "dingtalk-live"}

	t.Run("no filter returns all", func(t *testing.T) {
		got, err := filterMultiSkillNames(all, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != len(all) {
			t.Fatalf("expected %d, got %v", len(all), got)
		}
	})

	t.Run("include short names", func(t *testing.T) {
		got, err := filterMultiSkillNames(all, []string{"aitable", "calendar"}, nil)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Join(got, ",") != "dingtalk-aitable,dingtalk-calendar" {
			t.Fatalf("got %v", got)
		}
	})

	t.Run("include full names", func(t *testing.T) {
		got, err := filterMultiSkillNames(all, []string{"dingtalk-doc"}, nil)
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != 1 || got[0] != "dingtalk-doc" {
			t.Fatalf("got %v", got)
		}
	})

	t.Run("include dedups", func(t *testing.T) {
		got, err := filterMultiSkillNames(all, []string{"aitable", "dingtalk-aitable", "AITABLE"}, nil)
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != 1 || got[0] != "dingtalk-aitable" {
			t.Fatalf("got %v", got)
		}
	})

	t.Run("include unknown errors with available list", func(t *testing.T) {
		_, err := filterMultiSkillNames(all, []string{"aitable", "bogus"}, nil)
		if err == nil {
			t.Fatal("expected error")
		}
		msg := err.Error()
		if !strings.Contains(msg, "bogus") {
			t.Errorf("error should mention bad name, got: %s", msg)
		}
		if !strings.Contains(msg, "dingtalk-calendar") {
			t.Errorf("error should list available names, got: %s", msg)
		}
	})

	t.Run("exclude short names", func(t *testing.T) {
		got, err := filterMultiSkillNames(all, nil, []string{"live", "doc"})
		if err != nil {
			t.Fatal(err)
		}
		if strings.Join(got, ",") != "dingtalk-aitable,dingtalk-calendar" {
			t.Fatalf("got %v", got)
		}
	})

	t.Run("exclude unknown errors", func(t *testing.T) {
		_, err := filterMultiSkillNames(all, nil, []string{"bogus"})
		if err == nil {
			t.Fatal("expected error")
		}
	})

	t.Run("exclude all errors", func(t *testing.T) {
		_, err := filterMultiSkillNames(all, nil, []string{"aitable", "calendar", "doc", "live"})
		if err == nil {
			t.Fatal("expected error when exclude drops everything")
		}
		if !strings.Contains(err.Error(), "全部") {
			t.Errorf("expected 全部 in error, got: %s", err.Error())
		}
	})

	t.Run("include + exclude mutually exclusive", func(t *testing.T) {
		_, err := filterMultiSkillNames(all, []string{"aitable"}, []string{"doc"})
		if err == nil {
			t.Fatal("expected error when both given")
		}
	})
}

// TestSkillSetupMultiAdditivePreservesSiblings verifies the key UX promise of
// `dws skill setup --mode multi -s aitable`: installing a subset must NOT
// touch already-installed dingtalk-* siblings (additive semantics).
func TestCrossPlatformCoverageSkillSetupMultiAdditivePreservesSiblings(t *testing.T) {
	src := writeMultiSkillSource(t, []string{
		"dingtalk-aitable", "dingtalk-calendar", "dingtalk-doc",
	})
	setTestHome(t, t.TempDir())
	agentHome := filepath.Join(t.TempDir(), ".claude", "skills")

	// Pretend the user already installed two dingtalk-* skills earlier.
	preExisting := []string{"dingtalk-chat", "dingtalk-todo"}
	for _, n := range preExisting {
		dir := filepath.Join(agentHome, n)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte("OLD "+n), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	// User now runs `... --mode multi -s aitable -s calendar`.
	filtered, err := filterMultiSkillNames(
		[]string{"dingtalk-aitable", "dingtalk-calendar", "dingtalk-doc"},
		[]string{"aitable", "calendar"},
		nil,
	)
	if err != nil {
		t.Fatalf("filter err: %v", err)
	}

	var stdout, stderr bytes.Buffer
	installed, skipped, err := installMultiSkillToHomes(src, filtered, []string{agentHome}, &stdout, &stderr, true)
	if err != nil {
		t.Fatalf("install err: %v (stderr=%s)", err, stderr.String())
	}
	if installed != 2 || skipped != 0 {
		t.Fatalf("expected installed=2 skipped=0, got %d/%d", installed, skipped)
	}

	// Asked-for skills should be in place.
	for _, n := range []string{"dingtalk-aitable", "dingtalk-calendar"} {
		if _, err := os.Stat(filepath.Join(agentHome, n, "SKILL.md")); err != nil {
			t.Errorf("missing newly-installed %s: %v", n, err)
		}
	}
	// Unselected source skill must NOT be installed.
	if _, err := os.Stat(filepath.Join(agentHome, "dingtalk-doc")); !os.IsNotExist(err) {
		t.Errorf("dingtalk-doc was not requested but appeared (stat err=%v)", err)
	}
	// Pre-existing sibling skills must be UNTOUCHED — additive semantics.
	for _, n := range preExisting {
		body, err := os.ReadFile(filepath.Join(agentHome, n, "SKILL.md"))
		if err != nil {
			t.Errorf("pre-existing %s was wiped (err=%v)", n, err)
			continue
		}
		if !strings.HasPrefix(string(body), "OLD ") {
			t.Errorf("pre-existing %s content changed: got %q", n, string(body))
		}
	}
}

func TestResolveSkillSetupSourceMultiFinds(t *testing.T) {
	tmp := t.TempDir()
	multiDir := filepath.Join(tmp, "skills", "multi")
	for _, n := range []string{"dingtalk-aitable", "dingtalk-doc"} {
		if err := os.MkdirAll(filepath.Join(multiDir, n), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(multiDir, n, "SKILL.md"), []byte("# "+n), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	got, err := resolveSkillSetupSource(tmp)
	if err != nil {
		t.Fatalf("expected to find multi source, got err=%v", err)
	}
	if got != multiDir {
		t.Fatalf("expected %s, got %s", multiDir, got)
	}
}

func TestCrossPlatformCoverageResolveSkillSetupSourceAcceptsReleaseBundleRoot(t *testing.T) {
	bundleRoot := t.TempDir()
	writeSkill := func(dir, name string) {
		t.Helper()
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		body := "---\nname: " + name + "\ndescription: test\n---\n"
		if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	// The public release wraps all product Skills under multi/.
	multiDir := filepath.Join(bundleRoot, skillSetupModeMulti)
	for _, name := range []string{"dingtalk-doc", "dingtalk-misc"} {
		writeSkill(filepath.Join(multiDir, name), name)
	}

	t.Setenv("DWS_SKILL_SOURCE", "")
	if got, err := resolveSkillSetupSource(bundleRoot); err != nil || got != multiDir {
		t.Fatalf("release root multi source = %q, %v; want %q", got, err, multiDir)
	}
	if got, err := resolveSkillSetupSource(multiDir); err != nil || got != multiDir {
		t.Fatalf("direct multi source = %q, %v; want %q", got, err, multiDir)
	}

	t.Setenv("DWS_SKILL_SOURCE", bundleRoot)
	got, cleanup, err := resolveSkillSetupSourceOrEmbedded("")
	t.Cleanup(cleanup)
	if err != nil || got != multiDir {
		t.Fatalf("environment release root multi source = %q, %v; want %q", got, err, multiDir)
	}

	if names, err := listMultiSkillNames(bundleRoot); err != nil || len(names) != 0 {
		t.Fatalf("release root must not expose container dirs as MultiSkills: names=%v err=%v", names, err)
	}
	if isSkillSourceRoot(bundleRoot) {
		t.Fatal("release root must resolve through its multi child, not qualify as a raw MultiSkill source")
	}
}

// TestCrossPlatformCoverageSkillSetupMultiFullInstallCleansStale verifies that a full (unfiltered)
// multi install removes stale dingtalk-* / dws-shared directories that are no
// longer part of the bundle, matching install.sh / install.js / upgrade paths.
// The additive counterpart (filtered install) is covered by
// TestCrossPlatformCoverageSkillSetupMultiAdditivePreservesSiblings.
func TestCrossPlatformCoverageSkillSetupMultiFullInstallCleansStale(t *testing.T) {
	names := []string{"dingtalk-aitable"}
	src := writeMultiSkillSource(t, names)

	homeRoot := t.TempDir()
	setTestHome(t, homeRoot)
	agentHome := filepath.Join(homeRoot, ".claude", "skills")
	// Stale multi skills absent from the bundle, plus a non-DWS dir that must survive.
	for _, n := range []string{"dingtalk-stale", "dws-shared", "other-skill"} {
		dir := filepath.Join(agentHome, n)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte("OLD "+n), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	useManagedSkillNames(t, "dingtalk-stale")
	custom := filepath.Join(agentHome, "dingtalk-custom")
	if err := os.MkdirAll(custom, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(custom, "SKILL.md"), []byte("market skill"), 0o644); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	installed, skipped, err := installMultiSkillToHomes(src, names, []string{agentHome}, &stdout, &stderr, false)
	if err != nil {
		t.Fatalf("install err: %v (stderr=%s)", err, stderr.String())
	}
	if installed != 1 || skipped != 0 {
		t.Fatalf("expected installed=1 skipped=0, got %d/%d", installed, skipped)
	}

	if _, err := os.Stat(filepath.Join(agentHome, "dingtalk-aitable", "SKILL.md")); err != nil {
		t.Errorf("missing installed skill: %v", err)
	}
	for _, stale := range []string{"dingtalk-stale", "dws-shared"} {
		if _, err := os.Stat(filepath.Join(agentHome, stale)); !os.IsNotExist(err) {
			t.Errorf("stale %q should be removed by a full multi install (stat err=%v)", stale, err)
		}
	}
	body, err := os.ReadFile(filepath.Join(agentHome, "other-skill", "SKILL.md"))
	if err != nil || !strings.HasPrefix(string(body), "OLD ") {
		t.Errorf("non-DWS dir must be preserved (body=%q, err=%v)", string(body), err)
	}
	if body, err := os.ReadFile(filepath.Join(custom, "SKILL.md")); err != nil || string(body) != "market skill" {
		t.Errorf("unregistered market/user dingtalk-* dir must survive (body=%q, err=%v)", string(body), err)
	}
	if !strings.Contains(stdout.String(), "已备份并清理过期 skill") {
		t.Errorf("expected stale cleanup log line, got stdout=%q", stdout.String())
	}
}

// TestSkillSetupMutualExclusionScanWarning verifies that a victim-scan failure
// surfaces as an errOut warning instead of silently skipping cleanup.
func TestCrossPlatformCoverageSkillSetupLegacyCleanupScanWarning(t *testing.T) {
	failure := errors.New("stat denied")
	testseam.Swap(t, &skillSetupLstat, func(string) (os.FileInfo, error) { return nil, failure })
	var out, errOut bytes.Buffer
	if err := cleanupLegacyDwsSkill(t.TempDir(), &out, &errOut); !errors.Is(err, failure) {
		t.Fatalf("legacy cleanup error = %v", err)
	}
	if !strings.Contains(errOut.String(), "清理扫描失败") {
		t.Fatalf("legacy cleanup warning = %q", errOut.String())
	}

}

// TestRunSkillSetupThreadsFilteredFlag verifies runSkillSetup tells
// installMultiSkillToHomes whether -s/--skill or -x/--exclude was used, so a
// full install cleans stale siblings while a filtered install stays additive.
func TestRunSkillSetupThreadsFilteredFlag(t *testing.T) {
	oldSource, oldTargets := skillSetupResolveSource, skillSetupResolveTargets
	oldList, oldFilter, oldExecute := skillSetupListMulti, skillSetupFilterMulti, skillSetupExecutePlan
	t.Cleanup(func() {
		skillSetupResolveSource, skillSetupResolveTargets = oldSource, oldTargets
		skillSetupListMulti, skillSetupFilterMulti, skillSetupExecutePlan = oldList, oldFilter, oldExecute
	})

	skillSetupResolveSource = func(string) (string, func(), error) { return "source", func() {}, nil }
	skillSetupResolveTargets = func(string) ([]string, error) {
		return []string{filepath.Join(t.TempDir(), "dest")}, nil
	}
	skillSetupListMulti = func(string) ([]string, error) { return []string{"dingtalk-aitable", "dws-shared"}, nil }
	skillSetupFilterMulti = filterMultiSkillNames
	home := t.TempDir()
	testseam.Swap(t, &skillSetupUserHomeDir, func() (string, error) { return home, nil })
	testseam.Swap(t, &skillSetupBuildProvenance, func(name, _ string, version, source string) (skillprovenance.Record, error) {
		return skillprovenance.Record{Name: name, Version: version, Source: source, Digest: "sha256:test", DigestScope: skillprovenance.DigestScope}, nil
	})
	testseam.Swap(t, &skillSetupWriteState, func(string, skillstate.State) error { return nil })
	var gotFiltered []bool
	skillSetupExecutePlan = func(plan *skillSetupPlan, _, _ io.Writer) (int, int, error) {
		gotFiltered = append(gotFiltered, plan.Filtered)
		return 1, 0, nil
	}

	// Full install (no -s/-x): filtered must be false.
	cmd := skillSetupCoverageCommand(t, skillSetupModeMulti, true)
	if err := cmd.RunE(cmd, nil); err != nil {
		t.Fatalf("full install run err: %v", err)
	}

	// Filtered install: filtered must be true.
	cmd = skillSetupCoverageCommand(t, skillSetupModeMulti, true)
	if err := cmd.Flags().Set("skill", "aitable"); err != nil {
		t.Fatal(err)
	}
	if err := cmd.RunE(cmd, nil); err != nil {
		t.Fatalf("filtered install run err: %v", err)
	}

	if len(gotFiltered) != 2 || gotFiltered[0] != false || gotFiltered[1] != true {
		t.Fatalf("filtered flag threading = %v, want [false true]", gotFiltered)
	}
}
func executeMultiSkillSetupTest(t *testing.T, src string, dests []string, args ...string) (string, string, error) {
	t.Helper()
	originalTargets := skillSetupResolveTargets
	skillSetupResolveTargets = func(string) ([]string, error) {
		return append([]string(nil), dests...), nil
	}
	t.Cleanup(func() { skillSetupResolveTargets = originalTargets })

	cmd := newSkillSetupCommand()
	cmd.Flags().Bool("dry-run", false, "")
	var stdout, stderr bytes.Buffer
	cmd.SetOut(&stdout)
	cmd.SetErr(&stderr)
	baseArgs := []string{"--mode", "multi", "--source", src}
	cmd.SetArgs(append(baseArgs, args...))
	err := corecmd.ExecuteForTest(cmd)
	return stdout.String(), stderr.String(), err
}

func writeFoldedEventMisc(t *testing.T, agentHome string) {
	t.Helper()
	miscRoot := filepath.Join(agentHome, multiMiscSkill)
	if err := os.MkdirAll(filepath.Join(miscRoot, "references"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(miscRoot, "SKILL.md"), []byte("personal IM route: dws event consume\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(miscRoot, "references", "event.md"), []byte("folded event docs\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func writeOldStandaloneEvent(t *testing.T, agentHome string) {
	t.Helper()
	eventRoot := filepath.Join(agentHome, multiEventSkill)
	if err := os.MkdirAll(eventRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(eventRoot, "SKILL.md"), []byte("old standalone event\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func assertOldEventMiscPair(t *testing.T, agentHome string) {
	t.Helper()
	eventBody, err := os.ReadFile(filepath.Join(agentHome, multiEventSkill, "SKILL.md"))
	if err != nil || string(eventBody) != "old standalone event\n" {
		t.Fatalf("old standalone event was not restored: body=%q err=%v", eventBody, err)
	}
	miscBody, err := os.ReadFile(filepath.Join(agentHome, multiMiscSkill, "SKILL.md"))
	if err != nil || !strings.Contains(string(miscBody), "dws event") {
		t.Fatalf("folded misc was not restored: body=%q err=%v", miscBody, err)
	}
	if _, err := os.Stat(filepath.Join(agentHome, multiMiscSkill, "references", "event.md")); err != nil {
		t.Fatalf("folded Event reference was not restored: %v", err)
	}
}

func assertNoEventMigrationStages(t *testing.T, agentHome string) {
	t.Helper()
	entries, err := os.ReadDir(agentHome)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".dws-event-migration-") {
			t.Fatalf("unexpected leftover Event migration stage %s", filepath.Join(agentHome, entry.Name()))
		}
	}
}

func TestCrossPlatformCoverageSkillSetupSelectiveEventMigratesOnlyFoldedTargets(t *testing.T) {
	// 两次安装共用隔离的备份根目录，不读取或写入 runner 的真实用户目录。
	home := t.TempDir()
	testseam.Swap(t, &skillSetupUserHomeDir, func() (string, error) { return home, nil })
	src := writeMultiSkillSource(t, []string{
		multiEventSkill, multiSharedSkill, multiMiscSkill, "dingtalk-doc",
	})
	foldedHome := filepath.Join(t.TempDir(), "folded", "skills")
	freshHome := filepath.Join(t.TempDir(), "fresh", "skills")
	writeFoldedEventMisc(t, foldedHome)
	if err := os.MkdirAll(filepath.Join(foldedHome, multiEventSkill), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(foldedHome, multiEventSkill, "SKILL.md"), []byte("old standalone event\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(foldedHome, "dingtalk-chat"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(foldedHome, "dingtalk-chat", "SKILL.md"), []byte("keep sibling\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	stdout, stderr, err := executeMultiSkillSetupTest(t, src, []string{freshHome, foldedHome}, "--skill", "event", "--yes")
	if err != nil {
		t.Fatalf("selective event setup failed: %v\nstderr=%s\nstdout=%s", err, stderr, stdout)
	}
	if !strings.Contains(stdout, "请重启已打开的 Agent") {
		t.Fatalf("completion should tell the user to reload skills: %s", stdout)
	}

	for _, home := range []string{freshHome, foldedHome} {
		for _, name := range []string{multiSharedSkill, multiEventSkill} {
			if _, err := os.Stat(filepath.Join(home, name, "SKILL.md")); err != nil {
				t.Errorf("%s missing from %s: %v", name, home, err)
			}
		}
		if _, err := os.Stat(filepath.Join(home, "dingtalk-doc")); !os.IsNotExist(err) {
			t.Errorf("unselected doc appeared in %s: %v", home, err)
		}
	}
	if _, err := os.Stat(filepath.Join(freshHome, multiMiscSkill)); !os.IsNotExist(err) {
		t.Fatalf("fresh selective target must not receive misc, stat err=%v", err)
	}
	if _, err := os.Stat(filepath.Join(foldedHome, multiMiscSkill, "references", "event.md")); !os.IsNotExist(err) {
		t.Fatalf("folded event reference survived clean misc replacement, stat err=%v", err)
	}
	eventBody, err := os.ReadFile(filepath.Join(foldedHome, multiEventSkill, "SKILL.md"))
	if err != nil || strings.Contains(string(eventBody), "old standalone") {
		t.Fatalf("old standalone event was not replaced: body=%q err=%v", eventBody, err)
	}
	siblingBody, err := os.ReadFile(filepath.Join(foldedHome, "dingtalk-chat", "SKILL.md"))
	if err != nil || string(siblingBody) != "keep sibling\n" {
		t.Fatalf("unrelated sibling changed: body=%q err=%v", siblingBody, err)
	}

	// A second selective run sees the already-clean misc, does not plan another
	// migration, and leaves that unselected sibling in place.
	stdout, stderr, err = executeMultiSkillSetupTest(t, src, []string{freshHome, foldedHome}, "--skill", "event", "--yes")
	if err != nil {
		t.Fatalf("idempotent event setup failed: %v\nstderr=%s", err, stderr)
	}
	if strings.Contains(stdout, "迁移伴侣") {
		t.Fatalf("clean second run should not re-detect folded misc: %s", stdout)
	}
	if _, err := os.Stat(filepath.Join(foldedHome, multiMiscSkill, "SKILL.md")); err != nil {
		t.Fatalf("second selective run removed clean misc: %v", err)
	}
}

func TestCrossPlatformCoverageSkillSetupEventMigrationDryRunAndExplicitExclude(t *testing.T) {
	src := writeMultiSkillSource(t, []string{
		multiEventSkill, multiSharedSkill, multiMiscSkill, "dingtalk-doc",
	})

	t.Run("dry run reports companion without writes", func(t *testing.T) {
		home := filepath.Join(t.TempDir(), "skills")
		writeFoldedEventMisc(t, home)
		stdout, stderr, err := executeMultiSkillSetupTest(t, src, []string{home}, "--skill", "event", "--dry-run", "--yes")
		if err != nil {
			t.Fatalf("dry run failed: %v\nstderr=%s", err, stderr)
		}
		if !strings.Contains(stdout, "DRY-RUN") || !strings.Contains(stdout, "迁移伴侣") {
			t.Fatalf("dry run did not expose migration: %s", stdout)
		}
		body, readErr := os.ReadFile(filepath.Join(home, multiMiscSkill, "SKILL.md"))
		if readErr != nil || !strings.Contains(string(body), "dws event") {
			t.Fatalf("dry run changed folded misc: body=%q err=%v", body, readErr)
		}
		if _, statErr := os.Stat(filepath.Join(home, multiEventSkill)); !os.IsNotExist(statErr) {
			t.Fatalf("dry run installed event, stat err=%v", statErr)
		}
	})

	for _, tc := range []struct {
		name, flag, skill, want string
	}{
		{"exclude required misc", "--exclude", "misc", "不能显式 --exclude misc"},
		{"exclude required event", "--exclude", "event", "不能显式 --exclude event"},
		{"replace only folded misc", "--skill", "misc", "不能只覆盖 dingtalk-misc"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := filepath.Join(t.TempDir(), "skills")
			writeFoldedEventMisc(t, home)
			_, _, err := executeMultiSkillSetupTest(t, src, []string{home}, tc.flag, tc.skill, "--yes")
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("expected clear migration error %q, got %v", tc.want, err)
			}
			if _, statErr := os.Stat(filepath.Join(home, multiEventSkill)); !os.IsNotExist(statErr) {
				t.Fatalf("failed migration installed event, stat err=%v", statErr)
			}
			body, readErr := os.ReadFile(filepath.Join(home, multiMiscSkill, "SKILL.md"))
			if readErr != nil || !strings.Contains(string(body), "dws event") {
				t.Fatalf("failed migration changed misc: body=%q err=%v", body, readErr)
			}
		})
	}
}

func TestCrossPlatformCoverageSkillSetupEventMigrationRequiresCleanMiscInSource(t *testing.T) {
	src := writeMultiSkillSource(t, []string{multiEventSkill, multiSharedSkill})
	home := filepath.Join(t.TempDir(), "skills")
	writeFoldedEventMisc(t, home)

	_, _, err := executeMultiSkillSetupTest(t, src, []string{home}, "--skill", "event", "--yes")
	if err == nil || !strings.Contains(err.Error(), "当前 multi 源缺少") {
		t.Fatalf("expected missing migration companion error, got %v", err)
	}
	if _, statErr := os.Stat(filepath.Join(home, multiEventSkill)); !os.IsNotExist(statErr) {
		t.Fatalf("failed preflight installed event, stat err=%v", statErr)
	}
}

func TestSkillSetupEventMigrationAcceptsShippedMultiBundle(t *testing.T) {
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	src := filepath.Clean(filepath.Join(wd, "..", "..", "skills", "multi"))
	if err := validateEventMiscMigrationSource(src); err != nil {
		t.Fatalf("shipped multi bundle is not a valid Event migration source: %v", err)
	}
}

func TestCrossPlatformCoverageSkillSetupEventMigrationRejectsInvalidSkillBundlesBeforeWrites(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(t *testing.T, src string)
	}{
		{
			name: "empty event root",
			mutate: func(t *testing.T, src string) {
				t.Helper()
				if err := os.WriteFile(filepath.Join(src, multiEventSkill, "SKILL.md"), nil, 0o644); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name: "wrong event name",
			mutate: func(t *testing.T, src string) {
				t.Helper()
				body := "---\nname: dingtalk-chat\ndescription: wrong skill\n---\n\n# Wrong\n"
				if err := os.WriteFile(filepath.Join(src, multiEventSkill, "SKILL.md"), []byte(body), 0o644); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name: "missing event reference",
			mutate: func(t *testing.T, src string) {
				t.Helper()
				if err := os.Remove(filepath.Join(src, multiEventSkill, "references", "event-oa.md")); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name: "empty event reference",
			mutate: func(t *testing.T, src string) {
				t.Helper()
				if err := os.WriteFile(filepath.Join(src, multiEventSkill, "references", "event-im.md"), nil, 0o644); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name: "wrong misc name",
			mutate: func(t *testing.T, src string) {
				t.Helper()
				body := "---\nname: dingtalk-event\ndescription: wrong skill\n---\n\n# Wrong\n"
				if err := os.WriteFile(filepath.Join(src, multiMiscSkill, "SKILL.md"), []byte(body), 0o644); err != nil {
					t.Fatal(err)
				}
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			src := writeMultiSkillSource(t, []string{multiEventSkill, multiSharedSkill, multiMiscSkill})
			test.mutate(t, src)
			home := filepath.Join(t.TempDir(), "skills")
			writeFoldedEventMisc(t, home)
			writeOldStandaloneEvent(t, home)

			stdout, _, err := executeMultiSkillSetupTest(t, src, []string{home}, "--skill", "event", "--yes")
			if err == nil || !strings.Contains(err.Error(), "迁移源无效") {
				t.Fatalf("invalid migration source was accepted: %v", err)
			}
			if strings.Contains(stdout, "Skill 安装完成") {
				t.Fatalf("invalid migration source reported success: %s", stdout)
			}
			assertOldEventMiscPair(t, home)
			if _, statErr := os.Stat(filepath.Join(home, multiSharedSkill)); !os.IsNotExist(statErr) {
				t.Fatalf("invalid source wrote shared skill: %v", statErr)
			}
		})
	}
}

func TestSkillSetupSelectiveEventPreservesFoldedMiscAfterPrimarySkip(t *testing.T) {
	src := writeMultiSkillSource(t, []string{multiEventSkill, multiSharedSkill, multiMiscSkill})
	home := filepath.Join(t.TempDir(), "skills")
	writeFoldedEventMisc(t, home)

	originalInstallMulti := skillSetupInstallMulti
	t.Cleanup(func() { skillSetupInstallMulti = originalInstallMulti })
	calls := 0
	skillSetupInstallMulti = func(string, []string, []string, io.Writer, io.Writer, bool) (int, int, error) {
		calls++
		if calls > 1 {
			t.Fatal("misc migration companion ran after a primary install skip")
		}
		return 1, 1, nil
	}

	stdout, _, err := executeMultiSkillSetupTest(t, src, []string{home}, "--skill", "event", "--yes")
	if err == nil || !strings.Contains(err.Error(), "已保留折叠版 Event/misc") {
		t.Fatalf("expected preserved-fallback error, got %v", err)
	}
	if calls != 1 {
		t.Fatalf("install calls = %d, want 1", calls)
	}
	if strings.Contains(stdout, "Skill 安装完成") {
		t.Fatalf("partial migration reported success: %s", stdout)
	}
	body, readErr := os.ReadFile(filepath.Join(home, multiMiscSkill, "SKILL.md"))
	if readErr != nil || !strings.Contains(string(body), "dws event") {
		t.Fatalf("primary skip changed folded misc: body=%q err=%v", body, readErr)
	}
	if _, statErr := os.Stat(filepath.Join(home, multiMiscSkill, "references", "event.md")); statErr != nil {
		t.Fatalf("primary skip removed folded Event reference: %v", statErr)
	}
}

func TestSkillSetupFreshTargetFailureDoesNotTouchFoldedPair(t *testing.T) {
	src := writeMultiSkillSource(t, []string{multiEventSkill, multiSharedSkill, multiMiscSkill})
	freshHome := filepath.Join(t.TempDir(), "fresh", "skills")
	foldedHome := filepath.Join(t.TempDir(), "folded", "skills")
	writeFoldedEventMisc(t, foldedHome)
	writeOldStandaloneEvent(t, foldedHome)

	originalInstallMulti := skillSetupInstallMulti
	t.Cleanup(func() { skillSetupInstallMulti = originalInstallMulti })
	calls := 0
	skillSetupInstallMulti = func(string, []string, []string, io.Writer, io.Writer, bool) (int, int, error) {
		calls++
		if calls > 1 {
			t.Fatal("folded target prerequisites ran after fresh target failure")
		}
		return 1, 1, nil
	}

	stdout, _, err := executeMultiSkillSetupTest(
		t,
		src,
		[]string{foldedHome, freshHome},
		"--skill", "event",
		"--yes",
	)
	if err == nil || !strings.Contains(err.Error(), "已保留折叠版 Event/misc") {
		t.Fatalf("fresh target failure did not block migration: %v", err)
	}
	if strings.Contains(stdout, "Skill 安装完成") {
		t.Fatalf("partial mixed-target install reported success: %s", stdout)
	}
	assertOldEventMiscPair(t, foldedHome)
	assertNoEventMigrationStages(t, foldedHome)
}

func TestSkillSetupUnrelatedSelectiveInstallLeavesFoldedPairUntouched(t *testing.T) {
	src := writeMultiSkillSource(t, []string{
		multiEventSkill, multiSharedSkill, multiMiscSkill, "dingtalk-doc",
	})
	home := filepath.Join(t.TempDir(), "skills")
	writeFoldedEventMisc(t, home)
	writeOldStandaloneEvent(t, home)

	stdout, stderr, err := executeMultiSkillSetupTest(t, src, []string{home}, "--skill", "doc", "--yes")
	if err != nil {
		t.Fatalf("unrelated selective install failed: %v\nstdout=%s\nstderr=%s", err, stdout, stderr)
	}
	if strings.Contains(stdout, "Event Skill 迁移") || strings.Contains(stdout, "Event 原子迁移") {
		t.Fatalf("unrelated selective install planned Event migration: %s", stdout)
	}
	if _, err := os.Stat(filepath.Join(home, "dingtalk-doc", "SKILL.md")); err != nil {
		t.Fatalf("selected doc was not installed: %v", err)
	}
	assertOldEventMiscPair(t, home)
	assertNoEventMigrationStages(t, home)
}

func TestSkillSetupSelectiveEventAtomicStageFailurePreservesFoldedPair(t *testing.T) {
	src := writeMultiSkillSource(t, []string{multiEventSkill, multiSharedSkill, multiMiscSkill})
	home := filepath.Join(t.TempDir(), "skills")
	writeFoldedEventMisc(t, home)

	originalCopyDir := skillSetupCopyDir
	t.Cleanup(func() { skillSetupCopyDir = originalCopyDir })
	skillSetupCopyDir = func(src, dest string) error {
		if strings.HasSuffix(dest, "new-misc") {
			return errors.New("injected stage failure")
		}
		return originalCopyDir(src, dest)
	}

	stdout, _, err := executeMultiSkillSetupTest(t, src, []string{home}, "--skill", "event", "--yes")
	if err == nil || !strings.Contains(err.Error(), "预备 dingtalk-misc 失败") {
		t.Fatalf("expected atomic staging error, got %v", err)
	}
	if strings.Contains(stdout, "Skill 安装完成") {
		t.Fatalf("partial atomic migration reported success: %s", stdout)
	}
	body, readErr := os.ReadFile(filepath.Join(home, multiMiscSkill, "SKILL.md"))
	if readErr != nil || !strings.Contains(string(body), "dws event") {
		t.Fatalf("stage failure changed folded misc: body=%q err=%v", body, readErr)
	}
	if _, statErr := os.Stat(filepath.Join(home, multiEventSkill)); !os.IsNotExist(statErr) {
		t.Fatalf("stage failure installed standalone event, stat err=%v", statErr)
	}
}

func TestSkillSetupEventMigrationPreparationFailuresPreserveFoldedPair(t *testing.T) {
	t.Run("same-filesystem staging creation", func(t *testing.T) {
		src := writeMultiSkillSource(t, []string{multiEventSkill, multiSharedSkill, multiMiscSkill})
		home := filepath.Join(t.TempDir(), "skills")
		writeFoldedEventMisc(t, home)
		writeOldStandaloneEvent(t, home)

		originalMkdirTemp := skillSetupMkdirTemp
		t.Cleanup(func() { skillSetupMkdirTemp = originalMkdirTemp })
		skillSetupMkdirTemp = func(dir, pattern string) (string, error) {
			if dir != home {
				t.Fatalf("staging dir = %s, want target filesystem root %s", dir, home)
			}
			return "", errors.New("injected mkdir-temp failure")
		}

		_, _, err := executeMultiSkillSetupTest(t, src, []string{home}, "--skill", "event", "--yes")
		if err == nil || !strings.Contains(err.Error(), "injected mkdir-temp failure") {
			t.Fatalf("staging creation failure was not returned: %v", err)
		}
		assertOldEventMiscPair(t, home)
		assertNoEventMigrationStages(t, home)
	})

	t.Run("event staging copy", func(t *testing.T) {
		src := writeMultiSkillSource(t, []string{multiEventSkill, multiSharedSkill, multiMiscSkill})
		home := filepath.Join(t.TempDir(), "skills")
		writeFoldedEventMisc(t, home)
		writeOldStandaloneEvent(t, home)

		originalCopyDir := skillSetupCopyDir
		t.Cleanup(func() { skillSetupCopyDir = originalCopyDir })
		skillSetupCopyDir = func(src, dest string) error {
			if strings.HasSuffix(dest, "new-event") {
				return errors.New("injected event copy failure")
			}
			return originalCopyDir(src, dest)
		}

		_, _, err := executeMultiSkillSetupTest(t, src, []string{home}, "--skill", "event", "--yes")
		if err == nil || !strings.Contains(err.Error(), "injected event copy failure") {
			t.Fatalf("event staging failure was not returned: %v", err)
		}
		assertOldEventMiscPair(t, home)
		assertNoEventMigrationStages(t, home)
	})
}

func TestSkillSetupSelectiveEventRejectsCorruptStagedMisc(t *testing.T) {
	src := writeMultiSkillSource(t, []string{multiEventSkill, multiSharedSkill, multiMiscSkill})
	home := filepath.Join(t.TempDir(), "skills")
	writeFoldedEventMisc(t, home)

	originalCopyDir := skillSetupCopyDir
	t.Cleanup(func() { skillSetupCopyDir = originalCopyDir })
	skillSetupCopyDir = func(src, dest string) error {
		if err := originalCopyDir(src, dest); err != nil {
			return err
		}
		if strings.HasSuffix(dest, "new-misc") {
			return os.WriteFile(filepath.Join(dest, "references", "event-partial.md"), []byte("corrupt\n"), 0o644)
		}
		return nil
	}

	_, _, err := executeMultiSkillSetupTest(t, src, []string{home}, "--skill", "event", "--yes")
	if err == nil || !strings.Contains(err.Error(), "staging 验证失败") {
		t.Fatalf("corrupt staged misc was accepted: %v", err)
	}
	miscBody, readErr := os.ReadFile(filepath.Join(home, multiMiscSkill, "SKILL.md"))
	if readErr != nil || !strings.Contains(string(miscBody), "dws event") {
		t.Fatalf("staging validation failure changed folded misc: body=%q err=%v", miscBody, readErr)
	}
	if _, err := os.Stat(filepath.Join(home, multiEventSkill)); !os.IsNotExist(err) {
		t.Fatalf("staging validation failure installed event: %v", err)
	}
	assertNoEventMigrationStages(t, home)
}

func TestSkillSetupSelectiveEventRejectsIncompleteStagedEvent(t *testing.T) {
	src := writeMultiSkillSource(t, []string{multiEventSkill, multiSharedSkill, multiMiscSkill})
	home := filepath.Join(t.TempDir(), "skills")
	writeFoldedEventMisc(t, home)
	writeOldStandaloneEvent(t, home)

	originalCopyDir := skillSetupCopyDir
	t.Cleanup(func() { skillSetupCopyDir = originalCopyDir })
	skillSetupCopyDir = func(src, dest string) error {
		if err := originalCopyDir(src, dest); err != nil {
			return err
		}
		if strings.HasSuffix(dest, "new-event") {
			return os.Remove(filepath.Join(dest, "references", "event-oa.md"))
		}
		return nil
	}

	_, _, err := executeMultiSkillSetupTest(t, src, []string{home}, "--skill", "event", "--yes")
	if err == nil || !strings.Contains(err.Error(), "staging 验证失败") {
		t.Fatalf("incomplete staged Event was accepted: %v", err)
	}
	assertOldEventMiscPair(t, home)
	assertNoEventMigrationStages(t, home)
}

func TestSkillSetupFullEventMigrationIsAtomicAndPreservesSiblings(t *testing.T) {
	src := writeMultiSkillSource(t, []string{
		multiEventSkill, multiSharedSkill, multiMiscSkill, "dingtalk-doc",
	})
	home := filepath.Join(t.TempDir(), "skills")
	writeFoldedEventMisc(t, home)
	writeOldStandaloneEvent(t, home)
	sibling := filepath.Join(home, "dingtalk-private-sibling")
	if err := os.MkdirAll(sibling, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sibling, "SKILL.md"), []byte("keep\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	stdout, stderr, err := executeMultiSkillSetupTest(t, src, []string{home}, "--yes")
	if err != nil {
		t.Fatalf("full setup migration failed: %v\nstdout=%s\nstderr=%s", err, stdout, stderr)
	}
	if !strings.Contains(stdout, "Event 原子迁移") || !strings.Contains(stdout, "Skill 安装完成") {
		t.Fatalf("full setup did not report atomic migration success: %s", stdout)
	}
	for _, name := range []string{multiEventSkill, multiMiscSkill, multiSharedSkill, "dingtalk-doc"} {
		if _, err := os.Stat(filepath.Join(home, name, "SKILL.md")); err != nil {
			t.Fatalf("full setup missing %s: %v", name, err)
		}
	}
	if _, err := os.Stat(filepath.Join(home, multiMiscSkill, "references", "event.md")); !os.IsNotExist(err) {
		t.Fatalf("full setup retained folded Event reference: %v", err)
	}
	body, err := os.ReadFile(filepath.Join(sibling, "SKILL.md"))
	if err != nil || string(body) != "keep\n" {
		t.Fatalf("full setup changed unrelated sibling: body=%q err=%v", body, err)
	}
	assertNoEventMigrationStages(t, home)
}

func TestSkillSetupSelectiveEventMigrationWithoutSharedKeepsLegacyDws(t *testing.T) {
	src := writeMultiSkillSource(t, []string{multiEventSkill, multiMiscSkill})
	home := filepath.Join(t.TempDir(), "skills")
	writeFoldedEventMisc(t, home)
	monoLeftover := filepath.Join(home, "dws")
	if err := os.MkdirAll(monoLeftover, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(monoLeftover, "SKILL.md"), []byte("old mono\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	stdout, stderr, err := executeMultiSkillSetupTest(t, src, []string{home}, "--skill", "event", "--yes")
	if err != nil {
		t.Fatalf("migration without shared failed: %v\nstdout=%s\nstderr=%s", err, stdout, stderr)
	}
	if body, err := os.ReadFile(filepath.Join(monoLeftover, "SKILL.md")); err != nil || string(body) != "old mono\n" {
		t.Fatalf("selective migration did not preserve legacy dws: %q, %v", body, err)
	}
	for _, name := range []string{multiEventSkill, multiMiscSkill} {
		if _, err := os.Stat(filepath.Join(home, name, "SKILL.md")); err != nil {
			t.Fatalf("migration without shared missing %s: %v", name, err)
		}
	}
	assertNoEventMigrationStages(t, home)
}

func TestSkillSetupFoldedEventMigrationSelectionPreflight(t *testing.T) {
	src := writeMultiSkillSource(t, []string{
		multiEventSkill, multiSharedSkill, multiMiscSkill, "dingtalk-doc",
	})
	tests := []struct {
		name string
		args []string
		want string
	}{
		{name: "misc only", args: []string{"--skill", "misc", "--yes"}, want: "不能只覆盖 dingtalk-misc"},
		{name: "explicitly excludes event", args: []string{"--exclude", "event", "--yes"}, want: "不能显式 --exclude event"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			home := filepath.Join(t.TempDir(), "skills")
			writeFoldedEventMisc(t, home)
			_, _, err := executeMultiSkillSetupTest(t, src, []string{home}, tt.args...)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("preflight error = %v, want %q", err, tt.want)
			}
			if _, err := os.Stat(filepath.Join(home, multiSharedSkill)); !os.IsNotExist(err) {
				t.Fatalf("preflight failure wrote shared skill: %v", err)
			}
			if _, err := os.Stat(filepath.Join(home, multiEventSkill)); !os.IsNotExist(err) {
				t.Fatalf("preflight failure wrote event skill: %v", err)
			}
			miscBody, readErr := os.ReadFile(filepath.Join(home, multiMiscSkill, "SKILL.md"))
			if readErr != nil || !strings.Contains(string(miscBody), "dws event") {
				t.Fatalf("preflight failure changed folded misc: body=%q err=%v", miscBody, readErr)
			}
		})
	}
}

func TestSkillSetupEventMigrationRejectsEveryFoldedReferenceVariant(t *testing.T) {
	for _, filename := range []string{"event.md", "event-im.md", "event-oa.md", "EVENT-legacy.MD"} {
		t.Run(filename, func(t *testing.T) {
			src := writeMultiSkillSource(t, []string{multiEventSkill, multiSharedSkill, multiMiscSkill})
			if err := os.WriteFile(filepath.Join(src, multiMiscSkill, "references", filename), []byte("stale\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			home := filepath.Join(t.TempDir(), "skills")
			writeFoldedEventMisc(t, home)

			_, _, err := executeMultiSkillSetupTest(t, src, []string{home}, "--skill", "event", "--yes")
			if err == nil || !strings.Contains(err.Error(), "仍存在折叠 Event 参考页") {
				t.Fatalf("source with %s was accepted: %v", filename, err)
			}
			if _, err := os.Stat(filepath.Join(home, multiSharedSkill)); !os.IsNotExist(err) {
				t.Fatalf("invalid source wrote shared skill: %v", err)
			}
		})
	}
}

func TestSkillSetupEventMigrationRenameFailuresRollbackPair(t *testing.T) {
	for failAt := 1; failAt <= 4; failAt++ {
		t.Run(fmt.Sprintf("rename_%d", failAt), func(t *testing.T) {
			src := writeMultiSkillSource(t, []string{multiEventSkill, multiSharedSkill, multiMiscSkill})
			home := filepath.Join(t.TempDir(), "skills")
			writeFoldedEventMisc(t, home)
			writeOldStandaloneEvent(t, home)

			originalRename := skillSetupRename
			t.Cleanup(func() { skillSetupRename = originalRename })
			renameCalls := 0
			skillSetupRename = func(oldPath, newPath string) error {
				renameCalls++
				if renameCalls == failAt {
					return errors.New("injected rename failure")
				}
				return originalRename(oldPath, newPath)
			}

			stdout, _, err := executeMultiSkillSetupTest(t, src, []string{home}, "--skill", "event", "--yes")
			if err == nil || !strings.Contains(err.Error(), "injected rename failure") {
				t.Fatalf("rename failure %d was not returned: %v", failAt, err)
			}
			if strings.Contains(stdout, "Skill 安装完成") {
				t.Fatalf("rename failure %d reported success: %s", failAt, stdout)
			}
			assertOldEventMiscPair(t, home)
			assertNoEventMigrationStages(t, home)
		})
	}
}

func TestSkillSetupEventMigrationFailureRollsBackEarlierTargets(t *testing.T) {
	src := writeMultiSkillSource(t, []string{multiEventSkill, multiSharedSkill, multiMiscSkill})
	root := t.TempDir()
	firstHome := filepath.Join(root, "a", "skills")
	secondHome := filepath.Join(root, "b", "skills")
	for _, home := range []string{firstHome, secondHome} {
		writeFoldedEventMisc(t, home)
		writeOldStandaloneEvent(t, home)
	}

	originalRename := skillSetupRename
	t.Cleanup(func() { skillSetupRename = originalRename })
	failed := false
	skillSetupRename = func(oldPath, newPath string) error {
		if !failed && oldPath == filepath.Join(secondHome, multiMiscSkill) {
			failed = true
			return errors.New("second target failure")
		}
		return originalRename(oldPath, newPath)
	}

	_, _, err := executeMultiSkillSetupTest(t, src, []string{secondHome, firstHome}, "--skill", "event", "--yes")
	if err == nil || !strings.Contains(err.Error(), "second target failure") {
		t.Fatalf("second target failure was not returned: %v", err)
	}
	for _, home := range []string{firstHome, secondHome} {
		assertOldEventMiscPair(t, home)
		assertNoEventMigrationStages(t, home)
	}
}

func TestSkillSetupEventMigrationRollbackFailurePreservesRecoveryDirectory(t *testing.T) {
	src := writeMultiSkillSource(t, []string{multiEventSkill, multiSharedSkill, multiMiscSkill})
	home := filepath.Join(t.TempDir(), "skills")
	writeFoldedEventMisc(t, home)
	writeOldStandaloneEvent(t, home)

	originalRename := skillSetupRename
	t.Cleanup(func() { skillSetupRename = originalRename })
	skillSetupRename = func(oldPath, newPath string) error {
		if strings.HasSuffix(oldPath, filepath.Join("new-misc")) && newPath == filepath.Join(home, multiMiscSkill) {
			return errors.New("commit failure")
		}
		if strings.HasSuffix(oldPath, filepath.Join("old-misc")) && newPath == filepath.Join(home, multiMiscSkill) {
			return errors.New("rollback restore failure")
		}
		return originalRename(oldPath, newPath)
	}

	_, stderr, err := executeMultiSkillSetupTest(t, src, []string{home}, "--skill", "event", "--yes")
	if err == nil || !strings.Contains(err.Error(), "回滚不完整") || !strings.Contains(err.Error(), "恢复目录") {
		t.Fatalf("rollback failure did not expose recovery directory: %v", err)
	}
	entries, readErr := os.ReadDir(home)
	if readErr != nil {
		t.Fatal(readErr)
	}
	var recoveryRoot string
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".dws-event-migration-") {
			recoveryRoot = filepath.Join(home, entry.Name())
			break
		}
	}
	if recoveryRoot == "" {
		t.Fatal("rollback failure deleted the only recovery directory")
	}
	if !strings.Contains(err.Error(), recoveryRoot) || !strings.Contains(stderr, recoveryRoot) {
		t.Fatalf("recovery directory was not reported: err=%v stderr=%s", err, stderr)
	}
	if _, err := os.Stat(filepath.Join(recoveryRoot, "old-misc", "SKILL.md")); err != nil {
		t.Fatalf("old folded misc backup is missing from recovery directory: %v", err)
	}
	if _, err := os.Stat(filepath.Join(recoveryRoot, "old-event", "SKILL.md")); err != nil {
		t.Fatalf("old standalone Event backup is missing from recovery directory: %v", err)
	}
	if _, err := os.Stat(filepath.Join(home, multiEventSkill, "SKILL.md")); err != nil {
		t.Fatalf("rollback failure removed the live standalone Event entry: %v", err)
	}
}

func TestSkillSetupEventMigrationRollbackFailureKeepsNewEventWithoutOldStandalone(t *testing.T) {
	src := writeMultiSkillSource(t, []string{multiEventSkill, multiSharedSkill, multiMiscSkill})
	home := filepath.Join(t.TempDir(), "skills")
	writeFoldedEventMisc(t, home)

	originalRename := skillSetupRename
	t.Cleanup(func() { skillSetupRename = originalRename })
	skillSetupRename = func(oldPath, newPath string) error {
		if strings.HasSuffix(oldPath, filepath.Join("new-misc")) && newPath == filepath.Join(home, multiMiscSkill) {
			return errors.New("commit failure")
		}
		if strings.HasSuffix(oldPath, filepath.Join("old-misc")) && newPath == filepath.Join(home, multiMiscSkill) {
			return errors.New("rollback restore failure")
		}
		return originalRename(oldPath, newPath)
	}

	_, _, err := executeMultiSkillSetupTest(t, src, []string{home}, "--skill", "event", "--yes")
	if err == nil || !strings.Contains(err.Error(), "回滚不完整") {
		t.Fatalf("rollback failure was not returned: %v", err)
	}
	if _, statErr := os.Stat(filepath.Join(home, multiEventSkill, "SKILL.md")); statErr != nil {
		t.Fatalf("rollback failure removed the only live Event entry: %v", statErr)
	}
	entries, readErr := os.ReadDir(home)
	if readErr != nil {
		t.Fatal(readErr)
	}
	for _, entry := range entries {
		if !strings.HasPrefix(entry.Name(), ".dws-event-migration-") {
			continue
		}
		if _, statErr := os.Stat(filepath.Join(home, entry.Name(), "old-misc", "SKILL.md")); statErr != nil {
			t.Fatalf("rollback failure lost the folded misc recovery copy: %v", statErr)
		}
		return
	}
	t.Fatal("rollback failure did not preserve a recovery directory")
}
