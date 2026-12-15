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

// Package editiontest provides contract-test helpers that any edition.Hooks
// implementation (open-source or overlay) must satisfy. It lives in a
// non-_test package so external modules can import and run these checks.
package editiontest

import (
	"strings"
	"testing"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/cmdpolicy"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/pkg/edition"
)

// RunContractTests validates that the supplied Hooks implementation
// satisfies the behavioural contract required by the open-source core.
// Call this from both the open-source test suite and any overlay's tests.
func RunContractTests(t *testing.T, h *edition.Hooks) {
	t.Helper()

	if h == nil {
		t.Fatal("Hooks must not be nil")
	}

	t.Run("Name", func(t *testing.T) {
		if h.Name == "" {
			t.Error("Hooks.Name must be non-empty")
		}
	})

	t.Run("ConfigDir", func(t *testing.T) {
		if h.ConfigDir != nil {
			dir := h.ConfigDir()
			if dir == "" {
				t.Error("ConfigDir() must return a non-empty path when set")
			}
		}
	})

	t.Run("MergeHeaders_preserves_base", func(t *testing.T) {
		if h.MergeHeaders == nil {
			return
		}
		base := map[string]string{"x-test": "value"}
		merged := h.MergeHeaders(base)
		if merged == nil {
			t.Fatal("MergeHeaders must return a non-nil map")
		}
		if merged["x-test"] != "value" {
			t.Error("MergeHeaders must preserve base headers")
		}
	})

	t.Run("StaticServers_non_empty_when_set", func(t *testing.T) {
		if h.StaticServers == nil {
			return
		}
		servers := h.StaticServers()
		if len(servers) == 0 {
			t.Error("StaticServers() must return at least one server when set")
		}
		for i, s := range servers {
			if s.ID == "" || s.Endpoint == "" {
				t.Errorf("StaticServers()[%d]: ID and Endpoint must be non-empty", i)
			}
		}
	})

	t.Run("VisibleProducts_non_empty_when_set", func(t *testing.T) {
		if h.VisibleProducts == nil {
			return
		}
		products := h.VisibleProducts()
		if len(products) == 0 {
			t.Error("VisibleProducts() must return at least one product when set")
		}
	})

	t.Run("SupplementServers_valid_when_set", func(t *testing.T) {
		if h.SupplementServers == nil {
			return
		}
		servers := h.SupplementServers()
		if len(servers) == 0 {
			t.Error("SupplementServers() must return at least one server when set")
		}
		for i, s := range servers {
			if s.ID == "" || s.Endpoint == "" {
				t.Errorf("SupplementServers()[%d]: ID and Endpoint must be non-empty", i)
			}
		}
	})

	t.Run("FallbackServers_superset_of_supplement", func(t *testing.T) {
		if h.FallbackServers == nil || h.SupplementServers == nil {
			return
		}
		fallback := h.FallbackServers()
		if len(fallback) == 0 {
			t.Error("FallbackServers() must return at least one server when set")
		}
		fbIDs := make(map[string]bool, len(fallback))
		for _, s := range fallback {
			fbIDs[s.ID] = true
		}
		for _, s := range h.SupplementServers() {
			if !fbIDs[s.ID] {
				t.Errorf("SupplementServers ID %q not found in FallbackServers", s.ID)
			}
		}
	})

	t.Run("Restrict_rules_valid_when_set", func(t *testing.T) {
		checkRestrictContract(t, h.Restrict)
	})

	t.Run("DiscoveryURL_valid_when_set", func(t *testing.T) {
		if h.DiscoveryURL == "" {
			return
		}
		if !strings.HasPrefix(h.DiscoveryURL, "https://") {
			t.Errorf("DiscoveryURL must start with https://, got %q", h.DiscoveryURL)
		}
	})
}

func checkRestrictContract(tb testing.TB, restrict func() []edition.CommandRule) {
	tb.Helper()
	if restrict == nil {
		return
	}
	// An invalid rule set does not disable restriction at runtime: it
	// denies every business command. Catch it at build time instead.
	rules := restrict()
	if err := cmdpolicy.ValidateRules(rules); err != nil {
		tb.Fatalf("Restrict() returned an invalid rule set: %v", err)
	}
	if len(rules) == 0 {
		tb.Log("Restrict() returns no rules: every business command is denied")
	}
	for _, rule := range rules {
		if cmdpolicy.RuleAllowsAll(rule) {
			tb.Logf("rule %q has no Allow and no effect/risk ceiling: it allows every declared non-channel command", rule.Name)
		}
		if len(rule.AllowChannels) > 0 {
			tb.Logf("rule %q opens channel entries %v: these commands can reach operations the rule cannot see", rule.Name, rule.AllowChannels)
		}
	}
}
