# OpenCode v2 接入验证 · PR #1743

被测代码为 `6728977c1953cbcca29d4a70549d3825088512e2`，运行环境为 `go version go1.26.7 darwin/arm64`。截图由本次实际 `go test -json` 完成事件生成，限于下方列出的本地用例范围。远端结果见 [GitHub Checks](https://github.com/DingTalk-Real-AI/dingtalk-workspace-cli/pull/1743/checks)。

## Agent 测试报告 · dingtalk-tag / tag

4 个顶层用例与 296 个子用例全部通过，0 失败、0 跳过。覆盖数字员工最终 Schema、工具选择和示例校验。2028 项示例中，1716 项做普通契约检查，296 项执行 dry-run，16 项仅校验契约。

![Agent 测试报告 tag](agent-report.png)

## 指令 CI 集成测试 · connect / deap / devapp / runner

25 个顶层用例与 17 个子用例全部通过，0 失败、0 跳过。在 `-race` 下执行三入口命令与适配器回归。验证预览不启动候选程序、机器人删除失败保留映射且提示重试、员工启动无模型请求，Runner 按主版本选渠并严格恢复，以及中断失败后执行中和排队中的会话均不可复用。真实 `@opencode/cli@2.5.1` 使用本地模拟模型，未发起线上调度、真实模型请求或消息投递。

![指令 CI 集成测试 connect deap devapp runner](command-ci.png)

## 复核

[执行记录](run.json) 包含命令、环境、起止时间、退出码和原始 JSONL 的 SHA-256。[Agent 结果](agent-results.json) 与 [指令结果](command-results.json) 只保留完成事件。复跑时取消环境中的 `CODEX_HOME`，按各组 `environment` 设置变量并运行 `command`。指令组额外设置 `DWS_OPENCODE2_TEST_BIN` 指向隔离安装的 `opencode2` 可执行文件。
