# 全局运行时参考

## 核心 HTTP 出口代理

下载出网失败或需要自定义代理时，先用 `dws config network show --effective` 查看脱敏生效来源，或用 `dws config network explain --url <目标URL>` 离线计算路由；这两者不证明网络可达。已覆盖的认证、MCP/OpenAPI、SafeChat 取密钥、localio/聊天资源传输支持全局 `--proxy auto|direct|代理URL` 与 `--no-proxy`，以及 DWS_PROXY/DWS_NO_PROXY。白板、Stream、升级/安装器和其他独立客户端尚未接入，不能由这些全局参数推断其路由。只有用户要求修改网络配置时，才使用 `dws config network set`；读取配置后不要自行清除企业代理或关闭 TLS 校验。


只在认证、profile、公开全局 flag 或输出格式不确定时读取本文件。命令与参数事实以当前
分支的 leaf Schema 和 Cobra Help 为准。

## 认证与 profile

日常业务命令会使用本地 OAuth 登录态，并在明确的 access-token 拒绝信号下自动刷新、
最多重放当前调用一次。不要从错误文本猜测 token 状态，也不要自行循环重试。

```bash
# 查看当前 profile 的登录态；读取 authenticated/token_valid 等真实字段
dws auth status --format json

# 列出全部账号及 isCurrent/isOrgCurrent
dws profile list --format json

# 本机浏览器登录；无头环境使用 --device
dws auth login --recommend --format json
dws auth login --device --recommend --format json

# 国际版 / 海外版（.io）登录必须加 --intl；无头环境再加 --device
dws auth login --intl --recommend --format json
dws auth login --intl --device --recommend --format json

# 只指定本次组织/账号，不持久切换默认 profile
dws auth status --profile <corpId>:<userId> --format json
```

- 同一条 IM 链路的目标解析、读取与写入必须使用同一 `--profile`。
- 用户明确国际版、海外版或 `.io` 登录意图时必须加 `--intl`，不得回退到国内 `.com`。
  `--intl` 只用于 `auth login`；后续业务命令根据当前或 `--profile` 指定的账号自动路由。
  `--intl` 登录默认英文文案与英文授权页，无需再设 `DWS_LANG=en`；需要中文时显式设置 `DWS_LANG=zh`。
- `profile list` 本身不刷新 token；`auth status --profile ...` 只检查/刷新选中的 token
  slot，不修改 `currentProfile`。
- `auth logout` 默认退出全部账号；传 `--profile` 才缩小范围。`auth reset` 会清除本地
  token，只有确认登录态需要重建时才使用。
- 宿主已注入认证时不要向用户索要 token、refresh token、AppSecret 或 webhook token。

### 可迁移认证包

只有用户明确要求迁移登录态时才使用：

```bash
dws auth export --output dws-auth.tar.gz
dws auth import --input dws-auth.tar.gz
dws auth status --format json
```

认证包包含敏感凭据和解密材料；不得打印其内容，迁移完成后按用户的安全策略删除。
平台/密钥后端限制以 `dws auth export --help` 与命令返回为准，不自行绕过。

## 公开全局 flag

| flag | 语义 | 默认/约束 |
|---|---|---|
| `--format`, `-f` | `json\|table\|raw\|pretty\|ndjson\|csv` | `json` |
| `--fields` | 逗号分隔的输出字段筛选 | 空 |
| `--jq` | jq 表达式过滤输出 | 空 |
| `--quiet` | 抑制 `--jq` 顶层缺键提示 | `false` |
| `--profile` | 一次性指定组织或账号；支持 CSV 多选的命令由运行时决定 | 当前 profile |
| `--timeout` | HTTP 请求与文件直传超时秒数（文件直传最低保留 5 分钟） | `30` |
| `--dry-run` | 请求预览 | 只有 leaf 明确支持时才代表可执行预览 |
| `--yes`, `-y` | 通过 Runtime confirmation gate | 仅在用户确认且最终 Schema 要求时追加 |
| `--verbose`, `-v` | 增加诊断信息 | `false` |
| `--debug` | 输出内部调试诊断 | `false`；不得泄露凭据 |
| `--mock` | 开发调试 Mock | `false`；不得当作业务成功 |
| `--client-id` / `--client-secret` | OAuth 应用凭据覆盖 | 必须成对、仅在明确配置任务使用 |

公开 Help 不提供通用业务 `--token` flag。Webhook token 等凭据只传给声明该 leaf
参数的命令；不要把某个 leaf 的 `--token` 推广成全局认证方式。

## 输出契约

### 成功输出

`--format json` 直接序列化命令的真实 payload；不存在适用于所有产品的固定
`{"success":true,"body":...}` 包装。读取 leaf 声明的字段，并保留以下完整性信号：

- 分页：`hasMore`、`nextCursor`、`nextPageToken` 等当前响应字段。首次请求不传游标，后续必须原样使用上一页返回的游标，并保持筛选、排序、页大小等查询条件不变。成功空页是合法结果：空页且续页游标非空时继续，空页且续页游标为空时正常完成；只有续页游标为空或命令明确返回 `complete=true` 才表示完整，不能因空列表报错、重试或判定漏查；
- 批量/编排：`ok`、`partial`、`failures`、`results` 等当前 Shortcut ledger；
- 写入：返回的稳定资源 ID、投递状态或逐项失败，不用退出码代替结果验证。

`table`/`pretty` 面向人工阅读，`raw` 保留原始文本，`ndjson`/`csv` 面向列表流转。
Agent 默认使用 JSON；只有确定列表形状与下游需求时才切换格式。

对支持结果过滤的产品命令，`--jq` 顶层缺键提示走 stderr，并列出实际顶层键及对象型 `data`、`result` 的直接子键。stdout 和退出码仍遵循 jq 求值结果。

### 错误输出

JSON 模式下，失败写到 stderr，稳定外层结构为：

```json
{
  "error": {
    "code": 3,
    "category": "validation",
    "message": "...",
    "reason": "...",
    "retryable": false,
    "hint": "...",
    "actions": ["..."]
  }
}
```

除 `code/category/message` 外的字段按错误类型出现。优先消费 `reason`、`retryable`、
`retry_after_seconds`、`next_retry_at`、`details`、`available_flags`、`trace_id`、
`server_error_code`、`hint` 和 `actions`；不要依赖自由文本子串做自动修复。

## 相关环境变量

| 变量 | 用途 |
|---|---|
| `DWS_CONFIG_DIR` | 覆盖默认 `~/.dws` 配置目录 |
| `DWS_CLIENT_ID` + `DWS_CLIENT_SECRET` | 成对覆盖 OAuth 应用凭据；只设置一个时不会作为完整凭据对使用 |
| `DWS_CHANNEL` | 受控分发渠道；仅在明确渠道任务中按 [channel-login.md](channel-login.md) 使用 |

不要把内部调试/兼容环境变量写进普通业务流程，也不要把凭据持久写入 shell profile。

## 命令自省

```bash
# 决定 Agent 选路、参数映射与确认语义
dws schema --cli-path "chat +messages-send" --compact --format json

# 核对当前二进制真实接受的 flag
dws chat +messages-send --help
```

已知 leaf 直接执行。只有 selection、安全或参数映射不确定时查精确 Schema；只有 flag
拼写不确定时查精确 Help。不要为一个 leaf 加载产品级全量 Catalog。
