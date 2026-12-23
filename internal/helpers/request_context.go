package helpers

import (
	"context"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd/contractfinal"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/execctx"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/pkg/edition"
	"github.com/spf13/cobra"
)

type callerKey struct{}

// CommandContext also supports historical embeddings that invoke RunE directly
// without Cobra ExecuteContext. It never uses process argv to infer a product.
func CommandContext(cmd *cobra.Command) context.Context {
	if cmd == nil {
		return context.Background()
	}
	ctx := cmd.Context()
	if ctx == nil {
		ctx = context.Background()
	}
	ec := execctx.Context{Mode: execctx.ModeCLI, Auth: execctx.AuthContext{AllowLocalFallback: true}}
	previous, exists := execctx.From(ctx)
	if exists {
		ec = *previous
	}
	canonical := cmd.CommandPath()
	known := false
	for _, part := range strings.Fields(canonical) {
		if _, ok := cmdToProduct[part]; ok {
			known = true
		}
	}
	if !known {
		if final, ok := contractfinal.RuntimeContractFinal(cmd); ok && final.Identity != nil {
			canonical = final.Identity.ProductID + " " + canonical
			known = true
		}
	}
	if !known && ec.CommandPath != "" {
		canonical = ec.CommandPath
	}
	if exists && ec.CommandPath == canonical && ec.IO.Out != nil {
		return ctx
	}
	ec.CommandPath = canonical
	if ec.Mode != execctx.ModeServer {
		f := Out(cmd)
		ec.IO = execctx.IOStreams{In: cmd.InOrStdin(), Out: f.w, Err: cmd.ErrOrStderr()}
	}
	ec.Yes = corecmd.BoolFlag(cmd, "yes")
	ctx = execctx.With(ctx, &ec)
	cmd.SetContext(ctx)
	return ctx
}

func WithCaller(ctx context.Context, caller edition.ToolCaller) context.Context {
	return context.WithValue(ctx, callerKey{}, caller)
}

// Caller never reads legacy deps in Server mode, including when injection is
// missing. CLI callers retain their historical optional capabilities unchanged.
func Caller(ctx context.Context) edition.ToolCaller {
	if ctx != nil {
		if c, ok := ctx.Value(callerKey{}).(edition.ToolCaller); ok {
			return c
		}
	}
	if execctx.IsServerMode(ctx) {
		return unavailableCaller{}
	}
	return GetCaller()
}

type contextAwareToolCaller struct{ edition.ToolCaller }

func (c contextAwareToolCaller) CallTool(ctx context.Context, product, tool string, args map[string]any) (*edition.ToolResult, error) {
	if scoped, ok := ctx.Value(callerKey{}).(edition.ToolCaller); ok {
		return scoped.CallTool(ctx, product, tool, args)
	}
	if execctx.IsServerMode(ctx) || c.ToolCaller == nil {
		return nil, fmt.Errorf("request caller is not configured")
	}
	return c.ToolCaller.CallTool(ctx, product, tool, args)
}
func (c contextAwareToolCaller) CallReadTool(ctx context.Context, product, tool string, args map[string]any) (*edition.ToolResult, error) {
	if scoped, ok := Caller(ctx).(edition.ReadToolCaller); ok {
		return scoped.CallReadTool(ctx, product, tool, args)
	}
	return nil, fmt.Errorf("read caller is not configured")
}
func (c contextAwareToolCaller) AccessToken(ctx context.Context) (string, error) {
	if scoped, ok := Caller(ctx).(edition.AccessTokenCaller); ok {
		return scoped.AccessToken(ctx)
	}
	return "", fmt.Errorf("token caller is not configured")
}

type unavailableCaller struct{}

func (unavailableCaller) CallTool(context.Context, string, string, map[string]any) (*edition.ToolResult, error) {
	return nil, fmt.Errorf("request caller is not configured")
}
func (unavailableCaller) Format() string { return "json" }
func (unavailableCaller) Fields() string { return "" }
func (unavailableCaller) JQ() string     { return "" }
func (unavailableCaller) DryRun() bool   { return false }

func Out(cmd *cobra.Command) *Formatter {
	if cmd == nil {
		return OutContext(context.Background())
	}
	f := OutContext(cmd.Context())
	f.w, f.errW = cmd.OutOrStdout(), cmd.ErrOrStderr()
	// Preserve explicitly injected legacy writers in older embedding/tests.
	if !execctx.IsServerMode(cmd.Context()) && deps != nil && deps.Out != nil {
		if f.w == os.Stdout {
			f.w = deps.Out.w
		}
		if f.errW == os.Stderr {
			f.errW = deps.Out.errW
		}
	}
	return f
}
func OutContext(ctx context.Context) *Formatter {
	if ec, ok := execctx.From(ctx); ok {
		out, err := ec.IO.Out, ec.IO.Err
		if out == nil {
			out = io.Discard
		}
		if err == nil {
			err = io.Discard
		}
		if ec.Mode != execctx.ModeServer && deps != nil && deps.Out != nil {
			if out == os.Stdout {
				out = deps.Out.w
			}
			if err == os.Stderr {
				err = deps.Out.errW
			}
		}
		return &Formatter{w: out, errW: err, caller: Caller(ctx)}
	}
	f := GetFormatter()
	copy := *f
	copy.caller = Caller(ctx)
	return &copy
}

// Bind even standalone helper trees to their real command, without process argv.
// This also preserves embedding callers' SetOut/SetErr and metadata-only leaves.
func bindCommandInvocation(cmd *cobra.Command) {
	if cmd == nil {
		return
	}
	for _, child := range cmd.Commands() {
		bindCommandInvocation(child)
	}
	if cmd.RunE == nil || cmd.Annotations["dws.internal.execctx-bound"] == "true" {
		return
	}
	if cmd.Annotations == nil {
		cmd.Annotations = map[string]string{}
	}
	cmd.Annotations["dws.internal.execctx-bound"] = "true"
	inner := cmd.RunE
	cmd.RunE = func(current *cobra.Command, args []string) error {
		ctx := current.Context()
		ec := execctx.Context{Mode: execctx.ModeCLI, Auth: execctx.AuthContext{AllowLocalFallback: true}}
		if existing, ok := execctx.From(ctx); ok {
			ec = *existing
		}
		previousPath := ec.CommandPath
		ec.CommandPath = current.CommandPath()
		known := false
		for _, part := range strings.Fields(ec.CommandPath) {
			if _, ok := cmdToProduct[part]; ok {
				known = true
			}
		}
		if !known {
			if final, ok := contractfinal.RuntimeContractFinal(current); ok && final.Identity != nil {
				ec.CommandPath = final.Identity.ProductID + " " + ec.CommandPath
			} else if previousPath != "" {
				ec.CommandPath = previousPath
			}
		}
		if ec.Mode != execctx.ModeServer {
			formatter := Out(current)
			ec.IO = execctx.IOStreams{In: current.InOrStdin(), Out: formatter.w, Err: current.ErrOrStderr()}
		}
		ec.Yes = corecmd.BoolFlag(current, "yes")
		current.SetContext(execctx.With(ctx, &ec))
		return inner(current, args)
	}
}

func diagnosticContext(contexts ...context.Context) context.Context {
	if len(contexts) > 0 && contexts[0] != nil {
		return contexts[0]
	}
	return context.Background()
}
func diagnosticWriter(contexts ...context.Context) io.Writer {
	return execctx.ErrorWriter(diagnosticContext(contexts...))
}

func commandDiagnosticContext(cmd *cobra.Command) context.Context {
	ctx := CommandContext(cmd)
	ec, _ := execctx.From(ctx)
	copy := *ec
	copy.IO.Err = cmd.ErrOrStderr()
	return execctx.With(ctx, &copy)
}
