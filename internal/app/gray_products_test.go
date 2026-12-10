package app

import (
	"context"
	"errors"
	"io/fs"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/cli"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/testseam"
	"github.com/spf13/cobra"
)

func TestCrossPlatformCoverageGrayProductsConfig(t *testing.T) {
	const bundle = "context_skill/dingtalk-meeting"
	public := fstest.MapFS{"multi/dingtalk-formal/SKILL.md": {Data: []byte("formal skill")}}
	const skill = "---\nname: dingtalk-meeting\ndescription: Meeting guidance\n---\n[Guide](references/guide.md)"
	for _, tt := range []struct {
		name, config, want string
	}{
		{"empty", `{"products":{}}`, ""},
		{"malformed", `{"products":`, "JSON"},
		{"no object", ``, "JSON"},
		{"invalid key", `{1:{}}`, "JSON"},
		{"unclosed object", `{"products":{}`, "JSON"},
		{"trailing value", `{"products":{}} {}`, "JSON"},
		{"missing products", `{}`, "products"},
		{"null products", `{"products":null}`, "对象"},
		{"duplicate product", `{"products":{"meeting":{},"meeting":{}}}`, "重复键"},
		{"invalid product ID", `{"products":{" ": {}}}`, "产品 ID"},
		{"invalid product", `{"products":{"meeting":null}}`, "对象"},
		{"unknown field", `{"products":{"meeting":{"skills":"typo"}}}`, "skill 字段"},
		{"wrong skill type", `{"products":{"meeting":{"skill":4}}}`, ".skill"},
		{"escaping path", `{"products":{"meeting":{"skill":"context_skill/../outside"}}}`, "路径"},
		{"backslash", `{"products":{"meeting":{"skill":"context_skill/dingtalk-meeting\\reference"}}}`, "路径"},
		{"missing skill", `{"products":{"meeting":{"skill":"context_skill/missing"}}}`, "SKILL.md"},
		{"no description", `{"products":{"meeting":{"skill":"context_skill/no-description"}}}`, "description"},
		{"no content", `{"products":{"meeting":{"skill":"context_skill/no-content"}}}`, "正文"},
		{"wrong name", `{"products":{"meeting":{"skill":"context_skill/wrong"}}}`, "不一致"},
		{"malformed frontmatter", `{"products":{"meeting":{"skill":"context_skill/bad-yaml"}}}`, "frontmatter"},
		{"formal skill clash", `{"products":{"meeting":{"skill":"context_skill/dingtalk-formal"}}}`, "相同的 Skill 安装名"},
		{"duplicate skill", `{"products":{"meeting":{"skill":"context_skill/dingtalk-meeting"},"event":{"skill":"context_skill/dingtalk-meeting"}}}`, "相同的 Skill 安装名"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			files := fstest.MapFS{
				grayProductsConfig:             {Data: []byte(tt.config)},
				bundle + "/SKILL.md":           {Data: []byte(skill)},
				"context_skill/wrong/SKILL.md": {Data: []byte(skill)},
			}
			files["context_skill/no-description/SKILL.md"] = &fstest.MapFile{Data: []byte("---\nname: no-description\n---\nBody")}
			files["context_skill/no-content/SKILL.md"] = &fstest.MapFile{Data: []byte("---\nname: no-content\ndescription: Guide\n---\n ")}
			files["context_skill/bad-yaml/SKILL.md"] = &fstest.MapFile{Data: []byte("---\nname: bad-yaml\ndescription: [broken\n---\nBody")}
			files["context_skill/dingtalk-formal/SKILL.md"] = &fstest.MapFile{Data: []byte(strings.ReplaceAll(skill, "dingtalk-meeting", "dingtalk-formal"))}
			products, err := loadGrayProducts(files, public)
			if tt.want == "" {
				if err != nil || len(products) != 0 {
					t.Fatalf("empty configuration: %v, %v", products, err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("error = %v, want %q", err, tt.want)
			}
		})
	}
}

func TestCrossPlatformCoverageGrayProductsRootAndSkill(t *testing.T) {
	t.Cleanup(CloseFileLogger)
	products, err := loadGrayProducts(fstest.MapFS{
		grayProductsConfig: {Data: []byte(`{"products":{"calendar":{"skill":"context_skill/dingtalk-trial-calendar"},"contact":{}}}`)},
		"context_skill/dingtalk-trial-calendar/SKILL.md":            {Data: []byte("---\nname: dingtalk-trial-calendar\ndescription: Trial calendar\n---\n[Guide](references/guide.md)")},
		"context_skill/dingtalk-trial-calendar/references/guide.md": {Data: []byte("guide")},
	}, fstest.MapFS{"multi/dingtalk-formal/SKILL.md": {Data: []byte("formal skill")}})
	if err != nil {
		t.Fatal(err)
	}
	testseam.Swap(t, &packagedGrayProducts, func() ([]grayProduct, error) { return products, nil })
	for _, hit := range []bool{false, true} {
		ctx := context.WithValue(context.Background(), grayProcessArgsKey{}, []string{"calendar"})
		root := newRootWithGrayAccess(ctx, nil, false, false, false, func(*GlobalFlags) cli.GrayAccess {
			return func(_ *cobra.Command, mode cli.GrayMode) (cli.GrayGrants, error) {
				if mode != cli.GrayCached {
					t.Fatal("startup queried the Portal")
				}
				if hit {
					return cli.GrayGrants{Products: []string{"calendar", "contact"}}, nil
				}
				return cli.GrayGrants{}, nil
			}
		})
		for _, id := range []string{"calendar", "contact"} {
			node, _, err := root.Find([]string{id})
			if err != nil || node.Name() != id {
				t.Fatalf("product %s missing from the executable tree: %v", id, err)
			}
			var help strings.Builder
			node.SetOut(&help)
			if err := node.Help(); err != nil || strings.Contains(help.String(), "Usage:") != hit {
				t.Fatalf("product %s, enrollment=%v, help=%q, err=%v", id, hit, help.String(), err)
			}
		}
		got := describeGrayRoot(root)
		if !got.cachedProducts || len(got.skills) != 1 || got.skills[0].Product != "calendar" {
			t.Fatalf("unexpected synchronized declarations: %+v", got)
		}
		if body, err := fs.ReadFile(got.skills[0].Files, "references/guide.md"); err != nil || string(body) != "guide" {
			t.Fatalf("read packaged reference: %q, %v", body, err)
		}
	}
	builtin := &cobra.Command{Use: "calendar"}
	minimal := &cobra.Command{Use: "dws"}
	minimal.AddCommand(builtin)
	if skills, err := mountGrayProducts(minimal, nil, false); err != nil || len(skills) != 0 || len(builtin.Annotations) != 0 {
		t.Fatalf("empty configuration touched the built-in command: %v, %v, %v", skills, builtin.Annotations, err)
	}
	if _, err := mountGrayProducts(minimal, products, true); err != nil || builtin.Annotations[cli.GrayCachedProduct] != "calendar" {
		t.Fatalf("did not annotate declared product: %v, %v", builtin.Annotations, err)
	}
	if _, err := mountGrayProducts(&cobra.Command{Use: "dws"}, products, false); err == nil {
		t.Fatal("accepted nonexistent built-in product")
	}
	if skills, err := mountGrayProducts(&cobra.Command{Use: "dws"}, products, true); len(skills) != 0 || err != nil {
		t.Fatalf("partial root returned %v, %v", skills, err)
	}
}

type invalidGraySkillRoot struct{ fstest.MapFS }

func (invalidGraySkillRoot) Sub(string) (fs.FS, error) { return nil, fs.ErrPermission }

func TestCrossPlatformCoverageGrayProductBuildFailures(t *testing.T) {
	t.Cleanup(CloseFileLogger)
	if _, err := loadGrayProducts(fstest.MapFS{}, fstest.MapFS{}); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("missing manifest: %v", err)
	}
	files := fstest.MapFS{grayProductsConfig: {Data: []byte(`{"products":{"trial":{}}}`)}}
	if _, err := loadGrayProducts(files, fstest.MapFS{}); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("missing public multi bundles: %v", err)
	}
	if _, err := loadProductGraySkill(invalidGraySkillRoot{}, "trial", "context_skill/trial"); !errors.Is(err, fs.ErrPermission) {
		t.Fatalf("unreadable Skill directory: %v", err)
	}
	for _, scenario := range []struct {
		wantError string
		products  []grayProduct
		err       error
	}{
		{"invalid embedded manifest", nil, errors.New("invalid embedded manifest")},
		{"missing-built-in", []grayProduct{{id: "missing-built-in"}}, nil},
	} {
		t.Run(scenario.wantError, func(t *testing.T) {
			testseam.Swap(t, &packagedGrayProducts, func() ([]grayProduct, error) { return scenario.products, scenario.err })
			defer func() {
				err, ok := recover().(error)
				if !ok || !strings.Contains(err.Error(), grayProductsConfig) || !strings.Contains(err.Error(), scenario.wantError) {
					t.Fatalf("invalid build did not report %s: %v", scenario.wantError, err)
				}
			}()
			newRootWithGrayAccess(context.Background(), nil, false, false, false, newGrayAccess)
		})
	}
}
