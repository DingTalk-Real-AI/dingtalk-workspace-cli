// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/cmdpolicy"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd/contract"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd/contractfinal"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/pkg/edition"
	"github.com/spf13/cobra"
)

func activePolicySnapshotForTest(rules ...edition.CommandRule) (*cmdpolicy.Snapshot, *cobra.Command) {
	root := &cobra.Command{Use: "dws", SilenceErrors: true, SilenceUsage: true}
	cal := &cobra.Command{Use: "calendar"}
	calList := &cobra.Command{Use: "list", RunE: func(*cobra.Command, []string) error { return nil }}
	contractfinal.RegisterRuntimeContractFinal(calList, contract.ContractFinalPayload{
		Safety: &contract.SafetySpec{Effect: edition.EffectRead, Risk: edition.RiskLow},
		Identity: &contract.ToolIdentitySpec{
			CanonicalPath:  "calendar.list",
			PrimaryCLIPath: "dws calendar list",
		},
	})
	calDel := &cobra.Command{Use: "delete", RunE: func(*cobra.Command, []string) error { return nil }}
	contractfinal.RegisterRuntimeContractFinal(calDel, contract.ContractFinalPayload{
		Safety: &contract.SafetySpec{Effect: edition.EffectDestructive, Risk: edition.RiskHigh},
		Identity: &contract.ToolIdentitySpec{
			CanonicalPath:  "calendar.delete",
			PrimaryCLIPath: "dws calendar delete",
		},
	})
	cal.AddCommand(calList, calDel)

	secret := &cobra.Command{Use: "secret"}
	secretDel := &cobra.Command{Use: "wipe", RunE: func(*cobra.Command, []string) error { return nil }}
	contractfinal.RegisterRuntimeContractFinal(secretDel, contract.ContractFinalPayload{
		Safety: &contract.SafetySpec{Effect: edition.EffectDestructive, Risk: edition.RiskHigh},
		Identity: &contract.ToolIdentitySpec{
			CanonicalPath:  "secret.wipe",
			PrimaryCLIPath: "dws secret wipe",
		},
	})
	secret.AddCommand(secretDel)
	root.AddCommand(cal, secret)

	snap := cmdpolicy.Resolve(&edition.Hooks{
		Name:     "cli-test",
		Restrict: func() []edition.CommandRule { return rules },
	})
	cmdpolicy.Apply(root, snap)
	return snap, root
}

func TestCrossPlatformCoverageSchemaPolicyViewHelpers(t *testing.T) {
	snap, _ := activePolicySnapshotForTest(edition.CommandRule{
		Name:      "read-calendar",
		Allow:     []string{"calendar/**"},
		MaxEffect: edition.EffectRead,
		MaxRisk:   edition.RiskLow,
	})

	// schemaPolicyQueryDenial checks.
	if err := schemaPolicyQueryDenial(nil, "calendar list"); err != nil {
		t.Fatalf("disabled snapshot must allow query: %v", err)
	}
	if err := schemaPolicyQueryDenial(snap, "calendar.list"); err != nil {
		t.Fatalf("allowed identifier must pass: %v", err)
	}
	if err := schemaPolicyQueryDenial(snap, "calendar.delete"); err == nil {
		t.Fatal("denied identifier must fail query denial check")
	}
	if err := schemaPolicyQueryDenial(snap, "secret"); err == nil {
		t.Fatal("all-denied subtree must fail query denial check")
	}

	// schemaPolicyView nil/inactive pass-through & detached copy error.
	orig := map[string]any{"x": 1}
	if got, err := schemaPolicyView(nil, orig, nil); err != nil || got["x"] != 1 {
		t.Fatalf("disabled schemaPolicyView = %v, %v", got, err)
	}
	if _, err := schemaPolicyView(snap, map[string]any{"bad": func() {}}, nil); err == nil {
		t.Fatal("unmarshalable payload must error")
	}

	// Leaf payload: allowed and denied.
	if got, err := schemaPolicyView(snap, map[string]any{"canonical_path": "calendar.list"}, nil); err != nil || got["canonical_path"] != "calendar.list" {
		t.Fatalf("permitted leaf = %v, %v", got, err)
	}
	if _, err := schemaPolicyView(snap, map[string]any{"canonical_path": "calendar.delete"}, nil); err == nil {
		t.Fatal("denied leaf must error")
	}

	// schemaToolPermitted via primary_cli_path, cli_path, and fail-closed unknown.
	if !schemaToolPermitted(snap, map[string]any{"primary_cli_path": "dws calendar list"}) {
		t.Fatal("expected primary_cli_path permission")
	}
	if schemaToolPermitted(snap, map[string]any{"cli_path": "dws calendar delete"}) {
		t.Fatal("expected cli_path denial")
	}
	if schemaToolPermitted(snap, map[string]any{"canonical_path": "unattributed.tool"}) {
		t.Fatal("unattributed tool must fail closed")
	}

	// Products view with tools already populated + invalid row type + empty dropped product.
	withTools := map[string]any{
		"catalog_hash": "h1",
		"products": []any{
			"invalid-row",
			map[string]any{
				"id": "calendar",
				"tools": []any{
					map[string]any{"canonical_path": "calendar.list"},
					map[string]any{"canonical_path": "calendar.delete"},
				},
			},
			map[string]any{
				"id": "secret",
				"tools": []any{
					map[string]any{"canonical_path": "secret.wipe"},
				},
			},
		},
	}
	projected, err := schemaPolicyView(snap, withTools, nil)
	if err != nil {
		t.Fatalf("withTools schemaPolicyView error = %v", err)
	}
	schemaPolicyStampView(nil, projected)
	schemaPolicyStampView(snap, nil)
	schemaPolicyStampView(snap, map[string]any{"no_hash": true})
	schemaPolicyStampView(snap, projected)
	if projected["count"] != 1 || projected["tool_count"] != 1 || projected[schemaPolicyViewField] == "" {
		t.Fatalf("projected withTools = %#v", projected)
	}

	// Products overview without tools -> calls allPayload & permittedToolCounts.
	overview := map[string]any{
		"products": []any{
			map[string]any{"id": "calendar", "tool_count": 2},
			map[string]any{"id": "secret", "tool_count": 1},
		},
	}
	allData := map[string]any{
		"products": []any{
			"bad-product",
			map[string]any{
				"id": "calendar",
				"tools": []any{
					"bad-tool",
					map[string]any{"canonical_path": "calendar.list"},
					map[string]any{"canonical_path": "calendar.delete"},
				},
			},
		},
	}
	projOverview, err := schemaPolicyView(snap, overview, func() (map[string]any, error) { return allData, nil })
	if err != nil {
		t.Fatalf("overview schemaPolicyView error = %v", err)
	}
	if projOverview["count"] != 1 || projOverview["tool_count"] != 1 {
		t.Fatalf("projected overview = %#v", projOverview)
	}
	if _, err := schemaPolicyView(snap, overview, func() (map[string]any, error) { return nil, errors.New("boom") }); err == nil {
		t.Fatal("allPayload failure must propagate")
	}
	if _, err := schemaPolicyView(snap, overview, func() (map[string]any, error) { return map[string]any{"bad": func() {}}, nil }); err == nil {
		t.Fatal("unmarshalable allPayload must error")
	}

	// Single product view: kept > 0 and empty denial.
	singleProduct := map[string]any{
		"product": map[string]any{
			"id":         "calendar",
			"tool_count": 2,
			"tools": []any{
				map[string]any{"canonical_path": "calendar.list"},
				map[string]any{"canonical_path": "calendar.delete"},
			},
		},
	}
	if got, err := schemaPolicyView(snap, singleProduct, nil); err != nil || got["count"] != 1 {
		t.Fatalf("single product view = %#v, %v", got, err)
	}
	emptyProduct := map[string]any{
		"product": map[string]any{
			"id":    "secret",
			"tools": []any{map[string]any{"canonical_path": "secret.wipe"}},
		},
	}
	if _, err := schemaPolicyView(snap, emptyProduct, nil); err == nil {
		t.Fatal("empty product view must error")
	}

	// Tools group view: kept > 0 and empty denial.
	groupView := map[string]any{
		"path":  "dws calendar",
		"tools": []any{map[string]any{"canonical_path": "calendar.list"}, map[string]any{"canonical_path": "calendar.delete"}},
	}
	if got, err := schemaPolicyView(snap, groupView, nil); err != nil || got["count"] != 1 {
		t.Fatalf("group view = %#v, %v", got, err)
	}
	emptyGroup := map[string]any{
		"path":  "dws secret",
		"tools": []any{map[string]any{"canonical_path": "secret.wipe"}},
	}
	if _, err := schemaPolicyView(snap, emptyGroup, nil); err == nil {
		t.Fatal("empty group view must error")
	}
}

func TestCrossPlatformCoverageSchemaCommandWithPolicyAndGray(t *testing.T) {
	// Ensure runtime Catalog is available so canonical schema query paths run end-to-end.
	_ = mustDeliverySchemaCatalogMaps(t)

	newTree := func() (*cobra.Command, *GraySurface, *cmdpolicy.Snapshot, *bytes.Buffer) {
		root := &cobra.Command{Use: "dws", SilenceErrors: true, SilenceUsage: true}
		cal := &cobra.Command{Use: "calendar", Annotations: map[string]string{GrayProduct: "calendar"}}
		calList := &cobra.Command{Use: "list", RunE: func(*cobra.Command, []string) error { return nil }}
		contractfinal.RegisterRuntimeContractFinal(calList, contract.ContractFinalPayload{
			Safety:   &contract.SafetySpec{Effect: edition.EffectRead, Risk: edition.RiskLow},
			Identity: &contract.ToolIdentitySpec{CanonicalPath: "calendar.list", PrimaryCLIPath: "dws calendar list"},
		})
		calDel := &cobra.Command{Use: "delete", Annotations: map[string]string{GrayCommand: "calendar.delete"}, RunE: func(*cobra.Command, []string) error { return nil }}
		contractfinal.RegisterRuntimeContractFinal(calDel, contract.ContractFinalPayload{
			Safety:   &contract.SafetySpec{Effect: edition.EffectDestructive, Risk: edition.RiskHigh},
			Identity: &contract.ToolIdentitySpec{CanonicalPath: "calendar.delete", PrimaryCLIPath: "dws calendar delete"},
		})
		cal.AddCommand(calList, calDel)
		surface := &GraySurface{}
		schemaCmd := NewSchemaCommandWithGray(surface)
		root.AddCommand(schemaCmd, cal)
		surface.Bind(root, func(*cobra.Command, GrayMode) (GrayGrants, error) {
			return GrayGrants{Products: []string{"calendar"}}, nil
		})
		snap := cmdpolicy.Resolve(&edition.Hooks{
			Name: "schema-gray-test",
			Restrict: func() []edition.CommandRule {
				return []edition.CommandRule{{
					Name:      "read-cal",
					Allow:     []string{"calendar/**"},
					MaxEffect: edition.EffectRead,
					MaxRisk:   edition.RiskLow,
				}}
			},
		})
		cmdpolicy.Apply(root, snap)
		var out bytes.Buffer
		root.SetOut(&out)
		root.SetErr(&out)
		return root, surface, snap, &out
	}

	// 1. Summary with active policy (covers gray.go L145-147) and denied summary query (covers canonical.go L100-102).
	root1, _, _, out1 := newTree()
	root1.SetArgs([]string{"schema", "--summary", "calendar"})
	if err := corecmd.ExecuteForTest(root1); err != nil {
		t.Fatalf("schema --summary calendar error = %v", err)
	}
	if !strings.Contains(out1.String(), `"list"`) || strings.Contains(out1.String(), `"delete"`) {
		t.Fatalf("summary output should only contain permitted calendar list: %s", out1.String())
	}

	root2, _, _, _ := newTree()
	root2.SetArgs([]string{"schema", "--summary", "calendar delete"})
	if err := corecmd.ExecuteForTest(root2); err == nil {
		t.Fatal("schema --summary on denied command must error")
	}

	// 2. Normal schema query on denied path (covers canonical.go L131-133).
	root3, _, _, _ := newTree()
	root3.SetArgs([]string{"schema", "calendar delete"})
	if err := corecmd.ExecuteForTest(root3); err == nil {
		t.Fatal("schema calendar delete must error")
	}

	// 3. Query a real Catalog product not mounted in this minimal root ("dev"):
	// snapshot does not attribute dev -> query denial passes, then schemaPolicyView fails closed (covers canonical.go L177-179).
	root4, surface, snap, _ := newTree()
	root4.SetArgs([]string{"schema", "dev"})
	if err := corecmd.ExecuteForTest(root4); err == nil || !strings.Contains(err.Error(), cmdpolicy.ReasonAllChildrenDenied) {
		t.Fatalf("unmounted product should fail closed in schemaPolicyView with all_children_denied, got %v", err)
	}

	// 4. GraySurface.filterWithPolicy overview branch with policy-denied leaves skipped (covers gray_surface.go L228-230).
	overviewPayload := map[string]any{
		"products": []any{
			map[string]any{
				"id":         "calendar",
				"tool_count": json.Number("1"),
			},
		},
	}
	if err := surface.filterWithPolicy(overviewPayload, GrayGrants{Products: []string{"calendar"}}, snap); err != nil {
		t.Fatalf("GraySurface.filterWithPolicy overview error = %v", err)
	}
}
