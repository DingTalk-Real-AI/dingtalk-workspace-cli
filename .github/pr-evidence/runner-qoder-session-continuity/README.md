# Qoder / QoderWork Runner 会话连续性与 session_id 同步验证

被测代码为 `808dc535fa30f15021ad01352518d1842dba2fbf`，运行环境为 `go version go1.25.1 darwin/arm64`。截图由本次实际 `go test -json -race` 完成事件生成，限于下方列出的本地用例范围。

## 指令 CI 集成测试 · connect / deap / devapp / runner

16 个顶层用例与 51 个子用例全部通过（共 67 项通过，0 失败、0 跳过），均在 `-race` 下执行；纯跨平台变更行覆盖率门禁为 `100.0000% (57/57 可执行语句，门槛 80%)`。覆盖 `runner`（`runnerSessions` 接入 `qoderStreamForwarder`、`externalSessionId` 上报、`.runner-issued` 跨重启持久化和回滚）、`connect`（解析 `qodercli` 流式帧 `session_id`/`sessionId` 并同步回 `convSessions`、非法 ID 忽略、严格续聊漂移拦截、严格续聊失败保留原映射不误清、非严格模式维持既有行为）、`deap` 及 `devapp` 回归。

![指令 CI 集成测试 connect deap devapp runner](command-ci.png)

## 复核

[执行记录](run.json) 包含完整命令、环境、退出码和原始 JSONL 的 SHA-256（`65291b1024157d20b09f6970bae07f5f20163d4fc445fbf322290cc657e3a346`）。[指令结果](command-results.json) 保留全部完成事件。
