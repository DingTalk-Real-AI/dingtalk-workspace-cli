package app

import (
	"bytes"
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

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/auth"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/cli"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/skillprovenance"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/skillstate"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/testseam"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/upgrade"
	bundled "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/skills"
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
	if err := migratePreviewGraySkills(home, filepath.Join(t.TempDir(), "missing", "scope"), &installedGraySkills{}, io.Discard); !errors.Is(err, fs.ErrNotExist) {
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

func TestCrossPlatformCoverageGrayLegacyMigrationKeepsOnlyPreviewEntry(t *testing.T) {
	_, _, _, ordinary := grayInstallFixture(t)
	home, scope, _ := installedGraySkillScope()
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(home, ".claude"))
	base := filepath.Join(home, ".agents", "skills")
	viewRoot := filepath.Join(filepath.Dir(scope), strings.Repeat("a", 64), "skill-view")
	active, legacy := makeLegacyGrayPreview(t, viewRoot, base)
	checkLegacyGrayPreview(t, active, legacy, true)

	var warnings bytes.Buffer
	ordinary.SetErr(&warnings)
	assertDeferred := func(t *testing.T) {
		t.Helper()
		warnings.Reset()
		if err := syncInstalledGraySkills(ordinary, nil); err != nil {
			t.Fatal(err)
		}
		checkLegacyGrayPreview(t, active, legacy, false)
		state, err := readInstalledGraySkills(scope)
		if err != nil || state.LegacyMigrated {
			t.Errorf("deferred migration was marked complete: %+v, %v", state, err)
		}
		if !strings.Contains(warnings.String(), "dws skill setup") || !strings.Contains(warnings.String(), base) {
			t.Errorf("missing setup notice for the affected Agent: %q", warnings.String())
		}
	}
	t.Run("without multi installation state", assertDeferred)
	t.Run("complete in another root and partial in this root", func(t *testing.T) {
		otherBase := filepath.Join(home, ".claude", "skills")
		copyGrayPreviewReplacementSkills(t, otherBase)
		directView := filepath.Join(viewRoot, "view-direct")
		writeLegacyGrayPreview(t, directView)
		otherLink := filepath.Join(otherBase, "dws")
		if err := skillSetupSymlink(filepath.Join(directView, "mono", "dws"), otherLink); err != nil {
			t.Fatal(err)
		}
		makeGrayInstallTarget(t, base)
		eventDir := filepath.Join(base, "dingtalk-event")
		if err := os.MkdirAll(eventDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(eventDir, "SKILL.md"), []byte("event"), 0o600); err != nil {
			t.Fatal(err)
		}
		assertDeferred(t)
		checkLegacyGrayPreview(t, directView, otherLink, false)
	})
	t.Run("full setup in both roots allows retirement", func(t *testing.T) {
		for _, name := range []string{multiSharedSkill, "dingtalk-event"} {
			if err := os.RemoveAll(filepath.Join(base, name)); err != nil {
				t.Fatal(err)
			}
		}
		copyGrayPreviewReplacementSkills(t, base)
		if err := syncInstalledGraySkills(ordinary, nil); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Lstat(legacy); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("old entry was not retired after full setup: %v", err)
		}
		backups, err := filepath.Glob(filepath.Join(home, ".dws", "skill-backups", "*", ".agents-skills-dws"))
		if err != nil || len(backups) != 1 {
			t.Fatalf("want a backup of the old entry, got %v: %v", backups, err)
		}
	})
}

func TestCrossPlatformCoverageGrayLegacyMigrationRetiresGrayOnIdentityChange(t *testing.T) {
	for _, action := range []string{"logout", "switch"} {
		t.Run(action, func(t *testing.T) {
			home, config, root, _ := grayInstallFixture(t)
			if action == "switch" {
				grayInstallLogin(t, config, "second")
			}
			cache := grayInstallLogin(t, config, "first")
			active, legacy := makeLegacyGrayPreview(t, filepath.Join(cache, "skill-view"), filepath.Join(home, ".agents", "skills"))
			checkLegacyGrayPreview(t, active, legacy, true)
			executeLegacyGrayIdentityChange(t, root, config, action)
			checkLegacyGrayPreview(t, active, legacy, false)
		})
	}
}

func TestCrossPlatformCoverageGrayLegacyMigrationExcludesPreviewReplacementLinks(t *testing.T) {
	for _, action := range []string{"logout", "switch"} {
		t.Run(action, func(t *testing.T) {
			home, config, root, _ := grayInstallFixture(t)
			if action == "switch" {
				grayInstallLogin(t, config, "second")
			}
			cache := grayInstallLogin(t, config, "first")
			base := filepath.Join(home, ".agents", "skills")
			viewRoot := filepath.Join(cache, "skill-view")
			active, legacy := makeLegacyGrayPreview(t, viewRoot, base)
			copyGrayPreviewReplacementSkills(t, base)
			linkedView := filepath.Join(viewRoot, "view-linked-product")
			writeLegacyGrayPreview(t, linkedView)
			shared := filepath.Join(base, multiSharedSkill)
			if err := os.RemoveAll(shared); err != nil {
				t.Fatal(err)
			}
			for _, name := range []string{multiSharedSkill, "dingtalk-trial"} {
				if err := skillSetupSymlink(filepath.Join(linkedView, "multi", name), filepath.Join(base, name)); err != nil {
					t.Fatal(err)
				}
			}
			checkInstalledTrial(t, base, true)
			executeLegacyGrayIdentityChange(t, root, config, action)
			checkLegacyGrayPreview(t, active, legacy, false)
			checkInstalledTrial(t, base, false)
			if got, err := os.ReadFile(filepath.Join(shared, "SKILL.md")); err != nil || bytes.Contains(got, []byte("old trial command route")) {
				t.Fatalf("direct product entry still has old account content: %v", err)
			}
			_, scope, _ := installedGraySkillScope()
			state, err := readInstalledGraySkills(scope)
			if err != nil || state.LegacyMigrated {
				t.Fatalf("preview links counted as full replacements: %+v, %v", state, err)
			}
		})
	}
}

func TestCrossPlatformCoverageGrayLegacyMigrationRetiresLinkedGrayWithFullSetup(t *testing.T) {
	_, _, _, ordinary := grayInstallFixture(t)
	home, scope, _ := installedGraySkillScope()
	base := filepath.Join(home, ".agents", "skills")
	viewRoot := filepath.Join(filepath.Dir(scope), strings.Repeat("a", 64), "skill-view")
	_, legacy := makeLegacyGrayPreview(t, viewRoot, base)
	copyGrayPreviewReplacementSkills(t, base)
	linkedView := filepath.Join(viewRoot, "view-linked-product")
	writeLegacyGrayPreview(t, linkedView)
	if err := skillSetupSymlink(filepath.Join(linkedView, "multi", "dingtalk-trial"), filepath.Join(base, "dingtalk-trial")); err != nil {
		t.Fatal(err)
	}
	t.Run("cannot activate public tree for directly linked revision", func(t *testing.T) {
		testseam.Swap(t, &skillSetupPublishPath, func(string, string) (upgrade.SkillPathPublication, error) {
			return upgrade.SkillPathPublication{}, fs.ErrPermission
		})
		if err := syncInstalledGraySkills(ordinary, nil); !errors.Is(err, fs.ErrPermission) {
			t.Fatalf("expected linked revision publication error, got %v", err)
		}
		checkLegacyGrayPreview(t, linkedView, legacy, true)
	})
	if err := syncInstalledGraySkills(ordinary, nil); err != nil {
		t.Fatal(err)
	}
	checkInstalledTrial(t, base, false)
	if _, err := os.Lstat(legacy); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("full multi installation did not retire old dws: %v", err)
	}
	state, err := readInstalledGraySkills(scope)
	if err != nil || !state.LegacyMigrated {
		t.Fatalf("full setup migration did not complete: %+v, %v", state, err)
	}
}

func executeLegacyGrayIdentityChange(t *testing.T, root *cobra.Command, config, action string) {
	t.Helper()
	if action == "logout" {
		testseam.Swap(t, &authRevokeTokenForData, func(context.Context, *auth.TokenData) error { return nil })
		authCommand := &cobra.Command{Use: "auth"}
		authCommand.AddCommand(newAuthLogoutCommand())
		root.AddCommand(authCommand)
		root.SetArgs([]string{"auth", "logout"})
	} else {
		profileCommand := &cobra.Command{Use: "profile"}
		profileCommand.AddCommand(newProfileSwitchCommand())
		root.AddCommand(profileCommand)
		root.SetArgs([]string{"profile", "switch", "gray-org:second"})
	}
	root.SetOut(io.Discard)
	root.SetErr(io.Discard)
	if err := corecmd.ExecuteForTest(root); err != nil {
		t.Fatal(err)
	}
	data, err := auth.LoadTokenDataForProfile(config, "")
	if action == "logout" && (err == nil || data != nil) {
		t.Fatal("logout did not clear the local account")
	}
	if action == "switch" && (err != nil || data == nil || data.UserID != "second") {
		t.Fatalf("profile did not switch to the second account: %v", err)
	}
}

func TestCrossPlatformCoverageGrayLegacyMigrationRetriesRetainedView(t *testing.T) {
	for _, step := range []string{"staging", "withdrawal", "activation"} {
		t.Run(step, func(t *testing.T) {
			_, _, _, ordinary := grayInstallFixture(t)
			home, scope, _ := installedGraySkillScope()
			viewRoot := filepath.Join(filepath.Dir(scope), strings.Repeat("a", 64), "skill-view")
			active, legacy := makeLegacyGrayPreview(t, viewRoot, filepath.Join(home, ".agents", "skills"))
			t.Run("failure", func(t *testing.T) {
				switch step {
				case "staging":
					testseam.Swap(t, &skillSetupPublishTemp, func(string, string) (string, error) {
						return "", fs.ErrPermission
					})
				case "withdrawal":
					testseam.Swap(t, &skillSetupPublishRename, func(string, string) error {
						return fs.ErrPermission
					})
				case "activation":
					testseam.Swap(t, &skillSetupPublishPath, func(string, string) (upgrade.SkillPathPublication, error) {
						return upgrade.SkillPathPublication{}, fs.ErrPermission
					})
				}
				if err := syncInstalledGraySkills(ordinary, nil); !errors.Is(err, fs.ErrPermission) {
					t.Fatalf("expected %s to fail, got %v", step, err)
				}
				checkLegacyGrayPreview(t, active, legacy, true)
			})
			if err := syncInstalledGraySkills(ordinary, nil); err != nil {
				t.Fatal(err)
			}
			checkLegacyGrayPreview(t, active, legacy, false)
		})
	}
}

func TestCrossPlatformCoverageGrayLegacyReplacementErrors(t *testing.T) {
	view := filepath.Join(t.TempDir(), "view-previous")
	if err := replaceLegacyGrayPreviewMulti(view); err != nil {
		t.Fatalf("a missing revision has no gray content: %v", err)
	}
	writeLegacyGrayPreview(t, view)
	t.Run("cannot inspect revision", func(t *testing.T) {
		testseam.Swap(t, &skillSetupLstat, func(string) (os.FileInfo, error) { return nil, fs.ErrPermission })
		if err := replaceLegacyGrayPreviewMulti(view); !errors.Is(err, fs.ErrPermission) {
			t.Fatalf("expected revision read failure, got %v", err)
		}
	})
	t.Run("will not replace a redirected revision", func(t *testing.T) {
		redirect := filepath.Join(filepath.Dir(view), "view-redirect")
		if err := skillSetupSymlink(view, redirect); err != nil {
			t.Fatal(err)
		}
		if err := replaceLegacyGrayPreviewMulti(redirect); err == nil {
			t.Fatal("accepted a redirected revision")
		}
		checkInstalledTrial(t, filepath.Join(view, "multi"), true)
	})
	for _, blocked := range []string{"multi", publicLegacyGrayPreviewMarker} {
		t.Run("cannot prepare "+blocked, func(t *testing.T) {
			stage := t.TempDir()
			if blocked == "multi" {
				if err := os.WriteFile(filepath.Join(stage, "multi"), nil, 0600); err != nil {
					t.Fatal(err)
				}
			} else if err := os.MkdirAll(filepath.Join(stage, "multi", blocked), 0700); err != nil {
				t.Fatal(err)
			}
			testseam.Swap(t, &skillSetupPublishTemp, func(string, string) (string, error) { return stage, nil })
			if err := replaceLegacyGrayPreviewMulti(view); err == nil {
				t.Fatal("published an incomplete public tree")
			}
			checkInstalledTrial(t, filepath.Join(view, "multi"), true)
		})
	}
	t.Run("a concurrent activation blocks restoration", func(t *testing.T) {
		var stage string
		testseam.Swap(t, &skillSetupPublishPath, func(staged, dest string) (upgrade.SkillPathPublication, error) {
			stage = filepath.Dir(staged)
			if err := os.Mkdir(dest, 0700); err != nil {
				return upgrade.SkillPathPublication{}, err
			}
			return upgrade.SkillPathPublication{}, fs.ErrExist
		})
		if err := replaceLegacyGrayPreviewMulti(view); !errors.Is(err, fs.ErrExist) || !strings.Contains(err.Error(), "恢复失败") {
			t.Fatalf("expected collision while restoring previous content, got %v", err)
		}
		checkInstalledTrial(t, filepath.Join(stage, "previous"), true)
	})
}

func TestCrossPlatformCoverageGrayPreviewIgnoresUnmanagedLinks(t *testing.T) {
	grayInstallFixture(t)
	home, scope, _ := installedGraySkillScope()
	viewRoot := filepath.Join(filepath.Dir(scope), strings.Repeat("a", 64), "skill-view")
	_, legacy := makeLegacyGrayPreview(t, viewRoot, filepath.Join(home, ".agents", "skills"))
	if err := os.WriteFile(filepath.Join(filepath.Dir(legacy), "README.md"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if links, _ := legacyGrayProductPreviewLinks([]string{filepath.Dir(legacy)}, filepath.Dir(scope)); len(links) != 0 {
		t.Fatalf("ordinary file or mono entry was treated as a multi link: %v", links)
	}
	readlink := skillSetupReadlink
	testseam.Swap(t, &skillSetupReadlink, func(path string) (string, error) {
		if sameSkillSetupPath(path, legacy) {
			return "", fs.ErrPermission
		}
		return readlink(path)
	})
	if links, _ := legacyGrayPreviewLinks(detectExistingAgentHomes(home), viewRoot); len(links) != 0 {
		t.Fatalf("unreadable link was treated as managed: %v", links)
	}
	foreignView := filepath.Join(t.TempDir(), "view-foreign")
	if err := os.Mkdir(foreignView, 0755); err != nil {
		t.Fatal(err)
	}
	foreignActive := filepath.Join(viewRoot, "foreign-active")
	if err := skillSetupSymlink(foreignView, foreignActive); err != nil {
		t.Fatal(err)
	}
	if got := graySkillViewRevision(foreignActive); got != "" {
		t.Fatalf("accepted an active link outside its cache: %s", got)
	}
}

func makeLegacyGrayPreview(t *testing.T, viewRoot, base string) (active, legacy string) {
	t.Helper()
	oldView := filepath.Join(viewRoot, "view-previous")
	writeLegacyGrayPreview(t, oldView)
	if err := os.MkdirAll(base, 0o755); err != nil {
		t.Fatal(err)
	}
	active, legacy = filepath.Join(viewRoot, "active"), filepath.Join(base, "dws")
	if err := skillSetupSymlink(oldView, active); err != nil {
		t.Fatal(err)
	}
	if err := skillSetupSymlink(filepath.Join(active, "mono", "dws"), legacy); err != nil {
		t.Fatal(err)
	}
	return active, legacy
}

func writeLegacyGrayPreview(t *testing.T, view string) {
	t.Helper()
	for name, body := range map[string]string{
		"mono/dws/SKILL.md":                                    "old gray preview",
		"multi/dingtalk-trial/SKILL.md":                        "old gray product",
		"multi/dingtalk-trial/references/guide.md":             "完整说明",
		"multi/dingtalk-shared/SKILL.md":                       "old trial command route",
		"multi/dingtalk-shared/references/gray/trial/guide.md": "old trial command guide",
	} {
		path := filepath.Join(view, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func checkLegacyGrayPreview(t *testing.T, view, legacy string, grayPresent bool) {
	t.Helper()
	if got, err := os.ReadFile(filepath.Join(legacy, "SKILL.md")); err != nil || string(got) != "old gray preview" {
		t.Fatalf("legacy entry is no longer readable: %q, %v", got, err)
	}
	multi := filepath.Join(view, "multi")
	checkInstalledTrial(t, multi, grayPresent)
	path := filepath.Join(multi, multiSharedSkill, "references", "gray", "trial", "guide.md")
	if _, err := os.Stat(path); grayPresent && err != nil || !grayPresent && !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("gray command guide presence want %v: %v", grayPresent, err)
	}
	if !grayPresent {
		want, err := fs.ReadFile(bundled.FS, "multi/"+multiSharedSkill+"/SKILL.md")
		if err != nil {
			t.Fatal(err)
		}
		if actual, err := os.ReadFile(filepath.Join(multi, multiSharedSkill, "SKILL.md")); err != nil || !bytes.Equal(actual, want) {
			t.Fatalf("public Skill was not restored to bundled content: %v", err)
		}
	}
}

func copyGrayPreviewReplacementSkills(t *testing.T, base string) {
	t.Helper()
	source, err := fs.Sub(bundled.FS, "multi")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.CopyFS(base, source); err != nil {
		t.Fatal(err)
	}
}

func TestCrossPlatformCoverageGrayLegacyMigrationBacksUpPreviewLinks(t *testing.T) {
	_, _, _, ordinary := grayInstallFixture(t)
	home, scope, _ := installedGraySkillScope()
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(home, ".claude"))
	viewRoot := filepath.Join(filepath.Dir(scope), strings.Repeat("a", 64), "skill-view")
	oldView := filepath.Join(viewRoot, "view-previous")
	oldSkill := filepath.Join(oldView, "mono", "dws")
	active := filepath.Join(viewRoot, "active")
	writeSkill := func(dir, body string) {
		t.Helper()
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	writeSkill(oldSkill, "old gray preview")
	if err := skillSetupSymlink(oldView, active); err != nil {
		t.Fatal(err)
	}

	activeLink := filepath.Join(home, ".agents", "skills", "dws")
	revisionLink := filepath.Join(home, ".claude", "skills", "dws")
	foreignLink := filepath.Join(home, ".cursor", "skills", "dws")
	ordinarySkill := filepath.Join(home, ".openclaw", "skills", "dws")
	foreignSkill := filepath.Join(filepath.Dir(viewRoot), "unrelated", "skill-view", "active", "mono", "dws")
	writeSkill(foreignSkill, "other preview")
	writeSkill(ordinarySkill, "user skill")
	originalTargets := map[string]string{}
	for link, target := range map[string]string{
		activeLink: filepath.Join(active, "mono", "dws"), revisionLink: oldSkill, foreignLink: foreignSkill,
	} {
		if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := skillSetupSymlink(target, link); err != nil {
			t.Fatal(err)
		}
		got, err := os.Readlink(link)
		if err != nil {
			t.Fatal(err)
		}
		originalTargets[link] = got
	}
	relative, err := filepath.Rel(filepath.Dir(revisionLink), oldSkill)
	if err != nil {
		t.Fatal(err)
	}
	// Exercise relative preview link resolution even on Windows, where setup
	// creates absolute directory junctions.
	readlink := skillSetupReadlink
	testseam.Swap(t, &skillSetupReadlink, func(path string) (string, error) {
		if sameSkillSetupPath(path, revisionLink) {
			return relative, nil
		}
		return readlink(path)
	})

	for _, link := range []string{activeLink, revisionLink} {
		copyGrayPreviewReplacementSkills(t, filepath.Dir(link))
	}
	t.Run("backup failure preserves the active view for retry", func(t *testing.T) {
		backup := skillSetupBackupAndRemove
		testseam.Swap(t, &skillSetupBackupAndRemove, func(home, path string) (string, error) {
			if path == revisionLink {
				return "", fs.ErrPermission
			}
			return backup(home, path)
		})
		if err := syncInstalledGraySkills(ordinary, nil); !errors.Is(err, fs.ErrPermission) {
			t.Fatalf("gray migration did not stop on backup failure: %v", err)
		}
		if got, err := os.Readlink(active); err != nil || !sameSkillSetupPath(got, oldView) {
			t.Fatalf("active view changed after backup failure: %q, %v", got, err)
		}
		if got, err := os.ReadFile(filepath.Join(activeLink, "SKILL.md")); err != nil || string(got) != "old gray preview" {
			t.Fatalf("preview link no longer works after backup failure: %q, %v", got, err)
		}
	})
	for _, step := range []string{"publication", "activation"} {
		t.Run(step+" failure restores the preview links", func(t *testing.T) {
			if step == "publication" {
				testseam.Swap(t, &skillSetupPublishPath, func(string, string) (upgrade.SkillPathPublication, error) {
					return upgrade.SkillPathPublication{}, fs.ErrPermission
				})
			} else {
				testseam.Swap(t, &skillSetupPublishRename, func(src, dest string) error {
					if filepath.Base(dest) == "active" && samePhysicalSkillSetupPath(filepath.Dir(dest), viewRoot) {
						return fs.ErrPermission
					}
					return os.Rename(src, dest)
				})
			}
			if err := syncInstalledGraySkills(ordinary, nil); !errors.Is(err, fs.ErrPermission) {
				t.Fatalf("gray migration did not surface %s failure: %v", step, err)
			}
			for _, link := range []string{activeLink, revisionLink} {
				if got, err := os.ReadFile(filepath.Join(link, "SKILL.md")); err != nil || string(got) != "old gray preview" {
					t.Errorf("%s failure broke %s: %q, %v", step, link, got, err)
				}
			}
			if got, err := os.Readlink(active); err != nil || !sameSkillSetupPath(got, oldView) {
				t.Fatalf("%s failure changed active: %q, %v", step, got, err)
			}
		})
	}

	if err := syncInstalledGraySkills(ordinary, nil); err != nil {
		t.Fatal(err)
	}
	state, err := readInstalledGraySkills(scope)
	if err != nil || !state.LegacyMigrated {
		t.Fatalf("migration state = %+v, %v", state, err)
	}
	if _, err := os.Stat(filepath.Join(active, "multi", multiSharedSkill, "SKILL.md")); err != nil {
		t.Fatalf("missing multi preview: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(active, "mono")); !os.IsNotExist(err) {
		t.Fatalf("new preview still includes the retired layout: %v", err)
	}
	for link, name := range map[string]string{activeLink: ".agents-skills-dws", revisionLink: ".claude-skills-dws"} {
		if _, err := os.Lstat(link); !os.IsNotExist(err) {
			t.Errorf("preview link remains at %s: %v", link, err)
		}
		backups, err := filepath.Glob(filepath.Join(home, ".dws", "skill-backups", "*", name))
		if err != nil || len(backups) != 1 {
			t.Fatalf("want one backup for %s, got %v: %v", link, backups, err)
		}
		if got, err := os.Readlink(backups[0]); err != nil || got != originalTargets[link] {
			t.Errorf("backup target for %s = %q, %v", link, got, err)
		}
	}
	if got, err := os.Readlink(foreignLink); err != nil || got != originalTargets[foreignLink] {
		t.Errorf("unrelated preview link changed: %q, %v", got, err)
	}
	if got, err := os.ReadFile(filepath.Join(ordinarySkill, "SKILL.md")); err != nil || string(got) != "user skill" {
		t.Errorf("ordinary dws Skill changed: %q, %v", got, err)
	}
}

func TestCrossPlatformCoverageGrayPreviewTargetRequiresExistingRelativeBase(t *testing.T) {
	dir := t.TempDir()
	if got := legacyGrayPreviewTargetView(filepath.Join(dir, "missing"), filepath.Join("..", "active", "mono", "dws"), dir); got != "" {
		t.Fatal("accepted preview target from a missing Agent directory")
	}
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
