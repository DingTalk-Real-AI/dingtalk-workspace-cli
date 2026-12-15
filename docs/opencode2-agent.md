# OpenCode v2 本地接入

`--channel opencode2` 使用 [OpenCode v2](https://github.com/anomalyco/opencode/releases/tag/v2.5.1) 的私有服务。`--channel opencode` 仍使用 `opencode-ai` 和 v1 协议。

## 安装与检测

单独安装 v2 可运行 `npm i -g @opencode/cli`。这个包同时提供 `opencode2` 和 `opencode`。已有 v1 时，请保留原来的 `opencode`，让 DWS 自动安装到独立的 npm prefix，或手动安装到独立目录并仅将 `opencode2` 暴露到 PATH。不要用 `npm --force` 覆盖旧命令。设置 `DWS_CONNECT_NO_INSTALL=1` 可以禁用自动安装。

`dws dev runner detect` 和 `--dry-run` 只检查路径，不启动候选程序。预览只把 `opencode2` 和独立安装目录中的同名程序列为 v2 候选。若两个文件名指向同一程序，预览保留两个候选。Runner 自动选渠在真正连接时才根据版本选择渠道。仅有 `opencode` 时，也可显式指定 `--channel opencode2` 建联。实际启动前，DWS 按上述顺序查找，最后尝试 `opencode`。任何候选程序的 `--version` 都必须明确报告主版本至少为 2。连接时还会验证服务的 v2 协议。若要使用自定义命令，请选择 `--channel custom`。

## 三个入口

```sh
dws dev connect --channel opencode2 --agent-permission-mode ask --agent-workdir . --dry-run
dws dingtalk-tag connect --agent-uuid <agentUuid> --channel opencode2 --agent-permission-mode ask --dry-run
dws dev runner connect --type dq --channel opencode2 --name Work-OpenCode2 --dry-run
```

先在 OpenCode 中配置模型提供商。可用 `--agent-model provider/model` 或 `--agent-model 'provider/model#variant'` 覆盖模型。`--agent-timeout` 以秒为单位。机器人和数字员工建议显式选择 `ask`，仅开放 read、glob、grep，其他工具默认拒绝。Runner 默认受限，禁止所有工具。`--yolo` 放开工具权限，仍禁用交互提问。无法处理的交互确认会停止本轮。这些是 OpenCode 的会话权限，不能提供操作系统级沙箱。只在可信工作目录中使用已审核的插件和配置。

机器人和数字员工的 `/new` 只解除会话关联，`/clear` 同时删除当前原生会话。`--agent-memory=false` 使用内存数据库，逐轮清理。启用记忆时，DWS 按绑定分开保存 v2 数据库和 `opencode2-sessions.json`。续聊前校验原生 ID 与工作目录，重新应用当前权限。Runner 仅允许严格恢复该绑定已知的 ID，缺失时返回 `RESUME_FAILED`。

## 协议与验证

适配器使用 `serve --stdio --hostname 127.0.0.1 --port 0`，以随机密码进行 HTTP Basic 认证。启动阶段只请求 `/api/info`。每轮先订阅 `/api/event`，再向 `/api/session/{id}/prompt` 提交消息，收到对应的 `session.inbox.delivered` 后转发正文和工具状态。推理、工具参数和结果不会进入进度卡。受支持的本地普通文件通过文件 URL 传入，超过 20 MB 的文件、音视频和目录会明确提示跳过。取消时撤回未投递消息并调用 `interrupt`。续聊前检查 `inbox` 和 `/api/session/active`，上一轮仍在排队、执行或状态无法确认时暂停复用。退出时关闭服务的 stdin。

[官方 OpenAPI](https://github.com/anomalyco/opencode/blob/v2.5.1/packages/protocol/openapi.json) 和 [非交互客户端](https://github.com/anomalyco/opencode/blob/v2.5.1/packages/cli/src/run/noninteractive.ts) 给出了会话与事件定义。下面的可选冒烟测试使用真实 CLI、临时配置和本机模拟模型。

```sh
DWS_OPENCODE2_TEST_BIN="$(command -v opencode2)" go test -race -count=1 -v ./internal/helpers -run '^TestOpenCode2OfficialCLI$'
```
