// Copyright 2026 Alibaba Group
// SPDX-License-Identifier: Apache-2.0

package helpers

import (
	"context"
	"errors"
	"reflect"
	"testing"

	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/pkg/edition"
	"github.com/spf13/cobra"
)

func (*aitableTestCaller) SupportsAitableFormWriteParameter(context.Context, string, string, string, string) (bool, error) {
	return true, nil
}

type oldFormWriteGateway struct {
	*aitableTestCaller
	checks         [][]string
	discoveryError error
}

func (g *oldFormWriteGateway) SupportsAitableFormWriteParameter(_ context.Context, product, tool, parameter, parameterType string) (bool, error) {
	g.checks = append(g.checks, []string{product, tool, parameter, parameterType})
	return false, g.discoveryError
}

func TestCrossPlatformCoverageAitableFormRejectsNewWritesOnOldGateway(t *testing.T) {
	base := []string{"--base-id=b", "--table-id=t", "--view-id=v", "--yes"}
	for _, tc := range []struct {
		command []string
		flags   []string
		check   []string
	}{
		{[]string{"form", "update"}, []string{"--title=Keep legacy title", "--clear-description"}, []string{"aitable-helper", "update_form_info", "clearDescription", "boolean"}},
		{[]string{"form", "field", "update"}, []string{"--field-id=f", "--required=true", "--clear-field-description"}, []string{"aitable-helper", "update_form_field", "clearFieldDescription", "boolean"}},
		{[]string{"form", "share", "update"}, []string{"--enabled=true", "--submit-times-user-limit=3", "--submit-times-user-limit-count=2"}, []string{"aitable-helper", "update_share_form", "submitTimesUserLimitCount", "integer"}},
	} {
		t.Run(tc.check[1], func(t *testing.T) {
			caller := &oldFormWriteGateway{aitableTestCaller: &aitableTestCaller{}}
			args := append(append(append([]string{}, tc.command...), base...), tc.flags...)
			err := runAitableCoverageCommand(t, caller, args...)
			var classified *apperrors.Error
			if !errors.As(err, &classified) || classified.Reason != "form_write_parameter_unavailable" ||
				len(caller.calls) != 0 || !reflect.DeepEqual(caller.checks, [][]string{tc.check}) {
				t.Fatalf("old gateway accepted a new write: %v, checks=%#v, calls=%#v", err, caller.checks, caller.calls)
			}
		})
	}

	caller := &oldFormWriteGateway{aitableTestCaller: &aitableTestCaller{responses: []string{formTestModel}}}
	_, err := keyedFormTestCommand(t, caller, "submit", "--token=fixture", "--client-token="+formTestKey, `--value={"f":1}`)
	var classified *apperrors.Error
	if !errors.As(err, &classified) || classified.Reason != "form_write_parameter_unavailable" ||
		len(caller.calls) != 1 || caller.calls[0].tool != "list_form_fields" ||
		!reflect.DeepEqual(caller.checks, [][]string{{"aitable", "submit_form", "clientToken", "string"}}) {
		t.Fatalf("old write route accepted a keyed request: %v, checks=%#v, calls=%#v", err, caller.checks, caller.calls)
	}
}

type formCallerWithoutWriteSchema struct{ edition.ToolCaller }

type formWriteRouteGateway struct {
	*aitableTestCaller
	product, checked string
	resolutions      int
	resolveErr       error
}

func (g *formWriteRouteGateway) ResolveToolProduct(context.Context, []string, string) (string, error) {
	g.resolutions++
	return g.product, g.resolveErr
}

func (g *formWriteRouteGateway) SupportsAitableFormWriteParameter(_ context.Context, product, _, _, _ string) (bool, error) {
	g.checked = product
	return true, nil
}

func TestCrossPlatformCoverageAitableFormWriteUsesCheckedRouteOnce(t *testing.T) {
	gateway := &formWriteRouteGateway{aitableTestCaller: &aitableTestCaller{}, product: "aitable"}
	InitDepsForTest(t, gateway)
	cmd := &cobra.Command{}
	cmd.SetContext(t.Context())
	params := map[string]any{"submitTimesUserLimitCount": 2}
	gateway.dryRun = true
	preview, err := prepareFormHelperWrite(cmd, "update_share_form", "submitTimesUserLimitCount", "integer")
	if err != nil || gateway.resolutions != 0 || gateway.checked != "" {
		t.Fatalf("preview probed a write route: %v, %+v", err, gateway)
	}
	preview()
	gateway.dryRun = false
	failure := errors.New("write failed")
	err = RunAitableFormShareUpdate(cmd, params, func(args map[string]any) error {
		// Discovery can change between preflight and dispatch. Only the checked
		// tool may reuse its route; other tools must still resolve normally.
		gateway.product = "aitable-helper"
		if _, err := CallMCPToolDataOnServer(cmd.Context(), "aitable-helper", "update_share_form", args); err != nil {
			t.Fatal(err)
		}
		if other, err := resolveCompatibleToolServer(cmd.Context(), "aitable-helper", "update_form_info"); err != nil || other != gateway.product {
			t.Fatalf("an unrelated tool inherited the route: %q, %v", other, err)
		}
		return failure
	})
	if !errors.Is(err, failure) || cmd.Context() != t.Context() || gateway.resolutions != 2 ||
		gateway.checked != "aitable" || len(gateway.calls) != 1 || gateway.calls[0].server != gateway.checked {
		t.Fatalf("route changed, leaked or retried: %v, gateway=%+v, calls=%+v", err, gateway, gateway.calls)
	}
	gateway.resolveErr = errors.New("discovery failed")
	if _, err := prepareFormHelperWrite(cmd, "update_share_form", "submitTimesUserLimitCount", "integer"); !errors.Is(err, gateway.resolveErr) {
		t.Fatalf("discovery failure was lost: %v", err)
	}
	gateway.resolveErr = nil
	cmd.SetContext(nil)
	restore, err := prepareFormHelperWrite(cmd, "update_share_form", "submitTimesUserLimitCount", "integer")
	if err != nil {
		t.Fatal(err)
	}
	restore()
	if cmd.Context() != nil {
		t.Fatal("a command without a parent context retained a checked route")
	}
}

func TestCrossPlatformCoverageAitableFormWriteDiscoveryIsReadOnly(t *testing.T) {
	cmd := &cobra.Command{}
	cmd.SetContext(t.Context())
	cmd.Flags().Bool("dry-run", true, "")
	gateway := &oldFormWriteGateway{aitableTestCaller: &aitableTestCaller{}}
	InitDepsForTest(t, gateway)
	check := func() error {
		return requireAitableFormWriteParameter(cmd, "aitable-helper", "update_form_info", "clearDescription", "boolean")
	}
	if err := check(); err != nil || len(gateway.checks) != 0 {
		t.Fatalf("command dry-run queried the gateway: %v, %#v", err, gateway.checks)
	}
	if err := cmd.Flags().Set("dry-run", "false"); err != nil {
		t.Fatal(err)
	}
	gateway.dryRun = true
	if err := check(); err != nil || len(gateway.checks) != 0 {
		t.Fatalf("caller dry-run queried the gateway: %v, %#v", err, gateway.checks)
	}
	gateway.dryRun = false
	gateway.discoveryError = errors.New("tools/list transport unavailable")
	if err := check(); !errors.Is(err, gateway.discoveryError) || len(gateway.calls) != 0 {
		t.Fatalf("lookup failure attempted a write: %v, %#v", err, gateway.calls)
	}
	InitDepsForTest(t, formCallerWithoutWriteSchema{ToolCaller: gateway})
	var classified *apperrors.Error
	if err := check(); !errors.As(err, &classified) || classified.Reason != "form_write_parameter_unavailable" {
		t.Fatalf("an unverifiable route was accepted: %v", err)
	}
}
