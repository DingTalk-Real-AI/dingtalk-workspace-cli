package corecmd

import (
	"context"
	"testing"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/execctx"
	"github.com/spf13/cobra"
)

func TestRequestFlagEnvironmentAndContextTransform(t *testing.T) {
	t.Setenv("FLAG_ENV", "host-sentinel")
	cmd := &cobra.Command{Use: "fixture"}
	cmd.SetContext(execctx.With(context.Background(), &execctx.Context{Mode: execctx.ModeServer, Trace: execctx.TraceContext{RequestID: "request"}, Env: execctx.FilterEnv(map[string]string{"FLAG_ENV": "request-value"}, []string{"FLAG_ENV"})}))
	flags := []FlagSpec{{Name: "value", EnvVar: "FLAG_ENV", TransformContext: func(ctx context.Context, raw string) (any, error) {
		ec, _ := execctx.From(ctx)
		return ec.Trace.RequestID + ":" + raw, nil
	}}}
	RegisterFlags(cmd, flags)
	args, err := BuildArgs(cmd, flags)
	if err != nil || args["value"] != "request:request-value" {
		t.Fatal(args, err)
	}
	cmd.SetContext(execctx.With(context.Background(), &execctx.Context{Mode: execctx.ModeServer}))
	if value := EffectiveValue(cmd, flags[0]); value != "" {
		t.Fatal("host env fallback", value)
	}
}
