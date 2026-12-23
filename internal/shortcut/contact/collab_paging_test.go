// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0

package contact

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/helpers"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/shortcut"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/pkg/edition"
)

type emptyFriendPagesCaller struct{ contactCaller }

func (c *emptyFriendPagesCaller) CallTool(ctx context.Context, product, tool string, args map[string]any) (*edition.ToolResult, error) {
	rows := "[]"
	if c.calls == 0 {
		rows = `[{"openDingTalkId":"first"}]`
	}
	c.payload = fmt.Sprintf(`{"success":true,"result":{"cursor":%d,"hasMore":true,"friendList":%s}}`, c.calls+1, rows)
	return c.contactCaller.CallTool(ctx, product, tool, args)
}

func TestCrossPlatformCoverageCollabContactEmptyPagesAfterFriends(t *testing.T) {
	for _, tc := range []struct {
		cmd shortcut.Shortcut
		key string
	}{{ListFriends, "friends"}, {ListFriendRequests, "requests"}} {
		t.Run(tc.cmd.Command, func(t *testing.T) {
			c := &emptyFriendPagesCaller{}
			helpers.InitDepsForTest(t, c)
			cmd := corecmd.New(shortcut.FromShortcut(tc.cmd))
			cmd.SetArgs([]string{"--page-all"})
			err := corecmd.ExecuteForTest(cmd)
			var failure *helpers.PagedReadFailure
			if c.calls != 4 || c.history[3].args["cursor"] != 3 || apperrors.ExitCode(err) != 1 || !errors.As(err, &failure) {
				t.Fatalf("calls=%v err=%v", c.history, err)
			}
			data := failure.PartialResult
			rows, _ := data[tc.key].([]map[string]any)
			if data["count"] != 1 || len(rows) != 1 || rows[0]["openDingTalkId"] != "first" || data["complete"] != false || data["stopReason"] != "empty_pages" {
				t.Fatalf("unexpected partial result: %v", data)
			}
			for _, key := range []string{"cursor", "hasMore", "retryCursor"} {
				if _, present := data[key]; present {
					t.Fatalf("unsafe %s: %v", key, data)
				}
			}
		})
	}
}

func TestCrossPlatformCoverageCollabContact(t *testing.T) {
	for _, d := range []shortcut.Shortcut{ListFriends, ListFriendRequests} {
		c := &contactCaller{payload: `{"success":true,"result":{"cursor":7,"hasMore":true,"friendList":[{"openDingTalkId":"u"}]}}`}
		_, err := executeFriendShortcutForEnvelope(t, d, c, map[string]string{"page-all": "true"})
		var f *helpers.PagedReadFailure
		if !errors.As(err, &f) || f.PartialResult["complete"] != false || len(c.history) != 2 || c.history[1].args["cursor"] != 7 {
			t.Fatalf("%s %T %v %v", d.Command, err, err, c.history)
		}
	}
}
