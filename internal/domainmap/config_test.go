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
	for input, want := range map[string]string{"https://fixed.example.com/a%2Fb?q=%20#f": "https://gateway.example/api/a%2Fb?q=%20#f", "https://foo.example.com:444/b": "https://gateway.example/foo.example.com:444/b", "https://a.pre.example.com/x": "https://gateway.example:8443/x", "https://skip.example.com/x": "https://skip.example.com/x", "https://[::ffff:127.0.0.1]/": "https://[::ffff:127.0.0.1]/", "https://example.com": "", "http://example.com": "http://example.com"} {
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
