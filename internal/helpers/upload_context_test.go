// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package helpers

import (
	"context"
	"testing"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/netpolicy"
)

func TestCrossPlatformCoverageDetachedUploadFlowContext(t *testing.T) {
	cmd := newDocCommand()
	cmd.SetContext(nil)
	ctx, cancel := detachedUploadFlowContext(cmd)
	defer cancel()
	if _, ok := ctx.Deadline(); !ok || ctx.Err() != nil {
		t.Fatal("missing independent upload deadline")
	}
	p, err := netpolicy.Resolve(netpolicy.Settings{}, netpolicy.Overrides{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	parent, stop := context.WithCancel(netpolicy.WithPolicy(context.Background(), p))
	cmd.SetContext(parent)
	upload, finish := detachedUploadFlowContext(cmd)
	defer finish()
	stop()
	if _, ok := upload.Deadline(); !ok || upload.Err() != nil || netpolicy.FromContext(upload) != p {
		t.Fatal("upload lost invocation values or inherited cancellation")
	}
}
