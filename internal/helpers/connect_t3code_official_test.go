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

// Opt-in smoke test against a real local T3 Code server.
// Set both DWS_T3CODE_TEST_BIN (path to `t3`) and DWS_T3CODE_TEST_PROJECT
// (path to an already-registered T3 Code project directory).
// By default this test skips cleanly and performs zero mutations.
func TestT3CodeOfficialCLI(t *testing.T) {
	bin := strings.TrimSpace(os.Getenv("DWS_T3CODE_TEST_BIN"))
	project := strings.TrimSpace(os.Getenv("DWS_T3CODE_TEST_PROJECT"))
	if bin == "" || project == "" {
		t.Skip("set DWS_T3CODE_TEST_BIN and DWS_T3CODE_TEST_PROJECT to run the official T3 Code CLI smoke test")
	}

	t.Setenv("DWS_CONFIG_DIR", t.TempDir())
	opts := connectAgentOptions{
		WorkDir:            project,
		Model:              strings.TrimSpace(os.Getenv("DWS_T3CODE_TEST_MODEL")),
		Memory:             true,
		PrivateDiagnostics: true,
	}
	fwd, err := newT3CodeForwarder(bin, 90*time.Second, opts, "official-smoke")
	if err != nil {
		t.Fatalf("newT3CodeForwarder: %v", err)
	}
	f := fwd.(*t3codeForwarder)

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	// Step 1: read-only preflight (`t3 thread list --project <project> --json`).
	if err := prepareEmployeeForwarder(ctx, f); err != nil {
		t.Fatalf("preflight failed: %v", err)
	}
	t.Logf("preflight ok, projectId=%q", f.cachedProjectID())

	// Optional live turn verification (explicit opt-in so read-only preflight never pollutes threads).
	if strings.TrimSpace(os.Getenv("DWS_T3CODE_TEST_ALLOW_TURN")) != "1" {
		t.Log("set DWS_T3CODE_TEST_ALLOW_TURN=1 to also verify live thread start/send")
		return
	}

	reply1, err := f.forward(ctx, "official-conv", "Reply with exactly: OK_TURN_1")
	if err != nil || strings.TrimSpace(reply1) == "" {
		t.Fatalf("turn 1 failed: reply=%q err=%v", reply1, err)
	}
	tid := f.sessionID("official-conv")
	if tid == "" {
		t.Fatal("expected persisted threadId after turn 1")
	}
	reply2, err := f.forward(ctx, "official-conv", "Reply with exactly: OK_TURN_2")
	if err != nil || strings.TrimSpace(reply2) == "" || f.sessionID("official-conv") != tid {
		t.Fatalf("turn 2 failed: reply=%q tid=%q err=%v", reply2, f.sessionID("official-conv"), err)
	}
	t.Logf("verified start+resume on thread %s", tid)
}
