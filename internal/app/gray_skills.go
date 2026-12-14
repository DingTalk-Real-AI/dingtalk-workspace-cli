package app

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/cli"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd/commandstore"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd/contract"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/upgrade"
	bundled "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/skills"
	"github.com/spf13/cobra"
	"gopkg.in/yaml.v3"
)

// The owning edition embeds resources outside the public installer trees.
// For a product, Files is the entire Skill package and Name is its directory.
// For a command, Description and Files extend the product's multi Skill.
type graySkill struct {
	Product, Command  string
	Name, Description string
	Files             fs.FS
}

var graySkillCatalog []graySkill

var graySkillAbs = filepath.Abs

// Save lightweight declarations before the process tree is filtered by the
// current account. First-time gray synchronization still needs these entries.
type grayDeclarations struct {
	skills         []graySkill
	cachedProducts bool
}

var rootGrayDeclarations commandstore.Map

func describeGrayRoot(root *cobra.Command) grayDeclarations {
	if stored, ok := rootGrayDeclarations.Load(root); ok {
		return stored.(grayDeclarations)
	}
	d := grayDeclarations{skills: activeGraySkills(root)}
	for _, product := range root.Commands() {
		if product.Annotations[cli.GrayCachedProduct] != "" {
			d.cachedProducts = true
			break
		}
	}
	return d
}

// A template participates only while the binary actually declares its gray
// rule. Removing a mark at graduation also removes its discovery request.
func activeGraySkills(root *cobra.Command) []graySkill {
	var active []graySkill
	for _, skill := range graySkillCatalog {
		product := skill.Product
		if product == "" {
			product, _, _ = strings.Cut(skill.Command, ".")
		}
		owner, rest, err := root.Find([]string{product})
		if err != nil || len(rest) != 0 || owner == root {
			continue
		}
		if skill.Product != "" && owner.Annotations[cli.GrayProduct] != skill.Product {
			continue
		}
		if skill.Command != "" && !hasGrayCommand(owner, skill.Command) {
			continue
		}
		// A command-only template on a controlled product inherits the root rule.
		if skill.Product == "" {
			skill.Product = owner.Annotations[cli.GrayProduct]
		}
		active = append(active, skill)
	}
	return active
}

func hasGrayCommand(cmd *cobra.Command, id string) bool {
	if cmd.Annotations[cli.GrayCommand] == id {
		return true
	}
	for _, c := range cmd.Commands() {
		if hasGrayCommand(c, id) {
			return true
		}
	}
	return false
}

func syncBusinessGraySkills(cmd *cobra.Command, flags *GlobalFlags, access cli.GrayAccess) {
	if flags.DryRun || cmd.Parent() == nil || cmd.HasAvailableSubCommands() {
		return
	}
	group := cmd
	for group.Parent() != cmd.Root() {
		group = group.Parent()
	}
	if _, ok := contract.LookupProductDecl(group.Name()); !ok {
		return
	}
	// Gray executions do not trigger discovery or change installed Skills.
	for c := cmd; c != nil; c = c.Parent() {
		if c.Annotations[cli.GrayProduct] != "" || c.Annotations[cli.GrayCommand] != "" {
			return
		}
	}
	if flags.Token != "" {
		// Explicit credentials may warm only their own command-discovery
		// cache. The standalone install target belongs to the default profile.
		if !flags.Mock && describeGrayRoot(cmd.Root()).cachedProducts {
			refreshExplicitGray(cmd, access)
		}
		return
	}
	if flags.Profile != "" {
		current := localGrayCache(defaultConfigDir(), "", "")
		if current == "" || localGrayCache(defaultConfigDir(), flags.Profile, "") != current {
			return
		}
	}
	logGraySkillSync(syncInstalledGraySkills(cmd, access))
}

func publishGraySkillView(dir string, g cli.GrayGrants, catalog []graySkill) (string, error) {
	selected := []graySkill{}
	hash := sha256.New()
	fmt.Fprintln(hash, "multi-skill-packages", RawVersion())
	// Development binaries may have identical version strings across rebuilds.
	if exe, err := os.Executable(); err == nil {
		if s, err := os.Stat(exe); err == nil {
			fmt.Fprintln(hash, s.Size(), s.ModTime().UnixNano())
		}
	}
	for _, s := range catalog {
		if (s.Product == "" || slices.Contains(g.Products, s.Product)) && (s.Command == "" || slices.Contains(g.Commands, s.Command)) {
			selected = append(selected, s)
			fmt.Fprintln(hash, s.Name, s.Product, s.Command, s.Description)
		}
	}
	revision := fmt.Sprintf("view-%x", hash.Sum(nil))
	active := filepath.Join(dir, "active")
	dest, err := graySkillAbs(filepath.Join(dir, revision))
	if err != nil {
		return "", err
	}
	if old, err := skillSetupReadlink(active); err == nil && sameSkillSetupPath(old, dest) {
		if _, err := os.Stat(filepath.Join(active, "multi")); err == nil {
			return active, nil
		}
	}
	if _, err := skillSetupStat(dest); errors.Is(err, os.ErrNotExist) {
		stage, err := skillSetupPublishTemp(dir, ".stage-")
		if err != nil {
			return "", err
		}
		defer os.RemoveAll(stage)
		if err := renderGraySkillView(stage, selected); err != nil {
			return "", err
		}
		publication, err := skillSetupPublishPath(stage, dest)
		if err != nil {
			return "", err
		}
		_ = upgrade.ReleaseSkillPathPublications([]upgrade.SkillPathPublication{publication})
	} else if err != nil {
		return "", err
	}
	// Publish only after the complete tree, including its references, is ready.
	temp, err := skillSetupPublishTemp(dir, ".switch-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(temp)
	link := filepath.Join(temp, "next")
	if err := skillSetupSymlink(dest, link); err != nil {
		return "", err
	}
	old, readErr := skillSetupReadlink(active)
	if readErr != nil && !errors.Is(readErr, os.ErrNotExist) {
		return "", fmt.Errorf("Skill 入口已被其他文件占用: %w", readErr)
	}
	if readErr == nil {
		if !filepath.IsAbs(old) {
			old = filepath.Join(dir, old)
		}
		// Windows junctions store a trailing separator in the target path.
		old = filepath.Clean(old)
		if !samePhysicalSkillSetupPath(filepath.Dir(old), filepath.Dir(dest)) || !strings.HasPrefix(filepath.Base(old), "view-") {
			return "", errors.New("拒绝覆盖非 DWS 管理的 Skill 链接")
		}
	}
	if err := switchGraySkillLink(link, active, old, runtime.GOOS == "windows"); err != nil {
		return "", err
	}
	return active, nil
}

func switchGraySkillLink(link, active, previous string, windows bool) error {
	if err := skillSetupPublishRename(link, active); err != nil {
		// Windows cannot replace an existing directory junction. Both target
		// trees are complete. Restore the old junction if activation fails.
		if !windows || previous == "" {
			return err
		}
		if err := skillSetupRemove(active); err != nil {
			return err
		}
		if err := skillSetupPublishRename(link, active); err != nil {
			if restoreErr := skillSetupSymlink(previous, active); restoreErr != nil {
				return errors.Join(err, fmt.Errorf("恢复旧灰度 Skill 入口 %s 失败: %w", active, restoreErr))
			}
			return err
		}
	}
	return nil
}

func hasGraySkillView(active string) bool {
	return graySkillViewRevision(active) != ""
}

func graySkillViewRevision(active string) string {
	target, err := skillSetupReadlink(active)
	if err != nil {
		return ""
	}
	dir := filepath.Dir(active)
	if !filepath.IsAbs(target) {
		target = filepath.Join(dir, target)
	}
	target = filepath.Clean(target)
	name := filepath.Base(target)
	if !samePhysicalSkillSetupPath(filepath.Dir(target), dir) || !strings.HasPrefix(name, "view-") {
		return ""
	}
	return filepath.Join(dir, name)
}

func renderGraySkillView(stage string, selected []graySkill) error {
	multi := filepath.Join(stage, "multi")
	multiSource, _ := fs.Sub(bundled.FS, "multi")
	if err := os.CopyFS(multi, multiSource); err != nil {
		return err
	}
	// Install the product first so a separately gated command can extend it.
	for _, s := range selected {
		if s.Command != "" {
			continue
		}
		if !filepath.IsLocal(s.Name) || filepath.Base(s.Name) != s.Name {
			return fmt.Errorf("无效的灰度 Skill 目录名 %q", s.Name)
		}
		dest := filepath.Join(multi, s.Name)
		if err := os.CopyFS(dest, s.Files); err != nil {
			return err
		}
		if err := validateMigrationSkillRoot(dest, s.Name, nil); err != nil {
			return err
		}
	}
	for _, s := range selected {
		if s.Command == "" {
			continue
		}
		if err := installGrayCommandSkill(filepath.Join(multi, s.Name), s); err != nil {
			return err
		}
	}
	return nil
}

func installGrayCommandSkill(dest string, s graySkill) error {
	relative := "references/gray/" + s.Command
	docs := filepath.Join(dest, filepath.FromSlash(relative))
	if err := os.CopyFS(docs, s.Files); err != nil {
		return err
	}
	if _, err := fs.Stat(s.Files, "SKILL.md"); err == nil {
		// Keep a command's relative resources out of the candidate list.
		if _, err := fs.Stat(s.Files, "guide.md"); !errors.Is(err, fs.ErrNotExist) {
			return errors.New("Skill 包内 guide.md 已存在")
		}
		if err := skillSetupRename(filepath.Join(docs, "SKILL.md"), filepath.Join(docs, "guide.md")); err != nil {
			return err
		}
	}
	if _, err := os.Stat(filepath.Join(docs, "guide.md")); err != nil {
		return err
	}
	return addGraySkillRoute(filepath.Join(dest, "SKILL.md"), s, relative+"/guide.md")
}

func addGraySkillRoute(path string, s graySkill, guide string) error {
	data, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	meta := map[string]any{"name": s.Name, "description": ""}
	body := ""
	if err == nil {
		normalized := strings.ReplaceAll(string(data), "\r\n", "\n")
		rest, ok := strings.CutPrefix(normalized, "---\n")
		header, content, end := strings.Cut(rest, "\n---\n")
		if !ok || !end {
			return fmt.Errorf("无效 Skill 描述: %s", path)
		}
		if err := yaml.Unmarshal([]byte(header), &meta); err != nil {
			return err
		}
		body = content
	}
	description, _ := meta["description"].(string)
	meta["description"] = strings.TrimSpace(s.Description + " " + description)
	f, err := skillSetupOpenFile(path, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	return errors.Join(writeGraySkillRoute(f, meta, body, s.Description, guide), f.Close())
}

func writeGraySkillRoute(w io.Writer, meta map[string]any, body, description, guide string) error {
	if _, err := fmt.Fprintln(w, "---"); err != nil {
		return err
	}
	if err := yaml.NewEncoder(w).Encode(meta); err != nil {
		return err
	}
	_, err := fmt.Fprintf(w, "---\n%s\n\n%s [使用说明](%s)\n", body, description, guide)
	return err
}
