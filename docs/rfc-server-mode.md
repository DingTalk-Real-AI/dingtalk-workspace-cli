# RFC：DWS Server 模式完整技术设计方案

> **目标仓库与分支**：[`dingtalk-workspace-cli`](..) · 分支 `feat/server-mode`（基于 `main` @ `f621116eb`）  
> **配套文档**：[server-mode-verification-and-acceptance.md](acceptance/server-mode.md)（完整验证标准与验收流程）  
> **状态**：设计完成（代码未动，待评审后按 Phase 0 启动）

---

## 一、背景、目标与架构定位

### 1.1 问题背景
当前开源 `dws` 是典型的单次进程 CLI：每次调用都需要重新拉起进程、构建完整 Cobra 命令树、初始化 HTTP 客户端与 TLS 连接、并从进程全局状态（`os.Args`、`os.Getenv`、`os.Stdout/Stderr`、`~/.dws` + OS Keychain）读写上下文。

当 `dws` 面向以下两类高频场景时，单次子进程模式存在明显瓶颈：
1. **沙箱内 Agent `toolCall` 高频调用**：每次 toolCall 拉起子进程造成冷启动与重复 TLS 握手开销；并发 toolCall 难以统一治理超时、限流与脱敏审计。
2. **远程多租户共享服务**：需要同时服务多个用户/Agent 请求，必须严格按请求隔离身份凭证、环境变量、输入输出流与文件系统边界，绝不允许串话或回退读取宿主机登录态。

### 1.2 四种 Server 模式对比与选型结论

| 模式 | 设计思路 | 主要解决的问题 | 与当前目标的关系 |
|---|---|---|---|
| **A. 本地常驻 Daemon** | 单机后台守护进程 + 极薄 CLI Client 转发 | 解决个人本机冷启动慢、TLS/Token 复用 | 未来可作为薄前端复用同一内核 |
| **B. 标准 MCP Server** | 基于 `ResolveSchemaBuild` 暴露 `tools/list` + `tools/call` | 解决 Agent 依赖 Bash 拼命令的问题 | 未来可作为薄前端复用同一内核 |
| **C. 无状态 CLI Execution Server** | 常驻服务接收 `argv / cwd / env` + 请求级凭证，返回 `stdout / stderr / exitCode` | **100% 复用现有 CLI 命令、Pipeline 纠错、Skill 与 `--jq/--format` 能力**，同时做到高并发多租户隔离 | **本期首个交付前端** |
| **D. 内核分层 + 多前端适配** | 先抽离无状态 `ExecutionEngine` + `ExecContext`，上层挂载 CLI / HTTP Server / 未来的 MCP 或 Daemon | 避免一次性硬编码改造，确保 CLI 与 Server 共享同一套校验、安全门禁与错误处理契约 | **本期架构底座** |

### 1.3 已收敛的关键架构决策（ADR）

| 决策项 | 结论 |
|---|---|
| **ADR-1：交付形态** | 单二进制新增 `dws serve` 子命令，核心服务实现在独立包 `internal/server`（后续如需最小镜像可零重复加薄壳 `cmd/dws-server`）。同时支持 TCP HTTP 与 Unix Domain Socket (`--listen unix:///tmp/dws.sock`)。 |
| **ADR-2：文件系统策略** | 通过启动参数 `--fs-mode` 三档可配：`jailed`（沙箱同机，绑定 `--fs-root` 强制防逃逸）、`disabled`（远程无状态，拒绝本地文件读写）、`ephemeral`（单请求临时隔离目录，结束后自动销毁）。 |
| **ADR-3：鉴权与零回退** | 请求级无状态鉴权，凭证统一经 HTTP Header 传入请求级 `AuthContext`；Server 模式恒定 `AllowLocalFallback=false`（Fail-Closed，绝不读取宿主机 Keychain 或 `~/.dws`）。 |
| **ADR-4：命令安全与非交互** | Server 模式恒定 `IsTTY=false`，强制非交互（高危写操作缺少 `--yes` 直接 fail-closed）；默认禁用宿主机状态变更与长连接类命令（`auth login/logout`、`profile`、`upgrade`、`plugin`、`skill`、`completion`、`connect`、`event listen`）。 |
| **ADR-5：CLI 零破坏与 Schema 合规** | 原有 `dws <cmd>` CLI 路径 100% 保持兼容；`dws serve` 作为本地运维控制命令加入 `internal/cli/schema_command_exclusions.go` 的 reviewed exact exclusion，严格满足双向 Schema 完备性门禁。 |

---

## 二、基于 `main`（`f621116eb`）的代码现状量化审计

对 `feat/server-mode`（`main @ f621116eb`）下 `internal/` 全部生产 `.go` 文件扫描结果如下：

### 2.1 进程级耦合量化清单

| 耦合类别 | 命中次数 | 主要分布包 | 风险等级 |
|---|---:|---|---|
| `helpers.deps.Out`（包级全局输出器） | **448 次**（46 文件） | `helpers` | **P0（跨请求 stdout/stderr 串话）** |
| `helpers.deps.Caller`（包级全局调用器） | **234 次**（73 文件） | `helpers` | **P0（跨请求 Token/Flag 串话）** |
| `os.Getenv` / `LookupEnv` / `Environ` | **234 次** | `helpers`(73), `app`(50), `auth`(31), `keychain`(11), `upgrade`(10) | **P0（租户 Env 不可隔离/安全风险）** |
| `os.Stderr` 直写 | **172 次** | `helpers`(123), `app`(24), `generator`(11) | **P0（诊断流混写）** |
| `fmt.Print*`（隐式写 `os.Stdout`） | **125 次** | `app`(112), `pat`(7), `helpers`(6) | **P0（结果流混写）** |
| `os.Args` 直接读取/修改 | **27 次** | `app`(15), `helpers`(9), `pipeline`(2), `testseam`(1) | **P0（并发覆写与路由错乱）** |
| `os.Stdout` / `os.Stdin` 直连 | **21 / 18 次** | `app`, `helpers`, `event`, `cli` | **P0（混流与 TTY 阻塞）** |
| `os.Exit` 运行时调用 | **3 处运行时**（总 11 处含 generator/注释） | `app/signal.go`, `app/audit_command.go`, `clisignal/signal.go` | **P0（单请求拉崩整个 Server）** |
| `os.Getwd` / `filepath.Abs` | **11 / 20 次** | `helpers`(11), `shortcut`(7), `app`(5), `localio`(2) | **P1（无法支持请求级 `cwd`）** |
| 本地文件系统操作 (`os.Open/ReadFile/...`) | **516 次** | `helpers`(211), `upgrade`(52), `shortcut`(42), `app`(42), `auth`(32) | **P1（路径穿越与宿主机落盘）** |

### 2.2 八大核心阻断位点精确代码映射

1. **包级可变依赖与全局超时**
   - [helpers.go](../internal/helpers/helpers.go#L99)：`var deps *Deps` 在 [legacy.go](../internal/app/legacy.go#L109) 构树期被 `helpers.InitDeps(caller)` 覆写；[output.go](../internal/helpers/output.go#L35) 中 `Formatter` 默认绑定 `os.Stdout`/`os.Stderr`。
   - [doc.go](../internal/helpers/doc.go#L49) 的 `var filePutClientTimeout` 在 [root.go](../internal/app/root.go#L1142) 的 `PersistentPreRunE` 中按全局可变变量覆写。
2. **进程级清理误伤并发请求**
   - [root.go](../internal/app/root.go#L1131)：`configureLogLevel` 修改全局 `slog` 级别；
   - [root.go](../internal/app/root.go#L145,L183-L184,L1172)：单次命令结束触发 `CloseFileLogger()`、`CloseAuditSink()`、`StopAllStdioClients()`；
   - [signal.go](../internal/app/signal.go#L22)、[audit_command.go](../internal/app/audit_command.go#L28)、[signal.go](../internal/clisignal/signal.go#L16) 存在运行时 `os.Exit` 调用点。
3. **进程级全局鉴权与 Profile 状态**
   - [profile.go](../internal/profilectx/profile.go#L13) 与 [profiles.go](../internal/auth/profiles.go#L100)：全局 `runtimeProfile` 由 [root.go](../internal/app/root.go#L1002,L1125) 写入。
   - [endpoints.go](../internal/auth/endpoints.go#L272)：`SetClientCredentials` 由 [root.go](../internal/app/root.go#L867,L1070) 写入全局直连凭据。
   - [access_token_resolve.go](../internal/app/access_token_resolve.go#L69)：全局 `runtimeTokenManager` 回退本机 Keychain/`~/.dws`。
   - **可复用基础与缺口**：[runner.go](../internal/app/runner.go#L155,L738) 已实现 `scopedAuthTokenKey` 与 `RunWithToken`，但 `dws api`（[api_command.go](../internal/app/api_command.go#L392)）、`ResolveToolProduct`（[runner.go](../internal/app/runner.go#L200)）、`$corpId` 默认解析（[legacy.go](../internal/app/legacy.go#L137)）尚未接入。
4. **`os.Args` 隐式读取与原地修改**
   - [root.go](../internal/app/root.go#L1403) 的 `normalizeProcessProfileArgs` 原地修改 `os.Args`；多处直接切片 `os.Args[1:]`。
   - [helpers.go](../internal/helpers/helpers.go#L180)（`resolveProductID`）、[helpers.go](../internal/helpers/helpers.go#L1108)（`--yes/-y` 检查）、[markdown.go](../internal/helpers/markdown.go#L420)（`--dry-run` 检查）直接扫描 `os.Args`。
5. **标准流直写**
   - [runner.go](../internal/app/runner.go#L779) dry-run 直写 `os.Stderr`；`helpers` 123 处 `os.Stderr`；`app` 112 处 `fmt.Print*`。
   - **可复用基础**：[emitter.go](../internal/output/emitter.go#L39) 已统一使用 `cmd.OutOrStdout()` / `cmd.ErrOrStderr()`；[cobra.go](../internal/pipeline/cobra.go#L48) 已提供 `RunPreParseArgs(root, engine, rawArgs)`。
6. **环境变量与网络策略安全边界**
   - [corecmd.go](../internal/corecmd/corecmd.go#L1475,L1739,L1841) 直接调 `os.Getenv(flag.EnvVar)`。
   - [policy.go](../internal/netpolicy/policy.go#L39) 已建立“invocation 快照不改全局 transport”的优秀范式，但 Server 模式下**绝不能允许请求 `env` 覆盖 `DWS_PROXY` / `HTTPS_PROXY` / `DWS_CA_BUNDLE` / `DWS_TRUSTED_DOMAINS`**，否则会引入 SSRF / 中间人劫持漏洞。
7. **HTTP 连接池与 Cobra 树生命周期**
   - [client.go](../internal/transport/client.go#L445) 每次 `NewClient` 都创建新 `defaultTransport()`，缺乏跨请求共享的 `*http.Transport` 连接池。
   - Cobra 树本身非并发安全，每次构树如不剥离 `loadPlugins` / `injectStaticServers` / `InitDeps`，会产生竞态与额外开销。
8. **`cwd` 与本地文件系统越权面**
   - [download.go](../internal/localio/download.go#L41,L221) 与 [input.go](../internal/localio/input.go#L60) 直接读 `os.Getwd()`；`helpers` 211 处文件读写未经过统一的 Root Jail 校验。

---

## 三、详细架构与模块设计

### 3.1 总体架构与请求数据流

```mermaid
sequenceDiagram
  autonumber
  participant Caller as Agent / Backend Client
  participant HTTP as internal/server (HTTP / UDS)
  participant MW as Security & Governance Middleware
  participant Eng as app.ExecutionEngine
  participant Tree as Per-Request Cobra Tree + Pipeline
  participant Help as helpers / corecmd / output
  participant Pool as Shared *http.Transport Pool
  participant DT as DingTalk MCP / OpenAPI

  Caller->>HTTP: POST /v1/exec (Headers: Bearer Token + Trace; Body: argv/cwd/env/stdin)
  HTTP->>MW: 解析请求体大小限制 & 并发信号量获取
  MW->>MW: 1. 构造 AuthContext (Fail-Closed)<br/>2. 过滤 Env 白名单 (阻断代理/配置类 Env)<br/>3. 校验 FSContext (jailed/disabled/ephemeral)<br/>4. 校验禁用命令 & 注入超时 Context
  MW->>Eng: Execute(execCtx, ExecRequest)
  Eng->>Tree: 构造无全局副作用 Cobra 树 + 绑定 IOStreams(Buffer)
  Eng->>Tree: pipeline.RunPreParseArgs(root, sharedEngine, argv)
  Eng->>Tree: 再次核验解析后的规范命令路径是否在 Server 禁用表
  Tree->>Help: ExecuteC() (ctx 携带 ExecContext + Per-Request Runner/Flags)
  Help->>Pool: 借用进程共享 *http.Transport (浅拷贝 AuthToken/Headers/Timeout)
  Pool->>DT: HTTPS Keep-Alive 调用
  DT-->>Pool: 响应
  Pool-->>Help: 返回业务结果
  Help-->>Tree: 写入 cmd.OutOrStdout() / cmd.ErrOrStderr() (请求级 Buffer)
  Tree-->>Eng: 返回 error & ResultStore 状态
  Eng-->>HTTP: 组装 ExecResponse{exit_code, stdout, stderr, command_path, duration_ms}
  HTTP-->>Caller: HTTP 200 (业务结果与 exit_code) + 结构化脱敏审计日志
```

### 3.2 核心包设计

#### 3.2.1 `internal/execctx`（新增：零循环依赖的请求上下文包）
> **包边界硬约束**：仅依赖 Go 标准库，禁止导入 `internal/app`、`internal/cli`、`internal/corecmd`、`internal/helpers` 或 `cobra`，从而允许所有层级自由消费。

```go
package execctx

type ExecutionMode string

const (
	ModeCLI    ExecutionMode = "cli"
	ModeServer ExecutionMode = "server"
)

type FSMode string

const (
	FSModeHostNative FSMode = "host-native" // 仅 CLI 默认使用
	FSModeJailed     FSMode = "jailed"      // 沙箱同机：绑定 AllowedRoot 防逃逸
	FSModeDisabled   FSMode = "disabled"    // 远程无状态：禁止任何本地文件读写
	FSModeEphemeral  FSMode = "ephemeral"   // 单请求临时目录：结束后自动清理
)

type IOStreams struct {
	In    io.Reader
	Out   io.Writer
	Err   io.Writer
	IsTTY bool
}

type AuthType string

const (
	AuthTypeNone  AuthType = ""
	AuthTypeOAuth AuthType = "oauth"
	AuthTypePAT   AuthType = "pat"
	AuthTypeApp   AuthType = "app"
)

type AuthContext struct {
	Type               AuthType
	AccessToken        string // OAuth 或 PAT Bearer Token
	ClientID           string // App 直连模式（可选）
	ClientSecret       string // App 直连模式（可选）
	CorpID             string // 替代本机 profiles.json 的 $corpId 解析
	UserID             string // 可选身份上下文（审计与默认参数）
	LoginRegion        string // 可选区域路由
	AllowLocalFallback bool   // CLI=true, Server=false (Fail-Closed 铁律)
}

type TraceContext struct {
	RequestID    string
	AgentName    string
	AgentHost    string
	AgentProduct string
	TraceID      string
	SessionID    string
	MessageID    string
}

type EnvLookup func(key string) (string, bool)

type FSContext struct {
	Mode        FSMode
	WorkDir     string // 请求声明的 cwd
	AllowedRoot string // Mode=jailed/ephemeral 时的绝对根边界
}

type Context struct {
	Mode               ExecutionMode
	IO                 IOStreams
	Auth               AuthContext
	Trace              TraceContext
	FS                 FSContext
	Env                EnvLookup
	FilePutTimeout     time.Duration // 替代 helpers.filePutClientTimeout 全局变量
	CommandPolicyCheck func(canonicalCLIPath string) error
}
```

关键方法约定：
- `With(ctx, *Context) context.Context` / `From(ctx) (*Context, bool)`
- `LookupEnv(ctx, key) (string, bool)`：在 `ModeServer` 下仅调用 `ec.Env`（绝不回退 `os.LookupEnv`）；在 `ModeCLI` 或未注入时回退 `os.LookupEnv`。
- `IsServerMode(ctx) bool` / `IsInteractive(ctx) bool`：在 `ModeServer` 下 `IsInteractive` 恒定返回 `false`。
- `ResolvePath(ctx, rawPath string) (string, error)`：
  - `FSModeHostNative`：保持原 CLI 语义（基于 `os.Getwd()`）；
  - `FSModeDisabled`：直接返回结构化验证/权限错误（`FS_ACCESS_DISABLED`）；
  - `FSModeJailed` / `FSModeEphemeral`：
    1. 将 `rawPath` 以 `WorkDir` 为基准拼接为绝对路径；
    2. 对目标路径（或其最近已存在祖先目录）执行 `filepath.EvalSymlinks` 解析真实物理路径；
    3. 断言真实路径与 `AllowedRoot` 的真实路径满足 `rel, err := filepath.Rel(realRoot, realTarget)` 且 `!strings.HasPrefix(rel, "..")` 且 `rel != ".."`；
    4. 任意越界、空路径、符号链接逃逸立即拒绝，返回 `FS_PATH_OUT_OF_BOUNDS`。

#### 3.2.2 `internal/app`：进程级只读基座 vs 请求级执行引擎
将当前 `internal/app/root.go` 拆分为两个清晰的生命周期对象：

1. **`ServerRuntime`（进程启动期构造一次，运行期严格只读并发安全）**：
   - `SharedTransport *http.Transport`：统一配置 `MaxIdleConns=256`、`MaxIdleConnsPerHost=64`、`IdleConnTimeout=90s`、`TLSHandshakeTimeout=10s`、`ExpectContinueTimeout=1s`，严格沿用宿主机可信 `netpolicy`（不接受请求 `env` 篡改）。
   - `PipelineEngine *pipeline.Engine`：只读复用 PreParse 参数纠错与别名归一化规则。
   - `SchemaCatalog`：启动期预热或按需 `sync.Once` 组装只读 Schema（同时服务 `GET /v1/schema` 与 `ResolveMeta`）。
   - `StaticServersInitialized`：启动期执行一次 `injectStaticServers()` 与 `ensureCorpIDRuntimeDefault()`（升级为优先读 `execctx.Auth.CorpID`），运行期冻结。
   - `Logger *slog.Logger` / `AuditSink audit.Sink`：进程级生命周期，由 `ServerRuntime.Close(ctx)` 在优雅停机时统一刷盘关闭，单次请求永不关闭。

2. **`ExecuteRequest(ctx context.Context, req ExecRequest) ExecResponse`（请求级执行入口）**：
   - 接收独立 `req.Argv`、`req.ExecCtx`（含隔离 `bytes.Buffer` 或受限写入器 `limitedBuffer`，防单请求 OOM）；
   - 构造无全局副作用的请求级命令树 `newRequestRootCommand(ctx, runtime, flags, runner)`：
     - **不调用** `loadPlugins()`、`injectStaticServers()`、`helpers.InitDeps()`、`authpkg.SetRuntimeProfile()`、`authpkg.SetClientCredentials()`、`configureLogLevel()`；
     - 在 `root.SetIn/SetOut/SetErr` 绑定本次请求的 `IOStreams`；
     - 在 `ctx` 中注入本次请求专属的 `ToolCaller`、`GlobalFlags`、`ResultStore`、`ExecContext`；
   - 执行两阶段命令策略拦截：
     1. **Pre-Parse 前粗检**（防止禁用命令进入重初始化路径）；
     2. **Pre-Parse 后精检**：通过 `pipeline.RunPreParseArgs(root, runtime.PipelineEngine, argv)` 归一化别名/纠错后，对最终解析出的规范命令路径 `target.CommandPath()` 做权威策略检查（解决别名绕过，例如命令缩写/别名绕过禁用表）。
   - 全链路 `recover()` 捕获 panic，隔离为单请求 `exit_code=5` 响应，绝不拉崩进程。
   - **CLI 兼容保证**：`app.ExecuteWithTelemetry()` 保持对外签名与行为完全不变，内部逐步收敛复用核心管线。

#### 3.2.3 `internal/helpers` 并发安全改造策略（低风险分步收口）
1. **`deps.Caller`（234 处，73 文件）—— 代理层一步隔离**：
   - 将 `helpers.deps.Caller` 在初始化时包装为 `contextAwareToolCaller`：
     - 每次 `CallTool(ctx, ...)` / `CallReadTool(ctx, ...)` / `AccessToken(ctx)` 优先从 `ctx` 读取请求级 `edition.ToolCaller`；
     - 仅在 `ctx` 无注入（如历史单元测试）时回退静态默认实例；
     - 对 `Format()` / `DryRun()` / `Fields()` / `JQ()` 等无 `ctx` 方法，在 `helpers.Out(cmd)` 与执行边界统一改为从 `cmd.Context()` 读取请求级 `GlobalFlags`。
2. **`deps.Out`（448 处，46 文件）—— 按产品分批收口**：
   - 新增 `helpers.Out(cmd *cobra.Command) *Formatter`：直接基于 `cmd.OutOrStdout()`、`cmd.ErrOrStderr()` 以及 `cmd.Context()` 中的请求级 filter 配置（`--jq`/`--fields`/`--format`）创建轻量值对象，零全局状态；
   - 按产品目录分批将 `deps.Out` 替换为 `helpers.Out(cmd)`（46 个文件可按 4~5 个 PR 渐进合入，每个 PR 独立跑通单测）；
   - 保留 `helpers.deps` 仅作为向后兼容层，待 46 个文件归零后彻底移除或锁定为只读测试桩。
3. **清理 `helpers` 剩余 4 处显式全局耦合**：
   - `helpers.resolveProductID()`（[helpers.go#L180](../internal/helpers/helpers.go#L180)）：改为从 `cmd.CommandPath()` 或 `ctx` 解析 product ID，不再扫描 `os.Args`；
   - `--yes/-y` 检查（[helpers.go#L1110](../internal/helpers/helpers.go#L1110)）：改为读取命令 flag 或 `ctx` 中的 parsed argv；
   - `--dry-run` 检查（[markdown.go#L420](../internal/helpers/markdown.go#L420)）：改为读取请求级 `GlobalFlags.DryRun`；
   - `filePutClientTimeout`（[doc.go#L49](../internal/helpers/doc.go#L49)）：改为从 `execctx.From(ctx).FilePutTimeout` 读取。

#### 3.2.4 `internal/server` HTTP / UDS 协议与治理规范

##### 1. 启动命令与参数
```bash
dws serve \
  --listen 127.0.0.1:8080 \           # 或 unix:///tmp/dws.sock
  --fs-mode disabled \                # jailed | disabled | ephemeral (默认 disabled，安全优先)
  --fs-root "" \                      # --fs-mode=jailed 时必填且必须为已存在的绝对目录
  --max-concurrency 64 \              # 最大并发执行请求数（超限返回 HTTP 429）
  --default-timeout 30s \             # 单请求默认超时
  --max-timeout 5m \                  # 单请求允许的最大超时上限
  --max-request-bytes 4194304 \       # 请求体上限（含 stdin，默认 4 MiB）
  --max-output-bytes 16777216 \       # 单请求 stdout/stderr 各自上限（默认 16 MiB，超出截断并标记 truncated=true）
  --shutdown-timeout 15s \            # SIGTERM 优雅停机等待在途请求完成时间
  --allow-commands ""                 # 可选：显式放行/收窄允许的命令前缀白名单
```

##### 2. 端点契约

| 方法与路径 | 用途 | 鉴权要求 |
|---|---|---|
| `POST /v1/exec` | 同步执行一条 `dws` 命令（透传 `argv/cwd/env/stdin`），返回 `stdout/stderr/exit_code` | 请求级 `Authorization` / `X-Dws-*`（业务命令必传；`--help`/`--version`/`schema` 等纯本地只读元数据命令可匿名） |
| `GET /v1/schema` | 返回只读 `SchemaRegistry`（支持 `?product=...&path=...` 查询参数），复用 `ResolveSchemaBuild` | 匿名或网关侧控制 |
| `GET /healthz` | 存活探针（Liveness） | 匿名 |
| `GET /readyz` | 就绪探针（Readiness：静态路由、Pipeline、Schema 缓存初始化完成且未进入 draining 状态） | 匿名 |

##### 3. `POST /v1/exec` 详细请求与响应契约

**请求 Header**：
- `Authorization: Bearer <token>`（必填，业务调用的 OAuth Token 或 PAT）
- `X-Dws-Auth-Type: oauth | pat | app`（默认 `oauth`）
- `X-Dws-Client-Id` / `X-Dws-Client-Secret`（仅 `X-Dws-Auth-Type: app` 时使用，如 `dws api` 直连场景）
- `X-Dws-Corp-Id`（可选，供 `$corpId` 等运行时默认解析使用）
- `X-Dws-User-Id`（可选，用于脱敏审计关联）
- `X-Dws-Login-Region`（可选，覆盖默认区域网关路由）
- `X-Dingtalk-Agent` / `X-Dingtalk-Trace-Id` / `X-Dingtalk-Session-Id` / `X-Dingtalk-Message-Id` / `X-Dws-Agent-Host` / `X-Dws-Agent-Product`（可选，映射到上游 MCP 请求头）

**请求 Body (`application/json`)**：
```json
{
  "argv": ["calendar", "event", "list", "--start", "2026-12-02", "-f", "json"],
  "cwd": "/workspace/session-01",
  "env": {
    "DINGTALK_AGENT": "agent-sandbox",
    "DWS_RUNTIME_CONTENT_SCAN": "true"
  },
  "stdin": "",
  "timeout_ms": 30000
}
```

**响应 Body (`application/json`)**：
```json
{
  "request_id": "req_01j9...",
  "command_path": "dws calendar event list",
  "exit_code": 0,
  "stdout": "{...}",
  "stderr": "",
  "stdout_truncated": false,
  "stderr_truncated": false,
  "error_type": "",
  "duration_ms": 38
}
```

##### 4. HTTP 状态码与 CLI `exit_code` 分层映射（关键设计！）
为了不混淆“HTTP 传输/网关拒绝”与“CLI 命令自身的业务退出码”，采用清晰的两层语义：
- **HTTP 200 OK**：命令已进入 `ExecutionEngine` 执行完毕（无论命令 `exit_code` 是 `0`、`2` 鉴权错误、`3` 参数校验错误、`4` 业务失败还是 `5` 内部错误），调用方统一读取响应体中的 `exit_code`、`stdout`、`stderr` 与 `error_type`，与本地调用 `dws` 体验完全一致。
- **HTTP 400 Bad Request**：JSON 协议体非法、`argv` 为空、`timeout_ms` 非法。
- **HTTP 403 Forbidden**：命中 Server 禁用命令清单，或 `argv` 中违规夹带明文敏感参数（如 `--token` / `--client-secret` 在严格模式下被拒）。
- **HTTP 413 Payload Too Large**：请求体超过 `--max-request-bytes`。
- **HTTP 429 Too Many Requests**：超过 `--max-concurrency` 并发上限。
- **HTTP 503 Service Unavailable**：服务正在优雅停机（draining）或尚未就绪。
- **HTTP 504 Gateway Timeout**：超过请求超时预算且命令被强制取消（响应体仍尽可能返回已采集的 `stderr` 与 `exit_code=124` / timeout 标记）。

##### 5. Env 白名单与黑名单安全矩阵
- **显式禁止请求 `env` 覆盖（Hard Deny，强制忽略或报错）**：
  - 网络与信任根：`DWS_PROXY`、`DWS_NO_PROXY`、`DWS_CA_BUNDLE`、`HTTP_PROXY`、`HTTPS_PROXY`、`NO_PROXY`、`ALL_PROXY`、`DWS_TRUSTED_DOMAINS`、`DWS_ALLOW_HTTP_ENDPOINTS`
  - 宿主机路径与存储：`HOME`、`USERPROFILE`、`XDG_CONFIG_HOME`、`DWS_CONFIG_DIR`、`DWS_CACHE_DIR`、`DWS_KEYCHAIN_*`、`PATH`
  - 进程级敏感凭据：`DWS_TOKEN`、`DWS_CLIENT_ID`、`DWS_CLIENT_SECRET`（凭证必须走 Header，禁止混入 `env`）
- **允许透传的请求级 `env` 白名单（Allowlist）**：
  - Agent/链路标识：`DINGTALK_AGENT`、`DINGTALK_TRACE_ID`、`DINGTALK_SESSION_ID`、`DINGTALK_MESSAGE_ID`、`DWS_AGENT_HOST`、`DWS_AGENT_PRODUCT`、`DWS_SESSION_ID`、`DWS_CHANNEL`
  - 安全与输出行为：`DWS_RUNTIME_CONTENT_SCAN`、`DWS_RUNTIME_CONTENT_SCAN_ENFORCE`、`DWS_RUNTIME_CONTENT_SCAN_REPORT`、`DWS_LANG`、`LANG`、`NO_COLOR`、`TZ`
  - 各命令声明在 `corecmd.FlagSpec.EnvVar` 中的**经评审业务参数环境变量**（仅限于已注册的非敏感业务 flag env）。

##### 6. Server 默认禁用命令清单（Exact Command Path Policy）
默认禁止以下宿主机管理、交互式登录与长驻型命令进入执行：
- 鉴权/账号落盘类：`auth login`、`auth logout`、`auth export`、`auth import`、`auth reset`、`auth migrate-keychain`、`auth exchange`（默认禁用，按需显式配置开启）、`profile`（及其全部子命令）
- 宿主机软件与插件管理类：`upgrade`、`plugin`（全部子命令）、`skill`（全部子命令）、`config`（全部子命令）、`cache`（写操作）、`completion`、`serve`（禁止递归调用自身）
- 长驻监听/守护进程类：`event listen`、`dev connect`（及其全部子命令）

---

## 四、分阶段实施路线图与任务拆解

| 阶段 | 核心目标 | 主要涉及模块与文件 | 预计工作量 | 关键风险与缓解 |
|---|---|---|---|---|
| **Phase 0**<br>基线度量与门禁冻结 | 1. 落地构树与并发基准测试，量化 `NewRootCommand` 耗时与内存<br>2. 新增 `scripts/policy/check-server-isolation.sh` 锁死 OS 全局耦合基线 | `docs/rfc-server-mode.md`<br>`docs/acceptance/server-mode.md`<br>`internal/app/server_readiness_bench_test.go`<br>`scripts/policy/check-server-isolation.sh` | 0.5~1 周 | 风险：业务 PR 同步增长全局耦合<br>缓解：优先合并 Phase 0 静态门禁卡口 |
| **Phase 1**<br>内核上下文与 P0 全局解耦 | 1. 新增 `internal/execctx`<br>2. 抽取 `app.ServerRuntime` 与 `app.ExecuteRequest`<br>3. `helpers.deps.Caller` 代理收口 + `deps.Out` 分批迁至 `helpers.Out(cmd)`<br>4. 清理 `os.Args`（`root.go`/`helpers.go`/`markdown.go`）、`filePutClientTimeout` 与运行时 `os.Exit` | `internal/execctx/*`（新增）<br>`internal/app/root.go`, `legacy.go`, `signal.go`, `audit_command.go`<br>`internal/helpers/helpers.go`, `output.go`, `doc.go`, `markdown.go` + 46 个产品 helper 文件 | 2~3 周 | 风险：46 个文件改动面大<br>缓解：按产品域拆 4~5 个独立小 PR，每个 PR 跑通 `go test -race` |
| **Phase 2**<br>无状态 Auth + Env/FS 严格隔离 | 1. `execctx.AuthContext` 全覆盖（`runner.go`、`api_command.go`、`legacy.go` `$corpId`、`ResolveToolProduct`）+ Fail-Closed 零回退<br>2. `corecmd`/`app`/`auth`/`transport` 接入 `execctx.LookupEnv`<br>3. `localio` 与文件命令接入 `execctx.ResolvePath`（`jailed`/`disabled`/`ephemeral`）<br>4. `transport.NewClient` 支持注入共享 `*http.Transport` | `internal/app/runner.go`, `api_command.go`, `access_token_resolve.go`<br>`internal/corecmd/corecmd.go`<br>`internal/localio/download.go`, `input.go`, `upload.go`<br>`internal/transport/client.go`<br>`internal/auth/*` | 1.5~2 周 | 风险：遗漏某条隐蔽回退本地 Keychain 的支路<br>缓解：在 CI 跑哨兵凭证负向测试，命中即失败 |
| **Phase 3**<br>`dws serve` 服务与并发压测交付 | 1. 实现 `internal/server`（HTTP/UDS、`POST /v1/exec`、`GET /v1/schema`、健康探针、治理中间件、优雅停机）<br>2. 挂载 `dws serve` 并在 `internal/cli/schema_command_exclusions.go` 添加 `"serve"` 排除项<br>3. 落地高并发 `-race` 多租户交叉隔离与安全红线测试套件 | `internal/server/*`（新增）<br>`internal/app/serve_command.go`（新增）<br>`internal/cli/schema_command_exclusions.go`<br>`test/server_isolation_test.go`（新增） | 1~2 周 | 风险：高并发下 Cobra 构树延迟偏高<br>缓解：基于 Phase 0 基准数据决定是否启用预构建 Pool |
| **Phase 4**<br>长尾清零与多前端扩展（按需） | 1. 清理剩余 `helpers` `os.Stderr`（123 处）与 `app` `fmt.Print*`（112 处），将隔离门禁基线清零<br>2. 按压测结果落地构树优化（如 Resettable Pool）<br>3. 按需扩展流式 NDJSON 输出、UDS 本地 Daemon 或 MCP Streamable HTTP 前端 | `internal/helpers/*`, `internal/app/*`, `internal/server/*` | 按需迭代 | 风险：与 CLI 完整树契约冲突<br>缓解：严守 `AGENTS.md`，CLI 路径永不做按需裁剪 |
