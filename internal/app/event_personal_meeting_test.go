// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package app

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"strings"
	"testing"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/event/consume"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/event/personal"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/event/transport"
)

var meetingEventKeys = []string{personal.EventMeetingStarted, personal.EventMeetingMemberJoined, personal.EventMeetingEnded}

func TestPersonalMeetingEventListSchemaAndValidation(t *testing.T) {
	list := newEventListCommand()
	list.SilenceUsage = true
	list.SilenceErrors = true
	var listOut bytes.Buffer
	list.SetOut(&listOut)
	list.SetArgs([]string{"--category", "meeting"})
	if err := list.Execute(); err != nil {
		t.Fatalf("event list --category meeting error = %v", err)
	}
	for _, key := range meetingEventKeys {
		if !strings.Contains(listOut.String(), key) {
			t.Fatalf("meeting event list missing %s:\n%s", key, listOut.String())
		}
	}
	if strings.Contains(listOut.String(), personal.EventMention) || strings.Contains(listOut.String(), personal.EventCalendarEventChanged) {
		t.Fatalf("meeting category list leaked another category:\n%s", listOut.String())
	}

	wantFields := map[string][]string{
		personal.EventMeetingStarted:      {"biz_id", "event_time", "corp_id", "started_time", "projection_error"},
		personal.EventMeetingMemberJoined: {"biz_id", "event_time", "corp_id", "member", "projection_error"},
		personal.EventMeetingEnded:        {"biz_id", "event_time", "corp_id", "created_time", "end_time", "minutes", "cloud_record_task_uuid", "ai_minutes_task_uuid", "projection_error"},
	}
	for _, key := range meetingEventKeys {
		schema := newEventSchemaCommand()
		schema.SilenceUsage = true
		schema.SilenceErrors = true
		var schemaOut bytes.Buffer
		schema.SetOut(&schemaOut)
		schema.SetArgs([]string{key, "--flatten"})
		if err := schema.Execute(); err != nil {
			t.Fatalf("event schema %s --flatten error = %v", key, err)
		}
		for _, field := range wantFields[key] {
			if !strings.Contains(schemaOut.String(), `"`+field+`"`) {
				t.Fatalf("%s flatten schema missing %s:\n%s", key, field, schemaOut.String())
			}
		}
		if strings.Contains(schemaOut.String(), `"receivers"`) {
			t.Fatalf("%s flatten schema exposes receivers", key)
		}
		if key == personal.EventMeetingEnded && strings.Contains(schemaOut.String(), `"started_time"`) {
			t.Fatalf("ended flatten schema must use created_time only:\n%s", schemaOut.String())
		}

		if err := validatePersonalBusinessEventOptions(key, personalConsumeOptions{}); err != nil {
			t.Fatalf("%s default options rejected: %v", key, err)
		}
		for name, opts := range map[string]personalConsumeOptions{
			"--user":             {UserID: "USER_PLACEHOLDER"},
			"--open-dingtalk-id": {OpenDingTalkID: "OPEN_ID_PLACEHOLDER"},
			"--group":            {GroupID: "GROUP_PLACEHOLDER"},
			"--query":            {QueryCSV: "keyword"},
			"--filter-json":      {FilterJSON: `{"field":"content","op":"eq","value":"x"}`},
			"--role-types":       {RoleTypes: []string{"creator"}},
		} {
			err := validatePersonalBusinessEventOptions(key, opts)
			if err == nil || !strings.Contains(err.Error(), name+" not supported for meeting event "+key) {
				t.Fatalf("%s %s validation error = %v", key, name, err)
			}
		}
	}
}

func TestPersonalMeetingEventMultiDryRun(t *testing.T) {
	oldIdentity := personalResolveEventIdentity
	t.Cleanup(func() { personalResolveEventIdentity = oldIdentity })
	t.Setenv("DWS_CONFIG_DIR", t.TempDir())
	personalResolveEventIdentity = func(context.Context, string, string, ...personalIdentityOptions) (personal.Identity, error) {
		return personal.Identity{AccessToken: "token", LocalSubject: "subject", ClientID: "client", SourceID: "open"}, nil
	}
	cmd := newEventConsumeCommand()
	cmd.SilenceUsage = true
	cmd.SilenceErrors = true
	var stderr bytes.Buffer
	cmd.SetOut(io.Discard)
	cmd.SetErr(&stderr)
	cmd.SetArgs(append(append([]string(nil), meetingEventKeys...), "--flatten", "--dry-run"))
	if err := cmd.Execute(); err != nil {
		t.Fatalf("meeting multi dry-run error = %v", err)
	}
	for _, key := range meetingEventKeys {
		if !strings.Contains(stderr.String(), "event_key="+key+" rule_type=all rule_param={}") {
			t.Fatalf("meeting dry-run missing %s with empty rule:\n%s", key, stderr.String())
		}
	}

	rejected := newEventConsumeCommand()
	rejected.SilenceUsage = true
	rejected.SilenceErrors = true
	rejected.SetOut(io.Discard)
	rejected.SetErr(io.Discard)
	rejected.SetArgs([]string{personal.EventMeetingStarted, "--group", "GROUP_PLACEHOLDER", "--dry-run"})
	if err := rejected.Execute(); err == nil {
		t.Fatal("meeting dry-run accepted --group")
	}
}

func TestPersonalMeetingMultiConsumeCreatesAndCleansSubscriptions(t *testing.T) {
	restoreMany := installPersonalManySeams(t)
	defer restoreMany()
	oldCreate := personalCreateSubscription
	defer func() { personalCreateSubscription = oldCreate }()
	t.Setenv("DWS_CONFIG_DIR", t.TempDir())

	personalResolveEventIdentity = func(context.Context, string, string, ...personalIdentityOptions) (personal.Identity, error) {
		return personal.Identity{AccessToken: "token", LocalSubject: "subject", ClientID: "client", SourceID: "open"}, nil
	}
	var requests []personal.CreateSubscriptionRequest
	personalCreateSubscription = func(_ *personal.Client, _ context.Context, req personal.CreateSubscriptionRequest) (*personal.Subscription, error) {
		requests = append(requests, req)
		return &personal.Subscription{SubscribeID: "sub-" + req.EventKey}, nil
	}
	personalEnsureSubscription = ensurePersonalSubscription
	personalUpsertRunState = func(string, personal.RunState) error { return nil }
	var deleted []string
	personalDeleteSubscription = func(_ *personal.Client, _ context.Context, subscribeID string) error {
		deleted = append(deleted, subscribeID)
		return nil
	}
	personalRemoveRunStates = func(string, []string) error { return nil }
	personalValidateConsumeConfig = func(consume.Config) error { return nil }
	runManyCalls := 0
	var gotSpecs []consume.ConsumerSpec
	personalConsumeRunMany = func(_ context.Context, _ consume.Config, specs []consume.ConsumerSpec) error {
		runManyCalls++
		gotSpecs = append([]consume.ConsumerSpec(nil), specs...)
		return nil
	}

	if err := runPersonalEventConsume(newPersonalCoverageCommand(), personalConsumeOptions{EventKeys: meetingEventKeys, Flatten: true}); err != nil {
		t.Fatalf("meeting multi consume error = %v", err)
	}
	if runManyCalls != 1 || len(requests) != 3 || len(gotSpecs) != 3 {
		t.Fatalf("shared bus calls/requests/specs = %d/%d/%d", runManyCalls, len(requests), len(gotSpecs))
	}
	for i, key := range meetingEventKeys {
		req := requests[i]
		if req.EventKey != key || req.RuleType != "all" || req.RuleParam == nil || len(req.RuleParam) != 0 || req.Filter != nil {
			t.Fatalf("meeting request[%d] = %#v", i, req)
		}
	}
	if len(deleted) != 3 {
		t.Fatalf("cleanup subscriptions = %#v", deleted)
	}
}

func TestPersonalMeetingFlattenProjectionErrorDoesNotLeakPayload(t *testing.T) {
	var warnings bytes.Buffer
	formatter, err := consume.NewFormatter(
		consume.FormatNDJSON,
		consume.WithProjector(personalEventProjector(false, true)),
		consume.WithProjectionWarnings(&warnings),
	)
	if err != nil {
		t.Fatalf("NewFormatter() error = %v", err)
	}
	data := `{"eventId":"inner-meeting-event","eventKey":"` + personal.EventMeetingMemberJoined + `","occurredAtMs":1234,"subId":"sub-1","payload":{"bizid":"BIZ_PLACEHOLDER","event_time":10,"receivers":["RECEIVER_PLACEHOLDER"],"body":{"corpId":"CORP_PLACEHOLDER","status":"OPEN","member":{"nickName":"NICK_PLACEHOLDER"}}}}`
	rendered, err := formatter.Render(transport.Event{
		EventID:     "outer-meeting-event",
		EventType:   personal.EventMeetingMemberJoined,
		SubscribeID: "outer-sub",
		Data:        data,
		Headers:     map[string]string{"sensitive": "transport-only"},
	})
	if err != nil {
		t.Fatalf("Render() error = %v", err)
	}
	for _, leaked := range []string{"RECEIVER_PLACEHOLDER", "NICK_PLACEHOLDER", "CORP_PLACEHOLDER", "transport-only"} {
		if strings.Contains(string(rendered), leaked) {
			t.Fatalf("projection error output leaked %s: %s", leaked, rendered)
		}
	}
	var got map[string]any
	if err := json.Unmarshal(bytes.TrimSpace(rendered), &got); err != nil {
		t.Fatalf("decode: %v\n%s", err, rendered)
	}
	if got["projection_error"] != "missing_required_field:member.join_time" || got["biz_id"] != "BIZ_PLACEHOLDER" || got["event_id"] != "inner-meeting-event" || got["type"] != personal.EventMeetingMemberJoined {
		t.Fatalf("projection error output = %#v", got)
	}
	if !strings.Contains(warnings.String(), "projection failed") {
		t.Fatalf("projection warning = %q", warnings.String())
	}
}
