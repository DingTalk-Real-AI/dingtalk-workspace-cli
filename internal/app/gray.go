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
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/helpers"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/transport"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/pkg/edition"
	"github.com/spf13/cobra"
)

var (
	grayDiscoveryLock       = authpkg.AcquireDualLock
	grayTokenResolveTimeout = 10 * time.Second
	grayFetchTimeout        = 5 * time.Second
	grayTokenResolver       = func(ctx context.Context, configDir, explicitToken, profile string) (AccessTokenSnapshot, error) {
		return runtimeTokenManager.GetForProfile(ctx, configDir, explicitToken, profile)
	}
)

type grayProcessArgsKey struct{}
type grayStartupArgsKey struct{}
type grayStartupTokenKey struct{}
type grayStartupBlankTokenKey struct{}
type grayStartupProfileKey struct{}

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
		profile := strings.TrimSpace(flags.Profile)
		token := strings.TrimSpace(flags.Token)
		rootCtx := cmd.Root().Context()
		if !cmd.Flags().Parsed() && rootCtx != nil {
			if token == "" {
				token, _ = rootCtx.Value(grayStartupTokenKey{}).(string)
			}
			if profile == "" {
				profile, _ = rootCtx.Value(grayStartupProfileKey{}).(string)
			}
		}
		ctx := cmd.Context()
		if ctx == nil {
			ctx = rootCtx
		}
		if ctx == nil {
			ctx = context.Background()
		}
		if token != "" {
			return explicitGrayAccess(ctx, dir, token, mode)
		}
		if (cmd.Flags().Changed("token") && token == "") || (cmd.Flags().Changed("profile") && profile == "") {
			return cli.GrayGrants{}, nil
		}
		if rootCtx != nil {
			if blankToken, _ := rootCtx.Value(grayStartupBlankTokenKey{}).(bool); blankToken {
				return cli.GrayGrants{}, nil
			}
		}
		if mode == cli.GrayCached {
			if flags.Token != "" || cmd.Flags().Changed("token") {
				return cli.GrayGrants{}, nil
			}
			if rootCtx != nil {
				args, ok := rootCtx.Value(grayStartupArgsKey{}).([]string)
				if !ok {
					args, ok = rootCtx.Value(grayProcessArgsKey{}).([]string)
				}
				if ok {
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
		}
		return profileGrayAccess(ctx, dir, flags.Token, profile, mode)
	}
}

func profileGrayAccess(ctx context.Context, dir, explicitToken, profile string, mode cli.GrayMode) (cli.GrayGrants, error) {
	if explicitToken == "" && strings.Contains(profile, ",") {
		selections, multi, err := runnerResolveMultiProfileSelections(dir, profile)
		if err != nil {
			if mode == cli.GrayCached {
				return cli.GrayGrants{}, nil
			}
			return cli.GrayGrants{}, err
		}
		if multi {
			return multiProfileGrayAccess(ctx, dir, selections, mode)
		}
	}
	return singleProfileGrayAccess(ctx, dir, explicitToken, profile, mode)
}

func multiProfileGrayAccess(ctx context.Context, dir string, selections []multiProfileSelection, mode cli.GrayMode) (cli.GrayGrants, error) {
	if len(selections) == 0 {
		return cli.GrayGrants{}, nil
	}
	collected := make([]cli.GrayGrants, 0, len(selections))
	for _, selection := range selections {
		selector := profileRuntimeSelector(selection.Profile, selection.Selector)
		grants, err := singleProfileGrayAccess(ctx, dir, "", selector, mode)
		if err != nil {
			return cli.GrayGrants{}, err
		}
		collected = append(collected, grants)
	}
	return intersectGrayGrants(collected), nil
}

func intersectGrayGrants(all []cli.GrayGrants) cli.GrayGrants {
	if len(all) == 0 {
		return cli.GrayGrants{}
	}
	if len(all) == 1 {
		return all[0]
	}
	ttl := all[0].TTL
	products := append([]string(nil), all[0].Products...)
	commands := append([]string(nil), all[0].Commands...)
	for _, next := range all[1:] {
		if next.TTL < ttl {
			ttl = next.TTL
		}
		products = intersectStrings(products, next.Products)
		commands = intersectStrings(commands, next.Commands)
	}
	return cli.GrayGrants{
		Products: products,
		Commands: commands,
		TTL:      ttl,
	}
}

func intersectStrings(base, other []string) []string {
	if len(base) == 0 || len(other) == 0 {
		return nil
	}
	allowed := make(map[string]struct{}, len(other))
	for _, item := range other {
		allowed[item] = struct{}{}
	}
	out := make([]string, 0, min(len(base), len(other)))
	seen := make(map[string]struct{}, len(base))
	for _, item := range base {
		if _, ok := allowed[item]; !ok {
			continue
		}
		if _, dup := seen[item]; dup {
			continue
		}
		seen[item] = struct{}{}
		out = append(out, item)
	}
	return out
}

func singleProfileGrayAccess(ctx context.Context, dir, explicitToken, profile string, mode cli.GrayMode) (cli.GrayGrants, error) {
	cache := ""
	if mode != cli.GrayExecute && explicitToken == "" {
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
	tokenCtx, cancelToken := context.WithTimeout(ctx, grayTokenResolveTimeout)
	snap, err := grayTokenResolver(tokenCtx, dir, explicitToken, profile)
	cancelToken()
	if err != nil {
		return cli.GrayGrants{}, err
	}
	fetchCtx, cancel := context.WithTimeout(ctx, grayFetchTimeout)
	defer cancel()
	arrived := time.Now()
	if mode == cli.GrayDiscover && cache != "" && cache == localGrayCache(dir, profile, snap.AccessToken) {
		if err := os.MkdirAll(cache, 0700); err == nil {
			lock, err := grayDiscoveryLock(fetchCtx, cache)
			if err != nil {
				return cli.GrayGrants{}, err
			}
			defer lock.Release()
			snapshot := readGraySnapshot(cache)
			if time.Now().Before(snapshot.Expires) {
				return snapshot.Grants, nil
			}
			if arrived.UnixNano() <= snapshot.FailedAt {
				return cli.GrayGrants{}, errors.New("暂时无法确认开放状态，请稍后重试")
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
	g, err := fetchGray(fetchCtx, endpoint, snap.AccessToken)
	if err != nil {
		if cache != "" {
			_ = saveGraySnapshot(cache, graySnapshot{FailedAt: time.Now().UnixNano()})
		}
		return cli.GrayGrants{}, err
	}
	if cache != "" && g.TTL > 0 {
		_ = saveGraySnapshot(cache, grayGrantSnapshot(requestStarted, g))
	}
	return g, nil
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
	res, err := client.Do(req)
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
