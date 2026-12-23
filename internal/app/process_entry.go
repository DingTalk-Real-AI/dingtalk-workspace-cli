package app

import "os"

// This is the only argv adapter for the legacy process frontend. The request
// engine never calls it and never modifies the returned process-owned slice.
func processArgvSnapshot() []string { return append([]string(nil), os.Args[1:]...) }

// Kept as the legacy process lifecycle seam. Normalization now operates on a
// local argv copy, so there is no process state to restore.
func normalizeProcessProfileArgs() func() { return func() {} }
