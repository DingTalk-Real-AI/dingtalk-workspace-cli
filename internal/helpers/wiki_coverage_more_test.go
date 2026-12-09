package helpers

import (
	"context"
	stderrors "errors"
	"io"
	"os"
	"strings"
	"testing"

	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/spf13/cobra"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
)

func TestCrossPlatformCoverageProxyParseValidationBoundary(t *testing.T) {
	for _, tc := range []struct {
		name         string
		handlerError error
	}{
		{name: "raw parser fallback"},
		{name: "API error", handlerError: apperrors.NewAPI("upstream")},
		{name: "canceled", handlerError: context.Canceled},
		{name: "deadline", handlerError: context.DeadlineExceeded},
	} {
		t.Run(tc.name, func(t *testing.T) {
			businessCalls, handlerCalls := 0, 0
			proxy := proxySubCmd("proxy", "doc", "read", nil)
			doc := &cobra.Command{Use: "doc"}
			read := &cobra.Command{Use: "read", RunE: func(*cobra.Command, []string) error {
				businessCalls++
				return nil
			}}
			read.SetFlagErrorFunc(func(cmd *cobra.Command, err error) error {
				handlerCalls++
				if cmd != read {
					t.Fatal("wrong parser command")
				}
				return tc.handlerError
			})
			doc.AddCommand(read)
			root := newProxyTestRoot(proxy, doc)
			root.SetOut(GetFormatter().w)
			root.SetErr(GetFormatter().errW)
			root.SilenceErrors = true
			root.SilenceUsage = true
			if err := corecmd.PrepareCommandTree(root); err != nil {
				t.Fatal(err)
			}
			root.SetArgs([]string{"proxy", "--unknown"})
			_, err := root.ExecuteC()
			if tc.handlerError != nil {
				if err != tc.handlerError {
					t.Fatalf("handler error identity changed: %v", err)
				}
			} else {
				var typed *apperrors.Error
				if !stderrors.As(err, &typed) || typed.Category != apperrors.CategoryValidation || typed.ExitCode() != 3 {
					t.Fatalf("expected validation/3, got %T %v", err, err)
				}
			}
			if businessCalls != 0 || handlerCalls != 1 {
				t.Fatalf("business=%d handler=%d", businessCalls, handlerCalls)
			}
		})
	}
}

func newProxyTestRoot(proxy *cobra.Command, target *cobra.Command) *cobra.Command {
	root := &cobra.Command{Use: "dws"}
	root.AddCommand(proxy)
	if target != nil {
		root.AddCommand(target)
	}
	return root
}

func TestCrossPlatformCoverageProxySubCommandCoverage(t *testing.T) {
	t.Run("missing product", func(t *testing.T) {
		proxy := proxySubCmd("proxy", "doc", "read", nil)
		newProxyTestRoot(proxy, nil)
		if err := proxy.RunE(proxy, nil); err == nil {
			t.Fatal("missing product returned nil")
		}
	})
	t.Run("missing nested path", func(t *testing.T) {
		proxy := proxySubCmd("proxy", "doc", "block missing", nil)
		doc := &cobra.Command{Use: "doc"}
		doc.AddCommand(&cobra.Command{Use: "block"})
		newProxyTestRoot(proxy, doc)
		if err := proxy.RunE(proxy, nil); err == nil {
			t.Fatal("missing nested path returned nil")
		}
	})
	t.Run("disable parsing RunE", func(t *testing.T) {
		var got []string
		proxy := proxySubCmd("proxy", "doc", "block read", map[string]string{"old": "new"})
		doc := &cobra.Command{Use: "doc"}
		block := &cobra.Command{Use: "block"}
		read := &cobra.Command{Use: "read", DisableFlagParsing: true, RunE: func(_ *cobra.Command, args []string) error {
			got = append([]string(nil), args...)
			return nil
		}}
		block.AddCommand(read)
		doc.AddCommand(block)
		newProxyTestRoot(proxy, doc)
		args := []string{"value", "--old=x", "--old", "y", "--other=z"}
		if err := proxy.RunE(proxy, args); err != nil {
			t.Fatal(err)
		}
		if strings.Join(got, " ") != "value --new=x --new y --other=z" {
			t.Fatalf("renamed args = %v", got)
		}
	})
	t.Run("disable parsing Run", func(t *testing.T) {
		called := false
		proxy := proxySubCmd("proxy", "doc", "raw", nil)
		doc := &cobra.Command{Use: "doc"}
		doc.AddCommand(&cobra.Command{Use: "raw", DisableFlagParsing: true, Run: func(*cobra.Command, []string) { called = true }})
		newProxyTestRoot(proxy, doc)
		if err := proxy.RunE(proxy, []string{"x"}); err != nil || !called {
			t.Fatalf("error=%v called=%v", err, called)
		}
	})
	t.Run("parsed RunE", func(t *testing.T) {
		called := false
		proxy := proxySubCmd("proxy", "doc", "read", nil)
		doc := &cobra.Command{Use: "doc"}
		read := &cobra.Command{Use: "read", RunE: func(cmd *cobra.Command, args []string) error {
			called = cmd.Flags().Lookup("name").Value.String() == "value" && len(args) == 1
			return nil
		}}
		read.Flags().String("name", "", "")
		doc.AddCommand(read)
		newProxyTestRoot(proxy, doc)
		if err := proxy.RunE(proxy, []string{"--name", "value", "arg"}); err != nil || !called {
			t.Fatalf("error=%v called=%v", err, called)
		}
	})
	t.Run("parsed Run and parse error", func(t *testing.T) {
		called := false
		proxy := proxySubCmd("proxy", "doc", "read", nil)
		doc := &cobra.Command{Use: "doc"}
		read := &cobra.Command{Use: "read", Run: func(*cobra.Command, []string) { called = true }}
		read.Flags().String("known", "", "")
		doc.AddCommand(read)
		newProxyTestRoot(proxy, doc)
		if err := proxy.RunE(proxy, []string{"--unknown"}); err == nil {
			t.Fatal("parse error returned nil")
		}
		if err := proxy.RunE(proxy, []string{"--known", "x"}); err != nil || !called {
			t.Fatalf("error=%v called=%v", err, called)
		}
	})
	t.Run("target itself and no runner", func(t *testing.T) {
		proxy := proxySubCmd("proxy", "doc", "", nil)
		doc := &cobra.Command{Use: "doc"}
		newProxyTestRoot(proxy, doc)
		if err := proxy.RunE(proxy, nil); err == nil {
			t.Fatal("runner-less target returned nil")
		}
	})
}

func executeWikiEdge(t *testing.T, args ...string) error {
	t.Helper()
	_, err := executeWikiEdgeWithCaller(t, args...)
	return err
}

func executeWikiEdgeWithCaller(t *testing.T, args ...string) (*scriptedToolCaller, error) {
	t.Helper()
	oldDeps := deps
	oldArgs := os.Args
	caller := &scriptedToolCaller{}
	InitDeps(caller)
	deps.Out.w = io.Discard
	deps.Out.errW = io.Discard
	t.Cleanup(func() {
		deps = oldDeps
		os.Args = oldArgs
	})
	root := newWikiCommand()
	installExampleGlobalFlags(root)
	root.SilenceErrors = true
	root.SilenceUsage = true
	root.SetOut(GetFormatter().w)
	root.SetErr(GetFormatter().errW)
	root.SetIn(os.Stdin)
	root.SetArgs(args)
	os.Args = append([]string{"dws", "wiki"}, args...)
	return caller, corecmd.ExecuteForTest(root)
}

func TestCrossPlatformCoverageWikiRoutingAndValidationEdges(t *testing.T) {
	for _, args := range [][]string{
		{"space", "list", "--type", "orgSpace", "--limit", "3", "--cursor", "next"},
		{"space", "list", "--type", "mySpace", "--limit", "not-a-number"},
		{"space", "search", "--type", "myWikiSpace"},
		{"feed", "list", "--workspace", "space"},
		{"feed", "list", "--workspace", "space", "--limit", "3", "--cursor", "next", "--exclude-file"},
		{"feed", "list", "--workspace-id", "space", "--page-token", "next"},
	} {
		if err := executeWikiEdge(t, args...); err != nil {
			t.Fatalf("Execute(%v): %v", args, err)
		}
	}
	for _, args := range [][]string{
		{"node", "list", "--workspace", "space", "--folder", "123"},
		{"node", "create", "--workspace", "space", "--name", "name", "--folder", "123"},
		{"node", "copy", "--workspace", "space", "--node", "node", "--folder", "123"},
		{"node", "move", "--workspace", "space", "--node", "node", "--folder", "123"},
		{"feed", "list"},
	} {
		if err := executeWikiEdge(t, args...); err == nil {
			t.Fatalf("Execute(%v) returned nil", args)
		}
	}
}

func TestCrossPlatformCoverageWikiMemberAddRejectsOwner(t *testing.T) {
	caller, err := executeWikiEdgeWithCaller(t, "member", "add", "--workspace", "space", "--users", "u1", "--role", "OWNER")
	if err == nil || !strings.Contains(strings.ToUpper(err.Error()), "OWNER") {
		t.Fatalf("member add OWNER error = %v, want local OWNER rejection", err)
	}
	var appErr *apperrors.Error
	if !stderrors.As(err, &appErr) || appErr.Category != apperrors.CategoryValidation {
		t.Fatalf("member add OWNER error = %#v, want validation category", err)
	}
	if caller.calls != 0 {
		t.Fatalf("member add OWNER made %d remote calls, want 0", caller.calls)
	}
}

func TestCrossPlatformCoverageWikiDeleteCancellationEdges(t *testing.T) {
	oldStdin := os.Stdin
	t.Cleanup(func() { os.Stdin = oldStdin })
	for _, args := range [][]string{
		{"space", "delete", "--workspace", "space"},
		{"node", "delete", "--workspace", "space", "--node", "node"},
	} {
		stdin, err := os.CreateTemp(t.TempDir(), "stdin")
		if err != nil {
			t.Fatal(err)
		}
		_, _ = stdin.WriteString("no\n")
		_, _ = stdin.Seek(0, 0)
		os.Stdin = stdin
		err = executeWikiEdge(t, args...)
		// Contract ConfirmSafety returns a typed cancel error (not silent nil).
		if err == nil || !strings.Contains(err.Error(), "用户取消了操作") {
			t.Fatalf("cancel %v: error = %v, want 用户取消了操作", args, err)
		}
		_ = stdin.Close()
	}
}
