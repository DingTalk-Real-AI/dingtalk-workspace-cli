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

	dwsevent "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/event"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/event/consume"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/event/personal"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/event/transport"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/helpers"
)

func init() {
	helpers.SetInternalPersonalEventConsumer(consumeInternalPersonalEvent)
}

type lineCallbackWriter struct {
	buf    bytes.Buffer
	onLine func(string)
}

func (w *lineCallbackWriter) Write(p []byte) (int, error) {
	w.buf.Write(p)
	for {
		data := w.buf.Bytes()
		idx := bytes.IndexByte(data, '\n')
		if idx < 0 {
			break
		}
		line := strings.TrimSpace(string(data[:idx]))
		w.buf.Next(idx + 1)
		if line != "" && w.onLine != nil {
			w.onLine(line)
		}
	}
	return len(p), nil
}

// consumeInternalPersonalEvent subscribes to a registered non-public personal
// event key in-process so internal helpers (such as LocalRunner) can receive
// wake-up events without exposing internal events through `dws event consume`.
func consumeInternalPersonalEvent(ctx context.Context, eventKey string, cb helpers.InternalPersonalEventCallbacks) error {
	eventKey = strings.TrimSpace(eventKey)
	def, ok := personalLookupDefinition(eventKey)
	if !ok || def.Public {
		return fmt.Errorf("internal personal event %q is not registered as a non-public event", eventKey)
	}
	ruleType, ruleParam, err := personal.BuildRuleParam(eventKey, personal.RuleOptions{})
	if err != nil {
		return fmt.Errorf("build internal personal event rule: %w", err)
	}
	configDir := defaultConfigDir()
	identity, err := resolvePersonalEventIdentityForToken(ctx, configDir, strings.TrimSpace(cb.SourceID), "", personalIdentityOptions{})
	if err != nil {
		return fmt.Errorf("resolve personal event identity: %w", err)
	}
	identityHash := dwsevent.IdentityHash(identity.Key())
	editionName := editionNameOrDefault()
	workDir := eventWorkDir(configDir, editionName, dwsevent.SourceKindPersonalStream, identityHash)
	ipcEndpoint := defaultIPCEndpoint(workDir, editionName, dwsevent.SourceKindPersonalStream, identityHash)
	spawnProfileSelector := personalBusProfileSelector(configDir, identity)
	spawnArgs := personalBusSpawnArgsForToken(identity, identityHash, "", "", spawnProfileSelector, "")

	client := newPersonalEventControlClient(configDir, personalEventControlBaseURL("", configDir), identity, "")
	// Same-device Runners share one device-scoped sourceId and all-events
	// subscription, while distinct devices use separate sourceIds so each
	// machine receives wake-ups concurrently. A listener owns its IPC
	// connection only; explicit event stop owns deletion of the subscription
	// and its local run state.
	req := personal.CreateSubscriptionRequest{
		EventKey:       eventKey,
		RuleType:       ruleType,
		RuleParam:      ruleParam,
		Delivery:       map[string]any{"mode": "stream"},
		IdempotencyKey: personal.IdempotencyKey(identity, eventKey, ruleType, ruleParam, ""),
	}
	sub, err := personalCreateSubscription(client, ctx, req)
	if err != nil {
		return fmt.Errorf("create internal personal subscription: %w", err)
	}
	if sub == nil || strings.TrimSpace(sub.SubscribeID) == "" {
		return errors.New("internal personal event: server returned empty subscribe_id")
	}
	if err := personalUpsertRunState(workDir, personal.RunState{
		SubscribeID:  sub.SubscribeID,
		EventKey:     eventKey,
		RuleType:     ruleType,
		ClientID:     identity.ClientID,
		SourceID:     identity.SourceID,
		IdentityHash: identityHash,
	}); err != nil {
		return fmt.Errorf("save internal personal run state: %w", err)
	}

	stdout := &lineCallbackWriter{onLine: func(line string) {
		if cb.OnEvent != nil {
			cb.OnEvent(json.RawMessage(line))
		}
	}}
	stderr := &lineCallbackWriter{onLine: func(line string) {
		if strings.HasPrefix(line, "[event] ready") {
			if cb.OnReady != nil {
				cb.OnReady()
			}
			return
		}
		if raw, ok := strings.CutPrefix(line, "[event] transport "); ok && cb.OnTransport != nil {
			var status transport.StatusSource
			if json.Unmarshal([]byte(raw), &status) == nil {
				cb.OnTransport(status)
			}
		}
	}}

	cfg := consume.Config{
		WorkDir:          workDir,
		IPCEndpoint:      ipcEndpoint,
		ClientID:         identity.ClientID,
		SpawnExtraArgs:   spawnArgs,
		EventTypes:       []string{eventKey},
		SubscribeID:      sub.SubscribeID,
		EventKey:         eventKey,
		ReadySubscribeID: sub.SubscribeID,
		Format:           consume.FormatNDJSON,
		Flatten:          true,
		Projector:        personalEventProjectorWithOptions(false, true, false),
		Stdout:           stdout,
		Stderr:           stderr,
	}
	return personalConsumeRun(ctx, cfg)
}
