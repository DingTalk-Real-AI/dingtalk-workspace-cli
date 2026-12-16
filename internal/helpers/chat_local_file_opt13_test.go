package helpers

import (
	"strings"
	"testing"

	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
)

func TestCrossPlatformCoverageChatConversationFileUploadUsesCurrentUploadSequenceOnlyWithReadableFile(t *testing.T) {
	t.Chdir(t.TempDir())
	const path = "missing report.pdf"
	caller := &chatFilePathCaller{}
	_, err := executeChatFilePathCommand(t, caller,
		"conversation-file", "upload", "--conversation-id=cid", "--file="+path, "--format=json")
	if err == nil || apperrors.ExitCode(err) != apperrors.ExitCodeValidation || !strings.Contains(err.Error(), path) {
		t.Fatalf("expected validation error naming %q, got %v", path, err)
	}
	if len(caller.calls) != 0 {
		t.Fatalf("missing file triggered remote calls: %#v", caller.calls)
	}
}
