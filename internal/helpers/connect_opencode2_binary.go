// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package helpers

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/pkg/config"
)

// @opencode/cli exports both names. Its actual --version output is
// "opencode v2.5.1". Neither the filename nor a substring match is proof.
var opencode2Version = regexp.MustCompile(`^(?:opencode2? )?v?(?:[2-9]|[1-9][0-9]+)\.[0-9]+\.[0-9]+(?:-[0-9A-Za-z.-]+)?(?:\+[0-9A-Za-z.-]+)?$`)

func opencode2Prefix() string {
	return filepath.Join(config.DefaultConfigDir(), "connect", "opencode2-cli")
}

func hasOpenCodeBinary() bool {
	_, ok := locateBinary(agentSpecs["opencode2"].bins, nil)
	return ok
}

// Keep npm, detection and the service itself free of DWS credentials, including
// on Windows where environment variable names are case-insensitive.
func opencode2Env() []string {
	env := os.Environ()
	out := env[:0]
	for _, item := range env {
		key, _, _ := strings.Cut(item, "=")
		switch strings.ToUpper(key) {
		case "DWS_CLIENT_ID", "DWS_CLIENT_SECRET", "DWS_ACCESS_TOKEN", "DWS_TOKEN", "DWS_REFRESH_TOKEN", "DWS_ROBOT_CLIENT_ID", "DWS_ROBOT_CLIENT_SECRET", "DWS_DUMP_RAW",
			"OPENCODE_PASSWORD", "OPENCODE_SERVER_PASSWORD", "OPENCODE_DB", "OPENCODE_SERVER", "OPENCODE_DISABLE_AUTOUPDATE":
			continue
		}
		out = append(out, item)
	}
	return append(out, "DWS_DUMP_RAW=0", "OPENCODE_DISABLE_AUTOUPDATE=1")
}

// Windows npm shims are batch files. Launch the package's native executable
// directly so no cmd.exe quoting or detached child is involved.
func opencode2Executable(path string) string {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".cmd", ".bat", ".ps1":
		return filepath.Join(filepath.Dir(path), "node_modules", "@opencode", "cli", "bin", "opencode.exe")
	}
	return path
}

func isOpencode2(path string) bool {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, opencode2Executable(path), "--version")
	cmd.Env = opencode2Env()
	cmd.WaitDelay = time.Second
	raw, err := cmd.Output()
	return err == nil && opencode2Version.MatchString(strings.TrimSpace(string(raw)))
}

func opencode2Names(spec agentSpec) []string {
	prefix := opencode2Prefix()
	return []string{spec.bins[0], filepath.Join(prefix, "bin", "opencode2"), filepath.Join(prefix, "opencode2")}
}

// Detect and dry-run may only inspect paths. Never execute an untrusted
// --version here, or count a lone "opencode" as a verified v2 installation.
func previewAgentBinary(channel string, spec agentSpec) (string, bool) {
	if channel == "opencode2" {
		return locateBinary(opencode2Names(spec), nil)
	}
	path, found := locateBinary(spec.bins, spec.globs)
	if found && channel == "opencode" {
		// The official npm aliases can point at the very same executable.
		// Avoid selecting the v1 channel for this layout in Runner auto mode.
		if other, err := exec.LookPath("opencode2"); err == nil {
			one, err1 := os.Stat(opencode2Executable(path))
			two, err2 := os.Stat(opencode2Executable(other))
			if err1 == nil && err2 == nil && os.SameFile(one, two) {
				return "", false
			}
		}
	}
	return path, found
}

func locateAgentBinary(channel string, spec agentSpec) (string, bool) {
	if channel != "opencode2" {
		bin, ok := locateBinary(spec.bins, spec.globs)
		// Preserve v1 PATH resolution, including older unversioned launchers.
		// A confirmed v2 alias must never be handed to v1's serve --pure.
		return bin, ok && !(channel == "opencode" && isOpencode2(bin))
	}
	for _, name := range append(opencode2Names(spec), spec.bins[1]) {
		if bin, err := exec.LookPath(name); err == nil && isOpencode2(bin) {
			return opencode2Executable(bin), true
		}
	}
	return "", false
}
