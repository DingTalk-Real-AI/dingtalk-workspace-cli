//go:build darwin || linux

package app

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func TestCrossPlatformCoverageContextRejectsFIFOWithoutWriter(t *testing.T) {
	for _, test := range []struct {
		name string
		read func(string) error
		want string
	}{
		{"source manifest", func(path string) error { _, err := contextReadSources(path); return err }, "来源清单必须"},
		{"upload", func(path string) error {
			_, err := (&contextRuntime{}).uploadContextFile(context.Background(), map[string]any{"file": path})
			return err
		}, "仅支持非空普通文件"},
		{"recommendations", func(path string) error { _, err := contextReadRecommendations(path); return err }, "必须是普通文件"},
	} {
		t.Run(test.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "input")
			if err := unix.Mkfifo(path, 0600); err != nil {
				t.Fatal(err)
			}
			result := make(chan error, 1)
			go func() { result <- test.read(path) }()
			select {
			case err := <-result:
				if err == nil || !strings.Contains(err.Error(), test.want) {
					t.Fatalf("read FIFO: got %v, want validation error containing %q", err, test.want)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("opening a FIFO with no writer blocked")
			}
		})
	}
}
