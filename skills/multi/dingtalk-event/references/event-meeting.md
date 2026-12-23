# 会议事件参考

四个会议 EventKey 都用 `ruleType=all`、`filterRule={}`，无需目标参数，业务消费必须加 `--flatten`；
默认 transport 会移除内部 `receivers` 与 `sdkToken`（及潜在 token header）；`--format raw` 必须显式加 `--debug-raw-events`，原始输出仅用于排查。
按 `biz_id` 去重（不得解析其内容）、按 `event_time` 排序而非到达顺序；四类事件的 `biz_id` 互不相同，不能串联同一场会议。
`projection_error` 标记协议异常记录，存在时不含业务字段、不作为业务事件，以此判断而非 stderr；ACK 后投影，异常不重投。

| 意图 | 入口 |
|---|---|
| 会议开始 / 参会人入会 / 会议结束 | `dws event consume user_meeting_started user_meeting_member_joined user_meeting_ended --flatten -f ndjson` |
| 接收会议邀请（“帮我接收所有会议邀请”） | <!-- dws-intent: event.listen.meeting.invited -->`dws event +listen-meeting-invited`；等价 `dws event consume user_meeting_invited --flatten -f ndjson` |

公共字段 `biz_id/event_time/corp_id/status/title/room_code/scheduled_start_time/scheduled_end_time`；`title/room_code/scheduled_*` 可选省略，`room_code` 保留前导零、仅用于展示且可能复用，不是会议实例 ID。

| 事件 | 专有字段与边界 |
|---|---|
| `user_meeting_started` | `status=OPEN`；`started_time` 为首个成功入会成员的入会时间 |
| `user_meeting_member_joined` | `status=OPEN`；`member.join_time` 必有、`nick_name` 可选；接收范围全房间∩UID灰度 |
| `user_meeting_ended` | `status=CLOSED`；`created_time` 是创会时间而非开始事件的 `started_time`，`end_time` 为结束时间；不要用 `end_time - created_time` 当实际会议时长；可选 `minutes`（`cloud_record_task_uuid` 云录制听记、`ai_minutes_task_uuid` AI 听记），无听记时省略；会议结束时听记可能仍在生成中且不代表已有查看权限，可用该 `taskUuid` 调 `dws minutes +detail` 或 `dws minutes +apply-permission` |
| `user_meeting_invited` | `room_id`（MeetingSDK 入会实例 ID，不要用 `room_code` 代替）与 `invite_time` 必有；`corp_id`、`inviter_nick_name` 可选；`sdk_app_id/sdk_app_uid/sdk_expire_time/sdk_token` 凭证组，服务端未签发或任一字段缺失时整组省略 |

- `sdk_app_uid` 是被邀请人主企业下的 staffId，`sdk_expire_time` 为 Unix 秒；`sdk_token` 敏感且**默认输出**，只把 stdout 安全管道传给入会进程，不写日志、不转发、不入库。
- SDK 登录身份不等于会议入会鉴权；凭证缺失时邀请仍会投递，入会另走正常鉴权。
- 邀请覆盖外部组织成员与 AI 数字员工，不含仅日程邀请；语音通话邀请用 `user_voip_call_receive_invite`。
- 四个会议事件都不接受 `--user`/`--open-dingtalk-id`/`--group`/`--query`/`--filter-json`/`--role-types`。