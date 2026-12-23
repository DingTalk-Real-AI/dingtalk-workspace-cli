// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0.

package localio

import (
	"io"

	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
)

func localFaultError(operation string, cause error) error {
	return apperrors.NewInternal(operation+": "+cause.Error(), apperrors.WithCause(cause))
}

// Mark only the destination side of io.Copy as a local fault. A response
// body read failure is still an upstream failure.
type localFileWriter struct{ io.Writer }

func (w localFileWriter) Write(p []byte) (int, error) {
	n, err := w.Writer.Write(p)
	if n < len(p) && err == nil {
		err = io.ErrShortWrite
	}
	if err != nil {
		return n, localFaultError("写入下载临时文件失败", err)
	}
	return n, nil
}
