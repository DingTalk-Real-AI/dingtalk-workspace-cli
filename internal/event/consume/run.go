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

package consume

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strings"
	"sync/atomic"
	"time"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/event/busctl"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/event/runtimecred"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/event/transport"
)

// Config holds everything Run needs. Built by the cobra command handler
// (P5) from flag values + strict resolver output.
type Config struct {
	// WorkDir is the bus working directory:
	// <ConfigDir>/events/<edition>/<source_kind>/<identity_hash>/
	WorkDir string
	// IPCEndpoint is the Unix socket path / Windows pipe name. Caller
	// computes from WorkDir on Unix, from edition+hash on Windows.
	IPCEndpoint string
	// ClientID is forwarded to busctl.Spawn so it can pass --client-id
	// when forking _bus.
	ClientID string
	// SpawnExtraArgs are forwarded to the hidden _bus process when consume.Run
	// needs to start a daemon. Used for source-mode options that must be
	// reproduced in the child process, including portal ticket mode and
	// personal_stream.
	SpawnExtraArgs []string

	// RuntimeToken is a host-supplied credential handed to a compatible bus
	// only after capability negotiation over owner-only local IPC. It is never
	// included in dry-run output, child argv, environment, or persisted state.
	RuntimeToken string `json:"-" yaml:"-"`

	// EventTypes / Filter / Compact are forwarded to the bus via Hello
	// for server-side pushdown filtering.
	EventTypes  []string
	Filter      string
	SubscribeID string
	Compact     bool

	// MaxEvents: stop after receiving this many events. 0 = no limit.
	MaxEvents int

	// EventKey is the single event key being consumed. Used only for the
	// AI-subprocess contract stderr lines (`[event] ready event_key=...`).
	// Empty → the key is omitted from the marker.
	EventKey string

	// Duration: wall-clock budget for the consume run. After this elapses,
	// Run returns nil (clean exit, exit code 0). Zero = no limit.
	//
	// Note: this is event-consume specific and intentionally NOT named
	// "Timeout" — global dws --timeout is HTTP request timeout (int
	// seconds) which would collide if reused. See plan §1 决策
	// "事件运行时长 flag 不复用全局 --timeout".
	Duration time.Duration

	// DryRun, when true, prints the resolved configuration to Stderr and
	// returns nil without dialing the bus. Used by the cobra layer to
	// preview configuration with `--dry-run` (plan §3.1).
	DryRun bool

	// Foreground hint, passed through to status output but otherwise has
	// no behavioural effect inside consume.Run — the cobra layer decides
	// whether to call this Run or to bus.Run directly when --foreground
	// is set.
	Foreground bool
	// Force, like Foreground, is informational at this layer. The cobra
	// layer enforces the "--force requires --foreground" rule before
	// calling Run.
	Force bool

	// --- Output / Sink config (P4) ---
	// Format controls the per-event output shape (ndjson/json/pretty/raw/
	// compact). The cobra layer maps --format string → Format via
	// NormalizeFormat; an empty Format here defaults to NDJSON inside
	// BuildPipeline.
	Format Format
	// Flatten records whether the caller explicitly selected a structured
	// business projection. Projector remains the executable behavior; this
	// field is surfaced in dry-run output so users can verify the final mode.
	Flatten bool
	// OutputDir, if non-empty, switches the fallback sink from stdout to
	// "file per event" under this directory.
	OutputDir string
	// Routes are pre-parsed --route specs. Empty = no routing.
	Routes []Route
	// Projector, when set, maps transport envelopes to the public value used
	// by all structured formats. Raw format always bypasses it.
	Projector Projector

	// ReadySubscribeID identifies the personal subscription in the stable
	// ready marker emitted after HelloAck. It is separate from SubscribeID
	// because debug raw mode deliberately clears the latter's local filter.
	ReadySubscribeID string

	// Stdin, when non-nil, is watched for EOF: closing stdin triggers a
	// graceful shutdown (reason: signal). This wires the AI-subprocess
	// contract — a parent closes stdin to stop the consumer. The cobra
	// layer passes os.Stdin; tests inject a controllable reader. nil →
	// stdin is not watched (backward-compatible default for callers that
	// do not opt in).
	//
	// Note: `< /dev/null` EOFs immediately and exits at once. To stay
	// resident feed a never-EOF stdin (`< <(tail -f /dev/null)`) or run
	// bounded (--max-events / --duration).
	Stdin io.Reader

	// Stdout sink; nil → os.Stdout. Injected for tests.
	Stdout io.Writer
	// Stderr sink for status lines (HelloAck info, bye reason); nil → os.Stderr.
	// Set to io.Discard when --quiet is in effect.
	Stderr io.Writer

	// Quiet suppresses stderr status writes (the HelloAck / bye banners).
	Quiet bool
}

var discoverBus = busctl.Discover

var (
	ErrRuntimeTokenUnsupported = errors.New("consume: event bus does not support secure runtime-token handoff")
	ErrRuntimeTokenUpdate      = errors.New("consume: event bus rejected runtime-token update")
)

// RuntimeTokenUnsupportedError is returned before the token is sent when the
// connected bus lacks the runtime_token_v1 capability.
type RuntimeTokenUnsupportedError struct {
	BusPID int
}

func (e *RuntimeTokenUnsupportedError) Error() string {
	return fmt.Sprintf("consume: running event bus (pid %d) does not support secure runtime-token handoff; let existing consumers exit, inspect with `dws event status --as user --format json`, preview cleanup with `dws event stop --as user --all --dry-run`, then confirm with `dws event stop --as user --all --yes` and retry", e.BusPID)
}

func (e *RuntimeTokenUnsupportedError) Unwrap() error { return ErrRuntimeTokenUnsupported }

// RuntimeTokenUpdateError reports a rejected credential CAS without carrying
// either the credential or peer-provided free-form error text.
type RuntimeTokenUpdateError struct {
	Code       string
	Generation uint64
}

func (e *RuntimeTokenUpdateError) Error() string {
	return fmt.Sprintf("consume: event bus rejected runtime-token update (code=%s, generation=%d)", e.Code, e.Generation)
}

func (e *RuntimeTokenUpdateError) Unwrap() error { return ErrRuntimeTokenUpdate }

// Run dials the bus (forking one if necessary), sends Hello, and writes
// each received Event frame as one NDJSON line to stdout. Blocks until
// ctx is cancelled, MaxEvents is reached, the bus sends Bye, or the
// stream is interrupted.
//
// Returns nil on graceful exits (ctx done, max-events reached, bye
// received, stdout pipe closed). Returns a non-nil error only for
// connection / protocol failures.
func Run(ctx context.Context, cfg Config) (result error) {
	if cfg.WorkDir == "" || cfg.IPCEndpoint == "" || cfg.ClientID == "" {
		return errors.New("consume: WorkDir, IPCEndpoint, and ClientID are required")
	}
	cfg.RuntimeToken = strings.TrimSpace(cfg.RuntimeToken)
	if cfg.Stdout == nil {
		cfg.Stdout = os.Stdout
	}
	if cfg.Stderr == nil {
		cfg.Stderr = os.Stderr
	}
	if cfg.Quiet {
		cfg.Stderr = io.Discard
	}
	if cfg.Format == "" {
		cfg.Format = FormatNDJSON
	}

	// --dry-run: print resolved config, return without dialing.
	if cfg.DryRun {
		PrintDryRun(cfg.Stderr, cfg)
		return nil
	}

	ctx, cancelRun := listenContext(ctx, cfg.Duration)
	defer cancelRun()
	exit := listenExit{started: time.Now()}
	defer exit.finish(ctx, cfg.Stderr, &result)

	pipeline, err := BuildPipeline(
		cfg.Format,
		cfg.OutputDir,
		cfg.Routes,
		cfg.Stdout,
		WithProjector(cfg.Projector),
		WithProjectionWarnings(cfg.Stderr),
	)
	if err != nil {
		return fmt.Errorf("consume: build pipeline: %w", err)
	}
	defer pipeline.Close()

	conn, err := discoverListener(ctx, cfg)
	if err != nil {
		return fmt.Errorf("consume: discover bus: %w", err)
	}
	defer conn.Close()

	handshakeError, stopHandshakeInterrupt := interruptOnCancel(ctx, conn)
	defer stopHandshakeInterrupt()

	w := transport.NewWriter(conn)
	r := transport.NewReader(conn)

	hello := transport.Hello{
		Type:        transport.FrameTypeHello,
		ConsumerPID: os.Getpid(),
		EventTypes:  cfg.EventTypes,
		Filter:      cfg.Filter,
		SubscribeID: cfg.SubscribeID,
		Compact:     cfg.Compact,
	}
	if cfg.RuntimeToken != "" {
		hello.CredentialMode = transport.CredentialModeRuntimeToken
	}
	if err := w.WriteJSON(hello); err != nil {
		return fmt.Errorf("consume: write hello: %w", handshakeError(err))
	}

	var ack transport.HelloAck
	if err := r.ReadJSON(&ack); err != nil {
		return fmt.Errorf("consume: read hello_ack: %w", handshakeError(err))
	}
	if ack.Type != transport.FrameTypeHelloAck {
		return fmt.Errorf("consume: unexpected first frame type %q", ack.Type)
	}
	if err := negotiateRuntimeToken(w, r, ack, cfg.RuntimeToken); err != nil {
		return handshakeError(err)
	}
	stopHandshakeInterrupt()
	defer closeOnCancel(ctx, conn)()
	if ctx.Err() != nil {
		return errStartupInterrupted
	}
	if !cfg.Quiet {
		// Contract: a fixed ready line on stderr BEFORE any stdout event.
		// Parents block on stderr until this appears, then read stdout.
		if cfg.EventKey != "" {
			fmt.Fprintf(cfg.Stderr, "[event] ready event_key=%s bus_pid=%d", cfg.EventKey, ack.BusPID)
			if cfg.ReadySubscribeID != "" {
				fmt.Fprintf(cfg.Stderr, " subscribe_id=%s", cfg.ReadySubscribeID)
			}
			fmt.Fprintln(cfg.Stderr)
		} else {
			fmt.Fprintf(cfg.Stderr, "[event] ready bus_pid=%d\n", ack.BusPID)
		}
		// Secondary diagnostic line (source/state/idle); not part of the
		// ready contract.
		fmt.Fprintf(cfg.Stderr, "[event] bus source=%s state=%s idle_timeout=%ds\n",
			ack.StateSource, ack.SourceState, ack.IdleTimeoutSecs)
		writeTransportState(cfg.Stderr, ack.SourceState, ack.StateSource, ack.SourceObserved, 0)
	}

	// Watch stdin for EOF → graceful shutdown (AI-subprocess contract).
	// The cobra layer only sets Stdin when the watcher should arm (a
	// pipe-style, unbounded run); tests inject it directly.
	if cfg.Stdin != nil {
		go watchStdinEOF(ctx, cfg.Stdin, cfg.Stderr, cancelRun)
	}

	for {
		raw, err := r.Read()
		if err != nil {
			if errors.Is(err, io.EOF) {
				exit.reason = "bus_shutdown" // peer closed cleanly
				return nil
			}
			if isCtxCancelled(ctx) {
				exit.reason = cancelReason(ctx)
				return nil
			}
			return fmt.Errorf("consume: read frame: %w", err)
		}
		typ, err := transport.PeekType(raw)
		if err != nil {
			// Malformed frame; skip and continue.
			continue
		}
		switch typ {
		case transport.FrameTypeEvent:
			var ev transport.Event
			if err := json.Unmarshal(raw, &ev); err != nil {
				continue
			}
			if err := pipeline.Deliver(ev); err != nil {
				if errors.Is(err, ErrPipeClosed) {
					// Downstream stdout consumer closed; exit cleanly.
					_ = w.WriteJSON(transport.Bye{
						Type:   transport.FrameTypeBye,
						Reason: "client_done",
					})
					exit.reason = "signal"
					return nil
				}
				return fmt.Errorf("consume: deliver event: %w", err)
			}
			exit.received++
			if cfg.MaxEvents > 0 && exit.received >= cfg.MaxEvents {
				_ = w.WriteJSON(transport.Bye{
					Type:   transport.FrameTypeBye,
					Reason: "client_done",
				})
				exit.reason = "limit"
				return nil
			}
		case transport.FrameTypeBye:
			var bye transport.Bye
			_ = json.Unmarshal(raw, &bye)
			if bye.Reason == transport.ByeReasonRuntimeTokenRejected {
				return fmt.Errorf("consume: %w", runtimecred.ErrRuntimeTokenRejected)
			}
			if !cfg.Quiet {
				fmt.Fprintf(cfg.Stderr, "[event] bus closing: %s\n", bye.Reason)
			}
			exit.reason = "bus_shutdown"
			return nil
		case transport.FrameTypeSourceState:
			if !cfg.Quiet {
				var s transport.SourceState
				_ = json.Unmarshal(raw, &s)
				fmt.Fprintf(cfg.Stderr, "source state: %s (source=%s, attempt=%d)\n", s.State, s.StateSource, s.Attempt)
				writeTransportState(cfg.Stderr, s.State, s.StateSource, s.Observed, s.Attempt)
			}
		case transport.FrameTypeHeartbeat:
			// silent
		default:
			// future frame types: ignored for forward compat
		}
	}
}

// IPC ready 和上游连接状态分开输出；旧总线未提供观测标记时保持未知。
func writeTransportState(w io.Writer, state, source string, observed bool, attempts int) {
	b, _ := json.Marshal(transport.StatusSource{State: state, Source: source, Observed: observed, ReconnectCount: attempts})
	fmt.Fprintf(w, "[event] transport %s\n", b)
}

func negotiateRuntimeToken(w *transport.Writer, r *transport.Reader, ack transport.HelloAck, token string) error {
	if token == "" {
		return nil
	}
	if ack.TerminalReason == transport.ByeReasonRuntimeTokenRejected {
		return fmt.Errorf("consume: %w", runtimecred.ErrRuntimeTokenRejected)
	}
	if !hasCapability(ack.Capabilities, transport.CapabilityRuntimeTokenV1) {
		return &RuntimeTokenUnsupportedError{BusPID: ack.BusPID}
	}
	if err := w.WriteJSON(transport.CredentialUpdate{
		Type:               transport.FrameTypeCredentialUpdate,
		ExpectedGeneration: ack.CredentialGeneration,
		Token:              token,
	}); err != nil {
		return fmt.Errorf("consume: write runtime credential update: %w", err)
	}
	var updateAck transport.CredentialUpdateAck
	if err := r.ReadJSON(&updateAck); err != nil {
		return fmt.Errorf("consume: read runtime credential update ack: %w", err)
	}
	if updateAck.Type != transport.FrameTypeCredentialUpdateAck {
		return errors.New("consume: unexpected runtime credential response frame")
	}
	if !updateAck.Accepted {
		code := safeCredentialErrorCode(updateAck.ErrorCode)
		if code == transport.CredentialErrorRuntimeRejected {
			return fmt.Errorf("consume: %w", runtimecred.ErrRuntimeTokenRejected)
		}
		return &RuntimeTokenUpdateError{Code: code, Generation: updateAck.CredentialGeneration}
	}
	return nil
}

func safeCredentialErrorCode(code string) string {
	switch code {
	case transport.CredentialErrorGenerationConflict,
		transport.CredentialErrorInvalid,
		transport.CredentialErrorRegistration,
		transport.CredentialErrorRuntimeRejected,
		transport.CredentialErrorInternal:
		return code
	default:
		return transport.CredentialErrorInternal
	}
}

func hasCapability(capabilities []string, want string) bool {
	for _, capability := range capabilities {
		if capability == want {
			return true
		}
	}
	return false
}

// A listener owns its duration deadline. Parent deadlines and cancellation use
// the existing signal exit, including when they interrupt a startup operation.
var errDurationElapsed = errors.New("consume duration elapsed")
var errStartupInterrupted = errors.New("consume startup interrupted")

func listenContext(parent context.Context, duration time.Duration) (context.Context, context.CancelFunc) {
	if duration > 0 {
		return context.WithTimeoutCause(parent, duration, errDurationElapsed)
	}
	return context.WithCancel(parent)
}

func cancelReason(ctx context.Context) string {
	if context.Cause(ctx) == errDurationElapsed {
		return "timeout"
	}
	return "signal"
}

type listenExit struct {
	started  time.Time
	received int
	reason   string
}

func (e *listenExit) finish(ctx context.Context, stderr io.Writer, result *error) {
	if errors.Is(*result, errStartupInterrupted) {
		e.reason = cancelReason(ctx)
		*result = nil
	}
	if e.reason != "" {
		fmt.Fprintf(stderr, "[event] exited — received %d event(s) in %s (reason: %s)\n",
			e.received, time.Since(e.started).Round(time.Millisecond), e.reason)
	}
}

func discoverListener(ctx context.Context, cfg Config) (net.Conn, error) {
	conn, err := discoverBus(busctl.DiscoverConfig{
		Context:        ctx,
		WorkDir:        cfg.WorkDir,
		IPCEndpoint:    cfg.IPCEndpoint,
		ClientID:       cfg.ClientID,
		SpawnExtraArgs: cfg.SpawnExtraArgs,
	})
	if err != nil && err == ctx.Err() {
		return nil, errStartupInterrupted
	}
	return conn, err
}

// IPC connections have no other read/write deadlines. Interrupt blocked I/O
// with a local deadline so peer EOF, rejected credentials and invalid frames
// keep their original errors even when cancellation races with the handshake.
// The caller still closes each connection on return.
func interruptOnCancel(ctx context.Context, conn net.Conn) (classify func(error) error, stop func() bool) {
	var interrupted atomic.Bool
	stop = context.AfterFunc(ctx, func() {
		interrupted.Store(true)
		_ = conn.SetDeadline(time.Now())
	})
	return func(err error) error {
		var timeout net.Error
		if interrupted.Load() && errors.As(err, &timeout) && timeout.Timeout() {
			return errStartupInterrupted
		}
		return err
	}, stop
}

// Free the bus connection even if delivery is blocked writing to stdout.
func closeOnCancel(ctx context.Context, conn net.Conn) func() bool {
	return context.AfterFunc(ctx, func() { _ = conn.Close() })
}

func isCtxCancelled(ctx context.Context) bool {
	select {
	case <-ctx.Done():
		return true
	default:
		return false
	}
}

// watchStdinEOF reads and discards stdin until EOF (or any read error),
// then prints a self-explaining diagnostic and calls onEOF to trigger a
// graceful shutdown. This implements the AI-subprocess contract: a parent
// closes the child's stdin to stop it. It returns early if ctx is
// cancelled first (the run ended for another reason), so it does not fire
// a spurious shutdown. errOut is io.Discard under --quiet.
func watchStdinEOF(ctx context.Context, r io.Reader, errOut io.Writer, onEOF func()) {
	buf := make([]byte, 512)
	for {
		if _, err := r.Read(buf); err != nil {
			select {
			case <-ctx.Done():
				// Run already ending; do not attribute this to stdin.
			default:
				fmt.Fprintln(errOut, "[event] stdin closed — shutting down. "+
					"consume treats stdin EOF as an exit signal (wired for AI subprocess callers). "+
					"To keep running: pass --max-events/--duration for a bounded run, "+
					"keep stdin open (`< <(tail -f /dev/null)` in a script), "+
					"or stop via SIGTERM instead of closing stdin.")
				onEOF()
			}
			return
		}
		// Discard any data and keep reading until EOF.
		select {
		case <-ctx.Done():
			return
		default:
		}
	}
}
