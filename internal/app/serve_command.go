package app

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/execctx"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/server"
	"github.com/spf13/cobra"
)

func serveConfig(cmd *cobra.Command) (server.Config, error) {
	cfg := server.DefaultConfig()
	cfg.Listen = serveStringFlag(cmd, "listen")
	cfg.FSMode = execctx.FSMode(serveStringFlag(cmd, "fs-mode"))
	cfg.FSRoot = serveStringFlag(cmd, "fs-root")
	cfg.MaxConcurrency, _ = cmd.Flags().GetInt("max-concurrency")
	var err error
	for name, target := range map[string]*time.Duration{"default-timeout": &cfg.DefaultTimeout, "max-timeout": &cfg.MaxTimeout, "shutdown-timeout": &cfg.ShutdownTimeout} {
		*target, err = time.ParseDuration(serveStringFlag(cmd, name))
		if err != nil {
			return cfg, apperrors.NewValidation("invalid --" + name)
		}
	}
	for name, target := range map[string]*int64{"max-request-bytes": &cfg.MaxRequestBytes, "max-output-bytes": &cfg.MaxOutputBytes} {
		*target, err = strconv.ParseInt(serveStringFlag(cmd, name), 10, 64)
		if err != nil {
			return cfg, apperrors.NewValidation("invalid --" + name)
		}
	}
	if raw := serveStringFlag(cmd, "allow-commands"); raw != "" {
		cfg.AllowCommands = strings.Split(raw, ",")
	}
	if err := cfg.Validate(); err != nil {
		return cfg, apperrors.NewValidation(err.Error())
	}
	return cfg, nil
}

func newServeCommand() *cobra.Command {
	return corecmd.New(corecmd.Spec{Use: "serve", Short: "Run isolated HTTP or Unix socket request service", Flags: []corecmd.FlagSpec{
		{Name: "listen", Usage: "TCP host:port or unix:///absolute/socket", Default: "127.0.0.1:8080"},
		{Name: "fs-mode", Usage: "Request filesystem mode", Default: "disabled", Enum: []string{"disabled", "jailed", "ephemeral"}},
		{Name: "fs-root", Usage: "Existing absolute jail root"},
		{Name: "max-concurrency", Usage: "Maximum concurrent executions", Kind: corecmd.KindInt, Default: "64"},
		{Name: "default-timeout", Usage: "Default execution duration", Default: "30s"},
		{Name: "max-timeout", Usage: "Maximum execution duration", Default: "5m"},
		{Name: "max-request-bytes", Usage: "Maximum JSON request bytes", Default: "4194304"},
		{Name: "max-output-bytes", Usage: "Maximum bytes per output stream", Default: "16777216"},
		{Name: "shutdown-timeout", Usage: "Graceful drain duration", Default: "15s"},
		{Name: "allow-commands", Usage: "Optional comma-separated canonical command subtrees"},
	}, PostMount: func(cmd *cobra.Command) { cmd.Args = cobra.NoArgs }, Validate: func(cmd *cobra.Command, args []string) error { _, err := serveConfig(cmd); return err }, RunE: runServe})
}
func runServe(cmd *cobra.Command, _ []string) error {
	cfg, err := serveConfig(cmd)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	runtime := NewServerRuntime()
	closeContext := context.Background()
	defer func() { _ = runtime.Close(closeContext) }()
	backend, err := NewServerBackend(runtime, int(cfg.MaxOutputBytes))
	if err != nil {
		return apperrors.NewInternal("server schema initialization failed", apperrors.WithCause(err))
	}
	service, err := server.New(cfg, backend, slog.New(slog.NewJSONHandler(cmd.ErrOrStderr(), nil)))
	if err != nil {
		return apperrors.NewValidation(err.Error())
	}
	if ctx.Err() != nil {
		return nil
	}
	listener, cleanup, err := server.Listen(cfg.Listen)
	if err != nil {
		return apperrors.NewInternal("server listen failed", apperrors.WithCause(err))
	}
	defer cleanup()
	slog.New(slog.NewJSONHandler(cmd.ErrOrStderr(), nil)).Info("listening", "address", listener.Addr().String())
	err = service.Run(ctx, listener)
	if errors.Is(err, server.ErrShutdownTimeout) {
		// The process entry point exits successfully after the configured budget.
		// Do not wait again for a context-ignoring handler or close its shared resources.
		closeCtx, cancel := context.WithCancel(context.Background())
		cancel()
		closeContext = closeCtx
		return nil
	}
	return err
}

// Called only at the CLI entry/constructor boundary, never for HTTP argv.
func isServeInvocation(args []string) bool {
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if strings.HasPrefix(arg, "-") {
			name, _, assigned := strings.Cut(arg, "=")
			if !assigned {
				switch name {
				case "--profile", "--client-id", "--client-secret", "--token", "--proxy", "--no-proxy", "--format", "-f", "--timeout", "--fields", "--jq":
					i++
				}
			}
			continue
		}
		return arg == "serve"
	}
	return false
}

func serveStringFlag(cmd *cobra.Command, name string) string {
	value, _ := cmd.Flags().GetString(name)
	return value
}
