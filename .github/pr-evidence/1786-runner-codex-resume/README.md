# PR #1786 · Codex 会话恢复与错误归因

## 指令 CI 集成测试 · connect / runner

被测代码为 `fb107b424c18b81ba4ec641a7d7e09c276e50a41`，已同步主干 `3ca7bd036`。在 macOS arm64 上用 Go 1.26.7 和 Codex CLI 0.179.0 执行两组 `go test -json -race -count=1`，共 148 个顶层用例和 190 个子用例，338 项通过，0 失败，0 跳过。

| 指令 | 顶层用例 | 子用例 | 通过 | 验证范围 |
| --- | ---: | ---: | ---: | --- |
| connect | 84 | 111 | 195 | Codex app-server 转发、线程保存、恢复失败、权限继承 |
| runner | 64 | 79 | 143 | 严格续聊、短暂占用重试、工作目录和权限校验、取消及错误分类 |

`TestRunnerCodexStrictResumeLive` 在 `DWS_RUNNER_CODEX_LIVE=1` 下通过。该用例用测试桥接器连接本机真实 Codex，验证两轮回复符合预期，第二轮严格续接首轮的外部会话 ID。

![指令 CI 集成测试 connect runner](command-ci.png)

截图来自本地测试完成事件生成的报告。[执行记录](run.json) 包含命令、运行环境、时间、退出码及原始 JSONL 的 SHA-256。[测试明细](command-results.json) 列出每个用例的结果和耗时。[GitHub Checks](https://github.com/DingTalk-Real-AI/dingtalk-workspace-cli/pull/1786/checks) 单独记录远端 CI。
