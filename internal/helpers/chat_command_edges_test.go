package helpers

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/pkg/edition"
	"github.com/spf13/cobra"
)

func runChatCoverageCommand(t *testing.T, caller edition.ToolCaller, args ...string) error {
	t.Helper()
	InitDeps(caller)
	deps.Out.w = io.Discard
	deps.Out.errW = io.Discard
	root := newChatCommand()
	installExampleGlobalFlags(root)
	root.PersistentFlags().Bool("debug", false, "")
	root.PersistentFlags().Bool("verbose", false, "")
	root.SilenceErrors = true
	root.SilenceUsage = true
	root.SetOut(GetFormatter().w)
	root.SetErr(GetFormatter().errW)
	root.SetArgs(append(append([]string(nil), args...), "--yes"))
	ctx, _ := output.WithResultStore(legacyTestContext())
	executed, err := corecmd.ExecuteContextCForTest(root, ctx)
	if err != nil {
		return err
	}
	_, _, err = output.EmitStoredResult(executed)
	return err
}

func runChatCoverageDirect(t *testing.T, path []string, flags map[string]string) error {
	t.Helper()
	InitDeps(&scriptedToolCaller{})
	deps.Out.w = io.Discard
	deps.Out.errW = io.Discard
	root := newChatCommand()
	installExampleGlobalFlags(root)
	root.PersistentFlags().Bool("debug", false, "")
	root.PersistentFlags().Bool("verbose", false, "")
	command, _, err := root.Find(path)
	if err != nil {
		return err
	}
	for name, value := range flags {
		flag := command.Flag(name)
		if flag == nil {
			return fmt.Errorf("no such flag -%s", name)
		}
		if err := flag.Value.Set(value); err != nil {
			return err
		}
		flag.Changed = true
	}
	return command.RunE(command, nil)
}

func TestCrossPlatformCoverageChatMessageSendValidationErrorsAreTyped(t *testing.T) {
	err := runChatCoverageDirect(t, []string{"message", "send"}, nil)
	if err == nil || !strings.Contains(err.Error(), "--conversation-id") {
		t.Fatalf("missing target error = %v", err)
	}
	if got := apperrors.ExitCode(err); got != apperrors.ExitCodeValidation {
		t.Fatalf("missing target exit code = %d, want validation/%d", got, apperrors.ExitCodeValidation)
	}
	var typed *apperrors.Error
	if !errors.As(err, &typed) || typed.Reason != "require_one_of" {
		t.Fatalf("missing target error = %#v, want validation/require_one_of", err)
	}
}

func TestCrossPlatformCoverageChatPublicTargetAliasesRejectConflictsBeforeBusinessCalls(t *testing.T) {
	tests := []struct {
		name string
		args []string
	}{
		{
			name: "conversation info",
			args: []string{"conversation-info", "--conversation-id=cid-new", "--group=cid-old"},
		},
		{
			name: "message list single page",
			args: []string{"message", "list", "--conversation-id=cid-new", "--group=cid-old"},
		},
		{
			name: "message list all pages",
			args: []string{"message", "list", "--conversation-id=cid-new", "--group=cid-old", "--page-all"},
		},
		{
			name: "message send",
			args: []string{"message", "send", "--conversation-id=cid-new", "--group=cid-old", "--content=hello"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			caller := &scriptedToolCaller{}
			err := runChatCoverageCommand(t, caller, tc.args...)
			if err == nil || !strings.Contains(err.Error(), "conflicts") {
				t.Fatalf("error = %v, want alias conflict", err)
			}
			if caller.calls != 0 {
				t.Fatalf("business calls = %d, want 0", caller.calls)
			}
		})
	}
}

func TestCrossPlatformCoverageChatSearchSpellingsAndNaturalBotTarget(t *testing.T) {
	if got, err := resolveNativeChatTarget(legacyTestContext(), "  cid123456789  "); err != nil || got != "cid123456789" {
		t.Fatalf("stable native chat target = %q, %v", got, err)
	}
	t.Run("group search path accepts query", func(t *testing.T) {
		caller := &scriptedToolCaller{steps: []scriptedToolStep{{text: `{"result":[]}`}}}
		if err := runChatCoverageCommand(t, caller, "group", "search", "--query", "项目群"); err != nil {
			t.Fatal(err)
		}
		if caller.calls != 1 {
			t.Fatalf("calls = %d", caller.calls)
		}
	})

	t.Run("group search accepts positional", func(t *testing.T) {
		caller := &scriptedToolCaller{steps: []scriptedToolStep{{text: `{"result":[]}`}}}
		if err := runChatCoverageCommand(t, caller, "group", "search", "项目群"); err != nil {
			t.Fatal(err)
		}
		if caller.calls != 1 {
			t.Fatalf("calls = %d", caller.calls)
		}
	})

	t.Run("native bots resolves group name", func(t *testing.T) {
		caller := &scriptedToolCaller{steps: []scriptedToolStep{
			{text: `{"result":[{"openConversationId":"cid-project","title":"项目群"}],"hasMore":false}`},
			{text: `{"result":{"bots":[]}}`},
		}}
		if err := runChatCoverageCommand(t, caller, "group", "bots", "--group", "项目群"); err != nil {
			t.Fatal(err)
		}
		if caller.calls != 2 {
			t.Fatalf("calls = %d", caller.calls)
		}
	})
}

func TestCrossPlatformCoverageChatStableCompatibilityHintsRemainAvailable(t *testing.T) {
	root := newChatCommand()
	if len(root.Aliases) != 1 || root.Aliases[0] != "im" {
		t.Fatalf("chat aliases = %v, want [im]", root.Aliases)
	}
	for _, tc := range []struct {
		path string
		args []string
		hint string
	}{
		{path: "send", args: []string{"send", "--group", "cid-stable", "--text", "hello"}, hint: "dws chat message send"},
		{path: "history", args: []string{"history", "--group", "cid-stable", "--limit", "20"}, hint: "dws chat message list --conversation-id <GROUP_OPEN_CONVERSATION_ID>"},
	} {
		command, remaining, err := root.Find([]string{tc.path})
		if err != nil {
			t.Fatalf("find chat %s: %v", tc.path, err)
		}
		if len(remaining) != 0 || command.Name() != tc.path {
			t.Fatalf("find chat %s = command %q, remaining %v", tc.path, command.Name(), remaining)
		}
		if !command.Hidden || !command.Runnable() {
			t.Fatalf("chat %s compatibility contract: hidden=%v runnable=%v", tc.path, command.Hidden, command.Runnable())
		}
		root.SetArgs(tc.args)
		err = corecmd.ExecuteContextForTest(root, legacyTestContext())
		var structured *apperrors.Error
		if !errors.As(err, &structured) {
			t.Fatalf("chat %s with legacy flags error = %T %v, want structured validation", tc.path, err, err)
		}
		if structured.Category != apperrors.CategoryValidation || structured.Reason != "unknown_subcommand" || !strings.Contains(structured.Hint, tc.hint) {
			t.Fatalf("chat %s with legacy flags error = %#v, want migration hint %q", tc.path, structured, tc.hint)
		}
	}
}

func TestCrossPlatformCoverageChatAliasInstallerRemainingEdges(t *testing.T) {
	restoreChatManifestExternalVisibleFlags(nil)

	mismatchedRoot := &cobra.Command{Use: "chat"}
	mismatchedRoot.AddCommand(&cobra.Command{Use: "other"})
	restoreChatManifestExternalVisibleFlags(mismatchedRoot)

	missingPrimary := &cobra.Command{Use: "leaf"}
	installChatFlagAliases(missingPrimary, "conversation-id", []string{"group"}, requireChatConversationID)
	if flag := missingPrimary.Flags().Lookup("group"); flag != nil {
		t.Fatalf("alias registered without canonical flag: %#v", flag)
	}

	skipGroup := &cobra.Command{Use: "leaf", RunE: func(cmd *cobra.Command, args []string) error { return nil }}
	skipGroup.Flags().String("conversation-id", "", "")
	skipGroup.Flags().String("group-name", "", "")
	installChatFlagAliases(skipGroup, "conversation-id", []string{"group", "chat"}, requireChatConversationID)
	if flag := skipGroup.Flags().Lookup("group"); flag != nil {
		t.Fatalf("group alias registered beside group-name: %#v", flag)
	}
	if flag := skipGroup.Flags().Lookup("chat"); flag == nil {
		t.Fatal("non-group alias was not registered")
	}

	preRunCalled := false
	withPreRun := &cobra.Command{
		Use: "leaf",
		PreRunE: func(cmd *cobra.Command, args []string) error {
			preRunCalled = true
			return nil
		},
		RunE: func(cmd *cobra.Command, args []string) error { return nil },
	}
	withPreRun.Flags().String("conversation-id", "", "")
	installChatFlagAliases(withPreRun, "conversation-id", []string{"group"}, requireChatConversationID)
	withPreRun.SetArgs([]string{"--group", "cid"})
	if err := corecmd.ExecuteContextForTest(withPreRun, legacyTestContext()); err != nil {
		t.Fatalf("execute with alias and previous PreRunE: %v", err)
	}
	if !preRunCalled {
		t.Fatal("previous PreRunE was not called")
	}
}

func TestCrossPlatformCoverageChatMessageForwardRequiresMessageID(t *testing.T) {
	caller := &productExampleCaller{}
	InitDeps(caller)
	deps.Out.w = io.Discard
	deps.Out.errW = io.Discard
	root := newChatCommand()
	command, _, err := root.Find([]string{"message", "forward"})
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"message-id", "msg-id"} {
		if flag := command.Flags().Lookup(name); flag != nil && flag.Annotations != nil {
			delete(flag.Annotations, cobra.BashCompOneRequiredFlag)
		}
	}
	if err := command.Flags().Set("src-conversation-id", "src"); err != nil {
		t.Fatal(err)
	}
	if err := command.Flags().Set("dest-conversation-id", "dest"); err != nil {
		t.Fatal(err)
	}
	err = command.RunE(command, nil)
	if err == nil || !strings.Contains(err.Error(), "missing required flag: --message-id") {
		t.Fatalf("forward missing message id error = %v", err)
	}
	if caller.calls != 0 {
		t.Fatalf("tool calls = %d, want 0", caller.calls)
	}
}

func TestCrossPlatformCoverageChatGroupUpdateIconAcceptsUploadedMediaIDPrefixes(t *testing.T) {
	previousDeps, previousArgs := deps, os.Args
	os.Args = []string{"dws", "chat"}
	t.Cleanup(func() { deps, os.Args = previousDeps, previousArgs })

	for _, tc := range []struct {
		name    string
		mediaID string
	}{
		{name: "at prefix", mediaID: "@lADPvalidMediaID"},
		{name: "dollar prefix", mediaID: "$iAEvalidMediaID"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			caller := &productExampleCaller{}
			err := runChatCoverageCommand(t, caller,
				"group", "update-icon", "--group=cid", "--icon-media-id="+tc.mediaID)
			if err != nil {
				t.Fatalf("update group icon with uploaded media ID %q: %v", tc.mediaID, err)
			}
			if caller.calls != 1 {
				t.Fatalf("tool calls = %d, want 1", caller.calls)
			}
		})
	}
}

func TestCrossPlatformCoverageChatGroupUpdateIconRejectsBlankMediaID(t *testing.T) {
	previousDeps, previousArgs := deps, os.Args
	os.Args = []string{"dws", "chat"}
	t.Cleanup(func() { deps, os.Args = previousDeps, previousArgs })

	caller := &productExampleCaller{}
	err := runChatCoverageCommand(t, caller,
		"group", "update-icon", "--group=cid", "--icon-media-id=   ")
	if err == nil {
		t.Fatal("update group icon with a blank media ID succeeded, want validation error")
	}
	if caller.calls != 0 {
		t.Fatalf("tool calls = %d, want 0", caller.calls)
	}
}

func TestCrossPlatformCoverageChatGroupRoleSetUserAcceptsNonEmptySingleRoleIDAndLegacyRoleIDs(t *testing.T) {
	previousDeps, previousArgs := deps, os.Args
	os.Args = []string{"dws", "chat"}
	t.Cleanup(func() { deps, os.Args = previousDeps, previousArgs })

	tests := []struct {
		name string
		args []string
		want []string
	}{
		{
			name: "public single role id",
			args: []string{"group-role", "set-user", "--group=cid", "--user=D1", "--role-id=r1"},
			want: []string{"r1"},
		},
		{
			name: "hidden legacy role ids",
			args: []string{"group-role", "set-user", "--group=cid", "--user=D1", "--role-ids=r1,r2"},
			want: []string{"r1", "r2"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			caller := &scriptedToolCaller{}
			if err := runChatCoverageCommand(t, caller, tc.args...); err != nil {
				t.Fatal(err)
			}
			if caller.calls != 1 {
				t.Fatalf("tool calls = %d, want 1", caller.calls)
			}
			if got := caller.args["openRoleIds"]; !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("openRoleIds = %#v, want %#v", got, tc.want)
			}
		})
	}
}

func TestCrossPlatformCoverageChatGroupRoleWritesRejectEmptyRoleListsBeforeBusinessCall(t *testing.T) {
	previousDeps, previousArgs := deps, os.Args
	os.Args = []string{"dws", "chat"}
	t.Cleanup(func() { deps, os.Args = previousDeps, previousArgs })

	for _, args := range [][]string{
		{"group-role", "set-user", "--group=cid", "--user=D1", "--role-ids="},
		{"group-role", "set-user", "--group=cid", "--user=D1", "--role-ids=r1,,r2"},
		{"group-role", "set-user", "--group=cid", "--user=D1", `--role-ids=' '`},
		{"group-role", "remove-user", "--group=cid", "--user=D1", "--role-ids="},
		{"group-role", "remove-user", "--group=cid", "--user=D1", "--role-ids=r1, ,r2"},
	} {
		caller := &scriptedToolCaller{}
		err := runChatCoverageCommand(t, caller, args...)
		if err == nil || !strings.Contains(err.Error(), "role-ids") {
			t.Fatalf("args=%v error=%v, want role-ids validation", args, err)
		}
		if caller.calls != 0 {
			t.Fatalf("args=%v tool calls=%d, want 0", args, caller.calls)
		}
	}
}

func TestChatGroupRoleSetUserRejectsConflictingRoleFlags(t *testing.T) {
	previousDeps, previousArgs := deps, os.Args
	os.Args = []string{"dws", "chat"}
	t.Cleanup(func() { deps, os.Args = previousDeps, previousArgs })

	caller := &scriptedToolCaller{}
	err := runChatCoverageCommand(t, caller,
		"group-role", "set-user", "--group=cid", "--user=D1", "--role-id=r1", "--role-ids=r2")
	if err == nil {
		t.Fatal("set-user accepted --role-id with --role-ids, want validation error")
	}
	if !strings.Contains(err.Error(), "--role-id 与 --role-ids 不能同时指定") {
		t.Fatalf("error = %v", err)
	}
	if caller.calls != 0 {
		t.Fatalf("tool calls = %d, want 0", caller.calls)
	}
}

func TestChatGroupRoleSetUserRejectsMultiplePublicRoleIDs(t *testing.T) {
	previousDeps, previousArgs := deps, os.Args
	os.Args = []string{"dws", "chat"}
	t.Cleanup(func() { deps, os.Args = previousDeps, previousArgs })

	caller := &scriptedToolCaller{}
	err := runChatCoverageCommand(t, caller,
		"group-role", "set-user", "--group=cid", "--user=D1", "--role-id=r1,r2")
	if err == nil {
		t.Fatal("set-user accepted multiple --role-id values, want validation error")
	}
	if !strings.Contains(err.Error(), "--role-id 只允许指定一个群身份") {
		t.Fatalf("error = %v", err)
	}
	if caller.calls != 0 {
		t.Fatalf("tool calls = %d, want 0", caller.calls)
	}
}

func TestChatGroupRoleSetUserRejectsMissingOrEmptyPublicRoleID(t *testing.T) {
	previousDeps, previousArgs := deps, os.Args
	os.Args = []string{"dws", "chat"}
	t.Cleanup(func() { deps, os.Args = previousDeps, previousArgs })

	tests := []struct {
		name string
		args []string
		want string
	}{
		{
			name: "missing public role id",
			args: []string{"group-role", "set-user", "--group=cid", "--user=D1"},
			want: "role-id",
		},
		{
			name: "empty public role id",
			args: []string{"group-role", "set-user", "--group=cid", "--user=D1", "--role-id="},
			want: "--role-id 不能为空",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			caller := &scriptedToolCaller{}
			err := runChatCoverageCommand(t, caller, tc.args...)
			if err == nil {
				t.Fatal("set-user accepted a missing or empty --role-id, want validation error")
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want substring %q", err, tc.want)
			}
			if caller.calls != 0 {
				t.Fatalf("tool calls = %d, want 0", caller.calls)
			}
		})
	}
}

func TestChatGroupRoleSetUserRoleIDResolverDefensiveBranches(t *testing.T) {
	newCommand := func(t *testing.T) *cobra.Command {
		t.Helper()
		cmd := &cobra.Command{}
		cmd.Flags().String("role-id", "", "")
		cmd.Flags().String("role-ids", "", "")
		return cmd
	}

	t.Run("legacy flag without pre-run promotion", func(t *testing.T) {
		cmd := newCommand(t)
		if err := cmd.Flags().Set("role-ids", "r1,r2"); err != nil {
			t.Fatal(err)
		}
		got, err := resolveChatGroupRoleSetUserRoleIDs(cmd)
		if err != nil {
			t.Fatal(err)
		}
		if want := []string{"r1", "r2"}; !reflect.DeepEqual(got, want) {
			t.Fatalf("role IDs = %#v, want %#v", got, want)
		}
	})

	t.Run("no role flag", func(t *testing.T) {
		_, err := resolveChatGroupRoleSetUserRoleIDs(newCommand(t))
		if err == nil || !strings.Contains(err.Error(), "缺少必填参数 --role-id") {
			t.Fatalf("error = %v, want missing --role-id validation", err)
		}
	})
}

func TestCrossPlatformCoverageChatCommandValidationAndSuccessEdges(t *testing.T) {
	previousDeps, previousArgs := deps, os.Args
	os.Args = []string{"dws", "chat"}
	t.Cleanup(func() { deps, os.Args = previousDeps, previousArgs })
	caller := &productExampleCaller{}
	if got := formatChatMessageListAllTime(0); got == "" {
		t.Fatal("formatChatMessageListAllTime returned empty string")
	}

	commands := [][]string{
		{"chmod", "chat.read", "--ttl="},
		{"chmod", "chat.read", "--conversation-id=cid"},
		{"message", "list", "--group=cid", "--time=2026-01-01", "--limit=1"},
		{"message", "list", "--user=D-user", "--time=2026-01-01", "--limit=1"},
		{"message", "list", "--open-dingtalk-id=D-user", "--time=2026-01-01", "--direction=sideways"},
		{"message", "list-direct", "--user=D-user", "--limit=1"},
		{"message", "list-all"},
		{"message", "list-all", "--end=2026-01-02T00:00:00Z"},
		{"message", "list-all", "--end=bad"},
		{"message", "list-all", "--start=not-a-time", "--end=2026-01-02T00:00:00Z"},
		{"message", "list-all", "--start=2026-01-01 00:00:00", "--end=bad"},
		{"message", "list-all", "--start=2026-01-02 00:00:00", "--end=2026-01-01 00:00:00"},
		{"message", "list-all", "--start=2027-01-01 00:00:00"},
		{"message", "list-by-sender", "--sender-user-id=u1", "--start=bad"},
		{"message", "list-by-sender", "--sender-user-id=u1", "--start=2026-01-01T00:00:00Z", "--end=bad"},
		{"message", "list-by-sender", "--sender-user-id=u1", "--start=2026-01-02T00:00:00Z", "--end=2026-01-01T00:00:00Z"},
		{"message", "list-by-sender", "--sender-user-id=u1", "--end=2026-01-02T00:00:00Z"},
		{"message", "list-by-sender", "--sender-user-id=u1", "--start=2026-01-01T00:00:00Z", "--end=2026-01-02T00:00:00Z"},
		{"message", "list-by-sender", "--sender-open-dingtalk-id=D1", "--start=2026-01-01T00:00:00Z"},
		{"message", "list-mentions", "--start=bad", "--end=2026-01-02T00:00:00Z"},
		{"message", "list-mentions", "--start=2026-01-01T00:00:00Z", "--end=bad"},
		{"message", "list-mentions", "--start=2026-01-02T00:00:00Z", "--end=2026-01-01T00:00:00Z"},
		{"message", "list-mentions", "--start=2026-01-01T00:00:00Z", "--end=2026-01-02T00:00:00Z", "--group=cid"},
		{"message", "search", "--query=q", "--start=bad", "--end=2026-01-02T00:00:00Z"},
		{"message", "search", "--query=q", "--start=2026-01-01T00:00:00Z", "--end=bad"},
		{"message", "search", "--query=q", "--start=2026-01-02T00:00:00Z", "--end=2026-01-01T00:00:00Z"},
		{"message", "search", "--query=q", "--start=2026-01-01T00:00:00Z", "--end=2026-01-02T00:00:00Z", "--group=cid"},
		{"message", "recall", "--conversation-id=cid", "--msg-id=mid"},
		{"category", "delete", "--category-id=1"},
		{"category", "rename", "--category-id=1", "--title=renamed"},
		{"category", "add-conv", "--group=cid", "--category-ids=1,2"},
		{"category", "remove-conv", "--group=cid", "--category-ids=1,2"},
		{"message", "list-by-ids", "--msg-ids=" + strings.Repeat("id,", 51) + "last"},
		{"group", "transfer-owner", "--group=cid", "--new-owner=D-owner"},
		{"group", "transfer-owner", "--group=cid", "--new-owner=DAAAAAAAAAAAiE"},
		{"group", "update-icon", "--group=cid", "--icon-media-id=@valid"},
		{"group", "set-history", "--group=cid", "--option=ALL"},
		{"group", "audit-join-validation", "--conversation-id=cid", "--record-id=1", "--applicant=D1", "--inviter=D2", "--status=AuditApprove", "--description=ok"},
		{"mark-read", "--conversation-id=cid", "--message-id=mid"},
		{"text", "translate", "--query=hello", "--to=zh_CN"},
		{"group-role", "set-user", "--group=cid", "--user=D1", "--role-id=r1"},
		{"group-role", "remove-user", "--group=cid", "--user=D1", "--role-ids=r1"},
		{"group-role", "query-user", "--group=cid", "--user=D1"},
		{"group", "set-admin", "--group=cid", "--users=u1,D1"},
		{"group-mute-member", "--group=cid", "--users=D1", "--mute-time=300000"},
		{"group-mute-member", "--group=cid", "--users=u1", "--off"},
	}
	for _, args := range commands {
		_ = runChatCoverageCommand(t, caller, args...)
	}
	for _, tc := range []struct {
		path  []string
		flags map[string]string
	}{
		{[]string{"message", "search"}, map[string]string{"query": "q"}},
		{[]string{"message", "recall"}, map[string]string{"conversation-id": "cid"}},
		{[]string{"category", "rename"}, map[string]string{"category-id": "1"}},
		{[]string{"category", "add-conv"}, map[string]string{"group": "cid"}},
		{[]string{"category", "remove-conv"}, map[string]string{"group": "cid"}},
		{[]string{"mark-read"}, map[string]string{"conversation-id": "cid"}},
	} {
		_ = runChatCoverageDirect(t, tc.path, tc.flags)
	}
	_ = runChatCoverageCommand(t, &scriptedToolCaller{steps: []scriptedToolStep{{text: `{"result":{"list":[{"memberRoleType":1,"openDingtalkId":"D-owner"}]}}`}}}, "group", "members", "remove", "--id=cid", "--users=D-owner")
	_ = runChatCoverageCommand(t, &scriptedToolCaller{steps: []scriptedToolStep{{text: `{"result":[{"userId":"u1","openDingTalkId":"D1"}]}`}, {text: `{}`}}}, "group-mute-member", "--group=cid", "--users=u1", "--off")
}

func TestCrossPlatformCoverageChatCreateAndMessageSendEdges(t *testing.T) {
	previousDeps, previousArgs := deps, os.Args
	os.Args = []string{"dws", "chat", "--debug"}
	t.Cleanup(func() { deps, os.Args = previousDeps, previousArgs })

	profile := `{"result":{"userId":"owner"}}`
	for _, response := range []scriptedToolStep{
		{text: `{"result":{"openCid":"cid-new","cid":"legacy"}}`},
		{text: `not-json`},
		{err: errors.New("create")},
	} {
		caller := &scriptedToolCaller{steps: []scriptedToolStep{{text: profile}, response}}
		_ = runChatCoverageCommand(t, caller, "group", "create", "--name=group", "--users=owner,u2", "--thread")
	}

	file := filepath.Join(t.TempDir(), "message.txt")
	if err := os.WriteFile(file, []byte("content"), 0o600); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		args  []string
		steps []scriptedToolStep
		dry   bool
	}{
		{args: []string{"message", "send", "--group=cid", "--text=hello", "--at-all", "--at-open-dingtalk-ids=D1,D2", "--uuid=u"}},
		{args: []string{"message", "send", "--user=D1", "--text=hello", "--uuid=u", "--debug"}},
		{args: []string{"message", "send", "--open-dingtalk-id=D1", "--text=hello", "--uuid=u"}},
		{args: []string{"message", "send", "--user=u1", "--text=hello", "--uuid=u", "--debug"}, steps: []scriptedToolStep{{err: errors.New("contact")}, {err: errors.New("search")}, {text: `{}`}}},
		{args: []string{"message", "send", "--user=u1", "--text=hello", "--verbose"}, steps: []scriptedToolStep{{text: `{"result":[{"userId":"u1","openDingTalkId":"D1"}]}`}, {text: `{}`}}},
		{args: []string{"message", "send", "--group=cid", "--msg-type=image"}},
		{args: []string{"message", "send", "--group=cid", "--msg-type=image", "--media-id=@media", "--uuid=u"}},
		{args: []string{"message", "send", "--open-dingtalk-id=D1", "--msg-type=image", "--media-id=@media"}},
		{args: []string{"message", "send", "--user=u1", "--msg-type=image", "--media-id=@media", "--uuid=u"}, steps: []scriptedToolStep{{err: errors.New("contact")}, {err: errors.New("search")}, {text: `{}`}}},
		{args: []string{"message", "send", "--group=cid", "--msg-type=file", "--dentry-id=1"}},
		{args: []string{"message", "send", "--group=cid", "--msg-type=file"}},
		{args: []string{"message", "send", "--group=cid", "--msg-type=file", "--dentry-id=1", "--space-id=2", "--file-name=f.txt", "--file-size=7"}},
		{args: []string{"message", "send", "--group=cid", "--msg-type=file", "--file-path=" + file, "--dentry-id=1", "--space-id=2"}},
		{args: []string{"message", "send", "--group=cid", "--msg-type=file", "--file-path=" + filepath.Join(t.TempDir(), "missing")}},
		{args: []string{"message", "send", "--group=cid", "--msg-type=file", "--file-path=" + file}, dry: true},
		{args: []string{"message", "send", "--group=cid", "--msg-type=file", "--file-path=" + file}, steps: []scriptedToolStep{{text: `{"resourceUrl":"https://upload","uploadKey":"key"}`}, {text: `{"dentryId":1,"spaceId":2}`}, {text: `{}`}}},
		{args: []string{"message", "send", "--group=cid", "--msg-type=file", "--file-path=" + file}, steps: []scriptedToolStep{{err: errors.New("init")}}},
		{args: []string{"message", "send", "--group=cid", "--msg-type=file", "--file-path=" + file}, steps: []scriptedToolStep{{text: `{"resourceUrl":"https://upload","uploadKey":"key"}`}, {text: `{}`}}},
		{args: []string{"message", "send", "--group=cid", "--msg-type=unknown"}},
	}
	oldPut := httpPutFile
	httpPutFile = func(context.Context, string, map[string]string, string, int64) error { return nil }
	t.Cleanup(func() { httpPutFile = oldPut })
	for _, tc := range tests {
		caller := &scriptedToolCaller{steps: tc.steps, dry: tc.dry}
		_ = runChatCoverageCommand(t, caller, tc.args...)
	}
}

func TestCrossPlatformCoverageChatNativeSendGroupRoles(t *testing.T) {
	previousDeps, previousArgs := deps, os.Args
	os.Args = []string{"dws", "chat"}
	t.Cleanup(func() { deps, os.Args = previousDeps, previousArgs })

	for _, tc := range []struct {
		name    string
		args    []string
		roles   []string
		wantErr string
	}{
		{name: "group role arrays", args: []string{"--conversation-id=cid", "--content=<@roleA> <@roleB>", "--at-open-group-role-ids=roleA, roleB,roleA"}, roles: []string{"roleA", "roleB"}},
		{name: "omitted flag", args: []string{"--conversation-id=cid", "--content=hi"}},
		{name: "direct message", args: []string{"--open-dingtalk-id=" + helperCurrentDOpenID, "--content=<@roleA>", "--at-open-group-role-ids=roleA"}, wantErr: "仅支持群聊"},
		{name: "image", args: []string{"--conversation-id=cid", "--msg-type=image", "--media-id=media", "--at-open-group-role-ids=roleA"}, wantErr: "仅支持群聊"},
		{name: "mismatched placeholder", args: []string{"--conversation-id=cid", "--content=hi", "--at-open-group-role-ids=roleA"}, wantErr: "缺少群身份占位符"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			caller := &scriptedToolCaller{}
			err := runChatCoverageCommand(t, caller, append([]string{"message", "send"}, tc.args...)...)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) || caller.calls != 0 {
					t.Fatalf("expected %q before any call, got error=%v calls=%d", tc.wantErr, err, caller.calls)
				}
				return
			}
			if err != nil || caller.calls != 1 || caller.tool != "send_personal_message" {
				t.Fatalf("expected one send_personal_message call, got error=%v calls=%d tool=%s", err, caller.calls, caller.tool)
			}
			got, present := caller.args["atOpenGroupRoleIds"]
			if present != (tc.roles != nil) || (present && !reflect.DeepEqual(got, tc.roles)) {
				t.Fatalf("atOpenGroupRoleIds = %#v (present=%t), want %v", got, present, tc.roles)
			}
		})
	}
}

func TestCrossPlatformCoverageChatNativeSendCardMentions(t *testing.T) {
	previousDeps, previousArgs := deps, os.Args
	os.Args = []string{"dws", "chat"}
	t.Cleanup(func() { deps, os.Args = previousDeps, previousArgs })

	t.Run("group forwards mention arguments", func(t *testing.T) {
		caller := &scriptedToolCaller{}
		err := runChatCoverageCommand(t, caller,
			"message", "send-card",
			"--conversation-id=cid",
			"--at-open-dingtalk-ids=D1,D2,D1",
			"--at-all",
		)
		if err != nil {
			t.Fatal(err)
		}
		want := map[string]any{
			"openConversationId": "cid",
			"atOpenDingTalkIds":  []string{"D1", "D2"},
			"atAll":              true,
		}
		if caller.calls != 1 || caller.server != "im" || caller.tool != "create_and_send_card" || !reflect.DeepEqual(caller.args, want) {
			t.Fatalf("call = count:%d server:%q tool:%q args:%#v, want %#v", caller.calls, caller.server, caller.tool, caller.args, want)
		}
	})

	for _, tc := range []struct {
		name string
		args []string
	}{
		{name: "member mention rejects direct message", args: []string{"--open-dingtalk-id=D1", "--at-open-dingtalk-ids=D2"}},
		{name: "at all rejects direct message", args: []string{"--open-dingtalk-id=D1", "--at-all"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			caller := &scriptedToolCaller{}
			err := runChatCoverageCommand(t, caller, append([]string{"message", "send-card"}, tc.args...)...)
			if err == nil || !strings.Contains(err.Error(), "only supported with --conversation-id") {
				t.Fatalf("error = %v, want group-only mention validation", err)
			}
			if caller.calls != 0 {
				t.Fatalf("invalid direct-message mentions made %d tool calls", caller.calls)
			}
		})
	}
}

func TestCrossPlatformCoverageChatSendCardHiddenAliasesMapToCanonicalPayload(t *testing.T) {
	previousDeps, previousArgs := deps, os.Args
	os.Args = []string{"dws", "chat"}
	t.Cleanup(func() { deps, os.Args = previousDeps, previousArgs })

	for _, tc := range []struct {
		name string
		args []string
		want map[string]any
	}{
		{
			name: "group alias",
			args: []string{"--group=cid"},
			want: map[string]any{"openConversationId": "cid"},
		},
		{
			name: "receiver alias",
			args: []string{"--receiver=DAAAAAAAAAAAiE"},
			want: map[string]any{"receiverOpenDingTalkId": "DAAAAAAAAAAAiE"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			caller := &scriptedToolCaller{}
			err := runChatCoverageCommand(t, caller, append([]string{"message", "send-card"}, tc.args...)...)
			if err != nil {
				t.Fatal(err)
			}
			if caller.calls != 1 || caller.server != "im" || caller.tool != "create_and_send_card" || !reflect.DeepEqual(caller.args, tc.want) {
				t.Fatalf("call = count:%d server:%q tool:%q args:%#v, want %#v", caller.calls, caller.server, caller.tool, caller.args, tc.want)
			}
		})
	}
}

func TestCrossPlatformCoverageChatNativeSendCardA2UIEngine(t *testing.T) {
	previousDeps, previousArgs := deps, os.Args
	os.Args = []string{"dws", "chat"}
	t.Cleanup(func() { deps, os.Args = previousDeps, previousArgs })

	t.Run("group payload uses a2ui card tool", func(t *testing.T) {
		caller := &scriptedToolCaller{}
		err := runChatCoverageCommand(t, caller,
			"message", "send-a2ui-card",
			"--conversation-id=cid",
			"--content=[\"message1\",\"message2\"]",
		)
		if err != nil {
			t.Fatal(err)
		}
		if caller.calls != 1 || caller.server != "im" || caller.tool != "create_and_send_a2ui_card" {
			t.Fatalf("call = count:%d server:%q tool:%q args:%#v", caller.calls, caller.server, caller.tool, caller.args)
		}
		if caller.args["openConversationId"] != "cid" {
			t.Fatalf("openConversationId = %#v", caller.args["openConversationId"])
		}
		messages, ok := caller.args["a2uiMessages"].([]string)
		if !ok || !reflect.DeepEqual(messages, []string{"message1", "message2"}) {
			t.Fatalf("a2uiMessages = %#v", caller.args["a2uiMessages"])
		}
		if caller.args["summary"] != "互动卡片" || caller.args["protocolVersion"] != "1.0" || caller.args["flowStatus"] != "PROCESSING" {
			t.Fatalf("args = %#v", caller.args)
		}
		if caller.args["requestId"] == "" || caller.args["bizCardId"] == "" {
			t.Fatalf("missing generated ids: %#v", caller.args)
		}
	})

	t.Run("explicit summary preserves card payload", func(t *testing.T) {
		caller := &scriptedToolCaller{}
		err := runChatCoverageCommand(t, caller, "message", "send-a2ui-card", "--conversation-id=cid", "--content=[\"message\"]", "--summary=等待你确认操作")
		if err != nil {
			t.Fatal(err)
		}
		if caller.args["summary"] != "等待你确认操作" || !reflect.DeepEqual(caller.args["a2uiMessages"], []string{"message"}) {
			t.Fatalf("args = %#v", caller.args)
		}
	})

	t.Run("blank explicit summary fails before send", func(t *testing.T) {
		caller := &scriptedToolCaller{}
		err := runChatCoverageCommand(t, caller, "message", "send-a2ui-card", "--conversation-id=cid", "--content=[\"message\"]", "--summary=  ")
		if err == nil || !strings.Contains(err.Error(), "--summary must not be blank") || caller.calls != 0 {
			t.Fatalf("error = %v, calls = %d", err, caller.calls)
		}
	})

	t.Run("group send without reply flag omits replyTo", func(t *testing.T) {
		caller := &scriptedToolCaller{}
		err := runChatCoverageCommand(t, caller, "message", "send-a2ui-card", "--conversation-id=cid", "--content=[\"message\"]")
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := caller.args["replyTo"]; ok {
			t.Fatalf("replyTo present without flag: %#v", caller.args)
		}
	})

	t.Run("reply flag passes nested replyTo in group", func(t *testing.T) {
		caller := &scriptedToolCaller{}
		err := runChatCoverageCommand(t, caller,
			"message", "send-a2ui-card",
			"--conversation-id=cid",
			"--content=[\"message\"]",
			"--reference-open-message-id=omsg123",
		)
		if err != nil {
			t.Fatal(err)
		}
		if caller.calls != 1 || caller.server != "im" || caller.tool != "create_and_send_a2ui_card" {
			t.Fatalf("call = count:%d server:%q tool:%q", caller.calls, caller.server, caller.tool)
		}
		if !reflect.DeepEqual(caller.args["replyTo"], map[string]any{"referenceOpenMessageId": "omsg123"}) {
			t.Fatalf("replyTo = %#v", caller.args["replyTo"])
		}
	})

	t.Run("reply flag passes nested replyTo in direct message", func(t *testing.T) {
		caller := &scriptedToolCaller{}
		err := runChatCoverageCommand(t, caller,
			"message", "send-a2ui-card",
			"--open-dingtalk-id=DAAAAAAAAAAAiE",
			"--content=[\"message\"]",
			"--reference-open-message-id=omsg123",
		)
		if err != nil {
			t.Fatal(err)
		}
		if caller.args["receiverOpenDingTalkId"] != "DAAAAAAAAAAAiE" {
			t.Fatalf("receiverOpenDingTalkId = %#v", caller.args["receiverOpenDingTalkId"])
		}
		if !reflect.DeepEqual(caller.args["replyTo"], map[string]any{"referenceOpenMessageId": "omsg123"}) {
			t.Fatalf("replyTo = %#v", caller.args["replyTo"])
		}
	})

	for _, target := range []struct {
		name string
		flag string
	}{
		{"group", "--conversation-id=cid"},
		// A userId requires resolution, so invalid input must also prevent that call.
		{"direct user", "--open-dingtalk-id=user123"},
	} {
		for _, reference := range []struct {
			name  string
			value string
		}{
			{"empty", ""},
			{"spaces", "  "},
			{"whitespace", "\t\r\n"},
		} {
			t.Run(target.name+" rejects "+reference.name+" reference before any call", func(t *testing.T) {
				caller := &scriptedToolCaller{}
				err := runChatCoverageCommand(t, caller,
					"message", "send-a2ui-card", target.flag,
					"--content=[\"message\"]",
					"--reference-open-message-id="+reference.value,
				)
				if err == nil || !strings.Contains(err.Error(), "--reference-open-message-id must not be blank") {
					t.Fatalf("error = %v", err)
				}
				if code := apperrors.ExitCode(err); code != apperrors.ExitCodeValidation {
					t.Fatalf("exit code = %d, want %d; error = %v", code, apperrors.ExitCodeValidation, err)
				}
				if caller.calls != 0 {
					t.Fatalf("invalid reference made %d calls", caller.calls)
				}
			})
		}
	}

	for _, target := range []struct {
		name string
		flag string
	}{
		{"group", "--conversation-id=cid"},
		{"direct", "--open-dingtalk-id=DAAAAAAAAAAAiE"},
	} {
		t.Run(target.name+" trims reference message id", func(t *testing.T) {
			caller := &scriptedToolCaller{}
			err := runChatCoverageCommand(t, caller,
				"message", "send-a2ui-card", target.flag,
				"--content=[\"message\"]",
				"--reference-open-message-id= \tomsg123\r\n",
			)
			if err != nil {
				t.Fatal(err)
			}
			if caller.calls != 1 || caller.tool != "create_and_send_a2ui_card" ||
				!reflect.DeepEqual(caller.args["replyTo"], map[string]any{"referenceOpenMessageId": "omsg123"}) {
				t.Fatalf("calls = %d, tool = %q, replyTo = %#v", caller.calls, caller.tool, caller.args["replyTo"])
			}
		})
	}

	t.Run("reply flag combines with extension support-forward and annotations", func(t *testing.T) {
		caller := &scriptedToolCaller{}
		err := runChatCoverageCommand(t, caller,
			"message", "send-a2ui-card",
			"--conversation-id=cid",
			"--content=[\"message\"]",
			"--reference-open-message-id=omsg123",
			"--support-forward",
			"--extension={\"hide_avatar\":\"true\"}",
			"--summary=等待你确认操作",
			"--a2ui-annotations=[{\"component\":\"x\"}]",
		)
		if err != nil {
			t.Fatal(err)
		}
		if caller.args["supportForward"] != true || caller.args["summary"] != "等待你确认操作" {
			t.Fatalf("supportForward = %#v, summary = %#v", caller.args["supportForward"], caller.args["summary"])
		}
		if !reflect.DeepEqual(caller.args["replyTo"], map[string]any{"referenceOpenMessageId": "omsg123"}) {
			t.Fatalf("replyTo = %#v", caller.args["replyTo"])
		}
		if _, ok := caller.args["a2uiAnnotations"]; !ok {
			t.Fatalf("a2uiAnnotations missing: %#v", caller.args)
		}
		if !reflect.DeepEqual(caller.args["extension"], map[string]string{"hide_avatar": "true"}) {
			t.Fatalf("extension = %#v", caller.args["extension"])
		}
	})

	t.Run("direct message passes through D-form receiver", func(t *testing.T) {
		caller := &scriptedToolCaller{}
		err := runChatCoverageCommand(t, caller,
			"message", "send-a2ui-card",
			"--open-dingtalk-id=DAAAAAAAAAAAiE",
			"--content=[\"message\"]",
		)
		if err != nil {
			t.Fatal(err)
		}
		if caller.calls != 1 || caller.tool != "create_and_send_a2ui_card" || caller.args["receiverOpenDingTalkId"] != "DAAAAAAAAAAAiE" {
			t.Fatalf("call = count:%d tool:%q args:%#v", caller.calls, caller.tool, caller.args)
		}
	})

	t.Run("direct message resolves userId receiver like streaming path", func(t *testing.T) {
		caller := &scriptedToolCaller{steps: []scriptedToolStep{
			{text: `{"result":[{"userId":"u1","openDingTalkId":"DAAAAAAAAAAAiE"}]}`},
			{text: `{}`},
		}}
		err := runChatCoverageCommand(t, caller,
			"message", "send-a2ui-card",
			"--open-dingtalk-id=u1",
			"--content=[\"message\"]",
		)
		if err != nil {
			t.Fatal(err)
		}
		if len(caller.argsLog) != 2 {
			t.Fatalf("expected 2 calls, got %d: %#v", len(caller.argsLog), caller.argsLog)
		}
		last := caller.argsLog[len(caller.argsLog)-1]
		if caller.toolLog[len(caller.toolLog)-1] != "create_and_send_a2ui_card" || last["receiverOpenDingTalkId"] != "DAAAAAAAAAAAiE" {
			t.Fatalf("last call tool:%q args:%#v", caller.toolLog[len(caller.toolLog)-1], last)
		}
	})

	t.Run("direct message userId resolution failure aborts a2ui send", func(t *testing.T) {
		caller := &scriptedToolCaller{steps: []scriptedToolStep{
			{err: errors.New("contact lookup unavailable")},
		}}
		err := runChatCoverageCommand(t, caller,
			"message", "send-a2ui-card",
			"--open-dingtalk-id=u1",
			"--content=[\"message\"]",
		)
		if err == nil {
			t.Fatal("expected userId resolution failure to propagate to caller")
		}
		if len(caller.toolLog) == 0 {
			t.Fatal("expected contact resolution attempts before failure")
		}
		for _, tool := range caller.toolLog {
			if tool == "create_and_send_a2ui_card" {
				t.Fatalf("a2ui send executed despite resolution failure: %#v", caller.toolLog)
			}
		}
	})

	t.Run("a2ui mention flags pass through atOpenDingTalkIds and atAll for group", func(t *testing.T) {
		caller := &scriptedToolCaller{}
		err := runChatCoverageCommand(t, caller,
			"message", "send-a2ui-card",
			"--conversation-id=cid",
			"--content=[\"{\\\"version\\\":\\\"v1.0\\\",\\\"updateComponents\\\":{\\\"surfaceId\\\":\\\"s\\\",\\\"components\\\":[{\\\"id\\\":\\\"m\\\",\\\"component\\\":\\\"Markdown\\\",\\\"content\\\":\\\"hi <a atId=\\\\\\\"DAAAAAAAAAAAiE\\\\\\\">nick</a> and <a atId=\\\\\\\"all\\\\\\\">everyone</a>\\\"}]}}\"]",
			"--at-open-dingtalk-ids=DAAAAAAAAAAAiE",
			"--at-all",
		)
		if err != nil {
			t.Fatal(err)
		}
		if caller.calls != 1 || caller.tool != "create_and_send_a2ui_card" {
			t.Fatalf("call = count:%d tool:%q", caller.calls, caller.tool)
		}
		atList, ok := caller.args["atOpenDingTalkIds"].([]string)
		if !ok || !reflect.DeepEqual(atList, []string{"DAAAAAAAAAAAiE"}) {
			t.Fatalf("atOpenDingTalkIds = %#v", caller.args["atOpenDingTalkIds"])
		}
		if caller.args["atAll"] != true {
			t.Fatalf("atAll = %#v", caller.args["atAll"])
		}
		if _, ok := caller.args["atIdList"]; ok {
			t.Fatalf("legacy atIdList must not be sent: %#v", caller.args)
		}
		messages, ok := caller.args["a2uiMessages"].([]string)
		if !ok || len(messages) != 1 {
			t.Fatalf("a2uiMessages = %#v", caller.args["a2uiMessages"])
		}
		if !strings.Contains(messages[0], `<a atId=\"10\">everyone</a>`) || strings.Contains(messages[0], `<a atId=\"all\">`) {
			t.Fatalf("at-all tag not rewritten to wire alias: %s", messages[0])
		}
	})

	t.Run("a2ui mention declarations over the raw limit are rejected", func(t *testing.T) {
		ids := make([]string, 0, 101)
		for i := 0; i < 101; i++ {
			ids = append(ids, "DAAAAAAAAAAAiE")
		}
		caller := &scriptedToolCaller{}
		err := runChatCoverageCommand(t, caller,
			"message", "send-a2ui-card",
			"--conversation-id=cid",
			"--content=[\"message\"]",
			"--at-open-dingtalk-ids="+strings.Join(ids, ","),
		)
		if err == nil || !strings.Contains(err.Error(), "不能超过 100") {
			t.Fatalf("err = %v, want raw declaration limit rejection", err)
		}
		if caller.calls != 0 {
			t.Fatalf("over-limit declarations made %d calls", caller.calls)
		}
	})

	t.Run("a2ui malformed mention messages are rejected before send", func(t *testing.T) {
		for _, flag := range []string{"--at-open-dingtalk-ids=DAAAAAAAAAAAiE", "--at-all"} {
			caller := &scriptedToolCaller{}
			err := runChatCoverageCommand(t, caller,
				"message", "send-a2ui-card", "--conversation-id=cid",
				"--content=[\"not-json\"]", flag,
			)
			if err == nil || !strings.Contains(err.Error(), "消息[0] JSON 无效") {
				t.Fatalf("error = %v, want malformed message diagnostic", err)
			}
			if caller.calls != 0 {
				t.Fatalf("malformed messages made %d calls", caller.calls)
			}
		}
	})

	t.Run("a2ui mention flags reject inconsistent body", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			args []string
			want string
		}{
			{"declared but unused", []string{"--at-open-dingtalk-ids=DAAAAAAAAAAAiE"}, "未使用: DAAAAAAAAAAAiE"},
			{"at-all without all tag", []string{"--at-all"}, "<a atId=\"all\">"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				caller := &scriptedToolCaller{}
				args := append([]string{
					"message", "send-a2ui-card",
					"--conversation-id=cid",
					"--content=[\"{}\"]",
				}, tc.args...)
				err := runChatCoverageCommand(t, caller, args...)
				if err == nil || !strings.Contains(err.Error(), tc.want) {
					t.Fatalf("err = %v, want mention consistency rejection containing %q", err, tc.want)
				}
				if caller.calls != 0 {
					t.Fatalf("inconsistent mentions made %d calls", caller.calls)
				}
			})
		}
	})

	t.Run("a2ui legacy body without mention flags is preserved", func(t *testing.T) {
		caller := &scriptedToolCaller{}
		err := runChatCoverageCommand(t, caller,
			"message", "send-a2ui-card",
			"--conversation-id=cid",
			"--content=[\"{\\\"version\\\":\\\"v1.0\\\",\\\"updateComponents\\\":{\\\"surfaceId\\\":\\\"s\\\",\\\"components\\\":[{\\\"id\\\":\\\"m\\\",\\\"component\\\":\\\"Markdown\\\",\\\"content\\\":\\\"hi <a atId=\\\\\\\"DAAAAAAAAAAAiE\\\\\\\">nick</a>\\\"}]}}\"]",
		)
		if err != nil {
			t.Fatalf("err = %v, want legacy send success", err)
		}
		if caller.calls != 1 {
			t.Fatalf("undeclared atId made %d calls", caller.calls)
		}
	})

	t.Run("a2ui invalid at id is rejected", func(t *testing.T) {
		caller := &scriptedToolCaller{}
		err := runChatCoverageCommand(t, caller,
			"message", "send-a2ui-card",
			"--conversation-id=cid",
			"--content=[\"message\"]",
			"--at-open-dingtalk-ids=not-a-d-form-id",
		)
		if err == nil || !strings.Contains(err.Error(), "不符合当前 D 版本 openDingTalkId 格式") {
			t.Fatalf("err = %v, want invalid at id rejection", err)
		}
		if caller.calls != 0 {
			t.Fatalf("invalid at id made %d calls", caller.calls)
		}
	})

	t.Run("a2ui mention flags rejected for direct message", func(t *testing.T) {
		for _, tc := range []string{"--at-open-dingtalk-ids=DAAAAAAAAAAAiE", "--at-all"} {
			caller := &scriptedToolCaller{}
			err := runChatCoverageCommand(t, caller,
				"message", "send-a2ui-card",
				"--open-dingtalk-id=DAAAAAAAAAAAiE",
				"--content=[\"message\"]",
				tc,
			)
			if err == nil || !strings.Contains(err.Error(), "单聊不接受 @ 参数") {
				t.Fatalf("flag %s: err = %v, want direct-message mention rejection", tc, err)
			}
			if caller.calls != 0 {
				t.Fatalf("flag %s made %d calls", tc, caller.calls)
			}
		}
	})

	t.Run("invalid a2ui content makes no call", func(t *testing.T) {
		for _, content := range []string{"", "plain text", "{\"message\":\"x\"}", "[1]", "[]"} {
			caller := &scriptedToolCaller{}
			err := runChatCoverageCommand(t, caller,
				"message", "send-a2ui-card",
				"--conversation-id=cid",
				"--content="+content,
			)
			if err == nil {
				t.Fatalf("content %q unexpectedly succeeded", content)
			}
			if caller.calls != 0 {
				t.Fatalf("content %q made %d calls", content, caller.calls)
			}
		}
	})
}

func TestCrossPlatformCoverageChatGroupAuditJoinValidationUsesCanonicalAndAliasPayload(t *testing.T) {
	previousDeps, previousArgs := deps, os.Args
	os.Args = []string{"dws", "chat"}
	t.Cleanup(func() { deps, os.Args = previousDeps, previousArgs })

	for _, tc := range []struct {
		name string
		flag string
	}{
		{name: "canonical conversation-id", flag: "--conversation-id=cid"},
		{name: "hidden group alias", flag: "--group=cid"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			caller := &scriptedToolCaller{}
			err := runChatCoverageCommand(t, caller,
				"group", "audit-join-validation",
				tc.flag,
				"--record-id=123",
				"--applicant=D-applicant",
				"--inviter=D-inviter",
				"--status=AuditDelete",
				"--description=deny",
			)
			if err != nil {
				t.Fatal(err)
			}
			want := map[string]any{
				"openConversationId": "cid",
				"applyRecordId":      int64(123),
				"applicantUid":       "D-applicant",
				"inviterUid":         "D-inviter",
				"status":             "AuditDelete",
				"auditDescription":   "deny",
			}
			if caller.calls != 1 || caller.server != "im" || caller.tool != "audit_join_group" || !reflect.DeepEqual(caller.args, want) {
				t.Fatalf("call = count:%d server:%q tool:%q args:%#v, want %#v", caller.calls, caller.server, caller.tool, caller.args, want)
			}
		})
	}
}

func TestCrossPlatformCoverageChatIMIDMigrationRequiredFlagErrors(t *testing.T) {
	previousDeps, previousArgs := deps, os.Args
	os.Args = []string{"dws", "chat"}
	t.Cleanup(func() { deps, os.Args = previousDeps, previousArgs })

	tests := []struct {
		name string
		path []string
		flag map[string]string
		want string
	}{
		{name: "message list mutually exclusive targets", path: []string{"message", "list"}, flag: map[string]string{"conversation-id": "cid", "user": "u1", "time": "2026-01-01"}, want: "mutually exclusive"},
		{name: "message list missing target", path: []string{"message", "list"}, flag: map[string]string{"time": "2026-01-01"}, want: "--conversation-id, --user or --open-dingtalk-id is required"},
		{name: "topic replies missing conversation", path: []string{"message", "list-topic-replies"}, flag: map[string]string{"topic-id": "t1"}, want: "conversation-id"},
		{name: "read status missing conversation", path: []string{"message", "read-status"}, flag: map[string]string{"message-id": "m1"}, want: "conversation-id"},
		{name: "read status conflicting aliases", path: []string{"message", "read-status"}, flag: map[string]string{"conversation-id": "cid1", "group": "cid2", "message-id": "m1"}, want: "conflicts"},
		{name: "read status missing message", path: []string{"message", "read-status"}, flag: map[string]string{"conversation-id": "cid"}, want: "message-id"},
		{name: "update text emotion missing message", path: []string{"message", "update-text-emotion"}, flag: map[string]string{"conversation-id": "cid", "old-emotion-id": "e1", "emotion-id": "e2", "emotion-name": "n", "text": "t", "background-id": "b"}, want: "message-id"},
		{name: "update text emotion missing detail flag", path: []string{"message", "update-text-emotion"}, flag: map[string]string{"conversation-id": "cid", "message-id": "m1", "old-emotion-id": "e1", "emotion-id": "e2", "emotion-name": "n", "text": "t"}, want: "background-id"},
		{name: "transfer owner missing conversation", path: []string{"group", "transfer-owner"}, flag: map[string]string{"new-owner": "D1"}, want: "conversation-id"},
		{name: "invite url missing conversation", path: []string{"group", "invite-url"}, want: "conversation-id"},
		{name: "quit missing conversation", path: []string{"group", "quit"}, want: "conversation-id"},
		{name: "update icon missing conversation", path: []string{"group", "update-icon"}, flag: map[string]string{"icon-media-id": "@media"}, want: "conversation-id"},
		{name: "update settings missing conversation", path: []string{"group", "update-settings"}, flag: map[string]string{"setting-key": "searchable"}, want: "conversation-id"},
		{name: "set admin missing conversation", path: []string{"group", "set-admin"}, flag: map[string]string{"users": "D1"}, want: "conversation-id"},
		{name: "role list missing conversation", path: []string{"group-role", "list"}, want: "group"},
		{name: "role add missing conversation", path: []string{"group-role", "add"}, flag: map[string]string{"name": "role"}, want: "conversation-id"},
		{name: "role update missing conversation", path: []string{"group-role", "update"}, flag: map[string]string{"role-id": "r1", "name": "role"}, want: "conversation-id"},
		{name: "role remove missing conversation", path: []string{"group-role", "remove"}, flag: map[string]string{"role-id": "r1"}, want: "conversation-id"},
		{name: "role set user missing conversation", path: []string{"group-role", "set-user"}, flag: map[string]string{"user": "D1", "role-id": "r1"}, want: "conversation-id"},
		{name: "role remove user missing conversation", path: []string{"group-role", "remove-user"}, flag: map[string]string{"user": "D1", "role-ids": "r1"}, want: "conversation-id"},
		{name: "role query user missing conversation", path: []string{"group-role", "query-user"}, flag: map[string]string{"user": "D1"}, want: "conversation-id"},
		{name: "bots missing legacy group", path: []string{"group", "bots"}, want: "group"},
		{name: "bots rejects migrated conversation id", path: []string{"group", "bots"}, flag: map[string]string{"conversation-id": "cid"}, want: "no such flag"},
		{name: "dismiss missing conversation", path: []string{"group", "dismiss"}, flag: map[string]string{"yes": "true"}, want: "conversation-id"},
		{name: "set history missing conversation", path: []string{"group", "set-history"}, flag: map[string]string{"option": "ALL"}, want: "conversation-id"},
		{name: "set pin missing message", path: []string{"message", "set-pin-msg"}, flag: map[string]string{"open-conversation-id": "cid"}, want: "message-id"},
		{name: "unset pin missing message", path: []string{"message", "unset-pin-msg"}, flag: map[string]string{"open-conversation-id": "cid"}, want: "message-id"},
		{name: "audit join missing conversation", path: []string{"group", "audit-join-validation"}, flag: map[string]string{"record-id": "1", "applicant": "D1", "inviter": "D2", "status": "AuditApprove"}, want: "conversation-id"},
		{name: "set top missing message", path: []string{"message", "set-top-msg"}, flag: map[string]string{"open-conversation-id": "cid"}, want: "message-id"},
		{name: "unset top missing message", path: []string{"message", "unset-top-msg"}, flag: map[string]string{"open-conversation-id": "cid"}, want: "message-id"},
		{name: "update alias missing conversation", path: []string{"group", "update-alias"}, flag: map[string]string{"alias-title": "alias"}, want: "conversation-id"},
		{name: "notice create missing conversation", path: []string{"group", "notice", "create"}, flag: map[string]string{"content": "hello"}, want: "conversation-id"},
		{name: "notice edit missing conversation", path: []string{"group", "notice", "edit"}, flag: map[string]string{"notice-id": "n1", "content": "hello"}, want: "conversation-id"},
		{name: "notice get missing conversation", path: []string{"group", "notice", "get"}, flag: map[string]string{"notice-id": "n1"}, want: "conversation-id"},
		{name: "notice list missing conversation", path: []string{"group", "notice", "list"}, want: "conversation-id"},
	}

	probe := newChatCommand()
	messageList, _, err := probe.Find([]string{"message", "list"})
	if err != nil {
		t.Fatal(err)
	}
	if got, err := chatConversationID(messageList); err != nil || got != "" {
		t.Fatalf("empty chatConversationID = %q, %v", got, err)
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := runChatCoverageDirect(t, tc.path, tc.flag)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want containing %q", err, tc.want)
			}
		})
	}
}

func TestCrossPlatformCoverageChatMessageReadStatusConversationAliasesExecute(t *testing.T) {
	for _, alias := range []string{"group", "id", "chat", "open-conversation-id"} {
		t.Run(alias, func(t *testing.T) {
			caller := &scriptedToolCaller{}
			if err := runChatCoverageCommand(t, caller, "message", "read-status", "--"+alias, "cid-1", "--message-id", "msg-1"); err != nil {
				t.Fatal(err)
			}
			if caller.server != "im" || caller.tool != "query_msg_read_status" {
				t.Fatalf("call = %s/%s, want im/query_msg_read_status", caller.server, caller.tool)
			}
			if got := caller.args["openConversationId"]; got != "cid-1" {
				t.Fatalf("openConversationId = %#v, want cid-1", got)
			}
			if got := caller.args["openMessageId"]; got != "msg-1" {
				t.Fatalf("openMessageId = %#v, want msg-1", got)
			}
		})
	}
}

func TestCrossPlatformCoverageChatWebhookReplyConversationAndDownloadEdges(t *testing.T) {
	previousDeps, previousArgs := deps, os.Args
	os.Args = []string{"dws", "chat"}
	t.Cleanup(func() { deps, os.Args = previousDeps, previousArgs })

	for _, step := range []scriptedToolStep{{text: `{}`}, {text: `not-json`}, {text: `{"errcode":1,"errmsg":"bad"}`}, {err: errors.New("webhook")}} {
		_ = runChatCoverageCommand(t, &scriptedToolCaller{steps: []scriptedToolStep{step}}, "message", "send-by-webhook", "--token=t", "--title=title", "--text=text")
	}
	directReply := &scriptedToolCaller{steps: []scriptedToolStep{
		{text: `{"result":[{"openMessageId":"mid","openConversationId":"cid"}]}`},
		{text: `{"success":true,"result":{"conversationInfo":{"openConversationId":"cid","convThreadEnabled":false}}}`},
		{text: `{}`},
	}}
	if err := runChatCoverageCommand(t, directReply, "message", "reply", "--conversation-id=cid", "--ref-msg-id=mid", "--ref-sender", helperCurrentDOpenID, "--text=reply", "--ai-tag", "--uuid=u"); err != nil {
		t.Fatal(err)
	}
	resolvedReply := &scriptedToolCaller{steps: []scriptedToolStep{
		{text: `{"result":[{"openMessageId":"mid","openConversationId":"cid"}]}`},
		{text: `{"success":true,"result":{"conversationInfo":{"openConversationId":"cid","convThreadEnabled":false}}}`},
		{text: `{"result":[{"userId":"u1","openDingTalkId":"D1"}]}`},
		{text: `{}`},
	}}
	if err := runChatCoverageCommand(t, resolvedReply, "message", "reply", "--conversation-id=cid", "--ref-msg-id=mid", "--ref-sender=u1", "--text=reply"); err != nil {
		t.Fatal(err)
	}
	_ = runChatCoverageCommand(t, &scriptedToolCaller{}, "conversation-info", "--open-dingtalk-id=D1")
	_ = runChatCoverageCommand(t, &scriptedToolCaller{}, "conversation-info", "--user=D1")
	_ = runChatCoverageCommand(t, &scriptedToolCaller{steps: []scriptedToolStep{{text: `{"result":[{"userId":"u1","openDingTalkId":"D1"}]}`}, {text: `{}`}}}, "conversation-info", "--user=u1")
	_ = runChatCoverageCommand(t, &scriptedToolCaller{}, "message", "send-card", "--open-dingtalk-id=D1")
	_ = runChatCoverageCommand(t, &scriptedToolCaller{}, "message", "send-card", "--receiver=D1")

	oldGet := httpGetFile
	t.Cleanup(func() { httpGetFile = oldGet })
	tmp := t.TempDir()
	base := []string{"message", "download-media", "--type=mediaId", "--resource-id=r", "--open-conversation-id=cid", "--message-id=mid"}
	_ = runChatCoverageCommand(t, &productExampleCaller{dry: true}, append(base, "--output="+filepath.Join(tmp, "dry"))...)
	for _, alias := range []string{"--msg-id=mid", "--open-message-id=mid"} {
		aliasArgs := []string{"message", "download-media", "--type=mediaId", "--resource-id=r", "--open-conversation-id=cid", alias, "--output=" + filepath.Join(tmp, "alias-dry")}
		_ = runChatCoverageCommand(t, &productExampleCaller{dry: true}, aliasArgs...)
	}
	missingMessageID := []string{"message", "download-media", "--type=mediaId", "--resource-id=r", "--open-conversation-id=cid", "--output=" + filepath.Join(tmp, "missing-id")}
	_ = runChatCoverageCommand(t, &productExampleCaller{dry: true}, missingMessageID...)
	for _, tc := range []struct {
		step scriptedToolStep
		out  string
		get  error
	}{
		{scriptedToolStep{err: errors.New("url")}, filepath.Join(tmp, "tool-error"), nil},
		{scriptedToolStep{text: `{}`}, filepath.Join(tmp, "parse-error"), nil},
		{scriptedToolStep{text: `{"resourceUrl":"https://example.test/file.txt"}`}, tmp + string(os.PathSeparator), nil},
		{scriptedToolStep{text: `{"resourceUrl":"https://example.test/file.txt"}`}, filepath.Join(tmp, "get-error"), errors.New("get")},
	} {
		httpGetFile = func(context.Context, string, map[string]string, string) error { return tc.get }
		_ = runChatCoverageCommand(t, &scriptedToolCaller{steps: []scriptedToolStep{tc.step}}, append(base, "--output="+tc.out)...)
	}
	blocker := filepath.Join(tmp, "blocker")
	if err := os.WriteFile(blocker, []byte("file"), 0o600); err != nil {
		t.Fatal(err)
	}
	httpGetFile = func(context.Context, string, map[string]string, string) error { return nil }
	_ = runChatCoverageCommand(t, &scriptedToolCaller{steps: []scriptedToolStep{{text: `{"resourceUrl":"https://example.test/file.txt"}`}}}, append(base, "--output="+filepath.Join(blocker, "child"))...)
}

func TestCrossPlatformCoverageA2UILegacyMentionsAndSummary(t *testing.T) {
	previousDeps, previousArgs := deps, os.Args
	os.Args = []string{"dws", "chat"}
	t.Cleanup(func() { deps, os.Args = previousDeps, previousArgs })
	message := `{"version":"v1.0","updateComponents":{"surfaceId":"s","components":[{"id":"m","component":"Markdown","content":"<a atId=\"all\">everyone</a>"}]}}`
	for _, target := range []string{"--conversation-id=cid", "--open-dingtalk-id=DAAAAAAAAAAAiE"} {
		t.Run(target, func(t *testing.T) {
			caller := &scriptedToolCaller{}
			if err := runChatCoverageCommand(t, caller, "message", "send-a2ui-card", target, "--content="+fmt.Sprintf("[%q]", message)); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(caller.args["a2uiMessages"], []string{message}) || caller.args["summary"] != "互动卡片" || caller.args["supportForward"] != true || caller.args["atAll"] != nil {
				t.Fatalf("legacy body changed: %#v", caller.args)
			}
		})
	}
	caller := &scriptedToolCaller{}
	if err := runChatCoverageCommand(t, caller, "message", "send-a2ui-card", "--conversation-id=cid", "--at-all", "--content="+fmt.Sprintf("[%q]", message)); err != nil {
		t.Fatal(err)
	}
	if caller.args["summary"] != "互动卡片" || caller.args["atAll"] != true {
		t.Fatalf("summary changed with wire normalization: %#v", caller.args)
	}
}

func TestCrossPlatformCoverageA2UIUpdatePreservesMarkupWithoutNotifying(t *testing.T) {
	previousDeps, previousArgs := deps, os.Args
	os.Args = []string{"dws", "chat"}
	t.Cleanup(func() { deps, os.Args = previousDeps, previousArgs })
	message := `{"updateComponents":{"surfaceId":"s","components":[{"id":"m","component":"Markdown","content":"<a atId=\"all\">everyone</a>"}]}}`
	caller := &scriptedToolCaller{}
	if err := runChatCoverageCommand(t, caller, "message", "update-a2ui-card", "--biz-id=existing", "--flow-status=FINISH", "--content="+fmt.Sprintf("[%q]", message)); err != nil {
		t.Fatal(err)
	}
	if caller.args["a2uiMessages"].([]string)[0] != message || caller.args["atAll"] != nil || caller.args["atOpenDingTalkIds"] != nil {
		t.Fatalf("update payload %#v", caller.args)
	}
}
