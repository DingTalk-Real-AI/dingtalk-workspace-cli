# 小钉本地 Runner

在要执行任务的电脑上运行 `dws dev runner detect`，查看可用的本地 Agent。以 Codex 为例，在希望 Agent 使用的工作目录执行：

```sh
dws dev runner connect --type dq --channel codex --name WorkMac-Codex --agent-workdir .
```

`--type dq` 选择接入小钉，`--channel codex` 选择执行任务的本地 Agent。保持前台进程运行，按 `Ctrl+C` 优雅停止并注销本次在线会话。使用多台设备时，给绑定取不同的名字，便于指定目标。

- `dws dev runner list` 查看当前账号已注册的设备（可加 `--include-offline` 包含离线节点）。
- `dws dev runner unbind --name WorkMac-Codex --dry-run` 预览解绑步骤；确认后移除 `--dry-run` 执行解绑（也可用 `--binding-id` 清理远端节点）。

要使用其他 DWS 已支持的本地 Agent（如 Claude Code、OpenCode、Qoder 等），将 `--channel codex` 替换为对应渠道名，完整列表见 `dws dev runner detect`。Qoder 和 QoderWork 支持普通派单与本机会话记忆。首版不回传这两个渠道的会话 ID，显式指定 ID 严格续聊时返回 `RESUME_FAILED`。

Runner 固定使用连接时选择的 DWS 企业账号（多账号电脑可用 `--profile` 指定）。`--agent-workdir` 默认使用当前工作目录，权限模式默认 `ask`，可通过 `--dry-run` 预览生效配置。
