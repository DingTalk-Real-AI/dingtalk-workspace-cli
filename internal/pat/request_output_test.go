package pat

import (
	"bytes"
	"context"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/execctx"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/pkg/edition"
	"github.com/spf13/cobra"
	"strings"
	"testing"
)

func TestRequestPATResultUsesCommandWriter(t *testing.T) {
	var out bytes.Buffer
	cmd := &cobra.Command{Use: "fixture"}
	cmd.SetOut(&out)
	cmd.Flags().String("format", "json", "")
	_ = cmd.Flags().Set("format", "json")
	cmd.SetContext(execctx.With(context.Background(), &execctx.Context{Mode: execctx.ModeServer}))
	if err := handleToolResult(cmd, nil, patText(`{"success":true,"data":{"allGranted":true,"selectedScopes":[]}}`)); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), `"success":true`) {
		t.Fatalf("request output=%q", out.String())
	}
	t.Setenv("DINGTALK_SESSION_ID", "host-sentinel")
	if got := resolveSessionIDFromEnv(cmd.Context()); got != "" {
		t.Fatalf("host session leaked: %q", got)
	}
}

func TestRequestPATIdentityDoesNotChangeHostEnvironment(t *testing.T) {
	t.Setenv(agentCodeEnv, "host-agent")
	t.Setenv(sessionIDEnvDingtalk, "host-session")
	ctx := execctx.With(context.Background(), &execctx.Context{Mode: execctx.ModeServer})
	request := patRequestContext(ctx, "request-agent", "request-session")
	ec, _ := execctx.From(request)
	if ec.Trace.AgentCode != "request-agent" || ec.Trace.SessionID != "request-session" {
		t.Fatal("request identity missing")
	}
	original, _ := execctx.From(ctx)
	if original.Trace.AgentCode != "" || original.Trace.SessionID != "" {
		t.Fatal("parent context changed")
	}
	_, err := withPATContextEnv("request-agent", "request-session", func() (*edition.ToolResult, error) {
		if value, _ := execctx.LookupEnv(context.Background(), agentCodeEnv); value != "host-agent" {
			t.Fatal("host agent overwritten")
		}
		if value, _ := execctx.LookupEnv(context.Background(), sessionIDEnvDingtalk); value != "host-session" {
			t.Fatal("host session overwritten")
		}
		return nil, nil
	}, request)
	if err != nil {
		t.Fatal(err)
	}
}
