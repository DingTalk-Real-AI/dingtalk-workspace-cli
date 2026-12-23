package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/auth"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/cli"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd/contract"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/keychain"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/pipeline"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/skillprovenance"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/skillstate"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/testseam"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/upgrade"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/pkg/edition"
	"github.com/spf13/cobra"
)

func grayTestProfile(t *testing.T) (string, string) {
	t.Helper()
	profile, cache := grayTestProfileIn(t, t.TempDir())
	if runtime.GOOS == "windows" {
		t.Cleanup(func() { _ = keychain.RemoveAuthTokenEntries(keychain.Service) })
	}
	return profile, cache
}

func grayTestProfileIn(t *testing.T, dir string) (string, string) {
	t.Helper()
	keychainDir := filepath.Join(dir, "keychain")
	t.Setenv("DWS_CONFIG_DIR", dir)
	t.Setenv("DWS_KEYCHAIN_DIR", keychainDir)
	t.Setenv("DWS_DISABLE_KEYCHAIN", "1")
	t.Setenv(keychain.TestNamespaceEnv, keychainDir)
	data := &auth.TokenData{UserID: "gray-user", CorpID: "gray-org", AccessToken: "test-gray-token", ExpiresAt: time.Now().Add(time.Hour)}
	if err := auth.SaveLoginTokenData(dir, data); err != nil {
		t.Fatal(err)
	}
	profile := data.CorpID + ":" + data.UserID
	cache := localGrayCache(dir, profile, data.AccessToken)
	if cache == "" {
		t.Fatal("missing account cache")
	}
	return profile, cache
}

func writeTestGraySnapshot(t *testing.T, cache string, grants cli.GrayGrants, expires time.Time) {
	t.Helper()
	if err := os.MkdirAll(cache, 0700); err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(graySnapshot{Expires: expires, Grants: grants})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cache, grayCacheFilename), data, 0600); err != nil {
		t.Fatal(err)
	}
}

func grayInstallFixture(t *testing.T) (home, config string, root, ordinary *cobra.Command) {
	t.Helper()
	home = t.TempDir()
	config = filepath.Join(home, ".dws")
	testseam.Swap(t, &skillSetupUserHomeDir, func() (string, error) { return home, nil })
	keychainDir := filepath.Join(config, "keychain")
	t.Setenv("DWS_CONFIG_DIR", config)
	t.Setenv("DWS_KEYCHAIN_DIR", keychainDir)
	t.Setenv("DWS_DISABLE_KEYCHAIN", "1")
	t.Setenv(keychain.TestNamespaceEnv, keychainDir)
	if runtime.GOOS == "windows" {
		t.Cleanup(func() { _ = keychain.RemoveAuthTokenEntries(keychain.Service) })
	}
	t.Setenv("DWS_SKILL_SOURCE", "")
	bundle := fstest.MapFS{
		"SKILL.md":            {Data: []byte("---\nname: dingtalk-trial\ndescription: Trial Skill\n---\n[Guide](references/guide.md)\n")},
		"references/guide.md": {Data: []byte("完整说明")},
	}
	testseam.Swap(t, &graySkillCatalog, []graySkill{{Product: "trial", Name: "dingtalk-trial", Files: bundle}})
	root = &cobra.Command{Use: "dws", SilenceUsage: true, SilenceErrors: true}
	root.SetContext(context.Background())
	root.PersistentFlags().String("profile", "", "")
	root.PersistentFlags().Bool("dry-run", false, "")
	business := &cobra.Command{Use: "gray-calendar"}
	ordinary = &cobra.Command{Use: "list", Run: func(*cobra.Command, []string) {}}
	ordinary.SetContext(root.Context())
	business.AddCommand(ordinary)
	root.AddCommand(business, &cobra.Command{Use: "trial", Annotations: map[string]string{cli.GrayProduct: "trial"}})
	contract.StoreProductDeclRawForTest(business.Name(), contract.ProductDecl{ID: business.Name()})
	t.Cleanup(func() { contract.ClearProductDeclForTest(business.Name()) })
	return
}

func grayInstallLogin(t *testing.T, config, user string) string {
	t.Helper()
	data := &auth.TokenData{UserID: user, CorpID: "gray-org", AccessToken: "test-gray-" + user, ExpiresAt: time.Now().Add(time.Hour)}
	if err := auth.SaveLoginTokenData(config, data); err != nil {
		t.Fatal(err)
	}
	profile := auth.TokenProfileSelector(data)
	if _, err := auth.SetCurrentProfile(config, profile); err != nil {
		t.Fatal(err)
	}
	return localGrayCache(config, profile, "")
}

func makeGrayInstallTarget(t *testing.T, path string) {
	t.Helper()
	root := filepath.Join(path, multiSharedSkill)
	if err := os.MkdirAll(root, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "SKILL.md"), []byte("base skill"), 0600); err != nil {
		t.Fatal(err)
	}
}

func checkInstalledTrial(t *testing.T, base string, present bool) {
	t.Helper()
	path := filepath.Join(base, "dingtalk-trial", "references", "guide.md")
	data, err := os.ReadFile(path)
	if present && (err != nil || string(data) != "完整说明") || !present && !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("skill presence at %s want %v: %q, %v", path, present, data, err)
	}
}

func TestCrossPlatformCoverageGrayBusinessRefresh(t *testing.T) {
	home, config, root, ordinary := grayInstallFixture(t)
	shared := filepath.Join(home, ".agents", "skills")
	copyBase := filepath.Join(home, ".copy", "skills")
	linked := filepath.Join(home, ".link", "skills")
	makeGrayInstallTarget(t, shared)
	makeGrayInstallTarget(t, copyBase)
	if err := os.MkdirAll(linked, 0755); err != nil {
		t.Fatal(err)
	}
	if err := skillSetupSymlink(filepath.Join(shared, multiSharedSkill), filepath.Join(linked, multiSharedSkill)); err != nil {
		t.Fatal(err)
	}
	var targets []skillstate.MultiTarget
	for _, dest := range []string{shared, linked, copyBase} {
		target, ok := skillstate.ObserveMultiTarget(dest, shared, multiSharedSkill)
		if !ok {
			t.Fatal(dest)
		}
		targets = append(targets, target)
	}
	if targets[1].Method != skillstate.SkillLink || targets[2].Method != skillstate.SkillCopy {
		t.Fatal(targets)
	}
	if err := skillstate.Write(home, skillstate.State{MultiTargets: targets}); err != nil {
		t.Fatal(err)
	}
	hits := 0
	grants := cli.GrayGrants{Products: []string{"trial"}}
	access := func(cmd *cobra.Command, mode cli.GrayMode) (cli.GrayGrants, error) {
		hits++
		if mode != cli.GrayDiscover {
			t.Fatal(mode)
		}
		writeTestGraySnapshot(t, localGrayCache(config, "", ""), grants, time.Now().Add(time.Minute))
		return grants, nil
	}
	if err := syncInstalledGraySkills(ordinary, access); err != nil || hits != 0 {
		t.Fatal("unlogged installation queried Portal", err, hits)
	}
	first := grayInstallLogin(t, config, "first")
	t.Run("explicit token warms only its discovery cache", func(t *testing.T) {
		trial, _, err := root.Find([]string{"trial"})
		if err != nil {
			t.Fatal(err)
		}
		trial.Annotations[cli.GrayCachedProduct] = "trial"
		t.Cleanup(func() { delete(trial.Annotations, cli.GrayCachedProduct) })
		t.Setenv("DWS_ALLOW_HTTP_ENDPOINTS", "1")
		t.Setenv("DWS_TRUSTED_DOMAINS", "127.0.0.1")
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if got := r.Header.Get("x-user-access-token"); got != "managed-fixture" {
				t.Errorf("unexpected credential %q", got)
			}
			fmt.Fprint(w, `{"grayProducts":["trial"],"grayCommands":[],"ttlSeconds":300}`)
		}))
		t.Cleanup(server.Close)
		t.Cleanup(auth.PushMCPBaseURLOverride(server.URL))
		flags := &GlobalFlags{Token: "managed-fixture", Mock: true}
		managedAccess := newGrayAccess(flags)
		managedCache := explicitGrayCache(config, grayEndpoint(""), flags.Token)
		localCache := localGrayCache(config, "", "")
		if localCache == "" {
			t.Fatal("local account has no discovery cache path")
		}
		syncBusinessGraySkills(ordinary, flags, managedAccess)
		if _, ok := readGrayCache(managedCache); ok {
			t.Fatal("mock business call populated the gray cache")
		}
		flags.Mock = false
		syncBusinessGraySkills(ordinary, flags, managedAccess)
		if got, ok := readGrayCache(managedCache); !ok || len(got.Products) != 1 || got.Products[0] != "trial" {
			t.Fatalf("managed discovery cache was not populated: %v, %v", got, ok)
		}
		if _, ok := readGrayCache(localCache); ok {
			t.Fatal("managed call populated the local account's gray cache")
		}
		calls := 0
		syncBusinessGraySkills(ordinary, &GlobalFlags{Token: "unavailable-fixture"}, func(cmd *cobra.Command, mode cli.GrayMode) (cli.GrayGrants, error) {
			calls++
			if cmd != ordinary || mode != cli.GrayDiscover {
				t.Fatalf("unexpected refresh for %v in mode %v", cmd, mode)
			}
			return cli.GrayGrants{}, errors.New("discovery unavailable")
		})
		if _, ok := readGrayCache(localCache); calls != 1 || ok {
			t.Fatalf("failed explicit refresh calls=%d, local cache present=%t", calls, ok)
		}
		_, scope, _ := installedGraySkillScope()
		if receipt, err := readInstalledGraySkills(scope); err != nil || receipt.Owner != "" {
			t.Fatalf("managed call changed the installation receipt: %+v, %v", receipt, err)
		}
		checkInstalledTrial(t, shared, false)
	})
	syncBusinessGraySkills(ordinary, &GlobalFlags{Profile: "gray-org:first"}, access)
	syncBusinessGraySkills(ordinary, &GlobalFlags{}, access)
	if hits != 1 {
		t.Fatal(hits)
	}
	for _, dest := range []string{shared, linked, copyBase} {
		checkInstalledTrial(t, dest, true)
	}
	_, err := os.Readlink(filepath.Join(linked, "dingtalk-trial"))
	if err != nil {
		t.Fatal("adapter was not a link", err)
	}
	_, err = os.Readlink(filepath.Join(copyBase, "dingtalk-trial"))
	if err == nil {
		t.Fatal("copy fallback was a link")
	}
	writeTestGraySnapshot(t, first, grants, time.Now().Add(-time.Second))
	syncBusinessGraySkills(ordinary, &GlobalFlags{Profile: "other-user"}, access)
	if hits != 1 {
		t.Fatal("temporary profile changed the Skill view")
	}
	offline := func(*cobra.Command, cli.GrayMode) (cli.GrayGrants, error) {
		return cli.GrayGrants{}, errors.New("Portal offline")
	}
	if err := syncInstalledGraySkills(ordinary, offline); err != nil {
		t.Fatal(err)
	}
	for _, dest := range []string{shared, linked, copyBase} {
		checkInstalledTrial(t, dest, false)
	}
	_, scope, _ := installedGraySkillScope()
	receipt, err := readInstalledGraySkills(scope)
	if err != nil || receipt.RefreshFailedAt == 0 {
		t.Fatal("failed refresh receipt missing", err)
	}
	// Simulate a queued command that started before the failed attempt ended.
	lastFailure := receipt.RefreshFailedAt
	receipt.RefreshFailedAt = time.Now().Add(time.Second).UnixNano()
	if err := saveInstalledGraySkills(scope, &receipt); err != nil {
		t.Fatal(err)
	}
	if err := syncInstalledGraySkills(ordinary, access); err != nil || hits != 1 {
		t.Fatal("queued command repeated a failed refresh", err, hits)
	}
	receipt.RefreshFailedAt = lastFailure
	if err := saveInstalledGraySkills(scope, &receipt); err != nil {
		t.Fatal(err)
	}
	if err := syncInstalledGraySkills(ordinary, access); err != nil {
		t.Fatal(err)
	}
	checkInstalledTrial(t, shared, true)
	unlock, err := beginInstalledGraySkillIdentityChange(ordinary.Context())
	if err != nil {
		t.Fatal(err)
	}
	checkInstalledTrial(t, shared, false)
	second := grayInstallLogin(t, config, "second")
	unlock()
	writeTestGraySnapshot(t, second, cli.GrayGrants{}, time.Now().Add(time.Minute))
	if err := syncInstalledGraySkills(ordinary, access); err != nil {
		t.Fatal(err)
	}
	checkInstalledTrial(t, shared, false)
	if err := os.MkdirAll(filepath.Join(shared, "dingtalk-trial"), 0755); err != nil {
		t.Fatal(err)
	}
	foreign := filepath.Join(shared, "dingtalk-trial", "SKILL.md")
	if err := os.WriteFile(foreign, []byte("user skill"), 0600); err != nil {
		t.Fatal(err)
	}
	writeTestGraySnapshot(t, second, grants, time.Now().Add(time.Minute))
	if err := syncInstalledGraySkills(ordinary, access); err != nil {
		t.Fatal(err)
	}
	if info, err := os.ReadFile(foreign); err != nil || string(info) != "user skill" {
		t.Fatal("overwrote a user-owned Skill", err)
	}
	checkInstalledTrial(t, linked, false)
	checkInstalledTrial(t, copyBase, true)
	if err := syncInstalledGraySkills(ordinary, access); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DWS_CONFIG_DIR", filepath.Join(home, "another-config"))
	if err := syncInstalledGraySkills(ordinary, access); err != nil || hits != 2 {
		t.Fatal("unrelated config used the installation", err, hits)
	}
	checkInstalledTrial(t, copyBase, true)
}

func TestCrossPlatformCoverageGrayNormalSetupAndPreviewMigration(t *testing.T) {
	home, config, root, ordinary := grayInstallFixture(t)
	cache := grayInstallLogin(t, config, "first")
	grants := cli.GrayGrants{Products: []string{"trial"}}
	writeTestGraySnapshot(t, cache, grants, time.Now().Add(time.Minute))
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
			target = filepath.Clean(target) + string(filepath.Separator)
		}
		return target, err
	})
	checkInstalledTrial(t, filepath.Join(view, "multi"), true)
	skill := &cobra.Command{Use: "skill"}
	root.AddCommand(skill)
	skill.AddCommand(newSkillSetupCommand())
	var output bytes.Buffer
	root.SetOut(&output)
	root.SetErr(&output)
	root.SetArgs([]string{"skill", "setup", "--mode", "multi", "--target", "codex", "--yes"})
	legacyBase := filepath.Join(home, ".codex", "skills")
	makeGrayInstallTarget(t, legacyBase)
	testseam.Swap(t, &skillSetupResolveTargets, func(string) ([]string, error) {
		return []string{filepath.Join(home, ".agents", "skills"), legacyBase}, nil
	})
	if err := corecmd.ExecuteForTest(root); err != nil {
		t.Fatal(err, output.String())
	}
	checkInstalledTrial(t, filepath.Join(view, "multi"), false)
	base := filepath.Join(home, ".agents", "skills")
	checkInstalledTrial(t, base, true)
	installed, ok, err := skillstate.Read(home)
	if err != nil || !ok {
		t.Fatalf("read installation state: present=%t err=%v", ok, err)
	}
	canonicalTarget, observed := skillstate.ObserveMultiTarget(base, base, multiSharedSkill)
	if !observed || !slices.Contains(installed.MultiTargets, canonicalTarget) {
		t.Fatalf("canonical installation target is missing: %v", installed.MultiTargets)
	}
	// Older installers persisted provenance but omitted the actual roots.
	installed.MultiTargets = nil
	record, err := skillprovenance.Build(multiSharedSkill, filepath.Join(base, multiSharedSkill), "old", skillprovenance.SourceUpgrade)
	if err != nil {
		t.Fatal(err)
	}
	installed.OfficialSkills, installed.UpdatedSkills = []string{multiSharedSkill}, []string{multiSharedSkill}
	installed.ManagedSkills = []skillprovenance.Record{record}
	if err := skillstate.Write(home, *installed); err != nil {
		t.Fatal(err)
	}
	if err := syncInstalledGraySkills(ordinary, nil); err != nil {
		t.Fatal(err)
	}
	installed, ok, err = skillstate.Read(home)
	if !ok || err != nil || len(installed.MultiTargets) == 0 {
		t.Fatal(installed, err)
	}
	checkInstalledTrial(t, base, true)
}

func TestCrossPlatformCoverageGrayRootDenial(t *testing.T) {
	grayTestProfile(t)
	t.Cleanup(CloseFileLogger)
	errDenied := errors.New("not enrolled")
	called := false
	ctx := context.WithValue(context.Background(), grayProcessArgsKey{}, []string{"trial-fixture"})
	root := newRootWithGrayAccess(ctx, pipeline.NewEngine(), false, false, false, func(*GlobalFlags) cli.GrayAccess {
		return func(*cobra.Command, cli.GrayMode) (cli.GrayGrants, error) { return cli.GrayGrants{}, errDenied }
	}, func(root *cobra.Command) {
		root.AddCommand(&cobra.Command{Use: "trial-fixture", Annotations: map[string]string{cli.GrayProduct: "trial-fixture"}, Run: func(*cobra.Command, []string) { called = true }})
	})
	root.SetArgs([]string{"trial-fixture"})
	if err := root.Execute(); !errors.Is(err, errDenied) || called {
		t.Fatalf("guard %v called=%v", err, called)
	}
}

func TestCrossPlatformCoverageGrayPortalErrors(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/redirect" {
			http.Redirect(w, r, "/other", http.StatusFound)
			return
		}
		w.WriteHeader(http.StatusForbidden)
	}))
	for _, path := range []string{"/forbidden", "/redirect"} {
		if _, err := fetchGray(context.Background(), server.URL+path, "fixture"); err == nil {
			t.Fatal(path)
		}
	}
	server.Close()
	for _, url := range []string{server.URL, ":invalid"} {
		if _, err := fetchGray(context.Background(), url, "fixture"); err == nil {
			t.Fatal(url)
		}
	}
	profile, cache := grayTestProfile(t)
	cmd := &cobra.Command{Use: "dws"}
	prefix := []string{"--profile", profile}
	writeTestGraySnapshot(t, cache, cli.GrayGrants{Products: []string{"saved"}}, time.Now().Add(time.Hour))
	for _, tc := range []struct {
		args []string
		hit  bool
	}{{prefix, true}, {append(prefix, "--token=override"), false}, {append(prefix, "--token", "override"), false}} {
		cmd.SetContext(context.WithValue(context.Background(), grayProcessArgsKey{}, tc.args))
		g, err := newGrayAccess(&GlobalFlags{})(cmd, cli.GrayCached)
		if err != nil || (len(g.Products) > 0) != tc.hit {
			t.Fatal(tc.args, err, g)
		}
	}
	if _, err := newGrayAccess(&GlobalFlags{Profile: "missing:no-user"})(cmd, cli.GrayExecute); err == nil {
		t.Fatal("missing credential allowed")
	}
	t.Run("untrusted endpoint", func(t *testing.T) {
		t.Cleanup(auth.PushMCPBaseURLOverride("http://untrusted.invalid"))
		if _, err := newGrayAccess(&GlobalFlags{Profile: profile})(cmd, cli.GrayExecute); err == nil {
			t.Fatal("untrusted endpoint accepted")
		}
	})
	t.Run("host credentials", func(t *testing.T) {
		old := edition.Get()
		t.Cleanup(func() { edition.Override(old) })
		edition.Override(&edition.Hooks{TokenProvider: func(context.Context, func() (string, error)) (string, error) { return "fixture", nil }})
		if p := localGrayCache(defaultConfigDir(), profile, ""); p != "" {
			t.Fatal(p)
		}
	})
}

func TestCrossPlatformCoverageGrayPublishFailures(t *testing.T) {
	denied := errors.New("publication unavailable")
	for _, step := range []string{"stat", "stage", "render", "publish", "switch", "link", "foreign file", "foreign link", "relative target", "trailing separator target", "activation"} {
		t.Run(step, func(t *testing.T) {
			dir := t.TempDir()
			var catalog []graySkill
			g := cli.GrayGrants{Products: []string{"sample"}}
			switch step {
			case "stat":
				testseam.Swap(t, &skillSetupStat, func(string) (os.FileInfo, error) { return nil, denied })
			case "stage", "switch":
				testseam.Swap(t, &skillSetupPublishTemp, func(dir, pattern string) (string, error) {
					if strings.HasPrefix(pattern, "."+step+"-") {
						return "", denied
					}
					return os.MkdirTemp(dir, pattern)
				})
			case "render":
				catalog = []graySkill{{Product: "sample", Name: "sample", Files: fstest.MapFS{}}}
			case "publish":
				testseam.Swap(t, &skillSetupPublishPath, func(string, string) (upgrade.SkillPathPublication, error) {
					return upgrade.SkillPathPublication{}, denied
				})
			case "link":
				testseam.Swap(t, &skillSetupSymlink, func(string, string) error { return denied })
			case "activation":
				testseam.Swap(t, &skillSetupPublishRename, func(string, string) error { return denied })
			case "foreign file":
				if err := os.WriteFile(filepath.Join(dir, "active"), []byte("user"), 0600); err != nil {
					t.Fatal(err)
				}
			case "foreign link", "relative target", "trailing separator target":
				target := "unmanaged"
				switch step {
				case "relative target":
					target = "view-previous"
				case "trailing separator target":
					// Windows NTFS junctions return an absolute target with a
					// trailing separator from os.Readlink.
					target = filepath.Join(dir, "view-previous") + string(filepath.Separator)
				}
				// Windows directory junctions store an absolute target. Exercise
				// the relative-link and trailing-separator compatibility paths on every platform.
				testseam.Swap(t, &skillSetupReadlink, func(string) (string, error) { return target, nil })
			}
			_, err := publishGraySkillView(dir, g, catalog)
			if step == "relative target" || step == "trailing separator target" {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			if err == nil {
				t.Fatal("invalid publication succeeded")
			}
			if step == "foreign file" {
				data, e := os.ReadFile(filepath.Join(dir, "active"))
				if e != nil || string(data) != "user" {
					t.Fatal("foreign file changed")
				}
			}
			if step == "foreign link" {
				_, e := os.Lstat(filepath.Join(dir, "active"))
				if !errors.Is(e, fs.ErrNotExist) {
					t.Fatal("foreign link changed")
				}
			}
			stages, _ := filepath.Glob(filepath.Join(dir, ".stage-*"))
			switches, _ := filepath.Glob(filepath.Join(dir, ".switch-*"))
			if len(stages)+len(switches) != 0 {
				t.Fatal("abandoned temporary files", stages, switches)
			}
		})
	}
	t.Run("unresolvable relative directory", func(t *testing.T) {
		testseam.Swap(t, &graySkillAbs, func(string) (string, error) { return "", fs.ErrNotExist })
		if _, err := publishGraySkillView(".", cli.GrayGrants{}, nil); err == nil {
			t.Fatal("accepted missing working directory")
		}
	})
}

func TestCrossPlatformCoverageGraySwitchLink(t *testing.T) {
	restoreDenied := errors.New("restore denied")
	for _, step := range []string{"first rename", "remove", "last rename", "restore failure", "replace junction"} {
		t.Run(step, func(t *testing.T) {
			dir := t.TempDir()
			active, link := filepath.Join(dir, "active"), filepath.Join(dir, "next")
			previous := filepath.Join(dir, "old-view")
			next := filepath.Join(dir, "new-view")
			for path, target := range map[string]string{active: previous, link: next} {
				if err := os.Mkdir(target, 0755); err != nil {
					t.Fatal(err)
				}
				if err := skillSetupSymlink(target, path); err != nil {
					t.Fatal(err)
				}
			}
			attempts := 0
			testseam.Swap(t, &skillSetupPublishRename, func(a, b string) error {
				attempts++
				if attempts == 1 || step == "last rename" || step == "restore failure" {
					return fs.ErrPermission
				}
				return os.Rename(a, b)
			})
			if step == "remove" {
				testseam.Swap(t, &skillSetupRemove, func(string) error { return fs.ErrPermission })
			}
			if step == "restore failure" {
				testseam.Swap(t, &skillSetupSymlink, func(string, string) error { return restoreDenied })
			}
			err := switchGraySkillLink(link, active, previous, step != "first rename")
			want := previous
			if step == "replace junction" {
				want = next
				if err != nil {
					t.Fatal(err)
				}
			} else if !errors.Is(err, fs.ErrPermission) {
				t.Fatal(err)
			}
			if step == "restore failure" {
				if !errors.Is(err, restoreDenied) {
					t.Fatalf("activation omitted restoration failure: %v", err)
				}
				return
			}
			if got, err := os.Readlink(active); err != nil || !sameSkillSetupPath(got, want) {
				t.Fatalf("active target = %q, %v; want %s", got, err, want)
			}
		})
	}
}

type grayLimitedWriter struct{ writes int }

func (w *grayLimitedWriter) Write(p []byte) (int, error) {
	if w.writes == 0 {
		return 0, io.ErrShortWrite
	}
	w.writes--
	return len(p), nil
}

func TestCrossPlatformCoverageGrayInvalidResources(t *testing.T) {
	for _, tc := range []string{"base copy", "resource copy", "guide collision", "rename", "missing guide", "route write"} {
		t.Run(tc, func(t *testing.T) {
			stage := t.TempDir()
			files := fstest.MapFS{"SKILL.md": {Data: []byte("entry")}}
			rules := []graySkill{{Product: "sample", Command: "sample.find", Name: "dingtalk-test", Files: files}}
			switch tc {
			case "base copy":
				if err := os.WriteFile(filepath.Join(stage, "multi"), nil, 0600); err != nil {
					t.Fatal(err)
				}
			case "resource copy":
				files["bad"] = &fstest.MapFile{Mode: fs.ModeDevice, Data: []byte("missing")}
			case "guide collision":
				files["guide.md"] = &fstest.MapFile{}
			case "rename":
				testseam.Swap(t, &skillSetupRename, func(string, string) error { return fs.ErrPermission })
			case "missing guide":
				delete(files, "SKILL.md")
			case "route write":
				testseam.Swap(t, &skillSetupOpenFile, func(string, int, os.FileMode) (*os.File, error) { return nil, fs.ErrPermission })
			}
			if err := renderGraySkillView(stage, rules); err == nil {
				t.Fatal("malformed stage accepted")
			}
		})
	}
	for _, data := range []string{"not frontmatter", "---\nname: [\n---\nbody"} {
		path := filepath.Join(t.TempDir(), "SKILL.md")
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		if err := addGraySkillRoute(path, graySkill{}, "guide"); err == nil {
			t.Fatal("invalid frontmatter")
		}
	}
	if err := addGraySkillRoute(t.TempDir(), graySkill{}, "guide"); err == nil {
		t.Fatal("accepted directory as entry")
	}
	for _, n := range []int{0, 1, 2} {
		if err := writeGraySkillRoute(&grayLimitedWriter{n}, map[string]any{"name": "test"}, "body", "description", "guide"); err == nil {
			t.Fatalf("write failure %d ignored", n)
		}
	}
}

func TestCrossPlatformCoverageGrayDiscoveryLock(t *testing.T) {
	profile, cache := grayTestProfile(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"grayProducts":[],"grayCommands":[],"ttlSeconds":300}`)
	}))
	defer server.Close()
	t.Setenv("DWS_TRUSTED_DOMAINS", "127.0.0.1")
	t.Setenv("DWS_ALLOW_HTTP_ENDPOINTS", "1")
	t.Cleanup(auth.PushMCPBaseURLOverride(server.URL))
	cache = localGrayCache(defaultConfigDir(), profile, "")
	cmd := &cobra.Command{Use: "dws"}
	cmd.SetContext(context.Background())
	access := newGrayAccess(&GlobalFlags{Profile: profile})
	if err := os.MkdirAll(filepath.Dir(cache), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cache, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if g, err := access(cmd, cli.GrayDiscover); err != nil || g.TTL != 300 {
		t.Fatal("valid decision without writable cache", g, err)
	}
	if err := os.Remove(cache); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(cache, ".data.lock"), 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := access(cmd, cli.GrayDiscover); err == nil {
		t.Fatal("lock error not returned")
	}
	if err := os.Remove(filepath.Join(cache, ".data.lock")); err != nil {
		t.Fatal(err)
	}
	lock, err := auth.AcquireDualLock(context.Background(), cache)
	if err != nil {
		t.Fatal(err)
	}
	entered := make(chan struct{})
	testseam.Swap(t, &grayDiscoveryLock, func(ctx context.Context, dir string) (*auth.DualLock, error) {
		close(entered)
		return auth.AcquireDualLock(ctx, dir)
	})
	done := make(chan error, 1)
	go func() {
		g, err := access(cmd, cli.GrayDiscover)
		if err == nil && (len(g.Products) != 1 || g.Products[0] != "concurrent") {
			err = fmt.Errorf("unexpected grants %v", g)
		}
		done <- err
	}()
	<-entered
	writeTestGraySnapshot(t, cache, cli.GrayGrants{Products: []string{"concurrent"}}, time.Now().Add(time.Minute))
	lock.Release()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestCrossPlatformCoverageGrayInvalidProductSkill(t *testing.T) {
	for _, step := range []string{"multi copy", "directory name", "colliding entry", "invalid frontmatter"} {
		t.Run(step, func(t *testing.T) {
			stage := t.TempDir()
			rule := graySkill{Product: "trial", Name: "dingtalk-trial", Files: fstest.MapFS{"SKILL.md": {Data: []byte("invalid metadata")}}}
			switch step {
			case "multi copy":
				if err := os.WriteFile(filepath.Join(stage, "multi"), nil, 0600); err != nil {
					t.Fatal(err)
				}
			case "directory name":
				rule.Name = "../bad"
			case "colliding entry":
				rule.Name = "dingtalk-calendar"
			}
			if err := renderGraySkillView(stage, []graySkill{rule}); err == nil {
				t.Fatal("invalid product Skill accepted")
			}
		})
	}
}

func TestCrossPlatformCoverageGraySyncAfterLoginAndLogout(t *testing.T) {
	home, config, root, _ := grayInstallFixture(t)
	base := filepath.Join(home, ".agents", "skills")
	makeGrayInstallTarget(t, base)
	target, ok := skillstate.ObserveMultiTarget(base, base, multiSharedSkill)
	if !ok {
		t.Fatal("base target not installed")
	}
	if err := skillstate.Write(home, skillstate.State{MultiTargets: []skillstate.MultiTarget{target}}); err != nil {
		t.Fatal(err)
	}
	root.PersistentFlags().String("format", "json", "")
	authRoot := &cobra.Command{Use: "auth"}
	authRoot.AddCommand(newAuthLoginCommand(nil), newAuthLogoutCommand())
	root.AddCommand(authRoot)
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&out)
	root.SetArgs([]string{"auth", "login", "--device", "--no-browser", "--format", "json"})
	testseam.Swap(t, &authDeviceLogin, func(_ *auth.DeviceFlowProvider, _ context.Context) (*auth.TokenData, error) {
		cache := grayInstallLogin(t, config, "primary")
		writeTestGraySnapshot(t, cache, cli.GrayGrants{Products: []string{"trial"}}, time.Now().Add(time.Minute))
		return auth.LoadTokenDataForProfile(config, "")
	})
	if err := corecmd.ExecuteForTest(root); err != nil {
		t.Fatal(err, out.String())
	}
	checkInstalledTrial(t, base, true)
	testseam.Swap(t, &authRevokeTokenForData, func(context.Context, *auth.TokenData) error { return nil })
	sawRemoved := false
	remove := authDeleteAllTokenData
	testseam.Swap(t, &authDeleteAllTokenData, func(config string) error {
		checkInstalledTrial(t, base, false)
		sawRemoved = true
		return remove(config)
	})
	root.SetArgs([]string{"auth", "logout"})
	if err := corecmd.ExecuteForTest(root); err != nil || !sawRemoved {
		t.Fatal("logout did not retire the Skill before clearing auth", err)
	}
}

func TestCrossPlatformCoverageCachedGrayCommandsDispatch(t *testing.T) {
	t.Setenv("DWS_ALLOW_HTTP_ENDPOINTS", "1")
	t.Setenv("DWS_TRUSTED_DOMAINS", "127.0.0.1")
	for _, tc := range []struct {
		name             string
		expired, granted bool
	}{
		{name: "cold allowed", granted: true},
		{name: "expired allowed", expired: true, granted: true},
		{name: "expired denied", expired: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const product = "fixture-gray"
			calls := make(chan string, 4)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls <- r.Header.Get("x-user-access-token")
				products := []string{}
				if tc.granted {
					products = []string{product}
				}
				_ = json.NewEncoder(w).Encode(cli.GrayGrants{Products: products, Commands: []string{}, TTL: 60})
			}))
			t.Cleanup(server.Close)
			t.Cleanup(auth.PushMCPBaseURLOverride(server.URL))
			_, cache := grayTestProfile(t)
			t.Cleanup(CloseFileLogger)
			if tc.expired {
				writeTestGraySnapshot(t, cache, cli.GrayGrants{Products: []string{product}}, time.Now().Add(-time.Second))
			}
			args := []string{"fixture-gray-alias"}
			ctx := context.WithValue(context.Background(), grayProcessArgsKey{}, args)
			ran := false
			root := newRootWithGrayAccess(ctx, pipeline.NewEngine(), false, false, false, newGrayAccess, func(root *cobra.Command) {
				root.AddCommand(&cobra.Command{Use: product, Aliases: args,
					Annotations: map[string]string{cli.GrayProduct: product, cli.GrayCachedProduct: product},
					Run:         func(*cobra.Command, []string) { ran = true }})
			})
			found, _, err := root.Find(args)
			if err != nil || found.Name() != product || len(calls) != 0 || !describeGrayRoot(root).cachedProducts {
				t.Fatalf("unexpected registration or early discovery: %v, %v, calls=%d", found, err, len(calls))
			}
			root.SetArgs(args)
			err = root.Execute()
			if ran != tc.granted || (err == nil) != tc.granted {
				t.Fatalf("dispatch result %v, ran=%v, want allowed=%v", err, ran, tc.granted)
			}
			if len(calls) != 1 || <-calls != "test-gray-token" {
				t.Fatal("dispatch did not refresh exactly once with the current identity")
			}
		})
	}
}

func TestCrossPlatformCoverageCachedGrayCommandsRefreshWithoutSkills(t *testing.T) {
	home, config, root, ordinary := grayInstallFixture(t)
	cache := grayInstallLogin(t, config, "primary")
	trial, _, err := root.Find([]string{"trial"})
	if err != nil {
		t.Fatal(err)
	}
	trial.Annotations[cli.GrayCachedProduct] = "trial"
	rootGrayDeclarations.Store(root, describeGrayRoot(root))
	root.RemoveCommand(trial)
	legacy := filepath.Join(cache, "discovery.json")
	if err := os.MkdirAll(cache, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(legacy, []byte(`{"Expires":"2099-01-01T00:00:00Z","Grants":{"grayProducts":["trial"]}}`), 0600); err != nil {
		t.Fatal(err)
	}
	if _, ok := readGrayCache(cache); ok {
		t.Fatal("display-only preview snapshot authorized execution")
	}
	requests := 0
	access := func(_ *cobra.Command, mode cli.GrayMode) (cli.GrayGrants, error) {
		if mode != cli.GrayDiscover {
			t.Fatal(mode)
		}
		requests++
		grant := cli.GrayGrants{Products: []string{"trial"}}
		writeTestGraySnapshot(t, cache, grant, time.Now().Add(time.Minute))
		return grant, nil
	}
	syncBusinessGraySkills(ordinary, &GlobalFlags{}, access)
	syncBusinessGraySkills(ordinary, &GlobalFlags{}, access)
	if g, ok := readGrayCache(cache); requests != 1 || !ok || len(g.Products) != 1 {
		t.Fatalf("ordinary refresh without Skills = %v, fresh=%v, requests=%d", g, ok, requests)
	}
	if _, err := os.Stat(filepath.Join(home, ".agents", "skills")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("ordinary command made a Skill installation without a target", err)
	}
}

func TestCrossPlatformCoverageGrayCatalogMatchesDeclarations(t *testing.T) {
	root := &cobra.Command{Use: "dws"}
	product := &cobra.Command{Use: "calendar", Annotations: map[string]string{cli.GrayProduct: "calendar"}}
	group := &cobra.Command{Use: "events"}
	leaf := &cobra.Command{Use: "list", Annotations: map[string]string{cli.GrayCommand: "calendar.events.list"}}
	group.AddCommand(leaf)
	product.AddCommand(group)
	root.AddCommand(product, &cobra.Command{Use: "contact"})
	testseam.Swap(t, &graySkillCatalog, []graySkill{
		{Product: "missing", Name: "missing"},
		{Product: "contact", Name: "unmarked"},
		{Product: "calendar", Command: "calendar.events.other", Name: "stale"},
		{Product: "calendar", Name: "product"},
		{Command: "calendar.events.list", Name: "command"},
	})
	if selected := activeGraySkills(root); len(selected) != 2 || selected[0].Name != "product" || selected[1].Product != "calendar" {
		t.Fatalf("inactive or mis-scoped templates: %+v", selected)
	}
	failsIfCalled := func(*cobra.Command, cli.GrayMode) (cli.GrayGrants, error) {
		t.Fatal("controlled command refreshed discovery")
		return cli.GrayGrants{}, nil
	}
	syncBusinessGraySkills(leaf, &GlobalFlags{}, failsIfCalled)

	dir := t.TempDir()
	testseam.Swap(t, &skillSetupReadlink, func(string) (string, error) { return "view-previous", nil })
	if !hasGraySkillView(filepath.Join(dir, "active")) {
		t.Fatal("legacy relative link not recognized")
	}
	trailingTarget := filepath.Join(dir, "view-previous") + string(filepath.Separator)
	testseam.Swap(t, &skillSetupReadlink, func(string) (string, error) { return trailingTarget, nil })
	if !hasGraySkillView(filepath.Join(dir, "active")) {
		t.Fatal("junction target with trailing separator not recognized")
	}
}

func TestCrossPlatformCoverageGrayCachedInvocationOverrides(t *testing.T) {
	profile, cache := grayTestProfile(t)
	writeTestGraySnapshot(t, cache, cli.GrayGrants{Products: []string{"trial"}}, time.Now().Add(time.Minute))
	for _, tc := range []struct {
		name    string
		args    []string
		token   string
		parsed  bool
		allowed bool
	}{
		{name: "direct token", token: "override"},
		{name: "blank direct token", token: " "},
		{name: "parsed empty token", args: []string{"--token="}, parsed: true},
		{name: "token argument", args: []string{"--token=override"}},
		{name: "argument separator", args: []string{"--profile=" + profile, "--", "--token=argument"}, allowed: true},
		{name: "invalid profile", args: []string{"--profile="}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := &cobra.Command{Use: "dws"}
			root.SetContext(context.WithValue(context.Background(), grayProcessArgsKey{}, tc.args))
			access := newGrayAccess(&GlobalFlags{Profile: profile, Token: tc.token})
			root.Flags().String("token", "", "")
			if tc.parsed {
				if err := root.ParseFlags(tc.args); err != nil {
					t.Fatal(err)
				}
			}
			grants, err := access(root, cli.GrayCached)
			if err != nil || (len(grants.Products) != 0) != tc.allowed {
				t.Fatalf("unexpected grants: %+v, %v", grants, err)
			}
		})
	}
}
