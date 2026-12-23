package app

import (
	authpkg "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/auth"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/keychain"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestAllCommandsSeedLocalProfile(t *testing.T) {
	home := os.Getenv("DWS_ALL_COMMANDS_LOCAL_HOME")
	if home == "" {
		t.Skip("opt-in owned local CLI fixture")
	}
	if !filepath.IsAbs(home) || filepath.Base(home) != "local-home" || !strings.HasPrefix(filepath.Base(filepath.Dir(home)), "dws-all-") {
		t.Fatal("fixture must live in the runner-owned temporary local-home")
	}
	for k, v := range map[string]string{"HOME": home, "DWS_CONFIG_DIR": filepath.Join(home, "config"), keychain.StorageDirEnv: filepath.Join(home, "keychain"), keychain.TestNamespaceEnv: home, keychain.DisableKeychainEnv: "1"} {
		t.Setenv(k, v)
	}
	data := &authpkg.TokenData{AccessToken: "fixture-profile-only-oauth", RefreshToken: "fixture-refresh-never-used", ExpiresAt: time.Date(2100, 1, 1, 0, 0, 0, 0, time.UTC), RefreshExpAt: time.Date(2100, 1, 1, 0, 0, 0, 0, time.UTC), CorpID: "fixture-corp", UserID: "1001", CorpName: "Fixture", UserName: "Fixture", ClientID: "fixture-client"}
	if err := authpkg.SaveTokenData(filepath.Join(home, "config"), data); err != nil {
		t.Fatal(err)
	}
	t.Log("created synthetic local-only profile with file-backed test keychain; server HOME remains separate")
}
