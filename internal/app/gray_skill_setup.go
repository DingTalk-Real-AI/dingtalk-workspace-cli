package app

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/auth"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/cli"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/helpers"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/skillprovenance"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/skillstate"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/upgrade"
	bundled "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/skills"
	"github.com/spf13/cobra"
)

type installedGraySkill struct {
	Path       string                   `json:"path"`
	Generation string                   `json:"generation"`
	Receipt    upgrade.SkillPathReceipt `json:"receipt"`
	Pending    bool                     `json:"pending,omitempty"`
}

type installedGraySkills struct {
	Owner           string               `json:"owner,omitempty"`
	Skills          []installedGraySkill `json:"skills,omitempty"`
	LegacyMigrated  bool                 `json:"legacy_migrated,omitempty"`
	RefreshFailedAt int64                `json:"refresh_failed_at,omitempty"`
}

var (
	writeGraySkillState  = helpers.AtomicWriteJSON
	readGraySkillReceipt = upgrade.ReadSkillPathReceipt
	retireGraySkillPath  = upgrade.RetireSkillPath
)

func logGraySkillSync(err error) {
	if err != nil {
		slog.Warn("DWS 灰度 Skill 同步失败", "error", err)
	}
}

func refreshInstalledGraySkills(cmd *cobra.Command) {
	logGraySkillSync(syncInstalledGraySkills(cmd, newGrayAccess(&GlobalFlags{})))
}

// The regular installer always writes to a shared OS-user Skill destination.
// Another DWS_CONFIG_DIR on the same HOME cannot claim that destination.
func installedGraySkillScope() (home, scope string, shared bool) {
	home, err := skillSetupUserHomeDir()
	if err != nil || home == "" {
		return "", "", false
	}
	cfg, err := graySkillAbs(defaultConfigDir())
	if err != nil {
		return "", "", false
	}
	home, err = filepath.EvalSymlinks(home)
	if err != nil {
		return "", "", false
	}
	if physical, err := filepath.EvalSymlinks(cfg); err == nil {
		cfg = physical
	}
	return home, filepath.Join(cfg, "gray", "skill-installation"), sameSkillSetupPath(cfg, filepath.Join(home, ".dws"))
}

func readInstalledGraySkills(scope string) (installedGraySkills, error) {
	var state installedGraySkills
	data, err := os.ReadFile(filepath.Join(scope, "state.json"))
	if errors.Is(err, fs.ErrNotExist) {
		return state, nil
	}
	if err != nil {
		return state, err
	}
	err = json.Unmarshal(data, &state)
	return state, err
}

func saveInstalledGraySkills(scope string, state *installedGraySkills) error {
	// The persisted state consists entirely of JSON-native fields.
	data, _ := json.Marshal(state)
	return writeGraySkillState(filepath.Join(scope, "state.json"), data)
}

func lockInstalledGraySkills(ctx context.Context, scope string) (func(), error) {
	if ctx == nil {
		ctx = context.Background()
	}
	ctx, cancel := context.WithTimeout(ctx, 6500*time.Millisecond)
	defer cancel()
	lock, err := auth.AcquireDualLock(ctx, scope)
	if err != nil {
		return nil, err
	}
	return lock.Release, nil
}

func hasInstalledGraySkillWork(home, scope string, mayInstall bool) bool {
	if _, err := os.Stat(filepath.Join(scope, "state.json")); !errors.Is(err, fs.ErrNotExist) {
		return true
	}
	if mayInstall {
		state, ok, _ := skillSetupReadState(home)
		if ok && (len(state.MultiTargets) > 0 || len(state.ManagedSkills) > 0) {
			return true
		}
	}
	entries, _ := os.ReadDir(filepath.Dir(scope))
	for _, entry := range entries {
		if entry.IsDir() && len(entry.Name()) == 64 {
			if active := filepath.Join(filepath.Dir(scope), entry.Name(), "skill-view", "active"); hasGraySkillView(active) {
				return true
			}
		}
	}
	return false
}

func migratePreviewGraySkills(home, scope string, state *installedGraySkills, warnings io.Writer) error {
	if state.LegacyMigrated {
		return nil
	}
	grayRoot := filepath.Dir(scope)
	entries, err := os.ReadDir(grayRoot)
	if err != nil {
		return err
	}
	bases := detectExistingAgentHomes(home)
	productLinks, productViews := legacyGrayProductPreviewLinks(bases, grayRoot)
	// A product link can bypass active and keep an older revision discoverable.
	for _, view := range productViews {
		if err := replaceLegacyGrayPreviewMulti(view); err != nil {
			return fmt.Errorf("撤下旧视图的灰度 Skill 失败 %s: %w", view, err)
		}
	}
	deferred := false
	for _, entry := range entries {
		if !entry.IsDir() || len(entry.Name()) != 64 {
			continue
		}
		dir := filepath.Join(grayRoot, entry.Name(), "skill-view")
		activeView := graySkillViewRevision(filepath.Join(dir, "active"))
		if activeView == "" {
			continue
		}
		links, linkedViews := legacyGrayPreviewLinks(bases, dir)
		missing := slices.IndexFunc(links, func(link skillSetupBackup) bool {
			return !hasGrayPreviewReplacementSkills(filepath.Dir(link.Path), productLinks)
		})
		if missing >= 0 {
			fmt.Fprintf(warnings, "  ⚠️  保留旧灰度 Skill 入口 %s。请运行 dws skill setup 全量安装 multi Skills。\n", links[missing].Path)
			for _, view := range append([]string{activeView}, linkedViews...) {
				if err := replaceLegacyGrayPreviewMulti(view); err != nil {
					return fmt.Errorf("撤下旧视图的灰度 Skill 失败 %s: %w", view, err)
				}
			}
			deferred = true
			continue
		}
		if err := retireLegacyGrayPreviewLinks(home, dir, links); err != nil {
			return err
		}
	}
	if deferred {
		return nil
	}
	state.LegacyMigrated = true
	return saveInstalledGraySkills(scope, state)
}

func legacyGrayPreviewLinks(bases []string, dir string) (links []skillSetupBackup, linkedViews []string) {
	for _, base := range bases {
		link := filepath.Join(base, "dws")
		info, err := skillSetupLstat(link)
		if err != nil || info.Mode()&(os.ModeSymlink|os.ModeIrregular) == 0 {
			continue
		}
		target, err := skillSetupReadlink(link)
		if err != nil {
			continue
		}
		view := legacyGrayPreviewTargetView(base, target, dir)
		if view == "" {
			continue
		}
		links = append(links, skillSetupBackup{Path: link, Reason: skillSetupBackupLegacy})
		if skillSetupPathKey(filepath.Base(view)) != "active" {
			linkedViews = append(linkedViews, view)
		}
	}
	return links, linkedViews
}

func legacyGrayProductPreviewLinks(bases []string, grayRoot string) (links map[string]bool, views map[string]string) {
	links, views = make(map[string]bool), make(map[string]string)
	for _, base := range bases {
		entries, _ := os.ReadDir(base)
		for _, entry := range entries {
			if !entry.IsDir() && entry.Type()&(os.ModeSymlink|os.ModeIrregular) == 0 {
				continue
			}
			path := filepath.Join(base, entry.Name())
			if view := legacyGrayProductPreviewView(path, grayRoot); view != "" {
				links[skillSetupPathKey(path)] = true
				views[skillSetupPathKey(view)] = view
			}
		}
	}
	return links, views
}

func legacyGrayProductPreviewView(skill, grayRoot string) string {
	marker, err := resolveSkillSetupFilePath(filepath.Join(skill, "SKILL.md"))
	if err != nil {
		return ""
	}
	multi := filepath.Dir(filepath.Dir(marker))
	view := filepath.Dir(multi)
	viewRoot := filepath.Dir(view)
	account := filepath.Dir(viewRoot)
	if skillSetupPathKey(filepath.Base(multi)) == "multi" &&
		strings.HasPrefix(skillSetupPathKey(filepath.Base(view)), "view-") &&
		skillSetupPathKey(filepath.Base(viewRoot)) == "skill-view" &&
		len(filepath.Base(account)) == 64 &&
		samePhysicalSkillSetupPath(filepath.Dir(account), grayRoot) {
		return filepath.Join(grayRoot, filepath.Base(account), "skill-view", filepath.Base(view))
	}
	return ""
}

const publicLegacyGrayPreviewMarker = ".dws-public-only"

// Direct revision links and links via active share the same on-disk layout.
// Replace its multi subtree so the old dws entry stays readable throughout.
func replaceLegacyGrayPreviewMulti(view string) (err error) {
	info, err := skillSetupLstat(view)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if info.Mode().Type() != os.ModeDir {
		return fmt.Errorf("旧灰度 Skill 视图不是实际目录 %s", view)
	}
	multi := filepath.Join(view, "multi")
	if _, err := os.Lstat(filepath.Join(multi, publicLegacyGrayPreviewMarker)); err == nil {
		return nil
	}
	stage, err := skillSetupPublishTemp(filepath.Dir(view), ".public-")
	if err != nil {
		return err
	}
	cleanup := true
	defer func() {
		if cleanup {
			err = errors.Join(err, os.RemoveAll(stage))
		}
	}()
	if err := renderGraySkillView(stage, nil); err != nil {
		return err
	}
	next := filepath.Join(stage, "multi")
	if err := os.WriteFile(filepath.Join(next, publicLegacyGrayPreviewMarker), nil, 0600); err != nil {
		return err
	}
	previous := filepath.Join(stage, "previous")
	moveErr := skillSetupPublishRename(multi, previous)
	if moveErr != nil && !errors.Is(moveErr, fs.ErrNotExist) {
		return moveErr
	}
	publication, err := skillSetupPublishPath(next, multi)
	if err != nil {
		if moveErr == nil {
			if restoreErr := upgrade.RestoreSkillPath(previous, multi); restoreErr != nil {
				cleanup = false
				return errors.Join(err, fmt.Errorf("原视图内容保留于 %s，恢复失败: %w", previous, restoreErr))
			}
		}
		return err
	}
	return upgrade.ReleaseSkillPathPublications([]upgrade.SkillPathPublication{publication})
}

// A partial install or a full install in another root leaves products that
// this Agent can still discover only through its old dws entry.
func hasGrayPreviewReplacementSkills(base string, previewProducts map[string]bool) bool {
	entries, _ := fs.ReadDir(bundled.FS, "multi")
	replacements := 0
	for _, entry := range entries {
		if entry.IsDir() {
			path := filepath.Join(base, entry.Name())
			if previewProducts[skillSetupPathKey(path)] || validateSkillSetupLink(path) != nil {
				return false
			}
			replacements++
		}
	}
	return replacements > 0
}

// Keep the old view active on backup failure and restore the Agent links if
// the view cannot be published.
func retireLegacyGrayPreviewLinks(home, dir string, links []skillSetupBackup) error {
	backups, err := backupSkillSetupTarget(home, links, io.Discard)
	if err != nil {
		return fmt.Errorf("备份旧灰度 Skill 链接失败: %w", err)
	}
	if _, err := publishGraySkillView(dir, cli.GrayGrants{}, nil); err != nil {
		return errors.Join(err, restoreSkillSetupTarget(nil, backups))
	}
	return nil
}

func legacyGrayPreviewTargetView(base, target, dir string) string {
	if !filepath.IsAbs(target) {
		physicalBase, err := skillSetupEvalSymlinks(base)
		if err != nil {
			return ""
		}
		target = filepath.Join(physicalBase, target)
	}
	view := filepath.Dir(filepath.Dir(filepath.Clean(target)))
	name := skillSetupPathKey(filepath.Base(view))
	if (name == "active" || strings.HasPrefix(name, "view-")) &&
		sameSkillSetupPath(target, filepath.Join(view, "mono", "dws")) &&
		samePhysicalSkillSetupPath(filepath.Dir(view), dir) {
		return filepath.Join(dir, filepath.Base(view))
	}
	return ""
}

func retireInstalledGraySkills(scope string, state *installedGraySkills, keep map[string]string) error {
	// Retire adapters before their canonical source. An alias that survives a
	// failure must never pick up a new account's copy.
	for i := len(state.Skills) - 1; i >= 0; i-- {
		entry := state.Skills[i]
		if entry.Pending {
			receipt, ok := upgrade.ReconcileSkillPathReceipt(entry.Path, entry.Receipt)
			if ok {
				entry.Pending, entry.Receipt = false, receipt
				state.Skills[i] = entry
				if err := saveInstalledGraySkills(scope, state); err != nil {
					return err
				}
			}
		}
		if generation, wanted := keep[entry.Path]; !entry.Pending && wanted && generation == entry.Generation && entry.Receipt.MatchesPath(entry.Path) {
			continue
		}
		if !entry.Pending {
			if err := retireGraySkillPath(entry.Path, entry.Receipt); err != nil {
				return err
			}
		}
		state.Skills = slices.Delete(state.Skills, i, i+1)
		if err := saveInstalledGraySkills(scope, state); err != nil {
			return err
		}
	}
	return nil
}

// Hold the publication lock until a persistent account switch or logout has
// committed so in-flight business commands cannot republish the old view.
func beginInstalledGraySkillIdentityChange(ctx context.Context) (func(), error) {
	home, scope, _ := installedGraySkillScope()
	if scope == "" || !hasInstalledGraySkillWork(home, scope, false) {
		return func() {}, nil
	}
	unlock, err := lockInstalledGraySkills(ctx, scope)
	if err != nil {
		return nil, err
	}
	state, err := readInstalledGraySkills(scope)
	if err == nil {
		err = migratePreviewGraySkills(home, scope, &state, os.Stderr)
	}
	if err == nil {
		err = retireInstalledGraySkills(scope, &state, nil)
	}
	if err != nil {
		unlock()
		return nil, err
	}
	return unlock, nil
}

func syncInstalledGraySkills(cmd *cobra.Command, access cli.GrayAccess) error {
	startedAt := time.Now().UnixNano()
	home, scope, shared := installedGraySkillScope()
	declarations := describeGrayRoot(cmd.Root())
	if scope == "" {
		return nil
	}
	configDir := defaultConfigDir()
	if !hasInstalledGraySkillWork(home, scope, shared && len(declarations.skills) > 0) &&
		(!declarations.cachedProducts || localGrayCache(configDir, "", "") == "") {
		return nil
	}
	unlock, err := lockInstalledGraySkills(cmd.Context(), scope)
	if err != nil {
		return err
	}
	defer unlock()
	state, err := readInstalledGraySkills(scope)
	if err != nil {
		return err
	}
	if err := migratePreviewGraySkills(home, scope, &state, cmd.ErrOrStderr()); err != nil {
		return err
	}
	var targets []skillstate.MultiTarget
	var targetsErr error
	if shared && len(declarations.skills) > 0 {
		targets, targetsErr = loadGraySkillTargets(home)
	}
	if !declarations.cachedProducts && len(targets) == 0 {
		return errors.Join(targetsErr, retireInstalledGraySkills(scope, &state, nil))
	}
	cache := localGrayCache(configDir, "", "")
	owner := filepath.Base(cache)
	if cache == "" {
		return errors.Join(targetsErr, retireInstalledGraySkills(scope, &state, nil))
	}
	if state.Owner != owner {
		if err := retireInstalledGraySkills(scope, &state, nil); err != nil {
			return err
		}
		state.Owner = owner
		state.RefreshFailedAt = 0
		if err := saveInstalledGraySkills(scope, &state); err != nil {
			return err
		}
	}
	grants, fresh := readGrayCache(cache)
	var refreshReceiptErr error
	// Commands already waiting during a failed refresh use the base Skills.
	// A later command can retry immediately because no grants were cached.
	if !fresh && startedAt > state.RefreshFailedAt {
		_, _ = access(cmd, cli.GrayDiscover)
		grants, fresh = readGrayCache(cache)
		if !fresh {
			state.RefreshFailedAt = time.Now().UnixNano()
			refreshReceiptErr = saveInstalledGraySkills(scope, &state)
		}
	}
	if len(targets) == 0 || localGrayCache(configDir, "", "") != cache {
		return errors.Join(targetsErr, refreshReceiptErr, retireInstalledGraySkills(scope, &state, nil))
	}
	return errors.Join(refreshReceiptErr, publishInstalledGraySkills(scope, &state, targets, declarations.skills, grants))
}

func loadGraySkillTargets(home string) ([]skillstate.MultiTarget, error) {
	installed, ok, err := skillSetupReadState(home)
	if err != nil || !ok {
		return nil, err
	}
	if len(installed.MultiTargets) == 0 {
		installed.MultiTargets = recoverMultiTargets(home, installed)
		if len(installed.MultiTargets) > 0 {
			if err := skillSetupWriteState(home, *installed); err != nil {
				return nil, err
			}
		}
	}
	return verifiedGraySkillTargets(home, installed.MultiTargets), nil
}

// An older binary can finish upgrading before it knows about target receipts.
// Recover only full official installs whose shared Skill matches their receipt.
func recoverMultiTargets(home string, installed *skillstate.State) []skillstate.MultiTarget {
	if len(installed.OfficialSkills) == 0 || len(installed.OfficialSkills) != len(installed.UpdatedSkills) ||
		!slices.Equal(installed.OfficialSkills, installed.UpdatedSkills) {
		return nil
	}
	anchor := slices.IndexFunc(installed.ManagedSkills, func(r skillprovenance.Record) bool { return r.Name == multiSharedSkill })
	if anchor < 0 {
		return nil
	}
	expected := installed.ManagedSkills[anchor]
	canonical := filepath.Join(home, ".agents", "skills")
	var targets []skillstate.MultiTarget
	for _, path := range detectExistingAgentHomes(home) {
		target, ok := skillstate.ObserveMultiTarget(path, canonical, multiSharedSkill)
		if !ok {
			continue
		}
		probe := target.Path
		if target.Method == skillstate.SkillLink {
			probe = target.Canonical
		}
		actual, err := skillprovenance.Build(multiSharedSkill, filepath.Join(probe, multiSharedSkill), expected.Version, expected.Source)
		if err == nil && actual.Digest == expected.Digest && actual.DigestScope == expected.DigestScope {
			targets = skillstate.MergeMultiTargets(targets, []skillstate.MultiTarget{target})
		}
	}
	return targets
}

func verifiedGraySkillTargets(home string, installed []skillstate.MultiTarget) []skillstate.MultiTarget {
	canonical := filepath.Join(home, ".agents", "skills")
	physical, err := filepath.EvalSymlinks(canonical)
	if err != nil {
		return nil
	}
	var targets []skillstate.MultiTarget
	for _, target := range installed {
		if !filepath.IsAbs(target.Path) || !filepath.IsAbs(target.Canonical) ||
			!sameSkillSetupPath(physical, target.Canonical) && !samePhysicalSkillSetupPath(physical, target.Canonical) {
			continue
		}
		observed, ok := skillstate.ObserveMultiTarget(target.Path, canonical, multiSharedSkill)
		if !ok || !skillstate.SameMultiTargetPath(observed.Path, target.Path) && !samePhysicalSkillSetupPath(observed.Path, target.Path) ||
			observed.Method != target.Method {
			continue
		}
		targets = skillstate.MergeMultiTargets(targets, []skillstate.MultiTarget{observed})
	}
	// Install every real copy before tying aliases to its complete package.
	slices.SortStableFunc(targets, func(a, b skillstate.MultiTarget) int { return strings.Compare(a.Method, b.Method) })
	return targets
}

type graySkillInstall struct {
	target skillstate.MultiTarget
	skill  graySkill
	digest string
}

func publishInstalledGraySkills(scope string, state *installedGraySkills, targets []skillstate.MultiTarget, catalog []graySkill, grants cli.GrayGrants) error {
	var pending []graySkillInstall
	desired := map[string]string{}
	exe, _ := os.Executable()
	info, _ := os.Stat(exe)
	for _, s := range catalog {
		if s.Command != "" || !slices.Contains(grants.Products, s.Product) || !filepath.IsLocal(s.Name) || filepath.Base(s.Name) != s.Name {
			continue
		}
		h := sha256.New()
		fmt.Fprintln(h, RawVersion(), s.Product, s.Name)
		if info != nil {
			fmt.Fprintln(h, info.Size(), info.ModTime().UnixNano())
		}
		bundle := fmt.Sprintf("%x", h.Sum(nil))
		for _, target := range targets {
			path := filepath.Join(target.Path, s.Name)
			digest := bundle + ":" + target.Method + ":" + target.Canonical
			desired[path] = digest
			pending = append(pending, graySkillInstall{target, s, digest})
		}
	}
	if err := retireInstalledGraySkills(scope, state, desired); err != nil {
		return err
	}
	var result error
	for _, item := range pending {
		path := filepath.Join(item.target.Path, item.skill.Name)
		if _, published := findInstalledGraySkill(state, path); published {
			continue
		}
		if item.target.Method == skillstate.SkillLink {
			if _, published := findInstalledGraySkill(state, filepath.Join(item.target.Canonical, item.skill.Name)); !published {
				continue
			}
		}
		result = errors.Join(result, publishInstalledGraySkill(scope, state, item, path))
	}
	return result
}

func findInstalledGraySkill(state *installedGraySkills, path string) (int, bool) {
	for i, entry := range state.Skills {
		if sameSkillSetupPath(entry.Path, path) {
			return i, true
		}
	}
	return 0, false
}

func publishInstalledGraySkill(scope string, state *installedGraySkills, item graySkillInstall, dest string) error {
	if _, err := os.Lstat(dest); !errors.Is(err, fs.ErrNotExist) {
		return err // A same-name Skill outside our receipt belongs to its owner.
	}
	stage, err := skillSetupPublishTemp(filepath.Dir(item.target.Path), ".dws-gray-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	payload := filepath.Join(stage, item.skill.Name)
	if item.target.Method == skillstate.SkillLink {
		absolute := filepath.Join(item.target.Canonical, item.skill.Name)
		relative, err := filepath.Rel(item.target.Path, absolute)
		if err != nil {
			return err
		}
		if err := skillSetupSymlink(skillSetupLinkTarget(absolute, relative), payload); err != nil {
			return err
		}
	} else {
		if err := os.CopyFS(payload, item.skill.Files); err != nil {
			return err
		}
		if err := validateMigrationSkillRoot(payload, item.skill.Name, nil); err != nil {
			return err
		}
	}
	// Persist the staged object's identity before the rename. An interrupted
	// sync can then recover an already published package without adopting a
	// foreign same-name entry.
	receipt, err := readGraySkillReceipt(payload)
	if err != nil {
		return err
	}
	entry := installedGraySkill{Path: dest, Generation: item.digest, Receipt: receipt, Pending: true}
	state.Skills = append(state.Skills, entry)
	if err := saveInstalledGraySkills(scope, state); err != nil {
		state.Skills = state.Skills[:len(state.Skills)-1]
		return err
	}
	publication, err := skillSetupPublishPath(payload, dest)
	if err != nil {
		state.Skills = state.Skills[:len(state.Skills)-1]
		return errors.Join(err, saveInstalledGraySkills(scope, state))
	}
	defer upgrade.ReleaseSkillPathPublications([]upgrade.SkillPathPublication{publication})
	state.Skills[len(state.Skills)-1].Receipt = publication.Receipt()
	state.Skills[len(state.Skills)-1].Pending = false
	if err := saveInstalledGraySkills(scope, state); err != nil {
		return errors.Join(err, upgrade.RollbackSkillPathPublications([]upgrade.SkillPathPublication{publication}))
	}
	return nil
}

func newSkillSyncInstalledCommand() *cobra.Command {
	return &cobra.Command{
		Use: "sync-installed", Hidden: true, Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if cmd.Flags().Changed("profile") || cmd.Flags().Changed("token") || cmd.Flags().Changed("dry-run") {
				return errors.New("Skill 同步使用当前安装的默认账号")
			}
			return syncInstalledGraySkills(cmd, newGrayAccess(&GlobalFlags{}))
		},
	}
}
