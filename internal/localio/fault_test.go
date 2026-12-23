// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0.

package localio

import (
	"errors"
	"io"
	"os"
	"testing"

	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
)

type shortLocalWriter struct{}

func (shortLocalWriter) Write([]byte) (int, error) { return 0, nil }

func TestCrossPlatformCoverageLocalFaultBoundaries(t *testing.T) {
	t.Chdir(t.TempDir())
	_, err := ReadTextInput("@missing", nil, 20)
	if !errors.Is(err, os.ErrNotExist) || apperrors.ExitCode(apperrors.NormalizeValidation(err)) != 5 {
		t.Fatalf("missing file: %v", err)
	}
	_, err = localFileWriter{shortLocalWriter{}}.Write([]byte("x"))
	if !errors.Is(err, io.ErrShortWrite) || apperrors.ExitCode(apperrors.NormalizeValidation(err)) != 5 {
		t.Fatalf("short write: %v", err)
	}
	if err := ValidateOutput("../out"); err == nil || apperrors.ExitCode(apperrors.NormalizeValidation(err)) != 3 {
		t.Fatalf("outside output: %v", err)
	}
}
