# Local Runner 按设备派生 Personal Stream sourceId 验证 · PR #1770

被测代码为 `4f1fc7c8f972bca81f10ffa7b4dcb0267d91240b`，运行环境为 `go version go1.26.7 darwin/arm64`。截图由本次实际 `go test -json -race` 完成事件生成，限于下方列出的本地用例范围；另已完成本地签名 `darwin/arm64` 二进制实连线上 DWS 双设备并发与正式千问小钉单聊两轮定向派单实测。远端结果见 [GitHub Checks](https://github.com/DingTalk-Real-AI/dingtalk-workspace-cli/pull/1770/checks)。

## 指令 CI 集成测试 · helpers / runner / app

10 个顶层用例与 11 个子用例全部通过（共 21 项通过，0 失败、0 跳过），均在 `-race` 下执行；变更行覆盖率门禁为 `100.0000% (20/20 可执行语句，门槛 80%)`。覆盖设备级 `sourceId` 黄金向量与多 edition 前缀、同设备多 Runner 共享与跨设备隔离、内部个人事件消费链路（`Identity` / 幂等键 / `workdir` / IPC / `--stream-source-id`），以及 Runner 命令/契约/并发重试回归。

![指令 CI 集成测试 helpers runner](command-ci.png)

## 复核

[执行记录](run.json) 包含完整命令、环境、退出码和原始 JSONL 的 SHA-256（`1654e3f3145178df1866aafe6cb7648867e05cc0d2a174a6b6e869a4537e1e70`）。[指令结果](command-results.json) 保留全部完成事件。
