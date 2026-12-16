package app

import (
	"context"
	"errors"
	"fmt"
	authpkg "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/auth"
	"io"
	"net/http"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/execctx"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/helpers"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/netpolicy"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/pipeline"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/server"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/pkg/config"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/pkg/edition"
	"github.com/spf13/cobra"
)

// ServerRuntime owns process lifetime resources. Its pipeline is frozen after
// construction; Cobra trees, flags, callers, result stores and IO are per request.
// Construct it before admitting requests. Do not run the process CLI concurrently.
type ServerRuntime struct {
	routing         execctx.RoutingContext
	network         *netpolicy.Policy
	trustedDomains  []string
	visibleProducts map[string]bool
	requestProducts map[string]bool
	routeIndex      atomic.Pointer[admissionNode]
	allowHTTP       bool
	initErr         error
	engine          *pipeline.Engine
	transport       *http.Transport
	mu              sync.Mutex
	closed          bool
	active          sync.WaitGroup
	closeOnce       sync.Once
}

func NewServerRuntime() *ServerRuntime {
	registerSchemaRuntimeDelivery()
	injectStaticServers()
	ensureCorpIDRuntimeDefault()
	products := map[string]bool{}
	for _, name := range helpers.PublicCommandNames() {
		products[name] = true
	}
	network, err := netpolicy.Resolve(netpolicy.Settings{}, netpolicy.Overrides{}, netpolicy.SnapshotEnvironment())
	return &ServerRuntime{routing: execctx.RoutingContext{BaseURL: config.GetMCPBaseURL(), Override: authpkg.MCPBaseURLOverride(), AITableURL: os.Getenv("DINGTALK_AITABLE_MCP_URL"), AITableHelperURL: os.Getenv("DINGTALK_AITABLE_HELPER_MCP_URL")}, requestProducts: products, visibleProducts: resolveVisibleProducts(), network: network, trustedDomains: strings.Split(os.Getenv("DWS_TRUSTED_DOMAINS"), ","), allowHTTP: os.Getenv("DWS_ALLOW_HTTP_ENDPOINTS") == "1", initErr: err, engine: newPipelineEngine(), transport: &http.Transport{
		ForceAttemptHTTP2: true, MaxIdleConns: 256, MaxIdleConnsPerHost: 64, IdleConnTimeout: 90 * time.Second,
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
	r.closeOnce.Do(func() {
		if r.network != nil {
			r.network.CloseIdleConnections()
		}
		r.transport.CloseIdleConnections()
		StopAllStdioClients()
		CloseAuditSink()
		CloseFileLogger()
	})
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
	// Production HTTP requests use the stateless runtime caller.
	Caller edition.ToolCaller
	Env    map[string]string
}
type ExecResponse = server.Response

type requestCallerKey struct{}

// ExecuteRequest never changes process argv, environment, cwd or signal handlers.
// Phase 1 deliberately fails closed for business execution without an injected
// caller. No HTTP frontend is exposed until Phase 2 auth/FS isolation is complete.
func ExecuteRequest(ctx context.Context, req ExecRequest) (response ExecResponse) {
	start := time.Now()
	var target *cobra.Command
	limit := req.MaxOutputBytes
	if limit <= 0 {
		limit = 16 << 20
	}
	stdout, stderr := &requestBuffer{limit: limit}, &requestBuffer{limit: limit}
	defer func() {
		if recover() != nil {
			if target != nil {
				_ = abortOutputSink(target)
			}
			response.ExitCode = 5
			response.ErrorType = "internal"
			fmt.Fprintln(stderr, "internal panic")
		}
		response.Stdout, response.StdoutTruncated = stdout.snapshot()
		response.Stderr, response.StderrTruncated = stderr.snapshot()
		if target != nil {
			response.Stdout = execctx.Redact(target.Context(), response.Stdout)
			response.Stderr = execctx.Redact(target.Context(), response.Stderr)
		}
		if req.ExecCtx != nil {
			for _, secret := range []string{req.ExecCtx.Auth.AccessToken, req.ExecCtx.Auth.ClientSecret} {
				if secret != "" {
					response.Stdout = strings.ReplaceAll(response.Stdout, secret, "[REDACTED]")
					response.Stderr = strings.ReplaceAll(response.Stderr, secret, "[REDACTED]")
				}
			}
		}
		response.DurationMS = time.Since(start).Milliseconds()
	}()
	if req.Runtime == nil {
		response.ExitCode = 5
		response.ErrorType = "internal"
		fmt.Fprintln(stderr, "server runtime is required")
		return
	}
	r := req.Runtime
	if r.initErr != nil {
		response.ExitCode = 5
		response.ErrorType = "internal"
		fmt.Fprintln(stderr, "server network policy unavailable")
		return
	}
	ctx = netpolicy.WithPolicy(ctxOrBackground(ctx), r.network)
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
	ec.Routing = r.routing
	ec.HTTPTransport = r.transport
	ec.HTTPTrustedDomains = append([]string(nil), r.trustedDomains...)
	ec.AllowHTTPEndpoints = r.allowHTTP
	values := map[string]string{}
	if ec.Env != nil {
		for _, name := range execctx.RequestEnvAllowlist() {
			if value, ok := ec.Env(name); ok {
				values[name] = value
			}
		}
	}
	for name, value := range req.Env {
		values[name] = value
	}
	ec.Env = execctx.FilterEnv(values, execctx.RequestEnvAllowlist())
	if ec.FS.Mode == execctx.FSModeEphemeral {
		requestedWorkDir := ec.FS.WorkDir
		dir, err := os.MkdirTemp("", "dws-request-*")
		if err != nil {
			response.ExitCode = 5
			response.ErrorType = "internal"
			return
		}
		ec.FS.AllowedRoot, ec.FS.WorkDir = dir, dir
		defer func() {
			if err := os.RemoveAll(dir); err != nil {
				response.ExitCode = 5
				response.ErrorType = "internal"
				fmt.Fprintln(stderr, "ephemeral cleanup failed")
			}
		}()
		if requestedWorkDir != "" {
			resolved, err := execctx.ResolvePath(execctx.With(ctx, &ec), requestedWorkDir)
			if err != nil {
				response.ExitCode = 3
				response.ErrorType = "validation"
				fmt.Fprintln(stderr, "invalid ephemeral cwd")
				return
			}
			if err := os.MkdirAll(resolved, 0700); err != nil {
				response.ExitCode = 3
				response.ErrorType = "validation"
				fmt.Fprintln(stderr, "invalid ephemeral cwd")
				return
			}
			ec.FS.WorkDir = resolved
		}

	}
	// Registered after ephemeral cleanup so open output descriptors close first
	// on every terminal path, including panics on Windows.
	defer func() {
		if target != nil {
			_ = abortOutputSink(target)
		}
	}()
	ec.Argv, _ = normalizeProfileFlagArgs(append([]string(nil), req.Argv...))
	ec.IO = execctx.IOStreams{In: strings.NewReader(req.Stdin), Out: stdout, Err: stderr}
	response.RequestID = ec.Trace.RequestID
	ec.PathLabels = map[string]execctx.PathLabel{}
	ctx = execctx.With(ctx, &ec)
	if req.Caller != nil {
		ctx = context.WithValue(ctx, requestCallerKey{}, req.Caller)
	}
	var resultStore *output.ResultStore
	ctx, resultStore = output.WithResultStore(ctx)
	ctx = context.WithValue(ctx, requestRouteKey{}, r.requestRoute(ec.Argv))
	root := newRootCommandWithMode(ctx, r.engine, false, true, false)
	for _, command := range root.Commands() {
		if !command.Hidden && !staticCommands[command.Name()] && !r.visibleProducts[command.Name()] {
			command.Hidden = true
		}
	}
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
	if found, _, findErr := root.Find(args); findErr == nil {
		target = found
		response.CommandPath = target.CommandPath()
		if err := requestCommandAllowed(target); err != nil {
			response.ExitCode = apperrors.ExitCode(err)
			response.ErrorType = "forbidden"
			_ = printExecutionError(target, stdout, stderr, err, nil)
			return
		}
	}
	// Cobra's legacy Printf uses the configured Out writer for deprecation
	// notices. CLI leaves Out unset until execution and prints that notice on
	// stderr; explicitly reproduce it before executing this request-owned tree.
	if target != nil && target.Deprecated != "" {
		deprecatedTarget, notice := target, target.Deprecated
		fmt.Fprintf(stderr, "Command %q is deprecated, %s\n", target.Name(), notice)
		deprecatedTarget.Deprecated = ""
		defer func() { deprecatedTarget.Deprecated = notice }()
	}
	executed, err := root.ExecuteC()
	target = executed
	if executed == nil {
		executed = root
	}
	response.CommandPath = executed.CommandPath()
	if err != nil {
		response.ExitCode = apperrors.ExitCode(err)
		response.ErrorType = requestErrorType(response.ExitCode)
		var typed *apperrors.Error
		if errors.As(err, &typed) && typed.Reason == "FORBIDDEN_IN_SERVER_MODE" {
			response.ErrorType = "forbidden"
		}
		// Match the CLI boundary: preserve an already emitted result and use
		// the unified failure envelope for commands enrolled in that rollout.
		if code, attempted, _, _ := output.StoredEmissionState(resultStore); attempted {
			var publicationErr *outputPublicationError
			if errors.As(err, &publicationErr) {
				if failureCode, handled, emitErr := emitOutputPublicationFailure(executed, publicationErr); handled && emitErr == nil {
					response.ExitCode = failureCode
					response.ErrorType = requestErrorType(failureCode)
					return
				}
				response.ExitCode = apperrors.ExitCode(publicationErr)
				response.ErrorType = requestErrorType(response.ExitCode)
				return
			}
			fmt.Fprintf(stderr, "Warning: command hook failed after result emission: %v\n", err)
			response.ExitCode = code
			response.ErrorType = requestErrorType(code)
			return
		}
		var raw apperrors.RawStderrError
		if output.UsesUnifiedResult(executed) && !errors.As(err, &raw) {
			if code, emitErr := emitFailureWithVersionNotice(executed, err, nil); emitErr == nil {
				response.ExitCode = code
				response.ErrorType = requestErrorType(code)
				return
			}
		}
		_ = printExecutionError(executed, stdout, stderr, err, nil)
		return
	}
	if code, emitted, emitErr := output.EmitStoredResult(executed); emitErr != nil {
		response.ExitCode = 5
		response.ErrorType = "internal"
	} else if emitted {
		response.ExitCode = code
		response.ErrorType = requestErrorType(code)
	} else if help, _ := executed.Flags().GetBool("help"); output.UsesUnifiedResult(executed) && !help {
		response.ExitCode = 5
		response.ErrorType = "internal"
		fmt.Fprintln(stderr, "framework command returned without a CommandResult")
	}
	if err := closeOutputSink(executed); err != nil {
		response.ExitCode = 5
		response.ErrorType = "internal"
		fmt.Fprintln(stderr, "output publication failed")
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
	if err := validateRequestHeaders(cmd.Context()); err != nil {
		return err
	}
	copy := *ec
	copy.CommandPath = cmd.CommandPath()
	copy.Yes = flags.Yes
	copy.FilePutTimeout = max(copy.FilePutTimeout, time.Duration(min(flags.Timeout, maxFilePutTimeoutSeconds))*time.Second)
	ctx := execctx.With(cmd.Context(), &copy)
	if provided, ok := ctx.Value(requestCallerKey{}).(edition.ToolCaller); ok {
		caller = requestFlagsCaller{ToolCaller: provided, flags: flags}
	} else if !flags.DryRun && !requestMetadataCommand(cmd) {
		token, err := authpkg.RequestToken(ctx)
		if err != nil {
			return err
		}
		copy.Auth.AccessToken = token
		ctx = execctx.With(ctx, &copy)
	}
	ctx = withMessageCryptoAuthContext(ctx, copy.Auth.AccessToken, copy.Auth.ClientID)
	cmd.SetContext(helpers.WithCaller(ctx, caller))
	if err := prepareRequestFiles(cmd); err != nil {
		return err
	}
	if cmd.Name() != "api" {
		installOutputSinkRunBoundary(cmd)
	}
	return nil
}
func requestMetadataCommand(cmd *cobra.Command) bool {
	path := strings.TrimPrefix(cmd.CommandPath(), "dws ")
	return cmd == cmd.Root() || path == "help" || strings.HasPrefix(path, "help ") || path == "schema" || strings.HasPrefix(path, "schema ") || path == "version"
}
func requestCommandAllowed(cmd *cobra.Command) error {
	path := strings.TrimPrefix(cmd.CommandPath(), "dws ")
	for _, denied := range []string{"auth", "profile", "upgrade", "plugin", "skill", "config", "completion", "event", "dingtalk-tag connect", "dev connect", "audit", "cache", "recovery", "doctor", "dev", "devapp", "drive sync", "drive status", "drive pull", "drive push", "chat crypto", "ec memory link", "serve"} {
		if path == denied || strings.HasPrefix(path, denied+" ") {
			return apperrors.NewValidation("FORBIDDEN_IN_SERVER_MODE", apperrors.WithReason("FORBIDDEN_IN_SERVER_MODE"))
		}
	}
	if ec, ok := execctx.From(cmd.Context()); ok && ec.CommandPolicyCheck != nil {
		if err := ec.CommandPolicyCheck(path); err != nil {
			return apperrors.NewValidation("FORBIDDEN_IN_SERVER_MODE", apperrors.WithReason("FORBIDDEN_IN_SERVER_MODE"))
		}
	}
	return nil
}

func ctxOrBackground(ctx context.Context) context.Context {
	if ctx == nil {
		return context.Background()
	}
	return ctx
}

func requestContext(contexts ...context.Context) context.Context {
	if len(contexts) > 0 && contexts[0] != nil {
		return contexts[0]
	}
	return context.Background()
}
func requestErrorWriter(contexts ...context.Context) io.Writer {
	return execctx.ErrorWriter(requestContext(contexts...))
}

// The complete CLI/Schema/help/shortcut trees remain unchanged. Only explicit
// raw helper routes use a fresh service subtree. Uncertain syntax falls back.
type requestRouteKey struct{}

func (r *ServerRuntime) requestRoute(args []string) string {
	if len(args) < 2 || !r.requestProducts[args[0]] {
		return ""
	}
	for _, arg := range args {
		if arg == "help" || arg == "--" || arg == "-h" || strings.HasPrefix(arg, "--help") || strings.HasPrefix(arg, "--version") || strings.HasPrefix(arg, "+") {
			return ""
		}
	}
	// Proxies can delegate across products; unknown/group targets preserve
	// complete-tree help/recovery. The index contains no mutable Cobra objects.
	if args[0] == "wiki" {
		return ""
	}
	index := r.routeIndex.Load()
	if index == nil {
		return ""
	}
	target, _, _ := index.resolve(args)
	if len(target.children) != 0 || len(strings.Fields(target.path)) < 3 {
		return ""
	}
	return args[0]
}

// CloseIdleConnections releases process-owned idle HTTP resources. Active
// requests remain untouched; callers use it only at explicit runtime quiescence.
func (r *ServerRuntime) CloseIdleConnections() {
	if r.network != nil {
		r.network.CloseIdleConnections()
	}
	r.transport.CloseIdleConnections()
}
