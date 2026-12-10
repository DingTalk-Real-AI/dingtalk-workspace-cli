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
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	dwsevent "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/event"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/event/bus"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/event/consume"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/event/personal"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/event/source"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/testseam"
)

func TestCrossPlatformCoveragePersonalBatchCleanupContinuesAfterTimeout(t *testing.T) {
	const slowID, healthyID = "slow-sub", "healthy-sub"
	workDir := t.TempDir()
	for _, id := range []string{slowID, healthyID} {
		if err := personal.UpsertRunState(workDir, personal.RunState{SubscribeID: id}); err != nil {
			t.Fatal(err)
		}
	}

	var received atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload struct {
			SubID string `json:"subId"`
		}
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil || r.Method != http.MethodPost || r.URL.Path != "/subscription/cancel" || payload.SubID != healthyID {
			t.Errorf("unexpected unsubscribe request: %s %s subId=%q, decode error=%v", r.Method, r.URL.Path, payload.SubID, err)
			http.Error(w, "unexpected unsubscribe request", http.StatusBadRequest)
			return
		}
		received.Add(1)
		io.WriteString(w, `{"success":true}`)
	}))
	t.Cleanup(server.Close)

	var stderr bytes.Buffer
	var firstErr error
	synctest.Test(t, func(t *testing.T) {
		client := personal.NewClient(server.URL, personal.Identity{AccessToken: "fixture-token"})
		// Drive the first timeout from the cleanup context, without waiting in real time.
		client.HTTPClient.Timeout = 0
		transport := &http.Transport{DisableKeepAlives: true}
		client.HTTPClient.Transport = personalRoundTripFunc(func(r *http.Request) (*http.Response, error) {
			if firstErr != nil {
				return transport.RoundTrip(r)
			}
			if _, ok := r.Context().Deadline(); !ok {
				t.Error("first unsubscribe request has no deadline")
				return nil, context.Canceled
			}
			<-r.Context().Done()
			firstErr = r.Context().Err()
			return nil, firstErr
		})
		cmd := newPersonalCoverageCommand()
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		cmd.SetContext(ctx)
		cmd.SetErr(&stderr)
		cleanupPersonalSubscriptions(cmd, client, workDir, []string{healthyID, slowID})
	})

	if !errors.Is(firstErr, context.DeadlineExceeded) || received.Load() != 1 {
		t.Fatalf("first unsubscribe error=%v, healthy requests=%d, stderr=%s", firstErr, received.Load(), &stderr)
	}
	states, err := personal.LoadRunStates(workDir)
	if err != nil || len(states) != 1 || states[0].SubscribeID != slowID {
		t.Fatalf("run states = %+v, error=%v, want only %s", states, err, slowID)
	}
	if !strings.Contains(stderr.String(), "WARN: failed to clean personal subscription "+slowID) {
		t.Fatalf("timed-out subscription is missing from stderr: %s", &stderr)
	}
}

func TestCrossPlatformCoveragePersonalConsumeSingleCleanup(t *testing.T) {
	const subID = "test-sub"
	const eventKey = personal.EventYidaApprovalTaskCreated
	for _, tc := range []struct {
		name        string
		borrow      bool
		ephemeral   bool
		deleteFails bool
	}{
		{name: "interrupted listener unsubscribes with a fresh context"},
		{name: "failed unsubscribe retains a new subscription", deleteFails: true},
		{name: "failed unsubscribe retains an explicit ephemeral subscription", borrow: true, ephemeral: true, deleteFails: true},
		{name: "borrowed subscription is kept", borrow: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			configDir := t.TempDir()
			t.Setenv("DWS_CONFIG_DIR", configDir)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			identity := personal.Identity{ClientID: "test-client", SourceID: "open", CorpID: "test-corp", UserID: "test-user"}
			testseam.Swap(t, &personalResolveEventIdentity, func(context.Context, string, string, ...personalIdentityOptions) (personal.Identity, error) {
				return identity, nil
			})
			testseam.Swap(t, &personalResolveAuxiliaryAccessToken, func(context.Context, string, string) (string, error) {
				return "fixture-token", nil
			})
			testseam.Swap(t, &personalConsumeRun, func(context.Context, consume.Config) error {
				cancel()
				return nil
			})
			var deletes atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.Method + " " + r.URL.Path {
				case "POST /subscription/user":
					fmt.Fprintf(w, `{"success":true,"result":[%q]}`, subID)
				case "GET /event/sublist":
					if !tc.borrow {
						t.Error("creating a subscription unexpectedly looked up existing subscriptions")
						http.NotFound(w, r)
						return
					}
					fmt.Fprintf(w, `{"success":true,"result":{"items":[{"subId":%q,"eventKey":%q}]}}`, subID, eventKey)
				case "POST /subscription/cancel":
					var payload struct {
						SubID string `json:"subId"`
					}
					if err := json.NewDecoder(r.Body).Decode(&payload); err != nil || payload.SubID != subID {
						t.Errorf("unsubscribe target = %q, error = %v", payload.SubID, err)
						http.Error(w, "invalid unsubscribe target", http.StatusBadRequest)
						return
					}
					deletes.Add(1)
					if tc.deleteFails {
						http.Error(w, "fixture cancel rejected", http.StatusServiceUnavailable)
						return
					}
					io.WriteString(w, `{"success":true}`)
				default:
					http.NotFound(w, r)
				}
			}))
			t.Cleanup(server.Close)

			args := []string{eventKey, "--personal-event-base-url", server.URL}
			if tc.borrow {
				args = append(args, "--subscribe-id", subID)
			}
			if tc.ephemeral {
				args = append(args, "--ephemeral")
			}
			cmd := newEventConsumeCommand()
			var stderr bytes.Buffer
			cmd.SetArgs(args)
			cmd.SetOut(io.Discard)
			cmd.SetErr(&stderr)
			if err := corecmd.ExecuteContextForTest(cmd, ctx); err != nil {
				t.Fatal(err)
			}
			workDir := eventWorkDir(configDir, editionNameOrDefault(), dwsevent.SourceKindPersonalStream, dwsevent.IdentityHash(identity.Key()))
			states, err := personal.LoadRunStates(workDir)
			if err != nil {
				t.Fatal(err)
			}
			wantDeletes := int32(1)
			if tc.borrow && !tc.ephemeral {
				wantDeletes = 0
			}
			if deletes.Load() != wantDeletes {
				t.Fatalf("unsubscribe requests = %d, want %d", deletes.Load(), wantDeletes)
			}
			if tc.deleteFails || wantDeletes == 0 {
				if len(states) != 1 || states[0].SubscribeID != subID {
					t.Fatalf("retained subscription state = %+v, want %s", states, subID)
				}
			} else if len(states) != 0 {
				t.Fatalf("unexpected retained subscription state = %+v", states)
			}
			if warned := strings.Contains(stderr.String(), "WARN: failed to clean personal subscription "+subID); warned != tc.deleteFails {
				t.Fatalf("cleanup warning present=%t, want %t: %s", warned, tc.deleteFails, stderr.String())
			}
		})
	}
}

func TestPersonalConsumeCleanupOwnershipRuntimeMatrix(t *testing.T) {
	runErr := errors.New("runtime failed")
	for _, foreground := range []bool{false, true} {
		for _, selfCreated := range []bool{false, true} {
			for _, ephemeral := range []bool{false, true} {
				for _, failRuntime := range []bool{false, true} {
					name := strings.Join([]string{
						map[bool]string{false: "background", true: "foreground"}[foreground],
						map[bool]string{false: "reused", true: "self-created"}[selfCreated],
						map[bool]string{false: "persistent", true: "ephemeral"}[ephemeral],
						map[bool]string{false: "success", true: "error"}[failRuntime],
					}, "/")
					t.Run(name, func(t *testing.T) {
						restore := installPersonalManySeams(t)
						t.Cleanup(restore)
						t.Setenv("DWS_CONFIG_DIR", t.TempDir())

						oldNewSource := personalNewStreamSource
						oldBusRun := personalBusRun
						oldConsumeRun := personalConsumeRun
						t.Cleanup(func() {
							personalNewStreamSource = oldNewSource
							personalBusRun = oldBusRun
							personalConsumeRun = oldConsumeRun
						})

						personalResolveEventIdentity = func(context.Context, string, string, ...personalIdentityOptions) (personal.Identity, error) {
							return personal.Identity{
								AccessToken:  "token",
								ClientID:     "client",
								SourceID:     "open",
								LocalSubject: "subject",
							}, nil
						}
						personalEnsureSubscription = func(
							context.Context,
							*personal.Client,
							personal.Identity,
							personalConsumeOptions,
						) (*personal.Subscription, string, string, error) {
							return &personal.Subscription{SubscribeID: "sub-one"}, personal.EventMention, "at", nil
						}
						personalValidateConsumeConfig = func(consume.Config) error { return nil }
						personalValidateNoOutputConflict = func(consume.Config, string) error { return nil }
						personalUpsertRunState = func(string, personal.RunState) error { return nil }

						deleteCalls := 0
						removeCalls := 0
						personalDeleteSubscription = func(*personal.Client, context.Context, string) error {
							deleteCalls++
							return nil
						}
						personalRemoveRunStates = func(string, []string) error {
							removeCalls++
							return nil
						}

						personalNewStreamSource = func(context.Context, personalStreamSourceOptions) (*source.PersonalSource, error) {
							return nil, nil
						}
						personalBusRun = func(context.Context, bus.Config) error {
							if failRuntime {
								return runErr
							}
							return nil
						}
						personalConsumeRun = func(context.Context, consume.Config) error {
							if failRuntime {
								return runErr
							}
							return nil
						}

						opts := personalConsumeOptions{
							EventKey:       personal.EventMention,
							Ephemeral:      ephemeral,
							ControlBaseURL: "https://mcp.example.test/dws",
							Common: commonConsumeOptions{
								Foreground: foreground,
							},
						}
						if !selfCreated {
							opts.SubscribeID = "sub-one"
						}

						err := runPersonalEventConsumeSingle(newPersonalCoverageCommand(), opts)
						if failRuntime {
							if !errors.Is(err, runErr) {
								t.Fatalf("runtime error = %v, want %v", err, runErr)
							}
						} else if err != nil {
							t.Fatalf("consume error = %v", err)
						}

						wantCleanup := 0
						if selfCreated || ephemeral {
							wantCleanup = 1
						}
						if deleteCalls != wantCleanup || removeCalls != wantCleanup {
							t.Fatalf(
								"cleanup delete/remove = %d/%d, want %d/%d",
								deleteCalls,
								removeCalls,
								wantCleanup,
								wantCleanup,
							)
						}
					})
				}
			}
		}
	}
}

func TestPersonalConsumeCleanupOwnershipOnRunStateFailure(t *testing.T) {
	stateErr := errors.New("save state failed")
	for _, test := range []struct {
		name        string
		selfCreated bool
		ephemeral   bool
		wantCleanup int
	}{
		{name: "self-created", selfCreated: true, wantCleanup: 1},
		{name: "reused persistent", wantCleanup: 0},
		{name: "reused ephemeral", ephemeral: true, wantCleanup: 1},
	} {
		t.Run(test.name, func(t *testing.T) {
			restore := installPersonalManySeams(t)
			t.Cleanup(restore)
			t.Setenv("DWS_CONFIG_DIR", t.TempDir())

			personalResolveEventIdentity = func(context.Context, string, string, ...personalIdentityOptions) (personal.Identity, error) {
				return personal.Identity{AccessToken: "token", ClientID: "client", SourceID: "open"}, nil
			}
			personalEnsureSubscription = func(
				context.Context,
				*personal.Client,
				personal.Identity,
				personalConsumeOptions,
			) (*personal.Subscription, string, string, error) {
				return &personal.Subscription{SubscribeID: "sub-one"}, personal.EventMention, "at", nil
			}
			personalValidateConsumeConfig = func(consume.Config) error { return nil }
			personalUpsertRunState = func(string, personal.RunState) error { return stateErr }
			deleteCalls := 0
			removeCalls := 0
			personalDeleteSubscription = func(*personal.Client, context.Context, string) error {
				deleteCalls++
				return nil
			}
			personalRemoveRunStates = func(string, []string) error {
				removeCalls++
				return nil
			}

			opts := personalConsumeOptions{
				EventKey:       personal.EventMention,
				Ephemeral:      test.ephemeral,
				ControlBaseURL: "https://mcp.example.test/dws",
			}
			if !test.selfCreated {
				opts.SubscribeID = "sub-one"
			}
			if err := runPersonalEventConsumeSingle(newPersonalCoverageCommand(), opts); !errors.Is(err, stateErr) {
				t.Fatalf("state error = %v, want %v", err, stateErr)
			}
			if deleteCalls != test.wantCleanup || removeCalls != test.wantCleanup {
				t.Fatalf(
					"cleanup delete/remove = %d/%d, want %d/%d",
					deleteCalls,
					removeCalls,
					test.wantCleanup,
					test.wantCleanup,
				)
			}
		})
	}
}

func TestPersonalReusedSubscriptionEventKeyResolution(t *testing.T) {
	oldGet := personalGetSubscription
	t.Cleanup(func() { personalGetSubscription = oldGet })

	for _, test := range []struct {
		name      string
		requested string
		actual    string
		wantKey   string
		wantErr   bool
	}{
		{
			name:      "matching key uses actual",
			requested: personal.EventMention,
			actual:    personal.EventMention,
			wantKey:   personal.EventMention,
		},
		{
			name:    "implicit key uses actual",
			actual:  personal.EventOAApprovalTaskCreated,
			wantKey: personal.EventOAApprovalTaskCreated,
		},
		{
			name:      "missing actual falls back to requested",
			requested: personal.EventOAApprovalTaskCreated,
			wantKey:   personal.EventOAApprovalTaskCreated,
		},
		{
			name:      "requested IM mismatches actual OA",
			requested: personal.EventMention,
			actual:    personal.EventOAApprovalTaskCreated,
			wantErr:   true,
		},
		{
			name:      "requested OA mismatches actual IM",
			requested: personal.EventOAApprovalTaskCreated,
			actual:    personal.EventMention,
			wantErr:   true,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			personalGetSubscription = func(*personal.Client, context.Context, string) (*personal.Subscription, error) {
				return &personal.Subscription{
					SubscribeID: "sub-one",
					EventKey:    test.actual,
				}, nil
			}
			_, eventKey, _, err := ensurePersonalSubscription(
				context.Background(),
				nil,
				personal.Identity{},
				personalConsumeOptions{SubscribeID: "sub-one", EventKey: test.requested},
			)
			if test.wantErr {
				if err == nil || !strings.Contains(err.Error(), "does not match reused subscription") {
					t.Fatalf("mismatch error = %v", err)
				}
				if !strings.Contains(err.Error(), test.requested) || !strings.Contains(err.Error(), test.actual) {
					t.Fatalf("mismatch error does not identify both keys: %v", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("resolve reused subscription: %v", err)
			}
			if eventKey != test.wantKey {
				t.Fatalf("resolved event key = %q, want %q", eventKey, test.wantKey)
			}
		})
	}
}

func TestPersonalReusedSubscriptionMismatchStopsDryRunAndRuntime(t *testing.T) {
	for _, mode := range []struct {
		name       string
		dryRun     bool
		foreground bool
	}{
		{name: "dry-run", dryRun: true},
		{name: "background"},
		{name: "foreground", foreground: true},
	} {
		t.Run(mode.name, func(t *testing.T) {
			restore := installPersonalManySeams(t)
			t.Cleanup(restore)
			t.Setenv("DWS_CONFIG_DIR", t.TempDir())

			oldGet := personalGetSubscription
			oldNewSource := personalNewStreamSource
			oldBusRun := personalBusRun
			oldConsumeRun := personalConsumeRun
			t.Cleanup(func() {
				personalGetSubscription = oldGet
				personalNewStreamSource = oldNewSource
				personalBusRun = oldBusRun
				personalConsumeRun = oldConsumeRun
			})

			personalResolveEventIdentity = func(context.Context, string, string, ...personalIdentityOptions) (personal.Identity, error) {
				return personal.Identity{AccessToken: "token", ClientID: "client", SourceID: "open"}, nil
			}
			personalEnsureSubscription = ensurePersonalSubscription
			personalGetSubscription = func(*personal.Client, context.Context, string) (*personal.Subscription, error) {
				return &personal.Subscription{
					SubscribeID: "sub-one",
					EventKey:    personal.EventOAApprovalTaskCreated,
					RuleType:    "all",
				}, nil
			}
			personalValidateConsumeConfig = func(consume.Config) error { return nil }
			personalValidateNoOutputConflict = func(consume.Config, string) error { return nil }

			upsertCalls := 0
			consumeCalls := 0
			busCalls := 0
			personalUpsertRunState = func(string, personal.RunState) error {
				upsertCalls++
				return nil
			}
			personalNewStreamSource = func(context.Context, personalStreamSourceOptions) (*source.PersonalSource, error) {
				return nil, nil
			}
			personalBusRun = func(context.Context, bus.Config) error {
				busCalls++
				return nil
			}
			personalConsumeRun = func(context.Context, consume.Config) error {
				consumeCalls++
				return nil
			}

			err := runPersonalEventConsumeSingle(newPersonalCoverageCommand(), personalConsumeOptions{
				EventKey:       personal.EventMention,
				SubscribeID:    "sub-one",
				ControlBaseURL: "https://mcp.example.test/dws",
				Common: commonConsumeOptions{
					DryRun:     mode.dryRun,
					Foreground: mode.foreground,
				},
			})
			if err == nil || !strings.Contains(err.Error(), "does not match reused subscription") {
				t.Fatalf("mismatch error = %v", err)
			}
			if upsertCalls != 0 || consumeCalls != 0 || busCalls != 0 {
				t.Fatalf(
					"mismatch reached upsert/consumer/bus = %d/%d/%d",
					upsertCalls,
					consumeCalls,
					busCalls,
				)
			}
		})
	}
}

func TestPersonalReusedSubscriptionUsesActualKeyInDryRunAndRuntime(t *testing.T) {
	for _, dryRun := range []bool{true, false} {
		name := map[bool]string{false: "runtime", true: "dry-run"}[dryRun]
		t.Run(name, func(t *testing.T) {
			restore := installPersonalManySeams(t)
			t.Cleanup(restore)
			t.Setenv("DWS_CONFIG_DIR", t.TempDir())

			oldGet := personalGetSubscription
			oldConsumeRun := personalConsumeRun
			t.Cleanup(func() {
				personalGetSubscription = oldGet
				personalConsumeRun = oldConsumeRun
			})

			personalResolveEventIdentity = func(context.Context, string, string, ...personalIdentityOptions) (personal.Identity, error) {
				return personal.Identity{AccessToken: "token", ClientID: "client", SourceID: "open"}, nil
			}
			personalEnsureSubscription = ensurePersonalSubscription
			personalGetSubscription = func(*personal.Client, context.Context, string) (*personal.Subscription, error) {
				return &personal.Subscription{
					SubscribeID: "sub-oa",
					EventKey:    personal.EventOAApprovalInstanceFinished,
					RuleType:    "all",
				}, nil
			}
			personalValidateConsumeConfig = func(consume.Config) error { return nil }
			personalValidateNoOutputConflict = func(consume.Config, string) error { return nil }
			personalUpsertRunState = func(_ string, state personal.RunState) error {
				if state.EventKey != personal.EventOAApprovalInstanceFinished {
					t.Fatalf("run state event key = %q", state.EventKey)
				}
				return nil
			}

			var got consume.Config
			personalConsumeRun = func(_ context.Context, cfg consume.Config) error {
				got = cfg
				return nil
			}
			if err := runPersonalEventConsumeSingle(newPersonalCoverageCommand(), personalConsumeOptions{
				SubscribeID:    "sub-oa",
				ControlBaseURL: "https://mcp.example.test/dws",
				Common: commonConsumeOptions{
					DryRun: dryRun,
				},
			}); err != nil {
				t.Fatalf("reuse subscription: %v", err)
			}
			if got.EventKey != personal.EventOAApprovalInstanceFinished ||
				len(got.EventTypes) != 1 || got.EventTypes[0] != personal.EventOAApprovalInstanceFinished ||
				got.SubscribeID != "sub-oa" {
				t.Fatalf("consume config = %#v", got)
			}
		})
	}
}

func TestEventConsumeDryRunHelpDescribesReuseLookup(t *testing.T) {
	usage := newEventConsumeCommand().Flags().Lookup("dry-run").Usage
	for _, want := range []string{"不创建订阅", "不连接 bus", "复用 --subscribe-id", "只读查询控制面"} {
		if !strings.Contains(usage, want) {
			t.Fatalf("dry-run help %q missing %q", usage, want)
		}
	}
}
