package scripts_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func copyRepoFile(t *testing.T, src, dst string, mode os.FileMode) {
	t.Helper()
	data, err := os.ReadFile(src)
	if err != nil {
		t.Fatalf("read %s: %v", src, err)
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", dst, err)
	}
	if err := os.WriteFile(dst, data, mode); err != nil {
		t.Fatalf("write %s: %v", dst, err)
	}
}

func runGitFixture(t *testing.T, dir string, args ...string) string {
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

func setupPlatformCoverageGateRepo(t *testing.T, root string) (string, string, string) {
	t.Helper()
	repo := t.TempDir()
	copyRepoFile(t,
		filepath.Join(root, "scripts/policy/run-platform-coverage-gate.sh"),
		filepath.Join(repo, "scripts/policy/run-platform-coverage-gate.sh"),
		0o755,
	)
	copyRepoFile(t,
		filepath.Join(root, "scripts/policy/policy-runtime.sh"),
		filepath.Join(repo, "scripts/policy/policy-runtime.sh"),
		0o644,
	)

	runnerLog := filepath.Join(repo, "runner-invocations.log")
	stubRunner := `#!/bin/sh
set -eu
profile="$1"
coverpkg="$2"
timeout="$3"
shift 3
printf 'COVERPKG=%s\nPACKAGES=%s\n' "$coverpkg" "$*" > "` + runnerLog + `"
printf '%s\n' 'mode: atomic' > "$profile"
`
	if err := os.MkdirAll(filepath.Join(repo, "scripts/ci"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "scripts/ci/run-platform-coverage-tests.sh"), []byte(stubRunner), 0o755); err != nil {
		t.Fatal(err)
	}

	stubGate := "#!/bin/sh\nset -eu\nexit 0\n"
	if err := os.WriteFile(filepath.Join(repo, "scripts/policy/check-coverage-gate.sh"), []byte(stubGate), 0o755); err != nil {
		t.Fatal(err)
	}

	writeFixtureFile(t, repo, "go.mod", "module example.com/gatefixture\n\ngo 1.25\n")
	writeFixtureFile(t, repo, "pkg/notest/notest.go", "//go:build unix || windows\n\npackage notest\nfunc A() int { return 1 }\n")
	writeFixtureFile(t, repo, "pkg/nomatch/nomatch.go", "//go:build unix || windows\n\npackage nomatch\nfunc B() int { return 1 }\n")
	writeFixtureFile(t, repo, "pkg/nomatch/nomatch_test.go", "package nomatch\nimport \"testing\"\nfunc TestOrdinary(t *testing.T) {}\n")
	writeFixtureFile(t, repo, "pkg/matched/matched.go", "//go:build unix || windows\n\npackage matched\nimport (\n\t\"example.com/gatefixture/pkg/nomatch\"\n\t\"example.com/gatefixture/pkg/notest\"\n)\nfunc C() int { return notest.A() + nomatch.B() }\n")
	writeFixtureFile(t, repo, "pkg/matched/matched_test.go", "package matched\nimport \"testing\"\nfunc TestCrossPlatformCoverageMatched(t *testing.T) { _ = C() }\n")
	writeFixtureFile(t, repo, "pkg/shortcut/shortcut.go", "//go:build unix || windows\n\npackage shortcut\nfunc D() int { return 1 }\n")
	writeFixtureFile(t, repo, "pkg/shortcut/shortcut_test.go", "package shortcut_test\nimport \"testing\"\nfunc TestAllShortcutsSample(t *testing.T) {}\n")
	writeFixtureFile(t, repo, "pkg/orphan/orphan.go", "//go:build unix || windows\n\npackage orphan\nfunc E() int { return 1 }\n")

	runGitFixture(t, repo, "init")
	runGitFixture(t, repo, "add", ".")
	runGitFixture(t, repo, "commit", "-m", "base")
	baseSHA := runGitFixture(t, repo, "rev-parse", "HEAD")
	return repo, baseSHA, runnerLog
}

func writeFixtureFile(t *testing.T, root, rel, content string) {
	t.Helper()
	path := filepath.Join(root, rel)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestPlatformCoverageGateTestDiscoveryRealGo(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}

	t.Run("selects matching packages skips zero-test and non-matching deps", func(t *testing.T) {
		repo, baseSHA, runnerLog := setupPlatformCoverageGateRepo(t, root)
		writeFixtureFile(t, repo, "pkg/notest/notest.go", "//go:build unix || windows\n\npackage notest\nfunc A() int { return 2 }\n")
		writeFixtureFile(t, repo, "pkg/nomatch/nomatch.go", "//go:build unix || windows\n\npackage nomatch\nfunc B() int { return 2 }\n")
		writeFixtureFile(t, repo, "pkg/matched/matched.go", "//go:build unix || windows\n\npackage matched\nimport (\n\t\"example.com/gatefixture/pkg/nomatch\"\n\t\"example.com/gatefixture/pkg/notest\"\n)\nfunc C() int { return notest.A() + nomatch.B() + 1 }\n")
		writeFixtureFile(t, repo, "pkg/shortcut/shortcut.go", "//go:build unix || windows\n\npackage shortcut\nfunc D() int { return 2 }\n")
		writeFixtureFile(t, repo, "pkg/orphan/orphan.go", "//go:build unix || windows\n\npackage orphan\nfunc E() int { return 2 }\n")

		profile := filepath.Join(repo, "profile.txt")
		cmd := exec.Command("sh", filepath.Join(repo, "scripts/policy/run-platform-coverage-gate.sh"),
			"--base-ref", baseSHA, "--profile", profile)
		cmd.Dir = repo
		cmd.Env = append(os.Environ(), "GOWORK=off")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("gate failed: %v\n%s", err, out)
		}
		recorded, err := os.ReadFile(runnerLog)
		if err != nil {
			t.Fatalf("read runner log: %v\nscript output:\n%s", err, out)
		}
		got := string(recorded)
		wantCoverpkg := "COVERPKG=./pkg/matched,./pkg/nomatch,./pkg/notest,./pkg/orphan,./pkg/shortcut"
		wantPackages := "PACKAGES=./pkg/matched ./pkg/orphan ./pkg/shortcut"
		if !strings.Contains(got, wantCoverpkg) || !strings.Contains(got, wantPackages) {
			t.Fatalf("unexpected runner invocation:\n%s\nwant %s and %s", got, wantCoverpkg, wantPackages)
		}
	})

	t.Run("only zero-test and non-matching packages still runs without error", func(t *testing.T) {
		repo, baseSHA, runnerLog := setupPlatformCoverageGateRepo(t, root)
		writeFixtureFile(t, repo, "pkg/notest/notest.go", "//go:build unix || windows\n\npackage notest\nfunc A() int { return 3 }\n")
		writeFixtureFile(t, repo, "pkg/nomatch/nomatch.go", "//go:build unix || windows\n\npackage nomatch\nfunc B() int { return 3 }\n")

		profile := filepath.Join(repo, "profile.txt")
		cmd := exec.Command("sh", filepath.Join(repo, "scripts/policy/run-platform-coverage-gate.sh"),
			"--base-ref", baseSHA, "--profile", profile)
		cmd.Dir = repo
		cmd.Env = append(os.Environ(), "GOWORK=off")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("gate failed on zero-test/non-matching packages: %v\n%s", err, out)
		}
		recorded, err := os.ReadFile(runnerLog)
		if err != nil {
			t.Fatalf("read runner log: %v", err)
		}
		if !strings.Contains(string(recorded), "COVERPKG=./pkg/nomatch,./pkg/notest") ||
			!strings.Contains(string(recorded), "PACKAGES=./pkg/notest") {
			t.Fatalf("unexpected fallback packages:\n%s", recorded)
		}
	})

	t.Run("compile failure fails loudly without skipping package", func(t *testing.T) {
		repo, baseSHA, _ := setupPlatformCoverageGateRepo(t, root)
		writeFixtureFile(t, repo, "pkg/matched/matched.go", "//go:build unix || windows\n\npackage matched\nimport (\n\t\"example.com/gatefixture/pkg/nomatch\"\n\t\"example.com/gatefixture/pkg/notest\"\n)\nfunc C() int { return notest.A() + nomatch.B() + 2 }\n")
		writeFixtureFile(t, repo, "pkg/matched/broken_test.go", "package matched\nthis is not valid Go\n")

		profile := filepath.Join(repo, "profile.txt")
		cmd := exec.Command("sh", filepath.Join(repo, "scripts/policy/run-platform-coverage-gate.sh"),
			"--base-ref", baseSHA, "--profile", profile)
		cmd.Dir = repo
		cmd.Env = append(os.Environ(), "GOWORK=off")
		out, err := cmd.CombinedOutput()
		if err == nil {
			t.Fatalf("expected compile failure, got success:\n%s", out)
		}
		if !strings.Contains(string(out), "error: failed to list tests for ./pkg/matched") {
			t.Fatalf("expected explicit list error, got:\n%s", out)
		}
	})

	t.Run("test binary list failure fails loudly without skipping package", func(t *testing.T) {
		repo, baseSHA, _ := setupPlatformCoverageGateRepo(t, root)
		writeFixtureFile(t, repo, "pkg/shortcut/shortcut.go", "//go:build unix || windows\n\npackage shortcut\nfunc D() int { return 9 }\n")
		writeFixtureFile(t, repo, "pkg/shortcut/testmain_test.go", `package shortcut_test
import (
	"fmt"
	"os"
	"testing"
)
func TestMain(m *testing.M) {
	fmt.Fprintln(os.Stderr, "injected testmain list failure")
	os.Exit(2)
}
`)

		profile := filepath.Join(repo, "profile.txt")
		cmd := exec.Command("sh", filepath.Join(repo, "scripts/policy/run-platform-coverage-gate.sh"),
			"--base-ref", baseSHA, "--profile", profile)
		cmd.Dir = repo
		cmd.Env = append(os.Environ(), "GOWORK=off")
		out, err := cmd.CombinedOutput()
		if err == nil {
			t.Fatalf("expected TestMain failure, got success:\n%s", out)
		}
		text := string(out)
		if !strings.Contains(text, "error: failed to list tests for ./pkg/shortcut") ||
			!strings.Contains(text, "injected testmain list failure") {
			t.Fatalf("expected explicit list error with TestMain stderr, got:\n%s", text)
		}
	})
}

func TestPlatformCoverageGateWindowsExeAndCleanupTolerance(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell stub test runs on Unix")
	}
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}

	repo := t.TempDir()
	copyRepoFile(t,
		filepath.Join(root, "scripts/policy/run-platform-coverage-gate.sh"),
		filepath.Join(repo, "scripts/policy/run-platform-coverage-gate.sh"),
		0o755,
	)
	copyRepoFile(t,
		filepath.Join(root, "scripts/policy/policy-runtime.sh"),
		filepath.Join(repo, "scripts/policy/policy-runtime.sh"),
		0o644,
	)

	runnerLog := filepath.Join(repo, "runner.log")
	stubRunner := `#!/bin/sh
set -eu
profile="$1"
coverpkg="$2"
shift 3
printf 'COVERPKG=%s\nPACKAGES=%s\n' "$coverpkg" "$*" > "` + runnerLog + `"
printf '%s\n' 'mode: atomic' > "$profile"
`
	writeFixtureFile(t, repo, "scripts/ci/run-platform-coverage-tests.sh", stubRunner)
	if err := os.Chmod(filepath.Join(repo, "scripts/ci/run-platform-coverage-tests.sh"), 0o755); err != nil {
		t.Fatal(err)
	}

	writeFixtureFile(t, repo, "go.mod", "module example.com/winfixture\n\ngo 1.25\n")
	writeFixtureFile(t, repo, "pkg/win/win_windows.go", "package win\nfunc A() int { return 1 }\n")
	writeFixtureFile(t, repo, "pkg/notest/notest_windows.go", "package notest\nfunc B() int { return 1 }\n")

	runGitFixture(t, repo, "init")
	runGitFixture(t, repo, "add", ".")
	runGitFixture(t, repo, "commit", "-m", "base")
	baseSHA := runGitFixture(t, repo, "rev-parse", "HEAD")

	writeFixtureFile(t, repo, "pkg/win/win_windows.go", "package win\nfunc A() int { return 2 }\n")
	writeFixtureFile(t, repo, "pkg/notest/notest_windows.go", "package notest\nfunc B() int { return 2 }\n")

	fakeBin := filepath.Join(repo, "fakebin")
	goLedger := filepath.Join(repo, "go-calls.log")
	gateLog := filepath.Join(repo, "gate-args.log")
	gotmpDir := filepath.Join(repo, "managed-gotmp")
	if err := os.MkdirAll(fakeBin, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(gotmpDir, 0o755); err != nil {
		t.Fatal(err)
	}

	fakeGo := `#!/bin/sh
set -eu
printf '%s\n' "$*" >> "$FAKE_GO_LEDGER"
case "$1" in
	env)
		case "$2" in
			GOOS) printf 'windows\n' ;;
			GOEXE) printf '.exe\n' ;;
			*) printf '\n' ;;
		esac
		exit 0
		;;
	list)
		case "$*" in
			*".GoFiles"*)
				case "$*" in
					*"./pkg/win"*) printf 'win_windows.go\n' ;;
					*"./pkg/notest"*) printf 'notest_windows.go\n' ;;
				esac
				;;
			*"{{.Dir}}"*)
				case "$*" in
					*"./pkg/win"*) printf '%s/pkg/win\n' "$PWD" ;;
					*"./pkg/notest"*) printf '%s/pkg/notest\n' "$PWD" ;;
				esac
				;;
			*"-deps"*)
				printf 'example.com/winfixture/pkg/win\n'
				printf 'example.com/winfixture/pkg/notest\n'
				;;
			*"-m"*)
				printf 'example.com/winfixture\n'
				;;
		esac
		exit 0
		;;
	test)
		shift
		if [ "${1:-}" = "-list" ]; then
			printf 'forbidden bare go test -list invocation\n' >&2
			exit 99
		fi
		if [ "${1:-}" = "-c" ] && [ "${2:-}" = "-o" ]; then
			out_bin="$3"
			pkg="$4"
			case "$out_bin" in
				*.exe) ;;
				*) printf 'expected .exe suffix on %s\n' "$out_bin" >&2; exit 98 ;;
			esac
			case "$out_bin" in
				"$FAKE_EXPECTED_GOTMPDIR"/dws-platform-coverage-list.*) ;;
				*) printf 'expected binary under GOTMPDIR, got %s\n' "$out_bin" >&2; exit 97 ;;
			esac
			if [ "$pkg" = "./pkg/notest" ]; then
				printf '?   \texample.com/winfixture/pkg/notest\t[no test files]\n'
				exit 0
			fi
			cat > "$out_bin" <<'EOF'
#!/bin/sh
set -eu
if [ "$(basename -- "$PWD")" != "win" ]; then
	printf 'wrong working dir: %s\n' "$PWD" >&2
	exit 96
fi
if [ -n "$(cat)" ]; then
	printf 'stdin must be empty\n' >&2
	exit 95
fi
printf 'LIST_BIN_EXEC %s\n' "$*" >> "$FAKE_GO_LEDGER"
printf 'TestCrossPlatformCoverageWin\n'
EOF
			chmod +x "$out_bin"
			exit 0
		fi
		printf 'unexpected go test args: %s\n' "$*" >&2
		exit 94
		;;
	build)
		shift
		if [ "${1:-}" = "-o" ]; then
			out_bin="$2"
			pkg="$3"
			case "$out_bin" in
				"$FAKE_EXPECTED_GOTMPDIR"/dws-platform-coverage-list.*/coverage-gate.exe) ;;
				*) printf 'unexpected coverage-gate build path: %s\n' "$out_bin" >&2; exit 93 ;;
			esac
			if [ "$pkg" != "./scripts/policy/coverage-gate" ]; then
				printf 'unexpected build pkg: %s\n' "$pkg" >&2
				exit 92
			fi
			cat > "$out_bin" <<'EOF'
#!/bin/sh
set -eu
printf '%s\n' "$*" > "$FAKE_GATE_LOG"
EOF
			chmod +x "$out_bin"
			exit 0
		fi
		exit 91
		;;
	run)
		printf 'forbidden go run invocation on Windows\n' >&2
		exit 90
		;;
esac
printf 'unexpected go command: %s\n' "$*" >&2
exit 89
`
	if err := os.WriteFile(filepath.Join(fakeBin, "go"), []byte(fakeGo), 0o755); err != nil {
		t.Fatal(err)
	}

	realRM, err := exec.LookPath("rm")
	if err != nil {
		t.Fatal(err)
	}
	// Simulate a security scanner holding a lock on the Windows list binary directory during cleanup.
	fakeRM := `#!/bin/sh
for arg in "$@"; do
	case "$arg" in
		*"dws-platform-coverage-list."*)
			printf 'rm: cannot remove %s: Device or resource busy\n' "$arg" >&2
			exit 1
			;;
	esac
done
exec "` + realRM + `" "$@"
`
	if err := os.WriteFile(filepath.Join(fakeBin, "rm"), []byte(fakeRM), 0o755); err != nil {
		t.Fatal(err)
	}
	// Keep retry loop fast in unit test without modifying production sleep semantics.
	fakeSleep := "#!/bin/sh\nexit 0\n"
	if err := os.WriteFile(filepath.Join(fakeBin, "sleep"), []byte(fakeSleep), 0o755); err != nil {
		t.Fatal(err)
	}

	resolvedGoTmp, err := filepath.EvalSymlinks(gotmpDir)
	if err != nil {
		resolvedGoTmp = gotmpDir
	}

	profile := filepath.Join(repo, "coverage-windows.txt")
	cmd := exec.Command("sh", filepath.Join(repo, "scripts/policy/run-platform-coverage-gate.sh"),
		"--base-ref", baseSHA, "--profile", profile)
	cmd.Dir = repo
	cmd.Env = append(os.Environ(),
		"PATH="+fakeBin+string(os.PathListSeparator)+os.Getenv("PATH"),
		"GOTMPDIR="+resolvedGoTmp,
		"FAKE_GO_LEDGER="+goLedger,
		"FAKE_GATE_LOG="+gateLog,
		"FAKE_EXPECTED_GOTMPDIR="+resolvedGoTmp,
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("windows gate simulation failed: %v\n%s", err, out)
	}

	ledgerBytes, err := os.ReadFile(goLedger)
	if err != nil {
		t.Fatal(err)
	}
	ledger := string(ledgerBytes)
	if strings.Contains(ledger, "test -list") {
		t.Fatalf("bare go test -list must not be called:\n%s", ledger)
	}
	if !strings.Contains(ledger, "LIST_BIN_EXEC -test.list=^(TestAllShortcuts|TestCrossPlatformCoverage)") {
		t.Fatalf("expected direct -test.list execution on compiled .exe, ledger:\n%s", ledger)
	}

	runnerBytes, err := os.ReadFile(runnerLog)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(runnerBytes), "PACKAGES=./pkg/win") {
		t.Fatalf("expected only ./pkg/win selected for tests, got:\n%s", runnerBytes)
	}

	gateArgs, err := os.ReadFile(gateLog)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(gateArgs), "--changed-package ./pkg/win") ||
		!strings.Contains(string(gateArgs), "--changed-package ./pkg/notest") ||
		!strings.Contains(string(gateArgs), "--changed-file pkg/win/win_windows.go") ||
		!strings.Contains(string(gateArgs), "--changed-file pkg/notest/notest_windows.go") {
		t.Fatalf("unexpected coverage-gate args:\n%s", gateArgs)
	}
}

func TestPlatformCoverageGateDarwinPlatformSensitiveFilter(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell stub test runs on Unix")
	}
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}

	newFixture := func(t *testing.T) (repo, baseSHA, fakeBin, runnerLog, gateLog string) {
		t.Helper()
		repo = t.TempDir()
		copyRepoFile(t,
			filepath.Join(root, "scripts/policy/run-platform-coverage-gate.sh"),
			filepath.Join(repo, "scripts/policy/run-platform-coverage-gate.sh"),
			0o755,
		)
		copyRepoFile(t,
			filepath.Join(root, "scripts/policy/policy-runtime.sh"),
			filepath.Join(repo, "scripts/policy/policy-runtime.sh"),
			0o644,
		)
		runnerLog = filepath.Join(repo, "runner.log")
		gateLog = filepath.Join(repo, "gate.log")
		stubRunner := `#!/bin/sh
set -eu
profile="$1"
coverpkg="$2"
shift 3
printf 'COVERPKG=%s\nPACKAGES=%s\n' "$coverpkg" "$*" > "` + runnerLog + `"
printf '%s\n' 'mode: atomic' > "$profile"
`
		writeFixtureFile(t, repo, "scripts/ci/run-platform-coverage-tests.sh", stubRunner)
		if err := os.Chmod(filepath.Join(repo, "scripts/ci/run-platform-coverage-tests.sh"), 0o755); err != nil {
			t.Fatal(err)
		}
		stubGate := `#!/bin/sh
set -eu
printf '%s\n' "$*" > "` + gateLog + `"
`
		writeFixtureFile(t, repo, "scripts/policy/check-coverage-gate.sh", stubGate)
		if err := os.Chmod(filepath.Join(repo, "scripts/policy/check-coverage-gate.sh"), 0o755); err != nil {
			t.Fatal(err)
		}

		writeFixtureFile(t, repo, "go.mod", "module example.com/darwinfixture\n\ngo 1.25\n")
		writeFixtureFile(t, repo, "pkg/plain/plain.go", "package plain\nfunc P() int { return 1 }\n")
		writeFixtureFile(t, repo, "pkg/mac/mac_darwin.go", "package mac\nfunc M() int { return 1 }\n")
		writeFixtureFile(t, repo, "pkg/unix/unix_unix.go", "package unix\nfunc U() int { return 1 }\n")
		writeFixtureFile(t, repo, "pkg/goos/goos.go", "package goos\nimport \"runtime\"\nfunc G() string { return runtime.GOOS }\n")
		writeFixtureFile(t, repo, "pkg/tag/tag.go", "//go:build darwin || linux\n\npackage tag\nfunc T() int { return 1 }\n")
		writeFixtureFile(t, repo, "pkg/win/win_windows.go", "package win\nfunc W() int { return 1 }\n")

		runGitFixture(t, repo, "init")
		runGitFixture(t, repo, "add", ".")
		runGitFixture(t, repo, "commit", "-m", "base")
		baseSHA = runGitFixture(t, repo, "rev-parse", "HEAD")

		fakeBin = filepath.Join(repo, "fakebin")
		if err := os.MkdirAll(fakeBin, 0o755); err != nil {
			t.Fatal(err)
		}
		fakeGo := `#!/bin/sh
set -eu
case "$1" in
	env)
		case "$2" in
			GOOS) printf 'darwin\n' ;;
			GOEXE) printf '\n' ;;
			*) printf '\n' ;;
		esac
		exit 0
		;;
	list)
		case "$*" in
			*".GoFiles"*)
				case "$*" in
					*"./pkg/plain"*) printf 'plain.go\n' ;;
					*"./pkg/mac"*) printf 'mac_darwin.go\n' ;;
					*"./pkg/unix"*) printf 'unix_unix.go\n' ;;
					*"./pkg/goos"*) printf 'goos.go\n' ;;
					*"./pkg/tag"*) printf 'tag.go\n' ;;
					*"./pkg/win"*) ;;
				esac
				;;
			*"{{.Dir}}"*)
				pkg="$4"
				printf '%s/%s\n' "$PWD" "${pkg#./}"
				;;
			*"-deps"*)
				printf 'example.com/darwinfixture/pkg/mac\n'
				printf 'example.com/darwinfixture/pkg/unix\n'
				printf 'example.com/darwinfixture/pkg/goos\n'
				printf 'example.com/darwinfixture/pkg/tag\n'
				;;
			*"-m"*)
				printf 'example.com/darwinfixture\n'
				;;
		esac
		exit 0
		;;
	test)
		shift
		if [ "${1:-}" = "-c" ] && [ "${2:-}" = "-o" ]; then
			out_bin="$3"
			cat > "$out_bin" <<'EOF'
#!/bin/sh
printf 'TestCrossPlatformCoverageDarwin\n'
EOF
			chmod +x "$out_bin"
			exit 0
		fi
		exit 94
		;;
esac
exit 89
`
		if err := os.WriteFile(filepath.Join(fakeBin, "go"), []byte(fakeGo), 0o755); err != nil {
			t.Fatal(err)
		}
		return repo, baseSHA, fakeBin, runnerLog, gateLog
	}

	t.Run("selects only buildable darwin platform-sensitive files and forwards changed-file flags", func(t *testing.T) {
		repo, baseSHA, fakeBin, runnerLog, gateLog := newFixture(t)
		writeFixtureFile(t, repo, "pkg/plain/plain.go", "package plain\nfunc P() int { return 2 }\n")
		writeFixtureFile(t, repo, "pkg/mac/mac_darwin.go", "package mac\nfunc M() int { return 2 }\n")
		writeFixtureFile(t, repo, "pkg/unix/unix_unix.go", "package unix\nfunc U() int { return 2 }\n")
		writeFixtureFile(t, repo, "pkg/goos/goos.go", "package goos\nimport \"runtime\"\nfunc G() string { return runtime.GOOS + \"!\" }\n")
		writeFixtureFile(t, repo, "pkg/tag/tag.go", "//go:build darwin || linux\n\npackage tag\nfunc T() int { return 2 }\n")
		writeFixtureFile(t, repo, "pkg/win/win_windows.go", "package win\nfunc W() int { return 2 }\n")

		profile := filepath.Join(repo, "coverage-darwin.txt")
		cmd := exec.Command("sh", filepath.Join(repo, "scripts/policy/run-platform-coverage-gate.sh"),
			"--base-ref", baseSHA, "--profile", profile)
		cmd.Dir = repo
		cmd.Env = append(os.Environ(), "PATH="+fakeBin+string(os.PathListSeparator)+os.Getenv("PATH"))
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("darwin gate failed: %v\n%s", err, out)
		}

		runnerBytes, err := os.ReadFile(runnerLog)
		if err != nil {
			t.Fatal(err)
		}
		gotRunner := string(runnerBytes)
		wantCoverpkg := "COVERPKG=./pkg/goos,./pkg/mac,./pkg/tag,./pkg/unix"
		if !strings.Contains(gotRunner, wantCoverpkg) || strings.Contains(gotRunner, "pkg/plain") || strings.Contains(gotRunner, "pkg/win") {
			t.Fatalf("unexpected darwin runner invocation:\n%s", gotRunner)
		}

		gateBytes, err := os.ReadFile(gateLog)
		if err != nil {
			t.Fatal(err)
		}
		gotGate := string(gateBytes)
		for _, want := range []string{
			"--changed-only",
			"--scope-buildable",
			"--changed-package ./pkg/goos",
			"--changed-package ./pkg/mac",
			"--changed-package ./pkg/tag",
			"--changed-package ./pkg/unix",
			"--changed-file pkg/goos/goos.go",
			"--changed-file pkg/mac/mac_darwin.go",
			"--changed-file pkg/tag/tag.go",
			"--changed-file pkg/unix/unix_unix.go",
		} {
			if !strings.Contains(gotGate, want) {
				t.Fatalf("missing %q in darwin check-coverage-gate args:\n%s", want, gotGate)
			}
		}
		if strings.Contains(gotGate, "plain") || strings.Contains(gotGate, "win_windows") {
			t.Fatalf("non-darwin/plain files leaked into gate args:\n%s", gotGate)
		}
	})

	t.Run("exits 0 with valid empty profile when no darwin platform-sensitive files changed", func(t *testing.T) {
		repo, baseSHA, fakeBin, runnerLog, gateLog := newFixture(t)
		writeFixtureFile(t, repo, "pkg/plain/plain.go", "package plain\nfunc P() int { return 3 }\n")

		profile := filepath.Join(repo, "coverage-darwin.txt")
		cmd := exec.Command("sh", filepath.Join(repo, "scripts/policy/run-platform-coverage-gate.sh"),
			"--base-ref", baseSHA, "--profile", profile)
		cmd.Dir = repo
		cmd.Env = append(os.Environ(), "PATH="+fakeBin+string(os.PathListSeparator)+os.Getenv("PATH"))
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("darwin gate failed on plain-only change: %v\n%s", err, out)
		}
		if !strings.Contains(string(out), "No buildable platform-sensitive production files") {
			t.Fatalf("expected explicit empty-scope message, got:\n%s", out)
		}
		profileData, err := os.ReadFile(profile)
		if err != nil || strings.TrimSpace(string(profileData)) != "mode: atomic" {
			t.Fatalf("expected valid empty atomic profile, got %q (err=%v)", profileData, err)
		}
		if _, err := os.Stat(runnerLog); !os.IsNotExist(err) {
			t.Fatalf("runner must not execute when no platform-sensitive files changed")
		}
		if _, err := os.Stat(gateLog); !os.IsNotExist(err) {
			t.Fatalf("gate must not execute when no platform-sensitive files changed")
		}
	})
}
