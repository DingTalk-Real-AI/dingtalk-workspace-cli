# Runtime context

DWS embeds runtime payload `20261216` in its single executable.
Five libraries and three platform-specific `skt.bin` configurations cover macOS,
Linux and Windows on amd64/arm64; macOS shares a universal library. Each target
bundle contains its library, configuration and a format-3 manifest pinning both
SHA-256 digests. Payload slots reserve 2 MiB on macOS/Linux and 8 MiB on Windows,
including headroom for signed libraries. Neither `ps/` nor Win32 is distributed.
Resource provenance and redistribution terms are recorded in the
[payload notice](../third_party/runtimepayload/20261216/NOTICE.md).

A payload digest change upgrades owned resources and selects a new cache root.
Source generation, installation, release injection and macOS signing all carry
the configuration checksum forward. Signing updates only the library checksum;
the configuration remains the platform-specific provider resource.

## Materialization and recovery

The loader resolves the executable's symbolic links before choosing its parent
directory. Homebrew therefore uses the real binary in `libexec`, not the link in
`bin`. It never selects the process working directory.

```text
<resolved-executable-directory>/
  dws (or dws.exe)
  <platform-library>
  skt.bin
  .dws-runtime-manifest.json
  .dws-runtime.lock
```

A nonblocking cross-process lock serializes adjacent publication. For an existing
ready bundle with the same payload digest, DWS reads the trusted manifest directly
from the verified embedded archive, compares it with the ownership record, and
checks every published resource once. Reuse does not create a staging directory
or extract another copy of the payload.

Installation and repair extract the embedded container into a hidden temporary
directory beside the executable. The dedicated ownership manifest reserves the fixed resource
names before publication (`pending`) and commits the verified result afterward
(`ready`). Existing valid resources are reused. Owned, interrupted or damaged
resources can be repaired; unknown files and symbolic links are never replaced.
Valid format-1 ownership records from `20260825` and `20260908` authorize a
library upgrade. Format-2 records from `20260909` also authorize a library
upgrade, but neither old format owns the new `skt.bin` name. If that name already
exists without format-3 ownership, DWS uses cache and preserves the file. Their old `ps/` directories are left untouched: this version
does not publish, traverse, hash, repair, or require those files.
Interrupted staging directories are not load sources.

If the directory cannot be resolved or written, another publisher holds its
lock, or publication fails (including a loaded Windows DLL), DWS uses a verified
content-addressed cache:

```text
<user-cache>/dws/runtime-context/20261216/<payload-sha256>/
```

Both paths compare the manifest with the embedded bundle and verify both library and configuration
checksums before returning a library. A cache cannot authorize replacement bytes
by changing its own manifest. Dedicated build/cache roots contain exactly those three files; adjacent
publication preserves unrelated files beside the executable. Previous-version caches are left
alone and are not used. Failure of both locations leaves the context unavailable
without blocking login or business requests.

```mermaid
flowchart TD
    A[20261216 library, skt.bin and format-3 manifest] --> B[Resolve executable symlinks]
    B --> C[Lock and verify existing adjacent resources]
    C --> L{Ready payload digest and resources match embedded bundle?}
    L -- Yes --> F[Load verified library]
    L -- No --> M[Stage, verify and publish owned resources]
    M --> D{Publication succeeds?}
    C -- Conflict or lock failure --> E[Verify and materialize private cache]
    D -- Yes --> F
    D -- No --> E[Verify and materialize private cache]
    E --> F
    E -- Failure --> G[Continue without context]
    F --> H[Initialize once and retain immutable Result]
    H --> I[Redacted doctor diagnostics]
    H --> J[Existing business request header]
    H --> K[Browser and manual login URLs]
```

## Login authorization URLs

`Result.AttachToURL(rawURL string) (string, bool)` attaches `callerUmt` and
`caller=dws` together only when the context is ready and its value is valid.
It uses URL encoding, preserves other query parameters and fragments, and
replaces duplicate parameters with one value each. Invalid HTTP(S) URLs or an
unavailable context return the original URL and `false`.

OAuth's initial browser URL, terminal manual link, and `/api/status`
reauthorization URL use one snapshot. The page consumes the complete
`authorizeUrl` directly. CLI locale selection does not add a `lang` query
parameter to login URLs, including displayed manual links and `--no-browser`.
Device Flow resolves one snapshot before its retry
loop and reuses it for up to three attempts. Both displayed verification URLs
include the parameters; the complete link is also used for automatic browser
launch. This applies to `--no-browser` as well. The original verification
response remains unchanged for polling and token exchange.

Device instructions show the authorization code and expiry together, followed
by the complete link and then the manual-entry link when available. Each URL
occupies its own unstyled logical line outside any frame. Terminal soft wrapping
keeps long links readable without adding hard breaks or truncating parameters.

The terminal intentionally includes the runtime value in copyable manual login
links when initialization succeeds. SDK failure or invalid URLs keep the
original links. Diagnostic logs use original URLs; browser-launch errors
report a neutral category instead of the launcher's error text. The private
value is not persisted as application state or exposed by a token getter.
Doctor reports only state, payload version, length and a short fingerprint.

Callback and redirect URIs, device-code requests, polling, token exchange and
refresh do not receive these query parameters. Login links retain their existing
`callerUmt` behavior; `agent_id`, `os` and `execution_mode` are never added to them.

## Runtime snapshot integration

The runtime payload supplies an immutable process-scoped snapshot. Collection
runs once in the original CLI process, with a bounded deadline; private workers
do not recollect it. Failed or late results do not block command execution.
Native resources are released after copying, and snapshot readers receive
defensive copies.

Ordinary business requests use a `1.5s` wait budget (`Resolve`), while
interactive login (`ResolveWithTimeout(LoginTimeout)`) and `dws doctor`
(`ResolveFresh(DoctorTimeout)`) retain a `3s` UMID budget. Within `Resolve` and
`ResolveWithTimeout`, UMID initialization and host-agent resolution run
concurrently: host-agent resolution starts immediately in a single background
goroutine (so process-ancestry enumeration and local cache lookup never delay
UMID startup), checks the local cache (~0.2ms), and on a cache miss runs a
single native collection; once UMID returns, host-agent resolution waits only
for the remaining portion of the `50ms` (`agentBusinessBudget`) window (or
reads non-blockingly when UMID already consumed at least `50ms`), collecting
any snapshot that completed during the UMID wait with zero extra latency before
releasing the business or login request with `agent_id=0`.
Background native collection is not cancelled on that short wait: if it
finishes while the CLI process is still alive (for example during a business
HTTP round trip), it atomically writes the valid `StateReady` or `AgentUnknown`
snapshot to the local `24h` cache and publishes it so later reads in the same
process—including detached telemetry before exit via `ResolveAgent`'s `3s`
wait—receive the completed snapshot. On Windows, the UMID loader and host-agent
collector share a reference-counted `SKILLTRACE_CONFIG` environment scope
around the first `LoadLibrary` and native collection calls: concurrent callers
targeting the same `skt.bin` proceed without blocking one another, and the
original environment value is restored only after the last active caller exits.
On Unix (macOS and Linux), both the UMID loader and host-agent collector pass
through a single mutex-guarded, process-scoped initialization before loading
the native library or starting native background threads: `SKILLTRACE_CONFIG`
is synchronized once to both Go's environment and libc `environ` (only when the
adjacent `skt.bin` exists and differs from the current value) and is never
unset during process execution, eliminating concurrent `setenv`/`unsetenv` vs.
`getenv` races with native background threads without changing lightweight
commands or delaying the `50ms` business wait window.
`dws doctor` (`ResolveFresh`) waits concurrently up to
`max(timeout, 6s)` (`doctorAgentTimeout`) for host-agent collection so slow
hosts can complete a full signature check and warm the local `24h` cache in one
run. Built-in MCP requests and trusted-gateway `mcp-meta` discovery calls start
runtime context resolution asynchronously before local auth snapshot resolution
(`runnerResolveAuthSnapshot`) so healthy invocations overlap native runtime
initialization with local credential/Keychain lookup and identity header
assembly, while keeping plugins, runner calls, `--dry-run`/`--mock`, and
untrusted custom endpoints isolated. Trusted-gateway published MCP calls
continue to run runtime context resolution concurrently with identity header
resolution without leaking Agent metadata or delegator headers.

Within a single CLI process, successful payload library location
(`resolveLibraryPath`) is shared across `defaultProvider` and
`defaultAgentProvider` via an in-process mutex-guarded cache (failures are not
cached so later calls can still retry), avoiding duplicate SHA-256 and archive
verification when host-agent cache misses.

Host-agent snapshots (`full_info=0`) are cached under
`<user-cache>/dws/runtime-context/agent-cache/<payload-version>/` with a `24h`
TTL (always enforced strictly from the JSON `created_at_unix` timestamp),
`os.CreateTemp` + `0600` atomic writes, symlink rejection (`Lstat`), and
bounded pruning (64 entries). Process ancestry collection walks up to 16 levels starting from the current
CLI process's own `StartTime` as the first-hop baseline and halts immediately
if any parent's start time is newer than its child's, preventing reused PIDs
from injecting unrelated ancestors (a reused first-hop parent PID abandons the
cache path and falls back directly to native collection). If either side's
`StartTime` is `0` (unavailable), that hop's time check is skipped
conservatively; if a system wall-clock rollback occurs on platforms using
wall-clock start times (Windows/macOS), a child may appear older than its
parent and conservatively truncate or bypass cache rather than reusing a
potentially mismatched cache entry. Cache keys normalize
away immediate transparent passthrough launchers—common shells, `conhost`,
`openconsole`, `winpty-agent`, `winpty`, `git-bash`, `git-cmd`, plus `env`,
`timeout`, `gtimeout`, `nice`, `nohup`, `time`, `xargs`, `stdbuf`, and
`setsid`—and cap the normalized chain at 6 entries so extra outer wrappers do
not drift the key or evict the matched host ancestor. When a `StateReady`
snapshot reports a matched host `process.pid` ancestor, writes anchor to that
host ancestor chain while also storing the caller's normalized chain key;
`AgentUnknown` writes skip only transparent passthrough wrappers. Cache lookups
walk outward strictly through the transparent wrapper allowlist and stop
immediately at any non-wrapper process, ensuring newly launched or sibling
agents sharing a terminal or host parent never reuse a prior `AgentUnknown` or
foreign agent entry. On Windows, cache reads and atomic renames retry transient
`ERROR_SHARING_VIOLATION` / `ERROR_ACCESS_DENIED` conflicts up to 3 times
(`2ms`/`5ms`/`10ms`), valid entries whose `State` and `AgentID` match and still
have more than `12h` of TTL remaining skip redundant overwrites, and cache hits
older than `1h` by `ModTime` refresh file `ModTime` (best-effort) so active
hot keys survive LRU pruning without extending their `24h` TTL.

To prevent repeated stalls when remote initialization fails persistently,
transient failures (`callback_failed`, `initialization_timeout`,
`invalid_value`, and `initialization_rejected`) record exponential cooldown
metadata (`1m -> 5m -> 15m -> 1h`) in
`<user-cache>/dws/runtime-context/umid-backoff.json`. The file stores only
non-sensitive metadata (format version, payload version, failure count, retry
timestamps, and last failure category/code) and never persists token values or
fingerprints. Local load/location errors do not enter backoff. Healthy steady
state performs no disk writes when no backoff file is present. Backoff records
invalidate automatically on payload version upgrades or abnormal clock rollbacks
exceeding `1h`, and `dws doctor` bypasses active cooldowns via `ResolveFresh`
and clears the backoff file upon recovery.

Built-in business requests receive a compact, bounded runtime extension.
Existing authorization identifiers and login-link behavior are preserved.
Independent runtime outcomes do not discard one another, and an existing valid
runtime value takes precedence when the extension reaches its size limit.
Plugin isolation and metadata-discovery boundaries remain unchanged.

Detached reporting carries the bounded runtime object and collection status
from the original CLI. The worker does not inspect its own process ancestry.
The object can contain process and environment metadata; base tracker switches
do not filter this separate object. Invalid or oversized results are omitted
without dropping the base event. Existing opt-out behavior still prevents
telemetry transmission. Complete runtime objects are not written to ordinary
logs, terminal diagnostics or identity files.

## Validation

Run runtime context, payload, telemetry and command integration tests, the
six-target CGO-disabled builds, payload integrity and embedded-asset drift
checks, and installation/signing script regression tests.
Native behavior must also be verified on each supported platform;
cross-compilation alone does not prove execution. Remote ingestion and
server-side extraction are separate validations. Official platform signing
remains part of the release pipeline.
