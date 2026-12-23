// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

// Package domainmap resolves trusted local gateway mappings.
package domainmap

import (
	"encoding/json"
	"errors"
	"io"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
)

var invalid = errors.New("network: invalid domain map configuration (value omitted)")
var dns = regexp.MustCompile("^[a-zA-Z0-9]([a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?$")

type Config struct {
	Strict bool
	rules  map[string]*url.URL
	bypass func(string, string) bool
}

func flag(s string) (bool, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "1", "yes", "on", "true":
		return true, nil
	case "", "0", "off", "false", "no":
		return false, nil
	}
	return false, invalid
}
func validHost(s string) bool {
	if a, e := netip.ParseAddr(s); e == nil {
		return a.Zone() == ""
	}
	if len(s) > 253 {
		return false
	}
	for _, l := range strings.Split(s, ".") {
		if !dns.MatchString(l) {
			return false
		}
	}
	return true
}
func local(h string) bool {
	a, _ := netip.ParseAddr(h)
	a = a.Unmap()
	return h == "localhost" || a.IsPrivate() || a.IsLoopback() || a.IsLinkLocalUnicast() || a.IsLinkLocalMulticast()
}
func target(s string) (*url.URL, error) {
	bare := !strings.Contains(s, "://")
	if strings.ContainsAny(s, "?#") || (bare && strings.Contains(s, "/")) {
		return nil, invalid
	}
	if bare {
		s = "https://" + s
	}
	u, e := url.Parse(s)
	if e != nil || !validHost(u.Hostname()) || u.User != nil || strings.HasSuffix(u.Host, ":") {
		return nil, invalid
	}
	if u.Scheme != "https" && !(u.Scheme == "http" && (u.Hostname() == "localhost" || u.Hostname() == "127.0.0.1" || u.Hostname() == "::1")) {
		return nil, invalid
	}
	if p := u.Port(); p != "" {
		n, e := strconv.Atoi(p)
		if e != nil || n < 1 || n > 65535 {
			return nil, invalid
		}
	}
	for _, part := range strings.Split(u.Path, "/") {
		if part == ".." {
			return nil, invalid
		}
	}
	return u, nil
}
func Load(env map[string]string, bypass func(string, string) bool) (*Config, error) {
	return load(env, bypass, os.Open)
}

func load(env map[string]string, bypass func(string, string) bool, open func(string) (*os.File, error)) (*Config, error) {
	path, e := FilePath(env)
	if e != nil || path == "" {
		return nil, e
	}
	strict, e := flag(env["DWS_DOMAIN_MAP_STRICT"])
	if e != nil {
		return nil, e
	}
	const limit = 256 << 10
	safe := func(i os.FileInfo) bool {
		return i.Mode().IsRegular() && i.Size() <= limit && (runtime.GOOS == "windows" || i.Mode().Perm()&022 == 0)
	}
	before, e := os.Lstat(path)
	if e != nil || !safe(before) {
		return nil, invalid
	}
	f, e := open(path)
	if e != nil {
		return nil, invalid
	}
	defer f.Close()
	after, e := f.Stat()
	if e != nil || !safe(after) || !os.SameFile(before, after) {
		return nil, invalid
	}
	data, e := io.ReadAll(io.LimitReader(f, limit+1))
	if e != nil || len(data) > limit {
		return nil, invalid
	}
	d := json.NewDecoder(strings.NewReader(string(data)))
	start, e := d.Token()
	if e != nil || start != json.Delim('{') {
		return nil, invalid
	}
	c := &Config{strict, make(map[string]*url.URL), bypass}
	for d.More() {
		k, e := d.Token()
		key, ok := k.(string)
		key = strings.ToLower(key)
		if e != nil || !ok || !validHost(strings.TrimPrefix(key, "*.")) || c.rules[key] != nil {
			return nil, invalid
		}
		var raw string
		if d.Decode(&raw) != nil {
			return nil, invalid
		}
		u, e := target(raw)
		if e != nil {
			return nil, e
		}
		c.rules[key] = u
	}
	if _, e = d.Token(); e != nil {
		return nil, invalid
	}
	if _, e = d.Token(); e != io.EOF {
		return nil, invalid
	}
	return c, nil
}
func (c *Config) Count() int { return len(c.rules) }
func (c *Config) IsAllowedDialHost(host, port string) bool {
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	if local(host) || c.bypass(host, port) {
		return true
	}
	for _, r := range c.rules {
		if strings.EqualFold(host, r.Hostname()) {
			return true
		}
	}
	return false
}
func (c *Config) Evaluate(u *url.URL) (*url.URL, string, string) {
	plain := strings.EqualFold(u.Scheme, "http")
	if !plain && u.Scheme != "https" { // Includes ws and wss, independent of STRICT.
		return u, "bypass", ""
	}
	h := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	port := u.Port()
	if port == "" {
		port = "443"
		if plain {
			port = "80"
		}
	}
	if local(h) || c.bypass(h, port) {
		return u, "bypass", ""
	}
	if plain {
		if c.Strict {
			return u, "blocked", ""
		}
		return u, "bypass", ""
	}
	for _, r := range c.rules {
		if strings.EqualFold(r.Host, u.Host) && r.Scheme == u.Scheme {
			return u, "gateway", ""
		}
	}
	r := c.rules[h]
	for s := h; r == nil; {
		i := strings.IndexByte(s, '.')
		if i < 0 {
			break
		}
		s = s[i+1:]
		r = c.rules["*."+s]
	}
	if r == nil {
		if c.Strict {
			return u, "blocked", ""
		}
		return u, "direct", ""
	}
	host := h
	if u.Port() != "" && u.Port() != "443" {
		host = u.Host
	}
	prefix := strings.TrimRight(r.EscapedPath(), "/")
	prefix = strings.ReplaceAll(prefix, "%7Bhost%7D", url.PathEscape(host))
	v := *u
	v.Scheme = r.Scheme
	v.Host = r.Host
	v.RawPath = prefix + u.EscapedPath()
	v.Path, _ = url.PathUnescape(v.RawPath)
	return &v, "mapped", prefix
}
func (c *Config) Rewrite(u *url.URL) (*url.URL, error) {
	v, a, _ := c.Evaluate(u)
	if a == "blocked" {
		return nil, errors.New("network: domain map strict denied target")
	}
	return v, nil
}

// FilePath returns the active map path, or an empty path when disabled.
func FilePath(env map[string]string) (string, error) {
	enabled, e := flag(env["DWS_DOMAIN_MAP_ENABLED"])
	if e != nil || !enabled {
		return "", e
	}
	path := env["DWS_DOMAIN_MAP_FILE"]
	if path == "" {
		dir := env["DWS_CONFIG_DIR"]
		if dir == "" {
			home, e := os.UserHomeDir()
			if e != nil {
				return "", invalid
			}
			dir = filepath.Join(home, ".dws")
		}
		path = filepath.Join(dir, "domain-map.json")
	}
	if !filepath.IsAbs(path) {
		return "", invalid
	}
	return path, nil
}
