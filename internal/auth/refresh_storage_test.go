// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

//go:build darwin || linux || openharmony

package auth

import (
	"errors"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/keychain"
)

func TestCrossPlatformCoverageRefreshStorage(t *testing.T) {
	for _, source := range []string{"direct", "mcp"} {
		t.Run(source, func(t *testing.T) {
			t.Setenv(keychain.StorageDirEnv, t.TempDir())
			t.Setenv(keychain.DisableKeychainEnv, "1")
			data := &TokenData{Source: source, ClientID: "probe-app", RefreshToken: "old", AccessToken: "old-access"}
			if err := SaveTokenDataKeychain(data); err != nil {
				t.Fatal(err)
			}
			if source == "direct" {
				if err := SaveClientSecret(data.ClientID, "test-secret"); err != nil {
					t.Fatal(err)
				}
			}
			calls := 0
			p := &OAuthProvider{configDir: t.TempDir(), httpClient: &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
				calls++
				return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"accessToken":"new-access","refreshToken":"new"}`))}, nil
			})}}
			dir := keychain.StorageDir(keychain.Service)
			if os.Geteuid() != 0 {
				if err := os.Chmod(dir, 0500); err != nil {
					t.Fatal(err)
				}
				_, err := p.refreshWithRefreshToken(t.Context(), data)
				if restore := os.Chmod(dir, 0700); restore != nil {
					t.Fatal(restore)
				}
				if calls != 0 || !errors.Is(err, os.ErrPermission) {
					t.Fatalf("calls=%d err=%v", calls, err)
				}
				for _, want := range []string{dir, "已中止刷新以保留现有 refresh_token", "创建、写入、重命名", "DWS_KEYCHAIN_DIR", "AutoClaw", os.ErrPermission.Error()} {
					if !strings.Contains(err.Error(), want) {
						t.Fatalf("missing %q in %v", want, err)
					}
				}
				saved, loadErr := LoadTokenDataKeychain()
				if loadErr != nil || saved == nil || saved.RefreshToken != "old" || saved.AccessToken != "old-access" {
					t.Fatalf("old credentials changed: %v", loadErr)
				}
				t.Logf("HTTP=%d old credentials intact: %v", calls, err)
			}
			if _, err := p.refreshWithRefreshToken(t.Context(), data); err != nil {
				t.Fatal(err)
			}
			saved, err := LoadTokenDataKeychain()
			if err != nil || saved == nil || saved.RefreshToken != "new" || calls != 1 {
				t.Fatalf("rotation failed: calls=%d err=%v", calls, err)
			}
			t.Log("HTTP=1 rotated credentials persisted")
		})
	}
}
