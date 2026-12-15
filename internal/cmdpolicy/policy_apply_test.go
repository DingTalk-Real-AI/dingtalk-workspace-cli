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

package cmdpolicy

import (
	"errors"
	"strings"
	"testing"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd/contract"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd/contractfinal"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd/runtimeannotate"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/pkg/edition"
	"github.com/spf13/cobra"
)

func TestCrossPlatformCoverageReviewedPathsAndNilSnapshot(t *testing.T) {
	if entries := DiscoveryEntries(); len(entries) == 0 {
		t.Fatal("DiscoveryEntries() must not be empty")
	}
	if entries := ChannelEntries(); len(entries) == 0 {
		t.Fatal("ChannelEntries() must not be empty")
	}
	if !IsChannelEntry("api") || IsChannelEntry("calendar/event/list") {
		t.Fatal("unexpected IsChannelEntry verdict")
	}
	if !RuleAllowsAll(edition.CommandRule{Name: "all"}) {
		t.Fatal("RuleAllowsAll should report true for unrestricted rule")
	}
	if RuleAllowsAll(edition.CommandRule{Name: "bounded", MaxEffect: edition.EffectRead}) {
		t.Fatal("RuleAllowsAll should report false when MaxEffect is set")
	}

	if got := DeclaredPath(""); got != "" {
		t.Fatalf("DeclaredPath(\"\") = %q, want empty", got)
	}
	if got := DisplayPath(""); got != "dws" {
		t.Fatalf("DisplayPath(\"\") = %q, want \"dws\"", got)
	}
	if got := CommandPath(nil); got != "" {
		t.Fatalf("CommandPath(nil) = %q, want empty", got)
	}
	root := &cobra.Command{Use: "dws"}
	if got := CommandPath(root); got != "" {
		t.Fatalf("CommandPath(root) = %q, want empty", got)
	}
	if got := For(nil); got != nil {
		t.Fatalf("For(nil) = %+v, want nil", got)
	}

	var nilSnap *Snapshot
	if nilSnap.Source() != "" || nilSnap.InvalidReason() != "" || nilSnap.Rules() != nil {
		t.Fatal("nil snapshot metadata accessors must return zero values")
	}
	if _, ok := nilSnap.Decision("a/b"); ok {
		t.Fatal("nil snapshot Decision must return false")
	}
	if _, ok := nilSnap.Lookup("a/b"); ok {
		t.Fatal("nil snapshot Lookup must return false")
	}
	if _, _, ok := nilSnap.ResolveIdentifier("a/b"); ok {
		t.Fatal("nil snapshot ResolveIdentifier must return false")
	}
	if nilSnap.SubtreeDenied("a") || nilSnap.SubtreeDenied("") {
		t.Fatal("nil snapshot SubtreeDenied must return false")
	}
	if nilSnap.ViewHash() != "" || nilSnap.DeniedPaths() != nil || nilSnap.Channels() != nil || nilSnap.Hints() != nil {
		t.Fatal("nil snapshot collection accessors must return empty/nil")
	}
}

func TestCrossPlatformCoverageCommandSafetyResolution(t *testing.T) {
	declaredCmd := &cobra.Command{Use: "declared"}
	contractfinal.RegisterRuntimeContractFinal(declaredCmd, contract.ContractFinalPayload{
		Safety: &contract.SafetySpec{Effect: "destructive", Risk: "high"},
	})
	if facts := commandSafety(declaredCmd); facts.effect != edition.EffectDestructive || facts.risk != edition.RiskHigh || facts.invalid != "" {
		t.Fatalf("declared safety = %+v", facts)
	}

	legacyCmd := &cobra.Command{
		Use:         "legacy",
		Annotations: map[string]string{runtimeannotate.AnnotationRisk: "write"},
	}
	if facts := commandSafety(legacyCmd); facts.effect != edition.EffectWrite || facts.risk != edition.RiskMedium {
		t.Fatalf("legacy risk = %+v", facts)
	}

	badLegacyCmd := &cobra.Command{
		Use:         "bad-legacy",
		Annotations: map[string]string{runtimeannotate.AnnotationRisk: "unknown-value"},
	}
	if facts := commandSafety(badLegacyCmd); facts.invalid == "" {
		t.Fatalf("unknown legacy risk = %+v, want invalid", facts)
	}

	gatedCmd := &cobra.Command{
		Use:         "gated",
		Annotations: map[string]string{runtimeannotate.AnnotationRuntimeGate: "confirmDelete"},
	}
	if facts := commandSafety(gatedCmd); facts.effect != edition.EffectWrite || facts.risk != edition.RiskMedium {
		t.Fatalf("gated empty safety = %+v", facts)
	}

	gatedReadCmd := &cobra.Command{
		Use:         "gated-read",
		Annotations: map[string]string{runtimeannotate.AnnotationRuntimeGate: "confirmDelete"},
	}
	contractfinal.RegisterRuntimeContractFinal(gatedReadCmd, contract.ContractFinalPayload{
		Safety: &contract.SafetySpec{Effect: edition.EffectRead, Risk: edition.RiskLow},
	})
	if facts := commandSafety(gatedReadCmd); facts.effect != edition.EffectWrite || facts.risk != edition.RiskMedium {
		t.Fatalf("gated read/low should raise to write/medium, got %+v", facts)
	}

	badEffectCmd := &cobra.Command{Use: "bad-effect"}
	contractfinal.RegisterRuntimeContractFinal(badEffectCmd, contract.ContractFinalPayload{
		Safety: &contract.SafetySpec{Effect: "invalid-effect", Risk: edition.RiskLow},
	})
	if facts := commandSafety(badEffectCmd); !strings.Contains(facts.invalid, "declared effect") {
		t.Fatalf("bad effect = %+v, want declared effect error", facts)
	}

	badRiskCmd := &cobra.Command{Use: "bad-risk"}
	contractfinal.RegisterRuntimeContractFinal(badRiskCmd, contract.ContractFinalPayload{
		Safety: &contract.SafetySpec{Effect: edition.EffectRead, Risk: "invalid-risk"},
	})
	if facts := commandSafety(badRiskCmd); !strings.Contains(facts.invalid, "declared risk") {
		t.Fatalf("bad risk = %+v, want declared risk error", facts)
	}
	if facts := validatedSafety(safetyFacts{invalid: "preset"}); facts.invalid != "preset" {
		t.Fatalf("validatedSafety should preserve existing invalid error, got %+v", facts)
	}
}

func TestCrossPlatformCoverageIdentityIndexAndConflicts(t *testing.T) {
	walk(nil, func(*cobra.Command) { t.Fatal("walk(nil) must not visit") })

	root := &cobra.Command{Use: "dws"}
	navOnly := &cobra.Command{Use: "nav"}
	declaredNav := &cobra.Command{Use: "declared-nav", RunE: func(*cobra.Command, []string) error { return nil }}
	corecmd.ApplyGroupPolicy(declaredNav, corecmd.GroupPolicy{
		Mode: corecmd.GroupNavigationOnly, Positionals: corecmd.PositionalsReject, Recovery: corecmd.RecoverySibling,
	})
	declaredNav.AddCommand(&cobra.Command{Use: "child", RunE: func(*cobra.Command, []string) error { return nil }})

	undeclaredGroup := &cobra.Command{Use: "undeclared", RunE: func(*cobra.Command, []string) error { return nil }}
	undeclaredGroup.AddCommand(&cobra.Command{Use: "sub", RunE: func(*cobra.Command, []string) error { return nil }})

	hybridGroup := &cobra.Command{Use: "hybrid", RunE: func(*cobra.Command, []string) error { return nil }}
	corecmd.ApplyGroupPolicy(hybridGroup, corecmd.GroupPolicy{
		Mode: corecmd.GroupHybrid, Positionals: corecmd.PositionalsReject, Recovery: corecmd.RecoverySibling,
	})
	hybridGroup.AddCommand(&cobra.Command{Use: "item", RunE: func(*cobra.Command, []string) error { return nil }})

	// Same alias claimed by two identities -> owner conflict + canonical conflict.
	leafA := &cobra.Command{Use: "leaf-a", Aliases: []string{" ", "leaf-b"}, RunE: func(*cobra.Command, []string) error { return nil }}
	contractfinal.RegisterRuntimeContractFinal(leafA, contract.ContractFinalPayload{
		Safety: &contract.SafetySpec{Effect: edition.EffectRead, Risk: edition.RiskLow},
		Identity: &contract.ToolIdentitySpec{
			CanonicalPath:  "dup.canon",
			PrimaryCLIPath: "dws nav leaf-a",
			Aliases:        []string{"", "dws shared alias"},
		},
	})
	leafB := &cobra.Command{Use: "leaf-b", Aliases: []string{"claimed-by-other"}, RunE: func(*cobra.Command, []string) error { return nil }}
	contractfinal.RegisterRuntimeContractFinal(leafB, contract.ContractFinalPayload{
		Safety: &contract.SafetySpec{Effect: edition.EffectRead, Risk: edition.RiskLow},
		Identity: &contract.ToolIdentitySpec{
			CanonicalPath: "dup.canon",
			CLIPath:       "dws nav leaf-b",
			Aliases:       []string{"dws shared alias", "dws ghost alias"},
		},
	})
	// Identity with empty PrimaryCLIPath and CLIPath falls back to item.path.
	leafC := &cobra.Command{Use: "leaf-c", RunE: func(*cobra.Command, []string) error { return nil }}
	contractfinal.RegisterRuntimeContractFinal(leafC, contract.ContractFinalPayload{
		Safety:   &contract.SafetySpec{Effect: edition.EffectRead, Risk: edition.RiskLow},
		Identity: &contract.ToolIdentitySpec{},
	})
	// leafB's cobra alias "claimed-by-other" collides with leafA's owner when leafA claims it:
	leafClaimer := &cobra.Command{Use: "claimer", RunE: func(*cobra.Command, []string) error { return nil }}
	contractfinal.RegisterRuntimeContractFinal(leafClaimer, contract.ContractFinalPayload{
		Identity: &contract.ToolIdentitySpec{
			PrimaryCLIPath: "dws nav claimer",
			Aliases:        []string{"dws nav claimed-by-other"},
		},
	})

	// Virtual primary with no live node + entries declaring conflicting Safety, plus an unclaimed entry.
	compatOne := &cobra.Command{Use: "compat-one", RunE: func(*cobra.Command, []string) error { return nil }}
	contractfinal.RegisterRuntimeContractFinal(compatOne, contract.ContractFinalPayload{
		Safety:   &contract.SafetySpec{Effect: edition.EffectRead, Risk: edition.RiskLow},
		Identity: &contract.ToolIdentitySpec{PrimaryCLIPath: "dws virtual/missing"},
	})
	compatTwo := &cobra.Command{Use: "compat-two", RunE: func(*cobra.Command, []string) error { return nil }}
	contractfinal.RegisterRuntimeContractFinal(compatTwo, contract.ContractFinalPayload{
		Safety:   &contract.SafetySpec{Effect: edition.EffectWrite, Risk: edition.RiskMedium},
		Identity: &contract.ToolIdentitySpec{PrimaryCLIPath: "dws virtual/missing"},
	})
	compatNoIdentity := &cobra.Command{Use: "compat-bare", RunE: func(*cobra.Command, []string) error { return nil }}
	// Force compatNoIdentity into virtual/missing by making compatOne declare it as alias:
	contractfinal.RegisterRuntimeContractFinal(compatOne, contract.ContractFinalPayload{
		Safety: &contract.SafetySpec{Effect: edition.EffectRead, Risk: edition.RiskLow},
		Identity: &contract.ToolIdentitySpec{
			PrimaryCLIPath: "dws virtual/missing",
			Aliases:        []string{"dws nav compat-bare"},
		},
	})

	navOnly.AddCommand(leafA, leafB, leafC, leafClaimer, compatOne, compatTwo, compatNoIdentity)
	root.AddCommand(navOnly, declaredNav, undeclaredGroup, hybridGroup)

	idx := buildIdentityIndex(root)
	if idx.conflicts["shared/alias"] == "" {
		t.Fatalf("expected alias owner conflict in %#v", idx.conflicts)
	}
	if idx.conflicts["nav/leaf-b"] == "" {
		t.Fatalf("expected canonical/alias conflict for nav/leaf-b in %#v", idx.conflicts)
	}
	if idx.conflicts["nav/compat-two"] == "" {
		t.Fatalf("expected safety conflict for nav/compat-two in %#v", idx.conflicts)
	}
	if _, ok := idx.owner["nav/leaf-c"]; !ok {
		t.Fatal("expected fallback primary path for leaf-c")
	}
}

func TestCrossPlatformCoverageApplyGateDiscoveryAndSnapshotQueries(t *testing.T) {
	// Nil guards.
	Apply(nil, &Snapshot{})
	Apply(&cobra.Command{Use: "dws"}, nil)

	buildTree := func() *cobra.Command {
		root := &cobra.Command{Use: "dws", SilenceErrors: true, SilenceUsage: true}
		// Unrelated root utility leaf with no evaluation (stays visible in hideDeadBranches).
		version := &cobra.Command{Use: "version"} // non-runnable leaf -> not evaluated

		config := &cobra.Command{Use: "config"}
		policyGroup := &cobra.Command{Use: "policy"}
		policyShow := &cobra.Command{Use: "show", RunE: func(*cobra.Command, []string) error { return nil }}
		contractfinal.RegisterRuntimeContractFinal(policyShow, contract.ContractFinalPayload{
			Identity: &contract.ToolIdentitySpec{CanonicalPath: "config.policy_show", PrimaryCLIPath: "dws config policy show"},
		})
		policyGroup.AddCommand(policyShow)
		config.AddCommand(policyGroup)

		// Channel entry present in tree (api).
		api := &cobra.Command{Use: "api", RunE: func(*cobra.Command, []string) error { return nil }}
		api.Flags().String("endpoint", "", "")

		// Hybrid group with one permitted child and one denied business op.
		hybrid := &cobra.Command{Use: "connect", RunE: func(*cobra.Command, []string) error { return nil }}
		hybrid.Flags().String("token", "", "")
		corecmd.ApplyGroupPolicy(hybrid, corecmd.GroupPolicy{
			Mode: corecmd.GroupHybrid, Positionals: corecmd.PositionalsReject, Recovery: corecmd.RecoverySibling,
		})
		hybridChild := &cobra.Command{Use: "status", RunE: func(*cobra.Command, []string) error { return nil }}
		contractfinal.RegisterRuntimeContractFinal(hybridChild, contract.ContractFinalPayload{
			Safety:   &contract.SafetySpec{Effect: edition.EffectRead, Risk: edition.RiskLow},
			Identity: &contract.ToolIdentitySpec{CanonicalPath: "connect.status", PrimaryCLIPath: "dws connect status"},
		})
		hybrid.AddCommand(hybridChild)

		// Undeclared runnable group (denied).
		undecl := &cobra.Command{Use: "undecl", RunE: func(*cobra.Command, []string) error { return nil }}
		undecl.Flags().String("secret", "", "")
		undeclSub := &cobra.Command{Use: "sub", RunE: func(*cobra.Command, []string) error { return nil }}
		contractfinal.RegisterRuntimeContractFinal(undeclSub, contract.ContractFinalPayload{
			Safety:   &contract.SafetySpec{Effect: edition.EffectWrite, Risk: edition.RiskMedium},
			Identity: &contract.ToolIdentitySpec{CanonicalPath: "undecl.sub", PrimaryCLIPath: "dws undecl sub"},
		})
		undecl.AddCommand(undeclSub)

		// Navigation branch whose children are all denied -> hidden by hideDeadBranches, SubtreeDenied=true.
		calendar := &cobra.Command{Use: "calendar"}
		calDel := &cobra.Command{Use: "delete", Aliases: []string{"rm"}, RunE: func(*cobra.Command, []string) error { return nil }}
		calDel.Flags().String("id", "", "")
		calDel.Flags().Bool("help", false, "")
		contractfinal.RegisterRuntimeContractFinal(calDel, contract.ContractFinalPayload{
			Safety: &contract.SafetySpec{Effect: edition.EffectDestructive, Risk: edition.RiskHigh},
			Identity: &contract.ToolIdentitySpec{
				CanonicalPath:  "calendar.delete",
				PrimaryCLIPath: "dws calendar delete",
				Aliases:        []string{"dws calendar erase"}, // alias with no live node
			},
		})
		calendar.AddCommand(calDel)

		root.AddCommand(version, config, api, hybrid, undecl, calendar)
		return root
	}

	root := buildTree()
	policyShowNode, _, _ := root.Find([]string{"config", "policy", "show"})
	if !IsPolicyDiagnostic(policyShowNode) {
		t.Fatal("expected config/policy/show to be policy diagnostic")
	}
	if For(root) != nil {
		t.Fatal("tree without Apply must have For == nil")
	}
	if err := Gate(root, nil); err != nil {
		t.Fatalf("Gate without Apply = %v, want nil", err)
	}
	if err := DiscoveryDenial(nil, "calendar"); err != nil {
		t.Fatalf("DiscoveryDenial(nil) = %v, want nil", err)
	}

	// Build a conflicting identity inside the tree + active policy with shadowed deny & RuleAllowsAll hint & channel allow.
	conflictLeaf1 := &cobra.Command{Use: "c1", RunE: func(*cobra.Command, []string) error { return nil }}
	contractfinal.RegisterRuntimeContractFinal(conflictLeaf1, contract.ContractFinalPayload{
		Safety:   &contract.SafetySpec{Effect: edition.EffectRead, Risk: edition.RiskLow},
		Identity: &contract.ToolIdentitySpec{CanonicalPath: "conflict.dup", PrimaryCLIPath: "dws conflict c1", Aliases: []string{"dws conflict shared"}},
	})
	conflictLeaf2 := &cobra.Command{Use: "c2", RunE: func(*cobra.Command, []string) error { return nil }}
	contractfinal.RegisterRuntimeContractFinal(conflictLeaf2, contract.ContractFinalPayload{
		Safety:   &contract.SafetySpec{Effect: edition.EffectRead, Risk: edition.RiskLow},
		Identity: &contract.ToolIdentitySpec{CanonicalPath: "conflict.dup", PrimaryCLIPath: "dws conflict c2", Aliases: []string{"dws conflict shared"}},
	})
	conflictGroup := &cobra.Command{Use: "conflict"}
	conflictGroup.AddCommand(conflictLeaf1, conflictLeaf2)
	// Node whose native alias hits channelSet via s.entries in subject.inSet (no live "upgrade" node here).
	upgradeAlias := &cobra.Command{Use: "self-upgrade", Aliases: []string{"upgrade"}, RunE: func(*cobra.Command, []string) error { return nil }}

	root.AddCommand(conflictGroup, upgradeAlias)

	snap := Resolve(&edition.Hooks{
		Name: "test-edition",
		Restrict: func() []edition.CommandRule {
			return []edition.CommandRule{
				{
					Name:             "deny-connect-status",
					Allow:            []string{"api"},
					Deny:             []string{"connect/status"},
					AllowChannels:    []string{"api"},
					AllowUnannotated: true,
				},
				{
					Name: "allow-all",
					Deny: []string{"calendar/**"},
				},
			}
		},
	})
	Apply(root, snap)

	if snap.ViewHash() == "" {
		t.Fatal("active snapshot ViewHash must be non-empty")
	}
	if got := snap.Channels(); len(got) == 0 || !got[0].Allowed {
		t.Fatalf("Channels() = %+v, want allowed api", got)
	}
	if got := snap.Hints(); len(got) < 2 {
		t.Fatalf("Hints() = %+v, want RuleAllowsAll and DenyOverridden hints", got)
	}
	if denied := snap.DeniedPaths(); len(denied) == 0 {
		t.Fatal("expected denied paths in snapshot")
	}

	// Query methods.
	if _, d, ok := snap.ResolveIdentifier("dws calendar erase"); !ok || d.Allowed {
		t.Fatalf("expected alias without live node to resolve to denied primary, got %+v ok=%v", d, ok)
	}
	if d, ok := snap.Lookup("dws calendar erase"); !ok || d.Allowed {
		t.Fatalf("expected Lookup on alias to return denied decision, got %+v ok=%v", d, ok)
	}
	if d, ok := snap.Decision("conflict/c2"); !ok || d.ReasonCode != ReasonIdentityConflict {
		t.Fatalf("expected conflict/c2 to fail closed with identity conflict, got %+v ok=%v", d, ok)
	}
	if _, _, ok := snap.ResolveIdentifier("nonexistent/cmd"); ok {
		t.Fatal("ResolveIdentifier on unknown command must be false")
	}
	if _, ok := snap.Lookup("nonexistent/cmd"); ok {
		t.Fatal("Lookup on unknown command must be false")
	}
	if snap.SubtreeDenied("connect") {
		t.Fatal("connect has allowed child connect/status, so SubtreeDenied must be false")
	}

	// Gate checks on hybrid, allowed leaf, and denied node.
	if err := Gate(upgradeAlias, nil); err == nil {
		t.Fatal("expected Gate denial when self-upgrade alias matches channelSet(upgrade) without AllowChannels")
	} else if apperrors.ExitCode(err) != 3 {
		t.Fatalf("unexpected exit code %d for %v", apperrors.ExitCode(err), err)
	}

	// Add a second snapshot with calendar/* denied to test DiscoveryDenial & hideDeadBranches.
	root2 := buildTree()
	snap2 := Resolve(&edition.Hooks{
		Name: "strict-edition",
		Restrict: func() []edition.CommandRule {
			return []edition.CommandRule{{Name: "only-connect-status", Allow: []string{"connect/status"}}}
		},
	})
	Apply(root2, snap2)
	if !snap2.SubtreeDenied("calendar") {
		t.Fatal("calendar subtree must be fully denied")
	}
	if err := DiscoveryDenial(snap2, "calendar"); err == nil || !strings.Contains(err.Error(), ReasonAllChildrenDenied) {
		t.Fatalf("DiscoveryDenial(calendar) = %v, want %s", err, ReasonAllChildrenDenied)
	}
	if err := DiscoveryDenial(snap2, "calendar/delete"); err == nil {
		t.Fatal("DiscoveryDenial(calendar/delete) must return denial error")
	}
	if err := DiscoveryDenial(snap2, "connect"); err != nil {
		t.Fatalf("DiscoveryDenial(connect) = %v, want nil", err)
	}
	calNode, _, _ := root2.Find([]string{"calendar"})
	if !calNode.Hidden {
		t.Fatal("hideDeadBranches must mark all-denied calendar group Hidden")
	}
	hybridNode, _, _ := root2.Find([]string{"connect"})
	if err := Gate(hybridNode, []string{"typo"}); err != nil {
		t.Fatalf("Gate on recovering hybrid with positional = %v, want nil", err)
	}
	if err := Gate(hybridNode, nil); err == nil {
		t.Fatal("Gate on denied hybrid business op must return error")
	}
	statusNode, _, _ := root2.Find([]string{"connect", "status"})
	if err := Gate(statusNode, nil); err != nil {
		t.Fatalf("Gate on allowed node = %v, want nil", err)
	}
	if err := hybridNode.RunE(hybridNode, nil); err == nil {
		t.Fatal("denied hybrid RunE must return denial")
	}
	undeclNode, _, _ := root2.Find([]string{"undecl"})
	if err := undeclNode.RunE(undeclNode, nil); err == nil {
		t.Fatal("denied undeclared group RunE must return denial")
	}
	var hiddenSecret, visibleHelp bool
	if f := undeclNode.Flags().Lookup("secret"); f != nil {
		hiddenSecret = f.Hidden
	}
	calDelNode, _, _ := root2.Find([]string{"calendar", "delete"})
	if f := calDelNode.Flags().Lookup("help"); f != nil {
		visibleHelp = !f.Hidden
	}
	if !hiddenSecret || !visibleHelp {
		t.Fatalf("flag visibility: hiddenSecret=%v visibleHelp=%v", hiddenSecret, visibleHelp)
	}

	// Ensure errors.Is behaves as classified validation error on Denied root leaf.
	if err := calDelNode.PersistentPreRunE(calDelNode, nil); err != nil {
		t.Fatalf("leaf stub PersistentPreRunE = %v, want nil", err)
	}
	if err := calDelNode.PersistentPostRunE(calDelNode, nil); err != nil {
		t.Fatalf("leaf stub PersistentPostRunE = %v, want nil", err)
	}
	var typed *apperrors.Error
	err := calDelNode.RunE(calDelNode, nil)
	if !errors.As(err, &typed) || typed.Category != apperrors.CategoryValidation {
		t.Fatalf("leaf stub denial = %v, want validation *Error", err)
	}
}
