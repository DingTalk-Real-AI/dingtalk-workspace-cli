---
category: Fixed
---

- Local Runner 的 Codex 渠道支持通过 `--agent-permission-mode auto-review`、`--agent-approval-mode auto-review` 或对应环境变量启用自动审核，并在 `auto-review` 模式下接续已有会话时对称继承本机 `[sandbox_workspace_write]` 设置（原有 `ask` / `bypass` 与旧绑定保留严格续聊限制），同时在回合结束后优先通过关闭 stdin 优雅退出 `codex app-server`，减少跨进程续聊的 `thread not loaded` 与写锁竞争。
