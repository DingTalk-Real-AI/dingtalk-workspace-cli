// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0

package mail

import (
	"errors"
	"strings"
	"testing"

	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/shortcut"
)

func TestCrossPlatformCoverageFolderListEmail(t *testing.T) {
	published := false
	for _, rule := range FolderList.Constraints {
		if rule.Kind == shortcut.ConstraintCustom && len(rule.Flags) == 1 && rule.Flags[0] == "email" {
			published = strings.Contains(rule.Description, "显式传入") && strings.Contains(rule.Description, "空白")
		}
	}
	if !published {
		t.Fatal("folder-list must publish the nonblank constraint for explicitly supplied --email")
	}
	for _, args := range [][]string{{"--email="}, {"--email", " \t "}} {
		c := &mailWriteContractCaller{}
		err := runMailDeclarationForCoverage(t, FolderList, c, args...)
		if apperrors.ExitCode(err) != apperrors.ExitCodeValidation || len(c.calls) != 0 {
			t.Fatalf("args %q: want validation before dispatch, got err=%v calls=%v", args, err, c.calls)
		}
	}
	c := &mailWriteContractCaller{responses: map[string][]string{
		"list_user_mailboxes": {`{"success":true,"emailAccounts":["a@example.org","b@example.org"]}`},
		"list_folders":        {`{"success":true,"folders":[]}`},
	}}
	if err := runMailDeclarationForCoverage(t, FolderList, c); err != nil || len(c.calls) != 2 || c.calls[1].args["email"] != "a@example.org" {
		t.Fatal(err, c.calls)
	}
	c = &mailWriteContractCaller{responses: map[string][]string{"list_folders": {`{"success":true,"folders":[]}`}}}
	if err := runMailDeclarationForCoverage(t, FolderList, c, "--email", "b@example.org"); err != nil || len(c.calls) != 1 || c.calls[0].args["email"] != "b@example.org" {
		t.Fatal(err, c.calls)
	}
}

func TestCrossPlatformCoverageCollabMail(t *testing.T) {
	for _, tc := range []struct {
		d    shortcut.Shortcut
		args []string
	}{{FolderList, nil}, {ThreadList, []string{"--folder", "1"}}, {TemplateList, []string{"--limit", "10"}}, {ContactList, []string{"--limit", "10"}}, {TagList, nil}} {
		if runMailDeclarationForCoverage(t, tc.d, &mailWriteContractCaller{}, tc.args...) == nil {
			t.Fatal(tc.d.Command)
		}
	}
	c := &mailWriteContractCaller{responses: map[string][]string{"list_mailbox_threads": {`{"success":true,"result":{"conversations":[{"id":"1"}],"nextCursor":"abc"}}`}}}
	err := runMailDeclarationForCoverage(t, ThreadList, c, "--email", "a@example.org", "--folder", "1", "--page-all")
	var f *apperrors.Error
	if !errors.As(err, &f) || f.Details["partialResult"].(map[string]any)["count"] != 1 || c.calls[1].args["cursor"] != "abc" {
		t.Fatalf("%T %v %v", err, err, c.calls)
	}
}

func TestCrossPlatformCoverageCollabMalformedMail(t *testing.T) {
	for _, tc := range []struct {
		d    shortcut.Shortcut
		tool string
		args []string
	}{
		{ThreadList, "list_mailbox_threads", []string{"--folder", "1"}},
		{UserSearch, "search_mail_users", []string{"--keyword", "name"}},
		{TemplateList, "list_user_message_templates", []string{"--limit", "1"}},
		{ContactList, "list_user_mail_contacts", []string{"--limit", "1"}}} {
		c := &mailWriteContractCaller{responses: map[string][]string{tc.tool: {`{"success":true}`}}}
		if runMailDeclarationForCoverage(t, tc.d, c, append(tc.args, "--email", "a@example.org")...) == nil || len(c.calls) != 1 {
			t.Fatal(tc.d.Command)
		}
	}
}
