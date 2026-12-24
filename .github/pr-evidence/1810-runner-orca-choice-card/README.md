# PR #1810 · Orca Needs-you 单选卡片结构化元数据

## 指令 CI 集成测试 · runner

被测代码为 `21942dfa30b09c078d138b3a4ba41e0974b67f42`。在 macOS arm64 上使用 `go version go1.25.1 darwin/arm64` 执行 `runner` 套件全量 `go test -json -race -count=1`（覆盖 Runner 与 Orca 全部跨平台用例），共 107 个顶层用例和 251 个子用例，358 项通过，0 失败，0 跳过。

| 指令 | 顶层用例 | 子用例 | 通过 | 验证范围 |
| --- | ---: | ---: | ---: | --- |
| runner | 107 | 251 | 358 | Orca Needs-you 单选卡片、混合批次可选字段解码隔离、问题后置审批条件保留、Runner 生命周期与通知 |

![指令 CI 集成测试 runner](command-ci.png)

截图来自本地测试完成事件生成的报告。[执行记录](run.json) 包含命令、运行环境、时间、退出码及原始 JSONL 的 SHA-256。[测试明细](command-results.json) 列出每个用例的结果和耗时。[GitHub Checks](https://github.com/DingTalk-Real-AI/dingtalk-workspace-cli/pull/1810/checks) 单独记录远端 CI。
