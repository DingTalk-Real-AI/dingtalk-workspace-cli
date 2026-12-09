package app

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/execctx"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/helpers"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/pkg/edition"
)

type isolatedRequestCaller struct {
	tenant               string
	panicCall, errorCall bool
	calls                *atomic.Int64
}

func (c isolatedRequestCaller) CallTool(ctx context.Context, product, tool string, args map[string]any) (*edition.ToolResult, error) {
	if c.calls != nil {
		c.calls.Add(1)
	}
	if c.panicCall {
		panic("controlled request panic")
	}
	if c.errorCall {
		return nil, apperrors.NewValidation("request error " + c.tenant)
	}
	ec, ok := execctx.From(ctx)
	if !ok || ec.Trace.RequestID != c.tenant || ec.Auth.AllowLocalFallback {
		return nil, fmt.Errorf("request context mismatch")
	}
	value, _ := json.Marshal(map[string]any{"tenant": c.tenant, "product": product, "tool": tool})
	return &edition.ToolResult{Content: []edition.ContentBlock{{Type: "text", Text: string(value)}}}, nil
}
func (isolatedRequestCaller) Format() string { return "json" }
func (isolatedRequestCaller) Fields() string { return "" }
func (isolatedRequestCaller) JQ() string     { return "" }
func (isolatedRequestCaller) DryRun() bool   { return false }

// Fifty independent complete command trees exercise the actual helper/output
// pipeline, not a test-only command or a serialized execution queue.
func TestExecuteRequestConcurrentIsolation(t *testing.T) {
	runtime := NewServerRuntime()
	t.Cleanup(func() {
		if err := runtime.Close(context.Background()); err != nil {
			t.Error(err)
		}
	})
	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			tenant := fmt.Sprintf("tenant-%03d-end", i)
			args := []string{"todo", "task", "create", "--title", tenant, "--executors", "fixture-user", "--format", "json"}
			caller := isolatedRequestCaller{tenant: tenant}
			if i%10 == 5 {
				args = append(args, "--format", "table")
			}
			if i%10 == 6 {
				args = append(args, "--format", "raw")
			}
			expected := 0
			switch i % 5 {
			case 0:
				args = append(args, "--dry-run")
			case 1:
				if i%10 != 6 {
					args = append(args, "--fields", "tenant")
				}
			case 2:
				args = append(args, "--jq", ".tenant")
			case 3:
				caller.errorCall = true
				expected = 3
			case 4:
				caller.panicCall = true
				expected = 5
			}
			ec := &execctx.Context{Trace: execctx.TraceContext{RequestID: tenant}, Auth: execctx.AuthContext{AccessToken: "secret-token-" + tenant, AllowLocalFallback: true}}
			response := ExecuteRequest(context.Background(), ExecRequest{Runtime: runtime, Argv: args, ExecCtx: ec, Caller: caller})
			if response.ExitCode != expected {
				t.Errorf("%s exit=%d expected=%d out=%q err=%q", tenant, response.ExitCode, expected, response.Stdout, response.Stderr)
				return
			}
			combined := response.Stdout + response.Stderr
			if expected == 0 && !strings.Contains(combined, tenant) {
				t.Errorf("%s missing response: %q", tenant, combined)
			}
			for j := 0; j < 50; j++ {
				if i != j && strings.Contains(combined, fmt.Sprintf("tenant-%03d-end", j)) {
					t.Errorf("%s leaked tenant %d", tenant, j)
				}
			}
			if ec.Mode != "" || !ec.Auth.AllowLocalFallback {
				t.Error("mutated caller-owned context")
			}
		}(i)
	}
	wg.Wait()
}

func TestExecuteRequestLifecycleAndFailClosed(t *testing.T) {
	runtime := NewServerRuntime()
	before := helpers.GetCaller()
	beforeTimeout := helpers.FilePutClientTimeout()
	for _, argv := range [][]string{{"--version"}, {"todo", "task", "create", "--missing"}, {"-f", "json", "auth", "login"}} {
		response := ExecuteRequest(context.Background(), ExecRequest{Runtime: runtime, Argv: argv})
		if len(argv) == 1 && response.ExitCode != 0 {
			t.Fatalf("version: %+v", response)
		}
		if len(argv) > 1 && response.ExitCode == 0 {
			t.Fatalf("invalid/host command accepted: %+v", response)
		}
	}
	if helpers.FilePutClientTimeout() != beforeTimeout {
		t.Fatal("request changed global upload timeout")
	}
	if helpers.GetCaller() != before {
		t.Fatal("request construction replaced global caller")
	}
	r := ExecuteRequest(context.Background(), ExecRequest{Runtime: runtime, Argv: []string{"todo", "task", "create", "--title", "no-auth", "--executors", "fixture-user"}})
	if r.ExitCode != 2 {
		t.Fatalf("business missing caller: %+v", r)
	}
	r = ExecuteRequest(context.Background(), ExecRequest{Runtime: runtime, Argv: []string{"todo", "--help"}, MaxOutputBytes: 16})
	if len(r.Stdout) > 16 || !r.StdoutTruncated {
		t.Fatalf("output bound: %+v", r)
	}
	if err := runtime.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	if r = ExecuteRequest(context.Background(), ExecRequest{Runtime: runtime, Argv: []string{"--version"}}); r.ErrorType != "draining" {
		t.Fatalf("closed runtime accepted request: %+v", r)
	}
}

func TestExecuteRequestServerNonInteractiveConfirmation(t *testing.T) {
	runtime := NewServerRuntime()
	defer runtime.Close(context.Background())
	var calls atomic.Int64
	start := time.Now()
	r := ExecuteRequest(context.Background(), ExecRequest{Runtime: runtime, Argv: []string{"todo", "task", "delete", "--task-id", "fixture-task"}, ExecCtx: &execctx.Context{Trace: execctx.TraceContext{RequestID: "confirm"}}, Caller: isolatedRequestCaller{tenant: "confirm", calls: &calls}})
	if time.Since(start) > time.Second {
		t.Fatal("confirmation blocked")
	}
	if r.ExitCode != 3 || calls.Load() != 0 || (!strings.Contains(r.Stderr, "确认") && !strings.Contains(r.Stderr, "confirmation")) {
		t.Fatalf("confirmation not enforced before dispatch: %+v calls=%d", r, calls.Load())
	}
}

func TestRequestOutputBufferConcurrentBound(t *testing.T) {
	buffer := &requestBuffer{limit: 64}
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if n, err := buffer.Write([]byte("1234567890")); n != 10 || err != nil {
				t.Errorf("short write: %d %v", n, err)
			}
		}()
	}
	wg.Wait()
	text, truncated := buffer.snapshot()
	if len(text) != 64 || !truncated {
		t.Fatalf("bound not enforced: length=%d truncated=%v", len(text), truncated)
	}
}

type optionalRequestCaller struct{ isolatedRequestCaller }

func (c optionalRequestCaller) CallReadTool(ctx context.Context, product, tool string, args map[string]any) (*edition.ToolResult, error) {
	return c.CallTool(ctx, product, tool, args)
}
func (optionalRequestCaller) AccessToken(ctx context.Context) (string, error) {
	ec, _ := execctx.From(ctx)
	return ec.Auth.AccessToken, nil
}
func TestRequestCallerPreservesReadAndTokenCapabilities(t *testing.T) {
	t.Setenv("DWS_TOKEN", "host-sentinel")
	ctx := execctx.With(context.Background(), &execctx.Context{Mode: execctx.ModeServer, Trace: execctx.TraceContext{RequestID: "read"}, Auth: execctx.AuthContext{AccessToken: "request-token"}})
	caller := requestFlagsCaller{ToolCaller: optionalRequestCaller{isolatedRequestCaller{tenant: "read"}}, flags: &GlobalFlags{Format: "raw", Fields: "tenant"}}
	if _, err := caller.CallReadTool(ctx, "todo", "fixture", nil); err != nil {
		t.Fatal(err)
	}
	if token, err := caller.AccessToken(ctx); err != nil || token != "request-token" {
		t.Fatal("request token capability was not preserved")
	}
	if caller.Format() != "raw" || caller.Fields() != "tenant" {
		t.Fatal("presentation flags lost")
	}
	missing := requestFlagsCaller{ToolCaller: isolatedRequestCaller{}, flags: &GlobalFlags{}}
	if token, err := missing.AccessToken(ctx); err == nil || token != "" {
		t.Fatal("missing capability fell back")
	}
	if _, err := missing.CallReadTool(ctx, "todo", "fixture", nil); err == nil {
		t.Fatal("missing read capability accepted")
	}
}
