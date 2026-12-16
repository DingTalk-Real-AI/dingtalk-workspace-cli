// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package app

import (
	"bytes"
	"context"
	"errors"
	"io"
	"reflect"
	"strings"
	"testing"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/event/consume"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/event/personal"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/event/transport"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/testseam"
	"github.com/spf13/cobra"
)

func TestCrossPlatformCoverageListenMeetingInvitedDelegatesFlattenedInvitation(t *testing.T) {
	var captured personalConsumeOptions
	var calls int
	testseam.Swap(t, &eventRunPersonalConsume, func(_ *cobra.Command, opts personalConsumeOptions) error {
		calls++
		captured = opts
		return nil
	})

	cmd := newEventListenMeetingInvitedCommand()
	cmd.SetArgs([]string{"--max-events", "2", "--duration", "30s", "--dry-run"})
	if err := corecmd.ExecuteForTest(cmd); err != nil {
		t.Fatal(err)
	}
	if calls != 1 {
		t.Fatalf("consume lifecycle calls = %d, want 1", calls)
	}
	if captured.EventKey != personal.EventMeetingInvited ||
		!reflect.DeepEqual(captured.EventKeys, []string{personal.EventMeetingInvited}) ||
		!captured.Flatten || captured.Common.FormatRaw != "ndjson" ||
		!captured.Common.DryRun || captured.Common.MaxEvents != 2 || captured.Common.Duration.String() != "30s" {
		t.Fatalf("captured options = %#v", captured)
	}
	if captured.UserID != "" || captured.OpenDingTalkID != "" || captured.GroupID != "" || captured.QueryCSV != "" {
		t.Fatalf("invitation facade must not set target or filter options: %#v", captured)
	}
}

func TestCrossPlatformCoverageListenMeetingInvitedRejectsPositionalsAndUnknownFlags(t *testing.T) {
	testseam.Swap(t, &eventRunPersonalConsume, func(_ *cobra.Command, _ personalConsumeOptions) error {
		t.Fatal("invalid invocation reached the consume lifecycle")
		return nil
	})
	for _, args := range [][]string{
		{personal.EventMeetingInvited},
		{"--kind", "at-me"},
		{"--group", "GROUP_PLACEHOLDER"},
	} {
		cmd := newEventListenMeetingInvitedCommand()
		cmd.SilenceUsage = true
		cmd.SilenceErrors = true
		cmd.SetOut(io.Discard)
		cmd.SetErr(io.Discard)
		cmd.SetArgs(args)
		err := corecmd.ExecuteForTest(cmd)
		var typed *apperrors.Error
		if !errors.As(err, &typed) || typed.Category != apperrors.CategoryValidation || apperrors.ExitCode(err) != 3 {
			t.Fatalf("args %v should fail validation with exit code 3: %v", args, err)
		}
	}
}

func TestPersonalMeetingInvitedListSchemaAndDryRun(t *testing.T) {
	list := newEventListCommand()
	list.SilenceUsage = true
	list.SilenceErrors = true
	var listOut bytes.Buffer
	list.SetOut(&listOut)
	list.SetArgs([]string{"--category", "meeting"})
	if err := corecmd.ExecuteForTest(list); err != nil {
		t.Fatalf("event list --category meeting error = %v", err)
	}
	if !strings.Contains(listOut.String(), personal.EventMeetingInvited) {
		t.Fatalf("meeting catalog missing invitation:\n%s", listOut.String())
	}

	schema := newEventSchemaCommand()
	schema.SilenceUsage = true
	schema.SilenceErrors = true
	var schemaOut bytes.Buffer
	schema.SetOut(&schemaOut)
	schema.SetArgs([]string{personal.EventMeetingInvited, "--flatten"})
	if err := corecmd.ExecuteForTest(schema); err != nil {
		t.Fatalf("event schema invitation error = %v", err)
	}
	for _, field := range []string{"biz_id", "event_time", "corp_id", "room_id", "invite_time", "inviter_nick_name", "sdk_app_id", "sdk_app_uid", "sdk_token", "sdk_expire_time", "projection_error"} {
		if !strings.Contains(schemaOut.String(), `"`+field+`"`) {
			t.Fatalf("invitation flatten schema missing %s:\n%s", field, schemaOut.String())
		}
	}
	for _, field := range []string{"receivers", "started_time", "created_time", "end_time", "member"} {
		if strings.Contains(schemaOut.String(), `"`+field+`"`) {
			t.Fatalf("invitation flatten schema exposes %s:\n%s", field, schemaOut.String())
		}
	}

	if err := validatePersonalBusinessEventOptions(personal.EventMeetingInvited, personalConsumeOptions{}); err != nil {
		t.Fatalf("invitation default options rejected: %v", err)
	}
	for name, opts := range map[string]personalConsumeOptions{
		"--user":             {UserID: "USER_PLACEHOLDER"},
		"--open-dingtalk-id": {OpenDingTalkID: "OPEN_ID_PLACEHOLDER"},
		"--group":            {GroupID: "GROUP_PLACEHOLDER"},
		"--query":            {QueryCSV: "keyword"},
		"--role-types":       {RoleTypes: []string{"creator"}},
	} {
		err := validatePersonalBusinessEventOptions(personal.EventMeetingInvited, opts)
		if err == nil || !strings.Contains(err.Error(), name+" not supported for meeting event "+personal.EventMeetingInvited) {
			t.Fatalf("%s validation error = %v", name, err)
		}
	}

	cmd := newEventConsumeCommand()
	cmd.SilenceUsage = true
	cmd.SilenceErrors = true
	var stderr bytes.Buffer
	cmd.SetOut(io.Discard)
	cmd.SetErr(&stderr)
	cmd.SetArgs([]string{personal.EventMeetingInvited, "--flatten", "--dry-run"})
	t.Setenv("DWS_CONFIG_DIR", t.TempDir())
	testseam.Swap(t, &personalResolveEventIdentity, func(context.Context, string, string, ...personalIdentityOptions) (personal.Identity, error) {
		return personal.Identity{AccessToken: "token", LocalSubject: "subject", ClientID: "client", SourceID: "open"}, nil
	})
	if err := corecmd.ExecuteForTest(cmd); err != nil {
		t.Fatalf("invitation dry-run error = %v", err)
	}
	if !strings.Contains(stderr.String(), "event_types      : "+personal.EventMeetingInvited) ||
		!strings.Contains(stderr.String(), "flatten          : true") {
		t.Fatalf("invitation dry-run plan:\n%s", stderr.String())
	}
}

func TestCrossPlatformCoverageMeetingRawFormatRequiresDebug(t *testing.T) {
	allMeeting := []string{
		personal.EventMeetingStarted,
		personal.EventMeetingMemberJoined,
		personal.EventMeetingEnded,
		personal.EventMeetingInvited,
	}
	for _, key := range allMeeting {
		err := validatePersonalEventOutputModeWithOptions([]string{key}, false, false, false, consume.FormatRaw)
		if err == nil || !strings.Contains(err.Error(), "--format raw for meeting events requires explicit --debug-raw-events") {
			t.Fatalf("%s raw without debug error = %v", key, err)
		}
		if err := validatePersonalEventOutputModeWithOptions([]string{key}, false, true, false, consume.FormatRaw); err != nil {
			t.Fatalf("%s raw with debug error = %v", key, err)
		}
	}
	err := validatePersonalEventOutputModeWithOptions([]string{personal.EventMention, personal.EventMeetingInvited}, false, false, false, consume.FormatRaw)
	if err == nil || !strings.Contains(err.Error(), "--format raw for meeting events requires explicit --debug-raw-events") {
		t.Fatalf("multi event raw without debug error = %v", err)
	}
}

func TestCrossPlatformCoverageMeetingDefaultTransportRedactsSensitiveFields(t *testing.T) {
	formatter, err := consume.NewFormatter(
		consume.FormatNDJSON,
		consume.WithProjector(personalEventProjectorWithOptions(false, false, false)),
	)
	if err != nil {
		t.Fatalf("NewFormatter() error = %v", err)
	}
	data := `{"eventId":"evt-1","eventKey":"` + personal.EventMeetingInvited + `","occurredAtMs":1234,"subId":"sub-1","payload":{"bizid":"BIZ_INVITED","event_time":1700000000300,"receivers":{"scopes":[{"type":"UID","uids":[1001]}]},"body":{"corpId":"CORP_PLACEHOLDER","status":"OPEN","roomId":"ROOM_PLACEHOLDER","roomCode":"012345","inviteTime":1700000000300,"sdkAuth":{"appId":"APP_PLACEHOLDER","appUid":"STAFF_PLACEHOLDER","sdkToken":"SECRET_TOKEN","expireTime":1700003600}}}}`
	rendered, err := formatter.Render(transport.Event{
		EventID:     "outer-1",
		EventType:   personal.EventMeetingInvited,
		SubscribeID: "sub-1",
		Data:        data,
		Headers:     map[string]string{personal.VoIPSDKTokenHeader: "HEADER_SECRET", "X-Keep": "ok"},
	})
	if err != nil {
		t.Fatalf("Render() error = %v", err)
	}
	out := string(rendered)
	for _, leaked := range []string{"receivers", "SECRET_TOKEN", "HEADER_SECRET", "sdkToken"} {
		if strings.Contains(out, leaked) {
			t.Fatalf("default transport output leaked %s: %s", leaked, out)
		}
	}
	for _, kept := range []string{"ROOM_PLACEHOLDER", "012345", "APP_PLACEHOLDER", "X-Keep"} {
		if !strings.Contains(out, kept) {
			t.Fatalf("default transport output missing %s: %s", kept, out)
		}
	}
}
