package app

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"testing/iotest"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/localio"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/testseam"
)

func TestCrossPlatformCoverageContextMemoryReportsFilesystemFailures(t *testing.T) {
	failure := errors.New("fixture filesystem unavailable")
	t.Run("resolve configuration path", func(t *testing.T) {
		testseam.Swap(t, &contextMemoryAbs, func(string) (string, error) { return "", failure })
		_, err := initializeContextMemory("relative", false, false)
		requireContextReason(t, err, "context_init_io_failed")
		if !errors.Is(err, failure) {
			t.Fatalf("lost absolute path error: %v", err)
		}
	})
	t.Run("inspect memory directory", func(t *testing.T) {
		config := t.TempDir()
		dir := filepath.Join(config, "invalid\x00")
		testseam.Swap(t, &contextMemoryAbs, func(string) (string, error) { return dir, nil })
		_, err := initializeContextMemory(config, true, false)
		requireContextReason(t, err, "context_init_io_failed")
		var lookup *os.PathError
		if !errors.As(err, &lookup) || lookup.Path != dir {
			t.Fatalf("lost directory lookup error: %v", err)
		}
	})
	t.Run("create memory directory", func(t *testing.T) {
		dir := t.TempDir()
		testseam.Swap(t, &contextMemoryMkdirAll, func(path string, mode fs.FileMode) error {
			if path != filepath.Join(dir, "context") || mode != 0o700 {
				t.Fatalf("wrong destination or permissions: %s %v", path, mode)
			}
			return failure
		})
		_, err := initializeContextMemory(dir, false, false)
		requireContextReason(t, err, "context_init_io_failed")
		if !errors.Is(err, failure) {
			t.Fatalf("lost directory creation error: %v", err)
		}
	})
	for _, readFails := range []bool{false, true} {
		name := "open existing memory"
		if readFails {
			name = "read existing memory"
		}
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "MEMORY.md")
			if err := os.WriteFile(path, []byte("existing memory"), 0o600); err != nil {
				t.Fatal(err)
			}
			testseam.Swap(t, &contextMemoryOpen, func(got string) (io.ReadCloser, error) {
				if got != path {
					t.Fatalf("opened unexpected path: %q", got)
				}
				if readFails {
					return io.NopCloser(iotest.ErrReader(failure)), nil
				}
				return nil, failure
			})
			state, err := ensureContextMemoryFile(dir, "MEMORY.md", "overwrite attempt", true, false)
			requireContextReason(t, err, "context_init_io_failed")
			data, readErr := os.ReadFile(path)
			if !errors.Is(err, failure) || state.Status == "created" || readErr != nil || string(data) != "existing memory" {
				t.Fatalf("existing memory did not survive the disk error: %+v, %v, %q, %v", state, err, data, readErr)
			}
		})
	}
}

func TestCrossPlatformCoverageContextMemoryPreservesCompetingWriter(t *testing.T) {
	const name = "MEMORY.md"
	dir := t.TempDir()
	path := filepath.Join(dir, name)
	testseam.Swap(t, &contextMemoryPublish, func(_ []byte, opts localio.PublishBytesOptions) (localio.DownloadResult, error) {
		if opts.BaseDir != dir || opts.Output != name {
			t.Fatalf("unexpected output destination: %+v", opts)
		}
		if _, err := localio.PublishBytes([]byte("other invocation"), opts); err != nil {
			t.Fatal(err)
		}
		return localio.DownloadResult{}, fs.ErrExist
	})
	got, err := ensureContextMemoryFile(dir, name, "our invocation", true, false)
	data, readErr := os.ReadFile(path)
	if err != nil || got.Status != "existing" || got.Path != path || readErr != nil || string(data) != "other invocation" {
		t.Fatalf("competing writer did not win without data loss: %+v, %v, %q, %v", got, err, data, readErr)
	}
}
