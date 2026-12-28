---
category: Fixed
---

- Local Runner 的 Codex 渠道支持通过 `--agent-permission-mode auto-review`、`--agent-approval-mode auto-review` 或对应环境变量启用自动审核；显式授权的 `auto-review` / `bypass` 模式在接续已有会话时对称继承本机 `[sandbox_workspace_write]` 设置（默认 `ask` 与旧绑定保留原有严格续聊限制），并在回合结束后优先通过关闭 stdin 优雅退出 `codex app-server`，减少跨进程续聊的 `thread not loaded` 与写锁竞争。
