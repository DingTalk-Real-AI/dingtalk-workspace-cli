# Qoder / QoderWork Runner 会话连续性与 session_id 同步验证

被测代码为 `47de6d46a6c1843ff4e1f28f8c55d24a8d80ec33`，运行环境为 `go version go1.26.7 darwin/arm64`。截图由本次实际 `go test -json -race` 完成事件生成，限于下方列出的本地用例范围。

## 指令 CI 集成测试 · connect / deap / devapp / runner

16 个顶层用例与 57 个子用例全部通过（共 73 项通过，0 失败、0 跳过），均在 `-race` 下执行；纯跨平台变更行覆盖率门禁为 `100.0000% (159/159 可执行语句，门槛 80%)`。覆盖 `runner`（`runnerSessions` 暴露独立 `.confirmed` 已确认会话存储、权威帧冲突时保留历史映射并省略本轮 `externalSessionId`、旧版升级不外泄未确认 UUID、`.runner-issued` 跨重启持久化和回滚）、`connect`（流式 JSON token 解析 `qodercli` 权威帧 `system/init` 与 `result` 中的 `session_id`/`sessionId` 并拦截同名重复 key 与别名冲突、附件续聊失败统一重置 `.confirmed`、保留无 `session_id` 时的多轮本地延续、严格续聊终态校验前不外发回调且异常立杀零泄漏并保活原映射）、`deap` 及 `devapp` 回归。

![指令 CI 集成测试 connect deap devapp runner](command-ci.png)

## 复核

[执行记录](run.json) 包含完整命令、环境、退出码和原始 JSONL 的 SHA-256（`77a5eb35d1301e5ef2a96f081a57190c1b41bfd0c6c12d9182837b5c9ca00cd3`）。[指令结果](command-results.json) 保留全部完成事件。
