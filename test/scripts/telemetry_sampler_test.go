package scripts_test

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestTelemetrySamplerHonorsDoNotTrackBeforeOpeningCLI(t *testing.T) {
	shell, err := lookPowerShellForScriptsOptional()
	if err != nil {
		t.Skip(err)
	}
	script, err := filepath.Abs(filepath.Join("..", "..", "scripts", "dev", "measure-windows-telemetry-startup.ps1"))
	if err != nil {
		t.Fatal(err)
	}
	for _, value := range []string{"1", "0", "  no tracking  ", "", " \t\u00a0"} {
		t.Run(value, func(t *testing.T) {
			t.Setenv("DO_NOT_TRACK", value)
			// A missing executable lets us check both branches without sending telemetry.
			const missing = "missing-sampler-target.exe"
			cmd := exec.Command(shell, "-NoProfile", "-NonInteractive", "-File", script, "-Exe", missing)
			cmd.Dir = t.TempDir()
			output, err := cmd.CombinedOutput()
			if err == nil {
				t.Fatal("sampler unexpectedly succeeded")
			}
			message := string(output)
			if strings.TrimSpace(value) != "" {
				if !strings.Contains(message, "DO_NOT_TRACK is set") || strings.Contains(message, missing) {
					t.Fatalf("expected opt-out before executable lookup: %s", message)
				}
			} else if !strings.Contains(message, missing) {
				t.Fatalf("expected executable lookup with blank opt-out: %s", message)
			}
		})
	}
}
