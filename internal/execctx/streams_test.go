package execctx

import (
	"bytes"
	"context"
	"io"
	"testing"
)

func TestServerErrorWriterCannotFallBack(t *testing.T) {
	ctx := With(context.Background(), &Context{Mode: ModeServer})
	if ErrorWriter(ctx) != io.Discard {
		t.Fatal("server stderr fallback")
	}
	var out bytes.Buffer
	ctx = With(ctx, &Context{Mode: ModeServer, IO: IOStreams{Err: &out}})
	io.WriteString(ErrorWriter(ctx), "scoped")
	if out.String() != "scoped" {
		t.Fatal(out.String())
	}
}
