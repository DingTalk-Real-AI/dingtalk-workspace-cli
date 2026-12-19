//go:build unix

package app

import (
	"os"

	"golang.org/x/sys/unix"
)

func openContextInput(path string) (*os.File, error) {
	// Opening a FIFO must not wait for a writer. Callers check the opened
	// descriptor is a regular file before reading.
	return os.OpenFile(path, os.O_RDONLY|unix.O_NONBLOCK, 0)
}
