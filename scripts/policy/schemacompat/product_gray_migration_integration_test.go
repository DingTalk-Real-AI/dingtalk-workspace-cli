// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package schemacompat

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const productGrayCompatCheckerSource = `package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"reflect"
)

type rawSchema struct {
	Products []struct {
		ID    string ` + "`json:\"id\"`" + `
		Tools []struct {
			CanonicalPath string         ` + "`json:\"canonical_path\"`" + `
			Constraints   string         ` + "`json:\"constraints,omitempty\"`" + `
			Parameters    map[string]any ` + "`json:\"parameters,omitempty\"`" + `
		} ` + "`json:\"tools\"`" + `
	} ` + "`json:\"products\"`" + `
}

func load(path string) rawSchema {
	data, err := os.ReadFile(path)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	var doc rawSchema
	if err := json.Unmarshal(data, &doc); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	return doc
}

func main() {
	normalize := flag.String("normalize", "", "raw schema")
	check := flag.String("check", "", "historical schema")
	current := flag.String("current", "", "candidate schema")
	_ = flag.String("approved-flag-migrations", "", "base ledger")
	_ = flag.String("candidate-flag-migrations", "", "candidate ledger")
	_ = flag.String("migration-current-snapshot", "", "candidate interface snapshot")
	_ = flag.String("migration-base-snapshot", "", "base interface snapshot")
	_ = flag.String("migration-stable-snapshot", "", "stable interface snapshot")
	flag.Parse()

	if *normalize != "" {
		data, err := os.ReadFile(*normalize)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(2)
		}
		fmt.Print(string(data))
		return
	}

	hist := load(*check)
	curr := load(*current)

	currProducts := map[string]map[string]any{}
	for _, p := range curr.Products {
		tools := map[string]any{}
		for _, tool := range p.Tools {
			tools[tool.CanonicalPath] = map[string]any{
				"constraints": tool.Constraints,
				"parameters":  tool.Parameters,
			}
		}
		currProducts[p.ID] = tools
	}

	if _, ok := currProducts["dingtalk-tag"]; !ok {
		fmt.Fprintln(os.Stderr, "candidate effective schema --all lost dingtalk-tag")
		os.Exit(2)
	}

	for _, p := range hist.Products {
		nextTools, ok := currProducts[p.ID]
		if !ok {
			fmt.Fprintf(os.Stderr, "breaking change: product %s removed\n", p.ID)
			os.Exit(1)
		}
		for _, tool := range p.Tools {
			nextTool, ok := nextTools[tool.CanonicalPath]
			if !ok {
				fmt.Fprintf(os.Stderr, "breaking change: tool %s/%s removed\n", p.ID, tool.CanonicalPath)
				os.Exit(1)
			}
			want := map[string]any{
				"constraints": tool.Constraints,
				"parameters":  tool.Parameters,
			}
			if !reflect.DeepEqual(want, nextTool) {
				fmt.Fprintf(os.Stderr, "breaking change: tool %s/%s contract drifted\n", p.ID, tool.CanonicalPath)
				os.Exit(1)
			}
		}
	}

	fmt.Println("SCHEMA_COMPAT_OK")
}
`

const productGrayFixtureTestSource = `package app

import (
	"os"
	"path/filepath"
	"testing"
)

func TestContextWriteGrayPolicyFixture(t *testing.T) {
	dir := os.Getenv("DWS_EC_GRAY_TEST_CONFIG_DIR")
	if dir == "" {
		t.Fatal("missing DWS_EC_GRAY_TEST_CONFIG_DIR")
	}
	products := os.Getenv("DWS_GRAY_POLICY_PRODUCTS")
	if err := os.WriteFile(filepath.Join(dir, "grants.txt"), []byte(products), 0o600); err != nil {
		t.Fatal(err)
	}
}
`

const legacyProductGrayHelperSource = `#!/usr/bin/env python3
import argparse, json
parser = argparse.ArgumentParser()
sub = parser.add_subparsers(dest="cmd", required=True)
plan = sub.add_parser("plan")
for flag in ("approved", "manifest", "base-gray-products", "candidate-gray-products", "base-raw", "stable-raw", "candidate-raw"):
    plan.add_argument(f"--{flag}", required=True)
args = parser.parse_args()
print(json.dumps({"base_products": [], "stable_products": [], "candidate_products": [], "all_products": []}))
`

type grayMockOptions struct {
	grayProducts           []string
	leakAnonTagList        bool
	leakAnonECList         bool
	pruneAllTag            bool
	failEnrolledExposeTag  bool
	leakUnapprovedEnrolled bool
	mutateECParams         bool
	mutateCalendarParams   bool
	mutateTagParams        bool
}

func graySurfaceMockBinarySource(opts grayMockOptions) string {
	quoted := make([]string, 0, len(opts.grayProducts))
	for _, p := range opts.grayProducts {
		quoted = append(quoted, fmt.Sprintf("%q: true", p))
	}
	return fmt.Sprintf(`package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

func main() {
	gray := map[string]bool{%s}
	grants := map[string]bool{}
	if dir := os.Getenv("DWS_CONFIG_DIR"); dir != "" {
		if data, err := os.ReadFile(filepath.Join(dir, "grants.txt")); err == nil {
			for _, part := range strings.Split(strings.TrimSpace(string(data)), ",") {
				if id := strings.TrimSpace(part); id != "" {
					grants[id] = true
				}
			}
		}
	}

	calendarDefault := "10"
	if %t {
		calendarDefault = "50"
	}
	ecMaxBytesDefault := "4096"
	ecSetListConstraints := "one_of:space-id"
	ecSpaceTypeProperty := "spaceType"
	if %t {
		ecMaxBytesDefault = "8192"
		ecSetListConstraints = "one_of:space-id,space-type"
		ecSpaceTypeProperty = "spaceCategory"
	}
	tagTypeProperty := "type"
	if %t {
		tagTypeProperty = "employeeType"
	}

	allProducts := map[string][]map[string]any{
		"calendar": {
			{
				"canonical_path": "calendar.list",
				"parameters": map[string]any{
					"max-results": map[string]any{"type": "integer", "default": calendarDefault},
				},
			},
		},
		"dingtalk-tag": {
			{
				"canonical_path": "dingtalk-tag.create_digital_employee",
				"parameters": map[string]any{
					"type": map[string]any{"type": "string", "property": tagTypeProperty},
				},
			},
			{
				"canonical_path": "dingtalk-tag.list_digital_employees",
				"parameters":     map[string]any{},
			},
		},
		"ec": {
			{
				"canonical_path": "ec.set_list",
				"constraints":    ecSetListConstraints,
				"parameters": map[string]any{
					"space-type": map[string]any{"type": "string", "property": ecSpaceTypeProperty},
				},
			},
			{
				"canonical_path": "ec.wiki_page_get",
				"parameters": map[string]any{
					"max-bytes": map[string]any{"type": "integer", "default": ecMaxBytesDefault},
				},
			},
		},
	}

	ids := make([]string, 0, len(allProducts))
	for id := range allProducts {
		ids = append(ids, id)
	}
	slices.Sort(ids)

	if len(os.Args) >= 3 && os.Args[1] == "schema" && os.Args[2] == "list" {
		rows := make([]map[string]any, 0, len(ids))
		total := 0
		for _, id := range ids {
			if gray[id] {
				if len(grants) == 0 {
					leaked := (%t && id == "dingtalk-tag") || (%t && id == "ec")
					if !leaked {
						continue
					}
				} else {
					allowed := grants[id]
					if %t && id == "dingtalk-tag" {
						allowed = false
					}
					if %t && id == "ec" {
						allowed = true
					}
					if !allowed {
						continue
					}
				}
			}
			n := len(allProducts[id])
			total += n
			rows = append(rows, map[string]any{"id": id, "tool_count": n, "schema_path": id})
		}
		out, _ := json.Marshal(map[string]any{
			"kind":       "schema",
			"level":      "products",
			"count":      len(rows),
			"tool_count": total,
			"products":   rows,
		})
		fmt.Println(string(out))
		return
	}

	rows := make([]map[string]any, 0, len(ids))
	total := 0
	for _, id := range ids {
		if %t && gray[id] && !grants[id] && id == "dingtalk-tag" {
			continue
		}
		tools := allProducts[id]
		total += len(tools)
		rows = append(rows, map[string]any{"id": id, "tool_count": len(tools), "tools": tools})
	}
	out, _ := json.Marshal(map[string]any{
		"kind":       "schema",
		"level":      "all",
		"count":      len(rows),
		"tool_count": total,
		"products":   rows,
	})
	fmt.Println(string(out))
}
`, strings.Join(quoted, ", "), opts.mutateCalendarParams, opts.mutateECParams, opts.mutateTagParams, opts.leakAnonTagList, opts.leakAnonECList, opts.failEnrolledExposeTag, opts.leakUnapprovedEnrolled, opts.pruneAllTag)
}

func TestCrossPlatformCoverageProductGrayMigrationIntegration(t *testing.T) {
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 is not installed")
	}
	if err := exec.Command(python, "-I", "-c", "import sys").Run(); err != nil {
		t.Skipf("python3 is not runnable: %v", err)
	}

	type scenario struct {
		name             string
		legacyBaseHelper bool
		candidateState   string
		candidateOpts    grayMockOptions
		wantErr          string
	}

	cases := []scenario{
		{
			name:           "pending to consumed passes under GraySurface",
			candidateState: "consumed",
			candidateOpts:  grayMockOptions{grayProducts: []string{"dingtalk-tag", "ec"}},
		},
		{
			name:           "pure gray product ec parameter evolution bypasses GA schema-compat",
			candidateState: "pending",
			candidateOpts:  grayMockOptions{grayProducts: []string{"ec"}, mutateECParams: true},
		},
		{
			name:           "public GA product parameter drift is still strictly blocked",
			candidateState: "pending",
			candidateOpts:  grayMockOptions{grayProducts: []string{"ec"}, mutateCalendarParams: true},
			wantErr:        "breaking change: tool calendar/calendar.list contract drifted",
		},
		{
			name:           "migrated product dingtalk-tag parameter drift is still strictly blocked",
			candidateState: "consumed",
			candidateOpts:  grayMockOptions{grayProducts: []string{"dingtalk-tag", "ec"}, mutateTagParams: true},
			wantErr:        "breaking change: tool dingtalk-tag/dingtalk-tag.create_digital_employee contract drifted",
		},
		{
			name:           "pure gray product ec leaking in anonymous schema list is rejected",
			candidateState: "pending",
			candidateOpts:  grayMockOptions{grayProducts: []string{"ec"}, leakAnonECList: true, mutateECParams: true},
			wantErr:        "'ec' must be hidden from anonymous candidate schema list",
		},
		{
			name:           "pending to consumed rejects anonymous schema list leak",
			candidateState: "consumed",
			candidateOpts:  grayMockOptions{grayProducts: []string{"dingtalk-tag", "ec"}, leakAnonTagList: true},
			wantErr:        "must be hidden from anonymous candidate schema list",
		},
		{
			name:           "pending to consumed rejects missing product in schema all",
			candidateState: "consumed",
			candidateOpts:  grayMockOptions{grayProducts: []string{"dingtalk-tag", "ec"}, pruneAllTag: true},
			wantErr:        "must remain present with tools in anonymous candidate schema --all under GraySurface",
		},
		{
			name:           "pending to consumed rejects missing product in enrolled schema list",
			candidateState: "consumed",
			candidateOpts:  grayMockOptions{grayProducts: []string{"dingtalk-tag", "ec"}, failEnrolledExposeTag: true},
			wantErr:        "missing or empty in enrolled schema list",
		},
		{
			name:           "pending to consumed rejects ungranted gray product leak in enrolled schema list",
			candidateState: "consumed",
			candidateOpts:  grayMockOptions{grayProducts: []string{"dingtalk-tag", "ec"}, leakUnapprovedEnrolled: true},
			wantErr:        "exposed ungranted gray product(s): ec",
		},
		{
			name:           "unapproved public product enrolled in gray fails closed",
			candidateState: "pending",
			candidateOpts:  grayMockOptions{grayProducts: []string{"calendar", "ec"}},
			wantErr:        "unapproved public product 'calendar' cannot be enrolled",
		},
		{
			name:             "legacy base helper without list flags remains compatible while pending",
			legacyBaseHelper: true,
			candidateState:   "pending",
			candidateOpts:    grayMockOptions{grayProducts: []string{"ec"}},
		},
	}

	repoRoot := schemaRepositoryRoot(t)
	managedRoot := filepath.Join(repoRoot, ".worktrees", "schemacompat-product-gray-integration")
	if err := os.MkdirAll(managedRoot, 0o755); err != nil {
		t.Fatalf("create managed test root: %v", err)
	}
	sharedGoCache := filepath.Join(managedRoot, fmt.Sprintf("gocache-%d", time.Now().UnixNano()))
	if err := os.MkdirAll(sharedGoCache, 0o755); err != nil {
		t.Fatalf("create shared go build cache: %v", err)
	}
	t.Cleanup(func() {
		if err := os.RemoveAll(sharedGoCache); err != nil {
			t.Errorf("remove shared go build cache: %v", err)
		}
	})

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fixtureRoot, err := os.MkdirTemp(managedRoot, fmt.Sprintf("case-%d-", time.Now().UnixNano()))
			if err != nil {
				t.Fatalf("create managed fixture repo: %v", err)
			}
			t.Cleanup(func() {
				if err := os.RemoveAll(fixtureRoot); err != nil {
					t.Errorf("remove managed fixture repo: %v", err)
				}
			})

			schemaCopyFile(t,
				filepath.Join(repoRoot, "scripts", "policy", "check-authoritative-schema-compatibility.sh"),
				filepath.Join(fixtureRoot, "scripts", "policy", "check-authoritative-schema-compatibility.sh"),
				0o755,
			)
			schemaCopyFile(t,
				filepath.Join(repoRoot, "scripts", "policy", "policy-runtime.sh"),
				filepath.Join(fixtureRoot, "scripts", "policy", "policy-runtime.sh"),
				0o755,
			)
			schemaCopyFile(t,
				filepath.Join(repoRoot, "scripts", "release", "release-lib.sh"),
				filepath.Join(fixtureRoot, "scripts", "release", "release-lib.sh"),
				0o755,
			)

			schemaWriteFile(t, filepath.Join(fixtureRoot, "go.mod"), "module example.com/dws-schema-compat-authority-test\n\ngo 1.23\n", 0o644)
			schemaWriteFile(t, filepath.Join(fixtureRoot, "cmd", "main.go"), graySurfaceMockBinarySource(grayMockOptions{grayProducts: []string{"ec"}}), 0o644)
			schemaWriteFile(t, filepath.Join(fixtureRoot, "cmd", "interface-snapshot", "main.go"), authorityInterfaceHelperSource, 0o644)
			schemaWriteFile(t, filepath.Join(fixtureRoot, "internal", "interfacesnapshot", "snapshot.go"), schemaGovernedSnapshotSource, 0o644)
			schemaWriteFile(t, filepath.Join(fixtureRoot, "internal", "interfacesnapshot", "compare.go"), "package interfacesnapshot\n", 0o644)
			schemaWriteFile(t, filepath.Join(fixtureRoot, "internal", "interfacesnapshot", "migrations.go"), "package interfacesnapshot\n", 0o644)
			schemaWriteFile(t, filepath.Join(fixtureRoot, "internal", "corecmd", "runtimeannotate", "interface_alias.go"), schemaAliasContractSource, 0o644)
			schemaWriteFile(t, filepath.Join(fixtureRoot, "internal", "app", "context_gray_test.go"), productGrayFixtureTestSource, 0o644)
			schemaWriteFile(t, filepath.Join(fixtureRoot, "internal", "app", "gray-products.json"), `{"products":{"ec":{}}}`+"\n", 0o644)
			schemaWriteFile(t, filepath.Join(fixtureRoot, "scripts", "policy", "schema-compat", "main.go"), productGrayCompatCheckerSource, 0o644)
			schemaWriteFile(t, filepath.Join(fixtureRoot, "scripts", "policy", "interface-migrations", "approved-flag-migrations-v1.json"), `{"version":1,"migrations":[]}`+"\n", 0o644)
			schemaWriteFile(t, filepath.Join(fixtureRoot, "SNAPSHOT_MARKER"), "STABLE_RELEASE\n", 0o644)

			schemaRun(t, fixtureRoot, "git", "init", "-b", "main")
			schemaRun(t, fixtureRoot, "git", "config", "user.name", "Schema Compatibility Test")
			schemaRun(t, fixtureRoot, "git", "config", "user.email", "schema-compat-test@example.invalid")
			schemaRun(t, fixtureRoot, "git", "add", ".")
			schemaRun(t, fixtureRoot, "git", "commit", "-m", "stable release")
			stableCommit := strings.TrimSpace(schemaRun(t, fixtureRoot, "git", "rev-parse", "HEAD"))
			schemaRun(t, fixtureRoot, "git", "tag", "v1.0.0", stableCommit)

			if tc.legacyBaseHelper {
				schemaWriteFile(t, filepath.Join(fixtureRoot, "scripts", "policy", "product-gray-migration.py"), legacyProductGrayHelperSource, 0o755)
			} else {
				schemaCopyFile(t,
					filepath.Join(repoRoot, "scripts", "policy", "product-gray-migration.py"),
					filepath.Join(fixtureRoot, "scripts", "policy", "product-gray-migration.py"),
					0o755,
				)
			}
			pendingManifest := `{"version":1,"migrations":[{"product_id":"dingtalk-tag","state":"pending","reason":"Enroll dingtalk-tag into gray."}]}` + "\n"
			schemaWriteFile(t, filepath.Join(fixtureRoot, "scripts", "policy", "interface-migrations", "approved-product-gray-migrations-v1.json"), pendingManifest, 0o644)
			schemaWriteFile(t, filepath.Join(fixtureRoot, "SNAPSHOT_MARKER"), "BASE_AUTHORITY\n", 0o644)
			schemaRun(t, fixtureRoot, "git", "add", ".")
			schemaRun(t, fixtureRoot, "git", "commit", "-m", "base authority with pending product gray migration")
			baseRef := strings.TrimSpace(schemaRun(t, fixtureRoot, "git", "rev-parse", "HEAD"))

			candidateManifest := fmt.Sprintf(`{"version":1,"migrations":[{"product_id":"dingtalk-tag","state":%q,"reason":"Enroll dingtalk-tag into gray."}]}`+"\n", tc.candidateState)
			grayEntries := make([]string, 0, len(tc.candidateOpts.grayProducts))
			for _, id := range tc.candidateOpts.grayProducts {
				grayEntries = append(grayEntries, fmt.Sprintf("%q:{}", id))
			}
			candidateGrayJSON := fmt.Sprintf(`{"products":{%s}}`+"\n", strings.Join(grayEntries, ","))
			schemaCopyFile(t,
				filepath.Join(repoRoot, "scripts", "policy", "product-gray-migration.py"),
				filepath.Join(fixtureRoot, "scripts", "policy", "product-gray-migration.py"),
				0o755,
			)
			schemaWriteFile(t, filepath.Join(fixtureRoot, "scripts", "policy", "interface-migrations", "approved-product-gray-migrations-v1.json"), candidateManifest, 0o644)
			schemaWriteFile(t, filepath.Join(fixtureRoot, "internal", "app", "gray-products.json"), candidateGrayJSON, 0o644)
			schemaWriteFile(t, filepath.Join(fixtureRoot, "cmd", "main.go"), graySurfaceMockBinarySource(tc.candidateOpts), 0o644)
			schemaWriteFile(t, filepath.Join(fixtureRoot, "SNAPSHOT_MARKER"), "COMMITTED_CANDIDATE\n", 0o644)
			schemaRun(t, fixtureRoot, "git", "add", ".")
			schemaRun(t, fixtureRoot, "git", "commit", "-m", "candidate")
			candidateRef := strings.TrimSpace(schemaRun(t, fixtureRoot, "git", "rev-parse", "HEAD"))

			cmd := exec.Command(
				"sh",
				"scripts/policy/check-authoritative-schema-compatibility.sh",
				"--base-ref", baseRef,
				"--stable-ref", "v1.0.0",
				"--candidate-ref", candidateRef,
			)
			cmd.Dir = fixtureRoot
			env := schemaIntegrationEnvironment(fixtureRoot)
			for i, item := range env {
				if strings.HasPrefix(item, "GOCACHE=") {
					env[i] = "GOCACHE=" + sharedGoCache
				}
			}
			cmd.Env = env
			output, runErr := cmd.CombinedOutput()
			got := string(output)
			if tc.wantErr == "" {
				if runErr != nil {
					t.Fatalf("expected success, got err=%v\noutput:\n%s", runErr, got)
				}
				if strings.Count(got, "SCHEMA_COMPAT_OK") != 2 {
					t.Fatalf("expected both base and stable schema-compat checks to run, got:\n%s", got)
				}
				return
			}
			if runErr == nil {
				t.Fatalf("expected failure containing %q, but command succeeded:\n%s", tc.wantErr, got)
			}
			if !strings.Contains(got, tc.wantErr) {
				t.Fatalf("expected error containing %q, got:\n%s", tc.wantErr, got)
			}
		})
	}
}
