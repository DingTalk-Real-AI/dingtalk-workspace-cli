package scripts_test

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestZigCompilerWrappersAreExecutableSingleTokenAndForwardArgs(t *testing.T) {
	t.Parallel()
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
			unameS:          "Linux",
			unameM:          "x86_64",
			goEnvGOOS:       "linux",
			goEnvCGO:        "0",
			wantCGO:         "0",
			wantLDFlags:     "",
			wantExcludeLibs: false,
		},
		{
			name:            "darwin default CGO never injects exclude-libs",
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

			envLog := filepath.Join(work, "go-env.log")
			mustWriteFile(t, filepath.Join(binDir, "go"), []byte(fmt.Sprintf(`#!/bin/sh
if [ "${1:-}" = "env" ]; then
  case "${2:-}" in
    GOOS) printf '%%s\n' %q; exit 0 ;;
    CGO_ENABLED) printf '%%s\n' %q; exit 0 ;;
    CGO_LDFLAGS) printf '%%s\n' %q; exit 0 ;;
  esac
fi
printf 'CGO_ENABLED=%%s\nCGO_LDFLAGS=%%s\n' "${CGO_ENABLED:-}" "${CGO_LDFLAGS:-}" > %q
`, tc.goEnvGOOS, tc.goEnvCGO, tc.goEnvLDFlags, envLog)), 0o755)

			cmd := exec.Command(stagedBuild)
			cmd.Dir = work
			env := map[string]string{
				"PATH":        binDir + string(os.PathListSeparator) + os.Getenv("PATH"),
				"GOOS":        tc.goos,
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
			var gotCGO, gotLDFlags string
			for _, line := range strings.Split(strings.TrimSpace(string(logged)), "\n") {
				if val, ok := strings.CutPrefix(line, "CGO_ENABLED="); ok {
					gotCGO = val
				}
				if val, ok := strings.CutPrefix(line, "CGO_LDFLAGS="); ok {
					gotLDFlags = val
				}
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

func TestCheckLinuxDynsymScriptSupportsAllInspectorsAndFailsClosed(t *testing.T) {
	t.Parallel()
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
	root := repoRoot(t)
	script := filepath.Join(root, "scripts", "policy", "check-linux-offline-smoke.sh")

	makeEnvDir := func(t *testing.T, unameS, unshareBehavior, sudoBehavior string, withSetpriv, withJQ bool) string {
		t.Helper()
		binDir := t.TempDir()
		utils := []string{"mktemp", "mkdir", "cp", "chmod", "rm", "env", "head", "grep", "true", "awk", "tr"}
		if withJQ {
			utils = append(utils, "jq")
		}
		for _, util := range utils {
			if p, err := exec.LookPath(util); err == nil {
				_ = os.Symlink(p, filepath.Join(binDir, util))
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
		binDir := makeEnvDir(t, "Linux", "allow-userns", "deny", true, true)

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
		binDir := makeEnvDir(t, "Linux", "deny-userns", "allow", true, true)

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
		binDir := makeEnvDir(t, "Linux", "allow-userns", "allow", true, true)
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
		binDir := makeEnvDir(t, "Linux", "deny-userns", "allow", false, true)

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

	t.Run("validates runtime_context native execution diagnostics in both jq and posix branches", func(t *testing.T) {
		hasJQ := false
		if _, err := exec.LookPath("jq"); err == nil {
			hasJQ = true
		}
		modes := []struct {
			name   string
			withJQ bool
		}{
			{name: "posix", withJQ: false},
		}
		if hasJQ {
			modes = append(modes, struct {
				name   string
				withJQ bool
			}{name: "jq", withJQ: true})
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
		}

		for _, mode := range modes {
			t.Run(mode.name, func(t *testing.T) {
				binDir := makeEnvDir(t, "Linux", "allow-userns", "deny", true, mode.withJQ)
				for _, dc := range diagCases {
					t.Run(dc.name, func(t *testing.T) {
						dwsBin := writeFakeDWS(t, t.TempDir(), fmt.Sprintf("printf '%%s\\n' %q", dc.jsonOut))
						cmd := exec.Command("/bin/sh", script, dwsBin)
						cmd.Env = []string{"PATH=" + binDir, "TMPDIR=" + t.TempDir()}
						out, err := cmd.CombinedOutput()
						if dc.wantPass && err != nil {
							t.Fatalf("[%s] expected pass for %s, got err=%v out=%s", mode.name, dc.name, err, out)
						}
						if !dc.wantPass && err == nil {
							t.Fatalf("[%s] expected rejection for %s, but script passed: %s", mode.name, dc.name, out)
						}
					})
				}
			})
		}
	})

	t.Run("fails on SIGSEGV exit 139", func(t *testing.T) {
		dwsBin := writeFakeDWS(t, t.TempDir(), "exit 139")
		binDir := makeEnvDir(t, "Linux", "allow-userns", "deny", true, true)

		cmd := exec.Command("/bin/sh", script, dwsBin)
		cmd.Env = []string{"PATH=" + binDir, "TMPDIR=" + t.TempDir()}
		out, err := cmd.CombinedOutput()
		if err == nil || !strings.Contains(string(out), "exit=139") {
			t.Fatalf("expected exit=139 failure, got err=%v out=%s", err, out)
		}
	})

	t.Run("fails on non-doctor output", func(t *testing.T) {
		dwsBin := writeFakeDWS(t, t.TempDir(), `printf '{"ok":true}\n'`)
		binDir := makeEnvDir(t, "Linux", "allow-userns", "deny", true, true)

		cmd := exec.Command("/bin/sh", script, dwsBin)
		cmd.Env = []string{"PATH=" + binDir, "TMPDIR=" + t.TempDir()}
		out, err := cmd.CombinedOutput()
		if err == nil {
			t.Fatalf("expected invalid doctor JSON rejection, got out=%s", out)
		}
	})

	t.Run("fails closed when no netns mode is permitted", func(t *testing.T) {
		dwsBin := writeFakeDWS(t, t.TempDir(), healthyBody)
		binDir := makeEnvDir(t, "Linux", "deny-userns", "deny", true, true)

		cmd := exec.Command("/bin/sh", script, dwsBin)
		cmd.Env = []string{"PATH=" + binDir, "TMPDIR=" + t.TempDir()}
		out, err := cmd.CombinedOutput()
		if err == nil || !strings.Contains(string(out), "non-root offline network namespace") {
			t.Fatalf("expected netns fail-closed error, got err=%v out=%s", err, out)
		}
	})

	t.Run("rejects non-Linux host", func(t *testing.T) {
		dwsBin := writeFakeDWS(t, t.TempDir(), healthyBody)
		binDir := makeEnvDir(t, "Darwin", "allow-userns", "deny", true, true)

		cmd := exec.Command("/bin/sh", script, dwsBin)
		cmd.Env = []string{"PATH=" + binDir, "TMPDIR=" + t.TempDir()}
		out, err := cmd.CombinedOutput()
		if err == nil || !strings.Contains(string(out), "requires a Linux host") {
			t.Fatalf("expected non-Linux rejection, got err=%v out=%s", err, out)
		}
	})
}
