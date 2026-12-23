// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.

package app

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/event/personal"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/testseam"
	"github.com/santhosh-tekuri/jsonschema/v6"
)

func TestCrossPlatformCoverageEventSendLocal(t *testing.T) {
	setupEventSendTest(t)
	args := []string{"event", "send-local", "--type", "disk_alert", "--type-description", "disk full", "--message", "95%", "--event-id", "alarm-001", "--dry-run", "-f", "json"}
	for _, value := range []string{`{"device":"Mac"}`, "@missing", "-", `{"value":"` + strings.Repeat("a", 33000) + `"}`} {
		_, got, err := executeEventSendTest(t, nil, append(args, "--data", value)...)
		if err != nil || !strings.Contains(got, "user_local_event") || !strings.Contains(got, "alarm-001") || !strings.Contains(got, "/dws/event/send") {
			t.Fatalf("%v %.500s", err, got)
		}
	}
	for _, extra := range [][]string{{"--data", "[]"}, {"--user-id", "other"}, {"--message", " "}, {"--occurred-at", "bad"}, {"--client-secret", "test"}} {
		if _, _, err := executeEventSendTest(t, nil, append(args, extra...)...); err == nil {
			t.Fatalf("unexpected success %v", extra)
		}
	}
}

func TestLocalEventFilter(t *testing.T) {
	for _, raw := range []string{"", "{}", `{"type":"disk_alert"}`} {
		p, err := preparePersonalSubscription(personal.Identity{}, personalConsumeOptions{EventKey: personal.EventLocal, FilterJSON: raw})
		if err != nil {
			t.Fatal(err)
		}
		if p.Request.Filter != nil || p.Request.RuleParam == nil || (strings.Contains(raw, "disk_alert") && p.Request.RuleParam["type"] != "disk_alert") {
			t.Fatalf("%+v", p)
		}
	}
	for _, raw := range []string{`{"type":"a","type":"b"}`, `{"type":1}`, `{"message":"x"}`, `{"type":" "}`, `{}{}`, `[]`} {
		if _, err := localEventRule(raw); err == nil {
			t.Fatal(raw)
		}
	}
}

func TestCrossPlatformCoverageEventSendLocalUserOnly(t *testing.T) {
	setupEventSendTest(t)
	testseam.Swap(t, &eventResolvePersonal, func(context.Context, string, string, ...personalIdentityOptions) (personal.Identity, error) {
		return personal.Identity{ClientID: "client", SourceID: "source"}, nil
	})
	testseam.Swap(t, &personalResolveAuxiliaryAccessToken, func(context.Context, string, string) (string, error) {
		return "user-canary", nil
	})
	calls := 0
	testseam.Swap(t, &http.DefaultTransport, http.RoundTripper(eventRuntimeRoundTripFunc(func(r *http.Request) (*http.Response, error) {
		calls++
		var req personal.LocalRequest
		if r.URL.Path != "/dws/event/send" || r.Header.Get("x-user-access-token") != "user-canary" ||
			json.NewDecoder(r.Body).Decode(&req) != nil || req.EventKey != "user_local_event" || req.EventID == "" ||
			req.Payload["typeDescription"] != "threshold" || req.Payload["data"].(map[string]any)["device"] != "mbp" {
			t.Error("unexpected local event request")
		}
		raw, _ := json.Marshal(map[string]any{"success": true, "result": personal.LocalReceipt{EventID: req.EventID, Status: "ACCEPTED", BizID: "biz-123"}})
		return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(string(raw)))}, nil
	})))
	receipt, out, err := executeEventSendTest(t, strings.NewReader(`{"device":"mbp"}`), "event", "send-local", "--type", "disk_alert", "--type-description", "threshold", "--message", "95%", "--data", "-", "-f", "json")
	if err != nil || calls != 1 || !strings.Contains(out, "biz-123") || strings.Contains(out, "user-canary") {
		t.Fatalf("calls=%d err=%v out=%s", calls, err, out)
	}
	preview, raw, err := executeEventSendTest(t, nil, "event", "send-local", "--type", "disk_alert", "--type-description", "threshold", "--message", "95%", "--data", "@missing", "--dry-run", "-f", "json")
	if err != nil || calls != 1 {
		t.Fatalf("preview: calls=%d err=%v out=%s", calls, err, raw)
	}

	for _, compact := range []bool{false, true} {
		args := []string{"--cli-path", "event send-local"}
		if compact {
			args = append(args, "--compact")
		}
		leaf := executeShortcutSchemaQuery(t, args...)
		result, ok := leaf["result"].(map[string]any)
		if !ok {
			t.Fatalf("compact=%t: missing result contract", compact)
		}
		compiler := jsonschema.NewCompiler()
		compiler.DefaultDraft(jsonschema.Draft2020)
		resource := fmt.Sprintf("https://dws.test/event-send-local-%t.json", compact)
		if err := compiler.AddResource(resource, result["data_schema"]); err != nil {
			t.Fatal(err)
		}
		schema, err := compiler.Compile(resource)
		if err != nil {
			t.Fatal(err)
		}
		for _, data := range []any{receipt["data"], preview["data"]} {
			if err := schema.Validate(data); err != nil {
				t.Fatalf("compact=%t: invalid runtime data: %v", compact, err)
			}
		}
	}
}
