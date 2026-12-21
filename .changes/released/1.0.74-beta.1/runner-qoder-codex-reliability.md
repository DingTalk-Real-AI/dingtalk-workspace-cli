---
category: Fixed
---

- **修复 Qoder 60s 握手死锁、Codex 重连误杀与流式后端错误归因** — 将 `qoder`/`qoderwork` 通道切换为按轮公开无头 CLI（`--print --output-format stream-json --max-turns 30`、`--session-id`/`--resume` 与 stdin 传参），消除新版 `qodercli` 移除常驻 `control_request: initialize` 握手导致的 60 秒死锁并加严终态与脱敏校验；忽略 Codex `app-server` 带 `willRetry: true` 及非当前 `threadId`/`turnId` 的错误通知；在通用流式通道优先解包 `is_error: true` 错帧中的 `API Error:`，避免被非 0 退出码掩盖而错归为 `EXECUTION_FAILED`。
