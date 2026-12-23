# VoIP 个人通话事件

先读事件产品入口 [SKILL.md](../SKILL.md) 的命令规则、生命周期和失败处理。本参考统一覆盖当前全部公开的 VoIP 个人事件：`user_voip_call_receive_invite`（来电邀请）与 `user_voip_call_ended`（通话/AI 外呼结束）。

当需要实时感知 VoIP 来电邀请或 1v1 通话（含 AI 语音外呼）结束时，使用 `dws event consume` 长连接实时监听，不轮询通话或外呼状态。

## VoIP 全域能力边界与协作

| 场景 | 命令入口 | 所属参考 |
|---|---|---|
| 实时监听 VoIP 来电邀请与通话/外呼结束 | `dws event consume ...`（`--category voip`） | 本文件（全部 VoIP 个人事件唯一入口） |
| 开启/关闭个人 VoIP 通话纪要自动开启 | `dws voip minutes auto-start --enable` / `--enable=false` | [dingtalk-misc voip 参考](../../dingtalk-misc/references/voip.md) |
| 发起 AI 语音外呼或按 `taskId` 查外呼详情/听记链接 | `dws outbound-call create` / `detail` | [dingtalk-misc outbound-call 参考](../../dingtalk-misc/references/outbound-call.md) |
| 读取或导出通话产生的听记原文与摘要 | `dws minutes ...` | `dingtalk-minutes` |

常见协作闭环：

- **AI 语音外呼闭环**：先用 `dws event consume user_voip_call_ended --flatten -f ndjson` 建立监听并等待 stderr 输出 `[event] ready` 后，再用 `dws outbound-call create` 发起外呼；收到结束事件后读取 `task_id`、`connected`、`end_reason`、`duration_ms`，再按 `task_id` 调 `dws outbound-call detail` 查外呼结果及听记链接。
- **通话纪要链路验证**：先用 `dws voip minutes auto-start --enable --yes` 开启自动纪要，再联合监听 `user_voip_call_receive_invite` 与 `user_voip_call_ended` 完整跟踪通话起止，结束后通过 `dws minutes` 查询纪要。

## Event catalog

| 事件码 | 订阅规则 | 接收语义 | 必填参数 |
|---|---|---|---|
| `user_voip_call_receive_invite` | `all` | 当前用户作为被叫收到语音通话邀请；服务端已将通话切换为会议模式 | 无 |
| `user_voip_call_ended` | `all` | 当前用户参与的 1v1 VoIP 通话（含 AI 语音外呼）结束，返回接通状态、结束原因及可选外呼 `task_id` | 无 |

CLI 使用当前用户 OAuth 身份创建 `ruleType=all`、`filterRule={}` 的订阅。两个事件均不接受 `--user`、`--open-dingtalk-id`、`--group`、`--query`、`--filter-json` 或 `--role-types`。

## Commands

查看目录和稳定扁平 Schema：

```bash
dws event list --category voip
dws event schema user_voip_call_receive_invite --flatten
dws event schema user_voip_call_ended --flatten
```

单事件监听：

```bash
# 仅监听来电邀请
dws event consume user_voip_call_receive_invite --flatten -f ndjson

# 仅监听通话/AI 外呼结束
dws event consume user_voip_call_ended --flatten -f ndjson
```

同一命令联合监听全部 VoIP 事件（独立订阅、共享 personal bus，等待 `[event] ready event_count=2`）：

```bash
dws event consume user_voip_call_receive_invite user_voip_call_ended --flatten -f ndjson
```

数字员工接收来电邀请并需要使用动态 MeetingSDK 凭证自动入会时，必须显式允许凭证进入 stdout，并把输出直接通过受控管道交给入会进程；不要使用 `tee` 或写日志。`--include-voip-sdk-token` 仅对 `user_voip_call_receive_invite` 生效，单独订阅 `user_voip_call_ended` 时传该参数会被拒绝：

```bash
dws event consume user_voip_call_receive_invite \
  --flatten \
  --include-voip-sdk-token \
  -f ndjson
```

自测时先登录目标用户并启动监听，等待 `[event] ready`；再发起一通 VoIP 语音通话或 AI 语音外呼并完成挂断/拒接/超时。有界取样可加 `--max-events 1` 或 `--duration 5m`。

## Output contract

`--flatten` 把服务端 camelCase payload 映射为稳定的 snake_case 顶层字段（`jq_root_path` 为 `.`）。

### 1. 来电邀请（`user_voip_call_receive_invite`）

```json
{
  "type": "user_voip_call_receive_invite",
  "event_id": "...",
  "timestamp": 0,
  "subscribe_id": "...",
  "biz_id": "VOIP_<roomId>_<calleeUid>",
  "corp_id": "ding...",
  "call_id": "...",
  "caller_uid": "0147333457361236773",
  "caller_corp_id": "ding...",
  "caller_open_dingtalk_id": "D...",
  "callee_uid": "digital-3559506650",
  "callee_corp_id": "ding...",
  "call_type": "conference",
  "room_id": "...",
  "sdk_app_id": "meeting-sdk-app-id",
  "sdk_expire_time": 1780634079,
  "create_time": 0,
  "event_time": 0
}
```

- `event_id` 是 transport 事件 ID；`biz_id` 是业务事件唯一 ID，同一事件重试时保持不变，业务去重优先使用 `biz_id`。
- `caller_uid` 读取服务端 `body.callerUserId`；滚动发布期间仍兼容旧的 `body.callerUid`。它与 `callee_uid` 均以字符串输出，必须保留前导 `0`、连字符等原始内容，不要转换为数字。
- `caller_open_dingtalk_id` 来自 `body.callerOpenDingTalkId`，是主叫在当前订阅者视角的 openDingTalkId（`D` 前缀）；服务端未提供时不输出该字段。
- `sdk_app_id` 与 `sdk_expire_time` 来自非敏感的 `body.sdkAuth`；`sdk_expire_time` 是 Unix 秒。
- 完整 `sdkToken` 来自 `body.sdkAuth.sdkToken`；滚动发布期间兼容旧消息属性 `X-Mozi-Agent-Sdk-Token`，新 body 字段优先。默认输出会删除 body 与 header 中的 token，`--flatten` 也不输出 `sdk_token`；只有显式 `--include-voip-sdk-token` 才会提供它。数字员工使用 `sdk_app_id + sdk_token` 登录 MeetingSDK，并应在 `sdk_expire_time` 前完成使用。
- `--flatten` 默认不输出敏感入会码 `room_code`，避免终端记录、`tee` 文件或 Agent 上下文意外泄露。
- `create_time` 与 `event_time` 都是毫秒时间戳；前者是通话邀请创建时间，后者是业务事件时间。
- payload 缺失、body 缺失、`bizid` 为空或无法解析时，consume 会在 stderr 输出 warning，并只把不含业务 payload 的基础事件字段写到 stdout，避免敏感值从异常回退路径泄露。

### 2. 通话结束（`user_voip_call_ended`）

```json
{
  "type": "user_voip_call_ended",
  "event_id": "...",
  "timestamp": 1775000120200,
  "subscribe_id": "...",
  "biz_id": "user_voip_call_ended:room-001:10001",
  "event_time": 1775000120000,
  "corp_id": "ding...",
  "biz_type": "audio_talk",
  "caller_open_dingtalk_id": "D...",
  "callee_open_dingtalk_id": "D...",
  "caller_nick_name": "张三",
  "callee_nick_name": "李四",
  "connected": true,
  "end_reason": "CALLER_HANGUP",
  "start_time": 1775000000000,
  "connect_time": 1775000008000,
  "end_time": 1775000120000,
  "duration_ms": 112000,
  "task_id": "task-ai-outbound-001"
}
```

- `biz_id` 是单事件每订阅者的业务幂等键，重投保持不变，按此去重；不要解析其内部格式。需要排序时按 `event_time`（毫秒时间戳），不依赖到达顺序。
- `biz_type` 为通话业务类型：`audio_talk`（含 AI 语音外呼）或 `single_talk`（普通 1v1 音视频通话）。
- `corp_id` 可选；个人通话无所属组织时省略。
- `caller_open_dingtalk_id` / `callee_open_dingtalk_id` 分别是主叫与被叫在当前订阅者视角的 openDingTalkId（`D` 前缀）；缺失时省略（如 SIP 等非钉钉域被叫可能无 `callee_open_dingtalk_id`）。`caller_nick_name` / `callee_nick_name` 为可选昵称。
- `connected` 表示本通通话是否真实接通；未接通时 `connected=false`、`duration_ms=0`，且 `connect_time` 省略；接通时 `connect_time` 为被叫接通毫秒时间戳。`start_time`、`end_time` 均为毫秒时间戳。
- `end_reason` 为通话结束原因枚举：`CALLER_HANGUP`、`CALLEE_HANGUP`、`CALLER_CANCELED`、`CALLEE_REJECTED`、`CALLEE_NO_ANSWER`、`CALLEE_BUSY`、`AI_AGENT_FAILED`、`HEARTBEAT_LOSS`、`INTERRUPTION`、`NO_PERMISSION`、`SYSTEM_CLOSE`（CLI 向前兼容未来新增的非空枚举值，不做硬截断）。
- `task_id` 仅在 AI 语音外呼通话时携带，可直接传给 `dws outbound-call detail --task-id <task_id>` 查询详情与听记链接；普通 VoIP 通话省略该字段。
- **异常记录契约**：当上游载荷缺失必填字段、字段类型错误或取值非法（如负时长、非正时间戳）时，`--flatten` 输出带 `projection_error` 字段的异常记录（例如 `"projection_error": "missing_required_field:end_reason"`），仅包含 `type/event_id/timestamp/subscribe_id/biz_id/projection_error`，不含业务字段与 `receivers`；消费方必须先判断 `projection_error`，存在时不作为业务事件处理。

### 3. 脱敏与原始输出边界

- 不传 `--flatten` 时保持 transport envelope，但 DWS 会自动脱敏：对 `user_voip_call_receive_invite` 移除 `roomCode` 和 `sdkToken`（显式 `--include-voip-sdk-token` 时保留 token）；对 `user_voip_call_ended` 递归移除 `receivers`、`roomCode`、`sdkToken` 并剥离 `X-Mozi-Agent-Sdk-Token` header。
- 全部 VoIP 事件的 `-f raw` 必须与 `--debug-raw-events` 同时使用，避免绕过默认脱敏；仅在服务端联调确需查看原始投递数据时启用，不要持久化或传播敏感内容。

## Boundary

DWS CLI 负责声明 EventKey、创建个人订阅、消费 Stream、输出稳定字段和管理生命周期。VoIP 服务端负责识别通话参与方、投递来电邀请与通话结束事件；如果订阅创建成功但通话后没有事件，应携带 trace 与服务端团队核对 Provider、事件路由和 MQ 投递，不通过反复创建订阅绕过重试保护。
