# 小钉本地 Runner

在要执行任务的电脑上运行 `dws dev runner detect`，查看可用的本地 Agent。以 Codex 为例，在希望 Agent 使用的工作目录执行：

```sh
dws dev runner connect --type dq --channel codex --name WorkMac-Codex --agent-workdir .
```

`--type dq` 选择接入小钉，`--channel codex` 选择执行任务的本地 Agent。保持前台进程运行，按 `Ctrl+C` 优雅停止并注销本次在线会话。使用多台设备时，给绑定取不同的名字，便于指定目标。

- `dws dev runner list` 查看当前账号已注册的设备（可加 `--include-offline` 包含离线节点）。
- `dws dev runner unbind --name WorkMac-Codex --dry-run` 预览解绑步骤；确认后移除 `--dry-run` 执行解绑（也可用 `--binding-id` 清理远端节点）。

同一台设备的多个 Runner 共用本机设备级的任务通知通道与订阅（格式 `<edition>-lr-<12位hex>`，开源版如 `open-lr-...`），多台设备各自独立接收唤醒事件。停止前台进程会保留本机共享订阅，供同机其他 Runner 和以后重连使用。如果该设备的所有 Runner 都已停用，可在 `~/.dws/events/<edition>/personal_stream/*/bus.meta`（配置目录以 `DWS_CONFIG_DIR` 为准）中读取对应 `source_id`，再执行 `dws event status --stream-source-id <source_id> --format json` 查到订阅 ID，并用 `dws event stop --as user --stream-source-id <source_id> <subscribe_id>` 取消（断连后的闲置连接也会由服务端自动回收）。从旧版升级后，原默认来源（开源版为 `open`）的旧订阅仍通过默认 `dws event status --format json` 查询；清理前请先核对是否仍有普通 `dws event consume` 或旧版 Runner 在用，按具体 `<subscribe_id>` 取消，避免误停其他监听。

要使用其他 DWS 已支持的本地 Agent（如 Claude Code、OpenCode、Qoder 等），将 `--channel codex` 替换为对应渠道名，完整列表见 `dws dev runner detect`。Qoder 和 QoderWork 支持普通派单与本机会话记忆。首版不回传这两个渠道的会话 ID，显式指定 ID 严格续聊时返回 `RESUME_FAILED`。

[Paseo](paseo-agent.md) 需显式指定 `--channel paseo`，支持流式进度、取消和 `externalSessionId`。严格续聊会核对绑定、provider、工作目录，并确认会话已停止且没有待审批权限。权限由本机 Paseo 管理。

[OpenCode v2](opencode2-agent.md) 使用 `--channel opencode2`，支持流式进度、取消和 `externalSessionId` 回传。默认禁用工具，严格续聊要求原生会话属于该绑定且工作目录一致。

[T3 Code](t3code-agent.md) 使用 `--channel t3code`，通过 `t3 thread` CLI 执行任务并回传 `externalSessionId`（一次性回复，权限由本机 T3 Code 管理，严格续聊核验线程存在、未归档、非只读且属于当前项目）。

[Antigravity CLI](agy-agent.md) 使用 `--channel agy`，支持流式进度、取消与 `externalSessionId` 回传；默认 `ask` 受限模式禁用本地工具，严格续聊在流式解析前即核对 `conversation_id` 防漂移。

Runner 固定使用连接时选择的 DWS 企业账号（多账号电脑可用 `--profile` 指定）。`--agent-workdir` 默认使用当前工作目录，权限模式默认 `ask`（Codex 渠道支持 `--agent-permission-mode auto-review` 启用 Codex 自动审核；显式授权的 `auto-review` / `bypass` 模式在续聊时对称继承本机 `~/.codex/config.toml` 的 `[sandbox_workspace_write]` 设置，默认 `ask` 保留原有严格续聊限制），可通过 `--dry-run` 预览生效配置。

## 通过 Orca 接入本机 Chat

在本机启动 Orca 并打开项目目录。在该目录执行 `orca agent installed` 查看可用的 Agent ID，再从 `dws profile list` 复制目标账号的 `corpId:userId`。将下面的占位值替换为实际值。

```sh
dws --profile '<corpId:userId>' dev runner connect --type dq --channel orca --orca-agent codex --name WorkMac-Codex --agent-workdir .
```

要同时接入另一个 Agent，在另一个终端将 `--orca-agent` 改为已安装的 ID（如 `opencode2`），并指定不同的节点名。省略 `--orca-agent` 时优先使用 `DWS_ORCA_AGENT`，再使用 Orca 默认值。操作审批由 Orca 管理。

同一会话的后续任务会尝试恢复原 Chat。若提示结果待确认，请先在 Orca 查看执行记录。Runner 不会自动重发已提交的任务。

多账号环境中新建默认绑定时请显式指定 `--profile`。切换默认账号不会改变已有连接。换企业时请使用目标账号重新连接并省略 `--binding-id`，原企业的绑定和会话仍归原账号所有。
