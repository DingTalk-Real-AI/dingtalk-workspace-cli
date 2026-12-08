# Server 全指令双模式验证记录（未验收完成）

任务：[DWSH-7408](https://costack.alibaba-inc.com/dws-harness/workbench/tasks/DWSH-7408)；交付对象：[Draft PR #1682](https://github.com/DingTalk-Real-AI/dingtalk-workspace-cli/pull/1682)。日期：2026-12-08～09。

**结论：完整清单已执行，100% 可执行/一致性目标尚未达到。不得据此将 PR 转为 Ready 或声明 V1–V4 全通过。** 基于 `aeceea749fcb655fd96436dc9d8d2e6cb9b1d4c7`，独立生产修复提交为 `be05c318ee720f77bdaca173a774ba5fd39796a4`。后续提交保存本报告、夹具及失败矩阵；最终提交号以 PR head 和任务回复回读为准。

## 清单与计分口径

`TestAllCommandsExportInventory` 遍历实时完整 Cobra 树，导出 2,116 个节点、1,609 个公开可执行叶子。真实 `./dws schema` 导出 37 产品、1,618 个唯一工具路径。两者取并集得到 **1,732 个规范路径**（包括 114 个非 Schema 公开叶子、123 个非公开叶子集合中的 Schema 兼容/父级/隐藏入口），另加 `help`、`--help`、`--version` 三条运行时展示入口，共 **1,735 条矩阵记录**。别名保存在对应规范路径记录中，不重复充当新工具计数。

| 分类 | 总数 | 本轮通过 | 未通过 |
|---|---:|---:|---:|
| 业务执行候选 | 1,543 | 1,178 | 365 |
| 本地操作/明确退役入口/展示 | 19 | 16 | 3 |
| 既有 Server 策略禁用 | 173 | 173 | 0 |
| 合计 | **1,735** | **1,367** | **368** |

业务成功必须同时满足：两端 exit 0、两端有实际 Mock HTTP 请求、归一化 stdout 相同、实际上游 method/path/tool/arguments 相同。两端同样报错仍失败；“零命中但 exit 0”仍失败。本轮这种零命中成功记录为 0。现有 `pass` 不能解释为所有夹具均已合法：仍有必填参数、枚举、复合流程响应形状等夹具缺口，因此 V1 仅清单覆盖完成，合法可执行用例覆盖未完成。

业务本地模式：1,193 条 exit 0、1,486 条有命中，共 1,776 次最终尝试上游命中；Server：1,192 条 exit 0、1,473 条有命中，共 1,751 次。上述命中包含实际发现/编排步骤，不能把发现请求单独解释为成功的业务写入；最终通过仍要求整个命令 exit 0 及两端请求序列一致。自适应失败尝试另外保留在原始记录，不混入最终尝试次数。

禁用命令的本地侧仅执行 `--help`，避免修改宿主认证、安装软件、启动监听等副作用；Server 侧使用实际禁用路径，全部 HTTP 403、上游 0。此结果证明策略拒绝与本地帮助兼容，**不证明这些管理命令在本地实际执行了修改动作**。五条明确退役命令保留并要求 `command_retired`、exit 3、上游 0，不恢复已退役能力、不算业务成功。

## 真实执行环境

macOS Darwin；官方 `make build` 产出的真实二进制；本地临时 jailed 工作区。每条命令拥有独立 CWD，两模式之间重置输入文件。CLI 用隔离 `local-home` 的合成 file-keychain 凭证；Server 使用另一份 HOME，并由 Header 注入合成 Token/CorpID/UserID/Trace。不会从执行人的真实配置或 Keychain 取凭证。

所有批量 CLI 子进程和 Server 进程均套 Darwin `sandbox-exec`：仅允许 loopback 出站、拒绝浏览器/osascript 执行与 Apple Event。启动前对 TEST-NET 地址的 connect 自检得到 EPERM。Mock 代理对 CONNECT 使用自建临时 CA 的本地 TLS 终止，**不连接目标主机**；仅在子进程的 `DWS_CA_BUNDLE` 信任，未修改系统信任或 Keychain。上传使用符合现有域名/443 校验的假 OSS URL，没有放宽上传 URL、TLS 或 SSRF 门禁。批量子进程环境采用白名单，不继承执行人的代理、凭证或 Agent 配置。

## 已落实的生产修复

| 位置 | 根因及修复 | 回归 |
|---|---|---|
| `internal/app/legacy.go` | Server 薄 chat 路由不含完整 shortcut 叶子，却执行完整树兼容注解，触发构树 panic。仅完整树执行该严格注解，CLI/Schema 完整树断言不变。 | `TestAllCommandsRetiredChatPreservesFailureContract`；全量 chat 路由实测 |
| `internal/app/execute_request.go` | 请求错误边界遗漏 CLI 的统一 ResultStore/错误 envelope；弃用提示因绑定 Out 混入 stdout。对齐 CLI 已发结果处理与统一错误封装，将请求自有命令的弃用提示还原到 stderr。 | 退役 chat JSON、ExecuteRequest 隔离回归 |
| `internal/app/request_files.go` | URL-or-file 的 `--image` 被错误解析为本地路径，导致 URL 改写或 disabled 模式误拒绝。保留有效 HTTP(S) URL，由所属命令继续做网络校验，本地文件仍执行 FS 检查。 | `TestRequestImageURLIsNotAHostPath` |
| `internal/app/server_backend.go` | admission 路径遇位置参数后停止，遗漏其后的 `--yes`。停止路径匹配后仍扫描已知 flag；不把其他 flag 的值当确认；bool 与 Cobra ParseBool 一致。 | `TestAllCommandsAdmissionReadsTrailingConfirmation` |
| `internal/pipeline/flagmatch.go` | Cobra 延迟安装的 `--help` 被模糊纠错成 `dev mcp tool` 的 `--http`。保留 help 控制 flag，其余纠错保持。 | `TestFuzzyMatchPreservesLazyCobraHelp`；173 条禁用路径帮助/403 实测 |

这些修复未修改禁用集合、未删工具、未削弱安全校验。矩阵中的失败也可能是夹具问题，不能据此随意改变生产校验让假数据通过。

## 尚未解决的差距与待决策项

两个结构化问题已在原触发线程发出，尚无用户选择：

1. `pat browser-policy`、`pat +browser-policy` 是宿主策略管理。隔离实测确认会向 jail 外的测试 HOME 配置写 `pat_policy.json`。推荐明确 Server 403；另一方案需设计请求级策略存储及生命周期。当前两条均强制失败，未擅自扩大禁用集合，也未把宿主落盘当成功。
2. `chat +messages-send-by-webhook`、`chat message send-by-webhook` 的自身必填 `--token` 是机器人业务凭证，会遮蔽根 OAuth flag。现有 SEC-03 禁止 argv 明文 Token，现有 Client 会将其误映射为 OAuth Authorization。推荐独立业务凭证 Header/请求上下文与全链路脱敏；另一方案是明确 Server 403。未放宽 SEC-03、未把 OAuth Token 冒充 Webhook Token。

仍有独立于上述决策的未完成工作：旧文档/文件 helper 读取进程 CWD，和请求预处理改写成绝对路径后的相对路径校验冲突；部分下载返回路径基准不同；部分 SDK/legacy 安全确认或错误结果不一致；复合流程 Mock 返回形状、枚举/DSL/文件内容夹具尚需逐项完善。它们仍保留为失败，不能把全部 368 项归因于这两个待决策问题。

本轮业务 exit_code 不同的路径为：`aitable +workflow-disable`（本地 -9，原因未确认）、`chat +messages-send-by-webhook`、`chat message download-media`、`chat message send-by-webhook`、`chat toolbar remove-custom`、`doc +checkpoint-update`、`doc +download-overwrite`、`doc +export`、`doc +import`、`doc +media-insert`、`doc +media-upload`、`doc +resource-download`、`doc download`、`drive comment list`、`drive download`、`drive download-version`、`html fetch`、`html patch`、`markdown fetch`、`markdown patch`、`minutes +download`、`minutes +export-pack`。其余失败及两端具体 argv、exit、请求、错误摘要全部见矩阵，不能把“exit 相同”当作业务一致成功。

## 回执与证据

- `make build`：exit 0。
- 新全量双模式验证：exit **1**，1,367/1,735 通过；完整清单执行率 100%，业务一致成功率 1,178/1,543。
- 定向修复 `go test -race ./internal/pipeline/... ./internal/app -run 'Test(Fuzzy|AllCommandsRetired|AllCommandsAdmission|RequestImageURL|ExecuteRequest|ServerRoute)' -count=1`：exit 0。
- 扩大包回归 `go test -race ./internal/execctx/... ./internal/server/... ./internal/app/... ./internal/pipeline/... ./test/servermode/...`：exit **1**。execctx/server/perfprobe/pipeline/handlers/servermode 全过；app 包在默认 10m 总超时处终止，不能记为通过。未观察到 DATA RACE 报告不能替代完整通过。
- app 请求/路由/Phase 2/serve 定向 `-race`：exit 0，30.344s；此结果不抹掉扩大包回归的总超时。
- `verify-server-mode.sh`：exit 0，双预设 44/44 PASS，44,074.8ms。
- `verify-server-client.py ./dws`：exit 0，HTTP/UDS/真实二进制演示与 Client 单元契约通过，4.164s。
- 六项策略 `check-server-isolation`、`check-manual-cobra-parsing`、`check-typed-validation-errors`、`check-generated-drift`、`check-cobra-patch`、`check-schema-catalog`：全部 exit 0。隔离基线 1,029，无新增；Schema 37 产品/1,618 工具。
- Python 计分/留档契约单测：5 项，exit 0。显式 discovery 参数的二进制抽验 4 条中 3 条通过，api 夹具仍 exit 3/零命中，整体 exit 1；未把抽验当全量复验。

详细命令/退出码/日志校验值见 `server-mode-all-commands-receipts.json`。机器矩阵为 `server-mode-all-commands-matrix.json`：每条含路径、分类、argv、Mock 参数/候选来源、两模式命中次数/实际请求/exit/success、比较结论、待决策标记；大 stdout/stderr 保留摘要与 SHA-256，并引用原始 transcript。完整原始 JSON、库存、Schema、响应候选、Mock discovery、逐命令日志通过原任务附件归档；临时 TLS 私钥、测试 HOME、软件/二进制不进附件或仓库。

## 复现

先使用仓库 Go 工具链及 Node 完整安装目录，将 `CODEX_HOME` 从执行环境移除，设置 `DWS_PACKAGE_VERSION=0.0.0-test DWS_CONNECT_NO_INSTALL=1`。所有 evidence 输出放仓库外，不提交完整生成的 Schema 目录。

```sh
make build
DWS_ALL_COMMANDS_INVENTORY=/absolute/evidence/all-commands-inventory.json \
DWS_ALL_COMMANDS_TLS=/absolute/evidence/all-commands-mock-ca \
go test ./internal/app -run '^TestAllCommandsExportInventory$' -count=1
# 在隔离 HOME/config 中执行真实 ./dws schema，保存 all-commands-schema.json。
DWS_ALL_COMMANDS_FIXTURES=/absolute/evidence/all-commands-candidates.json \
go test ./internal/app -run '^TestAllCommandsExportMockCandidates$' -count=1
python3 scripts/acceptance/verify_all_commands.py \
  --inventory /absolute/evidence/all-commands-inventory.json \
  --schema /absolute/evidence/all-commands-schema.json \
  --tls /absolute/evidence/all-commands-mock-ca \
  --candidates /absolute/evidence/all-commands-candidates.json \
  --discovery /absolute/evidence/all-commands-discovery.json \
  --output /absolute/evidence/all-commands-next.json \
  --binary ./dws --execute --jobs 8 --adapt 6
python3 scripts/acceptance/summarize_all_commands.py \
  /absolute/evidence/all-commands-next.json /absolute/evidence/matrix.json
python3 scripts/acceptance/test_all_commands.py
```

`--discovery` 明确传入本轮从实际工具调用和 missing-tool 诊断提取的 648 个 Mock 广告名，与第四轮原先读取 round1 transcript 的工具集合相同；不代表这些工具全部执行成功。响应候选为 309 个工具的 1,634 个测试字面量，必须经真实命令成功才选用。基于预定义成功条件判定，不自动把观察结果改为预期。当前执行器仅声明支持带出站隔离的 Darwin；其他平台拒绝运行，未假称跨平台测试通过。

下一步须先确认两项安全协议取舍，继续修复文件上下文/响应夹具等余项，重跑完整矩阵至失败数为 0，并重新取得未通过/超时的回归结果；本报告保留当前失败证据，不作为最终收官报告。
