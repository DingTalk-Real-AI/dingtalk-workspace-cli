package aitable

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/execctx"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/testseam"
)

func TestRequestTaskStorageAndIdentity(t *testing.T) {
	root := t.TempDir()
	rt := boundaryRuntime(t, ChartsCreate, nil, nil, &upsertByKeyCaller{})
	ec := &execctx.Context{Mode: execctx.ModeServer, Auth: execctx.AuthContext{CorpID: "corp", UserID: "user", AccessToken: "token"}, FS: execctx.FSContext{Mode: execctx.FSModeJailed, AllowedRoot: root, WorkDir: root}, Routing: execctx.RoutingContext{Override: "https://trusted.invalid"}}
	rt.Command().SetContext(execctx.With(context.Background(), ec))
	testseam.Swap(t, &aitableTaskAbsPath, func(string) (string, error) { t.Fatal("host absolute-path seam used"); return "", nil })
	testseam.Swap(t, &aitableTaskWriteJSON, func(string, []byte) error { t.Fatal("host checkpoint writer used"); return nil })
	identity, err := buildPlanIdentity(rt)
	if err != nil || identity == "" {
		t.Fatalf("identity=%q err=%v", identity, err)
	}
	ec.Auth.UserID = "other"
	rt.Command().SetContext(execctx.With(context.Background(), ec))
	other, err := buildPlanIdentity(rt)
	if err != nil || other == identity {
		t.Fatal("request identity not bound")
	}
	ctx := rt.Command().Context()
	if err := taskWriteJSON(ctx, "state.json", []byte(`{"value":"owned"}`)); err != nil {
		t.Fatal(err)
	}
	var value map[string]string
	if err := readAitableTaskFile("state.json", &value, ctx); err != nil || value["value"] != "owned" {
		t.Fatalf("read=%v err=%v", value, err)
	}
	first, err := taskLock(ctx, "state.lock")
	if err != nil {
		t.Fatal(err)
	}
	if second, err := taskLock(ctx, "state.lock"); err == nil {
		second.Close()
		t.Fatal("concurrent lock acquired")
	}
	first.Close()
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(root, "escape")); err != nil {
		t.Skip(err)
	}
	if err := taskWriteJSON(ctx, "escape/state.json", []byte(`{}`)); err == nil {
		t.Fatal("symlink escape accepted")
	}
	if _, err := taskLock(ctx, "../outside.lock"); err == nil {
		t.Fatal("lock escaped jail")
	}
	ec.FS.Mode = execctx.FSModeDisabled
	ctx = execctx.With(context.Background(), ec)
	if err := taskWriteJSON(ctx, "state.json", []byte(`{}`)); err == nil {
		t.Fatal("disabled write allowed")
	}
	if err := readAitableTaskFile("state.json", &value, ctx); err == nil {
		t.Fatal("disabled read allowed")
	}
	if _, err := taskLock(ctx, "state.lock"); err == nil {
		t.Fatal("disabled lock allowed")
	}
}
