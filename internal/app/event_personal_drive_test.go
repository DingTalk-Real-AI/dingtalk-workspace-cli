// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package app

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	clierrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/event/personal"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/testseam"
)

// 文档事件误用目标参数时，CLI 预校验必须给出与 BuildRuleParam 相同的场域提示，
// 而不是被通用 "not supported for 文档 event" 报错抢先。
func TestCrossPlatformCoverageDriveTargetOptionsHintReachesCLI(t *testing.T) {
	groupHint := "--group is not supported for " + personal.EventDriveNodeCreate + "; 群空间场域请用 --resource-type group --resource-id <openConversationId>"
	targetHint := "文档事件请用 --resource-type/--resource-id"
	identity := personal.Identity{}
	for _, tc := range []struct {
		name string
		opts personalConsumeOptions
		want string
	}{
		{"group", personalConsumeOptions{EventKey: personal.EventDriveNodeCreate, GroupID: "cidQ=+xABCDEFghijk"}, groupHint},
		{"user", personalConsumeOptions{EventKey: personal.EventDriveNodeCreate, UserID: "someone"}, targetHint},
		{"open-dingtalk-id", personalConsumeOptions{EventKey: personal.EventDriveNodeCreate, OpenDingTalkID: "open-id"}, targetHint},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := validatePersonalSubscriptionOptions(tc.opts)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("dry-run error = %v, want hint %q", err, tc.want)
			}
			if _, err := preparePersonalSubscription(identity, tc.opts); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("prepare error = %v, want hint %q", err, tc.want)
			}
		})
	}

	multi := personalConsumeOptions{
		EventKeys: []string{personal.EventDriveNodeCreate, personal.EventDriveNodeEdit},
		GroupID:   "cidQ=+xABCDEFghijk",
	}
	if _, err := preparePersonalMultiOptions(multi); err == nil || !strings.Contains(err.Error(), groupHint) {
		t.Fatalf("multi error = %v, want hint %q", err, groupHint)
	}

	cmd := newEventConsumeCommand()
	cmd.SetOut(io.Discard)
	cmd.SetErr(io.Discard)
	cmd.SetArgs([]string{personal.EventDriveNodeCreate, "--group", "cidQ=+xABCDEFghijk"})
	err := corecmd.ExecuteForTest(cmd)
	if err == nil || clierrors.ExitCode(err) != clierrors.ExitCodeValidation || !strings.Contains(err.Error(), "群空间场域请用") {
		t.Fatalf("cli error = %v, exit = %d", err, clierrors.ExitCode(err))
	}

	valid := personalConsumeOptions{EventKey: personal.EventDriveNodeCreate, ResourceType: "my_file"}
	if err := validatePersonalSubscriptionOptions(valid); err != nil {
		t.Fatalf("valid drive scope rejected: %v", err)
	}
}

func TestCrossPlatformCoverageDriveResourceFlagsRejectedOutsideDriveAndOnReuse(t *testing.T) {
	err := validatePersonalBusinessEventOptions(personal.EventCardAction, personalConsumeOptions{
		EventKey:     personal.EventCardAction,
		ResourceType: "my_file",
	})
	if err == nil || !strings.Contains(err.Error(), "仅支持文档事件") {
		t.Fatalf("non-drive resource flag error = %v, want 仅支持文档事件 hint", err)
	}

	testseam.Swap(t, &personalGetSubscription, func(*personal.Client, context.Context, string) (*personal.Subscription, error) {
		return &personal.Subscription{SubscribeID: "drive-sub", EventKey: personal.EventDriveNodeCreate, RuleType: "resource"}, nil
	})
	_, _, _, err = ensurePersonalSubscription(context.Background(), nil, personal.Identity{}, personalConsumeOptions{
		SubscribeID:  "drive-sub",
		ResourceType: "my_file",
	})
	if err == nil || !strings.Contains(err.Error(), "not supported when reusing --subscribe-id") {
		t.Fatalf("reuse resource flag error = %v, want reuse rejection", err)
	}
	if clierrors.ExitCode(err) != clierrors.ExitCodeValidation {
		t.Fatalf("reuse conflict exit = %d, want validation", clierrors.ExitCode(err))
	}
	var typed *clierrors.Error
	if !errors.As(err, &typed) || !typed.RetryableSet || typed.Retryable {
		t.Fatalf("reuse conflict must be explicitly non-retryable: %#v", err)
	}
}

// 复用有效文档订阅时误带 --resource-type/--resource-id，正常与 dry-run 两条真实
// CLI 路径都必须以 validation（exit 3）失败且明确不可重试，而不是落入 internal
// （exit 5）。
func TestCrossPlatformCoverageDriveReuseResourceFlagsRejectedAtCLI(t *testing.T) {
	t.Setenv("DWS_CONFIG_DIR", t.TempDir())
	testseam.Swap(t, &personalGetSubscription, func(*personal.Client, context.Context, string) (*personal.Subscription, error) {
		return &personal.Subscription{SubscribeID: "drive-sub", EventKey: personal.EventDriveNodeCreate, RuleType: "resource"}, nil
	})
	for _, dryRun := range []bool{false, true} {
		name := "normal"
		if dryRun {
			name = "dry-run"
		}
		t.Run(name, func(t *testing.T) {
			flags := &GlobalFlags{}
			root := &cobra.Command{Use: "dws", SilenceErrors: true, SilenceUsage: true}
			bindPersistentFlags(root, flags)
			root.AddCommand(newEventCommand(flags))
			root.SetOut(io.Discard)
			root.SetErr(io.Discard)
			root.SetIn(strings.NewReader(""))
			args := []string{
				"event", "consume", personal.EventDriveNodeCreate,
				"--subscribe-id", "drive-sub",
				"--resource-type", "my_file",
				"--flatten",
				"--token", "test-bearer",
				"--client-id", "test-client",
			}
			if dryRun {
				args = append(args, "--dry-run")
			}
			root.SetArgs(args)
			err := corecmd.ExecuteForTest(root)
			if err == nil || !strings.Contains(err.Error(), "not supported when reusing --subscribe-id") {
				t.Fatalf("cli reuse conflict error = %v, want reuse rejection", err)
			}
			if clierrors.ExitCode(err) != clierrors.ExitCodeValidation {
				t.Fatalf("cli reuse conflict exit = %d, want validation (3)", clierrors.ExitCode(err))
			}
			var typed *clierrors.Error
			if !errors.As(err, &typed) || !typed.RetryableSet || typed.Retryable {
				t.Fatalf("cli reuse conflict must be explicitly non-retryable: %#v", err)
			}
		})
	}
}
