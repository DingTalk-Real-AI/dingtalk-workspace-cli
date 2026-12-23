// Copyright 2026 Alibaba Group
// SPDX-License-Identifier: Apache-2.0

package output

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"

	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/itchyny/gojq"
	"github.com/spf13/cobra"
)

func TestCrossPlatformCoverageJQMissingTopLevelKey(t *testing.T) {
	payload := map[string]any{
		"ok":     true,
		"data":   map[string]any{"items": []any{}, "count": 0},
		"result": map[string]any{"hasMore": false},
	}
	for _, tc := range []struct {
		query string
		key   string
	}{
		{query: ".messages", key: "messages"},
		{query: ".messages | length", key: "messages"},
		{query: "[ (.messages) ]", key: "messages"},
		{query: `."missing-key"`, key: "missing-key"},
		{query: `.["messages"]`, key: "messages"},
		{query: `{ok, listed: .messages}`, key: "messages"},
		{query: `{messages}`, key: "messages"},
		{query: `{"messages"}`, key: "messages"},
		{query: `select(.messages != null)`, key: "messages"},
		{query: `first(.messages)`, key: "messages"},
		{query: `first(.messages, .ok)`, key: "messages"},
		{query: `last(.ok, .messages)`, key: "messages"},
		{query: `any(.messages[]?; .read)`, key: "messages"},
		{query: `.ok, .messages`, key: "messages"},
		{query: ".data.items"},
		{query: ".data | .messages"},
		{query: ".messages // []"},
		{query: "[.messages // []]"},
		{query: "{}"},
		{query: "[]"},
		{query: "."},
		{query: ".[]"},
		{query: ".[0]"},
		{query: ".[1:2]"},
		{query: ".error"},
		{query: "map(.messages)"},
		{query: "all(.messages)"},
		{query: "select(.ok)"},
	} {
		t.Run(tc.query, func(t *testing.T) {
			query, err := gojq.Parse(tc.query)
			if err != nil {
				t.Fatal(err)
			}
			got := jqMissHint(query, payload)
			if tc.key == "" {
				if got != "" {
					t.Fatalf("unexpected warning: %s", got)
				}
				return
			}
			for _, want := range []string{"." + tc.key, "[data, ok, result]", ".data keys: [count, items]", ".result keys: [hasMore]"} {
				if !strings.Contains(got, want) {
					t.Fatalf("warning = %q, missing %q", got, want)
				}
			}
		})
	}
	query, err := gojq.Parse(".messages")
	if err != nil {
		t.Fatal(err)
	}
	for _, payload := range []any{[]any{}, map[string]any{}, map[string]any{"messages": nil}} {
		if hint := jqMissHint(query, payload); hint != "" {
			t.Fatalf("unexpected warning for %#v: %s", payload, hint)
		}
	}
}

func TestCrossPlatformCoverageJQStoredResultKeepsOutputContract(t *testing.T) {
	for _, tc := range []struct {
		name     string
		expr     string
		quiet    bool
		exitCode int
		warning  bool
	}{
		{name: "syntax error", expr: ".[", exitCode: apperrors.ExitCodeValidation},
		{name: "evaluation error", expr: ".data.items | .name", exitCode: apperrors.ExitCodeValidation},
		{name: "missing iterator", expr: ".messages[]", exitCode: apperrors.ExitCodeValidation, warning: true},
		{name: "quiet missing iterator", expr: ".messages[]", exitCode: apperrors.ExitCodeValidation, quiet: true},
		{name: "miss", expr: ".messages", warning: true},
		{name: "quiet miss", expr: ".messages", quiet: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cmd := &cobra.Command{Use: "list"}
			ctx, store := WithResultStore(context.Background())
			cmd.SetContext(ctx)
			cmd.PersistentFlags().String("jq", "", "")
			cmd.Flags().Bool("quiet", tc.quiet, "")
			if err := cmd.PersistentFlags().Set("jq", tc.expr); err != nil {
				t.Fatal(err)
			}
			SetCommandRollout(cmd, RolloutUnifiedActive)
			var stdout, stderr bytes.Buffer
			cmd.SetOut(&stdout)
			cmd.SetErr(&stderr)
			if err := StoreResult(ctx, Success(map[string]any{"items": []any{}})); err != nil {
				t.Fatal(err)
			}
			code, emitted, err := EmitStoredResult(cmd)
			if err != nil || !emitted || code != tc.exitCode {
				t.Fatalf("emission = %d, %t, %v", code, emitted, err)
			}
			if tc.exitCode != 0 {
				var env Envelope
				if err := json.Unmarshal(stdout.Bytes(), &env); err != nil || env.Outcome != OutcomeFailure ||
					env.Error == nil || env.Error.Type != "validation" || env.Error.Subtype != "invalid_output_filter" ||
					env.Error.ExitCode != tc.exitCode {
					t.Fatalf("invalid jq did not emit one validation result: %v, %s", err, &stdout)
				}
			} else if stdout.String() != "null\n" {
				t.Fatalf("missing key changed stdout: %q", &stdout)
			}
			if tc.warning {
				if got := stderr.String(); !strings.Contains(got, ".messages") || !strings.Contains(got, ".data keys: [items]") {
					t.Fatalf("missing jq diagnostic: %q", got)
				}
			} else if stderr.Len() != 0 {
				t.Fatalf("unexpected stderr: %q", &stderr)
			}
			if code, attempted, emitted, _ := StoredEmissionState(store); code != tc.exitCode || !attempted || !emitted {
				t.Fatalf("stored result = %d, %t, %t", code, attempted, emitted)
			}
		})
	}
}

func TestCrossPlatformCoverageJQPartialFailureKeepsOutputContract(t *testing.T) {
	const expr = ".messages"
	data, err := NewPartialData(2, []any{map[string]any{"id": "sent"}}, []PartialFailedEntry{{
		ID:    "failed",
		Error: &ErrorInfo{Type: "api", Message: "fixture failed"},
	}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	result := Partial(data)
	env := result.envelope()
	for _, mode := range []struct {
		name  string
		quiet bool
	}{
		{name: "ordinary"},
		{name: "quiet", quiet: true},
	} {
		for _, route := range []string{"EmitStoredResult", "WriteEnvelope", "Emitter.Emit"} {
			t.Run(route+"/"+mode.name, func(t *testing.T) {
				var stdout, stderr bytes.Buffer
				cmd := &cobra.Command{Use: "list"}
				cmd.SetOut(&stdout)
				cmd.SetErr(&stderr)
				cmd.PersistentFlags().String("jq", "", "")
				cmd.Flags().Bool("quiet", mode.quiet, "")
				if err := cmd.PersistentFlags().Set("jq", expr); err != nil {
					t.Fatal(err)
				}
				// The writer APIs leave envelope exit-code handling to the caller.
				code := ExitCodeForEnvelope(env)
				var err error
				switch route {
				case "EmitStoredResult":
					ctx, _ := WithResultStore(context.Background())
					cmd.SetContext(ctx)
					SetCommandRollout(cmd, RolloutUnifiedActive)
					if err := StoreResult(ctx, result); err != nil {
						t.Fatal(err)
					}
					var emitted bool
					code, emitted, err = EmitStoredResult(cmd)
					if !emitted {
						t.Fatal("stored partial result was not emitted")
					}
				case "WriteEnvelope":
					err = WriteEnvelope(cmd, env, FormatJSON)
				case "Emitter.Emit":
					emitter := NewEmitter(&stdout, jqDiagnosticWriter(cmd, &stderr, expr), FormatJSON, "", expr)
					err = emitter.Emit(env)
				}
				if err != nil || code != 7 || stdout.String() != "null\n" || stderr.Len() != 0 {
					t.Fatalf("partial jq: stdout %q, stderr %q, exit %d, error %v", stdout.String(), stderr.String(), code, err)
				}
			})
		}
	}
}

func TestCrossPlatformCoverageJQShortCircuitsWithoutMissingKeyWarning(t *testing.T) {
	payload := map[string]any{"ok": true, "items": []any{}}
	for _, tc := range []struct {
		expr     string
		stdout   string
		exitCode int
	}{
		{expr: "limit(0; .messages)"},
		{expr: "limit(-1; .messages)", exitCode: apperrors.ExitCodeValidation},
		{expr: "limit(1; .ok, .messages)", stdout: "true\n"},
		{expr: "first(.ok, .messages)", stdout: "true\n"},
		{expr: "first((.ok, .messages))", stdout: "true\n"},
		{expr: "nth(0; .ok, .messages)", stdout: "true\n"},
		{expr: "nth(-1; .messages)", exitCode: apperrors.ExitCodeValidation},
		{expr: "isempty(.ok, .messages)", stdout: "false\n"},
		{expr: "any(.ok, .messages; .)", stdout: "true\n"},
		{expr: "all(.ok, .messages; . == false)", stdout: "false\n"},
		{expr: "path(.messages)", stdout: "[\n  \"messages\"\n]\n"},
	} {
		t.Run(tc.expr, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			err := applyJQ(&stdout, &stderr, payload, tc.expr)
			code := 0
			if err != nil {
				code = apperrors.ExitCode(err)
			}
			if code != tc.exitCode || stdout.String() != tc.stdout || stderr.Len() != 0 {
				t.Fatalf("jq: stdout %q, stderr %q, exit %d, error %v; want stdout %q, empty stderr and exit %d",
					stdout.String(), stderr.String(), code, err, tc.stdout, tc.exitCode)
			}
		})
	}
}

func TestCrossPlatformCoverageJQCommandPayloadWithBrokenDiagnosticWriter(t *testing.T) {
	cmd := &cobra.Command{Use: "schema"}
	cmd.PersistentFlags().String("jq", "", "")
	if err := cmd.PersistentFlags().Set("jq", ".messages"); err != nil {
		t.Fatal(err)
	}
	var stdout bytes.Buffer
	cmd.SetOut(&stdout)
	cmd.SetErr(errorWriter{})
	err := WriteCommandPayload(cmd, map[string]any{"products": []any{}}, FormatJSON)
	if err != nil || stdout.String() != "null\n" {
		t.Fatalf("diagnostic write failure changed command output: err %v, stdout %q", err, &stdout)
	}
}

func TestCrossPlatformCoverageJQDiagnosticOnLegacyEnvelope(t *testing.T) {
	cmd := &cobra.Command{Use: "list"}
	cmd.PersistentFlags().String("jq", "", "")
	cmd.Flags().Bool("quiet", true, "")
	var stdout, stderr bytes.Buffer
	cmd.SetOut(&stdout)
	cmd.SetErr(&stderr)
	env := NewSuccessEnvelope(map[string]any{"files": []any{}})
	if err := cmd.PersistentFlags().Set("jq", ".messages"); err != nil {
		t.Fatal(err)
	}
	if err := WriteEnvelope(cmd, env, FormatJSON); err != nil || stdout.String() != "null\n" || stderr.Len() != 0 {
		t.Fatalf("quiet envelope: stdout %q, stderr %q, error %v", &stdout, &stderr, err)
	}

	stdout.Reset()
	if err := cmd.PersistentFlags().Set("jq", ".["); err != nil {
		t.Fatal(err)
	}
	if err := WriteEnvelope(cmd, env, FormatJSON); apperrors.ExitCode(err) != apperrors.ExitCodeValidation || stdout.Len() != 0 {
		t.Fatalf("invalid jq: stdout %q, error %v", &stdout, err)
	}
}
