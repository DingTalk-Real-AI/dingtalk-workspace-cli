// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0

// Package localio owns safe local artifact publication shared by product
// shortcuts. Remote names and URLs are always treated as untrusted input.
package localio

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/execctx"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/netpolicy"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	pathpkg "path"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"
)

const (
	downloadTimeout  = 10 * time.Minute
	maxDownloadBytes = int64(512 << 20)
)

type downloadTempFile interface {
	io.Writer
	Sync() error
	Close() error
}

var (
	createDownloadTemp = createDownloadTempInRoot
	secureDialContext  = (&net.Dialer{Timeout: 30 * time.Second, KeepAlive: 30 * time.Second}).DialContext
	localGetwd         = os.Getwd
	localAbs           = filepath.Abs
	localEvalSymlinks  = filepath.EvalSymlinks
	openDownloadRoot   = os.OpenRoot
	openDownloadParent = func(root *os.Root, name string) (*os.Root, error) { return root.OpenRoot(name) }
	downloadRootStat   = func(root *os.Root, name string) (os.FileInfo, error) { return root.Stat(name) }
	downloadRootLstat  = func(root *os.Root, name string) (os.FileInfo, error) { return root.Lstat(name) }
	downloadRootMkdir  = func(root *os.Root, name string, mode os.FileMode) error { return root.Mkdir(name, mode) }
	downloadRootLink   = func(root *os.Root, oldName, newName string) error { return root.Link(oldName, newName) }
	downloadRootRemove = func(root *os.Root, name string) error { return root.Remove(name) }
)

var downloadTempCounter atomic.Uint64

// DownloadOptions controls safe, atomic publication beneath BaseDir.
type DownloadOptions struct {
	ExpectedSize  *int64 // When supplied, validate downloaded bytes before publication.
	Overwrite     bool   // Explicit opt-in; defaults retain no-clobber semantics.
	BaseDir       string
	Output        string
	PreferredName string
	Headers       map[string]string
}

// DownloadResult describes the published local artifact.
type DownloadResult struct {
	SHA256       string // Hash of successfully downloaded bytes; empty for local publication.
	AbsolutePath string
	RelativePath string
	SizeBytes    int64
}

// Download validates a platform-owned HTTPS URL, resolves a workspace-relative
// output path without following symlink escapes, streams into a sibling temp
// file, fsyncs it, and atomically publishes the completed file.
func Download(ctx context.Context, rawURL string, opts DownloadOptions) (DownloadResult, error) {
	return downloadWithClient(ctx, rawURL, opts, secureHTTPClient())
}

func downloadWithClient(ctx context.Context, rawURL string, opts DownloadOptions, client *http.Client) (DownloadResult, error) {
	return downloadWithClientLimit(ctx, rawURL, opts, client, maxDownloadBytes)
}

func downloadWithClientLimit(ctx context.Context, rawURL string, opts DownloadOptions, client *http.Client, maxBytes int64) (DownloadResult, error) {
	if opts.ExpectedSize != nil && (*opts.ExpectedSize < 0 || *opts.ExpectedSize > maxBytes) {
		return DownloadResult{}, fmt.Errorf("invalid expected download size")
	}
	parsed, err := ValidateDownloadURL(rawURL)
	if err != nil {
		return DownloadResult{}, err
	}
	if execctx.IsServerMode(ctx) {
		ec, _ := execctx.From(ctx)
		base := opts.BaseDir
		if base == "" {
			base = ec.FS.WorkDir
		}
		if base == "" {
			base = ec.FS.AllowedRoot
		}
		resolvedBase, err := execctx.ResolvePath(ctx, base)
		if err != nil {
			return DownloadResult{}, err
		}
		output := opts.Output
		if output == "" {
			output = "."
		}
		if !filepath.IsAbs(output) {
			output = filepath.Join(resolvedBase, output)
		}
		resolved, err := execctx.ResolvePath(ctx, output)
		if err != nil {
			return DownloadResult{}, err
		}
		rel, err := filepath.Rel(resolvedBase, resolved)
		if err != nil {
			return DownloadResult{}, err
		}
		if strings.HasSuffix(opts.Output, "/") || strings.HasSuffix(opts.Output, string(filepath.Separator)) {
			rel += string(filepath.Separator)
		}
		opts.BaseDir, opts.Output = resolvedBase, rel
	}
	target, err := openDownloadTargetMode(opts.BaseDir, opts.Output, parsed.String(), opts.PreferredName, opts.Overwrite, ctx)
	if err != nil {
		return DownloadResult{}, err
	}
	defer target.close()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, parsed.String(), nil) // URL was fully validated above
	for key, value := range opts.Headers {
		if strings.TrimSpace(key) != "" {
			req.Header.Set(key, value)
		}
	}
	resp, err := netpolicy.Do(client, req)
	if err != nil {
		return DownloadResult{}, fmt.Errorf("下载资源失败: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return DownloadResult{}, fmt.Errorf("下载资源失败: HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	if resp.ContentLength > maxBytes {
		return DownloadResult{}, fmt.Errorf("LOCAL_DOWNLOAD_TOO_LARGE: 响应大小 %d 超过上限 %d 字节", resp.ContentLength, maxBytes)
	}
	if err := target.verifyParent(); err != nil {
		return DownloadResult{}, err
	}

	tmp, tmpName, err := createDownloadTemp(target.parentRoot)
	if err != nil {
		return DownloadResult{}, fmt.Errorf("创建下载临时文件失败: %w", err)
	}
	cleanup := func() {
		_ = tmp.Close()
		_ = target.parentRoot.Remove(tmpName)
	}
	digest := sha256.New()
	size, copyErr := io.Copy(io.MultiWriter(tmp, digest), io.LimitReader(resp.Body, maxBytes+1))
	if copyErr == nil && opts.ExpectedSize != nil && size != *opts.ExpectedSize {
		copyErr = fmt.Errorf("download size mismatch: got %d, want %d", size, *opts.ExpectedSize)
	}
	if copyErr == nil && size > maxBytes {
		copyErr = fmt.Errorf("LOCAL_DOWNLOAD_TOO_LARGE: 下载内容超过上限 %d 字节", maxBytes)
	}
	if copyErr == nil {
		copyErr = tmp.Sync()
	}
	if closeErr := tmp.Close(); copyErr == nil {
		copyErr = closeErr
	}
	if copyErr != nil {
		cleanup()
		return DownloadResult{}, fmt.Errorf("写入下载临时文件失败: %w", copyErr)
	}
	if err := target.verifyParent(); err != nil {
		cleanup()
		return DownloadResult{}, err
	}
	publish := publishTempFile
	if opts.Overwrite {
		publish = replaceDownloadFile
	}
	if err := publish(target.parentRoot, tmpName, target.destinationName); err != nil {
		cleanup()
		return DownloadResult{}, err
	}
	return DownloadResult{AbsolutePath: target.absolutePath, RelativePath: filepath.ToSlash(target.relativePath), SizeBytes: size, SHA256: hex.EncodeToString(digest.Sum(nil))}, nil
}

// ValidateOutputContext checks the request path while preserving the CLI's
// relative-workspace contract, including when request preprocessing expanded it.
func ValidateOutputContext(ctx context.Context, output string) error {
	if !execctx.IsServerMode(ctx) {
		return ValidateOutput(output)
	}
	base, err := execctx.ResolvePath(ctx, ".")
	if err != nil {
		return err
	}
	target, err := execctx.ResolvePath(ctx, output)
	if err != nil {
		return err
	}
	rel, err := filepath.Rel(base, target)
	if err != nil {
		return err
	}
	return ValidateOutput(rel)
}

// ValidateOutput rejects absolute paths and portable `..` escapes.
func ValidateOutput(output string) error {
	output = strings.TrimSpace(output)
	if output == "" {
		return fmt.Errorf("LOCAL_PATH_UNSAFE: --output 不能为空")
	}
	portable := strings.ReplaceAll(output, "\\", "/")
	if filepath.IsAbs(output) || pathpkg.IsAbs(portable) ||
		(len(portable) >= 2 && portable[1] == ':' && ((portable[0] >= 'a' && portable[0] <= 'z') || (portable[0] >= 'A' && portable[0] <= 'Z'))) {
		return fmt.Errorf("LOCAL_PATH_UNSAFE: --output 只接受工作目录内的相对路径")
	}
	clean := pathpkg.Clean(portable)
	if clean == ".." || strings.HasPrefix(clean, "../") {
		return fmt.Errorf("LOCAL_PATH_UNSAFE: --output 不允许使用 .. 逃逸工作目录")
	}
	return nil
}

// ResolveOutputPath returns a symlink-safe destination below baseDir.
type downloadTarget struct {
	baseRoot        *os.Root
	parentRoot      *os.Root
	parentInfo      os.FileInfo
	parentRelative  string
	destinationName string
	absolutePath    string
	relativePath    string
}

func (target *downloadTarget) close() {
	_ = target.parentRoot.Close()
	_ = target.baseRoot.Close()
}

func (target *downloadTarget) verifyParent() error {
	current, err := downloadRootStat(target.baseRoot, target.parentRelative)
	if err != nil || !os.SameFile(target.parentInfo, current) {
		return fmt.Errorf("LOCAL_PATH_CHANGED: 下载期间输出目录被替换")
	}
	return nil
}

func ResolveOutputPath(baseDir, output, rawURL, preferredName string) (string, string, error) {
	target, err := openDownloadTarget(baseDir, output, rawURL, preferredName)
	if err != nil {
		return "", "", err
	}
	defer target.close()
	return target.absolutePath, target.relativePath, nil
}

func openDownloadTarget(baseDir, output, rawURL, preferredName string) (*downloadTarget, error) {
	return openDownloadTargetMode(baseDir, output, rawURL, preferredName, false)
}

func openDownloadTargetMode(baseDir, output, rawURL, preferredName string, overwrite bool, contexts ...context.Context) (*downloadTarget, error) {
	if err := ValidateOutput(output); err != nil {
		return nil, err
	}
	var absBase string
	var err error
	if len(contexts) > 0 && execctx.IsServerMode(contexts[0]) {
		absBase, err = execctx.ResolvePath(contexts[0], baseDir)
		if err != nil {
			return nil, err
		}
	} else {
		if strings.TrimSpace(baseDir) == "" {
			var err error
			baseDir, err = localGetwd()
			if err != nil {
				return nil, fmt.Errorf("读取工作目录失败: %w", err)
			}
		}
		absBase, err = localAbs(baseDir)
		if err != nil {
			return nil, fmt.Errorf("解析工作目录失败: %w", err)
		}
	}
	realBase, err := localEvalSymlinks(absBase)
	if err != nil {
		return nil, fmt.Errorf("解析工作目录失败: %w", err)
	}
	baseRoot, err := openDownloadRoot(realBase)
	if err != nil {
		return nil, fmt.Errorf("打开工作目录失败: %w", err)
	}
	fail := func(err error) (*downloadTarget, error) {
		_ = baseRoot.Close()
		return nil, err
	}

	rawOutput := strings.TrimSpace(output)
	directoryIntent := rawOutput == "." || strings.HasSuffix(rawOutput, "/") || strings.HasSuffix(rawOutput, string(os.PathSeparator))
	candidate := filepath.Clean(rawOutput)
	if info, statErr := downloadRootStat(baseRoot, candidate); statErr == nil && info.IsDir() {
		directoryIntent = true
	} else if statErr != nil && !errors.Is(statErr, os.ErrNotExist) {
		return fail(fmt.Errorf("LOCAL_PATH_UNSAFE: 检查输出路径失败: %w", statErr))
	}
	if directoryIntent {
		candidate = filepath.Join(candidate, SafeFilename(preferredName, rawURL))
	}
	parent := filepath.Dir(candidate)
	if err := ensureSafeParent(baseRoot, parent); err != nil {
		return fail(err)
	}
	parentRoot, err := openDownloadParent(baseRoot, parent)
	if err != nil {
		return fail(fmt.Errorf("固定输出目录失败: %w", err))
	}
	parentInfo, err := downloadRootStat(parentRoot, ".")
	if err != nil {
		_ = parentRoot.Close()
		return fail(fmt.Errorf("读取输出目录身份失败: %w", err))
	}
	currentParent, err := downloadRootStat(baseRoot, parent)
	if err != nil || !os.SameFile(parentInfo, currentParent) {
		_ = parentRoot.Close()
		return fail(fmt.Errorf("LOCAL_PATH_CHANGED: 输出目录在解析期间被替换"))
	}
	destinationName := filepath.Base(candidate)
	if info, statErr := downloadRootLstat(parentRoot, destinationName); statErr == nil {
		if info.Mode()&os.ModeSymlink != 0 {
			_ = parentRoot.Close()
			return fail(fmt.Errorf("LOCAL_PATH_UNSAFE: --output 目标不能是符号链接"))
		}
		if info.IsDir() {
			_ = parentRoot.Close()
			return fail(fmt.Errorf("LOCAL_PATH_UNSAFE: --output 目标是目录"))
		}
		if !info.Mode().IsRegular() {
			_ = parentRoot.Close()
			return fail(fmt.Errorf("LOCAL_PATH_UNSAFE: 目标必须是普通文件"))
		}
		if !overwrite {
			_ = parentRoot.Close()
			return fail(fmt.Errorf("LOCAL_FILE_EXISTS: 目标文件已存在；请选择新的输出路径"))
		}
	} else if !errors.Is(statErr, os.ErrNotExist) {
		_ = parentRoot.Close()
		return fail(fmt.Errorf("检查输出文件失败: %w", statErr))
	}
	return &downloadTarget{
		baseRoot:        baseRoot,
		parentRoot:      parentRoot,
		parentInfo:      parentInfo,
		parentRelative:  parent,
		destinationName: destinationName,
		absolutePath:    filepath.Join(realBase, candidate),
		relativePath:    candidate,
	}, nil
}

// SafeFilename selects a portable basename from a preferred server name or URL.
func SafeFilename(preferredName, rawURL string) string {
	if name := sanitizeFilename(preferredName); name != "" {
		return name
	}
	if parsed, err := url.Parse(rawURL); err == nil {
		if decoded, decodeErr := url.PathUnescape(filepath.Base(parsed.Path)); decodeErr == nil {
			if name := sanitizeFilename(decoded); name != "" {
				return name
			}
		}
	}
	return "download"
}

// ValidateDownloadURL accepts HTTPS download URLs on any host and port, IP
// literals included — mirroring the official GUI client, which applies no
// client-side SSRF interception to downloads. Only userinfo URLs stay
// rejected; TLS hostname verification in secureHTTPClient pins the
// connection to the requested host and redirects are re-validated per hop.
func ValidateDownloadURL(rawURL string) (*url.URL, error) {
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || parsed.Scheme != "https" || parsed.Hostname() == "" || parsed.User != nil {
		return nil, fmt.Errorf("下载地址必须是合法的 HTTPS URL")
	}
	return parsed, nil
}

// SecureHTTPClient returns a download client enforcing the same URL policy
// and redirect hygiene as Download. Product shortcuts that own their
// local-file workflow (e.g. chat message resources) share it so download URL
// trust decisions stay in one place.
func SecureHTTPClient() *http.Client {
	return secureHTTPClient()
}

func secureHTTPClient() *http.Client {
	transport := &http.Transport{
		// Routing is independent of the service-issued HTTPS target policy.
		// Dedicated intranet targets can opt out through NO_PROXY.
		Proxy: netpolicy.EnvironmentProxy,
		DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
			return secureDialContext(ctx, network, address)
		},
	}
	client := &http.Client{Transport: transport, Timeout: downloadTimeout}
	client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) >= 5 {
			return fmt.Errorf("下载重定向次数超过上限")
		}
		if _, err := ValidateDownloadURL(req.URL.String()); err != nil {
			return err
		}
		// net/http copies arbitrary request headers from the initial request to
		// every redirect. Never forward service-provided download credentials to
		// a different origin, even when both hosts are on the download allowlist.
		if len(via) > 0 && !sameDownloadOrigin(via[0].URL, req.URL) {
			req.Header = make(http.Header)
		}
		return nil
	}
	return client
}

func sameDownloadOrigin(left, right *url.URL) bool {
	return downloadOrigin(left) == downloadOrigin(right)
}

func downloadOrigin(parsed *url.URL) string {
	port := parsed.Port()
	if port == "" {
		port = "443"
	}
	host := strings.ToLower(strings.TrimSuffix(parsed.Hostname(), "."))
	return strings.ToLower(parsed.Scheme) + "://" + net.JoinHostPort(host, port)
}

func ensureSafeParent(root *os.Root, parent string) error {
	if parent == "." {
		return nil
	}
	current := "."
	for _, part := range strings.Split(parent, string(os.PathSeparator)) {
		current = filepath.Join(current, part)
		info, statErr := downloadRootLstat(root, current)
		if errors.Is(statErr, os.ErrNotExist) {
			if err := downloadRootMkdir(root, current, 0o755); err != nil && !errors.Is(err, os.ErrExist) {
				return fmt.Errorf("创建输出目录失败: %w", err)
			}
			info, statErr = downloadRootLstat(root, current)
		}
		if statErr != nil {
			return fmt.Errorf("检查输出目录失败: %w", statErr)
		}
		if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
			return fmt.Errorf("LOCAL_PATH_UNSAFE: --output 父路径必须是非符号链接目录")
		}
	}
	return nil
}

func createDownloadTempInRoot(root *os.Root) (downloadTempFile, string, error) {
	name := fmt.Sprintf(".dws-download-%d-%d", os.Getpid(), downloadTempCounter.Add(1))
	file, err := root.OpenFile(name, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return nil, "", err
	}
	return file, name, nil
}

func publishTempFile(root *os.Root, tempName, destinationName string) error {
	if err := downloadRootLink(root, tempName, destinationName); err != nil {
		if errors.Is(err, os.ErrExist) {
			return fmt.Errorf("LOCAL_FILE_EXISTS: 目标文件已存在")
		}
		return fmt.Errorf("发布下载文件失败: %w", err)
	}
	if err := downloadRootRemove(root, tempName); err != nil {
		return fmt.Errorf("清理下载临时文件失败: %w", err)
	}
	return nil
}

func sanitizeFilename(raw string) string {
	normalized := strings.ReplaceAll(raw, "\\", "/")
	if strings.TrimSpace(normalized) != normalized {
		return ""
	}
	name := filepath.Base(normalized)
	if name == "" || name == "." || name == ".." || strings.HasSuffix(name, ".") || strings.HasSuffix(name, " ") {
		return ""
	}
	for _, char := range name {
		if char < 0x20 || char == 0x7f || strings.ContainsRune(`<>:"/\|?*`, char) {
			return ""
		}
	}
	stem := strings.ToUpper(strings.TrimRight(strings.SplitN(name, ".", 2)[0], " ."))
	if stem == "CON" || stem == "PRN" || stem == "AUX" || stem == "NUL" ||
		(len(stem) == 4 && (strings.HasPrefix(stem, "COM") || strings.HasPrefix(stem, "LPT")) && stem[3] >= '1' && stem[3] <= '9') {
		return ""
	}
	return name
}

// replaceDownloadFile publishes only a completed sibling temp file. Rename
// replaces the directory entry itself; it never follows the destination link.
func replaceDownloadFile(root *os.Root, tempName, destinationName string) error {
	if info, err := root.Lstat(destinationName); err == nil {
		if !info.Mode().IsRegular() {
			return fmt.Errorf("LOCAL_PATH_UNSAFE: 覆盖目标不是普通文件")
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := root.Rename(tempName, destinationName); err != nil {
		return fmt.Errorf("发布覆盖文件失败: %w", err)
	}
	return nil
}

// ResolveOutputPathContext validates and resolves an artifact inside the request root.
func ResolveOutputPathContext(ctx context.Context, base, output, rawURL, name string) (string, string, error) {
	base, output, err := normalizeRequestOutput(ctx, base, output)
	if err != nil {
		return "", "", err
	}
	target, err := openDownloadTargetMode(base, output, rawURL, name, false, ctx)
	if err != nil {
		return "", "", err
	}
	defer target.close()
	return target.absolutePath, target.relativePath, nil
}
func normalizeRequestOutput(ctx context.Context, base, output string) (string, string, error) {
	if !execctx.IsServerMode(ctx) {
		return base, output, nil
	}
	if base == "" {
		base = "."
	}
	resolvedBase, err := execctx.ResolvePath(ctx, base)
	if err != nil {
		return "", "", err
	}
	if output == "" {
		output = "."
	}
	input := output
	if !filepath.IsAbs(input) {
		input = filepath.Join(resolvedBase, input)
	}
	resolved, err := execctx.ResolvePath(ctx, input)
	if err != nil {
		return "", "", err
	}
	rel, err := filepath.Rel(resolvedBase, resolved)
	if err != nil {
		return "", "", err
	}
	if strings.HasSuffix(output, "/") {
		rel += "/"
	}
	if err := ValidateOutput(rel); err != nil {
		return "", "", err
	}
	return resolvedBase, rel, nil
}
