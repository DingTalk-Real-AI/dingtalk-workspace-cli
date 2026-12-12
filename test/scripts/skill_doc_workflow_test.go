// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package scripts_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// A literal may be a standalone path, embedded in a fixture, or split into
// filepath.Join components. Ignore references exclusively to the embedded card
// protocol, which always require the full suite.
var (
	joinedComponents = regexp.MustCompile(`"\s*,\s*"`)
	cardDirectory    = regexp.MustCompile(`skills/multi/dingtalk-aicard(?:/|")|fs\.Sub\(skills\.FS,\s*"multi/dingtalk-aicard"\)`)
	skillDirectory   = regexp.MustCompile(`skills/multi\b|skills\.FS\b|materializeEmbeddedSkillSource\(`)
)

type skillTestSelection struct {
	pkg   string
	names *regexp.Regexp
}

func skillWorkflowTests(t *testing.T, root string) []skillTestSelection {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(root, ".github/workflows/ci.yml"))
	if err != nil {
		t.Fatal(err)
	}
	var workflow struct {
		Jobs map[string]struct {
			Steps []struct{ Name, If, Run string }
		}
	}
	if err := yaml.Unmarshal(data, &workflow); err != nil {
		t.Fatal(err)
	}
	var selections []skillTestSelection
	for _, step := range workflow.Jobs["test-focused"].Steps {
		if step.Name != "Test skill documentation" {
			continue
		}
		if step.If != "needs.lint.outputs.skills_only == 'true' && matrix.shard == 'remaining'" {
			t.Fatalf("unexpected skill step condition: %s", step.If)
		}
		for _, line := range strings.Split(strings.TrimSpace(strings.ReplaceAll(step.Run, "\\\n", " ")), "\n") {
			args := strings.Fields(line)
			if len(args) < 4 || args[0] != "go" || args[1] != "test" {
				t.Fatalf("unexpected skill test command: %s", line)
			}
			var names *regexp.Regexp
			tagged := false
			for _, arg := range args[2:] {
				switch {
				case arg == "-count=1":
				case arg == "-tags=skill_verify":
					tagged = true
				case strings.HasPrefix(arg, "-run="):
					names = regexp.MustCompile(strings.Trim(strings.TrimPrefix(arg, "-run="), "'"))
				case arg == "." || strings.HasPrefix(arg, "./"):
					if (arg == "./test/skill_static/..." || arg == "./test/skill_e2e/...") && !tagged {
						t.Fatalf("%s requires the skill_verify build tag", arg)
					}
					selections = append(selections, skillTestSelection{strings.TrimPrefix(arg, "./"), names})
				default:
					t.Fatalf("unexpected skill test argument %q", arg)
				}
			}
		}
	}
	if len(selections) == 0 {
		t.Fatal("missing skills_only test commands")
	}
	return selections
}

func TestSkillDocWorkflowCoversReaders(t *testing.T) {
	root := testPackagePlanRoot(t)
	selections := skillWorkflowTests(t, root)
	cmd := exec.Command("git", "ls-files", "-z", "--cached", "--others", "--exclude-standard", "--", "*_test.go")
	cmd.Dir = root
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	type symbol struct{ pkg, name string }
	readers := map[symbol]bool{}
	callers := map[symbol][]symbol{}
	tests := map[symbol]string{}
	for _, path := range strings.Split(strings.TrimSuffix(string(out), "\x00"), "\x00") {
		src, err := os.ReadFile(filepath.Join(root, path))
		if err != nil {
			t.Fatal(err)
		}
		fset := token.NewFileSet()
		file, err := parser.ParseFile(fset, path, src, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		pkg := filepath.ToSlash(filepath.Dir(path)) + "#" + file.Name.Name
		record := func(name string, node ast.Node) {
			key := symbol{pkg, name}
			body := string(src[fset.Position(node.Pos()).Offset:fset.Position(node.End()).Offset])
			body = joinedComponents.ReplaceAllString(body, "/")
			if skillDirectory.MatchString(cardDirectory.ReplaceAllString(body, "")) {
				readers[key] = true
			}
			ast.Inspect(node, func(n ast.Node) bool {
				if id, ok := n.(*ast.Ident); ok && id.Name != name {
					ref := symbol{pkg, id.Name}
					callers[ref] = append(callers[ref], key)
				}
				return true
			})
		}
		for _, decl := range file.Decls {
			switch d := decl.(type) {
			case *ast.FuncDecl:
				record(d.Name.Name, d)
				if d.Recv == nil && strings.HasPrefix(d.Name.Name, "Test") && d.Name.Name != "TestMain" {
					tests[symbol{pkg, d.Name.Name}] = path
				}
			case *ast.GenDecl:
				for _, spec := range d.Specs {
					if v, ok := spec.(*ast.ValueSpec); ok {
						for _, name := range v.Names {
							record(name.Name, v)
						}
					}
				}
			}
		}
	}
	// Include tests that read paths via fixture builders or package constants.
	var queue []symbol
	for key := range readers {
		queue = append(queue, key)
	}
	for len(queue) > 0 {
		key := queue[0]
		queue = queue[1:]
		for _, caller := range callers[key] {
			if !readers[caller] {
				readers[caller] = true
				queue = append(queue, caller)
			}
		}
	}
	for key, path := range tests {
		if !readers[key] {
			continue
		}
		pkg := filepath.ToSlash(filepath.Dir(path))
		covered := false
		for _, selection := range selections {
			dir, recursive := strings.CutSuffix(selection.pkg, "/...")
			if (pkg == dir || recursive && strings.HasPrefix(pkg, dir+"/")) && (selection.names == nil || selection.names.MatchString(key.name)) {
				covered = true
				break
			}
		}
		if !covered {
			t.Errorf("%s: include %s in the skills_only test step", path, key.name)
		}
	}
}
