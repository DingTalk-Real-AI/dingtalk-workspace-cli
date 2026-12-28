# Qoder / QoderWork Runner 会话连续性与 session_id 同步验证

被测代码为 `4c62627e4d4e5cb99a50c614d4b8a62388ae188a`，运行环境为 `go version go1.25.1 darwin/arm64`。截图由本次实际 `go test -json -race` 完成事件生成，限于下方列出的本地用例范围。

## 指令 CI 集成测试 · connect / deap / devapp / runner

16 个顶层用例与 51 个子用例全部通过（共 67 项通过，0 失败、0 跳过），均在 `-race` 下执行；纯跨平台变更行覆盖率门禁为 `100.0000% (86/86 可执行语句，门槛 80%)`。覆盖 `runner`（`runnerSessions` 接入 `qoderStreamForwarder`、`externalSessionId` 上报、`.runner-issued` 跨重启持久化和回滚）、`connect`（解析 `qodercli` 流式帧 `session_id`/`sessionId` 并同步回 `convSessions`、非法 ID 忽略、严格续聊权威会话帧先验校验与冲突立杀零泄漏、严格续聊失败保留原映射不误清、非严格模式维持既有行为）、`deap` 及 `devapp` 回归。

![指令 CI 集成测试 connect deap devapp runner](command-ci.png)

## 复核

[执行记录](run.json) 包含完整命令、环境、退出码和原始 JSONL 的 SHA-256（`bc88ea37e89dcfbde4c89458d56040f4589824f6d356eaf13c9f51efa2d4c1ad`）。[指令结果](command-results.json) 保留全部完成事件。
