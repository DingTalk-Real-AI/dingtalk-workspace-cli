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

package helpers

import (
	"bytes"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

// 聊天分页载荷的双出口（writeChatRangePayload / writeLegacyPagedPayload）在
// markdown/ndjson-page 下必须写投影载荷，legacy JSON 仅兜底。
func TestCrossPlatformCoverageChatPagedPayloadFormatRouting(t *testing.T) {
	legacy := map[string]any{"via": "legacy"}
	projected := map[string]any{"messages": []any{map[string]any{"openMessageId": "p1"}}}

	cmd := &cobra.Command{Use: "message"}
	cmd.Flags().StringP("format", "f", "json", "output format")
	if err := cmd.Flags().Set("format", "markdown"); err != nil {
		t.Fatal(err)
	}
	var stdout bytes.Buffer
	cmd.SetOut(&stdout)

	if err := writeChatRangePayload(cmd, legacy, projected); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(stdout.String(), "p1") || strings.Contains(stdout.String(), "legacy") {
		t.Fatalf("markdown must write the projected payload: %s", stdout.String())
	}

	stdout.Reset()
	if err := cmd.Flags().Set("format", "ndjson-page"); err != nil {
		t.Fatal(err)
	}
	if err := writeLegacyPagedPayload(cmd, PagedMCPCommandConfig{ChatMessageOutput: true}, legacy, projected); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(stdout.String(), `"openMessageId":"p1"`) || strings.Contains(stdout.String(), "legacy") {
		t.Fatalf("ndjson-page must write the projected payload: %s", stdout.String())
	}
}
