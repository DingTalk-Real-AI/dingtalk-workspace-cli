package corecmd

import (
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/execctx"
	"github.com/spf13/cobra"
)

// Install before exposing a prepared tree, so bare and managed leaves share
// the same explicit command/stream context, including standalone embeddings.
func bindExecutionContext(cmd *cobra.Command) {
	if cmd.RunE == nil {
		return
	}
	inner := cmd.RunE
	cmd.RunE = func(current *cobra.Command, args []string) error {
		ec := execctx.Context{Mode: execctx.ModeCLI, Auth: execctx.AuthContext{AllowLocalFallback: true}}
		if previous, ok := execctx.From(current.Context()); ok {
			ec = *previous
		}
		if ec.Mode == execctx.ModeServer || ec.CommandPath == "" {
			ec.CommandPath = current.CommandPath()
		}
		if ec.Mode != execctx.ModeServer {
			ec.IO = execctx.IOStreams{In: current.InOrStdin(), Out: current.OutOrStdout(), Err: current.ErrOrStderr()}
		}
		ec.Yes = BoolFlag(current, "yes")
		current.SetContext(execctx.With(current.Context(), &ec))
		return inner(current, args)
	}
}
