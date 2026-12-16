// Copyright 2026 Alibaba Group
// SPDX-License-Identifier: Apache-2.0

package aitable

import (
	"bytes"
	"context"
	filelock "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/event/lock"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/execctx"
	"os"
	"path/filepath"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/atomicfile"
)

// Keep path resolution and durable publication injectable so failure tests can
// prove that a checkpoint error stops dispatch on every supported platform.
var aitableTaskAbsPath = filepath.Abs
var aitableTaskWriteJSON = atomicfile.WriteJSON

func taskContext(contexts []context.Context) context.Context {
	if len(contexts) > 0 {
		return contexts[0]
	}
	return context.Background()
}
func taskAbsPath(ctx context.Context, path string) (string, error) {
	if execctx.IsServerMode(ctx) {
		return execctx.ResolvePath(ctx, path)
	}
	return aitableTaskAbsPath(path)
}
func taskWriteJSON(ctx context.Context, path string, raw []byte) error {
	if execctx.IsServerMode(ctx) {
		_, err := execctx.WriteStreamAtomic(ctx, path, bytes.NewReader(raw))
		return err
	}
	return aitableTaskWriteJSON(path, raw)
}
func taskLock(ctx context.Context, path string) (*filelock.File, error) {
	if !execctx.IsServerMode(ctx) {
		return filelock.TryAcquire(path)
	}
	f, err := execctx.OpenFile(ctx, path, os.O_RDWR|os.O_CREATE, 0600)
	if err != nil {
		return nil, err
	}
	return filelock.TryAcquireFile(f)
}
