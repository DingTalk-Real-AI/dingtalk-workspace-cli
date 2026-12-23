package app

import (
	"context"
	"encoding/json"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/execctx"
	"strings"
	"testing"
)

func TestAllCommandsRetiredChatPreservesFailureContract(t *testing.T) {
	r := NewServerRuntime()
	defer r.Close(context.Background())
	if _, err := NewServerBackend(r, 1<<20); err != nil {
		t.Fatal(err)
	}
	response := ExecuteRequest(context.Background(), ExecRequest{Runtime: r, Argv: []string{"chat", "thread", "promote"}, ExecCtx: &execctx.Context{Auth: execctx.AuthContext{AccessToken: "fixture"}}})
	if !json.Valid([]byte(response.Stdout)) || !strings.Contains(response.Stderr, "deprecated") || response.ExitCode != 3 || !strings.Contains(response.Stdout, "command_retired") || strings.Contains(response.Stderr, "internal panic") {
		t.Fatalf("%+v", response)
	}
}

func TestAllCommandsAdmissionReadsTrailingConfirmation(t *testing.T) {
	leaf := &admissionNode{path: "dws fixture write", flags: map[string]bool{"--title": true}, children: map[string]*admissionNode{}, confirm: true}
	root := &admissionNode{path: "dws", children: map[string]*admissionNode{"fixture": {path: "dws fixture", children: map[string]*admissionNode{"write": leaf}}}}
	for _, args := range [][]string{{"fixture", "write", "positional", "--yes"}, {"fixture", "write", "positional", "--yes=1"}, {"fixture", "write", "--title", "example", "--yes"}} {
		got, yes, _ := root.resolve(args)
		if got != leaf || !yes {
			t.Fatalf("%v: path=%s yes=%v", args, got.path, yes)
		}
	}
	_, yes, _ := root.resolve([]string{"fixture", "write", "positional", "--yes=false"})
	if yes {
		t.Fatal("false confirmation accepted")
	}
	_, yes, _ = root.resolve([]string{"fixture", "write", "--title", "--yes"})
	if yes {
		t.Fatal("flag value treated as confirmation")
	}
}
