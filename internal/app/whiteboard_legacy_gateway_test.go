// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0

package app

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/audit"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/helpers"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/testseam"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/transport"
)

func TestCrossPlatformCoverageWhiteboardLegacyGatewayActualAdapter(t *testing.T) {
	for _, leaf := range []string{"update", "+update"} {
		t.Run(leaf, func(t *testing.T) {
			t.Chdir(t.TempDir())
			calls := []string{}
			var callsMu sync.Mutex
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				var envelope struct {
					ID     int `json:"id"`
					Params struct {
						Name string `json:"name"`
					} `json:"params"`
				}
				if err := json.NewDecoder(req.Body).Decode(&envelope); err != nil {
					t.Error(err)
					return
				}
				callsMu.Lock()
				calls = append(calls, envelope.Params.Name)
				callsMu.Unlock()
				body := map[string]any{
					"success": true, "nodeId": "doc", "partId": "part", "logId": "synthetic-trace",
					"writeReceipt": map[string]any{"createdNodeIds": nil},
					"resultJson":   `{"pageId":"page","mode":"overwrite","message":"replaced","createdNodeIds":["real-1"],"idMap":{"input-1":"real-1"},"deletedNodeCount":2}`,
				}
				if envelope.Params.Name == "read_whiteboard_content" {
					body = map[string]any{"success": true, "nodeId": "doc", "partId": "part", "resultJson": map[string]any{"schemaVersion": "1.0", "catalogVersion": "dml-v1", "pages": []any{map[string]any{"id": "page", "nodes": []any{map[string]any{"id": "real-1", "type": "group", "x": 10}}}}}}
					model, _ := json.Marshal(body["resultJson"])
					body["resultSummary"] = map[string]any{"nodeCount": 1, "pageCount": 1, "readOnlyNodeCount": 0, "unknownNodeCount": 0, "resultBytes": len(model), "resultSha256": "synthetic-model-digest"}
				}
				text, _ := json.Marshal(body)
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": envelope.ID, "result": map[string]any{"content": []any{map[string]any{"type": "text", "text": string(text)}}}})
			}))
			defer server.Close()
			flags := &GlobalFlags{Token: "synthetic-local-only", Format: "json"}
			runner := whiteboardReceiptRunner{&runtimeRunner{transport: transport.NewClient(server.Client()), globalFlags: flags, auditSink: audit.NopSink{}}, server.URL}
			source := filepath.Join(t.TempDir(), "source.json")
			input := `{"overwrite":true,"source":{"schemaVersion":"1.0","catalogVersion":"dml-v1","nodes":[{"id":"input-1","type":"group","x":10}]}}`
			if err := os.WriteFile(source, []byte(input), 0600); err != nil {
				t.Fatal(err)
			}
			if leaf == "+update" {
				source = input
			}
			args := []string{"whiteboard", leaf, "--node", "doc", "--part-id", "part", "--source", source, "--yes"}
			testseam.Swap(t, &os.Args, append([]string{"dws"}, args...))
			root := NewRootCommand()
			helpers.InitDepsForTest(t, newToolCallerAdapter(runner, flags))
			var stdout, stderr bytes.Buffer
			helpers.GetFormatter().SetWriters(&stdout, &stderr)
			root.SetOut(&stdout)
			root.SetErr(&stderr)
			root.SetArgs(args)
			if err := root.Execute(); err != nil {
				t.Fatal(err, stderr.String())
			}
			want := 1
			if leaf == "+update" {
				want = 2
			}
			callsMu.Lock()
			defer callsMu.Unlock()
			if len(calls) != want || calls[0] != "update_whiteboard" || (want == 2 && calls[1] != "read_whiteboard_content") {
				t.Fatalf("write replay or readback lost: %v", calls)
			}
			if stdout.Len() == 0 || strings.Contains(stdout.String(), "APPLIED") || strings.Contains(stdout.String(), "writeReceipt") || strings.Contains(stdout.String(), "verifiedRevision") {
				t.Fatalf("legacy output promoted or placeholder exposed: %s", &stdout)
			}
		})
	}
}
