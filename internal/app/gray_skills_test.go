package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/cli"
)

func TestCrossPlatformCoverageAccountSkillViews(t *testing.T) {
	dir := t.TempDir()
	entry := []byte("---\nname: dingtalk-sample\ndescription: 测试产品\n---\n[步骤](references/steps.md)\n")
	files := fstest.MapFS{"SKILL.md": {Data: entry}, "references/steps.md": {Data: []byte("run steps")}}
	rules := []graySkill{{Product: "sample", Name: "dingtalk-sample", Description: "测试产品", Files: files}, {Product: "sample", Command: "sample.search", Name: "dingtalk-calendar", Description: "测试指令", Files: files}}
	for _, step := range []struct {
		g                cli.GrayGrants
		product, command bool
	}{
		{cli.GrayGrants{}, false, false},
		{cli.GrayGrants{Commands: []string{"sample.search"}}, false, false},
		{cli.GrayGrants{Products: []string{"sample"}}, true, false},
		{cli.GrayGrants{Products: []string{"sample"}, Commands: []string{"sample.search"}}, true, true},
		{cli.GrayGrants{}, false, false},
	} {
		view, err := publishGraySkillView(dir, step.g, rules)
		if err != nil {
			t.Fatal(err)
		}
		productDir := filepath.Join(view, "multi", "dingtalk-sample")
		data, err := os.ReadFile(filepath.Join(productDir, "SKILL.md"))
		if (err == nil) != step.product {
			t.Fatal("product visibility", err)
		}
		if step.product {
			if string(data) != string(entry) {
				t.Fatal("the product entry was rewritten")
			}
			data, err := os.ReadFile(filepath.Join(productDir, "references", "steps.md"))
			if err != nil || string(data) != "run steps" {
				t.Fatal("package reference unavailable", err)
			}
		}
		for _, path := range []string{"mono/dws/SKILL.md", "multi/dingtalk-calendar/SKILL.md"} {
			data, err := os.ReadFile(filepath.Join(view, path))
			if err != nil {
				t.Fatal(err)
			}
			wantCommand := step.command && strings.HasPrefix(path, "multi/")
			if strings.Contains(string(data), "测试指令") != wantCommand || strings.Contains(string(data), "测试产品") {
				t.Fatal("command visibility", path)
			}
			if wantCommand {
				if _, err = os.Stat(filepath.Join(view, filepath.Dir(path), "references/gray/sample.search/references/steps.md")); err != nil {
					t.Fatal(err)
				}
			}
		}
		before, err := os.Lstat(view)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := publishGraySkillView(dir, step.g, rules); err != nil {
			t.Fatal(err)
		}
		after, err := os.Lstat(view)
		if err != nil || !os.SameFile(before, after) {
			t.Fatal("unexpected rewrite")
		}
	}
}

func TestCrossPlatformCoverageGrayCommandRouteAcceptsWindowsMarkdown(t *testing.T) {
	path := filepath.Join(t.TempDir(), "SKILL.md")
	const existing = "---\r\nname: dingtalk-calendar\r\ndescription: Calendar\r\n---\r\nCalendar body\r\n"
	if err := os.WriteFile(path, []byte(existing), 0600); err != nil {
		t.Fatal(err)
	}
	const guide = "references/gray/calendar.trial/guide.md"
	if err := addGraySkillRoute(path, graySkill{Name: "dingtalk-calendar", Description: "Trial"}, guide); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if text := string(data); err != nil || !strings.Contains(text, "description: Trial Calendar") ||
		!strings.Contains(text, "Calendar body") || !strings.Contains(text, "[使用说明]("+guide+")") {
		t.Fatalf("rewritten command Skill = %q, error %v", data, err)
	}
}
