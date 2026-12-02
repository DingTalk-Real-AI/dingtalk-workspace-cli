package app

import (
	"context"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/execctx"
	"io"
	"testing"
)

// BenchmarkNewRequestRootCommand measures the existing declaration-only full
// tree. It is a baseline, not a claim that a request execution root exists yet.
func BenchmarkNewRequestRootCommand(b *testing.B) {
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		root := NewSchemaSourceRootCommand(context.Background())
		if root == nil {
			b.Fatal("nil declaration root")
		}
	}
}

// BenchmarkExecuteDryRun includes construction of a fresh, extension-free
// runtime tree. Setup is isolated from the developer's profiles and telemetry.
func BenchmarkExecuteDryRun(b *testing.B) {
	b.Setenv("DWS_CONFIG_DIR", b.TempDir())
	b.Setenv("HOME", b.TempDir())
	b.Setenv("DO_NOT_TRACK", "1")
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		root := newRootCommandWithEngine(context.Background(), nil, false, false)
		root.SetOut(io.Discard)
		root.SetErr(io.Discard)
		root.SetIn(&emptyBenchmarkInput{})
		root.SetArgs([]string{"--dry-run", "todo", "task", "create", "--title", "server-baseline", "--executors", "benchmark-user"})
		if err := root.Execute(); err != nil {
			b.Fatal(err)
		}
	}
}

type emptyBenchmarkInput struct{}

func (*emptyBenchmarkInput) Read([]byte) (int, error) { return 0, io.EOF }

// BenchmarkServerRoutedTree measures a fresh isolated raw-service tree. The
// complete declaration benchmark above remains the CLI/Schema contract baseline.
func BenchmarkServerRoutedTree(b *testing.B) {
	runtime := NewServerRuntime()
	defer runtime.Close(context.Background())
	ctx := execctx.With(context.Background(), &execctx.Context{Mode: execctx.ModeServer})
	ctx = context.WithValue(ctx, requestRouteKey{}, "todo")
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		root := newRootCommandWithMode(ctx, runtime.engine, false, true, false)
		if root == nil {
			b.Fatal("nil routed root")
		}
	}
}
