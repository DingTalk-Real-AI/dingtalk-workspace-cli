package scripts_test

import (
	"archive/tar"
	"compress/gzip"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func requireLinuxGateShell(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("Linux build and policy tests run POSIX shell scripts")
	}
}

func TestZigCompilerWrappersAreExecutableSingleTokenAndForwardArgs(t *testing.T) {
	t.Parallel()
	requireLinuxGateShell(t)
	root := repoRoot(t)
	wrappersDir := filepath.Join(root, "scripts", "release", "zig-wrappers")

	cases := []struct {
		name   string
		subcmd string
		target string
	}{
		{"zig-cc-linux-amd64", "cc", "x86_64-linux-gnu.2.17"},
		{"zig-cxx-linux-amd64", "c++", "x86_64-linux-gnu.2.17"},
		{"zig-cc-linux-arm64", "cc", "aarch64-linux-gnu.2.17"},
		{"zig-cxx-linux-arm64", "c++", "aarch64-linux-gnu.2.17"},
	}

	fakeDir := t.TempDir()
	fakeZig := filepath.Join(fakeDir, "zig")
	mustWriteFile(t, fakeZig, []byte("#!/bin/sh\nprintf '%s\\n' \"$@\"\n"), 0o755)
	missingZig := filepath.Join(fakeDir, "missing-zig")

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			wrapperPath := filepath.Join(wrappersDir, tc.name)
			info, err := os.Stat(wrapperPath)
			if err != nil {
				t.Fatalf("Stat(%s): %v", wrapperPath, err)
			}
			if info.Mode().Perm()&0o111 == 0 {
				t.Fatalf("%s is not executable (mode %o)", wrapperPath, info.Mode().Perm())
			}

			cmd := exec.Command(
				wrapperPath,
				"-o", "out file.o",
				"-rdynamic",
				"-Wl,--export-dynamic",
				"-Wl,-E",
				"-Wl,-z,relro,--export-dynamic",
				"-Wl,-z,now,-E",
				"-Wl,-z,relro",
			)
			cmd.Env = withEnv(os.Environ(), map[string]string{"DWS_ZIG_BIN": fakeZig})
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("%s failed: %v\n%s", tc.name, err, out)
			}
			want := strings.Join([]string{
				tc.subcmd,
				"-target",
				tc.target,
				"-o",
				"out file.o",
				"-Wl,-z,relro",
				"-Wl,-z,now",
				"-Wl,-z,relro",
			}, "\n") + "\n"
			if string(out) != want {
				t.Fatalf("%s forwarded:\n%q\nwant:\n%q", tc.name, string(out), want)
			}

			failCmd := exec.Command(wrapperPath, "--version")
			failCmd.Env = withEnv(os.Environ(), map[string]string{"DWS_ZIG_BIN": missingZig})
			failOut, failErr := failCmd.CombinedOutput()
			if failErr == nil || !strings.Contains(string(failOut), "not executable") {
				t.Fatalf("%s accepted missing zig binary: err=%v out=%s", tc.name, failErr, failOut)
			}
		})
	}
}

func TestDevBuildScriptInjectsExcludeLibsOnlyForLinuxCGO(t *testing.T) {
	t.Parallel()
	requireLinuxGateShell(t)
	root := repoRoot(t)
	buildScript := filepath.Join(root, "scripts", "dev", "build.sh")

	cases := []struct {
		name            string
		unameS          string
		unameM          string
		goos            string
		goEnvGOOS       string
		cgoEnabled      string
		goEnvCGO        string
		persistedCGO    string
		cc              string
		goEnvCC         string
		wantZig         bool
		existingLDFlags string
		goEnvLDFlags    string
		wantCGO         string
		wantLDFlags     string
		wantExcludeLibs bool
	}{
		{
			name:            "linux default CGO injects exclude-libs",
			unameS:          "Linux",
			unameM:          "x86_64",
			goEnvGOOS:       "linux",
			goEnvCGO:        "1",
			wantCGO:         "1",
			wantLDFlags:     "-Wl,--exclude-libs,ALL",
			wantExcludeLibs: true,
		},
		{
			name:            "linux CGO preserves go env CGO_LDFLAGS when process env is unset",
			unameS:          "Linux",
			unameM:          "x86_64",
			goEnvGOOS:       "linux",
			goEnvCGO:        "1",
			goEnvLDFlags:    "-L/custom/lib",
			wantCGO:         "1",
			wantLDFlags:     "-L/custom/lib -Wl,--exclude-libs,ALL",
			wantExcludeLibs: true,
		},
		{
			name:            "linux CGO preserves existing CGO_LDFLAGS",
			unameS:          "Linux",
			unameM:          "aarch64",
			goEnvGOOS:       "linux",
			goEnvCGO:        "1",
			existingLDFlags: "-Wl,--export-dynamic",
			goEnvLDFlags:    "-L/ignored/when-env-set",
			wantCGO:         "1",
			wantLDFlags:     "-Wl,--export-dynamic -Wl,--exclude-libs,ALL",
			wantExcludeLibs: true,
		},
		{
			name:            "linux CGO does not duplicate existing exclude-libs",
			unameS:          "Linux",
			unameM:          "x86_64",
			goEnvGOOS:       "linux",
			goEnvCGO:        "1",
			existingLDFlags: "-Wl,--exclude-libs,ALL",
			wantCGO:         "1",
			wantLDFlags:     "-Wl,--exclude-libs,ALL",
			wantExcludeLibs: true,
		},
		{
			name:            "linux CGO=0 does not inject exclude-libs",
			unameS:          "Linux",
			unameM:          "x86_64",
			goEnvGOOS:       "linux",
			cgoEnabled:      "0",
			goEnvCGO:        "1",
			wantCGO:         "0",
			wantLDFlags:     "",
			wantExcludeLibs: false,
		},
		{
			name:            "linux persisted go env CGO_ENABLED=0 does not inject exclude-libs",
			persistedCGO:    "0",
			unameS:          "Linux",
			unameM:          "x86_64",
			goEnvGOOS:       "linux",
			goEnvCGO:        "0",
			wantCGO:         "0",
			wantLDFlags:     "",
			wantExcludeLibs: false,
		},
		{
			name:            "no compiler detected does not silently select a stub",
			unameS:          "Linux",
			unameM:          "x86_64",
			goEnvGOOS:       "linux",
			goEnvCGO:        "0",
			goEnvCC:         "gcc",
			wantCGO:         "1",
			wantLDFlags:     "-Wl,--exclude-libs,ALL",
			wantExcludeLibs: true,
		},
		{
			name:            "explicit CGO and GCC override persisted stub and Zig",
			unameS:          "Linux",
			unameM:          "x86_64",
			goEnvGOOS:       "linux",
			persistedCGO:    "0",
			cgoEnabled:      "1",
			cc:              "/usr/bin/gcc",
			goEnvCC:         "zig cc",
			wantCGO:         "1",
			wantLDFlags:     "-Wl,--exclude-libs,ALL",
			wantExcludeLibs: true,
		},
		{
			name:            "Zig with target flags keeps developer flags without GNU ld options",
			unameS:          "Linux",
			unameM:          "x86_64",
			goEnvGOOS:       "linux",
			cc:              "/opt/zig/zig cc -target x86_64-linux-gnu.2.17",
			goEnvCC:         "gcc",
			existingLDFlags: "-L/custom/lib",
			wantCGO:         "1",
			wantLDFlags:     "-L/custom/lib",
			wantZig:         true,
		},
		{
			name:      "persisted Zig driver is filtered",
			unameS:    "Linux",
			unameM:    "aarch64",
			goEnvGOOS: "linux",
			goEnvCC:   "zig cc",
			wantCGO:   "1",
			wantZig:   true,
		},
		{
			name:      "single token Zig release wrapper avoids unsupported flags",
			unameS:    "Linux",
			unameM:    "x86_64",
			goEnvGOOS: "linux",
			cc:        "/opt/dws-zig-wrappers/zig-cc-linux-amd64",
			wantCGO:   "1",
			wantZig:   true,
		},
		{
			name:            "darwin default CGO never injects exclude-libs",
			cc:              "zig cc",
			unameS:          "Darwin",
			unameM:          "arm64",
			goEnvGOOS:       "darwin",
			goEnvCGO:        "1",
			wantCGO:         "1",
			wantLDFlags:     "",
			wantExcludeLibs: false,
		},
		{
			name:            "linux host cross-building darwin via process GOOS never injects exclude-libs",
			unameS:          "Linux",
			unameM:          "x86_64",
			goos:            "darwin",
			goEnvGOOS:       "linux",
			goEnvCGO:        "1",
			wantCGO:         "1",
			wantLDFlags:     "",
			wantExcludeLibs: false,
		},
		{
			name:            "linux host with persisted go env GOOS=darwin never injects exclude-libs",
			unameS:          "Linux",
			unameM:          "x86_64",
			goEnvGOOS:       "darwin",
			goEnvCGO:        "1",
			wantCGO:         "1",
			wantLDFlags:     "",
			wantExcludeLibs: false,
		},
		{
			name:            "darwin host with persisted go env GOOS=linux and CGO_ENABLED=1 injects exclude-libs",
			unameS:          "Darwin",
			unameM:          "arm64",
			goEnvGOOS:       "linux",
			goEnvCGO:        "1",
			wantCGO:         "1",
			wantLDFlags:     "-Wl,--exclude-libs,ALL",
			wantExcludeLibs: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			work := t.TempDir()
			scriptsDev := filepath.Join(work, "scripts", "dev")
			scriptsPolicy := filepath.Join(work, "scripts", "policy")
			scriptsBuild := filepath.Join(work, "scripts", "build")
			binDir := filepath.Join(work, "fake-bin")
			for _, dir := range []string{scriptsDev, scriptsPolicy, scriptsBuild, binDir} {
				if err := os.MkdirAll(dir, 0o755); err != nil {
					t.Fatal(err)
				}
			}

			src, err := os.ReadFile(buildScript)
			if err != nil {
				t.Fatal(err)
			}
			stagedBuild := filepath.Join(scriptsDev, "build.sh")
			mustWriteFile(t, stagedBuild, src, 0o755)
			mustWriteFile(t, filepath.Join(scriptsPolicy, "check-runtime-payload.sh"), []byte("#!/bin/sh\nexit 0\n"), 0o755)
			mustWriteFile(t, filepath.Join(scriptsBuild, "attach-runtime-payload.sh"), []byte("#!/bin/sh\nexit 0\n"), 0o755)

			mustWriteFile(t, filepath.Join(binDir, "uname"), []byte(fmt.Sprintf(`#!/bin/sh
case "${1:-}" in
  -s) printf '%%s\n' %q ;;
  -m) printf '%%s\n' %q ;;
  *) exit 1 ;;
esac
`, tc.unameS, tc.unameM)), 0o755)

			goenv := filepath.Join(work, "goenv")
			if tc.persistedCGO != "" {
				mustWriteFile(t, goenv, []byte("CGO_ENABLED="+tc.persistedCGO+"\n"), 0o600)
			}
			envLog := filepath.Join(work, "go-env.log")
			mustWriteFile(t, filepath.Join(binDir, "go"), []byte(fmt.Sprintf(`#!/bin/sh
if [ "${1:-}" = "env" ]; then
  case "${2:-}" in
    GOENV) printf '%%s\n' %q; exit 0 ;;
    CC) printf '%%s\n' %q; exit 0 ;;
    CXX) printf 'g++\n'; exit 0 ;;
    GOOS) printf '%%s\n' %q; exit 0 ;;
    CGO_ENABLED) printf '%%s\n' %q; exit 0 ;;
    CGO_LDFLAGS) printf '%%s\n' %q; exit 0 ;;
  esac
fi
printf 'CGO_ENABLED=%%s\nCGO_LDFLAGS=%%s\nCC=%%s\n' "${CGO_ENABLED:-}" "${CGO_LDFLAGS:-}" "${CC:-}" > %q
`, goenv, tc.goEnvCC, tc.goEnvGOOS, tc.goEnvCGO, tc.goEnvLDFlags, envLog)), 0o755)

			cmd := exec.Command(stagedBuild)
			cmd.Dir = work
			env := map[string]string{
				"PATH":        binDir + string(os.PathListSeparator) + os.Getenv("PATH"),
				"GOOS":        tc.goos,
				"CC":          tc.cc,
				"CXX":         "",
				"CGO_ENABLED": tc.cgoEnabled,
				"CGO_LDFLAGS": tc.existingLDFlags,
			}
			cmd.Env = withEnv(os.Environ(), env)
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("build.sh failed: %v\n%s", err, out)
			}

			logged, err := os.ReadFile(envLog)
			if err != nil {
				t.Fatal(err)
			}
			var gotCGO, gotLDFlags, gotCC string
			for _, line := range strings.Split(strings.TrimSpace(string(logged)), "\n") {
				if val, ok := strings.CutPrefix(line, "CC="); ok {
					gotCC = val
				}
				if val, ok := strings.CutPrefix(line, "CGO_ENABLED="); ok {
					gotCGO = val
				}
				if val, ok := strings.CutPrefix(line, "CGO_LDFLAGS="); ok {
					gotLDFlags = val
				}
			}
			if tc.wantZig {
				driver := tc.cc
				if driver == "" {
					driver = tc.goEnvCC
				}
				if !strings.HasSuffix(gotCC, "zig-filter.sh\" "+driver) {
					t.Fatalf("expected filter in front of %q, got CC=%q", driver, gotCC)
				}
			} else if gotCC != tc.cc {
				t.Fatalf("changed CC from %q to %q", tc.cc, gotCC)
			}
			if gotCGO != tc.wantCGO {
				t.Fatalf("CGO_ENABLED = %q, want %q (log:\n%s)", gotCGO, tc.wantCGO, logged)
			}
			if gotLDFlags != tc.wantLDFlags {
				t.Fatalf("CGO_LDFLAGS = %q, want %q (log:\n%s)", gotLDFlags, tc.wantLDFlags, logged)
			}
			if strings.Contains(gotLDFlags, "exclude-libs") != tc.wantExcludeLibs {
				t.Fatalf("exclude-libs presence = %v, want %v (%q)", strings.Contains(gotLDFlags, "exclude-libs"), tc.wantExcludeLibs, gotLDFlags)
			}
		})
	}
}

func TestDevBuildZigFilterForwardsTargetAndStripsExports(t *testing.T) {
	t.Parallel()
	requireLinuxGateShell(t)
	zig := filepath.Join(t.TempDir(), "fake zig")
	mustWriteFile(t, zig, []byte("#!/bin/sh\nprintf '%s\\n' \"$@\"\n"), 0o755)
	filter := filepath.Join(repoRoot(t), "scripts", "dev", "zig-filter.sh")
	cmd := exec.Command(filter, zig, "cc", "-target", "aarch64-linux-gnu.2.17", "-o", "out file",
		"-rdynamic", "-Wl,--export-dynamic", "-Wl,-E", "-Wl,--exclude-libs=ALL",
		"-Wl,-z,relro,--exclude-libs,ALL,--export-dynamic,-z,now,-E", "input.o")
	out, err := cmd.CombinedOutput()
	want := "cc\n-target\naarch64-linux-gnu.2.17\n-o\nout file\n-Wl,-z,relro,-z,now\ninput.o\n"
	if err != nil || string(out) != want {
		t.Fatalf("Zig launcher returned %v, argv %q, want %q", err, out, want)
	}
}

func TestCheckLinuxDynsymScriptSupportsAllInspectorsAndFailsClosed(t *testing.T) {
	t.Parallel()
	requireLinuxGateShell(t)
	root := repoRoot(t)
	script := filepath.Join(root, "scripts", "policy", "check-linux-dynsym.sh")
	dummyBin := filepath.Join(t.TempDir(), "dws-linux")
	mustWriteFile(t, dummyBin, []byte("ELF"), 0o755)

	t.Run("usage error with no arguments", func(t *testing.T) {
		cmd := exec.Command(script)
		out, err := cmd.CombinedOutput()
		if err == nil || !strings.Contains(string(out), "usage:") {
			t.Fatalf("expected usage exit 2, got err=%v out=%s", err, out)
		}
	})

	t.Run("fails closed when no compatible inspector exists", func(t *testing.T) {
		emptyBin := t.TempDir()
		// Keep POSIX utilities (grep, awk, printf via sh) reachable only via minimal dir.
		for _, util := range []string{"grep", "awk", "wc", "head", "tr", "sed"} {
			if p, err := exec.LookPath(util); err == nil {
				_ = os.Symlink(p, filepath.Join(emptyBin, util))
			}
		}
		cmd := exec.Command("/bin/sh", script, dummyBin)
		cmd.Env = []string{"PATH=" + emptyBin}
		out, err := cmd.CombinedOutput()
		if err == nil || !strings.Contains(string(out), "no compatible Linux ELF dynamic symbol inspector") {
			t.Fatalf("expected fail-closed missing inspector error, got err=%v out=%s", err, out)
		}
	})

	type inspectorFixture struct {
		tool       string
		helpFlag   string
		cleanOut   string
		leakedOut  string
		wantSymbol string
	}
	fixtures := []inspectorFixture{
		{
			tool:     "nm",
			helpFlag: "-D, --dynamic",
			cleanOut: "0000000000100000 T dws_safe_export\n0000000000100010 W runtime_helper@GLIBC_2.17\n",
			leakedOut: strings.Join([]string{
				"0000000000100000 T dws_safe_export",
				"0000000000200000 T OPENSSL_init_crypto",
				"0000000000200010 T EVP_MD_CTX_new",
				"0000000000200020 T CRYPTO_malloc",
				"0000000000200030 T BIO_new_mem_buf",
				"0000000000200040 T X509_verify_cert",
				"0000000000200050 T SSL_CTX_new",
				"0000000000200060 T ERR_get_error",
				"0000000000200070 T ASN1_STRING_length",
				"0000000000200080 T BN_new",
			}, "\n") + "\n",
			wantSymbol: "EVP_MD_CTX_new",
		},
		{
			tool:     "readelf",
			helpFlag: "--dyn-syms",
			cleanOut: strings.Join([]string{
				"Symbol table '.dynsym' contains 4 entries:",
				"   Num:    Value          Size Type    Bind   Vis      Ndx Name",
				"     1: 0000000000000000     0 FUNC    GLOBAL DEFAULT  UND EVP_DigestInit@OPENSSL_3.0.0",
				"     2: 0000000000100000    16 FUNC    LOCAL  DEFAULT   14 OPENSSL_local_helper",
				"     3: 0000000000100010    16 FUNC    GLOBAL HIDDEN    14 SSL_hidden_helper",
				"     4: 0000000000100020    16 FUNC    GLOBAL DEFAULT   14 dws_safe_export",
			}, "\n") + "\n",
			leakedOut: strings.Join([]string{
				"Symbol table '.dynsym' contains 2 entries:",
				"   Num:    Value          Size Type    Bind   Vis      Ndx Name",
				"     1: 0000000000200000    32 FUNC    GLOBAL DEFAULT   14 SSL_CTX_new",
			}, "\n") + "\n",
			wantSymbol: "SSL_CTX_new",
		},
		{
			tool:     "objdump",
			helpFlag: "-T, --dynamic-syms",
			cleanOut: strings.Join([]string{
				"DYNAMIC SYMBOL TABLE:",
				"0000000000000000      DF *UND*  0000000000000000  OPENSSL_3.0.0 EVP_MD_CTX_new",
				"0000000000100000 l    DF .text  0000000000000010  Base          BIO_local_only",
				"0000000000100020 g    DF .text  0000000000000010  .hidden       CRYPTO_hidden",
				"0000000000100030 g    DF .text  0000000000000010  Base          dws_safe_export",
			}, "\n") + "\n",
			leakedOut: strings.Join([]string{
				"DYNAMIC SYMBOL TABLE:",
				"0000000000200000 g    DF .text  0000000000000020  Base          X509_STORE_new",
			}, "\n") + "\n",
			wantSymbol: "X509_STORE_new",
		},
	}

	for _, fx := range fixtures {
		t.Run(fx.tool, func(t *testing.T) {
			binDir := t.TempDir()
			for _, util := range []string{"grep", "awk", "wc", "head", "tr", "sed"} {
				if p, err := exec.LookPath(util); err == nil {
					_ = os.Symlink(p, filepath.Join(binDir, util))
				}
			}
			fakeTool := filepath.Join(binDir, fx.tool)
			mustWriteFile(t, fakeTool, []byte(fmt.Sprintf(`#!/bin/sh
if [ "${1:-}" = "--help" ]; then
  printf '%%s\n' %q
  exit 0
fi
if [ "${FAKE_LEAK:-0}" = "1" ]; then
  printf '%%s' "$FAKE_LEAK_OUT"
else
  printf '%%s' "$FAKE_CLEAN_OUT"
fi
`, fx.helpFlag)), 0o755)

			cleanCmd := exec.Command("/bin/sh", script, dummyBin)
			cleanCmd.Env = []string{
				"PATH=" + binDir,
				"FAKE_LEAK=0",
				"FAKE_CLEAN_OUT=" + fx.cleanOut,
				"FAKE_LEAK_OUT=" + fx.leakedOut,
			}
			cleanOut, err := cleanCmd.CombinedOutput()
			if err != nil {
				t.Fatalf("%s rejected clean symbols: %v\n%s", fx.tool, err, cleanOut)
			}
			if !strings.Contains(string(cleanOut), "passed ("+fx.tool+")") {
				t.Fatalf("%s unexpected pass output: %s", fx.tool, cleanOut)
			}

			leakCmd := exec.Command("/bin/sh", script, dummyBin)
			leakCmd.Env = []string{
				"PATH=" + binDir,
				"FAKE_LEAK=1",
				"FAKE_CLEAN_OUT=" + fx.cleanOut,
				"FAKE_LEAK_OUT=" + fx.leakedOut,
			}
			leakOut, leakErr := leakCmd.CombinedOutput()
			if leakErr == nil || !strings.Contains(string(leakOut), fx.wantSymbol) {
				t.Fatalf("%s failed to reject leaked OpenSSL symbol %q: err=%v out=%s", fx.tool, fx.wantSymbol, leakErr, leakOut)
			}
		})
	}
}

func TestCheckLinuxOfflineSmokeLauncherModesAndAssertions(t *testing.T) {
	t.Parallel()
	requireLinuxGateShell(t)
	root := repoRoot(t)
	script := filepath.Join(root, "scripts", "policy", "check-linux-offline-smoke.sh")

	shellQuote := func(s string) string {
		return "'" + strings.ReplaceAll(s, "'", "'\\''") + "'"
	}

	makeEnvDir := func(t *testing.T, unameS, unshareBehavior, sudoBehavior string, withSetpriv, withJQ, withPython3 bool) string {
		t.Helper()
		binDir := t.TempDir()
		utils := []string{"mktemp", "mkdir", "cp", "chmod", "rm", "env", "head", "true"}
		for _, util := range utils {
			if p, err := exec.LookPath(util); err == nil {
				_ = os.Symlink(p, filepath.Join(binDir, util))
			}
		}
		if withJQ {
			if p, err := exec.LookPath("jq"); err == nil {
				mustWriteFile(t, filepath.Join(binDir, "jq"), []byte("#!/bin/sh\nexec "+shellQuote(p)+" \"$@\"\n"), 0o755)
			}
		}
		if withPython3 {
			if p, err := exec.LookPath("python3"); err == nil {
				mustWriteFile(t, filepath.Join(binDir, "python3"), []byte("#!/bin/sh\nexec "+shellQuote(p)+" \"$@\"\n"), 0o755)
			}
		}
		// Default non-root caller UID/GID so tests behave identically even in
		// containerized CI runners where the host process UID may be 0.
		mustWriteFile(t, filepath.Join(binDir, "id"), []byte(`#!/bin/sh
case "${1:-}" in
  -u) printf '1000\n' ;;
  -g) printf '1000\n' ;;
  *) exit 1 ;;
esac
`), 0o755)
		mustWriteFile(t, filepath.Join(binDir, "uname"), []byte(fmt.Sprintf("#!/bin/sh\nprintf '%%s\\n' %q\n", unameS)), 0o755)
		mustWriteFile(t, filepath.Join(binDir, "unshare"), []byte(fmt.Sprintf(`#!/bin/sh
mode=%q
if [ "${1:-}" = "-Urn" ]; then
  if [ "$mode" != "allow-userns" ]; then
    echo "unshare: Operation not permitted" >&2
    exit 1
  fi
  shift
  exec "$@"
fi
if [ "${1:-}" = "-n" ]; then
  shift
  exec "$@"
fi
exit 2
`, unshareBehavior)), 0o755)
		if sudoBehavior != "absent" {
			mustWriteFile(t, filepath.Join(binDir, "sudo"), []byte(fmt.Sprintf(`#!/bin/sh
if [ %q != "allow" ]; then
  echo "sudo: a password is required" >&2
  exit 1
fi
[ "${1:-}" = "-n" ] && shift
exec "$@"
`, sudoBehavior)), 0o755)
		}
		if withSetpriv {
			mustWriteFile(t, filepath.Join(binDir, "setpriv"), []byte(`#!/bin/sh
while [ "$#" -gt 0 ]; do
  case "$1" in
    --reuid=*|--regid=*|--clear-groups) shift ;;
    *) break ;;
  esac
done
exec "$@"
`), 0o755)
		}
		return binDir
	}

	writeFakeDWS := func(t *testing.T, dir, body string) string {
		t.Helper()
		path := filepath.Join(dir, "dws")
		mustWriteFile(t, path, []byte("#!/bin/sh\n"+body+"\n"), 0o755)
		return path
	}

	healthyBody := `
if [ "${DWS_DISABLE_AGENT_CACHE:-}" != "1" ]; then
  echo "missing DWS_DISABLE_AGENT_CACHE=1" >&2
  exit 9
fi
# Touch a sibling file to prove staging isolates the caller's binary directory.
: > "${0%/*}/.dws-runtime-manifest.json"
printf '%s\n' '{
  "kind": "doctor",
  "checks": [
    {
      "name": "auth",
      "status": "fail",
      "message": "not logged in"
    },
    {
      "name": "runtime_context",
      "status": "warn",
      "message": "Runtime context unavailable",
      "detail": {
        "elapsed_ms": 3001,
        "environment": "online",
        "error_category": "initialization_timeout",
        "payload_version": "20261216",
        "state": "timeout",
        "token_fingerprint": "",
        "token_length": 0
      }
    }
  ]
}'
`

	t.Run("prefers unshare -Urn and isolates binary directory", func(t *testing.T) {
		origDir := t.TempDir()
		dwsBin := writeFakeDWS(t, origDir, healthyBody)
		binDir := makeEnvDir(t, "Linux", "allow-userns", "deny", true, true, true)

		cmd := exec.Command("/bin/sh", script, dwsBin)
		cmd.Env = []string{"PATH=" + binDir, "TMPDIR=" + t.TempDir()}
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("offline smoke failed: %v\n%s", err, out)
		}
		if !strings.Contains(string(out), "mode=unshare-user, exit=0") {
			t.Fatalf("unexpected mode output: %s", out)
		}
		if _, err := os.Stat(filepath.Join(origDir, ".dws-runtime-manifest.json")); !os.IsNotExist(err) {
			t.Fatal("offline smoke dirtied original binary directory instead of staging")
		}
	})

	t.Run("falls back to sudo -n unshare -n setpriv when userns is restricted", func(t *testing.T) {
		dwsBin := writeFakeDWS(t, t.TempDir(), healthyBody)
		binDir := makeEnvDir(t, "Linux", "deny-userns", "allow", true, true, true)

		cmd := exec.Command("/bin/sh", script, dwsBin)
		cmd.Env = []string{"PATH=" + binDir, "TMPDIR=" + t.TempDir()}
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("sudo+setpriv fallback failed: %v\n%s", err, out)
		}
		if !strings.Contains(string(out), "mode=sudo-unshare-setpriv, exit=0") {
			t.Fatalf("unexpected fallback mode: %s", out)
		}
	})

	t.Run("refuses root caller uid 0 without executing binary", func(t *testing.T) {
		markerDir := t.TempDir()
		dwsMarker := filepath.Join(markerDir, "dws-ran.marker")
		unshareMarker := filepath.Join(markerDir, "unshare-ran.marker")
		dwsBin := writeFakeDWS(t, t.TempDir(), fmt.Sprintf(": > %q\n%s", dwsMarker, healthyBody))
		binDir := makeEnvDir(t, "Linux", "allow-userns", "allow", true, true, true)
		mustWriteFile(t, filepath.Join(binDir, "id"), []byte(`#!/bin/sh
case "${1:-}" in
  -u) printf '0\n' ;;
  -g) printf '0\n' ;;
  *) exit 1 ;;
esac
`), 0o755)
		mustWriteFile(t, filepath.Join(binDir, "unshare"), []byte(fmt.Sprintf("#!/bin/sh\n: > %q\nshift\nexec \"$@\"\n", unshareMarker)), 0o755)

		cmd := exec.Command("/bin/sh", script, dwsBin)
		cmd.Env = []string{"PATH=" + binDir, "TMPDIR=" + t.TempDir()}
		out, err := cmd.CombinedOutput()
		if err == nil || !strings.Contains(string(out), "refusing to run offline Linux smoke as root (uid 0)") {
			t.Fatalf("expected root uid 0 refusal, got err=%v out=%s", err, out)
		}
		if _, statErr := os.Stat(dwsMarker); !os.IsNotExist(statErr) {
			t.Fatal("binary under test was started under caller uid 0")
		}
		if _, statErr := os.Stat(unshareMarker); !os.IsNotExist(statErr) {
			t.Fatal("unshare was probed even though caller uid was 0")
		}
	})

	t.Run("refuses root fallback when setpriv is unavailable", func(t *testing.T) {
		marker := filepath.Join(t.TempDir(), "ran-as-root.marker")
		dwsBin := writeFakeDWS(t, t.TempDir(), fmt.Sprintf(": > %q\n%s", marker, healthyBody))
		binDir := makeEnvDir(t, "Linux", "deny-userns", "allow", false, true, true)

		cmd := exec.Command("/bin/sh", script, dwsBin)
		cmd.Env = []string{"PATH=" + binDir, "TMPDIR=" + t.TempDir()}
		out, err := cmd.CombinedOutput()
		if err == nil || !strings.Contains(string(out), "non-root offline network namespace") {
			t.Fatalf("expected non-root refusal without setpriv, got err=%v out=%s", err, out)
		}
		if _, statErr := os.Stat(marker); !os.IsNotExist(statErr) {
			t.Fatal("binary under test was executed as root without setpriv")
		}
	})

	t.Run("fails closed when neither jq nor python3 is available", func(t *testing.T) {
		marker := filepath.Join(t.TempDir(), "ran-without-parser.marker")
		dwsBin := writeFakeDWS(t, t.TempDir(), fmt.Sprintf(": > %q\n%s", marker, healthyBody))
		binDir := makeEnvDir(t, "Linux", "allow-userns", "deny", true, false, false)

		cmd := exec.Command("/bin/sh", script, dwsBin)
		cmd.Env = []string{"PATH=" + binDir, "TMPDIR=" + t.TempDir()}
		out, err := cmd.CombinedOutput()
		if err == nil || !strings.Contains(string(out), "jq or python3 is required") {
			t.Fatalf("expected fail-closed missing JSON parser error, got err=%v out=%s", err, out)
		}
		if _, statErr := os.Stat(marker); !os.IsNotExist(statErr) {
			t.Fatal("binary under test was executed even though neither jq nor python3 is available")
		}
	})

	t.Run("validates runtime_context native execution diagnostics in both jq and python3 branches", func(t *testing.T) {
		type parserMode struct {
			name        string
			withJQ      bool
			withPython3 bool
		}
		var modes []parserMode
		if _, err := exec.LookPath("jq"); err == nil {
			modes = append(modes, parserMode{name: "jq", withJQ: true, withPython3: false})
		}
		if _, err := exec.LookPath("python3"); err == nil {
			modes = append(modes, parserMode{name: "python3", withJQ: false, withPython3: true})
		}
		if len(modes) == 0 {
			t.Fatal("expected jq or python3 to be available in PATH for JSON parser tests")
		}

		diagCases := []struct {
			name     string
			jsonOut  string
			wantPass bool
		}{
			{
				name:     "passes on native ready state",
				jsonOut:  `{"kind":"doctor","checks":[{"name":"runtime_context","status":"pass","detail":{"state":"ready","payload_version":"20261216","environment":"online","token_length":32}}]}`,
				wantPass: true,
			},
			{
				name:     "passes on native ready state with explicit null error_category",
				jsonOut:  `{"kind":"doctor","checks":[{"name":"runtime_context","status":"pass","detail":{"state":"ready","error_category":null,"payload_version":"20261216"}}]}`,
				wantPass: true,
			},
			{
				name:     "passes on valid ready detail even when nested sub-object carries error fields",
				jsonOut:  `{"kind":"doctor","checks":[{"name":"runtime_context","status":"pass","detail":{"state":"ready","payload_version":"20261216","nested":{"state":"unavailable","error_category":"load_failed"}}}]}`,
				wantPass: true,
			},
			{
				name:     "passes on offline initialization_timeout with detail before name",
				jsonOut:  `{"kind":"doctor","checks":[{"detail":{"state":"timeout","error_category":"initialization_timeout","payload_version":"20261216"},"name":"runtime_context","status":"warn"}]}`,
				wantPass: true,
			},
			{
				name:     "passes on offline callback_failed",
				jsonOut:  `{"kind":"doctor","checks":[{"name":"runtime_context","status":"warn","detail":{"state":"error","error_category":"callback_failed","callback_code":-7,"payload_version":"20261216"}}]}`,
				wantPass: true,
			},
			{
				name:     "passes on offline invalid_value callback",
				jsonOut:  `{"kind":"doctor","checks":[{"name":"runtime_context","status":"warn","detail":{"state":"error","error_category":"invalid_value","payload_version":"20261216"}}]}`,
				wantPass: true,
			},
			{
				name:     "rejects payload_unavailable",
				jsonOut:  `{"kind":"doctor","checks":[{"name":"runtime_context","status":"warn","detail":{"state":"unavailable","error_category":"payload_unavailable","payload_version":"20261216"}}]}`,
				wantPass: false,
			},
			{
				name:     "rejects unsupported_platform",
				jsonOut:  `{"kind":"doctor","checks":[{"name":"runtime_context","status":"warn","detail":{"state":"unavailable","error_category":"unsupported_platform","payload_version":"20261216"}}]}`,
				wantPass: false,
			},
			{
				name:     "rejects load_failed",
				jsonOut:  `{"kind":"doctor","checks":[{"name":"runtime_context","status":"warn","detail":{"state":"error","error_category":"load_failed","payload_version":"20261216"}}]}`,
				wantPass: false,
			},
			{
				name:     "rejects symbol_unavailable",
				jsonOut:  `{"kind":"doctor","checks":[{"name":"runtime_context","status":"warn","detail":{"state":"error","error_category":"symbol_unavailable","payload_version":"20261216"}}]}`,
				wantPass: false,
			},
			{
				name:     "rejects binding_failed",
				jsonOut:  `{"kind":"doctor","checks":[{"name":"runtime_context","status":"warn","detail":{"state":"error","error_category":"binding_failed","payload_version":"20261216"}}]}`,
				wantPass: false,
			},
			{
				name:     "rejects initialization_rejected",
				jsonOut:  `{"kind":"doctor","checks":[{"name":"runtime_context","status":"warn","detail":{"state":"error","error_category":"initialization_rejected","payload_version":"20261216"}}]}`,
				wantPass: false,
			},
			{
				name:     "rejects missing detail object",
				jsonOut:  `{"kind":"doctor","checks":[{"name":"runtime_context","status":"warn"}]}`,
				wantPass: false,
			},
			{
				name:     "rejects empty payload_version",
				jsonOut:  `{"kind":"doctor","checks":[{"name":"runtime_context","status":"warn","detail":{"state":"timeout","error_category":"initialization_timeout","payload_version":""}}]}`,
				wantPass: false,
			},
			{
				name:     "rejects payload_unavailable even when sibling check has ready state",
				jsonOut:  `{"kind":"doctor","checks":[{"name":"auth","status":"pass","detail":{"state":"ready","payload_version":"20261216"}},{"name":"runtime_context","status":"warn","detail":{"state":"unavailable","error_category":"payload_unavailable","payload_version":"20261216"}}]}`,
				wantPass: false,
			},
			{
				name:     "rejects nested sub-object spoofing state and payload_version under detail",
				jsonOut:  `{"kind":"doctor","checks":[{"name":"runtime_context","status":"warn","detail":{"state":"unavailable","error_category":"load_failed","nested":{"state":"ready","payload_version":"20261216"}}}]}`,
				wantPass: false,
			},
			{
				name:     "rejects missing top-level payload_version when nested sub-object provides one",
				jsonOut:  `{"kind":"doctor","checks":[{"name":"runtime_context","status":"pass","detail":{"state":"ready","nested":{"payload_version":"20261216"}}}]}`,
				wantPass: false,
			},
			{
				name:     "rejects timeout missing top-level error_category when nested sub-object provides initialization_timeout",
				jsonOut:  `{"kind":"doctor","checks":[{"name":"runtime_context","status":"warn","detail":{"state":"timeout","payload_version":"20261216","nested":{"error_category":"initialization_timeout"}}}]}`,
				wantPass: false,
			},
			{
				name:     "rejects ready state with non-string error_category object",
				jsonOut:  `{"kind":"doctor","checks":[{"name":"runtime_context","status":"warn","detail":{"state":"ready","error_category":{},"payload_version":"20261216"}}]}`,
				wantPass: false,
			},
			{
				name:     "rejects non-string payload_version object",
				jsonOut:  `{"kind":"doctor","checks":[{"name":"runtime_context","status":"pass","detail":{"state":"ready","payload_version":{"v":"20261216"}}}]}`,
				wantPass: false,
			},
			{
				name:     "rejects nested runtime_context name inside non-runtime check",
				jsonOut:  `{"kind":"doctor","checks":[{"name":"auth","meta":{"name":"runtime_context"},"detail":{"state":"ready","payload_version":"20261216"}}]}`,
				wantPass: false,
			},
			{
				name:     "rejects non-standard JSON NaN constant in nested data",
				jsonOut:  `{"kind":"doctor","checks":[{"name":"runtime_context","detail":{"state":"ready","payload_version":"20261216","extra":[NaN]}}]}`,
				wantPass: false,
			},
			{
				name:     "allows literal NaN in a string",
				jsonOut:  `{"kind":"doctor","checks":[{"name":"runtime_context","detail":{"state":"ready","payload_version":"20261216","extra":"NaN"}}]}`,
				wantPass: true,
			},
			{
				name:     "rejects malformed nested JSON syntax even with valid runtime_context fields",
				jsonOut:  `{"kind":"doctor","checks":[{"name":"runtime_context","status":"warn","detail":{"state":"timeout","error_category":"initialization_timeout","payload_version":"20261216","extra":{"bad":}}}]}`,
				wantPass: false,
			},
			{
				name:     "rejects trailing invalid characters after valid doctor JSON",
				jsonOut:  `{"kind":"doctor","checks":[{"name":"runtime_context","status":"pass","detail":{"state":"ready","payload_version":"20261216"}}]} trailing`,
				wantPass: false,
			},
			{
				name:     "rejects trailing second JSON document after valid doctor JSON",
				jsonOut:  `{"kind":"doctor","checks":[{"name":"runtime_context","status":"pass","detail":{"state":"ready","payload_version":"20261216"}}]}{"extra":true}`,
				wantPass: false,
			},
			{
				name:     "rejects trailing comma in doctor JSON",
				jsonOut:  `{"kind":"doctor","checks":[{"name":"runtime_context","status":"pass","detail":{"state":"ready","payload_version":"20261216",}}]}`,
				wantPass: false,
			},
			{
				name:     "rejects top-level JSON array wrapping doctor object",
				jsonOut:  `[{"kind":"doctor","checks":[{"name":"runtime_context","status":"pass","detail":{"state":"ready","payload_version":"20261216"}}]}]`,
				wantPass: false,
			},
		}

		for _, mode := range modes {
			t.Run(mode.name, func(t *testing.T) {
				binDir := makeEnvDir(t, "Linux", "allow-userns", "deny", true, mode.withJQ, mode.withPython3)
				for _, dc := range diagCases {
					t.Run(dc.name, func(t *testing.T) {
						dwsBin := writeFakeDWS(t, t.TempDir(), fmt.Sprintf("printf '%%s\\n' %q", dc.jsonOut))
						cmd := exec.Command("/bin/sh", script, dwsBin)
						cmd.Env = []string{"PATH=" + binDir, "TMPDIR=" + t.TempDir()}
						out, err := cmd.CombinedOutput()
						if dc.wantPass && err != nil {
							t.Fatalf("[%s] expected pass for %s, got err=%v out=%s", mode.name, dc.name, err, out)
						}
						if !dc.wantPass {
							if err == nil {
								t.Fatalf("[%s] expected rejection for %s, but script passed: %s", mode.name, dc.name, out)
							}
							if !strings.Contains(string(out), "parser="+mode.name) {
								t.Fatalf("[%s] expected parser=%s in rejection output, got: %s", mode.name, mode.name, out)
							}
						}
					})
				}
			})
		}
	})

	t.Run("fails on SIGSEGV exit 139", func(t *testing.T) {
		dwsBin := writeFakeDWS(t, t.TempDir(), "exit 139")
		binDir := makeEnvDir(t, "Linux", "allow-userns", "deny", true, true, true)

		cmd := exec.Command("/bin/sh", script, dwsBin)
		cmd.Env = []string{"PATH=" + binDir, "TMPDIR=" + t.TempDir()}
		out, err := cmd.CombinedOutput()
		if err == nil || !strings.Contains(string(out), "exit=139") {
			t.Fatalf("expected exit=139 failure, got err=%v out=%s", err, out)
		}
	})

	t.Run("fails on non-doctor output", func(t *testing.T) {
		dwsBin := writeFakeDWS(t, t.TempDir(), `printf '{"ok":true}\n'`)
		binDir := makeEnvDir(t, "Linux", "allow-userns", "deny", true, true, true)

		cmd := exec.Command("/bin/sh", script, dwsBin)
		cmd.Env = []string{"PATH=" + binDir, "TMPDIR=" + t.TempDir()}
		out, err := cmd.CombinedOutput()
		if err == nil {
			t.Fatalf("expected invalid doctor JSON rejection, got out=%s", out)
		}
	})

	t.Run("fails closed when no netns mode is permitted", func(t *testing.T) {
		dwsBin := writeFakeDWS(t, t.TempDir(), healthyBody)
		binDir := makeEnvDir(t, "Linux", "deny-userns", "deny", true, true, true)

		cmd := exec.Command("/bin/sh", script, dwsBin)
		cmd.Env = []string{"PATH=" + binDir, "TMPDIR=" + t.TempDir()}
		out, err := cmd.CombinedOutput()
		if err == nil || !strings.Contains(string(out), "non-root offline network namespace") {
			t.Fatalf("expected netns fail-closed error, got err=%v out=%s", err, out)
		}
	})

	t.Run("rejects non-Linux host", func(t *testing.T) {
		dwsBin := writeFakeDWS(t, t.TempDir(), healthyBody)
		binDir := makeEnvDir(t, "Darwin", "allow-userns", "deny", true, true, true)

		cmd := exec.Command("/bin/sh", script, dwsBin)
		cmd.Env = []string{"PATH=" + binDir, "TMPDIR=" + t.TempDir()}
		out, err := cmd.CombinedOutput()
		if err == nil || !strings.Contains(string(out), "requires a Linux host") {
			t.Fatalf("expected non-Linux rejection, got err=%v out=%s", err, out)
		}
	})
}

func TestReleaseWorkflowLinuxGateRecoveryCompatibility(t *testing.T) {
	t.Parallel()
	requireLinuxGateShell(t)

	root := repoRoot(t)
	workflowPath := filepath.Join(root, ".github", "workflows", "release.yml")
	data, err := os.ReadFile(workflowPath)
	if err != nil {
		t.Fatalf("ReadFile(%s): %v", workflowPath, err)
	}

	var workflow struct {
		Jobs map[string]struct {
			Steps []struct {
				Name  string            `yaml:"name"`
				Shell string            `yaml:"shell"`
				Env   map[string]string `yaml:"env"`
				Run   string            `yaml:"run"`
			} `yaml:"steps"`
		} `yaml:"jobs"`
	}
	if err := yaml.Unmarshal(data, &workflow); err != nil {
		t.Fatalf("yaml.Unmarshal(release.yml): %v", err)
	}

	releaseJob, ok := workflow.Jobs["release"]
	if !ok {
		t.Fatal("release.yml is missing jobs.release")
	}

	const stepName = "Verify Linux release dynamic symbols and offline sandbox smoke"
	var stepRun, stepShell string
	var stepEnv map[string]string
	found := false
	for _, step := range releaseJob.Steps {
		if step.Name == stepName {
			stepRun = step.Run
			stepShell = step.Shell
			stepEnv = step.Env
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("release.yml jobs.release is missing step %q", stepName)
	}
	if stepShell != "bash" {
		t.Fatalf("step %q shell = %q, want %q", stepName, stepShell, "bash")
	}
	if got := stepEnv["IS_RECOVERY"]; got != "${{ needs.release-contract.outputs.is_recovery }}" {
		t.Fatalf("step %q env.IS_RECOVERY = %q, want recovery output expression", stepName, got)
	}

	writeLinuxTarball := func(t *testing.T, archivePath string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(archivePath), 0o755); err != nil {
			t.Fatal(err)
		}
		f, err := os.Create(archivePath)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		gz := gzip.NewWriter(f)
		tw := tar.NewWriter(gz)
		payload := []byte("#!/bin/sh\nexit 0\n")
		if err := tw.WriteHeader(&tar.Header{
			Name: "dws",
			Mode: 0o755,
			Size: int64(len(payload)),
		}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(payload); err != nil {
			t.Fatal(err)
		}
		if err := tw.Close(); err != nil {
			t.Fatal(err)
		}
		if err := gz.Close(); err != nil {
			t.Fatal(err)
		}
	}

	setupWorkspace := func(t *testing.T, withDynsym, withSmoke bool, smokeMode os.FileMode) (string, string) {
		t.Helper()
		work := t.TempDir()
		writeLinuxTarball(t, filepath.Join(work, "dist", "dws-linux-amd64.tar.gz"))
		writeLinuxTarball(t, filepath.Join(work, "dist", "dws-linux-arm64.tar.gz"))

		logFile := filepath.Join(work, "invocations.log")
		sealed := filepath.Join(work, "scripts", "policy")
		trusted := filepath.Join(work, "tmp", "trusted-release-tooling", "scripts", "policy")
		for _, gate := range []struct {
			file    string
			name    string
			present bool
			mode    os.FileMode
		}{
			{"check-linux-dynsym.sh", "dynsym", withDynsym, 0o755},
			{"check-linux-offline-smoke.sh", "smoke", withSmoke, smokeMode},
		} {
			// The sealed copy must never be run, even for a normal release.
			if gate.present {
				mustWriteFile(t, filepath.Join(sealed, gate.file), []byte("#!/bin/sh\nexit 99\n"), gate.mode)
			}
			body := fmt.Sprintf("#!/bin/sh\nprintf '%s:%%s\\n' \"$1\" >> %q\n", gate.name, logFile)
			mustWriteFile(t, filepath.Join(trusted, gate.file), []byte(body), 0o755)
		}
		return work, logFile
	}

	runStep := func(work, isRecovery, releaseCommit string) ([]byte, error) {
		cmd := exec.Command("bash", "-c", stepRun)
		cmd.Dir = work
		cmd.Env = withEnv(os.Environ(), map[string]string{
			"GITHUB_WORKSPACE": work,
			"IS_RECOVERY":      isRecovery,
			"RELEASE_COMMIT":   releaseCommit,
		})
		return cmd.CombinedOutput()
	}

	t.Run("recovery on historical sealed commit predating both scripts skips cleanly", func(t *testing.T) {
		work, _ := setupWorkspace(t, false, false, 0o755)
		out, err := runStep(work, "true", "0123456789abcdef0123456789abcdef01234567")
		if err != nil {
			t.Fatalf("expected recovery skip to succeed, got err=%v out=%s", err, out)
		}
		if !strings.Contains(string(out), "Skipping Linux .dynsym and offline sandbox smoke during release recovery") ||
			!strings.Contains(string(out), "0123456789abcdef0123456789abcdef01234567") {
			t.Fatalf("unexpected recovery skip message: %s", out)
		}
	})

	t.Run("normal release fails closed when both scripts are missing", func(t *testing.T) {
		work, _ := setupWorkspace(t, false, false, 0o755)
		out, err := runStep(work, "false", "0123456789abcdef0123456789abcdef01234567")
		if err == nil || !strings.Contains(string(out), "missing required Linux release verification scripts") {
			t.Fatalf("expected normal release missing-script failure, got err=%v out=%s", err, out)
		}
	})

	for _, mode := range []struct {
		name       string
		isRecovery string
	}{
		{name: "recovery runs both gates when sealed commit includes both scripts", isRecovery: "true"},
		{name: "normal release runs both gates when both scripts are present", isRecovery: "false"},
	} {
		t.Run(mode.name, func(t *testing.T) {
			work, logFile := setupWorkspace(t, true, true, 0o755)
			out, err := runStep(work, mode.isRecovery, "abcdefabcdefabcdefabcdefabcdefabcdefabcd")
			if err != nil {
				t.Fatalf("expected gate execution to succeed, got err=%v out=%s", err, out)
			}
			loggedBytes, err := os.ReadFile(logFile)
			if err != nil {
				t.Fatalf("ReadFile(%s): %v", logFile, err)
			}
			lines := strings.Split(strings.TrimSpace(string(loggedBytes)), "\n")
			if len(lines) != 3 {
				t.Fatalf("expected 3 gate invocations (2 dynsym + 1 smoke), got %d:\n%s", len(lines), loggedBytes)
			}
			if !strings.HasPrefix(lines[0], "dynsym:") || !strings.HasSuffix(lines[0], "/amd64/dws") {
				t.Fatalf("first invocation = %q, want dynsym on /amd64/dws", lines[0])
			}
			if !strings.HasPrefix(lines[1], "dynsym:") || !strings.HasSuffix(lines[1], "/arm64/dws") {
				t.Fatalf("second invocation = %q, want dynsym on /arm64/dws", lines[1])
			}
			if !strings.HasPrefix(lines[2], "smoke:") || !strings.HasSuffix(lines[2], "/amd64/dws") {
				t.Fatalf("third invocation = %q, want smoke on /amd64/dws", lines[2])
			}
		})
	}

	t.Run("recovery fails closed when only check-linux-dynsym.sh exists", func(t *testing.T) {
		work, _ := setupWorkspace(t, true, false, 0o755)
		out, err := runStep(work, "true", "abcdefabcdefabcdefabcdefabcdefabcdefabcd")
		if err == nil || !strings.Contains(string(out), "incomplete Linux release verification scripts") {
			t.Fatalf("expected incomplete-script failure when smoke script is missing, got err=%v out=%s", err, out)
		}
	})

	t.Run("recovery fails closed when only check-linux-offline-smoke.sh exists", func(t *testing.T) {
		work, _ := setupWorkspace(t, false, true, 0o755)
		out, err := runStep(work, "true", "abcdefabcdefabcdefabcdefabcdefabcdefabcd")
		if err == nil || !strings.Contains(string(out), "incomplete Linux release verification scripts") {
			t.Fatalf("expected incomplete-script failure when dynsym script is missing, got err=%v out=%s", err, out)
		}
	})

	t.Run("recovery fails closed when a present gate script is not executable", func(t *testing.T) {
		work, _ := setupWorkspace(t, true, true, 0o644)
		out, err := runStep(work, "true", "abcdefabcdefabcdefabcdefabcdefabcdefabcd")
		if err == nil || !strings.Contains(string(out), "is not executable") {
			t.Fatalf("expected non-executable gate script failure, got err=%v out=%s", err, out)
		}
	})

	for _, tc := range []struct {
		name    string
		mode    string
		missing bool
		want    string
	}{
		{"missing trusted smoke in recovery", "true", true, "incomplete Linux release verification scripts"},
		{"non-executable trusted smoke on release", "false", false, "is not executable"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			work, logFile := setupWorkspace(t, true, true, 0o755)
			smoke := filepath.Join(work, "tmp", "trusted-release-tooling", "scripts", "policy", "check-linux-offline-smoke.sh")
			var err error
			if tc.missing {
				err = os.Remove(smoke)
			} else {
				err = os.Chmod(smoke, 0o644)
			}
			if err != nil {
				t.Fatal(err)
			}
			out, err := runStep(work, tc.mode, "abcdefabcdefabcdefabcdefabcdefabcdefabcd")
			if err == nil || !strings.Contains(string(out), tc.want) {
				t.Fatalf("expected trusted tooling failure, got err=%v out=%s", err, out)
			}
			if _, err := os.Stat(logFile); !os.IsNotExist(err) {
				t.Fatal("ran a gate before checking the entire trusted pair")
			}
		})
	}
}
