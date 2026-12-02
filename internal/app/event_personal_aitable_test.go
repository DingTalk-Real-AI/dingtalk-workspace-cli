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
	"reflect"
	"strings"
	"testing"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/event/consume"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/event/personal"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/event/transport"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/testseam"
)

func TestCrossPlatformCoveragePersonalAITableCommands(t *testing.T) {
	list := newEventListCommand()
	var out bytes.Buffer
	list.SetOut(&out)
	list.SetArgs([]string{"--category", "aitable"})
	if err := corecmd.ExecuteForTest(list); err != nil {
		t.Fatal(err)
	}
	for _, def := range personal.Catalog("aitable", true, false) {
		if !strings.Contains(out.String(), def.EventKey) {
			t.Fatal("missing key", def.EventKey)
		}
		for _, flatten := range []bool{false, true} {
			cmd := newEventSchemaCommand()
			var schema bytes.Buffer
			cmd.SetOut(&schema)
			args := []string{def.EventKey}
			if flatten {
				args = append(args, "--flatten")
			}
			cmd.SetArgs(args)
			if err := corecmd.ExecuteForTest(cmd); err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(schema.String(), "notable_dws_notice") || !strings.Contains(schema.String(), "projection_error") {
				t.Fatal(schema.String())
			}
			if strings.Contains(def.EventKey, "_dashboard_") {
				if strings.Contains(schema.String(), "snapshotScope") {
					t.Fatal("dashboard claimed unimplemented snapshot contract")
				}
			} else if !strings.Contains(schema.String(), "snapshotScope") {
				t.Fatal("lost public draft contract")
			}
		}
		if err := validatePersonalBusinessEventOptions(def.EventKey, personalConsumeOptions{}); err != nil {
			t.Fatal(err)
		}
		for _, opts := range []personalConsumeOptions{{UserID: "u"}, {OpenDingTalkID: "o"}, {GroupID: "g"}, {QueryCSV: "q"}, {FilterJSON: `{}`}, {RoleTypes: []string{"creator"}}} {
			if err := validatePersonalBusinessEventOptions(def.EventKey, opts); err == nil || !strings.Contains(err.Error(), "aitable event") {
				t.Fatalf("options %#v: %v", opts, err)
			}
		}
	}
	if strings.Contains(out.String(), "content_changed") || strings.Contains(out.String(), personal.EventMinutesTaskCreated) {
		t.Fatal("unrelated event in category")
	}
}

func TestCrossPlatformCoveragePersonalAITableMultiLifecycle(t *testing.T) {
	keys := []string{personal.EventAITableRecordCreated, personal.EventAITableRecordUpdated, personal.EventAITableRecordDeleted}
	for _, failSecond := range []bool{false, true} {
		t.Run(map[bool]string{false: "cleanup", true: "rollback"}[failSecond], func(t *testing.T) {
			t.Cleanup(installPersonalManySeams(t))
			t.Setenv("DWS_CONFIG_DIR", t.TempDir())
			identity := personal.Identity{AccessToken: "test-token", CorpID: "test-corp", UserID: "test-user", ClientID: "test-client", SourceID: "open"}
			testseam.Swap(t, &personalResolveEventIdentity, func(_ context.Context, _ string, _ string, _ ...personalIdentityOptions) (personal.Identity, error) {
				return identity, nil
			})
			var created, deleted []string
			checked := false
			testseam.Swap(t, &personalAITableCapabilityCheck, func(_ context.Context, got personal.Identity, baseID string) error {
				if got != identity || baseID != "baseExample" || len(created) != 0 {
					t.Fatal("preflight must use listener identity before any create")
				}
				checked = true
				return nil
			})
			retryable := false
			failure := &personal.APIError{Code: personal.ErrorCodeEventNotAvailable, Message: "event not available for current user", Retryable: &retryable}
			testseam.Swap(t, &personalEnsureSubscription, func(_ context.Context, _ *personal.Client, got personal.Identity, opts personalConsumeOptions) (*personal.Subscription, string, string, error) {
				if got != identity || !checked {
					t.Fatal("identity changed")
				}
				if failSecond && len(created) == 1 {
					return nil, "", "", failure
				}
				created = append(created, opts.EventKey)
				return &personal.Subscription{SubscribeID: "returned-" + opts.EventKey}, opts.EventKey, "all", nil
			})
			testseam.Swap(t, &personalUpsertRunState, func(string, personal.RunState) error { return nil })
			testseam.Swap(t, &personalRemoveRunStates, func(string, []string) error { return nil })
			testseam.Swap(t, &personalDeleteSubscription, func(_ *personal.Client, _ context.Context, id string) error {
				deleted = append(deleted, id)
				return nil
			})
			testseam.Swap(t, &personalValidateConsumeConfig, func(consume.Config) error { return nil })
			consumed := false
			testseam.Swap(t, &personalConsumeRunMany, func(_ context.Context, cfg consume.Config, specs []consume.ConsumerSpec) error {
				consumed = true
				if len(specs) != len(keys) || len(created) != len(keys) || !cfg.Flatten || cfg.Projector == nil {
					t.Fatal("consumed before all subscriptions ready")
				}
				for i, spec := range specs {
					if spec.EventKey != keys[i] || spec.SubscribeID != "returned-"+keys[i] {
						t.Fatal(spec)
					}
				}
				return nil
			})
			err := runPersonalEventConsume(newPersonalCoverageCommand(), personalConsumeOptions{EventKeys: keys, Flatten: true, PreflightBaseID: "baseExample"})
			if failSecond {
				if !errors.Is(err, failure) || consumed {
					t.Fatalf("rollback err=%v consumed=%v", err, consumed)
				}
				var classified *apperrors.Error
				if !errors.As(err, &classified) || classified.ExitCode() != 3 || classified.Retryable || classified.ServerDiag.ServerErrorCode != personal.ErrorCodeEventNotAvailable {
					t.Fatal("control-plane denial diverged from shared event handling")
				}
			} else if err != nil || !consumed {
				t.Fatalf("consume err=%v", err)
			}
			want := make([]string, len(created))
			for i, key := range created {
				want[len(created)-1-i] = "returned-" + key
			}
			if !reflect.DeepEqual(deleted, want) {
				t.Fatalf("deleted=%v want=%v", deleted, want)
			}
		})
	}
}

func TestCrossPlatformCoveragePersonalAITableReusedSubscription(t *testing.T) {
	t.Cleanup(installPersonalManySeams(t))
	t.Setenv("DWS_CONFIG_DIR", t.TempDir())
	identity := personal.Identity{AccessToken: "test-token", CorpID: "test-corp", UserID: "test-user", ClientID: "test-client", SourceID: "open"}
	testseam.Swap(t, &personalAITableCapabilityCheck, func(_ context.Context, got personal.Identity, baseID string) error {
		if got != identity || baseID != "baseExample" {
			t.Fatal("reuse preflight identity changed")
		}
		return nil
	})
	testseam.Swap(t, &personalResolveEventIdentity, func(context.Context, string, string, ...personalIdentityOptions) (personal.Identity, error) {
		return identity, nil
	})
	testseam.Swap(t, &personalEnsureSubscription, func(_ context.Context, _ *personal.Client, got personal.Identity, opts personalConsumeOptions) (*personal.Subscription, string, string, error) {
		if got != identity || opts.SubscribeID != "existing-subscription" {
			t.Fatal("reuse identity changed")
		}
		return &personal.Subscription{SubscribeID: "existing-subscription"}, personal.EventAITableFieldUpdated, "all", nil
	})
	testseam.Swap(t, &personalValidateConsumeConfig, func(consume.Config) error { return nil })
	testseam.Swap(t, &personalUpsertRunState, func(string, personal.RunState) error { return nil })
	testseam.Swap(t, &personalDeleteSubscription, func(*personal.Client, context.Context, string) error {
		t.Fatal("deleted reused subscription")
		return nil
	})
	consumed := false
	testseam.Swap(t, &personalConsumeRun, func(_ context.Context, cfg consume.Config) error {
		consumed = true
		if cfg.EventKey != personal.EventAITableFieldUpdated || cfg.ReadySubscribeID != "existing-subscription" || cfg.Projector == nil {
			t.Fatal(cfg)
		}
		return nil
	})
	if err := runPersonalEventConsume(newPersonalCoverageCommand(), personalConsumeOptions{EventKey: personal.EventAITableFieldUpdated, SubscribeID: "existing-subscription", Flatten: true, PreflightBaseID: "baseExample"}); err != nil {
		t.Fatal(err)
	}
	if !consumed {
		t.Fatal("reuse did not reach consumer")
	}
}

func TestCrossPlatformCoveragePersonalAITableNDJSONFailure(t *testing.T) {
	for _, flatten := range []bool{false, true} {
		var warnings bytes.Buffer
		formatter, err := consume.NewFormatter(consume.FormatNDJSON, consume.WithProjector(personalEventProjector(false, flatten)), consume.WithProjectionWarnings(&warnings))
		if err != nil {
			t.Fatal(err)
		}
		for i := 0; i < 2; i++ {
			line, err := formatter.Render(transport.Event{EventType: personal.EventAITableRecordUpdated, EventID: "event-example", Data: "PRIVATE_BODY_CANARY"})
			if err != nil {
				t.Fatal(err)
			}
			var result map[string]any
			if err := json.Unmarshal(line, &result); err != nil {
				t.Fatal(err)
			}
			if result["projection_error"] != "invalid_event_data" || len(result) != 5 || bytes.Count(line, []byte("\n")) != 1 {
				t.Fatalf("unsafe NDJSON: %s", line)
			}
			if bytes.Contains(line, []byte("PRIVATE_BODY_CANARY")) {
				t.Fatal("raw fallback leaked")
			}
		}
		if strings.Count(warnings.String(), "WARN:") != 1 || strings.Contains(warnings.String(), "PRIVATE_BODY_CANARY") {
			t.Fatal("unsafe or repeated lifecycle warning")
		}
	}
}

func TestCrossPlatformCoveragePersonalAITableAfterNDJSON(t *testing.T) {
	for _, def := range personal.Catalog("aitable", true, false) {
		parts := strings.Split(def.EventKey, "_")
		object, action := parts[2], parts[3]
		metaKey := object
		if object == "table" {
			metaKey = "sheet"
		}
		detail := map[string]any{
			"objectId": "object-example", "sheetId": "sheet-example",
			"fieldValues": map[string]any{"status": "已完成"},
			metaKey:       map[string]any{"name": "更新后的名称"},
			"updater":     "PRIVATE_AUDIT_CANARY",
		}
		raw, err := json.Marshal(map[string]any{
			"eventId": "event-example", "eventKey": def.EventKey,
			"occurredAtMs": 1795080000123, "subId": "sub-example",
			"payload": map[string]any{"bizid": "biz-example", "event_time": 1795080000123,
				"body": map[string]any{"baseId": "publicBaseExample", "eventType": def.EventKey, "body": detail}},
		})
		if err != nil {
			t.Fatal(err)
		}
		for _, flatten := range []bool{false, true} {
			var warnings bytes.Buffer
			formatter, err := consume.NewFormatter(consume.FormatNDJSON, consume.WithProjector(personalEventProjector(false, flatten)), consume.WithProjectionWarnings(&warnings))
			if err != nil {
				t.Fatal(err)
			}
			line, err := formatter.Render(transport.Event{EventType: def.EventKey, EventID: "event-example", Data: string(raw)})
			if err != nil || warnings.Len() != 0 || bytes.Count(line, []byte("\n")) != 1 {
				t.Fatalf("invalid NDJSON %s: %s %v %s", def.EventKey, line, err, warnings.String())
			}
			var fields map[string]any
			if err := json.Unmarshal(line, &fields); err != nil {
				t.Fatal(err)
			}
			notice := fields["notification"]
			if !flatten {
				var decoded map[string]any
				if err := json.Unmarshal([]byte(fields["data"].(string)), &decoded); err != nil {
					t.Fatal(err)
				}
				notice = decoded["payload"].(map[string]any)["body"]
			}
			n := notice.(map[string]any)
			if n["object_id"] != "object-example" || n["base_id"] != "publicBaseExample" || n["document_id"] != nil || n["before"] != nil || bytes.Contains(line, []byte("PRIVATE_AUDIT_CANARY")) {
				t.Fatal("lost identity or leaked old/audit fields", string(line))
			}
			if action == "deleted" {
				if n["after"] != nil || n["value_format"] != nil || bytes.Contains(line, []byte("更新后的名称")) || bytes.Contains(line, []byte("已完成")) {
					t.Fatal("delete retained values", string(line))
				}
			} else {
				after := n["after"].(map[string]any)
				if object == "record" {
					if after["fieldValues"].(map[string]any)["status"] != "已完成" {
						t.Fatal("missing record after value")
					}
				} else if after["name"] != "更新后的名称" {
					t.Fatal("missing metadata after value")
				}
			}
		}
	}
}
