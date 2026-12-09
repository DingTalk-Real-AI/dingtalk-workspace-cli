# 宜搭个人事件

<!-- dws-intent: event.listen.yida --> 用户想同时监听宜搭审批和普通表单的全部后续变化时，使用当前用户身份执行 `dws event +listen-yida`。一个监听进程会创建 10 个独立订阅，通过同一条个人 Stream 返回 NDJSON。

```bash
dws event +listen-yida --duration 10m
```

创建或配置宜搭表单、查询已有记录，见[宜搭辅助脚本说明](../../dingtalk-misc/references/unsupported-scripts.md)。

指定组织时加全局 `--profile <profile>`。只关注部分事件时，从目录选出相应的事件码，交给同一个 `consume` 命令。

```bash
dws event list --category yida
dws event schema user_yida_approval_task_redirected --flatten
dws event consume user_yida_approval_task_redirected user_yida_approval_instance_cc --flatten -f ndjson
```

用 `dws event status --as user -f json` 查看订阅。要复用其中一项，用 `dws event consume --subscribe-id <订阅ID> --flatten`，退出时默认保留该订阅。

启动中断或监听结束时，命令会尝试退订本次取得的订阅 ID。若退订失败，stderr 会给出对应 ID。可以先在 `event status` 中核对，再用 `dws event stop <订阅ID> --dry-run` 预览，确认后加 `--yes` 重试。

### 事件与接收人

每个事件使用 `ruleType=all` 与字符串 `filterRule="{}"`。宜搭按业务角色及资源权限确定接收人。命令无需填写 UID、组织 ID 或表单过滤条件。

| 场景 | EventKey | 接收人 |
| --- | --- | --- |
| 审批任务创建 | `user_yida_approval_task_created` | 当前获分配的处理人 |
| 审批任务完成 | `user_yida_approval_task_finished` | 原任务处理人 |
| 审批任务转交 | `user_yida_approval_task_redirected` | 被转交的原任务处理人 |
| 审批单发起 | `user_yida_approval_instance_started` | 发起人 |
| 审批单抄送 | `user_yida_approval_instance_cc` | 实际抄送人 |
| 审批单完成 | `user_yida_approval_instance_finished` | 发起人 |
| 普通表单记录创建 | `user_yida_form_record_created` | 有记录查看权限的操作者 |
| 普通表单记录编辑 | `user_yida_form_record_edited` | 有记录查看权限的操作者 |
| 普通表单记录删除 | `user_yida_form_record_deleted` | 有已删除记录查看权限的操作者 |
| 普通表单记录评论 | `user_yida_form_record_commented` | 有记录查看权限的评论人 |

### 读取事件与核验

- stderr 逐条给出 `event_key` 和 `subscribe_id`。`[event] ready event_count=10` 表示本地消费者已注册。确认 `event status` 显示个人 Stream 已连接，然后触发业务操作验收。
- 一键命令默认输出扁平事件。用 stdout 的 `type` 与 `subscribe_id` 匹配订阅，用 `biz_id` 识别同一业务事件的重投，用 `event_time` 读取业务发生时间。不同事件可能乱序到达。
- `corp_id`、`app_type`、`form_uuid` 确定所属企业、应用和表单。审批携带 `process_instance_id`，任务另有 `task_id`（转交时为原任务 ID）。普通表单携带 `form_inst_id`，评论另有 `comment_id`。资源标识按字符串处理。出现 `projection_error` 时保留投递标识用于排查，跳过该条业务处理。
- 验证全部事件时，按上表核对 10 个不同的 `type`，并为每个类型留一条匹配的订阅 ID 和业务 ID。可分角色用不同测试账号收件。`--max-events` 统计收到的消息总数，覆盖核验使用 `--duration` 留出操作时间。

### 预发联调

将 `DWS_PRE_CONFIG_DIR` 和 `DWS_PRE_PROFILE` 设为已登录的独立测试配置目录和测试账号 profile。与平台确认该账号在下列 PRE Stream 来源开通了宜搭事件后，运行限时监听。首次可追加 `--dry-run` 预览 10 项订阅计划。

```bash
DWS_CONFIG_DIR="${DWS_PRE_CONFIG_DIR:?}" dws --profile "${DWS_PRE_PROFILE:?}" event +listen-yida \
  --personal-event-base-url https://pre-mcp.dingtalk.com/dws \
  --stream-ticket-url https://pre-mcp.dingtalk.com/stream/connections/ticket \
  --stream-source-id pre_open_source --duration 10m
```
