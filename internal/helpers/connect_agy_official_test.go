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
	"context"
	"os"
	"strings"
	"testing"
	"time"
)

// Opt-in smoke test against a real local Antigravity CLI (`agy`).
// Set DWS_AGY_TEST_BIN to run read-only preflight (`agy --version` and
// `agy login --status`). Set DWS_AGY_TEST_ALLOW_TURN=1 as well to execute
// a live two-turn conversation smoke test.
func TestAgyOfficialCLI(t *testing.T) {
	bin := strings.TrimSpace(os.Getenv("DWS_AGY_TEST_BIN"))
	if bin == "" {
		t.Skip("set DWS_AGY_TEST_BIN to run the official Antigravity CLI smoke test")
	}

	t.Setenv("DWS_CONFIG_DIR", t.TempDir())
	opts := connectAgentOptions{
		WorkDir: t.TempDir(),
		Model:   strings.TrimSpace(os.Getenv("DWS_AGY_TEST_MODEL")),
		Memory:  true,
	}
	fwd, err := newAgyForwarder(bin, 90*time.Second, opts, "official-agy-smoke")
	if err != nil {
		t.Fatalf("newAgyForwarder: %v", err)
	}
	f := fwd.(*agyForwarder)
	t.Cleanup(func() { _ = f.close() })

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	// Step 1: read-only preflight (`agy --version` + `agy login --status`).
	if err := prepareEmployeeForwarder(ctx, f); err != nil {
		t.Fatalf("preflight failed: %v", err)
	}

	if strings.TrimSpace(os.Getenv("DWS_AGY_TEST_ALLOW_TURN")) != "1" {
		t.Log("set DWS_AGY_TEST_ALLOW_TURN=1 to also verify live multi-turn stream-json")
		return
	}

	const secretToken = "AGY_MEM_TOKEN_9472"
	reply1, err := f.forward(ctx, "official-agy-conv", "Remember this exact token for the next message and reply with OK: "+secretToken)
	if err != nil || strings.TrimSpace(reply1) == "" {
		t.Fatalf("turn 1 failed: reply=%q err=%v", reply1, err)
	}
	cid := f.sessionID("official-agy-conv")
	if cid == "" {
		t.Fatal("expected persisted conversation_id after turn 1")
	}
	reply2, err := f.forward(ctx, "official-agy-conv", "What exact token did I ask you to remember in the previous message? Reply with only the token.")
	if err != nil || !strings.Contains(reply2, secretToken) || f.sessionID("official-agy-conv") != cid {
		t.Fatalf("turn 2 failed: reply=%q cid=%q wantToken=%q err=%v", reply2, f.sessionID("official-agy-conv"), secretToken, err)
	}
	t.Logf("verified create+resume context continuity on conversation %s", cid)
}
