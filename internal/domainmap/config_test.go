// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");
package domainmap

import (
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestCrossPlatformCoverageWebSocketBypass(t *testing.T) {
	file := filepath.Join(t.TempDir(), "map.json")
	if err := os.WriteFile(file, []byte(`{"*.dingtalk.com":"https://gateway.example/events/{host}"}`), 0600); err != nil {
		t.Fatal(err)
	}
	config, err := Load(map[string]string{"DWS_DOMAIN_MAP_FILE": file, "DWS_DOMAIN_MAP_ENABLED": "1", "DWS_DOMAIN_MAP_STRICT": "1"}, func(string, string) bool { return false })
	if err != nil {
		t.Fatal(err)
	}
	for _, scheme := range []string{"ws", "wss"} {
		for _, host := range []string{"stream.dingtalk.com", "unmapped.example"} {
			raw := scheme + "://" + host + ":8443/a%2Fb?q=x%20y"
			source, err := url.Parse(raw)
			if err != nil {
				t.Fatal(err)
			}
			if target, action, prefix := config.Evaluate(source); target != source || action != "bypass" || prefix != "" {
				t.Fatalf("evaluate %s: %v %s %q", raw, target, action, prefix)
			}
			if target, err := config.Rewrite(source); err != nil || target != source || source.String() != raw {
				t.Fatalf("rewrite %s: %v %v", raw, target, err)
			}
		}
	}
}

func TestCrossPlatformCoverageDomainMap(t *testing.T) {
	file := filepath.Join(t.TempDir(), "map.json")
	if err := os.WriteFile(file, []byte(`{"*.example.com":"https://gateway.example/{host}","*.pre.example.com":"gateway.example:8443","fixed.example.com":"https://gateway.example/api/"}`), 0600); err != nil {
		t.Fatal(err)
	}
	env := map[string]string{"DWS_DOMAIN_MAP_ENABLED": "yes", "DWS_DOMAIN_MAP_FILE": file, "DWS_DOMAIN_MAP_STRICT": "on"}
	c, e := Load(env, func(h, p string) bool { return h == "skip.example.com" })
	if e != nil {
		t.Fatal(e)
	}
	for input, want := range map[string]string{"https://fixed.example.com/a%2Fb?q=%20#f": "https://gateway.example/api/a%2Fb?q=%20#f", "https://foo.example.com:444/b": "https://gateway.example/foo.example.com:444/b", "https://a.pre.example.com/x": "https://gateway.example:8443/x", "https://skip.example.com/x": "https://skip.example.com/x", "https://[::ffff:127.0.0.1]/": "https://[::ffff:127.0.0.1]/", "https://example.com": "", "http://example.com": ""} {
		u, _ := url.Parse(input)
		v, e := c.Rewrite(u)
		if want == "" {
			if e == nil {
				t.Fatal(input)
			}
			continue
		}
		if e != nil || v.String() != want || u.String() != input {
			t.Fatalf("%s => %v, %v", input, v, e)
		}
		w, e := c.Rewrite(v)
		if e != nil || w.String() != want {
			t.Fatal("second rewrite", w, e)
		}
	}
	if runtime.GOOS != "windows" {
		if e := os.Chmod(file, 0666); e != nil {
			t.Fatal(e)
		}
		if _, e := Load(env, nil); e == nil {
			t.Fatal("accepted writable file")
		}
	}
}

func TestCrossPlatformCoverageDomainMapFileValidation(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "secrets-hidden.json")
	env := map[string]string{"DWS_DOMAIN_MAP_ENABLED": "true", "DWS_DOMAIN_MAP_FILE": file}
	for _, input := range []string{"null", "{}{}", "[]", `{"*":"gateway.example"}`, `{"api.example":"http://remote.example"}`, `{"api.example":"https://user@host"}`, `{"api.example":"https://host?"}`, `{"api.example":"https://host#"}`, `{"api.example":"https://host/%2e%2e/private"}`, `{"api.example":"host:65536"}`, `{"API.example":"host","api.example":"other"}`, strings.Repeat(" ", 256*1024+1)} {
		if err := os.WriteFile(file, []byte(input), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := Load(env, nil); err == nil || strings.Contains(err.Error(), file) {
			t.Fatal("invalid mapping accepted or disclosed file")
		}
	}
	env["DWS_DOMAIN_MAP_FILE"] = dir
	if _, err := Load(env, nil); err == nil {
		t.Fatal("directory accepted")
	}
	if runtime.GOOS != "windows" {
		link := filepath.Join(dir, "link")
		if err := os.Symlink(file, link); err != nil {
			t.Fatal(err)
		}
		env["DWS_DOMAIN_MAP_FILE"] = link
		if _, err := Load(env, nil); err == nil {
			t.Fatal("symlink accepted")
		}
	}
	env["DWS_DOMAIN_MAP_STRICT"] = "bad"
	env["DWS_DOMAIN_MAP_ENABLED"] = "off"
	if c, err := Load(env, nil); err != nil || c != nil {
		t.Fatal("disabled policy read configuration")
	}
}

func TestCrossPlatformCoverageDomainMapDefaults(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	dir := filepath.Join(home, ".dws")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "domain-map.json"), []byte(`{"192.0.2.1":"gateway.example"}`), 0600); err != nil {
		t.Fatal(err)
	}
	env := map[string]string{"DWS_DOMAIN_MAP_ENABLED": "on"}
	config, err := Load(env, func(string, string) bool { return false })
	if err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse("https://other.example/q")
	if mapped, action, _ := config.Evaluate(u); mapped != u || action != "direct" || config.Count() != 1 {
		t.Fatal(mapped, action)
	}
	for host, want := range map[string]bool{"gateway.example": true, "localhost": true, "unknown.example": false} {
		if got := config.IsAllowedDialHost(host, "443"); got != want {
			t.Fatal(host, got)
		}
	}
	t.Setenv("HOME", "")
	t.Setenv("USERPROFILE", "")
	if _, err = Load(env, nil); err != invalid {
		t.Fatal("missing home", err)
	}
	for _, pair := range [][2]string{{"DWS_DOMAIN_MAP_FILE", "relative.json"}, {"DWS_DOMAIN_MAP_STRICT", "invalid"}, {"DWS_DOMAIN_MAP_ENABLED", "invalid"}} {
		_, err := Load(map[string]string{"DWS_DOMAIN_MAP_ENABLED": "on", "DWS_CONFIG_DIR": dir, pair[0]: pair[1]}, nil)
		if err != invalid {
			t.Fatal(pair[0], err)
		}
	}
}

func TestCrossPlatformCoverageDomainMapReadFailures(t *testing.T) {
	dir := t.TempDir()
	name := filepath.Join(dir, "map.json")
	env := map[string]string{"DWS_DOMAIN_MAP_ENABLED": "1", "DWS_DOMAIN_MAP_FILE": name}
	for _, input := range []string{`{"` + strings.Repeat("a", 254) + `":"gw.example"}`, `{"api.example":false}`, `{"api.example":"gw.example"`} {
		if err := os.WriteFile(name, []byte(input), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := Load(env, nil); err != invalid {
			t.Fatal("accepted malformed rule", err)
		}
	}
	if err := os.WriteFile(name, []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(dir, "other.json")
	if err := os.WriteFile(other, []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	for label, open := range map[string]func(string) (*os.File, error){
		"removed before open":  func(string) (*os.File, error) { return nil, os.ErrNotExist },
		"replaced before open": func(string) (*os.File, error) { return os.Open(other) },
		"read failure":         func(path string) (*os.File, error) { return os.OpenFile(path, os.O_WRONLY, 0) },
	} {
		t.Run(label, func(t *testing.T) {
			if _, err := load(env, nil, open); err != invalid {
				t.Fatal(err)
			}
		})
	}
}

func TestCrossPlatformCoveragePlainHTTPStrict(t *testing.T) {
	c := Config{Strict: true, bypass: func(h, p string) bool { return h == "bypass.example" && p == "80" }}
	for raw, want := range map[string]string{"http://example.com": "blocked", "http://127.0.0.1": "bypass", "http://[fc00::1]": "bypass", "http://bypass.example": "bypass", "http://bypass.example:443": "blocked", "ws://example.com": "bypass", "wss://example.com": "bypass"} {
		u, _ := url.Parse(raw)
		u.Scheme = strings.ToUpper(u.Scheme)
		if v, action, _ := c.Evaluate(u); v != u || action != want {
			t.Fatal(raw, action)
		}
		if v, err := c.Rewrite(u); (err != nil) != (want == "blocked") || (err == nil && v != u) {
			t.Fatal(raw, err)
		}
	}
	c.Strict = false
	u, _ := url.Parse("http://example.com")
	if v, action, _ := c.Evaluate(u); v != u || action != "bypass" {
		t.Fatal(action)
	}
}
