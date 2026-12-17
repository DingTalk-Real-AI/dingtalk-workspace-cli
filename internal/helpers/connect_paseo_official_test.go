// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package helpers

import (
	"encoding/json"
	"os"
	"testing"
)

// Read-only, even when the developer has an active desktop session.
func TestPaseoOfficialCLI(t *testing.T) {
	bin := os.Getenv("DWS_PASEO_TEST_BIN")
	if bin == "" {
		t.Skip("set DWS_PASEO_TEST_BIN to verify the installed CLI")
	}
	t.Setenv("PASEO_HOME", t.TempDir())
	f := paseoForwarder{bin: bin}
	out, err := f.command(t.Context(), "status", "--json").Output()
	var status struct{ ConnectedDaemon string }
	if err != nil || json.Unmarshal(out, &status) != nil || status.ConnectedDaemon == "" {
		t.Fatalf("invalid isolated Paseo status: %v", err)
	}
}
