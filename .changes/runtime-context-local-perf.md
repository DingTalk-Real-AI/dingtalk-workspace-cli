---
category: Changed
---

- **Runtime context 本地性能优化** — 为内置 MCP 与受信任官方网关 `mcp-meta` 请求将 `runtimeContextResolve()` 异步起跑点前移至 `runnerResolveAuthSnapshot()` 之前，与本机凭据/钥匙串读取并发重叠（插件、Runner、`--dry-run`/`--mock` 及非受信任自定义端点保持严格隔离）；同进程内复用首次成功的 runtime payload 定位与校验结果，消除 host-agent 缓存未命中时的重复 SHA-256 与归档核验；扩展 `agent-cache` 透明启动器白名单（`sh`/`bash`/`zsh`/`cmd`/`pwsh` 及 `env`/`timeout`/`gtimeout`/`nice`/`nohup`/`time`/`xargs`/`stdbuf`/`setsid`）并支持 `StateReady` 按匹配宿主 `process.pid` 锚定写入，查询严格仅穿透透明启动器白名单、不在未知进程上向上回溯，避免共享父进程下新启动的不同 Agent 误命中前序缓存。
