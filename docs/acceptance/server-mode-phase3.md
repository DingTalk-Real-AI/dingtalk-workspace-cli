# Server mode Phase 3 — HTTP / UDS delivery

DWSH-7408; builds on Phase 2 `b54158148fa663cba7a00d928a2cd94b449467e8`.
The implementation remains on `feat/server-mode`, draft PR #1682. This document
records local verification, not approval, merge, deployment, or Phase 4 completion.

## Delivered interface

`dws serve` starts one process runtime and a bounded HTTP admission layer.
All eleven startup flags use framework validation (invalid values exit 3).
Defaults: loopback TCP `127.0.0.1:8080`, filesystem disabled, 64 executions,
30s default / 5m maximum execution timeout, 4 MiB request / 16 MiB per output
stream, and 15s graceful shutdown. `--allow-commands` narrows canonical command
subtrees. Windows supports TCP; Unix sockets use `unix:///absolute/path`.

```sh
dws serve --listen unix:///tmp/dws.sock --fs-mode jailed --fs-root /absolute/existing/jail
dws serve --listen 127.0.0.1:8080 --fs-mode disabled --max-concurrency 32
```

The listener refuses live sockets and non-socket paths. Stale socket removal and
shutdown cleanup check inode identity; new sockets have mode 0600. Jailed roots
must already exist as absolute directories. Ephemeral mode creates a private
request directory, resolves optional request CWD inside it, and removes the entire
directory on success, error, cancellation, and panic.

`POST /v1/exec` accepts `argv`, `cwd`, `env`, `stdin`, `timeout_ms`. Credentials and
trace identity come from request headers; token/client-secret argv flags are
forbidden. The JSON response contains request/command identity, business exit
code, bounded stdout/stderr, truncation flags, error type, and elapsed milliseconds.

| Boundary | HTTP status |
| --- | --- |
| Executed command, including business/auth/validation failure | 200 |
| Invalid JSON, empty argv, invalid timeout/CWD/header shape | 400 |
| Denied command or sensitive argv flag | 403 |
| Request body too large | 413 |
| Admission capacity exhausted | 429 |
| Draining | 503 |
| Execution deadline/cancellation, exit code 124 | 504 |

`GET /v1/schema?product=todo&path=task%20create` queries an immutable view from
`ResolveSchemaBuild`; no request-time plugin loading or persistent Schema cache
repair occurs in this endpoint. `/healthz` is liveness, `/readyz` is readiness.
SIGTERM/SIGINT closes admission before draining. At the shutdown deadline, active
contexts/connections are cancelled and the process entry point exits successfully;
an uncooperative handler cannot extend the shutdown budget indefinitely.

## Isolation boundaries

The protocol performs a coarse argv check, then the immutable admission index
resolves aliases/flags, and the executor repeats authorization against the actual
normalized Cobra target after `RunPreParseArgs`. Host-state management commands
retain the conservative Phase 2 denylist. Explicit `--yes` is required for
`user_required` operations; help and dry-run remain noninteractive and compatible.
Request Env is filtered at both HTTP and execution boundaries. Logs contain only
request ID, HTTP status, and duration; output is credential-redacted and clipped
at valid UTF-8 boundaries. The `serve` Schema exclusion documents its trusted
process-management lifecycle rather than introducing a second business Schema.

CLI compatibility fixes found by the binary comparison: Schema `--cli-path` is a
command identity, not a file path; framework help does not require a business
CommandResult; request help uses process-start visibility snapshots rather than
calling edition visibility hooks during a request.

## Automated evidence

- Suite 1: `test/servermode` invokes the shipped acceptance script using the real
  production build. EQ-01–10 compare stdout (JSON semantically) and exit codes for
  read JSON, fields/jq, dry-run, corrected flags, validation, unknown flags,
  expired credentials, Schema, shortcuts, help, and version.
- Suite 2: `internal/server/acceptance_test.go` sends 100 concurrent requests in
  each of 10 rounds. Real app execution and local MCP cover formats, filters,
  tenant CWD/output files, dry-run, validation, expired credentials, upstream 500;
  controlled panic/deadline injection also crosses the HTTP handler. The 500
  normal requests must all succeed, credential/Trace mismatch and cross-output
  assertions must remain zero, and post-cleanup goroutine delta must be <=5.
- Suite 3: HTTP and UDS tests cover no-credential upstream count zero, honeypot
  proxy count zero and unchanged process Env, credential-redacted diagnostics,
  all filesystem modes/escape cases, forbidden command engine-entry count zero,
  create/delete confirmation below 100ms with no upstream writes, 413/429 and
  output truncation. `internal/app/phase2_isolation_test.go` retains instrumented
  four-branch sentinel-read assertions and now also exercises the HTTP frontend.
- Stage 2: `scripts/acceptance/verify-server-mode.sh` owns a local MCP server and
  real CLI processes, creates isolated sentinel HOME/jail directories, and runs
  UDS/jailed and TCP/disabled presets. Each prints PASS/FAIL and elapsed time.
  Both presets exercise real SIGTERM, readiness 503, refusal of new work, in-flight
  completion, exit 0, and socket cleanup. No live DingTalk service is used.

## Reproduction and environment findings

```sh
env -u CODEX_HOME DWS_PACKAGE_VERSION=0.0.0-test go test -race -p 2 -timeout=45m ./internal/server/... ./test/...
env -u CODEX_HOME DWS_PACKAGE_VERSION=0.0.0-test go test -race ./internal/app -run 'TestPhase2|TestServe|TestSchemaCommandIdentity|TestExecuteRequest'
make build
./scripts/acceptance/verify-server-mode.sh
GOOS=linux GOARCH=amd64 go build ./...
GOOS=darwin GOARCH=arm64 go build ./...
GOOS=windows GOARCH=amd64 go build ./...
```

The full script tests require a functioning npm/npx installation. This host's
copied `~/.local/bin` wrappers cannot resolve `../lib/cli.js`; the existing complete
Node installation is prepended to PATH for verification. No global install or
credential configuration is changed.

macOS `cmd_schema_catalog: signal: killed` reproduced with default builds,
explicit PIE, stripped builds, adhoc signing, and a 512 MiB Go memory limit.
System logs identify AMFI/ASP rejection of the temporary adhoc executable.
Darwin Schema TestMain now uses the normal Go-tool execution path,
`go run -buildmode=pie`, while other platforms retain build-and-exec. The Schema
catalog gate passed with this change. No OS security setting is altered. The platform coverage runner also builds its
single instrumented Darwin executable as PIE and uses the owned repository
runtime workspace for executable artifacts, matching the policy helpers (an
explicit RUNNER_TEMP remains honored). PIE alone and the test2json launcher
still reproduced the temporary-path failure. The final workspace variant passed
three consecutive regression runs; selection, fresh-process batching, and
coverage-union assertions remain unchanged.
OpenHarmony's fake static-ELF test fixtures now explicitly disable NDK provisioning
and invoke the real signer through Go, preserving signature and reproducible
archive checks while avoiding host NDK downloads/temporary signer execution.

The reviewed lexical isolation inventory changes **1053 → 1056**: two socket
unlink sites belong exclusively to listener startup/cleanup, and one MkdirAll
creates validated per-request ephemeral CWD under its owned root. This lexical
inventory is not a substitute for the runtime security tests.

## Final local receipt (2026-12-02, Go 1.26.7, darwin/arm64)

| Check | Final result |
| --- | --- |
| Full requested server/test package scope, `-race -p 2 -timeout=45m` | Exit 0; 10 packages in scope, including no-test scopes. server 76.973s, scripts 307.790s, unit 5.094s; other package cache reuse is preserved in the original output. |
| Complete server suite, verbose race run | Exit 0, 44.546s; 1000 requests, normal 500/500, credential/Trace mismatch 0, goroutine delta 0; both listeners and all FS modes passed. |
| app serve / ExecuteRequest / Phase 2 security regression, race | Exit 0, 16.297s; instrumented sentinel reads 0 and upstream calls 0. |
| Stage 2 production-binary presets | 44 PASS, both UDS/jailed and TCP/disabled; Schema GET, body limits and real SIGTERM drain/exit/socket cleanup included. |
| Build and three-platform compile | Exit 0 for make build and all three requested GOOS/GOARCH combinations. |
| server-isolation / manual Cobra parsing | Exit 0, 1056 reviewed occurrences / one reviewed legacy wiki parser. |
| typed validation / generated drift / Cobra patch | Exit 0; 2116 validation nodes and five runtime extension cases; optional proto subcheck skipped by the script default. |
| Schema catalog | Exit 0, 37 products / 1618 tools; final local run 106.512s. |

The failed temporary-native runs and broken npm/npx PATH attempts are retained
alongside the successful final receipts. They are not counted as passing runs.
