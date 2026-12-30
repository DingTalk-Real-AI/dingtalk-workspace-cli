// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0

package helpers

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func TestCrossPlatformCoverageDingMessageConfirmRejectsBlankOpenDingId(t *testing.T) {
	caller := &imReadResultCaller{}
	if _, err := executeIMReadCommand(t, caller, []string{"dws", "ding"}, newDingCommand,
		"message", "confirm", "--ding-id", " \t"); err == nil || len(caller.calls) != 0 {
		t.Fatalf("blank openDingId crossed RPC boundary: err=%v calls=%v", err, caller.calls)
	} else if !strings.Contains(err.Error(), "不能为空") {
		t.Fatalf("blank openDingId error = %v", err)
	}
}

func TestCrossPlatformCoverageDingMessageConfirmDryRunMakesZeroMCPCalls(t *testing.T) {
	caller := &imReadResultCaller{dryRun: true}
	out, err := executeIMReadCommand(t, caller, []string{"dws", "ding"}, newDingCommand,
		"message", "confirm", "--ding-id", " sample ", "--dry-run")
	if err != nil {
		t.Fatalf("dry-run preview failed: %v", err)
	}
	if len(caller.calls) != 0 {
		t.Fatalf("dry-run preview reached MCP: calls=%v", caller.calls)
	}
	var preview struct {
		DryRun    bool           `json:"dry_run"`
		Executed  bool           `json:"executed"`
		Tool      string         `json:"tool"`
		Arguments map[string]any `json:"arguments"`
	}
	if err := json.Unmarshal([]byte(out), &preview); err != nil {
		t.Fatalf("decode dry-run preview: %v\noutput: %s", err, out)
	}
	if !preview.DryRun || preview.Executed || preview.Tool != "confirm_ding" ||
		preview.Arguments["openDingId"] != "sample" {
		t.Fatalf("dry-run preview = %#v", preview)
	}
}

func TestCrossPlatformCoverageDingMessageConfirmReceipt(t *testing.T) {
	for _, tc := range []struct{ response, wantErr string }{
		{`{"success":true,"result":null}`, ""},
		{`{"success":false,"errorCode":"FORBIDDEN"}`, "FORBIDDEN"},
		{`{"success":false,"errorCode":"PARAM_ERROR"}`, "PARAM_ERROR"},
		{`{"success":true,"result":{"confirmed":false}}`, "矛盾"},
		{"rpc", "transport"},
	} {
		t.Run(tc.response, func(t *testing.T) {
			caller := &imReadResultCaller{responses: map[string]string{"confirm_ding": tc.response}}
			if tc.response == "rpc" {
				caller.errors = map[string]error{"confirm_ding": errors.New("transport")}
			}
			out, err := executeIMReadCommand(t, caller, []string{"dws", "ding"}, newDingCommand,
				"message", "confirm", "--ding-id", " sample ")
			if len(caller.calls) != 1 || len(caller.args) != 1 || caller.args["openDingId"] != "sample" {
				t.Fatalf("unexpected request: %+v", caller.calls)
			}
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("want %s, got %v", tc.wantErr, err)
				}
				return
			}
			var receipt struct {
				Success bool
				Result  map[string]any
			}
			if err != nil || json.Unmarshal([]byte(out), &receipt) != nil || !receipt.Success ||
				receipt.Result["openDingId"] != "sample" || receipt.Result["confirmed"] != true {
				t.Fatalf("receipt=%s err=%v", out, err)
			}
		})
	}
}
