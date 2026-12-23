package app

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/cli"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/execctx"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/executor"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/netpolicy"
	"github.com/spf13/cobra"
)

func TestServerContextDirectoryBoundary(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "example.txt"), []byte("test"), 0600); err != nil {
		t.Fatal(err)
	}
	ctx := execctx.With(context.Background(), &execctx.Context{Mode: execctx.ModeServer, FS: execctx.FSContext{Mode: execctx.FSModeEphemeral, AllowedRoot: dir, WorkDir: dir}})
	files, err := contextUploadDirectoryFilesForContext(ctx, ".")
	if err != nil || len(files) != 1 || files[0] != "example.txt" {
		t.Fatalf("%v %v", files, err)
	}
	if _, err := contextUploadDirectoryFilesForContext(ctx, filepath.Dir(dir)); err == nil {
		t.Fatal("directory escape")
	}
}

func TestServerGrayNeverUsesHostGrant(t *testing.T) {
	cmd := &cobra.Command{Use: "restricted", Annotations: map[string]string{cli.GrayProduct: "restricted"}}
	cmd.SetContext(execctx.With(context.Background(), &execctx.Context{Mode: execctx.ModeServer}))
	if err := cli.CheckGrayExecution(cmd, requestGrayAccess); err == nil {
		t.Fatal("missing request identity accepted")
	}
	if grants, err := requestGrayAccess(cmd, cli.GrayCached); err != nil || len(grants.Products) != 0 || len(grants.Commands) != 0 {
		t.Fatal("unexpected local grant")
	}
}

func TestServerNoStoredTokenPrefetch(t *testing.T) {
	ctx := execctx.With(context.Background(), &execctx.Context{Mode: execctx.ModeServer})
	if (&runtimeRunner{}).shouldPrefetchStoredToken(ctx, executor.Invocation{}, true) {
		t.Fatal("server must not prefetch host credentials")
	}
}

func TestServerGrayUsesRequestNetworkPolicy(t *testing.T) {
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Host != "gray.invalid" || r.Header.Get("x-user-access-token") != "fixture" {
			t.Error("unexpected gray request")
		}
		w.Write([]byte(`{"grayProducts":["ec"],"grayCommands":[],"ttlSeconds":60}`))
	}))
	defer proxy.Close()
	policy, err := netpolicy.Resolve(netpolicy.Settings{}, netpolicy.Overrides{Proxy: &proxy.URL}, netpolicy.Environment{})
	if err != nil {
		t.Fatal(err)
	}
	defer policy.CloseIdleConnections()
	ctx := netpolicy.WithPolicy(context.Background(), policy)
	ctx = execctx.With(ctx, &execctx.Context{Mode: execctx.ModeServer, HTTPTransport: &http.Transport{}})
	grants, err := fetchGray(ctx, "http://gray.invalid/cli/dws/gray", "fixture")
	if err != nil || len(grants.Products) != 1 || grants.Products[0] != "ec" {
		t.Fatalf("request policy ignored: %v", err)
	}
}

func TestServerMissingReadSelectorsAreValidationErrors(t *testing.T) {
	runtime := NewServerRuntime()
	defer runtime.Close(context.Background())
	for _, argv := range [][]string{
		{"wiki", "space", "search"}, {"mail", "user", "search"}, {"chat", "+conversation-info"},
		{"chat", "conversation-info"}, {"chat", "message", "list-by-sender"},
	} {
		ec := &execctx.Context{Auth: execctx.AuthContext{AccessToken: "fixture"}}
		result := ExecuteRequest(context.Background(), ExecRequest{Runtime: runtime, Argv: argv, ExecCtx: ec})
		if result.ExitCode != 3 {
			t.Errorf("%v: want validation, got %d", argv, result.ExitCode)
		}
	}
}
