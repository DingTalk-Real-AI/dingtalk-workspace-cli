package app

import (
	"context"
	"io"
	"testing"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
)

func TestServeInvalidFlagsAreValidation(t *testing.T) {
	for _, args := range [][]string{{"--max-concurrency", "0"}, {"--default-timeout", "invalid"}, {"--max-timeout", "1s"}, {"--fs-mode", "jailed"}, {"--fs-mode", "host-native"}, {"--max-request-bytes", "0"}, {"--max-output-bytes", "-1"}, {"--shutdown-timeout", "0s"}, {"unexpected"}} {
		cmd := newServeCommand()
		cmd.SetOut(io.Discard)
		cmd.SetErr(io.Discard)
		cmd.SetArgs(args)
		if err := corecmd.ExecuteContextForTest(cmd, context.Background()); apperrors.ExitCode(err) != 3 {
			t.Fatalf("%v: %v", args, err)
		}
	}
}
func TestServeInvocationBoundary(t *testing.T) {
	for _, args := range [][]string{{"serve"}, {"-f", "json", "serve"}, {"--profile=local", "serve"}} {
		if !isServeInvocation(args) {
			t.Fatal(args)
		}
	}
	for _, args := range [][]string{{"todo", "task", "create", "--title", "serve"}, {"--profile", "serve", "todo"}} {
		if isServeInvocation(args) {
			t.Fatal(args)
		}
	}
}

func TestSchemaCommandIdentityIsNotAFilePath(t *testing.T) {
	if requestPathFlag("cli-path") {
		t.Fatal("schema command identity must not be resolved as a local file")
	}
	if !requestPathFlag("output") || !requestPathFlag("input-file") {
		t.Fatal("filesystem flags must remain guarded")
	}
}
