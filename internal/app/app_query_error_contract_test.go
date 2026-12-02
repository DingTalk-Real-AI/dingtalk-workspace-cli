// Copyright 2026 Alibaba Group
// SPDX-License-Identifier: Apache-2.0

package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	authpkg "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/auth"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/executor"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/helpers"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/testseam"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/transport"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/pkg/edition"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type appReadonlyProfileRunner struct{ calls []executor.Invocation }

func (r *appReadonlyProfileRunner) Run(_ context.Context, inv executor.Invocation) (executor.Result, error) {
	r.calls = append(r.calls, inv)
	data := map[string]any{"created": false, "app": map[string]any{"appId": "APP", "pages": []any{}}}
	if inv.Tool == "list_app_pages" {
		data = map[string]any{"pages": []any{}, "total": 0}
	}
	return executor.Result{Invocation: inv, Response: map[string]any{"content": map[string]any{"status": "success", "data": data}}}, nil
}

func TestCrossPlatformCoverageAppReadonlyProfileUsesRunnerConfigDir(t *testing.T) {
	for _, mode := range []string{"edition-single", "edition-single-home-multi", "edition-multi-home-single", "env-single-edition-multi", "env-multi-edition-single", "default-single"} {
		for _, path := range [][]string{{"aitable", "app", "inspect"}, {"aitable", "app", "page", "list-readonly"}} {
			for _, dry := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s/%s/dry=%t", mode, strings.Join(path, "-"), dry), func(t *testing.T) {
					home, custom, envDir := t.TempDir(), t.TempDir(), t.TempDir()
					// ExecuteC bypasses CLI teardown. Close the log before removing the config directories.
					t.Cleanup(CloseFileLogger)
					t.Setenv("HOME", home)
					t.Setenv("USERPROFILE", home)
					t.Setenv("DWS_CONFIG_DIR", "")
					t.Setenv("DWS_DISABLE_KEYCHAIN", "1")
					t.Setenv("DO_NOT_TRACK", "1")
					old := edition.Get()
					hooks := &edition.Hooks{ConfigDir: func() string { return custom }}
					if mode == "default-single" {
						hooks.ConfigDir = nil
					}
					edition.Override(hooks)
					t.Cleanup(func() { edition.Override(old) })
					previous := authpkg.RuntimeProfile()
					authpkg.SetRuntimeProfile("")
					t.Cleanup(func() { authpkg.SetRuntimeProfile(previous) })
					selector := "first,second"
					single := []authpkg.Profile{{Name: selector, CorpID: "a", UserID: "u", Status: "active"}}
					multi := []authpkg.Profile{{Name: "first", CorpID: "a", UserID: "u", Status: "active"}, {Name: "second", CorpID: "b", UserID: "v", Status: "active"}}
					write := func(dir string, profiles []authpkg.Profile) {
						t.Helper()
						if err := os.MkdirAll(dir, 0700); err != nil {
							t.Fatal(err)
						}
						raw, err := json.Marshal(map[string]any{"version": 3, "profiles": profiles})
						if err != nil {
							t.Fatal(err)
						}
						if err := os.WriteFile(filepath.Join(dir, "profiles.json"), raw, 0600); err != nil {
							t.Fatal(err)
						}
					}
					wantMulti := strings.HasPrefix(mode, "edition-multi") || strings.HasPrefix(mode, "env-multi")
					switch mode {
					case "edition-single":
						write(custom, single)
					case "edition-single-home-multi":
						write(custom, single)
						write(filepath.Join(home, ".dws"), multi)
					case "edition-multi-home-single":
						write(custom, multi)
						write(filepath.Join(home, ".dws"), single)
					case "env-single-edition-multi":
						write(custom, multi)
						write(envDir, single)
						t.Setenv("DWS_CONFIG_DIR", envDir)
					case "env-multi-edition-single":
						write(custom, single)
						write(envDir, multi)
						t.Setenv("DWS_CONFIG_DIR", envDir)
					case "default-single":
						write(filepath.Join(home, ".dws"), single)
					}
					_, runnerMulti, err := resolveMultiProfileSelections(defaultConfigDir(), selector)
					if err != nil || runnerMulti != wantMulti {
						t.Fatalf("runner multi=%t err=%v", runnerMulti, err)
					}
					checks := 0
					testseam.Swap(t, &runnerListProductTools, func(_ *runtimeRunner, _ context.Context, _, tool, _ string) ([]transport.ToolDescriptor, error) {
						checks++
						return []transport.ToolDescriptor{{Name: tool, InputSchema: map[string]any{"properties": map[string]any{"autoCreate": map[string]any{"type": "boolean"}}}}}, nil
					})
					args := append([]string{"--profile", selector}, path...)
					args = append(args, "--base-id", "B", "--format", "json")
					if dry {
						args = append(args, "--dry-run")
					}
					testseam.Swap(t, &os.Args, append([]string{"dws"}, args...))
					root := NewRootCommand()
					fallback := &appReadonlyProfileRunner{}
					helpers.InitDepsForTest(t, recordingToolCaller{inner: newToolCallerAdapter(&runtimeRunner{fallback: fallback}, &GlobalFlags{})})
					var out bytes.Buffer
					root.SetOut(&out)
					root.SetErr(&out)
					root.SetArgs(args)
					_, err = root.ExecuteC()
					if wantMulti {
						if apperrors.ExitCode(err) != 3 || checks != 0 || len(fallback.calls) != 0 {
							t.Fatalf("multi dispatched: err=%v discovery=%d calls=%d", err, checks, len(fallback.calls))
						}
					} else {
						wantCalls := 1
						if dry {
							wantCalls = 0
						}
						if err != nil || checks != wantCalls || len(fallback.calls) != wantCalls {
							t.Fatalf("single rejected: err=%v discovery=%d calls=%d", err, checks, len(fallback.calls))
						}
						if !dry && fallback.calls[0].Params["autoCreate"] != false {
							t.Fatal("readonly false lost")
						}
					}
				})
			}
		}
	}
}

func TestCrossPlatformCoverageAppReadonlyProfileValidationUnavailableAndInvalidMetadata(t *testing.T) {
	for _, validator := range []aitableAppReadonlyProfileValidator{
		&toolCallerAdapter{runner: runtimeProfileCaptureRunner{}},
		recordingToolCaller{inner: nonReadToolCaller{}},
	} {
		if err := validator.ValidateAitableAppReadonlyProfile("first,second"); apperrors.ExitCode(err) != 6 {
			t.Fatalf("unknown profile resolver accepted: %v", err)
		}
	}
	t.Setenv("DWS_CONFIG_DIR", t.TempDir())
	runner := &runtimeRunner{}
	if err := runner.ValidateAitableAppReadonlyProfile("single"); err != nil {
		t.Fatal(err)
	}
	if err := runner.ValidateAitableAppReadonlyProfile("first,second"); apperrors.ExitCode(err) != 3 {
		t.Fatalf("missing profile metadata accepted: %v", err)
	}
	if err := os.WriteFile(filepath.Join(defaultConfigDir(), "profiles.json"), []byte(`{"broken"`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := runner.ValidateAitableAppReadonlyProfile("first,second"); apperrors.ExitCode(err) != 3 {
		t.Fatalf("invalid profile metadata accepted: %v", err)
	}
}

type appQueryContractCaller struct {
	text  string
	calls int
	args  map[string]any
}

func (c *appQueryContractCaller) CallTool(_ context.Context, _, _ string, args map[string]any) (*edition.ToolResult, error) {
	c.calls++
	c.args = args
	return &edition.ToolResult{Content: []edition.ContentBlock{{Type: "text", Text: c.text}}}, nil
}
func (*appQueryContractCaller) Format() string { return "json" }
func (*appQueryContractCaller) DryRun() bool   { return false }
func (*appQueryContractCaller) Fields() string { return "" }
func (*appQueryContractCaller) JQ() string     { return "" }
func (*appQueryContractCaller) SupportsMCPBooleanParameter(context.Context, string, string, string) (bool, error) {
	return true, nil
}

// App queries reuse the existing main error contract without changing MCP projection.
func TestCrossPlatformCoverageAppReadonlyMissingAppKeepsExistingErrorContract(t *testing.T) {
	for _, path := range [][]string{{"aitable", "app", "inspect"}, {"aitable", "app", "page", "list-readonly"}} {
		t.Run(strings.Join(path, "-"), func(t *testing.T) {
			args := append(append([]string{}, path...), "--base-id", "B", "--format", "json")
			testseam.Swap(t, &os.Args, append([]string{"dws"}, args...))
			root := NewRootCommand()
			caller := &appQueryContractCaller{text: `{"status":"error","error":{"code":"APP_NOT_FOUND","message":"App is not initialized","retryable":false}}`}
			helpers.InitDepsForTest(t, caller)
			var out, diagnostics bytes.Buffer
			root.SetOut(&out)
			root.SetErr(&diagnostics)
			root.SetArgs(args)
			executed, err := root.ExecuteC()
			if err == nil || apperrors.ExitCode(err) != 1 || caller.calls != 1 || caller.args["autoCreate"] != false {
				t.Fatalf("err=%v calls=%d args=%v", err, caller.calls, caller.args)
			}
			if _, emitErr := output.EmitResult(executed, output.FailureWithExitCode(errorInfoFromExecutionError(err), apperrors.ExitCode(err))); emitErr != nil {
				t.Fatal(emitErr)
			}
			var wire map[string]any
			if err := json.Unmarshal(out.Bytes(), &wire); err != nil {
				t.Fatal(err)
			}
			e := wire["error"].(map[string]any)
			if wire["ok"] != false || wire["outcome"] != "failure" || e["type"] != "api" || e["upstream_code"] != "APP_NOT_FOUND" || e["exit_code"] != float64(1) || diagnostics.Len() != 0 {
				t.Fatalf("stdout=%s stderr=%s", out.String(), diagnostics.String())
			}
		})
	}
}

func TestCrossPlatformCoverageAppQuerySchemaAndSelection(t *testing.T) {
	for _, path := range []string{"aitable app inspect", "aitable app page list-readonly"} {
		for _, compact := range []bool{false, true} {
			args := []string{"--cli-path", path}
			if compact {
				args = append(args, "--compact")
			}
			tool := executeShortcutSchemaQuery(t, args...)
			if tool["effect"] != "read" || tool["risk"] != "low" || tool["confirmation"] != "not_required" || tool["idempotency"] != "idempotent" || tool["result"] == nil {
				t.Fatalf("readonly contract %s: %+v", path, tool)
			}
			params := tool["parameters"].(map[string]any)
			if params["auto-create"] != nil || params["autoCreate"] != nil {
				t.Fatal("constant became override flag")
			}
			description, _ := tool["description"].(string)
			for _, fact := range []string{"MCP tools/list inputSchema.autoCreate", "不是 CLI 参数", "工具上线须等待 MCP 项目发布", "不能单独证明全部 Provider 已就绪"} {
				if !strings.Contains(description, fact) {
					t.Fatalf("readonly capability boundary missing from delivered description %s (compact=%v): %q", path, compact, fact)
				}
			}
			summary, _ := tool["agent_summary"].(string)
			if path == "aitable app page list-readonly" {
				result := tool["result"].(map[string]any)
				properties := result["data_schema"].(map[string]any)["properties"].(map[string]any)
				page := properties["pages"].(map[string]any)["items"].(map[string]any)
				fields := page["properties"].(map[string]any)
				name := fields["pageName"].(map[string]any)
				if fields["type"].(map[string]any)["const"] != "page" || name["minLength"] != float64(1) || name["pattern"] != `\S` {
					t.Fatalf("readonly page item constraints missing (compact=%v): %+v", compact, fields)
				}
				for _, fact := range []string{"type=page", "导航顺序", "最多 100 页", "成功返回 pages=[]/total=0", "失败返回 APP_NOT_FOUND"} {
					if !strings.Contains(summary, fact) || !strings.Contains(description, fact) {
						t.Fatalf("page result boundary missing from delivered Schema (compact=%v): %q", compact, fact)
					}
				}
			}
			for _, field := range []string{"effect", "risk", "confirmation", "idempotency"} {
				if !strings.Contains(summary, field+"="+tool[field].(string)) {
					t.Fatalf("readonly Agent summary omits delivered %s for %s (compact=%v): %q", field, path, compact, summary)
				}
			}
			if !strings.Contains(summary, "inputSchema.autoCreate 不是 CLI 参数") || !strings.Contains(summary, "工具上线须等待 MCP 项目发布") {
				t.Fatalf("readonly capability boundary missing from delivered Agent summary %s (compact=%v): %q", path, compact, summary)
			}
		}
	}
	for _, path := range []string{"aitable app get", "aitable app page list", "aitable +app-get", "aitable +app-page-list"} {
		tool := executeShortcutSchemaQuery(t, "--cli-path", path, "--compact")
		risk, confirmation := "low", "not_required"
		if strings.HasPrefix(path, "aitable +") {
			risk, confirmation = "medium", "user_required"
		}
		if tool["effect"] != "write" || tool["risk"] != risk || tool["confirmation"] != confirmation || tool["idempotency"] != "idempotent" {
			t.Fatalf("legacy conditional write: %s %+v", path, tool)
		}
		if path == "aitable app page list" {
			result := tool["result"].(map[string]any)
			properties := result["data_schema"].(map[string]any)["properties"].(map[string]any)
			fields := properties["pages"].(map[string]any)["items"].(map[string]any)["properties"].(map[string]any)
			if fields["type"].(map[string]any)["const"] != nil || fields["pageName"].(map[string]any)["minLength"] != nil {
				t.Fatal("readonly constraints leaked into initializing list")
			}
		}
		summary, _ := tool["agent_summary"].(string)
		for _, field := range []string{"effect", "risk", "confirmation", "idempotency"} {
			if !strings.Contains(summary, field+"="+tool[field].(string)) {
				t.Fatalf("initializing Agent summary omits delivered %s for %s: %q", field, path, summary)
			}
		}
	}
}

func TestCrossPlatformCoverageAppBooleanCapabilityFreshAndExact(t *testing.T) {
	for _, kind := range []string{"boolean", "string", "missing", "duplicate", "failure"} {
		t.Run(kind, func(t *testing.T) {
			checks := 0
			testseam.Swap(t, &runnerListProductTools, func(_ *runtimeRunner, _ context.Context, product, tool, _ string) ([]transport.ToolDescriptor, error) {
				checks++
				if product != "aitable" || tool != "get_app" {
					t.Fatal("wrong target")
				}
				if kind == "failure" {
					return nil, errors.New("tools/list unavailable")
				}
				if kind == "missing" {
					return nil, nil
				}
				typeName := kind
				if kind == "duplicate" {
					typeName = "boolean"
				}
				tools := []transport.ToolDescriptor{{Name: "get_app", InputSchema: map[string]any{"properties": map[string]any{"autoCreate": map[string]any{"type": typeName}}}}}
				if kind == "duplicate" {
					tools = append(tools, tools[0])
				}
				return tools, nil
			})
			caller := recordingToolCaller{inner: &toolCallerAdapter{runner: &runtimeRunner{}}}
			for i := 0; i < 2; i++ {
				supported, err := caller.SupportsMCPBooleanParameter(nil, "aitable", "get_app", "autoCreate")
				if supported != (kind == "boolean") || (err != nil) != (kind == "failure") {
					t.Fatalf("%v %v", supported, err)
				}
			}
			if checks != 2 {
				t.Fatal("capability cached across calls")
			}
		})
	}
	adapter := &toolCallerAdapter{runner: runtimeProfileCaptureRunner{}}
	if ok, err := adapter.SupportsMCPBooleanParameter(context.Background(), "aitable", "get_app", "autoCreate"); ok || err != nil {
		t.Fatal("inferred capability")
	}
	if ok, err := (recordingToolCaller{inner: nonReadToolCaller{}}).SupportsMCPBooleanParameter(context.Background(), "aitable", "get_app", "autoCreate"); ok || err != nil {
		t.Fatal("inferred capability")
	}
}

func TestCrossPlatformCoverageAppBooleanCapabilityChecksAllProfiles(t *testing.T) {
	testseam.Swap(t, &runnerResolveMultiProfileSelections, func(string, string) ([]multiProfileSelection, bool, error) {
		return []multiProfileSelection{{Profile: authpkg.Profile{CorpID: "c", UserID: "a"}}, {Profile: authpkg.Profile{CorpID: "c", UserID: "b"}}}, true, nil
	})
	profiles := []string{}
	testseam.Swap(t, &runnerListProductTools, func(_ *runtimeRunner, _ context.Context, _, _, profile string) ([]transport.ToolDescriptor, error) {
		profiles = append(profiles, profile)
		if profile == "c:b" {
			return nil, nil
		}
		return []transport.ToolDescriptor{{Name: "get_app", InputSchema: map[string]any{"properties": map[string]any{"autoCreate": map[string]any{"type": "boolean"}}}}}, nil
	})
	if ok, err := (&runtimeRunner{}).SupportsMCPBooleanParameter(context.Background(), "aitable", "get_app", "autoCreate"); ok || err != nil || strings.Join(profiles, ",") != "c:a,c:b" {
		t.Fatalf("profiles=%v supported=%v err=%v", profiles, ok, err)
	}
	testseam.Swap(t, &runnerResolveMultiProfileSelections, func(string, string) ([]multiProfileSelection, bool, error) { return nil, true, nil })
	if ok, _ := (&runtimeRunner{}).SupportsMCPBooleanParameter(context.Background(), "aitable", "get_app", "autoCreate"); ok {
		t.Fatal("empty profiles supported")
	}
	testseam.Swap(t, &runnerResolveMultiProfileSelections, func(string, string) ([]multiProfileSelection, bool, error) {
		return nil, false, fmt.Errorf("bad profiles")
	})
	if _, err := (&runtimeRunner{}).SupportsMCPBooleanParameter(context.Background(), "aitable", "get_app", "autoCreate"); apperrors.ExitCode(err) != 3 {
		t.Fatalf("profile classification: %v", err)
	}
}

func TestCrossPlatformCoverageAppBooleanCapabilityMustAllowFalse(t *testing.T) {
	for _, tc := range []struct {
		schema map[string]any
		want   bool
	}{
		{map[string]any{"type": "boolean", "const": true}, false},
		{map[string]any{"type": "boolean", "const": false}, true},
		{map[string]any{"type": "boolean", "enum": []any{true}}, false},
		{map[string]any{"type": "boolean", "enum": []any{true, false}}, true},
		{map[string]any{"type": "boolean", "enum": "false"}, false},
		{map[string]any{"type": "boolean", "not": map[string]any{"const": false}}, false},
		{map[string]any{"type": "boolean", "if": map[string]any{"const": false}, "then": map[string]any{"const": true}}, false},
		{map[string]any{"type": "boolean", "then": map[string]any{"const": true}}, false},
		{map[string]any{"type": "boolean", "else": map[string]any{"const": true}}, false},
	} {
		if got := booleanParameterAllowsFalse(tc.schema); got != tc.want {
			t.Fatalf("%+v supported=%t", tc.schema, got)
		}
	}
	if toolHasBooleanParameter([]transport.ToolDescriptor{{Name: "another"}}, "get_app", "autoCreate") {
		t.Fatal("wrong tool proved support")
	}
}
