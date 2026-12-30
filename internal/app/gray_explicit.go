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
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/pipeline"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/transport"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/pkg/edition"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

func grayTokenArgument(args []string) bool {
	return grayFlagArgument(args, "--token")
}

func grayFlagArgument(args []string, name string) bool {
	prefix := name + "="
	for _, arg := range args {
		if arg == "--" {
			break
		}
		if arg == name || strings.HasPrefix(arg, prefix) {
			return true
		}
	}
	return false
}

// prepareExplicitGray records the account for offline presentation ahead of
// Cobra's flag parsing. Execution resolves grants after parsing.
func prepareExplicitGray(root *cobra.Command, args []string) {
	args, _ = normalizeProfileFlagArgs(args)
	engine := newPipelineEngine()
	rootArgs, err := normalizeStartupArgs(root.CommandPath(), engine, rootPersistentFlagSpecs(root), args)
	if err != nil {
		return
	}
	rootArgs, _ = normalizeProfileFlagArgs(rootArgs)
	root.SetContext(context.WithValue(root.Context(), grayStartupArgsKey{}, rootArgs))
	hasToken := grayTokenArgument(rootArgs)
	hasProfile := grayFlagArgument(rootArgs, "--profile")
	if !hasToken && !hasProfile {
		return
	}
	target, remaining, err := root.Find(rootArgs)
	if err != nil || target.DisableFlagParsing {
		// Cobra adds its default help and shell-completion commands after
		// root construction. Their global flags still select the right
		// cached view.
		target, remaining = root, rootArgs
	}
	remaining, err = normalizeStartupArgs(target.CommandPath(), engine, pipeline.FlagInfoFromCommand(target), remaining)
	if err != nil {
		return
	}
	flags := pflag.NewFlagSet("gray-startup", pflag.ContinueOnError)
	flags.SetOutput(io.Discard)
	token := flags.String("token", "", "")
	profile := flags.String("profile", "", "")
	flags.BoolP("help", "h", false, "")
	copyStartupFlagShapes(target, flags)
	if err := flags.Parse(remaining); err != nil {
		return
	}
	if hasToken {
		trimmedToken := strings.TrimSpace(*token)
		if trimmedToken == "" {
			root.SetContext(context.WithValue(root.Context(), grayStartupBlankTokenKey{}, true))
			return
		}
		root.SetContext(context.WithValue(root.Context(), grayStartupTokenKey{}, trimmedToken))
	} else if hasProfile {
		trimmedProfile := strings.TrimSpace(*profile)
		if trimmedProfile == "" {
			return
		}
		root.SetContext(context.WithValue(root.Context(), grayStartupProfileKey{}, trimmedProfile))
	}
}

// rootPersistentFlagSpecs extracts only root persistent flag metadata so
// pre-Find normalization handles aliases (`--PROFILE`), sticky values
// (`--timeout30`), and detached booleans (`--dry-run false`) without letting
// fuzzy matching rewrite a subcommand's local flag to a root-only flag.
func rootPersistentFlagSpecs(root *cobra.Command) []pipeline.FlagInfo {
	all := pipeline.FlagInfoFromCommand(root)
	specs := make([]pipeline.FlagInfo, 0, len(all))
	for _, spec := range all {
		if spec.RootPersistent {
			specs = append(specs, spec)
		}
	}
	return specs
}

// normalizeStartupArgs runs the read-only PreParse handler chain (alias,
// semantic-alias, sticky, paramname, boolvalue) without mutating the command
// tree so startup gray discovery agrees with PreParse execution.
func normalizeStartupArgs(commandPath string, engine *pipeline.Engine, specs []pipeline.FlagInfo, args []string) ([]string, error) {
	if len(args) == 0 || len(specs) == 0 {
		return args, nil
	}
	ctx := &pipeline.Context{
		Command:   commandPath,
		Args:      append([]string(nil), args...),
		FlagSpecs: specs,
	}
	if err := engine.RunPhase(pipeline.PreParse, ctx); err != nil {
		return nil, err
	}
	return ctx.Args, nil
}

func hasCachedGrayProduct(cmd *cobra.Command) bool {
	for cur := cmd; cur != nil; cur = cur.Parent() {
		if cur.Annotations[cli.GrayCachedProduct] != "" {
			return true
		}
	}
	return false
}

func refreshExplicitGray(cmd *cobra.Command, access cli.GrayAccess) {
	if _, err := access(cmd, cli.GrayDiscover); err != nil {
		// Errors in this path must not change the root's existing fail-closed
		// result or turn an unrelated business command into a failure.
		slog.Debug("DWS explicit gray refresh did not produce a decision")
	}
}

func startupRefreshesDefaultGraySkills(hasToken, hasProfile bool, trimmedProfile string) bool {
	if hasToken {
		return false
	}
	if !hasProfile {
		return true
	}
	current := localGrayCache(defaultConfigDir(), "", "")
	return current != "" && localGrayCache(defaultConfigDir(), trimmedProfile, "") == current
}

func syncStartupDefaultGraySkills(root *cobra.Command, hasToken, hasProfile bool, trimmedProfile string) {
	if !startupRefreshesDefaultGraySkills(hasToken, hasProfile, trimmedProfile) {
		return
	}
	if localGrayCache(defaultConfigDir(), "", "") == "" {
		home, scope, shared := installedGraySkillScope()
		if scope == "" || !shared || (!hasInstalledGraySkillWork(home, scope, false) && !hasLegacyPublicGraySkillCandidate(home, describeGrayRoot(root).skills)) {
			return
		}
	}
	// Startup refresh already resolved or failed-closed the default-profile
	// snapshot. Pass a nil access callback so skill sync stays locked and
	// strictly offline while retiring expired installed Skills on failure.
	logGraySkillSync(syncInstalledGraySkills(root, nil))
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
