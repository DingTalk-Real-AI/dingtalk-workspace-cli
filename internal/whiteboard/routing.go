// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0

// Package whiteboard owns the framework-independent routing contract shared by
// the native whiteboard commands and their strict Shortcut counterparts.
package whiteboard

import (
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"strings"

	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/pkg/agentproduct"
)

func DirectContentWrites() bool {
	product, err := agentproduct.ResolveFromEnv("")
	return err == nil && product == "qwenwork"
}

func ContentWriteText(standard, direct string) string {
	if DirectContentWrites() {
		return direct
	}
	return standard
}

func ContentWriteConfirmation() string {
	return ContentWriteText("user_required", "not_required")
}

const (
	ServerID = "whiteboard"

	EmbeddedQueryTool  = "read_whiteboard_content"
	EmbeddedUpdateTool = "update_whiteboard"

	StandaloneCreateTool      = "create_whiteboard"
	StandaloneQueryTool       = "get_whiteboard_detail"
	StandaloneUpdateTool      = "update_whiteboard_content"
	StandaloneExportTool      = "export_whiteboard"
	StandaloneExportQueryTool = "query_export_job"
)

// Kind identifies the target model selected before the first remote call.
type Kind string

const (
	KindEmbedded   Kind = "embedded"
	KindStandalone Kind = "standalone"
)

var requestIDPattern = regexp.MustCompile(`^[A-Za-z0-9._:-]{1,128}$`)

// Target preserves flag presence separately from its value. An explicitly
// empty --part-id is invalid and must never be reinterpreted as standalone.
type Target struct {
	NodeID        string
	PartID        string
	PartIDChanged bool
}

type QueryOptions struct {
	Target
	View            string
	ViewChanged     bool
	PageID          string
	PageIDChanged   bool
	Revision        int
	RevisionChanged bool
}

type UpdateOptions struct {
	Target
	PageID                  string
	PageIDChanged           bool
	ExpectedRevision        int
	ExpectedRevisionChanged bool
	RequestID               string
	RequestIDChanged        bool
	Mode                    string
	NodesJSON               string
}

// Call is one resolved MCP invocation.
type Call struct {
	Kind Kind
	Tool string
	Args map[string]any
}

func validation(message string) error {
	return apperrors.NewValidation(message)
}

// ResolveKind implements the public compatibility rule: only an explicitly
// provided, non-empty part id selects the embedded path. Omission selects the
// standalone path; explicit empty input fails closed.
func ResolveKind(target Target) (Kind, error) {
	if strings.TrimSpace(target.NodeID) == "" {
		return "", validation("--node 去除空白后不能为空")
	}
	if !target.PartIDChanged {
		return KindStandalone, nil
	}
	if strings.TrimSpace(target.PartID) == "" {
		return "", validation("--part-id 已显式提供但内容为空")
	}
	return KindEmbedded, nil
}

// BuildQueryCall validates branch-specific flags and returns the only tool that
// may be invoked. Callers must not fall back to the sibling tool on failure.
func BuildQueryCall(options QueryOptions) (Call, error) {
	kind, err := ResolveKind(options.Target)
	if err != nil {
		return Call{}, err
	}
	if options.RevisionChanged && (options.Revision < 0 || options.Revision > math.MaxInt32) {
		return Call{}, validation("--revision 必须是 0..2147483647 的整数；内嵌白板使用承载 DOC 的版本")
	}
	args := map[string]any{"nodeId": strings.TrimSpace(options.NodeID)}
	if options.RevisionChanged {
		args["revision"] = options.Revision
	}
	if kind == KindEmbedded {
		if options.ViewChanged || options.PageIDChanged {
			return Call{}, validation("内嵌白板查询不支持 --view 或 --page-id；使用 --node、--part-id 及可选 --revision")
		}
		args["partId"] = strings.TrimSpace(options.PartID)
		return Call{Kind: kind, Tool: EmbeddedQueryTool, Args: args}, nil
	}

	view := strings.TrimSpace(options.View)
	if options.ViewChanged && view == "" {
		return Call{}, validation("--view 已显式提供但内容为空")
	}
	if view == "" {
		view = "summary"
	}
	switch view {
	case "summary", "all":
		if options.PageIDChanged {
			return Call{}, validation("独立白板仅在 --view page 时允许提供 --page-id")
		}
	case "page":
		if !options.PageIDChanged || strings.TrimSpace(options.PageID) == "" {
			return Call{}, validation("独立白板 --view page 时必须提供非空 --page-id")
		}
	default:
		return Call{}, validation("--view 只能是 summary、page 或 all")
	}
	args["view"] = view
	if view == "page" {
		args["pageId"] = strings.TrimSpace(options.PageID)
	}
	return Call{Kind: kind, Tool: StandaloneQueryTool, Args: args}, nil
}

// RequireQueryRevision checks evidence from the response, not just whether the
// server accepted the argument. Older servers may omit or ignore revision.
// Omitting the option preserves the legacy latest-query contract.
func RequireQueryRevision(call Call, response map[string]any) error {
	expected, exact := call.Args["revision"]
	if !exact {
		return nil
	}
	wanted, valid := queryRevision(expected)
	if !valid {
		return apperrors.NewValidation("精确查询的 revision 必须为 0..2147483647 的整数")
	}
	response = ServicePayload(response)
	actual, valid := queryRevision(response["revision"])
	if !valid {
		return apperrors.NewAPI("精确查询缺少有效的实际 revision，无法证明服务端按指定版本读取",
			apperrors.WithOperation(ServerID+"/"+call.Tool), apperrors.WithReason("invalid_revision"),
			apperrors.WithFailureStage("response_validation"), apperrors.WithRetryable(false))
	}
	if actual != wanted {
		return apperrors.NewAPI("精确查询返回的实际 revision 与请求不一致，不回退 latest",
			apperrors.WithOperation(ServerID+"/"+call.Tool), apperrors.WithReason("query_revision_mismatch"),
			apperrors.WithFailureStage("response_validation"), apperrors.WithRetryable(false))
	}
	return nil
}

func queryRevision(raw any) (int64, bool) {
	var value int64
	switch typed := raw.(type) {
	case json.Number:
		parsed, err := typed.Int64()
		if err != nil {
			return 0, false
		}
		value = parsed
	case int:
		value = int64(typed)
	case int64:
		value = typed
	case float64:
		if math.IsNaN(typed) || typed < 0 || typed > math.MaxInt32 || typed != math.Trunc(typed) {
			return 0, false
		}
		value = int64(typed)
	default:
		return 0, false
	}
	return value, value >= 0 && value <= math.MaxInt32
}

// BuildUpdateCall applies the same compatibility split to writes. The caller
// supplies already-validated OpenNodes mode/nodes so both command surfaces keep
// one routing and conditional-parameter contract.
func BuildUpdateCall(options UpdateOptions) (Call, error) {
	kind, err := ResolveKind(options.Target)
	if err != nil {
		return Call{}, err
	}
	if options.Mode != "append" && options.Mode != "overwrite" {
		return Call{}, validation("白板更新 mode 只能是 append 或 overwrite")
	}
	if strings.TrimSpace(options.NodesJSON) == "" {
		return Call{}, validation("白板更新 nodes 不能为空")
	}

	pageID := strings.TrimSpace(options.PageID)
	if options.PageIDChanged && pageID == "" {
		return Call{}, validation("--page-id 已显式提供但内容为空")
	}
	if kind == KindEmbedded {
		if options.PageIDChanged || options.ExpectedRevisionChanged || options.RequestIDChanged {
			return Call{}, validation("内嵌白板更新不支持 --page-id、--expected-revision 或 --request-id")
		}
		return Call{Kind: kind, Tool: EmbeddedUpdateTool, Args: map[string]any{
			"nodeId": strings.TrimSpace(options.NodeID),
			"partId": strings.TrimSpace(options.PartID),
			"mode":   options.Mode,
			"nodes":  options.NodesJSON,
		}}, nil
	}

	if !options.ExpectedRevisionChanged {
		return Call{}, validation("独立白板更新必须提供 --expected-revision")
	}
	if options.ExpectedRevision < 0 {
		return Call{}, validation("--expected-revision 必须是非负整数")
	}
	if !options.RequestIDChanged || strings.TrimSpace(options.RequestID) == "" {
		return Call{}, validation("独立白板更新必须提供非空 --request-id")
	}
	requestID := strings.TrimSpace(options.RequestID)
	if !requestIDPattern.MatchString(requestID) {
		return Call{}, validation("--request-id 必须为 1-128 个字符，且只能包含字母、数字、点、下划线、冒号和连字符")
	}
	if options.Mode == "overwrite" && (!options.PageIDChanged || pageID == "") {
		return Call{}, validation("独立白板 overwrite 更新必须提供非空 --page-id")
	}
	args := map[string]any{
		"nodeId":           strings.TrimSpace(options.NodeID),
		"mode":             options.Mode,
		"nodes":            options.NodesJSON,
		"expectedRevision": options.ExpectedRevision,
		"requestId":        requestID,
	}
	if options.PageIDChanged {
		args["pageId"] = pageID
	}
	return Call{Kind: kind, Tool: StandaloneUpdateTool, Args: args}, nil
}

// ValidateCreateRequestID enforces the idempotency-key contract shared by
// standalone create and update.
func ValidateCreateRequestID(value string) error {
	value = strings.TrimSpace(value)
	if value == "" {
		return validation("--request-id 去除空白后不能为空")
	}
	if !requestIDPattern.MatchString(value) {
		return validation(fmt.Sprintf("--request-id %q 必须为 1-128 个字符，且只能包含字母、数字、点、下划线、冒号和连字符", value))
	}
	return nil
}
