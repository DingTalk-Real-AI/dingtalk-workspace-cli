// Package server provides the HTTP/UDS protocol boundary without importing app.
package server

import (
	"fmt"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/execctx"
)

type Config struct {
	Listen                                      string
	FSMode                                      execctx.FSMode
	FSRoot                                      string
	MaxConcurrency                              int
	DefaultTimeout, MaxTimeout, ShutdownTimeout time.Duration
	MaxRequestBytes, MaxOutputBytes             int64
	AllowCommands                               []string
}

func DefaultConfig() Config {
	return Config{Listen: "127.0.0.1:8080", FSMode: execctx.FSModeDisabled, MaxConcurrency: 64, DefaultTimeout: 30 * time.Second, MaxTimeout: 5 * time.Minute, ShutdownTimeout: 15 * time.Second, MaxRequestBytes: 4 << 20, MaxOutputBytes: 16 << 20}
}

func (c Config) Validate() error {
	if c.MaxConcurrency < 1 || c.DefaultTimeout <= 0 || c.MaxTimeout < c.DefaultTimeout || c.ShutdownTimeout <= 0 || c.MaxRequestBytes < 1 || c.MaxOutputBytes < 1 || c.MaxOutputBytes > int64(^uint(0)>>1) {
		return fmt.Errorf("invalid server resource limits")
	}
	if strings.HasPrefix(c.Listen, "unix://") {
		if runtime.GOOS == "windows" {
			return fmt.Errorf("unix sockets are unavailable on Windows; use TCP")
		}
		if !filepath.IsAbs(strings.TrimPrefix(c.Listen, "unix://")) {
			return fmt.Errorf("unix socket must be an absolute path")
		}
	} else {
		_, port, err := net.SplitHostPort(c.Listen)
		number, portErr := strconv.Atoi(port)
		if err != nil || portErr != nil || number < 0 || number > 65535 {
			return fmt.Errorf("listen must be host:port or unix:///absolute/path")
		}
	}
	switch c.FSMode {
	case execctx.FSModeDisabled, execctx.FSModeEphemeral:
		if c.FSRoot != "" {
			return fmt.Errorf("fs-root is only valid in jailed mode")
		}
	case execctx.FSModeJailed:
		if !filepath.IsAbs(c.FSRoot) {
			return fmt.Errorf("jailed fs-root must be an existing absolute directory")
		}
		info, err := os.Stat(c.FSRoot)
		if err != nil || !info.IsDir() {
			return fmt.Errorf("jailed fs-root must be an existing absolute directory")
		}
	default:
		return fmt.Errorf("fs-mode must be disabled, jailed or ephemeral")
	}
	for _, path := range c.AllowCommands {
		if strings.TrimSpace(path) == "" || strings.ContainsAny(path, "*\r\n") {
			return fmt.Errorf("allow-commands requires explicit command paths")
		}
	}
	return nil
}

// Forbidden uses segment boundaries, never a string-prefix authorization match.
func Forbidden(path string, allow []string) bool {
	path = strings.TrimPrefix(strings.TrimSpace(path), "dws ")
	for _, p := range []string{"auth", "profile", "upgrade", "plugin", "skill", "config", "cache", "completion", "event", "dev", "devapp", "serve", "audit", "doctor", "recovery", "dingtalk-tag connect", "drive sync", "drive status", "drive pull", "drive push", "chat message send-by-webhook", "chat +messages-send-by-webhook", "chat crypto", "ec memory link", "dingtalk-tag manage login"} {
		if path == p || strings.HasPrefix(path, p+" ") {
			return true
		}
	}
	if len(allow) == 0 {
		return false
	}
	for _, p := range allow {
		p = strings.TrimPrefix(strings.TrimSpace(p), "dws ")
		if path == p || strings.HasPrefix(path, p+" ") {
			return false
		}
	}

	return true
}

// CoarseCheck runs before constructing or parsing an executable command tree.
// Canonical command authorization is repeated by the app's normalized-tree hook.
func CoarseCheck(argv []string) bool {
	for _, arg := range argv {
		if !strings.HasPrefix(arg, "-") {
			continue
		}
		name, _, _ := strings.Cut(arg, "=")
		name = strings.ToLower(strings.ReplaceAll(strings.ReplaceAll(strings.TrimLeft(name, "-"), "-", ""), "_", ""))
		if name == "token" || name == "clientsecret" {
			return false
		}
	}
	words := []string{}
	for i := 0; i < len(argv); i++ {
		arg := argv[i]
		if strings.HasPrefix(arg, "-") {
			name, _, assigned := strings.Cut(arg, "=")
			if len(words) > 0 {
				break
			}
			if !assigned {
				switch name {
				case "-f", "--format", "--profile", "--client-id", "--proxy", "--no-proxy", "--timeout", "--fields", "--jq":
					i++
				}
			}
			continue
		}
		words = append(words, arg)
		if len(words) >= 3 {
			break
		}
	}
	return !Forbidden(strings.Join(words, " "), nil)
}
