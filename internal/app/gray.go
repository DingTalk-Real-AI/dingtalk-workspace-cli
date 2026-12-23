package app

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	authpkg "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/auth"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/cli"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/execctx"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/helpers"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/netpolicy"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/transport"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/pkg/edition"
	"github.com/spf13/cobra"
)

var grayDiscoveryLock = authpkg.AcquireDualLock

type grayProcessArgsKey struct{}
type grayStartupTokenKey struct{}

// Earlier discovery snapshots measured TTL after the response and were
// display-only. A normal sync creates the first authorization snapshot.
const grayCacheFilename = "grants.json"

type graySnapshot struct {
	Expires  time.Time
	Grants   cli.GrayGrants
	FailedAt int64 `json:",omitempty"`
}

func localGrayCache(configDir, profile, token string) string {
	hooks := edition.Get()
	if hooks.TokenProvider != nil || hooks.LoadToken != nil {
		return ""
	}
	data, err := authpkg.LoadTokenDataForProfile(configDir, profile)
	if err != nil || data == nil || data.UserID == "" || data.CorpID == "" || (token != "" && token != data.AccessToken) {
		return ""
	}
	endpoint := authpkg.MCPBaseURLForLoginRegion(authpkg.LoginRegion(data.LoginRegion))
	key := sha256.Sum256([]byte(strings.Join([]string{hooks.Name, endpoint, data.CorpID, data.UserID}, "\x00")))
	return filepath.Join(configDir, "gray", fmt.Sprintf("%x", key))
}

func readGrayCache(dir string) (cli.GrayGrants, bool) {
	snapshot := readGraySnapshot(dir)
	if time.Now().Before(snapshot.Expires) {
		return snapshot.Grants, true
	}
	return cli.GrayGrants{}, false
}

func readGraySnapshot(dir string) graySnapshot {
	if dir != "" {
		data, err := os.ReadFile(filepath.Join(dir, grayCacheFilename))
		var snapshot graySnapshot
		if err == nil && json.Unmarshal(data, &snapshot) == nil {
			return snapshot
		}
	}
	return graySnapshot{}
}

func saveGraySnapshot(dir string, snapshot graySnapshot) error {
	data, err := json.Marshal(snapshot)
	if err != nil {
		return err
	}
	return helpers.AtomicWriteJSON(filepath.Join(dir, grayCacheFilename), data)
}

func newGrayAccess(flags *GlobalFlags) cli.GrayAccess {
	return func(cmd *cobra.Command, mode cli.GrayMode) (cli.GrayGrants, error) {
		if mode == cli.GrayExecute && flags.DryRun {
			mode = cli.GrayCached
		}
		dir := defaultConfigDir()
		profile := flags.Profile
		token := strings.TrimSpace(flags.Token)
		if token == "" && !cmd.Flags().Parsed() {
			token, _ = cmd.Root().Context().Value(grayStartupTokenKey{}).(string)
		}
		if token != "" {
			return explicitGrayAccess(cmd.Context(), dir, token, mode)
		}
		if mode == cli.GrayCached {
			if flags.Token != "" || cmd.Flags().Changed("token") {
				return cli.GrayGrants{}, nil
			}
			if args, ok := cmd.Root().Context().Value(grayProcessArgsKey{}).([]string); ok {
				if grayTokenArgument(args) {
					return cli.GrayGrants{}, nil
				}
				if !cmd.Flags().Changed("profile") {
					selected, _, valid := preparseProfileSelection(args)
					if !valid {
						return cli.GrayGrants{}, nil
					}
					profile = selected
				}
			}
		}
		cache := ""
		if mode != cli.GrayExecute && flags.Token == "" {
			cache = localGrayCache(dir, profile, "")
		}
		if mode != cli.GrayExecute {
			if g, ok := readGrayCache(cache); ok {
				return g, nil
			}
			if mode == cli.GrayCached {
				return cli.GrayGrants{}, nil
			}
		}
		ctx, cancel := context.WithTimeout(cmd.Context(), 5*time.Second)
		defer cancel()
		snap, err := runtimeTokenManager.GetForProfile(ctx, dir, flags.Token, flags.Profile)
		if err != nil {
			return cli.GrayGrants{}, err
		}
		if mode == cli.GrayDiscover && cache != "" && cache == localGrayCache(dir, flags.Profile, snap.AccessToken) {
			if err := os.MkdirAll(cache, 0700); err == nil {
				lock, err := grayDiscoveryLock(ctx, cache)
				if err != nil {
					return cli.GrayGrants{}, err
				}
				defer lock.Release()
				if g, ok := readGrayCache(cache); ok {
					return g, nil
				}
			} else {
				cache = ""
			}
		} else {
			cache = ""
		}
		endpoint := grayEndpoint(snap.LoginRegion)
		if err := transport.NewClient(nil).ValidateTrustedEndpoint(endpoint); err != nil {
			return cli.GrayGrants{}, err
		}
		requestStarted := time.Now()
		g, err := fetchGray(ctx, endpoint, snap.AccessToken)
		if err == nil && cache != "" && g.TTL > 0 {
			_ = saveGraySnapshot(cache, grayGrantSnapshot(requestStarted, g))
		}
		return g, err
	}
}

// Server requests never use host profiles, cached grants or skill files.
func requestGrayAccess(cmd *cobra.Command, mode cli.GrayMode) (cli.GrayGrants, error) {
	ctx := cmd.Context()
	dry, _ := cmd.Flags().GetBool("dry-run")
	mock, _ := cmd.Flags().GetBool("mock")
	if mode == cli.GrayCached || dry || mock || !execctx.IsServerMode(ctx) {
		return cli.GrayGrants{}, nil
	}
	token, err := authpkg.RequestToken(ctx)
	if err != nil {
		return cli.GrayGrants{}, err
	}
	ec, _ := execctx.From(ctx)
	base := authpkg.DefaultMCPBaseURL
	if ec.Auth.LoginRegion == string(authpkg.LoginRegionInternational) {
		base = authpkg.InternationalMCPBaseURL
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	return fetchGray(ctx, strings.TrimRight(base, "/")+"/cli/dws/gray", token)
}

func grayEndpoint(region authpkg.LoginRegion) string {
	return strings.TrimRight(authpkg.MCPBaseURLForLoginRegion(region), "/") + "/cli/dws/gray"
}

func grayGrantSnapshot(started time.Time, grants cli.GrayGrants) graySnapshot {
	ttl := time.Duration(min(300, grants.TTL)) * time.Second
	return graySnapshot{Expires: started.Add(ttl), Grants: grants}
}

func fetchGray(ctx context.Context, endpoint, token string) (cli.GrayGrants, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return cli.GrayGrants{}, err
	}
	req.Header.Set("x-user-access-token", token)
	client := http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	if ec, ok := execctx.From(ctx); ok && ec.Mode == execctx.ModeServer && ec.HTTPTransport != nil {
		client.Transport = ec.HTTPTransport
	}
	res, err := netpolicy.Do(&client, req)
	if err != nil {
		return cli.GrayGrants{}, errors.New("暂时无法确认开放状态，请稍后重试")
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusUnauthorized {
		return cli.GrayGrants{}, errors.New("登录已失效")
	}
	if res.StatusCode == http.StatusForbidden {
		return cli.GrayGrants{}, errors.New("当前账号无权访问")
	}
	var grants cli.GrayGrants
	if res.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&grants) != nil ||
		grants.Products == nil || grants.Commands == nil || grants.TTL <= 0 {
		return cli.GrayGrants{}, errors.New("暂时无法确认开放状态，请稍后重试")
	}
	return grants, nil
}
