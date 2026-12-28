package scripts_test

import (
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

	"gopkg.in/yaml.v3"
)

// TestMacOSNativeJobKeepsDarwinGatedAppTestsReachable couples the macOS test
// job's -run pattern to the set of darwin-gated tests in internal/app.
//
// The Ubuntu race shard runs the whole package but skips anything gated on
// runtime.GOOS != "darwin", and the platform coverage gate only runs
// ^(TestAllShortcuts|TestCrossPlatformCoverage). That makes the macOS job the
// only place a darwin-gated internal/app test can execute, so narrowing its
// -run pattern can silently orphan one — which is exactly what happened in
// #857 before review caught it.
func TestMacOSNativeJobKeepsDarwinGatedAppTestsReachable(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatalf("Abs(repo root) error = %v", err)
	}

	pattern := macOSAppRunPattern(t, root)
	matcher, err := regexp.Compile(pattern)
	if err != nil {
		t.Fatalf("Compile(macOS -run pattern %q) error = %v", pattern, err)
	}

	gated := darwinGatedTestNames(t, filepath.Join(root, "internal", "app"))
	if len(gated) == 0 {
		t.Fatal("found no darwin-gated tests in internal/app; the scanner is broken or the gate style changed")
	}

	for _, name := range gated {
		if !matcher.MatchString(name) {
			t.Errorf(
				"darwin-gated test %s is unreachable in CI: the Ubuntu shard skips it on Linux and the macOS -run pattern %q does not select it",
				name,
				pattern,
			)
		}
	}
}

// macOSAppRunPattern extracts the -run pattern the macOS job applies to
// ./internal/app from the CI workflow.
func macOSAppRunPattern(t *testing.T, root string) string {
	t.Helper()

	data, err := os.ReadFile(filepath.Join(root, ".github", "workflows", "ci.yml"))
	if err != nil {
		t.Fatalf("ReadFile(ci.yml) error = %v", err)
	}
	workflow := string(data)

	start := strings.Index(workflow, "\n  macos-native:\n")
	end := strings.Index(workflow, "\n  test-windows:\n")
	if start < 0 || end <= start {
		t.Fatal("ci.yml missing macOS native job boundaries")
	}

	matches := regexp.MustCompile(`\./internal/app -run '([^']+)'`).FindAllStringSubmatch(workflow[start:end], -1)
	if len(matches) != 1 {
		t.Fatalf("macOS test job ./internal/app -run invocation count = %d, want exactly 1", len(matches))
	}
	return matches[0][1]
}

// darwinGatedTestNames returns every Test function in dir whose body gates on
// runtime.GOOS != "darwin".
func darwinGatedTestNames(t *testing.T, dir string) []string {
	t.Helper()

	entries, err := filepath.Glob(filepath.Join(dir, "*_test.go"))
	if err != nil {
		t.Fatalf("Glob(%s) error = %v", dir, err)
	}

	var names []string
	fset := token.NewFileSet()
	for _, entry := range entries {
		file, parseErr := parser.ParseFile(fset, entry, nil, parser.SkipObjectResolution)
		if parseErr != nil {
			t.Fatalf("ParseFile(%s) error = %v", entry, parseErr)
		}
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Body == nil || !strings.HasPrefix(fn.Name.Name, "Test") {
				continue
			}
			if gatesOnNonDarwin(fn.Body) {
				names = append(names, fn.Name.Name)
			}
		}
	}
	return names
}

// gatesOnNonDarwin reports whether body contains a `runtime.GOOS != "darwin"`
// comparison, the idiom this repo uses to skip a test off macOS.
func gatesOnNonDarwin(body *ast.BlockStmt) bool {
	found := false
	ast.Inspect(body, func(node ast.Node) bool {
		if found {
			return false
		}
		binary, ok := node.(*ast.BinaryExpr)
		if !ok || binary.Op != token.NEQ {
			return true
		}
		if !isRuntimeGOOS(binary.X) {
			return true
		}
		literal, ok := binary.Y.(*ast.BasicLit)
		if !ok || literal.Kind != token.STRING {
			return true
		}
		if literal.Value == `"darwin"` {
			found = true
			return false
		}
		return true
	})
	return found
}

// isRuntimeGOOS reports whether expr is the selector runtime.GOOS.
func isRuntimeGOOS(expr ast.Expr) bool {
	selector, ok := expr.(*ast.SelectorExpr)
	if !ok || selector.Sel.Name != "GOOS" {
		return false
	}
	ident, ok := selector.X.(*ast.Ident)
	return ok && ident.Name == "runtime"
}

type ciWorkflowContract struct {
	Jobs map[string]ciWorkflowJob `yaml:"jobs"`
}

type ciWorkflowJob struct {
	Name    string            `yaml:"name"`
	Needs   any               `yaml:"needs"`
	If      string            `yaml:"if"`
	RunsOn  string            `yaml:"runs-on"`
	Timeout int               `yaml:"timeout-minutes"`
	Outputs map[string]string `yaml:"outputs"`
	Steps   []ciWorkflowStep  `yaml:"steps"`
}

type ciWorkflowStep struct {
	ID   string            `yaml:"id"`
	Name string            `yaml:"name"`
	If   string            `yaml:"if"`
	Uses string            `yaml:"uses"`
	With map[string]string `yaml:"with"`
	Env  map[string]string `yaml:"env"`
	Run  string            `yaml:"run"`
}

func parseCIWorkflowContract(t *testing.T) ciWorkflowContract {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatalf("Abs(repo root) error = %v", err)
	}
	data, err := os.ReadFile(filepath.Join(root, ".github", "workflows", "ci.yml"))
	if err != nil {
		t.Fatalf("ReadFile(ci.yml) error = %v", err)
	}
	var workflow ciWorkflowContract
	if err := yaml.Unmarshal(data, &workflow); err != nil {
		t.Fatalf("Unmarshal(ci.yml) error = %v", err)
	}
	return workflow
}

func ciJobStep(t *testing.T, job ciWorkflowJob, match func(ciWorkflowStep) bool, label string) (int, ciWorkflowStep) {
	t.Helper()
	for idx, step := range job.Steps {
		if match(step) {
			return idx, step
		}
	}
	t.Fatalf("job %q missing step %s", job.Name, label)
	return -1, ciWorkflowStep{}
}

// TestMacOSConsolidatedJobContract pins the single-runner macOS job layout:
// only one macos-latest job exists in CI, it runs tests and coverage serially
// behind a single checkout and Go setup, preserves independent stage gating,
// keeps the coverage-darwin artifact contract, and wires Test, Coverage, and
// fail-fast directly to that single job.
func TestMacOSConsolidatedJobContract(t *testing.T) {
	t.Parallel()
	workflow := parseCIWorkflowContract(t)

	var macOSJobs []string
	for jobID, job := range workflow.Jobs {
		if job.RunsOn == "macos-latest" {
			macOSJobs = append(macOSJobs, jobID)
		}
	}
	if !slices.Equal(macOSJobs, []string{"macos-native"}) {
		t.Fatalf("macos-latest jobs = %v, want exactly [macos-native]", macOSJobs)
	}

	for _, retired := range []string{
		"test-darwin",
		"coverage-darwin",
		"fail-fast-test-darwin",
		"fail-fast-coverage-darwin",
	} {
		if _, exists := workflow.Jobs[retired]; exists {
			t.Errorf("retired macOS job %q must not exist after consolidation", retired)
		}
	}

	job, ok := workflow.Jobs["macos-native"]
	if !ok {
		t.Fatal("ci.yml missing macos-native job")
	}
	if job.Name != "macOS (tests & coverage)" {
		t.Errorf("macos-native name = %q, want %q", job.Name, "macOS (tests & coverage)")
	}
	if job.Timeout != 30 {
		t.Errorf("macos-native timeout-minutes = %d, want 30", job.Timeout)
	}
	if needs := failFastNeeds(job.Needs); !slices.Equal(needs, []string{"lint"}) {
		t.Errorf("macos-native needs = %v, want [lint]", needs)
	}
	const wantJobIf = "${{ needs.lint.outputs.changelog_only != 'true' && needs.lint.outputs.docs_only != 'true' && needs.lint.outputs.admitted_merge != 'true' && (needs.lint.outputs.full_suite == 'true' || needs.lint.outputs.platform_sensitive == 'true') }}"
	if job.If != wantJobIf {
		t.Errorf("macos-native if = %q, want %q", job.If, wantJobIf)
	}
	if job.Outputs["test_result"] != "${{ steps.stage-results.outputs.test_result }}" {
		t.Errorf("macos-native outputs.test_result = %q", job.Outputs["test_result"])
	}
	if job.Outputs["coverage_result"] != "${{ steps.stage-results.outputs.coverage_result }}" {
		t.Errorf("macos-native outputs.coverage_result = %q", job.Outputs["coverage_result"])
	}

	var checkoutCount, setupGoCount int
	for _, step := range job.Steps {
		if step.Uses == "actions/checkout@v4" {
			checkoutCount++
		}
		if step.Uses == "actions/setup-go@v5" {
			setupGoCount++
		}
	}
	if checkoutCount != 1 {
		t.Errorf("macos-native checkout count = %d, want 1", checkoutCount)
	}
	if setupGoCount != 1 {
		t.Errorf("macos-native setup-go count = %d, want 1", setupGoCount)
	}

	checkoutIdx, checkoutStep := ciJobStep(t, job, func(s ciWorkflowStep) bool { return s.ID == "checkout" }, "id=checkout")
	if checkoutStep.With["fetch-depth"] != "${{ needs.lint.outputs.platform_sensitive == 'true' && '0' || '1' }}" {
		t.Errorf("macos-native checkout fetch-depth = %q, want conditional 0/1 string expression", checkoutStep.With["fetch-depth"])
	}
	setupGoIdx, _ := ciJobStep(t, job, func(s ciWorkflowStep) bool { return s.ID == "setup-go" }, "id=setup-go")
	testAuthIdx, testAuthStep := ciJobStep(t, job, func(s ciWorkflowStep) bool { return s.ID == "test-auth" }, "id=test-auth")
	testAppIdx, testAppStep := ciJobStep(t, job, func(s ciWorkflowStep) bool { return s.ID == "test-app" }, "id=test-app")
	covBaseIdx, covBaseStep := ciJobStep(t, job, func(s ciWorkflowStep) bool { return s.ID == "coverage-base" }, "id=coverage-base")
	covGateIdx, covGateStep := ciJobStep(t, job, func(s ciWorkflowStep) bool { return s.ID == "coverage-gate" }, "id=coverage-gate")
	covUploadIdx, covUploadStep := ciJobStep(t, job, func(s ciWorkflowStep) bool { return s.ID == "coverage-upload" }, "id=coverage-upload")
	stageIdx, stageStep := ciJobStep(t, job, func(s ciWorkflowStep) bool { return s.ID == "stage-results" }, "id=stage-results")

	if !(checkoutIdx < setupGoIdx && setupGoIdx < testAuthIdx && testAuthIdx < testAppIdx &&
		testAppIdx < covBaseIdx && covBaseIdx < covGateIdx && covGateIdx < covUploadIdx && covUploadIdx < stageIdx) {
		t.Errorf("macos-native step order is not strictly serial checkout -> setup-go -> tests -> coverage -> stage-results")
	}

	for _, step := range []ciWorkflowStep{testAuthStep, testAppStep} {
		if step.If != "needs.lint.outputs.full_suite == 'true'" {
			t.Errorf("test stage step %q if = %q, want full_suite gate", step.ID, step.If)
		}
	}
	for _, step := range []ciWorkflowStep{covBaseStep, covGateStep, covUploadStep} {
		if step.If != "needs.lint.outputs.platform_sensitive == 'true'" {
			t.Errorf("coverage stage step %q if = %q, want platform_sensitive gate", step.ID, step.If)
		}
	}
	for _, want := range []string{
		`git checkout --detach "$PR_HEAD_SHA"`,
		`test "$(git rev-parse 'HEAD^{commit}')" = "$PR_HEAD_SHA"`,
		`git merge-base "$PR_HEAD_SHA" "$PR_BASE_SHA"`,
	} {
		if !strings.Contains(covBaseStep.Run, want) {
			t.Errorf("coverage-base step missing %q", want)
		}
	}
	if covGateStep.Env["COVERAGE_PLATFORM_TIMEOUT"] != "15m" {
		t.Errorf("coverage-gate COVERAGE_PLATFORM_TIMEOUT = %q, want 15m", covGateStep.Env["COVERAGE_PLATFORM_TIMEOUT"])
	}
	if !strings.Contains(covGateStep.Run, `make coverage-gate-platform BASE_REF="$COVERAGE_BASE_REF" PROFILE=coverage-darwin.txt`) {
		t.Errorf("coverage-gate step missing platform coverage command: %q", covGateStep.Run)
	}
	if covUploadStep.Uses != "actions/upload-artifact@v4" ||
		covUploadStep.With["name"] != "coverage-darwin" ||
		covUploadStep.With["path"] != "coverage-darwin.txt" {
		t.Errorf("coverage-upload artifact contract changed: uses=%q with=%v", covUploadStep.Uses, covUploadStep.With)
	}
	if stageStep.If != "always()" {
		t.Errorf("stage-results if = %q, want always()", stageStep.If)
	}

	testJob := workflow.Jobs["test"]
	testNeeds := failFastNeeds(testJob.Needs)
	if !slices.Contains(testNeeds, "macos-native") || slices.Contains(testNeeds, "test-darwin") {
		t.Errorf("test aggregate needs = %v, want macos-native without test-darwin", testNeeds)
	}
	_, verifyTestStep := ciJobStep(t, testJob, func(s ciWorkflowStep) bool { return s.Name == "Verify test shards" }, "Verify test shards")
	if verifyTestStep.Env["DARWIN_JOB_RESULT"] != "${{ needs.macos-native.result }}" {
		t.Errorf("Test aggregate DARWIN_JOB_RESULT = %q", verifyTestStep.Env["DARWIN_JOB_RESULT"])
	}
	if verifyTestStep.Env["DARWIN_STAGE_RESULT"] != "${{ needs.macos-native.outputs.test_result }}" {
		t.Errorf("Test aggregate DARWIN_STAGE_RESULT = %q", verifyTestStep.Env["DARWIN_STAGE_RESULT"])
	}

	coverageJob := workflow.Jobs["coverage"]
	coverageNeeds := failFastNeeds(coverageJob.Needs)
	if !slices.Contains(coverageNeeds, "macos-native") || slices.Contains(coverageNeeds, "coverage-darwin") {
		t.Errorf("coverage aggregate needs = %v, want macos-native without coverage-darwin", coverageNeeds)
	}
	_, verifyCovStep := ciJobStep(t, coverageJob, func(s ciWorkflowStep) bool { return s.Name == "Verify coverage profile jobs" }, "Verify coverage profile jobs")
	if verifyCovStep.Env["DARWIN_JOB_RESULT"] != "${{ needs.macos-native.result }}" {
		t.Errorf("Coverage aggregate DARWIN_JOB_RESULT = %q", verifyCovStep.Env["DARWIN_JOB_RESULT"])
	}
	if verifyCovStep.Env["DARWIN_STAGE_RESULT"] != "${{ needs.macos-native.outputs.coverage_result }}" {
		t.Errorf("Coverage aggregate DARWIN_STAGE_RESULT = %q", verifyCovStep.Env["DARWIN_STAGE_RESULT"])
	}

	failFastJob, ok := workflow.Jobs["fail-fast-macos-native"]
	if !ok {
		t.Fatal("ci.yml missing fail-fast-macos-native tripwire")
	}
	if failFastJob.Name != "Fail fast (macOS)" {
		t.Errorf("fail-fast-macos-native name = %q, want %q", failFastJob.Name, "Fail fast (macOS)")
	}
	if needs := failFastNeeds(failFastJob.Needs); !slices.Equal(needs, []string{"lint", "macos-native"}) {
		t.Errorf("fail-fast-macos-native needs = %v, want [lint macos-native]", needs)
	}
}

// TestMacOSConsolidatedStageTruthTable executes the live shell logic extracted
// from ci.yml's stage-results, Test aggregate, and Coverage aggregate steps
// across the complete matrix of stage switches, job outcomes, partial failures,
// runner queue cancellations (empty outputs), and missing-output regressions.
func TestMacOSConsolidatedStageTruthTable(t *testing.T) {
	t.Parallel()
	workflow := parseCIWorkflowContract(t)

	_, stageStep := ciJobStep(t, workflow.Jobs["macos-native"], func(s ciWorkflowStep) bool { return s.ID == "stage-results" }, "stage-results")
	_, verifyTestStep := ciJobStep(t, workflow.Jobs["test"], func(s ciWorkflowStep) bool { return s.Name == "Verify test shards" }, "Verify test shards")
	_, verifyCovStep := ciJobStep(t, workflow.Jobs["coverage"], func(s ciWorkflowStep) bool { return s.Name == "Verify coverage profile jobs" }, "Verify coverage profile jobs")

	runStageScript := func(t *testing.T, env map[string]string) (string, string) {
		t.Helper()
		outFile := filepath.Join(t.TempDir(), "github-output.txt")
		cmd := exec.Command("sh", "-c", stageStep.Run)
		cmd.Env = append(os.Environ(), "GITHUB_OUTPUT="+outFile)
		for k, v := range env {
			cmd.Env = append(cmd.Env, k+"="+v)
		}
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("stage-results script failed: %v\noutput:\n%s", err, out)
		}
		data, err := os.ReadFile(outFile)
		if err != nil {
			t.Fatalf("ReadFile(GITHUB_OUTPUT) error = %v", err)
		}
		outputs := make(map[string]string)
		for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
			if k, v, ok := strings.Cut(line, "="); ok {
				outputs[k] = v
			}
		}
		return outputs["test_result"], outputs["coverage_result"]
	}

	runGateScript := func(script string, env map[string]string) (bool, string) {
		cmd := exec.Command("sh", "-c", script)
		cmd.Env = append([]string{}, os.Environ()...)
		for k, v := range env {
			cmd.Env = append(cmd.Env, k+"="+v)
		}
		out, err := cmd.CombinedOutput()
		return err == nil, string(out)
	}

	type stageOutcomes struct {
		checkout       string
		setupGo        string
		testAuth       string
		testApp        string
		coverageBase   string
		coverageGate   string
		coverageUpload string
	}

	cases := []struct {
		name              string
		eventName         string
		changelogOnly     bool
		docsOnly          bool
		skillsOnly        bool
		admittedMerge     bool
		fullSuite         bool
		platformSensitive bool
		jobResult         string
		runStageResults   bool
		outcomes          stageOutcomes
		overrideTestOut   string
		overrideCovOut    string
		wantTestOut       string
		wantCovOut        string
		wantTestAggregate bool
		wantCovAggregate  bool
		wantTestSubstring string
		wantCovSubstring  string
	}{
		{
			name:              "changelog-only skips macos-native",
			eventName:         "pull_request",
			changelogOnly:     true,
			jobResult:         "skipped",
			wantTestAggregate: true,
			wantCovAggregate:  true,
			wantTestSubstring: "macOS native: skipped",
			wantCovSubstring:  "macOS native: skipped (expected skipped)",
		},
		{
			name:              "docs-only skips macos-native",
			eventName:         "pull_request",
			docsOnly:          true,
			jobResult:         "skipped",
			wantTestAggregate: true,
			wantCovAggregate:  true,
			wantTestSubstring: "macOS native: skipped",
			wantCovSubstring:  "macOS native: skipped (expected skipped)",
		},
		{
			name:              "admitted-merge push skips macos-native",
			eventName:         "push",
			admittedMerge:     true,
			jobResult:         "skipped",
			wantTestAggregate: true,
			wantCovAggregate:  true,
			wantTestSubstring: "macOS native: skipped",
			wantCovSubstring:  "macOS native: skipped (expected skipped)",
		},
		{
			name:              "skills-only PR skips macos-native",
			eventName:         "pull_request",
			skillsOnly:        true,
			jobResult:         "skipped",
			wantTestAggregate: true,
			wantCovAggregate:  true,
			wantTestSubstring: "macOS native: skipped",
			wantCovSubstring:  "macOS native: skipped (expected skipped)",
		},
		{
			name:              "focused PR skips macos-native",
			eventName:         "pull_request",
			jobResult:         "skipped",
			wantTestAggregate: true,
			wantCovAggregate:  true,
			wantTestSubstring: "macOS native: skipped",
			wantCovSubstring:  "macOS native: skipped (expected skipped)",
		},
		{
			name:            "tests only succeeds and reports skipped to Coverage aggregate",
			eventName:       "pull_request",
			fullSuite:       true,
			jobResult:       "success",
			runStageResults: true,
			outcomes: stageOutcomes{
				checkout: "success", setupGo: "success",
				testAuth: "success", testApp: "success",
				coverageBase: "skipped", coverageGate: "skipped", coverageUpload: "skipped",
			},
			wantTestOut:       "success",
			wantCovOut:        "skipped",
			wantTestAggregate: true,
			wantCovAggregate:  true,
			wantTestSubstring: "macOS native: success",
			wantCovSubstring:  "macOS native: skipped (expected skipped)",
		},
		{
			name:              "coverage only succeeds and reports skipped to Test aggregate",
			eventName:         "pull_request",
			platformSensitive: true,
			jobResult:         "success",
			runStageResults:   true,
			outcomes: stageOutcomes{
				checkout: "success", setupGo: "success",
				testAuth: "skipped", testApp: "skipped",
				coverageBase: "success", coverageGate: "success", coverageUpload: "success",
			},
			wantTestOut:       "skipped",
			wantCovOut:        "success",
			wantTestAggregate: true,
			wantCovAggregate:  true,
			wantTestSubstring: "macOS native: skipped",
			wantCovSubstring:  "macOS native: success (expected success)",
		},
		{
			name:              "tests and coverage both succeed serially",
			eventName:         "pull_request",
			fullSuite:         true,
			platformSensitive: true,
			jobResult:         "success",
			runStageResults:   true,
			outcomes: stageOutcomes{
				checkout: "success", setupGo: "success",
				testAuth: "success", testApp: "success",
				coverageBase: "success", coverageGate: "success", coverageUpload: "success",
			},
			wantTestOut:       "success",
			wantCovOut:        "success",
			wantTestAggregate: true,
			wantCovAggregate:  true,
			wantTestSubstring: "macOS native: success",
			wantCovSubstring:  "macOS native: success (expected success)",
		},
		{
			name:              "runner queue cancellation with empty outputs fails both aggregates on tests-only",
			eventName:         "pull_request",
			fullSuite:         true,
			jobResult:         "cancelled",
			wantTestAggregate: false,
			wantCovAggregate:  false,
			wantTestSubstring: "macOS native: cancelled",
			wantCovSubstring:  "macOS native: cancelled (expected skipped)",
		},
		{
			name:              "runner queue cancellation with empty outputs fails both aggregates on coverage-only",
			eventName:         "pull_request",
			platformSensitive: true,
			jobResult:         "cancelled",
			wantTestAggregate: false,
			wantCovAggregate:  false,
			wantTestSubstring: "macOS native: cancelled",
			wantCovSubstring:  "macOS native: cancelled (expected success)",
		},
		{
			name:              "runner queue cancellation with empty outputs fails both aggregates on full native",
			eventName:         "pull_request",
			fullSuite:         true,
			platformSensitive: true,
			jobResult:         "cancelled",
			wantTestAggregate: false,
			wantCovAggregate:  false,
			wantTestSubstring: "macOS native: cancelled",
			wantCovSubstring:  "macOS native: cancelled (expected success)",
		},
		{
			name:              "mid-run cancellation after tests passed still fails both aggregates",
			eventName:         "pull_request",
			fullSuite:         true,
			platformSensitive: true,
			jobResult:         "cancelled",
			overrideTestOut:   "success",
			overrideCovOut:    "cancelled",
			wantTestAggregate: false,
			wantCovAggregate:  false,
			wantTestSubstring: "macOS native: cancelled",
			wantCovSubstring:  "macOS native: cancelled (expected success)",
		},
		{
			name:              "test stage failure short-circuits coverage and fails both aggregates",
			eventName:         "pull_request",
			fullSuite:         true,
			platformSensitive: true,
			jobResult:         "failure",
			runStageResults:   true,
			outcomes: stageOutcomes{
				checkout: "success", setupGo: "success",
				testAuth: "failure", testApp: "skipped",
				coverageBase: "skipped", coverageGate: "skipped", coverageUpload: "skipped",
			},
			wantTestOut:       "failure",
			wantCovOut:        "failure",
			wantTestAggregate: false,
			wantCovAggregate:  false,
			wantTestSubstring: "macOS native: failure",
			wantCovSubstring:  "macOS native: failure (expected success)",
		},
		{
			name:              "coverage stage failure after passing tests preserves Test success and fails Coverage",
			eventName:         "push",
			fullSuite:         true,
			platformSensitive: true,
			jobResult:         "failure",
			runStageResults:   true,
			outcomes: stageOutcomes{
				checkout: "success", setupGo: "success",
				testAuth: "success", testApp: "success",
				coverageBase: "success", coverageGate: "failure", coverageUpload: "skipped",
			},
			wantTestOut:       "success",
			wantCovOut:        "failure",
			wantTestAggregate: true,
			wantCovAggregate:  false,
			wantTestSubstring: "macOS native: success",
			wantCovSubstring:  "macOS native: failure (expected success)",
		},
		{
			name:            "test stage failure on tests-only fails Test and leaves Coverage skipped",
			eventName:       "pull_request",
			fullSuite:       true,
			jobResult:       "failure",
			runStageResults: true,
			outcomes: stageOutcomes{
				checkout: "success", setupGo: "success",
				testAuth: "success", testApp: "failure",
				coverageBase: "skipped", coverageGate: "skipped", coverageUpload: "skipped",
			},
			wantTestOut:       "failure",
			wantCovOut:        "skipped",
			wantTestAggregate: false,
			wantCovAggregate:  true,
			wantTestSubstring: "macOS native: failure",
			wantCovSubstring:  "macOS native: skipped (expected skipped)",
		},
		{
			name:              "checkout failure fails every enabled stage",
			eventName:         "pull_request",
			fullSuite:         true,
			platformSensitive: true,
			jobResult:         "failure",
			runStageResults:   true,
			outcomes: stageOutcomes{
				checkout: "failure", setupGo: "skipped",
				testAuth: "skipped", testApp: "skipped",
				coverageBase: "skipped", coverageGate: "skipped", coverageUpload: "skipped",
			},
			wantTestOut:       "failure",
			wantCovOut:        "failure",
			wantTestAggregate: false,
			wantCovAggregate:  false,
			wantTestSubstring: "macOS native: failure",
			wantCovSubstring:  "macOS native: failure (expected success)",
		},
		{
			name:              "success job with missing stage outputs fails closed on both aggregates",
			eventName:         "pull_request",
			fullSuite:         true,
			jobResult:         "success",
			wantTestAggregate: false,
			wantCovAggregate:  false,
			wantTestSubstring: "macOS native: missing",
			wantCovSubstring:  "macOS native: missing (expected skipped)",
		},
		{
			name:              "failure job with missing outputs falls back to failure on both aggregates",
			eventName:         "pull_request",
			fullSuite:         true,
			jobResult:         "failure",
			wantTestAggregate: false,
			wantCovAggregate:  false,
			wantTestSubstring: "macOS native: failure",
			wantCovSubstring:  "macOS native: failure (expected skipped)",
		},
		{
			name:              "unexpectedly skipped job when tests were required fails Test aggregate",
			eventName:         "pull_request",
			fullSuite:         true,
			jobResult:         "skipped",
			wantTestAggregate: false,
			wantCovAggregate:  true,
			wantTestSubstring: "macOS native: skipped",
			wantCovSubstring:  "macOS native: skipped (expected skipped)",
		},
		{
			name:              "unexpectedly skipped job when coverage was required fails Coverage aggregate",
			eventName:         "pull_request",
			platformSensitive: true,
			jobResult:         "skipped",
			wantTestAggregate: true,
			wantCovAggregate:  false,
			wantTestSubstring: "macOS native: skipped",
			wantCovSubstring:  "macOS native: skipped (expected success)",
		},
	}

	boolStr := func(v bool) string {
		if v {
			return "true"
		}
		return "false"
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			testOut := tc.overrideTestOut
			covOut := tc.overrideCovOut
			if tc.runStageResults {
				testOut, covOut = runStageScript(t, map[string]string{
					"RUN_TESTS":               boolStr(tc.fullSuite),
					"RUN_COVERAGE":            boolStr(tc.platformSensitive),
					"CHECKOUT_OUTCOME":        tc.outcomes.checkout,
					"SETUP_GO_OUTCOME":        tc.outcomes.setupGo,
					"TEST_AUTH_OUTCOME":       tc.outcomes.testAuth,
					"TEST_APP_OUTCOME":        tc.outcomes.testApp,
					"COVERAGE_BASE_OUTCOME":   tc.outcomes.coverageBase,
					"COVERAGE_GATE_OUTCOME":   tc.outcomes.coverageGate,
					"COVERAGE_UPLOAD_OUTCOME": tc.outcomes.coverageUpload,
				})
				if testOut != tc.wantTestOut {
					t.Fatalf("stage-results test_result = %q, want %q", testOut, tc.wantTestOut)
				}
				if covOut != tc.wantCovOut {
					t.Fatalf("stage-results coverage_result = %q, want %q", covOut, tc.wantCovOut)
				}
			}

			// Keep all non-macOS sibling jobs at their expected status so each
			// aggregate verdict isolates the macOS consolidation logic.
			focusedRes, raceRes, releaseRes, crossRes, winTestRes := "success", "skipped", "skipped", "success", "skipped"
			if tc.changelogOnly || tc.docsOnly || tc.admittedMerge {
				focusedRes, raceRes, releaseRes, crossRes, winTestRes = "skipped", "skipped", "skipped", "skipped", "skipped"
			} else {
				if tc.skillsOnly {
					crossRes = "skipped"
				}
				if tc.fullSuite {
					focusedRes, raceRes, releaseRes, winTestRes = "skipped", "success", "success", "success"
				}
			}

			testOK, testLog := runGateScript(verifyTestStep.Run, map[string]string{
				"GITHUB_EVENT_NAME":      tc.eventName,
				"CHANGELOG_ONLY":         boolStr(tc.changelogOnly),
				"DOCS_ONLY":              boolStr(tc.docsOnly),
				"SKILLS_ONLY":            boolStr(tc.skillsOnly),
				"ADMITTED_MERGE":         boolStr(tc.admittedMerge),
				"FULL_SUITE":             boolStr(tc.fullSuite),
				"RELEASE_SENSITIVE":      "false",
				"FOCUSED_RESULT":         focusedRes,
				"RACE_RESULT":            raceRes,
				"RELEASE_SCRIPTS_RESULT": releaseRes,
				"CROSS_PLATFORM_RESULT":  crossRes,
				"DARWIN_JOB_RESULT":      tc.jobResult,
				"DARWIN_STAGE_RESULT":    testOut,
				"WINDOWS_RESULT":         winTestRes,
			})
			if testOK != tc.wantTestAggregate {
				t.Errorf("Test aggregate passed = %v, want %v\nlog:\n%s", testOK, tc.wantTestAggregate, testLog)
			}
			if !strings.Contains(testLog, tc.wantTestSubstring) {
				t.Errorf("Test aggregate log missing %q:\n%s", tc.wantTestSubstring, testLog)
			}

			covCurrent, covFull, covSupport, covBase, covBaseShards, covMainMeta, winCovRes :=
				"success", "skipped", "skipped", "skipped", "skipped", "skipped", "skipped"
			switch {
			case tc.admittedMerge:
				covCurrent, covMainMeta = "skipped", "success"
			case tc.skillsOnly:
				covCurrent = "skipped"
			case tc.changelogOnly || tc.docsOnly:
				covCurrent = "skipped"
				if tc.eventName == "push" {
					covMainMeta = "success"
				}
			case tc.fullSuite:
				covCurrent, covFull, covSupport, covBase = "skipped", "success", "success", "success"
			}
			if !tc.changelogOnly && !tc.docsOnly && !tc.admittedMerge && tc.platformSensitive {
				winCovRes = "success"
			}

			covOK, covLog := runGateScript(verifyCovStep.Run, map[string]string{
				"GITHUB_EVENT_NAME":      tc.eventName,
				"CHANGELOG_ONLY":         boolStr(tc.changelogOnly),
				"DOCS_ONLY":              boolStr(tc.docsOnly),
				"SKILLS_ONLY":            boolStr(tc.skillsOnly),
				"ADMITTED_MERGE":         boolStr(tc.admittedMerge),
				"FULL_SUITE":             boolStr(tc.fullSuite),
				"PLATFORM_SENSITIVE":     boolStr(tc.platformSensitive),
				"CURRENT_RESULT":         covCurrent,
				"CURRENT_FULL_RESULT":    covFull,
				"SUPPORTING_RESULT":      covSupport,
				"BASELINE_CACHE_HIT":     "true",
				"BASELINE_SHARDS_RESULT": covBaseShards,
				"BASELINE_RESULT":        covBase,
				"MAIN_METADATA_RESULT":   covMainMeta,
				"DARWIN_JOB_RESULT":      tc.jobResult,
				"DARWIN_STAGE_RESULT":    covOut,
				"WINDOWS_RESULT":         winCovRes,
			})
			if covOK != tc.wantCovAggregate {
				t.Errorf("Coverage aggregate passed = %v, want %v\nlog:\n%s", covOK, tc.wantCovAggregate, covLog)
			}
			if !strings.Contains(covLog, tc.wantCovSubstring) {
				t.Errorf("Coverage aggregate log missing %q:\n%s", tc.wantCovSubstring, covLog)
			}
		})
	}
}

// TestMacOSConsolidatedCoverageBaseScriptResolvesAuthoritativeRef runs the
// live coverage-base shell step from ci.yml against a real synthetic PR merge
// commit and a push commit so detached PR-head checkout and merge-base
// resolution are verified end to end.
func TestMacOSConsolidatedCoverageBaseScriptResolvesAuthoritativeRef(t *testing.T) {
	t.Parallel()
	workflow := parseCIWorkflowContract(t)
	_, covBaseStep := ciJobStep(t, workflow.Jobs["macos-native"], func(s ciWorkflowStep) bool {
		return s.ID == "coverage-base"
	}, "id=coverage-base")

	gitRun := func(t *testing.T, dir string, args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=Test",
			"GIT_AUTHOR_EMAIL=test@example.com",
			"GIT_COMMITTER_NAME=Test",
			"GIT_COMMITTER_EMAIL=test@example.com",
		)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v failed: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}

	repo := t.TempDir()
	gitRun(t, repo, "init", "-b", "main")
	if err := os.WriteFile(filepath.Join(repo, "base.txt"), []byte("base\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitRun(t, repo, "add", "base.txt")
	gitRun(t, repo, "commit", "-m", "base")
	mergeBaseSHA := gitRun(t, repo, "rev-parse", "HEAD")

	// Branch PR off mergeBaseSHA.
	gitRun(t, repo, "checkout", "-b", "pr-branch")
	if err := os.WriteFile(filepath.Join(repo, "pr.txt"), []byte("pr\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitRun(t, repo, "add", "pr.txt")
	gitRun(t, repo, "commit", "-m", "pr change")
	prHeadSHA := gitRun(t, repo, "rev-parse", "HEAD")

	// Advance main so PR is behind main.
	gitRun(t, repo, "checkout", "main")
	if err := os.WriteFile(filepath.Join(repo, "main-only.txt"), []byte("main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitRun(t, repo, "add", "main-only.txt")
	gitRun(t, repo, "commit", "-m", "main advance")
	prBaseSHA := gitRun(t, repo, "rev-parse", "HEAD")

	// Create GitHub-style synthetic merge commit (HEAD^1=prBaseSHA, HEAD^2=prHeadSHA).
	gitRun(t, repo, "checkout", "--detach", prBaseSHA)
	gitRun(t, repo, "merge", "--no-ff", "-m", "synthetic merge", prHeadSHA)

	t.Run("pull_request detaches to PR head and resolves merge-base", func(t *testing.T) {
		envFile := filepath.Join(t.TempDir(), "github-env.txt")
		cmd := exec.Command("sh", "-c", covBaseStep.Run)
		cmd.Dir = repo
		cmd.Env = append(os.Environ(),
			"GITHUB_EVENT_NAME=pull_request",
			"PR_HEAD_SHA="+prHeadSHA,
			"PR_BASE_SHA="+prBaseSHA,
			"PUSH_BEFORE_SHA=",
			"GITHUB_ENV="+envFile,
		)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("coverage-base PR run failed: %v\n%s", err, out)
		}
		if gotHead := gitRun(t, repo, "rev-parse", "HEAD"); gotHead != prHeadSHA {
			t.Fatalf("HEAD after coverage-base = %s, want PR head %s", gotHead, prHeadSHA)
		}
		if _, err := os.Stat(filepath.Join(repo, "main-only.txt")); !os.IsNotExist(err) {
			t.Fatalf("main-only.txt should not exist on detached PR head, stat err = %v", err)
		}
		envBytes, err := os.ReadFile(envFile)
		if err != nil {
			t.Fatal(err)
		}
		wantEnv := "COVERAGE_BASE_REF=" + mergeBaseSHA
		if strings.TrimSpace(string(envBytes)) != wantEnv {
			t.Fatalf("GITHUB_ENV = %q, want %q", strings.TrimSpace(string(envBytes)), wantEnv)
		}
	})

	t.Run("push preserves HEAD and uses push before SHA", func(t *testing.T) {
		gitRun(t, repo, "checkout", "--detach", prBaseSHA)
		envFile := filepath.Join(t.TempDir(), "github-env.txt")
		cmd := exec.Command("sh", "-c", covBaseStep.Run)
		cmd.Dir = repo
		cmd.Env = append(os.Environ(),
			"GITHUB_EVENT_NAME=push",
			"PR_HEAD_SHA=",
			"PR_BASE_SHA=",
			"PUSH_BEFORE_SHA="+mergeBaseSHA,
			"GITHUB_ENV="+envFile,
		)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("coverage-base push run failed: %v\n%s", err, out)
		}
		if gotHead := gitRun(t, repo, "rev-parse", "HEAD"); gotHead != prBaseSHA {
			t.Fatalf("HEAD after push coverage-base = %s, want %s", gotHead, prBaseSHA)
		}
		envBytes, err := os.ReadFile(envFile)
		if err != nil {
			t.Fatal(err)
		}
		wantEnv := "COVERAGE_BASE_REF=" + mergeBaseSHA
		if strings.TrimSpace(string(envBytes)) != wantEnv {
			t.Fatalf("GITHUB_ENV = %q, want %q", strings.TrimSpace(string(envBytes)), wantEnv)
		}
	})
}
