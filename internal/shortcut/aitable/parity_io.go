// Copyright 2026 Alibaba Group
// SPDX-License-Identifier: Apache-2.0
package aitable

import (
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/execctx"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/localio"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/shortcut"
	"os"
)

var aitableWorkingDirectory = os.Getwd
var downloadAITableAttachment = localio.Download

func aitableRequestWorkingDirectory(rt *shortcut.RuntimeContext) (string, error) {
	if execctx.IsServerMode(rt.Command().Context()) {
		return execctx.ResolvePath(rt.Command().Context(), ".")
	}
	return aitableWorkingDirectory()
}
