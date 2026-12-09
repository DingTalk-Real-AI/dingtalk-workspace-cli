package execctx

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

func TestContextSnapshotAndEnvironment(t *testing.T) {
	t.Setenv("EXECCTX_HOST_SENTINEL", "host")
	input := &Context{Mode: ModeServer, Argv: []string{"one"}, Auth: AuthContext{AllowLocalFallback: true}, IO: IOStreams{IsTTY: true}}
	ctx := With(nil, input)
	input.Argv[0] = "changed"
	input.Mode = ModeCLI
	got, ok := From(ctx)
	if !ok || !IsServerMode(ctx) || got.Auth.AllowLocalFallback || IsInteractive(ctx) || got.Argv[0] != "one" {
		t.Fatal("snapshot or fail-closed invariants lost")
	}
	if _, found := LookupEnv(ctx, "EXECCTX_HOST_SENTINEL"); found {
		t.Fatal("host environment leaked")
	}
	if value, _ := LookupEnv(context.Background(), "EXECCTX_HOST_SENTINEL"); value != "host" {
		t.Fatal("CLI fallback changed")
	}
	if _, ok := From(nil); ok {
		t.Fatal("nil context")
	}
	if With(ctx, nil) != ctx {
		t.Fatal("nil With changed parent")
	}
	cli := With(ctx, &Context{Mode: ModeCLI, IO: IOStreams{IsTTY: true}, Env: func(key string) (string, bool) { return "custom", key == "custom" }})
	if !IsInteractive(cli) {
		t.Fatal("CLI tty lost")
	}
	if value, _ := LookupEnv(cli, "EXECCTX_HOST_SENTINEL"); value != "host" {
		t.Fatal("CLI missing key must fall back")
	}
	if value, _ := LookupEnv(cli, "custom"); value != "custom" {
		t.Fatal("lookup ignored")
	}
	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, found := LookupEnv(ctx, "EXECCTX_HOST_SENTINEL"); found {
				t.Error("concurrent fallback")
			}
			args := Argv(ctx)
			args[0] = "private"
		}()
	}
	wg.Wait()
	if Argv(ctx)[0] != "one" {
		t.Fatal("Argv alias")
	}
}

func TestResolvePathModesAndSymlinkEscape(t *testing.T) {
	root, outside := t.TempDir(), t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "inside"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "escape")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if err := os.Symlink(filepath.Join(root, "inside"), filepath.Join(root, "safe")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outside, "missing"), filepath.Join(root, "broken")); err != nil {
		t.Fatal(err)
	}
	for _, mode := range []FSMode{FSModeJailed, FSModeEphemeral} {
		ctx := With(nil, &Context{Mode: ModeServer, FS: FSContext{Mode: mode, AllowedRoot: root, WorkDir: root}})
		for _, raw := range []string{"", "../escape", outside, filepath.Join(outside, "new/file"), "escape/new/file", "broken/new"} {
			if _, err := ResolvePath(ctx, raw); err == nil {
				t.Errorf("%s accepted %q", mode, raw)
			}
		}
		for _, raw := range []string{"inside", "safe/new/file", ".hidden", "..allowed"} {
			if _, err := ResolvePath(ctx, raw); err != nil {
				t.Errorf("%s rejected %q: %v", mode, raw, err)
			}
		}
		ctx = With(nil, &Context{Mode: ModeServer, FS: FSContext{Mode: mode, AllowedRoot: root, WorkDir: outside}})
		if _, err := ResolvePath(ctx, root); err == nil {
			t.Fatal("out-of-bounds cwd accepted")
		}
	}
	for _, mode := range []FSMode{"", FSModeDisabled, FSModeHostNative} {
		ctx := With(nil, &Context{Mode: ModeServer, FS: FSContext{Mode: mode}})
		_, err := ResolvePath(ctx, "anything")
		var typed *PathError
		if !errors.As(err, &typed) || typed.Code != "FS_ACCESS_DISABLED" {
			t.Fatalf("mode %s: %v", mode, err)
		}
	}
	cli := With(nil, &Context{Mode: ModeCLI, FS: FSContext{Mode: FSModeHostNative, WorkDir: root}})
	if got, err := ResolvePath(cli, "file"); err != nil || got != filepath.Join(root, "file") {
		t.Fatalf("CLI path %q %v", got, err)
	}
	for _, fs := range []FSContext{{Mode: "unknown"}, {Mode: FSModeJailed, AllowedRoot: "relative"}, {Mode: FSModeJailed, AllowedRoot: filepath.Join(root, "missing")}} {
		if _, err := ResolvePath(With(nil, &Context{Mode: ModeServer, FS: fs}), "file"); err == nil {
			t.Fatal("invalid FS accepted")
		}
	}
}

func TestRequestDisplayPathKeepsUserSpelling(t *testing.T) {
	root := t.TempDir()
	ctx := With(context.Background(), &Context{Mode: ModeServer, PathLabels: map[string]PathLabel{
		"file":      {Original: "./report.pdf", Resolved: filepath.Join(root, "report.pdf")},
		"directory": {Original: ".", Resolved: root},
	}})
	if got := DisplayPath(ctx, "file", filepath.Join(root, "report.pdf")); got != "./report.pdf" {
		t.Fatal(got)
	}
	if got := DisplayPath(ctx, "directory", filepath.Join(root, "report.pdf")); got != "report.pdf" {
		t.Fatal(got)
	}
	outside := filepath.Join(t.TempDir(), "report.pdf")
	if got := DisplayPath(ctx, "directory", outside); got != outside {
		t.Fatal("outside presentation rewritten")
	}
	if got := DisplayPath(context.Background(), "file", "input"); got != "input" {
		t.Fatal(got)
	}
}
