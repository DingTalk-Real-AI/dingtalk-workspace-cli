package app

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/cli"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
	"github.com/spf13/cobra"
)

// Existing EC behavior and contract tests exercise an enrolled identity.
func newECTrialTestRoot() *cobra.Command {
	registerSchemaRuntimeDelivery()
	ctx, _ := output.WithResultStore(context.Background())
	return newRootWithGrayAccess(ctx, nil, true, false, false, enrolledECGrayAccess)
}

func enrolledECGrayAccess(*GlobalFlags) cli.GrayAccess {
	return func(*cobra.Command, cli.GrayMode) (cli.GrayGrants, error) {
		return cli.GrayGrants{Products: []string{"ec"}}, nil
	}
}

func newAllGrayEnrolledTestRoot() *cobra.Command {
	registerSchemaRuntimeDelivery()
	ctx, _ := output.WithResultStore(context.Background())
	return newRootWithGrayAccess(ctx, nil, true, false, false, enrolledAllGrayAccess)
}

func enrolledAllGrayAccess(*GlobalFlags) cli.GrayAccess {
	return func(*cobra.Command, cli.GrayMode) (cli.GrayGrants, error) {
		return allGrayTestGrants(), nil
	}
}

func allGrayTestGrants() cli.GrayGrants {
	return cli.GrayGrants{Products: []string{"ec"}, Commands: []string{"dev.runner_connect"}}
}

// Seed a synthetic account's discovery cache for offline tests of the built
// binary. This exercises the same cache reader as an enrolled account.
func TestContextWriteGrayPolicyFixture(t *testing.T) {
	dir := os.Getenv("DWS_EC_GRAY_TEST_CONFIG_DIR")
	if dir == "" {
		dir = t.TempDir()
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 0 {
		t.Fatalf("expected an empty policy test config directory: %v", err)
	}
	_, cache := grayTestProfileIn(t, dir)
	writeTestGraySnapshot(t, cache, allGrayTestGrants(), time.Now().Add(time.Hour))
}

func seedECGrayDiscoveryFixture(t *testing.T, dir string) {
	t.Helper()
	_, cache := grayTestProfileIn(t, dir)
	writeTestGraySnapshot(t, cache, cli.GrayGrants{Products: []string{"ec"}}, time.Now().Add(time.Hour))
	grants, ok := readGrayCache(localGrayCache(dir, "", ""))
	if !ok || len(grants.Products) != 1 || grants.Products[0] != "ec" {
		t.Fatalf("default fixture profile has no EC gray grant: %#v", grants)
	}
}

func seedRunnerGrayDiscoveryFixture(t *testing.T, dir string) {
	t.Helper()
	_, cache := grayTestProfileIn(t, dir)
	writeTestGraySnapshot(t, cache, cli.GrayGrants{Commands: []string{"dev.runner_connect"}}, time.Now().Add(time.Hour))
	grants, ok := readGrayCache(localGrayCache(dir, "", ""))
	if !ok || len(grants.Commands) != 1 || grants.Commands[0] != "dev.runner_connect" {
		t.Fatalf("default fixture profile has no dev runner gray grant: %#v", grants)
	}
}
