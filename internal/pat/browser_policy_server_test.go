package pat

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/execctx"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/testseam"
)

func TestBrowserPolicyRequestFilesystemIsolation(t *testing.T) {
	host := t.TempDir()
	sentinel := []byte(`{"default":{"openBrowser":true}}`)
	if err := os.WriteFile(filepath.Join(host, browserPolicyFile), sentinel, 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DWS_CONFIG_DIR", host)
	testseam.Swap(t, &patPolicyReadFile, func(string) ([]byte, error) { t.Fatal("request consulted host policy reader"); return nil, nil })
	for _, mode := range []execctx.FSMode{execctx.FSModeJailed, execctx.FSModeEphemeral, execctx.FSModeDisabled} {
		t.Run(string(mode), func(t *testing.T) {
			root := t.TempDir()
			ctx := execctx.With(context.Background(), &execctx.Context{Mode: execctx.ModeServer, FS: execctx.FSContext{Mode: mode, WorkDir: root, AllowedRoot: root}})
			got, err := SetRequestBrowserPolicy(ctx, "", false)
			if mode == execctx.FSModeDisabled {
				if err == nil || !strings.Contains(err.Error(), "FS_ACCESS_DISABLED") {
					t.Fatalf("disabled: %v", err)
				}
				if _, err := os.Stat(filepath.Join(root, browserPolicyFile)); !os.IsNotExist(err) {
					t.Fatal("disabled request wrote a file")
				}
			} else {
				if err != nil || got.OpenBrowser {
					t.Fatalf("write: %+v %v", got, err)
				}
				stored, err := ReadRequestBrowserPolicy(ctx, "")
				if err != nil || stored.OpenBrowser {
					t.Fatalf("readback: %+v %v", stored, err)
				}
				if _, err := os.Stat(filepath.Join(root, browserPolicyFile)); err != nil {
					t.Fatal(err)
				}
			}
			data, err := os.ReadFile(filepath.Join(host, browserPolicyFile))
			if err != nil || string(data) != string(sentinel) {
				t.Fatal("host sentinel changed")
			}
		})
	}
}

func TestBrowserPolicyRequestRejectsSymlinkEscape(t *testing.T) {
	root, outside := t.TempDir(), t.TempDir()
	if err := os.Symlink(filepath.Join(outside, "policy.json"), filepath.Join(root, browserPolicyFile)); err != nil {
		t.Skip(err)
	}
	ctx := execctx.With(context.Background(), &execctx.Context{Mode: execctx.ModeServer, FS: execctx.FSContext{Mode: execctx.FSModeJailed, WorkDir: root, AllowedRoot: root}})
	if _, err := SetRequestBrowserPolicy(ctx, "", true); err == nil {
		t.Fatal("symlink escape allowed")
	}
	if _, err := os.Stat(filepath.Join(outside, "policy.json")); !os.IsNotExist(err) {
		t.Fatal("outside write")
	}
}
