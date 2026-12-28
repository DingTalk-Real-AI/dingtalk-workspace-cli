# Qoder / QoderWork Runner 会话连续性与 session_id 同步验证

被测代码为 `1483ebc2d03819b827143c274e592ad325f78284`，运行环境为 `go version go1.25.1 darwin/arm64`。截图由本次实际 `go test -json -race` 完成事件生成，限于下方列出的本地用例范围。

## 指令 CI 集成测试 · connect / deap / devapp / runner

16 个顶层用例与 51 个子用例全部通过（共 67 项通过，0 失败、0 跳过），均在 `-race` 下执行；纯跨平台变更行覆盖率门禁为 `100.0000% (111/111 可执行语句，门槛 80%)`。覆盖 `runner`（`runnerSessions` 接入 `qoderStreamForwarder`、仅将 CLI 权威帧确认的 `session_id` 上报为 `externalSessionId`、`.runner-issued` 跨重启持久化和回滚）、`connect`（解析 `qodercli` 权威帧 `system/init` 与 `result` 中的 `session_id`/`sessionId` 并检查同帧别名冲突、严格续聊终态校验前不外发回调且缺少/非法/非权威/冲突 ID 立杀零泄漏并保活原映射）、`deap` 及 `devapp` 回归。

![指令 CI 集成测试 connect deap devapp runner](command-ci.png)

## 复核

[执行记录](run.json) 包含完整命令、环境、退出码和原始 JSONL 的 SHA-256（`06a43fc2c6510d5b0ee091b4936ad01af73959fede2d848daa41783742b40121`）。[指令结果](command-results.json) 保留全部完成事件。
