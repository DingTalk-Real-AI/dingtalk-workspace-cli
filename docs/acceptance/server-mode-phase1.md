# DWSH-7408 — Phase 1 请求内核与 P0 状态解耦

本阶段续接 `feat/server-mode` 上的 Phase 0 提交
`a7c4f6a65cded1240d0278ba52f5a7b894f9c862`，更新同一份
[PR #1682](https://github.com/DingTalk-Real-AI/dingtalk-workspace-cli/pull/1682)。
原始 [RFC](../rfc-server-mode.md) 与 [验收规范](server-mode.md) 保留方案快照；
当前实现范围以本文及实际 diff 为准。

## 实施与边界

| 条款 | 实现与审查入口 |
| --- | --- |
| 只依赖标准库的上下文 | `internal/execctx/context.go`：类型、快照、环境读取、非交互模式、文件路径解析；包依赖可由 `go list -f '{{join .Imports "\n"}}' ./internal/execctx` 回读。 |
| 模式不变量 | Server 上下文强制 `AllowLocalFallback=false`、`IsTTY=false`；argv 复制，不修改调用方切片。 |
| 文件路径解析 | disabled 拒绝访问；jailed/ephemeral 解析真实根与最近存在祖先，使用 EvalSymlinks + Rel 拒绝越界和软链接逃逸。这里只提供解析守卫，文件读写接线及临时目录生命周期归 Phase 2；不能把单次路径解析当作抵御并发换链的原子文件操作。 |
| 进程与请求生命周期 | `internal/app/execute_request.go`：启动期 Runtime 固定 pipeline/transport；每请求创建完整 Cobra 树、独立 flags/Caller/ResultStore、受限 IO 和 recover 边界。Runtime.Close 停止接纳并等待在途请求后统一关闭资源。 |
| 请求构树与结束 | 请求模式不加载插件、不重置 static servers、helpers deps、Profile、客户端凭据或日志级别；不安装 CLI 退出清理；单次请求不关闭 FileLogger、AuditSink 或 stdio clients。 |
| Caller 与显示参数 | `helpers.Caller(ctx)` 优先使用请求 Caller；服务模式缺少注入时不读旧 deps。CLI 保留原 Caller 的可选能力。请求包装器绑定该树的 format/fields/jq/dry-run，并转交可用的 read/token 能力。 |
| 输出迁移 | 原产品 helper 的 deps.Out 调用改为 Out(cmd)/OutContext(ctx)。兼容层仍支持旧 CLI/测试的显式 formatter writer；该兼容读取不进入 Server 分支。 |
| 装饰器生命周期 | 确认门、文档委托鉴权使用命令 Context，不再临时覆写全局 Caller，也不注册逐请求的 Cobra 全局 OnFinalize 回调。 |
| 隐藏构树写入 | chat toolbar 的固定依赖在包初始化配置，构树期不再 SetDeps。factory registry 在锁内取快照，构造树时释放锁，不通过全局执行锁串行化请求。 |
| 上传预算 | 请求预算从 execctx.FilePutTimeout 读取，保留五分钟下限；原 CLI setter/getter 接口保留，服务请求不覆写其全局值。 |
| argv 与退出 | root/helpers/markdown/connect daemon 不再读写进程 argv。`app/process_entry.go` 仅为旧 CLI 入口复制 argv；标准化操作作用于局部切片。audit 验证失败返回带退出码错误；信号层返回 Interruption，不在库内调用 os.Exit。 |
| CLI 与旧夹具 | 保持 ExecuteWithTelemetry 签名及完整命令树；旧测试在边界显式提供 argv/IO/Context，不用运行时扫描 os.Args 来决定产品。产品断言从空路由收紧为实际 canonical product；确认、参数、错误及业务载荷断言保留。 |

Phase 1 的业务执行入口要求可信的进程内 Caller 注入；缺少该注入时拒绝业务调用，
元数据查询及 dry-run 仍可使用。它尚不是可部署的无状态服务：Phase 2 负责真实 Header
鉴权、四条身份支路及 Env/FS/连接池消费接线，Phase 3 才公开 HTTP/UDS 与 `dws serve`。
不以本阶段的类型、解析守卫或 mock Caller 测试替代 SEC-01～07 和真实环境验收。

## 冻结清单口径

`check-server-isolation.sh` 扫描生产 Go 源码，忽略注释、字符串和 `_test.go`。
以 Phase 0 已提交的清单为分母，不能与 RFC 中包含不同扫描口径的数字混用。

| 词法引用 | Phase 0 | Phase 1 |
| --- | ---: | ---: |
| 总数 | 1765 | 1094 |
| deps.Out | 444 | 8 |
| deps.Caller | 223 | 2 |
| os.Args | 30 | 10 |
| os.Exit | 13 | 10 |

剩余 deps 引用位于 CLI/测试兼容输出构造器及旧 Caller 读取器；业务调用点已迁移。
`root.go`、产品 helper 和 markdown 的运行时代码中 argv 直接引用为零；剩余 argv/exit
包括独立工具、生成器和明确的 CLI 进程适配入口。清单不宣称 Env、直接标准流及全部
文件 IO 已清零，这些仍按后续阶段迁移。

## 验证与证据

`internal/app/execute_request_test.go` 使用真实完整命令树和请求级 mock Caller，
50 并发覆盖 JSON/table/raw、fields/jq、dry-run、业务错误及受控 panic，检查租户
输出不串话、传入上下文不被修改、全局 Caller/上传预算不被替换、关闭后停止接纳。
另覆盖有界输出的并发写入、非交互确认前零派发，以及请求 read/token 能力保留。
没有靠全局执行锁或逐请求环境变量切换通过测试。

主要验证命令：

```sh
env -u CODEX_HOME DWS_PACKAGE_VERSION=0.0.0-test \
  go test -race ./internal/execctx/... ./internal/app/... ./internal/helpers/... -timeout=45m
make build
./scripts/policy/check-server-isolation.sh
./scripts/policy/check-manual-cobra-parsing.sh
./scripts/policy/check-typed-validation-errors.sh
git diff --check
```

扩大 race 套件超时用于允许既有重型 Schema 全量测试完成，不改变其断言或选择范围。
初轮超时、失败及后续修复结果分别保留，不把定点复跑当作完整命令通过。
原始日志保留于仓库外的任务 evidence 目录，最终退出码、耗时和精确 H/T 回填原任务及 PR。

2026-12-02，Go 1.26.7 / darwin arm64 的最终结果：上述完整 race 命令退出 0，
app 1747.940s、helpers 530.921s，所有匹配包通过；日志含 31,299 个测试/子测试
通过事件，失败事件及 DATA RACE 告警均为 0。50 并发隔离用例实际执行 1.25s。
make build、三个指定 policy 和 diff 检查均通过；typed validation 覆盖 2,115
个节点与 5 个运行时扩展案例。另补跑 corecmd/... 与 clisignal/... 的 race 单测，全部通过。
execctx、helpers/doc 等未变化包由 Go 测试缓存复用，不伪报为重新实测耗时。
没有重跑 Phase 0 的全仓/OpenHarmony/Schema 独立门禁，原失败记录仍保留；
本阶段也没有重新测量性能或声称达到 Phase 3/4 性能指标。

## 回退

本阶段没有修改发布配置、线上参数或远端 main。若需撤回，在经过评审的分支上回退
本阶段独立提交即可恢复 Phase 0 行为；同时撤回 context 消费点、相关夹具与同版基线，
不能只回退 execctx 包而保留依赖它的调用点。合并与发布仍需后续验收和人工流程。
