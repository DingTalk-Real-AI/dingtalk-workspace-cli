// Copyright 2026 Alibaba Group
// SPDX-License-Identifier: Apache-2.0

package app

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/auth"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/helpers"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/i18n"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/testseam"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/transport"
)

func TestCrossPlatformCoverageAitablePsqlRunner(t *testing.T) {
	const (
		query    = "otable_pg_execute"
		list     = "otable_pg_list_tables"
		describe = "otable_pg_describe_table"
		sql      = "SELECT bad FROM orders"
		failure  = "Invalid PostgreSQL query"
	)
	for _, tc := range []struct {
		name        string
		args        []string
		deny        string
		want        []string
		interactive bool
	}{
		{"list denied", []string{"-c", sql, "--format=table"}, list, []string{query, list}, false},
		{"describe denied", []string{"-c", sql, "--format=table"}, describe, []string{query, list, describe}, false},
		{"json denied", []string{"-c", sql, "--format=json"}, describe, []string{query, list, describe}, false},
		{"explicit list", []string{"-l", "--format=table"}, list, []string{list}, true},
		{"explicit describe", []string{"-t", "T", "--format=table"}, describe, []string{describe}, true},
		{"human", []string{"-c", sql, "--format=table"}, "", []string{query, list, describe}, false},
		{"json", []string{"-c", sql, "--format=json"}, "", []string{query, list, describe}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			setTestHome(t, home)
			t.Setenv("DWS_CONFIG_DIR", home)
			t.Setenv(auth.AgentCodeEnv, "")
			t.Setenv("DO_NOT_TRACK", "1")
			helpers.InitDepsForTest(t, helpers.GetCaller())
			testseam.Swap(t, &os.Args, append([]string{"dws", "aitable", "psql", "-d", "B"}, tc.args...))
			var calls []string
			// Exercise the real root, adapter, Runner and PAT handler. Replace only
			// credential access and the external tool, browser and polling I/O.
			prefetch := make(chan struct{}, len(tc.want)+1)
			testseam.Swap(t, &runnerGetCachedRuntimeToken, func(context.Context) (string, error) {
				prefetch <- struct{}{}
				return "fixture", nil
			})
			t.Cleanup(func() {
				for range calls {
					select {
					case <-prefetch:
					case <-time.After(5 * time.Second):
						t.Error("token prefetch did not finish")
						return
					}
				}
			})
			testseam.Swap(t, &runnerResolveAuthSnapshot, func(*runtimeRunner, context.Context) (AccessTokenSnapshot, error) {
				return AccessTokenSnapshot{AccessToken: "fixture", LoginRegionKnown: true}, nil
			})
			var opens, polls int
			testseam.Swap(t, &openBrowserFunc, func(string) error { opens++; return nil })
			testseam.Swap(t, &patPollDeviceFlowWithInterval, func(_ context.Context, flow, _ string, _ io.Writer, _ time.Duration) (string, string, error) {
				polls++
				if flow != "fixture-flow" {
					t.Fatal(flow)
				}
				return auth.StatusRejected, "", nil
			})
			testseam.Swap(t, &runnerCallTool, func(client *transport.Client, _ context.Context, _, tool string, args map[string]any) (transport.ToolCallResult, error) {
				calls = append(calls, tool)
				if len(calls) > len(tc.want) || client.AuthToken != "fixture" || args["baseId"] != "B" || client.MaxRetries != 0 {
					t.Fatalf("unexpected request %v", calls)
				}
				if tool == tc.deny {
					return transport.ToolCallResult{Content: map[string]any{"code": "PAT_NO_PERMISSION", "data": map[string]any{"flowId": "fixture-flow", "uri": "https://example.test/auth"}}}, nil
				}
				if tool == query {
					return transport.ToolCallResult{Content: map[string]any{"status": "error", "error": map[string]any{"message": failure}}}, nil
				}
				if client.HTTPClient.CheckRedirect == nil || client.HTTPClient.CheckRedirect(&http.Request{}, nil) != http.ErrUseLastResponse {
					t.Error("diagnostic request allows redirects")
				}
				table := map[string]any{"tableName": "orders", "tableId": "T"}
				var data any = []any{table}
				if tool == describe {
					table["columns"] = []any{map[string]any{"columnName": "amount", "description": "private"}}
					data = table
				}
				return transport.ToolCallResult{Content: map[string]any{"data": data}}, nil
			})
			stdout, stderr := capturePsqlStream(t, &os.Stdout), capturePsqlStream(t, &os.Stderr)
			code := Execute()
			out, errOut := stdout(), stderr()
			if !slices.Equal(calls, tc.want) || code == 0 {
				t.Fatalf("calls %v, exit %d, stdout %q, stderr %q", calls, code, out, errOut)
			}
			if tc.interactive {
				if opens != 1 || polls != 1 || !strings.Contains(errOut, "example.test/auth") {
					t.Fatalf("active authorization: browser=%d poll=%d stderr=%s", opens, polls, errOut)
				}
				return
			}
			all := out + errOut
			if code != 1 || !strings.Contains(all, failure) || opens != 0 || polls != 0 || strings.Contains(all, "PAT") || strings.Contains(all, "example.test") || strings.Contains(all, "private") {
				t.Fatalf("exit %d browser=%d poll=%d stdout=%q stderr=%q", code, opens, polls, out, errOut)
			}
			if tc.deny != "" {
				if strings.Contains(all, "orders") || strings.Contains(all, "Hint:") || strings.Contains(all, `"psql"`) {
					t.Fatal(all)
				}
				return
			}
			wantHint := i18n.T("请核对 SELECT 中的列名。")
			if tc.name == "human" {
				if out != "" || !strings.Contains(errOut, "Hint: "+wantHint) || !strings.Contains(errOut, "orders") || !strings.Contains(errOut, "amount") {
					t.Fatal(all)
				}
				return
			}
			var env struct {
				Outcome string
				Error   struct {
					Message, Hint string
					ExitCode      int `json:"exit_code"`
					Details       struct{ Psql map[string]any }
				}
			}
			if json.Unmarshal([]byte(out), &env) != nil || env.Outcome != "failure" || env.Error.ExitCode != code || !strings.Contains(env.Error.Message, failure) ||
				!strings.Contains(env.Error.Hint, wantHint) || !strings.Contains(env.Error.Hint, "orders") || !strings.Contains(env.Error.Hint, "amount") {
				t.Fatal(all)
			}
			want := map[string]any{"check": "column", "matched_table": "orders", "available_tables": []any{"orders"}, "available_columns": []any{"amount"}}
			if !reflect.DeepEqual(env.Error.Details.Psql, want) {
				t.Fatal(out)
			}
		})
	}
}

func capturePsqlStream(t *testing.T, stream **os.File) func() string {
	t.Helper()
	f, err := os.CreateTemp(t.TempDir(), "psql-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.Close() })
	testseam.Swap(t, stream, f)
	return func() string {
		data, err := os.ReadFile(f.Name())
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
}
