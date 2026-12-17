// Copyright 2026 Alibaba Group
// SPDX-License-Identifier: Apache-2.0

package app

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"strings"
	"testing"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/helpers"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/pipeline"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/testseam"
	"github.com/spf13/cobra"
)

func TestCrossPlatformCoverageOPT12ReadNodeCLI(t *testing.T) {
	const link = "https://alidocs.dingtalk.com/i/nodes/node-1"
	for _, leaf := range []struct {
		product, command, tool, key string
	}{
		{"doc", "read", "get_document_content", "nodeId"},
		{"drive", "+info", "get_file_info", "fileId"},
	} {
		for _, sample := range []struct {
			name    string
			args    []string
			invalid bool
		}{
			{"node", []string{"--node", "node-1"}, false},
			{"node-id", []string{"--node-id", "node-1"}, false},
			{"URL", []string{"--url", link}, false},
			{"equivalent", []string{"--node", link, "--node-id", "node-1"}, false},
			{"missing", nil, true},
			{"conflict", []string{"--node-id", "other", "--node", "node-1"}, true},
		} {
			t.Run(leaf.product+"/"+sample.name, func(t *testing.T) {
				t.Setenv("DWS_CONFIG_DIR", t.TempDir())
				argv := append([]string{"dws", leaf.product, leaf.command, "--format=json"}, sample.args...)
				testseam.Swap(t, &os.Args, argv)
				caller := &paramAliasCaptureCaller{}
				var stdout, stderr bytes.Buffer
				processOut, err := os.CreateTemp(t.TempDir(), "stdout-*")
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = processOut.Close() })
				testseam.Swap(t, &os.Stderr, processOut)
				testseam.Swap(t, &rootNewRootCommandWithEngine, func(ctx context.Context, engine *pipeline.Engine) *cobra.Command {
					root := NewRootCommandWithEngine(ctx, engine)
					helpers.InitDepsForTest(t, caller)
					root.SetOut(&stdout)
					root.SetErr(&stderr)
					return root
				})
				code := Execute()
				if sample.invalid {
					if _, err := processOut.Seek(0, io.SeekStart); err != nil {
						t.Fatal(err)
					}
					if _, err := io.Copy(&stdout, processOut); err != nil {
						t.Fatal(err)
					}
					var result struct {
						Error struct {
							Category string `json:"category"`
							Code     int    `json:"code"`
							Type     string `json:"type"`
							ExitCode int    `json:"exit_code"`
							Message  string `json:"message"`
						} `json:"error"`
					}
					err = json.Unmarshal(stdout.Bytes(), &result)
					legacy := result.Error.Category == "validation" && result.Error.Code == 3
					unified := result.Error.Type == "validation" && result.Error.ExitCode == 3
					if code != 3 || len(caller.calls) != 0 || err != nil || (!legacy && !unified) || !strings.Contains(result.Error.Message, "--node") {
						t.Fatalf("exit=%d calls=%v stdout=%s stderr=%s", code, caller.calls, &stdout, &stderr)
					}
					return
				}
				if code != 0 || len(caller.calls) != 1 || caller.calls[0].tool != leaf.tool || caller.calls[0].args[leaf.key] != "node-1" {
					t.Fatalf("exit=%d calls=%v stdout=%s stderr=%s", code, caller.calls, &stdout, &stderr)
				}
			})
		}
	}
}
