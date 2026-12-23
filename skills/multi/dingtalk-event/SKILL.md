---
name: dingtalk-event
description: 本地事件发送与订阅、企业自建应用三方事件发送与个人 IM 等事件监听。Use when 本地脚本或程序发送/订阅自定义事件（任务完成、状态变化、监控告警等）、发送三方事件或监听消息/@我/某人/某群/全部消息、已读/撤回/reaction、群成员加入/群成员退出、审批任务创建/完成/转交、审批实例发起/抄送/终止/完成、VoIP 通话邀请、待办创建/更新/删除、新邮件、日程创建/新增参与/修改/取消、好友申请/添加、员工职位/部门变更、听记创建/纪要生成、互动卡片回调、AI 表格对象、文档节点/评论/成员/共享范围、监听宜搭审批/普通表单变化、会议开始/入会/结束/邀请，或发现应用事件、查询 Schema、消费事件。前缀：dws event。
metadata:
  cli_version: ">=0.2.14"
  category: product
  requires:
    bins:
      - dws
---

# 钉钉个人与应用事件

> **前置：执行 `dws` 前必须完整读取 [`dingtalk-shared`](../dingtalk-shared/SKILL.md)。**Shared references 仅按需加载。

个人事件以外，应用事件经远端目录发现（见 [应用事件参考](references/event-app.md)）；消息、审批、待办、日程操作分别走 `dingtalk-chat`、`dingtalk-misc`、`dingtalk-todo`、`dingtalk-calendar`。

本地脚本或程序用 `dws event send-local` 给当前用户发送自定义事件，接收端监听 `user_local_event` 并可按业务类型过滤；企业自建应用用 `dws event send` 上报三方事件，见[发送参考](references/event-send.md)。

<!-- dws-intent: event.listen.im -->消息、reaction、已读和撤回的默认监听入口是 `dws event +listen-im`；
只有群生命周期、Filter DSL、原始 envelope 或底层订阅控制才使用 `event consume`。

<!-- dws-intent: event.listen.oa -->OA 审批任务与审批实例的实时变化使用 `dws event consume`；查询或操作已有审批走 `dws oa`，不要用轮询模拟事件。

<!-- dws-intent: event.listen.todo -->待办创建、更新或删除的实时变化使用 `dws event consume`；查询或操作已有待办走 `dws todo`，不要用轮询模拟事件。

## Golden Route

| 用户意图 | 唯一推荐入口 |
|---|---|
| 监听 @我的消息 | `dws event +listen-im --kind at-me` |
| 监听某人发来的消息 | `dws event +listen-im --kind sender --user-query <姓名>` |
| 监听指定群消息 | `dws event +listen-im --kind group --chat-query <群名>` |
| 同一人/群的消息、表情、已读或撤回 | `dws event +listen-im --kind <sender|group> --events message,reaction,read,recall ...` |
| 监听全部单聊或全部群消息 | `dws event +listen-im --kind <all-direct|all-group>`（`user_im_message_receive_o2o_all`/`user_im_message_receive_group_all`）；只有用户明确要求“全部”时使用 |
| 群改名、成员进退、群解散 | EventKey 为 `user_im_group_updated`、`user_im_group_member_added`、`user_im_group_member_exited`、`user_im_group_disbanded`，读取 [EventKey 索引](references/event-im-keys.md) |
| OA 审批任务或实例事件 | [OA 参考](references/event-oa.md)：`event consume` |
| 监听收到的 VoIP 通话邀请 | [来电邀请监听](references/event-voip.md)：`event consume`，不发起通话 |
| 待办创建/更新/删除 | [Todo 参考](references/event-todo.md)：`event consume` 与 `--role-types` |
| 订阅新邮件 | [邮件参考](references/event-mail.md) |
| 日程创建/新增参与/修改/取消 | [日历参考](references/event-calendar.md)：`event consume user_calendar_event_changed` |
| 监听全部宜搭审批/普通表单变化 | [`dws event +listen-yida`](references/event-yida.md) |
| 好友/员工变更 | [通讯录参考](references/event-contact.md)：`event consume` |
| 互动卡片回调 | [卡片参考](references/event-card.md) |
| 听记创建/纪要生成 | <!-- dws-intent: event.listen.minutes -->`dws event consume`，见 [听记参考](references/event-minutes.md) |
| AI 表格记录/字段/视图/内部表/仪表盘增删改 | `dws event consume`，先用 `event list --category aitable`，见 [AI 表格参考](references/event-aitable.md) |
| 应用事件发现 → 事件 Schema → 消费 | [event-app.md](references/event-app.md)：`event list --category appEvent`、`event schema`、`event consume` |
| 发送或订阅本地事件（任务完成、状态变化、监控告警等） | 先用 `dws event consume user_local_event` 监听，再用 `dws event send-local` 发送，见[发送参考](references/event-send.md) |
| 企业自建应用上报三方事件 | `dws event send`，见 [发送参考](references/event-send.md) |
| 会议开始/入会/结束 | `dws event consume user_meeting_started user_meeting_member_joined user_meeting_ended --flatten -f ndjson` |
| 接收会议邀请 | <!-- dws-intent: event.listen.meeting.invited -->`dws event +listen-meeting-invited`，见 [会议参考](references/event-meeting.md) |
| 文档节点/评论/成员/共享范围变化 | <!-- dws-intent: event.listen.drive -->`dws event consume user_drive_node_* --resource-type <场域>`，[文档参考](references/event-drive.md) |
| 查看事件目录 | `dws event list --category <分类>` |
| 已知 EventKey 或需订阅控制 | `dws event consume`；参数与约束以 leaf Schema 为准 |
| 查看状态 / 停止 | `dws event status` / `dws event stop <subscribe_id> --dry-run`，确认后再 `--yes` |

默认 `--events message`，可选 `message,reaction,read,recall`。`at-me/all-direct/all-group` 只支持 message；`sender` 只能选一个 `--user`/`--open-dingtalk-id`/`--user-query`；`group` 只能选一个 `--chat-id`/`--chat-query`；混入非 message 时不能用 `--query`。

OA/好友/员工变更/听记/AI 表格各 EventKey 用 `ruleType=all`、`filterRule` 字符串 `"{}"`，不接受目标/消息过滤；Todo 仅接受 `--role-types creator,executor,participant`，省略取并集。各项独立订阅共享 bus；应用事件 filterRule 为空字符串，是另一种契约。

<!-- dws-intent: event.listen.card -->互动卡片用 `dws event consume user_card_action_triggered --flatten -f ndjson`、`ruleType=all`、`filterRule={}`。上下文在 `payload.body.actionData.context`：`questions[].id` 关联 `answers[question_id]` 读 `selected`，详见 [卡片参考](references/event-card.md)。

<!-- dws-intent: event.listen.contact -->好友与员工变更用 `dws event consume`；好友关系与通讯录查询走 `dws contact`，不要轮询模拟事件。

<!-- dws-intent: event.listen.calendar -->主日历创建/新增参与/修改/取消用 `dws event consume user_calendar_event_changed --flatten -f ndjson`。

会议事件见[会议参考](references/event-meeting.md)：`--flatten`、`biz_id` 去重、`event_time` 排序、`projection_error` 判异常，邀请 `sdk_token` 敏感。

姓名/群名零命中或多候选时停止；解析、监听、状态、停止用同一 `--profile`，不得跨组织搬运 ID。

### EventKey 索引

16 个 EventKey 及目标约束见 [索引](references/event-im-keys.md)；群输出可含 `operator_open_dingtalk_id`、`members[].open_dingtalk_id`。

## 运行与结果契约

- `event send` 回执在 `data`；`ACCEPTED`/`DUPLICATE` 表示事件已接纳，实际收件由订阅端核验。
- 正常消费使用当前用户 OAuth、`--flatten` 和 NDJSON；stdout 仅事件，stderr 为生命周期状态。
- 单事件 ready：`[event] ready event_key=<key> bus_pid=<pid> subscribe_id=<id>`。
- 多事件先逐条输出 subscription，全部就绪后输出 `[event] ready event_count=<n> bus_pid=<pid>`；等 ready，不用 `sleep` 猜测。
- 有界任务用 `--max-events N`/`--duration 10m`，干净退出取消本次新订阅；无界任务用 SIGTERM 或 bounded exit，不用 `kill -9`。
- 自发消息会被 self-loop 过滤；回复用真实 `conversation_id`/`sender_open_dingtalk_id`，见[回复交接](references/event-im-output.md)。
- 消息字段按事件读取：`reader_open_dingtalk_id`、`recaller_open_dingtalk_id`、`reaction_name`、`operation_type`。媒体用 `--download-resources` 或 `dws chat message download-media`。
- 卡片操作者和触发时间读取 `operatorDTO.uid`、`triggerTimestamp`。

## 安全与失败处理

个人监听的开源 normal 获取缺失 AppKey，无需 AppSecret；custom／定制版除外。[排障](references/event-im-operations.md)。

- `event stop` 取消订阅并影响本地 consumer：先 `--dry-run`，确认后 `--yes`。
- 多事件属于一次原始操作；任一订阅启动失败时 Runtime 回滚本次已创建项，不拆成新命令绕过重试预算。
- 全部 75 个公开个人 EventKey 遵循 Agent/host `0/2/1`：`retryable=false`→`max_additional_attempts=0`；`retryable=true`→`max_additional_attempts=2`；`retryable=unknown`→`max_additional_attempts=1`。它不是 CLI 持久化硬总次数上限；进程内不会自动重试，也不持久化或计算跨调用的 Agent/host 尝试次数。
- 遵守 `retry_after_seconds`/`next_retry_at`；`in_flight`、`cooldown`、`terminal_hold` 时不并发或换 `subscribe_id`/`trace_id` 绕过。
- 认证、profile、订阅保护状态和 bus 排障按失败类型读取 [订阅运维](references/event-im-operations.md)。

### 本地订阅保护

默认记录为 `~/.dws/events/open/personal_stream/<identity_hash>/personal_subscription_attempts.json`，`DWS_CONFIG_DIR` 改变根目录。identity 目录权限 `0700`，JSON 与 `personal_subscription_attempts.lock` 为 `0600`；连续 24h 无失败后重置，`terminal_hold` 为 1h。

紧急恢复前确认无创建进程，只删除 `personal_subscription_attempts.json`，不要删除 lock 文件；会清空该 identity 的全部保护记录，随后只试一次。见[订阅运维](references/event-im-operations.md)。

## 何时查询 Schema

- 已知 Golden Route 直接执行；解析业务字段用 `dws event schema <event_key> --flatten`。
- 参数或安全不确定时用 `dws schema --cli-path "event +listen-im" --compact` 或对应 compact leaf。
- `event schema` 描述事件 payload；顶层 `dws schema` 描述 CLI 命令，两者不要混用。

## Reference

[IM 索引](references/event-im.md) · [事件码与规则](references/event-im-keys.md) · [ready 与退出](references/event-im-lifecycle.md) · [输出字段](references/event-im-output.md) · [过滤、状态和排障](references/event-im-operations.md)
