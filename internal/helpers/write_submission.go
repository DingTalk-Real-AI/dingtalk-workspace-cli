// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package helpers

import (
	"context"
	"errors"
	"net"
	"net/http"

	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/transport"
)

// A failed request or unreadable response may still have committed a write.
// Check the original transport error before wrapping it for display.
func writeSubmissionUncertain(err error) bool {
	var classified *apperrors.Error
	if errors.As(err, &classified) {
		if classified.ExecutionStarted != nil && !*classified.ExecutionStarted {
			return false
		}
		if classified.Category == apperrors.CategoryAuth || classified.Category == apperrors.CategoryValidation {
			return false
		}
	}
	var callErr *transport.CallError
	if errors.As(err, &callErr) {
		switch callErr.Stage {
		case transport.CallStageRequest:
			return true
		case transport.CallStageHTTP:
			return callErr.HTTPStatus == http.StatusRequestTimeout || callErr.HTTPStatus >= http.StatusInternalServerError
		case transport.CallStageJSONRPC:
			// Protocol/parameter rejections precede tool execution. Internal and
			// server errors do not prove that a non-idempotent call was rejected.
			switch callErr.RPCCode {
			case -32700, -32600, -32601, -32602:
				return false
			default:
				return true
			}
		}
	}
	if classified != nil && classified.Operation == "tools/call" {
		// These transport-owned reasons are emitted only while reading or
		// decoding a response; their discovery category does not mean unsent.
		switch classified.Reason {
		case "tools_call_response_read_failed", "tools_call_response_too_large", "tools_call_invalid_response", "tools_call_empty_result", "tools_call_result_decode_failed":
			return true
		}
	}
	var networkError net.Error
	return (classified == nil || classified.Category == apperrors.CategoryAPI) &&
		(errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) || errors.As(err, &networkError))
}
