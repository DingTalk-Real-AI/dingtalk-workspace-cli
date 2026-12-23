// Copyright 2026 Alibaba Group
// SPDX-License-Identifier: Apache-2.0

package app

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/cli"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/testseam"
)

func TestCrossPlatformCoverageSchemaCacheFallback(t *testing.T) {
	testseam.Swap(t, &schemaCacheBuilderEnvironment, os.Environ)
	testseam.Swap(t, &schemaCacheBuilderWorkingDir, func() string { return "" })
	want := cli.SchemaCacheBuildResult{Identity: cli.SchemaCacheIdentity{Edition: "fallback"}}
	fallbackErr := errors.New("in-process Schema assembly failed")

	t.Run("cannot start", func(t *testing.T) {
		missing := filepath.Join(t.TempDir(), "missing")
		testseam.Swap(t, &schemaCacheBuilderCommand, func(ctx context.Context, _ string, _ ...string) *exec.Cmd {
			return exec.CommandContext(ctx, missing)
		})
		testseam.Swap(t, &schemaCacheBuilderAssemble, func(context.Context) (cli.SchemaCacheBuildResult, error) {
			return want, nil
		})
		got, err := buildSchemaCacheWithFallback(context.Background())
		if err != nil || got.Identity.Edition != want.Identity.Edition {
			t.Fatalf("fallback = %v, %v", got.Identity, err)
		}
		testseam.Swap(t, &schemaCacheBuilderAssemble, func(context.Context) (cli.SchemaCacheBuildResult, error) {
			return cli.SchemaCacheBuildResult{}, fallbackErr
		})
		_, err = buildSchemaCacheWithFallback(context.Background())
		// Windows LookPath can report exec.ErrNotFound for a missing executable.
		missingExecutable := errors.Is(err, os.ErrNotExist) || errors.Is(err, exec.ErrNotFound)
		if !errors.Is(err, fallbackErr) || !errors.Is(err, errSchemaCacheChildBlocked) || !missingExecutable {
			t.Fatalf("fallback lost an original cause: %v", err)
		}
	})

	t.Run("child killed", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("Windows process termination has a numeric exit code")
		}
		testseam.Swap(t, &schemaCacheBuilderCommand, schemaFallbackChild("kill"))
		testseam.Swap(t, &schemaCacheBuilderAssemble, func(context.Context) (cli.SchemaCacheBuildResult, error) {
			return want, nil
		})
		got, err := buildSchemaCacheWithFallback(context.Background())
		if err != nil || got.Identity.Edition != want.Identity.Edition {
			t.Fatalf("signaled child did not fall back: %v, %v", got.Identity, err)
		}
		testseam.Swap(t, &schemaCacheBuilderAssemble, func(context.Context) (cli.SchemaCacheBuildResult, error) {
			return cli.SchemaCacheBuildResult{}, fallbackErr
		})
		_, err = buildSchemaCacheWithFallback(context.Background())
		var exit *exec.ExitError
		if !errors.As(err, &exit) || exit.ExitCode() != -1 || !errors.Is(err, fallbackErr) {
			t.Fatalf("did not retain signal and fallback errors: %v", err)
		}
	})

	testseam.Swap(t, &schemaCacheBuilderAssemble, func(context.Context) (cli.SchemaCacheBuildResult, error) {
		t.Fatal("ordinary child failure started an in-process build")
		return cli.SchemaCacheBuildResult{}, nil
	})
	t.Run("normal child failure", func(t *testing.T) {
		testseam.Swap(t, &schemaCacheBuilderCommand, schemaFallbackChild("fail"))
		_, err := buildSchemaCacheWithFallback(context.Background())
		var exit *exec.ExitError
		if !errors.As(err, &exit) || exit.ExitCode() != 19 || errors.Is(err, errSchemaCacheChildBlocked) {
			t.Fatalf("child exit status lost: %v", err)
		}
	})
	t.Run("timeout", func(t *testing.T) {
		testseam.Swap(t, &schemaCacheBuilderCommand, schemaFallbackChild("wait"))
		testseam.Swap(t, &schemaCacheBuilderTimeout, 250*time.Millisecond)
		if _, err := buildSchemaCacheWithFallback(context.Background()); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("child deadline not reported: %v", err)
		}
	})
	t.Run("invalid protocol", func(t *testing.T) {
		testseam.Swap(t, &schemaCacheBuilderCommand, schemaFallbackChild("protocol"))
		testseam.Swap(t, &schemaCacheReadResult, func(io.Reader) (cli.SchemaCacheBuildResult, error) {
			return cli.SchemaCacheBuildResult{}, errors.New("invalid protocol")
		})
		if _, err := buildSchemaCacheWithFallback(context.Background()); err == nil || err.Error() != "invalid protocol" {
			t.Fatalf("protocol failure lost: %v", err)
		}
	})
	t.Run("canceled before locating executable", func(t *testing.T) {
		testseam.Swap(t, &schemaCacheBuilderExecutable, func() (string, error) { return "", os.ErrNotExist })
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if _, err := buildSchemaCacheWithFallback(ctx); !errors.Is(err, context.Canceled) || !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("cancellation or setup error lost: %v", err)
		}
	})
}

func schemaFallbackChild(mode string) func(context.Context, string, ...string) *exec.Cmd {
	return func(ctx context.Context, _ string, _ ...string) *exec.Cmd {
		return exec.CommandContext(ctx, os.Args[0], "-test.run=^TestCrossPlatformCoverageSchemaCacheFallbackHelper$", "--", "schema-fallback-"+mode)
	}
}

func TestCrossPlatformCoverageSchemaCacheFallbackHelper(t *testing.T) {
	mode, child := strings.CutPrefix(os.Args[len(os.Args)-1], "schema-fallback-")
	if !child {
		return
	}
	switch mode {
	case "kill":
		proc, err := os.FindProcess(os.Getpid())
		if err != nil {
			t.Fatal(err)
		}
		if err := proc.Kill(); err != nil {
			t.Fatal(err)
		}
		t.Fatal("signal did not terminate process")
	case "fail":
		os.Exit(19)
	case "wait":
		time.Sleep(time.Minute)
	case "protocol":
		os.Exit(0)
	}
}
