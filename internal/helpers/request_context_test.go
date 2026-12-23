package helpers

import (
	"context"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/execctx"
	"github.com/spf13/cobra"
	"os"
	"strings"
)

// Old CLI fixture argv is explicitly snapshotted at the test boundary. Runtime
// product routing no longer reads or writes process argv.
func legacyTestContext() context.Context {
	return execctx.With(context.Background(), &execctx.Context{
		Mode: execctx.ModeCLI, FilePutTimeout: FilePutClientTimeout(), Yes: strings.Contains(strings.Join(os.Args[1:], " "), "--yes"), Argv: append([]string(nil), os.Args[1:]...), CommandPath: strings.Join(os.Args[1:], " "),
		Auth: execctx.AuthContext{AllowLocalFallback: true}, IO: execctx.IOStreams{In: os.Stdin, Out: os.Stdout, Err: os.Stderr},
	})
}

func legacyCommand(cmd *cobra.Command) *cobra.Command {
	cmd.SetContext(legacyTestContext())
	return cmd
}
