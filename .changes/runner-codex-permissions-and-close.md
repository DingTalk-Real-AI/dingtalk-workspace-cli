---
category: Fixed
---

- Local Runner 的 Codex 渠道支持通过 `--agent-permission-mode auto-review`、`--agent-approval-mode auto-review` 或对应环境变量启用自动审核；接续已有会话时对称继承本机 `[sandbox_workspace_write]` 设置（不再硬编码关闭沙箱网络和临时目录），并在回合结束后优先通过关闭 stdin 优雅退出 `codex app-server`，减少跨进程续聊的 `thread not loaded` 与写锁竞争。
