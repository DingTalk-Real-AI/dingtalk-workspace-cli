package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd/contract"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd/contractfinal"
	"github.com/spf13/cobra"
)

func TestCrossPlatformCoverageGrayPolicyAndDiscovery(t *testing.T) {
	root := &cobra.Command{Use: "dws"}
	ec := &cobra.Command{Use: "ec", Short: "企业知识空间", Annotations: map[string]string{GrayProduct: "ec"}}
	called := 0
	put := &cobra.Command{Use: "put", Aliases: []string{"upload"}, Annotations: map[string]string{GrayCommand: "ec.put"}, Run: func(*cobra.Command, []string) { called++ }}
	ec.AddCommand(put)
	root.AddCommand(ec)
	var g GrayGrants
	var modes []GrayMode
	var unavailable error
	access := func(_ *cobra.Command, mode GrayMode) (GrayGrants, error) {
		modes = append(modes, mode)
		return g, unavailable
	}
	surface := &GraySurface{}
	schema := NewSchemaCommandWithGray(surface)
	root.AddCommand(schema)
	surface.Bind(root, access)
	for _, query := range []string{"ec put", "ec.put", "dws  ec/put", "ec\tput"} {
		if surface.rule(query) != (grayRule{product: "ec", command: "ec.put"}) {
			t.Fatalf("lost gray rule for %q", query)
		}
	}
	root.PersistentPreRunE = func(cmd *cobra.Command, args []string) error { return CheckGrayExecution(cmd, access) }
	var buf bytes.Buffer
	root.SetOut(&buf)
	root.SetErr(&buf)
	root.SilenceErrors = true
	root.SilenceUsage = true
	run := func(args ...string) error { buf.Reset(); root.SetArgs(args); return corecmd.ExecuteForTest(root) }
	if err := run("schema", "--gray"); err == nil || schema.Flags().Lookup("gray") != nil || len(modes) != 0 {
		t.Fatalf("removed schema flag reached the gray service: %v", err)
	}
	g.Products = []string{"ec"}
	if err := run("ec", "upload"); err == nil || called != 0 {
		t.Fatal("command needs both grants")
	}
	g.Commands = []string{"ec.put"}
	if err := run("ec", "upload"); err != nil || called != 1 {
		t.Fatalf("hit: %v", err)
	}
	g = GrayGrants{}
	if err := run("ec", "put"); err == nil || called != 1 {
		t.Fatal("revoked command executed")
	}
	unavailable = errors.New("unavailable")
	if err := run("ec", "put"); !errors.Is(err, unavailable) || called != 1 {
		t.Fatal("unavailable command executed")
	}
	if modes[len(modes)-1] != GrayExecute {
		t.Fatal("execution reused discovery")
	}
}

func TestCrossPlatformCoverageGrayCommandOnReleasedProductAndPromotion(t *testing.T) {
	root := &cobra.Command{Use: "dws"}
	product := &cobra.Command{Use: "calendar"}
	tool := &cobra.Command{Use: "query", Aliases: []string{"find"}, Run: func(*cobra.Command, []string) {}, Annotations: map[string]string{GrayCommand: "calendar.query"}}
	root.AddCommand(product)
	product.AddCommand(tool)
	calls := 0
	enrolled := false
	access := func(_ *cobra.Command, _ GrayMode) (GrayGrants, error) {
		calls++
		if enrolled {
			return GrayGrants{Commands: []string{"calendar.query"}}, nil
		}
		return GrayGrants{}, nil
	}
	root.PersistentPreRunE = func(cmd *cobra.Command, _ []string) error { return CheckGrayExecution(cmd, access) }
	root.SetArgs([]string{"calendar", "find"})
	root.SilenceErrors, root.SilenceUsage = true, true
	if err := corecmd.ExecuteForTest(root); err == nil || calls != 1 {
		t.Fatal("command-only rule must deny an unenrolled identity")
	}
	enrolled = true
	if err := corecmd.ExecuteForTest(root); err != nil || calls != 2 {
		t.Fatal("enrolled identity must reach the command via its alias")
	}
	enrolled = false
	delete(tool.Annotations, GrayCommand)
	if err := corecmd.ExecuteForTest(root); err != nil || calls != 2 {
		t.Fatal("a promoted command must run without a gray request")
	}
}

func grayTestCommands() (*cobra.Command, *cobra.Command, *cobra.Command) {
	root := &cobra.Command{Use: "dws"}
	product := &cobra.Command{Use: "sample"}
	root.AddCommand(product)
	for _, name := range []string{"find", "list", "hidden"} {
		leaf := &cobra.Command{Use: name, Short: "Usage " + name, Hidden: name == "hidden", Run: func(*cobra.Command, []string) {}}
		product.AddCommand(leaf)
		identity := &contract.ToolIdentitySpec{ProductID: "sample", CanonicalPath: "sample." + name}
		if name == "find" {
			leaf.Annotations = map[string]string{GrayCommand: identity.CanonicalPath}
			identity.Aliases = []string{"legacy"}
		}
		contractfinal.RegisterRuntimeContractFinal(leaf, contract.ContractFinalPayload{Identity: identity})
	}
	alias := &cobra.Command{Use: "legacy", Run: func(*cobra.Command, []string) {}}
	root.AddCommand(alias)
	return root, product, alias
}

func TestCrossPlatformCoverageGrayPresentation(t *testing.T) {
	root, product, alias := grayTestCommands()
	var output bytes.Buffer
	root.SetOut(&output)
	var surface GraySurface
	calls := 0
	surface.Bind(root, func(cmd *cobra.Command, mode GrayMode) (GrayGrants, error) {
		if mode != GrayCached {
			t.Fatal("presentation fetched remote state")
		}
		calls++
		return GrayGrants{}, nil
	})
	leaf, _, _ := product.Find([]string{"find"})
	if alias.Annotations[GrayCommand] != "sample.find" {
		t.Fatal("legacy command lost execution guard")
	}
	surface.WithPresentation(product, func() {
		if !leaf.Hidden {
			t.Fatal("hidden command listed")
		}
	})
	if leaf.Hidden {
		t.Fatal("render mutated command tree")
	}
	surface.WithPresentation(alias, func() { t.Fatal("denied exact alias rendered") })
	if !strings.Contains(output.String(), "当前账号无可见指令") {
		t.Fatal(output.String())
	}
	ordinary, _, _ := product.Find([]string{"list"})
	before := calls
	rendered := false
	surface.WithPresentation(ordinary, func() { rendered = true })
	if !rendered || calls != before {
		t.Fatal("ordinary leaf requested grants")
	}
	for _, args := range [][]string{nil, {"sample", "find", "argument"}} {
		surface.ProtectArgumentDiscovery(root, args)
		if calls != before {
			t.Fatalf("unnecessary lookup for %v", args)
		}
	}
	surface.ProtectArgumentDiscovery(root, []string{"smple"})
	if !alias.Hidden || !leaf.Hidden {
		t.Fatal("private spelling suggestions")
	}
	surface.ProtectArgumentDiscovery(root, []string{"__complete", "sample", "find", "--"})
	if leaf.Parent() != nil || alias.Parent() != nil {
		t.Fatal("exact completion still exposes private command")
	}
}

func TestCrossPlatformCoverageGraySchemaRows(t *testing.T) {
	root, _, _ := grayTestCommands()
	var surface GraySurface
	surface.Bind(root, nil)
	surface.paths["trial"] = grayRule{product: "trial"}
	if g := surface.cached(root); len(g.Products)+len(g.Commands) != 0 {
		t.Fatal(g)
	}
	if err := surface.filter(map[string]any{"canonical_path": "sample.find"}, GrayGrants{}); err == nil {
		t.Fatal("private leaf visible")
	}
	rows := []any{map[string]any{"canonical_path": "sample.find"}, map[string]any{"canonical_path": "sample.list"}, "malformed"}
	for _, count := range []int{0, 2} {
		overview := map[string]any{"count": 2, "products": []any{map[string]any{"id": "trial"}, map[string]any{"id": "sample", "tool_count": count}}}
		if err := surface.filter(overview, GrayGrants{}); err != nil || overview["count"] != 1 || overview["tool_count"] != max(0, count-1) {
			t.Fatalf("overview %v, %v", overview, err)
		}
	}
	product := map[string]any{"id": "sample", "tools": rows}
	for _, payload := range []map[string]any{{"products": []map[string]any{product}}, {"product": product}, {"tools": rows}} {
		if err := surface.filter(payload, GrayGrants{}); err != nil {
			t.Fatal(err)
		}
		data, _ := json.Marshal(payload)
		if strings.Contains(string(data), "sample.find") || !strings.Contains(string(data), "sample.list") {
			t.Fatalf("filtered payload: %s", data)
		}
	}
	if got := grayRows(nil); got != nil {
		t.Fatal(got)
	}
}

func TestCrossPlatformCoverageGraySummary(t *testing.T) {
	root, _, _ := grayTestCommands()
	surface := &GraySurface{}
	schema := NewSchemaCommandWithGray(surface)
	root.AddCommand(schema)
	var buf bytes.Buffer
	root.SetOut(&buf)
	access := func(_ *cobra.Command, m GrayMode) (GrayGrants, error) {
		if m != GrayDiscover {
			t.Fatal(m)
		}
		return GrayGrants{Commands: []string{"sample.find"}}, nil
	}
	surface.Bind(root, access)
	if err := schemaProductSummary(schema, []string{"sample"}, access); err != nil {
		t.Fatal(err)
	}
	var items []grayItem
	if err := json.Unmarshal(buf.Bytes(), &items); err != nil || len(items) != 2 || items[0].Name != "find" || items[1].Name != "list" {
		t.Fatalf("items %s, %v", buf.Bytes(), err)
	}
	for _, args := range [][]string{nil, {"missing"}, {"sample", "find"}} {
		if err := schemaProductSummary(schema, args, access); err == nil {
			t.Fatalf("accepted %v", args)
		}
	}
	errOffline := errors.New("offline")
	if err := schemaProductSummary(schema, []string{"sample"}, func(*cobra.Command, GrayMode) (GrayGrants, error) { return GrayGrants{}, errOffline }); !errors.Is(err, errOffline) {
		t.Fatal(err)
	}
	root.SetArgs([]string{"schema", "sample", "--summary", "--compact"})
	root.SilenceErrors, root.SilenceUsage = true, true
	if err := corecmd.ExecuteForTest(root); err == nil {
		t.Fatal("accepted conflicting schema flags")
	}
}

func TestCrossPlatformCoverageGraySchemaDeliveryFilter(t *testing.T) {
	index := deliverySchemaCatalog().Index
	for _, path := range index.CanonicalPaths() {
		tool, _ := index.Resolve(path)
		id := tool.Identity
		if id.IsAlias || id.CLIPath == "" || id.CLIPath == path {
			continue
		}
		cliPath := normalizeSchemaQueryCLIPath(id.CLIPath)
		product, _, _ := strings.Cut(cliPath, " ")
		if _, ok := index.Resolve(cliPath); !ok || product == "" {
			continue
		}
		rule := grayRule{command: path}
		schema := NewSchemaCommandWithGray(nil)
		surface := &GraySurface{nodes: map[*cobra.Command]grayRule{schema: rule}, paths: map[string]grayRule{path: rule}, leaves: map[string]map[string]grayRule{product: {path: rule}}}
		for _, args := range [][]string{{path}, {cliPath, "--compact"}, {"--all"}} {
			cmd := NewSchemaCommandWithGray(surface)
			var out bytes.Buffer
			cmd.SetOut(&out)
			cmd.SetErr(&out)
			cmd.SetArgs(args)
			cmd.SilenceUsage = true
			err := corecmd.ExecuteForTest(cmd)
			if args[0] == "--all" {
				if err != nil || strings.Contains(out.String(), `"canonical_path": "`+path+`"`) {
					t.Fatal("failed to filter --all", err)
				}
			} else if err == nil || !strings.Contains(err.Error(), "当前账号无可见指令") {
				t.Fatalf("%v: %v", args, err)
			}
		}
		return
	}
	t.Fatal("missing delivery fixture with both CLI and canonical paths")
}

func TestCrossPlatformCoverageGrayHelpAfterProductGraduates(t *testing.T) {
	root := &cobra.Command{Use: "dws"}
	product := &cobra.Command{Use: "sample", Short: "Released product", Run: func(*cobra.Command, []string) {}}
	root.AddCommand(product)
	var surface GraySurface
	surface.Bind(root, func(*cobra.Command, GrayMode) (GrayGrants, error) {
		t.Fatal("help requested gray grants after the last rule was removed")
		return GrayGrants{}, nil
	})
	var output bytes.Buffer
	root.SetOut(&output)
	surface.WithPresentation(root, func() { root.HelpFunc()(root, nil) })
	if !strings.Contains(output.String(), product.Short) {
		t.Fatalf("released product missing from help: %s", output.String())
	}
}

func TestCrossPlatformCoverageGrayCachedPruningAndSummary(t *testing.T) {
	for _, tc := range []struct {
		name               string
		useCache, enrolled bool
	}{
		{name: "without active identity"},
		{name: "unenrolled", useCache: true},
		{name: "enrolled", useCache: true, enrolled: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root, sample, alias := grayTestCommands()
			sample.Annotations = map[string]string{GrayProduct: "sample", GrayCachedProduct: "sample"}
			var out bytes.Buffer
			root.SetOut(&out)
			root.SetErr(&out)
			root.SilenceUsage = true
			root.SilenceErrors = true
			surface := &GraySurface{}
			schema := NewSchemaCommandWithGray(surface)
			root.AddCommand(schema)
			calls := 0
			access := func(_ *cobra.Command, mode GrayMode) (GrayGrants, error) {
				if mode != GrayCached {
					t.Fatalf("unexpected access mode: %v", mode)
				}
				calls++
				if tc.enrolled {
					return GrayGrants{Products: []string{"sample"}}, nil
				}
				return GrayGrants{}, nil
			}
			// A separately gated ordinary product remains mounted when
			// pruning only cached product rules.
			ordinary := &cobra.Command{Use: "ordinary", Annotations: map[string]string{GrayProduct: "ordinary"}}
			root.AddCommand(ordinary)
			surface.Bind(root, access)
			if alias.Annotations[GrayCachedProduct] != "sample" {
				t.Fatal("legacy alias lost its cached rule")
			}
			surface.PruneCachedProducts(root, tc.useCache)
			wantCalls := 0
			if tc.useCache {
				wantCalls = 1
			}
			if calls != wantCalls || ordinary.Parent() != root || (sample.Parent() == root) != tc.enrolled || alias.HasParent() {
				t.Fatalf("cache reads=%d product attached=%v alias attached=%v", calls, sample.HasParent(), alias.HasParent())
			}
			if tc.enrolled {
				allowed, _, _ := sample.Find([]string{"list"})
				if err := CheckGrayExecution(allowed, func(*cobra.Command, GrayMode) (GrayGrants, error) {
					return GrayGrants{}, nil
				}); err == nil || !strings.Contains(err.Error(), "unknown command") {
					t.Fatalf("expired account still executes: %v", err)
				}
				// Summary still filters using this account's local grant.
				root.SetArgs([]string{"schema", "sample", "--summary"})
				if err := corecmd.ExecuteForTest(root); err != nil || !strings.Contains(out.String(), "list") || strings.Contains(out.String(), "find") {
					t.Fatalf("summary: %s, %v", out.String(), err)
				}
				if calls != wantCalls+1 {
					t.Fatalf("summary made %d local reads", calls-wantCalls)
				}
				out.Reset()
				if err := schemaProductSummary(schema, []string{"sample"}, nil); err != nil || strings.TrimSpace(out.String()) != "[]" {
					t.Fatalf("unavailable grants: %s, %v", out.String(), err)
				}
			}
		})
	}

	schema := NewSchemaCommandWithGray(nil)
	root := &cobra.Command{Use: "dws", SilenceErrors: true, SilenceUsage: true}
	root.AddCommand(schema, &cobra.Command{Use: "sample"})
	root.SetOut(&bytes.Buffer{})
	root.SetArgs([]string{"schema", "sample", "--summary"})
	if err := corecmd.ExecuteForTest(root); err != nil {
		t.Fatal(err)
	}
}
