# T3 Code 本地接入

`--channel t3code` 通过本地 [T3 Code](https://t3.codes/) 的公开 `t3` CLI 驱动已注册项目中的线程，支持机器人（`dws dev connect`）、数字员工（`dws dingtalk-tag connect`）与本地 Runner（`dws dev runner connect`）三个入口。当前协议验证基线为 `v0.1.16-nightly`。

## 安装与检测

先安装并启动 T3 Code 桌面端，确保 `t3` 命令在 `PATH` 中可用；未命中 `PATH` 时，DWS 会按顺序回退查找 `$T3CODE_HOME/bin/t3` 与 `~/.t3/bin/t3`。若桌面端被移动或移除导致启动脚本退出 127，请重新安装或打开一次 T3 Code 桌面端更新 `t3` 命令。

`dws dev runner detect` 与 `--dry-run` 只检查本地路径，不启动子进程也不修改 T3 Code 项目列表。`t3code` 不参与 `auto` 自动探测，需显式传入 `--channel t3code`。该渠道拒绝 `--agent-cmd` / `DWS_AGENT_CMD`（自定义命令请使用 `--channel custom`）。

## 三个入口

```sh
dws dev connect --channel t3code --unified-app-id YOUR_APP_ID --agent-workdir /path/to/registered-project --dry-run
dws dingtalk-tag connect --agent-uuid AGENT_UUID --channel t3code --agent-workdir /path/to/registered-project --dry-run
dws dev runner connect --type dq --channel t3code --name Work-T3Code --agent-workdir /path/to/registered-project --dry-run
```

- `--agent-workdir` 必填（`dev runner` 默认当前工作目录），且必须指向已在 T3 Code 中注册的项目目录；DWS 绝不静默执行 `t3 project add`。若提示项目未注册，请先在 T3 Code 桌面端打开该目录或手动运行 `t3 project add <目录>`。
- `--agent-model` 可选；留空使用项目默认模型，非空须采用 `<provider>/<model>` 格式（如 `codex/gpt-5.3-codex`），仅在新建线程首轮通过 `--provider` 与 `--model` 生效，续聊沿用原线程模型。
- 执行权限与审批由本机 T3 Code 管理，预览与建联均显式拒绝 `--agent-permission-mode`、`--agent-approval-mode`、`--yolo` 及对应环境变量。
- 开启 `--agent-memory`（默认开启）时，会话映射按 `(scope, T3CODE_HOME, absWorkDir)` 隔离保存于 `t3code-sessions.json`；`/new` 解除本地映射，`/clear` 退化为 `/new`（原线程保留在 T3 Code）。

## 能力边界与协议

- **预检**：三个入口（机器人、数字员工、本地 Runner）在真实建联启动时均会执行只读命令 `t3 thread list --project <absWorkDir> --json` 验证服务可达、CLI/服务端兼容及项目已注册，并解析 `projectId`；`--dry-run` 与 `detect` 不执行该命令。
- **回合执行**：首轮调用 `t3 thread start --wait --json [--provider <p> --model <m>] <absWorkDir> -`，续聊前先调用 `t3 thread show <threadId> --messages 1 --json` 校验线程存在、ID 匹配、未归档、非只读且属于当前项目，再调用 `t3 thread send --wait --json <threadId> -`。正文始终经 stdin 传入，附件以本地路径随正文提供，子进程剥离全部 `DWS_*` 凭据与 `T3CODE_THREAD_ID` 并保留 `T3CODE_HOME`。
- **流式与取消限制**：`t3 thread` 当前未提供增量事件流或远端中断命令，回复为一轮完成后整体返回；本地取消或 `--agent-timeout` 超时仅停止本地等待，已提交的任务仍可能继续执行，DWS 会保留会话并标记待确认，不自动重发。
- **等待输入（退出码 2）**：当线程进入等待回答/确认状态且返回合法等待回执时，开启记忆的对话会记住该 `threadId` 以便单问题时直接回复继续，无记忆模式仅引导前往 T3 Code 桌面端处理，绝不误判为成功。
- **严格续聊与并发保护**：对同一原生 `threadId` 的校验与发送串行执行；Runner 严格续聊遇到线程缺失、已归档、只读或项目不匹配时返回 `RESUME_FAILED`，绝不新建线程。

## 本地验证

可选的真实 CLI 冒烟测试默认跳过；仅在显式提供 `t3` 路径与已注册项目目录时执行只读预检（额外设置 `DWS_T3CODE_TEST_ALLOW_TURN=1` 才触发真实回合）：

```sh
DWS_T3CODE_TEST_BIN="$(command -v t3)" DWS_T3CODE_TEST_PROJECT="/path/to/registered-project" \
  go test -race -count=1 -v ./internal/helpers -run '^TestT3CodeOfficialCLI$'
```
