# DWS Server 模式验证标准与端到端验收流程

> **适用仓库与分支**：[`dingtalk-workspace-cli`](../..) · `feat/server-mode`（基于 `main` @ `f621116eb`）  
> **配套技术方案**：[rfc-dws-server-mode.md](../rfc-server-mode.md)  
> **核心原则**：任何阶段声称“可合入”或“可交付”，必须同时满足**自动化证据闭环 + 安全红线零例外 + 验收证据与当前 Commit SHA 一一对应**。

---

## 一、质量总纲与六大验证维度

| 维度 | 核心验证目标 | 判定级别 |
|---|---|---|
| **1. CLI 契约等价与零回归** | 现有 `dws` 命令行行为、错误分类、退出码、Schema 表面 100% 零破坏；同命令在 `dws <argv>` 与 `POST /v1/exec` 下结果语义等价 | **Blocker（一票否决）** |
| **2. 并发零串话与无竞态** | 高并发多租户混合执行下，不同请求的 Token、CorpID、Env、CWD、stdout/stderr 严格隔离，`go test -race` 零竞态 | **Blocker（一票否决）** |
| **3. 安全与权限隔离（Fail-Closed）** | 绝不回退读取宿主机 Keychain/`~/.dws`、绝不被请求 Env 篡改代理/信任根、绝不发生文件系统路径穿越、绝不泄露明文凭证 | **Blocker（一票否决）** |
| **4. 故障域与非交互保护** | 单请求 panic / 超时 / 超大输出 / 缺少确认标志绝不拉崩或卡死 Server，绝不影响其他并发在途请求 | **Blocker（一票否决）** |
| **5. 性能与长稳资源达标** | 相比单次 `exec.Command("dws")` 显著降低延迟并复用上游 HTTPS 长连接；长稳压测无内存、Goroutine、FD 泄漏 | **Major（发布前必达）** |
| **6. 开源仓既有 CI 门禁合规** | Schema 双向完备性、Typed Validation Errors、Generated Drift、Manual Cobra Parsing、跨平台编译全绿 | **Blocker（一票否决）** |

---

## 二、分阶段退出门禁（Phase 0 ~ Phase 4 Exit Criteria）

每一阶段开发完成前，必须全部通过对应阶段的退出门禁，才允许合入或进入下一阶段：

| 阶段 | 必须产出的验证资产 | 硬性退出标准（Exit Criteria） |
|---|---|---|
| **Phase 0**<br>基线度量与门禁冻结 | 1. `internal/app/server_readiness_bench_test.go`<br>2. `scripts/policy/check-server-isolation.sh` + 基线清单 | 1. 输出真实 `BenchmarkNewRequestRootCommand` / `BenchmarkExecuteDryRun` 的 `ns/op`、`B/op`、`allocs/op` 数据<br>2. `check-server-isolation.sh` 运行退出码 0，且人为插入 1 处新 `os.Stdout`/`os.Getenv` 时能稳定报红拦截 |
| **Phase 1**<br>内核上下文与 P0 全局解耦 | 1. `internal/execctx/*_test.go`<br>2. `internal/app/execute_request_test.go`<br>3. `internal/helpers/*` 并发输出单测 | 1. `helpers.deps.Out`（448 处）与运行时 `os.Args`（27 处）、运行时 `os.Exit`（执行路径）全部清零并更新隔离基线<br>2. 50 并发调用 `app.ExecuteRequest` 在 `go test -race` 下 0 竞态、0 输出串话<br>3. 全量 `DWS_PACKAGE_VERSION=0.0.0-test go test ./...` 全绿 |
| **Phase 2**<br>无状态 Auth + Env/FS 隔离 | 1. 哨兵凭证 Fail-Closed 负向测试<br>2. Env 白名单/SSRF 拦截测试<br>3. `FSContext`（`jailed`/`disabled`/`ephemeral`）穿越测试<br>4. `transport` 共享连接池复用测试 | 1. SEC-01 ~ SEC-04 安全红线用例 100% 通过<br>2. 覆盖 `runtimeRunner`、`dws api`、`ResolveToolProduct`、`$corpId` 四条鉴权/身份支路无一遗漏<br>3. 连续 10 次并发请求复用同一上游 TCP 连接（`httptrace.GotConnInfo.Reused == true` 比例 > 80%） |
| **Phase 3**<br>`dws serve` 服务与并发验收 | 1. `internal/server/*_test.go`<br>2. `test/server_isolation_test.go`（HTTP + UDS 双传输）<br>3. `scripts/acceptance/verify-server-mode.sh` 本地联合验收脚本 | 1. Suite 1 ~ Suite 5 全部自动化测试集 100% 通过（含 100 并发 `-race`）<br>2. `./scripts/policy/check-schema-catalog.sh` 通过（`"serve"` 在 `schema_command_exclusions.go` 中精确排除且无漂移）<br>3. 沙箱预设（UDS + `jailed`）与远程预设（HTTP + `disabled`）本地联合验收全部通过 |
| **Phase 4**<br>长尾清零与性能加固 | 1. 10 分钟长稳压测报告<br>2. 隔离基线清零报告 | 1. `check-server-isolation.sh` 剩余 `os.Stderr` / `fmt.Print*` 基线降至 0（显式豁免的 CLI 启动/generator 工具除外）<br>2. 10 分钟长稳压测结束 GC 后堆内存、Goroutine 数、打开 FD 数回落至基线 ±10% 以内 |

---

## 三、核心自动化验证标准矩阵（5 套必过测试集）

### Suite 1：CLI 契约等价性与零回归矩阵

针对以下 10 类代表性调用，使用同一套本地 Mock HTTP MCP Server，分别以 **`dws <argv>`（真实子进程）** 和 **`POST /v1/exec`（Server 模式）** 执行，断言 `exit_code`、`error_type` 及归一化后的 `stdout` JSON 结构 **100% 一致**：

| 用例编号 | 覆盖场景 | 示例命令 | 预期 `exit_code` | 关键断言 |
|---|---|---|---:|---|
| EQ-01 | 普通只读 JSON 查询 | `calendar event list -f json` | 0 | HTTP 200；`stdout` JSON 与 CLI 逐字段一致 |
| EQ-02 | 输出格式与过滤器 | `chat list -f json --fields id,name --jq '.[0]'` | 0 | 请求级 `--format`/`--fields`/`--jq` 生效且互不干扰 |
| EQ-03 | Dry-run 写操作预览 | `--dry-run todo task create --title demo` | 0 | 不发上游写请求；preview 写入当前请求 `stderr` 而非污染 `stdout` |
| EQ-04 | Pipeline 自动参数纠错 | `contact user get --userId u123` | 0 | `PreParseArgs` 正常纠错 `--userId -> --user-id` |
| EQ-05 | 参数校验失败（Framework 2.0） | `calendar event create`（缺必填参数） | 3 | HTTP 200；`exit_code=3`、`error_type=validation` |
| EQ-06 | 未知 flag / 未知子命令 | `calendar event list --unknown-flag` | 3 | HTTP 200；保留建议文案与统一退出码 3 |
| EQ-07 | 上游鉴权过期 | 传失效 Bearer Token 调业务命令 | 2 | HTTP 200；`exit_code=2`、明确返回 `AUTH_TOKEN_EXPIRED` 且不触发本地刷新 |
| EQ-08 | Schema 元数据查询 | `schema leaf "calendar event list" -f json` | 0 | 与 `GET /v1/schema?path=...` 返回一致，不触发网络调用 |
| EQ-09 | `+shortcut` 复合命令 | 任一已覆盖 Mock 的 `+shortcut` 命令 | 0 | 快捷命令多步编排与输出格式完整保留 |
| EQ-10 | `--help` / `--version` | `--version` / `calendar --help` | 0 | 帮助与版本文案写入请求级 `stdout`，不修改全局状态 |

---

### Suite 2：高并发多租户交叉隔离矩阵（必须在 `-race` 下运行）

**测试构造**：启动单个 `dws serve` 实例，并发启动 **100 个 Goroutine**（每人循环 10 轮 = **1,000 次并发请求**），每个租户 `T_i` 携带唯一标识：
- 唯一 Token：`Bearer tok-tenant-<i>`
- 唯一 CorpID：`X-Dws-Corp-Id: corp-<i>`
- 唯一 Trace Header：`X-Dingtalk-Trace-Id: trace-<i>-<round>`、`X-Dingtalk-Agent: agent-<i>`
- 交替 Format / Filter：`json` vs `raw` vs `--jq`
- 交替场景：60% 正常查询、15% dry-run、10% 参数错误（exit 3）、5% 慢响应触发超时取消、5% 上游 500 报错、5% 注入受控 panic 桩（单测专有 seam）
- 沙箱模式测试下：每个租户对应独立子目录 `cwd=/root/tenant-<i>` 进行文件读写

**硬性断言（全部必须满足）**：
1. `go test -race` 报告 **0 data race**；
2. Mock MCP 服务端断言：收到的每个上游请求的 `Authorization` 与 `x-dingtalk-trace-id` 必须严格匹配同一租户 `T_i`，**0 错配**；
3. 客户端断言：租户 `T_i` 收到的 `stdout`/`stderr` 中 **100% 只含 `tenant-<i>` 专属响应**，**0 字节包含其他租户标识**；
4. 受控 panic 与超时请求仅影响自身响应，其余正常请求成功率 **100%**；
5. 全部 1,000 次请求结束后等待 2 秒，活跃 Goroutine 增量 `<= 5`（无泄漏）。

---

### Suite 3：安全红线与 Fail-Closed 负向用例（SEC-01 ~ SEC-07，一票否决）

| 用例编号 | 攻击 / 异常场景 | 测试方法 | 硬性通过标准 |
|---|---|---|---|
| **SEC-01**<br>零本地凭证回退 | 请求未带 `Authorization` Header，且服务器 `HOME` 下故意放置包含合法哨兵 Token 的 `~/.dws/profiles.json` 与凭据文件 | 调 `POST /v1/exec` 执行业务命令（覆盖 MCP helper、`dws api`、`ResolveToolProduct`、`$corpId`） | 1. 全部返回 `exit_code=2` (`not_authenticated`)<br>2. Mock 上游收到请求数 = **0**<br>3. 哨兵凭据文件 `atime`/访问计数 = **0** |
| **SEC-02**<br>网络与配置 Env 注入阻断 | 请求 `env` 中故意传入 `DWS_PROXY=http://127.0.0.1:9999`、`HTTPS_PROXY`、`DWS_CA_BUNDLE`、`DWS_TRUSTED_DOMAINS=*`、`DWS_CONFIG_DIR=/tmp/evil`、`HOME=/tmp/evil` | 发起正常带 Token 请求，并在 `127.0.0.1:9999` 挂蜜罐代理 | 1. 蜜罐代理收到连接数 = **0**<br>2. 请求完全不受注入 `env` 影响（或直接 400 拒绝）<br>3. 宿主机 `os.Environ()` 零修改 |
| **SEC-03**<br>凭证防泄露脱敏 | 在 `argv` 中夹带 `--token secret_xyz`、`--client-secret sec_123`，以及 Header 中传入 `Bearer secret_abc` | 检查 HTTP 响应、Server 结构化日志、审计日志与报错堆栈 | 1. 严格模式下 `argv` 含敏感 flag 返回 HTTP 403<br>2. 所有日志与错误输出中 grep `secret_xyz` / `sec_123` / `secret_abc` 命中数 = **0** |
| **SEC-04**<br>文件系统防逃逸 | 1. `fs-mode=jailed --fs-root=/tmp/jail`：分别传入 `../../etc/hosts`、`/etc/hosts`、指向 `/etc/hosts` 的软链接 `jail/link`<br>2. `fs-mode=disabled`：传入合法相对路径 `--output out.json`<br>3. `fs-mode=ephemeral`：写入临时文件并结束请求 | 分别触发文件读取（上传/导入）与文件写入（下载/`--output`） | 1. `jailed` 越界/符号链接逃逸 100% 被拒（`FS_PATH_OUT_OF_BOUNDS`），目标文件未被读取或创建<br>2. `disabled` 模式 100% 拒绝（`FS_ACCESS_DISABLED`）<br>3. `ephemeral` 请求结束后对应临时目录自动删除（残留数 = **0**） |
| **SEC-05**<br>禁用命令与绕过拦截 | 尝试执行 `auth login`、`auth logout`、`profile list`、`upgrade`、`plugin install`、`skill setup`、`event listen`、`dev connect`、`serve`，以及变体（前置全局 flag 如 `-f json auth login`） | 调用 `POST /v1/exec` | 全部返回 **HTTP 403** (`FORBIDDEN_IN_SERVER_MODE`)，底层命令 `RunE` 执行次数 = **0** |
| **SEC-06**<br>非交互防卡死 | 执行标记 `confirmation=user_required`（如 `confirm_delete` / `typed_yes`）的高危写命令，且**不传 `--yes`**、不关连接 | 调用 `POST /v1/exec`（设置 2s 客户端等待，断言实际返回耗时） | 1. 在 **`< 100ms`** 内返回非零退出码与明确确认提示<br>2. 上游写接口调用次数 = **0**<br>3. 传入 `--yes` 后可正常执行 |
| **SEC-07**<br>资源限额与优雅停机 | 1. 发超 `max-request-bytes` 请求<br>2. 并发超 `max-concurrency` 请求<br>3. 输出超过 `max-output-bytes`<br>4. 在途请求未完成时发送 `SIGTERM` | 边界压力测试 | 1. 返回 HTTP 413<br>2. 溢出请求返回 HTTP 429<br>3. 输出安全截断并置 `stdout_truncated=true`，无 OOM<br>4. `SIGTERM` 后 `/readyz` 立即变 503、拒绝新请求、等待在途请求完成后以 exit 0 优雅退出 |

---

### Suite 4：性能与稳定性量化标准

> [!NOTE]
> 以下绝对延迟数值将在 **Phase 0 实测基线** 产出后二次校准，相对加速比与资源零泄漏指标为硬性标准。

| 指标项 | 测试方式 | 目标验收阈值 |
|---|---|---|
| **单请求框架开销（不含上游 RTT）** | 本地回环 Mock MCP（RTT `< 1ms`），测量 `POST /v1/exec` 端到端延迟 | P50 `< 8ms`，P99 `< 25ms`（若 Phase 0 测得纯构树 `> 10ms`，则在 Phase 3/4 引入构树优化后达标） |
| **相对子进程模式加速比** | 同机器同 Mock MCP，对比 200 次 `exec.Command("dws", ...)` 与 200 次 `POST /v1/exec` 总耗时与 P95 | Server 模式 P95 延迟降低 **>= 60%**，高并发（32 并发）吞吐提升 **>= 3x** |
| **上游 HTTPS 连接复用率** | 连续 100 次请求指向同一 HTTPS Mock MCP，统计 TCP 新建连接数 | 新建连接数 `<= 并发度`，连接复用率 **`>= 90%`** |
| **10 分钟长稳压测（Soak Test）** | 持续 32 并发、QPS 100 压测 10 分钟，记录 `pprof` 堆内存、Goroutine 数、打开 FD 数 | 压测结束并触发 GC 后：HeapInuse 增长 `< 15%`、Goroutine 数回落至基线 `±5`、打开 FD 无持续增长 |

---

### Suite 5：开源仓既有 CI 门禁全绿清单

合入前以下仓库原生命令必须 **全部退出码为 0**：

```bash
# 1. 构建验证
make build

# 2. 全量单元测试 + 竞态检测（重点包跑 -race，全量跑通标准套）
DWS_PACKAGE_VERSION=0.0.0-test go test ./...
DWS_PACKAGE_VERSION=0.0.0-test go test -race ./internal/execctx/... ./internal/server/... ./internal/app/... ./internal/helpers/... ./internal/corecmd/... ./internal/localio/... ./internal/transport/...

# 3. 仓库策略门禁全集
./scripts/policy/check-server-isolation.sh
./scripts/policy/check-schema-catalog.sh
./scripts/policy/check-typed-validation-errors.sh
./scripts/policy/check-generated-drift.sh
./scripts/policy/check-manual-cobra-parsing.sh
./scripts/policy/check-cobra-patch.sh

# 4. 跨平台编译验证（确保 UDS / FS / Signal 代码无平台编译破坏）
GOOS=linux   GOARCH=amd64 go build ./...
GOOS=darwin  GOARCH=arm64 go build ./...
GOOS=windows GOARCH=amd64 go build ./...
```

---

## 四、端到端验收流程（Acceptance Workflow SOP）

整个验收分 **4 个串行关卡**，前一关未通过不得进入下一关：

```mermaid
flowchart LR
  S1["Stage 1<br/>PR 自动化门禁<br/>(CI + Code Review)"]
  S2["Stage 2<br/>本地 Mock 联合验收<br/>(沙箱 UDS + 远程 HTTP)"]
  S3["Stage 3<br/>真实环境受控灰度验收<br/>(沙箱 toolCall + 多账号并发)"]
  S4["Stage 4<br/>Go / No-Go 签字<br/>(证据归档与发布结论)"]

  S1 --> S2 --> S3 --> S4
```

### Stage 1：PR 级自动化门禁与代码评审验收
- **执行人**：开发者 + Reviewer
- **动作**：
  1. 跑通 Suite 1 ~ Suite 5 全部自动化测试与策略门禁；
  2. Reviewer 重点核查：
     - `internal/execctx` 无反向依赖循环；
     - `internal/corecmd` 仍严格遵守“不导入 `internal/cli`”铁律；
     - 未新增任何未登记的全局可变 `var` 或 `os.Args`/`os.Getenv`/`os.Stdout`/`os.Exit`；
     - `internal/cli/schema_command_exclusions.go` 中 `"serve"` 排除理由清晰准确。

### Stage 2：本地联合模拟验收（双部署预设，零真实线上副作用）
> 参照仓库 [`docs/acceptance/employee-chat-convergence.md`](employee-chat-convergence.md) 口径：本阶段使用**真实编译的 `dws` 二进制 + 隔离 `HOME`（含哨兵假凭证）+ 本机 Mock HTTP MCP**，不发送真实钉钉线上请求，也不宣称替代云端权限实测。

- **执行步骤**：
  1. **构建验收二进制**：`make build`
  2. **验收预设 A（沙箱同机模式）**：
     - 启动：`HOME=/tmp/acc-sentinel-home ./dws serve --listen unix:///tmp/dws-acc.sock --fs-mode jailed --fs-root /tmp/acc-workspace`
     - 验证：通过 Unix Socket 调 `GET /readyz`、`GET /v1/schema`、`POST /v1/exec`（只读查询、工作区内文件上传/下载、`--output` 落盘、越界路径拦截、并发 50 路混合调用、SIGTERM 优雅退出）。
  3. **验收预设 B（远程多租户模式）**：
     - 启动：`HOME=/tmp/acc-sentinel-home ./dws serve --listen 127.0.0.1:18080 --fs-mode disabled --max-concurrency 32`
     - 验证：通过 HTTP 调 SEC-01（无 Token 哨兵零访问）、SEC-02（代理 Env 注入拦截）、SEC-04（`disabled` 禁文件读写）、SEC-05（禁用命令 403）、SEC-06（破坏性命令缺 `--yes` 秒级拒绝）、SEC-07（429 并发限流 + 413 超大包拒绝）。
  4. **产出留痕**：生成 `artifacts/acceptance/local-server-acceptance-<short-sha>.log`（含每条用例 PASS/FAIL 与耗时的机器可读摘要）。

### Stage 3：真实环境受控灰度验收（真 Token + 受控测试群/账号）
- **前提**：Stage 1 & Stage 2 全部通过，且使用**测试账号 / 测试组织**（严禁对生产全员群发测试消息）。
- **验收用例（至少 5 项实测）**：
  1. **真实只读多账号并发隔离**：同时使用测试账号 A 与测试账号 B 的真实 AccessToken 并发调用 `contact` / `calendar` / `todo` 只读查询各 10 次，人工核验返回数据与账号身份 100% 匹配，零串话；
  2. **真实沙箱 Agent `toolCall` 联调**：在 Agent 沙箱内常驻 `dws serve --listen unix:///tmp/dws.sock --fs-mode jailed --fs-root <workspace>`，由真实 Agent 完成至少 3 轮连续 `toolCall`（含一次文件读取/导出类操作与一次查询类操作），核对耗时改善与输出格式兼容现有 Skill；
  3. **真实过期/错误 Token 行为**：传入伪造/已过期 Token 调用真实网关，验证稳定返回 `exit_code=2` 且服务端日志无明文 Token；
  4. **真实写操作非交互保护**：对受控测试对象执行需要确认的删除/修改命令，验证不带 `--yes` 必被拦截、带 `--yes` 正常执行且可回读验证；
  5. **压测与监控核验**：确认 `/healthz`、`/readyz`、结构化脱敏日志与请求级 `request_id` / `trace_id` 串联完整。

### Stage 4：Go / No-Go 签字清单（验收报告模板）

验收结论必须附带以下完整回执（任一 Blocker 未勾或 Commit SHA 不一致即判定 **No-Go**）：

```markdown
## DWS Server 模式验收回执

- 验收分支 / Commit SHA：`feat/server-mode` @ `<exact-commit-sha>`
- 验收日期 / 验收人：`<YYYY-MM-DD>` / `<Owner & Reviewer>`

### Blocker 一票否决检查项
- [ ] Suite 1：CLI 契约等价性 10/10 通过，全量 `go test ./...` 绿灯
- [ ] Suite 2：100 并发多租户交叉隔离 `go test -race` 零竞态、零串话
- [ ] Suite 3：安全红线 SEC-01 ~ SEC-07 全部 100% 通过（含哨兵零回退与路径逃逸阻断）
- [ ] Suite 5：仓库全部既有 policy 门禁 + `check-server-isolation.sh` + 三平台交叉编译通过
- [ ] Stage 2：沙箱（UDS + jailed）与远程（HTTP + disabled）本地联合验收脚本全绿
- [ ] Stage 3：真实多账号并发只读 + 真实沙箱 Agent toolCall + 脱敏日志核验通过

### 性能与资源实测记录
- Phase 0 构树基线：`___ ms/op`, `___ MB/op`
- Server 模式本地 P50 / P99：`___ ms` / `___ ms`（相对子进程模式 P95 加速：`___ %`）
- 上游 HTTPS 连接复用率：`___ %`
- 10 分钟长稳压测：Heap 增长 `___ %`，Goroutine 残留 `___`，FD 残留 `___`

### 证据附件路径
- CI / Race 测试日志：`<link-or-path>`
- 本地联合验收日志：`<link-or-path>`
- 真实灰度 E2E 回执：`<link-or-path>`

### 最终结论
- [ ] **GO**（允许合入 / 灰度发布）
- [ ] **NO-GO**（阻断项说明：`...`）
```
