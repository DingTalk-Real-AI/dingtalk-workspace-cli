# 小钉本地 Runner

在要执行任务的电脑上运行 `dws dev runner detect`，查看可用的本地 Agent。以 Codex 为例，在希望 Agent 使用的工作目录执行：

```sh
dws dev runner connect --type dq --channel codex --name WorkMac-Codex --agent-workdir .
```

`--type dq` 选择接入小钉，`--channel codex` 选择执行任务的本地 Agent。保持前台进程运行，按 `Ctrl+C` 优雅停止并注销本次在线会话。使用多台设备时，给绑定取不同的名字，便于指定目标。

- `dws dev runner list` 查看当前账号已注册的设备（可加 `--include-offline` 包含离线节点）。
- `dws dev runner unbind --name WorkMac-Codex --dry-run` 预览解绑步骤；确认后移除 `--dry-run` 执行解绑（也可用 `--binding-id` 清理远端节点）。

多个 Runner 可能共用同一个任务通知订阅。停止前台进程会保留该订阅，供其他 Runner 和以后重连使用。如果所有使用方都已停用，可从 `dws event status --format json` 查到对应的订阅 ID，再用 `dws event stop --as user <subscribe_id>` 取消该共享订阅。

要使用其他 DWS 已支持的本地 Agent（如 Claude Code、OpenCode、Qoder 等），将 `--channel codex` 替换为对应渠道名，完整列表见 `dws dev runner detect`。Qoder 和 QoderWork 支持普通派单与本机会话记忆。首版不回传这两个渠道的会话 ID，显式指定 ID 严格续聊时返回 `RESUME_FAILED`。

[OpenCode v2](opencode2-agent.md) 使用 `--channel opencode2`，支持流式进度、取消和 `externalSessionId` 回传。默认禁用工具，严格续聊要求原生会话属于该绑定且工作目录一致。

Runner 固定使用连接时选择的 DWS 企业账号（多账号电脑可用 `--profile` 指定）。`--agent-workdir` 默认使用当前工作目录，权限模式默认 `ask`，可通过 `--dry-run` 预览生效配置。
