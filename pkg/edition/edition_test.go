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

package edition

import (
	"testing"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/pkg/agentproduct"
)

func TestClawTypeDefaultsToOSSValue(t *testing.T) {
	t.Setenv(agentproduct.EnvName, "")
	prev := Get()
	defer Override(prev)

	Override(defaultHooks())
	if got := ClawType(); got != DefaultOSSClawType {
		t.Fatalf("ClawType() = %q, want %q", got, DefaultOSSClawType)
	}
}

func TestClawTypeUsesOverlayValue(t *testing.T) {
	t.Setenv(agentproduct.EnvName, "")
	prev := Get()
	defer Override(prev)

	Override(&Hooks{Name: "overlay", ClawTypeValue: "wukong"})
	if got := ClawType(); got != "wukong" {
		t.Fatalf("ClawType() = %q, want overlay value %q", got, "wukong")
	}
}

func TestClawTypeUsesValidAgentProduct(t *testing.T) {
	t.Setenv(agentproduct.EnvName, " qwenwork ")
	prev := Get()
	defer Override(prev)

	Override(&Hooks{Name: "overlay", ClawTypeValue: "wukong"})
	if got := ClawType(); got != "qwenwork" {
		t.Fatalf("ClawType() = %q, want qwenwork", got)
	}
}

func TestClawTypeInvalidAgentProductFallsBackToOverlay(t *testing.T) {
	t.Setenv(agentproduct.EnvName, "qwen work")
	prev := Get()
	defer Override(prev)

	Override(&Hooks{Name: "overlay", ClawTypeValue: "wukong"})
	if got := ClawType(); got != "wukong" {
		t.Fatalf("ClawType() = %q, want overlay fallback wukong", got)
	}
}

func TestOpenStaticServersIncludesCoreProducts(t *testing.T) {
	servers := openStaticServers()
	byID := make(map[string]ServerInfo, len(servers))
	for _, server := range servers {
		byID[server.ID] = server
	}

	required := []string{"aitable", "aitable-helper", "calendar", "todo", "doc", "chat", "mail", "oa"}
	for _, id := range required {
		if _, ok := byID[id]; !ok {
			t.Errorf("openStaticServers() missing required product %q", id)
		}
	}

	helper := byID["aitable-helper"]
	if helper.Endpoint == "" {
		t.Fatal("aitable-helper has empty endpoint")
	}
}

func TestOpenVisibleProductsExcludesCompatibilityOnlyCommands(t *testing.T) {
	visible := openVisibleProducts()
	byID := make(map[string]bool, len(visible))
	for _, id := range visible {
		byID[id] = true
	}
	if byID["mcp-meta"] {
		t.Fatal("mcp-meta is helper-only and must not appear in VisibleProducts")
	}
	if byID["drive-internal"] {
		t.Fatal("drive-internal is helper-only and must not appear in VisibleProducts")
	}
	if byID["dingtalk-file"] {
		t.Fatal("dingtalk-file is helper-only and must not appear in VisibleProducts")
	}
}

func TestCrossPlatformCoverageOpenVisibleProductsIncludesDingTalkTag(t *testing.T) {
	visible := openVisibleProducts()
	count := 0
	for _, id := range visible {
		if id == "dingtalk-tag" {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("openVisibleProducts() dingtalk-tag count = %d, want 1", count)
	}
}

func TestCrossPlatformCoverageConferenceIsVisibleTopLevelProduct(t *testing.T) {
	visible := openVisibleProducts()
	foundVisible := false
	for _, id := range visible {
		if id == "conference" {
			foundVisible = true
			break
		}
	}
	if !foundVisible {
		t.Fatal("conference must appear in VisibleProducts")
	}

	foundEndpoint := false
	for _, server := range openSupplementServers() {
		if server.ID == "conference" {
			foundEndpoint = server.Endpoint == "https://mcp-gw.dingtalk.com/server/8bdad53455a0f4fe88bda77ecca5147d12d1bdef1cf6aa8ed41e01d8111d5d9b"
		}
	}
	if !foundEndpoint {
		t.Fatal("openSupplementServers() missing conference MCP endpoint")
	}
}

func TestOpenSupplementServersIncludesMCPMeta(t *testing.T) {
	servers := openSupplementServers()
	foundMCPMeta := false
	foundWhiteboard := false
	foundContract := false
	foundDriveInternal := false
	foundDingTalkFile := false
	for _, server := range servers {
		if server.ID == "contract" {
			foundContract = server.Endpoint == "https://mcp-gw.dingtalk.com/server/571e843ffa2f7546207fcae482d0d47a43bb7e5317bc717172998e1e00691710" &&
				len(server.Prefixes) == 0
		}
		if server.ID == "whiteboard" {
			foundWhiteboard = server.Endpoint == "https://mcp-gw.dingtalk.com/server/whiteboard"
		}
		if server.ID == "drive-internal" {
			foundDriveInternal = true
			if server.Endpoint != "https://mcp-gw.dingtalk.com/server/e48ff8134b3e4ff6fe3a9cbae8b440869083f0213bd8879c91b080e703162e02" {
				t.Fatalf("drive-internal endpoint = %q, want the registered internal capability endpoint", server.Endpoint)
			}
			if len(server.Prefixes) != 0 {
				t.Fatal("drive-internal must remain helper-only without command prefixes")
			}
		}
		if server.ID == "dingtalk-file" {
			foundDingTalkFile = true
			if server.Endpoint != "https://mcp-gw.dingtalk.com/server/d48b09ddafc89bf921b777ff428f8fc88b14805ccdd9680e02b7be318e7ed4b4" {
				t.Fatalf("dingtalk-file endpoint = %q, want the registered file service endpoint", server.Endpoint)
			}
			if len(server.Prefixes) != 0 {
				t.Fatal("dingtalk-file must remain helper-only without command prefixes")
			}
		}
		if server.ID != "mcp-meta" {
			continue
		}
		foundMCPMeta = true
		if server.Endpoint == "" {
			t.Fatal("mcp-meta has empty endpoint")
		}
		if len(server.Prefixes) != 0 {
			t.Fatal("mcp-meta must remain helper-only without command prefixes")
		}
	}
	if !foundMCPMeta {
		t.Fatal("openSupplementServers() missing mcp-meta")
	}
	if !foundWhiteboard {
		t.Fatal("openSupplementServers() missing helper-only whiteboard endpoint")
	}
	if !foundContract {
		t.Fatal("openSupplementServers() missing explicitly wired contract endpoint")
	}
	if !foundDriveInternal {
		t.Fatal("openSupplementServers() missing helper-only drive-internal endpoint")
	}
	if !foundDingTalkFile {
		t.Fatal("openSupplementServers() missing helper-only dingtalk-file endpoint")
	}
}

func TestCrossPlatformCoverageOpenSupplementServersExcludesRetiredEduEndpoints(t *testing.T) {
	retiredProducts := map[string]bool{
		"edu-contact":     true,
		"edu-group":       true,
		"edu-app":         true,
		"edu-familygroup": true,
		"college-contact": true,
	}

	for _, server := range openSupplementServers() {
		if retiredProducts[server.ID] {
			t.Errorf("openSupplementServers() still exposes retired endpoint %q", server.ID)
		}
		for _, prefix := range server.Prefixes {
			if retiredProducts[prefix] {
				t.Errorf("openSupplementServers() endpoint %q still routes retired prefix %q", server.ID, prefix)
			}
		}
	}
}

func TestCrossPlatformCoverageMindSupplementEndpointUsesApprovedGateway(t *testing.T) {
	count := 0
	for _, server := range Get().SupplementServers() {
		if server.ID != "mind" {
			continue
		}
		count++
		if server.Endpoint != "https://mcp-gw.dingtalk.com/server/mind" || len(server.Prefixes) != 0 {
			t.Fatalf("unexpected mind registration: %#v", server)
		}
	}
	if count != 1 {
		t.Fatalf("mind registered %d times, want 1", count)
	}
}
