package execctx

import (
	"context"
	"io"
	"os"
)

// ErrorWriter never falls back to process streams for an injected server scope.
func ErrorWriter(ctx context.Context) io.Writer {
	if ec, ok := From(ctx); ok {
		if ec.IO.Err != nil {
			return ec.IO.Err
		}
		if ec.Mode == ModeServer {
			return io.Discard
		}
	}
	return os.Stderr
}
