// Package execctx carries invocation state without depending on the CLI framework.
package execctx

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type ExecutionMode string

const (
	ModeCLI    ExecutionMode = "cli"
	ModeServer ExecutionMode = "server"
)

type FSMode string

const (
	FSModeHostNative FSMode = "host-native"
	FSModeJailed     FSMode = "jailed"
	FSModeDisabled   FSMode = "disabled"
	FSModeEphemeral  FSMode = "ephemeral"
)

type IOStreams struct {
	In       io.Reader
	Out, Err io.Writer
	IsTTY    bool
}
type AuthType string

const (
	AuthTypeNone  AuthType = ""
	AuthTypeOAuth AuthType = "oauth"
	AuthTypePAT   AuthType = "pat"
	AuthTypeApp   AuthType = "app"
)

type AuthContext struct {
	Type                                                             AuthType
	AccessToken, ClientID, ClientSecret, CorpID, UserID, LoginRegion string
	AllowLocalFallback                                               bool
}
type TraceContext struct{ RequestID, AgentName, AgentHost, AgentProduct, AgentCode, TraceID, SessionID, MessageID string }
type EnvLookup func(string) (string, bool)
type FSContext struct {
	Mode                 FSMode
	WorkDir, AllowedRoot string
}

// PathLabel preserves the user's presentation independently of rooted IO.
type PathLabel struct{ Original, Resolved string }

// RoutingContext snapshots trusted process routing at server startup.
type RoutingContext struct{ BaseURL, Override, AITableURL, AITableHelperURL string }

type Context struct {
	Routing            RoutingContext
	PathLabels         map[string]PathLabel
	HTTPTransport      *http.Transport
	HTTPTrustedDomains []string
	AllowHTTPEndpoints bool
	Yes                bool
	Mode               ExecutionMode
	IO                 IOStreams
	Auth               AuthContext
	Trace              TraceContext
	FS                 FSContext
	Env                EnvLookup
	Argv               []string
	CommandPath        string
	FilePutTimeout     time.Duration
	CommandPolicyCheck func(string) error
}
type key struct{}

// With takes a value snapshot. Request-owned readers/writers and Env must not
// be shared with another invocation. The returned context owns its Argv copy.
func With(parent context.Context, value *Context) context.Context {
	if parent == nil {
		parent = context.Background()
	}
	if value == nil {
		return parent
	}
	copy := *value
	copy.Argv = append([]string(nil), value.Argv...)
	if value.PathLabels != nil {
		copy.PathLabels = make(map[string]PathLabel, len(value.PathLabels))
		for k, v := range value.PathLabels {
			copy.PathLabels[k] = v
		}
	}
	copy.HTTPTrustedDomains = append([]string(nil), value.HTTPTrustedDomains...)
	if copy.Mode == ModeServer {
		copy.Auth.AllowLocalFallback = false
		copy.IO.IsTTY = false
	}
	return context.WithValue(parent, key{}, &copy)
}
func From(ctx context.Context) (*Context, bool) {
	if ctx == nil {
		return nil, false
	}
	v, ok := ctx.Value(key{}).(*Context)
	return v, ok && v != nil
}
func IsServerMode(ctx context.Context) bool { v, ok := From(ctx); return ok && v.Mode == ModeServer }
func IsInteractive(ctx context.Context) bool {
	v, ok := From(ctx)
	return ok && v.Mode != ModeServer && v.IO.IsTTY
}
func LookupEnv(ctx context.Context, name string) (string, bool) {
	if v, ok := From(ctx); ok {
		if v.Mode == ModeServer && DeniedEnv(name) {
			return "", false
		}
		if v.Env != nil {
			if value, found := v.Env(name); found || v.Mode == ModeServer {
				return value, found
			}
		}
		if v.Mode == ModeServer {
			return "", false
		}
	}
	return os.LookupEnv(name)
}

// Argv returns a defensive copy; it never reads the process command line.
func Argv(ctx context.Context) []string {
	if v, ok := From(ctx); ok {
		return append([]string(nil), v.Argv...)
	}
	return nil
}

type PathError struct{ Code string }

func (e *PathError) Error() string { return e.Code }
func pathDenied() error            { return &PathError{Code: "FS_PATH_OUT_OF_BOUNDS"} }

// ResolvePath validates the physical target (or nearest existing ancestor for
// creation). Callers must still use atomic/root-relative file operations when
// the filesystem can be changed concurrently; resolving alone is not an openat jail.
func ResolvePath(ctx context.Context, raw string) (string, error) {
	fs := FSContext{Mode: FSModeHostNative}
	server := IsServerMode(ctx)
	if v, ok := From(ctx); ok {
		fs = v.FS
		if fs.Mode == "" && !server {
			fs.Mode = FSModeHostNative
		}
	}
	if server && (fs.Mode == "" || fs.Mode == FSModeHostNative) || fs.Mode == FSModeDisabled {
		return "", &PathError{Code: "FS_ACCESS_DISABLED"}
	}
	if strings.TrimSpace(raw) == "" {
		return "", pathDenied()
	}
	if fs.Mode == FSModeHostNative {
		if !filepath.IsAbs(raw) && fs.WorkDir != "" {
			raw = filepath.Join(fs.WorkDir, raw)
		}
		return filepath.Abs(raw)
	}
	if fs.Mode != FSModeJailed && fs.Mode != FSModeEphemeral {
		return "", fmt.Errorf("invalid filesystem mode")
	}
	if !filepath.IsAbs(fs.AllowedRoot) {
		return "", pathDenied()
	}
	root, err := filepath.EvalSymlinks(fs.AllowedRoot)
	if err != nil {
		return "", pathDenied()
	}
	info, err := os.Stat(root)
	if err != nil || !info.IsDir() {
		return "", pathDenied()
	}
	wd := fs.WorkDir
	if wd == "" {
		wd = root
	} else if !filepath.IsAbs(wd) {
		wd = filepath.Join(root, wd)
	}
	wd, err = physicalPath(wd)
	if err != nil || !inside(root, wd) {
		return "", pathDenied()
	}
	if !filepath.IsAbs(raw) {
		raw = filepath.Join(wd, raw)
	}
	resolved, err := physicalPath(raw)
	if err != nil || !inside(root, resolved) {
		return "", pathDenied()
	}
	return resolved, nil
}
func inside(root, target string) bool {
	rel, err := filepath.Rel(root, target)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}
func physicalPath(path string) (string, error) {
	path = filepath.Clean(path)
	var suffix []string
	for {
		_, err := os.Lstat(path)
		if err == nil {
			real, err := filepath.EvalSymlinks(path)
			if err != nil {
				return "", err
			}
			for i := len(suffix) - 1; i >= 0; i-- {
				real = filepath.Join(real, suffix[i])
			}
			return real, nil
		}
		if !os.IsNotExist(err) {
			return "", err
		}
		parent := filepath.Dir(path)
		if parent == path {
			return "", err
		}
		suffix = append(suffix, filepath.Base(path))
		path = parent
	}
}

// Redact removes request credentials from diagnostics and audit projections.
func Redact(ctx context.Context, text string) string {
	if ec, ok := From(ctx); ok {
		secrets := []string{ec.Auth.AccessToken, ec.Auth.ClientSecret}
		if len(secrets[0]) < len(secrets[1]) {
			secrets[0], secrets[1] = secrets[1], secrets[0]
		}
		for _, secret := range secrets {
			if secret != "" {
				text = strings.ReplaceAll(text, secret, "[REDACTED]")
			}
		}
	}
	return text
}

// DisplayPath affects receipts only. IO must always use ResolvePath/OpenFile.
func DisplayPath(ctx context.Context, flag, path string) string {
	ec, ok := From(ctx)
	if !ok || ec.Mode != ModeServer {
		return path
	}
	label, ok := ec.PathLabels[flag]
	if !ok {
		return path
	}
	if filepath.Clean(path) == filepath.Clean(label.Resolved) {
		return label.Original
	}
	rel, err := filepath.Rel(label.Resolved, path)
	if err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel) {
		return filepath.Join(label.Original, rel)
	}
	return path
}
