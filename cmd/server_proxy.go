package main

import (
	"context"
	"os"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/server"
	"github.com/mattn/go-isatty"
)

// Only the process entry calls this. No host state is read by request execution.
func runServerProxy(args []string) (bool, int) {
	endpoint := os.Getenv("DWS_SERVER_URL")
	if endpoint == "" || server.IsServeInvocation(args) {
		return false, 0
	}
	// The client directory is outside the server jail. Default to the request root.
	stdin := os.Stdin
	return true, server.RunClient(context.Background(), server.ClientOptions{URL: endpoint, Args: args, Env: os.Getenv, Stdin: stdin, ReadStdin: !(isatty.IsTerminal(stdin.Fd()) || isatty.IsCygwinTerminal(stdin.Fd())), Stdout: os.Stdout, Stderr: os.Stderr})
}
