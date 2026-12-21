---
category: Changed
---

- **Runtime context** — 将业务请求等待预算收紧至 1.5s（登录与 `dws doctor` 保留 3s），新增跨进程失败指数退避（`1m → 5m → 15m → 1h`，热态零磁盘写，支持 `dws doctor` 绕过并清除），并为非 `mcp-meta` 请求并发解析身份头与上下文、过滤临时占位值。
