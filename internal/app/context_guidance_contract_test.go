// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package app

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/cli"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/spf13/pflag"
)

const expectedECCommandCount = 107

func TestCrossPlatformCoverageContextGuidanceAllLeafSchemaMatchesFlags(t *testing.T) {
	root := newECTrialTestRoot()
	registry, err := cli.BuildEffectiveCommandRegistry(root)
	if err != nil {
		t.Fatal(err)
	}
	canonicals := []string{}
	for _, command := range registry.Commands {
		if strings.HasPrefix(command.CanonicalPath, "ec.") {
			canonicals = append(canonicals, command.CanonicalPath)
		}
	}
	snapshot := schemaContractPayloadForBoundCanonicals(t, root, canonicals...)
	if len(canonicals) != expectedECCommandCount || len(snapshot.Tools) != expectedECCommandCount {
		t.Fatalf("Context surface changed: %d/%d", len(canonicals), len(snapshot.Tools))
	}
	for canonical, definition := range snapshot.Tools {
		t.Run(canonical, func(t *testing.T) {
			path := schemaContractString(definition["primary_cli_path"])
			cmd := exactCommandForTest(root, path)
			if cmd == nil || cmd.RunE == nil || definition["result"] == nil {
				t.Fatalf("unexecutable or missing result: %v", definition)
			}
			parameters := schemaContractMap(definition["parameters"])
			for name, parameter := range parameters {
				flag := schemaContractCommandFlag(cmd, name)
				if flag == nil || schemaContractFlagDefault(flag) != schemaContractString(parameter["default"]) {
					t.Fatalf("flag/default drift: %s %v", name, parameter)
				}
			}
			cmd.LocalNonPersistentFlags().VisitAll(func(flag *pflag.Flag) {
				if !flag.Hidden && flag.Name != "help" && parameters[flag.Name] == nil {
					t.Errorf("--%s missing in final Schema", flag.Name)
				}
			})
			if definition["effect"] == "read" && definition["confirmation"] != "not_required" {
				t.Fatalf("read confirmation drift: %v", definition)
			}
			if canonical == "ec.init" {
				if definition["effect"] != "write" || definition["risk"] != "low" || definition["confirmation"] != "not_required" || definition["interface_mode"] != "local" || definition["idempotency"] != "idempotent" {
					t.Fatalf("local init safety drift: %v", definition)
				}
				return
			}
			if definition["effect"] != "read" && definition["confirmation"] != "user_required" {
				t.Fatalf("write confirmation drift: %v", definition)
			}
		})
	}
}

func TestCrossPlatformCoverageContextGuidanceRecoveryActionsAreReadCommands(t *testing.T) {
	for _, tc := range []struct {
		path               string
		flags              map[string]string
		reason, code, want string
	}{
		{"ec task status", map[string]string{"operation-id": "op-a"}, "context_file_operation_failed", "FILE_UPLOAD_EXPIRED", "dws ec task status --operation-id op-a --format json"},
		{"ec file capabilities", map[string]string{"context-set": "set-a"}, "context_file_unavailable", "", "dws ec file capabilities --context-set set-a --format json"},
		{"ec file version", map[string]string{"context-set": "98a997be-739f-4e99-85df-bcb8cc687de3", "file-id": "file-a"}, "context_business_error", "SOURCE_MANAGED_EXTERNALLY", "dws ec source ls --context-set 98a997be-739f-4e99-85df-bcb8cc687de3 --format json"},
		{"ec file replace", map[string]string{"context-set": "98a997be-739f-4e99-85df-bcb8cc687de3", "file-id": "file-a"}, "context_business_error", "VERSION_CONFLICT", "dws ec file version --context-set 98a997be-739f-4e99-85df-bcb8cc687de3 --file-id file-a --format json"},
		{"ec file replace", map[string]string{"context-set": "98a997be-739f-4e99-85df-bcb8cc687de3", "file-id": "file-a"}, "context_business_error", "LEARNING_IN_PROGRESS", "dws ec item availability --context-set 98a997be-739f-4e99-85df-bcb8cc687de3 --item-ids file-a --format json"},
		{"ec file replace-status", map[string]string{"context-set": "98a997be-739f-4e99-85df-bcb8cc687de3", "file-id": "file-a", "operation-id": "rpR-op1"}, "context_business_error", "CHAT-B100-01-01-013", "dws ec file replace-status --context-set 98a997be-739f-4e99-85df-bcb8cc687de3 --file-id file-a --operation-id rpR-op1 --format json"},
		{"ec item status", map[string]string{"context-set": "set-a", "scope": "space"}, "context_output_contract_missing", "", "dws ec stat --context-set set-a --view metadata --format json"},
		{"ec source status", map[string]string{"context-set": "set-a", "source-id": "source-a"}, "context_output_contract_missing", "", "dws ec item status --context-set set-a --source-id source-a --format json"},
		{"ec source status", map[string]string{"context-set": "set-a", "source-id": "--bad"}, "context_output_contract_missing", "", "dws ec source status --help"},
		{"ec item stat", map[string]string{"context-set": "set-a", "source-id": "source-a"}, "context_business_error", "SOURCE_GENERATION_CHANGED", "dws ec source status --context-set set-a --source-id source-a --format json"},
		{"ec source status", map[string]string{"context-set": "set-a", "source-id": "--bad"}, "context_business_error", "SOURCE_NOT_FOUND", "dws ec source status --help"},
		{"ec read", map[string]string{"context-set": "set-a", "page-id": "page-a", "task-id": "task-a"}, "context_wiki_edit_failed", "", "dws ec wiki task status --context-set set-a --page-id page-a --task-id task-a --format json"},
		{"ec wiki ls", map[string]string{"context-set": "set-a"}, "context_business_error", "DEPENDENCY_UNAVAILABLE", "dws ec tree --context-set set-a --format json"},
		{"ec item stat", map[string]string{"context-set": "98a997be-739f-4e99-85df-bcb8cc687de3", "source-id": "source-a"}, "context_business_error", "SOURCE_GENERATION_CHANGED", "dws ec item status --context-set 98a997be-739f-4e99-85df-bcb8cc687de3 --source-id source-a --format json"},
		{"ec acl get", map[string]string{"context-set": "set-a"}, "context_business_error", "CONTEXT_SET_ACCESS_VERSION_CHANGED", "dws ec acl get --context-set set-a --format json"},
		{"ec stat", map[string]string{"context-set": "--help"}, "context_business_error", "NOT_FOUND_OR_FORBIDDEN", "dws ec stat --help"},
		{"ec search", map[string]string{"context-set": "set-a"}, "context_business_error", "NOT_FOUND_OR_FORBIDDEN", "dws ec stat --context-set set-a --view metadata --format json"},
	} {
		t.Run(tc.path+"/"+tc.code, func(t *testing.T) {
			root := newECTrialTestRoot()
			cmd := exactCommandForTest(root, tc.path)
			for name, value := range tc.flags {
				if err := cmd.Flags().Set(name, value); err != nil {
					t.Fatal(err)
				}
			}
			got := contextRecoveryActions(cmd, tc.path, tc.reason, tc.code)
			if !reflect.DeepEqual(got, []string{tc.want}) {
				t.Fatalf("unsafe or incorrect action: %v", got)
			}
			action := strings.Fields(got[0])[1:]
			target, remaining, err := root.Find(action)
			if err != nil || target == root || target.RunE == nil {
				t.Fatalf("missing action command: %v %v", action, err)
			}
			if err := target.ParseFlags(remaining); err != nil && !errors.Is(err, pflag.ErrHelp) {
				t.Fatalf("invalid action flags: %v", err)
			}
			if strings.HasSuffix(got[0], " --help") {
				return
			}
			if err := target.ValidateRequiredFlags(); err != nil {
				t.Fatalf("missing action parameters: %v", err)
			}
		})
	}
}

func TestCrossPlatformCoverageContextGuidancePreservesOriginalDiagnostics(t *testing.T) {
	cmd := newContextSetGetCommand(&contextRuntime{})
	original := apperrors.NewAPI("wrapped", apperrors.WithReason("context_business_error"), apperrors.WithHint("native hint"), apperrors.WithActions("native action"), apperrors.WithServerDiag(apperrors.ServerDiagnostics{ServerErrorCode: "UNKNOWN_NEW_CODE", TraceID: "synthetic-trace"}))
	got := contextRecoverError(original, cmd, "ec stat", "read")
	var typed *apperrors.Error
	if !errors.As(got, &typed) || !errors.Is(got, original) || typed.Hint != "native hint" || !reflect.DeepEqual(typed.Actions, []string{"native action"}) || typed.ServerDiag.TraceID != "synthetic-trace" {
		t.Fatalf("diagnostics changed: %+v", got)
	}
	foreign := apperrors.NewAPI("lower transport", apperrors.WithReason("transport_error"))
	if contextRecoverError(foreign, cmd, "ec stat", "read") != foreign {
		t.Fatal("foreign error was reclassified")
	}
}

func TestCrossPlatformCoverageContextGuidanceFailureDetailsPreserveNativeData(t *testing.T) {
	native := map[string]any{"items": []any{map[string]any{"failures": []any{map[string]any{"hint": "native", "reasonCode": "UNKNOWN", "errorCode": "DOCUMENT_PARSE_FAILED"}, map[string]any{"reasonCode": "UNKNOWN", "errorCode": "DOCUMENT_PARSE_FAILED"}, "malformed"}}}, "sources": []any{}, "bodyMd": "do not inspect"}
	got := contextLearningFailureHints(native)
	rows := got["items"].([]any)[0].(map[string]any)["failures"].([]any)
	if rows[0].(map[string]any)["hint"] != "native" || !strings.Contains(rows[1].(map[string]any)["hint"].(string), "解析") || rows[2] != "malformed" || got["bodyMd"] != native["bodyMd"] {
		t.Fatalf("native failure data changed: %v", got)
	}
	if _, exists := native["items"].([]any)[0].(map[string]any)["failures"].([]any)[1].(map[string]any)["hint"]; exists {
		t.Fatal("mutated input DTO")
	}
}

func TestCrossPlatformCoverageContextGuidanceUnknownFailedProgressPreservesUncertainty(t *testing.T) {
	native := map[string]any{"status": "FAILED", "buildProgress": "malformed", "stages": []any{map[string]any{"status": "pending"}}}
	got := contextLearningFailureHints(native)
	if !strings.Contains(got["hint"].(string), "尚未完整确认") || got["buildProgress"] != "malformed" || got["stages"].([]any)[0].(map[string]any)["hint"] != nil {
		t.Fatalf("unknown cause was invented or healthy stage classified as failed: %v", got)
	}
	if _, exists := native["hint"]; exists {
		t.Fatal("modified native DTO")
	}
}
