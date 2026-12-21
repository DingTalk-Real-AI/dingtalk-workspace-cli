---
category: Changed
---

- **Runtime context Agent 识别异步非阻塞与 24h 缓存** — 拆分 `agentProvider` 的确定性本地缓存快路径与单次后台原生采集慢路径：常规业务与登录路径并发执行 UMID 与 Agent 解析，缓存命中时零等待返回，缓存未命中时业务侧最多短等 `50ms` 即放行请求，后台原生采集在命令存活期内完成后自动原子补写本地缓存并可供退出前 telemetry 读取；`dws doctor`（`ResolveFresh`）采用最长 `6s` 预热窗口同步完成验签与落盘；同时将 `agent-cache` TTL 从 `10m` 延长至 `24h`，保持既有透明启动器白名单与跨 Agent 缓存隔离不变。
