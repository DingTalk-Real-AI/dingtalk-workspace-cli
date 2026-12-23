//go:build windows

package transport

import (
	"context"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	winio "github.com/Microsoft/go-winio"
)

func TestCrossPlatformCoverageBusyNamedPipeDeadlines(t *testing.T) {
	name := fmt.Sprintf(`\\.\pipe\dws-busy-%d-%d`, os.Getpid(), time.Now().UnixNano())
	listener, err := Listen(name)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	// Without an Accept, the pipe has no instance available to clients.
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, err := DialContext(ctx, name); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("caller deadline: %v", err)
	}
	if _, err := Dial(name); !errors.Is(err, winio.ErrTimeout) {
		t.Fatalf("default IPC timeout: %v", err)
	}
}
