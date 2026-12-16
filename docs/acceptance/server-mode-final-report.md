# DWS Server 模式最终验收回执（DWSH-7408）

更新见 [Server Mode 真实只读验证与逐条对照](server-mode-live-read.md)。下文保留历史离线验收记录。

本报告汇总 Phase 0–4 的实现与本地验证。交付分支 `feat/server-mode`，PR #1682
保持草稿。**本地技术收口不等于允许合入或发布：当前发布结论为 NO-GO**，原因是
草稿 Code Admission / 人工 Review 与 Stage 3 真实环境灰度尚未完成。

- 最终提交：本报告所属的 CLI Client 增量提交，可用
  `git log -1 --format=%H -- docs/acceptance/server-mode-final-report.md` 精确解析。
  完整 SHA 同步写入 DWSH-7408 原触发线程、PR 与外置验证 manifest；不将报告写入前的
  父提交冒充最终提交（文件不能自包含其所属 Git commit 的散列）。
- 验收日期：2026-12-02；执行人：木翎Mini；Owner / Reviewer 最终签字：待人工。
- 构建环境：Go 1.26.7 / darwin-arm64；完整 Node 安装置于测试 PATH；未改全局配置。
  既有产品示例夹具曾触发宿主Agent自动安装；已终止该验证，新增明确NO_INSTALL隔离，
  并将本轮新增的宿主包及链接移至任务证据目录回滚；npm缓存/安装日志保留作审计。
- 验证仅使用本地 Mock MCP、隔离 HOME 与测试凭证；真实钉钉灰度未执行。

## 实施与提交链

| 阶段 | 提交 | 实施与证据 |
| --- | --- | --- |
| Phase 0 | `a7c4f6a65cded1240d0278ba52f5a7b894f9c862` | 完整 CLI 构树基线、隔离清单、RFC/验收规范冻结；15.7–16.3ms/op、约20.3MB/op。 |
| Phase 1 | `94c43686cc0521fb67745c867c536dcf85931b19` | 标准库 execctx、ServerRuntime/ExecuteRequest、请求 caller/output/timeout、argv/exit 解耦；50 并发 race 隔离。 |
| Phase 2 | `b54158148fa663cba7a00d928a2cd94b449467e8` | 请求 OAuth/PAT/App、四支路零宿主回退、Env hard-deny、FS 三档、共享 HTTP 池；SEC-01–04、TLS复用11/12。 |
| Phase 3 | `002042271440ee8642ef5a0ce3dd0352fc31070f` | HTTP/0600 UDS、serve 参数/Schema排除、协议/准入/排空、Suite1–3、Stage2双预设44项；全平台编译。 |
| Phase 4 | `2ace898b24c67485ee64cf07a2783adf52b05f98` | 长尾业务流迁移；只读 admission 元数据复用与全新请求路由树；Suite4、完整回归及本报告。 |

## Phase 4 优化与兼容性边界

- 业务 JSONML 修复/校验、UUID提示、表格配置冲突/重试、Drive分页/任务/导出、
  Chat诊断、Mail dry-run、Wiki转发与底层 raw-dump 统一使用命令或请求的诊断 writer。
  `execctx.ErrorWriter` 在 Server scope 缺失 IO 时丢弃输出，绝不回落进程 stderr。
  100 并发诊断测试断言进程 stderr 为 0、每请求仅有自身标识；宿主 raw-dump 开关
  不进入请求 Env，防止后台进程输出业务载荷。
- 不池化、不重置、不共享 Cobra / pflag / RunE 闭包 / caller / ResultStore。
  HTTP Runtime 复用只读 admission index（无 Cobra 指针），明确的原子 helper 路由
  仅创建本产品全新服务子树。不确定/未知/分组目标、help、version、Schema、shortcut、
  前置全局 flag 与全部 Wiki 路由（保守覆盖跨产品 proxy） 保留完整树。CLI 与 Schema 工厂始终保持完整树。
- 请求仍经过 PreParse 后的规范命令授权与框架校验；startup index 不能替代该边界。
  Registry 读取在既有锁内快照；runtime index 原子发布一次，后续只读。
- 连接池仅在明确的进程 quiescence 测量点释放 idle 连接，不在请求结束时关闭共享资源。
  FD 测量读取自身进程；不通过强制关闭 Mock 服务端连接掩盖客户端残留。

## 隔离基线演进与豁免审查

| 阶段 | 词法耦合计数 | 说明 |
| --- | ---: | --- |
| Phase 0 | 1765 | 初始冻结清单。 |
| Phase 1 | 1094 | deps.Out、执行 argv/exit、请求 caller/timeout 解耦。 |
| Phase 2 | 1053 | Env / 本地文件入口接入请求 Context。 |
| Phase 3 | 1056 | +2 个 inode 校验 socket unlink，+1 个经 ResolvePath 校验的 ephemeral CWD 创建。 |
| Phase 4 | 1024 | 移除43处旧耦合，新增1处标准库 CLI stderr fallback、10处独立性能工具耦合；净减32。 |

保留项逐类审查（词法清单不是运行时安全证明）：

| 类别 | 路径 / 数量 | 为何保留、如何排除请求路径 |
| --- | --- | --- |
| CLI 顶层和默认流兼容 | app/root.go、helpers/output.go、helpers/request_context.go：27处标准流/打印 | CLI入口的进程IO、退出诊断与旧 embedding 默认formatter；Server已注入IO，不进入宿主fallback。 |
| 宿主管理 | app/upgrade*.go：110处 | 安装、升级、回滚和包管理器交互，Server命令策略拒绝 upgrade。 |
| 宿主常驻工作流 | helpers/connect_*.go：91处 | CLI连接器、会话/审批/卡片/流式进程诊断；dev/devapp/event/connect等宿主生命周期命令被Server拒绝。 |
| 独立诊断 / 管理入口 | app/audit_{command,runtime}.go、timing.go、schema_cache_builder.go、skill_setup.go、helpers/drive_sync.go：9处 | audit/skill/drive工作区管理被拒绝；timing与Schema child-builder为进程入口/独立工具。 |
| 中央 fallback | internal/execctx/streams.go：1处 | 仅CLI/未注入上下文时使用os.Stderr；Server缺writer返回io.Discard，有独立回归。 |
| Suite4 独立工具 | internal/server/perfprobe/main.go：10处 | 自己的argv/exit、进程环境/流、临时HOME与JSON结果落盘，不挂入dws业务命令树；不在HTTP请求中执行。 |

## Suite 1–5 与安全实测

| 套件 | 最终本地结果 |
| --- | --- |
| Suite 1 | 全仓 `go test -p 2 -timeout=60m ./...` 通过（164个测试包、0失败），包含 `test/servermode` 真实二进制等价性套件；未知flag/validation/expired token/Schema/help/shortcut 回归通过。 |
| Suite 2 | 冻结生产代码全包 `-race` exit0；100并发×10轮=1000请求隔离通过；另100并发长尾IO/颜色输出隔离通过。 |
| Suite 3 | SEC-01–07全绿；全包race、真实二进制HTTP/UDS双预设及100次TLS回归共同覆盖。 |
| Suite 4 | 见下节机器可复现数据与相邻 JSON。 |
| Suite 5 | make build、六项列明 policy（含Schema 37产品/1618工具）与 linux/amd64、darwin/arm64、windows/amd64 交叉编译全部exit0。草稿远端 Code Admission仍非通过，不将本地门禁冒称远端CI全绿。 |

| 安全项 | 结果与证据边界 |
| --- | --- |
| SEC-01 | MCP/API缺请求凭证exit2、上游0；app四支路注入哨兵读计数0；HTTP前端也进入该断言。corpId缺省为空且不读本机profiles。 |
| SEC-02 | HTTP/UDS恶意代理/CA/路径/信任Env不生效，蜜罐连接0，进程Env改变0。 |
| SEC-03 | 敏感argv403，Token/ClientSecret诊断/日志/审计明文0；宿主raw-dump开关不导致请求业务载荷写进程流。 |
| SEC-04 | jailed相对穿越/绝对越界/软链接逃逸阻断，disabled拒绝IO，ephemeral各终态清理；嵌套CWD受同一边界控制。 |
| SEC-05 | 禁用命令及前置flag变体403，执行引擎进入0；规范target检查保留，路由优化不作为授权。 |
| SEC-06 | 必须确认的创建/删除缺yes在100ms内拒绝，上游写0；help/dry-run不误触发确认。 |
| SEC-07 | 413、429、输出截断、504/124、真实SIGTERM readyz503/拒新/排空退出0、UDS清理与强制停机预算均通过。 |

## Suite 4 性能与 10 分钟 Soak

复现（先构建；Mock/凭证由工具自行隔离，stderr/stdout不包含真实业务数据）：

```sh
make build
env -u CODEX_HOME DWS_PACKAGE_VERSION=0.0.0-test ./scripts/acceptance/bench-server-mode.sh \
  --count=200 --soak=10m --qps=100 --output /absolute/owned/suite4.json
# CI快速版：不冒称10分钟压测
go test ./internal/server/perfprobe -run TestQuickSoak
```

每一对比均使用同机本地回环 Mock MCP，串行200次HTTP与200次真实CLI子进程，
另各测32并发200次。Soak使用32 worker、100 QPS开环，实际运行至少600秒。
基线/结束均在自有连接池静默、worker退出后执行runtime.GC；运行中每30秒记录资源。
默认严格退出：延迟/相对加速/错误/资源任一阈值失败即exit1。`--enforce=false`只用于
测量或短CI，不能作为验收通过回执。

| 指标 | 优化前 / 完整树 | Phase4 |
| --- | --- | --- |
| HTTP串行P50/P95/P99 | 14.300 / 16.396 / 16.620 ms | 0.698 / 1.074 / 1.454 ms（串行200次，错误0；目标全部通过） |
| 32并发吞吐 | 244.95 req/s（初始基线） | 3951.00 req/s；相同32并发CLI 9.748 req/s；两者各200次，错误0 |
| 实际CLI子进程P50/P95/P99 | 初始586.275 / 601.103 / 652.403 ms | 650.439 / 786.199 / 992.506 ms（当前同机测量） |
| 相对子进程P95降低 / 吞吐倍数 | 初始97.27% /24.43x | 99.8634% / 405.31x（阈值≥60% / ≥3x） |
| 构树微基准3轮20x | 完整树18.342–19.367ms，20.433MB/op（当前同机负载） | 路由树0.285–0.297ms，0.501–0.502MB/op；CLI完整树未删减。 |
| HTTPS复用回归 | Phase2 TLS Mock 11/12=91.7% | 本轮额外 `-race` TLS Mock **99/100=99%**，Token/Header错配0、蜜罐连接0、进程Env改变0；18.49s。 |
| 真实10分钟Soak | 不以短跑替代 | 600.438s，59998请求，99.924QPS，错误0；GC后HeapInuse 97148928→85123072 B（-12.3788%）；Goroutine 3→3，FD 6→6；运行中FD在10–14间有界波动。 |

性能测量采用非race服务；race另行用于隔离/正确性。本机同时执行全量验证，
CLI启动延迟存在调度波动；这些数据是本机实测而非生产SLA，相对指标均按同机同Mock计算。第二次冻结代码测量Mock RTT P99为0.170ms；第一次完整10分钟实测亦通过（59988请求、堆增长-0.4658%），两轮原始JSON均保留。本轮按最新触发要求判断HeapInuse增长<15%；负增长表示回收，不作为内存泄漏。资源探针只关闭自身client/runtime
idle池，不强制清理Mock对端连接。FD读自身/proc/self/fd，Darwin使用fcntl遍历实际
RLIMIT_NOFILE；不可观测时返回-1并拒绝宣布资源验收通过。原始失败与探测结果保留。早期全量尝试发现重试诊断污染JSON、dry-run输出兼容及安装夹具受NO_INSTALL影响，修复后对应定向回归全部通过；早期失败日志不计为通过。

## Stage 2 双预设

冻结代码重建真实二进制后，双预设 **44/44 PASS**，总耗时 **26.191s**（原始逐项回执见外置 evidence）。

- A：真实`./dws serve`、UDS mode0600、jailed、绝对既有root；验证受控落盘与越界拒绝。
- B：TCP loopback、disabled、max-concurrency32；验证无宿主IO、鉴权、Env与资源限额。
- 两者都验证真实SIGTERM：readyz503、拒新、在途完成、exit0；UDS无残留。

## Stage 4 Blocker 签字清单

- [x] Suite 1与全仓标准测试：全仓普通测试 exit0（phase4-standard-frozen.log）。
- [x] Suite 2：execctx/server/app/helpers/shortcut全包race exit0，0 data race、0失败。
- [x] Suite 3：SEC-01–07通过，凭证/Trace/输出串话0。
- [x] Suite 5：构建+六项策略+三平台编译exit0，原始命令/耗时见phase4-frozen-gates.json。
- [x] Stage 2：UDS jailed + TCP disabled，44/44 PASS。
- [ ] Stage 3：**待人工执行**，本轮未发真实线上钉钉请求。
- [ ] Reviewer批准 / 正式Code Admission：**待人工**；PR按要求保留Draft。

技术项目将按最终实测勾选；Stage 3 / Review / CI不能以本地Mock替代。

## 待人工执行的 Stage 3 灰度联调清单

前提：维护者核准评审与准入后，另行授权真实测试组织/账号/对象；当前未授权执行。
只在测试组织开展，配置受控网关/代理/信任根，不向生产全员群发送内容；原始业务数据
与凭证留在仓库外的受控证据目录。记录部署准确SHA、服务PID、配置与回滚负责人。

1. 测试账号A/B的Token仅通过Header注入，各并发查询contact/calendar/todo只读入口10次，
   人工核对身份/组织/返回范围；用GET /v1/schema选取当前精确命令与参数，不猜接口。
2. 真实Agent沙箱使用UDS+jailed，至少3轮连续toolCall，包含查询与获准的文件读取/导出；
   核对现有Skill输出兼容、CWD隔离、文件路径/权限与性能证据。
3. 错误/过期Token调用真实测试网关：exit2，禁止本地refresh/profile/keychain回退；
   检查请求/服务/审计日志无明文Token、ClientSecret或业务载荷泄露。
4. 在Owner明确批准的测试对象上验证确认保护：缺yes无写、明确确认后带yes执行，
   同账号只读回读验证实际结果；记录对象ID、授权与回退，不把受理当完成。
5. 关联healthz/readyz、request_id/trace_id与脱敏日志；混合账号/超时/无效参数，
   任一串话、凭证回退、越权文件访问或真实副作用超出批准范围立即中止。
6. 对已记录的服务PID执行受控SIGTERM，验证503/排空/退出/UDS清理；若需回退，恢复
   上一批准二进制或原CLI子进程模式。不得按进程名终止宿主daemon。
7. Owner与Reviewer补齐真实回执及CI准确H/T，重新评估本清单；不由Agent自动合并/发布。

## 最终结论与证据

- [ ] **GO**（需全部Blocker和真实签字完成）
- [x] **NO-GO（合入/灰度发布）**：当前Draft准入及人工Review、Stage3真实环境验证未完成。
- 本地技术交付结论：Phase0–4本地实施与列明验证通过，独立提交推送更新草稿PR；生产灰度、人工Review及正式准入仍待维护者。
- 原始日志、完整SHA、命令退出码、缓存复用与失败探测：DWSH-7408本阶段交付附件。
- 仓库内数值摘要：`docs/acceptance/server-mode-suite4-results.json`。


## 2026-12-03 增补：原生 CLI Client 代理（DWSH-7408）

上文Phase0–4实测数据对应`2ace898b`，保留历史验收含义；本次增量只按V1–V4范围重跑相关race、双预设与策略，不将历史164包普通测试冒称最新增量全仓重跑。

在 Phase4 提交 `2ace898b` 后增量提供 `DWS_SERVER_URL`：

```sh
# 服务端不受 DWS_SERVER_URL 影响
./dws serve --listen unix:///absolute/dws.sock --fs-mode disabled
# 另一个终端；未设置该变量时仍走原CLI完整树
DWS_SERVER_URL=unix:///absolute/dws.sock ./dws contact user --help
DWS_SERVER_URL=http://127.0.0.1:8080 DWS_TOKEN=... ./dws todo task get --task-id ...
```

支持HTTP、HTTPS（正常系统TLS证书校验）和绝对路径UDS。代理在CLI入口、worker分流之后、
本地身份采集和CLI构树之前执行；不读取Keychain、profile、runtime token缓存。同步上游后，进程入口会先启动一次尽力而为的遥测清理；这是进程级维护动作，不是代理请求身份解析。
CLI `--token`/`--access-token`、`--client-id`/`--client-secret`（含等号和camelCase兼容拼写）
从argv移除并进入Header。凭证优先级：显式CLI Token；显式CLI App覆盖环境Token；否则
`DWS_TOKEN`、`DWS_ACCESS_TOKEN`，或`DWS_CLIENT_ID`+`DWS_CLIENT_SECRET`。不同时发送Token与App secret。
`DWS_AUTH_TYPE`默认`user`，服务端入口将`user`规范化为已有`oauth`；也接受`oauth|pat|app`。
`DWS_CORP_ID`、`DWS_USER_ID`、`DWS_LOGIN_REGION`映射身份Header；不把整个客户端环境发给服务。

CLI 代理默认使用请求根目录，不发送宿主绝对工作目录。非 TTY stdin 透传，stdin 和完整编码请求上限均为 4 MiB。
使用 HTTP 接口显式指定 cwd 时，服务端仍执行沙箱路径校验。
`--timeout`或`DWS_SERVER_TIMEOUT`支持秒数或Go duration（1ms–5m），默认30s；
映射timeout_ms，HTTP预算额外2s以接收服务端504诊断。未设置URL或serve/内部worker保持原路径。

HTTP200按字节还原stdout/stderr和业务exit_code；截断增加stderr提示。协议拒绝为非零，
504映射4，连接失败/429/5xx不可用映射5，其他协议拒绝通常3。非JSON错误不回显原文；
诊断不回显URL/凭证，拒绝携带userinfo/query的URL、不跟随重定向、不使用环境HTTP代理。
没有静默本地执行回退；服务未启动时明确失败。

新增 `internal/server/client_test.go`、`cmd/server_proxy_test.go` 与
`test/servermode/client_test.go` 覆盖三协议、输出/退出码、stdin/CWD、显式凭证、
无本地回退、大小/超时/重定向/不可用与入口绕过；
`scripts/acceptance/verify-server-client.py ./dws` 用真实服务演示local/proxy help及auth拒绝，
结束后SIGTERM清理，未进行真实业务调用。实测命令、提交完整SHA与结果回填本次触发线程。

隔离基线1024→1029（净+5）：新增读取仅在`cmd`入口；复用既有argv快照减少重复读取。
`internal/server/client.go`注入环境/IO/CWD，不读取任何进程全局；`ExecuteRequest`/`ServerRuntime`未改。
原Stage3人工灰度、Review和Draft准入条件仍未完成，本增补不改变NO-GO发布结论。


本次V1–V4初轮实测：相关cmd/server/execctx/servermode全包race与app相关用例通过；
双预设44/44 PASS；构建、六项策略与三平台编译exit0。独立V4演示中，本地/代理help
均exit0、stdout3202字节；代理auth status为HTTP403/exit3，本地auth status为exit0；
缺失socket为exit5，服务SIGTERM退出0。演示耗时与完整stdout/stderr、最终SHA补跑结果
以DWSH-7408本次触发线程附件为准；不把单次演示耗时作为生产SLA。

## 后续全指令审计已收口（2026-12-09，DWSH-7408）

原 `be05c318` / `0ae31353` 阶段为 1,367/1,735；本轮按用户拍板继续完成，源码修复提交 `86efe3b655cf95f6217ee18a79a0e4bb301896ef`。独立完整重跑 **1,735/1,735、0 失败、0 未执行**。1,530 条可执行业务两端全部 exit 0，分别实际命中本地 Mock 1,975 次、请求/返回一致；176 条禁用入口全部 HTTP403/上游0；29 条本地/既有拒绝契约保持一致。未删减公开命令分母。

Webhook 两入口按用户决定禁用；PAT 浏览器策略仅读写请求沙箱，disabled 拒绝；补齐旧 helper Context、标准流、真实文件传输、请求路径/检查点/锁、数字员工元数据与白板图片恢复回执隔离。隔离基线 **1029 → 1009**。

指定完整 race（app 1916.254s）及扩展包、18 个 Python 回归全部通过；双预设 **44/44 PASS**、CLI Client、6 项策略、3 平台编译全部 exit0。完整逐命令合法 argv / Mock 参数 / 双端命中、退出码、stdout/stderr 与修复记录见 [全量收口报告](server-mode-all-commands-report.md)、[1,735 条索引](server-mode-all-commands-matrix.json)、[原始 JSON 无损归档](server-mode-all-commands-transcripts.json.gz)、[精确命令回执](server-mode-all-commands-receipts.json)。原始 JSON 602,671,823 B，gzip 12,865,125 B，解压 SHA 一致。

本节为本次扩大范围后的真实回归，不把 Phase0–4 的历史性能/Soak 数值改称最新重跑；历史数据和 Stage3 人工真实环境清单保留。PR仍为Draft，Stage3、人工审查和合入/发布准入仍待维护者，本地验收不撤销原 NO-GO 发布结论。最终交付SHA绑定本资料提交与任务线程回执。

## DWSH-7831：同步 main 与验证 SOP

合并代码基线为 `3a6eb5ba4cdca5c7dae1204b7e286680f19a7eec`，其父提交分别为原 Server head `65f4e01a21cd17baaab729ddd3550204f0ccc363` 和上游 main `94fe317f83faa57b74401513a6494c9b70e248f1`。合入保留上游功能和请求级调用器、审计、上下文和文件隔离。`chat crypto` 涉及宿主密钥库，Server 对该入口返回 403，其他路径也不得通过 Server 打开该本地密钥库。批量审批的 `@file` 在 Server 中使用请求文件系统；CLI 原有文件处理保持不变。隔离清单只增加经核查的 CLI 文件读取、进程启动代码和 Server 已拦截的本地密钥库清理项。

### 本地验证流程

1. 锁定源代码完整 SHA 与目标 main；执行 `make build`。
2. 执行 `env -u CODEX_HOME DWS_PACKAGE_VERSION=0.0.0-test go test -race -timeout=60m ./cmd ./internal/execctx/... ./internal/server/... ./internal/app/... ./internal/pipeline/... ./internal/pat/... ./test/servermode/...`。
3. 运行 `./scripts/acceptance/verify-server-mode.sh`、`./scripts/acceptance/verify-server-client.py ./dws`、`go test -v ./internal/server/perfprobe -run TestQuickSoak`。
4. 按 [全量命令报告](server-mode-all-commands-report.md) 的复现流程生成最新命令树与 Schema，在 Darwin loopback-only 沙箱及本地 Mock 中逐条执行双模式比较；核对总数、失败数、未执行数、业务命中和新增命令。不得在生产网络或使用真实凭证执行。
5. 运行 `scripts/policy/check-server-isolation.sh`、`check-manual-cobra-parsing.sh`、`check-typed-validation-errors.sh`、`check-generated-drift.sh`、`check-cobra-patch.sh`、`check-schema-catalog.sh`；分别记录退出码和 Schema 数量。对 `linux/amd64`、`darwin/arm64`、`windows/amd64` 分别设置 `GOOS`、`GOARCH`、`CGO_ENABLED=0` 执行 `go build ./...`。
6. 保存各命令原始输出、退出码、耗时、工具链、完整 SHA 与工作树状态；失败或未执行项必须显式标记，修复后复测受影响范围。

### PR 合入及 Stage 3 灰度 SOP

1. 推送经核验的分支，回读 PR 的 head、base、Draft、冲突状态和检查；若 base 更新或出现冲突，重新核对并验证。保持 Draft，交由人工 Review。
2. 维护者审核隔离变更、失败项和回退方案，并按仓库合入策略确认批准与必要检查；仅经明确授权后由维护者合并，不以本地通过代替审批。
3. 灰度前由发布负责人确认目标环境、隔离策略、凭证、观察指标与回滚责任，按已批准的 Stage 3 方案从小范围开始；真实业务操作需另行授权。
4. 监控错误率、超时、资源、跨租户隔离与凭证泄露信号；异常时按预定开关或版本回退，保留日志并复核恢复。灰度结果、正式发布与回滚均需独立记录，不能由本地测试推断。

### DWSH-7831 本地实测回执

代码快照 `3a6eb5ba4cdca5c7dae1204b7e286680f19a7eec`；模拟契约修正提交 `0270bb79f0d68106763c3812b7327e244811be6d` 只更改验收驱动与模拟工具清单。Go 1.26.7，Darwin/arm64。耗时为墙钟秒数；以下不代表 CI 或人工审批。

| 验证 | 退出码 / 耗时 | 结果 |
|---|---|---|
| `make build` | 0 / 5s | darwin/arm64 |
| `env -u CODEX_HOME DWS_PACKAGE_VERSION=0.0.0-test go test -race -timeout=60m ./cmd ./internal/execctx/... ./internal/server/... ./internal/app/... ./internal/pipeline/... ./internal/pat/... ./test/servermode/...` | 0 / 1,519s | 全部指定包通过；app 1,503.710s；部分未改变包使用 Go 测试缓存 |
| 双预设 `verify-server-mode.sh` | 0 / 18s | 44/44，脚本计时 17,334.4ms |
| `verify-server-client.py ./dws` | 0 / 1s | 本地/代理帮助一致、403、缺失 socket、SIGTERM |
| `go test -v ./internal/server/perfprobe -run TestQuickSoak` | 0 / 9s | 1 个测试通过 |
| `check-server-isolation.sh` | 0 / 1s | 1,024 词法项，无新增未审项 |
| `check-manual-cobra-parsing.sh` | 0 / 1s | 通过 |
| `check-typed-validation-errors.sh` | 0 / 8s | 通过 |
| `SCHEMA_CACHE_PROTO_CHECK=1 ./scripts/policy/check-generated-drift.sh` | 0 / 58s | 通过，含固定版本 protoc 生成一致性；初次默认检查 0 / 82s 但跳过该子项 |
| `check-cobra-patch.sh` | 0 / 4s | 通过 |
| `check-schema-catalog.sh` | 0 / 159s | 37 产品、1,628 工具 |
| `GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build ./...` | 0 / 8s | 通过 |
| `GOOS=darwin GOARCH=arm64 CGO_ENABLED=0 go build ./...` | 0 / 7s | 通过 |
| `GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build ./...` | 0 / 12s | 通过 |
| 全命令双模式回归 | 0 / 210s | 1,745 执行、1,745 通过、0 失败；本地和 Server 各 1,987 次本地 Mock 命中 |

全量分母包括业务 1,539、Server 禁用 177、本地操作 29；较历史 1,735 增加 10。首次执行 1,745 条中 10 条因上游新增能力的 Mock 声明或响应缺失失败，修复模拟契约后全量重跑，而非只跑失败子集。回归逐条结果及请求参数为合成夹具，见 [压缩记录](server-mode-dwsh-7831-transcripts.json.gz)；原始 JSON SHA-256 `9a1776ffc3fa9833da287f53086c4afd7c109860e896d88716774d211b237742`，压缩文件 SHA-256 `7cf7c9a21ebaa3b48862cb4a351c680233a45a4ccdd8e6d29d391d5bae1efc7e`。模拟网络隔离自检通过，未向真实钉钉发送写请求。

[原始验证日志](server-mode-dwsh-7831-logs.tar.gz)包含构建、race、验收、各策略、三平台编译与全量回归输出；SHA-256 `3ce3498b49d1cf1f332f9e9e667d99794af0e239ba2bc8321f84a92fe993343a`。最终资料提交仅增加文档和验证产物；测试执行时的代码树与合并代码提交相同，回归驱动使用上述模拟契约提交。执行前曾因源码变化主动中止一次旧快照 race；不将中止结果算作通过。
