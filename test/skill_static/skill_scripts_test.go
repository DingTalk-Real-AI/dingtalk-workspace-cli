// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package skill_static_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
)

func TestCrossPlatformCoverageSkillScripts(t *testing.T) {
	for _, file := range []string{
		"test_format_timestamp.py",
		"test_minutes_scripts.py",
		"test_skill_context_budget.py",
		"test_skill_inventory.py",
	} {
		t.Run(file, func(t *testing.T) {
			cmd := exec.Command("python3", "-B", filepath.Join("test", "skill_scripts", file), "-v")
			cmd.Dir = "../.."
			cmd.Env = append(os.Environ(), "PYTHONUTF8=1", "GOROOT="+runtime.GOROOT())
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("%s: %v\n%s", file, err, out)
			}
			t.Logf("%s", out)
		})
	}
}
