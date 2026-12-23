// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0.

package app

import (
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"

	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/pipeline"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/pkg/cmdutil"
)

type incompletePATFixture struct{ *apperrors.PATError }

func (e incompletePATFixture) IncompleteFailure() *apperrors.Error {
	return &apperrors.Error{Category: apperrors.CategoryAPI, Reason: "authorization_required", Message: "read stopped"}
}

func TestCrossPlatformCoverageForeignErrorProjection(t *testing.T) {
	pat := fmt.Errorf("wrapped: %w", incompletePATFixture{&apperrors.PATError{RawJSON: "receipt"}})
	info := errorInfoFromExecutionError(pat)
	if info.ExitCode != 4 || info.Type != "permission" || info.Subtype != "authorization_required" {
		t.Fatalf("%+v", info)
	}
	_, err := cmdutil.ParseFlexibleTime("start", "bad")
	info = errorInfoFromExecutionError(fmt.Errorf("wrapped: %w", err))
	if info.ExitCode != 3 || info.Type != "validation" {
		t.Fatalf("%+v", info)
	}
}

func TestCrossPlatformCoverageReliabilityCommandInputs(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	for _, name := range []string{"HOME", "USERPROFILE", "DWS_CONFIG_DIR"} {
		t.Setenv(name, dir)
	}
	t.Setenv("DO_NOT_TRACK", "1")
	t.Cleanup(CloseFileLogger)
	// Only doc export reaches the runner. Isolate its speculative token read
	// and join it before removing dir; foreground auth still reads the empty store.
	stubRuntimeTokenPrefetch(t, true)
	for _, tc := range []struct {
		args []string
		code int
	}{
		{[]string{"todo", "+get-my-tasks", "--clint-id", "x"}, 3},
		{[]string{"todo", "+get-my-tasks", "--dient-id=x"}, 3},
		{[]string{"drive", "+list", "--parent-id", "abc"}, 3},
		{[]string{"doc", "+export", "--node", "abc", "--output", "out.md", "-f", "json"}, 2},
	} {
		root := NewRootCommand(t.Context())
		root.SetOut(io.Discard)
		root.SetErr(io.Discard)
		root.SetArgs(tc.args)
		_, err := pipeline.RunPreParseArgs(root, newPipelineEngine(), tc.args)
		if err != nil {
			t.Fatal(err)
		}
		err = root.Execute()
		var typed *apperrors.Error
		if !errors.As(err, &typed) || apperrors.ExitCode(err) != tc.code {
			t.Fatalf("%v: %v", tc.args, err)
		}
		if tc.code == 2 && (typed.Category != apperrors.CategoryAuth || typed.Reason == "doc_write_commit_unknown") {
			t.Fatalf("doc export: %+v", typed)
		}
		if tc.code == 3 && (!strings.Contains(typed.Message, "unknown flag") || typed.Reason != "unknown_flag") {
			t.Fatalf("flag: %+v", typed)
		}
	}
}
