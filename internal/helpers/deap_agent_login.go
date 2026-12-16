// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package helpers

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"strings"
	"time"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/auth"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/spf13/cobra"
)

type digitalEmployeeLoginSession struct {
	DigitalProfile  string
	DigitalToken    *auth.TokenData
	SupervisorToken *auth.TokenData
}

type digitalEmployeeLoginResult struct {
	Status                  string `json:"status"`
	AgentUUID               string `json:"agentUuid"`
	DWSProfile              string `json:"dwsProfile"`
	CurrentProfilePreserved bool   `json:"currentProfilePreserved"`
	UseOnce                 string `json:"useOnce"`
	SelectProfile           string `json:"selectProfile"`
}

func runDeapAgentLogin(cmd *cobra.Command, _ []string) error {
	agentUUID := strings.TrimSpace(MustGetStringFlag(cmd, "agent-uuid"))
	requestedClientID := strings.TrimSpace(MustGetStringFlag(cmd, "client-id"))
	if commandDryRun(cmd) {
		return writeDWSMachinePlan(cmd, map[string]any{
			"status": "planned", "agentUuid": agentUUID,
			"steps": []string{"validate_published", "request_auth_code", "managed_exchange", "verify_online_identity", "persist_exact_profile"},
		})
	}

	published, err := queryPublishedDigitalEmployee(cmd.Context(), agentUUID)
	if err != nil {
		return err
	}
	session, err := loginDigitalEmployee(cmd.Context(), deapConnectConfigDir(), agentUUID, requestedClientID, published)
	if err != nil {
		return err
	}
	return writeDWSMachineEnvelope(cmd, digitalEmployeeLoginResult{
		Status: "profile_saved", AgentUUID: agentUUID, DWSProfile: session.DigitalProfile,
		CurrentProfilePreserved: true,
		UseOnce:                 fmt.Sprintf("dws --profile %s <command>", session.DigitalProfile),
		SelectProfile:           fmt.Sprintf("dws profile use %s", session.DigitalProfile),
	})
}

// loginDigitalEmployee 是 manage login 与 connect 共用的安全登录内核。它只做
// 授权码换票、在线身份核验和精确 Profile 落盘，不包含 local_agent、DSH 或
// Bridge 逻辑，并始终保留发起操作的主管 Profile 为当前 Profile。
func loginDigitalEmployee(ctx context.Context, configDir, agentUUID, requestedClientID string, published map[string]any) (_ *digitalEmployeeLoginSession, resultErr error) {
	started := time.Now()
	stage := "published_identity"
	slog.DebugContext(ctx, "dingtalk_tag_login_started", "hasClientHint", requestedClientID != "")
	defer func() {
		slog.DebugContext(ctx, "dingtalk_tag_login_completed", "stage", stage, "success", resultErr == nil, "durationMs", time.Since(started).Milliseconds())
	}()
	supervisorSelector, supervisor, err := currentSupervisorProfile(ctx, configDir)
	if err != nil {
		return nil, err
	}
	publishedIdentity, ok := publishedDigitalEmployeeIdentity(published)
	if !ok {
		return nil, apperrors.NewInternal("数字员工发布详情缺少登录所需的内部身份信息")
	}

	authArgs := map[string]any{"agentUuid": agentUUID}
	if requestedClientID != "" {
		authArgs["clientId"] = requestedClientID
	}
	stage = "request_auth_code"
	authorization, err := callDeapJSON(ctx, deapAgentAuthCodeTool, authArgs, true)
	if err != nil {
		return nil, fmt.Errorf("request digital employee auth code: %w", err)
	}
	stage = "authorization_response"
	authData := businessDataMap(authorization)
	dwsClientID := requiredJSONScalar(authData, "dwsClientId")
	dwsAuthCode := requiredJSONScalar(authData, "dwsAuthCode")
	if dwsClientID == "" || dwsAuthCode == "" {
		return nil, apperrors.NewInternal("数字员工授权响应缺少登录所需的内部身份或凭证信息")
	}
	// 当前详情公开 corpId/userId；授权工具仅提供换票凭证。在线身份核验仍须
	// 与发布详情一致，不再依赖旧 uid/staffId/orgId 字段。
	stage = "managed_exchange"
	token, err := deapConnectManagedExchange(ctx, configDir, auth.ManagedExchangeRequest{
		ClientID: dwsClientID, AuthCode: dwsAuthCode,
		ExpectedUserID: publishedIdentity.UserID, ExpectedCorpID: publishedIdentity.CorpID,
		PreserveProfile: supervisorSelector, ResolveIdentity: resolveDigitalEmployeeManagedIdentity,
	})
	// 尽早清空本地变量，后续错误和输出都不再接触授权码。
	dwsAuthCode = ""
	if err != nil {
		return nil, err
	}
	stage = "profile_identity"
	digitalProfile := auth.ProfileSelector(auth.Profile{CorpID: token.CorpID, UserID: token.UserID})
	if digitalProfile == "" || token.UserID != publishedIdentity.UserID || token.CorpID != publishedIdentity.CorpID {
		return nil, apperrors.NewInternal("数字员工 Profile 身份校验失败")
	}
	stage = "profile_saved"
	return &digitalEmployeeLoginSession{
		DigitalProfile: digitalProfile, DigitalToken: token,
		SupervisorToken: supervisor,
	}, nil
}

var authCodeDiagnosticID = regexp.MustCompile(`^[a-zA-Z0-9_.-]{1,128}$`)
var authCodePrivateGuidance = regexp.MustCompile(`(?i)[[:cntrl:]{}\[\]<>:=]|bearer|cookie|token|secret|password|credential|auth[ _-]?code|api[ _-]?key`)
var authCodePayload = regexp.MustCompile(`[[:cntrl:]{}<>]|^\[|["']\s*:`)
var authCodeSecret = regexp.MustCompile(`(?i)https?://|bearer\s+|(?:` +
	`authorization|cookie|umid|x-dws-agent-ext|x-dingtalk-ext|` +
	`(?:dws[ _-]?)?auth(?:orization)?[ _-]?code|api[ _-]?key|` +
	`[a-z0-9_-]*(?:token|secret|password|credentials?))["']?\s*[:=：]`)

// Only business errors have a runner-extracted errorMsg. Reject payloads and
// cut off the entire credential suffix before wrapping, including quoted or
// multi-word values. The output layer still redacts the final envelope.
func digitalEmployeeBusinessMessage(message string) string {
	message = strings.TrimSpace(message)
	if authCodePayload.MatchString(message) {
		return ""
	}
	if loc := authCodeSecret.FindStringIndex(message); loc != nil {
		return message[:loc[0]] + "[REDACTED]"
	}
	return message
}

// The runner can source even hints and actions from the server. Drop suspect
// entries whole, and never retain the original payloads or cause.
func digitalEmployeeAuthCodeError(err error) error {
	var typed *apperrors.Error
	if !errors.As(err, &typed) || typed == nil {
		switch {
		case errors.Is(err, context.Canceled):
			return context.Canceled
		case errors.Is(err, context.DeadlineExceeded):
			return context.DeadlineExceeded
		}
		return errors.New("private MCP operation deap-dev/get_dws_auth_code failed")
	}

	safe := &apperrors.Error{Category: typed.Category, Message: "request failed"}
	if authCodeDiagnosticID.MatchString(typed.Reason) {
		safe.Reason = typed.Reason
		safe.Message = typed.Reason
	}
	if typed.Category == apperrors.CategoryAPI && typed.Reason == "business_error" {
		if message := digitalEmployeeBusinessMessage(typed.Message); message != "" {
			safe.Message = message
		}
	}
	if trace := typed.ServerDiag.TraceID; authCodeDiagnosticID.MatchString(trace) {
		safe.ServerDiag.TraceID = trace
	}
	if code := typed.ServerDiag.ServerErrorCode; authCodeDiagnosticID.MatchString(code) {
		safe.ServerDiag.ServerErrorCode = code
		if !strings.Contains(safe.Message, code) {
			safe.Message += " (" + code + ")"
		}
	}
	if !authCodePrivateGuidance.MatchString(typed.Hint) {
		safe.Hint = typed.Hint
	}
	for _, action := range typed.Actions {
		if !authCodePrivateGuidance.MatchString(action) {
			safe.Actions = append(safe.Actions, action)
		}
	}
	return safe
}
