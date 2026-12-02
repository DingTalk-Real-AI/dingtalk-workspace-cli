package main

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// CI uses a short duration; the release receipt requires the separate 10m run.
func TestQuickSoak(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("FD acceptance requires Unix")
	}
	output := filepath.Join(t.TempDir(), "receipt.json")
	if err := run([]string{"--compare=false", "--enforce=false", "--count=32", "--soak=200ms", "--qps=100", "--output", output}, io.Discard); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(output)
	if err != nil {
		t.Fatal(err)
	}
	var receipt struct {
		Soak struct {
			Errors         int       `json:"errors"`
			GoroutineDelta int       `json:"goroutine_delta"`
			After          resources `json:"after"`
		}
	}
	if err := json.Unmarshal(data, &receipt); err != nil {
		t.Fatal(err)
	}
	if receipt.Soak.Errors != 0 || receipt.Soak.GoroutineDelta > 5 || receipt.Soak.After.FD < 0 {
		t.Fatal(string(data))
	}
}
