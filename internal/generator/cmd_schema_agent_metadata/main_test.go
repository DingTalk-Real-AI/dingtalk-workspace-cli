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

package main

import (
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/cli"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/generator/agentmetadata"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/generator/outputguard"
)

func TestMainValidatesInMemoryWithoutDiskOutput(t *testing.T) {
	repositoryRoot, err := filepath.Abs(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	oldArgs, oldFlags := os.Args, flag.CommandLine
	t.Cleanup(func() {
		os.Args, flag.CommandLine = oldArgs, oldFlags
	})
	flag.CommandLine = flag.NewFlagSet("schema-agent-metadata-memory", flag.ContinueOnError)
	os.Args = []string{"cmd_schema_agent_metadata", "-root", repositoryRoot}
	main()
	if _, err := os.Stat(filepath.Join(repositoryRoot, "internal/cli/schema_agent_metadata")); !os.IsNotExist(err) {
		t.Fatalf("in-memory run must not write retired schema_agent_metadata/: %v", err)
	}
}

func TestMainGeneratesMetadataToTemporaryDirectory(t *testing.T) {
	repositoryRoot, err := filepath.Abs(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	oldArgs, oldFlags := os.Args, flag.CommandLine
	t.Cleanup(func() {
		os.Args, flag.CommandLine = oldArgs, oldFlags
	})
	flag.CommandLine = flag.NewFlagSet("schema-agent-metadata-coverage", flag.ContinueOnError)
	os.Args = []string{"cmd_schema_agent_metadata", "-root", repositoryRoot, "-output-dir", t.TempDir()}
	main()
}

func TestLoadEffectiveCommandRegistryProjectionReconcilesAliases(t *testing.T) {
	registry, err := loadEffectiveCommandRegistryProjection(true)
	if err != nil {
		t.Fatalf("loadEffectiveCommandRegistryProjection() error = %v", err)
	}
	if registry.ToolCount == 0 || !registry.ProductIDs["calendar"] {
		t.Fatalf("registry = %#v", registry)
	}
	if got := registry.ToolPaths["aitable record list"]; got != "aitable record query" {
		t.Fatalf("alias primary path = %q, want aitable record query", got)
	}
	if got := registry.ToolPaths["aitable.query_records"]; got != "aitable record query" {
		t.Fatalf("canonical primary path = %q, want aitable record query", got)
	}
	if registry.Hash == "" {
		t.Fatalf("registry hash is empty: %#v", registry)
	}
}

func TestLoadEffectiveCommandRegistryProjectionRejectsDisabledValidation(t *testing.T) {
	if _, err := loadEffectiveCommandRegistryProjection(false); err == nil || !strings.Contains(err.Error(), "cannot be disabled") {
		t.Fatalf("disabled validation error = %v", err)
	}
}

func TestProjectEffectiveCommandRegistryKeepsManualOnlyCommand(t *testing.T) {
	effective := cli.EffectiveCommandRegistry{Commands: []cli.CommandSpec{
		{
			CanonicalPath:  "base.get_item",
			PrimaryCLIPath: "base item get",
			Visibility:     cli.SchemaVisibilityPublic,
			Source:         "contract_identity",
		},
		{
			CanonicalPath:  "helper.add_item",
			PrimaryCLIPath: "helper item add",
			Visibility:     cli.SchemaVisibilityPublic,
			Source:         "reviewed_manual_hint",
		},
	}}

	projection := projectEffectiveCommandRegistry(effective)
	if projection.ToolCount != 2 {
		t.Fatalf("ToolCount = %d, want 2", projection.ToolCount)
	}
	if got := projection.ToolPaths["helper.add_item"]; got != "helper item add" {
		t.Fatalf("manual-only canonical projection = %q", got)
	}
	if !projection.ProductIDs["helper"] {
		t.Fatal("manual-only product was dropped from Agent metadata projection")
	}
}

func TestWriteMetadataDirectorySplitsDomains(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "stale.json"), []byte("{}"), 0o644); err != nil {
		t.Fatalf("WriteFile(stale) error = %v", err)
	}
	metadata := agentmetadata.File{
		Version:    1,
		SourceHash: "sha256:test",
		Products: map[string]agentmetadata.ProductMetadata{
			"calendar": {UseWhen: []string{"日程"}},
			"contact":  {UseWhen: []string{"联系人"}},
		},
		Tools: map[string]agentmetadata.ToolMetadata{
			"calendar event create": {Effect: "write"},
			"contact user get-self": {Effect: "read"},
		},
	}
	if err := writeMetadataDirectory(dir, metadata); err != nil {
		t.Fatalf("writeMetadataDirectory() error = %v", err)
	}

	indexData, err := os.ReadFile(filepath.Join(dir, "index.json"))
	if err != nil {
		t.Fatalf("ReadFile(index) error = %v", err)
	}
	var index agentMetadataIndex
	if err := json.Unmarshal(indexData, &index); err != nil {
		t.Fatalf("json.Unmarshal(index) error = %v", err)
	}
	if got := index.Domains; len(got) != 2 || got[0] != "calendar" || got[1] != "contact" {
		t.Fatalf("domains = %#v", got)
	}

	calendarData, err := os.ReadFile(filepath.Join(dir, "calendar.json"))
	if err != nil {
		t.Fatalf("ReadFile(calendar) error = %v", err)
	}
	var calendar agentMetadataDomain
	if err := json.Unmarshal(calendarData, &calendar); err != nil {
		t.Fatalf("json.Unmarshal(calendar) error = %v", err)
	}
	if calendar.ProductID != "calendar" || len(calendar.Tools) != 1 || calendar.Tools["calendar event create"].Effect != "write" {
		t.Fatalf("calendar metadata = %#v", calendar)
	}
	if _, err := os.Stat(filepath.Join(dir, "stale.json")); !os.IsNotExist(err) {
		t.Fatalf("unexpected stale metadata file: %v", err)
	}
}

func TestValidateAgentMetadataOutputIsolationRejectsHintOverlaps(t *testing.T) {
	root := t.TempDir()
	hintsRelative := filepath.Join("internal", "cli", "schema_hints")
	hintsPath := filepath.Join(root, hintsRelative)
	if err := os.MkdirAll(filepath.Join(hintsPath, "metadata"), 0o755); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(hintsPath, "metadata", "sample.json")
	const markerContents = `{"version":1}`
	if err := os.WriteFile(marker, []byte(markerContents), 0o644); err != nil {
		t.Fatal(err)
	}
	inputs := []outputguard.Input{{Name: "structured hint input directory", Path: hintsRelative}}
	err := validateAgentMetadataOutputIsolation(root, inputs, marker, "", "")
	if err == nil || !strings.Contains(err.Error(), "-output") {
		t.Fatalf("validateAgentMetadataOutputIsolation() error = %v", err)
	}
	err = validateAgentMetadataOutputIsolation(root, inputs, "", hintsPath, "")
	if err == nil || !strings.Contains(err.Error(), "structured hint") {
		t.Fatalf("validateAgentMetadataOutputIsolation(dir) error = %v", err)
	}
}

func TestValidateAgentMetadataOutputIsolationAllowsSeparateHintTargets(t *testing.T) {
	root := t.TempDir()
	hintsRelative := filepath.Join("internal", "cli", "schema_hints")
	hintsPath := filepath.Join(root, hintsRelative)
	if err := os.MkdirAll(filepath.Join(hintsPath, "selection"), 0o755); err != nil {
		t.Fatal(err)
	}
	err := validateAgentMetadataOutputIsolation(
		root,
		[]outputguard.Input{{Name: "structured hint input directory", Path: hintsRelative}},
		filepath.Join(root, "metadata.json"),
		filepath.Join(root, "split"),
		filepath.Join(root, "audit", "metadata-audit.json"),
	)
	if err != nil {
		t.Fatalf("validateAgentMetadataOutputIsolation() error = %v", err)
	}
}

func TestValidateAgentMetadataOutputIsolationProtectsAllSourceKinds(t *testing.T) {
	root := t.TempDir()
	skillPath := filepath.Join(root, "skills/multi/dingtalk-shared/SKILL.md")
	hintsDir := filepath.Join(root, "internal/cli/schema_hints")
	if err := os.MkdirAll(filepath.Dir(skillPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(hintsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(skillPath, []byte("# Skill\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(hintsDir, "reviewed.json"), []byte(`{}`), 0o644); err != nil {
		t.Fatal(err)
	}
	inputs := []outputguard.Input{
		{Name: "main Skill input", Path: "skills/multi/dingtalk-shared/SKILL.md"},
		{Name: "structured hint input directory", Path: "internal/cli/schema_hints"},
	}
	for _, test := range []struct {
		name      string
		output    string
		outputDir string
		want      string
	}{
		{name: "skill file", output: skillPath, want: "main Skill input"},
		{name: "hint directory", outputDir: hintsDir, want: "structured hint input directory"},
		{name: "inside hint directory", output: filepath.Join(hintsDir, "generated.json"), want: "structured hint input directory"},
	} {
		t.Run(test.name, func(t *testing.T) {
			err := validateAgentMetadataOutputIsolation(root, inputs, test.output, test.outputDir, "")
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("validateAgentMetadataOutputIsolation() error = %v, want %q", err, test.want)
			}
		})
	}
}

func TestValidateSelectionCoverageAllowsEmptyProjection(t *testing.T) {
	root := t.TempDir()
	if err := validateSelectionCoverage(root, "internal/cli/schema_hints", commandRegistryProjection{}); err != nil {
		t.Fatalf("empty coverage projection must pass: %v", err)
	}
}

func TestValidateSelectionCoverageRequiresContractFinalWhenCoverageRemains(t *testing.T) {
	root := t.TempDir()
	registry := commandRegistryProjection{
		CanonicalToolPaths: map[string]string{"sample.run": "sample run"},
		ProductIDs:         map[string]bool{"sample": true},
	}
	err := validateSelectionCoverage(root, "", registry)
	if err == nil || !strings.Contains(err.Error(), "ProductDecl/ContractFinal selection coverage incomplete") {
		t.Fatalf("validateSelectionCoverage() error = %v", err)
	}
}

func TestValidateSelectionCoverageIgnoresHintsDirArg(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "hints", "selection"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := validateSelectionCoverage(root, "hints", commandRegistryProjection{}); err != nil {
		t.Fatalf("hintsDir arg is ignored for coverage: %v", err)
	}
}

func TestValidateAgentMetadataOutputAllowlist(t *testing.T) {
	root := t.TempDir()
	canonicalDir := filepath.Join(root, "internal/cli/schema_agent_metadata")
	canonicalAudit := filepath.Join(root, "internal/cli/schema_agent_metadata_audit.json")
	if err := validateAgentMetadataOutputAllowlist(root, "", canonicalDir, canonicalAudit); err != nil {
		t.Fatalf("canonical outputs rejected: %v", err)
	}
	if err := validateAgentMetadataOutputAllowlist(root, "", filepath.Join(root, "internal/cli/schema_hints"), ""); err == nil || !strings.Contains(err.Error(), "not a canonical generated delivery target") {
		t.Fatalf("non-canonical repository output error = %v", err)
	}
	if err := validateAgentMetadataOutputAllowlist(root, "", filepath.Join(t.TempDir(), "metadata"), ""); err != nil {
		t.Fatalf("external temporary output rejected: %v", err)
	}
}
