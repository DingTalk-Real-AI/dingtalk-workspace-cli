package busctl

import (
	"context"
	"errors"
	"net"
	"os"
	"testing"
	"testing/synctest"
	"time"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/testseam"
)

func TestCrossPlatformCoverageDiscoverInterruptsStartup(t *testing.T) {
	for _, stage := range []string{"dial", "spawn", "backoff"} {
		t.Run(stage, func(t *testing.T) {
			dir := t.TempDir()
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithTimeout(context.Background(), time.Second)
				defer cancel()
				dials := 0
				testseam.Swap(t, &discoverDial, func(dialCtx context.Context, _ string) (net.Conn, error) {
					dials++
					if stage == "dial" {
						<-dialCtx.Done()
						return nil, dialCtx.Err()
					}
					return nil, errors.New("socket not ready")
				})
				start := time.Now()
				_, err := Discover(DiscoverConfig{
					Context: ctx, WorkDir: dir, IPCEndpoint: "endpoint", ClientID: "test",
					DialBackoff: time.Minute, DialDeadline: time.Hour,
					Spawn: func(cfg SpawnConfig) (int, error) {
						if stage == "dial" {
							t.Fatal("spawn after cancelled dial")
						}
						if stage == "spawn" {
							<-cfg.Context.Done()
							return 0, cfg.Context.Err()
						}
						return 0, ErrSpawnFailed
					},
				})
				if err != context.DeadlineExceeded || time.Since(start) != time.Second || (stage == "backoff" && dials != 2) {
					t.Fatalf("%s: elapsed=%v dials=%d err=%v", stage, time.Since(start), dials, err)
				}
			})
		})
	}
}

func TestCrossPlatformCoverageWaitReadyCallerCancellation(t *testing.T) {
	pr, pw, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer pr.Close()
	defer pw.Close()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := waitReady(ctx, pr); err != context.Canceled {
		t.Fatalf("waiting for child ready: %v", err)
	}
}
