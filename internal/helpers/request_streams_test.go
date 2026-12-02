package helpers

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/execctx"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/testseam"
	"github.com/fatih/color"
	"github.com/spf13/cobra"
)

func TestRequestDiagnosticStreamsConcurrent(t *testing.T) {
	t.Setenv("DWS_DUMP_RAW", "1")
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { reader.Close(); writer.Close() })
	testseam.Swap(t, &os.Stderr, writer)
	testseam.Swap(t, &os.Stdout, writer)
	testseam.Swap(t, &color.Output, io.Writer(writer))
	processOutput := make(chan []byte, 1)
	go func() { data, _ := io.ReadAll(reader); processOutput <- data }()
	const n = 100
	outputs := make([]bytes.Buffer, n)
	stdouts := make([]bytes.Buffer, n)
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			marker := fmt.Sprintf("<tenant:%03d>", i)
			ec := &execctx.Context{Mode: execctx.ModeServer, IO: execctx.IOStreams{Out: &stdouts[i], Err: &outputs[i]}}
			ctx := execctx.With(context.Background(), ec)
			cmd := &cobra.Command{Use: "fixture"}
			cmd.SetContext(ctx)
			cmd.SetErr(&outputs[i])
			cmd.SetOut(&stdouts[i])
			addJsonMLFlags(cmd)
			if _, err := prepareJsonMLBody(cmd, `{"jsonml":["fragment",{},["p",{},["span",{},"ok"]]]}`); err != nil {
				t.Error(err)
			}
			emitFixNotes([]string{marker}, commandDiagnosticContext(cmd))
			if _, err := mergeUpdateBlock(fmt.Sprintf(`{%q:1}`, marker), map[string]any{marker: 2}, commandDiagnosticContext(cmd)); err != nil {
				t.Error(err)
			}
			dumpRawToolResponse("todo", "get_task", "RAW-SECRET-MUST-NOT-LEAK", ctx)
			dryctx := WithCaller(ctx, diagnosticDryRunCaller{})
			if err := printDriveDepthDryRun(dryctx, driveDepthRoute{toolName: "list-fixture"}, map[string]any{"marker": fmt.Sprintf("tenant-%03d!", i)}, 1); err != nil {
				t.Error(err)
			}
			cmd.SetContext(dryctx)
			if err := todoListAutoPage(cmd, "1", 40); err != nil {
				t.Error(err)
			}
		}(i)
	}
	wg.Wait()
	writer.Close()
	if data := <-processOutput; len(data) != 0 {
		t.Fatalf("process stderr received request diagnostics: %s", data)
	}
	for i := range outputs {
		text := outputs[i].String()
		if !strings.Contains(stdouts[i].String(), fmt.Sprintf("tenant-%03d!", i)) || !strings.Contains(stdouts[i].String(), "DRY-RUN") {
			t.Fatalf("missing stdout %d: %s", i, stdouts[i].String())
		}
		for j := 0; j < n; j++ {
			if j != i && strings.Contains(stdouts[i].String(), fmt.Sprintf("tenant-%03d!", j)) {
				t.Fatal("stdout cross talk")
			}
		}
		if !strings.Contains(text, fmt.Sprintf("<tenant:%03d>", i)) || !strings.Contains(text, "fragment 只读容器") {
			t.Fatalf("missing request diagnostics %d: %s", i, text)
		}
		if strings.Contains(text, "RAW-SECRET") {
			t.Fatal("host raw-dump setting escaped request Env isolation")
		}
		for j := 0; j < n; j++ {
			if j != i && strings.Contains(text, fmt.Sprintf("<tenant:%03d>", j)) {
				t.Fatalf("cross-request output %d/%d", i, j)
			}
		}
	}
}

type diagnosticDryRunCaller struct{ unavailableCaller }

func (diagnosticDryRunCaller) Format() string { return "table" }
func (diagnosticDryRunCaller) DryRun() bool   { return true }
