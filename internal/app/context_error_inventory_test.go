// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package app

import (
	"errors"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"strings"
	"testing"
)

// Reviewed DINGEC-195 inventory, independent of the production hint maps.
func TestCrossPlatformCoverageContextGuidanceReviewedErrorInventory(t *testing.T) {
	cmd := newContextSetGetCommand(&contextRuntime{})
	for _, code := range strings.Fields(`NOT_FOUND_OR_FORBIDDEN
CONTEXT_SET_NOT_FOUND
FORBIDDEN
PERMISSION_DENIED
CAPABILITY_DISABLED
GRAPH_NOT_READY
INDEX_NOT_READY
PRODUCT_PERMISSION_DENIED
ENTERPRISE_NOT_ENABLED
ORGANIZATION_CAPABILITY_DENIED
IDENTITY_INVALID
PRODUCT_PERMISSION_UNAVAILABLE
PERMISSION_UNAVAILABLE
CONTEXT_SET_CHANGED
CONTEXT_SET_ACCESS_VERSION_CHANGED
SOURCE_GENERATION_CHANGED
SOURCE_TASK_CHANGED
VERSION_CHANGED
MCP_SERVER_SETTING_CHANGED
ENTERPRISE_DATA_POLICY_CHANGED
CURSOR_INVALID
ARCHIVE_PAGE_TOKEN_INVALID
IDEMPOTENCY_CONFLICT
VERSION_CONFLICT
CONTEXT_SET_NOT_READY
WIKI_NOT_READY
WIKI_CONTENT_PURGED
WIKI_GENERATING
WIKI_BLOCKED
SOURCE_BUSY
SOURCE_CONTROL_BUSY
SOURCE_NOT_RETRYABLE
SOURCE_UNAVAILABLE
SOURCE_NOT_FOUND
SOURCE_REFERENCE_MISSING
SOURCE_REFERENCE_INVALID
SOURCE_AMBIGUOUS
SOURCE_VERSION_MISMATCH
SOURCE_INVALID
SOURCE_TYPE_UNSUPPORTED
SOURCE_LEARNING_DISABLED
SOURCE_CREDENTIAL_MISSING
CONTEXT_WIKI_NOT_ENABLED
ALGORITHM_PRODUCT_INCOMPATIBLE
ALGORITHM_CAPABILITY_UNSUPPORTED
DIRECTORY_CONTEXT_SCOPE_REQUIRED
ASK_INTENT_REQUIRED
INVALID_ARGUMENT
SOURCE_LIMIT_EXCEEDED
CONTEXT_SET_LIMIT_EXCEEDED
CONTENT_LIMIT_EXCEEDED
DEPENDENCY_UNAVAILABLE
SOURCE_DEPENDENCY_UNAVAILABLE
SEARCH_TIMEOUT
INTERNAL_ERROR
DOCUMENT_PERMISSION_DENIED
DOCUMENT_DOWNLOAD_DENIED
STRUCTURED_DOCUMENT_DOWNLOAD_DENIED
DOCUMENT_FORMAT_UNSUPPORTED
DOCUMENT_TOO_LARGE
DOCUMENT_CONVERT_FAILED
DOCUMENT_CONVERT_TIMEOUT
DOCUMENT_READ_FAILED
DOCUMENT_PARSE_FAILED
DOCUMENT_PROCESS_FAILED
LEARNING_ITEM_TIMEOUT
LEARNING_ITEM_FAILED
ALGORITHM_DEPENDENCY_FAILED
WIKI_PUBLISH_FAILED
WIKI_PUBLICATION_INCOMPLETE
WIKI_INGEST_FAILED
ITEM_COMPILE_FAILED
B_LearningPermissionDenied
B_LearningArtifactNotFound
B_LearningArtifactNotReady
B_LearningFileTypeUnsupported
B_LearningFileConvertFail
FILE_OPERATION_PENDING
FILE_NOT_READY
FILE_UPLOAD_EXPIRED
FILE_UPLOAD_CLOSED
FILE_CLOSED
FILE_UNSUPPORTED_FORMAT
FILE_SIZE_LIMIT
FILE_LEARNING_UNAVAILABLE
FILE_CONTEXT_BINDING_UNAVAILABLE
FILE_POLICY_UNAVAILABLE
ARCHIVE_NOT_READY
ARCHIVE_RATE_LIMITED
FEISHU_AUTH_PENDING
FEISHU_AUTH_REQUIRED
FEISHU_AUTH_EXPIRED
FEISHU_AUTH_DENIED
FEISHU_RATE_LIMITED`) {
		t.Run(code, func(t *testing.T) {
			_, original := contextBusinessResult(contextTestResult(t, map[string]any{"success": false, "errorCode": code, "errorMsg": "synthetic business failure"}))
			got := contextRecoverError(original, cmd, "ec stat", "read")
			var typed *apperrors.Error
			if !errors.As(got, &typed) || typed.Reason != "context_business_error" || typed.ServerDiag.ServerErrorCode != code || typed.Hint == "" || strings.Contains(typed.Hint, "第 ") || strings.Contains(typed.Hint, "当前结果尚未完整确认。") || typed.Retryable != (code == "NOT_FOUND_OR_FORBIDDEN") {
				t.Fatalf("missing specific safe guidance: %+v", got)
			}
		})
	}
	for _, reason := range strings.Fields(`context_ask_intent_required
context_business_error
context_document_info_failed
context_document_info_invalid
context_document_info_missing
context_document_lookup_unavailable
context_document_type_unsupported
context_document_url_unsupported
context_duplicate_source
context_empty_response
context_event_push_category_invalid
context_file_changed
context_file_operation_failed
context_file_response_invalid
context_file_transfer_unconfirmed
context_file_unavailable
context_generation_changed
context_invalid_cursor
context_invalid_idempotency_key
context_invalid_response
context_invalid_scope
context_learning_method_not_enabled
context_learning_methods_invalid
context_management_input_invalid
context_output_contract_missing
context_page_limit
context_page_size_invalid
context_refresh_category_invalid
context_refresh_interval_invalid
context_refresh_policy_invalid
context_retrieval_incomplete
context_set_create_failed
context_set_name_invalid
context_source_build_failed
context_source_endpoint_invalid
context_source_id_invalid
context_source_id_limit
context_source_limit
context_source_manifest_invalid
context_source_not_accepted
context_source_preflight_unavailable
context_source_refresh_not_accepted
context_tool_error
context_wiki_cursor_changed
context_wiki_edit_failed
context_wiki_edit_superseded
context_wiki_invalid_response
context_wiki_history_contract_unavailable
context_wiki_build_changes_receipt_mismatch
context_wiki_history_invalid_response
context_file_policy_missing
context_file_size_limit
context_file_format_unavailable`) {
		t.Run(reason, func(t *testing.T) {
			original := apperrors.NewAPI("synthetic local failure", apperrors.WithReason(reason))
			got := contextRecoverError(original, cmd, "ec stat", "read")
			var typed *apperrors.Error
			if !errors.As(got, &typed) || typed.Reason != reason || typed.Hint == "" || strings.Contains(typed.Hint, "当前结果尚未完整确认。") {
				t.Fatalf("missing local guidance: %+v", got)
			}
		})
	}
}
