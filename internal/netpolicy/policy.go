// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

// Package netpolicy separates outbound routing from each caller's target,
// credential, redirect and retry policies. Policies are invocation snapshots;
// no process-global transport or environment is mutated.
package netpolicy

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/domainmap"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/pkg/edition"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
)

// Settings is the versioned, non-secret persisted network configuration.
// Pointers distinguish an absent setting from an explicit empty bypass list.
type Settings struct {
	Proxy    *string `json:"proxy,omitempty"`
	NoProxy  *string `json:"no_proxy,omitempty"`
	CABundle *string `json:"ca_bundle,omitempty"`
}

type Overrides struct{ Proxy, NoProxy *string }
type Environment map[string]string

var systemCertPool = x509.SystemCertPool

func SnapshotEnvironment() Environment {
	e := Environment{}
	for _, k := range []string{"DWS_PROXY", "DWS_NO_PROXY", "DWS_CA_BUNDLE", "HTTP_PROXY", "HTTPS_PROXY", "NO_PROXY", "http_proxy", "https_proxy", "no_proxy", "ALL_PROXY", "all_proxy", "REQUEST_METHOD", "DWS_CONFIG_DIR", "DWS_DOMAIN_MAP_ENABLED", "DWS_DOMAIN_MAP_FILE", "DWS_DOMAIN_MAP_STRICT", "DWS_DOMAIN_MAP_BYPASS"} {
		if v, ok := os.LookupEnv(k); ok {
			e[k] = v
		}
	}
	return e
}

type bypassRule struct {
	host, port string
	network    netip.Prefix
	ip         netip.Addr
	subdomains bool
}

// Policy is immutable after Resolve; only its owned connection-pool cache changes.
type Policy struct {
	domainMap                                      *domainmap.Config
	mode, source, noProxy, noProxySource, caBundle string
	httpProxy, httpsProxy                          *url.URL
	rules                                          []bypassRule
	all, cgi, unsupportedAllProxy                  bool
	roots                                          *x509.CertPool
	mu                                             sync.Mutex
	transports                                     map[*http.Transport]*http.Transport
}

func value(e Environment, upper, lower string) string {
	if e[upper] != "" {
		return e[upper]
	}
	return e[lower]
}

// Resolve validates the selected configuration before any request can be sent.
func Resolve(s Settings, o Overrides, e Environment) (*Policy, error) {
	p := &Policy{mode: "auto", source: "default", noProxySource: "default", cgi: e["REQUEST_METHOD"] != "", transports: map[*http.Transport]*http.Transport{}}
	var rules []bypassRule
	var all bool
	dm, err := domainmap.Load(e, func(host, port string) bool {
		if all {
			return true
		}
		ip, _ := netip.ParseAddr(host)
		ip = ip.Unmap()
		for _, r := range rules {
			if r.port != "" && r.port != port {
				continue
			}
			if (r.ip.IsValid() && r.ip == ip) || r.network.Contains(ip) || (r.host != "" && ((!r.subdomains && host == r.host) || (r.subdomains && strings.HasSuffix(host, "."+r.host)))) {
				return true
			}
		}
		return false
	})
	if err != nil {
		return nil, err
	}
	if dm != nil {
		rules, all, err = parseBypass(e["DWS_DOMAIN_MAP_BYPASS"], true, "DWS_DOMAIN_MAP_BYPASS")
		if err != nil {
			return nil, err
		}
		p.domainMap = dm
	}
	if s.Proxy != nil {
		p.mode, p.source = *s.Proxy, "profile"
	}
	if v, ok := e["DWS_PROXY"]; ok {
		p.mode, p.source = v, "DWS_PROXY"
	}
	if o.Proxy != nil {
		p.mode, p.source = *o.Proxy, "flag"
	}
	p.mode = strings.TrimSpace(p.mode)
	if p.mode == "" {
		return nil, fmt.Errorf("network: proxy must be auto, direct, or a supported proxy URL")
	}
	if s.NoProxy != nil {
		p.noProxy, p.noProxySource = *s.NoProxy, "profile"
	}
	if v := value(e, "NO_PROXY", "no_proxy"); v != "" {
		p.noProxy, p.noProxySource = v, "NO_PROXY"
	}
	if v, ok := e["DWS_NO_PROXY"]; ok {
		p.noProxy, p.noProxySource = v, "DWS_NO_PROXY"
	}
	if o.NoProxy != nil {
		p.noProxy, p.noProxySource = *o.NoProxy, "flag"
	}
	if p.mode != "direct" {
		var err error
		if p.rules, p.all, err = parseBypass(p.noProxy, p.noProxySource != "NO_PROXY", p.noProxySource); err != nil {
			return nil, err
		}
		if p.mode == "auto" {
			p.httpProxy, err = parseProxy(value(e, "HTTP_PROXY", "http_proxy"), true)
			if err != nil {
				return nil, fmt.Errorf("network: invalid HTTP_PROXY (value omitted)")
			}
			p.httpsProxy, err = parseProxy(value(e, "HTTPS_PROXY", "https_proxy"), true)
			if err != nil {
				return nil, fmt.Errorf("network: invalid HTTPS_PROXY (value omitted)")
			}
			p.unsupportedAllProxy = value(e, "ALL_PROXY", "all_proxy") != ""
		} else {
			u, err := parseProxy(p.mode, false)
			if err != nil {
				return nil, err
			}
			p.httpProxy, p.httpsProxy, p.mode = u, u, "proxy"
		}
	}
	if s.CABundle != nil {
		p.caBundle = *s.CABundle
	}
	if v, ok := e["DWS_CA_BUNDLE"]; ok {
		p.caBundle = v
	}
	if p.caBundle != "" {
		if !filepath.IsAbs(p.caBundle) {
			return nil, fmt.Errorf("network: CA bundle path must be absolute")
		}
		pem, err := os.ReadFile(p.caBundle)
		if err != nil {
			return nil, fmt.Errorf("network: cannot read configured CA bundle")
		}
		roots, err := systemCertPool()
		if err != nil {
			return nil, fmt.Errorf("network: cannot load system CA roots")
		}
		if !roots.AppendCertsFromPEM(pem) {
			return nil, fmt.Errorf("network: CA bundle contains no certificates")
		}
		p.roots = roots
	}
	return p, nil
}

func parseProxy(raw string, legacy bool) (*url.URL, error) {
	if raw == "" && legacy {
		return nil, nil
	}
	if legacy && !strings.Contains(raw, "://") {
		raw = "http://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || u.Opaque != "" || (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" {
		return nil, fmt.Errorf("network: invalid proxy URL (value omitted)")
	}
	switch u.Scheme {
	case "http", "https", "socks5", "socks5h":
	default:
		return nil, fmt.Errorf("network: unsupported proxy scheme; use http, https, socks5 or socks5h")
	}
	if port := u.Port(); port != "" {
		n, err := strconv.Atoi(port)
		if err != nil || n < 1 || n > 65535 {
			return nil, fmt.Errorf("network: invalid proxy port (value omitted)")
		}
	}
	return u, nil
}

func parseBypass(raw string, strict bool, source string) ([]bypassRule, bool, error) {
	var rules []bypassRule
	for _, entry := range strings.Split(raw, ",") {
		entry = strings.ToLower(strings.TrimSpace(entry))
		if entry == "" {
			continue
		}
		if entry == "*" {
			return nil, true, nil
		}
		rule, kind, ok := parseBypassEntry(entry)
		if !ok {
			if strict {
				return nil, false, fmt.Errorf("network: invalid NO_PROXY %s from %s (value omitted)", kind, source)
			}
			continue
		}
		rules = append(rules, rule)
	}
	return rules, false, nil
}

func parseBypassEntry(entry string) (bypassRule, string, bool) {
	var r bypassRule
	if prefix, ok := parseBypassPrefix(entry); ok {
		r.network = prefix
		return r, "", true
	}
	if ip, ok := parseBypassIP(entry); ok {
		r.ip = ip
		return r, "", true
	}
	if host, port, err := net.SplitHostPort(entry); err == nil {
		portNumber, portErr := strconv.Atoi(port)
		if portErr != nil || portNumber < 1 || portNumber > 65535 {
			return bypassRule{}, "port", false
		}
		r.port = port
		entry = host
	}
	if ip, err := netip.ParseAddr(entry); err == nil {
		r.ip = ip.Unmap()
		return r, "", true
	}
	r.subdomains = strings.HasPrefix(entry, ".") || strings.HasPrefix(entry, "*.")
	r.host = strings.TrimSuffix(strings.TrimPrefix(strings.TrimPrefix(entry, "*."), "."), ".")
	if r.host == "" || strings.ContainsAny(r.host, "/:*[] \t\r\n") {
		return bypassRule{}, "entry", false
	}
	return r, "", true
}

func parseBypassPrefix(entry string) (netip.Prefix, bool) {
	if prefix, err := netip.ParsePrefix(entry); err == nil {
		return prefix, true
	}
	if strings.HasPrefix(entry, "[") {
		if end := strings.Index(entry, "]/"); end > 1 {
			if prefix, err := netip.ParsePrefix(entry[1:end] + entry[end+1:]); err == nil && prefix.Addr().Is6() {
				return prefix, true
			}
		}
	}
	return netip.Prefix{}, false
}

func parseBypassIP(entry string) (netip.Addr, bool) {
	if ip, err := netip.ParseAddr(entry); err == nil {
		return ip.Unmap(), true
	}
	if strings.HasPrefix(entry, "[") && strings.HasSuffix(entry, "]") {
		if ip, err := netip.ParseAddr(entry[1 : len(entry)-1]); err == nil && ip.Is6() {
			return ip.Unmap(), true
		}
	}
	return netip.Addr{}, false
}

func (p *Policy) route(u *url.URL) (*url.URL, string, error) {
	if u == nil {
		return nil, "", fmt.Errorf("network: missing target URL")
	}
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	ip, _ := netip.ParseAddr(host)
	ip = ip.Unmap()
	if p.mode == "direct" {
		return nil, "direct mode", nil
	}
	if host == "localhost" || ip.IsLoopback() {
		return nil, "loopback target", nil
	}
	port := u.Port()
	if port == "" {
		if u.Scheme == "https" || u.Scheme == "wss" {
			port = "443"
		} else {
			port = "80"
		}
	}
	if p.all {
		return nil, "NO_PROXY *", nil
	}
	for _, r := range p.rules {
		if r.port != "" && r.port != port {
			continue
		}
		if (r.ip.IsValid() && r.ip == ip) || (r.network.IsValid() && r.network.Contains(ip)) || (r.host != "" && ((!r.subdomains && host == r.host) || strings.HasSuffix(host, "."+r.host))) {
			return nil, "NO_PROXY match", nil
		}
	}
	var proxy *url.URL
	switch u.Scheme {
	case "http", "ws":
		proxy = p.httpProxy
		if proxy != nil && p.cgi && p.mode == "auto" {
			return nil, "", fmt.Errorf("network: refusing HTTP_PROXY in CGI environment")
		}
	case "https", "wss":
		proxy = p.httpsProxy
	default:
		return nil, "", fmt.Errorf("network: unsupported target scheme")
	}
	if proxy == nil {
		return nil, "no proxy configured for target scheme", nil
	}
	copy := *proxy
	return &copy, "configured proxy", nil
}

func (p *Policy) Proxy(req *http.Request) (*url.URL, error) {
	u, _, err := p.route(req.URL)
	return u, err
}

// Explanation contains no URL paths, queries, userinfo or credentials.
type Explanation struct {
	DomainMapEnabled bool   `json:"domain_map_enabled"`
	DomainMapStrict  bool   `json:"domain_map_strict"`
	DomainMapRules   int    `json:"domain_map_rules"`
	DomainMapAction  string `json:"domain_map_action,omitempty"`
	Gateway          string `json:"gateway,omitempty"`
	Mode             string `json:"mode"`
	Source           string `json:"source"`
	NoProxySource    string `json:"no_proxy_source"`
	Target           string `json:"target,omitempty"`
	Route            string `json:"route,omitempty"`
	Reason           string `json:"reason,omitempty"`
	Proxy            string `json:"proxy,omitempty"`
	HTTPProxy        string `json:"http_proxy,omitempty"`
	HTTPSProxy       string `json:"https_proxy,omitempty"`
	CustomCA         bool   `json:"custom_ca"`
	ALLProxyIgnored  bool   `json:"all_proxy_ignored"`
}

// Origin returns only the scheme and host, including a port when present.
func Origin(u *url.URL) string {
	if u == nil {
		return ""
	}
	return u.Scheme + "://" + u.Host
}

// Summary reports the effective settings without evaluating a target.
func (p *Policy) Summary() Explanation {
	e := Explanation{Mode: p.mode, Source: p.source, NoProxySource: p.noProxySource, HTTPProxy: Origin(p.httpProxy), HTTPSProxy: Origin(p.httpsProxy), CustomCA: p.roots != nil, ALLProxyIgnored: p.unsupportedAllProxy}
	if dm := p.domainMap; dm != nil {
		e.DomainMapEnabled = true
		e.DomainMapStrict = dm.Strict
		e.DomainMapRules = dm.Count()
	}
	return e
}

func (p *Policy) Explain(u *url.URL) (Explanation, error) {
	e := p.Summary()
	if u != nil {
		e.Target = Origin(u)
		if dm := p.domainMap; dm != nil {
			var action string
			u, action, _ = dm.Evaluate(u)
			e.DomainMapAction = action
			if action == "blocked" {
				e.Route = "blocked"
				return e, nil
			}
			if action == "mapped" {
				e.Gateway = Origin(u)
			}
		}
		proxy, reason, err := p.route(u)
		if err != nil {
			return e, err
		}

		e.Route = "direct"
		e.Reason = reason
		if proxy != nil {
			e.Route = "proxy"
			e.Proxy = Origin(proxy)
		}
	}
	return e, nil
}

type contextKey struct{}

func WithPolicy(ctx context.Context, p *Policy) context.Context {
	return context.WithValue(ctx, contextKey{}, p)
}
func FromContext(ctx context.Context) *Policy { p, _ := ctx.Value(contextKey{}).(*Policy); return p }

// Transport clones tuned caller settings and overrides only network routing and
// optional CA roots. Caller-owned and global transports are never modified.
func (p *Policy) Transport(base *http.Transport) *http.Transport {
	p.mu.Lock()
	defer p.mu.Unlock()
	if t := p.transports[base]; t != nil {
		return t
	}
	t := base.Clone()
	t.Proxy = p.Proxy
	if dm := p.domainMap; dm != nil && dm.Strict {
		dial := t.DialContext
		if dial == nil {
			dial = (&net.Dialer{}).DialContext
		}
		t.DialTLS = nil
		t.DialTLSContext = nil
		t.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
			h, port, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, errors.New("network: invalid dial address")
			}
			if !dm.IsAllowedDialHost(h, port) && !proxyAddress(p.httpProxy, addr) && !proxyAddress(p.httpsProxy, addr) {
				return nil, errors.New("network: domain map strict denied dial")
			}
			return dial(ctx, network, addr)
		}
	}
	if p.roots != nil {
		if t.TLSClientConfig == nil {
			t.TLSClientConfig = &tls.Config{}
		}
		t.TLSClientConfig.RootCAs = p.roots.Clone()
	}
	p.transports[base] = t
	return t
}

func (p *Policy) CloseIdleConnections() {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, t := range p.transports {
		t.CloseIdleConnections()
	}
}

// Keep only the latest standalone policy. File identity catches atomic
// replacement even when size and modification time are preserved.
type fallbackKey struct {
	environment, mapPath          string
	mapping, bundle, bundleTarget os.FileInfo
}

func snapshotKey(env Environment) fallbackKey {
	// fmt orders string map keys; %#v quotes keys and values unambiguously.
	k := fallbackKey{environment: fmt.Sprintf("%#v", env)}
	// Resolve reports configuration and file errors. Missing metadata never
	// matches an existing file.
	k.mapPath, _ = domainmap.FilePath(env)
	if k.mapPath != "" {
		k.mapping, _ = os.Lstat(k.mapPath)
	}
	if path := env["DWS_CA_BUNDLE"]; path != "" {
		k.bundle, _ = os.Lstat(path)
		k.bundleTarget, _ = os.Stat(path) // Also track CA rotation behind a symlink.
	}
	return k
}

func sameFileState(a, b os.FileInfo) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return a.Mode() == b.Mode() && a.Size() == b.Size() && a.ModTime().Equal(b.ModTime()) && os.SameFile(a, b)
}

func (k fallbackKey) matches(other fallbackKey) bool {
	return k.environment == other.environment && k.mapPath == other.mapPath &&
		sameFileState(k.mapping, other.mapping) && sameFileState(k.bundle, other.bundle) && sameFileState(k.bundleTarget, other.bundleTarget)
}

var fallback struct {
	sync.Mutex
	key    fallbackKey
	policy *Policy
}

// A nil candidate is a lookup. Recheck on publication so concurrent
// resolutions of the same snapshot share a single pool.
func cachedPolicy(key fallbackKey, candidate *Policy) *Policy {
	fallback.Lock()
	old := fallback.policy
	if old != nil && key.matches(fallback.key) {
		fallback.Unlock()
		return old
	}
	if candidate != nil {
		fallback.key, fallback.policy = key, candidate
	}
	fallback.Unlock()
	if candidate != nil && old != nil {
		old.CloseIdleConnections()
	}
	return candidate
}

// Current prefers the invocation policy over the standalone snapshot.
func Current(ctx context.Context) (*Policy, error) {
	if p := FromContext(ctx); p != nil {
		return p, nil
	}
	env := SnapshotEnvironment()
	key := snapshotKey(env)
	if p := cachedPolicy(key, nil); p != nil {
		return p, nil
	}
	p, err := Resolve(Settings{}, Overrides{}, env)
	if err != nil {
		return nil, err
	}
	// Do not cache a policy under metadata that changed during resolution.
	if !key.matches(snapshotKey(env)) {
		return nil, errors.New("network: configuration changed during resolution")
	}
	return cachedPolicy(key, p), nil
}

func proxyAddress(u *url.URL, addr string) bool {
	if u == nil {
		return false
	}
	port := u.Port()
	if port == "" {
		switch u.Scheme {
		case "https":
			port = "443"
		case "http":
			port = "80"
		default:
			port = "1080"
		}
	}
	return strings.EqualFold(addr, net.JoinHostPort(u.Hostname(), port))
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func (p *Policy) RoundTripper(base http.RoundTripper) http.RoundTripper {
	if wrapper, ok := base.(interface {
		WithNetworkPolicy(*Policy) http.RoundTripper
	}); ok {
		return wrapper.WithNetworkPolicy(p)
	}
	if base == nil {
		base = http.DefaultTransport
	}
	if t, ok := base.(*http.Transport); ok {
		base = p.Transport(t)
	}
	if p.domainMap == nil {
		return base
	}
	gateway := edition.Get().GatewayRoundTrip
	return roundTripFunc(func(req *http.Request) (*http.Response, error) {
		v, err := p.domainMap.Rewrite(req.URL)
		if err != nil {
			if req.Body != nil {
				req.Body.Close()
			}
			return nil, err
		}
		if v == req.URL {
			return base.RoundTrip(req)
		}
		clone := req.Clone(req.Context())
		clone.URL = v
		clone.Host = ""
		if gateway != nil {
			return gatewayHop(clone, base, gateway)
		}
		return base.RoundTrip(clone)
	})
}

// A hook and the transport can both close the shared upload on error.
type gatewayBody struct {
	io.Reader
	closeOnce func() error
}

func (b *gatewayBody) Close() error { return b.closeOnce() }

func gatewayHop(req *http.Request, base http.RoundTripper, hook func(*http.Request, http.RoundTripper) (*http.Response, error)) (*http.Response, error) {
	// Capture values before handing a mutable request to overlay code.
	target, ctx := *req.URL, req.Context()
	body := req.Body
	if body != nil && body != http.NoBody {
		body = &gatewayBody{Reader: body, closeOnce: sync.OnceValue(body.Close)}
		req.Body = body
	}
	var used atomic.Bool
	next := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if used.Swap(true) {
			return nil, errors.New("network: gateway next already used")
		}
		// Pin the complete mapped path including its escaping.
		if r == nil || r.URL == nil || r.Host != "" || r.URL.User != nil || r.URL.Opaque != "" || r.RequestURI != "" ||
			r.URL.Scheme != target.Scheme || r.URL.Host != target.Host || r.URL.Path != target.Path || r.URL.EscapedPath() != target.EscapedPath() ||
			strings.Contains(target.Path, "\\") || strings.Contains("/"+target.Path+"/", "/../") {
			return nil, errors.New("network: gateway destination changed or unsafe")
		}
		deadline, ok := ctx.Deadline()
		got, has := r.Context().Deadline()
		if ctx.Done() != r.Context().Done() || ok != has || !deadline.Equal(got) {
			return nil, errors.New("network: gateway request context changed")
		}
		return base.RoundTrip(r.Clone(r.Context()))
	})
	resp, err := hook(req, next)
	sent := used.Swap(true) // Invalidate a retained next after the hook returns.
	if body != nil && (!sent || err != nil || resp == nil) {
		body.Close()
	}
	return resp, err
}

// bind keeps the caller's settings and custom round trippers.
func bind(p *Policy, client *http.Client) *http.Client {
	if client == nil {
		client = &http.Client{}
	}
	copy := *client
	if copy.Transport == nil {
		copy.Transport = http.DefaultTransport
	}
	copy.Transport = p.RoundTripper(copy.Transport)
	return &copy
}

func gatewayRedirectPolicy(dm *domainmap.Config, original func(*http.Request, []*http.Request) error) func(*http.Request, []*http.Request) error {
	return func(next *http.Request, via []*http.Request) error {
		prior := via[len(via)-1]
		if v, a, prefix := dm.Evaluate(prior.URL); a == "mapped" {
			dest := next.URL
			// Go resolves relative Location against the logical request. Check it against the wire URL instead.
			if next.Response != nil {
				location, err := url.Parse(next.Response.Header.Get("Location"))
				if err != nil {
					return errors.New("network: invalid gateway redirect")
				}
				dest = v.ResolveReference(location)
			}
			decoded, _ := url.PathUnescape(prefix)
			clean := path.Clean(dest.Path)
			if dest.User != nil || dest.Scheme != v.Scheme || !strings.EqualFold(dest.Host, v.Host) || (decoded != "" && clean != decoded && !strings.HasPrefix(clean, decoded+"/")) {
				return errors.New("network: gateway redirect denied")
			}
			// Restore the logical origin for upstream redirect checks and the next hop.
			escaped := dest.EscapedPath()
			if prefix != "" && escaped != prefix && !strings.HasPrefix(escaped, prefix+"/") {
				return errors.New("network: gateway redirect denied")
			}
			logical := *dest
			logical.Scheme = prior.URL.Scheme
			logical.Host = prior.URL.Host
			logical.RawPath = strings.TrimPrefix(escaped, prefix)
			logical.Path, _ = url.PathUnescape(logical.RawPath)
			next.URL = &logical
			next.Host = ""
		}
		if original != nil {
			return original(next, via)
		}
		if len(via) >= 10 {
			return errors.New("stopped after 10 redirects")
		}
		return nil
	}
}

// Do preserves caller injection (including mocks), timeouts and redirects.
func Do(client *http.Client, req *http.Request) (*http.Response, error) {
	p, err := Current(req.Context())
	if err != nil {
		return nil, err
	}
	bound := bind(p, client)
	if p.domainMap != nil {
		bound.CheckRedirect = gatewayRedirectPolicy(p.domainMap, bound.CheckRedirect)
	}
	resp, err := bound.Do(req)
	// net/http includes the full request URL in url.Error. Signed resource
	// URLs and OAPI access_token queries must not escape through diagnostics.
	var requestError *url.Error
	if errors.As(err, &requestError) {
		copy := *requestError
		if target, parseErr := url.Parse(copy.URL); parseErr == nil {
			copy.URL = target.Scheme + "://" + target.Host
		} else {
			copy.URL = "<redacted target>"
		}
		// net/http emits an untyped error with the raw Location before
		// calling CheckRedirect. Match only that case, keeping transport
		// cancellation, timeout and other error types intact.
		if strings.HasPrefix(copy.Err.Error(), "failed to parse Location header ") {
			copy.Err = errors.New("invalid HTTP redirect location")
		}
		err = &copy
	}
	return resp, err
}

// EnvironmentProxy is for the standalone download constructor; CLI requests
// additionally use their invocation snapshot via Do.
func EnvironmentProxy(req *http.Request) (*url.URL, error) {
	p, err := Resolve(Settings{}, Overrides{}, SnapshotEnvironment())
	if err != nil {
		return nil, err
	}
	return p.Proxy(req)
}
