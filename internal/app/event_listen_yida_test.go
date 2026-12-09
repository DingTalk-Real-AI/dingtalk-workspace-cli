// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.

package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	dwsevent "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/event"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/event/consume"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/event/personal"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/event/transport"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/testseam"
	"github.com/spf13/cobra"
)

func yidaEventKeysForTest() []string {
	return []string{
		personal.EventYidaApprovalTaskCreated, personal.EventYidaApprovalTaskFinished, personal.EventYidaApprovalTaskRedirected,
		personal.EventYidaApprovalInstanceStarted, personal.EventYidaApprovalInstanceCC, personal.EventYidaApprovalInstanceFinished,
		personal.EventYidaFormRecordCreated, personal.EventYidaFormRecordEdited, personal.EventYidaFormRecordDeleted, personal.EventYidaFormRecordCommented,
	}
}

func TestCrossPlatformCoverageEventListenYidaCatalogSchemaAndValidation(t *testing.T) {
	t.Setenv("DWS_CONFIG_DIR", t.TempDir())
	testseam.Swap(t, &personalResolveEventIdentity, func(context.Context, string, string, ...personalIdentityOptions) (personal.Identity, error) {
		t.Fatal("built-in YiDA discovery or invalid options resolved event identity")
		return personal.Identity{}, nil
	})
	execute := func(cmd *cobra.Command, args ...string) (string, error) {
		var stdout bytes.Buffer
		cmd.SetArgs(args)
		cmd.SetOut(&stdout)
		cmd.SetErr(io.Discard)
		err := corecmd.ExecuteForTest(cmd)
		return stdout.String(), err
	}
	listed, err := execute(newEventListCommand(), "--category", "yida", "--format", "json")
	if err != nil {
		t.Fatal(err)
	}
	var definitions []personal.Definition
	if err := json.Unmarshal([]byte(listed), &definitions); err != nil {
		t.Fatalf("decode catalog: %v (%s)", err, listed)
	}
	keys := make([]string, 0, len(definitions))
	for _, def := range definitions {
		keys = append(keys, def.EventKey)
		if def.RuleType != "all" || def.Status != personal.StatusEnabled {
			t.Errorf("catalog contract = %+v", def)
		}
	}
	if !slices.Equal(keys, yidaEventKeysForTest()) {
		t.Fatalf("YiDA catalog = %v", keys)
	}
	const schemaKey = personal.EventYidaFormRecordCommented
	schema, err := execute(newEventSchemaCommand(), schemaKey, "--flatten", "--format", "json")
	if err != nil || !strings.Contains(schema, `"event_key": "`+schemaKey+`"`) || !strings.Contains(schema, `"comment_id"`) {
		t.Fatalf("event schema %s = %s, error %v", schemaKey, schema, err)
	}
	for _, args := range [][]string{
		{keys[0]}, {"--subscribe-id", "some-sub"}, {"--query", "subject"}, {"--compact"}, {"--ephemeral"},
	} {
		if _, err := execute(newEventListenYidaCommand(), args...); apperrors.ExitCode(err) != 3 {
			t.Errorf("+listen-yida %v returned %v, want validation", args, err)
		}
	}
	for _, flag := range []string{"--group", "--query", "--user", "--open-dingtalk-id", "--filter-json", "--role-types", "--resource-type", "--resource-id", "--calendar-ids"} {
		if _, err := execute(newEventConsumeCommand(), keys[0], flag, "example", "--dry-run"); apperrors.ExitCode(err) != 3 {
			t.Errorf("consume %s %s returned %v, want validation", keys[0], flag, err)
		}
	}
	tool := fullSchemaSnapshotForTest(t).Tools["event.listen_yida"]
	if tool["primary_cli_path"] != "event +listen-yida" || tool["interface_mode"] != "composite" || tool["effect"] != "write" {
		t.Fatalf("listen_yida command schema = %#v", tool)
	}
	parameters := schemaContractMap(tool["parameters"])
	for _, flag := range []string{"dry-run", "duration", "flatten", "max-events", "quiet", "output-dir", "route"} {
		if parameters[flag] == nil {
			t.Errorf("listen_yida command schema is missing --%s", flag)
		}
	}
}

const listenYidaProcessChildEnv = "DWS_TEST_LISTEN_YIDA_PROCESS"

func runListenYidaProcessChild() (int, bool) {
	if os.Getenv(listenYidaProcessChildEnv) != "1" {
		return 0, false
	}
	return Execute(), true
}

func TestCrossPlatformCoverageEventListenYidaProcessOutput(t *testing.T) {
	// Use an actual process exit and the assembled CLI, with only the event
	// control plane substituted. The preview must never call that server.
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/subscription/user" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		}
		requests.Add(1)
		w.WriteHeader(http.StatusServiceUnavailable)
		fmt.Fprint(w, `{"success":false,"errorCode":"TEMPORARY","errorMsg":"fixture create rejected"}`)
	}))
	t.Cleanup(server.Close)
	run := func(t *testing.T, wantCode int, timeout time.Duration, args ...string) (string, string) {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), timeout)
		defer cancel()
		cmd := exec.CommandContext(ctx, os.Args[0], args...)
		// An instrumented child needs its own coverage directory to keep stderr JSON clean.
		cmd.Env = append(cmd.Environ(), listenYidaProcessChildEnv+"=1", "DWS_CONFIG_DIR="+t.TempDir(), "DO_NOT_TRACK=1", "DWS_AUDIT=0",
			"GOCOVERDIR="+t.TempDir(), "HTTP_PROXY=http://127.0.0.1:1", "HTTPS_PROXY=http://127.0.0.1:1", "NO_PROXY=127.0.0.1")
		var stdout, stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		err := cmd.Run()
		if cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != wantCode {
			t.Fatalf("%v: exit=%v, want %d, context=%v; stdout=%q stderr=%q", args, err, wantCode, ctx.Err(), &stdout, &stderr)
		}
		return stdout.String(), stderr.String()
	}

	for _, compact := range []bool{false, true} {
		args := []string{"schema", "event +listen-yida"}
		if compact {
			args = append(args, "--compact")
		}
		// Each subprocess builds a cold catalog, which is substantially slower under -race.
		stdout, _ := run(t, 0, 90*time.Second, args...)
		var leaf map[string]any
		if err := json.Unmarshal([]byte(stdout), &leaf); err != nil {
			t.Fatalf("schema compact=%v: %v", compact, err)
		}
		if _, hasResult := leaf["result"]; hasResult {
			t.Fatalf("schema compact=%v published a terminal result for an event stream", compact)
		}
		if leaf["cli_path"] != "event +listen-yida" || schemaContractMap(leaf["parameters"])["dry-run"] == nil {
			t.Fatalf("schema compact=%v is missing the stream path or preview flag", compact)
		}
		if summary := schemaString(leaf["agent_summary"]); !strings.Contains(summary, "stdout 逐条输出扁平 NDJSON") || !strings.Contains(summary, "--dry-run 计划写入 stderr") {
			t.Fatalf("schema compact=%v is missing the stream output contract: %q", compact, summary)
		}
	}

	listen := []string{"--token", "fixture-token", "--client-id", "fixture-client", "event", "+listen-yida", "--personal-event-base-url", server.URL}
	const listenerTimeout = 20 * time.Second
	stdout, stderr := run(t, 0, listenerTimeout, slices.Concat(listen, []string{"--dry-run"})...)
	if stdout != "" || strings.Contains(stderr, "[event] ready") || strings.Count(stderr, "subscription[") != len(yidaEventKeysForTest()) {
		t.Fatalf("dry-run stdout=%q stderr=%q", stdout, stderr)
	}
	stdout, stderr = run(t, apperrors.ExitCodeValidation, listenerTimeout, slices.Concat(listen, []string{"--subscribe-id", "fixture-sub"})...)
	if stdout != "" || !strings.Contains(stderr, "unknown flag: --subscribe-id") || requests.Load() != 0 {
		t.Fatalf("validation stdout=%q stderr=%q; requests=%d, want zero", stdout, stderr, requests.Load())
	}
	stdout, stderr = run(t, apperrors.ExitCodeAPI, listenerTimeout, slices.Concat(listen, []string{"--format", "json", "--duration", "2s"})...)
	var diagnostic map[string]any
	err := json.Unmarshal([]byte(stderr), &diagnostic)
	fields := schemaContractMap(diagnostic)["error"]
	if stdout != "" || err != nil || len(diagnostic) != 1 || fields["category"] != "api" || fields["code"] != float64(apperrors.ExitCodeAPI) ||
		!strings.Contains(schemaString(fields["message"]), "fixture create rejected") || requests.Load() == 0 {
		t.Fatalf("startup failure stdout=%q stderr=%q; requests=%d", stdout, stderr, requests.Load())
	}
}

func TestCrossPlatformCoverageEventListenYidaForwardsSharedOptions(t *testing.T) {
	var got personalConsumeOptions
	testseam.Swap(t, &eventRunPersonalConsume, func(_ *cobra.Command, opts personalConsumeOptions) error {
		got = opts
		return nil
	})
	cmd := newEventListenYidaCommand(&GlobalFlags{Token: "fixture-token", ClientID: "fixture-client"})
	cmd.SetArgs([]string{
		"-f", "compact", "--flatten=false", "--quiet", "--output-dir", "events",
		"--route", "yida_=dir:yida", "--max-events", "2", "--duration", "3s", "--dry-run",
		"--name", "fixture-listener", "--ttl", "1m",
		"--personal-event-base-url", "https://control.invalid/dws", "--stream-ticket-mode", "test-mode",
		"--stream-ticket-url", "https://stream.invalid/ticket", "--stream-source-id", "test-source",
	})
	if err := corecmd.ExecuteForTest(cmd); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got.EventKeys, yidaEventKeysForTest()) ||
		got.Flatten || got.Common.FormatRaw != "compact" || !got.Common.Quiet ||
		got.Common.OutputDir != "events" || !slices.Equal(got.Common.RoutesRaw, []string{"yida_=dir:yida"}) ||
		got.Common.MaxEvents != 2 || got.Common.Duration != 3*time.Second || !got.Common.DryRun {
		t.Fatalf("listener event and output options = %+v", got)
	}
	if got.Name != "fixture-listener" || got.TTL != time.Minute ||
		got.ExplicitToken != "fixture-token" || got.ClientIDOverride != "fixture-client" ||
		got.ControlBaseURL != "https://control.invalid/dws" || got.StreamTicketMode != "test-mode" ||
		got.StreamTicketURL != "https://stream.invalid/ticket" || got.StreamSourceID != "test-source" {
		t.Fatalf("listener subscription and connection options were not forwarded")
	}
}

func TestCrossPlatformCoverageEventListenYidaRunsSharedSubscriptionLifecycle(t *testing.T) {
	keys := yidaEventKeysForTest()
	for _, tc := range []struct {
		name         string
		dryRun       bool
		failAt       int
		interrupt    bool
		rejectCancel bool
	}{
		{name: "dry run makes no network calls", dryRun: true},
		{name: "creates ten and cleans them on exit"},
		{name: "rolls back successful subscriptions on mid-batch failure", failAt: 4},
		{name: "cancel during second create rolls back first subscription", failAt: 2, interrupt: true},
		{name: "failed cancellation preserves only the remaining subscription", failAt: 3, interrupt: true, rejectCancel: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			configDir := t.TempDir()
			t.Setenv("DWS_CONFIG_DIR", configDir)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			identity := personal.Identity{ClientID: "test-client", SourceID: "open", CorpID: "test-corp", UserID: "test-user"}
			testseam.Swap(t, &personalResolveEventIdentity, func(context.Context, string, string, ...personalIdentityOptions) (personal.Identity, error) {
				return identity, nil
			})
			testseam.Swap(t, &personalResolveAuxiliaryAccessToken, func(context.Context, string, string) (string, error) {
				return "fixture-token", nil
			})
			var mu sync.Mutex
			var created, canceled []string
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				defer mu.Unlock()
				if r.Method != http.MethodPost || r.Header.Get("Authorization") != "Bearer fixture-token" {
					t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				var req struct {
					EventKey   string            `json:"eventKey"`
					FilterRule string            `json:"filterRule"`
					ExpiresAt  string            `json:"expiresAt"`
					Ext        map[string]string `json:"ext"`
					SubID      string            `json:"subId"`
				}
				if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
					t.Errorf("decode control-plane request: %v", err)
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				switch r.URL.Path {
				case "/subscription/user":
					created = append(created, req.EventKey)
					if req.FilterRule != "{}" || req.Ext["ruleType"] != "all" || req.Ext["name"] != "fixture-subscription" || req.ExpiresAt == "" {
						t.Errorf("unexpected subscription request: %+v", req)
					}
					if len(created) == tc.failAt {
						if tc.interrupt {
							cancel()
							<-r.Context().Done()
							return
						}
						w.WriteHeader(http.StatusBadRequest)
						fmt.Fprint(w, `{"success":false,"errorCode":"ILLEGAL_PARAMETER","errorMsg":"fixture create rejected"}`)
						return
					}
					fmt.Fprintf(w, `{"success":true,"result":[%q]}`, "sub-"+req.EventKey)
				case "/subscription/cancel":
					canceled = append(canceled, req.SubID)
					if tc.rejectCancel && req.SubID == "sub-"+keys[0] {
						http.Error(w, "fixture cancel rejected", http.StatusServiceUnavailable)
						return
					}
					fmt.Fprint(w, `{"success":true}`)
				default:
					t.Errorf("unexpected request path: %s", r.URL.Path)
					w.WriteHeader(http.StatusNotFound)
				}
			}))
			t.Cleanup(server.Close)

			var runs int
			testseam.Swap(t, &personalConsumeRunMany, func(_ context.Context, cfg consume.Config, specs []consume.ConsumerSpec) error {
				runs++
				if cfg.Format != consume.FormatNDJSON || !cfg.Flatten || cfg.MaxEvents != 1 || cfg.Duration != 2*time.Second {
					t.Errorf("consumer config = %+v", cfg)
				}
				if len(specs) != len(keys) {
					t.Fatalf("consumer count = %d, want %d", len(specs), len(keys))
				}
				for i, spec := range specs {
					if spec.EventKey != keys[i] || spec.SubscribeID != "sub-"+keys[i] {
						t.Errorf("consumer[%d] = %+v", i, spec)
					}
				}
				key := personal.EventYidaFormRecordCreated
				pipeline, err := consume.BuildPipeline(cfg.Format, cfg.OutputDir, cfg.Routes, cfg.Stdout, consume.WithProjector(cfg.Projector))
				if err != nil {
					return err
				}
				defer pipeline.Close()
				data := fmt.Sprintf(`{"eventKey":%q,"payload":{"bizid":"fixture-biz","event_time":1001,"body":`+
					`{"eventId":"fixture-biz","corpId":"fixture-corp","appType":"fixture-app","formUuid":"fixture-form-uuid","formInstId":"fixture-form"}}}`, key)
				return pipeline.Deliver(transport.Event{EventType: key, SubscribeID: "sub-" + key, Data: data})
			})
			cmd := newEventListenYidaCommand()
			args := []string{"--personal-event-base-url", server.URL, "--max-events", "1", "--duration", "2s", "--name", "fixture-subscription", "--ttl", "1m"}
			if tc.dryRun {
				args = append(args, "--dry-run")
			}
			var stdout, stderr bytes.Buffer
			cmd.SetArgs(args)
			cmd.SetOut(&stdout)
			cmd.SetErr(&stderr)
			err := corecmd.ExecuteContextForTest(cmd, ctx)
			mu.Lock()
			defer mu.Unlock()
			if tc.dryRun {
				if err != nil || stdout.Len() != 0 || runs != 0 || len(created) != 0 || len(canceled) != 0 {
					t.Fatalf("dry-run error=%v runs=%d created=%v canceled=%v", err, runs, created, canceled)
				}
				for i, key := range keys {
					want := fmt.Sprintf("subscription[%d]  : event_key=%s rule_type=all rule_param={}", i, key)
					if !strings.Contains(stderr.String(), want) {
						t.Errorf("dry-run missing %s", want)
					}
				}
				return
			}
			wantCreated, wantRuns := keys, 1
			wantCanceled := slices.Clone(keys)
			if tc.failAt != 0 {
				wantCreated, wantRuns = keys[:tc.failAt], 0
				wantCanceled = wantCanceled[:tc.failAt-1]
				if tc.interrupt {
					if !errors.Is(err, context.Canceled) {
						t.Fatalf("canceled startup error = %v", err)
					}
				} else if err == nil || !strings.Contains(err.Error(), "fixture create rejected") {
					t.Fatalf("rollback error = %v", err)
				}
			} else {
				var event map[string]any
				if err != nil || bytes.Count(stdout.Bytes(), []byte{'\n'}) != 1 || json.Unmarshal(stdout.Bytes(), &event) != nil ||
					event["type"] != personal.EventYidaFormRecordCreated || event["form_inst_id"] != "fixture-form" {
					t.Fatalf("successful listener output=%q err=%v", &stdout, err)
				}
			}
			workDir := eventWorkDir(configDir, editionNameOrDefault(), dwsevent.SourceKindPersonalStream, dwsevent.IdentityHash(identity.Key()))
			states, err := personal.LoadRunStates(workDir)
			if err != nil {
				t.Fatal(err)
			}
			if tc.rejectCancel {
				if len(states) != 1 || states[0].SubscribeID != "sub-"+keys[0] || !strings.Contains(stderr.String(), states[0].SubscribeID) {
					t.Fatalf("failed cleanup: retained states=%v stderr=%s", states, stderr.String())
				}
			} else if len(states) != 0 {
				t.Fatalf("unexpected remaining subscriptions: %v", states)
			}
			slices.Reverse(wantCanceled)
			for i, key := range wantCanceled {
				wantCanceled[i] = "sub-" + key
			}
			if runs != wantRuns || !slices.Equal(created, wantCreated) || !slices.Equal(canceled, wantCanceled) {
				t.Fatalf("runs=%d created=%v canceled=%v", runs, created, canceled)
			}
		})
	}
}
