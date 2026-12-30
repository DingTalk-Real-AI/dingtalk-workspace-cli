// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package unit

import (
	"os"
	"os/exec"
	"testing"
)

func TestCrossPlatformCoverageProductGrayMigrationScript(t *testing.T) {
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 is not installed")
	}
	if err := exec.Command(python, "-I", "-c", "import sys").Run(); err != nil {
		t.Skipf("python3 is not runnable: %v", err)
	}
	cmd := exec.Command(python, "-I", "test/scripts/product_gray_migration_test.py")
	cmd.Dir = "../.."
	cmd.Env = append(os.Environ(), "PYTHONDONTWRITEBYTECODE=1")
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("product-gray-migration script tests failed: %v\n%s", err, output)
	}
}
