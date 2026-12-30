package scripts_test

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestPlatformCoverageBatchesPreserveSelectionAndCrossPackageUnion(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	fixture := t.TempDir()
	write := func(name, content string) {
		t.Helper()
		path := filepath.Join(fixture, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("go.mod", "module example.com/platform-fixture\n\ngo 1.25\n")
	write("internal/helper/helper.go", "package helper\nfunc FromApp() int { return 1 }\nfunc FromHelper() int { return 2 }\nfunc Uncovered() int { return 3 }\n")
	write("internal/helper/helper_test.go", `package helper
import "testing"
func TestAllShortcutsHelper(t *testing.T) { FromHelper() }
func TestNotSelected(t *testing.T) { t.Fatal("non-platform test ran") }
`)
	write("internal/app/app.go", "package app\nfunc Value() int { return 1 }\n")
	appTests := `package app
import (
 "fmt"
 "io"
 "os"
 "strings"
 "testing"
 "example.com/platform-fixture/internal/helper"
)
func record(t *testing.T) {
 t.Helper()
 if _, err := os.Stat("app.go"); err != nil { t.Fatal(err) }
 for _, arg := range os.Args[1:] {
  if !strings.HasPrefix(arg, "-test.") { t.Fatalf("unexpected process argument: %q", arg) }
 }
 if n, err := os.Stdin.Read(make([]byte, 1)); n != 0 || err != io.EOF {
  t.Fatalf("test stdin must be empty: read %d bytes, error %v", n, err)
 }
 helper.FromApp()
 Value()
 executable, err := os.Executable()
 if err != nil { t.Fatal(err) }
 f, err := os.OpenFile(os.Getenv("PLATFORM_TEST_LOG"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
 if err != nil { t.Fatal(err) }
 defer f.Close()
 fmt.Fprintf(f, "%s\t%d\t%s\n", t.Name(), os.Getpid(), executable)
}
func TestNotSelected(t *testing.T) { t.Fatal("non-platform test ran") }
`
	for i := 0; i < 25; i++ {
		appTests += fmt.Sprintf("func TestCrossPlatformCoverageCase%d(t *testing.T) { record(t) }\n", i)
	}
	appTests += "func TestAllShortcutsApp(t *testing.T) { record(t) }\n"
	write("internal/app/app_test.go", appTests)
	logPath := filepath.Join(fixture, "executed.log")
	profile := filepath.Join(fixture, "coverage.txt")
	run := func() ([]byte, error) {
		cmd := exec.Command("sh", filepath.Join(root, "scripts/ci/run-platform-coverage-tests.sh"), profile,
			"./internal/app,./internal/helper", "1m", "./internal/app", "./internal/helper")
		cmd.Dir = fixture
		cmd.Env = append(os.Environ(), "GOWORK=off", "PLATFORM_TEST_LOG="+logPath)
		return cmd.CombinedOutput()
	}
	output, err := run()
	if err != nil {
		t.Fatalf("platform coverage failed: %v\n%s", err, output)
	}
	log, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	seen := make(map[string]bool)
	processes := make(map[string]int)
	executables := make(map[string]bool)
	for _, line := range strings.Split(strings.TrimSpace(string(log)), "\n") {
		fields := strings.SplitN(line, "\t", 3)
		if len(fields) != 3 || seen[fields[0]] {
			t.Fatalf("duplicate or malformed execution: %q", line)
		}
		seen[fields[0]] = true
		processes[fields[1]]++
		executables[fields[2]] = true
	}
	if len(seen) != 26 || !seen["TestAllShortcutsApp"] || len(processes) != 3 {
		t.Fatalf("executed tests = %d, processes = %v; log:\n%s", len(seen), processes, log)
	}
	if len(executables) != 1 {
		t.Errorf("app batches ran %d different test binaries, want 1", len(executables))
	}
	for pid, count := range processes {
		if count > 12 {
			t.Errorf("process %s ran %d tests, want at most 12", pid, count)
		}
	}
	data, err := os.ReadFile(profile)
	if err != nil {
		t.Fatal(err)
	}
	for line, covered := range map[string]bool{"helper.go:2.": true, "helper.go:3.": true, "helper.go:4.": false} {
		matches := 0
		for _, block := range strings.Split(string(data), "\n") {
			if strings.Contains(block, line) {
				matches++
				fields := strings.Fields(block)
				if len(fields) != 3 || (fields[2] != "0") != covered {
					t.Errorf("coverage block = %q, want covered=%v", block, covered)
				}
			}
		}
		if matches != 1 {
			t.Errorf("block %q occurs %d times, want once", line, matches)
		}
	}

	// A failure in a later app batch must stop publication, even after other
	// packages and earlier batches have already produced valid profiles.
	if err := os.Remove(profile); err != nil {
		t.Fatal(err)
	}
	write("internal/app/app_test.go", appTests+"func TestCrossPlatformCoverageZFailure(t *testing.T) { t.Fatal(\"injected failure\") }\n")
	if output, err := run(); err == nil || !strings.Contains(string(output), "injected failure") {
		t.Fatalf("expected batch failure: %v\n%s", err, output)
	}
	if _, err := os.Stat(profile); !os.IsNotExist(err) {
		t.Fatalf("failed run published a profile: %v", err)
	}

	// Discovery errors must not become an empty successful batch.
	write("internal/app/broken_test.go", "package app\nthis is invalid Go\n")
	if output, err := run(); err == nil {
		t.Fatalf("expected discovery failure:\n%s", output)
	}
}

func TestPlatformCoverageBatchesWindowsHelpersListAndCleanupTolerance(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell stub test runs on Unix")
	}
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}

	realRM, err := exec.LookPath("rm")
	if err != nil {
		t.Fatal(err)
	}

	newFixture := func(t *testing.T) (workDir, fakeBin, gotmp, ledger, profile string) {
		t.Helper()
		base := t.TempDir()
		workDir = filepath.Join(base, "work")
		fakeBin = filepath.Join(base, "bin")
		gotmp = filepath.Join(base, "go tmp")
		ledger = filepath.Join(base, "go.log")
		profile = filepath.Join(base, "coverage.txt")
		for _, dir := range []string{filepath.Join(workDir, "internal/helpers"), fakeBin, gotmp} {
			if err := os.MkdirAll(dir, 0o755); err != nil {
				t.Fatal(err)
			}
		}

		fakeGo := `#!/bin/sh
set -eu
printf '%s\n' "$*" >> "$FAKE_GO_LEDGER"
case "$1" in
	env)
		if [ "${2:-}" = "GOEXE" ]; then
			printf '.exe\n'
			exit 0
		fi
		printf '\n'
		exit 0
		;;
	list)
		printf '%s/internal/helpers\n' "$PWD"
		exit 0
		;;
	test)
		shift
		if [ "${1:-}" = "-list" ]; then
			printf 'forbidden bare go test -list on Windows\n' >&2
			exit 99
		fi
		if [ "${1:-}" = "-c" ] && [ "${2:-}" = "-o" ]; then
			out_bin="$3"
			case "$out_bin" in
				*.exe) ;;
				*) printf 'expected .exe suffix: %s\n' "$out_bin" >&2; exit 98 ;;
			esac
			if [ "${FAKE_MODE:-}" = "compile-fail" ]; then
				printf 'compile error in helpers\n' >&2
				exit 9
			fi
			if [ "${FAKE_MODE:-}" = "no-tests" ]; then
				printf '?   \texample.com/h/internal/helpers\t[no test files]\n'
				exit 0
			fi
			cat > "$out_bin" <<'EOF'
#!/bin/sh
set -eu
case "$PWD" in */internal/helpers) ;; *) exit 91 ;; esac
if read -r input; then exit 92; fi
[ -n "${GOCOVERDIR:-}" ] && [ -d "$GOCOVERDIR" ] || exit 95
if [ "${1#-test.list=}" != "$1" ]; then
	printf 'HELPERS_LIST_EXEC %s\n' "$*" >> "$FAKE_GO_LEDGER"
	if [ "${FAKE_MODE:-}" = "list-fail" ]; then
		printf 'testmain list failure\n' >&2
		exit 8
	fi
	awk 'BEGIN { for (i=1;i<=100;i++) print "TestCrossPlatformCoverageCase" i }'
	printf 'TestCrossPlatformCoverageOne\nTestAllShortcutsTwo\n'
	exit 0
fi
printf 'HELPERS_BATCH_EXEC %s\n' "$*" >> "$FAKE_GO_LEDGER"
for arg in "$@"; do
	case "$arg" in -test.coverprofile=*) profile="${arg#*=}" ;; esac
done
case "$profile" in
	*/helpers-1.txt) line=1 ;;
	*/helpers-2.txt)
		if [ "${FAKE_MODE:-}" = "batch-fail" ]; then exit 7; fi
		if [ "${FAKE_MODE:-}" = "missing-profile" ]; then exit 0; fi
		line=2 ;;
	*) exit 93 ;;
esac
printf 'mode: atomic\nexample.com/h/internal/helpers/a.go:%s.1,%s.2 1 1\n' "$line" "$line" > "$profile"
EOF
			chmod +x "$out_bin"
			exit 0
		fi
		[ "${FAKE_MODE:-}" = "no-tests" ] || exit 94
		coverprofile=""
		for arg in "$@"; do
			case "$arg" in
				-coverprofile=*) coverprofile="${arg#-coverprofile=}" ;;
			esac
		done
		printf 'mode: atomic\nexample.com/h/internal/helpers/a.go:1.1,2.1 1 1\n' > "$coverprofile"
		exit 0
		;;
esac
printf 'unexpected go call: %s\n' "$*" >&2
exit 97
`
		if err := os.WriteFile(filepath.Join(fakeBin, "go"), []byte(fakeGo), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(fakeBin, "cygpath"), []byte("#!/bin/sh\n[ \"$1\" = -am ] && echo \"$2\"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		fakeRM := `#!/bin/sh
for arg in "$@"; do
	case "$arg" in
		*"dws-platform-tests."*)
			if [ "${FAKE_LOCK_SCRATCH:-}" = "1" ]; then
				printf 'rm: busy %s\n' "$arg" >&2
				exit 1
			fi
			;;
	esac
done
exec "` + realRM + `" "$@"
`
		if err := os.WriteFile(filepath.Join(fakeBin, "rm"), []byte(fakeRM), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(fakeBin, "sleep"), []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		return workDir, fakeBin, gotmp, ledger, profile
	}

	buildEnv := func(fakeBin, gotmp, ledger string, extra ...string) []string {
		var env []string
		for _, kv := range os.Environ() {
			if strings.HasPrefix(kv, "RUNNER_TEMP=") || strings.HasPrefix(kv, "TMPDIR=") || strings.HasPrefix(kv, "PATH=") {
				continue
			}
			env = append(env, kv)
		}
		env = append(env,
			"PATH="+fakeBin+string(os.PathListSeparator)+os.Getenv("PATH"),
			"GOTMPDIR="+gotmp,
			"FAKE_GO_LEDGER="+ledger,
		)
		return append(env, extra...)
	}

	t.Run("lists helpers via compiled exe under GOTMPDIR and tolerates locked cleanup", func(t *testing.T) {
		workDir, fakeBin, gotmp, ledger, profile := newFixture(t)
		cmd := exec.Command("sh", filepath.Join(root, "scripts/ci/run-platform-coverage-tests.sh"),
			profile, "./internal/helpers", "1m", "./internal/helpers")
		cmd.Dir = workDir
		cmd.Env = buildEnv(fakeBin, gotmp, ledger, "FAKE_LOCK_SCRATCH=1")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("expected success even when locked scratch cleanup fails: %v\n%s", err, out)
		}
		data, err := os.ReadFile(ledger)
		if err != nil {
			t.Fatal(err)
		}
		logText := string(data)
		if strings.Contains(logText, "test -list") {
			t.Fatalf("bare go test -list must not be called on Windows:\n%s", logText)
		}
		if strings.Count(logText, "test -c ") != 1 || !strings.Contains(logText, "-coverpkg=./internal/helpers -covermode=atomic") ||
			!strings.Contains(logText, "HELPERS_LIST_EXEC -test.list=^(TestAllShortcuts|TestCrossPlatformCoverage)") {
			t.Fatalf("expected one instrumented helpers build and discovery:\n%s", logText)
		}
		if strings.Count(logText, "HELPERS_BATCH_EXEC -test.v -test.count=1 -test.timeout=1m -test.paniconexit0 -test.run=") != 2 ||
			!strings.Contains(logText, "-test.run=^(TestCrossPlatformCoverageOne|TestAllShortcutsTwo)$") {
			t.Fatalf("expected exact anchored helpers batch run:\n%s", logText)
		}
		workEntries, err := os.ReadDir(workDir)
		if err != nil {
			t.Fatal(err)
		}
		for _, entry := range workEntries {
			if strings.HasPrefix(entry.Name(), "dws-platform-tests.") {
				t.Fatalf("scratch directory leaked into repo workDir instead of GOTMPDIR: %s", entry.Name())
			}
		}
		merged, err := os.ReadFile(profile)
		if err != nil || !strings.Contains(string(merged), "a.go:1.1,1.2 1 1") || !strings.Contains(string(merged), "a.go:2.1,2.2 1 1") {
			t.Fatalf("expected both batch profiles: %v\n%s", err, merged)
		}
	})

	t.Run("zero-test helpers package falls back to empty selection", func(t *testing.T) {
		workDir, fakeBin, gotmp, ledger, profile := newFixture(t)
		cmd := exec.Command("sh", filepath.Join(root, "scripts/ci/run-platform-coverage-tests.sh"),
			profile, "./internal/helpers", "1m", "./internal/helpers")
		cmd.Dir = workDir
		cmd.Env = buildEnv(fakeBin, gotmp, ledger, "FAKE_MODE=no-tests")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("unexpected error for zero-test package: %v\n%s", err, out)
		}
		data, err := os.ReadFile(ledger)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(data), "-run ^$") {
			t.Fatalf("expected empty batch selector ^$, ledger:\n%s", data)
		}
	})

	for _, mode := range []string{"compile-fail", "list-fail", "batch-fail", "missing-profile"} {
		t.Run("helpers error fails closed: "+mode, func(t *testing.T) {
			workDir, fakeBin, gotmp, ledger, profile := newFixture(t)
			if err := os.WriteFile(profile, []byte("stale"), 0o600); err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command("sh", filepath.Join(root, "scripts/ci/run-platform-coverage-tests.sh"),
				profile, "./internal/helpers", "1m", "./internal/helpers")
			cmd.Dir = workDir
			cmd.Env = buildEnv(fakeBin, gotmp, ledger, "FAKE_MODE="+mode)
			if out, err := cmd.CombinedOutput(); err == nil {
				t.Fatalf("expected failure for %s:\n%s", mode, out)
			}
			if _, err := os.Stat(profile); !os.IsNotExist(err) {
				t.Fatalf("failed run must not publish profile: %v", err)
			}
		})
	}
}
