// Command perfprobe runs Suite 4 entirely against an owned loopback MCP server.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/app"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/server"
)

type stats struct {
	P50, P95, P99 float64
	QPS           float64
	Errors        int
	Requests      int
}
type resources struct {
	HeapInuse      uint64
	Goroutines, FD int
}

func snapshot() resources {
	runtime.GC()
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	fd := openFDCount()
	return resources{m.HeapInuse, runtime.NumGoroutine(), fd}
}
func measure(n, concurrency int, call func() error) stats {
	lat := make([]float64, n)
	var errors atomic.Int64
	var next atomic.Int64
	var wg sync.WaitGroup
	start := time.Now()
	for w := 0; w < concurrency; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				i := int(next.Add(1)) - 1
				if i >= n {
					return
				}
				t := time.Now()
				if call() != nil {
					errors.Add(1)
				}
				lat[i] = float64(time.Since(t).Microseconds()) / 1000
			}
		}()
	}
	wg.Wait()
	elapsed := time.Since(start).Seconds()
	sort.Float64s(lat)
	return stats{lat[(n-1)*50/100], lat[(n-1)*95/100], lat[(n-1)*99/100], float64(n) / elapsed, int(errors.Load()), n}
}
func main() {
	if err := run(os.Args[1:], os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
func run(args []string, out io.Writer) error {
	f := flag.NewFlagSet("perfprobe", flag.ContinueOnError)
	binary := f.String("binary", "./dws", "production CLI executable")
	count := f.Int("count", 200, "samples per comparison")
	duration := f.Duration("soak", 0, "continuous soak duration; production acceptance uses 10m")
	qps := f.Int("qps", 100, "soak target QPS")
	output := f.String("output", "", "JSON receipt")
	enforce := f.Bool("enforce", true, "fail when an acceptance threshold is missed")
	cliCompare := f.Bool("compare", true, "compare actual CLI subprocesses")
	if err := f.Parse(args); err != nil {
		return err
	}
	if *count < 1 || *qps < 1 || *duration < 0 {
		return fmt.Errorf("invalid probe limits")
	}
	abs, e := filepath.Abs(*binary)
	if e != nil {
		return e
	}
	var upstream atomic.Int64
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstream.Add(1)
		io.Copy(io.Discard, r.Body)
		r.Body.Close()
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"jsonrpc":"2.0","id":3,"result":{"content":[{"type":"text","text":"{\"tenant\":\"perf-fixture\",\"ok\":true}"}]}}`)
	}))
	defer mock.Close()
	os.Setenv("DINGTALK_TODO_MCP_URL", mock.URL)
	os.Setenv("DWS_ALLOW_HTTP_ENDPOINTS", "1")
	rt := app.NewServerRuntime()
	defer rt.Close(context.Background())
	backend, e := app.NewServerBackend(rt, 1<<20)
	if e != nil {
		return e
	}
	cfg := server.DefaultConfig()
	cfg.MaxConcurrency = 64
	svc, e := server.New(cfg, backend, nil)
	if e != nil {
		return e
	}
	front := httptest.NewServer(svc)
	defer front.Close()
	transport := &http.Transport{MaxIdleConns: 64, MaxIdleConnsPerHost: 32, IdleConnTimeout: time.Minute}
	client := &http.Client{Transport: transport, Timeout: 30 * time.Second}
	defer client.CloseIdleConnections()
	argv := []string{"todo", "task", "get", "--task-id", "fixture", "-f", "json"}
	data, _ := json.Marshal(map[string]any{"argv": argv})
	call := func() error {
		req, _ := http.NewRequest("POST", front.URL+"/v1/exec", bytes.NewReader(data))
		req.Header.Set("Authorization", "Bearer perf-fixture-token")
		resp, err := client.Do(req)
		if err != nil {
			return err
		}
		defer resp.Body.Close()
		var result server.Response
		if err = json.NewDecoder(resp.Body).Decode(&result); err != nil {
			return err
		}
		if resp.StatusCode != 200 || result.ExitCode != 0 || !bytes.Contains([]byte(result.Stdout), []byte("perf-fixture")) {
			return fmt.Errorf("HTTP %d exit %d: %s", resp.StatusCode, result.ExitCode, result.Stderr)
		}
		return nil
	}
	rtt := measure(200, 1, func() error {
		r, e := http.Post(mock.URL, "application/json", bytes.NewReader([]byte(`{}`)))
		if e != nil {
			return e
		}
		defer r.Body.Close()
		_, e = io.Copy(io.Discard, r.Body)
		return e
	})
	for i := 0; i < 20; i++ {
		if e := call(); e != nil {
			return e
		}
	}
	result := map[string]any{"mock_rtt": rtt, "server_serial": measure(*count, 1, call), "server_32": measure(*count, 32, call), "go_version": runtime.Version(), "platform": runtime.GOOS + "/" + runtime.GOARCH}
	if info, ok := debug.ReadBuildInfo(); ok {
		for _, setting := range info.Settings {
			if setting.Key == "vcs.revision" || setting.Key == "vcs.modified" {
				result[setting.Key] = setting.Value
			}
		}
	}

	serial := result["server_serial"].(stats)
	result["absolute_targets_pass"] = serial.P50 < 8 && serial.P99 < 25 && serial.Errors == 0
	if *cliCompare {
		home, e := os.MkdirTemp("", "dws-perf-home-")
		if e != nil {
			return e
		}
		defer os.RemoveAll(home)
		cliCall := func() error {
			args := append(append([]string{}, argv...), "--token", "perf-fixture-token")
			cmd := exec.Command(abs, args...)
			cmd.Env = append(os.Environ(), "HOME="+home, "DWS_CONFIG_DIR="+filepath.Join(home, ".dws"), "DWS_CACHE_DIR="+filepath.Join(home, "cache"), "DO_NOT_TRACK=1", "DWS_NO_UPDATE_CHECK=1")
			out, e := cmd.CombinedOutput()
			if e != nil {
				return fmt.Errorf("CLI: %w: %s", e, out)
			}
			if !bytes.Contains(out, []byte("perf-fixture")) {
				return fmt.Errorf("unexpected CLI response")
			}
			return nil
		}
		result["cli_serial"] = measure(*count, 1, cliCall)
		result["cli_32"] = measure(*count, 32, cliCall)
		s, c := result["server_serial"].(stats), result["cli_serial"].(stats)
		speed := result["server_32"].(stats).QPS / result["cli_32"].(stats).QPS
		reduction := 100 * (1 - s.P95/c.P95)
		result["p95_reduction_percent"] = reduction
		result["throughput_speedup"] = speed
		result["relative_targets_pass"] = reduction >= 60 && speed >= 3
	}
	if *duration > 0 {
		// Warm every worker/connection before the post-GC resource baseline.
		warm := measure(320, 32, call)
		if warm.Errors != 0 {
			return fmt.Errorf("warmup errors: %d", warm.Errors)
		}
		client.CloseIdleConnections()
		time.Sleep(100 * time.Millisecond)
		rt.CloseIdleConnections()
		if tr, ok := http.DefaultTransport.(*http.Transport); ok {
			tr.CloseIdleConnections()
		}
		time.Sleep(200 * time.Millisecond)
		before := snapshot()
		samples := []map[string]any{}
		jobs := make(chan struct{}, 32)
		var wg sync.WaitGroup
		var total, errors atomic.Int64
		start := time.Now()
		for i := 0; i < 32; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for range jobs {
					if call() != nil {
						errors.Add(1)
					}
					total.Add(1)
				}
			}()
		}
		ticker := time.NewTicker(time.Second / time.Duration(*qps))
		sample := time.NewTicker(30 * time.Second)
		deadline := time.NewTimer(*duration)
	loop:
		for {
			select {
			case <-ticker.C:
				jobs <- struct{}{}
			case <-sample.C:
				samples = append(samples, map[string]any{"elapsed_seconds": time.Since(start).Seconds(), "resources": snapshot(), "requests": total.Load(), "errors": errors.Load()})
			case <-deadline.C:
				break loop
			}
		}
		ticker.Stop()
		sample.Stop()
		close(jobs)
		wg.Wait()
		client.CloseIdleConnections()
		time.Sleep(200 * time.Millisecond)
		rt.CloseIdleConnections()
		if tr, ok := http.DefaultTransport.(*http.Transport); ok {
			tr.CloseIdleConnections()
		}
		time.Sleep(200 * time.Millisecond)
		after := snapshot()
		heapGrowth := 100 * (float64(after.HeapInuse)/float64(before.HeapInuse) - 1)
		delta := after.Goroutines - before.Goroutines
		fdDelta := after.FD - before.FD
		result["soak"] = map[string]any{"duration_seconds": time.Since(start).Seconds(), "configured_duration_seconds": duration.Seconds(), "concurrency": 32, "target_qps": *qps, "requests": total.Load(), "errors": errors.Load(), "actual_qps": float64(total.Load()) / time.Since(start).Seconds(), "before": before, "after": after, "heap_growth_percent": heapGrowth, "goroutine_delta": delta, "fd_delta": fdDelta, "samples": samples, "pass": errors.Load() == 0 && heapGrowth < 15 && delta >= -5 && delta <= 5 && fdDelta <= 0 && after.FD >= 0}
	}
	pass := result["absolute_targets_pass"] == true
	for _, value := range result {
		if measured, ok := value.(stats); ok && measured.Errors != 0 {
			pass = false
		}
	}
	if *cliCompare && result["relative_targets_pass"] != true {
		pass = false
	}
	if soak, ok := result["soak"].(map[string]any); ok && soak["pass"] != true {
		pass = false
	}
	result["acceptance_pass"] = pass
	result["upstream_requests"] = upstream.Load()
	b, _ := json.MarshalIndent(result, "", "  ")
	if *output != "" {
		if e := os.WriteFile(*output, append(b, '\n'), 0600); e != nil {
			return e
		}
	}
	fmt.Fprintln(out, string(b))
	if *enforce && !pass {
		return fmt.Errorf("Suite 4 acceptance target missed; inspect JSON receipt")
	}
	return nil
}
