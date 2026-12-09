package app

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/cli"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/skillprovenance"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/skillstate"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/testseam"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/upgrade"
	"github.com/spf13/cobra"
)

func TestCrossPlatformCoverageGrayInstalledStateFailures(t *testing.T) {
	home, config, root, ordinary := grayInstallFixture(t)
	trial, _, _ := root.Find([]string{"trial"})
	trial.Annotations[cli.GrayCachedProduct] = "trial"
	_, scope, _ := installedGraySkillScope()
	base := filepath.Join(home, ".agents", "skills")
	makeGrayInstallTarget(t, base)
	cache := grayInstallLogin(t, config, "first")
	writeTestGraySnapshot(t, cache, cli.GrayGrants{Products: []string{"trial"}}, time.Now().Add(time.Minute))
	if err := skillstate.Write(home, skillstate.State{ManagedSkills: []skillprovenance.Record{{Name: multiSharedSkill}}}); err != nil {
		t.Fatal(err)
	}
	call := func() error { return syncInstalledGraySkills(ordinary, nil) }
	t.Run("without local identity directory", func(t *testing.T) {
		testseam.Swap(t, &skillSetupUserHomeDir, func() (string, error) { return "", fs.ErrPermission })
		if err := call(); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("cannot resolve config", func(t *testing.T) {
		testseam.Swap(t, &graySkillAbs, func(string) (string, error) { return "", fs.ErrNotExist })
		if _, got, _ := installedGraySkillScope(); got != "" {
			t.Fatalf("unexpected installation scope %q", got)
		}
	})
	t.Run("missing home directory", func(t *testing.T) {
		testseam.Swap(t, &skillSetupUserHomeDir, func() (string, error) { return filepath.Join(home, "missing"), nil })
		if _, got, _ := installedGraySkillScope(); got != "" {
			t.Fatalf("unexpected installation scope %q", got)
		}
	})
	t.Run("cancelled lock", func(t *testing.T) {
		ctx, cancel := context.WithCancel(ordinary.Context())
		cancel()
		old := ordinary.Context()
		ordinary.SetContext(ctx)
		t.Cleanup(func() { ordinary.SetContext(old) })
		if err := call(); !errors.Is(err, context.Canceled) {
			t.Fatalf("sync ignored cancellation: %v", err)
		}
		if err := os.MkdirAll(scope, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(scope, "state.json"), []byte("{}"), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := beginInstalledGraySkillIdentityChange(ctx); !errors.Is(err, context.Canceled) {
			t.Fatalf("switch ignored cancellation: %v", err)
		}
	})
	t.Run("unreadable installation receipt", func(t *testing.T) {
		state := filepath.Join(scope, "state.json")
		if err := os.Remove(state); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(state, 0700); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Remove(state) })
		if err := call(); err == nil {
			t.Fatal("sync ignored state read error")
		}
		if _, err := beginInstalledGraySkillIdentityChange(nil); err == nil {
			t.Fatal("account switch ignored state read error")
		}
		root.SetOut(io.Discard)
		// The ordinary command logs the failure without replacing user files.
		syncBusinessGraySkills(ordinary, &GlobalFlags{}, nil)
		if err := switchProfileAndWrite(ordinary, config, "gray-org:first", false); err == nil {
			t.Fatal("profile switch continued despite a corrupt receipt")
		}
		mono := newSkillSetupCommand()
		if err := mono.Flags().Set("mode", "mono"); err != nil {
			t.Fatal(err)
		}
		if err := mono.Flags().Set("target", "codex"); err != nil {
			t.Fatal(err)
		}
		if err := mono.Flags().Set("yes", "true"); err != nil {
			t.Fatal(err)
		}
		testseam.Swap(t, &skillSetupResolveTargets, func(string, string) ([]string, error) { return []string{base}, nil })
		mono.SetContext(ordinary.Context())
		if err := runSkillSetup(mono, nil); err == nil {
			t.Fatal("mono install continued despite a corrupt receipt")
		}
	})
	t.Run("migration and login receipt writes", func(t *testing.T) {
		testseam.Swap(t, &writeGraySkillState, func(string, []byte) error { return fs.ErrPermission })
		if err := call(); !errors.Is(err, fs.ErrPermission) {
			t.Fatalf("migration did not report write failure: %v", err)
		}
		state := filepath.Join(scope, "state.json")
		if err := os.WriteFile(state, []byte(`{"legacy_migrated":true}`), 0600); err != nil {
			t.Fatal(err)
		}
		if err := call(); !errors.Is(err, fs.ErrPermission) {
			t.Fatalf("sync did not report account receipt failure: %v", err)
		}
	})
	t.Run("graduated installation stays offline", func(t *testing.T) {
		plainRoot := &cobra.Command{Use: "dws"}
		plainRoot.SetContext(ordinary.Context())
		if err := syncInstalledGraySkills(plainRoot, func(*cobra.Command, cli.GrayMode) (cli.GrayGrants, error) {
			t.Fatal("graduated invocation called Portal")
			return cli.GrayGrants{}, nil
		}); err != nil {
			t.Fatal(err)
		}
	})
	if err := migratePreviewGraySkills(filepath.Join(t.TempDir(), "missing", "scope"), &installedGraySkills{}); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("missing migration scope: %v", err)
	}
}

func TestCrossPlatformCoverageGrayTargetRecoveryRejectsUnownedCopies(t *testing.T) {
	home, _, _, _ := grayInstallFixture(t)
	base := filepath.Join(home, ".agents", "skills")
	if targets := verifiedGraySkillTargets(home, nil); len(targets) != 0 {
		t.Fatal(targets)
	}
	makeGrayInstallTarget(t, base)
	for _, state := range []*skillstate.State{
		{},
		{OfficialSkills: []string{"different"}, UpdatedSkills: []string{multiSharedSkill}},
		{OfficialSkills: []string{multiSharedSkill}, UpdatedSkills: []string{multiSharedSkill}},
	} {
		if targets := recoverMultiTargets(home, state); len(targets) != 0 {
			t.Fatalf("unproven legacy installation: %+v", targets)
		}
	}
	target, ok := skillstate.ObserveMultiTarget(base, base, multiSharedSkill)
	if !ok {
		t.Fatal("cannot observe fixture")
	}
	if targets := verifiedGraySkillTargets(home, []skillstate.MultiTarget{
		{Path: "relative", Canonical: target.Canonical},
		{Path: target.Path, Canonical: filepath.Join(home, "wrong")},
		{Path: target.Path, Canonical: target.Canonical, Method: skillstate.SkillLink},
	}); len(targets) != 0 {
		t.Fatalf("unexpected target: %+v", targets)
	}
	t.Run("read error", func(t *testing.T) {
		testseam.Swap(t, &skillSetupReadState, func(string) (*skillstate.State, bool, error) { return nil, false, fs.ErrPermission })
		if _, err := loadGraySkillTargets(home); !errors.Is(err, fs.ErrPermission) {
			t.Fatalf("installer state read not reported: %v", err)
		}
	})
	t.Run("recovery write error", func(t *testing.T) {
		record, err := skillprovenance.Build(multiSharedSkill, filepath.Join(base, multiSharedSkill), "old", skillprovenance.SourceUpgrade)
		if err != nil {
			t.Fatal(err)
		}
		state := &skillstate.State{
			OfficialSkills: []string{multiSharedSkill},
			UpdatedSkills:  []string{multiSharedSkill},
			ManagedSkills:  []skillprovenance.Record{record},
		}
		testseam.Swap(t, &skillSetupReadState, func(string) (*skillstate.State, bool, error) { return state, true, nil })
		testseam.Swap(t, &skillSetupWriteState, func(string, skillstate.State) error { return fs.ErrPermission })
		if _, err := loadGraySkillTargets(home); !errors.Is(err, fs.ErrPermission) {
			t.Fatalf("recovered receipt write not reported: %v", err)
		}
	})
}

func TestCrossPlatformCoverageGrayInstalledPublicationRollback(t *testing.T) {
	for _, step := range []string{"stage", "unresolvable link", "link", "copy", "validation", "read receipt", "before rename", "rename", "after rename"} {
		t.Run(step, func(t *testing.T) {
			home, _, _, _ := grayInstallFixture(t)
			_, scope, _ := installedGraySkillScope()
			base := filepath.Join(home, ".agents", "skills")
			makeGrayInstallTarget(t, base)
			item := graySkillInstall{
				target: skillstate.MultiTarget{Path: base, Method: skillstate.SkillCopy, Canonical: base},
				skill:  graySkillCatalog[0],
				digest: "test-generation",
			}
			switch step {
			case "stage":
				testseam.Swap(t, &skillSetupPublishTemp, func(string, string) (string, error) { return "", fs.ErrPermission })
			case "unresolvable link":
				item.target.Method = skillstate.SkillLink
				item.target.Canonical = "relative"
			case "link":
				item.target.Method = skillstate.SkillLink
				testseam.Swap(t, &skillSetupSymlink, func(string, string) error { return fs.ErrPermission })
			case "copy":
				item.skill.Files = fstest.MapFS{"bad": {Mode: fs.ModeDevice}}
			case "validation":
				item.skill.Files = fstest.MapFS{"SKILL.md": {Data: []byte("invalid metadata")}}
			case "read receipt":
				testseam.Swap(t, &readGraySkillReceipt, func(string) (upgrade.SkillPathReceipt, error) { return upgrade.SkillPathReceipt{}, fs.ErrPermission })
			case "before rename":
				testseam.Swap(t, &writeGraySkillState, func(string, []byte) error { return fs.ErrPermission })
			case "rename":
				testseam.Swap(t, &skillSetupPublishPath, func(string, string) (upgrade.SkillPathPublication, error) {
					return upgrade.SkillPathPublication{}, fs.ErrPermission
				})
			case "after rename":
				write := writeGraySkillState
				testseam.Swap(t, &writeGraySkillState, func(path string, data []byte) error {
					if !strings.Contains(string(data), `"pending":true`) {
						return fs.ErrPermission
					}
					return write(path, data)
				})
			}
			var state installedGraySkills
			destination := filepath.Join(base, item.skill.Name)
			if err := publishInstalledGraySkill(scope, &state, item, destination); err == nil {
				t.Fatal("accepted incomplete publication")
			}
			checkInstalledTrial(t, base, false)
			if _, err := os.Lstat(destination); !errors.Is(err, fs.ErrNotExist) {
				t.Fatalf("incomplete package left in place: %v", err)
			}
		})
	}
}

func TestCrossPlatformCoverageGrayPendingReceiptRecovery(t *testing.T) {
	home, _, _, _ := grayInstallFixture(t)
	_, scope, _ := installedGraySkillScope()
	base := filepath.Join(home, ".agents", "skills")
	makeGrayInstallTarget(t, base)
	item := graySkillInstall{target: skillstate.MultiTarget{Path: base, Method: skillstate.SkillCopy, Canonical: base}, skill: graySkillCatalog[0], digest: "generation"}
	var state installedGraySkills
	path := filepath.Join(base, item.skill.Name)
	if err := publishInstalledGraySkill(scope, &state, item, path); err != nil {
		t.Fatal(err)
	}
	state.Skills[0].Pending = true
	t.Run("recovery write error", func(t *testing.T) {
		testseam.Swap(t, &writeGraySkillState, func(string, []byte) error { return fs.ErrPermission })
		temp := installedGraySkills{Skills: append([]installedGraySkill(nil), state.Skills...)}
		if err := retireInstalledGraySkills(scope, &temp, nil); !errors.Is(err, fs.ErrPermission) {
			t.Fatalf("recovered receipt write error: %v", err)
		}
	})
	keep := map[string]string{path: item.digest}
	if err := retireInstalledGraySkills(scope, &state, keep); err != nil || len(state.Skills) != 1 || state.Skills[0].Pending {
		t.Fatalf("cannot recover pending receipt: %+v, %v", state, err)
	}
	t.Run("retirement error", func(t *testing.T) {
		testseam.Swap(t, &retireGraySkillPath, func(string, upgrade.SkillPathReceipt) error { return fs.ErrPermission })
		if err := publishInstalledGraySkills(scope, &state, nil, nil, cli.GrayGrants{}); !errors.Is(err, fs.ErrPermission) || len(state.Skills) != 1 {
			t.Fatalf("failed to retain ownership for later cleanup: %v, %+v", err, state)
		}
	})
	t.Run("retired state write error", func(t *testing.T) {
		testseam.Swap(t, &writeGraySkillState, func(string, []byte) error { return fs.ErrPermission })
		if err := retireInstalledGraySkills(scope, &state, nil); !errors.Is(err, fs.ErrPermission) {
			t.Fatalf("retirement state write error: %v", err)
		}
	})
}

func TestCrossPlatformCoverageGrayInstalledSyncRejectsOverrideFlags(t *testing.T) {
	root := &cobra.Command{Use: "dws"}
	sync := newSkillSyncInstalledCommand()
	root.AddCommand(sync)
	for _, flag := range []string{"profile", "token", "dry-run"} {
		sync.Flags().String(flag, "", "")
	}
	if err := sync.Flags().Set("profile", "another"); err != nil {
		t.Fatal(err)
	}
	if err := sync.RunE(sync, nil); err == nil {
		t.Fatal("explicit account override accepted")
	}
	sync.Flags().Lookup("profile").Changed = false
	testseam.Swap(t, &skillSetupUserHomeDir, func() (string, error) { return "", fs.ErrNotExist })
	if err := sync.RunE(sync, nil); err != nil {
		t.Fatal(err)
	}
}

func TestCrossPlatformCoverageGrayLegacyMigrationPreservesViewOnFailure(t *testing.T) {
	home, config, _, ordinary := grayInstallFixture(t)
	cache := grayInstallLogin(t, config, "first")
	grants := cli.GrayGrants{Products: []string{"trial"}}
	legacy := filepath.Join(cache, "skill-view")
	if err := os.MkdirAll(legacy, 0700); err != nil {
		t.Fatal(err)
	}
	view, err := publishGraySkillView(legacy, grants, graySkillCatalog)
	if err != nil {
		t.Fatal(err)
	}
	readlink := skillSetupReadlink
	testseam.Swap(t, &skillSetupReadlink, func(path string) (string, error) {
		target, err := readlink(path)
		if err == nil && path == view {
			// Windows junction targets include a trailing separator.
			target = filepath.Clean(target) + string(filepath.Separator)
		}
		return target, err
	})
	_, scope, _ := installedGraySkillScope()
	if !hasInstalledGraySkillWork(home, scope, false) {
		t.Fatal("did not detect the old account Skill")
	}
	testseam.Swap(t, &skillSetupStat, func(string) (os.FileInfo, error) { return nil, fs.ErrPermission })
	if err := syncInstalledGraySkills(ordinary, nil); !errors.Is(err, fs.ErrPermission) {
		t.Fatalf("legacy migration failure was suppressed: %v", err)
	}
	checkInstalledTrial(t, filepath.Join(view, "multi"), true)
}

func TestCrossPlatformCoverageGraySwitchDoesNotPublishWhileRetirementFails(t *testing.T) {
	home, config, root, ordinary := grayInstallFixture(t)
	base := filepath.Join(home, ".agents", "skills")
	makeGrayInstallTarget(t, base)
	trial, _, _ := root.Find([]string{"trial"})
	trial.Annotations[cli.GrayCachedProduct] = "trial"
	_, scope, _ := installedGraySkillScope()
	state := installedGraySkills{Owner: "previous", LegacyMigrated: true}
	item := graySkillInstall{target: skillstate.MultiTarget{Path: base, Method: skillstate.SkillCopy, Canonical: base}, skill: graySkillCatalog[0]}
	if err := publishInstalledGraySkill(scope, &state, item, filepath.Join(base, item.skill.Name)); err != nil {
		t.Fatal(err)
	}
	grayInstallLogin(t, config, "new")
	testseam.Swap(t, &retireGraySkillPath, func(string, upgrade.SkillPathReceipt) error { return fs.ErrPermission })
	if err := syncInstalledGraySkills(ordinary, func(*cobra.Command, cli.GrayMode) (cli.GrayGrants, error) {
		t.Fatal("cannot request grants before old ownership retires")
		return cli.GrayGrants{}, nil
	}); !errors.Is(err, fs.ErrPermission) {
		t.Fatalf("sync did not stop after retirement failure: %v", err)
	}
	checkInstalledTrial(t, base, true)
}

func TestCrossPlatformCoverageGrayRecoversLegacyLinkedAdapter(t *testing.T) {
	home, _, _, _ := grayInstallFixture(t)
	canonical := filepath.Join(home, ".agents", "skills")
	makeGrayInstallTarget(t, canonical)
	adapter := filepath.Join(home, ".claude", "skills")
	if err := os.MkdirAll(adapter, 0700); err != nil {
		t.Fatal(err)
	}
	if targets := recoverMultiTargets(home, &skillstate.State{
		OfficialSkills: []string{multiSharedSkill}, UpdatedSkills: []string{multiSharedSkill}, ManagedSkills: []skillprovenance.Record{{Name: multiSharedSkill}},
	}); len(targets) != 0 {
		t.Fatalf("accepted targets without matching receipts: %v", targets)
	}
	target := filepath.Join(canonical, multiSharedSkill)
	relative, err := filepath.Rel(adapter, target)
	if err != nil {
		t.Fatal(err)
	}
	if err := skillSetupSymlink(skillSetupLinkTarget(target, relative), filepath.Join(adapter, multiSharedSkill)); err != nil {
		t.Fatal(err)
	}
	expected, err := skillprovenance.Build(multiSharedSkill, target, "old", skillprovenance.SourceUpgrade)
	if err != nil {
		t.Fatal(err)
	}
	targets := recoverMultiTargets(home, &skillstate.State{
		OfficialSkills: []string{multiSharedSkill}, UpdatedSkills: []string{multiSharedSkill}, ManagedSkills: []skillprovenance.Record{expected},
	})
	if len(targets) != 2 || targets[1].Method != skillstate.SkillLink {
		t.Fatalf("did not recover linked adapter: %+v", targets)
	}
}
