# DWSH-7831 · Server Mode 真实只读验证

2026-12-15 至 16 日，Darwin arm64，Go 1.26.7。基线 `d518224cbacfb7e296a1dff1a6ada0447840a596`，首批修复 `a1f4d4a1c6cec093080c3138f0e29aa26df1dce4`。对应 [Draft PR #1682](https://github.com/DingTalk-Real-AI/dingtalk-workspace-cli/pull/1682)。未执行生产写删。结果按 CLI 进程计数，不能据此推算真实网关调用次数。帮助、参数检查、策略拒绝和纯本地命令均可能不访问网关。

[逐条对照表](server-mode-live-comparison.csv) 记录各轮非成功项和中间修参尝试。B/C 为初测，B2–B4、C2–C3 为复测，extra2 为补测，U 为 UDS，D 为隔离代理。分类 2 表示已核对的禁用入口，3 表示同参数下两端结果同类。相同退出码和关键词分类只能证明这个维度一致，不证明业务响应逐字段一致。未能确定具体业务原因的项目保留为 other。

## 环境与方法

- 执行 `make build` 和 `dws-test pack --binary ./dws`，均退出 0。contract 1,628 条，live-read 236 条，full-live 1,628 条，其中 read 765 条。
- 使用回环 HTTP 和 Unix socket，服务采用 `--fs-mode ephemeral`，均验证 `/readyz` 200。服务独立临时 HOME。临时程序用仓内 OAuth provider 校验预期组织、用户并向子进程注入身份，请求不回退宿主身份。Local 对照清空代理 URL。宿主管理类禁用入口在隔离配置中对照，避免接触真实本机密钥和管理状态。
- 使用迁移的 dws-batch-test 用例、分类器和修参模块。A 使用 contract 对应的 schema_command_smoke 模块逐条构造命令，B2–B4 和 C2–C3 分别调用 live-read --all 与 full-live --confirm-full-live --reads-only --auto-fix --resume。使用临时执行适配器限制用例、清除原始输出并逐条对照，未将宿主日志视作 Server 的网关证据。请求间隔 0.3 秒，限流熔断 5 次，单用例最多 4 次尝试。对照发生在同一次探针修参之前。外层进程超时记 124。C3 使用 120 秒请求预算，进程上限 125 秒。C3 服务在请求预算修复后启动，之后的 AI 表格问数修复通过 extra2 与针对性测试覆盖。
- B2 的第一次适配尝试误将部分响应保存在本机临时文件，已中断并清空，核查未匹配到当次访问令牌或刷新令牌字段。修正后从头重跑。仓库仅保留分类数据。

## 结果

| 项目 | 覆盖和结果 |
| --- | --- |
| A · help | 1,628 条，1,490 通过，137 条 HTTP 403，1 条已下线的 chat thread promote 在两端均无标准 Flags 段 |
| A · dry-run | 269 条命令的 315 个参数组合，149 成功，84 禁用，68 validation，14 other |
| A · 按命令去重 | 1,419 条所有检查通过，137 条禁用，72 条有异常或探针失败。137 个路径均通过原始 HTTP 重验 403 和 FORBIDDEN_IN_SERVER_MODE |
| B 至 B4 | 各 236 条，耗时 220.3 / 216.1 / 212.6 / 214.4 秒。各 154 success，26 禁用，32 validation，22 other，1 auth_error，1 permission_denied，0 rate_limited。B2–B4 工具因存在非成功项退出 1 |
| UDS | 6 条，agoal 的 +contract-fields、+obj-template-list、+report-statistics-list、+user-rules 和 calendar +today 成功。contact user profile get 两端均退出 1，返回业务错误 |
| C / C2 | 765 条候选，C 用时 762.5 秒，C2 用时 754.2 秒。初测 242 成功，复测 243 成功。复测自动修参共 782 条记录（含 13 条安全暂缓）。补测 6 条后，243 success，378 other，73 validation，5 auth_error，2 permission_denied，57 禁用，7 仅隔离验证，0 rate_limited。full-live 工具退出 0 仅代表批次完成 |
| C3 · 修复后 | 805.6 秒，工具退出 0。765 条候选共 784 条记录（含修参和 13 条暂缓）。合并 extra2 的 6 条补测后，245 success，376 other，73 validation，5 auth_error，2 permission_denied，57 禁用，7 仅隔离验证，0 rate_limited |
| SEC-06 | 模拟身份、上游拒绝代理。mind node delete、minutes tag create、minutes tag delete 的 dry-run 均退出 0，同参数去掉 dry-run 且不确认均退出 3，命中 confirmation_required，代理观测到 0 次连接 |

**生产边界**　原包有 8 条导出探针可能创建任务或无法排除生产副作用。使用模拟凭证和拒绝代理对照，16 次代理请求均被拦截。模拟凭证下 Local 缺少有效登录、Server 触达拒绝代理，两者错误不可用于推断生产差异。aitable export data 另传已有任务 ID 探针走只读查询。contract project export、contract subject export、doc +export、doc +export-submit、drive export、sheet export、whiteboard export 未用生产身份执行。需要受控测试租户才能验证创建任务路径。

## 差异与修复

1. `cmd/server_proxy.go:12 runServerProxy` 原先发送客户端绝对目录，导致 `dws contact user me` 甚至帮助命令报 invalid ephemeral cwd。默认不传宿主路径，使用请求根目录，HTTP 请求仍可显式指定受校验的 cwd。未改变路径边界。
2. `internal/app/execute_request.go:48 NewServerRuntime` 共享 transport 在策略克隆后可能以 HTTP/1.1 解析 HTTP/2 帧，出现 malformed HTTP response。`dws agoal +contract-fields`、`dws contact user me` 原为 Server 1 / Local 0。显式启用 HTTP/2 协商后两端均 0。
3. `internal/helpers/aicard_template_run.go:67 readAicardTemplateFileContext` 对不存在的文件直接返回底层错误。`dws aicard template create --file '[]' --mcp-id mcp-id-smoke --dry-run` 和 update 原为 5 / 3，修复后均为 3 / 3。保留沙箱 PathError，统一有界读取、大小校验和 UTF-8 BOM 处理。
4. `scripts/dev/schema_command_smoke.py:39` 缺少根级 proxy、no-proxy 控制参数，导致两端同时误报契约差异。仅在继承参数中排除这两项，保留同名业务参数检查。

20 组 dry-run 和 5 个只读下载探针使用宿主绝对路径时触发沙箱校验。改用相对路径后对应退出码和分类一致，4 组 dry-run 两端成功，其余仍缺文件或有效业务参数。chat +recent-conversations 默认分页可持续 300 秒，代理预算为整次请求，Local 的全局 timeout 限制单次 HTTP。B 的 15 秒和 C 的默认 30 秒均出现 Server 4、Local 外层 35 秒超时。两端改为 --timeout 300 均成功。chat text translate 初测出现单侧错误，原参复测均为 0。sport step emp-ranking 复测出现一次分类差异，原参重试两端均为 1 / invalid_request。

5. `internal/app/root.go:1305` 和 `internal/app/runner.go:157 applyServerBudget`。代理将 timeout 映射为请求截止时间，但原运行器仍在 30 秒截断内部 HTTP。修复后，调用器与请求独享的 HTTP 客户端使用剩余预算，外层截止时间与服务端上限不变。新增 TestServerBudgetKeepsMCPTimeoutRequestScoped，检查长短预算和连接池复用。
6. `internal/helpers/aitable_ask.go:170 callAitableAsk` 原先创建截止时间后仍直接使用未对齐的调用器。原测试期望 45 秒预算，实际对齐次数为 0。现将对齐后的调用器注入操作上下文，能力查询与后续执行共用，补充请求级测试。

**长查询复现**　`minutes +search --query mock-test` 在 C、C2 均出现 Server 4 / Local 0。短序列中可以成功，但将旧版请求预算提高到 120 秒后仍有一次在 30.09 秒发生内部 HTTP 超时。修复后改用新关键词复测，Server 用时 32.59 秒退出 0，Local 退出 0。C3 中原参数耗时 39.83 秒退出 0。chat +recent-conversations 耗时 63.27 秒退出 0。minutes list mine 首次返回 1，修参后成功，原参另测两端均 0。

B4 的 82 条非成功项中，26 条预期禁用，55 条两端退出码和分类一致，1 条分页查询超时。C3 加补测的 513 条已执行非成功项中，57 条预期禁用，451 条两端同类，5 条为绝对路径差异。未发现剩余的稳定单侧功能失败。部分批次结束时 Python 临时目录清理报 OSError，复核无批次结果目录或服务残留，发现空的本地遥测锁文件。

## 回归证据

- 用 go test -overlay 在旧实现上运行新增断言，TestCrossPlatformCoverageProxyBeforeHostIdentity、TestServerPolicyTransportNegotiatesHTTP2、TestServerAicardTemplateInput 均失败。修复后针对性 -race 均退出 0，schema_command_smoke_test.py 17 项通过。
- 修复后运行 `env -u CODEX_HOME DWS_PACKAGE_VERSION=0.0.0-test go test -race -timeout=60m ./cmd ./internal/server/... ./internal/helpers ./internal/app -run 'Proxy|AicardTemplate|Server|Timeout|AitableAsk'` 退出 0。cmd 2.458 秒，helpers 21.554 秒，app 206.001 秒，该过滤器未选中 server 包用例。verify-server-client.py 8 项通过。另执行默认无过滤的 cmd、app、server/... 测试，首次有两个用例在清理临时目录时失败，单独复跑和整组重跑均退出 0。整组重跑在超时修复前启动，cmd 1.948 秒，app 1297.938 秒，server 22.756 秒，perfprobe 5.553 秒。最终超时修复由上面的定向测试覆盖。
- check-server-isolation、check-manual-cobra-parsing、check-typed-validation-errors、check-generated-drift、check-cobra-patch、check-schema-catalog 各退出 0。隔离清单 1,022 处，无新增。Schema 37 个产品、1,628 个工具。
