package app

import (
	"context"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/cli"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
	"github.com/spf13/cobra"
)

// Existing EC behavior and contract tests exercise an enrolled identity.
// Service-window is a gray product too, so full-delivery comparisons must
// enroll it or `schema --all` loses leaves the executable tree still owns.
func newECTrialTestRoot() *cobra.Command {
	return newEnrolledProductTestRoot("ec", "service-window")
}

// Existing dingtalk-tag behavior and contract tests exercise an enrolled identity.
func newDingTalkTagTrialTestRoot() *cobra.Command {
	return newEnrolledProductTestRoot("dingtalk-tag")
}

// Full-catalog delivery tests exercise an account enrolled in every packaged gray product.
func newEnrolledGrayTestRoot() *cobra.Command {
	return newEnrolledProductTestRoot(packagedGrayProductIDs()...)
}

func newEnrolledProductTestRoot(products ...string) *cobra.Command {
	registerSchemaRuntimeDelivery()
	ctx, _ := output.WithResultStore(context.Background())
	granted := append([]string(nil), products...)
	return newRootWithGrayAccess(ctx, nil, true, false, false, func(*GlobalFlags) cli.GrayAccess {
		return func(*cobra.Command, cli.GrayMode) (cli.GrayGrants, error) {
			return cli.GrayGrants{Products: granted}, nil
		}
	})
}

func packagedGrayProductIDs() []string {
	products, err := packagedGrayProducts()
	if err != nil {
		panic(err)
	}
	ids := make([]string, 0, len(products))
	for _, p := range products {
		ids = append(ids, p.id)
	}
	return ids
}

func enrolledECGrayAccess(*GlobalFlags) cli.GrayAccess {
	return func(*cobra.Command, cli.GrayMode) (cli.GrayGrants, error) {
		return cli.GrayGrants{Products: []string{"ec", "service-window"}}, nil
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
	return cli.GrayGrants{Products: packagedGrayProductIDs(), Commands: []string{"dev.runner_connect"}}
}

// Seed a synthetic account's discovery cache for offline tests of the built
// binary. This exercises the same cache reader as an enrolled account.
// When DWS_GRAY_POLICY_PRODUCTS is unset, every product declared in
// gray-products.json is seeded; when set (comma-separated product IDs), only
// those exact products are seeded.
func TestContextWriteGrayPolicyFixture(t *testing.T) {
	dir := os.Getenv("DWS_EC_GRAY_TEST_CONFIG_DIR")
	if dir == "" {
		dir = t.TempDir()
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 0 {
		t.Fatalf("expected an empty policy test config directory: %v", err)
	}
	if strings.TrimSpace(os.Getenv("DWS_GRAY_POLICY_PRODUCTS")) != "" {
		seedGrayDiscoveryFixture(t, dir, grayPolicyFixtureProducts(t)...)
		return
	}
	_, cache := grayTestProfileIn(t, dir)
	grants := cli.GrayGrants{
		Products: grayPolicyFixtureProducts(t),
		Commands: allGrayTestGrants().Commands,
	}
	writeTestGraySnapshot(t, cache, grants, time.Now().Add(time.Hour))
}

func TestContextGrayPolicyFixtureProductsEnv(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("DWS_EC_GRAY_TEST_CONFIG_DIR", dir)
	t.Setenv("DWS_GRAY_POLICY_PRODUCTS", "dingtalk-tag, ec")
	TestContextWriteGrayPolicyFixture(t)
	grants, ok := readGrayCache(localGrayCache(dir, "", ""))
	if !ok || !slices.Equal(grants.Products, []string{"dingtalk-tag", "ec"}) {
		t.Fatalf("seeded grants = %#v (ok=%v), want [dingtalk-tag ec]", grants, ok)
	}
}

func grayPolicyFixtureProducts(t *testing.T) []string {
	t.Helper()
	if raw := strings.TrimSpace(os.Getenv("DWS_GRAY_POLICY_PRODUCTS")); raw != "" {
		parts := strings.Split(raw, ",")
		products := make([]string, 0, len(parts))
		seen := make(map[string]struct{}, len(parts))
		for _, part := range parts {
			id := strings.TrimSpace(part)
			if id == "" {
				t.Fatalf("DWS_GRAY_POLICY_PRODUCTS contains an empty product ID: %q", raw)
			}
			if _, dup := seen[id]; dup {
				t.Fatalf("DWS_GRAY_POLICY_PRODUCTS contains duplicate product ID %q: %q", id, raw)
			}
			seen[id] = struct{}{}
			products = append(products, id)
		}
		slices.Sort(products)
		return products
	}
	return packagedGrayProductIDs()
}

func seedECGrayDiscoveryFixture(t *testing.T, dir string) {
	t.Helper()
	seedGrayDiscoveryFixture(t, dir, "ec")
}

func seedGrayDiscoveryFixture(t *testing.T, dir string, products ...string) {
	t.Helper()
	_, cache := grayTestProfileIn(t, dir)
	expected := slices.Clone(products)
	writeTestGraySnapshot(t, cache, cli.GrayGrants{Products: expected}, time.Now().Add(time.Hour))
	grants, ok := readGrayCache(localGrayCache(dir, "", ""))
	if !ok || !slices.Equal(grants.Products, expected) {
		t.Fatalf("default fixture profile grants = %#v (ok=%v), want %v", grants, ok, expected)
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
