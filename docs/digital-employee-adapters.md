# 数字员工本地 Agent Adapter

异常 lease 退出会留下私有 `lease-guard.json` 隔离标记。文件锁释放不代表宿主已释放；只有原 `runtimeInstanceId` 的停止确认才能清除标记。未知宿主不可按 PID、超时或空实例响应接管。宿主崩溃后无法取得原实例确认时保持 blocked，需要先核验旧进程全部退出后进行人工恢复；本期不提供强制接管。

## 目标与边界

本地接入复用受管登录，与外部 `auth exchange` 和主管 `manage login` 共享身份校验能力，不改变数字员工创建/管理/执行的 MCP 协议或机器人 Stream 收发协议。

- 创建/管理数字员工与本地接入独立；connect 不创建、修改或发布数字员工。
- 支持 Qoder、QoderWork、WorkBuddy、Claude Code、CodeBuddy、Codex、Gemini、OpenCode v1、[OpenCode v2](opencode2-agent.md)（`opencode2`，连接时预检私有服务，不调用模型）、[Paseo](paseo-agent.md)、Orca、[T3 Code](t3code-agent.md)（`t3code`，需指定已注册项目的 `--agent-workdir`，权限由本机 T3 Code 管理）、[Antigravity CLI](agy-agent.md)（`agy`，默认 `ask` 受限模式禁用本地工具与附件读取，支持流式正文与脱敏工具状态）、custom 和 DSH。
- 普通 Agent 复用 dev connect 的调用、模型、目录、会话及权限实现；传输改为员工 Event Consumer 上行、员工 Profile 引用回复下行。支持文字及入站消息中的图片。
- 引用回复同时传递当前正文和入站 `quoted_message` 的原文、发送人及消息定位信息，以 JSON 明确区分当前问题与历史引用。普通消息输入保持不变，`/new`、`/clear` 仍按当前正文执行；引用中的命令不作为会话控制指令。只使用入站已提供的引用信息，不额外查询其他会话；原文缺失时明确提示模型不要臆测，引用正文不写入任务账本或审计。直发图片及引用图片会按各自原消息的定位信息，以员工自身 Profile 下载并传递本地图片附件，不要求用户补内部 ID。
- `codex` 使用 app-server，`--agent-memory=true` 时按员工和钉钉会话保存 thread ID；每轮启动新的 app-server 进程后仍恢复原 thread，重启本地 worker 也可延续上下文。数字员工按用户明确请求使用本地技能与 CLI，不继承群聊机器人的附件问答限制；技能发现取决于 Codex 的用户技能目录和 `--agent-workdir`，命令发现取决于 worker 继承的 PATH。
- 已有 thread 的历史指令不会因 `thread/resume` 传入新指令而被重写。数字员工通过每轮 `turn/start.additionalContext` 的 `application` 类型传递固定员工策略，使旧会话也能采用新策略，不清空历史或重建 thread；用户正文和引用内容不进入该可信策略字段。本机 Codex CLI 0.154.0 的实验协议已验证，其他版本的兼容性需单独验证。
- 若 Codex 恢复已有 thread 失败（如被另一进程占用），数字员工保留原 thread 映射并发送会话恢复失败提示，不静默新建会话。可待占用解除后重试，或明确发送 `/new` 开始新会话；机器人原有恢复策略保持不变。
- 新建 `codex` 连接未显式选择模式时，默认 `workspace-write`、`on-request` 与 `auto_review`（帮我批准）；显式 `ask` 使用 `workspace-write`、`on-request` 与人工审批，显式 `bypass` / `yolo` 保持 `workspace-write`、`never`，不等于完全访问。旧 adapter 只有 `Options.Yolo=false` 且缺少新权限字段时，保守迁移为只读初始沙箱与人工审批；显式新模式保持原值。这些连接设置只初始化新会话，已有 thread 恢复最新人工权限。人工审批通过 A2UI 发给绑定主管，其他 Agent 不因此获得 Codex 审批协议能力。
- 审批回调单独订阅 `user_card_action_triggered`，不进入模型消息队列。A2UI 回调读取 `body.a2uiEvent.action`，只接受同一服务端卡片 bizId、随机审批 ID、原 surface/按钮和 `operatorDTO.openDingTalkId` 对应的绑定主管；不信任 action.context 中自报的身份。旧卡片的 `actionData.context` + `operatorDTO.uid` 仍在员工 Token 作用域下精确解析后校验。审批最多等待 10 分钟，受本轮 `--agent-timeout` 的剩余时间限制，卡片展示实际过期时间；超时后失效；拒绝、超时、员工绑定失效、审批账本写入失败均不放行。人工审批常需跨客户端切换，建议设置 `--agent-timeout 900` 或更长的适用值。文件变更未提供详情、操作过长或含可识别敏感信息时，只提供拒绝。批准不创建永久命令规则，权限申请仅限当前回合。
- 桌面共享会话保留原 thread，使用 `inheritThreadSettings` 继承其最新人工权限，不另设员工权限上限。主管在同一 Codex 会话中扩权或收紧后，钉钉后续回合跟随生效；可见同事触发的消息也使用该会话权限，因此主管应按此执行边界设置员工可见范围。独立恢复每轮核验 rollout 首部会话身份并从尾部读取最新完整设置，不缓存旧权限；未知策略或无法完整重建的新格式停止独立执行。权限或可写根变化、权限快照缺失或首次出现均使旧审批失效；审批请求按 thread 和 turn 精确匹配，不代答桌面自行发起的回合。沙箱内读取及已授予的权限不会每次弹卡。
- 桌面共享链路的连接、初始化及等待会话空闲共用 2 分钟预算，提交后最多等待 1 小时；`--agent-timeout` 或调用方取消可以更早结束。这两段上限在 `--agent-timeout 0` 时仍生效。提交前超时明确失败；开始提交后超时记为结果待确认，保留原任务且不自动重发，也不向桌面发送中断指令，须先在 Codex 核对任务状态。
- `paseo` 连接时只读检查本机 daemon 和 provider。A2UI 显示正文和工具状态，权限申请请在 Paseo 中处理。结果待确认时先查看原会话，避免重复执行。
- `orca` 通过 Orca（本地 ADE，https://onorca.dev）的公开 CLI 驱动 Orca 中的 chat Agent，要求 Orca 桌面端正在运行，并用 `--agent-workdir` 指向已在 Orca 中打开的文件夹或 worktree。Agent ID 取环境变量 `DWS_ORCA_AGENT` 并保存在 adapter 配置中，未设置时使用 Orca 设置里的默认 Agent。Linux 上 CLI 名为 `orca-ide`。尚未用真实 Orca 端到端验证。
  - 两个 `connect` 入口的 Chat 和 Bot 模式都由本机 Orca 管理权限与审批。预览和建联均拒绝 `--agent-permission-mode`、`--agent-approval-mode`、`--yolo`、`--agent-cmd`。请同时清除环境变量 `DWS_AGENT_PERMISSION_MODE`、`DWS_AGENT_APPROVAL_MODE` 和 `DWS_AGENT_CMD`。工具和 MCP 由 Orca 及其 Agent 配置，图片以本地路径附在问题末尾。
  - Chat 首轮执行 `orca agent launch --agent <id> --worktree path:<dir> --surface chat`（`--agent-model` 透传为 `--model`）。Agent 必须支持 Chat。`--agent-memory=true` 时按员工和会话保存 Orca 会话 ID，重启后沿用。`/new` 和 `/clear` 只解除映射，原 chat 留在 Orca 中。
  - 复用 Chat 时先读取历史快照。发送前会检查回合是否已取消或超时。只有确定旧会话已失效且消息尚未提交时才重建一次。提交结果未知时，仅在有有效标识时用 `--retry-request` 回放一次。DWS 用 `agent wait` 核对回执（单次至多 600 秒，循环直到 `--agent-timeout`），再用 `agent read` 匹配新增回合，遇到下一条用户消息即停止提取回复。等待超时、提交未确认或无法确认回复归属时，请在 Orca 中查看结果，DWS 不会自动重发。
  - Orca Bot 模式适用于 `dws dingtalk-tag connect --channel orca` 和 `dws dev connect --channel orca`。用 `DWS_ORCA_BOT` 设置 `orca bot list` 中的 Bot 名称。DWS 可以从 Orca 外的终端或后台运行，由 DWS 在检查连接或收到首条消息时创建名为 `dws-orca-bot-…` 的普通 shell 作为收件终端。Orca 桌面端须保持运行。DWS 用 `--agent-workdir` 指定 Orca 中已打开的目录。省略时，从 `orca worktree ps` 选择首个可寻址、未归档的本机工作区，因此本机 Orca 至少需要有一个这样的工作区。该目录用于放置收件终端，Bot 的模型与工作区仍由 Orca Bot 自身配置决定。
  - DWS 在员工或机器人连接的会话目录下将收件终端句柄保存到 `orca-bot-mailboxes.json`，关闭会话记忆时也照常保存。重启后先用 `terminal show` 核验句柄，失效时通过 `terminal list` 按标题找回 Orca 重新分配的句柄，终端已消失时再创建。DWS 停止时保留终端供后续回复使用。需要指定现有专用普通 shell 时，可将它的 `ORCA_TERMINAL_HANDLE` 设为 `DWS_ORCA_TERMINAL`。显式指定时，数字员工将覆盖值保存到 `adapter.json`，失效后需更新配置。
  - DWS 用 `orca terminal show --terminal <handle> --environment local --json` 检查终端，再用 `orca orchestration send --to bot:<name> --from <handle> --chat <id|new> --type question --subject DingTalk --body-file - --full --environment local --json` 从 stdin 发送问题。随后轮询 `orca orchestration inbox --terminal <handle> --full --limit 100 --environment local --json`，匹配请求 ID 和 Bot chat 的回复。启用 `--agent-memory` 时，按员工、Bot 和钉钉会话保存到 `orca-bot-sessions.json`，`/new` 和 `/clear` 清除映射。确认旧 chat 拒收后仅用新 chat 重试一次，发送结果未知、超时或无法读取回复时提示“任务结果待确认”。
- `custom` 每条消息执行一次 `--agent-cmd`，将消息作为最后一个参数，stdout 作为回复。DWS 不为未知命令注入模型、权限或会话参数，`--agent-memory=true` 也不自动恢复其 Codex 会话；持续会话需要自定义命令自行管理。不要用全局“最近会话”作为多员工、多会话的共同上下文。
- DWS 统一管理本机 binding 和运行期望；DSH 实际管理自己的 Event Consumer、Agent 和回合，提供员工级释放确认。兼容读取旧 DSH binding（revision 0）。
- 图片支持 PNG、JPEG、GIF、WebP，每轮最多 4 张；下载准备总超时 60 秒，下载后仅接受非空且不超过 20 MiB 的单图。该大小检查不是网络流量或落盘字节硬上限。图片保存于员工运行目录的私有回合子目录，在本轮调用结束后清理；强制杀进程可能留下待人工清理的文件。下载失败、定位缺失或格式不支持时保留失败事实并回复“本次图片读取失败，请稍后重试。”，不退化为模型仅凭 mediaId 回答。
- 内置 Agent 复用已有附件接口，Codex 使用原生 `localImage` 输入；custom 在问题末尾得到本地图片绝对路径，由自定义命令自身的读图能力处理，DWS 不猜测或注入未知的图片参数。图片和引用内容不授予额外权限；签名下载 URL 不进入 Agent 输入、任务账本或审计。
- OpenClaw、Hermes、卡片、音视频和普通文件解析、知识库及远程审计扩展不属于本次数字员工新链路。

## 命令

```bash
dws dingtalk-tag manage login --agent-uuid <agentUuid>
dws dingtalk-tag connect --agent-uuid <agentUuid> --channel dsh
dws dingtalk-tag connect --agent-uuid <agentUuid> --channel codex --agent-workdir <directory> --daemon --alwayson
dws dingtalk-tag connect status --agent-uuid <agentUuid> --format json
dws dingtalk-tag connect list --format json
dws dingtalk-tag connect stop --agent-uuid <agentUuid> --format json
dws dingtalk-tag connect restart --agent-uuid <agentUuid> --format json
dws dingtalk-tag connect unbind --agent-uuid <agentUuid> --dry-run
# 确认解绑成功后再连接目标 Agent
dws dingtalk-tag connect --agent-uuid <agentUuid> --channel qoder --daemon --alwayson --dry-run
```

真实 connect 需汇总确认；可先用 `--dry-run`。默认前台，daemon 仅在 IPC 订阅完成、上游连接已观测为 connected/idle 且 Agent 初始化完成后报告运行成功。初始化成功不代表模型授权或真实消息已经验收。

`event consume` 的 `[event] ready` 保留原有 IPC 握手语义；新增 stderr `[event] transport <JSON>` 单独报告上游状态。运行器据此更新 `transportReady`，断线重连期间为 false，`executorReady` 单独反映 Agent 初始化结果。`event status` 与 HelloAck 使用真实 Source 状态快照，包含重连次数和最近事件/重连时间。业务消息是否送达仍需核对消息计数与实际回复。

普通本地 Agent 启动 `event consume` 时不显式传入 `--stream-source-id`，沿用 Event 的来源规则：优先使用 `DWS_STREAM_SOURCE_ID`，未设置或为空时使用 edition 默认值（开源版为 `open`）。宿主环境仍设置 `DWS_STREAM_SOURCE_ID=digital_employee` 时，仍使用该来源。升级后需重启员工 worker 才能生效；来源变化会使用不同的 Event Bus/订阅。这里只取消调用处的显式参数，服务端请求仍携带解析后的 `sourceId`。

旧 Bus 没有 `source_observed`/`observed` 字段，不能视为已验证连接。原生运行器返回 `event_bus_upgrade_required`，需升级并正常停止该员工的旧 Bus 后重试，不会自动停止共享 Bus。DSH 状态同时核对宿主报告与同配置目录、同员工身份的单聊 Bus；缺失、歧义或旧 Bus 返回 `transportReady=false`，并提示 `transport_not_verified`。保留宿主的 `runtimeState`，不把进程运行状态当作业务消息送达证明。

未发布的 `connection` 组已收拢到 `connect`。`connect` 是同时拥有业务执行和子命令的显式 hybrid；CLI、Help 与 Schema 均保留裸 connect。Schema 精确路径优先返回父工具自身，子工具通过产品导航或各自精确路径查询。机器人 `dev connect` 路径不变。

未知的 connect 子命令仅提示命令不存在及 `connect --help`，不根据名称相似度推荐其他操作。发布详情请求失败保留原始错误原因和恢复建议；查询成功且数据为空时才提示尚未发布。

## 统一生命周期（本次需求）

- `stop` 保存 stopped 期望，停止该员工，保留 binding 与 Profile；`restart` 复用保存的 Profile，不向主管重新换票。
- `unbind` 先停止并确认释放，随后写入 unbound 墓碑；保留 Profile、Token、去重记录、会话及审计。
- 更换 Agent 或设备时先完成 `connect unbind`，再执行 `connect`；新连接保存新的服务端 ID 和 bindingRevision 后才启动目标 Adapter。解绑失败不得启动新实例；新绑定提交后启动失败用 restart 恢复。
- 状态区分 `bindingState`（bound/unbound/unbinding）、`desiredState`（running/stopped）、`runtimeState`，并返回绑定版本、实例、transportReady、executorReady、observedAt 和阻塞原因。旧 `status` 保留兼容。
- DSH 通过私有本机 IPC 处理 prepare/start/status/stop/release；宿主失联或停止超时为 unknown/未释放，不强制换绑。
- DSH 持有与 DWS 原生 worker 相同的 Profile 运行锁，最后才释放。两个宿主或跨 Adapter 并发不能同时取得锁。此保证仅限同机、同配置目录、受管理的运行入口，不是跨机器在线状态服务。
- 回复带 bindingRevision；旧版本不能在换绑提交后继续调用 Channel 下行。
- `manage login` 只登录数字员工并保存 Profile，不创建 binding、不操作 DSH。DSH 首次注册后若宿主尚未运行，返回 restartRequired；宿主已运行则员工级启动，不重启整个宿主。
- 升级旧版 DSH 时先正常停止旧宿主，再启用新版。旧宿主没有释放协议，不能凭心跳或 PID 猜测已停；不提供强制覆盖入口。

## 身份、状态与恢复

connect 使用主管取得一次性授权码，严格使用返回的 Client ID 换票，按发布详情校验员工身份后保存独立 Profile，不切换主管 Current。普通 Agent 的进程、会话及处理记录按员工 Profile 摘要和 Adapter 隔离，不用共享 OAuth Client ID 隔离员工。

`manage create` 创建并通过正式 `connect` 取得 `bind_local_agent` 回执的 `local_agent`，入站访问策略为 `platform`。钉钉平台保证私聊可见即可以聊天；移出可见范围后，即使使用已有私聊窗口，也不再向员工投递。已入群后的原生 @ 消息可回复，不叠加个人可见范围或本地白名单。员工类型从 local_agent 改为其他类型时，平台停止原绑定投递，必须重新绑定。这些是平台侧确认的投递契约，本地单元测试不能代替服务端实测。

本地只核验绑定、事件格式及归属，过滤自身消息、非 @ 群消息并去重；不查询 published 可见范围、成员通讯录或部门。`manage set-visibility` 保存草稿后仍需 publish，投递权限由平台生效。其他本地通道和机器人保留本地用户/群白名单。敏感操作审批始终仅接受绑定的 `operatorOpenDingTalkId`，平台聊天权限不授予审批权。

`channel capabilities.bindingAccessPolicy=true` 声明新协议；`channel binding --stdin` 仅接收 agentUuid、bindingRevision，始终返回 `accessPolicy: platform | local_allowlist`，平台策略同时返回用于自消息过滤的 `selfOpenDingTalkId`。Adapter 启动时核对 Profile、channel、revision、bound/running 与策略，再订阅员工消息；旧版本缺少该能力时提示升级，不猜测策略。受管判据是正式服务端绑定的有效 `runtimeBindingId`，仅有历史主管字段不会启用平台策略。

旧绑定缺 `supervisorProfile` 可以正常启动，不再枚举本机账号或迁移主管身份。该字段仅为历史 JSON 读取保留，新绑定不写入；审批使用固定 operator，管理操作仍使用本次显式选择且已登录的主管 Profile。升级无需主管登录或修改原模型、权限、工作区和会话。自身开放 ID 必须在员工自己的 Token 上下文精确解析，不能使用主管查询的发布详情同名字段。新 adapter 保存 `selfIdentityProfile` 标记其员工 Profile 作用域，仅在作用域及绑定均匹配时复用自身 ID；旧配置缺少该标记或自身 ID 时，原生 worker 和 DSH 启动阶段只用员工自己的精确 Profile 解析一次，失败返回 self_identity_unavailable，不带主管身份、不查询可见范围、不在逐消息路径重试，也不改写旧配置或绑定。

不同 Adapter 的已有绑定返回冲突，不隐式替换 DSH。

重启使用保存的员工 Profile，不重新向主管换票。显式 connect 完成新的授权后才开始新的重试预算。订阅错误遵守已知不可重试 0 次、可重试 2 次、未知 1 次的预算，并遵守服务端冷却时间；terminal hold 不自动解除。

每会话排队；已接收消息按会话和消息 ID 去重，稳定幂等键用于下行。发送结果 unknown 或处理途中崩溃均标为 needs_review，不盲目重发、不重复调用 Agent。本地无正文审计可靠落盘失败后停止接收新任务。没有服务端业务 ACK/replay/cursor 时不承诺 exactly-once 或断线不丢消息。

## 原消息状态反馈（普通本地 Agent）

数字员工通过 `chat +messages-reply` / `chat +messages-send` 的 `--wait-delivery` 等待发送回执。发送响应只有 `openTaskId` 时立即查询原任务；查询成功但未取得消息 ID 时继续轮询。对于错误响应，仅在回执查询接口返回结构化错误码 `1001`，或 `PARAM_ERROR` 且详情精确为“消息不存在”时重试。后续查询间隔 250ms，最多 8 次，从首次查询开始共享 2 秒总预算（包含接口耗时），并遵守调用方更短的 deadline 或取消。超时后返回 `delivery_unknown`，消息可能已经送达，禁止重发正文或重跑 Agent；其他接口的 `1001` 不适用此规则。

普通本地 Agent 使用员工自己的 Profile，在触发消息上添加文字表情，帮助用户判断消息是否进入处理流程。DSH 的回合由宿主管理，不使用这里的反馈实现；机器人 `dev connect` 也保留原链路。

| 事实 | 期望标签 |
|---|---|
| 消息通过访问权限、去重和容量检查，已保存接收记录，且同会话仍有未结束任务 | 排队中 |
| 会话空闲，新消息已接收并即将执行 | 思考中 |
| 开始调用本地 Agent | 思考中 |
| 回复接口返回明确成功结果及消息 ID，且本地记录已保存 | 已完成 |
| Agent 正常结束，未生成回复文字 | 收到，仅更新原消息表情 |
| Agent 调用失败 | 处理失败，并尝试发送不含底层错误的文字提示 |
| 当前执行收到取消信号 | 已取消 |
| 正文发送失败或回执结果未知 | 发送待确认 |
| 进程中断、账本收尾失败，或恢复时无法确定执行结果 | 已中断，待核查 |

“已完成”沿用 qoderwake 的展示文案，表示本轮处理结束且必要的文字回复已获发送确认，不表示对方已读或业务目标已通过验收。任务记录分别保存 `execution`（Agent 调用结果）和 `delivery`（发送确认），不从模型回复推断业务验收。原有 `status=delivered` 保持兼容；新增 `delivery=accepted` 明确其显示语义。失败提示发送成功仍显示“处理失败”。

表情更新在独立协程中进行，每条消息串行提交，合并尚未发送的中间状态。因此快速回复可能直接显示“已完成”，不会为了显示所有阶段延迟回复。撤旧、贴新不是原子操作；只撤除本员工在该消息上记录的表情。不同员工使用独立 Profile 和账本，同员工并发 worker 继续由运行锁拒绝。

状态定义通过现有 `create-text-emotion` 获取真实 ID，按员工持久化复用。私有 `feedback/` 记录期望标签、已确认的应用标签、尝试添加的表情 ID 以及更新结果；接口成功不等于客户端已经显示，当前没有额外的客户端读回证明。每次更新最多使用 5 秒请求预算，退出时另给一次最多 5 秒的清理机会。权限不足、接口拒绝或网络异常只记录 `message_feedback_failed`，不输出原始错误，不阻塞 Agent，不重跑业务或重发正文。进程强制退出时仍可能残留表情；下次启动仅对已有反馈记录尝试收敛，失败留待后续启动核查，不无限重试。

本次实现覆盖文本问答、正常结束但无文字时的“收到”回应、错误提示和中断恢复。无文字成功单独记录为 `completed_without_reply`、`execution=success`、`delivery=not_required`，表情期望与实际应用仍分别记录；失败或未知结果不能因正文为空而转换为“收到”。Codex 必须收到明确的 `completed` 通知且没有协议错误，断流、失败和取消保留异常事实；机器人原有空正文契约保持不变。业务验收证据、模型自由选择其他表情、审批等待标签、跨机器的多 Waker 聚合及流式状态卡片仍需独立设计。当前自动化测试验证本地时序与协议参数，真实渠道已验证普通问答最终显示“已完成”，正常无正文最终只贴“收到”，以及此前的失败提示。连接 readiness 只验证协议初始化，不代表所选模型已获账号授权；遇到模型不支持时，应使用该账号可用的模型并通过 `--agent-model` 显式指定，不能把反复重试当作修复。

正文仅通过受限 stdin 进入 DWS 下行命令；Agent 自身协议按现有实现运行，custom 的问题仍作为末参传递。DWS 凭据不传给 Agent，但这不是操作系统级沙箱；Agent 自身访问权限由权限参数和宿主控制。

## 验收记录口径

必须分别记录数字员工链路与 dev connect 回归。真实消息往返、群白名单、双员工隔离、Agent 授权、后台恢复及 DSH 的实机结果不能用 mock 替代。构建、focused/race、Schema、完整 Go 测试分别记录；因主机执行策略、缺测试身份或发布审批未完成的项目标为 NOT VERIFIED。

回滚本地连接时先使用 connect stop，仅停止本员工；回滚代码使用 PR revert。回滚前停止新版宿主；旧二进制不应读取新绑定版本后继续启动。无需删除员工或 Profile，不自动合并或发布 tag。
