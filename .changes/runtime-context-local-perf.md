---
category: Changed
---

- **Runtime context 本地性能优化** — 为内置 MCP 与受信任官方网关 `mcp-meta` 请求将 `runtimeContextResolve()` 异步起跑点前移至 `runnerResolveAuthSnapshot()` 之前，与本机凭据/钥匙串读取并发重叠（插件、Runner、`--dry-run`/`--mock` 及非受信任自定义端点保持严格隔离）；同进程内复用首次成功的 runtime payload 定位与校验结果，消除 host-agent 缓存未命中时的重复 SHA-256 与归档核验；扩展 `agent-cache` 纯透传包装器（`env`/`timeout`/`gtimeout`/`nice`/`nohup`/`time`/`xargs`/`stdbuf`/`setsid`）并基于 `process.pid` 锚定与短命包装进程（`< 5s`、缺失启动时间或时钟回拨时 fail-closed）穿透查询，使一次性 `python3`/`node` 包装脚本命中宿主缓存且防止常驻嵌套 Agent 误判。
