package execctx

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestFilteredEnvironmentHardDenyAndSnapshot(t *testing.T) {
	keys := []string{"DWS_PROXY", "DWS_NO_PROXY", "DWS_CA_BUNDLE", "HTTP_PROXY", "HTTPS_PROXY", "NO_PROXY", "ALL_PROXY", "DWS_TRUSTED_DOMAINS", "DWS_ALLOW_HTTP_ENDPOINTS", "HOME", "USERPROFILE", "XDG_CONFIG_HOME", "DWS_CONFIG_DIR", "DWS_CACHE_DIR", "DWS_KEYCHAIN_SECRET", "PATH", "DWS_TOKEN", "DWS_CLIENT_ID", "DWS_CLIENT_SECRET", "https_proxy"}
	values := map[string]string{"SAFE": "original"}
	for _, key := range keys {
		values[key] = "poison"
	}
	env := FilterEnv(values, append(keys, "SAFE"))
	values["SAFE"] = "mutated"
	ctx := With(context.Background(), &Context{Mode: ModeServer, Env: env})
	for _, key := range keys {
		if value, ok := LookupEnv(ctx, key); ok || value != "" {
			t.Errorf("accepted %s", key)
		}
	}
	if value, _ := LookupEnv(ctx, "SAFE"); value != "original" {
		t.Fatal("not a snapshot")
	}
	t.Setenv("HOST_SENTINEL", "secret")
	if _, ok := LookupEnv(ctx, "HOST_SENTINEL"); ok {
		t.Fatal("host fallback")
	}
}

func TestRootedFileOperations(t *testing.T) {
	root, outside := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "sentinel"), []byte("host"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "escape")); err != nil {
		t.Fatal(err)
	}
	for _, mode := range []FSMode{FSModeJailed, FSModeEphemeral, FSModeDisabled} {
		ctx := With(context.Background(), &Context{Mode: ModeServer, FS: FSContext{Mode: mode, AllowedRoot: root, WorkDir: root}})
		for _, path := range []string{"../sentinel", filepath.Join(outside, "sentinel"), "escape/sentinel"} {
			if _, err := ReadFile(ctx, path); err == nil {
				t.Errorf("%s read escape %s", mode, path)
			}
			if err := WriteFile(ctx, path, []byte("overwrite"), 0600); err == nil {
				t.Errorf("%s write escape %s", mode, path)
			}
		}
		err := WriteFile(ctx, "inside", []byte("request"), 0600)
		if mode == FSModeDisabled {
			if err == nil {
				t.Fatal("disabled write")
			}
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		data, err := ReadFile(ctx, "inside")
		if err != nil || string(data) != "request" {
			t.Fatal(string(data), err)
		}
	}
	data, _ := os.ReadFile(filepath.Join(outside, "sentinel"))
	if string(data) != "host" {
		t.Fatal("outside changed")
	}
}

func TestRequestRenameRejectsOutsideTarget(t *testing.T) {
	root := t.TempDir()
	ctx := With(context.Background(), &Context{Mode: ModeServer, FS: FSContext{Mode: FSModeJailed, AllowedRoot: root, WorkDir: root}})
	if err := WriteFile(ctx, "source", []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := Rename(ctx, "source", filepath.Join(t.TempDir(), "outside")); err == nil {
		t.Fatal("outside rename allowed")
	}
	if err := Rename(ctx, "source", "target"); err != nil {
		t.Fatal(err)
	}
	if b, err := ReadFile(ctx, "target"); err != nil || string(b) != "fixture" {
		t.Fatalf("%q %v", b, err)
	}
}
