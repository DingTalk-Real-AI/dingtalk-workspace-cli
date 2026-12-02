# DWSH-7408 — Phase 2 请求鉴权与 Env / FS 隔离

续接已验收的 Phase 1 提交 `94c43686cc0521fb67745c867c536dcf85931b19`，
在 `feat/server-mode` 更新同一份草稿 [PR #1682](https://github.com/DingTalk-Real-AI/dingtalk-workspace-cli/pull/1682)。
Phase 1 文档保留其历史交付范围；当前请求鉴权与文件接线以本文及本阶段 diff 为准。

## 实施对照

| 条款 | 实现与验证入口 |
| --- | --- |
| 单一请求身份 | `auth.RequestToken` 只消费 `execctx.AuthContext`。OAuth/PAT/App 的显式 Token 直接使用；App 完整凭证对通过内存请求换 Token，不读写 keychain 或持久化缓存。非法类型、不完整凭证、包含空格/Tab/CR/LF 的 Token 拒绝。 |
| MCP 调用 | `runtimeRunner.Run` 在读取 profile、启动 token 预取、宿主 PAT 判定前分出 Server 路径。实际派发使用请求凭证并禁止刷新/交互重试，stdio 执行不进入请求路径。 |
| Raw API | `resolveRawAPIToken` 在任何 CLI flag、环境和本机配置解析前处理 Server 分支。请求 stdin、@file、multipart 及二进制输出接入 Context；不解析宿主 runtime-context Header。 |
| 能力发现 | `ResolveToolProduct` 在发现前验证请求凭证，Server 分支跳过 RuntimeProfile、多 profile 解析及 defaultConfigDir；TokenManager 的 Get/GetForProfile 也有独立提前守卫。 |
| corpId 默认值 | 优先请求 Auth.CorpID；Server 缺值返回 `("", false)`，不读取 profiles.json。没有请求凭证的业务执行仍在派发前返回 `AUTH_NOT_CONFIGURED` / exit 2。 |
| 临时 Token 兼容 | RunWithToken 写入统一 AuthContext；原 scopedAuthTokenKey 只保留 CLI 兼容读取，Server 忽略该旧 key。 |
| 区域与请求头 | Server 区域路由从请求 LoginRegion 选择固定网关，避免继承进程 OAuth 覆盖。Agent/Trace/ContentScan 使用请求 LookupEnv；Agent VER/EXT、Host/Product 使用既有格式校验器，不访问宿主身份文件。 |
| Env 过滤 | FilterEnv 拷贝白名单值；硬拒绝项优先于任意白名单，包含指定代理、CA、信任域、宿主路径、凭证、PATH 与 DWS_KEYCHAIN_*，并覆盖大小写变体。请求不调用 Setenv/Chdir。 |
| 宿主网络边界 | ServerRuntime 启动期冻结宿主 netpolicy、可信域和 HTTP 开关；请求不能覆盖它们。netpolicy 在同一 Policy 中缓存 Transport，Runtime.Close 统一释放空闲连接。 |
| FS 实际入口 | localio input/upload/download、corecmd @file、API 输入/上传/二进制响应、全局事务输出，以及文本、表格、白板、思维导图、图片、模板、日志等文件入口消费 Context。文件型 Transform 增加 TransformContext，旧 Transform/CLI 包装接口保留。 |
| 有根文件操作 | ResolvePath 先验证物理根、最近存在祖先与 Rel 边界；请求 OpenFile/ReadFile/WriteFile、流式原子写入和目录操作使用 os.Root。请求文件打开要求普通文件并使用非阻塞打开，避免 FIFO 阻塞。 |
| FS 三档 | disabled 与 Server 的 host-native/未指定模式拒绝本地 IO；jailed 绑定工作目录和 AllowedRoot；ephemeral 忽略外部目录值，每请求生成私有目录，所有终态清理，清理失败不返回成功。事务输出先关闭，再删除临时目录。 |
| 宿主状态命令 | auth/profile/plugin/event/config 等继续禁用；dev/devapp 及 drive sync/status/pull/push 属于持久宿主工作区/进程管理，也拒绝请求执行。CLI 命令不因此移除。 |
| 共享连接池 | NewClient 支持共享 Transport；NewClientForContext 使用 Runtime 的池与冻结信任。WithAuth 拷贝 Header；WithHTTPTimeout 在共享池上只拷贝 HTTP client，不克隆池。Token、超时、Stderr 各请求独立。 |
| 脱敏与审计 | Server 不绑定宿主 FileLogger/SnapshotRecorder，也不惰性创建本地 AuditSink。显式审计使用请求身份，在序列化/截断前复制并脱敏参数；响应诊断也移除请求 Token/ClientSecret。 |

AllowedRoot 与 Runtime 是可信进程内调用方配置的能力边界；当前没有公开 JSON/HTTP
前端接收这些 Go 对象。Phase 3 仍须定义前端鉴权、输入 DTO、资源约束及服务生命周期，
不能把本阶段的进程内入口直接当作可部署服务。未执行真实线上钉钉调用。

## SEC 与连接复用证据

`internal/app/phase2_isolation_test.go` 覆盖：

- SEC-01：假 HOME/.dws 的合法 profile 哨兵；MCP helper/API/发现缺凭证 exit 2，
  本机 profile/provider/身份读取与上游请求计数均为 0；corpId 无回退。
- SEC-02：六类代理/配置 Env 注入、本地蜜罐与 os.Environ 前后比较；蜜罐 0 连接、环境 0 修改。
- SEC-03：诊断及显式审计中 Token/ClientSecret 0 明文；长凭证在截断前清除，
  原始业务参数不变；请求不绑定宿主载荷日志器。
- SEC-04：穿越、绝对路径与外部软链接拒绝；disabled 拒绝文件操作；jailed 成功发布输出；
  ephemeral 带事务输出的正常/错误/panic 三种终态均 0 残留目录。
- 本地 TLS Mock 的 12 次连续真实 MCP 请求，httptrace 记录 11/12 复用（91.7%），
  Token/Header 错配 0。另验证区域与 Trace 不继承宿主值。

`auth/request_test.go` 补充三类 Token 与 App 凭证换 Token 的 keychain 读写 0；
localio 用注入的失败 seam 验证请求不调用进程 Getwd/Abs；transport 验证共享池与
独立 Header、Timeout、Stderr、冻结信任；原 50 并发请求隔离测试继续保留。

## 验证范围与失败保留

最终完整 race 范围包含用户指定的 execctx/auth/corecmd/localio/transport/app，
并扩展到本阶段修改的 helpers、apiclient、errors 与 shortcut/chat/minutes/smart。
使用 `-json -race -p 2 -timeout=60m`，移除 CODEX_HOME 并设置测试版本。
`-p 2` 仅限制包级并行；没有筛选或跳过完整包中的测试。

前序 stdio 测试辅助进程发生 EOF，补充的退出诊断确认 `signal: killed`；
Darwin 测试辅助程序改为显式 `-buildmode=pie`，与仓库构建模式对齐，随后同一完整
transport race 命令通过。协议断言未放宽，不将该观测解释为已定位 macOS 内部终止机制。
前序失败及因源码补强而终止的运行分别保留，不能当作最终成功。

make build、server-isolation、manual Cobra parsing、typed validation、gofmt 与
diff 检查均在交付时列出真实结果；原始日志位于仓库外任务 evidence 目录。
最终完整退出码、精确 H/T 与日志摘要回填原任务及 PR。不宣称全仓或跨平台全部验收。

2026-12-02 最终结果（Go 1.26.7 / darwin arm64）：完整命令退出 0，18 个包全部
通过，日志记录 35,645 个测试/子测试通过事件，fail 事件与 DATA RACE 告警均为 0。
JSON 包级 elapsed：app 1739.899s、helpers 550.666s、auth 105.584s；execctx、
corecmd（含子包）、localio、transport 复用相同源码的 Go 测试缓存。transport 此前
独立完整 race 实测通过为 18.773s。不能把缓存回放事件冒充全部重新实测。
最终源码的 make build、三个指定 policy、74 个 Go 文件的 gofmt 与 diff 检查均通过。

## 隔离清单与回退

同 Phase 0/1 的生产源码词法口径（忽略注释、字符串、测试）：

| 引用 | Phase 1 → Phase 2 |
| --- | ---: |
| 总数 | 1094 → 1053 |
| os.Getenv | 199 → 195 |
| os.ReadFile | 112 → 91 |
| os.Open | 52 → 45 |
| os.WriteFile | 45 → 40 |
| os.Getwd | 11 → 11 |
| filepath.Abs | 21 → 21 |

Getwd/Abs 的 CLI 适配与注入 seam 保留，不能凭静态数量不变推断请求仍访问进程 cwd；
同样不能凭词法引用减少宣称隔离完成，SEC 与实际消费分支是独立证据。
deps.Out 8、deps.Caller 2、os.Args 10、os.Exit 10 的剩余兼容/独立入口口径沿用 Phase 1。

若需撤回，在评审分支回退本阶段独立提交，连同 Context 消费点、文件型转换、测试与
同版基线一起撤回，恢复已验收 Phase 1。没有改远端 main、合并、发布或把 PR 改为 Ready。
