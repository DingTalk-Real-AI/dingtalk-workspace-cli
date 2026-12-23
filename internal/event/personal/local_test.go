// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.

package personal

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/event/transport"
)

func TestSendLocalHTTP(t *testing.T) {
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		var req LocalRequest
		if r.URL.Path != "/dws/event/send" || r.Method != "POST" || r.Header.Get("x-user-access-token") != "user" ||
			json.NewDecoder(r.Body).Decode(&req) != nil || req.EventKey != EventLocal || req.Payload["type"] != "disk_alert" {
			t.Error("bad request")
		}
		if calls == 2 {
			w.WriteHeader(429)
			fmt.Fprint(w, `{"success":false,"errorCode":"RATE_LIMIT","errorMsg":"retry"}`)
			return
		}
		fmt.Fprint(w, `{"success":true,"result":{"eventId":"a","status":"ACCEPTED","bizId":"b"}}`)
	}))
	defer server.Close()
	c := NewClient(server.URL+"/dws", Identity{AccessToken: "user"})
	req := LocalRequest{EventKey: EventLocal, EventID: "a", Payload: map[string]any{"type": "disk_alert", "message": "95%", "typeDescription": "threshold"}}
	receipt, err := c.SendLocal(t.Context(), req)
	if err != nil || receipt.BizID != "b" {
		t.Fatal(receipt, err)
	}
	if _, err = c.SendLocal(t.Context(), req); err == nil || !strings.Contains(err.Error(), "RATE_LIMIT") {
		t.Fatal(err)
	}
	req.EventID = "other"
	if _, err = c.SendLocal(t.Context(), req); err == nil {
		t.Fatal("mismatched receipt accepted")
	}
}

func TestLocalEventProjectionAndWireFilter(t *testing.T) {
	c := NewClient("https://example.invalid", Identity{})
	req := c.buildCreateRequest(CreateSubscriptionRequest{EventKey: EventLocal, RuleParam: map[string]any{"type": "disk"}})
	if req.FilterRule != `{"type":"disk"}` || req.Ext["filter"] != nil {
		t.Fatal(req)
	}
	out, err := ProjectOutput(transport.Event{EventType: EventLocal, Data: `{"eventKey":"user_local_event","payload":{"bizid":"abc","body":{"type":"disk","message":"95%","typeDescription":"threshold"}}}`})
	if err != nil || !strings.Contains(string(out.(AppEventOutput).Payload), "95%") {
		t.Fatal(out, err)
	}
	def, _ := Lookup(EventLocal)
	for _, flat := range []bool{false, true} {
		schema, _ := json.Marshal(BuildSchemaDocumentForMode(def, flat))
		if !strings.Contains(string(schema), `"required":["type","typeDescription","message"]`) {
			t.Fatal(string(schema))
		}
	}
}
