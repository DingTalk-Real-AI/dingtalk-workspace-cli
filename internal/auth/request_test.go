package auth

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/execctx"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/testseam"
)

func TestRequestTokenNoKeychainOrRefreshPersistence(t *testing.T) {
	reads, writes := 0, 0
	testseam.Swap(t, &appTokenKeychainGet, func(string, string) (string, error) { reads++; return "host-sentinel", nil })
	testseam.Swap(t, &appTokenKeychainSet, func(string, string, string) error { writes++; return nil })
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if !strings.Contains(string(body), "request-id") || !strings.Contains(string(body), "request-secret") {
			t.Error("request credential mismatch")
		}
		io.WriteString(w, `{"accessToken":"request-app-token","expireIn":3600}`)
	}))
	defer server.Close()
	testseam.Swap(t, &appTokenNewRequest, func(ctx context.Context, method, _ string, body io.Reader) (*http.Request, error) {
		return http.NewRequestWithContext(ctx, method, server.URL, body)
	})
	for _, kind := range []execctx.AuthType{execctx.AuthTypeOAuth, execctx.AuthTypePAT, execctx.AuthTypeApp} {
		ctx := execctx.With(context.Background(), &execctx.Context{Mode: execctx.ModeServer, Auth: execctx.AuthContext{Type: kind, AccessToken: "request-token"}})
		token, err := (&AppTokenProvider{AppKey: "host", AppSecret: "host-secret"}).GetToken(ctx)
		if err != nil || token != "request-token" {
			t.Fatal(token, err)
		}
	}
	ctx := execctx.With(context.Background(), &execctx.Context{Mode: execctx.ModeServer, Auth: execctx.AuthContext{Type: execctx.AuthTypeApp, ClientID: "request-id", ClientSecret: "request-secret"}})
	if token, err := RequestToken(ctx); err != nil || token != "request-app-token" {
		t.Fatal(token, err)
	}
	if reads != 0 || writes != 0 {
		t.Fatal("keychain touched", reads, writes)
	}
	t.Logf("request OAuth/PAT/App and app exchange: keychain reads=%d writes=%d", reads, writes)
}
