# Google Antigravity CLI（`agy`）本地接入

`--channel agy` 通过本地 Google Antigravity CLI（`agy`）的无头流式协议接入机器人（`dws dev connect`）、数字员工（`dws dingtalk-tag connect`）与本地 Runner（`dws dev runner connect`）三个入口。

## 安装与检测

DWS 不自动安装 `agy`（官方安装脚本不静默执行）。请先按平台安装并登录：

- **macOS / Linux**：`curl -fsSL https://antigravity.google/cli/install.sh | bash`
- **Windows (PowerShell)**：`irm https://antigravity.google/cli/install.ps1 | iex`
- **登录**：执行 `agy login`（或配置 `GEMINI_API_KEY` / ADC）并用 `agy login --status` 验证

未命中 `PATH` 时，DWS 会按顺序回退查找 `~/.local/bin/agy`（Unix）或 `%LOCALAPPDATA%\agy\bin\agy.exe`（Windows，`LOCALAPPDATA` 缺失时回退 `%USERPROFILE%\AppData\Local\agy\bin\agy.exe`）。

`dws dev runner detect` 与所有 `--dry-run` 只做只读路径检查，不执行 `agy` 子进程。`agy` 不参与 `--channel auto` 自动探测，需显式传入 `--channel agy`。该渠道拒绝 `--agent-cmd` / `DWS_AGENT_CMD`（自定义命令请使用 `--channel custom`）。

## 三个入口

```sh
dws dev connect --channel agy --unified-app-id YOUR_APP_ID --dry-run
dws dingtalk-tag connect --agent-uuid AGENT_UUID --channel agy --dry-run
dws dev runner connect --type dq --channel agy --name Work-Agy --agent-workdir . --dry-run
```

- **预检**：三个入口在真实建联时均会执行只读检查 `agy --version`（要求 `agy >= 1.6.0`，支持 `--no-server`）与 `agy login --status`，未安装、版本过低、未登录或版本不兼容时提前报错，不调用模型。
- **模型与思考强度**：`--agent-model` 可选，留空使用 `agy` 默认模型；支持 `<model>` 或 `<model>#<effort>`（思考强度枚举：`none` / `low` / `medium` / `high` / `xhigh` / `max`），分别透传为 `--model` 与 `--effort`。可用 `agy models` 查看当前账号可用模型。
- **工作目录**：机器人与数字员工省略 `--agent-workdir` 时复用默认工作目录 `dws-connect-wd`（如需目录隔离建议显式指定 `--agent-workdir`）；LocalRunner 默认使用当前工作目录。显式指定的目录必须存在。

## 权限模式与安全边界

为了防止无人值守场景误触发高权限操作，三个入口在 `--channel agy` 下**默认均为 `ask` 受限模式**（可通过 `--agent-permission-mode bypass`、`--agent-approval-mode yolo` 或 `--yolo` 显式放行，优先级：`--agent-permission-mode` > `DWS_AGENT_PERMISSION_MODE` > `--agent-approval-mode` > `DWS_AGENT_APPROVAL_MODE` > `--yolo`）：

- **`ask`（默认）**：每轮写入独立的临时 `--settings` JSON 文件（Unix 权限 `0600`，Windows 继承临时目录 ACL；回合结束或取消时自动删除，绝不修改 `~/.gemini/antigravity-cli/settings.json`），启用 `"toolPermission": "strict"`、`allowNonWorkspaceAccess: false`、`notifications: false`，并在 `permissions.deny` 中显式禁止 `read_file(*)`、`write_file(*)`、`command(*)`、`mcp(*)`、`read_url(*)`、`execute_url(*)`。
  - **附件与读文件边界**：`ask` 受限模式完全禁止本地文件读取与工具调用。消息携带图片或可下载附件时，DWS 会前置快速失败（跳过下载与模型调用）并提示切换 `--agent-permission-mode bypass` 或 `--yolo`，不泄露本地路径；机器人 `ask` 模式遇到含 `unknownMsgType` 的合并转发时，会先仅补拉元数据（零文件下载），一旦补拉出可下载附件即在下载与模型调用前拦截，纯文本或仅含未能定位原始文件的条目则不下载本地文件并继续按文字处理；运行中一旦触发工具权限拒绝，DWS 会立即停止后续正文与工具进度投影，并返回脱敏后的中文权限提示。
- **`bypass` / `yolo`**：追加 `--dangerously-skip-permissions`（不生成临时 `--settings` 文件），允许工作区工具执行与本地附件读取。
- **Hooks 说明**：`agy` 自身的 `.agents/hooks.json` 与 `~/.gemini/config/hooks.json` 钩子配置不受临时 `--settings` 覆盖；如在工作区或本机配置了自定义 hooks，请自行核对其触发范围与安全性。
- **环境变量隔离**：子进程剥离全部 `DWS_*` 与 `ANTIGRAVITY_*` 环境变量，保留 `HOME` / `GEMINI_API_KEY` / ADC 等认证与代理变量，并固定设置 `DWS_DUMP_RAW=0`、`AGY_CLI_DISABLE_AUTO_UPDATE=true`、`AGY_CLI_GRAPHICS=off`、`AGY_CLI_OSC94=off`。

## 协议、会话记忆与清理边界

- **无头流式协议**：每轮以独立子进程启动 `agy --no-server --input-format stream-json --output-format stream-json --disable-slash-commands`，通过 stdin 写入单行 `user` JSON 事件并关闭 EOF，实时投影正文流与脱敏工具状态（屏蔽内部思考、工具参数/输出及子 Agent 内部步进），支持本地取消与超时回收。无论 `ask` 还是 `bypass` 模式，取消或超时均仅保证终止并回收直接启动的 `agy` 子进程及临时 `--settings` 文件，不保证回收自定义 hooks 等派生的后台/孤儿进程，亦不撤回已发出的上游模型请求；机器人场景超时后会按统一策略清除该会话本地映射以便下一轮重建。
- **会话记忆与严格续聊**：开启 `--agent-memory`（默认开启）时，按 `(scope, agyHome, absWorkDir)` 隔离保存 `conversation_id` 至 `agy-sessions.json`，续聊时传入 `--conversation <id>`。隐式续聊遇到旧会话不存在且未产出输出时自动清映射重建一次；LocalRunner 显式/严格续聊在流式解析前置校验 `conversation_id`，遇到会话不存在或 ID 漂移立即停止投影并返回 `RESUME_FAILED`，绝不新建或泄露错误会话内容。
- **`/new`、`/clear` 与本地历史留存**：`/new` 与 `/clear` 仅清除 DWS 本地 `agy-sessions.json` 映射，不删除 `agy` 自身磁盘记录。由于 `agy` 当前无头协议未提供禁用落盘的参数，每次真实回合都会在 `agy` 本地会话库留存历史，如需清理请手动执行 `agy conversations clean --yes <id>`（`--yes` 须置于 `<id>` 之前）。

## 本地验证

```sh
go test -race -count=1 ./internal/helpers -run '^TestCrossPlatformCoverageAgy'
# 可选：针对本机真实 agy 执行只读预检（加 DWS_AGY_TEST_ALLOW_TURN=1 才执行真实回合）
DWS_AGY_TEST_BIN="$(command -v agy)" go test -race -count=1 -v ./internal/helpers -run '^TestAgyOfficialCLI$'
```
