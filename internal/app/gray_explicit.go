package app

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/cli"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/transport"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/pkg/edition"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

func grayTokenArgument(args []string) bool {
	for _, arg := range args {
		if arg == "--" {
			break
		}
		if arg == "--token" || strings.HasPrefix(arg, "--token=") {
			return true
		}
	}
	return false
}

// prepareExplicitGray records the account for offline presentation ahead of
// Cobra's flag parsing. Execution resolves grants after parsing.
func prepareExplicitGray(root *cobra.Command, args []string) {
	if !grayTokenArgument(args) {
		return
	}
	target, remaining, err := root.Find(args)
	if err != nil || target.DisableFlagParsing {
		// Cobra adds its default help and shell-completion commands after
		// root construction. Their global flags still select the right
		// cached view.
		target, remaining = root, args
	}
	flags := pflag.NewFlagSet("gray-startup", pflag.ContinueOnError)
	flags.SetOutput(io.Discard)
	token := flags.String("token", "", "")
	flags.BoolP("help", "h", false, "")
	copyStartupFlagShapes(target, flags)
	if err := flags.Parse(remaining); err != nil || strings.TrimSpace(*token) == "" {
		return
	}
	ctx := context.WithValue(root.Context(), grayStartupTokenKey{}, strings.TrimSpace(*token))
	root.SetContext(ctx)
}

func refreshExplicitGray(cmd *cobra.Command, access cli.GrayAccess) {
	if _, err := access(cmd, cli.GrayDiscover); err != nil {
		// Errors in this path must not change the root's existing fail-closed
		// result or turn an unrelated business command into a failure.
		slog.Debug("DWS explicit-token gray refresh did not produce a decision")
	}
}

func explicitGrayCache(configDir, endpoint, token string) string {
	key := sha256.Sum256([]byte(strings.Join([]string{edition.Get().Name, endpoint, token}, "\x00")))
	return filepath.Join(configDir, "gray", "explicit", fmt.Sprintf("%x", key))
}

func explicitGrayAccess(ctx context.Context, configDir, token string, mode cli.GrayMode) (cli.GrayGrants, error) {
	// Explicit tokens carry no profile login region. Resolve the same active
	// gateway (including site and pre-release overrides) as the business call.
	endpoint := grayEndpoint("")
	cache := explicitGrayCache(configDir, endpoint, token)
	if mode != cli.GrayExecute {
		if grants, ok := readGrayCache(cache); ok {
			return grants, nil
		}
		if mode == cli.GrayCached {
			return cli.GrayGrants{}, nil
		}
	}
	if err := transport.NewClient(nil).ValidateTrustedEndpoint(endpoint); err != nil {
		return cli.GrayGrants{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if mode == cli.GrayExecute {
		return fetchGray(ctx, endpoint, token)
	}
	if err := os.MkdirAll(cache, 0700); err != nil {
		return cli.GrayGrants{}, err
	}
	arrived := time.Now()
	lock, err := grayDiscoveryLock(ctx, cache)
	if err != nil {
		return cli.GrayGrants{}, err
	}
	defer lock.Release()
	snapshot := readGraySnapshot(cache)
	if time.Now().Before(snapshot.Expires) {
		return snapshot.Grants, nil
	}
	// Waiters of the same failed refresh reuse the failure. A later command
	// can retry immediately, since this is not a cached gray decision.
	if arrived.UnixNano() <= snapshot.FailedAt {
		return cli.GrayGrants{}, errors.New("暂时无法确认开放状态，请稍后重试")
	}
	started := time.Now()
	grants, err := fetchGray(ctx, endpoint, token)
	if err != nil {
		_ = saveGraySnapshot(cache, graySnapshot{FailedAt: time.Now().UnixNano()})
		return cli.GrayGrants{}, err
	}
	if err := saveGraySnapshot(cache, grayGrantSnapshot(started, grants)); err != nil {
		return cli.GrayGrants{}, err
	}
	return grants, nil
}
