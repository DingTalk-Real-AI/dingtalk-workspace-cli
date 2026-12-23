// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package busctl

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"
)

var busctlReadFull = io.ReadFull

// ReadyFDEnv is the env var the spawned `event _bus` child inspects to find
// the ready-pipe write end. The parent passes the FD number; child opens it
// via os.NewFile(fd, "ready") and writes 'R' on success or 'E' on failure.
// 3 is the first FD slot beyond stdio in cmd.ExtraFiles.
const ReadyFDEnv = "DWS_EVENT_BUS_READY_FD"

// ReadyTimeout caps how long Spawn waits for the child to signal readiness.
// 10s is generous — bus startup is local-only work (file I/O + socket bind),
// so 1s would normally suffice; the extra headroom covers cold-start
// keychain prompts and slow CI machines.
var ReadyTimeout = 10 * time.Second

var (
	spawnExecutable = os.Executable
	spawnPipe       = os.Pipe
)

// ErrSpawnFailed is returned when the child reports startup failure through
// the Unix ready pipe or exits before binding the Windows named pipe.
var ErrSpawnFailed = errors.New("busctl: bus child reported startup failure")

// ErrSpawnTimeout is returned when ReadyTimeout elapses without any signal.
var ErrSpawnTimeout = errors.New("busctl: bus child did not signal readiness within deadline")

// SpawnConfig describes one spawn attempt.
type SpawnConfig struct {
	// Context limits waiting for readiness, without owning the detached child.
	Context context.Context

	// ExecPath is the dws binary to exec. Default os.Executable().
	ExecPath string

	// ClientID is passed as `--client-id` to `dws event _bus`. Required.
	ClientID string

	// IPCEndpoint is the bus endpoint the child binds. Windows uses the
	// existing named pipe as its readiness handshake because os/exec does not
	// support ExtraFiles there. Unix keeps the inherited ready-pipe protocol.
	IPCEndpoint string

	// ExtraArgs are appended after `--client-id`. Empty for normal use; tests
	// pass `--extra-flag-for-test` etc.
	ExtraArgs []string

	// Env to pass to the child. Defaults to os.Environ(). Unix appends the
	// ReadyFDEnv entry automatically; Windows supplies a startup deadline.
	Env []string
}

func callerContext(ctx context.Context) context.Context {
	if ctx == nil {
		return context.Background()
	}
	return ctx
}

// waitReady reads the child's ready signal within ReadyTimeout. The first
// byte is 'R' (ready) or 'E' (error); on 'E' the child may write its real
// error text after the byte and close the pipe, which we surface so the
// caller sees WHY the bus failed to start (instead of an opaque
// ErrSpawnFailed). pr is closed by the caller on return.
func waitReady(ctx context.Context, pr *os.File) error {
	type result struct {
		b   byte
		msg string
		err error
	}
	done := make(chan result, 1)
	go func() {
		buf := make([]byte, 1)
		n, err := busctlReadFull(pr, buf)
		if err != nil {
			done <- result{err: err}
			return
		}
		if n != 1 {
			done <- result{err: io.ErrUnexpectedEOF}
			return
		}
		if buf[0] == 'E' {
			// Failure: read the trailing error text (bounded), which the
			// child writes right after 'E' before closing.
			rest, _ := io.ReadAll(io.LimitReader(pr, 4096))
			done <- result{b: 'E', msg: strings.TrimSpace(string(rest))}
			return
		}
		done <- result{b: buf[0]}
	}()
	select {
	case res := <-done:
		if res.err != nil {
			if errors.Is(res.err, io.EOF) || errors.Is(res.err, io.ErrUnexpectedEOF) {
				return ErrSpawnFailed // child closed pipe without writing
			}
			return fmt.Errorf("busctl: read ready pipe: %w", res.err)
		}
		switch res.b {
		case 'R':
			return nil
		case 'E':
			if res.msg != "" {
				return fmt.Errorf("%w: %s", ErrSpawnFailed, res.msg)
			}
			return ErrSpawnFailed
		default:
			return fmt.Errorf("busctl: unexpected ready byte %q", res.b)
		}
	case <-time.After(ReadyTimeout):
		return ErrSpawnTimeout
	case <-ctx.Done():
		return ctx.Err()
	}
}

// ReadyFDFromEnv returns the inherited ready pipe (or nil if not set). The
// `event _bus` command handler calls this at startup, passes the returned
// *os.File to bus.Run as Config.ReadyPipe, and the bus signals readiness
// through it.
func ReadyFDFromEnv() *os.File {
	v := os.Getenv(ReadyFDEnv)
	if v == "" {
		return nil
	}
	fd, err := strconv.Atoi(v)
	if err != nil || fd < 3 {
		return nil
	}
	return os.NewFile(uintptr(fd), "dws-bus-ready")
}
