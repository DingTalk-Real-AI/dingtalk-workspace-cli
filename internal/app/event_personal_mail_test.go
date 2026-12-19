// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0

package app

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/event/personal"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/testseam"
	"github.com/spf13/cobra"
)

func TestCrossPlatformCoverageMailSubscriptionWire(t *testing.T) {
	for _, tc := range []struct {
		flag  string
		value string
		rule  string
	}{
		{"--email", "alias@example.com", `{"email":"alias@example.com"}`},
		{"--email-uid", "0099", `{"emailUid":"0099"}`},
	} {
		t.Run(tc.flag, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodPost || r.URL.Path != "/subscription/user" {
					t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
				}
				var body struct {
					EventKey   string
					FilterRule string
				}
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Errorf("decode subscription request: %v", err)
					return
				}
				if body.EventKey != "user_mail_message_created" {
					t.Errorf("unexpected event key: %q", body.EventKey)
				}
				if body.FilterRule != tc.rule {
					t.Errorf("filter rule = %s, want %s", body.FilterRule, tc.rule)
				}
				io.WriteString(w, `{"success":true,"result":["mail-sub"]}`)
			}))
			defer server.Close()

			identity := personal.Identity{
				ClientID:    "test",
				AccessToken: "test",
				SourceID:    "open",
			}
			client := personal.NewClient(server.URL, identity)
			testseam.Swap(t, &eventRunPersonalConsume, func(c *cobra.Command, opts personalConsumeOptions) error {
				_, _, _, err := ensurePersonalSubscription(c.Context(), client, identity, opts)
				return err
			})
			cmd := newEventConsumeCommand()
			cmd.SetArgs([]string{personal.EventMailMessageCreated, tc.flag, tc.value})
			if err := corecmd.ExecuteForTest(cmd); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestCrossPlatformCoverageMailFiltersRejectedForOtherEvents(t *testing.T) {
	t.Setenv("DWS_CONFIG_DIR", t.TempDir())
	for _, tc := range []struct {
		name     string
		eventKey string
		args     []string
	}{
		{"calendar", personal.EventCalendarEventChanged, []string{personal.EventCalendarEventChanged, "--calendar-ids", "primary", "--email", "alias@example.com"}},
		{"im", personal.EventMention, []string{personal.EventMention, "--email-uid", "99"}},
		{"mixed calendar and mail", personal.EventCalendarEventChanged, []string{personal.EventMailMessageCreated, personal.EventCalendarEventChanged, "--email-uid", "99"}},
		{"mixed mail and application event", "example_app_event", []string{"example_app_event", personal.EventMailMessageCreated, "--email", "alias@example.com"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cmd := newEventConsumeCommand()
			cmd.SetOut(io.Discard)
			cmd.SetErr(io.Discard)
			cmd.SetArgs(tc.args)
			err := corecmd.ExecuteForTest(cmd)
			var typed *apperrors.Error
			if !errors.As(err, &typed) || typed.Category != apperrors.CategoryValidation || typed.ExitCode() != 3 {
				t.Fatalf("expected validation error with exit code 3, got %v", err)
			}
			if !strings.Contains(err.Error(), "--email/--email-uid") || !strings.Contains(err.Error(), tc.eventKey) {
				t.Fatalf("expected error to name the mail filters and %s, got %v", tc.eventKey, err)
			}
		})
	}
}

func TestCrossPlatformCoverageMailSubscriptionInvalidFilters(t *testing.T) {
	for _, opts := range []personalConsumeOptions{
		{EventKey: personal.EventMailMessageCreated},
		{EventKey: personal.EventMailMessageCreated, Email: "alias@example.com", EmailUID: "99"},
		{EventKey: personal.EventMailMessageCreated, Email: "malformed"},
		{EventKey: personal.EventMailMessageCreated, EmailUID: "  "},
		{EventKey: personal.EventMailMessageCreated, EmailUID: "99", QueryCSV: "extra"},
	} {
		if _, err := preparePersonalSubscription(personal.Identity{}, opts); err == nil {
			t.Fatalf("accepted %+v", opts)
		}
	}
	_, _, _, err := ensurePersonalSubscription(t.Context(), nil, personal.Identity{}, personalConsumeOptions{
		SubscribeID: "existing",
		EmailUID:    "99",
	})
	if err == nil {
		t.Fatal("allowed changing an existing subscription")
	}
}
