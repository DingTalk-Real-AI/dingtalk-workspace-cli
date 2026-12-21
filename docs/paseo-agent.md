# Paseo 本地接入

先安装并启动 Paseo，在本机配置 provider（模型提供方）。确保 `paseo` 在 PATH 中，macOS 也会检查应用包内的 CLI。DWS 不自动安装或启动 Paseo。用 `paseo status --json` 确认 `connectedDaemon` 为 `reachable`，用 `paseo provider ls --json` 查看已启用且可用的 provider。

## 三个入口

显式选择 `--channel paseo`。检测和预览只查找路径，实际连接时才执行上述只读检查。把示例中的 `codex` 换成本机的 provider。

```sh
dws dev connect --unified-app-id YOUR_APP_ID --channel paseo --agent-model codex --agent-workdir . --dry-run
dws dingtalk-tag connect --agent-uuid AGENT_UUID --channel paseo --agent-model codex --dry-run
dws dev runner connect --type dq --channel paseo --name Work-Paseo --agent-model codex --dry-run
```

仅有一个可用且已启用的 provider 时可以省略 `--agent-model`。支持 `provider`、`provider/model`、`'provider#thinking'` 和 `'provider/model#thinking'`，模型与思考选项在新建会话时生效。机器人、数字员工默认使用临时目录，Runner 默认使用当前目录。

权限由 Paseo 管理。请移除 `--agent-cmd`、`--agent-permission-mode`、`--agent-approval-mode`、`--yolo` 并取消设置 `DWS_AGENT_CMD`、`DWS_AGENT_PERMISSION_MODE`、`DWS_AGENT_APPROVAL_MODE`。子进程保留 `PASEO_HOME`，不继承宿主 Agent、工作区、远程地址或 DWS 凭据。

## 会话与回复

首次发送时，DWS 按本机实例和工作目录创建一个后台 local 工作区，保存到 `paseo-workspaces.json`。启用记忆时，`paseo-sessions.json` 按绑定、实例、目录和 provider 隔离。续聊前检查原生 ID、目录和 provider。仅当会话处于 `idle` 或 `error` 且没有待审批权限时才可续聊。Runner 显式指定会话 ID 时，检查超时返回 `PASEO_CHECK_TIMEOUT`，确认无法恢复目标时返回 `RESUME_FAILED`，不会新建会话。

受 Paseo 0.21.5 CLI 能力限制，首轮 `paseo run` 经 `-- <prompt>` 传参，续聊 `paseo send` 经 `0600` 临时文件 `--prompt-file` 传参。首轮正文可能出现在本机进程参数或审计记录中，不受续聊临时文件的 `0600` 权限保护，且受操作系统命令行长度限制。

PNG、JPEG、GIF 和 WebP 图片通过 `--image` 传入，其他附件保留提示词中的本地路径。流式预览仅展示 `logs -f` 中匹配本轮消息后、下一条用户消息前的正文和工具状态。等待结束后，DWS 停止跟随日志，核对历史与本轮消息，再从最终日志提取答案。

- 机器人和数字员工的 `/new` 只解除本地关联；`/clear` 删除原生 Agent，无法确认删除时保留关联。
- 提交前状态检查超时会保留原会话，不自动重置。提交后取消或超时时尝试 `stop`。无法确认停止时暂停复用，请在 Paseo 核实，勿重复提交。下次续聊时，确认会话已停止、没有待审批权限且成功读取历史后，自动恢复复用。
- `--agent-memory=false` 每轮新建 Agent，只在完成、明确失败或确认停止后尝试删除。等待授权或结果未知时会保留 Agent，请在 Paseo 中审批或查看执行记录。

## 本地验证

```sh
go test -race -count=1 ./internal/helpers -run '^TestCrossPlatformCoveragePaseo'
DWS_PASEO_TEST_BIN="$(command -v paseo)" go test -count=1 -v ./internal/helpers -run '^TestPaseoOfficialCLI$'
```

第一条使用模拟 CLI。第二条为可选检查，仅在临时 `PASEO_HOME` 中读取官方 CLI 状态，不创建工作区或调用模型。
