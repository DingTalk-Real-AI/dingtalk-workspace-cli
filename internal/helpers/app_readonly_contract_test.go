// Copyright 2026 Alibaba Group
// SPDX-License-Identifier: Apache-2.0

package helpers

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/profilectx"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/testseam"
	"github.com/spf13/cobra"
	"io"
	"strings"
	"testing"
)

type appReadonlyCaller struct {
	aitableAppCaller
	supported       bool
	discoveryErr    error
	checks          int
	dryRun          bool
	profileErr      error
	profileChecks   int
	profileSelector string
}

func (c *appReadonlyCaller) ValidateAitableAppReadonlyProfile(selector string) error {
	c.profileChecks++
	c.profileSelector = selector
	return c.profileErr
}

func (c *appReadonlyCaller) DryRun() bool { return c.dryRun }

func (c *appReadonlyCaller) SupportsMCPBooleanParameter(_ context.Context, product, tool, parameter string) (bool, error) {
	c.checks++
	if product != "aitable" || (tool != "get_app" && tool != "list_app_pages") || parameter != "autoCreate" {
		return false, fmt.Errorf("wrong capability target")
	}
	return c.supported, c.discoveryErr
}
func runAppReadonly(t *testing.T, c *appReadonlyCaller, args ...string) (string, error) {
	t.Helper()
	InitDepsForTest(t, c)
	deps.Out.w = io.Discard
	cmd := newAitableCommand()
	cmd.PersistentFlags().String("format", "json", "")
	cmd.PersistentFlags().Bool("dry-run", false, "preview")
	cmd.PersistentFlags().String("profile", "", "identity")
	cmd.SetArgs(args)
	cmd.SetIn(strings.NewReader(""))
	cmd.SilenceErrors, cmd.SilenceUsage = true, true
	var stdout bytes.Buffer
	cmd.SetOut(&stdout)
	cmd.SetErr(io.Discard)
	executed, err := corecmd.ExecuteCForTest(cmd)
	if err == nil {
		_, _, err = output.EmitStoredResult(executed)
	}
	return stdout.String(), err
}

func TestCrossPlatformCoverageAppReadonlyCommandsKeepBooleanFalseAndUnifiedOutcomes(t *testing.T) {
	for _, tc := range []struct {
		args           []string
		tool, response string
	}{
		{[]string{"app", "inspect", "--base-id", "B"}, "get_app", `{"status":"success","data":{"created":false,"app":{"appId":"A","pages":[{"pageId":"p2"},{"pageId":"p1"}]}}}`},
		{[]string{"app", "page", "list-readonly", "--base-id", "B"}, "list_app_pages", `{"status":"success","data":{"pages":[],"total":0}}`},
	} {
		caller := &appReadonlyCaller{supported: true, aitableAppCaller: aitableAppCaller{response: tc.response}}
		out, err := runAppReadonly(t, caller, tc.args...)
		if err != nil || !strings.Contains(out, `"outcome": "success"`) || caller.checks != 1 || len(caller.calls) != 1 {
			t.Fatalf("out=%s err=%v caller=%+v", out, err, caller)
		}
		if caller.calls[0].toolName != tc.tool || caller.calls[0].args["autoCreate"] != false {
			t.Fatalf("false lost: %+v", caller.calls)
		}
		caller.response = `{"status":"error","error":{"code":"APP_NOT_FOUND","message":"App not initialized","retryable":false}}`
		out, err = runAppReadonly(t, caller, tc.args...)
		var classified *CLIError
		if out != "" || apperrors.ExitCode(err) != 1 || !errors.As(err, &classified) || classified.ServerCode != "APP_NOT_FOUND" {
			t.Fatalf("missing App: %s %v %+v", out, err, classified)
		}
	}
}

func TestCrossPlatformCoverageAppReadonlyUnknownCapabilitiesMakeZeroBusinessCalls(t *testing.T) {
	for _, discoveryErr := range []error{nil, errors.New("discovery failed")} {
		caller := &appReadonlyCaller{discoveryErr: discoveryErr}
		_, err := runAppReadonly(t, caller, "app", "inspect", "--base-id", "B")
		if err == nil || len(caller.calls) != 0 {
			t.Fatalf("unknown capability called business: %+v %v", caller, err)
		}
	}
	caller := &appReadonlyCaller{supported: true}
	for _, extra := range []string{"--auto-create=true", "--auto-create=false", "--autoCreate=true"} {
		_, err := runAppReadonly(t, caller, "app", "inspect", "--base-id", "B", extra)
		if apperrors.ExitCode(err) != 3 || caller.checks != 0 || len(caller.calls) != 0 {
			t.Fatalf("override accepted: %v %+v", err, caller)
		}
	}
	InitDepsForTest(t, &aitableAppCaller{})
	if err := requireAitableReadonlyCapability(context.Background(), "get_app"); apperrors.ExitCode(err) != 6 {
		t.Fatalf("missing reader: %v", err)
	}
}

func TestCrossPlatformCoverageAppReadonlyRejectsMalformedAndObservedInitialization(t *testing.T) {
	for _, response := range []string{
		`{}`, `{"data":null}`, `{"data":{"created":"false","app":{"appId":"A","pages":[]}}}`,
		`{"data":{"created":false,"app":{"appId":" ","pages":[]}}}`,
		`{"data":{"created":false,"app":{"appId":"A","pages":[{"pageId":"p"},{"pageId":"p"}]}}}`,
		`{"data":{"created":false,"app":{"appId":"A","pages":[null]}}}`,
		`{"data":{"created":false,"app":{"appId":"A"}}}`,
		`{"data":{"created":true,"app":{"appId":"A","pages":[]}}}`,
		`{"data":{"created":true,"app":{"appId":{"secret":"invalid-id-canary"},"pages":[]}}}`,
	} {
		caller := &appReadonlyCaller{supported: true, aitableAppCaller: aitableAppCaller{response: response}}
		out, err := runAppReadonly(t, caller, "app", "inspect", "--base-id", "B")
		if apperrors.ExitCode(err) != 1 || out != "" || len(caller.calls) != 1 {
			t.Fatalf("malformed accepted/retried: %s %v %+v", response, err, caller)
		}
		if strings.Contains(response, `"created":true`) {
			var typed *apperrors.Error
			if !errors.As(err, &typed) || typed.Details["observed_initialization"] != true || typed.ExecutionStarted == nil || !*typed.ExecutionStarted {
				t.Fatalf("observed write lost: %v", err)
			}
			if strings.Contains(fmt.Sprint(typed.Details), "invalid-id-canary") {
				t.Fatal("invalid identity payload entered public diagnostics")
			}
		}
	}
	for _, response := range []string{`{"data":{"pages":[],"total":"0"}}`, `{"data":{"pages":[],"total":1}}`, `{"data":{"pages":[{}],"total":1}}`} {
		caller := &appReadonlyCaller{supported: true, aitableAppCaller: aitableAppCaller{response: response}}
		if _, err := runAppReadonly(t, caller, "app", "page", "list-readonly", "--base-id", "B"); err == nil {
			t.Fatalf("malformed pages accepted: %s", response)
		}
	}
}

func TestCrossPlatformCoverageAppReadonlyInvariantAndBoundaryEdges(t *testing.T) {
	cmd := &cobra.Command{}
	cmd.SetContext(context.Background())
	if _, err := callAitableAppReadonlyResult(cmd, "get_app", map[string]any{"autoCreate": true}); err == nil {
		t.Fatal("constant invariant ignored")
	}
	testseam.Protect(t, &deps)
	deps = nil
	if err := requireAitableReadonlyCapability(context.Background(), "get_app"); err == nil {
		t.Fatal("nil caller inferred support")
	}
	if err := validateAitableAppReadonlyResult("unknown", nil); err == nil {
		t.Fatal("unknown result accepted")
	}
	pages := []any{}
	for i := 0; i < 101; i++ {
		pages = append(pages, map[string]any{"pageId": fmt.Sprint(i)})
	}
	if err := validateAitableAppReadonlyResult("list_app_pages", map[string]any{"pages": pages, "total": float64(101)}); err == nil {
		t.Fatal("page limit ignored")
	}
}

func TestCrossPlatformCoverageAppReadonlyPageListRequiresDeclaredPageFields(t *testing.T) {
	for _, tc := range []struct {
		name, field string
		value       any
		missing     bool
	}{
		{name: "non-page", field: "type", value: "folder"},
		{name: "missing-type", field: "type", missing: true},
		{name: "empty-type", field: "type", value: ""},
		{name: "wrong-type-case", field: "type", value: "Page"},
		{name: "padded-type", field: "type", value: " page "},
		{name: "null-type", field: "type"},
		{name: "boolean-type", field: "type", value: true},
		{name: "object-type", field: "type", value: map[string]any{}},
		{name: "missing-name", field: "pageName", missing: true},
		{name: "empty-name", field: "pageName", value: ""},
		{name: "blank-name", field: "pageName", value: " \t\n"},
		{name: "null-name", field: "pageName"},
		{name: "number-name", field: "pageName", value: 1},
		{name: "boolean-name", field: "pageName", value: false},
		{name: "array-name", field: "pageName", value: []any{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			page := map[string]any{"pageId": "P", "pageName": "Page", "type": "page"}
			if tc.missing {
				delete(page, tc.field)
			} else {
				page[tc.field] = tc.value
			}
			response, err := json.Marshal(map[string]any{"status": "success", "data": map[string]any{
				"pages": []any{page}, "total": 1,
			}})
			if err != nil {
				t.Fatal(err)
			}
			caller := &appReadonlyCaller{supported: true, aitableAppCaller: aitableAppCaller{response: string(response)}}
			out, err := runAppReadonly(t, caller, "app", "page", "list-readonly", "--base-id", "B")
			var typed *apperrors.Error
			if !errors.As(err, &typed) || typed.Reason != "app_readonly_contract_violation" ||
				apperrors.ExitCode(err) != 1 || !typed.RetryableSet || typed.Retryable || out != "" {
				t.Fatalf("malformed page accepted or wrong failure: out=%s err=%v", out, err)
			}
			if caller.checks != 1 || len(caller.calls) != 1 || caller.calls[0].args["autoCreate"] != false {
				t.Fatalf("unexpected discovery, replay or initialization: %+v", caller)
			}
		})
	}

	caller := &appReadonlyCaller{supported: true, aitableAppCaller: aitableAppCaller{response: `{"status":"success","data":{"pages":[{"pageId":"P2","pageName":" 第二页 ","type":"page"},{"pageId":"P1","pageName":"第一页","type":"page"}],"total":2}}`}}
	out, err := runAppReadonly(t, caller, "app", "page", "list-readonly", "--base-id", "B")
	var payload struct {
		Data struct {
			Pages []struct{ PageID, PageName, Type string }
			Total int
		}
	}
	if err != nil || json.Unmarshal([]byte(out), &payload) != nil || len(payload.Data.Pages) != 2 ||
		payload.Data.Pages[0].PageID != "P2" || payload.Data.Pages[0].PageName != " 第二页 " ||
		payload.Data.Pages[1].PageID != "P1" || payload.Data.Total != 2 || len(caller.calls) != 1 {
		t.Fatalf("valid pages lost identity, name or navigation order: out=%s err=%v", out, err)
	}
}

func TestCrossPlatformCoverageAppReadonlyDryRunSkipsDiscoveryAndBusiness(t *testing.T) {
	for _, path := range [][]string{{"app", "inspect"}, {"app", "page", "list-readonly"}} {
		for _, flag := range []bool{false, true} {
			caller := &appReadonlyCaller{dryRun: !flag}
			args := append(append([]string{}, path...), "--base-id", "B")
			if flag {
				args = append(args, "--dry-run")
			}
			out, err := runAppReadonly(t, caller, args...)
			if err != nil || caller.checks != 0 || len(caller.calls) != 0 || !strings.Contains(out, `"dry_run": true`) || !strings.Contains(out, `"autoCreate": false`) || !strings.Contains(out, `"executed": false`) {
				t.Fatalf("preview performed discovery/business: out=%s err=%v caller=%+v", out, err, caller)
			}
		}
	}
}

func TestCrossPlatformCoverageAppReadonlyRejectsMultiProfileBeforeRequests(t *testing.T) {
	t.Setenv("DWS_CONFIG_DIR", t.TempDir())
	previous := profilectx.Get()
	profilectx.Set("")
	t.Cleanup(func() { profilectx.Set(previous) })
	for _, runtimeProfile := range []bool{false, true} {
		for _, dry := range []bool{false, true} {
			for _, path := range [][]string{{"app", "inspect"}, {"app", "page", "list-readonly"}} {
				caller := &appReadonlyCaller{supported: true, dryRun: dry, profileErr: apperrors.NewValidation("multiple profiles", apperrors.WithReason("app_readonly_multi_profile_unsupported"))}
				args := append(append([]string{}, path...), "--base-id", "B")
				if runtimeProfile {
					profilectx.Set("corp:a,corp:b")
				} else {
					args = append(args, "--profile", "corp:a,corp:b")
				}
				_, err := runAppReadonly(t, caller, args...)
				var typed *apperrors.Error
				if !errors.As(err, &typed) || typed.Reason != "app_readonly_multi_profile_unsupported" || apperrors.ExitCode(err) != 3 {
					t.Fatalf("runtime=%t dry=%t err=%v", runtimeProfile, dry, err)
				}
				if caller.checks != 0 || len(caller.calls) != 0 || caller.profileChecks != 1 || caller.profileSelector != "corp:a,corp:b" {
					t.Fatalf("rejection sent discovery/business: %+v", caller)
				}
			}
		}
	}
}

func TestCrossPlatformCoverageAppReadonlyAcceptsCommaInSingleProfileName(t *testing.T) {
	caller := &appReadonlyCaller{supported: true, aitableAppCaller: aitableAppCaller{response: `{"status":"success","data":{"created":false,"app":{"appId":"APP","pages":[]}}}`}}
	out, err := runAppReadonly(t, caller, "app", "inspect", "--base-id", "B", "--profile", "account,one")
	if err != nil || !strings.Contains(out, `"outcome": "success"`) || caller.checks != 1 || len(caller.calls) != 1 || caller.profileChecks != 1 || caller.profileSelector != "account,one" {
		t.Fatalf("single identity rejected: out=%s err=%v caller=%+v", out, err, caller)
	}
}

func TestCrossPlatformCoverageAppReadonlyMissingProfileValidatorFailsClosed(t *testing.T) {
	caller := &aitableAppCaller{}
	InitDepsForTest(t, caller)
	cmd := &cobra.Command{}
	cmd.Flags().String("profile", "first,second", "")
	_, err := callAitableAppReadonlyResult(cmd, "get_app", map[string]any{"autoCreate": false})
	if apperrors.ExitCode(err) != 6 || len(caller.calls) != 0 {
		t.Fatalf("unconfirmed profile dispatched: err=%v calls=%v", err, caller.calls)
	}
	testseam.Swap(t, &deps, (*Deps)(nil))
	if _, err := callAitableAppReadonlyResult(cmd, "get_app", map[string]any{"autoCreate": false}); apperrors.ExitCode(err) != 6 {
		t.Fatalf("missing caller did not fail closed: %v", err)
	}
}
