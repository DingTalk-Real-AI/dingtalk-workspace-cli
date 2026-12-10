---
category: Added
---

- **数字员工 Orca 渠道** — `dingtalk-tag connect --channel orca` 与 `dev connect --channel orca` 通过 Orca CLI（`agent launch/send/wait/read`）把消息交给本地 Orca 中的 chat Agent，按会话保存 Orca 会话 ID；需要 `--agent-workdir` 指向 Orca 中已打开的目录，可用 `DWS_ORCA_AGENT` 选择 Agent，结果未确认时不自动重发。
