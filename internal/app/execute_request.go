package app

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/execctx"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/helpers"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/pipeline"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/pkg/edition"
	"github.com/spf13/cobra"
)

// ServerRuntime owns process lifetime resources. Its pipeline is frozen after
// construction; Cobra trees, flags, callers, result stores and IO are per request.
// Construct it before admitting requests. Do not run the process CLI concurrently.
type ServerRuntime struct {
	engine    *pipeline.Engine
	transport *http.Transport
	mu        sync.Mutex
	closed    bool
	active    sync.WaitGroup
	closeOnce sync.Once
}

func NewServerRuntime() *ServerRuntime {
	registerSchemaRuntimeDelivery()
	injectStaticServers()
	ensureCorpIDRuntimeDefault()
	return &ServerRuntime{engine: newPipelineEngine(), transport: &http.Transport{
		MaxIdleConns: 256, MaxIdleConnsPerHost: 64, IdleConnTimeout: 90 * time.Second,
		TLSHandshakeTimeout: 10 * time.Second, ExpectContinueTimeout: time.Second,
	}}
}

func (r *ServerRuntime) Close(ctx context.Context) error {
	r.mu.Lock()
	r.closed = true
	r.mu.Unlock()
	done := make(chan struct{})
	go func() { r.active.Wait(); close(done) }()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-done:
	}
	r.closeOnce.Do(func() { r.transport.CloseIdleConnections(); StopAllStdioClients(); CloseAuditSink(); CloseFileLogger() })
	return nil
}

type ExecRequest struct {
	Runtime        *ServerRuntime
	Argv           []string
	ExecCtx        *execctx.Context
	Stdin          string
	Timeout        time.Duration
	MaxOutputBytes int
	// Caller is an in-process injection boundary, never an HTTP JSON field.
	// Phase 1 requires it for business execution; Phase 2 supplies stateless auth.
	Caller edition.ToolCaller
}
type ExecResponse struct {
	RequestID       string `json:"request_id"`
	CommandPath     string `json:"command_path"`
	ExitCode        int    `json:"exit_code"`
	Stdout          string `json:"stdout"`
	Stderr          string `json:"stderr"`
	StdoutTruncated bool   `json:"stdout_truncated"`
	StderrTruncated bool   `json:"stderr_truncated"`
	ErrorType       string `json:"error_type"`
	DurationMS      int64  `json:"duration_ms"`
}
type requestCallerKey struct{}

// ExecuteRequest never changes process argv, environment, cwd or signal handlers.
// Phase 1 deliberately fails closed for business execution without an injected
// caller. No HTTP frontend is exposed until Phase 2 auth/FS isolation is complete.
func ExecuteRequest(ctx context.Context, req ExecRequest) (response ExecResponse) {
	start := time.Now()
	limit := req.MaxOutputBytes
	if limit <= 0 {
		limit = 16 << 20
	}
	stdout, stderr := &requestBuffer{limit: limit}, &requestBuffer{limit: limit}
	defer func() {
		if recover() != nil {
			response.ExitCode = 5
			response.ErrorType = "internal"
			fmt.Fprintln(stderr, "internal panic")
		}
		response.Stdout, response.StdoutTruncated = stdout.snapshot()
		response.Stderr, response.StderrTruncated = stderr.snapshot()
		response.DurationMS = time.Since(start).Milliseconds()
	}()
	if req.Runtime == nil {
		response.ExitCode = 5
		response.ErrorType = "internal"
		fmt.Fprintln(stderr, "server runtime is required")
		return
	}
	r := req.Runtime
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		response.ExitCode = 5
		response.ErrorType = "draining"
		return
	}
	r.active.Add(1)
	r.mu.Unlock()
	defer r.active.Done()
	if len(req.Argv) == 0 {
		response.ExitCode = 3
		response.ErrorType = "validation"
		fmt.Fprintln(stderr, "argv is required")
		return
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if req.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, req.Timeout)
		defer cancel()
	}
	ec := execctx.Context{FS: execctx.FSContext{Mode: execctx.FSModeDisabled}}
	if req.ExecCtx != nil {
		ec = *req.ExecCtx
	}
	ec.Mode = execctx.ModeServer
	ec.Argv, _ = normalizeProfileFlagArgs(append([]string(nil), req.Argv...))
	ec.IO = execctx.IOStreams{In: strings.NewReader(req.Stdin), Out: stdout, Err: stderr}
	response.RequestID = ec.Trace.RequestID
	ctx = execctx.With(ctx, &ec)
	if req.Caller != nil {
		ctx = context.WithValue(ctx, requestCallerKey{}, req.Caller)
	}
	ctx, _ = output.WithResultStore(ctx)
	root := newRootCommandWithMode(ctx, r.engine, false, true, false)
	root.SetIn(ec.IO.In)
	root.SetOut(stdout)
	root.SetErr(stderr)
	args := execctx.Argv(ctx)
	root.SetArgs(args)
	parsed, parseErr := pipeline.RunPreParseArgs(root, r.engine, args)
	if err := parseErr; err != nil {
		err = newPreParseValidationError(err)
		response.ExitCode = apperrors.ExitCode(err)
		response.ErrorType = "validation"
		_ = printExecutionError(root, stdout, stderr, err, nil)
		return
	}
	if parsed != nil {
		args = parsed.Args
	}
	if target, _, findErr := root.Find(args); findErr == nil {
		response.CommandPath = target.CommandPath()
		if err := requestCommandAllowed(target); err != nil {
			response.ExitCode = apperrors.ExitCode(err)
			response.ErrorType = "validation"
			_ = printExecutionError(target, stdout, stderr, err, nil)
			return
		}
	}
	executed, err := root.ExecuteC()
	if executed == nil {
		executed = root
	}
	response.CommandPath = executed.CommandPath()
	if err != nil {
		response.ExitCode = apperrors.ExitCode(err)
		response.ErrorType = requestErrorType(response.ExitCode)
		_ = printExecutionError(executed, stdout, stderr, err, nil)
		return
	}
	if code, emitted, emitErr := output.EmitStoredResult(executed); emitErr != nil {
		response.ExitCode = 5
		response.ErrorType = "internal"
	} else if emitted {
		response.ExitCode = code
		response.ErrorType = requestErrorType(code)
	} else if output.UsesUnifiedResult(executed) {
		response.ExitCode = 5
		response.ErrorType = "internal"
		fmt.Fprintln(stderr, "framework command returned without a CommandResult")
	}
	return
}
func requestErrorType(code int) string {
	switch code {
	case 0:
		return ""
	case 1:
		return "api"
	case 2:
		return "auth"
	case 3:
		return "validation"
	case 4:
		return "pat"
	case 6:
		return "discovery"
	case 7:
		return "partial_failure"
	case 124:
		return "timeout"
	default:
		return "internal"
	}
}

type requestBuffer struct {
	mu        sync.Mutex
	data      []byte
	limit     int
	truncated bool
}

func (b *requestBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	n := len(p)
	remain := b.limit - len(b.data)
	if len(p) > remain {
		p = p[:remain]
		b.truncated = true
	}
	b.data = append(b.data, p...)
	return n, nil
}
func (b *requestBuffer) snapshot() (string, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return string(b.data), b.truncated
}

var _ io.Writer = (*requestBuffer)(nil)

type requestFlagsCaller struct {
	edition.ToolCaller
	flags *GlobalFlags
}

func (c requestFlagsCaller) Format() string { return c.flags.Format }
func (c requestFlagsCaller) Fields() string { return c.flags.Fields }
func (c requestFlagsCaller) JQ() string     { return c.flags.JQ }
func (c requestFlagsCaller) DryRun() bool   { return c.flags.DryRun }

// Preserve request-only read/token capabilities while replacing presentation
// getters. Missing capabilities fail locally and never use host credentials.
func (c requestFlagsCaller) CallReadTool(ctx context.Context, product, tool string, args map[string]any) (*edition.ToolResult, error) {
	if inner, ok := c.ToolCaller.(edition.ReadToolCaller); ok {
		return inner.CallReadTool(ctx, product, tool, args)
	}
	return nil, fmt.Errorf("request caller does not support read calls")
}
func (c requestFlagsCaller) AccessToken(ctx context.Context) (string, error) {
	if inner, ok := c.ToolCaller.(edition.AccessTokenCaller); ok {
		return inner.AccessToken(ctx)
	}
	return "", fmt.Errorf("request caller does not supply an access token")
}
func (c requestFlagsCaller) CallWhiteboardTemplatePreview(ctx context.Context, tool string, args map[string]any) (*edition.ToolResult, error) {
	if inner, ok := c.ToolCaller.(edition.WhiteboardTemplatePreviewCaller); ok {
		return inner.CallWhiteboardTemplatePreview(ctx, tool, args)
	}
	return nil, fmt.Errorf("request caller does not support template preview")
}

func prepareRequestCommand(cmd *cobra.Command, flags *GlobalFlags, caller edition.ToolCaller) error {
	if err := requestCommandAllowed(cmd); err != nil {
		return err
	}
	ec, _ := execctx.From(cmd.Context())
	copy := *ec
	copy.CommandPath = cmd.CommandPath()
	copy.Yes = flags.Yes
	copy.FilePutTimeout = max(copy.FilePutTimeout, time.Duration(min(flags.Timeout, maxFilePutTimeoutSeconds))*time.Second)
	ctx := execctx.With(cmd.Context(), &copy)
	if provided, ok := ctx.Value(requestCallerKey{}).(edition.ToolCaller); ok {
		caller = requestFlagsCaller{ToolCaller: provided, flags: flags}
	} else if !flags.DryRun && !requestMetadataCommand(cmd) {
		return apperrors.NewAuth("request business caller is required", apperrors.WithReason("not_authenticated"))
	}
	cmd.SetContext(helpers.WithCaller(ctx, caller))
	return nil
}
func requestMetadataCommand(cmd *cobra.Command) bool {
	path := strings.TrimPrefix(cmd.CommandPath(), "dws ")
	return cmd == cmd.Root() || path == "help" || strings.HasPrefix(path, "help ") || path == "schema" || strings.HasPrefix(path, "schema ") || path == "version"
}
func requestCommandAllowed(cmd *cobra.Command) error {
	path := strings.TrimPrefix(cmd.CommandPath(), "dws ")
	for _, denied := range []string{"auth", "profile", "upgrade", "plugin", "skill", "config", "completion", "event", "dingtalk-tag connect", "dev connect", "audit", "cache", "recovery", "doctor"} {
		if path == denied || strings.HasPrefix(path, denied+" ") {
			return apperrors.NewValidation("command is unavailable in request execution")
		}
	}
	if ec, ok := execctx.From(cmd.Context()); ok && ec.CommandPolicyCheck != nil {
		return ec.CommandPolicyCheck(path)
	}
	return nil
}
