package auth

import (
	"context"
	"strings"

	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/execctx"
)

func RequestAuthError() error {
	return apperrors.NewAuth("AUTH_NOT_CONFIGURED", apperrors.WithReason("AUTH_NOT_CONFIGURED"))
}

// RequestToken never consults profiles, keychain, environment or token caches.
func RequestToken(ctx context.Context) (string, error) {
	ec, ok := execctx.From(ctx)
	if !ok {
		return "", RequestAuthError()
	}
	a := ec.Auth
	if a.LoginRegion != "" && a.LoginRegion != "international" {
		return "", RequestAuthError()
	}
	switch a.Type {
	case "", execctx.AuthTypeOAuth, execctx.AuthTypePAT, execctx.AuthTypeApp:
	default:
		return "", RequestAuthError()
	}
	if token := strings.TrimSpace(a.AccessToken); token != "" {
		if strings.ContainsAny(token, " \t\r\n") {
			return "", RequestAuthError()
		}
		return token, nil
	}
	if a.Type != execctx.AuthTypeApp || strings.TrimSpace(a.ClientID) == "" || strings.TrimSpace(a.ClientSecret) == "" {
		return "", RequestAuthError()
	}
	token, _, err := FetchAppToken(ctx, a.ClientID, a.ClientSecret)
	if err != nil || strings.TrimSpace(token) == "" {
		return "", apperrors.NewAuth("request application token exchange failed")
	}
	return token, nil
}
