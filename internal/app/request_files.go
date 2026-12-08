package app

import (
	"net/url"
	"strings"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/execctx"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

// Resolve explicit file arguments before legacy product parsers consume them.
// Commands owning persistent host state are separately denied by request policy.
func prepareRequestFiles(cmd *cobra.Command) error {
	var failure error
	cmd.Flags().VisitAll(func(flag *pflag.Flag) {
		if failure != nil || !flag.Changed || flag.Value.Type() != "string" {
			return
		}
		value := flag.Value.String()
		prefix, path := "", value
		if strings.HasPrefix(value, "@") {
			prefix, path = "@", strings.TrimPrefix(value, "@")
		} else if !requestPathFlag(flag.Name) {
			return
		}
		if path == "" || path == "-" {
			return
		}
		// --image is a reviewed URL-or-local-file input. A remote URL is not a
		// host pathname; the owning command retains its network URL validation.
		if prefix == "" && flag.Name == "image" {
			if parsed, err := url.Parse(path); err == nil && (parsed.Scheme == "https" || parsed.Scheme == "http") && parsed.Host != "" {
				return
			}
		}
		// Raw API multipart accepts field=path.
		if flag.Name == "file" {
			if i := strings.IndexByte(path, '='); i >= 0 {
				prefix += path[:i+1]
				path = path[i+1:]
			}
		}
		if path == "-" {
			return
		}
		resolved, err := execctx.ResolvePath(cmd.Context(), path)
		if err != nil {
			failure = err
			return
		}
		failure = flag.Value.Set(prefix + resolved)
	})
	return failure
}

func requestPathFlag(name string) bool {
	// Schema cli-path is a command identity, not a filesystem pathname.
	if name == "cli-path" {
		return false
	}
	if strings.HasSuffix(name, "-file") || strings.HasSuffix(name, "-path") || strings.HasSuffix(name, "-dir") {
		return true
	}
	switch name {
	case "file", "output", "out", "image", "attachment", "directory":
		return true
	}
	return false
}
