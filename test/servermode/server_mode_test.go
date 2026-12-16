package servermode_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
)

// Exercise the shipped Stage 2 entry point with the production build pipeline,
// including its platform runtime payload. Handler concurrency is separately
// race-instrumented by internal/server's thousand-request suite.
func TestBinaryContractSuitesAndLocalPresets(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("UDS acceptance requires Unix; Windows compilation is checked separately")
	}
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	build := exec.Command("make", "build")
	build.Dir = root
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("production build: %v\n%s", err, out)
	}
	cmd := exec.Command(filepath.Join(root, "scripts/acceptance/verify-server-mode.sh"))
	cmd.Dir = root
	cmd.Env = append(os.Environ(), "DWS_ACCEPTANCE_BINARY="+filepath.Join(root, "dws"))
	out, err := cmd.CombinedOutput()
	t.Logf("%s", out)
	if err != nil {
		t.Fatal(err)
	}
}
