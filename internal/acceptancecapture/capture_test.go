package acceptancecapture

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/helpers"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/pkg/edition"
	"github.com/spf13/cobra"
)

type fixtureCaller struct{}

func (*fixtureCaller) Format() string { return "json" }
func (*fixtureCaller) DryRun() bool   { return false }
func (*fixtureCaller) Fields() string { return "" }
func (*fixtureCaller) JQ() string     { return "" }
func (*fixtureCaller) CallTool(context.Context, string, string, map[string]any) (*edition.ToolResult, error) {
	return &edition.ToolResult{Content: []edition.ContentBlock{{Type: "text", Text: `{"success":true}`}}}, nil
}

type contextMarker struct{}

func TestCapturePreservesExecutionAndContext(t *testing.T) {
	directory := t.TempDir()
	EnableForTest(directory, "fixture")
	input := filepath.Join(t.TempDir(), "input.txt")
	if err := os.WriteFile(input, []byte("owned"), 0600); err != nil {
		t.Fatal(err)
	}
	original := &fixtureCaller{}
	root := &cobra.Command{Use: "dws"}
	leaf := &cobra.Command{Use: "fixture", RunE: func(cmd *cobra.Command, _ []string) error {
		cmd.SetContext(context.WithValue(cmd.Context(), contextMarker{}, "preserved"))
		_, err := helpers.Caller(cmd.Context()).CallTool(cmd.Context(), "fixture", "read_fixture", map[string]any{"id": "one"})
		return err
	}}
	leaf.Flags().String("file", "", "")
	root.AddCommand(leaf)
	root.SetContext(helpers.WithCaller(context.Background(), original))
	root.SetArgs([]string{"fixture", "--file", input})
	if err := corecmd.ExecuteForTest(root); err != nil {
		t.Fatal(err)
	}
	if leaf.Context().Value(contextMarker{}) != "preserved" {
		t.Fatal("observer discarded execution context")
	}
	if helpers.Caller(leaf.Context()) != original {
		t.Fatal("observer caller leaked")
	}
	files, err := os.ReadDir(directory)
	if err != nil || len(files) != 1 {
		t.Fatalf("captures=%d %v", len(files), err)
	}
	raw, err := os.ReadFile(filepath.Join(directory, files[0].Name()))
	if err != nil {
		t.Fatal(err)
	}
	var captured frame
	if err = json.Unmarshal(raw, &captured); err != nil {
		t.Fatal(err)
	}
	if captured.Path != "fixture" || len(captured.Calls) != 1 || string(captured.Files["input.txt"]) != "owned" {
		t.Fatalf("%+v", captured)
	}
}
