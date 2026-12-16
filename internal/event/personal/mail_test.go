// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0

package personal

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/event/transport"
)

func TestCrossPlatformCoverageBuildRuleParamMailEvent(t *testing.T) {
	for _, tt := range []struct {
		name string
		opts RuleOptions
		want map[string]any
	}{
		{"exact address", RuleOptions{Email: " alias@example.com "}, map[string]any{"email": "alias@example.com"}},
		{"mailbox UID", RuleOptions{EmailUID: " 001 "}, map[string]any{"emailUid": "001"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			rule, params, err := BuildRuleParam(EventMailMessageCreated, tt.opts)
			if err != nil {
				t.Fatalf("BuildRuleParam() error = %v", err)
			}
			if rule != "all" || !reflect.DeepEqual(params, tt.want) {
				t.Fatalf("rule = %q, params = %#v; want all, %#v", rule, params, tt.want)
			}
		})
	}
}

func TestCrossPlatformCoverageBuildRuleParamRejectsInvalidMailFilters(t *testing.T) {
	for _, tt := range []struct {
		name    string
		opts    RuleOptions
		wantErr string
	}{
		{"malformed address", RuleOptions{Email: "invalid"}, "--email requires a single mailbox address"},
		{"display name", RuleOptions{Email: "Alias <alias@example.com>"}, "--email requires a single mailbox address"},
		{"missing filter", RuleOptions{}, "requires exactly one of --email or --email-uid"},
		{"blank UID", RuleOptions{EmailUID: " "}, "requires exactly one of --email or --email-uid"},
		{"both filters", RuleOptions{Email: "alias@example.com", EmailUID: "001"}, "requires exactly one of --email or --email-uid"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			rule, params, err := BuildRuleParam(EventMailMessageCreated, tt.opts)
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) || rule != "" || params != nil {
				t.Fatalf("BuildRuleParam() = %q, %#v, %v; want empty rule and params, error containing %q", rule, params, err, tt.wantErr)
			}
		})
	}
}

func TestCrossPlatformCoverageMailEventOutput(t *testing.T) {
	event := transport.Event{
		EventType:   EventMailMessageCreated,
		SubscribeID: "sub",
		Data: `{
			"payload": {
				"bizid": "delivery",
				"event_time": 123,
				"body": {
					"email": "alias@example.com",
					"emailUid": "001",
					"messageId": "stable-id"
				}
			}
		}`,
	}
	got, err := ProjectOutput(event)
	if err != nil {
		t.Fatal(err)
	}
	want := MailEventOutput{
		Type:        EventMailMessageCreated,
		SubscribeID: "sub",
		BizID:       "delivery",
		EventTime:   123,
		Email:       "alias@example.com",
		EmailUID:    "001",
		MessageID:   "stable-id",
	}
	if got != want {
		t.Fatalf("mail output = %#v, want %#v", got, want)
	}
}

func TestCrossPlatformCoverageMailEventMissingEmailUID(t *testing.T) {
	event := transport.Event{
		EventType: EventMailMessageCreated,
		Data: `{
			"payload": {
				"bizid": "delivery",
				"event_time": 123,
				"body": {"email": "alias@example.com", "messageId": "stable-id"}
			}
		}`,
	}
	if _, err := ProjectOutput(event); err == nil {
		t.Fatal("accepted mail event without emailUid")
	}
}

func TestCrossPlatformCoverageMailEventInvalidEmailUIDType(t *testing.T) {
	event := transport.Event{
		EventType:   EventMailMessageCreated,
		EventID:     "event",
		SubscribeID: "sub",
		Data: `{
			"payload": {
				"bizid": "delivery",
				"event_time": 123,
				"body": {"email": "alias@example.com", "emailUid": 123, "messageId": "stable-id"}
			}
		}`,
	}
	got, err := ProjectOutput(event)
	var decodeErr *json.UnmarshalTypeError
	if !errors.As(err, &decodeErr) || decodeErr.Field != "body.emailUid" {
		t.Fatalf("ProjectOutput error = %v, want a JSON type error for body.emailUid", err)
	}
	want := baseEventOutput{
		Type:        EventMailMessageCreated,
		EventID:     "event",
		SubscribeID: "sub",
	}
	if got != want {
		t.Fatalf("ProjectOutput = %#v, want only the base event fields %#v", got, want)
	}
}

func TestCrossPlatformCoverageMailEventFlattenedSchema(t *testing.T) {
	def, ok := Lookup(EventMailMessageCreated)
	if !ok {
		t.Fatalf("Lookup(%q) failed", EventMailMessageCreated)
	}
	doc := BuildSchemaDocumentForMode(def, true)
	if doc.JQRootPath != "." {
		t.Fatalf("jq_root_path = %q, want .", doc.JQRootPath)
	}
	properties, ok := doc.Schema["properties"].(map[string]any)
	if !ok {
		t.Fatalf("schema.properties = %#v, want object", doc.Schema["properties"])
	}
	for _, name := range []string{"email", "email_uid", "message_id"} {
		property, ok := properties[name].(map[string]any)
		if !ok || property["type"] != "string" {
			t.Errorf("schema.properties.%s = %#v, want a string property", name, properties[name])
		}
	}
}
