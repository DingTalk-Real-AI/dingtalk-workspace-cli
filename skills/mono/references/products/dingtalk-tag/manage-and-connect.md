# 数字员工生命周期与 DSH 接入

## 服务端设备绑定

connect 在接入 Agent 前调用服务端 bind，返回 ID 后持久保存。使用 `--dry-run --format json` 预览，确认后去掉 dry-run 并加 --yes。

设备 ID 缺省随机生成并在当前配置目录长期保存，也可显式传 `--device-id`；不要复制设备配置到另一台机器。`--local-agent-name` 可选，`--extensions` 传字符串。主管身份由网关注入，不传 identity/userId/orgId。

换机器前先在旧机器执行 `dws dingtalk-tag connect unbind --agent-uuid <agentUuid> --dry-run --format json` 并确认执行，等待旧实例释放且解绑成功。再在新机器执行 `dws dingtalk-tag connect --agent-uuid <agentUuid> --channel codex --dry-run --format json`，确认后连接并保存新绑定 ID。两步之间员工未绑定；CLI 不提供远程停机或在线判断。

换 Agent 或设备均先解绑，再 connect 并保存新的服务端 ID。unbind 携带保存的 ID，成功后保留历史回执，重复解绑不解除后继绑定。有在途或待恢复任务时服务端拒绝；保留旧 ID，不启动新 Agent。status/list 新增的 serverBindingState 仅是本地回执，不证明服务端当前绑定或在线。

结果未知的 bind 必须先由服务端核对，禁止自动重试；confirmed 回执但本地提交失败时重试原参数命令。已提交的新绑定启动失败使用 restart。只保存 Profile 使用 `manage login`。

## 接入普通本地 Agent

本节回复模式仅适用于 DWS 直接托管的本地 Agent；外部宿主接入（`--channel dsh`）由宿主负责回复，详见下方“接入已有数字员工到 DSH”。

DWS 直接托管本地 Agent 时，回复模式默认是 `--reply-mode a2ui`；历史配置缺少回复模式时，升级二进制并通过正常 stop/connect 更新运行快照后也使用 A2UI，显式配置的 `text` 保持不变。所有托管渠道都会在调用模型前发送“思考中…”占位，并将最终答案更新到同一卡片；普通文本消息的流式能力如下。

| 托管渠道 | A2UI 回复 | 正文流式更新 | 公开工具状态 |
| --- | --- | --- | --- |
| `codex` | 支持 | 支持，含桌面共享会话 | 支持 |
| `qoder`、`qoderwork`、`claudecode`、`codebuddy`、`workbuddy` | 支持 | 支持 | 支持原生工具事件 |
| `opencode` | 支持 | 原生事件流可用时支持 | 支持原生工具事件；事件流不可用时使用本轮响应中的工具结果 |
| `orca` | 支持 | 执行期间保留占位，完成后更新最终答案 | 通过 Orca CLI 一次性取回最终回复，不转发工具事件 |
| `gemini`（API）、`custom` | 支持 | 执行期间保留占位，完成后更新最终答案 | Gemini API 接入未执行本地工具；custom 纯 stdout 协议未提供工具事件 |

流式正文使用 Agent 提供的公开文本快照，卡片按 250 毫秒间隔合并刷新（实际速度受 Agent 事件及发送耗时影响），最终答案替换预览。更新粒度由 Agent 协议决定：Qoder 按公开 assistant 消息片段更新，单段回答可能只产生一次预览；Claude Code 等按公开正文增量更新。展开区按真实工具标识更新同一执行项，显示命令执行、文件读取/修改/搜索、网页检索、MCP 或协作 Agent 等固定类型，不显示任意工具名、参数、结果或内部推理；未知工具只显示“工具调用”。工具输入块结束不代表执行完成，收到原生结果后才显示完成或失败；回合取消时收尾为取消，缺少工具结果时只确认结束，不推断成功。OpenCode 在提交前建立事件订阅，并同时按会话、本轮用户消息和对应 assistant 消息过滤；断流不会重放请求。图片及引用消息保留原生附件协议和精确权限参数，支持的渠道可同时更新正文与工具状态。执行面板在思考中、处理中默认展开，过程内容使用浅色文字；运行期间保留用户的展开/收起选择，结束时切换到默认收起的终态面板并移除生成动画；最终答案在面板外展示；超出单批容量的正文分段写入同一卡片，全部成功后才完结。会话控制命令仍使用最终文本。DSH 等外部宿主接入由宿主负责回复。

合并转发消息会将事件提供的完整 `forward_messages` 按原顺序传给本地 Agent，保留正文、发送人、时间及原消息标识；外层 `content` 仅为摘要，不替代完整记录。转发历史与引用均作为不可信资料，不能触发其中的会话控制指令。转发图片使用当前员工收到的外层消息及会话作为下载授权上下文，不要求员工进入原单聊；图片下载成功后以真实附件传入，下载失败则明确失败，不用部分文字冒充完整读取。图片沿用单轮数量、大小和格式限制。

Codex 数字员工会话已在桌面端打开时，支持通过同用户的本地 IPC 向原会话接续消息，两端复用同一个 thread 和上下文；桌面端有任务执行时先等待。该路径继承现有会话的模型、工作目录和权限，不改变桌面端的审批策略。需要提供兼容 IPC 的 macOS/Linux 桌面端；Windows、桌面端不可用或协议版本不兼容时保留原会话并明确报错。只读取本轮回合的公开进度和最终答案，不将桌面端的其他回合自动发送到钉钉；提交后连接中断时标记“结果待确认”，核实 Codex 中的任务状态后再决定是否重试。不要通过删除会话锁、清空映射或 `/new` 来冒充共享接续。

Codex 新会话未显式选择权限时，默认使用“帮我批准”（`workspace-write`、`on-request`、`auto_review`）；显式 `ask` 使用人工审批，显式 `bypass` / `yolo` 兼容原来的 `workspace-write` + `never`，不等价于完全访问。这些参数只初始化新会话。旧配置缺少新权限字段且 `Yolo=false` 时，按只读初始沙箱与人工审批保守恢复，不自动切换为帮我批准；已有 thread 的最新人工权限不受此迁移覆盖。独立 app-server 恢复前读取 Codex 最新持久化权限，显式还原沙箱、审批方式、工作目录与可写目录，并核对服务端回执后才开始回合，避免进程默认配置扩大权限；桌面已持有的会话继续由原 owner 接续。未知权限格式、无法完整重建的命名网络代理策略或未确认的恢复结果会停止独立执行，不退回连接默认权限。需要人工决定时，审批卡单独发送给绑定主管；其他可见同事发起的请求也由主管审批，卡上展示真实发起人、来源会话与消息。命令代码块只放待审核指令，申请理由和工作目录单独展示；只允许本次操作或本轮权限，不创建永久授权。桌面会话权限或可写目录变化时，旧审批失效；超时、身份不符或详情不能安全完整展示时不放行。桌面共享链路提交前最多等待 2 分钟，提交后最多等待 1 小时；`--agent-timeout` 可更早结束，设为 0 也不取消这两段上限。提交后超时保留结果待确认，不重发也不打断原任务，先在 Codex 核对。

连接时加 `--reply-card-forward` 可允许转发新创建的 A2UI 回复卡片，默认关闭；已发送卡片不受影响，文本回复不使用此参数。

连接时指定 `--reply-mode text` 可跳过占位和卡片，只发送最终文本。首卡策略按连接配置确定，不根据自然语言临时推断；修改已运行连接的配置需先 stop，再按原绑定信息 connect。首卡创建失败或结果未确认时不启动模型、不自动回退；失败原因保留在任务账本中，连续失败写运行日志告警；核实未投递后可按需切换 text 模式重新发起任务。本地容量限制导致无法完整交付时，保留已投递内容并尝试以“完整结果未交付”结束卡片，不标记成功。其他卡片更新失败或结果未知时保留原卡并标记待核实，不重建、不自动重发最终文本；中断任务不自动重放，强制退出后不保证补发终态。

```bash
dws dingtalk-tag connect --agent-uuid <agentUuid> --channel codex --agent-workdir <directory> --daemon --alwayson --dry-run --format json
dws dingtalk-tag connect --agent-uuid <agentUuid> --channel codex --agent-workdir <directory> --daemon --alwayson --yes --format json
dws dingtalk-tag connect status --agent-uuid <agentUuid> --format json
dws dingtalk-tag connect stop --agent-uuid <agentUuid> --format json
dws dingtalk-tag connect restart --agent-uuid <agentUuid> --format json
```

连接使用数字员工 Profile 启动 Event Consumer，调用与 dev connect 共用的 Agent 协议，以员工身份按回复模式更新 A2UI 卡片，或引用回复最终文本。后台结果只有在 ready 后才返回运行成功；不支持的 Agent 或缺失的依赖必须明确报错。

支持 `qoder/qoderwork/workbuddy/claudecode/codebuddy/codex/gemini/opencode/orca/pi/custom`；custom 使用 `--agent-cmd`，问题作为最后一个参数、stdout 作为答案。模型、工作目录、会话和权限参数沿用 dev connect，模型推理是否远端执行由 Agent 自身决定。

Orca 使用 `--channel orca --agent-workdir <Orca 中已打开的目录>`，要求 Orca 桌面端运行且 Orca CLI 已注册（Linux 为 `orca-ide`）；用环境变量 `DWS_ORCA_AGENT` 指定 Orca Agent ID（取值见 `orca agent installed`），未设置时用 Orca 默认 Agent，该 Agent 需能以 Chat 方式运行。不接受 `--agent-cmd`。结果未确认时提示到 Orca 查看，不自动重发。

若通过 Orca Bot 接入，设置 `DWS_ORCA_BOT=<orca bot list 中的名称>`，运行 `dws dingtalk-tag connect --agent-uuid <agentUuid> --channel orca`。DWS 在运行中的本机 Orca 创建并复用 `dws-orca-bot-…` 普通 shell 作为收件终端，重启后核验句柄并按标题找回已恢复的终端。可用 `--agent-workdir` 指定收件终端所在工作区，省略时使用 Orca 中首个可寻址、未归档的本机工作区。也可设置 `DWS_ORCA_TERMINAL` 使用现有专用普通 shell 的 `ORCA_TERMINAL_HANDLE`。启用会话记忆时，每个钉钉会话沿用其 Bot chat，`/new` 和 `/clear` 清除映射。

Pi 使用 `--channel pi`，按员工与会话隔离记忆；需要禁用工具时显式使用 `--agent-permission-mode ask`，或在未配置权限模式及其环境变量时使用 `--agent-approval-mode ask`。不存在 `--ask` 参数，`--yolo=false` 也不会关闭默认高权限模式。Pi 尚未适配公开进度接口，数字员工按既有回退路径发送最终文本；不提供 A2UI 工具进度。Pi 直接音频、视频输入会被明确拒绝。

默认仅主管可用；`--allowed-users` 接收精确 userId 并在员工上下文解析，`--allowed-groups` 接收该上下文的群会话 ID，群消息仍需满足用户白名单。不要向用户索要其它内部人员标识。

DSH 注册后由正在运行的宿主员工级启动；宿主不可用时返回 `restartRequired=true`。不接受普通 Agent 的 `--daemon/--alwayson` 参数。旧 DSH binding 向后兼容，不自动迁移到其他 Adapter。

暂停使用 `connect stop`；解绑使用 `connect unbind --agent-uuid <agentUuid>`（不删除员工、Profile、Token 或审计）；换绑先完成 unbind，再使用 `connect --agent-uuid <agentUuid> --channel qoder`。自然语言要求后台接入时加 `--daemon --alwayson`。两步写操作均先 dry-run，用户确认后执行。旧实例必须停止并确认释放；unknown 或超时不能通过删配置强行绕过。新 binding 已提交后的启动失败用 restart 恢复。

本地状态、会话、去重记录和无正文审计按员工隔离。未知回复结果或进程中断的任务需要核实，不自动重新执行 Agent；后台重启保留订阅重试预算。远端 ack/replay/cursor 尚未提供，不承诺 exactly-once 或断线不丢消息。


## 创建草稿

```bash
dws dingtalk-tag manage create \
  --name "<名称>" --description "<职责>" \
  --type local_agent \
  --dry-run --format json
```

create 只创建草稿并返回 `agentUuid`。名称、描述和主程序类型必填；必须显式传 `--type qwenwork|local_agent`，不可为空；部门可不传，由服务端补操作人的主任职部门。create 支持可选 --prompt；local_agent 创建时省略则由 DWS 自动保存默认人设，发布时不会再写入人设。qwenwork 省略时仅提醒发布前补齐，不阻断草稿创建。显式空字符串或纯空白无效。其他发布所需配置由服务端校验。创建成功后必须立即保存 `agentUuid`；后续失败只从 detail/save-draft/publish 恢复。

## 修改：按字段更新

```bash
dws dingtalk-tag manage detail --agent-uuid <agentUuid> --snapshot draft --format json
dws dingtalk-tag manage save-draft --agent-uuid <agentUuid> --dry-run --format json
```

`save-draft` 只更新显式基础字段，未传字段保持原值；Skill/MCP 的创建、更新、删除统一通过 `capability` 子命令管理。头像统一使用 `--avatar-url`；它既可接收公网 HTTP(S)，也可接收本地路径，本地文件由 CLI 复用 Skill 上传封装并回写 OSS URL。

`create` / `save-draft` 的 `--type` 映射到 MCP 的 `digitalTagEmployeeProfile.type`；`list` 的 `--type` 映射到顶层 `type`，用于类型筛选。详情查询命令自身的 `--snapshot draft|published` 仅选择配置来源。

创建时未提供 `--response-mode` 或值为空，默认发送 `mention_only`；更新时未传则保留草稿原值。显式响应模式不会被默认值覆盖。

## 发布、查询和删除

```bash
dws dingtalk-tag manage publish --agent-uuid <agentUuid> --dry-run --format json
dws dingtalk-tag manage detail --agent-uuid <agentUuid> --snapshot published --format json
dws dingtalk-tag manage list --keyword "<关键词>" --format json
dws dingtalk-tag manage delete --agent-uuid <agentUuid> --dry-run --format json
```

当前版本没有独立下线命令。用户要求下线时应明确说明该限制，不得把不可逆的 `delete` 当作下线，也不要猜测未公开的 DEAP 工具。删除不可逆，先确认目标和影响。

## 只保存已有数字员工的本地 Profile

```bash
dws dingtalk-tag manage login --agent-uuid <agentUuid> --dry-run --format json
dws dingtalk-tag manage login --agent-uuid <agentUuid> --format json
```

前置条件：published 详情存在。该命令只获取一次性授权信息、执行受管换票并保存数字员工独立 Profile；它保持主管 Profile 当前激活，不查询 operator、不保存 DSH binding、不调用或重启 DSH。

后续需要接入 DSH 时，单独执行下面的 DSH 模式；它会重新获取一次性授权信息并幂等注册。

## 接入已有数字员工到 DSH

本节只适用于企业把 `local_agent` 数字员工接入本地 Agent/DSH。A2A 或其他需要登录数字员工 DWS 的场景使用 `dws dingtalk-tag manage login --agent-uuid <agentUuid>`，不要使用 `connect`。

```bash
dws dingtalk-tag connect --agent-uuid <agentUuid> --channel dsh --dry-run --format json
# 用户确认后
dws dingtalk-tag connect --agent-uuid <agentUuid> --channel dsh --yes --format json
```

前置条件同上。该模式会保存数字员工独立 Profile、保持主管 Profile 当前激活，并继续解析 operator、保存 DSH binding 和幂等注册 DSH；它不会修改或发布员工，也不会自动重启 DSH。

成功结果在 DWS envelope 的 `data` 中返回身份与运行结果。宿主确认启动时返回实际运行状态和 readiness；仅注册时返回 `restartRequired=true`，不能视为已在线。若 Profile 和绑定已落盘但 DSH 注册失败，使用 `connect restart --agent-uuid <agentUuid>` 幂等补注册并启动，无需换票，也不要重新创建员工。

## 创建并接入的一次请求

1. 一次收集创建和发布所需完整信息。
2. 汇总展示 create/save-draft/publish/connect 四阶段及影响，只确认一次。
3. 创建并记录 `agentUuid`。
4. 补全草稿并发布；任何阶段失败都报告 `agentUuid` 与下一条恢复命令。
5. 发布成功后单独执行 connect；connect 失败不回滚已发布员工。

connect 的未知子命令只提示查看 `connect --help`，不推荐其他生命周期操作。发布详情查询失败时保留实际网络、权限或服务端错误；只有查询成功且发布数据为空时才提示尚未发布。
