---
category: Added
---

- **小钉本地 Runner Orca Bots** (#1749) — 为 `dws dev runner connect --channel orca` 新增原生 Orca Bots 自动发现（支持本地 Bot 变更监听与上报）、多 Bot 派活与续聊，保留普通 Orca Chat 默认行为，显式指定 `--orca-bot` 或 `DWS_ORCA_BOT` 时复用主 Bot Home，并支持在 `--agent-workdir` 目录未于 Orca 打开时将收件终端自动回退至已打开的本机工作区。
