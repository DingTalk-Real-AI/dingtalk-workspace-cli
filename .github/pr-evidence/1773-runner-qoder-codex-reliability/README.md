# Qoder 60s 握手死锁、Codex willRetry 与流式后端错误修复验证 · PR #1773

被测代码为 `cf58b5c5889981e9874207735cb40f0beb5279c9`，运行环境为 `go version go1.25.1 darwin/arm64`。截图由本次实际 `go test -json -race` 完成事件生成，限于下方列出的本地用例范围；另已完成本机 `qodercli 1.1.111` 真实参数与 `stdin` 前导 `-` 提示词解析核对。远端结果见 [GitHub Checks](https://github.com/DingTalk-Real-AI/dingtalk-workspace-cli/pull/1773/checks)。

## 指令 CI 集成测试 · connect / deap / devapp / runner

37 个顶层用例与 127 个子用例全部通过（共 164 项通过，0 失败、0 跳过），均在 `-race` 下执行；纯跨平台变更行覆盖率门禁为 `100.0000% (251/251 可执行语句，门槛 80%)`。覆盖 `connect`（Qoder 按轮公开 CLI、`--session-id`/`--resume` 隔离、stdin 传参、排队取消保活会话、失败一律重置会话且绝不自动重提提示词、后代持有 stdout 超时解除、终态 `result` 与独立 `error` 帧后有界排空与主进程退出回收、后代仅继承 stderr 触发 `ErrWaitDelay` 保留成功回复、Codex `willRetry`/跨 thread/turn 过滤、通用流式 `is_error` 解包与对象型错帧）、`deap`（多渠道流式/工具进度/原生附件/轻量化预检/私密脱敏）、`devapp`（连接计划契约）及 `runner`（后端错误归因与 Codex 续聊回归）。

![指令 CI 集成测试 connect deap devapp runner](command-ci.png)

## 复核

[执行记录](run.json) 包含完整命令、环境、退出码和原始 JSONL 的 SHA-256（`3253c9d720cfaf182f6814e52c06a06b1b2b93e36955b30383d4e40be94a2ea4`）。[指令结果](command-results.json) 保留全部完成事件。
