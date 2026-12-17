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

package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/event/consume"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/event/personal"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/event/transport"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/helpers"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/testseam"
)

func TestCrossPlatformCoverageInternalPersonalEventBlockedOnPublicCLI(t *testing.T) {
	schemaCmd := newEventSchemaCommand()
	var out bytes.Buffer
	schemaCmd.SetOut(&out)
	schemaCmd.SetErr(&out)
	schemaCmd.SetArgs([]string{personal.EventXiaodingTaskAvailable})
	if err := schemaCmd.Execute(); err == nil || !strings.Contains(err.Error(), "not publicly available") {
		t.Fatalf("event schema allowed non-public event: err=%v", err)
	}

	consumeCmd := newEventConsumeCommand()
	consumeCmd.SetOut(&out)
	consumeCmd.SetErr(&out)
	consumeCmd.SetArgs([]string{personal.EventXiaodingTaskAvailable, "--dry-run"})
	if err := consumeCmd.Execute(); err == nil || !strings.Contains(err.Error(), "not publicly available") {
		t.Fatalf("event consume allowed non-public event: err=%v", err)
	}
}

func TestCrossPlatformCoverageConsumeInternalPersonalEvent(t *testing.T) {
	t.Run("rejects public or unknown event", func(t *testing.T) {
		if err := consumeInternalPersonalEvent(context.Background(), personal.EventMention, helpers.InternalPersonalEventCallbacks{}); err == nil {
			t.Fatal("expected error for public event")
		}
		if err := consumeInternalPersonalEvent(context.Background(), "unknown_event_key", helpers.InternalPersonalEventCallbacks{}); err == nil {
			t.Fatal("expected error for unknown event")
		}
	})

	t.Run("rule build error", func(t *testing.T) {
		testseam.Swap(t, &personalLookupDefinition, func(eventKey string) (personal.Definition, bool) {
			return personal.Definition{EventKey: eventKey, Public: false}, true
		})
		if err := consumeInternalPersonalEvent(context.Background(), "", helpers.InternalPersonalEventCallbacks{}); err == nil || !strings.Contains(err.Error(), "build internal personal event rule") {
			t.Fatalf("expected rule build error, got %v", err)
		}
	})

	t.Run("identity resolution error", func(t *testing.T) {
		t.Setenv("DWS_CONFIG_DIR", t.TempDir())
		testseam.Swap(t, &personalResolveEventIdentity, func(context.Context, string, string, ...personalIdentityOptions) (personal.Identity, error) {
			return personal.Identity{}, errors.New("not logged in")
		})
		if err := consumeInternalPersonalEvent(context.Background(), personal.EventXiaodingTaskAvailable, helpers.InternalPersonalEventCallbacks{}); err == nil || !strings.Contains(err.Error(), "resolve personal event identity") {
			t.Fatalf("expected identity error, got %v", err)
		}
	})

	t.Run("create subscription failures and empty id", func(t *testing.T) {
		t.Setenv("DWS_CONFIG_DIR", t.TempDir())
		testseam.Swap(t, &personalResolveEventIdentity, func(context.Context, string, string, ...personalIdentityOptions) (personal.Identity, error) {
			return personal.Identity{CorpID: "corp-1", UserID: "user-1", ClientID: "cli-1", SourceID: "src-1"}, nil
		})
		testseam.Swap(t, &personalCreateSubscription, func(*personal.Client, context.Context, personal.CreateSubscriptionRequest) (*personal.Subscription, error) {
			return nil, errors.New("sub boom")
		})
		if err := consumeInternalPersonalEvent(context.Background(), personal.EventXiaodingTaskAvailable, helpers.InternalPersonalEventCallbacks{}); err == nil || !strings.Contains(err.Error(), "create internal personal subscription") {
			t.Fatalf("expected create subscription error, got %v", err)
		}

		testseam.Swap(t, &personalCreateSubscription, func(*personal.Client, context.Context, personal.CreateSubscriptionRequest) (*personal.Subscription, error) {
			return &personal.Subscription{}, nil
		})
		if err := consumeInternalPersonalEvent(context.Background(), personal.EventXiaodingTaskAvailable, helpers.InternalPersonalEventCallbacks{}); err == nil || !strings.Contains(err.Error(), "empty subscribe_id") {
			t.Fatalf("expected empty subscribe_id error, got %v", err)
		}
	})

	t.Run("run state save error", func(t *testing.T) {
		t.Setenv("DWS_CONFIG_DIR", t.TempDir())
		testseam.Swap(t, &personalResolveEventIdentity, func(context.Context, string, string, ...personalIdentityOptions) (personal.Identity, error) {
			return personal.Identity{CorpID: "corp-1", UserID: "user-1", ClientID: "cli-1", SourceID: "src-1"}, nil
		})
		testseam.Swap(t, &personalCreateSubscription, func(*personal.Client, context.Context, personal.CreateSubscriptionRequest) (*personal.Subscription, error) {
			return &personal.Subscription{SubscribeID: "sub-1"}, nil
		})
		deleted := false
		testseam.Swap(t, &personalDeleteSubscription, func(*personal.Client, context.Context, string) error {
			deleted = true
			return nil
		})
		testseam.Swap(t, &personalRemoveRunStates, func(string, []string) error { return nil })
		testseam.Swap(t, &personalUpsertRunState, func(string, personal.RunState) error { return errors.New("disk full") })
		if err := consumeInternalPersonalEvent(context.Background(), personal.EventXiaodingTaskAvailable, helpers.InternalPersonalEventCallbacks{}); err == nil || !strings.Contains(err.Error(), "save internal personal run state") {
			t.Fatalf("expected save run state error, got %v", err)
		}
		if deleted {
			t.Fatal("state write failure canceled the shared subscription")
		}
	})

	t.Run("happy path streams ready transport and event", func(t *testing.T) {
		t.Setenv("DWS_CONFIG_DIR", t.TempDir())
		testseam.Swap(t, &personalResolveEventIdentity, func(context.Context, string, string, ...personalIdentityOptions) (personal.Identity, error) {
			return personal.Identity{CorpID: "corp-1", UserID: "user-1", ClientID: "cli-1", SourceID: "src-1"}, nil
		})
		testseam.Swap(t, &personalCreateSubscription, func(_ *personal.Client, _ context.Context, req personal.CreateSubscriptionRequest) (*personal.Subscription, error) {
			if req.EventKey != personal.EventXiaodingTaskAvailable || req.RuleType != "all" {
				t.Fatalf("unexpected subscription request: %+v", req)
			}
			return &personal.Subscription{SubscribeID: "sub-xd-1"}, nil
		})
		var deletedID string
		testseam.Swap(t, &personalDeleteSubscription, func(_ *personal.Client, _ context.Context, id string) error {
			deletedID = id
			return nil
		})
		var removedIDs []string
		testseam.Swap(t, &personalRemoveRunStates, func(_ string, ids []string) error {
			removedIDs = ids
			return nil
		})
		testseam.Swap(t, &personalUpsertRunState, func(string, personal.RunState) error { return nil })
		testseam.Swap(t, &personalConsumeRun, func(_ context.Context, cfg consume.Config) error {
			if cfg.EventKey != personal.EventXiaodingTaskAvailable || cfg.SubscribeID != "sub-xd-1" || !cfg.Flatten {
				t.Fatalf("unexpected consume config: %+v", cfg)
			}
			_, _ = fmt.Fprintln(cfg.Stderr, "[event] ready event_key=internal_xiaoding_task_available_v1 bus_pid=123")
			statusBytes, _ := json.Marshal(transport.StatusSource{State: "connected", Source: "stream", Observed: true, ReconnectCount: 1})
			_, _ = fmt.Fprintf(cfg.Stderr, "[event] transport %s\n", statusBytes)
			_, _ = fmt.Fprintln(cfg.Stderr, "[event] unrelated line")
			_, _ = cfg.Stdout.Write([]byte(`{"type":"internal_xiaoding_task_available_v1",`))
			_, _ = cfg.Stdout.Write([]byte(`"task_id":"task-9","assignment_id":"asg-9"}` + "\n"))
			return nil
		})

		readyCalled := false
		var gotStatus transport.StatusSource
		var gotEvent json.RawMessage
		err := consumeInternalPersonalEvent(context.Background(), personal.EventXiaodingTaskAvailable, helpers.InternalPersonalEventCallbacks{
			OnReady:     func() { readyCalled = true },
			OnTransport: func(s transport.StatusSource) { gotStatus = s },
			OnEvent:     func(raw json.RawMessage) { gotEvent = append(json.RawMessage(nil), raw...) },
		})
		if err != nil {
			t.Fatalf("consumeInternalPersonalEvent error = %v", err)
		}
		if !readyCalled || gotStatus.State != "connected" || gotStatus.ReconnectCount != 1 {
			t.Fatalf("ready=%v status=%+v", readyCalled, gotStatus)
		}
		if !strings.Contains(string(gotEvent), `"assignment_id":"asg-9"`) {
			t.Fatalf("unexpected event payload: %s", gotEvent)
		}
		if deletedID != "" || len(removedIDs) != 0 {
			t.Fatalf("consumer removed shared subscription: deleted=%q removed=%v", deletedID, removedIDs)
		}
	})
}

func TestCrossPlatformCoverageRunnerSharedSubscription(t *testing.T) {
	t.Setenv("DWS_CONFIG_DIR", t.TempDir())
	id := personal.Identity{CorpID: "corp", UserID: "user", ClientID: "client", SourceID: "source"}
	testseam.Swap(t, &personalResolveEventIdentity, func(context.Context, string, string, ...personalIdentityOptions) (personal.Identity, error) {
		return id, nil
	})
	const sharedID = "server-subscription"
	creates := 0
	testseam.Swap(t, &personalCreateSubscription, func(_ *personal.Client, _ context.Context, req personal.CreateSubscriptionRequest) (*personal.Subscription, error) {
		creates++
		if req.IdempotencyKey != personal.IdempotencyKey(id, req.EventKey, req.RuleType, req.RuleParam, "") {
			t.Fatal("subscription request must be keyed by identity and rule")
		}
		return &personal.Subscription{SubscribeID: sharedID}, nil
	})
	testseam.Swap(t, &personalDeleteSubscription, func(*personal.Client, context.Context, string) error {
		t.Error("consumer exit canceled the shared subscription")
		return nil
	})
	var workDir string
	testseam.Swap(t, &personalConsumeRun, func(ctx context.Context, cfg consume.Config) error {
		if cfg.SubscribeID != sharedID {
			t.Fatalf("listener attached to %q", cfg.SubscribeID)
		}
		if creates == 2 {
			return context.DeadlineExceeded
		}
		workDir = cfg.WorkDir
		if err := consumeInternalPersonalEvent(ctx, cfg.EventKey, helpers.InternalPersonalEventCallbacks{}); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("second listener exit: %v", err)
		}
		fmt.Fprintln(cfg.Stdout, `{"assignment_id":"still-listening"}`)
		return nil
	})
	var event string
	cb := helpers.InternalPersonalEventCallbacks{OnEvent: func(raw json.RawMessage) { event = string(raw) }}
	if err := consumeInternalPersonalEvent(t.Context(), personal.EventXiaodingTaskAvailable, cb); err != nil {
		t.Fatal(err)
	}
	states, err := personal.LoadRunStates(workDir)
	if err != nil || len(states) != 1 || states[0].SubscribeID != sharedID || event != `{"assignment_id":"still-listening"}` {
		t.Fatalf("after detach: states=%v, event=%q, err=%v", states, event, err)
	}
}

func TestCrossPlatformCoverageConsumeInternalPersonalEventSourceIDOverride(t *testing.T) {
	t.Setenv("DWS_CONFIG_DIR", t.TempDir())

	type capturedRun struct {
		overrideArg string
		clientSrc   string
		idemKey     string
		stateSrc    string
		stateHash   string
		workDir     string
		ipcEndpoint string
		spawnSrcArg string
	}

	runWithSource := func(rawSourceID string) capturedRun {
		t.Helper()
		var cap capturedRun
		testseam.Swap(t, &personalResolveEventIdentity, func(_ context.Context, _ string, sourceIDOverride string, _ ...personalIdentityOptions) (personal.Identity, error) {
			cap.overrideArg = sourceIDOverride
			resolved := sourceIDOverride
			if resolved == "" {
				resolved = "open"
			}
			return personal.Identity{CorpID: "corp-1", UserID: "user-1", ClientID: "cli-1", SourceID: resolved}, nil
		})
		testseam.Swap(t, &personalCreateSubscription, func(client *personal.Client, _ context.Context, req personal.CreateSubscriptionRequest) (*personal.Subscription, error) {
			cap.clientSrc = client.Identity.SourceID
			cap.idemKey = req.IdempotencyKey
			return &personal.Subscription{SubscribeID: "sub-" + client.Identity.SourceID}, nil
		})
		testseam.Swap(t, &personalUpsertRunState, func(_ string, st personal.RunState) error {
			cap.stateSrc = st.SourceID
			cap.stateHash = st.IdentityHash
			return nil
		})
		testseam.Swap(t, &personalConsumeRun, func(_ context.Context, cfg consume.Config) error {
			cap.workDir = cfg.WorkDir
			cap.ipcEndpoint = cfg.IPCEndpoint
			for i := 0; i+1 < len(cfg.SpawnExtraArgs); i++ {
				if cfg.SpawnExtraArgs[i] == "--stream-source-id" {
					cap.spawnSrcArg = cfg.SpawnExtraArgs[i+1]
					break
				}
			}
			return nil
		})

		err := consumeInternalPersonalEvent(t.Context(), personal.EventXiaodingTaskAvailable, helpers.InternalPersonalEventCallbacks{
			SourceID: rawSourceID,
		})
		if err != nil {
			t.Fatalf("consumeInternalPersonalEvent(%q) error = %v", rawSourceID, err)
		}
		return cap
	}

	devA1 := runWithSource("  open-lr-aaaaaaaaaaaa  ")
	devA2 := runWithSource("open-lr-aaaaaaaaaaaa")
	devB := runWithSource("open-lr-bbbbbbbbbbbb")
	def := runWithSource("")

	if devA1.overrideArg != "open-lr-aaaaaaaaaaaa" || devA1.clientSrc != "open-lr-aaaaaaaaaaaa" || devA1.stateSrc != "open-lr-aaaaaaaaaaaa" || devA1.spawnSrcArg != "open-lr-aaaaaaaaaaaa" {
		t.Fatalf("device A sourceId not propagated: %+v", devA1)
	}
	if devA1 != devA2 {
		t.Fatalf("same device sourceId should share bus/workdir/subscription: %+v vs %+v", devA1, devA2)
	}
	if devB.clientSrc != "open-lr-bbbbbbbbbbbb" || devB.spawnSrcArg != "open-lr-bbbbbbbbbbbb" {
		t.Fatalf("device B sourceId not propagated: %+v", devB)
	}
	if devB.workDir == devA1.workDir || devB.ipcEndpoint == devA1.ipcEndpoint || devB.stateHash == devA1.stateHash || devB.idemKey == devA1.idemKey {
		t.Fatalf("distinct devices must isolate bus/workdir/idempotency: A=%+v B=%+v", devA1, devB)
	}
	if def.overrideArg != "" || def.clientSrc != "open" || def.spawnSrcArg != "open" {
		t.Fatalf("empty callback SourceID should fall back to default: %+v", def)
	}
}
