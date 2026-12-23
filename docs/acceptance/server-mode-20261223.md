# DWSH-7831 Server Mode 增量验收（2026-12-23）

本次验证基于合并提交 `96d0f3198627f1c89e68d2443e0944e5a9a5990c`。第一父提交为 `355260a758043d840ef07d4354253cfde4fa8507`，第二父提交为上游 main 的 `77451c0b952a87f93d19c9a66e7c701b135b3418`。其后 `f9bfda761` 仅调整并行查询的比较器和测试。

## 本地回归

在 macOS arm64、Go 1.26.7 下使用独立 HOME 和短 TMPDIR。下表均为最终通过轮次。

| 检查 | 退出码 | 秒 | 结果 |
|---|---:|---:|---|
| make build | 0 | 16.59 | 本地二进制 |
| 核心包 race | 0 | 2020.84 | 10 包 |
| verify-server-mode.sh | 0 | 12.41 | 44 PASS |
| verify-server-client.py ./dws | 0 | 1.02 | 8 PASS |
| TestQuickSoak -count=1 | 0 | 8.01 | 用例 1.92 秒 |
| verify_all_commands.py --execute | 0 | 254.53 | 1799/1799，失败 0，未执行 0 |
| test_all_commands*.py | 0 | 0.10 | 20 项 |
| server-isolation | 0 | 0.72 | 1100 处，更新后无新增 |
| manual-cobra-parsing | 0 | 0.45 | 通过 |
| typed-validation-errors | 0 | 26.08 | 通过 |
| SCHEMA_CACHE_PROTO_CHECK=1 check-generated-drift.sh | 0 | 82.89 | 通过 |
| cobra-patch | 0 | 2.23 | 通过 |
| schema-catalog | 0 | 205.00 | 38 产品，1682 工具 |
| CGO_ENABLED=0 go build ./... | 0 / 0 / 0 | 29.11 / 20.83 / 23.63 | linux/amd64、darwin/arm64、windows/amd64 |

```sh
TMPDIR=/tmp env -u CODEX_HOME DWS_PACKAGE_VERSION=0.0.0-test go test -race -timeout=60m ./cmd ./internal/execctx/... ./internal/server/... ./internal/helpers ./internal/app ./internal/pipeline/... ./internal/pat/... ./test/servermode/...
```

按 `server-mode-all-commands-report.md` 的流程重新导出 Cobra 清单、Schema 和测试 CA。Mock 断开非回环连接，覆盖 1583 个业务入口、185 个禁用入口、31 个本地入口。首轮 EC 有 47 项失败。补齐灰度授权、服务发现、文件传输和业务回执后重新执行全部条目。测试脚本隔离并行任务的检查点与展示命令缓存，固定聊天查询起点，校验上传幂等键关联。并行状态查询按完整请求多重集比较，保留重复次数和业务结果顺序。

## 代码修正

- `internal/app/agent_metadata.go`、`context_command.go`、`runner.go`、`mcp_published_command.go` 保留请求身份和官方网关约束。服务请求不预取宿主凭证，不采集宿主运行时元数据。灰度请求、EC 单文件及批量上传改走请求网络策略，避免默认 HTTP 客户端绕过代理与 CA。
- `internal/helpers/aitable_catalog_read.go`、`chat_thread.go` 等使用请求 Caller 和 Writer。分页输出保留新版聊天投影，重试诊断遵守 JSON 输出约定。隔离清单调整覆盖本地连接器、Runner、钥匙串和运行时缓存。检查脚本未改。
- `internal/helpers/contract.go` 的两个导出入口及 `wiki.go`、`mail.go`、`chat.go`、`internal/shortcut/chat/chat_conversation.go` 的五个查询入口原来将参数错误作为内部错误返回。使用类型化校验后，非法 ID 和缺少必要选择条件均从 exit 5 修正为 exit 3。
- `internal/app/server_merge_test.go` 覆盖宿主凭证预取、灰度代理及五个读命令。`internal/helpers/contract_test.go` 校验非法导出 ID 不触发调用。

## 限定租户实测

仅允许一个测试租户。显式选择 profile，刷新前后核对组织与用户，每次子进程启动前校验允许和禁止的组织 ID。服务使用临时文件系统和独立 HOME。客户端凭证通过内存传入，Local 另显式指定 profile。三端先执行身份回读，未使用默认主账号。以下为客户端观测，未按网关日志独立计数。

- 刷新用例包得到 1682 / 244 / 1682 条。相对 1628 条历史清单，新增 54 个入口。54 个帮助请求中 8 个预期 403，46 个 EC 帮助在两端均无可比参数。7 个显式 dry-run 中 4 个禁用、3 个灰度不可见。新增 32 个只读探针中 3 个禁用、29 个 EC 不可见。三端 EC 回读均有 `gray_not_enabled`，未验证其真实业务成功路径。
- live-read --all 的 244 条均与 Local 同参比较，120 秒预算，耗时 423.65 秒。HTTP 成功 154，validation 43，禁用 28，灰度不可见 6，other 13。未分类到鉴权或限流。运行器返回 1，不能把全部条目计为成功或网关命中。排除禁用项后有一项首次分类不同，运动赛事计数三端复测均为 API invalid_request。13 个 other 逐条复测，两端均非零，12 项明确返回业务错误，另 1 项模板搜索原因未定。
- 最近会话在 15 秒预算下两种代理均返回 504，Local 约 35 秒完成。改为 120 秒后 HTTP、UDS、Local 均成功，耗时 36.32、37.35、39.72 秒。云盘最近项在不同通道均出现过成功和业务错误，未确认稳定的代理专属失败。
- 七个导出使用不存在的探针。合同项目和主体使用数值探针，三端均 exit 0，未核验异步文件内容。文档导出及提交三端均 exit 1，返回 doc_write_commit_unknown。云盘、表格、白板三端均 exit 1，出现 invalid。未创建文档、表格或导出测试源。
- HTTP、UDS 各创建一条仅本人执行的待办和一个个人听记标签，名称均有专用时间戳前缀。待办按返回 ID 读取、核对标题、修改并读回，再删除。删除后详情均 exit 1，另在三端查询创建者列表，均无测试项且无下一页。标签创建后列表可见，删除后名称与 ID 均不再出现。没有发送消息或操作存量数据。
- 对待办及听记标签删除命令使用虚构 ID。未确认时三端均为 exit 3 confirmation_required。确认后待办返回 1，标签幂等返回 0。实测账户、业务数据与凭证不入库。
