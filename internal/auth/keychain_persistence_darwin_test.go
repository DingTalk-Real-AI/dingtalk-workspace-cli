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

//go:build darwin

package auth

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"os"
	"testing"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/keychain"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/testseam"
	"github.com/zalando/go-keyring"
)

func TestCrossPlatformCoverageDarwinTokenPersistenceRechecksDEK(t *testing.T) {
	encodedKey := func(b byte) string {
		return base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{b}, 32))
	}
	for _, tc := range []struct {
		name    string
		key     string
		err     error
		wantErr func(error) bool
	}{
		{"rotated", encodedKey(2), nil, keychain.IsCiphertextKeyMismatch},
		{"deleted", "", keyring.ErrNotFound, keychain.IsDEKMissing},
		{"unavailable", "", errors.New("keychain locked"), keychain.IsUnavailable},
	} {
		for _, op := range []string{"login", "refresh", "org-fallback", "legacy-fallback"} {
			t.Run(op+"/"+tc.name, func(t *testing.T) {
				t.Setenv(keychain.StorageDirEnv, t.TempDir())
				t.Setenv(keychain.DisableKeychainEnv, "")
				key := encodedKey(1)
				var getErr error
				keychain.SwapDarwinKeyringForTest(t,
					func() (string, error) { return key, getErr },
					func(value string) error {
						key, getErr = value, nil
						return nil
					},
				)
				dir := t.TempDir()
				original := testToken("original", "corp", "Org")
				if err := SaveTokenData(dir, original); err != nil {
					t.Fatal(err)
				}
				if err := prepareLoginPersistence(dir); err != nil {
					t.Fatal(err)
				}

				// Keychain changes while browser authorization or a request is outstanding.
				key, getErr = tc.key, tc.err
				p := &OAuthProvider{configDir: dir}
				if op == "login" {
					fresh := testToken("replacement", original.CorpID, original.CorpName)
					err := p.persistLoginToken(t.Context(), fresh)
					want := fresh.AccessToken
					if tc.name == "unavailable" {
						if !keychain.IsUnavailable(err) {
							t.Fatalf("login should reject unavailable Keychain, got %v", err)
						}
						// A transient failure must leave the old login intact.
						key, getErr = encodedKey(1), nil
						want = original.AccessToken
					} else if err != nil {
						t.Fatal(err)
					}
					keychain.InvalidateDEKCache(keychain.Service)
					for _, account := range []string{
						TokenAccountForIdentity(original.CorpID, original.UserID),
						TokenAccountForCorpID(original.CorpID),
						keychain.AccountToken,
					} {
						saved, err := loadTokenDataKeychainAccount(account)
						if err != nil || saved == nil || saved.AccessToken != want {
							t.Fatalf("unexpected persisted login for %s: %v", account, err)
						}
					}
					return
				}

				testseam.Swap(t, &oauthRefreshToken, func(*OAuthProvider, context.Context, *TokenData) (*TokenData, error) {
					t.Fatal("refresh attempted with a stale DEK")
					return nil, nil
				})
				var err error
				if op == "legacy-fallback" {
					testseam.Swap(t, &oauthSaveTokenLocked, func(string, *TokenData) error {
						t.Fatal("legacy recovery attempted a write with a stale DEK")
						return nil
					})
					rejection := &MCPTokenExchangeError{Code: legacyMCPRefreshRejectedCode}
					if _, err := p.recoverRefreshFromLegacyGlobalSlot(t.Context(), original, rejection); !errors.Is(err, rejection) {
						t.Fatalf("legacy recovery did not preserve the rejection: %v", err)
					}
					return
				}
				if op == "refresh" {
					_, err = p.ForceRefreshRejectedToken(t.Context(), original.AccessToken)
				} else {
					original.RefreshToken = "rejected"
					_, err = p.refreshFromOrgSlot(t.Context(), original)
				}
				if !tc.wantErr(err) {
					t.Fatalf("unexpected refresh error after DEK %s: %v", tc.name, err)
				}
			})
		}
	}
}

func TestCrossPlatformCoverageDarwinProfileRepairAndMigrationRecheckDEK(t *testing.T) {
	for _, op := range []string{"login-preparation", "legacy-profile-migration", "existing-profile-repair"} {
		t.Run(op, func(t *testing.T) {
			t.Setenv(keychain.StorageDirEnv, t.TempDir())
			t.Setenv(keychain.DisableKeychainEnv, "")
			const corpID = "corp"
			dir := t.TempDir()
			locked := errors.New("keychain locked")
			var reads int
			var getErr error
			key := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{1}, 32))
			keychain.SwapDarwinKeyringForTest(t,
				func() (string, error) {
					reads++
					return key, getErr
				},
				func(string) error {
					t.Error("unexpected Keychain write")
					return errors.New("unexpected Keychain write")
				},
			)

			original := testToken("original", corpID, "Org")
			if op == "legacy-profile-migration" {
				if err := SaveTokenDataKeychain(original); err != nil {
					t.Fatal(err)
				}
			} else if err := SaveTokenData(dir, original); err != nil {
				t.Fatal(err)
			}
			if _, err := LoadTokenDataKeychain(); err != nil {
				t.Fatal(err)
			}
			before := reads
			getErr = locked
			if op == "login-preparation" {
				if err := prepareLoginPersistence(dir); !keychain.IsUnavailable(err) {
					t.Fatalf("login preparation accepted stale credentials: %v", err)
				}
			} else if err := EnsureProfilesMigration(dir); err != nil {
				t.Fatalf("migration should skip unavailable credentials: %v", err)
			}
			if reads != before+1 {
				t.Fatalf("operation made %d new Keychain reads, want 1", reads-before)
			}
			if op == "legacy-profile-migration" {
				if _, err := os.Stat(ProfilesPath(dir)); !os.IsNotExist(err) {
					t.Fatalf("migration published a profile using stale credentials: %v", err)
				}
				if data, err := LoadTokenDataKeychainForCorpID(corpID); !errors.Is(err, ErrTokenDataNotFound) || data != nil {
					t.Fatalf("migration published a stale organization token: %v", err)
				}
			}
		})
	}
}
