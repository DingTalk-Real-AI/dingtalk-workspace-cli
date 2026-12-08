package app

import (
	"context"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/execctx"
	"github.com/spf13/cobra"
	"strings"
	"testing"
)

func TestRequestImageURLIsNotAHostPath(t *testing.T) {
	for _, value := range []string{"https://example.invalid/cover.png", "local.png"} {
		cmd := &cobra.Command{Use: "fixture"}
		cmd.Flags().String("image", "", "")
		if err := cmd.Flags().Set("image", value); err != nil {
			t.Fatal(err)
		}
		cmd.SetContext(execctx.With(context.Background(), &execctx.Context{Mode: execctx.ModeServer, FS: execctx.FSContext{Mode: execctx.FSModeDisabled}}))
		err := prepareRequestFiles(cmd)
		if strings.HasPrefix(value, "https:") {
			got, _ := cmd.Flags().GetString("image")
			if err != nil || got != value {
				t.Fatalf("URL rewritten: %q %v", got, err)
			}
		} else if err == nil {
			t.Fatal("disabled local image accepted")
		}
	}
}
