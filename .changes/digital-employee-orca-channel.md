---
category: Added
---

- **数字员工 Orca 渠道** — `dingtalk-tag connect --channel orca` 与 `dev connect --channel orca` 通过 Orca CLI（`agent launch/send/wait/read`）把消息交给本地 Orca 中的 chat Agent，按会话保存 Orca 会话 ID；需要 `--agent-workdir` 指向 Orca 中已打开的目录，可用 `DWS_ORCA_AGENT` 选择 Agent，结果未确认时不自动重发。
- **Orca Bot 模式** — 两个 `connect --channel orca` 入口均可用 `DWS_ORCA_BOT` 选择 Bot，并用 `DWS_ORCA_TERMINAL` 指定保持打开的 Orca 普通 shell 句柄。Bot chat 可按会话保存，结果未确认时提示到 Orca 查看。
