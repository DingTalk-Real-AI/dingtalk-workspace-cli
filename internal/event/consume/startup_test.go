package consume

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/event/busctl"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/event/transport"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/testseam"
)

// Fake time advances only after all goroutines are blocked. Each case must
// reach its intended startup stage before the duration can interrupt it.
func TestCrossPlatformCoverageConsumeStartupDeadline(t *testing.T) {
	for _, stage := range []string{"discover", "hello", "ack", "credential", "second-ack"} {
		t.Run(stage, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var stderr bytes.Buffer
				cfg := manyTestConfig(io.Discard, &stderr)
				cfg.Duration = time.Second
				if stage == "credential" {
					cfg.RuntimeToken = "test"
				}
				var peers []net.Conn
				var firstAck, waiting bool
				testseam.Swap(t, &discoverBus, func(discovery busctl.DiscoverConfig) (net.Conn, error) {
					if stage == "discover" {
						waiting = true
						<-discovery.Context.Done()
						return nil, discovery.Context.Err()
					}
					local, peer := net.Pipe()
					peers = append(peers, peer)
					if stage == "hello" {
						waiting = true
						return local, nil
					}
					first := len(peers) == 1
					go func() {
						r, w := transport.NewReader(peer), transport.NewWriter(peer)
						var hello transport.Hello
						if err := r.ReadJSON(&hello); err != nil {
							t.Error(err)
							return
						}
						if stage == "ack" || stage == "second-ack" && !first {
							waiting = true
							return
						}
						ack := transport.HelloAck{Type: transport.FrameTypeHelloAck, BusPID: 1,
							Capabilities: []string{transport.CapabilityRuntimeTokenV1}}
						if err := w.WriteJSON(ack); err != nil {
							t.Error(err)
							return
						}
						firstAck = true
						if stage == "credential" {
							var update transport.CredentialUpdate
							if err := r.ReadJSON(&update); err != nil {
								t.Error(err)
								return
							}
							waiting = true
						}
					}()
					return local, nil
				})
				var err error
				if stage == "second-ack" {
					err = RunMany(context.Background(), cfg, manyTestSpecs())
				} else {
					err = Run(context.Background(), cfg)
				}
				synctest.Wait()
				if err != nil || !waiting || (stage == "second-ack" && !firstAck) ||
					strings.Contains(stderr.String(), "[event] ready") || !strings.Contains(stderr.String(), "reason: timeout") {
					t.Fatalf("stage %s: waiting=%t firstAck=%t err=%v stderr=%q", stage, waiting, firstAck, err, stderr.String())
				}
				for i, peer := range peers {
					if _, err := peer.Read(make([]byte, 1)); !errors.Is(err, io.EOF) {
						t.Errorf("peer %d still connected: %v", i, err)
					}
					_ = peer.Close()
				}
			})
		})
	}
}

func TestCrossPlatformCoverageSingleStdinClosesReadyConnection(t *testing.T) {
	bus := newManyFakeBus(9, nil)
	installManyDiscover(t, bus)
	var stderr synchronizedBuffer
	cfg := manyTestConfig(io.Discard, &stderr)
	cfg.Stdin = strings.NewReader("")
	if err := Run(context.Background(), cfg); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(stderr.String(), "[event] ready") || !strings.Contains(stderr.String(), "reason: signal") {
		t.Fatalf("expected ready and then signal: %s", stderr.String())
	}
}

type blockedEventOutput struct {
	started chan struct{}
	release chan struct{}
}

func (w blockedEventOutput) Write(p []byte) (int, error) {
	close(w.started)
	<-w.release
	return len(p), nil
}

func TestCrossPlatformCoverageCancellationClosesIPCWhileStdoutIsBlocked(t *testing.T) {
	for _, tc := range []struct {
		name  string
		count int
	}{
		{name: "single", count: 1},
		{name: "multiple", count: 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				output := blockedEventOutput{started: make(chan struct{}), release: make(chan struct{})}
				defer close(output.release)
				cfg := manyTestConfig(output, io.Discard)
				peers := make([]net.Conn, tc.count)
				clients := make([]net.Conn, tc.count)
				for i := range peers {
					clients[i], peers[i] = net.Pipe()
					defer clients[i].Close()
					defer peers[i].Close()
				}
				remaining := clients
				testseam.Swap(t, &discoverBus, func(busctl.DiscoverConfig) (net.Conn, error) {
					client := remaining[0]
					remaining = remaining[1:]
					return client, nil
				})
				done := make(chan error, 1)
				go func() {
					if tc.count == 1 {
						done <- Run(ctx, cfg)
						return
					}
					done <- RunMany(ctx, cfg, manyTestSpecs())
				}()

				for _, peer := range peers {
					r, w := transport.NewReader(peer), transport.NewWriter(peer)
					var hello transport.Hello
					if err := r.ReadJSON(&hello); err != nil {
						t.Fatal(err)
					}
					if err := w.WriteJSON(transport.HelloAck{Type: transport.FrameTypeHelloAck, BusPID: 1}); err != nil {
						t.Fatal(err)
					}
				}
				event := transport.Event{Type: transport.FrameTypeEvent, EventID: "blocked", EventType: "event-a", Data: "{}"}
				if err := transport.NewWriter(peers[0]).WriteJSON(event); err != nil {
					t.Fatal(err)
				}
				<-output.started
				for _, peer := range peers {
					if err := peer.SetReadDeadline(time.Now().Add(time.Second)); err != nil {
						t.Fatal(err)
					}
				}
				cancel()
				for i, peer := range peers {
					if _, err := peer.Read(make([]byte, 1)); !errors.Is(err, io.EOF) {
						t.Errorf("peer %d did not see IPC close while stdout was blocked: %v", i, err)
					}
				}
				select {
				case err := <-done:
					t.Errorf("listener returned while stdout was blocked: %v", err)
				default:
				}
			})
		})
	}
}

// A complete ack can already be buffered when cancellation arrives. It must
// not announce readiness, and an invalid response must still surface.
func TestCrossPlatformCoverageCancelWithBufferedAck(t *testing.T) {
	for _, one := range []bool{true, false} {
		for _, invalid := range []bool{true, false} {
			ctx, cancel := context.WithCancel(context.Background())
			var stderr bytes.Buffer
			cfg := manyTestConfig(io.Discard, &stderr)
			count := 0
			testseam.Swap(t, &discoverBus, func(busctl.DiscoverConfig) (net.Conn, error) {
				count++
				ack := transport.HelloAck{Type: transport.FrameTypeHelloAck, BusPID: 1}
				if one || count == 2 {
					cancel()
					if invalid {
						ack.Type = transport.FrameTypeHeartbeat
					}
				}
				return &faultConn{readData: append(mustJSONFrame(t, ack), '\n')}, nil
			})
			var err error
			if one {
				err = Run(ctx, cfg)
			} else {
				err = RunMany(ctx, cfg, manyTestSpecs())
			}
			cancel()
			if strings.Contains(stderr.String(), "[event] ready") {
				t.Fatalf("cancelled consumer became ready: %s", &stderr)
			}
			if invalid {
				if err == nil || !strings.Contains(err.Error(), "unexpected first frame") {
					t.Fatalf("invalid ack lost on cancellation: %v", err)
				}
			} else if err != nil || !strings.Contains(stderr.String(), "reason: signal") {
				t.Fatalf("err=%v stderr=%q", err, stderr.String())
			}
		}
	}
}

func TestCrossPlatformCoverageConsumeStartupSignalAndFailures(t *testing.T) {
	for _, tc := range []struct{ name, wantErr string }{
		{"signal", ""}, {"eof", "EOF"}, {"protocol", "unexpected first frame"},
		{"credential", "runtime"}, {"bus-timeout", busctl.ErrSpawnTimeout.Error()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			var stderr bytes.Buffer
			cfg := manyTestConfig(io.Discard, &stderr)
			cfg.Duration = time.Minute
			if tc.name == "credential" {
				cfg.RuntimeToken = "test"
			}
			testseam.Swap(t, &discoverBus, func(busctl.DiscoverConfig) (net.Conn, error) {
				if tc.name == "bus-timeout" {
					cancel()
					return nil, busctl.ErrSpawnTimeout
				}
				local, peer := net.Pipe()
				go func() {
					defer peer.Close()
					var hello transport.Hello
					if err := transport.NewReader(peer).ReadJSON(&hello); err != nil {
						return
					}
					switch tc.name {
					case "signal":
						cancel()
						_, _ = peer.Read(make([]byte, 1))
					case "protocol":
						_ = transport.NewWriter(peer).WriteJSON(transport.HelloAck{Type: transport.FrameTypeHeartbeat})
					case "credential":
						_ = transport.NewWriter(peer).WriteJSON(transport.HelloAck{
							Type: transport.FrameTypeHelloAck, TerminalReason: transport.ByeReasonRuntimeTokenRejected})
					}
				}()
				return local, nil
			})
			err := Run(ctx, cfg)
			if tc.wantErr == "" {
				if err != nil || !strings.Contains(stderr.String(), "reason: signal") {
					t.Fatalf("signal: err=%v stderr=%q", err, stderr.String())
				}
			} else if err == nil || !strings.Contains(err.Error(), tc.wantErr) || strings.Contains(stderr.String(), "reason:") {
				t.Fatalf("want %q: err=%v stderr=%q", tc.wantErr, err, stderr.String())
			}
			if strings.Contains(stderr.String(), "[event] ready") {
				t.Fatalf("spurious ready: %s", &stderr)
			}
		})
	}
}
