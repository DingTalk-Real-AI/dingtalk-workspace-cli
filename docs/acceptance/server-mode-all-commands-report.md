# Server 全指令双模式闭环验收

任务：[DWSH-7408](https://costack.alibaba-inc.com/dws-harness/workbench/tasks/DWSH-7408)；[Draft PR #1682](https://github.com/DingTalk-Real-AI/dingtalk-workspace-cli/pull/1682)。

本轮在 `feat/server-mode`、`0ae31353f071eb518216d2a6b08c625c4337793d` 基础上继续修复原 368 个未通过项。当前二进制与实时 Cobra/完整 Schema 的独立完整重跑为 **1,735 / 1,735，失败 0**；未用历史通过项相加充当最终验收。

## 清单与执行结果

Cobra 2,116 个节点、1,609 个公开可运行叶子；完整 Schema 37 个产品、1,618 个工具/唯一路径。并集 1,732 个规范路径，加 `help` / `--help` / `--version` 3 个运行时入口，共 **1,735**。别名保留在规范路径行，不重复计数。相对旧清单无新增、无删除；实时节点差异仅为表单题目创建等待参数、工具栏删除校验元数据。

| 分类 | 条数 | 本地 | Server | 判定 |
|---|---:|---|---|---|
| 可执行业务 | 1,530 | 全部 exit 0，1,975 次真实 Mock HTTP 命中 | 全部 exit 0，1,975 次真实 Mock HTTP 命中 | 返回与请求参数一致，零未命中 |
| 本地操作、展示、既有退役/能力保护 | 29 | 17 条 exit 0；12 条按既有拒绝契约返回 | 同本地 | 29/29、上游 0 |
| Server 策略禁用 | 176 | 仅执行真实二进制 `--help`，全部 exit 0 | 实际禁用路径 HTTP 403、上游 0 | 176/176 符合策略 |
| 合计 | **1,735** | | | **1,735 通过 / 0 失败** |

每端 1,975 次命中包含：1,831 次 `tools/call`、95 次 `tools/list`、24 次 PUT、24 次 GET、1 次流式 multipart POST。除原生 `api` 的实际 HTTP GET 外，每条业务命令均有真实 MCP 工具调用，未将仅服务发现当成业务成功。`+build-plan-verify` 先在两端分别真实执行构建计划生成检查点，前置调用单独留档，不混入目标指令命中。

业务通过必须同时满足两端 exit 0、上游命中 >0、规范化 stdout 相同，以及全部上游 method/path/tool/关键参数序列相同。二进制上传比较原始字节 SHA-256；multipart 比较字段、文件名、大小与内容 SHA-256，不比较随机 MIME boundary。8 个已声明 `pending` 的异步/状态读取结果保留其 pending 语义，不据此宣称远端异步操作完成。策略禁用行的原始比较可为 different，预期就是本地帮助与 Server 403 的差异，不算业务等价成功。

## 分类审查：分母保持 1,735

按本次用户拍板，`chat message send-by-webhook` / `chat +messages-send-by-webhook` 加入 Server 禁用，CLI 保持原样。另将会换票并持久化宿主 Profile 的 `dingtalk-tag manage login` 纳入既有 auth/profile 禁用策略，补齐登录别名入口；没有禁用其余数字员工业务。

根据实际实现，原候选中的 `aitable +task-report`、`dingtalk-tag channel binding`、`whiteboard render` 属于本地操作；以下七条有既有、无条件的能力/退役保护，保留行并要求两端相同错误、非零退出、上游 0：

- `aisearch +search-behavior` / `aisearch +search-enterprise`：`aisearch/aisearch.go` 的 capability_unavailable。
- `chat media upload`：`helpers/chat.go` 已下线保护。
- `ding +send-by-message`：`ding/common.go` 的 write_fixture_unavailable。
- `live +list-my-lives`：`live/live.go` 的 capability_unavailable。
- `pat +authorize`：`pat/pat.go` 的既有 routed 保护。
- `todo +upload-attachment`：`todo/lifecycle.go` 明确未复制原子上传事务。

加上原有 5 条 command_retired，合计 12 条按拒绝契约验收；没有恢复退役能力。分类从业务 1,543 / 本地 19 / 禁用 173，调整为 1,530 / 29 / 176，全部原路径仍在矩阵。

## 生产修复与回归

| 具体指令/链路 | 根因及修复 | 主要文件 |
|---|---|---|
| 两条 Webhook | 按用户决定在归一化前后拒绝，显式 allow-list 不能绕过 | `internal/server/config.go`、`webhook_policy_test.go` |
| `pat browser-policy`、`pat +browser-policy` | 改为请求沙箱 pat_policy.json，disabled 拒绝，不读取宿主 patConfigDir | `internal/pat/browser_policy.go`、`internal/shortcut/pat/pat.go` |
| 文档媒体、下载/导出、钉盘文件、闪记导出 | 请求绝对路径与仅接受相对路径的旧 helper 冲突；统一请求根、保留目录意图与用户路径显示；临时文件、发布/清理使用 os.Root | `internal/app/request_files.go`、`internal/execctx/*`、`internal/localio/*`、doc/drive/minutes helpers/shortcuts |
| 文档/HTML/Markdown/邮件/白板/AI 表附件的实际传输 | 旧 GET/PUT 绕过已配置网络策略，部分 CLI 下载 DNS 失败；全部遵循可信 netpolicy，保留 TLS、重定向与 URL 校验 | `helpers/doc.go`、`markdown_diff.go`、`mail.go`、`whiteboard_export_download.go`、`aitable/attachment_composite.go` |
| `drive comment list` | 丢弃命令 Context，Server 调到默认 Caller 并 panic；传递请求 Context | `helpers/file_comment.go` |
| `chat toolbar remove-custom` | 旧委托调用的确认校验标记缺失；在 LeafSpec.Validate 完成参数校验，保持 --yes 保护 | `helpers/chat/toolbar_remove_custom.go`、`chat_toolbar.go` |
| `aitable form questions create` | 复用字段创建 RunE，却漏挂 wait / wait-timeout，默认 0 导致未发请求；补齐独立 flag | `helpers/aitable.go` |
| 数字员工 binding/reply/operator-private | 请求路径读取全局 Profile 与宿主元数据；改为请求 profile 参数、AuthContext 与沙箱 .dws 元数据 | `helpers/deap_agent_binding.go`、相关 channel / lifecycle / access_policy helper |
| AI 表构建计划、检查点、恢复日志、导出 | 宿主身份/路径依赖；运行时冻结可信路由，身份绑定请求凭证与组织；沙箱文件、锚定 fd 的 OS 锁、原子发布 | `app/execute_request.go`、`event/lock/lock.go`、`shortcut/aitable/*` |
| `pat chmod` | Server 输出落到进程 stdout；兼容授权还临时修改进程 Env；改用请求输出和 Trace Context，CLI 原输出语义保留 | `internal/pat/chmod.go`、`app/request_auth.go` |
| `chat +messages-resource-download` | 校验和发布依赖进程 CWD；改为请求相对/绝对路径、临时文件、原子覆盖或 no-clobber Link | `shortcut/chat/resource_download.go`、`resource_recovery.go` |
| `whiteboard +insert-image` | 图片快照与恢复回执使用宿主目录；改为请求根内读写、清理和回执更新 | `shortcut/whiteboard/insert_image.go` |
| 图片上传/下载输出路径 | Server 回执暴露内部展开路径，与 CLI 用户原输入不同；IO 使用解析后路径，回执用 PathLabels 恢复原拼写 | `helpers/image_upload.go`、`sheet_export_csv.go`、`mail.go`、`drive.go` 等 |

新增隔离测试覆盖 PAT/数字员工/AI 表文件、身份与锁、消息资源无覆盖发布、白板图片回执；所有临时 package-var 替换使用 testseam.Swap。本轮新增/调整的 Cobra 执行测试通过 corecmd.*ForTest。测试录制器仅经 ForTest 边界启用，CLI/Server 生产路径不读取录制开关、不调用录制器。

## 夹具、严格比较与原始证据

259 条业务用例使用成功单测录制的 argv、输入文件和 MCP 响应；其余 1,271 条使用声明/示例构造及逐项审核的正向 Mock 形状。录制成功本身不计分，全部仍须真实二进制双端执行通过；选中响应无显式 success=false / IsError 负向回执。复杂写入包含真实本地 HTTP 文件传输与读回，记录实际工具与参数。

比较只处理具名临时差异：自动 UUID（校验格式与命令范围）、两个“当前时间”查询的等宽窗口（偏移 <=5s）、任务耗时、已记录的请求/trace 时间字段。身份摘要、凭证绑定、业务字段、文件内容仍严格比较。图表/预览/白板图片回执有实际文件 SHA 或内容见证，不删除业务载荷来制造一致。

首轮完整重跑为 1,734/1,735；唯一剩余项是 ZIP 默认时间戳导致两端上传内容 SHA 不同。固定合成 ZIP 时间戳后，基于最新实时清单独立完整重跑 **1,735/1,735**。比较器、逐字节上传见证与流式矩阵读取器共有 18 个 Python 回归测试，包含错身份、错载荷、时间窗变化、截断/漏行、目录逃逸的拒绝测试。

完整原始 JSON 为 602,671,823 字节，gzip 无损归档为 12,865,125 字节。解压后 SHA-256 与原始文件一致：`cad23d662c46171579d7854921267b6c232ef9b5d2c9826d2170152fbab0bfe4`。

- `server-mode-all-commands-matrix.json`：1,735 条可检索索引，保留 argv、分类、Mock 参数、请求序列、双端退出码/命中/返回摘要、完整 stdout/stderr 的 SHA 与引用。
- `server-mode-all-commands-transcripts.json.gz`：上述完整 JSON（含全部 stdout/stderr 与原始响应），未因体积删行。
- `server-mode-all-commands-fixtures.json`：可独立复现的全部正向输入/嵌入录制响应；不需要原机器上数万个临时录制文件。
- `server-mode-all-commands-receipts.json`、`server-mode-all-commands-validation.log`：逐条验证命令、退出码、原始日志和校验和。

## 安全与范围

所有批量 CLI 子进程与 Server 都在仅允许 loopback 出站的 Darwin sandbox-exec 中，启动前非 loopback connect 自检为 EPERM。Mock 对 CONNECT 使用自建临时 CA 本地终止，绝不向目标主机转发；CA 仅注入测试子进程，未修改系统信任。CLI / Server 使用不同隔离 HOME；凭证全部合成，未读取真实 Keychain 或发送真实钉钉业务请求。请求 Env 的 Hard-Deny、URL/TLS/SSRF 策略未放宽。白板下载仅允许当前宿主可信网络策略指定的那个代理端点走代理连接；直连仍按公网 IP 校验，保留重定向凭据清理，复用进程连接池。

隔离基线 **1,029 → 1,009（净减 20）**。新增词法项仅为测试录制器的 4 处本地文件 IO、ServerRuntime 构造时冻结可信路由的 2 处 Env 读取；请求路径不得写进程 Env。既有 CLI/宿主管理入口保留原语义；基线是回归指标，SEC/race 才是执行隔离证据。

## 完整验证回执

源码修复提交：`86efe3b655cf95f6217ee18a79a0e4bb301896ef`；验收资料单独提交，完整交付 SHA 以 PR head / 本文件 Git 历史及 DWSH-7408 触发线程回读为准。验证时工作树源码与修复提交一致；原始日志见 validation.log，精确命令与 SHA-256 见 receipts.json。

| 命令/套件 | 实测结果 |
|---|---|
| `make build` | exit 0；官方 darwin/arm64 runtime payload 签名/附加成功 |
| 指定 `-race -timeout=60m` 完整命令 | exit 0；app 1916.254s；test/servermode 35.486s；无 race / fail |
| helpers/corecmd/localio/execctx/锁/变更 shortcuts 扩展 race | exit 0；helpers 687.606s |
| 全部 1,735 条实际双模式比较 | 1735 PASS / 0 FAIL / 0 未执行；每端业务命中 1975 |
| `verify-server-mode.sh` | 44/44 PASS，31930.5ms；UDS+jailed / TCP+disabled |
| `verify-server-client.py ./dws` | exit 0；真实二进制 local/proxy help、403、missing socket、SIGTERM |
| 6 项指定策略门禁 | 全部 exit 0；Schema catalog 37 产品 / 1618 工具 |
| 3 平台 `go build ./...` | linux/amd64 19.224s、darwin/arm64 21.132s、windows/amd64 22.603s，全部 exit 0 |
| Python 夹具/比较器/流式读取回归 | 5+9+4 = 18 tests，全部 PASS |

stderr 全量保留在原始留档；逐指令业务比较按约定核对 exit/stdout/上游参数，CLI Client 的字节还原另由其回归验证。

## 复现

Go 实测版本 1.26.7。先 make build；用 TestAllCommandsExportInventory 生成当前 Cobra 清单与临时 CA，用隔离 HOME 的 `./dws schema --all -f json` 导出完整 Schema，然后执行：

```sh
python3 scripts/acceptance/verify_all_commands.py \
  --inventory "$OUT/inventory.json" --schema "$OUT/schema.json" \
  --tls "$OUT/mock-ca" --binary ./dws --execute \
  --case-seed docs/acceptance/server-mode-all-commands-fixtures.json \
  --discovery docs/acceptance/server-mode-all-commands-mock-tools.json \
  --output "$OUT/matrix.json" --jobs 8 --go go
```

录制输入由 corecmd/shortcut 的 ForTest 接缝提取；正式验收不要求开启录制环境变量。驱动在非 Darwin 环境拒绝启动，避免没有等价网络隔离时执行批量命令；普通 Go 安全回归和跨平台编译不受此限制。

PR 保持 Draft；Stage3 真实钉钉环境灰度仍按原收官报告的人工清单执行。本轮技术验收不代表正式评审、合并或发布，任务保留待合并状态。
