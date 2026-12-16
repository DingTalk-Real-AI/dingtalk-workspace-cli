package app

import "os"

func openContextInput(path string) (*os.File, error) {
	// Opening an existing Windows named pipe connects or fails without waiting
	// for a server instance. Callers reject pipe and device handles via Stat
	// before any read can block.
	return os.Open(path)
}
