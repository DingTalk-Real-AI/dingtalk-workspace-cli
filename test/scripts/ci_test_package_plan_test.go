package scripts_test

import (
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

func TestCITestPackagePlanCoversDefaultPackagesExactlyOnce(t *testing.T) {
	root := testPackagePlanRoot(t)
	output := runTestPackagePlan(t, root, "verify")
	if !strings.Contains(output, "default packages exactly once") {
		t.Fatalf("verify output = %q, want coverage summary", output)
	}
	if !strings.Contains(output, "full-suite packages exactly once") {
		t.Fatalf("verify output = %q, want coverage shard plan summary", output)
	}
	if !strings.Contains(output, "non-test packages exactly once") {
		t.Fatalf("verify output = %q, want scoped coverage shard plan summary", output)
	}
}

func TestCIScopedCoveragePackagePlanExcludesTestSuitesAndIncludesPkg(t *testing.T) {
	root := testPackagePlanRoot(t)
	remaining := strings.Fields(runTestPackagePlan(t, root, "list-scoped-coverage", "remaining"))

	for _, suffix := range []string{
		"/cmd",
		"/internal/output",
		"/pkg/cmdutil",
		"/scripts/policy/coverage-gate",
	} {
		if !containsPackageSuffix(remaining, suffix) {
			t.Errorf("scoped coverage remaining shard does not contain package ending in %q", suffix)
		}
	}
	for _, suffix := range []string{
		"/internal/app",
		"/internal/cli",
		"/internal/generator",
		"/internal/helpers",
		"/test/smoke",
		"/test/scripts",
		"/test/cli",
		"/test/unit",
	} {
		if containsPackageSuffix(remaining, suffix) {
			t.Errorf("scoped coverage remaining shard unexpectedly contains package ending in %q", suffix)
		}
	}
}

func TestCICoveragePackagePlanRoutesFullSuiteScope(t *testing.T) {
	root := testPackagePlanRoot(t)
	remaining := strings.Fields(runTestPackagePlan(t, root, "list-coverage", "remaining"))

	for _, suffix := range []string{
		"/cmd",
		"/internal/output",
		"/skills",
		"/scripts/build/runtime-payload",
		"/scripts/build/linux-abi",
	} {
		if !containsPackageSuffix(remaining, suffix) {
			t.Errorf("coverage remaining shard does not contain package ending in %q", suffix)
		}
	}
	for _, suffix := range []string{
		"/internal/app",
		"/internal/cli",
		"/internal/generator",
		"/internal/helpers",
		"/test/smoke",
		"/test/scripts",
		"/pkg/cmdutil",
		"/scripts/policy/coverage-gate",
	} {
		if containsPackageSuffix(remaining, suffix) {
			t.Errorf("coverage remaining shard unexpectedly contains package ending in %q", suffix)
		}
	}

	app := strings.Fields(runTestPackagePlan(t, root, "list-coverage", "app"))
	if !containsPackageSuffix(app, "/internal/app") {
		t.Error("coverage app shard does not contain /internal/app")
	}
}

func TestCITestPackagePlanRoutesPublicTestSuites(t *testing.T) {
	root := testPackagePlanRoot(t)
	remaining := strings.Fields(runTestPackagePlan(t, root, "list", "remaining"))
	smoke := strings.Fields(runTestPackagePlan(t, root, "list", "smoke"))
	releaseScripts := strings.Fields(runTestPackagePlan(t, root, "list", "release-scripts"))

	for _, suffix := range []string{
		"/test/cli",
		"/test/contract",
		"/test/integration/extensions",
		"/test/mock_mcp",
		"/test/unit",
	} {
		if !containsPackageSuffix(remaining, suffix) {
			t.Errorf("remaining shard does not contain package ending in %q", suffix)
		}
	}
	if containsPackageSuffix(remaining, "/test/smoke") {
		t.Error("remaining shard unexpectedly contains /test/smoke")
	}
	if containsPackageSuffix(remaining, "/test/scripts") {
		t.Error("remaining shard unexpectedly contains /test/scripts")
	}
	if !containsPackageSuffix(smoke, "/test/smoke") {
		t.Error("smoke shard does not contain /test/smoke")
	}
	if !containsPackageSuffix(releaseScripts, "/test/scripts") {
		t.Error("release-scripts shard does not contain /test/scripts")
	}
}

func TestCICLIRacePartitionsCoverTopLevelTestsExactlyOnce(t *testing.T) {
	checkRacePartitions(t, "run-cli-race-tests.sh", "./internal/cli", 15)
}

func TestCIGeneratorsRacePartitionsCoverTopLevelTestsExactlyOnce(t *testing.T) {
	checkRacePartitions(t, "run-generators-race-tests.sh", "./internal/generator/cmd_schema_catalog", 2)
}

func checkRacePartitions(t *testing.T, script, pkg string, count int) {
	t.Helper()
	cmd := exec.Command("sh", "./scripts/ci/"+script, "verify", pkg)
	cmd.Dir = testPackagePlanRoot(t)
	output, err := cmd.CombinedOutput()
	if err != nil || !strings.Contains(string(output), fmt.Sprintf("top-level tests exactly once (schema-serial=%d race=", count)) {
		t.Fatalf("verify %s partitions: %v\n%s", pkg, err, output)
	}
}

func TestCICLIRaceSerialPartitionContainsNoConcurrency(t *testing.T) {
	names := serialRaceAllowlist(t, "run-cli-race-tests.sh", "CLI_SCHEMA_SERIAL_PATTERN")
	if len(names) != 15 {
		t.Fatalf("serial allowlist contains %d entries", len(names))
	}
	checkSerialTestConcurrency(t, names, "internal/cli/*_test.go", "internal/cli/fortest.go")
}

func TestCIGeneratorsRaceSerialPartitionContainsNoConcurrency(t *testing.T) {
	names := serialRaceAllowlist(t, "run-generators-race-tests.sh", "GENERATOR_SCHEMA_SERIAL_PATTERN")
	want := []string{"TestCrossPlatformCoverageMainGeneratesCatalogToTemporaryFile", "TestCrossPlatformCoverageGenerateSchemaCatalogResolvesBuildExactlyOnce"}
	if !slices.Equal(names, want) {
		t.Fatalf("catalog generator serial allowlist = %v, want %v", names, want)
	}
	checkSerialTestConcurrency(t, names, "internal/generator/cmd_schema_catalog/*.go")
}

var remainingSerialPackages = []string{
	"cmd/interface-snapshot",
	"scripts/build/runtime-payload",
	"scripts/policy/multi-doc-skill-chain",
	"scripts/policy/multi-im-skill-chain",
	"scripts/policy/commandcompat",
	"scripts/policy/schemacompat",
}

func TestCIRemainingRacePackagesRunExactlyOnce(t *testing.T) {
	root := testPackagePlanRoot(t)
	const module = "github.com/DingTalk-Real-AI/dingtalk-workspace-cli"
	planned := strings.Fields(runTestPackagePlan(t, root, "list", "remaining"))
	for _, path := range remainingSerialPackages {
		if !slices.Contains(planned, module+"/"+path) {
			t.Fatalf("%s missing from remaining shard", path)
		}
	}

	bin := t.TempDir()
	fakeGo := "#!/bin/sh\nif [ \"$*\" = 'list -m' ]; then echo " + module + "; else echo \"$*\"; fi\n"
	if err := os.WriteFile(filepath.Join(bin, "go"), []byte(fakeGo), 0o755); err != nil {
		t.Fatal(err)
	}
	// Exercise full and focused lists, including both single-partition cases
	// and paths that resemble an exception but must retain instrumentation.
	for name, packages := range map[string][]string{
		"full":        planned,
		"serial only": {"./cmd/interface-snapshot"},
		"race only":   {"./cmd/interface-snapshot/sub", "example.org/cmd/interface-snapshot"},
	} {
		t.Run(name, func(t *testing.T) {
			var serial, race []string
			for _, pkg := range packages {
				if slices.Contains(remainingSerialPackages, strings.TrimPrefix(strings.TrimPrefix(pkg, module+"/"), "./")) {
					serial = append(serial, pkg)
				} else {
					race = append(race, pkg)
				}
			}
			var want []string
			if len(serial) > 0 {
				want = append(want, "test -v -count=1 -timeout=12m "+strings.Join(serial, " "))
			}
			if len(race) > 0 {
				want = append(want, "test -v -race -count=1 -timeout=12m "+strings.Join(race, " "))
			}
			cmd := exec.Command("bash", append([]string{"./scripts/ci/run-remaining-race-tests.sh", "run"}, packages...)...)
			cmd.Dir = root
			cmd.Env = append(os.Environ(), "PATH="+bin+":"+os.Getenv("PATH"))
			out, err := cmd.CombinedOutput()
			if err != nil || strings.TrimSpace(string(out)) != strings.Join(want, "\n") {
				t.Fatalf("remaining test invocations: %v\ngot %s\nwant %v", err, out, want)
			}
		})
	}
}

func TestCIRemainingRaceExemptPackageEligibility(t *testing.T) {
	// These two tests parallelize independent subprocess fixtures. Only their
	// existing parallel table driver is exempt from the serial AST guard.
	parallelDriver := map[string]string{
		"scripts/policy/commandcompat": "TestCrossPlatformCoverageCommandCompatibilityUsesBaseOwnedAuthority",
		"scripts/policy/schemacompat":  "TestCrossPlatformCoverageSchemaCompatibilityUsesBaseOwnedAuthority",
	}
	for _, pkg := range remainingSerialPackages {
		t.Run(pkg, func(t *testing.T) {
			driver := parallelDriver[pkg]
			files, err := filepath.Glob(filepath.Join(testPackagePlanRoot(t), pkg, "*.go"))
			if err != nil || len(files) == 0 {
				t.Fatalf("resolve package files: %v", err)
			}
			fset := token.NewFileSet()
			parallelSites := 0
			hasExec := false
			for _, path := range files {
				file, err := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution|parser.ParseComments)
				if err != nil {
					t.Fatal(err)
				}
				if driver != "" && !strings.HasSuffix(path, "_test.go") {
					t.Errorf("subprocess contract has production source %s", path)
				}
				if usesRaceBuildTag(file) {
					t.Errorf("%s: race-specific source in exempt package", path)
				}
				if driver != "" {
					// Contract tests invoke repository code through os/exec.
					// Linking a project package would bring it into this process.
					for _, imp := range file.Imports {
						path := strings.Trim(imp.Path.Value, `"`)
						first, _, _ := strings.Cut(path, "/")
						if strings.Contains(first, ".") {
							t.Errorf("subprocess contract imports %s in-process", path)
						}
						if path == "os/exec" && imp.Name == nil {
							hasExec = true
						}
					}
				}
				for _, decl := range file.Decls {
					gen, ok := decl.(*ast.GenDecl)
					if driver != "" && ok && gen.Tok == token.VAR {
						t.Errorf("%s: package variable in subprocess contract", fset.Position(gen.Pos()))
					}
					fn, isFunc := decl.(*ast.FuncDecl)
					ast.Inspect(decl, func(node ast.Node) bool {
						if id, ok := node.(*ast.Ident); ok && id.Name == "Parallel" && isFunc && fn.Name.Name == driver {
							parallelSites++
							return true
						}
						if issue := serialConcurrencyIssue(node); issue != "" {
							t.Errorf("%s: %s", fset.Position(node.Pos()), issue)
						}
						return true
					})
				}
			}
			if driver != "" && (parallelSites > 1 || !hasExec) {
				t.Errorf("subprocess contract: %d parallel sites, os/exec imported=%t", parallelSites, hasExec)
			}
		})
	}
}

func serialRaceAllowlist(t *testing.T, script, variable string) []string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(testPackagePlanRoot(t), "scripts/ci", script))
	if err != nil {
		t.Fatal(err)
	}
	match := regexp.MustCompile(`(?m)^` + variable + `='\^\((Test\w+(?:\|Test\w+)*)\)\$'$`).FindStringSubmatch(string(data))
	if match == nil {
		t.Fatalf("%s: expected an anchored alternation of literal test names", variable)
	}
	return strings.Split(match[1], "|")
}

var raceBuildTag = regexp.MustCompile(`^//(?:go:build| *\+build)\s+.*\brace\b`)

func usesRaceBuildTag(file *ast.File) bool {
	for _, group := range file.Comments {
		if group.Pos() > file.Package {
			break
		}
		for _, comment := range group.List {
			if raceBuildTag.MatchString(comment.Text) {
				return true
			}
		}
	}
	return false
}

func serialConcurrencyIssue(node ast.Node) string {
	switch n := node.(type) {
	case *ast.GoStmt:
		return "starts a goroutine"
	case *ast.Ident:
		if n.Name == "Parallel" || n.Name == "WaitGroup" || n.Name == "PrewarmSchemaCache" || strings.Contains(n.Name, "RaceInstrumentation") {
			return "references " + n.Name
		}
	}
	return ""
}

func checkSerialTestConcurrency(t *testing.T, names []string, patterns ...string) {
	t.Helper()
	// Follow references as well as calls: a helper can be passed to t.Run,
	// t.Cleanup, or a package-level function variable. Index both test packages
	// and every platform variant so a build tag cannot hide concurrency.
	fset := token.NewFileSet()
	root := testPackagePlanRoot(t)
	var files []string
	for _, pattern := range patterns {
		matches, err := filepath.Glob(filepath.Join(root, pattern))
		if err != nil || len(matches) == 0 {
			t.Fatalf("resolve %s: %v", pattern, err)
		}
		files = append(files, matches...)
	}
	// Any reachable helper compiled specifically for race or !race can change
	// behavior between partitions, even if its name does not mention race.
	raceFiles := map[string]bool{}
	decls := map[string][]ast.Node{}
	for _, path := range files {
		file, err := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution|parser.ParseComments)
		if err != nil {
			t.Fatal(err)
		}
		if usesRaceBuildTag(file) {
			raceFiles[path] = true
		}
		for _, decl := range file.Decls {
			switch d := decl.(type) {
			case *ast.FuncDecl:
				decls[d.Name.Name] = append(decls[d.Name.Name], d.Body)
			case *ast.GenDecl:
				for _, spec := range d.Specs {
					if v, ok := spec.(*ast.ValueSpec); ok {
						for _, name := range v.Names {
							decls[name.Name] = append(decls[name.Name], v)
						}
					}
				}
			}
		}
	}
	visited := map[string]bool{}
	var check func(name, path string)
	check = func(name, path string) {
		if visited[name] {
			return
		}
		visited[name] = true
		for _, body := range decls[name] {
			position := fset.Position(body.Pos())
			if raceFiles[position.Filename] {
				t.Errorf("%s: %s depends on the race build tag", position, path)
			}
			ast.Inspect(body, func(node ast.Node) bool {
				if issue := serialConcurrencyIssue(node); issue != "" {
					t.Errorf("%s: %s %s", fset.Position(node.Pos()), path, issue)
				}
				if id, ok := node.(*ast.Ident); ok && decls[id.Name] != nil && !visited[id.Name] {
					check(id.Name, path+" -> "+id.Name)
				}
				return true
			})
		}
	}
	for _, name := range names {
		if len(decls[name]) == 0 {
			t.Errorf("missing serial test %s", name)
		}
		check(name, name)
	}
}

func TestCIAppRacePartitionsCoverTopLevelTestsExactlyOnce(t *testing.T) {
	root := testPackagePlanRoot(t)
	packages := strings.Fields(runTestPackagePlan(t, root, "list", "app"))
	if len(packages) != 1 {
		t.Fatalf("app package shard = %v, want exactly one package", packages)
	}

	script := filepath.Join(root, "scripts", "ci", "run-app-race-tests.sh")
	cmd := exec.Command("sh", script, "verify", packages[0])
	cmd.Dir = root
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%s verify %s failed: %v\n%s", script, packages[0], err, output)
	}
	if !strings.Contains(string(output), "top-level tests exactly once") {
		t.Fatalf("verify output = %q, want exact coverage summary", output)
	}
}

// TestCIAppRaceLaneMatrixMatchesHelper pins both workflow matrices to the three
// physical lanes declared by the helper and proves that those lanes contain
// every logical partition exactly once. A stale lane, dropped partition, or
// duplicate assignment must fail rather than silently weakening the race suite.
func TestCIAppRaceLaneMatrixMatchesHelper(t *testing.T) {
	root := testPackagePlanRoot(t)
	script := filepath.Join(root, "scripts", "ci", "run-app-race-tests.sh")
	partitionsOutput := runAppRaceHelper(t, root, script, "list-partitions")
	partitions := strings.Fields(partitionsOutput)
	if len(partitions) == 0 {
		t.Fatalf("list-partitions returned no partitions: %q", partitionsOutput)
	}
	partitionSet := make(map[string]struct{}, len(partitions))
	for _, partition := range partitions {
		partitionSet[partition] = struct{}{}
	}

	lanesOutput := runAppRaceHelper(t, root, script, "list-lanes")
	lanes := strings.Fields(lanesOutput)
	if len(lanes) != 3 {
		t.Fatalf("list-lanes returned %d lanes, want 3: %q", len(lanes), lanesOutput)
	}
	assigned := make(map[string]string, len(partitions))
	for _, lane := range lanes {
		laneOutput := runAppRaceHelper(t, root, script, "list-lane-partitions", lane)
		lanePartitions := strings.Fields(laneOutput)
		if len(lanePartitions) == 0 {
			t.Fatalf("lane %q returned no partitions", lane)
		}
		for _, partition := range lanePartitions {
			if _, ok := partitionSet[partition]; !ok {
				t.Errorf("lane %q contains unknown partition %q", lane, partition)
				continue
			}
			if previous, ok := assigned[partition]; ok {
				t.Errorf("partition %q appears in lanes %q and %q", partition, previous, lane)
				continue
			}
			assigned[partition] = lane
		}
	}
	for _, partition := range partitions {
		if _, ok := assigned[partition]; !ok {
			t.Errorf("partition %q is not assigned to an app race lane", partition)
		}
	}

	workflow, err := os.ReadFile(filepath.Join(root, ".github", "workflows", "ci.yml"))
	if err != nil {
		t.Fatalf("read ci.yml: %v", err)
	}
	admission := string(workflow)

	for _, job := range []struct {
		name      string
		startMark string
		endMark   string
	}{
		{"test-focused", "\n  test-focused:\n", "\n  test-race:\n"},
		{"test-race", "\n  test-race:\n", "\n  test-release-scripts:\n"},
	} {
		start := strings.Index(admission, job.startMark)
		end := strings.Index(admission, job.endMark)
		if start < 0 || end <= start {
			t.Fatalf("ci.yml is missing %s job boundaries", job.name)
		}
		body := admission[start:end]

		var shards []string
		if job.name == "test-focused" {
			const prefix = `shard: ${{ fromJSON(needs.lint.outputs.skills_only == 'true' && '["remaining"]' || '`
			_, rest, ok := strings.Cut(body, prefix)
			matrix, _, closed := strings.Cut(rest, `') }}`)
			if !ok || !closed || json.Unmarshal([]byte(matrix), &shards) != nil {
				t.Fatal("focused matrix must select only remaining for skill docs and a complete default shard list")
			}
		} else {
			for _, line := range strings.Split(body, "\n") {
				if shard, ok := strings.CutPrefix(strings.TrimSpace(line), "- app-"); ok {
					shards = append(shards, "app-"+shard)
				}
			}
		}
		var matrixLanes []string
		for _, shard := range shards {
			if lane, ok := strings.CutPrefix(shard, "app-"); ok {
				matrixLanes = append(matrixLanes, lane)
			}
		}
		slices.Sort(matrixLanes)
		slices.Sort(lanes)
		if !slices.Equal(matrixLanes, lanes) {
			t.Errorf("%s app lanes = %v, want %v", job.name, matrixLanes, lanes)
		}
	}
}

func TestCIAppRaceLaneRunsEachPartitionInFreshGoTestProcess(t *testing.T) {
	root := testPackagePlanRoot(t)
	fakeBin := t.TempDir()
	logPath := filepath.Join(t.TempDir(), "go-test.log")
	fakeGo := filepath.Join(fakeBin, "go")
	const fakeGoScript = `#!/bin/sh
case " $* " in
  *" -list "*)
    printf '%s\n' \
      TestAgentSchema \
      TestAlpha \
      TestCrossPlatformCoverageApple \
      TestCrossPlatformCoverageMail \
      TestCrossPlatformCoveragePolicy \
      TestCrossPlatformCoverageSheet \
      TestCreate \
      TestDownload \
      TestSend
    exit 0
    ;;
esac
printf '%s\n' "$*" >> "$FAKE_GO_LOG"
`
	if err := os.WriteFile(fakeGo, []byte(fakeGoScript), 0o755); err != nil {
		t.Fatalf("write fake go: %v", err)
	}

	script := filepath.Join(root, "scripts", "ci", "run-app-race-tests.sh")
	cmd := exec.Command("sh", script, "run-lane", "./internal/app", "lane-2")
	cmd.Dir = root
	cmd.Env = append(os.Environ(),
		"PATH="+fakeBin+string(os.PathListSeparator)+os.Getenv("PATH"),
		"FAKE_GO_LOG="+logPath,
		"TMPDIR="+t.TempDir(),
	)
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("run lane-2 failed: %v\n%s", err, output)
	}
	for _, partition := range []string{"race partition c-p-r", "race partition c-m-o", "no-race partition schema"} {
		want := "running internal/app " + partition
		if !strings.Contains(string(output), want) {
			t.Errorf("run-lane output missing %q:\n%s", want, output)
		}
	}

	invocations, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("read fake go invocation log: %v", err)
	}
	lines := strings.FieldsFunc(strings.TrimSpace(string(invocations)), func(r rune) bool { return r == '\n' })
	if len(lines) != 3 {
		t.Fatalf("lane-2 launched %d go test processes, want 3:\n%s", len(lines), invocations)
	}
}

func runAppRaceHelper(t *testing.T, root, script string, args ...string) string {
	t.Helper()
	cmd := exec.Command("sh", append([]string{script}, args...)...)
	cmd.Dir = root
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%s %s failed: %v\n%s", script, strings.Join(args, " "), err, output)
	}
	return string(output)
}

func TestCIMergeCoverageProfilesUnionsDuplicateBlocks(t *testing.T) {
	root := testPackagePlanRoot(t)
	workdir := t.TempDir()
	first := filepath.Join(workdir, "first.txt")
	second := filepath.Join(workdir, "second.txt")
	output := filepath.Join(workdir, "merged.txt")

	const blockA = "example.com/project/a.go:10.2,12.3 2"
	const blockB = "example.com/project/b.go:20.1,20.8 1"
	if err := os.WriteFile(first, []byte("mode: atomic\n"+blockA+" 0\n"+blockB+" 3\n"), 0o600); err != nil {
		t.Fatalf("write first coverage profile: %v", err)
	}
	if err := os.WriteFile(second, []byte("mode: atomic\n"+blockA+" 7\n"+blockB+" 1\n"), 0o600); err != nil {
		t.Fatalf("write second coverage profile: %v", err)
	}

	script := filepath.Join(root, "scripts", "ci", "merge-coverage-profiles.sh")
	cmd := exec.Command("sh", script, output, first, second)
	cmd.Dir = root
	cmd.Env = append(os.Environ(), "TMPDIR="+t.TempDir())
	combined, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("merge coverage profiles failed: %v\n%s", err, combined)
	}
	merged, err := os.ReadFile(output)
	if err != nil {
		t.Fatalf("read merged coverage profile: %v", err)
	}
	want := "mode: atomic\n" + blockA + " 7\n" + blockB + " 3\n"
	if string(merged) != want {
		t.Fatalf("merged profile = %q, want %q", merged, want)
	}
}

func TestCIFullCoverageRunnerKeepsOneJobAndPartitionsApp(t *testing.T) {
	root := testPackagePlanRoot(t)
	data, err := os.ReadFile(filepath.Join(root, "scripts", "ci", "run-full-coverage.sh"))
	if err != nil {
		t.Fatalf("read full coverage runner: %v", err)
	}
	script := string(data)
	for _, want := range []string{
		"for shard in app cli generators helpers remaining; do",
		`"$TOOLS_ROOT/scripts/ci/run-coverage-shard.sh" run "$shard" "$profile"`,
		`"$TOOLS_ROOT/scripts/ci/merge-coverage-profiles.sh"`,
	} {
		if !strings.Contains(script, want) {
			t.Errorf("full coverage runner missing %q", want)
		}
	}
	for _, forbidden := range []string{"xargs -P", "parallel "} {
		if strings.Contains(script, forbidden) {
			t.Errorf("full coverage runner unexpectedly adds in-job fan-out %q", forbidden)
		}
	}
}

func TestCICoverageShardRunnerBoundsPackageParallelism(t *testing.T) {
	root := testPackagePlanRoot(t)
	data, err := os.ReadFile(filepath.Join(root, "scripts", "ci", "run-coverage-shard.sh"))
	if err != nil {
		t.Fatalf("read coverage shard runner: %v", err)
	}
	script := string(data)
	for _, want := range []string{
		"package_parallelism=1",
		`if [ "$shard" = remaining ]; then`,
		"package_parallelism=2",
		`go test -count=1 -p "$package_parallelism"`,
	} {
		if !strings.Contains(script, want) {
			t.Errorf("coverage shard runner missing bounded parallelism contract %q", want)
		}
	}
}

func TestCICoverageShardsOwnEveryAppPartitionExactlyOnce(t *testing.T) {
	root := testPackagePlanRoot(t)
	appScript := filepath.Join(root, "scripts", "ci", "run-app-race-tests.sh")
	list := exec.Command("sh", appScript, "list-partitions")
	list.Dir = root
	output, err := list.CombinedOutput()
	if err != nil {
		t.Fatalf("list app partitions failed: %v\n%s", err, output)
	}
	want := strings.Fields(string(output))
	if len(want) == 0 {
		t.Fatal("app partition list is empty")
	}

	shardScript := filepath.Join(root, "scripts", "ci", "run-coverage-shard.sh")
	counts := map[string]int{}
	for _, shard := range []string{"app", "cli", "generators", "helpers", "remaining"} {
		cmd := exec.Command("sh", shardScript, "list-app-partitions", shard)
		cmd.Dir = root
		shardOutput, runErr := cmd.CombinedOutput()
		if runErr != nil {
			t.Fatalf("list app partitions for %s failed: %v\n%s", shard, runErr, shardOutput)
		}
		for _, partition := range strings.Fields(string(shardOutput)) {
			counts[partition]++
		}
	}

	wanted := map[string]bool{}
	for _, partition := range want {
		wanted[partition] = true
		if counts[partition] != 1 {
			t.Errorf("app partition %q assigned %d times, want exactly once", partition, counts[partition])
		}
	}
	for partition := range counts {
		if !wanted[partition] {
			t.Errorf("coverage shard owns unknown app partition %q", partition)
		}
	}
}

func TestCICoverageShardRunnerScopedModeExcludesTestSuitesAndBalancesAppPartitions(t *testing.T) {
	root := testPackagePlanRoot(t)
	repo := newShardChangedPackagesRepository(t)
	// Populate minimal top-level tests covering all nine app partitions so
	// run-app-race-tests.sh can discover and execute every partition.
	writeChangedTestPackagesFixture(t, repo, "internal/app/app_test.go", `package app

import "testing"

func TestAgentSchema(t *testing.T)                 { _ = Value() }
func TestAlpha(t *testing.T)                       { _ = Value() }
func TestCrossPlatformCoverageApple(t *testing.T)  { _ = Value() }
func TestCrossPlatformCoverageMail(t *testing.T)   { _ = Value() }
func TestCrossPlatformCoveragePolicy(t *testing.T) { _ = Value() }
func TestCrossPlatformCoverageSheet(t *testing.T)  { _ = Value() }
func TestCreate(t *testing.T)                      { _ = Value() }
func TestDownload(t *testing.T)                    { _ = Value() }
func TestSend(t *testing.T)                        { _ = Value() }
`)
	writeChangedTestPackagesFixture(t, repo, "internal/helpers/helpers_test.go", `package helpers

import "testing"

func TestValue(t *testing.T) { _ = Value() }
`)
	writeChangedTestPackagesFixture(t, repo, "pkg/extra/extra_test.go", `package extra

import "testing"

func TestValue(t *testing.T) { _ = Value() }
`)
	writeChangedTestPackagesFixture(t, repo, "test/scripts/scripts_test.go", `package scripts

import "testing"

func TestMustNotRunInScopedCoverage(t *testing.T) {
	t.Fatal("test/scripts must not execute during scoped coverage")
}
`)
	writeChangedTestPackagesFixture(t, repo, "test/smoke/smoke_test.go", `package smoke

import "testing"

func TestMustNotRunInScopedCoverage(t *testing.T) {
	t.Fatal("test/smoke must not execute during scoped coverage")
}
`)
	baseRef := commitChangedTestPackagesFixture(t, repo, "initial fixture")

	shards := []string{"app", "cli", "generators", "helpers", "remaining"}
	shardRunner := filepath.Join(root, "scripts", "ci", "run-coverage-shard.sh")

	t.Run("core change runs all five shards with coverpkg and skips test suites", func(t *testing.T) {
		writeChangedTestPackagesFixture(t, repo, "core/core.go", `package core

func Value() string {
	return "changed core"
}
`)
		headRef := commitChangedTestPackagesFixture(t, repo, "change core")
		outDir := t.TempDir()
		var profiles []string
		for _, shard := range shards {
			profile := filepath.Join(outDir, "coverage-scoped-shard-"+shard+".txt")
			cmd := exec.Command("sh", shardRunner, "run-scoped", shard, baseRef, headRef, profile)
			cmd.Dir = root
			cmd.Env = append(os.Environ(), "DWS_COVERAGE_ROOT="+repo, "TMPDIR="+t.TempDir())
			if output, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("run-scoped %s failed: %v\n%s", shard, err, output)
			}
			profiles = append(profiles, profile)
		}
		merged := filepath.Join(outDir, "merged.txt")
		mergeCmd := exec.Command("sh", append([]string{filepath.Join(root, "scripts", "ci", "merge-coverage-profiles.sh"), merged}, profiles...)...)
		mergeCmd.Dir = root
		if output, err := mergeCmd.CombinedOutput(); err != nil {
			t.Fatalf("merge scoped profiles failed: %v\n%s", err, output)
		}
		data, err := os.ReadFile(merged)
		if err != nil {
			t.Fatalf("read merged scoped profile: %v", err)
		}
		if !strings.Contains(string(data), "example.com/shardfixture/core/core.go:") {
			t.Fatalf("merged scoped profile missing core.go coverage:\n%s", data)
		}
	})

	t.Run("helpers-only change skips unaffected shards and app partitions", func(t *testing.T) {
		prevRef := strings.TrimSpace(runChangedTestPackagesCommand(t, repo, "git", "rev-parse", "HEAD"))
		writeChangedTestPackagesFixture(t, repo, "internal/helpers/helpers.go", `package helpers

import "example.com/shardfixture/core"

func Value() string {
	return core.Value() + " helpers only"
}
`)
		headRef := commitChangedTestPackagesFixture(t, repo, "change helpers only")
		outDir := t.TempDir()
		for _, shard := range shards {
			profile := filepath.Join(outDir, "coverage-scoped-shard-"+shard+".txt")
			cmd := exec.Command("sh", shardRunner, "run-scoped", shard, prevRef, headRef, profile)
			cmd.Dir = root
			cmd.Env = append(os.Environ(), "DWS_COVERAGE_ROOT="+repo, "TMPDIR="+t.TempDir())
			if output, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("run-scoped %s failed: %v\n%s", shard, err, output)
			}
			data, err := os.ReadFile(profile)
			if err != nil {
				t.Fatalf("read %s profile: %v", shard, err)
			}
			if shard == "helpers" {
				if !strings.Contains(string(data), "example.com/shardfixture/internal/helpers/helpers.go:") {
					t.Fatalf("helpers shard missing helpers.go coverage:\n%s", data)
				}
			} else if string(data) != "mode: atomic\n" {
				t.Fatalf("unaffected shard %s produced unexpected profile:\n%s", shard, data)
			}
		}
	})

	t.Run("test-only change produces empty atomic profiles across all shards", func(t *testing.T) {
		prevRef := strings.TrimSpace(runChangedTestPackagesCommand(t, repo, "git", "rev-parse", "HEAD"))
		writeChangedTestPackagesFixture(t, repo, "test/scripts/scripts.go", `package scripts

import "example.com/shardfixture/core"

func Value() string {
	return core.Value() + " test-only"
}
`)
		headRef := commitChangedTestPackagesFixture(t, repo, "change test/scripts only")
		outDir := t.TempDir()
		for _, shard := range shards {
			profile := filepath.Join(outDir, "coverage-scoped-shard-"+shard+".txt")
			cmd := exec.Command("sh", shardRunner, "run-scoped", shard, prevRef, headRef, profile)
			cmd.Dir = root
			cmd.Env = append(os.Environ(), "DWS_COVERAGE_ROOT="+repo, "TMPDIR="+t.TempDir())
			if output, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("run-scoped %s failed: %v\n%s", shard, err, output)
			}
			data, err := os.ReadFile(profile)
			if err != nil {
				t.Fatalf("read %s profile: %v", shard, err)
			}
			if string(data) != "mode: atomic\n" {
				t.Fatalf("test-only shard %s produced unexpected profile:\n%s", shard, data)
			}
		}
	})

	t.Run("planning failure fails closed instead of emitting an empty profile", func(t *testing.T) {
		prevRef := strings.TrimSpace(runChangedTestPackagesCommand(t, repo, "git", "rev-parse", "HEAD"))
		writeChangedTestPackagesFixture(t, repo, "core/core.go", `package core

func Value() string {
	return "changed core before planner failure"
}
`)
		headRef := commitChangedTestPackagesFixture(t, repo, "change core for fail-closed test")

		// Wrap real go so `go list -deps -test ...` fails during changed-test-packages.sh list,
		// and `go list ./internal/app/...` fails during test-packages.sh list-scoped-coverage.
		realGo, err := exec.LookPath("go")
		if err != nil {
			t.Fatalf("resolve go binary: %v", err)
		}
		for _, tc := range []struct {
			name      string
			shard     string
			failMatch string
		}{
			{name: "impacted dependency planning failure", shard: "remaining", failMatch: "list -deps -test"},
			{name: "shard scope planning failure", shard: "cli", failMatch: "list ./internal/cli/..."},
			{name: "app scope planning failure", shard: "app", failMatch: "list ./internal/app/..."},
		} {
			t.Run(tc.name, func(t *testing.T) {
				fakeBin := t.TempDir()
				fakeGo := filepath.Join(fakeBin, "go")
				script := fmt.Sprintf(`#!/bin/sh
case "$*" in
  *%q*)
    printf 'injected planner failure: %%s\n' "$*" >&2
    exit 42
    ;;
esac
exec %q "$@"
`, tc.failMatch, realGo)
				if err := os.WriteFile(fakeGo, []byte(script), 0o755); err != nil {
					t.Fatalf("write fake go wrapper: %v", err)
				}
				profile := filepath.Join(t.TempDir(), "should-not-exist.txt")
				cmd := exec.Command("sh", shardRunner, "run-scoped", tc.shard, prevRef, headRef, profile)
				cmd.Dir = root
				cmd.Env = append(os.Environ(),
					"PATH="+fakeBin+string(os.PathListSeparator)+os.Getenv("PATH"),
					"DWS_COVERAGE_ROOT="+repo,
					"TMPDIR="+t.TempDir(),
				)
				output, runErr := cmd.CombinedOutput()
				if runErr == nil {
					t.Fatalf("run-scoped %s unexpectedly succeeded despite %s:\n%s", tc.shard, tc.name, output)
				}
				if !strings.Contains(string(output), "injected planner failure") {
					t.Fatalf("run-scoped %s failure output = %q, want injected planner failure", tc.shard, output)
				}
				if _, statErr := os.Stat(profile); !os.IsNotExist(statErr) {
					t.Fatalf("failed run-scoped %s unexpectedly emitted profile %s", tc.shard, profile)
				}
			})
		}
	})
}

func TestCITestPackagePlanFailsClosedWhenGoListFails(t *testing.T) {
	root := testPackagePlanRoot(t)
	fakeBin := t.TempDir()
	fakeGo := filepath.Join(fakeBin, "go")
	err := os.WriteFile(fakeGo, []byte(`#!/bin/sh
if [ "$1" = "list" ] && [ "$2" = "-m" ]; then
  printf '%s\n' 'github.com/DingTalk-Real-AI/dingtalk-workspace-cli'
  exit 0
fi
printf '%s\n' 'injected go list failure' >&2
exit 42
`), 0o755)
	if err != nil {
		t.Fatalf("write fake go: %v", err)
	}

	script := filepath.Join(root, "scripts", "ci", "test-packages.sh")
	for _, args := range [][]string{{"list", "remaining"}, {"verify"}} {
		cmd := exec.Command("sh", append([]string{script}, args...)...)
		cmd.Dir = root
		cmd.Env = []string{
			"PATH=" + fakeBin + string(os.PathListSeparator) + os.Getenv("PATH"),
			"TMPDIR=" + t.TempDir(),
		}
		output, runErr := cmd.CombinedOutput()
		if runErr == nil {
			t.Fatalf("%s unexpectedly succeeded with failing go list:\n%s", strings.Join(args, " "), output)
		}
		if !strings.Contains(string(output), "injected go list failure") {
			t.Fatalf("%s failure output = %q, want injected failure", strings.Join(args, " "), output)
		}
	}
}

func testPackagePlanRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatalf("resolve repository root: %v", err)
	}
	return root
}

func runTestPackagePlan(t *testing.T, root string, args ...string) string {
	t.Helper()
	script := filepath.Join(root, "scripts", "ci", "test-packages.sh")
	cmd := exec.Command("sh", append([]string{script}, args...)...)
	cmd.Dir = root
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%s %s failed: %v\n%s", script, strings.Join(args, " "), err, output)
	}
	return string(output)
}

func containsPackageSuffix(packages []string, suffix string) bool {
	for _, packagePath := range packages {
		if strings.HasSuffix(packagePath, suffix) {
			return true
		}
	}
	return false
}
