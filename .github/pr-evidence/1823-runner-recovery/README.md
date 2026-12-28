# PR #1823 · Local Runner Codex 权限/续聊与 Qoder 失败诊断

## 指令 CI 集成测试 · connect / runner

被测代码为 `f5571ad3df997313a2738ffdbf6d5cb47d04f3b1`，基于主干 `9ea59823e`。在 macOS arm64 上用 `go version go1.25.1 darwin/arm64` 和 `codex-cli 0.180.0` 执行两组 `go test -mod=readonly -json -count=1 -race`，共 162 个顶层用例和 249 个子用例，411 项通过，0 失败，0 跳过。

| 指令 | 顶层用例 | 子用例 | 通过 | 耗时 | 验证范围 |
| --- | ---: | ---: | ---: | ---: | --- |
| connect | 95 | 156 | 251 | 58.519s | Codex app-server 优雅关闭、权限校验、Qoder 流解析与失败帧/stderr 429 识别 |
| runner | 67 | 93 | 160 | 50.502s | Codex `auto-review`、续聊沙箱网络对称继承、严格续聊 1.5s 写锁重试、Qoder 失败回执 |

`TestRunnerCodexStrictResumeLive` 与 `TestRunnerCodexAutoReviewAndNetworkResumeProtocolLive` 均在 `DWS_RUNNER_CODEX_LIVE=1` 下通过，验证本机真实 Codex 0.180.0 的同线程严格续聊、`auto_review` + `networkAccess=true` 对称继承与防提权校验。

![指令 CI 集成测试 connect runner](command-ci.png)

截图来自本地测试完成事件生成的报告。[执行记录](run.json) 包含命令、运行环境、时间、退出码及原始 JSONL 的 SHA-256。[测试明细](command-results.json) 列出每个用例的结果和耗时。[GitHub Checks](https://github.com/DingTalk-Real-AI/dingtalk-workspace-cli/pull/1823/checks) 单独记录远端 CI。
